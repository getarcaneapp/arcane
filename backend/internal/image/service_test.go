package image

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"

	mobyAuthConfig "github.com/moby/moby/api/pkg/authconfig"
	mobyContainer "github.com/moby/moby/api/types/container"
	mobyImage "github.com/moby/moby/api/types/image"
	mobyRegistry "github.com/moby/moby/api/types/registry"
	mobyClient "github.com/moby/moby/client"

	"kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	databaseTesting "getarcane.dev/arcane/v3/internal/database/testing"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	imageupdateInternal "getarcane.dev/arcane/v3/internal/imageupdate"
	kvInternal "getarcane.dev/arcane/v3/internal/kv"
	registryInternal "getarcane.dev/arcane/v3/internal/registry"
	"getarcane.dev/arcane/v3/internal/scheduler/flow/flowtest"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	vulnerabilityInternal "getarcane.dev/arcane/v3/internal/vulnerability"
	"getarcane.dev/arcane/v3/pkg/imageref"
	"getarcane.dev/types/v3"
)

func setupImageProjectTestDB(t *testing.T) *database.DB {
	t.Helper()
	return databaseTesting.New(t)
}

func TestMapDockerImagesToDTOs_PopulatesPinnedReferences(t *testing.T) {
	pinnedRef := "ghcr.io/syncthing/syncthing:2.1.3@sha256:8c8ff37ab6aa8be23b700648a90fa9412e214852e9fd6ea8477c8334792daec0"
	const pinnedDigest = "ghcr.io/syncthing/syncthing@sha256:8c8ff37ab6aa8be23b700648a90fa9412e214852e9fd6ea8477c8334792daec0"
	const regularDigest = "nginx@sha256:8c8ff37ab6aa8be23b700648a90fa9412e214852e9fd6ea8477c8334792daec0"
	dockerImages := []mobyImage.Summary{
		{
			ID:          "sha256:pinned-image",
			RepoTags:    []string{pinnedDigest},
			RepoDigests: []string{pinnedDigest},
			Size:        12345,
		},
		{
			ID:          "sha256:regular-image",
			RepoTags:    []string{regularDigest, "nginx:alpine"},
			RepoDigests: []string{regularDigest},
			Size:        67890,
		},
	}
	containers := []mobyContainer.Summary{
		{
			ID:      "c-pinned",
			ImageID: "sha256:pinned-image",
			Image:   pinnedRef,
			Names:   []string{"/syncthing"},
		},
		{
			ID:      "c-regular",
			ImageID: "sha256:regular-image",
			Image:   "nginx:alpine",
			Names:   []string{"/nginx"},
		},
	}

	usageMap := dockerInternal.BuildImageUsageMap(containers, nil)
	items := MapDockerImagesToDTOs(dockerImages, containers, usageMap, nil, nil)

	require.Len(t, items, 2)

	assert.Equal(t, "sha256:pinned-image", items[0].ID)
	assert.Equal(t, "ghcr.io/syncthing/syncthing", items[0].Repo)
	assert.Equal(t, "<none>", items[0].Tag)
	assert.Empty(t, items[0].RepoTags)
	assert.Equal(t, []string{pinnedDigest}, items[0].RepoDigests)
	assert.Equal(t, []string{pinnedRef}, items[0].PinnedReferences)
	assert.True(t, items[0].InUse)

	assert.Equal(t, "sha256:regular-image", items[1].ID)
	assert.Equal(t, "nginx", items[1].Repo)
	assert.Equal(t, "alpine", items[1].Tag)
	assert.Equal(t, []string{"nginx:alpine"}, items[1].RepoTags)
	assert.Equal(t, []string{regularDigest}, items[1].RepoDigests)
	assert.Nil(t, items[1].PinnedReferences)
	assert.True(t, items[1].InUse)
}

func TestImageService_GetUpdateInfoByImageRefs_MatchesCanonicalAndFamiliarRepos(t *testing.T) {
	db := databaseTesting.New(t)

	svc := NewImageService(ImageServiceParams{
		DB: db,
	})
	now := time.Now().UTC()

	records := []database.ImageUpdate{
		{
			ID:             "sha256:nginx-latest",
			Repository:     "docker.io/library/nginx",
			Tag:            "latest",
			HasUpdate:      true,
			UpdateType:     "digest",
			CurrentVersion: "latest",
			CheckTime:      now,
		},
		{
			ID:             "sha256:redis-seven",
			Repository:     "library/redis",
			Tag:            "7",
			HasUpdate:      false,
			UpdateType:     "digest",
			CurrentVersion: "7",
			CheckTime:      now.Add(-time.Minute),
		},
	}

	for _, record := range records {
		_, createErr := db.CreateImageUpdate(t.Context(), database.CreateImageUpdateParams(record))
		require.NoError(t, createErr)
	}

	updates, err := svc.GetUpdateInfoByImageRefs(t.Context(), []string{
		"nginx:latest",
		"docker.io/library/nginx:latest",
		"redis:7",
	})
	require.NoError(t, err)

	require.Contains(t, updates, "nginx:latest")
	require.Contains(t, updates, "docker.io/library/nginx:latest")
	require.Contains(t, updates, "redis:7")
	assert.True(t, updates["nginx:latest"].HasUpdate)
	assert.True(t, updates["docker.io/library/nginx:latest"].HasUpdate)
	assert.False(t, updates["redis:7"].HasUpdate)
}

func setupImageServiceAuthTest(t *testing.T) (*ImageService, *database.DB) {
	t.Helper()

	db := databaseTesting.New(t)

	crypto.InitEncryption(crypto.Config{
		Environment:   string(config.AppEnvironmentTest),
		EncryptionKey: "test-encryption-key-for-testing-32bytes-min",
	})

	return NewImageService(ImageServiceParams{
		RegistryService: registryInternal.NewContainerRegistryService(registryInternal.ContainerRegistryServiceParams{
			DB:        db,
			KVService: kvInternal.NewKVService(db),
		}),
	}), db
}

func createTestPullRegistry(t *testing.T, db *database.DB, localUrl, username, token string) {
	t.Helper()

	encryptedToken, err := crypto.Encrypt(token)
	require.NoError(t, err)

	require.NoError(t, db.SaveContainerRegistry(t.Context(), database.SaveContainerRegistryParams{
		ID:              uuid.New().String(),
		URL:             localUrl,
		Username:        username,
		Token:           encryptedToken,
		Enabled:         true,
		RegistryType:    registryInternal.RegistryTypeGeneric,
		RepositoryNames: database.StringSlice{},
		CreatedAt:       time.Now(),
	}))
}

func TestGetPullOptionsWithAuth_DBRegistryUsesValidCredentials(t *testing.T) {
	svc, db := setupImageServiceAuthTest(t)
	createTestPullRegistry(t, db, "https://index.docker.io/v1/", "docker-user", "docker-token")

	pullOptions := slices.Collect(svc.PullOptionsWithAuth(t.Context(), "docker.io/library/nginx:latest", nil))
	require.NotEmpty(t, pullOptions)

	authCfg := decodeRegistryAuth(t, pullOptions[0].RegistryAuth)
	assert.Equal(t, "docker-user", authCfg.Username)
	assert.Equal(t, "docker-token", authCfg.Password)
	assert.Equal(t, "https://index.docker.io/v1/", authCfg.ServerAddress)
}

func TestGetPullOptionsWithAuth_ExternalCredentialsOverrideDBRegistry(t *testing.T) {
	svc, db := setupImageServiceAuthTest(t)
	createTestPullRegistry(t, db, "https://registry.example.com", "db-user", "db-token")

	pullOptions := slices.Collect(svc.PullOptionsWithAuth(t.Context(), "registry.example.com/team/app:latest", []types.ContainerRegistryCredential{
		{
			URL:      "https://registry.example.com",
			Username: "external-user",
			Token:    "external-token",
			Enabled:  true,
		},
	}))
	require.NotEmpty(t, pullOptions)

	authCfg := decodeRegistryAuth(t, pullOptions[0].RegistryAuth)
	assert.Equal(t, "external-user", authCfg.Username)
	assert.Equal(t, "external-token", authCfg.Password)
	assert.Equal(t, "registry.example.com", authCfg.ServerAddress)
}

func TestImageServicePullImageRetriesAnonymouslyAfterAuthRejected(t *testing.T) {
	db := setupImageProjectTestDB(t)
	eventService := eventInternal.NewEventService(db, &config.Config{}, nil)
	var authHeaders []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/images/create") {
			http.NotFound(w, r)
			return
		}
		assert.True(t, eventService.Correlation.ShouldSuppress("image", "", "registry.example.com/team/app:latest", ""))
		assert.False(t, eventService.Correlation.ShouldSuppress("image", "", "registry.example.com/team/other:latest", ""))
		authHeaders = append(authHeaders, r.Header.Get(mobyRegistry.AuthHeader))
		if len(authHeaders) == 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte("{\"status\":\"Pulled anonymously\"}\n"))
	}))
	t.Cleanup(server.Close)

	imageSvc := NewImageService(ImageServiceParams{
		DB:            db,
		DockerService: newImageTestDockerService(t, server),
		RegistryService: registryInternal.NewContainerRegistryService(registryInternal.ContainerRegistryServiceParams{
			DB:        db,
			KVService: kvInternal.NewKVService(db),
		}),
		EventService: eventService,
	})

	err := imageSvc.PullImage(t.Context(), "registry.example.com/team/app:latest", io.Discard, types.SystemUser, []types.ContainerRegistryCredential{
		{
			URL:      "https://registry.example.com",
			Username: "external-user",
			Token:    "external-token",
			Enabled:  true,
		},
	})
	require.NoError(t, err)
	require.Len(t, authHeaders, 2)
	assert.NotEmpty(t, authHeaders[0])
	assert.Empty(t, authHeaders[1])
}

func TestPruneImagesRemovesImageReferencedByAnotherRepository(t *testing.T) {
	db := setupImageProjectTestDB(t)
	settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    t.Context(),
		DB:     db,
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, settingsService.Stop(context.WithoutCancel(t.Context()))) })

	var requested []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, ref, _ := strings.Cut(r.URL.Path, "/images/")
		switch {
		case ref == "json":
			_, _ = io.WriteString(w, `[{"Id":"sha256:app","RepoTags":["app:1"],"RepoDigests":["app@sha256:abc","mirror.example.com/app@sha256:abc"],"Size":100,"SharedSize":-1},`+
				`{"Id":"sha256:tools","RepoTags":["ghcr.io/getarcaneapp/tools:latest"]}]`)
			return
		case r.Method != http.MethodDelete:
			_, _ = io.WriteString(w, `[]`)
			return
		}
		requested = append(requested, ref)
		switch ref {
		case "app:1":
			_, _ = io.WriteString(w, `[{"Untagged":"app:1"},{"Untagged":"app@sha256:abc"}]`)
		case "mirror.example.com/app@sha256:abc":
			_, _ = io.WriteString(w, `[{"Untagged":"mirror.example.com/app@sha256:abc"},{"Deleted":"sha256:app"}]`)
		case "sha256:app":
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"message":"image is referenced in multiple repositories"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"message":"No such image"}`)
		}
	}))
	t.Cleanup(server.Close)

	dockerService := newImageTestDockerService(t, server)
	imageSvc := NewImageService(ImageServiceParams{
		DB:                   db,
		DockerService:        dockerService,
		EventService:         eventInternal.NewEventService(db, &config.Config{}, nil),
		SettingsService:      settingsService,
		ImageUpdateService:   imageupdateInternal.NewImageUpdateService(imageupdateInternal.ImageUpdateServiceParams{DB: db, DockerService: dockerService}),
		VulnerabilityService: vulnerabilityInternal.NewVulnerabilityService(vulnerabilityInternal.VulnerabilityServiceParams{DB: db, Config: &config.Config{}, DockerService: dockerService}),
	})

	report, err := imageSvc.PruneImages(t.Context(), types.PruneImagesOptions{Mode: types.PruneImageModeAll})
	require.NoError(t, err)
	assert.Equal(t, []string{"sha256:app", "app:1", "app@sha256:abc", "mirror.example.com/app@sha256:abc"}, requested)
	assert.Contains(t, report.ImagesDeleted, mobyImage.DeleteResponse{Deleted: "sha256:app"})
	assert.EqualValues(t, 100, report.SpaceReclaimed)
}

func decodeRegistryAuth(t *testing.T, encoded string) mobyRegistry.AuthConfig {
	t.Helper()

	cfg, err := mobyAuthConfig.Decode(encoded)
	require.NoError(t, err)
	return *cfg
}

func newImageTestDockerService(t *testing.T, server *httptest.Server) *dockerInternal.DockerClientService {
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
	return dockerInternal.NewDockerClientService(t.Context(), nil, settingsService, dockerInternal.ClientServiceOptions{}).WithClient(newTestDockerClient(t, server))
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

func TestImageServiceContainerTagUpdatesStayScoped(t *testing.T) {
	db := databaseTesting.New(t)
	svc := NewImageService(ImageServiceParams{
		DB: db,
	})
	now := time.Now().UTC()
	firstLabels := map[string]string{
		"com.getarcaneapp.arcane.updater.strategy":   "tag",
		"com.getarcaneapp.arcane.updater.constraint": "3.x",
	}
	secondLabels := map[string]string{
		"com.getarcaneapp.arcane.updater.strategy":   "tag",
		"com.getarcaneapp.arcane.updater.constraint": "4.x",
	}
	firstTarget, secondTarget := "3.2.0", "4.0.0"
	records := []database.ImageUpdate{
		{
			ID:             "shared-image",
			Repository:     "docker.io/library/example",
			Tag:            "3.1.0",
			CurrentVersion: "3.1.0",
			UpdateType:     "digest",
			CheckTime:      now,
		},
		{
			ID: "container::first",
			PolicyKey: imageref.UpdatePolicyKey(
				"example:3.1.0",
				firstLabels,
			),
			ContainerID:    "first",
			ImageID:        "shared-image",
			Repository:     "docker.io/library/example",
			Tag:            "3.1.0",
			CurrentVersion: "3.1.0",
			LatestVersion:  &firstTarget,
			HasUpdate:      true,
			UpdateType:     "tag",
			CheckTime:      now.Add(time.Second),
		},
		{
			ID: "container::second",
			PolicyKey: imageref.UpdatePolicyKey(
				"example:3.1.0",
				secondLabels,
			),
			ContainerID:    "second",
			ImageID:        "shared-image",
			Repository:     "docker.io/library/example",
			Tag:            "3.1.0",
			CurrentVersion: "3.1.0",
			LatestVersion:  &secondTarget,
			HasUpdate:      true,
			UpdateType:     "tag",
			CheckTime:      now.Add(2 * time.Second),
		},
	}
	for _, record := range records {
		_, createErr := db.CreateImageUpdate(t.Context(), database.CreateImageUpdateParams(record))
		require.NoError(t, createErr)
	}
	scoped, err := svc.GetUpdateInfoByContainers(
		t.Context(),
		[]mobyContainer.Summary{
			{
				ID:     "first",
				Image:  "example:3.1.0",
				Labels: firstLabels,
			},
			{
				ID:     "second",
				Image:  "example:3.1.0",
				Labels: secondLabels,
			},
			{ID: "unseen"},
		},
	)
	require.NoError(t, err)
	require.Len(t, scoped, 2)
	require.Equal(t, firstTarget, scoped["first"].LatestVersion)
	require.Equal(t, secondTarget, scoped["second"].LatestVersion)
	byImage, err := svc.GetUpdateInfoByContainers(t.Context(), []mobyContainer.Summary{{ID: "digest", Image: "other:latest", ImageID: "shared-image"}})
	require.NoError(t, err)
	require.False(t, byImage["digest"].HasUpdate)
	require.Equal(t, "digest", byImage["digest"].UpdateType)
	byRef, err := svc.GetUpdateInfoByImageRefs(t.Context(), []string{"example:3.1.0"})
	require.NoError(t, err)
	require.False(t, byRef["example:3.1.0"].HasUpdate)
	require.Empty(t, byRef["example:3.1.0"].LatestVersion)
	require.Equal(t, firstTarget, buildUpdateMap(records[:2])["shared-image"].UpdateInfo().LatestVersion)
	failed := database.ImageUpdate{
		ImageID:     "shared-image",
		ContainerID: "first",
		UpdateType:  imageupdateInternal.UpdateTypeTag,
		LastError:   new("tag listing failed"),
	}
	require.Equal(t, "tag listing failed", buildUpdateMap([]database.ImageUpdate{records[0], failed})["shared-image"].UpdateInfo().Error)
	for _, ordered := range [][]database.ImageUpdate{records, {records[2], records[1], records[0]}} {
		aggregate := buildUpdateMap(ordered)["shared-image"]
		require.True(t, aggregate.HasUpdate)
		require.Empty(t, aggregate.CurrentVersion)
		require.Nil(t, aggregate.LatestVersion)
		require.Nil(t, aggregate.LatestDigest)
		require.Empty(t, aggregate.UpdateType)
		require.Equal(t, records[2].CheckTime, aggregate.CheckTime)
	}
	for _, tt := range []struct {
		imageLevel  database.ImageUpdate
		name        string
		wantBlocked bool
	}{
		{
			name:        "blocked when every pending update is blocked",
			imageLevel:  records[0],
			wantBlocked: true,
		},
		{
			name: "unblocked when the image-level update is pending",
			imageLevel: database.ImageUpdate{
				ID:         "shared-image",
				HasUpdate:  true,
				UpdateType: "digest",
				CheckTime:  now,
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			aggregate := buildUpdateMap([]database.ImageUpdate{
				tt.imageLevel,
				{
					ID:            "container::first",
					ContainerID:   "first",
					ImageID:       "shared-image",
					HasUpdate:     true,
					UpdateType:    "tag",
					BlockedReason: new("1 critical (limit 0)"),
					CheckTime:     now,
				},
			})["shared-image"]
			require.Equal(t, tt.wantBlocked, aggregate.BlockedReason != nil)
		})
	}
	for _, currentLabels := range []map[string]string{
		{},
		{"com.getarcaneapp.arcane.updater.strategy": "digest"},
		{
			"com.getarcaneapp.arcane.updater.strategy":   "tag",
			"com.getarcaneapp.arcane.updater.constraint": "3.1.x",
		},
		{
			"com.getarcaneapp.arcane.updater.strategy":    "tag",
			"com.getarcaneapp.arcane.updater.constraint":  "3.x",
			"com.getarcaneapp.arcane.updater.tag-pattern": ".*",
		},
		{
			"com.getarcaneapp.arcane.updater.strategy":   "tag",
			"com.getarcaneapp.arcane.updater.constraint": "3.x",
			imageref.UpdateCheckLabel:                    "false",
		},
	} {
		checks, getUpdateInfoByContainersErr := svc.GetUpdateInfoByContainers(
			t.Context(),
			[]mobyContainer.Summary{
				{
					ID:     "first",
					Image:  "example:3.1.0",
					Labels: currentLabels,
				},
				{
					ID:     "second",
					Image:  "example:3.1.0",
					Labels: secondLabels,
				},
			},
		)
		require.NoError(t, getUpdateInfoByContainersErr)
		require.NotContains(t, checks, "first")
		require.Contains(t, checks, "second")
	}
	// Disabling automatic installation does not change the monitoring policy,
	// so the stored check stays visible (#3532).
	installExcluded := map[string]string{
		"com.getarcaneapp.arcane.updater.strategy":   "tag",
		"com.getarcaneapp.arcane.updater.constraint": "3.x",
		"com.getarcaneapp.arcane.updater":            "false",
	}
	checks, err := svc.GetUpdateInfoByContainers(t.Context(), []mobyContainer.Summary{
		{
			ID:     "first",
			Image:  "example:3.1.0",
			Labels: installExcluded,
		},
	})
	require.NoError(t, err)
	require.Equal(t, firstTarget, checks["first"].LatestVersion)

	// A digest check recorded under another local tag of the running image
	// applies to every digest-policy container using that image ID.
	_, err = db.CreateImageUpdate(t.Context(), database.CreateImageUpdateParams{
		ID:             "moving-image",
		Repository:     "docker.io/library/app",
		Tag:            "stable",
		CurrentVersion: "stable",
		HasUpdate:      true,
		UpdateType:     "digest",
		CheckTime:      now,
	})
	require.NoError(t, err)
	digestContainers := []mobyContainer.Summary{
		{
			ID:      "moving",
			Image:   "app:latest",
			ImageID: "moving-image",
		},
		{
			ID:      "moving-twin",
			Image:   "app:latest",
			ImageID: "moving-image",
			Labels:  map[string]string{"com.getarcaneapp.arcane.updater": "false"},
		},
		{
			ID:      "moving-unmonitored",
			Image:   "app:latest",
			ImageID: "moving-image",
			Labels:  map[string]string{imageref.UpdateCheckLabel: "false"},
		},
		{
			ID:      "moving-tag",
			Image:   "app:latest",
			ImageID: "moving-image",
			Labels:  map[string]string{"com.getarcaneapp.arcane.updater.strategy": "tag"},
		},
		{ID: "moving-no-id", Image: "app:latest"},
	}
	checks, err = svc.GetUpdateInfoByContainers(t.Context(), digestContainers)
	require.NoError(t, err)
	require.True(t, checks["moving"].HasUpdate)
	require.True(t, checks["moving-twin"].HasUpdate, "disabling automatic installation keeps the check visible")
	require.NotContains(t, checks, "moving-unmonitored", "disabling update checks suppresses the result")
	require.NotContains(t, checks, "moving-tag", "a tag policy never falls back to the shared digest check")
	require.NotContains(t, checks, "moving-no-id", "a missing runtime image ID matches nothing")
	require.NotSame(t, checks["moving"], checks["moving-twin"], "each container receives its own copy")
}

func TestPatchWorkflowDefinitions(t *testing.T) {
	harness := flowtest.New(t, nil)
	require.NoError(t, NewImageService(ImageServiceParams{}).RegisterWorkflows(harness.Engine, nil))
	flowtest.AssertDefinitions(t, harness)
}
