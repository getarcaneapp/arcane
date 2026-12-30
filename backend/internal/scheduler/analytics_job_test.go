package scheduler

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	kvInternal "getarcane.dev/arcane/v3/internal/kv"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
)

func setupAnalyticsStateServices(t *testing.T) (*settingsInternal.SettingsService, *kvInternal.KVService) {
	t.Helper()
	ctx := t.Context()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&settingsInternal.SettingVariable{}))
	require.NoError(t, db.AutoMigrate(&kvInternal.KVEntry{}))

	wrappedDB := &database.DB{DB: db}
	settingsService, err := newSettingsServiceForTest(t, ctx, wrappedDB)
	require.NoError(t, err)
	require.NoError(t, settingsService.UpdateSetting(ctx, "instanceId", "test-instance"))

	return settingsService, kvInternal.NewKVService(wrappedDB)
}

func newHeartbeatServer(t *testing.T) (*httptest.Server, <-chan []byte, *atomic.Int32) {
	t.Helper()
	bodyCh := make(chan []byte, 10)
	requestCount := &atomic.Int32{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCount.Add(1)
		body, err := io.ReadAll(r.Body)

		assert.NoError(t, err,
			"failed to read heartbeat body: %v", err)

		bodyCh <- body
		w.WriteHeader(http.StatusOK)
	}))

	return server, bodyCh, requestCount
}

func TestAnalyticsJob_Run_OnlyReportsEnabledReleases(t *testing.T) {
	version := config.Version
	t.Cleanup(func() { config.Version = version })
	tests := []struct {
		name         string
		version      string
		enabled      bool
		wantRequests int32
	}{
		{name: "release", version: "3.5.1", enabled: true, wantRequests: 1},
		{name: "disabled", version: "3.5.1"},
		{name: "source build", version: "dev", enabled: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			settingsService, kvService := setupAnalyticsStateServices(t)
			server, _, requestCount := newHeartbeatServer(t)
			defer server.Close()

			config.Version = tt.version
			require.NoError(t, settingsService.SetBoolSetting(ctx, "analyticsEnabled", tt.enabled))
			job := NewAnalyticsJob(settingsService, kvService, server.Client(), &config.Config{Environment: config.AppEnvironmentProduction})
			job.heartbeatURL = server.URL

			_, err := job.Run(ctx)
			require.NoError(t, err)
			require.Equal(t, tt.wantRequests, requestCount.Load())
		})
	}
}
