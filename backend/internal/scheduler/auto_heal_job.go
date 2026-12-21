package scheduler

import (
	"context"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/docker/compose/v5/pkg/api"
	"go.uber.org/fx"
	"golang.org/x/sync/errgroup"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/concurrency"
	"kit.getarcane.app/docker"
	"kit.getarcane.app/docker/compat"
	"kit.getarcane.app/sys/cgroup"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	notificationInternal "getarcane.dev/arcane/v3/internal/notification"
	podmanInternal "getarcane.dev/arcane/v3/internal/podman"
	"getarcane.dev/arcane/v3/internal/scheduler/jobcontext"
	"getarcane.dev/arcane/v3/internal/scheduler/runs"
	scheduleutil "getarcane.dev/arcane/v3/internal/scheduler/schedule"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	updaterInternal "getarcane.dev/arcane/v3/internal/updater"
	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/arcane/v3/pkg/selfcontainer"
	"getarcane.dev/types/v3"
)

type (
	autoHealPlan struct {
		Containers    []mobyContainer.Summary `json:"containers"`
		MaxRestarts   int                     `json:"maxRestarts"`
		WindowMinutes int                     `json:"windowMinutes"`
	}

	autoHealBaseline struct {
		StartedAt    string `json:"startedAt"`
		RestartCount int    `json:"restartCount"`
	}

	restartRecord struct {
		timestamps []time.Time
	}

	AutoHealJob struct {
		dockerService       *dockerInternal.DockerClientService
		settingsService     *settingsInternal.SettingsService
		eventService        *eventInternal.EventService
		notificationService *notificationInternal.NotificationService
		admissionGate       *runs.Admission

		restarts map[string]*restartRecord

		guardQuadletManaged func(context.Context, map[string]string) error
		getDockerClientFn   func(ctx context.Context) (*mobyClient.Client, error)
		listContainers      func(ctx context.Context, dockerClient *mobyClient.Client) ([]mobyContainer.Summary, error)
		inspectContainerFn  func(ctx context.Context, dockerClient *mobyClient.Client, containerID string) (mobyContainer.InspectResponse, error)
		restartContainerFn  func(ctx context.Context, dockerClient *mobyClient.Client, containerID string) error
		getSelfContainerID  func() (string, error)
		updaterStatus       func() types.UpdaterStatus
		selfID              string

		selfIDOnce sync.Once

		mu sync.Mutex
	}

	AutoHealJobParams struct {
		fx.In

		PodmanService       *podmanInternal.Service
		DockerClientService *dockerInternal.DockerClientService
		SettingsService     *settingsInternal.SettingsService
		EventService        *eventInternal.EventService
		NotificationService *notificationInternal.NotificationService
		AdmissionGate       *runs.Admission
		UpdaterService      *updaterInternal.UpdaterService
	}
)

const (
	AutoHealJobName            = "auto-heal"
	autoHealDefaultSchedule    = "*/5 * * * *"
	autoHealInspectConcurrency = 4
	autoHealAdmissionScope     = "auto-heal"
)

func NewAutoHealJob(p AutoHealJobParams) (*AutoHealJob, error) {
	return &AutoHealJob{
		dockerService:       p.DockerClientService,
		settingsService:     p.SettingsService,
		eventService:        p.EventService,
		notificationService: p.NotificationService,
		admissionGate:       p.AdmissionGate,
		restarts:            make(map[string]*restartRecord),
		guardQuadletManaged: p.PodmanService.GuardQuadletManaged,
		getDockerClientFn:   p.DockerClientService.GetClient,
		listContainers:      listUnhealthyContainers,
		inspectContainerFn:  inspectAutoHealContainer,
		restartContainerFn:  restartAutoHealContainer,
		updaterStatus:       p.UpdaterService.GetStatus,
	}, nil
}

func (j *AutoHealJob) Name() string {
	return AutoHealJobName
}

func (j *AutoHealJob) ShouldSchedule(ctx context.Context) bool {
	return j.dockerService.LocalDockerEnabled() && j.settingsService.GetBoolSetting(ctx, "autoHealEnabled")
}

func (j *AutoHealJob) Schedule(ctx context.Context) string {
	return scheduleutil.Or(ctx, j.settingsService.GetStringSetting(ctx, "autoHealInterval"), autoHealDefaultSchedule, "auto-heal")
}

func (j *AutoHealJob) Run(ctx context.Context) (types.SchedulerOutcome, error) {
	enabled := j.settingsService.GetBoolSetting(ctx, "autoHealEnabled")
	if !enabled {
		slog.DebugContext(ctx, "auto-heal disabled; skipping run")
		return types.SchedulerOutcome{Status: types.RunStatusSkipped}, nil
	}

	lease, admitted, err := j.admissionGate.TryAcquire(ctx, types.SchedulerAdmissionKey{Scope: autoHealAdmissionScope})
	if err != nil {
		slog.ErrorContext(ctx, "auto-heal admission failed", "error", err)
		return types.SchedulerOutcome{}, err
	}
	if !admitted {
		slog.WarnContext(ctx, "auto-heal run still in progress; skipping overlapping run")
		return types.SchedulerOutcome{Status: types.RunStatusSkipped}, nil
	}
	defer lease.Release(ctx)

	dockerClient, err := j.getDockerClientFn(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "auto-heal failed to get Docker client", "error", err)
		return types.SchedulerOutcome{}, err
	}

	containers, err := j.listContainers(ctx, dockerClient)
	if err != nil {
		slog.ErrorContext(ctx, "auto-heal failed to list containers", "error", err)
		return types.SchedulerOutcome{}, err
	}

	maxRestarts := j.settingsService.GetIntSetting(ctx, "autoHealMaxRestarts")
	restartWindowMinutes := j.settingsService.GetIntSetting(ctx, "autoHealRestartWindow")
	restartWindow := time.Duration(restartWindowMinutes) * time.Minute

	j.mu.Lock()
	for containerID := range j.restarts {
		j.pruneRecordLocked(containerID, time.Now().Add(-restartWindow))
	}
	j.mu.Unlock()

	selfID := j.selfContainerID(ctx)
	candidates := j.filterCandidates(containers, j.settingsService.AutoHealPolicy(ctx), selfID)
	frozen, err := json.Marshal(autoHealPlan{Containers: candidates, MaxRestarts: maxRestarts, WindowMinutes: restartWindowMinutes})
	if err != nil {
		return types.SchedulerOutcome{}, err
	}
	if progressErr := jobcontext.Progress(ctx, types.TargetOutcome{ResourceType: "heal_plan", ID: "auto-heal-plan", Status: types.RunStatusSucceeded, RecoveryData: frozen}); progressErr != nil {
		return types.SchedulerOutcome{}, progressErr
	}

	g, groupCtx := errgroup.WithContext(ctx)
	var resultMu sync.Mutex
	outcome := types.SchedulerOutcome{Status: types.RunStatusSucceeded}
	g.SetLimit(autoHealInspectConcurrency)

	for _, candidate := range candidates {
		g.Go(func() (workerErr error) {
			defer concurrency.RecoverToError(&workerErr, "auto-heal worker")

			target, processCandidateErr := j.processCandidate(groupCtx, dockerClient, candidate, maxRestarts, restartWindow, restartWindowMinutes)
			resultMu.Lock()
			outcome.Targets = append(outcome.Targets, target)
			if processCandidateErr != nil {
				outcome.Status = types.RunStatusPartial
			}
			resultMu.Unlock()
			if progressErr := jobcontext.Progress(groupCtx, target); progressErr != nil {
				return progressErr
			}
			return nil
		})
	}

	err = g.Wait()
	return outcome, err
}

func (j *AutoHealJob) selfContainerID(ctx context.Context) string {
	j.selfIDOnce.Do(func() {
		detect := j.getSelfContainerID
		if detect == nil {
			detect = cgroup.CurrentContainerID
		}
		id, err := detect()
		if err != nil {
			slog.DebugContext(ctx, "auto-heal: could not determine own container ID; self-protection disabled", "error", err)
			return
		}
		j.selfID = strings.ToLower(strings.TrimSpace(id))
		slog.InfoContext(ctx, "auto-heal: detected own container; it will never be auto-restarted", "containerId", j.selfID)
	})
	return j.selfID
}

// filterCandidates keeps the containers auto-heal may restart under policy.
func (j *AutoHealJob) filterCandidates(containers []mobyContainer.Summary, policy settingsInternal.ContainerSelection, selfID string) []mobyContainer.Summary {
	candidates := make([]mobyContainer.Summary, 0, len(containers))
	for _, c := range containers {
		if selfID != "" && strings.HasPrefix(strings.ToLower(c.ID), selfID) {
			continue
		}

		if internal, _ := kit.ParseBool(c.Labels[selfcontainer.InternalResourceLabel]); internal {
			continue
		}

		if c.Labels[api.HookLabel] != "" || c.Labels[projects.JobRunLabel] != "" {
			continue
		}

		if !policy.Allows(c.Labels, c.Names) {
			continue
		}

		candidates = append(candidates, c)
	}

	return candidates
}

func (j *AutoHealJob) processCandidate(
	ctx context.Context,
	dockerClient *mobyClient.Client,
	candidate mobyContainer.Summary,
	maxRestarts int,
	restartWindow time.Duration,
	restartWindowMinutes int,
) (types.TargetOutcome, error) {
	containerID := candidate.ID
	target := types.TargetOutcome{ResourceType: "container", ID: containerID, Status: types.RunStatusSkipped}
	if previous, ok := jobcontext.Run(ctx); ok {
		for _, completed := range previous.Outcome.Targets {
			if completed.ID == containerID && completed.Status == types.RunStatusSucceeded {
				return completed, nil
			}
		}
	}
	containerName := docker.ContainerNameFromNames(candidate.Names)
	if guardErr := j.guardQuadletManaged(ctx, candidate.Labels); guardErr != nil {
		if !errors.Is(guardErr, common.ErrContainerQuadletManaged) {
			return types.TargetOutcome{ResourceType: "container", ID: containerID, Status: types.RunStatusFailed, Message: guardErr.Error()}, guardErr
		}
		unit := types.QuadletUnit(candidate.Labels)
		slog.DebugContext(ctx, "auto-heal skipping quadlet-managed container", "container", containerName, "unit", unit)
		return types.TargetOutcome{
			ResourceType: "container",
			ID:           containerID,
			Status:       types.RunStatusSkipped,
			Message:      "managed by systemd unit " + unit + "; its Restart= policy owns recovery",
		}, nil
	}

	inspect, err := j.inspectContainerFn(ctx, dockerClient, containerID)
	if err != nil {
		slog.WarnContext(ctx, "auto-heal failed to inspect container", "container", containerName, "error", err)
		target.Status = types.RunStatusFailed
		target.Message = err.Error()
		return target, err
	}

	if kit.FromPtr(kit.FromPtr(inspect.State).Health).Status != mobyContainer.Unhealthy {
		return target, nil
	}

	// The updater is recreating this container or its Compose project; a restart would race it.
	// The project check covers dependents recreated without their own ID being claimed.
	updating := j.updaterStatus()
	if slices.Contains(updating.ContainerIds, containerID) || slices.Contains(updating.ProjectIds, docker.ComposeProjectLabel(candidate.Labels)) {
		slog.DebugContext(ctx, "auto-heal skipping container that is being updated", "container", containerName)
		target.Message = "container is being updated"
		return target, nil
	}

	releaseSlot, reserved := j.reserveRestartSlot(containerID, maxRestarts, restartWindow)
	if !reserved {
		slog.WarnContext(
			ctx, "auto-heal restart-loop protection: skipping container",
			"container", containerName,
			"maxRestarts", maxRestarts,
			"windowMinutes", restartWindowMinutes,
		)
		return target, nil
	}

	baseline, err := json.Marshal(autoHealBaseline{StartedAt: inspect.State.StartedAt, RestartCount: inspect.RestartCount})
	if err != nil {
		releaseSlot()
		return target, err
	}
	target.RecoveryData = baseline
	target.Status = types.RunStatusRunning
	if progressErr := jobcontext.Progress(ctx, target); progressErr != nil {
		releaseSlot()
		return target, progressErr
	}
	if restartContainerErr := j.restartContainerFn(ctx, dockerClient, containerID); restartContainerErr != nil {
		releaseSlot()
		slog.ErrorContext(ctx, "auto-heal failed to restart container", "container", containerName, "error", restartContainerErr)
		target.Status = types.RunStatusFailed
		target.Message = restartContainerErr.Error()
		return target, restartContainerErr
	}

	j.postRestartActions(ctx, containerID, containerName)

	slog.InfoContext(ctx, "auto-heal restarted unhealthy container", "container", containerName, "containerId", containerID)
	target.Status = types.RunStatusSucceeded
	return target, nil
}

func (j *AutoHealJob) postRestartActions(ctx context.Context, containerID, containerName string) {
	if err := j.eventService.LogResourceEvent(ctx, eventInternal.ResourceEvent{
		Type:         eventInternal.EventTypeContainerRestart,
		ResourceType: "container",
		ResourceID:   containerID,
		ResourceName: containerName,
		Username:     "system",
		Metadata:     database.JSON{"action": "auto-heal", "reason": "unhealthy"},
	}); err != nil {
		slog.WarnContext(ctx, "auto-heal failed to log event", "container", containerName, "error", err)
	}

	if err := j.notificationService.SendAutoHealNotification(ctx, containerName, containerID); err != nil {
		slog.WarnContext(ctx, "auto-heal failed to send notification", "container", containerName, "error", err)
	}
}

func (j *AutoHealJob) pruneRecordLocked(containerID string, cutoff time.Time) *restartRecord {
	record, exists := j.restarts[containerID]
	if !exists {
		return nil
	}

	record.timestamps = slices.DeleteFunc(record.timestamps, func(ts time.Time) bool {
		return !ts.After(cutoff)
	})
	if len(record.timestamps) == 0 {
		delete(j.restarts, containerID)
		return nil
	}
	return record
}

func (j *AutoHealJob) reserveRestartSlot(containerID string, maxRestarts int, window time.Duration) (func(), bool) {
	j.mu.Lock()
	defer j.mu.Unlock()

	record := j.pruneRecordLocked(containerID, time.Now().Add(-window))
	if record != nil && len(record.timestamps) >= maxRestarts {
		return nil, false
	}
	if record == nil {
		record = &restartRecord{}
		j.restarts[containerID] = record
	}

	reserved := time.Now()
	record.timestamps = append(record.timestamps, reserved)

	return func() { j.releaseRestartSlot(containerID, reserved) }, true
}

func (j *AutoHealJob) releaseRestartSlot(containerID string, reserved time.Time) {
	j.mu.Lock()
	defer j.mu.Unlock()

	record, exists := j.restarts[containerID]
	if !exists {
		return
	}
	for i, ts := range slices.Backward(record.timestamps) {
		if ts.Equal(reserved) {
			record.timestamps = append(record.timestamps[:i], record.timestamps[i+1:]...)
			break
		}
	}
	if len(record.timestamps) == 0 {
		delete(j.restarts, containerID)
	}
}

func inspectAutoHealContainer(ctx context.Context, dockerClient *mobyClient.Client, containerID string) (mobyContainer.InspectResponse, error) {
	inspect, err := compat.ContainerInspectWithCompatibility(ctx, dockerClient, containerID, mobyClient.ContainerInspectOptions{})
	if err != nil {
		return mobyContainer.InspectResponse{}, err
	}

	return inspect.Container, nil
}

func restartAutoHealContainer(ctx context.Context, dockerClient *mobyClient.Client, containerID string) error {
	_, err := dockerClient.ContainerRestart(ctx, containerID, mobyClient.ContainerRestartOptions{})
	return err
}

// autoHealListOptions filters unhealthy containers at the daemon, so
// the common all-healthy case returns an empty list and nothing is inspected.
func autoHealListOptions() mobyClient.ContainerListOptions {
	return mobyClient.ContainerListOptions{
		All:     false,
		Filters: make(mobyClient.Filters).Add("health", string(mobyContainer.Unhealthy)),
	}
}

func listUnhealthyContainers(ctx context.Context, dockerClient *mobyClient.Client) ([]mobyContainer.Summary, error) {
	containerList, err := dockerClient.ContainerList(ctx, autoHealListOptions())
	if err != nil {
		return nil, err
	}

	return containerList.Items, nil
}

func (j *AutoHealJob) Reconcile(ctx context.Context, previous types.SchedulerRun) (types.SchedulerOutcome, error) {
	lease, admitted, err := j.admissionGate.TryAcquire(ctx, types.SchedulerAdmissionKey{Scope: autoHealAdmissionScope})
	if err != nil {
		return types.SchedulerOutcome{}, err
	}
	if !admitted {
		return types.SchedulerOutcome{Status: types.RunStatusFailed, Message: "A container healing run already owns admission"}, nil
	}
	defer lease.Release(ctx)
	var plan autoHealPlan
	planned := false
	for _, target := range previous.Outcome.Targets {
		if target.ID == "auto-heal-plan" && len(target.RecoveryData) > 0 {
			if unmarshalErr := json.Unmarshal(target.RecoveryData, &plan); unmarshalErr != nil {
				return types.SchedulerOutcome{}, unmarshalErr
			}
			planned = true
			break
		}
	}

	dockerClient, err := j.getDockerClientFn(ctx)
	if err != nil {
		return types.SchedulerOutcome{}, err
	}
	message, err := j.confirmRestartTargets(ctx, dockerClient, previous.Outcome.Targets)
	if err != nil {
		return types.SchedulerOutcome{}, err
	}
	if message != "" {
		return types.SchedulerOutcome{Status: types.RunStatusFailed, Message: message, Targets: previous.Outcome.Targets}, nil
	}
	if !planned {
		return types.SchedulerOutcome{Status: types.RunStatusSucceeded, Targets: previous.Outcome.Targets}, nil
	}
	return j.resumeHealingPlan(ctx, dockerClient, plan, previous)
}

func (j *AutoHealJob) confirmRestartTargets(ctx context.Context, dockerClient *mobyClient.Client, targets []types.TargetOutcome) (string, error) {
	message := ""
	for index, target := range targets {
		if target.Status == types.RunStatusSucceeded || target.Status == types.RunStatusSkipped {
			continue
		}
		var baseline autoHealBaseline
		if len(target.RecoveryData) == 0 || json.Unmarshal(target.RecoveryData, &baseline) != nil {
			message = "A container restart has no persisted baseline"
			break
		}
		inspect, inspectErr := j.inspectContainerFn(ctx, dockerClient, target.ID)
		if inspectErr != nil || inspect.State == nil || inspect.State.Restarting || (inspect.State.StartedAt == baseline.StartedAt && inspect.RestartCount == baseline.RestartCount) {
			message = "A container restart has an unconfirmed outcome"
			break
		}
		target.Status = types.RunStatusSucceeded
		target.Message = "Container restart confirmed after recovery"
		if err := jobcontext.Progress(ctx, target); err != nil {
			return "", err
		}
		targets[index] = target
	}
	return message, nil
}

func (j *AutoHealJob) resumeHealingPlan(ctx context.Context, dockerClient *mobyClient.Client, plan autoHealPlan, previous types.SchedulerRun) (types.SchedulerOutcome, error) {
	outcome := types.SchedulerOutcome{Status: types.RunStatusSucceeded}
	for _, candidate := range plan.Containers {
		attempted := false
		for _, target := range previous.Outcome.Targets {
			if target.ID == candidate.ID {
				attempted = true
				break
			}
		}
		if attempted {
			continue
		}
		target, err := j.processCandidate(ctx, dockerClient, candidate, plan.MaxRestarts, time.Duration(plan.WindowMinutes)*time.Minute, plan.WindowMinutes)
		if progressErr := jobcontext.Progress(ctx, target); progressErr != nil {
			return types.SchedulerOutcome{}, progressErr
		}
		previous.Outcome.Targets = append(previous.Outcome.Targets, target)
		if err != nil {
			outcome.Status = types.RunStatusFailed
			outcome.Message = err.Error()
			break
		}
	}
	outcome.Targets = previous.Outcome.Targets
	return outcome, nil
}
