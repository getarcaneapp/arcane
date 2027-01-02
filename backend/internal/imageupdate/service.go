package imageupdate

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"uuid"

	"github.com/containerd/errdefs"
	"github.com/distribution/reference"
	"github.com/google/go-containerregistry/pkg/v1"
	"github.com/italypaleale/francis/builtin/workflow"
	"go.uber.org/fx"
	"golang.org/x/sync/errgroup"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyImage "github.com/moby/moby/api/types/image"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/cache"
	"kit.getarcane.app/concurrency"
	kitregistry "kit.getarcane.app/registry"
	"kit.getarcane.app/updater/digest"
	"kit.getarcane.app/updater/refs"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	buildInternal "getarcane.dev/arcane/v3/internal/build"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	"getarcane.dev/arcane/v3/internal/imageupdate/children/releasenotes"
	"getarcane.dev/arcane/v3/internal/imageupdate/children/tags"
	notificationInternal "getarcane.dev/arcane/v3/internal/notification"
	registryInternal "getarcane.dev/arcane/v3/internal/registry"
	"getarcane.dev/arcane/v3/internal/scheduler/flow"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/imageref"
	"getarcane.dev/arcane/v3/pkg/registry"
	"getarcane.dev/arcane/v3/pkg/swarm"
	"getarcane.dev/arcane/v3/pkg/timeouts"
	"getarcane.dev/types/v3"
)

type (
	ImageUpdateService struct {
		db                  *database.DB
		settingsService     *settingsInternal.SettingsService
		registryService     *registryInternal.ContainerRegistryService
		dockerService       *dockerInternal.DockerClientService
		eventService        *eventInternal.EventService
		notificationService *notificationInternal.NotificationService
		registryLimiter     *registry.RegistryRateLimiter
		tags                *tags.Service
		releaseNotes        *releasenotes.Service
		activityService     *activityInternal.ActivityService
		buildService        *buildInternal.BuildService
		engine              *flow.Engine
		checkWorkflow       *flow.Workflow
		// requestCredentials keeps caller credentials out of the workflow journal; they expire with the check's timeout.
		requestCredentials *cache.Cache[string, []types.ContainerRegistryCredential]
		composeBuildRefs   *cache.Cache[string, map[string]struct{}]
		releaseLinks       *cache.Cache[string, string]
		activityBatches    map[string][]activityInternal.AppendActivityMessageRequest
		activityTimers     map[string]*time.Timer
		activityFlushLocks concurrency.KeyedMutex
		activityFlushWG    sync.WaitGroup
		notifyWG           sync.WaitGroup
		notifyStopMu       sync.RWMutex
		notifyMu           sync.Mutex
		activityBatchMu    sync.Mutex
		changePending      atomic.Bool
		activityStopped    bool
		notifyStopped      bool
	}

	batchChangeCoalesceKey struct{}

	ImageParts struct {
		Registry   string
		Repository string
		Tag        string
	}

	// imageCheckResult is a check task's output; failures travel as errors.
	imageCheckResult struct {
		// Result is the ref's own result, kept when the caller reports results; tags sharing an image share its stored row.
		Result *types.ImageUpdateResponse `json:"result,omitempty"`
		// Failure is a reported check's error, which keeps its Result instead of failing the slot.
		Failure string `json:"failure,omitempty"`
		// Digest is the remote digest resolved during the check step for tag-policy reuse.
		Digest string `json:"digest,omitempty"`
		Local  bool   `json:"local,omitempty"`
	}

	// imageCheckInput is an image-check payload; Report keeps every ref's result in the output for the caller.
	imageCheckInput struct {
		CredentialsKey string `json:"credentialsKey,omitempty"`
		types.ImageUpdateCheckRequest
		Report bool `json:"report,omitempty"`
	}

	// imageCheckOutput is the check outcome plus, when reported, every ref and container tag result.
	imageCheckOutput struct {
		Results          types.ImageUpdateBatchResponse        `json:"results,omitempty"`
		ContainerUpdates map[string]*types.ImageUpdateResponse `json:"containerUpdates,omitempty"`
		types.SchedulerOutcome
	}

	// tagCheckOutput is the tags step's output: failed container checks and, when reported, every container's result.
	tagCheckOutput struct {
		Updates  map[string]*types.ImageUpdateResponse `json:"updates,omitempty"`
		Failures []types.TargetOutcome                 `json:"failures"`
	}

	localImageSnapshot struct {
		Created           time.Time
		Platform          v1.Platform
		ImageID           string
		Repository        string
		Tag               string
		PrimaryDigest     string
		Version           string
		Labels            map[string]string
		AllDigests        []string
		RepositoryDigests []string
		RepoTags          []string
		IsLocalBuild      bool
	}

	// imageUsage records whether any consumer still permits update checks; only the update-check label counts.
	imageUsage struct {
		// Present but false when every consumer of the reference or image ID opted out.
		byRef       map[string]bool
		byImageID   map[string]bool
		byContainer map[string]bool
		configured  map[string]string
		pinnedIDs   map[string]bool
		unused      map[string]bool
		containers  []mobyContainer.Summary
		incomplete  bool
	}

	ImageUpdateServiceParams struct {
		fx.In

		DB                  *database.DB
		SettingsService     *settingsInternal.SettingsService
		RegistryService     *registryInternal.ContainerRegistryService
		DockerService       *dockerInternal.DockerClientService
		EventService        *eventInternal.EventService
		NotificationService *notificationInternal.NotificationService
		ActivityService     *activityInternal.ActivityService
		BuildService        *buildInternal.BuildService
	}
)

const (
	imageCheckConcurrency        = 24
	imageCheckAttempts           = 3
	imageUpdateSaveAttempts      = 3
	shortImageIDLength           = 12
	releaseLinkConcurrency       = 8
	releaseLinkCacheCapacity     = 512
	releaseLinkCacheTTL          = 10 * time.Minute
	activityMessageBatchSize     = 16
	activityMessageFlushInterval = 250 * time.Millisecond
	activityMessageWriteTimeout  = 30 * time.Second
	imageUpdateChangeInterval    = time.Second
)

var (
	// errCheckInterrupted fails the images of a manual check that a restart interrupted.
	errCheckInterrupted       = errors.New("image check was interrupted by a restart; run it again")
	errImageUpdateCreated     = errors.New("image update was created by another check")
	imageCheckRetryBackoff    = 30 * time.Second
	imageCheckRetryBackoffMax = 2 * time.Minute
)

func NewImageUpdateService(p ImageUpdateServiceParams) *ImageUpdateService {
	registryLimiter := registry.NewRegistryRateLimiter()
	return &ImageUpdateService{
		db:                  p.DB,
		settingsService:     p.SettingsService,
		registryService:     p.RegistryService,
		dockerService:       p.DockerService,
		eventService:        p.EventService,
		notificationService: p.NotificationService,
		registryLimiter:     registryLimiter,
		tags:                tags.NewService(p.RegistryService, p.DockerService, p.SettingsService, registryLimiter),
		releaseNotes:        releasenotes.NewService(p.DockerService, p.SettingsService, p.RegistryService.ImageConfig),
		activityService:     p.ActivityService,
		buildService:        p.BuildService,
		// They outlive the longest check: its slot wait plus its workflow timeout.
		requestCredentials: &cache.Cache[string, []types.ContainerRegistryCredential]{
			Capacity: 64,
			TTL:      timeouts.DefaultActivitySlotWait + timeouts.DefaultImageUpdateScan,
		},
		composeBuildRefs: &cache.Cache[string, map[string]struct{}]{
			Capacity: 8,
			TTL:      timeouts.DefaultImageUpdateScan,
		},
		releaseLinks: &cache.Cache[string, string]{
			Capacity: releaseLinkCacheCapacity,
			TTL:      releaseLinkCacheTTL,
		},
		activityBatches: map[string][]activityInternal.AppendActivityMessageRequest{},
		activityTimers:  map[string]*time.Timer{},
	}
}

func (s *ImageUpdateService) Stop(ctx context.Context) error {
	s.activityBatchMu.Lock()
	s.activityStopped = true
	activityIDs := slices.Collect(maps.Keys(s.activityBatches))
	for id, timer := range s.activityTimers {
		if timer.Stop() {
			s.activityFlushWG.Done()
		}
		delete(s.activityTimers, id)
	}
	s.activityBatchMu.Unlock()
	for _, activityID := range activityIDs {
		s.flushActivityMessages(ctx, activityID)
	}
	flushErr := concurrency.WaitGroup(ctx, &s.activityFlushWG)

	if s.changePending.Swap(false) {
		s.eventService.PublishChange("0", "image_update")
	}

	s.notifyStopMu.Lock()
	s.notifyStopped = true
	s.notifyStopMu.Unlock()
	return errors.Join(flushErr, concurrency.WaitGroup(ctx, &s.notifyWG))
}

func (s *ImageUpdateService) composeBuildImageRefs(ctx context.Context) (map[string]struct{}, error) {
	projectRefs, err := s.db.ListProjectBuildImageRefs(ctx)
	if err != nil {
		return nil, fmt.Errorf("load project build image references: %w", err)
	}

	// Copacetic-patched tags exist only locally, so treat them as local builds; patch history never fails a check.
	patchedRefs, err := s.db.ListPatchedImageRefs(ctx)
	if err != nil {
		slog.DebugContext(ctx, "failed to load patched image references", "error", err)
	}
	for _, raw := range projectRefs {
		patchedRefs = append(patchedRefs, imageref.ParseImageRefsJSON(raw)...)
	}

	buildRefs := make(map[string]struct{}, len(patchedRefs))
	for _, imageRef := range patchedRefs {
		if normalized := refs.NormalizeImageUpdateRef(imageRef); normalized != "" {
			buildRefs[normalized] = struct{}{}
		}
	}

	return buildRefs, nil
}

// appendImageUpdateActivityMessage leaves progress to the activity's owner when progress is nil.
func (s *ImageUpdateService) appendImageUpdateActivityMessage(ctx context.Context, activityID, message string, progress *int, step string) {
	if activityID == "" || strings.TrimSpace(message) == "" {
		return
	}
	if _, err := s.activityService.AppendMessage(ctx, activityID, activityInternal.AppendActivityMessageRequest{
		Level:    types.ActivityMessageLevelInfo,
		Message:  message,
		Progress: progress,
		Step:     step,
	}); err != nil {
		slog.DebugContext(ctx, "failed to append image update activity message", "activityId", activityID, "error", err)
	}
}

func (s *ImageUpdateService) queueActivityMessage(ctx context.Context, activityID string, level types.ActivityMessageLevel, message string) {
	if activityID == "" {
		return
	}
	req := activityInternal.AppendActivityMessageRequest{
		Level:   level,
		Message: message,
	}

	s.activityBatchMu.Lock()
	if s.activityStopped {
		s.activityBatchMu.Unlock()
		s.writeActivityMessageBatch(ctx, activityID, []activityInternal.AppendActivityMessageRequest{req})
		return
	}
	s.activityBatches[activityID] = append(s.activityBatches[activityID], req)
	shouldFlush := len(s.activityBatches[activityID]) >= activityMessageBatchSize
	if shouldFlush {
		if timer := s.activityTimers[activityID]; timer != nil {
			if timer.Stop() {
				s.activityFlushWG.Done()
			}
			delete(s.activityTimers, activityID)
		}
	} else if s.activityTimers[activityID] == nil {
		writeCtx := context.WithoutCancel(ctx)
		s.activityFlushWG.Add(1)
		s.activityTimers[activityID] = time.AfterFunc(activityMessageFlushInterval, func() {
			defer s.activityFlushWG.Done()
			s.flushActivityMessages(writeCtx, activityID)
		})
	}
	s.activityBatchMu.Unlock()

	if shouldFlush {
		s.flushActivityMessages(ctx, activityID)
	}
}

func (s *ImageUpdateService) flushActivityMessages(ctx context.Context, activityID string) {
	if activityID == "" {
		return
	}
	defer s.activityFlushLocks.Lock(activityID)()

	for {
		s.activityBatchMu.Lock()
		if timer := s.activityTimers[activityID]; timer != nil {
			if timer.Stop() {
				s.activityFlushWG.Done()
			}
			delete(s.activityTimers, activityID)
		}
		batch := s.activityBatches[activityID]
		delete(s.activityBatches, activityID)
		tracked := len(batch) > 0 && !s.activityStopped
		if tracked {
			s.activityFlushWG.Add(1)
		}
		s.activityBatchMu.Unlock()
		if len(batch) == 0 {
			return
		}
		s.writeActivityMessageBatch(ctx, activityID, batch)
		if tracked {
			s.activityFlushWG.Done()
		}
	}
}

func (s *ImageUpdateService) writeActivityMessageBatch(ctx context.Context, activityID string, batch []activityInternal.AppendActivityMessageRequest) {
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), activityMessageWriteTimeout)
	defer cancel()
	if _, err := s.activityService.AppendMessages(writeCtx, activityID, batch); err != nil {
		slog.DebugContext(writeCtx, "failed to append image update activity message batch", "activityId", activityID, "count", len(batch), "error", err)
	}
}

func (s *ImageUpdateService) publishImageUpdateChange(ctx context.Context) {
	if batch, _ := ctx.Value(batchChangeCoalesceKey{}).(bool); !batch {
		s.eventService.PublishChange("0", "image_update")
		return
	}
	if s.changePending.CompareAndSwap(false, true) {
		time.AfterFunc(imageUpdateChangeInterval, func() {
			if s.changePending.Swap(false) {
				s.eventService.PublishChange("0", "image_update")
			}
		})
	}
}

func (s *ImageUpdateService) completeImageUpdateActivity(ctx context.Context, activityID string, success bool, message string) {
	if activityID == "" {
		return
	}
	status, errMessage, finalMessage := func() (types.ActivityStatus, *string, string) {
		switch {
		case success:
			return types.ActivityStatusSuccess, nil, cmp.Or(message, "Image update check completed")
		case errors.Is(context.Cause(ctx), activity.ErrCanceled):
			return types.ActivityStatusCancelled, nil, "Image update check cancelled"
		default:
			return types.ActivityStatusFailed, kit.NonZeroPtr(strings.TrimSpace(message)), cmp.Or(message, "Image update check completed")
		}
	}()
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if _, err := s.activityService.CompleteActivity(writeCtx, activityID, status, finalMessage, errMessage, "Image update check complete"); err != nil {
		// A lost terminal write strands the activity in running, so log loudly.
		slog.ErrorContext(ctx, "failed to complete image update activity", "activityId", activityID, "error", err)
	}
}

func (s *ImageUpdateService) CheckImageUpdate(ctx context.Context, imageRef string) (*types.ImageUpdateResponse, error) {
	startTime := time.Now()
	activityID := func() string {
		localActivity, err := s.activityService.StartActivity(ctx, activityInternal.StartActivityRequest{
			EnvironmentID: "0",
			Type:          types.ActivityTypeImageUpdateCheck,
			Queue:         true,
			ResourceType:  new("image"),
			ResourceName:  kit.NonZeroPtr(strings.TrimSpace(imageRef)),
			Step:          "Checking image updates",
			LatestMessage: "Image update check started",
			Metadata: database.JSON{
				"imageCount": 1,
			},
		})
		if err != nil {
			slog.DebugContext(ctx, "failed to start image update activity", "error", err)
			return ""
		}
		return localActivity.ID
	}()
	ctx = s.activityService.Track(ctx, activityID)
	activity.AwaitHandlerActivitySlot(ctx, s.activityService, activityID, "0")
	if cleanupErr := s.CleanupOrphanedRecords(ctx, false); cleanupErr != nil {
		slog.WarnContext(ctx, "failed to cleanup orphaned image update records before check", "error", cleanupErr.Error())
	}

	if result, ok := digestPinnedImageUpdateResult(imageRef, activityID, int(time.Since(startTime).Milliseconds())).Get(); ok {
		s.recordDigestPinnedSkip(ctx, activityID, imageRef, result, new(100))
		if logErr := s.eventService.LogResourceEvent(ctx, eventInternal.ResourceEvent{
			Type:          eventInternal.EventTypeImageScan,
			ResourceType:  "image",
			ResourceName:  imageRef,
			UserID:        types.SystemUser.ID,
			Username:      types.SystemUser.Username,
			EnvironmentID: "0",
			Metadata: database.JSON{
				"action":         "check_update",
				"imageRef":       imageRef,
				"hasUpdate":      false,
				"updateType":     UpdateTypeDigest,
				"currentDigest":  result.CurrentDigest,
				"latestDigest":   result.LatestDigest,
				"responseTimeMs": result.ResponseTimeMs,
				"skippedReason":  "digest_pinned",
			},
		}); logErr != nil {
			slog.WarnContext(ctx, "Failed to log digest-pinned image update check event", "imageRef", imageRef, "error", logErr.Error())
		}
		s.completeImageUpdateActivity(ctx, activityID, true, "Image update check skipped")
		return result, nil
	}

	s.appendImageUpdateActivityMessage(ctx, activityID, "Checking "+imageRef, new(20), "Checking remote digest")

	parts := s.parseImageReference(imageRef)
	if parts == nil {
		result := &types.ImageUpdateResponse{
			Error:          "Invalid image reference format",
			CheckTime:      time.Now(),
			ResponseTimeMs: int(time.Since(startTime).Milliseconds()),
			ActivityID:     kit.NonZeroPtr(strings.TrimSpace(activityID)),
		}
		s.completeImageUpdateActivity(ctx, activityID, false, result.Error)
		return result, nil
	}

	digestResult, snapshot, err := func() (*types.ImageUpdateResponse, *localImageSnapshot, error) {
		composeBuildRefs, composeErr := s.composeBuildImageRefs(ctx)
		if composeErr != nil {
			return &types.ImageUpdateResponse{Error: composeErr.Error(), CheckTime: time.Now()}, nil, composeErr
		}
		return s.checkSingleImageInBatch(ctx, nil, parts, composeBuildRefs, activityID, startTime)
	}()
	seedDigests := func() map[string]string {
		if err != nil || digestResult == nil || digestResult.UpdateType == UpdateTypeLocal || digestResult.LatestDigest == "" {
			return nil
		}
		return map[string]string{imageRef: digestResult.LatestDigest}
	}()
	unregistered := digestResult.UpdateType == UpdateTypeLocal || digestResult.UpdateType == UpdateTypeSource
	containerUpdates, tagErr := s.checkContainerTagUpdates(ctx, kit.Ternary(unregistered, nil, []string{imageRef}), nil, seedDigests)
	if tagErr != nil {
		if err == nil {
			if saveErr := s.saveUpdateResultWithSnapshot(ctx, imageRef, digestResult, snapshot); saveErr != nil {
				slog.WarnContext(ctx, "Failed to save update result", "imageRef", imageRef, "error", saveErr.Error())
			}
		}
		s.completeImageUpdateActivity(ctx, activityID, false, tagErr.Error())
		return digestResult, tagErr
	}
	if err != nil {
		result := &types.ImageUpdateResponse{
			UpdateType:     digestResult.UpdateType,
			CurrentVersion: digestResult.CurrentVersion,
			Error:          err.Error(),
			CheckTime:      time.Now(),
			ResponseTimeMs: int(time.Since(startTime).Milliseconds()),
			ActivityID:     kit.NonZeroPtr(strings.TrimSpace(activityID)),
		}
		if logErr := s.eventService.LogResourceEvent(ctx, eventInternal.ResourceEvent{
			Type:          eventInternal.EventTypeImageScan,
			ResourceType:  "image",
			ResourceName:  imageRef,
			UserID:        types.SystemUser.ID,
			Username:      types.SystemUser.Username,
			EnvironmentID: "0",
			Metadata: database.JSON{
				"action":    "check_update",
				"imageRef":  imageRef,
				"error":     err.Error(),
				"checkType": "digest",
			},
		}); logErr != nil {
			slog.WarnContext(ctx, "Failed to log image update check error event", "imageRef", imageRef, "error", logErr.Error())
		}
		if saveErr := s.saveUpdateResultWithSnapshot(ctx, imageRef, result, snapshot); saveErr != nil {
			slog.WarnContext(ctx, "Failed to save update result", "imageRef", imageRef, "error", saveErr.Error())
		}
		attached := tags.AttachContainerUpdates(map[string]*types.ImageUpdateResponse{imageRef: result}, containerUpdates)[imageRef]
		s.completeImageUpdateActivity(ctx, activityID, false, attached.Error)
		if attached.HasUpdate {
			// A failed flush is already logged; the records stay pending for the next one.
			_ = s.SendBatchUpdateNotifications(ctx)
			return attached, nil
		}
		return attached, err
	}

	switch digestResult.UpdateType {
	case UpdateTypeLocal:
		s.appendImageUpdateActivityMessage(ctx, activityID, imageRef+" — local build, registry check skipped", new(100), "Skipping image update check")
	case UpdateTypeSource:
		s.appendImageUpdateActivityMessage(ctx, activityID, imageRef+" — built from Git, source repository checked", new(100), "Checking source repository")
	}
	if logErr := s.eventService.LogResourceEvent(ctx, eventInternal.ResourceEvent{
		Type:          eventInternal.EventTypeImageScan,
		ResourceType:  "image",
		ResourceName:  imageRef,
		UserID:        types.SystemUser.ID,
		Username:      types.SystemUser.Username,
		EnvironmentID: "0",
		Metadata: database.JSON{
			"action":         "check_update",
			"imageRef":       imageRef,
			"hasUpdate":      digestResult.HasUpdate,
			"updateType":     digestResult.UpdateType,
			"currentDigest":  digestResult.CurrentDigest,
			"latestDigest":   digestResult.LatestDigest,
			"responseTimeMs": digestResult.ResponseTimeMs,
		},
	}); logErr != nil {
		slog.WarnContext(ctx, "Failed to log image update check event", "imageRef", imageRef, "error", logErr.Error())
	}
	if saveErr := s.saveUpdateResultWithSnapshot(ctx, imageRef, digestResult, snapshot); saveErr != nil {
		slog.WarnContext(ctx, "Failed to save update result", "imageRef", imageRef, "error", saveErr.Error())
	}

	result := tags.AttachContainerUpdates(map[string]*types.ImageUpdateResponse{imageRef: digestResult}, containerUpdates)[imageRef]
	if digestResult.HasUpdate || len(containerUpdates) > 0 {
		// A failed flush is already logged; the records stay pending for the next one.
		_ = s.SendBatchUpdateNotifications(ctx)
	}

	s.completeImageUpdateActivity(ctx, activityID, result.Error == "", cmp.Or(result.Error, kit.Ternary(result.HasUpdate, "Image update available", "Image update check completed")))
	return result, nil
}

func digestPinnedImageUpdateResult(imageRef, activityID string, responseTimeMs int) kit.Option[*types.ImageUpdateResponse] {
	pinnedDigest, ok := digest.FromReferenceSuffix(strings.TrimSpace(imageRef))
	if !ok {
		return kit.None[*types.ImageUpdateResponse]()
	}

	tag := func() string {
		if named, err := reference.ParseNormalizedNamed(strings.TrimSpace(imageRef)); err == nil {
			if tagged, localOk := named.(reference.NamedTagged); localOk {
				return tagged.Tag()
			}
		}
		return "latest"
	}()

	return kit.Some(&types.ImageUpdateResponse{
		UpdateType:     UpdateTypeDigest,
		CurrentVersion: tag,
		LatestVersion:  tag,
		CurrentDigest:  pinnedDigest,
		LatestDigest:   pinnedDigest,
		CheckTime:      time.Now(),
		ResponseTimeMs: responseTimeMs,
		ActivityID:     kit.NonZeroPtr(strings.TrimSpace(activityID)),
	})
}

func isLocalBuildImageRef(imageRef string, composeBuildRefs map[string]struct{}) bool {
	if named, err := reference.ParseNormalizedNamed(strings.TrimSpace(imageRef)); err == nil &&
		slices.Contains([]string{imageref.LocalBuildRegistry, imageref.PodmanLocalRegistry}, kitregistry.Normalize(reference.Domain(named))) {
		return true
	}
	_, ok := composeBuildRefs[refs.NormalizeImageUpdateRef(imageRef)]
	return ok
}

func (s *ImageUpdateService) parseImageReference(imageRef string) *ImageParts {
	if named, err := reference.ParseNormalizedNamed(imageRef); err == nil {
		return &ImageParts{
			Registry:   kitregistry.Normalize(reference.Domain(named)),
			Repository: reference.Path(named),
			Tag: func() string {
				if tagged, ok := named.(reference.NamedTagged); ok {
					return tagged.Tag()
				}
				return "latest"
			}(),
		}
	}

	splitTag := func(repository string) (string, string) {
		repoParts := strings.Split(repository, ":")
		if len(repoParts) == 1 {
			return repository, "latest"
		}
		return repoParts[0], repoParts[1]
	}
	if _, ok := digest.FromReferenceSuffix(imageRef); ok {
		digestParts := strings.Split(imageRef, "@")
		if len(digestParts) != 2 {
			return nil
		}
		parts := strings.Split(digestParts[0], "/")
		if strings.Contains(parts[0], ".") || strings.Contains(parts[0], ":") {
			return &ImageParts{
				Registry:   kitregistry.Normalize(parts[0]),
				Repository: strings.Join(parts[1:], "/"),
				Tag:        "latest",
			}
		}
		return &ImageParts{
			Registry:   kitregistry.Normalize("docker.io"),
			Repository: kit.Ternary(len(parts) == 1, "library/"+parts[0], digestParts[0]),
			Tag:        "latest",
		}
	}
	parts := strings.Split(imageRef, "/")
	switch {
	case len(parts) == 1:
		repository, tag := splitTag(parts[0])
		return &ImageParts{
			Registry:   kitregistry.Normalize("docker.io"),
			Repository: "library/" + repository,
			Tag:        tag,
		}
	case strings.Contains(parts[0], ".") || strings.Contains(parts[0], ":"):
		repository, tag := splitTag(strings.Join(parts[1:], "/"))
		return &ImageParts{
			Registry:   kitregistry.Normalize(parts[0]),
			Repository: repository,
			Tag:        tag,
		}
	default:
		repository, tag := splitTag(imageRef)
		return &ImageParts{
			Registry:   kitregistry.Normalize("docker.io"),
			Repository: repository,
			Tag:        tag,
		}
	}
}

func (s *ImageUpdateService) getImageRefsByID(ctx context.Context, imageID string) ([]string, error) {
	imageID = strings.TrimPrefix(imageID, "sha256:")
	inspect, err := s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ImageInspectResult, error) {
		return dockerClient.ImageInspect(ctx, imageID)
	})
	if err == nil {
		// A container's tag policy can belong to any alias, not just Docker's first tag.
		tagged, pinned := imageref.SplitRepositoryReferences(inspect.RepoTags, nil)
		tagged = slices.DeleteFunc(tagged, func(tag string) bool { return tag == "" || tag == "<none>:<none>" })
		if len(tagged) > 1 {
			usage, usageErr := s.loadImageUsage(ctx)
			if usageErr != nil {
				slog.WarnContext(ctx, "failed to load image usage; checking every tag of the image", "imageId", imageID, "error", usageErr)
			}
			_, startedByID := usage.byImageID[inspect.ID]
			used := slices.DeleteFunc(slices.Clone(tagged), func(tag string) bool {
				_, inUse := usage.byRef[refs.NormalizeImageUpdateRef(tag)]
				return !inUse
			})
			if len(used) > 0 && !startedByID && !usage.incomplete {
				return used, nil
			}
		}
		if len(tagged) > 0 {
			return tagged, nil
		}
		if len(pinned) > 0 {
			return pinned[:1], nil
		}
		if repo, found := imageref.RepoDigestRepository(inspect.RepoDigests); found {
			return []string{repo + ":latest"}, nil
		}
	}

	// Pruned images: look up the reference from containers started from this image ID.
	if containers, listErr := s.dockerService.ListContainers(ctx, false); listErr == nil {
		var tagged []string
		for _, c := range containers {
			if c.ImageID != "sha256:"+imageID && c.ImageID != imageID {
				continue
			}
			if c.Image != "" && !strings.HasPrefix(c.Image, "sha256:") && !strings.Contains(c.Image, "@sha256:") {
				tagged = append(tagged, c.Image)
			}
		}
		if len(tagged) > 0 {
			return kit.Unique(tagged), nil
		}
	}

	return nil, common.Classify(common.ErrNotFound, fmt.Errorf("image not found: no local image or running container found for %s", imageID))
}

func startedByImageID(configured, imageID string) bool {
	return configured == "" || refs.IsImageIDLikeReference(configured) ||
		len(configured) >= shortImageIDLength && strings.HasPrefix(strings.TrimPrefix(imageID, "sha256:"), configured)
}

func (s *ImageUpdateService) configuredImages(ctx context.Context, containers []mobyContainer.Summary) map[string]string {
	configured := make(map[string]string, len(containers))
	for _, summary := range containers {
		configured[summary.ID] = strings.TrimSpace(summary.Image)
		if !refs.IsImageIDLikeReference(summary.Image) {
			continue
		}
		configured[summary.ID], _ = s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (string, error) {
			return imageref.ConfiguredImage(ctx, dockerClient, summary), nil
		})
	}
	return configured
}

func (s *ImageUpdateService) loadImageUsage(ctx context.Context) (imageUsage, error) {
	containers, err := s.dockerService.ListContainers(ctx, false)
	if err != nil {
		return imageUsage{}, fmt.Errorf("list containers for update-check eligibility: %w", err)
	}
	projectRefs, projectsErr := s.db.ListProjectImageRefs(ctx, nil)
	buildRefs, buildsErr := s.db.ListProjectBuildImageRefs(ctx)
	configuredImages := s.configuredImages(ctx, containers)
	services, servicesErr := s.dockerService.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ServiceListResult, error) {
		listed, listErr := dockerClient.ServiceList(ctx, mobyClient.ServiceListOptions{})
		if listErr == nil || errdefs.IsNotFound(listErr) {
			return listed, nil
		}
		if info, infoErr := dockerClient.Info(ctx, mobyClient.InfoOptions{}); infoErr == nil && !info.Info.Swarm.ControlAvailable {
			return listed, nil
		}
		return listed, listErr
	})
	usageErr := errors.Join(projectsErr, buildsErr, servicesErr)
	if usageErr != nil {
		slog.WarnContext(ctx, "failed to load projects or Swarm services; image names without a known user stay monitored", "error", usageErr)
	}

	usage := imageUsage{
		byRef:       map[string]bool{},
		byImageID:   map[string]bool{},
		byContainer: make(map[string]bool, len(containers)),
		configured:  configuredImages,
		pinnedIDs:   map[string]bool{},
		unused:      map[string]bool{},
		containers:  containers,
		incomplete:  usageErr != nil,
	}
	for _, summary := range containers {
		eligible := !imageref.IsUpdateCheckDisabled(summary.Labels)
		usage.byContainer[summary.ID] = eligible
		configured := usage.configured[summary.ID]
		pinned := refs.IsDigestPinnedReference(configured)
		name := refs.NormalizeImageUpdateRef(configured)
		if pinned {
			usage.pinnedIDs[summary.ImageID] = true
			name = refs.NormalizeImageUpdateRef(swarm.TagOnlyImage(configured))
		}
		switch {
		case startedByImageID(configured, summary.ImageID), name == "" && !pinned:
			usage.byImageID[summary.ImageID] = usage.byImageID[summary.ImageID] || eligible
		case name != "":
			usage.byRef[name] = usage.byRef[name] || eligible
		}
	}
	pinnedDigests := map[string]bool{}
	for _, service := range services.Items {
		spec := kit.FromPtr(service.Spec.TaskTemplate.ContainerSpec)
		_, pinned, _ := strings.Cut(spec.Image, "@")
		pinnedDigests[pinned] = true
		if name := refs.NormalizeImageUpdateRef(swarm.TagOnlyImage(spec.Image)); name != "" {
			usage.byRef[name] = usage.byRef[name] || !imageref.IsUpdateCheckDisabled(spec.Labels)
		}
	}
	for _, raw := range slices.Concat(projectRefs, buildRefs) {
		for _, imageRef := range imageref.ParseImageRefsJSON(raw) {
			_, pinned, _ := strings.Cut(imageRef, "@")
			pinnedDigests[pinned] = true
			name := refs.NormalizeImageUpdateRef(swarm.TagOnlyImage(imageRef))
			if _, used := usage.byRef[name]; !used && name != "" {
				usage.byRef[name] = true
			}
		}
	}
	if !s.settingsService.GetBoolSetting(ctx, "checkUnusedImages") {
		return usage, nil
	}
	images, err := s.dockerService.ListImages(ctx)
	if err != nil {
		return imageUsage{}, fmt.Errorf("list images for update-check eligibility: %w", err)
	}
	for _, image := range images {
		usage.unused[image.ID] = !slices.ContainsFunc(containers, func(summary mobyContainer.Summary) bool {
			return summary.ImageID == image.ID
		}) && !slices.ContainsFunc(image.RepoTags, func(repoTag string) bool {
			_, used := usage.byRef[refs.NormalizeImageUpdateRef(repoTag)]
			return used
		}) && !slices.ContainsFunc(image.RepoDigests, func(repoDigest string) bool {
			_, pinned, _ := strings.Cut(repoDigest, "@")
			return pinnedDigests[pinned]
		})
	}
	return usage, nil
}

func (u imageUsage) imageEligible(imageID, normalizedRef string) bool {
	eligibleByID, usedByID := u.byImageID[imageID]
	eligibleRef, usedByRef := u.byRef[normalizedRef]
	return eligibleByID || eligibleRef || u.unused[imageID] || u.incomplete && !usedByID && !usedByRef
}

func (u imageUsage) imageUsed(imageID, normalizedRef string) bool {
	_, usedByID := u.byImageID[imageID]
	_, usedByRef := u.byRef[normalizedRef]
	return usedByID || usedByRef || u.unused[imageID] || u.incomplete
}

func (s *ImageUpdateService) monitoredImageRefs(ctx context.Context, usage imageUsage) ([]string, error) {
	images, err := s.dockerService.ListImages(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list Docker images: %w", err)
	}

	seen := make(map[string]struct{})
	monitored := make([]string, 0)

	// Equivalent spellings share one candidate; digest-pinned refs dedupe on their own spelling.
	addCandidate := func(imageRef string) {
		key := cmp.Or(refs.NormalizeImageUpdateRef(imageRef), imageRef)
		if _, exists := seen[key]; !exists {
			seen[key] = struct{}{}
			monitored = append(monitored, imageRef)
		}
	}

	checkedImages := make(map[string]bool)
	for _, summary := range images {
		for _, imageRef := range summary.RepoTags {
			if imageRef == "<none>:<none>" || refs.IsDigestPinnedReference(imageRef) || !usage.imageEligible(summary.ID, refs.NormalizeImageUpdateRef(imageRef)) {
				continue
			}
			checkedImages[summary.ID] = true
			addCandidate(imageRef)
		}
	}

	// Containers may run images whose tag is gone locally.
	for _, summary := range usage.containers {
		configured := usage.configured[summary.ID]
		if !usage.byContainer[summary.ID] || startedByImageID(configured, summary.ImageID) ||
			refs.IsDigestPinnedReference(configured) && checkedImages[summary.ImageID] {
			continue
		}
		addCandidate(configured)
	}
	return monitored, nil
}

func (s *ImageUpdateService) inspectLocalImageSnapshot(ctx context.Context, imageRef string, composeBuildRefs map[string]struct{}) (*localImageSnapshot, error) {
	if common.HasDotSegment(imageRef) {
		return nil, common.ErrDotSegmentReference
	}
	inspectResponse, err := s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ImageInspectResult, error) {
		return dockerClient.ImageInspect(ctx, imageRef)
	})
	if err != nil {
		return nil, fmt.Errorf("failed to inspect image: %w", err)
	}

	var allDigests []string
	for _, repoDigest := range inspectResponse.RepoDigests {
		if digestValue, ok := digest.FromReferenceSuffix(repoDigest); ok {
			allDigests = append(allDigests, digestValue)
		}
	}
	repositoryDigests := imageref.RepositoryDigests(inspectResponse.RepoDigests, imageRef)

	repo, tag := extractRepoAndTagFromImage(inspectResponse.InspectResponse, s.parseImageReference(imageRef))
	created, createdErr := time.Parse(time.RFC3339Nano, inspectResponse.Created)
	if createdErr != nil {
		slog.DebugContext(ctx, "Local image has no valid created timestamp", "imageRef", imageRef, "error", createdErr)
	}

	if inspectResponse.ID != "" {
		s.releaseLinks.Set(cache.Entry[string, string]{
			Key:   inspectResponse.ID,
			Value: releasenotes.ReleaseLinkFromLabels(kit.FromPtr(inspectResponse.Config).Labels),
		})
	}

	return &localImageSnapshot{
		ImageID:           inspectResponse.ID,
		Repository:        repo,
		Tag:               tag,
		PrimaryDigest:     slices.Concat(repositoryDigests, allDigests, []string{inspectResponse.ID})[0],
		AllDigests:        kit.Ternary(len(allDigests) > 0, allDigests, []string{inspectResponse.ID}),
		RepositoryDigests: repositoryDigests,
		RepoTags:          inspectResponse.RepoTags,
		Labels:            kit.FromPtr(inspectResponse.Config).Labels,
		IsLocalBuild:      imageref.IsLocalImage(inspectResponse.InspectResponse) || isLocalBuildImageRef(imageRef, composeBuildRefs),
		Version:           strings.TrimSpace(kit.FromPtr(inspectResponse.Config).Labels[registryInternal.OCIImageVersionLabel]),
		Created:           created,
		Platform: v1.Platform{
			OS:           inspectResponse.Os,
			Architecture: inspectResponse.Architecture,
			Variant:      inspectResponse.Variant,
		},
	}, nil
}

func (s *ImageUpdateService) CheckImageUpdateByID(ctx context.Context, imageID string) (*types.ImageUpdateResponse, error) {
	imageRefs, err := s.getImageRefsByID(ctx, imageID)
	if err != nil {
		if logErr := s.eventService.LogResourceEvent(ctx, eventInternal.ResourceEvent{
			Type:          eventInternal.EventTypeImageScan,
			ResourceType:  "image",
			ResourceID:    imageID,
			UserID:        types.SystemUser.ID,
			Username:      types.SystemUser.Username,
			EnvironmentID: "0",
			Metadata: database.JSON{
				"action":  "check_update_by_id",
				"imageID": imageID,
				"error":   err.Error(),
			},
		}); logErr != nil {
			slog.WarnContext(ctx, "Failed to log image update check by ID error event", "imageId", imageID, "error", logErr.Error())
		}
		return nil, fmt.Errorf("failed to get image reference: %w", err)
	}
	if len(imageRefs) > 1 {
		results, checkErr := s.CheckImages(ctx, types.ImageUpdateCheckRequest{ImageRefs: imageRefs}, nil)
		if checkErr != nil {
			return nil, checkErr
		}
		var selected *types.ImageUpdateResponse
		for _, ref := range imageRefs {
			result := results[ref]
			if result == nil {
				continue
			}
			if result.HasUpdate && result.UpdateType == UpdateTypeTag {
				return result, nil
			}
			if selected == nil || result.HasUpdate || (!selected.HasUpdate && (result.Error != "" || result.Skipped)) {
				selected = result
			}
		}
		if selected == nil {
			return nil, errors.New("image update check returned no results")
		}
		return selected, nil
	}
	imageRef := imageRefs[0]
	result, err := s.CheckImageUpdate(ctx, imageRef)
	if err != nil {
		return nil, err
	}
	if len(result.ContainerUpdates) == 0 {
		saveErr := func() error {
			dockerImage, inspectErr := s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ImageInspectResult, error) {
				return dockerClient.ImageInspect(ctx, imageID)
			})
			if inspectErr != nil {
				return fmt.Errorf("failed to inspect image: %w", inspectErr)
			}
			tagged, _ := imageref.SplitRepositoryReferences(dockerImage.RepoTags, nil)
			if slices.ContainsFunc(tagged, func(tag string) bool { return tag != "" && tag != "<none>:<none>" }) {
				return nil
			}
			repo, tag := extractRepoAndTagFromImage(dockerImage.InspectResponse, s.parseImageReference(imageRef))
			return s.saveUpdateResult(ctx, dockerImage.ID, repo, tag, result)
		}()
		if saveErr != nil {
			slog.WarnContext(ctx, "Failed to save update result by ID", "imageId", imageID, "error", saveErr.Error())
		}
	}
	return result, nil
}

func (s *ImageUpdateService) saveUpdateResultWithSnapshot(ctx context.Context, imageRef string, result *types.ImageUpdateResponse, snapshot *localImageSnapshot) error {
	parts := s.parseImageReference(imageRef)
	if parts == nil {
		return errors.New("invalid image reference")
	}
	repository := func() string {
		repositoryPath := strings.TrimSpace(parts.Repository)
		if parts.Registry == "docker.io" && repositoryPath != "" && !strings.Contains(repositoryPath, "/") {
			repositoryPath = "library/" + repositoryPath
		}
		if strings.TrimSpace(parts.Registry) == "" {
			return repositoryPath
		}
		return fmt.Sprintf("%s/%s", strings.TrimSpace(parts.Registry), repositoryPath)
	}()
	syntheticID := fmt.Sprintf("ref::%s@%s", strings.ToLower(strings.TrimSpace(repository)), strings.TrimSpace(parts.Tag))

	local, err := func() (*localImageSnapshot, error) {
		if kit.FromPtr(snapshot).ImageID != "" {
			return snapshot, nil
		}
		if common.HasDotSegment(imageRef) {
			return nil, common.ErrDotSegmentReference
		}
		inspectResponse, inspectErr := s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ImageInspectResult, error) {
			return dockerClient.ImageInspect(ctx, imageRef)
		})
		if inspectErr != nil {
			return nil, inspectErr
		}
		repo, tag := extractRepoAndTagFromImage(inspectResponse.InspectResponse, parts)
		if inspectResponse.ID != "" {
			s.releaseLinks.Set(cache.Entry[string, string]{
				Key:   inspectResponse.ID,
				Value: releasenotes.ReleaseLinkFromLabels(kit.FromPtr(inspectResponse.Config).Labels),
			})
		}
		return &localImageSnapshot{
			ImageID:    inspectResponse.ID,
			Repository: repo,
			Tag:        tag,
			RepoTags:   inspectResponse.RepoTags,
		}, nil
	}()
	if err != nil {
		slog.DebugContext(ctx, "Saving image update result with synthetic ref ID",
			"imageRef", imageRef,
			"error", err.Error(),
			"repository", repository,
			"tag", parts.Tag,
			"syntheticId", syntheticID)
		// Persist registry results under a ref-scoped record so pruned images keep their update status.
		return s.saveUpdateResult(ctx, syntheticID, repository, parts.Tag, result)
	}

	checked := refs.NormalizeImageUpdateRef(imageRef)
	realTags := make([]string, 0, len(local.RepoTags))
	for _, repoTag := range local.RepoTags {
		if !refs.IsDigestPinnedReference(repoTag) {
			realTags = append(realTags, refs.NormalizeImageUpdateRef(repoTag))
		}
	}
	tagID := fmt.Sprintf("tag::%s::%s@%s", local.ImageID, strings.ToLower(strings.TrimSpace(repository)), strings.TrimSpace(parts.Tag))
	return s.inSaveTx(ctx, func(tx *database.Queries) error {
		stored, lockErr := lockImageUpdates(ctx, tx, local.ImageID, tagID)
		if lockErr != nil {
			return lockErr
		}
		primary := database.ImageUpdate{ID: local.ImageID, Repository: local.Repository, Tag: local.Tag}
		if row, found := stored[local.ImageID]; found && slices.Contains(realTags, refs.NormalizeImageUpdateRef(row.Repository+":"+row.Tag)) {
			primary = database.ImageUpdate{ID: local.ImageID, Repository: row.Repository, Tag: row.Tag}
		}
		if slices.Contains(realTags, checked) && refs.NormalizeImageUpdateRef(primary.Repository+":"+primary.Tag) != checked {
			return storeUpdateResult(ctx, tx, stored, database.ImageUpdate{
				ID:         tagID,
				Repository: repository,
				Tag:        parts.Tag,
				ImageID:    local.ImageID,
			}, result)
		}
		if saveErr := storeUpdateResult(ctx, tx, stored, primary, result); saveErr != nil {
			return saveErr
		}
		if _, found := stored[tagID]; !found {
			return nil
		}
		return tx.DeleteImageUpdate(ctx, tagID)
	})
}

// extractRepoAndTagFromImage reads the image's first usable tag; an untagged image uses fallback's tag when set.
func extractRepoAndTagFromImage(dockerImage mobyImage.InspectResponse, fallback *ImageParts) (repo, tag string) {
	untagged := cmp.Or(strings.TrimSpace(kit.FromPtr(fallback).Tag), "<none>")
	primary := max(slices.IndexFunc(dockerImage.RepoTags, func(repoTag string) bool {
		return repoTag != "<none>:<none>" && !refs.IsDigestPinnedReference(repoTag)
	}), 0)
	if len(dockerImage.RepoTags) > 0 && dockerImage.RepoTags[primary] != "<none>:<none>" {
		if named, err := reference.ParseNormalizedNamed(dockerImage.RepoTags[primary]); err == nil {
			if tagged, ok := named.(reference.NamedTagged); ok {
				return reference.FamiliarName(named), tagged.Tag()
			}
			return reference.FamiliarName(named), "latest"
		}

		parts := strings.SplitN(dockerImage.RepoTags[primary], ":", 2)
		if len(parts) > 1 {
			return parts[0], parts[1]
		}
		return parts[0], "latest"
	}

	if repoCandidate, found := imageref.RepoDigestRepository(dockerImage.RepoDigests); found {
		return repoCandidate, untagged
	}

	return "<none>", untagged
}

func lockImageUpdates(ctx context.Context, tx *database.Queries, ids ...string) (map[string]database.ImageUpdate, error) {
	rows, err := tx.LockImageUpdates(ctx, ids)
	if err != nil {
		return nil, err
	}
	stored := make(map[string]database.ImageUpdate, len(rows))
	for _, row := range rows {
		stored[row.ID] = row
	}
	return stored, nil
}

func (s *ImageUpdateService) inSaveTx(ctx context.Context, save func(*database.Queries) error) error {
	for attempt := 1; ; attempt++ {
		err := s.db.InTx(ctx, func(tx *database.Queries) error {
			if lockErr := s.ShareSkips(ctx, tx); lockErr != nil {
				return lockErr
			}
			return save(tx)
		})
		if errors.Is(err, errImageUpdateCreated) && attempt < imageUpdateSaveAttempts {
			continue
		}
		if err == nil {
			s.publishImageUpdateChange(ctx)
		}
		return err
	}
}

func ApplySkip(ctx context.Context, tx *database.Queries, record database.ImageUpdate) (hasUpdate, skipped bool, err error) {
	if !record.HasUpdate && !record.Skipped {
		return false, false, nil
	}
	skipped, err = tx.IsImageUpdateSkipped(ctx, database.IsImageUpdateSkippedParams{
		ImageRef: refs.NormalizeImageUpdateRef(record.Repository + ":" + record.Tag),
		Target:   kit.FromPtr(kit.Ternary(record.IsDigestUpdate(), record.LatestDigest, record.LatestVersion)),
	})
	if err != nil {
		return false, false, fmt.Errorf("query skipped image updates: %w", err)
	}
	return !skipped, skipped, nil
}

func SkippedImageRefs(ctx context.Context, queries *database.Queries, includeTags bool) (map[string]bool, error) {
	records, err := queries.ListPendingAndSkippedImages(ctx)
	if err != nil {
		return nil, fmt.Errorf("query skipped image updates: %w", err)
	}
	pending, skipped := map[string]bool{}, map[string]bool{}
	for _, record := range records {
		if !record.Skipped {
			pending[record.UpdateType+" "+refs.NormalizeImageUpdateRef(record.Repository+":"+record.Tag)] = true
		}
	}
	for _, record := range records {
		ref := refs.NormalizeImageUpdateRef(record.Repository + ":" + record.Tag)
		if includeTags && pending[UpdateTypeTag+" "+ref] || !includeTags && record.UpdateType == UpdateTypeTag {
			continue
		}
		if record.Skipped && !pending[record.UpdateType+" "+ref] {
			skipped[ref] = true
		}
	}
	return skipped, nil
}

func storeUpdateResult(ctx context.Context, tx *database.Queries, stored map[string]database.ImageUpdate, target database.ImageUpdate, result *types.ImageUpdateResponse) error {
	existing := stored[target.ID]
	name := refs.NormalizeImageUpdateRef(target.Repository + ":" + target.Tag)
	if refs.NormalizeImageUpdateRef(existing.Repository+":"+existing.Tag) != name {
		for _, row := range stored {
			if refs.NormalizeImageUpdateRef(row.Repository+":"+row.Tag) == name {
				existing = row
			}
		}
	}
	hasExisting := existing.ID != ""

	// A registry rate limit is transient, so keep the previous good result.
	if existing.ID == target.ID &&
		strings.TrimSpace(result.Error) != "" &&
		registry.IsRateLimitErrorString(result.Error) &&
		strings.TrimSpace(kit.FromPtr(existing.LastError)) == "" {
		slog.DebugContext(ctx, "Preserving previous image update result; check hit a registry rate limit",
			"imageId", target.ID, "repository", target.Repository, "tag", target.Tag, "error", result.Error)
		return nil
	}

	hasUpdate, skipped, skippedErr := ApplySkip(ctx, tx, database.ImageUpdate{
		Repository:    target.Repository,
		Tag:           target.Tag,
		HasUpdate:     result.HasUpdate,
		UpdateType:    result.UpdateType,
		LatestVersion: &result.LatestVersion,
		LatestDigest:  &result.LatestDigest,
		Skipped:       result.Skipped,
	})
	if skippedErr != nil {
		return skippedErr
	}
	result.HasUpdate, result.Skipped = hasUpdate, skipped

	sameDigest := hasExisting && result.LatestDigest != "" && kit.FromPtr(existing.LatestDigest) == result.LatestDigest
	sameLatest := kit.FromPtr(existing.LatestDigest) == result.LatestDigest &&
		(result.UpdateType == UpdateTypeDigest || kit.FromPtr(existing.LatestVersion) == result.LatestVersion)
	// A failed check keeps its pending target so transient errors do not restart the auto-update delay.
	failed := !result.HasUpdate && strings.TrimSpace(result.Error) != "" && (existing.LatestSeenAt != nil || existing.Skipped)
	carried := kit.Ternary(failed || sameDigest, existing, database.ImageUpdate{})
	blocked := kit.Ternary(hasExisting && (failed || result.HasUpdate && sameLatest), existing, database.ImageUpdate{})
	sameCarriedDigest := carried.ID != "" && (result.LatestDigest == "" || kit.FromPtr(carried.LatestDigest) == result.LatestDigest)
	now := time.Now().UTC()

	// Reset notification_sent only when the update state changed; latest_seen_at keeps the first-seen time.
	record := database.ImageUpdate{ //exhaustruct:enforce
		ID:         target.ID,
		Repository: target.Repository,
		Tag:        target.Tag,
		HasUpdate:  result.HasUpdate || strings.TrimSpace(result.Error) != "" && carried.HasUpdate,
		UpdateType: cmp.Or(kit.Ternary(failed, existing.UpdateType, ""), result.UpdateType),
		CurrentVersion: cmp.Or(
			result.CurrentVersion,
			carried.CurrentVersion,
			target.Tag,
		),
		LatestVersion: cmp.Or(
			kit.NonZeroPtr(result.LatestVersion),
			kit.Ternary(sameCarriedDigest, carried.LatestVersion, nil),
		),
		CurrentDigest:  kit.NonZeroPtr(result.CurrentDigest),
		LatestDigest:   cmp.Or(kit.NonZeroPtr(result.LatestDigest), carried.LatestDigest),
		CheckTime:      result.CheckTime.UTC(),
		ResponseTimeMs: result.ResponseTimeMs,
		LastError:      kit.NonZeroPtr(result.Error),
		CreatedAt:      kit.Ternary(hasExisting, existing.CreatedAt, now),
		UpdatedAt:      &now,
		AuthMethod:     kit.NonZeroPtr(result.AuthMethod),
		AuthUsername:   kit.NonZeroPtr(result.AuthUsername),
		AuthRegistry:   kit.NonZeroPtr(result.AuthRegistry),
		UsedCredential: result.UsedCredential,
		NotificationSent: existing.NotificationSent &&
			(failed || existing.HasUpdate == result.HasUpdate && (!result.HasUpdate || sameLatest)),
		ContainerID: target.ContainerID,
		ImageID:     target.ImageID,
		ProjectID:   "",
		ServiceName: "",
		PolicyKey:   target.PolicyKey,
		LatestSeenAt: func() *time.Time {
			switch {
			case failed:
				return existing.LatestSeenAt
			case !result.HasUpdate:
				return nil
			case sameLatest:
				return cmp.Or(existing.LatestSeenAt, new(result.CheckTime.UTC()))
			}
			return new(result.CheckTime.UTC())
		}(),
		CurrentCreated: cmp.Or(result.CurrentCreated, carried.CurrentCreated),
		LatestCreated:  cmp.Or(result.LatestCreated, kit.Ternary(sameCarriedDigest, carried.LatestCreated, nil)),
		BlockedReason:  blocked.BlockedReason,
		BlockedPolicy:  blocked.BlockedPolicy,
		Skipped:        result.Skipped || failed && existing.Skipped,
	}
	if _, found := stored[target.ID]; found {
		if err := tx.SaveImageUpdate(ctx, database.SaveImageUpdateParams(record)); err != nil {
			return err
		}
	} else {
		created, err := tx.CreateImageUpdate(ctx, database.CreateImageUpdateParams(record))
		if err != nil {
			return err
		}
		if created == 0 {
			return errImageUpdateCreated
		}
	}
	*result = types.ImageUpdateResponse{ //exhaustruct:enforce
		ImageUpdate:      result.ImageUpdate,
		ImageRef:         cmp.Or(result.ImageRef, target.Repository+":"+target.Tag),
		ContainerUpdates: result.ContainerUpdates,
		CheckTime:        result.CheckTime,
		ActivityID:       result.ActivityID,
		UpdateType:       result.UpdateType,
		CurrentVersion:   result.CurrentVersion,
		LatestVersion:    result.LatestVersion,
		CurrentDigest:    result.CurrentDigest,
		LatestDigest:     result.LatestDigest,
		CurrentCreated:   result.CurrentCreated,
		LatestCreated:    result.LatestCreated,
		Error:            result.Error,
		BlockedReason:    kit.Ternary(result.HasUpdate, kit.FromPtr(record.BlockedReason), ""),
		AuthMethod:       result.AuthMethod,
		AuthUsername:     result.AuthUsername,
		AuthRegistry:     result.AuthRegistry,
		ReleaseURL:       result.ReleaseURL,
		ResponseTimeMs:   result.ResponseTimeMs,
		HasUpdate:        result.HasUpdate,
		Blocked:          result.HasUpdate && kit.FromPtr(record.BlockedReason) != "",
		Skipped:          result.Skipped,
		UsedCredential:   result.UsedCredential,
	}
	return nil
}

func (s *ImageUpdateService) saveUpdateResult(ctx context.Context, id, repo, tag string, result *types.ImageUpdateResponse) error {
	return s.inSaveTx(ctx, func(tx *database.Queries) error {
		stored, err := lockImageUpdates(ctx, tx, id)
		if err != nil {
			return err
		}
		return storeUpdateResult(ctx, tx, stored, database.ImageUpdate{ID: id, Repository: repo, Tag: tag}, result)
	})
}

func (s *ImageUpdateService) RecordSourceUpdate(ctx context.Context, imageRef string, image mobyClient.ImageInspectResult, check buildInternal.SourceCheck) {
	repo, tag := extractRepoAndTagFromImage(image.InspectResponse, s.parseImageReference(imageRef))
	if err := s.saveUpdateResultWithSnapshot(ctx, imageRef, &types.ImageUpdateResponse{
		UpdateType:     UpdateTypeSource,
		CurrentVersion: check.Current,
		LatestVersion:  check.Latest,
		HasUpdate:      check.HasUpdate,
		CheckTime:      time.Now().UTC(),
	}, &localImageSnapshot{
		ImageID:    image.ID,
		Repository: repo,
		Tag:        tag,
		RepoTags:   image.RepoTags,
	}); err != nil {
		slog.WarnContext(ctx, "failed to save source image update state", "imageRef", imageRef, "error", err)
	}
}

func (s *ImageUpdateService) MarkImageRefUpToDateAfterPull(ctx context.Context, imageRef string) error {
	snapshot, err := s.inspectLocalImageSnapshot(ctx, imageRef, nil)
	if err != nil {
		return fmt.Errorf("inspect pulled image: %w", err)
	}

	checkTime := time.Now().UTC()
	_, tag, repositoryCandidates, hasLookup := imageref.ParseUpdateLookup(imageRef)
	repositories := slices.Collect(maps.Keys(repositoryCandidates))
	// projectChecks are the digest previews this pull satisfies; previews without a digest result wait for the next check.
	projectChecks, confirmedDigest, err := func() ([]database.ImageUpdate, string, error) {
		if len(repositoryCandidates) == 0 || len(snapshot.RepositoryDigests) == 0 {
			return nil, "", nil
		}
		records, findErr := s.db.ListProjectDigestChecks(ctx, database.ListProjectDigestChecksParams{Tag: tag, Repositories: repositories})
		if findErr != nil {
			return nil, "", fmt.Errorf("load project update checks after pull: %w", findErr)
		}
		digestMismatch := func(record database.ImageUpdate) bool {
			return kit.FromPtr(record.LatestDigest) != "" && !slices.Contains(snapshot.RepositoryDigests, kit.FromPtr(record.LatestDigest))
		}
		if !slices.ContainsFunc(records, digestMismatch) {
			return records, "", nil
		}

		// Confirm a moved tag without the digest cache; a registry failure leaves differing previews untouched.
		registryCtx, cancel := context.WithTimeout(ctx, timeouts.GetDuration(s.settingsService.GetSettingsConfig().RegistryTimeout.AsInt(), timeouts.DefaultRegistry))
		defer cancel()
		latest, inspectErr := s.registryService.InspectImageDigest(registryCtx, imageRef, nil)
		if inspectErr != nil {
			slog.WarnContext(ctx, "Failed to verify pulled image against project previews", "imageRef", imageRef, "error", inspectErr.Error())
		} else if slices.Contains(snapshot.RepositoryDigests, kit.FromPtr(latest).Digest) {
			return records, latest.Digest, nil
		}
		return slices.DeleteFunc(records, digestMismatch), "", nil
	}()
	if err != nil {
		return err
	}
	return s.inSaveTx(ctx, func(tx *database.Queries) error {
		stored, lockErr := lockImageUpdates(ctx, tx, snapshot.ImageID)
		if lockErr != nil {
			return fmt.Errorf("lock pulled image update state: %w", lockErr)
		}
		if hasLookup && len(repositories) > 0 {
			// Only clear synthetic ref:: records; clearing sha256 records marks old-image containers up to date (#2453).
			if clearErr := tx.ClearPulledImageUpdates(ctx, database.ClearPulledImageUpdatesParams{
				Tag:          tag,
				Repositories: repositories,
				UpdatedAt:    &checkTime,
			}); clearErr != nil {
				return fmt.Errorf("clear stale image updates: %w", clearErr)
			}
		}
		for _, record := range projectChecks {
			// Record the local digest the preview targeted when the pull carries it.
			pulledDigest := kit.Ternary(
				confirmedDigest == "" && slices.Contains(snapshot.RepositoryDigests, kit.FromPtr(record.LatestDigest)),
				kit.FromPtr(record.LatestDigest),
				cmp.Or(confirmedDigest, snapshot.RepositoryDigests[0]),
			)
			// Preserve any preview replaced while the registry lookup was in flight.
			if refreshErr := tx.SetProjectCheckPulled(ctx, database.SetProjectCheckPulledParams{
				ID:          record.ID,
				CheckedTime: record.CheckTime,
				Version:     cmp.Or(snapshot.Version, tag),
				Digest:      &pulledDigest,
				Created:     kit.NonZeroPtr(snapshot.Created),
				CheckTime:   checkTime,
				UpdatedAt:   &checkTime,
			}); refreshErr != nil {
				return fmt.Errorf("refresh project update checks: %w", refreshErr)
			}
		}

		if saveErr := storeUpdateResult(ctx, tx, stored, database.ImageUpdate{
			ID:         snapshot.ImageID,
			Repository: snapshot.Repository,
			Tag:        snapshot.Tag,
		}, &types.ImageUpdateResponse{
			UpdateType:     UpdateTypeDigest,
			CurrentVersion: cmp.Or(snapshot.Version, snapshot.Tag),
			LatestVersion:  cmp.Or(snapshot.Version, snapshot.Tag),
			CurrentDigest:  snapshot.PrimaryDigest,
			LatestDigest:   snapshot.PrimaryDigest,
			CurrentCreated: kit.NonZeroPtr(snapshot.Created),
			LatestCreated:  kit.NonZeroPtr(snapshot.Created),
			CheckTime:      checkTime,
		}); saveErr != nil {
			return fmt.Errorf("save pulled image update state: %w", saveErr)
		}
		return nil
	})
}

func (s *ImageUpdateService) MarkImageRefBlocked(ctx context.Context, imageRef string, block UpdateBlock) error {
	_, tag, repositoryCandidates, ok := imageref.ParseUpdateLookup(imageRef)
	if !ok || len(repositoryCandidates) == 0 {
		return fmt.Errorf("invalid image reference %q", imageRef)
	}
	if err := s.db.BlockImageUpdates(ctx, database.BlockImageUpdatesParams{
		Repositories:  slices.Collect(maps.Keys(repositoryCandidates)),
		Tag:           tag,
		Digest:        &block.Digest,
		BlockedReason: &block.Reason,
		BlockedPolicy: &block.Policy,
		UpdatedAt:     new(time.Now().UTC()),
	}); err != nil {
		return fmt.Errorf("mark image updates blocked: %w", err)
	}
	s.publishImageUpdateChange(ctx)
	return nil
}

func (s *ImageUpdateService) ShareSkips(ctx context.Context, tx *database.Queries) error {
	if s.db.Provider != "postgres" {
		return nil
	}
	if err := tx.ShareImageUpdateSkips(ctx); err != nil {
		return fmt.Errorf("lock skipped image updates: %w", err)
	}
	return nil
}

func (s *ImageUpdateService) SkipImageUpdate(ctx context.Context, request types.ImageUpdateSkipRequest) error {
	_, tag, repositoryCandidates, ok := imageref.ParseUpdateLookup(request.ImageRef)
	if !ok {
		return common.Classify(common.ErrValidation, fmt.Errorf("invalid image reference %q", request.ImageRef))
	}
	imageRef := refs.NormalizeImageUpdateRef(request.ImageRef)
	if err := s.db.InTx(ctx, func(tx *database.Queries) error {
		if s.db.Provider == "postgres" {
			if err := tx.LockImageUpdateSkips(ctx); err != nil {
				return fmt.Errorf("lock skipped image updates: %w", err)
			}
		}
		if request.Skipped {
			if err := tx.SkipImageUpdate(ctx, database.SkipImageUpdateParams{ImageRef: imageRef, Target: request.Target}); err != nil {
				return fmt.Errorf("skip image update: %w", err)
			}
			if err := tx.MoveOlderImageUpdates(ctx, database.MoveOlderImageUpdatesParams{
				Target:       &request.Target,
				Tag:          tag,
				Repositories: slices.Collect(maps.Keys(repositoryCandidates)),
			}); err != nil {
				return fmt.Errorf("move older image update records: %w", err)
			}
		} else if err := tx.UnskipImageUpdate(ctx, database.UnskipImageUpdateParams{ImageRef: imageRef, Target: request.Target}); err != nil {
			return fmt.Errorf("stop skipping image update: %w", err)
		}
		changed, err := tx.SetImageUpdatesSkipped(ctx, database.SetImageUpdatesSkippedParams{
			Skipped:      request.Skipped,
			Repositories: slices.Collect(maps.Keys(repositoryCandidates)),
			Tag:          tag,
			Target:       request.Target,
			UpdatedAt:    new(time.Now().UTC()),
		})
		if err != nil {
			return fmt.Errorf("update skipped image records: %w", err)
		}
		if request.Skipped && changed == 0 {
			return common.Classify(common.ErrNotFound, fmt.Errorf("%s is not the latest update of %s; check for updates again", request.Target, request.ImageRef))
		}
		return nil
	}); err != nil {
		return err
	}
	s.publishImageUpdateChange(ctx)
	return nil
}

func (s *ImageUpdateService) StoredUpdateByImageID(ctx context.Context, imageID string) (*database.ImageUpdate, bool, error) {
	record, err := s.db.GetImageUpdate(ctx, strings.TrimSpace(imageID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("get stored image update by image id: %w", err)
	}
	return &record, true, nil
}

func (s *ImageUpdateService) MarkUpdatesAsNotified(ctx context.Context, records []database.ImageUpdate) error {
	ids := make(database.IDs, 0, len(records))
	targets := make(database.IDs, 0, len(records))
	for _, record := range records {
		ids = append(ids, record.ID)
		targets = append(targets, record.ID+" "+kit.FromPtr(record.LatestDigest)+kit.Ternary(record.IsDigestUpdate(), "", " "+kit.FromPtr(record.LatestVersion)))
	}
	return s.db.SetImageUpdatesNotified(ctx, database.SetImageUpdatesNotifiedParams{
		Ids:       ids,
		Targets:   targets,
		UpdatedAt: new(time.Now().UTC()),
	})
}

// groupImageRefs groups refs naming the same registry/repo:tag and round-robin interleaves them by registry; digest-pinned and invalid refs stay alone.
func (s *ImageUpdateService) groupImageRefs(imageRefs []string) [][]string {
	type bucket struct {
		groups [][]string
	}
	type groupLoc struct {
		bucket *bucket
		index  int
	}
	var buckets []*bucket
	bucketByRegistry := make(map[string]*bucket)
	locByNormalizedRef := make(map[string]groupLoc)

	addGroup := func(registryKey, imageRef string) *bucket {
		b, ok := bucketByRegistry[registryKey]
		if !ok {
			b = &bucket{}
			bucketByRegistry[registryKey] = b
			buckets = append(buckets, b)
		}
		b.groups = append(b.groups, []string{imageRef})
		return b
	}

	total := 0
	for _, imageRef := range imageRefs {
		parts := s.parseImageReference(imageRef)
		if parts == nil || digestPinnedImageUpdateResult(imageRef, "", 0).IsPresent() {
			addGroup("", imageRef)
			total++
			continue
		}
		normalizedRef := strings.ToLower(fmt.Sprintf("%s/%s:%s", parts.Registry, parts.Repository, parts.Tag))
		if loc, exists := locByNormalizedRef[normalizedRef]; exists {
			loc.bucket.groups[loc.index] = append(loc.bucket.groups[loc.index], imageRef)
			continue
		}
		b := addGroup(strings.ToLower(strings.TrimSpace(parts.Registry)), imageRef)
		locByNormalizedRef[normalizedRef] = groupLoc{bucket: b, index: len(b.groups) - 1}
		total++
	}

	if len(buckets) == 0 {
		return nil
	}
	if len(buckets) == 1 {
		return buckets[0].groups
	}

	interleaved := make([][]string, 0, total)
	for round := 0; len(buckets) > 0; round++ {
		remaining := buckets[:0]
		for _, b := range buckets {
			if round < len(b.groups) {
				interleaved = append(interleaved, b.groups[round])
				if round+1 < len(b.groups) {
					remaining = append(remaining, b)
				}
			}
		}
		buckets = remaining
	}
	return interleaved
}

func (s *ImageUpdateService) checkSingleImageInBatch(
	ctx context.Context,
	externalCreds []types.ContainerRegistryCredential,
	parts *ImageParts,
	composeBuildRefs map[string]struct{},
	activityID string,
	start time.Time,
) (*types.ImageUpdateResponse, *localImageSnapshot, error) {
	imageRef := fmt.Sprintf("%s/%s:%s", parts.Registry, parts.Repository, parts.Tag)
	snapshot, ldErr := s.inspectLocalImageSnapshot(ctx, imageRef, composeBuildRefs)
	if ldErr == nil {
		source, sourceErr := s.buildService.CheckSource(ctx, imageRef, snapshot.Labels)
		if source.Tracked {
			return &types.ImageUpdateResponse{
				UpdateType:     UpdateTypeSource,
				CurrentVersion: source.Current,
				LatestVersion:  source.Latest,
				Error: func() string {
					if sourceErr == nil {
						return ""
					}
					return sourceErr.Error()
				}(),
				CheckTime:      time.Now(),
				ResponseTimeMs: int(time.Since(start).Milliseconds()),
				ActivityID:     kit.NonZeroPtr(strings.TrimSpace(activityID)),
				HasUpdate:      source.HasUpdate,
			}, snapshot, sourceErr
		}
		if sourceErr != nil {
			slog.WarnContext(ctx, "failed to look up the source build of an image", "imageRef", imageRef, "error", sourceErr)
		}
	}
	if ldErr == nil && snapshot.IsLocalBuild {
		return &types.ImageUpdateResponse{
			UpdateType:     UpdateTypeLocal,
			CurrentVersion: snapshot.Tag,
			CurrentDigest:  snapshot.PrimaryDigest,
			CheckTime:      time.Now(),
			ResponseTimeMs: int(time.Since(start).Milliseconds()),
			ActivityID:     kit.NonZeroPtr(strings.TrimSpace(activityID)),
		}, snapshot, nil
	}
	// A missing compose build image has no registry to check.
	if ldErr != nil && errdefs.IsNotFound(ldErr) && isLocalBuildImageRef(imageRef, composeBuildRefs) {
		return &types.ImageUpdateResponse{
			UpdateType:     UpdateTypeLocal,
			CurrentVersion: parts.Tag,
			CheckTime:      time.Now(),
			ResponseTimeMs: int(time.Since(start).Milliseconds()),
			ActivityID:     kit.NonZeroPtr(strings.TrimSpace(activityID)),
		}, nil, nil
	}

	if acquireErr := s.registryLimiter.Acquire(ctx, parts.Registry); acquireErr != nil {
		return &types.ImageUpdateResponse{
			Error:          acquireErr.Error(),
			CheckTime:      time.Now(),
			ResponseTimeMs: int(time.Since(start).Milliseconds()),
			ActivityID:     kit.NonZeroPtr(strings.TrimSpace(activityID)),
		}, nil, acquireErr
	}
	registryCtx, registryCancel := context.WithTimeout(ctx, timeouts.GetDuration(s.settingsService.GetSettingsConfig().RegistryTimeout.AsInt(), timeouts.DefaultRegistry))
	digestResult, digestErr := s.registryService.InspectImageDigest(registryCtx, imageRef, externalCreds)
	registryCancel()
	s.registryLimiter.Release(parts.Registry)
	if digestErr != nil {
		return &types.ImageUpdateResponse{
			Error:          digestErr.Error(),
			CheckTime:      time.Now(),
			ResponseTimeMs: int(time.Since(start).Milliseconds()),
			ActivityID:     kit.NonZeroPtr(strings.TrimSpace(activityID)),
			AuthMethod:     kit.FromPtr(digestResult).AuthMethod,
			AuthUsername:   kit.FromPtr(digestResult).AuthUsername,
			AuthRegistry:   kit.FromPtr(digestResult).AuthRegistry,
			UsedCredential: kit.FromPtr(digestResult).UsedCredential,
		}, nil, digestErr
	}

	if ldErr != nil {
		snapshot, ldErr = s.inspectLocalImageSnapshot(ctx, imageRef, composeBuildRefs)
		if ldErr != nil {
			if errdefs.IsNotFound(ldErr) {
				// Resolved remotely but never pulled locally, so report not-pulled instead of failure or update.
				return &types.ImageUpdateResponse{
					UpdateType:     UpdateTypeNotPulled,
					LatestDigest:   digestResult.Digest,
					CheckTime:      time.Now(),
					ResponseTimeMs: int(time.Since(start).Milliseconds()),
					ActivityID:     kit.NonZeroPtr(strings.TrimSpace(activityID)),
					AuthMethod:     digestResult.AuthMethod,
					AuthUsername:   digestResult.AuthUsername,
					AuthRegistry:   digestResult.AuthRegistry,
					UsedCredential: digestResult.UsedCredential,
				}, nil, nil
			}
			return &types.ImageUpdateResponse{
				Error:          ldErr.Error(),
				CheckTime:      time.Now(),
				ResponseTimeMs: int(time.Since(start).Milliseconds()),
				ActivityID:     kit.NonZeroPtr(strings.TrimSpace(activityID)),
				AuthMethod:     digestResult.AuthMethod,
				AuthUsername:   digestResult.AuthUsername,
				AuthRegistry:   digestResult.AuthRegistry,
				UsedCredential: digestResult.UsedCredential,
			}, nil, ldErr
		}
	}

	// Deliberately index-level: both digests are the tag's index digest, so do not compare platform digests.
	slog.DebugContext(ctx, "digest comparison",
		"imageRef", imageRef,
		"primaryLocalDigest", kit.Ternary(slices.Contains(snapshot.AllDigests, digestResult.Digest), digestResult.Digest, snapshot.PrimaryDigest),
		"allLocalDigests", snapshot.AllDigests,
		"remoteDigest", digestResult.Digest,
		"hasUpdate", !slices.Contains(snapshot.AllDigests, digestResult.Digest))

	latestConfig := func() *v1.ConfigFile {
		if slices.Contains(snapshot.AllDigests, digestResult.Digest) {
			return nil
		}
		if acquireErr := s.registryLimiter.Acquire(ctx, parts.Registry); acquireErr != nil {
			slog.WarnContext(ctx, "Failed to acquire registry slot for image config", "imageRef", imageRef, "digest", digestResult.Digest, "error", acquireErr)
			return nil
		}
		defer s.registryLimiter.Release(parts.Registry)
		configCtx, configCancel := context.WithTimeout(ctx, timeouts.GetDuration(s.settingsService.GetSettingsConfig().RegistryTimeout.AsInt(), timeouts.DefaultRegistry))
		defer configCancel()
		cfg, cfgErr := s.registryService.ImageConfig(configCtx, fmt.Sprintf("%s/%s@%s", parts.Registry, parts.Repository, digestResult.Digest), registryInternal.ImageConfigOptions{
			Platform:    snapshot.Platform,
			Credentials: externalCreds,
		})
		if cfgErr != nil {
			slog.WarnContext(ctx, "Failed to resolve remote image config for update", "imageRef", imageRef, "digest", digestResult.Digest, "error", cfgErr)
		}
		return cfg
	}()

	return &types.ImageUpdateResponse{
		HasUpdate:      !slices.Contains(snapshot.AllDigests, digestResult.Digest),
		UpdateType:     UpdateTypeDigest,
		CurrentVersion: cmp.Or(snapshot.Version, snapshot.Tag),
		LatestVersion:  strings.TrimSpace(kit.FromPtr(latestConfig).Config.Labels[registryInternal.OCIImageVersionLabel]),
		CurrentDigest:  kit.Ternary(slices.Contains(snapshot.AllDigests, digestResult.Digest), digestResult.Digest, snapshot.PrimaryDigest),
		LatestDigest:   digestResult.Digest,
		CurrentCreated: kit.NonZeroPtr(snapshot.Created),
		LatestCreated:  kit.NonZeroPtr(kit.FromPtr(latestConfig).Created.UTC()),
		CheckTime:      time.Now(),
		ResponseTimeMs: int(time.Since(start).Milliseconds()),
		ActivityID:     kit.NonZeroPtr(strings.TrimSpace(activityID)),
		AuthMethod:     digestResult.AuthMethod,
		AuthUsername:   digestResult.AuthUsername,
		AuthRegistry:   digestResult.AuthRegistry,
		UsedCredential: digestResult.UsedCredential,
	}, snapshot, nil
}

func (s *ImageUpdateService) resolveBatchCredentials(input imageCheckInput) []types.ContainerRegistryCredential {
	if input.CredentialsKey == "" {
		return nil
	}
	supplied, ok, _ := s.requestCredentials.Get(input.CredentialsKey)
	if !ok {
		return nil
	}
	return supplied
}

func (s *ImageUpdateService) recordDigestPinnedSkip(ctx context.Context, activityID, imageRef string, result *types.ImageUpdateResponse, progress *int) {
	if progress == nil {
		s.queueActivityMessage(ctx, activityID, types.ActivityMessageLevelInfo, imageRef+" — digest pinned, skipped")
	} else {
		s.appendImageUpdateActivityMessage(ctx, activityID, imageRef+" — digest pinned, skipped", progress, "Skipping image update check")
	}
	if err := s.saveUpdateResultWithSnapshot(ctx, imageRef, result, nil); err != nil {
		slog.WarnContext(ctx, "Failed to save digest-pinned update result", "imageRef", imageRef, "error", err.Error())
	}
}

// RegisterWorkflows defines the image-check workflow; call it before the host starts.
func (s *ImageUpdateService) RegisterWorkflows(engine *flow.Engine) error {
	checkWorkflow, err := engine.Define(flow.Definition{
		Name:        "image-check",
		Version:     4,
		Fingerprint: "abcd647b2da905b6969c610b7156d1d2778f1a05b9ceabdc0f188aef36c67363",
		Concurrency: imageCheckConcurrency,
		Timeout:     timeouts.DefaultImageUpdateScan,
		Activity: activityInternal.StartActivityRequest{
			Type:          types.ActivityTypeImageUpdateCheck,
			Queue:         true,
			ResourceType:  new("images"),
			Step:          "Checking image updates",
			LatestMessage: "Image update check started",
		},
		Labels: map[string]string{
			"prepare":  "Preparing image update check",
			"discover": "Discovering images",
			"check":    "Checking images",
			"tags":     "Checking tag policies",
			"finalize": "Finishing image update check",
		},
		Steps: []workflow.StepSpec{
			workflow.Step("prepare", engine.Handler(s.prepareImageCheck)),
			workflow.Step("discover", engine.Handler(s.discoverImages)),
			workflow.ForEach("check", engine.Handler(s.checkImage),
				workflow.WithItemsFrom("discover"),
				workflow.WithInputFrom("prepare"),
				workflow.WithMaxParallel(imageCheckConcurrency),
				workflow.WithFailurePolicy(workflow.TolerateFailures),
				workflow.WithMaxAttempts(imageCheckAttempts),
				workflow.WithRetryBackoff(imageCheckRetryBackoff, imageCheckRetryBackoffMax),
				workflow.WithAttemptTimeout(2*time.Minute)),
			workflow.Step("tags", engine.Handler(s.checkTagPolicies), workflow.WithInputFrom("discover")),
			workflow.Step("finalize", engine.Handler(s.finalizeImageCheck), workflow.WithInputFrom("discover", "check")),
		},
		// A reported check returns every ref's result, which outgrows the default output limit on large hosts.
		Options: []workflow.Option{workflow.WithMaxOutputSize(4 << 20), workflow.WithMaxJournalSize(16 << 20)},
	})
	if err != nil {
		return err
	}
	s.engine = engine
	s.checkWorkflow = checkWorkflow
	return nil
}

func (s *ImageUpdateService) CheckWorkflow() *flow.Workflow { return s.checkWorkflow }

func (s *ImageUpdateService) RunImageCheck(ctx context.Context, request types.ImageUpdateCheckRequest) (types.SchedulerOutcome, error) {
	return s.engine.Run(ctx, s.checkWorkflow, request, activity.StartRequest{Metadata: database.JSON{"all": request.All}}, nil)
}

func (s *ImageUpdateService) CheckImages(ctx context.Context, request types.ImageUpdateCheckRequest, credentials []types.ContainerRegistryCredential) (types.ImageUpdateBatchResponse, error) {
	if !request.All && len(request.ImageRefs) == 0 {
		return types.ImageUpdateBatchResponse{}, nil
	}
	credentials = slices.DeleteFunc(slices.Clone(credentials), func(credential types.ContainerRegistryCredential) bool {
		return !credential.Enabled || strings.TrimSpace(credential.URL) == "" || strings.TrimSpace(credential.Username) == "" || strings.TrimSpace(credential.Token) == ""
	})
	input := imageCheckInput{
		ImageUpdateCheckRequest: request,
		Report:                  true,
		CredentialsKey:          kit.Ternary(len(credentials) > 0, uuid.NewV7().String(), ""),
	}
	if input.CredentialsKey != "" {
		s.requestCredentials.Set(cache.Entry[string, []types.ContainerRegistryCredential]{
			Key:   input.CredentialsKey,
			Value: credentials,
		})
	}
	var output imageCheckOutput
	outcome, err := s.engine.Run(ctx, s.checkWorkflow, input, activity.StartRequest{Metadata: database.JSON{"all": request.All}}, &output)
	if err != nil {
		// The workflow outlives a caller that stopped waiting, so finalize releases the credentials.
		return nil, err
	}
	s.requestCredentials.Delete(input.CredentialsKey)
	if outcome.Status == types.RunStatusFailed || outcome.Status == types.RunStatusCanceled {
		return nil, errors.New(cmp.Or(outcome.Message, "image update check failed"))
	}
	failures := map[string]string{}
	for _, target := range outcome.Targets {
		if target.ResourceType == "image" {
			failures[target.ID] = target.Message
		}
	}
	results := make(types.ImageUpdateBatchResponse, len(output.Results)+len(failures))
	for _, imageRef := range slices.Concat(slices.Collect(maps.Keys(output.Results)), slices.Collect(maps.Keys(failures))) {
		result := cmp.Or(output.Results[imageRef], &types.ImageUpdateResponse{CheckTime: time.Now()})
		message, failed := failures[imageRef]
		results[imageRef] = &types.ImageUpdateResponse{ //exhaustruct:enforce
			ImageUpdate:      result.ImageUpdate,
			ImageRef:         result.ImageRef,
			ContainerUpdates: result.ContainerUpdates,
			CheckTime:        result.CheckTime,
			ActivityID:       kit.NonZeroPtr(outcome.ActivityID),
			UpdateType:       result.UpdateType,
			CurrentVersion:   result.CurrentVersion,
			LatestVersion:    result.LatestVersion,
			CurrentDigest:    result.CurrentDigest,
			LatestDigest:     result.LatestDigest,
			CurrentCreated:   result.CurrentCreated,
			LatestCreated:    result.LatestCreated,
			Error:            kit.Ternary(failed, message, result.Error),
			BlockedReason:    result.BlockedReason,
			AuthMethod:       result.AuthMethod,
			AuthUsername:     result.AuthUsername,
			AuthRegistry:     result.AuthRegistry,
			ResponseTimeMs:   result.ResponseTimeMs,
			HasUpdate:        result.HasUpdate,
			Blocked:          result.Blocked,
			Skipped:          result.Skipped,
			UsedCredential:   result.UsedCredential,
			ReleaseURL:       result.ReleaseURL,
		}
	}
	// Failed images get their entries first, so their containers' tag results still attach.
	return tags.AttachContainerUpdates(results, output.ContainerUpdates), nil
}

// MonitoredImageRefs keeps the refs in use whose consumers still permit update checks.
func (s *ImageUpdateService) MonitoredImageRefs(ctx context.Context, imageRefs []string) ([]string, error) {
	usage, err := s.loadImageUsage(ctx)
	if err != nil {
		return nil, err
	}
	monitored, err := s.monitoredImageRefs(ctx, usage)
	if err != nil {
		return nil, err
	}
	names := make(map[string]bool, len(monitored))
	for _, imageRef := range monitored {
		names[refs.NormalizeImageUpdateRef(imageRef)] = true
	}
	return slices.DeleteFunc(slices.Clone(imageRefs), func(imageRef string) bool {
		name := refs.NormalizeImageUpdateRef(imageRef)
		return !names[name] && !usage.imageEligible("", name)
	}), nil
}

// prepareImageCheck loads the compose build refs every check task needs, once per scan.
func (s *ImageUpdateService) prepareImageCheck(ctx context.Context, t flow.Task) (any, error) {
	buildRefs, err := s.composeBuildImageRefs(ctx)
	if err != nil {
		return nil, common.Classify(common.ErrUnavailable, err)
	}
	if t.ActivityID() != "" {
		s.composeBuildRefs.Set(cache.Entry[string, map[string]struct{}]{
			Key:   t.ActivityID(),
			Value: buildRefs,
		})
	}
	return slices.Sorted(maps.Keys(buildRefs)), nil
}

func (s *ImageUpdateService) resolveComposeBuildRefs(t flow.Task) (map[string]struct{}, error) {
	load := func(string) (map[string]struct{}, bool, error) {
		var buildRefs []string
		if err := t.DecodeOutput("prepare", &buildRefs); err != nil {
			return nil, false, err
		}
		resolved := make(map[string]struct{}, len(buildRefs))
		for _, buildRef := range buildRefs {
			resolved[buildRef] = struct{}{}
		}
		return resolved, true, nil
	}
	if t.ActivityID() == "" {
		resolved, _, err := load("")
		return resolved, err
	}
	resolved, _, err := s.composeBuildRefs.GetOrLoad(t.ActivityID(), load)
	return resolved, err
}

func (s *ImageUpdateService) discoverImages(ctx context.Context, t flow.Task) (any, error) {
	var request imageCheckInput
	if err := t.Payload(&request); err != nil {
		return nil, err
	}
	imageRefs, err := func() ([]string, error) {
		if !request.All {
			return request.ImageRefs, nil
		}
		usage, usageErr := s.loadImageUsage(ctx)
		if usageErr != nil {
			slog.WarnContext(ctx, "failed to load image usage; checking every local image", "error", usageErr)
			usage = imageUsage{incomplete: true}
		}
		return s.monitoredImageRefs(ctx, usage)
	}()
	if err != nil {
		return nil, common.Classify(common.ErrUnavailable, fmt.Errorf("list image references: %w", err))
	}
	s.appendImageUpdateActivityMessage(ctx, t.ActivityID(), fmt.Sprintf("Checking %d image references", len(imageRefs)), nil, "")
	return s.groupImageRefs(imageRefs), nil
}

// checkImage records retryable failures only on the last attempt so a good result is never replaced.
func (s *ImageUpdateService) checkImage(ctx context.Context, t flow.Task) (any, error) {
	var group []string
	if err := t.DecodeItem(&group); err != nil || len(group) == 0 {
		return nil, fmt.Errorf("decode image group: %w", cmp.Or(err, errors.New("empty group")))
	}
	var input imageCheckInput
	if err := t.Payload(&input); err != nil {
		return nil, err
	}
	// A manual check answers its caller, who is gone after a restart; its requester was not rechecked here either.
	if input.Report && t.Recovered() {
		return nil, errCheckInterrupted
	}
	saveCtx := context.WithValue(ctx, batchChangeCoalesceKey{}, true)
	if result, ok := digestPinnedImageUpdateResult(group[0], t.ActivityID(), 0).Get(); ok {
		s.recordDigestPinnedSkip(saveCtx, t.ActivityID(), group[0], result, nil)
		return imageCheckResult{Result: kit.Ternary(input.Report, result, nil)}, nil
	}
	parts := s.parseImageReference(group[0])
	if parts == nil {
		err := common.Classify(common.ErrValidation, errors.New("invalid image reference format"))
		s.queueActivityMessage(ctx, t.ActivityID(), types.ActivityMessageLevelError, group[0]+": "+err.Error())
		return nil, err
	}
	composeBuildRefs, err := s.resolveComposeBuildRefs(t)
	if err != nil {
		return nil, err
	}
	res, snapshot, checkErr := s.checkSingleImageInBatch(ctx, s.resolveBatchCredentials(input), parts, composeBuildRefs, t.ActivityID(), time.Now())
	// Shutdown hands the task back for redelivery rather than recording it as a failed check.
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	// A reported check answers a waiting caller, so it gets one attempt as the batch endpoint always has.
	if checkErr != nil && flow.Retryable(checkErr) && !input.Report && t.Attempt() < imageCheckAttempts {
		return nil, checkErr
	}
	if saveErr := s.saveUpdateResultWithSnapshot(saveCtx, group[0], res, snapshot); saveErr != nil {
		slog.WarnContext(ctx, "Failed to save update result", "imageRef", group[0], "error", saveErr.Error())
	}
	// Errors log as ERROR, updates as SUCCESS, and up-to-date images as INFO.
	level, message := func() (types.ActivityMessageLevel, string) {
		switch {
		case strings.TrimSpace(res.Error) != "":
			return types.ActivityMessageLevelError, fmt.Sprintf("%s: %s", group[0], strings.TrimSpace(res.Error))
		case res.UpdateType == UpdateTypeLocal:
			return types.ActivityMessageLevelInfo, group[0] + " — local build, registry check skipped"
		case res.UpdateType == UpdateTypeNotPulled:
			return types.ActivityMessageLevelInfo, group[0] + " — not pulled locally, no local digest to compare"
		case res.Skipped:
			return types.ActivityMessageLevelInfo, group[0] + " — this version is skipped"
		case res.UpdateType == UpdateTypeSource && res.HasUpdate:
			return types.ActivityMessageLevelSuccess, group[0] + " — new commits in its Git source"
		case res.UpdateType == UpdateTypeSource:
			return types.ActivityMessageLevelInfo, group[0] + " — Git source up to date"
		case res.HasUpdate:
			return types.ActivityMessageLevelSuccess, group[0] + " — update available"
		default:
			return types.ActivityMessageLevelInfo, group[0] + " — up to date"
		}
	}()
	s.queueActivityMessage(ctx, t.ActivityID(), level, message)
	if checkErr != nil && input.Report {
		// The waiting caller gets the failed response, auth details included, alongside its error.
		return imageCheckResult{Result: res, Failure: checkErr.Error()}, nil
	}
	if checkErr != nil {
		return nil, checkErr
	}
	unregistered := res.UpdateType == UpdateTypeLocal || res.UpdateType == UpdateTypeSource
	return imageCheckResult{
		Local:  unregistered,
		Digest: kit.Ternary(unregistered, "", res.LatestDigest),
		Result: kit.Ternary(input.Report, res, nil),
	}, nil
}

func (s *ImageUpdateService) checkTagPolicies(ctx context.Context, t flow.Task) (any, error) {
	s.flushActivityMessages(ctx, t.ActivityID())
	groups, results, err := imageCheckResults(t)
	if err != nil {
		return nil, err
	}
	var tagRefs []string
	seedDigests := map[string]string{}
	for index, group := range groups {
		if results[index].Value.Local {
			continue
		}
		tagRefs = append(tagRefs, group...)
		resolvedDigest := cmp.Or(results[index].Value.Digest, kit.FromPtr(results[index].Value.Result).LatestDigest)
		if len(group) > 0 && resolvedDigest != "" && results[index].Err == "" {
			seedDigests[group[0]] = resolvedDigest
		}
	}
	var input imageCheckInput
	if payloadErr := t.Payload(&input); payloadErr != nil {
		return nil, payloadErr
	}
	if input.Report && t.Recovered() {
		return tagCheckOutput{Failures: []types.TargetOutcome{}}, nil
	}
	containerUpdates, err := s.checkContainerTagUpdates(context.WithValue(ctx, batchChangeCoalesceKey{}, true), tagRefs, s.resolveBatchCredentials(input), seedDigests)
	if err != nil {
		return nil, common.Classify(common.ErrUnavailable, err)
	}
	failures := []types.TargetOutcome{}
	for containerID, update := range containerUpdates {
		if update.Error != "" {
			failures = append(failures, types.TargetOutcome{
				ResourceType: "container",
				ID:           containerID,
				Status:       types.RunStatusFailed,
				Message:      update.Error,
			})
		}
	}
	return tagCheckOutput{
		Failures: failures,
		Updates:  kit.Ternary(input.Report, containerUpdates, nil),
	}, nil
}

func (s *ImageUpdateService) finalizeImageCheck(ctx context.Context, t flow.Task) (any, error) {
	s.flushActivityMessages(ctx, t.ActivityID())
	var request imageCheckInput
	if err := t.Payload(&request); err != nil {
		return nil, err
	}
	// Every check task has run, so the caller's credentials are no longer needed.
	s.requestCredentials.Delete(request.CredentialsKey)
	if t.ActivityID() != "" {
		s.composeBuildRefs.Delete(t.ActivityID())
	}
	groups, results, err := imageCheckResults(t)
	if err != nil {
		return nil, err
	}
	var tagged tagCheckOutput
	if decodeErr := t.DecodeOutput("tags", &tagged); decodeErr != nil {
		return nil, decodeErr
	}
	checked, failed := 0, 0
	var targets []types.TargetOutcome
	for index, group := range groups {
		checked += len(group)
		if results[index].Err == "" {
			continue
		}
		failed += len(group)
		for _, imageRef := range group {
			targets = append(targets, types.TargetOutcome{
				ResourceType: "image",
				ID:           imageRef,
				Status:       types.RunStatusFailed,
				Message:      results[index].Err,
			})
		}
	}
	targets = append(targets, tagged.Failures...)
	if !request.Report || !t.Recovered() {
		if cleanupErr := s.CleanupOrphanedRecords(ctx, request.All); cleanupErr != nil {
			slog.WarnContext(ctx, "failed to cleanup orphaned image update records after check", "error", cleanupErr.Error())
		}
	}
	s.changePending.Store(false)
	s.eventService.PublishChange("0", "image_update")
	s.notifyStopMu.RLock()
	if s.notifyStopped {
		s.notifyStopMu.RUnlock()
		_ = s.SendBatchUpdateNotifications(ctx)
	} else {
		notifyCtx := context.WithoutCancel(ctx)
		s.notifyWG.Go(func() {
			defer concurrency.RecoverToError(nil, "image update notification dispatch")
			_ = s.SendBatchUpdateNotifications(notifyCtx)
		})
		s.notifyStopMu.RUnlock()
	}
	outcome := types.SchedulerOutcome{
		Status: kit.Ternary(len(targets) > 0, types.RunStatusPartial, types.RunStatusSucceeded),
		Message: fmt.Sprintf("Image update check completed: %d checked, %d errors", checked, failed) +
			kit.Ternary(len(tagged.Failures) > 0, fmt.Sprintf(", %d tag policy errors", len(tagged.Failures)), ""),
		Targets: targets,
	}
	slog.InfoContext(ctx, "Image update check completed", "totalImages", checked, "failedImages", failed, "failedContainers", len(tagged.Failures))
	if !request.Report {
		return outcome, nil
	}
	reported := types.ImageUpdateBatchResponse{}
	for index, group := range groups {
		if result := results[index].Value.Result; result != nil {
			for _, imageRef := range group {
				reported[imageRef] = new(*result)
			}
		}
	}
	return imageCheckOutput{
		SchedulerOutcome: outcome,
		Results:          reported,
		ContainerUpdates: tagged.Updates,
	}, nil
}

func imageCheckResults(t flow.Task) ([][]string, []flow.Result[imageCheckResult], error) {
	var groups [][]string
	if err := t.DecodeOutput("discover", &groups); err != nil {
		return nil, nil, err
	}
	results, err := flow.Results[imageCheckResult](t, "check")
	if err != nil {
		return nil, nil, err
	}
	if len(results) != len(groups) {
		return nil, nil, fmt.Errorf("image check produced %d results for %d groups", len(results), len(groups))
	}
	merged := make([]flow.Result[imageCheckResult], 0, len(results))
	for _, result := range results {
		merged = append(merged, flow.Result[imageCheckResult]{ //exhaustruct:enforce
			Value: result.Value,
			Err:   cmp.Or(result.Err, result.Value.Failure),
		})
	}
	return groups, merged, nil
}

// SendBatchUpdateNotifications errors only when the pending set is unknown; failed deliveries retry on the next flush.
func (s *ImageUpdateService) SendBatchUpdateNotifications(ctx context.Context) error {
	// Serialize query, send, and mark so concurrent flushes cannot double-send.
	s.notifyMu.Lock()
	defer s.notifyMu.Unlock()

	// Detach from the activity's cancellation; ActivityRuntimeContext would be a no-op for app-lifecycle contexts.
	ctx = context.WithoutCancel(ctx)

	unnotifiedUpdates, err := func() ([]database.ImageUpdate, error) {
		loadCtx, cancelLoad := context.WithTimeout(ctx, 30*time.Second)
		defer cancelLoad()
		records, recordsErr := s.db.ListUnnotifiedImageUpdates(loadCtx)
		if recordsErr != nil {
			return nil, fmt.Errorf("failed to get unnotified updates: %w", recordsErr)
		}
		if len(records) == 0 {
			return nil, nil
		}
		// Opted-out or vanished resources stay unnotified until monitoring returns or orphan cleanup removes them.
		usage, usageErr := s.loadImageUsage(loadCtx)
		if usageErr != nil {
			return nil, usageErr
		}
		return slices.DeleteFunc(records, func(record database.ImageUpdate) bool {
			if kit.Ternary(record.ContainerID != "",
				usage.byContainer[record.ContainerID],
				usage.imageEligible(cmp.Or(record.ImageID, record.ID), refs.NormalizeImageUpdateRef(record.Repository+":"+record.Tag))) {
				return false
			}
			slog.DebugContext(loadCtx, "Skipping update notification for resource opted out of update checks", "recordId", record.ID)
			return true
		}), nil
	}()
	notifCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	switch {
	case err != nil:
		slog.WarnContext(ctx, "Failed to get unnotified updates", "error", err.Error())
		return fmt.Errorf("flush pending update notifications: %w", err)
	case len(unnotifiedUpdates) > 0:
		updatesToNotify := make(map[string]*types.ImageUpdateResponse, len(unnotifiedUpdates))
		linkCtx, cancelLinks := context.WithTimeout(notifCtx, 5*time.Second)
		defer cancelLinks()
		links := s.resolveReleaseLinks(linkCtx, unnotifiedUpdates)

		for _, record := range unnotifiedUpdates {
			ref := record.Repository + ":" + record.Tag
			updatesToNotify[ref+kit.Ternary(record.ContainerID != "", " (container "+record.ContainerID+")", "")] = &types.ImageUpdateResponse{
				HasUpdate:      record.HasUpdate,
				UpdateType:     record.UpdateType,
				CurrentVersion: record.CurrentVersion,
				LatestVersion:  kit.FromPtr(record.LatestVersion),
				CurrentDigest:  kit.FromPtr(record.CurrentDigest),
				LatestDigest:   kit.FromPtr(record.LatestDigest),
				CurrentCreated: record.CurrentCreated,
				LatestCreated:  record.LatestCreated,
				CheckTime:      record.CheckTime,
				ResponseTimeMs: record.ResponseTimeMs,
				Error:          kit.FromPtr(record.LastError),
				AuthMethod:     kit.FromPtr(record.AuthMethod),
				AuthUsername:   kit.FromPtr(record.AuthUsername),
				AuthRegistry:   kit.FromPtr(record.AuthRegistry),
				UsedCredential: record.UsedCredential,
				ReleaseURL:     links[ref],
			}
		}

		slog.InfoContext(ctx, "Sending notifications for unnotified updates", "count", len(updatesToNotify))

		delivered, notifErr := s.notificationService.SendBatchImageUpdateNotification(notifCtx, updatesToNotify)
		if notifErr != nil {
			slog.WarnContext(ctx, "Failed to send batch update notification", "error", notifErr.Error())
		}
		// Mark notified once any provider delivered so healthy providers do not re-send.
		if delivered == 0 {
			slog.DebugContext(ctx, "No providers delivered image update notifications; leaving records unnotified", "count", len(unnotifiedUpdates))
			return nil
		}
		if markErr := s.MarkUpdatesAsNotified(notifCtx, unnotifiedUpdates); markErr != nil {
			slog.WarnContext(ctx, "Failed to mark updates as notified", "error", markErr.Error())
		}
	default:
		slog.DebugContext(ctx, "No new updates to notify")
	}
	return nil
}

func (s *ImageUpdateService) resolveReleaseLinks(ctx context.Context, records []database.ImageUpdate) map[string]string {
	links := make(map[string]string, len(records))
	var missingRefs []string
	seen := make(map[string]struct{}, len(records))
	for _, record := range records {
		ref := record.Repository + ":" + record.Tag
		if _, resolved := links[ref]; resolved {
			continue
		}
		imageID := cmp.Or(record.ImageID, kit.Ternary(strings.HasPrefix(record.ID, "sha256:"), record.ID, ""))
		if imageID != "" {
			if cached, ok, _ := s.releaseLinks.Get(imageID); ok {
				links[ref] = cached
				continue
			}
		}
		if _, queued := seen[ref]; !queued {
			seen[ref] = struct{}{}
			missingRefs = append(missingRefs, ref)
		}
	}
	missingRefs = slices.DeleteFunc(missingRefs, func(ref string) bool {
		_, resolved := links[ref]
		return resolved
	})
	if len(missingRefs) == 0 {
		return links
	}

	resolved := make([]string, len(missingRefs))
	var g errgroup.Group
	g.SetLimit(releaseLinkConcurrency)
	for i, ref := range missingRefs {
		g.Go(func() error {
			resolved[i] = s.releaseNotes.ReleaseLink(ctx, ref)
			return nil
		})
	}
	_ = g.Wait()
	for i, ref := range missingRefs {
		links[ref] = resolved[i]
	}
	return links
}

func (s *ImageUpdateService) CleanupOrphanedRecords(ctx context.Context, unused bool) error {
	records, err := s.db.ListCheckedImageNames(ctx)
	if err != nil {
		return fmt.Errorf("failed to load image update records: %w", err)
	}
	dockerImages, err := s.dockerService.ListImages(ctx)
	if err != nil {
		return err
	}
	usage := imageUsage{}
	if unused {
		usage, err = s.loadImageUsage(ctx)
	} else {
		usage.containers, err = s.dockerService.ListContainers(ctx, false)
	}
	if err != nil {
		return err
	}
	repoTags := make(map[string][]string, len(dockerImages))
	for _, img := range dockerImages {
		repoTags[img.ID] = img.RepoTags
	}
	containerIDs := make(map[string]bool, len(usage.containers))
	for _, cnt := range usage.containers {
		containerIDs[cnt.ID] = true
	}
	configured := sync.OnceValue(func() map[string]string {
		if unused {
			return usage.configured
		}
		return s.configuredImages(ctx, usage.containers)
	})

	stale := slices.DeleteFunc(records, func(record database.ListCheckedImageNamesRow) bool {
		if record.ContainerID != "" {
			return containerIDs[record.ContainerID]
		}
		name := refs.NormalizeImageUpdateRef(record.Repository + ":" + record.Tag)
		if strings.HasPrefix(record.ID, "ref::") {
			return !unused || usage.imageUsed("", name)
		}
		imageID := cmp.Or(record.ImageID, record.ID)
		tags, present := repoTags[imageID]
		switch {
		case !present:
			return false
		case !unused && !strings.HasPrefix(record.ID, "tag::"):
			return true
		case usage.pinnedIDs[imageID] && record.ImageID == "" && !slices.ContainsFunc(tags, func(repoTag string) bool {
			return usage.imageUsed(imageID, refs.NormalizeImageUpdateRef(repoTag))
		}):
			return true
		case unused && !usage.imageUsed(imageID, name):
			return false
		}
		return slices.ContainsFunc(tags, func(repoTag string) bool { return refs.NormalizeImageUpdateRef(repoTag) == name }) ||
			slices.ContainsFunc(usage.containers, func(cnt mobyContainer.Summary) bool {
				return cnt.ImageID == imageID && (startedByImageID(configured()[cnt.ID], imageID) || refs.NormalizeImageUpdateRef(configured()[cnt.ID]) == name)
			})
	})
	if len(stale) == 0 {
		slog.InfoContext(ctx, "No orphaned image update records found")
		return nil
	}

	var deleted int64
	if err = s.db.InTx(ctx, func(tx *database.Queries) error {
		deleted = 0
		for _, record := range stale {
			count, deleteErr := tx.DeleteCheckedImageName(ctx, database.DeleteCheckedImageNameParams{ID: record.ID, CheckTime: record.CheckTime})
			if deleteErr != nil {
				return deleteErr
			}
			deleted += count
		}
		return nil
	}); err != nil {
		return fmt.Errorf("failed to delete orphaned image update records: %w", err)
	}
	slog.InfoContext(ctx, "Cleaned up orphaned image update records", "deletedCount", deleted)
	return nil
}

func (s *ImageUpdateService) AggregateCheckImages(ctx context.Context) (types.ApiResponse[types.ImageUpdateBatchResponse], error) {
	if scope, ok := httpx.EnvironmentScopeFromContext(ctx); ok && scope.Timeout == 0 {
		ctx = httpx.WithEnvironmentScope(ctx, &httpx.EnvironmentScope{ //exhaustruct:enforce
			Handler: scope.Handler,
			Request: scope.Request,
			Resolve: scope.Resolve,
			Path:    scope.Path,
			IDs:     scope.IDs,
			Body:    scope.Body,
			Timeout: timeouts.DefaultImageUpdateScan,
		})
	}
	return httpx.CollectEnvironmentData(ctx, nil, func(environments []types.EnvironmentData[types.ImageUpdateBatchResponse]) types.ImageUpdateBatchResponse {
		results := types.ImageUpdateBatchResponse{}
		for _, environment := range environments {
			maps.Copy(results, environment.Data)
		}
		return results
	})
}

func (s *ImageUpdateService) GetUpdateSummary(ctx context.Context) (*types.ImageUpdateSummary, error) {
	dockerImages, err := s.dockerService.ListImages(ctx)
	if err != nil {
		return nil, err
	}
	dockerImages = dockerInternal.VisibleImages(dockerImages, false)

	if len(dockerImages) == 0 {
		return &types.ImageUpdateSummary{}, nil
	}
	rows, err := s.db.ListImagesWithUpdatesOrErrors(ctx)
	if err != nil {
		return nil, err
	}
	local := make(map[string]bool, len(dockerImages))
	for _, img := range dockerImages {
		local[img.ID] = true
	}
	withUpdates, digestUpdates, failed := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, row := range rows {
		imageID := cmp.Or(row.ImageID, row.ID)
		if !local[imageID] {
			continue
		}
		if row.HasUpdate {
			withUpdates[imageID] = true
		}
		if row.HasUpdate && row.UpdateType == UpdateTypeDigest {
			digestUpdates[imageID] = true
		}
		if kit.FromPtr(row.LastError) != "" {
			failed[imageID] = true
		}
	}

	return &types.ImageUpdateSummary{ //exhaustruct:enforce
		TotalImages:       len(dockerImages),
		ImagesWithUpdates: len(withUpdates),
		DigestUpdates:     len(digestUpdates),
		ErrorsCount:       len(failed),
	}, nil
}

func (s *ImageUpdateService) checkContainerTagUpdates(
	ctx context.Context,
	imageRefs []string,
	credentials []types.ContainerRegistryCredential,
	seedDigests map[string]string,
) (map[string]*types.ImageUpdateResponse, error) {
	wanted := map[string]bool{}
	for _, imageRef := range imageRefs {
		if normalized := refs.NormalizeImageUpdateRef(imageRef); normalized != "" {
			wanted[normalized] = true
		}
	}
	if len(wanted) == 0 {
		return map[string]*types.ImageUpdateResponse{}, nil
	}
	listed, err := s.dockerService.ListContainers(ctx, false)
	if err != nil {
		return map[string]*types.ImageUpdateResponse{}, fmt.Errorf("list containers for tag update checks: %w", err)
	}
	return s.tags.Check(buildInternal.WithSourceBuildCache(ctx), tags.CheckRequest{
		Listed:             listed,
		Wanted:             wanted,
		Credentials:        credentials,
		SeedDigests:        seedDigests,
		ClearDigestTracked: s.db.DeleteImageUpdatesByContainer,
		TagPolicy:          s.buildService.TagPolicy,
		Save:               s.saveContainerTagResult,
	})
}

func (s *ImageUpdateService) saveContainerTagResult(ctx context.Context, cnt mobyContainer.Summary, result *types.ImageUpdateResponse) error {
	parsed, err := refs.NormalizeReference(cnt.Image)
	if err != nil {
		return err
	}
	target := database.ImageUpdate{
		ID:          "container::" + cnt.ID,
		Repository:  parsed.RegistryHost + "/" + parsed.Repository,
		Tag:         parsed.Tag,
		ContainerID: cnt.ID,
		ImageID:     cnt.ImageID,
		PolicyKey:   imageref.UpdatePolicyKey(cnt.Image, cnt.Labels),
	}
	return s.inSaveTx(ctx, func(tx *database.Queries) error {
		stored, lockErr := lockImageUpdates(ctx, tx, target.ID)
		if lockErr != nil {
			return lockErr
		}
		// A previous good result must not survive a rate limit under a different policy.
		if row, found := stored[target.ID]; found && row.PolicyKey != target.PolicyKey {
			if deleteErr := tx.DeleteImageUpdate(ctx, target.ID); deleteErr != nil {
				return deleteErr
			}
			delete(stored, target.ID)
		}
		return storeUpdateResult(ctx, tx, stored, target, result)
	})
}
