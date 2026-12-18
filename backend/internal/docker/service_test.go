package docker

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"net"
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
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyEvents "github.com/moby/moby/api/types/events"
	mobyImage "github.com/moby/moby/api/types/image"
	mobyClient "github.com/moby/moby/client"

	"kit.getarcane.app/concurrency"
	"kit.getarcane.app/docker/streams/bus"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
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

func TestDockerClientService_GetClientReturnsCachedClientUntilRefresh(t *testing.T) {
	server := newDockerPingTestServer(t, func() string { return "1.41" })
	svc := newDockerClientServiceForTest(t, server.URL)

	firstClient, err := svc.GetClient(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = firstClient.Close()
	})

	secondClient, err := svc.GetClient(t.Context())
	require.NoError(t, err)

	assert.Same(t, firstClient, secondClient)
	assert.Equal(t, "1.41", secondClient.ClientVersion())
}

func TestDockerClientService_RefreshClientRecreatesCachedClientAfterAPIVersionChange(t *testing.T) {
	apiVersion := atomic.Value{}
	apiVersion.Store("1.41")
	server := newDockerPingTestServer(t, func() string {
		return apiVersion.Load().(string)
	})
	svc := newDockerClientServiceForTest(t, server.URL)

	firstClient, err := svc.GetClient(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = firstClient.Close()
	})
	assert.Equal(t, "1.41", firstClient.ClientVersion())

	apiVersion.Store("1.42")

	err = svc.RefreshClient(t.Context())
	require.NoError(t, err)
	secondClient := svc.Client
	t.Cleanup(func() {
		_ = secondClient.Close()
	})

	assert.NotSame(t, firstClient, secondClient)
	assert.Equal(t, "1.42", secondClient.ClientVersion())
}

func TestDockerClientService_RefreshClientClosesOldCachedClientWhenReplaced(t *testing.T) {
	var oldServerClosedConnections atomic.Int32
	oldServer := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/_ping" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Api-Version", "1.41")
		w.WriteHeader(http.StatusOK)
	}))
	oldServer.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateClosed {
			oldServerClosedConnections.Add(1)
		}
	}
	oldServer.Start()
	t.Cleanup(oldServer.Close)
	newServer := newDockerPingTestServer(t, func() string { return "1.42" })
	svc := newDockerClientServiceForTest(t, oldServer.URL)

	firstClient, err := svc.GetClient(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = firstClient.Close()
	})

	_, err = firstClient.Ping(t.Context(), mobyClient.PingOptions{})
	require.NoError(t, err)
	closedBeforeReplace := oldServerClosedConnections.Load()

	require.NoError(t, svc.settingsService.UpdateSettings(t.Context(), types.SettingsUpdate{"dockerHost": newServer.URL}))
	require.Eventually(t, func() bool {
		svc.mu.Lock()
		defer svc.mu.Unlock()
		return svc.Client == nil
	}, time.Second, 10*time.Millisecond)

	err = svc.RefreshClient(t.Context())
	require.NoError(t, err)
	secondClient := svc.Client
	t.Cleanup(func() {
		_ = secondClient.Close()
	})

	require.Eventually(t, func() bool {
		return oldServerClosedConnections.Load() > closedBeforeReplace
	}, time.Second, 10*time.Millisecond)
	assert.NotSame(t, firstClient, secondClient)
	assert.Equal(t, "1.42", secondClient.ClientVersion())
}

func TestDockerClientService_GetClientRebuildsClientWhenDockerHostChanges(t *testing.T) {
	oldServer := newDockerPingTestServer(t, func() string { return "1.41" })
	newServer := newDockerPingTestServer(t, func() string { return "1.41" })
	svc := newDockerClientServiceForTest(t, oldServer.URL)
	t.Cleanup(svc.Close)

	firstClient, err := svc.GetClient(t.Context())
	require.NoError(t, err)
	require.Equal(t, oldServer.URL, firstClient.DaemonHost())

	require.NoError(t, svc.settingsService.UpdateSettings(t.Context(), types.SettingsUpdate{"dockerHost": newServer.URL}))

	require.Eventually(t, func() bool {
		cli, getErr := svc.GetClient(t.Context())
		return getErr == nil && cli.DaemonHost() == newServer.URL
	}, time.Second, 10*time.Millisecond)
	host, err := svc.DockerHost()
	require.NoError(t, err)
	assert.Equal(t, newServer.URL, host)
}

func TestDockerClientService_RefreshClientProbeFailureKeepsCachedClient(t *testing.T) {
	var failProbe atomic.Bool
	server := newDockerPingTestServerWithHandler(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/_ping" {
			http.NotFound(w, r)
			return
		}
		if failProbe.Load() {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Api-Version", "1.41")
		w.WriteHeader(http.StatusOK)
	})
	svc := newDockerClientServiceForTest(t, server.URL)

	firstClient, err := svc.GetClient(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = firstClient.Close()
	})

	failProbe.Store(true)

	err = svc.RefreshClient(t.Context())
	require.Error(t, err)
	assert.Same(t, firstClient, svc.Client)
	assert.Equal(t, "1.41", svc.clientVersion)
	assert.False(t, svc.clientLastProbe.IsZero())
}

func TestDockerClientService_PublishesDaemonImageEvents(t *testing.T) {
	expected := mobyEvents.Message{
		Type:     mobyEvents.ImageEventType,
		Action:   mobyEvents.ActionPull,
		TimeNano: 123,
		Actor: mobyEvents.Actor{
			ID:         "nginx:latest",
			Attributes: map[string]string{"name": "nginx"},
		},
	}
	payload, err := json.Marshal(expected)
	require.NoError(t, err)
	server := newDockerPingTestServerWithHandler(t, func(w http.ResponseWriter, r *http.Request) {
		switch path.Base(r.URL.Path) {
		case "_ping":
			w.Header().Set("Api-Version", "1.41")
			w.WriteHeader(http.StatusOK)
		case "events":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	})
	svc := newDockerClientServiceForTest(t, server.URL)
	t.Cleanup(svc.Close)
	eventCh, unsubscribe := svc.EventBus().Subscribe(mobyEvents.ImageEventType, bus.SubscribeOptions{})
	t.Cleanup(unsubscribe)
	stop := concurrency.Supervise(t.Context(), concurrency.SuperviseConfig{
		Run: func(ctx context.Context) error {
			svc.WatchEvents(ctx)
			return nil
		},
		Name: "Docker event watcher",
	}).Stop
	t.Cleanup(func() { _ = stop(context.WithoutCancel(t.Context())) })

	select {
	case message := <-eventCh:
		require.Equal(t, expected, message)
	case <-time.After(time.Second):
		t.Fatal("daemon image event was not published")
	}
}

func TestDockerClientService_EventActorStopCancelsAndJoinsStream(t *testing.T) {
	streamStarted := make(chan struct{})
	streamStopped := make(chan struct{})
	server := newDockerPingTestServerWithHandler(t, func(w http.ResponseWriter, r *http.Request) {
		switch path.Base(r.URL.Path) {
		case "_ping":
			w.Header().Set("Api-Version", "1.41")
			w.WriteHeader(http.StatusOK)
		case "events":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
			close(streamStarted)
			<-r.Context().Done()
			close(streamStopped)
		default:
			http.NotFound(w, r)
		}
	})

	service := newDockerClientServiceForTest(t, server.URL)
	t.Cleanup(service.Close)

	eventsCh, unsubscribe := service.EventBus().Subscribe(mobyEvents.ImageEventType, bus.SubscribeOptions{})
	t.Cleanup(unsubscribe)
	stop := concurrency.Supervise(t.Context(), concurrency.SuperviseConfig{
		Run: func(ctx context.Context) error {
			service.WatchEvents(ctx)
			return nil
		},
		Name: "Docker event watcher",
	}).Stop

	select {
	case <-streamStarted:
	case <-time.After(time.Second):
		require.FailNow(t, "Docker event stream did not start")
	}
	select {
	case message := <-eventsCh:
		t.Fatalf("connecting without daemon events published an unexpected event: %v", message)
	default:
	}

	stopCtx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	require.NoError(t, stop(stopCtx))
	require.Eventually(t, func() bool {
		select {
		case <-streamStopped:
			return true
		default:
			return false
		}
	}, time.Second, time.Millisecond)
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

	select {
	case got := <-reconnected:
		assert.Equal(t, "1700000000.123456790", got.since)
		// One probe from the initial GetClient, one from the RefreshClient before reconnecting.
		assert.GreaterOrEqual(t, got.pings, int32(2))
	case <-time.After(5 * time.Second):
		t.Fatal("event stream did not reconnect")
	}
}

func TestDockerClientService_EngineCachesUntilClientChanges(t *testing.T) {
	var versionCalls atomic.Int32
	server := newDockerPingTestServerWithHandler(t, func(w http.ResponseWriter, r *http.Request) {
		switch path.Base(r.URL.Path) {
		case "_ping":
			w.Header().Set("Api-Version", "1.41")
			w.WriteHeader(http.StatusOK)
		case "version":
			versionCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"Platform":{"Name":"Podman Engine"}}`))
		case "info":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"CgroupVersion":"2"}`))
		default:
			http.NotFound(w, r)
		}
	})
	svc := newDockerClientServiceForTest(t, server.URL)
	t.Cleanup(svc.Close)

	first, err := svc.Engine(t.Context())
	require.NoError(t, err)
	second, err := svc.Engine(t.Context())
	require.NoError(t, err)

	assert.Equal(t, "podman", first.Name)
	assert.Equal(t, "2", first.CgroupVersion)
	assert.Equal(t, first, second)
	assert.Equal(t, int32(1), versionCalls.Load())

	copied := svc.WithClient(svc.Client)
	_, err = copied.Engine(t.Context())
	require.NoError(t, err)
	assert.Equal(t, int32(2), versionCalls.Load())

	svc.Close()
	_, err = svc.Engine(t.Context())
	require.NoError(t, err)
	assert.Equal(t, int32(3), versionCalls.Load())
}

func TestDockerClientService_ListContainersCachedUntilInvalidated(t *testing.T) {
	var listCalls atomic.Int32
	daemonEvents := make(chan mobyEvents.Message)
	server := newDockerPingTestServerWithHandler(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case path.Base(r.URL.Path) == "_ping":
			w.Header().Set("Api-Version", "1.41")
			w.WriteHeader(http.StatusOK)
		case path.Base(r.URL.Path) == "events":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			assert.NoError(t, http.NewResponseController(w).Flush())
			for {
				select {
				case <-r.Context().Done():
					return
				case message := <-daemonEvents:
					assert.NoError(t, json.MarshalWrite(w, message))
					assert.NoError(t, http.NewResponseController(w).Flush())
				}
			}
		case path.Base(r.URL.Path) == "json":
			listCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"Id":"abc","State":"running"}]`))
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	})
	svc := newDockerClientServiceForTest(t, server.URL)
	t.Cleanup(svc.Close)

	_, err := svc.ListContainers(t.Context(), false)
	require.NoError(t, err)
	_, err = svc.ListContainers(t.Context(), false)
	require.NoError(t, err)
	assert.Equal(t, int32(2), listCalls.Load(), "lists are not cached before the event stream is live")

	stop := concurrency.Supervise(t.Context(), concurrency.SuperviseConfig{
		Run: func(ctx context.Context) error {
			svc.WatchEvents(ctx)
			return nil
		},
		Name: "Docker event watcher",
	}).Stop
	t.Cleanup(func() { _ = stop(context.WithoutCancel(t.Context())) })
	require.Eventually(t, func() bool { return svc.inventory.Load() != nil }, time.Second, time.Millisecond)

	listCalls.Store(0)
	for range 3 {
		containers, listErr := svc.ListContainers(t.Context(), false)
		require.NoError(t, listErr)
		require.Len(t, containers, 1)
	}
	assert.Equal(t, int32(1), listCalls.Load())

	_, err = svc.ListContainers(t.Context(), true)
	require.NoError(t, err)
	assert.Equal(t, int32(2), listCalls.Load())

	daemonEvents <- mobyEvents.Message{Type: mobyEvents.ContainerEventType, Action: "exec_start: sh", TimeNano: 1}
	_, err = svc.ListContainers(t.Context(), false)
	require.NoError(t, err)
	assert.Equal(t, int32(2), listCalls.Load(), "exec events do not change the container list")

	daemonEvents <- mobyEvents.Message{Type: mobyEvents.ContainerEventType, Action: mobyEvents.ActionDie, TimeNano: 2}
	require.Eventually(t, func() bool {
		_, listErr := svc.ListContainers(t.Context(), false)
		return listErr == nil && listCalls.Load() == 3
	}, time.Second, time.Millisecond)

	_, err = svc.ContainerRemove(t.Context(), "abc", mobyClient.ContainerRemoveOptions{})
	require.NoError(t, err)
	_, err = svc.ListContainers(t.Context(), false)
	require.NoError(t, err)
	assert.Equal(t, int32(4), listCalls.Load(), "an Arcane write drops the cached list before its event arrives")
}

func TestDockerClientService_GetDiskUsageSharesOneFetchAcrossQueuedInventoryChanges(t *testing.T) {
	var usageCalls atomic.Int32
	releaseUsage := make(chan struct{})
	daemonEvents := make(chan mobyEvents.Message)
	server := newDockerPingTestServerWithHandler(t, func(w http.ResponseWriter, r *http.Request) {
		switch path.Base(r.URL.Path) {
		case "_ping":
			w.Header().Set("Api-Version", "1.41")
			w.WriteHeader(http.StatusOK)
		case "events":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			assert.NoError(t, http.NewResponseController(w).Flush())
			for {
				select {
				case <-r.Context().Done():
					return
				case message := <-daemonEvents:
					assert.NoError(t, json.MarshalWrite(w, message))
					assert.NoError(t, http.NewResponseController(w).Flush())
				}
			}
		case "df":
			// Only the two expected fetches are held, so an unexpected third fails the count instead of hanging.
			if usageCalls.Add(1) <= 2 {
				select {
				case <-releaseUsage:
				case <-r.Context().Done():
					return
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		case "json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[]`))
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
	require.Eventually(t, func() bool { return svc.inventory.Load() != nil }, time.Second, time.Millisecond)

	// An abandoned request returns at once but leaves its fetch queued, so each one is registered before the next step.
	abandoned, cancel := context.WithCancel(t.Context())
	cancel()
	var flights []string
	request := func() {
		flights = append(flights, fmt.Sprintf("%p", svc.inventory.Load()))
		_, err := svc.GetDiskUsage(abandoned)
		require.ErrorIs(t, err, context.Canceled)
	}
	// Each event replaces the inventory, as on a busy host, while a fetch is still running.
	changeInventory := func(timeNano int64) {
		previous := svc.inventory.Load()
		daemonEvents <- mobyEvents.Message{Type: mobyEvents.ContainerEventType, Action: mobyEvents.ActionDie, TimeNano: timeNano}
		require.Eventually(t, func() bool { return svc.inventory.Load() != previous }, time.Second, time.Millisecond)
	}

	request()
	require.Eventually(t, func() bool { return usageCalls.Load() == 1 }, 10*time.Second, time.Millisecond)
	for i := range 3 {
		changeInventory(int64(i + 1))
		request()
	}
	releaseUsage <- struct{}{}
	require.Eventually(t, func() bool { return usageCalls.Load() == 2 }, 30*time.Second, time.Millisecond)
	changeInventory(4)
	releaseUsage <- struct{}{}

	// Joining each flight waits for it to finish; one that already finished runs the no-op instead.
	for _, flight := range flights {
		_, err, _ := svc.diskUsageFlight.Do(flight, func() (any, error) { return nil, nil })
		require.NoError(t, err)
	}
	assert.Equal(t, int32(2), usageCalls.Load(), "requests queued behind a fetch share the next one")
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

func TestCountImageUsage_NoImages(t *testing.T) {
	counts := CountImageUsage(nil, []mobyContainer.Summary{{ImageID: "sha256:image-a"}}, time.Now())

	assert.Equal(t, types.ImageUsageCounts{}, counts)
}

func newDockerClientServiceForTest(t *testing.T, host string) *DockerClientService {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, gdb.AutoMigrate(&settingsInternal.SettingVariable{}))
	db := &database.DB{DB: gdb}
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
