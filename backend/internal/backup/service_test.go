package backup

import (
	"context"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyMount "github.com/moby/moby/api/types/mount"

	kit "kit.getarcane.app"
	"kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/types/v3"
)

func TestMarkSnapshotDirectories(t *testing.T) {
	files := []string{"/volume", "/volume/folder", "/volume/file.txt", "/volume/link"}
	longOutput := "drwxr-xr-x root root 0 1 Jan 2026 00:00 \"/volume\"\r\ndrwxr-xr-x root root 0 1 Jan 2026 00:00 \"/volume/" +
		"folder\"\r\n-rw-r--r-- root root 5 1 Jan 2026 00:00 \"/volume/file.txt\"\r\nlrwxrwxrwx root root 4 1 Jan 20" +
		"26 00:00 \"/volume/link\" -> \"file.txt\""

	marked, err := markSnapshotDirectories(files, longOutput)
	require.NoError(t, err)
	require.Equal(t, []string{"/volume/", "/volume/folder/", "/volume/file.txt", "/volume/link"}, marked)
	require.Equal(t, []string{"/volume", "/volume/folder", "/volume/file.txt", "/volume/link"}, files)
}

func TestMarkSnapshotDirectoriesRejectsMismatchedListings(t *testing.T) {
	_, err := markSnapshotDirectories([]string{"/volume", "/volume/file.txt"}, "drwxr-xr-x root root 0 1 Jan 2026 00:00 \"/volume\"")
	require.ErrorContains(t, err, "different lengths")
}

func TestQualifySnapshotListing(t *testing.T) {
	tests := []struct {
		name         string
		files        []string
		snapshotPath string
		expected     []string
	}{
		{
			name:         "nested listing",
			files:        []string{"nested/", "file.txt", "./link"},
			snapshotPath: "folder",
			expected:     []string{"folder/nested/", "folder/file.txt", "folder/link"},
		},
		{
			name:         "legacy system project listing",
			files:        []string{"demo/compose.yaml"},
			snapshotPath: "app/data/projects",
			expected:     []string{"app/data/projects/demo/compose.yaml"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			qualified := qualifySnapshotListing(test.files, test.snapshotPath)
			require.Equal(t, test.expected, qualified)
			if len(test.files) > 0 {
				require.NotSame(t, &test.files[0], &qualified[0])
			}
		})
	}
}

func TestEnvironmentRecoveryKey(t *testing.T) {
	const managerKey = "QWERTY-ABCDEF-234567-GHIJKL-MNOPQR-STUVWX-YZ2345-ZXCVBN"
	first := EnvironmentRecoveryKey(managerKey, "env-1")
	require.NoError(t, ValidateRecoveryKey(first))
	require.Equal(t, first, EnvironmentRecoveryKey(" "+managerKey+" ", "env-1"))
	require.NotEqual(t, managerKey, first)
	require.NotEqual(t, first, EnvironmentRecoveryKey(managerKey, "env-2"))
}

func TestSnapshotCommand(t *testing.T) {
	single, err := snapshotCommand("volume", RootSnapshotInput(mobyMount.Mount{Type: mobyMount.TypeVolume, Source: "data", Target: "/volume"}))
	require.NoError(t, err)
	require.Equal(t, []string{"backup", "--init", "--json", "--host", "arcane", "--label", "volume", "--as-path", "/", "--", "/volume"}, single)

	multi, err := snapshotCommand("arcane-system-recovery", CreateSnapshotInput{Sources: []string{"/data", "/projects"}, Globs: []string{"!/data/arcane.db-wal"}})
	require.NoError(t, err)
	require.Equal(
		t,
		[]string{
			"backup",
			"--init",
			"--json",
			"--host",
			"arcane",
			"--label",
			"arcane-system-recovery",
			"--glob",
			"!/data/arcane.db-wal",
			"--",
			"/data",
			"/projects",
		},
		multi,
	)

	_, err = snapshotCommand("x", CreateSnapshotInput{Sources: []string{"/data", "/projects"}, AsPath: "/"})
	require.ErrorContains(t, err, "single source")
	_, err = snapshotCommand("x", CreateSnapshotInput{})
	require.ErrorContains(t, err, "at least one snapshot source")
}

func TestExpiredUnmanagedRunIDs(t *testing.T) {
	db, err := database.Initialize(t.Context(), "file:backup-unmanaged-expiry?mode=memory&cache=shared", database.MigrationOptions{})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	now := time.Now()
	day := 24 * time.Hour
	insert := func(id, trigger, status string, createdAt time.Time, orphanedAt *time.Time) {
		require.NoError(t, db.Exec(
			"INSERT INTO volume_backups (id, volume_name, size, created_at, trigger, status, orphaned_at) VALUES (?, ?, ?, ?, ?, ?, ?)",
			id, "app-data", 0, createdAt, trigger, status, orphanedAt,
		).Error)
	}
	insert("safety-old", types.VolumeBackupTriggerSafety, types.VolumeBackupStatusSucceeded, now.Add(-8*day), nil)
	insert("safety-new", types.VolumeBackupTriggerSafety, types.VolumeBackupStatusSucceeded, now.Add(-day), nil)
	insert("safety-running", types.VolumeBackupTriggerSafety, types.VolumeBackupStatusRunning, now.Add(-30*day), nil)
	insert("orphan-new", types.VolumeBackupTriggerScheduled, types.VolumeBackupStatusSucceeded, now.Add(-30*day), nil)
	insert("orphan-stale", types.VolumeBackupTriggerScheduled, types.VolumeBackupStatusFailed, now.Add(-20*day), new(now.Add(-8*day)))
	insert("managed-again", types.VolumeBackupTriggerManual, types.VolumeBackupStatusSucceeded, now.Add(-10*day), new(now.Add(-8*day)))
	sweep := types.UnmanagedBackupSweep{Now: now, Retention: 7 * day}
	orphanedAt := func(id string) *time.Time {
		var row struct{ OrphanedAt *time.Time }
		require.NoError(t, db.Table("volume_backups").Select("orphaned_at").Where("id = ?", id).Scan(&row).Error)
		return row.OrphanedAt
	}

	expired, err := ExpiredUnmanagedRunIDs(t.Context(), db, "volume_backups", []string{"orphan-new", "orphan-stale"}, sweep)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"orphan-stale", "safety-old"}, expired)
	require.NotNil(t, orphanedAt("orphan-new"), "a newly orphaned backup starts its grace period instead of expiring by age")
	require.Nil(t, orphanedAt("managed-again"), "a backup managed again ends its grace period")

	recheck := types.UnmanagedBackupSweep{Now: now, Within: []string{"orphan-stale", "safety-new"}, Retention: 7 * day}
	expired, err = ExpiredUnmanagedRunIDs(t.Context(), db, "volume_backups", []string{"orphan-new", "orphan-stale"}, recheck)
	require.NoError(t, err)
	require.Equal(t, []string{"orphan-stale"}, expired, "a recheck only reports backups from the batch it locked")

	expired, err = ExpiredUnmanagedRunIDs(t.Context(), db, "volume_backups", nil, sweep)
	require.NoError(t, err)
	require.Equal(t, []string{"safety-old"}, expired)
	require.Nil(t, orphanedAt("orphan-stale"))
}

func TestStorageMountFromMounts(t *testing.T) {
	tests := []struct {
		name         string
		target       string
		wantType     mobyMount.Type
		wantSource   string
		wantTarget   string
		mounts       []mobyContainer.MountPoint
		readOnly     bool
		wantResolved bool
		wantReadOnly bool
	}{
		{
			name: "mirrors bind mount",
			mounts: []mobyContainer.MountPoint{
				{Type: mobyMount.TypeBind, Source: "/host/backups", Destination: "/backups"},
			},
			target:       "/volume",
			readOnly:     true,
			wantResolved: true,
			wantType:     mobyMount.TypeBind,
			wantSource:   "/host/backups",
			wantTarget:   "/volume",
			wantReadOnly: true,
		},
		{
			name: "writable request against read-only bind mount still resolves",
			mounts: []mobyContainer.MountPoint{
				{Type: mobyMount.TypeBind, Source: "/host/backups", Destination: "/backups", RW: false},
			},
			target:       "/volume",
			readOnly:     false,
			wantResolved: true,
			wantType:     mobyMount.TypeBind,
			wantSource:   "/host/backups",
			wantTarget:   "/volume",
			wantReadOnly: false,
		},
		{
			name: "mirrors named volume",
			mounts: []mobyContainer.MountPoint{
				{Type: mobyMount.TypeVolume, Name: "arcane-backups", Destination: "/backups"},
			},
			target:       "/backups",
			readOnly:     false,
			wantResolved: true,
			wantType:     mobyMount.TypeVolume,
			wantSource:   "arcane-backups",
			wantTarget:   "/backups",
			wantReadOnly: false,
		},
		{
			name: "ignores unsupported mount types",
			mounts: []mobyContainer.MountPoint{
				{Type: mobyMount.TypeTmpfs, Destination: "/backups"},
			},
			target:       "/backups",
			readOnly:     true,
			wantResolved: false,
		},
		{
			name:         "returns unresolved when mount is absent",
			target:       "/backups",
			readOnly:     true,
			wantResolved: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := storageMountFromMounts(t.Context(), tt.mounts, tt.target, tt.readOnly)
			require.Equal(t, tt.wantResolved, got != nil)
			if !tt.wantResolved {
				return
			}

			require.Equal(t, tt.wantType, got.Type)
			require.Equal(t, tt.wantSource, got.Source)
			require.Equal(t, tt.wantTarget, got.Target)
			require.Equal(t, tt.wantReadOnly, got.ReadOnly)
		})
	}
}

func TestVolumeRepositoryPasswordPrefersRecoveryKey(t *testing.T) {
	gormDB, err := gorm.Open(sqlite.Open("file:volume-backup-password?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	pool, err := gormDB.DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	sqlDB, err := gormDB.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, gormDB.AutoMigrate(&SystemBackupRecoveryConfig{}))
	crypto.InitEncryption(crypto.Config{EncryptionKey: "volume-backup-password-test-key-32bytes", Environment: "test"})
	recoveryKeys := NewRecoveryKeyStore(&database.DB{DB: gormDB})
	repository := NewVolumeRepository(VolumeRepositoryDependencies{EncryptionKey: "legacy-instance-secret", RecoveryKeys: recoveryKeys})

	password, err := repository.Password(t.Context(), nil)
	require.NoError(t, err)
	require.Equal(t, kit.SHA256Hex(legacyVolumePasswordSalt+"legacy-instance-secret"), password)

	recoveryKey := "QWERTY-ABCDEF-234567-GHIJKL-MNOPQR-STUVWX-YZ2345-ZXCVBN"
	require.NoError(t, recoveryKeys.Set(t.Context(), RecoveryKeyConfigID, recoveryKey))
	password, err = repository.Password(t.Context(), nil)
	require.NoError(t, err)
	require.Equal(t, recoveryKey, password)
}

func TestSourceMounts(t *testing.T) {
	mounts := []mobyContainer.MountPoint{
		{Type: mobyMount.TypeVolume, Name: "arcane-data", Destination: "/app/data", RW: true},
		{Type: mobyMount.TypeBind, Source: "/host/projects", Destination: "/app/data/projects", RW: true},
		{Type: mobyMount.TypeBind, Source: "/host/external", Destination: "/srv/projects", RW: true},
	}
	data, err := SourceMounts(SourceMountOptions{Mounts: mounts, ContainerPath: "/app/data", Target: "/data", InContainer: true})
	require.NoError(t, err)
	require.Equal(t, []mobyMount.Mount{
		{Type: mobyMount.TypeVolume, Source: "arcane-data", Target: "/data", ReadOnly: true},
		{Type: mobyMount.TypeBind, Source: "/host/projects", Target: "/data/projects", ReadOnly: true},
	}, data)

	external, err := SourceMounts(SourceMountOptions{Mounts: mounts, ContainerPath: "/srv/projects", Target: "/projects", InContainer: true})
	require.NoError(t, err)
	require.Equal(t, []mobyMount.Mount{{Type: mobyMount.TypeBind, Source: "/host/external", Target: "/projects", ReadOnly: true}}, external)

	_, err = SourceMounts(SourceMountOptions{Mounts: mounts, ContainerPath: "/opt/projects", Target: "/projects", InContainer: true})
	require.ErrorContains(t, err, "/opt/projects must be mounted into the Arcane container")

	host, err := SourceMounts(SourceMountOptions{ContainerPath: "/tmp/data", Target: "/data"})
	require.NoError(t, err)
	require.Equal(t, []mobyMount.Mount{{Type: mobyMount.TypeBind, Source: "/tmp/data", Target: "/data", ReadOnly: true}}, host)
}

func TestRecordDiscoveredSkipsRecordedBackups(t *testing.T) {
	var created []string
	count, err := RecordDiscovered(t.Context(), DiscoveredRecords[*types.VolumeBackup]{
		Entries: []*types.VolumeBackup{{ID: "running"}, {ID: "new"}, {ID: "new"}},
		ID: func(entry *types.VolumeBackup) string {
			return entry.ID
		},
		Existing: func(_ context.Context, ids []string) ([]*types.VolumeBackup, error) {
			require.ElementsMatch(t, []string{"running", "new", "new"}, ids)
			return []*types.VolumeBackup{{ID: "running"}}, nil
		},
		Create: func(_ context.Context, entry *types.VolumeBackup) error {
			created = append(created, entry.ID)
			return nil
		},
	})
	require.NoError(t, err)
	require.Equal(t, 1, count)
	require.Equal(t, []string{"new"}, created)
}
