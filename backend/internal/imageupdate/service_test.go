package imageupdate

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/distribution/reference"
	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
	"github.com/google/go-containerregistry/pkg/name"
	ggcrregistry "github.com/google/go-containerregistry/pkg/registry"
	ggcrv1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/random"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/libtnb/sqlite"
	"github.com/opencontainers/go-digest"
	"github.com/opencontainers/image-spec/specs-go/v1"
	"gorm.io/gorm"

	mobyAuthConfig "github.com/moby/moby/api/pkg/authconfig"
	mobyContainer "github.com/moby/moby/api/types/container"
	mobyImage "github.com/moby/moby/api/types/image"
	mobyRegistry "github.com/moby/moby/api/types/registry"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/sys/crypto"
	"kit.getarcane.app/updater/labels"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	apnsInternal "getarcane.dev/arcane/v3/internal/apns"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	kvInternal "getarcane.dev/arcane/v3/internal/kv"
	notificationInternal "getarcane.dev/arcane/v3/internal/notification"
	registryInternal "getarcane.dev/arcane/v3/internal/registry"
	"getarcane.dev/arcane/v3/internal/scheduler/flow"
	"getarcane.dev/arcane/v3/internal/scheduler/flow/flowtest"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/imageref"
	"getarcane.dev/arcane/v3/pkg/notifications"
	"getarcane.dev/types/v3"
)

type (
	fakeRegistryDaemonClient struct {
		registryLoginFn       func(context.Context, mobyClient.RegistryLoginOptions) (mobyClient.RegistryLoginResult, error)
		distributionInspectFn func(context.Context, string, mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error)
	}

	// testProjectRow is a minimal stand-in for project.Project: the project
	// package imports this one, so the in-package test cannot import it back.
	testProjectRow struct {
		database.BaseModel
		BuildImageRefsJSON *string `gorm:"column:build_image_refs_json"`
		Name               string
		Path               string
	}

	// noopActivities stands in for the activity service in tests that do not inspect activities.
	noopActivities struct{}
)

// autoLabels opts a test container into tag-based update checks.
var autoLabels = map[string]string{labels.LabelUpdateStrategy: "auto"}

func (f *fakeRegistryDaemonClient) Info(context.Context, mobyClient.InfoOptions) (mobyClient.SystemInfoResult, error) {
	return mobyClient.SystemInfoResult{}, nil
}

func (f *fakeRegistryDaemonClient) RegistryLogin(ctx context.Context, options mobyClient.RegistryLoginOptions) (mobyClient.RegistryLoginResult, error) {
	if f.registryLoginFn == nil {
		return mobyClient.RegistryLoginResult{}, nil
	}
	return f.registryLoginFn(ctx, options)
}

func (f *fakeRegistryDaemonClient) DistributionInspect(ctx context.Context, imageRef string, options mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
	if f.distributionInspectFn == nil {
		return mobyClient.DistributionInspectResult{}, nil
	}
	return f.distributionInspectFn(ctx, imageRef, options)
}

func newImageUpdateTestDockerClient(t *testing.T, server *httptest.Server) *mobyClient.Client {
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

func setupImageUpdateRegistryTestDB(t *testing.T) *database.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	// Every pooled connection to a private in-memory database sees its own
	// empty schema, so concurrent scan workers must share a single connection.
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(
		&registryInternal.ContainerRegistry{},
		&kvInternal.KVEntry{},
		&settingsInternal.SettingVariable{},
		&testProjectRow{},
		&ImageUpdateRecord{},
		&eventInternal.Event{},
	))
	crypto.InitEncryption(crypto.Config{
		Environment:   "test",
		EncryptionKey: "test-encryption-key-for-testing-32bytes-min",
	})
	return &database.DB{DB: db}
}

func createImageUpdateTestPullRegistry(t *testing.T, db *database.DB, localUrl, username, token string) {
	t.Helper()
	encryptedToken, err := crypto.Encrypt(token)
	require.NoError(t, err)
	require.NoError(t, db.Create(&registryInternal.ContainerRegistry{
		URL:          localUrl,
		Username:     username,
		Token:        encryptedToken,
		Enabled:      true,
		RegistryType: registryInternal.RegistryTypeGeneric,
	}).Error)
}

func decodeImageUpdateRegistryAuth(t *testing.T, encoded string) mobyRegistry.AuthConfig {
	t.Helper()
	authConfig, err := mobyAuthConfig.Decode(encoded)
	require.NoError(t, err)
	return *authConfig
}

// TestParseImageReference tests the parseImageReference function with various image formats
// This is used for digest-based update checking
func TestImageUpdateService_ParseImageReference(t *testing.T) {
	alpineDigest := digest.FromString("alpine").String()
	serviceDigest := digest.FromString("registry-app-service").String()

	tests := []struct {
		name           string
		imageRef       string
		wantRegistry   string
		wantRepository string
		wantTag        string
	}{
		{
			name:           "Docker Hub official image with tag",
			imageRef:       "redis:latest",
			wantRegistry:   "docker.io",
			wantRepository: "library/redis",
			wantTag:        "latest",
		},
		{
			name:           "Docker Hub official image without tag",
			imageRef:       "nginx",
			wantRegistry:   "docker.io",
			wantRepository: "library/nginx",
			wantTag:        "latest",
		},
		{
			name:           "Docker Hub user image",
			imageRef:       "traefik/traefik:v2.10",
			wantRegistry:   "docker.io",
			wantRepository: "traefik/traefik",
			wantTag:        "v2.10",
		},
		{
			name:           "Custom registry with port",
			imageRef:       "localhost:5000/myapp:v1.0",
			wantRegistry:   "localhost:5000",
			wantRepository: "myapp",
			wantTag:        "v1.0",
		},
		{
			name:           "Custom registry with subdomain",
			imageRef:       "docker.getoutline.com/outlinewiki/outline:latest",
			wantRegistry:   "docker.getoutline.com",
			wantRepository: "outlinewiki/outline",
			wantTag:        "latest",
		},
		{
			name:           "GCR image",
			imageRef:       "gcr.io/google-containers/nginx:1.21",
			wantRegistry:   "gcr.io",
			wantRepository: "google-containers/nginx",
			wantTag:        "1.21",
		},
		{
			name:           "GHCR image",
			imageRef:       "ghcr.io/owner/repo:main",
			wantRegistry:   "ghcr.io",
			wantRepository: "owner/repo",
			wantTag:        "main",
		},
		{
			name:           "Multi-path repository",
			imageRef:       "registry.example.com/team/project/app:v2.0.0",
			wantRegistry:   "registry.example.com",
			wantRepository: "team/project/app",
			wantTag:        "v2.0.0",
		},
		{
			name:           "Image with digest",
			imageRef:       "alpine@" + alpineDigest,
			wantRegistry:   "docker.io",
			wantRepository: "library/alpine",
			wantTag:        "latest",
		},
		{
			name:           "Custom registry image with digest",
			imageRef:       "registry.io/app/service@" + serviceDigest,
			wantRegistry:   "registry.io",
			wantRepository: "app/service",
			wantTag:        "latest",
		},
	}

	svc := &ImageUpdateService{}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parts := svc.parseImageReference(tt.imageRef)
			require.NotNil(t, parts, "parseImageReference returned nil")

			assert.Equal(t, tt.wantRegistry, parts.Registry, "registry mismatch")
			assert.Equal(t, tt.wantRepository, parts.Repository, "repository mismatch")
			assert.Equal(t, tt.wantTag, parts.Tag, "tag mismatch")
		})
	}
}

// TestDockerReferenceCompatibility ensures our parser is compatible with Docker's reference package
func TestImageUpdateService_DockerReferenceCompatibility(t *testing.T) {
	tests := []struct {
		name     string
		imageRef string
	}{
		{name: "Docker Hub official", imageRef: "nginx:latest"},
		{name: "Docker Hub user", imageRef: "traefik/traefik:v2.0"},
		{name: "Custom registry", imageRef: "gcr.io/project/app:v1"},
		{name: "With port", imageRef: "localhost:5000/app:tag"},
		{name: "Multi-path", imageRef: "registry.io/team/project/app:latest"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Test that official parser can handle it
			named, err := reference.ParseNormalizedNamed(tt.imageRef)
			require.NoError(t, err, "official parser failed")

			// Test our parser
			svc := &ImageUpdateService{}
			parts := svc.parseImageReference(tt.imageRef)
			require.NotNil(t, parts, "our parser returned nil")

			// Verify they produce the same results
			assert.Equal(t, reference.Domain(named), parts.Registry)
			assert.Equal(t, reference.Path(named), parts.Repository)
		})
	}
}

// TestStringToPtr tests the helper function for creating string pointers
func setupImageUpdateTestDB(t *testing.T) *database.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:image-update-test-%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&ImageUpdateRecord{},
		&eventInternal.Event{},
		&testProjectRow{},
		&settingsInternal.SettingVariable{},
		&registryInternal.ContainerRegistry{},
		&activityInternal.Activity{},
		&activityInternal.ActivityMessage{},
	))
	return &database.DB{DB: db}
}

func newComposeBuildImageUpdateService(t *testing.T) (*ImageUpdateService, *atomic.Int32) {
	t.Helper()

	db := setupImageUpdateTestDB(t)
	buildRefsJSON := `["test2:latest"]`
	require.NoError(t, db.Create(&testProjectRow{
		ID:                 "compose-build-project",
		Name:               "compose-build-project",
		BuildImageRefsJSON: &buildRefsJSON,
	}).Error)

	localDigest := digest.FromString("compose-build-local").String()
	remoteDigest := digest.FromString("compose-build-remote").String()
	dockerServer := newImageUpdateFallbackServer(t, "library/test2:latest", localDigest, remoteDigest)
	t.Cleanup(dockerServer.Close)

	var registryCalls atomic.Int32
	registryService := registryInternal.NewContainerRegistryService(registryInternal.ContainerRegistryServiceParams{
		DB: db,
		DockerClient: func(context.Context) (registryInternal.RegistryDaemonClient, error) {
			return &fakeRegistryDaemonClient{
				distributionInspectFn: func(context.Context, string, mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
					registryCalls.Add(1)
					return mobyClient.DistributionInspectResult{
						Descriptor: v1.Descriptor{Digest: digest.Digest(remoteDigest)},
					}, nil
				},
			}, nil
		},
		KVService:       kvInternal.NewKVService(db),
		SettingsService: newImageUpdateDefaultSettingsService(t),
	})

	dockerService := newImageUpdateTestDockerService(t, dockerServer)
	eventService := eventInternal.NewEventService(db, &config.Config{}, nil)
	return NewImageUpdateService(ImageUpdateServiceParams{
		DB:                  db,
		ActivityService:     activityInternal.NewActivityService(db, newImageUpdateDefaultSettingsService(t)),
		SettingsService:     newImageUpdateDefaultSettingsService(t),
		RegistryService:     registryService,
		DockerService:       dockerService,
		EventService:        eventService,
		NotificationService: newTestNotificationService(t, db),
	}), &registryCalls
}

func TestImageUpdateService_CheckImageUpdate_ComposeBuildSkipsRegistryWithRepoDigests(t *testing.T) {
	svc, registryCalls := newComposeBuildImageUpdateService(t)

	result, err := svc.CheckImageUpdate(t.Context(), "test2:latest")
	require.NoError(t, err)
	require.NotNil(t, result)
	assert.Equal(t, UpdateTypeLocal, result.UpdateType)
	assert.False(t, result.HasUpdate)
	assert.Empty(t, result.Error)
	assert.Zero(t, registryCalls.Load())

	var saved ImageUpdateRecord
	require.NoError(t, svc.db.First(&saved, "id = ?", "sha256:local-image-id").Error)
	assert.Equal(t, UpdateTypeLocal, saved.UpdateType)
	assert.Nil(t, saved.LastError)
}

func TestImageUpdateService_CheckImages_ComposeBuildSkipsRegistryWithRepoDigests(t *testing.T) {
	svc, registryCalls := newComposeBuildImageUpdateService(t)

	results, err := checkImages(t, t.Context(), svc, "test2:latest")
	require.NoError(t, err)
	result := results["test2:latest"]
	require.NotNil(t, result)
	assert.Equal(t, UpdateTypeLocal, result.UpdateType)
	assert.False(t, result.HasUpdate)
	assert.Empty(t, result.Error)
	assert.Zero(t, registryCalls.Load())
}

func TestImageUpdateService_CheckImages_ComposeBuildMissingLocallySkipsRegistry(t *testing.T) {
	db := setupImageUpdateTestDB(t)
	buildRefsJSON := `["test2:latest"]`
	require.NoError(t, db.Create(&testProjectRow{
		ID:                 "compose-build-missing-project",
		Name:               "compose-build-missing-project",
		BuildImageRefsJSON: &buildRefsJSON,
	}).Error)

	dockerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/containers/json") {
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, []mobyContainer.Summary{})) {
				return
			}
			return
		}

		http.Error(w, "No such image", http.StatusNotFound)
	}))
	t.Cleanup(dockerServer.Close)

	var registryCalls atomic.Int32
	registryService := registryInternal.NewContainerRegistryService(registryInternal.ContainerRegistryServiceParams{
		DB: db,
		DockerClient: func(context.Context) (registryInternal.RegistryDaemonClient, error) {
			return &fakeRegistryDaemonClient{
				distributionInspectFn: func(context.Context, string, mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
					registryCalls.Add(1)
					return mobyClient.DistributionInspectResult{}, nil
				},
			}, nil
		},
		KVService:       kvInternal.NewKVService(db),
		SettingsService: newImageUpdateDefaultSettingsService(t),
	})

	dockerService := newImageUpdateTestDockerService(t, dockerServer)
	eventService := eventInternal.NewEventService(db, &config.Config{}, nil)
	svc := NewImageUpdateService(ImageUpdateServiceParams{
		DB:                  db,
		ActivityService:     activityInternal.NewActivityService(db, newImageUpdateDefaultSettingsService(t)),
		SettingsService:     newImageUpdateDefaultSettingsService(t),
		RegistryService:     registryService,
		DockerService:       dockerService,
		EventService:        eventService,
		NotificationService: newTestNotificationService(t, db),
	})

	results, err := checkImages(t, t.Context(), svc, "test2:latest")
	require.NoError(t, err)
	result := results["test2:latest"]
	require.NotNil(t, result)
	assert.Empty(t, result.Error)
	assert.False(t, result.HasUpdate)
	assert.Equal(t, UpdateTypeLocal, result.UpdateType)
	assert.Zero(t, registryCalls.Load())
}

func newArcaneLocalImageUpdateService(t *testing.T, imageExists bool) (*ImageUpdateService, *atomic.Int32) {
	t.Helper()

	db := setupImageUpdateTestDB(t)
	localDigest := digest.FromString("arcane-local-build").String()
	dockerServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/containers/json") {
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, []mobyContainer.Summary{})) {
				return
			}
			return
		}

		if imageExists && strings.Contains(r.URL.Path, "/images/") && strings.HasSuffix(r.URL.Path, "/json") {
			w.Header().Set("Content-Type", "application/json")
			assert.NoError(t, json.MarshalWrite(w, mobyImage.InspectResponse{
				ID:          "sha256:arcane-local-image-id",
				RepoTags:    []string{"arcane.local/demo-2ab41b29/worker:latest"},
				RepoDigests: []string{"arcane.local/demo-2ab41b29/worker@" + localDigest},
			}))
			return
		}
		http.Error(w, "No such image", http.StatusNotFound)
	}))
	t.Cleanup(dockerServer.Close)

	var registryCalls atomic.Int32
	registryService := registryInternal.NewContainerRegistryService(registryInternal.ContainerRegistryServiceParams{
		DB: db,
		DockerClient: func(context.Context) (registryInternal.RegistryDaemonClient, error) {
			return &fakeRegistryDaemonClient{
				distributionInspectFn: func(context.Context, string, mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
					registryCalls.Add(1)
					return mobyClient.DistributionInspectResult{
						Descriptor: v1.Descriptor{Digest: digest.FromString("arcane-local-remote")},
					}, nil
				},
			}, nil
		},
		KVService:       kvInternal.NewKVService(db),
		SettingsService: newImageUpdateDefaultSettingsService(t),
	})

	dockerService := newImageUpdateTestDockerService(t, dockerServer)
	eventService := eventInternal.NewEventService(db, &config.Config{}, nil)
	return NewImageUpdateService(ImageUpdateServiceParams{
		DB:                  db,
		ActivityService:     activityInternal.NewActivityService(db, newImageUpdateDefaultSettingsService(t)),
		SettingsService:     newImageUpdateDefaultSettingsService(t),
		RegistryService:     registryService,
		DockerService:       dockerService,
		EventService:        eventService,
		NotificationService: newTestNotificationService(t, db),
	}), &registryCalls
}

func TestImageUpdateService_CheckImageUpdate_ArcaneLocalHostSkipsRegistry(t *testing.T) {
	svc, registryCalls := newArcaneLocalImageUpdateService(t, true)
	staleError := "failed to get remote digest"
	require.NoError(t, svc.db.Create(&ImageUpdateRecord{
		ID:         "sha256:arcane-local-image-id",
		Repository: "arcane.local/demo-2ab41b29/worker",
		Tag:        "latest",
		LastError:  &staleError,
		CheckTime:  time.Now(),
	}).Error)

	result, err := svc.CheckImageUpdate(t.Context(), "arcane.local/demo-2ab41b29/worker:latest")
	require.NoError(t, err)
	require.NotNil(t, result)
	assert.Equal(t, UpdateTypeLocal, result.UpdateType)
	assert.False(t, result.HasUpdate)
	assert.Empty(t, result.Error)
	assert.Zero(t, registryCalls.Load())

	var saved ImageUpdateRecord
	require.NoError(t, svc.db.First(&saved, "id = ?", "sha256:arcane-local-image-id").Error)
	assert.Equal(t, UpdateTypeLocal, saved.UpdateType)
	assert.Nil(t, saved.LastError)
}

func TestImageUpdateService_CheckImages_ArcaneLocalMissingImageSkipsRegistry(t *testing.T) {
	svc, registryCalls := newArcaneLocalImageUpdateService(t, false)

	results, err := checkImages(t, t.Context(), svc, "arcane.local/demo-2ab41b29/worker:latest")
	require.NoError(t, err)
	result := results["arcane.local/demo-2ab41b29/worker:latest"]
	require.NotNil(t, result)
	assert.Empty(t, result.Error)
	assert.False(t, result.HasUpdate)
	assert.Equal(t, UpdateTypeLocal, result.UpdateType)
	assert.Zero(t, registryCalls.Load())
}

func TestImageUpdateService_CheckImages_OtherDottedRegistryStillChecked(t *testing.T) {
	svc, registryCalls := newArcaneLocalImageUpdateService(t, false)

	results, err := checkImages(t, t.Context(), svc, "registry.local/team/app:latest")
	require.NoError(t, err)
	result := results["registry.local/team/app:latest"]
	require.NotNil(t, result)
	assert.Empty(t, result.Error)
	assert.Equal(t, UpdateTypeNotPulled, result.UpdateType)
	assert.Positive(t, registryCalls.Load())
}

func TestImageUpdateService_InspectLocalImageSnapshot_IsLocalBuild(t *testing.T) {
	// The containerd image store gives every image a repo digest, pulled or not.
	const repoDigest = "local-only@sha256:58fce97e65265c70d915f320949981079c7de4ef5c55f5f19642246401fb1d37"

	tests := []struct {
		inspect mobyImage.InspectResponse
		name    string
		want    bool
	}{
		{
			name: "classic store image without repo digests",
			inspect: mobyImage.InspectResponse{
				ID:       "sha256:local-only-image",
				RepoTags: []string{"local-only:latest"},
			},
			want: true,
		},
		{
			name: "containerd store image built on this daemon",
			inspect: mobyImage.InspectResponse{
				ID:          "sha256:local-only-image",
				RepoTags:    []string{"local-only:latest"},
				RepoDigests: []string{repoDigest},
				Identity:    &mobyImage.Identity{Build: []mobyImage.BuildIdentity{{Ref: "build-ref"}}},
			},
			want: true,
		},
		{
			name: "containerd store image loaded from an archive",
			inspect: mobyImage.InspectResponse{
				ID:          "sha256:local-only-image",
				RepoTags:    []string{"local-only:latest"},
				RepoDigests: []string{repoDigest},
				Descriptor: &v1.Descriptor{
					Annotations: map[string]string{"io.containerd.image.name": "docker.io/library/local-only:latest"},
				},
			},
			want: true,
		},
		{
			name: "containerd store image pulled from a registry",
			inspect: mobyImage.InspectResponse{
				ID:          "sha256:local-only-image",
				RepoTags:    []string{"local-only:latest"},
				RepoDigests: []string{repoDigest},
				Identity:    &mobyImage.Identity{Pull: []mobyImage.PullIdentity{{Repository: "docker.io/library/local-only"}}},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/containers/json") {
					w.Header().Set("Content-Type", "application/json")
					assert.NoError(t, json.MarshalWrite(w, []mobyContainer.Summary{}))
					return
				}

				if strings.Contains(r.URL.Path, "/images/") && strings.HasSuffix(r.URL.Path, "/json") {
					w.Header().Set("Content-Type", "application/json")
					assert.NoError(t, json.MarshalWrite(w, tt.inspect))
					return
				}
				http.NotFound(w, r)
			}))
			t.Cleanup(server.Close)

			svc := NewImageUpdateService(ImageUpdateServiceParams{DockerService: newImageUpdateTestDockerService(t, server)})
			snapshot, err := svc.inspectLocalImageSnapshot(t.Context(), "local-only:latest", map[string]struct{}{})
			require.NoError(t, err)
			assert.Equal(t, tt.want, snapshot.IsLocalBuild)
		})
	}
}

// registryPing answers the /v2/ version check every registry client sends before its first request.
func registryPing(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != "/v2/" {
		return false
	}
	w.WriteHeader(http.StatusOK)
	return true
}

// writeManifestHead answers a manifest HEAD with the headers a client needs to trust the digest without a body.
func writeManifestHead(w http.ResponseWriter, localDigest string) {
	w.Header().Set("Content-Type", "application/vnd.docker.distribution.manifest.v2+json")
	w.Header().Set("Content-Length", "0")
	w.Header().Set("Docker-Content-Digest", localDigest)
	w.WriteHeader(http.StatusOK)
}

func newImageUpdateFallbackServer(t *testing.T, repositoryTag, localDigest, remoteDigest string) *httptest.Server {
	t.Helper()

	repository := repositoryTag
	tag := "latest"
	if tagIndex := strings.LastIndex(repositoryTag, ":"); tagIndex > strings.LastIndex(repositoryTag, "/") {
		repository = repositoryTag[:tagIndex]
		tag = repositoryTag[tagIndex+1:]
	}
	manifestPath := fmt.Sprintf("/v2/%s/manifests/%s", repository, tag)

	return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/containers/json") {
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, []mobyContainer.Summary{})) {
				return
			}
			return
		}

		switch {
		case strings.Contains(r.URL.Path, "/images/") && strings.HasSuffix(r.URL.Path, "/json"):
			imageRef := r.Host + "/" + repositoryTag
			repositoryRef := imageRef
			if tagIndex := strings.LastIndex(imageRef, ":"); tagIndex > strings.LastIndex(imageRef, "/") {
				repositoryRef = imageRef[:tagIndex]
			}

			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, mobyImage.InspectResponse{
				ID:          "sha256:local-image-id",
				RepoTags:    []string{imageRef},
				RepoDigests: []string{repositoryRef + "@" + localDigest},
			})) {
				return
			}
			return
		case r.URL.Path == manifestPath:
			writeManifestHead(w, remoteDigest)
			return
		case registryPing(w, r):
			return
		default:
			http.NotFound(w, r)
		}
	}))
}

func newImageUpdateRegistryOnlyServer(t *testing.T, repositoryTag, remoteDigest string) *httptest.Server {
	t.Helper()

	repository := repositoryTag
	tag := "latest"
	if tagIndex := strings.LastIndex(repositoryTag, ":"); tagIndex > strings.LastIndex(repositoryTag, "/") {
		repository = repositoryTag[:tagIndex]
		tag = repositoryTag[tagIndex+1:]
	}
	manifestPath := fmt.Sprintf("/v2/%s/manifests/%s", repository, tag)

	return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/containers/json") {
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, []mobyContainer.Summary{})) {
				return
			}
			return
		}

		switch {
		case strings.Contains(r.URL.Path, "/images/") && strings.HasSuffix(r.URL.Path, "/json"):
			http.Error(w, "not found", http.StatusNotFound)
			return
		case r.URL.Path == manifestPath:
			writeManifestHead(w, remoteDigest)
			return
		case registryPing(w, r):
			return
		default:
			http.NotFound(w, r)
		}
	}))
}

func newImageRefResolutionServer(t *testing.T, containers []mobyContainer.Summary) *httptest.Server {
	t.Helper()

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/images/") && strings.HasSuffix(r.URL.Path, "/json"):
			http.Error(w, "not found", http.StatusNotFound)
			return
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, containers)) {
				return
			}
			return
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestImageUpdateService_GetImageRefsByID_UsesContainerFallback(t *testing.T) {
	t.Parallel()

	const imageID = "sha256:test-image-id"

	tests := []struct {
		name       string
		wantRef    string
		wantErr    string
		containers []mobyContainer.Summary
	}{
		{
			name: "uses repo tag from matching container when inspect fails",
			containers: []mobyContainer.Summary{
				{ImageID: imageID, Image: "frooodle/s-pdf:latest"},
			},
			wantRef: "frooodle/s-pdf:latest",
		},
		{
			name: "ignores named digest references from matching container",
			containers: []mobyContainer.Summary{
				{ImageID: imageID, Image: "frooodle/s-pdf@sha256:abc123"},
			},
			wantErr: "no local image or running container found",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newImageRefResolutionServer(t, tt.containers)
			defer server.Close()

			svc := &ImageUpdateService{
				dockerService: newImageUpdateTestDockerService(t, server),
			}

			imageRefs, err := svc.getImageRefsByID(t.Context(), imageID)
			if tt.wantErr != "" {
				require.Error(t, err)
				require.ErrorContains(t, err, tt.wantErr)
				assert.Empty(t, imageRefs)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, []string{tt.wantRef}, imageRefs)
		})
	}
}

func TestImageUpdateService_CheckImageUpdate_SkipsDigestPinnedReference(t *testing.T) {
	db := setupImageUpdateTestDB(t)
	pinnedDigest := digest.FromString("pinned-newt").String()
	imageRef := "ghcr.io/fosrl/newt@" + pinnedDigest
	eventService := eventInternal.NewEventService(db, &config.Config{}, nil)
	dockerService := newImageUpdateNotificationDockerService(t, nil)
	svc := NewImageUpdateService(ImageUpdateServiceParams{
		DB:                  db,
		ActivityService:     activityInternal.NewActivityService(db, newImageUpdateDefaultSettingsService(t)),
		SettingsService:     newImageUpdateDefaultSettingsService(t),
		RegistryService:     newImageUpdateTestRegistryService(t, db, dockerService),
		DockerService:       dockerService,
		EventService:        eventService,
		NotificationService: newTestNotificationService(t, db),
	})

	result, err := svc.CheckImageUpdate(t.Context(), imageRef)
	require.NoError(t, err)
	require.NotNil(t, result)
	assert.False(t, result.HasUpdate)
	assert.Equal(t, "digest", result.UpdateType)
	assert.Equal(t, pinnedDigest, result.CurrentDigest)
	assert.Equal(t, pinnedDigest, result.LatestDigest)
	assert.Empty(t, result.Error)
}

func TestImageUpdateService_CheckImages_SkipsDigestPinnedReference(t *testing.T) {
	db := setupImageUpdateTestDB(t)
	pinnedDigest := digest.FromString("batch-pinned-newt").String()
	imageRef := "ghcr.io/fosrl/newt@" + pinnedDigest
	svc := NewImageUpdateService(ImageUpdateServiceParams{
		DB:              db,
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		ActivityService: activityInternal.NewActivityService(db, newImageUpdateDefaultSettingsService(t)),
		SettingsService: newImageUpdateDefaultSettingsService(t),
		RegistryService: registryInternal.NewContainerRegistryService(registryInternal.ContainerRegistryServiceParams{
			DB:              db,
			KVService:       kvInternal.NewKVService(db),
			SettingsService: newImageUpdateDefaultSettingsService(t),
		}),
		DockerService:       newImageUpdateNotificationDockerService(t, nil),
		NotificationService: newTestNotificationService(t, db),
	})

	require.Equal(t, [][]string{{imageRef}}, svc.groupImageRefs([]string{imageRef}))

	results, err := checkImages(t, t.Context(), svc, imageRef)
	require.NoError(t, err)
	require.Contains(t, results, imageRef)
	require.NotNil(t, results[imageRef])
	assert.False(t, results[imageRef].HasUpdate)
	assert.Equal(t, "digest", results[imageRef].UpdateType)
	assert.Equal(t, pinnedDigest, results[imageRef].CurrentDigest)
	assert.Equal(t, pinnedDigest, results[imageRef].LatestDigest)
	assert.Empty(t, results[imageRef].Error)
}

func TestImageUpdateService_CheckImages_SkippedDigestPinnedReferenceClearsStaleError(t *testing.T) {
	db := setupImageUpdateTestDB(t)
	pinnedDigest := digest.FromString("stale-pinned-newt").String()
	imageRef := "ghcr.io/fosrl/newt@" + pinnedDigest
	repository := "ghcr.io/fosrl/newt"
	recordID := fmt.Sprintf("ref::%s@latest", strings.ToLower(strings.TrimSpace(repository)))
	require.NoError(t, db.Create(&ImageUpdateRecord{
		ID:             recordID,
		Repository:     repository,
		Tag:            "latest",
		HasUpdate:      false,
		UpdateType:     "digest",
		CurrentVersion: "latest",
		LastError:      new("failed to get remote digest"),
		CheckTime:      time.Now().Add(-time.Hour),
	}).Error)
	svc := NewImageUpdateService(ImageUpdateServiceParams{
		DB:              db,
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		ActivityService: activityInternal.NewActivityService(db, newImageUpdateDefaultSettingsService(t)),
		SettingsService: newImageUpdateDefaultSettingsService(t),
		RegistryService: registryInternal.NewContainerRegistryService(registryInternal.ContainerRegistryServiceParams{
			DB:              db,
			KVService:       kvInternal.NewKVService(db),
			SettingsService: newImageUpdateDefaultSettingsService(t),
		}),
		DockerService:       newImageUpdateNotificationDockerService(t, nil),
		NotificationService: newTestNotificationService(t, db),
	})

	results, err := checkImages(t, t.Context(), svc, imageRef)
	require.NoError(t, err)
	require.Contains(t, results, imageRef)
	assert.Empty(t, results[imageRef].Error)

	var saved ImageUpdateRecord
	require.NoError(t, db.WithContext(t.Context()).Where("id = ?", recordID).First(&saved).Error)
	assert.False(t, saved.HasUpdate)
	assert.Nil(t, saved.LastError)
	assert.Equal(t, pinnedDigest, kit.FromPtr(saved.CurrentDigest))
	assert.Equal(t, pinnedDigest, kit.FromPtr(saved.LatestDigest))
}

func TestImageUpdateService_CheckImages_DigestPinnedTagPreservedWhenLocalImageHasNoRepoTags(t *testing.T) {
	db := setupImageUpdateTestDB(t)
	pinnedDigest := digest.FromString("valkey-pinned").String()

	server := newImageUpdateNoRepoTagsServer(t, "sha256:pinned-local-id", pinnedDigest)
	defer server.Close()

	serverURL, err := url.Parse(server.URL)
	require.NoError(t, err)
	repository := serverURL.Host + "/valkey/valkey"
	imageRef := repository + ":9@" + pinnedDigest

	dockerService := newImageUpdateTestDockerService(t, server)
	svc := NewImageUpdateService(ImageUpdateServiceParams{
		DB:              db,
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		ActivityService: activityInternal.NewActivityService(db, newImageUpdateDefaultSettingsService(t)),
		SettingsService: newImageUpdateDefaultSettingsService(t),
		RegistryService: registryInternal.NewContainerRegistryService(registryInternal.ContainerRegistryServiceParams{
			DB:              db,
			KVService:       kvInternal.NewKVService(db),
			SettingsService: newImageUpdateDefaultSettingsService(t),
		}),
		DockerService:       dockerService,
		NotificationService: newTestNotificationService(t, db),
	})

	results, err := checkImages(t, t.Context(), svc, imageRef)
	require.NoError(t, err)
	require.Contains(t, results, imageRef)
	assert.False(t, results[imageRef].HasUpdate)
	assert.Empty(t, results[imageRef].Error)

	var saved ImageUpdateRecord
	require.NoError(t, db.WithContext(t.Context()).Where("id = ?", "sha256:pinned-local-id").First(&saved).Error)
	assert.Equal(t, "9", saved.Tag, "tag should come from the original tag@digest reference, not fall back to the RepoDigests-only placeholder")
}

func newImageUpdateNoRepoTagsServer(t *testing.T, imageID, localDigest string) *httptest.Server {
	t.Helper()

	return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/containers/json") {
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, []mobyContainer.Summary{})) {
				return
			}
			return
		}

		if strings.Contains(r.URL.Path, "/images/") && strings.HasSuffix(r.URL.Path, "/json") {
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, mobyImage.InspectResponse{
				ID:          imageID,
				RepoTags:    []string{},
				RepoDigests: []string{r.Host + "/valkey/valkey@" + localDigest},
			})) {
				return
			}
			return
		}
		http.NotFound(w, r)
	}))
}

func TestImageUpdateService_CheckImageUpdate_UsesRegistryFallback(t *testing.T) {
	db := setupImageUpdateTestDB(t)
	localDigest := digest.FromString("localdigest").String()
	remoteDigest := digest.FromString("remotedigest").String()

	server := newImageUpdateFallbackServer(t, "team/app:1.2.3", localDigest, remoteDigest)
	defer server.Close()

	serverURL, err := url.Parse(server.URL)
	require.NoError(t, err)
	imageRef := serverURL.Host + "/team/app:1.2.3"

	registryService := registryInternal.NewContainerRegistryService(registryInternal.ContainerRegistryServiceParams{
		DB: db,
		DockerClient: func(context.Context) (registryInternal.RegistryDaemonClient, error) {
			return &fakeRegistryDaemonClient{
				distributionInspectFn: func(ctx context.Context, imageRef string, options mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
					return mobyClient.DistributionInspectResult{}, errors.New("error response from daemon: Not Found")
				},
			}, nil
		},
		KVService:       kvInternal.NewKVService(db),
		SettingsService: newImageUpdateDefaultSettingsService(t),
		HTTPClient:      server.Client(),
	})

	dockerService := newImageUpdateTestDockerService(t, server)
	eventService := eventInternal.NewEventService(db, &config.Config{}, nil)
	svc := NewImageUpdateService(ImageUpdateServiceParams{
		DB:                  db,
		ActivityService:     activityInternal.NewActivityService(db, newImageUpdateDefaultSettingsService(t)),
		SettingsService:     newImageUpdateDefaultSettingsService(t),
		RegistryService:     registryService,
		DockerService:       dockerService,
		EventService:        eventService,
		NotificationService: newTestNotificationService(t, db),
	})

	result, err := svc.CheckImageUpdate(t.Context(), imageRef)
	require.NoError(t, err)
	require.NotNil(t, result)
	assert.True(t, result.HasUpdate)
	assert.Equal(t, "digest", result.UpdateType)
	assert.Equal(t, localDigest, result.CurrentDigest)
	assert.Equal(t, remoteDigest, result.LatestDigest)
	assert.Equal(t, "anonymous", result.AuthMethod)
	assert.Equal(t, serverURL.Host, result.AuthRegistry)
	assert.Empty(t, result.LatestVersion, "a failed config fetch keeps a digest-only result")
	assert.Nil(t, result.LatestCreated)

	var saved ImageUpdateRecord
	require.NoError(t, db.WithContext(t.Context()).Where("id = ?", "sha256:local-image-id").First(&saved).Error)
	assert.Equal(t, remoteDigest, kit.FromPtr(saved.LatestDigest))
}

func newImageUpdateConfigServer(t *testing.T, localDigest string, localLabels map[string]string, localCreated string) *httptest.Server {
	t.Helper()
	registryHandler := ggcrregistry.New()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			w.Header().Set("Content-Type", "application/json")
			assert.NoError(t, json.MarshalWrite(w, []mobyContainer.Summary{}))
		case strings.Contains(r.URL.Path, "/images/") && strings.HasSuffix(r.URL.Path, "/json"):
			w.Header().Set("Content-Type", "application/json")
			assert.NoError(t, json.MarshalWrite(w, map[string]any{
				"Id":          "sha256:local-image-id",
				"RepoTags":    []string{r.Host + "/team/app:latest"},
				"RepoDigests": []string{r.Host + "/team/app@" + localDigest},
				"Created":     localCreated,
				"Config":      map[string]any{"Labels": localLabels},
			}))
		default:
			registryHandler.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func TestImageUpdateService_CheckImageUpdate_DigestUpdateResolvesRemoteVersion(t *testing.T) {
	localCreated := time.Date(2026, 9, 1, 8, 0, 0, 0, time.UTC)
	remoteCreated := time.Date(2026, 10, 2, 9, 30, 0, 0, time.UTC)
	tests := []struct {
		localLabels        map[string]string
		wantLatestCreated  *time.Time
		remoteCreated      time.Time
		name               string
		wantCurrentVersion string
		wantLatestVersion  string
		remoteConfig       ggcrv1.Config
	}{
		{
			name:               "version labels",
			localLabels:        map[string]string{registryInternal.OCIImageVersionLabel: "2.3.6"},
			remoteConfig:       ggcrv1.Config{Labels: map[string]string{registryInternal.OCIImageVersionLabel: "2.3.7"}},
			remoteCreated:      remoteCreated,
			wantCurrentVersion: "2.3.6",
			wantLatestVersion:  "2.3.7",
			wantLatestCreated:  &remoteCreated,
		},
		{
			name:               "missing labels",
			wantCurrentVersion: "latest",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := setupImageUpdateTestDB(t)
			localDigest := digest.FromString("local-" + tt.name).String()
			server := newImageUpdateConfigServer(t, localDigest, tt.localLabels, localCreated.Format(time.RFC3339Nano))
			serverURL, err := url.Parse(server.URL)
			require.NoError(t, err)
			imageRef := serverURL.Host + "/team/app:latest"

			img, err := random.Image(64, 1)
			require.NoError(t, err)
			img, err = mutate.ConfigFile(img, &ggcrv1.ConfigFile{
				Architecture: "amd64",
				OS:           "linux",
				Created:      ggcrv1.Time{Time: tt.remoteCreated},
				Config:       tt.remoteConfig,
			})
			require.NoError(t, err)
			ref, err := name.ParseReference(imageRef)
			require.NoError(t, err)
			require.NoError(t, remote.Write(ref, img, remote.WithTransport(server.Client().Transport)))
			remoteDigest, err := img.Digest()
			require.NoError(t, err)

			registryService := registryInternal.NewContainerRegistryService(registryInternal.ContainerRegistryServiceParams{
				DB: db,
				DockerClient: func(context.Context) (registryInternal.RegistryDaemonClient, error) {
					return &fakeRegistryDaemonClient{
						distributionInspectFn: func(context.Context, string, mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
							return mobyClient.DistributionInspectResult{}, errors.New("error response from daemon: Not Found")
						},
					}, nil
				},
				KVService:       kvInternal.NewKVService(db),
				SettingsService: newImageUpdateDefaultSettingsService(t),
				HTTPClient:      server.Client(),
			})
			svc := NewImageUpdateService(ImageUpdateServiceParams{
				DB:                  db,
				ActivityService:     activityInternal.NewActivityService(db, newImageUpdateDefaultSettingsService(t)),
				SettingsService:     newImageUpdateDefaultSettingsService(t),
				RegistryService:     registryService,
				DockerService:       newImageUpdateTestDockerService(t, server),
				EventService:        eventInternal.NewEventService(db, &config.Config{}, nil),
				NotificationService: newTestNotificationService(t, db),
			})

			result, err := svc.CheckImageUpdate(t.Context(), imageRef)
			require.NoError(t, err)
			assert.True(t, result.HasUpdate)
			assert.Equal(t, UpdateTypeDigest, result.UpdateType)
			assert.Equal(t, remoteDigest.String(), result.LatestDigest)
			assert.Equal(t, tt.wantCurrentVersion, result.CurrentVersion)
			assert.Equal(t, tt.wantLatestVersion, result.LatestVersion)
			assert.Equal(t, tt.wantLatestCreated, result.LatestCreated)
			assert.Equal(t, &localCreated, result.CurrentCreated)

			var saved ImageUpdateRecord
			require.NoError(t, db.WithContext(t.Context()).Where("id = ?", "sha256:local-image-id").First(&saved).Error)
			assert.Equal(t, tt.wantLatestVersion, kit.FromPtr(saved.LatestVersion))
			assert.Equal(t, kit.FromPtr(tt.wantLatestCreated).Unix(), kit.FromPtr(saved.LatestCreated).Unix())
		})
	}
}

func TestBuildImageUpdateRecord_CarriesLatestOnlyForSameDigest(t *testing.T) {
	carriedCreated := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	carried := &ImageUpdateRecord{
		LatestVersion: new("2.3.7"),
		LatestDigest:  new("sha256:carried"),
		LatestCreated: &carriedCreated,
	}
	tests := []struct {
		wantLatestVersion *string
		wantLatestCreated *time.Time
		name              string
		latestDigest      string
	}{
		{name: "same digest", latestDigest: "sha256:carried", wantLatestVersion: new("2.3.7"), wantLatestCreated: &carriedCreated},
		{name: "failed check without digest", wantLatestVersion: new("2.3.7"), wantLatestCreated: &carriedCreated},
		{name: "changed digest", latestDigest: "sha256:moved"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			record := buildImageUpdateRecord("sha256:image", "team/app", "latest", &types.ImageUpdateResponse{
				UpdateType:   UpdateTypeDigest,
				LatestDigest: tt.latestDigest,
				Error:        "registry unavailable",
			}, false, nil, carried, nil)
			assert.Equal(t, tt.wantLatestVersion, record.LatestVersion)
			assert.Equal(t, tt.wantLatestCreated, record.LatestCreated)
		})
	}
}

func TestImageUpdateService_CheckImages_UsesRegistryFallback(t *testing.T) {
	db := setupImageUpdateTestDB(t)
	localDigest := digest.FromString("batchlocal").String()
	remoteDigest := digest.FromString("batchremote").String()

	server := newImageUpdateFallbackServer(t, "team/app:1.2.3", localDigest, remoteDigest)
	defer server.Close()

	serverURL, err := url.Parse(server.URL)
	require.NoError(t, err)
	imageRef := serverURL.Host + "/team/app:1.2.3"

	registryService := registryInternal.NewContainerRegistryService(registryInternal.ContainerRegistryServiceParams{
		DB: db,
		DockerClient: func(context.Context) (registryInternal.RegistryDaemonClient, error) {
			return &fakeRegistryDaemonClient{
				distributionInspectFn: func(ctx context.Context, imageRef string, options mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
					return mobyClient.DistributionInspectResult{}, errors.New("error response from daemon: <html><body><h1>403 Forbidden</h1> Request forbidden by administrative r" +
						"ules. </body></html>")
				},
			}, nil
		},
		KVService:       kvInternal.NewKVService(db),
		SettingsService: newImageUpdateDefaultSettingsService(t),
		HTTPClient:      server.Client(),
	})

	dockerService := newImageUpdateTestDockerService(t, server)
	eventService := eventInternal.NewEventService(db, &config.Config{}, nil)
	svc := NewImageUpdateService(ImageUpdateServiceParams{
		DB:                  db,
		ActivityService:     activityInternal.NewActivityService(db, newImageUpdateDefaultSettingsService(t)),
		SettingsService:     newImageUpdateDefaultSettingsService(t),
		RegistryService:     registryService,
		DockerService:       dockerService,
		EventService:        eventService,
		NotificationService: newTestNotificationService(t, db),
	})

	results, err := checkImages(t, t.Context(), svc, imageRef)
	require.NoError(t, err)
	require.Contains(t, results, imageRef)

	result := results[imageRef]
	require.NotNil(t, result)
	assert.True(t, result.HasUpdate)
	assert.Equal(t, localDigest, result.CurrentDigest)
	assert.Equal(t, remoteDigest, result.LatestDigest)
	assert.Equal(t, "anonymous", result.AuthMethod)
	assert.Equal(t, serverURL.Host, result.AuthRegistry)

	var saved ImageUpdateRecord
	require.NoError(t, db.WithContext(t.Context()).Where("id = ?", "sha256:local-image-id").First(&saved).Error)
	assert.Equal(t, remoteDigest, kit.FromPtr(saved.LatestDigest))
}

func TestImageUpdateService_CheckImagesCompletesActivityAfterRequestContextCanceled(t *testing.T) {
	db := setupImageUpdateTestDB(t)
	require.NoError(t, db.AutoMigrate(&activityInternal.Activity{}, &activityInternal.ActivityMessage{}))

	settingsService := newImageUpdateDefaultSettingsService(t)
	activityService := activityInternal.NewActivityService(db, settingsService)
	svc := NewImageUpdateService(ImageUpdateServiceParams{
		DB:                  db,
		EventService:        eventInternal.NewEventService(db, &config.Config{}, nil),
		SettingsService:     settingsService,
		RegistryService:     newImageUpdateTestRegistryService(t, db, nil),
		NotificationService: newTestNotificationService(t, db),
		ActivityService:     activityService,
	})

	for range 5 {
		require.NoError(t, svc.registryLimiter.Acquire(t.Context(), "docker.io"))
	}

	startCheckWorkflow(t, svc)
	ctx, cancel := context.WithCancel(t.Context())
	errCh := make(chan error, 1)
	go func() {
		_, err := svc.CheckImages(ctx, types.ImageUpdateCheckRequest{ImageRefs: []string{"nginx:latest"}}, nil)
		errCh <- err
	}()

	var localActivity activityInternal.Activity
	require.Eventually(t, func() bool {
		return db.Where("type = ?", types.ActivityTypeImageUpdateCheck).First(&localActivity).Error == nil
	}, 5*time.Second, 10*time.Millisecond)

	cancel()

	select {
	case err := <-errCh:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(5 * time.Second):
		require.FailNow(t, "timed out waiting for image update check to return")
	}

	// The durable check outlives the request and still finalizes its activity.
	for range 5 {
		svc.registryLimiter.Release("docker.io")
	}
	require.Eventually(t, func() bool {
		if err := db.First(&localActivity, "id = ?", localActivity.ID).Error; err != nil {
			return false
		}
		return localActivity.Status == types.ActivityStatusFailed
	}, 15*time.Second, 10*time.Millisecond)
	assert.NotNil(t, localActivity.EndedAt)
}

func TestImageUpdateService_CheckImagesPanicFailsOnlyThatImage(t *testing.T) {
	db := setupImageUpdateTestDB(t)
	require.NoError(t, db.AutoMigrate(&activityInternal.Activity{}, &activityInternal.ActivityMessage{}))

	settingsService := newImageUpdateTestSettingsService(t, "30", "30")
	activityService := activityInternal.NewActivityService(db, settingsService)
	dockerServer := newImageUpdateRegistryOnlyServer(t, "team/app:1.2.3", digest.FromString("unused").String())
	defer dockerServer.Close()
	registryService := registryInternal.NewContainerRegistryService(registryInternal.ContainerRegistryServiceParams{
		DB: db,
		DockerClient: func(context.Context) (registryInternal.RegistryDaemonClient, error) {
			return &fakeRegistryDaemonClient{
				distributionInspectFn: func(ctx context.Context, imageRef string, options mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
					panic("registry check exploded")
				},
			}, nil
		},
		KVService:       kvInternal.NewKVService(db),
		SettingsService: newImageUpdateDefaultSettingsService(t),
	})

	svc := NewImageUpdateService(ImageUpdateServiceParams{
		DB:              db,
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		SettingsService: settingsService,
		RegistryService: registryService,
		DockerService: dockerInternal.NewDockerClientService(t.Context(), nil, settingsService, dockerInternal.ClientServiceOptions{}).WithClient(newImageUpdateTestDockerClient(
			t,
			dockerServer,
		)),
		NotificationService: newTestNotificationService(t, db),
		ActivityService:     activityService,
	})

	results, err := checkImages(t, t.Context(), svc, "registry.example.com/team/app:1.2.3")
	require.NoError(t, err)
	require.Contains(t, results["registry.example.com/team/app:1.2.3"].Error, "task panicked: registry check exploded")

	var localActivity activityInternal.Activity
	require.Eventually(t, func() bool {
		return db.Where("type = ?", types.ActivityTypeImageUpdateCheck).First(&localActivity).Error == nil && localActivity.EndedAt != nil
	}, 5*time.Second, 10*time.Millisecond)
	require.Equal(t, types.ActivityStatusFailed, localActivity.Status)
	require.Contains(t, localActivity.LatestMessage, "1 errors")
}

func TestImageUpdateService_CheckImages_UsesDockerHubCredentialsOnFirstAttempt(t *testing.T) {
	db := setupImageUpdateRegistryTestDB(t)
	require.NoError(t, db.AutoMigrate(
		&ImageUpdateRecord{},
		&eventInternal.Event{},
		&testProjectRow{},
		&settingsInternal.SettingVariable{},
		&registryInternal.ContainerRegistry{},
		&activityInternal.Activity{},
		&activityInternal.ActivityMessage{},
	))
	createImageUpdateTestPullRegistry(t, db, "https://index.docker.io/v1/", "docker-user", "docker-token")

	localDigest := digest.FromString("batchlocal-rate-limit").String()
	remoteDigest := digest.FromString("batchremote-rate-limit").String()

	server := newImageUpdateFallbackServer(t, "library/registry:3", localDigest, remoteDigest)
	defer server.Close()

	var calls int
	registryService := registryInternal.NewContainerRegistryService(registryInternal.ContainerRegistryServiceParams{
		DB: db,
		DockerClient: func(context.Context) (registryInternal.RegistryDaemonClient, error) {
			return &fakeRegistryDaemonClient{
				distributionInspectFn: func(ctx context.Context, imageRef string, options mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
					calls++
					assert.Equal(t, "docker.io/library/registry:3", imageRef)

					authCfg := decodeImageUpdateRegistryAuth(t, options.EncodedRegistryAuth)
					assert.Equal(t, "docker-user", authCfg.Username)
					assert.Equal(t, "docker-token", authCfg.Password)
					assert.Equal(t, "https://index.docker.io/v1/", authCfg.ServerAddress)

					return mobyClient.DistributionInspectResult{
						Descriptor: v1.Descriptor{
							Digest: digest.Digest(remoteDigest),
						},
					}, nil
				},
			}, nil
		},
		KVService:       kvInternal.NewKVService(db),
		SettingsService: newImageUpdateDefaultSettingsService(t),
	})

	dockerService := newImageUpdateTestDockerService(t, server)
	eventService := eventInternal.NewEventService(db, &config.Config{}, nil)
	svc := NewImageUpdateService(ImageUpdateServiceParams{
		DB:                  db,
		ActivityService:     activityInternal.NewActivityService(db, newImageUpdateDefaultSettingsService(t)),
		SettingsService:     newImageUpdateDefaultSettingsService(t),
		RegistryService:     registryService,
		DockerService:       dockerService,
		EventService:        eventService,
		NotificationService: newTestNotificationService(t, db),
	})

	results, err := checkImages(t, t.Context(), svc, "docker.io/library/registry:3")
	require.NoError(t, err)
	require.Contains(t, results, "docker.io/library/registry:3")

	result := results["docker.io/library/registry:3"]
	require.NotNil(t, result)
	assert.True(t, result.HasUpdate)
	assert.Equal(t, 1, calls)
	assert.Equal(t, localDigest, result.CurrentDigest)
	assert.Equal(t, remoteDigest, result.LatestDigest)
	assert.Equal(t, "credential", result.AuthMethod)
	assert.Equal(t, "docker-user", result.AuthUsername)
	assert.Equal(t, "docker.io", result.AuthRegistry)
	assert.True(t, result.UsedCredential)
}

func TestImageUpdateService_CheckImages_ReportsNotPulledWhenLocalImageMissing(t *testing.T) {
	db := setupImageUpdateTestDB(t)
	remoteDigest := digest.FromString("registry-only-remote").String()

	server := newImageUpdateRegistryOnlyServer(t, "library/nginx:alpine", remoteDigest)
	defer server.Close()

	serverURL, err := url.Parse(server.URL)
	require.NoError(t, err)
	imageRef := serverURL.Host + "/library/nginx:alpine"

	registryService := registryInternal.NewContainerRegistryService(registryInternal.ContainerRegistryServiceParams{
		DB: db,
		DockerClient: func(context.Context) (registryInternal.RegistryDaemonClient, error) {
			return &fakeRegistryDaemonClient{
				distributionInspectFn: func(ctx context.Context, imageRef string, options mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
					return mobyClient.DistributionInspectResult{}, errors.New("error response from daemon: Not Found")
				},
			}, nil
		},
		KVService:       kvInternal.NewKVService(db),
		SettingsService: newImageUpdateDefaultSettingsService(t),
		HTTPClient:      server.Client(),
	})

	dockerService := newImageUpdateTestDockerService(t, server)
	eventService := eventInternal.NewEventService(db, &config.Config{}, nil)
	svc := NewImageUpdateService(ImageUpdateServiceParams{
		DB:                  db,
		ActivityService:     activityInternal.NewActivityService(db, newImageUpdateDefaultSettingsService(t)),
		SettingsService:     newImageUpdateDefaultSettingsService(t),
		RegistryService:     registryService,
		DockerService:       dockerService,
		EventService:        eventService,
		NotificationService: newTestNotificationService(t, db),
	})

	results, err := checkImages(t, t.Context(), svc, imageRef)
	require.NoError(t, err)
	require.Contains(t, results, imageRef)
	require.NotNil(t, results[imageRef])
	assert.Empty(t, results[imageRef].Error)
	assert.False(t, results[imageRef].HasUpdate)
	assert.Equal(t, UpdateTypeNotPulled, results[imageRef].UpdateType)
	assert.Equal(t, remoteDigest, results[imageRef].LatestDigest)

	var saved ImageUpdateRecord
	repository := serverURL.Host + "/library/nginx"
	require.NoError(t, db.WithContext(t.Context()).Where("id = ?", fmt.Sprintf("ref::%s@alpine", strings.ToLower(strings.TrimSpace(repository)))).First(&saved).Error)
	assert.Equal(t, repository, saved.Repository)
	assert.Equal(t, "alpine", saved.Tag)
	assert.False(t, saved.HasUpdate)
	assert.Equal(t, UpdateTypeNotPulled, saved.UpdateType)
	assert.Nil(t, saved.LastError)
}

func TestImageUpdateService_SaveUpdateResultWithSnapshot_PersistsRegistryOnlySuccessWithSyntheticID(t *testing.T) {
	db := setupImageUpdateTestDB(t)
	remoteDigest := digest.FromString("registry-only-success-remote").String()

	server := newImageUpdateRegistryOnlyServer(t, "library/nginx:alpine", remoteDigest)
	defer server.Close()

	serverURL, err := url.Parse(server.URL)
	require.NoError(t, err)
	imageRef := serverURL.Host + "/library/nginx:alpine"

	dockerService := newImageUpdateTestDockerService(t, server)
	svc := NewImageUpdateService(ImageUpdateServiceParams{
		DB:                  db,
		EventService:        eventInternal.NewEventService(db, &config.Config{}, nil),
		ActivityService:     activityInternal.NewActivityService(db, newImageUpdateDefaultSettingsService(t)),
		SettingsService:     newImageUpdateDefaultSettingsService(t),
		RegistryService:     newImageUpdateTestRegistryService(t, db, dockerService),
		DockerService:       dockerService,
		NotificationService: newTestNotificationService(t, db),
	})
	result := &types.ImageUpdateResponse{
		HasUpdate:      true,
		UpdateType:     "digest",
		CurrentVersion: "alpine",
		LatestVersion:  "alpine",
		CurrentDigest:  digest.FromString("registry-only-success-local").String(),
		LatestDigest:   remoteDigest,
		CheckTime:      time.Now(),
		ResponseTimeMs: 25,
	}

	require.NoError(t, svc.saveUpdateResultWithSnapshot(t.Context(), imageRef, result, nil))

	var saved ImageUpdateRecord
	repository := serverURL.Host + "/library/nginx"
	require.NoError(t, db.WithContext(t.Context()).Where("id = ?", fmt.Sprintf("ref::%s@alpine", strings.ToLower(strings.TrimSpace(repository)))).First(&saved).Error)
	assert.Equal(t, repository, saved.Repository)
	assert.Equal(t, "alpine", saved.Tag)
	assert.True(t, saved.HasUpdate)
	assert.Equal(t, remoteDigest, kit.FromPtr(saved.LatestDigest))
	assert.Nil(t, saved.LastError)
}

func TestImageUpdateService_MarkImageRefUpToDateAfterPull_ClearsMatchingRecordsAndPersistsCurrentImage(t *testing.T) {
	db := setupImageUpdateTestDB(t)
	localDigest := digest.FromString("mark-up-to-date-local").String()
	remoteDigest := digest.FromString("mark-up-to-date-remote").String()

	server := newImageUpdateFallbackServer(t, "team/app:1.2.3", localDigest, remoteDigest)
	defer server.Close()

	serverURL, err := url.Parse(server.URL)
	require.NoError(t, err)
	imageRef := serverURL.Host + "/team/app:1.2.3"
	repository := serverURL.Host + "/team/app"

	now := time.Now().UTC().Add(-time.Hour)

	// Real sha256 records for OTHER containers running the old image — must not be cleared.
	require.NoError(t, db.Create(&ImageUpdateRecord{
		ID:             "sha256:old-full",
		Repository:     repository,
		Tag:            "1.2.3",
		HasUpdate:      true,
		UpdateType:     UpdateTypeDigest,
		CurrentVersion: "1.2.3",
		CheckTime:      now,
	}).Error)
	require.NoError(t, db.Create(&ImageUpdateRecord{
		ID:             "sha256:old-short",
		Repository:     "team/app",
		Tag:            "1.2.3",
		HasUpdate:      true,
		UpdateType:     UpdateTypeDigest,
		CurrentVersion: "1.2.3",
		CheckTime:      now.Add(time.Minute),
	}).Error)

	// Synthetic ref:: record — must be cleared when new image is pulled.
	syntheticID := "ref::" + repository + "@1.2.3"
	require.NoError(t, db.Create(&ImageUpdateRecord{
		ID:             syntheticID,
		Repository:     repository,
		Tag:            "1.2.3",
		HasUpdate:      true,
		UpdateType:     UpdateTypeDigest,
		CurrentVersion: "1.2.3",
		CheckTime:      now,
	}).Error)

	// Project preview rows for the same source reference: a digest preview is
	// satisfied by the pull, a pending tag move is not.
	oldDigest := "sha256:old-project"
	require.NoError(t, db.Create(&ImageUpdateRecord{
		ID:             "project::proj::web",
		ProjectID:      "proj",
		ServiceName:    "web",
		Repository:     repository,
		Tag:            "1.2.3",
		HasUpdate:      true,
		UpdateType:     UpdateTypeDigest,
		CurrentVersion: "1.2.3",
		LatestVersion:  new("1.2.3"),
		CurrentDigest:  &oldDigest,
		LatestDigest:   &localDigest,
		CheckTime:      now,
	}).Error)
	require.NoError(t, db.Create(&ImageUpdateRecord{
		ID:             "project::proj::api",
		ProjectID:      "proj",
		ServiceName:    "api",
		Repository:     repository,
		Tag:            "1.2.3",
		HasUpdate:      true,
		UpdateType:     "tag",
		CurrentVersion: "1.2.3",
		LatestVersion:  new("1.3.0"),
		CheckTime:      now,
	}).Error)
	newerDigest := digest.FromString("mark-up-to-date-newer").String()
	require.NoError(t, db.Create(&ImageUpdateRecord{
		ID:             "project::proj::worker",
		ProjectID:      "proj",
		ServiceName:    "worker",
		Repository:     repository,
		Tag:            "1.2.3",
		HasUpdate:      true,
		UpdateType:     UpdateTypeDigest,
		CurrentVersion: "1.2.3",
		CurrentDigest:  &oldDigest,
		LatestDigest:   &newerDigest,
		CheckTime:      now,
	}).Error)
	require.NoError(t, db.Create(&ImageUpdateRecord{
		ID:          "project::proj::broken",
		ProjectID:   "proj",
		ServiceName: "broken",
		Repository:  repository,
		Tag:         "1.2.3",
		LastError:   new("registry unreachable"),
		CheckTime:   now,
	}).Error)

	settingsService := newImageUpdateDefaultSettingsService(t)
	dockerService := newImageUpdateTestDockerService(t, server)
	svc := NewImageUpdateService(ImageUpdateServiceParams{
		DB:              db,
		EventService:    eventInternal.NewEventService(db, &config.Config{}, nil),
		ActivityService: activityInternal.NewActivityService(db, settingsService),
		SettingsService: settingsService,
		RegistryService: registryInternal.NewContainerRegistryService(registryInternal.ContainerRegistryServiceParams{
			DB: db,
			DockerClient: func(ctx context.Context) (registryInternal.RegistryDaemonClient, error) {
				return dockerService.GetClient(ctx)
			},
			KVService:       kvInternal.NewKVService(db),
			SettingsService: settingsService,
		}),
		DockerService:       dockerService,
		NotificationService: newTestNotificationService(t, db),
	})

	require.NoError(t, svc.MarkImageRefUpToDateAfterPull(t.Context(), imageRef))

	var projectDigestRecord ImageUpdateRecord
	require.NoError(t, db.WithContext(t.Context()).Where("id = ?", "project::proj::web").First(&projectDigestRecord).Error)
	assert.False(t, projectDigestRecord.HasUpdate, "project digest preview must be refreshed after pull")
	assert.Equal(t, localDigest, kit.FromPtr(projectDigestRecord.CurrentDigest))
	assert.Equal(t, localDigest, kit.FromPtr(projectDigestRecord.LatestDigest))
	assert.True(t, projectDigestRecord.CheckTime.After(now))

	var projectTagRecord ImageUpdateRecord
	require.NoError(t, db.WithContext(t.Context()).Where("id = ?", "project::proj::api").First(&projectTagRecord).Error)
	assert.True(t, projectTagRecord.HasUpdate, "project tag preview is not satisfied by pulling the same tag")
	assert.Equal(t, "1.3.0", kit.FromPtr(projectTagRecord.LatestVersion))

	var projectNewerRecord ImageUpdateRecord
	require.NoError(t, db.WithContext(t.Context()).Where("id = ?", "project::proj::worker").First(&projectNewerRecord).Error)
	assert.True(t, projectNewerRecord.HasUpdate, "a preview targeting a digest other than the pulled one is kept")
	assert.Equal(t, newerDigest, kit.FromPtr(projectNewerRecord.LatestDigest))

	var projectFailedRecord ImageUpdateRecord
	require.NoError(t, db.WithContext(t.Context()).Where("id = ?", "project::proj::broken").First(&projectFailedRecord).Error)
	assert.Equal(t, "registry unreachable", kit.FromPtr(projectFailedRecord.LastError), "a failed preview check is not cleared by a pull")

	// Sha256 records for old images that other containers are still running must stay HasUpdate=true.
	var fullRecord ImageUpdateRecord
	require.NoError(t, db.WithContext(t.Context()).Where("id = ?", "sha256:old-full").First(&fullRecord).Error)
	assert.True(t, fullRecord.HasUpdate, "sha256 record for old image still in use must not be cleared")

	var shortRecord ImageUpdateRecord
	require.NoError(t, db.WithContext(t.Context()).Where("id = ?", "sha256:old-short").First(&shortRecord).Error)
	assert.True(t, shortRecord.HasUpdate, "sha256 record for old image still in use must not be cleared")

	// Synthetic ref:: record must be cleared since a fresh image was pulled.
	var synthRecord ImageUpdateRecord
	require.NoError(t, db.WithContext(t.Context()).Where("id = ?", syntheticID).First(&synthRecord).Error)
	assert.False(t, synthRecord.HasUpdate, "synthetic ref:: record must be cleared after pull")

	// The newly pulled image record must be saved as up-to-date.
	var currentRecord ImageUpdateRecord
	require.NoError(t, db.WithContext(t.Context()).Where("id = ?", "sha256:local-image-id").First(&currentRecord).Error)
	assert.False(t, currentRecord.HasUpdate)
	assert.Equal(t, repository, currentRecord.Repository)
	assert.Equal(t, "1.2.3", currentRecord.Tag)
	assert.Equal(t, localDigest, kit.FromPtr(currentRecord.CurrentDigest))
	assert.Equal(t, localDigest, kit.FromPtr(currentRecord.LatestDigest))
	assert.Equal(t, "1.2.3", currentRecord.CurrentVersion)
	require.NotNil(t, currentRecord.LatestVersion)
	assert.Equal(t, "1.2.3", *currentRecord.LatestVersion)
}

// TestNotificationSentReset tests that notification_sent resets when update state changes
func TestImageUpdateService_NotificationSentReset(t *testing.T) {
	db := setupImageUpdateTestDB(t)

	imageID := "sha256:test456"
	repo := "docker.io/library/redis"
	tag := "alpine"

	tests := []struct {
		existingRecord   *ImageUpdateRecord
		newResult        *types.ImageUpdateResponse
		name             string
		reason           string
		expectNotifReset bool
	}{
		{
			name: "digest changed - should reset",
			existingRecord: &ImageUpdateRecord{
				ID:               imageID,
				Repository:       repo,
				Tag:              tag,
				HasUpdate:        true,
				UpdateType:       "digest",
				CurrentVersion:   "7.0",
				LatestDigest:     new("sha256:old"),
				NotificationSent: true,
			},
			newResult: &types.ImageUpdateResponse{
				HasUpdate:      true,
				UpdateType:     "digest",
				CurrentVersion: "7.0",
				LatestDigest:   "sha256:new",
				CheckTime:      time.Now(),
				ResponseTimeMs: 50,
			},
			expectNotifReset: true,
			reason:           "digest changed from old to new",
		},
		{
			name: "version changed - should reset",
			existingRecord: &ImageUpdateRecord{
				ID:               imageID,
				Repository:       repo,
				Tag:              tag,
				HasUpdate:        true,
				UpdateType:       "tag",
				CurrentVersion:   "7.0",
				LatestVersion:    new("7.0.1"),
				NotificationSent: true,
			},
			newResult: &types.ImageUpdateResponse{
				HasUpdate:      true,
				UpdateType:     "tag",
				CurrentVersion: "7.0",
				LatestVersion:  "7.0.2",
				CheckTime:      time.Now(),
				ResponseTimeMs: 50,
			},
			expectNotifReset: true,
			reason:           "version changed from 7.0.1 to 7.0.2",
		},
		{
			name: "update state changed - should reset",
			existingRecord: &ImageUpdateRecord{
				ID:               imageID,
				Repository:       repo,
				Tag:              tag,
				HasUpdate:        false,
				UpdateType:       "digest",
				CurrentVersion:   "7.0",
				NotificationSent: true,
			},
			newResult: &types.ImageUpdateResponse{
				HasUpdate:      true,
				UpdateType:     "digest",
				CurrentVersion: "7.0",
				CheckTime:      time.Now(),
				ResponseTimeMs: 50,
			},
			expectNotifReset: true,
			reason:           "HasUpdate changed from false to true",
		},
		{
			name: "nothing changed - should keep flag",
			existingRecord: &ImageUpdateRecord{
				ID:               imageID,
				Repository:       repo,
				Tag:              tag,
				HasUpdate:        true,
				UpdateType:       "digest",
				CurrentVersion:   "7.0",
				LatestDigest:     new("sha256:same"),
				LatestVersion:    new("7.0.1"),
				NotificationSent: true,
			},
			newResult: &types.ImageUpdateResponse{
				HasUpdate:      true,
				UpdateType:     "digest",
				CurrentVersion: "7.0",
				LatestDigest:   "sha256:same",
				LatestVersion:  "7.0.1",
				CheckTime:      time.Now(),
				ResponseTimeMs: 50,
			},
			expectNotifReset: false,
			reason:           "nothing changed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Clean up any existing record
			db.Exec("DELETE FROM image_updates WHERE id = ?", imageID)

			// Insert existing record
			err := db.Create(tt.existingRecord).Error
			require.NoError(t, err)

			// Verify it was marked as notified
			var check ImageUpdateRecord
			err = db.First(&check, "id = ?", imageID).Error
			require.NoError(t, err)
			assert.True(t, check.NotificationSent, "existing record should be marked as notified")

			require.NoError(t, savePreparedUpdateResultWithTx(db.DB, imageID, repo, tag, tt.newResult))

			// Verify the result
			var updated ImageUpdateRecord
			err = db.First(&updated, "id = ?", imageID).Error
			require.NoError(t, err)

			if tt.expectNotifReset {
				assert.False(t, updated.NotificationSent, "notification_sent should be reset because: %s", tt.reason)
			} else {
				assert.True(t, updated.NotificationSent, "notification_sent should be preserved because: %s", tt.reason)
			}
		})
	}
}

func TestImageUpdateService_RateLimitErrorPreservesPreviousResult(t *testing.T) {
	db := setupImageUpdateTestDB(t)

	imageID := "sha256:ratelimit1"
	repo := "docker.io/library/nginx"
	tag := "latest"
	checkTime := time.Now().Add(-1 * time.Hour).UTC().Truncate(time.Second)

	tests := []struct {
		name            string
		resultError     string
		expectPreserved bool
	}{
		{
			name:            "rate limit error preserves previous good record",
			resultError:     "registry manifest inspect failed for docker.io/library/nginx:latest: manifest request failed with status: 429",
			expectPreserved: true,
		},
		{
			name:            "non-rate-limit error overwrites previous good record",
			resultError:     "registry manifest inspect failed for docker.io/library/nginx:latest: manifest unknown",
			expectPreserved: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db.Exec("DELETE FROM image_updates WHERE id = ?", imageID)

			existing := &ImageUpdateRecord{
				ID:             imageID,
				Repository:     repo,
				Tag:            tag,
				HasUpdate:      false,
				CurrentVersion: tag,
				CurrentDigest:  new("sha256:current"),
				LatestDigest:   new("sha256:current"),
				CheckTime:      checkTime,
			}
			require.NoError(t, db.Create(existing).Error)

			result := &types.ImageUpdateResponse{
				Error:     tt.resultError,
				CheckTime: time.Now(),
			}
			require.NoError(t, savePreparedUpdateResultWithTx(db.DB, imageID, repo, tag, result))

			var saved ImageUpdateRecord
			require.NoError(t, db.First(&saved, "id = ?", imageID).Error)

			if tt.expectPreserved {
				assert.Nil(t, saved.LastError, "previous good record should be preserved")
				assert.Equal(t, "sha256:current", kit.FromPtr(saved.LatestDigest))
				assert.Equal(t, checkTime, saved.CheckTime.UTC())
			} else {
				assert.Equal(t, tt.resultError, kit.FromPtr(saved.LastError))
				assert.Nil(t, saved.LatestDigest)
			}
		})
	}
}

func TestSavePreparedUpdateResult_TracksLatestSeenAt(t *testing.T) {
	db := setupImageUpdateTestDB(t)
	imageID := "sha256:seen"
	repo := "docker.io/library/nginx"
	tag := "latest"
	firstSeen := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	save := func(checkTime time.Time, hasUpdate bool, latestDigest, checkErr string) ImageUpdateRecord {
		t.Helper()
		require.NoError(t, savePreparedUpdateResultWithTx(db.DB, imageID, repo, tag, &types.ImageUpdateResponse{
			HasUpdate:     hasUpdate,
			UpdateType:    UpdateTypeDigest,
			CurrentDigest: "sha256:current",
			LatestDigest:  latestDigest,
			Error:         checkErr,
			CheckTime:     checkTime,
		}))
		var saved ImageUpdateRecord
		require.NoError(t, db.First(&saved, "id = ?", imageID).Error)
		return saved
	}

	saved := save(firstSeen, true, "sha256:new", "")
	require.NotNil(t, saved.LatestSeenAt, "a new update records when it was first seen")
	assert.Equal(t, firstSeen, saved.LatestSeenAt.UTC())

	saved = save(firstSeen.Add(time.Hour), true, "sha256:new", "")
	require.NotNil(t, saved.LatestSeenAt)
	assert.Equal(t, firstSeen, saved.LatestSeenAt.UTC(), "an unchanged recheck keeps the first-seen time")

	saved = save(firstSeen.Add(90*time.Minute), false, "", "registry unavailable")
	require.NotNil(t, saved.LatestSeenAt)
	assert.Equal(t, firstSeen, saved.LatestSeenAt.UTC(), "a failed check keeps the first-seen time")
	assert.Equal(t, new("sha256:new"), saved.LatestDigest, "a failed check keeps the last target")

	saved = save(firstSeen.Add(100*time.Minute), true, "sha256:new", "")
	require.NotNil(t, saved.LatestSeenAt)
	assert.Equal(t, firstSeen, saved.LatestSeenAt.UTC(), "the same target after a failed check keeps the first-seen time")

	changed := firstSeen.Add(2 * time.Hour)
	saved = save(changed, true, "sha256:newer", "")
	require.NotNil(t, saved.LatestSeenAt)
	assert.Equal(t, changed, saved.LatestSeenAt.UTC(), "a new digest restarts the clock")

	saved = save(changed.Add(time.Hour), false, "sha256:current", "")
	assert.Nil(t, saved.LatestSeenAt, "no pending update clears the first-seen time")
}

// TestGetUnnotifiedUpdates tests retrieving updates that haven't been notified
func TestImageUpdateService_GetUnnotifiedUpdates(t *testing.T) {
	ctx := t.Context()
	db := setupImageUpdateTestDB(t)
	svc := &ImageUpdateService{db: db}

	// Create test records
	records := []ImageUpdateRecord{
		{
			ID:               "sha256:img1",
			Repository:       "nginx",
			Tag:              "latest",
			HasUpdate:        true,
			NotificationSent: false,
		},
		{
			ID:               "sha256:img2",
			Repository:       "redis",
			Tag:              "alpine",
			HasUpdate:        true,
			NotificationSent: true, // Already notified
		},
		{
			ID:               "sha256:img3",
			Repository:       "postgres",
			Tag:              "14",
			HasUpdate:        false, // No update
			NotificationSent: false,
		},
		{
			ID:               "sha256:img4",
			Repository:       "traefik",
			Tag:              "latest",
			HasUpdate:        true,
			NotificationSent: false,
		},
	}

	for _, rec := range records {
		err := db.Create(&rec).Error
		require.NoError(t, err)
	}

	// Get unnotified updates
	unnotified, err := svc.GetUnnotifiedUpdates(ctx)
	require.NoError(t, err)

	// Should only return img1 and img4 (has_update=true AND notification_sent=false)
	assert.Len(t, unnotified, 2, "should return 2 unnotified updates")
	assert.Contains(t, unnotified, "sha256:img1")
	assert.Contains(t, unnotified, "sha256:img4")
	assert.NotContains(t, unnotified, "sha256:img2", "img2 already notified")
	assert.NotContains(t, unnotified, "sha256:img3", "img3 has no update")
}

func TestImageUpdateService_MarkUpdatesAsNotified(t *testing.T) {
	db := setupImageUpdateTestDB(t)
	svc := &ImageUpdateService{db: db}
	pending := []*ImageUpdateRecord{
		{ID: "unchanged"},
		{ID: "rechecked"},
		{ID: "changed-digest"},
		{ID: "changed-version", LatestVersion: new("")},
	}
	for i := range notificationUpdateBatchSize {
		pending = append(pending, &ImageUpdateRecord{
			ID:            fmt.Sprintf("sha256:img%d", i),
			CheckTime:     time.Unix(100, 0).UTC(),
			LatestDigest:  new("sha256:latest"),
			LatestVersion: new("v2"),
		})
	}
	require.NoError(t, db.CreateInBatches(pending, 25).Error)
	require.NoError(t, db.Create(&ImageUpdateRecord{ID: "excluded"}).Error)

	// These rows changed while the notification was in flight.
	require.NoError(t, db.Model(&ImageUpdateRecord{}).Where("id = ?", "rechecked").Update("check_time", time.Now()).Error)
	require.NoError(t, db.Model(&ImageUpdateRecord{}).Where("id = ?", "changed-digest").Update("latest_digest", "").Error)
	require.NoError(t, db.Model(&ImageUpdateRecord{}).Where("id = ?", "changed-version").Update("latest_version", nil).Error)

	updates := 0
	require.NoError(t, db.Callback().Update().After("gorm:update").Register("count_updates", func(*gorm.DB) {
		updates++
	}))
	require.NoError(t, svc.MarkUpdatesAsNotified(t.Context(), pending))
	assert.Equal(t, 2, updates)

	var remaining []string
	require.NoError(t, db.Model(&ImageUpdateRecord{}).Where("notification_sent = ?", false).Pluck("id", &remaining).Error)
	assert.ElementsMatch(t, []string{"excluded", "rechecked", "changed-digest", "changed-version"}, remaining)
}

func TestImageUpdateService_CleanupOrphanedRecordsKeepsRefRecords(t *testing.T) {
	db := setupImageUpdateTestDB(t)
	server := newImageUpdateDiscoveryServer(t, []mobyImage.Summary{{ID: "sha256:present"}}, nil)
	t.Cleanup(server.Close)
	svc := &ImageUpdateService{
		db:            db,
		dockerService: newImageUpdateTestDockerService(t, server),
	}
	for _, id := range []string{"sha256:present", "sha256:gone", "ref::docker.io/library/nginx@latest"} {
		require.NoError(t, db.Create(&ImageUpdateRecord{
			ID:         id,
			Repository: "test/repo",
			Tag:        "latest",
		}).Error)
	}

	require.NoError(t, svc.CleanupOrphanedRecords(t.Context()))

	var ids []string
	require.NoError(t, db.Model(&ImageUpdateRecord{}).Pluck("id", &ids).Error)
	assert.ElementsMatch(t, []string{"sha256:present", "ref::docker.io/library/nginx@latest"}, ids)
}

// TestImageUpdateService_SendBatchNotifications_DetachesCanceledContext guards the
// regression where completeImageUpdateActivity cancels the activity-tracked
// ctx before the batch notification step runs, killing the unnotified-updates query
// with "context canceled" so notifications were never dispatched (issue #2920).
// newImageUpdateNotificationDockerService stubs the container listing
// the notification flush uses to resolve current update-check eligibility.
func newImageUpdateNotificationDockerService(t *testing.T, containers []mobyContainer.Summary) *dockerInternal.DockerClientService {
	t.Helper()
	server := newImageUpdateDiscoveryServer(t, nil, containers)
	t.Cleanup(server.Close)
	return newImageUpdateTestDockerService(t, server)
}

func newImageUpdateGenericWebhookProvider(t *testing.T, db *database.DB) *atomic.Int32 {
	t.Helper()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)
	require.NoError(t, db.Create(&notificationInternal.NotificationSettings{
		Provider: notifications.NotificationProviderGeneric,
		Enabled:  true,
		Config:   database.JSON{"webhookUrl": server.URL, "method": "POST", "contentType": "application/json"},
	}).Error)
	return &calls
}

// TestImageUpdateService_SendBatchNotifications_FiltersByUpdateCheckEligibility
// covers issue #3532: containers excluded from automatic installation keep
// receiving notifications, while the update-check label, stale container
// records, and images used only by opted-out containers are held back.
func TestImageUpdateService_SendBatchNotifications_FiltersByUpdateCheckEligibility(t *testing.T) {
	db := setupImageUpdateTestDB(t)
	require.NoError(t, db.AutoMigrate(&notificationInternal.NotificationSettings{}))
	calls := newImageUpdateGenericWebhookProvider(t, db)

	containers := []mobyContainer.Summary{
		{ID: "install-excluded", ImageID: "sha256:install-excluded", Image: "test/install-excluded:latest", Labels: map[string]string{labels.LabelUpdater: "false"}},
		{ID: "unmonitored", ImageID: "sha256:unmonitored", Image: "test/unmonitored:latest", Labels: map[string]string{imageref.UpdateCheckLabel: "false"}},
		{ID: "shared-unmonitored", ImageID: "sha256:shared", Image: "test/shared:latest", Labels: map[string]string{imageref.UpdateCheckLabel: "false"}},
		{ID: "shared-monitored", ImageID: "sha256:shared", Image: "test/shared:latest", Labels: map[string]string{labels.LabelUpdater: "false"}},
		{ID: "ref-only-unmonitored", ImageID: "sha256:rebuilt", Image: "test/ref-only:2.0", Labels: map[string]string{imageref.UpdateCheckLabel: "false"}},
	}
	notif := newTestNotificationService(t, db)
	dockerService := newImageUpdateNotificationDockerService(t, containers)
	svc := NewImageUpdateService(ImageUpdateServiceParams{
		DB:                  db,
		EventService:        eventInternal.NewEventService(db, &config.Config{}, nil),
		ActivityService:     activityInternal.NewActivityService(db, newImageUpdateDefaultSettingsService(t)),
		SettingsService:     newImageUpdateDefaultSettingsService(t),
		RegistryService:     newImageUpdateTestRegistryService(t, db, dockerService),
		DockerService:       dockerService,
		NotificationService: notif,
	})

	records := []ImageUpdateRecord{
		{ID: "sha256:install-excluded", Repository: "docker.io/test/install-excluded", Tag: "latest", HasUpdate: true},
		{ID: "sha256:unmonitored", Repository: "docker.io/test/unmonitored", Tag: "latest", HasUpdate: true},
		{ID: "sha256:shared", Repository: "docker.io/test/shared", Tag: "latest", HasUpdate: true},
		{ID: "sha256:pruned", Repository: "docker.io/test/ref-only", Tag: "2.0", HasUpdate: true},
		{ID: "sha256:unused", Repository: "docker.io/test/unused", Tag: "latest", HasUpdate: true},
		{
			ID:          "container::install-excluded",
			ContainerID: "install-excluded",
			ImageID:     "sha256:install-excluded",
			Repository:  "docker.io/test/install-excluded",
			Tag:         "latest",
			HasUpdate:   true,
			UpdateType:  UpdateTypeTag,
		},
		{
			ID:          "container::unmonitored",
			ContainerID: "unmonitored",
			ImageID:     "sha256:unmonitored",
			Repository:  "docker.io/test/unmonitored",
			Tag:         "latest",
			HasUpdate:   true,
			UpdateType:  UpdateTypeTag,
		},
		{ID: "container::gone", ContainerID: "gone", ImageID: "sha256:gone", Repository: "docker.io/test/gone", Tag: "latest", HasUpdate: true, UpdateType: UpdateTypeTag},
	}
	require.NoError(t, db.Create(&records).Error)

	require.NoError(t, svc.SendBatchUpdateNotifications(t.Context()))

	require.EqualValues(t, 1, calls.Load(), "eligible records are delivered in one batch")
	notified := map[string]bool{}
	var reloaded []ImageUpdateRecord
	require.NoError(t, db.Find(&reloaded).Error)
	for _, record := range reloaded {
		notified[record.ID] = record.NotificationSent
	}
	assert.True(t, notified["sha256:install-excluded"], "updater=false still notifies")
	assert.True(t, notified["sha256:shared"], "one monitored consumer keeps the image notified")
	assert.True(t, notified["sha256:unused"], "unused images stay monitored")
	assert.True(t, notified["container::install-excluded"], "check-only containers notify")
	assert.False(t, notified["sha256:unmonitored"], "image used only by an opted-out container")
	assert.False(t, notified["sha256:pruned"], "reference used only by an opted-out container")
	assert.False(t, notified["container::unmonitored"], "opted-out container record")
	assert.False(t, notified["container::gone"], "stale container record")

	// Re-enabling monitoring lets the held-back records notify on the next flush.
	resumedContainers := slices.Clone(containers)
	resumedContainers[1] = mobyContainer.Summary{
		ID:      "unmonitored",
		ImageID: "sha256:unmonitored",
		Image:   "test/unmonitored:latest",
	}
	dockerService = newImageUpdateNotificationDockerService(t, resumedContainers)
	svc = NewImageUpdateService(ImageUpdateServiceParams{
		DB:                  db,
		EventService:        eventInternal.NewEventService(db, &config.Config{}, nil),
		ActivityService:     activityInternal.NewActivityService(db, newImageUpdateDefaultSettingsService(t)),
		SettingsService:     newImageUpdateDefaultSettingsService(t),
		RegistryService:     newImageUpdateTestRegistryService(t, db, dockerService),
		DockerService:       dockerService,
		NotificationService: notif,
	})
	require.NoError(t, svc.SendBatchUpdateNotifications(t.Context()))
	require.EqualValues(t, 2, calls.Load())
	var resumed ImageUpdateRecord
	require.NoError(t, db.First(&resumed, "id = ?", "container::unmonitored").Error)
	assert.True(t, resumed.NotificationSent)
}

func TestImageUpdateService_SendBatchNotifications_UnresolvedEligibilityLeavesUnnotified(t *testing.T) {
	db := setupImageUpdateTestDB(t)
	require.NoError(t, db.AutoMigrate(&notificationInternal.NotificationSettings{}))
	calls := newImageUpdateGenericWebhookProvider(t, db)

	notif := newTestNotificationService(t, db)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)
	dockerService := newImageUpdateTestDockerService(t, server)
	svc := NewImageUpdateService(ImageUpdateServiceParams{
		DB:                  db,
		EventService:        eventInternal.NewEventService(db, &config.Config{}, nil),
		ActivityService:     activityInternal.NewActivityService(db, newImageUpdateDefaultSettingsService(t)),
		SettingsService:     newImageUpdateDefaultSettingsService(t),
		RegistryService:     newImageUpdateTestRegistryService(t, db, dockerService),
		DockerService:       dockerService,
		NotificationService: notif,
	})
	require.NoError(t, db.Create(&ImageUpdateRecord{ID: "sha256:img", Repository: "test/repo", Tag: "latest", HasUpdate: true}).Error)

	require.ErrorContains(t, svc.SendBatchUpdateNotifications(t.Context()), "list containers for update-check eligibility")

	require.Zero(t, calls.Load(), "nothing is sent when eligibility cannot be resolved")
	var reloaded ImageUpdateRecord
	require.NoError(t, db.First(&reloaded, "id = ?", "sha256:img").Error)
	assert.False(t, reloaded.NotificationSent)
}

func TestImageUpdateService_SendBatchNotifications_DetachesCanceledContext(t *testing.T) {
	db := setupImageUpdateTestDB(t)
	require.NoError(t, db.AutoMigrate(&notificationInternal.NotificationSettings{}))

	// A provider that actually delivers (returns 200), so the record is only marked
	// notified when the send genuinely reaches it.
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	require.NoError(t, db.Create(&notificationInternal.NotificationSettings{
		Provider: notifications.NotificationProviderGeneric,
		Enabled:  true,
		Config: database.JSON{
			"webhookUrl":  server.URL,
			"method":      "POST",
			"contentType": "application/json",
		},
	}).Error)

	notif := newTestNotificationService(t, db)
	dockerService := newImageUpdateNotificationDockerService(t, nil)
	svc := NewImageUpdateService(ImageUpdateServiceParams{
		DB:                  db,
		EventService:        eventInternal.NewEventService(db, &config.Config{}, nil),
		ActivityService:     activityInternal.NewActivityService(db, newImageUpdateDefaultSettingsService(t)),
		SettingsService:     newImageUpdateDefaultSettingsService(t),
		RegistryService:     newImageUpdateTestRegistryService(t, db, dockerService),
		DockerService:       dockerService,
		NotificationService: notif,
	})

	rec := ImageUpdateRecord{
		ID:               "sha256:img1",
		Repository:       "test/repo",
		Tag:              "latest",
		HasUpdate:        true,
		NotificationSent: false,
	}
	require.NoError(t, db.Create(&rec).Error)

	// Simulate the post-activity-completion state: the tracked ctx is already
	// canceled. Derive it from a lifecycle-marked parent to mirror production,
	// where every request/scheduler ctx inherits the marker via the server
	// BaseContext — the detach must work even then.
	ctx, cancel := context.WithCancel(activity.WithAppLifecycleContext(t.Context()))
	cancel()

	require.NoError(t, svc.SendBatchUpdateNotifications(ctx))

	// The provider being reached, and the record being marked notified, both prove
	// GetUnnotifiedUpdates + the send + MarkUpdatesAsNotified ran despite the canceled
	// parent ctx (issue #2920).
	require.EqualValues(t, 1, calls.Load())
	var reloaded ImageUpdateRecord
	require.NoError(t, db.First(&reloaded, "id = ?", "sha256:img1").Error)
	assert.True(t, reloaded.NotificationSent)
}

// TestImageUpdateService_SendBatchNotifications_NoEligibleProviders_LeavesUnnotified
// is the regression guard for issue #3079: a background check that finds an update
// while no provider has the image-update event enabled must NOT mark the record
// notified — otherwise, once the user later configures a provider, the still-pending
// update is permanently suppressed (it only re-surfaces on a future digest change).
func TestImageUpdateService_SendBatchNotifications_NoEligibleProviders_LeavesUnnotified(t *testing.T) {
	db := setupImageUpdateTestDB(t)
	require.NoError(t, db.AutoMigrate(&notificationInternal.NotificationSettings{}))

	notif := newTestNotificationService(t, db)
	dockerService := newImageUpdateNotificationDockerService(t, nil)
	svc := NewImageUpdateService(ImageUpdateServiceParams{
		DB:                  db,
		EventService:        eventInternal.NewEventService(db, &config.Config{}, nil),
		ActivityService:     activityInternal.NewActivityService(db, newImageUpdateDefaultSettingsService(t)),
		SettingsService:     newImageUpdateDefaultSettingsService(t),
		RegistryService:     newImageUpdateTestRegistryService(t, db, dockerService),
		DockerService:       dockerService,
		NotificationService: notif,
	})

	rec := ImageUpdateRecord{
		ID:               "sha256:img-no-provider",
		Repository:       "test/repo",
		Tag:              "latest",
		HasUpdate:        true,
		NotificationSent: false,
	}
	require.NoError(t, db.Create(&rec).Error)

	require.NoError(t, svc.SendBatchUpdateNotifications(t.Context()))

	var reloaded ImageUpdateRecord
	require.NoError(t, db.First(&reloaded, "id = ?", "sha256:img-no-provider").Error)
	assert.False(t, reloaded.NotificationSent)

	unnotified, err := svc.GetUnnotifiedUpdates(t.Context())
	require.NoError(t, err)
	require.Contains(t, unnotified, "sha256:img-no-provider")
}

// TestImageUpdateService_SendBatchNotifications_PartialFailureStillMarksNotified
// guards the duplicate-notification bug: when one provider delivers and another
// fails, the record must still be marked notified — otherwise the healthy provider
// re-sends the same update on every poll until the broken provider is fixed.
func TestImageUpdateService_SendBatchNotifications_PartialFailureStillMarksNotified(t *testing.T) {
	db := setupImageUpdateTestDB(t)
	require.NoError(t, db.AutoMigrate(&notificationInternal.NotificationSettings{}))

	healthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer healthy.Close()
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer broken.Close()

	for _, serverURL := range []string{healthy.URL, broken.URL} {
		require.NoError(t, db.Create(&notificationInternal.NotificationSettings{
			Provider: notifications.NotificationProviderGeneric,
			Enabled:  true,
			Config: database.JSON{
				"webhookUrl":  serverURL,
				"method":      "POST",
				"contentType": "application/json",
			},
		}).Error)
	}

	notif := newTestNotificationService(t, db)
	dockerService := newImageUpdateNotificationDockerService(t, nil)
	svc := NewImageUpdateService(ImageUpdateServiceParams{
		DB:                  db,
		EventService:        eventInternal.NewEventService(db, &config.Config{}, nil),
		ActivityService:     activityInternal.NewActivityService(db, newImageUpdateDefaultSettingsService(t)),
		SettingsService:     newImageUpdateDefaultSettingsService(t),
		RegistryService:     newImageUpdateTestRegistryService(t, db, dockerService),
		DockerService:       dockerService,
		NotificationService: notif,
	})

	rec := ImageUpdateRecord{
		ID:               "sha256:img-partial",
		Repository:       "test/repo",
		Tag:              "latest",
		HasUpdate:        true,
		NotificationSent: false,
	}
	require.NoError(t, db.Create(&rec).Error)

	require.NoError(t, svc.SendBatchUpdateNotifications(t.Context()))

	var reloaded ImageUpdateRecord
	require.NoError(t, db.First(&reloaded, "id = ?", "sha256:img-partial").Error)
	assert.True(t, reloaded.NotificationSent)
}

func TestImageUpdateService_GetUpdateSummaryForImageIDs_FiltersToLiveImages(t *testing.T) {
	ctx := t.Context()
	db := setupImageUpdateTestDB(t)
	svc := &ImageUpdateService{db: db}
	now := time.Now()

	records := []ImageUpdateRecord{
		{
			ID:             "sha256:live-1",
			Repository:     "docker.io/library/nginx",
			Tag:            "latest",
			HasUpdate:      true,
			UpdateType:     "digest",
			CurrentVersion: "latest",
			CheckTime:      now,
		},
		{
			ID:             "sha256:live-2",
			Repository:     "docker.io/library/redis",
			Tag:            "latest",
			HasUpdate:      false,
			UpdateType:     "digest",
			CurrentVersion: "latest",
			LastError:      new("rate limited"),
			CheckTime:      now,
		},
		{
			ID:             "sha256:stale-1",
			Repository:     "docker.io/library/postgres",
			Tag:            "latest",
			HasUpdate:      true,
			UpdateType:     "digest",
			CurrentVersion: "latest",
			LastError:      new("stale failure"),
			CheckTime:      now,
		},
	}
	for i := range records {
		err := db.Create(&records[i]).Error
		require.NoError(t, err)
	}

	summary, err := svc.getUpdateSummaryForImageIDs(ctx, []string{"sha256:live-1", "sha256:live-2"})
	require.NoError(t, err)

	assert.Equal(t, 2, summary.TotalImages)
	assert.Equal(t, 1, summary.ImagesWithUpdates)
	assert.Equal(t, 1, summary.DigestUpdates)
	assert.Equal(t, 1, summary.ErrorsCount)
}

func TestImageUpdateService_ParseAndGroupImages_DedupesNormalizedRefs(t *testing.T) {
	svc := &ImageUpdateService{}

	refs := []string{
		"nginx:latest",
		"docker.io/library/nginx:latest",
		"redis:7",
		"docker.io/library/redis:7",
	}

	grouped := svc.groupImageRefs(refs)
	require.Len(t, grouped, 2)
	assert.ElementsMatch(t, []string{"nginx:latest", "docker.io/library/nginx:latest"}, grouped[0])
	assert.ElementsMatch(t, []string{"redis:7", "docker.io/library/redis:7"}, grouped[1])
}

func newImageUpdateTestSettingsService(t *testing.T, registryTimeout, dockerAPITimeout string) *settingsInternal.SettingsService {
	t.Helper()
	t.Setenv("ARCANE_REGISTRY_TIMEOUT", registryTimeout)
	t.Setenv("ARCANE_DOCKER_API_TIMEOUT", dockerAPITimeout)
	return newImageUpdateDefaultSettingsService(t)
}

func newImageUpdateTestDockerService(t *testing.T, server *httptest.Server) *dockerInternal.DockerClientService {
	t.Helper()
	return dockerInternal.NewDockerClientService(t.Context(), nil, newImageUpdateDefaultSettingsService(t), dockerInternal.ClientServiceOptions{}).WithClient(newImageUpdateTestDockerClient(t, server))
}

func newImageUpdateDefaultSettingsService(t *testing.T) *settingsInternal.SettingsService {
	t.Helper()
	ctx := t.Context()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&settingsInternal.SettingVariable{}))
	dbWrap := &database.DB{DB: db}
	settingsEnv, err := settingsInternal.LoadEnv()
	require.NoError(t, err)
	service, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    ctx,
		DB:     dbWrap,
		Config: &config.Config{},
		Env:    settingsEnv,
	})
	if err == nil {
		t.Cleanup(func() { require.NoError(t, service.Stop(context.WithoutCancel(t.Context()))) })
	}
	require.NoError(t, err)
	return service
}

func newImageUpdateDiscoveryServer(
	t *testing.T,
	images []mobyImage.Summary,
	containers []mobyContainer.Summary,
) *httptest.Server {
	t.Helper()

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/images/json"):
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, images)) {
				return
			}
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, containers)) {
				return
			}
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestImageUpdateService_GetAllImageRefsHonorsExclusiveContainerOptOut(t *testing.T) {
	const (
		disabledRef = "local/disabled:latest"
		enabledRef  = "local/enabled:latest"
		sharedRef   = "local/shared:latest"
		unusedRef   = "local/unused:latest"
	)

	const (
		runningOnlyRef  = "ghcr.io/example/running-only:1.2"
		stoppedOnlyRef  = "example/stopped-only:2.0"
		disabledOnlyRef = "example/disabled-only:3.0"
		pinnedRef       = "example/pinned@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
		enabledAlias    = "local/enabled"
		idOnlyImage     = "sha256:00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"
	)

	images := []mobyImage.Summary{
		{ID: "sha256:disabled", RepoTags: []string{disabledRef}},
		{ID: "sha256:enabled", RepoTags: []string{enabledRef}},
		{ID: "sha256:shared", RepoTags: []string{sharedRef}},
		{ID: "sha256:unused", RepoTags: []string{unusedRef}},
		{ID: "sha256:untagged", RepoTags: []string{"<none>:<none>"}},
	}
	containers := []mobyContainer.Summary{
		{
			ID:     "disabled-container",
			Image:  disabledRef,
			Labels: map[string]string{imageref.UpdateCheckLabel: "false"},
		},
		{
			ID:    "enabled-container",
			Image: enabledRef,
		},
		{
			ID:     "shared-disabled-container",
			Image:  sharedRef,
			Labels: map[string]string{imageref.UpdateCheckLabel: "off"},
		},
		{
			ID:    "shared-enabled-container",
			Image: sharedRef,
		},
		{ID: "running-only", ImageID: "sha256:untagged", Image: runningOnlyRef, State: mobyContainer.StateRunning},
		{ID: "stopped-only", ImageID: "sha256:pruned", Image: stoppedOnlyRef, State: mobyContainer.StateExited},
		{ID: "disabled-only", ImageID: "sha256:pruned-disabled", Image: disabledOnlyRef, Labels: map[string]string{imageref.UpdateCheckLabel: "false"}},
		{ID: "enabled-alias", ImageID: "sha256:enabled", Image: enabledAlias},
		{ID: "pinned-container", ImageID: "sha256:pinned", Image: pinnedRef},
		{ID: "id-only", ImageID: idOnlyImage, Image: idOnlyImage},
	}

	server := newImageUpdateDiscoveryServer(t, images, containers)
	t.Cleanup(server.Close)

	dockerService := newImageUpdateTestDockerService(t, server)
	svc := NewImageUpdateService(ImageUpdateServiceParams{
		SettingsService: newImageUpdateDefaultSettingsService(t),
		RegistryService: newImageUpdateTestRegistryService(t, setupImageUpdateTestDB(t), dockerService),
		DockerService:   dockerService,
	})

	got, err := svc.getAllImageRefs(t.Context(), 0)

	require.NoError(t, err)
	assert.Equal(t, []string{enabledRef, sharedRef, unusedRef, runningOnlyRef, stoppedOnlyRef, pinnedRef}, got)
}

func TestImageUpdateService_GetAllImageRefsAppliesLimitAfterOptOutFiltering(t *testing.T) {
	const (
		disabledRef      = "local/disabled:latest"
		enabledRef       = "local/enabled:latest"
		unusedRef        = "local/unused:latest"
		containerOnlyRef = "local/container-only:1.0"
	)

	images := []mobyImage.Summary{
		{ID: "sha256:disabled", RepoTags: []string{disabledRef}},
		{ID: "sha256:enabled", RepoTags: []string{enabledRef}},
		{ID: "sha256:unused", RepoTags: []string{unusedRef}},
	}
	containers := []mobyContainer.Summary{
		{
			ID:     "disabled-container",
			Image:  disabledRef,
			Labels: map[string]string{imageref.UpdateCheckLabel: "0"},
		},
		{
			ID:    "enabled-container",
			Image: enabledRef,
		},
		{ID: "container-only", ImageID: "sha256:container-only", Image: containerOnlyRef},
	}

	server := newImageUpdateDiscoveryServer(t, images, containers)
	t.Cleanup(server.Close)

	dockerService := newImageUpdateTestDockerService(t, server)
	svc := NewImageUpdateService(ImageUpdateServiceParams{
		SettingsService: newImageUpdateDefaultSettingsService(t),
		RegistryService: newImageUpdateTestRegistryService(t, setupImageUpdateTestDB(t), dockerService),
		DockerService:   dockerService,
	})

	got, err := svc.getAllImageRefs(t.Context(), 2)
	require.NoError(t, err)
	assert.Equal(t, []string{enabledRef, unusedRef}, got)

	got, err = svc.getAllImageRefs(t.Context(), 3)
	require.NoError(t, err)
	assert.Equal(t, []string{enabledRef, unusedRef, containerOnlyRef}, got)
}

func TestImageUpdateService_GetAllImageRefsExcludesAliasesOfOptedOutImage(t *testing.T) {
	const (
		imageID    = "sha256:local-build"
		primaryRef = "local/caddy:latest"
		aliasRef   = "local/caddy:dev"
		enabledRef = "local/enabled:latest"
	)

	images := []mobyImage.Summary{
		{
			ID:       imageID,
			RepoTags: []string{primaryRef, aliasRef},
		},
		{
			ID:       "sha256:enabled",
			RepoTags: []string{enabledRef},
		},
	}
	containers := []mobyContainer.Summary{
		{
			ID:      "disabled-container",
			ImageID: imageID,
			Image:   primaryRef,
			Labels:  map[string]string{imageref.UpdateCheckLabel: "false"},
		},
		{
			ID:      "enabled-container",
			ImageID: "sha256:enabled",
			Image:   enabledRef,
		},
	}

	server := newImageUpdateDiscoveryServer(t, images, containers)
	t.Cleanup(server.Close)

	dockerService := newImageUpdateTestDockerService(t, server)
	svc := NewImageUpdateService(ImageUpdateServiceParams{
		SettingsService: newImageUpdateDefaultSettingsService(t),
		RegistryService: newImageUpdateTestRegistryService(t, setupImageUpdateTestDB(t), dockerService),
		DockerService:   dockerService,
	})

	got, err := svc.getAllImageRefs(t.Context(), 0)

	require.NoError(t, err)
	assert.NotContains(t, got, primaryRef)
	assert.NotContains(t, got, aliasRef)
	assert.Contains(t, got, enabledRef)
}

func TestImageUpdateService_GetAllImageRefsKeepsImageSharedByEligibleContainer(t *testing.T) {
	const (
		imageID  = "sha256:shared-image"
		imageRef = "local/shared:latest"
		aliasRef = "local/shared:dev"
	)

	images := []mobyImage.Summary{
		{
			ID:       imageID,
			RepoTags: []string{imageRef, aliasRef},
		},
	}
	containers := []mobyContainer.Summary{
		{
			ID:      "disabled-container",
			ImageID: imageID,
			Image:   imageRef,
			Labels:  map[string]string{imageref.UpdateCheckLabel: "false"},
		},
		{
			ID:      "enabled-container",
			ImageID: imageID,
			Image:   imageRef,
		},
	}

	server := newImageUpdateDiscoveryServer(t, images, containers)
	t.Cleanup(server.Close)

	dockerService := newImageUpdateTestDockerService(t, server)
	svc := NewImageUpdateService(ImageUpdateServiceParams{
		SettingsService: newImageUpdateDefaultSettingsService(t),
		RegistryService: newImageUpdateTestRegistryService(t, setupImageUpdateTestDB(t), dockerService),
		DockerService:   dockerService,
	})

	got, err := svc.getAllImageRefs(t.Context(), 0)

	require.NoError(t, err)
	assert.Contains(t, got, imageRef)
	assert.Contains(t, got, aliasRef)
}

func TestImageUpdateService_GetAllImageRefsFallsBackToRefWhenImageIDsDiffer(t *testing.T) {
	const imageRef = "local/caddy:latest"

	images := []mobyImage.Summary{
		{
			ID:       "sha256:image-list-id",
			RepoTags: []string{imageRef},
		},
	}
	containers := []mobyContainer.Summary{
		{
			ID:      "disabled-container",
			ImageID: "sha256:container-list-id",
			Image:   imageRef,
			Labels:  map[string]string{imageref.UpdateCheckLabel: "false"},
		},
	}

	server := newImageUpdateDiscoveryServer(t, images, containers)
	t.Cleanup(server.Close)

	dockerService := newImageUpdateTestDockerService(t, server)
	svc := NewImageUpdateService(ImageUpdateServiceParams{
		SettingsService: newImageUpdateDefaultSettingsService(t),
		RegistryService: newImageUpdateTestRegistryService(t, setupImageUpdateTestDB(t), dockerService),
		DockerService:   dockerService,
	})

	got, err := svc.getAllImageRefs(t.Context(), 0)

	require.NoError(t, err)
	assert.NotContains(t, got, imageRef)
}

func TestImageUpdateService_GetAllImageRefsMergesIDAndReferenceEligibility(t *testing.T) {
	const (
		imageRef = "local/shared:latest"
		imageID  = "sha256:image-summary-id"
	)

	images := []mobyImage.Summary{
		{
			ID:       imageID,
			RepoTags: []string{imageRef},
		},
	}
	containers := []mobyContainer.Summary{
		{
			ID:      "disabled-container",
			ImageID: imageID,
			Image:   imageRef,
			Labels:  map[string]string{imageref.UpdateCheckLabel: "false"},
		},
		{
			ID:      "eligible-container",
			ImageID: "sha256:different-container-id",
			Image:   imageRef,
		},
	}

	server := newImageUpdateDiscoveryServer(t, images, containers)
	t.Cleanup(server.Close)

	dockerService := newImageUpdateTestDockerService(t, server)
	svc := NewImageUpdateService(ImageUpdateServiceParams{
		SettingsService: newImageUpdateDefaultSettingsService(t),
		RegistryService: newImageUpdateTestRegistryService(t, setupImageUpdateTestDB(t), dockerService),
		DockerService:   dockerService,
	})

	got, err := svc.getAllImageRefs(t.Context(), 0)

	require.NoError(t, err)
	assert.Contains(t, got, imageRef)
}

func TestImageUpdateService_GetAllImageRefsFallsBackWhenContainerDiscoveryFails(t *testing.T) {
	const (
		firstRef  = "local/first:latest"
		secondRef = "local/second:latest"
	)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/images/json"):
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, []mobyImage.Summary{
				{ID: "sha256:first", RepoTags: []string{firstRef}},
				{ID: "sha256:second", RepoTags: []string{secondRef}},
			})) {
				return
			}
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			http.Error(w, "container listing denied", http.StatusForbidden)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	dockerService := newImageUpdateTestDockerService(t, server)
	svc := NewImageUpdateService(ImageUpdateServiceParams{
		SettingsService: newImageUpdateDefaultSettingsService(t),
		RegistryService: newImageUpdateTestRegistryService(t, setupImageUpdateTestDB(t), dockerService),
		DockerService:   dockerService,
	})

	got, err := svc.getAllImageRefs(t.Context(), 0)

	require.NoError(t, err)
	assert.Equal(t, []string{firstRef, secondRef}, got)
}

func TestFilterImageSummariesKeepsInstallExcludedContainersMonitored(t *testing.T) {
	const (
		labelDisabledRef = "local/label-disabled:latest"
		uiExcludedRef    = "local/ui-excluded:latest"
		unmonitoredRef   = "local/unmonitored:latest"
		sharedRef        = "local/shared:latest"
	)

	images := []mobyImage.Summary{
		{ID: "sha256:label-disabled", RepoTags: []string{labelDisabledRef}},
		{ID: "sha256:ui-excluded", RepoTags: []string{uiExcludedRef}},
		{ID: "sha256:unmonitored", RepoTags: []string{unmonitoredRef}},
		{ID: "sha256:shared", RepoTags: []string{sharedRef}},
	}
	// Both automatic-installation exclusions keep the image monitored; only the
	// update-check label (any spelling, false-like values only) removes it.
	containers := []mobyContainer.Summary{
		{ID: "c1", Names: []string{"/label-disabled"}, ImageID: "sha256:label-disabled", Image: labelDisabledRef, Labels: map[string]string{labels.LabelUpdater: "false"}},
		{ID: "c2", Names: []string{"/ui-excluded"}, ImageID: "sha256:ui-excluded", Image: uiExcludedRef},
		{ID: "c3", Names: []string{"/unmonitored"}, ImageID: "sha256:unmonitored", Image: unmonitoredRef, Labels: map[string]string{strings.ToUpper(imageref.UpdateCheckLabel): "no"}},
		{ID: "c4", Names: []string{"/shared-unmonitored"}, ImageID: "sha256:shared", Image: sharedRef, Labels: map[string]string{imageref.UpdateCheckLabel: "off"}},
		{
			ID:      "c5",
			Names:   []string{"/shared-garbage-value"},
			ImageID: "sha256:shared",
			Image:   "docker.io/local/shared:latest",
			Labels: map[string]string{
				imageref.UpdateCheckLabel: "maybe",
				labels.LabelUpdater:       "false",
			},
		},
		{ID: "c6", Names: []string{"/unmonitored-only"}, ImageID: "sha256:pruned", Image: "local/unmonitored-only:1.0", Labels: map[string]string{imageref.UpdateCheckLabel: "0"}},
	}

	got := filterImageSummariesByContainerOptOut(images, containers, 0)

	assert.Equal(t, []string{labelDisabledRef, uiExcludedRef, sharedRef}, got)
}

func (testProjectRow) TableName() string { return "projects" }

func TestContainerTagChecksPersistIndependentPolicies(t *testing.T) {
	db := setupImageUpdateRegistryTestDB(t)
	require.NoError(t, db.AutoMigrate(&activityInternal.Activity{}, &activityInternal.ActivityMessage{}))
	var tagListings atomic.Int64
	registryServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if registryPing(w, r) {
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/tags/list") {
			http.NotFound(w, r)
			return
		}
		tagListings.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if !assert.NoError(t, json.MarshalWrite(w, map[string]any{"name": "team/app", "tags": []string{"1.0.0", "1.1.0", "2.0.0"}})) {
			return
		}
	}))
	defer registryServer.Close()
	registryURL, err := url.Parse(registryServer.URL)
	require.NoError(t, err)
	imageRef := registryURL.Host + "/team/app:1.0.0"
	imageID := digest.FromString("shared").String()
	values := map[string]map[string]string{
		"one": {labels.LabelUpdateStrategy: "auto", labels.LabelUpdateConstraint: "1.x", labels.LabelUpdateTagPattern: `(?P<version>\d+\.\d+\.\d+)`},
		"two": {labels.LabelUpdateStrategy: "auto", labels.LabelUpdateConstraint: "2.x"},
	}
	dockerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			if !assert.NoError(
				t,
				json.MarshalWrite(w, []mobyContainer.Summary{
					{
						ID:      "one",
						Image:   imageRef,
						ImageID: imageID,
						Labels:  values["one"],
					},
					{
						ID:      "two",
						Image:   imageRef,
						ImageID: imageID,
						Labels:  values["two"],
					},
				}),
			) {
				return
			}
		case strings.Contains(r.URL.Path, "/images/"):
			if !assert.NoError(
				t,
				json.MarshalWrite(w, mobyImage.InspectResponse{
					ID:           imageID,
					RepoTags:     []string{registryURL.Host + "/team/app:latest", imageRef},
					RepoDigests:  []string{registryURL.Host + "/team/app@" + imageID},
					Os:           "linux",
					Architecture: "amd64",
				}),
			) {
				return
			}
		case strings.Contains(r.URL.Path, "/containers/"):
			id := kit.Ternary(strings.Contains(r.URL.Path, "/two/"), "two", "one")
			if !assert.NoError(
				t,
				json.MarshalWrite(w, mobyContainer.InspectResponse{
					ID:    id,
					Image: imageID,
					Config: &mobyContainer.Config{
						Image:  imageRef,
						Labels: values[id],
					},
				}),
			) {
				return
			}
		default:
			t.Errorf("unexpected Docker request %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer dockerServer.Close()
	registryService := registryInternal.NewContainerRegistryService(registryInternal.ContainerRegistryServiceParams{
		DB: db,
		DockerClient: func(context.Context) (registryInternal.RegistryDaemonClient, error) {
			return &fakeRegistryDaemonClient{distributionInspectFn: func(context.Context, string, mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
				return mobyClient.DistributionInspectResult{}, errors.New("manifest not found")
			}}, nil
		},
		KVService:       kvInternal.NewKVService(db),
		SettingsService: newImageUpdateDefaultSettingsService(t),
		HTTPClient:      registryServer.Client(),
	})
	svc := NewImageUpdateService(ImageUpdateServiceParams{
		DB:                  db,
		ActivityService:     activityInternal.NewActivityService(db, newImageUpdateDefaultSettingsService(t)),
		SettingsService:     newImageUpdateDefaultSettingsService(t),
		RegistryService:     registryService,
		DockerService:       newImageUpdateTestDockerService(t, dockerServer),
		EventService:        eventInternal.NewEventService(db, &config.Config{}, nil),
		NotificationService: newTestNotificationService(t, db),
	})
	checks, err := svc.checkContainerTagUpdates(t.Context(), []string{imageRef}, nil, nil)
	require.NoError(t, err)
	require.Len(t, checks, 2)
	require.Equal(t, "1.1.0", checks["one"].LatestVersion)
	require.Equal(t, "2.0.0", checks["two"].LatestVersion)
	require.EqualValues(t, 1, tagListings.Load(), "replicas of one repository share a single tag listing per scan")
	var records []ImageUpdateRecord
	require.NoError(t, db.Order("container_id").Find(&records).Error)
	require.Len(t, records, 2)
	require.Equal(t, "container::one", records[0].ID)
	require.Equal(t, imageID, records[0].ImageID)
	require.Equal(t, imageID, records[1].ImageID)
	require.True(t, records[0].HasUpdate)
	single, checkErr := svc.CheckImageUpdate(t.Context(), imageRef)
	require.NoError(t, checkErr)
	require.True(t, single.HasUpdate)
	require.Equal(t, UpdateTypeTag, single.UpdateType)
	require.Equal(t, "1.1.0", single.LatestVersion, "the first container candidate promotes the image result")
	require.NotEmpty(t, single.Error, "keep the old-tag digest error visible")
	require.Len(t, single.ContainerUpdates, 2)
	startCheckWorkflow(t, svc)
	byID, byIDErr := svc.CheckImageUpdateByID(t.Context(), imageID)
	require.NoError(t, byIDErr)
	require.True(t, byID.HasUpdate, "the first local alias must not hide a tracked version tag")
	require.Equal(t, single.LatestVersion, byID.LatestVersion)
	// The image-level digest error is stored independently of container candidates.
	require.NoError(t, db.Where("container_id = ?", "").Delete(&ImageUpdateRecord{}).Error)
	// Changing one policy to an invalid expression clears its actionable state
	// without overwriting the other container's result.
	values["one"][labels.LabelUpdateConstraint] = "invalid"
	checks, err = svc.checkContainerTagUpdates(t.Context(), []string{imageRef}, nil, nil)
	require.NoError(t, err)
	require.NotEmpty(t, checks["one"].Error)
	require.False(t, checks["one"].HasUpdate)
	records = nil
	require.NoError(t, db.Order("container_id").Find(&records).Error)
	require.False(t, records[0].HasUpdate)
	require.True(t, records[1].HasUpdate)
	limited := &types.ImageUpdateResponse{UpdateType: UpdateTypeTag, Error: "registry status: 429", CheckTime: time.Now().UTC()}
	current := mobyContainer.Summary{ID: "two", Image: imageRef, ImageID: imageID, Labels: values["two"]}
	require.NoError(t, svc.saveContainerTagResult(t.Context(), current, limited))
	var retained ImageUpdateRecord
	require.NoError(t, db.First(&retained, "id = ?", "container::two").Error)
	require.True(t, retained.HasUpdate, "same-policy rate limits retain the last good result")
	require.Equal(t, imageref.UpdatePolicyKey(imageRef, current.Labels), retained.PolicyKey)
	current = mobyContainer.Summary{
		ID:      "two",
		Image:   imageRef,
		ImageID: imageID,
		Labels:  map[string]string{labels.LabelUpdateStrategy: "tag", labels.LabelUpdateConstraint: "1.x"},
	}
	require.NoError(t, svc.saveContainerTagResult(t.Context(), current, limited))
	retained = ImageUpdateRecord{}
	require.NoError(t, db.First(&retained, "id = ?", "container::two").Error)
	require.False(t, retained.HasUpdate, "a changed policy cannot inherit the previous candidate")
	require.Equal(t, imageref.UpdatePolicyKey(imageRef, current.Labels), retained.PolicyKey)
	require.Equal(t, limited.Error, *retained.LastError)
}

// TestContainerTagChecksSeparateMonitoringFromInstallation covers
// issue #3532: a container excluded from automatic installation still gets a
// tag check, while the update-check label skips the check and leaves the
// container's stored result untouched for the installer.
func TestContainerTagChecksSkipTagsWithoutPlatformManifest(t *testing.T) {
	db := setupImageUpdateRegistryTestDB(t)
	child := func(architecture string) map[string]any {
		return map[string]any{
			"mediaType": "application/vnd.oci.image.manifest.v1+json",
			"digest":    digest.FromString(architecture).String(),
			"size":      1,
			"platform": map[string]string{
				"os":           "linux",
				"architecture": architecture,
			},
		}
	}
	indexes := map[string][]map[string]any{
		"1.1.0": {child("amd64"), child("arm64")},
		"1.2.0": {child("arm64")},
		"1.3.0": {},
	}
	registryServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if registryPing(w, r) {
			return
		}
		if strings.HasSuffix(r.URL.Path, "/tags/list") {
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, map[string]any{"name": "team/app", "tags": []string{"1.0.0", "1.1.0", "1.2.0", "1.3.0"}})) {
				return
			}
			return
		}
		manifests, ok := indexes[r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]]
		if !ok || !strings.Contains(r.URL.Path, "/manifests/") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/vnd.oci.image.index.v1+json")
		if !assert.NoError(t, json.MarshalWrite(w, map[string]any{
			"schemaVersion": 2,
			"mediaType":     "application/vnd.oci.image.index.v1+json",
			"manifests":     manifests,
		})) {
			return
		}
	}))
	defer registryServer.Close()
	registryURL, err := url.Parse(registryServer.URL)
	require.NoError(t, err)
	imageRef := registryURL.Host + "/team/app:1.0.0"
	imageID := digest.FromString("current").String()
	containerLabels := map[string]string{labels.LabelUpdateStrategy: "auto"}
	var inspections atomic.Int64
	dockerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			if !assert.NoError(t, json.MarshalWrite(w, []mobyContainer.Summary{
				{ID: "one", Image: imageRef, ImageID: imageID, Labels: containerLabels},
				{ID: "two", Image: imageRef, ImageID: imageID, Labels: containerLabels},
			})) {
				return
			}
		case strings.Contains(r.URL.Path, "/images/"):
			inspections.Add(1)
			if !assert.NoError(t, json.MarshalWrite(w, mobyImage.InspectResponse{
				ID:           imageID,
				RepoTags:     []string{imageRef},
				Os:           "linux",
				Architecture: "amd64",
			})) {
				return
			}
		case strings.Contains(r.URL.Path, "/containers/"):
			if !assert.NoError(t, json.MarshalWrite(w, mobyContainer.InspectResponse{
				ID:    kit.Ternary(strings.Contains(r.URL.Path, "/two/"), "two", "one"),
				Image: imageID,
				Config: &mobyContainer.Config{
					Image:  imageRef,
					Labels: containerLabels,
				},
			})) {
				return
			}
		default:
			t.Errorf("unexpected Docker request %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer dockerServer.Close()
	registryService := registryInternal.NewContainerRegistryService(registryInternal.ContainerRegistryServiceParams{
		DB: db,
		DockerClient: func(context.Context) (registryInternal.RegistryDaemonClient, error) {
			return &fakeRegistryDaemonClient{distributionInspectFn: func(context.Context, string, mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
				return mobyClient.DistributionInspectResult{}, errors.New("manifest not found")
			}}, nil
		},
		KVService:       kvInternal.NewKVService(db),
		SettingsService: newImageUpdateDefaultSettingsService(t),
		HTTPClient:      registryServer.Client(),
	})
	svc := NewImageUpdateService(ImageUpdateServiceParams{
		DB:                  db,
		ActivityService:     activityInternal.NewActivityService(db, newImageUpdateDefaultSettingsService(t)),
		SettingsService:     newImageUpdateDefaultSettingsService(t),
		RegistryService:     registryService,
		DockerService:       newImageUpdateTestDockerService(t, dockerServer),
		EventService:        eventInternal.NewEventService(db, &config.Config{}, nil),
		NotificationService: newTestNotificationService(t, db),
	})
	checks, err := svc.checkContainerTagUpdates(t.Context(), []string{imageRef}, nil, nil)
	require.NoError(t, err)
	require.Len(t, checks, 2)
	for _, check := range checks {
		require.True(t, check.HasUpdate)
		require.Equal(t, "1.1.0", check.LatestVersion)
	}
	require.EqualValues(t, 1, inspections.Load(), "replicas and candidate tags share one platform inspection per image ID")
}

func TestContainerTagChecksSeparateMonitoringFromInstallation(t *testing.T) {
	db := setupImageUpdateRegistryTestDB(t)
	registryServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if registryPing(w, r) {
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/tags/list") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if !assert.NoError(t, json.MarshalWrite(w, map[string]any{"name": "team/app", "tags": []string{"1.0.0", "1.1.0"}})) {
			return
		}
	}))
	defer registryServer.Close()
	registryURL, err := url.Parse(registryServer.URL)
	require.NoError(t, err)
	imageRef := registryURL.Host + "/team/app:1.0.0"
	imageID := digest.FromString("shared").String()
	values := map[string]map[string]string{
		"install-excluded": {labels.LabelUpdateStrategy: "auto", labels.LabelUpdater: "false"},
		"unmonitored":      {labels.LabelUpdateStrategy: "auto", imageref.UpdateCheckLabel: "false"},
	}
	var inspected []string
	dockerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			if !assert.NoError(t, json.MarshalWrite(w, []mobyContainer.Summary{
				{ID: "install-excluded", Names: []string{"/install-excluded"}, Image: imageRef, ImageID: imageID, Labels: values["install-excluded"]},
				{ID: "unmonitored", Names: []string{"/unmonitored"}, Image: imageRef, ImageID: imageID, Labels: values["unmonitored"]},
			})) {
				return
			}
		case strings.Contains(r.URL.Path, "/containers/"):
			id := kit.Ternary(strings.Contains(r.URL.Path, "/unmonitored/"), "unmonitored", "install-excluded")
			inspected = append(inspected, id)
			if !assert.NoError(
				t,
				json.MarshalWrite(w, mobyContainer.InspectResponse{
					ID:    id,
					Name:  "/" + id,
					Image: imageID,
					Config: &mobyContainer.Config{
						Image:  imageRef,
						Labels: values[id],
					},
				}),
			) {
				return
			}
		case strings.Contains(r.URL.Path, "/images/"):
			if !assert.NoError(t, json.MarshalWrite(w, mobyImage.InspectResponse{ID: imageID, Os: "linux", Architecture: "amd64"})) {
				return
			}
		default:
			t.Errorf("unexpected Docker request %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer dockerServer.Close()
	registryService := registryInternal.NewContainerRegistryService(registryInternal.ContainerRegistryServiceParams{
		DB: db,
		DockerClient: func(context.Context) (registryInternal.RegistryDaemonClient, error) {
			return &fakeRegistryDaemonClient{}, nil
		},
		KVService:       kvInternal.NewKVService(db),
		SettingsService: newImageUpdateDefaultSettingsService(t),
		HTTPClient:      registryServer.Client(),
	})
	settingsService := newImageUpdateTestSettingsService(t, "5", "5")
	// The UI exclusion governs installation only; it must not reach the checker.
	require.NoError(t, settingsService.UpdateSetting(t.Context(), "autoUpdateExcludedContainers", "install-excluded"))
	svc := NewImageUpdateService(ImageUpdateServiceParams{
		DB:                  db,
		EventService:        eventInternal.NewEventService(db, &config.Config{}, nil),
		ActivityService:     activityInternal.NewActivityService(db, settingsService),
		SettingsService:     settingsService,
		RegistryService:     registryService,
		DockerService:       dockerInternal.NewDockerClientService(t.Context(), nil, settingsService, dockerInternal.ClientServiceOptions{}).WithClient(newImageUpdateTestDockerClient(t, dockerServer)),
		NotificationService: newTestNotificationService(t, db),
	})

	pending := "1.1.0"
	stale := ImageUpdateRecord{
		ID:          "container::unmonitored",
		ContainerID: "unmonitored",
		ImageID:     imageID,
		PolicyKey: imageref.UpdatePolicyKey(
			imageRef,
			values["unmonitored"],
		),
		Repository:    registryURL.Host + "/team/app",
		Tag:           "1.0.0",
		HasUpdate:     true,
		UpdateType:    UpdateTypeTag,
		LatestVersion: &pending,
		CheckTime:     time.Now().UTC(),
	}
	require.NoError(t, db.Create(&stale).Error)

	checks, err := svc.checkContainerTagUpdates(t.Context(), []string{imageRef}, nil, nil)
	require.NoError(t, err)
	require.Len(t, checks, 1)
	require.True(t, checks["install-excluded"].HasUpdate, "updater=false and the UI exclusion do not block checks")
	require.Equal(t, "1.1.0", checks["install-excluded"].LatestVersion)
	require.Empty(t, checks["install-excluded"].Error)
	require.Equal(t, []string{"install-excluded"}, inspected, "opted-out containers are never inspected")

	var retained ImageUpdateRecord
	require.NoError(t, db.First(&retained, "id = ?", "container::unmonitored").Error)
	require.True(t, retained.HasUpdate, "monitoring opt-out keeps pending updates for the installer")
	require.Equal(t, stale.PolicyKey, retained.PolicyKey)
}

func TestContainerTagChecksPersistResultsFinishedBeforeScanDeadline(t *testing.T) {
	db := setupImageUpdateRegistryTestDB(t)
	t.Setenv("ARCANE_REGISTRY_TAG_TIMEOUT", "30")
	settingsService := newImageUpdateTestSettingsService(t, "30", "30")
	registryServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case registryPing(w, r):
		case strings.HasSuffix(r.URL.Path, "/team/fast/tags/list"):
			w.Header().Set("Content-Type", "application/json")
			if !assert.NoError(t, json.MarshalWrite(w, map[string]any{"name": "team/fast", "tags": []string{"1.0.0", "1.1.0"}})) {
				return
			}
		case strings.HasSuffix(r.URL.Path, "/team/slow/tags/list"):
			// Stall until the scan deadline cancels the request.
			<-r.Context().Done()
		default:
			http.NotFound(w, r)
		}
	}))
	defer registryServer.Close()
	registryURL, err := url.Parse(registryServer.URL)
	require.NoError(t, err)
	imageRefs := map[string]string{"fast": registryURL.Host + "/team/fast:1.0.0", "slow": registryURL.Host + "/team/slow:1.0.0"}
	imageIDs := map[string]string{"fast": digest.FromString("fast").String(), "slow": digest.FromString("slow").String()}
	nameFor := func(path string) string {
		return kit.Ternary(strings.Contains(path, "slow"), "slow", "fast")
	}
	dockerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		name := nameFor(r.URL.Path)
		switch {
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			if !assert.NoError(t, json.MarshalWrite(w, []mobyContainer.Summary{
				{ID: "fast", Image: imageRefs["fast"], ImageID: imageIDs["fast"], Labels: autoLabels},
				{ID: "slow", Image: imageRefs["slow"], ImageID: imageIDs["slow"], Labels: autoLabels},
			})) {
				return
			}
		case strings.Contains(r.URL.Path, "/images/"):
			if !assert.NoError(t, json.MarshalWrite(w, mobyImage.InspectResponse{ID: imageIDs[name], RepoTags: []string{imageRefs[name]}})) {
				return
			}
		case strings.Contains(r.URL.Path, "/containers/"):
			if !assert.NoError(
				t,
				json.MarshalWrite(w, mobyContainer.InspectResponse{
					ID:    name,
					Image: imageIDs[name],
					Config: &mobyContainer.Config{
						Image:  imageRefs[name],
						Labels: autoLabels,
					},
				}),
			) {
				return
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer dockerServer.Close()
	registryService := registryInternal.NewContainerRegistryService(registryInternal.ContainerRegistryServiceParams{
		DB: db,
		DockerClient: func(context.Context) (registryInternal.RegistryDaemonClient, error) {
			return &fakeRegistryDaemonClient{distributionInspectFn: func(context.Context, string, mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
				return mobyClient.DistributionInspectResult{}, errors.New("manifest not found")
			}}, nil
		},
		SettingsService: settingsService,
		HTTPClient:      registryServer.Client(),
	})
	svc := NewImageUpdateService(ImageUpdateServiceParams{
		DB:                  db,
		EventService:        eventInternal.NewEventService(db, &config.Config{}, nil),
		ActivityService:     activityInternal.NewActivityService(db, settingsService),
		SettingsService:     settingsService,
		RegistryService:     registryService,
		DockerService:       dockerInternal.NewDockerClientService(t.Context(), nil, settingsService, dockerInternal.ClientServiceOptions{}).WithClient(newImageUpdateTestDockerClient(t, dockerServer)),
		NotificationService: newTestNotificationService(t, db),
	})

	scanCtx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	_, err = svc.checkContainerTagUpdates(scanCtx, []string{imageRefs["fast"], imageRefs["slow"]}, nil, nil)
	require.ErrorContains(t, err, context.DeadlineExceeded.Error())
	var records []ImageUpdateRecord
	require.NoError(t, db.Find(&records).Error)
	require.Len(t, records, 1, "only the check that finished before the scan deadline is stored")
	require.Equal(t, "container::fast", records[0].ID)
	require.True(t, records[0].HasUpdate)
	require.Equal(t, "1.1.0", kit.FromPtr(records[0].LatestVersion))
	require.Empty(t, kit.FromPtr(records[0].LastError), "a stored result must not be overwritten by the cancellation")
}

func TestImageUpdateService_RunImageCheckExhaustedRateLimitKeepsPreviousResult(t *testing.T) {
	// Serial: it shortens the package-wide retry backoff.
	const imageRef = "registry.example.com/team/app:1"
	var calls atomic.Int32
	svc, db := newWorkflowCheckService(t, map[string]string{imageRef: "sha256:app"}, func(string) (mobyClient.DistributionInspectResult, error) {
		calls.Add(1)
		return mobyClient.DistributionInspectResult{}, errors.New("toomanyrequests: rate limit exceeded")
	})
	shortenImageCheckRetryBackoff(t)
	previousDigest := digest.FromString("previous-remote").String()
	require.NoError(t, db.Create(&ImageUpdateRecord{
		ID: "sha256:app", Repository: "registry.example.com/team/app", Tag: "1", HasUpdate: true,
		UpdateType: UpdateTypeDigest, CurrentVersion: "1", LatestDigest: &previousDigest, CheckTime: time.Now().Add(-time.Hour),
	}).Error)

	// A scheduled check retries across workflow attempts; a reported one answers its caller after a single attempt.
	if svc.engine == nil {
		startCheckWorkflow(t, svc)
	}
	outcome, err := svc.RunImageCheck(t.Context(), types.ImageUpdateCheckRequest{ImageRefs: []string{imageRef}})
	require.NoError(t, err)
	require.Len(t, outcome.Targets, 1)
	require.Contains(t, outcome.Targets[0].Message, "toomanyrequests")
	require.Equal(t, int32(imageCheckAttempts), calls.Load(), "a rate-limited registry lookup is not retried within a workflow attempt")

	var saved ImageUpdateRecord
	require.NoError(t, db.First(&saved, "id = ?", "sha256:app").Error)
	assert.True(t, saved.HasUpdate)
	assert.Nil(t, saved.LastError)
	assert.Equal(t, previousDigest, kit.FromPtr(saved.LatestDigest))
}

func TestImageUpdateService_RunImageCheckReportsPartialFailure(t *testing.T) {
	const okRef = "registry.example.com/team/app:1"
	const deniedRef = "registry.example.com/team/private:1"
	remoteDigest := digest.FromString("remote").String()
	svc, _ := newWorkflowCheckService(t, map[string]string{okRef: "sha256:app"}, func(imageRef string) (mobyClient.DistributionInspectResult, error) {
		if strings.Contains(imageRef, "private") {
			return mobyClient.DistributionInspectResult{}, errors.New("unauthorized: authentication required")
		}
		return mobyClient.DistributionInspectResult{Descriptor: v1.Descriptor{Digest: digest.Digest(remoteDigest)}}, nil
	})
	harness := startCheckWorkflow(t, svc)
	flowtest.AssertDefinitions(t, harness)

	request := types.ImageUpdateCheckRequest{ImageRefs: []string{okRef, deniedRef}}
	outcome, err := svc.RunImageCheck(t.Context(), request)
	require.NoError(t, err)
	require.Equal(t, types.RunStatusPartial, outcome.Status)
	require.Len(t, outcome.Targets, 1)
	assert.Equal(t, deniedRef, outcome.Targets[0].ID)
	assert.Equal(t, types.RunStatusFailed, outcome.Targets[0].Status)
	require.Len(t, outcome.Steps, 5)

	results, err := svc.CheckImages(t.Context(), request, nil)
	require.NoError(t, err)
	assert.True(t, results[okRef].HasUpdate)
	assert.Empty(t, results[okRef].Error)
	assert.Equal(t, remoteDigest, results[okRef].LatestDigest)
	assert.Contains(t, results[deniedRef].Error, "unauthorized")
}

// startCheckWorkflow registers the image-check workflow on an isolated host.
func startCheckWorkflow(t *testing.T, svc *ImageUpdateService) *flowtest.Harness {
	t.Helper()
	var activities flow.Activities = noopActivities{}
	if svc.activityService != nil {
		activities = svc.activityService
	}
	harness := flowtest.New(t, activities)
	require.NoError(t, svc.RegisterWorkflows(harness.Engine))
	harness.Start(t)
	t.Cleanup(func() { _ = svc.Stop(context.WithoutCancel(t.Context())) })
	return harness
}

// checkImages runs refs through the image-check workflow.
func checkImages(t *testing.T, ctx context.Context, svc *ImageUpdateService, imageRefs ...string) (types.ImageUpdateBatchResponse, error) {
	t.Helper()
	if svc.engine == nil {
		startCheckWorkflow(t, svc)
	}
	return svc.CheckImages(ctx, types.ImageUpdateCheckRequest{ImageRefs: imageRefs}, nil)
}

// newWorkflowCheckService serves one local image per repository named in
// localImages and answers registry lookups through inspect.
func newWorkflowCheckService(
	t *testing.T,
	localImages map[string]string,
	inspect func(imageRef string) (mobyClient.DistributionInspectResult, error),
) (*ImageUpdateService, *database.DB) {
	t.Helper()
	db := setupImageUpdateTestDB(t)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/containers/json") {
			assert.NoError(t, json.MarshalWrite(w, []mobyContainer.Summary{}))
			return
		}
		for imageRef, imageID := range localImages {
			if strings.Contains(r.URL.Path, "/images/"+imageRef+"/json") {
				repository := imageRef[:strings.LastIndex(imageRef, ":")]
				assert.NoError(t, json.MarshalWrite(w, mobyImage.InspectResponse{
					ID:          imageID,
					RepoTags:    []string{imageRef},
					RepoDigests: []string{repository + "@" + digest.FromString(imageID).String()},
				}))
				return
			}
		}
		http.Error(w, "No such image", http.StatusNotFound)
	}))
	t.Cleanup(server.Close)
	registryService := registryInternal.NewContainerRegistryService(registryInternal.ContainerRegistryServiceParams{
		DB: db,
		DockerClient: func(context.Context) (registryInternal.RegistryDaemonClient, error) {
			return &fakeRegistryDaemonClient{
				distributionInspectFn: func(_ context.Context, imageRef string, _ mobyClient.DistributionInspectOptions) (mobyClient.DistributionInspectResult, error) {
					return inspect(imageRef)
				},
			}, nil
		},
		KVService:       kvInternal.NewKVService(db),
		SettingsService: newImageUpdateDefaultSettingsService(t),
	})
	dockerService := newImageUpdateTestDockerService(t, server)
	return NewImageUpdateService(ImageUpdateServiceParams{
		DB:                  db,
		ActivityService:     activityInternal.NewActivityService(db, newImageUpdateDefaultSettingsService(t)),
		SettingsService:     newImageUpdateDefaultSettingsService(t),
		RegistryService:     registryService,
		DockerService:       dockerService,
		EventService:        eventInternal.NewEventService(db, &config.Config{}, nil),
		NotificationService: newTestNotificationService(t, db),
	}), db
}

func shortenImageCheckRetryBackoff(t *testing.T) {
	t.Helper()
	initial, maximum := imageCheckRetryBackoff, imageCheckRetryBackoffMax
	imageCheckRetryBackoff, imageCheckRetryBackoffMax = 10*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { imageCheckRetryBackoff, imageCheckRetryBackoffMax = initial, maximum })
}

func (noopActivities) StartActivity(_ context.Context, req activity.StartRequest) (*types.Activity, error) {
	return &types.Activity{ID: req.ID}, nil
}

func (noopActivities) CompleteActivity(_ context.Context, activityID string, status types.ActivityStatus, _ string, _ *string, _ ...string) (*types.Activity, error) {
	return &types.Activity{ID: activityID, Status: status}, nil
}

func (noopActivities) AppendMessage(context.Context, string, activity.AppendMessageRequest) (*types.ActivityMessage, error) {
	return &types.ActivityMessage{}, nil
}

func (noopActivities) AppendMessages(context.Context, string, []activity.AppendMessageRequest) ([]types.ActivityMessage, error) {
	return nil, nil
}

func (noopActivities) Track(ctx context.Context, _ string) context.Context { return ctx }

func (noopActivities) UpdateActivity(_ context.Context, activityID string, _ activity.UpdateRequest) (*types.Activity, error) {
	return &types.Activity{ID: activityID}, nil
}

func (noopActivities) AwaitActivitySlotBounded(context.Context, string, string) error {
	return nil
}

func newTestNotificationService(t *testing.T, db *database.DB) *notificationInternal.NotificationService {
	t.Helper()
	settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    t.Context(),
		DB:     db,
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, settingsService.Stop(context.WithoutCancel(t.Context())))
	})
	require.NoError(t, db.AutoMigrate(&environmentInternal.Environment{}, &eventInternal.Event{}))
	eventService := eventInternal.NewEventService(db, &config.Config{}, nil)
	return notificationInternal.NewNotificationService(notificationInternal.NotificationServiceParams{
		DB:     db,
		Config: &config.Config{},
		EnvironmentSvc: environmentInternal.NewEnvironmentService(environmentInternal.EnvironmentServiceParams{
			DB: db,
		}),
		EventSvc: eventService,
		APNSSvc: apnsInternal.NewApnsService(apnsInternal.ApnsServiceParams{
			LifecycleCtx:    t.Context(),
			DB:              db,
			Config:          &config.Config{},
			SettingsService: settingsService,
			EventService:    eventService,
		}),
		SettingsService: settingsService,
	})
}

func newImageUpdateTestRegistryService(t *testing.T, db *database.DB, dockerService *dockerInternal.DockerClientService) *registryInternal.ContainerRegistryService {
	t.Helper()

	return registryInternal.NewContainerRegistryService(registryInternal.ContainerRegistryServiceParams{
		DB: db,
		DockerClient: func(ctx context.Context) (registryInternal.RegistryDaemonClient, error) {
			return dockerService.GetClient(ctx)
		},
		KVService:       kvInternal.NewKVService(db),
		SettingsService: newImageUpdateDefaultSettingsService(t),
	})
}

func TestImageUpdateService_MarkImageRefBlocked(t *testing.T) {
	ctx := t.Context()
	db := setupImageUpdateTestDB(t)
	require.NoError(t, db.Create(&[]ImageUpdateRecord{
		{
			ID:           "sha256:digest",
			Repository:   "ghcr.io/team/app",
			Tag:          "1.0",
			UpdateType:   UpdateTypeDigest,
			LatestDigest: new("sha256:scanned"),
			HasUpdate:    true,
		},
		{
			ID:           "sha256:moved",
			Repository:   "ghcr.io/team/app",
			Tag:          "1.0",
			UpdateType:   UpdateTypeDigest,
			LatestDigest: new("sha256:newer"),
			HasUpdate:    true,
		},
		{
			ID:            "container::tag",
			Repository:    "ghcr.io/team/app",
			Tag:           "1.0",
			UpdateType:    UpdateTypeTag,
			LatestVersion: new("1.1"),
			HasUpdate:     true,
		},
		{
			ID:         "sha256:other-tag",
			Repository: "ghcr.io/team/app",
			Tag:        "2.0",
			UpdateType: UpdateTypeDigest,
			HasUpdate:  true,
		},
		{
			ID:         "sha256:current",
			Repository: "ghcr.io/team/app",
			Tag:        "1.0",
			UpdateType: UpdateTypeDigest,
		},
	}).Error)
	svc := &ImageUpdateService{
		db:           db,
		eventService: eventInternal.NewEventService(db, &config.Config{}, nil),
	}
	blockedIDs := func() []string {
		var ids []string
		require.NoError(t, db.Model(&ImageUpdateRecord{}).Where("blocked_reason <> ''").Order("id").Pluck("id", &ids).Error)
		return ids
	}

	require.NoError(t, svc.MarkImageRefBlocked(ctx, "ghcr.io/team/app:1.0", UpdateBlock{
		Reason: "1 critical (limit 0)",
		Policy: "critical=0;high=-1;medium=-1;low=-1",
		Digest: "sha256:scanned",
	}))
	assert.Equal(t, []string{"sha256:digest"}, blockedIDs())

	require.NoError(t, svc.MarkImageRefBlocked(ctx, "ghcr.io/team/app:1.1", UpdateBlock{
		Reason: "1 critical (limit 0)",
		Policy: "critical=0;high=-1;medium=-1;low=-1",
		Digest: "sha256:tag-target",
	}))
	assert.Equal(t, []string{"container::tag", "sha256:digest"}, blockedIDs())

	var tagRecord ImageUpdateRecord
	require.NoError(t, db.Where("id = ?", "container::tag").First(&tagRecord).Error)
	assert.Equal(t, "critical=0;high=-1;medium=-1;low=-1", kit.FromPtr(tagRecord.BlockedPolicy))
	assert.Equal(t, &types.ImageUpdateInfo{
		HasUpdate:      true,
		Blocked:        true,
		BlockedReason:  "1 critical (limit 0)",
		UpdateType:     UpdateTypeTag,
		LatestVersion:  "1.1",
		CheckTime:      tagRecord.CheckTime,
		CurrentVersion: tagRecord.CurrentVersion,
	}, tagRecord.UpdateInfo())
}

func TestSavePreparedUpdateResultWithTx_BlockedState(t *testing.T) {
	seenAt := time.Now().Add(-time.Hour).UTC()
	tests := []struct {
		name        string
		existing    ImageUpdateRecord
		result      types.ImageUpdateResponse
		wantBlocked bool
	}{
		{
			name: "same latest digest keeps the block",
			existing: ImageUpdateRecord{
				UpdateType:   UpdateTypeDigest,
				LatestDigest: new("sha256:new"),
			},
			result: types.ImageUpdateResponse{
				UpdateType:   UpdateTypeDigest,
				HasUpdate:    true,
				LatestDigest: "sha256:new",
			},
			wantBlocked: true,
		},
		{
			name: "new latest digest clears the block",
			existing: ImageUpdateRecord{
				UpdateType:   UpdateTypeDigest,
				LatestDigest: new("sha256:new"),
			},
			result: types.ImageUpdateResponse{
				UpdateType:   UpdateTypeDigest,
				HasUpdate:    true,
				LatestDigest: "sha256:newer",
			},
		},
		{
			name: "no update clears the block",
			existing: ImageUpdateRecord{
				UpdateType:   UpdateTypeDigest,
				LatestDigest: new("sha256:new"),
			},
			result: types.ImageUpdateResponse{
				UpdateType:   UpdateTypeDigest,
				LatestDigest: "sha256:new",
			},
		},
		{
			name: "failed check keeps the block",
			existing: ImageUpdateRecord{
				UpdateType:   UpdateTypeDigest,
				LatestDigest: new("sha256:new"),
			},
			result: types.ImageUpdateResponse{
				UpdateType: UpdateTypeDigest,
				Error:      "registry unavailable",
			},
			wantBlocked: true,
		},
		{
			name: "same latest version keeps the block",
			existing: ImageUpdateRecord{
				UpdateType:    UpdateTypeTag,
				LatestVersion: new("1.1"),
				LatestDigest:  new("sha256:tag"),
			},
			result: types.ImageUpdateResponse{
				UpdateType:    UpdateTypeTag,
				HasUpdate:     true,
				LatestVersion: "1.1",
				LatestDigest:  "sha256:tag",
			},
			wantBlocked: true,
		},
		{
			name: "new latest version clears the block",
			existing: ImageUpdateRecord{
				UpdateType:    UpdateTypeTag,
				LatestVersion: new("1.1"),
				LatestDigest:  new("sha256:tag"),
			},
			result: types.ImageUpdateResponse{
				UpdateType:    UpdateTypeTag,
				HasUpdate:     true,
				LatestVersion: "1.2",
				LatestDigest:  "sha256:tag",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := setupImageUpdateTestDB(t)
			require.NoError(t, db.Create(&ImageUpdateRecord{
				ID:            "sha256:image",
				Repository:    "ghcr.io/team/app",
				Tag:           "1.0",
				UpdateType:    tt.existing.UpdateType,
				LatestVersion: tt.existing.LatestVersion,
				LatestDigest:  tt.existing.LatestDigest,
				LatestSeenAt:  &seenAt,
				HasUpdate:     true,
				BlockedReason: new("1 critical (limit 0)"),
				BlockedPolicy: new("critical=0;high=-1;medium=-1;low=-1"),
			}).Error)

			require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
				return savePreparedUpdateResultWithTx(tx, "sha256:image", "ghcr.io/team/app", "1.0", &tt.result)
			}))

			var saved ImageUpdateRecord
			require.NoError(t, db.Where("id = ?", "sha256:image").First(&saved).Error)
			assert.Equal(t, tt.wantBlocked, saved.UpdateInfo().Blocked)
			assert.Equal(t, tt.wantBlocked, kit.FromPtr(saved.BlockedPolicy) != "")
			assert.Equal(t, tt.wantBlocked && tt.result.HasUpdate, tt.result.Blocked)
			assert.Equal(t, kit.Ternary(tt.result.Blocked, "1 critical (limit 0)", ""), tt.result.BlockedReason)
		})
	}
}
