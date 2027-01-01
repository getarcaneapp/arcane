package gitops

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	goGit "github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/backend"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/go-git/go-git/v6/plumbing/transport"
	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/database"
	projectInternal "getarcane.dev/arcane/v3/internal/project"
	"getarcane.dev/arcane/v3/internal/scheduler/entityjobs"
	"getarcane.dev/arcane/v3/internal/scheduler/runs"
	francistest "getarcane.dev/arcane/v3/pkg/francis/testing"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/types/v3"
)

func initDiscoverTestRepo(t *testing.T, initialFiles map[string]string) (string, string, *goGit.Repository) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	repo, err := goGit.PlainInit(dir, false)
	require.NoError(t, err)
	require.NoError(t, repo.Storer.SetReference(plumbing.NewSymbolicReference(plumbing.HEAD, plumbing.NewBranchReferenceName("main"))))
	commitDiscoverRepoFiles(t, dir, repo, initialFiles, nil, "initial commit")
	server := httptest.NewServer(backend.New(transport.MapLoader{"repo.git": repo.Storer}))
	t.Cleanup(server.Close)
	return server.URL + "/repo.git", dir, repo
}

func commitDiscoverRepoFiles(t *testing.T, dir string, repo *goGit.Repository, writes map[string]string, deletes []string, message string) string {
	t.Helper()
	wt, err := repo.Worktree()
	require.NoError(t, err)

	for rel, content := range writes {
		target := filepath.Join(dir, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(target), 0o755))
		require.NoError(t, os.WriteFile(target, []byte(content), 0o644))
		_, err = wt.Add(rel)
		require.NoError(t, err)
	}
	for _, rel := range deletes {
		_, err = wt.Remove(rel)
		require.NoError(t, err)
	}
	hash, err := wt.Commit(message, &goGit.CommitOptions{
		Author: &object.Signature{
			Name:  "Test User",
			Email: "test@example.com",
			When:  time.Now(),
		},
	})
	require.NoError(t, err)
	return hash.String()
}

func TestGitOpsDiscover_Validation(t *testing.T) {
	ctx := t.Context()
	env := setupGitOpsBackupTestService(t)

	_, err := env.service.CreateSync(ctx, "0", SyncUpdate{
		Request: types.GitOpsSync{
			Name:         "bad-deploy-discover",
			Mode:         types.GitOpsSyncModeDeploy,
			RepositoryID: "repo-backup",
			Branch:       "main",
			ComposePath:  "app/compose.yaml",
			DiscoverPath: "apps",
		},
		Submitted: map[string]bool{"discoverPath": true},
		Actor:     types.SystemUser,
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "discovery options require mode")

	_, err = env.service.CreateSync(ctx, "0", SyncUpdate{
		Request: types.GitOpsSync{
			Name:         "bad-discover-compose",
			Mode:         types.GitOpsSyncModeDiscover,
			RepositoryID: "repo-backup",
			Branch:       "main",
			ComposePath:  "app/compose.yaml",
		},
		Submitted: map[string]bool{"composePath": true},
		Actor:     types.SystemUser,
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cannot be tied to one project or compose file")

	_, err = env.service.CreateSync(ctx, "0", SyncUpdate{
		Request: types.GitOpsSync{
			Name:         "bad-discover-traversal",
			Mode:         types.GitOpsSyncModeDiscover,
			RepositoryID: "repo-backup",
			Branch:       "main",
			DiscoverPath: "../escape",
		},
		Submitted: map[string]bool{"discoverPath": true},
		Actor:     types.SystemUser,
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid discovery path")

	_, err = env.service.CreateSync(ctx, "0", SyncUpdate{
		Request: types.GitOpsSync{
			Name:            "bad-discover-glob",
			Mode:            types.GitOpsSyncModeDiscover,
			RepositoryID:    "repo-backup",
			Branch:          "main",
			DiscoverExclude: []string{"[unclosed"},
		},
		Submitted: map[string]bool{"discoverExclude": true},
		Actor:     types.SystemUser,
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid discovery pattern")
}

func newTestJobs(t *testing.T, scheduler types.DynamicScheduler) *entityjobs.Registry {
	t.Helper()
	ctx := t.Context()
	runtime := francistest.New(t)
	require.NoError(t, runtime.ConfigureIdentity("test-encryption-key-0123456789ab", "test-instance"))
	admission := runs.NewAdmission(runtime.Service(), "test-discover")
	require.NoError(t, admission.Register(runtime))
	require.NoError(t, runtime.Start(ctx, ctx, nil))
	<-runtime.Ready()
	t.Cleanup(func() { _ = runtime.Stop(context.WithoutCancel(ctx)) })
	return entityjobs.New(entityjobs.Config{
		Lifecycle:      ctx,
		Scheduler:      scheduler,
		Admission:      admission,
		JobPrefix:      entityjobs.GitOpsSyncJobPrefix,
		AdmissionScope: gitOpsSyncAdmissionScope,
	})
}

func setupDiscoverTest(t *testing.T, files map[string]string) (*backupTestEnv, string, *goGit.Repository) {
	t.Helper()
	dockerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		p := strings.TrimPrefix(r.URL.Path, "/v1.41")
		switch p {
		case "/_ping":
			w.Header().Set("Api-Version", "1.41")
			_, _ = w.Write([]byte("OK"))
		case "/version":
			_, _ = w.Write([]byte(`{"Version":"27.0.0","ApiVersion":"1.41"}`))
		case "/info":
			_, _ = w.Write([]byte(`{"ID":"test-docker"}`))
		case "/containers/json", "/networks":
			_, _ = w.Write([]byte(`[]`))
		case "/volumes":
			_, _ = w.Write([]byte(`{"Volumes":[]}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(dockerServer.Close)
	t.Setenv("DOCKER_HOST", strings.Replace(dockerServer.URL, "http://", "tcp://", 1))
	env := setupGitOpsBackupTestService(t)
	env.service.jobs = newTestJobs(t, &gitOpsSyncTestScheduler{})

	repoURL, repoDir, repo := initDiscoverTestRepo(t, files)
	require.NoError(t, env.db.SaveGitRepository(t.Context(), database.SaveGitRepositoryParams{
		ID:       "repo-monorepo",
		Name:     "homelab",
		URL:      repoURL,
		AuthType: "none",
		Enabled:  true,
	}))
	return env, repoDir, repo
}

func TestGitOpsDiscover_ReconcileLifecycle(t *testing.T) {
	ctx := t.Context()
	env, repoDir, repo := setupDiscoverTest(t, map[string]string{
		"app-a/compose.yaml":        "services:\n  web:\n    image: nginx:1.27-alpine\n",
		"app-a/config.txt":          "v1\n",
		"app-a/nested/compose.yaml": "services:\n  nested:\n    image: alpine:latest\n",
		"app-b/docker-compose.yml":  "services:\n  cache:\n    image: redis:7-alpine\n",
		"ignored-app/compose.yaml":  "services:\n  skip:\n    image: alpine:latest\n",
		".hidden/compose.yaml":      "services:\n  hidden:\n    image: alpine:latest\n",
		"manual-app/compose.yaml":   "services:\n  manual:\n    image: alpine:latest\n",
	})

	// Existing standalone sync must not be duplicated or hijacked by discovery.
	manualSync := &projectInternal.GitOpsSync{
		ID:            "sync-manual",
		Name:          "manual-app",
		EnvironmentID: "0",
		RepositoryID:  "repo-monorepo",
		Branch:        "main",
		ComposePath:   "manual-app/compose.yaml",
		ProjectName:   "manual-app",
		Mode:          types.GitOpsSyncModeDeploy,
		AutoSync:      false,
		SyncInterval:  60,
	}
	require.NoError(t, env.db.CreateGitOpsSync(t.Context(), database.CreateGitOpsSyncParams(manualSync.GitOpsSync)))

	parent, err := env.service.CreateSync(ctx, "0", SyncUpdate{
		Request: types.GitOpsSync{
			Name:            "homelab",
			Mode:            types.GitOpsSyncModeDiscover,
			RepositoryID:    "repo-monorepo",
			Branch:          "main",
			SyncDirectory:   true,
			RedeployPolicy:  types.GitOpsRedeployPolicyNever,
			AutoSync:        false,
			SyncInterval:    1,
			DiscoverExclude: []string{"ignored-*"},
			DiscoverPrune:   false,
		},
		Submitted: map[string]bool{
			"syncDirectory":   true,
			"redeployPolicy":  true,
			"autoSync":        true,
			"syncInterval":    true,
			"discoverExclude": true,
			"discoverPrune":   true,
		},
		Actor: types.SystemUser,
	})
	require.NoError(t, err)
	assert.Equal(t, types.GitOpsSyncModeDiscover, parent.Mode)
	assert.Equal(t, "success", kit.FromPtr(parent.LastSyncStatus))

	// Pagination counts and parentSyncId filtering.
	items, _, counts, err := env.service.GetSyncsPaginated(ctx, "0", pagination.QueryParams{
		Filters: map[string]string{"parentSyncId": parent.ID},
		Limit:   20,
	})
	require.NoError(t, err)
	assert.Len(t, items, 2)

	_, _, allCounts, err := env.service.GetSyncsPaginated(ctx, "0", pagination.QueryParams{
		Limit: 20,
	})
	require.NoError(t, err)
	assert.Equal(t, 1, allCounts.DiscoverSyncs)

	children, err := env.db.ListDiscoveredGitOpsSyncs(ctx, &parent.ID)
	require.NoError(t, err)
	slices.SortFunc(children, func(a, b database.GitOpsSync) int { return strings.Compare(a.ComposePath, b.ComposePath) })
	require.Len(t, children, 2)
	assert.Equal(t, "app-a/compose.yaml", children[0].ComposePath)
	assert.Equal(t, "app-a", children[0].ProjectName)
	assert.False(t, children[0].AutoSync)
	assert.NotEmpty(t, kit.FromPtr(children[0].ProjectID))
	assert.Equal(t, "app-b/docker-compose.yml", children[1].ComposePath)
	assert.Equal(t, "app-b", children[1].ProjectName)
	assert.NotEmpty(t, kit.FromPtr(children[1].ProjectID))
	assert.Equal(t, 2, counts.TotalSyncs)

	// Commit a change only to app-a; app-b should be skipped as unchanged while its commit advances.
	commit2 := commitDiscoverRepoFiles(t, repoDir, repo, map[string]string{
		"app-a/config.txt": "v2\n",
	}, nil, "update app-a config")

	res, err := env.service.PerformSync(ctx, SyncRequest{
		EnvironmentID: "0",
		SyncID:        parent.ID,
		Actor:         types.SystemUser,
	})
	require.NoError(t, err)
	assert.True(t, res.Success)
	assert.Contains(t, res.Message, "1 synced")
	assert.Contains(t, res.Message, "1 unchanged")
	assert.Contains(t, res.Message, "1 skipped")

	configBytes, err := os.ReadFile(filepath.Join(env.projectsDir, "app-a", "config.txt"))
	require.NoError(t, err)
	assert.Equal(t, "v2\n", string(configBytes))

	appBChild := env.reload(t, children[1].ID)
	assert.Equal(t, commit2, kit.FromPtr(appBChild.LastSyncCommit))

	// Add app-c and remove app-b with discoverPrune=false: app-b project stays, sync is deleted.
	appBProjectID := kit.FromPtr(children[1].ProjectID)
	commitDiscoverRepoFiles(t, repoDir, repo, map[string]string{
		"app-c/compose.yaml": "services:\n  worker:\n    image: alpine:latest\n",
	}, []string{"app-b/docker-compose.yml"}, "add app-c and remove app-b")

	res, err = env.service.PerformSync(ctx, SyncRequest{
		EnvironmentID: "0",
		SyncID:        parent.ID,
		Actor:         types.SystemUser,
	})
	require.NoError(t, err)
	assert.True(t, res.Success)
	assert.Contains(t, res.Message, "1 created")
	assert.Contains(t, res.Message, "1 removed")

	appBProject, err := env.db.GetProject(t.Context(), appBProjectID)
	require.NoError(t, err)
	assert.Nil(t, appBProject.GitOpsManagedBy)

	// Enable discoverPrune=true and remove app-c: both child sync and project are removed.
	_, err = env.service.UpdateSync(ctx, "0", parent.ID, SyncUpdate{
		Request:   types.GitOpsSync{DiscoverPrune: true},
		Submitted: map[string]bool{"discoverPrune": true},
		Actor:     types.SystemUser,
	})
	require.NoError(t, err)

	appCChilds, err := env.db.ListDiscoveredGitOpsSyncs(ctx, &parent.ID)
	require.NoError(t, err)
	appCChildIndex := slices.IndexFunc(appCChilds, func(child database.GitOpsSync) bool { return child.ComposePath == "app-c/compose.yaml" })
	require.NotEqual(t, -1, appCChildIndex)
	appCChild := appCChilds[appCChildIndex]
	appCProjectID := kit.FromPtr(appCChild.ProjectID)
	require.NotEmpty(t, appCProjectID)

	commitDiscoverRepoFiles(t, repoDir, repo, nil, []string{"app-c/compose.yaml"}, "remove app-c")
	res, err = env.service.PerformSync(ctx, SyncRequest{
		EnvironmentID: "0",
		SyncID:        parent.ID,
		Actor:         types.SystemUser,
	})
	require.NoError(t, err)
	assert.True(t, res.Success)
	assert.Contains(t, res.Message, "1 removed")

	_, err = env.db.GetProject(ctx, appCProjectID)
	require.ErrorIs(t, err, sql.ErrNoRows)

	// Renaming a compose file keeps the project it already manages.
	commitDiscoverRepoFiles(t, repoDir, repo, map[string]string{
		"app-a/docker-compose.yml": "services:\n  web:\n    image: nginx:1.27-alpine\n",
	}, []string{"app-a/compose.yaml"}, "rename app-a compose file")
	res, err = env.service.PerformSync(ctx, SyncRequest{EnvironmentID: "0", SyncID: parent.ID, Actor: types.SystemUser})
	require.NoError(t, err)
	assert.Contains(t, res.Message, "0 created, 1 synced, 0 unchanged, 0 removed")
	renamedAppA := env.reload(t, children[0].ID)
	assert.Equal(t, "app-a/docker-compose.yml", renamedAppA.ComposePath)
	assert.Equal(t, children[0].ProjectID, renamedAppA.ProjectID)

	// Excluding a stack that is still in Git unlinks its project even though discoverPrune is on.
	commitDiscoverRepoFiles(t, repoDir, repo, map[string]string{
		"app-d/compose.yaml": "services:\n  web:\n    image: alpine:latest\n",
	}, nil, "add app-d")
	_, err = env.service.PerformSync(ctx, SyncRequest{EnvironmentID: "0", SyncID: parent.ID, Actor: types.SystemUser})
	require.NoError(t, err)
	appDChilds, err := env.db.ListDiscoveredGitOpsSyncs(ctx, &parent.ID)
	require.NoError(t, err)
	appDChildIndex := slices.IndexFunc(appDChilds, func(child database.GitOpsSync) bool { return child.ComposePath == "app-d/compose.yaml" })
	require.NotEqual(t, -1, appDChildIndex)
	appDChild := appDChilds[appDChildIndex]
	_, err = env.service.UpdateSync(ctx, "0", parent.ID, SyncUpdate{
		Request:   types.GitOpsSync{DiscoverExclude: []string{"ignored-*", "app-d"}},
		Submitted: map[string]bool{"discoverExclude": true},
		Actor:     types.SystemUser,
	})
	require.NoError(t, err)
	res, err = env.service.PerformSync(ctx, SyncRequest{EnvironmentID: "0", SyncID: parent.ID, Actor: types.SystemUser})
	require.NoError(t, err)
	assert.Contains(t, res.Message, "1 removed")
	appDProject, err := env.db.GetProject(t.Context(), kit.FromPtr(appDChild.ProjectID))
	require.NoError(t, err)
	assert.Nil(t, appDProject.GitOpsManagedBy)
}

func TestGitOpsDiscover_KeepsProjectsItDoesNotOwn(t *testing.T) {
	ctx := t.Context()
	const compose = "services:\n  web:\n    image: nginx:1.27-alpine\n"
	env, repoDir, repo := setupDiscoverTest(t, map[string]string{"demo/compose.yaml": compose, "web/compose.yaml": compose, "api/compose.yaml": compose})
	const local = "services:\n  local:\n    image: redis:7-alpine\n"
	for _, dir := range []string{"web", "api-notes"} {
		require.NoError(t, os.MkdirAll(filepath.Join(env.projectsDir, dir), 0o755))
		writeBackupProjectFile(t, filepath.Join(env.projectsDir, dir), "compose.yaml", local)
	}
	run := func(id string) (*types.GitOpsSyncResult, error) {
		return env.service.PerformSync(ctx, SyncRequest{EnvironmentID: "0", SyncID: id, Actor: types.SystemUser})
	}

	parent, err := env.service.CreateSync(ctx, "0", SyncUpdate{
		Request: types.GitOpsSync{
			Name: "homelab", Mode: types.GitOpsSyncModeDiscover, RepositoryID: "repo-monorepo", Branch: "main",
			SyncDirectory: true, DiscoverPrune: true, RedeployPolicy: types.GitOpsRedeployPolicyNever,
		},
		Submitted: map[string]bool{"syncDirectory": true, "discoverPrune": true, "redeployPolicy": true},
		Actor:     types.SystemUser,
	})
	require.NoError(t, err)
	assert.Contains(t, kit.FromPtr(parent.LastSyncError), `cannot create project "web"`)
	assert.NotContains(t, kit.FromPtr(parent.LastSyncError), "demo")

	// Pruning the stacks leaves the directories that only share their names.
	commitDiscoverRepoFiles(t, repoDir, repo, nil, []string{"web/compose.yaml", "api/compose.yaml"}, "remove web and api")
	_, err = run(parent.ID)
	require.NoError(t, err)
	_, statErr := os.Stat(filepath.Join(env.projectsDir, "api"))
	require.ErrorIs(t, statErr, os.ErrNotExist)
	for _, dir := range []string{"web", "api-notes"} {
		content, readErr := os.ReadFile(filepath.Join(env.projectsDir, dir, "compose.yaml"))
		require.NoError(t, readErr)
		assert.Equal(t, local, string(content))
	}

	// A discovered sync cannot be edited, so it cannot be pointed at something to prune.
	demos, err := env.db.ListDiscoveredGitOpsSyncs(ctx, &parent.ID)
	require.NoError(t, err)
	demoIndex := slices.IndexFunc(demos, func(child database.GitOpsSync) bool { return child.ComposePath == "demo/compose.yaml" })
	require.NotEqual(t, -1, demoIndex)
	demo := demos[demoIndex]
	_, err = env.service.UpdateSync(ctx, "0", demo.ID, SyncUpdate{
		Request: types.GitOpsSync{ComposePath: "gone/compose.yaml"}, Submitted: map[string]bool{"composePath": true}, Actor: types.SystemUser,
	})
	require.ErrorIs(t, err, errDiscoveredReadOnly)

	// Another branch without the stack unlinks its project instead of destroying it.
	require.NoError(t, repo.Storer.SetReference(plumbing.NewSymbolicReference(plumbing.HEAD, plumbing.NewBranchReferenceName("other"))))
	head, err := repo.Reference(plumbing.NewBranchReferenceName("main"), true)
	require.NoError(t, err)
	require.NoError(t, repo.Storer.SetReference(plumbing.NewHashReference(plumbing.NewBranchReferenceName("other"), head.Hash())))
	commitDiscoverRepoFiles(t, repoDir, repo, map[string]string{"README.md": "empty\n"}, []string{"demo/compose.yaml"}, "branch without stacks")
	_, err = env.service.UpdateSync(ctx, "0", parent.ID, SyncUpdate{Request: types.GitOpsSync{Branch: "other"}, Submitted: map[string]bool{"branch": true}, Actor: types.SystemUser})
	require.NoError(t, err)
	res, err := run(parent.ID)
	require.NoError(t, err)
	assert.Contains(t, res.Message, "1 removed")
	project, err := env.db.GetProject(t.Context(), kit.FromPtr(demo.ProjectID))
	require.NoError(t, err)
	assert.Nil(t, project.GitOpsManagedBy)
	assert.FileExists(t, filepath.Join(project.Path, "compose.yaml"))
}

func TestMatchDiscoveredSyncs(t *testing.T) {
	t.Run("exact directory wins and moved stack rebinds by unique project name", func(t *testing.T) {
		children := []database.GitOpsSync{
			{ID: "sync-in-place", ComposePath: "app-a/compose.yaml", ProjectName: "app-a", TargetType: "project"},
			{ID: "sync-moved", ComposePath: "traefik/compose.yaml", ProjectName: "traefik", TargetType: "project"},
			{ID: "sync-removed", ComposePath: "old-app/compose.yaml", ProjectName: "old-app", TargetType: "project"},
		}
		stacks := []discoveredStack{
			{composePath: "app-a/docker-compose.yml", syncName: "nas/app-a", projectName: "app-a"},
			{composePath: "nas-daten/traefik/compose.yaml", syncName: "nas/traefik", projectName: "traefik"},
			{composePath: "nas-daten/new-app/compose.yaml", syncName: "nas/new-app", projectName: "new-app"},
		}

		matched, unmatched := matchDiscoveredSyncs(stacks, children, "project")
		require.Len(t, matched, 3)
		assert.Equal(t, "sync-in-place", matched[0].ID)
		assert.Equal(t, "sync-moved", matched[1].ID)
		assert.Empty(t, matched[2].ID)
		require.Len(t, unmatched, 1)
		assert.Equal(t, "sync-removed", unmatched[0].ID)
	})

	t.Run("refuses ambiguous project name or mismatched target type", func(t *testing.T) {
		children := []database.GitOpsSync{
			{ID: "dup-1", ComposePath: "a/dup/compose.yaml", ProjectName: "dup", TargetType: "project"},
			{ID: "dup-2", ComposePath: "b/dup/compose.yaml", ProjectName: "dup", TargetType: "project"},
			{ID: "swarm-1", ComposePath: "svc/compose.yaml", ProjectName: "svc", TargetType: "swarm_stack"},
		}
		stacks := []discoveredStack{
			{composePath: "nas/dup/compose.yaml", syncName: "nas/dup", projectName: "dup"},
			{composePath: "nas/svc/compose.yaml", syncName: "nas/svc", projectName: "svc"},
		}

		matched, unmatched := matchDiscoveredSyncs(stacks, children, "project")
		require.Len(t, matched, 2)
		assert.Empty(t, matched[0].ID)
		assert.Empty(t, matched[1].ID)
		assert.Len(t, unmatched, 3)
	})
}

func TestGitOpsDiscover_RebindsMovedStacksOnDiscoverPathChange(t *testing.T) {
	ctx := t.Context()
	const appCompose = "services:\n  web:\n    image: nginx:1.27-alpine\n"
	const traefikCompose = "name: traefik_net\nservices:\n  traefik:\n    image: traefik:v3.8.3\n"
	const wgCompose = "services:\n  wg:\n    image: alpine:latest\n"

	env, repoDir, repo := setupDiscoverTest(t, map[string]string{
		"app-a/compose.yaml":       appCompose,
		"traefik/compose.yaml":     traefikCompose,
		"wgdashboard/compose.yaml": wgCompose,
	})

	parent, err := env.service.CreateSync(ctx, "0", SyncUpdate{
		Request: types.GitOpsSync{
			Name:           "homelab",
			Mode:           types.GitOpsSyncModeDiscover,
			RepositoryID:   "repo-monorepo",
			Branch:         "main",
			SyncDirectory:  true,
			RedeployPolicy: types.GitOpsRedeployPolicyNever,
			DiscoverPrune:  false,
		},
		Submitted: map[string]bool{
			"syncDirectory":  true,
			"redeployPolicy": true,
			"discoverPrune":  true,
		},
		Actor: types.SystemUser,
	})
	require.NoError(t, err)
	assert.Equal(t, "success", kit.FromPtr(parent.LastSyncStatus))

	initialChildren, err := env.db.ListDiscoveredGitOpsSyncs(ctx, &parent.ID)
	require.NoError(t, err)
	require.Len(t, initialChildren, 3)
	childByProject := make(map[string]database.GitOpsSync, len(initialChildren))
	for _, c := range initialChildren {
		childByProject[c.ProjectName] = c
	}
	appAOrig := childByProject["app-a"]
	traefikOrig := childByProject["traefik"]
	wgOrig := childByProject["wgdashboard"]
	require.NotEmpty(t, kit.FromPtr(appAOrig.ProjectID))
	require.NotEmpty(t, kit.FromPtr(traefikOrig.ProjectID))
	require.NotEmpty(t, kit.FromPtr(wgOrig.ProjectID))

	// Move NAS stacks under nas-daten/ and wgdashboard under rpi1/, then update parent name and discoverPath.
	commitDiscoverRepoFiles(t, repoDir, repo, map[string]string{
		"nas-daten/app-a/compose.yaml":   appCompose,
		"nas-daten/traefik/compose.yaml": traefikCompose,
		"rpi1/wgdashboard/compose.yaml":  wgCompose,
	}, []string{
		"app-a/compose.yaml",
		"traefik/compose.yaml",
		"wgdashboard/compose.yaml",
	}, "reorganize stacks by host")

	_, err = env.service.UpdateSync(ctx, "0", parent.ID, SyncUpdate{
		Request: types.GitOpsSync{
			Name:         "nas-daten",
			DiscoverPath: "nas-daten",
		},
		Submitted: map[string]bool{
			"name":         true,
			"discoverPath": true,
		},
		Actor: types.SystemUser,
	})
	require.NoError(t, err)

	res, err := env.service.PerformSync(ctx, SyncRequest{
		EnvironmentID: "0",
		SyncID:        parent.ID,
		Actor:         types.SystemUser,
	})
	require.NoError(t, err)
	assert.True(t, res.Success)
	assert.Contains(t, res.Message, "0 created, 2 synced, 0 unchanged, 1 removed")

	reboundAppA := env.reload(t, appAOrig.ID)
	assert.Equal(t, "nas-daten/app-a/compose.yaml", reboundAppA.ComposePath)
	assert.Equal(t, "nas-daten/app-a", reboundAppA.Name)
	assert.Equal(t, appAOrig.ProjectID, reboundAppA.ProjectID)
	assert.Equal(t, "success", kit.FromPtr(reboundAppA.LastSyncStatus))

	reboundTraefik := env.reload(t, traefikOrig.ID)
	assert.Equal(t, "nas-daten/traefik/compose.yaml", reboundTraefik.ComposePath)
	assert.Equal(t, "nas-daten/traefik", reboundTraefik.Name)
	assert.Equal(t, traefikOrig.ProjectID, reboundTraefik.ProjectID)
	assert.Equal(t, "success", kit.FromPtr(reboundTraefik.LastSyncStatus))

	traefikProject, err := env.db.GetProject(ctx, kit.FromPtr(traefikOrig.ProjectID))
	require.NoError(t, err)
	assert.Equal(t, traefikOrig.ID, kit.FromPtr(traefikProject.GitOpsManagedBy))

	wgProject, err := env.db.GetProject(ctx, kit.FromPtr(wgOrig.ProjectID))
	require.NoError(t, err)
	assert.Nil(t, wgProject.GitOpsManagedBy)

	// Re-rooting again with discoverPrune=true must still rebind rather than destroying moved projects.
	_, err = env.service.UpdateSync(ctx, "0", parent.ID, SyncUpdate{
		Request: types.GitOpsSync{
			DiscoverPath:  "hosts/nas",
			DiscoverPrune: true,
		},
		Submitted: map[string]bool{
			"discoverPath":  true,
			"discoverPrune": true,
		},
		Actor: types.SystemUser,
	})
	require.NoError(t, err)

	commitDiscoverRepoFiles(t, repoDir, repo, map[string]string{
		"hosts/nas/app-a/compose.yaml":   appCompose,
		"hosts/nas/traefik/compose.yaml": traefikCompose,
	}, []string{
		"nas-daten/app-a/compose.yaml",
		"nas-daten/traefik/compose.yaml",
	}, "move nas stacks under hosts/nas")

	res, err = env.service.PerformSync(ctx, SyncRequest{
		EnvironmentID: "0",
		SyncID:        parent.ID,
		Actor:         types.SystemUser,
	})
	require.NoError(t, err)
	assert.True(t, res.Success)
	assert.Contains(t, res.Message, "0 created, 2 synced, 0 unchanged, 0 removed")

	reboundAppA = env.reload(t, appAOrig.ID)
	assert.Equal(t, "hosts/nas/app-a/compose.yaml", reboundAppA.ComposePath)
	assert.Equal(t, appAOrig.ProjectID, reboundAppA.ProjectID)

	reboundTraefik = env.reload(t, traefikOrig.ID)
	assert.Equal(t, "hosts/nas/traefik/compose.yaml", reboundTraefik.ComposePath)
	assert.Equal(t, traefikOrig.ProjectID, reboundTraefik.ProjectID)
}
