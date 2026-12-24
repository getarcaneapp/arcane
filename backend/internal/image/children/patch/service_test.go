package patch

import (
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/types/v3"
)

func TestPlanTargetsPreservesRecordedTagAndLimitsDeployment(t *testing.T) {
	scans := []Target{{ImageName: "nginx:latest", ImageID: "new"}, {ImageName: "redis:7", ImageID: "other"}}
	history := []ImagePatchRecord{
		{OriginalRef: "nginx:latest", OriginalImageID: "old", PatchedRef: "nginx:hardened"},
		{OriginalRef: "nginx:latest", OriginalImageID: "older", PatchedRef: "nginx:removed"},
	}
	local := map[string]string{
		"docker.io/library/nginx:hardened": "patched",
		"docker.io/library/nginx:latest":   "new",
		"docker.io/library/redis:7":        "other",
	}
	planned := planTargets(scans, history, local, "docker.io/library/nginx:latest", true, true)
	require.Equal(t, []Target{
		{ImageName: "nginx:latest", ImageID: "new", Previous: new(history[0].ToDto()), Refresh: true, Deploy: true},
		{ImageName: "redis:7", ImageID: "other"},
	}, planned)
	require.Len(t, planTargets(nil, history, local, "", true, false), 1)
	require.Empty(t, planTargets(nil, history, local, "", false, true))
}

func TestResolvePatchedRef(t *testing.T) {
	tests := []struct {
		name       string
		imageRef   string
		patchedTag string
		suffix     string
		want       string
	}{
		{
			name:     "default suffix",
			imageRef: "nginx:1.25",
			suffix:   "patched",
			want:     "docker.io/library/nginx:1.25-patched",
		},
		{
			name:       "explicit tag override with registry port",
			imageRef:   "registry.local:5000/app:2.0",
			patchedTag: "2.0-hardened",
			suffix:     "patched",
			want:       "registry.local:5000/app:2.0-hardened",
		},
		{
			name:     "custom suffix",
			imageRef: "ghcr.io/acme/api:v3",
			suffix:   "fixed",
			want:     "ghcr.io/acme/api:v3-fixed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolvePatchedRef(tt.imageRef, tt.patchedTag, tt.suffix)
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func setupPatchTestDB(t *testing.T) *database.DB {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := gdb.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, gdb.AutoMigrate(&ImagePatchRecord{}))
	return &database.DB{DB: gdb}
}

func TestPruneHistoryKeepsLatestAndUnfinishedRecords(t *testing.T) {
	db := setupPatchTestDB(t)
	svc := &Service{db: db}
	old := time.Now().Add(-40 * 24 * time.Hour)
	recent := time.Now().Add(-time.Hour)
	for _, record := range []struct {
		createdAt               time.Time
		id, imageID, patchedRef string
		status                  types.PatchStatus
	}{
		{
			id:         "a-old-failed",
			imageID:    "a",
			patchedRef: "a:patched",
			status:     types.PatchStatusFailed,
			createdAt:  old.Add(-time.Hour),
		},
		{
			id:         "a-old-patching",
			imageID:    "a",
			patchedRef: "a:patched",
			status:     types.PatchStatusPatching,
			createdAt:  old.Add(-time.Hour),
		},
		{
			id:         "a-recent-failed",
			imageID:    "a",
			patchedRef: "a:patched",
			status:     types.PatchStatusFailed,
			createdAt:  recent,
		},
		{
			id:         "b-old-completed",
			imageID:    "b",
			patchedRef: "b:patched",
			status:     types.PatchStatusCompleted,
			createdAt:  old.Add(-2 * time.Hour),
		},
		{
			id:         "b-older-completed",
			imageID:    "b",
			patchedRef: "b:patched",
			status:     types.PatchStatusCompleted,
			createdAt:  old.Add(-3 * time.Hour),
		},
		{
			id:         "b-latest-failed",
			imageID:    "b",
			patchedRef: "b:patched",
			status:     types.PatchStatusFailed,
			createdAt:  old,
		},
		{
			id:         "c-old-completed",
			imageID:    "c",
			patchedRef: "shared:patched",
			status:     types.PatchStatusCompleted,
			createdAt:  old.Add(-3 * time.Hour),
		},
		{
			id:         "c-latest-failed",
			imageID:    "c",
			patchedRef: "shared:patched",
			status:     types.PatchStatusFailed,
			createdAt:  old.Add(-2 * time.Hour),
		},
		{
			id:         "d-old-completed",
			imageID:    "d",
			patchedRef: "shared:patched",
			status:     types.PatchStatusCompleted,
			createdAt:  old.Add(-time.Hour),
		},
	} {
		require.NoError(t, db.Create(&ImagePatchRecord{
			BaseModel:       database.BaseModel{ID: record.id, CreatedAt: record.createdAt, UpdatedAt: &record.createdAt},
			EnvironmentID:   "0",
			OriginalImageID: record.imageID,
			PatchedRef:      record.patchedRef,
			Status:          string(record.status),
		}).Error)
	}

	deleted, err := svc.PruneHistory(t.Context(), 30)
	require.NoError(t, err)

	var remaining []string
	require.NoError(t, db.Model(&ImagePatchRecord{}).Order("id").Pluck("id", &remaining).Error)
	assert.Equal(t, int64(2), deleted)
	// b-old-completed stays as the latest completed record for b:patched, which PatchedRefs needs.
	// c-old-completed stays as c's latest completed record, which Targets needs, though d reused its patched ref.
	assert.Equal(t, []string{
		"a-old-patching", "a-recent-failed", "b-latest-failed", "b-old-completed",
		"c-latest-failed", "c-old-completed", "d-old-completed",
	}, remaining)
}

func TestRecoverInterruptedPatchesFailsLeftoverPatchingRecords(t *testing.T) {
	db := setupPatchTestDB(t)
	svc := &Service{db: db}
	for _, record := range []ImagePatchRecord{
		{
			BaseModel: database.BaseModel{ID: "stuck"},
			Status:    string(types.PatchStatusPatching),
		},
		{
			BaseModel: database.BaseModel{ID: "done"},
			Status:    string(types.PatchStatusCompleted),
		},
	} {
		require.NoError(t, db.Create(&record).Error)
	}

	require.NoError(t, svc.RecoverInterruptedPatches(t.Context()))

	var stuck, done ImagePatchRecord
	require.NoError(t, db.First(&stuck, "id = ?", "stuck").Error)
	require.NoError(t, db.First(&done, "id = ?", "done").Error)
	assert.Equal(t, string(types.PatchStatusFailed), stuck.Status)
	assert.Equal(t, errPatchInterrupted.Error(), kit.FromPtr(stuck.Error))
	assert.Equal(t, string(types.PatchStatusCompleted), done.Status)
	assert.Nil(t, done.Error)
}
