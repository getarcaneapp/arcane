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

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
	"github.com/google/go-containerregistry/pkg/name"
	ggcrregistry "github.com/google/go-containerregistry/pkg/registry"
	ggcrv1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/random"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/opencontainers/go-digest"
	"github.com/opencontainers/image-spec/specs-go/v1"

	mobyContainer "github.com/moby/moby/api/types/container"
	mobyImage "github.com/moby/moby/api/types/image"
	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/sys/crypto"
	"kit.getarcane.app/updater/labels"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	apnsInternal "getarcane.dev/arcane/v3/internal/apns"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	databaseTesting "getarcane.dev/arcane/v3/internal/database/testing"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	kvInternal "getarcane.dev/arcane/v3/internal/kv"
	notificationInternal "getarcane.dev/arcane/v3/internal/notification"
	registryInternal "getarcane.dev/arcane/v3/internal/registry"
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
		Status             string
	}

	// noopActivities stands in for the activity service in tests that do not inspect activities.
	noopActivities struct{}
)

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
	db := databaseTesting.New(t)
	crypto.InitEncryption(crypto.Config{
		Environment:   "test",
		EncryptionKey: "test-encryption-key-for-testing-32bytes-min",
	})
	return db
}

func setupImageUpdateTestDB(t *testing.T) *database.DB {
	t.Helper()
	return databaseTesting.New(t)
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

	saved, err := svc.db.GetImageUpdate(t.Context(), "sha256:local-image-id")
	require.NoError(t, err)
	assert.Equal(t, UpdateTypeLocal, saved.UpdateType)
	assert.Nil(t, saved.LastError)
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

			saved, err := db.GetImageUpdate(t.Context(), "sha256:local-image-id")
			require.NoError(t, err)
			assert.Equal(t, tt.wantLatestVersion, kit.FromPtr(saved.LatestVersion))
			assert.Equal(t, kit.FromPtr(tt.wantLatestCreated).Unix(), kit.FromPtr(saved.LatestCreated).Unix())
		})
	}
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
	require.NoError(t, db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams{
		ID:             "sha256:old-full",
		Repository:     repository,
		Tag:            "1.2.3",
		HasUpdate:      true,
		UpdateType:     UpdateTypeDigest,
		CurrentVersion: "1.2.3",
		CheckTime:      now,
	}))
	require.NoError(t, db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams{
		ID:             "sha256:old-short",
		Repository:     "team/app",
		Tag:            "1.2.3",
		HasUpdate:      true,
		UpdateType:     UpdateTypeDigest,
		CurrentVersion: "1.2.3",
		CheckTime:      now.Add(time.Minute),
	}))

	// Synthetic ref:: record — must be cleared when new image is pulled.
	syntheticID := "ref::" + repository + "@1.2.3"
	require.NoError(t, db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams{
		ID:             syntheticID,
		Repository:     repository,
		Tag:            "1.2.3",
		HasUpdate:      true,
		UpdateType:     UpdateTypeDigest,
		CurrentVersion: "1.2.3",
		CheckTime:      now,
	}))

	// Project preview rows for the same source reference: a digest preview is
	// satisfied by the pull, a pending tag move is not.
	oldDigest := "sha256:old-project"
	require.NoError(t, db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams{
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
	}))
	require.NoError(t, db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams{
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
	}))
	newerDigest := digest.FromString("mark-up-to-date-newer").String()
	require.NoError(t, db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams{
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
	}))
	require.NoError(t, db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams{
		ID:          "project::proj::broken",
		ProjectID:   "proj",
		ServiceName: "broken",
		Repository:  repository,
		Tag:         "1.2.3",
		LastError:   new("registry unreachable"),
		CheckTime:   now,
	}))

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

	projectDigestRecord, err := db.GetImageUpdate(t.Context(), "project::proj::web")
	require.NoError(t, err)
	assert.False(t, projectDigestRecord.HasUpdate, "project digest preview must be refreshed after pull")
	assert.Equal(t, localDigest, kit.FromPtr(projectDigestRecord.CurrentDigest))
	assert.Equal(t, localDigest, kit.FromPtr(projectDigestRecord.LatestDigest))
	assert.True(t, projectDigestRecord.CheckTime.After(now))

	projectTagRecord, err := db.GetImageUpdate(t.Context(), "project::proj::api")
	require.NoError(t, err)
	assert.True(t, projectTagRecord.HasUpdate, "project tag preview is not satisfied by pulling the same tag")
	assert.Equal(t, "1.3.0", kit.FromPtr(projectTagRecord.LatestVersion))

	projectNewerRecord, err := db.GetImageUpdate(t.Context(), "project::proj::worker")
	require.NoError(t, err)
	assert.True(t, projectNewerRecord.HasUpdate, "a preview targeting a digest other than the pulled one is kept")
	assert.Equal(t, newerDigest, kit.FromPtr(projectNewerRecord.LatestDigest))

	projectFailedRecord, err := db.GetImageUpdate(t.Context(), "project::proj::broken")
	require.NoError(t, err)
	assert.Equal(t, "registry unreachable", kit.FromPtr(projectFailedRecord.LastError), "a failed preview check is not cleared by a pull")

	// Sha256 records for old images that other containers are still running must stay HasUpdate=true.
	fullRecord, err := db.GetImageUpdate(t.Context(), "sha256:old-full")
	require.NoError(t, err)
	assert.True(t, fullRecord.HasUpdate, "sha256 record for old image still in use must not be cleared")

	shortRecord, err := db.GetImageUpdate(t.Context(), "sha256:old-short")
	require.NoError(t, err)
	assert.True(t, shortRecord.HasUpdate, "sha256 record for old image still in use must not be cleared")

	// Synthetic ref:: record must be cleared since a fresh image was pulled.
	synthRecord, err := db.GetImageUpdate(t.Context(), syntheticID)
	require.NoError(t, err)
	assert.False(t, synthRecord.HasUpdate, "synthetic ref:: record must be cleared after pull")

	// The newly pulled image record must be saved as up-to-date.
	currentRecord, err := db.GetImageUpdate(t.Context(), "sha256:local-image-id")
	require.NoError(t, err)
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
	svc := &ImageUpdateService{db: db, eventService: eventInternal.NewEventService(db, &config.Config{}, nil)}

	imageID := "sha256:test456"
	repo := "docker.io/library/redis"
	tag := "alpine"

	tests := []struct {
		existingRecord   *database.ImageUpdate
		newResult        *types.ImageUpdateResponse
		name             string
		reason           string
		expectNotifReset bool
	}{
		{
			name: "digest changed - should reset",
			existingRecord: &database.ImageUpdate{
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
			existingRecord: &database.ImageUpdate{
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
			existingRecord: &database.ImageUpdate{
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
			existingRecord: &database.ImageUpdate{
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
			err := db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams(*tt.existingRecord))
			require.NoError(t, err)

			// Verify it was marked as notified
			check, err := db.GetImageUpdate(t.Context(), imageID)
			require.NoError(t, err)
			assert.True(t, check.NotificationSent, "existing record should be marked as notified")

			require.NoError(t, svc.saveUpdateResult(t.Context(), imageID, repo, tag, tt.newResult))

			// Verify the result
			updated, err := db.GetImageUpdate(t.Context(), imageID)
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
	svc := &ImageUpdateService{db: db, eventService: eventInternal.NewEventService(db, &config.Config{}, nil)}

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

			existing := &database.ImageUpdate{
				ID:             imageID,
				Repository:     repo,
				Tag:            tag,
				HasUpdate:      false,
				CurrentVersion: tag,
				CurrentDigest:  new("sha256:current"),
				LatestDigest:   new("sha256:current"),
				CheckTime:      checkTime,
			}
			require.NoError(t, db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams(*existing)))

			result := &types.ImageUpdateResponse{
				Error:     tt.resultError,
				CheckTime: time.Now(),
			}
			require.NoError(t, svc.saveUpdateResult(t.Context(), imageID, repo, tag, result))

			saved, err := db.GetImageUpdate(t.Context(), imageID)
			require.NoError(t, err)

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
	svc := &ImageUpdateService{db: db, eventService: eventInternal.NewEventService(db, &config.Config{}, nil)}
	imageID := "sha256:seen"
	repo := "docker.io/library/nginx"
	tag := "latest"
	firstSeen := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	save := func(checkTime time.Time, hasUpdate bool, latestDigest, checkErr string) database.ImageUpdate {
		t.Helper()
		require.NoError(t, svc.saveUpdateResult(t.Context(), imageID, repo, tag, &types.ImageUpdateResponse{
			HasUpdate:     hasUpdate,
			UpdateType:    UpdateTypeDigest,
			CurrentDigest: "sha256:current",
			LatestDigest:  latestDigest,
			Error:         checkErr,
			CheckTime:     checkTime,
		}))
		saved, err := db.GetImageUpdate(t.Context(), imageID)
		require.NoError(t, err)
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

func TestImageUpdateService_MarkUpdatesAsNotified(t *testing.T) {
	db := setupImageUpdateTestDB(t)
	svc := &ImageUpdateService{db: db}
	pending := []database.ImageUpdate{
		{ID: "unchanged", HasUpdate: true},
		{ID: "rechecked", HasUpdate: true},
		{ID: "changed-digest", HasUpdate: true},
		{ID: "changed-version", HasUpdate: true, LatestVersion: new("v1")},
	}
	for i := range 200 {
		pending = append(pending, database.ImageUpdate{
			ID:            fmt.Sprintf("sha256:img%d", i),
			CheckTime:     time.Unix(100, 0).UTC(),
			LatestDigest:  new("sha256:latest"),
			LatestVersion: new("v2"),
			HasUpdate:     true,
		})
	}
	for _, record := range pending {
		require.NoError(t, db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams(record)))
	}
	require.NoError(t, db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams{ID: "excluded", HasUpdate: true}))

	// These rows changed while the notification was in flight.
	require.NoError(t, db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams{ID: "rechecked", HasUpdate: true, CheckTime: time.Now()}))
	require.NoError(t, db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams{ID: "changed-digest", HasUpdate: true, LatestDigest: new("sha256:newer")}))
	require.NoError(t, db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams{ID: "changed-version", HasUpdate: true, LatestVersion: new("v2")}))

	require.NoError(t, svc.MarkUpdatesAsNotified(t.Context(), pending))

	rows, err := db.ListUnnotifiedImageUpdates(t.Context())
	require.NoError(t, err)
	remaining := make([]string, 0, len(rows))
	for _, row := range rows {
		remaining = append(remaining, row.ID)
	}
	assert.ElementsMatch(t, []string{"excluded", "changed-digest", "changed-version"}, remaining)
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
		require.NoError(t, db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams{
			ID:         id,
			Repository: "test/repo",
			Tag:        "latest",
		}))
	}

	require.NoError(t, svc.CleanupOrphanedRecords(t.Context(), false))

	rows, err := db.ListCheckedImageNames(t.Context())
	require.NoError(t, err)
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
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
	_, err := db.SaveNotificationSetting(t.Context(), database.SaveNotificationSettingParams{
		Provider: string(notifications.NotificationProviderGeneric),
		Enabled:  new(true),
		Config:   database.JSON{"webhookUrl": server.URL, "method": "POST", "contentType": "application/json"},
	})
	require.NoError(t, err)
	return &calls
}

// TestImageUpdateService_SendBatchNotifications_FiltersByUpdateCheckEligibility
// covers issue #3532: containers excluded from automatic installation keep
// receiving notifications, while the update-check label, stale container
// records, and images used only by opted-out containers are held back.
func TestImageUpdateService_SendBatchNotifications_FiltersByUpdateCheckEligibility(t *testing.T) {
	db := setupImageUpdateTestDB(t)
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

	records := []database.ImageUpdate{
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
	for _, record := range records {
		require.NoError(t, db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams(record)))
	}

	require.NoError(t, svc.SendBatchUpdateNotifications(t.Context()))

	require.EqualValues(t, 1, calls.Load(), "eligible records are delivered in one batch")
	notified := map[string]bool{}
	for _, record := range records {
		reloaded, err := db.GetImageUpdate(t.Context(), record.ID)
		require.NoError(t, err)
		notified[record.ID] = reloaded.NotificationSent
	}
	assert.True(t, notified["sha256:install-excluded"], "updater=false still notifies")
	assert.True(t, notified["sha256:shared"], "one monitored consumer keeps the image notified")
	assert.False(t, notified["sha256:unused"], "nothing uses the image")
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
	resumed, err := db.GetImageUpdate(t.Context(), "container::unmonitored")
	require.NoError(t, err)
	assert.True(t, resumed.NotificationSent)
}

func TestImageUpdateService_SendBatchNotifications_DetachesCanceledContext(t *testing.T) {
	db := setupImageUpdateTestDB(t)

	// A provider that actually delivers (returns 200), so the record is only marked
	// notified when the send genuinely reaches it.
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	_, err := db.SaveNotificationSetting(t.Context(), database.SaveNotificationSettingParams{
		Provider: string(notifications.NotificationProviderGeneric),
		Enabled:  new(true),
		Config: database.JSON{
			"webhookUrl":  server.URL,
			"method":      "POST",
			"contentType": "application/json",
		},
	})
	require.NoError(t, err)

	notif := newTestNotificationService(t, db)
	dockerService := newImageUpdateNotificationDockerService(t, []mobyContainer.Summary{{ID: "app", ImageID: "sha256:img1", Image: "test/repo:latest"}})
	svc := NewImageUpdateService(ImageUpdateServiceParams{
		DB:                  db,
		EventService:        eventInternal.NewEventService(db, &config.Config{}, nil),
		ActivityService:     activityInternal.NewActivityService(db, newImageUpdateDefaultSettingsService(t)),
		SettingsService:     newImageUpdateDefaultSettingsService(t),
		RegistryService:     newImageUpdateTestRegistryService(t, db, dockerService),
		DockerService:       dockerService,
		NotificationService: notif,
	})

	rec := database.ImageUpdate{
		ID:               "sha256:img1",
		Repository:       "test/repo",
		Tag:              "latest",
		HasUpdate:        true,
		NotificationSent: false,
	}
	require.NoError(t, db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams(rec)))

	// Simulate the post-activity-completion state: the tracked ctx is already
	// canceled. Derive it from a lifecycle-marked parent to mirror production,
	// where every request/scheduler ctx inherits the marker via the server
	// BaseContext — the detach must work even then.
	ctx, cancel := context.WithCancel(activity.WithAppLifecycleContext(t.Context()))
	cancel()

	require.NoError(t, svc.SendBatchUpdateNotifications(ctx))

	// The provider being reached, and the record being marked notified, both prove
	// ListUnnotifiedImageUpdates + the send + MarkUpdatesAsNotified ran despite the canceled
	// parent ctx (issue #2920).
	require.EqualValues(t, 1, calls.Load())
	reloaded, err := db.GetImageUpdate(t.Context(), "sha256:img1")
	require.NoError(t, err)
	assert.True(t, reloaded.NotificationSent)
}

// TestImageUpdateService_SendBatchNotifications_NoEligibleProviders_LeavesUnnotified
// is the regression guard for issue #3079: a background check that finds an update
// while no provider has the image-update event enabled must NOT mark the record
// notified — otherwise, once the user later configures a provider, the still-pending
// update is permanently suppressed (it only re-surfaces on a future digest change).
func TestImageUpdateService_SendBatchNotifications_NoEligibleProviders_LeavesUnnotified(t *testing.T) {
	db := setupImageUpdateTestDB(t)

	notif := newTestNotificationService(t, db)
	dockerService := newImageUpdateNotificationDockerService(t, []mobyContainer.Summary{{ID: "app", ImageID: "sha256:img-no-provider", Image: "test/repo:latest"}})
	svc := NewImageUpdateService(ImageUpdateServiceParams{
		DB:                  db,
		EventService:        eventInternal.NewEventService(db, &config.Config{}, nil),
		ActivityService:     activityInternal.NewActivityService(db, newImageUpdateDefaultSettingsService(t)),
		SettingsService:     newImageUpdateDefaultSettingsService(t),
		RegistryService:     newImageUpdateTestRegistryService(t, db, dockerService),
		DockerService:       dockerService,
		NotificationService: notif,
	})

	rec := database.ImageUpdate{
		ID:               "sha256:img-no-provider",
		Repository:       "test/repo",
		Tag:              "latest",
		HasUpdate:        true,
		NotificationSent: false,
	}
	require.NoError(t, db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams(rec)))

	require.NoError(t, svc.SendBatchUpdateNotifications(t.Context()))

	reloaded, err := db.GetImageUpdate(t.Context(), "sha256:img-no-provider")
	require.NoError(t, err)
	assert.False(t, reloaded.NotificationSent)

	unnotified, err := db.ListUnnotifiedImageUpdates(t.Context())
	require.NoError(t, err)
	require.Len(t, unnotified, 1)
	require.Equal(t, "sha256:img-no-provider", unnotified[0].ID)
}

// TestImageUpdateService_SendBatchNotifications_PartialFailureStillMarksNotified
// guards the duplicate-notification bug: when one provider delivers and another
// fails, the record must still be marked notified — otherwise the healthy provider
// re-sends the same update on every poll until the broken provider is fixed.
func TestImageUpdateService_SendBatchNotifications_PartialFailureStillMarksNotified(t *testing.T) {
	db := setupImageUpdateTestDB(t)

	healthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer healthy.Close()
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer broken.Close()

	for _, setting := range []database.SaveNotificationSettingParams{
		{
			Provider: string(notifications.NotificationProviderGeneric),
			Enabled:  new(true),
			Config: database.JSON{
				"webhookUrl":  healthy.URL,
				"method":      "POST",
				"contentType": "application/json",
			},
		},
		{
			Provider: string(notifications.NotificationProviderGotify),
			Enabled:  new(true),
			Config: database.JSON{
				"host":       strings.TrimPrefix(broken.URL, "http://"),
				"token":      "A12345678901234",
				"disableTls": true,
			},
		},
	} {
		_, err := db.SaveNotificationSetting(t.Context(), setting)
		require.NoError(t, err)
	}

	notif := newTestNotificationService(t, db)
	dockerService := newImageUpdateNotificationDockerService(t, []mobyContainer.Summary{{ID: "app", ImageID: "sha256:img-partial", Image: "test/repo:latest"}})
	svc := NewImageUpdateService(ImageUpdateServiceParams{
		DB:                  db,
		EventService:        eventInternal.NewEventService(db, &config.Config{}, nil),
		ActivityService:     activityInternal.NewActivityService(db, newImageUpdateDefaultSettingsService(t)),
		SettingsService:     newImageUpdateDefaultSettingsService(t),
		RegistryService:     newImageUpdateTestRegistryService(t, db, dockerService),
		DockerService:       dockerService,
		NotificationService: notif,
	})

	rec := database.ImageUpdate{
		ID:               "sha256:img-partial",
		Repository:       "test/repo",
		Tag:              "latest",
		HasUpdate:        true,
		NotificationSent: false,
	}
	require.NoError(t, db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams(rec)))

	require.NoError(t, svc.SendBatchUpdateNotifications(t.Context()))

	reloaded, err := db.GetImageUpdate(t.Context(), "sha256:img-partial")
	require.NoError(t, err)
	assert.True(t, reloaded.NotificationSent)
}

func newImageUpdateTestDockerService(t *testing.T, server *httptest.Server) *dockerInternal.DockerClientService {
	t.Helper()
	return dockerInternal.NewDockerClientService(t.Context(), nil, newImageUpdateDefaultSettingsService(t), dockerInternal.ClientServiceOptions{}).WithClient(newImageUpdateTestDockerClient(t, server))
}

func newImageUpdateDefaultSettingsService(t *testing.T) *settingsInternal.SettingsService {
	t.Helper()
	ctx := t.Context()
	db := databaseTesting.New(t)
	settingsEnv, err := settingsInternal.LoadEnv()
	require.NoError(t, err)
	service, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    ctx,
		DB:     db,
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
	db := setupImageUpdateTestDB(t)
	svc := NewImageUpdateService(ImageUpdateServiceParams{
		DB:              db,
		SettingsService: newImageUpdateDefaultSettingsService(t),
		RegistryService: newImageUpdateTestRegistryService(t, db, dockerService),
		DockerService:   dockerService,
	})

	usage, err := svc.loadImageUsage(t.Context())
	require.NoError(t, err)
	got, err := svc.monitoredImageRefs(t.Context(), usage)

	require.NoError(t, err)
	assert.Equal(t, []string{enabledRef, sharedRef, runningOnlyRef, stoppedOnlyRef, pinnedRef}, got)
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

	server := newImageUpdateDiscoveryServer(t, images, containers)
	t.Cleanup(server.Close)
	svc := &ImageUpdateService{
		db:              setupImageUpdateTestDB(t),
		settingsService: newImageUpdateDefaultSettingsService(t),
		dockerService:   newImageUpdateTestDockerService(t, server),
	}
	usage, err := svc.loadImageUsage(t.Context())
	require.NoError(t, err)
	got, err := svc.monitoredImageRefs(t.Context(), usage)

	require.NoError(t, err)
	assert.Equal(t, []string{labelDisabledRef, uiExcludedRef, sharedRef}, got)
}

func (testProjectRow) TableName() string { return "projects" }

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

func TestImageCheckWorkflowDefinitions(t *testing.T) {
	harness := flowtest.New(t, noopActivities{})
	require.NoError(t, NewImageUpdateService(ImageUpdateServiceParams{}).RegisterWorkflows(harness.Engine))
	flowtest.AssertDefinitions(t, harness)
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
	for _, record := range []database.SaveImageUpdateParams{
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
	} {
		require.NoError(t, db.SaveImageUpdate(ctx, record))
	}
	svc := &ImageUpdateService{
		db:           db,
		eventService: eventInternal.NewEventService(db, &config.Config{}, nil),
	}
	blockedIDs := func() []string {
		var ids []string
		for _, id := range []string{"container::tag", "sha256:current", "sha256:digest", "sha256:moved", "sha256:other-tag"} {
			record, err := db.GetImageUpdate(ctx, id)
			require.NoError(t, err)
			if kit.FromPtr(record.BlockedReason) != "" {
				ids = append(ids, id)
			}
		}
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

	tagRecord, err := db.GetImageUpdate(t.Context(), "container::tag")
	require.NoError(t, err)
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
		existing    database.ImageUpdate
		result      types.ImageUpdateResponse
		wantBlocked bool
	}{
		{
			name: "same latest digest keeps the block",
			existing: database.ImageUpdate{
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
			existing: database.ImageUpdate{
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
			existing: database.ImageUpdate{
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
			existing: database.ImageUpdate{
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
			existing: database.ImageUpdate{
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
			existing: database.ImageUpdate{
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
			require.NoError(t, db.SaveImageUpdate(t.Context(), database.SaveImageUpdateParams{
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
			}))

			svc := &ImageUpdateService{db: db, eventService: eventInternal.NewEventService(db, &config.Config{}, nil)}
			require.NoError(t, svc.saveUpdateResult(t.Context(), "sha256:image", "ghcr.io/team/app", "1.0", &tt.result))

			saved, err := db.GetImageUpdate(t.Context(), "sha256:image")
			require.NoError(t, err)
			assert.Equal(t, tt.wantBlocked, saved.UpdateInfo().Blocked)
			assert.Equal(t, tt.wantBlocked, kit.FromPtr(saved.BlockedPolicy) != "")
			assert.Equal(t, tt.wantBlocked && tt.result.HasUpdate, tt.result.Blocked)
			assert.Equal(t, kit.Ternary(tt.result.Blocked, "1 critical (limit 0)", ""), tt.result.BlockedReason)
		})
	}
}
