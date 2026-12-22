package system

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyMount "github.com/moby/moby/api/types/mount"
	mobyNetwork "github.com/moby/moby/api/types/network"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/sys/crypto"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	backupInternal "getarcane.dev/arcane/v3/internal/backup"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	projectInternal "getarcane.dev/arcane/v3/internal/project"
	s3Internal "getarcane.dev/arcane/v3/internal/s3"
	"getarcane.dev/arcane/v3/internal/scheduler/flow/flowtest"
	"getarcane.dev/arcane/v3/internal/scheduler/runs"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	volumeInternal "getarcane.dev/arcane/v3/internal/volume"
	francistest "getarcane.dev/arcane/v3/pkg/francis/testing"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/types/v3"
)

type (
	systemBackupPolicyScheduler struct {
		jobs      map[string]types.SchedulerJob
		submitted []types.SchedulerRequest
	}
)

func TestResolveSystemUpgraderRuntimeOptions_TCPDockerHost(t *testing.T) {
	currentContainer := &mobyContainer.InspectResponse{
		HostConfig: &mobyContainer.HostConfig{NetworkMode: "bridge"},
		NetworkSettings: &mobyContainer.NetworkSettings{
			Networks: map[string]*mobyNetwork.EndpointSettings{
				"bridge":      {},
				"arcane-test": {},
			},
		},
	}

	containerEnv, mounts, networkMode, err := resolveUpgraderRuntimeOptions(
		t.Context(),
		"tcp://docker-socket-proxy:2375",
		currentContainer,
		nil,
		func() bool { return true },
		nil,
	)
	require.NoError(t, err)
	require.Equal(t, []string{"DOCKER_HOST=tcp://docker-socket-proxy:2375"}, containerEnv)
	require.Empty(t, mounts)
	require.Equal(t, mobyContainer.NetworkMode("arcane-test"), networkMode)
}

func TestResolveSystemUpgraderRuntimeOptions_UnixDockerHost(t *testing.T) {
	containerEnv, mounts, networkMode, err := resolveUpgraderRuntimeOptions(
		t.Context(),
		"unix:///var/run/docker.sock",
		nil,
		func(context.Context, string) (string, error) {
			return "/host/run/docker.sock", nil
		},
		func() bool { return true },
		nil,
	)
	require.NoError(t, err)
	require.Equal(t, []string{"DOCKER_HOST=unix:///var/run/docker.sock"}, containerEnv)
	require.Equal(t, mobyContainer.NetworkMode(""), networkMode)
	require.Equal(t, []mobyMount.Mount{
		{
			Type:   mobyMount.TypeBind,
			Source: "/host/run/docker.sock",
			Target: "/var/run/docker.sock",
		},
	}, mounts)
}

func TestResolveSystemUpgraderRuntimeOptions_DefaultDockerHost(t *testing.T) {
	containerEnv, mounts, _, err := resolveUpgraderRuntimeOptions(
		t.Context(),
		"",
		nil,
		func(context.Context, string) (string, error) {
			return "/var/run/docker.sock", nil
		},
		func() bool { return true },
		nil,
	)
	require.NoError(t, err)
	require.Nil(t, containerEnv)
	require.Equal(t, []mobyMount.Mount{
		{
			Type:   mobyMount.TypeBind,
			Source: "/var/run/docker.sock",
			Target: "/var/run/docker.sock",
		},
	}, mounts)
}

func TestResolveSystemUpgraderRuntimeOptions_NamedPipeDockerHost(t *testing.T) {
	containerEnv, mounts, networkMode, err := resolveUpgraderRuntimeOptions(
		t.Context(),
		"npipe:////./pipe/docker_engine",
		nil,
		nil,
		func() bool { return true },
		nil,
	)
	require.NoError(t, err)
	require.Equal(t, []string{"DOCKER_HOST=npipe:////./pipe/docker_engine"}, containerEnv)
	require.Equal(t, mobyContainer.NetworkMode(""), networkMode)
	require.Equal(t, []mobyMount.Mount{
		{
			Type:   mobyMount.TypeNamedPipe,
			Source: `\\.\pipe\docker_engine`,
			Target: `\\.\pipe\docker_engine`,
		},
	}, mounts)
}

func TestResolveSystemUpgraderRuntimeOptions_NamedPipeRenamed(t *testing.T) {
	current := &mobyContainer.InspectResponse{
		Mounts: []mobyContainer.MountPoint{{
			Type:        mobyMount.TypeNamedPipe,
			Source:      `\\.\pipe\docker_engine`,
			Destination: `\\.\pipe\arcane_engine`,
		}},
	}
	containerEnv, mounts, networkMode, err := resolveUpgraderRuntimeOptions(
		t.Context(),
		"npipe:////./pipe/arcane_engine",
		current,
		nil,
		func() bool { return true },
		nil,
	)
	require.NoError(t, err)
	require.Equal(t, []string{"DOCKER_HOST=npipe:////./pipe/arcane_engine"}, containerEnv)
	require.Equal(t, mobyContainer.NetworkMode(""), networkMode)
	require.Equal(t, []mobyMount.Mount{
		{
			Type:   mobyMount.TypeNamedPipe,
			Source: `\\.\pipe\docker_engine`,
			Target: `\\.\pipe\arcane_engine`,
		},
	}, mounts)
}

func TestResolveSystemUpgraderRuntimeOptions_NamedPipeMissingPath(t *testing.T) {
	_, _, _, err := resolveUpgraderRuntimeOptions(
		t.Context(),
		"npipe://",
		nil,
		nil,
		func() bool { return true },
		nil,
	)
	require.Error(t, err)
}

func TestResolveSystemUpgraderRuntimeOptions_UnixDockerHostResolutionError(t *testing.T) {
	_, _, _, err := resolveUpgraderRuntimeOptions(
		t.Context(),
		"unix:///var/run/docker.sock",
		nil,
		func(context.Context, string) (string, error) {
			return "", errors.New("inspect failed")
		},
		func() bool { return true },
		nil,
	)
	require.Error(t, err)
	require.Contains(t, err.Error(), "resolve unix socket source")
}

func TestListBackupHistoryClassifiesAndFiltersOrigins(t *testing.T) {
	gormDB, err := gorm.Open(sqlite.Open("file:system-volume-history?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, gormDB.AutoMigrate(&SystemBackupRun{}, &volumeInternal.VolumeBackup{}, &s3Internal.S3Destination{}, &settingsInternal.SettingVariable{}))
	now := time.Now().UTC()
	require.NoError(t, gormDB.Create(&SystemBackupRun{
		CreatedAt: now.Add(-2 * time.Minute), Status: SystemBackupStatusSucceeded, Trigger: SystemBackupTriggerManual,
		Destination: types.SystemBackupDestinationLocal,
	}).Error)
	require.NoError(t, gormDB.Create(&volumeInternal.VolumeBackup{
		VolumeName: "app-data", CreatedAt: now.Add(-time.Minute), Status: volumeInternal.VolumeBackupStatusSucceeded,
		Trigger: volumeInternal.VolumeBackupTriggerScheduled, Destination: types.VolumeBackupDestinationLocal,
		Format: volumeInternal.VolumeBackupFormatRustic, PolicyID: types.SystemVolumePolicyPrefix + "nightly:" + kit.SHA256Hex("app-data")[:16],
	}).Error)
	require.NoError(t, gormDB.Create(&volumeInternal.VolumeBackup{
		VolumeName: "cache", CreatedAt: now, Status: volumeInternal.VolumeBackupStatusSucceeded,
		Trigger: volumeInternal.VolumeBackupTriggerManual, Destination: types.VolumeBackupDestinationLocal,
		Format: volumeInternal.VolumeBackupFormatRustic,
	}).Error)
	require.NoError(t, gormDB.Exec(`CREATE TABLE project_backups (id TEXT PRIMARY KEY, project_id TEXT, project_name TEXT, status TEXT,
		trigger TEXT, destination TEXT, local_snapshot_id TEXT, remote_snapshot_id TEXT, s3_destination_id TEXT, policy_id TEXT,
		error TEXT, size INTEGER, created_at TIMESTAMP, remote_instance_id TEXT NOT NULL DEFAULT '')`).Error)
	require.NoError(t, gormDB.Exec(`INSERT INTO project_backups VALUES ('pb1', 'p1', 'web', 'succeeded', 'scheduled', 'local', 'snap', '', '', 'pp1', '', 10, ?, ''),
		('pb2', 'p2', 'old', 'succeeded', 'manual', 'local', 'snap2', '', '', '', '', 20, ?, '')`,
		now.Add(-3*time.Minute), now.Add(-4*time.Minute)).Error)
	require.NoError(t, gormDB.Exec("CREATE TABLE projects (id TEXT PRIMARY KEY)").Error)
	require.NoError(t, gormDB.Exec("INSERT INTO projects VALUES ('p1')").Error)
	db := &database.DB{DB: gormDB}
	settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    t.Context(),
		DB:     db,
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, settingsService.Stop(context.WithoutCancel(t.Context()))) })
	service := NewSystemService(SystemServiceParams{
		DB:              db,
		SettingsService: settingsService,
		S3Destinations:  s3Internal.NewS3DestinationService(s3Internal.S3DestinationServiceParams{DB: db, CheckRemoteReferences: func(context.Context, string) error { return nil }}),
		Config:          &config.Config{},
	})

	systemRows, page, err := service.backup.ListBackupHistory(t.Context(), pagination.QueryParams{
		Sort: "createdAt", Order: pagination.SortDesc, Limit: 20,
		Filters: map[string]string{"type": "system"},
	})
	require.NoError(t, err)
	require.EqualValues(t, 1, page.TotalItems)
	require.Len(t, systemRows, 1)
	require.Equal(t, types.BackupManagementTypeSystem, systemRows[0].Type)
	require.Equal(t, "Arcane", systemRows[0].ResourceName)
	require.Equal(t, "system", systemRows[0].ResourceType)

	volumeRows, page, err := service.backup.ListBackupHistory(t.Context(), pagination.QueryParams{
		Sort: "createdAt", Order: pagination.SortDesc, Limit: 20,
		Filters: map[string]string{"type": "volume"},
	})
	require.NoError(t, err)
	require.EqualValues(t, 2, page.TotalItems)
	require.Len(t, volumeRows, 2)
	require.Equal(t, []string{"cache", "app-data"}, []string{volumeRows[0].ResourceName, volumeRows[1].ResourceName})
	for _, row := range volumeRows {
		require.Equal(t, types.BackupManagementTypeVolume, row.Type)
		require.Equal(t, "volume", row.ResourceType)
	}

	projectRows, page, err := service.backup.ListBackupHistory(t.Context(), pagination.QueryParams{
		Sort: "createdAt", Order: pagination.SortDesc, Limit: 20,
		Filters: map[string]string{"type": "project"},
	})
	require.NoError(t, err)
	require.EqualValues(t, 2, page.TotalItems)
	require.Len(t, projectRows, 2)
	require.Equal(t, types.BackupManagementTypeProject, projectRows[0].Type)
	require.Equal(t, "project", projectRows[0].ResourceType)
	require.Equal(t, "web", projectRows[0].ResourceName)
	require.Equal(t, "p1", projectRows[0].ResourceID)
	require.Equal(t, "scheduled", projectRows[0].Trigger)
	require.False(t, projectRows[0].ResourceMissing)
	require.Equal(t, "p2", projectRows[1].ResourceID)
	require.True(t, projectRows[1].ResourceMissing)
	require.False(t, systemRows[0].ResourceMissing)
	require.False(t, volumeRows[0].ResourceMissing)
}

func TestSystemBackupStoreExpiresRunsOfDeletedPolicies(t *testing.T) {
	db, err := database.Initialize(t.Context(), "file:system-backup-unmanaged?mode=memory&cache=shared", database.MigrationOptions{})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	require.NoError(t, db.Create(&backupInternal.Policy{
		BaseModel:   database.BaseModel{ID: "nightly"},
		SubjectKind: backupInternal.PolicySystem,
		Schedule:    "0 2 * * *",
	}).Error)
	now := time.Now()
	old := now.Add(-30 * 24 * time.Hour)
	for _, run := range []SystemBackupRun{
		{BaseModel: database.BaseModel{ID: "scheduled"}, CreatedAt: old, Status: SystemBackupStatusSucceeded, Trigger: SystemBackupTriggerScheduled, PolicyID: "nightly"},
		{BaseModel: database.BaseModel{ID: "deleted-policy"}, CreatedAt: old, Status: SystemBackupStatusSucceeded, Trigger: SystemBackupTriggerScheduled, PolicyID: "weekly"},
		{BaseModel: database.BaseModel{ID: "manual"}, CreatedAt: old, Status: SystemBackupStatusSucceeded, Trigger: SystemBackupTriggerManual},
		{BaseModel: database.BaseModel{ID: "manual-deleted-policy"}, CreatedAt: old, Status: SystemBackupStatusSucceeded, Trigger: SystemBackupTriggerManual, PolicyID: "weekly"},
		{BaseModel: database.BaseModel{ID: "safety"}, CreatedAt: old, Status: SystemBackupStatusSucceeded, Trigger: SystemBackupTriggerSafety},
	} {
		require.NoError(t, db.Create(&run).Error)
	}
	store := (&SystemService{db: db}).backupStore()

	expired, err := store.ExpiredUnmanagedRunIDs(t.Context(), types.UnmanagedBackupSweep{Now: now, Retention: 7 * 24 * time.Hour})
	require.NoError(t, err)
	require.Equal(t, []string{"safety"}, expired, "a deleted schedule's runs get the full grace period")

	expired, err = store.ExpiredUnmanagedRunIDs(t.Context(), types.UnmanagedBackupSweep{Now: now.Add(8 * 24 * time.Hour), Retention: 7 * 24 * time.Hour})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"deleted-policy", "safety"}, expired)
}

func newSystemBackupAdmissionGateForTest(t testing.TB) *runs.Admission {
	t.Helper()
	runtime := francistest.New(t)
	gate := runs.NewAdmission(runtime.Service(), t.Name())
	require.NoError(t, gate.Register(runtime))
	francistest.Start(t, runtime)
	return gate
}

func (s *systemBackupPolicyScheduler) AddJob(_ context.Context, job types.SchedulerJob) error {
	s.jobs[job.Name()] = job
	return nil
}

func (s *systemBackupPolicyScheduler) RemoveJob(_ context.Context, name string) {
	delete(s.jobs, name)
}

func (s *systemBackupPolicyScheduler) HasJob(name string) bool {
	_, ok := s.jobs[name]
	return ok
}

func (s *systemBackupPolicyScheduler) Submit(_ context.Context, request types.SchedulerRequest) (types.SchedulerRun, error) {
	s.submitted = append(s.submitted, request)
	return types.SchedulerRun{ID: request.RunID, JobID: request.JobID, EnvironmentID: request.EnvironmentID, Status: types.RunStatusQueued}, nil
}

func TestSystemBackupPoliciesRegisterIndependentJobs(t *testing.T) {
	gormDB, err := gorm.Open(sqlite.Open("file:system-backup-schedules?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, gormDB.AutoMigrate(
		&backupInternal.Policy{},
		&SystemBackupRun{},
		&backupInternal.SystemBackupRecoveryConfig{},
		&s3Internal.S3Destination{},
		&activityInternal.Activity{},
		&activityInternal.ActivityMessage{},
		&settingsInternal.SettingVariable{},
		&volumeInternal.VolumeBackup{},
	))
	require.NoError(t, gormDB.Exec("CREATE TABLE project_backups (id TEXT PRIMARY KEY, status TEXT)").Error)
	crypto.InitEncryption(crypto.Config{EncryptionKey: "system-backup-policy-test-key-32bytes", Environment: "test"})
	db := &database.DB{DB: gormDB}
	recoveryKeys := backupInternal.NewRecoveryKeyStore(db)
	s3Destinations := s3Internal.NewS3DestinationService(s3Internal.S3DestinationServiceParams{DB: db, CheckRemoteReferences: func(context.Context, string) error { return nil }})
	settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    t.Context(),
		DB:     db,
		Config: &config.Config{},
		Env:    settingsInternal.Env{"projectsDirectory": t.TempDir()},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, settingsService.Stop(context.WithoutCancel(t.Context()))) })
	gate := newSystemBackupAdmissionGateForTest(t)
	jobScheduler := &systemBackupPolicyScheduler{jobs: make(map[string]types.SchedulerJob)}
	dockerService := newSettingsDockerService(t, func() *mobyClient.Client {
		cli, _ := mobyClient.New(mobyClient.WithHost("tcp://127.0.0.1:1"), mobyClient.WithAPIVersion("1.41"))
		return cli
	}())
	engine := backupInternal.NewEngine(gate, nil, nil, func(context.Context, types.BackupRequester) error {
		return nil
	})
	service := NewSystemService(SystemServiceParams{
		DB:            db,
		DockerService: dockerService,
		VolumeService: volumeInternal.NewVolumeService(volumeInternal.VolumeServiceParams{
			Config:        &config.Config{},
			DB:            db,
			DockerService: dockerService,
			Repository:    backupInternal.NewVolumeRepository(backupInternal.VolumeRepositoryDependencies{Docker: dockerService, BackupVolumeName: "arcane-backups"}),
		}),
		SettingsService:  settingsService,
		ProjectService:   projectInternal.NewProjectService(projectInternal.ProjectServiceParams{SettingsService: settingsService}),
		BackupEngine:     engine,
		BackupRepository: backupInternal.NewVolumeRepository(backupInternal.VolumeRepositoryDependencies{Docker: dockerService, Engine: engine, BackupVolumeName: "arcane-backups"}),
		S3Destinations:   s3Destinations,
		RecoveryKeys:     recoveryKeys,
		Config:           &config.Config{DatabaseURL: "file:system-backup-schedules-test.db"},
		Ctx:              t.Context(),
		Scheduler:        jobScheduler,
		Admission:        gate,
		Policies:         backupInternal.NewPolicies(db),
	})
	harness := flowtest.New(t, activityInternal.NewActivityService(db, nil))
	require.NoError(t, service.backup.RegisterWorkflows(harness.Engine, nil))
	harness.Start(t)

	status, err := service.backup.SetRecoveryKey(t.Context(), "QWERTY-ABCDEF-234567-GHIJKL-MNOPQR-STUVWX-YZ2345-ZXCVBN")
	require.NoError(t, err)
	require.True(t, status.Configured)
	storedKey, err := recoveryKeys.Get(t.Context(), backupInternal.RecoveryKeyConfigID)
	require.NoError(t, err)
	require.Equal(t, "QWERTY-ABCDEF-234567-GHIJKL-MNOPQR-STUVWX-YZ2345-ZXCVBN", storedKey)

	collection, err := service.backup.UpdatePolicies(t.Context(), []types.UpdateSystemBackupPolicy{
		{UpdateBackupPolicy: types.UpdateBackupPolicy{Enabled: true, Schedule: "0 2 * * *", RetentionCount: 5, LocalEnabled: true}},
		{UpdateBackupPolicy: types.UpdateBackupPolicy{Enabled: true, Schedule: "0 14 * * *", RetentionCount: 30, LocalEnabled: true}},
	})
	require.NoError(t, err)
	require.True(t, collection.RecoveryKeyStored)
	require.Len(t, collection.Policies, 2)
	require.Len(t, jobScheduler.jobs, 2)

	firstID := collection.Policies[0].ID
	collection, err = service.backup.UpdatePolicies(t.Context(), []types.UpdateSystemBackupPolicy{{
		UpdateBackupPolicy: types.UpdateBackupPolicy{ID: firstID, Enabled: true, Schedule: "*/30 * * * *", RetentionCount: 9, LocalEnabled: true},
	}})
	require.NoError(t, err)
	require.Len(t, collection.Policies, 1)
	require.Equal(t, firstID, collection.Policies[0].ID)
	require.Equal(t, 9, collection.Policies[0].RetentionCount)
	require.Len(t, jobScheduler.jobs, 1)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("<Error><Code>NoSuchBucket</Code></Error>"))
	}))
	defer server.Close()
	destination, err := s3Destinations.CreateS3Destination(t.Context(), types.S3Destination{
		Name: "Missing storage", Endpoint: server.URL, Bucket: "backups", AccessKeyID: "test", SecretAccessKey: "test", ForcePathStyle: true,
	})
	require.NoError(t, err)
	for _, local := range []bool{false, true} {
		policy := &backupInternal.Policy{
			SubjectKind:     backupInternal.PolicySystem,
			Enabled:         true,
			LocalEnabled:    local,
			S3Enabled:       true,
			S3DestinationID: destination.ID,
			Schedule:        "0 2 * * *",
		}
		require.NoError(t, gormDB.Create(policy).Error)
		require.NoError(t, gormDB.Model(policy).Update("local_enabled", local).Error)
		service.RegisterBackupJobOnStartup(t.Context())
		jobName := "system-backup:" + policy.ID
		job, registered := jobScheduler.jobs[jobName]
		require.True(t, registered)
		// The scheduled run checks the remote first; a local policy then
		// attempts its backup, which has no reachable Docker in this test.
		outcome, runErr := job.Run(t.Context())
		require.NoError(t, runErr)
		if local {
			require.Equal(t, types.RunStatusFailed, outcome.Status)
			require.Contains(t, outcome.Message, "failed to create local system recovery snapshot")
		} else {
			require.Equal(t, types.RunStatusNeedsAttention, outcome.Status)
			require.Equal(t, backupInternal.RemoteDisabledMessage, outcome.Message)
		}
		require.NoError(t, gormDB.First(policy, "id = ?", policy.ID).Error)
		require.Equal(t, local, policy.Enabled)
		require.Equal(t, !local, policy.S3Enabled)
		require.Equal(t, local, jobScheduler.HasJob(jobName))
	}
}

func TestSystemBackupPolicyRequiresConfiguredRecoveryKeyWhenEnabled(t *testing.T) {
	gormDB, err := gorm.Open(sqlite.Open("file:system-backup-key-required?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, gormDB.AutoMigrate(&backupInternal.Policy{}, &backupInternal.SystemBackupRecoveryConfig{}, &s3Internal.S3Destination{}))
	db := &database.DB{DB: gormDB}
	service := NewSystemService(SystemServiceParams{
		DB:             db,
		S3Destinations: s3Internal.NewS3DestinationService(s3Internal.S3DestinationServiceParams{DB: db, CheckRemoteReferences: func(context.Context, string) error { return nil }}),
		RecoveryKeys:   backupInternal.NewRecoveryKeyStore(db),
		Config:         &config.Config{DatabaseURL: "file:system-backup-key-required-test.db"},
		Policies:       backupInternal.NewPolicies(db),
	})

	_, err = service.backup.UpdatePolicies(t.Context(), []types.UpdateSystemBackupPolicy{{
		UpdateBackupPolicy: types.UpdateBackupPolicy{
			Enabled: true, Schedule: "0 2 * * *", RetentionCount: 7, LocalEnabled: true,
		},
	}})
	require.ErrorContains(t, err, "configure a recovery key")
}

func newSettingsDockerService(t *testing.T, dockerClient *mobyClient.Client) *dockerInternal.DockerClientService {
	t.Helper()

	gormDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, gormDB.AutoMigrate(&settingsInternal.SettingVariable{}))
	db := &database.DB{DB: gormDB}
	settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    t.Context(),
		DB:     db,
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, settingsService.Stop(context.WithoutCancel(t.Context()))) })
	return dockerInternal.NewDockerClientService(t.Context(), db, settingsService, dockerInternal.ClientServiceOptions{}).WithClient(dockerClient)
}
