package upgrade

import (
	"bufio"
	"cmp"
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"uuid"

	"github.com/containerd/errdefs"
	"github.com/distribution/reference"
	"github.com/italypaleale/francis/builtin/workflow"
	"github.com/opencontainers/go-digest"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyMount "github.com/moby/moby/api/types/mount"
	mobySwarm "github.com/moby/moby/api/types/swarm"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"
	"kit.getarcane.app/docker"
	"kit.getarcane.app/docker/compat"
	"kit.getarcane.app/docker/streams/agg"
	"kit.getarcane.app/mapping"
	"kit.getarcane.app/semver"
	"kit.getarcane.app/updater"
	"kit.getarcane.app/updater/labels"
	"kit.getarcane.app/updater/refs"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	"getarcane.dev/arcane/v3/internal/middleware"
	projectInternal "getarcane.dev/arcane/v3/internal/project"
	registryInternal "getarcane.dev/arcane/v3/internal/registry"
	roleInternal "getarcane.dev/arcane/v3/internal/role"
	"getarcane.dev/arcane/v3/internal/scheduler/flow"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	versionInternal "getarcane.dev/arcane/v3/internal/version"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/agent"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/imageref"
	"getarcane.dev/arcane/v3/pkg/selfcontainer"
	"getarcane.dev/arcane/v3/pkg/swarm"
	"getarcane.dev/arcane/v3/pkg/timeouts"
	"getarcane.dev/arcane/v3/pkg/volumes"
	"getarcane.dev/types/v3"
)

type (
	Service struct {
		progress       *progressFeed
		jobHub         *agg.Hub[types.UpgradeJob]
		jobChanged     chan struct{}
		agentSlotFreed chan struct{}
		latestJob      atomic.Pointer[types.UpgradeJob]
		flow           *flow.Engine
		environments   *environmentInternal.EnvironmentService
		roles          *roleInternal.RoleService
		// upgradeJobWorkflow upgrades agents in parallel, then the manager last.
		upgradeJobWorkflow    *flow.Workflow
		db                    *database.DB
		dockerService         *dockerInternal.DockerClientService
		versionService        *versionInternal.VersionService
		eventService          *eventInternal.EventService
		settingsService       *settingsInternal.SettingsService
		projectService        *projectInternal.ProjectService
		registryService       *registryInternal.ContainerRegistryService
		resolveRuntimeOptions func(
			ctx context.Context,
			dockerHost string,
			currentContainer *mobyContainer.InspectResponse,
			discoverHostPath func(context.Context, string) (string, error),
			isRunningInDocker func() bool,
			selectReachableNetwork func(context.Context, *mobyContainer.InspectResponse, string) string,
		) ([]string, []mobyMount.Mount, mobyContainer.NetworkMode, error)
		cancelApp context.CancelCauseFunc
		// swarmUpdates holds one update per job and Swarm service, shared by every agent in that service.
		swarmUpdates sync.Map
		// agentRollouts holds the latest swarmUpdate this manager started for each agent, by environment ID.
		agentRollouts sync.Map
		resultMu      sync.Mutex
		agentSlotsMu  sync.Mutex
		activeAgents  int
		upgrading     atomic.Bool
		startingJob   atomic.Bool
		keepUpgrader  bool
		agentEnabled  bool
	}

	remoteAgent struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}

	upgradeJobInput struct {
		JobID string `json:"jobId"`
		KeyID string `json:"keyId,omitempty"`
	}

	preparedUpgrade struct {
		current       mobyContainer.InspectResponse
		dockerClient  *mobyClient.Client
		saveCompose   func(context.Context)
		metadata      database.JSON
		executable    string
		containerName string
		binaryPath    string
		serviceID     string
		// targetImage is what the recreated container runs; pullImage is the immutable reference pulled (same unless frozen).
		targetImage string
		pullImage   string
		fromVersion string
		toVersion   string
	}

	swarmUpdate struct {
		previousStatus *mobySwarm.UpdateStatus
		serviceID      string
		logs           []string
	}

	swarmUpdateKey struct {
		jobID     string
		serviceID string
	}

	resumeAction struct {
		markStale        bool
		managerSucceeded bool
	}

	upgraderExit int

	ServiceParams struct {
		DB                    *database.DB
		DockerService         *dockerInternal.DockerClientService
		VersionService        *versionInternal.VersionService
		EventService          *eventInternal.EventService
		SettingsService       *settingsInternal.SettingsService
		ProjectService        *projectInternal.ProjectService
		RegistryService       *registryInternal.ContainerRegistryService
		ResolveRuntimeOptions func(
			ctx context.Context,
			dockerHost string,
			currentContainer *mobyContainer.InspectResponse,
			discoverHostPath func(context.Context, string) (string, error),
			isRunningInDocker func() bool,
			selectReachableNetwork func(context.Context, *mobyContainer.InspectResponse, string) string,
		) ([]string, []mobyMount.Mount, mobyContainer.NetworkMode, error)
		CancelApp    context.CancelCauseFunc
		KeepUpgrader bool
		AgentEnabled bool
	}

	progressSink struct {
		savedAt   time.Time
		service   *Service
		job       *database.UpgradeJob
		baseLogs  []string
		index     int
		keepStage bool
		dirty     bool
		replaying bool
		baseSet   bool
	}
)

const (
	upgraderExitUnobserved          upgraderExit = 0
	upgraderExitSucceeded           upgraderExit = 1
	upgraderExitFailed              upgraderExit = 2
	upgraderExitCodeLost            upgraderExit = 3
	upgradeJobStaleThreshold                     = time.Hour
	upgradeJobAgentRequestTimeout                = 15 * time.Second
	upgradeJobRedialMaxBackoff                   = 5 * time.Second
	upgradeJobLegacyPollInterval                 = 10 * time.Second
	upgradeJobPublishInterval                    = 250 * time.Millisecond
	upgradeJobConfirmTimeout                     = 5 * time.Minute
	upgradeJobErrorMaxLen                        = 500
	upgradeJobMaxParallelAgents                  = 16
	upgradeJobWorkflowName                       = "update-all"
	upgraderUnchangedMessage                     = "already up to date"
	upgradeAvailableMessage                      = "System can be upgraded"
	upgradeJobManagerWatchTimeout                = 15 * time.Minute
	upgradeJobManagerNoRestartGrace              = 15 * time.Second
	swarmServicePollInterval                     = 3 * time.Second
	swarmAgentForbiddenMessage                   = "updating this agent replaces every agent in its Swarm service; you need the " + authz.PermSwarmServicesUpdate + " permission on %s"

	windowsAgentBinaryPath = `C:\app\arcane-agent.exe`
	windowsAgentDataDir    = `C:\app\data`
)

var (
	upgradeLogName          = regexp.MustCompile(`^arcane-upgrade-\d+\.log$`)
	exactReleaseTag         = regexp.MustCompile(`^v?\d+\.\d+\.\d+(?:[-+].*)?$`)
	errUpgradeJobInProgress = common.Classify(common.ErrUpgradeJobInProgress, errors.New("an upgrade job is already in progress"))
)

func NewService(p ServiceParams) *Service {
	return &Service{
		db:                    p.DB,
		dockerService:         p.DockerService,
		versionService:        p.VersionService,
		eventService:          p.EventService,
		settingsService:       p.SettingsService,
		projectService:        p.ProjectService,
		registryService:       p.RegistryService,
		resolveRuntimeOptions: p.ResolveRuntimeOptions,
		cancelApp:             p.CancelApp,
		keepUpgrader:          p.KeepUpgrader,
		agentEnabled:          p.AgentEnabled,
		progress:              &progressFeed{subscribers: map[chan types.UpgradeProgressEvent]struct{}{}},
		jobHub:                &agg.Hub[types.UpgradeJob]{},
		jobChanged:            make(chan struct{}, 1),
		agentSlotFreed:        make(chan struct{}),
	}
}

func (s *Service) RegisterWorkflows(engine *flow.Engine, environments *environmentInternal.EnvironmentService, roles *roleInternal.RoleService) error {
	var err error
	s.flow, s.environments, s.roles = engine, environments, roles
	s.upgradeJobWorkflow, err = engine.Define(flow.Definition{
		Name:        upgradeJobWorkflowName,
		Version:     3,
		Fingerprint: "e42e3d34433141389251991e9fa1f111ad58c101df2b5dd42a4671b8e9fb4292",
		Concurrency: upgradeJobMaxParallelAgents,
		Timeout:     24 * time.Hour,
		Steps: []workflow.StepSpec{
			workflow.Step("discover", engine.Handler(s.discoverAgents), workflow.WithMaxAttempts(1)),
			workflow.ForEach("agents", engine.Handler(s.upgradeAgentTask), workflow.WithItemsFrom("discover"), workflow.WithMaxParallel(upgradeJobMaxParallelAgents),
				workflow.WithMaxAttempts(1), workflow.WithFailurePolicy(workflow.TolerateFailures)),
			workflow.Step("manager", engine.Handler(s.upgradeManagerTask), workflow.WithMaxAttempts(1)),
		},
	})
	return err
}

func (s *Service) AggregateUpgradeChecks(ctx context.Context) (types.UpgradeCheckResult, error) {
	collection, err := httpx.CollectEnvironments[types.UpgradeCheckResult](ctx, nil)
	if err != nil {
		return types.UpgradeCheckResult{}, err
	}
	environments := make([]types.EnvironmentData[types.UpgradeCheckResult], 0, len(collection.Results))
	for _, result := range collection.Results {
		environments = append(environments, types.EnvironmentData[types.UpgradeCheckResult]{
			Environment: result.Environment,
			Data:        result.Value,
		})
	}
	return types.UpgradeCheckResult{
		Environments:       environments,
		FailedEnvironments: collection.Failures,
	}, nil
}

// CheckAgentUpgrade gives the answer an upgrade job would: this manager may update the agent's Swarm service itself,
// and either way the caller needs the permission to update that service.
func (s *Service) CheckAgentUpgrade(ctx context.Context, environmentID string) (types.UpgradeCheckResult, error) {
	env, err := s.environments.GetEnvironmentByID(ctx, environmentID)
	if err != nil {
		return types.UpgradeCheckResult{}, err
	}
	if !env.Enabled {
		return types.UpgradeCheckResult{}, common.Classify(common.ErrBadRequest, errors.New("agent is disabled"))
	}
	ctx, cancel := context.WithTimeout(ctx, upgradeJobAgentRequestTimeout)
	defer cancel()
	var result types.UpgradeCheckResult
	if checkErr := s.environments.ProxyJSONRequest(ctx, env.ID, http.MethodGet, "/api/agents/0/system/upgrade/check", nil, &result); checkErr != nil {
		return result, checkErr
	}
	var info types.VersionInfo
	if versionErr := s.environments.ProxyJSONRequest(ctx, env.ID, http.MethodGet, "/api/app/version?releaseNotes=false", nil, &info); versionErr != nil {
		slog.DebugContext(ctx, "Failed to check whether the agent runs in a Swarm service", "environmentId", env.ID, "error", versionErr)
		return result, nil
	}
	_, managed := s.agentSwarmService(ctx, info.SwarmServiceID)
	if info.SwarmServiceID == "" || (!managed && !result.CanUpgrade) {
		return result, nil
	}
	permissions, _ := middleware.PermissionsFromContext(ctx)
	refusal := swarmAgentRefusal(permissions, managed, remoteAgent{ID: env.ID, Name: env.Name})
	return types.UpgradeCheckResult{CanUpgrade: refusal == "", Message: cmp.Or(refusal, upgradeAvailableMessage)}, nil
}

// TriggerAgentUpgrade updates the agent's Swarm service from here when this manager controls it, as an upgrade job does.
// Every other agent gets the request and upgrades itself; its error is returned as an HTTP error.
func (s *Service) TriggerAgentUpgrade(ctx context.Context, user types.Actor, environmentID, targetVersion string) (upToDate bool, err error) {
	env, err := s.environments.GetEnvironmentByID(ctx, environmentID)
	if err != nil {
		return false, err
	}
	if !env.Enabled {
		return false, common.Classify(common.ErrBadRequest, errors.New("agent is disabled"))
	}
	var info types.VersionInfo
	versionCtx, cancel := context.WithTimeout(ctx, upgradeJobAgentRequestTimeout)
	versionErr := s.environments.ProxyJSONRequest(versionCtx, env.ID, http.MethodGet, "/api/app/version?releaseNotes=false", nil, &info)
	cancel()
	if versionErr != nil {
		slog.DebugContext(ctx, "Failed to check whether the agent runs in a Swarm service", "environmentId", env.ID, "error", versionErr)
	}
	service, managed := s.agentSwarmService(ctx, info.SwarmServiceID)
	if !managed {
		body, marshalErr := json.Marshal(TriggerUpgradeBody{TargetVersion: targetVersion})
		if marshalErr != nil {
			return false, fmt.Errorf("encode upgrade request: %w", marshalErr)
		}
		var response types.ApiResponse[TriggerUpgradeData]
		// Without the caller's permissions the agent would treat the request as the manager's own and allow everything.
		forwardCtx := context.WithValue(ctx, middleware.ContextKeyForwardPermissions, true)
		if err = s.environments.ProxyJSONRequest(forwardCtx, env.ID, http.MethodPost, "/api/agents/0/system/upgrade", body, &response); err != nil {
			return false, handlerutil.TranslateRemoteProxyError(err)
		}
		return response.Data.UpToDate, nil
	}

	permissions, _ := middleware.PermissionsFromContext(ctx)
	if refusal := swarmAgentRefusal(permissions, managed, remoteAgent{ID: env.ID, Name: env.Name}); refusal != "" {
		return false, common.Classify(common.ErrForbidden, errors.New(refusal))
	}
	managerNewest := strings.TrimSpace(s.versionService.GetAppVersionInfo(ctx, false).NewestVersion)
	if targetVersion = strings.TrimSpace(targetVersion); targetVersion != "" && strings.TrimPrefix(targetVersion, "v") != strings.TrimPrefix(managerNewest, "v") {
		return false, common.Classify(common.ErrBadRequest, fmt.Errorf(
			"agents of Swarm service %s share one image and only move to this manager's newest release; leave out the target version or use docker service update --image", service.Spec.Name,
		))
	}
	info.NewestVersion = cmp.Or(managerNewest, info.NewestVersion) // keep: versiontypes.Info is decoded by ProxyJSONRequest and has ~20 fields
	if info.AlreadyOnNewest() {
		return true, nil
	}
	// A second update would replace the rollback target with the image being rolled out.
	if slices.Contains([]mobySwarm.UpdateState{mobySwarm.UpdateStateUpdating, mobySwarm.UpdateStateRollbackStarted}, kit.FromPtr(service.UpdateStatus).State) {
		return false, common.Classify(common.ErrUpgradeInProgress, fmt.Errorf("swarm service %s is already being updated", service.Spec.Name))
	}
	update, err := s.startAgentSwarmUpdate(ctx, service, managerNewest)
	if err != nil {
		return false, err
	}
	s.agentRollouts.Store(env.ID, update)
	if logErr := s.eventService.LogUserEvent(ctx, eventInternal.EventTypeSystemUpgrade, user.ID, user.Username, database.JSON{
		"action":        "system_upgrade_swarm",
		"method":        "swarm",
		"environmentId": env.ID,
		"serviceId":     service.ID,
		"serviceName":   service.Spec.Name,
		"fromVersion":   info.CurrentVersion,
	}); logErr != nil {
		slog.WarnContext(ctx, "Failed to log upgrade event", "error", logErr)
	}
	return false, nil
}

// swarmAgentRefusal checks the environment whose Docker socket updates the service: the manager's, or the agent's own.
func swarmAgentRefusal(permissions *authz.PermissionSet, managed bool, remote remoteAgent) string {
	if permissions.Allows(authz.PermSwarmServicesUpdate, kit.Ternary(managed, environmentInternal.LocalEnvironmentID, remote.ID)) {
		return ""
	}
	return fmt.Sprintf(swarmAgentForbiddenMessage, kit.Ternary(managed, "the manager's own environment", "environment "+remote.Name))
}

func (s *Service) CanUpgrade(ctx context.Context) (bool, error) {
	if !selfcontainer.RunningInContainer() {
		_, err := standaloneExecutable()
		return err == nil, err
	}
	dockerClient, err := s.dockerService.GetClient(ctx)
	if errors.Is(err, common.ErrLocalDockerDisabled) {
		return false, err
	}
	if err != nil {
		return false, errors.New("docker socket is not accessible")
	}
	self, inspectErr := selfcontainer.InspectCurrentArcaneContainer(ctx, dockerClient)
	if inspectErr != nil {
		return false, errors.New("arcane is not running in a Docker container")
	}
	containerLabels := kit.FromPtr(self.Config).Labels
	if labels.IsSwarmTask(containerLabels) {
		managerErr := s.requireSwarmManager(ctx)
		return managerErr == nil, managerErr
	}
	if unit := types.QuadletUnit(containerLabels); unit != "" {
		return false, fmt.Errorf("arcane runs from the Quadlet unit %s; update it with podman auto-update instead", unit)
	}
	return true, nil
}

// A zero-value target resolves the image from the version check; an explicit target is used as-is.
func (s *Service) TriggerUpgradeViaCLI(ctx context.Context, user types.Actor, target updater.SelfUpdateTarget) (string, error) {
	prepared, err := s.prepareUpgrade(ctx, user, target, "")
	if err != nil {
		return "", err
	}
	return s.runPreparedUpgrade(ctx, prepared)
}

func (s *Service) TriggerUpgradeAsync(ctx context.Context, user types.Actor, targetVersion string) error {
	prepared, err := s.prepareUpgrade(ctx, user, updater.SelfUpdateTarget{}, targetVersion)
	if err != nil {
		return err
	}
	localSettings := s.settingsService.GetSettingsConfig()
	runTimeout := timeouts.GetDuration(localSettings.DockerImagePullTimeout.AsInt(), timeouts.DefaultDockerImagePull) + time.Minute
	runCtx, cancel := context.WithTimeout(activity.ActivityRuntimeContext(ctx, nil), runTimeout)
	go func() {
		defer cancel()
		_, runPreparedUpgradeErr := s.runPreparedUpgrade(runCtx, prepared)
		if runPreparedUpgradeErr == nil {
			return
		}
		slog.ErrorContext(ctx, "Background self-upgrade failed", "error", runPreparedUpgradeErr, "toVersion", prepared.toVersion)
		eventCtx, eventCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer eventCancel()
		if _, createEventErr := s.eventService.CreateEvent(eventCtx, eventInternal.CreateEventRequest{
			Type:        eventInternal.EventTypeSystemUpgrade,
			Severity:    eventInternal.EventSeverityError,
			Title:       "Self-upgrade failed",
			Description: runPreparedUpgradeErr.Error(),
			UserID:      new(user.ID),
			Username:    new(user.Username),
			Metadata:    prepared.metadata,
		}); createEventErr != nil {
			slog.WarnContext(eventCtx, "Failed to log self-upgrade failure event", "error", createEventErr)
		}
	}()
	return nil
}

func (s *Service) prepareUpgrade(ctx context.Context, user types.Actor, target updater.SelfUpdateTarget, targetVersion string) (prepared *preparedUpgrade, err error) {
	if !s.upgrading.CompareAndSwap(false, true) {
		return nil, common.Classify(common.ErrUpgradeInProgress, errors.New("an upgrade is already in progress"))
	}
	defer func() {
		if err != nil {
			s.upgrading.Store(false)
		}
	}()

	if strings.TrimSpace(target.ContainerID) == "" && !selfcontainer.RunningInContainer() {
		return s.prepareStandaloneUpgrade(ctx, user, targetVersion)
	}

	dockerClient, err := s.dockerService.GetClient(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to Docker: %w", err)
	}
	runningUpgraders, err := s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.ContainerListResult, error) {
		return cli.ContainerList(ctx, mobyClient.ContainerListOptions{
			Filters: make(mobyClient.Filters).Add("label", selfcontainer.LabelArcaneUpgrader+"=true").Add("status", "running"),
		})
	})
	if err != nil {
		return nil, fmt.Errorf("check for running upgraders: %w", err)
	}
	if len(runningUpgraders.Items) > 0 {
		return nil, common.Classify(common.ErrUpgradeInProgress, errors.New("an upgrader container is already running"))
	}
	current, err := func() (mobyContainer.InspectResponse, error) {
		containerID := strings.TrimSpace(target.ContainerID)
		if containerID == "" {
			self, inspectErr := selfcontainer.InspectCurrentArcaneContainer(ctx, dockerClient)
			if inspectErr != nil {
				return mobyContainer.InspectResponse{}, errors.New("get current container: arcane is not running in a Docker container")
			}
			return *self, nil
		}
		inspect, inspectErr := s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.ContainerInspectResult, error) {
			return compat.ContainerInspectWithCompatibility(ctx, cli, containerID, mobyClient.ContainerInspectOptions{})
		})
		if inspectErr == nil {
			return inspect.Container, nil
		}
		containers, listErr := s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.ContainerListResult, error) {
			return cli.ContainerList(ctx, mobyClient.ContainerListOptions{All: true})
		})
		if listErr != nil {
			return mobyContainer.InspectResponse{}, fmt.Errorf("inspect container: %w", listErr)
		}
		idx := slices.IndexFunc(containers.Items, func(c mobyContainer.Summary) bool { return strings.HasPrefix(c.ID, containerID) })
		if idx < 0 {
			return mobyContainer.InspectResponse{}, fmt.Errorf("inspect container: %w", common.Classify(common.ErrNotFound, errors.New("could not find Arcane container")))
		}
		if inspect, inspectErr = s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.ContainerInspectResult, error) {
			return compat.ContainerInspectWithCompatibility(ctx, cli, containers.Items[idx].ID, mobyClient.ContainerInspectOptions{})
		}); inspectErr != nil {
			return mobyContainer.InspectResponse{}, fmt.Errorf("inspect container: %w", inspectErr)
		}
		return inspect.Container, nil
	}()
	if err != nil {
		return nil, err
	}
	config := kit.FromPtr(current.Config)
	if labels.IsSwarmTask(config.Labels) {
		return s.prepareSwarmUpgrade(ctx, user, current, target, targetVersion)
	}
	if unit := types.QuadletUnit(config.Labels); unit != "" {
		return nil, fmt.Errorf("systemd unit %s: %w", unit, common.ErrContainerQuadletManaged)
	}

	containerName := strings.TrimPrefix(current.Name, "/")

	info := kit.FromPtr(s.versionService.GetAppVersionInfo(ctx, false))
	targetImage := strings.TrimSpace(target.NewImageRef)
	if targetImage == "" {
		// A blank target resolves against the version check; a manager-supplied version outranks this instance's own.
		if targetImage, err = resolveSelfUpgradeTargetImage(config.Image, &types.VersionInfo{
			NewestVersion: cmp.Or(strings.TrimSpace(targetVersion), info.NewestVersion),
			NewestDigest:  info.NewestDigest,
		}); err != nil {
			return nil, fmt.Errorf("resolve upgrade target image: %w", err)
		}
	}
	targetImage, saveCompose, err := s.configuredTargetImage(ctx, current, targetImage)
	if err != nil {
		return nil, err
	}
	pullImage := cmp.Or(strings.TrimSpace(target.PullImageRef), targetImage)

	metadata := database.JSON{
		"action":        "system_upgrade_cli",
		"containerId":   current.ID,
		"containerName": containerName,
		"method":        "cli",
		"targetImage":   targetImage,
		"pullImage":     pullImage,
		"fromVersion":   info.CurrentVersion,
	}
	if logUserEventErr := s.eventService.LogUserEvent(ctx, eventInternal.EventTypeSystemUpgrade, user.ID, user.Username, metadata); logUserEventErr != nil {
		slog.WarnContext(ctx, "Failed to log upgrade event", "error", logUserEventErr)
	}

	toVersion := cmp.Or(strings.TrimSpace(targetVersion), info.NewestVersion, info.NewestDigest, targetImage)
	s.progress.start(info.CurrentVersion, toVersion)
	return &preparedUpgrade{
		dockerClient:  dockerClient,
		current:       current,
		metadata:      metadata,
		containerName: containerName,
		binaryPath: func() string {
			switch {
			case strings.EqualFold(current.Platform, "windows"):
				return windowsAgentBinaryPath
			case labels.IsArcaneAgentContainer(config.Labels):
				return "/app/arcane-agent"
			default:
				return "/app/arcane"
			}
		}(),
		targetImage: targetImage,
		pullImage:   pullImage,
		fromVersion: info.CurrentVersion,
		toVersion:   toVersion,
		saveCompose: saveCompose,
	}, nil
}

func (s *Service) requireSwarmManager(ctx context.Context) error {
	info, err := s.dockerService.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.SystemInfoResult, error) {
		return cli.Info(ctx, mobyClient.InfoOptions{})
	})
	if err != nil {
		return fmt.Errorf("check for a Swarm manager node: %w", err)
	}
	if !info.Info.Swarm.ControlAvailable {
		return fmt.Errorf("this node is not a Swarm manager: %w", common.ErrSwarmSelfUpgrade)
	}
	return nil
}

func (s *Service) inspectSwarmService(ctx context.Context, serviceID string) (mobySwarm.Service, error) {
	result, err := s.dockerService.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.ServiceInspectResult, error) {
		return cli.ServiceInspect(ctx, serviceID, mobyClient.ServiceInspectOptions{})
	})
	if err != nil {
		return mobySwarm.Service{}, fmt.Errorf("inspect Swarm service %s: %w", serviceID, err)
	}
	if result.Service.Spec.TaskTemplate.ContainerSpec == nil {
		return mobySwarm.Service{}, fmt.Errorf("service %s does not run a container", serviceID)
	}
	return result.Service, nil
}

func (s *Service) prepareSwarmUpgrade(
	ctx context.Context,
	user types.Actor,
	current mobyContainer.InspectResponse,
	target updater.SelfUpdateTarget,
	targetVersion string,
) (*preparedUpgrade, error) {
	if err := s.requireSwarmManager(ctx); err != nil {
		return nil, err
	}
	containerLabels := kit.FromPtr(current.Config).Labels
	if s.agentEnabled || labels.IsArcaneAgentContainer(containerLabels) {
		// Callers without permissions in the context, such as scheduled updates, are refused too.
		permissions, _ := middleware.PermissionsFromContext(ctx)
		if !permissions.Allows(authz.PermSwarmServicesUpdate, environmentInternal.LocalEnvironmentID) {
			return nil, common.Classify(common.ErrForbidden, fmt.Errorf(swarmAgentForbiddenMessage, "this environment"))
		}
	}
	serviceID, _ := labels.Lookup(containerLabels, labels.LabelSwarmServiceID)
	serviceName, _ := labels.Lookup(containerLabels, labels.LabelSwarmServiceName)
	service, err := s.inspectSwarmService(ctx, cmp.Or(strings.TrimSpace(serviceID), strings.TrimSpace(serviceName)))
	if err != nil {
		return nil, err
	}

	info := kit.FromPtr(s.versionService.GetAppVersionInfo(ctx, false))
	targetImage := strings.TrimSpace(target.NewImageRef)
	if targetImage == "" {
		// Swarm pins the tag to a digest; only the bare tag resolves to a newer image.
		if targetImage, err = resolveSelfUpgradeTargetImage(swarm.TagOnlyImage(service.Spec.TaskTemplate.ContainerSpec.Image), &types.VersionInfo{
			NewestVersion: cmp.Or(strings.TrimSpace(targetVersion), info.NewestVersion),
			NewestDigest:  info.NewestDigest,
		}); err != nil {
			return nil, fmt.Errorf("resolve upgrade target image: %w", err)
		}
	}

	metadata := database.JSON{
		"action":      "system_upgrade_swarm",
		"method":      "swarm",
		"containerId": current.ID,
		"serviceId":   service.ID,
		"serviceName": service.Spec.Name,
		"targetImage": targetImage,
		"fromVersion": info.CurrentVersion,
	}
	if logUserEventErr := s.eventService.LogUserEvent(ctx, eventInternal.EventTypeSystemUpgrade, user.ID, user.Username, metadata); logUserEventErr != nil {
		slog.WarnContext(ctx, "Failed to log upgrade event", "error", logUserEventErr)
	}

	toVersion := cmp.Or(strings.TrimSpace(targetVersion), info.NewestVersion, info.NewestDigest, targetImage)
	s.progress.start(info.CurrentVersion, toVersion)
	return &preparedUpgrade{
		current:     current,
		metadata:    metadata,
		serviceID:   service.ID,
		targetImage: targetImage,
		fromVersion: info.CurrentVersion,
		toVersion:   toVersion,
	}, nil
}

// updateSwarmService returns once the outcome is known; normally Swarm replaces this process first.
func (s *Service) updateSwarmService(ctx context.Context, prepared *preparedUpgrade) (string, error) {
	service, err := s.inspectSwarmService(ctx, prepared.serviceID)
	if err != nil {
		return "", err
	}
	update, err := s.startSwarmUpdate(ctx, service, prepared.targetImage, func(line string) {
		s.progress.emit(types.UpgradeProgressEventLog, 0, line)
	})
	if err != nil {
		return "", err
	}
	s.progress.emit(types.UpgradeProgressEventStage, pullPercentCeiling, string(UpgradeStageUpgrading))

	ctx, cancel := context.WithTimeout(ctx, upgradeJobManagerWatchTimeout)
	defer cancel()
	// Swarm creates each task's container from the image pinned in the service spec.
	_, runningDigest, _ := strings.Cut(kit.FromPtr(prepared.current.Config).Image, "@")
	var reported mobySwarm.UpdateStatus
	var completedAt time.Time
	for {
		current, inspectErr := s.inspectSwarmService(ctx, service.ID)
		if inspectErr != nil {
			slog.WarnContext(ctx, "Failed to check the Swarm service update", "service", service.Spec.Name, "error", inspectErr)
		} else {
			status, upToDate, stopErr := update.check(current, runningDigest)
			if status.State != reported.State || status.Message != reported.Message {
				reported = status
				s.progress.emit(types.UpgradeProgressEventLog, 0, swarmStatusLine(status))
			}
			if stopErr != nil {
				return "", stopErr
			}
			if upToDate {
				s.progress.emit(types.UpgradeProgressEventLog, 0, fmt.Sprintf("Swarm service %s is %s", service.Spec.Name, upgraderUnchangedMessage))
				s.progress.finish("")
				return "", nil
			}
			if status.State == mobySwarm.UpdateStateCompleted {
				completedAt = cmp.Or(completedAt, time.Now())
				if time.Since(completedAt) >= upgradeJobManagerNoRestartGrace {
					return s.confirmSwarmReplacement(ctx, prepared)
				}
			}
		}
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return "", fmt.Errorf("timed out waiting for Swarm to replace Arcane in service %s", service.Spec.Name)
			}
			// Swarm is stopping this process: the new task settles the outcome.
			return service.ID, nil
		case <-time.After(swarmServicePollInterval):
		}
	}
}

func (s *Service) startSwarmUpdate(ctx context.Context, service mobySwarm.Service, targetImage string, log func(string)) (swarmUpdate, error) {
	spec := service.Spec
	update := swarmUpdate{
		previousStatus: service.UpdateStatus,
		serviceID:      service.ID,
	}
	slog.InfoContext(ctx, "Updating Swarm service", "service", spec.Name, "image", targetImage)
	log(fmt.Sprintf(`time=%s level=INFO msg="Updating Swarm service" service=%q image=%q`, time.Now().UTC().Format(time.RFC3339Nano), spec.Name, targetImage))

	registryAuth, err := s.registryService.GetRegistryAuthForImage(ctx, targetImage)
	if err != nil {
		slog.WarnContext(ctx, "Failed to resolve registry credentials for the Swarm service image; continuing anonymously", "image", targetImage, "error", err)
	}
	// Swarm accepts an image it cannot resolve and stops the healthy task before the pull fails.
	resolved, err := s.dockerService.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.DistributionInspectResult, error) {
		return cli.DistributionInspect(ctx, targetImage, mobyClient.DistributionInspectOptions{EncodedRegistryAuth: registryAuth})
	})
	if err != nil {
		return swarmUpdate{}, fmt.Errorf("could not resolve %s in its registry, so the Swarm service was not changed: %w", targetImage, err)
	}
	pinned, err := reference.ParseNormalizedNamed(targetImage)
	if err != nil {
		return swarmUpdate{}, fmt.Errorf("parse target image %q: %w", targetImage, err)
	}
	if _, isDigested := pinned.(reference.Digested); !isDigested {
		pinned, err = reference.WithDigest(reference.TagNameOnly(pinned), resolved.Descriptor.Digest)
		if err != nil {
			return swarmUpdate{}, fmt.Errorf("pin %s to its digest: %w", targetImage, err)
		}
	}
	spec.TaskTemplate.ContainerSpec.Image = reference.FamiliarString(pinned) // keep: Swarm needs the rest of the inspected spec back unchanged
	updated, err := s.dockerService.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.ServiceUpdateResult, error) {
		return cli.ServiceUpdate(ctx, service.ID, mobyClient.ServiceUpdateOptions{
			Version:             service.Version,
			Spec:                spec,
			EncodedRegistryAuth: registryAuth,
			QueryRegistry:       true,
		})
	})
	if err != nil {
		return swarmUpdate{}, fmt.Errorf("update Swarm service %s: %w", spec.Name, err)
	}
	for _, warning := range updated.Warnings {
		slog.WarnContext(ctx, "Swarm service update warning", "service", spec.Name, "warning", warning)
		log(fmt.Sprintf(`time=%s level=WARN msg=%q`, time.Now().UTC().Format(time.RFC3339Nano), warning))
	}
	return update, nil
}

// check reads this update's status; an unchanged status still describes the previous update.
// An unchanged image does not mean up to date: an earlier rollout may have stopped before reaching this task.
func (u swarmUpdate) check(current mobySwarm.Service, runningDigest string) (status mobySwarm.UpdateStatus, upToDate bool, err error) {
	if !reflect.DeepEqual(current.UpdateStatus, u.previousStatus) {
		status = kit.FromPtr(current.UpdateStatus)
	}
	if slices.Contains([]mobySwarm.UpdateState{
		mobySwarm.UpdateStatePaused,
		mobySwarm.UpdateStateRollbackStarted,
		mobySwarm.UpdateStateRollbackPaused,
		mobySwarm.UpdateStateRollbackCompleted,
	}, status.State) {
		return status, false, fmt.Errorf("swarm stopped the update (%s): %s", status.State, status.Message)
	}
	_, specDigest, pinned := strings.Cut(current.Spec.TaskTemplate.ContainerSpec.Image, "@")
	return status, pinned && specDigest == runningDigest, nil
}

func swarmStatusLine(status mobySwarm.UpdateStatus) string {
	return fmt.Sprintf(`time=%s level=INFO msg="Swarm service update" state=%q status=%q`, time.Now().UTC().Format(time.RFC3339Nano), status.State, status.Message)
}

// The updater can also target another Arcane container on this node, which Swarm replaces while this process lives on.
func (s *Service) confirmSwarmReplacement(ctx context.Context, prepared *preparedUpgrade) (string, error) {
	old, err := s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.ContainerInspectResult, error) {
		return compat.ContainerInspectWithCompatibility(ctx, cli, prepared.current.ID, mobyClient.ContainerInspectOptions{})
	})
	if err != nil && !errdefs.IsNotFound(err) {
		return "", fmt.Errorf("check whether Swarm replaced Arcane: %w", err)
	}
	if kit.FromPtr(old.Container.State).Running {
		return "", errors.New("the Swarm service update completed, but Arcane was not restarted")
	}
	s.progress.finish("")
	return prepared.serviceID, nil
}

func (s *Service) runPreparedUpgrade(ctx context.Context, prepared *preparedUpgrade) (_ string, err error) {
	defer s.upgrading.Store(false)
	defer func() {
		if err != nil {
			s.progress.finish(err.Error())
		}
	}()
	s.progress.emit(types.UpgradeProgressEventStage, 0, string(UpgradeStagePulling))
	if prepared.executable != "" {
		return s.replaceExecutable(ctx, prepared)
	}
	if prepared.serviceID != "" {
		return s.updateSwarmService(ctx, prepared)
	}

	// The upgrader runs from the target image, so the upgrade CLI is the new version.
	dockerClient := prepared.dockerClient
	slog.InfoContext(ctx, "Pulling upgrader image", "containerName", prepared.containerName, "image", prepared.pullImage)
	s.progress.emit(types.UpgradeProgressEventLog, 0, fmt.Sprintf(`time=%s level=INFO msg="Pulling image" image=%q`,
		time.Now().UTC().Format(time.RFC3339Nano), prepared.pullImage))

	localSettings := s.settingsService.GetSettingsConfig()
	pullCtx, pullCancel := context.WithTimeout(ctx, timeouts.GetDuration(localSettings.DockerImagePullTimeout.AsInt(), timeouts.DefaultDockerImagePull))
	defer pullCancel()

	registryAuth, err := s.registryService.GetRegistryAuthForImage(pullCtx, prepared.pullImage)
	if err != nil {
		slog.WarnContext(ctx, "Failed to resolve registry credentials for upgrader image; pulling anonymously", "image", prepared.pullImage, "error", err)
	}
	if pullErr := s.reportPull(pullCtx, dockerClient, prepared.pullImage, registryAuth); pullErr != nil {
		if errors.Is(pullCtx.Err(), context.DeadlineExceeded) {
			return "", fmt.Errorf("upgrader image pull timed out for %s (increase DOCKER_IMAGE_PULL_TIMEOUT or setting)", prepared.pullImage)
		}
		return "", fmt.Errorf("pull upgrader image: %w", pullErr)
	}
	slog.InfoContext(ctx, "Upgrader image pulled successfully", "image", prepared.pullImage)
	if prepared.saveCompose != nil {
		prepared.saveCompose(ctx)
	}

	// Mount /app/data from the current container so upgrade logs persist.
	dataBinds, dataMounts := upgradeDataMounts(prepared.current)
	if len(dataBinds)+len(dataMounts) == 0 {
		slog.WarnContext(ctx, "Could not detect /app/data mount; upgrader logs may not persist")
	} else {
		slog.DebugContext(ctx, "Mounting /app/data into upgrader container", "binds", dataBinds, "mounts", dataMounts)
	}

	dockerHost, err := s.dockerService.DockerHost()
	if err != nil {
		return "", err
	}
	containerEnv, runtimeMounts, networkMode, err := s.resolveRuntimeOptions(
		ctx,
		dockerHost,
		&prepared.current,
		func(ctx context.Context, containerPath string) (string, error) {
			return selfcontainer.GetHostPathForContainerPath(ctx, dockerClient, containerPath)
		},
		selfcontainer.RunningInContainer,
		func(ctx context.Context, inspect *mobyContainer.InspectResponse, dockerHost string) string {
			return docker.SelectDockerHostReachableNetworkMode(ctx, dockerClient, inspect, dockerHost)
		},
	)
	if err != nil {
		return "", fmt.Errorf("resolve upgrader docker runtime: %w", err)
	}

	upgradeCmd := []string{prepared.binaryPath, "upgrade", "--container", prepared.containerName}
	if prepared.targetImage != "" {
		upgradeCmd = append(upgradeCmd, "--image", prepared.targetImage)
	}
	if prepared.pullImage != prepared.targetImage {
		upgradeCmd = append(upgradeCmd, "--pull-image", prepared.pullImage)
	}

	if s.keepUpgrader {
		slog.InfoContext(ctx, "Keeping upgrader container after exit (ARCANE_UPGRADE_KEEP_CONTAINER=true)")
	}

	// Inherit the security context (SELinux label, privileged) that lets Arcane reach the socket on hardened hosts.
	securityOpt := selfcontainer.HelperSecurityOpt(ctx, prepared.current.HostConfig, func(ctx context.Context) (mobyClient.SystemInfoResult, error) {
		return s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.SystemInfoResult, error) {
			return cli.Info(ctx, mobyClient.InfoOptions{})
		})
	})

	upgraderName := fmt.Sprintf("%s-upgrader-%d", prepared.containerName, time.Now().Unix())
	resp, err := s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.ContainerCreateResult, error) {
		return cli.ContainerCreate(ctx, mobyClient.ContainerCreateOptions{
			Config: &mobyContainer.Config{
				Image: prepared.pullImage,
				Cmd:   upgradeCmd,
				// Root for the Docker socket; Windows images already run as ContainerAdministrator.
				User: kit.Ternary(strings.EqualFold(prepared.current.Platform, "windows"), "", "0:0"),
				Env:  containerEnv,
				Labels: map[string]string{
					selfcontainer.LabelArcaneUpgrader: "true",
					"com.getarcaneapp.arcane":         "true",
				},
			},
			HostConfig: &mobyContainer.HostConfig{
				AutoRemove:  !s.keepUpgrader,
				Binds:       dataBinds,
				Mounts:      slices.Concat(runtimeMounts, dataMounts),
				NetworkMode: networkMode,
				SecurityOpt: securityOpt,
				Privileged:  kit.FromPtr(prepared.current.HostConfig).Privileged,
				// Windows only mounts the engine named pipe under process isolation.
				Isolation: kit.FromPtr(prepared.current.HostConfig).Isolation,
			},
			NetworkingConfig: selfcontainer.UpgraderNetworking(networkMode),
			Name:             upgraderName,
		})
	})
	if err != nil {
		return "", fmt.Errorf("create upgrader container: %w", err)
	}

	if _, containerStartErr := s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.ContainerStartResult, error) {
		return cli.ContainerStart(ctx, resp.ID, mobyClient.ContainerStartOptions{})
	}); containerStartErr != nil {
		_, _ = s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.ContainerRemoveResult, error) {
			return cli.ContainerRemove(ctx, resp.ID, mobyClient.ContainerRemoveOptions{Force: true})
		})
		return "", fmt.Errorf("start upgrader container: %w", containerStartErr)
	}

	slog.InfoContext(ctx, "Upgrade container started", "upgraderId", resp.ID[:12], "upgraderName", upgraderName)
	s.progress.emit(types.UpgradeProgressEventStage, pullPercentCeiling, string(UpgradeStageUpgrading))
	go s.followUpgrader(context.WithoutCancel(ctx), resp.ID)
	return resp.ID, nil
}

func (s *Service) reportPull(ctx context.Context, dockerClient *mobyClient.Client, image, registryAuth string) error {
	lines, writer := io.Pipe()
	defer func() { _ = lines.Close() }()
	go func() {
		_ = writer.CloseWithError(errors.Join(imageref.Pull(ctx, dockerClient, image, mobyClient.ImagePullOptions{RegistryAuth: registryAuth}, writer)))
	}()
	layers := map[string]bool{}
	scanner := bufio.NewScanner(lines)
	for scanner.Scan() {
		line := scanner.Text()
		s.progress.emit(types.UpgradeProgressEventLog, trackPullLine(layers, line), line)
	}
	return scanner.Err()
}

func (s *Service) followUpgrader(ctx context.Context, upgraderID string) {
	ctx, cancel := context.WithTimeout(ctx, upgradeJobManagerWatchTimeout)
	defer cancel()
	lines := make(chan string, progressFeedBuffer)
	go func() {
		defer close(lines)
		err := func() error {
			dockerClient, err := s.dockerService.GetClient(ctx)
			if err != nil {
				return err
			}
			logs, err := dockerClient.ContainerLogs(ctx, upgraderID, mobyClient.ContainerLogsOptions{
				ShowStdout: true,
				ShowStderr: true,
				Follow:     true,
			})
			if err != nil {
				return err
			}
			defer func() { _ = logs.Close() }()
			return docker.StreamMultiplexedLogs(ctx, logs, lines)
		}()
		if err != nil {
			slog.DebugContext(ctx, "Cannot follow upgrader logs", "upgraderId", upgraderID, "error", err)
			s.progress.emit(types.UpgradeProgressEventLog, 0, "Upgrader logs are unavailable; waiting for the upgrade to finish")
		}
	}()
	exit, exitCode := upgraderExitUnobserved, int64(0)
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		exit, exitCode = s.waitForUpgrader(ctx, upgraderID)
	}()
	for line := range lines {
		s.progress.emit(parseUpgraderLine(line))
	}
	<-exited
	select {
	case <-ctx.Done():
	case <-time.After(upgradeJobManagerNoRestartGrace):
	}
	switch exit {
	case upgraderExitSucceeded:
		s.progress.finish("")
	case upgraderExitFailed:
		s.progress.finish(fmt.Sprintf("Upgrader exited with code %d", exitCode))
	default:
		s.progress.finish("Upgrader exited without restarting Arcane")
	}
}

// A tag change also returns the Compose edit to save before the upgrader starts.
func (s *Service) configuredTargetImage(ctx context.Context, current mobyContainer.InspectResponse, targetImage string) (string, func(context.Context), error) {
	// Digest targets cannot be written as Compose tags.
	if refs.NormalizeImageUpdateRef(targetImage) == "" || current.Config == nil {
		return targetImage, nil, nil
	}
	runtimeRef := current.Config.Image
	projectName, serviceName := docker.ComposeProjectLabel(current.Config.Labels), docker.ComposeServiceLabel(current.Config.Labels)
	if projectName == "" || serviceName == "" {
		return refs.PreserveConfiguredRef(runtimeRef, targetImage), nil, nil
	}
	projectID, composeRef, err := s.projectService.ComposeServiceImage(ctx, projectName, serviceName)
	if errors.Is(err, common.ErrNotFound) {
		return refs.PreserveConfiguredRef(runtimeRef, targetImage), nil, nil
	}
	if err != nil {
		return "", nil, fmt.Errorf("resolve Compose service %s/%s: %w", projectName, serviceName, err)
	}
	selected := refs.PreserveConfiguredRef(composeRef, targetImage)
	normalizedCompose := refs.NormalizeImageUpdateRef(composeRef)
	if normalizedCompose == refs.NormalizeImageUpdateRef(targetImage) {
		return selected, nil, nil
	}
	if normalizedCompose != refs.NormalizeImageUpdateRef(runtimeRef) {
		return "", nil, fmt.Errorf("compose service %s/%s image %s does not match running image %s", projectName, serviceName, composeRef, runtimeRef)
	}
	changes := map[string]updater.ServiceImageChange{serviceName: {ExpectedRef: runtimeRef, TargetRef: selected}}
	return selected, func(ctx context.Context) {
		if _, saveErr := s.projectService.SaveProjectServiceImages(ctx, projectID, changes); saveErr != nil {
			slog.WarnContext(ctx, "Compose image not updated for self-upgrade; update it manually", "project", projectName, "service", serviceName, "image", selected, "error", saveErr)
		}
	}, nil
}

func resolveSelfUpgradeTargetImage(currentImageRef string, info *types.VersionInfo) (string, error) {
	currentImageRef = strings.TrimSpace(currentImageRef)
	if currentImageRef == "" {
		return "", errors.New("running container has no image reference to upgrade from")
	}

	parsed, err := reference.Parse(currentImageRef)
	if err != nil {
		return "", fmt.Errorf("parse current image reference %q: %w", currentImageRef, err)
	}
	named, ok := parsed.(reference.Named)
	if !ok {
		return "", fmt.Errorf("current image reference %q is not a named image", currentImageRef)
	}

	newest := kit.FromPtr(info)
	newestDigest, newestVersion := strings.TrimSpace(newest.NewestDigest), strings.TrimSpace(newest.NewestVersion)

	if _, isDigested := parsed.(reference.Digested); isDigested {
		if newestDigest == "" {
			return "", errors.New("image is digest-pinned but no newest digest could be resolved; refusing an upgrade that could not move it")
		}
		targetDigest := digest.Digest(newestDigest)
		if validateErr := targetDigest.Validate(); validateErr != nil {
			return "", fmt.Errorf("resolved newest digest %q is not a valid digest: %w", newestDigest, validateErr)
		}
		withDigest, withDigestErr := reference.WithDigest(named, targetDigest)
		if withDigestErr != nil {
			return "", fmt.Errorf("build target reference for %q: %w", named.Name(), withDigestErr)
		}
		return withDigest.String(), nil
	}

	tagged, isTagged := parsed.(reference.Tagged)
	if !isTagged || !exactReleaseTag.MatchString(tagged.Tag()) {
		// The pull re-resolves a mutable channel, so keeping the reference advances the digest in place.
		return currentImageRef, nil
	}

	if newestVersion == "" {
		return "", fmt.Errorf("running exact release %q but the newest release could not be resolved", tagged.Tag())
	}
	newestTag := kit.EnsurePrefix(newestVersion, "v")
	if !semver.IsValid(newestTag) {
		return "", fmt.Errorf("resolved newest version %q is not a valid semver release", newestVersion)
	}
	if semver.Compare(newestTag, tagged.Tag()) < 0 {
		return "", fmt.Errorf("newest release %q is older than the running %q; refusing to downgrade", newestVersion, tagged.Tag())
	}

	withTag, err := reference.WithTag(named, newestTag)
	if err != nil {
		return "", fmt.Errorf("build target reference for %q: %w", named.Name(), err)
	}
	return withTag.String(), nil
}

func (s *Service) StartUpgradeJob(ctx context.Context, user types.Actor, environmentIDs []string) (*database.UpgradeJob, error) {
	// Closes the in-process check-then-create window (e.g. a double-click); the job row is the durable guard.
	if !s.startingJob.CompareAndSwap(false, true) {
		return nil, errUpgradeJobInProgress
	}
	defer s.startingJob.Store(false)

	_, err := s.db.GetActiveUpgradeJob(ctx)
	if err == nil {
		return nil, errUpgradeJobInProgress
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("check for active upgrade job: %w", err)
	}

	remotes, err := s.environments.ListRemoteEnvironments(ctx)
	if err != nil {
		return nil, fmt.Errorf("list remote environments: %w", err)
	}
	agents := make([]remoteAgent, len(remotes))
	agentIDs := make([]string, len(remotes))
	for i, remote := range remotes {
		agents[i] = remoteAgent{ID: remote.ID, Name: remote.Name}
		agentIDs[i] = remote.ID
	}
	if !s.dockerService.LocalDockerEnabled() && selfcontainer.RunningInContainer() {
		// The manager cannot replace its own container without Docker: "update all" means every agent, and explicit targets drop the manager.
		if len(environmentIDs) == 0 {
			environmentIDs = agentIDs
		} else {
			environmentIDs = slices.DeleteFunc(slices.Clone(environmentIDs), func(id string) bool {
				return id == environmentInternal.LocalEnvironmentID
			})
		}
		if len(environmentIDs) == 0 {
			return nil, common.Classify(common.ErrValidation, errors.New("no agents to upgrade"))
		}
	}
	info := s.versionService.GetAppVersionInfo(ctx, false)
	results, err := seedUpgradeResults(environmentIDs, types.UpgradeJobResult{
		EnvironmentID:   environmentInternal.LocalEnvironmentID,
		EnvironmentName: s.environments.ResolveEnvironmentName(ctx, environmentInternal.LocalEnvironmentID),
		Status:          UpgradeResultStatusPending,
		FromVersion:     info.CurrentVersion,
		ToVersion:       cmp.Or(info.NewestVersion, info.NewestDigest, info.CurrentVersion, info.CurrentDigest),
	}, agents)
	if err != nil {
		return nil, err
	}
	s.swarmUpdates.Clear()
	now := time.Now().UTC()
	job := &database.UpgradeJob{
		ID:                    uuid.New().String(),
		CreatedAt:             now,
		UpdatedAt:             &now,
		Status:                UpgradeJobStatusRunning,
		UserID:                user.ID,
		Username:              user.Username,
		ManagerVersionAtStart: info.CurrentVersion,
		ManagerDigestAtStart:  info.CurrentDigest,
		ManagerTargetVersion:  cmp.Or(info.NewestVersion, info.NewestDigest),
		Results:               results,
	}
	createUpgradeJobErr := s.db.CreateUpgradeJob(ctx, database.CreateUpgradeJobParams(*job))
	if database.IsDuplicateKeyError(createUpgradeJobErr) {
		return nil, errUpgradeJobInProgress
	}
	if createUpgradeJobErr != nil {
		return nil, fmt.Errorf("create upgrade job: %w", createUpgradeJobErr)
	}
	s.publishJob(ctx, *job)

	keyID, _ := ctx.Value(middleware.ContextKeyApiKeyID).(string)
	instanceID, submitErr := s.flow.Submit(ctx, s.upgradeJobWorkflow, upgradeJobInput{
		JobID: job.ID,
		KeyID: keyID,
	}, activity.StartRequest{})
	if submitErr != nil {
		s.markUpgradeJobFailed(context.WithoutCancel(ctx), job, fmt.Sprintf("failed to start upgrade job: %v", submitErr))
		return nil, fmt.Errorf("start upgrade job: %w", submitErr)
	}
	go s.watchUpgradeJob(context.WithoutCancel(ctx), job.ID, instanceID)
	slog.InfoContext(ctx, "Upgrade job started; upgrading agents first", "jobId", job.ID, "user", user.Username, "environments", len(job.Results))
	return job, nil
}

func (s *Service) watchUpgradeJob(ctx context.Context, jobID, instanceID string) {
	outcome, err := s.flow.Wait(ctx, s.upgradeJobWorkflow, instanceID)
	if err != nil || outcome.Status == types.RunStatusSucceeded {
		return
	}
	current, err := s.db.GetUpgradeJob(ctx, jobID)
	if err != nil || current.Status != UpgradeJobStatusRunning {
		return
	}
	s.markUpgradeJobFailed(ctx, &current, cmp.Or(outcome.Message, "upgrade job did not finish"))
}

func (s *Service) ResumeUpgradeJobOnStartup(ctx context.Context) {
	active, err := s.db.GetActiveUpgradeJob(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return
	}
	if err != nil {
		slog.WarnContext(ctx, "Failed to load pending upgrade job on startup", "error", err)
		return
	}
	job := &active

	info := s.versionService.GetAppVersionInfo(ctx, false)
	// A running job resumes with its workflow; one without a live workflow cannot resume, so fail it.
	if job.Status == UpgradeJobStatusRunning {
		standalone, standaloneErr := s.flow.Standalone(ctx)
		index := slices.IndexFunc(standalone, func(run types.SchedulerRun) bool { return run.JobID == upgradeJobWorkflowName })
		if standaloneErr == nil && index >= 0 && !upgradeLanded(job.ManagerVersionAtStart, job.ManagerDigestAtStart, "", info.CurrentVersion, info.CurrentDigest) {
			go s.watchUpgradeJob(context.WithoutCancel(ctx), job.ID, standalone[index].ID)
			return
		}
		s.markUpgradeJobFailed(ctx, job, "interrupted by manager restart")
		return
	}

	action := resolveResumeAction(job, info.CurrentVersion, info.CurrentDigest, time.Now())
	if action.markStale {
		s.markUpgradeJobFailed(ctx, job, "upgrade job is stale; manager did not restart in time")
		return
	}

	// The agents ran before the restart; only the manager row is left to settle.
	if manager := slices.IndexFunc(job.Results, func(r types.UpgradeJobResult) bool {
		return r.EnvironmentID == environmentInternal.LocalEnvironmentID
	}); manager >= 0 {
		lines, replayErr := readUpgradeLog(ctx, selfcontainer.UpgradeLogDirectory, job.CreatedAt)
		if replayErr != nil {
			slog.WarnContext(ctx, "upgrade job: failed to replay manager upgrade log", "jobId", job.ID, "error", replayErr)
		}
		sink := &progressSink{service: s, job: job, index: manager, baseSet: true}
		for _, line := range lines {
			sink.apply(ctx, types.UpgradeProgressEvent{
				Type:    types.UpgradeProgressEventLog,
				Message: line,
				At:      time.Now(),
				Replay:  true,
			})
		}
		sink.flush(ctx)
	}
	finalize := func() {
		rollout := s.awaitOwnRollout(ctx, info.SwarmServiceID)
		if ctx.Err() != nil {
			// Swarm may be rolling this process back: the next start settles the job.
			return
		}
		succeeded := action.managerSucceeded && rollout != mobySwarm.UpdateStateRollbackStarted && rollout != mobySwarm.UpdateStateRollbackCompleted
		s.finalizeUpgradeJob(ctx, job, kit.Ternary(succeeded, UpgradeResultStatusUpdated, UpgradeResultStatusFailed), info.CurrentVersion)
		slog.InfoContext(ctx, "Finalized upgrade job after manager restart", "jobId", job.ID, "managerUpgraded", succeeded)
	}
	if info.SwarmServiceID == "" {
		finalize()
		return
	}
	// Startup holds every standalone workflow until this function returns.
	go finalize()
}

// awaitOwnRollout waits while Swarm can still roll back the service this process runs in, and returns the last state seen.
// Only a Swarm manager node can tell; anywhere else it returns at once.
func (s *Service) awaitOwnRollout(ctx context.Context, serviceID string) mobySwarm.UpdateState {
	if serviceID == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, upgradeJobManagerWatchTimeout)
	defer cancel()
	var state mobySwarm.UpdateState
	for {
		// A failed check keeps the last state, so a brief error does not end the wait.
		if service, err := s.inspectSwarmService(ctx, serviceID); err != nil {
			slog.DebugContext(ctx, "Failed to check the rollout of this Swarm service", "serviceId", serviceID, "error", err)
		} else {
			state = kit.FromPtr(service.UpdateStatus).State
		}
		if state != mobySwarm.UpdateStateUpdating && state != mobySwarm.UpdateStateRollbackStarted {
			return state
		}
		select {
		case <-ctx.Done():
			return state
		case <-time.After(swarmServicePollInterval):
		}
	}
}

func resolveResumeAction(job *database.UpgradeJob, currentVersion, currentDigest string, now time.Time) resumeAction {
	if now.Sub(managerStartedAt(*job)) > upgradeJobStaleThreshold {
		return resumeAction{markStale: true}
	}
	return resumeAction{managerSucceeded: upgradeLanded(job.ManagerVersionAtStart, job.ManagerDigestAtStart, job.ManagerTargetVersion, currentVersion, currentDigest)}
}

func managerStartedAt(job database.UpgradeJob) time.Time {
	for _, row := range job.Results {
		if row.EnvironmentID == environmentInternal.LocalEnvironmentID && row.StageStartedAt != nil {
			return *row.StageStartedAt
		}
	}
	return job.CreatedAt
}

func upgradeLanded(fromVersion, fromDigest, target, currentVersion, currentDigest string) bool {
	versionChanged := fromVersion != "" && currentVersion != fromVersion
	// An agent whose Docker lookup failed reports no digest, which proves nothing.
	digestChanged := fromDigest != "" && currentDigest != "" && currentDigest != fromDigest
	onTarget := target != "" && (strings.TrimPrefix(currentVersion, "v") == strings.TrimPrefix(target, "v") || currentDigest == target)
	return versionChanged || digestChanged || onTarget
}

func (s *Service) discoverAgents(ctx context.Context, t flow.Task) (any, error) {
	var input upgradeJobInput
	if err := t.Payload(&input); err != nil {
		return nil, err
	}
	stored, err := s.db.GetUpgradeJob(ctx, input.JobID)
	if err != nil {
		return nil, fmt.Errorf("load upgrade job %s: %w", input.JobID, err)
	}
	agents := make([]remoteAgent, 0, len(stored.Results))
	for _, row := range stored.Results {
		if row.EnvironmentID != environmentInternal.LocalEnvironmentID {
			agents = append(agents, remoteAgent{ID: row.EnvironmentID, Name: row.EnvironmentName})
		}
	}
	return agents, nil
}

// A redelivered task skips an agent whose result is already terminal.
func (s *Service) upgradeAgentTask(ctx context.Context, t flow.Task) (_ any, err error) {
	var input upgradeJobInput
	var remote remoteAgent
	if decodeErr := errors.Join(t.Payload(&input), t.DecodeItem(&remote)); decodeErr != nil {
		return nil, decodeErr
	}
	defer s.acquireAgentSlot(ctx)()
	stored, err := s.db.GetUpgradeJob(ctx, input.JobID)
	if err != nil {
		return nil, fmt.Errorf("load upgrade job %s: %w", input.JobID, err)
	}
	job := &stored
	if job.Status != UpgradeJobStatusRunning {
		return nil, nil
	}
	if allowed, authorizeErr := s.authorizeUpgradeJob(ctx, job, input.KeyID, remote.ID); !allowed {
		return nil, authorizeErr
	}
	index := upsertPendingResult(job, remote.ID, remote.Name)
	result := &job.Results[index]
	if result.Status != UpgradeResultStatusPending && result.Status != UpgradeResultStatusUpdating {
		return nil, nil
	}
	// A saved starting or later stage means the trigger may have reached the agent; sending it again could start a second upgrader.
	// Only a later stage proves the agent accepted it.
	triggered := result.Status == UpgradeResultStatusUpdating && result.Stage != "" && result.Stage != UpgradeStageChecking
	unconfirmed := triggered && result.Stage == UpgradeStageStarting
	settle := func(status, message string) {
		*result = types.UpgradeJobResult{ //exhaustruct:enforce
			EnvironmentID:   result.EnvironmentID,
			EnvironmentName: result.EnvironmentName,
			Status:          status,
			FromVersion:     result.FromVersion,
			FromDigest:      result.FromDigest,
			ToVersion:       kit.Ternary(status == UpgradeResultStatusUpToDate, result.FromVersion, result.ToVersion),
			Stage:           result.Stage,
			StageStartedAt:  result.StageStartedAt,
			Percent:         kit.Ternary(slices.Contains([]string{UpgradeResultStatusUpdated, UpgradeResultStatusUpToDate}, status), 100, result.Percent),
			Logs:            result.Logs,
			Error:           message[:min(len(message), upgradeJobErrorMaxLen)],
		}
	}
	settle(UpgradeResultStatusUpdating, result.Error)
	if _, persistErr := s.saveResult(ctx, job, index); persistErr != nil {
		slog.WarnContext(ctx, "upgrade job: failed to persist updating status", "jobId", job.ID, "environmentId", remote.ID, "error", persistErr)
	}
	defer func() {
		*result = clearStage(*result)
		// Shutdown: leave the row updating at its stage so the redelivered task resumes it.
		if err = ctx.Err(); err != nil {
			return
		}
		if _, persistErr := s.saveResult(ctx, job, index); persistErr != nil {
			slog.WarnContext(ctx, "upgrade job: failed to persist progress", "jobId", job.ID, "environmentId", remote.ID, "error", persistErr)
		}
	}()

	var info types.VersionInfo
	if triggered {
		info = types.VersionInfo{
			CurrentVersion: result.FromVersion,
			CurrentDigest:  result.FromDigest,
		}
	} else {
		s.setUpdateStage(ctx, job, index, UpgradeStageChecking)
		versionCtx, cancel := context.WithTimeout(ctx, upgradeJobAgentRequestTimeout)
		checkErr := s.environments.ProxyJSONRequest(versionCtx, remote.ID, http.MethodGet, "/api/app/version?releaseNotes=false", nil, &info)
		cancel()
		if checkErr != nil {
			settle(upgradeJobAgentFailureStatus(checkErr), checkErr.Error())
			return nil, nil
		}
		// The manager's newest release outranks the agent's own check, so the recorded target tracks what was sent.
		managerNewest := strings.TrimSpace(s.versionService.GetAppVersionInfo(ctx, false).NewestVersion)
		newest := managerNewest
		if info.CurrentTag == "" && info.CurrentDigest == "" && (!semver.IsStable(newest) || semver.Compare(newest, info.NewestVersion) < 0) {
			newest = info.NewestVersion
		}
		info.NewestVersion = cmp.Or(newest, info.NewestVersion) // keep: versiontypes.Info is decoded by ProxyJSONRequest and has ~20 fields
		triggerBody, marshalErr := json.Marshal(TriggerUpgradeBody{TargetVersion: newest})
		if marshalErr != nil {
			slog.WarnContext(ctx, "upgrade job: failed to marshal trigger body", "environmentId", remote.ID, "error", marshalErr)
		}
		if info.AlreadyOnNewest() {
			*result = types.UpgradeJobResult{ //exhaustruct:enforce
				EnvironmentID:   result.EnvironmentID,
				EnvironmentName: result.EnvironmentName,
				Status:          UpgradeResultStatusUpToDate,
				FromVersion:     info.CurrentVersion,
				FromDigest:      info.CurrentDigest,
				ToVersion:       info.CurrentVersion,
				Stage:           result.Stage,
				StageStartedAt:  result.StageStartedAt,
				Percent:         100,
				Logs:            result.Logs,
				Error:           result.Error,
			}
			return nil, nil
		}
		// The saved starting stage keeps a replay from sending the trigger again, so the trigger waits on it.
		*result = types.UpgradeJobResult{ //exhaustruct:enforce
			EnvironmentID:   result.EnvironmentID,
			EnvironmentName: result.EnvironmentName,
			Status:          result.Status,
			FromVersion:     info.CurrentVersion,
			FromDigest:      info.CurrentDigest,
			ToVersion:       cmp.Or(info.NewestVersion, info.NewestDigest, info.CurrentVersion, info.CurrentDigest),
			Stage:           UpgradeStageStarting,
			StageStartedAt:  new(time.Now()),
			Percent:         0,
			Logs:            nil,
			Error:           result.Error,
		}
		if saved, saveErr := s.saveResult(ctx, job, index); !saved {
			settle(
				kit.Ternary(saveErr == nil, result.Status, UpgradeResultStatusFailed),
				kit.Ternary(saveErr == nil, result.Error, fmt.Sprintf("Could not save upgrade progress: %v", saveErr)),
			)
			return nil, nil
		}
		service, managed := s.agentSwarmService(ctx, info.SwarmServiceID)
		if info.SwarmServiceID != "" {
			// A failed lookup returns no permissions, which refuses.
			permissions, _ := s.roles.ResolveExecutionPermissions(ctx, job.UserID, input.KeyID)
			if refusal := swarmAgentRefusal(permissions, managed, remote); refusal != "" {
				settle(UpgradeResultStatusFailed, refusal)
				return nil, nil
			}
		}
		if managed {
			update, updateErr := s.updateAgentSwarmService(ctx, job.ID, service, managerNewest)
			if updateErr != nil {
				settle(UpgradeResultStatusFailed, updateErr.Error())
				return nil, nil
			}
			s.agentRollouts.Store(remote.ID, update)
			settle(s.confirmSwarmAgent(ctx, &progressSink{service: s, job: job, index: index}, update, info))
			return nil, nil
		}
		triggerCtx, cancel := context.WithTimeout(ctx, upgradeJobAgentRequestTimeout)
		resp, triggerErr := s.environments.ExecuteRemoteRequest(triggerCtx, remote.ID, http.MethodPost, "/api/agents/0/system/upgrade", triggerBody)
		cancel()
		if triggerErr == nil {
			triggerErr = resp.RequireSuccess()
		}
		if triggerErr != nil {
			settle(UpgradeResultStatusFailed, handlerutil.TranslateRemoteProxyError(triggerErr).Error())
			return nil, nil
		}
	}

	settle(s.confirmAgent(ctx, &progressSink{service: s, job: job, index: index, keepStage: unconfirmed}, info, triggered))
	return nil, nil
}

func (s *Service) confirmAgent(ctx context.Context, sink *progressSink, info types.VersionInfo, triggered bool) (string, string) {
	job, index, unconfirmed := sink.job, sink.index, sink.keepStage
	result := &job.Results[index]
	// An unconfirmed request keeps its starting stage, so another restart still knows nothing confirmed it.
	stage := func(next string) {
		if !unconfirmed {
			s.setUpdateStage(ctx, job, index, next)
		}
	}
	waitCtx, cancel := context.WithTimeout(ctx, upgradeJobConfirmTimeout)
	defer cancel()
	runtimeChanged, unsubscribe := s.environments.SubscribeRuntimeChanges()
	defer unsubscribe()
	for backoff := time.Second; waitCtx.Err() == nil; backoff = min(2*backoff, upgradeJobRedialMaxBackoff) {
		doneMessage, done, streamErr := s.followAgentProgress(waitCtx, result.EnvironmentID, sink)
		sink.flush(ctx)
		statusErr, _ := errors.AsType[*agent.StatusError](streamErr)
		legacy := slices.Contains([]int{http.StatusNotFound, http.StatusMethodNotAllowed}, kit.FromPtr(statusErr).StatusCode)
		if done || legacy {
			stage(UpgradeStageVerifying)
			versionCtx, versionCancel := context.WithTimeout(waitCtx, upgradeJobAgentRequestTimeout)
			var current types.VersionInfo
			streamErr = s.environments.ProxyJSONRequest(versionCtx, result.EnvironmentID, http.MethodGet, "/api/app/version?releaseNotes=false", nil, &current)
			versionCancel()
			if triggered && streamErr == nil {
				if service, ok := s.agentSwarmService(ctx, current.SwarmServiceID); ok {
					return s.confirmSwarmAgent(ctx, sink, resumedSwarmUpdate(service, job.CreatedAt), info)
				}
			}
			switch {
			case streamErr != nil:
			// An unconfirmed request proves nothing by the agent merely matching the target, so it needs a real change.
			case upgradeLanded(
				info.CurrentVersion,
				info.CurrentDigest,
				confirmableTarget(unconfirmed, result.ToVersion, info),
				current.CurrentVersion,
				current.CurrentDigest,
			):
				return UpgradeResultStatusUpdated, result.Error
			case done:
				unchanged := slices.ContainsFunc(result.Logs, func(line string) bool { return strings.Contains(line, upgraderUnchangedMessage) })
				return kit.Ternary(unchanged, UpgradeResultStatusUpToDate, UpgradeResultStatusFailed),
					kit.Ternary(unchanged, "", cmp.Or(doneMessage, "Agent finished the upgrade without changing version"))
			}
		}
		slog.DebugContext(ctx, "upgrade job: agent progress unavailable", "environmentId", result.EnvironmentID, "legacy", legacy, "error", streamErr)
		stage(kit.Ternary(streamErr == nil, UpgradeStageVerifying, UpgradeStageReconnecting))
		select {
		case <-waitCtx.Done():
		case <-runtimeChanged:
		case <-time.After(kit.Ternary(legacy, upgradeJobLegacyPollInterval, backoff)):
		}
	}
	if unconfirmed {
		return UpgradeResultStatusFailed, "Upgrade request was interrupted before the agent confirmed it"
	}
	return UpgradeResultStatusTriggered, result.Error
}

func confirmableTarget(unconfirmed bool, toVersion string, info types.VersionInfo) string {
	if unconfirmed || strings.TrimPrefix(toVersion, "v") == strings.TrimPrefix(info.CurrentVersion, "v") || toVersion == info.CurrentDigest {
		return ""
	}
	return toVersion
}

// agentSwarmService returns the service an agent reports only when this node can update it and it runs agents:
// the ID comes from the agent, and every agent service sets an agent token.
func (s *Service) agentSwarmService(ctx context.Context, serviceID string) (mobySwarm.Service, bool) {
	if serviceID == "" || serviceID == s.versionService.GetAppVersionInfo(ctx, false).SwarmServiceID {
		return mobySwarm.Service{}, false
	}
	service, err := s.inspectSwarmService(ctx, serviceID)
	if err != nil {
		slog.InfoContext(ctx, "upgrade job: this manager cannot update the agent's Swarm service", "serviceId", serviceID, "error", err)
		return mobySwarm.Service{}, false
	}
	return service, service.ID == serviceID && slices.ContainsFunc(service.Spec.TaskTemplate.ContainerSpec.Env, func(entry string) bool {
		return strings.HasPrefix(entry, "ARCANE_AGENT_TOKEN")
	})
}

func (s *Service) updateAgentSwarmService(ctx context.Context, jobID string, service mobySwarm.Service, managerNewest string) (swarmUpdate, error) {
	start, _ := s.swarmUpdates.LoadOrStore(swarmUpdateKey{jobID: jobID, serviceID: service.ID}, sync.OnceValues(func() (swarmUpdate, error) {
		return s.startAgentSwarmUpdate(ctx, service, managerNewest)
	}))
	return start.(func() (swarmUpdate, error))()
}

func (s *Service) startAgentSwarmUpdate(ctx context.Context, service mobySwarm.Service, managerNewest string) (swarmUpdate, error) {
	// Only the manager's own newest release counts: an agent must not choose the image of the others.
	targetImage, err := resolveSelfUpgradeTargetImage(swarm.TagOnlyImage(service.Spec.TaskTemplate.ContainerSpec.Image), &types.VersionInfo{NewestVersion: managerNewest})
	if err != nil {
		return swarmUpdate{}, fmt.Errorf("choose a release for Swarm service %s: %w. Enable update checks on this manager or use docker service update --image", service.Spec.Name, err)
	}
	var logs []string
	update, err := s.startSwarmUpdate(ctx, service, targetImage, func(line string) { logs = append(logs, line) })
	return swarmUpdate{ //exhaustruct:enforce
		previousStatus: update.previousStatus,
		serviceID:      update.serviceID,
		logs:           logs,
	}, err
}

// resumedSwarmUpdate follows an update an earlier process may have started. Sending it again would make
// the new image its own rollback target.
func resumedSwarmUpdate(service mobySwarm.Service, jobCreatedAt time.Time) swarmUpdate {
	startedAt := kit.FromPtr(service.UpdateStatus).StartedAt
	return swarmUpdate{
		previousStatus: kit.Ternary(startedAt != nil && startedAt.Before(jobCreatedAt), service.UpdateStatus, nil),
		serviceID:      service.ID,
	}
}

// confirmSwarmAgent waits for the rollout to end before trusting a new version, because a rollback takes it away again.
func (s *Service) confirmSwarmAgent(ctx context.Context, sink *progressSink, update swarmUpdate, info types.VersionInfo) (string, string) {
	row := &sink.job.Results[sink.index]
	target := confirmableTarget(sink.keepStage, row.ToVersion, info)
	for _, line := range update.logs {
		sink.apply(ctx, types.UpgradeProgressEvent{Type: types.UpgradeProgressEventLog, Message: line})
	}
	// Leave the manager's own upgrade time before the job counts as stale.
	ctx, cancel := context.WithDeadline(ctx, sink.job.CreatedAt.Add(upgradeJobStaleThreshold-upgradeJobManagerWatchTimeout))
	defer cancel()
	var reported mobySwarm.UpdateStatus
	var confirmBy time.Time
	for ctx.Err() == nil {
		var current types.VersionInfo
		versionCtx, versionCancel := context.WithTimeout(ctx, upgradeJobAgentRequestTimeout)
		versionErr := s.environments.ProxyJSONRequest(versionCtx, row.EnvironmentID, http.MethodGet, "/api/app/version?releaseNotes=false", nil, &current)
		versionCancel()
		landed := versionErr == nil && upgradeLanded(info.CurrentVersion, info.CurrentDigest, target, current.CurrentVersion, current.CurrentDigest)

		var status mobySwarm.UpdateStatus
		var upToDate bool
		var stopErr error
		service, inspectErr := s.inspectSwarmService(ctx, update.serviceID)
		if inspectErr == nil {
			status, upToDate, stopErr = update.check(service, current.CurrentDigest)
		}
		if status.State != "" && (status.State != reported.State || status.Message != reported.Message) {
			reported = status
			sink.apply(ctx, types.UpgradeProgressEvent{Type: types.UpgradeProgressEventLog, Message: swarmStatusLine(status)})
		}
		rolling := status.State == mobySwarm.UpdateStateUpdating
		switch {
		case inspectErr != nil:
			slog.WarnContext(ctx, "Failed to check the Swarm service update", "serviceId", update.serviceID, "error", inspectErr)
		case stopErr != nil && (!landed || status.State != mobySwarm.UpdateStatePaused):
			return UpgradeResultStatusFailed, stopErr.Error()
		case rolling:
			confirmBy = time.Time{}
		case landed:
			return UpgradeResultStatusUpdated, ""
		case upToDate:
			return UpgradeResultStatusUpToDate, ""
		case confirmBy.IsZero():
			confirmBy = time.Now().Add(upgradeJobConfirmTimeout)
		case time.Now().After(confirmBy) && versionErr == nil:
			return UpgradeResultStatusFailed, "Agent finished the upgrade without changing version"
		case time.Now().After(confirmBy):
			return UpgradeResultStatusTriggered, ""
		}
		if !sink.keepStage {
			s.setUpdateStage(ctx, sink.job, sink.index, kit.Ternary(versionErr != nil, UpgradeStageReconnecting, kit.Ternary(rolling, UpgradeStageUpgrading, UpgradeStageVerifying)))
		}
		sink.flush(ctx)
		select {
		case <-ctx.Done():
		case <-time.After(upgradeJobLegacyPollInterval):
		}
	}
	return UpgradeResultStatusTriggered, ""
}

func (s *Service) acquireAgentSlot(ctx context.Context) func() {
	for {
		s.agentSlotsMu.Lock()
		if s.activeAgents < max(s.settingsService.GetSettingsConfig().UpgradeMaxParallelAgents.AsInt(), 1) {
			s.activeAgents++
			s.agentSlotsMu.Unlock()
			return func() {
				s.agentSlotsMu.Lock()
				defer s.agentSlotsMu.Unlock()
				s.activeAgents--
				close(s.agentSlotFreed)
				s.agentSlotFreed = make(chan struct{})
			}
		}
		freed := s.agentSlotFreed
		s.agentSlotsMu.Unlock()
		select {
		case <-ctx.Done():
			return func() {}
		case <-freed:
		}
	}
}

func (s *Service) upgradeManagerTask(ctx context.Context, t flow.Task) (any, error) {
	var input upgradeJobInput
	if err := t.Payload(&input); err != nil {
		return nil, err
	}
	stored, err := s.db.GetUpgradeJob(ctx, input.JobID)
	if err != nil {
		return nil, fmt.Errorf("load upgrade job %s: %w", input.JobID, err)
	}
	job := &stored
	manager := slices.IndexFunc(job.Results, func(r types.UpgradeJobResult) bool {
		return r.EnvironmentID == environmentInternal.LocalEnvironmentID
	})
	outcome := func() types.SchedulerOutcome {
		switch job.Status {
		case UpgradeJobStatusFailed:
			return types.SchedulerOutcome{Status: types.RunStatusFailed, Message: kit.FromPtr(job.Error)}
		case UpgradeJobStatusRunning:
			return types.SchedulerOutcome{Status: types.RunStatusFailed, Message: "upgrade job result could not be saved"}
		}
		return types.SchedulerOutcome{Status: types.RunStatusSucceeded, Message: "Upgrade job finished; " + job.Status}
	}
	allowed, err := func() (bool, error) {
		if job.Status != UpgradeJobStatusRunning || manager < 0 {
			return job.Status == UpgradeJobStatusRunning, nil
		}
		return s.authorizeUpgradeJob(ctx, job, input.KeyID, environmentInternal.LocalEnvironmentID)
	}()
	if err != nil {
		return nil, err
	}
	if allowed && manager < 0 {
		s.finalizeUpgradeJob(ctx, job, "", "")
	}
	if allowed && manager >= 0 {
		if info := s.versionService.GetAppVersionInfo(ctx, false); info.AlreadyOnNewest() {
			slog.InfoContext(ctx, "Upgrade job: manager is already up to date; skipping self-upgrade", "jobId", job.ID, "version", info.CurrentVersion)
			s.finalizeUpgradeJob(ctx, job, UpgradeResultStatusUpToDate, info.CurrentVersion)
			return outcome(), nil
		}
		// Every agent task has finished, so an agent row still in progress belongs to a task that failed first.
		updated, changed, saveErr := s.updateJob(ctx, job.ID, func(latest database.UpgradeJob) (database.UpgradeJob, bool) {
			if latest.Status != job.Status {
				return latest, false
			}
			results := make(database.UpgradeJobResults, 0, len(latest.Results))
			for _, row := range latest.Results {
				switch {
				case row.EnvironmentID == environmentInternal.LocalEnvironmentID:
					results = append(results, types.UpgradeJobResult{ //exhaustruct:enforce
						EnvironmentID:   row.EnvironmentID,
						EnvironmentName: row.EnvironmentName,
						Status:          UpgradeResultStatusUpdating,
						FromVersion:     row.FromVersion,
						FromDigest:      row.FromDigest,
						ToVersion:       row.ToVersion,
						Stage:           UpgradeStageStarting,
						StageStartedAt:  new(time.Now()),
						Percent:         0,
						Logs:            row.Logs,
						Error:           row.Error,
					})
				case row.Status == UpgradeResultStatusPending || row.Status == UpgradeResultStatusUpdating:
					results = append(results, types.UpgradeJobResult{ //exhaustruct:enforce
						EnvironmentID:   row.EnvironmentID,
						EnvironmentName: row.EnvironmentName,
						Status:          UpgradeResultStatusFailed,
						FromVersion:     row.FromVersion,
						FromDigest:      row.FromDigest,
						ToVersion:       row.ToVersion,
						Stage:           "",
						StageStartedAt:  nil,
						Percent:         row.Percent,
						Logs:            row.Logs,
						Error:           "Agent upgrade did not finish",
					})
				default:
					results = append(results, row)
				}
			}
			return database.UpgradeJob{ //exhaustruct:enforce
				ID:                    latest.ID,
				CreatedAt:             latest.CreatedAt,
				UpdatedAt:             latest.UpdatedAt,
				Status:                UpgradeJobStatusPendingRestart,
				UserID:                latest.UserID,
				Username:              latest.Username,
				ManagerVersionAtStart: latest.ManagerVersionAtStart,
				ManagerDigestAtStart:  latest.ManagerDigestAtStart,
				ManagerTargetVersion:  latest.ManagerTargetVersion,
				Results:               results,
				Error:                 latest.Error,
				CompletedAt:           latest.CompletedAt,
			}, true
		})
		// A replay that misses pending_restart would trigger the manager upgrade again, so the trigger waits on it.
		if saveErr != nil {
			return nil, fmt.Errorf("persist pending_restart before manager upgrade: %w", saveErr)
		}
		*job = updated
		if changed {
			go s.triggerManagerUpgrade(context.WithoutCancel(ctx), &updated, manager)
		}
	}
	return outcome(), nil
}

func (s *Service) triggerManagerUpgrade(ctx context.Context, job *database.UpgradeJob, manager int) {
	_, events, _, unsubscribe := s.progress.subscribe()
	defer unsubscribe()
	sink := &progressSink{service: s, job: job, index: manager}
	var upgraderID string
	var triggerErr error
	triggered := make(chan struct{})
	go func() {
		defer close(triggered)
		upgraderID, triggerErr = s.TriggerUpgradeViaCLI(ctx, types.Actor{ID: job.UserID, Username: job.Username}, updater.SelfUpdateTarget{})
	}()
	sink.follow(ctx, events, triggered)
	if triggerErr != nil {
		// No restart is coming, so this flips the manager's updating row to failed now.
		s.markUpgradeJobFailed(ctx, job, fmt.Sprintf("manager upgrade trigger failed: %v", triggerErr))
		return
	}
	slog.InfoContext(ctx, "Upgrade job: agents done, manager self-upgrade triggered", "jobId", job.ID, "upgraderId", upgraderID)
	switch {
	case upgraderID == "":
		s.finalizeUpgradeJob(ctx, job, UpgradeResultStatusUpToDate, job.ManagerVersionAtStart)
	case selfcontainer.RunningInContainer():
		s.watchManagerUpgrader(ctx, sink, events, upgraderID)
	}
}

func (s *Service) watchManagerUpgrader(
	ctx context.Context,
	sink *progressSink,
	events <-chan types.UpgradeProgressEvent,
	upgraderID string,
) {
	exit, exitCode := upgraderExitUnobserved, int64(0)
	observed := make(chan struct{})
	go func() {
		defer close(observed)
		exit, exitCode = s.waitForUpgrader(ctx, upgraderID)
	}()
	sink.follow(ctx, events, observed)
	job := *sink.job

	// Let a recreate already underway stop this process; an unobserved run waits out the stale window instead.
	select {
	case <-ctx.Done():
		return
	case <-time.After(kit.Ternary(exit == upgraderExitUnobserved, time.Until(managerStartedAt(job).Add(upgradeJobStaleThreshold)), upgradeJobManagerNoRestartGrace)):
	}

	job, err := s.db.GetUpgradeJob(ctx, job.ID)
	if err != nil {
		slog.WarnContext(ctx, "upgrade job: failed to reload job after upgrader exit", "upgraderId", upgraderID, "error", err)
		return
	}
	if job.Status != UpgradeJobStatusPendingRestart {
		return
	}

	switch exit {
	case upgraderExitUnobserved:
		slog.WarnContext(ctx, "upgrade job: manager upgrade was never observed and no restart followed", "jobId", job.ID)
		s.markUpgradeJobFailed(ctx, &job, "manager upgrade could not be observed: the upgrader run was never seen to finish and the manager did not restart")
	case upgraderExitFailed:
		s.markUpgradeJobFailed(ctx, &job, fmt.Sprintf("manager upgrade failed: upgrader exited with code %d", exitCode))
	case upgraderExitCodeLost:
		s.markUpgradeJobFailed(ctx, &job, "manager upgrade could not be confirmed: the upgrader exited without a readable status and the manager did not restart")
	default:
		info := s.versionService.GetAppVersionInfo(ctx, false)
		slog.InfoContext(ctx, "Upgrade job: manager was already up to date; no restart needed", "jobId", job.ID, "version", info.CurrentVersion)
		s.finalizeUpgradeJob(ctx, &job, UpgradeResultStatusUpToDate, info.CurrentVersion)
	}
}

func (s *Service) waitForUpgrader(ctx context.Context, upgraderID string) (upgraderExit, int64) {
	exit, exitCode := upgraderExitUnobserved, int64(0)
	dockerClient, err := s.dockerService.GetClient(ctx)
	if err != nil {
		slog.WarnContext(ctx, "upgrade job: cannot watch upgrader container", "upgraderId", upgraderID, "error", err)
	} else {
		waitCtx, cancel := context.WithTimeout(ctx, upgradeJobManagerWatchTimeout)
		wait := dockerClient.ContainerWait(waitCtx, upgraderID, mobyClient.ContainerWaitOptions{Condition: mobyContainer.WaitConditionNotRunning})
		select {
		case result, ok := <-wait.Result:
			// A closed channel yields a zero response that looks like exit 0; a wait error comes with a filler code 0.
			switch {
			case !ok:
				slog.WarnContext(ctx, "upgrade job: upgrader wait ended without a status", "upgraderId", upgraderID)
			case result.StatusCode != 0:
				exit, exitCode = upgraderExitFailed, result.StatusCode
			case result.Error != nil:
				slog.WarnContext(ctx, "upgrade job: upgrader wait reported an error", "upgraderId", upgraderID, "error", result.Error.Message)
				exit = upgraderExitCodeLost
			default:
				exit = upgraderExitSucceeded
			}
		case waitErr := <-wait.Error:
			// AutoRemove can delete a fast upgrader before the wait lands: it exited, but its code went with it.
			if errdefs.IsNotFound(waitErr) {
				exit = upgraderExitCodeLost
			} else {
				slog.WarnContext(ctx, "upgrade job: failed waiting for upgrader container", "upgraderId", upgraderID, "error", waitErr)
			}
		case <-waitCtx.Done():
			slog.WarnContext(ctx, "upgrade job: timed out waiting for upgrader container", "upgraderId", upgraderID)
		}
		cancel()
	}
	return exit, exitCode
}

func upsertPendingResult(job *database.UpgradeJob, envID, envName string) int {
	if idx := slices.IndexFunc(job.Results, func(r types.UpgradeJobResult) bool { return r.EnvironmentID == envID }); idx >= 0 {
		return idx
	}
	pending := types.UpgradeJobResult{
		EnvironmentID:   envID,
		EnvironmentName: envName,
		Status:          UpgradeResultStatusPending,
	}
	*job = database.UpgradeJob{ //exhaustruct:enforce
		ID:                    job.ID,
		CreatedAt:             job.CreatedAt,
		UpdatedAt:             job.UpdatedAt,
		Status:                job.Status,
		UserID:                job.UserID,
		Username:              job.Username,
		ManagerVersionAtStart: job.ManagerVersionAtStart,
		ManagerDigestAtStart:  job.ManagerDigestAtStart,
		ManagerTargetVersion:  job.ManagerTargetVersion,
		Results:               append(job.Results, pending),
		Error:                 job.Error,
		CompletedAt:           job.CompletedAt,
	}
	return len(job.Results) - 1
}

func upgradeJobAgentFailureStatus(err error) string {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return UpgradeResultStatusFailed
	}
	if _, ok := errors.AsType[*agent.StatusError](err); ok {
		return UpgradeResultStatusFailed
	}
	return UpgradeResultStatusSkippedOffline
}

func (s *Service) setUpdateStage(ctx context.Context, job *database.UpgradeJob, index int, stage string) {
	result := &job.Results[index]
	if result.Stage == stage {
		return
	}
	*result = types.UpgradeJobResult{ //exhaustruct:enforce
		EnvironmentID:   result.EnvironmentID,
		EnvironmentName: result.EnvironmentName,
		Status:          result.Status,
		FromVersion:     result.FromVersion,
		FromDigest:      result.FromDigest,
		ToVersion:       result.ToVersion,
		Stage:           stage,
		StageStartedAt:  new(time.Now()),
		Percent:         result.Percent,
		Logs:            result.Logs,
		Error:           result.Error,
	}
	if _, err := s.saveResult(ctx, job, index); err != nil {
		slog.WarnContext(ctx, "upgrade job: failed to persist stage", "jobId", job.ID, "environmentId", result.EnvironmentID, "stage", stage, "error", err)
	}
}

func (s *Service) saveResult(ctx context.Context, job *database.UpgradeJob, index int) (bool, error) {
	row := job.Results[index]
	_, saved, err := s.updateJob(ctx, job.ID, func(latest database.UpgradeJob) (database.UpgradeJob, bool) {
		finished := latest.Status == UpgradeJobStatusCompleted || latest.Status == UpgradeJobStatusFailed
		if finished && (row.Status == UpgradeResultStatusPending || row.Status == UpgradeResultStatusUpdating) {
			return latest, false
		}
		at := slices.IndexFunc(latest.Results, func(candidate types.UpgradeJobResult) bool {
			return candidate.EnvironmentID == row.EnvironmentID
		})
		if at < 0 {
			latest.Results = append(latest.Results, row)
		} else {
			latest.Results[at] = row
		}
		return latest, true
	})
	return saved, err
}

func (s *Service) updateJob(ctx context.Context, jobID string, change func(database.UpgradeJob) (database.UpgradeJob, bool)) (database.UpgradeJob, bool, error) {
	s.resultMu.Lock()
	defer s.resultMu.Unlock()
	var job database.UpgradeJob
	var changed bool
	if err := s.db.InTx(ctx, func(tx *database.Queries) error {
		latest, err := tx.LockUpgradeJob(ctx, jobID)
		if err != nil {
			return fmt.Errorf("load upgrade job %s: %w", jobID, err)
		}
		if job, changed = change(latest); !changed {
			return nil
		}
		job.UpdatedAt = new(time.Now().UTC())
		return tx.SaveUpgradeJob(ctx, database.SaveUpgradeJobParams{ //exhaustruct:enforce
			ID:          job.ID,
			UpdatedAt:   job.UpdatedAt,
			Status:      job.Status,
			Results:     job.Results,
			Error:       job.Error,
			CompletedAt: job.CompletedAt,
		})
	}); err != nil {
		return database.UpgradeJob{}, false, err
	}
	if changed {
		s.publishJob(ctx, job)
	}
	return job, changed, nil
}

func (s *Service) publishJob(ctx context.Context, job database.UpgradeJob) {
	snapshot, err := mapping.MapOne[database.UpgradeJob, types.UpgradeJob](job)
	if err != nil {
		slog.WarnContext(ctx, "upgrade job: failed to map job for the stream", "jobId", job.ID, "error", err)
		return
	}
	s.latestJob.Store(&snapshot)
	select {
	case s.jobChanged <- struct{}{}:
	default:
	}
}

func (s *Service) RunStreamProducer(ctx context.Context, events chan<- types.UpgradeJob) {
	s.jobHub.Subscribe(ctx, "current",
		func(runCtx context.Context, publish func(types.UpgradeJob)) {
			job, err := s.db.GetLatestUpgradeJob(runCtx)
			switch {
			case err == nil:
				if snapshot, mapErr := mapping.MapOne[database.UpgradeJob, types.UpgradeJob](job); mapErr == nil {
					publish(snapshot)
				}
			case !errors.Is(err, sql.ErrNoRows):
				slog.WarnContext(runCtx, "upgrade job: failed to load current job for the stream", "error", err)
			}
			for {
				select {
				case <-runCtx.Done():
					return
				case <-s.jobChanged:
					if latest := s.latestJob.Load(); latest != nil {
						publish(*latest)
					}
				}
			}
		},
		func(job types.UpgradeJob) bool {
			return agg.Send(ctx, events, job)
		})
}

func (s *Service) StreamProgress(ctx context.Context, deliver func(types.UpgradeProgressEvent) bool) {
	history, live, active, unsubscribe := s.progress.subscribe()
	defer unsubscribe()
	if !active && len(history) == 0 {
		lines, err := readUpgradeLog(ctx, selfcontainer.UpgradeLogDirectory, time.Now().Add(-upgradeJobManagerWatchTimeout))
		if err != nil {
			slog.WarnContext(ctx, "Failed to replay upgrade log", "error", err)
		}
		info := kit.FromPtr(s.versionService.GetAppVersionInfo(ctx, false))
		for _, line := range lines {
			if !deliver(types.UpgradeProgressEvent{
				Type:      types.UpgradeProgressEventLog,
				Message:   line,
				ToVersion: info.CurrentVersion,
				At:        time.Now(),
				Replay:    true,
			}) {
				return
			}
		}
		// Swarm can still replace this task with the old version, so the upgrade is not done yet.
		s.awaitOwnRollout(ctx, info.SwarmServiceID)
		if ctx.Err() != nil {
			return
		}
		deliver(types.UpgradeProgressEvent{
			Type:      types.UpgradeProgressEventDone,
			Percent:   100,
			ToVersion: info.CurrentVersion,
			At:        time.Now(),
			Replay:    true,
		})
		return
	}
	for _, update := range history {
		if !deliver(update) {
			return
		}
	}
	if !active {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case update, ok := <-live:
			if !ok || !deliver(update) || update.Type == types.UpgradeProgressEventDone {
				return
			}
		}
	}
}

// FollowsAgentRollout reports whether this manager, not the agent, knows how the agent's latest upgrade is going.
// Once Swarm completes the rollout, the agent's own answer is right again.
func (s *Service) FollowsAgentRollout(ctx context.Context, environmentID string) bool {
	update, ok := s.agentRollouts.Load(environmentID)
	if !ok {
		return false
	}
	service, err := s.inspectSwarmService(ctx, update.(swarmUpdate).serviceID)
	if err != nil {
		return !errdefs.IsNotFound(err)
	}
	status, _, _ := update.(swarmUpdate).check(service, "")
	return status.State != mobySwarm.UpdateStateCompleted
}

// StreamAgentRollout follows Swarm instead of the agent, which is replaced meanwhile and cannot inspect services on a worker.
// It ends without a done event when the outcome is still open; clients reconnect.
func (s *Service) StreamAgentRollout(ctx context.Context, environmentID string, deliver func(types.UpgradeProgressEvent) bool) {
	stored, ok := s.agentRollouts.Load(environmentID)
	if !ok {
		return
	}
	update := stored.(swarmUpdate)
	ctx, cancel := context.WithTimeout(ctx, upgradeJobManagerWatchTimeout)
	defer cancel()
	var reported mobySwarm.UpdateStatus
	for ctx.Err() == nil {
		// Inspected first, so a completed rollout is never paired with the version from before it.
		service, inspectErr := s.inspectSwarmService(ctx, update.serviceID)
		var info types.VersionInfo
		versionCtx, versionCancel := context.WithTimeout(ctx, upgradeJobAgentRequestTimeout)
		versionErr := s.environments.ProxyJSONRequest(versionCtx, environmentID, http.MethodGet, "/api/app/version?releaseNotes=false", nil, &info)
		versionCancel()
		if inspectErr != nil {
			slog.WarnContext(ctx, "Failed to check the Swarm service update", "serviceId", update.serviceID, "error", inspectErr)
		} else {
			status, upToDate, stopErr := update.check(service, info.CurrentDigest)
			if status.State != "" && (status.State != reported.State || status.Message != reported.Message) {
				reported = status
				if !deliver(types.UpgradeProgressEvent{Type: types.UpgradeProgressEventLog, Message: swarmStatusLine(status), At: time.Now(), Percent: pullPercentCeiling}) {
					return
				}
			}
			switch {
			case stopErr != nil:
				deliver(types.UpgradeProgressEvent{Type: types.UpgradeProgressEventDone, Message: stopErr.Error(), At: time.Now(), Percent: pullPercentCeiling})
				return
			case versionErr == nil && (status.State == mobySwarm.UpdateStateCompleted || upToDate && status.State != mobySwarm.UpdateStateUpdating):
				deliver(types.UpgradeProgressEvent{Type: types.UpgradeProgressEventDone, ToVersion: info.CurrentVersion, At: time.Now(), Percent: 100})
				return
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(swarmServicePollInterval):
		}
	}
}

func (s *Service) followAgentProgress(ctx context.Context, envID string, sink *progressSink) (string, bool, error) {
	resp, err := s.environments.OpenRemoteStream(ctx, envID, "/api/agents/0/system/upgrade/progress")
	if err != nil {
		return "", false, err
	}
	defer func() { _ = resp.Body.Close() }()
	doneMessage, done := "", false
	sink.replaying = false
	err = readProgressStream(resp.Body, func(update types.UpgradeProgressEvent) bool {
		sink.apply(ctx, update)
		doneMessage, done = update.Message, update.Type == types.UpgradeProgressEventDone
		return !done
	})
	if err == nil && !done {
		err = io.ErrUnexpectedEOF
	}
	return doneMessage, done, err
}

func (p *progressSink) apply(ctx context.Context, update types.UpgradeProgressEvent) {
	row := &p.job.Results[p.index]
	stageChanged := update.Type == types.UpgradeProgressEventStage && !p.keepStage && update.Message != row.Stage
	logs := row.Logs
	if update.Replay && !p.replaying && update.Type == types.UpgradeProgressEventLog {
		if !p.baseSet {
			p.baseLogs, p.baseSet = row.Logs, true
		}
		logs, p.replaying = p.baseLogs, true
	}
	*row = types.UpgradeJobResult{
		EnvironmentID:   row.EnvironmentID,
		EnvironmentName: row.EnvironmentName,
		Status:          row.Status,
		FromVersion:     row.FromVersion,
		FromDigest:      row.FromDigest,
		ToVersion:       row.ToVersion,
		Stage:           kit.Ternary(stageChanged, update.Message, row.Stage),
		StageStartedAt:  kit.Ternary(stageChanged, new(time.Now()), row.StageStartedAt),
		Percent:         max(row.Percent, update.Percent),
		Logs:            kit.Ternary(update.Type == types.UpgradeProgressEventLog, appendLogs(logs, update.Message), logs),
		Error:           row.Error,
	}
	p.dirty = true
	if stageChanged || update.Type == types.UpgradeProgressEventDone || time.Since(p.savedAt) >= upgradeJobPublishInterval {
		p.flush(ctx)
	}
}

func (p *progressSink) flush(ctx context.Context) {
	if !p.dirty {
		return
	}
	if _, err := p.service.saveResult(ctx, p.job, p.index); err != nil {
		slog.WarnContext(ctx, "upgrade job: failed to persist progress", "jobId", p.job.ID, "environmentId", p.job.Results[p.index].EnvironmentID, "error", err)
	}
	p.dirty, p.savedAt = false, time.Now()
}

func (p *progressSink) follow(ctx context.Context, events <-chan types.UpgradeProgressEvent, done <-chan struct{}) {
	for {
		select {
		case <-done:
			p.flush(ctx)
			return
		case update, ok := <-events:
			if !ok {
				events = nil
				continue
			}
			p.apply(ctx, update)
		}
	}
}

func (s *Service) authorizeUpgradeJob(ctx context.Context, job *database.UpgradeJob, keyID, environmentID string) (bool, error) {
	permissions, err := s.roles.ResolveExecutionPermissions(ctx, job.UserID, keyID)
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if err == nil && permissions.Allows(authz.PermSystemUpgrade, environmentID) {
		return true, nil
	}
	s.markUpgradeJobFailed(ctx, job, "requesting user no longer has permission to upgrade")
	return false, nil
}

func (s *Service) markUpgradeJobFailed(ctx context.Context, job *database.UpgradeJob, reason string) {
	fail := func(latest database.UpgradeJob) (database.UpgradeJob, bool) {
		if latest.Status != job.Status {
			return latest, false
		}
		results := make(database.UpgradeJobResults, 0, len(latest.Results))
		for _, row := range latest.Results {
			if row.Status != UpgradeResultStatusUpdating && row.Status != UpgradeResultStatusPending {
				results = append(results, clearStage(row))
				continue
			}
			results = append(results, types.UpgradeJobResult{ //exhaustruct:enforce
				EnvironmentID:   row.EnvironmentID,
				EnvironmentName: row.EnvironmentName,
				Status:          UpgradeResultStatusFailed,
				FromVersion:     row.FromVersion,
				FromDigest:      row.FromDigest,
				ToVersion:       row.ToVersion,
				Stage:           "",
				StageStartedAt:  nil,
				Percent:         row.Percent,
				Logs:            row.Logs,
				Error:           reason,
			})
		}
		return database.UpgradeJob{ //exhaustruct:enforce
			ID:                    latest.ID,
			CreatedAt:             latest.CreatedAt,
			UpdatedAt:             latest.UpdatedAt,
			Status:                UpgradeJobStatusFailed,
			UserID:                latest.UserID,
			Username:              latest.Username,
			ManagerVersionAtStart: latest.ManagerVersionAtStart,
			ManagerDigestAtStart:  latest.ManagerDigestAtStart,
			ManagerTargetVersion:  latest.ManagerTargetVersion,
			Results:               results,
			Error:                 &reason,
			CompletedAt:           new(time.Now().UTC()),
		}, true
	}
	updated, changed, saveErr := s.updateJob(ctx, job.ID, fail)
	if saveErr != nil {
		slog.WarnContext(ctx, "upgrade job: failed to mark job failed", "jobId", job.ID, "error", saveErr)
		updated, changed = fail(*job)
	}
	*job = updated
	if !changed {
		return
	}

	// LogUserEvent always records an info-severity "completed" event, so create the error event directly.
	if _, err := s.eventService.CreateEvent(ctx, eventInternal.CreateEventRequest{
		Type:        eventInternal.EventTypeSystemUpgrade,
		Severity:    eventInternal.EventSeverityError,
		Title:       "Upgrade job failed",
		Description: reason,
		UserID:      new(job.UserID),
		Username:    new(job.Username),
		Metadata: database.JSON{
			"action":       "update_all_environments",
			"jobId":        job.ID,
			"environments": len(job.Results),
			"reason":       reason,
		},
	}); err != nil {
		slog.WarnContext(ctx, "upgrade job: failed to log failure event", "jobId", job.ID, "error", err)
	}

	slog.WarnContext(ctx, "Upgrade job failed", "jobId", job.ID, "reason", reason)
}

func (s *Service) finalizeUpgradeJob(ctx context.Context, job *database.UpgradeJob, managerStatus, managerVersion string) {
	failed := 0
	updated, changed, saveErr := s.updateJob(ctx, job.ID, func(latest database.UpgradeJob) (database.UpgradeJob, bool) {
		if latest.Status != job.Status {
			return latest, false
		}
		results := make(database.UpgradeJobResults, 0, len(latest.Results))
		for _, row := range latest.Results {
			switch {
			case row.EnvironmentID == environmentInternal.LocalEnvironmentID:
				row = types.UpgradeJobResult{ //exhaustruct:enforce
					EnvironmentID:   row.EnvironmentID,
					EnvironmentName: row.EnvironmentName,
					Status:          managerStatus,
					FromVersion:     row.FromVersion,
					FromDigest:      row.FromDigest,
					ToVersion:       kit.Ternary(managerStatus == UpgradeResultStatusFailed, row.ToVersion, managerVersion),
					Stage:           row.Stage,
					StageStartedAt:  row.StageStartedAt,
					Percent:         kit.Ternary(managerStatus == UpgradeResultStatusFailed, row.Percent, 100),
					Logs:            row.Logs,
					Error:           kit.Ternary(managerStatus == UpgradeResultStatusFailed, "manager version did not change after upgrade", row.Error),
				}
			case row.Status == UpgradeResultStatusPending || row.Status == UpgradeResultStatusUpdating:
				row = types.UpgradeJobResult{ //exhaustruct:enforce
					EnvironmentID:   row.EnvironmentID,
					EnvironmentName: row.EnvironmentName,
					Status:          UpgradeResultStatusFailed,
					FromVersion:     row.FromVersion,
					FromDigest:      row.FromDigest,
					ToVersion:       row.ToVersion,
					Stage:           row.Stage,
					StageStartedAt:  row.StageStartedAt,
					Percent:         row.Percent,
					Logs:            row.Logs,
					Error:           "Agent upgrade did not finish",
				}
			}
			if row.Status == UpgradeResultStatusFailed {
				failed++
			}
			results = append(results, clearStage(row))
		}
		return database.UpgradeJob{ //exhaustruct:enforce
			ID:                    latest.ID,
			CreatedAt:             latest.CreatedAt,
			UpdatedAt:             latest.UpdatedAt,
			Status:                UpgradeJobStatusCompleted,
			UserID:                latest.UserID,
			Username:              latest.Username,
			ManagerVersionAtStart: latest.ManagerVersionAtStart,
			ManagerDigestAtStart:  latest.ManagerDigestAtStart,
			ManagerTargetVersion:  latest.ManagerTargetVersion,
			Results:               results,
			Error:                 latest.Error,
			CompletedAt:           new(time.Now().UTC()),
		}, true
	})
	if saveErr != nil {
		slog.WarnContext(ctx, "upgrade job: failed to finalize job", "jobId", job.ID, "error", saveErr)
		return
	}
	*job = updated
	if !changed {
		return
	}

	metadata := database.JSON{
		"action":       "update_all_environments",
		"jobId":        job.ID,
		"environments": len(job.Results),
		"failed":       failed,
	}
	if failed == 0 {
		if err := s.eventService.LogUserEvent(ctx, eventInternal.EventTypeSystemUpgrade, job.UserID, job.Username, metadata); err != nil {
			slog.WarnContext(ctx, "Failed to log upgrade job event", "jobId", job.ID, "error", err)
		}
		return
	}
	// Completed with failures: a warning event keeps them visible in the audit log.
	if _, err := s.eventService.CreateEvent(ctx, eventInternal.CreateEventRequest{
		Type:        eventInternal.EventTypeSystemUpgrade,
		Severity:    eventInternal.EventSeverityWarning,
		Title:       "Upgrade job completed with errors",
		Description: fmt.Sprintf("%d of %d agents failed to update", failed, len(job.Results)),
		UserID:      new(job.UserID),
		Username:    new(job.Username),
		Metadata:    metadata,
	}); err != nil {
		slog.WarnContext(ctx, "Failed to log upgrade job event", "jobId", job.ID, "error", err)
	}
}

func (s *Service) PruneUpgradeLogs(ctx context.Context, dataDir string, now time.Time) (int, error) {
	retentionDays := s.settingsService.GetIntSetting(ctx, "upgradeLogRetentionDays")
	if retentionDays == 0 {
		return 0, nil
	}
	if retentionDays < 0 || retentionDays > 3650 {
		return 0, errors.New("upgrade log retention must be between 0 and 3650 days")
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	entries, err := acfs.Root{Path: dataDir}.List(ctx, "/")
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("read upgrade log directory: %w", err)
	}

	cutoff := now.Add(-time.Duration(retentionDays) * 24 * time.Hour)
	removed := 0
	var failures []error
	for _, entry := range entries {
		if cancellationErr := ctx.Err(); cancellationErr != nil {
			return removed, errors.Join(append(failures, cancellationErr)...)
		}
		if !upgradeLogName.MatchString(entry.Name) || !os.FileMode(entry.UnixMode).IsRegular() || !time.Unix(0, entry.ModTimeUnixNano).Before(cutoff) {
			continue
		}
		if removeErr := (acfs.Root{Path: dataDir}).Remove(ctx, entry.Path); removeErr != nil {
			if !errors.Is(removeErr, os.ErrNotExist) {
				failures = append(failures, fmt.Errorf("remove upgrade log %s: %w", entry.Name, removeErr))
			}
			continue
		}
		removed++
	}
	return removed, errors.Join(failures...)
}

// Windows needs a -v bind so Docker matches image VOLUME paths case-insensitively.
func upgradeDataMounts(current mobyContainer.InspectResponse) ([]string, []mobyMount.Mount) {
	windows := strings.EqualFold(current.Platform, "windows")
	directory := kit.Ternary(windows, windowsAgentDataDir, selfcontainer.UpgradeLogDirectory)
	i := slices.IndexFunc(current.Mounts, func(m mobyContainer.MountPoint) bool {
		return volumes.SamePath(current.Platform, m.Destination, directory)
	})
	if i < 0 {
		return nil, nil
	}
	dataMount := docker.MountForDestination(current.Mounts, current.Mounts[i].Destination, directory)
	if dataMount == nil {
		return nil, nil
	}
	if windows {
		return []string{dataMount.Source + ":" + dataMount.Target + kit.Ternary(dataMount.ReadOnly, ":ro", "")}, nil
	}
	return nil, []mobyMount.Mount{*dataMount}
}
