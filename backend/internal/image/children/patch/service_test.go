package patch

import (
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/database"
	databaseTesting "getarcane.dev/arcane/v3/internal/database/testing"
	"getarcane.dev/types/v3"
)

func TestPlanTargetsPreservesRecordedTagAndLimitsDeployment(t *testing.T) {
	scans := []Target{{ImageName: "nginx:latest", ImageID: "new"}, {ImageName: "redis:7", ImageID: "other"}}
	history := []database.ImagePatch{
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
		{ImageName: "nginx:latest", ImageID: "new", Previous: new(patchToDTO(history[0])), Refresh: true, Deploy: true},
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
	return databaseTesting.New(t)
}

func TestPruneHistoryKeepsLatestAndUnfinishedRecords(t *testing.T) {
	db := setupPatchTestDB(t)
	svc := &Service{db: db}
	old := time.Now().UTC().Add(-40 * 24 * time.Hour)
	recent := time.Now().UTC().Add(-time.Hour)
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
		_, err := db.CreateImagePatch(t.Context(), database.CreateImagePatchParams{
			ID:              record.id,
			EnvironmentID:   "0",
			OriginalImageID: record.imageID,
			PatchedRef:      record.patchedRef,
			CreatedAt:       record.createdAt,
		})
		require.NoError(t, err)
		require.NoError(t, db.FinishImagePatch(t.Context(), database.FinishImagePatchParams{ID: record.id, Status: string(record.status), UpdatedAt: &record.createdAt}))
	}

	deleted, err := svc.PruneHistory(t.Context(), 30)
	require.NoError(t, err)

	records, err := db.ListImagePatches(t.Context(), database.ListImagePatchesParams{EnvironmentID: "0", PageSize: 100})
	require.NoError(t, err)
	var remaining []string
	for _, record := range records {
		remaining = append(remaining, record.ID)
	}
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
	for _, id := range []string{"stuck", "done"} {
		_, err := db.CreateImagePatch(t.Context(), database.CreateImagePatchParams{ID: id})
		require.NoError(t, err)
	}
	require.NoError(t, db.FinishImagePatch(t.Context(), database.FinishImagePatchParams{ID: "done", Status: string(types.PatchStatusCompleted)}))

	require.NoError(t, svc.RecoverInterruptedPatches(t.Context()))

	stuck, err := db.GetImagePatch(t.Context(), "stuck")
	require.NoError(t, err)
	done, err := db.GetImagePatch(t.Context(), "done")
	require.NoError(t, err)
	assert.Equal(t, string(types.PatchStatusFailed), stuck.Status)
	assert.Equal(t, errPatchInterrupted.Error(), kit.FromPtr(stuck.Error))
	assert.Equal(t, string(types.PatchStatusCompleted), done.Status)
	assert.Nil(t, done.Error)
}
