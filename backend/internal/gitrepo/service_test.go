package gitrepo

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	"kit.getarcane.app/mapping"
	"kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/types/v3"
)

func setupGitRepositoryServiceTest(t *testing.T, checkRemoteReferences ...func(context.Context, string) error) *GitRepositoryService {
	t.Helper()

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.NewReplacer("/", "_", " ", "_").Replace(t.Name()))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&GitRepository{}, &GitCredential{},
		&eventInternal.Event{},
		&settingsInternal.SettingVariable{},
	))
	// DeleteRepository and SyncRepositories check gitops_syncs rows; the model lives
	// in the project domain, which this package cannot import from an in-package test.
	require.NoError(t, db.Exec("PRAGMA foreign_keys = ON").Error)
	require.NoError(t, db.Exec("CREATE TABLE IF NOT EXISTS gitops_syncs (id text PRIMARY KEY, repository_id text NOT NULL REFERENCES git_repositories(id) ON DELETE CASCADE)").Error)

	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)

	crypto.InitEncryption(crypto.Config{
		EncryptionKey: "test-encryption-key-for-git-repos-32bytes-min",
		Environment:   "test",
	})

	wrappedDB := &database.DB{DB: db}
	settingsService, err := newSettingsServiceForTest(t, t.Context(), wrappedDB)
	require.NoError(t, err)

	eventService := eventInternal.NewEventService(wrappedDB, &config.Config{}, nil)

	remoteCheck := func(context.Context, string) error { return nil }
	if len(checkRemoteReferences) > 0 && checkRemoteReferences[0] != nil {
		remoteCheck = checkRemoteReferences[0]
	}

	return NewGitRepositoryService(GitRepositoryServiceParams{
		DB:                    wrappedDB,
		WorkDir:               t.TempDir(),
		EventService:          eventService,
		SettingsService:       settingsService,
		CheckRemoteReferences: remoteCheck,
	})
}

func newSettingsServiceForTest(t testing.TB, ctx context.Context, db *database.DB) (*settingsInternal.SettingsService, error) {
	t.Helper()
	svc, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    ctx,
		DB:     db,
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	if err == nil {
		t.Cleanup(func() { require.NoError(t, svc.Stop(context.WithoutCancel(t.Context()))) })
	}
	return svc, err
}

func createGitRepositoryServiceTestRepo(t *testing.T, svc *GitRepositoryService, req types.GitRepository) *GitRepository {
	t.Helper()

	repo, err := svc.CreateRepository(t.Context(), req, nil, types.Actor{
		ID:       "admin-1",
		Username: "admin",
	})
	require.NoError(t, err)
	mapped, err := mapping.MapOne[*GitRepository, types.GitRepository](repo)
	require.NoError(t, err)
	assert.Equal(t, req.Token != "", mapped.HasToken)
	assert.Equal(t, req.SSHKey != "", mapped.HasSshKey)
	repositories, _, err := svc.GetRepositoriesPaginated(t.Context(), pagination.QueryParams{Limit: -1})
	require.NoError(t, err)
	require.Len(t, repositories, 1)
	assert.Equal(t, mapped.HasToken, repositories[0].HasToken)
	assert.Equal(t, mapped.HasSshKey, repositories[0].HasSshKey)
	return repo
}

func TestGitRepositoryService_UpdateRepository_RejectsURLChangeWhenStoredTokenWouldBeReused(t *testing.T) {
	svc := setupGitRepositoryServiceTest(t)
	repo := createGitRepositoryServiceTestRepo(t, svc, types.GitRepository{
		Name:     "prod-repo",
		URL:      "https://github.com/acme/private.git",
		AuthType: "http",
		Username: "deploy",
		Token:    "ghp_old_token",
	})

	_, err := svc.UpdateRepository(t.Context(), repo.ID, RepositoryUpdate{
		Request: types.GitRepository{
			URL: "https://attacker.tld/repo.git",
		},
		Submitted: map[string]bool{"url": true},
		Actor:     types.Actor{},
	})
	require.Error(t, err)

	require.ErrorIs(t, err, common.ErrValidation)
	fieldErr, ok := errors.AsType[*types.FieldError](err)
	require.True(t, ok)
	assert.Equal(t, "token", fieldErr.Field)
	assert.Contains(t, err.Error(), "repository URL")

	stored, loadErr := svc.GetRepositoryByID(t.Context(), repo.ID)
	require.NoError(t, loadErr)
	assert.Equal(t, "https://github.com/acme/private.git", stored.URL)
	assert.Equal(t, repo.Token, stored.Token)

	credential, err := svc.SaveCredential(t.Context(), "", types.GitCredentialInput{Name: "shared", Host: "github.com", AuthType: "http", Token: "first"}, nil)
	require.NoError(t, err)
	linked, err := svc.UpdateRepository(t.Context(), repo.ID, RepositoryUpdate{Request: types.GitRepository{CredentialID: &credential.ID}, Submitted: map[string]bool{"credentialId": true}})
	require.NoError(t, err)
	other, err := svc.CreateRepository(t.Context(), types.GitRepository{Name: "second", URL: "https://github.com/acme/other.git", CredentialID: &credential.ID}, nil, types.Actor{})
	require.NoError(t, err)
	_, err = svc.UpdateRepository(t.Context(), repo.ID, RepositoryUpdate{Request: types.GitRepository{URL: "https://other.example/repo.git"}, Submitted: map[string]bool{"url": true}})
	require.ErrorIs(t, err, common.ErrValidation)
	require.ErrorIs(t, svc.DeleteCredential(t.Context(), credential.ID), common.ErrConflict)
	rotated, err := svc.SaveCredential(t.Context(), credential.ID, types.GitCredentialInput{Token: "second"}, map[string]bool{"token": true})
	require.NoError(t, err)
	assert.EqualValues(t, 2, rotated.RepositoryCount)
	for _, r := range []*GitRepository{linked, other} {
		assert.Empty(t, r.Token)
		auth, authErr := svc.GetAuthConfig(t.Context(), r)
		require.NoError(t, authErr)
		assert.Equal(t, "second", auth.Token)
	}
}

func TestGitRepositoryService_UpdateRepository_RejectsURLChangeWhenStoredSSHKeyWouldBeReused(t *testing.T) {
	svc := setupGitRepositoryServiceTest(t)
	repo := createGitRepositoryServiceTestRepo(t, svc, types.GitRepository{
		Name:     "infra-repo",
		URL:      "git@github.com:acme/private.git",
		AuthType: "ssh",
		SSHKey:   "-----BEGIN OPENSSH PRIVATE KEY-----\nkey-material\n-----END OPENSSH PRIVATE KEY-----",
	})

	_, err := svc.UpdateRepository(t.Context(), repo.ID, RepositoryUpdate{
		Request: types.GitRepository{
			URL: "git@attacker.tld:acme/private.git",
		},
		Submitted: map[string]bool{"url": true},
		Actor:     types.Actor{},
	})
	require.Error(t, err)

	require.ErrorIs(t, err, common.ErrValidation)
	fieldErr, ok := errors.AsType[*types.FieldError](err)
	require.True(t, ok)
	assert.Equal(t, "sshKey", fieldErr.Field)
	assert.Contains(t, err.Error(), "repository URL")

	stored, loadErr := svc.GetRepositoryByID(t.Context(), repo.ID)
	require.NoError(t, loadErr)
	assert.Equal(t, "git@github.com:acme/private.git", stored.URL)
	assert.Equal(t, repo.SSHKey, stored.SSHKey)
}

func TestGitRepositoryService_UpdateRepository_RejectsURLChangeWhenStoredTokenAndSSHKeyWouldBeReused(t *testing.T) {
	svc := setupGitRepositoryServiceTest(t)
	repo := createGitRepositoryServiceTestRepo(t, svc, types.GitRepository{
		Name:     "hybrid-repo",
		URL:      "https://github.com/acme/private.git",
		AuthType: "http",
		Username: "deploy",
		Token:    "ghp_old_token",
		SSHKey:   "-----BEGIN OPENSSH PRIVATE KEY-----\nkey-material\n-----END OPENSSH PRIVATE KEY-----",
	})

	_, err := svc.UpdateRepository(t.Context(), repo.ID, RepositoryUpdate{
		Request: types.GitRepository{
			URL: "https://attacker.tld/repo.git",
		},
		Submitted: map[string]bool{"url": true},
		Actor:     types.Actor{},
	})
	require.Error(t, err)

	var apiErr *common.APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, common.APIErrorCodeValidationError, apiErr.Code)
	assert.Contains(t, apiErr.Message, "repository URL")
	assert.Equal(t, map[string]any{"fields": []string{"sshKey", "token"}}, apiErr.Details)
}

func TestGitRepositoryService_UpdateRepository_AllowsURLChangeWhenTokenIsResupplied(t *testing.T) {
	svc := setupGitRepositoryServiceTest(t)
	repo := createGitRepositoryServiceTestRepo(t, svc, types.GitRepository{
		Name:     "prod-repo",
		URL:      "https://github.com/acme/private.git",
		AuthType: "http",
		Username: "deploy",
		Token:    "ghp_old_token",
	})

	updated, err := svc.UpdateRepository(t.Context(), repo.ID, RepositoryUpdate{
		Request: types.GitRepository{
			URL:   "https://github.com/acme/private-rotated.git",
			Token: "ghp_new_token",
		},
		Submitted: map[string]bool{"url": true, "token": true},
		Actor:     types.Actor{},
	})
	require.NoError(t, err)

	assert.Equal(t, "https://github.com/acme/private-rotated.git", updated.URL)
	decryptedToken, decryptErr := crypto.Decrypt(updated.Token)
	require.NoError(t, decryptErr)
	assert.Equal(t, "ghp_new_token", decryptedToken)
	mapped, err := mapping.MapOne[*GitRepository, types.GitRepository](updated)
	require.NoError(t, err)
	assert.True(t, mapped.HasToken)
	assert.False(t, mapped.HasSshKey)
}

func TestGitRepositoryService_UpdateRepository_AllowsURLChangeWhenTokenIsCleared(t *testing.T) {
	svc := setupGitRepositoryServiceTest(t)
	repo := createGitRepositoryServiceTestRepo(t, svc, types.GitRepository{
		Name:     "prod-repo",
		URL:      "https://github.com/acme/private.git",
		AuthType: "http",
		Username: "deploy",
		Token:    "ghp_old_token",
	})

	updated, err := svc.UpdateRepository(t.Context(), repo.ID, RepositoryUpdate{
		Request: types.GitRepository{
			URL:   "https://github.com/acme/public.git",
			Token: "",
		},
		Submitted: map[string]bool{"url": true, "token": true},
		Actor:     types.Actor{},
	})
	require.NoError(t, err)

	assert.Equal(t, "https://github.com/acme/public.git", updated.URL)
	assert.Empty(t, updated.Token)
	mapped, err := mapping.MapOne[*GitRepository, types.GitRepository](updated)
	require.NoError(t, err)
	assert.False(t, mapped.HasToken)
	assert.False(t, mapped.HasSshKey)
}

func TestGitRepositoryService_UpdateRepository_AllowsSameURLWithoutCredentialResupply(t *testing.T) {
	svc := setupGitRepositoryServiceTest(t)
	repo := createGitRepositoryServiceTestRepo(t, svc, types.GitRepository{
		Name:     "prod-repo",
		URL:      "https://github.com/acme/private.git",
		AuthType: "http",
		Username: "deploy",
		Token:    "ghp_old_token",
	})

	updated, err := svc.UpdateRepository(t.Context(), repo.ID, RepositoryUpdate{
		Request: types.GitRepository{
			URL:      "https://github.com/acme/private.git",
			Username: "deploy-bot",
		},
		Submitted: map[string]bool{"url": true, "username": true},
		Actor:     types.Actor{},
	})
	require.NoError(t, err)

	assert.Equal(t, "deploy-bot", updated.Username)
	decryptedToken, decryptErr := crypto.Decrypt(updated.Token)
	require.NoError(t, decryptErr)
	assert.Equal(t, "ghp_old_token", decryptedToken)
}

func TestGitRepositoryService_UpdateRepository_SetsAndClearsProvider(t *testing.T) {
	svc := setupGitRepositoryServiceTest(t)
	repo := createGitRepositoryServiceTestRepo(t, svc, types.GitRepository{
		Name:     "forge-repo",
		URL:      "https://git.example.com/acme/stacks.git",
		Provider: "gitea",
		AuthType: "none",
	})
	assert.Equal(t, "gitea", repo.Provider)

	updated, err := svc.UpdateRepository(t.Context(), repo.ID, RepositoryUpdate{
		Submitted: map[string]bool{"provider": true},
	})
	require.NoError(t, err)

	assert.Empty(t, updated.Provider)
}

func TestGitRepositoryService_RejectsURLWithEmbeddedPassword(t *testing.T) {
	svc := setupGitRepositoryServiceTest(t)
	const secretURL = "https://bob:ghp_x@github.com/acme/private.git"

	// The scheme-less form is accepted by the git client, which prepends https://.
	for _, rawURL := range []string{secretURL, "bob:ghp_x@github.com/acme/private.git", "ftp://bob:ghp_x@example.com/repo.git"} {
		_, err := svc.CreateRepository(t.Context(), types.GitRepository{
			Name:     "leaky",
			URL:      rawURL,
			AuthType: "http",
		}, nil, types.Actor{})
		require.ErrorIs(t, err, common.ErrValidation, rawURL)
		fieldErr, ok := errors.AsType[*types.FieldError](err)
		require.True(t, ok)
		assert.Equal(t, "url", fieldErr.Field)
	}

	repo := createGitRepositoryServiceTestRepo(t, svc, types.GitRepository{
		Name:     "ssh-repo",
		URL:      "git@github.com:acme/private.git",
		AuthType: "none",
	})
	_, err := svc.UpdateRepository(t.Context(), repo.ID, RepositoryUpdate{
		Request:   types.GitRepository{URL: secretURL},
		Submitted: map[string]bool{"url": true},
		Actor:     types.Actor{},
	})
	require.ErrorIs(t, err, common.ErrValidation)

	stored, loadErr := svc.GetRepositoryByID(t.Context(), repo.ID)
	require.NoError(t, loadErr)
	assert.Equal(t, "git@github.com:acme/private.git", stored.URL)
}

func TestGitRepositoryService_PreservesReferencedRepositoriesOnSyncAndDelete(t *testing.T) {
	var remoteCheckErr error
	svc := setupGitRepositoryServiceTest(t, func(context.Context, string) error {
		return remoteCheckErr
	})
	ctx := t.Context()

	require.NoError(t, svc.SyncRepositories(ctx, types.GitRepositorySyncRequest{
		Credentials: map[string]types.GitCredentialInput{
			"cred-retained": {
				Name:     "shared",
				Host:     "git.example.com",
				AuthType: "http",
				Token:    "retained-token",
			},
		},
		Repositories: []types.GitRepositorySync{
			{
				ID:           "repo-in-use",
				Name:         "in-use",
				URL:          "https://git.example.com/a.git",
				AuthType:     "http",
				CredentialID: new("cred-retained"),
				Enabled:      true,
			},
			{
				ID:           "repo-unused",
				Name:         "unused",
				URL:          "https://git.example.com/b.git",
				AuthType:     "http",
				CredentialID: new("cred-retained"),
				Enabled:      true,
			},
		},
	}))
	require.NoError(t, svc.db.WithContext(ctx).Exec("INSERT INTO gitops_syncs (id, repository_id) VALUES (?, ?)", "sync-1", "repo-in-use").Error)

	// Removing both from the manager payload deletes the unused repo, keeps the referenced repo + sync, and reports conflict.
	err := svc.SyncRepositories(ctx, types.GitRepositorySyncRequest{})
	require.ErrorIs(t, err, common.ErrConflict)
	assert.Contains(t, err.Error(), "repo-in-use")

	retained, err := svc.GetRepositoryByID(ctx, "repo-in-use")
	require.NoError(t, err)
	require.Equal(t, new("cred-retained"), retained.CredentialID)
	retainedAuth, err := svc.GetAuthConfig(ctx, retained)
	require.NoError(t, err)
	assert.Equal(t, "retained-token", retainedAuth.Token)
	_, err = svc.GetRepositoryByID(ctx, "repo-unused")
	require.ErrorIs(t, err, common.ErrNotFound)

	var syncCount int64
	require.NoError(t, svc.db.WithContext(ctx).Table("gitops_syncs").Where("id = ?", "sync-1").Count(&syncCount).Error)
	assert.Equal(t, int64(1), syncCount)

	// DeleteRepository refuses while referenced locally or remotely.
	err = svc.DeleteRepository(ctx, "repo-in-use", types.Actor{ID: "admin-1", Username: "admin"})
	require.ErrorIs(t, err, common.ErrConflict)

	require.NoError(t, svc.db.WithContext(ctx).Exec("DELETE FROM gitops_syncs WHERE id = ?", "sync-1").Error)

	remoteCheckErr = common.Classify(common.ErrConflict, errors.New("still referenced by environment edge-1"))
	err = svc.DeleteRepository(ctx, "repo-in-use", types.Actor{ID: "admin-1", Username: "admin"})
	require.ErrorIs(t, err, common.ErrConflict)
	assert.Contains(t, err.Error(), "edge-1")

	// Once neither local nor remote syncs reference the repository, sync removes it cleanly.
	remoteCheckErr = nil
	require.NoError(t, svc.SyncRepositories(ctx, types.GitRepositorySyncRequest{}))
	_, err = svc.GetRepositoryByID(ctx, "repo-in-use")
	require.ErrorIs(t, err, common.ErrNotFound)

	// A replacement credential may reuse the name of one this agent never saw unlinked.
	for _, credentialID := range []string{"cred-old", "cred-new"} {
		require.NoError(t, svc.SyncRepositories(ctx, types.GitRepositorySyncRequest{
			Credentials: map[string]types.GitCredentialInput{
				credentialID: {Name: "shared", Host: "git.example.com", AuthType: "http", Token: credentialID},
			},
			Repositories: []types.GitRepositorySync{
				{ID: "repo-shared", Name: "shared", URL: "https://git.example.com/a.git", AuthType: "http", CredentialID: &credentialID, Enabled: true},
			},
		}))
	}
	repo, err := svc.GetRepositoryByID(ctx, "repo-shared")
	require.NoError(t, err)
	auth, err := svc.GetAuthConfig(ctx, repo)
	require.NoError(t, err)
	assert.Equal(t, "cred-new", auth.Token)
}
