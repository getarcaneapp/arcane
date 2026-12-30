package system

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"strings"
	"sync"
	"time"

	"go.uber.org/fx"
	"golang.org/x/sync/errgroup"
	"gorm.io/gorm"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyMount "github.com/moby/moby/api/types/mount"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/cache"
	"kit.getarcane.app/concurrency"
	"kit.getarcane.app/docker"
	"kit.getarcane.app/docker/compat"
	"kit.getarcane.app/sys/cgroup"
	"kit.getarcane.app/updater"
	"kit.getarcane.app/updater/labels"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	backupInternal "getarcane.dev/arcane/v3/internal/backup"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	containerInternal "getarcane.dev/arcane/v3/internal/container"
	"getarcane.dev/arcane/v3/internal/database"
	destinationInternal "getarcane.dev/arcane/v3/internal/destination"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	imageInternal "getarcane.dev/arcane/v3/internal/image"
	networkInternal "getarcane.dev/arcane/v3/internal/network"
	podmanInternal "getarcane.dev/arcane/v3/internal/podman"
	projectInternal "getarcane.dev/arcane/v3/internal/project"
	registryInternal "getarcane.dev/arcane/v3/internal/registry"
	roleInternal "getarcane.dev/arcane/v3/internal/role"
	"getarcane.dev/arcane/v3/internal/scheduler/flow"
	"getarcane.dev/arcane/v3/internal/scheduler/runs"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	systembackup "getarcane.dev/arcane/v3/internal/system/children/backup"
	"getarcane.dev/arcane/v3/internal/system/children/host"
	"getarcane.dev/arcane/v3/internal/system/children/prune"
	"getarcane.dev/arcane/v3/internal/system/children/upgrade"
	versionInternal "getarcane.dev/arcane/v3/internal/version"
	volumeInternal "getarcane.dev/arcane/v3/internal/volume"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/francis"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/arcane/v3/pkg/selfcontainer"
	"getarcane.dev/arcane/v3/pkg/vuln"
	"getarcane.dev/types/v3"
)

type (
	SystemService struct {
		db                    *database.DB
		dockerService         *dockerInternal.DockerClientService
		containerService      *containerInternal.ContainerService
		settingsService       *settingsInternal.SettingsService
		activityService       *activityInternal.ActivityService
		dockerHostMemoryCache *cache.Cache[struct{}, dockerHostMemoryInfo]

		prune   *prune.Service
		upgrade *upgrade.Service
		backup  *systembackup.Service
		host    *host.Service
	}

	SystemServiceParams struct {
		fx.In

		DB                 *database.DB
		DockerService      *dockerInternal.DockerClientService
		ContainerService   *containerInternal.ContainerService
		ImageService       *imageInternal.ImageService
		VolumeService      *volumeInternal.VolumeService
		NetworkService     *networkInternal.NetworkService
		PodmanService      *podmanInternal.Service
		SettingsService    *settingsInternal.SettingsService
		ActivityService    *activityInternal.ActivityService
		VersionService     *versionInternal.VersionService
		EventService       *eventInternal.EventService
		ProjectService     *projectInternal.ProjectService
		RegistryService    *registryInternal.ContainerRegistryService
		BackupEngine       *backupInternal.Engine
		BackupRepository   *backupInternal.VolumeRepository
		RemoteDestinations *destinationInternal.RemoteDestinationService
		RecoveryKeys       *backupInternal.RecoveryKeyStore
		Policies           *backupInternal.Policies
		Actors             *francis.Runtime
		Config             *config.Config
		SettingsEnv        settingsInternal.Env
		Ctx                context.Context
		CancelApp          context.CancelCauseFunc
		Scheduler          types.DynamicScheduler
		Admission          *runs.Admission
	}

	startMatchingContainersOptions struct {
		ShouldStart    func(mobyContainer.Summary) bool
		Action         func(context.Context, string) error
		ActivityType   types.ActivityType
		ActionName     string
		ResourceName   string
		StartMessage   string
		SuccessMessage string
	}

	dockerHostMemoryInfo struct {
		root  string
		total uint64
	}
)

const (
	dockerHostMemoryCacheTTL = 30 * time.Second

	systemBackupHistoryUnion = "SELECT id, size, created_at, status, trigger, destination, '' AS format, local_snapshot_id, " +
		"remote_snapshot_id, '' AS remote_instance_id, s3_destination_id, policy_id, error, 'system' AS type, 'system' AS " +
		"resource_type, 'Arcane' AS resource_name, '' AS resource_id, FALSE AS resource_missing FROM system_backup_runs UNION ALL SELECT id, size, " +
		"created_at, status, trigger, destination, format, local_snapshot_id, remote_snapshot_id, COALESCE(remote_instance_id, '') AS remote_instance_id, " +
		"s3_destination_id, policy_id, error, 'volume' AS type, 'volume' AS resource_type, volume_name AS resource_name, " +
		"'' AS resource_id, FALSE AS resource_missing FROM volume_backups UNION ALL " +
		"SELECT id, size, created_at, status, trigger, destination, '' AS format, local_snapshot_id, remote_snapshot_id, COALESCE(remote_instance_id, '') AS remote_instance_id, " +
		"s3_destination_id, policy_id, error, 'project' AS type, 'project' AS resource_type, project_name AS resource_name, " +
		"project_id AS resource_id, NOT EXISTS (SELECT 1 FROM projects WHERE projects.id = project_backups.project_id) AS resource_missing " +
		"FROM project_backups"
)

func NewSystemService(p SystemServiceParams) *SystemService {
	s := &SystemService{
		db:               p.DB,
		dockerService:    p.DockerService,
		containerService: p.ContainerService,
		settingsService:  p.SettingsService,
		activityService:  p.ActivityService,
		dockerHostMemoryCache: &cache.Cache[struct{}, dockerHostMemoryInfo]{
			Capacity: 1,
			TTL:      dockerHostMemoryCacheTTL,
		},
		prune: prune.NewService(prune.ServiceParams{
			Location:        p.Config.GetLocation(),
			DockerService:   p.DockerService,
			ActivityService: p.ActivityService,
			ImageService:    p.ImageService,
			VolumeService:   p.VolumeService,
			NetworkService:  p.NetworkService,
			PodmanService:   p.PodmanService,
		}),
		upgrade: upgrade.NewService(upgrade.ServiceParams{
			DB:                    p.DB,
			DockerService:         p.DockerService,
			VersionService:        p.VersionService,
			EventService:          p.EventService,
			SettingsService:       p.SettingsService,
			ProjectService:        p.ProjectService,
			RegistryService:       p.RegistryService,
			ResolveRuntimeOptions: resolveUpgraderRuntimeOptions,
			CancelApp:             p.CancelApp,
			KeepUpgrader:          p.Config.UpgradeKeepContainer,
			AgentEnabled:          p.Config.AgentEnabled,
		}),
	}
	s.host = host.NewService(host.ServiceParams{
		Ctx:              p.Ctx,
		SettingsService:  p.SettingsService,
		DockerHostMemory: s.GetDockerHostMemory,
	})
	s.backup = systembackup.NewService(systembackup.Dependencies{
		Store:                 s.backupStore(),
		DB:                    p.DB,
		Policies:              p.Policies,
		SQLDB:                 p.DB.DB.DB,
		ActorStore:            p.Actors.Store,
		Docker:                p.DockerService,
		Volumes:               p.VolumeService,
		Engine:                p.BackupEngine,
		Repository:            p.BackupRepository,
		RemoteDestinations:    p.RemoteDestinations,
		Activity:              p.ActivityService,
		Settings:              p.SettingsService,
		Config:                p.Config,
		SettingsEnv:           p.SettingsEnv,
		RecoveryKeys:          p.RecoveryKeys,
		ResolveRuntimeOptions: resolveUpgraderRuntimeOptions,
		Ctx:                   p.Ctx,
		Scheduler:             p.Scheduler,
		Admission:             p.Admission,
		ProjectFolders:        p.ProjectService.ProjectFolders,
	})
	return s
}

func (s *SystemService) RegisterWorkflows(engine *flow.Engine, environments *environmentInternal.EnvironmentService, roles *roleInternal.RoleService) error {
	return errors.Join(s.backup.RegisterWorkflows(engine, environments), s.upgrade.RegisterWorkflows(engine, environments, roles))
}

func (s *SystemService) ReconcileInterruptedBackups(ctx context.Context, protectedIDs ...string) error {
	query := s.db.WithContext(ctx).Model(&SystemBackupRun{}).Where("status = ?", SystemBackupStatusRunning)
	if len(protectedIDs) > 0 {
		query = query.Where("id NOT IN ?", protectedIDs)
	}
	if err := query.Updates(map[string]any{"status": SystemBackupStatusFailed, "error": "Backup interrupted by application restart"}).Error; err != nil {
		return err
	}
	return s.backup.WatchAcceptedBackups(ctx)
}

func (s *SystemService) PruneLocalBackupRepository(ctx context.Context) error {
	return s.backup.PruneLocalRepository(ctx)
}

func (s *SystemService) RegisterBackupJobOnStartup(ctx context.Context) {
	s.backup.RegisterBackupJobOnStartup(ctx)
}

func (s *SystemService) PruneScheduled(ctx context.Context, environmentID string, req types.PruneAllRequest) (*types.PruneAllResult, bool, error) {
	return s.prune.PruneScheduled(ctx, environmentID, req)
}

func (s *SystemService) ReconcileScheduledPrune(ctx context.Context, previous types.SchedulerRun) (types.SchedulerOutcome, error) {
	return s.prune.ReconcileScheduledPrune(ctx, previous)
}

func (s *SystemService) TriggerUpgradeViaCLI(ctx context.Context, user types.Actor, target updater.SelfUpdateTarget) (string, error) {
	return s.upgrade.TriggerUpgradeViaCLI(ctx, user, target)
}

func (s *SystemService) ResumeUpgradeJobOnStartup(ctx context.Context) {
	s.upgrade.ResumeUpgradeJobOnStartup(ctx)
}

func (s *SystemService) RunUpgradeStreamProducer(ctx context.Context, events chan<- types.UpgradeJob) {
	s.upgrade.RunStreamProducer(ctx, events)
}

func (s *SystemService) PruneUpgradeLogs(ctx context.Context, dataDir string, now time.Time) (int, error) {
	return s.upgrade.PruneUpgradeLogs(ctx, dataDir, now)
}

// HostStats samples host resources; cpuUsage comes from the caller, which owns the CPU sampling window.
func (s *SystemService) HostStats(ctx context.Context, cpuUsage float64) types.SystemStats {
	return s.host.Collect(ctx, cpuUsage)
}

func (s *SystemService) StartAllContainers(ctx context.Context, environmentID string) (*types.ContainerActionResult, error) {
	return s.performBatchContainerAction(ctx, environmentID, startMatchingContainersOptions{
		ActivityType:   types.ActivityTypeContainerStart,
		ActionName:     "start",
		ResourceName:   "All containers",
		StartMessage:   "Starting all containers",
		SuccessMessage: "Started all containers",
		ShouldStart: func(c mobyContainer.Summary) bool {
			return (c.State == mobyContainer.StateExited || c.State == mobyContainer.StateCreated) &&
				!strings.EqualFold(c.Labels[selfcontainer.InternalResourceLabel], "true")
		},
		Action: func(ctx context.Context, id string) error {
			return s.containerService.StartContainer(ctx, id, types.SystemUser)
		},
	})
}

func (s *SystemService) StartAllStoppedContainers(ctx context.Context, environmentID string) (*types.ContainerActionResult, error) {
	return s.performBatchContainerAction(ctx, environmentID, startMatchingContainersOptions{
		ActivityType:   types.ActivityTypeContainerStart,
		ActionName:     "start",
		ResourceName:   "Stopped containers",
		StartMessage:   "Starting stopped containers",
		SuccessMessage: "Started stopped containers",
		ShouldStart: func(c mobyContainer.Summary) bool {
			return c.State == mobyContainer.StateExited && !strings.EqualFold(c.Labels[selfcontainer.InternalResourceLabel], "true")
		},
		Action: func(ctx context.Context, id string) error {
			return s.containerService.StartContainer(ctx, id, types.SystemUser)
		},
	})
}

func (s *SystemService) StopAllContainers(ctx context.Context, environmentID string) (*types.ContainerActionResult, error) {
	return s.performBatchContainerAction(ctx, environmentID, startMatchingContainersOptions{
		ActivityType:   types.ActivityTypeContainerStop,
		ActionName:     "stop",
		ResourceName:   "All containers",
		StartMessage:   "Stopping all containers",
		SuccessMessage: "Stopped all containers",
		ShouldStart: func(c mobyContainer.Summary) bool {
			return !labels.IsArcaneContainer(c.Labels) && !strings.EqualFold(c.Labels[selfcontainer.InternalResourceLabel], "true")
		},
		Action: func(ctx context.Context, id string) error {
			return s.containerService.StopContainer(ctx, id, types.SystemUser)
		},
	})
}

func (s *SystemService) performBatchContainerAction(ctx context.Context, environmentID string, opts startMatchingContainersOptions) (*types.ContainerActionResult, error) {
	localActivity, err := s.activityService.StartActivity(ctx, activityInternal.StartActivityRequest{
		EnvironmentID: environmentID,
		Type:          opts.ActivityType,
		ResourceType:  new("system"),
		ResourceName:  &opts.ResourceName,
		Step:          opts.StartMessage,
		LatestMessage: opts.StartMessage,
		Metadata:      database.JSON{"scope": opts.ResourceName},
	})
	if err != nil {
		slog.DebugContext(ctx, "failed to start system container activity", "type", opts.ActivityType, "error", err)
	}
	activityID := kit.Ternary(err != nil, "", kit.FromPtr(localActivity).ID)
	ctx = s.activityService.Track(ctx, activityID)

	var mu sync.Mutex
	var processed, failed, errs []string
	containers, _, _, _, listErr := s.dockerService.GetAllContainers(ctx)
	if listErr != nil {
		errs = append(errs, fmt.Sprintf("Failed to list containers: %v", listErr))
	} else {
		g, groupCtx := errgroup.WithContext(ctx)
		g.SetLimit(5)
		for _, c := range containers {
			if !opts.ShouldStart(c) {
				continue
			}
			g.Go(func() (workerErr error) {
				defer concurrency.RecoverToError(&workerErr, "system info worker")
				actionErr := opts.Action(groupCtx, c.ID)
				mu.Lock()
				defer mu.Unlock()
				if actionErr != nil {
					failed = append(failed, c.ID)
					errs = append(errs, fmt.Sprintf("Failed to %s container %s: %v", opts.ActionName, c.ID, actionErr))
					return nil
				}
				processed = append(processed, c.ID)
				return nil
			})
		}
		_ = g.Wait()
	}

	result := &types.ContainerActionResult{
		Success:    len(errs) == 0,
		Started:    kit.Ternary(opts.ActionName == "start", processed, nil),
		Stopped:    kit.Ternary(opts.ActionName == "start", nil, processed),
		Failed:     failed,
		Errors:     errs,
		ActivityID: kit.NonZeroPtr(strings.TrimSpace(activityID)),
	}
	if activityID != "" {
		_, completeErr := s.activityService.CompleteActivity(
			activity.ActivityRuntimeContext(ctx, nil),
			activityID,
			kit.Ternary(len(errs) > 0, types.ActivityStatusFailed, types.ActivityStatusSuccess),
			kit.Ternary(len(errs) > 0, strings.Join(errs, "; "), opts.SuccessMessage),
			kit.Ternary(len(errs) > 0, new(strings.Join(errs, "; ")), nil),
		)
		if completeErr != nil {
			slog.DebugContext(ctx, "failed to complete system container activity", "activityId", activityID, "error", completeErr)
		}
	}
	return result, listErr
}

func (s *SystemService) PingDocker(ctx context.Context) error {
	_, err := s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.PingResult, error) {
		return cli.Ping(ctx, mobyClient.PingOptions{})
	})
	return err
}

func (s *SystemService) GetDockerInfo(ctx context.Context) (types.DockerInfo, error) {
	serverVersion, err := s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.ServerVersionResult, error) {
		return cli.ServerVersion(ctx, mobyClient.ServerVersionOptions{})
	})
	if err != nil {
		return types.DockerInfo{}, fmt.Errorf("failed to get Docker version: %w", err)
	}

	infoResult, err := s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.SystemInfoResult, error) {
		return cli.Info(ctx, mobyClient.InfoOptions{})
	})
	if err != nil {
		return types.DockerInfo{}, err
	}
	info := infoResult.Info

	// Outside Docker (e.g. LXC) the daemon may report the whole machine, so cap totals at the guest's cgroup budget.
	if !cgroup.IsDockerContainer() {
		if cgroupLimits, detectLimitsErr := cgroup.DetectLimits(); detectLimitsErr == nil {
			if limit := cgroupLimits.MemoryLimit; limit > 0 && (info.MemTotal == 0 || limit < info.MemTotal) {
				info.MemTotal = limit // keep: copying Docker's ~70-field system.Info as a literal is unreadable
			}
			if cgroupLimits.CPUCount > 0 && (info.NCPU == 0 || cgroupLimits.CPUCount < info.NCPU) {
				info.NCPU = cgroupLimits.CPUCount // keep: copying Docker's ~70-field system.Info as a literal is unreadable
			}
		}
	}

	var gitCommit, goVersion, buildTime string
	for _, component := range serverVersion.Components {
		for key, value := range component.Details {
			switch strings.ToLower(key) {
			case "gitcommit":
				gitCommit = cmp.Or(gitCommit, value)
			case "goversion":
				goVersion = cmp.Or(goVersion, value)
			case "buildtime":
				buildTime = cmp.Or(buildTime, value)
			}
		}
	}

	return types.DockerInfo{
		Success:    true,
		APIVersion: serverVersion.APIVersion,
		GitCommit:  gitCommit,
		GoVersion:  goVersion,
		Os:         serverVersion.Os,
		Arch:       serverVersion.Arch,
		BuildTime:  buildTime,
		Info:       info,
	}, nil
}

func (s *SystemService) GetDockerHostMemory(ctx context.Context) (uint64, uint64, bool) {
	if runtime.GOOS != "linux" || !cgroup.IsDockerContainer() {
		return 0, 0, false
	}

	info, found, err := s.dockerHostMemoryCache.GetOrLoad(struct{}{}, func(struct{}) (dockerHostMemoryInfo, bool, error) {
		metadata, err := s.loadDockerHostMemory(ctx)
		if err != nil {
			slog.DebugContext(ctx, "Docker host memory accounting unavailable", "error", err)
		}
		// Cache failures too, without retaining expired metadata.
		return metadata, true, nil
	})
	if err != nil || !found || info.total == 0 || ctx.Err() != nil {
		return 0, 0, false
	}

	used, err := cgroup.MemoryUsage(info.root)
	if err != nil {
		return 0, 0, false
	}
	return min(used, info.total), info.total, true
}

func (s *SystemService) loadDockerHostMemory(ctx context.Context) (dockerHostMemoryInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	containerID, err := cgroup.CurrentContainerID()
	if err != nil {
		return dockerHostMemoryInfo{}, err
	}
	inspect, err := s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.ContainerInspectResult, error) {
		return compat.ContainerInspectWithCompatibility(ctx, cli, containerID, mobyClient.ContainerInspectOptions{})
	})
	if err != nil {
		return dockerHostMemoryInfo{}, err
	}
	if !strings.HasPrefix(inspect.Container.ID, containerID) || kit.FromPtr(inspect.Container.HostConfig).CgroupnsMode != "host" {
		return dockerHostMemoryInfo{}, errors.New("current container does not share the Docker host cgroup namespace")
	}
	// Inspection expands hostname and mountinfo short IDs before cgroup validation.
	root, err := cgroup.DockerHostRoot(inspect.Container.ID)
	if err != nil {
		return dockerHostMemoryInfo{}, err
	}

	info, err := s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.SystemInfoResult, error) {
		return cli.Info(ctx, mobyClient.InfoOptions{})
	})
	if err != nil {
		return dockerHostMemoryInfo{}, err
	}
	if info.Info.MemTotal <= 0 {
		return dockerHostMemoryInfo{}, errors.New("Docker host memory total is unavailable") //nolint:staticcheck // Preserve the existing error message.
	}
	return dockerHostMemoryInfo{root: root, total: uint64(info.Info.MemTotal)}, nil
}

func resolveUpgraderRuntimeOptions(
	ctx context.Context,
	dockerHost string,
	currentContainer *mobyContainer.InspectResponse,
	discoverHostPath func(context.Context, string) (string, error),
	isRunningInDocker func() bool,
	selectReachableNetwork func(context.Context, *mobyContainer.InspectResponse, string) string,
) ([]string, []mobyMount.Mount, mobyContainer.NetworkMode, error) {
	// Resolve the host pipe source from the container's mounts in case it was mounted under another name.
	if parsed, parseErr := mobyClient.ParseHostURL(strings.TrimSpace(dockerHost)); parseErr == nil && strings.EqualFold(parsed.Scheme, "npipe") {
		pipePath := strings.ReplaceAll(strings.TrimSpace(parsed.Host), "/", `\`)
		source := pipePath
		for _, m := range kit.FromPtr(currentContainer).Mounts {
			if m.Type == mobyMount.TypeNamedPipe &&
				strings.EqualFold(strings.ReplaceAll(m.Destination, "/", `\`), pipePath) &&
				strings.TrimSpace(m.Source) != "" {
				source = m.Source
				break
			}
		}
		return vuln.BuildDockerHostEnv(dockerHost), []mobyMount.Mount{{
			Type:   mobyMount.TypeNamedPipe,
			Source: source,
			Target: pipePath,
		}}, "", nil
	}
	scheme, socketPath, err := vuln.ParseDockerHost(dockerHost)
	if err != nil {
		return nil, nil, "", fmt.Errorf("resolve docker host %q: %w", dockerHost, err)
	}

	// The upgrader must reach the tcp DOCKER_HOST, so prefer a network the
	// daemon proxy is actually on over the plain auto heuristic (#3533).
	if scheme != "unix" && selectReachableNetwork != nil {
		return vuln.BuildDockerHostEnv(dockerHost), nil, mobyContainer.NetworkMode(selectReachableNetwork(ctx, currentContainer, dockerHost)), nil
	}
	if scheme != "unix" {
		return vuln.BuildDockerHostEnv(dockerHost), nil, mobyContainer.NetworkMode(docker.SelectAutoNetworkMode(currentContainer)), nil
	}

	socketSource, err := vuln.ResolveUnixSocketSource(
		ctx,
		socketPath,
		discoverHostPath,
		isRunningInDocker,
	)
	if err != nil {
		return nil, nil, "", fmt.Errorf("resolve unix socket source: %w", err)
	}

	return vuln.BuildDockerHostEnv(dockerHost), []mobyMount.Mount{{
		Type:   mobyMount.TypeBind,
		Source: socketSource,
		Target: socketPath,
	}}, "", nil
}

func (s *SystemService) backupStore() systembackup.Store {
	toModel := func(dto *types.SystemBackupRun) SystemBackupRun {
		return SystemBackupRun{ //exhaustruct:enforce
			BaseModel: database.BaseModel{
				ID:        dto.ID,
				CreatedAt: time.Time{},
				UpdatedAt: nil,
			},
			Size:              dto.Size,
			CreatedAt:         dto.CreatedAt,
			Status:            SystemBackupStatus(dto.Status),
			Trigger:           SystemBackupTrigger(dto.Trigger),
			Destination:       dto.Destination,
			LocalSnapshotID:   dto.LocalSnapshotID,
			RemoteSnapshotID:  dto.RemoteSnapshotID,
			S3DestinationID:   dto.S3DestinationID,
			S3DestinationName: dto.S3DestinationName,
			PolicyID:          dto.PolicyID,
			Error:             dto.Error,
		}
	}
	return systembackup.Store{
		CreateRun: func(ctx context.Context, dto *types.SystemBackupRun) error {
			run := toModel(dto)
			if err := s.db.WithContext(ctx).Create(&run).Error; err != nil {
				return err
			}
			*dto = types.SystemBackupRun{ //exhaustruct:enforce
				RemoteAvailable:   dto.RemoteAvailable,
				ActivityID:        dto.ActivityID,
				ID:                run.ID,
				Size:              dto.Size,
				CreatedAt:         run.CreatedAt,
				Status:            dto.Status,
				Trigger:           dto.Trigger,
				Destination:       dto.Destination,
				LocalSnapshotID:   dto.LocalSnapshotID,
				RemoteSnapshotID:  dto.RemoteSnapshotID,
				S3DestinationID:   dto.S3DestinationID,
				S3DestinationName: dto.S3DestinationName,
				PolicyID:          dto.PolicyID,
				Error:             dto.Error,
			}
			return nil
		},
		SaveRun: func(ctx context.Context, dto *types.SystemBackupRun) error {
			return s.db.WithContext(ctx).Save(new(toModel(dto))).Error
		},
		FailRun: func(ctx context.Context, id, message string) error {
			return s.db.WithContext(ctx).Model(&SystemBackupRun{}).Where("id = ?", id).Updates(map[string]any{"status": SystemBackupStatusFailed, "error": message}).Error
		},
		DeleteRun: func(ctx context.Context, id string) error {
			return s.db.WithContext(ctx).Where("id = ?", id).Delete(&SystemBackupRun{}).Error
		},
		Run: func(ctx context.Context, id string) (*types.SystemBackupRun, error) {
			var run SystemBackupRun
			if err := s.db.WithContext(ctx).Where("id = ?", id).First(&run).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return nil, common.Classify(common.ErrNotFound, errors.New("system backup not found"))
				}
				return nil, err
			}
			return new(run.ToDTO()), nil
		},
		ListRuns: func(ctx context.Context, params pagination.QueryParams) ([]types.SystemBackupRun, pagination.Response, error) {
			var records []SystemBackupRun
			query := s.db.WithContext(ctx).Model(&SystemBackupRun{})
			if term := strings.TrimSpace(params.Search); term != "" {
				pattern := "%" + term + "%"
				query = query.Where("status LIKE ? OR trigger LIKE ? OR destination LIKE ? OR error LIKE ?", pattern, pattern, pattern, pattern)
			}
			response, err := pagination.PaginateAndSortDB(params, query, &records)
			if err != nil {
				return nil, pagination.Response{}, err
			}
			result := make([]types.SystemBackupRun, len(records))
			for i := range records {
				result[i] = records[i].ToDTO()
			}
			return result, response, nil
		},
		ExpiredRunIDs: func(ctx context.Context, policyID string, keep int) ([]string, error) {
			return backupInternal.ExpiredRunIDs(ctx, s.db, "system_backup_runs", policyID, keep)
		},
		ExpiredUnmanagedRunIDs: func(ctx context.Context, sweep types.UnmanagedBackupSweep) ([]string, error) {
			var orphanedIDs []string
			if err := s.db.WithContext(ctx).Model(&SystemBackupRun{}).
				Where("status <> ? AND trigger NOT IN ? AND COALESCE(policy_id, '') <> ''", SystemBackupStatusRunning,
					[]SystemBackupTrigger{SystemBackupTriggerSafety, SystemBackupTriggerManual}).
				Where("policy_id NOT IN (?)", s.db.Model(&backupInternal.Policy{}).Where("subject_kind = ?", backupInternal.PolicySystem).Select("id")).
				Pluck("id", &orphanedIDs).Error; err != nil {
				return nil, fmt.Errorf("failed to load orphaned system backups: %w", err)
			}
			return backupInternal.ExpiredUnmanagedRunIDs(ctx, s.db, "system_backup_runs", orphanedIDs, sweep)
		},
		RunsByID: func(ctx context.Context, ids []string) ([]*types.SystemBackupRun, error) {
			var records []SystemBackupRun
			if err := s.db.WithContext(ctx).Where("id IN ?", ids).Find(&records).Error; err != nil {
				return nil, err
			}
			result := make([]*types.SystemBackupRun, len(records))
			for i := range records {
				result[i] = new(records[i].ToDTO())
			}
			return result, nil
		},
		LatestPolicyRun: func(ctx context.Context, policyID string) (*types.SystemBackupRun, error) {
			var run SystemBackupRun
			err := s.db.WithContext(ctx).Where("policy_id = ?", policyID).Order("created_at DESC").First(&run).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, nil
			}
			if err != nil {
				return nil, err
			}
			return new(run.ToDTO()), nil
		},
		RemoteSnapshotIDs: func(ctx context.Context, destinationID string) ([]string, error) {
			var ids []string
			err := s.db.WithContext(ctx).Model(&SystemBackupRun{}).
				Where("s3_destination_id = ? AND remote_snapshot_id <> ''", destinationID).
				Pluck("remote_snapshot_id", &ids).Error
			return ids, err
		},
		LocalSnapshotIDs: func(ctx context.Context) ([]string, error) {
			var ids []string
			err := s.db.WithContext(ctx).Model(&SystemBackupRun{}).Where("local_snapshot_id <> ''").Pluck("local_snapshot_id", &ids).Error
			return ids, err
		},
		CountRuns: func(ctx context.Context) (int64, error) {
			var count int64
			err := s.db.WithContext(ctx).Model(&SystemBackupRun{}).Count(&count).Error
			return count, err
		},
		CountLocalRuns: func(ctx context.Context) (int64, error) {
			var count int64
			err := s.db.WithContext(ctx).Model(&SystemBackupRun{}).Where("local_snapshot_id <> ''").Count(&count).Error
			return count, err
		},
		CountVolumeRepositoryRuns: func(ctx context.Context) (int64, error) {
			var volumeRuns, projectRuns int64
			err := errors.Join(
				s.db.WithContext(ctx).Model(&volumeInternal.VolumeBackup{}).Where("format = ?", volumeInternal.VolumeBackupFormatRustic).Count(&volumeRuns).Error,
				s.db.WithContext(ctx).Table("project_backups").Count(&projectRuns).Error,
			)
			return volumeRuns + projectRuns, err
		},
		CountRunningVolumeBackups: func(ctx context.Context) (int64, error) {
			var volumeRuns, projectRuns int64
			err := errors.Join(
				s.db.WithContext(ctx).Model(&volumeInternal.VolumeBackup{}).Where("status = ?", volumeInternal.VolumeBackupStatusRunning).Count(&volumeRuns).Error,
				s.db.WithContext(ctx).Table("project_backups").Where("status = ?", types.VolumeBackupStatusRunning).Count(&projectRuns).Error,
			)
			return volumeRuns + projectRuns, err
		},
		ListHistory: func(ctx context.Context, params pagination.QueryParams) ([]types.SystemVolumeBackupHistoryEntry, pagination.Response, error) {
			query := s.db.WithContext(ctx).Table("(?) AS backup_history", s.db.Raw(systemBackupHistoryUnion))
			if term := strings.TrimSpace(params.Search); term != "" {
				pattern := "%" + term + "%"
				query = query.Where("id LIKE ? OR status LIKE ? OR trigger LIKE ? OR destination LIKE ? OR COALESCE(error, '') LIKE ? OR "+
					"resource_name LIKE ? OR resource_type LIKE ? OR type LIKE ?",
					pattern, pattern, pattern, pattern, pattern, pattern, pattern, pattern,
				)
			}
			query = pagination.ApplyFilter(query, "type", params.Filters["type"])
			query = pagination.ApplyFilter(query, "resource_type", params.Filters["resourceType"])
			query = pagination.ApplyFilter(query, "status", params.Filters["status"])
			var history []types.SystemVolumeBackupHistoryEntry
			page, err := pagination.PaginateAndSortDB(pagination.QueryParams{
				SearchQuery: params.SearchQuery,
				SortParams: pagination.SortParams{
					Sort:  cmp.Or(params.Sort, "createdAt"),
					Order: kit.Ternary(params.Sort == "", pagination.SortDesc, params.Order),
				},
				Params:  params.Params,
				Filters: params.Filters,
			}, query, &history)
			return history, page, err
		},
	}
}
