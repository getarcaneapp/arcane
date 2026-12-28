package system

import (
	"context"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyMount "github.com/moby/moby/api/types/mount"
	mobyNetwork "github.com/moby/moby/api/types/network"

	kit "kit.getarcane.app"

	backupInternal "getarcane.dev/arcane/v3/internal/backup"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	destinationInternal "getarcane.dev/arcane/v3/internal/destination"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	volumeInternal "getarcane.dev/arcane/v3/internal/volume"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/types/v3"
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

func TestListBackupHistoryClassifiesAndFiltersOrigins(t *testing.T) {
	gormDB, err := gorm.Open(sqlite.Open("file:system-volume-history?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := gormDB.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, gormDB.AutoMigrate(&SystemBackupRun{}, &volumeInternal.VolumeBackup{}, &destinationInternal.RemoteDestination{}, &settingsInternal.SettingVariable{}))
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
		RemoteDestinations: destinationInternal.NewRemoteDestinationService(destinationInternal.RemoteDestinationServiceParams{
			DB:                    db,
			CheckRemoteReferences: func(context.Context, string) error { return nil },
		}),
		Config: &config.Config{},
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
