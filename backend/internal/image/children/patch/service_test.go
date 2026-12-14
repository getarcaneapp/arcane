package patch

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	vulnerabilityInternal "getarcane.dev/arcane/v3/internal/vulnerability"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/pagination"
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

func TestListPatchTargets_ExcludesUntaggedImages(t *testing.T) {
	ctx := t.Context()
	settingsSvc, db := patchFeatureSettings(t)
	require.NoError(t, settingsSvc.UpdateSettings(ctx, types.SettingsUpdate{"dockerHost": "unix:///nonexistent-arcane-test.sock"}))

	svc := NewService(ServiceParams{
		DB:              db,
		DockerService:   dockerInternal.NewDockerClientService(ctx, nil, settingsSvc, dockerInternal.ClientServiceOptions{}),
		SettingsService: settingsSvc,
	})

	records := []vulnerabilityInternal.VulnerabilityScanRecord{
		{
			ID:           "sha256:aaa",
			ImageName:    "nginx:latest",
			Status:       vulnerabilityInternal.ScanStatusCompleted,
			ScanTime:     time.Now(),
			FixableCount: new(3),
		},
		{
			ID:           "sha256:bbb",
			ImageName:    "sha256:bbb",
			Status:       vulnerabilityInternal.ScanStatusCompleted,
			ScanTime:     time.Now(),
			FixableCount: new(3),
		},
		{
			ID:           "sha256:ccc",
			ImageName:    "<none>:<none>",
			Status:       vulnerabilityInternal.ScanStatusCompleted,
			ScanTime:     time.Now(),
			FixableCount: new(3),
		},
		{
			ID:           "sha256:ddd",
			ImageName:    "registry.example.com:5000/team/nginx:arcane-rollback-ddd",
			Status:       vulnerabilityInternal.ScanStatusCompleted,
			ScanTime:     time.Now(),
			FixableCount: new(3),
		},
	}
	for i := range records {
		require.NoError(t, db.Create(&records[i]).Error)
		require.NoError(t, db.Create(&vulnerabilityInternal.VulnerabilityReportRecord{ImageID: records[i].ID, Data: "{}"}).Error)
	}

	targets, _, err := svc.ListPatchTargets(ctx, "0", pagination.QueryParams{Limit: 20})
	require.NoError(t, err)
	require.Len(t, targets, 1)
	require.Equal(t, "nginx:latest", targets[0].ImageRef)
}

func patchFeatureSettings(t *testing.T) (*settingsInternal.SettingsService, *database.DB) {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, gdb.AutoMigrate(&settingsInternal.SettingVariable{}, &vulnerabilityInternal.VulnerabilityScanRecord{}, &vulnerabilityInternal.VulnerabilityReportRecord{}, &ImagePatchRecord{}))
	db := &database.DB{DB: gdb}
	svc, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    t.Context(),
		DB:     db,
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	if err == nil {
		t.Cleanup(func() { require.NoError(t, svc.Stop(context.WithoutCancel(t.Context()))) })
	}
	require.NoError(t, err)
	return svc, db
}

func TestVulnerabilityFeatureBlocksReportPatchesOnly(t *testing.T) {
	settingsSvc, db := patchFeatureSettings(t)
	require.NoError(t, settingsSvc.SetBoolSetting(t.Context(), types.FeatureVulnerabilityManagementSettingKey, false))
	require.NoError(t, settingsSvc.UpdateSettings(t.Context(), types.SettingsUpdate{"dockerHost": "unix:///nonexistent-arcane-feature-test.sock"}))
	svc := NewService(ServiceParams{
		DB:              db,
		DockerService:   dockerInternal.NewDockerClientService(t.Context(), nil, settingsSvc, dockerInternal.ClientServiceOptions{}),
		SettingsService: settingsSvc,
	})
	_, err := svc.PatchImage(t.Context(), "0", "test-image", types.PatchOptions{ScanID: "test-image"}, types.Actor{})
	require.ErrorIs(t, err, common.ErrFeatureDisabled)
	_, _, err = svc.ListPatchTargets(t.Context(), "0", pagination.QueryParams{})
	require.ErrorIs(t, err, common.ErrFeatureDisabled)
	_, err = svc.Targets(t.Context(), "0")
	require.ErrorIs(t, err, common.ErrFeatureDisabled)
	// Standalone patching still reaches Docker; this test deliberately has no daemon.
	_, err = svc.PatchImage(t.Context(), "0", "test-image", types.PatchOptions{}, types.Actor{})
	require.Error(t, err)
	require.NotErrorIs(t, err, common.ErrFeatureDisabled)
	require.Contains(t, err.Error(), "failed to connect to Docker")
}

func TestQueuedReportPatchStopsWhenFeatureDisabled(t *testing.T) {
	settingsSvc, db := patchFeatureSettings(t)
	svc := NewService(ServiceParams{
		DB:              db,
		SettingsService: settingsSvc,
	})
	record := &ImagePatchRecord{
		EnvironmentID:   "0",
		OriginalImageID: "test-image",
		Mode:            string(types.PatchModeReport),
		Status:          string(types.PatchStatusPatching),
	}
	require.NoError(t, db.Create(record).Error)
	svc.patchSlot <- struct{}{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = svc.runPatch(t.Context(), record, patchRequest{PatchOptions: types.PatchOptions{ScanID: "test-image"}}, nil, "", "")
	}()
	require.NoError(t, settingsSvc.SetBoolSetting(t.Context(), types.FeatureVulnerabilityManagementSettingKey, false))
	// The active patch owns its slot until it finishes normally.
	require.Len(t, svc.patchSlot, 1)
	<-svc.patchSlot
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("queued patch did not stop")
	}
	var stored ImagePatchRecord
	require.NoError(t, db.First(&stored, "id = ?", record.ID).Error)
	require.Equal(t, string(types.PatchStatusFailed), stored.Status)
	require.NotNil(t, stored.Error)
	require.Contains(t, *stored.Error, string(types.FeatureVulnerabilityManagement))
	require.Empty(t, svc.patchSlot)
}

func TestDisabledFeatureSkipsPatchVerificationScan(t *testing.T) {
	settingsSvc, _ := patchFeatureSettings(t)
	require.NoError(t, settingsSvc.SetBoolSetting(t.Context(), types.FeatureVulnerabilityManagementSettingKey, false))
	var inspected atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		inspected.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"Id":"patched-image"}`))
	}))
	defer server.Close()
	dockerClient, err := mobyClient.New(mobyClient.WithHost(server.URL), mobyClient.WithAPIVersion("1.41"))
	require.NoError(t, err)
	defer func() { assert.NoError(t, dockerClient.Close()) }()
	svc := NewService(ServiceParams{
		DockerService:        dockerInternal.NewDockerClientService(t.Context(), nil, settingsSvc, dockerInternal.ClientServiceOptions{}).WithClient(dockerClient),
		SettingsService:      settingsSvc,
		VulnerabilityService: &vulnerabilityInternal.VulnerabilityService{},
	})
	require.NotPanics(t, func() {
		svc.verifyPatchedImage(t.Context(), &ImagePatchRecord{EnvironmentID: "0", PatchedRef: "test:patched"}, "")
	})
	require.Equal(t, int32(1), inspected.Load())
}

func TestAggregatePatchTargetsMergesEnvironments(t *testing.T) {
	scanned := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	bodies := map[string]types.Paginated[types.PatchTarget]{
		"a": {
			Success: true,
			Data: []types.PatchTarget{
				{
					ImageID:      "sha256:a1",
					ImageRef:     "nginx:1",
					FixableCount: 3,
					ScanTime:     scanned.Add(2 * time.Hour),
				},
				{
					ImageID:      "sha256:a2",
					ImageRef:     "redis:7",
					FixableCount: 1,
					ScanTime:     scanned,
				},
			},
			Pagination: types.PaginationResponse{TotalItems: 2, GrandTotalItems: 4},
		},
		"b": {
			Success: true,
			Data: []types.PatchTarget{
				{
					ImageID:      "sha256:b1",
					ImageRef:     "alpine:3",
					FixableCount: 5,
					ScanTime:     scanned.Add(time.Hour),
				},
			},
			Pagination: types.PaginationResponse{TotalItems: 1},
		},
	}
	var queries sync.Map
	ctx := httpx.WithEnvironmentScope(t.Context(), &httpx.EnvironmentScope{
		IDs:     []string{"a", "b", "c"},
		Request: httptest.NewRequest(http.MethodGet, "/api/agents/a,b,c/images/patches/targets?start=0&limit=20&order=desc", http.NoBody),
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/agents/"), "/")[0]
			queries.Store(id, r.URL.Query())
			body, ok := bodies[id]
			if !ok {
				w.WriteHeader(http.StatusBadGateway)
				_, _ = w.Write([]byte(`{"detail":"environment offline"}`))
				return
			}
			payload, err := json.Marshal(body)
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			_, _ = w.Write(payload)
		}),
		Resolve: func(_ context.Context, id string) (types.EnvironmentRef, error) {
			return types.EnvironmentRef{ID: id, Name: "Env " + id}, nil
		},
	})
	rowLabels := func(items []types.PatchTarget) []string {
		out := make([]string, 0, len(items))
		for _, item := range items {
			out = append(out, item.EnvironmentID+"/"+item.ImageRef)
		}
		return out
	}
	svc := NewService(ServiceParams{})
	merge := func(sort string, order pagination.SortOrder, start, limit int) types.Paginated[types.PatchTarget] {
		body, err := svc.AggregatePatchTargets(ctx, pagination.QueryParams{
			SortParams: pagination.SortParams{Sort: sort, Order: order},
			Params:     pagination.Params{Start: start, Limit: limit},
		})
		require.NoError(t, err)
		return body
	}

	defaults := merge("", pagination.SortDesc, 0, 20)
	assert.True(t, defaults.Success)
	assert.Equal(t, []string{"a/nginx:1", "b/alpine:3", "a/redis:7"}, rowLabels(defaults.Data))
	assert.Equal(t, "Env a", defaults.Data[0].EnvironmentName)
	assert.Equal(t, int64(3), defaults.Pagination.TotalItems)
	assert.Equal(t, int64(5), defaults.Pagination.GrandTotalItems)
	require.Len(t, defaults.FailedEnvironments, 1)
	assert.Equal(t, "c", defaults.FailedEnvironments[0].Environment.ID)
	for _, id := range []string{"a", "b"} {
		query, ok := queries.Load(id)
		require.True(t, ok)
		assert.Equal(t, "0", query.(url.Values).Get("start"))
		assert.Equal(t, "-1", query.(url.Values).Get("limit"))
	}

	assert.Equal(t, []string{"b/alpine:3", "a/nginx:1", "a/redis:7"}, rowLabels(merge("imageName", pagination.SortAsc, 0, -1).Data))
	assert.Equal(t, []string{"b/alpine:3", "a/nginx:1"}, rowLabels(merge("fixableCount", pagination.SortDesc, 0, 2).Data))
	assert.Equal(t, []string{"a/redis:7", "a/nginx:1", "b/alpine:3"}, rowLabels(merge("environment", pagination.SortAsc, 0, -1).Data))
}

func TestPruneHistoryKeepsLatestAndUnfinishedRecords(t *testing.T) {
	_, db := patchFeatureSettings(t)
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
	_, db := patchFeatureSettings(t)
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
