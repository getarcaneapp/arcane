package gitops

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/containerd/errdefs"
	"github.com/italypaleale/francis/builtin/workflow"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/fx"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"
	"kit.getarcane.app/concurrency"
	"kit.getarcane.app/mapping"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	"getarcane.dev/arcane/v3/internal/gitops/children/backup"
	gitopssync "getarcane.dev/arcane/v3/internal/gitops/children/sync"
	gitrepoInternal "getarcane.dev/arcane/v3/internal/gitrepo"
	"getarcane.dev/arcane/v3/internal/middleware"
	projectInternal "getarcane.dev/arcane/v3/internal/project"
	"getarcane.dev/arcane/v3/internal/scheduler/entityjobs"
	"getarcane.dev/arcane/v3/internal/scheduler/flow"
	"getarcane.dev/arcane/v3/internal/scheduler/jobcontext"
	"getarcane.dev/arcane/v3/internal/scheduler/runs"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	swarmInternal "getarcane.dev/arcane/v3/internal/swarm"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/gitutil"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/logging"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/arcane/v3/pkg/swarm"
	"getarcane.dev/arcane/v3/pkg/timeouts"
	"getarcane.dev/types/v3"
)

type (
	GitOpsSyncService struct {
		db              *database.DB
		dockerService   *dockerInternal.DockerClientService
		repoService     *gitrepoInternal.GitRepositoryService
		projectService  *projectInternal.ProjectService
		swarmService    *swarmInternal.SwarmService
		eventService    *eventInternal.EventService
		settingsService *settingsInternal.SettingsService

		jobs         *entityjobs.Registry
		engine       *flow.Engine
		syncWorkflow *flow.Workflow

		backups *backupRuntime
		sync    *gitopssync.Service
		backup  *backup.Service
	}
	syncTarget struct {
		EnvironmentID string `json:"environmentId"`
		SyncID        string `json:"syncId"`
	}
	lifecycleConfigInput struct {
		targetType    *string
		scriptPath    *string
		runnerImage   *string
		env           *string
		extraMounts   *string
		timeoutSec    *int
		networkMode   *string
		syncDirectory *bool
	}
	backupRuntime struct {
		branches map[string]*sync.Mutex
		timers   map[string]*time.Timer
		debounce time.Duration
		mu       sync.Mutex
	}

	GitOpsSyncServiceParams struct {
		fx.In

		DB              *database.DB
		RepoService     *gitrepoInternal.GitRepositoryService
		DockerService   *dockerInternal.DockerClientService
		ProjectService  *projectInternal.ProjectService
		SwarmService    *swarmInternal.SwarmService
		EventService    *eventInternal.EventService
		SettingsService *settingsInternal.SettingsService
		Ctx             context.Context
		Scheduler       types.DynamicScheduler
		Admission       *runs.Admission
	}

	SyncUpdate struct {
		Submitted map[string]bool
		Actor     types.Actor
		Request   types.GitOpsSync
	}

	SyncDelete struct {
		Actor       types.Actor
		RemoveStack bool
	}

	SyncRequest struct {
		Actor            types.Actor
		EnvironmentID    string
		SyncID           string
		Resolve          string
		Attempt          int
		ChangedFilesOnly bool
	}
)

const (
	defaultMaxSyncFiles        = 500
	defaultMaxSyncTotalSizeMB  = 50
	defaultMaxSyncBinarySizeMB = 10
	gitOpsSyncAdmissionScope   = "gitops-sync"
)

var (
	errBidirectionalOverride    = errors.New("a compose override path cannot be set on a bidirectional sync")
	errBidirectionalBinaryLimit = errors.New("the binary size limit does not apply to a bidirectional sync and must be 0")
	errRepositoryDisabled       = common.Classify(common.ErrBadRequest, &types.FieldError{Field: "repositoryId", Err: errors.New("repository is disabled")})

	syncRuns = func() metric.Int64Counter {
		counter, err := otel.Meter(logging.InstrumentationName).Int64Counter("arcane.gitops.syncs",
			metric.WithDescription("GitOps sync runs by outcome"), metric.WithUnit("{sync}"))
		if err != nil {
			otel.Handle(err)
		}
		return counter
	}()
)

// validateSwarmStackName rejects a stack sync whose name Docker Swarm would refuse at deploy time.
func validateSwarmStackName(targetType, stackName string) error {
	if strings.TrimSpace(targetType) != "swarm_stack" {
		return nil
	}
	if err := swarm.ValidateStackName(strings.TrimSpace(stackName)); err != nil {
		return common.Classify(common.ErrValidation, &types.FieldError{Field: "name", Err: err})
	}
	return nil
}

func (s *GitOpsSyncService) validateLifecycleConfig(ctx context.Context, current *projectInternal.GitOpsSync, in lifecycleConfigInput) error {
	var currentScript, currentRunner *string
	currentTargetType, currentSyncDirectory := "", false
	if current != nil {
		currentScript, currentRunner = current.PreDeployScriptPath, current.PreDeployRunnerImage
		currentTargetType, currentSyncDirectory = strings.TrimSpace(current.TargetType), current.SyncDirectory
	}
	currentTargetType = cmp.Or(currentTargetType, "project")
	targetType := cmp.Or(strings.TrimSpace(kit.FromPtr(in.targetType)), currentTargetType)
	scriptPath := strings.TrimSpace(kit.FromPtr(cmp.Or(in.scriptPath, currentScript)))
	invalid := func(field, message string) error {
		return common.Classify(common.ErrValidation, &types.FieldError{Field: field, Err: errors.New(message)})
	}

	lifecycleFieldSet := in.scriptPath != nil || in.runnerImage != nil || in.env != nil || in.extraMounts != nil || in.timeoutSec != nil || in.networkMode != nil
	targetTypeChanging := in.targetType != nil && strings.TrimSpace(*in.targetType) != currentTargetType
	if !lifecycleFieldSet && (scriptPath == "" || (in.syncDirectory == nil && !targetTypeChanging)) {
		return nil
	}
	// The kill switch only blocks edits to lifecycle fields, not unrelated edits to a sync that already has a hook.
	if lifecycleFieldSet && !s.settingsService.GetBoolSetting(ctx, "lifecycleEnabled") {
		return invalid("preDeployScriptPath", "Pre-deploy lifecycle hooks are disabled. An admin must enable lifecycleEnabled in settings before they can be configured.")
	}

	// scriptPath is a POSIX repo path, so path.IsAbs behaves the same on Windows.
	cleanedScript := filepath.ToSlash(filepath.Clean(scriptPath))
	switch {
	case scriptPath == "":
	case targetType == "swarm_stack":
		return invalid("preDeployScriptPath", "Pre-deploy lifecycle hooks are only supported for project syncs.")
	case len(scriptPath) > 256:
		return invalid("preDeployScriptPath", "Script path must be 256 characters or fewer.")
	case path.IsAbs(filepath.ToSlash(scriptPath)):
		return invalid("preDeployScriptPath", "Script path must be relative to the project directory.")
	case cleanedScript == ".." || strings.HasPrefix(cleanedScript, "../"):
		return invalid("preDeployScriptPath", "Script path must not escape the project directory.")
	case strings.TrimSpace(kit.FromPtr(cmp.Or(in.runnerImage, currentRunner))) == "" && strings.TrimSpace(s.settingsService.GetStringSetting(ctx, "lifecycleDefaultRunnerImage")) == "":
		return invalid("preDeployRunnerImage", "Runner image is required when a script path is set.")
	case !kit.FromPtr(cmp.Or(in.syncDirectory, &currentSyncDirectory)):
		return invalid("preDeployScriptPath", "Pre-deploy script requires \"Sync entire directory\" so the script is included in the synced files.")
	}

	if in.timeoutSec != nil {
		maxTimeoutSec := s.settingsService.GetIntSetting(ctx, "lifecycleMaxTimeoutSec")
		if *in.timeoutSec < 1 {
			return invalid("preDeployTimeoutSec", "Timeout must be at least 1 second.")
		}
		if maxTimeoutSec > 0 && *in.timeoutSec > maxTimeoutSec {
			return invalid("preDeployTimeoutSec", fmt.Sprintf("Timeout %ds exceeds the lifecycleMaxTimeoutSec setting (%ds).", *in.timeoutSec, maxTimeoutSec))
		}
	}
	if _, err := projectInternal.ParseEnvText(in.env); err != nil {
		return invalid("preDeployEnv", err.Error())
	}
	if _, err := projectInternal.ParseExtraMountsText(in.extraMounts); err != nil {
		return invalid("preDeployExtraMounts", err.Error())
	}
	return nil
}

func NewGitOpsSyncService(p GitOpsSyncServiceParams) *GitOpsSyncService {
	s := &GitOpsSyncService{
		db:              p.DB,
		dockerService:   p.DockerService,
		repoService:     p.RepoService,
		projectService:  p.ProjectService,
		swarmService:    p.SwarmService,
		eventService:    p.EventService,
		settingsService: p.SettingsService,
		jobs: entityjobs.New(entityjobs.Config{
			Lifecycle:      p.Ctx,
			Scheduler:      p.Scheduler,
			Admission:      p.Admission,
			JobPrefix:      entityjobs.GitOpsSyncJobPrefix,
			AdmissionScope: gitOpsSyncAdmissionScope,
		}),
		backups: &backupRuntime{branches: map[string]*sync.Mutex{}, timers: map[string]*time.Timer{}, debounce: backup.DefaultBackupSaveDebounce},
	}
	logError := func(ctx context.Context, syncRecord *projectInternal.GitOpsSync, actor types.Actor, errorMsg string) {
		_, _ = s.eventService.CreateEvent(ctx, eventInternal.CreateEventRequest{
			Type:          eventInternal.EventTypeGitSyncError,
			Severity:      eventInternal.EventSeverityError,
			Title:         "Git sync failed",
			Description:   fmt.Sprintf("Failed to sync '%s': %s", syncRecord.Name, errorMsg),
			ResourceType:  new("git_sync"),
			ResourceID:    new(syncRecord.ID),
			ResourceName:  new(syncRecord.Name),
			UserID:        new(actor.ID),
			Username:      new(actor.Username),
			EnvironmentID: new(syncRecord.EnvironmentID),
		})
	}
	s.sync = gitopssync.New(gitopssync.Params{
		DB:             p.DB,
		RepoService:    p.RepoService,
		ProjectService: p.ProjectService,
		SwarmService:   p.SwarmService,
		EventService:   p.EventService,
		LogError:       logError,
		UnregisterJob:  s.jobs.Unregister,
	})
	s.backup = backup.New(backup.Params{
		DB:             p.DB,
		RepoService:    p.RepoService,
		ProjectService: p.ProjectService,
		EventService:   p.EventService,
		LogError:       logError,
		BranchLock:     s.backups.branchLock,
	})
	return s
}

func (s *GitOpsSyncService) RegisterWorkflows(engine *flow.Engine) error {
	s.engine = engine
	syncWorkflow, err := engine.Define(flow.Definition{
		Name:        "gitops-sync",
		Version:     1,
		Fingerprint: "f693aa29ca10c373e1b9d39ab25dee6e396ced7cea2bcfef76f41dba571d576a",
		Concurrency: 16,
		Timeout:     time.Hour,
		Steps: []workflow.StepSpec{
			workflow.Step("sync", engine.Handler(func(ctx context.Context, t flow.Task) (any, error) {
				var target syncTarget
				if err := t.Payload(&target); err != nil {
					return nil, err
				}
				// The row is re-read on every run, so a deleted sync unregisters itself and a disabled one skips.
				syncRecord, err := s.getSyncByID(ctx, target.EnvironmentID, target.SyncID, false)
				if errors.Is(err, common.ErrNotFound) {
					slog.InfoContext(ctx, "gitops auto-sync job unregistering; sync no longer exists", "syncId", target.SyncID)
					s.jobs.Unregister(ctx, target.SyncID)
					return types.SchedulerOutcome{Status: types.RunStatusSkipped}, nil
				}
				if err != nil {
					return nil, common.Classify(common.ErrUnavailable, err)
				}
				if !syncRecord.AutoSync {
					return types.SchedulerOutcome{Status: types.RunStatusSkipped}, nil
				}
				if previous, ok := jobcontext.Run(ctx); ok {
					if outcome := jobcontext.ConfirmedTarget(previous, target.SyncID); outcome.Status == types.RunStatusSucceeded {
						return outcome, nil
					}
				}
				if runningErr := jobcontext.Progress(ctx, types.TargetOutcome{ID: target.SyncID, Status: types.RunStatusRunning}); runningErr != nil {
					return nil, runningErr
				}
				result, err := s.PerformSync(ctx, SyncRequest{
					Attempt:       t.Attempt(),
					EnvironmentID: target.EnvironmentID,
					SyncID:        target.SyncID,
					Actor:         types.SystemUser,
				})
				if errors.Is(err, errRepositoryDisabled) {
					// The target was already saved as running, so it has to be replaced.
					return types.SchedulerOutcome{
						Status:  types.RunStatusSkipped,
						Message: err.Error(),
						Targets: []types.TargetOutcome{{ID: target.SyncID, Status: types.RunStatusSkipped}},
					}, nil
				}
				if err != nil {
					slog.ErrorContext(ctx, "gitops auto-sync run failed", "syncId", target.SyncID, "error", err)
					return nil, err
				}
				if !result.Success {
					return types.SchedulerOutcome{Status: types.RunStatusSkipped, Message: result.Message}, nil
				}
				if succeededErr := jobcontext.Progress(ctx, types.TargetOutcome{ID: target.SyncID, Status: types.RunStatusSucceeded}); succeededErr != nil {
					return nil, succeededErr
				}
				return types.SchedulerOutcome{Status: types.RunStatusSucceeded, Message: result.Message}, nil
			}), workflow.WithMaxAttempts(3), workflow.WithRetryBackoff(30*time.Second, 2*time.Minute)),
		},
	})
	s.syncWorkflow = syncWorkflow
	return err
}

func (s *GitOpsSyncService) registerSyncJob(ctx context.Context, syncID, environmentID string, intervalMinutes int) {
	schedule := fmt.Sprintf("@every %dm", max(intervalMinutes, 1))
	s.jobs.Add(ctx, &flow.Job{
		Engine:   s.engine,
		Workflow: s.syncWorkflow,
		JobName:  s.jobs.JobName(syncID),
		Payload:  syncTarget{EnvironmentID: environmentID, SyncID: syncID},
		ScheduleFn: func(context.Context) string {
			return schedule
		},
		ShouldRunFn: func(context.Context) bool {
			return environmentID != "0" || s.dockerService.LocalDockerEnabled()
		},
		SkipRunFn: func(runCtx context.Context) string {
			run, _ := jobcontext.Run(runCtx)
			syncRecord, err := s.GetSyncByID(runCtx, environmentID, syncID)
			if err != nil || len(run.Outcome.Targets) > 0 {
				return ""
			}
			// Checked before Unchanged, which polls the remote and refreshes last_sync_at.
			if syncRecord.Repository != nil && !syncRecord.Repository.Enabled {
				return errRepositoryDisabled.Error()
			}
			if !s.sync.Unchanged(runCtx, syncRecord) {
				return ""
			}
			if syncRecord.Mode != types.GitOpsSyncModeDiscover {
				if _, driftErr := s.checkDrift(runCtx, syncRecord); driftErr != nil {
					slog.WarnContext(runCtx, "Failed to check GitOps drift", "syncId", syncID, "error", driftErr)
				}
			}
			return "Branch " + syncRecord.Branch + " is unchanged at " + kit.FromPtr(syncRecord.LastSyncCommit)
		},
	})
}

func (s *GitOpsSyncService) kickSync(ctx context.Context, syncID, trigger string) {
	if _, err := s.jobs.Scheduler().Submit(ctx, types.SchedulerRequest{JobID: s.jobs.JobName(syncID), EnvironmentID: "0", Trigger: trigger}); err != nil {
		slog.ErrorContext(ctx, "gitops sync admission failed", "syncId", syncID, "trigger", trigger, "error", err)
	}
}

func (s *GitOpsSyncService) RegisterAutoSyncJobsOnStartup(ctx context.Context) {
	var syncs []projectInternal.GitOpsSync
	if err := s.db.WithContext(ctx).
		Where("auto_sync = ? AND environment_id IN (SELECT id FROM environments)", true).
		Find(&syncs).Error; err != nil {
		slog.ErrorContext(ctx, "Failed to load auto-sync jobs on startup", "error", err)
		return
	}
	for _, syncRecord := range syncs {
		s.registerSyncJob(ctx, syncRecord.ID, syncRecord.EnvironmentID, syncRecord.SyncInterval)
		if syncRecord.EnvironmentID == "0" && !s.dockerService.LocalDockerEnabled() {
			continue
		}
		overdue := syncRecord.LastSyncAt == nil || time.Since(*syncRecord.LastSyncAt) > time.Duration(max(syncRecord.SyncInterval, 1))*time.Minute
		if overdue || (slices.Contains(projectInternal.GitOpsPushModes, syncRecord.Mode) && syncRecord.BackupPending) {
			s.kickSync(ctx, syncRecord.ID, "startup")
		}
	}
	slog.InfoContext(ctx, "Registered gitops auto-sync jobs on startup", "count", len(syncs))
}

func (s *GitOpsSyncService) getEnvironmentSyncLimits(_ context.Context) (int, int64, int64) {
	cfg := s.settingsService.GetSettingsConfig()
	maxFiles := parseSyncLimit(cfg.GitSyncMaxFiles.Value, defaultMaxSyncFiles)
	maxTotalSizeMB := parseSyncLimit(cfg.GitSyncMaxTotalSizeMb.Value, defaultMaxSyncTotalSizeMB)
	maxBinarySizeMB := parseSyncLimit(cfg.GitSyncMaxBinarySizeMb.Value, defaultMaxSyncBinarySizeMB)
	return maxFiles, int64(maxTotalSizeMB) << 20, int64(maxBinarySizeMB) << 20
}

func (s *GitOpsSyncService) getEffectiveSyncLimits(ctx context.Context, syncRecord *projectInternal.GitOpsSync) (int, int64, int64) {
	maxFiles, maxTotalSize, maxBinarySize := s.getEnvironmentSyncLimits(ctx)
	return kit.Ternary(s.settingsService.IsConfigured("gitSyncMaxFiles"), maxFiles, syncRecord.MaxSyncFiles),
		kit.Ternary(s.settingsService.IsConfigured("gitSyncMaxTotalSizeMb"), maxTotalSize, syncRecord.MaxSyncTotalSize),
		kit.Ternary(syncRecord.Mode != types.GitOpsSyncModeBidirectional && s.settingsService.IsConfigured("gitSyncMaxBinarySizeMb"), maxBinarySize, syncRecord.MaxSyncBinarySize)
}

func (s *GitOpsSyncService) GetSyncsPaginated(ctx context.Context, environmentID string, params pagination.QueryParams) ([]types.GitOpsSync, pagination.Response, types.GitOpsSyncCounts, error) {
	var syncs []projectInternal.GitOpsSync
	q := s.db.WithContext(ctx).Model(&projectInternal.GitOpsSync{}).
		Where("environment_id = ?", environmentID)
	if ps, ok := middleware.PermissionsFromContext(ctx); ok && !ps.Allows(authz.PermGitOpsList, environmentID) {
		syncIDs := ps.ResourceIDs(authz.PermGitOpsList, environmentID, authz.ResourceTypeGitOps)
		projectIDs := ps.ResourceIDs(authz.PermGitOpsList, environmentID, authz.ResourceTypeProject)
		switch {
		case len(syncIDs) > 0 && len(projectIDs) > 0:
			q = q.Where("id IN ? OR project_id IN ?", syncIDs, projectIDs)
		case len(syncIDs) > 0:
			q = q.Where("id IN ?", syncIDs)
		case len(projectIDs) > 0:
			q = q.Where("project_id IN ?", projectIDs)
		default:
			return []types.GitOpsSync{}, pagination.BuildResponse(0, 0, params), types.GitOpsSyncCounts{}, nil
		}
	}

	if term := strings.TrimSpace(params.Search); term != "" {
		searchPattern := "%" + term + "%"
		q = q.Where(
			"name LIKE ? OR branch LIKE ? OR compose_path LIKE ? OR backup_directory LIKE ? OR discover_path LIKE ?",
			searchPattern, searchPattern, searchPattern, searchPattern, searchPattern,
		)
	}

	q = pagination.ApplyBooleanFilter(q, "auto_sync", params.Filters["autoSync"])
	q = pagination.ApplyFilter(q, "mode", params.Filters["mode"])

	q = pagination.ApplyFilter(q, "repository_id", params.Filters["repositoryId"])
	q = pagination.ApplyFilter(q, "project_id", params.Filters["projectId"])
	q = pagination.ApplyFilter(q, "parent_sync_id", params.Filters["parentSyncId"])

	var row struct {
		Total         int64
		Active        int64
		Successful    int64
		Backups       int64
		Bidirectional int64
		Discover      int64
	}
	if err := q.Session(&gorm.Session{}).Select(
		"COUNT(*) AS total, "+
			"COALESCE(SUM(CASE WHEN auto_sync = ? THEN 1 ELSE 0 END), 0) AS active, "+
			"COALESCE(SUM(CASE WHEN last_sync_status = ? THEN 1 ELSE 0 END), 0) AS successful, "+
			"COALESCE(SUM(CASE WHEN mode = ? THEN 1 ELSE 0 END), 0) AS backups, "+
			"COALESCE(SUM(CASE WHEN mode = ? THEN 1 ELSE 0 END), 0) AS bidirectional, "+
			"COALESCE(SUM(CASE WHEN mode = ? THEN 1 ELSE 0 END), 0) AS discover",
		true, "success", types.GitOpsSyncModeBackup, types.GitOpsSyncModeBidirectional, types.GitOpsSyncModeDiscover,
	).Scan(&row).Error; err != nil {
		return nil, pagination.Response{}, types.GitOpsSyncCounts{}, fmt.Errorf("failed to get sync counts: %w", err)
	}
	counts := types.GitOpsSyncCounts{
		TotalSyncs:         int(row.Total),
		ActiveSyncs:        int(row.Active),
		SuccessfulSyncs:    int(row.Successful),
		DeploySyncs:        int(row.Total - row.Backups - row.Bidirectional - row.Discover),
		BackupSyncs:        int(row.Backups),
		BidirectionalSyncs: int(row.Bidirectional),
		DiscoverSyncs:      int(row.Discover),
	}

	paginationResp, err := pagination.PaginateAndSortDB(pagination.QueryParams{ //exhaustruct:enforce
		Filters:     params.Filters,
		SortParams:  params.SortParams,
		SearchQuery: params.SearchQuery,
		Params: pagination.Params{ //exhaustruct:enforce
			KnownTotal: &row.Total,
			Start:      params.Start,
			Limit:      params.Limit,
			SkipCount:  params.SkipCount,
		},
	}, q.Omit("ManagedHashes", "DeployedServices", "LastBackupSnapshot").Preload("Repository"), &syncs)
	if err != nil {
		return nil, pagination.Response{}, types.GitOpsSyncCounts{}, fmt.Errorf("failed to paginate gitops syncs: %w", err)
	}

	for i := range syncs {
		syncs[i].MaxSyncFiles, syncs[i].MaxSyncTotalSize, syncs[i].MaxSyncBinarySize = s.getEffectiveSyncLimits(ctx, &syncs[i])
	}
	out, mapErr := mapping.MapSlice[projectInternal.GitOpsSync, types.GitOpsSync](syncs)
	if mapErr != nil {
		return nil, pagination.Response{}, types.GitOpsSyncCounts{}, fmt.Errorf("failed to map syncs: %w", mapErr)
	}

	return out, paginationResp, counts, nil
}

func (s *GitOpsSyncService) AggregateSyncs(ctx context.Context, params pagination.QueryParams) (types.PaginatedWithCounts[types.GitOpsSync, types.GitOpsSyncCounts], error) {
	config := pagination.Config[types.GitOpsSync]{
		SortBindings: []pagination.SortBinding[types.GitOpsSync]{
			{Key: "name", Fn: func(a, b types.GitOpsSync) int { return strings.Compare(a.Name, b.Name) }},
			{Key: "repositoryId", Fn: func(a, b types.GitOpsSync) int { return strings.Compare(a.RepositoryID, b.RepositoryID) }},
			{Key: "branch", Fn: func(a, b types.GitOpsSync) int { return strings.Compare(a.Branch, b.Branch) }},
			{Key: "composePath", Fn: func(a, b types.GitOpsSync) int { return strings.Compare(a.ComposePath, b.ComposePath) }},
			{Key: "projectName", Fn: func(a, b types.GitOpsSync) int { return strings.Compare(a.ProjectName, b.ProjectName) }},
			{Key: "syncInterval", Fn: func(a, b types.GitOpsSync) int { return cmp.Compare(a.SyncInterval, b.SyncInterval) }},
			{Key: "autoSync", Fn: func(a, b types.GitOpsSync) int {
				return cmp.Compare(kit.Ternary(a.AutoSync, 1, 0), kit.Ternary(b.AutoSync, 1, 0))
			}},
			{Key: "lastSyncAt", Fn: func(a, b types.GitOpsSync) int {
				return kit.FromPtr(a.LastSyncAt).Compare(kit.FromPtr(b.LastSyncAt))
			}},
		},
	}
	var counts types.GitOpsSyncCounts
	page, err := handlerutil.AggregatePaginated(ctx, config, params, handlerutil.WithCounts(&counts, func(acc, next types.GitOpsSyncCounts) types.GitOpsSyncCounts {
		return types.GitOpsSyncCounts{
			TotalSyncs:         acc.TotalSyncs + next.TotalSyncs,
			ActiveSyncs:        acc.ActiveSyncs + next.ActiveSyncs,
			SuccessfulSyncs:    acc.SuccessfulSyncs + next.SuccessfulSyncs,
			DeploySyncs:        acc.DeploySyncs + next.DeploySyncs,
			BackupSyncs:        acc.BackupSyncs + next.BackupSyncs,
			BidirectionalSyncs: acc.BidirectionalSyncs + next.BidirectionalSyncs,
			DiscoverSyncs:      acc.DiscoverSyncs + next.DiscoverSyncs,
		}
	}))
	if err != nil {
		return types.PaginatedWithCounts[types.GitOpsSync, types.GitOpsSyncCounts]{}, err
	}
	return types.PaginatedWithCounts[types.GitOpsSync, types.GitOpsSyncCounts]{
		Success:            page.Success,
		Data:               page.Data,
		Counts:             counts,
		Pagination:         page.Pagination,
		FailedEnvironments: page.FailedEnvironments,
	}, nil
}

func (s *GitOpsSyncService) GetSyncByID(ctx context.Context, environmentID, id string) (*projectInternal.GitOpsSync, error) {
	syncRecord, err := s.getSyncByID(ctx, environmentID, id, true)
	if err != nil {
		if errors.Is(err, common.ErrNotFound) {
			slog.WarnContext(ctx, "GitOps sync not found", "syncId", id, "environmentId", environmentID)
			return nil, err
		}
		slog.ErrorContext(ctx, "Failed to get GitOps sync", "syncId", id, "environmentId", environmentID, "error", err)
		return nil, err
	}
	syncRecord.MaxSyncFiles, syncRecord.MaxSyncTotalSize, syncRecord.MaxSyncBinarySize = s.getEffectiveSyncLimits(ctx, syncRecord)
	return syncRecord, nil
}

func (s *GitOpsSyncService) getSyncByID(ctx context.Context, environmentID, id string, preloadAssociations bool) (*projectInternal.GitOpsSync, error) {
	var syncRecord projectInternal.GitOpsSync
	q := s.db.WithContext(ctx).Where("id = ?", id)
	if preloadAssociations {
		q = q.Preload("Repository").Preload("Project")
	}
	if environmentID != "" {
		q = q.Where("environment_id = ?", environmentID)
	}
	if err := q.First(&syncRecord).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, common.Classify(common.ErrNotFound, errors.New("GitOps sync not found"))
		}
		return nil, fmt.Errorf("failed to get sync: %w", err)
	}
	return &syncRecord, nil
}

func (s *GitOpsSyncService) CreateSync(ctx context.Context, environmentID string, change SyncUpdate) (*projectInternal.GitOpsSync, error) {
	if environmentID == "0" && !s.dockerService.LocalDockerEnabled() {
		return nil, common.ErrLocalDockerDisabled
	}
	slog.InfoContext(ctx, "Creating GitOps sync", "environmentId", environmentID, "name", change.Request.Name, "repositoryId", change.Request.RepositoryID)

	mode := cmp.Or(change.Request.Mode, types.GitOpsSyncModeDeploy)
	switch {
	case strings.TrimSpace(change.Request.Name) == "":
		return nil, common.Classify(common.ErrValidation, &types.FieldError{Field: "name", Err: errors.New("name is required")})
	case strings.TrimSpace(change.Request.RepositoryID) == "":
		return nil, common.Classify(common.ErrValidation, &types.FieldError{Field: "repositoryId", Err: errors.New("repository is required")})
	case strings.TrimSpace(change.Request.Branch) == "":
		return nil, common.Classify(common.ErrValidation, &types.FieldError{Field: "branch", Err: errors.New("branch is required")})
	case mode != types.GitOpsSyncModeDeploy && mode != types.GitOpsSyncModeDiscover && !slices.Contains(projectInternal.GitOpsPushModes, mode):
		return nil, common.Classify(common.ErrValidation, &types.FieldError{Field: "mode", Err: fmt.Errorf("unsupported sync mode %q", change.Request.Mode)})
	case mode != types.GitOpsSyncModeDiscover && hasDiscoverOptions(change.Request, change.Submitted):
		return nil, common.Classify(common.ErrValidation, &types.FieldError{Field: "mode", Err: errors.New("discovery options require mode \"discover\"")})
	case (mode == types.GitOpsSyncModeDeploy || mode == types.GitOpsSyncModeDiscover) &&
		(change.Request.BackupDirectory != "" || len(change.Request.BackupPaths) > 0 || change.Submitted["backupOnSave"] || change.Request.CommitMessage != ""):
		return nil, common.Classify(common.ErrValidation, &types.FieldError{Field: "mode", Err: errors.New("backup options require mode \"backup\" or \"bidirectional\"")})
	case mode == types.GitOpsSyncModeDiscover && strings.TrimSpace(kit.FromPtr(change.Request.ProjectID)) != "":
		return nil, common.Classify(common.ErrValidation, &types.FieldError{Field: "projectId", Err: errors.New("a discovery sync cannot be linked to a single project")})
	case mode == types.GitOpsSyncModeDiscover && (strings.TrimSpace(change.Request.ComposePath) != "" || strings.TrimSpace(change.Request.ComposeOverridePath) != ""):
		return nil, common.Classify(common.ErrValidation, &types.FieldError{Field: "composePath", Err: errors.New("compose path and override path cannot be set on a discovery sync")})
	case mode == types.GitOpsSyncModeBidirectional && change.Request.TargetType != "" && change.Request.TargetType != "project":
		return nil, common.Classify(common.ErrValidation, &types.FieldError{Field: "targetType", Err: errors.New("a bidirectional sync must target a project")})
	case mode == types.GitOpsSyncModeBidirectional && strings.TrimSpace(change.Request.ComposeOverridePath) != "":
		return nil, common.Classify(common.ErrValidation, &types.FieldError{Field: "composeOverridePath", Err: errBidirectionalOverride})
	case mode == types.GitOpsSyncModeBidirectional && change.Submitted["maxSyncBinarySize"] && change.Request.MaxSyncBinarySize != 0:
		return nil, common.Classify(common.ErrValidation, &types.FieldError{Field: "maxSyncBinarySize", Err: errBidirectionalBinaryLimit})
	case mode == types.GitOpsSyncModeBackup &&
		(change.Request.TargetType != "" && change.Request.TargetType != "project" ||
			change.Request.SyncDirectory || change.Request.PullImageAfterSync || change.Request.RedeployAfterSync ||
			hasBackupDisallowedRedeployPolicy(change.Request, change.Submitted) ||
			change.Submitted["composeOverridePath"] || change.Submitted["envContent"] ||
			hasPreDeployConfig(change.Submitted)):
		return nil, common.Classify(common.ErrValidation, &types.FieldError{Field: "mode", Err: errors.New("deployment options cannot be set on a backup sync")})
	case mode == types.GitOpsSyncModeDeploy && strings.TrimSpace(change.Request.ComposePath) == "":
		return nil, common.Classify(common.ErrValidation, &types.FieldError{Field: "composePath", Err: errors.New("compose path is required")})
	}
	if mode != types.GitOpsSyncModeDiscover {
		if err := validateSwarmStackName(change.Request.TargetType, cmp.Or(change.Request.ProjectName, change.Request.Name)); err != nil {
			return nil, err
		}
	}
	var discoverPath string
	var discoverInclude, discoverExclude []string
	if mode == types.GitOpsSyncModeDiscover {
		var discoverErr error
		discoverPath, discoverInclude, discoverExclude, discoverErr = validateDiscoverSyncOptions(change.Request)
		if discoverErr != nil {
			return nil, discoverErr
		}
	}

	repo, err := s.repoService.GetRepositoryByID(ctx, change.Request.RepositoryID)
	if err != nil {
		slog.ErrorContext(ctx, "Repository not found for GitOps sync", "repositoryId", change.Request.RepositoryID, "error", err)
		return nil, fmt.Errorf("repository not found: %w", err)
	}
	if !repo.Enabled {
		return nil, errRepositoryDisabled
	}
	slog.InfoContext(ctx, "Found repository for GitOps sync", "repositoryId", change.Request.RepositoryID, "repositoryName", repo.Name)

	if limitsErr := validateSyncLimits(&change.Request.MaxSyncFiles, &change.Request.MaxSyncTotalSize, &change.Request.MaxSyncBinarySize); limitsErr != nil {
		return nil, limitsErr
	}
	lifecycleCfg := lifecycleConfigInput{
		targetType:    &change.Request.TargetType,
		scriptPath:    kit.Ternary(change.Submitted["preDeployScriptPath"], new(kit.FromPtr(change.Request.PreDeployScriptPath)), nil),
		runnerImage:   kit.Ternary(change.Submitted["preDeployRunnerImage"], new(kit.FromPtr(change.Request.PreDeployRunnerImage)), nil),
		env:           kit.Ternary(change.Submitted["preDeployEnv"], new(kit.FromPtr(change.Request.PreDeployEnv)), nil),
		extraMounts:   kit.Ternary(change.Submitted["preDeployExtraMounts"], new(kit.FromPtr(change.Request.PreDeployExtraMounts)), nil),
		timeoutSec:    kit.Ternary(change.Submitted["preDeployTimeoutSec"], &change.Request.PreDeployTimeoutSec, nil),
		networkMode:   kit.Ternary(change.Submitted["preDeployNetworkMode"], &change.Request.PreDeployNetworkMode, nil),
		syncDirectory: kit.Ternary(change.Submitted["syncDirectory"], &change.Request.SyncDirectory, nil),
	}
	if lifecycleErr := s.validateLifecycleConfig(ctx, nil, lifecycleCfg); lifecycleErr != nil {
		return nil, lifecycleErr
	}

	redeployPolicy, err := resolveRedeployPolicy(change.Request, change.Submitted, "")
	if err != nil {
		return nil, err
	}
	if targetErr := validateRedeployPolicyForTarget(change.Request.TargetType, redeployPolicy); targetErr != nil {
		return nil, targetErr
	}

	defaultMaxFiles, defaultMaxTotalSize, defaultMaxBinarySize := s.getEnvironmentSyncLimits(ctx)
	syncRecord := projectInternal.GitOpsSync{
		Name:                 change.Request.Name,
		EnvironmentID:        environmentID,
		RepositoryID:         change.Request.RepositoryID,
		Branch:               change.Request.Branch,
		ComposePath:          change.Request.ComposePath,
		ComposeOverridePath:  strings.TrimSpace(change.Request.ComposeOverridePath),
		EnvContent:           nullableTrimmedString(change.Request.EnvContent),
		TargetType:           change.Request.TargetType,
		ProjectName:          kit.Ternary(mode == types.GitOpsSyncModeDiscover, "", cmp.Or(change.Request.ProjectName, change.Request.Name)),
		Mode:                 mode,
		DiscoverPath:         discoverPath,
		DiscoverInclude:      discoverInclude,
		DiscoverExclude:      discoverExclude,
		DiscoverPrune:        mode == types.GitOpsSyncModeDiscover && change.Request.DiscoverPrune,
		AutoSync:             change.Request.AutoSync,
		SyncInterval:         kit.Ternary(change.Submitted["syncInterval"], change.Request.SyncInterval, 60),
		SyncDirectory:        change.Request.SyncDirectory,
		PullImageAfterSync:   change.Request.PullImageAfterSync,
		RedeployAfterSync:    redeployPolicy == types.GitOpsRedeployPolicyAlways,
		RedeployPolicy:       redeployPolicy,
		MaxSyncFiles:         kit.Ternary(change.Submitted["maxSyncFiles"], change.Request.MaxSyncFiles, defaultMaxFiles),
		MaxSyncTotalSize:     kit.Ternary(change.Submitted["maxSyncTotalSize"], change.Request.MaxSyncTotalSize, defaultMaxTotalSize),
		MaxSyncBinarySize:    kit.Ternary(change.Submitted["maxSyncBinarySize"] || mode == types.GitOpsSyncModeBidirectional, change.Request.MaxSyncBinarySize, defaultMaxBinarySize),
		BackupOnSave:         true,
		PreDeployScriptPath:  nullableTrimmedString(change.Request.PreDeployScriptPath),
		PreDeployRunnerImage: nullableTrimmedString(change.Request.PreDeployRunnerImage),
		PreDeployEnv:         nullableTrimmedString(change.Request.PreDeployEnv),
		PreDeployExtraMounts: nullableTrimmedString(change.Request.PreDeployExtraMounts),
		PreDeployTimeoutSec:  kit.Ternary(change.Submitted["preDeployTimeoutSec"], change.Request.PreDeployTimeoutSec, types.LifecycleDefaultTimeoutSec),
		PreDeployNetworkMode: cmp.Or(strings.TrimSpace(change.Request.PreDeployNetworkMode), "none"),
	}
	if mode != types.GitOpsSyncModeBackup {
		if sourceErr := validateDeploySource(syncRecord); sourceErr != nil {
			return nil, sourceErr
		}
	}

	adoptedProject, err := s.insertSyncRecord(ctx, &syncRecord, change.Request, change.Submitted, mode)
	if err != nil {
		return nil, err
	}
	slog.InfoContext(ctx, "GitOps sync created successfully", "syncId", syncRecord.ID, "name", syncRecord.Name)
	if adoptedProject != nil {
		adoptedProject.GitOpsManagedBy = &syncRecord.ID
		if linkErr := s.projectService.EnsureGitOpsProjectLinked(ctx, &syncRecord, adoptedProject); linkErr != nil {
			return nil, fmt.Errorf("failed to link existing project: %w", linkErr)
		}
	}

	_, _ = s.eventService.CreateEvent(ctx, eventInternal.CreateEventRequest{
		Type:          eventInternal.EventTypeGitSyncCreate,
		Severity:      eventInternal.EventSeveritySuccess,
		Title:         "Git sync created",
		Description:   fmt.Sprintf("Created git sync configuration '%s'", syncRecord.Name),
		ResourceType:  new("git_sync"),
		ResourceID:    new(syncRecord.ID),
		ResourceName:  new(syncRecord.Name),
		UserID:        new(change.Actor.ID),
		Username:      new(change.Actor.Username),
		EnvironmentID: new(syncRecord.EnvironmentID),
	})

	// The sync exists even when its first run fails, so that failure can be retried rather than failing creation.
	if _, syncErr := s.PerformSync(ctx, SyncRequest{
		EnvironmentID: syncRecord.EnvironmentID,
		SyncID:        syncRecord.ID,
		Actor:         change.Actor,
	}); syncErr != nil {
		slog.ErrorContext(ctx, "Failed to perform initial sync after creation", "syncId", syncRecord.ID, "error", syncErr)
	}
	// The initial sync above already ran, so the job needs no kick.
	if syncRecord.AutoSync {
		s.registerSyncJob(ctx, syncRecord.ID, syncRecord.EnvironmentID, syncRecord.SyncInterval)
	}
	return s.GetSyncByID(ctx, "", syncRecord.ID)
}

func (s *GitOpsSyncService) insertSyncRecord(
	ctx context.Context, syncRecord *projectInternal.GitOpsSync, req types.GitOpsSync, submitted map[string]bool, mode string,
) (*projectInternal.Project, error) {
	var adoptedProject *projectInternal.Project
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if mode != types.GitOpsSyncModeBackup && strings.TrimSpace(kit.FromPtr(req.ProjectID)) != "" {
			if strings.TrimSpace(req.TargetType) == "swarm_stack" {
				return common.Classify(common.ErrValidation, &types.FieldError{Field: "projectId", Err: errors.New("an existing project cannot be linked to a swarm stack sync")})
			}
			project, err := projectInternal.LockProjectForSync(tx, kit.FromPtr(req.ProjectID))
			if err != nil {
				return err
			}
			if strings.TrimSpace(kit.FromPtr(project.GitOpsManagedBy)) != "" {
				return common.Classify(common.ErrConflict, errors.New("project is already deployed from Git"))
			}
			var backups int64
			if countErr := tx.Model(&projectInternal.GitOpsSync{}).Where("mode IN ? AND project_id = ?", projectInternal.GitOpsPushModes, project.ID).Count(&backups).Error; countErr != nil {
				return fmt.Errorf("failed to check existing backups: %w", countErr)
			}
			if backups > 0 {
				return common.Classify(common.ErrConflict, errors.New("project is backed up to Git; disconnect that backup before deploying it from Git"))
			}
			if rootErr := s.projectService.EnsureProjectPathUnderRoot(ctx, project); rootErr != nil {
				return rootErr
			}
			adoptedProject = project
			syncRecord.ProjectID = &project.ID
			syncRecord.ProjectName = project.Name
		}
		if slices.Contains(projectInternal.GitOpsPushModes, mode) {
			if err := s.backup.ApplyCreate(ctx, tx, req, submitted, syncRecord); err != nil {
				return err
			}
		}

		// Select("*") persists explicit zero values, such as unlimited sync limits, instead of column defaults.
		if err := tx.Select("*").Omit("Environment", "Repository", "Project").Create(syncRecord).Error; err != nil { //nolint:unqueryvet // intentional Select("*"); see comment above
			message := strings.ToLower(err.Error())
			if errors.Is(err, gorm.ErrDuplicatedKey) || strings.Contains(message, "unique constraint") || strings.Contains(message, "duplicate key") {
				return common.Classify(common.ErrConflict, errors.New("project already has a Git backup; disconnect it first"))
			}
			slog.ErrorContext(ctx, "Failed to create GitOps sync in database", "name", req.Name, "repositoryId", req.RepositoryID, "environmentId", syncRecord.EnvironmentID, "error", err)
			return fmt.Errorf("failed to create sync: %w", err)
		}
		if adoptedProject == nil {
			return nil
		}
		linked := tx.Model(&projectInternal.Project{}).
			Where("id = ? AND (gitops_managed_by IS NULL OR gitops_managed_by = '')", adoptedProject.ID).
			Update("gitops_managed_by", syncRecord.ID)
		if linked.Error != nil {
			return fmt.Errorf("failed to link existing project: %w", linked.Error)
		}
		if linked.RowsAffected != 1 {
			return common.Classify(common.ErrConflict, errors.New("project is already deployed from Git"))
		}
		return nil
	})
	return adoptedProject, err
}

// A push-mode destination change waits for the running sync and holds its lease, so the baseline checked against the new branch cannot move before the save.
func (s *GitOpsSyncService) leaseDestinationChange(ctx context.Context, syncRecord *projectInternal.GitOpsSync, change SyncUpdate) (*projectInternal.GitOpsSync, *runs.Lease, error) {
	repositoryChanged := change.Submitted["repositoryId"] && change.Request.RepositoryID != syncRecord.RepositoryID
	branchChanged := change.Submitted["branch"] && change.Request.Branch != syncRecord.Branch
	if !slices.Contains(projectInternal.GitOpsPushModes, syncRecord.Mode) || (!repositoryChanged && !branchChanged) {
		return syncRecord, nil, nil
	}
	lease, err := s.jobs.Acquire(ctx, syncRecord.ID)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to wait for the running GitOps sync: %w", err)
	}
	reloaded, err := s.GetSyncByID(ctx, syncRecord.EnvironmentID, syncRecord.ID)
	return reloaded, lease, err
}

func (s *GitOpsSyncService) UpdateSync(ctx context.Context, environmentID, id string, change SyncUpdate) (*projectInternal.GitOpsSync, error) {
	syncRecord, err := s.GetSyncByID(ctx, environmentID, id)
	if err != nil {
		return nil, err
	}

	syncRecord, destinationLease, err := s.leaseDestinationChange(ctx, syncRecord, change)
	defer destinationLease.Release(ctx)
	if err != nil {
		return nil, err
	}

	if modeErr := validateUpdateMode(syncRecord, change); modeErr != nil {
		return nil, modeErr
	}
	// Only checked when the name or target changes, so unrelated edits to an existing sync still save.
	if syncRecord.Mode != types.GitOpsSyncModeDiscover && (change.Submitted["targetType"] || change.Submitted["projectName"]) {
		if nameErr := validateSwarmStackName(
			kit.Ternary(change.Submitted["targetType"], change.Request.TargetType, syncRecord.TargetType),
			kit.Ternary(change.Submitted["projectName"], change.Request.ProjectName, syncRecord.ProjectName),
		); nameErr != nil {
			return nil, nameErr
		}
	}

	// Captured before the update so the job can follow the new state.
	oldAutoSync := syncRecord.AutoSync
	newAutoSync := kit.Ternary(change.Submitted["autoSync"], change.Request.AutoSync, syncRecord.AutoSync)
	newInterval := kit.Ternary(change.Submitted["syncInterval"], change.Request.SyncInterval, syncRecord.SyncInterval)

	if change.Submitted["repositoryId"] {
		if _, repoErr := s.repoService.GetRepositoryByID(ctx, change.Request.RepositoryID); repoErr != nil {
			return nil, fmt.Errorf("repository not found: %w", repoErr)
		}
	}
	if limitsErr := validateSyncLimits(&change.Request.MaxSyncFiles, &change.Request.MaxSyncTotalSize, &change.Request.MaxSyncBinarySize); limitsErr != nil {
		return nil, limitsErr
	}
	if syncRecord.Mode != types.GitOpsSyncModeBackup {
		if sourceErr := validateDeploySource(projectInternal.GitOpsSync{
			ComposePath:         kit.Ternary(change.Submitted["composePath"], change.Request.ComposePath, syncRecord.ComposePath),
			ComposeOverridePath: kit.Ternary(change.Submitted["composeOverridePath"], change.Request.ComposeOverridePath, syncRecord.ComposeOverridePath),
			EnvContent:          kit.Ternary(change.Submitted["envContent"], change.Request.EnvContent, syncRecord.EnvContent),
		}); sourceErr != nil {
			return nil, sourceErr
		}
	}

	// A cleared value is kept as "" rather than NULL so the next sync removes the variables it applied before.
	envContent := nullableTrimmedString(change.Request.EnvContent)
	if envContent == nil && syncRecord.EnvContent != nil {
		envContent = new("")
	}

	updates := make(map[string]any)
	changed := []bool{kit.FromPtr(kit.Ternary(change.Submitted["envContent"], envContent, syncRecord.EnvContent)) != kit.FromPtr(syncRecord.EnvContent)}
	discoverChanged, discoverErr := applyDiscoverUpdates(syncRecord, change, updates)
	if discoverErr != nil {
		return nil, discoverErr
	}
	changed = append(changed, discoverChanged)
	for field, update := range map[string]struct {
		value   any
		current any
		column  string
	}{
		"name":                {column: "name", value: change.Request.Name},
		"repositoryId":        {column: "repository_id", value: change.Request.RepositoryID, current: syncRecord.RepositoryID},
		"branch":              {column: "branch", value: change.Request.Branch, current: syncRecord.Branch},
		"composePath":         {column: "compose_path", value: change.Request.ComposePath, current: syncRecord.ComposePath},
		"composeOverridePath": {column: "compose_override_path", value: strings.TrimSpace(change.Request.ComposeOverridePath), current: syncRecord.ComposeOverridePath},
		"envContent":          {column: "env_content", value: envContent},
		"targetType":          {column: "target_type", value: change.Request.TargetType, current: syncRecord.TargetType},
		"projectName":         {column: "project_name", value: change.Request.ProjectName, current: syncRecord.ProjectName},
		"autoSync":            {column: "auto_sync", value: change.Request.AutoSync},
		"syncInterval":        {column: "sync_interval", value: change.Request.SyncInterval},
		"syncDirectory":       {column: "sync_directory", value: change.Request.SyncDirectory, current: syncRecord.SyncDirectory},
		"pullImageAfterSync":  {column: "pull_image_after_sync", value: change.Request.PullImageAfterSync, current: syncRecord.PullImageAfterSync},
		"maxSyncFiles":        {column: "max_sync_files", value: change.Request.MaxSyncFiles, current: syncRecord.MaxSyncFiles},
		"maxSyncTotalSize":    {column: "max_sync_total_size", value: change.Request.MaxSyncTotalSize, current: syncRecord.MaxSyncTotalSize},
		"maxSyncBinarySize":   {column: "max_sync_binary_size", value: change.Request.MaxSyncBinarySize, current: syncRecord.MaxSyncBinarySize},
	} {
		if change.Submitted[field] {
			updates[update.column] = update.value
			changed = append(changed, update.value != cmp.Or(update.current, update.value))
		}
	}

	if modeErr := s.backup.ApplyModeUpdates(ctx, syncRecord, change.Request, change.Submitted, updates); modeErr != nil {
		return nil, modeErr
	}

	lifecycleChanged, lifecycleErr := s.applyLifecycleUpdates(ctx, syncRecord, change, updates)
	if lifecycleErr != nil {
		return nil, lifecycleErr
	}
	changed = append(changed, lifecycleChanged)
	policySubmitting := change.Submitted["redeployPolicy"] || change.Submitted["redeployAfterSync"]
	if destinationLease == nil && ((slices.Contains(changed, true) && !slices.Contains(projectInternal.GitOpsPushModes, syncRecord.Mode)) ||
		(syncRecord.Mode != types.GitOpsSyncModeBackup && policySubmitting)) {
		lease, leaseErr := s.jobs.Acquire(ctx, syncRecord.ID)
		if leaseErr != nil {
			return nil, fmt.Errorf("failed to wait for the running GitOps sync: %w", leaseErr)
		}
		defer lease.Release(ctx)
		reloaded, reloadErr := s.GetSyncByID(ctx, environmentID, id)
		if reloadErr != nil {
			return nil, reloadErr
		}
		syncRecord = reloaded
	}
	policyChanged, policyErr := applyRedeployPolicyUpdate(syncRecord, change.Request, change.Submitted, updates)
	if policyErr != nil {
		return nil, policyErr
	}
	changed = append(changed, policyChanged)
	if slices.Contains(changed, true) && !slices.Contains(projectInternal.GitOpsPushModes, syncRecord.Mode) {
		updates["last_sync_status"] = "pending"
	}

	if len(updates) > 0 {
		// Loaded associations must not overwrite explicitly updated foreign keys.
		if updateErr := s.db.WithContext(ctx).Model(syncRecord).Omit(clause.Associations).Updates(updates).Error; updateErr != nil {
			return nil, fmt.Errorf("failed to update sync: %w", updateErr)
		}
		_, _ = s.eventService.CreateEvent(ctx, eventInternal.CreateEventRequest{
			Type:          eventInternal.EventTypeGitSyncUpdate,
			Severity:      eventInternal.EventSeveritySuccess,
			Title:         "Git sync updated",
			Description:   fmt.Sprintf("Updated git sync configuration '%s'", syncRecord.Name),
			ResourceType:  new("git_sync"),
			ResourceID:    new(syncRecord.ID),
			ResourceName:  new(syncRecord.Name),
			UserID:        new(change.Actor.ID),
			Username:      new(change.Actor.Username),
			EnvironmentID: new(syncRecord.EnvironmentID),
		})
	}

	if !newAutoSync {
		s.jobs.Unregister(ctx, syncRecord.ID)
		return s.GetSyncByID(ctx, environmentID, id)
	}
	s.registerSyncJob(ctx, syncRecord.ID, syncRecord.EnvironmentID, newInterval)
	if !oldAutoSync {
		s.kickSync(ctx, syncRecord.ID, "startup")
	}

	return s.GetSyncByID(ctx, environmentID, id)
}

func applyDiscoverUpdates(syncRecord *projectInternal.GitOpsSync, change SyncUpdate, updates map[string]any) (bool, error) {
	if syncRecord.Mode != types.GitOpsSyncModeDiscover {
		return false, nil
	}
	var changed bool
	if change.Submitted["discoverPath"] {
		cleanedPath, pathErr := cleanDiscoverPath(change.Request.DiscoverPath)
		if pathErr != nil {
			return false, pathErr
		}
		updates["discover_path"] = cleanedPath
		changed = changed || cleanedPath != syncRecord.DiscoverPath
	}
	if change.Submitted["discoverInclude"] {
		cleanedInclude, incErr := normalizeDiscoverPatterns("discoverInclude", change.Request.DiscoverInclude)
		if incErr != nil {
			return false, incErr
		}
		updates["discover_include"] = database.StringSlice(cleanedInclude)
		changed = changed || !slices.Equal(cleanedInclude, syncRecord.DiscoverInclude)
	}
	if change.Submitted["discoverExclude"] {
		cleanedExclude, excErr := normalizeDiscoverPatterns("discoverExclude", change.Request.DiscoverExclude)
		if excErr != nil {
			return false, excErr
		}
		updates["discover_exclude"] = database.StringSlice(cleanedExclude)
		changed = changed || !slices.Equal(cleanedExclude, syncRecord.DiscoverExclude)
	}
	if change.Submitted["discoverPrune"] {
		updates["discover_prune"] = change.Request.DiscoverPrune
		changed = changed || change.Request.DiscoverPrune != syncRecord.DiscoverPrune
	}
	return changed, nil
}

func (s *GitOpsSyncService) applyLifecycleUpdates(
	ctx context.Context,
	syncRecord *projectInternal.GitOpsSync,
	change SyncUpdate,
	updates map[string]any,
) (bool, error) {
	lifecycleCfg := lifecycleConfigInput{
		targetType:    kit.Ternary(change.Submitted["targetType"], &change.Request.TargetType, nil),
		scriptPath:    kit.Ternary(change.Submitted["preDeployScriptPath"], new(kit.FromPtr(change.Request.PreDeployScriptPath)), nil),
		runnerImage:   kit.Ternary(change.Submitted["preDeployRunnerImage"], new(kit.FromPtr(change.Request.PreDeployRunnerImage)), nil),
		env:           kit.Ternary(change.Submitted["preDeployEnv"], new(kit.FromPtr(change.Request.PreDeployEnv)), nil),
		extraMounts:   kit.Ternary(change.Submitted["preDeployExtraMounts"], new(kit.FromPtr(change.Request.PreDeployExtraMounts)), nil),
		timeoutSec:    kit.Ternary(change.Submitted["preDeployTimeoutSec"], &change.Request.PreDeployTimeoutSec, nil),
		networkMode:   kit.Ternary(change.Submitted["preDeployNetworkMode"], &change.Request.PreDeployNetworkMode, nil),
		syncDirectory: kit.Ternary(change.Submitted["syncDirectory"], &change.Request.SyncDirectory, nil),
	}
	if lifecycleErr := s.validateLifecycleConfig(ctx, syncRecord, lifecycleCfg); lifecycleErr != nil {
		return false, lifecycleErr
	}
	var changed bool
	// A nil field stays unchanged; an empty one clears the column, or resets the network mode to "none".
	for column, value := range map[string][2]*string{
		"pre_deploy_script_path":  {lifecycleCfg.scriptPath, syncRecord.PreDeployScriptPath},
		"pre_deploy_runner_image": {lifecycleCfg.runnerImage, syncRecord.PreDeployRunnerImage},
		"pre_deploy_env":          {lifecycleCfg.env, syncRecord.PreDeployEnv},
		"pre_deploy_extra_mounts": {lifecycleCfg.extraMounts, syncRecord.PreDeployExtraMounts},
	} {
		if value[0] != nil {
			updates[column] = nullableTrimmedString(value[0])
			changed = changed || strings.TrimSpace(*value[0]) != kit.FromPtr(value[1])
		}
	}
	if lifecycleCfg.timeoutSec != nil {
		updates["pre_deploy_timeout_sec"] = *lifecycleCfg.timeoutSec
		changed = changed || *lifecycleCfg.timeoutSec != syncRecord.PreDeployTimeoutSec
	}
	if lifecycleCfg.networkMode != nil {
		updates["pre_deploy_network_mode"] = cmp.Or(strings.TrimSpace(*lifecycleCfg.networkMode), "none")
		changed = changed || updates["pre_deploy_network_mode"] != syncRecord.PreDeployNetworkMode
	}
	return changed, nil
}

func (s *GitOpsSyncService) DeleteSync(ctx context.Context, environmentID, id string, opts SyncDelete) (deleteErr error) {
	// Even a row that can no longer be loaded must stop firing; an in-flight run re-reads it and skips.
	s.jobs.Unregister(ctx, id)
	s.backups.cancel(id)

	// The row is loaded only for the audit event, so a corrupt or environment-mismatched row is still deletable.
	syncRecord, loadErr := s.getSyncByID(ctx, environmentID, id, false)
	defer func() {
		if deleteErr != nil && loadErr == nil && syncRecord.AutoSync {
			s.registerSyncJob(ctx, syncRecord.ID, syncRecord.EnvironmentID, syncRecord.SyncInterval)
		}
	}()

	if opts.RemoveStack && loadErr == nil && syncRecord.TargetType == "swarm_stack" {
		admitCtx, cancelAdmit := context.WithTimeout(ctx, timeouts.GetDuration(s.settingsService.GetSettingsConfig().GitSyncTimeout.AsInt(), timeouts.DefaultGitSync))
		lease, leaseErr := s.jobs.Acquire(admitCtx, id)
		cancelAdmit()
		if leaseErr != nil {
			return fmt.Errorf("failed to wait for active GitOps sync: %w", leaseErr)
		}
		defer lease.Release(ctx)
		if stackErr := s.swarmService.RemoveStack(ctx, syncRecord.EnvironmentID, syncRecord.ProjectName); stackErr != nil && !errdefs.IsNotFound(stackErr) {
			return fmt.Errorf("failed to remove swarm stack %s: %w", syncRecord.ProjectName, stackErr)
		}
	}

	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Keyed on the sync ID, so orphaned managed flags clear even when the row could not be loaded.
		if err := tx.Model(&projectInternal.Project{}).
			Where("gitops_managed_by = ?", id).
			Update("gitops_managed_by", nil).Error; err != nil {
			return fmt.Errorf("failed to clear gitops_managed_by: %w", err)
		}
		if err := tx.Model(&projectInternal.GitOpsSync{}).
			Where("parent_sync_id = ?", id).
			Update("parent_sync_id", nil).Error; err != nil {
			return fmt.Errorf("failed to detach discovered child syncs: %w", err)
		}
		// The handler enforced the delete permission, so the delete is not environment-scoped, and deleting nothing succeeds.
		if err := tx.Where("id = ?", id).Delete(&projectInternal.GitOpsSync{}).Error; err != nil {
			return fmt.Errorf("failed to delete sync: %w", err)
		}
		return nil
	}); err != nil {
		return err
	}

	if loadErr != nil {
		slog.WarnContext(ctx, "Deleted GitOps sync whose record could not be loaded", "syncId", id, "loadError", loadErr)
		return nil
	}

	_, _ = s.eventService.CreateEvent(ctx, eventInternal.CreateEventRequest{
		Type:          eventInternal.EventTypeGitSyncDelete,
		Severity:      eventInternal.EventSeverityInfo,
		Title:         "Git sync deleted",
		Description:   fmt.Sprintf("Deleted git sync configuration '%s'", syncRecord.Name),
		ResourceType:  new("git_sync"),
		ResourceID:    new(syncRecord.ID),
		ResourceName:  new(syncRecord.Name),
		UserID:        new(opts.Actor.ID),
		Username:      new(opts.Actor.Username),
		EnvironmentID: new(syncRecord.EnvironmentID),
	})

	return nil
}

func (s *GitOpsSyncService) PerformSync(ctx context.Context, req SyncRequest) (syncResult *types.GitOpsSyncResult, syncErr error) {
	// Webhooks and manual runs bypass ShouldRunFn, so local syncs (including push-mode backups) stop here too.
	if req.EnvironmentID == "0" && !s.dockerService.LocalDockerEnabled() {
		return nil, common.ErrLocalDockerDisabled
	}
	ctx, span := otel.Tracer(logging.InstrumentationName).Start(ctx, "gitops.sync", trace.WithAttributes(
		attribute.String("arcane.gitops.sync_id", req.SyncID),
		attribute.String("arcane.environment.id", req.EnvironmentID),
	))
	counted := false
	defer func() {
		success := syncErr == nil && syncResult != nil && syncResult.Success
		if counted {
			outcome := attribute.String("arcane.gitops.outcome", kit.Ternary(success, "success", "failure"))
			span.SetAttributes(outcome)
			syncRuns.Add(context.WithoutCancel(ctx), 1, metric.WithAttributes(outcome))
		}
		logging.EndSpan(span, syncErr)
	}()

	syncTimeout := timeouts.GetDuration(s.settingsService.GetSettingsConfig().GitSyncTimeout.AsInt(), timeouts.DefaultGitSync)
	// Overlapping runs of one sync (schedule, kick, manual, webhook) must not race the clone and redeploy.
	admitCtx, cancelAdmit := context.WithTimeout(ctx, syncTimeout)
	lease, err := s.jobs.Acquire(admitCtx, req.SyncID)
	cancelAdmit()
	if err != nil {
		return nil, fmt.Errorf("failed to admit GitOps sync: %w", err)
	}
	defer lease.Release(ctx)
	counted = true

	syncCtx, cancel := context.WithTimeout(ctx, syncTimeout)
	defer cancel()

	syncRecord, err := s.GetSyncByID(syncCtx, req.EnvironmentID, req.SyncID)
	if err != nil {
		return nil, err
	}
	span.SetAttributes(
		attribute.String("arcane.git.branch", syncRecord.Branch),
		attribute.String("arcane.gitops.mode", syncRecord.Mode),
		attribute.String("arcane.gitops.target_type", syncRecord.TargetType),
	)
	if syncRecord.Repository != nil {
		span.SetAttributes(git.RepositoryAttribute(syncRecord.Repository.URL))
		if !syncRecord.Repository.Enabled {
			return nil, errRepositoryDisabled
		}
	}

	result := &types.GitOpsSyncResult{
		Success:  false,
		SyncedAt: time.Now(),
	}

	if syncRecord.Mode == types.GitOpsSyncModeBackup {
		pushed, backupErr := s.backup.Perform(syncCtx, syncRecord, req.Actor, result, backup.PerformOptions{Adopt: req.Resolve == types.GitOpsBackupConflictUseArcane})
		return pushed.Result, backupErr
	}
	if syncRecord.Mode == types.GitOpsSyncModeDiscover {
		return s.performDiscover(ctx, syncCtx, syncTimeout, syncRecord, req, result)
	}
	syncRecord.ChangedFilesOnly = req.ChangedFilesOnly
	if syncRecord.Mode == types.GitOpsSyncModeBidirectional && kit.FromPtr(syncRecord.ProjectID) != "" {
		syncResult, syncErr = s.performBidirectional(ctx, syncCtx, syncRecord, req, result)
	} else {
		syncResult, syncErr = s.sync.Run(ctx, syncTimeout, syncRecord, req.Actor, result)
	}
	if report := syncRecord.Deployment; report != nil && ctx.Err() == nil {
		retrying := req.Attempt > 0 && req.Attempt < 3 && flow.Retryable(syncErr)
		if report.Failure == "" || !retrying {
			s.projectService.Deployments.Publish(*report)
		}
	}
	if project, found, findErr := s.projectService.FindProjectByID(ctx, kit.FromPtr(syncRecord.ProjectID)); findErr != nil {
		slog.WarnContext(ctx, "Failed to load project after Git sync", "syncId", syncRecord.ID, "error", findErr)
	} else if found {
		s.projectService.HandleProjectFilesChanged(ctx, []string{project.Path})
	}
	if _, driftErr := s.GetSyncStatus(syncCtx, GetSyncStatusInput{EnvironmentID: req.EnvironmentID, SyncID: req.SyncID, CheckDrift: true}); driftErr != nil {
		slog.WarnContext(syncCtx, "Failed to check GitOps drift", "syncId", syncRecord.ID, "error", driftErr)
	}
	return syncResult, syncErr
}

func (s *GitOpsSyncService) performBidirectional(
	ctx, syncCtx context.Context, syncRecord *projectInternal.GitOpsSync, req SyncRequest, result *types.GitOpsSyncResult,
) (*types.GitOpsSyncResult, error) {
	pendingBefore := syncRecord.PendingRedeploy
	synced, deployCommit, err := s.reconcileBidirectional(ctx, syncCtx, syncRecord, req, result)
	if err != nil {
		if deployCommit != nil {
			// Keep the sync failure intact if deploying already-pulled files also fails.
			deployErr := s.sync.Deploy(ctx, syncRecord, req.Actor, &types.GitOpsSyncResult{SyncedAt: result.SyncedAt}, *deployCommit)
			return synced, errors.Join(err, deployErr)
		}
		return synced, err
	}
	var deployErr error
	if deployCommit != nil {
		deployErr = s.sync.Deploy(ctx, syncRecord, req.Actor, result, *deployCommit)
	} else if syncRecord.PendingRedeploy && !pendingBefore {
		s.sync.ClearPendingRedeploy(ctx, syncRecord)
	}
	return &types.GitOpsSyncResult{
		SyncedAt: result.SyncedAt,
		Message:  synced.Message + "; " + result.Message,
		Success:  result.Success && deployErr == nil,
		Error:    cmp.Or(synced.Error, result.Error),
	}, deployErr
}

func (s *GitOpsSyncService) reconcileBidirectional(
	ctx, syncCtx context.Context, syncRecord *projectInternal.GitOpsSync, req SyncRequest, result *types.GitOpsSyncResult,
) (*types.GitOpsSyncResult, *string, error) {
	lock := s.backups.branchLock(syncRecord.RepositoryID, syncRecord.Branch)
	lock.Lock()
	defer lock.Unlock()

	willDeployOnPush := syncRecord.BackupSnapshot() != nil || req.Resolve == types.GitOpsBackupConflictUseArcane
	strategy := req.Resolve
	var pulledCommit *string
	var needsDeploy bool
	for attempt := range backup.BackupPushAttempts {
		plan, err := s.backup.Plan(syncCtx, backup.PlanRequest{
			Sync:     syncRecord,
			Actor:    req.Actor,
			Result:   result,
			Strategy: strategy,
		})
		if err != nil {
			return result, pulledCommit, err
		}
		commit := plan.Checkout.HeadCommit
		pulled, pullErr := s.sync.Pull(ctx, syncCtx, gitopssync.PullRequest{
			Sync:        syncRecord,
			Actor:       req.Actor,
			Result:      &types.GitOpsSyncResult{SyncedAt: result.SyncedAt},
			Expected:    plan.Expected,
			Env:         plan.Env,
			Commit:      commit,
			Files:       plan.Files,
			Removed:     plan.Removed,
			EnvChanged:  plan.EnvChanged,
			DeferDeploy: true,
		})
		if pullErr != nil {
			s.repoService.DiscardCheckout(syncCtx, plan.Checkout)
			if attempt+1 < backup.BackupPushAttempts && errors.Is(pullErr, common.ErrConflict) && !errors.Is(pullErr, common.ErrProjectLocked) {
				continue
			}
			return pulled.Result, pulledCommit, pullErr
		}
		needsDeploy = needsDeploy || pulled.NeedsDeploy
		if pulled.Changed && pulled.NeedsDeploy {
			pulledCommit = new(commit)
		}
		if recordErr := s.backup.RecordPull(syncCtx, backup.RecordPullRequest{
			Sync:   syncRecord,
			Actor:  req.Actor,
			Result: result,
			Plan:   plan,
		}); recordErr != nil {
			s.repoService.DiscardCheckout(syncCtx, plan.Checkout)
			return result, pulledCommit, recordErr
		}
		pushed, pushErr := s.backup.Perform(syncCtx, syncRecord, req.Actor, result, backup.PerformOptions{
			Plan:    plan,
			Attempt: attempt,
			BeforePush: func(pushCtx context.Context) error {
				if !willDeployOnPush {
					return nil
				}
				return s.sync.MarkPendingRedeploy(pushCtx, syncRecord)
			},
		})
		s.repoService.DiscardCheckout(syncCtx, plan.Checkout)
		if errors.Is(pushErr, git.ErrPushRejected) {
			// A manual resolution must not overwrite changes that arrived after planning.
			strategy = ""
			continue
		}
		if pushErr != nil {
			return pushed.Result, pulledCommit, pushErr
		}
		if needsDeploy || (pushed.Committed && willDeployOnPush) {
			return pulled.Result, new(cmp.Or(pushed.Commit, commit)), nil
		}
		return pulled.Result, nil, nil
	}
	return result, pulledCommit, git.ErrPushRejected
}

func (s *GitOpsSyncService) GetSyncStatus(ctx context.Context, input GetSyncStatusInput) (*types.GitOpsSyncStatus, error) {
	syncRecord, err := s.GetSyncByID(ctx, input.EnvironmentID, input.SyncID)
	if err != nil {
		return nil, err
	}
	drift := syncRecord.Drift
	if input.CheckDrift && syncRecord.Mode != types.GitOpsSyncModeBackup && syncRecord.Mode != types.GitOpsSyncModeDiscover {
		drift, err = s.checkDrift(ctx, syncRecord)
		if err != nil {
			return nil, err
		}
	}

	return &types.GitOpsSyncStatus{ //exhaustruct:enforce
		Drift:               drift,
		ID:                  syncRecord.ID,
		AutoSync:            syncRecord.AutoSync,
		LastSyncAt:          syncRecord.LastSyncAt,
		LastSyncStatus:      syncRecord.LastSyncStatus,
		LastSyncError:       syncRecord.LastSyncError,
		LastSyncCommit:      syncRecord.LastSyncCommit,
		Mode:                syncRecord.Mode,
		BackupState:         syncRecord.BackupState(),
		BackupPending:       syncRecord.BackupPending,
		BackupFailureReason: syncRecord.BackupFailureReason,
		LastBackupAt:        syncRecord.LastBackupAt,
		NextSyncAt: func() *time.Time {
			if !syncRecord.AutoSync || syncRecord.LastSyncAt == nil {
				return nil
			}
			return new(syncRecord.LastSyncAt.Add(time.Duration(syncRecord.SyncInterval) * time.Minute))
		}(),
	}, nil
}

// ObserveMetrics reports the last check without touching project files or Docker during collection.
func (s *GitOpsSyncService) ObserveMetrics(meter metric.Meter) error {
	_, err := meter.Int64ObservableGauge("arcane.gitops.drift",
		metric.WithDescription("GitOps syncs by last observed drift state"), metric.WithUnit("{sync}"),
		metric.WithInt64Callback(func(ctx context.Context, observer metric.Int64Observer) error {
			var records []projectInternal.GitOpsSync
			if queryErr := s.db.WithContext(ctx).Select("drift").Where("mode NOT IN ?", []string{types.GitOpsSyncModeBackup, types.GitOpsSyncModeDiscover}).Find(&records).Error; queryErr != nil {
				return queryErr
			}
			counts := map[string]int64{"unknown": 0, "in_sync": 0, "configuration": 0, "runtime": 0, "both": 0}
			for _, record := range records {
				status := kit.FromPtr(record.Drift).Status
				if _, known := counts[status]; !known {
					status = "unknown"
				}
				counts[status]++
			}
			for status, count := range counts {
				observer.Observe(count, metric.WithAttributes(attribute.String("status", status)))
			}
			return nil
		}))
	return err
}

func (s *GitOpsSyncService) CleanupLeakedScratchDirsOnStartup(ctx context.Context) error {
	projectsDir, err := s.projectService.GetProjectsDirectory(ctx)
	if err != nil {
		return fmt.Errorf("failed to resolve projects directory for gitops scratch cleanup: %w", err)
	}

	entries, err := acfs.Root{Path: projectsDir}.List(ctx, "/")
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("failed to list projects directory %s for gitops scratch cleanup: %w", projectsDir, err)
	}

	removed := 0
	for _, entry := range entries {
		if !entry.IsDirectory || !projects.IsGitOpsScratchDirName(entry.Name) {
			continue
		}
		scratchPath := filepath.Join(projectsDir, entry.Name)
		if rmErr := (acfs.Root{Path: projectsDir}).RemoveAll(ctx, entry.Path); rmErr != nil {
			slog.WarnContext(ctx, "Failed to remove leaked GitOps scratch directory on startup", "path", scratchPath, "error", rmErr)
			continue
		}
		removed++
		slog.InfoContext(ctx, "Removed leaked GitOps scratch directory on startup", "path", scratchPath)
	}
	if removed > 0 {
		slog.InfoContext(ctx, "Cleaned up leaked GitOps scratch directories on startup", "count", removed)
	}
	return nil
}

func (s *GitOpsSyncService) CleanupLeakedCloneDirsOnStartup(ctx context.Context) error {
	removed, err := s.repoService.PurgeScratchDirs(ctx, 0)
	if err != nil {
		return fmt.Errorf("failed to purge leaked git clone scratch directories: %w", err)
	}
	if removed > 0 {
		slog.InfoContext(ctx, "Cleaned up leaked git clone scratch directories on startup", "count", removed)
	}
	return nil
}

func (s *GitOpsSyncService) CleanupOrphanedSyncsOnStartup(ctx context.Context) error {
	var syncIDs []string
	if err := s.db.WithContext(ctx).Model(&projectInternal.GitOpsSync{}).
		Where("environment_id NOT IN (SELECT id FROM environments)").
		Pluck("id", &syncIDs).Error; err != nil {
		return fmt.Errorf("failed to list orphaned gitops syncs: %w", err)
	}
	if len(syncIDs) == 0 {
		return nil
	}

	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&projectInternal.Project{}).
			Where("gitops_managed_by IN ?", syncIDs).
			Update("gitops_managed_by", nil).Error; err != nil {
			return fmt.Errorf("failed to clear orphaned gitops project references: %w", err)
		}
		if err := tx.Where("id IN ?", syncIDs).Delete(&projectInternal.GitOpsSync{}).Error; err != nil {
			return fmt.Errorf("failed to delete orphaned gitops syncs: %w", err)
		}
		return nil
	}); err != nil {
		return err
	}

	slog.InfoContext(ctx, "Cleaned up orphaned GitOps syncs on startup", "syncIds", syncIDs)
	return nil
}

func (s *GitOpsSyncService) ReconcileDirectorySyncProjectsOnStartup(ctx context.Context) error {
	var syncs []projectInternal.GitOpsSync
	if err := s.db.WithContext(ctx).
		Where("sync_directory = ? AND mode <> ?", true, types.GitOpsSyncModeDiscover).
		Find(&syncs).Error; err != nil {
		return fmt.Errorf("failed to list directory syncs for startup reconciliation: %w", err)
	}

	for i := range syncs {
		originalProjectID := ""
		if syncs[i].ProjectID != nil {
			originalProjectID = *syncs[i].ProjectID
		}

		project, err := s.sync.DirectoryProject(ctx, &syncs[i])
		if err != nil {
			slog.WarnContext(ctx, "Failed to reconcile directory GitOps sync on startup", "syncId", syncs[i].ID, "error", err)
			continue
		}
		if project == nil {
			continue
		}

		if originalProjectID != project.ID {
			slog.InfoContext(ctx, "Reconciled directory GitOps sync on startup", "syncId", syncs[i].ID, "projectId", project.ID)
		}
	}

	return nil
}

func (s *GitOpsSyncService) BrowseFiles(ctx context.Context, environmentID, id, localPath string) (*types.GitOpsBrowseResponse, error) {
	browseCtx, cancel := context.WithTimeout(ctx, timeouts.GetDuration(s.settingsService.GetSettingsConfig().GitSyncTimeout.AsInt(), timeouts.DefaultGitSync))
	defer cancel()

	syncRecord, err := s.GetSyncByID(browseCtx, environmentID, id)
	if err != nil {
		return nil, err
	}

	repository := syncRecord.Repository
	if repository == nil {
		return nil, errors.New("repository not found")
	}

	authConfig, err := s.repoService.GetAuthConfig(browseCtx, repository)
	if err != nil {
		return nil, err
	}

	repoPath, err := s.repoService.Clone(browseCtx, repository.URL, syncRecord.Branch, authConfig, 1)
	if err != nil {
		return nil, fmt.Errorf("failed to clone repository: %w", err)
	}
	defer s.repoService.Discard(browseCtx, repoPath)

	files, err := s.repoService.BrowseTree(browseCtx, repoPath, localPath)
	if err != nil {
		return nil, err
	}

	return &types.GitOpsBrowseResponse{
		Path:  localPath,
		Files: files,
	}, nil
}

func (s *GitOpsSyncService) ImportSyncs(ctx context.Context, environmentID string, req []types.ImportGitOpsSyncRequest, actor types.Actor) (*types.ImportGitOpsSyncResponse, error) {
	response := &types.ImportGitOpsSyncResponse{
		SuccessCount: 0,
		FailedCount:  0,
		Errors:       []string{},
	}

	for _, importItem := range req {
		repo, err := s.repoService.GetRepositoryByName(ctx, importItem.GitRepo)
		if err != nil {
			response.FailedCount++
			response.Errors = append(response.Errors, fmt.Sprintf("Sync '%s': Repository '%s' not found (%v)", importItem.SyncName, importItem.GitRepo, err))
			continue
		}

		createReq := types.GitOpsSync{
			Name:                 importItem.SyncName,
			RepositoryID:         repo.ID,
			Branch:               importItem.Branch,
			ComposePath:          importItem.DockerComposePath,
			ProjectName:          importItem.ProjectName,
			AutoSync:             importItem.AutoSync,
			SyncInterval:         importItem.SyncInterval,
			SyncDirectory:        kit.FromPtr(importItem.SyncDirectory),
			PullImageAfterSync:   kit.FromPtr(importItem.PullImageAfterSync),
			RedeployAfterSync:    kit.FromPtr(importItem.RedeployAfterSync),
			RedeployPolicy:       kit.FromPtr(importItem.RedeployPolicy),
			MaxSyncFiles:         kit.FromPtr(importItem.MaxSyncFiles),
			MaxSyncTotalSize:     kit.FromPtr(importItem.MaxSyncTotalSize),
			MaxSyncBinarySize:    kit.FromPtr(importItem.MaxSyncBinarySize),
			PreDeployScriptPath:  importItem.PreDeployScriptPath,
			PreDeployRunnerImage: importItem.PreDeployRunnerImage,
			PreDeployEnv:         importItem.PreDeployEnv,
			PreDeployExtraMounts: importItem.PreDeployExtraMounts,
			PreDeployTimeoutSec:  kit.FromPtr(importItem.PreDeployTimeoutSec),
			PreDeployNetworkMode: kit.FromPtr(importItem.PreDeployNetworkMode),
		}
		submitted := map[string]bool{
			"autoSync":             true,
			"syncInterval":         true,
			"syncDirectory":        importItem.SyncDirectory != nil,
			"redeployAfterSync":    importItem.RedeployAfterSync != nil,
			"redeployPolicy":       importItem.RedeployPolicy != nil,
			"maxSyncFiles":         importItem.MaxSyncFiles != nil,
			"maxSyncTotalSize":     importItem.MaxSyncTotalSize != nil,
			"maxSyncBinarySize":    importItem.MaxSyncBinarySize != nil,
			"preDeployScriptPath":  importItem.PreDeployScriptPath != nil,
			"preDeployRunnerImage": importItem.PreDeployRunnerImage != nil,
			"preDeployEnv":         importItem.PreDeployEnv != nil,
			"preDeployExtraMounts": importItem.PreDeployExtraMounts != nil,
			"preDeployTimeoutSec":  importItem.PreDeployTimeoutSec != nil,
			"preDeployNetworkMode": importItem.PreDeployNetworkMode != nil,
		}

		_, err = s.CreateSync(ctx, environmentID, SyncUpdate{
			Request:   createReq,
			Submitted: submitted,
			Actor:     actor,
		})
		if err != nil {
			response.FailedCount++
			response.Errors = append(response.Errors, fmt.Sprintf("Sync '%s': %v", importItem.SyncName, err))
		} else {
			response.SuccessCount++
		}
	}

	return response, nil
}

func (r *backupRuntime) branchLock(repositoryID, branch string) *sync.Mutex {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := repositoryID + "\x00" + branch
	lock, ok := r.branches[key]
	if !ok {
		lock = &sync.Mutex{}
		r.branches[key] = lock
	}
	return lock
}

func (r *backupRuntime) schedule(syncID string, run func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if timer, ok := r.timers[syncID]; ok {
		timer.Stop()
	}
	r.timers[syncID] = time.AfterFunc(r.debounce, func() {
		defer concurrency.RecoverToError(nil, "git backup debounce", "syncId", syncID)
		r.mu.Lock()
		delete(r.timers, syncID)
		r.mu.Unlock()
		run()
	})
}

func (r *backupRuntime) cancel(syncID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if timer, ok := r.timers[syncID]; ok {
		timer.Stop()
		delete(r.timers, syncID)
	}
}

func (s *GitOpsSyncService) ResolveBackupConflict(ctx context.Context, environmentID, id string, req types.GitOpsResolveBackupConflictRequest, actor types.Actor) (*types.GitOpsSyncResult, error) {
	if req.Strategy != types.GitOpsBackupConflictUseArcane && req.Strategy != types.GitOpsBackupConflictUseRepository {
		return nil, common.Classify(common.ErrValidation, &types.FieldError{Field: "strategy", Err: fmt.Errorf("unsupported strategy %q", req.Strategy)})
	}
	syncRecord, err := s.getBackupSync(ctx, environmentID, id)
	if err != nil {
		return nil, err
	}
	if req.Strategy == types.GitOpsBackupConflictUseRepository && syncRecord.Mode != types.GitOpsSyncModeBidirectional {
		return nil, common.Classify(common.ErrValidation, &types.FieldError{Field: "strategy", Err: errors.New("only a bidirectional sync can take the repository version")})
	}
	return s.PerformSync(ctx, SyncRequest{
		EnvironmentID: syncRecord.EnvironmentID,
		SyncID:        syncRecord.ID,
		Actor:         actor,
		Resolve:       req.Strategy,
	})
}

func (s *GitOpsSyncService) SubscribeProjectFileChanges() {
	runCtx := s.jobs.Context()
	s.projectService.FilesChanged.Subscribe(func(projectID string) {
		var syncs []projectInternal.GitOpsSync
		if err := s.db.WithContext(runCtx).
			Where("mode IN ? AND project_id = ?", projectInternal.GitOpsPushModes, projectID).
			Find(&syncs).Error; err != nil {
			slog.ErrorContext(runCtx, "Failed to load git backups for changed project", "projectId", projectID, "error", err)
			return
		}
		now := time.Now()
		for _, syncRecord := range syncs {
			if err := s.db.WithContext(runCtx).Model(&projectInternal.GitOpsSync{}).Where("id = ?", syncRecord.ID).
				Updates(map[string]any{"backup_pending": true, "backup_pending_since": now}).Error; err != nil {
				slog.ErrorContext(runCtx, "Failed to mark git backup pending", "syncId", syncRecord.ID, "error", err)
				continue
			}
			if !syncRecord.BackupOnSave {
				continue
			}
			syncID := syncRecord.ID
			environmentID := syncRecord.EnvironmentID
			s.backups.schedule(syncID, func() {
				// Triggers may have changed during the debounce window.
				current, err := s.getBackupSync(runCtx, environmentID, syncID)
				if err != nil {
					slog.ErrorContext(runCtx, "Failed to reload git backup for save", "syncId", syncID, "error", err)
					return
				}
				if !current.BackupOnSave {
					return
				}
				// Without Auto Sync there is no scheduled job to kick, so push directly.
				if current.AutoSync {
					s.kickSync(runCtx, syncID, "save")
					return
				}
				if _, syncErr := s.PerformSync(runCtx, SyncRequest{EnvironmentID: environmentID, SyncID: syncID, Actor: types.SystemUser}); syncErr != nil {
					slog.ErrorContext(runCtx, "Failed to back up project on save", "syncId", syncID, "error", syncErr)
				}
			})
		}
	})
}

func (s *GitOpsSyncService) PreviewBackup(ctx context.Context, environmentID, id string) (*types.GitOpsBackupPreview, error) {
	previewCtx, cancel := context.WithTimeout(ctx, timeouts.GetDuration(s.settingsService.GetSettingsConfig().GitSyncTimeout.AsInt(), timeouts.DefaultGitSync))
	defer cancel()

	syncRecord, err := s.getBackupSync(previewCtx, environmentID, id)
	if err != nil {
		return nil, err
	}
	return s.backup.Preview(previewCtx, syncRecord)
}

func (s *GitOpsSyncService) GetBackupHistory(ctx context.Context, environmentID, id string, limit int) (*types.GitOpsBackupHistoryResponse, error) {
	historyCtx, cancel := context.WithTimeout(ctx, timeouts.GetDuration(s.settingsService.GetSettingsConfig().GitSyncTimeout.AsInt(), timeouts.DefaultGitSync))
	defer cancel()

	syncRecord, err := s.getBackupSync(historyCtx, environmentID, id)
	if err != nil {
		return nil, err
	}
	return s.backup.History(historyCtx, syncRecord, limit)
}

func (s *GitOpsSyncService) GetBackupRevision(ctx context.Context, environmentID, id, commit string) (*types.GitOpsBackupRevision, error) {
	revisionCtx, cancel := context.WithTimeout(ctx, timeouts.GetDuration(s.settingsService.GetSettingsConfig().GitSyncTimeout.AsInt(), timeouts.DefaultGitSync))
	defer cancel()

	syncRecord, err := s.getBackupSync(revisionCtx, environmentID, id)
	if err != nil {
		return nil, err
	}
	return s.backup.Revision(revisionCtx, syncRecord, commit)
}

func (s *GitOpsSyncService) ReconcileInterruptedBackupsOnStartup(ctx context.Context, protectedIDs ...string) error {
	query := s.db.WithContext(ctx).Model(&projectInternal.GitOpsSync{}).Where("mode IN ? AND last_sync_status = ?", projectInternal.GitOpsPushModes, backup.BackupStatusRunning)
	if len(protectedIDs) > 0 {
		query = query.Where("id NOT IN ?", protectedIDs)
	}
	err := query.Updates(map[string]any{
		"last_sync_status":      "failed",
		"last_sync_error":       "backup was interrupted by a restart",
		"backup_failure_reason": types.GitOpsBackupFailureRepository,
		"backup_pending":        true,
		"backup_pending_since":  time.Now(),
	}).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return fmt.Errorf("failed to reconcile interrupted git backups: %w", err)
	}
	return nil
}

func (s *GitOpsSyncService) getBackupSync(ctx context.Context, environmentID, id string) (*projectInternal.GitOpsSync, error) {
	syncRecord, err := s.GetSyncByID(ctx, environmentID, id)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(projectInternal.GitOpsPushModes, syncRecord.Mode) {
		return nil, common.Classify(common.ErrBadRequest, errors.New("sync does not back up to Git"))
	}
	if syncRecord.Repository == nil {
		return nil, common.Classify(common.ErrNotFound, errors.New("repository not found"))
	}
	return syncRecord, nil
}
