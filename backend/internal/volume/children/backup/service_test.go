package backup

import (
	"context"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"
	"gorm.io/gorm"

	kit "kit.getarcane.app"
	"kit.getarcane.app/concurrency"

	backupInternal "getarcane.dev/arcane/v3/internal/backup"
	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/arcane/v3/internal/scheduler/flow/flowtest"
	"getarcane.dev/types/v3"
)

func newVolumeBackupTestDB(t *testing.T, name string) *gorm.DB {
	t.Helper()
	db, err := database.Initialize(t.Context(), "file:"+name+"?mode=memory&cache=shared", database.MigrationOptions{})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	return db.DB
}

func TestVolumeBackupPolicy_RetentionCountsFailedRunsSeparately(t *testing.T) {
	gormDB := newVolumeBackupTestDB(t, "volume-backup-retention-failed")

	policyID := "policy-1"
	require.NoError(t, gormDB.Exec(
		"INSERT INTO volume_backups (id, volume_name, size, created_at, policy_id, status, local_snapshot_id) VALUES (?, ?, ?, ?, ?, ?, ?)",
		"succeeded-run", "app-data", 0, time.Now().Add(-time.Hour), policyID, types.VolumeBackupStatusSucceeded, "snapshot-1",
	).Error)
	require.NoError(t, gormDB.Exec(
		"INSERT INTO volume_backups (id, volume_name, size, created_at, policy_id, status) VALUES (?, ?, ?, ?, ?, ?)",
		"failed-run", "app-data", 0, time.Now(), policyID, types.VolumeBackupStatusFailed,
	).Error)
	require.NoError(t, gormDB.Exec(
		"INSERT INTO volume_backups (id, volume_name, size, created_at, policy_id, status, local_snapshot_id) VALUES (?, ?, ?, ?, ?, ?, ?)",
		"failed-snap-new", "app-data", 0, time.Now().Add(-2*time.Hour), policyID, types.VolumeBackupStatusFailed, "snapshot-2",
	).Error)
	require.NoError(t, gormDB.Exec(
		"INSERT INTO volume_backups (id, volume_name, size, created_at, policy_id, status, local_snapshot_id) VALUES (?, ?, ?, ?, ?, ?, ?)",
		"failed-snap-old", "app-data", 0, time.Now().Add(-3*time.Hour), policyID, types.VolumeBackupStatusFailed, "snapshot-3",
	).Error)

	expired, err := backupInternal.ExpiredRunIDs(t.Context(), &database.DB{DB: gormDB}, "volume_backups", policyID, 1)
	require.NoError(t, err)
	require.Equal(t, []string{"failed-snap-old"}, expired)
}

func TestVolumeBackupWorkflowDefinitions(t *testing.T) {
	harness := flowtest.New(t, nil)
	require.NoError(t, NewService(Dependencies{}).RegisterWorkflows(harness.Engine))
	flowtest.AssertDefinitions(t, harness)
}

func TestDiscoveredVolumeBackupMapping(t *testing.T) {
	snapshot := backupInternal.DiscoveredSnapshot{ID: "abc123", Label: "app-data", Time: time.Unix(1700000000, 0).UTC()}
	snapshot.Summary.TotalBytesProcessed = 2048

	entry := discoveredVolumeBackup("destination-1", "instance-a", snapshot)
	require.NotNil(t, entry)
	require.Equal(t, "app-data", entry.VolumeName)
	require.Equal(t, "remote-destination-1-instance-a-abc123", entry.ID)
	require.Equal(t, types.VolumeBackupStatusSucceeded, entry.Status)
	require.Equal(t, types.VolumeBackupTriggerManual, entry.Trigger)
	require.Equal(t, types.VolumeBackupDestinationS3, entry.Destination)
	require.Equal(t, types.VolumeBackupFormatRustic, entry.Format)
	require.Equal(t, "instance-a", entry.RemoteInstanceID)
	require.Equal(t, "destination-1", entry.S3DestinationID)
	require.Equal(t, int64(2048), entry.Size)
	require.True(t, entry.CreatedAt.Equal(time.Unix(1700000000, 0).UTC()))

	// Snapshots without a volume label, and system recovery snapshots, never
	// map to a volume backup.
	require.Nil(t, discoveredVolumeBackup("destination-1", "instance-a", backupInternal.DiscoveredSnapshot{ID: "x"}))
	require.Nil(t, discoveredVolumeBackup("destination-1", "instance-a", backupInternal.DiscoveredSnapshot{ID: "x", Label: "arcane-system-recovery"}))
	require.Nil(t, discoveredVolumeBackup("destination-1", "instance-a", backupInternal.DiscoveredSnapshot{ID: "x", Label: "web", Tags: []string{backupInternal.ProjectSnapshotTag, "arcane-project:p1"}}))

	fallback := discoveredVolumeBackup("d", "r", backupInternal.DiscoveredSnapshot{ID: "x", Label: "vol"})
	require.NotNil(t, fallback)
	require.False(t, fallback.CreatedAt.IsZero())

	local := discoveredVolumeBackup("", "", backupInternal.DiscoveredSnapshot{ID: "abc123", Label: "app-data", Tags: []string{"daily", backupInternal.RunSnapshotTag("backup-1")}})
	require.NotNil(t, local)
	require.Equal(t, "backup-1", local.ID)
	require.Equal(t, types.VolumeBackupTriggerDiscovered, local.Trigger)
	require.Equal(t, types.VolumeBackupDestinationLocal, local.Destination)
	require.Equal(t, "abc123", local.LocalSnapshotID)
	require.Empty(t, local.RemoteSnapshotID)
	require.Empty(t, local.S3DestinationID)

	untagged := discoveredVolumeBackup("", "", backupInternal.DiscoveredSnapshot{ID: "def456", Label: "app-data"})
	require.NotNil(t, untagged)
	require.Equal(t, "local-def456", untagged.ID)
}

func TestOrphanedVolumeBackupIDs(t *testing.T) {
	systemSeries := func(owner string) string {
		return types.SystemVolumePolicyPrefix + owner + ":" + kit.SHA256Hex("app-data")[:16]
	}
	scheduled := types.VolumeBackupTriggerScheduled
	manual := types.VolumeBackupTriggerManual
	candidates := []unmanagedCandidate{
		{ID: "manual", VolumeName: "app-data", Trigger: manual},
		{ID: "volume-policy", VolumeName: "app-data", PolicyID: "policy-1", Trigger: scheduled},
		{ID: "deleted-volume-policy", VolumeName: "app-data", PolicyID: "policy-deleted", Trigger: scheduled},
		{ID: "manual-deleted-volume-policy", VolumeName: "app-data", PolicyID: "policy-deleted", Trigger: manual},
		{ID: "system-policy", VolumeName: "app-data", PolicyID: systemSeries("nightly"), Trigger: scheduled},
		{ID: "system-manual", VolumeName: "app-data", PolicyID: systemSeries("manual"), Trigger: manual},
		{ID: "deleted-system-policy", VolumeName: "app-data", PolicyID: systemSeries("weekly"), Trigger: scheduled},
		{ID: "manual-deleted-system-policy", VolumeName: "app-data", PolicyID: systemSeries("weekly"), Trigger: manual},
		{ID: "removed-volume", VolumeName: "old-data", Trigger: manual},
		{ID: "removed-volume-with-policy", VolumeName: "old-data", PolicyID: systemSeries("nightly"), Trigger: scheduled},
		{ID: "discovered-removed-volume", VolumeName: "old-data", Trigger: types.VolumeBackupTriggerDiscovered},
	}

	orphaned := orphanedVolumeBackupIDs(candidates, map[string]bool{"app-data": true}, []string{"policy-1", "nightly"})

	require.Equal(t, []string{"deleted-volume-policy", "deleted-system-policy", "removed-volume", "removed-volume-with-policy"}, orphaned)
}

func TestDeleteExpiredBackupsLeavesBusyVolumesForTheNextRun(t *testing.T) {
	gormDB := newVolumeBackupTestDB(t, "volume-backup-series-retention-busy")
	db := &database.DB{DB: gormDB}
	seriesID := types.SystemVolumePolicyPrefix + "nightly:" + kit.SHA256Hex("app-data")[:16]
	for i, id := range []string{"oldest", "older", "newest"} {
		require.NoError(t, gormDB.Exec(
			"INSERT INTO volume_backups (id, volume_name, size, created_at, policy_id, status, format, local_snapshot_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
			id, "app-data", 0, time.Now().Add(time.Duration(i-3)*time.Hour), seriesID, types.VolumeBackupStatusSucceeded,
			types.VolumeBackupFormatRustic, "snapshot-"+id,
		).Error)
	}
	locks := &concurrency.KeyedMutex{}
	service := NewService(Dependencies{
		DB:    db,
		Locks: locks,
		Store: Store{Runs: func(ctx context.Context, ids []string) ([]*types.VolumeBackup, error) {
			var entries []*types.VolumeBackup
			return entries, gormDB.WithContext(ctx).Table("volume_backups").Where("id IN ?", ids).Find(&entries).Error
		}},
	})
	unlock := locks.Lock("app-data")
	defer unlock()

	require.NoError(t, service.DeleteExpiredBackups(t.Context(), ExpiredBackupDeletion{
		IncludeRemote: true,
		Expired: func(ctx context.Context, _ []string) ([]string, error) {
			return backupInternal.ExpiredRunIDs(ctx, db, "volume_backups", seriesID, 1)
		},
	}))

	var remaining int64
	require.NoError(t, gormDB.Table("volume_backups").Where("policy_id = ?", seriesID).Count(&remaining).Error)
	require.EqualValues(t, 3, remaining)
}
