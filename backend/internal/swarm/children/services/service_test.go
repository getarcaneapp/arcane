package services

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/containerd/errdefs"
	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	mobySwarm "github.com/moby/moby/api/types/swarm"
	mobySystem "github.com/moby/moby/api/types/system"
	mobyClient "github.com/moby/moby/client"

	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/jsonx"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/types/v3"
)

func newSwarmTestDockerClient(t *testing.T, server *httptest.Server) *mobyClient.Client {
	t.Helper()
	cli, err := mobyClient.New(
		mobyClient.WithHost(server.URL),
		mobyClient.WithAPIVersion("1.41"),
		mobyClient.WithHTTPClient(server.Client()),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = cli.Close() })
	return cli
}

func TestService_GetService_EncodesSpecLikeDockerAPI(t *testing.T) {
	tests := []struct {
		name     string
		modeJSON string
	}{
		{name: "global", modeJSON: `{"Global":{}}`},
		{name: "global job", modeJSON: `{"GlobalJob":{}}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec := fmt.Sprintf(`{
				"Name": "service-1",
				"Labels": {},
				"Mode": %s,
				"TaskTemplate": {
					"ContainerSpec": {
						"Image": "busybox:stable",
						"StopGracePeriod": 11000000000,
						"Healthcheck": {
							"Test": ["CMD", "true"],
							"Interval": 12000000000,
							"Timeout": 13000000000,
							"StartPeriod": 14000000000,
							"StartInterval": 15000000000
						},
						"Configs": [{"ConfigID": "config-1", "ConfigName": "cred", "Runtime": {}}]
					},
					"RestartPolicy": {"Condition": "on-failure", "Delay": 16000000000, "Window": 17000000000},
					"ForceUpdate": 0
				},
				"UpdateConfig": {"Parallelism": 1, "Delay": 18000000000, "FailureAction": "pause", "Monitor": 19000000000, "MaxFailureRatio": 0, "Order": "stop-first"},
				"RollbackConfig": {"Parallelism": 1, "Delay": 20000000000, "FailureAction": "pause", "Monitor": 21000000000, "MaxFailureRatio": 0, "Order": "stop-first"}
			}`, tt.modeJSON)

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")

				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/v1.41/services/service-1":
					_, _ = fmt.Fprintf(w, `{"ID":"service-1","Version":{"Index":7},"Spec":%s}`, spec)
				default:
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(server.Close)

			dockerService := newSettingsDockerService(t, newSwarmTestDockerClient(t, server))
			svc := NewService(ServiceParams{
				DockerService: dockerService,
				EnsureManager: func(context.Context) error { return nil },
			})

			inspect, err := svc.GetService(t.Context(), "service-1")
			require.NoError(t, err)

			var body bytes.Buffer
			require.NoError(t, jsonx.HumaFormat.Marshal(&body, inspect))
			var encoded struct {
				Spec jsontext.Value `json:"spec"`
			}
			require.NoError(t, json.Unmarshal(body.Bytes(), &encoded))
			require.JSONEq(t, spec, string(encoded.Spec))
		})
	}
}

func TestService_UpdateService_DecodesDurationNanoSpec(t *testing.T) {
	ctx := t.Context()
	var updatedSpec mobySwarm.ServiceSpec

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1.41/services/service-1/update":
			if !assert.Equal(t, "12", r.URL.Query().Get("version")) {
				return
			}
			if !assert.NoError(t, json.UnmarshalRead(r.Body, &updatedSpec, jsonx.DurationNano)) {
				return
			}
			if !assert.NoError(t, json.MarshalWrite(w, map[string]any{"Warnings": []string{"updated"}})) {
				return
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	dockerService := newSettingsDockerService(t, newSwarmTestDockerClient(t, server))
	svc := NewService(ServiceParams{
		DockerService: dockerService,
		EnsureManager: func(context.Context) error { return nil },
	})

	resp, err := svc.UpdateService(ctx, "service-1", types.SwarmServiceUpdateRequest{
		Version: 12,
		Spec: jsontext.Value(`{
			"Name": "the-service",
			"TaskTemplate": {
				"ContainerSpec": {
					"Image": "nginx:1.27",
					"StopGracePeriod": 10000000000
				},
				"RestartPolicy": {
					"Condition": "any",
					"Delay": 5000000000
				}
			},
			"Mode": {
				"Replicated": {
					"Replicas": 2
				}
			},
			"UpdateConfig": {
				"Parallelism": 1,
				"Delay": 10000000000,
				"Monitor": 5000000000
			}
		}`),
	})
	require.NoError(t, err)
	require.Equal(t, []string{"updated"}, resp.Warnings)
	require.Equal(t, "the-service", updatedSpec.Name)
	require.NotNil(t, updatedSpec.TaskTemplate.ContainerSpec)
	require.Equal(t, "nginx:1.27", updatedSpec.TaskTemplate.ContainerSpec.Image)
	require.NotNil(t, updatedSpec.TaskTemplate.ContainerSpec.StopGracePeriod)
	require.Equal(t, 10*time.Second, *updatedSpec.TaskTemplate.ContainerSpec.StopGracePeriod)
	require.NotNil(t, updatedSpec.TaskTemplate.RestartPolicy)
	require.NotNil(t, updatedSpec.TaskTemplate.RestartPolicy.Delay)
	require.Equal(t, 5*time.Second, *updatedSpec.TaskTemplate.RestartPolicy.Delay)
	require.NotNil(t, updatedSpec.UpdateConfig)
	require.Equal(t, 10*time.Second, updatedSpec.UpdateConfig.Delay)
	require.Equal(t, 5*time.Second, updatedSpec.UpdateConfig.Monitor)
}

func TestService_ScaleService_HandlesServiceModes(t *testing.T) {
	ctx := t.Context()
	replicas := uint64(5)
	maxConcurrent := uint64(2)

	tests := []struct {
		assertMode func(*testing.T, mobySwarm.ServiceMode)
		name       string
		modeJSON   string
		wantErr    bool
	}{
		{
			name:     "replicated",
			modeJSON: `{"Replicated":{}}`,
			assertMode: func(t *testing.T, mode mobySwarm.ServiceMode) {
				t.Helper()
				require.NotNil(t, mode.Replicated)
				require.NotNil(t, mode.Replicated.Replicas)
				require.Equal(t, replicas, *mode.Replicated.Replicas)
				require.Nil(t, mode.ReplicatedJob)
			},
		},
		{
			name:     "replicated job",
			modeJSON: `{"ReplicatedJob":{"MaxConcurrent":2}}`,
			assertMode: func(t *testing.T, mode mobySwarm.ServiceMode) {
				t.Helper()
				require.Nil(t, mode.Replicated)
				require.NotNil(t, mode.ReplicatedJob)
				require.NotNil(t, mode.ReplicatedJob.TotalCompletions)
				require.Equal(t, replicas, *mode.ReplicatedJob.TotalCompletions)
				require.NotNil(t, mode.ReplicatedJob.MaxConcurrent)
				require.Equal(t, maxConcurrent, *mode.ReplicatedJob.MaxConcurrent)
			},
		},
		{
			name:     "global",
			modeJSON: `{"Global":{}}`,
			wantErr:  true,
		},
		{
			name:     "global job",
			modeJSON: `{"GlobalJob":{}}`,
			wantErr:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			updateCalls := 0
			var updatedSpec mobySwarm.ServiceSpec

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")

				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/v1.41/info":
					if !assert.NoError(t, json.MarshalWrite(w, mobySystem.Info{
						Swarm: mobySwarm.Info{
							LocalNodeState:   mobySwarm.LocalNodeStateActive,
							ControlAvailable: true,
						},
					})) {
						return
					}
				case r.Method == http.MethodGet && r.URL.Path == "/v1.41/services/service-1":
					_, _ = fmt.Fprintf(w, `{"ID":"service-1","Version":{"Index":7},"Spec":{"Name":"service-1","Mode":%s}}`, tt.modeJSON)
				case r.Method == http.MethodPost && r.URL.Path == "/v1.41/services/service-1/update":
					updateCalls++
					if !assert.Equal(t, "7", r.URL.Query().Get("version")) {
						return
					}
					if !assert.NoError(t, json.UnmarshalRead(r.Body, &updatedSpec, jsonx.DurationNano)) {
						return
					}
					if !assert.NoError(t, json.MarshalWrite(w, map[string]any{"Warnings": []string{"updated"}})) {
						return
					}
				default:
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(server.Close)

			dockerService := newSettingsDockerService(t, newSwarmTestDockerClient(t, server))
			svc := NewService(ServiceParams{
				DockerService: dockerService,
				EnsureManager: func(context.Context) error { return nil },
			})

			resp, err := svc.ScaleService(ctx, "service-1", replicas)
			if tt.wantErr {
				require.Error(t, err)
				require.True(t, errdefs.IsInvalidArgument(err), "expected invalid argument, got %v", err)
				require.Equal(t, 0, updateCalls)
				return
			}

			require.NoError(t, err)
			require.NotNil(t, resp)
			require.Equal(t, []string{"updated"}, resp.Warnings)
			require.Equal(t, 1, updateCalls)
			tt.assertMode(t, updatedSpec.Mode)
		})
	}
}

func servicesScopeContext(t *testing.T, target string, bodies map[string]any) context.Context {
	t.Helper()
	return httpx.WithEnvironmentScope(t.Context(), &httpx.EnvironmentScope{
		IDs:     []string{"a", "b", "c"},
		Request: httptest.NewRequest(http.MethodGet, target, http.NoBody),
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, ok := bodies[strings.Split(strings.TrimPrefix(r.URL.Path, "/api/agents/"), "/")[0]]
			if !ok {
				w.WriteHeader(http.StatusBadGateway)
				_, _ = w.Write([]byte(`{"detail":"environment offline"}`))
				return
			}
			_ = json.MarshalWrite(w, body)
		}),
		Resolve: func(_ context.Context, id string) (types.EnvironmentRef, error) {
			return types.EnvironmentRef{ID: id, Name: "Env " + id}, nil
		},
	})
}

func TestAggregateMergesEnvironments(t *testing.T) {
	ctx := servicesScopeContext(t, "/api/agents/a,b,c/swarm/services", map[string]any{
		"a": types.Paginated[types.SwarmServiceSummary]{
			Success: true,
			Data:    []types.SwarmServiceSummary{{ID: "s1", Name: "web"}},
		},
		"b": types.Paginated[types.SwarmServiceSummary]{
			Success: true,
			Data:    []types.SwarmServiceSummary{{ID: "s2", Name: "api"}},
		},
	})

	body, err := handlerutil.AggregatePaginated(ctx, servicePagination, pagination.QueryParams{Params: pagination.Params{Limit: 20}})
	require.NoError(t, err)

	require.Len(t, body.Data, 2)
	require.ElementsMatch(t, []string{"Env a", "Env b"}, []string{body.Data[0].Environment().Name, body.Data[1].Environment().Name})
	require.EqualValues(t, 2, body.Pagination.TotalItems)
	require.Len(t, body.FailedEnvironments, 1)
	require.Equal(t, "c", body.FailedEnvironments[0].Environment.ID)
}

func newSettingsDockerService(t *testing.T, dockerClient *mobyClient.Client) *dockerInternal.DockerClientService {
	t.Helper()

	gormDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, gormDB.AutoMigrate(&settingsInternal.SettingVariable{}))
	db := &database.DB{DB: gormDB}
	settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    t.Context(),
		DB:     db,
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, settingsService.Stop(context.WithoutCancel(t.Context()))) })
	return dockerInternal.NewDockerClientService(t.Context(), db, settingsService, dockerInternal.ClientServiceOptions{}).WithClient(dockerClient)
}
