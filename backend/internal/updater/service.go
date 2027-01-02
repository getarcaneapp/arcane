package updater

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"

	composeTypes "github.com/compose-spec/compose-go/v2/types"
	"github.com/containerd/errdefs"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/italypaleale/francis/builtin/workflow"
	"go.uber.org/fx"
	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/singleflight"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/concurrency"
	"kit.getarcane.app/docker"
	"kit.getarcane.app/docker/compat"
	"kit.getarcane.app/sys/cgroup"
	"kit.getarcane.app/updater"
	updaterdigest "kit.getarcane.app/updater/digest"
	"kit.getarcane.app/updater/labels"
	"kit.getarcane.app/updater/pkg/utils/tagpolicy"
	"kit.getarcane.app/updater/refs"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	buildInternal "getarcane.dev/arcane/v3/internal/build"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	imageInternal "getarcane.dev/arcane/v3/internal/image"
	imageupdateInternal "getarcane.dev/arcane/v3/internal/imageupdate"
	kvInternal "getarcane.dev/arcane/v3/internal/kv"
	notificationInternal "getarcane.dev/arcane/v3/internal/notification"
	podmanInternal "getarcane.dev/arcane/v3/internal/podman"
	projectInternal "getarcane.dev/arcane/v3/internal/project"
	registryInternal "getarcane.dev/arcane/v3/internal/registry"
	roleInternal "getarcane.dev/arcane/v3/internal/role"
	"getarcane.dev/arcane/v3/internal/scheduler/flow"
	"getarcane.dev/arcane/v3/internal/scheduler/jobcontext"
	"getarcane.dev/arcane/v3/internal/scheduler/runs"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/internal/updater/children/execution"
	"getarcane.dev/arcane/v3/internal/updater/children/patch"
	"getarcane.dev/arcane/v3/internal/updater/children/recovery"
	vulnerabilityInternal "getarcane.dev/arcane/v3/internal/vulnerability"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/imageref"
	"getarcane.dev/arcane/v3/pkg/notifications"
	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/arcane/v3/pkg/registry"
	"getarcane.dev/arcane/v3/pkg/timeouts"
	"getarcane.dev/types/v3"
)

type (
	UpdaterService struct {
		admission       *runs.Admission
		engine          *updater.Service
		patches         *patch.Service
		execution       *execution.Service
		recovery        *recovery.Service
		autoUpdate      *flow.Workflow
		registryLimiter *registry.RegistryRateLimiter
		deps            updaterDependencies
	}

	updaterDependencies struct {
		DB                     *database.DB
		Docker                 *dockerInternal.DockerClientService
		Settings               *settingsInternal.SettingsService
		Projects               *projectInternal.ProjectService
		ImagePuller            *imageInternal.ImageService
		ImageUpdates           *imageupdateInternal.ImageUpdateService
		RegistryDigestResolver *registryInternal.ContainerRegistryService
		Events                 *eventInternal.EventService
		Notifications          *notificationInternal.NotificationService
		SelfUpgrade            SelfUpgrader
		Activity               *activityInternal.ActivityService
		Vulnerabilities        vulnerabilityInternal.ImageScanner
		Builds                 *buildInternal.BuildService
		SystemUser             types.Actor
	}

	SelfUpgrader interface {
		// TriggerUpgradeViaCLI returns the spawned upgrader container's ID, which this
		// service does not need — only update-all's manager step uses it.
		TriggerUpgradeViaCLI(ctx context.Context, user types.Actor, target updater.SelfUpdateTarget) (string, error)
	}

	approvedImages struct {
		refs map[string]string
		mu   sync.Mutex
	}

	containerUpdateBatch struct {
		entries []notifications.ContainerUpdateBatchEntry
		sync.Mutex
	}
	containerUpdateBatchContextKey struct{}
	activityIDContextKey           struct{}
	updateAdmissionKey             struct{}
	updateProgressKey              struct{}
	approvedImagesKey              struct{}
	patchTargetsKey                struct{}
	selectedContainerKey           struct{}
	scopedPendingKey               struct{}
	ignoreSettingsExclusionsKey    struct{}
	updateProgress                 struct {
		err           error
		selfID        string
		mu            sync.Mutex
		selfTriggered bool
	}
	autoUpdateApplied struct {
		Error          string              `json:"error,omitempty"`
		RecordingError string              `json:"recordingError,omitempty"`
		SelfID         string              `json:"selfId,omitempty"`
		SourceIDs      []string            `json:"sourceIds,omitempty"`
		Result         types.UpdaterResult `json:"result"`
		SelfTriggered  bool                `json:"selfTriggered,omitempty"`
		Unresolved     bool                `json:"unresolved,omitempty"`
		Completed      bool                `json:"completed"`
		Busy           bool                `json:"busy,omitempty"`
		Started        bool                `json:"started,omitempty"`
	}

	UpdaterServiceParams struct {
		fx.In

		LifecycleCtx         context.Context
		PodmanService        *podmanInternal.Service
		DB                   *database.DB
		KV                   *kvInternal.KVService
		SettingsService      *settingsInternal.SettingsService
		DockerService        *dockerInternal.DockerClientService
		ProjectService       *projectInternal.ProjectService
		ImageUpdateService   *imageupdateInternal.ImageUpdateService
		RegistryService      *registryInternal.ContainerRegistryService
		EventService         *eventInternal.EventService
		ImageService         *imageInternal.ImageService
		NotificationService  *notificationInternal.NotificationService
		SelfUpgrader         SelfUpgrader
		ActivityService      *activityInternal.ActivityService
		Config               *config.Config
		Admission            *runs.Admission
		RoleService          *roleInternal.RoleService
		VulnerabilityService vulnerabilityInternal.ImageScanner
		BuildService         *buildInternal.BuildService
	}
)

const (
	projectCheckConcurrency = 24
	overviewListLimit       = 10

	// engineExcludedReason is the skip reason the updater engine reports for ExcludedContainers.
	// It mirrors containerEligibility in kit.getarcane.app/updater; recheck it on kit upgrades.
	engineExcludedReason = "container excluded by settings"
	skippedVersionReason = "this version is skipped"
)

var (
	errUpdateBusy       = common.Classify(common.ErrConflict, errors.New("another container update is running"))
	containerEventTypes = map[string]eventInternal.EventType{
		"container_stop":   eventInternal.EventTypeContainerStop,
		"container_delete": eventInternal.EventTypeContainerDelete,
		"container_create": eventInternal.EventTypeContainerCreate,
		"container_start":  eventInternal.EventTypeContainerStart,
		"container_update": eventInternal.EventTypeContainerUpdate,
	}
)

func updateLabelPolicy(lifecycleCtx context.Context, guardQuadletManaged func(context.Context, map[string]string) error) updater.LabelPolicy {
	return updater.LabelPolicy{
		UnmanagedReasonFunc: func(l map[string]string) string {
			if types.QuadletUnit(l) != "" {
				// The updater label callback has no operation context.
				ctx, cancel := context.WithTimeout(lifecycleCtx, timeouts.DefaultDockerAPI)
				defer cancel()
				err := guardQuadletManaged(ctx, l)
				if errors.Is(err, common.ErrContainerQuadletManaged) {
					return "managed by a Podman quadlet; updates run through Podman auto-update"
				}
				if err != nil {
					return err.Error()
				}
			}
			switch {
			case l[api.HookLabel] != "":
				return "Compose pre_start hook runner; it updates with its service"
			case l[projects.JobRunLabel] != "":
				return "Compose job run; it uses the updated image on its next run"
			}
			return ""
		},
	}
}

func NewUpdaterService(p UpdaterServiceParams) (*UpdaterService, error) {
	service := &UpdaterService{
		admission: p.Admission,
		patches: patch.New(patch.ServiceParams{
			KV:              p.KV,
			SettingsService: p.SettingsService,
			DockerService:   p.DockerService,
			ImageService:    p.ImageService,
		}),
		registryLimiter: registry.NewRegistryRateLimiter(),
		deps: updaterDependencies{
			DB:                     p.DB,
			Docker:                 p.DockerService,
			Settings:               p.SettingsService,
			Projects:               p.ProjectService,
			ImagePuller:            p.ImageService,
			ImageUpdates:           p.ImageUpdateService,
			RegistryDigestResolver: p.RegistryService,
			Events:                 p.EventService,
			Notifications:          p.NotificationService,
			SelfUpgrade:            p.SelfUpgrader,
			Activity:               p.ActivityService,
			Vulnerabilities:        p.VulnerabilityService,
			Builds:                 p.BuildService,
			SystemUser:             types.SystemUser,
		},
	}
	// keep: recovery callbacks bind to the allocated service
	service.recovery = recovery.NewService(recovery.ServiceParams{
		DockerService:  p.DockerService,
		Images:         p.ImageService,
		PendingUpdates: service.PendingImageUpdates,
		ActivityID:     activityIDFromContext,
		AcquireUpdate: func(ctx context.Context, ids []string) (context.Context, func(), error) {
			return service.acquireUpdate(ctx, ids, false)
		},
		ApplyPending: service.ApplyPending,
	})
	// keep: execution callbacks bind to the allocated service and its recovery
	service.execution = execution.NewService(execution.Dependencies{
		Config: p.Config,
		Roles:  p.RoleService,
		AcquireUpdate: func(ctx context.Context, ids []string) (context.Context, func(), error) {
			return service.acquireUpdate(ctx, ids, false)
		},
		UpdateBusy:       errUpdateBusy,
		RunUpdate:        service.runSingleContainerUpdate,
		RecordUpdate:     service.recordSingleContainerUpdate,
		FreezeContainer:  service.recovery.FreezeContainer,
		ConfirmTarget:    service.recovery.ConfirmTarget,
		SelfUpdating:     selfUpdateTriggered,
		ResumeTarget:     service.recovery.ResumeTarget,
		WithFrozenTarget: service.recovery.WithSingleTarget,
	})
	// The self container ID routes Arcane through the CLI self-updater even without its labels.
	selfContainerID, selfErr := cgroup.CurrentContainerID()
	engine, err := updater.New(updater.Config{
		DockerClientProvider:   service,
		ImagePuller:            service,
		PendingStore:           service,
		RunRecorder:            service,
		Settings:               service,
		RegistryDigestResolver: p.RegistryService,
		RegistryTagLister:      service,
		TagCandidateFilter:     service,
		ProjectUpdater:         service,
		SelfUpdater:            service,
		Notifier:               service,
		EventRecorder:          service,
		UsedImageCollector:     updater.UsedImageCollectorFunc(service.CollectUsedImages),
		LabelPolicy:            updateLabelPolicy(p.LifecycleCtx, p.PodmanService.GuardQuadletManaged),
		SelfContainerID:        kit.Ternary(selfErr != nil, "", selfContainerID),
		OperationTimeout:       timeouts.DefaultAutoUpdateOperation,
		Logger:                 slog.Default(),
	})
	if err != nil {
		return nil, fmt.Errorf("configure updater engine: %w", err)
	}
	// keep: the engine is configured with the allocated service
	service.engine = engine
	p.EventService.Correlation.SetUpdatingContainers(func() []string { return engine.Status().ContainerIDs })
	return service, nil
}

func (s *UpdaterService) ApplyPending(ctx context.Context, options types.UpdaterOptions) (out *types.UpdaterResult, err error) {
	containerIDs, err := s.pendingContainerIDs(ctx, options)
	if err != nil {
		return nil, err
	}
	var release func()
	ctx, release, err = s.acquireUpdate(ctx, containerIDs, true)
	if err != nil {
		return nil, err
	}
	defer release()
	start := time.Now()
	batchCompleted := false
	started, startErr := s.deps.Activity.StartActivity(ctx, activity.StartRequest{
		EnvironmentID: "0",
		Type:          types.ActivityTypeAutoUpdate,
		Queue:         true,
		ResourceType:  new("system"),
		ResourceName:  new("Auto update"),
		Step:          "Planning updates",
		LatestMessage: "Auto-update run started",
		Metadata:      database.JSON{"dryRun": options.DryRun},
	})
	if startErr != nil {
		slog.DebugContext(ctx, "failed to start auto-update activity", "error", startErr)
	}
	activityID := kit.FromPtr(started).ID
	if activityID != "" {
		ctx = contextWithActivityID(s.deps.Activity.Track(ctx, activityID), activityID)
	}
	out = &types.UpdaterResult{Items: []types.UpdaterResourceResult{}}
	progress := &updateProgress{}
	ctx = context.WithValue(ctx, updateProgressKey{}, progress)

	defer func() {
		// keep: stamps the named result on every return path
		out.Duration = cmp.Or(out.Duration, time.Since(start).String())
		// keep: stamps the named result on every return path
		out.ActivityID = kit.NonZeroPtr(activityID)
		err = progress.completeBatch(ctx, options, out, batchCompleted, err)
		s.completeAutoUpdateActivity(ctx, activityID, "Auto-update run completed", func() string {
			switch {
			case err != nil:
				return err.Error()
			case out.Failed > 0:
				return fmt.Sprintf("%d update action(s) failed", out.Failed)
			}
			return ""
		}())
	}()

	if activityID != "" {
		// Bounded so a long queue fails the activity instead of stranding it queued.
		if slotErr := s.deps.Activity.AwaitActivitySlotBounded(ctx, activityID, "0"); slotErr != nil {
			return out, slotErr
		}
	}

	if applyErr := s.applyBatch(ctx, options, out); applyErr != nil {
		return out, applyErr
	}
	batchCompleted = true
	return out, nil
}

// Kit's batch results may refer to the old tag, which already points at the new image after a pull.
func (s *UpdaterService) imagesBeforeUpdate(ctx context.Context) map[string]string {
	if !s.deps.Settings.GetBoolSetting(ctx, "pruneAfterUpdating") {
		return nil
	}
	containers, err := s.deps.Docker.ListContainers(ctx, true)
	if err != nil {
		slog.WarnContext(ctx, "could not collect container images before update", "error", err)
		return nil
	}
	previous := make(map[string]string, len(containers))
	for _, c := range containers {
		previous[c.ID] = c.ImageID
	}
	return previous
}

func (s *UpdaterService) pruneUpdatedImages(ctx context.Context, previous map[string]string, items []types.UpdaterResourceResult) {
	if len(previous) == 0 {
		return
	}
	updated := make(map[string]string)
	for _, item := range items {
		if item.ResourceType != "container" || !item.UpdateApplied || previous[item.ResourceID] == "" {
			continue
		}
		if item.Status == types.UpdaterStatusUpdated || item.Status == types.UpdaterStatusRestarted {
			updated[strings.TrimPrefix(item.ResourceName, "/")] = previous[item.ResourceID]
		}
	}
	s.deps.ImagePuller.PruneAfterUpdate(ctx, updated, s.deps.SystemUser)
}

func (s *UpdaterService) applyBatch(ctx context.Context, options types.UpdaterOptions, out *types.UpdaterResult) error {
	batch := &containerUpdateBatch{}
	ctx = context.WithValue(context.WithValue(ctx, containerUpdateBatchContextKey{}, batch), ignoreSettingsExclusionsKey{}, options.IgnoreSettingsExclusions)
	defer func() {
		batch.Lock()
		entries := batch.entries
		batch.Unlock()
		if len(entries) == 0 {
			return
		}
		notifyCtx, cancelNotify := context.WithTimeout(context.WithoutCancel(ctx), timeouts.DefaultHTTPClient)
		defer cancelNotify()
		if err := s.deps.Notifications.SendBatchContainerUpdateNotification(notifyCtx, entries); err != nil {
			slog.ErrorContext(ctx, "failed to send batched container update notification", "error", err, "count", len(entries))
		}
	}()
	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()
	if len(options.ResourceIds) == 0 {
		var cancelApply context.CancelFunc
		runCtx, cancelApply = context.WithTimeout(runCtx, timeouts.DefaultAutoUpdateApply)
		defer cancelApply()
	}
	activityID := activityIDFromContext(ctx)

	s.recordAutoUpdateEvent(ctx, eventInternal.EventSeverityInfo, database.JSON{
		"phase":       "start",
		"dryRun":      options.DryRun,
		"forceUpdate": options.ForceUpdate,
		"scopedType":  options.Type,
		"scopedCount": len(options.ResourceIds),
		"time":        time.Now().UTC().Format(time.RFC3339),
	})
	s.appendAutoUpdateActivityMessage(ctx, activityID, "Planning pending updates", "Planning updates", 5)

	var previous map[string]string
	if !options.DryRun {
		previous = s.imagesBeforeUpdate(runCtx)
	}
	var applyErr error
	if len(options.ResourceIds) > 0 {
		applyErr = s.applyScopedUpdates(runCtx, options, out)
	} else {
		moduleResult, engineErr := s.engine.ApplyPending(runCtx, updater.Options{
			Force:                    options.ForceUpdate,
			DryRun:                   options.DryRun,
			IgnoreSettingsExclusions: options.IgnoreSettingsExclusions,
		})
		if moduleResult == nil {
			return cmp.Or(engineErr, errors.New("updater returned no batch result"))
		}
		*out = *resultFromModule(moduleResult)
		s.logResultItems(ctx, out)
		applyErr = engineErr
	}

	// The engine can report a bookkeeping error after applying individual updates.
	s.pruneUpdatedImages(runCtx, previous, out.Items)
	if applyErr != nil {
		return applyErr
	}
	if !options.DryRun {
		s.appendAutoUpdateActivityMessage(ctx, activityID, "Cleaning up update records", "Cleaning up", 95)
		if cleanupErr := s.deps.ImageUpdates.CleanupOrphanedRecords(runCtx, false); cleanupErr != nil {
			slog.WarnContext(ctx, "cleanup orphaned update records failed", "error", cleanupErr)
		}
	}

	s.recordAutoUpdateEvent(ctx, eventInternal.EventSeverityInfo, database.JSON{
		"phase":     "complete",
		"checked":   out.Checked,
		"updated":   out.Updated,
		"restarted": out.Restarted,
		"skipped":   out.Skipped,
		"failed":    out.Failed,
		"duration":  out.Duration,
		"time":      time.Now().UTC().Format(time.RFC3339),
	})
	return nil
}

func (s *UpdaterService) pendingContainerIDs(ctx context.Context, options types.UpdaterOptions) ([]string, error) {
	if len(options.ResourceIds) > 0 {
		containerIDs, _, _, _, err := s.scopedContainerIDs(ctx, options)
		return containerIDs, err
	}
	if frozen, ok := s.recovery.FrozenRecords(ctx); ok {
		return s.recordContainerIDs(ctx, frozen)
	}
	records, err := s.deps.DB.ListPendingImageRefs(ctx)
	if err != nil {
		return nil, fmt.Errorf("query pending image updates: %w", err)
	}
	pending := make([]updater.ImageUpdateRecord, 0, len(records))
	for _, record := range records {
		pending = append(pending, updater.ImageUpdateRecord{
			ContainerID: record.ContainerID,
			Repository:  record.Repository,
			Tag:         record.Tag,
		})
	}
	return s.recordContainerIDs(ctx, pending)
}

func (s *UpdaterService) recordContainerIDs(ctx context.Context, records []updater.ImageUpdateRecord) ([]string, error) {
	containerIDs := make([]string, 0, len(records))
	imageRefs := make([]string, 0, len(records))
	for _, record := range records {
		if record.ContainerID != "" {
			containerIDs = append(containerIDs, record.ContainerID)
			continue
		}
		imageRefs = append(imageRefs, record.ImageRef())
	}
	imageContainerIDs, _, _, _, err := s.scopedContainerIDs(ctx, types.UpdaterOptions{Type: "image", ResourceIds: imageRefs})
	if err != nil {
		return nil, err
	}
	return kit.Unique(kit.TrimNonEmpty(slices.Concat(containerIDs, imageContainerIDs))), nil
}

func (s *UpdaterService) skippedImageRefs(ctx context.Context) (map[string]bool, error) {
	records, err := s.deps.DB.ListPendingAndSkippedImages(ctx)
	if err != nil {
		return nil, fmt.Errorf("query skipped image updates: %w", err)
	}
	skipped := make(map[string]bool, len(records))
	for _, record := range records {
		ref := refs.NormalizeImageUpdateRef(record.Repository + ":" + record.Tag)
		previous, seen := skipped[ref]
		skipped[ref] = record.Skipped && (previous || !seen)
	}
	return skipped, nil
}

func (s *UpdaterService) keptImageRefs(ctx context.Context) (map[string]bool, error) {
	kept, err := s.skippedImageRefs(ctx)
	if err != nil {
		return nil, err
	}
	selected, explicit := ctx.Value(selectedContainerKey{}).(string)
	if !explicit {
		return kept, nil
	}
	inspected, err := s.deps.Docker.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerInspectResult, error) {
		return compat.ContainerInspectWithCompatibility(ctx, dockerClient, selected, mobyClient.ContainerInspectOptions{})
	})
	if err != nil {
		return nil, fmt.Errorf("inspect updated container: %w", err)
	}
	delete(kept, refs.NormalizeImageUpdateRef(kit.FromPtr(inspected.Container.Config).Image))
	return kept, nil
}

func (s *UpdaterService) updateContainer(ctx context.Context, containerID string, options updater.Options) (*updater.Result, error) {
	return s.engine.UpdateContainer(context.WithValue(ctx, selectedContainerKey{}, containerID), containerID, options)
}

func (s *UpdaterService) scopedContainerIDs(ctx context.Context, options types.UpdaterOptions) ([]string, map[string]string, map[string]string, map[string]bool, error) {
	requested := kit.TrimNonEmpty(options.ResourceIds)
	scope := strings.ToLower(strings.TrimSpace(options.Type))
	switch {
	case (scope == "" || scope == "container") && slices.ContainsFunc(requested, common.HasDotSegment):
		return nil, nil, nil, nil, common.Classify(common.ErrBadRequest, common.ErrDotSegmentReference)
	case len(requested) == 0, scope == "", scope == "container":
		return requested, nil, nil, nil, nil
	case scope != "project" && scope != "image":
		return nil, nil, nil, nil, common.Classify(common.ErrBadRequest, fmt.Errorf("unsupported scoped update type %q", options.Type))
	}
	// Projects match by lowercase Compose project name; images by ID or normalized reference.
	wanted := make(map[string]bool, len(requested)*2)
	localServices := map[string]string{}
	projectIDs := map[string]string{}
	for _, ref := range requested {
		if scope == "image" {
			wanted[ref], wanted[refs.NormalizeImageUpdateRef(ref)] = true, true
			continue
		}
		name, discovered := strings.CutPrefix(ref, "compose:")
		if !discovered {
			if project, lookupErr := s.deps.Projects.GetProjectFromDatabaseByID(ctx, ref); lookupErr == nil && project != nil {
				name = cmp.Or(strings.TrimSpace(kit.FromPtr(project.ComposeProjectName)), strings.TrimSpace(project.Name), name)
			}
		}
		projectKey := strings.ToLower(strings.TrimSpace(name))
		wanted[projectKey] = true
		if discovered {
			continue
		}
		details, detailsErr := s.deps.Projects.GetProjectDetails(ctx, ref, types.ProjectDetailsOptions{IncludeServiceConfigs: true})
		if detailsErr != nil {
			continue
		}
		projectIDs[projectKey] = ref
		for _, svc := range details.Services {
			localServices[projectKey+"/"+svc.Name] = cmp.Or(
				kit.Ternary(svc.Build != nil, "locally built image", ""),
				kit.Ternary(projects.ResolveServiceImagePullMode(svc).Mode == projects.ImagePullModeNever, "pull_policy: never", ""),
			)
		}
	}
	delete(wanted, "")
	sourceRecords, sourceErr := s.deps.DB.ListPendingSourceImages(ctx)
	if sourceErr != nil {
		return nil, nil, nil, nil, fmt.Errorf("query pending source updates: %w", sourceErr)
	}
	rebuildable := map[string]bool{}
	for _, record := range sourceRecords {
		rebuildable[record.ID], rebuildable[record.ImageID] = true, true
	}
	delete(rebuildable, "")
	containers, _, _, _, listErr := s.deps.Docker.GetAllContainers(ctx)
	if listErr != nil {
		return nil, nil, nil, nil, fmt.Errorf("list containers: %w", listErr)
	}
	skippedRefs, skippedErr := s.skippedImageRefs(ctx)
	if skippedErr != nil {
		return nil, nil, nil, nil, skippedErr
	}
	configuredRef := func(summary mobyContainer.Summary) string {
		configured, _ := s.deps.Docker.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (string, error) {
			return imageref.ConfiguredImage(ctx, dockerClient, summary), nil
		})
		return refs.NormalizeImageUpdateRef(configured)
	}
	matches := func(summary mobyContainer.Summary) bool {
		return docker.ComposeServiceLabel(summary.Labels) != "" && wanted[strings.ToLower(strings.TrimSpace(docker.ComposeProjectLabel(summary.Labels)))]
	}
	if scope == "image" {
		matches = func(summary mobyContainer.Summary) bool {
			return wanted[summary.ImageID] || wanted[configuredRef(summary)]
		}
	}
	var matched []string
	skips, checkRecords, running := map[string]string{}, map[string]string{}, map[string]bool{}
	for _, summary := range containers {
		if !matches(summary) {
			continue
		}
		projectKey := strings.ToLower(strings.TrimSpace(docker.ComposeProjectLabel(summary.Labels)))
		matched = append(matched, summary.ID)
		checkRecords[summary.ID] = kit.Ternary(projectIDs[projectKey] != "", "project::"+projectIDs[projectKey]+"::"+docker.ComposeServiceLabel(summary.Labels), "")
		skips[summary.ID] = kit.Ternary(
			rebuildable[summary.ImageID] || rebuildable[checkRecords[summary.ID]],
			"",
			localServices[projectKey+"/"+docker.ComposeServiceLabel(summary.Labels)],
		)
		running[summary.ID] = summary.State == mobyContainer.StateRunning
		if !running[summary.ID] && !options.ForceUpdate && skippedRefs[configuredRef(summary)] {
			skips[summary.ID] = cmp.Or(skips[summary.ID], skippedVersionReason)
		}
	}
	return matched, skips, checkRecords, running, nil
}

func (s *UpdaterService) applyScopedUpdates(ctx context.Context, options types.UpdaterOptions, out *types.UpdaterResult) error {
	containerIDs, skipReasons, checkRecords, running, err := s.scopedContainerIDs(ctx, options)
	if err != nil {
		return err
	}
	if len(containerIDs) == 0 {
		return common.ErrUpdaterNoContainersMatched
	}

	var (
		items                                        = out.Items
		checked, updated, restarted, skipped, failed int
		engineErrs                                   []error
		completed                                    bool
		pending                                      []string
	)
	defer func() {
		*out = types.UpdaterResult{ //exhaustruct:enforce
			Success:    kit.Ternary(completed, out.Failed+failed == 0, out.Success),
			Checked:    out.Checked + checked,
			Updated:    out.Updated + updated,
			Restarted:  out.Restarted + restarted,
			Skipped:    out.Skipped + skipped,
			Failed:     out.Failed + failed,
			StartTime:  out.StartTime,
			EndTime:    out.EndTime,
			Duration:   out.Duration,
			Items:      items,
			ActivityID: out.ActivityID,
		}
	}()
	projectOrImage := slices.Contains([]string{"project", "image"}, strings.ToLower(strings.TrimSpace(options.Type)))
	scoped := make(map[string]string, len(containerIDs))
	for _, containerID := range containerIDs {
		reason := skipReasons[containerID]
		switch {
		case reason == "" && projectOrImage && !options.ForceUpdate && running[containerID]:
			scoped[containerID] = checkRecords[containerID]
			continue
		case reason == "":
			pending = append(pending, containerID)
			continue
		}
		checked++
		skipped++
		items = append(items, types.UpdaterResourceResult{
			ResourceID:   containerID,
			ResourceType: "container",
			Status:       types.UpdaterStatusSkipped,
			Error:        reason,
		})
		if progressErr := jobcontext.Progress(ctx, types.TargetOutcome{
			ID:           containerID,
			ResourceType: "container",
			Status:       types.RunStatusSkipped,
			Message:      reason,
		}); progressErr != nil {
			return progressErr
		}
	}

	if len(scoped) > 0 {
		moduleResult, engineErr := s.engine.ApplyPending(context.WithValue(ctx, scopedPendingKey{}, scoped), updater.Options{
			DryRun:                   options.DryRun,
			IgnoreSettingsExclusions: options.IgnoreSettingsExclusions,
		})
		if moduleResult == nil {
			return cmp.Or(engineErr, errors.New("updater returned no batch result"))
		}
		partial := resultFromModule(moduleResult)
		checked += partial.Checked
		updated += partial.Updated
		restarted += partial.Restarted
		skipped += partial.Skipped
		failed += partial.Failed
		items = append(items, partial.Items...)
		if engineErr != nil {
			engineErrs = append(engineErrs, engineErr)
		}
	}

	pendingServices, err := s.composeServiceKeys(ctx, kit.Ternary(projectOrImage, nil, pending))
	if err != nil {
		return err
	}

	for index, containerID := range pending {
		if ctx.Err() != nil {
			for _, remainingID := range pending[index:] {
				failed++
				items = append(items, types.UpdaterResourceResult{
					ResourceID:   remainingID,
					ResourceType: "container",
					Status:       types.UpdaterStatusFailed,
					Error:        fmt.Sprintf("update deadline exceeded before update: %v", ctx.Err()),
				})
				if progressErr := jobcontext.Progress(ctx, types.TargetOutcome{
					ID:           remainingID,
					ResourceType: "container",
					Status:       types.RunStatusFailed,
					Message:      fmt.Sprintf("update deadline exceeded before update: %v", ctx.Err()),
				}); progressErr != nil {
					return errors.Join(progressErr, errors.Join(engineErrs...))
				}
			}
			return errors.Join(append(engineErrs, ctx.Err())...)
		}
		if progressErr := jobcontext.Progress(ctx, types.TargetOutcome{
			ID:           containerID,
			ResourceType: "container",
			Status:       types.RunStatusRunning,
		}); progressErr != nil {
			return progressErr
		}
		moduleResult, engineErr := s.updatePendingContainer(ctx, containerID, pendingServices[containerID], updater.Options{
			Force:                    options.ForceUpdate,
			DryRun:                   options.DryRun,
			IgnoreSettingsExclusions: options.IgnoreSettingsExclusions,
		})
		partial := resultFromModule(moduleResult)
		checked += partial.Checked
		updated += partial.Updated
		restarted += partial.Restarted
		skipped += partial.Skipped
		failed += partial.Failed
		items = append(items, partial.Items...)
		if projectOrImage && errors.Is(engineErr, updater.ErrContainerNotFound) {
			skipped++
			items = append(items, types.UpdaterResourceResult{
				ResourceID:   containerID,
				ResourceType: "container",
				Status:       types.UpdaterStatusSkipped,
				Error:        "recreated by an earlier service update",
			})
			if progressErr := jobcontext.Progress(ctx, types.TargetOutcome{
				ID:           containerID,
				ResourceType: "container",
				Status:       types.RunStatusSkipped,
				Message:      "recreated by an earlier service update",
			}); progressErr != nil {
				return errors.Join(progressErr, errors.Join(engineErrs...))
			}
			continue
		}
		if engineErr != nil {
			failed++
			items = append(items, types.UpdaterResourceResult{
				ResourceID:   containerID,
				ResourceType: "container",
				Status:       types.UpdaterStatusFailed,
				Error:        engineErr.Error(),
			})
			engineErrs = append(engineErrs, fmt.Errorf("%s: %w", containerID, engineErr))
		}
		if progressErr := jobcontext.Progress(ctx, types.TargetOutcome{
			ID:           containerID,
			ResourceType: "container",
			Status: func() types.RunStatus {
				switch {
				case engineErr != nil, partial.Failed > 0:
					return types.RunStatusFailed
				case moduleResult == nil:
					return types.RunStatusNeedsAttention
				case partial.Skipped > 0:
					return types.RunStatusSkipped
				}
				return types.RunStatusSucceeded
			}(),
			Message: func() string {
				if engineErr == nil {
					return ""
				}
				return engineErr.Error()
			}(),
		}); progressErr != nil {
			return errors.Join(progressErr, errors.Join(engineErrs...))
		}
	}
	s.logResultItems(ctx, &types.UpdaterResult{Items: items})
	completed = true
	if failed > 0 {
		return nil
	}
	return errors.Join(engineErrs...)
}

func (s *UpdaterService) composeServiceKeys(ctx context.Context, containerIDs []string) (map[string]string, error) {
	if len(containerIDs) < 2 {
		return map[string]string{}, nil
	}
	containers, _, _, _, err := s.deps.Docker.GetAllContainers(ctx)
	if err != nil {
		return nil, fmt.Errorf("list containers: %w", err)
	}
	keys := make(map[string]string, len(containerIDs))
	for _, summary := range containers {
		if slices.Contains(containerIDs, summary.ID) && docker.ComposeServiceLabel(summary.Labels) != "" {
			keys[summary.ID] = docker.ComposeProjectLabel(summary.Labels) + "/" + docker.ComposeServiceLabel(summary.Labels)
		}
	}
	return keys, nil
}

func (s *UpdaterService) updatePendingContainer(ctx context.Context, containerID, serviceKey string, options updater.Options) (*updater.Result, error) {
	moduleResult, err := s.updateContainer(ctx, containerID, options)
	if serviceKey == "" || !errors.Is(err, updater.ErrContainerNotFound) {
		return moduleResult, err
	}
	containers, _, _, _, listErr := s.deps.Docker.GetAllContainers(ctx)
	if listErr != nil {
		return moduleResult, err
	}
	current := slices.IndexFunc(containers, func(summary mobyContainer.Summary) bool {
		return docker.ComposeProjectLabel(summary.Labels)+"/"+docker.ComposeServiceLabel(summary.Labels) == serviceKey
	})
	if current < 0 {
		return moduleResult, err
	}
	return s.updateContainer(ctx, containers[current].ID, options)
}

func (s *UpdaterService) UpdateSingleContainer(ctx context.Context, containerID string) (out *types.UpdaterResult, err error) {
	started, workCtx, err := s.deps.Activity.StartTrackedActivity(ctx, s.singleContainerActivityRequest(ctx, containerID))
	if err != nil {
		return nil, fmt.Errorf("start container update activity: %w", err)
	}
	defer func() {
		s.finishSingleContainerUpdate(workCtx, started.ID, out, err)
	}()
	defer concurrency.RecoverToError(&err, "single container update")
	return s.runSingleContainerUpdate(workCtx, containerID, started.ID)
}

func (s *UpdaterService) AcceptSingleContainerUpdate(ctx context.Context, containerID string) (*types.Activity, error) {
	activityID, err := s.execution.Submit(ctx, containerID, s.singleContainerActivityRequest(ctx, containerID))
	if err != nil {
		return nil, err
	}
	detail, err := s.deps.Activity.GetActivityDetail(ctx, "0", activityID, 1)
	if err != nil {
		return nil, err
	}
	return &detail.Activity, nil
}

func (s *UpdaterService) runSingleContainerUpdate(ctx context.Context, containerID, activityID string) (out *types.UpdaterResult, err error) {
	var release func()
	ctx, release, err = s.acquireUpdate(ctx, []string{containerID}, true)
	if err != nil {
		return nil, err
	}
	defer release()
	start := time.Now()
	out = &types.UpdaterResult{Items: []types.UpdaterResourceResult{}}
	defer func() {
		// keep: stamps the named result on every return path
		out.Duration = cmp.Or(out.Duration, time.Since(start).String())
		// keep: stamps the named result on every return path
		out.ActivityID = kit.NonZeroPtr(activityID)
	}()
	ctx = contextWithActivityID(ctx, activityID)
	if activityID != "" {
		if slotErr := s.deps.Activity.AwaitActivitySlotBounded(ctx, activityID, "0"); slotErr != nil {
			return out, slotErr
		}
	}

	if ctxErr := ctx.Err(); ctxErr != nil {
		return out, ctxErr
	}

	previous := s.imagesBeforeUpdate(ctx)
	// The caller picked this container, so the autoUpdateExcludedContainers setting and the
	// updater opt-out label do not apply here; immutable references still do.
	moduleResult, err := s.updateContainer(ctx, containerID, updater.Options{IgnoreSettingsExclusions: true})
	if moduleResult != nil {
		out = resultFromModule(moduleResult)
		s.logResultItems(ctx, out)
		if err == nil {
			s.pruneUpdatedImages(ctx, previous, out.Items)
		}
	}
	if errors.Is(err, updater.ErrContainerNotFound) {
		err = common.Classify(common.ErrNotFound, err)
	}
	return out, err
}

func (s *UpdaterService) GetStatus() types.UpdaterStatus {
	status := s.engine.Status()
	return types.UpdaterStatus{
		UpdatingContainers: status.UpdatingContainers,
		UpdatingProjects:   status.UpdatingProjects,
		ContainerIds:       status.ContainerIDs,
		ProjectIds:         status.ProjectIDs,
	}
}

func (s *UpdaterService) AggregateHistory(ctx context.Context, limit int) (types.ApiResponse[[]types.AutoUpdateRecord], error) {
	collection, err := httpx.CollectEnvironments[types.ApiResponse[[]types.AutoUpdateRecord]](ctx, nil)
	if err != nil {
		return types.ApiResponse[[]types.AutoUpdateRecord]{}, err
	}
	records := make([]types.AutoUpdateRecord, 0)
	for _, result := range collection.Results {
		for _, record := range result.Value.Data {
			record.SetEnvironment(result.Environment)
			records = append(records, record)
		}
	}
	slices.SortStableFunc(records, func(a, b types.AutoUpdateRecord) int {
		return b.StartTime.Compare(a.StartTime)
	})
	return types.ApiResponse[[]types.AutoUpdateRecord]{
		Success:            true,
		Data:               records[:min(len(records), limit)],
		FailedEnvironments: collection.Failures,
	}, nil
}

// GetOverview summarizes the container updates recorded over the last days days.
func (s *UpdaterService) GetOverview(ctx context.Context, days int) (*types.UpdaterOverview, error) {
	since := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, 1-days)
	records, err := s.deps.DB.ListContainerUpdatesSince(ctx, since)
	if err != nil {
		return nil, fmt.Errorf("get update overview: %w", err)
	}

	// Records carry no project, so it is read from the containers that still exist.
	projectByContainer := map[string]string{}
	listed, listErr := s.deps.Docker.ListContainers(ctx, false)
	if listErr != nil {
		// The history stays readable without Docker; the response flags the missing project data.
		slog.WarnContext(ctx, "failed to list containers for update overview", "error", listErr)
	}
	for _, summary := range listed {
		for _, name := range summary.Names {
			projectByContainer[strings.TrimPrefix(name, "/")] = docker.ComposeProjectLabel(summary.Labels)
		}
	}

	var updated, failed, blocked int
	var untagged types.EnvironmentTag // rows are tagged when environments are merged
	trend := map[string]types.UpdaterTrendPoint{}
	containers := map[string]types.UpdatedResource{}
	projectTotals := map[string]types.UpdatedResource{}
	recent := []types.RecentUpdate{}
	var failures []types.FailedUpdate
	for _, record := range records {
		day := record.StartTime.UTC().Format(time.DateOnly)
		point := cmp.Or(trend[day], types.UpdaterTrendPoint{Date: day})
		switch {
		case record.UpdateApplied:
			name := strings.TrimPrefix(record.ResourceName, "/")
			project := projectByContainer[name]
			updated++
			point.Updated++
			// Records are newest first, so the first one seen holds the last update time.
			containers[name] = types.UpdatedResource{ //exhaustruct:enforce
				LastUpdatedAt:  cmp.Or(containers[name].LastUpdatedAt, record.StartTime),
				EnvironmentTag: untagged,
				Name:           name,
				Project:        project,
				Updates:        containers[name].Updates + 1,
			}
			if project != "" {
				projectTotals[project] = types.UpdatedResource{ //exhaustruct:enforce
					LastUpdatedAt:  cmp.Or(projectTotals[project].LastUpdatedAt, record.StartTime),
					EnvironmentTag: untagged,
					Name:           project,
					Project:        "",
					Updates:        projectTotals[project].Updates + 1,
				}
			}
			if len(recent) < overviewListLimit {
				newImage, _ := record.NewImageVersions["main"].(string)
				recent = append(recent, types.RecentUpdate{ //exhaustruct:enforce
					UpdatedAt:      record.StartTime,
					EnvironmentTag: untagged,
					Name:           name,
					Project:        project,
					Image:          newImage,
				})
			}
		case record.Status == types.UpdaterStatusFailed:
			failed++
			if len(failures) < overviewListLimit {
				failures = append(failures, types.FailedUpdate{ //exhaustruct:enforce
					FailedAt:       record.StartTime,
					EnvironmentTag: untagged,
					Name:           strings.TrimPrefix(record.ResourceName, "/"),
					Error:          kit.FromPtr(record.Error),
				})
			}
			point.Failed++
		case record.Status == types.UpdaterStatusBlocked:
			blocked++
			point.Blocked++
		default:
			continue
		}
		trend[day] = point
	}

	return &types.UpdaterOverview{ //exhaustruct:enforce
		Trend:               sortedTrend(trend),
		TopContainers:       topUpdatedResources(slices.Collect(maps.Values(containers))),
		TopProjects:         topUpdatedResources(slices.Collect(maps.Values(projectTotals))),
		Recent:              recent,
		Failures:            failures,
		ProjectsUnavailable: listErr != nil,
		Totals: types.UpdaterOverviewTotals{ //exhaustruct:enforce
			Updated:    updated,
			Failed:     failed,
			Blocked:    blocked,
			Containers: len(containers),
			Projects:   len(projectTotals),
		},
	}, nil
}

func (s *UpdaterService) AggregateOverview(ctx context.Context) (types.ApiResponse[types.UpdaterOverview], error) {
	return httpx.CollectEnvironmentData(ctx, nil, func(environments []types.EnvironmentData[types.UpdaterOverview]) types.UpdaterOverview {
		var totals types.UpdaterOverviewTotals
		var containers, projectTotals []types.UpdatedResource
		var failures []types.FailedUpdate
		projectsUnavailable := false
		trend := map[string]types.UpdaterTrendPoint{}
		recent := []types.RecentUpdate{}
		for _, environment := range environments {
			overview := environment.Data
			projectsUnavailable = projectsUnavailable || overview.ProjectsUnavailable
			totals = types.UpdaterOverviewTotals{ //exhaustruct:enforce
				Updated:    totals.Updated + overview.Totals.Updated,
				Failed:     totals.Failed + overview.Totals.Failed,
				Blocked:    totals.Blocked + overview.Totals.Blocked,
				Containers: totals.Containers + overview.Totals.Containers,
				Projects:   totals.Projects + overview.Totals.Projects,
			}
			for _, point := range overview.Trend {
				trend[point.Date] = types.UpdaterTrendPoint{ //exhaustruct:enforce
					Date:    point.Date,
					Updated: trend[point.Date].Updated + point.Updated,
					Failed:  trend[point.Date].Failed + point.Failed,
					Blocked: trend[point.Date].Blocked + point.Blocked,
				}
			}
			for _, resource := range overview.TopContainers {
				resource.SetEnvironment(environment.Environment)
				containers = append(containers, resource)
			}
			for _, resource := range overview.TopProjects {
				resource.SetEnvironment(environment.Environment)
				projectTotals = append(projectTotals, resource)
			}
			for _, failure := range overview.Failures {
				failure.SetEnvironment(environment.Environment)
				failures = append(failures, failure)
			}
			for _, update := range overview.Recent {
				update.SetEnvironment(environment.Environment)
				recent = append(recent, update)
			}
		}
		slices.SortStableFunc(failures, func(a, b types.FailedUpdate) int {
			return b.FailedAt.Compare(a.FailedAt)
		})
		slices.SortStableFunc(recent, func(a, b types.RecentUpdate) int {
			return b.UpdatedAt.Compare(a.UpdatedAt)
		})
		return types.UpdaterOverview{ //exhaustruct:enforce
			Trend:               sortedTrend(trend),
			TopContainers:       topUpdatedResources(containers),
			TopProjects:         topUpdatedResources(projectTotals),
			Recent:              recent[:min(len(recent), overviewListLimit)],
			Failures:            failures[:min(len(failures), overviewListLimit)],
			ProjectsUnavailable: projectsUnavailable,
			Totals:              totals,
		}
	})
}

func sortedTrend(trend map[string]types.UpdaterTrendPoint) []types.UpdaterTrendPoint {
	return slices.SortedFunc(maps.Values(trend), func(a, b types.UpdaterTrendPoint) int {
		return cmp.Compare(a.Date, b.Date)
	})
}

// topUpdatedResources ranks resources by update count, most recent first on ties.
func topUpdatedResources(resources []types.UpdatedResource) []types.UpdatedResource {
	slices.SortFunc(resources, func(a, b types.UpdatedResource) int {
		return cmp.Or(cmp.Compare(b.Updates, a.Updates), b.LastUpdatedAt.Compare(a.LastUpdatedAt), cmp.Compare(a.Name, b.Name))
	})
	return resources[:min(len(resources), overviewListLimit)]
}

func (s *UpdaterService) AggregateApplyPending(ctx context.Context) (types.ApiResponse[*types.UpdaterResult], error) {
	scope, ok := httpx.EnvironmentScopeFromContext(ctx)
	if ok && scope.Timeout == 0 {
		ctx = httpx.WithEnvironmentScope(ctx, &httpx.EnvironmentScope{ //exhaustruct:enforce
			Handler: scope.Handler,
			Request: scope.Request,
			Resolve: scope.Resolve,
			Path:    scope.Path,
			IDs:     scope.IDs,
			Body:    scope.Body,
			Timeout: timeouts.DefaultAutoUpdateApply,
		})
	}
	return httpx.CollectEnvironmentData(ctx, nil, func(environments []types.EnvironmentData[*types.UpdaterResult]) *types.UpdaterResult {
		result := types.UpdaterResult{Items: []types.UpdaterResourceResult{}, Success: len(environments) == len(scope.IDs)}
		for _, environment := range environments {
			data := kit.FromPtr(environment.Data)
			result = types.UpdaterResult{
				Items:     slices.Concat(result.Items, data.Items),
				Checked:   result.Checked + data.Checked,
				Updated:   result.Updated + data.Updated,
				Restarted: result.Restarted + data.Restarted,
				Skipped:   result.Skipped + data.Skipped,
				Failed:    result.Failed + data.Failed,
				Success:   result.Success && data.Success,
			}
		}
		return &result
	})
}

// DeployPatches hands verified local tags to the same restart planner as registry updates.
func (s *UpdaterService) DeployPatches(ctx context.Context, patches []types.PatchRecord) ([]types.UpdaterResourceResult, error) {
	return s.patches.Run(ctx, patch.Request{Patches: patches}, s.restartPatches)
}

func (s *UpdaterService) restartPatches(ctx context.Context, plan patch.Plan) ([]types.UpdaterResourceResult, error) {
	runCtx, release, err := s.acquireUpdate(ctx, slices.Collect(maps.Keys(plan.Containers)), true)
	if err != nil {
		return nil, err
	}
	defer release()
	approved := runCtx.Value(approvedImagesKey{}).(*approvedImages)
	for ref, id := range plan.Pins {
		if checkErr := s.deps.ImagePuller.RequireLocalImage(runCtx, ref, id); checkErr != nil {
			return nil, checkErr
		}
		approved.refs[refs.NormalizeImageUpdateRef(ref)] = id
	}
	runCtx = context.WithValue(runCtx, patchTargetsKey{}, plan.Containers)
	// Patch deployments retain the previous image for rollback; this path also runs the rollback itself.
	// Only selected IDs are eligible. A clean patch can change the tag without changing the image ID.
	results, err := s.engine.RestartContainersUsingOldImages(runCtx, updater.RestartTargets{ByOldRef: plan.Targets, Force: true})
	return resultFromModule(&updater.Result{Items: results}).Items, err
}

func (s *UpdaterService) recordAutoUpdateEvent(ctx context.Context, severity eventInternal.EventSeverity, metadata database.JSON) {
	title, subject := func() (string, string) {
		phase := kit.As(metadata["phase"], "")
		switch phase {
		case "start":
			return "Auto-update run started", ""
		case "complete":
			return "Auto-update run completed", ""
		case "image_pull", "image":
			return "Auto-update: image pull", cmp.Or(kit.ToString(metadata["imageNew"]), kit.ToString(metadata["imageOld"]))
		case "image_prune":
			return "Auto-update: image prune", kit.ToString(metadata["imageId"])
		case "container":
			return "Auto-update: container", cmp.Or(kit.ToString(metadata["resourceName"]), kit.ToString(metadata["container"]), kit.ToString(metadata["containerId"]))
		case "project":
			return "Auto-update: project", cmp.Or(kit.ToString(metadata["projectName"]), kit.ToString(metadata["projectId"]))
		}
		return kit.Ternary(phase != "", "Auto-update: "+phase, "Auto-update"), ""
	}()
	_, err := s.deps.Events.CreateEvent(ctx, eventInternal.CreateEventRequest{
		Type:          eventInternal.EventTypeSystemAutoUpdate,
		Severity:      severity,
		Title:         title + kit.Ternary(subject != "", " "+subject, ""),
		ResourceType:  new("system"),
		ResourceName:  new("auto_updater"),
		EnvironmentID: new("0"),
		Metadata:      metadata,
	})
	if err != nil {
		slog.DebugContext(ctx, "failed to record auto-update event", "error", err)
	}
}

func (s *UpdaterService) DockerClient(ctx context.Context) (*mobyClient.Client, error) {
	return s.deps.Docker.GetClient(ctx)
}

func (s *UpdaterService) PullImage(ctx context.Context, imageRef string, progress io.Writer) error {
	writer := activity.NewWriter(ctx, activity.WriterOptions{
		Service:     s.deps.Activity,
		ActivityID:  activityIDFromContext(ctx),
		Output:      progress,
		DefaultStep: "Pulling updated images",
	})
	defer activity.FlushWriter(writer)
	gate := vulnerabilityInternal.NewUpdateGate(ctx, s.deps.Settings)
	// A pending update moves containers onto the tag, so even an already-current image is scanned.
	if handled, err := s.deps.Builds.RebuildFromSource(ctx, imageRef, buildInternal.SourceRebuildOptions{
		Progress:     writer,
		User:         &s.deps.SystemUser,
		ScanCurrent:  true,
		RecordSource: s.deps.ImageUpdates.RecordSourceUpdate,
	}); handled || err != nil {
		s.recordGateBlock(ctx, imageRef, "", gate, err)
		return err
	}
	pulledRef, err := s.recovery.PreparePull(ctx, imageRef)
	if err != nil {
		return err
	}

	gatedRef, err := s.scanBeforeUpdate(ctx, pulledRef, writer, gate)
	if err != nil {
		_, digest, _ := strings.Cut(gatedRef, "@")
		s.recordGateBlock(ctx, imageRef, digest, gate, err)
		return err
	}
	if pullErr := s.deps.ImagePuller.Pull(ctx, imageInternal.PullRequest{
		Ref:      gatedRef,
		Tag:      imageRef,
		Pulled:   gate.Enabled,
		Progress: writer,
		User:     s.deps.SystemUser,
	}); pullErr != nil {
		return pullErr
	}
	if approved, ok := ctx.Value(approvedImagesKey{}).(*approvedImages); ok && gate.Enabled {
		approved.mu.Lock()
		approved.refs[refs.NormalizeImageUpdateRef(imageRef)] = gatedRef
		approved.mu.Unlock()
	}
	return nil
}

func (s *UpdaterService) recordGateBlock(ctx context.Context, imageRef, digest string, gate vulnerabilityInternal.UpdateGate, err error) {
	if err == nil {
		return
	}
	reason, blocked := strings.CutPrefix(err.Error(), vulnerabilityInternal.UpdateGateBlockedPrefix)
	if !blocked {
		return
	}
	if markErr := s.deps.ImageUpdates.MarkImageRefBlocked(ctx, imageRef, imageupdateInternal.UpdateBlock{
		Reason: reason,
		Policy: gate.Policy,
		Digest: digest,
	}); markErr != nil {
		slog.WarnContext(ctx, "failed to record update blocked by vulnerability gate", "imageRef", imageRef, "error", markErr)
	}
}

func approvedImageRefs(ctx context.Context) map[string]string {
	approved, ok := ctx.Value(approvedImagesKey{}).(*approvedImages)
	if !ok {
		return nil
	}
	approved.mu.Lock()
	defer approved.mu.Unlock()
	return maps.Clone(approved.refs)
}

func (s *UpdaterService) scanBeforeUpdate(ctx context.Context, pulledRef string, progress io.Writer, gate vulnerabilityInternal.UpdateGate) (string, error) {
	if !gate.Enabled {
		return pulledRef, nil
	}
	digestRef, err := s.resolveGateDigestRef(ctx, pulledRef)
	if err != nil {
		return "", fmt.Errorf("%s%w", vulnerabilityInternal.UpdateGateScanFailedPrefix, err)
	}
	_, absentErr := s.deps.Docker.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.ImageInspectResult, error) {
		return cli.ImageInspect(ctx, digestRef)
	})
	if pullErr := s.pullForScan(ctx, digestRef, progress); pullErr != nil {
		return "", pullErr
	}
	s.appendAutoUpdateActivityMessage(ctx, activityIDFromContext(ctx), "Scanning "+pulledRef+" for vulnerabilities", "Scanning updated images", 30)
	gateErr := func() error {
		inspected, inspectErr := s.deps.Docker.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.ImageInspectResult, error) {
			return cli.ImageInspect(ctx, digestRef)
		})
		if inspectErr != nil {
			return fmt.Errorf("%sinspect %s: %w", vulnerabilityInternal.UpdateGateScanFailedPrefix, digestRef, inspectErr)
		}
		return gate.Check(ctx, s.deps.Vulnerabilities, inspected.ID, s.deps.SystemUser)
	}()
	if gateErr == nil {
		return digestRef, nil
	}
	if absentErr != nil {
		if removeErr := s.deps.ImagePuller.RemoveImage(context.WithoutCancel(ctx), digestRef, imageInternal.RemoveOptions{}, s.deps.SystemUser); removeErr != nil {
			slog.WarnContext(ctx, "failed to remove image blocked by vulnerability gate", "image", digestRef, "error", removeErr)
		}
	}
	return digestRef, gateErr
}

func (s *UpdaterService) resolveGateDigestRef(ctx context.Context, pulledRef string) (string, error) {
	if refs.IsDigestPinnedReference(pulledRef) {
		return pulledRef, nil
	}
	reference, err := refs.NormalizeReference(pulledRef)
	if err != nil {
		return "", err
	}
	digest, err := s.deps.ImagePuller.RemoteDigest(ctx, pulledRef, nil)
	switch {
	case err != nil:
		return "", fmt.Errorf("resolve digest for %s: %w", pulledRef, err)
	case digest == "":
		return "", fmt.Errorf("resolve digest for %s: registry returned no digest", pulledRef)
	}
	return reference.RegistryHost + "/" + reference.Repository + "@" + digest, nil
}

func (s *UpdaterService) pullForScan(ctx context.Context, digestRef string, progress io.Writer) error {
	pullCtx, cancel := context.WithTimeout(ctx, timeouts.GetDuration(s.deps.Settings.GetSettingsConfig().DockerImagePullTimeout.AsInt(), timeouts.DefaultDockerImagePull))
	defer cancel()
	err := s.deps.ImagePuller.PullImage(pullCtx, digestRef, progress, s.deps.SystemUser, nil)
	if err != nil && errors.Is(pullCtx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("image pull timed out for %s (increase DOCKER_IMAGE_PULL_TIMEOUT or setting): %w", digestRef, context.DeadlineExceeded)
	}
	return err
}

func (s *UpdaterService) PendingImageUpdates(ctx context.Context) ([]updater.ImageUpdateRecord, error) {
	records, err := s.loadPendingImageUpdates(ctx)
	if err != nil {
		return nil, err
	}
	if _, batch := ctx.Value(updateAdmissionKey{}).(*updateLeases); !batch || len(records) == 0 {
		return records, nil
	}
	containers, _, _, _, err := s.deps.Docker.GetAllContainers(ctx)
	if err != nil {
		return nil, fmt.Errorf("list containers: %w", err)
	}
	dockerClient, err := s.deps.Docker.GetClient(ctx)
	if err != nil {
		return nil, fmt.Errorf("connect to docker: %w", err)
	}
	keysFor := updateAdmissionKeys(containers)
	configured := map[string]string{}
	if slices.ContainsFunc(records, func(record updater.ImageUpdateRecord) bool { return record.ContainerID == "" }) {
		for _, summary := range containers {
			configured[summary.ID] = refs.NormalizeImageUpdateRef(imageref.ConfiguredImage(ctx, dockerClient, summary))
		}
	}
	inspected := make([]mobyClient.ImageInspectResult, len(records))
	inspectErrs := make([]error, len(records))
	var inspectGroup errgroup.Group
	inspectGroup.SetLimit(8)
	for i, record := range records {
		if record.ContainerID != "" || record.ImageRef() == "" {
			continue
		}
		inspectGroup.Go(func() (workerErr error) {
			defer concurrency.RecoverToError(&workerErr, "pending image inspect worker")
			inspected[i], inspectErrs[i] = dockerClient.ImageInspect(ctx, record.ImageRef())
			return nil
		})
	}
	if waitErr := inspectGroup.Wait(); waitErr != nil {
		return nil, fmt.Errorf("inspect pending images: %w", waitErr)
	}
	admitted := make([]updater.ImageUpdateRecord, 0, len(records))
	for i, record := range records {
		containerIDs, matchErr := func() ([]string, error) {
			if record.ContainerID != "" {
				return []string{record.ContainerID}, nil
			}
			if record.ImageRef() == "" {
				return nil, nil
			}
			if inspectErrs[i] != nil && !errdefs.IsNotFound(inspectErrs[i]) {
				return nil, fmt.Errorf("inspect pending image %s: %w", record.ImageRef(), inspectErrs[i])
			}
			oldIDs := kit.TrimNonEmpty([]string{inspected[i].ID, record.ID})
			normalized := refs.NormalizeImageUpdateRef(record.ImageRef())
			var matched []string
			for _, summary := range containers {
				if slices.Contains(oldIDs, summary.ImageID) || (normalized != "" && configured[summary.ID] == normalized) {
					matched = append(matched, summary.ID)
				}
			}
			return matched, nil
		}()
		if matchErr != nil {
			return nil, matchErr
		}
		_, _, acquireErr := s.admitUpdate(ctx, keysFor(containerIDs), false)
		if errors.Is(acquireErr, errUpdateBusy) {
			slog.InfoContext(ctx, "skipping pending update for a container another update holds", "imageRef", record.ImageRef(), "containerId", record.ContainerID)
			continue
		}
		if acquireErr != nil {
			return nil, acquireErr
		}
		admitted = append(admitted, record)
	}
	return admitted, nil
}

func (s *UpdaterService) withoutSkippedUpdates(ctx context.Context, records []updater.ImageUpdateRecord) ([]updater.ImageUpdateRecord, error) {
	wanted := make([]updater.ImageUpdateRecord, 0, len(records))
	for _, record := range records {
		hasUpdate, _, err := imageupdateInternal.ApplySkip(ctx, s.deps.DB.Queries, database.ImageUpdate{
			Repository:    record.Repository,
			Tag:           record.Tag,
			HasUpdate:     true,
			UpdateType:    string(record.UpdateType),
			LatestVersion: record.LatestVersion,
			LatestDigest:  record.LatestDigest,
		})
		if err != nil {
			return nil, err
		}
		if hasUpdate {
			wanted = append(wanted, record)
			continue
		}
		if skipErr := s.recovery.SkipTarget(ctx, record.ContainerID, skippedVersionReason); skipErr != nil {
			return nil, skipErr
		}
	}
	return wanted, nil
}

func (s *UpdaterService) loadPendingImageUpdates(ctx context.Context) ([]updater.ImageUpdateRecord, error) {
	scoped, isScoped := ctx.Value(scopedPendingKey{}).(map[string]string)
	outOfScope := func(record updater.ImageUpdateRecord) bool {
		_, inScope := scoped[record.ContainerID]
		return isScoped && !inScope
	}
	if records, ok := s.recovery.FrozenRecords(ctx); ok {
		return s.withoutSkippedUpdates(ctx, slices.DeleteFunc(records, outOfScope))
	}
	records, err := s.deps.DB.ListPendingImageUpdates(ctx)
	if err != nil {
		return nil, fmt.Errorf("query pending image updates: %w", err)
	}

	// Flush "Updates Available" notifications before the engine clears these records (#3132);
	// a flush that cannot decide what to send aborts so the records survive for retry.
	if notifyErr := s.deps.ImageUpdates.SendBatchUpdateNotifications(ctx); notifyErr != nil {
		return nil, notifyErr
	}
	s.appendAutoUpdateActivityMessage(ctx, activityIDFromContext(ctx), fmt.Sprintf("Found %d pending image update records", len(records)), "Planning updates", 10)

	// Image-ID records, and any unscoped record once container-scoped records exist, apply per running non-tag-policy container of that image.
	containerScoped, err := s.deps.DB.HasContainerImageUpdates(ctx)
	if err != nil {
		return nil, err
	}
	type eligibleContainer struct {
		id      string
		ref     string
		imageID string
	}
	imageLevel := func(record database.ImageUpdate) bool {
		return record.ContainerID == "" && (record.ImageID != "" || refs.IsImageIDLikeReference(record.ID))
	}
	needsExpansion := func(record database.ImageUpdate) bool {
		return record.ContainerID == "" && (containerScoped || isScoped || imageLevel(record))
	}
	eligible, err := func() ([]eligibleContainer, error) {
		if !slices.ContainsFunc(records, needsExpansion) {
			return nil, nil
		}
		listed, listErr := s.deps.Docker.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerListResult, error) {
			return dockerClient.ContainerList(ctx, mobyClient.ContainerListOptions{})
		})
		if listErr != nil {
			return nil, listErr
		}
		matched := make([]eligibleContainer, 0, len(listed.Items))
		policyCtx := buildInternal.WithSourceBuildCache(ctx)
		for _, cnt := range listed.Items {
			configured, _ := s.deps.Docker.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (string, error) {
				return imageref.ConfiguredImage(ctx, dockerClient, cnt), nil
			})
			resolved, policyErr := tagpolicy.Resolve(configured, s.deps.Builds.TagPolicy(policyCtx, configured, cnt.Labels))
			if policyErr != nil || resolved.Strategy == "tag" {
				continue
			}
			matched = append(matched, eligibleContainer{
				id:      cnt.ID,
				ref:     refs.NormalizeImageUpdateRef(configured),
				imageID: cnt.ImageID,
			})
		}
		return matched, nil
	}()
	if err != nil {
		return nil, err
	}
	converted := func(record database.ImageUpdate, containerID string) updater.ImageUpdateRecord {
		return updater.ImageUpdateRecord{
			ContainerID:    containerID,
			ID:             record.ID,
			Repository:     record.Repository,
			Tag:            record.Tag,
			HasUpdate:      record.HasUpdate,
			UpdateType:     updater.UpdateType(record.UpdateType),
			CurrentVersion: record.CurrentVersion,
			LatestVersion:  record.LatestVersion,
			CurrentDigest:  record.CurrentDigest,
			LatestDigest:   record.LatestDigest,
			CheckTime:      record.CheckTime,
			LastError:      record.LastError,
		}
	}
	projectChecks, err := func() ([]database.ImageUpdate, error) {
		if !isScoped {
			return nil, nil
		}
		found, findErr := s.deps.DB.ListPendingImageUpdatesByID(ctx, kit.TrimNonEmpty(slices.Collect(maps.Values(scoped))))
		if findErr != nil {
			return nil, fmt.Errorf("query project update checks: %w", findErr)
		}
		return found, nil
	}()
	if err != nil {
		return nil, err
	}
	out := make([]updater.ImageUpdateRecord, 0, len(records)+len(scoped))
	covered := map[string]bool{}
	scopedByRecord := map[string][]string{}
	for _, containerID := range slices.Sorted(maps.Keys(scoped)) {
		scopedByRecord[scoped[containerID]] = append(scopedByRecord[scoped[containerID]], containerID)
	}
	for _, record := range projectChecks {
		for _, containerID := range scopedByRecord[record.ID] {
			covered[containerID] = true
			out = append(out, converted(record, containerID))
		}
	}
	for _, record := range records {
		if !needsExpansion(record) {
			out = append(out, converted(record, record.ContainerID))
			continue
		}
		recordRef := refs.NormalizeImageUpdateRef(converted(record, "").ImageRef())
		for _, cnt := range eligible {
			if cnt.ref == recordRef && (!imageLevel(record) || cnt.imageID == cmp.Or(record.ImageID, record.ID)) {
				out = append(out, converted(record, cnt.id))
			}
		}
	}
	return slices.DeleteFunc(out, func(record updater.ImageUpdateRecord) bool {
		return outOfScope(record) || (covered[record.ContainerID] && record.ID != scoped[record.ContainerID])
	}), nil
}

func (s *UpdaterService) ClearImageUpdateRecord(ctx context.Context, record updater.ImageUpdateRecord) error {
	// Leave records from a newer check targeting a different digest or version untouched.
	if record.ID == "" && record.ContainerID == "" {
		return s.deps.DB.ClearImageUpdatesByRef(ctx, database.ClearImageUpdatesByRefParams{
			UpdatedAt:     new(time.Now().UTC()),
			Repository:    record.Repository,
			Tag:           record.Tag,
			LatestDigest:  kit.FromPtr(record.LatestDigest),
			LatestVersion: kit.FromPtr(record.LatestVersion),
		})
	}
	if record.ContainerID == "" || strings.HasPrefix(record.ID, "container::") {
		return s.deps.DB.ClearImageUpdate(ctx, database.ClearImageUpdateParams{
			UpdatedAt:     new(time.Now().UTC()),
			ID:            record.ID,
			ContainerID:   record.ContainerID,
			LatestDigest:  kit.FromPtr(record.LatestDigest),
			LatestVersion: kit.FromPtr(record.LatestVersion),
		})
	}

	// A record stays pending while another container it covers still runs an older image.
	rest, isProject := strings.CutPrefix(record.ID, "project::")
	projectID, service, _ := strings.Cut(rest, "::")
	composeName, err := func() (string, error) {
		if !isProject {
			return "", nil
		}
		project, lookupErr := s.deps.Projects.GetProjectFromDatabaseByID(ctx, projectID)
		if lookupErr != nil {
			return "", fmt.Errorf("resolve project %s: %w", projectID, lookupErr)
		}
		return strings.ToLower(cmp.Or(strings.TrimSpace(kit.FromPtr(kit.FromPtr(project).ComposeProjectName)), strings.TrimSpace(kit.FromPtr(project).Name))), nil
	}()
	if err != nil {
		return err
	}
	target, err := s.deps.Docker.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ImageInspectResult, error) {
		return dockerClient.ImageInspect(ctx, record.NewImageRef())
	})
	if err != nil {
		return err
	}
	listed, err := s.deps.Docker.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerListResult, error) {
		return dockerClient.ContainerList(ctx, mobyClient.ContainerListOptions{})
	})
	if err != nil {
		return err
	}
	policyCtx := buildInternal.WithSourceBuildCache(ctx)
	for _, cnt := range listed.Items {
		if cnt.Labels[api.HookLabel] != "" || cnt.Labels[projects.JobRunLabel] != "" {
			continue
		}
		if isProject && (docker.ComposeServiceLabel(cnt.Labels) != service || strings.ToLower(strings.TrimSpace(docker.ComposeProjectLabel(cnt.Labels))) != composeName) {
			continue
		}
		// Untagged images list by ID, so an orphaned container matches by its configured image.
		configured, _ := s.deps.Docker.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (string, error) {
			return imageref.ConfiguredImage(ctx, dockerClient, cnt), nil
		})
		resolved, policyErr := tagpolicy.Resolve(configured, s.deps.Builds.TagPolicy(policyCtx, configured, cnt.Labels))
		if !isProject && (policyErr != nil || resolved.Strategy == "tag") {
			continue
		}
		if refs.NormalizeImageUpdateRef(configured) == refs.NormalizeImageUpdateRef(record.ImageRef()) && cnt.ImageID != target.ID {
			return nil
		}
	}
	return s.deps.DB.ClearImageUpdate(ctx, database.ClearImageUpdateParams{
		UpdatedAt:     new(time.Now().UTC()),
		ID:            record.ID,
		LatestDigest:  kit.FromPtr(record.LatestDigest),
		LatestVersion: kit.FromPtr(record.LatestVersion),
	})
}

// ExcludedContainers lists the containers the updater engine must skip. In include mode these are the
// IDs and names of all containers that are neither listed nor labelled updater=true. The names keep a
// container excluded when it is recreated with a new ID while the engine runs.
func (s *UpdaterService) ExcludedContainers(ctx context.Context) ([]string, error) {
	policy := s.deps.Settings.AutoUpdatePolicy(ctx)
	selected, scoped := ctx.Value(patchTargetsKey{}).(map[string]string)
	if !policy.Include && !scoped {
		return slices.Sorted(maps.Keys(policy.Listed)), nil
	}
	listResult, err := s.deps.Docker.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerListResult, error) {
		return dockerClient.ContainerList(ctx, mobyClient.ContainerListOptions{All: true})
	})
	if err != nil {
		return nil, fmt.Errorf("list containers for auto-update include mode: %w", err)
	}
	var excluded []string
	for _, summary := range listResult.Items {
		if (scoped && selected[summary.ID] == "") || !policy.Allows(summary.Labels, summary.Names) {
			excluded = append(excluded, summary.ID)
			for _, name := range summary.Names {
				excluded = append(excluded, strings.TrimPrefix(name, "/"))
			}
		}
	}
	return excluded, nil
}

// skipReason rewords the engine's exclusion reason in include mode, where ExcludedContainers
// holds the containers that are not included.
func (s *UpdaterService) skipReason(ctx context.Context, reason string) string {
	if reason == engineExcludedReason && s.deps.Settings.AutoUpdatePolicy(ctx).Include {
		return "not included in automatic updates"
	}
	return reason
}

func (s *UpdaterService) ProjectByComposeName(ctx context.Context, composeName string) (updater.ComposeProject, error) {
	project, err := s.deps.Projects.GetProjectByComposeName(ctx, composeName)
	if err != nil {
		return updater.ComposeProject{}, err
	}
	if project == nil {
		return updater.ComposeProject{}, fmt.Errorf("compose project not found: %s", composeName)
	}
	return updater.ComposeProject{ID: project.ID, Name: project.Name}, nil
}

func (s *UpdaterService) UpdateServices(ctx context.Context, projectID string, services []string) error {
	patchTargets, _ := ctx.Value(patchTargetsKey{}).(map[string]string)
	kept, err := s.keptImageRefs(ctx)
	if err != nil {
		return err
	}
	return s.deps.Projects.UpdateProjectServices(ctx, projectID, projectInternal.ServiceUpdateOptions{
		PatchTargets: patchTargets,
		PinnedImages: approvedImageRefs(ctx),
		KeptImages:   kept,
		User:         s.deps.SystemUser,
		DeferPrune:   true,
		Services:     services,
	})
}

func (s *UpdaterService) TriggerSelfUpdate(ctx context.Context, target updater.SelfUpdateTarget) error {
	if refs.IsImageIDLikeReference(approvedImageRefs(ctx)[refs.NormalizeImageUpdateRef(target.NewImageRef)]) {
		return errors.New("cannot redeploy Arcane from a local patch; use the system upgrade flow")
	}
	// The frozen digest is only what gets pulled; the recreated container keeps
	// the selected tag so later runs do not treat it as an immutable reference.
	pullImageRef, pullErr := func() (string, error) {
		if target.NewImageRef == "" {
			return target.PullImageRef, nil
		}
		return s.recovery.PreparePull(ctx, target.NewImageRef)
	}()
	if pullErr != nil {
		return pullErr
	}
	containers, _, _, _, listErr := s.deps.Docker.GetAllContainers(ctx)
	if listErr != nil {
		return fmt.Errorf("list containers: %w", listErr)
	}
	stopsProcess := target.InstanceType != "agent"
	keys := updateAdmissionKeys(containers)(func() []string {
		if !stopsProcess {
			return []string{target.ContainerID}
		}
		allIDs := make([]string, 0, len(containers))
		for _, summary := range containers {
			allIDs = append(allIDs, summary.ID)
		}
		return allIDs
	}())
	ctx, release, acquireErr := s.admitUpdate(ctx, keys, false)
	if errors.Is(acquireErr, errUpdateBusy) {
		return common.Classify(common.ErrConflict, errors.New("another container update is in progress; the self-update stays pending for the next run"))
	}
	if acquireErr != nil {
		return acquireErr
	}
	defer release()

	// A server self-update stops this process before the run completes, so the
	// activity is flagged first and startup reconciliation finalizes it.
	if activityID := activityIDFromContext(ctx); stopsProcess && activityID != "" {
		s.appendAutoUpdateActivityMessage(
			ctx,
			activityID,
			"Self-update initiated — Arcane will restart"+kit.Ternary(target.NewImageRef != "", " with "+target.NewImageRef, ""),
			"Self-update",
			90,
		)
		if err := s.deps.Activity.PatchActivityMetadata(ctx, activityID, database.JSON{"selfUpdateTriggered": true}); err != nil {
			slog.DebugContext(ctx, "failed to mark self-update on activity", "activityId", activityID, "error", err)
		}
	}

	upgraderID, err := s.deps.SelfUpgrade.TriggerUpgradeViaCLI(ctx, s.deps.SystemUser, updater.SelfUpdateTarget{ //exhaustruct:enforce
		ContainerID:   target.ContainerID,
		ContainerName: target.ContainerName,
		InstanceType:  target.InstanceType,
		Labels:        target.Labels,
		NewImageRef:   target.NewImageRef,
		PullImageRef:  pullImageRef,
	})
	if err != nil {
		return fmt.Errorf("CLI upgrade failed: %w", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		waitCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeouts.DefaultDeployWait)
		defer cancel()
		if stopsProcess || upgraderID == "" {
			<-waitCtx.Done()
			return
		}
		dockerClient, clientErr := s.deps.Docker.GetClient(waitCtx)
		if clientErr != nil {
			slog.WarnContext(waitCtx, "cannot watch agent upgrader; holding its update keys until the deploy wait ends", "upgraderId", upgraderID, "error", clientErr)
			<-waitCtx.Done()
			return
		}
		wait := dockerClient.ContainerWait(waitCtx, upgraderID, mobyClient.ContainerWaitOptions{Condition: mobyContainer.WaitConditionNotRunning})
		select {
		case <-wait.Result:
		case waitErr := <-wait.Error:
			if !errdefs.IsNotFound(waitErr) {
				slog.WarnContext(waitCtx, "agent upgrader wait failed; holding its update keys until the deploy wait ends", "upgraderId", upgraderID, "error", waitErr)
				<-waitCtx.Done()
			}
		}
	}()
	if leases, ok := ctx.Value(updateAdmissionKey{}).(*updateLeases); ok {
		leases.mu.Lock()
		for _, key := range kit.Ternary(stopsProcess, leases.keys, keys) {
			leases.retain[key] = done
		}
		leases.mu.Unlock()
	}
	if progress, ok := ctx.Value(updateProgressKey{}).(*updateProgress); ok {
		progress.mu.Lock()
		progress.selfTriggered = true
		progress.selfID = target.ContainerID
		progress.mu.Unlock()
	}
	return nil
}

func (s *UpdaterService) Notify(ctx context.Context, localNotification updater.Notification) error {
	if buffer, ok := ctx.Value(containerUpdateBatchContextKey{}).(*containerUpdateBatch); ok {
		buffer.Lock()
		buffer.entries = append(buffer.entries, notifications.ContainerUpdateBatchEntry{
			ContainerName: localNotification.ContainerName,
			ImageRef:      localNotification.ImageRef,
			OldDigest:     localNotification.OldImage,
			NewDigest:     localNotification.NewImage,
		})
		buffer.Unlock()
		return nil
	}
	notifyCtx, cancelNotify := context.WithTimeout(context.WithoutCancel(ctx), timeouts.DefaultHTTPClient)
	defer cancelNotify()
	return s.deps.Notifications.SendContainerUpdateNotification(notifyCtx, notificationInternal.ContainerUpdateEvent{
		ContainerName: localNotification.ContainerName,
		ImageRef:      localNotification.ImageRef,
		OldDigest:     localNotification.OldImage,
		NewDigest:     localNotification.NewImage,
	})
}

func (s *UpdaterService) RecordEvent(ctx context.Context, evt updater.Event) error {
	if eventType, ok := containerEventTypes[evt.Phase]; ok {
		return s.deps.Events.LogResourceEvent(ctx, eventInternal.ResourceEvent{
			Type:          eventType,
			ResourceType:  "container",
			ResourceID:    evt.ResourceID,
			ResourceName:  evt.ResourceName,
			UserID:        s.deps.SystemUser.ID,
			Username:      s.deps.SystemUser.Username,
			EnvironmentID: "0",
			Metadata:      evt.Metadata,
		})
	}

	severity := kit.Ternary(strings.EqualFold(evt.Severity, "error"), eventInternal.EventSeverityError, eventInternal.EventSeverityInfo)
	s.recordAutoUpdateEvent(ctx, severity, database.JSON{
		"phase":        evt.Phase,
		"resourceId":   evt.ResourceID,
		"resourceName": evt.ResourceName,
		"resourceType": evt.ResourceType,
		"time":         time.Now().UTC().Format(time.RFC3339),
	})
	return nil
}

func contextWithActivityID(ctx context.Context, activityID string) context.Context {
	if activityID == "" {
		return ctx
	}
	return context.WithValue(ctx, activityIDContextKey{}, activityID)
}

func activityIDFromContext(ctx context.Context) string {
	return kit.As(ctx.Value(activityIDContextKey{}), "")
}

func (s *UpdaterService) singleContainerActivityRequest(ctx context.Context, containerID string) activity.StartRequest {
	name := func() string {
		lookupCtx, cancelLookup := context.WithTimeout(ctx, 2*time.Second)
		defer cancelLookup()
		inspected, inspectErr := s.deps.Docker.Call(lookupCtx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerInspectResult, error) {
			return compat.ContainerInspectWithCompatibility(ctx, dockerClient, containerID, mobyClient.ContainerInspectOptions{})
		})
		if inspectErr != nil {
			return containerID
		}
		return cmp.Or(strings.TrimPrefix(inspected.Container.Name, "/"), containerID)
	}()
	return activity.StartRequest{
		EnvironmentID: "0",
		Type:          types.ActivityTypeAutoUpdate,
		Queue:         true,
		DeferSlot:     true,
		ResourceType:  new("container"),
		ResourceID:    &containerID,
		ResourceName:  &name,
		StartedBy: func() *types.Actor {
			user, _ := handlerutil.CurrentUserFromContext(ctx)
			return user
		}(),
		Step:          "Updating container",
		LatestMessage: "Container update started",
		Metadata:      database.JSON{"containerID": containerID},
	}
}

func (s *UpdaterService) finishSingleContainerUpdate(ctx context.Context, activityID string, result *types.UpdaterResult, runErr error) {
	if activityID == "" {
		return
	}
	outcome := s.recordSingleContainerUpdate(ctx, activityID, result, runErr)
	s.completeAutoUpdateActivity(ctx, activityID, outcome.Message, kit.Ternary(outcome.Status != types.RunStatusSucceeded, outcome.Message, ""))
}

func (s *UpdaterService) recordSingleContainerUpdate(ctx context.Context, activityID string, result *types.UpdaterResult, runErr error) types.SchedulerOutcome {
	item := func() types.UpdaterResourceResult {
		if items := kit.FromPtr(result).Items; len(items) > 0 {
			return items[0]
		}
		return types.UpdaterResourceResult{}
	}()
	metadata := func() database.JSON {
		if result == nil {
			return database.JSON{}
		}
		return database.JSON{
			"updated":   result.Updated,
			"restarted": result.Restarted,
			"skipped":   result.Skipped,
			"failed":    result.Failed,
		}
	}()
	if len(kit.FromPtr(result).Items) > 0 {
		metadata["updateOutcome"] = item.Status
	}
	if item.ResourceName != "" {
		metadata["containerName"] = item.ResourceName
	}
	if item.Error != "" {
		metadata["updateReason"] = item.Error
	}
	if activityID != "" {
		writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		if item.ResourceName != "" {
			if _, err := s.deps.Activity.UpdateActivity(writeCtx, activityID, activity.UpdateRequest{ResourceName: &item.ResourceName}); err != nil {
				slog.WarnContext(writeCtx, "failed to update container activity name", "activityId", activityID, "error", err)
			}
		}
		if err := s.deps.Activity.PatchActivityMetadata(writeCtx, activityID, metadata); err != nil {
			slog.WarnContext(writeCtx, "failed to persist container update result", "activityId", activityID, "error", err)
		}
	}
	if runErr == nil && result != nil && result.Failed == 0 {
		return types.SchedulerOutcome{
			Status: types.RunStatusSucceeded,
			Message: func() string {
				switch {
				case result.Updated > 0 || result.Restarted > 0:
					return "Container updated"
				case item.Status == string(updater.StatusSkipped) && item.Error != "":
					return "Container update skipped: " + item.Error
				case result.Skipped > 0:
					return "Container update skipped"
				}
				return "Container already current"
			}(),
		}
	}
	return types.SchedulerOutcome{
		Status: kit.Ternary(runErr == nil && item.Status == types.UpdaterStatusBlocked, types.RunStatusPartial, types.RunStatusFailed),
		Message: func() string {
			switch {
			case runErr != nil:
				return runErr.Error()
			case result == nil:
				return "container update produced no result"
			case item.Status == types.UpdaterStatusBlocked:
				return "Container update blocked: " + item.Error
			case item.Error != "":
				return item.Error
			}
			return fmt.Sprintf("%d update action(s) failed", result.Failed)
		}(),
	}
}

func (s *UpdaterService) appendAutoUpdateActivityMessage(ctx context.Context, activityID, message, step string, progress int) {
	if activityID == "" {
		return
	}
	if _, err := s.deps.Activity.AppendMessage(ctx, activityID, activity.AppendMessageRequest{
		Level:    types.ActivityMessageLevelInfo,
		Message:  message,
		Progress: &progress,
		Step:     step,
	}); err != nil {
		slog.DebugContext(ctx, "failed to append auto-update activity message", "activityId", activityID, "error", err)
	}
}

func (s *UpdaterService) completeAutoUpdateActivity(ctx context.Context, activityID, message, failure string) {
	if activityID == "" {
		return
	}
	status, completion, errMessage := func() (types.ActivityStatus, string, *string) {
		switch {
		case failure == "":
			return types.ActivityStatusSuccess, message, nil
		case errors.Is(context.Cause(ctx), activity.ErrCanceled):
			return types.ActivityStatusCancelled, "Auto-update cancelled", nil
		}
		return types.ActivityStatusFailed, failure, &failure
	}()
	// A lost terminal write strands the activity as running, so it is written past cancellation and logged loudly.
	if _, err := s.deps.Activity.CompleteActivity(context.WithoutCancel(ctx), activityID, status, completion, errMessage); err != nil {
		slog.ErrorContext(ctx, "failed to complete auto-update activity", "activityId", activityID, "error", err)
	}
}

func resultFromModule(result *updater.Result) *types.UpdaterResult {
	if result == nil {
		return &types.UpdaterResult{Items: []types.UpdaterResourceResult{}}
	}
	mainImage := func(ref string) map[string]string {
		if ref == "" {
			return nil
		}
		return map[string]string{"main": ref}
	}
	items := make([]types.UpdaterResourceResult, 0, len(result.Items))
	for _, item := range result.Items {
		_, blockedReason, blocked := strings.Cut(kit.Ternary(item.Status == updater.StatusFailed, item.Error, ""), vulnerabilityInternal.UpdateGateBlockedPrefix)
		items = append(items, types.UpdaterResourceResult{
			ResourceID:      item.ResourceID,
			ResourceName:    item.ResourceName,
			ResourceType:    string(item.ResourceType),
			Status:          kit.Ternary(blocked, types.UpdaterStatusBlocked, string(item.Status)),
			UpdateAvailable: item.UpdateAvailable,
			UpdateApplied:   item.UpdateApplied,
			OldImages:       mainImage(item.OldImage),
			NewImages:       mainImage(item.NewImage),
			Error:           kit.Ternary(blocked, blockedReason, item.Error),
			Details:         item.Details,
		})
	}
	return &types.UpdaterResult{
		Success:   result.Success,
		Checked:   result.Checked,
		Updated:   result.Updated,
		Restarted: result.Restarted,
		Skipped:   result.Skipped,
		Failed:    result.Failed,
		StartTime: kit.Ternary(result.StartTime.IsZero(), "", result.StartTime.UTC().Format(time.RFC3339)),
		EndTime:   kit.Ternary(result.EndTime.IsZero(), "", result.EndTime.UTC().Format(time.RFC3339)),
		Duration:  result.Duration().String(),
		Items:     items,
	}
}

func (s *UpdaterService) logResultItems(ctx context.Context, result *types.UpdaterResult) {
	for _, item := range result.Items {
		s.recordAutoUpdateEvent(ctx, cmp.Or(map[string]eventInternal.EventSeverity{
			string(updater.StatusFailed):  eventInternal.EventSeverityError,
			types.UpdaterStatusBlocked:    eventInternal.EventSeverityWarning,
			string(updater.StatusUpdated): eventInternal.EventSeveritySuccess,
		}[item.Status], eventInternal.EventSeverityInfo), database.JSON{
			"phase":        item.ResourceType,
			"resourceId":   item.ResourceID,
			"resourceName": item.ResourceName,
			"status":       item.Status,
			"error":        s.skipReason(ctx, item.Error),
			"oldImages":    item.OldImages,
			"newImages":    item.NewImages,
		})
	}
}

func (s *UpdaterService) CollectUsedImages(ctx context.Context) (map[string]struct{}, error) {
	out := map[string]struct{}{}
	var errs []error
	successfulSources := 0

	if err := s.collectUsedImagesFromContainers(ctx, out); err != nil {
		errs = append(errs, err)
		slog.DebugContext(ctx, "collectUsedImages: failed collecting from containers", "error", err)
	} else {
		successfulSources++
	}

	if err := s.collectUsedImagesFromProjects(ctx, out); err != nil {
		errs = append(errs, err)
		slog.DebugContext(ctx, "collectUsedImages: failed collecting from projects", "error", err)
	} else {
		successfulSources++
	}

	if successfulSources == 0 {
		return nil, errors.Join(errs...)
	}

	slog.DebugContext(ctx, "collectUsedImages: collected used images", "count", len(out))
	return out, nil
}

func (s *UpdaterService) collectUsedImagesFromContainers(ctx context.Context, out map[string]struct{}) error {
	policy := s.deps.Settings.AutoUpdatePolicy(ctx)
	ignoreOptOuts, _ := ctx.Value(ignoreSettingsExclusionsKey{}).(bool)
	listResult, err := s.deps.Docker.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerListResult, error) {
		return dockerClient.ContainerList(ctx, mobyClient.ContainerListOptions{})
	})
	if err != nil {
		return err
	}

	// Containers sharing an image add the same tags, so each image is inspected once.
	inspectedImages := map[string]struct{}{}
	for _, summary := range listResult.Items {
		if !ignoreOptOuts && labels.IsUpdateDisabled(summary.Labels) {
			slog.DebugContext(ctx, "collectUsedImagesFromContainers: container opted out by labels", "containerId", summary.ID)
			continue
		}

		if !ignoreOptOuts && !policy.Allows(summary.Labels, summary.Names) {
			slog.DebugContext(ctx, "collectUsedImagesFromContainers: skipping container that is excluded or not included", "containerId", summary.ID, "names", summary.Names)
			continue
		}

		imageRef := strings.TrimSpace(summary.Image)
		if imageRef != "" && !refs.IsImageIDLikeReference(imageRef) {
			addNormalizedImageUpdateRef(ctx, out, imageRef, "collectUsedImagesFromContainers", "containerId", summary.ID)
			continue
		}

		// The summary only names an image ID, so the image's tags and the configured reference stand in.
		inspectResult, inspectErr := s.deps.Docker.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerInspectResult, error) {
			return compat.ContainerInspectWithCompatibility(ctx, dockerClient, summary.ID, mobyClient.ContainerInspectOptions{})
		})
		if inspectErr != nil {
			slog.DebugContext(ctx, "collectUsedImagesFromContainers: container inspect failed", "containerId", summary.ID, "error", inspectErr)
			continue
		}
		if inspectLabels := kit.FromPtr(inspectResult.Container.Config).Labels; !ignoreOptOuts && (labels.IsUpdateDisabled(inspectLabels) || !policy.Allows(inspectLabels, summary.Names)) {
			slog.DebugContext(ctx, "collectUsedImagesFromContainers: container inspect labels opted out", "containerId", summary.ID)
			continue
		}
		if _, inspected := inspectedImages[inspectResult.Container.Image]; !inspected {
			inspectedImages[inspectResult.Container.Image] = struct{}{}
			if imageInspect, imageErr := s.deps.Docker.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ImageInspectResult, error) {
				return dockerClient.ImageInspect(ctx, inspectResult.Container.Image)
			}); imageErr == nil {
				for _, tag := range imageInspect.RepoTags {
					if strings.TrimSpace(tag) != "" && tag != "<none>:<none>" {
						addNormalizedImageUpdateRef(ctx, out, tag, "normalizedTagsForContainer repo tag", "imageId", inspectResult.Container.Image)
					}
				}
			}
		}
		if configImage := kit.FromPtr(inspectResult.Container.Config).Image; configImage != "" {
			addNormalizedImageUpdateRef(ctx, out, configImage, "normalizedTagsForContainer config image", "imageId", inspectResult.Container.Image)
		}
	}
	return nil
}

func (s *UpdaterService) collectUsedImagesFromProjects(ctx context.Context, out map[string]struct{}) error {
	allProjects, err := s.deps.Projects.ListAllProjects(ctx)
	if err != nil {
		return err
	}

	activeProjectNames := map[string]struct{}{}
	for _, project := range allProjects {
		name := strings.TrimSpace(project.Name)
		if project.IsArchived ||
			(project.Status != projectInternal.ProjectStatusRunning && project.Status != projectInternal.ProjectStatusPartiallyRunning) ||
			name == "" {
			continue
		}
		activeProjectNames[name] = struct{}{}
		if normalized := projects.NormalizeProjectName(name); normalized != "" {
			activeProjectNames[normalized] = struct{}{}
		}
	}
	if len(activeProjectNames) == 0 {
		return nil
	}

	composeContainers, err := s.deps.Docker.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) ([]mobyContainer.Summary, error) {
		dockerHost, hostErr := s.deps.Docker.DockerHost()
		if hostErr != nil {
			return nil, hostErr
		}
		return projects.ListGlobalComposeContainers(ctx, dockerClient, dockerHost)
	})
	if err != nil {
		return err
	}

	ignoreOptOuts, _ := ctx.Value(ignoreSettingsExclusionsKey{}).(bool)
	policy := s.deps.Settings.AutoUpdatePolicy(ctx)
	for _, summary := range composeContainers {
		// The list has never excluded Compose services here, but include mode limits them.
		skipped := labels.IsUpdateDisabled(summary.Labels) || (policy.Include && !policy.Allows(summary.Labels, summary.Names))
		if _, isActive := activeProjectNames[docker.ComposeProjectLabel(summary.Labels)]; !isActive || (!ignoreOptOuts && skipped) {
			continue
		}
		imageRef := strings.TrimSpace(summary.Image)
		if imageRef == "" || refs.IsImageIDLikeReference(imageRef) {
			continue
		}
		addNormalizedImageUpdateRef(ctx, out, imageRef, "collectUsedImagesFromComposeContainers", "containerId", summary.ID)
	}
	return nil
}

func addNormalizedImageUpdateRef(ctx context.Context, out map[string]struct{}, imageRef, source string, attrs ...any) {
	if normalizedRef := refs.NormalizeImageUpdateRef(imageRef); normalizedRef != "" {
		out[normalizedRef] = struct{}{}
		return
	}
	slog.DebugContext(ctx, "skipping invalid image reference", append(attrs, "source", source, "imageRef", imageRef)...)
}

func (s *UpdaterService) PruneHistory(ctx context.Context, retentionDays int) (int64, error) {
	if retentionDays <= 0 {
		return 0, nil
	}
	deleted, err := s.deps.DB.DeleteAutoUpdateRecordsBefore(ctx, time.Now().UTC().Add(-time.Duration(retentionDays)*24*time.Hour))
	if err != nil {
		return 0, fmt.Errorf("failed to prune auto-update history: %w", err)
	}
	return deleted, nil
}

func (s *UpdaterService) RecordUpdateRun(ctx context.Context, result updater.ResourceResult) error {
	now := time.Now().UTC()
	errorText := s.skipReason(ctx, result.Error)
	_, blockedReason, blocked := strings.Cut(kit.Ternary(result.Status == updater.StatusFailed, result.Error, ""), vulnerabilityInternal.UpdateGateBlockedPrefix)
	recordErr := s.deps.DB.CreateAutoUpdateRecord(ctx, database.CreateAutoUpdateRecordParams{ //exhaustruct:enforce
		ID:               uuid.New().String(),
		CreatedAt:        now,
		UpdatedAt:        &now,
		ResourceID:       result.ResourceID,
		ResourceType:     string(result.ResourceType),
		ResourceName:     result.ResourceName,
		Status:           kit.Ternary(blocked, types.UpdaterStatusBlocked, string(result.Status)),
		StartTime:        now,
		EndTime:          &now,
		UpdateAvailable:  result.UpdateAvailable || result.Status == updater.StatusUpdated || result.Status == updater.StatusUpdateAvailable,
		UpdateApplied:    result.UpdateApplied,
		OldImageVersions: kit.Ternary(result.OldImage != "", database.JSON{"main": result.OldImage}, nil),
		NewImageVersions: kit.Ternary(result.NewImage != "", database.JSON{"main": result.NewImage}, nil),
		Error:            kit.NonZeroPtr(errorText),
		Details:          kit.Ternary(len(result.Details) > 0, maps.Clone(result.Details), nil),
	})
	name := cmp.Or(strings.TrimSpace(result.ResourceName), result.ResourceID)
	if result.ResourceType == updater.ResourceTypeContainer {
		switch result.Status {
		case updater.StatusUpdated, updater.StatusRestarted:
			slog.InfoContext(ctx, "container update applied", "container", name, "image", result.NewImage, "status", result.Status)
		case updater.StatusFailed:
			slog.WarnContext(ctx, "container update failed", "container", name, "image", result.NewImage, "status", result.Status, "error", errorText)
		}
	}
	status := cmp.Or(map[updater.ResourceStatus]types.RunStatus{
		updater.StatusUpdated:   types.RunStatusSucceeded,
		updater.StatusRestarted: types.RunStatusSucceeded,
		updater.StatusUpToDate:  types.RunStatusSucceeded,
		updater.StatusSkipped:   types.RunStatusSkipped,
		updater.StatusFailed:    types.RunStatusFailed,
	}[result.Status], types.RunStatusNeedsAttention)
	activityID := activityIDFromContext(ctx)
	if activityID != "" {
		if _, appendErr := s.deps.Activity.AppendMessage(ctx, activityID, activity.AppendMessageRequest{
			Level: func() types.ActivityMessageLevel {
				switch {
				case blocked:
					return types.ActivityMessageLevelWarning
				case result.Status == updater.StatusFailed:
					return types.ActivityMessageLevelError
				}
				return types.ActivityMessageLevelInfo
			}(),
			Message: func() string {
				reason := strings.TrimSpace(errorText)
				if blocked {
					return name + ": " + types.UpdaterStatusBlocked + " (" + blockedReason + ")"
				}
				if result.Status == updater.StatusFailed && reason != "" {
					return name + ": " + reason
				}
				return name + ": " + string(result.Status) +
					kit.Ternary(
						(result.Status == updater.StatusUpdated || result.Status == updater.StatusRestarted) &&
							result.OldImage != "" && result.NewImage != "" && result.OldImage != result.NewImage,
						" ("+result.OldImage+" -> "+result.NewImage+")",
						"",
					) +
					kit.Ternary(reason != "", " ("+reason+")", "")
			}(),
			Step: "Applying updates",
		}); appendErr != nil {
			slog.DebugContext(ctx, "failed to append update result activity message", "activityId", activityID, "resource", name, "error", appendErr)
		}
	}
	selfPending := func() bool {
		progress, ok := ctx.Value(updateProgressKey{}).(*updateProgress)
		if !ok {
			return false
		}
		progress.mu.Lock()
		defer progress.mu.Unlock()
		return status == types.RunStatusSucceeded && progress.selfTriggered && progress.selfID == result.ResourceID
	}()
	evidenceErr := func() error {
		if status != types.RunStatusSucceeded || selfPending {
			return nil
		}
		return s.recovery.VerifyResult(ctx, result.ResourceID)
	}()
	err := errors.Join(recordErr, jobcontext.Progress(ctx, types.TargetOutcome{
		ID:           result.ResourceID,
		ResourceType: string(result.ResourceType),
		Status: func() types.RunStatus {
			switch {
			case evidenceErr != nil:
				return types.RunStatusNeedsAttention
			case selfPending:
				return types.RunStatusRunning
			}
			return status
		}(),
		Message: func() string {
			switch {
			case evidenceErr != nil:
				return evidenceErr.Error()
			case selfPending:
				return "Arcane is restarting with the updated image"
			}
			return result.Error
		}(),
		ActivityID: activityID,
	}), evidenceErr)
	if progress, ok := ctx.Value(updateProgressKey{}).(*updateProgress); ok && err != nil {
		progress.mu.Lock()
		progress.err = errors.Join(progress.err, err)
		progress.mu.Unlock()
	}
	return err
}

func (p *updateProgress) completeBatch(ctx context.Context, options types.UpdaterOptions, out *types.UpdaterResult, batchCompleted bool, err error) error {
	activityID := activityIDFromContext(ctx)
	p.mu.Lock()
	err = errors.Join(err, p.err)
	recordingFailed := p.err != nil || (!batchCompleted && err == nil)
	previous, durableRun := jobcontext.Run(ctx)
	selfTriggered := p.selfTriggered && durableRun
	selfID := p.selfID
	p.mu.Unlock()
	if !batchCompleted && err == nil {
		err = errors.New("update batch ended without a confirmed result")
	}
	status := func() types.RunStatus {
		switch {
		case recordingFailed:
			return types.RunStatusNeedsAttention
		case err != nil || out.Failed > 0:
			return types.RunStatusPartial
		}
		return types.RunStatusSucceeded
	}()
	if selfTriggered {
		err = errors.Join(err, jobcontext.Progress(ctx, types.TargetOutcome{
			ID:           selfID,
			ResourceType: "container",
			Status:       types.RunStatusSucceeded,
			ActivityID:   activityID,
			Message:      "Arcane restart triggered with the updated image",
		}))
	}
	checkpointErr := jobcontext.Progress(ctx, types.TargetOutcome{
		ID: "auto-update",
		ResourceType: func() string {
			switch {
			case !batchCompleted:
				return "update-interrupted"
			// A scoped rerun of a durable run is a retry unless that run already recorded a finished batch.
			case durableRun && len(options.ResourceIds) > 0 && !slices.ContainsFunc(previous.Outcome.Targets, func(target types.TargetOutcome) bool {
				return target.ID == "auto-update" && target.ResourceType == "update-batch" && (target.Status == types.RunStatusSucceeded || target.Status == types.RunStatusPartial)
			}):
				return "update-retry"
			}
			return "update-batch"
		}(),
		Status: status,
		Message: func() string {
			if err == nil {
				return ""
			}
			return err.Error()
		}(),
		ActivityID: activityID,
	})
	err = errors.Join(err, checkpointErr)
	if err != nil {
		// keep: the caller's result reports the failed batch
		out.Success = false
	}
	if recordingFailed || checkpointErr != nil {
		return &types.SchedulerOutcomeError{
			Outcome: types.SchedulerOutcome{
				Status:     types.RunStatusNeedsAttention,
				Message:    err.Error(),
				ActivityID: activityID,
			},
			Cause: err,
		}
	}
	return err
}

func (s *UpdaterService) ListTags(ctx context.Context, imageRef string) ([]string, error) {
	inspected, err := s.deps.Docker.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ImageInspectResult, error) {
		return dockerClient.ImageInspect(ctx, imageRef)
	})
	if err != nil && !errdefs.IsNotFound(err) {
		return nil, fmt.Errorf("inspect image %s for its source build: %w", imageRef, err)
	}
	if err == nil {
		_, sourceBuilt, sourceErr := s.deps.Builds.SourceBuild(ctx, imageRef, kit.FromPtr(inspected.Config).Labels)
		if sourceErr != nil {
			return nil, sourceErr
		}
		// A Git-built tag has no registry versions: offering only itself sends it to the source rebuild.
		if parsed, parseErr := refs.NormalizeReference(imageRef); sourceBuilt && parseErr == nil {
			return []string{parsed.Tag}, nil
		}
	}
	return s.deps.RegistryDigestResolver.ListImageTags(ctx, imageRef, nil)
}

func (s *UpdaterService) AcceptTag(ctx context.Context, candidate updater.TagCandidate) (bool, error) {
	dockerClient, err := s.DockerClient(ctx)
	if err != nil {
		return false, err
	}
	platform, err := registryInternal.ImagePlatform(ctx, dockerClient, candidate, nil)
	if err != nil {
		return false, err
	}
	return s.deps.RegistryDigestResolver.HasImagePlatform(ctx, candidate.TargetRef, platform, nil)
}

func (s *UpdaterService) UpdateServiceImages(ctx context.Context, projectID string, changes map[string]updater.ServiceImageChange) error {
	s.appendAutoUpdateActivityMessage(ctx, activityIDFromContext(ctx), "Updating Compose image references", "Persisting image updates", 50)
	patchTargets, _ := ctx.Value(patchTargetsKey{}).(map[string]string)
	kept, err := s.keptImageRefs(ctx)
	if err != nil {
		return err
	}
	return s.deps.Projects.UpdateProjectServiceImages(ctx, projectID, changes, projectInternal.ServiceUpdateOptions{
		PatchTargets: patchTargets,
		PinnedImages: approvedImageRefs(ctx),
		KeptImages:   kept,
		User:         s.deps.SystemUser,
		DeferPrune:   true,
	})
}

func (s *UpdaterService) CheckProjectUpdates(ctx context.Context, projectID string) (*types.ProjectUpdateInfo, error) {
	details, err := s.deps.Projects.GetProjectDetails(ctx, projectID, types.ProjectDetailsOptions{IncludeServiceConfigs: true, IncludeRuntimeServices: true})
	if err != nil {
		return nil, err
	}
	if len(details.Services) == 0 {
		project, projectErr := s.deps.Projects.GetProjectFromDatabaseByID(ctx, projectID)
		if projectErr != nil {
			return nil, projectErr
		}
		count, loadErr := s.deps.Projects.CountServicesFromCompose(ctx, *project)
		if loadErr != nil {
			return nil, fmt.Errorf("failed to load compose project: %w", loadErr)
		}
		if count > 0 {
			return nil, errors.New("project compose file changed during the update check; check updates again")
		}
	}
	services := make([]composeTypes.ServiceConfig, 0, len(details.Services))
	for _, service := range details.Services {
		if strings.TrimSpace(service.Image) != "" {
			services = append(services, service)
		}
	}
	// A project check is asked for (UI, webhook, CLI), often right after a push, so it reads current
	// registry digests instead of ones cached or being loaded by an earlier check.
	ctx = registryInternal.WithFreshImageDigests(ctx)

	type cachedCheck struct {
		err    error
		result updater.CheckResult
	}
	var (
		flight singleflight.Group
		mu     sync.Mutex
		memo   = make(map[string]cachedCheck)
	)
	checkImage := func(checkCtx context.Context, registryHost, cacheKey string, req updater.CheckRequest) (updater.CheckResult, error) {
		mu.Lock()
		cached, ok := memo[cacheKey]
		mu.Unlock()
		if ok {
			return cached.result, cached.err
		}
		shared, _, _ := flight.Do(cacheKey, func() (any, error) {
			mu.Lock()
			existing, hit := memo[cacheKey]
			mu.Unlock()
			if hit {
				return existing, nil
			}
			if acquireErr := s.registryLimiter.Acquire(checkCtx, registryHost); acquireErr != nil {
				return cachedCheck{err: acquireErr}, nil
			}
			defer s.registryLimiter.Release(registryHost)
			res, resErr := s.engine.CheckImageUpdate(checkCtx, req)
			outcome := cachedCheck{result: res, err: resErr}
			mu.Lock()
			memo[cacheKey] = outcome
			mu.Unlock()
			return outcome, nil
		})
		outcome := shared.(cachedCheck)
		return outcome.result, outcome.err
	}

	records := make([]database.ImageUpdate, len(services))
	var g errgroup.Group
	g.SetLimit(projectCheckConcurrency)
	for i, service := range services {
		g.Go(func() (workerErr error) {
			defer concurrency.RecoverToError(&workerErr, "project service update check", "projectId", projectID, "service", service.Name)
			records[i] = s.checkProjectService(ctx, projectID, service, details.RuntimeServices, checkImage)
			return nil
		})
	}
	if waitErr := g.Wait(); waitErr != nil {
		return nil, fmt.Errorf("check project updates: %w", waitErr)
	}
	if transactionErr := s.deps.DB.InTx(ctx, func(tx *database.Queries) error {
		// The checks ran unlocked, so the project may be gone; the row lock holds off a delete until this commits.
		_, lockErr := tx.LockProject(ctx, projectID)
		if errors.Is(lockErr, sql.ErrNoRows) {
			return common.ErrProjectNotFound
		}
		if lockErr != nil {
			return fmt.Errorf("failed to get project %s: %w", projectID, lockErr)
		}
		if skipLockErr := s.deps.ImageUpdates.ShareSkips(ctx, tx); skipLockErr != nil {
			return skipLockErr
		}
		pending, findPendingErr := tx.ListPendingProjectUpdates(ctx, projectID)
		if findPendingErr != nil {
			return findPendingErr
		}
		if deleteProjectUpdatesErr := tx.DeleteProjectImageUpdates(ctx, projectID); deleteProjectUpdatesErr != nil {
			return deleteProjectUpdatesErr
		}
		stored := make(map[string]database.ImageUpdate, len(pending))
		for _, record := range pending {
			stored[record.ID] = record
		}
		now := time.Now().UTC()
		rows := make([]database.SaveImageUpdateParams, len(records))
		for i, record := range records {
			previous, found := stored[record.ID]
			sameTarget := kit.FromPtr(record.LatestDigest) == kit.FromPtr(previous.LatestDigest) && kit.FromPtr(record.LatestVersion) == kit.FromPtr(previous.LatestVersion)
			carried := found && record.PolicyKey == previous.PolicyKey &&
				(record.HasUpdate && sameTarget || !record.HasUpdate && kit.FromPtr(record.LastError) != "")
			target := kit.Ternary(carried, previous, record)
			hasUpdate, skipped, skippedErr := imageupdateInternal.ApplySkip(ctx, tx, target)
			if skippedErr != nil {
				return skippedErr
			}
			records[i] = database.ImageUpdate{ //exhaustruct:enforce
				ID:               record.ID,
				Repository:       record.Repository,
				Tag:              record.Tag,
				HasUpdate:        hasUpdate,
				UpdateType:       target.UpdateType,
				CurrentVersion:   record.CurrentVersion,
				LatestVersion:    target.LatestVersion,
				CurrentDigest:    record.CurrentDigest,
				LatestDigest:     target.LatestDigest,
				CheckTime:        record.CheckTime,
				ResponseTimeMs:   record.ResponseTimeMs,
				LastError:        record.LastError,
				CreatedAt:        now,
				UpdatedAt:        &now,
				AuthMethod:       record.AuthMethod,
				AuthUsername:     record.AuthUsername,
				AuthRegistry:     record.AuthRegistry,
				UsedCredential:   record.UsedCredential,
				NotificationSent: record.NotificationSent,
				ContainerID:      record.ContainerID,
				ImageID:          record.ImageID,
				ProjectID:        record.ProjectID,
				ServiceName:      record.ServiceName,
				PolicyKey:        record.PolicyKey,
				LatestSeenAt:     record.LatestSeenAt,
				CurrentCreated:   record.CurrentCreated,
				LatestCreated:    record.LatestCreated,
				BlockedReason:    target.BlockedReason,
				BlockedPolicy:    target.BlockedPolicy,
				Skipped:          skipped,
			}
			rows[i] = database.SaveImageUpdateParams(records[i])
		}
		return tx.InsertRows(ctx, (*database.Queries).SaveImageUpdate, rows)
	}); transactionErr != nil {
		return nil, fmt.Errorf("save project update checks: %w", transactionErr)
	}
	return projectInternal.BuildConfiguredUpdateInfo(projectID, details.Services, nil, records), nil
}

func (s *UpdaterService) checkProjectService(
	ctx context.Context,
	projectID string,
	service composeTypes.ServiceConfig,
	runtime []types.ProjectRuntimeService,
	checkImage func(context.Context, string, string, updater.CheckRequest) (updater.CheckResult, error),
) database.ImageUpdate {
	checkTime := time.Now().UTC()
	policyKey := imageref.UpdatePolicyKey(service.Image, service.Labels)
	parsed, err := refs.NormalizeReference(service.Image)
	if err != nil {
		return database.ImageUpdate{
			ProjectID:   projectID,
			ServiceName: service.Name,
			PolicyKey:   policyKey,
			CheckTime:   checkTime,
			LastError:   new(err.Error()),
			ID:          "project::" + projectID + "::" + service.Name,
		}
	}
	if !imageref.IsUpdateCheckDisabled(service.Labels) {
		source, sourceErr := s.checkServiceSource(ctx, service, runtime)
		if !source.Tracked && sourceErr != nil {
			return database.ImageUpdate{
				ProjectID:   projectID,
				ServiceName: service.Name,
				PolicyKey:   policyKey,
				CheckTime:   checkTime,
				LastError:   new(sourceErr.Error()),
				ID:          "project::" + projectID + "::" + service.Name,
				Repository:  parsed.RegistryHost + "/" + parsed.Repository,
				Tag:         parsed.Tag,
			}
		}
		if source.Tracked {
			return database.ImageUpdate{
				ProjectID:     projectID,
				ServiceName:   service.Name,
				PolicyKey:     policyKey,
				CheckTime:     checkTime,
				LatestVersion: kit.NonZeroPtr(source.Latest),
				LastError: func() *string {
					if sourceErr == nil {
						return nil
					}
					return new(sourceErr.Error())
				}(),
				ID:             "project::" + projectID + "::" + service.Name,
				Repository:     parsed.RegistryHost + "/" + parsed.Repository,
				Tag:            parsed.Tag,
				UpdateType:     imageupdateInternal.UpdateTypeSource,
				CurrentVersion: source.Current,
				HasUpdate:      source.HasUpdate,
			}
		}
	}
	policy := updater.DefaultLabelPolicy().TagPolicy(service.Labels)
	runCheck := func(cacheSuffix string, req updater.CheckRequest) (updater.CheckResult, error) {
		if checkImage != nil {
			return checkImage(ctx, parsed.RegistryHost, parsed.NormalizedRef+"\x00"+policyKey+cacheSuffix, req)
		}
		result, resultErr := s.engine.CheckImageUpdate(ctx, req)
		if resultErr != nil {
			return updater.CheckResult{}, resultErr
		}
		return result, nil
	}
	check, checkErr := func() (updater.CheckResult, error) {
		// Disabling automatic installation keeps the preview check; only the
		// update-check label opts a service out of monitoring.
		if service.Build != nil || parsed.RegistryHost == imageref.PodmanLocalRegistry || imageref.IsUpdateCheckDisabled(service.Labels) {
			return updater.CheckResult{}, nil
		}
		return runCheck("", updater.CheckRequest{
			ImageRef: service.Image,
			Policy:   policy,
		})
	}()
	var (
		staleDigest string
		stale       bool
		inspectErr  error
	)
	switch {
	case errdefs.IsNotFound(checkErr):
		// A running container can still be checked against the registry even when its local tag was removed.
		runningImages, runningErr := s.runningServiceImages(ctx, service, runtime)
		if runningErr != nil {
			inspectErr = runningErr
			break
		}
		if len(runningImages) == 0 {
			break
		}
		probeDigest := slices.Concat(imageref.RepositoryDigests(runningImages[0].RepoDigests, service.Image), []string{runningImages[0].ID})[0]
		if _, normErr := updaterdigest.Normalize(probeDigest); normErr != nil {
			probeDigest = "sha256:" + strings.Repeat("0", 64)
		}
		check, checkErr = runCheck("\x00running", updater.CheckRequest{
			ImageRef:      service.Image,
			Policy:        policy,
			CurrentDigest: probeDigest,
		})
		if checkErr == nil && check.TargetDigest != "" {
			staleDigest, stale = staleDigestInImages(runningImages, service.Image, check.TargetDigest)
			check.UpdateAvailable = stale
			check.CurrentDigest = cmp.Or(staleDigest, check.TargetDigest)
		}
	case checkErr == nil && !check.UpdateAvailable && check.TargetDigest != "":
		// The local tag can already be current while running containers still use an older image.
		runningImages, runningErr := s.runningServiceImages(ctx, service, runtime)
		if runningErr != nil {
			inspectErr = runningErr
			break
		}
		staleDigest, stale = staleDigestInImages(runningImages, service.Image, check.TargetDigest)
	}
	latestVersion, targetErr := func() (*string, error) {
		if check.TargetRef == "" {
			return nil, nil
		}
		target, parseErr := refs.NormalizeReference(check.TargetRef)
		if parseErr != nil {
			return nil, parseErr
		}
		return new(target.Tag), nil
	}()
	return database.ImageUpdate{
		ProjectID:     projectID,
		ServiceName:   service.Name,
		PolicyKey:     policyKey,
		CheckTime:     checkTime,
		LatestVersion: latestVersion,
		CurrentDigest: kit.NonZeroPtr(cmp.Or(staleDigest, check.CurrentDigest)),
		LatestDigest:  kit.NonZeroPtr(check.TargetDigest),
		LastError: func() *string {
			switch {
			case checkErr != nil && !errdefs.IsNotFound(checkErr):
				return new(checkErr.Error())
			case inspectErr != nil:
				return new(inspectErr.Error())
			case targetErr != nil:
				return new(targetErr.Error())
			}
			return nil
		}(),
		ID:         "project::" + projectID + "::" + service.Name,
		Repository: parsed.RegistryHost + "/" + parsed.Repository,
		Tag:        parsed.Tag,
		UpdateType: func() string {
			switch {
			case service.Build != nil || parsed.RegistryHost == imageref.PodmanLocalRegistry:
				return imageupdateInternal.UpdateTypeLocal
			case errdefs.IsNotFound(checkErr):
				return imageupdateInternal.UpdateTypeNotPulled
			}
			return check.UpdateType
		}(),
		CurrentVersion: cmp.Or(check.CurrentVersion, parsed.Tag),
		HasUpdate:      (check.UpdateAvailable || stale) && targetErr == nil,
	}
}

func (s *UpdaterService) checkServiceSource(ctx context.Context, service composeTypes.ServiceConfig, runtime []types.ProjectRuntimeService) (buildInternal.SourceCheck, error) {
	inspected, err := s.deps.Docker.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ImageInspectResult, error) {
		if common.HasDotSegment(service.Image) {
			return mobyClient.ImageInspectResult{}, common.ErrDotSegmentReference
		}
		return dockerClient.ImageInspect(ctx, service.Image)
	})
	if err != nil && !errdefs.IsNotFound(err) {
		return buildInternal.SourceCheck{}, fmt.Errorf("inspect image %s for its source build: %w", service.Image, err)
	}
	source, err := s.deps.Builds.CheckSource(ctx, service.Image, kit.FromPtr(inspected.Config).Labels)
	if !source.Tracked || source.HasUpdate || err != nil {
		return source, err
	}
	running, err := s.runningServiceImages(ctx, service, runtime)
	if err != nil {
		return source, err
	}
	stale := slices.IndexFunc(running, func(image mobyClient.ImageInspectResult) bool { return image.ID != inspected.ID })
	if stale < 0 {
		return source, nil
	}
	revision := kit.FromPtr(running[stale].Config).Labels[imageref.SourceRevisionLabel]
	return buildInternal.SourceCheck{ //exhaustruct:enforce
		Current:   cmp.Or(revision[:min(12, len(revision))], source.Current),
		Latest:    source.Latest,
		Tracked:   true,
		HasUpdate: true,
	}, nil
}

// runningServiceImages inspects the running images of service replicas whose configured image matches service.Image.
func (s *UpdaterService) runningServiceImages(ctx context.Context, service composeTypes.ServiceConfig, runtime []types.ProjectRuntimeService) ([]mobyClient.ImageInspectResult, error) {
	var images []mobyClient.ImageInspectResult
	for _, replica := range runtime {
		if replica.Name != service.Name || replica.ContainerID == "" || replica.Status != string(mobyContainer.StateRunning) {
			continue
		}
		inspected, err := s.deps.Docker.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ContainerInspectResult, error) {
			return compat.ContainerInspectWithCompatibility(ctx, dockerClient, replica.ContainerID, mobyClient.ContainerInspectOptions{})
		})
		if err != nil {
			slog.WarnContext(ctx, "failed to inspect project container for update check", "containerId", replica.ContainerID, "service", service.Name, "error", err)
			return nil, fmt.Errorf("inspect container %s: %w", replica.ContainerID, err)
		}
		// A container created from another reference is recreated by a deploy, not an image update.
		if refs.NormalizeImageUpdateRef(kit.FromPtr(inspected.Container.Config).Image) != refs.NormalizeImageUpdateRef(service.Image) {
			continue
		}
		running, err := s.deps.Docker.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ImageInspectResult, error) {
			return dockerClient.ImageInspect(ctx, inspected.Container.Image)
		})
		if err != nil {
			slog.WarnContext(ctx, "failed to inspect project container image for update check", "containerId", replica.ContainerID, "service", service.Name, "error", err)
			return nil, fmt.Errorf("inspect container %s image: %w", replica.ContainerID, err)
		}
		images = append(images, running)
	}
	return images, nil
}

// staleDigestInImages returns the digest of the first running image lacking targetDigest.
func staleDigestInImages(images []mobyClient.ImageInspectResult, imageRef, targetDigest string) (string, bool) {
	for _, running := range images {
		if digests := imageref.RepositoryDigests(running.RepoDigests, imageRef); !slices.Contains(digests, targetDigest) {
			return slices.Concat(digests, []string{running.ID})[0], true
		}
	}
	return "", false
}

func (s *UpdaterService) RegisterWorkflows(engine *flow.Engine) error {
	autoUpdate, err := engine.Define(flow.Definition{
		Name:        "auto-update",
		Version:     7,
		Fingerprint: "9d8e863782ae143162f9f0f79636fe0b290ec67235e0ab58d8a2f5a94791c0b5",
		Concurrency: 1,
		Timeout:     2 * time.Hour,
		Activity: activity.StartRequest{
			Type:          types.ActivityTypeAutoUpdate,
			Queue:         true,
			ResourceType:  new("system"),
			ResourceName:  new("Auto update"),
			Step:          "Planning updates",
			LatestMessage: "Auto-update run started",
			Metadata:      database.JSON{"dryRun": false},
		},
		Labels: map[string]string{
			"resume":     "Checking for a saved plan",
			"candidates": "Selecting update candidates",
			"check":      "Checking images",
			"plan":       "Planning updates",
			"apply":      "Applying updates",
			"finalize":   "Finishing auto-update",
		},
		Steps: []workflow.StepSpec{
			workflow.Step("resume", engine.Handler(s.autoUpdateResume)),
			// A retry keeps its frozen plan, so it skips selecting and checking images.
			workflow.Step("candidates", engine.Handler(s.autoUpdateCandidates), workflow.WithSkipIf("resume", true)),
			workflow.Child("check", workflow.WithDefinition(s.deps.ImageUpdates.CheckWorkflow().Francis()), workflow.WithSkipIf("resume", true)),
			workflow.Step("plan", engine.Handler(s.planAutoUpdate)),
			workflow.Step("apply", engine.Handler(s.applyAutoUpdate), workflow.WithInputFrom("check"),
				workflow.WithMaxAttempts(5), workflow.WithRetryBackoff(30*time.Second, 5*time.Minute)),
			workflow.Step("finalize", engine.Handler(s.finalizeAutoUpdate)),
		},
	})
	if err != nil {
		return err
	}
	// keep: the workflow handle exists only once the shared service registers it
	s.autoUpdate = autoUpdate
	return s.execution.RegisterWorkflows(engine)
}

func (s *UpdaterService) AutoUpdateWorkflow() *flow.Workflow { return s.autoUpdate }

func (s *UpdaterService) autoUpdateCandidates(ctx context.Context, t flow.Task) (any, error) {
	used, err := s.CollectUsedImages(ctx)
	if err != nil {
		return nil, common.Classify(common.ErrUnavailable, err)
	}
	monitored, err := s.deps.ImageUpdates.MonitoredImageRefs(ctx, slices.Sorted(maps.Keys(used)))
	if err != nil {
		return nil, common.Classify(common.ErrUnavailable, err)
	}
	return t.ChildInput(types.ImageUpdateCheckRequest{ImageRefs: monitored})
}

func (s *UpdaterService) autoUpdateResume(ctx context.Context, _ flow.Task) (any, error) {
	run, _ := jobcontext.Run(ctx)
	unsettled, err := s.recovery.Unsettled(run)
	return err == nil && unsettled > 0, nil
}

func (s *UpdaterService) planAutoUpdate(ctx context.Context, t flow.Task) (any, error) {
	run, ok := jobcontext.Run(ctx)
	if !ok {
		return nil, errors.New("auto-update requires a job run")
	}
	var checked types.SchedulerOutcome
	checkErr := t.DecodeOutput("check", &checked)
	if checkErr != nil && !errors.Is(checkErr, workflow.ErrStepSkipped) {
		return nil, checkErr
	}
	if checkErr == nil {
		for _, stale := range s.recovery.Unplanned(run) {
			if slices.ContainsFunc(checked.Targets, func(target types.TargetOutcome) bool {
				return target.ID == stale.ID
			}) {
				continue
			}
			if err := jobcontext.Progress(ctx, types.TargetOutcome{
				ID:           stale.ID,
				ResourceType: stale.ResourceType,
				Status:       types.RunStatusSucceeded,
				Message:      "Resolved on retry",
				ActivityID:   t.ActivityID(),
			}); err != nil {
				return nil, common.Classify(common.ErrUnavailable, err)
			}
		}
	}
	excluded := map[string]bool{}
	for _, target := range checked.Targets {
		// Failed checks are run evidence, so a retry or recovery that skips the check still reports them.
		if err := jobcontext.Progress(ctx, target); err != nil {
			return nil, common.Classify(common.ErrUnavailable, err)
		}
		switch target.ResourceType {
		case "image":
			excluded[refs.NormalizeImageUpdateRef(target.ID)] = true
		case "container":
			excluded[target.ID] = true
		}
	}
	deferred, err := s.autoUpdateDeferral(ctx, time.Now())
	if err != nil {
		return nil, common.Classify(common.ErrUnavailable, err)
	}
	unfrozen := func(record updater.ImageUpdateRecord, candidate mobyContainer.Summary) bool {
		return string(record.UpdateType) == imageupdateInternal.UpdateTypeSource || deferred(record, candidate)
	}
	if _, freezeErr := s.recovery.FreezePending(contextWithActivityID(ctx, t.ActivityID()), run, excluded, unfrozen); freezeErr != nil {
		return nil, common.Classify(common.ErrUnavailable, freezeErr)
	}
	return nil, nil
}

func (s *UpdaterService) autoUpdateDeferral(ctx context.Context, now time.Time) (func(updater.ImageUpdateRecord, mobyContainer.Summary) bool, error) {
	seen, err := s.deps.DB.ListPendingUpdateBlocks(ctx)
	if err != nil {
		return nil, err
	}
	pending := make(map[string]database.ListPendingUpdateBlocksRow, len(seen))
	for _, row := range seen {
		pending[row.ID] = row
	}
	gate := vulnerabilityInternal.NewUpdateGate(ctx, s.deps.Settings)
	envDelay := s.deps.Settings.GetIntSetting(ctx, "autoUpdateDelay")
	policy := s.deps.Settings.AutoUpdatePolicy(ctx)
	return func(record updater.ImageUpdateRecord, candidate mobyContainer.Summary) bool {
		// The engine skips excluded containers, so planning them would only freeze their stale digests (#5177).
		if labels.IsUpdateDisabled(candidate.Labels) || !policy.Allows(candidate.Labels, candidate.Names) {
			return true
		}
		stored := pending[record.ID]
		if kit.FromPtr(stored.LatestDigest) != kit.FromPtr(record.LatestDigest) || kit.FromPtr(stored.LatestVersion) != kit.FromPtr(record.LatestVersion) {
			stored = database.ListPendingUpdateBlocksRow{}
		}
		if reason := kit.FromPtr(stored.BlockedReason); gate.Enabled && reason != "" && kit.FromPtr(stored.BlockedPolicy) == gate.Policy {
			slog.InfoContext(ctx, "Deferring auto-update of an image blocked by the vulnerability gate until its target or the gate policy changes",
				"containerId", candidate.ID, "imageRef", record.ImageRef(), "reason", reason)
			return true
		}
		override, ok := imageref.UpdateDelay(candidate.Labels)
		delay := time.Duration(min(kit.Ternary(ok, override, envDelay), imageref.MaxUpdateDelayHours)) * time.Hour
		if delay <= 0 {
			return false
		}
		// A missing first-seen time counts as seen now, so the delay is never skipped.
		remaining := kit.FromPtr(cmp.Or(stored.LatestSeenAt, new(now))).Add(delay).Sub(now)
		if remaining <= 0 {
			return false
		}
		slog.InfoContext(ctx, "Deferring auto-update until the new image has been available for the configured delay",
			"containerId", candidate.ID, "imageRef", record.ImageRef(), "remaining", remaining.Round(time.Minute).String())
		return true
	}, nil
}

func (s *UpdaterService) pendingSourceContainers(ctx context.Context, failed []types.TargetOutcome) ([]string, error) {
	if pending, err := s.deps.DB.HasPendingSourceUpdates(ctx); err != nil || !pending {
		return nil, err
	}
	records, err := s.loadPendingImageUpdates(ctx)
	if err != nil {
		return nil, err
	}
	records = slices.DeleteFunc(records, func(record updater.ImageUpdateRecord) bool {
		return string(record.UpdateType) != imageupdateInternal.UpdateTypeSource || record.ContainerID == "" ||
			slices.ContainsFunc(failed, func(target types.TargetOutcome) bool {
				switch target.ResourceType {
				case "image":
					return refs.NormalizeImageUpdateRef(target.ID) == refs.NormalizeImageUpdateRef(record.ImageRef())
				case "container":
					return target.ID == record.ContainerID
				}
				return false
			})
	})
	if len(records) == 0 {
		return nil, nil
	}
	deferred, err := s.autoUpdateDeferral(ctx, time.Now())
	if err != nil {
		return nil, err
	}
	containers, _, _, _, err := s.deps.Docker.GetAllContainers(ctx)
	if err != nil {
		return nil, fmt.Errorf("list containers: %w", err)
	}
	var containerIDs []string
	for _, record := range records {
		index := slices.IndexFunc(containers, func(summary mobyContainer.Summary) bool { return summary.ID == record.ContainerID })
		if index >= 0 && !deferred(record, containers[index]) {
			containerIDs = append(containerIDs, record.ContainerID)
		}
	}
	return kit.Unique(containerIDs), nil
}

func (s *UpdaterService) applyAutoUpdate(ctx context.Context, t flow.Task) (any, error) {
	run, ok := jobcontext.Run(ctx)
	if !ok {
		return nil, errors.New("auto-update requires a job run")
	}
	targetIDs, err := s.recovery.TargetRefs(run)
	if err != nil {
		return nil, common.Classify(common.ErrUnavailable, err)
	}
	var checked types.SchedulerOutcome
	if checkErr := t.DecodeOutput("check", &checked); checkErr != nil && !errors.Is(checkErr, workflow.ErrStepSkipped) {
		return nil, checkErr
	}
	sourceIDs, err := s.pendingSourceContainers(ctx, checked.Targets)
	if err != nil {
		return nil, common.Classify(common.ErrUnavailable, err)
	}
	ctx, release, err := s.acquireUpdate(ctx, slices.Concat(targetIDs, sourceIDs), false)
	if errors.Is(err, errUpdateBusy) {
		// A plan whose every target already settled needs no updater, so it finishes normally.
		if unsettled, unsettledErr := s.recovery.Unsettled(run); len(sourceIDs) == 0 && unsettledErr == nil && unsettled == 0 {
			return autoUpdateApplied{Completed: true}, nil
		}
		return autoUpdateApplied{Busy: true, Started: s.recovery.Started(run)}, nil
	}
	if err != nil {
		return nil, common.Classify(common.ErrUnavailable, err)
	}
	defer release()
	start := time.Now()
	ctx = contextWithActivityID(ctx, t.ActivityID())
	progress := &updateProgress{}
	ctx = context.WithValue(ctx, updateProgressKey{}, progress)

	unplannedCtx := ctx
	ctx, remaining, unresolved, err := s.recovery.ResumePlan(ctx, run)
	if err != nil {
		return nil, common.Classify(common.ErrUnavailable, err)
	}
	var result types.UpdaterResult
	applyErr := func() error {
		var frozenErr error
		if remaining > 0 {
			frozenErr = s.applyBatch(ctx, types.UpdaterOptions{}, &result)
		}
		if len(sourceIDs) == 0 {
			return frozenErr
		}
		sourceCtx, cancelSource := context.WithTimeout(unplannedCtx, timeouts.DefaultAutoUpdateApply)
		defer cancelSource()
		return errors.Join(frozenErr, s.applyBatch(sourceCtx, types.UpdaterOptions{Type: "container", ResourceIds: sourceIDs}, &result))
	}()
	// A shutdown hands the task back so the redelivery finishes the remaining frozen targets.
	if applyErr != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	progress.mu.Lock()
	defer progress.mu.Unlock()
	return autoUpdateApplied{
		Result: types.UpdaterResult{ //exhaustruct:enforce
			Success:    result.Success,
			Checked:    result.Checked,
			Updated:    result.Updated,
			Restarted:  result.Restarted,
			Skipped:    result.Skipped,
			Failed:     result.Failed,
			StartTime:  result.StartTime,
			EndTime:    result.EndTime,
			Duration:   time.Since(start).String(),
			Items:      nil,
			ActivityID: result.ActivityID,
		},
		Error: func() string {
			if applyErr == nil {
				return ""
			}
			return applyErr.Error()
		}(),
		RecordingError: func() string {
			if progress.err == nil {
				return ""
			}
			return progress.err.Error()
		}(),
		SelfTriggered: progress.selfTriggered,
		SelfID:        progress.selfID,
		SourceIDs:     sourceIDs,
		Unresolved:    unresolved,
		Completed:     applyErr == nil,
	}, nil
}

func (s *UpdaterService) finalizeAutoUpdate(ctx context.Context, t flow.Task) (any, error) {
	var applied autoUpdateApplied
	if err := t.DecodeOutput("apply", &applied); err != nil {
		return nil, err
	}
	activityID := t.ActivityID()
	ctx = contextWithActivityID(ctx, activityID)
	if applied.Busy {
		status := kit.Ternary(applied.Started, types.RunStatusFailed, types.RunStatusSkipped)
		message := kit.Ternary(applied.Started, "Another update is active; the remaining targets were not updated", "Another update is active")
		if err := jobcontext.Progress(ctx, types.TargetOutcome{
			ID:           "auto-update",
			ResourceType: "update-batch",
			Status:       status,
			ActivityID:   activityID,
			Message:      message,
		}); err != nil {
			return nil, common.Classify(common.ErrUnavailable, err)
		}
		return types.SchedulerOutcome{
			Status:     status,
			Message:    message,
			ActivityID: activityID,
		}, nil
	}
	// Containers that could not be planned never reached apply, so they count as failed here.
	run, _ := jobcontext.Run(ctx)
	unplanned := slices.DeleteFunc(s.recovery.Unplanned(run), func(target types.TargetOutcome) bool {
		return slices.Contains(applied.SourceIDs, target.ID)
	})
	result := &types.UpdaterResult{ //exhaustruct:enforce
		Success:    applied.Result.Success,
		Checked:    applied.Result.Checked,
		Updated:    applied.Result.Updated,
		Restarted:  applied.Result.Restarted,
		Skipped:    applied.Result.Skipped,
		Failed:     applied.Result.Failed + len(unplanned),
		StartTime:  applied.Result.StartTime,
		EndTime:    applied.Result.EndTime,
		Duration:   applied.Result.Duration,
		Items:      applied.Result.Items,
		ActivityID: applied.Result.ActivityID,
	}
	err := (&updateProgress{
		err:           kit.Ternary(applied.RecordingError != "", errors.New(applied.RecordingError), nil),
		selfTriggered: applied.SelfTriggered,
		selfID:        applied.SelfID,
	}).completeBatch(ctx, types.UpdaterOptions{}, result, applied.Completed, kit.Ternary(applied.Error != "", errors.New(applied.Error), nil))
	slog.InfoContext(ctx, "auto-update run completed",
		"checked", result.Checked,
		"updated", result.Updated,
		"restarted", result.Restarted,
		"skipped", result.Skipped,
		"failed", result.Failed,
	)
	status, message := func() (types.RunStatus, string) {
		if outcomeErr, ok := errors.AsType[*types.SchedulerOutcomeError](err); ok {
			return outcomeErr.Outcome.Status, outcomeErr.Outcome.Message
		}
		switch {
		case applied.Unresolved:
			return types.RunStatusFailed, "Some target outcomes could not be confirmed"
		case err != nil:
			return types.RunStatusPartial, "Some updates failed: " + err.Error()
		case result.Failed > 0:
			return types.RunStatusPartial, "Some updates failed"
		}
		return types.RunStatusSucceeded, "Auto-update run completed"
	}()
	return types.SchedulerOutcome{
		Status:     status,
		Message:    message,
		ActivityID: activityID,
		Targets:    unplanned,
	}, nil
}

func (s *UpdaterService) ValidateAutoUpdateRetry(_ context.Context, run types.SchedulerRun) error {
	unsettled, err := s.recovery.Unsettled(run)
	if err != nil {
		return fmt.Errorf("auto-update has no frozen plan to retry: %w", err)
	}
	if unsettled == 0 && len(s.recovery.Unplanned(run)) == 0 {
		return errors.New("auto-update has no failed targets to retry")
	}
	return nil
}

func (s *UpdaterService) ReconcilePending(ctx context.Context, run types.SchedulerRun) (types.SchedulerOutcome, error) {
	return s.recovery.ReconcilePending(ctx, run)
}
