package build

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	mobyImage "github.com/moby/moby/api/types/image"
	mobyClient "github.com/moby/moby/client"

	"kit.getarcane.app/builds/api"
	"kit.getarcane.app/sys/crypto"
	"kit.getarcane.app/updater/labels"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	gitrepoInternal "getarcane.dev/arcane/v3/internal/gitrepo"
	"getarcane.dev/arcane/v3/internal/middleware"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/gitutil"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/imageref"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/types/v3"
)

type (
	testBuildRecorder struct {
		onBuild    func(api.BuildRequest)
		onProgress func(api.BuildRequest, io.Writer)
		err        error
	}
)

func TestBuildService_ResolveBuildRequest_PassesThroughLocalContext(t *testing.T) {
	contextDir := t.TempDir()
	svc := &BuildService{
		gitCloneFn: func(context.Context, string, string, git.AuthConfig) (string, error) {
			require.FailNow(t, "git clone should not run for local contexts")
			return "", nil
		},
	}

	req := types.BuildRequest{
		ContextDir: contextDir,
		Dockerfile: "Dockerfile",
	}

	resolvedReq, cleanup, err := svc.resolveBuildRequest(t.Context(), req, nil, "", "")
	require.NoError(t, err)
	require.NotNil(t, cleanup)
	assert.Equal(t, req, resolvedReq)
	require.NoError(t, cleanup())
}

func TestBuildService_ResolveBuildRequest_ClonesRemoteGitContext(t *testing.T) {
	repoPath := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(repoPath, "docker", "app"), 0o755))

	cleanupCalled := false
	svc := &BuildService{
		gitRepository: newEmptyGitRepositoryService(t),
		gitProbeFn: func(context.Context, string, git.AuthConfig) error {
			require.FailNow(t, "git remote probe should not run for .git URLs")
			return nil
		},
		gitCloneFn: func(_ context.Context, repositoryURL, ref string, auth git.AuthConfig) (string, error) {
			assert.Equal(t, "https://github.com/getarcaneapp/arcane.git", repositoryURL)
			assert.Equal(t, "main", ref)
			assert.Equal(t, git.AuthConfig{}, auth)
			return repoPath, nil
		},
		gitCleanupFn: func(path string) error {
			cleanupCalled = true
			assert.Equal(t, repoPath, path)
			return nil
		},
	}

	req := types.BuildRequest{
		ContextDir: "https://github.com/getarcaneapp/arcane.git#main:docker/app",
		Dockerfile: "Dockerfile",
	}

	resolvedReq, cleanup, err := svc.resolveBuildRequest(t.Context(), req, nil, "manual", "")
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(repoPath, "docker", "app"), resolvedReq.ContextDir)
	require.NoError(t, cleanup())
	assert.True(t, cleanupCalled)
}

func TestBuildService_ResolveBuildRequest_ProbesAndClonesRemoteGitContextWithoutGitSuffix(t *testing.T) {
	repoPath := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(repoPath, "docker", "app"), 0o755))

	probeCalled := false
	cloneCalled := false
	svc := &BuildService{
		gitRepository: newEmptyGitRepositoryService(t),
		gitProbeFn: func(_ context.Context, repositoryURL string, auth git.AuthConfig) error {
			probeCalled = true
			assert.Equal(t, "https://git.sr.ht/~jordanreger/nws-alerts", repositoryURL)
			assert.Equal(t, git.AuthConfig{}, auth)
			return nil
		},
		gitCloneFn: func(_ context.Context, repositoryURL, ref string, auth git.AuthConfig) (string, error) {
			cloneCalled = true
			assert.True(t, probeCalled)
			assert.Equal(t, "https://git.sr.ht/~jordanreger/nws-alerts", repositoryURL)
			assert.Equal(t, "main", ref)
			assert.Equal(t, git.AuthConfig{}, auth)
			return repoPath, nil
		},
		gitCleanupFn: func(string) error { return nil },
	}

	resolvedReq, cleanup, err := svc.resolveBuildRequest(
		t.Context(),
		types.BuildRequest{ContextDir: "https://git.sr.ht/~jordanreger/nws-alerts#main:docker/app"},
		nil,
		"",
		"",
	)
	require.NoError(t, err)
	assert.True(t, probeCalled)
	assert.True(t, cloneCalled)
	assert.Equal(t, filepath.Join(repoPath, "docker", "app"), resolvedReq.ContextDir)
	require.NoError(t, cleanup())
}

func TestBuildService_ResolveBuildRequest_RejectsNonGitHTTPContextViaProbeFailure(t *testing.T) {
	svc := &BuildService{
		gitRepository: newEmptyGitRepositoryService(t),
		gitProbeFn: func(_ context.Context, repositoryURL string, auth git.AuthConfig) error {
			assert.Equal(t, "https://example.com/archive.tar.gz", repositoryURL)
			assert.Equal(t, git.AuthConfig{}, auth)
			return errors.New("probe failed")
		},
		gitCloneFn: func(context.Context, string, string, git.AuthConfig) (string, error) {
			require.FailNow(t, "git clone should not run when remote probe fails")
			return "", nil
		},
	}

	_, cleanup, err := svc.resolveBuildRequest(
		t.Context(),
		types.BuildRequest{ContextDir: "https://example.com/archive.tar.gz"},
		nil,
		"",
		"",
	)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to verify remote git repository")
	assert.Contains(t, err.Error(), "archive.tar.gz")
	require.NoError(t, cleanup())
}

func TestBuildService_ResolveBuildRequest_UsesSavedGitCredentials(t *testing.T) {
	gormDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, gormDB.AutoMigrate(&gitrepoInternal.GitRepository{}))
	crypto.InitEncryption(crypto.Config{
		Environment:   string(config.AppEnvironmentTest),
		EncryptionKey: "test-encryption-key-for-testing-32bytes-min",
	})
	db := &database.DB{DB: gormDB}

	repoService := gitrepoInternal.NewGitRepositoryService(gitrepoInternal.GitRepositoryServiceParams{
		DB:                    db,
		WorkDir:               t.TempDir(),
		CheckRemoteReferences: func(context.Context, string) error { return nil },
	})
	createTestGitRepository(t, db, gitrepoInternal.GitRepository{
		Name:                   "private-http",
		URL:                    "https://github.com/getarcaneapp/private-build.git",
		AuthType:               "http",
		Username:               "builder",
		Token:                  encryptSecretForTest(t, "token-123"),
		SSHHostKeyVerification: "accept_new",
		Enabled:                true,
	})
	createTestGitRepository(t, db, gitrepoInternal.GitRepository{
		Name:                   "private-ssh",
		URL:                    "git@github.com:getarcaneapp/private-ssh.git",
		AuthType:               "ssh",
		SSHKey:                 encryptSecretForTest(t, "ssh-private-key"),
		SSHHostKeyVerification: "strict",
		Enabled:                true,
	})

	t.Run("http auth", func(t *testing.T) {
		svc := &BuildService{
			gitRepository: repoService,
			gitProbeFn: func(_ context.Context, repositoryURL string, auth git.AuthConfig) error {
				assert.Equal(t, "https://github.com/getarcaneapp/private-build", repositoryURL)
				assert.Equal(t, "http", auth.AuthType)
				assert.Equal(t, "builder", auth.Username)
				assert.Equal(t, "token-123", auth.Token)
				return nil
			},
			gitCloneFn: func(_ context.Context, repositoryURL, _ string, auth git.AuthConfig) (string, error) {
				assert.Equal(t, "https://github.com/getarcaneapp/private-build", repositoryURL)
				assert.Equal(t, "http", auth.AuthType)
				assert.Equal(t, "builder", auth.Username)
				assert.Equal(t, "token-123", auth.Token)
				return t.TempDir(), nil
			},
			gitCleanupFn: func(string) error { return nil },
		}

		_, cleanup, resolveBuildRequestErr := svc.resolveBuildRequest(
			t.Context(),
			types.BuildRequest{ContextDir: "https://github.com/getarcaneapp/private-build#main"},
			nil,
			"",
			"",
		)
		require.NoError(t, resolveBuildRequestErr)
		require.NoError(t, cleanup())
	})

	t.Run("ssh auth", func(t *testing.T) {
		svc := &BuildService{
			gitRepository: repoService,
			gitProbeFn: func(context.Context, string, git.AuthConfig) error {
				require.FailNow(t, "git remote probe should not run for ssh URLs")
				return nil
			},
			gitCloneFn: func(_ context.Context, _, _ string, auth git.AuthConfig) (string, error) {
				assert.Equal(t, "ssh", auth.AuthType)
				assert.Equal(t, "ssh-private-key", auth.SSHKey)
				assert.Equal(t, "strict", auth.SSHHostKeyVerification)
				return t.TempDir(), nil
			},
			gitCleanupFn: func(string) error { return nil },
		}

		_, cleanup, resolveBuildRequestErr := svc.resolveBuildRequest(
			t.Context(),
			types.BuildRequest{ContextDir: "git@github.com:getarcaneapp/private-ssh.git#main"},
			nil,
			"",
			"",
		)
		require.NoError(t, resolveBuildRequestErr)
		require.NoError(t, cleanup())
	})
}

func TestBuildService_BuildImage_PreservesRemoteSourceInHistory(t *testing.T) {
	db, err := setupBuildHistoryTestDB()
	require.NoError(t, err)

	repoPath := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(repoPath, "Dockerfile"), []byte("FROM alpine:3.20\n"), 0o644))

	settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    t.Context(),
		DB:     db,
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, settingsService.Stop(context.WithoutCancel(t.Context()))) })

	captured := api.BuildRequest{}
	svc := &BuildService{
		db:            db,
		eventService:  eventInternal.NewEventService(db, &config.Config{}, nil),
		settings:      settingsService,
		gitRepository: newEmptyGitRepositoryService(t),
		builder: testBuildRecorder{
			onBuild: func(req api.BuildRequest) {
				captured = req
			},
		},
		gitCloneFn: func(_ context.Context, _, _ string, _ git.AuthConfig) (string, error) {
			return repoPath, nil
		},
		gitCleanupFn: func(string) error { return nil },
	}

	req := types.BuildRequest{
		ContextDir: "https://github.com/getarcaneapp/arcane.git#main",
		Dockerfile: "Dockerfile",
		Tags:       []string{"ghcr.io/getarcaneapp/arcane:test"},
		Load:       true,
	}

	_, err = svc.BuildImage(t.Context(), "0", req, nil, "manual", nil)
	require.NoError(t, err)
	assert.Equal(t, repoPath, captured.ContextDir)

	var record ImageBuild
	require.NoError(t, db.WithContext(t.Context()).First(&record).Error)
	assert.Equal(t, req.ContextDir, record.ContextDir)
}

func TestBuildService_BuildImage_FailureRecordsHistoryAndEvent(t *testing.T) {
	db, err := setupBuildHistoryTestDB()
	require.NoError(t, err)

	buildErr := errors.New("BuildKit could not load the image with the docker exporter")
	svc := &BuildService{
		db:           db,
		eventService: eventInternal.NewEventService(db, &config.Config{}, nil),
		builder: testBuildRecorder{
			err: buildErr,
		},
	}
	user := &types.Actor{
		ID:       "user-1",
		Username: "tester",
	}

	req := types.BuildRequest{
		ContextDir: "/builds/demo",
		Dockerfile: "Dockerfile",
		Tags:       []string{"arcane.local/demo:test"},
		Provider:   "local",
		Load:       true,
	}

	_, err = svc.BuildImage(t.Context(), "0", req, nil, "web", user)
	require.ErrorIs(t, err, buildErr)

	var record ImageBuild
	require.NoError(t, db.WithContext(t.Context()).First(&record).Error)
	assert.Equal(t, ImageBuildStatusFailed, record.Status)
	require.NotNil(t, record.ErrorMessage)
	assert.Contains(t, *record.ErrorMessage, "docker exporter")

	var evt eventInternal.Event
	require.NoError(t, db.WithContext(t.Context()).First(&evt, "type = ?", eventInternal.EventTypeImageError).Error)
	assert.Equal(t, eventInternal.EventSeverityError, evt.Severity)
	require.NotNil(t, evt.ResourceName)
	assert.Equal(t, "arcane.local/demo:test", *evt.ResourceName)
	assert.Equal(t, "build", evt.Metadata["action"])
	assert.Equal(t, "local", evt.Metadata["provider"])
	assert.Equal(t, "/builds/demo", evt.Metadata["contextDir"])
	assert.Contains(t, evt.Metadata["error"], "docker exporter")
	require.NotEmpty(t, evt.Metadata["buildRecordId"])
	assert.Equal(t, record.ID, evt.Metadata["buildRecordId"])
}

func TestBuildService_BuildImage_CancellationFinalizesHistory(t *testing.T) {
	db, err := setupBuildHistoryTestDB()
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	svc := &BuildService{
		db:           db,
		eventService: eventInternal.NewEventService(db, &config.Config{}, nil),
		builder: testBuildRecorder{
			onProgress: func(_ api.BuildRequest, writer io.Writer) {
				_, writeErr := io.WriteString(writer, "started")
				require.NoError(t, writeErr)
				cancel()
			},
			err: context.Canceled,
		},
	}

	_, err = svc.BuildImage(ctx, "0", types.BuildRequest{ContextDir: "/builds/demo", Provider: "local"}, nil, "web", nil)
	require.ErrorIs(t, err, context.Canceled)

	var record ImageBuild
	require.NoError(t, db.WithContext(t.Context()).First(&record).Error)
	assert.Equal(t, ImageBuildStatusFailed, record.Status)
	assert.NotNil(t, record.CompletedAt)
	assert.NotNil(t, record.DurationMs)
	assert.Equal(t, new("started"), record.Output)
	assert.Equal(t, new(context.Canceled.Error()), record.ErrorMessage)
}

func TestBuildService_BuildImage_PushRequiresImagesPushPermission(t *testing.T) {
	tests := []struct {
		permissions *authz.PermissionSet
		name        string
		wantErr     bool
	}{
		{name: "no permissions", wantErr: true},
		{name: "build only", permissions: &authz.PermissionSet{PerEnv: map[string]map[string]struct{}{"0": {authz.PermImagesBuild: {}}}}, wantErr: true},
		{name: "push in other environment", permissions: &authz.PermissionSet{PerEnv: map[string]map[string]struct{}{"1": {authz.PermImagesPush: {}}}}, wantErr: true},
		{name: "push in environment", permissions: &authz.PermissionSet{PerEnv: map[string]map[string]struct{}{"0": {authz.PermImagesPush: {}}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, err := setupBuildHistoryTestDB()
			require.NoError(t, err)

			built := false
			svc := &BuildService{
				db:           db,
				eventService: eventInternal.NewEventService(db, &config.Config{}, nil),
				builder: testBuildRecorder{
					onBuild: func(api.BuildRequest) {
						built = true
					},
				},
			}
			ctx := t.Context()
			if tt.permissions != nil {
				ctx = context.WithValue(ctx, middleware.ContextKeyUserPermissions, tt.permissions)
			}

			_, err = svc.BuildImage(ctx, "0", types.BuildRequest{
				ContextDir: "/builds/demo",
				Dockerfile: "Dockerfile",
				Tags:       []string{"registry.example.com/demo:test"},
				Provider:   "local",
				Push:       true,
			}, nil, "manual", nil)

			if tt.wantErr {
				require.ErrorIs(t, err, common.ErrForbidden)
				assert.False(t, built)
				return
			}
			require.NoError(t, err)
			assert.True(t, built)
		})
	}
}

func TestBuildService_BuildImage_FailureExporterErrorsAppearInOutputHistoryAndEvent(t *testing.T) {
	db, err := setupBuildHistoryTestDB()
	require.NoError(t, err)

	buildErr := &api.BuildKitImageExporterError{
		ProviderName: "depot",
		Err:          errors.New(`failed to solve: failed to solve: exporter "image" could not be found`),
	}
	progress := &bytes.Buffer{}

	svc := &BuildService{
		db:           db,
		eventService: eventInternal.NewEventService(db, &config.Config{}, nil),
		builder: testBuildRecorder{
			err: buildErr,
			onProgress: func(_ api.BuildRequest, w io.Writer) {
				_, _ = w.Write([]byte(buildErr.Error()))
			},
		},
	}

	user := &types.Actor{
		ID:       "user-2",
		Username: "registry-test",
	}

	req := types.BuildRequest{
		ContextDir: "/builds/demo",
		Dockerfile: "Dockerfile",
		Tags:       []string{"ghcr.io/getarcaneapp/arcane:test"},
		Provider:   "depot",
		Load:       true,
	}

	_, err = svc.BuildImage(t.Context(), "0", req, progress, "web", user)
	require.ErrorIs(t, err, buildErr)

	var record ImageBuild
	require.NoError(t, db.WithContext(t.Context()).First(&record).Error)
	assert.Equal(t, ImageBuildStatusFailed, record.Status)
	require.NotNil(t, record.Output)
	assert.Contains(t, *record.Output, buildErr.Error())
	require.NotNil(t, record.ErrorMessage)
	assert.Contains(t, *record.ErrorMessage, "exporter \"image\"")

	var evt eventInternal.Event
	require.NoError(t, db.WithContext(t.Context()).First(&evt, "type = ?", eventInternal.EventTypeImageError).Error)
	assert.Equal(t, eventInternal.EventSeverityError, evt.Severity)
	require.NotNil(t, evt.ResourceName)
	assert.Equal(t, "ghcr.io/getarcaneapp/arcane:test", *evt.ResourceName)
	assert.Equal(t, "build", evt.Metadata["action"])
	assert.Equal(t, "depot", evt.Metadata["provider"])
	assert.Equal(t, "/builds/demo", evt.Metadata["contextDir"])
	assert.Equal(t, buildErr.Error(), evt.Metadata["error"])
	// The progress writer is the wire transport: raw builder text arrives framed
	// as {"log":...} NDJSON lines.
	var frame map[string]string
	require.NoError(t, json.Unmarshal([]byte(strings.TrimSpace(progress.String())), &frame))
	assert.Equal(t, buildErr.Error(), frame["log"])
	assert.Equal(t, buildErr.Error(), *record.ErrorMessage)
	assert.NotEmpty(t, evt.Metadata["buildRecordId"])
	assert.Equal(t, record.ID, evt.Metadata["buildRecordId"])
}

func TestSanitizeBuildContextForEventInternal_RedactsURLCredentials(t *testing.T) {
	assert.Equal(
		t,
		"https://redacted@github.com/zeroZshadow/secretproject.git#main:app",
		sanitizeBuildContextForEvent("https://myaccesstoken@github.com/zeroZshadow/secretproject.git#main:app"),
	)
	assert.Equal(
		t,
		"[unparseable URL]",
		sanitizeBuildContextForEvent("https://user:pass@[bad-host/repo.git"),
	)
	assert.Equal(t, "/builds/demo", sanitizeBuildContextForEvent("/builds/demo"))
}

func (b testBuildRecorder) BuildImage(_ context.Context, req api.BuildRequest, writer io.Writer, _ string) (*api.BuildResult, error) {
	if b.onBuild != nil {
		b.onBuild(req)
	}
	if b.err != nil {
		if b.onProgress != nil {
			b.onProgress(req, writer)
		}
		return nil, b.err
	}
	return &api.BuildResult{Provider: "local"}, nil
}

func TestBuildService_ListImageBuilds_OmitsOutputColumn(t *testing.T) {
	db, err := setupBuildHistoryTestDB()
	require.NoError(t, err)
	svc := &BuildService{db: db}

	output := "large build output"
	require.NoError(t, db.WithContext(t.Context()).Create(&ImageBuild{
		ID:            "build-omit-output",
		EnvironmentID: "0",
		Status:        ImageBuildStatusSuccess,
		ContextDir:    "/ctx",
		Output:        &output,
	}).Error)

	records, _, err := svc.ListImageBuildsByEnvironmentPaginated(t.Context(), "0", pagination.QueryParams{
		Limit: 10,
	})
	require.NoError(t, err)
	require.Len(t, records, 1)
	assert.Nil(t, records[0].Output)

	detail, err := svc.GetImageBuildByID(t.Context(), "0", "build-omit-output")
	require.NoError(t, err)
	require.NotNil(t, detail.Output)
	assert.Equal(t, output, *detail.Output)
}

func TestBuildService_PruneHistory_DeletesOnlyOldTerminalBuilds(t *testing.T) {
	db, err := setupBuildHistoryTestDB()
	require.NoError(t, err)
	settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    t.Context(),
		DB:     db,
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, settingsService.Stop(context.WithoutCancel(t.Context()))) })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/images/json") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		images := []mobyImage.Summary{
			{RepoTags: []string{"hello:local"}, Labels: map[string]string{imageref.SourceBuildLabel: "old-stamped"}},
			{Labels: map[string]string{imageref.SourceBuildLabel: "old-success"}},
		}
		// One SQL exclusion per tagged image would exceed SQLite's expression depth limit.
		for i := range 1000 {
			id := strconv.Itoa(i)
			images = append(images, mobyImage.Summary{
				RepoTags: []string{"hello:" + id},
				Labels:   map[string]string{imageref.SourceBuildLabel: id},
			})
		}
		_ = json.MarshalWrite(w, images)
	}))
	t.Cleanup(server.Close)
	dockerClient, err := mobyClient.New(
		mobyClient.WithHost("tcp://"+strings.TrimPrefix(server.URL, "http://")),
		mobyClient.WithAPIVersion("1.41"),
		mobyClient.WithHTTPClient(server.Client()),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = dockerClient.Close() })
	svc := &BuildService{
		db:            db,
		dockerService: dockerInternal.NewDockerClientService(t.Context(), db, settingsService, dockerInternal.ClientServiceOptions{}).WithClient(dockerClient),
	}

	old := time.Now().Add(-40 * 24 * time.Hour)
	recent := time.Now().Add(-time.Hour)
	for _, build := range []ImageBuild{
		{
			ID:            "old-success",
			CreatedAt:     old,
			EnvironmentID: "0",
			Status:        ImageBuildStatusSuccess,
			CompletedAt:   &old,
		},
		{
			ID:            "old-stamped",
			CreatedAt:     old,
			EnvironmentID: "0",
			Status:        ImageBuildStatusSuccess,
			CompletedAt:   &old,
		},
		{
			ID:            "old-failed",
			CreatedAt:     old,
			EnvironmentID: "0",
			Status:        ImageBuildStatusFailed,
			CompletedAt:   &old,
		},
		{
			ID:            "old-running",
			CreatedAt:     old,
			EnvironmentID: "0",
			Status:        ImageBuildStatusRunning,
		},
		{
			ID:            "recent-success",
			CreatedAt:     recent,
			EnvironmentID: "0",
			Status:        ImageBuildStatusSuccess,
			CompletedAt:   &recent,
		},
	} {
		require.NoError(t, db.WithContext(t.Context()).Create(&build).Error)
	}

	deleted, err := svc.PruneHistory(t.Context(), 30)
	require.NoError(t, err)
	assert.Equal(t, int64(2), deleted)

	var remaining []string
	require.NoError(t, db.WithContext(t.Context()).Model(&ImageBuild{}).Order("id").Pluck("id", &remaining).Error)
	assert.Equal(t, []string{"old-running", "old-stamped", "recent-success"}, remaining)

	deleted, err = svc.PruneHistory(t.Context(), 0)
	require.NoError(t, err)
	assert.Zero(t, deleted)
}

func TestBuildService_TagPolicy_OverridesOnlyTagsOfRecordedSourceBuilds(t *testing.T) {
	db, err := setupBuildHistoryTestDB()
	require.NoError(t, err)
	require.NoError(t, db.WithContext(t.Context()).Create(&ImageBuild{
		ID:            "git-build",
		EnvironmentID: "0",
		Status:        ImageBuildStatusSuccess,
		ContextDir:    "https://github.com/getarcaneapp/example.git#main",
		Tags:          database.StringSlice{"app:1.2.3"},
	}).Error)
	svc := &BuildService{db: db}
	stamped := map[string]string{
		labels.LabelUpdateStrategy:   "tag",
		imageref.SourceBuildLabel:    "git-build",
		imageref.SourceRevisionLabel: "0123456789abcdef",
	}

	queries := 0
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register("count_source_builds", func(*gorm.DB) {
		queries++
	}))
	ctx := WithSourceBuildCache(t.Context())
	assert.Equal(t, "digest", svc.TagPolicy(ctx, "app:1.2.3", stamped).Strategy)
	// An image built from the stamped base inherits its labels but is not a tag of its build.
	assert.Equal(t, "tag", svc.TagPolicy(ctx, "registry.example.com/derived:2.0.0", stamped).Strategy)
	assert.Equal(t, "digest", svc.TagPolicy(WithSourceBuildCache(ctx), "app:1.2.3", stamped).Strategy)
	assert.Equal(t, 1, queries)
	stamped[imageref.SourceBuildLabel] = "other-environment-build"
	for range 2 {
		assert.Equal(t, "tag", svc.TagPolicy(ctx, "app:1.2.3", stamped).Strategy)
	}
	assert.Equal(t, 2, queries)
	assert.Equal(t, "tag", svc.TagPolicy(WithSourceBuildCache(t.Context()), "app:1.2.3", stamped).Strategy)
	assert.Equal(t, 3, queries)
}

func setupBuildHistoryTestDB() (*database.DB, error) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		return nil, err
	}
	if autoMigrateErr := db.AutoMigrate(&ImageBuild{}, &eventInternal.Event{}, &settingsInternal.SettingVariable{}); autoMigrateErr != nil {
		return nil, autoMigrateErr
	}
	return &database.DB{DB: db}, nil
}

func newEmptyGitRepositoryService(t *testing.T) *gitrepoInternal.GitRepositoryService {
	t.Helper()
	gormDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, gormDB.AutoMigrate(&gitrepoInternal.GitRepository{}))
	return gitrepoInternal.NewGitRepositoryService(gitrepoInternal.GitRepositoryServiceParams{
		DB:                    &database.DB{DB: gormDB},
		WorkDir:               t.TempDir(),
		CheckRemoteReferences: func(context.Context, string) error { return nil },
	})
}

func createTestGitRepository(t *testing.T, db *database.DB, repository gitrepoInternal.GitRepository) {
	t.Helper()
	require.NoError(t, db.WithContext(t.Context()).Create(&repository).Error)
}

func encryptSecretForTest(t *testing.T, value string) string {
	t.Helper()
	encrypted, err := crypto.Encrypt(value)
	require.NoError(t, err)
	return encrypted
}

func buildScopeContext(t *testing.T, target string, bodies map[string]any) (context.Context, *sync.Map) {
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

func TestAggregateImageBuildsMergesEnvironments(t *testing.T) {
	start := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	bodies := map[string]any{
		"a": types.Paginated[types.ImageBuildRecord]{Success: true, Data: []types.ImageBuildRecord{
			{ID: "a1", EnvironmentID: "0", Status: "success", CreatedAt: start.Add(time.Hour)},
			{ID: "a2", EnvironmentID: "0", Status: "failed", CreatedAt: start.Add(3 * time.Hour)},
		}, Pagination: types.PaginationResponse{TotalItems: 2}},
		"b": types.Paginated[types.ImageBuildRecord]{Success: true, Data: []types.ImageBuildRecord{
			{ID: "b1", EnvironmentID: "0", Status: "success", CreatedAt: start.Add(2 * time.Hour)},
		}, Pagination: types.PaginationResponse{TotalItems: 1}},
	}
	rowLabels := func(items []types.ImageBuildRecord) []string {
		out := make([]string, 0, len(items))
		for _, item := range items {
			out = append(out, item.EnvironmentID+"/"+item.ID)
		}
		return out
	}
	svc := &BuildService{}

	t.Run("defaults to newest first across environments and pages", func(t *testing.T) {
		ctx, queries := buildScopeContext(t, "/api/agents/a,b,c/images/builds?start=0&limit=2&order=desc", bodies)
		body, err := svc.AggregateImageBuilds(ctx, pagination.QueryParams{SortParams: pagination.SortParams{Order: pagination.SortDesc}, Params: pagination.Params{Limit: 2}})
		require.NoError(t, err)

		assert.True(t, body.Success)
		assert.Equal(t, []string{"a/a2", "b/b1"}, rowLabels(body.Data))
		assert.Equal(t, "Env b", body.Data[1].EnvironmentName)
		assert.Equal(t, int64(3), body.Pagination.TotalItems)
		assert.Equal(t, int64(3), body.Pagination.GrandTotalItems)
		assert.Equal(t, int64(2), body.Pagination.TotalPages)
		require.Len(t, body.FailedEnvironments, 1)
		assert.Equal(t, "c", body.FailedEnvironments[0].Environment.ID)
		assert.Equal(t, "environment offline", body.FailedEnvironments[0].Message)
		for _, id := range []string{"a", "b"} {
			query, ok := queries.Load(id)
			require.True(t, ok)
			assert.Equal(t, "0", query.(url.Values).Get("start"))
			assert.Equal(t, "-1", query.(url.Values).Get("limit"))
		}
	})

	t.Run("sorts by status", func(t *testing.T) {
		ctx, _ := buildScopeContext(t, "/api/agents/a,b,c/images/builds?sort=status&order=asc", bodies)
		body, err := svc.AggregateImageBuilds(ctx, pagination.QueryParams{SortParams: pagination.SortParams{Sort: "status", Order: pagination.SortAsc}, Params: pagination.Params{Limit: -1}})
		require.NoError(t, err)
		assert.Equal(t, []string{"a/a2", "a/a1", "b/b1"}, rowLabels(body.Data))
	})

	t.Run("sorts by environment", func(t *testing.T) {
		ctx, _ := buildScopeContext(t, "/api/agents/a,b,c/images/builds?sort=environment&order=desc", bodies)
		body, err := svc.AggregateImageBuilds(ctx, pagination.QueryParams{SortParams: pagination.SortParams{Sort: "environment", Order: pagination.SortDesc}, Params: pagination.Params{Limit: -1}})
		require.NoError(t, err)
		assert.Equal(t, []string{"b/b1", "a/a1", "a/a2"}, rowLabels(body.Data))
	})

	t.Run("all environments failing returns empty data", func(t *testing.T) {
		ctx, _ := buildScopeContext(t, "/api/agents/a,b,c/images/builds", map[string]any{})
		body, err := svc.AggregateImageBuilds(ctx, pagination.QueryParams{Params: pagination.Params{Limit: 20}})
		require.NoError(t, err)
		assert.Empty(t, body.Data)
		assert.Len(t, body.FailedEnvironments, 3)
	})
}
