package sync

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	mobySwarm "github.com/moby/moby/api/types/swarm"
	mobyClient "github.com/moby/moby/client"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	gitrepoInternal "getarcane.dev/arcane/v3/internal/gitrepo"
	imageupdateInternal "getarcane.dev/arcane/v3/internal/imageupdate"
	projectInternal "getarcane.dev/arcane/v3/internal/project"
	registryInternal "getarcane.dev/arcane/v3/internal/registry"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	swarmInternal "getarcane.dev/arcane/v3/internal/swarm"
	"getarcane.dev/arcane/v3/pkg/gitutil"
	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/types/v3"
)

var testDockerService = (&dockerInternal.DockerClientService{}).WithClient(func() *mobyClient.Client {
	cli, _ := mobyClient.New(mobyClient.WithHost("tcp://127.0.0.1:1"), mobyClient.WithAPIVersion("1.41"))
	return cli
}())

func setupSyncTestService(t *testing.T) (*Service, *database.DB, string) {
	t.Helper()

	ctx := t.Context()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&projectInternal.Project{}, &projectInternal.GitOpsSync{}, &settingsInternal.SettingVariable{}, &imageupdateInternal.ImageUpdateRecord{}, &eventInternal.Event{}))
	arcaneDB := &database.DB{DB: db}

	settingsService, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    ctx,
		DB:     arcaneDB,
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, settingsService.Stop(context.WithoutCancel(t.Context()))) })

	projectsDir := t.TempDir()
	require.NoError(t, settingsService.UpdateSetting(ctx, "projectsDirectory", projectsDir))

	cfg, err := config.Load()
	require.NoError(t, err)
	eventService := eventInternal.NewEventService(arcaneDB, cfg, nil)
	projectService := projectInternal.NewProjectService(projectInternal.ProjectServiceParams{
		DB:              arcaneDB,
		SettingsService: settingsService,
		EventService:    eventService,
		DockerService:   testDockerService,
		Config:          cfg,
	})

	logError := func(context.Context, *projectInternal.GitOpsSync, types.Actor, string) {}
	unregisterJob := func(context.Context, string) {}
	return New(Params{
		DB:             arcaneDB,
		ProjectService: projectService,
		EventService:   eventService,
		LogError:       logError,
		UnregisterJob:  unregisterJob,
	}), arcaneDB, projectsDir
}

func writeFile(t *testing.T, rootDir, relativePath string, content []byte) {
	t.Helper()

	targetPath := filepath.Join(rootDir, relativePath)
	require.NoError(t, os.MkdirAll(filepath.Dir(targetPath), 0o755))
	require.NoError(t, os.WriteFile(targetPath, content, 0o644))
}

func TestGitOpsSyncService_SyncProjectDirectory_RefusesDuplicateOnNameCollision(t *testing.T) {
	ctx := t.Context()
	svc, db, projectsDir := setupSyncTestService(t)

	require.NoError(t, os.MkdirAll(filepath.Join(projectsDir, "Dozzle"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(projectsDir, "Dozzle", "unrelated.txt"), []byte("x"), 0o644))

	sync := &projectInternal.GitOpsSync{
		ID:            "sync-dup-refuse",
		Name:          "Dozzle",
		EnvironmentID: "0",
		ComposePath:   "Dozzle/docker-compose.yaml",
		ProjectName:   "Dozzle",
		SyncDirectory: true,
		AutoSync:      true,
		SyncInterval:  60,
	}
	require.NoError(t, db.Create(sync).Error)

	syncFiles := []projects.SyncFile{
		{RelativePath: "docker-compose.yaml", Content: []byte("services:\n  app:\n    image: nginx:alpine\n")},
	}

	_, _, _, _, err := svc.syncProjectDirectory(ctx, sync, syncFiles, nil, types.Actor{})
	require.ErrorIs(t, err, common.ErrGitOpsSyncProjectBindingBroken)

	_, statErr := os.Stat(filepath.Join(projectsDir, "Dozzle-1"))
	require.ErrorIs(t, statErr, os.ErrNotExist, "must not mint a -N duplicate")
}

func TestGitOpsSyncService_SyncProjectDirectory_NamesUnwritableProjectsDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permission bits are not enforced on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("permission bits are ignored when running as root")
	}

	svc, _, projectsDir := setupSyncTestService(t)
	require.NoError(t, os.Chmod(projectsDir, 0o555))
	t.Cleanup(func() { require.NoError(t, os.Chmod(projectsDir, 0o755)) })

	sync := &projectInternal.GitOpsSync{
		ID:            "sync-unwritable",
		Name:          "nod",
		EnvironmentID: "0",
		ComposePath:   "docker-compose.yaml",
		ProjectName:   "nod",
		SyncDirectory: true,
	}
	_, _, _, _, err := svc.syncProjectDirectory(t.Context(), sync, nil, nil, types.Actor{})
	require.ErrorIs(t, err, os.ErrPermission)
	require.ErrorContains(t, err, "projects directory "+projectsDir+" is not writable by the runtime user")
}

func TestGitOpsSyncService_SyncProjectDirectory_CreatesProjectPreservingRepoLayout(t *testing.T) {
	ctx := t.Context()
	svc, db, _ := setupSyncTestService(t)

	sync := &projectInternal.GitOpsSync{
		ID:            "sync-directory-create",
		Name:          "demo-sync",
		EnvironmentID: "0",
		RepositoryID:  "repo-1",
		ComposePath:   "apps/demo/docker-compose.yaml",
		ProjectName:   "demo-project",
		SyncDirectory: true,
	}
	require.NoError(t, db.Create(sync).Error)

	gitEnvContent := "# keep git formatting\r\nZ_LAST=last\r\nCLOUDFLARE_CLIENT_SECRET=$$pbkdf2-sha512$$310000$$XXX\r\nQUOTED_SECRET='$pbkdf2-sha512$310000$XXX'\r\nA_FIRST=first"
	syncFiles := []projects.SyncFile{
		{
			RelativePath: "docker-compose.yaml",
			Content: []byte(`include:
  - meta.yaml
services:
  app:
    image: nginx:alpine
    env_file:
      - .env
`),
		},
		{
			RelativePath: "meta.yaml",
			Content: []byte(`services:
  helper:
    image: busybox:latest
`),
		},
		{
			RelativePath: ".env",
			Content:      []byte(gitEnvContent),
		},
	}

	project, syncedFiles, created, changed, err := svc.syncProjectDirectory(ctx, sync, syncFiles, nil, types.Actor{})
	require.NoError(t, err)
	require.NotNil(t, project)
	require.True(t, created)
	require.True(t, changed)
	// .env is a reserved root env file: it is routed through the override
	// merge rather than tracked as a raw synced file.
	require.ElementsMatch(t, []string{"docker-compose.yaml", "meta.yaml"}, syncedFiles)

	composePath, detectErr := projects.DetectComposeFile(t.Context(), "", project.Path)
	require.NoError(t, detectErr)
	assert.Equal(t, filepath.Join(project.Path, "docker-compose.yaml"), composePath)

	composeBytes, err := os.ReadFile(filepath.Join(project.Path, "docker-compose.yaml"))
	require.NoError(t, err)
	assert.Contains(t, string(composeBytes), "include:")

	metaBytes, err := os.ReadFile(filepath.Join(project.Path, "meta.yaml"))
	require.NoError(t, err)
	assert.Contains(t, string(metaBytes), "helper:")

	envBytes, err := os.ReadFile(filepath.Join(project.Path, ".env"))
	require.NoError(t, err)
	assert.Equal(t, gitEnvContent, string(envBytes))

	gitEnvBytes, err := os.ReadFile(filepath.Join(project.Path, ".env.git"))
	require.NoError(t, err)
	assert.Equal(t, gitEnvContent, string(gitEnvBytes))

	parsedEnv, err := projects.ParseProjectEnvFile(t.Context(), filepath.Join(project.Path, ".env"), nil)
	require.NoError(t, err)
	assert.Equal(t, "$pbkdf2-sha512$310000$XXX", parsedEnv["CLOUDFLARE_CLIENT_SECRET"])
	assert.Equal(t, "$pbkdf2-sha512$310000$XXX", parsedEnv["QUOTED_SECRET"])

	_, statErr := os.Stat(filepath.Join(project.Path, "compose.yaml"))
	require.ErrorIs(t, statErr, os.ErrNotExist)
}

func TestGitOpsSyncService_SyncProjectDirectory_RejectsArchivedProject(t *testing.T) {
	svc, db, projectsDir := setupSyncTestService(t)
	project := &projectInternal.Project{
		ID:              "archived",
		Name:            "demo",
		Path:            filepath.Join(projectsDir, "demo"),
		IsArchived:      true,
		GitOpsManagedBy: new("sync-archived"),
	}
	require.NoError(t, db.Create(project).Error)
	sync := &projectInternal.GitOpsSync{
		ID:            "sync-archived",
		Name:          "demo-sync",
		EnvironmentID: "0",
		RepositoryID:  "repo-1",
		ComposePath:   "docker-compose.yml",
		ProjectName:   project.Name,
		ProjectID:     &project.ID,
		SyncDirectory: true,
	}
	require.NoError(t, db.Create(sync).Error)
	writeFile(t, project.Path, sync.ComposePath, []byte("services: {}\n"))
	writeFile(t, project.Path, "config/dynamic_config.yml", []byte("original"))
	files := []projects.SyncFile{
		{RelativePath: sync.ComposePath, Content: []byte("services: {app: {image: nginx}}\n")},
		{RelativePath: "config/dynamic_config.yml", Content: []byte("updated")},
	}

	_, synced, _, changed, err := svc.syncProjectDirectory(t.Context(), sync, files, nil, types.Actor{})
	assert.ErrorIs(t, err, common.ErrProjectArchived)
	assert.False(t, changed)
	assert.Empty(t, synced)
	compose, err := os.ReadFile(filepath.Join(project.Path, sync.ComposePath))
	require.NoError(t, err)
	assert.Equal(t, "services: {}\n", string(compose))
	configBytes, err := os.ReadFile(filepath.Join(project.Path, "config", "dynamic_config.yml"))
	require.NoError(t, err)
	assert.Equal(t, "original", string(configBytes))
}

func TestGitOpsSyncService_SyncProjectDirectory_UpdatesProjectAndCleansOldSyncedFiles(t *testing.T) {
	ctx := t.Context()
	svc, db, projectsDir := setupSyncTestService(t)

	projectPath := filepath.Join(projectsDir, "demo-project")
	require.NoError(t, os.MkdirAll(filepath.Join(projectPath, "nested"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "docker-compose.yaml"), []byte(`include:
  - meta.yaml
services:
  app:
    image: nginx:1.26-alpine
`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "meta.yaml"), []byte(`services:
  helper:
    image: busybox:1.36
`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "old.txt"), []byte("remove me\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "keep.txt"), []byte("keep me\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "compose.yaml"), []byte("services: {}\n"), 0o644))

	project := &projectInternal.Project{
		ID:      "proj-directory-update",
		Name:    "demo-project",
		DirName: new("demo-project"),
		Path:    projectPath,
		Status:  projectInternal.ProjectStatusStopped,
	}
	require.NoError(t, db.Create(project).Error)

	oldSyncedFilesJSON, err := json.Marshal([]string{"docker-compose.yaml", "meta.yaml", "old.txt"})
	require.NoError(t, err)

	sync := &projectInternal.GitOpsSync{
		ID:            "sync-directory-update",
		Name:          "demo-sync",
		EnvironmentID: "0",
		RepositoryID:  "repo-1",
		ComposePath:   "apps/demo/docker-compose.yaml",
		ProjectName:   "demo-project",
		ProjectID:     &project.ID,
		SyncDirectory: true,
		SyncedFiles:   new(string(oldSyncedFilesJSON)),
	}
	require.NoError(t, db.Create(sync).Error)

	syncFiles := []projects.SyncFile{
		{
			RelativePath: "docker-compose.yaml",
			Content: []byte(`include:
  - nested/feature.yaml
services:
  app:
    image: nginx:1.27-alpine
`),
		},
		{
			RelativePath: "nested/feature.yaml",
			Content: []byte(`services:
  worker:
    image: busybox:latest
`),
		},
	}

	keepBefore, err := os.Stat(filepath.Join(projectPath, "keep.txt"))
	require.NoError(t, err)

	updatedProject, syncedFiles, created, changed, err := svc.syncProjectDirectory(ctx, sync, syncFiles, nil, types.Actor{})
	require.NoError(t, err)
	require.NotNil(t, updatedProject)
	require.False(t, created)
	require.True(t, changed)
	require.ElementsMatch(t, []string{"docker-compose.yaml", "nested/feature.yaml"}, syncedFiles)

	composePath, detectErr := projects.DetectComposeFile(t.Context(), "", updatedProject.Path)
	require.NoError(t, detectErr)
	assert.Equal(t, filepath.Join(updatedProject.Path, "docker-compose.yaml"), composePath)

	_, statErr := os.Stat(filepath.Join(updatedProject.Path, "old.txt"))
	require.ErrorIs(t, statErr, os.ErrNotExist)

	_, statErr = os.Stat(filepath.Join(updatedProject.Path, "compose.yaml"))
	require.ErrorIs(t, statErr, os.ErrNotExist)

	// An untracked sibling is outside the sync's scope: never copied, rewritten or pruned.
	keepAfter, err := os.Stat(filepath.Join(updatedProject.Path, "keep.txt"))
	require.NoError(t, err)
	assert.True(t, os.SameFile(keepBefore, keepAfter))
	assert.Equal(t, keepBefore.ModTime(), keepAfter.ModTime())
	keepBytes, err := os.ReadFile(filepath.Join(updatedProject.Path, "keep.txt"))
	require.NoError(t, err)
	assert.Equal(t, "keep me\n", string(keepBytes))

	featureBytes, err := os.ReadFile(filepath.Join(updatedProject.Path, "nested", "feature.yaml"))
	require.NoError(t, err)
	assert.Contains(t, string(featureBytes), "worker:")
}

func TestGitOpsSyncService_SyncProjectDirectory_PreservesEnvOverrideAndAddsNewGitKey(t *testing.T) {
	ctx := t.Context()
	svc, db, projectsDir := setupSyncTestService(t)

	projectPath := filepath.Join(projectsDir, "demo-project")
	require.NoError(t, os.MkdirAll(projectPath, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "docker-compose.yaml"), []byte(`services:
  app:
    image: nginx:1.26-alpine
`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, ".env.git"), []byte("FOO=git\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "project.env"), []byte("FOO=useredit\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, ".env"), []byte("FOO=useredit\n"), 0o644))

	project := &projectInternal.Project{
		ID:      "proj-directory-env-preserve",
		Name:    "demo-project",
		DirName: new("demo-project"),
		Path:    projectPath,
		Status:  projectInternal.ProjectStatusStopped,
	}
	require.NoError(t, db.Create(project).Error)

	oldSyncedFilesJSON, err := json.Marshal([]string{"docker-compose.yaml"})
	require.NoError(t, err)

	sync := &projectInternal.GitOpsSync{
		ID:            "sync-directory-env-preserve",
		Name:          "demo-sync",
		EnvironmentID: "0",
		RepositoryID:  "repo-1",
		ComposePath:   "apps/demo/docker-compose.yaml",
		ProjectName:   "demo-project",
		ProjectID:     &project.ID,
		SyncDirectory: true,
		SyncedFiles:   new(string(oldSyncedFilesJSON)),
	}
	require.NoError(t, db.Create(sync).Error)

	newGitEnvContent := "FOO=gitnew\nBAR=new\n"
	syncFiles := []projects.SyncFile{
		{
			RelativePath: "docker-compose.yaml",
			Content: []byte(`services:
  app:
    image: nginx:1.27-alpine
`),
		},
		{
			RelativePath: ".env",
			Content:      []byte(newGitEnvContent),
		},
	}

	updatedProject, syncedFiles, created, changed, err := svc.syncProjectDirectory(ctx, sync, syncFiles, nil, types.Actor{})
	require.NoError(t, err)
	require.NotNil(t, updatedProject)
	require.False(t, created)
	require.True(t, changed)
	require.ElementsMatch(t, []string{"docker-compose.yaml"}, syncedFiles)

	effectiveBytes, err := os.ReadFile(filepath.Join(updatedProject.Path, ".env"))
	require.NoError(t, err)
	assert.Equal(t, "FOO=useredit\nBAR=new\n", string(effectiveBytes))

	gitBytes, err := os.ReadFile(filepath.Join(updatedProject.Path, ".env.git"))
	require.NoError(t, err)
	assert.Equal(t, newGitEnvContent, string(gitBytes))

	overrideBytes, err := os.ReadFile(filepath.Join(updatedProject.Path, "project.env"))
	require.NoError(t, err)
	assert.Equal(t, "FOO=useredit\n", string(overrideBytes))

	effectiveEnv, err := projects.ParseProjectEnvFile(t.Context(), filepath.Join(updatedProject.Path, ".env"), nil)
	require.NoError(t, err)
	assert.Equal(t, projects.EnvMap{"FOO": "useredit", "BAR": "new"}, effectiveEnv)

	gitEnv, err := projects.ParseProjectEnvFile(t.Context(), filepath.Join(updatedProject.Path, ".env.git"), nil)
	require.NoError(t, err)
	assert.Equal(t, projects.EnvMap{"FOO": "gitnew", "BAR": "new"}, gitEnv)

	overrideEnv, err := projects.ParseProjectEnvFile(t.Context(), filepath.Join(updatedProject.Path, "project.env"), nil)
	require.NoError(t, err)
	assert.Equal(t, projects.EnvMap{"FOO": "useredit"}, overrideEnv)
}

func TestGitOpsSyncService_SyncProjectDirectory_MigratesLegacyTrackedEnvOnFirstSyncAfterUpgrade(t *testing.T) {
	ctx := t.Context()
	svc, db, projectsDir := setupSyncTestService(t)

	projectPath := filepath.Join(projectsDir, "demo-project")
	require.NoError(t, os.MkdirAll(projectPath, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "docker-compose.yaml"), []byte(`services:
  app:
    image: nginx:1.26-alpine
`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, ".env"), []byte("LOCAL_ONLY=1\n"), 0o644))

	project := &projectInternal.Project{
		ID:      "proj-directory-legacy-env-migrate",
		Name:    "demo-project",
		DirName: new("demo-project"),
		Path:    projectPath,
		Status:  projectInternal.ProjectStatusStopped,
	}
	require.NoError(t, db.Create(project).Error)

	// A pre-fix sync recorded .env as a plain tracked file.
	oldSyncedFilesJSON, err := json.Marshal([]string{"docker-compose.yaml", ".env"})
	require.NoError(t, err)

	sync := &projectInternal.GitOpsSync{
		ID:            "sync-directory-legacy-env-migrate",
		Name:          "demo-sync",
		EnvironmentID: "0",
		RepositoryID:  "repo-1",
		ComposePath:   "apps/demo/docker-compose.yaml",
		ProjectName:   "demo-project",
		ProjectID:     &project.ID,
		SyncDirectory: true,
		SyncedFiles:   new(string(oldSyncedFilesJSON)),
	}
	require.NoError(t, db.Create(sync).Error)

	syncFiles := []projects.SyncFile{
		{
			RelativePath: "docker-compose.yaml",
			Content: []byte(`services:
  app:
    image: nginx:1.27-alpine
`),
		},
		{
			RelativePath: ".env",
			Content:      []byte("BASE=git\n"),
		},
	}

	updatedProject, _, created, _, err := svc.syncProjectDirectory(ctx, sync, syncFiles, nil, types.Actor{})
	require.NoError(t, err)
	require.NotNil(t, updatedProject)
	require.False(t, created)

	effectiveEnv, err := projects.ParseProjectEnvFile(t.Context(), filepath.Join(updatedProject.Path, ".env"), nil)
	require.NoError(t, err)
	assert.Equal(t, projects.EnvMap{"BASE": "git", "LOCAL_ONLY": "1"}, effectiveEnv)

	overrideEnv, err := projects.ParseProjectEnvFile(t.Context(), filepath.Join(updatedProject.Path, "project.env"), nil)
	require.NoError(t, err)
	assert.Equal(t, projects.EnvMap{"LOCAL_ONLY": "1"}, overrideEnv)
}

func TestGitOpsSyncService_SyncProjectDirectory_IgnoresCommittedReservedEnvFiles(t *testing.T) {
	ctx := t.Context()
	svc, db, _ := setupSyncTestService(t)

	sync := &projectInternal.GitOpsSync{
		ID:            "sync-directory-reserved-env",
		Name:          "demo-sync",
		EnvironmentID: "0",
		RepositoryID:  "repo-1",
		ComposePath:   "apps/demo/docker-compose.yaml",
		ProjectName:   "demo-project-reserved",
		SyncDirectory: true,
	}
	require.NoError(t, db.Create(sync).Error)

	syncFiles := []projects.SyncFile{
		{
			RelativePath: "docker-compose.yaml",
			Content: []byte(`services:
  app:
    image: nginx:alpine
`),
		},
		{
			RelativePath: ".env",
			Content:      []byte("FOO=fromgit\n"),
		},
		{
			RelativePath: ".env.git",
			Content:      []byte("poison\n"),
		},
		{
			RelativePath: "project.env",
			Content:      []byte("poison\n"),
		},
	}

	project, syncedFiles, created, _, err := svc.syncProjectDirectory(ctx, sync, syncFiles, nil, types.Actor{})
	require.NoError(t, err)
	require.NotNil(t, project)
	require.True(t, created)
	require.ElementsMatch(t, []string{"docker-compose.yaml"}, syncedFiles)

	effectiveEnv, err := projects.ParseProjectEnvFile(t.Context(), filepath.Join(project.Path, ".env"), nil)
	require.NoError(t, err)
	assert.Equal(t, projects.EnvMap{"FOO": "fromgit"}, effectiveEnv)

	gitBytes, err := os.ReadFile(filepath.Join(project.Path, ".env.git"))
	require.NoError(t, err)
	assert.NotContains(t, string(gitBytes), "poison")
	gitEnv, err := projects.ParseProjectEnvFile(t.Context(), filepath.Join(project.Path, ".env.git"), nil)
	require.NoError(t, err)
	assert.Equal(t, projects.EnvMap{"FOO": "fromgit"}, gitEnv)

	_, statErr := os.Stat(filepath.Join(project.Path, "project.env"))
	assert.True(t, os.IsNotExist(statErr))
}

func TestGitOpsSyncService_DirectorySync_RealWalkWithNestedConfig(t *testing.T) {
	ctx := t.Context()
	svc, db, _ := setupSyncTestService(t)
	svc.repoService = &gitrepoInternal.GitRepositoryService{Client: git.NewClient("")}

	repoPath := t.TempDir()
	writeFile(t, repoPath, "traefik (nl10)/docker-compose.yml", []byte(`services:
  traefik:
    image: traefik:v3.4
    volumes:
      - ./letsencrypt:/letsencrypt
      - ./logs:/var/log/traefik
      - ./config/dynamic_config.yml:/etc/traefik/dynamic_config.yml:ro
`))
	writeFile(t, repoPath, "traefik (nl10)/config/dynamic_config.yml", []byte("http:\n  routers:\n    dashboard:\n      rule: Host(`traefik.example.com`)\n"))

	sync := &projectInternal.GitOpsSync{
		ID:            "sync-directory-real-walk",
		Name:          "traefik-sync",
		EnvironmentID: "0",
		RepositoryID:  "repo-1",
		ComposePath:   "traefik (nl10)/docker-compose.yml",
		ProjectName:   "traefik (nl10)",
		SyncDirectory: true,
	}
	require.NoError(t, db.Create(sync).Error)

	syncFiles, err := svc.walkAndParseSyncDirectory(ctx, sync, &preparedSyncSource{repoPath: repoPath})
	require.NoError(t, err)
	var composeContent string
	for _, f := range syncFiles {
		if f.RelativePath == "docker-compose.yml" {
			composeContent = string(f.Content)
		}
	}
	assert.Contains(t, composeContent, "./config/dynamic_config.yml")

	project, syncedFiles, created, changed, err := svc.syncProjectDirectory(ctx, sync, syncFiles, nil, types.Actor{})
	require.NoError(t, err)
	require.NotNil(t, project)
	require.True(t, created)
	require.True(t, changed)
	require.ElementsMatch(t, []string{"docker-compose.yml", "config/dynamic_config.yml"}, syncedFiles)

	composePath, detectErr := projects.DetectComposeFile(t.Context(), "", project.Path)
	require.NoError(t, detectErr)
	assert.Equal(t, filepath.Join(project.Path, "docker-compose.yml"), composePath)

	composeInfo, err := os.Stat(filepath.Join(project.Path, "docker-compose.yml"))
	require.NoError(t, err)
	assert.False(t, composeInfo.IsDir())

	configPath := filepath.Join(project.Path, "config", "dynamic_config.yml")
	configInfo, err := os.Stat(configPath)
	require.NoError(t, err)
	assert.False(t, configInfo.IsDir())

	configBytes, err := os.ReadFile(configPath)
	require.NoError(t, err)
	assert.Contains(t, string(configBytes), "dashboard:")
}

func TestGitOpsSyncService_DirectorySync_OverwritesExistingDirectoryAtFilePath(t *testing.T) {
	ctx := t.Context()
	svc, db, projectsDir := setupSyncTestService(t)
	svc.repoService = &gitrepoInternal.GitRepositoryService{Client: git.NewClient("")}

	repoPath := t.TempDir()
	writeFile(t, repoPath, "traefik (nl10)/docker-compose.yml", []byte(`services:
  traefik:
    image: traefik:v3.4
    volumes:
      - ./letsencrypt:/letsencrypt
      - ./logs:/var/log/traefik
      - ./config/dynamic_config.yml:/etc/traefik/dynamic_config.yml:ro
`))
	writeFile(t, repoPath, "traefik (nl10)/config/dynamic_config.yml", []byte("http:\n  routers:\n    dashboard:\n      rule: Host(`traefik.example.com`)\n"))

	projectPath := filepath.Join(projectsDir, "traefik-project")
	require.NoError(t, os.MkdirAll(filepath.Join(projectPath, "config", "dynamic_config.yml"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(projectPath, "letsencrypt"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(projectPath, "logs"), 0o755))

	dirName := "traefik-project"
	project := &projectInternal.Project{
		ID:      "proj-directory-docker-dir-conflict",
		Name:    "traefik-project",
		DirName: &dirName,
		Path:    projectPath,
		Status:  projectInternal.ProjectStatusStopped,
	}
	require.NoError(t, db.Create(project).Error)

	sync := &projectInternal.GitOpsSync{
		ID:            "sync-directory-docker-dir-conflict",
		Name:          "traefik-sync",
		EnvironmentID: "0",
		RepositoryID:  "repo-1",
		ComposePath:   "traefik (nl10)/docker-compose.yml",
		ProjectName:   "traefik-project",
		ProjectID:     &project.ID,
		SyncDirectory: true,
	}
	require.NoError(t, db.Create(sync).Error)

	syncFiles, err := svc.walkAndParseSyncDirectory(ctx, sync, &preparedSyncSource{repoPath: repoPath})
	require.NoError(t, err)

	updatedProject, syncedFiles, created, changed, err := svc.syncProjectDirectory(ctx, sync, syncFiles, nil, types.Actor{})
	require.NoError(t, err)
	require.NotNil(t, updatedProject)
	require.False(t, created)
	require.True(t, changed)
	require.ElementsMatch(t, []string{"docker-compose.yml", "config/dynamic_config.yml"}, syncedFiles)

	configPath := filepath.Join(updatedProject.Path, "config", "dynamic_config.yml")
	configInfo, err := os.Stat(configPath)
	require.NoError(t, err)
	assert.False(t, configInfo.IsDir())

	configBytes, err := os.ReadFile(configPath)
	require.NoError(t, err)
	assert.Contains(t, string(configBytes), "dashboard:")

	composeInfo, err := os.Stat(filepath.Join(updatedProject.Path, "docker-compose.yml"))
	require.NoError(t, err)
	assert.False(t, composeInfo.IsDir())

	dockerArtifactInfo, err := os.Stat(filepath.Join(updatedProject.Path, "letsencrypt"))
	require.NoError(t, err)
	assert.True(t, dockerArtifactInfo.IsDir())

	dockerArtifactInfo, err = os.Stat(filepath.Join(updatedProject.Path, "logs"))
	require.NoError(t, err)
	assert.True(t, dockerArtifactInfo.IsDir())
}

func TestGitOpsSyncService_CreateDirectorySyncProject_RollsBackProjectOnUpdateFailure(t *testing.T) {
	ctx := t.Context()
	svc, db, projectsDir := setupSyncTestService(t)

	sync := &projectInternal.GitOpsSync{
		ID:            "sync-directory-tx-rollback",
		Name:          "demo-sync",
		EnvironmentID: "0",
		RepositoryID:  "repo-1",
		ComposePath:   "apps/demo/docker-compose.yaml",
		ProjectName:   "demo-project",
		SyncDirectory: true,
	}
	require.NoError(t, db.Create(sync).Error)

	stagePath := filepath.Join(projectsDir, ".gitops-sync-stage-test")
	require.NoError(t, os.MkdirAll(stagePath, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(stagePath, "docker-compose.yaml"), []byte("services: {}\n"), 0o644))

	stage := &stagedDirectorySync{
		stagePath:       stagePath,
		stageLogical:    "/.gitops-sync-stage-test",
		composeFileName: "docker-compose.yaml",
		serviceCount:    1,
	}

	callbackName := "test:fail_project_gitops_update"
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "projects" {
			_ = tx.AddError(errors.New("forced project update failure"))
		}
	}))
	defer func() {
		_ = db.Callback().Update().Remove(callbackName)
	}()

	project, err := svc.createDirectorySyncProject(ctx, sync, stage, types.Actor{})
	require.Error(t, err)
	require.Nil(t, project)
	assert.Contains(t, err.Error(), "failed to mark project as GitOps-managed")

	var projectCount int64
	require.NoError(t, db.Model(&projectInternal.Project{}).Count(&projectCount).Error)
	assert.Zero(t, projectCount)

	var storedSync projectInternal.GitOpsSync
	require.NoError(t, db.First(&storedSync, "id = ?", sync.ID).Error)
	assert.Nil(t, storedSync.ProjectID)

	_, statErr := os.Stat(filepath.Join(projectsDir, "demo-project"))
	require.ErrorIs(t, statErr, os.ErrNotExist)
}

func TestGitOpsSyncService_UpdateDirectorySyncProject_RollsBackScopedChangesOnUpdateFailure(t *testing.T) {
	ctx := t.Context()
	svc, db, projectsDir := setupSyncTestService(t)

	projectPath := filepath.Join(projectsDir, "demo-project")
	writeFile(t, projectPath, "docker-compose.yaml", []byte("services:\n  app:\n    image: nginx:1.26-alpine\n"))
	writeFile(t, projectPath, "old.txt", []byte("remove me\n"))
	writeFile(t, projectPath, "keep.txt", []byte("keep me\n"))
	writeFile(t, projectPath, ".env", []byte("A=1\n"))
	writeFile(t, projectPath, "data/blob.bin", []byte("bind-mount data\n"))
	require.NoError(t, os.MkdirAll(filepath.Join(projectPath, "config", "dynamic.yml"), 0o755))

	// Pre-linked, so the only projects-table update during the sync is the
	// metadata write that follows promotion.
	const syncID = "sync-directory-update-rollback"
	project := &projectInternal.Project{
		ID:              "proj-directory-update-rollback",
		Name:            "demo-project",
		DirName:         new("demo-project"),
		Path:            projectPath,
		Status:          projectInternal.ProjectStatusStopped,
		GitOpsManagedBy: new(syncID),
	}
	require.NoError(t, db.Create(project).Error)

	oldSyncedFilesJSON, err := json.Marshal([]string{"docker-compose.yaml", "old.txt"})
	require.NoError(t, err)
	sync := &projectInternal.GitOpsSync{
		ID:            syncID,
		Name:          "demo-sync",
		EnvironmentID: "0",
		RepositoryID:  "repo-1",
		ComposePath:   "apps/demo/docker-compose.yaml",
		ProjectName:   "demo-project",
		ProjectID:     &project.ID,
		SyncDirectory: true,
		SyncedFiles:   new(string(oldSyncedFilesJSON)),
	}
	require.NoError(t, db.Create(sync).Error)

	syncFiles := []projects.SyncFile{
		{RelativePath: "docker-compose.yaml", Content: []byte("services:\n  app:\n    image: nginx:1.27-alpine\n")},
		{RelativePath: "config/dynamic.yml", Content: []byte("http: {}\n")},
		{RelativePath: ".env", Content: []byte("A=1\nB=2\n")},
	}

	composeBefore, err := os.Stat(filepath.Join(projectPath, "docker-compose.yaml"))
	require.NoError(t, err)
	keepBefore, err := os.Stat(filepath.Join(projectPath, "keep.txt"))
	require.NoError(t, err)
	blobBefore, err := os.Stat(filepath.Join(projectPath, "data", "blob.bin"))
	require.NoError(t, err)

	var composeAtFailure string
	var backupContents []string
	callbackName := "test:fail_project_gitops_directory_update"
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement == nil || tx.Statement.Table != "projects" {
			return
		}
		liveCompose, readErr := os.ReadFile(filepath.Join(projectPath, "docker-compose.yaml"))
		require.NoError(t, readErr)
		composeAtFailure = string(liveCompose)
		entries, readErr := os.ReadDir(projectsDir)
		require.NoError(t, readErr)
		for _, entry := range entries {
			if !strings.HasPrefix(entry.Name(), ".gitops-backup-") {
				continue
			}
			backupDir := filepath.Join(projectsDir, entry.Name())
			_ = filepath.WalkDir(backupDir, func(p string, _ os.DirEntry, _ error) error {
				rel, _ := filepath.Rel(backupDir, p)
				backupContents = append(backupContents, filepath.ToSlash(rel))
				return nil
			})
		}
		_ = tx.AddError(errors.New("forced project update failure"))
	}))
	defer func() {
		_ = db.Callback().Update().Remove(callbackName)
	}()

	updatedProject, _, _, _, err := svc.syncProjectDirectory(ctx, sync, syncFiles, nil, types.Actor{})
	require.Error(t, err)
	require.Nil(t, updatedProject)
	assert.Contains(t, err.Error(), "forced project update failure")
	assert.NotContains(t, err.Error(), "rollback project directory")

	// Promotion had already applied the new files when the failure fired, and
	// the backup held only the paths the sync touches, never unrelated data.
	assert.Contains(t, composeAtFailure, "nginx:1.27-alpine")
	assert.ElementsMatch(t, []string{".", ".env", "config", "config/dynamic.yml", "docker-compose.yaml", "old.txt"}, backupContents)

	composeAfter, err := os.Stat(filepath.Join(projectPath, "docker-compose.yaml"))
	require.NoError(t, err)
	assert.True(t, os.SameFile(composeBefore, composeAfter))
	composeBytes, err := os.ReadFile(filepath.Join(projectPath, "docker-compose.yaml"))
	require.NoError(t, err)
	assert.Contains(t, string(composeBytes), "nginx:1.26-alpine")

	oldBytes, err := os.ReadFile(filepath.Join(projectPath, "old.txt"))
	require.NoError(t, err)
	assert.Equal(t, "remove me\n", string(oldBytes))

	configInfo, err := os.Stat(filepath.Join(projectPath, "config", "dynamic.yml"))
	require.NoError(t, err)
	assert.True(t, configInfo.IsDir())

	envBytes, err := os.ReadFile(filepath.Join(projectPath, ".env"))
	require.NoError(t, err)
	assert.Equal(t, "A=1\n", string(envBytes))
	_, statErr := os.Lstat(filepath.Join(projectPath, projects.GitSourceEnvFileName))
	require.ErrorIs(t, statErr, os.ErrNotExist)

	keepAfter, err := os.Stat(filepath.Join(projectPath, "keep.txt"))
	require.NoError(t, err)
	assert.True(t, os.SameFile(keepBefore, keepAfter))
	assert.Equal(t, keepBefore.ModTime(), keepAfter.ModTime())
	blobAfter, err := os.Stat(filepath.Join(projectPath, "data", "blob.bin"))
	require.NoError(t, err)
	assert.True(t, os.SameFile(blobBefore, blobAfter))
	assert.Equal(t, blobBefore.ModTime(), blobAfter.ModTime())

	entries, err := os.ReadDir(projectsDir)
	require.NoError(t, err)
	for _, entry := range entries {
		assert.False(t, projects.IsGitOpsScratchDirName(entry.Name()), "leaked scratch directory %s", entry.Name())
	}
}

func TestGitOpsSyncService_GetDirectorySyncProject_RelinksManagedProjectWhenProjectIDStale(t *testing.T) {
	ctx := t.Context()
	svc, db, projectsDir := setupSyncTestService(t)

	projectPath := filepath.Join(projectsDir, "Radarr-3")
	require.NoError(t, os.MkdirAll(projectPath, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "radarr.yaml"), []byte("services:\n  app:\n    image: lscr.io/linuxserver/radarr:latest\n"), 0o644))

	missingProjectID := "missing-project"
	sync := &projectInternal.GitOpsSync{
		ID:            "sync-directory-relink",
		Name:          "radarr-sync",
		EnvironmentID: "0",
		RepositoryID:  "repo-1",
		ComposePath:   "apps/media/radarr.yaml",
		ProjectName:   "Radarr",
		ProjectID:     &missingProjectID,
		SyncDirectory: true,
	}
	require.NoError(t, db.Create(sync).Error)

	dirName := "Radarr-3"
	project := &projectInternal.Project{
		ID:              "proj-directory-relink",
		Name:            "Radarr",
		DirName:         &dirName,
		Path:            projectPath,
		Status:          projectInternal.ProjectStatusStopped,
		GitOpsManagedBy: &sync.ID,
	}
	require.NoError(t, db.Create(project).Error)

	recovered, err := svc.DirectoryProject(ctx, sync)
	require.NoError(t, err)
	require.NotNil(t, recovered)
	assert.Equal(t, project.ID, recovered.ID)

	var storedSync projectInternal.GitOpsSync
	require.NoError(t, db.First(&storedSync, "id = ?", sync.ID).Error)
	require.NotNil(t, storedSync.ProjectID)
	assert.Equal(t, project.ID, *storedSync.ProjectID)
}

func TestGitOpsSyncService_GetDirectorySyncProject_RecoversUniqueDirectoryCandidate(t *testing.T) {
	ctx := t.Context()
	svc, db, projectsDir := setupSyncTestService(t)

	projectPath := filepath.Join(projectsDir, "Radarr-3")
	require.NoError(t, os.MkdirAll(projectPath, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "radarr.yaml"), []byte("services:\n  app:\n    image: lscr.io/linuxserver/radarr:latest\n"), 0o644))

	missingProjectID := "missing-project"
	sync := &projectInternal.GitOpsSync{
		ID:            "sync-directory-disk-recovery",
		Name:          "radarr-sync",
		EnvironmentID: "0",
		RepositoryID:  "repo-1",
		ComposePath:   "apps/media/radarr.yaml",
		ProjectName:   "Radarr",
		ProjectID:     &missingProjectID,
		SyncDirectory: true,
	}
	require.NoError(t, db.Create(sync).Error)

	recovered, err := svc.DirectoryProject(ctx, sync)
	require.NoError(t, err)
	require.NotNil(t, recovered)
	assert.Equal(t, projectPath, recovered.Path)
	require.NotNil(t, recovered.GitOpsManagedBy)
	assert.Equal(t, sync.ID, *recovered.GitOpsManagedBy)

	var storedSync projectInternal.GitOpsSync
	require.NoError(t, db.First(&storedSync, "id = ?", sync.ID).Error)
	require.NotNil(t, storedSync.ProjectID)
	assert.Equal(t, recovered.ID, *storedSync.ProjectID)

	var storedProject projectInternal.Project
	require.NoError(t, db.First(&storedProject, "id = ?", recovered.ID).Error)
	assert.Equal(t, projectPath, storedProject.Path)
	assert.Equal(t, 1, storedProject.ServiceCount)
}

func TestGitOpsSyncService_SyncProjectDirectory_PreservesUnreadableBindMountData(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permission bits are not enforced on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("permission bits are ignored when running as root")
	}

	ctx := t.Context()
	svc, db, projectsDir := setupSyncTestService(t)

	projectPath := filepath.Join(projectsDir, "demo-project")
	writeFile(t, projectPath, "docker-compose.yaml", []byte(`services:
  app:
    image: nginx:1.26-alpine
`))

	// A container wrote a foreign-owned, unreadable file into a relative bind-mount
	// directory inside the project. Arcane's PUID cannot read it.
	secretPath := filepath.Join(projectPath, "data", "secret.bin")
	require.NoError(t, os.MkdirAll(filepath.Dir(secretPath), 0o755))
	require.NoError(t, os.WriteFile(secretPath, []byte("supersecret"), 0o644))
	require.NoError(t, os.Chmod(secretPath, 0o000))
	t.Cleanup(func() { _ = os.Chmod(secretPath, 0o644) })

	project := &projectInternal.Project{
		ID:      "proj-unreadable-bindmount",
		Name:    "demo-project",
		DirName: new("demo-project"),
		Path:    projectPath,
		Status:  projectInternal.ProjectStatusStopped,
	}
	require.NoError(t, db.Create(project).Error)

	oldSyncedFilesJSON, err := json.Marshal([]string{"docker-compose.yaml"})
	require.NoError(t, err)

	sync := &projectInternal.GitOpsSync{
		ID:            "sync-unreadable-bindmount",
		Name:          "demo-sync",
		EnvironmentID: "0",
		RepositoryID:  "repo-1",
		ComposePath:   "apps/demo/docker-compose.yaml",
		ProjectName:   "demo-project",
		ProjectID:     &project.ID,
		SyncDirectory: true,
		SyncedFiles:   new(string(oldSyncedFilesJSON)),
	}
	require.NoError(t, db.Create(sync).Error)

	syncFiles := []projects.SyncFile{
		{
			RelativePath: "docker-compose.yaml",
			Content: []byte(`services:
  app:
    image: nginx:1.27-alpine
`),
		},
	}

	updatedProject, _, created, _, err := svc.syncProjectDirectory(ctx, sync, syncFiles, nil, types.Actor{})
	require.NoError(t, err)
	require.NotNil(t, updatedProject)
	require.False(t, created)

	require.NoError(t, os.Chmod(secretPath, 0o644))
	secretBytes, err := os.ReadFile(secretPath)
	require.NoError(t, err)
	assert.Equal(t, "supersecret", string(secretBytes))

	composeBytes, err := os.ReadFile(filepath.Join(updatedProject.Path, "docker-compose.yaml"))
	require.NoError(t, err)
	assert.Contains(t, string(composeBytes), "nginx:1.27-alpine")
}

func TestGitOpsSyncService_SyncProjectDirectory_PartialPullLeavesUnlistedFiles(t *testing.T) {
	compose := "services:\n  app:\n    image: nginx:1.27-alpine\n"
	tests := []struct {
		pull        *PullRequest
		wantPresent map[string]string
		name        string
		files       []projects.SyncFile
		wantAbsent  []string
		wantSynced  []string
	}{
		{
			name: "partial pull writes and removes only the listed files",
			pull: &PullRequest{Removed: []string{"gone.txt"}},
			files: []projects.SyncFile{
				{RelativePath: "config/app.conf", Content: []byte("a = 2\n")},
			},
			wantPresent: map[string]string{
				"compose.yaml":    compose,
				"extra.yaml":      compose,
				"old.txt":         "old\n",
				"local.txt":       "local\n",
				"config/app.conf": "a = 2\n",
			},
			wantAbsent: []string{"gone.txt"},
			wantSynced: []string{"config/app.conf"},
		},
		{
			name: "full sync prunes stale compose files and old synced files",
			files: []projects.SyncFile{
				{RelativePath: "compose.yaml", Content: []byte(compose)},
				{RelativePath: "config/app.conf", Content: []byte("a = 2\n")},
			},
			wantPresent: map[string]string{
				"compose.yaml":    compose,
				"local.txt":       "local\n",
				"config/app.conf": "a = 2\n",
			},
			wantAbsent: []string{"extra.yaml", "old.txt"},
			wantSynced: []string{"compose.yaml", "config/app.conf"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			svc, db, projectsDir := setupSyncTestService(t)
			projectPath := filepath.Join(projectsDir, "demo-project")
			require.NoError(t, os.MkdirAll(projectPath, 0o755))
			for name, content := range map[string]string{
				"compose.yaml": compose,
				"extra.yaml":   compose,
				"old.txt":      "old\n",
				"gone.txt":     "gone\n",
				"local.txt":    "local\n",
			} {
				require.NoError(t, os.WriteFile(filepath.Join(projectPath, name), []byte(content), 0o644))
			}
			project := &projectInternal.Project{
				ID:      "proj-partial",
				Name:    "demo-project",
				DirName: new("demo-project"),
				Path:    projectPath,
				Status:  projectInternal.ProjectStatusStopped,
			}
			require.NoError(t, db.Create(project).Error)
			syncedFilesJSON, err := json.Marshal([]string{"compose.yaml", "old.txt"})
			require.NoError(t, err)
			sync := &projectInternal.GitOpsSync{
				ID:            "sync-partial",
				Name:          "demo-sync",
				EnvironmentID: "0",
				RepositoryID:  "repo-1",
				ComposePath:   "backups/demo/compose.yaml",
				ProjectName:   "demo-project",
				ProjectID:     &project.ID,
				SyncedFiles:   new(string(syncedFilesJSON)),
			}
			require.NoError(t, db.Create(sync).Error)

			_, syncedFiles, created, changed, err := svc.syncProjectDirectory(t.Context(), sync, test.files, test.pull, types.Actor{})
			require.NoError(t, err)
			assert.False(t, created)
			assert.True(t, changed)
			assert.ElementsMatch(t, test.wantSynced, syncedFiles)
			for name, content := range test.wantPresent {
				got, readErr := os.ReadFile(filepath.Join(projectPath, filepath.FromSlash(name)))
				require.NoError(t, readErr, name)
				assert.Equal(t, content, string(got), name)
			}
			for _, name := range test.wantAbsent {
				assert.FileNotExists(t, filepath.Join(projectPath, name))
			}
		})
	}
}

func TestGitOpsSyncService_SyncTarget_SwarmSingleFileOverrideMatchesRedeploy(t *testing.T) {
	baseCompose := "services:\n  web:\n    image: nginx:base\n"
	repoOverride := "services:\n  web:\n    image: nginx:from-repo\n"
	envContent := "COMPOSE_FILE=compose.yaml:docker-compose.override.yml\n"

	tests := []struct {
		name               string
		selectedOverride   string
		globalEnv          string
		runtimeComposeFile string
		wantImage          string
	}{
		{
			name:             "non-default override replaces repo copy",
			selectedOverride: "services:\n  web:\n    image: nginx:from-override\n",
			wantImage:        "nginx:from-override",
		},
		{
			name:             "empty non-default override clears repo copy",
			selectedOverride: "",
			wantImage:        "nginx:base",
		},
		{
			name:      "global COMPOSE_ENV_FILES entry missing from the saved source is rejected",
			globalEnv: "COMPOSE_ENV_FILES=stack.env\n",
		},
		{
			name:               "provider COMPOSE_FILE entry missing from the saved source is rejected",
			runtimeComposeFile: "compose.yaml:extra.yaml",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			stackSourcesDir := t.TempDir()
			t.Setenv("ARCANE_SWARM_STACK_SOURCES_DIRECTORY", stackSourcesDir)

			svc, db, projectsDir := setupSyncTestService(t)
			require.NoError(t, db.AutoMigrate(&registryInternal.ContainerRegistry{}))
			if test.globalEnv != "" {
				writeFile(t, projectsDir, ".env.global", []byte(test.globalEnv))
			}

			var deployedImages []string
			dockerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				reqPath := strings.TrimPrefix(r.URL.Path, "/v1.41")
				switch {
				case r.Method == http.MethodGet && reqPath == "/info":
					_, _ = w.Write([]byte(`{"Swarm":{"LocalNodeState":"active","ControlAvailable":true}}`))
				case r.Method == http.MethodGet && (reqPath == "/services" || reqPath == "/networks" || reqPath == "/configs" || reqPath == "/secrets"):
					_, _ = w.Write([]byte(`[]`))
				case r.Method == http.MethodPost && reqPath == "/networks/create":
					_, _ = w.Write([]byte(`{"Id":"net-1"}`))
				case r.Method == http.MethodPost && reqPath == "/services/create":
					var spec mobySwarm.ServiceSpec
					assert.NoError(t, json.UnmarshalRead(r.Body, &spec))
					deployedImages = append(deployedImages, spec.TaskTemplate.ContainerSpec.Image)
					_, _ = w.Write([]byte(`{"ID":"svc-1"}`))
				default:
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(dockerServer.Close)

			cli, err := mobyClient.New(mobyClient.WithHost(dockerServer.URL), mobyClient.WithAPIVersion("1.41"), mobyClient.WithHTTPClient(dockerServer.Client()))
			require.NoError(t, err)
			t.Cleanup(func() { _ = cli.Close() })

			settingsEnv, err := settingsInternal.LoadEnv()
			require.NoError(t, err)
			settingsSvc, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
				Ctx:    ctx,
				DB:     db,
				Config: &config.Config{},
				Env:    settingsEnv,
			})
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, settingsSvc.Stop(context.WithoutCancel(t.Context()))) })

			svc.swarmService = swarmInternal.NewSwarmService(swarmInternal.SwarmServiceParams{
				DockerService:   dockerInternal.NewDockerClientService(ctx, db, settingsSvc, dockerInternal.ClientServiceOptions{}).WithClient(cli),
				SettingsService: settingsSvc,
				RegistryService: registryInternal.NewContainerRegistryService(registryInternal.ContainerRegistryServiceParams{DB: db}),
			})

			repoPath := t.TempDir()
			writeFile(t, repoPath, "apps/demo/compose.yaml", []byte(baseCompose))
			writeFile(t, repoPath, "apps/demo/docker-compose.override.yml", []byte(repoOverride))

			sync := &projectInternal.GitOpsSync{
				ID:            "sync-swarm-single-override",
				Name:          "demo-swarm-sync",
				EnvironmentID: "0",
				ComposePath:   "apps/demo/compose.yaml",
				ProjectName:   "demo-stack",
				TargetType:    "swarm_stack",
				SyncDirectory: false,
			}
			require.NoError(t, db.Create(sync).Error)

			syncedEnv := &envContent
			if test.runtimeComposeFile != "" {
				syncedEnv = nil
				projects.SetRuntimeGlobalEnv([]types.EnvVariable{{Key: "COMPOSE_FILE", Value: test.runtimeComposeFile, InMemory: true}}, nil)
				t.Cleanup(func() { projects.SetRuntimeGlobalEnv(nil, nil) })
			}
			source := &preparedSyncSource{
				repoPath:         repoPath,
				composeContent:   baseCompose,
				overrideContent:  new(test.selectedOverride),
				overrideFileName: "docker-compose.override.yml",
				envContent:       syncedEnv,
			}

			_, _, _, err = svc.syncTarget(ctx, ctx, sync, types.Actor{}, &types.GitOpsSyncResult{}, source, nil)
			if test.globalEnv != "" || test.runtimeComposeFile != "" {
				require.ErrorContains(t, err, "Sync entire directory")
				require.Empty(t, deployedImages)
				return
			}
			require.NoError(t, err)
			require.Equal(t, []string{test.wantImage}, deployedImages)
			cloneOverride, err := os.ReadFile(filepath.Join(repoPath, "apps", "demo", "docker-compose.override.yml"))
			require.NoError(t, err)
			assert.Equal(t, test.selectedOverride, string(cloneOverride))

			// Simulate a later UI redeploy from the saved stack source after the clone is discarded.
			require.NoError(t, os.RemoveAll(repoPath))
			stackSourceDir := filepath.Join(stackSourcesDir, "0", "demo-stack")
			savedCompose, err := os.ReadFile(filepath.Join(stackSourceDir, "compose.yaml"))
			require.NoError(t, err)
			savedOverride, err := os.ReadFile(filepath.Join(stackSourceDir, "compose.override.yaml"))
			if errors.Is(err, os.ErrNotExist) {
				savedOverride = nil
			} else {
				require.NoError(t, err)
			}
			savedNamedOverride, err := os.ReadFile(filepath.Join(stackSourceDir, "docker-compose.override.yml"))
			require.NoError(t, err)
			savedEnv, err := os.ReadFile(filepath.Join(stackSourceDir, ".env"))
			require.NoError(t, err)

			_, err = svc.swarmService.DeployStack(ctx, "0", types.SwarmStackDeployRequest{
				Name:             "demo-stack",
				ComposeContent:   string(savedCompose),
				OverrideContent:  string(savedOverride),
				EnvContent:       string(savedEnv),
				Files:            []types.SwarmSyncFile{{RelativePath: "docker-compose.override.yml", Content: savedNamedOverride}},
				Prune:            true,
				WithRegistryAuth: true,
			})
			require.NoError(t, err)
			require.Equal(t, []string{test.wantImage, test.wantImage}, deployedImages)
		})
	}
}
