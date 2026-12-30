package container

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyMount "github.com/moby/moby/api/types/mount"
	mobyNetwork "github.com/moby/moby/api/types/network"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/docker/compat"
	"kit.getarcane.app/updater/labels"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	imageInternal "getarcane.dev/arcane/v3/internal/image"
	imageupdateInternal "getarcane.dev/arcane/v3/internal/imageupdate"
	kvInternal "getarcane.dev/arcane/v3/internal/kv"
	"getarcane.dev/arcane/v3/internal/middleware"
	podmanInternal "getarcane.dev/arcane/v3/internal/podman"
	projectInternal "getarcane.dev/arcane/v3/internal/project"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/imageref"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/arcane/v3/pkg/podman"
	"getarcane.dev/types/v3"
)

type (
	swarmTaskTransport struct {
		inspections atomic.Int32
	}

	quadletTestSystemd struct {
		calls []string
		mu    sync.Mutex
	}
)

var dockerAPIVersionPrefix = regexp.MustCompile(`^/v\d+\.\d+`)

func TestPaginateContainerProjectGroupsKeepsProjectWhole(t *testing.T) {
	items := []types.ContainerSummary{
		newGroupedContainerSummary("other-1", "other-1"),
		newGroupedContainerSummary("other-2", "other-2"),
		newGroupedContainerSummary("other-3", "other-3"),
		newGroupedContainerSummary("other-4", "other-4"),
		newGroupedContainerSummary("other-5", "other-5"),
		newGroupedContainerSummary("other-6", "other-6"),
		newGroupedContainerSummary("other-7", "other-7"),
		newGroupedContainerSummary("other-8", "other-8"),
		newGroupedContainerSummary("other-9", "other-9"),
		newGroupedContainerSummary("other-10", "other-10"),
		newGroupedContainerSummary("other-11", "other-11"),
		newGroupedContainerSummary("other-12", "other-12"),
		newGroupedContainerSummary("other-13", "other-13"),
		newGroupedContainerSummary("other-14", "other-14"),
		newGroupedContainerSummary("other-15", "other-15"),
		newGroupedContainerSummary("other-16", "other-16"),
		newGroupedContainerSummary("other-17", "other-17"),
		newGroupedContainerSummary("other-18", "other-18"),
		newGroupedContainerSummary("immich-server", "immich"),
		newGroupedContainerSummary("immich-ml", "immich"),
		newGroupedContainerSummary("immich-redis", "immich"),
		newGroupedContainerSummary("immich-postgres", "immich"),
	}

	groupedItems, resp := paginateContainerProjectGroups(
		pagination.FilterResult[types.ContainerSummary]{Items: items, TotalCount: int64(len(items)), TotalAvailable: int64(len(items))},
		pagination.QueryParams{Start: 0, Limit: 20},
	)

	require.Len(t, groupedItems, 19)
	require.Equal(t, int64(1), resp.TotalPages)
	require.Equal(t, 1, resp.CurrentPage)
	require.Equal(t, 20, resp.ItemsPerPage)
	require.Equal(t, int64(22), resp.TotalItems)

	projectCounts := make(map[string]int)
	for _, group := range groupedItems {
		projectCounts[group.GroupName] += len(group.Items)
	}

	require.Equal(t, 4, projectCounts["immich"])
	require.Equal(t, 1, projectCounts["other-1"])
	require.Equal(t, 1, projectCounts["other-18"])
}

func TestPaginateContainerProjectGroupsSelectsRequestedPage(t *testing.T) {
	// With Limit=4 the groups partition into three pages:
	// page 1: proj-a (4), page 2: proj-b (3) + solo-1 (1), page 3: proj-c (2) + solo-2 (1).
	items := []types.ContainerSummary{
		newGroupedContainerSummary("a-1", "proj-a"),
		newGroupedContainerSummary("a-2", "proj-a"),
		newGroupedContainerSummary("a-3", "proj-a"),
		newGroupedContainerSummary("a-4", "proj-a"),
		newGroupedContainerSummary("b-1", "proj-b"),
		newGroupedContainerSummary("b-2", "proj-b"),
		newGroupedContainerSummary("b-3", "proj-b"),
		newGroupedContainerSummary("solo-1", "solo-1"),
		newGroupedContainerSummary("c-1", "proj-c"),
		newGroupedContainerSummary("c-2", "proj-c"),
		newGroupedContainerSummary("solo-2", "solo-2"),
	}
	result := pagination.FilterResult[types.ContainerSummary]{Items: items, TotalCount: int64(len(items)), TotalAvailable: int64(len(items))}

	pageGroups, resp := paginateContainerProjectGroups(result, pagination.QueryParams{Start: 4, Limit: 4})

	require.Equal(t, []string{"proj-b", "solo-1"}, groupNamesOf(pageGroups))
	require.Equal(t, 2, resp.CurrentPage)
	require.Equal(t, int64(3), resp.TotalPages)
	require.Equal(t, int64(11), resp.TotalItems)

	pageGroups, resp = paginateContainerProjectGroups(result, pagination.QueryParams{Start: 400, Limit: 4})

	require.Equal(t, []string{"proj-c", "solo-2"}, groupNamesOf(pageGroups))
	require.Equal(t, 3, resp.CurrentPage)
	require.Equal(t, int64(3), resp.TotalPages)
}

func groupNamesOf(groups []types.ContainerSummaryGroup) []string {
	names := make([]string, 0, len(groups))
	for _, group := range groups {
		names = append(names, group.GroupName)
	}
	return names
}

func TestBuildContainerFilterAccessors_FiltersByStatus(t *testing.T) {
	items := []types.ContainerSummary{
		{ID: "running", State: "running", Status: "Up 2 hours (healthy)"},
		{ID: "sick", State: "running", Status: "Up 5 minutes (unhealthy)"},
		{ID: "exited", State: "exited", Status: "Exited (0) 1 hour ago"},
		{ID: "paused", State: "paused", Status: "Up 1 hour (Paused)"},
		{ID: "created", State: "created", Status: "Created"},
	}
	paginationConfig := pagination.Config[types.ContainerSummary]{FilterAccessors: (&ContainerService{}).buildContainerPaginationConfig().FilterAccessors}

	tests := []struct {
		name   string
		filter string
		want   []string
	}{
		{name: "running", filter: "running", want: []string{"running", "sick"}},
		{name: "exited", filter: "exited", want: []string{"exited"}},
		{name: "stopped", filter: "stopped", want: []string{"exited", "paused", "created"}},
		{name: "unhealthy", filter: "unhealthy", want: []string{"sick"}},
		{name: "alternatives", filter: "paused,created", want: []string{"paused", "created"}},
		{name: "dead", filter: "dead", want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := paginationConfig.SearchOrderAndPaginate(items, pagination.QueryParams{Filters: map[string]string{"status": tt.filter}})
			var got []string
			for _, item := range result.Items {
				got = append(got, item.ID)
			}
			require.Equal(t, tt.want, got)
		})
	}
}

func TestBuildCleanNetworkingConfigPreservesEndpointSettings(t *testing.T) {
	containerInspect := mobyContainer.InspectResponse{
		NetworkSettings: &mobyContainer.NetworkSettings{
			Networks: map[string]*mobyNetwork.EndpointSettings{
				"bridge": {
					Aliases:    []string{"svc"},
					IPAddress:  netip.MustParseAddr("172.17.0.2"),
					IPAMConfig: &mobyNetwork.EndpointIPAMConfig{IPv4Address: netip.MustParseAddr("172.17.0.5")},
				},
			},
		},
	}

	out := buildCleanNetworkingConfig(containerInspect, "1.44")
	require.NotNil(t, out)
	require.Contains(t, out.EndpointsConfig, "bridge")
	require.Equal(t, []string{"svc"}, out.EndpointsConfig["bridge"].Aliases)
	require.Equal(t, netip.MustParseAddr("172.17.0.2"), out.EndpointsConfig["bridge"].IPAddress)
	require.Equal(t, netip.MustParseAddr("172.17.0.5"), out.EndpointsConfig["bridge"].IPAMConfig.IPv4Address)
}

func newGroupedContainerSummary(name, localProject string) types.ContainerSummary {
	containerLabels := map[string]string{}
	containerLabels["com.docker.compose.project"] = cmp.Or(localProject, containerLabels["com.docker.compose.project"])

	return types.ContainerSummary{
		ID:     name,
		Names:  []string{name},
		Labels: containerLabels,
		State:  "running",
	}
}

func dockerTestPath(path string) string {
	return dockerAPIVersionPrefix.ReplaceAllString(path, "")
}

func newTestDockerClient(t *testing.T, server *httptest.Server) *mobyClient.Client {
	t.Helper()

	httpClient := server.Client()
	cli, err := mobyClient.New(
		mobyClient.WithHost("tcp://"+strings.TrimPrefix(server.URL, "http://")),
		mobyClient.WithAPIVersion("1.41"),
		mobyClient.WithHTTPClient(httpClient),
	)
	require.NoError(t, err)

	t.Cleanup(func() {
		_ = cli.Close()
	})

	return cli
}

func setupProjectTestDB(t *testing.T) *database.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&projectInternal.Project{}, &settingsInternal.SettingVariable{}, &imageupdateInternal.ImageUpdateRecord{}, &eventInternal.Event{}, &kvInternal.KVEntry{}))
	return &database.DB{DB: db}
}

func TestApplyEditPreservesUnmanagedSettings(t *testing.T) {
	cfg := mobyContainer.Config{
		Image:        "nginx:1.25",
		Env:          []string{"OLD=1"},
		StopSignal:   "SIGQUIT",
		ExposedPorts: mobyNetwork.PortSet{mobyNetwork.MustParsePort("80/tcp"): {}, mobyNetwork.MustParsePort("9000/tcp"): {}},
	}
	hc := mobyContainer.HostConfig{
		Binds:        []string{"/data:/data"},
		PortBindings: mobyNetwork.PortMap{mobyNetwork.MustParsePort("80/tcp"): {{HostPort: "8080"}}},
		Sysctls:      map[string]string{"net.core.somaxconn": "1024"},
		LogConfig:    mobyContainer.LogConfig{Type: "json-file", Config: map[string]string{"max-size": "5m"}},

		Ulimits: []*mobyContainer.Ulimit{{Name: "nofile", Soft: 1024, Hard: 2048}},
	}

	env := []string{"NEW=1"}
	req := types.ContainerEdit{Environment: &env}

	cfg, err := applyEditToContainerConfig(cfg, hc.PortBindings, req)
	require.NoError(t, err)
	require.NoError(t, applyEditToHostConfig(&hc, req))

	require.Equal(t, []string{"NEW=1"}, cfg.Env)
	require.Equal(t, "SIGQUIT", cfg.StopSignal)
	require.Equal(t, map[string]string{"net.core.somaxconn": "1024"}, hc.Sysctls)
	require.Equal(t, "json-file", hc.LogConfig.Type)
	require.Len(t, hc.Ulimits, 1)
	require.Equal(t, []string{"/data:/data"}, hc.Binds)
	require.Contains(t, cfg.ExposedPorts, mobyNetwork.MustParsePort("80/tcp"))
}

func TestMergeEditMountsAppliesSourceChange(t *testing.T) {
	existing := []mobyMount.Mount{
		{
			Type:          mobyMount.TypeVolume,
			Source:        "old-volume",
			Target:        "/data",
			VolumeOptions: &mobyMount.VolumeOptions{NoCopy: true, Labels: map[string]string{"keep": "me"}},
		},
		{
			Type:        mobyMount.TypeBind,
			Source:      "/old/path",
			Target:      "/config",
			BindOptions: &mobyMount.BindOptions{Propagation: mobyMount.PropagationRPrivate},
		},
	}

	// Same type and target but a different source must honor the new source
	// while retaining the original driver options.
	requested := []types.ContainerMountCreate{
		{Type: "volume", Source: "new-volume", Target: "/data"},
		{Type: "bind", Source: "/new/path", Target: "/config", ReadOnly: true},
	}

	out := mergeEditMounts(existing, requested)
	require.Len(t, out, 2)
	require.Equal(t, "new-volume", out[0].Source)
	require.NotNil(t, out[0].VolumeOptions)
	require.Equal(t, map[string]string{"keep": "me"}, out[0].VolumeOptions.Labels)
	require.Equal(t, "/new/path", out[1].Source)
	require.True(t, out[1].ReadOnly)
	require.NotNil(t, out[1].BindOptions)
	require.Equal(t, mobyMount.PropagationRPrivate, out[1].BindOptions.Propagation)
}

func TestApplyEditRecomputesExposedPorts(t *testing.T) {
	cfg := mobyContainer.Config{
		ExposedPorts: mobyNetwork.PortSet{
			mobyNetwork.MustParsePort("80/tcp"):   {},
			mobyNetwork.MustParsePort("9000/tcp"): {},
		},
	}
	hc := mobyContainer.HostConfig{
		PortBindings: mobyNetwork.PortMap{mobyNetwork.MustParsePort("80/tcp"): {{HostPort: "8080"}}},
	}

	newBindings := map[string][]types.ContainerPortBindingCreate{"443/tcp": {{HostPort: "8443"}}}
	req := types.ContainerEdit{HostConfig: &types.ContainerHostConfigEdit{PortBindings: &newBindings}}

	cfg, err := applyEditToContainerConfig(cfg, hc.PortBindings, req)
	require.NoError(t, err)
	require.NoError(t, applyEditToHostConfig(&hc, req))

	// new binding key + previously-exposed-but-unbound port survive; the old bound port is gone
	require.Contains(t, cfg.ExposedPorts, mobyNetwork.MustParsePort("443/tcp"))
	require.Contains(t, cfg.ExposedPorts, mobyNetwork.MustParsePort("9000/tcp"))
	require.NotContains(t, cfg.ExposedPorts, mobyNetwork.MustParsePort("80/tcp"))
	require.Contains(t, hc.PortBindings, mobyNetwork.MustParsePort("443/tcp"))
}

func TestBuildEditNetworkingConfig(t *testing.T) {
	containerInspect := mobyContainer.InspectResponse{
		HostConfig: &mobyContainer.HostConfig{NetworkMode: "my-net"},
		NetworkSettings: &mobyContainer.NetworkSettings{
			Networks: map[string]*mobyNetwork.EndpointSettings{
				"my-net": {Aliases: []string{"svc"}, DNSNames: []string{"svc"}},
			},
		},
	}

	// nil request preserves existing attachments
	out, err := buildEditNetworkingConfig(containerInspect, nil, "1.44")
	require.NoError(t, err)
	require.NotNil(t, out)
	require.Contains(t, out.EndpointsConfig, "my-net")

	req := &types.ContainerNetworkingConfigCreate{
		EndpointsConfig: map[string]types.ContainerEndpointSettingsCreate{
			"my-net":    {Aliases: []string{"renamed"}, IPv4Address: "10.5.0.9"},
			"other-net": {},
		},
	}
	out, err = buildEditNetworkingConfig(containerInspect, req, "1.44")
	require.NoError(t, err)
	require.Len(t, out.EndpointsConfig, 2)
	require.Equal(t, []string{"renamed"}, out.EndpointsConfig["my-net"].Aliases)
	require.Equal(t, netip.MustParseAddr("10.5.0.9"), out.EndpointsConfig["my-net"].IPAMConfig.IPv4Address)
	require.Equal(t, []string{"svc"}, out.EndpointsConfig["my-net"].DNSNames)

	// host network mode: endpoint edits are skipped entirely
	hostModeInspect := mobyContainer.InspectResponse{HostConfig: &mobyContainer.HostConfig{NetworkMode: "host"}}
	out, err = buildEditNetworkingConfig(hostModeInspect, req, "1.44")
	require.NoError(t, err)
	require.Nil(t, out)
}

func TestRetainedVolumeMountPoints(t *testing.T) {
	original := mobyContainer.HostConfig{
		Binds: []string{"/cache", "removed:/removed", "kept:/kept"},
		Mounts: []mobyMount.Mount{
			{Type: mobyMount.TypeVolume, Target: "/anon-mount"},
		},
	}
	updated := mobyContainer.HostConfig{
		Binds: []string{"/cache", "kept:/kept", "renamed:/image-volume"},
		Mounts: []mobyMount.Mount{
			{Type: mobyMount.TypeVolume, Target: "/anon-mount"},
		},
	}
	mountPoints := []mobyContainer.MountPoint{
		{Type: mobyMount.TypeVolume, Name: "anon-cache", Destination: "/cache"},
		{Type: mobyMount.TypeVolume, Name: "removed", Destination: "/removed"},
		{Type: mobyMount.TypeVolume, Name: "kept", Destination: "/kept"},
		{Type: mobyMount.TypeVolume, Name: "anon-mount", Destination: "/anon-mount"},
		{Type: mobyMount.TypeVolume, Name: "image-data", Destination: "/data"},
		{Type: mobyMount.TypeVolume, Name: "image-other", Destination: "/image-volume"},
	}

	retained := retainedVolumeMountPoints("linux", original, updated, mountPoints)

	require.Len(t, retained, 3)
	require.Equal(t, []string{"anon-cache", "anon-mount", "image-data"}, []string{retained[0].Name, retained[1].Name, retained[2].Name})

	winRetained := retainedVolumeMountPoints("windows",
		mobyContainer.HostConfig{Binds: []string{`C:\cache`, `removed:C:\removed`, `kept:C:\kept`}},
		mobyContainer.HostConfig{Binds: []string{`C:/cache`, `kept:C:\kept`}},
		[]mobyContainer.MountPoint{
			{Type: mobyMount.TypeVolume, Name: "anon-cache", Destination: `c:\cache`},
			{Type: mobyMount.TypeVolume, Name: "removed", Destination: `c:\removed`},
			{Type: mobyMount.TypeVolume, Name: "kept", Destination: `c:\kept`},
			{Type: mobyMount.TypeVolume, Name: "image-data", Destination: `c:\data`},
		},
	)
	require.Len(t, winRetained, 2)
	require.Equal(t, []string{"anon-cache", "image-data"}, []string{winRetained[0].Name, winRetained[1].Name})
}

func TestContainerServiceStartExecWindowsShell(t *testing.T) {
	db := setupProjectTestDB(t)

	for _, tt := range []struct {
		name string
		want []string
		opts ExecOptions
	}{
		{name: "auto shell", opts: ExecOptions{Shell: AutoShell}, want: []string{"cmd.exe"}},
		{name: "unix shell falls back", opts: ExecOptions{Shell: "/bin/sh"}, want: []string{"cmd.exe"}},
		{name: "explicit shell kept", opts: ExecOptions{Shell: "powershell.exe"}, want: []string{"powershell.exe"}},
		{name: "command wins over shell", opts: ExecOptions{Shell: AutoShell, Command: []string{"ipconfig", "/all"}}, want: []string{"ipconfig", "/all"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var decodeErr error
			var got struct{ Cmd []string }
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.Method == http.MethodGet {
					_, _ = io.WriteString(w, `{"Id":"c1","Platform":"windows","State":{"Running":true},"Config":{},"HostConfig":{},"NetworkSettings":{}}`)
					return
				}
				if strings.HasSuffix(r.URL.Path, "/exec/exec-1/start") {
					w.Header().Set("Connection", "Upgrade")
					w.Header().Set("Upgrade", "tcp")
					w.WriteHeader(http.StatusSwitchingProtocols)
					return
				}
				decodeErr = json.UnmarshalRead(r.Body, &got)
				w.WriteHeader(http.StatusCreated)
				_, _ = io.WriteString(w, `{"Id":"exec-1"}`)
			}))
			t.Cleanup(server.Close)

			svc := NewContainerService(ContainerServiceParams{
				EventService:  eventInternal.NewEventService(db, &config.Config{}, nil),
				DockerService: newSettingsDockerService(t, newTestDockerClient(t, server)),
			})

			session, err := svc.StartExec(t.Context(), "c1", tt.opts)
			require.NoError(t, err)
			t.Cleanup(session.hijackedResp.Close)
			require.NoError(t, decodeErr)
			require.Equal(t, tt.want, got.Cmd)
		})
	}
}

func TestRecreateContainerDaemonCorrelation(t *testing.T) {
	tests := []struct {
		hostConfig mobyContainer.HostConfig
		name       string
		version    string
		wantUserns mobyContainer.UsernsMode
	}{
		{
			name:    "docker",
			version: `{}`,
		},
		{
			name:       "podman restores keep-id",
			version:    `{"Platform":{"Name":"Podman Engine"}}`,
			hostConfig: mobyContainer.HostConfig{UsernsMode: "private"},
			wantUserns: "keep-id:uid=1000,gid=1000",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := setupProjectTestDB(t)
			events := eventInternal.NewEventService(db, &config.Config{}, nil)
			observed := make(chan string, 8)
			var createdUserns mobyContainer.UsernsMode
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				path := dockerTestPath(r.URL.Path)
				switch {
				case r.URL.Path == "/v4.0.0/libpod/containers/old-id/json":
					_, _ = w.Write([]byte(`{"HostConfig":{"IDMappings":{"UidMap":["0:1:1000","1000:0:1"],"GidMap":["0:1:1000","1000:0:1"]}}}`))
					return
				case path == "/version":
					_, _ = w.Write([]byte(tt.version))
					return
				case path == "/info":
					_, _ = w.Write([]byte(`{"CgroupVersion":"2"}`))
					return
				}
				id, name := "old-id", "web"
				if path == "/containers/create" {
					id = ""
				}
				if path == "/containers/new-id/start" {
					id = "new-id"
				}
				if !events.ShouldSuppressDaemonEvent("container", id, name, "") {
					t.Errorf("missing correlation before Docker mutation %s", path)
				}
				if events.ShouldSuppressDaemonEvent("container", "unrelated", "other", "") {
					t.Errorf("unrelated container suppressed during %s", path)
				}
				observed <- path
				if path == "/containers/create" {
					var body struct {
						HostConfig mobyContainer.HostConfig
					}
					if err := json.UnmarshalRead(r.Body, &body); err != nil {
						t.Errorf("decode container creation request: %v", err)
					}
					createdUserns = body.HostConfig.UsernsMode
					w.WriteHeader(http.StatusCreated)
					if err := json.MarshalWrite(w, map[string]any{"Id": "new-id", "Warnings": []string{}}); err != nil {
						t.Errorf("encode container creation response: %v", err)
					}
					return
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			t.Cleanup(server.Close)
			dockerClient, err := mobyClient.New(
				mobyClient.WithHost("tcp://"+server.Listener.Addr().String()),
				mobyClient.WithAPIVersion("1.41"),
			)
			require.NoError(t, err)
			t.Cleanup(func() {
				_ = dockerClient.Close()
			})
			kvService := kvInternal.NewKVService(db)
			svc := NewContainerService(ContainerServiceParams{
				EventService:  events,
				DockerService: newSettingsDockerService(t, dockerClient),
				KVService:     kvService,
			})
			info := mobyContainer.InspectResponse{
				ID:         "old-id",
				Name:       "/web",
				State:      &mobyContainer.State{Running: true},
				Config:     &mobyContainer.Config{Image: "app:latest"},
				HostConfig: &tt.hostConfig,
			}
			id, err := svc.recreateContainer(
				t.Context(),
				info,
				"redeploy",
				"web",
				info.Config,
				info.HostConfig,
				nil,
				"1.41",
				eventInternal.EventTypeContainerDeploy,
				types.SystemUser,
			)
			require.NoError(t, err)
			require.Equal(t, "new-id", id)
			require.Equal(t, tt.wantUserns, createdUserns)
			require.Len(t, observed, 5)
			require.Equal(
				t,
				[]string{
					"/containers/old-id/rename",
					"/containers/old-id/stop",
					"/containers/create",
					"/containers/new-id/start",
					"/containers/old-id",
				},
				[]string{
					<-observed,
					<-observed,
					<-observed,
					<-observed,
					<-observed,
				},
			)
			require.True(t, events.ShouldSuppressDaemonEvent("container", "old-id", "", ""))
			require.True(t, events.ShouldSuppressDaemonEvent("container", "new-id", "", ""))
			journals, err := kvService.ListByPrefix(t.Context(), redeployJournalKeyPrefix)
			require.NoError(t, err)
			require.Empty(t, journals)
		})
	}
}

func TestRecreateContainerRollsBackAfterRequestCancellation(t *testing.T) {
	db := setupProjectTestDB(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var mu sync.Mutex
	var observed []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := dockerTestPath(r.URL.Path)
		if path == "/version" || path == "/info" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("{}"))
			return
		}
		mu.Lock()
		observed = append(observed, r.Method+" "+path)
		mu.Unlock()
		switch path {
		case "/containers/create":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			if err := json.MarshalWrite(w, map[string]any{"Id": "new-id", "Warnings": []string{}}); err != nil {
				t.Errorf("encode container creation response: %v", err)
			}
		case "/containers/new-id/start":
			cancel()
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(server.Close)
	kvService := kvInternal.NewKVService(db)
	svc := NewContainerService(ContainerServiceParams{
		EventService:  eventInternal.NewEventService(db, &config.Config{}, nil),
		DockerService: newSettingsDockerService(t, newTestDockerClient(t, server)),
		KVService:     kvService,
	})
	info := mobyContainer.InspectResponse{
		ID:         "old-id",
		Name:       "/web",
		State:      &mobyContainer.State{Running: true},
		Config:     &mobyContainer.Config{Image: "app:latest"},
		HostConfig: &mobyContainer.HostConfig{},
	}

	_, err := svc.recreateContainer(ctx, info, "redeploy", "web", info.Config, info.HostConfig, nil, "1.41", eventInternal.EventTypeContainerDeploy, types.SystemUser)
	require.Error(t, err)
	require.ErrorIs(t, ctx.Err(), context.Canceled)

	mu.Lock()
	defer mu.Unlock()
	require.Equal(
		t,
		[]string{
			"POST /containers/old-id/rename",
			"POST /containers/old-id/stop",
			"POST /containers/create",
			"POST /containers/new-id/start",
			"DELETE /containers/new-id",
			"POST /containers/old-id/start",
			"POST /containers/old-id/rename",
		},
		observed,
	)
	journals, err := kvService.ListByPrefix(t.Context(), redeployJournalKeyPrefix)
	require.NoError(t, err)
	require.Empty(t, journals)
}

func TestRecoverInterruptedRedeploys(t *testing.T) {
	backupName := "web" + redeployBackupInfix + "1700000000"
	backup := mobyContainer.Summary{
		ID:    "backup-id",
		Names: []string{"/" + backupName},
		State: mobyContainer.StateExited,
	}
	journal := RedeployJournal{
		OriginalID:   "backup-id",
		OriginalName: "web",
		BackupName:   backupName,
		NewName:      "web",
	}
	tests := []struct {
		name         string
		journals     []RedeployJournal
		containers   []mobyContainer.Summary
		want         []string
		wantJournals int
	}{
		{
			name:     "replacement running removes backup",
			journals: []RedeployJournal{journal},
			containers: []mobyContainer.Summary{
				backup,
				{ID: "new-id", Names: []string{"/web"}, State: mobyContainer.StateRunning},
			},
			want: []string{"DELETE /containers/backup-id?force=1"},
		},
		{
			name:       "missing replacement restores original name",
			journals:   []RedeployJournal{journal},
			containers: []mobyContainer.Summary{backup},
			want:       []string{"POST /containers/backup-id/rename?name=web"},
		},
		{
			name:     "stopped replacement leaves both",
			journals: []RedeployJournal{journal},
			containers: []mobyContainer.Summary{
				backup,
				{ID: "new-id", Names: []string{"/web"}, State: mobyContainer.StateExited},
			},
			wantJournals: 1,
		},
		{
			name:     "backup with a different ID is skipped",
			journals: []RedeployJournal{journal},
			containers: []mobyContainer.Summary{
				{ID: "other-id", Names: []string{"/" + backupName}, State: mobyContainer.StateExited},
			},
		},
		{
			name:       "name-matching container without a journal is left alone",
			containers: []mobyContainer.Summary{backup},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kvService := kvInternal.NewKVService(setupProjectTestDB(t))
			for _, j := range tt.journals {
				payload, err := json.Marshal(j)
				require.NoError(t, err)
				require.NoError(t, kvService.Set(t.Context(), redeployJournalKeyPrefix+j.OriginalID, string(payload)))
			}
			var mu sync.Mutex
			var mutations []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path := dockerTestPath(r.URL.Path)
				if path == "/containers/json" {
					w.Header().Set("Content-Type", "application/json")
					if err := json.MarshalWrite(w, tt.containers); err != nil {
						t.Errorf("encode container list: %v", err)
					}
					return
				}
				mu.Lock()
				mutations = append(mutations, r.Method+" "+path+kit.Ternary(r.URL.RawQuery != "", "?"+r.URL.RawQuery, ""))
				mu.Unlock()
				w.WriteHeader(http.StatusNoContent)
			}))
			t.Cleanup(server.Close)
			svc := NewContainerService(ContainerServiceParams{
				DockerService: newSettingsDockerService(t, newTestDockerClient(t, server)),
				KVService:     kvService,
			})

			require.NoError(t, svc.RecoverInterruptedRedeploys(t.Context()))

			mu.Lock()
			defer mu.Unlock()
			require.Equal(t, tt.want, mutations)
			journals, err := kvService.ListByPrefix(t.Context(), redeployJournalKeyPrefix)
			require.NoError(t, err)
			require.Len(t, journals, tt.wantJournals)
		})
	}
}

func TestBuildSummariesUsesContainerTagPolicyUpdates(t *testing.T) {
	settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    t.Context(),
		DB:     setupProjectTestDB(t),
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	require.NoError(t, err)
	service := NewContainerService(ContainerServiceParams{
		SettingsService: settingsService,
	})
	strategyLabel := "com.getarcaneapp.arcane.updater.strategy"
	containers := []mobyContainer.Summary{
		{ID: "first", Image: "app:3.1.0", ImageID: "shared-image"},
		{ID: "second", Image: "app:3.1.0", ImageID: "shared-image", Labels: map[string]string{strategyLabel: "auto"}},
		{ID: "unchecked", Image: "app:3.1.0", ImageID: "shared-image", Labels: map[string]string{strategyLabel: "tag"}},
		{ID: "digest", Image: "app:3.1.0", ImageID: "shared-image", Labels: map[string]string{strategyLabel: "digest"}},
		{ID: "opted-out", Names: []string{"/opted-out"}, Image: "app:3.1.0", ImageID: "shared-image", Labels: map[string]string{"com.getarcaneapp.arcane.updater": "false"}},
		{ID: "unmonitored", Image: "app:3.1.0", ImageID: "shared-image", Labels: map[string]string{"com.getarcaneapp.arcane.update-check": "false"}},
	}
	// The lookup keys results by container ID; containers opted out of checks have no entry.
	updates := map[string]*types.ImageUpdateInfo{
		"first":     {HasUpdate: true, UpdateType: "digest"},
		"second":    {HasUpdate: true, UpdateType: "tag", LatestVersion: "4.0.0"},
		"digest":    {HasUpdate: true, UpdateType: "digest"},
		"opted-out": {HasUpdate: true, UpdateType: "digest"},
	}
	items := service.BuildSummaries(t.Context(), containers, updates, "", nil)
	require.Equal(t, "digest", items[0].UpdateStrategy, "an unlabeled container follows the digest")
	require.Equal(t, "tag", items[1].UpdateStrategy)
	require.Equal(t, "digest", items[3].UpdateStrategy)
	require.Equal(t, "digest", items[0].UpdateInfo.UpdateType)
	require.Equal(t, "4.0.0", items[1].UpdateInfo.LatestVersion)
	require.Nil(t, items[2].UpdateInfo)
	require.Equal(t, "digest", items[3].UpdateInfo.UpdateType)

	require.True(t, items[0].AutoUpdateEnabled, "containers without opt-out are eligible")
	require.False(t, items[4].AutoUpdateEnabled, "the updater label disables auto-update")
	require.Equal(t, "digest", items[4].UpdateInfo.UpdateType, "disabling automatic updates keeps check results visible")
	require.Nil(t, items[5].UpdateInfo, "a container without a lookup result reports no status")
	require.True(t, items[5].AutoUpdateEnabled, "the update-check label does not affect installation eligibility")
	encoded, err := json.Marshal(items[4])
	require.NoError(t, err)
	require.Contains(t, string(encoded), `"autoUpdateEnabled":false`, "false status must stay serialized")
}

func (s *swarmTaskTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	if dockerTestPath(r.URL.Path) == "/containers/json" {
		_, _ = w.WriteString("[]")
		return w.Result(), nil
	}
	s.inspections.Add(1)
	id := strings.TrimSuffix(strings.TrimPrefix(dockerTestPath(r.URL.Path), "/containers/"), "/json")
	project := "app"
	switch id {
	case "blocked-1", "blocked-2":
		<-r.Context().Done()
		return nil, r.Context().Err()
	case "missing":
		http.NotFound(w, r)
		return w.Result(), nil
	case "denied":
		project = "other"
	}
	_, _ = fmt.Fprintf(w, `{"Id":%q,"Config":{"Hostname":%q,"Labels":{"com.docker.swarm.service.id":"svc","com.docker.compose.project":%q}}}`, id, "host-"+id, project)
	return w.Result(), nil
}

func TestSwarmTaskHostnamesChecksAccessOncePerContainer(t *testing.T) {
	transport := &swarmTaskTransport{}
	client, err := mobyClient.New(mobyClient.WithAPIVersion("1.41"), mobyClient.WithHTTPClient(&http.Client{Transport: transport}))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, client.Close()) })
	db := setupProjectTestDB(t)
	require.NoError(t, db.Create(&projectInternal.Project{ID: "p1", Name: "app"}).Error)
	var queries atomic.Int32
	require.NoError(t, db.Callback().Row().Before("gorm:row").Register("count_projects", func(*gorm.DB) { queries.Add(1) }))
	svc := &ContainerService{db: db, dockerService: newSettingsDockerService(t, client)}
	ps := authz.NewPermissionSet()
	ps.AddResource("env", authz.ResourceTypeProject, "p1", authz.PermContainersRead)
	ctx := context.WithValue(t.Context(), middleware.ContextKeyUserPermissions, ps)

	hostnames, err := svc.GetSwarmTaskHostnames(ctx, "env", []string{"a", "b", "a"})
	require.NoError(t, err)
	require.Equal(t, map[string]string{"a": "host-a", "b": "host-b"}, hostnames)
	require.Equal(t, int32(2), transport.inspections.Load())
	require.Equal(t, int32(1), queries.Load())

	for _, id := range []string{"denied", "missing"} {
		result, lookupErr := svc.GetSwarmTaskHostnames(ctx, "env", []string{"a", id})
		statusErr, ok := errors.AsType[huma.StatusError](lookupErr)
		require.True(t, ok)
		require.Equal(t, http.StatusForbidden, statusErr.GetStatus())
		require.Nil(t, result)
	}

	partial, err := svc.GetSwarmTaskHostnames(t.Context(), "env", []string{"a", "missing"})
	require.NoError(t, err)
	require.Equal(t, map[string]string{"a": "host-a"}, partial)

	synctest.Test(t, func(t *testing.T) {
		ids := []string{"a", "blocked-1", "blocked-2"}
		start := time.Now()
		scoped, scopedErr := svc.GetSwarmTaskHostnames(ctx, "env", ids)
		require.Equal(t, 10*time.Second, time.Since(start))
		require.Error(t, scopedErr)
		require.Nil(t, scoped)

		start = time.Now()
		unrestricted, lookupErr := svc.GetSwarmTaskHostnames(t.Context(), "env", ids)
		require.Equal(t, 10*time.Second, time.Since(start))
		require.NoError(t, lookupErr)
		require.Equal(t, map[string]string{"a": "host-a"}, unrestricted)
	})
}

func TestContainerServiceGetContainerProcessesWindowsOmitsPsArgs(t *testing.T) {
	var gotArgs []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if dockerTestPath(r.URL.Path) == "/containers/container-1/json" {
			_, _ = io.WriteString(w, `{"Id":"container-1","Platform":"windows","State":{"Running":true},"Config":{},"HostConfig":{},"NetworkSettings":{}}`)
			return
		}
		gotArgs = append(gotArgs, r.URL.Query().Get("ps_args"))
		_, _ = io.WriteString(w, `{"Titles":["Name","PID"],"Processes":[["w3wp.exe","1234"]]}`)
	}))
	t.Cleanup(server.Close)
	settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    t.Context(),
		DB:     setupProjectTestDB(t),
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	require.NoError(t, err)
	svc := NewContainerService(ContainerServiceParams{
		DockerService:   newSettingsDockerService(t, newTestDockerClient(t, server)),
		SettingsService: settingsService,
	})

	processes, err := svc.GetContainerProcesses(t.Context(), "container-1")
	require.NoError(t, err)
	require.Equal(t, []string{""}, gotArgs)
	require.Equal(t, [][]string{{"w3wp.exe", "1234"}}, processes.Processes)
}

func TestContainerServiceGetContainerProcessesPodmanFallback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case dockerTestPath(r.URL.Path) == "/containers/container-1/json":
			_, _ = io.WriteString(w, `{"Id":"container-1","Platform":"linux","State":{"Running":true},"Config":{},"HostConfig":{},"NetworkSettings":{}}`)
		case dockerTestPath(r.URL.Path) == "/containers/container-1/top":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `{"message":"executing ps(1) in container: crun: executable file 'ps' not found in $PATH"}`)
		case r.URL.Path == "/v4.0.0/libpod/version":
			_, _ = io.WriteString(w, `{"Version":"6.2.0"}`)
		case r.URL.Path == "/v4.0.0/libpod/info":
			_, _ = io.WriteString(w, `{"host":{"security":{"rootless":true}}}`)
		case r.URL.Path == "/v4.0.0/libpod/containers/container-1/top":
			if r.Method != http.MethodGet || r.URL.Query().Get("stream") != "false" || r.URL.Query().Has("ps_args") {
				t.Errorf("unexpected Podman top request: %s %s", r.Method, r.URL)
			}
			_, _ = io.WriteString(w, `{"Titles":["USER","PID","COMMAND"],"Processes":[["1000","1","/app/server"]]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	svc := NewContainerService(ContainerServiceParams{
		DockerService: newSettingsDockerService(t, newTestDockerClient(t, server)),
		PodmanService: podmanInternal.NewService(podmanInternal.Config{
			Engine: func(context.Context) (compat.EngineCompatibilityInfo, error) {
				return compat.EngineCompatibilityInfo{Name: "podman"}, nil
			},
			ProbeTimeout: func() time.Duration { return time.Minute },
			Host:         func() (string, error) { return server.URL, nil },
			NewSystemd:   func(bool) podman.Systemd { return &quadletTestSystemd{} },
		}),
	})

	processes, err := svc.GetContainerProcesses(t.Context(), "container-1")
	require.NoError(t, err)
	require.Equal(t, []string{"USER", "PID", "COMMAND"}, processes.Titles)
	require.Equal(t, [][]string{{"1000", "1", "/app/server"}}, processes.Processes)
}

func newLogsTestService(t *testing.T, tty bool, logsBody []byte, gotQuery *url.Values) *ContainerService {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch dockerTestPath(r.URL.Path) {
		case "/containers/container-1/json":
			ttyJSON := kit.Ternary(tty, "true", "false")
			_, _ = io.WriteString(w, `{"Id":"0123456789abcdef0123456789abcdef","Config":{"Tty":`+ttyJSON+`}}`)
		case "/containers/container-1/logs":
			*gotQuery = r.URL.Query()
			_, _ = w.Write(logsBody)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	return NewContainerService(ContainerServiceParams{
		EventService:  eventInternal.NewEventService(setupProjectTestDB(t), &config.Config{}, nil),
		DockerService: newSettingsDockerService(t, newTestDockerClient(t, server)),
	})
}

func TestContainerServiceDownloadLogsDemultiplexesNonTTY(t *testing.T) {
	var frames bytes.Buffer
	longLine := strings.Repeat("x", 70*1024) + "\n"
	for _, frame := range []struct {
		payload string
		stream  byte
	}{
		{stream: 1, payload: "out one\n"},
		{stream: 2, payload: "err one\n"},
		{stream: 1, payload: "\n"},
		{stream: 1, payload: longLine},
		{stream: 2, payload: "err two\n"},
	} {
		header := make([]byte, 8)
		header[0] = frame.stream
		binary.BigEndian.PutUint32(header[4:], uint32(len(frame.payload)))
		frames.Write(header)
		frames.WriteString(frame.payload)
	}

	var gotQuery url.Values
	svc := newLogsTestService(t, false, frames.Bytes(), &gotQuery)

	reader, filename, err := svc.DownloadLogs(t.Context(), "container-1")
	require.NoError(t, err)
	t.Cleanup(func() { _ = reader.Close() })

	content, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.NoError(t, reader.Close())

	require.Equal(t, "container-0123456789ab-logs.log", filename)
	require.Equal(t, "out one\nerr one\n\n"+longLine+"err two\n", string(content))
	require.Equal(t, "1", gotQuery.Get("stdout"))
	require.Equal(t, "1", gotQuery.Get("stderr"))
	require.Contains(t, []string{"", "all"}, gotQuery.Get("tail"))
	require.Equal(t, "1", gotQuery.Get("timestamps"))
	require.NotEqual(t, "1", gotQuery.Get("follow"))
	require.Empty(t, gotQuery.Get("since"))
}

func TestContainerServiceDownloadLogsPassesTTYOutputThrough(t *testing.T) {
	var gotQuery url.Values
	svc := newLogsTestService(t, true, []byte("raw tty line\r\nno trailing newline"), &gotQuery)

	reader, filename, err := svc.DownloadLogs(t.Context(), "container-1")
	require.NoError(t, err)

	content, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.NoError(t, reader.Close())

	require.Equal(t, "container-0123456789ab-logs.log", filename)
	require.Equal(t, "raw tty line\r\nno trailing newline", string(content))
}

func containerScopeContext(t *testing.T, target string, bodies map[string]any) (context.Context, *sync.Map) {
	t.Helper()
	var queries sync.Map
	return httpx.WithEnvironmentScope(t.Context(), &httpx.EnvironmentScope{
		IDs:     []string{"a", "b", "c"},
		Request: httptest.NewRequest(http.MethodGet, target, http.NoBody),
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/agents/"), "/")[0]
			queries.Store(id, r.URL.Query())
			body, ok := bodies[id]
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
	}), &queries
}

func TestAggregateContainersMergesEnvironments(t *testing.T) {
	bodies := map[string]any{
		"a": ContainerPaginatedResponse{
			Success:               true,
			Data:                  []types.ContainerSummary{newGroupedContainerSummary("alpha", "shop"), newGroupedContainerSummary("Delta", "web")},
			Counts:                types.ContainerStatusCounts{RunningContainers: 1, StoppedContainers: 1, TotalContainers: 2},
			Pagination:            types.PaginationResponse{TotalItems: 2, GrandTotalItems: 3},
			ResourceSortSupported: true,
		},
		"b": ContainerPaginatedResponse{
			Success:    true,
			Data:       []types.ContainerSummary{newGroupedContainerSummary("bravo", "shop"), newGroupedContainerSummary("delta", "")},
			Counts:     types.ContainerStatusCounts{RunningContainers: 2, TotalContainers: 2},
			Pagination: types.PaginationResponse{TotalItems: 2},
		},
	}
	rowLabels := func(items []types.ContainerSummary) []string {
		out := make([]string, 0, len(items))
		for _, item := range items {
			out = append(out, item.EnvironmentID+"/"+item.Names[0])
		}
		return out
	}
	svc := &ContainerService{}

	t.Run("sorts by name across environments and pages", func(t *testing.T) {
		ctx, queries := containerScopeContext(t, "/api/agents/a,b,c/containers?start=2&limit=2&sort=name&order=asc&groupBy=project", bodies)
		body, err := svc.AggregateContainers(ctx, pagination.QueryParams{SortParams: pagination.SortParams{Sort: "name", Order: pagination.SortAsc}, Params: pagination.Params{Start: 2, Limit: 2}}, "")
		require.NoError(t, err)

		require.True(t, body.Success)
		require.Equal(t, []string{"a/Delta", "b/delta"}, rowLabels(body.Data))
		require.Equal(t, "Env a", body.Data[0].EnvironmentName)
		require.Empty(t, body.Groups)
		require.Equal(t, int64(4), body.Pagination.TotalItems)
		require.Equal(t, int64(5), body.Pagination.GrandTotalItems)
		require.Equal(t, int64(2), body.Pagination.TotalPages)
		require.Equal(t, 2, body.Pagination.CurrentPage)
		require.Equal(t, types.ContainerStatusCounts{RunningContainers: 3, StoppedContainers: 1, TotalContainers: 4}, body.Counts)
		require.False(t, body.ResourceSortSupported)
		require.Equal(t, []types.EnvironmentFailure{{Environment: types.EnvironmentRef{ID: "c", Name: "c"}, Message: "environment offline"}}, body.FailedEnvironments)
		for _, id := range []string{"a", "b", "c"} {
			stored, ok := queries.Load(id)
			require.True(t, ok)
			query := stored.(url.Values)
			require.Equal(t, "0", query.Get("start"))
			require.Equal(t, "4", query.Get("limit"))
			require.Equal(t, "name", query.Get("sort"))
			require.False(t, query.Has("groupBy"))
		}
	})

	t.Run("limits each environment to the requested top rows and sums their totals", func(t *testing.T) {
		ctx, queries := containerScopeContext(t, "/api/agents/a,b,c/containers?limit=1&sort=name&order=asc", map[string]any{
			"a": ContainerPaginatedResponse{
				Success:    true,
				Data:       []types.ContainerSummary{newGroupedContainerSummary("bravo", "")},
				Pagination: types.PaginationResponse{TotalItems: 7},
			},
			"b": ContainerPaginatedResponse{
				Success:    true,
				Data:       []types.ContainerSummary{newGroupedContainerSummary("alpha", "")},
				Pagination: types.PaginationResponse{TotalItems: 5},
			},
		})
		body, err := svc.AggregateContainers(ctx, pagination.QueryParams{SortParams: pagination.SortParams{Sort: "name", Order: pagination.SortAsc}, Params: pagination.Params{Limit: 1}}, "")
		require.NoError(t, err)

		require.Equal(t, []string{"b/alpha"}, rowLabels(body.Data))
		require.Equal(t, int64(12), body.Pagination.TotalItems)
		require.Equal(t, int64(12), body.Pagination.TotalPages)
		stored, _ := queries.Load("a")
		require.Equal(t, "1", stored.(url.Values).Get("limit"))
	})

	t.Run("keeps every row when sorting by environment", func(t *testing.T) {
		ctx, queries := containerScopeContext(t, "/api/agents/a,b,c/containers?limit=1&sort=environment", bodies)
		_, err := svc.AggregateContainers(ctx, pagination.QueryParams{SortParams: pagination.SortParams{Sort: "environment", Order: pagination.SortAsc}, Params: pagination.Params{Limit: 1}}, "")
		require.NoError(t, err)
		stored, _ := queries.Load("a")
		require.Equal(t, "-1", stored.(url.Values).Get("limit"))
	})

	t.Run("sorts by name descending ignoring case", func(t *testing.T) {
		ctx, _ := containerScopeContext(t, "/api/agents/a,b,c/containers?sort=name&order=desc", bodies)
		body, err := svc.AggregateContainers(ctx, pagination.QueryParams{SortParams: pagination.SortParams{Sort: "name", Order: pagination.SortDesc}, Params: pagination.Params{Limit: 20}}, "")
		require.NoError(t, err)
		require.Equal(t, []string{"b/delta", "a/Delta", "b/bravo", "a/alpha"}, rowLabels(body.Data))
	})

	t.Run("sorts by environment", func(t *testing.T) {
		ctx, _ := containerScopeContext(t, "/api/agents/a,b,c/containers?sort=environment&order=asc", bodies)
		body, err := svc.AggregateContainers(ctx, pagination.QueryParams{SortParams: pagination.SortParams{Sort: "environment", Order: pagination.SortAsc}, Params: pagination.Params{Limit: 20}}, "")
		require.NoError(t, err)
		require.Equal(t, []string{"a/alpha", "a/Delta", "b/bravo", "b/delta"}, rowLabels(body.Data))
	})

	t.Run("project groups merge across environments and stay whole", func(t *testing.T) {
		ctx, queries := containerScopeContext(t, "/api/agents/a,b,c/containers?start=0&limit=1&sort=name&order=asc&groupBy=project", bodies)
		body, err := svc.AggregateContainers(ctx, pagination.QueryParams{SortParams: pagination.SortParams{Sort: "name", Order: pagination.SortAsc}, Params: pagination.Params{Limit: 1}}, "project")
		require.NoError(t, err)

		require.Equal(t, []string{"shop"}, groupNamesOf(body.Groups))
		require.Equal(t, []string{"a/alpha", "b/bravo"}, rowLabels(body.Groups[0].Items))
		require.Equal(t, []string{"a/alpha", "b/bravo"}, rowLabels(body.Data))
		require.Equal(t, int64(3), body.Pagination.TotalPages)
		require.Equal(t, int64(4), body.Pagination.TotalItems)
		stored, _ := queries.Load("a")
		require.False(t, stored.(url.Values).Has("groupBy"))
	})

	t.Run("resource sort is supported only when every environment supports it", func(t *testing.T) {
		ctx, _ := containerScopeContext(t, "/api/agents/a,b,c/containers", map[string]any{"a": bodies["a"]})
		body, err := svc.AggregateContainers(ctx, pagination.QueryParams{Params: pagination.Params{Limit: 20}}, "")
		require.NoError(t, err)
		require.True(t, body.ResourceSortSupported)
		require.Len(t, body.FailedEnvironments, 2)
	})

	t.Run("all environments failing returns empty data", func(t *testing.T) {
		ctx, _ := containerScopeContext(t, "/api/agents/a,b,c/containers", map[string]any{})
		body, err := svc.AggregateContainers(ctx, pagination.QueryParams{Params: pagination.Params{Limit: 20}}, "")
		require.NoError(t, err)
		require.True(t, body.Success)
		require.Empty(t, body.Data)
		require.Len(t, body.FailedEnvironments, 3)
	})
}

func (f *quadletTestSystemd) Availability(context.Context) types.PodmanSystemdAvailability {
	return types.PodmanSystemdAvailability{Available: true}
}

func (f *quadletTestSystemd) Start(_ context.Context, unit string) error {
	return f.record("start " + unit)
}

func (f *quadletTestSystemd) Stop(_ context.Context, unit string) error {
	return f.record("stop " + unit)
}

func (f *quadletTestSystemd) Restart(_ context.Context, unit string) error {
	return f.record("restart " + unit)
}

func (f *quadletTestSystemd) Reload(context.Context) error {
	return nil
}

func (f *quadletTestSystemd) UnitStatus(_ context.Context, unit string) (types.PodmanUnitStatus, error) {
	return types.PodmanUnitStatus{
		Name:        unit,
		LoadState:   "loaded",
		ActiveState: "active",
	}, nil
}

func (f *quadletTestSystemd) StopRequested(context.Context, string, time.Time) (bool, error) {
	return false, nil
}

func (f *quadletTestSystemd) QuadletInvocation(context.Context, types.Quadlet) (string, error) {
	return "", common.ErrNotFound
}

func (f *quadletTestSystemd) UnitByPID(context.Context, uint32) (string, error) {
	return "web.service", nil
}

func (f *quadletTestSystemd) record(call string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
	return nil
}

func newQuadletTestContainerService(t *testing.T) (*ContainerService, *quadletTestSystemd, func() []string) {
	t.Helper()

	var mu sync.Mutex
	var dockerCalls []string
	dockerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := dockerTestPath(r.URL.Path)
		mu.Lock()
		dockerCalls = append(dockerCalls, r.Method+" "+path)
		mu.Unlock()
		if r.Method == http.MethodGet && path == "/containers/quadlet-id/json" {
			w.Header().Set("Content-Type", "application/json")
			if err := json.MarshalWrite(w, mobyContainer.InspectResponse{
				ID:         "quadlet-id",
				Name:       "/web",
				State:      &mobyContainer.State{Running: true},
				Config:     &mobyContainer.Config{Image: "nginx:latest", Labels: map[string]string{types.PodmanSystemdUnitLabel: "web.service"}},
				HostConfig: &mobyContainer.HostConfig{},
			}); err != nil {
				t.Errorf("encode inspect response: %v", err)
			}
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(dockerServer.Close)

	libpodServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v4.0.0/libpod/version":
			_, _ = w.Write([]byte(`{"Version":"6.1.0","ApiVersion":"6.1.0"}`))
		case "/v4.0.0/libpod/info":
			_, _ = w.Write([]byte(`{"host":{"security":{"rootless":false}}}`))
		case "/v4.0.0/libpod/containers/quadlet-id/json":
			_, _ = w.Write([]byte(`{"Config":{"Labels":{"PODMAN_SYSTEMD_UNIT":"web.service"}},"State":{"ConmonPid":101}}`))
		case "/v4.0.0/libpod/quadlets/json":
			_, _ = w.Write([]byte(`[{"Name":"web.container","UnitName":"web.service"}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(libpodServer.Close)

	systemd := &quadletTestSystemd{}
	svc := NewContainerService(ContainerServiceParams{
		EventService:  eventInternal.NewEventService(setupProjectTestDB(t), &config.Config{}, nil),
		DockerService: newSettingsDockerService(t, newTestDockerClient(t, dockerServer)),
		PodmanService: podmanInternal.NewService(podmanInternal.Config{
			Engine: func(context.Context) (compat.EngineCompatibilityInfo, error) {
				return compat.EngineCompatibilityInfo{Name: "podman"}, nil
			},
			ProbeTimeout: func() time.Duration { return time.Minute },
			Host: func() (string, error) {
				return libpodServer.URL, nil
			},
			NewSystemd: func(bool) podman.Systemd {
				return systemd
			},
		}),
	})
	return svc, systemd, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(dockerCalls)
	}
}

func TestContainerLifecycleRoutesQuadletContainersThroughSystemd(t *testing.T) {
	svc, systemd, dockerCalls := newQuadletTestContainerService(t)
	actor := types.Actor{ID: "user-1", Username: "tester"}

	require.NoError(t, svc.StartContainer(t.Context(), "quadlet-id", actor))
	require.NoError(t, svc.StopContainer(t.Context(), "quadlet-id", actor))
	require.NoError(t, svc.RestartContainer(t.Context(), "quadlet-id", actor))
	require.Equal(t, []string{"start web.service", "stop web.service", "restart web.service"}, systemd.calls)
	require.Empty(t, dockerCalls())

	require.NoError(t, svc.StartContainer(t.Context(), "plain-id", actor))
	require.Equal(t, []string{"POST /containers/plain-id/start"}, dockerCalls())
	require.Len(t, systemd.calls, 3)
}

func TestContainerMutationsRefuseQuadletContainers(t *testing.T) {
	svc, systemd, dockerCalls := newQuadletTestContainerService(t)
	actor := types.Actor{ID: "user-1", Username: "tester"}

	_, err := svc.EditContainer(t.Context(), "quadlet-id", types.ContainerEdit{}, actor)
	require.ErrorIs(t, err, common.ErrContainerQuadletManaged)
	_, err = svc.RedeployContainer(t.Context(), "quadlet-id", actor)
	require.ErrorIs(t, err, common.ErrContainerQuadletManaged)
	require.ErrorIs(t, svc.DeleteContainer(t.Context(), "quadlet-id", DeleteContainerOptions{
		Force:         true,
		RemoveVolumes: true,
	}, actor), common.ErrContainerQuadletManaged)

	require.Equal(t, []string{
		"GET /containers/quadlet-id/json",
		"GET /containers/quadlet-id/json",
		"GET /containers/quadlet-id/json",
	}, dockerCalls())
	require.Empty(t, systemd.calls)
}

func TestPendingContainerCountUsesScopedTagRecords(t *testing.T) {
	db := setupProjectTestDB(t)
	tagLabels := map[string]string{labels.LabelUpdateStrategy: "auto"}
	records := []imageupdateInternal.ImageUpdateRecord{
		{ID: "shared", Repository: "docker.io/library/app", Tag: "stable", HasUpdate: true, UpdateType: "digest"},
		{ID: "container::first", PolicyKey: imageref.UpdatePolicyKey("app:1.2.3", tagLabels), ContainerID: "first", ImageID: "shared", HasUpdate: true, UpdateType: "tag"},
		{
			ID: "container::other-project",
			PolicyKey: imageref.UpdatePolicyKey(
				"app:1.2.3",
				tagLabels,
			),
			ContainerID: "other-project",
			ImageID:     "shared",
			HasUpdate:   true,
			UpdateType:  "tag",
		},
	}
	require.NoError(t, db.Create(&records).Error)
	service := &ContainerService{imageService: imageInternal.NewImageService(imageInternal.ImageServiceParams{
		DB: db,
	})}
	containers := []mobyContainer.Summary{
		{ID: "first", Image: "app:1.2.3", ImageID: "shared", Labels: map[string]string{labels.LabelUpdateStrategy: "auto"}},
		{ID: "unchecked", Image: "app:1.2.3", ImageID: "shared", Labels: map[string]string{labels.LabelUpdateStrategy: "auto"}},
	}
	count, err := service.CountPendingUpdates(t.Context(), containers)
	require.NoError(t, err)
	require.Equal(t, 1, count)
	containers = append(containers, mobyContainer.Summary{ID: "digest", Image: "app:latest", ImageID: "shared"})
	count, err = service.CountPendingUpdates(t.Context(), containers)
	require.NoError(t, err)
	require.Equal(t, 2, count, "a digest record under another tag of the running image counts")
	containers = append(containers, mobyContainer.Summary{ID: "digest-twin", Image: "app:latest", ImageID: "shared"})
	count, err = service.CountPendingUpdates(t.Context(), containers)
	require.NoError(t, err)
	require.Equal(t, 3, count, "separate containers sharing one image each count once")
	containers[0].Labels[labels.LabelUpdater] = "off"
	count, err = service.CountPendingUpdates(t.Context(), containers)
	require.NoError(t, err)
	require.Equal(t, 3, count, "disabling automatic installation keeps the pending update visible")
	containers[0].Labels[imageref.UpdateCheckLabel] = "false"
	count, err = service.CountPendingUpdates(t.Context(), containers)
	require.NoError(t, err)
	require.Equal(t, 2, count, "disabling update checks suppresses the result")
	containers[2].ImageID = ""
	count, err = service.CountPendingUpdates(t.Context(), containers)
	require.NoError(t, err)
	require.Equal(t, 1, count, "a missing runtime image ID inherits no digest check")
}

func newSettingsDockerService(t *testing.T, dockerClient *mobyClient.Client) *dockerInternal.DockerClientService {
	t.Helper()

	gormDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := gormDB.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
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
