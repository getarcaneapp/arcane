package health

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	mobyClient "github.com/moby/moby/client"

	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	"getarcane.dev/types/v3"
)

func newReadyTestService(t *testing.T, shutdown <-chan struct{}) (*Service, *database.DB) {
	t.Helper()

	gormDB, err := gorm.Open(sqlite.Open("file:health-ready?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	db := &database.DB{DB: gormDB}
	t.Cleanup(func() { _ = db.Close() })

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Api-Version", "1.41")
		_, _ = w.Write([]byte("OK"))
	}))
	t.Cleanup(server.Close)

	dockerClient, err := mobyClient.New(
		mobyClient.WithHost(server.URL),
		mobyClient.WithAPIVersion("1.41"),
		mobyClient.WithHTTPClient(server.Client()),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = dockerClient.Close() })

	return &Service{
		db:       db,
		docker:   (&dockerInternal.DockerClientService{}).WithClient(dockerClient),
		shutdown: shutdown,
	}, db
}

func TestService_Ready(t *testing.T) {
	t.Run("ready when database and docker respond", func(t *testing.T) {
		svc, _ := newReadyTestService(t, make(chan struct{}))

		assert.Equal(t, types.ReadinessResponse{
			Status: readyStatus,
			Checks: map[string]string{
				"database": checkOK,
				"docker":   checkOK,
			},
		}, svc.Ready(t.Context()))
	})

	t.Run("not ready when database ping fails", func(t *testing.T) {
		svc, db := newReadyTestService(t, make(chan struct{}))
		require.NoError(t, db.Close())

		result := svc.Ready(t.Context())
		assert.Equal(t, notReadyStatus, result.Status)
		assert.NotEqual(t, checkOK, result.Checks["database"])
		assert.Equal(t, checkOK, result.Checks["docker"])
	})

	t.Run("not ready while shutting down", func(t *testing.T) {
		shutdown := make(chan struct{})
		close(shutdown)
		svc, _ := newReadyTestService(t, shutdown)

		result := svc.Ready(t.Context())
		assert.Equal(t, notReadyStatus, result.Status)
		assert.Equal(t, map[string]string{"shutdown": "in progress"}, result.Checks)
	})
}
