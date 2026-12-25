package port

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyClient "github.com/moby/moby/client"

	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/pagination"
)

func newPortServiceTestDockerService(t *testing.T, containers []mobyContainer.Summary) *dockerInternal.DockerClientService {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		switch {
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			if !assert.NoError(t, json.MarshalWrite(w, containers)) {
				return
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	return newSettingsDockerService(t, newTestDockerClient(t, server))
}

func TestPortService_ListPortsPaginated_FlattensPublishedAndExposedPorts(t *testing.T) {
	svc := NewPortService(newPortServiceTestDockerService(t, []mobyContainer.Summary{
		{
			ID:    "container-published",
			Names: []string{"/web"},
			Ports: []mobyContainer.PortSummary{
				{IP: netip.MustParseAddr("0.0.0.0"), PrivatePort: 80, PublicPort: 8080, Type: "tcp"},
				{PrivatePort: 443, Type: "tcp"},
			},
		},
		{
			ID:    "container-exposed",
			Names: []string{"/api"},
			Ports: []mobyContainer.PortSummary{
				{PrivatePort: 9000, Type: "udp"},
			},
		},
	}))

	items, page, err := svc.ListPortsPaginated(t.Context(), pagination.QueryParams{
		Limit: 20,
	})
	require.NoError(t, err)
	require.Len(t, items, 3)

	assert.Equal(t, int64(3), page.TotalItems)
	assert.Equal(t, "web", items[0].ContainerName)
	assert.Equal(t, "0.0.0.0", items[0].HostIP)
	assert.Equal(t, 8080, items[0].HostPort)
	assert.Equal(t, 80, items[0].ContainerPort)
	assert.True(t, items[0].IsPublished)
	assert.Equal(t, "container-published:0.0.0.0:8080:80:tcp", items[0].ID)

	// No sort requested: the default sort (hostPort, the first binding) places
	// published ports first and orders unpublished ones by container name.
	assert.Equal(t, "api", items[1].ContainerName)
	assert.Equal(t, 9000, items[1].ContainerPort)
	assert.Equal(t, "udp", items[1].Protocol)
	assert.False(t, items[1].IsPublished)

	assert.Equal(t, "web", items[2].ContainerName)
	assert.Equal(t, 0, items[2].HostPort)
	assert.Equal(t, 443, items[2].ContainerPort)
	assert.False(t, items[2].IsPublished)
}

func newTestDockerClient(t *testing.T, server *httptest.Server) *mobyClient.Client {
	t.Helper()

	httpClient := server.Client()
	cli, err := mobyClient.New(
		mobyClient.WithHost(server.URL),
		mobyClient.WithAPIVersion("1.41"),
		mobyClient.WithHTTPClient(httpClient),
	)
	require.NoError(t, err)

	t.Cleanup(func() {
		_ = cli.Close()
	})

	return cli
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
