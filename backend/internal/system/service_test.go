package system

import (
	"context"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyMount "github.com/moby/moby/api/types/mount"
	mobyNetwork "github.com/moby/moby/api/types/network"

	kit "kit.getarcane.app"

	backupInternal "getarcane.dev/arcane/v3/internal/backup"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	databaseTesting "getarcane.dev/arcane/v3/internal/database/testing"
	destinationInternal "getarcane.dev/arcane/v3/internal/destination"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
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
	db := databaseTesting.New(t)
	now := time.Now().UTC()
	require.NoError(t, db.CreateSystemBackupRun(t.Context(), database.CreateSystemBackupRunParams{
		ID:          "sb1",
		CreatedAt:   now.Add(-2 * time.Minute),
		Status:      types.SystemBackupStatusSucceeded,
		Trigger:     types.SystemBackupTriggerManual,
		Destination: string(types.SystemBackupDestinationLocal),
	}))
	require.NoError(t, db.CreateVolumeBackup(t.Context(), database.CreateVolumeBackupParams{
		ID: "vb1", VolumeName: "app-data", CreatedAt: now.Add(-time.Minute), Status: types.VolumeBackupStatusSucceeded,
		Trigger: types.VolumeBackupTriggerScheduled, Destination: string(types.VolumeBackupDestinationLocal),
		Format: string(types.VolumeBackupFormatRustic), PolicyID: new(types.SystemVolumePolicyPrefix + "nightly:" + kit.SHA256Hex("app-data")[:16]),
	}))
	require.NoError(t, db.CreateVolumeBackup(t.Context(), database.CreateVolumeBackupParams{
		ID: "vb2", VolumeName: "cache", CreatedAt: now, Status: types.VolumeBackupStatusSucceeded,
		Trigger: types.VolumeBackupTriggerManual, Destination: string(types.VolumeBackupDestinationLocal),
		Format: string(types.VolumeBackupFormatRustic),
	}))
	databaseTesting.Exec(t, db, `INSERT INTO project_backups (id, project_id, project_name, status, trigger, destination, local_snapshot_id,
		remote_snapshot_id, s3_destination_id, policy_id, error, size, created_at, remote_instance_id)
		VALUES ('pb1', 'p1', 'web', 'succeeded', 'scheduled', 'local', 'snap', '', '', 'pp1', '', 10, ?, ''),
		('pb2', 'p2', 'old', 'succeeded', 'manual', 'local', 'snap2', '', '', '', '', 20, ?, '')`,
		now.Add(-3*time.Minute), now.Add(-4*time.Minute))
	databaseTesting.Exec(t, db, "INSERT INTO projects (id, name, path, status) VALUES ('p1', 'web', '/web', 'running')")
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
	require.NoError(t, db.SaveBackupPolicy(t.Context(), database.SaveBackupPolicyParams{
		ID:          "nightly",
		SubjectKind: backupInternal.PolicySystem,
		Schedule:    "0 2 * * *",
	}))
	now := time.Now().UTC()
	old := now.Add(-30 * 24 * time.Hour)
	for _, run := range []database.CreateSystemBackupRunParams{
		{ID: "scheduled", Trigger: types.SystemBackupTriggerScheduled, PolicyID: new("nightly")},
		{ID: "deleted-policy", Trigger: types.SystemBackupTriggerScheduled, PolicyID: new("weekly")},
		{ID: "manual", Trigger: types.SystemBackupTriggerManual},
		{ID: "manual-deleted-policy", Trigger: types.SystemBackupTriggerManual, PolicyID: new("weekly")},
		{ID: "safety", Trigger: types.SystemBackupTriggerSafety},
	} {
		run.CreatedAt, run.Status = old, types.SystemBackupStatusSucceeded
		require.NoError(t, db.CreateSystemBackupRun(t.Context(), run))
	}
	orphaned, err := db.ListSystemRunsWithoutPolicy(t.Context())
	require.NoError(t, err)

	expired, err := backupInternal.ExpiredUnmanagedRunIDs(t.Context(), db, "system_backup_runs", orphaned, types.UnmanagedBackupSweep{Now: now, Retention: 7 * 24 * time.Hour})
	require.NoError(t, err)
	require.Equal(t, []string{"safety"}, expired, "a deleted schedule's runs get the full grace period")

	expired, err = backupInternal.ExpiredUnmanagedRunIDs(t.Context(), db, "system_backup_runs", orphaned, types.UnmanagedBackupSweep{Now: now.Add(8 * 24 * time.Hour), Retention: 7 * 24 * time.Hour})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"deleted-policy", "safety"}, expired)
}
