package backup

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/italypaleale/francis/builtin/workflow"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyMount "github.com/moby/moby/api/types/mount"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"
	"kit.getarcane.app/concurrency"
	"kit.getarcane.app/docker"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	backupInternal "getarcane.dev/arcane/v3/internal/backup"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	destinationInternal "getarcane.dev/arcane/v3/internal/destination"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	"getarcane.dev/arcane/v3/internal/scheduler/entityjobs"
	"getarcane.dev/arcane/v3/internal/scheduler/flow"
	"getarcane.dev/arcane/v3/internal/scheduler/jobcontext"
	"getarcane.dev/arcane/v3/internal/scheduler/runs"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/internal/system/children/backup/children/snapshots"
	"getarcane.dev/arcane/v3/internal/system/children/backup/children/stats"
	"getarcane.dev/arcane/v3/internal/system/children/backup/children/volumes"
	volumeInternal "getarcane.dev/arcane/v3/internal/volume"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/backupbrowser"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/logging"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/arcane/v3/pkg/remotestore"
	"getarcane.dev/arcane/v3/pkg/selfcontainer"
	"getarcane.dev/types/v3"
)

type (
	RuntimeOptionsResolver func(
		ctx context.Context,
		dockerHost string,
		currentContainer *mobyContainer.InspectResponse,
		discoverHostPath func(context.Context, string) (string, error),
		isRunningInDocker func() bool,
		selectReachableNetwork func(context.Context, *mobyContainer.InspectResponse, string) string,
	) ([]string, []mobyMount.Mount, mobyContainer.NetworkMode, error)

	Dependencies struct {
		DB                    *database.DB
		Policies              *backupInternal.Policies
		SQLDB                 *sql.DB
		ActorStore            func() (*sql.DB, error)
		Docker                *dockerInternal.DockerClientService
		Volumes               *volumeInternal.VolumeService
		Engine                *backupInternal.Engine
		Repository            *backupInternal.VolumeRepository
		RemoteDestinations    *destinationInternal.RemoteDestinationService
		Activity              *activityInternal.ActivityService
		Settings              *settingsInternal.SettingsService
		Config                *config.Config
		SettingsEnv           settingsInternal.Env
		RecoveryKeys          *backupInternal.RecoveryKeyStore
		ResolveRuntimeOptions RuntimeOptionsResolver
		Ctx                   context.Context
		Scheduler             types.DynamicScheduler
		Admission             *runs.Admission
		ProjectFolders        func(ctx context.Context) ([]string, error)
	}

	Service struct {
		db                    *database.DB
		policies              *backupInternal.Policies
		dockerService         *dockerInternal.DockerClientService
		engine                *backupInternal.Engine
		repository            *backupInternal.VolumeRepository
		remoteDestinations    *destinationInternal.RemoteDestinationService
		activityService       *activityInternal.ActivityService
		settingsService       *settingsInternal.SettingsService
		config                *config.Config
		settingsEnv           settingsInternal.Env
		recoveryKeys          *backupInternal.RecoveryKeyStore
		resolveRuntimeOptions RuntimeOptionsResolver
		jobs                  *entityjobs.Registry
		snapshots             *snapshots.Service
		stats                 *stats.Service
		volumes               *volumes.Service
		environments          *environmentInternal.EnvironmentService
		flow                  *flow.Engine
		backupWorkflow        *flow.Workflow
		policyWorkflow        *flow.Workflow
		operations            metric.Int64Counter
		managerStarts         sync.Mutex
	}

	manualBackupInput struct {
		Requester       types.BackupRequester           `json:"requester"`
		EnvironmentIDs  []string                        `json:"environmentIds,omitempty"`
		SelectionMode   types.SystemVolumeSelectionMode `json:"selectionMode,omitempty"`
		Destination     types.SystemBackupDestination   `json:"destination,omitempty"`
		S3DestinationID string                          `json:"s3DestinationId,omitempty"`
		Checkpoint      systemBackupRecovery            `json:"checkpoint"`
		SkipLocal       bool                            `json:"skipLocal,omitempty"`
	}

	systemBackupRecovery struct {
		BackupID        string                        `json:"backupId"`
		Destination     types.SystemBackupDestination `json:"destination,omitempty"`
		S3DestinationID string                        `json:"s3DestinationId,omitempty"`
		LocalEnabled    bool                          `json:"localEnabled"`
		S3Enabled       bool                          `json:"s3Enabled"`
		SkipLocal       bool                          `json:"skipLocal,omitempty"`
	}

	remoteBackupSummary struct {
		failures  []types.TargetOutcome
		attempted int
		succeeded int
		failed    int
	}

	preparedSystemBackup struct {
		run             *types.SystemBackupRun
		recoveryKey     string
		checkpoint      systemBackupRecovery
		includeProjects bool
	}
)

const systemRecoveryHelperPath = "/app/arcane-recovery-helper"

var ErrSystemBackupAlreadyRunning = common.Classify(common.ErrConflict, errors.New("an Arcane system backup is already running"))

func NewService(deps Dependencies) *Service {
	operations, counterErr := otel.Meter(logging.InstrumentationName).Int64Counter("arcane.backups",
		metric.WithDescription("Backup operations by outcome"), metric.WithUnit("{backup}"))
	if counterErr != nil {
		otel.Handle(counterErr)
	}
	jobs := entityjobs.New(entityjobs.Config{
		Lifecycle:      deps.Ctx,
		Scheduler:      deps.Scheduler,
		Admission:      deps.Admission,
		JobPrefix:      "system-backup:",
		AdmissionScope: backupInternal.SystemAdmissionScope,
	})
	var service *Service
	service = &Service{
		db:                    deps.DB,
		policies:              deps.Policies,
		dockerService:         deps.Docker,
		engine:                deps.Engine,
		repository:            deps.Repository,
		remoteDestinations:    deps.RemoteDestinations,
		activityService:       deps.Activity,
		settingsService:       deps.Settings,
		config:                deps.Config,
		settingsEnv:           deps.SettingsEnv,
		recoveryKeys:          deps.RecoveryKeys,
		resolveRuntimeOptions: deps.ResolveRuntimeOptions,
		jobs:                  jobs,
		operations:            operations,
		snapshots: snapshots.NewService(snapshots.ServiceParams{
			Engine:     deps.Engine,
			SqlDB:      deps.SQLDB,
			ActorStore: deps.ActorStore,
			LocalRepository: func(ctx context.Context, dockerClient *mobyClient.Client, readOnly bool) (backupInternal.Repository, error) {
				return service.localRepository(ctx, dockerClient, readOnly)
			},
			RemoteRepository: func(ctx context.Context, destinationID string) (backupInternal.Repository, error) {
				return service.remoteRepository(ctx, destinationID)
			},
			ProjectRoots:        deps.ProjectFolders,
			RecoveryEnvironment: func(ctx context.Context) map[string]string { return service.recoveryEnvironment(ctx) },
			DatabaseURL:         kit.FromPtr(deps.Config).DatabaseURL,
			GitWorkDirectory:    kit.FromPtr(deps.Config).GitWorkDir,
		}),
		stats: stats.NewService(stats.Dependencies{
			Engine:             deps.Engine,
			Docker:             deps.Docker,
			Repository:         deps.Repository,
			RemoteDestinations: deps.RemoteDestinations,
			Settings:           deps.Settings,
			RecoveryKeys:       deps.RecoveryKeys,
			SystemRepositories: func(ctx context.Context, dockerClient *mobyClient.Client) ([]backupInternal.Repository, error) {
				return service.repositories(ctx, dockerClient, true)
			},
			History: func(ctx context.Context, params pagination.QueryParams) ([]types.SystemVolumeBackupHistoryEntry, pagination.Response, error) {
				return service.listHistory(ctx, params)
			},
		}),
		volumes: volumes.NewService(volumes.Dependencies{
			DB:                 deps.DB,
			Engine:             deps.Engine,
			Volumes:            deps.Volumes,
			RemoteDestinations: deps.RemoteDestinations,
			Activity:           deps.Activity,
			Settings:           deps.Settings,
			Policies:           deps.Policies,
			Jobs:               jobs,
			Config:             deps.Config,
			AlreadyRunning:     ErrSystemBackupAlreadyRunning,
		}),
	}
	return service
}

func (s *Service) recoveryEnvironment(ctx context.Context) map[string]string {
	result := make(map[string]string)
	var visit func(reflect.Value)
	visit = func(value reflect.Value) {
		if value.Kind() == reflect.Pointer {
			if value.IsNil() {
				return
			}
			value = value.Elem()
		}
		if value.Kind() != reflect.Struct {
			return
		}
		for i := range value.NumField() {
			fieldType, field := value.Type().Field(i), value.Field(i)
			if fieldType.Anonymous {
				visit(field)
				continue
			}
			name := fieldType.Tag.Get("env")
			if name == "" || !field.CanInterface() {
				continue
			}
			if mode, ok := reflect.TypeAssert[os.FileMode](field); ok {
				result[name] = fmt.Sprintf("%#o", uint32(mode))
			} else {
				result[name] = fmt.Sprint(field.Interface())
			}
		}
	}
	visit(reflect.ValueOf(s.config))
	maps.Copy(result, s.settingsEnv.Variables())
	if value := s.settingsService.GetStringSetting(ctx, "projectsDirectory"); value != "" {
		result[settingsInternal.EnvName("projectsDirectory", "")] = value
	}
	return result
}

func (s *Service) startOperation(ctx context.Context, operation string, attrs ...attribute.KeyValue) (context.Context, func(err error, results ...attribute.KeyValue)) {
	attrs = append(attrs, attribute.String("arcane.environment.id", "0"), attribute.String("arcane.backup.kind", "system"))
	ctx, span := otel.Tracer(logging.InstrumentationName).Start(ctx, "backup."+operation, trace.WithAttributes(attrs...))
	return ctx, func(err error, results ...attribute.KeyValue) {
		span.SetAttributes(results...)
		logging.EndSpan(span, err)
		s.operations.Add(context.WithoutCancel(ctx), 1, metric.WithAttributes(
			attribute.String("arcane.backup.operation", operation),
			attribute.String("arcane.backup.outcome", kit.Ternary(err == nil, "success", "failure")),
		))
	}
}

func (s *Service) acquireRun(ctx context.Context) (*runs.Lease, error) {
	lease, admitted, err := s.engine.TryAcquireRun(ctx, backupInternal.SystemAdmissionScope, backupInternal.SystemAdmissionID)
	if err != nil {
		return nil, err
	}
	if !admitted {
		return nil, ErrSystemBackupAlreadyRunning
	}
	return lease, nil
}

func (s *Service) RegisterWorkflows(engine *flow.Engine, environments *environmentInternal.EnvironmentService) error {
	var err error
	s.flow, s.environments = engine, environments
	s.backupWorkflow, err = engine.Define(flow.Definition{
		Name:        "system-backup",
		Version:     1,
		Fingerprint: "9b44e4c38b7fcf8951468cc43a51b66c644d1104f1a56fa49bf8c065dc51c046",
		Concurrency: 1,
		Timeout:     24 * time.Hour,
		Activity: activity.StartRequest{
			Type:          types.ActivityTypeResourceAction,
			EnvironmentID: "0",
			ResourceType:  new("system_backup"),
			ResourceName:  new("Arcane"),
		},
		Labels: map[string]string{"backup": "Creating system backup"},
		Steps:  []workflow.StepSpec{workflow.Step("backup", engine.Handler(s.runManualBackup), workflow.WithMaxAttempts(1))},
	})
	if err != nil {
		return err
	}
	s.policyWorkflow, err = engine.Define(flow.Definition{
		Name:        "system-backup-policy",
		Version:     1,
		Fingerprint: "42fa9de20fefac192148a5f6d68132e34ae87948160b5bb0cc5876d506843bcf",
		Concurrency: 1,
		Timeout:     24 * time.Hour,
		Activity: activity.StartRequest{
			Type:          types.ActivityTypeResourceAction,
			EnvironmentID: "0",
			ResourceType:  new("system_backup"),
			ResourceName:  new("Arcane"),
			StartedBy:     &types.SystemUser,
			Step:          "Creating scheduled system backup",
			LatestMessage: "Creating scheduled Arcane system backup",
		},
		Labels: map[string]string{"backup": "Creating scheduled system backup"},
		Steps: []workflow.StepSpec{workflow.Step("backup", engine.Handler(func(ctx context.Context, t flow.Task) (any, error) {
			var policyID string
			if decodeErr := t.Payload(&policyID); decodeErr != nil {
				return nil, decodeErr
			}
			previous, _ := jobcontext.Run(ctx)
			if slices.ContainsFunc(previous.Outcome.Targets, func(target types.TargetOutcome) bool {
				return target.ID == policyID && len(target.RecoveryData) > 0
			}) {
				return s.resumeScheduledBackup(ctx, previous, policyID)
			}
			return s.runScheduledBackup(ctx, policyID)
		}), workflow.WithMaxAttempts(1))},
	})
	if err != nil {
		return err
	}
	return s.volumes.RegisterWorkflows(engine)
}

func (s *Service) localRepository(ctx context.Context, dockerClient *mobyClient.Client, readOnly bool) (backupInternal.Repository, error) {
	storage, err := s.repository.StorageMount(ctx, dockerClient, "/repository", readOnly)
	if err != nil {
		return backupInternal.Repository{}, err
	}
	return backupInternal.Repository{
		ID:          "system:local",
		Environment: []string{"RUSTIC_REPOSITORY=/repository/system-recovery"},
		Mounts:      []mobyMount.Mount{storage},
	}, nil
}

func (s *Service) remoteRepository(ctx context.Context, destinationID string) (backupInternal.Repository, error) {
	configuration, err := s.remoteDestinations.Configuration(ctx, destinationID)
	if err != nil {
		return backupInternal.Repository{}, errors.New("the selected remote backup destination is not configured")
	}
	environment, err := configuration.RusticEnvironment(
		kit.Ternary(s.config.AgentEnabled, path.Join(backupInternal.EnvironmentSystemRoot, s.settingsService.GetSettingsConfig().InstanceID.Value), "arcane-system-recovery"),
	)
	if err != nil {
		return backupInternal.Repository{}, err
	}
	return backupInternal.Repository{
		ID:          "system:s3:" + destinationID,
		Environment: environment,
	}, nil
}

func (s *Service) repositories(ctx context.Context, dockerClient *mobyClient.Client, readOnly bool) ([]backupInternal.Repository, error) {
	local, err := s.localRepository(ctx, dockerClient, readOnly)
	if err != nil {
		return nil, err
	}
	return backupInternal.AllRepositories(ctx, s.remoteDestinations, local, s.remoteRepository)
}

func (s *Service) recoveryKey(ctx context.Context, supplied string) (string, error) {
	supplied = strings.TrimSpace(supplied)
	if supplied != "" {
		if err := backupInternal.ValidateRecoveryKey(supplied); err != nil {
			return "", err
		}
	}
	key, err := s.recoveryKeys.Get(ctx, backupInternal.RecoveryKeyConfigID)
	if supplied != "" && (err != nil || strings.TrimSpace(key) != supplied) {
		return supplied, nil
	}
	if errors.Is(err, backupInternal.ErrRecoveryKeyNotConfigured) {
		return "", common.Classify(common.ErrValidation, errors.New("enter the recovery key or configure one in system backups"))
	}
	if err != nil {
		return "", err
	}
	return key, nil
}

func (s *Service) prepareBackup(ctx context.Context, trigger string, request types.CreateSystemBackupRequest, policy *database.BackupPolicy) (*preparedSystemBackup, error) {
	if !strings.HasPrefix(s.config.DatabaseURL, "file:") && !strings.HasPrefix(s.config.DatabaseURL, "postgres") {
		return nil, errors.New("arcane system recovery requires the SQLite or PostgreSQL database provider")
	}
	recoveryKey, err := s.recoveryKey(ctx, request.RecoveryKey)
	if err != nil {
		return nil, err
	}
	defaults, s3DestinationID, destination := backupInternal.DestinationOptions{Local: true, Remote: false}, request.S3DestinationID, request.Destination
	if policy == nil && request.PolicyID != "" {
		if policy, err = s.policies.Get(ctx, backupInternal.PolicySystem, "", request.PolicyID); err != nil {
			return nil, err
		}
		if policy == nil {
			return nil, common.Classify(common.ErrNotFound, errors.New("system backup policy not found"))
		}
	}
	if policy != nil {
		defaults, s3DestinationID, destination = backupInternal.DestinationOptions{Local: policy.LocalEnabled, Remote: policy.S3Enabled}, policy.S3DestinationID, ""
	}
	defer s.remoteDestinations.Hold(s3DestinationID)()
	selected, s3DestinationID, err := backupInternal.ResolveDestination(ctx, backupInternal.DestinationRequest{
		Class:              common.ErrValidation,
		RemoteDestinations: s.remoteDestinations,
		Domain:             "system",
		Destination:        string(destination),
		S3DestinationID:    s3DestinationID,
		Default:            defaults,
	})
	if err != nil {
		return nil, err
	}
	run := &types.SystemBackupRun{
		ID:              cmp.Or(kit.Ternary(s.config.AgentEnabled, request.ID, ""), "system-"+uuid.New().String()),
		CreatedAt:       time.Now().UTC(),
		Status:          types.SystemBackupStatusRunning,
		Trigger:         trigger,
		Destination:     types.SystemBackupDestination(backupInternal.Destination(selected)),
		S3DestinationID: s3DestinationID,
		PolicyID:        request.PolicyID,
	}
	if createErr := s.db.CreateSystemBackupRun(ctx, runParams(run)); createErr != nil {
		return nil, createErr
	}
	checkpoint := systemBackupRecovery{
		BackupID:     run.ID,
		LocalEnabled: selected.Local,
		S3Enabled:    selected.Remote,
	}
	recoveryData, err := json.Marshal(checkpoint)
	if err == nil {
		err = jobcontext.Progress(ctx, types.TargetOutcome{
			ResourceType: "system_backup",
			ID:           cmp.Or(run.PolicyID, run.ID),
			Status:       types.RunStatusRunning,
			RecoveryData: recoveryData,
		})
	}
	if err != nil {
		return nil, errors.Join(err, s.failRun(context.WithoutCancel(ctx), run.ID, err.Error()))
	}
	return &preparedSystemBackup{
		run:         run,
		recoveryKey: recoveryKey,
		checkpoint:  checkpoint,
	}, nil
}

func (s *Service) executeBackup(ctx context.Context, prepared *preparedSystemBackup) (_ *types.SystemBackupRun, err error) {
	run, key, checkpoint := prepared.run, prepared.recoveryKey, prepared.checkpoint
	ctx, finish := s.startOperation(ctx, "create", attribute.String("arcane.backup.id", run.ID), attribute.String("arcane.backup.trigger", run.Trigger))
	defer func() {
		finish(err, attribute.String("arcane.backup.target", string(run.Destination)), attribute.Int64("arcane.backup.size_bytes", run.Size),
			attribute.String("arcane.backup.s3_destination_id", run.S3DestinationID))
	}()
	defer func() {
		err = cmp.Or(err, ctx.Err())
		*run = types.SystemBackupRun{ //exhaustruct:enforce
			RemoteAvailable:   run.RemoteAvailable,
			ActivityID:        run.ActivityID,
			ID:                run.ID,
			Size:              run.Size,
			CreatedAt:         run.CreatedAt,
			Status:            kit.Ternary(err != nil, types.SystemBackupStatusFailed, types.SystemBackupStatusSucceeded),
			Trigger:           run.Trigger,
			Destination:       run.Destination,
			LocalSnapshotID:   run.LocalSnapshotID,
			RemoteSnapshotID:  run.RemoteSnapshotID,
			S3DestinationID:   run.S3DestinationID,
			S3DestinationName: run.S3DestinationName,
			PolicyID:          run.PolicyID,
			Error:             kit.Ternary(err != nil, fmt.Sprint(err), ""),
		}
		if saveErr := s.saveRun(context.WithoutCancel(ctx), run); saveErr != nil {
			err = errors.Join(err, fmt.Errorf("failed to save system backup result: %w", saveErr))
		}
		if err == nil {
			err = jobcontext.Progress(ctx, types.TargetOutcome{
				ResourceType: "system_backup",
				ID:           cmp.Or(run.PolicyID, run.ID),
				Status:       types.RunStatusSucceeded,
			})
		}
	}()
	defer concurrency.RecoverToError(&err, "system backup")
	progress := func(stage string, status types.RunStatus, message string) error {
		return jobcontext.Progress(ctx, types.TargetOutcome{
			ResourceType: "backup_destination",
			ID:           run.ID + ":" + stage,
			Status:       status,
			Message:      message,
		})
	}
	dockerClient, err := s.dockerService.GetClient(ctx)
	if err != nil {
		return run, err
	}
	if progressErr := progress("stage", types.RunStatusRunning, ""); progressErr != nil {
		return run, progressErr
	}
	// S3-only runs write straight to S3 so no local repository is created.
	repository, err := func() (backupInternal.Repository, error) {
		if !checkpoint.LocalEnabled {
			if reachErr := backupInternal.CheckRemoteReachable(ctx, s.remoteDestinations, run.S3DestinationID); reachErr != nil {
				return backupInternal.Repository{}, reachErr
			}
			return s.remoteRepository(ctx, run.S3DestinationID)
		}
		return s.localRepository(ctx, dockerClient, false)
	}()
	if err != nil {
		return run, fmt.Errorf("failed to create %s system recovery snapshot: %w", kit.Ternary(checkpoint.LocalEnabled, "local", "remote"), err)
	}
	staged, err := s.snapshots.Create(ctx, dockerClient, repository, snapshots.CreateOptions{
		RecoveryKey:     key,
		BackupID:        run.ID,
		IncludeProjects: prepared.includeProjects,
	})
	if err != nil {
		return run, fmt.Errorf("failed to create %s system recovery snapshot: %w", kit.Ternary(checkpoint.LocalEnabled, "local", "remote"), err)
	}
	if progressErr := progress("stage", types.RunStatusSucceeded, staged.ID); progressErr != nil {
		return run, progressErr
	}
	if !checkpoint.LocalEnabled {
		*run = types.SystemBackupRun{ //exhaustruct:enforce
			RemoteAvailable:   run.RemoteAvailable,
			ActivityID:        run.ActivityID,
			ID:                run.ID,
			Size:              staged.Size,
			CreatedAt:         run.CreatedAt,
			Status:            run.Status,
			Trigger:           run.Trigger,
			Destination:       run.Destination,
			LocalSnapshotID:   run.LocalSnapshotID,
			RemoteSnapshotID:  staged.ID,
			S3DestinationID:   run.S3DestinationID,
			S3DestinationName: run.S3DestinationName,
			PolicyID:          run.PolicyID,
			Error:             run.Error,
		}
		return run, s.saveRun(ctx, run)
	}
	*run = types.SystemBackupRun{ //exhaustruct:enforce
		RemoteAvailable:   run.RemoteAvailable,
		ActivityID:        run.ActivityID,
		ID:                run.ID,
		Size:              staged.Size,
		CreatedAt:         run.CreatedAt,
		Status:            run.Status,
		Trigger:           run.Trigger,
		Destination:       run.Destination,
		LocalSnapshotID:   staged.ID,
		RemoteSnapshotID:  run.RemoteSnapshotID,
		S3DestinationID:   run.S3DestinationID,
		S3DestinationName: run.S3DestinationName,
		PolicyID:          run.PolicyID,
		Error:             run.Error,
	}
	if saveErr := s.saveRun(ctx, run); saveErr != nil {
		return run, saveErr
	}
	if progressErr := progress("local", types.RunStatusSucceeded, staged.ID); progressErr != nil {
		return run, progressErr
	}
	if !checkpoint.S3Enabled {
		return run, nil
	}
	remote, err := s.remoteRepository(ctx, run.S3DestinationID)
	if err != nil {
		return run, err
	}
	if reachErr := backupInternal.CheckRemoteReachable(ctx, s.remoteDestinations, run.S3DestinationID); reachErr != nil {
		return run, fmt.Errorf("failed to create remote system recovery snapshot: %w", reachErr)
	}
	if progressErr := progress("remote", types.RunStatusRunning, ""); progressErr != nil {
		return run, progressErr
	}
	snapshot, err := s.engine.Replicate(ctx, dockerClient, repository, staged.ID, remote, key, "arcane-system-recovery", backupInternal.RunSnapshotTag(run.ID))
	if err != nil {
		return run, fmt.Errorf("failed to create remote system recovery snapshot: %w", err)
	}
	*run = types.SystemBackupRun{ //exhaustruct:enforce
		RemoteAvailable:   run.RemoteAvailable,
		ActivityID:        run.ActivityID,
		ID:                run.ID,
		Size:              cmp.Or(run.Size, snapshot.Size),
		CreatedAt:         run.CreatedAt,
		Status:            run.Status,
		Trigger:           run.Trigger,
		Destination:       run.Destination,
		LocalSnapshotID:   run.LocalSnapshotID,
		RemoteSnapshotID:  snapshot.ID,
		S3DestinationID:   run.S3DestinationID,
		S3DestinationName: run.S3DestinationName,
		PolicyID:          run.PolicyID,
		Error:             run.Error,
	}
	if saveErr := s.saveRun(ctx, run); saveErr != nil {
		return run, saveErr
	}
	return run, progress("remote", types.RunStatusSucceeded, snapshot.ID)
}

func (s *Service) backUpRemoteEnvironments(
	ctx context.Context, run *types.SystemBackupRun, suppliedKey string, mode types.SystemVolumeSelectionMode, environmentIDs []string,
) remoteBackupSummary {
	if s.config.AgentEnabled {
		return remoteBackupSummary{}
	}
	recoveryKey, err := s.recoveryKey(ctx, suppliedKey)
	if err != nil {
		slog.WarnContext(ctx, "Failed to load the recovery key for remote environment system backups", "backupId", run.ID, "error", err)
		return remoteBackupSummary{
			failed:   1,
			failures: []types.TargetOutcome{{ResourceType: "environment", ID: "environment:recovery-key", Status: types.RunStatusFailed, Message: err.Error()}},
		}
	}
	remotes, err := s.environments.ListActiveRemoteEnvironments(ctx)
	if err != nil {
		slog.WarnContext(ctx, "Failed to list remote environments for the system backup", "backupId", run.ID, "error", err)
		return remoteBackupSummary{
			failed:   1,
			failures: []types.TargetOutcome{{ResourceType: "environment", ID: "environment:list", Status: types.RunStatusFailed, Message: err.Error()}},
		}
	}
	previous, _ := jobcontext.Run(ctx)
	var summary remoteBackupSummary
	for _, remote := range remotes {
		if !cmp.Or(mode, types.SystemVolumeSelectionAll).Selects(slices.Contains(environmentIDs, remote.ID)) {
			continue
		}
		summary.attempted++
		if slices.ContainsFunc(previous.Outcome.Targets, func(target types.TargetOutcome) bool {
			return target.ID == "environment:"+remote.ID && target.Status == types.RunStatusSucceeded
		}) {
			summary.succeeded++
			continue
		}
		body, startErr := json.Marshal(types.CreateSystemBackupRequest{
			ID:              run.ID,
			Destination:     run.Destination,
			S3DestinationID: run.S3DestinationID,
			RecoveryKey:     backupInternal.EnvironmentRecoveryKey(recoveryKey, remote.ID),
		})
		if startErr == nil {
			startErr = s.environments.ProxyJSONRequestForEnvironment(ctx, remote, http.MethodPost, "/api/backups", body, nil)
		}
		if startErr != nil {
			slog.WarnContext(ctx, "Failed to start the system backup on a remote environment", "backupId", run.ID, "environmentId", remote.ID, "error", startErr)
		}
		outcome := types.TargetOutcome{
			ResourceType: "environment",
			ID:           "environment:" + remote.ID,
			Status:       kit.Ternary(startErr != nil, types.RunStatusFailed, types.RunStatusSucceeded),
			Message:      kit.Ternary(startErr != nil, fmt.Sprint(startErr), ""),
		}
		if startErr != nil {
			summary.failed++
			summary.failures = append(summary.failures, outcome)
		} else {
			summary.succeeded++
		}
		if progressErr := jobcontext.Progress(ctx, outcome); progressErr != nil {
			slog.WarnContext(ctx, "Failed to record a remote environment system backup", "backupId", run.ID, "environmentId", remote.ID, "error", progressErr)
		}
	}
	return summary
}

func (summary remoteBackupSummary) outcome(local types.SchedulerOutcome) (types.SchedulerOutcome, error) {
	status, message := types.RunStatusSucceeded, local.Message
	var err error
	switch {
	case summary.failed > 0 && local.Status != types.RunStatusSucceeded && summary.succeeded == 0:
		status = types.RunStatusFailed
		message = fmt.Sprintf("Failed to start system backup on %d remote agents", summary.failed)
		err = errors.New(message)
	case summary.failed > 0:
		status = types.RunStatusPartial
		message = "Failed to start remote system backups"
		if summary.attempted > 0 {
			message = fmt.Sprintf("%d of %d remote system backups failed", summary.failed, summary.attempted)
		}
	case summary.attempted == 0 && local.Status == "":
		status = types.RunStatusSkipped
		message = "No agent matched the backup selection"
	}
	return types.SchedulerOutcome{ //exhaustruct:enforce
		Status:     status,
		Message:    message,
		Targets:    slices.Concat(local.Targets, summary.failures),
		ActivityID: local.ActivityID,
		Steps:      local.Steps,
	}, err
}

func (s *Service) listRuns(ctx context.Context, params pagination.QueryParams) ([]types.SystemBackupRun, pagination.Response, error) {
	var search *string
	if term := strings.TrimSpace(params.Search); term != "" {
		search = new("%" + term + "%")
	}
	totalItems := kit.FromPtr(params.KnownTotal)
	if params.NeedsCount() {
		var err error
		if totalItems, err = s.db.CountSystemBackupRuns(ctx, search); err != nil {
			return nil, pagination.Response{}, err
		}
	}
	sort := params.Sort
	if sort != "" {
		sort = strings.ToLower(sort[:1]) + sort[1:]
	}
	offset, limit := params.OffsetLimit()
	records, err := s.db.ListSystemBackupRuns(ctx, database.ListSystemBackupRunsParams{ //exhaustruct:enforce
		Search:    search,
		SortDesc:  kit.Ternary(params.Order == pagination.SortDesc, sort, ""),
		SortAsc:   kit.Ternary(params.Order == pagination.SortDesc, "", sort),
		PageSize:  kit.Ternary(limit < 0, math.MaxInt64, int64(limit)),
		PageStart: int64(offset),
	})
	if err != nil {
		return nil, pagination.Response{}, err
	}
	records, response := pagination.Page(params.Params, records, totalItems)
	result := make([]types.SystemBackupRun, len(records))
	for i, record := range records {
		result[i] = runDTO(record, "")
	}
	return result, response, nil
}

func (s *Service) ListBackups(ctx context.Context, params pagination.QueryParams) ([]types.SystemBackupRun, pagination.Response, error) {
	result, response, err := s.listRuns(ctx, params)
	if err != nil {
		return nil, pagination.Response{}, fmt.Errorf("failed to list system backups: %w", err)
	}
	names := s.remoteDestinations.DestinationsByID(ctx)
	remoteAvailable := backupInternal.RemoteSnapshotChecker(ctx, s.remoteDestinations)
	decorated := make([]types.SystemBackupRun, 0, len(result))
	for _, run := range result {
		decorated = append(decorated, types.SystemBackupRun{ //exhaustruct:enforce
			RemoteAvailable: remoteAvailable(
				run.S3DestinationID,
				kit.Ternary(s.config.AgentEnabled, path.Join(backupInternal.EnvironmentSystemRoot, s.settingsService.GetSettingsConfig().InstanceID.Value), "arcane-system-recovery"),
				run.RemoteSnapshotID,
			),
			ActivityID:        run.ActivityID,
			ID:                run.ID,
			Size:              run.Size,
			CreatedAt:         run.CreatedAt,
			Status:            run.Status,
			Trigger:           run.Trigger,
			Destination:       run.Destination,
			LocalSnapshotID:   run.LocalSnapshotID,
			RemoteSnapshotID:  run.RemoteSnapshotID,
			S3DestinationID:   run.S3DestinationID,
			S3DestinationName: names[run.S3DestinationID].Name,
			PolicyID:          run.PolicyID,
			Error:             run.Error,
		})
	}
	return decorated, response, nil
}

func (s *Service) BrowseBackupFiles(ctx context.Context, id, recoveryKey, requestedPath string, params pagination.QueryParams) ([]types.BackupFileEntry, pagination.Response, error) {
	listPath, recursive, err := backupbrowser.ListScope(requestedPath, params)
	if err != nil {
		return nil, pagination.Response{}, fmt.Errorf("%w: %w", common.ErrInvalidBackupSelection, err)
	}
	run, err := s.loadRun(ctx, id)
	if err != nil {
		return nil, pagination.Response{}, err
	}
	if run.Status != types.SystemBackupStatusSucceeded {
		return nil, pagination.Response{}, errors.New("only successful system backups can be opened")
	}
	key, err := s.recoveryKey(ctx, recoveryKey)
	if err != nil {
		return nil, pagination.Response{}, err
	}
	dockerClient, err := s.dockerService.GetClient(ctx)
	if err != nil {
		return nil, pagination.Response{}, err
	}
	return s.snapshots.Browse(ctx, dockerClient, key, *run, listPath, recursive, params)
}

func (s *Service) RestoreBackupFiles(ctx context.Context, id string, request types.RestoreSystemBackupFilesRequest, user types.Actor) (opErr error) {
	ctx, finish := s.startOperation(ctx, "restore_files", attribute.String("arcane.backup.id", id),
		attribute.Int("arcane.result.count", len(request.Paths)), attribute.Bool("arcane.backup.select_all", request.SelectAll))
	defer func() { finish(opErr) }()
	lease, err := s.acquireRun(ctx)
	if err != nil {
		return err
	}
	defer lease.Release(ctx)
	run, err := s.loadRun(ctx, id)
	if err != nil {
		return err
	}
	if run.Status != types.SystemBackupStatusSucceeded {
		return common.ErrSystemBackupNotRestorable
	}
	key, err := s.recoveryKey(ctx, request.RecoveryKey)
	if err != nil {
		return err
	}
	dockerClient, err := s.dockerService.GetClient(ctx)
	if err != nil {
		return err
	}
	safetyBackup := func(ctx context.Context, safetyRequest types.CreateSystemBackupRequest) (*types.SystemBackupRun, error) {
		return s.safetyBackup(ctx, safetyRequest, true)
	}
	return s.snapshots.RestoreFiles(ctx, dockerClient, key, *run, request.BackupRestoreSelection, safetyBackup)
}

func (s *Service) safetyBackup(ctx context.Context, request types.CreateSystemBackupRequest, includeProjects bool) (*types.SystemBackupRun, error) {
	prepared, err := s.prepareBackup(ctx, types.SystemBackupTriggerSafety, request, nil)
	if err != nil {
		return nil, err
	}
	return s.executeBackup(ctx, &preparedSystemBackup{
		run:             prepared.run,
		recoveryKey:     prepared.recoveryKey,
		checkpoint:      prepared.checkpoint,
		includeProjects: includeProjects,
	})
}

func (s *Service) DeleteBackup(ctx context.Context, id, recoveryKey string) (opErr error) {
	ctx, finish := s.startOperation(ctx, "delete", attribute.String("arcane.backup.id", id))
	defer func() { finish(opErr) }()
	// Deletes contend with create/restore/upload on the system run lease so a
	// slow operation cannot resurrect or double-forget snapshots.
	lease, err := s.acquireRun(ctx)
	if err != nil {
		return err
	}
	defer lease.Release(ctx)
	run, err := s.loadRun(ctx, id)
	if err != nil {
		return err
	}
	return s.deleteRuns(ctx, []*types.SystemBackupRun{run}, recoveryKey, true)
}

func (s *Service) deleteRuns(ctx context.Context, backupRuns []*types.SystemBackupRun, recoveryKey string, includeRemote bool) error {
	var localRuns []*types.SystemBackupRun
	var localIDs []string
	remoteGroups := make(map[string][]*types.SystemBackupRun)
	for _, run := range backupRuns {
		if run.LocalSnapshotID != "" {
			localRuns, localIDs = append(localRuns, run), append(localIDs, run.LocalSnapshotID)
		}
		if includeRemote && run.RemoteSnapshotID != "" {
			remoteGroups[run.S3DestinationID] = append(remoteGroups[run.S3DestinationID], run)
		}
	}
	// A run without snapshots (a failed attempt) is just a row; deleting it needs neither the key nor Rustic.
	key, err := func() (string, error) {
		if len(localRuns) == 0 && len(remoteGroups) == 0 {
			return "", nil
		}
		return s.recoveryKey(ctx, recoveryKey)
	}()
	if err != nil {
		return err
	}
	dockerClient, err := s.dockerService.GetClient(ctx)
	if err != nil {
		return err
	}
	var deleteErr error
	if len(localRuns) > 0 {
		repository, repoErr := s.localRepository(ctx, dockerClient, false)
		if repoErr == nil {
			repoErr = s.engine.ForgetSnapshots(ctx, dockerClient, repository, key, localIDs)
		}
		if repoErr != nil {
			deleteErr = fmt.Errorf("failed to delete local snapshots: %w", repoErr)
		} else {
			for _, run := range localRuns {
				*run = types.SystemBackupRun{ //exhaustruct:enforce
					RemoteAvailable:   run.RemoteAvailable,
					ActivityID:        run.ActivityID,
					ID:                run.ID,
					Size:              run.Size,
					CreatedAt:         run.CreatedAt,
					Status:            run.Status,
					Trigger:           run.Trigger,
					Destination:       run.Destination,
					LocalSnapshotID:   "",
					RemoteSnapshotID:  run.RemoteSnapshotID,
					S3DestinationID:   run.S3DestinationID,
					S3DestinationName: run.S3DestinationName,
					PolicyID:          run.PolicyID,
					Error:             run.Error,
				}
			}
		}
	}
	for destinationID, group := range remoteGroups {
		snapshotIDs := make([]string, len(group))
		for index, run := range group {
			snapshotIDs[index] = run.RemoteSnapshotID
		}
		repository, repoErr := s.remoteRepository(ctx, destinationID)
		if repoErr == nil {
			observation, checkErr := backupInternal.CheckRemoteRepository(
				ctx,
				s.remoteDestinations,
				destinationID,
				kit.Ternary(s.config.AgentEnabled, path.Join(backupInternal.EnvironmentSystemRoot, s.settingsService.GetSettingsConfig().InstanceID.Value), "arcane-system-recovery"),
			)
			switch {
			case checkErr != nil:
				repoErr = checkErr
			case !observation.Available:
				// Nothing remains to forget; drop the references so the run can be removed.
				slog.WarnContext(ctx, "remote repository is missing; dropping remote snapshot references", "destinationId", destinationID, "snapshots", len(snapshotIDs))
			default:
				repoErr = s.engine.ForgetSnapshots(ctx, dockerClient, repository, key, snapshotIDs)
			}
		}
		if repoErr != nil {
			deleteErr = errors.Join(deleteErr, fmt.Errorf("failed to delete remote snapshots: %w", repoErr))
			continue
		}
		for _, run := range group {
			*run = types.SystemBackupRun{ //exhaustruct:enforce
				RemoteAvailable:   run.RemoteAvailable,
				ActivityID:        run.ActivityID,
				ID:                run.ID,
				Size:              run.Size,
				CreatedAt:         run.CreatedAt,
				Status:            run.Status,
				Trigger:           run.Trigger,
				Destination:       run.Destination,
				LocalSnapshotID:   run.LocalSnapshotID,
				RemoteSnapshotID:  "",
				S3DestinationID:   "",
				S3DestinationName: run.S3DestinationName,
				PolicyID:          run.PolicyID,
				Error:             run.Error,
			}
		}
	}
	for _, run := range backupRuns {
		if run.LocalSnapshotID == "" && run.RemoteSnapshotID == "" {
			if deleteRunErr := s.db.DeleteSystemBackupRun(context.WithoutCancel(ctx), run.ID); deleteRunErr != nil {
				deleteErr = errors.Join(deleteErr, fmt.Errorf("failed to delete system backup record: %w", deleteRunErr))
			}
			continue
		}
		*run = types.SystemBackupRun{ //exhaustruct:enforce
			RemoteAvailable: run.RemoteAvailable,
			ActivityID:      run.ActivityID,
			ID:              run.ID,
			Size:            run.Size,
			CreatedAt:       run.CreatedAt,
			Status:          run.Status,
			Trigger:         run.Trigger,
			Destination: func() types.SystemBackupDestination {
				switch {
				case run.LocalSnapshotID != "" && run.RemoteSnapshotID != "":
					return types.SystemBackupDestinationLocalS3
				case run.LocalSnapshotID != "":
					return types.SystemBackupDestinationLocal
				default:
					return types.SystemBackupDestinationS3
				}
			}(),
			LocalSnapshotID:   run.LocalSnapshotID,
			RemoteSnapshotID:  run.RemoteSnapshotID,
			S3DestinationID:   run.S3DestinationID,
			S3DestinationName: run.S3DestinationName,
			PolicyID:          run.PolicyID,
			Error:             run.Error,
		}
		if saveErr := s.saveRun(context.WithoutCancel(ctx), run); saveErr != nil {
			deleteErr = errors.Join(deleteErr, saveErr)
		}
	}
	return deleteErr
}

func (s *Service) PruneLocalRepository(ctx context.Context) error {
	return errors.Join(s.pruneUnmanagedRuns(ctx), s.pruneDeletedLocalRuns(ctx))
}

func (s *Service) pruneDeletedLocalRuns(ctx context.Context) error {
	localBackups, err := s.db.HasLocalSystemSnapshots(ctx)
	if err != nil || !localBackups {
		return err
	}
	key, err := s.recoveryKeys.Get(ctx, backupInternal.RecoveryKeyConfigID)
	if errors.Is(err, backupInternal.ErrRecoveryKeyNotConfigured) {
		return nil
	}
	if err != nil {
		return err
	}
	dockerClient, err := s.dockerService.GetClient(ctx)
	if err != nil {
		return err
	}
	repository, err := s.localRepository(ctx, dockerClient, false)
	if err != nil {
		return err
	}
	return s.engine.ForgetSnapshots(ctx, dockerClient, repository, key, nil)
}

func (s *Service) discoverySource(ctx context.Context, dockerClient *mobyClient.Client, request types.DiscoverSystemBackupsRequest) (backupInternal.Repository, []*string, error) {
	if request.Destination == types.SystemBackupDestinationLocal {
		repository, err := s.localRepository(ctx, dockerClient, true)
		if err != nil {
			return backupInternal.Repository{}, nil, err
		}
		knownIDs, err := s.db.ListLocalSystemSnapshotIDs(ctx)
		return repository, knownIDs, err
	}
	repository, err := s.remoteRepository(ctx, request.S3DestinationID)
	if err != nil {
		return backupInternal.Repository{}, nil, err
	}
	knownIDs, err := s.db.ListRemoteSystemSnapshotIDs(ctx, request.S3DestinationID)
	return repository, knownIDs, err
}

func (s *Service) DiscoverBackups(ctx context.Context, request types.DiscoverSystemBackupsRequest) (int, error) {
	lease, err := s.acquireRun(ctx)
	if err != nil {
		return 0, err
	}
	defer lease.Release(ctx)
	recoveryKey, err := s.recoveryKey(ctx, request.RecoveryKey)
	if err != nil {
		return 0, err
	}
	dockerClient, err := s.dockerService.GetClient(ctx)
	if err != nil {
		return 0, err
	}
	defer s.remoteDestinations.Hold(request.S3DestinationID)()
	repository, knownIDs, err := s.discoverySource(ctx, dockerClient, request)
	if err != nil {
		return 0, err
	}
	listedSnapshots, err := s.engine.ListSnapshots(ctx, dockerClient, repository, recoveryKey)
	if errors.Is(err, backupInternal.ErrRepositoryMissing) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("failed to open system recovery repository: %w", err)
	}
	known := make(map[string]struct{}, len(knownIDs))
	for _, id := range knownIDs {
		known[kit.FromPtr(id)] = struct{}{}
	}
	var candidates []*types.SystemBackupRun
	for _, snapshot := range listedSnapshots {
		if _, exists := known[snapshot.ID]; exists || strings.TrimSpace(snapshot.ID) == "" {
			continue
		}
		candidates = append(candidates, discoveredRun(kit.Ternary(request.Destination == types.SystemBackupDestinationLocal, "", request.S3DestinationID), snapshot))
	}
	return backupInternal.RecordDiscovered(ctx, backupInternal.DiscoveredRecords[*types.SystemBackupRun]{
		Entries: candidates,
		ID: func(run *types.SystemBackupRun) string {
			return run.ID
		},
		Existing: s.runsByID,
		Create: func(ctx context.Context, run *types.SystemBackupRun) error {
			return s.db.CreateSystemBackupRun(ctx, runParams(run))
		},
	})
}

func discoveredRun(destinationID string, snapshot backupInternal.DiscoveredSnapshot) *types.SystemBackupRun {
	if destinationID == "" {
		return &types.SystemBackupRun{
			ID:              cmp.Or(snapshot.RunID(), "local-"+snapshot.ID),
			Size:            snapshot.Summary.TotalBytesProcessed,
			CreatedAt:       kit.Ternary(snapshot.Time.IsZero(), time.Now().UTC(), snapshot.Time),
			Status:          types.SystemBackupStatusSucceeded,
			Trigger:         types.SystemBackupTriggerManual,
			Destination:     types.SystemBackupDestinationLocal,
			LocalSnapshotID: snapshot.ID,
		}
	}
	return &types.SystemBackupRun{
		ID:               fmt.Sprintf("remote-%s-%s", destinationID, snapshot.ID),
		Size:             snapshot.Summary.TotalBytesProcessed,
		CreatedAt:        kit.Ternary(snapshot.Time.IsZero(), time.Now().UTC(), snapshot.Time),
		Status:           types.SystemBackupStatusSucceeded,
		Trigger:          types.SystemBackupTriggerManual,
		Destination:      types.SystemBackupDestinationS3,
		RemoteSnapshotID: snapshot.ID,
		S3DestinationID:  destinationID,
	}
}

func (s *Service) UploadBackup(ctx context.Context, id string, request types.UploadSystemBackupRequest) (*types.SystemBackupRun, error) {
	lease, err := s.acquireRun(ctx)
	if err != nil {
		return nil, err
	}
	defer lease.Release(ctx)
	run, err := s.loadRun(ctx, id)
	if err != nil {
		return nil, err
	}
	if run.Status != types.SystemBackupStatusSucceeded || run.LocalSnapshotID == "" {
		return nil, common.ErrSystemBackupNotUploadable
	}
	if run.RemoteSnapshotID != "" {
		return nil, common.ErrSystemBackupAlreadyUploaded
	}
	key, err := s.recoveryKey(ctx, request.RecoveryKey)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(request.S3DestinationID) == "" {
		return nil, common.Classify(common.ErrValidation, errors.New("select a remote destination for the upload"))
	}
	dockerClient, err := s.dockerService.GetClient(ctx)
	if err != nil {
		return nil, err
	}
	localRepository, err := s.localRepository(ctx, dockerClient, true)
	if err != nil {
		return nil, err
	}
	// The destination cannot be removed until the uploaded snapshot's reference is saved.
	defer s.remoteDestinations.Hold(request.S3DestinationID)()
	remoteRepository, err := s.remoteRepository(ctx, request.S3DestinationID)
	if err != nil {
		return nil, err
	}
	if reachErr := backupInternal.CheckRemoteReachable(ctx, s.remoteDestinations, request.S3DestinationID); reachErr != nil {
		return nil, reachErr
	}
	snapshot, err := s.engine.Replicate(ctx, dockerClient, localRepository, run.LocalSnapshotID, remoteRepository, key, "arcane-system-recovery")
	if err != nil {
		return nil, fmt.Errorf("failed to upload system recovery snapshot: %w", err)
	}
	*run = types.SystemBackupRun{ //exhaustruct:enforce
		RemoteAvailable:   run.RemoteAvailable,
		ActivityID:        run.ActivityID,
		ID:                run.ID,
		Size:              run.Size,
		CreatedAt:         run.CreatedAt,
		Status:            run.Status,
		Trigger:           run.Trigger,
		Destination:       types.SystemBackupDestinationLocalS3,
		LocalSnapshotID:   run.LocalSnapshotID,
		RemoteSnapshotID:  snapshot.ID,
		S3DestinationID:   request.S3DestinationID,
		S3DestinationName: run.S3DestinationName,
		PolicyID:          run.PolicyID,
		Error:             run.Error,
	}
	if saveUploadedBackupErr := s.saveRun(context.WithoutCancel(ctx), run); saveUploadedBackupErr != nil {
		return nil, fmt.Errorf("failed to save uploaded system backup: %w", saveUploadedBackupErr)
	}
	return run, nil
}

func (s *Service) RestoreBackup(ctx context.Context, id, recoveryKey string) (opErr error) {
	ctx, finish := s.startOperation(ctx, "restore", attribute.String("arcane.backup.id", id))
	defer func() { finish(opErr) }()
	lease, err := s.acquireRun(ctx)
	if err != nil {
		return err
	}
	defer lease.Release(ctx)
	run, err := s.loadRun(ctx, id)
	if err != nil {
		return err
	}
	if run.Status != types.SystemBackupStatusSucceeded {
		return common.ErrSystemBackupNotRestorable
	}
	key, err := s.recoveryKey(ctx, recoveryKey)
	if err != nil {
		return err
	}
	dockerClient, err := s.dockerService.GetClient(ctx)
	if err != nil {
		return err
	}
	if !selfcontainer.RunningInContainer() {
		return errors.New("arcane system restore requires Arcane to run in Docker")
	}
	current, err := s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, selfcontainer.InspectCurrentArcaneContainer)
	if err != nil {
		return fmt.Errorf("inspect Arcane container: %w", err)
	}
	// The helper reads the restored manifest and database through /app/data.
	appDataMount := docker.MountForDestination(current.Mounts, "/app/data", "/app/data")
	if appDataMount == nil {
		return errors.New("arcane system restore requires /app/data to be mounted")
	}
	source, err := s.snapshots.DatabaseSource()
	if err != nil {
		return err
	}
	target := snapshots.RestoreTarget{Mounts: current.Mounts, DataDirectory: source.DataDirectory}
	plan, err := s.snapshots.PlanRestore(ctx, dockerClient, key, *run, target)
	if err != nil {
		return err
	}
	postgresCertMounts, postgresEnv, err := recoveryHelperPostgresOptions(current, []mobyMount.Mount{*appDataMount}, source.DatabaseURL, plan.DatabaseURL)
	if err != nil {
		return err
	}
	// A local safety snapshot is created before the detached helper is allowed to stop Arcane and replace its data.
	safetyBackup, err := s.safetyBackup(ctx, types.CreateSystemBackupRequest{
		Destination: types.SystemBackupDestinationLocal,
		RecoveryKey: key,
	}, plan.ProjectsIncluded)
	if err != nil {
		return fmt.Errorf("failed to create pre-restore system backup: %w", err)
	}
	rollbackStages, err := s.snapshots.PlanRollback(ctx, dockerClient, key, safetyBackup.LocalSnapshotID, target)
	if err != nil {
		return err
	}
	requestData, err := json.Marshal(types.RecoveryRestoreRequest{
		BackupID:         run.ID,
		ContainerID:      current.ID,
		ContainerImage:   current.Config.Image,
		SnapshotID:       plan.SnapshotID,
		RecoveryKey:      key,
		RusticImage:      s.settingsService.GetSettingsConfig().RusticImage().Reference(),
		LocalSnapshotID:  run.LocalSnapshotID,
		RemoteSnapshotID: run.RemoteSnapshotID,
		S3DestinationID:  run.S3DestinationID,
		Size:             run.Size,
		DataDirectory:    source.DataDirectory,
		// Rustic needs a named network to reach network-local S3 once Arcane stops; bridge and none carry no DNS.
		NetworkMode: func() string {
			names := slices.Sorted(maps.Keys(kit.FromPtr(current.NetworkSettings).Networks))
			if index := slices.IndexFunc(names, func(name string) bool { return name != "bridge" && name != "none" }); index >= 0 {
				return names[index]
			}
			return ""
		}(),
		SafetyBackup: &types.RecoverySafetyBackup{
			ID:              safetyBackup.ID,
			LocalSnapshotID: safetyBackup.LocalSnapshotID,
			Size:            safetyBackup.Size,
			CreatedAt:       safetyBackup.CreatedAt,
		},
		ProjectsSetting:            s.settingsService.GetStringSetting(ctx, "projectsDirectory"),
		ProjectsDirectoriesSetting: s.settingsService.GetStringSetting(ctx, "projectsDirectories"),
		TemplatesSetting:           s.settingsService.GetStringSetting(ctx, "templatesDirectory"),
		FollowSymlinksSetting:      s.settingsService.GetStringSetting(ctx, "followProjectSymlinks"),
		ProjectScanMaxDepthSetting: s.settingsService.GetStringSetting(ctx, "projectScanMaxDepth"),
		ProjectScanSkipDirsSetting: s.settingsService.GetStringSetting(ctx, "projectScanSkipDirs"),
		ProjectsIncluded:           plan.ProjectsIncluded,
		DatabaseURLs:               slices.Compact([]string{source.DatabaseURL, plan.DatabaseURL}),
		Stages:                     plan.Stages,
		RollbackStages:             rollbackStages,
	})
	if err != nil {
		return fmt.Errorf("encode recovery request: %w", err)
	}
	requestFile := path.Join("/app/data", snapshots.RecoveryRequestName)
	if writeFileErr := (acfs.Host{}).Write(ctx, requestFile, requestData, acfs.WriteOptions{Mode: 0o600}); writeFileErr != nil {
		return fmt.Errorf("write recovery request: %w", writeFileErr)
	}
	cleanupRequest := true
	defer func() {
		if cleanupRequest {
			_ = acfs.Host{}.Remove(context.WithoutCancel(ctx), requestFile)
		}
	}()
	dockerHost, err := s.dockerService.DockerHost()
	if err != nil {
		return err
	}
	containerEnv, runtimeMounts, networkMode, err := s.resolveRuntimeOptions(ctx, dockerHost, current,
		func(ctx context.Context, containerPath string) (string, error) {
			return selfcontainer.GetHostPathForContainerPath(ctx, dockerClient, containerPath)
		},
		selfcontainer.RunningInContainer,
		func(ctx context.Context, inspect *mobyContainer.InspectResponse, dockerHost string) string {
			return docker.SelectDockerHostReachableNetworkMode(ctx, dockerClient, inspect, dockerHost)
		},
	)
	if err != nil {
		return fmt.Errorf("resolve recovery helper runtime: %w", err)
	}
	executablePath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve Arcane executable: %w", err)
	}
	executableMount := docker.MountForSubpath(current.Mounts, executablePath, systemRecoveryHelperPath)
	if executableMount != nil && executableMount.Type != mobyMount.TypeBind {
		return errors.New("resolve recovery helper executable: the Arcane executable must come from the image or a bind mount")
	}
	mounts := append(slices.Clone(runtimeMounts), *appDataMount)
	for _, certMount := range postgresCertMounts {
		if !mountTargetsCover(mounts, certMount.Target) {
			mounts = append(mounts, certMount)
		}
	}
	for _, envEntry := range postgresEnv {
		envKey, _, _ := strings.Cut(envEntry, "=")
		if !slices.ContainsFunc(containerEnv, func(existing string) bool {
			existingKey, _, _ := strings.Cut(existing, "=")
			return existingKey == envKey
		}) {
			containerEnv = append(containerEnv, envEntry)
		}
	}
	if executableMount != nil {
		mounts = append(mounts, mobyMount.Mount{
			Type:           executableMount.Type,
			Source:         executableMount.Source,
			Target:         executableMount.Target,
			ReadOnly:       true,
			Consistency:    executableMount.Consistency,
			BindOptions:    executableMount.BindOptions,
			VolumeOptions:  executableMount.VolumeOptions,
			ImageOptions:   executableMount.ImageOptions,
			TmpfsOptions:   executableMount.TmpfsOptions,
			ClusterOptions: executableMount.ClusterOptions,
		})
	}
	primaryNetwork, extraNetworks := recoveryHelperNetworks(current, networkMode)
	helperHostConfig := s.recoveryHelperHostConfig(ctx, current, primaryNetwork, mounts)
	created, err := s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.ContainerCreateResult, error) {
		return cli.ContainerCreate(ctx, mobyClient.ContainerCreateOptions{
			Config: &mobyContainer.Config{
				Image:  current.Config.Image,
				Cmd:    []string{kit.Ternary(executableMount != nil, systemRecoveryHelperPath, executablePath), "recovery-restore", "--request", requestFile},
				User:   "0:0",
				Env:    containerEnv,
				Labels: map[string]string{"com.getarcaneapp.arcane.recovery": "true", "com.getarcaneapp.arcane": "true"},
			},
			HostConfig:       helperHostConfig,
			NetworkingConfig: selfcontainer.HelperNetworking(primaryNetwork, selfcontainer.UpgraderAlias),
			Name:             fmt.Sprintf("%s-recovery-%d", strings.TrimPrefix(current.Name, "/"), time.Now().Unix()),
		})
	})
	if err != nil {
		return fmt.Errorf("create recovery helper container: %w", err)
	}
	removeHelper := func() {
		_, _ = s.dockerService.Call(context.WithoutCancel(ctx), dockerInternal.TimeoutDockerAPI, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.ContainerRemoveResult, error) {
			return cli.ContainerRemove(ctx, created.ID, mobyClient.ContainerRemoveOptions{Force: true})
		})
	}
	for _, extraNet := range extraNetworks {
		if _, connectErr := s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.NetworkConnectResult, error) {
			return cli.NetworkConnect(ctx, extraNet, mobyClient.NetworkConnectOptions{Container: created.ID})
		}); connectErr != nil {
			removeHelper()
			return fmt.Errorf("connect recovery helper container to network %q: %w", extraNet, connectErr)
		}
	}
	if _, containerStartErr := s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.ContainerStartResult, error) {
		return cli.ContainerStart(ctx, created.ID, mobyClient.ContainerStartOptions{})
	}); containerStartErr != nil {
		removeHelper()
		return fmt.Errorf("start recovery helper container: %w", containerStartErr)
	}
	cleanupRequest = false
	return nil
}

func recoveryHelperNetworks(current *mobyContainer.InspectResponse, requested mobyContainer.NetworkMode) (mobyContainer.NetworkMode, []string) {
	var userNetworks []string
	for _, name := range slices.Sorted(maps.Keys(kit.FromPtr(kit.FromPtr(current).NetworkSettings).Networks)) {
		if name == "bridge" || name == "none" || name == "host" {
			continue
		}
		userNetworks = append(userNetworks, name)
	}
	if requested == "" {
		if kit.FromPtr(kit.FromPtr(current).HostConfig).NetworkMode.IsHost() {
			return mobyContainer.NetworkMode("host"), nil
		}
		if len(userNetworks) > 0 {
			return mobyContainer.NetworkMode(userNetworks[0]), userNetworks[1:]
		}
		return "", nil
	}
	if requested.IsHost() || requested.IsContainer() || requested.IsNone() {
		return requested, nil
	}
	extra := slices.DeleteFunc(userNetworks, func(name string) bool { return name == string(requested) })
	return requested, extra
}

func recoveryHelperPostgresOptions(
	current *mobyContainer.InspectResponse,
	existingMounts []mobyMount.Mount,
	databaseURLs ...string,
) ([]mobyMount.Mount, []string, error) {
	var rawPaths []string
	var extraEnv []string
	hasPostgres := false
	for _, dbURL := range databaseURLs {
		trimmed := strings.TrimSpace(dbURL)
		if !strings.HasPrefix(trimmed, "postgres") {
			continue
		}
		hasPostgres = true
		parsed, err := url.Parse(trimmed)
		if err != nil {
			continue
		}
		query := parsed.Query()
		for _, param := range []string{"sslrootcert", "sslcert", "sslkey", "sslcrl", "sslcrldir"} {
			val := strings.TrimSpace(query.Get(param))
			if val == "" || (param == "sslrootcert" && val == "system") {
				continue
			}
			rawPaths = append(rawPaths, val)
		}
	}
	if !hasPostgres {
		return nil, nil, nil
	}
	for _, entry := range kit.FromPtr(kit.FromPtr(current).Config).Env {
		key, val, ok := strings.Cut(entry, "=")
		if !ok || strings.TrimSpace(val) == "" {
			continue
		}
		switch key {
		case "PGSSLROOTCERT", "PGSSLCERT", "PGSSLKEY", "PGSSLCRL", "PGSSLCRLDIR":
			extraEnv = append(extraEnv, entry)
			trimmed := strings.TrimSpace(val)
			if key == "PGSSLROOTCERT" && trimmed == "system" {
				continue
			}
			rawPaths = append(rawPaths, trimmed)
		}
	}
	workingDir := cmp.Or(kit.FromPtr(kit.FromPtr(current).Config).WorkingDir, "/")
	currentMounts := kit.FromPtr(current).Mounts
	seenTargets := make(map[string]struct{}, len(rawPaths))
	var certMounts []mobyMount.Mount
	for _, rawPath := range rawPaths {
		cleanPath := rawPath
		if !path.IsAbs(cleanPath) {
			cleanPath = path.Join(workingDir, cleanPath)
		}
		cleanPath = path.Clean(cleanPath)
		if mountTargetsCover(existingMounts, cleanPath) {
			continue
		}
		if _, seen := seenTargets[cleanPath]; seen {
			continue
		}
		if resolved := docker.MountForSubpath(currentMounts, cleanPath, cleanPath); resolved != nil {
			certMounts = append(certMounts, mobyMount.Mount{
				Type:           resolved.Type,
				Source:         resolved.Source,
				Target:         resolved.Target,
				ReadOnly:       true,
				Consistency:    resolved.Consistency,
				BindOptions:    resolved.BindOptions,
				VolumeOptions:  resolved.VolumeOptions,
				ImageOptions:   resolved.ImageOptions,
				TmpfsOptions:   resolved.TmpfsOptions,
				ClusterOptions: resolved.ClusterOptions,
			})
			seenTargets[cleanPath] = struct{}{}
			continue
		}
		if containerMountsCover(currentMounts, cleanPath) {
			return nil, nil, fmt.Errorf("PostgreSQL TLS file %q comes from an unsupported mount type and cannot be mounted into the recovery helper", cleanPath)
		}
	}
	return certMounts, extraEnv, nil
}

func mountTargetsCover(mounts []mobyMount.Mount, containerPath string) bool {
	for _, m := range mounts {
		target := path.Clean(m.Target)
		if containerPath == target || strings.HasPrefix(containerPath, strings.TrimSuffix(target, "/")+"/") {
			return true
		}
	}
	return false
}

func containerMountsCover(mounts []mobyContainer.MountPoint, containerPath string) bool {
	for _, m := range mounts {
		dest := path.Clean(m.Destination)
		if containerPath == dest || strings.HasPrefix(containerPath, strings.TrimSuffix(dest, "/")+"/") {
			return true
		}
	}
	return false
}

func (s *Service) recoveryHelperHostConfig(
	ctx context.Context,
	current *mobyContainer.InspectResponse,
	networkMode mobyContainer.NetworkMode,
	mounts []mobyMount.Mount,
) *mobyContainer.HostConfig {
	hostConfig := kit.FromPtr(current).HostConfig
	securityOpt := selfcontainer.HelperSecurityOpt(ctx, hostConfig, func(ctx context.Context) (mobyClient.SystemInfoResult, error) {
		return s.dockerService.Call(ctx, dockerInternal.TimeoutDockerAPI, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.SystemInfoResult, error) {
			return cli.Info(ctx, mobyClient.InfoOptions{})
		})
	})
	var extraHosts, dnsOptions, dnsSearch []string
	var dns []netip.Addr
	if !networkMode.IsContainer() {
		extraHosts = slices.Clone(kit.FromPtr(hostConfig).ExtraHosts)
		dns = slices.Clone(kit.FromPtr(hostConfig).DNS)
		dnsOptions = slices.Clone(kit.FromPtr(hostConfig).DNSOptions)
		dnsSearch = slices.Clone(kit.FromPtr(hostConfig).DNSSearch)
	}
	return &mobyContainer.HostConfig{
		AutoRemove:  true,
		Mounts:      mounts,
		NetworkMode: networkMode,
		ExtraHosts:  extraHosts,
		DNS:         dns,
		DNSOptions:  dnsOptions,
		DNSSearch:   dnsSearch,
		SecurityOpt: securityOpt,
		Privileged:  kit.FromPtr(hostConfig).Privileged,
	}
}

func (s *Service) GenerateRecoveryKey() (*types.SystemBackupRecoveryKey, error) {
	recoveryKey, err := backupInternal.GenerateRecoveryKey()
	if err != nil {
		return nil, err
	}
	return &types.SystemBackupRecoveryKey{RecoveryKey: recoveryKey}, nil
}

func (s *Service) SetRecoveryKey(ctx context.Context, recoveryKey string) (*types.SystemBackupRecoveryKeyStatus, error) {
	recoveryKey = strings.TrimSpace(recoveryKey)
	if err := backupInternal.ValidateRecoveryKey(recoveryKey); err != nil {
		return nil, err
	}
	lease, err := s.acquireRun(ctx)
	if err != nil {
		return nil, err
	}
	defer lease.Release(ctx)
	previous, err := s.recoveryKeys.Get(ctx, backupInternal.RecoveryKeyConfigID)
	if err != nil {
		if !errors.Is(err, backupInternal.ErrRecoveryKeyNotConfigured) {
			slog.WarnContext(ctx, "could not read the current recovery key; existing backups must already open with the new key", "error", err.Error())
		}
		previous = ""
	}
	if previous == recoveryKey {
		if setErr := s.recoveryKeys.Set(ctx, backupInternal.RecoveryKeyConfigID, recoveryKey); setErr != nil {
			return nil, setErr
		}
		return &types.SystemBackupRecoveryKeyStatus{Configured: true}, nil
	}
	runningVolumeBackupsErr := common.Classify(common.ErrConflict, errors.New("wait for the running volume backups to finish before replacing the recovery key"))
	runningVolumeBackups, countErr := s.db.HasRunningVolumeBackups(ctx)
	if countErr != nil {
		return nil, countErr
	}
	if runningVolumeBackups {
		return nil, runningVolumeBackupsErr
	}
	held, releaseRepository, err := s.repository.HoldLocal(ctx)
	if err != nil {
		return nil, err
	}
	defer releaseRepository()
	undo, err := s.rekeyRepositories(held, previous, recoveryKey)
	if err != nil {
		return nil, err
	}
	rollback := func(cause error) error {
		return errors.Join(cause, undo(context.WithoutCancel(held)))
	}
	runningVolumeBackups, countErr = s.db.HasRunningVolumeBackups(ctx)
	if countErr != nil {
		return nil, rollback(errors.Join(runningVolumeBackupsErr, countErr))
	}
	if runningVolumeBackups {
		return nil, rollback(runningVolumeBackupsErr)
	}
	if setErr := s.recoveryKeys.Set(context.WithoutCancel(held), backupInternal.RecoveryKeyConfigID, recoveryKey); setErr != nil {
		return nil, rollback(setErr)
	}
	return &types.SystemBackupRecoveryKeyStatus{Configured: true}, nil
}

func (s *Service) rekeyRepositories(ctx context.Context, previous, next string) (func(context.Context) error, error) {
	unchanged := func(context.Context) error { return nil }
	systemRuns, err := s.db.HasSystemBackupRuns(ctx)
	if err != nil {
		return nil, err
	}
	volumeRuns, err := s.db.HasVolumeRepositoryBackups(ctx)
	if err != nil {
		return nil, err
	}
	if !systemRuns && !volumeRuns && (previous == "" || !s.dockerService.LocalDockerEnabled()) {
		return unchanged, nil
	}
	undoSystem := unchanged
	if systemRuns || previous != "" {
		dockerClient, clientErr := s.dockerService.GetClient(ctx)
		if clientErr != nil {
			return nil, clientErr
		}
		systemRepositories, listErr := s.repositories(ctx, dockerClient, false)
		if listErr != nil {
			return nil, listErr
		}
		if undoSystem, err = s.engine.RekeyRepositories(ctx, dockerClient, systemRepositories, next, previous); err != nil {
			return nil, err
		}
	}
	if !volumeRuns && previous == "" {
		return undoSystem, nil
	}
	undoVolumes, err := s.repository.Rekey(ctx, previous, next)
	if err != nil {
		return nil, errors.Join(err, undoSystem(context.WithoutCancel(ctx)))
	}
	return func(ctx context.Context) error {
		return errors.Join(undoVolumes(ctx), undoSystem(ctx))
	}, nil
}

func (s *Service) VerifyRecoveryKey(ctx context.Context, supplied string) (*types.SystemBackupRecoveryKeyCheck, error) {
	lease, err := s.acquireRun(ctx)
	if err != nil {
		return nil, err
	}
	defer lease.Release(ctx)
	// Read the saved key under the lease so a concurrent SetRecoveryKey cannot leave it stale.
	key, err := s.recoveryKey(ctx, supplied)
	if err != nil {
		return nil, err
	}
	runningVolumeBackupsErr := common.Classify(common.ErrConflict, errors.New("wait for the running volume backups to finish before verifying the recovery key"))
	runningVolumeBackups, err := s.db.HasRunningVolumeBackups(ctx)
	if err != nil {
		return nil, err
	}
	if runningVolumeBackups {
		return nil, runningVolumeBackupsErr
	}
	held, releaseRepository, err := s.repository.HoldLocal(ctx)
	if err != nil {
		return nil, err
	}
	defer releaseRepository()
	runningVolumeBackups, err = s.db.HasRunningVolumeBackups(held)
	if err != nil {
		return nil, err
	}
	if runningVolumeBackups {
		return nil, runningVolumeBackupsErr
	}
	dockerClient, err := s.dockerService.GetClient(held)
	if err != nil {
		return nil, err
	}
	destinations, err := s.remoteDestinations.ListAllRemoteDestinations(held)
	if err != nil {
		return nil, fmt.Errorf("failed to list remote destinations: %w", err)
	}
	checks := make([]types.BackupRepositoryKeyCheck, 0, 2+2*len(destinations))
	check := func(kind types.BackupRepositoryKind, destination types.RemoteDestination, instanceID string, repository backupInternal.Repository, repositoryErr error) {
		var snapshots []backupInternal.DiscoveredSnapshot
		if repositoryErr == nil {
			snapshots, repositoryErr = s.engine.ListSnapshots(held, dockerClient, repository, key)
		}
		status, message := types.RecoveryKeyCheckValid, ""
		switch {
		case errors.Is(repositoryErr, backupInternal.ErrWrongRepositoryPassword):
			status = types.RecoveryKeyCheckInvalid
		case errors.Is(repositoryErr, backupInternal.ErrRepositoryMissing):
			status = types.RecoveryKeyCheckMissing
		case repositoryErr != nil:
			status, message = types.RecoveryKeyCheckError, repositoryErr.Error()
		}
		checks = append(checks, types.BackupRepositoryKeyCheck{ //exhaustruct:enforce
			Kind:              kind,
			Destination:       kit.Ternary(destination.ID == "", types.SystemBackupDestinationLocal, types.SystemBackupDestinationS3),
			S3DestinationID:   destination.ID,
			S3DestinationName: destination.Name,
			InstanceID:        instanceID,
			Status:            status,
			Error:             message,
			Snapshots:         len(snapshots),
		})
	}
	systemLocal, err := s.localRepository(held, dockerClient, true)
	check(types.BackupRepositoryKindSystem, types.RemoteDestination{}, "", systemLocal, err)
	volumeLocal, err := s.repository.Local(held, dockerClient, backupInternal.LocalRepositoryOptions{ReadOnly: true})
	check(types.BackupRepositoryKindVolumes, types.RemoteDestination{}, "", volumeLocal, err)
	ownInstance := s.settingsService.GetSettingsConfig().InstanceID.Value
	for _, destination := range destinations {
		systemRemote, remoteErr := s.remoteRepository(held, destination.ID)
		check(types.BackupRepositoryKindSystem, destination, "", systemRemote, remoteErr)
		configuration, rootsErr := s.remoteDestinations.Configuration(held, destination.ID)
		var roots []string
		if rootsErr == nil {
			roots, rootsErr = remotestore.ListRepositoryRoots(held, configuration, backupInternal.VolumeRoot)
		}
		if rootsErr != nil {
			check(types.BackupRepositoryKindVolumes, destination, "", backupInternal.Repository{}, fmt.Errorf("failed to list volume backup repositories: %w", rootsErr))
			continue
		}
		roots = slices.DeleteFunc(roots, func(root string) bool { return root == ownInstance })
		for _, root := range slices.Insert(roots, 0, ownInstance) {
			volumeRemote, volumeErr := s.repository.Remote(held, destination.ID, root)
			check(types.BackupRepositoryKindVolumes, destination, kit.Ternary(root == ownInstance, "", root), volumeRemote, volumeErr)
		}
	}
	return &types.SystemBackupRecoveryKeyCheck{Repositories: checks}, nil
}

func (s *Service) ListOptions(ctx context.Context) ([]types.SystemBackupOption, error) {
	options := []types.SystemBackupOption{{
		ID:        environmentInternal.LocalEnvironmentID,
		Name:      s.environments.ResolveEnvironmentName(ctx, environmentInternal.LocalEnvironmentID),
		Available: s.dockerService.LocalDockerEnabled(),
	}}
	known := map[string]struct{}{environmentInternal.LocalEnvironmentID: {}}
	if !s.config.AgentEnabled {
		remotes, err := s.environments.ListActiveRemoteEnvironments(ctx)
		if err != nil {
			return nil, fmt.Errorf("list remote environments for system backups: %w", err)
		}
		for _, remote := range remotes {
			options = append(options, types.SystemBackupOption{
				ID:        remote.ID,
				Name:      environmentInternal.DisplayName(remote.ID, remote.Name),
				Available: true,
			})
			known[remote.ID] = struct{}{}
		}
	}
	policies, err := s.policies.List(ctx, backupInternal.PolicySystem, "")
	if err != nil {
		return nil, err
	}
	for _, policy := range policies {
		for _, envID := range policy.Options.EnvironmentIDs {
			if _, ok := known[envID]; ok {
				continue
			}
			options = append(options, types.SystemBackupOption{
				ID:        envID,
				Name:      s.environments.ResolveEnvironmentName(ctx, envID),
				Available: false,
			})
			known[envID] = struct{}{}
		}
	}
	return options, nil
}

func (s *Service) GetPolicies(ctx context.Context) (*types.SystemBackupPolicyCollection, error) {
	policies, err := s.policies.List(ctx, backupInternal.PolicySystem, "")
	if err != nil {
		return nil, err
	}
	configured, err := s.recoveryKeys.Configured(ctx)
	if err != nil {
		return nil, err
	}
	destinations := s.remoteDestinations.DestinationsByID(ctx)
	decorated := make([]types.SystemBackupPolicy, 0, len(policies))
	for _, policy := range policies {
		lastRun, runErr := s.db.GetLatestPolicyRun(ctx, policy.ID)
		if runErr != nil && !errors.Is(runErr, sql.ErrNoRows) {
			return nil, fmt.Errorf("failed to load latest system backup: %w", runErr)
		}
		decorated = append(decorated, types.SystemBackupPolicy{ //exhaustruct:enforce
			ID:                policy.ID,
			Enabled:           policy.Enabled,
			Schedule:          policy.Schedule,
			RetentionCount:    policy.RetentionCount,
			LocalEnabled:      policy.LocalEnabled,
			S3Enabled:         policy.S3Enabled,
			S3DestinationID:   policy.S3DestinationID,
			S3DestinationName: destinations[policy.S3DestinationID].Name,
			SelectionMode:     cmp.Or(policy.Options.SelectionMode, types.SystemVolumeSelectionAll),
			EnvironmentIDs:    policy.Options.EnvironmentIDs,
			LastRun: func() *types.SystemBackupRun {
				if runErr != nil {
					return nil
				}
				return new(runDTO(lastRun, destinations[kit.FromPtr(lastRun.S3DestinationID)].Name))
			}(),
		})
	}
	return &types.SystemBackupPolicyCollection{
		Policies:           decorated,
		RecoveryKeyStored:  configured,
		LocalDockerEnabled: s.dockerService.LocalDockerEnabled(),
	}, nil
}

func (s *Service) UpdatePolicies(ctx context.Context, updates []types.UpdateSystemBackupPolicy) (*types.SystemBackupPolicyCollection, error) {
	configured, err := s.recoveryKeys.Configured(ctx)
	if err != nil {
		return nil, err
	}
	reconcile := backupInternal.PolicyReconciliation[types.UpdateSystemBackupPolicy]{
		Kind:               backupInternal.PolicySystem,
		Domain:             "system",
		RemoteDestinations: s.remoteDestinations,
		Fields: func(update types.UpdateSystemBackupPolicy) types.UpdateBackupPolicy {
			return update.UpdateBackupPolicy
		},
		Build: func(ctx context.Context, policy *database.BackupPolicy, update types.UpdateSystemBackupPolicy) error {
			selectionMode := cmp.Or(update.SelectionMode, types.SystemVolumeSelectionAll)
			if !selectionMode.Valid() {
				return common.Classify(common.ErrValidation, errors.New("selectionMode must be all, allowlist, or blocklist"))
			}
			normalized, normalizeErr := backupInternal.ValidatePolicyUpdate(ctx, "system", update.UpdateBackupPolicy, s.remoteDestinations)
			if normalizeErr != nil {
				return normalizeErr
			}
			if normalized.Enabled && !configured {
				return errors.New("configure a recovery key before enabling scheduled system backups")
			}
			if normalized.Enabled && !strings.HasPrefix(s.config.DatabaseURL, "file:") && !strings.HasPrefix(s.config.DatabaseURL, "postgres") {
				return errors.New("scheduled system backups require the SQLite or PostgreSQL database provider")
			}
			environmentIDs := kit.Unique(kit.TrimNonEmpty(update.EnvironmentIDs))
			slices.Sort(environmentIDs)
			*policy = database.BackupPolicy{ //exhaustruct:enforce
				ID:              policy.ID,
				CreatedAt:       policy.CreatedAt,
				UpdatedAt:       policy.UpdatedAt,
				SubjectKind:     backupInternal.PolicySystem,
				SubjectID:       "",
				Schedule:        normalized.Schedule,
				S3DestinationID: normalized.S3DestinationID,
				Options: database.BackupPolicyOptions{ //exhaustruct:enforce
					Volumes:         nil,
					SelectionMode:   selectionMode,
					EnvironmentIDs:  kit.Ternary(selectionMode == types.SystemVolumeSelectionAll, nil, environmentIDs),
					ProjectIDs:      nil,
					VolumeSelection: "",
					ProjectVolumes:  nil,
					VolumeNames:     nil,
					IgnoreAnonymous: false,
				},
				RetentionCount: normalized.RetentionCount,
				Enabled:        normalized.Enabled,
				StopContainers: false,
				LocalEnabled:   normalized.LocalEnabled,
				S3Enabled:      normalized.S3Enabled,
			}
			return nil
		},
		Unregister: s.jobs.Unregister,
		Reschedule: s.rescheduleSystemBackupPolicy,
	}
	if runErr := s.policies.Reconcile(ctx, reconcile, updates); runErr != nil {
		return nil, runErr
	}
	return s.GetPolicies(ctx)
}

func (s *Service) runScheduledBackup(ctx context.Context, policyID string) (types.SchedulerOutcome, error) {
	// The policy is read under the admission so a wait never runs stale settings.
	lease, err := s.engine.AwaitRun(ctx, backupInternal.SystemAdmissionScope, backupInternal.SystemAdmissionID)
	if err != nil {
		return types.SchedulerOutcome{}, err
	}
	defer lease.Release(ctx)
	policy, loadErr := s.policies.Get(ctx, backupInternal.PolicySystem, "", policyID)
	if loadErr != nil {
		return types.SchedulerOutcome{}, loadErr
	}
	if policy == nil || !policy.Enabled {
		return types.SchedulerOutcome{Status: types.RunStatusSkipped}, nil
	}
	if !cmp.Or(policy.Options.SelectionMode, types.SystemVolumeSelectionAll).Selects(slices.Contains(policy.Options.EnvironmentIDs, environmentInternal.LocalEnvironmentID)) {
		selected, s3DestinationID, destErr := backupInternal.ResolveDestination(ctx, backupInternal.DestinationRequest{
			Class:              common.ErrValidation,
			RemoteDestinations: s.remoteDestinations,
			Domain:             "system",
			S3DestinationID:    policy.S3DestinationID,
			Default:            backupInternal.DestinationOptions{Local: policy.LocalEnabled, Remote: policy.S3Enabled},
		})
		lease.Release(ctx)
		if destErr != nil {
			return types.SchedulerOutcome{}, destErr
		}
		run := &types.SystemBackupRun{
			ID:              "system-" + uuid.New().String(),
			Destination:     types.SystemBackupDestination(backupInternal.Destination(selected)),
			S3DestinationID: s3DestinationID,
			PolicyID:        policy.ID,
		}
		recoveryData, marshalErr := json.Marshal(systemBackupRecovery{
			BackupID:        run.ID,
			Destination:     run.Destination,
			S3DestinationID: run.S3DestinationID,
			LocalEnabled:    selected.Local,
			S3Enabled:       selected.Remote,
			SkipLocal:       true,
		})
		if marshalErr != nil {
			return types.SchedulerOutcome{}, marshalErr
		}
		if progressErr := jobcontext.Progress(ctx, types.TargetOutcome{
			ResourceType: "system_backup",
			ID:           policy.ID,
			Status:       types.RunStatusRunning,
			RecoveryData: recoveryData,
		}); progressErr != nil {
			return types.SchedulerOutcome{}, progressErr
		}
		summary := s.backUpRemoteEnvironments(ctx, run, "", policy.Options.SelectionMode, policy.Options.EnvironmentIDs)
		slog.InfoContext(ctx, "Scheduled Arcane system backup completed for remote environments", "backupId", run.ID, "policyId", policy.ID, "succeeded", summary.succeeded, "failed", summary.failed)
		return summary.outcome(types.SchedulerOutcome{Message: "Scheduled Arcane system backup created successfully"})
	}
	remoteDisabled, disableErr := s.policies.CheckRemote(ctx, policy, backupInternal.RemoteCheck{
		RemoteDestinations: s.remoteDestinations,
		Settings:           s.settingsService,
		Root:               "arcane-system-recovery",
		Reschedule:         s.rescheduleSystemBackupPolicy,
	})
	if errors.Is(disableErr, backupInternal.ErrRemoteOnlyDisabled) {
		return types.SchedulerOutcome{Status: types.RunStatusNeedsAttention, Message: backupInternal.RemoteDisabledMessage}, nil
	}
	if disableErr != nil {
		return types.SchedulerOutcome{}, disableErr
	}
	current, currentErr := s.policies.Enabled(ctx, policyID)
	if currentErr != nil {
		return types.SchedulerOutcome{}, currentErr
	}
	if current == nil {
		return types.SchedulerOutcome{Status: types.RunStatusSkipped}, nil
	}
	run, runErr := func() (*types.SystemBackupRun, error) {
		prepared, prepareErr := s.prepareBackup(ctx, types.SystemBackupTriggerScheduled, types.CreateSystemBackupRequest{PolicyID: policy.ID}, policy)
		if prepareErr != nil {
			return nil, prepareErr
		}
		return s.executeBackup(ctx, prepared)
	}()
	lease.Release(ctx)
	if runErr != nil {
		slog.ErrorContext(ctx, "Scheduled Arcane system backup failed", "policyId", policy.ID, "error", runErr)
		if policy.RetentionCount > 0 {
			if retentionErr := s.applyRetention(ctx, policy); retentionErr != nil {
				slog.ErrorContext(ctx, "System backup retention failed", "policyId", policy.ID, "error", retentionErr)
				return types.SchedulerOutcome{}, errors.Join(runErr, retentionErr)
			}
		}
		return types.SchedulerOutcome{}, runErr
	}
	summary := s.backUpRemoteEnvironments(ctx, run, "", policy.Options.SelectionMode, policy.Options.EnvironmentIDs)
	if policy.RetentionCount > 0 {
		if retentionErr := s.applyRetention(ctx, policy); retentionErr != nil {
			slog.ErrorContext(ctx, "System backup retention failed", "policyId", policy.ID, "error", retentionErr)
			return types.SchedulerOutcome{Status: types.RunStatusPartial, Message: "Backup completed but retention failed", Targets: summary.failures}, retentionErr
		}
	}
	slog.InfoContext(ctx, "Scheduled Arcane system backup completed", "backupId", run.ID, "policyId", policy.ID)
	if remoteDisabled {
		return types.SchedulerOutcome{Status: types.RunStatusPartial, Message: backupInternal.RemoteDisabledMessage, Targets: summary.failures}, nil
	}
	return summary.outcome(types.SchedulerOutcome{Status: types.RunStatusSucceeded, Message: "Scheduled Arcane system backup created successfully"})
}

func (s *Service) resumeScheduledBackup(ctx context.Context, previous types.SchedulerRun, policyID string) (types.SchedulerOutcome, error) {
	var interrupted systemBackupRecovery
	if index := slices.IndexFunc(previous.Outcome.Targets, func(target types.TargetOutcome) bool {
		return target.ID == policyID && len(target.RecoveryData) > 0
	}); index >= 0 {
		if decodeErr := json.Unmarshal(previous.Outcome.Targets[index].RecoveryData, &interrupted); decodeErr != nil {
			return types.SchedulerOutcome{}, decodeErr
		}
		if interrupted.SkipLocal {
			current, policyErr := s.policies.Get(ctx, backupInternal.PolicySystem, "", policyID)
			if policyErr != nil {
				return types.SchedulerOutcome{}, policyErr
			}
			var mode types.SystemVolumeSelectionMode
			var environmentIDs []string
			if current != nil {
				mode, environmentIDs = current.Options.SelectionMode, current.Options.EnvironmentIDs
			}
			summary := s.backUpRemoteEnvironments(ctx, &types.SystemBackupRun{
				ID:              interrupted.BackupID,
				Destination:     interrupted.Destination,
				S3DestinationID: interrupted.S3DestinationID,
				PolicyID:        policyID,
			}, "", mode, environmentIDs)
			return summary.outcome(types.SchedulerOutcome{Message: "Scheduled Arcane system backup created successfully"})
		}
	}
	outcome, err := s.reconcileBackup(ctx, previous, policyID, "", func(ctx context.Context) (*runs.Lease, error) {
		return s.engine.AwaitRun(ctx, backupInternal.SystemAdmissionScope, backupInternal.SystemAdmissionID)
	})
	err = backupInternal.SettleFailure(ctx, err, func(ctx context.Context, message string) error {
		return s.failRun(ctx, interrupted.BackupID, message)
	})
	if err == nil && outcome.Status != types.RunStatusSucceeded {
		return outcome, nil
	}
	current, policyErr := s.policies.Get(ctx, backupInternal.PolicySystem, "", policyID)
	if policyErr != nil {
		return outcome, errors.Join(err, policyErr)
	}
	if err != nil {
		if current != nil && current.RetentionCount > 0 {
			if applyRetentionErr := s.applyRetention(ctx, current); applyRetentionErr != nil {
				return outcome, errors.Join(err, applyRetentionErr)
			}
		}
		return outcome, err
	}
	var summary remoteBackupSummary
	index := slices.IndexFunc(previous.Outcome.Targets, func(target types.TargetOutcome) bool {
		return target.ID == policyID && len(target.RecoveryData) > 0
	})
	if index >= 0 {
		var checkpoint systemBackupRecovery
		if decodeErr := json.Unmarshal(previous.Outcome.Targets[index].RecoveryData, &checkpoint); decodeErr != nil {
			return outcome, decodeErr
		}
		run, runErr := s.loadRun(ctx, checkpoint.BackupID)
		if runErr != nil {
			return outcome, runErr
		}
		var mode types.SystemVolumeSelectionMode
		var environmentIDs []string
		if current != nil {
			mode, environmentIDs = current.Options.SelectionMode, current.Options.EnvironmentIDs
		}
		summary = s.backUpRemoteEnvironments(ctx, run, "", mode, environmentIDs)
	}
	outcome = types.SchedulerOutcome{
		Status:     outcome.Status,
		Message:    outcome.Message,
		ActivityID: outcome.ActivityID,
		Targets: slices.DeleteFunc(slices.Clone(outcome.Targets), func(target types.TargetOutcome) bool {
			return target.ResourceType == "environment"
		}),
		Steps: outcome.Steps,
	}
	if current != nil && current.RetentionCount > 0 {
		if applyRetentionErr := s.applyRetention(ctx, current); applyRetentionErr != nil {
			return types.SchedulerOutcome{
				Status:     types.RunStatusPartial,
				Message:    outcome.Message,
				ActivityID: outcome.ActivityID,
				Targets:    slices.Concat(outcome.Targets, summary.failures),
				Steps:      outcome.Steps,
			}, applyRetentionErr
		}
	}
	return summary.outcome(outcome)
}

func (s *Service) rescheduleSystemBackupPolicy(ctx context.Context, policy *database.BackupPolicy) {
	if s.config.AgentEnabled {
		return
	}
	if !policy.Enabled {
		s.jobs.Unregister(ctx, policy.ID)
		return
	}
	policyID := policy.ID
	s.jobs.Add(ctx, &flow.Job{
		Engine:   s.flow,
		Workflow: s.policyWorkflow,
		JobName:  s.jobs.JobName(policyID),
		Payload:  policyID,
		Activity: activity.StartRequest{
			ResourceID: new(policyID),
			Metadata: database.JSON{
				"action":          "scheduled_system_backup",
				"policyId":        policyID,
				"schedule":        policy.Schedule,
				"retentionCount":  policy.RetentionCount,
				"localEnabled":    policy.LocalEnabled,
				"s3Enabled":       policy.S3Enabled,
				"s3DestinationId": policy.S3DestinationID,
			},
		},
		ScheduleFn: s.policies.Schedule(policyID, policy.Schedule),
		// Manager backups need the manager's Docker; remote-only policies can run without it.
		ShouldRunFn: func(context.Context) bool {
			return s.dockerService.LocalDockerEnabled() ||
				!cmp.Or(policy.Options.SelectionMode, types.SystemVolumeSelectionAll).Selects(slices.Contains(policy.Options.EnvironmentIDs, environmentInternal.LocalEnvironmentID))
		},
		FallbackFn: func(ctx context.Context, previous types.SchedulerRun) (types.SchedulerOutcome, error) {
			return s.resumeScheduledBackup(ctx, previous, policyID)
		},
	})
}

func (s *Service) RegisterBackupJobOnStartup(ctx context.Context) {
	policies, err := s.policies.List(ctx, backupInternal.PolicySystem, "")
	if err != nil {
		slog.ErrorContext(ctx, "Failed to load Arcane system backup policies", "error", err)
		return
	}
	for i := range policies {
		s.rescheduleSystemBackupPolicy(ctx, &policies[i])
	}
	volumePolicyCount := s.volumes.RegisterJobsOnStartup(ctx)
	slog.InfoContext(ctx, "Registered backup schedules", "systemPolicies", len(policies), "volumePolicies", volumePolicyCount)
}

func (s *Service) applyRetention(ctx context.Context, policy *database.BackupPolicy) error {
	expired, err := backupInternal.ExpiredRunIDs(ctx, s.db, "system_backup_runs", policy.ID, policy.RetentionCount)
	if err != nil || len(expired) == 0 {
		return err
	}
	lease, err := s.engine.AwaitRun(ctx, backupInternal.SystemAdmissionScope, backupInternal.SystemAdmissionID)
	if err != nil {
		return err
	}
	defer lease.Release(ctx)
	current, err := s.policies.Get(ctx, backupInternal.PolicySystem, "", policy.ID)
	if err != nil || current == nil || current.RetentionCount <= 0 {
		return err
	}
	if expired, err = backupInternal.ExpiredRunIDs(ctx, s.db, "system_backup_runs", current.ID, current.RetentionCount); err != nil || len(expired) == 0 {
		return err
	}
	expiredRuns, err := s.runsByID(ctx, expired)
	if err != nil {
		return err
	}
	return s.deleteRuns(ctx, expiredRuns, "", current.S3Enabled)
}

// pruneUnmanagedRuns keeps runs while no recovery key can forget their snapshots.
func (s *Service) pruneUnmanagedRuns(ctx context.Context) error {
	days := s.settingsService.GetIntSetting(ctx, "unmanagedBackupRetentionDays")
	if days <= 0 {
		return nil
	}
	if configured, err := s.recoveryKeys.Configured(ctx); err != nil || !configured {
		return err
	}
	orphaned, err := s.db.ListSystemRunsWithoutPolicy(ctx)
	if err != nil {
		return fmt.Errorf("failed to load orphaned system backups: %w", err)
	}
	expired, err := backupInternal.ExpiredUnmanagedRunIDs(ctx, s.db, "system_backup_runs", orphaned, types.UnmanagedBackupSweep{
		Now:       time.Now(),
		Retention: time.Duration(days) * 24 * time.Hour,
	})
	if err != nil || len(expired) == 0 {
		return err
	}
	lease, err := s.acquireRun(ctx)
	if errors.Is(err, ErrSystemBackupAlreadyRunning) {
		slog.InfoContext(ctx, "Skipping unmanaged system backup cleanup while a system backup runs")
		return nil
	}
	if err != nil {
		return err
	}
	defer lease.Release(ctx)
	expiredRuns, err := s.runsByID(ctx, expired)
	if err != nil {
		return err
	}
	slog.InfoContext(ctx, "Pruning unmanaged system backups", "expired", len(expiredRuns))
	return s.deleteRuns(ctx, expiredRuns, "", true)
}

func (s *Service) StartBackup(ctx context.Context, user types.Actor, request types.CreateSystemBackupRequest) (*types.SystemBackupRun, error) {
	requester := backupInternal.NewRequester(ctx, user, "0", authz.PermSystemBackupsCreate)
	if err := s.engine.Authorize(ctx, requester); err != nil {
		return nil, err
	}
	selectionMode, environmentIDs, err := s.resolveRequestScope(ctx, request)
	if err != nil {
		return nil, err
	}
	includeLocal := s.config.AgentEnabled || cmp.Or(selectionMode, types.SystemVolumeSelectionAll).Selects(slices.Contains(environmentIDs, environmentInternal.LocalEnvironmentID))
	// Reject before a run is saved; manager backups need the manager's Docker even for S3-only backups.
	if includeLocal && !s.dockerService.LocalDockerEnabled() {
		return nil, common.ErrLocalDockerDisabled
	}
	if s.config.AgentEnabled && request.ID != "" {
		if _, parseErr := uuid.Parse(strings.TrimPrefix(request.ID, "system-")); parseErr != nil {
			return nil, common.Classify(common.ErrValidation, errors.New("invalid system backup id"))
		}
		s.managerStarts.Lock()
		defer s.managerStarts.Unlock()
		standalone, listErr := s.flow.Standalone(ctx)
		if listErr != nil {
			return nil, listErr
		}
		accepted, lookupErr := s.runsByID(ctx, []string{request.ID})
		if lookupErr != nil {
			return nil, lookupErr
		}
		if len(accepted) > 0 {
			if accepted[0].Status == types.SystemBackupStatusSucceeded || slices.ContainsFunc(standalone, func(run types.SchedulerRun) bool {
				return run.JobID == s.backupWorkflow.Francis().Name() && backupInternal.AcceptedBackupID(run) == request.ID
			}) {
				return accepted[0], nil
			}
			if accepted[0].Status == types.SystemBackupStatusRunning {
				return nil, errors.Join(errors.New("system backup was not started"), s.failRun(ctx, request.ID, "Backup did not run"))
			}
			return nil, fmt.Errorf("system backup failed: %s", accepted[0].Error)
		}
	}
	if s.config.AgentEnabled && request.RecoveryKey != "" {
		if _, adoptErr := s.SetRecoveryKey(ctx, request.RecoveryKey); adoptErr != nil {
			return nil, adoptErr
		}
	}
	lease, err := s.acquireRun(ctx)
	if err != nil {
		return nil, err
	}
	var run *types.SystemBackupRun
	var recoveryKey string
	var checkpoint systemBackupRecovery
	if includeLocal {
		prepared, prepareErr := s.prepareBackup(ctx, kit.Ternary(s.config.AgentEnabled, types.SystemBackupTriggerManager, types.SystemBackupTriggerManual), request, nil)
		if prepareErr != nil {
			lease.Release(ctx)
			return nil, prepareErr
		}
		run, recoveryKey, checkpoint = prepared.run, prepared.recoveryKey, prepared.checkpoint
	} else {
		var prepareErr error
		run, recoveryKey, checkpoint, prepareErr = s.prepareRemoteOnlyBackup(ctx, request)
		if prepareErr != nil {
			lease.Release(ctx)
			return nil, prepareErr
		}
	}
	release := s.engine.Hold(backupInternal.SystemAdmissionScope, backupInternal.SystemAdmissionID, run.ID, lease)
	// An entered key is held encrypted, outside the workflow payload, so a restart can still resume the backup.
	if request.RecoveryKey != "" {
		if holdErr := s.recoveryKeys.Set(ctx, backupInternal.RunKeyPrefix+run.ID, recoveryKey); holdErr != nil {
			release(ctx)
			if includeLocal {
				return nil, errors.Join(holdErr, s.failRun(context.WithoutCancel(ctx), run.ID, holdErr.Error()))
			}
			return nil, holdErr
		}
	}
	activityID, err := s.flow.Submit(ctx, s.backupWorkflow, manualBackupInput{
		Checkpoint:      checkpoint,
		Requester:       requester,
		SelectionMode:   selectionMode,
		EnvironmentIDs:  environmentIDs,
		Destination:     run.Destination,
		S3DestinationID: run.S3DestinationID,
		SkipLocal:       !includeLocal,
	}, activity.StartRequest{
		ResourceID:    new("arcane"),
		StartedBy:     &user,
		Step:          "Creating system backup",
		LatestMessage: "Creating Arcane system backup",
		Metadata: database.JSON{
			"action":          "create_system_backup",
			"backupId":        run.ID,
			"destination":     run.Destination,
			"s3DestinationId": run.S3DestinationID,
			"policyId":        run.PolicyID,
		},
	}, backupInternal.AcceptedTarget(run.ID))
	if err != nil {
		release(ctx)
		if includeLocal {
			return nil, errors.Join(err, s.recoveryKeys.Delete(context.WithoutCancel(ctx), backupInternal.RunKeyPrefix+run.ID), s.failRun(context.WithoutCancel(ctx), run.ID, err.Error()))
		}
		return nil, errors.Join(err, s.recoveryKeys.Delete(context.WithoutCancel(ctx), backupInternal.RunKeyPrefix+run.ID))
	}
	// A backup canceled before its task runs never takes the parked lease or uses the held key.
	go func() {
		background := context.WithoutCancel(ctx)
		s.watchBackup(background, run.ID, activityID)
		release(background)
	}()
	return &types.SystemBackupRun{ //exhaustruct:enforce
		RemoteAvailable:   run.RemoteAvailable,
		ActivityID:        activityID,
		ID:                run.ID,
		Size:              run.Size,
		CreatedAt:         run.CreatedAt,
		Status:            run.Status,
		Trigger:           run.Trigger,
		Destination:       run.Destination,
		LocalSnapshotID:   run.LocalSnapshotID,
		RemoteSnapshotID:  run.RemoteSnapshotID,
		S3DestinationID:   run.S3DestinationID,
		S3DestinationName: run.S3DestinationName,
		PolicyID:          run.PolicyID,
		Error:             run.Error,
	}, nil
}

func (s *Service) resolveRequestScope(ctx context.Context, request types.CreateSystemBackupRequest) (types.SystemVolumeSelectionMode, []string, error) {
	if s.config.AgentEnabled {
		return types.SystemVolumeSelectionAll, nil, nil
	}
	if request.PolicyID != "" {
		policy, err := s.policies.Get(ctx, backupInternal.PolicySystem, "", request.PolicyID)
		if err != nil {
			return "", nil, err
		}
		if policy == nil {
			return "", nil, common.Classify(common.ErrNotFound, errors.New("system backup policy not found"))
		}
		return cmp.Or(policy.Options.SelectionMode, types.SystemVolumeSelectionAll), policy.Options.EnvironmentIDs, nil
	}
	mode := cmp.Or(request.SelectionMode, types.SystemVolumeSelectionAll)
	if !mode.Valid() {
		return "", nil, common.Classify(common.ErrValidation, errors.New("selectionMode must be all, allowlist, or blocklist"))
	}
	ids := kit.Unique(kit.TrimNonEmpty(request.EnvironmentIDs))
	slices.Sort(ids)
	return mode, kit.Ternary(mode == types.SystemVolumeSelectionAll, nil, ids), nil
}

func (s *Service) prepareRemoteOnlyBackup(ctx context.Context, request types.CreateSystemBackupRequest) (*types.SystemBackupRun, string, systemBackupRecovery, error) {
	recoveryKey, err := s.recoveryKey(ctx, request.RecoveryKey)
	if err != nil {
		return nil, "", systemBackupRecovery{}, err
	}
	defaults, s3DestinationID, destination := backupInternal.DestinationOptions{Local: true, Remote: false}, request.S3DestinationID, request.Destination
	if request.PolicyID != "" {
		policy, policyErr := s.policies.Get(ctx, backupInternal.PolicySystem, "", request.PolicyID)
		if policyErr != nil {
			return nil, "", systemBackupRecovery{}, policyErr
		}
		if policy == nil {
			return nil, "", systemBackupRecovery{}, common.Classify(common.ErrNotFound, errors.New("system backup policy not found"))
		}
		defaults, s3DestinationID, destination = backupInternal.DestinationOptions{Local: policy.LocalEnabled, Remote: policy.S3Enabled}, policy.S3DestinationID, ""
	}
	selected, s3DestinationID, err := backupInternal.ResolveDestination(ctx, backupInternal.DestinationRequest{
		Class:              common.ErrValidation,
		RemoteDestinations: s.remoteDestinations,
		Domain:             "system",
		Destination:        string(destination),
		S3DestinationID:    s3DestinationID,
		Default:            defaults,
	})
	if err != nil {
		return nil, "", systemBackupRecovery{}, err
	}
	run := &types.SystemBackupRun{
		ID:              "system-" + uuid.New().String(),
		CreatedAt:       time.Now().UTC(),
		Status:          types.SystemBackupStatusRunning,
		Trigger:         types.SystemBackupTriggerManual,
		Destination:     types.SystemBackupDestination(backupInternal.Destination(selected)),
		S3DestinationID: s3DestinationID,
		PolicyID:        request.PolicyID,
	}
	checkpoint := systemBackupRecovery{
		BackupID:     run.ID,
		LocalEnabled: selected.Local,
		S3Enabled:    selected.Remote,
	}
	return run, recoveryKey, checkpoint, nil
}

func (s *Service) WatchAcceptedBackups(ctx context.Context) error {
	standalone, err := s.flow.Standalone(ctx)
	if err != nil {
		return err
	}
	for _, run := range standalone {
		if backupID := backupInternal.AcceptedBackupID(run); backupID != "" && run.JobID == s.backupWorkflow.Francis().Name() {
			go s.watchBackup(context.WithoutCancel(ctx), backupID, run.ID)
		}
	}
	return nil
}

func (s *Service) watchBackup(ctx context.Context, runID, instanceID string) {
	outcome, err := s.flow.Wait(ctx, s.backupWorkflow, instanceID)
	if err != nil {
		return
	}
	if releaseErr := s.recoveryKeys.Delete(ctx, backupInternal.RunKeyPrefix+runID); releaseErr != nil {
		slog.WarnContext(ctx, "Failed to release system backup recovery key", "runId", runID, "error", releaseErr)
	}
	if outcome.Status == types.RunStatusSucceeded {
		return
	}
	if failErr := s.failRun(ctx, runID, cmp.Or(outcome.Message, "Backup did not run")); failErr != nil {
		slog.WarnContext(ctx, "Failed to close a system backup whose workflow ended early", "runId", runID, "error", failErr)
	}
}

func (s *Service) saveRun(ctx context.Context, run *types.SystemBackupRun) error {
	return s.db.SaveSystemBackupRun(ctx, database.SaveSystemBackupRunParams{ //exhaustruct:enforce
		Size:             run.Size,
		Status:           run.Status,
		Destination:      string(run.Destination),
		LocalSnapshotID:  &run.LocalSnapshotID,
		RemoteSnapshotID: &run.RemoteSnapshotID,
		S3DestinationID:  &run.S3DestinationID,
		Error:            &run.Error,
		UpdatedAt:        new(time.Now().UTC()),
		ID:               run.ID,
	})
}

func (s *Service) failRun(ctx context.Context, runID, message string) error {
	return s.db.FailSystemBackupRun(ctx, database.FailSystemBackupRunParams{ //exhaustruct:enforce
		Error:     &message,
		UpdatedAt: new(time.Now().UTC()),
		ID:        runID,
	})
}

func (s *Service) loadRun(ctx context.Context, id string) (*types.SystemBackupRun, error) {
	run, err := s.db.GetSystemBackupRun(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, common.Classify(common.ErrNotFound, errors.New("system backup not found"))
	}
	if err != nil {
		return nil, err
	}
	return new(runDTO(run, "")), nil
}

func (s *Service) runsByID(ctx context.Context, ids []string) ([]*types.SystemBackupRun, error) {
	records, err := s.db.ListSystemBackupRunsByID(ctx, ids)
	if err != nil {
		return nil, err
	}
	result := make([]*types.SystemBackupRun, len(records))
	for i, record := range records {
		result[i] = new(runDTO(record, ""))
	}
	return result, nil
}

func runDTO(run database.SystemBackupRun, destinationName string) types.SystemBackupRun {
	return types.SystemBackupRun{ //exhaustruct:enforce
		RemoteAvailable:   nil,
		ActivityID:        "",
		ID:                run.ID,
		Size:              run.Size,
		CreatedAt:         run.CreatedAt,
		Status:            run.Status,
		Trigger:           run.Trigger,
		Destination:       types.SystemBackupDestination(run.Destination),
		LocalSnapshotID:   kit.FromPtr(run.LocalSnapshotID),
		RemoteSnapshotID:  kit.FromPtr(run.RemoteSnapshotID),
		S3DestinationID:   kit.FromPtr(run.S3DestinationID),
		S3DestinationName: destinationName,
		PolicyID:          kit.FromPtr(run.PolicyID),
		Error:             kit.FromPtr(run.Error),
	}
}

func runParams(run *types.SystemBackupRun) database.CreateSystemBackupRunParams {
	return database.CreateSystemBackupRunParams{ //exhaustruct:enforce
		ID:               run.ID,
		Size:             run.Size,
		CreatedAt:        run.CreatedAt.UTC(),
		UpdatedAt:        new(time.Now().UTC()),
		Status:           run.Status,
		Trigger:          run.Trigger,
		Destination:      string(run.Destination),
		LocalSnapshotID:  &run.LocalSnapshotID,
		RemoteSnapshotID: &run.RemoteSnapshotID,
		S3DestinationID:  &run.S3DestinationID,
		PolicyID:         &run.PolicyID,
		Error:            &run.Error,
	}
}

// reconcileBackup finishes an interrupted backup; acquire returns a nil lease when the admission is busy.
func (s *Service) reconcileBackup(
	ctx context.Context, previous types.SchedulerRun, targetID, suppliedKey string, acquire func(context.Context) (*runs.Lease, error),
) (types.SchedulerOutcome, error) {
	outcome := jobcontext.ConfirmedTarget(previous, targetID)
	index := slices.IndexFunc(previous.Outcome.Targets, func(target types.TargetOutcome) bool {
		return target.ID == targetID && len(target.RecoveryData) > 0
	})
	if outcome.Status == types.RunStatusSucceeded || index < 0 {
		return outcome, nil
	}
	target := previous.Outcome.Targets[index]
	var checkpoint systemBackupRecovery
	if err := json.Unmarshal(target.RecoveryData, &checkpoint); err != nil {
		return outcome, err
	}
	confirm := func() (types.SchedulerOutcome, error) {
		confirmed := types.TargetOutcome{ //exhaustruct:enforce
			RecoveryData: target.RecoveryData,
			ResourceType: target.ResourceType,
			ID:           target.ID,
			Status:       types.RunStatusSucceeded,
			Message:      target.Message,
			ActivityID:   target.ActivityID,
		}
		if progressErr := jobcontext.Progress(ctx, confirmed); progressErr != nil {
			return outcome, progressErr
		}
		return types.SchedulerOutcome{
			Status:  types.RunStatusSucceeded,
			Targets: []types.TargetOutcome{confirmed},
		}, nil
	}
	run, err := s.loadRun(ctx, checkpoint.BackupID)
	if err != nil {
		return outcome, err
	}
	if run.Status == types.SystemBackupStatusSucceeded {
		return confirm()
	}
	lease, err := acquire(ctx)
	if err != nil || lease == nil {
		return outcome, err
	}
	defer lease.Release(ctx)
	defer s.remoteDestinations.Hold(run.S3DestinationID)()
	dockerClient, err := s.dockerService.GetClient(ctx)
	if err != nil {
		return outcome, err
	}
	key, err := s.recoveryKey(ctx, suppliedKey)
	if err != nil {
		return outcome, err
	}
	staged, local, remote, err := s.observeBackupSnapshots(ctx, dockerClient, previous, run, checkpoint, key)
	if err != nil {
		return outcome, err
	}
	if checkpoint.LocalEnabled && staged.ID == "" && run.RemoteSnapshotID != "" {
		if staged, err = s.engine.Replicate(ctx, dockerClient, remote, run.RemoteSnapshotID, local, key, "arcane-system-recovery", backupInternal.RunSnapshotTag(run.ID)); err != nil {
			return outcome, err
		}
	}
	if staged.ID == "" && run.RemoteSnapshotID == "" {
		// Nothing survived the interruption, so the backup runs again.
		if _, err = s.executeBackup(ctx, &preparedSystemBackup{
			run:         run,
			recoveryKey: key,
			checkpoint:  checkpoint,
		}); err != nil {
			return outcome, err
		}
		return confirm()
	}
	// A missing remote snapshot implies a staged one; the rerun above handled neither surviving.
	remoteSnapshotID := run.RemoteSnapshotID
	if checkpoint.S3Enabled && run.RemoteSnapshotID == "" {
		snapshot, replicateErr := s.engine.Replicate(ctx, dockerClient, local, staged.ID, remote, key, "arcane-system-recovery", backupInternal.RunSnapshotTag(run.ID))
		if replicateErr != nil {
			return outcome, replicateErr
		}
		remoteSnapshotID = snapshot.ID
	}
	if !checkpoint.LocalEnabled && staged.ID != "" {
		if forgetErr := s.engine.ForgetSnapshots(ctx, dockerClient, local, key, []string{staged.ID}); forgetErr != nil {
			return outcome, forgetErr
		}
	}
	*run = types.SystemBackupRun{ //exhaustruct:enforce
		RemoteAvailable:   run.RemoteAvailable,
		ActivityID:        run.ActivityID,
		ID:                run.ID,
		Size:              kit.Ternary(checkpoint.LocalEnabled, staged.Size, run.Size),
		CreatedAt:         run.CreatedAt,
		Status:            types.SystemBackupStatusSucceeded,
		Trigger:           run.Trigger,
		Destination:       run.Destination,
		LocalSnapshotID:   kit.Ternary(checkpoint.LocalEnabled, staged.ID, run.LocalSnapshotID),
		RemoteSnapshotID:  remoteSnapshotID,
		S3DestinationID:   run.S3DestinationID,
		S3DestinationName: run.S3DestinationName,
		PolicyID:          run.PolicyID,
		Error:             "",
	}
	if saveErr := s.saveRun(ctx, run); saveErr != nil {
		return outcome, saveErr
	}
	return confirm()
}

func (s *Service) observeBackupSnapshots(
	ctx context.Context, dockerClient *mobyClient.Client, previous types.SchedulerRun, run *types.SystemBackupRun, checkpoint systemBackupRecovery, key string,
) (backupInternal.Snapshot, backupInternal.Repository, backupInternal.Repository, error) {
	var staged backupInternal.Snapshot
	var local, remote backupInternal.Repository
	targets := previous.Outcome.Targets
	stageIndex := slices.IndexFunc(targets, func(target types.TargetOutcome) bool { return target.ID == run.ID+":stage" })
	stageID := run.LocalSnapshotID
	if stageIndex >= 0 && stageID == "" && targets[stageIndex].Status == types.RunStatusSucceeded {
		stageID = targets[stageIndex].Message
	}
	remoteAttempted := slices.ContainsFunc(targets, func(target types.TargetOutcome) bool { return target.ID == run.ID+":remote" })
	findStaged := func() error {
		repository, err := s.localRepository(ctx, dockerClient, false)
		if err != nil {
			return err
		}
		local = repository
		if stageIndex < 0 && stageID == "" {
			return nil
		}
		snapshot, found, err := s.engine.FindRunSnapshot(ctx, dockerClient, local, key, run.ID, stageID)
		if found {
			staged = snapshot
		}
		return err
	}
	if checkpoint.LocalEnabled {
		if err := findStaged(); err != nil {
			return staged, local, remote, err
		}
		if staged.ID != "" && run.LocalSnapshotID != staged.ID {
			*run = types.SystemBackupRun{ //exhaustruct:enforce
				RemoteAvailable:   run.RemoteAvailable,
				ActivityID:        run.ActivityID,
				ID:                run.ID,
				Size:              staged.Size,
				CreatedAt:         run.CreatedAt,
				Status:            run.Status,
				Trigger:           run.Trigger,
				Destination:       run.Destination,
				LocalSnapshotID:   staged.ID,
				RemoteSnapshotID:  run.RemoteSnapshotID,
				S3DestinationID:   run.S3DestinationID,
				S3DestinationName: run.S3DestinationName,
				PolicyID:          run.PolicyID,
				Error:             run.Error,
			}
			if err := s.saveRun(ctx, run); err != nil {
				return staged, local, remote, err
			}
		}
	}
	if !checkpoint.S3Enabled {
		return staged, local, remote, nil
	}
	remote, err := s.remoteRepository(ctx, run.S3DestinationID)
	if err != nil {
		return staged, local, remote, err
	}
	if (stageIndex >= 0 && staged.ID == "") || remoteAttempted || run.RemoteSnapshotID != "" {
		snapshot, found, findErr := s.engine.FindRunSnapshot(ctx, dockerClient, remote, key, run.ID, run.RemoteSnapshotID)
		if findErr != nil {
			return staged, local, remote, findErr
		}
		if found {
			*run = types.SystemBackupRun{ //exhaustruct:enforce
				RemoteAvailable:   run.RemoteAvailable,
				ActivityID:        run.ActivityID,
				ID:                run.ID,
				Size:              cmp.Or(run.Size, snapshot.Size),
				CreatedAt:         run.CreatedAt,
				Status:            run.Status,
				Trigger:           run.Trigger,
				Destination:       run.Destination,
				LocalSnapshotID:   run.LocalSnapshotID,
				RemoteSnapshotID:  snapshot.ID,
				S3DestinationID:   run.S3DestinationID,
				S3DestinationName: run.S3DestinationName,
				PolicyID:          run.PolicyID,
				Error:             run.Error,
			}
		}
	}
	// S3-only runs snapshot straight to S3, so only runs from older versions left a local staged snapshot to recover,
	// including one tagged before its stage success was recorded.
	if !checkpoint.LocalEnabled && (remoteAttempted || ((stageIndex >= 0 || stageID != "") && run.RemoteSnapshotID == "")) {
		if err = findStaged(); err != nil {
			slog.WarnContext(ctx, "failed to find staged system recovery snapshot", "backupId", run.ID, "error", err)
		}
	}
	return staged, local, remote, nil
}

func (s *Service) runManualBackup(ctx context.Context, t flow.Task) (_ any, err error) {
	var input manualBackupInput
	if decodeErr := t.Payload(&input); decodeErr != nil {
		return nil, decodeErr
	}
	runID := input.Checkpoint.BackupID
	defer func() {
		// Shutdown leaves the run, and any key held for it, to the redelivered task.
		if ctx.Err() != nil {
			return
		}
		if err != nil && !input.SkipLocal {
			err = errors.Join(err, s.failRun(ctx, runID, err.Error()))
		}
		err = errors.Join(err, s.recoveryKeys.Delete(ctx, backupInternal.RunKeyPrefix+runID))
	}()
	previous, _ := jobcontext.Run(ctx)
	resuming := !input.SkipLocal && slices.ContainsFunc(previous.Outcome.Targets, func(target types.TargetOutcome) bool {
		return target.ID == runID && len(target.RecoveryData) > 0
	})
	if !resuming {
		lease, admitted, acquireErr := s.engine.AcquireRun(ctx, backupInternal.SystemAdmissionScope, backupInternal.SystemAdmissionID, runID)
		if acquireErr != nil {
			return nil, acquireErr
		}
		if !admitted {
			return nil, ErrSystemBackupAlreadyRunning
		}
		defer lease.Release(ctx)
	}
	if authorizeErr := s.engine.Authorize(ctx, input.Requester); authorizeErr != nil {
		return nil, authorizeErr
	}
	succeeded := types.SchedulerOutcome{Status: types.RunStatusSucceeded, Message: "Arcane system backup created successfully"}
	supplied, err := s.recoveryKeys.Get(ctx, backupInternal.RunKeyPrefix+runID)
	if err != nil && !errors.Is(err, backupInternal.ErrRecoveryKeyNotConfigured) {
		return nil, err
	}
	key, err := s.recoveryKey(ctx, supplied)
	if err != nil {
		return nil, err
	}
	if input.SkipLocal {
		summary := s.backUpRemoteEnvironments(ctx, &types.SystemBackupRun{
			ID:              runID,
			Destination:     input.Destination,
			S3DestinationID: input.S3DestinationID,
		}, key, input.SelectionMode, input.EnvironmentIDs)
		return summary.outcome(types.SchedulerOutcome{Message: "Arcane system backup created successfully"})
	}
	run, err := s.loadRun(ctx, runID)
	if err != nil {
		return nil, err
	}
	if run.Status == types.SystemBackupStatusSucceeded {
		summary := s.backUpRemoteEnvironments(ctx, run, key, input.SelectionMode, input.EnvironmentIDs)
		return summary.outcome(succeeded)
	}
	if resuming {
		// Manual runs fail fast: a newer manual start may park the admission behind this task.
		outcome, reconcileErr := s.reconcileBackup(ctx, previous, runID, key, func(ctx context.Context) (*runs.Lease, error) {
			lease, _, acquireErr := s.engine.TryAcquireRun(ctx, backupInternal.SystemAdmissionScope, backupInternal.SystemAdmissionID)
			return lease, acquireErr
		})
		if reconcileErr != nil {
			return nil, reconcileErr
		}
		if outcome.Status != types.RunStatusSucceeded {
			return nil, errors.New(outcome.Message)
		}
		summary := s.backUpRemoteEnvironments(ctx, run, key, input.SelectionMode, input.EnvironmentIDs)
		return summary.outcome(succeeded)
	}
	checkpoint, err := json.Marshal(input.Checkpoint)
	if err != nil {
		return nil, err
	}
	if progressErr := jobcontext.Progress(ctx, types.TargetOutcome{
		ResourceType: "system_backup",
		ID:           runID,
		Status:       types.RunStatusRunning,
		RecoveryData: checkpoint,
		ActivityID:   t.ActivityID(),
	}); progressErr != nil {
		return nil, progressErr
	}
	if _, executeErr := s.executeBackup(ctx, &preparedSystemBackup{
		run:         run,
		recoveryKey: key,
		checkpoint:  input.Checkpoint,
	}); executeErr != nil {
		return nil, executeErr
	}
	summary := s.backUpRemoteEnvironments(ctx, run, key, input.SelectionMode, input.EnvironmentIDs)
	return summary.outcome(succeeded)
}

func (s *Service) AggregateBackupHistory(ctx context.Context, params pagination.QueryParams) (types.Paginated[types.SystemVolumeBackupHistoryEntry], error) {
	collection, err := httpx.CollectEnvironments[types.Paginated[types.SystemVolumeBackupHistoryEntry]](ctx, url.Values{
		"start":        {"0"},
		"limit":        {strconv.Itoa(kit.Ternary(params.Limit > 0 && params.Start+params.Limit <= 100, params.Start+params.Limit, -1))},
		"includeTotal": {"true"},
		"sort":         {kit.Ternary(params.Sort == "environment", "createdAt", cmp.Or(params.Sort, "createdAt"))},
		"order":        {kit.Ternary(params.Sort == "environment", string(pagination.SortAsc), cmp.Or(string(params.Order), string(pagination.SortDesc)))},
	})
	if err != nil {
		return types.Paginated[types.SystemVolumeBackupHistoryEntry]{}, fmt.Errorf("collect backup history: %w", err)
	}
	pages := make([]pagination.EnvironmentPage[types.SystemVolumeBackupHistoryEntry], 0, len(collection.Results))
	var total int64
	for _, result := range collection.Results {
		total += result.Value.Pagination.TotalItems
		pages = append(pages, pagination.EnvironmentPage[types.SystemVolumeBackupHistoryEntry]{
			Environment:    result.Environment,
			Items:          result.Value.Data,
			TotalAvailable: cmp.Or(result.Value.Pagination.GrandTotalItems, result.Value.Pagination.TotalItems),
		})
	}
	data, page := pagination.MergeEnvironmentPages(pagination.Config[types.SystemVolumeBackupHistoryEntry]{
		SortBindings: historySortBindings(),
	}, pages, pagination.QueryParams{
		SearchQuery: params.SearchQuery,
		Sort:        params.Sort,
		Order:       kit.Ternary(params.Sort == "", pagination.SortDesc, params.Order),
		Params:      params.Params,
		Filters:     params.Filters,
	})
	return types.Paginated[types.SystemVolumeBackupHistoryEntry]{
		Success: true,
		Data:    data,
		Pagination: handlerutil.PaginationResponse(pagination.BuildResponse(total, total, pagination.QueryParams{
			Start: (page.CurrentPage - 1) * params.Limit,
			Limit: params.Limit,
		})),
		FailedEnvironments: collection.Failures,
	}, nil
}

func historySortBindings() []pagination.SortBinding[types.SystemVolumeBackupHistoryEntry] {
	keys := []string{"createdAt", "resourceName", "type", "status", "trigger", "destination", "size"}
	bindings := make([]pagination.SortBinding[types.SystemVolumeBackupHistoryEntry], 0, len(keys))
	for _, key := range keys {
		bindings = append(bindings, pagination.SortBinding[types.SystemVolumeBackupHistoryEntry]{
			Key: key,
			Fn: func(a, b types.SystemVolumeBackupHistoryEntry) int {
				return cmp.Or(compareHistoryEntries(key, a, b), strings.Compare(a.ID, b.ID))
			},
			DescFn: func(a, b types.SystemVolumeBackupHistoryEntry) int {
				return cmp.Or(compareHistoryEntries(key, b, a), strings.Compare(a.ID, b.ID))
			},
		})
	}
	return bindings
}

func compareHistoryEntries(key string, a, b types.SystemVolumeBackupHistoryEntry) int {
	switch key {
	case "createdAt":
		return a.CreatedAt.Compare(b.CreatedAt)
	case "resourceName":
		return strings.Compare(a.ResourceName, b.ResourceName)
	case "type":
		return strings.Compare(string(a.Type), string(b.Type))
	case "status":
		return strings.Compare(a.Status, b.Status)
	case "trigger":
		return strings.Compare(a.Trigger, b.Trigger)
	case "destination":
		return strings.Compare(string(a.Destination), string(b.Destination))
	default:
		return cmp.Compare(a.Size, b.Size)
	}
}

func (s *Service) listHistory(ctx context.Context, params pagination.QueryParams) ([]types.SystemVolumeBackupHistoryEntry, pagination.Response, error) {
	var search *string
	if term := strings.TrimSpace(params.Search); term != "" {
		search = new("%" + term + "%")
	}
	backupTypes := pagination.FilterValues(params.Filters["type"])
	resourceTypes := pagination.FilterValues(params.Filters["resourceType"])
	statuses := pagination.FilterValues(params.Filters["status"])
	totalItems := kit.FromPtr(params.KnownTotal)
	if params.NeedsCount() {
		var err error
		if totalItems, err = s.db.CountBackupHistory(ctx, database.CountBackupHistoryParams{ //exhaustruct:enforce
			Search:        search,
			Types:         backupTypes,
			ResourceTypes: resourceTypes,
			Statuses:      statuses,
		}); err != nil {
			return nil, pagination.Response{}, err
		}
	}
	sort := cmp.Or(params.Sort, "createdAt")
	sort = strings.ToLower(sort[:1]) + sort[1:]
	descending := params.Sort == "" || params.Order == pagination.SortDesc
	offset, limit := params.OffsetLimit()
	records, err := s.db.ListBackupHistory(ctx, database.ListBackupHistoryParams{ //exhaustruct:enforce
		Search:        search,
		Types:         backupTypes,
		ResourceTypes: resourceTypes,
		Statuses:      statuses,
		SortDesc:      kit.Ternary(descending, sort, ""),
		SortAsc:       kit.Ternary(descending, "", sort),
		PageSize:      kit.Ternary(limit < 0, math.MaxInt64, int64(limit)),
		PageStart:     int64(offset),
	})
	if err != nil {
		return nil, pagination.Response{}, err
	}
	records, response := pagination.Page(params.Params, records, totalItems)
	history := make([]types.SystemVolumeBackupHistoryEntry, len(records))
	for i, record := range records {
		history[i] = types.SystemVolumeBackupHistoryEntry{ //exhaustruct:enforce
			EnvironmentID:     "",
			EnvironmentName:   "",
			RemoteAvailable:   nil,
			ID:                record.ID,
			Size:              record.Size,
			CreatedAt:         record.CreatedAt,
			Status:            record.Status,
			Trigger:           record.Trigger,
			Destination:       types.SystemBackupDestination(record.Destination),
			Format:            record.Format,
			LocalSnapshotID:   kit.FromPtr(record.LocalSnapshotID),
			RemoteSnapshotID:  kit.FromPtr(record.RemoteSnapshotID),
			RemoteInstanceID:  record.RemoteInstanceID,
			S3DestinationID:   kit.FromPtr(record.S3DestinationID),
			S3DestinationName: "",
			PolicyID:          kit.FromPtr(record.PolicyID),
			Error:             kit.FromPtr(record.Error),
			Type:              types.BackupManagementType(record.Type),
			ResourceType:      record.Type,
			ResourceName:      record.ResourceName,
			ResourceID:        record.ResourceID,
			ResourceMissing:   record.ResourceMissing,
		}
	}
	return history, response, nil
}

func (s *Service) ListBackupHistory(ctx context.Context, params pagination.QueryParams) ([]types.SystemVolumeBackupHistoryEntry, pagination.Response, error) {
	history, page, err := s.listHistory(ctx, params)
	if err != nil {
		return nil, pagination.Response{}, fmt.Errorf("list backup history: %w", err)
	}
	destinations := s.remoteDestinations.DestinationsByID(ctx)
	remoteAvailable := backupInternal.RemoteSnapshotChecker(ctx, s.remoteDestinations)
	instanceID := s.settingsService.GetSettingsConfig().InstanceID.Value
	decorated := make([]types.SystemVolumeBackupHistoryEntry, 0, len(history))
	for _, entry := range history {
		root := func() string {
			owner := cmp.Or(entry.RemoteInstanceID, instanceID)
			switch {
			case entry.ResourceType == "system" && s.config.AgentEnabled:
				return path.Join(backupInternal.EnvironmentSystemRoot, instanceID)
			case entry.ResourceType == "system":
				return "arcane-system-recovery"
			case owner == "":
				return ""
			default:
				return path.Join(backupInternal.VolumeRoot, owner)
			}
		}()
		decorated = append(decorated, types.SystemVolumeBackupHistoryEntry{ //exhaustruct:enforce
			EnvironmentTag:    entry.EnvironmentTag,
			RemoteAvailable:   remoteAvailable(entry.S3DestinationID, root, entry.RemoteSnapshotID),
			ID:                entry.ID,
			Size:              entry.Size,
			CreatedAt:         entry.CreatedAt,
			Status:            entry.Status,
			Trigger:           entry.Trigger,
			Destination:       entry.Destination,
			Format:            entry.Format,
			LocalSnapshotID:   entry.LocalSnapshotID,
			RemoteSnapshotID:  entry.RemoteSnapshotID,
			RemoteInstanceID:  entry.RemoteInstanceID,
			S3DestinationID:   entry.S3DestinationID,
			S3DestinationName: destinations[entry.S3DestinationID].Name,
			PolicyID:          entry.PolicyID,
			Error:             entry.Error,
			Type:              entry.Type,
			ResourceType:      entry.ResourceType,
			ResourceName:      entry.ResourceName,
			ResourceID:        entry.ResourceID,
			ResourceMissing:   entry.ResourceMissing,
		})
	}
	return decorated, pagination.Response{
		TotalPages:      page.TotalPages,
		TotalItems:      page.TotalItems,
		CurrentPage:     page.CurrentPage,
		ItemsPerPage:    page.ItemsPerPage,
		GrandTotalItems: max(page.TotalItems, 0),
		HasNextPage:     page.HasNextPage,
	}, nil
}
