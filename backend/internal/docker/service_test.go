package docker

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyEvents "github.com/moby/moby/api/types/events"
	mobyImage "github.com/moby/moby/api/types/image"
	mobyClient "github.com/moby/moby/client"

	"kit.getarcane.app/concurrency"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	databaseTesting "getarcane.dev/arcane/v3/internal/database/testing"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/types/v3"
)

func TestDockerClientService_GetClientPinsEffectiveAPIVersion(t *testing.T) {
	t.Setenv("DOCKER_API_VERSION", "1.54")
	t.Setenv("DOCKER_HOST", "tcp://docker-from-env:2375")

	tests := []struct {
		name            string
		pingAPIVersion  string
		expectedVersion string
	}{
		{
			name:            "uses server API version",
			pingAPIVersion:  "1.41",
			expectedVersion: "1.41",
		},
		{
			name:            "falls back to minimum API version when ping version is empty",
			pingAPIVersion:  "",
			expectedVersion: mobyClient.MinAPIVersion,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newDockerPingTestServer(t, func() string { return tt.pingAPIVersion })
			svc := newDockerClientServiceForTest(t, server.URL)
			t.Cleanup(svc.Close)

			cli, err := svc.GetClient(t.Context())
			require.NoError(t, err)

			assert.Equal(t, server.URL, cli.DaemonHost())
			assert.Equal(t, tt.expectedVersion, cli.ClientVersion())
			assert.NotEqual(t, mobyClient.MaxAPIVersion, cli.ClientVersion())
		})
	}
}

func TestQNAPDashboardSkipsExpensiveRequests(t *testing.T) {
	var statsCalls atomic.Int32
	server := newDockerPingTestServerWithHandler(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.RequestURI() {
		case "/_ping":
			w.Header().Set("Api-Version", "1.46")
			w.Header().Set("Server", "Docker/27.1.2-qnap16 (linux)")
		case "/v1.46/containers/web/stats?one-shot=true&stream=false":
			statsCalls.Add(1)
			_, _ = w.Write([]byte(`{}`))
		case "/v1.46/containers/json?all=1":
			_, _ = w.Write([]byte(`[{"Id":"web"}]`))
		default:
			t.Errorf("unexpected Docker request: %s", r.URL)
			http.Error(w, "unexpected request", http.StatusBadRequest)
		}
	})
	svc := newDockerClientServiceForTest(t, server.URL)
	defer svc.Close()
	items, err := svc.ListContainers(t.Context(), true)
	require.NoError(t, err)
	require.Len(t, items, 1)
	_, err = svc.GetDiskUsage(t.Context())
	require.ErrorIs(t, err, common.ErrDockerDiskUsageDisabled)
	_, err = svc.ContainerStats(t.Context(), items[0].ID, mobyClient.ContainerStatsOptions{})
	require.ErrorIs(t, err, common.ErrContainerStatsDisabled)
	require.Zero(t, statsCalls.Load())

	require.NoError(t, svc.settingsService.UpdateSettings(t.Context(), types.SettingsUpdate{types.FeatureContainerStatsSettingKey: "true"}))
	response, err := svc.ContainerStats(t.Context(), items[0].ID, mobyClient.ContainerStatsOptions{})
	require.NoError(t, err)
	require.NoError(t, response.Body.Close())
	require.Equal(t, int32(1), statsCalls.Load())
	_, err = svc.DiskUsage(t.Context(), mobyClient.DiskUsageOptions{Volumes: true})
	require.ErrorIs(t, err, common.ErrDockerDiskUsageDisabled)
}

func TestDockerClientService_WatchEventsResumesFromLastEventAfterRefresh(t *testing.T) {
	first := mobyEvents.Message{
		Type:     mobyEvents.ImageEventType,
		Action:   mobyEvents.ActionPull,
		TimeNano: 1_700_000_000_123_456_789,
	}
	payload, err := json.Marshal(first)
	require.NoError(t, err)
	var pings, eventCalls atomic.Int32
	type reconnect struct {
		since string
		pings int32
	}
	reconnected := make(chan reconnect, 1)
	server := newDockerPingTestServerWithHandler(t, func(w http.ResponseWriter, r *http.Request) {
		switch path.Base(r.URL.Path) {
		case "_ping":
			pings.Add(1)
			w.Header().Set("Api-Version", "1.41")
			w.WriteHeader(http.StatusOK)
		case "events":
			w.Header().Set("Content-Type", "application/json")
			if eventCalls.Add(1) == 1 {
				assert.Empty(t, r.URL.Query().Get("since"))
				_, _ = w.Write(payload)
				return
			}
			select {
			case reconnected <- reconnect{since: r.URL.Query().Get("since"), pings: pings.Load()}:
			default:
			}
			w.WriteHeader(http.StatusOK)
			<-r.Context().Done()
		default:
			http.NotFound(w, r)
		}
	})
	svc := newDockerClientServiceForTest(t, server.URL)
	t.Cleanup(svc.Close)
	stop := concurrency.Supervise(t.Context(), concurrency.SuperviseConfig{
		Run: func(ctx context.Context) error {
			svc.WatchEvents(ctx)
			return nil
		},
		Name: "Docker event watcher",
	}).Stop
	t.Cleanup(func() { _ = stop(context.WithoutCancel(t.Context())) })

	got := <-reconnected
	assert.Equal(t, "1700000000.123456790", got.since)
	// One probe from the initial GetClient, one from the RefreshClient before reconnecting.
	assert.GreaterOrEqual(t, got.pings, int32(2))
}

func TestFetchDiskUsage_RetriesWithoutDeadStatusForPodman(t *testing.T) {
	var mu sync.Mutex
	var statusFilters []map[string]bool
	server := newDockerPingTestServerWithHandler(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/system/df"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"Images":[{"Id":"sha256:unused","Containers":0,"Size":500,"SharedSize":100}]}`))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/containers/json"):
			assert.Equal(t, "1", r.URL.Query().Get("all"))
			assert.Equal(t, "1", r.URL.Query().Get("size"))
			var filters mobyClient.Filters
			if !assert.NoError(t, json.Unmarshal([]byte(r.URL.Query().Get("filters")), &filters)) {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			mu.Lock()
			statusFilters = append(statusFilters, filters["status"])
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			if filters["status"][string(mobyContainer.StateDead)] {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"cause":"invalid argument","message":"unknown container state: dead: invalid argument","response":500}`))
				return
			}
			_, _ = w.Write([]byte(`[{"Id":"stopped-podman","State":"exited","SizeRw":42}]`))
		default:
			http.NotFound(w, r)
		}
	})

	cli, err := mobyClient.New(
		mobyClient.WithHost(server.URL),
		mobyClient.WithAPIVersion("1.41"),
		mobyClient.WithHTTPClient(server.Client()),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = cli.Close() })

	usage, err := FetchDiskUsage(t.Context(), cli, mobyClient.DiskUsageOptions{
		Containers: true,
		Images:     true,
		Volumes:    true,
		BuildCache: true,
		Verbose:    true,
	})
	require.NoError(t, err)
	require.Len(t, usage.Containers.Items, 1)
	assert.Equal(t, "stopped-podman", usage.Containers.Items[0].ID)
	assert.EqualValues(t, 42, usage.Containers.Items[0].SizeRw)
	require.Len(t, usage.Images.Items, 1)
	assert.Equal(t, "sha256:unused", usage.Images.Items[0].ID)

	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []map[string]bool{
		{"created": true, "removing": true, "exited": true, "dead": true},
		{"created": true, "removing": true, "exited": true},
	}, statusFilters)
}

func TestFetchDiskUsage_NormalizesPodmanImageRows(t *testing.T) {
	server := newDockerPingTestServerWithHandler(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/system/df"):
			_, _ = w.Write([]byte(`{"Images":[` +
				`{"Id":"a0e2","RepoTags":["<none>"],"Containers":0,"Size":148},` +
				`{"Id":"d70d","RepoTags":["beta"],"Containers":1,"Size":167},` +
				`{"Id":"d70d","RepoTags":["<none>"],"Containers":1,"Size":167},` +
				`{"Id":"gone","RepoTags":["<none>"],"Containers":0,"Size":1}]}`))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/images/json"):
			_, _ = w.Write([]byte(`[` +
				`{"Id":"sha256:a0e2","RepoTags":[]},` +
				`{"Id":"sha256:d70d","RepoTags":["ghcr.io/tasmoadmin/tasmoadmin:beta"]}]`))
		default:
			http.NotFound(w, r)
		}
	})

	cli, err := mobyClient.New(
		mobyClient.WithHost(server.URL),
		mobyClient.WithAPIVersion("1.41"),
		mobyClient.WithHTTPClient(server.Client()),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = cli.Close() })

	usage, err := FetchDiskUsage(t.Context(), cli, mobyClient.DiskUsageOptions{Images: true, Verbose: true})
	require.NoError(t, err)
	require.Len(t, usage.Images.Items, 2)
	assert.Equal(t, "sha256:a0e2", usage.Images.Items[0].ID)
	assert.Empty(t, usage.Images.Items[0].RepoTags)
	assert.EqualValues(t, 148, usage.Images.Items[0].Size)
	assert.Equal(t, "sha256:d70d", usage.Images.Items[1].ID)
	assert.Equal(t, []string{"ghcr.io/tasmoadmin/tasmoadmin:beta"}, usage.Images.Items[1].RepoTags)
	assert.EqualValues(t, 1, usage.Images.Items[1].Containers)
}

func TestCountImageUsage_UsesContainerImageIDs(t *testing.T) {
	images := []mobyImage.Summary{
		{ID: "sha256:image-a", Containers: -1, Size: 100},
		{ID: "sha256:image-b", Containers: 0, Size: 25},
		{ID: "sha256:image-c", Containers: 99, Size: 3},
		{ID: "sha256:image-d", Labels: map[string]string{"com.docker.dhi.name": "dhi/node", "com.docker.dhi.date.end-of-life": "2026-11-10"}},
		{ID: "sha256:image-e", Labels: map[string]string{"com.docker.dhi.name": "dhi/node", "com.docker.dhi.date.end-of-life": "2026-10-01"}},
		{ID: "sha256:image-f", Labels: map[string]string{"com.docker.dhi.name": "dhi/node", "com.docker.dhi.date.end-of-life": "2027-11-10"}},
	}

	containers := []mobyContainer.Summary{
		{ImageID: "sha256:image-a"},
		{ImageID: "sha256:image-c"},
		{ImageID: "sha256:image-a"},
		{ImageID: ""},
	}

	counts := CountImageUsage(images, containers, time.Date(2026, 10, 20, 0, 0, 0, 0, time.UTC))

	assert.Equal(t, 2, counts.Inuse)
	assert.Equal(t, 4, counts.Unused)
	assert.Equal(t, 6, counts.Total)
	assert.Equal(t, 1, counts.HardenedEndingSoon)
	assert.Equal(t, 1, counts.HardenedEndOfLife)
	assert.Equal(t, int64(128), counts.TotalSize)
}

func TestVisibleImages_HidesBuildLayersAndInternalImages(t *testing.T) {
	images := []mobyImage.Summary{
		{ID: "sha256:layer", RepoTags: []string{"<none>:<none>"}},
		{ID: "sha256:base", RepoTags: []string{"base:1"}},
		{ID: "sha256:app", RepoTags: []string{"app:1"}, ParentID: "sha256:layer"},
		{ID: "sha256:other", RepoTags: []string{"other:1"}, ParentID: "sha256:base"},
		{ID: "sha256:dangling"},
		{ID: "sha256:tools", RepoTags: []string{"ghcr.io/getarcaneapp/tools:latest"}},
	}
	ids := func(images []mobyImage.Summary) []string {
		var ids []string
		for _, img := range images {
			ids = append(ids, img.ID)
		}
		return ids
	}

	assert.Equal(t, []string{"sha256:base", "sha256:app", "sha256:other", "sha256:dangling"}, ids(VisibleImages(images, false)))
	assert.Equal(t, []string{"sha256:base", "sha256:app", "sha256:other", "sha256:dangling", "sha256:tools"}, ids(VisibleImages(images, true)))
	assert.Len(t, images, 6)
}

func newDockerClientServiceForTest(t *testing.T, host string) *DockerClientService {
	t.Helper()
	db := databaseTesting.New(t)
	settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    t.Context(),
		DB:     db,
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, settingsService.Stop(context.WithoutCancel(t.Context()))) })
	require.NoError(t, settingsService.UpdateSettings(t.Context(), types.SettingsUpdate{"dockerHost": host}))
	return NewDockerClientService(t.Context(), db, settingsService, ClientServiceOptions{})
}

func newDockerPingTestServer(t *testing.T, apiVersion func() string) *httptest.Server {
	t.Helper()

	return newDockerPingTestServerWithHandler(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/_ping" {
			http.NotFound(w, r)
			return
		}

		if version := apiVersion(); version != "" {
			w.Header().Set("Api-Version", version)
		}
		w.WriteHeader(http.StatusOK)
	})
}

func newDockerPingTestServerWithHandler(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	return server
}
