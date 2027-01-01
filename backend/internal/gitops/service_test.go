package gitops

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	goGit "github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/backend"
	"github.com/go-git/go-git/v6/plumbing/transport"
	"github.com/go-git/go-git/v6/storage/memory"
	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"

	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"

	buildInternal "getarcane.dev/arcane/v3/internal/build"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	databaseTesting "getarcane.dev/arcane/v3/internal/database/testing"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	"getarcane.dev/arcane/v3/internal/gitops/children/backup"
	gitrepoInternal "getarcane.dev/arcane/v3/internal/gitrepo"
	imageInternal "getarcane.dev/arcane/v3/internal/image"
	projectInternal "getarcane.dev/arcane/v3/internal/project"
	registryInternal "getarcane.dev/arcane/v3/internal/registry"
	"getarcane.dev/arcane/v3/internal/scheduler/entityjobs"
	"getarcane.dev/arcane/v3/internal/scheduler/flow/flowtest"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	swarmInternal "getarcane.dev/arcane/v3/internal/swarm"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/types/v3"
)

type (
	gitOpsSyncTestScheduler struct {
		added   []string
		removed []string
	}

	backupTestEnv struct {
		service     *GitOpsSyncService
		db          *database.DB
		project     *database.Project
		projectsDir string
		projectPath string
	}
)

func newGitOpsTestDockerService(t *testing.T, settingsService *settingsInternal.SettingsService) *dockerInternal.DockerClientService {
	t.Helper()
	cli, err := mobyClient.New(mobyClient.WithHost(cmp.Or(os.Getenv("DOCKER_HOST"), "tcp://127.0.0.1:1")), mobyClient.WithAPIVersion("1.41"))
	require.NoError(t, err)
	return dockerInternal.NewDockerClientService(t.Context(), nil, settingsService, dockerInternal.ClientServiceOptions{}).WithClient(cli)
}

func loadTestConfig(t testing.TB) *config.Config {
	t.Helper()
	cfg, err := config.Load()
	require.NoError(t, err)
	return cfg
}

func setupGitOpsProjectTestDB(t *testing.T) *database.DB {
	t.Helper()
	return databaseTesting.New(t)
}

func newGitOpsSettingsServiceForTest(t testing.TB, ctx context.Context, db *database.DB) (*settingsInternal.SettingsService, error) {
	t.Helper()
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
	return service, err
}

func setupGitOpsSyncDirectoryTestService(t *testing.T, scheduler types.DynamicScheduler) (*GitOpsSyncService, *database.DB, string) {
	t.Helper()

	ctx := t.Context()
	db := setupGitOpsProjectTestDB(t)

	settingsService, err := newGitOpsSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	projectsDir := t.TempDir()
	require.NoError(t, settingsService.UpdateSetting(ctx, "projectsDirectory", projectsDir))

	eventService := eventInternal.NewEventService(db, loadTestConfig(t), nil)
	dockerService := newGitOpsTestDockerService(t, settingsService)
	registryService := registryInternal.NewContainerRegistryService(registryInternal.ContainerRegistryServiceParams{
		DB: db,
	})
	imageService := imageInternal.NewImageService(imageInternal.ImageServiceParams{
		DB:              db,
		DockerService:   dockerService,
		EventService:    eventService,
		SettingsService: settingsService,
		RegistryService: registryService,
	})
	projectService := projectInternal.NewProjectService(projectInternal.ProjectServiceParams{
		DB:                       db,
		SettingsService:          settingsService,
		EventService:             eventService,
		DockerService:            dockerService,
		ImageService:             imageService,
		ContainerRegistryService: registryService,
		LifecycleService: projectInternal.NewLifecycleService(projectInternal.LifecycleServiceParams{
			DB:              db,
			SettingsService: settingsService,
			EventService:    eventService,
			DockerService:   dockerService,
			ImageService:    imageService,
		}),
		Config: loadTestConfig(t),
	})

	return NewGitOpsSyncService(GitOpsSyncServiceParams{
		DB:              db,
		ProjectService:  projectService,
		DockerService:   newGitOpsTestDockerService(t, settingsService),
		EventService:    eventService,
		SettingsService: settingsService,
		Ctx:             t.Context(),
		Scheduler:       scheduler,
	}), db, projectsDir
}

func (s *gitOpsSyncTestScheduler) AddJob(_ context.Context, job types.SchedulerJob) error {
	s.added = append(s.added, job.Name())
	return nil
}

func (s *gitOpsSyncTestScheduler) RemoveJob(_ context.Context, name string) {
	s.removed = append(s.removed, name)
}

func (s *gitOpsSyncTestScheduler) HasJob(_ string) bool {
	return false
}

func TestGitOpsSyncService_CleanupOrphanedSyncsOnStartup_DeletesOnlyOrphans(t *testing.T) {
	ctx := t.Context()
	svc, db, _ := setupGitOpsSyncDirectoryTestService(t, &gitOpsSyncTestScheduler{})

	_, environmentErr := db.CreateEnvironment(t.Context(), database.CreateEnvironmentParams{
		ID:   "env-live",
		Name: "Live",
	})
	require.NoError(t, environmentErr)
	orphanSyncID := "sync-orphan"
	liveSyncID := "sync-live"
	conn, err := db.Writer.Conn(ctx)
	require.NoError(t, err)
	_, err = conn.ExecContext(ctx, "PRAGMA foreign_keys = OFF")
	require.NoError(t, err)
	require.NoError(t, database.New(conn).CreateGitOpsSync(ctx, database.CreateGitOpsSyncParams{
		ID:            orphanSyncID,
		Name:          "orphan",
		EnvironmentID: "env-missing",
		RepositoryID:  "repo-1",
		ComposePath:   "compose.yml",
		ProjectName:   "orphan",
		SyncInterval:  15,
	}))
	_, err = conn.ExecContext(ctx, "PRAGMA foreign_keys = ON")
	require.NoError(t, err)
	require.NoError(t, conn.Close())
	require.NoError(t, db.SaveGitRepository(ctx, database.SaveGitRepositoryParams{ID: "repo-1"}))
	require.NoError(t, db.CreateGitOpsSync(t.Context(), database.CreateGitOpsSyncParams{
		ID:            liveSyncID,
		Name:          "live",
		EnvironmentID: "env-live",
		RepositoryID:  "repo-1",
		ComposePath:   "compose.yml",
		ProjectName:   "live",
		SyncInterval:  15,
	}))
	require.NoError(t, db.CreateProject(t.Context(), database.CreateProjectParams{
		ID:              "project-orphan",
		Name:            "orphan",
		Path:            "/tmp/orphan",
		Status:          projectInternal.ProjectStatusStopped,
		GitOpsManagedBy: &orphanSyncID,
	}))

	require.NoError(t, svc.CleanupOrphanedSyncsOnStartup(ctx))

	_, err = db.GetGitOpsSync(ctx, orphanSyncID)
	require.ErrorIs(t, err, sql.ErrNoRows)
	_, err = db.GetGitOpsSync(ctx, liveSyncID)
	require.NoError(t, err)

	project, err := db.GetProject(t.Context(), "project-orphan")
	require.NoError(t, err)
	require.Nil(t, project.GitOpsManagedBy)
}

func TestGitOpsSyncService_RegisterAutoSyncJobsOnStartup_SkipsOrphans(t *testing.T) {
	ctx := t.Context()
	scheduler := &gitOpsSyncTestScheduler{}
	svc, db, _ := setupGitOpsSyncDirectoryTestService(t, scheduler)

	_, environmentErr := db.CreateEnvironment(t.Context(), database.CreateEnvironmentParams{
		ID:   "env-live",
		Name: "Live",
	})
	require.NoError(t, environmentErr)
	conn, err := db.Writer.Conn(ctx)
	require.NoError(t, err)
	_, err = conn.ExecContext(ctx, "PRAGMA foreign_keys = OFF")
	require.NoError(t, err)
	require.NoError(t, database.New(conn).CreateGitOpsSync(ctx, database.CreateGitOpsSyncParams{
		ID:            "sync-orphan",
		Name:          "orphan",
		EnvironmentID: "env-missing",
		RepositoryID:  "repo-1",
		ComposePath:   "compose.yml",
		ProjectName:   "orphan",
		AutoSync:      true,
		SyncInterval:  15,
	}))
	_, err = conn.ExecContext(ctx, "PRAGMA foreign_keys = ON")
	require.NoError(t, err)
	require.NoError(t, conn.Close())
	now := time.Now()
	require.NoError(t, db.SaveGitRepository(ctx, database.SaveGitRepositoryParams{ID: "repo-1"}))
	require.NoError(t, db.CreateGitOpsSync(t.Context(), database.CreateGitOpsSyncParams{
		ID:            "sync-live",
		Name:          "live",
		EnvironmentID: "env-live",
		RepositoryID:  "repo-1",
		ComposePath:   "compose.yml",
		ProjectName:   "live",
		AutoSync:      true,
		SyncInterval:  15,
		LastSyncAt:    &now,
	}))

	svc.RegisterAutoSyncJobsOnStartup(ctx)

	require.Equal(t, []string{entityjobs.GitOpsSyncJobPrefix + "sync-live"}, scheduler.added)
	require.Empty(t, scheduler.removed)
}

func TestGitOpsSyncService_DeleteSync_SucceedsWhenEnvironmentMismatched(t *testing.T) {
	ctx := t.Context()
	scheduler := &gitOpsSyncTestScheduler{}
	svc, db, _ := setupGitOpsSyncDirectoryTestService(t, scheduler)
	svc.jobs = newTestJobs(t, scheduler)

	syncRecord := &projectInternal.GitOpsSync{
		ID:            "sync-env-mismatch",
		Name:          "corrupt-sync",
		EnvironmentID: "5",
		RepositoryID:  "repo-1",
		ProjectName:   "demo-project",
		SyncInterval:  60,
	}
	require.NoError(t, db.SaveGitRepository(t.Context(), database.SaveGitRepositoryParams{ID: "repo-1"}))
	_, environmentErr := db.CreateEnvironment(t.Context(), database.CreateEnvironmentParams{ID: "5"})
	require.NoError(t, environmentErr)
	require.NoError(t, db.CreateGitOpsSync(t.Context(), database.CreateGitOpsSyncParams(syncRecord.GitOpsSync)))

	require.NoError(t, svc.DeleteSync(ctx, "0", syncRecord.ID, SyncDelete{}))

	_, err := db.GetGitOpsSync(ctx, syncRecord.ID)
	require.ErrorIs(t, err, sql.ErrNoRows)
	assert.Contains(t, scheduler.removed, entityjobs.GitOpsSyncJobPrefix+syncRecord.ID)
}

func TestGitOpsSyncService_DeleteSync_ClearsOrphanedManagedFlag(t *testing.T) {
	ctx := t.Context()
	svc, db, _ := setupGitOpsSyncDirectoryTestService(t, &gitOpsSyncTestScheduler{})
	svc.jobs = newTestJobs(t, &gitOpsSyncTestScheduler{})

	syncID := "sync-orphan-flag"
	syncRecord := &projectInternal.GitOpsSync{
		ID:            syncID,
		Name:          "demo-sync",
		EnvironmentID: "0",
		RepositoryID:  "repo-1",
		ProjectName:   "demo-project",
		SyncInterval:  60,
	}
	require.NoError(t, db.SaveGitRepository(t.Context(), database.SaveGitRepositoryParams{ID: "repo-1"}))
	_, environmentErr := db.CreateEnvironment(t.Context(), database.CreateEnvironmentParams{ID: "0"})
	require.NoError(t, environmentErr)
	require.NoError(t, db.CreateGitOpsSync(t.Context(), database.CreateGitOpsSyncParams(syncRecord.GitOpsSync)))

	managed := &database.Project{
		ID:              "proj-managed",
		Name:            "managed",
		Path:            filepath.Join(t.TempDir(), "managed"),
		GitOpsManagedBy: &syncID,
	}
	require.NoError(t, db.CreateProject(t.Context(), database.CreateProjectParams(*managed)))

	require.NoError(t, svc.DeleteSync(ctx, "0", syncID, SyncDelete{}))

	got, err := db.GetProject(t.Context(), managed.ID)
	require.NoError(t, err)
	assert.Nil(t, got.GitOpsManagedBy)
}

func TestGitOpsWorkflowDefinitions(t *testing.T) {
	harness := flowtest.New(t, nil)
	require.NoError(t, NewGitOpsSyncService(GitOpsSyncServiceParams{}).RegisterWorkflows(harness.Engine))
	flowtest.AssertDefinitions(t, harness)
}

func TestGitOpsSyncService_CleanupLeakedScratchDirsOnStartup_RemovesOrphans(t *testing.T) {
	ctx := t.Context()
	svc, _, projectsDir := setupGitOpsSyncDirectoryTestService(t, &gitOpsSyncTestScheduler{})

	mkdir := func(name string) string {
		p := filepath.Join(projectsDir, name)
		require.NoError(t, os.MkdirAll(p, 0o755))
		return p
	}
	scratch := []string{
		mkdir(".gitops-sync-stage-1219810203"),
		mkdir(".gitops-backup-456"),
		mkdir("Makerra.gitops-backup-1780656786384743013"),
	}
	realProject := mkdir("app")
	require.NoError(t, os.WriteFile(filepath.Join(realProject, "compose.yaml"), []byte("services: {}\n"), 0o644))

	require.NoError(t, svc.CleanupLeakedScratchDirsOnStartup(ctx))

	for _, p := range scratch {
		_, err := os.Stat(p)
		require.ErrorIs(t, err, os.ErrNotExist, "scratch dir should be removed: %s", p)
	}
	_, err := os.Stat(realProject)
	assert.NoError(t, err, "real project dir must be kept")
}

func TestProjectsRemoveStaleComposeFiles_RemovesStaleCustomComposeFiles(t *testing.T) {
	t.Parallel()

	projectPath := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "radarr.yaml"), []byte("services:\n  app:\n    image: nginx:alpine\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "sonarr.yaml"), []byte("services:\n  app:\n    image: nginx:alpine\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(projectPath, "values.yaml"), []byte("replicaCount: 2\nimage:\n  tag: latest\n"), 0o644))

	err := projects.RemoveStaleComposeFiles(t.Context(), projectPath, "sonarr.yaml", []string{"sonarr.yaml"})
	require.NoError(t, err)

	_, statErr := os.Stat(filepath.Join(projectPath, "radarr.yaml"))
	require.ErrorIs(t, statErr, os.ErrNotExist)

	_, statErr = os.Stat(filepath.Join(projectPath, "sonarr.yaml"))
	require.NoError(t, statErr)

	_, statErr = os.Stat(filepath.Join(projectPath, "values.yaml"))
	require.NoError(t, statErr)
}

func TestGitOpsSyncService_ReconcileDirectorySyncProjectsOnStartup_SkipsAmbiguousDuplicates(t *testing.T) {
	ctx := t.Context()
	svc, db, projectsDir := setupGitOpsSyncDirectoryTestService(t, &gitOpsSyncTestScheduler{})

	for _, dirName := range []string{"Radarr-3", "Radarr-30"} {
		projectPath := filepath.Join(projectsDir, dirName)
		require.NoError(t, os.MkdirAll(projectPath, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(projectPath, "radarr.yaml"), []byte("services:\n  app:\n    image: lscr.io/linuxserver/radarr:latest\n"), 0o644))
	}

	missingProjectID := "missing-project"
	syncRecord := &projectInternal.GitOpsSync{
		ID:            "sync-directory-ambiguous",
		Name:          "radarr-sync",
		EnvironmentID: "0",
		RepositoryID:  "repo-1",
		ComposePath:   "apps/media/radarr.yaml",
		ProjectName:   "Radarr",
		ProjectID:     &missingProjectID,
		SyncDirectory: true,
	}
	conn, err := db.Writer.Conn(ctx)
	require.NoError(t, err)
	_, err = conn.ExecContext(ctx, "PRAGMA foreign_keys = OFF")
	require.NoError(t, err)
	require.NoError(t, database.New(conn).CreateGitOpsSync(ctx, database.CreateGitOpsSyncParams(syncRecord.GitOpsSync)))
	_, err = conn.ExecContext(ctx, "PRAGMA foreign_keys = ON")
	require.NoError(t, err)
	require.NoError(t, conn.Close())

	require.NoError(t, svc.ReconcileDirectorySyncProjectsOnStartup(ctx))

	projectsCount, err := db.CountProjects(ctx, database.CountProjectsParams{})
	require.NoError(t, err)
	assert.Zero(t, projectsCount)

	storedSync, err := db.GetGitOpsSync(t.Context(), syncRecord.ID)
	require.NoError(t, err)
	require.NotNil(t, storedSync.ProjectID)
	assert.Equal(t, "missing-project", *storedSync.ProjectID)
}

func TestGitOpsSyncService_GetEffectiveSyncLimits(t *testing.T) {
	ctx := t.Context()
	t.Setenv("ARCANE_GIT_SYNC_MAX_FILES", "")
	t.Setenv("ARCANE_GIT_SYNC_MAX_TOTAL_SIZE_MB", "")
	t.Setenv("ARCANE_GIT_SYNC_MAX_BINARY_SIZE_MB", "")

	db := setupGitOpsProjectTestDB(t)
	settingsSvc, err := newGitOpsSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	svc := &GitOpsSyncService{settingsService: settingsSvc}

	t.Run("explicit agent defaults override unlimited syncs", func(t *testing.T) {
		syncRecord := &projectInternal.GitOpsSync{
			MaxSyncFiles:      0,
			MaxSyncTotalSize:  0,
			MaxSyncBinarySize: 0,
		}

		maxFiles, maxTotalSize, maxBinarySize := svc.getEffectiveSyncLimits(ctx, syncRecord.GitOpsSync)

		require.Equal(t, 0, maxFiles)
		require.Equal(t, int64(0), maxTotalSize)
		require.Equal(t, int64(0), maxBinarySize)

		require.NoError(t, settingsSvc.UpdateSettings(ctx, types.SettingsUpdate{
			"gitSyncMaxFiles":        "500",
			"gitSyncMaxTotalSizeMb":  "50",
			"gitSyncMaxBinarySizeMb": "10",
		}))
		maxFiles, maxTotalSize, maxBinarySize = svc.getEffectiveSyncLimits(ctx, syncRecord.GitOpsSync)
		require.Equal(t, 500, maxFiles)
		require.Equal(t, int64(50<<20), maxTotalSize)
		require.Equal(t, int64(10<<20), maxBinarySize)
		_, _, binary := svc.getEffectiveSyncLimits(ctx, database.GitOpsSync{Mode: types.GitOpsSyncModeBidirectional})
		require.Zero(t, binary)
	})

	t.Run("environment variables override stored sync limits", func(t *testing.T) {
		t.Setenv("ARCANE_GIT_SYNC_MAX_FILES", "10000")
		t.Setenv("ARCANE_GIT_SYNC_MAX_TOTAL_SIZE_MB", "1024")
		t.Setenv("ARCANE_GIT_SYNC_MAX_BINARY_SIZE_MB", "12")
		settingsSvcEnv, svcErr := newGitOpsSettingsServiceForTest(t, ctx, db)
		require.NoError(t, svcErr)
		svcEnv := &GitOpsSyncService{settingsService: settingsSvcEnv}

		syncRecord := &projectInternal.GitOpsSync{
			MaxSyncFiles:      500,
			MaxSyncTotalSize:  50 * 1024 * 1024,
			MaxSyncBinarySize: 10 * 1024 * 1024,
		}

		maxFiles, maxTotalSize, maxBinarySize := svcEnv.getEffectiveSyncLimits(ctx, syncRecord.GitOpsSync)

		require.Equal(t, 10000, maxFiles)
		require.Equal(t, int64(1024*1024*1024), maxTotalSize)
		require.Equal(t, int64(12*1024*1024), maxBinarySize)
	})

	t.Run("environment variable zero disables runtime caps", func(t *testing.T) {
		t.Setenv("ARCANE_GIT_SYNC_MAX_FILES", "0")
		t.Setenv("ARCANE_GIT_SYNC_MAX_TOTAL_SIZE_MB", "0")
		t.Setenv("ARCANE_GIT_SYNC_MAX_BINARY_SIZE_MB", "0")
		settingsSvcEnv, svcErr := newGitOpsSettingsServiceForTest(t, ctx, db)
		require.NoError(t, svcErr)
		svcEnv := &GitOpsSyncService{settingsService: settingsSvcEnv}

		syncRecord := &projectInternal.GitOpsSync{
			MaxSyncFiles:      75,
			MaxSyncTotalSize:  8 * 1024 * 1024,
			MaxSyncBinarySize: 2 * 1024 * 1024,
		}

		maxFiles, maxTotalSize, maxBinarySize := svcEnv.getEffectiveSyncLimits(ctx, syncRecord.GitOpsSync)

		require.Equal(t, 0, maxFiles)
		require.Equal(t, int64(0), maxTotalSize)
		require.Equal(t, int64(0), maxBinarySize)
	})
}

func setupLifecycleValidationService(t *testing.T) (*GitOpsSyncService, context.Context) {
	t.Helper()
	ctx := t.Context()
	svc, _, _ := setupGitOpsSyncDirectoryTestService(t, &gitOpsSyncTestScheduler{})
	require.NoError(t, svc.settingsService.UpdateSetting(ctx, "lifecycleEnabled", "true"))
	return svc, ctx
}

func TestValidateLifecycleConfig_RejectsWhenGloballyDisabled(t *testing.T) {
	svc, _, _ := setupGitOpsSyncDirectoryTestService(t, &gitOpsSyncTestScheduler{})
	ctx := t.Context()
	// lifecycleEnabled defaults to false; do not enable.
	err := svc.validateLifecycleConfig(ctx, nil, lifecycleConfigInput{
		scriptPath:  new("scripts/deploy.sh"),
		runnerImage: new("alpine:latest"),
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "disabled")
}

func TestValidateLifecycleConfig_RejectsTraversalScriptPath(t *testing.T) {
	svc, ctx := setupLifecycleValidationService(t)
	err := svc.validateLifecycleConfig(ctx, nil, lifecycleConfigInput{
		scriptPath:  new("../outside.sh"),
		runnerImage: new("alpine:latest"),
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "escape")
}

func (s *gitOpsSyncTestScheduler) Submit(_ context.Context, request types.SchedulerRequest) (types.SchedulerRun, error) {
	return types.SchedulerRun{ID: request.RunID, JobID: request.JobID, EnvironmentID: request.EnvironmentID, Status: types.RunStatusQueued}, nil
}

func setupGitOpsBackupTestService(t *testing.T) *backupTestEnv {
	t.Helper()

	ctx := t.Context()
	db := setupGitOpsProjectTestDB(t)

	settingsService, err := newGitOpsSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	projectsDir := t.TempDir()
	require.NoError(t, settingsService.UpdateSetting(ctx, "projectsDirectory", projectsDir))

	eventService := eventInternal.NewEventService(db, loadTestConfig(t), nil)
	dockerService := newGitOpsTestDockerService(t, settingsService)
	registryService := registryInternal.NewContainerRegistryService(registryInternal.ContainerRegistryServiceParams{
		DB: db,
	})
	imageService := imageInternal.NewImageService(imageInternal.ImageServiceParams{
		DB:              db,
		DockerService:   dockerService,
		EventService:    eventService,
		SettingsService: settingsService,
		RegistryService: registryService,
	})
	repoService := gitrepoInternal.NewGitRepositoryService(gitrepoInternal.GitRepositoryServiceParams{
		DB:                    db,
		WorkDir:               t.TempDir(),
		EventService:          eventService,
		SettingsService:       settingsService,
		CheckRemoteReferences: func(context.Context, string) error { return nil },
	})
	buildService, err := buildInternal.NewBuildService(buildInternal.BuildServiceParams{
		DB:              db,
		LocalSettings:   settingsService,
		DockerService:   dockerService,
		RegistryService: registryService,
		GitRepository:   repoService,
		EventService:    eventService,
	})
	require.NoError(t, err)
	projectService := projectInternal.NewProjectService(projectInternal.ProjectServiceParams{
		DB:                       db,
		SettingsService:          settingsService,
		EventService:             eventService,
		DockerService:            dockerService,
		ImageService:             imageService,
		ContainerRegistryService: registryService,
		BuildService:             buildService,
		LifecycleService: projectInternal.NewLifecycleService(projectInternal.LifecycleServiceParams{
			DB:              db,
			SettingsService: settingsService,
			EventService:    eventService,
			DockerService:   dockerService,
			ImageService:    imageService,
		}),
		Config: loadTestConfig(t),
	})

	service := NewGitOpsSyncService(GitOpsSyncServiceParams{
		DB:              db,
		RepoService:     repoService,
		ProjectService:  projectService,
		DockerService:   dockerService,
		EventService:    eventService,
		SettingsService: settingsService,
		Ctx:             ctx,
		Scheduler:       &gitOpsSyncTestScheduler{},
	})

	_, environmentErr := db.CreateEnvironment(t.Context(), database.CreateEnvironmentParams{ID: "0"})
	require.NoError(t, environmentErr)
	require.NoError(t, db.SaveGitRepository(ctx, database.SaveGitRepositoryParams{
		ID:       "repo-backup",
		Name:     "backup-remote",
		URL:      "https://git.example.com/backup.git",
		AuthType: "none",
		Enabled:  true,
	}))

	projectPath := filepath.Join(projectsDir, "demo-project")
	require.NoError(t, os.MkdirAll(projectPath, 0o755))
	writeBackupProjectFile(t, projectPath, "compose.yaml", "services:\n  app:\n    image: nginx:1.27-alpine\n")

	project := &database.Project{
		ID:      "proj-backup",
		Name:    "demo-project",
		DirName: new("demo-project"),
		Path:    projectPath,
		Status:  projectInternal.ProjectStatusStopped,
	}
	require.NoError(t, db.CreateProject(t.Context(), database.CreateProjectParams(*project)))

	return &backupTestEnv{
		service:     service,
		db:          db,
		projectsDir: projectsDir,
		projectPath: projectPath,
		project:     project,
	}
}

func writeBackupProjectFile(t *testing.T, root, relative, content string) {
	t.Helper()
	target := filepath.Join(root, filepath.FromSlash(relative))
	require.NoError(t, os.MkdirAll(filepath.Dir(target), 0o755))
	require.NoError(t, os.WriteFile(target, []byte(content), 0o644))
}

func (e *backupTestEnv) reload(t *testing.T, id string) *projectInternal.GitOpsSync {
	t.Helper()
	row, err := e.db.GetGitOpsSync(t.Context(), id)
	require.NoError(t, err)
	return &projectInternal.GitOpsSync{GitOpsSync: row}
}

func TestGitOpsBackup_CreateValidation(t *testing.T) {
	tests := []struct {
		wantErr error
		mutate  func(t *testing.T, env *backupTestEnv)
		name    string
		request types.GitOpsSync
	}{
		{
			name: "project deployed from git",
			mutate: func(t *testing.T, env *backupTestEnv) {
				t.Helper()
				_, err := env.db.LinkProjectToGitOps(t.Context(), database.LinkProjectToGitOpsParams{SyncID: new("sync-deploy"), ID: env.project.ID})
				require.NoError(t, err)
			},
			wantErr: common.ErrConflict,
		},
		{
			name: "second backup for the same project",
			mutate: func(t *testing.T, env *backupTestEnv) {
				t.Helper()
				require.NoError(t, env.db.CreateGitOpsSync(t.Context(), database.CreateGitOpsSyncParams{
					ID:              "sync-backup",
					EnvironmentID:   "0",
					RepositoryID:    "repo-backup",
					Branch:          "main",
					Mode:            types.GitOpsSyncModeBackup,
					ProjectID:       &env.project.ID,
					BackupDirectory: "backups/demo",
				}))
			},
			request: types.GitOpsSync{Name: "second", BackupDirectory: "backups/other"},
			wantErr: common.ErrConflict,
		},
		{
			name: "overlapping destination on the same branch",
			mutate: func(t *testing.T, env *backupTestEnv) {
				t.Helper()
				other := &database.Project{
					ID:      "proj-other",
					Name:    "other-project",
					DirName: new("other-project"),
					Path:    filepath.Join(env.projectsDir, "other-project"),
					Status:  projectInternal.ProjectStatusStopped,
				}
				writeBackupProjectFile(t, other.Path, "compose.yaml", "services: {}\n")
				require.NoError(t, env.db.CreateProject(t.Context(), database.CreateProjectParams(*other)))
				require.NoError(t, env.db.CreateGitOpsSync(t.Context(), database.CreateGitOpsSyncParams{
					ID:              "sync-backup",
					EnvironmentID:   "0",
					RepositoryID:    "repo-backup",
					Branch:          "main",
					Mode:            types.GitOpsSyncModeBackup,
					ProjectID:       &env.project.ID,
					BackupDirectory: "backups/demo",
				}))
				env.project = other
			},
			request: types.GitOpsSync{Name: "nested", BackupDirectory: "backups/demo/nested"},
			wantErr: common.ErrConflict,
		},
		{
			name:    "bidirectional selected env file",
			request: types.GitOpsSync{Mode: types.GitOpsSyncModeBidirectional, BackupPaths: []string{"compose.yaml", ".env"}},
			wantErr: common.ErrValidation,
		},
		{
			name: "bidirectional selected env override file",
			mutate: func(t *testing.T, env *backupTestEnv) {
				t.Helper()
				writeBackupProjectFile(t, env.projectPath, projects.OverrideEnvFileName, "TOKEN=override\n")
			},
			request: types.GitOpsSync{Mode: types.GitOpsSyncModeBidirectional, BackupPaths: []string{"compose.yaml", projects.OverrideEnvFileName}},
			wantErr: common.ErrValidation,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			env := setupGitOpsBackupTestService(t)
			writeBackupProjectFile(t, env.projectPath, "config/app.conf", "key = value\n")
			writeBackupProjectFile(t, env.projectPath, ".env", "TOKEN=secret\n")
			if test.mutate != nil {
				test.mutate(t, env)
			}
			request := test.request
			request.Mode = cmp.Or(request.Mode, types.GitOpsSyncModeBackup)
			request.Name = cmp.Or(request.Name, "demo-backup")
			request.RepositoryID = "repo-backup"
			request.Branch = "main"
			request.ProjectID = &env.project.ID
			request.BackupDirectory = cmp.Or(request.BackupDirectory, "backups/demo")

			_, err := env.service.CreateSync(t.Context(), "0", SyncUpdate{
				Request: request,
				Actor:   types.SystemUser,
			})
			require.Error(t, err)
			assert.ErrorIs(t, err, test.wantErr)
		})
	}
}

func TestGitOpsBackup_RepositoryRootDestination(t *testing.T) {
	ctx := t.Context()
	env, _, existing := setupDiscoverTest(t, map[string]string{
		"docker-compose.yml": "services:\n  app:\n    build: .\n",
		"Dockerfile":         "FROM scratch\n",
		"src/main.go":        "package main\n",
	})
	empty, err := goGit.Init(memory.NewStorage(), goGit.WithDefaultBranch("refs/heads/main"))
	require.NoError(t, err)
	gitServer := backend.New(transport.MapLoader{"existing.git": existing.Storer, "empty.git": empty.Storer})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.SetBasicAuth("test", "test") // The test server only accepts pushes with credentials.
		gitServer.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	for _, name := range []string{"existing", "empty"} {
		require.NoError(t, env.db.SaveGitRepository(ctx, database.SaveGitRepositoryParams{ID: name, Name: name, URL: server.URL + "/" + name + ".git", AuthType: "none", Enabled: true}))
	}
	create := func(request types.GitOpsSync) (*projectInternal.GitOpsSync, error) {
		request.Branch = "main"
		return env.service.CreateSync(ctx, "0", SyncUpdate{Request: request, Actor: types.SystemUser})
	}
	remoteFile := func(repo *goGit.Repository, name string) string {
		head, headErr := repo.Reference("refs/heads/main", true)
		require.NoError(t, headErr)
		commit, commitErr := repo.CommitObject(head.Hash())
		require.NoError(t, commitErr)
		file, fileErr := commit.File(name)
		require.NoError(t, fileErr)
		content, contentErr := file.Contents()
		require.NoError(t, contentErr)
		return content
	}

	pulled, err := create(types.GitOpsSync{
		Name: "root-app", Mode: types.GitOpsSyncModeBidirectional, RepositoryID: "existing", BackupDirectory: ".", ComposePath: "docker-compose.yml", SyncDirectory: true,
	})
	require.NoError(t, err)
	require.Equal(t, "success", kit.FromPtr(pulled.LastSyncStatus), kit.FromPtr(pulled.LastSyncError))
	project, err := env.db.GetProject(ctx, kit.FromPtr(pulled.ProjectID))
	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(project.Path, "Dockerfile"))
	assert.FileExists(t, filepath.Join(project.Path, "src", "main.go"))

	resync := func() {
		_, syncErr := env.service.PerformSync(ctx, SyncRequest{EnvironmentID: "0", SyncID: pulled.ID, Actor: types.SystemUser})
		require.NoError(t, syncErr)
	}
	resync() // A new project records the files to compare against on its second sync.
	writeBackupProjectFile(t, project.Path, "docker-compose.yml", "services:\n  web:\n    build: .\n")
	resync()
	assert.Contains(t, remoteFile(existing, "docker-compose.yml"), "web:")
	assert.Equal(t, "package main\n", remoteFile(existing, "src/main.go"))

	_, err = create(types.GitOpsSync{Name: "nested", Mode: types.GitOpsSyncModeBidirectional, RepositoryID: "existing", BackupDirectory: "apps/nested"})
	require.ErrorIs(t, err, common.ErrConflict)

	// The checkout of an empty repository holds only .git, which must not count as files of someone else.
	pushed, err := create(types.GitOpsSync{Name: "push", Mode: types.GitOpsSyncModeBackup, RepositoryID: "empty", BackupDirectory: "/", ProjectID: &env.project.ID})
	require.NoError(t, err)
	require.Equal(t, "success", kit.FromPtr(pushed.LastSyncStatus), kit.FromPtr(pushed.LastSyncError))
	assert.Equal(t, ".", pushed.BackupDirectory)
	assert.Contains(t, remoteFile(empty, "compose.yaml"), "nginx")
}

func TestGitOpsBackup_ReconcileInterruptedBackupsOnStartup(t *testing.T) {
	env := setupGitOpsBackupTestService(t)
	syncRecord := &projectInternal.GitOpsSync{
		ID:             "sync-backup",
		EnvironmentID:  "0",
		RepositoryID:   "repo-backup",
		Mode:           types.GitOpsSyncModeBackup,
		ProjectID:      &env.project.ID,
		LastSyncStatus: new(backup.BackupStatusRunning),
	}
	require.NoError(t, env.db.CreateGitOpsSync(t.Context(), database.CreateGitOpsSyncParams(syncRecord.GitOpsSync)))

	require.NoError(t, env.service.ReconcileInterruptedBackupsOnStartup(t.Context()))

	stored := env.reload(t, syncRecord.ID)
	require.NotNil(t, stored.LastSyncStatus)
	assert.Equal(t, "failed", *stored.LastSyncStatus)
	assert.True(t, stored.BackupPending)
	assert.NotNil(t, stored.BackupPendingSince)
	assert.Equal(t, types.GitOpsBackupStateFailed, stored.BackupState())
}

func TestGitOpsDeploy_ComposeOverrideAndEnvValidation(t *testing.T) {
	tests := []struct {
		name    string
		field   string
		request types.GitOpsSync
	}{
		{
			name:    "override path escaping the repository",
			field:   "composeOverridePath",
			request: types.GitOpsSync{ComposeOverridePath: "../outside.yml"},
		},
		{
			name:    "malformed env content",
			field:   "envContent",
			request: types.GitOpsSync{EnvContent: new("BROKEN='unterminated\n")},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := setupGitOpsBackupTestService(t)
			submitted := map[string]bool{
				"composeOverridePath": tt.request.ComposeOverridePath != "",
				"envContent":          tt.request.EnvContent != nil,
			}
			_, err := env.service.CreateSync(t.Context(), "0", SyncUpdate{
				Request: types.GitOpsSync{
					Name:                "invalid",
					RepositoryID:        "repo-backup",
					Branch:              "main",
					Mode:                tt.request.Mode,
					ComposePath:         "apps/demo/compose.yaml",
					ComposeOverridePath: tt.request.ComposeOverridePath,
					EnvContent:          tt.request.EnvContent,
					SyncDirectory:       tt.request.SyncDirectory,
					ProjectID:           &env.project.ID,
					BackupDirectory:     kit.Ternary(tt.request.Mode == types.GitOpsSyncModeBackup, "backups/demo", ""),
				},
				Submitted: submitted,
				Actor:     types.Actor{ID: "user-1", Username: "tester"},
			})
			require.ErrorIs(t, err, common.ErrValidation)
			var fieldErr *types.FieldError
			require.ErrorAs(t, err, &fieldErr)
			assert.Equal(t, tt.field, fieldErr.Field)
		})
	}
}

func gitopsScopeContext(t *testing.T, target string, bodies map[string]any) context.Context {
	t.Helper()
	return httpx.WithEnvironmentScope(t.Context(), &httpx.EnvironmentScope{
		IDs:     []string{"a", "b", "c"},
		Request: httptest.NewRequest(http.MethodGet, target, http.NoBody),
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, ok := bodies[strings.Split(strings.TrimPrefix(r.URL.Path, "/api/agents/"), "/")[0]]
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
	})
}

func TestAggregateSyncsSumsCounts(t *testing.T) {
	ctx := gitopsScopeContext(t, "/api/agents/a,b,c/gitops/syncs", map[string]any{
		"a": types.PaginatedWithCounts[types.GitOpsSync, types.GitOpsSyncCounts]{
			Success: true,
			Data:    []types.GitOpsSync{{ID: "s1", Name: "web"}},
			Counts: types.GitOpsSyncCounts{
				TotalSyncs:  1,
				ActiveSyncs: 1,
				DeploySyncs: 1,
			},
		},
		"b": types.PaginatedWithCounts[types.GitOpsSync, types.GitOpsSyncCounts]{
			Success: true,
			Data:    []types.GitOpsSync{{ID: "s2", Name: "api"}},
			Counts: types.GitOpsSyncCounts{
				TotalSyncs:         3,
				SuccessfulSyncs:    1,
				BackupSyncs:        1,
				BidirectionalSyncs: 2,
			},
		},
	})

	body, err := (&GitOpsSyncService{}).AggregateSyncs(ctx, pagination.QueryParams{
		Sort:  "name",
		Order: pagination.SortAsc,
		Limit: 20,
	})
	require.NoError(t, err)

	require.Equal(t, types.GitOpsSyncCounts{
		TotalSyncs:         4,
		ActiveSyncs:        1,
		SuccessfulSyncs:    1,
		DeploySyncs:        1,
		BackupSyncs:        1,
		BidirectionalSyncs: 2,
	}, body.Counts)
	require.Len(t, body.Data, 2)
	require.Equal(t, "api", body.Data[0].Name)
	require.Equal(t, types.EnvironmentRef{ID: "b", Name: "Env b"}, body.Data[0].Environment())
	require.Len(t, body.FailedEnvironments, 1)
}

func setupGitOpsDeleteSwarmStackTest(t *testing.T) (*GitOpsSyncService, *database.DB, *[]string) {
	t.Helper()
	t.Setenv("ARCANE_SWARM_STACK_SOURCES_DIRECTORY", t.TempDir())
	svc, db, _ := setupGitOpsSyncDirectoryTestService(t, &gitOpsSyncTestScheduler{})
	svc.jobs = newTestJobs(t, &gitOpsSyncTestScheduler{})

	var mu sync.Mutex
	var removed []string
	dockerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		path := strings.TrimPrefix(r.URL.Path, "/v1.41")
		switch {
		case r.Method == http.MethodGet && path == "/info":
			_, _ = w.Write([]byte(`{"Swarm":{"LocalNodeState":"active","ControlAvailable":true}}`))
		case r.Method == http.MethodGet && path == "/services":
			_, _ = w.Write([]byte(`[{"ID":"svc-1","Spec":{"Name":"demo-stack_web"}}]`))
		case r.Method == http.MethodDelete:
			mu.Lock()
			removed = append(removed, path)
			mu.Unlock()
		case r.Method == http.MethodGet && (path == "/tasks" || path == "/networks" || path == "/configs" || path == "/secrets"):
			_, _ = w.Write([]byte(`[]`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(dockerServer.Close)

	cli, err := mobyClient.New(mobyClient.WithHost(dockerServer.URL), mobyClient.WithAPIVersion("1.41"), mobyClient.WithHTTPClient(dockerServer.Client()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = cli.Close() })

	settingsService, err := newGitOpsSettingsServiceForTest(t, t.Context(), db)
	require.NoError(t, err)
	svc.swarmService = swarmInternal.NewSwarmService(swarmInternal.SwarmServiceParams{
		DockerService:   dockerInternal.NewDockerClientService(t.Context(), db, settingsService, dockerInternal.ClientServiceOptions{}).WithClient(cli),
		SettingsService: settingsService,
	})

	require.NoError(t, db.SaveGitRepository(t.Context(), database.SaveGitRepositoryParams{ID: "repo-1"}))
	_, environmentErr := db.CreateEnvironment(t.Context(), database.CreateEnvironmentParams{ID: "0"})
	require.NoError(t, environmentErr)
	require.NoError(t, db.CreateGitOpsSync(t.Context(), database.CreateGitOpsSyncParams{
		ID:            "sync-swarm-stack",
		Name:          "demo-sync",
		EnvironmentID: "0",
		RepositoryID:  "repo-1",
		ComposePath:   "stack.yaml",
		ProjectName:   "demo-stack",
		TargetType:    "swarm_stack",
		SyncInterval:  60,
	}))

	return svc, db, &removed
}

func TestGitOpsSyncService_DeleteSync_KeepsSwarmStackByDefault(t *testing.T) {
	svc, _, removed := setupGitOpsDeleteSwarmStackTest(t)

	require.NoError(t, svc.DeleteSync(t.Context(), "0", "sync-swarm-stack", SyncDelete{}))

	assert.Empty(t, *removed)
}
