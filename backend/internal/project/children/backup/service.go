package backup

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"math"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/italypaleale/francis/actor"
	"github.com/italypaleale/francis/builtin/workflow"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyMount "github.com/moby/moby/api/types/mount"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"
	"kit.getarcane.app/concurrency"
	"kit.getarcane.app/docker"

	backupInternal "getarcane.dev/arcane/v3/internal/backup"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	destinationInternal "getarcane.dev/arcane/v3/internal/destination"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/internal/project/children/backup/children/policies"
	"getarcane.dev/arcane/v3/internal/scheduler/flow"
	"getarcane.dev/arcane/v3/internal/scheduler/jobcontext"
	"getarcane.dev/arcane/v3/internal/scheduler/runs"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/arcane/v3/pkg/remotestore"
	"getarcane.dev/arcane/v3/pkg/volumes"
	"getarcane.dev/types/v3"
)

type (
	Dependencies struct {
		DB                 *database.DB
		Docker             *dockerInternal.DockerClientService
		Engine             *backupInternal.Engine
		Repository         *backupInternal.VolumeRepository
		Policies           *backupInternal.Policies
		RemoteDestinations *destinationInternal.RemoteDestinationService
		Settings           *settingsInternal.SettingsService
		PullImage          volumes.PullImage
		LockVolumes        func(ctx context.Context, names []string) (func(), error)
		Project            func(ctx context.Context, projectID string, opts types.ProjectDetailsOptions) (types.Project, error)
		StopProject        func(ctx context.Context, projectID string, services []string, user types.Actor) error
		Containers         *backupInternal.Containers
		Volume             func(ctx context.Context, name string) (types.Volume, bool, error)
		BackupStore        func(ctx context.Context) string
		LockProject        func(ctx context.Context, op, projectID string) (func(), error)
		SoleDirectory      func(ctx context.Context, project types.Project) error
		RunsArcane         func(ctx context.Context, projectID string) (bool, error)
		ProjectContainers  func(ctx context.Context, projectID string) ([]mobyContainer.Summary, error)
		GitOpsOwned        func(ctx context.Context, projectID string) (bool, error)
		Deploy             func(ctx context.Context, projectID string, user types.Actor, options *types.ProjectDeployOptions) error
		RewriteComposeName func(ctx context.Context, projectID, name string) error
		ProjectName        func(ctx context.Context, projectID string) (string, error)
		ListProjects       func(ctx context.Context) ([]types.ProjectReference, error)
		SyncProjects       func(ctx context.Context) error
		ProjectRoot        func(ctx context.Context, projectPath string) (string, error)
		Projects           func(ctx context.Context) ([]types.ProjectRecord, error)
		DeleteVolume       func(ctx context.Context, name string, user types.Actor) error
		Activities         activity.MessageAppender
		Config             *config.Config
		Environments       *environmentInternal.EnvironmentService
		Ctx                context.Context
		Scheduler          types.DynamicScheduler
		Admission          *runs.Admission
	}

	Service struct {
		deps      Dependencies
		policies  *policies.Service
		flow      *flow.Engine
		workflow  *flow.Workflow
		restores  *flow.Workflow
		watch     backupInternal.RunWatch
		discovery sync.Mutex
	}

	StartOptions struct {
		User          types.Actor
		EnvironmentID string
		ProjectID     string
		Request       types.CreateProjectBackupRequest
	}

	plan struct {
		User            types.Actor           `json:"user"`
		BackupID        string                `json:"backupId"`
		ProjectID       string                `json:"projectId"`
		S3DestinationID string                `json:"s3DestinationId,omitempty"`
		Volumes         []types.ProjectVolume `json:"volumes"`
		LocalEnabled    bool                  `json:"localEnabled"`
		S3Enabled       bool                  `json:"s3Enabled"`
		StopContainers  bool                  `json:"stopContainers"`
		Files           bool                  `json:"files"`
	}

	runInput struct {
		Requester types.BackupRequester `json:"requester"`
		Plan      plan                  `json:"plan"`
	}

	admittedRun struct {
		leases   []*runs.Lease
		plan     plan
		policyID string
		project  types.Project
	}

	checkpoint struct {
		Stopped []mobyContainer.Summary `json:"stopped,omitempty"`
		Plan    plan                    `json:",inline"`
	}

	StartRestoreOptions struct {
		User          types.Actor
		EnvironmentID string
		ProjectID     string
		BackupID      string
		Request       types.RestoreProjectBackupRequest
	}

	restorePlan struct {
		ID          string                             `json:"id"`
		BackupID    string                             `json:"backupId"`
		ProjectID   string                             `json:"projectId"`
		ProjectPath string                             `json:"projectPath,omitempty"`
		ComposeName string                             `json:"composeName"`
		Volumes     []types.ProjectBackupRestoreVolume `json:"volumes"`

		backupInternal.RestoreState `json:",inline"`

		Files bool `json:"files"`
	}

	restoreRun struct {
		Requester types.BackupRequester `json:"requester"`
		User      types.Actor           `json:"user"`
		Plan      restorePlan           `json:"plan"`
	}

	snapshotSource struct {
		password   string
		id         string
		repository backupInternal.Repository
	}

	DiscoverOptions struct {
		S3DestinationIDs []string
		Local            bool
	}

	searchedRepository struct {
		s3DestinationID string
		instanceID      string
		repository      backupInternal.Repository
		configuration   remotestore.Configuration
	}

	foundSnapshot struct {
		configuration   remotestore.Configuration
		source          snapshotSource
		s3DestinationID string
		instanceID      string
		snapshot        backupInternal.DiscoveredSnapshot
	}
)

const (
	admissionScope   = "project-backup"
	manifestName     = "arcane-project.json"
	envName          = "project.env"
	backupsTable     = "project_backups"
	stagingPrefix    = "arcane-project-backup-"
	projectTagPrefix = "arcane-project:"
	triggerTagPrefix = "arcane-trigger:"
	policyTagPrefix  = "arcane-policy:"
	volumesOnlyTag   = "arcane-volumes-only"
	interruptedError = "Backup interrupted by Arcane restart"
)

var (
	errAlreadyRunning = common.Classify(common.ErrConflict, errors.New("a backup or restore of this project is already running"))
	projectDetails    = types.ProjectDetailsOptions{
		IncludeServiceConfigs: true,
		IncludeIncludeFiles:   true,
		SkipRuntime:           true,
	}
)

func NewService(deps Dependencies) *Service {
	s := new(Service)
	*s = Service{
		deps: deps,
		policies: policies.NewService(policies.Dependencies{
			Engine:             deps.Engine,
			Policies:           deps.Policies,
			RemoteDestinations: deps.RemoteDestinations,
			Settings:           deps.Settings,
			Config:             deps.Config,
			Environments:       deps.Environments,
			ProjectName:        deps.ProjectName,
			ListProjects:       deps.ListProjects,
			ProjectVolumes:     s.projectVolumes,
			Authorize:          s.authorize,
			LatestRun:          s.latestRun,
			Resume:             s.resumeScheduled,
			BackUp:             s.backUpScheduled,
			Expire:             s.expire,
			Ctx:                deps.Ctx,
			Scheduler:          deps.Scheduler,
			Admission:          deps.Admission,
		}),
	}
	return s
}

func (s *Service) RegisterWorkflows(engine *flow.Engine) error {
	var err error
	s.flow = engine
	s.workflow, err = engine.Define(flow.Definition{
		Name:        "project-backup",
		Version:     1,
		Fingerprint: "0cad4244ee32070c434e67d79eb193796c68f733291ac7e89a10165ed091b758",
		Concurrency: 4,
		Timeout:     24 * time.Hour,
		Activity:    activity.StartRequest{Type: types.ActivityTypeResourceAction},
		Labels:      map[string]string{"backup": "Creating backup"},
		Steps:       []workflow.StepSpec{workflow.Step("backup", engine.Handler(s.run), workflow.WithMaxAttempts(1))},
	})
	if err != nil {
		return err
	}
	s.watch = backupInternal.RunWatch{Flow: engine, Workflow: s.workflow, Fail: s.fail}
	s.restores, err = engine.Define(flow.Definition{
		Name:        "project-restore",
		Version:     1,
		Fingerprint: "34a558e74ada5f164a05b1b41ea0e7b81f7fe1634d9afc9b11a0819d3ade60b3",
		Concurrency: 4,
		Timeout:     24 * time.Hour,
		Activity:    activity.StartRequest{Type: types.ActivityTypeResourceAction},
		Labels:      map[string]string{"restore": "Restoring backup"},
		Steps:       []workflow.StepSpec{workflow.Step("restore", engine.Handler(s.runRestore), workflow.WithMaxAttempts(1))},
	})
	if err != nil {
		return err
	}
	return s.policies.RegisterWorkflows(engine)
}

func (s *Service) StartBackup(ctx context.Context, opts StartOptions) (types.ProjectBackup, error) {
	requester := backupInternal.NewResourceRequester(ctx, opts.User, opts.EnvironmentID, authz.PermProjectsBackup, authz.ResourceTypeProject, opts.ProjectID)
	project, err := s.deps.Project(ctx, opts.ProjectID, projectDetails)
	if err != nil {
		return types.ProjectBackup{}, err
	}
	defer s.deps.RemoteDestinations.Hold(opts.Request.S3DestinationID)()
	p, err := s.resolvePlan(ctx, project, opts.Request, opts.User, false)
	if err != nil {
		return types.ProjectBackup{}, err
	}
	if p.StopContainers {
		active, _, activeErr := s.containerUse(ctx, project.ComposeName)
		if activeErr != nil {
			return types.ProjectBackup{}, activeErr
		}
		if len(active) > 0 {
			if permErr := common.Classify(common.ErrForbidden, middleware.RequireResourcePermissions(
				ctx, opts.EnvironmentID, authz.ResourceTypeProject, opts.ProjectID, policies.StopPermissions,
			)); permErr != nil {
				return types.ProjectBackup{}, permErr
			}
		}
	}
	if authorizeErr := s.deps.Engine.Authorize(ctx, requester); authorizeErr != nil {
		return types.ProjectBackup{}, authorizeErr
	}
	keys := admissions(p.ProjectID, p.volumeNames())
	leases, err := s.admit(ctx, keys, "")
	if err != nil {
		return types.ProjectBackup{}, err
	}
	now := time.Now().UTC()
	entry := &database.ProjectBackup{ //exhaustruct:enforce
		ID:                p.BackupID,
		CreatedAt:         now,
		UpdatedAt:         &now,
		OrphanedAt:        nil,
		CompletedAt:       nil,
		ProjectID:         project.ID,
		ProjectName:       project.Name,
		ComposeName:       project.ComposeName,
		Status:            types.VolumeBackupStatusRunning,
		Trigger:           types.VolumeBackupTriggerManual,
		Destination:       backupInternal.Destination(backupInternal.DestinationOptions{Local: p.LocalEnabled, Remote: p.S3Enabled}),
		LocalSnapshotID:   "",
		RemoteSnapshotID:  "",
		S3DestinationID:   p.S3DestinationID,
		PolicyID:          "",
		Error:             "",
		Volumes:           backupVolumes(p.Volumes),
		Size:              0,
		StoppedContainers: false,
		Files:             p.Files,
		RemoteInstanceID:  "",
	}
	if createErr := s.deps.DB.CreateProjectBackup(ctx, database.CreateProjectBackupParams(*entry)); createErr != nil {
		release(ctx, leases)
		return types.ProjectBackup{}, fmt.Errorf("failed to save project backup: %w", createErr)
	}
	releaseHeld := s.hold(keys, entry.ID, leases)
	activityID, err := s.flow.Submit(ctx, s.workflow, runInput{Requester: requester, Plan: p}, activity.StartRequest{
		EnvironmentID: opts.EnvironmentID, ResourceType: new("project"), ResourceID: new(project.ID), ResourceName: new(project.Name), StartedBy: &opts.User,
		Step: "Creating backup", LatestMessage: "Creating project backup",
		Metadata: database.JSON{"action": "create_project_backup", "backupId": entry.ID, "destination": entry.Destination, "s3DestinationId": entry.S3DestinationID},
	}, backupInternal.AcceptedTarget(entry.ID))
	if err != nil {
		releaseHeld(ctx)
		return types.ProjectBackup{}, errors.Join(err, s.fail(context.WithoutCancel(ctx), entry.ID, err.Error()))
	}
	go func() {
		background := context.WithoutCancel(ctx)
		s.watch.Watch(background, entry.ID, activityID)
		releaseHeld(background)
	}()
	return backupDTO(entry, DTOOptions{ActivityID: &activityID}), nil
}

func (s *Service) resolvePlan(ctx context.Context, project types.Project, request types.CreateProjectBackupRequest, user types.Actor, scheduled bool) (plan, error) {
	selected, s3DestinationID, err := backupInternal.ResolveDestination(ctx, backupInternal.DestinationRequest{
		Class:              common.ErrBadRequest,
		RemoteDestinations: s.deps.RemoteDestinations,
		Domain:             "project",
		Destination:        string(request.Destination),
		S3DestinationID:    request.S3DestinationID,
		Default:            backupInternal.DestinationOptions{Local: true, Remote: false},
	})
	if err != nil {
		return plan{}, err
	}
	if project.ComposeName == "" {
		return plan{}, common.Classify(common.ErrValidation, fmt.Errorf("the compose files of project %s cannot be loaded; fix them before backing it up", project.Name))
	}
	planned, err := s.inspectVolumes(ctx, project, request.Volumes, scheduled)
	if err != nil {
		return plan{}, err
	}
	return plan{ //exhaustruct:enforce
		User:            user,
		BackupID:        uuid.New().String(),
		ProjectID:       project.ID,
		S3DestinationID: s3DestinationID,
		Volumes:         planned,
		LocalEnabled:    selected.Local,
		S3Enabled:       selected.Remote,
		StopContainers:  *cmp.Or(request.StopContainers, new(true)),
		Files:           true,
	}, nil
}

func (s *Service) inspectVolumes(ctx context.Context, project types.Project, requested []string, scheduled bool) ([]types.ProjectVolume, error) {
	resolved, dockerVolumes, err := projects.ResolveProjectVolumes(ctx, projects.ResolveProjectVolumesOptions{
		Project:     project,
		Inspect:     s.deps.Volume,
		BackupStore: s.deps.BackupStore(ctx),
	})
	if err != nil {
		return nil, err
	}
	binds, err := s.binds(ctx, project)
	if err != nil {
		return nil, err
	}
	resolved = append(resolved, binds...)
	inspected := make([]types.ProjectVolume, 0, len(resolved))
	for _, volume := range resolved {
		wanted := (requested == nil && volume.Kind != types.ProjectVolumeBind) || slices.Contains(requested, volume.Key)
		switch {
		case wanted && requested != nil && volume.BackupStore:
			return nil, common.Classify(common.ErrValidation, fmt.Errorf("volume %s holds Arcane's backups, so it cannot be backed up", volume.Key))
		case wanted && requested != nil && volume.Missing:
			return nil, common.Classify(common.ErrValidation, fmt.Errorf("volume %s has not been created yet, so it holds no data to back up", volume.Key))
		case wanted && requested != nil && !volume.Included:
			return nil, common.Classify(common.ErrValidation, fmt.Errorf("volume %s keeps its data outside Docker (%s), so it cannot be backed up", volume.Key, volume.Kind))
		}
		inspected = append(inspected, types.ProjectVolume{ //exhaustruct:enforce
			Labels:       volume.Labels,
			DockerLabels: kit.Ternary(volume.Kind == types.ProjectVolumeExternal && volume.Included, dockerVolumes[volume.Name].Labels, nil),
			Key:          volume.Key,
			Name:         volume.Name,
			Kind:         volume.Kind,
			Driver:       volume.Driver,
			Archive:      volume.Archive,
			Included:     volume.Included && wanted,
			Missing:      volume.Missing,
			InUse:        volume.InUse,
			BackupStore:  volume.BackupStore,
		})
	}
	for _, key := range requested {
		switch {
		case slices.ContainsFunc(inspected, func(volume types.ProjectVolume) bool { return volume.Key == key }):
		case scheduled:
			slog.WarnContext(ctx, "Scheduled project backup skipped an unavailable volume", "projectId", project.ID, "volume", key)
		case filepath.IsAbs(key):
			return nil, common.Classify(common.ErrValidation, fmt.Errorf("%s is not a writable bind mount declared and deployed by project %s", key, project.Name))
		default:
			return nil, common.Classify(common.ErrValidation, fmt.Errorf("project %s has no volume %s", project.Name, key))
		}
	}
	return inspected, nil
}

func (s *Service) admit(ctx context.Context, keys []types.SchedulerAdmissionKey, run string) ([]*runs.Lease, error) {
	leases := make([]*runs.Lease, 0, len(keys))
	for _, key := range keys {
		lease, admitted, err := s.deps.Engine.AcquireRun(ctx, key.Scope, key.ID, run)
		switch {
		case err == nil && !admitted && key.Scope == admissionScope:
			err = errAlreadyRunning
		case err == nil && !admitted:
			err = common.Classify(common.ErrConflict, fmt.Errorf("a backup or restore of volume %s is already running", key.ID))
		}
		if err != nil {
			release(ctx, leases)
			return nil, err
		}
		leases = append(leases, lease)
	}
	return leases, nil
}

func (s *Service) hold(keys []types.SchedulerAdmissionKey, run string, leases []*runs.Lease) func(context.Context) {
	releases := make([]func(context.Context), 0, len(leases))
	for index, key := range keys {
		releases = append(releases, s.deps.Engine.Hold(key.Scope, key.ID, run, leases[index]))
	}
	return func(ctx context.Context) {
		for _, releaseLease := range releases {
			releaseLease(ctx)
		}
	}
}

func (s *Service) run(ctx context.Context, t flow.Task) (_ any, err error) {
	var input runInput
	if decodeErr := t.Payload(&input); decodeErr != nil {
		return nil, decodeErr
	}
	defer func() {
		err = backupInternal.SettleFailure(ctx, err, func(ctx context.Context, message string) error {
			return s.fail(ctx, input.Plan.BackupID, message)
		})
	}()
	succeeded := types.SchedulerOutcome{Status: types.RunStatusSucceeded, Message: "Project backup created successfully"}
	previous, _ := jobcontext.Run(ctx)
	index := slices.IndexFunc(previous.Outcome.Targets, func(target types.TargetOutcome) bool {
		return target.ID == input.Plan.ProjectID && len(target.RecoveryData) > 0
	})
	if index >= 0 {
		var recorded checkpoint
		if decodeErr := json.Unmarshal(previous.Outcome.Targets[index].RecoveryData, &recorded); decodeErr != nil {
			return nil, decodeErr
		}
		if resumeErr := s.resume(ctx, previous, &input.Requester, recorded); resumeErr != nil {
			return nil, resumeErr
		}
		return succeeded, nil
	}
	leases, err := s.admit(ctx, admissions(input.Plan.ProjectID, input.Plan.volumeNames()), input.Plan.BackupID)
	if err != nil {
		return nil, err
	}
	defer release(context.WithoutCancel(ctx), leases)
	if authorizeErr := s.deps.Engine.Authorize(ctx, input.Requester); authorizeErr != nil {
		return nil, authorizeErr
	}
	if recordErr := s.record(ctx, input.Plan.ProjectID, checkpoint{Plan: input.Plan}); recordErr != nil {
		return nil, recordErr
	}
	entry, err := s.load(ctx, input.Plan.BackupID)
	if err != nil {
		return nil, err
	}
	localChecked, executeErr := s.execute(ctx, entry, input.Plan, &input.Requester)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if completeErr := s.complete(ctx, entry, executeErr, localChecked); completeErr != nil {
		return nil, completeErr
	}
	return succeeded, nil
}

func (s *Service) resume(ctx context.Context, previous types.SchedulerRun, requester *types.BackupRequester, recorded checkpoint) error {
	leases, err := s.admit(ctx, admissions(recorded.Plan.ProjectID, recorded.Plan.volumeNames()), "")
	if err != nil {
		return fmt.Errorf("%w: %w", actor.ErrJobRejected, err)
	}
	defer release(context.WithoutCancel(ctx), leases)
	entry, err := s.load(ctx, recorded.Plan.BackupID)
	if err != nil {
		return err
	}
	switch entry.Status {
	case types.VolumeBackupStatusFailed:
		_, startErr := s.deps.Containers.StartContainers(ctx, recorded.Stopped, recorded.Plan.User)
		return errors.Join(startErr, fmt.Errorf("%w: %s", backupInternal.ErrBackupSettled, entry.Error))
	case types.VolumeBackupStatusSucceeded:
		return nil
	}
	if len(recorded.Stopped) > 0 {
		_, startErr := s.deps.Containers.StartContainers(ctx, recorded.Stopped, recorded.Plan.User)
		return errors.Join(startErr, backupInternal.FailStoppedRun(ctx, func(ctx context.Context, message string) error {
			return s.fail(ctx, entry.ID, message)
		}))
	}
	if requester != nil {
		if authorizeErr := s.deps.Engine.Authorize(ctx, *requester); authorizeErr != nil {
			return authorizeErr
		}
	}
	dockerClient, err := s.deps.Docker.GetClient(ctx)
	if err != nil {
		return err
	}
	if adoptErr := s.deps.Repository.AdoptRunSnapshots(ctx, dockerClient, snapshotRun(entry, recorded.Plan), previous); adoptErr != nil {
		if !recorded.Plan.LocalEnabled || !recorded.Plan.S3Enabled || (entry.LocalSnapshotID == "" && entry.RemoteSnapshotID != "") {
			return adoptErr
		}
		localErr := s.deps.Repository.AdoptRunSnapshots(ctx, dockerClient, snapshotRun(entry, plan{LocalEnabled: true}), previous)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if localErr != nil || entry.LocalSnapshotID == "" {
			return adoptErr
		}
		return s.complete(ctx, entry, adoptErr, true)
	}
	if saveErr := s.saveSnapshots(entry)(ctx); saveErr != nil {
		return saveErr
	}
	adopted := recorded.Plan.LocalEnabled && entry.LocalSnapshotID != ""
	localChecked, executeErr := s.execute(ctx, entry, recorded.Plan, requester)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return s.complete(ctx, entry, executeErr, adopted || localChecked)
}

func (s *Service) execute(ctx context.Context, entry *database.ProjectBackup, p plan, requester *types.BackupRequester) (localChecked bool, err error) {
	defer concurrency.RecoverToError(&err, "project backup")
	dockerClient, err := s.deps.Docker.GetClient(ctx)
	if err != nil {
		return false, err
	}
	err = s.deps.Repository.WriteRunSnapshots(ctx, dockerClient, snapshotRun(entry, p), backupInternal.SnapshotWrite{
		Capture: func(ctx context.Context, repository backupInternal.Repository, password string) (backupInternal.Snapshot, error) {
			snapshot, captureErr := s.capture(ctx, entry, p, requester, repository, password)
			localChecked = captureErr == nil && p.LocalEnabled
			return snapshot, captureErr
		},
		Save: s.saveSnapshots(entry),
	})
	return localChecked, err
}

func (s *Service) saveSnapshots(entry *database.ProjectBackup) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		return s.deps.DB.SaveProjectBackupSnapshots(ctx, database.SaveProjectBackupSnapshotsParams{ //exhaustruct:enforce
			LocalSnapshotID:   entry.LocalSnapshotID,
			RemoteSnapshotID:  entry.RemoteSnapshotID,
			Size:              entry.Size,
			StoppedContainers: entry.StoppedContainers,
			UpdatedAt:         new(time.Now().UTC()),
			ID:                entry.ID,
		})
	}
}

func (s *Service) capture(
	ctx context.Context, entry *database.ProjectBackup, p plan, requester *types.BackupRequester, repository backupInternal.Repository, password string,
) (backupInternal.Snapshot, error) {
	if p.StopContainers {
		unlockProject, lockErr := s.deps.LockProject(ctx, "back up project", entry.ProjectID)
		if lockErr != nil {
			return backupInternal.Snapshot{}, lockErr
		}
		defer unlockProject()
	}
	unlock, err := s.deps.LockVolumes(ctx, p.mountedVolumeNames())
	if err != nil {
		return backupInternal.Snapshot{}, err
	}
	defer unlock()
	return s.snapshot(ctx, entry, p, requester, repository, password)
}

func (s *Service) captureStop(
	entry *database.ProjectBackup, p plan, requester *types.BackupRequester, project types.Project, active []mobyContainer.Summary,
) func(context.Context) (func(context.Context) error, error) {
	if !p.StopContainers || len(active) == 0 {
		return nil
	}
	return func(ctx context.Context) (func(context.Context) error, error) {
		if requester != nil {
			if authorizeErr := s.authorize(ctx, *requester, policies.StopPermissions...); authorizeErr != nil {
				return nil, authorizeErr
			}
		}
		if recordErr := s.record(ctx, p.ProjectID, checkpoint{Plan: p, Stopped: active}); recordErr != nil {
			return nil, recordErr
		}
		start := func(ctx context.Context) error {
			if _, startErr := s.deps.Containers.StartContainers(ctx, active, p.User); startErr != nil {
				return startErr
			}
			return s.record(ctx, p.ProjectID, checkpoint{Plan: p})
		}
		entry.StoppedContainers = true
		return start, backupInternal.ProjectStop{
			Docker:    s.deps.Docker,
			Stop:      s.deps.StopProject,
			User:      p.User,
			ProjectID: entry.ProjectID,
			Compose:   project.ComposeName,
			Active:    active,
		}.Run(ctx)
	}
}

func (s *Service) snapshot(
	ctx context.Context,
	entry *database.ProjectBackup,
	p plan,
	requester *types.BackupRequester,
	repository backupInternal.Repository,
	password string,
) (backupInternal.Snapshot, error) {
	dockerClient, err := s.deps.Docker.GetClient(ctx)
	if err != nil {
		return backupInternal.Snapshot{}, err
	}
	project, err := s.deps.Project(ctx, entry.ProjectID, projectDetails)
	if err != nil {
		return backupInternal.Snapshot{}, err
	}
	if planErr := s.checkPlanVolumes(ctx, project, p); planErr != nil {
		return backupInternal.Snapshot{}, planErr
	}
	projectMounts, err := s.projectFiles(ctx, dockerClient, project, p.Files)
	if err != nil {
		return backupInternal.Snapshot{}, err
	}
	image, err := volumes.ResolveHelperImage(ctx, dockerClient, s.deps.Settings.GetSettingsConfig().ToolsImage(), s.deps.PullImage)
	if err != nil {
		return backupInternal.Snapshot{}, err
	}
	held, releaseRepository, err := s.deps.Engine.HoldRepository(ctx, repository.ID)
	if err != nil {
		return backupInternal.Snapshot{}, err
	}
	defer releaseRepository()
	active, inUse, err := s.containerUse(ctx, cmp.Or(project.ComposeName, entry.ComposeName), p.volumeNames()...)
	if err != nil {
		return backupInternal.Snapshot{}, err
	}
	p.Volumes = markInUse(p.Volumes, inUse)
	var snapshot backupInternal.Snapshot
	reject := func(_ context.Context, err error) error {
		cleanupCtx, cancelCleanup := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancelCleanup()
		rejected := snapshot.ID
		snapshot = backupInternal.Snapshot{}
		return errors.Join(
			s.fail(cleanupCtx, entry.ID, err.Error()),
			s.deps.Engine.ForgetSnapshots(cleanupCtx, dockerClient, repository, password, []string{rejected}),
		)
	}
	err = backupInternal.Capture(held, backupInternal.CapturePlan{
		Inspect:  s.deps.Volume,
		Stop:     s.captureStop(entry, p, requester, project, active),
		Verify:   nil,
		Rejected: reject,
		Mounts:   projectMounts,
		Volumes:  slices.DeleteFunc(p.volumeNames(), filepath.IsAbs),
	}, func(ctx context.Context, mounts []mobyMount.Mount) error {
		var env []byte
		var externalEnv bool
		if p.Files {
			var envErr error
			if env, _, externalEnv, envErr = projects.ReadExternalEnvFile(ctx, project.Path); envErr != nil {
				return fmt.Errorf("read the .env file of project %s: %w", project.Name, envErr)
			}
		}
		metaVolume, removeMeta, metaErr := s.writeManifest(ctx, dockerClient, image, backupManifest(project, p, externalEnv), env)
		if metaErr != nil {
			return metaErr
		}
		defer removeMeta()
		created, snapshotErr := s.deps.Engine.CreateSnapshot(ctx, dockerClient, repository, password, project.Name, snapshotInput(mounts, metaVolume, entry, p))
		releaseRepository()
		if snapshotErr != nil {
			return fmt.Errorf("failed to create the project snapshot: %w", snapshotErr)
		}
		snapshot = created
		return nil
	})
	if snapshot.ID == "" {
		return backupInternal.Snapshot{}, err
	}
	confirmed, confirmErr := s.deps.Engine.ConfirmRunSnapshot(ctx, dockerClient, repository, password, entry.ID, snapshot.ID)
	if confirmErr != nil {
		return backupInternal.Snapshot{}, errors.Join(err, confirmErr, reject(ctx, confirmErr))
	}
	return confirmed, err
}

func (s *Service) projectFiles(ctx context.Context, dockerClient *mobyClient.Client, project types.Project, files bool) ([]mobyMount.Mount, error) {
	if !files {
		return nil, nil
	}
	if err := s.deps.SoleDirectory(ctx, project); err != nil {
		return nil, err
	}
	return projectSourceMounts(ctx, dockerClient, backupInternal.SourceMountOptions{ContainerPath: project.Path, Target: path.Join(backupInternal.SnapshotRoot, "project")})
}

func (s *Service) containerUse(ctx context.Context, composeName string, targets ...string) (active []mobyContainer.Summary, inUse map[string]bool, err error) {
	dockerClient, err := s.deps.Docker.GetClient(ctx)
	if err != nil {
		return nil, nil, err
	}
	running, err := volumes.ListRunningContainers(ctx, dockerClient)
	if err != nil {
		return nil, nil, err
	}
	active, inUse, err = projects.ProjectContainerUse(ctx, dockerClient, composeName, running)
	if err != nil || !slices.ContainsFunc(targets, filepath.IsAbs) || len(inUse) == 0 {
		return active, inUse, err
	}
	// Docker reports a volume name even when the local driver mounts a host directory.
	local, err := dockerClient.VolumeList(ctx, mobyClient.VolumeListOptions{Filters: make(mobyClient.Filters).Add("driver", "local")})
	if err != nil {
		return nil, nil, fmt.Errorf("resolve bind-backed volumes in use: %w", err)
	}
	for _, volume := range local.Items {
		if !inUse[volume.Name] {
			continue
		}
		if device, ok := projects.BindVolumeDevice(volume.Driver, volume.Options); ok {
			inUse[path.Clean(device)] = true
		}
	}
	return active, inUse, nil
}

func (s *Service) authorize(ctx context.Context, requester types.BackupRequester, permissions ...string) error {
	for _, permission := range permissions {
		if err := s.deps.Engine.Authorize(ctx, types.BackupRequester{
			UserID:        requester.UserID,
			APIKeyID:      requester.APIKeyID,
			EnvironmentID: requester.EnvironmentID,
			Permission:    permission,
			ResourceType:  requester.ResourceType,
			ResourceID:    requester.ResourceID,
		}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) checkPlanVolumes(ctx context.Context, project types.Project, p plan) error {
	current, err := s.inspectVolumes(ctx, project, nil, false)
	if err != nil {
		return err
	}
	same := len(current) == len(p.Volumes) && !slices.ContainsFunc(current, func(volume types.ProjectVolume) bool {
		return !slices.ContainsFunc(p.Volumes, func(planned types.ProjectVolume) bool {
			return planned.Key == volume.Key && planned.Name == volume.Name && planned.Kind == volume.Kind && (!planned.Included || volume.Included || volume.Kind == types.ProjectVolumeBind)
		})
	})
	if !same {
		return common.Classify(common.ErrConflict, fmt.Errorf("the volumes of project %s changed after the backup was queued; start the backup again", project.Name))
	}
	return nil
}

func (s *Service) record(ctx context.Context, id string, recovery any) error {
	data, err := json.Marshal(recovery)
	if err != nil {
		return err
	}
	return jobcontext.Progress(ctx, types.TargetOutcome{ResourceType: backupInternal.ProjectTargetType, ID: id, Status: types.RunStatusRunning, RecoveryData: data})
}

func (s *Service) writeManifest(ctx context.Context, dockerClient *mobyClient.Client, image string, manifest types.ProjectManifest, env []byte) (string, func(), error) {
	data, err := json.Marshal(manifest, jsontext.WithIndent("  "))
	if err != nil {
		return "", nil, fmt.Errorf("encode project backup manifest: %w", err)
	}
	files := map[string][]byte{manifestName: data}
	if manifest.ExternalEnv {
		files[envName] = env
	}
	name := stagingPrefix + uuid.New().String()
	cleanupTimeout := s.deps.Docker.CallTimeout(dockerInternal.TimeoutProject)
	if _, createErr := dockerClient.VolumeCreate(ctx, mobyClient.VolumeCreateOptions{Name: name, Labels: volumes.Labels()}); createErr != nil {
		return "", nil, fmt.Errorf("create project backup manifest volume: %w", createErr)
	}
	remove := func() {
		removeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
		defer cancel()
		if _, removeErr := dockerClient.VolumeRemove(removeCtx, name, mobyClient.VolumeRemoveOptions{Force: true}); removeErr != nil {
			slog.WarnContext(ctx, "Failed to remove a project backup manifest volume", "volume", name, "error", removeErr)
		}
	}
	holder, err := dockerClient.ContainerCreate(ctx, mobyClient.ContainerCreateOptions{
		Config: &mobyContainer.Config{Image: image, Cmd: []string{"sleep", "infinity"}, NetworkDisabled: true, Labels: volumes.Labels()},
		HostConfig: volumes.HostConfig(volumes.HelperHost{
			Image:  image,
			Mounts: []mobyMount.Mount{{Type: mobyMount.TypeVolume, Source: name, Target: "/meta"}},
			Keep:   true,
		}),
	})
	if err != nil {
		remove()
		return "", nil, fmt.Errorf("create project backup manifest holder: %w", err)
	}
	copyErr := volumes.CopyToVolume(ctx, dockerClient, holder.ID, "/meta", func(directory string) error {
		return docker.CopyToContainer(ctx, dockerClient, holder.ID, directory, files)
	})
	removeHolderCtx, cancelRemoveHolder := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancelRemoveHolder()
	_, removeHolderErr := dockerClient.ContainerRemove(removeHolderCtx, holder.ID, volumes.RemoveOptions())
	if err = errors.Join(copyErr, removeHolderErr); err != nil {
		remove()
		return "", nil, fmt.Errorf("write project backup manifest: %w", err)
	}
	return name, remove, nil
}

func (s *Service) complete(ctx context.Context, entry *database.ProjectBackup, err error, localChecked bool) error {
	partial := err != nil && localChecked && entry.LocalSnapshotID != ""
	now := time.Now().UTC()
	saveErr := s.deps.DB.CompleteProjectBackup(context.WithoutCancel(ctx), database.CompleteProjectBackupParams{ //exhaustruct:enforce
		LocalSnapshotID:   entry.LocalSnapshotID,
		RemoteSnapshotID:  entry.RemoteSnapshotID,
		Status:            kit.Ternary(err != nil && !partial, types.VolumeBackupStatusFailed, types.VolumeBackupStatusSucceeded),
		Destination:       kit.Ternary(partial, types.VolumeBackupDestinationLocal, entry.Destination),
		Error:             kit.Ternary(err != nil, fmt.Sprint(err), ""),
		Size:              entry.Size,
		StoppedContainers: entry.StoppedContainers,
		CompletedAt:       &now,
		UpdatedAt:         &now,
		ID:                entry.ID,
	})
	if saveErr != nil {
		return errors.Join(err, fmt.Errorf("failed to save project backup result: %w", saveErr))
	}
	if err == nil {
		err = jobcontext.Progress(ctx, types.TargetOutcome{ResourceType: backupInternal.ProjectTargetType, ID: entry.ProjectID, Status: types.RunStatusSucceeded})
	}
	return err
}

func (s *Service) fail(ctx context.Context, backupID, message string) error {
	now := time.Now().UTC()
	return s.deps.DB.FailProjectBackup(ctx, database.FailProjectBackupParams{ //exhaustruct:enforce
		Error:       message,
		CompletedAt: &now,
		UpdatedAt:   &now,
		ID:          backupID,
	})
}

func (s *Service) load(ctx context.Context, backupID string) (*database.ProjectBackup, error) {
	entry, err := s.deps.DB.GetProjectBackup(ctx, backupID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, common.Classify(common.ErrNotFound, errors.New("project backup not found"))
	}
	if err != nil {
		return nil, err
	}
	return &entry, nil
}

func (s *Service) ReconcileInterruptedBackups(ctx context.Context, protectedIDs ...string) error {
	if err := s.deps.DB.FailInterruptedProjectBackups(ctx, database.FailInterruptedProjectBackupsParams{ //exhaustruct:enforce
		Error:     interruptedError,
		UpdatedAt: new(time.Now().UTC()),
		Protected: protectedIDs,
	}); err != nil {
		return err
	}
	s.removeStagingVolumes(ctx)
	return s.watch.WatchAccepted(ctx)
}

func (s *Service) removeStagingVolumes(ctx context.Context) {
	dockerClient, err := s.deps.Docker.GetClient(ctx)
	if err != nil {
		slog.WarnContext(ctx, "Failed to connect to Docker to remove project backup staging volumes", "error", err)
		return
	}
	staged, err := dockerClient.VolumeList(ctx, mobyClient.VolumeListOptions{Filters: make(mobyClient.Filters).Add("label", volumes.ContainerLabel).Add("dangling", "true")})
	if err != nil {
		slog.WarnContext(ctx, "Failed to list project backup staging volumes", "error", err)
		return
	}
	for _, volume := range staged.Items {
		if !strings.HasPrefix(volume.Name, stagingPrefix) {
			continue
		}
		if _, removeErr := dockerClient.VolumeRemove(ctx, volume.Name, mobyClient.VolumeRemoveOptions{}); removeErr != nil {
			slog.WarnContext(ctx, "Failed to remove a project backup staging volume", "volume", volume.Name, "error", removeErr)
		}
	}
}

func (s *Service) List(ctx context.Context, projectID string, params pagination.Params) ([]types.ProjectBackup, pagination.Response, error) {
	totalItems := kit.FromPtr(params.KnownTotal)
	if params.NeedsCount() {
		var err error
		if totalItems, err = s.deps.DB.CountProjectBackups(ctx, projectID); err != nil {
			return nil, pagination.Response{}, err
		}
	}
	offset, limit := params.OffsetLimit()
	entries, err := s.deps.DB.ListProjectBackups(ctx, database.ListProjectBackupsParams{ //exhaustruct:enforce
		ProjectID: projectID,
		PageSize:  kit.Ternary(limit < 0, math.MaxInt64, int64(limit)),
		PageStart: int64(offset),
	})
	if err != nil {
		return nil, pagination.Response{}, err
	}
	entries, page := pagination.Page(params, entries, totalItems)
	describe := s.deps.Repository.DescribeRemote(ctx)
	backups := make([]types.ProjectBackup, 0, len(entries))
	for i := range entries {
		name, available := describe(entries[i].S3DestinationID, entries[i].RemoteInstanceID, entries[i].RemoteSnapshotID)
		backups = append(backups, backupDTO(&entries[i], DTOOptions{S3DestinationName: name, RemoteAvailable: available}))
	}
	return backups, page, nil
}

func (s *Service) Get(ctx context.Context, projectID, backupID string) (types.ProjectBackup, error) {
	entry, err := s.load(ctx, backupID)
	if err != nil {
		return types.ProjectBackup{}, err
	}
	if entry.ProjectID != projectID {
		return types.ProjectBackup{}, common.Classify(common.ErrNotFound, errors.New("project backup not found"))
	}
	name, available := s.deps.Repository.DescribeRemote(ctx)(entry.S3DestinationID, entry.RemoteInstanceID, entry.RemoteSnapshotID)
	return backupDTO(entry, DTOOptions{S3DestinationName: name, RemoteAvailable: available}), nil
}

func (s *Service) Delete(ctx context.Context, projectID, backupID string) error {
	releaseBackups, err := s.HoldBackups(ctx, projectID)
	if err != nil {
		return err
	}
	defer releaseBackups(ctx)
	entry, err := s.load(ctx, backupID)
	if err != nil {
		return err
	}
	if entry.ProjectID != projectID {
		return common.Classify(common.ErrNotFound, errors.New("project backup not found"))
	}
	return s.removeAll(ctx, []database.ProjectBackup{*entry}, true)
}

func (s *Service) HoldBackups(ctx context.Context, projectID string) (func(context.Context), error) {
	leases, err := s.admit(ctx, admissions(projectID, nil), "")
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context) { release(ctx, leases) }, nil
}

func (s *Service) removeAll(ctx context.Context, stored []database.ProjectBackup, includeRemote bool) error {
	if len(stored) == 0 {
		return nil
	}
	dockerClient, err := s.deps.Docker.GetClient(ctx)
	if err != nil {
		return err
	}
	entries := slices.Clone(stored)
	snapshots := make([]backupInternal.RunSnapshots, len(entries))
	for index := range entries {
		entry := &entries[index]
		if entry.RemoteInstanceID != "" {
			entry.RemoteSnapshotID, entry.S3DestinationID = "", ""
		}
		snapshots[index] = runSnapshots(entry)
	}
	removeErr := s.deps.Repository.ForgetRunSnapshots(ctx, dockerClient, snapshots, includeRemote)
	var deletedIDs []string
	for index, entry := range entries {
		switch {
		case entry.LocalSnapshotID == "" && entry.RemoteSnapshotID == "":
			deletedIDs = append(deletedIDs, entry.ID)
		case entry.RemoteInstanceID != "":
		case entry.LocalSnapshotID != stored[index].LocalSnapshotID || entry.RemoteSnapshotID != stored[index].RemoteSnapshotID:
			removeErr = errors.Join(removeErr, s.deps.DB.KeepProjectBackupSnapshots(ctx, database.KeepProjectBackupSnapshotsParams{ //exhaustruct:enforce
				LocalSnapshotID:  entry.LocalSnapshotID,
				RemoteSnapshotID: entry.RemoteSnapshotID,
				S3DestinationID:  entry.S3DestinationID,
				Destination:      backupInternal.Destination(backupInternal.DestinationOptions{Local: entry.LocalSnapshotID != "", Remote: entry.RemoteSnapshotID != ""}),
				UpdatedAt:        new(time.Now().UTC()),
				ID:               entry.ID,
			}))
		}
	}
	for batch := range slices.Chunk(deletedIDs, backupInternal.DeletionBatchSize) {
		removeErr = errors.Join(removeErr, s.deps.DB.DeleteProjectBackups(ctx, batch))
	}
	return removeErr
}

func (s *Service) backupsByID(ctx context.Context, ids []string) ([]database.ProjectBackup, error) {
	entries := make([]database.ProjectBackup, 0, len(ids))
	for batch := range slices.Chunk(ids, backupInternal.DeletionBatchSize) {
		loaded, err := s.deps.DB.ListProjectBackupsByID(ctx, batch)
		if err != nil {
			return nil, err
		}
		entries = append(entries, loaded...)
	}
	return entries, nil
}

func (s *Service) RegisterJobsOnStartup(ctx context.Context) {
	s.policies.RegisterJobsOnStartup(ctx)
}

func (s *Service) RemovePolicies(ctx context.Context, projectID string) {
	s.policies.Remove(ctx, projectID)
}

func (s *Service) Options(ctx context.Context, projectID string) (types.ProjectExportOptions, error) {
	project, err := s.deps.Project(ctx, projectID, projectDetails)
	if err != nil {
		return types.ProjectExportOptions{}, err
	}
	options, err := s.inspectVolumes(ctx, project, nil, false)
	if err != nil {
		return types.ProjectExportOptions{}, err
	}
	active, inUse, err := s.containerUse(ctx, project.ComposeName)
	if err != nil {
		return types.ProjectExportOptions{}, err
	}
	return types.ProjectExportOptions{Volumes: markInUse(options, inUse), Running: len(active) > 0}, nil
}

func (s *Service) projectVolumes(ctx context.Context, projectID string, keys []string) ([]types.ProjectVolume, error) {
	project, err := s.deps.Project(ctx, projectID, projectDetails)
	if err != nil {
		return nil, err
	}
	return s.inspectVolumes(ctx, project, keys, false)
}

func (s *Service) latestRun(ctx context.Context, policyID string, global bool) (*types.ProjectBackup, error) {
	var latest database.ProjectBackup
	var err error
	if global {
		series := types.GlobalProjectPolicyPrefix + policyID
		binaryOrder := s.deps.DB.Provider == "sqlite"
		latest, err = s.deps.DB.GetLatestGlobalProjectBackup(ctx, database.GetLatestGlobalProjectBackupParams{ //exhaustruct:enforce
			Pattern:     series + ":%",
			FirstSeries: kit.Ternary(binaryOrder, new(series+":"), nil),
			AfterSeries: kit.Ternary(binaryOrder, new(series+";"), nil),
		})
	} else {
		latest, err = s.deps.DB.GetLatestProjectBackup(ctx, policyID)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to load the latest project backup: %w", err)
	}
	return new(backupDTO(&latest, DTOOptions{})), nil
}

func (s *Service) resumeScheduled(ctx context.Context, previous types.SchedulerRun, requester *types.BackupRequester, recoveryData []byte) error {
	var recorded checkpoint
	if err := json.Unmarshal(recoveryData, &recorded); err != nil {
		return err
	}
	return backupInternal.SettleFailure(ctx, s.resume(ctx, previous, requester, recorded), func(ctx context.Context, message string) error {
		return s.fail(ctx, recorded.Plan.BackupID, message)
	})
}

func (s *Service) backUpScheduled(ctx context.Context, run policies.ScheduledBackup) error {
	var releaseDestination func()
	defer func() {
		if releaseDestination != nil {
			releaseDestination()
		}
	}()
	admitted, err := s.admitScheduled(ctx, func(destinationID string) { releaseDestination = s.deps.RemoteDestinations.Hold(destinationID) }, run.ProjectID, run.SeriesID, run.Read)
	if err != nil {
		return err
	}
	defer release(context.WithoutCancel(ctx), admitted.leases)
	err = s.backUpAdmitted(ctx, admitted, run.Requester, releaseDestination)
	run.Retain(ctx)
	return err
}

func (s *Service) admitScheduled(
	ctx context.Context, hold func(destinationID string), projectID, policyID string, read func(context.Context) (types.CreateProjectBackupRequest, error),
) (admittedRun, error) {
	projectLease, err := s.deps.Engine.AwaitRun(ctx, admissionScope, projectID)
	if err != nil {
		return admittedRun{}, err
	}
	leases := []*runs.Lease{projectLease}
	fail := func(err error) (admittedRun, error) {
		release(context.WithoutCancel(ctx), leases)
		return admittedRun{}, err
	}
	request, err := read(ctx)
	if err != nil {
		return fail(err)
	}
	project, err := s.deps.Project(ctx, projectID, projectDetails)
	if err != nil {
		return fail(err)
	}
	p, err := s.resolvePlan(ctx, project, request, types.SystemUser, true)
	if err != nil {
		return fail(err)
	}
	for _, name := range p.volumeNames() {
		lease, leaseErr := s.deps.Engine.AwaitRun(ctx, backupInternal.VolumeAdmissionScope, name)
		if leaseErr != nil {
			return fail(leaseErr)
		}
		leases = append(leases, lease)
	}
	request, err = read(ctx)
	if err != nil {
		return fail(err)
	}
	hold(request.S3DestinationID)
	current, err := s.resolvePlan(ctx, project, request, types.SystemUser, true)
	if err != nil {
		return fail(err)
	}
	if !slices.Equal(current.volumeNames(), p.volumeNames()) {
		return fail(common.Classify(common.ErrConflict, errors.New("the backup policy's volumes changed while the backup waited for another backup")))
	}
	return admittedRun{policyID: policyID, project: project, plan: current, leases: leases}, nil
}

func (s *Service) backUpAdmitted(ctx context.Context, admitted admittedRun, requester *types.BackupRequester, recorded func()) (err error) {
	p := admitted.plan
	now := time.Now().UTC()
	entry := &database.ProjectBackup{ //exhaustruct:enforce
		ID:                p.BackupID,
		CreatedAt:         now,
		UpdatedAt:         &now,
		OrphanedAt:        nil,
		CompletedAt:       nil,
		ProjectID:         admitted.project.ID,
		ProjectName:       admitted.project.Name,
		ComposeName:       admitted.project.ComposeName,
		Status:            types.VolumeBackupStatusRunning,
		Trigger:           types.VolumeBackupTriggerScheduled,
		Destination:       backupInternal.Destination(backupInternal.DestinationOptions{Local: p.LocalEnabled, Remote: p.S3Enabled}),
		LocalSnapshotID:   "",
		RemoteSnapshotID:  "",
		S3DestinationID:   p.S3DestinationID,
		PolicyID:          admitted.policyID,
		Error:             "",
		Volumes:           backupVolumes(p.Volumes),
		Size:              0,
		StoppedContainers: false,
		Files:             p.Files,
		RemoteInstanceID:  "",
	}
	createErr := s.deps.DB.CreateProjectBackup(ctx, database.CreateProjectBackupParams(*entry))
	recorded()
	if createErr != nil {
		return fmt.Errorf("failed to save project backup: %w", createErr)
	}
	defer func() {
		err = backupInternal.SettleFailure(ctx, err, func(ctx context.Context, message string) error {
			return s.fail(ctx, entry.ID, message)
		})
	}()
	if recordErr := s.record(ctx, p.ProjectID, checkpoint{Plan: p}); recordErr != nil {
		return errors.Join(recordErr, s.fail(context.WithoutCancel(ctx), entry.ID, recordErr.Error()))
	}
	localChecked, executeErr := s.execute(ctx, entry, p, requester)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return s.complete(ctx, entry, executeErr, localChecked)
}

func (s *Service) expire(ctx context.Context, seriesID string, keep int, includeRemote bool) error {
	expired, err := backupInternal.ExpiredRunIDs(ctx, s.deps.DB, backupsTable, seriesID, keep)
	if err != nil {
		return err
	}
	entries, err := s.backupsByID(ctx, expired)
	if err != nil {
		return err
	}
	if !includeRemote {
		entries = slices.DeleteFunc(entries, func(entry database.ProjectBackup) bool {
			return entry.LocalSnapshotID == ""
		})
	}
	return s.removeAll(ctx, entries, includeRemote)
}

func (s *Service) PruneUnmanagedBackups(ctx context.Context) error {
	days := s.deps.Settings.GetIntSetting(ctx, "unmanagedBackupRetentionDays")
	if days <= 0 {
		return nil
	}
	sweep := types.UnmanagedBackupSweep{
		Now:       time.Now(),
		Retention: time.Duration(days) * 24 * time.Hour,
	}
	expired, err := s.expiredUnmanaged(ctx, sweep)
	if err != nil {
		return err
	}
	entries, err := s.backupsByID(ctx, expired)
	if err != nil {
		return err
	}
	byProject := make(map[string][]database.ProjectBackup)
	for _, entry := range entries {
		byProject[entry.ProjectID] = append(byProject[entry.ProjectID], entry)
	}
	var pruneErr error
	var held []string
	var releases []func(context.Context)
	defer func() {
		for _, releaseBackups := range releases {
			releaseBackups(context.WithoutCancel(ctx))
		}
	}()
	for projectID, group := range byProject {
		releaseBackups, holdErr := s.HoldBackups(ctx, projectID)
		if holdErr != nil {
			if !errors.Is(holdErr, errAlreadyRunning) {
				pruneErr = errors.Join(pruneErr, holdErr)
			}
			continue
		}
		releases = append(releases, releaseBackups)
		for _, entry := range group {
			held = append(held, entry.ID)
		}
	}
	if len(held) == 0 {
		return pruneErr
	}
	confirmed, err := s.expiredUnmanaged(ctx, types.UnmanagedBackupSweep{
		Now:       sweep.Now,
		Within:    held,
		Retention: sweep.Retention,
	})
	if err != nil {
		return errors.Join(pruneErr, err)
	}
	confirmedEntries, err := s.backupsByID(ctx, confirmed)
	if err != nil {
		return errors.Join(pruneErr, err)
	}
	return errors.Join(pruneErr, s.removeAll(ctx, confirmedEntries, true))
}

func (s *Service) expiredUnmanaged(ctx context.Context, sweep types.UnmanagedBackupSweep) ([]string, error) {
	candidates, err := s.deps.DB.ListScheduledProjectBackups(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to load unmanaged project backups: %w", err)
	}
	managed, err := s.policies.Managed(ctx)
	if err != nil {
		return nil, err
	}
	var orphaned []string
	for _, candidate := range candidates {
		if !managed[candidate.PolicyID] {
			orphaned = append(orphaned, candidate.ID)
		}
	}
	return backupInternal.ExpiredUnmanagedRunIDs(ctx, s.deps.DB, backupsTable, orphaned, sweep)
}

func (s *Service) DiscoverBackups(ctx context.Context, opts DiscoverOptions) (int, []string, error) {
	dockerClient, err := s.deps.Docker.GetClient(ctx)
	if err != nil {
		return 0, nil, err
	}
	var searched []searchedRepository
	var warnings []string
	var listErr error
	if opts.Local {
		local, localErr := s.deps.Repository.Local(ctx, dockerClient, backupInternal.LocalRepositoryOptions{ReadOnly: true})
		if localErr != nil {
			listErr = fmt.Errorf("open the local repository: %w", localErr)
		} else {
			searched = append(searched, searchedRepository{repository: local})
		}
	}
	ownInstance := s.deps.Settings.GetSettingsConfig().InstanceID.Value
	for _, destinationID := range opts.S3DestinationIDs {
		configuration, configErr := s.deps.RemoteDestinations.Configuration(ctx, destinationID)
		if configErr != nil {
			warnings = append(warnings, fmt.Sprintf("open remote destination %s: %v", destinationID, configErr))
			continue
		}
		roots, rootsErr := remotestore.ListRepositoryRoots(ctx, configuration, backupInternal.VolumeRoot)
		if rootsErr != nil {
			warnings = append(warnings, fmt.Sprintf("list repositories in remote destination %s: %v", destinationID, rootsErr))
			continue
		}
		for _, root := range roots {
			remote, remoteErr := s.deps.Repository.Remote(ctx, destinationID, root)
			if remoteErr != nil {
				warnings = append(warnings, fmt.Sprintf("open remote destination %s instance %s: %v", destinationID, root, remoteErr))
				continue
			}
			searched = append(searched, searchedRepository{
				configuration:   configuration,
				repository:      remote,
				s3DestinationID: destinationID,
				instanceID:      kit.Ternary(root == ownInstance, "", root),
			})
		}
	}
	var found []foundSnapshot
	for _, source := range searched {
		access, snapshotsErr := s.deps.Repository.Open(ctx, dockerClient, source.repository, backupInternal.PasswordOptions{ReadOnly: source.instanceID != ""})
		listed := access.Snapshots
		if snapshotsErr == nil && listed == nil {
			listed, snapshotsErr = s.deps.Engine.ListSnapshots(ctx, dockerClient, source.repository, access.Password)
		}
		switch {
		case snapshotsErr == nil:
		case errors.Is(snapshotsErr, backupInternal.ErrRepositoryMissing):
			continue
		case source.instanceID != "":
			slog.WarnContext(ctx, "Skipped another Arcane instance's backup repository that this instance cannot open", "repository", source.repository.ID, "error", snapshotsErr)
			continue
		case source.s3DestinationID == "":
			listErr = errors.Join(listErr, fmt.Errorf("list project snapshots in %s: %w", source.repository.ID, snapshotsErr))
			continue
		default:
			warnings = append(warnings, fmt.Sprintf("list project snapshots in %s: %v", source.repository.ID, snapshotsErr))
			continue
		}
		for _, snapshot := range listed {
			if slices.Contains(snapshot.Tags, backupInternal.ProjectSnapshotTag) {
				found = append(found, foundSnapshot{
					configuration:   source.configuration,
					snapshot:        snapshot,
					s3DestinationID: source.s3DestinationID,
					instanceID:      source.instanceID,
					source:          snapshotSource{password: access.Password, id: snapshot.ID, repository: source.repository},
				})
			}
		}
	}
	recorded, importWarnings, err := s.importSnapshots(ctx, dockerClient, found)
	warnings = append(warnings, importWarnings...)
	if err = errors.Join(listErr, err); err != nil && recorded > 0 {
		return recorded, warnings, fmt.Errorf("recorded %d project backups, but discovery was incomplete: %w", recorded, err)
	}
	return recorded, warnings, err
}

func (s *Service) DiscoverAfterRestore(ctx context.Context) error {
	if !s.deps.Settings.GetBoolSetting(ctx, backupInternal.ProjectDiscoveryPendingKey) {
		return nil
	}
	if err := s.deps.SyncProjects(ctx); err != nil {
		return fmt.Errorf("sync projects before discovering their backups: %w", err)
	}
	destinations, err := s.deps.RemoteDestinations.ListAllRemoteDestinations(ctx)
	if err != nil {
		return err
	}
	destinationIDs := make([]string, 0, len(destinations))
	for _, destination := range destinations {
		destinationIDs = append(destinationIDs, destination.ID)
	}
	count, warnings, err := s.DiscoverBackups(ctx, DiscoverOptions{S3DestinationIDs: destinationIDs, Local: true})
	slog.InfoContext(ctx, "Discovered project backups after a system restore", "recorded", count)
	for _, warning := range warnings {
		slog.WarnContext(ctx, "Project backup discovery after a system restore skipped a source", "error", warning)
	}
	if err != nil {
		return err
	}
	return s.deps.Settings.UpdateSetting(ctx, backupInternal.ProjectDiscoveryPendingKey, "false")
}

func (s *Service) importSnapshots(ctx context.Context, dockerClient *mobyClient.Client, found []foundSnapshot) (int, []string, error) {
	groups := make(map[string][]foundSnapshot)
	for _, snapshot := range found {
		if backupID := snapshot.snapshot.RunID(); backupID != "" {
			groups[backupID] = append(groups[backupID], snapshot)
		}
	}
	if len(groups) == 0 {
		return 0, nil, nil
	}
	backupIDs := slices.Sorted(maps.Keys(groups))
	s.discovery.Lock()
	defer s.discovery.Unlock()
	stored, err := s.backupsByID(ctx, backupIDs)
	if err != nil {
		return 0, nil, err
	}
	existing := make(map[string]database.ProjectBackup, len(stored))
	for _, entry := range stored {
		existing[entry.ID] = entry
	}
	references, err := s.deps.ListProjects(ctx)
	if err != nil {
		return 0, nil, err
	}
	managed, err := s.policies.Managed(ctx)
	if err != nil {
		return 0, nil, err
	}
	recorded := 0
	var warnings []string
	var importErr error
	for _, backupID := range backupIDs {
		snapshots := groups[backupID]
		slices.SortFunc(snapshots, func(a, b foundSnapshot) int {
			return cmp.Or(strings.Compare(a.s3DestinationID, b.s3DestinationID), a.snapshot.Time.Compare(b.snapshot.Time))
		})
		local := slices.IndexFunc(snapshots, func(snapshot foundSnapshot) bool { return snapshot.s3DestinationID == "" })
		remote := slices.IndexFunc(snapshots, func(snapshot foundSnapshot) bool { return snapshot.s3DestinationID != "" })
		snapshotAt := func(index int) foundSnapshot {
			if index < 0 {
				return foundSnapshot{}
			}
			return snapshots[index]
		}
		localSnapshot, remoteSnapshot := snapshotAt(local), snapshotAt(remote)
		largest := slices.MaxFunc(snapshots, func(a, b foundSnapshot) int {
			return cmp.Compare(a.snapshot.Summary.TotalBytesProcessed, b.snapshot.Summary.TotalBytesProcessed)
		})
		if entry, recordedBefore := existing[backupID]; recordedBefore {
			filled, fillWarnings, fillErr := s.addFoundCopies(ctx, dockerClient, entry, localSnapshot, remoteSnapshot, largest.snapshot.Summary.TotalBytesProcessed)
			warnings, importErr = append(warnings, fillWarnings...), errors.Join(importErr, fillErr)
			recorded += int(filled)
			continue
		}
		first := snapshots[kit.Ternary(local >= 0, local, remote)]
		projectID := snapshotTag(first.snapshot.Tags, projectTagPrefix)
		if slices.ContainsFunc(snapshots, func(snapshot foundSnapshot) bool { return snapshot.instanceID == "" }) &&
			!slices.ContainsFunc(references, func(project types.ProjectReference) bool { return project.ID == projectID }) {
			named := slices.DeleteFunc(slices.Clone(references), func(project types.ProjectReference) bool { return project.Name != first.snapshot.Label })
			if len(named) == 1 {
				projectID = named[0].ID
			}
		}
		if projectID == "" {
			continue
		}
		trigger, policyID := snapshotTag(first.snapshot.Tags, triggerTagPrefix), snapshotTag(first.snapshot.Tags, policyTagPrefix)
		if trigger != types.VolumeBackupTriggerSafety && (trigger != types.VolumeBackupTriggerScheduled || !managed[policyID]) {
			trigger, policyID = types.VolumeBackupTriggerManual, ""
		}
		releaseBackups, holdErr := s.HoldBackups(ctx, projectID)
		if holdErr != nil {
			importErr = errors.Join(importErr, holdErr)
			continue
		}
		var manifest types.ProjectManifest
		for _, copied := range []*foundSnapshot{&localSnapshot, &remoteSnapshot} {
			if copied.snapshot.ID == "" {
				continue
			}
			read, manifestErr := s.readManifest(ctx, dockerClient, copied.source)
			if manifestErr != nil {
				warnings = append(warnings, fmt.Sprintf("read the manifest of project backup %s: %v", backupID, manifestErr))
				*copied = foundSnapshot{}
				continue
			}
			manifest = read
		}
		if localSnapshot.snapshot.ID == "" && remoteSnapshot.snapshot.ID == "" {
			releaseBackups(ctx)
			continue
		}
		createdAt := cmp.Or(manifest.CreatedAt, slices.MinFunc(snapshots, func(a, b foundSnapshot) int { return a.snapshot.Time.Compare(b.snapshot.Time) }).snapshot.Time).UTC()
		entry := database.ProjectBackup{ //exhaustruct:enforce
			ID:                backupID,
			CreatedAt:         createdAt,
			UpdatedAt:         new(time.Now().UTC()),
			OrphanedAt:        nil,
			CompletedAt:       new(createdAt),
			ProjectID:         projectID,
			ProjectName:       cmp.Or(first.snapshot.Label, manifest.Project.Name),
			ComposeName:       manifest.Project.ComposeName,
			Status:            types.VolumeBackupStatusSucceeded,
			Trigger:           trigger,
			Destination:       backupInternal.Destination(backupInternal.DestinationOptions{Local: localSnapshot.snapshot.ID != "", Remote: remoteSnapshot.snapshot.ID != ""}),
			LocalSnapshotID:   localSnapshot.snapshot.ID,
			RemoteSnapshotID:  remoteSnapshot.snapshot.ID,
			S3DestinationID:   remoteSnapshot.s3DestinationID,
			PolicyID:          policyID,
			Error:             "",
			Volumes:           backupVolumes(manifest.Volumes),
			Size:              largest.snapshot.Summary.TotalBytesProcessed,
			StoppedContainers: false,
			Files:             !slices.Contains(first.snapshot.Tags, volumesOnlyTag),
			RemoteInstanceID:  remoteSnapshot.instanceID,
		}
		created, goneWarning, createErr := s.createFound(ctx, &entry, remoteSnapshot)
		releaseBackups(ctx)
		if goneWarning != "" {
			warnings = append(warnings, goneWarning)
		}
		if createErr != nil {
			importErr = errors.Join(importErr, createErr)
			continue
		}
		recorded += kit.Ternary(created, 1, 0)
	}
	return recorded, warnings, importErr
}

func (s *Service) checkFoundDestination(ctx context.Context, found foundSnapshot) error {
	current, err := s.deps.RemoteDestinations.Configuration(ctx, found.s3DestinationID)
	if err != nil {
		return err
	}
	if !remotestore.SameLocation(found.configuration, current) {
		return errors.New("remote destination was moved while its backups were listed")
	}
	return nil
}

func (s *Service) createFound(ctx context.Context, entry *database.ProjectBackup, remote foundSnapshot) (created bool, warning string, err error) {
	defer s.deps.RemoteDestinations.Hold(entry.S3DestinationID)()
	if entry.RemoteSnapshotID != "" {
		if destinationErr := s.checkFoundDestination(ctx, remote); destinationErr != nil {
			warning = fmt.Sprintf("open the remote destination of project backup %s: %v", entry.ID, destinationErr)
			if entry.LocalSnapshotID == "" {
				return false, warning, nil
			}
			entry.Destination, entry.RemoteSnapshotID, entry.S3DestinationID, entry.RemoteInstanceID = types.VolumeBackupDestinationLocal, "", "", ""
		}
	}
	err = s.deps.DB.CreateProjectBackup(ctx, database.CreateProjectBackupParams(*entry))
	return err == nil, warning, err
}

func (s *Service) addFoundCopies(ctx context.Context, dockerClient *mobyClient.Client, entry database.ProjectBackup, localSnapshot, remoteSnapshot foundSnapshot, size int64) (int64, []string, error) {
	interrupted := entry.Status == types.VolumeBackupStatusFailed && (entry.Error == interruptedError || (entry.LocalSnapshotID == "" && entry.RemoteSnapshotID == ""))
	if !interrupted && entry.Status != types.VolumeBackupStatusSucceeded {
		return 0, nil, nil
	}
	var warnings []string
	for index, copied := range []*foundSnapshot{&localSnapshot, &remoteSnapshot} {
		saved := []string{entry.LocalSnapshotID, entry.RemoteSnapshotID}[index]
		if copied.snapshot.ID == "" || (saved != "" && (!interrupted || saved != copied.snapshot.ID)) {
			continue
		}
		releaseBackups, holdErr := s.HoldBackups(ctx, entry.ProjectID)
		if holdErr != nil {
			return 0, nil, holdErr
		}
		_, readErr := s.readManifest(ctx, dockerClient, copied.source)
		releaseBackups(ctx)
		if readErr != nil {
			warnings = append(warnings, fmt.Sprintf("read the manifest of project backup %s: %v", entry.ID, readErr))
			*copied = foundSnapshot{}
		}
	}
	defer s.deps.RemoteDestinations.Hold(remoteSnapshot.s3DestinationID)()
	if remoteSnapshot.snapshot.ID != "" {
		if destinationErr := s.checkFoundDestination(ctx, remoteSnapshot); destinationErr != nil {
			warnings = append(warnings, fmt.Sprintf("open the remote destination of project backup %s: %v", entry.ID, destinationErr))
			remoteSnapshot = foundSnapshot{}
		}
	}
	hasLocal, hasRemote := localSnapshot.snapshot.ID != "", remoteSnapshot.snapshot.ID != ""
	addLocal, addRemote := hasLocal && entry.LocalSnapshotID == "", hasRemote && entry.RemoteSnapshotID == ""
	verified := interrupted && ((hasLocal && localSnapshot.snapshot.ID == entry.LocalSnapshotID) || (hasRemote && remoteSnapshot.snapshot.ID == entry.RemoteSnapshotID))
	if !addLocal && !addRemote && !verified {
		return 0, warnings, nil
	}
	filled, err := s.deps.DB.AddFoundProjectBackupCopies(ctx, database.AddFoundProjectBackupCopiesParams{ //exhaustruct:enforce
		Destination: backupInternal.Destination(backupInternal.DestinationOptions{
			Local:  entry.LocalSnapshotID != "" || hasLocal,
			Remote: entry.RemoteSnapshotID != "" || hasRemote,
		}),
		FoundLocalSnapshotID:  kit.Ternary(addLocal, &localSnapshot.snapshot.ID, nil),
		FoundRemoteSnapshotID: kit.Ternary(addRemote, &remoteSnapshot.snapshot.ID, nil),
		S3DestinationID:       kit.Ternary(addRemote, &remoteSnapshot.s3DestinationID, nil),
		RemoteInstanceID:      kit.Ternary(addRemote, &remoteSnapshot.instanceID, nil),
		Error:                 kit.Ternary(interrupted, new(""), nil),
		Size:                  kit.Ternary(interrupted, &size, nil),
		UpdatedAt:             new(time.Now().UTC()),
		ID:                    entry.ID,
		Status:                entry.Status,
		LocalSnapshotID:       entry.LocalSnapshotID,
		RemoteSnapshotID:      entry.RemoteSnapshotID,
	})
	return filled, warnings, err
}

func snapshotTag(tags []string, prefix string) string {
	for _, tag := range tags {
		if value, found := strings.CutPrefix(tag, prefix); found {
			return value
		}
	}
	return ""
}

func (s *Service) StartRestore(ctx context.Context, opts StartRestoreOptions) (string, error) {
	entry, err := s.restorable(ctx, opts.ProjectID, opts.BackupID)
	if err != nil {
		return "", err
	}
	project, err := s.deps.Project(ctx, opts.ProjectID, projectDetails)
	if err != nil {
		return "", err
	}
	if project.IsArchived {
		return "", common.ErrProjectArchived
	}
	var included []string
	for _, volume := range entry.Volumes {
		if volume.Included && (volume.Kind != types.ProjectVolumeBind || opts.Request.Volumes != nil) {
			included = append(included, volume.Key)
		}
	}
	keys, err := projects.SelectBackupVolumes(included, opts.Request.Volumes)
	if err != nil {
		return "", common.Classify(common.ErrValidation, err)
	}
	files := *cmp.Or(opts.Request.Files, new(entry.Files))
	switch {
	case files && !entry.Files:
		return "", common.Classify(common.ErrValidation, errors.New("the backup does not include the project files; restore only its volumes"))
	case !files && len(keys) == 0:
		return "", common.Classify(common.ErrValidation, errors.New("select the project files or at least one volume to restore"))
	}
	targets, err := s.restoreTargets(ctx, project, entry.Volumes, keys)
	if err != nil {
		return "", err
	}
	active, _, err := s.containerUse(ctx, cmp.Or(project.ComposeName, entry.ComposeName))
	if err != nil {
		return "", err
	}
	manifest, err := s.Manifest(ctx, opts.ProjectID, entry.ID)
	if err != nil {
		return "", err
	}
	create, err := s.missingVolumes(ctx, project, manifest, targets)
	if err != nil {
		return "", err
	}
	p := restorePlan{
		RestoreState: backupInternal.RestoreState{Redeploy: opts.Request.Redeploy, Create: create, MayStop: len(active) > 0},
		ID:           uuid.New().String(),
		BackupID:     entry.ID,
		ProjectID:    project.ID,
		Volumes:      targets,
		Files:        files,
	}
	if permErr := common.Classify(common.ErrForbidden, middleware.RequireResourcePermissions(ctx, opts.EnvironmentID, authz.ResourceTypeProject, opts.ProjectID, p.extraPermissions())); permErr != nil {
		return "", permErr
	}
	requester := backupInternal.NewResourceRequester(ctx, opts.User, opts.EnvironmentID, authz.PermProjectsRestore, authz.ResourceTypeProject, opts.ProjectID)
	if authorizeErr := s.deps.Engine.Authorize(ctx, requester); authorizeErr != nil {
		return "", authorizeErr
	}
	keysToAdmit := admissions(p.ProjectID, p.volumeNames())
	leases, err := s.admit(ctx, keysToAdmit, "")
	if err != nil {
		return "", err
	}
	releaseHeld := s.hold(keysToAdmit, p.ID, leases)
	activityID, err := s.flow.Submit(ctx, s.restores, restoreRun{Requester: requester, User: opts.User, Plan: p}, activity.StartRequest{
		EnvironmentID: opts.EnvironmentID, ResourceType: new("project"), ResourceID: new(project.ID), ResourceName: new(project.Name), StartedBy: &opts.User,
		Step: "Restoring backup", LatestMessage: "Restoring project backup",
		Metadata: database.JSON{"action": backupInternal.ProjectRestoreAction, "backupId": entry.ID},
	})
	if err != nil {
		releaseHeld(ctx)
		return "", err
	}
	go func() {
		background := context.WithoutCancel(ctx)
		_, _ = s.flow.Wait(background, s.restores, activityID)
		releaseHeld(background)
	}()
	return activityID, nil
}

func (s *Service) restoreTargets(ctx context.Context, project types.Project, captured []types.ProjectBackupVolume, keys []string) ([]types.ProjectBackupRestoreVolume, error) {
	binds, err := s.binds(ctx, project)
	if err != nil {
		return nil, err
	}
	classified := append(projects.ClassifyProjectVolumes(project), binds...)
	targets := make([]types.ProjectBackupRestoreVolume, 0, len(keys))
	for _, key := range keys {
		source := slices.IndexFunc(captured, func(volume types.ProjectBackupVolume) bool { return volume.Key == key && volume.Included })
		current := slices.IndexFunc(classified, func(volume types.ProjectVolume) bool { return volume.Key == key })
		switch {
		case source < 0:
			return nil, common.Classify(common.ErrValidation, fmt.Errorf("the backup does not include the data of volume %s", key))
		case current < 0:
			return nil, common.Classify(common.ErrValidation, fmt.Errorf("project %s no longer has volume %s", project.Name, key))
		case classified[current].Kind == types.ProjectVolumeBind && (captured[source].Kind != types.ProjectVolumeBind || captured[source].Name != key):
			return nil, common.Classify(common.ErrValidation, fmt.Errorf("backup bind mount does not match %s", key))
		case !classified[current].Included:
			return nil, common.Classify(common.ErrValidation, fmt.Errorf("volume %s now keeps its data outside Docker (%s), so it cannot be restored", key, classified[current].Kind))
		}
		targets = append(targets, types.ProjectBackupRestoreVolume{Key: key, Snapshot: captured[source].Name, Name: classified[current].Name})
	}
	return targets, nil
}

func (p restorePlan) extraPermissions() []string {
	permissions := slices.Concat(
		kit.Ternary(p.Files, []string{authz.PermProjectsUpdate}, nil),
		kit.Ternary(len(p.Create) > 0, []string{authz.PermVolumesCreate}, nil),
	)
	switch {
	case p.MayStop:
		return append(permissions, policies.StopPermissions...)
	case kit.FromPtr(p.Redeploy):
		return append(permissions, authz.PermProjectsDeploy)
	}
	return permissions
}

func (p restorePlan) volumeNames() []string {
	names := make([]string, 0, len(p.Volumes))
	for _, volume := range p.Volumes {
		names = append(names, volume.Name)
	}
	return slices.Compact(slices.Sorted(slices.Values(names)))
}

func (p restorePlan) safetyVolumes() []types.ProjectBackupRestoreVolume {
	existing := make([]types.ProjectBackupRestoreVolume, 0, len(p.Volumes))
	for _, volume := range p.Volumes {
		if !slices.ContainsFunc(p.Create, func(created mobyClient.VolumeCreateOptions) bool { return created.Name == volume.Name }) {
			existing = append(existing, types.ProjectBackupRestoreVolume{Key: volume.Key, Snapshot: volume.Name, Name: volume.Name})
		}
	}
	return existing
}

func (s *Service) runRestore(ctx context.Context, t flow.Task) (any, error) {
	var input restoreRun
	if err := t.Payload(&input); err != nil {
		return nil, err
	}
	if t.Recovered() {
		return nil, s.recoverRestore(ctx, input, t.ActivityID())
	}
	unlock, err := s.lockRestore(ctx, input.Plan)
	if err != nil {
		return nil, err
	}
	defer unlock()
	p, err := s.prepareRestore(ctx, input.Plan)
	if err != nil {
		return nil, err
	}
	if authorizeErr := s.authorize(ctx, input.Requester, append([]string{input.Requester.Permission}, p.extraPermissions()...)...); authorizeErr != nil {
		return nil, authorizeErr
	}
	if recordErr := s.record(ctx, p.ID, p); recordErr != nil {
		return nil, recordErr
	}
	if applyErr := s.restoreSteps(input, t.ActivityID(), p).Apply(ctx, p.RestoreState); applyErr != nil {
		return nil, applyErr
	}
	return types.SchedulerOutcome{Status: types.RunStatusSucceeded, Message: "Project backup restored successfully"}, nil
}

func (s *Service) recoverRestore(ctx context.Context, input restoreRun, activityID string) error {
	previous, _ := jobcontext.Run(ctx)
	index := slices.IndexFunc(previous.Outcome.Targets, func(target types.TargetOutcome) bool {
		return target.ID == input.Plan.ID && len(target.RecoveryData) > 0
	})
	if index < 0 {
		return errors.New("the restore was interrupted by a restart before it changed the project; nothing was restored")
	}
	entry, loadErr := s.deps.DB.GetActivity(ctx, activityID)
	if loadErr != nil && !errors.Is(loadErr, sql.ErrNoRows) {
		return loadErr
	}
	if entry.Status == string(types.ActivityStatusFailed) {
		return errors.New("the restore was interrupted by a system restore; the project was left as it is")
	}
	var recorded restorePlan
	if err := json.Unmarshal(previous.Outcome.Targets[index].RecoveryData, &recorded); err != nil {
		return err
	}
	unlock, err := s.lockRestore(ctx, recorded)
	if errors.Is(err, common.ErrConflict) {
		return fmt.Errorf("%w: %w", actor.ErrJobRejected, err)
	}
	if err != nil {
		return err
	}
	defer unlock()
	return s.restoreSteps(input, activityID, recorded).Rollback(ctx, recorded.RestoreState, errors.New("the restore was interrupted by a restart"))
}

func (s *Service) lockRestore(ctx context.Context, p restorePlan) (func(), error) {
	leases, err := s.admit(ctx, admissions(p.ProjectID, p.volumeNames()), p.ID)
	if err != nil {
		return nil, err
	}
	unlockProject, err := s.deps.LockProject(ctx, "restore project", p.ProjectID)
	if err != nil {
		release(context.WithoutCancel(ctx), leases)
		return nil, err
	}
	project, err := s.deps.Project(ctx, p.ProjectID, projectDetails)
	if err != nil {
		unlockProject()
		release(context.WithoutCancel(ctx), leases)
		return nil, err
	}
	locked := append(p.volumeNames(), plan{Volumes: projects.ClassifyProjectVolumes(project)}.mountedVolumeNames()...)
	unlockVolumes, err := s.deps.LockVolumes(ctx, slices.Compact(slices.Sorted(slices.Values(locked))))
	if err != nil {
		unlockProject()
		release(context.WithoutCancel(ctx), leases)
		return nil, err
	}
	return func() {
		unlockVolumes()
		unlockProject()
		release(context.WithoutCancel(ctx), leases)
	}, nil
}

func (s *Service) prepareRestore(ctx context.Context, p restorePlan) (restorePlan, error) {
	manifest, err := s.Manifest(ctx, p.ProjectID, p.BackupID)
	if err != nil {
		return restorePlan{}, err
	}
	project, err := s.deps.Project(ctx, p.ProjectID, projectDetails)
	if err != nil {
		return restorePlan{}, err
	}
	if project.IsArchived {
		return restorePlan{}, common.ErrProjectArchived
	}
	composeName := cmp.Or(project.ComposeName, kit.Ternary(len(p.Volumes) == 0, manifest.Project.ComposeName, ""))
	if composeName == "" {
		return restorePlan{}, common.Classify(common.ErrValidation, fmt.Errorf("the compose files of project %s cannot be loaded; fix them before restoring it", project.Name))
	}
	keys := make([]string, 0, len(p.Volumes))
	for _, volume := range p.Volumes {
		keys = append(keys, volume.Key)
	}
	targets, err := s.restoreTargets(ctx, project, backupVolumes(manifest.Volumes), keys)
	if err != nil {
		return restorePlan{}, err
	}
	if !slices.Equal(targets, p.Volumes) {
		return restorePlan{}, common.Classify(common.ErrConflict, fmt.Errorf("the volumes of project %s changed after the restore was requested; start it again", project.Name))
	}
	if checkErr := s.checkInPlace(ctx, project, p.Files); checkErr != nil {
		return restorePlan{}, checkErr
	}
	active, inUse, err := s.containerUse(ctx, composeName, p.volumeNames()...)
	if err != nil {
		return restorePlan{}, err
	}
	if freeErr := volumesFree(project.Name, p.volumeNames(), inUse); freeErr != nil {
		return restorePlan{}, freeErr
	}
	create, err := s.missingVolumes(ctx, project, manifest, targets)
	if err != nil {
		return restorePlan{}, err
	}
	if len(active) > 0 && !p.MayStop {
		return restorePlan{}, common.Classify(common.ErrConflict, fmt.Errorf("project %s started after the restore was requested; start the restore again", project.Name))
	}
	return restorePlan{
		RestoreState: backupInternal.RestoreState{Redeploy: p.Redeploy, Create: create, MayStop: p.MayStop, Running: len(active) > 0},
		ID:           p.ID,
		BackupID:     p.BackupID,
		ProjectID:    p.ProjectID,
		ProjectPath:  kit.Ternary(p.Files, project.Path, ""),
		ComposeName:  composeName,
		Volumes:      targets,
		Files:        p.Files,
	}, nil
}

func (s *Service) checkInPlace(ctx context.Context, project types.Project, files bool) error {
	runsArcane, err := s.deps.RunsArcane(ctx, project.ID)
	if err != nil {
		return err
	}
	if runsArcane {
		return common.Classify(common.ErrValidation, fmt.Errorf("project %s runs Arcane itself, so it cannot be restored in place; restore it as a new project instead", project.Name))
	}
	found, err := s.deps.ProjectContainers(ctx, project.ID)
	if err != nil {
		return fmt.Errorf("list containers: %w", err)
	}
	for _, c := range found {
		if c.State == mobyContainer.StatePaused {
			return common.Classify(common.ErrConflict, fmt.Errorf("container %s of project %s is paused; unpause or stop it before restoring", docker.ContainerNameFromNames(c.Names), project.Name))
		}
	}
	if !files {
		return nil
	}
	gitOpsOwned, err := s.deps.GitOpsOwned(ctx, project.ID)
	if err != nil {
		return err
	}
	if gitOpsOwned {
		return common.Classify(common.ErrValidation, fmt.Errorf(
			"a GitOps sync manages files of project %s, so they cannot be restored in place; restore only its volumes, or restore it as a new project", project.Name,
		))
	}
	dockerClient, err := s.deps.Docker.GetClient(ctx)
	if err != nil {
		return err
	}
	mounts, err := projectSourceMounts(ctx, dockerClient, backupInternal.SourceMountOptions{ContainerPath: project.Path, Target: "/project", Writable: true})
	if err != nil {
		return err
	}
	if len(mounts) > 1 {
		return common.Classify(common.ErrValidation, fmt.Errorf(
			"the folder of project %s holds other mounts in the Arcane container (%s), so its files cannot be restored in place; restore it as a new project instead",
			project.Name, strings.Join(nestedTargets(mounts), ", "),
		))
	}
	return s.deps.SoleDirectory(ctx, project)
}

func volumesFree(projectName string, names []string, inUse map[string]bool) error {
	for _, name := range names {
		if storageInUse(name, inUse) {
			return common.Classify(common.ErrConflict, fmt.Errorf("volume %s is mounted by a running container outside project %s; stop it before restoring", name, projectName))
		}
	}
	return nil
}

func (s *Service) missingVolumes(ctx context.Context, project types.Project, manifest types.ProjectManifest, targets []types.ProjectBackupRestoreVolume) ([]mobyClient.VolumeCreateOptions, error) {
	resolved, _, err := projects.ResolveProjectVolumes(ctx, projects.ResolveProjectVolumesOptions{
		Project:     project,
		Inspect:     s.deps.Volume,
		BackupStore: s.deps.BackupStore(ctx),
	})
	if err != nil {
		return nil, err
	}
	var create []mobyClient.VolumeCreateOptions
	for _, target := range targets {
		if filepath.IsAbs(target.Key) {
			continue
		}
		current := resolved[slices.IndexFunc(resolved, func(volume types.ProjectVolume) bool { return volume.Key == target.Key })]
		switch {
		case common.HasDotSegment(target.Name):
			return nil, common.Classify(common.ErrValidation, fmt.Errorf("volume %s: %w", target.Name, common.ErrDotSegmentReference))
		case slices.ContainsFunc(create, func(options mobyClient.VolumeCreateOptions) bool { return options.Name == target.Name }):
			continue
		case !current.Missing && !current.Included:
			return nil, common.Classify(common.ErrValidation, fmt.Errorf("volume %s now keeps its data outside Docker, so it cannot be restored", target.Name))
		case !current.Missing:
			continue
		}
		recorded := slices.IndexFunc(manifest.Volumes, func(volume types.ProjectVolume) bool { return volume.Key == target.Key })
		options, optionsErr := projects.ComposeVolumeTargetCreateOptions(target.Name, projects.NewComposeVolumeTarget(project.ComposeName, current, manifest.Volumes[recorded].DockerLabels))
		if optionsErr != nil {
			return nil, optionsErr
		}
		create = append(create, options)
	}
	return create, nil
}

func (s *Service) restoreSteps(input restoreRun, activityID string, p restorePlan) backupInternal.RestoreSteps {
	report := func(ctx context.Context, message string) {
		activity.AppendOrWarn(ctx, s.deps.Activities, activityID, activity.AppendMessageRequest{Level: types.ActivityMessageLevelInfo, Message: message})
	}
	return backupInternal.RestoreSteps{
		Docker:       s.deps.Docker,
		DeleteVolume: s.deps.DeleteVolume,
		User:         input.User,
		Report:       report,
		Record: func(ctx context.Context, state backupInternal.RestoreState) error {
			p.RestoreState = state
			return s.record(ctx, p.ID, p)
		},
		Hold: s.deps.Repository.HoldLocal,
		Stop: func(ctx context.Context, state backupInternal.RestoreState) error {
			active, _, err := s.containerUse(ctx, p.ComposeName)
			switch {
			case err != nil || len(active) == 0:
				return err
			case !state.MayStop:
				return common.Classify(common.ErrConflict, fmt.Errorf("container %s was started during the restore", docker.ContainerNameFromNames(active[0].Names)))
			}
			return backupInternal.ProjectStop{
				Docker:    s.deps.Docker,
				Stop:      s.deps.StopProject,
				User:      input.User,
				ProjectID: p.ProjectID,
				Compose:   p.ComposeName,
				Active:    active,
			}.Run(ctx)
		},
		Deploy: func(ctx context.Context) error {
			return s.deps.Deploy(ctx, p.ProjectID, input.User, nil)
		},
		Safety: func(ctx context.Context) (string, error) { return s.safetyBackup(ctx, p) },
		InUse: func(ctx context.Context) error {
			active, inUse, err := s.containerUse(ctx, p.ComposeName, p.volumeNames()...)
			switch {
			case err != nil:
				return err
			case len(active) > 0:
				return common.Classify(common.ErrConflict, fmt.Errorf("container %s was started during the safety backup", docker.ContainerNameFromNames(active[0].Names)))
			}
			return volumesFree(p.ComposeName, p.volumeNames(), inUse)
		},
		Write: func(ctx context.Context, safetyID string) error {
			if safetyID == "" {
				return s.RestoreTo(ctx, types.ProjectBackupRestore{ProjectID: p.ProjectID, BackupID: p.BackupID, ProjectPath: p.ProjectPath, Volumes: p.Volumes, Report: report})
			}
			return s.RestoreTo(ctx, types.ProjectBackupRestore{ProjectID: p.ProjectID, BackupID: safetyID, ProjectPath: p.ProjectPath, Volumes: p.safetyVolumes(), Report: report})
		},
		Written: nil,
		Verify:  func(ctx context.Context) error { return s.verifyRestore(ctx, p) },
		Discard: nil,
	}
}

func (s *Service) safetyBackup(ctx context.Context, p restorePlan) (string, error) {
	project, err := s.deps.Project(ctx, p.ProjectID, projectDetails)
	if err != nil {
		return "", err
	}
	existing := make([]string, 0, len(p.Volumes))
	for _, target := range p.safetyVolumes() {
		existing = append(existing, target.Key)
	}
	captured, err := s.inspectVolumes(ctx, project, existing, false)
	if err != nil {
		return "", err
	}
	dockerClient, err := s.deps.Docker.GetClient(ctx)
	if err != nil {
		return "", err
	}
	now := time.Now().UTC()
	entry := &database.ProjectBackup{ //exhaustruct:enforce
		ID:                uuid.New().String(),
		CreatedAt:         now,
		UpdatedAt:         &now,
		OrphanedAt:        nil,
		CompletedAt:       nil,
		ProjectID:         project.ID,
		ProjectName:       project.Name,
		ComposeName:       cmp.Or(project.ComposeName, p.ComposeName),
		Status:            types.VolumeBackupStatusRunning,
		Trigger:           types.VolumeBackupTriggerSafety,
		Destination:       types.VolumeBackupDestinationLocal,
		LocalSnapshotID:   "",
		RemoteSnapshotID:  "",
		S3DestinationID:   "",
		PolicyID:          "",
		Error:             "",
		Volumes:           backupVolumes(captured),
		Size:              0,
		StoppedContainers: false,
		Files:             p.Files,
		RemoteInstanceID:  "",
	}
	if createErr := s.deps.DB.CreateProjectBackup(ctx, database.CreateProjectBackupParams(*entry)); createErr != nil {
		return "", fmt.Errorf("failed to save the safety backup: %w", createErr)
	}
	safety := plan{BackupID: entry.ID, ProjectID: project.ID, Volumes: captured, LocalEnabled: true, Files: p.Files}
	err = s.deps.Repository.WriteRunSnapshots(ctx, dockerClient, snapshotRun(entry, safety), backupInternal.SnapshotWrite{
		Capture: func(ctx context.Context, repository backupInternal.Repository, password string) (backupInternal.Snapshot, error) {
			return s.snapshot(ctx, entry, safety, nil, repository, password)
		},
		Save: s.saveSnapshots(entry),
	})
	if completeErr := s.complete(ctx, entry, err, false); completeErr != nil {
		return "", completeErr
	}
	return entry.ID, nil
}

func (s *Service) verifyRestore(ctx context.Context, p restorePlan) error {
	if p.ProjectPath == "" {
		return nil
	}
	project, err := s.deps.Project(ctx, p.ProjectID, projectDetails)
	if err != nil {
		return err
	}
	if project.ComposeName != p.ComposeName {
		if rewriteErr := s.deps.RewriteComposeName(ctx, p.ProjectID, p.ComposeName); rewriteErr != nil {
			return fmt.Errorf("set the Compose project name %s in the restored files: %w", p.ComposeName, rewriteErr)
		}
		if project, err = s.deps.Project(ctx, p.ProjectID, projectDetails); err != nil {
			return err
		}
	}
	if project.ComposeName != p.ComposeName {
		return common.Classify(common.ErrConflict, fmt.Errorf(
			"the restored files name the Compose project %q instead of %q, and it could not be changed back; restore the backup as a new project instead",
			project.ComposeName, p.ComposeName,
		))
	}
	binds, err := s.binds(ctx, project)
	if err != nil {
		return err
	}
	classified := append(projects.ClassifyProjectVolumes(project), binds...)
	for _, target := range p.Volumes {
		if !slices.ContainsFunc(classified, func(volume types.ProjectVolume) bool { return volume.Key == target.Key && volume.Name == target.Name }) {
			return common.Classify(common.ErrConflict, fmt.Errorf(
				"the restored compose files no longer name volume %s %s, so the project would not use its restored data; restore the backup as a new project instead",
				target.Key, target.Name,
			))
		}
	}
	return nil
}

func (s *Service) Manifest(ctx context.Context, projectID, backupID string) (types.ProjectManifest, error) {
	entry, err := s.restorable(ctx, projectID, backupID)
	if err != nil {
		return types.ProjectManifest{}, err
	}
	dockerClient, err := s.deps.Docker.GetClient(ctx)
	if err != nil {
		return types.ProjectManifest{}, err
	}
	_, manifest, err := s.open(ctx, dockerClient, entry)
	return manifest, err
}

func (s *Service) RestoreTo(ctx context.Context, opts types.ProjectBackupRestore) error {
	if opts.ProjectPath == "" && len(opts.Volumes) == 0 {
		return nil
	}
	if opts.LockVolumes {
		names := restorePlan{Volumes: opts.Volumes}.volumeNames()
		leases, admitErr := s.admit(ctx, volumeAdmissions(names), "restore-to:"+opts.BackupID)
		if admitErr != nil {
			return admitErr
		}
		defer release(context.WithoutCancel(ctx), leases)
		unlock, lockErr := s.deps.LockVolumes(ctx, names)
		if lockErr != nil {
			return lockErr
		}
		defer unlock()
	}
	entry, err := s.restorable(ctx, opts.ProjectID, opts.BackupID)
	if err != nil {
		return err
	}
	dockerClient, err := s.deps.Docker.GetClient(ctx)
	if err != nil {
		return err
	}
	source, manifest, err := s.open(ctx, dockerClient, entry)
	if err != nil {
		return err
	}
	envPath := filepath.Join(opts.ProjectPath, projects.EffectiveEnvFileName)
	var projectMounts []mobyMount.Mount
	var liveEnv string
	var liveErr error
	if opts.ProjectPath != "" {
		liveEnv, liveErr = filepath.EvalSymlinks(envPath)
		projectMounts, err = projectSourceMounts(ctx, dockerClient, backupInternal.SourceMountOptions{
			ContainerPath: opts.ProjectPath,
			Target:        path.Join(backupInternal.RestoreRoot, "project"),
			Writable:      true,
		})
		if err != nil {
			return err
		}
		if len(projectMounts) > 1 {
			return common.Classify(common.ErrValidation, fmt.Errorf("the project folder holds other mounts in the Arcane container (%s); its files were not restored",
				strings.Join(nestedTargets(projectMounts), ", ")))
		}
	}
	parts := make([]backupInternal.RestorePart, 0, len(opts.Volumes))
	for _, volume := range opts.Volumes {
		parts = append(parts, backupInternal.RestorePart{Key: volume.Key, Snapshot: volume.Snapshot, Target: volume.Name})
	}
	target, options, err := backupInternal.RestoreLayout(projectMounts, parts, plan{Volumes: manifest.Volumes}.volumeNames())
	if err != nil {
		return err
	}
	if restoreErr := s.deps.Engine.RestoreSnapshot(ctx, dockerClient, source.repository, source.password, source.id, target, options); restoreErr != nil {
		return fmt.Errorf("failed to restore the project snapshot: %w", restoreErr)
	}
	if opts.OwnEnv && opts.ProjectPath != "" {
		if linkErr := projects.OwnLinks(ctx, opts.ProjectPath, manifest.ProjectDirs, opts.Report); linkErr != nil {
			return linkErr
		}
	}
	if opts.ProjectPath == "" || !manifest.ExternalEnv {
		return nil
	}
	env, err := s.deps.Engine.ReadSnapshotTextFile(ctx, dockerClient, source.repository, source.password, source.id, path.Join("meta", envName))
	if err != nil {
		return fmt.Errorf("read the .env file the backup stored: %w", err)
	}
	projectsRoot, err := s.deps.ProjectRoot(ctx, opts.ProjectPath)
	if err != nil {
		return err
	}
	if opts.OwnEnv {
		return s.restoreEnv(ctx, projectsRoot, opts, "", env)
	}
	restoredEnv, err := filepath.EvalSymlinks(envPath)
	if errors.Is(err, fs.ErrNotExist) {
		return s.restoreEnv(ctx, projectsRoot, types.ProjectBackupRestore{ProjectPath: opts.ProjectPath, OwnEnv: true}, "", env)
	}
	if err != nil {
		return fmt.Errorf("resolve the restored .env file: %w", err)
	}
	if entry.Trigger != types.VolumeBackupTriggerSafety && (liveErr != nil || liveEnv != restoredEnv) {
		return common.Classify(common.ErrConflict, fmt.Errorf("the backup's .env links to %s, not to the project's current .env file, so its contents were not restored", restoredEnv))
	}
	return s.restoreEnv(ctx, projectsRoot, opts, restoredEnv, env)
}

func (s *Service) restoreEnv(ctx context.Context, projectsRoot string, opts types.ProjectBackupRestore, file, content string) error {
	if opts.OwnEnv {
		if err := projects.RemoveProjectFile(ctx, projectsRoot, opts.ProjectPath, projects.EffectiveEnvFileName); err != nil {
			return err
		}
		if err := (acfs.Root{Path: opts.ProjectPath}).Write(ctx, "/"+projects.EffectiveEnvFileName, []byte(content), acfs.WriteOptions{Mode: 0o600}); err != nil {
			return fmt.Errorf("restore the .env file the backup stored: %w", err)
		}
		return nil
	}
	sharer, err := s.envSharer(ctx, opts.ProjectID, file)
	if err != nil {
		return err
	}
	if sharer != "" {
		opts.Report(ctx, fmt.Sprintf("The .env file %s was left as it is, since project %s uses it too; only the link to it was restored", file, sharer))
		return nil
	}
	if err = projects.WriteProjectFile(ctx, projectsRoot, opts.ProjectPath, projects.EffectiveEnvFileName, content); err != nil {
		return fmt.Errorf("restore the .env file the backup stored: %w", err)
	}
	return nil
}

func (s *Service) envSharer(ctx context.Context, projectID, file string) (string, error) {
	all, err := s.deps.Projects(ctx)
	if err != nil {
		return "", err
	}
	for _, other := range all {
		if other.ID == projectID {
			continue
		}
		target, resolveErr := filepath.EvalSymlinks(filepath.Join(other.Path, projects.EffectiveEnvFileName))
		if resolveErr == nil && target == file {
			return other.Name, nil
		}
	}
	return "", nil
}

func (s *Service) restorable(ctx context.Context, projectID, backupID string) (*database.ProjectBackup, error) {
	entry, err := s.load(ctx, backupID)
	if err != nil {
		return nil, err
	}
	switch {
	case entry.ProjectID != projectID:
		return nil, common.Classify(common.ErrNotFound, errors.New("project backup not found"))
	case entry.Status != types.VolumeBackupStatusSucceeded || (entry.LocalSnapshotID == "" && entry.RemoteSnapshotID == ""):
		return nil, common.Classify(common.ErrValidation, errors.New("only a backup that succeeded can be restored"))
	}
	return entry, nil
}

func (s *Service) open(ctx context.Context, dockerClient *mobyClient.Client, entry *database.ProjectBackup) (snapshotSource, types.ProjectManifest, error) {
	var errs []error
	for _, remote := range []bool{false, true} {
		id := kit.Ternary(remote, entry.RemoteSnapshotID, entry.LocalSnapshotID)
		if id == "" {
			continue
		}
		repository, err := s.repository(ctx, dockerClient, entry, remote)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		access, err := s.deps.Repository.Open(ctx, dockerClient, repository, backupInternal.PasswordOptions{ReadOnly: remote && entry.RemoteInstanceID != ""})
		if err != nil {
			errs = append(errs, err)
			continue
		}
		source := snapshotSource{repository: repository, password: access.Password, id: id}
		manifest, err := s.readManifest(ctx, dockerClient, source)
		if err == nil {
			return source, manifest, nil
		}
		errs = append(errs, err)
	}
	return snapshotSource{}, types.ProjectManifest{}, errors.Join(errs...)
}

func (s *Service) repository(ctx context.Context, dockerClient *mobyClient.Client, entry *database.ProjectBackup, remote bool) (backupInternal.Repository, error) {
	if remote {
		return s.deps.Repository.Remote(ctx, entry.S3DestinationID, entry.RemoteInstanceID)
	}
	return s.deps.Repository.Local(ctx, dockerClient, backupInternal.LocalRepositoryOptions{})
}

func (s *Service) readManifest(ctx context.Context, dockerClient *mobyClient.Client, source snapshotSource) (types.ProjectManifest, error) {
	text, err := s.deps.Engine.ReadSnapshotTextFile(ctx, dockerClient, source.repository, source.password, source.id, path.Join("meta", manifestName))
	if err != nil {
		return types.ProjectManifest{}, err
	}
	var manifest types.ProjectManifest
	if decodeErr := json.Unmarshal([]byte(text), &manifest); decodeErr != nil {
		return types.ProjectManifest{}, fmt.Errorf("decode the project backup manifest: %w", decodeErr)
	}
	if manifest.Kind != types.ProjectManifestKindBackup || manifest.FormatVersion > types.ProjectManifestFormatVersion {
		return types.ProjectManifest{}, common.Classify(common.ErrValidation, fmt.Errorf(
			"the backup's manifest is a %q manifest in format %d, which this version of Arcane cannot restore", manifest.Kind, manifest.FormatVersion,
		))
	}
	return manifest, nil
}
