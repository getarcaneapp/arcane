package volume

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/containerd/errdefs"
	"github.com/danielgtaylor/huma/v2"
	"go.uber.org/fx"
	"golang.org/x/sync/singleflight"
	"gorm.io/gorm"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyMount "github.com/moby/moby/api/types/mount"
	mobyVolume "github.com/moby/moby/api/types/volume"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/concurrency"
	"kit.getarcane.app/docker"

	backupInternal "getarcane.dev/arcane/v3/internal/backup"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	imageInternal "getarcane.dev/arcane/v3/internal/image"
	"getarcane.dev/arcane/v3/internal/middleware"
	s3Internal "getarcane.dev/arcane/v3/internal/s3"
	"getarcane.dev/arcane/v3/internal/scheduler/flow"
	"getarcane.dev/arcane/v3/internal/scheduler/runs"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	uploadInternal "getarcane.dev/arcane/v3/internal/upload"
	volumebackup "getarcane.dev/arcane/v3/internal/volume/children/backup"
	"getarcane.dev/arcane/v3/internal/volume/children/workspace"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/arcane/v3/pkg/rustic"
	"getarcane.dev/arcane/v3/pkg/selfcontainer"
	"getarcane.dev/arcane/v3/pkg/timeouts"
	"getarcane.dev/arcane/v3/pkg/volumes"
	"getarcane.dev/types/v3"
)

type (
	VolumeService struct {
		// helperGroup deduplicates concurrent read-only helper creation per volume.
		// Without it two simultaneous browse requests each create a helper and the
		// second overwrites the first in helperByVolume, orphaning a `sleep infinity`
		// container that pins the volume until restart.
		helperGroup     singleflight.Group
		db              *database.DB
		dockerService   *dockerInternal.DockerClientService
		eventService    *eventInternal.EventService
		settingsService *settingsInternal.SettingsService
		imageService    *imageInternal.ImageService
		helperByVolume  map[string]*volumeHelper
		backup          *volumebackup.Service
		repository      *backupInternal.VolumeRepository
		policies        *backupInternal.Policies
		workspace       *workspace.Service
		workspaceLocks  concurrency.KeyedMutex
		helperMu        sync.Mutex
	}

	VolumeServiceParams struct {
		fx.In

		DB              *database.DB
		DockerService   *dockerInternal.DockerClientService
		EventService    *eventInternal.EventService
		SettingsService *settingsInternal.SettingsService
		ImageService    *imageInternal.ImageService
		Engine          *backupInternal.Engine
		Repository      *backupInternal.VolumeRepository
		Containers      *backupInternal.Containers
		S3Destinations  *s3Internal.S3DestinationService
		Config          *config.Config
		RecoveryKeys    *backupInternal.RecoveryKeyStore
		Policies        *backupInternal.Policies
		Uploads         *uploadInternal.UploadService
		Ctx             context.Context
		Scheduler       types.DynamicScheduler
		Admission       *runs.Admission
	}

	// VolumeSizeData holds size information for a volume.
	VolumeSizeData struct {
		Size     int64
		RefCount int64
	}
)

const internalVolumePruneFilterValue = selfcontainer.InternalResourceLabel + "=true"

var (
	ErrVolumeBackupAlreadyRunning = common.Classify(common.ErrConflict, errors.New("a backup is already running for this volume"))
	// ErrVolumeBackupPolicyOverridden reports that a volume-level policy took over a scheduled system-managed backup.
	ErrVolumeBackupPolicyOverridden = common.Classify(common.ErrConflict, errors.New("a volume-level backup policy covers this volume"))

	generatedAnonymousVolumeName = regexp.MustCompile(`^[a-f0-9]{64}$`)
	buildxStateVolumeName        = regexp.MustCompile(`^buildx_buildkit_.+_state$`)
)

func NewVolumeService(p VolumeServiceParams) *VolumeService {
	service := &VolumeService{
		db:              p.DB,
		dockerService:   p.DockerService,
		eventService:    p.EventService,
		settingsService: p.SettingsService,
		imageService:    p.ImageService,
		repository:      p.Repository,
		policies:        p.Policies,
		helperByVolume:  make(map[string]*volumeHelper),
	}
	helperImage := func(ctx context.Context) (string, error) {
		return service.getVolumeHelperImage(ctx, p.SettingsService.GetSettingsConfig().ToolsImage())
	}
	backupDeps := volumebackup.Dependencies{
		Store:            service.backupStore(),
		DB:               p.DB,
		Policies:         p.Policies,
		Docker:           p.DockerService,
		Events:           p.EventService,
		Settings:         p.SettingsService,
		Engine:           p.Engine,
		Repository:       p.Repository,
		Containers:       p.Containers,
		S3Destinations:   p.S3Destinations,
		RecoveryKeys:     p.RecoveryKeys,
		Uploads:          p.Uploads,
		Locks:            &service.workspaceLocks,
		AlreadyRunning:   ErrVolumeBackupAlreadyRunning,
		PolicyOverridden: ErrVolumeBackupPolicyOverridden,
		HelperImage:      helperImage,
		AcquireHelper:    service.acquireVolumeHelper,
		StopHelper:       service.StopHelper,
		Exec:             service.execInContainer,
		Ctx:              p.Ctx,
		Scheduler:        p.Scheduler,
		Admission:        p.Admission,
	}
	service.backup = volumebackup.NewService(backupDeps)
	service.workspace = workspace.NewService(workspace.Dependencies{
		Docker:             p.DockerService,
		Events:             p.EventService,
		Locks:              &service.workspaceLocks,
		AcquireHelper:      service.acquireVolumeHelper,
		RequireACFS:        service.requireVolumeHelperACFS,
		Exec:               service.execInContainer,
		HelperImage:        helperImage,
		BackupStorageMount: p.Repository.StorageMount,
		RestoreFile:        service.backup.RestoreFile,
		Settings:           p.SettingsService,
	})
	return service
}

func (s *VolumeService) LockVolumes(ctx context.Context, names []string) (func(), error) {
	var unlocks []func()
	release := func() {
		for _, unlock := range slices.Backward(unlocks) {
			unlock()
		}
	}
	for _, name := range slices.Compact(slices.Sorted(slices.Values(names))) {
		unlock, err := s.workspaceLocks.LockContext(ctx, name)
		if err != nil {
			release()
			return nil, err
		}
		unlocks = append(unlocks, unlock)
	}
	return release, nil
}

func (s *VolumeService) RegisterBackupJobsOnStartup(ctx context.Context) {
	s.backup.RegisterJobsOnStartup(ctx)
}

// HasEnabledBackupPolicy reports whether a volume-level schedule takes precedence over centralized backups.
func (s *VolumeService) HasEnabledBackupPolicy(ctx context.Context, volumeName string) (bool, error) {
	return s.policies.HasEnabled(ctx, backupInternal.PolicyVolume, volumeName)
}

// CreateSystemManagedBackup runs the existing volume backup workflow with a transient centralized policy.
func (s *VolumeService) CreateSystemManagedBackup(
	ctx context.Context,
	volumeName string,
	user types.Actor,
	trigger VolumeBackupTrigger,
	policyID string,
	policy types.UpdateBackupPolicy,
) (*VolumeBackup, error) {
	entry, err := s.backup.CreateSystemManagedBackup(ctx, volumeName, user, string(trigger), policyID, policy)
	if entry == nil {
		return nil, err
	}
	return volumeBackupFromRecord(entry), err
}

func (s *VolumeService) ArchiveVolumes(ctx context.Context, parts []mobyMount.Mount, add func(ctx context.Context, part mobyMount.Mount, size int64, body io.Reader) error) error {
	helperImage, err := s.getVolumeHelperImage(ctx, s.settingsService.GetSettingsConfig().ToolsImage())
	if err != nil {
		return err
	}
	return backupInternal.ArchiveOutput{
		Add:   add,
		Exec:  s.execInContainer,
		Image: helperImage,
		Parts: parts,
	}.Write(ctx, s.dockerService)
}

func (s *VolumeService) RestoreVolumeUpload(ctx context.Context, volumeName string, request types.RestoreVolumeUploadRequest, user types.Actor) error {
	return s.backup.RestoreUpload(ctx, volumeName, request, user)
}

func (s *VolumeService) ReconcileBackup(ctx context.Context, previous types.SchedulerRun, volumeName string) (types.SchedulerOutcome, error) {
	return s.backup.ReconcileBackup(ctx, previous, volumeName)
}

// ReconcileInterruptedBackups runs before this process can accept backup work.
// RegisterWorkflows defines the backup workflows while the host is still unstarted.
func (s *VolumeService) RegisterWorkflows(engine *flow.Engine) error {
	return s.backup.RegisterWorkflows(engine)
}

// ReconcileInterruptedBackups fails backups left running by the previous process and watches the manual
// backups that saved workflows resume.
func (s *VolumeService) ReconcileInterruptedBackups(ctx context.Context, protectedIDs ...string) error {
	query := s.db.WithContext(ctx).Model(&VolumeBackup{}).Where("status = ?", VolumeBackupStatusRunning)
	if len(protectedIDs) > 0 {
		query = query.Where("id NOT IN ?", protectedIDs)
	}
	if err := query.Updates(map[string]any{"status": VolumeBackupStatusFailed, "error": "Backup interrupted by Arcane restart"}).Error; err != nil {
		return err
	}
	return s.backup.WatchAcceptedBackups(ctx)
}

// PruneLocalBackupRepository frees the space of deleted local volume backups.
func (s *VolumeService) PruneLocalBackupRepository(ctx context.Context) error {
	return s.backup.PruneLocalRepository(ctx)
}

func (s *VolumeService) ApplySeriesRetention(ctx context.Context, retention types.BackupSeriesRetention) error {
	if retention.Keep <= 0 || len(retention.SeriesIDs) == 0 {
		return nil
	}
	return s.backup.DeleteExpiredBackups(ctx, volumebackup.ExpiredBackupDeletion{
		IncludeRemote: retention.IncludeRemote,
		Expired: func(ctx context.Context, within []string) ([]string, error) {
			var expired []string
			for _, seriesID := range retention.SeriesIDs {
				ids, err := backupInternal.ExpiredRunIDs(ctx, s.db, "volume_backups", seriesID, retention.Keep)
				if err != nil {
					return nil, err
				}
				expired = append(expired, ids...)
			}
			if within != nil {
				locked := make(map[string]struct{}, len(within))
				for _, id := range within {
					locked[id] = struct{}{}
				}
				expired = slices.DeleteFunc(expired, func(id string) bool {
					_, ok := locked[id]
					return !ok
				})
			}
			return expired, nil
		},
	})
}

func (s *VolumeService) backupStore() volumebackup.Store {
	return volumebackup.Store{
		Create: func(ctx context.Context, record *types.VolumeBackup) error {
			entry := volumeBackupFromRecord(record)
			if err := s.db.WithContext(ctx).Create(entry).Error; err != nil {
				return err
			}
			record.ID, record.UpdatedAt = entry.ID, entry.UpdatedAt
			return nil
		},
		Save: func(ctx context.Context, record *types.VolumeBackup) error {
			entry := volumeBackupFromRecord(record)
			if err := s.db.WithContext(ctx).Save(entry).Error; err != nil {
				return err
			}
			record.UpdatedAt = entry.UpdatedAt
			return nil
		},
		Fail: func(ctx context.Context, backupID, message string) error {
			return s.db.WithContext(ctx).Model(&VolumeBackup{}).Where("id = ?", backupID).Updates(map[string]any{"status": VolumeBackupStatusFailed, "error": message}).Error
		},
		Delete: func(ctx context.Context, backupID string) error {
			return s.db.WithContext(ctx).Where("id = ?", backupID).Delete(&VolumeBackup{}).Error
		},
		Run: func(ctx context.Context, backupID string) (*types.VolumeBackup, error) {
			var entry VolumeBackup
			if err := s.db.WithContext(ctx).Where("id = ?", backupID).First(&entry).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return nil, common.Classify(common.ErrNotFound, errors.New("volume backup not found"))
				}
				return nil, err
			}
			return entry.record(), nil
		},
		Runs: func(ctx context.Context, backupIDs []string) ([]*types.VolumeBackup, error) {
			var entries []VolumeBackup
			if err := s.db.WithContext(ctx).Where("id IN ?", backupIDs).Find(&entries).Error; err != nil {
				return nil, err
			}
			records := make([]*types.VolumeBackup, 0, len(entries))
			for i := range entries {
				records = append(records, entries[i].record())
			}
			return records, nil
		},
		Latest: func(ctx context.Context, policyID string) (*types.VolumeBackup, error) {
			var entry VolumeBackup
			err := s.db.WithContext(ctx).Where("policy_id = ?", policyID).Order("created_at DESC").First(&entry).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, nil
			}
			if err != nil {
				return nil, err
			}
			return entry.record(), nil
		},
		List: s.listBackups,
		RemoteSnapshotIDs: func(ctx context.Context, destinationID string) ([]string, error) {
			var knownIDs []string
			err := s.db.WithContext(ctx).Model(&VolumeBackup{}).
				Where("s3_destination_id = ? AND remote_snapshot_id <> ''", destinationID).
				Pluck("remote_snapshot_id", &knownIDs).Error
			return knownIDs, err
		},
		LocalSnapshotIDs: func(ctx context.Context) ([]string, error) {
			var knownIDs []string
			err := s.db.WithContext(ctx).Model(&VolumeBackup{}).Where("local_snapshot_id <> ''").Pluck("local_snapshot_id", &knownIDs).Error
			return knownIDs, err
		},
		CountLocal: func(ctx context.Context) (int64, error) {
			var count int64
			err := s.db.WithContext(ctx).Model(&VolumeBackup{}).Where("local_snapshot_id <> ''").Count(&count).Error
			return count, err
		},
	}
}

func (s *VolumeService) listBackups(ctx context.Context, volumeName string, params pagination.QueryParams) ([]types.VolumeBackup, pagination.Response, error) {
	query := s.db.WithContext(ctx).Model(&VolumeBackup{}).Where("volume_name = ?", volumeName)

	if params.Search != "" {
		pattern := "%" + params.Search + "%"
		query = query.Where(
			"id LIKE ? OR status LIKE ? OR trigger LIKE ? OR destination LIKE ? OR COALESCE(local_snapshot_id, "+
				"'') LIKE ? OR COALESCE(remote_snapshot_id, '') LIKE ? OR COALESCE(error, '') LIKE ?",
			pattern,
			pattern,
			pattern,
			pattern,
			pattern,
			pattern,
			pattern,
		)
	}

	sortCol := "created_at"
	sortOrder := "DESC"
	if params.Sort != "" {
		switch params.Sort {
		case "createdAt", "created_at":
			sortCol = "created_at"
		case "id":
			sortCol = "id"
		case "size":
			sortCol = "size"
		case "status":
			sortCol = "status"
		case "trigger":
			sortCol = "trigger"
		case "destination":
			sortCol = "destination"
		case "remoteSnapshotId", "remote_snapshot_id":
			sortCol = "remote_snapshot_id"
		default:
			sortCol = "created_at"
		}

		sortOrder = kit.Ternary(params.Order == pagination.SortDesc, "DESC", "ASC")
	}
	query = query.Order(fmt.Sprintf("%s %s", sortCol, sortOrder))

	var entries []VolumeBackup
	page, err := pagination.PaginateAndSortDB(pagination.QueryParams{Params: params.Params}, query, &entries)
	if err != nil {
		return nil, pagination.Response{}, err
	}
	records := make([]types.VolumeBackup, 0, len(entries))
	for i := range entries {
		record := entries[i].record()
		record.Type = types.BackupManagementTypeForPolicy(record.PolicyID)
		records = append(records, *record)
	}
	return records, page, nil
}

func (s *VolumeService) GetVolumeByName(ctx context.Context, envID, name string) (*types.Volume, error) {
	slog.DebugContext(ctx, "volume service: get volume", "volume", name)
	volResult, err := s.dockerService.Call(ctx, dockerInternal.TimeoutVolume, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.VolumeInspectResult, error) {
		return dockerClient.VolumeInspect(ctx, name, mobyClient.VolumeInspectOptions{})
	})
	if err != nil {
		return nil, fmt.Errorf("volume not found: %w", err)
	}
	usage, _ := s.dockerService.Call(ctx, dockerInternal.TimeoutVolume, func(ctx context.Context, dockerClient *mobyClient.Client) (kit.Option[[]mobyVolume.Volume], error) {
		return s.dockerService.VolumeUsage.GetStaleWhileRevalidate(ctx, dockerClient), nil
	})
	v := types.NewVolume(enrichVolumesWithUsageData([]mobyVolume.Volume{volResult.Volume}, usage.OrEmpty())[0])

	containers, err := s.dockerService.ListContainers(ctx, false)
	if err != nil {
		slog.WarnContext(ctx, "failed to get containers using volume", "volume", name, "error", err.Error())
	} else {
		containerIDs := docker.FilterContainersUsingVolume(s.withoutIdleHelpers(containers), name)
		v.Containers = containerIDs
		// A cached RefCount can outlive the containers it counted, so the current containers decide.
		v.InUse = len(containerIDs) > 0
		if v.InUse {
			v.ContainerNames = s.volumeContainerNames(ctx, envID, containers, containerIDs)
		}
	}

	return &v, nil
}

func (s *VolumeService) volumeContainerNames(ctx context.Context, envID string, containers []mobyContainer.Summary, ids []string) map[string]string {
	ps, ok := middleware.PermissionsFromContext(ctx)
	if !ok {
		return nil
	}
	allowedCompose, unrestricted, err := middleware.AllowedComposeProjects(ctx, s.db, envID, authz.PermContainersRead)
	if err != nil {
		slog.WarnContext(ctx, "failed to resolve container read permissions", "error", err)
		return nil
	}
	attached := make(map[string]bool, len(ids))
	for _, id := range ids {
		attached[id] = true
	}
	names := make(map[string]string, len(ids))
	for _, c := range containers {
		if !attached[c.ID] {
			continue
		}
		name := docker.ContainerNameFromNames(c.Names)
		if name == "" {
			continue
		}
		if unrestricted || middleware.ContainerPermitted(ps, middleware.ContainerAccessInput{
			EnvID:          envID,
			Permission:     authz.PermContainersRead,
			ContainerID:    c.ID,
			Names:          []string{name},
			Labels:         c.Labels,
			AllowedCompose: allowedCompose,
		}) {
			names[c.ID] = name
		}
	}
	return names
}

func (s *VolumeService) CreateVolume(ctx context.Context, options mobyClient.VolumeCreateOptions, user types.Actor) (*types.Volume, error) {
	slog.DebugContext(ctx, "volume service: create volume", "volume", options.Name, "driver", options.Driver, "user", user.ID)
	if strings.TrimSpace(options.Name) == "" {
		return nil, common.Classify(common.ErrBadRequest, errors.New("volume name is required"))
	}
	dockerClient, err := s.dockerService.GetClient(ctx)
	if err != nil {
		s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
			Type:          eventInternal.EventTypeVolumeError,
			ResourceType:  "volume",
			ResourceName:  options.Name,
			UserID:        user.ID,
			Username:      user.Username,
			EnvironmentID: "0",
			Metadata:      database.JSON{"action": "create", "driver": options.Driver},
		}, err)
		return nil, fmt.Errorf("failed to connect to Docker: %w", err)
	}

	defer s.eventService.BeginDockerResourceSuppressionWindow("volume", options.Name, options.Name)()
	created, err := s.dockerService.Call(ctx, dockerInternal.TimeoutVolume, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.VolumeCreateResult, error) {
		return dockerClient.VolumeCreate(ctx, options)
	})
	if err != nil {
		s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
			Type:          eventInternal.EventTypeVolumeError,
			ResourceType:  "volume",
			ResourceName:  options.Name,
			UserID:        user.ID,
			Username:      user.Username,
			EnvironmentID: "0",
			Metadata:      database.JSON{"action": "create", "driver": options.Driver},
		}, err)
		return nil, fmt.Errorf("failed to create volume: %w", err)
	}

	defer s.eventService.BeginDockerResourceSuppressionWindow("volume", created.Volume.Name, created.Volume.Name)()
	vol, err := s.dockerService.Call(ctx, dockerInternal.TimeoutVolume, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.VolumeInspectResult, error) {
		return dockerClient.VolumeInspect(ctx, created.Volume.Name, mobyClient.VolumeInspectOptions{})
	})
	if err != nil {
		s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
			Type:          eventInternal.EventTypeVolumeError,
			ResourceType:  "volume",
			ResourceID:    created.Volume.Name,
			ResourceName:  created.Volume.Name,
			UserID:        user.ID,
			Username:      user.Username,
			EnvironmentID: "0",
			Metadata: database.JSON{
				"action": "create",
				"driver": options.Driver,
				"step":   "inspect",
			},
		}, err)
		return nil, fmt.Errorf("failed to inspect created volume: %w", err)
	}

	metadata := database.JSON{
		"action": "create",
		"driver": vol.Volume.Driver,
		"name":   vol.Volume.Name,
	}
	if logErr := s.eventService.LogResourceEvent(ctx, eventInternal.ResourceEvent{
		Type:          eventInternal.EventTypeVolumeCreate,
		ResourceType:  "volume",
		ResourceID:    vol.Volume.Name,
		ResourceName:  vol.Volume.Name,
		UserID:        user.ID,
		Username:      user.Username,
		EnvironmentID: "0",
		Metadata:      metadata,
	}); logErr != nil {
		slog.WarnContext(ctx, "could not log volume creation action", "volume", vol.Volume.Name, "error", logErr.Error())
	}

	s.dockerService.VolumeUsage.Invalidate(dockerClient)

	return new(types.NewVolume(vol.Volume)), nil
}

func (s *VolumeService) DeleteVolume(ctx context.Context, name string, force bool, user types.Actor) error {
	slog.DebugContext(ctx, "volume service: delete volume", "volume", name, "force", force, "user", user.ID)
	// Clients may not know this environment's backup volume name, so its removal is refused here.
	isBackupVolume := s.BackupVolumeMatcher(ctx)
	if isBackupVolume(name) {
		return common.ErrVolumeDeleteProtected
	}
	if inspected, inspectErr := s.dockerService.Call(ctx, dockerInternal.TimeoutVolume, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.VolumeInspectResult, error) {
		return dockerClient.VolumeInspect(ctx, name, mobyClient.VolumeInspectOptions{})
	}); inspectErr == nil && s.isInternalVolume(types.NewVolume(inspected.Volume), isBackupVolume) {
		return common.ErrVolumeDeleteProtected
	}
	dockerClient, err := s.dockerService.GetClient(ctx)
	if err != nil {
		s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
			Type:          eventInternal.EventTypeVolumeError,
			ResourceType:  "volume",
			ResourceID:    name,
			ResourceName:  name,
			UserID:        user.ID,
			Username:      user.Username,
			EnvironmentID: "0",
			Metadata:      database.JSON{"action": "delete", "force": force},
		}, err)
		return fmt.Errorf("failed to connect to Docker: %w", err)
	}

	// Stop any read-only browse helper first; a helper mounting the volume would
	// otherwise block a non-forced VolumeRemove with "volume is in use".
	if stopErr := s.StopHelper(ctx, name); stopErr != nil {
		slog.WarnContext(ctx, "could not stop volume browse helper before delete", "volume", name, "error", stopErr.Error())
	}

	defer s.eventService.BeginDockerResourceSuppressionWindow("volume", name, name)()
	if _, volumeRemoveErr := s.dockerService.Call(ctx, dockerInternal.TimeoutVolume, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.VolumeRemoveResult, error) {
		return dockerClient.VolumeRemove(ctx, name, mobyClient.VolumeRemoveOptions{Force: force})
	}); volumeRemoveErr != nil {
		s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
			Type:          eventInternal.EventTypeVolumeError,
			ResourceType:  "volume",
			ResourceID:    name,
			ResourceName:  name,
			UserID:        user.ID,
			Username:      user.Username,
			EnvironmentID: "0",
			Metadata:      database.JSON{"action": "delete", "force": force},
		}, volumeRemoveErr)
		return fmt.Errorf("failed to remove volume: %w", volumeRemoveErr)
	}

	metadata := database.JSON{
		"action": "delete",
		"name":   name,
	}
	if logErr := s.eventService.LogResourceEvent(ctx, eventInternal.ResourceEvent{
		Type:          eventInternal.EventTypeVolumeDelete,
		ResourceType:  "volume",
		ResourceID:    name,
		ResourceName:  name,
		UserID:        user.ID,
		Username:      user.Username,
		EnvironmentID: "0",
		Metadata:      metadata,
	}); logErr != nil {
		slog.WarnContext(ctx, "could not log volume deletion action", "volume", name, "error", logErr.Error())
	}

	s.takeHelperID(name)
	s.backup.RemovePolicies(ctx, name)
	s.dockerService.VolumeUsage.Invalidate(dockerClient)
	return nil
}

func (s *VolumeService) PruneVolumes(ctx context.Context) (*types.VolumePruneReport, error) {
	slog.DebugContext(ctx, "volume service: prune volumes")
	dockerClient, err := s.dockerService.GetClient(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to Docker: %w", err)
	}

	// Stop idle read-only browse helpers first; a helper mounting a volume marks it
	// "in use" and would prevent VolumePrune from reclaiming an otherwise-unused
	// volume. Helpers are re-created on demand on the next browse request.
	if _, reapErr := s.ReapIdleHelpers(ctx, 0); reapErr != nil {
		slog.WarnContext(ctx, "could not remove idle volume helpers before prune", "error", reapErr.Error())
	}

	// Docker's VolumesPrune behavior (API v1.42+):
	// - Without 'all' flag: Only removes anonymous (unnamed) volumes that are not in use
	// - With 'all=true' flag: Removes ALL unused volumes (both named and anonymous)
	// Note: Volumes are considered "in use" if referenced by any container (running or stopped)
	volumePruneResult, err := dockerClient.VolumePrune(ctx, mobyClient.VolumePruneOptions{
		Filters: make(mobyClient.Filters).Add("label!", internalVolumePruneFilterValue),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to prune volumes: %w", err)
	}

	metadata := database.JSON{
		"action":                    "prune",
		"all":                       false,
		"volumesDeleted":            len(volumePruneResult.Report.VolumesDeleted),
		"spaceReclaimed":            volumePruneResult.Report.SpaceReclaimed,
		"internalVolumeFilterLabel": internalVolumePruneFilterValue,
	}
	if logErr := s.eventService.LogResourceEvent(ctx, eventInternal.ResourceEvent{
		Type:          eventInternal.EventTypeVolumeDelete,
		ResourceType:  "volume",
		ResourceName:  "bulk_prune",
		UserID:        types.SystemUser.ID,
		Username:      types.SystemUser.Username,
		EnvironmentID: "0",
		Metadata:      metadata,
	}); logErr != nil {
		slog.WarnContext(ctx, "could not log volume prune action", "error", logErr.Error())
	}

	for _, volumeName := range volumePruneResult.Report.VolumesDeleted {
		s.takeHelperID(volumeName)
		s.backup.RemovePolicies(ctx, volumeName)
	}

	s.dockerService.VolumeUsage.Invalidate(dockerClient)

	return &types.VolumePruneReport{
		VolumesDeleted: volumePruneResult.Report.VolumesDeleted,
		SpaceReclaimed: volumePruneResult.Report.SpaceReclaimed,
	}, nil
}

func (s *VolumeService) GetVolumeUsage(ctx context.Context, name string) (bool, []string, error) {
	slog.DebugContext(ctx, "volume service: get volume usage", "volume", name)
	vol, err := s.dockerService.Call(ctx, dockerInternal.TimeoutVolume, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.VolumeInspectResult, error) {
		return dockerClient.VolumeInspect(ctx, name, mobyClient.VolumeInspectOptions{})
	})
	if err != nil {
		return false, nil, fmt.Errorf("volume not found: %w", err)
	}

	containers, err := s.dockerService.ListContainers(ctx, false)
	if err != nil {
		return false, nil, fmt.Errorf("failed to get containers using volume: %w", err)
	}
	containerIDs := docker.FilterContainersUsingVolume(s.withoutIdleHelpers(containers), vol.Volume.Name)

	inUse := len(containerIDs) > 0
	return inUse, containerIDs, nil
}

// GetVolumeSizes returns disk usage data for all volumes.
// It waits for Docker's DiskUsage API, which can take minutes, so the volume operation timeout does not apply.
func (s *VolumeService) GetVolumeSizes(ctx context.Context) (map[string]VolumeSizeData, error) {
	slog.DebugContext(ctx, "volume service: get volume sizes")
	dockerClient, err := s.dockerService.GetClient(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to Docker: %w", err)
	}
	usageVolumes, err := s.dockerService.VolumeUsage.Get(ctx, dockerClient)
	if err != nil {
		return nil, fmt.Errorf("failed to get volume usage data: %w", err)
	}

	result := make(map[string]VolumeSizeData, len(usageVolumes))
	for _, v := range usageVolumes {
		if v.UsageData != nil {
			result[v.Name] = VolumeSizeData{
				Size:     v.UsageData.Size,
				RefCount: v.UsageData.RefCount,
			}
		}
	}

	return result, nil
}

func enrichVolumesWithUsageData(dockerVolumes, usageVolumes []mobyVolume.Volume) []mobyVolume.Volume {
	usageByName := make(map[string]*mobyVolume.UsageData, len(usageVolumes))
	for _, uv := range usageVolumes {
		if uv.Name == "" || uv.UsageData == nil {
			continue
		}
		// Keep first-seen value to preserve previous nested-loop behavior.
		if _, exists := usageByName[uv.Name]; !exists {
			usageByName[uv.Name] = uv.UsageData
		}
	}

	result := make([]mobyVolume.Volume, 0, len(dockerVolumes))
	for _, v := range dockerVolumes {
		if usageData, exists := usageByName[v.Name]; exists {
			v.UsageData = usageData
		}

		result = append(result, v)
	}
	return result
}

func (s *VolumeService) buildVolumePaginationConfig() pagination.Config[types.Volume] {
	createdSortFn := func(a, b types.Volume) int {
		parseCreatedAt := func(createdAt string) (time.Time, bool) {
			for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
				if parsed, err := time.Parse(layout, createdAt); err == nil {
					return parsed, true
				}
			}
			return time.Time{}, false
		}
		aTime, aOk := parseCreatedAt(a.CreatedAt)
		bTime, bOk := parseCreatedAt(b.CreatedAt)
		if aOk && bOk {
			return aTime.Compare(bTime)
		}
		return strings.Compare(a.CreatedAt, b.CreatedAt)
	}

	return pagination.Config[types.Volume]{
		SearchAccessors: []pagination.SearchAccessor[types.Volume]{
			func(v types.Volume) (string, error) { return v.Name, nil },
			func(v types.Volume) (string, error) { return v.Driver, nil },
			func(v types.Volume) (string, error) { return v.Mountpoint, nil },
			func(v types.Volume) (string, error) { return v.Scope, nil },
		},
		SortBindings: []pagination.SortBinding[types.Volume]{
			{
				Key: "name",
				Fn:  func(a, b types.Volume) int { return strings.Compare(a.Name, b.Name) },
			},
			{
				Key: "driver",
				Fn:  func(a, b types.Volume) int { return strings.Compare(a.Driver, b.Driver) },
			},
			{
				Key: "mountpoint",
				Fn:  func(a, b types.Volume) int { return strings.Compare(a.Mountpoint, b.Mountpoint) },
			},
			{
				Key: "scope",
				Fn:  func(a, b types.Volume) int { return strings.Compare(a.Scope, b.Scope) },
			},
			{
				Key: "created",
				Fn:  createdSortFn,
			},
			{
				Key: "createdAt",
				Fn:  createdSortFn,
			},
			{
				Key: "inUse",
				Fn: func(a, b types.Volume) int {
					if a.InUse == b.InUse {
						return 0
					}
					return kit.Ternary(a.InUse, -1, 1)
				},
			},
			{
				Key: "size",
				Fn: func(a, b types.Volume) int {
					aSize := cmp.Or(a.Size, kit.FromPtr(a.UsageData).Size)
					bSize := cmp.Or(b.Size, kit.FromPtr(b.UsageData).Size)
					return cmp.Or(cmp.Compare(aSize, bSize), strings.Compare(a.Name, b.Name))
				},
			},
		},
		FilterAccessors: []pagination.FilterAccessor[types.Volume]{
			{
				Key: "inUse",
				Fn: func(v types.Volume, filterValue string) bool {
					return kit.Ternary(filterValue == "true", v.InUse, filterValue != "false" || !v.InUse)
				},
			},
			pagination.LabelFilter(func(v types.Volume) map[string]string {
				return v.Labels
			}),
		},
	}
}

func (s *VolumeService) BackupVolumeMatcher(ctx context.Context) func(name string) bool {
	backupVolume := strings.TrimSpace(s.repository.StorageVolume(ctx))
	return func(name string) bool {
		return backupVolume != "" && strings.EqualFold(strings.TrimSpace(name), backupVolume)
	}
}

func (s *VolumeService) isInternalVolume(v types.Volume, isBackupVolume func(name string) bool) bool {
	if isBackupVolume(v.Name) {
		return true
	}

	internal, _ := kit.ParseBool(v.Labels[selfcontainer.InternalResourceLabel])
	return internal
}

// ListBackupVolumeOptions returns the current non-internal volumes used by centralized backup selection.
func (s *VolumeService) ListBackupVolumeOptions(ctx context.Context) ([]types.SystemVolumeBackupOption, error) {
	result, err := s.dockerService.Call(ctx, dockerInternal.TimeoutVolume, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.VolumeListResult, error) {
		return dockerClient.VolumeList(ctx, mobyClient.VolumeListOptions{})
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list Docker volumes: %w", err)
	}
	inspect, inspectErr := s.dockerService.Call(ctx, dockerInternal.TimeoutVolume, selfcontainer.InspectCurrentArcaneContainer)
	if inspectErr != nil {
		slog.DebugContext(ctx, "volume service: could not identify Arcane-mounted volumes for centralized backups", "error", inspectErr)
	}
	arcaneMounts := kit.FromPtr(inspect).Mounts
	isBackupVolume := s.BackupVolumeMatcher(ctx)
	options := make([]types.SystemVolumeBackupOption, 0, len(result.Items))
	for _, item := range result.Items {
		if buildxStateVolumeName.MatchString(item.Name) || s.isInternalVolume(types.NewVolume(item), isBackupVolume) || slices.ContainsFunc(arcaneMounts, func(m mobyContainer.MountPoint) bool {
			return m.Type == mobyMount.TypeVolume && cmp.Or(strings.TrimSpace(m.Name), strings.TrimSpace(m.Source)) == item.Name
		}) {
			continue
		}
		_, anonymousLabel := item.Labels["com.docker.volume.anonymous"]
		options = append(options, types.SystemVolumeBackupOption{
			Name:      item.Name,
			Anonymous: anonymousLabel || generatedAnonymousVolumeName.MatchString(item.Name),
			Available: true,
		})
	}
	return options, nil
}

func (s *VolumeService) CheckVolumeAccess(ctx context.Context, envID, perm, volumeName string) error {
	ps, ok := middleware.PermissionsFromContext(ctx)
	if !ok {
		return nil
	}
	// These volumes hold backup passwords and S3 keys in plain text, which no volume permission covers.
	if strings.HasPrefix(volumeName, rustic.SecretsVolumePrefix) && !ps.IsGlobalAdmin() {
		return huma.Error403Forbidden("permission denied: " + perm)
	}
	if ps.AllowsResource(perm, envID, authz.ResourceTypeVolume, volumeName) {
		return nil
	}
	vol, err := s.dockerService.Call(ctx, dockerInternal.TimeoutVolume, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.VolumeInspectResult, error) {
		return dockerClient.VolumeInspect(ctx, volumeName, mobyClient.VolumeInspectOptions{})
	})
	if err != nil {
		return huma.Error403Forbidden("permission denied: " + perm)
	}
	return middleware.RequireComposeResourcePermission(ctx, s.db, middleware.ComposeResourceAccessInput{
		EnvID:        envID,
		Permission:   perm,
		ResourceType: authz.ResourceTypeVolume,
		ResourceID:   vol.Volume.Name,
		ResourceName: vol.Volume.Name,
		Labels:       vol.Volume.Labels,
	})
}

func (s *VolumeService) ListVolumesPaginated(ctx context.Context, params pagination.QueryParams, includeInternal bool) ([]types.Volume, pagination.Response, types.VolumeUsageCounts, error) {
	startedAt := time.Now()
	slog.DebugContext(
		ctx,
		"volume service: list volumes paginated",
		"search",
		params.Search,
		"sort",
		params.Sort,
		"order",
		params.Order,
		"start",
		params.Start,
		"limit",
		params.Limit,
		"includeInternal",
		includeInternal,
	)

	// Run volume list and container list in parallel for better performance
	type volumeListResult struct {
		err     error
		volumes []mobyVolume.Volume
	}
	type containerMapResult struct {
		containerMap map[string][]string
		err          error
	}

	volChan := make(chan volumeListResult, 1)
	containerChan := make(chan containerMapResult, 1)

	go func() {
		volListBody, volumeListErr := s.dockerService.Call(ctx, dockerInternal.TimeoutVolume, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.VolumeListResult, error) {
			return dockerClient.VolumeList(ctx, mobyClient.VolumeListOptions{})
		})
		volChan <- volumeListResult{volumes: volListBody.Items, err: volumeListErr}
	}()

	go func() {
		containers, listErr := s.dockerService.ListContainers(ctx, false)
		if listErr != nil {
			containerChan <- containerMapResult{err: fmt.Errorf("failed to list containers: %w", listErr)}
			return
		}
		containerMap := make(map[string][]string)
		for _, c := range s.withoutIdleHelpers(containers) {
			for _, m := range c.Mounts {
				if m.Type == mobyMount.TypeVolume && m.Name != "" {
					containerMap[m.Name] = append(containerMap[m.Name], c.ID)
				}
			}
		}
		containerChan <- containerMapResult{containerMap: containerMap}
	}()

	// Wait for both results
	volResult := <-volChan
	if volResult.err != nil {
		return nil, pagination.Response{}, types.VolumeUsageCounts{}, fmt.Errorf("failed to list Docker volumes: %w", volResult.err)
	}

	containerResult := <-containerChan
	volumeContainerMap := containerResult.containerMap
	if containerResult.err != nil {
		slog.WarnContext(ctx, "failed to build volume-container map", "error", containerResult.err.Error())
		volumeContainerMap = make(map[string][]string)
	}

	effectiveParams := params
	usageCacheSnapshot := "not_requested"

	// Size sorting consumes the current cache snapshot and refreshes it in the
	// background so this list request never waits for Docker's DiskUsage call.
	var usageVolumes []mobyVolume.Volume
	if params.Sort == "size" {
		usage, _ := s.dockerService.Call(ctx, dockerInternal.TimeoutVolume, func(ctx context.Context, dockerClient *mobyClient.Client) (kit.Option[[]mobyVolume.Volume], error) {
			return s.dockerService.VolumeUsage.GetStaleWhileRevalidate(ctx, dockerClient), nil
		})
		if uv, found := usage.Get(); found && (len(uv) > 0 || len(volResult.volumes) == 0) {
			usageVolumes = uv
			usageCacheSnapshot = "available"
		} else {
			usageCacheSnapshot = "missing"
			effectiveParams.Sort = "name"
			effectiveParams.Order = pagination.SortAsc
		}
	}

	enrichedVolumes := enrichVolumesWithUsageData(volResult.volumes, usageVolumes)
	if allowedCompose, unrestricted, permErr := middleware.AllowedComposeProjects(ctx, s.db, types.LocalDockerEnvironmentID, authz.PermVolumesList); permErr != nil {
		return nil, pagination.Response{}, types.VolumeUsageCounts{}, permErr
	} else if !unrestricted {
		ps, _ := middleware.PermissionsFromContext(ctx)
		enrichedVolumes = slices.DeleteFunc(enrichedVolumes, func(v mobyVolume.Volume) bool {
			return !middleware.ComposeResourcePermitted(ps, middleware.ComposeResourceAccessInput{
				EnvID:          types.LocalDockerEnvironmentID,
				Permission:     authz.PermVolumesList,
				ResourceType:   authz.ResourceTypeVolume,
				ResourceID:     v.Name,
				ResourceName:   v.Name,
				Labels:         v.Labels,
				AllowedCompose: allowedCompose,
			})
		})
	}

	isBackupVolume := s.BackupVolumeMatcher(ctx)
	items := make([]types.Volume, 0, len(enrichedVolumes))
	for _, v := range enrichedVolumes {
		volDto := types.NewVolume(v)
		if !includeInternal && s.isInternalVolume(volDto, isBackupVolume) {
			continue
		}
		if containerIDs, ok := volumeContainerMap[v.Name]; ok {
			volDto.Containers = containerIDs
		}
		// A cached RefCount can outlive the containers it counted, so the current containers decide.
		if containerResult.err == nil {
			volDto.InUse = len(volDto.Containers) > 0
		}
		items = append(items, volDto)
	}

	result := s.buildVolumePaginationConfig().SearchOrderAndPaginate(items, effectiveParams)
	inUseCount := 0
	for _, v := range items {
		inUseCount += kit.Ternary(v.InUse, 1, 0)
	}
	counts := types.VolumeUsageCounts{
		Inuse:  inUseCount,
		Unused: len(items) - inUseCount,
		Total:  len(items),
	}
	paginationResp := pagination.BuildResponse(result.TotalCount, result.TotalAvailable, effectiveParams)
	slog.DebugContext(
		ctx, "volume service: listed volumes",
		"requestedSort", params.Sort,
		"requestedOrder", params.Order,
		"effectiveSort", effectiveParams.Sort,
		"effectiveOrder", effectiveParams.Order,
		"usageCacheSnapshot", usageCacheSnapshot,
		"dockerVolumes", len(volResult.volumes),
		"usageVolumes", len(usageVolumes),
		"includedVolumes", len(items),
		"matchedVolumes", result.TotalCount,
		"returnedVolumes", len(result.Items),
		"containerVolumeCount", len(volumeContainerMap),
		"filterCount", len(params.Filters),
		"currentPage", paginationResp.CurrentPage,
		"totalPages", paginationResp.TotalPages,
		"duration", time.Since(startedAt),
	)

	return result.Items, paginationResp, counts, nil
}

func (s *VolumeService) AggregateVolumes(ctx context.Context, params pagination.QueryParams) (types.PaginatedWithCounts[types.Volume, VolumeUsageCountsData], error) {
	var counts VolumeUsageCountsData
	page, err := handlerutil.AggregatePaginated(ctx, s.buildVolumePaginationConfig(), params, handlerutil.WithCounts(&counts, func(acc, next VolumeUsageCountsData) VolumeUsageCountsData {
		return VolumeUsageCountsData{
			Inuse:  acc.Inuse + next.Inuse,
			Unused: acc.Unused + next.Unused,
			Total:  acc.Total + next.Total,
		}
	}))
	if err != nil {
		return types.PaginatedWithCounts[types.Volume, VolumeUsageCountsData]{}, err
	}
	return types.PaginatedWithCounts[types.Volume, VolumeUsageCountsData]{
		Success:            page.Success,
		Data:               page.Data,
		Counts:             counts,
		Pagination:         page.Pagination,
		FailedEnvironments: page.FailedEnvironments,
	}, nil
}

func (s *VolumeService) AggregateVolumeCounts(ctx context.Context) (types.ApiResponse[VolumeUsageCountsData], error) {
	return httpx.CollectEnvironmentData(ctx, nil, func(environments []types.EnvironmentData[VolumeUsageCountsData]) VolumeUsageCountsData {
		var counts VolumeUsageCountsData
		for _, environment := range environments {
			counts = VolumeUsageCountsData{
				Inuse:  counts.Inuse + environment.Data.Inuse,
				Unused: counts.Unused + environment.Data.Unused,
				Total:  counts.Total + environment.Data.Total,
			}
		}
		return counts
	})
}

func (s *VolumeService) AggregateVolumeSizes(ctx context.Context) (types.ApiResponse[[]VolumeSizeInfo], error) {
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
	collection, err := httpx.CollectEnvironments[types.ApiResponse[[]VolumeSizeInfo]](ctx, nil)
	if err != nil {
		return types.ApiResponse[[]VolumeSizeInfo]{}, err
	}

	sizes := make([]VolumeSizeInfo, 0)
	for _, result := range collection.Results {
		for _, size := range result.Value.Data {
			size.SetEnvironment(result.Environment)
			sizes = append(sizes, size)
		}
	}

	return types.ApiResponse[[]VolumeSizeInfo]{Success: true, Data: sizes, FailedEnvironments: collection.Failures}, nil
}

// RenameVolume copies an unused volume to a new name and removes the source.
func (s *VolumeService) RenameVolume(ctx context.Context, oldName, newName string, user types.Actor) (*types.Volume, error) {
	oldName = strings.TrimSpace(oldName)
	newName = strings.TrimSpace(newName)
	if oldName == "" || newName == "" || oldName == newName {
		return nil, common.ErrVolumeRenameInvalid
	}
	isBackupVolume := s.BackupVolumeMatcher(ctx)
	if isBackupVolume(oldName) || isBackupVolume(newName) {
		return nil, common.ErrVolumeRenameProtected
	}

	defer s.workspaceLocks.Lock(oldName)()

	dockerClient, err := s.dockerService.GetClient(ctx)
	if err != nil {
		s.logVolumeRenameError(ctx, oldName, newName, user, "connect", err)
		return nil, fmt.Errorf("failed to connect to Docker: %w", err)
	}

	source, err := s.dockerService.Call(ctx, dockerInternal.TimeoutVolume, func(ctx context.Context, dockerClient *mobyClient.Client) (mobyClient.VolumeInspectResult, error) {
		return dockerClient.VolumeInspect(ctx, oldName, mobyClient.VolumeInspectOptions{})
	})
	if err != nil {
		if errdefs.IsNotFound(err) {
			err = common.Classify(common.ErrNotFound, err)
		}
		s.logVolumeRenameError(ctx, oldName, newName, user, "inspect", err)
		return nil, fmt.Errorf("inspect source volume: %w", err)
	}
	if s.isInternalVolume(types.NewVolume(source.Volume), isBackupVolume) {
		return nil, common.ErrVolumeRenameProtected
	}

	// Stop any read-only browse helper first; a helper mounting the volume would
	// otherwise fail the detached-source check with "in use".
	if stopErr := s.StopHelper(ctx, oldName); stopErr != nil {
		slog.WarnContext(ctx, "could not stop volume browse helper before rename", "volume", oldName, "error", stopErr.Error())
	}

	migration, err := volumes.PlanRename(ctx, volumes.PlanRenameConfig{
		DockerClient: dockerClient,
		UsageCache:   s.dockerService.VolumeUsage,
		OldName:      oldName,
		NewName:      newName,
		ToolsImage:   s.settingsService.GetSettingsConfig().ToolsImage(),
	})
	if err != nil {
		s.logVolumeRenameError(ctx, oldName, newName, user, "plan", err)
		return nil, err
	}
	if applyErr := migration.Apply(ctx); applyErr != nil {
		if errdefs.IsInvalidArgument(applyErr) {
			applyErr = common.Classify(common.ErrBadRequest, applyErr)
		}
		s.logVolumeRenameError(ctx, oldName, newName, user, "apply", applyErr)
		return nil, applyErr
	}

	if renameVolumeMetadataErr := s.renameVolumeMetadata(ctx, oldName, newName); renameVolumeMetadataErr != nil {
		rollbackCtx, cancelRollback := context.WithTimeout(context.WithoutCancel(ctx), timeouts.DefaultDockerAPI)
		defer cancelRollback()
		rollbackErr := migration.Rollback(rollbackCtx)
		combinedErr := errors.Join(fmt.Errorf("rename volume metadata: %w", renameVolumeMetadataErr), rollbackErr)
		s.logVolumeRenameError(ctx, oldName, newName, user, "metadata", combinedErr)
		return nil, combinedErr
	}

	if committer, ok := migration.(types.VolumeRenameCommitter); ok {
		if commitErr := committer.Commit(ctx); commitErr != nil {
			if _, localOk := errors.AsType[*types.SourceCleanupError](commitErr); localOk {
				// The copy and metadata are committed; only removing the source
				// failed, so the rename itself succeeded.
				slog.WarnContext(ctx, "volume renamed but source volume could not be removed", "oldVolume", oldName, "newVolume", newName, "error", commitErr.Error())
			} else {
				rollbackCtx, cancelRollback := context.WithTimeout(context.WithoutCancel(ctx), timeouts.DefaultDockerAPI)
				defer cancelRollback()
				metadataErr := s.renameVolumeMetadata(rollbackCtx, newName, oldName)
				rollbackErr := migration.Rollback(rollbackCtx)
				combinedErr := errors.Join(commitErr, metadataErr, rollbackErr)
				s.logVolumeRenameError(ctx, oldName, newName, user, "commit", combinedErr)
				return nil, combinedErr
			}
		}
	}

	s.takeHelperID(oldName)
	s.dockerService.VolumeUsage.Invalidate(dockerClient)

	renamed, err := s.GetVolumeByName(ctx, types.LocalDockerEnvironmentID, newName)
	if err != nil {
		s.logVolumeRenameError(ctx, oldName, newName, user, "inspect-renamed", err)
		return nil, fmt.Errorf("inspect renamed volume: %w", err)
	}

	metadata := database.JSON{"action": "rename", "oldName": oldName, "newName": newName}
	if logErr := s.eventService.LogResourceEvent(ctx, eventInternal.ResourceEvent{
		Type:          eventInternal.EventTypeVolumeRename,
		ResourceType:  "volume",
		ResourceID:    newName,
		ResourceName:  newName,
		UserID:        user.ID,
		Username:      user.Username,
		EnvironmentID: "0",
		Metadata:      metadata,
	}); logErr != nil {
		slog.WarnContext(ctx, "could not log volume rename action", "oldVolume", oldName, "newVolume", newName, "error", logErr)
	}

	return renamed, nil
}

// Backup jobs are keyed by policy ID and re-read the policy row on every run,
// so renaming volume_name requires no job rescheduling.
func (s *VolumeService) renameVolumeMetadata(ctx context.Context, oldName, newName string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&VolumeBackup{}).Where("volume_name = ?", oldName).Update("volume_name", newName).Error; err != nil {
			return fmt.Errorf("rename volume backup history: %w", err)
		}
		if err := s.policies.Rename(tx, backupInternal.PolicyVolume, oldName, newName); err != nil {
			return fmt.Errorf("rename volume backup policies: %w", err)
		}
		return nil
	})
}

func (s *VolumeService) logVolumeRenameError(ctx context.Context, oldName, newName string, user types.Actor, step string, err error) {
	s.eventService.LogErrorEvent(ctx, eventInternal.ResourceEvent{
		Type:          eventInternal.EventTypeVolumeError,
		ResourceType:  "volume",
		ResourceID:    oldName,
		ResourceName:  oldName,
		UserID:        user.ID,
		Username:      user.Username,
		EnvironmentID: "0",
		Metadata: database.JSON{
			"action":  "rename",
			"step":    step,
			"oldName": oldName,
			"newName": newName,
		},
	}, err)
}
