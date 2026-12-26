package build

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	"kit.getarcane.app/builds/api"
	"kit.getarcane.app/sys/crypto"
	"kit.getarcane.app/updater/labels"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	gitrepoInternal "getarcane.dev/arcane/v3/internal/gitrepo"
	"getarcane.dev/arcane/v3/internal/middleware"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/authz"
	git "getarcane.dev/arcane/v3/pkg/gitutil"
	"getarcane.dev/arcane/v3/pkg/imageref"
	"getarcane.dev/types/v3"
)

type (
	testBuildRecorder struct {
		onBuild func(api.BuildRequest)
	}
)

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

func TestBuildService_ResolveBuildRequest_UsesSavedGitCredentials(t *testing.T) {
	gormDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := gormDB.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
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

func TestBuildService_BuildImage_PushRequiresImagesPushPermission(t *testing.T) {
	tests := []struct {
		permissions *authz.PermissionSet
		name        string
	}{
		{name: "no permissions"},
		{name: "build only", permissions: &authz.PermissionSet{PerEnv: map[string]map[string]struct{}{"0": {authz.PermImagesBuild: {}}}}},
		{name: "push in other environment", permissions: &authz.PermissionSet{PerEnv: map[string]map[string]struct{}{"1": {authz.PermImagesPush: {}}}}},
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

			require.ErrorIs(t, err, common.ErrForbidden)
			assert.False(t, built)
		})
	}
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

func (b testBuildRecorder) BuildImage(_ context.Context, req api.BuildRequest, _ io.Writer, _ string) (*api.BuildResult, error) {
	b.onBuild(req)
	return &api.BuildResult{Provider: "local"}, nil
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
	sqlDB, err := db.DB()
	if err != nil {
		return nil, err
	}
	sqlDB.SetMaxOpenConns(1)
	if autoMigrateErr := db.AutoMigrate(&ImageBuild{}, &eventInternal.Event{}, &settingsInternal.SettingVariable{}); autoMigrateErr != nil {
		return nil, autoMigrateErr
	}
	return &database.DB{DB: db}, nil
}

func newEmptyGitRepositoryService(t *testing.T) *gitrepoInternal.GitRepositoryService {
	t.Helper()
	gormDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := gormDB.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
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
