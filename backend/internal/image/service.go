package image

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"log/slog"
	"maps"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/containerd/errdefs"
	"github.com/danielgtaylor/huma/v2"
	"github.com/distribution/reference"
	"github.com/italypaleale/francis/builtin/workflow"
	"go.uber.org/fx"
	"golang.org/x/sync/errgroup"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyImage "github.com/moby/moby/api/types/image"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/cache"
	"kit.getarcane.app/concurrency"
	"kit.getarcane.app/docker"
	"kit.getarcane.app/docker/compat"
	"kit.getarcane.app/updater/pkg/utils/tagpolicy"
	"kit.getarcane.app/updater/refs"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	buildInternal "getarcane.dev/arcane/v3/internal/build"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	"getarcane.dev/arcane/v3/internal/image/children/patch"
	imageupdateInternal "getarcane.dev/arcane/v3/internal/imageupdate"
	"getarcane.dev/arcane/v3/internal/middleware"
	registryInternal "getarcane.dev/arcane/v3/internal/registry"
	"getarcane.dev/arcane/v3/internal/scheduler/flow"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	vulnerabilityInternal "getarcane.dev/arcane/v3/internal/vulnerability"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/dhi"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/imageref"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/arcane/v3/pkg/registry"
	"getarcane.dev/arcane/v3/pkg/rustic"
	"getarcane.dev/arcane/v3/pkg/timeouts"
	"getarcane.dev/arcane/v3/pkg/volumes"
	"getarcane.dev/types/v3"
)

type (
	patchSlot struct {
		Deployment *types.PatchRecord `json:"deployment,omitempty"`
		Skipped    bool               `json:"skipped,omitempty"`
		Unchanged  bool               `json:"unchanged,omitempty"`
	}

	ImageService struct {
		db                   *database.DB
		dockerService        *dockerInternal.DockerClientService
		imageUpdateService   *imageupdateInternal.ImageUpdateService
		registryService      *registryInternal.ContainerRegistryService
		vulnerabilityService *vulnerabilityInternal.VulnerabilityService
		eventService         *eventInternal.EventService
		buildService         *buildInternal.BuildService
		config               *config.Config

		settingsService *settingsInternal.SettingsService
		patch           *patch.Service
		patchWorkflow   *flow.Workflow
		projectIDCache  *cache.Cache[struct{}, map[string]string]
		tagMu           sync.Mutex
	}

	imageRefUpdateLookup struct {
		repositoryCandidates map[string]struct{}
		originalRef          string
		tag                  string
	}

	imageUpdateRecordKey struct {
		repository string
		tag        string
	}

	ImageServiceParams struct {
		fx.In

		DB                   *database.DB
		DockerService        *dockerInternal.DockerClientService
		RegistryService      *registryInternal.ContainerRegistryService
		ImageUpdateService   *imageupdateInternal.ImageUpdateService
		VulnerabilityService *vulnerabilityInternal.VulnerabilityService
		EventService         *eventInternal.EventService
		SettingsService      *settingsInternal.SettingsService
		ActivityService      *activityInternal.ActivityService
		BuildService         *buildInternal.BuildService
		Config               *config.Config
	}

	RemoveOptions struct {
		Force       bool
		AfterUpdate bool
	}

	PullRequest struct {
		Ref string
		// Tag, when set, is the reference Ref is tagged as after the pull; it is the one reconciled.
		Tag         string
		Progress    io.Writer
		User        types.Actor
		Credentials []types.ContainerRegistryCredential
		Pulled      bool
	}

	uploadLimitReader struct {
		reader    io.Reader
		remaining int64
		exceeded  atomic.Bool
	}
)

const (
	projectIDCacheTTL = 5 * time.Second
)

var errImageUploadTooLarge = errors.New("image upload exceeds the size limit")

func NewImageService(p ImageServiceParams) *ImageService {
	return &ImageService{
		db:                   p.DB,
		dockerService:        p.DockerService,
		registryService:      p.RegistryService,
		imageUpdateService:   p.ImageUpdateService,
		vulnerabilityService: p.VulnerabilityService,
		eventService:         p.EventService,
		settingsService:      p.SettingsService,
		buildService:         p.BuildService,
		config:               p.Config,
		patch: patch.NewService(patch.ServiceParams{
			DB:                   p.DB,
			DockerService:        p.DockerService,
			SettingsService:      p.SettingsService,
			ActivityService:      p.ActivityService,
			RegistryService:      p.RegistryService,
			VulnerabilityService: p.VulnerabilityService,
		}),
		projectIDCache: &cache.Cache[struct{}, map[string]string]{
			Capacity: 1,
			TTL:      projectIDCacheTTL,
		},
	}
}

func (s *ImageService) RegisterWorkflows(engine *flow.Engine, deploy func(context.Context, []types.PatchRecord) ([]types.UpdaterResourceResult, error)) error {
	patchWorkflow, err := engine.Define(flow.Definition{
		Name:        "auto-patch",
		Version:     2,
		Fingerprint: "72560ded8587939ebf94e2a2360a10bfc507d23c2356c3ba69619693cd6f6343",
		// Copacetic runs one BuildKit patch at a time and mirrors a process-wide logger.
		Concurrency: 1,
		Timeout:     12 * time.Hour,
		Activity: activity.StartRequest{
			Type:          types.ActivityTypeImagePatch,
			ResourceType:  new("images"),
			ResourceName:  new("Scheduled image patch"),
			Step:          "Finding patchable images",
			LatestMessage: "Scheduled image patch started",
		},
		Labels: map[string]string{
			"discover": "Finding patchable images",
			"patch":    "Refreshing and patching images",
			"deploy":   "Deploying verified patches",
		},
		Steps: []workflow.StepSpec{
			workflow.Step("discover", engine.Handler(func(ctx context.Context, _ flow.Task) (any, error) {
				if !s.settingsService.IsFeatureEnabled(ctx, types.FeatureVulnerabilityManagement) {
					return []patch.Target{}, nil
				}
				targets, err := s.patch.Targets(ctx, types.LocalDockerEnvironmentID)
				if errors.Is(err, common.ErrPatchRequiresContainerdImageStore) {
					return nil, err
				}
				if err != nil {
					return nil, common.Classify(common.ErrUnavailable, err)
				}
				return targets, nil
			})),
			workflow.ForEach("patch", engine.Handler(func(ctx context.Context, t flow.Task) (any, error) {
				var target patch.Target
				if err := t.DecodeItem(&target); err != nil {
					return nil, err
				}
				if !s.settingsService.IsFeatureEnabled(ctx, types.FeatureVulnerabilityManagement) {
					return patchSlot{Skipped: true}, nil
				}
				return s.patchScheduledImage(ctx, target, fmt.Sprintf("%s-%d", t.ActivityID(), t.Index()))
			}),
				workflow.WithItemsFrom("discover"),
				workflow.WithMaxParallel(1),
				workflow.WithFailurePolicy(workflow.TolerateFailures),
				workflow.WithMaxAttempts(2),
				workflow.WithRetryBackoff(30*time.Second, 2*time.Minute)),
			workflow.Step("deploy", engine.Handler(func(ctx context.Context, t flow.Task) (any, error) {
				var targets []patch.Target
				if err := t.DecodeOutput("discover", &targets); err != nil {
					return nil, err
				}
				slots, err := flow.Results[patchSlot](t, "patch")
				if err != nil {
					return nil, err
				}
				var failed []types.TargetOutcome
				var deployments []types.PatchRecord
				patched, skipped, unchanged, deployed := 0, 0, 0, 0
				for index, slot := range slots {
					switch {
					case slot.Err != "":
						failed = append(failed, types.TargetOutcome{
							ResourceType: "image",
							ID:           targets[index].ImageName,
							Status:       types.RunStatusFailed,
							Message:      slot.Err,
						})
					case slot.Value.Skipped:
						skipped++
					case slot.Value.Unchanged:
						unchanged++
					default:
						patched++
					}
					if slot.Err == "" && slot.Value.Deployment != nil {
						deployments = append(deployments, *slot.Value.Deployment)
					}
				}
				if len(deployments) > 0 && s.settingsService.GetBoolSetting(ctx, "imageAutoPatchDeploy") && s.settingsService.IsFeatureEnabled(ctx, types.FeatureVulnerabilityManagement) {
					results, deployErr := deploy(ctx, deployments)
					if deployErr != nil {
						return nil, fmt.Errorf("deploy verified patches: %w", deployErr)
					}
					for _, item := range results {
						switch item.Status {
						case types.UpdaterStatusUpdated, types.UpdaterStatusRestarted:
							deployed++
						case types.UpdaterStatusFailed, types.UpdaterStatusBlocked:
							failed = append(failed, types.TargetOutcome{
								ResourceType: item.ResourceType,
								ID:           item.ResourceID,
								Status:       types.RunStatusFailed,
								Message:      item.Error,
							})
						}
					}
				}
				summary := fmt.Sprintf("Image patch completed: %d patched, %d unchanged, %d redeployed, %d failed", patched, unchanged, deployed, len(failed))
				status, message := func() (types.RunStatus, string) {
					switch {
					case skipped > 0 || (len(targets) == 0 && !s.settingsService.IsFeatureEnabled(ctx, types.FeatureVulnerabilityManagement)):
						return kit.Ternary(patched > 0, types.RunStatusPartial, types.RunStatusSkipped),
							fmt.Sprintf("Remaining patches stopped because feature %s was disabled", types.FeatureVulnerabilityManagement)
					case len(failed) > 0:
						return types.RunStatusPartial, summary
					default:
						return types.RunStatusSucceeded, summary
					}
				}()
				return types.SchedulerOutcome{
					Status:  status,
					Message: message,
					Targets: failed,
				}, nil
			}), workflow.WithInputFrom("discover")),
		},
	})
	if err != nil {
		return err
	}
	s.patchWorkflow = patchWorkflow // keep: the workflow is defined after construction, once the flow engine exists
	return nil
}

func (s *ImageService) RecoverInterruptedPatches(ctx context.Context) error {
	return s.patch.RecoverInterruptedPatches(ctx)
}

func (s *ImageService) PrunePatchHistory(ctx context.Context, retentionDays int) (int64, error) {
	return s.patch.PruneHistory(ctx, retentionDays)
}

func (s *ImageService) PatchWorkflow() *flow.Workflow { return s.patchWorkflow }

func (s *ImageService) GetImageDetail(ctx context.Context, id string) (*types.ImageDetailSummary, error) {
	var (
		inspect    mobyImage.InspectResponse
		listSize   int64
		containers []mobyContainer.Summary
	)

	g, gctx := errgroup.WithContext(ctx)

	g.Go(func() (workerErr error) {
		defer concurrency.RecoverToError(&workerErr, "image worker")

		inspectResult, inspectImageErr := s.inspectImage(gctx, id)
		if inspectImageErr != nil {
			return fmt.Errorf("inspect not found: %w", inspectImageErr)
		}
		repoTags, repoDigests := imageref.SplitRepositoryReferences(inspectResult.RepoTags, inspectResult.RepoDigests)
		inspect = mobyImage.InspectResponse{ //exhaustruct:enforce
			ID:           inspectResult.ID,
			RepoTags:     repoTags,
			RepoDigests:  repoDigests,
			Comment:      inspectResult.Comment,
			Created:      inspectResult.Created,
			Author:       inspectResult.Author,
			Config:       inspectResult.Config,
			Architecture: inspectResult.Architecture,
			Variant:      inspectResult.Variant,
			Os:           inspectResult.Os,
			OsVersion:    inspectResult.OsVersion,
			Size:         inspectResult.Size,
			GraphDriver:  inspectResult.GraphDriver,
			RootFS:       inspectResult.RootFS,
			Metadata:     inspectResult.Metadata,
			Descriptor:   inspectResult.Descriptor,
			Manifests:    inspectResult.Manifests,
			Identity:     inspectResult.Identity,
		}
		return nil
	})

	g.Go(func() (workerErr error) {
		defer concurrency.RecoverToError(&workerErr, "image worker")

		images, imageListErr := s.dockerService.ListImages(gctx)
		if imageListErr != nil {
			return fmt.Errorf("failed to list images: %w", imageListErr)
		}
		for _, img := range images {
			if img.ID == id {
				listSize = img.Size
				break
			}
		}
		return nil
	})

	g.Go(func() (workerErr error) {
		defer concurrency.RecoverToError(&workerErr, "image worker")

		containerList, listContainersErr := s.dockerService.ListContainers(gctx, false)
		if listContainersErr != nil {
			slog.DebugContext(gctx, "failed to list containers for image detail pinned references", "id", id, "error", listContainersErr)
			return nil
		}
		containers = containerList
		return nil
	})

	if waitErr := g.Wait(); waitErr != nil {
		return nil, waitErr
	}

	var updateRecords []imageupdateInternal.ImageUpdateRecord
	if err := s.db.WithContext(ctx).Where("id = ? OR image_id = ?", inspect.ID, inspect.ID).Find(&updateRecords).Error; err != nil {
		return nil, fmt.Errorf("failed to fetch image update records: %w", err)
	}

	out := types.NewImageDetailSummary(&inspect)
	if updateRecord := buildUpdateMap(updateRecords)[inspect.ID]; updateRecord != nil {
		out.UpdateInfo = updateRecord.UpdateInfo() // keep: DetailSummary is mapped from the inspect response by imagetypes.NewDetailSummary
	}
	if listSize > 0 {
		out.Size = listSize            // keep: DetailSummary is mapped from the inspect response by imagetypes.NewDetailSummary
		out.Descriptor.Size = listSize // keep: DetailSummary is mapped from the inspect response by imagetypes.NewDetailSummary
	}
	if len(containers) > 0 {
		out.PinnedReferences = collectPinnedReferencesByImageID(containers)[inspect.ID] // keep: DetailSummary is mapped from the inspect response by imagetypes.NewDetailSummary
	}
	if inspect.Config != nil {
		out.Hardened = dhi.Info(inspect.Config.Labels, time.Now()) // keep: DetailSummary is mapped from the inspect response by imagetypes.NewDetailSummary
	}
	return &out, nil
}

// PruneAfterUpdate matches replacements by container name, never by a mutable image tag.
func (s *ImageService) PruneAfterUpdate(ctx context.Context, previousByName map[string]string, user types.Actor) {
	if len(previousByName) == 0 {
		return
	}
	if _, ok := middleware.PermissionsFromContext(ctx); !ok && (user.ID != "" || user.Username != types.SystemUser.Username) {
		return
	}
	containers, err := s.dockerService.ListContainers(ctx, true)
	if err != nil {
		slog.WarnContext(ctx, "could not check image usage after update", "error", err)
		return
	}
	inUse := dockerInternal.InUseImageIDs(containers)
	candidates := make(map[string]struct{})
	for _, c := range containers {
		oldID := previousByName[docker.ContainerNameFromNames(c.Names)]
		if oldID == "" || c.State != mobyContainer.StateRunning || c.ImageID == "" || c.ImageID == oldID {
			continue
		}
		if _, used := inUse[oldID]; !used {
			candidates[oldID] = struct{}{}
		}
	}
	for id := range candidates {
		if accessErr := s.CheckImageAccess(ctx, types.LocalDockerEnvironmentID, authz.PermImagesDelete, id); accessErr != nil {
			continue
		}
		if removeErr := s.RemoveImage(ctx, id, RemoveOptions{AfterUpdate: true}, user); removeErr != nil {
			slog.WarnContext(ctx, "could not remove unused image after update", "imageId", id, "error", removeErr)
		}
	}
}

func (s *ImageService) RemoveImage(ctx context.Context, id string, options RemoveOptions, user types.Actor) error {
	imageDetails, inspectErr := s.inspectImage(ctx, id)
	if options.AfterUpdate {
		if inspectErr != nil {
			return fmt.Errorf("inspect previous image: %w", inspectErr)
		}
		if slices.ContainsFunc(imageDetails.RepoTags, func(tag string) bool {
			return strings.Contains(tag, ":arcane-rollback-") || strings.HasPrefix(tag, "arcane-rollback:") || strings.HasPrefix(tag, "arcane-rebuild-hold:")
		}) {
			return nil
		}
	}
	force := options.Force && !options.AfterUpdate
	imageName := func() string {
		if inspectErr == nil && len(imageDetails.RepoTags) > 0 {
			return imageDetails.RepoTags[0]
		}
		return id
	}()

	defer s.eventService.BeginDockerResourceSuppressionWindow("image", id, imageName)()
	if inspectErr == nil {
		defer s.eventService.BeginDockerResourceSuppressionWindow("image", imageDetails.ID, "")()
		tagReleases := make([]func(), 0, len(imageDetails.RepoTags))
		defer func() {
			for _, release := range slices.Backward(tagReleases) {
				release()
			}
		}()
		for _, tag := range imageDetails.RepoTags {
			tagReleases = append(tagReleases, s.eventService.BeginDockerResourceSuppressionWindow("image", "", tag))
		}
	}
	removed, err := s.dockerService.Call(ctx, dockerInternal.TimeoutImage, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ImageRemoveResult, error) {
		return dockerClient.ImageRemove(ctx, id, mobyClient.ImageRemoveOptions{
			Force:         force,
			PruneChildren: !options.AfterUpdate,
		})
	})
	if err != nil {
		s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
			Type:          eventInternal.EventTypeImageError,
			ResourceType:  "image",
			ResourceID:    id,
			ResourceName:  imageName,
			UserID:        user.ID,
			Username:      user.Username,
			EnvironmentID: "0",
			Metadata:      database.JSON{"action": "delete", "force": force},
		}, err)
		return fmt.Errorf("failed to remove image: %w", err)
	}

	s.CleanupRemovedImages(ctx, removed.Items, id)

	if logErr := s.eventService.LogResourceEvent(ctx, eventInternal.ResourceEvent{
		Type:          eventInternal.EventTypeImageDelete,
		ResourceType:  "image",
		ResourceID:    id,
		ResourceName:  imageName,
		UserID:        user.ID,
		Username:      user.Username,
		EnvironmentID: "0",
		Metadata: database.JSON{
			"action":  "delete",
			"imageId": id,
			"force":   force,
		},
	}); logErr != nil {
		slog.WarnContext(ctx, "could not log image deletion action", "err", logErr, "image", imageName, "imageId", id)
	}

	return nil
}

func (s *ImageService) CleanupRemovedImages(ctx context.Context, deleted []mobyImage.DeleteResponse, extraIDs ...string) {
	idsToDelete := make([]string, 0, len(deleted)+len(extraIDs))
	for _, img := range deleted {
		if deletedID := cmp.Or(img.Deleted, img.Untagged); deletedID != "" {
			idsToDelete = append(idsToDelete, deletedID)
		}
	}
	idsToDelete = append(idsToDelete, extraIDs...)
	if recordsErr := s.imageUpdateService.DeleteRecordsForImages(ctx, idsToDelete); recordsErr != nil {
		slog.WarnContext(ctx, "failed to clean up image update records", "error", recordsErr)
	}
	if orphanErr := s.imageUpdateService.CleanupOrphanedRecords(ctx); orphanErr != nil {
		slog.WarnContext(ctx, "failed to clean up orphaned image update records", "error", orphanErr)
	}
	if deleteErr := s.vulnerabilityService.DeleteScanResultsByImageIDs(ctx, idsToDelete); deleteErr != nil {
		slog.WarnContext(ctx, "failed to delete vulnerability scan records", "count", len(idsToDelete), "error", deleteErr)
	}
	if _, orphanErr := s.vulnerabilityService.CleanupOrphanedScanRecords(ctx); orphanErr != nil {
		slog.WarnContext(ctx, "failed to clean up orphaned vulnerability scan records", "error", orphanErr)
	}
}

func (s *ImageService) PullImage(ctx context.Context, imageName string, progressWriter io.Writer, user types.Actor, externalCreds []types.ContainerRegistryCredential) error {
	dockerClient, err := s.dockerService.GetClient(ctx)
	if err != nil {
		s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
			Type:          eventInternal.EventTypeImageError,
			ResourceType:  "image",
			ResourceName:  imageName,
			UserID:        user.ID,
			Username:      user.Username,
			EnvironmentID: "0",
			Metadata:      database.JSON{"action": "pull"},
		}, err)
		return fmt.Errorf("failed to connect to Docker: %w", err)
	}

	slog.DebugContext(ctx, "Attempting to pull image", "image", imageName, "externalCredCount", len(externalCreds))

	defer s.eventService.BeginDockerResourceSuppressionWindow("image", "", imageName)()
	var streamErr, rejectedErr error
	for pullOptions := range s.PullOptionsWithAuth(ctx, imageName, externalCreds) {
		logWriter := docker.NewLogLineWriter(progressWriter)
		err, streamErr = imageref.Pull(ctx, dockerClient, imageName, pullOptions, logWriter)
		_ = logWriter.Close()
		attemptErr := errors.Join(err, streamErr)
		if !ShouldRetryAnonymousPull(pullOptions, attemptErr) {
			if attemptErr != nil && pullOptions.RegistryAuth == "" && rejectedErr != nil {
				err, streamErr = rejectedErr, nil
			}
			break
		}
		slog.WarnContext(ctx, "Docker ImagePull failed with registry auth; trying the next credential", "image", imageName, "error", attemptErr.Error())
		if rejectedErr == nil {
			rejectedErr = attemptErr
		}
	}
	if err != nil {
		slog.ErrorContext(ctx, "Docker ImagePull failed", "image", imageName, "error", err.Error())
		s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
			Type:          eventInternal.EventTypeImageError,
			ResourceType:  "image",
			ResourceName:  imageName,
			UserID:        user.ID,
			Username:      user.Username,
			EnvironmentID: "0",
			Metadata:      database.JSON{"action": "pull"},
		}, err)
		return fmt.Errorf("failed to initiate image pull for %s: %w", imageName, err)
	}

	if streamErr != nil {
		if errors.Is(streamErr, context.Canceled) || strings.Contains(streamErr.Error(), "context canceled") {
			slog.DebugContext(ctx, "image pull stream canceled", "image", imageName, "err", streamErr)
			s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
				Type:          eventInternal.EventTypeImageError,
				ResourceType:  "image",
				ResourceName:  imageName,
				UserID:        user.ID,
				Username:      user.Username,
				EnvironmentID: "0",
				Metadata:      database.JSON{"action": "pull", "step": "canceled"},
			}, streamErr)
			return fmt.Errorf("image pull stream canceled for %s: %w", imageName, streamErr)
		}
		s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
			Type:          eventInternal.EventTypeImageError,
			ResourceType:  "image",
			ResourceName:  imageName,
			UserID:        user.ID,
			Username:      user.Username,
			EnvironmentID: "0",
			Metadata:      database.JSON{"action": "pull", "step": "read_stream"},
		}, streamErr)
		return fmt.Errorf("error reading image pull stream for %s: %w", imageName, streamErr)
	}

	slog.DebugContext(ctx, "image pull stream completed", "image", imageName)

	if logErr := s.eventService.LogResourceEvent(ctx, eventInternal.ResourceEvent{
		Type:          eventInternal.EventTypeImagePull,
		ResourceType:  "image",
		ResourceName:  imageName,
		UserID:        user.ID,
		Username:      user.Username,
		EnvironmentID: "0",
		Metadata: database.JSON{
			"action":    "pull",
			"imageName": imageName,
		},
	}); logErr != nil {
		slog.WarnContext(ctx, "could not log image pull action", "err", logErr, "image", imageName)
	}
	if recordImagePullErr := s.registryService.RecordImagePull(ctx, imageName); recordImagePullErr != nil {
		slog.WarnContext(ctx, "failed to record registry pull count", "image", imageName, "error", recordImagePullErr)
	}

	return nil
}

func (s *ImageService) Pull(ctx context.Context, req PullRequest) error {
	pullCtx, cancel := context.WithTimeout(ctx, timeouts.GetDuration(s.settingsService.GetSettingsConfig().DockerImagePullTimeout.AsInt(), timeouts.DefaultDockerImagePull))
	defer cancel()

	pull := func(ctx context.Context) error {
		if req.Pulled {
			return nil
		}
		return s.PullImage(ctx, req.Ref, req.Progress, req.User, req.Credentials)
	}
	pullErr := func() error {
		if req.Tag == "" || req.Tag == req.Ref {
			return pull(pullCtx)
		}
		// A digest pull is tagged back to the reference the caller selected.
		dockerClient, clientErr := s.dockerService.GetClient(pullCtx)
		if clientErr != nil {
			return clientErr
		}
		return imageref.PullAsTag(pullCtx, dockerClient, req.Ref, req.Tag, pull)
	}()
	if pullErr != nil {
		if errors.Is(pullCtx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("image pull timed out for %s (increase DOCKER_IMAGE_PULL_TIMEOUT or setting): %w", req.Ref, context.DeadlineExceeded)
		}
		return fmt.Errorf("failed to pull image %s: %w", req.Ref, pullErr)
	}

	// Reconcile on the caller's context so a late pull still clears its update records (#4306).
	if reconcileErr := s.imageUpdateService.MarkImageRefUpToDateAfterPull(ctx, cmp.Or(req.Tag, req.Ref)); reconcileErr != nil {
		slog.WarnContext(ctx, "failed to reconcile pulled image update state", "image", cmp.Or(req.Tag, req.Ref), "error", reconcileErr)
	}
	return nil
}

func (s *ImageService) RemoteDigest(ctx context.Context, imageRef string, credentials []types.ContainerRegistryCredential) (string, error) {
	digestCtx, cancel := context.WithTimeout(ctx, timeouts.GetDuration(s.settingsService.GetSettingsConfig().RegistryTimeout.AsInt(), timeouts.DefaultRegistry))
	defer cancel()

	result, err := s.registryService.InspectImageDigest(digestCtx, imageRef, credentials)
	if err != nil {
		return "", err
	}
	return kit.FromPtr(result).Digest, nil
}

func (s *ImageService) TagImage(ctx context.Context, source string, req types.ImageTagRequest, user types.Actor) error {
	source = strings.TrimSpace(source)
	repository := strings.TrimSpace(req.Repository)
	tag := strings.TrimSpace(req.Tag)
	if source == "" {
		return errors.New("image name is required")
	}
	if repository == "" {
		return errors.New("repository is required")
	}

	target := kit.Ternary(tag != "", repository+":"+tag, repository)

	s.tagMu.Lock()
	defer s.tagMu.Unlock()

	defer s.eventService.BeginDockerResourceSuppressionWindow("image", "", target)()
	_, err := s.dockerService.Call(ctx, dockerInternal.TimeoutImage, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ImageTagResult, error) {
		return dockerClient.ImageTag(ctx, mobyClient.ImageTagOptions{Source: source, Target: target})
	})
	if err != nil {
		s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
			Type:          eventInternal.EventTypeImageError,
			ResourceType:  "image",
			ResourceName:  source,
			UserID:        user.ID,
			Username:      user.Username,
			EnvironmentID: "0",
			Metadata:      database.JSON{"action": "tag", "target": target},
		}, err)
		return fmt.Errorf("failed to tag image: %w", err)
	}

	if logErr := s.eventService.LogResourceEvent(ctx, eventInternal.ResourceEvent{
		Type:          eventInternal.EventTypeImageTag,
		ResourceType:  "image",
		ResourceName:  source,
		UserID:        user.ID,
		Username:      user.Username,
		EnvironmentID: "0",
		Metadata: database.JSON{
			"action":     "tag",
			"imageName":  source,
			"repository": repository,
			"tag":        tag,
			"target":     target,
		},
	}); logErr != nil {
		slog.WarnContext(ctx, "could not log image tag action", "err", logErr, "image", source, "target", target)
	}

	return nil
}

func (s *ImageService) UntagImage(ctx context.Context, imageID, target string, user types.Actor) error {
	s.tagMu.Lock()
	defer s.tagMu.Unlock()

	inspected, err := s.inspectImage(ctx, target)
	if err != nil {
		return fmt.Errorf("failed to inspect image tag: %w", err)
	}
	tags, _ := imageref.SplitRepositoryReferences(inspected.RepoTags, nil)
	if inspected.ID != imageID || !slices.Contains(tags, target) {
		return common.Classify(common.ErrNotFound, fmt.Errorf("image %s has no tag %s", imageID, target))
	}
	if len(tags) == 1 {
		return common.ErrImageLastTag
	}

	defer s.eventService.BeginDockerResourceSuppressionWindow("image", imageID, target)()
	removed, err := s.dockerService.Call(ctx, dockerInternal.TimeoutImage, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ImageRemoveResult, error) {
		return dockerClient.ImageRemove(ctx, target, mobyClient.ImageRemoveOptions{})
	})
	if err != nil {
		s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
			Type:          eventInternal.EventTypeImageError,
			ResourceType:  "image",
			ResourceID:    imageID,
			ResourceName:  target,
			UserID:        user.ID,
			Username:      user.Username,
			EnvironmentID: "0",
			Metadata:      database.JSON{"action": "untag"},
		}, err)
		return fmt.Errorf("failed to remove image tag: %w", err)
	}

	if named, parseErr := reference.ParseNormalizedNamed(target); parseErr == nil {
		record := s.db.WithContext(ctx).Where("id = ? AND repository || ':' || tag = ?", imageID, reference.FamiliarString(named))
		if recordErr := record.Delete(&imageupdateInternal.ImageUpdateRecord{}).Error; recordErr != nil {
			slog.WarnContext(ctx, "failed to delete update record of removed image tag", "image", imageID, "target", target, "error", recordErr)
		}
	}
	s.CleanupRemovedImages(ctx, removed.Items)

	if logErr := s.eventService.LogResourceEvent(ctx, eventInternal.ResourceEvent{
		Type:          eventInternal.EventTypeImageUntag,
		ResourceType:  "image",
		ResourceID:    imageID,
		ResourceName:  target,
		UserID:        user.ID,
		Username:      user.Username,
		EnvironmentID: "0",
		Metadata:      database.JSON{"action": "untag"},
	}); logErr != nil {
		slog.WarnContext(ctx, "could not log image untag action", "err", logErr, "image", imageID, "target", target)
	}

	return nil
}

func (s *ImageService) GetImageHistory(ctx context.Context, imageName string) ([]types.ImageHistoryItem, error) {
	imageName = strings.TrimSpace(imageName)
	if imageName == "" {
		return nil, errors.New("image name is required")
	}

	result, err := s.dockerService.Call(ctx, dockerInternal.TimeoutImage, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ImageHistoryResult, error) {
		return dockerClient.ImageHistory(ctx, imageName)
	})
	if err != nil {
		return nil, fmt.Errorf("failed to get image history: %w", err)
	}

	items := make([]types.ImageHistoryItem, 0, len(result.Items))
	for _, item := range result.Items {
		items = append(items, types.ImageHistoryItem{
			ID:        item.ID,
			Created:   item.Created,
			CreatedBy: item.CreatedBy,
			Tags:      item.Tags,
			Size:      item.Size,
			Comment:   item.Comment,
		})
	}
	return items, nil
}

func (s *ImageService) SearchImages(ctx context.Context, term string) ([]types.ImageSearchResult, error) {
	term = strings.TrimSpace(term)
	if term == "" {
		return nil, errors.New("search term is required")
	}

	result, err := s.dockerService.Call(ctx, dockerInternal.TimeoutImage, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ImageSearchResult, error) {
		return dockerClient.ImageSearch(ctx, term, mobyClient.ImageSearchOptions{})
	})
	if err != nil {
		return nil, fmt.Errorf("failed to search images: %w", err)
	}

	items := make([]types.ImageSearchResult, 0, len(result.Items))
	for _, item := range result.Items {
		items = append(items, types.ImageSearchResult{
			Name:        item.Name,
			Description: item.Description,
			StarCount:   item.StarCount,
			Official:    item.IsOfficial,
		})
	}
	return items, nil
}

func (s *ImageService) ExportImage(ctx context.Context, imageName string) (io.ReadCloser, error) {
	imageName = strings.TrimSpace(imageName)
	if imageName == "" {
		return nil, errors.New("image name is required")
	}

	dockerClient, err := s.dockerService.GetClient(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to Docker: %w", err)
	}

	reader, err := dockerClient.ImageSave(ctx, []string{imageName})
	if err != nil {
		return nil, fmt.Errorf("failed to export image: %w", err)
	}
	return reader, nil
}

func (s *ImageService) LoadImageFromReader(ctx context.Context, reader io.Reader, fileName string, user types.Actor, maxSizeBytes int64) (*types.ImageLoadResult, error) {
	limitedReader := &uploadLimitReader{reader: reader, remaining: maxSizeBytes + 1}

	dockerClient, err := s.dockerService.GetClient(ctx)
	if err != nil {
		s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
			Type:          eventInternal.EventTypeImageError,
			ResourceType:  "image",
			ResourceName:  fileName,
			UserID:        user.ID,
			Username:      user.Username,
			EnvironmentID: "0",
			Metadata:      database.JSON{"action": "load"},
		}, err)
		return nil, fmt.Errorf("failed to connect to Docker: %w", err)
	}

	loadResp, err := dockerClient.ImageLoad(ctx, limitedReader)
	if err != nil {
		if limitedReader.exceeded.Load() {
			return nil, common.Classify(common.ErrBadRequest, fmt.Errorf("file size exceeds maximum allowed size of %d MB", maxSizeBytes/(1024*1024)))
		}
		s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
			Type:          eventInternal.EventTypeImageError,
			ResourceType:  "image",
			ResourceName:  fileName,
			UserID:        user.ID,
			Username:      user.Username,
			EnvironmentID: "0",
			Metadata:      database.JSON{"action": "load", "file": fileName},
		}, err)
		return nil, fmt.Errorf("failed to load image from tar: %w", err)
	}
	defer func() { _ = loadResp.Close() }()

	var responseBuilder strings.Builder
	streamErr := docker.RenderJSONMessageStream(loadResp, &responseBuilder)
	if streamErr != nil && limitedReader.exceeded.Load() {
		return nil, common.Classify(common.ErrBadRequest, fmt.Errorf("file size exceeds maximum allowed size of %d MB", maxSizeBytes/(1024*1024)))
	}
	if streamErr != nil {
		s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
			Type:          eventInternal.EventTypeImageError,
			ResourceType:  "image",
			ResourceName:  fileName,
			UserID:        user.ID,
			Username:      user.Username,
			EnvironmentID: "0",
			Metadata: database.JSON{
				"action": "load",
				"file":   fileName,
				"step":   "read_response",
			},
		}, streamErr)
		return nil, fmt.Errorf("failed to read load response: %w", streamErr)
	}

	if logErr := s.eventService.LogResourceEvent(ctx, eventInternal.ResourceEvent{
		Type:          eventInternal.EventTypeImageLoad,
		ResourceType:  "image",
		ResourceName:  fileName,
		UserID:        user.ID,
		Username:      user.Username,
		EnvironmentID: "0",
		Metadata: database.JSON{
			"action":   "load",
			"fileName": fileName,
		},
	}); logErr != nil {
		slog.WarnContext(ctx, "could not log image load action", "err", logErr, "file", fileName)
	}

	return &types.ImageLoadResult{Stream: responseBuilder.String()}, nil
}

func (r *uploadLimitReader) Read(p []byte) (int, error) {
	if r.remaining <= 0 {
		r.exceeded.Store(true)
		return 0, errImageUploadTooLarge
	}
	n, err := r.reader.Read(p[:min(int64(len(p)), r.remaining)])
	r.remaining -= int64(n)
	if r.remaining <= 0 {
		r.exceeded.Store(true)
		return n, errImageUploadTooLarge
	}
	return n, err
}

func (s *ImageService) RequireLocalImage(ctx context.Context, ref, expectedID string) error {
	id, err := s.LocalImageID(ctx, ref)
	if err != nil {
		return fmt.Errorf("inspect local image %s: %w", ref, err)
	}
	if expectedID == "" || id != expectedID {
		return common.Classify(common.ErrConflict, fmt.Errorf("local image %s no longer matches the verified patch", ref))
	}
	return nil
}

func (s *ImageService) inspectImage(ctx context.Context, imageName string) (mobyClient.ImageInspectResult, error) {
	if common.HasDotSegment(imageName) {
		return mobyClient.ImageInspectResult{}, common.ErrDotSegmentReference
	}
	return s.dockerService.Call(ctx, dockerInternal.TimeoutImage, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.ImageInspectResult, error) {
		return dockerClient.ImageInspect(ctx, imageName)
	})
}

func (s *ImageService) LocalImageID(ctx context.Context, imageName string) (string, error) {
	inspect, err := s.inspectImage(ctx, imageName)
	if err != nil {
		return "", err
	}
	return inspect.ID, nil
}

func (s *ImageService) InspectLocalImage(ctx context.Context, imageName string) (bool, time.Time, error) {
	inspect, err := s.inspectImage(ctx, imageName)
	if errdefs.IsNotFound(err) {
		return false, time.Time{}, nil
	}
	if err != nil {
		return false, time.Time{}, fmt.Errorf("failed to inspect image %s: %w", imageName, err)
	}
	return true, inspect.Metadata.LastTagTime, nil
}

func (s *ImageService) PullOptionsWithAuth(ctx context.Context, imageRef string, externalCreds []types.ContainerRegistryCredential) iter.Seq[mobyClient.ImagePullOptions] {
	return func(yield func(mobyClient.ImagePullOptions) bool) {
		usableCreds := slices.DeleteFunc(slices.Clone(externalCreds), func(cred types.ContainerRegistryCredential) bool {
			return !cred.Enabled || cred.Username == "" || cred.Token == ""
		})
		matchingCreds, err := registry.MatchingForImage(imageRef, usableCreds, func(cred types.ContainerRegistryCredential) string { return cred.URL })
		if err != nil {
			slog.WarnContext(ctx, "Failed to match external credentials for image pull", "image", imageRef, "error", err)
		}
		for _, cred := range matchingCreds {
			authStr, encodeErr := registry.EncodeAuthHeader(cred.Username, cred.Token, registry.NormalizeRegistryURL(cred.URL))
			if encodeErr != nil {
				slog.WarnContext(ctx, "Failed to create auth header for image pull", "image", imageRef, "error", encodeErr)
				continue
			}
			if !yield(mobyClient.ImagePullOptions{RegistryAuth: authStr}) {
				return
			}
		}

		for authStr, authErr := range s.registryService.GetRegistryAuthsForImage(ctx, imageRef) {
			if authErr != nil {
				slog.WarnContext(ctx, "Failed to get registry credentials for image pull", "image", imageRef, "error", authErr)
				break
			}
			if !yield(mobyClient.ImagePullOptions{RegistryAuth: authStr}) {
				return
			}
		}
		yield(mobyClient.ImagePullOptions{})
	}
}

func ShouldRetryAnonymousPull(pullOptions mobyClient.ImagePullOptions, pullErr error) bool {
	if pullOptions.RegistryAuth == "" || pullErr == nil {
		return false
	}
	return slices.ContainsFunc([]string{
		"unauthorized",
		"authentication required",
		"incorrect username or password",
		"no basic auth credentials",
		"denied",
	}, func(indicator string) bool { return strings.Contains(strings.ToLower(pullErr.Error()), indicator) })
}

func IsHelperImage(tags []string) bool {
	return slices.Contains(tags, rustic.DefaultImage) || slices.ContainsFunc(tags, volumes.IsToolsImage)
}

func agedImageTags(ctx context.Context, dockerClient *mobyClient.Client, until string) (map[string]int, map[string][]string, error) {
	aged, err := dockerClient.ImageList(ctx, mobyClient.ImageListOptions{Filters: make(mobyClient.Filters).Add("until", until)})
	if err != nil {
		return nil, nil, err
	}
	agedCounts := make(map[string]int, len(aged.Items))
	agedTags := make(map[string][]string, len(aged.Items))
	for _, img := range aged.Items {
		agedCounts[img.ID] = len(img.RepoTags)
		for _, ref := range img.RepoTags {
			if !strings.Contains(ref, "@") {
				agedTags[img.ID] = append(agedTags[img.ID], ref)
			}
		}
	}
	return agedCounts, agedTags, nil
}

func removeImageRefs(ctx context.Context, dockerClient *mobyClient.Client, names []string) ([]mobyImage.DeleteResponse, error) {
	var deleted []mobyImage.DeleteResponse
	for _, ref := range names {
		removed, err := dockerClient.ImageRemove(ctx, ref, mobyClient.ImageRemoveOptions{PruneChildren: true})
		if errdefs.IsConflict(err) || errdefs.IsNotFound(err) {
			slog.WarnContext(ctx, "could not remove image during prune", "image", ref, "error", err)
			break
		}
		if err != nil {
			return deleted, err
		}
		deleted = append(deleted, removed.Items...)
	}
	return deleted, nil
}

func (s *ImageService) PruneImages(ctx context.Context, options types.PruneImagesOptions) (*mobyImage.PruneReport, error) {
	dockerClient, err := s.dockerService.GetClient(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to prune images: %w", err)
	}
	serverUntil := options.Mode == types.PruneImageModeOlderThan && compat.IsDockerAPIVersionAtLeast(dockerClient.ClientVersion(), "1.44")
	cutoff, err := func() (time.Time, error) {
		switch options.Mode {
		case types.PruneImageModeNone:
			return time.Time{}, errors.New("image prune mode none is not allowed")
		case types.PruneImageModeDangling, types.PruneImageModeAll:
			return time.Time{}, nil
		case types.PruneImageModeOlderThan:
			if strings.TrimSpace(options.Until) == "" {
				return time.Time{}, errors.New("image prune mode olderThan requires until")
			}
			if serverUntil {
				return time.Time{}, nil
			}
			return dockerInternal.PruneCutoff(options.Until, s.config.GetLocation())
		default:
			return time.Time{}, fmt.Errorf("unsupported image prune mode: %s", options.Mode)
		}
	}()
	if err != nil {
		return nil, err
	}

	listed, err := dockerClient.ImageList(ctx, mobyClient.ImageListOptions{SharedSize: s.settingsService.IsFeatureEnabled(ctx, types.FeatureDockerDiskUsage)})
	if err != nil {
		return nil, fmt.Errorf("failed to prune images: %w", err)
	}
	var agedCounts map[string]int
	var agedTags map[string][]string
	if serverUntil {
		agedCounts, agedTags, err = agedImageTags(ctx, dockerClient, options.Until)
		if err != nil {
			return nil, fmt.Errorf("failed to prune images: %w", err)
		}
	}
	containers, err := s.dockerService.ListContainers(ctx, true)
	if err != nil {
		return nil, fmt.Errorf("failed to prune images: %w", err)
	}
	inUse := dockerInternal.InUseImageIDs(containers)
	var report mobyImage.PruneReport
	for _, img := range listed.Items {
		var tags []string
		for _, tag := range img.RepoTags {
			if tag != "<none>:<none>" {
				tags = append(tags, tag)
			}
		}
		agedCount, aged := agedCounts[img.ID]
		if _, used := inUse[img.ID]; used || IsHelperImage(tags) ||
			(options.Mode == types.PruneImageModeDangling && len(tags) > 0) || (serverUntil && !aged) ||
			(!cutoff.IsZero() && !time.Unix(img.Created, 0).Before(cutoff)) {
			continue
		}
		removeRefs := kit.Ternary(len(tags) > 1, tags, []string{img.ID})
		if serverUntil && agedCount < len(tags) {
			removeRefs = agedTags[img.ID]
		}
		removed, removeErr := removeImageRefs(ctx, dockerClient, removeRefs)
		report.ImagesDeleted = append(report.ImagesDeleted, removed...)
		for _, deleted := range removed {
			if deleted.Deleted == img.ID {
				report.SpaceReclaimed += uint64(img.Size - max(img.SharedSize, 0))
			}
		}
		if removeErr != nil {
			err = fmt.Errorf("failed to prune images: %w", removeErr)
			break
		}
	}

	s.CleanupRemovedImages(ctx, report.ImagesDeleted)
	if err != nil {
		return nil, err
	}

	if logErr := s.eventService.LogResourceEvent(ctx, eventInternal.ResourceEvent{
		Type:          eventInternal.EventTypeImageDelete,
		ResourceType:  "image",
		ResourceName:  "bulk_prune",
		UserID:        types.SystemUser.ID,
		Username:      types.SystemUser.Username,
		EnvironmentID: "0",
		Metadata: database.JSON{
			"action":         "prune",
			"mode":           options.Mode,
			"until":          options.Until,
			"imagesDeleted":  len(report.ImagesDeleted),
			"spaceReclaimed": report.SpaceReclaimed,
		},
	}); logErr != nil {
		slog.WarnContext(ctx, "could not log image prune action", "err", logErr)
	}

	return &report, nil
}

func (s *ImageService) GetUpdateInfoByImageIDs(ctx context.Context, imageIDs []string) (map[string]*types.ImageUpdateInfo, error) {
	if len(imageIDs) == 0 {
		return make(map[string]*types.ImageUpdateInfo), nil
	}

	var updateRecords []imageupdateInternal.ImageUpdateRecord
	if err := s.db.WithContext(ctx).Where("container_id = ? AND project_id = ? AND id IN ?", "", "", imageIDs).Find(&updateRecords).Error; err != nil {
		return nil, fmt.Errorf("failed to fetch update records: %w", err)
	}

	result := make(map[string]*types.ImageUpdateInfo, len(updateRecords))
	for i := range updateRecords {
		result[updateRecords[i].ID] = updateRecords[i].UpdateInfo()
	}

	return result, nil
}

func (s *ImageService) GetUpdateInfoByContainers(ctx context.Context, containers []mobyContainer.Summary) (map[string]*types.ImageUpdateInfo, error) {
	result := make(map[string]*types.ImageUpdateInfo)
	if len(containers) == 0 {
		return result, nil
	}
	digestImageIDs := make(map[string]string, len(containers))
	digestImageRefs := make(map[string]string, len(containers))
	tagContainerIDs := make([]string, 0, len(containers))
	policies := make(map[string]string, len(containers))
	ctx = buildInternal.WithSourceBuildCache(ctx)
	for _, cnt := range containers {
		if cnt.ID == "" || imageref.IsUpdateCheckDisabled(cnt.Labels) {
			continue
		}
		policy, policyErr := tagpolicy.Resolve(cnt.Image, s.buildService.TagPolicy(ctx, cnt.Image, cnt.Labels))
		if policyErr == nil && policy.Strategy == "digest" {
			if imageID := strings.TrimSpace(cnt.ImageID); imageID != "" {
				digestImageIDs[cnt.ID] = imageID
				digestImageRefs[cnt.ID] = refs.NormalizeImageUpdateRef(cnt.Image)
			}
			continue
		}
		tagContainerIDs = append(tagContainerIDs, cnt.ID)
		policies[cnt.ID] = imageref.UpdatePolicyKey(cnt.Image, cnt.Labels)
	}

	if len(digestImageIDs) > 0 {
		imageIDs := kit.Unique(slices.Collect(maps.Values(digestImageIDs)))
		byImageID, err := s.GetUpdateInfoByImageIDs(ctx, imageIDs)
		if err != nil {
			return nil, err
		}
		var tagRecords []imageupdateInternal.ImageUpdateRecord
		if fetchErr := s.db.WithContext(ctx).Where("container_id = ? AND project_id = ? AND image_id IN ?", "", "", imageIDs).Find(&tagRecords).Error; fetchErr != nil {
			return nil, fmt.Errorf("failed to fetch image tag update records: %w", fetchErr)
		}
		for containerID, imageID := range digestImageIDs {
			if index := slices.IndexFunc(tagRecords, func(record imageupdateInternal.ImageUpdateRecord) bool {
				return record.ImageID == imageID && digestImageRefs[containerID] != "" &&
					refs.NormalizeImageUpdateRef(record.Repository+":"+record.Tag) == digestImageRefs[containerID]
			}); index >= 0 {
				result[containerID] = tagRecords[index].UpdateInfo()
				continue
			}
			if info := byImageID[imageID]; info != nil {
				// Each container gets its own copy so aggregation never mutates a shared record.
				result[containerID] = new(*info)
			}
		}
	}

	if len(tagContainerIDs) == 0 {
		return result, nil
	}
	var records []imageupdateInternal.ImageUpdateRecord
	if err := s.db.WithContext(ctx).Where("container_id IN ?", tagContainerIDs).Find(&records).Error; err != nil {
		return nil, fmt.Errorf("failed to fetch container update records: %w", err)
	}
	for i := range records {
		if records[i].PolicyKey == policies[records[i].ContainerID] {
			result[records[i].ContainerID] = records[i].UpdateInfo()
		}
	}
	return result, nil
}

func (s *ImageService) GetUpdateInfoByImageRefs(ctx context.Context, imageRefs []string) (map[string]*types.ImageUpdateInfo, error) {
	result := make(map[string]*types.ImageUpdateInfo)
	if len(imageRefs) == 0 {
		return result, nil
	}

	lookups := make([]imageRefUpdateLookup, 0, len(imageRefs))
	seenRefs := make(map[string]struct{}, len(imageRefs))
	for _, rawRef := range imageRefs {
		originalRef, tag, repositoryCandidates, ok := imageref.ParseUpdateLookup(rawRef)
		if !ok {
			continue
		}
		if _, exists := seenRefs[originalRef]; exists {
			continue
		}
		seenRefs[originalRef] = struct{}{}
		lookups = append(lookups, imageRefUpdateLookup{
			originalRef:          originalRef,
			tag:                  tag,
			repositoryCandidates: repositoryCandidates,
		})
	}
	if len(lookups) == 0 {
		return result, nil
	}

	repositoryCandidates := make([]string, 0)
	tags := make([]string, 0, len(lookups))
	for _, lookup := range lookups {
		tags = append(tags, lookup.tag)
		repositoryCandidates = slices.AppendSeq(repositoryCandidates, maps.Keys(lookup.repositoryCandidates))
	}
	repositoryCandidates, tags = kit.Unique(repositoryCandidates), kit.Unique(tags)

	if len(repositoryCandidates) == 0 || len(tags) == 0 {
		return result, nil
	}

	var updateRecords []imageupdateInternal.ImageUpdateRecord
	if err := s.db.WithContext(ctx).
		Where("container_id = ? AND project_id = ? AND tag IN ? AND repository IN ?", "", "", tags, repositoryCandidates).
		Order("check_time DESC").
		Find(&updateRecords).Error; err != nil {
		return nil, fmt.Errorf("failed to fetch update records by image refs: %w", err)
	}

	// index maps each repository and tag to the position of its latest record. Ties keep the
	// earliest position, matching the order the records were fetched in.
	index := make(map[imageUpdateRecordKey]int, len(updateRecords))
	for i := range updateRecords {
		key := imageUpdateRecordKey{
			repository: strings.TrimSpace(updateRecords[i].Repository),
			tag:        strings.ToLower(strings.TrimSpace(updateRecords[i].Tag)),
		}
		if existing, ok := index[key]; !ok || updateRecords[i].CheckTime.After(updateRecords[existing].CheckTime) {
			index[key] = i
		}
	}
	for _, lookup := range lookups {
		// Pick the latest record across the lookup's repository aliases; equal check times fall back to fetch order.
		latest := -1
		for repository := range lookup.repositoryCandidates {
			i, ok := index[imageUpdateRecordKey{repository: strings.TrimSpace(repository), tag: strings.ToLower(strings.TrimSpace(lookup.tag))}]
			if !ok {
				continue
			}
			switch {
			case latest == -1,
				updateRecords[i].CheckTime.After(updateRecords[latest].CheckTime),
				updateRecords[i].CheckTime.Equal(updateRecords[latest].CheckTime) && i < latest:
				latest = i
			}
		}
		if latest != -1 {
			result[lookup.originalRef] = updateRecords[latest].UpdateInfo()
		}
	}

	return result, nil
}

func (s *ImageService) CheckImageAccess(ctx context.Context, envID, perm, imageRef string) error {
	ps, ok := middleware.PermissionsFromContext(ctx)
	if !ok || ps.AllowsResource(perm, envID, authz.ResourceTypeImage, imageRef) {
		return nil
	}
	inspected, err := s.inspectImage(ctx, imageRef)
	if err != nil {
		return huma.Error403Forbidden("permission denied: " + perm)
	}
	repoTags, repoDigests := imageref.SplitRepositoryReferences(inspected.RepoTags, inspected.RepoDigests)
	return middleware.RequireImagePermission(ctx, s.db, middleware.ImageAccessInput{
		EnvID:       envID,
		Permission:  perm,
		ImageID:     inspected.ID,
		RepoTags:    repoTags,
		RepoDigests: repoDigests,
	})
}

func (s *ImageService) ListImagesPaginated(ctx context.Context, params pagination.QueryParams) ([]types.ImageSummary, pagination.Response, error) {
	var (
		dockerImages []mobyImage.Summary
		containers   []mobyContainer.Summary
	)

	g, groupCtx := errgroup.WithContext(ctx)

	g.Go(func() (workerErr error) {
		defer concurrency.RecoverToError(&workerErr, "image worker")

		imageList, err := s.dockerService.ListImages(groupCtx)
		if err != nil {
			return fmt.Errorf("failed to list Docker images: %w", err)
		}
		dockerImages = imageList
		return nil
	})

	g.Go(func() (workerErr error) {
		defer concurrency.RecoverToError(&workerErr, "image worker")

		containerList, err := s.dockerService.ListContainers(groupCtx, false)
		if err != nil {
			return fmt.Errorf("failed to list containers: %w", err)
		}
		containers = containerList
		return nil
	})

	if err := g.Wait(); err != nil {
		return nil, pagination.Response{}, err
	}

	if allowedRefs, unrestricted, permErr := middleware.AllowedProjectImageRefs(ctx, s.db, types.LocalDockerEnvironmentID, authz.PermImagesList); permErr != nil {
		return nil, pagination.Response{}, permErr
	} else if !unrestricted {
		ps, _ := middleware.PermissionsFromContext(ctx)
		dockerImages = slices.DeleteFunc(slices.Clone(dockerImages), func(img mobyImage.Summary) bool {
			return !middleware.ImagePermitted(ps, middleware.ImageAccessInput{
				EnvID:       types.LocalDockerEnvironmentID,
				Permission:  authz.PermImagesList,
				ImageID:     img.ID,
				RepoTags:    img.RepoTags,
				RepoDigests: img.RepoDigests,
				AllowedRefs: allowedRefs,
			})
		})
	}

	imageIDs := make([]string, 0, len(dockerImages))
	for _, img := range dockerImages {
		imageIDs = append(imageIDs, img.ID)
	}

	vulnerabilityMap, err := func() (map[string]*types.VulnerabilityScanSummary, error) {
		if len(imageIDs) == 0 {
			return nil, nil
		}
		return s.vulnerabilityService.GetScanSummariesByImageIDs(ctx, imageIDs)
	}()
	if err != nil {
		return nil, pagination.Response{}, err
	}

	pageFirst := params.Limit > 0 && strings.TrimSpace(params.Filters["updates"]) == ""
	var updates map[string]*imageupdateInternal.ImageUpdateRecord
	if !pageFirst {
		updates, err = s.loadImageUpdateMap(ctx, imageIDs)
		if err != nil {
			return nil, pagination.Response{}, err
		}
	}

	result := s.getImagePaginationConfig().SearchOrderAndPaginate(MapDockerImagesToDTOs(
		dockerImages,
		containers,
		BuildVolumeUsageMap(containers, s.BuildProjectIDMap(ctx, containers)),
		updates,
		vulnerabilityMap,
	), params)
	if pageFirst {
		pageIDs := imageIDs[:len(result.Items)]
		for i := range result.Items {
			pageIDs[i] = result.Items[i].ID
		}
		updates, err = s.loadImageUpdateMap(ctx, pageIDs)
		if err != nil {
			return nil, pagination.Response{}, err
		}
		for i := range result.Items {
			if record := updates[result.Items[i].ID]; record != nil {
				result.Items[i].UpdateInfo = record.UpdateInfo() // keep: enriches the paginated rows in place
			}
		}
	}

	return result.Items, pagination.BuildResponse(result.TotalCount, result.TotalAvailable, params), nil
}

func (s *ImageService) AggregateImages(ctx context.Context, params pagination.QueryParams) (types.ImageListResponse, error) {
	collection, err := httpx.CollectEnvironments[types.ImageListResponse](ctx, url.Values{"start": {"0"}, "limit": {"-1"}})
	if err != nil {
		return types.ImageListResponse{}, err
	}

	pages := make([]pagination.EnvironmentPage[types.ImageSummary], 0, len(collection.Results))
	for _, result := range collection.Results {
		pages = append(pages, pagination.EnvironmentPage[types.ImageSummary]{
			Environment:    result.Environment,
			Items:          result.Value.Data,
			TotalAvailable: cmp.Or(result.Value.Pagination.GrandTotalItems, result.Value.Pagination.TotalItems),
		})
	}
	data, resp := pagination.MergeEnvironmentPages(s.getImagePaginationConfig(), pages, params)

	return types.ImageListResponse{
		Success:    true,
		Data:       data,
		Pagination: handlerutil.PaginationResponse(resp),
		MaxImageUploadSize: func() int {
			if len(collection.Results) == 0 {
				return 0
			}
			return collection.Results[0].Value.MaxImageUploadSize
		}(),
		FailedEnvironments: collection.Failures,
	}, nil
}

func (s *ImageService) AggregateImageCounts(ctx context.Context) (types.ApiResponse[types.ImageUsageCounts], error) {
	return httpx.CollectEnvironmentData(ctx, nil, func(environments []types.EnvironmentData[types.ImageUsageCounts]) types.ImageUsageCounts {
		var counts types.ImageUsageCounts
		for _, environment := range environments {
			counts = types.ImageUsageCounts{
				Inuse:              counts.Inuse + environment.Data.Inuse,
				Unused:             counts.Unused + environment.Data.Unused,
				Total:              counts.Total + environment.Data.Total,
				HardenedEndingSoon: counts.HardenedEndingSoon + environment.Data.HardenedEndingSoon,
				HardenedEndOfLife:  counts.HardenedEndOfLife + environment.Data.HardenedEndOfLife,
				TotalSize:          counts.TotalSize + environment.Data.TotalSize,
			}
		}
		return counts
	})
}

func (s *ImageService) AggregatePruneImages(ctx context.Context) (types.ApiResponse[types.ImagePruneReport], error) {
	if scope, ok := httpx.EnvironmentScopeFromContext(ctx); ok && scope.Timeout == 0 {
		ctx = httpx.WithEnvironmentScope(ctx, &httpx.EnvironmentScope{ //exhaustruct:enforce
			Handler: scope.Handler,
			Request: scope.Request,
			Resolve: scope.Resolve,
			Path:    scope.Path,
			IDs:     scope.IDs,
			Body:    scope.Body,
			Timeout: timeouts.DefaultDockerDiskUsage,
		})
	}
	return httpx.CollectEnvironmentData(ctx, nil, func(environments []types.EnvironmentData[types.ImagePruneReport]) types.ImagePruneReport {
		report := types.ImagePruneReport{ImagesDeleted: []string{}}
		for _, environment := range environments {
			report = types.ImagePruneReport{
				ImagesDeleted:  slices.Concat(report.ImagesDeleted, environment.Data.ImagesDeleted),
				SpaceReclaimed: report.SpaceReclaimed + environment.Data.SpaceReclaimed,
			}
		}
		return report
	})
}

func (s *ImageService) BuildProjectIDMap(ctx context.Context, containers []mobyContainer.Summary) map[string]string {
	projectIDs := make(map[string]string)
	projectNameSet := make(map[string]struct{})
	for _, c := range containers {
		if projectName := docker.ComposeProjectLabel(c.Labels); projectName != "" {
			projectNameSet[projectName] = struct{}{}
		}
	}
	if len(projectNameSet) == 0 {
		return projectIDs
	}

	stale, _ := s.projectIDCache.Peek(struct{}{})
	byName, _, err := s.projectIDCache.GetOrLoad(struct{}{}, func(struct{}) (map[string]string, bool, error) {
		var projects []struct {
			ID   string
			Name string
		}
		if err := s.db.WithContext(ctx).Table("projects").Select("id", "name").Find(&projects).Error; err != nil {
			return nil, false, err
		}

		loaded := make(map[string]string, len(projects))
		for _, project := range projects {
			loaded[project.Name] = project.ID
		}
		return loaded, true, nil
	})
	if err != nil {
		slog.WarnContext(ctx, "failed to load project ID map", "error", err)
	}
	all := kit.Ternary(err != nil, stale, byName)
	for name := range projectNameSet {
		if id, ok := all[name]; ok {
			projectIDs[name] = id
		}
	}
	return projectIDs
}

func BuildVolumeUsageMap(containers []mobyContainer.Summary, projectIDByName map[string]string) map[string][]types.ImageUsedBy {
	usageMap := make(map[string][]types.ImageUsedBy)
	projectSeen := make(map[string]map[string]bool)
	containerSeen := make(map[string]map[string]bool)

	for _, c := range containers {
		if c.ImageID == "" {
			continue
		}

		projectName := docker.ComposeProjectLabel(c.Labels)

		if projectName != "" {
			if projectSeen[c.ImageID] == nil {
				projectSeen[c.ImageID] = make(map[string]bool)
			}
			if !projectSeen[c.ImageID][projectName] {
				usageMap[c.ImageID] = append(usageMap[c.ImageID], types.ImageUsedBy{
					Type: "project",
					Name: projectName,
					ID:   projectIDByName[projectName],
				})
				projectSeen[c.ImageID][projectName] = true
			}
			continue
		}

		if containerSeen[c.ImageID] == nil {
			containerSeen[c.ImageID] = make(map[string]bool)
		}
		if !containerSeen[c.ImageID][c.ID] {
			usageMap[c.ImageID] = append(usageMap[c.ImageID], types.ImageUsedBy{
				Type: "container",
				Name: cmp.Or(docker.ContainerNameFromNames(c.Names), c.ID),
				ID:   c.ID,
			})
			containerSeen[c.ImageID][c.ID] = true
		}
	}

	return usageMap
}

func (s *ImageService) loadImageUpdateMap(ctx context.Context, imageIDs []string) (map[string]*imageupdateInternal.ImageUpdateRecord, error) {
	if len(imageIDs) == 0 {
		return nil, nil
	}
	var records []imageupdateInternal.ImageUpdateRecord
	if err := s.db.WithContext(ctx).Where("id IN ? OR image_id IN ?", imageIDs, imageIDs).Find(&records).Error; err != nil {
		return nil, fmt.Errorf("failed to fetch image update records: %w", err)
	}
	return buildUpdateMap(records), nil
}

func buildUpdateMap(records []imageupdateInternal.ImageUpdateRecord) map[string]*imageupdateInternal.ImageUpdateRecord {
	updateMap := make(map[string]*imageupdateInternal.ImageUpdateRecord, len(records))
	for i := range records {
		if records[i].ContainerID == "" {
			updateMap[records[i].ID] = &records[i]
		}
	}
	unblocked := map[string]bool{}
	for _, record := range records {
		if record.HasUpdate && kit.FromPtr(record.BlockedReason) == "" {
			unblocked[cmp.Or(record.ImageID, record.ID)] = true
		}
	}
	for i := range records {
		record := &records[i]
		if record.ImageID == "" {
			continue
		}
		existing := updateMap[record.ImageID]
		if existing == nil || !existing.HasUpdate {
			// A clean digest check must not hide a tag candidate or a failed tag lookup.
			if record.IsTagUpdate() && (record.HasUpdate || kit.FromPtr(record.LastError) != "") {
				updateMap[record.ImageID] = record
				continue
			}
		}
		if !record.HasUpdate {
			continue
		}
		// A shared image can have several container policies and target tags.
		updateMap[record.ImageID] = &imageupdateInternal.ImageUpdateRecord{
			ID:            record.ImageID,
			HasUpdate:     true,
			BlockedReason: kit.Ternary(unblocked[record.ImageID], nil, record.BlockedReason),
			CheckTime: func() time.Time {
				if existing != nil && existing.CheckTime.After(record.CheckTime) {
					return existing.CheckTime
				}
				return record.CheckTime
			}(),
		}
	}
	return updateMap
}

func collectPinnedReferencesByImageID(containers []mobyContainer.Summary) map[string][]string {
	if len(containers) == 0 {
		return nil
	}

	seen := make(map[string]map[string]struct{})
	for _, c := range containers {
		if c.ImageID == "" || c.Image == "" {
			continue
		}
		trimmed := strings.TrimSpace(c.Image)
		if trimmed == "" || strings.HasPrefix(trimmed, "sha256:") {
			continue
		}

		named, err := reference.ParseNormalizedNamed(trimmed)
		if err != nil {
			continue
		}
		if _, ok := named.(reference.Digested); !ok {
			continue
		}

		if seen[c.ImageID] == nil {
			seen[c.ImageID] = make(map[string]struct{})
		}
		seen[c.ImageID][trimmed] = struct{}{}
	}

	if len(seen) == 0 {
		return nil
	}

	result := make(map[string][]string, len(seen))
	for imageID, refsMap := range seen {
		result[imageID] = slices.Sorted(maps.Keys(refsMap))
	}

	return result
}

func MapDockerImagesToDTOs(
	dockerImages []mobyImage.Summary,
	containers []mobyContainer.Summary,
	usageMap map[string][]types.ImageUsedBy,
	updateMap map[string]*imageupdateInternal.ImageUpdateRecord,
	vulnerabilityMap map[string]*types.VulnerabilityScanSummary,
) []types.ImageSummary {
	pinnedRefsByImageID := collectPinnedReferencesByImageID(containers)
	now := time.Now()
	items := make([]types.ImageSummary, 0, len(dockerImages))
	for _, di := range dockerImages {
		repoTags, repoDigests := imageref.SplitRepositoryReferences(di.RepoTags, di.RepoDigests)
		repo, tag := func() (string, string) {
			if len(repoTags) > 0 {
				if named, err := reference.ParseNormalizedNamed(repoTags[0]); err == nil {
					if tagged, ok := named.(reference.NamedTagged); ok {
						return reference.FamiliarName(named), tagged.Tag()
					}
					return reference.FamiliarName(named), "latest"
				}
				if before, after, found := strings.CutLast(repoTags[0], ":"); found {
					return before, after
				}
				return repoTags[0], "latest"
			}
			if candidateRepo, found := imageref.RepoDigestRepository(repoDigests); found {
				return candidateRepo, "<none>"
			}
			return "<none>", "<none>"
		}()

		usedBy := usageMap[di.ID]
		items = append(items, types.ImageSummary{
			ID:               di.ID,
			Repo:             repo,
			Tag:              tag,
			RepoTags:         repoTags,
			RepoDigests:      repoDigests,
			PinnedReferences: pinnedRefsByImageID[di.ID],
			Created:          di.Created,
			Size:             di.Size,
			VirtualSize:      di.SharedSize,
			Labels: func() map[string]any {
				if di.Labels == nil {
					return nil
				}
				labels, _ := kit.AsStringMap(di.Labels)
				return labels
			}(),
			InUse:  len(usedBy) > 0,
			UsedBy: usedBy,
			UpdateInfo: func() *types.ImageUpdateInfo {
				if updateRecord, exists := updateMap[di.ID]; exists {
					return updateRecord.UpdateInfo()
				}
				return nil
			}(),
			VulnerabilityScan: vulnerabilityMap[di.ID],
			Hardened:          dhi.Info(di.Labels, now),
		})
	}
	return items
}

func (s *ImageService) getImagePaginationConfig() pagination.Config[types.ImageSummary] {
	return pagination.Config[types.ImageSummary]{
		SearchAccessors: []pagination.SearchAccessor[types.ImageSummary]{
			func(i types.ImageSummary) (string, error) { return i.Repo, nil },
			func(i types.ImageSummary) (string, error) { return i.Tag, nil },
			func(i types.ImageSummary) (string, error) { return i.ID, nil },
			func(i types.ImageSummary) (string, error) {
				if len(i.RepoTags) > 0 {
					return i.RepoTags[0], nil
				}
				return "", nil
			},
			func(i types.ImageSummary) (string, error) {
				return strings.Join(i.PinnedReferences, " "), nil
			},
		},
		SortBindings: []pagination.SortBinding[types.ImageSummary]{
			{
				Key: "repo",
				Fn: func(a, b types.ImageSummary) int {
					if localCmp := strings.Compare(a.Repo, b.Repo); localCmp != 0 {
						return localCmp
					}
					if localCmp2 := strings.Compare(a.Tag, b.Tag); localCmp2 != 0 {
						return localCmp2
					}
					return strings.Compare(a.ID, b.ID)
				},
			},
			{
				Key: "tag",
				Fn: func(a, b types.ImageSummary) int {
					return strings.Compare(a.Tag, b.Tag)
				},
			},
			{
				Key: "size",
				Fn: func(a, b types.ImageSummary) int {
					if a.Size < b.Size {
						return -1
					}
					return kit.Ternary(a.Size > b.Size, 1, 0)
				},
			},
			{
				Key: "created",
				Fn: func(a, b types.ImageSummary) int {
					if a.Created < b.Created {
						return -1
					}
					return kit.Ternary(a.Created > b.Created, 1, 0)
				},
			},
			{
				Key: "inUse",
				Fn: func(a, b types.ImageSummary) int {
					if a.InUse == b.InUse {
						return 0
					}
					return kit.Ternary(a.InUse, -1, 1)
				},
			},
			{
				Key: "vulnerabilities",
				Fn: func(a, b types.ImageSummary) int {
					counts := func(i types.ImageSummary) types.VulnerabilitySeveritySummary {
						if kit.FromPtr(i.VulnerabilityScan).Status != types.VulnerabilityScanStatusCompleted || kit.FromPtr(i.VulnerabilityScan).Summary == nil {
							return types.VulnerabilitySeveritySummary{Total: -1}
						}
						return *i.VulnerabilityScan.Summary
					}
					ac, bc := counts(a), counts(b)
					return cmp.Or(
						cmp.Compare(ac.Total, bc.Total),
						cmp.Compare(ac.Critical, bc.Critical),
						cmp.Compare(ac.High, bc.High),
					)
				},
			},
		},
		FilterAccessors: []pagination.FilterAccessor[types.ImageSummary]{
			{
				Key: "inUse",
				Fn: func(i types.ImageSummary, filterValue string) bool {
					return kit.Ternary(filterValue == "true", i.InUse, filterValue != "false" || !i.InUse)
				},
			},
			{
				Key: "updates",
				Fn: func(i types.ImageSummary, filterValue string) bool {
					switch filterValue {
					case "has_update":
						return kit.FromPtr(i.UpdateInfo).HasUpdate
					case "up_to_date":
						return i.UpdateInfo != nil && !i.UpdateInfo.HasUpdate && i.UpdateInfo.Error == ""
					case "error":
						return kit.FromPtr(i.UpdateInfo).Error != ""
					case "unknown":
						return i.UpdateInfo == nil
					default:
						value, valid := kit.ParseBool(filterValue)
						return !valid || kit.FromPtr(i.UpdateInfo).HasUpdate == value
					}
				},
			},
			{
				Key: "hardened",
				Fn: func(i types.ImageSummary, filterValue string) bool {
					if value, valid := kit.ParseBool(filterValue); valid {
						return (i.Hardened != nil) == value
					}
					return i.Hardened != nil && string(i.Hardened.SupportStatus) == filterValue
				},
			},
			pagination.LabelFilter(func(i types.ImageSummary) map[string]any {
				return i.Labels
			}),
		},
	}
}
