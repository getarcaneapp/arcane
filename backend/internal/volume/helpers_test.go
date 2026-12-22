package volume

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyClient "github.com/moby/moby/client"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
)

func newVolumeServiceTestDockerClient(t *testing.T, server *httptest.Server) *mobyClient.Client {
	t.Helper()
	dockerClient, err := mobyClient.New(
		mobyClient.WithHost(server.URL),
		mobyClient.WithAPIVersion("1.41"),
		mobyClient.WithHTTPClient(server.Client()),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = dockerClient.Close() })
	return dockerClient
}

func TestCreateTempContainerReusesWritableHelper(t *testing.T) {
	var createCalls, startCalls, removeCalls int
	var createRequest struct {
		HostConfig      *mobyContainer.HostConfig `json:"HostConfig"`
		Image           string                    `json:"Image"`
		NetworkDisabled bool                      `json:"NetworkDisabled"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/images/") && strings.HasSuffix(r.URL.Path, "/json"):
			w.Header().Set("Content-Type", "application/json")
			if err := json.MarshalWrite(w, map[string]string{"Id": "tools-image"}); err != nil {
				t.Errorf("encode image inspect response: %v", err)
			}
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/containers/create"):
			createCalls++
			if err := json.UnmarshalRead(r.Body, &createRequest); err != nil {
				t.Errorf("decode container create request: %v", err)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			if err := json.MarshalWrite(w, map[string]any{"Id": "helper-1", "Warnings": []string{}}); err != nil {
				t.Errorf("encode container create response: %v", err)
			}
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/containers/helper-1/start"):
			startCalls++
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/containers/helper-1/json"):
			w.Header().Set("Content-Type", "application/json")
			if err := json.MarshalWrite(w, mobyContainer.InspectResponse{
				ID:    "helper-1",
				State: &mobyContainer.State{Running: true},
			}); err != nil {
				t.Errorf("encode container inspect response: %v", err)
			}
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/containers/helper-1/exec"):
			http.Error(w, "acfs not found", http.StatusInternalServerError)
		case r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/containers/helper-1"):
			removeCalls++
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "unexpected Docker request: "+r.Method+" "+r.URL.Path, http.StatusInternalServerError)
		}
	}))
	t.Cleanup(server.Close)

	service := &VolumeService{
		settingsService: newVolumeTestSettingsService(t),
		dockerService:   newVolumeTestDockerService(t, newVolumeServiceTestDockerClient(t, server)),
		helperByVolume:  make(map[string]*volumeHelper),
	}

	firstID, releaseFirst, err := service.acquireVolumeHelper(t.Context(), "workspace-volume")
	require.NoError(t, err)
	secondID, releaseSecond, err := service.acquireVolumeHelper(t.Context(), "workspace-volume")
	require.NoError(t, err)

	require.Equal(t, "helper-1", firstID)
	require.Equal(t, firstID, secondID)
	require.Equal(t, 1, createCalls)
	require.Equal(t, 1, startCalls)
	require.Zero(t, removeCalls)
	require.True(t, createRequest.NetworkDisabled)
	require.NotNil(t, createRequest.HostConfig)
	require.Equal(t, []string{"workspace-volume:/volume"}, createRequest.HostConfig.Binds)
	require.Equal(t, 2, service.helperByVolume["workspace-volume"].inUse)

	service.helperByVolume["workspace-volume"].lastUsedAt = time.Now().Add(-time.Hour)
	require.Empty(t, service.collectStaleHelperIDs(time.Now(), time.Minute))
	require.Contains(t, service.helperByVolume, "workspace-volume")

	require.NoError(t, service.settingsService.UpdateSetting(t.Context(), "toolsImageVersion", "0.11.0"))
	callerCtx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, release, acquireErr := service.acquireVolumeHelper(callerCtx, "workspace-volume")
		if acquireErr == nil {
			release()
		}
		done <- acquireErr
	}()
	require.Eventually(t, func() bool {
		service.helperMu.Lock()
		defer service.helperMu.Unlock()
		return service.helperByVolume["workspace-volume"].drained != nil
	}, time.Second, time.Millisecond)
	// Join the pending resolution synchronously before canceling its first caller.
	waiting := service.helperGroup.DoChan("workspace-volume", func() (any, error) {
		t.Error("expected to join the existing helper resolution")
		return nil, nil
	})
	cancel()
	require.ErrorIs(t, <-done, context.Canceled)
	releaseFirst()
	require.Zero(t, removeCalls)
	releaseSecond()
	result := <-waiting
	require.NoError(t, result.Err)
	require.Equal(t, "helper-1", result.Val)
	require.Equal(t, 1, removeCalls)
	require.Equal(t, 2, createCalls)
	require.Equal(t, "ghcr.io/getarcaneapp/tools:0.11.0", createRequest.Image)
	require.Zero(t, service.helperByVolume["workspace-volume"].inUse)

	t.Run("failed ACFS check drains both holds before replacement", func(t *testing.T) {
		removalsBefore := removeCalls
		helper := service.helperByVolume["workspace-volume"]
		releaseA, ok := service.acquireHelper("workspace-volume", helper.id, helper.selectedImage)
		require.True(t, ok)
		releaseB, ok := service.acquireHelper("workspace-volume", helper.id, helper.selectedImage)
		require.True(t, ok)
		_, checkErr := service.requireVolumeHelperACFS(t.Context(), "workspace-volume", helper.id)
		require.ErrorIs(t, checkErr, common.ErrVolumeWorkspaceHelperUnavailable)
		require.NotNil(t, helper.drained)

		releaseA()
		require.Same(t, helper, service.helperByVolume["workspace-volume"])
		select {
		case <-helper.drained:
			t.Fatal("helper drained with one hold remaining")
		default:
		}
		releaseB()
		select {
		case <-helper.drained:
		default:
			t.Fatal("helper did not drain after the last release")
		}
		require.Equal(t, removalsBefore, removeCalls)

		_, release, acquireErr := service.acquireVolumeHelper(t.Context(), "workspace-volume")
		require.NoError(t, acquireErr)
		defer release()
		require.Equal(t, removalsBefore+1, removeCalls)
		require.NotSame(t, helper, service.helperByVolume["workspace-volume"])
		require.Equal(t, helper.selectedImage, createRequest.Image)
	})
}

func TestCollectStaleHelperIDs(t *testing.T) {
	now := time.Now()
	s := &VolumeService{
		helperByVolume: map[string]*volumeHelper{
			"fresh":  {id: "c-fresh", lastUsedAt: now.Add(-1 * time.Minute)},
			"stale":  {id: "c-stale", lastUsedAt: now.Add(-11 * time.Minute)},
			"atedge": {id: "c-atedge", lastUsedAt: now.Add(-10 * time.Minute)},
			"nilent": nil,
		},
	}

	stale := s.collectStaleHelperIDs(now, 10*time.Minute)

	require.ElementsMatch(t, []string{"c-stale", "c-atedge"}, stale,
		"helpers idle >= timeout (and exactly at the edge) should be collected")

	require.Len(t, s.helperByVolume, 1)
	require.Contains(t, s.helperByVolume, "fresh")
}

func TestCollectStaleHelperIDsSkipsInUseHelpers(t *testing.T) {
	now := time.Now()
	s := &VolumeService{
		helperByVolume: map[string]*volumeHelper{
			"vol-a": {id: "c-a", lastUsedAt: now.Add(-30 * time.Minute)},
		},
	}

	release, ok := s.acquireHelper("vol-a", "c-a", "")
	require.True(t, ok)

	require.Empty(t, s.collectStaleHelperIDs(now, 10*time.Minute),
		"an in-use helper must survive the reaper regardless of lastUsedAt")
	require.Contains(t, s.helperByVolume, "vol-a")

	release()
	require.Empty(t, s.collectStaleHelperIDs(now, 10*time.Minute),
		"release refreshes the idle clock, so the helper is fresh again")
	stale := s.collectStaleHelperIDs(now.Add(11*time.Minute), 10*time.Minute)
	require.Equal(t, []string{"c-a"}, stale)

	// Acquiring a helper that was reaped (or replaced) since resolve must fail
	// so the caller re-resolves instead of using a dead container.
	_, ok = s.acquireHelper("vol-a", "c-a", "")
	require.False(t, ok)
}

func TestTakeHelperID(t *testing.T) {
	s := &VolumeService{
		helperByVolume: map[string]*volumeHelper{
			"vol-a": {id: "c-a", lastUsedAt: time.Now()},
		},
	}

	require.Equal(t, "c-a", s.takeHelperID("vol-a"))
	require.NotContains(t, s.helperByVolume, "vol-a")

	require.Empty(t, s.takeHelperID("vol-a"))
	require.Empty(t, s.takeHelperID("never-existed"))
}

func TestTouchHelper(t *testing.T) {
	old := time.Now().Add(-30 * time.Minute)
	s := &VolumeService{
		helperByVolume: map[string]*volumeHelper{
			"vol-a": {id: "c-a", lastUsedAt: old},
		},
	}

	s.touchHelper("vol-a")
	require.True(t, s.helperByVolume["vol-a"].lastUsedAt.After(old),
		"touch should reset the idle clock forward")

	s.touchHelper("missing")
	require.NotContains(t, s.helperByVolume, "missing")
}

func newVolumeTestSettingsService(t *testing.T) *settingsInternal.SettingsService {
	t.Helper()

	gormDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, gormDB.AutoMigrate(&settingsInternal.SettingVariable{}))
	settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    t.Context(),
		DB:     &database.DB{DB: gormDB},
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, settingsService.Stop(context.WithoutCancel(t.Context()))) })
	return settingsService
}

func newVolumeTestDockerService(t *testing.T, dockerClient *mobyClient.Client) *dockerInternal.DockerClientService {
	t.Helper()

	return dockerInternal.NewDockerClientService(t.Context(), nil, newVolumeTestSettingsService(t), dockerInternal.ClientServiceOptions{}).WithClient(dockerClient)
}
