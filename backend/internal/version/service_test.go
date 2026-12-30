package version

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"github.com/opencontainers/go-digest"
	"gorm.io/gorm"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyImage "github.com/moby/moby/api/types/image"
	mobyClient "github.com/moby/moby/client"

	"kit.getarcane.app/updater/labels"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	imageupdateInternal "getarcane.dev/arcane/v3/internal/imageupdate"
	projectInternal "getarcane.dev/arcane/v3/internal/project"
	registryInternal "getarcane.dev/arcane/v3/internal/registry"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
)

type (
	roundTripFunc func(*http.Request) (*http.Response, error)
)

func TestVersionService_GetAppVersionInfoDoesNotUseStoredDigestUpdateForSemverBuild(t *testing.T) {
	t.Setenv("ARCANE_IN_CONTAINER", "true")
	ctx := t.Context()
	db := setupImageUpdateTestDB(t)

	const (
		containerID = "arcane-container-1234567890"
		imageID     = "sha256:arcane-image"
		imageRef    = "ghcr.io/getarcaneapp/arcane:latest"
	)
	currentDigest := digest.FromString("current-arcane").String()
	latestDigest := digest.FromString("latest-arcane").String()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, []mobyContainer.Summary{
				{
					ID:    containerID,
					State: mobyContainer.StateRunning,
					Labels: map[string]string{
						labels.LabelArcane: "true",
					},
				},
			})) {
				return
			}
		case strings.Contains(r.URL.Path, "/containers/") && strings.HasSuffix(r.URL.Path, "/json"):
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, mobyContainer.InspectResponse{
				ID:    containerID,
				Image: imageID,
				Config: &mobyContainer.Config{
					Image: imageRef,
					Labels: map[string]string{
						labels.LabelArcane: "true",
					},
				},
			})) {
				return
			}
		case strings.Contains(r.URL.Path, "/images/") && strings.HasSuffix(r.URL.Path, "/json"):
			encodedRef := strings.TrimSuffix(r.URL.Path[strings.LastIndex(r.URL.Path, "/images/")+len("/images/"):], "/json")
			_, err := url.PathUnescape(encodedRef)
			if !assert.NoError(t, err) {
				return
			}

			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, mobyImage.InspectResponse{
				ID:          imageID,
				RepoTags:    []string{imageRef},
				RepoDigests: []string{"ghcr.io/getarcaneapp/arcane@" + currentDigest},
			})) {
				return
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	require.NoError(t, db.WithContext(ctx).Create(&imageupdateInternal.ImageUpdateRecord{
		ID:             imageID,
		Repository:     "ghcr.io/getarcaneapp/arcane",
		Tag:            "latest",
		HasUpdate:      true,
		UpdateType:     imageupdateInternal.UpdateTypeDigest,
		CurrentVersion: "latest",
		CurrentDigest:  &currentDigest,
		LatestDigest:   &latestDigest,
		CheckTime:      time.Now().UTC(),
	}).Error)

	httpClient := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusServiceUnavailable,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader("unavailable")),
			Request:    req,
		}, nil
	})}
	settingsService := newVersionSettingsService(t, true)
	dockerService := newVersionDockerService(t, settingsService, server)
	imageUpdateService := imageupdateInternal.NewImageUpdateService(imageupdateInternal.ImageUpdateServiceParams{
		DB:              db,
		ActivityService: activityInternal.NewActivityService(db, settingsService),
		DockerService:   dockerService,
	})
	svc := NewVersionService(VersionServiceParams{
		HTTPClient:         httpClient,
		AppVersion:         "1.2.3",
		Revision:           "revision",
		DockerService:      dockerService,
		ImageUpdateService: imageUpdateService,
		SettingsService:    settingsService,
	})

	info := svc.GetAppVersionInfo(ctx, true)

	require.NotNil(t, info)
	assert.True(t, info.IsSemverVersion)
	assert.False(t, info.UpdateAvailable)
	assert.Equal(t, latestDigest, info.NewestDigest)
	assert.Equal(t, currentDigest, info.CurrentDigest)
}

func newVersionSettingsService(t *testing.T, updateCheckEnabled bool) *settingsInternal.SettingsService {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := gdb.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, gdb.AutoMigrate(&settingsInternal.SettingVariable{}))
	svc, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    t.Context(),
		DB:     &database.DB{DB: gdb},
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, svc.Stop(context.WithoutCancel(t.Context()))) })
	require.NoError(t, svc.SetBoolSetting(t.Context(), "updateCheckEnabled", updateCheckEnabled))
	return svc
}

func setupImageUpdateTestDB(t *testing.T) *database.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:image-update-test-%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&imageupdateInternal.ImageUpdateRecord{}, &eventInternal.Event{}, &projectInternal.Project{}, &registryInternal.ContainerRegistry{}))
	return &database.DB{DB: db}
}

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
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

func newVersionDockerService(t *testing.T, settingsService *settingsInternal.SettingsService, server *httptest.Server) *dockerInternal.DockerClientService {
	t.Helper()
	return dockerInternal.NewDockerClientService(t.Context(), nil, settingsService, dockerInternal.ClientServiceOptions{}).WithClient(newTestDockerClient(t, server))
}

func TestVersionService_IsChannelBuild(t *testing.T) {
	tests := []struct {
		name       string
		version    string
		currentTag string
		want       bool
	}{
		{"next prerelease version", "2.8.0-next.65", "latest", true},
		{"stable version on next tag", "2.7.0", "next", true},
		{"stable version on latest tag", "2.7.0", "latest", false},
		{"stable version on version tag", "2.7.0", "v2.7.0", false},
		{"beta prerelease version", "3.0.0-beta.2", "v3.0.0-beta.2", true},
		{"beta version on rolling beta tag", "3.0.0-beta.2", "v3-beta", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := NewVersionService(VersionServiceParams{
				AppVersion:      tt.version,
				Revision:        "rev",
				SettingsService: newVersionSettingsService(t, false),
			})
			assert.Equal(t, tt.want, svc.isChannelBuild(tt.currentTag))
		})
	}
}

func TestVersionService_GetAppVersionInfoSuppressesOlderStableForPrerelease(t *testing.T) {
	httpClient := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"tag_name":"v2.7.0","body":"notes","published_at":"2026-08-05T22:21:04Z"}`)),
			Request:    req,
		}, nil
	})}
	// An -rc. prerelease stays on the stable track; the downgrade guard must
	// still drop the older stable tag rather than showing a backwards arrow.
	settingsService := newVersionSettingsService(t, true)
	server := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(server.Close)
	svc := NewVersionService(VersionServiceParams{
		HTTPClient:      httpClient,
		AppVersion:      "2.8.0-rc.1",
		Revision:        "revision",
		DockerService:   newVersionDockerService(t, settingsService, server),
		SettingsService: settingsService,
	})

	info := svc.GetAppVersionInfo(t.Context(), true)

	require.NotNil(t, info)
	assert.False(t, info.UpdateAvailable)
	assert.Empty(t, info.NewestVersion)
	assert.Empty(t, info.ReleaseNotes)
	assert.Empty(t, info.ReleaseURL)
	assert.Empty(t, info.ReleasedAt)
}
