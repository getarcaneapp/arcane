package gitops

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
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
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	buildInternal "getarcane.dev/arcane/v3/internal/build"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	"getarcane.dev/arcane/v3/internal/gitops/children/backup"
	gitrepoInternal "getarcane.dev/arcane/v3/internal/gitrepo"
	imageInternal "getarcane.dev/arcane/v3/internal/image"
	imageupdateInternal "getarcane.dev/arcane/v3/internal/imageupdate"
	projectInternal "getarcane.dev/arcane/v3/internal/project"
	registryInternal "getarcane.dev/arcane/v3/internal/registry"
	"getarcane.dev/arcane/v3/internal/scheduler/entityjobs"
	"getarcane.dev/arcane/v3/internal/scheduler/flow/flowtest"
	"getarcane.dev/arcane/v3/internal/scheduler/jobcontext"
	"getarcane.dev/arcane/v3/internal/scheduler/runs"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	swarmInternal "getarcane.dev/arcane/v3/internal/swarm"
	"getarcane.dev/arcane/v3/pkg/activity"
	francistest "getarcane.dev/arcane/v3/pkg/francis/testing"
	"getarcane.dev/arcane/v3/pkg/gitutil"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/types/v3"
)

type (
	gitOpsSyncTestScheduler struct {
		submitted []types.SchedulerRequest
		added     []string
		removed   []string
		jobs      []types.SchedulerJob
	}

	backupTestEnv struct {
		service     *GitOpsSyncService
		db          *database.DB
		scheduler   *gitOpsBackupTestScheduler
		project     *projectInternal.Project
		remote      *git.Client
		projectsDir string
		projectPath string
		repoURL     string
	}

	gitOpsBackupTestScheduler struct {
		jobs      map[string]types.SchedulerJob
		submitted []types.SchedulerRequest
		mu        sync.Mutex
	}
)

func newGitOpsTestDockerService(t *testing.T, settingsService *settingsInternal.SettingsService) *dockerInternal.DockerClientService {
	t.Helper()
	cli, err := mobyClient.New(mobyClient.WithHost("tcp://127.0.0.1:1"), mobyClient.WithAPIVersion("1.41"))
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
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&projectInternal.Project{}, &settingsInternal.SettingVariable{}, &imageupdateInternal.ImageUpdateRecord{}, &eventInternal.Event{}))
	return &database.DB{DB: db}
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

func newGitOpsAdmissionGateForTest(t testing.TB) *runs.Admission {
	t.Helper()
	runtime := francistest.New(t)
	gate := runs.NewAdmission(runtime.Service(), t.Name())
	require.NoError(t, gate.Register(runtime))
	francistest.Start(t, runtime)
	return gate
}

func setupGitOpsSyncDirectoryTestService(t *testing.T, scheduler types.DynamicScheduler, gate *runs.Admission) (*GitOpsSyncService, *database.DB, string) {
	t.Helper()

	ctx := t.Context()
	db := setupGitOpsProjectTestDB(t)
	require.NoError(t, db.AutoMigrate(&projectInternal.GitOpsSync{}))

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
		Admission:       gate,
	}), db, projectsDir
}

func TestGitOpsSyncService_OverlappingSyncWaitsThenRuns(t *testing.T) {
	gate := newGitOpsAdmissionGateForTest(t)
	lease, admitted, err := gate.TryAcquire(t.Context(), types.SchedulerAdmissionKey{Scope: gitOpsSyncAdmissionScope, ID: "sync-id"})
	require.NoError(t, err)
	require.True(t, admitted)

	service, _, _ := setupGitOpsSyncDirectoryTestService(t, &gitOpsSyncTestScheduler{}, gate)
	done := make(chan error, 1)
	go func() {
		_, syncErr := service.PerformSync(t.Context(), SyncRequest{EnvironmentID: "0", SyncID: "sync-id"})
		done <- syncErr
	}()
	select {
	case syncErr := <-done:
		require.FailNowf(t, "sync ran while another sync held admission", "%v", syncErr)
	case <-time.After(400 * time.Millisecond):
	}

	lease.Release(t.Context())
	select {
	case syncErr := <-done:
		require.Error(t, syncErr)
		require.NotContains(t, syncErr.Error(), "failed to admit GitOps sync")
	case <-time.After(5 * time.Second):
		require.FailNow(t, "sync did not run after admission was released")
	}
}

func (s *gitOpsSyncTestScheduler) AddJob(_ context.Context, job types.SchedulerJob) error {
	s.added = append(s.added, job.Name())
	s.jobs = append(s.jobs, job)
	return nil
}

func (s *gitOpsSyncTestScheduler) RemoveJob(_ context.Context, name string) {
	s.removed = append(s.removed, name)
}

func (s *gitOpsSyncTestScheduler) HasJob(_ string) bool {
	return false
}

func newGitOpsRemote(t *testing.T) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir()) // Ignore local commit signing preferences.
	repo, err := goGit.Init(memory.NewStorage(), goGit.WithDefaultBranch("refs/heads/main"))
	require.NoError(t, err)
	handler := backend.New(transport.MapLoader{"repo.git": repo.Storer})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Allow the anonymous GitOps fixture to push to the test backend.
		r.SetBasicAuth("test", "test")
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return server.URL + "/repo.git"
}

func setupGitOpsSyncRemoteTestService(t *testing.T, files map[string]string) (*GitOpsSyncService, *database.DB, string, *gitOpsSyncTestScheduler) {
	t.Helper()

	ctx := t.Context()
	db := setupGitOpsProjectTestDB(t)
	require.NoError(t, db.AutoMigrate(&projectInternal.GitOpsSync{}, &gitrepoInternal.GitRepository{}, &projectInternal.ProjectTag{}))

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

	testScheduler := &gitOpsSyncTestScheduler{}
	service := NewGitOpsSyncService(GitOpsSyncServiceParams{
		DB:              db,
		RepoService:     repoService,
		ProjectService:  projectService,
		DockerService:   newGitOpsTestDockerService(t, settingsService),
		EventService:    eventService,
		SettingsService: settingsService,
		Ctx:             ctx,
		Scheduler:       testScheduler,
		Admission:       newGitOpsAdmissionGateForTest(t),
	})

	repoURL := newGitOpsRemote(t)
	require.NoError(t, db.Create(&gitrepoInternal.GitRepository{ID: "repo-1", Name: "sync-remote", URL: repoURL, AuthType: "none", Enabled: true}).Error)
	pushRemoteCommit(t, git.NewClient(t.TempDir()), repoURL, "seed", files)

	return service, db, projectsDir, testScheduler
}

func TestGitOpsSyncService_GetOrCreateProject_RefusesDuplicateOnNameCollision(t *testing.T) {
	ctx := t.Context()
	svc, db, projectsDir, _ := setupGitOpsSyncRemoteTestService(t, map[string]string{"docker-compose.yaml": "services:\n  app:\n    image: nginx:alpine\n"})
	require.NoError(t, os.MkdirAll(filepath.Join(projectsDir, "Dozzle"), 0o755))

	syncRecord := &projectInternal.GitOpsSync{
		ID:            "sync-single-dup",
		Name:          "Dozzle",
		EnvironmentID: "0",
		RepositoryID:  "repo-1",
		Branch:        "main",
		ComposePath:   "docker-compose.yaml",
		ProjectName:   "Dozzle",
		AutoSync:      true,
		SyncInterval:  60,
	}
	require.NoError(t, db.Create(syncRecord).Error)

	_, err := svc.PerformSync(ctx, SyncRequest{
		EnvironmentID: "0",
		SyncID:        syncRecord.ID,
		Actor:         types.Actor{},
	})
	require.ErrorIs(t, err, common.ErrGitOpsSyncProjectBindingBroken)

	_, statErr := os.Stat(filepath.Join(projectsDir, "Dozzle-1"))
	require.ErrorIs(t, statErr, os.ErrNotExist, "must not mint a -N duplicate")

	var got projectInternal.GitOpsSync
	require.NoError(t, db.Where("id = ?", syncRecord.ID).First(&got).Error)
	assert.False(t, got.AutoSync, "auto-sync should be disabled on broken binding")
}

func TestGitOpsSyncService_AlwaysRedeploysUnchangedProjectOnExplicitSync(t *testing.T) {
	ctx := t.Context()
	svc, db, _, scheduler := setupGitOpsSyncRemoteTestService(t, map[string]string{"compose.yaml": "services:\n  app:\n    image: nginx:prod\n"})
	record, err := svc.CreateSync(ctx, "0", SyncUpdate{Request: types.GitOpsSync{
		Name:           "demo",
		RepositoryID:   "repo-1",
		Branch:         "main",
		ComposePath:    "compose.yaml",
		AutoSync:       true,
		RedeployPolicy: types.GitOpsRedeployPolicyNever,
	}})
	require.NoError(t, err)
	require.Equal(t, "success", kit.FromPtr(record.LastSyncStatus))
	require.NotNil(t, record.Drift)
	require.NotNil(t, record.Project)
	require.NotEmpty(t, record.ManagedHashes)
	changes, known := managedFileChanges(ctx, record.Project.Path, record.ManagedHashes)
	require.True(t, known)
	require.Empty(t, changes)
	require.Equal(t, "in_sync", record.Drift.Status)
	var reports []types.NotificationDispatchDeployment
	svc.projectService.Deployments.Subscribe(func(report types.NotificationDispatchDeployment) { reports = append(reports, report) })
	compose, err := svc.projectService.ResolveProjectComposeFile(ctx, record.Project)
	require.NoError(t, err)
	local := []byte("services:\n  app:\n    image: nginx:local\n")
	require.NoError(t, os.WriteFile(compose, local, 0o600))
	require.NoError(t, db.Model(record).Updates(map[string]any{
		"redeploy_policy":       types.GitOpsRedeployPolicyAlways,
		"pull_image_after_sync": true,
	}).Error)

	require.Len(t, scheduler.jobs, 1)
	scheduled := jobcontext.WithExecution(ctx, types.SchedulerRun{Trigger: "scheduled"}, nil)
	outcome, err := scheduler.jobs[0].Run(scheduled)
	require.NoError(t, err)
	require.Equal(t, types.RunStatusSkipped, outcome.Status)
	require.Contains(t, outcome.Message, "is unchanged")
	status, err := svc.GetSyncStatus(ctx, GetSyncStatusInput{EnvironmentID: "0", SyncID: record.ID})
	require.NoError(t, err)
	require.NotNil(t, status.Drift)
	assert.Equal(t, "configuration", status.Drift.Status)
	assert.Equal(t, []string{"Modified: " + filepath.Base(compose)}, status.Drift.Configuration)
	pushRemoteCommit(t, svc.repoService.Client, record.Repository.URL, "other project", map[string]string{"other/compose.yaml": "services: {}\n"})
	filtered, err := svc.PerformSync(ctx, SyncRequest{EnvironmentID: "0", SyncID: record.ID, Actor: types.SystemUser, ChangedFilesOnly: true})
	require.NoError(t, err)
	assert.Equal(t, "No managed files changed", filtered.Message)
	got, err := os.ReadFile(compose)
	require.NoError(t, err)
	assert.Equal(t, local, got)
	assert.Empty(t, reports)

	// Manual and webhook syncs share this path. The test Docker endpoint rejects the redeploy.
	_, err = svc.PerformSync(ctx, SyncRequest{EnvironmentID: "0", SyncID: record.ID, Actor: types.SystemUser})
	require.ErrorIs(t, err, common.ErrRedeployAfterSyncFailed)
	require.Len(t, reports, 1)
	assert.Equal(t, "Git Sync", reports[0].Source)
	assert.NotEmpty(t, reports[0].Failure)
	stored, err := svc.GetSyncByID(ctx, "0", record.ID)
	require.NoError(t, err)
	require.NotNil(t, reports[0].Revision)
	assert.Equal(t, kit.FromPtr(record.LastSyncCommit), reports[0].Revision.PreviousCommit)
	assert.Equal(t, kit.FromPtr(stored.LastSyncCommit), reports[0].Revision.Commit)
	assert.Equal(t, "other project", reports[0].Revision.Message)
	assert.True(t, stored.PendingRedeploy)
}

func TestGitOpsSyncService_DisabledRepositoryBlocksSyncs(t *testing.T) {
	ctx := t.Context()
	svc, db, projectsDir, testScheduler := setupGitOpsSyncRemoteTestService(t, map[string]string{"compose.yaml": "services:\n  app:\n    image: nginx:alpine\n"})
	require.NoError(t, db.Model(&gitrepoInternal.GitRepository{}).Where("id = ?", "repo-1").Update("enabled", false).Error)

	_, err := svc.CreateSync(ctx, "0", SyncUpdate{Request: types.GitOpsSync{Name: "blocked", RepositoryID: "repo-1", Branch: "main", ComposePath: "compose.yaml"}})
	require.ErrorIs(t, err, errRepositoryDisabled)

	syncRecord := &projectInternal.GitOpsSync{
		ID:            "sync-disabled-repo",
		Name:          "existing",
		EnvironmentID: "0",
		RepositoryID:  "repo-1",
		Branch:        "main",
		ComposePath:   "compose.yaml",
		ProjectName:   "existing",
		AutoSync:      true,
		SyncInterval:  1,
	}
	require.NoError(t, db.Create(syncRecord).Error)
	_, err = svc.PerformSync(ctx, SyncRequest{EnvironmentID: "0", SyncID: syncRecord.ID})
	require.ErrorIs(t, err, common.ErrBadRequest)

	_, statErr := os.Stat(filepath.Join(projectsDir, "existing"))
	require.ErrorIs(t, statErr, os.ErrNotExist, "a disabled repository must not be pulled")

	// A scheduled run skips before polling the remote or marking the sync as running.
	svc.registerSyncJob(ctx, syncRecord.ID, "0", syncRecord.SyncInterval)
	require.Len(t, testScheduler.jobs, 1)
	outcome, err := testScheduler.jobs[0].Run(ctx)
	require.NoError(t, err)
	assert.Equal(t, types.RunStatusSkipped, outcome.Status)
	assert.Equal(t, "repository is disabled", outcome.Message)
	assert.Empty(t, outcome.Targets)
}

func TestGitOpsSyncService_SyncProjectDirectory_FailsWhenBoundProjectMissing(t *testing.T) {
	ctx := t.Context()
	svc, db, projectsDir, testScheduler := setupGitOpsSyncRemoteTestService(t, map[string]string{"apps/demo/docker-compose.yaml": "services:\n  app:\n    image: nginx:alpine\n"})

	missingProjectID := "missing-project"
	syncRecord := &projectInternal.GitOpsSync{
		ID:            "sync-directory-missing-bound-project",
		Name:          "demo-sync",
		EnvironmentID: "0",
		RepositoryID:  "repo-1",
		Branch:        "main",
		ComposePath:   "apps/demo/docker-compose.yaml",
		ProjectName:   "demo-project",
		ProjectID:     &missingProjectID,
		SyncDirectory: true,
		AutoSync:      true,
	}
	require.NoError(t, db.Create(syncRecord).Error)

	result, err := svc.PerformSync(ctx, SyncRequest{
		EnvironmentID: "0",
		SyncID:        syncRecord.ID,
		Actor:         types.Actor{},
	})
	require.Error(t, err)
	require.ErrorIs(t, err, common.ErrGitOpsSyncProjectBindingBroken)
	require.NotNil(t, result)
	assert.False(t, result.Success)
	assert.Equal(t, "GitOps project binding broken", result.Message)

	var projectCount int64
	require.NoError(t, db.Model(&projectInternal.Project{}).Count(&projectCount).Error)
	assert.Zero(t, projectCount)

	_, statErr := os.Stat(filepath.Join(projectsDir, "demo-project"))
	require.ErrorIs(t, statErr, os.ErrNotExist)

	var storedSync projectInternal.GitOpsSync
	require.NoError(t, db.First(&storedSync, "id = ?", syncRecord.ID).Error)
	assert.False(t, storedSync.AutoSync)
	require.NotNil(t, storedSync.LastSyncStatus)
	assert.Equal(t, "failed", *storedSync.LastSyncStatus)
	require.NotNil(t, storedSync.LastSyncError)
	assert.Contains(t, *storedSync.LastSyncError, "project binding")
	assert.Contains(t, testScheduler.removed, entityjobs.GitOpsSyncJobPrefix+syncRecord.ID)
}

func TestGitOpsSyncService_SyncProjectDirectory_DisablesAutoSyncWhenBoundProjectRecoveryAmbiguous(t *testing.T) {
	ctx := t.Context()
	svc, db, projectsDir, testScheduler := setupGitOpsSyncRemoteTestService(t, map[string]string{"apps/media/radarr.yaml": "services:\n  app:\n    image: lscr.io/linuxserver/radarr:latest\n"})

	for _, dirName := range []string{"Radarr-3", "Radarr-30"} {
		projectPath := filepath.Join(projectsDir, dirName)
		require.NoError(t, os.MkdirAll(projectPath, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(projectPath, "radarr.yaml"), []byte("services:\n  app:\n    image: lscr.io/linuxserver/radarr:latest\n"), 0o644))
	}

	missingProjectID := "missing-project"
	syncRecord := &projectInternal.GitOpsSync{
		ID:            "sync-directory-ambiguous-bound-project",
		Name:          "radarr-sync",
		EnvironmentID: "0",
		RepositoryID:  "repo-1",
		Branch:        "main",
		ComposePath:   "apps/media/radarr.yaml",
		ProjectName:   "Radarr",
		ProjectID:     &missingProjectID,
		SyncDirectory: true,
		AutoSync:      true,
	}
	require.NoError(t, db.Create(syncRecord).Error)

	result, err := svc.PerformSync(ctx, SyncRequest{
		EnvironmentID: "0",
		SyncID:        syncRecord.ID,
		Actor:         types.Actor{},
	})
	require.Error(t, err)
	require.ErrorIs(t, err, common.ErrGitOpsSyncProjectBindingBroken)
	require.NotNil(t, result)
	assert.False(t, result.Success)
	assert.Equal(t, "GitOps project binding broken", result.Message)

	var projectCount int64
	require.NoError(t, db.Model(&projectInternal.Project{}).Count(&projectCount).Error)
	assert.Zero(t, projectCount)

	var storedSync projectInternal.GitOpsSync
	require.NoError(t, db.First(&storedSync, "id = ?", syncRecord.ID).Error)
	assert.False(t, storedSync.AutoSync)
	require.NotNil(t, storedSync.LastSyncStatus)
	assert.Equal(t, "failed", *storedSync.LastSyncStatus)
	require.NotNil(t, storedSync.LastSyncError)
	assert.Contains(t, *storedSync.LastSyncError, "multiple candidate project directories")
	assert.Contains(t, testScheduler.removed, entityjobs.GitOpsSyncJobPrefix+syncRecord.ID)
}

func TestGitOpsSyncService_GetOrCreateProject_FailsWhenBoundProjectMissing(t *testing.T) {
	ctx := t.Context()
	svc, db, projectsDir, testScheduler := setupGitOpsSyncRemoteTestService(t, map[string]string{"apps/demo/docker-compose.yaml": "services:\n  app:\n    image: nginx:alpine\n"})

	missingProjectID := "missing-project"
	syncRecord := &projectInternal.GitOpsSync{
		ID:            "sync-file-missing-bound-project",
		Name:          "demo-sync",
		EnvironmentID: "0",
		RepositoryID:  "repo-1",
		Branch:        "main",
		ComposePath:   "apps/demo/docker-compose.yaml",
		ProjectName:   "demo-project",
		ProjectID:     &missingProjectID,
		AutoSync:      true,
	}
	require.NoError(t, db.Create(syncRecord).Error)

	result, err := svc.PerformSync(ctx, SyncRequest{
		EnvironmentID: "0",
		SyncID:        syncRecord.ID,
		Actor:         types.Actor{},
	})
	require.Error(t, err)
	require.ErrorIs(t, err, common.ErrGitOpsSyncProjectBindingBroken)
	require.NotNil(t, result)
	assert.False(t, result.Success)

	var projectCount int64
	require.NoError(t, db.Model(&projectInternal.Project{}).Count(&projectCount).Error)
	assert.Zero(t, projectCount)

	_, statErr := os.Stat(filepath.Join(projectsDir, "demo-project"))
	require.ErrorIs(t, statErr, os.ErrNotExist)
	_, statErr = os.Stat(filepath.Join(projectsDir, "demo-project-1"))
	require.ErrorIs(t, statErr, os.ErrNotExist)

	var storedSync projectInternal.GitOpsSync
	require.NoError(t, db.First(&storedSync, "id = ?", syncRecord.ID).Error)
	assert.False(t, storedSync.AutoSync)
	require.NotNil(t, storedSync.LastSyncStatus)
	assert.Equal(t, "failed", *storedSync.LastSyncStatus)
	require.NotNil(t, storedSync.LastSyncError)
	assert.Contains(t, *storedSync.LastSyncError, "project binding")
	assert.Contains(t, testScheduler.removed, entityjobs.GitOpsSyncJobPrefix+syncRecord.ID)
}

func TestGitOpsSyncService_GetSyncByID_ReturnsNotFoundError(t *testing.T) {
	ctx := t.Context()
	svc, _, _ := setupGitOpsSyncDirectoryTestService(t, &gitOpsSyncTestScheduler{}, nil)

	_, err := svc.GetSyncByID(ctx, "0", "missing-sync")

	require.ErrorIs(t, err, common.ErrNotFound)
}

func TestGitOpsSyncService_CleanupOrphanedSyncsOnStartup_DeletesOnlyOrphans(t *testing.T) {
	ctx := t.Context()
	svc, db, _ := setupGitOpsSyncDirectoryTestService(t, &gitOpsSyncTestScheduler{}, nil)
	require.NoError(t, db.AutoMigrate(&environmentInternal.Environment{}))

	require.NoError(t, db.Create(&environmentInternal.Environment{
		ID:   "env-live",
		Name: "Live",
	}).Error)
	orphanSyncID := "sync-orphan"
	liveSyncID := "sync-live"
	require.NoError(t, db.Create(&projectInternal.GitOpsSync{
		ID:            orphanSyncID,
		Name:          "orphan",
		EnvironmentID: "env-missing",
		RepositoryID:  "repo-1",
		ComposePath:   "compose.yml",
		ProjectName:   "orphan",
		SyncInterval:  15,
	}).Error)
	require.NoError(t, db.Create(&projectInternal.GitOpsSync{
		ID:            liveSyncID,
		Name:          "live",
		EnvironmentID: "env-live",
		RepositoryID:  "repo-1",
		ComposePath:   "compose.yml",
		ProjectName:   "live",
		SyncInterval:  15,
	}).Error)
	require.NoError(t, db.Create(&projectInternal.Project{
		ID:              "project-orphan",
		Name:            "orphan",
		Path:            "/tmp/orphan",
		Status:          projectInternal.ProjectStatusStopped,
		GitOpsManagedBy: &orphanSyncID,
	}).Error)

	require.NoError(t, svc.CleanupOrphanedSyncsOnStartup(ctx))

	var orphanCount int64
	require.NoError(t, db.Model(&projectInternal.GitOpsSync{}).Where("id = ?", orphanSyncID).Count(&orphanCount).Error)
	require.Zero(t, orphanCount)

	var liveCount int64
	require.NoError(t, db.Model(&projectInternal.GitOpsSync{}).Where("id = ?", liveSyncID).Count(&liveCount).Error)
	require.EqualValues(t, 1, liveCount)

	var project projectInternal.Project
	require.NoError(t, db.First(&project, "id = ?", "project-orphan").Error)
	require.Nil(t, project.GitOpsManagedBy)
}

func TestGitOpsSyncService_RegisterAutoSyncJobsOnStartup_SkipsOrphans(t *testing.T) {
	ctx := t.Context()
	scheduler := &gitOpsSyncTestScheduler{}
	svc, db, _ := setupGitOpsSyncDirectoryTestService(t, scheduler, newGitOpsAdmissionGateForTest(t))
	require.NoError(t, db.AutoMigrate(&environmentInternal.Environment{}))

	require.NoError(t, db.Create(&environmentInternal.Environment{
		ID:   "env-live",
		Name: "Live",
	}).Error)
	require.NoError(t, db.Create(&projectInternal.GitOpsSync{
		ID:            "sync-orphan",
		Name:          "orphan",
		EnvironmentID: "env-missing",
		RepositoryID:  "repo-1",
		ComposePath:   "compose.yml",
		ProjectName:   "orphan",
		AutoSync:      true,
		SyncInterval:  15,
	}).Error)
	now := time.Now()
	require.NoError(t, db.Create(&projectInternal.GitOpsSync{
		ID:            "sync-live",
		Name:          "live",
		EnvironmentID: "env-live",
		RepositoryID:  "repo-1",
		ComposePath:   "compose.yml",
		ProjectName:   "live",
		AutoSync:      true,
		SyncInterval:  15,
		LastSyncAt:    &now,
	}).Error)

	svc.RegisterAutoSyncJobsOnStartup(ctx)

	require.Equal(t, []string{entityjobs.GitOpsSyncJobPrefix + "sync-live"}, scheduler.added)
	require.Empty(t, scheduler.removed)
}

func TestGitOpsSyncService_DeleteSync_DeletesStaleProjectReference(t *testing.T) {
	ctx := t.Context()
	svc, db, _ := setupGitOpsSyncDirectoryTestService(t, &gitOpsSyncTestScheduler{}, nil)
	missingProjectID := "missing-project"

	syncRecord := &projectInternal.GitOpsSync{
		ID:            "sync-delete-stale-project",
		Name:          "demo-sync",
		EnvironmentID: "0",
		RepositoryID:  "repo-1",
		ComposePath:   "apps/demo/docker-compose.yaml",
		ProjectName:   "demo-project",
		ProjectID:     &missingProjectID,
		SyncInterval:  60,
	}
	require.NoError(t, db.Create(syncRecord).Error)

	require.NoError(t, svc.DeleteSync(ctx, "0", syncRecord.ID, SyncDelete{}))

	var count int64
	require.NoError(t, db.Model(&projectInternal.GitOpsSync{}).Where("id = ?", syncRecord.ID).Count(&count).Error)
	assert.Zero(t, count)
}

func TestGitOpsSyncService_DeleteSync_SucceedsWhenEnvironmentMismatched(t *testing.T) {
	ctx := t.Context()
	scheduler := &gitOpsSyncTestScheduler{}
	svc, db, _ := setupGitOpsSyncDirectoryTestService(t, scheduler, newGitOpsAdmissionGateForTest(t))

	syncRecord := &projectInternal.GitOpsSync{
		ID:            "sync-env-mismatch",
		Name:          "corrupt-sync",
		EnvironmentID: "5",
		ProjectName:   "demo-project",
		SyncInterval:  60,
	}
	require.NoError(t, db.Create(syncRecord).Error)

	require.NoError(t, svc.DeleteSync(ctx, "0", syncRecord.ID, SyncDelete{}))

	var count int64
	require.NoError(t, db.Model(&projectInternal.GitOpsSync{}).Where("id = ?", syncRecord.ID).Count(&count).Error)
	assert.Zero(t, count)
	assert.Contains(t, scheduler.removed, entityjobs.GitOpsSyncJobPrefix+syncRecord.ID)
}

func TestGitOpsSyncService_DeleteSync_ClearsOrphanedManagedFlag(t *testing.T) {
	ctx := t.Context()
	svc, db, _ := setupGitOpsSyncDirectoryTestService(t, &gitOpsSyncTestScheduler{}, nil)

	syncID := "sync-orphan-flag"
	syncRecord := &projectInternal.GitOpsSync{
		ID:            syncID,
		Name:          "demo-sync",
		EnvironmentID: "0",
		ProjectName:   "demo-project",
		SyncInterval:  60,
	}
	require.NoError(t, db.Create(syncRecord).Error)

	managed := &projectInternal.Project{
		ID:              "proj-managed",
		Name:            "managed",
		Path:            filepath.Join(t.TempDir(), "managed"),
		GitOpsManagedBy: &syncID,
	}
	require.NoError(t, db.Create(managed).Error)

	require.NoError(t, svc.DeleteSync(ctx, "0", syncID, SyncDelete{}))

	var got projectInternal.Project
	require.NoError(t, db.Where("id = ?", managed.ID).First(&got).Error)
	assert.Nil(t, got.GitOpsManagedBy)
}

func TestGitOpsSyncWorkflow_UnregistersMissingSync(t *testing.T) {
	ctx := t.Context()
	scheduler := &gitOpsSyncTestScheduler{}
	svc, db, _ := setupGitOpsSyncDirectoryTestService(t, scheduler, newGitOpsAdmissionGateForTest(t))
	require.NoError(t, db.AutoMigrate(&activityInternal.Activity{}, &activityInternal.ActivityMessage{}))
	harness := flowtest.New(t, activityInternal.NewActivityService(db, nil))
	require.NoError(t, svc.RegisterWorkflows(harness.Engine))
	harness.Start(t)
	flowtest.AssertDefinitions(t, harness)

	outcome, err := harness.Engine.Run(ctx, svc.syncWorkflow, syncTarget{EnvironmentID: "0", SyncID: "ghost-sync"}, activity.StartRequest{}, nil)
	require.NoError(t, err)
	assert.Equal(t, types.RunStatusSkipped, outcome.Status)
	assert.Contains(t, scheduler.removed, entityjobs.GitOpsSyncJobPrefix+"ghost-sync")
}

func TestGitOpsSyncService_CleanupLeakedScratchDirsOnStartup_RemovesOrphans(t *testing.T) {
	ctx := t.Context()
	svc, _, projectsDir := setupGitOpsSyncDirectoryTestService(t, &gitOpsSyncTestScheduler{}, nil)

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

func TestGitOpsSyncService_CleanupLeakedCloneDirsOnStartup_RemovesAll(t *testing.T) {
	ctx := t.Context()
	svc, _, _ := setupGitOpsSyncDirectoryTestService(t, &gitOpsSyncTestScheduler{}, nil)

	workDir := t.TempDir()
	svc.repoService = &gitrepoInternal.GitRepositoryService{Client: git.NewClient(workDir)}

	cloneDirs := []string{
		filepath.Join(workDir, "gitops-stale"),
		filepath.Join(workDir, "gitops-fresh"),
	}
	for _, p := range cloneDirs {
		require.NoError(t, os.MkdirAll(p, 0o755))
	}
	unrelated := filepath.Join(workDir, "keep-me")
	require.NoError(t, os.MkdirAll(unrelated, 0o755))

	require.NoError(t, svc.CleanupLeakedCloneDirsOnStartup(ctx))

	for _, p := range cloneDirs {
		_, err := os.Stat(p)
		require.ErrorIs(t, err, os.ErrNotExist, "clone scratch dir should be removed: %s", p)
	}
	_, err := os.Stat(unrelated)
	assert.NoError(t, err, "unrelated dir must be kept")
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
	svc, db, projectsDir := setupGitOpsSyncDirectoryTestService(t, &gitOpsSyncTestScheduler{}, nil)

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
	require.NoError(t, db.Create(syncRecord).Error)

	require.NoError(t, svc.ReconcileDirectorySyncProjectsOnStartup(ctx))

	var projectsCount int64
	require.NoError(t, db.Model(&projectInternal.Project{}).Count(&projectsCount).Error)
	assert.Zero(t, projectsCount)

	var storedSync projectInternal.GitOpsSync
	require.NoError(t, db.First(&storedSync, "id = ?", syncRecord.ID).Error)
	require.NotNil(t, storedSync.ProjectID)
	assert.Equal(t, "missing-project", *storedSync.ProjectID)
}

func TestGitOpsSyncService_GetEnvironmentSyncLimits(t *testing.T) {
	ctx := t.Context()
	db := setupGitOpsProjectTestDB(t)
	settingsSvc, err := newGitOpsSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	require.NoError(t, settingsSvc.SetIntSetting(ctx, "gitSyncMaxFiles", 123))
	require.NoError(t, settingsSvc.SetIntSetting(ctx, "gitSyncMaxTotalSizeMb", 64))
	require.NoError(t, settingsSvc.SetIntSetting(ctx, "gitSyncMaxBinarySizeMb", 12))

	svc := &GitOpsSyncService{settingsService: settingsSvc}

	maxFiles, maxTotalSize, maxBinarySize := svc.getEnvironmentSyncLimits(ctx)

	require.Equal(t, 123, maxFiles)
	require.Equal(t, int64(64*1024*1024), maxTotalSize)
	require.Equal(t, int64(12*1024*1024), maxBinarySize)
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

	t.Run("preserves sync-specific limits above the defaults", func(t *testing.T) {
		syncRecord := &projectInternal.GitOpsSync{
			MaxSyncFiles:      1000,
			MaxSyncTotalSize:  100 * 1024 * 1024,
			MaxSyncBinarySize: 20 * 1024 * 1024,
		}

		maxFiles, maxTotalSize, maxBinarySize := svc.getEffectiveSyncLimits(ctx, syncRecord)

		require.Equal(t, 1000, maxFiles)
		require.Equal(t, int64(100*1024*1024), maxTotalSize)
		require.Equal(t, int64(20*1024*1024), maxBinarySize)
	})

	t.Run("preserves sync-specific limits below the defaults", func(t *testing.T) {
		syncRecord := &projectInternal.GitOpsSync{
			MaxSyncFiles:      75,
			MaxSyncTotalSize:  8 * 1024 * 1024,
			MaxSyncBinarySize: 2 * 1024 * 1024,
		}

		maxFiles, maxTotalSize, maxBinarySize := svc.getEffectiveSyncLimits(ctx, syncRecord)

		require.Equal(t, 75, maxFiles)
		require.Equal(t, int64(8*1024*1024), maxTotalSize)
		require.Equal(t, int64(2*1024*1024), maxBinarySize)
	})

	t.Run("explicit agent defaults override unlimited syncs", func(t *testing.T) {
		syncRecord := &projectInternal.GitOpsSync{
			MaxSyncFiles:      0,
			MaxSyncTotalSize:  0,
			MaxSyncBinarySize: 0,
		}

		maxFiles, maxTotalSize, maxBinarySize := svc.getEffectiveSyncLimits(ctx, syncRecord)

		require.Equal(t, 0, maxFiles)
		require.Equal(t, int64(0), maxTotalSize)
		require.Equal(t, int64(0), maxBinarySize)

		require.NoError(t, settingsSvc.UpdateSettings(ctx, types.SettingsUpdate{
			"gitSyncMaxFiles":        "500",
			"gitSyncMaxTotalSizeMb":  "50",
			"gitSyncMaxBinarySizeMb": "10",
		}))
		maxFiles, maxTotalSize, maxBinarySize = svc.getEffectiveSyncLimits(ctx, syncRecord)
		require.Equal(t, 500, maxFiles)
		require.Equal(t, int64(50<<20), maxTotalSize)
		require.Equal(t, int64(10<<20), maxBinarySize)
		_, _, binary := svc.getEffectiveSyncLimits(ctx, &projectInternal.GitOpsSync{Mode: types.GitOpsSyncModeBidirectional})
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

		maxFiles, maxTotalSize, maxBinarySize := svcEnv.getEffectiveSyncLimits(ctx, syncRecord)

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

		maxFiles, maxTotalSize, maxBinarySize := svcEnv.getEffectiveSyncLimits(ctx, syncRecord)

		require.Equal(t, 0, maxFiles)
		require.Equal(t, int64(0), maxTotalSize)
		require.Equal(t, int64(0), maxBinarySize)
	})
}

func setupLifecycleValidationService(t *testing.T) (*GitOpsSyncService, context.Context) {
	t.Helper()
	ctx := t.Context()
	svc, _, _ := setupGitOpsSyncDirectoryTestService(t, &gitOpsSyncTestScheduler{}, nil)
	require.NoError(t, svc.settingsService.UpdateSetting(ctx, "lifecycleEnabled", "true"))
	return svc, ctx
}

func TestValidateLifecycleConfig_AllNilNoError(t *testing.T) {
	svc, ctx := setupLifecycleValidationService(t)
	require.NoError(t, svc.validateLifecycleConfig(ctx, nil, lifecycleConfigInput{}))
}

func TestValidateLifecycleConfig_RejectsWhenGloballyDisabled(t *testing.T) {
	svc, _, _ := setupGitOpsSyncDirectoryTestService(t, &gitOpsSyncTestScheduler{}, nil)
	ctx := t.Context()
	// lifecycleEnabled defaults to false; do not enable.
	err := svc.validateLifecycleConfig(ctx, nil, lifecycleConfigInput{
		scriptPath:  new("scripts/deploy.sh"),
		runnerImage: new("alpine:latest"),
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "disabled")
}

func TestValidateLifecycleConfig_RejectsAbsoluteScriptPath(t *testing.T) {
	svc, ctx := setupLifecycleValidationService(t)
	err := svc.validateLifecycleConfig(ctx, nil, lifecycleConfigInput{
		scriptPath:  new("/etc/passwd"),
		runnerImage: new("alpine:latest"),
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "relative")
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

func TestValidateLifecycleConfig_RejectsOverlongScriptPath(t *testing.T) {
	svc, ctx := setupLifecycleValidationService(t)
	long := make([]byte, 257)
	for i := range long {
		long[i] = 'a'
	}
	err := svc.validateLifecycleConfig(ctx, nil, lifecycleConfigInput{
		scriptPath:  new(string(long)),
		runnerImage: new("alpine:latest"),
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "256")
}

func TestValidateLifecycleConfig_RejectsScriptWithoutRunnerImageOnCreate(t *testing.T) {
	svc, ctx := setupLifecycleValidationService(t)
	require.NoError(t, svc.settingsService.UpdateSetting(ctx, "lifecycleDefaultRunnerImage", " "))
	err := svc.validateLifecycleConfig(ctx, nil, lifecycleConfigInput{
		scriptPath: new("scripts/deploy.sh"),
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "Runner image is required")
}

func TestValidateLifecycleConfig_AcceptsScriptWithDefaultRunnerImageOnCreate(t *testing.T) {
	svc, ctx := setupLifecycleValidationService(t)
	require.NoError(t, svc.settingsService.UpdateSetting(ctx, "lifecycleDefaultRunnerImage", "alpine:latest"))
	require.NoError(t, svc.validateLifecycleConfig(ctx, nil, lifecycleConfigInput{
		targetType:    new("project"),
		scriptPath:    new("scripts/deploy.sh"),
		syncDirectory: new(true),
	}))
}

func TestValidateLifecycleConfig_AcceptsScriptWithExistingRunnerImageOnUpdate(t *testing.T) {
	svc, ctx := setupLifecycleValidationService(t)
	existing := &projectInternal.GitOpsSync{SyncDirectory: true}
	existing.PreDeployRunnerImage = new("alpine:latest")
	require.NoError(t, svc.validateLifecycleConfig(ctx, existing, lifecycleConfigInput{
		scriptPath: new("scripts/deploy.sh"),
	}))
}

func TestValidateLifecycleConfig_RejectsTimeoutZeroOrNegative(t *testing.T) {
	svc, ctx := setupLifecycleValidationService(t)
	for _, v := range []int{0, -1, -3600} {
		err := svc.validateLifecycleConfig(ctx, nil, lifecycleConfigInput{
			timeoutSec: new(v),
		})
		require.Errorf(t, err, "expected error for timeoutSec=%d", v)
		require.Contains(t, err.Error(), "at least 1")
	}
}

func TestValidateLifecycleConfig_RejectsTimeoutAboveSettingCap(t *testing.T) {
	svc, ctx := setupLifecycleValidationService(t)
	require.NoError(t, svc.settingsService.UpdateSetting(ctx, "lifecycleMaxTimeoutSec", "120"))
	err := svc.validateLifecycleConfig(ctx, nil, lifecycleConfigInput{
		timeoutSec: new(300),
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "exceeds")
}

func TestValidateLifecycleConfig_RejectsInvalidEnvKey(t *testing.T) {
	svc, ctx := setupLifecycleValidationService(t)
	err := svc.validateLifecycleConfig(ctx, nil, lifecycleConfigInput{
		env: new("FOO-BAR=baz"),
	})
	require.Error(t, err)
}

func TestValidateLifecycleConfig_AcceptsValidEnv(t *testing.T) {
	svc, ctx := setupLifecycleValidationService(t)
	require.NoError(t, svc.validateLifecycleConfig(ctx, nil, lifecycleConfigInput{
		env: new("FOO=bar\nBAZ_2=qux"),
	}))
}

func TestValidateLifecycleConfig_RejectsRelativeMountSource(t *testing.T) {
	svc, ctx := setupLifecycleValidationService(t)
	err := svc.validateLifecycleConfig(ctx, nil, lifecycleConfigInput{
		extraMounts: new("relative/path:/in/container"),
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "absolute")
}

func TestValidateLifecycleConfig_RejectsRelativeMountTarget(t *testing.T) {
	svc, ctx := setupLifecycleValidationService(t)
	err := svc.validateLifecycleConfig(ctx, nil, lifecycleConfigInput{
		extraMounts: new("/host/path:relative/target"),
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "absolute")
}

func TestValidateLifecycleConfig_AllowsClearingScriptWithoutImage(t *testing.T) {
	svc, ctx := setupLifecycleValidationService(t)
	existing := &projectInternal.GitOpsSync{}
	existing.PreDeployScriptPath = new("scripts/old.sh")
	existing.PreDeployRunnerImage = new("alpine:latest")
	require.NoError(t, svc.validateLifecycleConfig(ctx, existing, lifecycleConfigInput{
		scriptPath: new(""),
	}))
}

func TestValidateLifecycleConfig_RejectsScriptWithoutSyncDirectoryOnCreate(t *testing.T) {
	svc, ctx := setupLifecycleValidationService(t)
	err := svc.validateLifecycleConfig(ctx, nil, lifecycleConfigInput{
		scriptPath:    new("scripts/deploy.sh"),
		runnerImage:   new("alpine:latest"),
		syncDirectory: new(false),
	})
	require.Error(t, err)
	require.ErrorIs(t, err, common.ErrValidation)
	fieldErr, ok := errors.AsType[*types.FieldError](err)
	require.True(t, ok)
	require.Equal(t, "preDeployScriptPath", fieldErr.Field)
}

func TestValidateLifecycleConfig_AcceptsScriptWithSyncDirectoryOnCreate(t *testing.T) {
	svc, ctx := setupLifecycleValidationService(t)
	require.NoError(t, svc.validateLifecycleConfig(ctx, nil, lifecycleConfigInput{
		targetType:    new("project"),
		scriptPath:    new("scripts/deploy.sh"),
		runnerImage:   new("alpine:latest"),
		syncDirectory: new(true),
	}))
}

func TestValidateLifecycleConfig_RejectsLifecycleHookForSwarmStack(t *testing.T) {
	svc, ctx := setupLifecycleValidationService(t)
	err := svc.validateLifecycleConfig(ctx, nil, lifecycleConfigInput{
		targetType:    new("swarm_stack"),
		scriptPath:    new("scripts/deploy.sh"),
		runnerImage:   new("alpine:latest"),
		syncDirectory: new(true),
	})
	require.Error(t, err)
	require.ErrorIs(t, err, common.ErrValidation)
	fieldErr, ok := errors.AsType[*types.FieldError](err)
	require.True(t, ok)
	require.Equal(t, "preDeployScriptPath", fieldErr.Field)
	require.Contains(t, err.Error(), "project syncs")
}

func TestValidateLifecycleConfig_RejectsSwarmTargetChangeWithExistingLifecycleHook(t *testing.T) {
	svc, ctx := setupLifecycleValidationService(t)
	existing := &projectInternal.GitOpsSync{TargetType: "project", SyncDirectory: true}
	existing.PreDeployScriptPath = new("scripts/deploy.sh")
	existing.PreDeployRunnerImage = new("alpine:latest")
	err := svc.validateLifecycleConfig(ctx, existing, lifecycleConfigInput{
		targetType: new("swarm_stack"),
	})
	require.Error(t, err)
	require.ErrorIs(t, err, common.ErrValidation)
	fieldErr, ok := errors.AsType[*types.FieldError](err)
	require.True(t, ok)
	require.Equal(t, "preDeployScriptPath", fieldErr.Field)
	require.Contains(t, err.Error(), "project syncs")
}

func TestValidateLifecycleConfig_AcceptsScriptWhenExistingSyncHasSyncDirectory(t *testing.T) {
	svc, ctx := setupLifecycleValidationService(t)
	existing := &projectInternal.GitOpsSync{SyncDirectory: true}
	require.NoError(t, svc.validateLifecycleConfig(ctx, existing, lifecycleConfigInput{
		scriptPath:  new("scripts/deploy.sh"),
		runnerImage: new("alpine:latest"),
	}))
}

func TestValidateLifecycleConfig_RejectsSyncDirectoryToggleOffWhileScriptStillSet(t *testing.T) {
	svc, ctx := setupLifecycleValidationService(t)
	existing := &projectInternal.GitOpsSync{SyncDirectory: true}
	existing.PreDeployScriptPath = new("scripts/deploy.sh")
	existing.PreDeployRunnerImage = new("alpine:latest")
	err := svc.validateLifecycleConfig(ctx, existing, lifecycleConfigInput{
		syncDirectory: new(false),
	})
	require.Error(t, err)
	require.ErrorIs(t, err, common.ErrValidation)
	fieldErr, ok := errors.AsType[*types.FieldError](err)
	require.True(t, ok)
	require.Equal(t, "preDeployScriptPath", fieldErr.Field)
}

func TestRedeployAfterSyncFailedError_FormatAndUnwrap(t *testing.T) {
	cause := errors.New("pre-deploy hook bombed")
	err := common.Classify(common.ErrRedeployAfterSyncFailed, fmt.Errorf("redeploy failed: %w", cause))

	require.Equal(t, "redeploy failed: pre-deploy hook bombed", err.Error())
	require.ErrorIs(t, err, cause, "Unwrap should expose the cause for errors.Is")

	require.ErrorIs(t, err, common.ErrRedeployAfterSyncFailed)
}

func (s *gitOpsSyncTestScheduler) Submit(_ context.Context, request types.SchedulerRequest) (types.SchedulerRun, error) {
	s.submitted = append(s.submitted, request)
	return types.SchedulerRun{ID: request.RunID, JobID: request.JobID, EnvironmentID: request.EnvironmentID, Status: types.RunStatusQueued}, nil
}

func (s *gitOpsBackupTestScheduler) AddJob(_ context.Context, job types.SchedulerJob) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.jobs == nil {
		s.jobs = make(map[string]types.SchedulerJob)
	}
	s.jobs[job.Name()] = job
	return nil
}

func (s *gitOpsBackupTestScheduler) RemoveJob(_ context.Context, name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.jobs, name)
}

func (s *gitOpsBackupTestScheduler) HasJob(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.jobs[name]
	return ok
}

func (s *gitOpsBackupTestScheduler) Submit(ctx context.Context, request types.SchedulerRequest) (types.SchedulerRun, error) {
	s.mu.Lock()
	s.submitted = append(s.submitted, request)
	job := s.jobs[request.JobID]
	s.mu.Unlock()
	if job != nil {
		_, _ = job.Run(ctx)
	}
	return types.SchedulerRun{ID: request.RunID, JobID: request.JobID, EnvironmentID: request.EnvironmentID, Status: types.RunStatusQueued}, nil
}

func (s *gitOpsBackupTestScheduler) submitCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.submitted)
}

func setupGitOpsBackupTestService(t *testing.T) *backupTestEnv {
	t.Helper()

	ctx := t.Context()
	db := setupGitOpsProjectTestDB(t)
	require.NoError(t, db.AutoMigrate(
		&projectInternal.GitOpsSync{},
		&projectInternal.ProjectTag{},
		&gitrepoInternal.GitRepository{},
		&environmentInternal.Environment{},
		&activityInternal.Activity{},
		&activityInternal.ActivityMessage{},
		&registryInternal.ContainerRegistry{},
	))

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

	scheduler := &gitOpsBackupTestScheduler{}
	service := NewGitOpsSyncService(GitOpsSyncServiceParams{
		DB:              db,
		RepoService:     repoService,
		ProjectService:  projectService,
		DockerService:   newGitOpsTestDockerService(t, settingsService),
		EventService:    eventService,
		SettingsService: settingsService,
		Ctx:             ctx,
		Scheduler:       scheduler,
		Admission:       newGitOpsAdmissionGateForTest(t),
	})
	// The test scheduler runs submitted jobs inline, which runs the sync workflow.
	harness := flowtest.New(t, activityInternal.NewActivityService(db, nil))
	require.NoError(t, service.RegisterWorkflows(harness.Engine))
	harness.Start(t)

	repoURL := newGitOpsRemote(t)

	require.NoError(t, db.Create(&gitrepoInternal.GitRepository{
		ID:       "repo-backup",
		Name:     "backup-remote",
		URL:      repoURL,
		AuthType: "none",
		Enabled:  true,
	}).Error)

	projectPath := filepath.Join(projectsDir, "demo-project")
	require.NoError(t, os.MkdirAll(projectPath, 0o755))
	writeBackupProjectFile(t, projectPath, "compose.yaml", "services:\n  app:\n    image: nginx:1.27-alpine\n")

	project := &projectInternal.Project{
		ID:      "proj-backup",
		Name:    "demo-project",
		DirName: new("demo-project"),
		Path:    projectPath,
		Status:  projectInternal.ProjectStatusStopped,
	}
	require.NoError(t, db.Create(project).Error)

	return &backupTestEnv{
		service:     service,
		db:          db,
		scheduler:   scheduler,
		projectsDir: projectsDir,
		projectPath: projectPath,
		project:     project,
		repoURL:     repoURL,
		remote:      git.NewClient(t.TempDir()),
	}
}

func writeBackupProjectFile(t *testing.T, root, relative, content string) {
	t.Helper()
	target := filepath.Join(root, filepath.FromSlash(relative))
	require.NoError(t, os.MkdirAll(filepath.Dir(target), 0o755))
	require.NoError(t, os.WriteFile(target, []byte(content), 0o644))
}

func (e *backupTestEnv) createBackup(t *testing.T, req types.GitOpsSync) *projectInternal.GitOpsSync {
	t.Helper()
	req.Name = cmp.Or(req.Name, "demo-backup")
	req.RepositoryID = cmp.Or(req.RepositoryID, "repo-backup")
	req.Branch = cmp.Or(req.Branch, "main")
	req.Mode = cmp.Or(req.Mode, types.GitOpsSyncModeBackup)
	req.ProjectID = cmp.Or(req.ProjectID, &e.project.ID)
	req.BackupDirectory = cmp.Or(req.BackupDirectory, "backups/demo")
	syncRecord, err := e.service.CreateSync(t.Context(), "0", SyncUpdate{
		Request: req,
		Actor:   types.SystemUser,
	})
	require.NoError(t, err)
	return syncRecord
}

func (e *backupTestEnv) reload(t *testing.T, id string) *projectInternal.GitOpsSync {
	t.Helper()
	var syncRecord projectInternal.GitOpsSync
	require.NoError(t, e.db.Where("id = ?", id).First(&syncRecord).Error)
	return &syncRecord
}

func (e *backupTestEnv) checkoutRemote(t *testing.T) string {
	t.Helper()
	repoPath, err := e.remote.Clone(t.Context(), e.repoURL, "main", git.AuthConfig{AuthType: "none"}, 0)
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(repoPath) })
	return repoPath
}

func (e *backupTestEnv) remoteHead(t *testing.T) string {
	t.Helper()
	head, exists, err := e.remote.RemoteBranchHead(t.Context(), e.repoURL, "main", git.AuthConfig{AuthType: "none"})
	require.NoError(t, err)
	require.True(t, exists)
	return head
}

func pushRemoteCommit(t *testing.T, remote *git.Client, repoURL, message string, files map[string]string, executable ...string) {
	t.Helper()
	auth := git.AuthConfig{AuthType: "none"}
	checkout, err := remote.CheckoutForWrite(t.Context(), repoURL, "main", auth, 1)
	require.NoError(t, err)
	defer remote.DiscardCheckout(t.Context(), checkout)

	request := git.CommitRequest{Message: message, AuthorName: "Other", AuthorEmail: "other@localhost"}
	for path, content := range files {
		if content == "" {
			request.Remove = append(request.Remove, path)
			continue
		}
		request.Files = append(request.Files, git.CommitFile{Path: path, Content: []byte(content), Executable: slices.Contains(executable, path)})
	}
	_, _, err = remote.CommitAndPush(t.Context(), checkout, request, auth)
	require.NoError(t, err)
}

func pushRemoteBackupFiles(t *testing.T, env *backupTestEnv, message string, files map[string]string, executable []string) {
	t.Helper()
	remote := make(map[string]string, len(files))
	for relative, content := range files {
		remote["backups/demo/"+relative] = content
	}
	prefixed := make([]string, 0, len(executable))
	for _, relative := range executable {
		prefixed = append(prefixed, "backups/demo/"+relative)
	}
	pushRemoteCommit(t, env.remote, env.repoURL, message, remote, prefixed...)
}

func TestGitOpsBackup_FirstRunPushesSelectedFiles(t *testing.T) {
	env := setupGitOpsBackupTestService(t)
	writeBackupProjectFile(t, env.projectPath, "config/app.conf", "key = value\n")

	syncRecord := env.createBackup(t, types.GitOpsSync{BackupPaths: []string{"compose.yaml", "config"}})

	require.Equal(t, types.GitOpsSyncModeBackup, syncRecord.Mode)
	require.Equal(t, "backups/demo", syncRecord.BackupDirectory)
	require.Equal(t, "backups/demo/compose.yaml", syncRecord.ComposePath)

	stored := env.reload(t, syncRecord.ID)
	require.NotNil(t, stored.LastSyncStatus)
	assert.Equal(t, "success", *stored.LastSyncStatus)
	assert.NotNil(t, stored.LastBackupAt)
	assert.Equal(t, types.GitOpsBackupStateBackedUp, stored.BackupState())
	assert.False(t, stored.BackupConflict)
	assert.Nil(t, stored.BackupFailureReason)
	require.NotNil(t, stored.LastSyncCommit)
	assert.Equal(t, env.remoteHead(t), *stored.LastSyncCommit)
	require.NotNil(t, stored.LastBackupSnapshot)

	repoPath := env.checkoutRemote(t)
	composeBytes, err := os.ReadFile(filepath.Join(repoPath, "backups", "demo", "compose.yaml"))
	require.NoError(t, err)
	assert.Contains(t, string(composeBytes), "nginx:1.27-alpine")
	assert.FileExists(t, filepath.Join(repoPath, "backups", "demo", "config", "app.conf"))

	assert.FileNotExists(t, filepath.Join(repoPath, "backups", "demo", backup.LegacyBackupManifestFileName))

	snapshot := stored.BackupSnapshot()
	assert.Len(t, snapshot, 2)
	assert.Equal(t, kit.SHA256Hex(composeBytes)+backup.BackupModeRegular, snapshot["compose.yaml"])
}

func TestGitOpsBackup_UnchangedContentMakesNoNewCommit(t *testing.T) {
	env := setupGitOpsBackupTestService(t)
	syncRecord := env.createBackup(t, types.GitOpsSync{})
	firstHead := env.remoteHead(t)

	result, err := env.service.PerformSync(t.Context(), SyncRequest{
		EnvironmentID: "0",
		SyncID:        syncRecord.ID,
		Actor:         types.SystemUser,
	})
	require.NoError(t, err)
	assert.True(t, result.Success)
	assert.Contains(t, result.Message, "already contains")
	assert.Equal(t, firstHead, env.remoteHead(t))

	stored := env.reload(t, syncRecord.ID)
	require.NotNil(t, stored.LastSyncStatus)
	assert.Equal(t, "success", *stored.LastSyncStatus)
	assert.Equal(t, types.GitOpsBackupStateBackedUp, stored.BackupState())
}

func TestGitOpsBackup_AddsAndRemovesFilesAndKeepsUnrelatedRemoteFiles(t *testing.T) {
	env := setupGitOpsBackupTestService(t)
	writeBackupProjectFile(t, env.projectPath, "config/app.conf", "key = value\n")
	writeBackupProjectFile(t, env.projectPath, "config/extra.conf", "extra = 1\n")
	syncRecord := env.createBackup(t, types.GitOpsSync{BackupPaths: []string{"compose.yaml", "config"}})

	pushRemoteCommit(t, env.remote, env.repoURL, "unrelated docs", map[string]string{"docs/readme.md": "docs\n"})

	require.NoError(t, os.Remove(filepath.Join(env.projectPath, "config", "extra.conf")))
	writeBackupProjectFile(t, env.projectPath, "scripts/run.sh", "#!/bin/sh\necho hi\n")

	_, err := env.service.UpdateSync(t.Context(), "0", syncRecord.ID, SyncUpdate{
		Request: types.GitOpsSync{
			BackupPaths: []string{"compose.yaml", "config", "scripts"},
		},
		Submitted: map[string]bool{"backupPaths": true},
		Actor:     types.SystemUser,
	})
	require.NoError(t, err)

	result, err := env.service.PerformSync(t.Context(), SyncRequest{
		EnvironmentID: "0",
		SyncID:        syncRecord.ID,
		Actor:         types.SystemUser,
	})
	require.NoError(t, err)
	require.True(t, result.Success)

	repoPath := env.checkoutRemote(t)
	assert.FileExists(t, filepath.Join(repoPath, "backups", "demo", "scripts", "run.sh"))
	assert.FileExists(t, filepath.Join(repoPath, "backups", "demo", "config", "app.conf"))
	assert.FileExists(t, filepath.Join(repoPath, "docs", "readme.md"))
	assert.FileNotExists(t, filepath.Join(repoPath, "backups", "demo", "config", "extra.conf"))
}

func TestGitOpsBackup_EnvFilesOnlyIncludedWhenListedExplicitly(t *testing.T) {
	tests := []struct {
		name        string
		paths       []string
		wantEnvFile bool
	}{
		{name: "directory selection skips env files", paths: []string{"config"}, wantEnvFile: false},
		{name: "explicit env file is included", paths: []string{"config", ".env"}, wantEnvFile: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			env := setupGitOpsBackupTestService(t)
			writeBackupProjectFile(t, env.projectPath, ".env", "TOKEN=secret\n")
			writeBackupProjectFile(t, env.projectPath, "config/app.conf", "key = value\n")
			writeBackupProjectFile(t, env.projectPath, "config/.env", "TOKEN=nested\n")
			writeBackupProjectFile(t, env.projectPath, "config/staging.env", "TOKEN=staging\n")

			env.createBackup(t, types.GitOpsSync{BackupPaths: test.paths})

			repoPath := env.checkoutRemote(t)
			assert.FileExists(t, filepath.Join(repoPath, "backups", "demo", "compose.yaml"))
			assert.FileExists(t, filepath.Join(repoPath, "backups", "demo", "config", "app.conf"))
			assert.FileNotExists(t, filepath.Join(repoPath, "backups", "demo", "config", ".env"))
			assert.FileNotExists(t, filepath.Join(repoPath, "backups", "demo", "config", "staging.env"))
			if test.wantEnvFile {
				assert.FileExists(t, filepath.Join(repoPath, "backups", "demo", ".env"))
			} else {
				assert.FileNotExists(t, filepath.Join(repoPath, "backups", "demo", ".env"))
			}
		})
	}
}

func TestGitOpsBackup_RemoteEditConflictsThenResolvesWithArcane(t *testing.T) {
	env := setupGitOpsBackupTestService(t)
	syncRecord := env.createBackup(t, types.GitOpsSync{})

	pushRemoteCommit(t, env.remote, env.repoURL, "edited backup outside arcane", map[string]string{
		"backups/demo/compose.yaml": "services:\n  app:\n    image: tampered\n",
	})
	writeBackupProjectFile(t, env.projectPath, "compose.yaml", "services:\n  app:\n    image: nginx:1.28-alpine\n")

	_, err := env.service.PerformSync(t.Context(), SyncRequest{
		EnvironmentID: "0",
		SyncID:        syncRecord.ID,
		Actor:         types.SystemUser,
	})
	require.Error(t, err)
	require.ErrorIs(t, err, common.ErrConflict)

	stored := env.reload(t, syncRecord.ID)
	assert.True(t, stored.BackupConflict)
	assert.Equal(t, types.GitOpsBackupStateNeedsAttention, stored.BackupState())
	require.NotNil(t, stored.BackupFailureReason)
	assert.Equal(t, types.GitOpsBackupFailureConflict, *stored.BackupFailureReason)

	preview, err := env.service.PreviewBackup(t.Context(), "0", syncRecord.ID)
	require.NoError(t, err)
	assert.Equal(t, backup.BackupPreviewConflict, preview.State)
	assert.NotEmpty(t, preview.Conflicts)

	_, err = env.service.ResolveBackupConflict(t.Context(), "0", syncRecord.ID, types.GitOpsResolveBackupConflictRequest{
		Strategy: types.GitOpsBackupConflictUseRepository,
	}, types.SystemUser)
	require.ErrorIs(t, err, common.ErrValidation)

	result, err := env.service.ResolveBackupConflict(t.Context(), "0", syncRecord.ID, types.GitOpsResolveBackupConflictRequest{
		Strategy: types.GitOpsBackupConflictUseArcane,
	}, types.SystemUser)
	require.NoError(t, err)
	require.True(t, result.Success)

	resolved := env.reload(t, syncRecord.ID)
	assert.False(t, resolved.BackupConflict)
	assert.Nil(t, resolved.BackupFailureReason)
	assert.Equal(t, types.GitOpsBackupStateBackedUp, resolved.BackupState())

	repoPath := env.checkoutRemote(t)
	composeBytes, err := os.ReadFile(filepath.Join(repoPath, "backups", "demo", "compose.yaml"))
	require.NoError(t, err)
	assert.Contains(t, string(composeBytes), "nginx:1.28-alpine")
}

func TestGitOpsBackup_OccupiedDestinationNeedsAttention(t *testing.T) {
	env := setupGitOpsBackupTestService(t)
	pushRemoteCommit(t, env.remote, env.repoURL, "pre-existing files", map[string]string{
		"backups/demo/unrelated.txt": "not an arcane backup\n",
	})

	syncRecord := env.createBackup(t, types.GitOpsSync{})

	stored := env.reload(t, syncRecord.ID)
	assert.True(t, stored.BackupConflict)
	assert.Equal(t, types.GitOpsBackupStateNeedsAttention, stored.BackupState())
	require.NotNil(t, stored.BackupFailureReason)
	assert.Equal(t, types.GitOpsBackupFailureDestinationOccupied, *stored.BackupFailureReason)
	assert.Nil(t, stored.LastBackupAt)
}

func TestGitOpsBackup_AdoptsMatchingRemoteWithoutSnapshot(t *testing.T) {
	env := setupGitOpsBackupTestService(t)
	syncRecord := env.createBackup(t, types.GitOpsSync{})
	head := env.remoteHead(t)

	require.NoError(t, env.db.Model(&projectInternal.GitOpsSync{}).Where("id = ?", syncRecord.ID).
		Update("last_backup_snapshot", nil).Error)

	result, err := env.service.PerformSync(t.Context(), SyncRequest{
		EnvironmentID: "0",
		SyncID:        syncRecord.ID,
		Actor:         types.SystemUser,
	})
	require.NoError(t, err)
	assert.True(t, result.Success)
	assert.Equal(t, head, env.remoteHead(t))

	stored := env.reload(t, syncRecord.ID)
	assert.False(t, stored.BackupConflict)
	assert.Equal(t, types.GitOpsBackupStateBackedUp, stored.BackupState())
}

func TestGitOpsBackup_SucceedsOnTopOfAnotherWritersCommit(t *testing.T) {
	env := setupGitOpsBackupTestService(t)
	syncRecord := env.createBackup(t, types.GitOpsSync{})

	pushRemoteCommit(t, env.remote, env.repoURL, "other writer", map[string]string{"other/notes.txt": "notes\n"})
	writeBackupProjectFile(t, env.projectPath, "compose.yaml", "services:\n  app:\n    image: nginx:1.29-alpine\n")

	result, err := env.service.PerformSync(t.Context(), SyncRequest{
		EnvironmentID: "0",
		SyncID:        syncRecord.ID,
		Actor:         types.SystemUser,
	})
	require.NoError(t, err)
	require.True(t, result.Success)

	repoPath := env.checkoutRemote(t)
	assert.FileExists(t, filepath.Join(repoPath, "other", "notes.txt"))
	composeBytes, err := os.ReadFile(filepath.Join(repoPath, "backups", "demo", "compose.yaml"))
	require.NoError(t, err)
	assert.Contains(t, string(composeBytes), "nginx:1.29-alpine")
}

func TestGitOpsBackup_CreateValidation(t *testing.T) {
	syncDirectory := true
	scriptPath := "deploy.sh"

	tests := []struct {
		wantErr   error
		mutate    func(t *testing.T, env *backupTestEnv)
		submitted map[string]bool
		name      string
		request   types.GitOpsSync
	}{
		{
			name: "project deployed from git",
			mutate: func(t *testing.T, env *backupTestEnv) {
				t.Helper()
				require.NoError(t, env.db.Model(&projectInternal.Project{}).Where("id = ?", env.project.ID).
					Update("gitops_managed_by", "sync-deploy").Error)
			},
			wantErr: common.ErrConflict,
		},
		{
			name: "second backup for the same project",
			mutate: func(t *testing.T, env *backupTestEnv) {
				t.Helper()
				env.createBackup(t, types.GitOpsSync{})
			},
			request: types.GitOpsSync{Name: "second", BackupDirectory: "backups/other"},
			wantErr: common.ErrConflict,
		},
		{
			name: "overlapping destination on the same branch",
			mutate: func(t *testing.T, env *backupTestEnv) {
				t.Helper()
				other := &projectInternal.Project{
					ID:      "proj-other",
					Name:    "other-project",
					DirName: new("other-project"),
					Path:    filepath.Join(env.projectsDir, "other-project"),
					Status:  projectInternal.ProjectStatusStopped,
				}
				writeBackupProjectFile(t, other.Path, "compose.yaml", "services: {}\n")
				require.NoError(t, env.db.Create(other).Error)
				env.createBackup(t, types.GitOpsSync{})
				env.project = other
			},
			request: types.GitOpsSync{Name: "nested", BackupDirectory: "backups/demo/nested"},
			wantErr: common.ErrConflict,
		},
		{
			name:    "deployment-only directory sync",
			request: types.GitOpsSync{SyncDirectory: syncDirectory},
			wantErr: common.ErrValidation,
		},
		{
			name:      "deployment-only pre-deploy script",
			request:   types.GitOpsSync{PreDeployScriptPath: &scriptPath},
			submitted: map[string]bool{"preDeployScriptPath": true},
			wantErr:   common.ErrValidation,
		},
		{
			name:    "bidirectional selected path that does not exist",
			request: types.GitOpsSync{Mode: types.GitOpsSyncModeBidirectional, BackupPaths: []string{"compose.yaml", "missing.conf"}},
			wantErr: common.ErrValidation,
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
		{
			name:      "bidirectional compose override",
			request:   types.GitOpsSync{Mode: types.GitOpsSyncModeBidirectional, ComposeOverridePath: "compose.prod.yaml"},
			submitted: map[string]bool{"composeOverridePath": true},
			wantErr:   common.ErrValidation,
		},
		{
			name:      "bidirectional binary size limit",
			request:   types.GitOpsSync{Mode: types.GitOpsSyncModeBidirectional, MaxSyncBinarySize: 1024},
			submitted: map[string]bool{"maxSyncBinarySize": true},
			wantErr:   common.ErrValidation,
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
				Request:   request,
				Submitted: test.submitted,
				Actor:     types.SystemUser,
			})
			require.Error(t, err)
			assert.ErrorIs(t, err, test.wantErr)
		})
	}
}

func TestGitOpsBackup_CreateWithoutProjectIsRejected(t *testing.T) {
	env := setupGitOpsBackupTestService(t)

	_, err := env.service.CreateSync(t.Context(), "0", SyncUpdate{
		Request: types.GitOpsSync{
			Name:            "demo-backup",
			RepositoryID:    "repo-backup",
			Branch:          "main",
			Mode:            types.GitOpsSyncModeBackup,
			BackupDirectory: "backups/demo",
		},
		Actor: types.SystemUser,
	})

	require.Error(t, err)
	assert.ErrorIs(t, err, common.ErrValidation)
}

func TestGitOpsBackup_SaveSignalMarksPendingAndRunsAfterDebounce(t *testing.T) {
	env := setupGitOpsBackupTestService(t)
	syncRecord := env.createBackup(t, types.GitOpsSync{})
	firstHead := env.remoteHead(t)

	env.service.backups.debounce = 50 * time.Millisecond
	env.service.SubscribeProjectFileChanges()

	writeBackupProjectFile(t, env.projectPath, "compose.yaml", "services:\n  app:\n    image: nginx:1.29-alpine\n")
	env.service.projectService.FilesChanged.Publish(env.project.ID)

	// The in-memory Git remote cannot list refs concurrently with a push.
	require.Eventually(t, func() bool {
		stored := env.reload(t, syncRecord.ID)
		return kit.FromPtr(stored.LastSyncStatus) == "success" && !stored.BackupPending &&
			stored.LastSyncCommit != nil && *stored.LastSyncCommit != firstHead
	}, 5*time.Second, 25*time.Millisecond)
	require.Positive(t, env.scheduler.submitCount())
	require.NotEqual(t, firstHead, env.remoteHead(t))

	stored := env.reload(t, syncRecord.ID)
	require.NotNil(t, stored.LastBackupAt)
	assert.False(t, stored.BackupPending)
	assert.Equal(t, types.GitOpsBackupStateBackedUp, stored.BackupState())
}

func TestGitOpsBackup_SaveSignalOnlyMarksPendingWhenBothTriggersAreOff(t *testing.T) {
	env := setupGitOpsBackupTestService(t)
	syncRecord := env.createBackup(t, types.GitOpsSync{})
	head := env.remoteHead(t)

	_, err := env.service.UpdateSync(t.Context(), "0", syncRecord.ID, SyncUpdate{
		Request:   types.GitOpsSync{AutoSync: false, BackupOnSave: false},
		Submitted: map[string]bool{"autoSync": true, "backupOnSave": true},
		Actor:     types.SystemUser,
	})
	require.NoError(t, err)

	env.service.backups.debounce = 50 * time.Millisecond
	env.service.SubscribeProjectFileChanges()

	writeBackupProjectFile(t, env.projectPath, "compose.yaml", "services:\n  app:\n    image: nginx:1.29-alpine\n")
	env.service.projectService.FilesChanged.Publish(env.project.ID)

	require.Eventually(t, func() bool {
		return env.reload(t, syncRecord.ID).BackupPending
	}, 5*time.Second, 25*time.Millisecond)

	time.Sleep(300 * time.Millisecond)
	assert.Equal(t, head, env.remoteHead(t))

	stored := env.reload(t, syncRecord.ID)
	assert.True(t, stored.BackupPending)
	assert.Equal(t, types.GitOpsBackupStatePaused, stored.BackupState())
}

func TestGitOpsBackup_ReconcileInterruptedBackupsOnStartup(t *testing.T) {
	env := setupGitOpsBackupTestService(t)
	syncRecord := env.createBackup(t, types.GitOpsSync{})

	require.NoError(t, env.db.Model(&projectInternal.GitOpsSync{}).Where("id = ?", syncRecord.ID).
		Update("last_sync_status", backup.BackupStatusRunning).Error)

	require.NoError(t, env.service.ReconcileInterruptedBackupsOnStartup(t.Context()))

	stored := env.reload(t, syncRecord.ID)
	require.NotNil(t, stored.LastSyncStatus)
	assert.Equal(t, "failed", *stored.LastSyncStatus)
	assert.True(t, stored.BackupPending)
	assert.NotNil(t, stored.BackupPendingSince)
	assert.Equal(t, types.GitOpsBackupStateFailed, stored.BackupState())
}

func TestGitOpsBackup_DeletingProjectRemovesBackupSync(t *testing.T) {
	env := setupGitOpsBackupTestService(t)
	syncRecord := env.createBackup(t, types.GitOpsSync{})
	require.NoError(t, os.Remove(filepath.Join(env.projectPath, "compose.yaml")))

	require.NoError(t, env.service.projectService.DestroyProject(t.Context(), env.project.ID, types.ProjectDestroyOptions{
		RemoveFiles: true,
	}, types.SystemUser))

	var remaining int64
	require.NoError(t, env.db.Model(&projectInternal.GitOpsSync{}).Where("id = ?", syncRecord.ID).Count(&remaining).Error)
	assert.Zero(t, remaining)
}

func TestGitOpsDeploy_LinksExistingProject(t *testing.T) {
	env := setupGitOpsBackupTestService(t)
	ctx := t.Context()
	remoteCompose := "services:\n  app:\n    image: nginx:1.28-alpine\n"
	pushRemoteCommit(t, env.remote, env.repoURL, "seed", map[string]string{"apps/demo/compose.yaml": remoteCompose})
	writeBackupProjectFile(t, env.projectPath, ".env", "TOKEN=keep-me\n")

	created, err := env.service.CreateSync(ctx, "0", SyncUpdate{
		Request: types.GitOpsSync{
			Name:         "deploy-existing",
			RepositoryID: "repo-backup",
			Branch:       "main",
			ComposePath:  "apps/demo/compose.yaml",
			ProjectID:    &env.project.ID,
		},
		Actor: types.Actor{ID: "user-1", Username: "tester"},
	})
	require.NoError(t, err)
	require.NotNil(t, created.ProjectID)
	require.Equal(t, env.project.ID, *created.ProjectID)
	require.Equal(t, env.project.Name, created.ProjectName)

	var project projectInternal.Project
	require.NoError(t, env.db.Where("id = ?", env.project.ID).First(&project).Error)
	require.NotNil(t, project.GitOpsManagedBy)
	require.Equal(t, created.ID, *project.GitOpsManagedBy)

	compose, err := os.ReadFile(filepath.Join(env.projectPath, "compose.yaml"))
	require.NoError(t, err)
	require.Equal(t, remoteCompose, string(compose))
	envFile, err := os.ReadFile(filepath.Join(env.projectPath, ".env"))
	require.NoError(t, err)
	require.Contains(t, string(envFile), "TOKEN=keep-me")

	_, err = env.service.CreateSync(ctx, "0", SyncUpdate{
		Request: types.GitOpsSync{
			Name:         "deploy-again",
			RepositoryID: "repo-backup",
			Branch:       "main",
			ComposePath:  "apps/demo/compose.yaml",
			ProjectID:    &env.project.ID,
		},
		Actor: types.Actor{ID: "user-1", Username: "tester"},
	})
	require.ErrorIs(t, err, common.ErrConflict)
}

func TestGitOpsDeploy_ComposeOverrideAndEnv(t *testing.T) {
	baseCompose := "services:\n  app:\n    image: nginx:1.28-alpine\n"
	tests := []struct {
		files        map[string]string
		wantEnv      map[string]string
		name         string
		wantOverride string
		request      types.GitOpsSync
	}{
		{
			name: "auto-detects yaml override beside a custom compose name",
			files: map[string]string{
				"apps/demo/swarm-stack.yml":       baseCompose,
				"apps/demo/compose.override.yaml": "services:\n  app:\n    environment:\n      FROM: auto\n",
			},
			request:      types.GitOpsSync{ComposePath: "apps/demo/swarm-stack.yml"},
			wantOverride: "services:\n  app:\n    environment:\n      FROM: auto\n",
		},
		{
			name: "auto-detects yml override beside a standard compose name",
			files: map[string]string{
				"apps/demo/compose.yaml":         baseCompose,
				"apps/demo/compose.override.yml": "services:\n  app:\n    environment:\n      FROM: yml\n",
			},
			request:      types.GitOpsSync{ComposePath: "apps/demo/compose.yaml"},
			wantOverride: "services:\n  app:\n    environment:\n      FROM: yml\n",
		},
		{
			name: "selected override path wins over a detected one",
			files: map[string]string{
				"apps/demo/compose.yaml":          baseCompose,
				"apps/demo/compose.override.yaml": "services:\n  app:\n    environment:\n      FROM: sibling\n",
				"overrides/prod.yml":              "services:\n  app:\n    environment:\n      FROM: selected\n",
			},
			request:      types.GitOpsSync{ComposePath: "apps/demo/compose.yaml", ComposeOverridePath: "overrides/prod.yml"},
			wantOverride: "services:\n  app:\n    environment:\n      FROM: selected\n",
		},
		{
			name: "directory sync honors the selected docker-compose override",
			files: map[string]string{
				"mystack.yaml":                baseCompose,
				".env":                        "COMPOSE_FILE=mystack.yaml:compose.override.yml\n",
				"compose.override.yml":        "services:\n  app:\n    environment:\n      FROM: listed\n",
				"compose.override.yaml":       "services:\n  app:\n    image: nginx:latest\n",
				"docker-compose.override.yml": "services:\n  app:\n    image: nginx:alpine\n",
			},
			request: types.GitOpsSync{
				ComposePath:         "mystack.yaml",
				ComposeOverridePath: "docker-compose.override.yml",
				SyncDirectory:       true,
				MaxSyncFiles:        4,
				MaxSyncTotalSize:    200,
			},
		},
		{
			name: "sync env is merged over the repository env",
			files: map[string]string{
				"apps/demo/compose.yaml": baseCompose,
				"apps/demo/.env":         "SHARED=git\nGIT_ONLY=git\n",
			},
			request: types.GitOpsSync{ComposePath: "apps/demo/compose.yaml", EnvContent: new("SHARED=mine\nSYNC_ONLY=mine\n")},
			wantEnv: map[string]string{"SHARED": "mine", "GIT_ONLY": "git", "SYNC_ONLY": "mine", "TOKEN": "keep-me"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := setupGitOpsBackupTestService(t)
			pushRemoteCommit(t, env.remote, env.repoURL, "seed", tt.files)
			writeBackupProjectFile(t, env.projectPath, ".env", "TOKEN=keep-me\n")

			created, err := env.service.CreateSync(t.Context(), "0", SyncUpdate{
				Request: types.GitOpsSync{
					Name:                "deploy-override",
					RepositoryID:        "repo-backup",
					Branch:              "main",
					ComposePath:         tt.request.ComposePath,
					ComposeOverridePath: tt.request.ComposeOverridePath,
					SyncDirectory:       tt.request.SyncDirectory,
					MaxSyncFiles:        tt.request.MaxSyncFiles,
					MaxSyncTotalSize:    tt.request.MaxSyncTotalSize,
					EnvContent:          tt.request.EnvContent,
					ProjectID:           &env.project.ID,
				},
				Submitted: map[string]bool{"maxSyncFiles": tt.request.MaxSyncFiles > 0, "maxSyncTotalSize": tt.request.MaxSyncTotalSize > 0},
				Actor:     types.Actor{ID: "user-1", Username: "tester"},
			})
			require.NoError(t, err)
			require.Equal(t, "success", kit.FromPtr(created.LastSyncStatus), kit.FromPtr(created.LastSyncError))

			if tt.request.SyncDirectory {
				base, detectErr := projects.DetectComposeFile(t.Context(), "", env.projectPath)
				require.NoError(t, detectErr)
				loaded, loadErr := projects.LoadComposeProject(t.Context(), projects.LoadOptions{ComposeFile: base, ProjectName: env.project.Name})
				require.NoError(t, loadErr)
				assert.Equal(t, "nginx:alpine", loaded.Services["app"].Image)
				assert.Equal(t, "listed", kit.FromPtr(loaded.Services["app"].Environment["FROM"]))
				return
			}
			overridePath := projects.DetectComposeOverrideFile(t.Context(), env.projectPath)
			if tt.wantOverride == "" {
				assert.Empty(t, overridePath)
			} else {
				override, readErr := os.ReadFile(overridePath)
				require.NoError(t, readErr)
				assert.Equal(t, tt.wantOverride, string(override))
			}

			if tt.wantEnv != nil {
				effective, parseErr := projects.ParseProjectEnvFile(t.Context(), filepath.Join(env.projectPath, ".env"), nil)
				require.NoError(t, parseErr)
				assert.Equal(t, tt.wantEnv, effective)
			}
		})
	}
}

func TestGitOpsDeploy_ClearedSyncEnvIsRemoved(t *testing.T) {
	env := setupGitOpsBackupTestService(t)
	pushRemoteCommit(t, env.remote, env.repoURL, "seed", map[string]string{
		"apps/demo/compose.yaml": "services:\n  app:\n    image: nginx:alpine\n",
	})
	writeBackupProjectFile(t, env.projectPath, ".env", "TOKEN=keep-me\n")

	created, err := env.service.CreateSync(t.Context(), "0", SyncUpdate{
		Request: types.GitOpsSync{
			Name:         "deploy-env",
			RepositoryID: "repo-backup",
			Branch:       "main",
			ComposePath:  "apps/demo/compose.yaml",
			EnvContent:   new("SYNC_ONLY=mine\n"),
			ProjectID:    &env.project.ID,
		},
		Actor: types.Actor{ID: "user-1", Username: "tester"},
	})
	require.NoError(t, err)
	require.Equal(t, "success", kit.FromPtr(created.LastSyncStatus), kit.FromPtr(created.LastSyncError))

	_, err = env.service.UpdateSync(t.Context(), "0", created.ID, SyncUpdate{
		Request:   types.GitOpsSync{EnvContent: new("")},
		Submitted: map[string]bool{"envContent": true},
		Actor:     types.SystemUser,
	})
	require.NoError(t, err)

	result, err := env.service.PerformSync(t.Context(), SyncRequest{EnvironmentID: "0", SyncID: created.ID, Actor: types.SystemUser})
	require.NoError(t, err)
	require.True(t, result.Success, result.Message)

	effective, err := projects.ParseProjectEnvFile(t.Context(), filepath.Join(env.projectPath, ".env"), nil)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"TOKEN": "keep-me"}, effective)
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
			name:    "override path that is not yaml",
			field:   "composeOverridePath",
			request: types.GitOpsSync{ComposeOverridePath: "apps/demo/override.txt"},
		},
		{
			name:    "override path equal to the compose path",
			field:   "composeOverridePath",
			request: types.GitOpsSync{ComposeOverridePath: "apps/demo/compose.yaml"},
		},
		{
			name:    "malformed env content",
			field:   "envContent",
			request: types.GitOpsSync{EnvContent: new("BROKEN='unterminated\n")},
		},
		{
			name:    "override path on a backup sync",
			field:   "mode",
			request: types.GitOpsSync{Mode: types.GitOpsSyncModeBackup, ComposeOverridePath: "overrides/prod.yml"},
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

func TestGitOpsImport_ForwardsDeployAndLifecycleFields(t *testing.T) {
	env := setupGitOpsBackupTestService(t)
	ctx := t.Context()
	require.NoError(t, env.service.settingsService.UpdateSetting(ctx, "lifecycleEnabled", "true"))

	resp, err := env.service.ImportSyncs(ctx, "0", []types.ImportGitOpsSyncRequest{
		{
			SyncName:             "Media-Server",
			GitRepo:              "backup-remote",
			Branch:               "main",
			DockerComposePath:    "apps/demo/compose.yaml",
			SyncDirectory:        new(true),
			ProjectName:          "media-server",
			PullImageAfterSync:   new(true),
			RedeployAfterSync:    new(true),
			PreDeployScriptPath:  new("scripts/decrypt.sh"),
			PreDeployRunnerImage: new("alpine:3.20"),
			PreDeployEnv:         new("SOPS_AGE_KEY=secret\n"),
			PreDeployTimeoutSec:  new(120),
			PreDeployNetworkMode: new("bridge"),
		},
		{
			SyncName:          "plain",
			GitRepo:           "backup-remote",
			Branch:            "main",
			DockerComposePath: "apps/demo/compose.yaml",
		},
	}, types.SystemUser)
	require.NoError(t, err)
	require.Empty(t, resp.Errors)
	require.Equal(t, 2, resp.SuccessCount)

	var full, plain projectInternal.GitOpsSync
	require.NoError(t, env.db.Where("name = ?", "Media-Server").First(&full).Error)
	require.NoError(t, env.db.Where("name = ?", "plain").First(&plain).Error)

	assert.Equal(t, "media-server", full.ProjectName)
	assert.True(t, full.PullImageAfterSync)
	assert.True(t, full.RedeployAfterSync)
	assert.Equal(t, "scripts/decrypt.sh", *full.PreDeployScriptPath)
	assert.Equal(t, "alpine:3.20", *full.PreDeployRunnerImage)
	assert.Equal(t, "SOPS_AGE_KEY=secret", *full.PreDeployEnv)
	assert.Equal(t, 120, full.PreDeployTimeoutSec)
	assert.Equal(t, "bridge", full.PreDeployNetworkMode)

	assert.Equal(t, "plain", plain.ProjectName)
	assert.False(t, plain.PullImageAfterSync)
	assert.False(t, plain.RedeployAfterSync)
	assert.Nil(t, plain.PreDeployScriptPath)
	assert.Equal(t, 60, plain.PreDeployTimeoutSec)
	assert.Equal(t, "none", plain.PreDeployNetworkMode)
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
		SortParams: pagination.SortParams{Sort: "name", Order: pagination.SortAsc},
		Params:     pagination.Params{Limit: 20},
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

func TestValidateSwarmStackName(t *testing.T) {
	require.NoError(t, validateSwarmStackName("swarm_stack", "my-app"))
	require.NoError(t, validateSwarmStackName("swarm_stack", " my-app "))
	require.NoError(t, validateSwarmStackName("project", "My App"))
	require.NoError(t, validateSwarmStackName("", "My App"))

	err := validateSwarmStackName("swarm_stack", "My App")
	require.ErrorIs(t, err, common.ErrValidation)
	var fieldErr *types.FieldError
	require.ErrorAs(t, err, &fieldErr)
	require.Equal(t, "name", fieldErr.Field)
}

func setupGitOpsDeleteSwarmStackTest(t *testing.T, gate *runs.Admission) (*GitOpsSyncService, *database.DB, *[]string) {
	t.Helper()
	t.Setenv("ARCANE_SWARM_STACK_SOURCES_DIRECTORY", t.TempDir())
	svc, db, _ := setupGitOpsSyncDirectoryTestService(t, &gitOpsSyncTestScheduler{}, gate)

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

	require.NoError(t, db.Create(&projectInternal.GitOpsSync{
		ID:            "sync-swarm-stack",
		Name:          "demo-sync",
		EnvironmentID: "0",
		RepositoryID:  "repo-1",
		ComposePath:   "stack.yaml",
		ProjectName:   "demo-stack",
		TargetType:    "swarm_stack",
		SyncInterval:  60,
	}).Error)

	return svc, db, &removed
}

func TestGitOpsSyncService_DeleteSync_RemovesSwarmStack(t *testing.T) {
	svc, db, removed := setupGitOpsDeleteSwarmStackTest(t, newGitOpsAdmissionGateForTest(t))

	require.NoError(t, svc.DeleteSync(t.Context(), "0", "sync-swarm-stack", SyncDelete{RemoveStack: true}))

	assert.Equal(t, []string{"/services/svc-1"}, *removed)
	var count int64
	require.NoError(t, db.Model(&projectInternal.GitOpsSync{}).Where("id = ?", "sync-swarm-stack").Count(&count).Error)
	assert.Zero(t, count)
}

func TestGitOpsSyncService_DeleteSync_KeepsSwarmStackByDefault(t *testing.T) {
	svc, _, removed := setupGitOpsDeleteSwarmStackTest(t, newGitOpsAdmissionGateForTest(t))

	require.NoError(t, svc.DeleteSync(t.Context(), "0", "sync-swarm-stack", SyncDelete{}))

	assert.Empty(t, *removed)
}

func TestGitOpsSyncService_DeleteSync_RemoveStackWaitsForActiveSync(t *testing.T) {
	gate := newGitOpsAdmissionGateForTest(t)
	svc, _, removed := setupGitOpsDeleteSwarmStackTest(t, gate)
	lease, admitted, err := gate.TryAcquire(t.Context(), types.SchedulerAdmissionKey{Scope: gitOpsSyncAdmissionScope, ID: "sync-swarm-stack"})
	require.NoError(t, err)
	require.True(t, admitted)

	done := make(chan error, 1)
	go func() {
		done <- svc.DeleteSync(t.Context(), "0", "sync-swarm-stack", SyncDelete{RemoveStack: true})
	}()
	select {
	case deleteErr := <-done:
		require.FailNowf(t, "stack removed while a sync held admission", "%v", deleteErr)
	case <-time.After(400 * time.Millisecond):
	}

	lease.Release(t.Context())
	select {
	case deleteErr := <-done:
		require.NoError(t, deleteErr)
		assert.Equal(t, []string{"/services/svc-1"}, *removed)
	case <-time.After(5 * time.Second):
		require.FailNow(t, "delete did not run after admission was released")
	}
}

func writeOrRemoveProjectFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for relative, content := range files {
		if content == "" {
			require.NoError(t, os.Remove(filepath.Join(root, filepath.FromSlash(relative))))
			continue
		}
		writeBackupProjectFile(t, root, relative, content)
	}
}

func assertFileContents(t *testing.T, root string, want map[string]string) {
	t.Helper()
	for relative, content := range want {
		target := filepath.Join(root, filepath.FromSlash(relative))
		if content == "" {
			assert.FileNotExists(t, target, relative)
			continue
		}
		got, err := os.ReadFile(target)
		require.NoError(t, err, relative)
		assert.Equal(t, content, string(got), relative)
	}
}

func assertExecutableFiles(t *testing.T, relatives []string, roots ...string) {
	t.Helper()
	for _, relative := range relatives {
		for _, root := range roots {
			info, err := os.Stat(filepath.Join(root, filepath.FromSlash(relative)))
			require.NoError(t, err, relative)
			assert.NotZero(t, info.Mode().Perm()&0o111, root+": "+relative)
		}
	}
}

func TestGitOpsBidirectional_RunMergesPerFile(t *testing.T) {
	originalCompose := "services:\n  app:\n    image: nginx:1.27-alpine\n"
	remoteCompose := "services:\n  app:\n    image: nginx:1.28-alpine\n"
	localCompose := "services:\n  app:\n    image: nginx:1.29-alpine\n"

	tests := []struct {
		wantErr          error
		seedRemote       map[string]string
		remote           map[string]string
		local            map[string]string
		wantLocal        map[string]string
		wantRemote       map[string]string
		name             string
		remoteExecutable []string
		localExecutable  []string
		wantExecutable   []string
		syncDirectory    bool
		wantConflict     bool
		wantNewHead      bool
	}{
		{
			name:       "nothing changed",
			wantLocal:  map[string]string{"compose.yaml": originalCompose, "config/app.conf": "a = 1\n"},
			wantRemote: map[string]string{"compose.yaml": originalCompose, "config/app.conf": "a = 1\n"},
		},
		{
			name:       "remote compose edit is pulled",
			remote:     map[string]string{"compose.yaml": remoteCompose},
			wantLocal:  map[string]string{"compose.yaml": remoteCompose},
			wantRemote: map[string]string{"compose.yaml": remoteCompose},
		},
		{
			name:       "remote edit to a non-compose pushed file is pulled",
			remote:     map[string]string{"config/app.conf": "a = 2\n"},
			wantLocal:  map[string]string{"config/app.conf": "a = 2\n", "compose.yaml": originalCompose},
			wantRemote: map[string]string{"config/app.conf": "a = 2\n"},
		},
		{
			name:       "remote file added in a pushed directory is pulled",
			remote:     map[string]string{"config/new.conf": "n = 1\n"},
			wantLocal:  map[string]string{"config/new.conf": "n = 1\n"},
			wantRemote: map[string]string{"config/new.conf": "n = 1\n"},
		},
		{
			name:       "remote deletion of an unchanged file is applied locally",
			remote:     map[string]string{"config/extra.conf": ""},
			wantLocal:  map[string]string{"config/extra.conf": "", "config/app.conf": "a = 1\n"},
			wantRemote: map[string]string{"config/extra.conf": ""},
		},
		{
			name:        "local edit is pushed",
			local:       map[string]string{"compose.yaml": localCompose},
			wantLocal:   map[string]string{"compose.yaml": localCompose},
			wantRemote:  map[string]string{"compose.yaml": localCompose},
			wantNewHead: true,
		},
		{
			name:        "disjoint edits merge both ways",
			remote:      map[string]string{"config/app.conf": "a = 2\n"},
			local:       map[string]string{"compose.yaml": localCompose},
			wantLocal:   map[string]string{"compose.yaml": localCompose, "config/app.conf": "a = 2\n"},
			wantRemote:  map[string]string{"compose.yaml": localCompose, "config/app.conf": "a = 2\n"},
			wantNewHead: true,
		},
		{
			name:       "identical edits on both sides are not a conflict",
			remote:     map[string]string{"config/app.conf": "a = 2\n"},
			local:      map[string]string{"config/app.conf": "a = 2\n"},
			wantLocal:  map[string]string{"config/app.conf": "a = 2\n"},
			wantRemote: map[string]string{"config/app.conf": "a = 2\n"},
		},
		{
			name:         "same-file edits stop with a conflict",
			remote:       map[string]string{"config/app.conf": "a = 2\n", "compose.yaml": remoteCompose},
			local:        map[string]string{"config/app.conf": "a = 3\n"},
			wantErr:      common.ErrConflict,
			wantLocal:    map[string]string{"config/app.conf": "a = 3\n", "compose.yaml": originalCompose},
			wantRemote:   map[string]string{"config/app.conf": "a = 2\n", "compose.yaml": remoteCompose},
			wantConflict: true,
		},
		{
			name:         "local delete against a remote edit stops with a conflict",
			remote:       map[string]string{"config/extra.conf": "b = 2\n"},
			local:        map[string]string{"config/extra.conf": ""},
			wantErr:      common.ErrConflict,
			wantLocal:    map[string]string{"config/extra.conf": ""},
			wantRemote:   map[string]string{"config/extra.conf": "b = 2\n"},
			wantConflict: true,
		},
		{
			name:         "local edit against a remote delete stops with a conflict",
			remote:       map[string]string{"config/extra.conf": ""},
			local:        map[string]string{"config/extra.conf": "b = 3\n"},
			wantErr:      common.ErrConflict,
			wantLocal:    map[string]string{"config/extra.conf": "b = 3\n"},
			wantRemote:   map[string]string{"config/extra.conf": ""},
			wantConflict: true,
		},
		{
			name:       "remote file outside the pushed scope is left alone",
			remote:     map[string]string{"docs/readme.md": "docs\n"},
			wantLocal:  map[string]string{"docs/readme.md": ""},
			wantRemote: map[string]string{"docs/readme.md": "docs\n"},
		},
		{
			name:          "directory sync pulls a remote file outside the selected paths",
			syncDirectory: true,
			remote:        map[string]string{"docs/readme.md": "docs\n"},
			wantLocal:     map[string]string{"docs/readme.md": "docs\n"},
			wantRemote:    map[string]string{"docs/readme.md": "docs\n"},
		},
		{
			name:          "directory sync merges disjoint edits both ways",
			syncDirectory: true,
			remote:        map[string]string{"docs/readme.md": "docs\n", "compose.yaml": remoteCompose},
			local:         map[string]string{"config/app.conf": "a = 3\n"},
			wantLocal:     map[string]string{"docs/readme.md": "docs\n", "compose.yaml": remoteCompose, "config/app.conf": "a = 3\n"},
			wantRemote:    map[string]string{"docs/readme.md": "docs\n", "compose.yaml": remoteCompose, "config/app.conf": "a = 3\n"},
			wantNewHead:   true,
		},
		{
			name:          "directory sync same-file edits stop with a conflict",
			syncDirectory: true,
			remote:        map[string]string{"compose.yaml": remoteCompose},
			local:         map[string]string{"compose.yaml": localCompose},
			wantErr:       common.ErrConflict,
			wantLocal:     map[string]string{"compose.yaml": localCompose},
			wantRemote:    map[string]string{"compose.yaml": remoteCompose},
			wantConflict:  true,
		},
		{
			name:          "directory sync never pulls a committed env file",
			syncDirectory: true,
			remote:        map[string]string{".env": "TOKEN=from-git\n", "config/app.conf": "a = 2\n"},
			wantLocal:     map[string]string{"config/app.conf": "a = 2\n"},
			wantRemote:    map[string]string{".env": "TOKEN=from-git\n"},
		},
		{
			name:             "remote executable bit is pulled",
			remote:           map[string]string{"config/app.conf": "a = 1\n"},
			remoteExecutable: []string{"config/app.conf"},
			wantLocal:        map[string]string{"config/app.conf": "a = 1\n"},
			wantExecutable:   []string{"config/app.conf"},
		},
		{
			name:            "local executable bit is pushed",
			localExecutable: []string{"config/app.conf"},
			wantLocal:       map[string]string{"config/app.conf": "a = 1\n"},
			wantExecutable:  []string{"config/app.conf"},
			wantNewHead:     true,
		},
		{
			name:       "first run merges an occupied repository folder per file",
			seedRemote: map[string]string{"compose.yaml": originalCompose, "config/new.conf": "n = 1\n"},
			wantLocal:  map[string]string{"compose.yaml": originalCompose, "config/app.conf": "a = 1\n", "config/new.conf": "n = 1\n"},
			wantRemote: map[string]string{"compose.yaml": originalCompose, "config/app.conf": "a = 1\n", "config/new.conf": "n = 1\n"},
		},
		{
			name:         "first run stops on a file that differs in an occupied repository folder",
			seedRemote:   map[string]string{"compose.yaml": remoteCompose, "config/new.conf": "n = 1\n"},
			wantErr:      common.ErrConflict,
			wantLocal:    map[string]string{"compose.yaml": originalCompose, "config/new.conf": ""},
			wantRemote:   map[string]string{"compose.yaml": remoteCompose, "config/app.conf": ""},
			wantConflict: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			env := setupGitOpsBackupTestService(t)
			writeBackupProjectFile(t, env.projectPath, ".env", "TOKEN=secret\n")
			writeBackupProjectFile(t, env.projectPath, "config/app.conf", "a = 1\n")
			writeBackupProjectFile(t, env.projectPath, "config/extra.conf", "b = 1\n")
			writeBackupProjectFile(t, env.projectPath, "notes/local.txt", "local only\n")
			if len(test.seedRemote) > 0 {
				pushRemoteBackupFiles(t, env, "existing files", test.seedRemote, nil)
			}

			syncRecord := env.createBackup(t, types.GitOpsSync{
				Mode:          types.GitOpsSyncModeBidirectional,
				BackupPaths:   []string{"compose.yaml", "config"},
				SyncDirectory: test.syncDirectory,
			})
			require.Equal(t, kit.Ternary(test.wantConflict && len(test.seedRemote) > 0, backup.BackupStatusConflict, "success"), kit.FromPtr(env.reload(t, syncRecord.ID).LastSyncStatus))

			if len(test.remote) > 0 {
				pushRemoteBackupFiles(t, env, "edited in git", test.remote, test.remoteExecutable)
			}
			writeOrRemoveProjectFiles(t, env.projectPath, test.local)
			for _, relative := range test.localExecutable {
				require.NoError(t, os.Chmod(filepath.Join(env.projectPath, filepath.FromSlash(relative)), 0o755))
			}
			headBefore := env.remoteHead(t)

			result, err := env.service.PerformSync(t.Context(), SyncRequest{
				EnvironmentID: "0",
				SyncID:        syncRecord.ID,
				Actor:         types.SystemUser,
			})
			if test.wantErr != nil {
				require.ErrorIs(t, err, test.wantErr)
			} else {
				require.NoError(t, err)
				assert.True(t, result.Success)
			}

			assertFileContents(t, env.projectPath, test.wantLocal)
			assertFileContents(t, env.projectPath, map[string]string{"notes/local.txt": "local only\n"})
			envFile, err := os.ReadFile(filepath.Join(env.projectPath, ".env"))
			require.NoError(t, err)
			assert.Contains(t, string(envFile), "TOKEN=secret")
			assert.NotContains(t, string(envFile), "from-git")

			repoPath := env.checkoutRemote(t)
			assertFileContents(t, filepath.Join(repoPath, "backups", "demo"), test.wantRemote)
			assert.FileNotExists(t, filepath.Join(repoPath, "backups", "demo", "notes", "local.txt"))
			if test.remote[".env"] == "" {
				assert.FileNotExists(t, filepath.Join(repoPath, "backups", "demo", ".env"))
			}
			assert.Equal(t, test.wantNewHead, env.remoteHead(t) != headBefore)
			assertExecutableFiles(t, test.wantExecutable, env.projectPath, filepath.Join(repoPath, "backups", "demo"))

			stored := env.reload(t, syncRecord.ID)
			assert.Equal(t, test.wantConflict, stored.BackupConflict)
			assert.False(t, stored.PendingRedeploy)
			assert.False(t, stored.BackupPending)
			assert.Equal(t, kit.Ternary(test.wantConflict, types.GitOpsBackupStateNeedsAttention, types.GitOpsBackupStateBackedUp), stored.BackupState())
			var project projectInternal.Project
			require.NoError(t, env.db.Where("id = ?", env.project.ID).First(&project).Error)
			assert.Equal(t, env.projectPath, project.Path)
			assert.Equal(t, syncRecord.ID, kit.FromPtr(project.GitOpsManagedBy))

			if test.wantErr != nil {
				return
			}
			headAfter := env.remoteHead(t)
			rerun, err := env.service.PerformSync(t.Context(), SyncRequest{
				EnvironmentID: "0",
				SyncID:        syncRecord.ID,
				Actor:         types.SystemUser,
			})
			require.NoError(t, err, "second run")
			assert.True(t, rerun.Success, "second run")
			assert.Equal(t, headAfter, env.remoteHead(t), "second run")
		})
	}
}

func TestGitOpsBidirectional_ReplansWhenRemoteChangesAfterPull(t *testing.T) {
	for _, test := range []struct {
		remote   map[string]string
		name     string
		conflict bool
	}{
		{name: "disjoint edits", remote: map[string]string{"app.conf": "second\n"}},
		{name: "conflict after pull", remote: map[string]string{"compose.yaml": "services: {}\n"}, conflict: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			env := setupGitOpsBackupTestService(t)
			writeBackupProjectFile(t, env.projectPath, "app.conf", "initial\n")
			record := env.createBackup(t, types.GitOpsSync{
				Mode:              types.GitOpsSyncModeBidirectional,
				BackupPaths:       []string{"app.conf"},
				RedeployAfterSync: test.conflict,
			})
			pushRemoteBackupFiles(t, env, "first edit", map[string]string{"app.conf": "first\n"}, nil)
			pulledCommit := env.remoteHead(t)
			compose := "services:\n  app:\n    image: nginx:1.29-alpine\n"
			writeBackupProjectFile(t, env.projectPath, "compose.yaml", compose)

			var once sync.Once
			require.NoError(t, env.db.Callback().Update().After("gorm:update").Register("test:advance_remote", func(tx *gorm.DB) {
				updates, _ := tx.Statement.Dest.(map[string]any)
				if updates["last_sync_status"] == backup.BackupStatusRunning {
					once.Do(func() {
						pushRemoteBackupFiles(t, env, "second edit", test.remote, nil)
					})
				}
			}))

			result, err := env.service.PerformSync(t.Context(), SyncRequest{
				EnvironmentID: "0",
				SyncID:        record.ID,
				Actor:         types.SystemUser,
			})
			if test.conflict {
				assert.ErrorIs(t, err, common.ErrConflict)
				// The fixture has no Docker daemon, so a redeploy attempt returns this error.
				assert.ErrorIs(t, err, common.ErrRedeployAfterSyncFailed)
				assert.Equal(t, pulledCommit, kit.FromPtr(env.reload(t, record.ID).LastSyncCommit))
				assertFileContents(t, env.projectPath, map[string]string{"app.conf": "first\n", "compose.yaml": compose})
				return
			}
			require.NoError(t, err)
			require.True(t, result.Success)
			want := map[string]string{"app.conf": "second\n", "compose.yaml": compose}
			assertFileContents(t, env.projectPath, want)
			assertFileContents(t, filepath.Join(env.checkoutRemote(t), "backups", "demo"), want)
			assert.Equal(t, env.remoteHead(t), kit.FromPtr(env.reload(t, record.ID).LastSyncCommit))
		})
	}
}

func TestGitOpsBidirectional_DirectorySyncPushesEditsToPulledFiles(t *testing.T) {
	env := setupGitOpsBackupTestService(t)
	syncRecord := env.createBackup(t, types.GitOpsSync{
		Mode:          types.GitOpsSyncModeBidirectional,
		SyncDirectory: true,
	})
	pushRemoteCommit(t, env.remote, env.repoURL, "add docs", map[string]string{"backups/demo/docs/readme.md": "docs\n"})

	for _, step := range []struct {
		local      map[string]string
		wantRemote string
		name       string
	}{
		{name: "pull the new remote file", wantRemote: "docs\n"},
		{name: "push a local edit to it", local: map[string]string{"docs/readme.md": "edited\n"}, wantRemote: "edited\n"},
	} {
		writeOrRemoveProjectFiles(t, env.projectPath, step.local)
		_, err := env.service.PerformSync(t.Context(), SyncRequest{
			EnvironmentID: "0",
			SyncID:        syncRecord.ID,
			Actor:         types.SystemUser,
		})
		require.NoError(t, err, step.name)
		assertFileContents(t, filepath.Join(env.checkoutRemote(t), "backups", "demo"), map[string]string{"docs/readme.md": step.wantRemote})
		assertFileContents(t, env.projectPath, map[string]string{"docs/readme.md": step.wantRemote})
	}
}

func TestGitOpsBidirectional_ConflictResolves(t *testing.T) {
	remoteCompose := "services:\n  app:\n    image: nginx:1.28-alpine\n"
	localCompose := "services:\n  app:\n    image: nginx:1.29-alpine\n"

	tests := []struct {
		name        string
		strategy    string
		wantCompose string
	}{
		{name: "use arcane", strategy: types.GitOpsBackupConflictUseArcane, wantCompose: localCompose},
		{name: "use repository", strategy: types.GitOpsBackupConflictUseRepository, wantCompose: remoteCompose},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			env := setupGitOpsBackupTestService(t)
			writeBackupProjectFile(t, env.projectPath, "config/app.conf", "a = 1\n")
			writeBackupProjectFile(t, env.projectPath, "config/extra.conf", "b = 1\n")
			writeBackupProjectFile(t, env.projectPath, "config/local.conf", "l = 1\n")
			syncRecord := env.createBackup(t, types.GitOpsSync{
				Mode:        types.GitOpsSyncModeBidirectional,
				BackupPaths: []string{"compose.yaml", "config"},
			})

			pushRemoteCommit(t, env.remote, env.repoURL, "edited in git", map[string]string{
				"backups/demo/compose.yaml":      remoteCompose,
				"backups/demo/config/app.conf":   "a = 2\n",
				"backups/demo/config/extra.conf": "",
			})
			writeBackupProjectFile(t, env.projectPath, "compose.yaml", localCompose)
			writeBackupProjectFile(t, env.projectPath, "config/local.conf", "l = 2\n")

			_, err := env.service.PerformSync(t.Context(), SyncRequest{
				EnvironmentID: "0",
				SyncID:        syncRecord.ID,
				Actor:         types.SystemUser,
			})
			require.ErrorIs(t, err, common.ErrConflict)
			assert.Equal(t, types.GitOpsBackupStateNeedsAttention, env.reload(t, syncRecord.ID).BackupState())

			preview, err := env.service.PreviewBackup(t.Context(), "0", syncRecord.ID)
			require.NoError(t, err)
			assert.Equal(t, backup.BackupPreviewConflict, preview.State)
			assert.Equal(t, []types.GitOpsBackupFileChange{{Path: "compose.yaml", Change: backup.BackupChangeModified}}, preview.Conflicts)

			result, err := env.service.ResolveBackupConflict(t.Context(), "0", syncRecord.ID, types.GitOpsResolveBackupConflictRequest{
				Strategy: test.strategy,
			}, types.SystemUser)
			require.NoError(t, err)
			require.True(t, result.Success)
			assert.Equal(t, types.GitOpsBackupStateBackedUp, env.reload(t, syncRecord.ID).BackupState())

			want := map[string]string{
				"compose.yaml":      test.wantCompose,
				"config/app.conf":   "a = 2\n",
				"config/extra.conf": "",
				"config/local.conf": "l = 2\n",
			}
			assertFileContents(t, env.projectPath, want)
			assertFileContents(t, filepath.Join(env.checkoutRemote(t), "backups", "demo"), want)

			headAfter := env.remoteHead(t)
			_, err = env.service.PerformSync(t.Context(), SyncRequest{
				EnvironmentID: "0",
				SyncID:        syncRecord.ID,
				Actor:         types.SystemUser,
			})
			require.NoError(t, err, "second run")
			assert.Equal(t, headAfter, env.remoteHead(t), "second run")
		})
	}
}

func TestGitOpsBidirectional_OccupiesDeployAndBackupSlots(t *testing.T) {
	tests := []struct {
		wantErr error
		name    string
		first   types.GitOpsSync
		second  types.GitOpsSync
	}{
		{
			name:    "swarm target is rejected",
			second:  types.GitOpsSync{Mode: types.GitOpsSyncModeBidirectional, TargetType: "swarm_stack"},
			wantErr: common.ErrValidation,
		},
		{
			name:    "bidirectional after a backup",
			first:   types.GitOpsSync{Mode: types.GitOpsSyncModeBackup},
			second:  types.GitOpsSync{Mode: types.GitOpsSyncModeBidirectional, BackupDirectory: "backups/other"},
			wantErr: common.ErrConflict,
		},
		{
			name:    "backup after a bidirectional sync",
			first:   types.GitOpsSync{Mode: types.GitOpsSyncModeBidirectional},
			second:  types.GitOpsSync{Mode: types.GitOpsSyncModeBackup, BackupDirectory: "backups/other"},
			wantErr: common.ErrConflict,
		},
		{
			name:    "deploy after a bidirectional sync",
			first:   types.GitOpsSync{Mode: types.GitOpsSyncModeBidirectional},
			second:  types.GitOpsSync{Mode: types.GitOpsSyncModeDeploy, ComposePath: "backups/demo/compose.yaml"},
			wantErr: common.ErrConflict,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			env := setupGitOpsBackupTestService(t)
			if test.first.Mode != "" {
				env.createBackup(t, test.first)
			}
			_, err := env.service.CreateSync(t.Context(), "0", SyncUpdate{
				Request: types.GitOpsSync{
					Name:            "second",
					RepositoryID:    "repo-backup",
					Branch:          "main",
					Mode:            test.second.Mode,
					TargetType:      test.second.TargetType,
					ComposePath:     test.second.ComposePath,
					ProjectID:       &env.project.ID,
					BackupDirectory: test.second.BackupDirectory,
				},
				Actor: types.SystemUser,
			})
			require.ErrorIs(t, err, test.wantErr)
		})
	}
}

func TestGitOpsBidirectional_CountsAndFilters(t *testing.T) {
	env := setupGitOpsBackupTestService(t)
	syncRecord := env.createBackup(t, types.GitOpsSync{Mode: types.GitOpsSyncModeBidirectional})

	syncQueries := 0
	countQuery := func(tx *gorm.DB) {
		if tx.Statement.Table == syncRecord.TableName() {
			syncQueries++
		}
	}
	require.NoError(t, env.db.Callback().Row().Before("gorm:row").Register("count_sync_rows", countQuery))
	require.NoError(t, env.db.Callback().Query().Before("gorm:query").Register("count_sync_queries", countQuery))

	syncs, page, counts, err := env.service.GetSyncsPaginated(t.Context(), "0", pagination.QueryParams{
		Filters: map[string]string{"mode": types.GitOpsSyncModeBidirectional},
		Params:  pagination.Params{Limit: 20},
	})
	require.NoError(t, err)
	assert.Equal(t, 2, syncQueries, "one status aggregate and one page query")
	assert.Equal(t, pagination.Response{
		TotalPages:   1,
		TotalItems:   1,
		CurrentPage:  1,
		ItemsPerPage: 20,
	}, page)
	require.Len(t, syncs, 1)
	assert.Equal(t, syncRecord.ID, syncs[0].ID)
	assert.Equal(t, types.GitOpsSyncCounts{
		TotalSyncs:         1,
		ActiveSyncs:        1,
		SuccessfulSyncs:    1,
		BidirectionalSyncs: 1,
	}, counts)
}

func TestGitOpsSync_StorageLimitsApplyToExistingDirectorySync(t *testing.T) {
	ctx := t.Context()
	t.Setenv("ARCANE_GIT_SYNC_MAX_FILES", "")
	env := setupGitOpsBackupTestService(t)
	pushRemoteCommit(t, env.remote, env.repoURL, "seed", map[string]string{
		"app/compose.yaml": "services:\n  app:\n    image: nginx:alpine\n",
		"app/notes.txt":    "synced\n",
	})
	require.NoError(t, env.service.settingsService.UpdateSettings(ctx, types.SettingsUpdate{"gitSyncMaxFiles": "1"}))
	created, err := env.service.CreateSync(ctx, "0", SyncUpdate{
		Request: types.GitOpsSync{
			Name:          "limited",
			RepositoryID:  "repo-backup",
			Branch:        "main",
			ComposePath:   "app/compose.yaml",
			SyncDirectory: true,
			ProjectID:     &env.project.ID,
		},
		Actor: types.SystemUser,
	})
	require.NoError(t, err)
	require.Contains(t, kit.FromPtr(created.LastSyncError), "file count limit exceeded (max 1 files)")

	require.NoError(t, env.service.settingsService.UpdateSettings(ctx, types.SettingsUpdate{"gitSyncMaxFiles": "10000"}))
	_, err = env.service.PerformSync(ctx, SyncRequest{EnvironmentID: "0", SyncID: created.ID, Actor: types.SystemUser})
	require.NoError(t, err)
	assertFileContents(t, env.projectPath, map[string]string{"notes.txt": "synced\n"})
	require.Equal(t, 1, env.reload(t, created.ID).MaxSyncFiles)
}

func TestGitOpsCreateSync_LinksExistingProjectInEveryMode(t *testing.T) {
	remoteCompose := "services:\n  app:\n    image: nginx:1.28-alpine\n"
	tests := []struct {
		name        string
		wantCompose string
		request     types.GitOpsSync
		wantManaged bool
	}{
		{
			name:        "deploy",
			request:     types.GitOpsSync{Mode: types.GitOpsSyncModeDeploy, ComposePath: "apps/demo/compose.yaml"},
			wantCompose: remoteCompose,
			wantManaged: true,
		},
		{
			name:        "deploy directory",
			request:     types.GitOpsSync{Mode: types.GitOpsSyncModeDeploy, ComposePath: "apps/demo/compose.yaml", SyncDirectory: true},
			wantCompose: remoteCompose,
			wantManaged: true,
		},
		{
			name:        "backup",
			request:     types.GitOpsSync{Mode: types.GitOpsSyncModeBackup, BackupDirectory: "backups/demo"},
			wantCompose: "services:\n  app:\n    image: nginx:1.27-alpine\n",
		},
		{
			name:        "bidirectional",
			request:     types.GitOpsSync{Mode: types.GitOpsSyncModeBidirectional, BackupDirectory: "backups/demo"},
			wantCompose: "services:\n  app:\n    image: nginx:1.27-alpine\n",
			wantManaged: true,
		},
		{
			name:        "bidirectional directory",
			request:     types.GitOpsSync{Mode: types.GitOpsSyncModeBidirectional, BackupDirectory: "backups/demo", SyncDirectory: true},
			wantCompose: "services:\n  app:\n    image: nginx:1.27-alpine\n",
			wantManaged: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			env := setupGitOpsBackupTestService(t)
			pushRemoteCommit(t, env.remote, env.repoURL, "seed", map[string]string{"apps/demo/compose.yaml": remoteCompose})
			writeBackupProjectFile(t, env.projectPath, "notes/local.txt", "local only\n")

			created, err := env.service.CreateSync(t.Context(), "0", SyncUpdate{
				Request: types.GitOpsSync{
					Name:            "existing-" + test.request.Mode,
					RepositoryID:    "repo-backup",
					Branch:          "main",
					Mode:            test.request.Mode,
					ComposePath:     test.request.ComposePath,
					SyncDirectory:   test.request.SyncDirectory,
					BackupDirectory: test.request.BackupDirectory,
					ProjectID:       &env.project.ID,
				},
				Actor: types.SystemUser,
			})
			require.NoError(t, err)
			assert.Equal(t, env.project.ID, kit.FromPtr(created.ProjectID))
			assert.Equal(t, env.project.Name, created.ProjectName)
			assert.Equal(t, "success", kit.FromPtr(env.reload(t, created.ID).LastSyncStatus))

			var stored []projectInternal.Project
			require.NoError(t, env.db.Find(&stored).Error)
			require.Len(t, stored, 1)
			assert.Equal(t, env.projectPath, stored[0].Path)
			assert.Equal(t, kit.Ternary(test.wantManaged, created.ID, ""), kit.FromPtr(stored[0].GitOpsManagedBy))
			assertFileContents(t, env.projectPath, map[string]string{
				"compose.yaml":    test.wantCompose,
				"notes/local.txt": "local only\n",
			})
		})
	}
}

func TestGitOpsBidirectional_BranchSwitchPullsDescendantBranch(t *testing.T) {
	env := setupGitOpsBackupTestService(t)
	syncRecord := env.createBackup(t, types.GitOpsSync{Mode: types.GitOpsSyncModeBidirectional})

	remoteCompose := "services:\n  app:\n    image: nginx:1.28-alpine\n"
	auth := git.AuthConfig{AuthType: "none"}
	checkout, err := env.remote.CheckoutForWrite(t.Context(), env.repoURL, "feature", auth, 1)
	require.NoError(t, err)
	defer env.remote.DiscardCheckout(t.Context(), checkout)
	_, _, err = env.remote.CommitAndPush(t.Context(), checkout, git.CommitRequest{
		Message:     "edited on feature",
		AuthorName:  "Other",
		AuthorEmail: "other@localhost",
		Files:       []git.CommitFile{{Path: "backups/demo/compose.yaml", Content: []byte(remoteCompose)}},
	}, auth)
	require.NoError(t, err)

	_, err = env.service.UpdateSync(t.Context(), "0", syncRecord.ID, SyncUpdate{
		Request:   types.GitOpsSync{Branch: "feature"},
		Submitted: map[string]bool{"branch": true},
		Actor:     types.SystemUser,
	})
	require.NoError(t, err)

	_, err = env.service.PerformSync(t.Context(), SyncRequest{
		EnvironmentID: "0",
		SyncID:        syncRecord.ID,
		Actor:         types.SystemUser,
	})
	require.NoError(t, err)
	assertFileContents(t, env.projectPath, map[string]string{"compose.yaml": remoteCompose})
}

func TestGitOpsBidirectional_BranchSwitchFailurePreservesBaseline(t *testing.T) {
	env := setupGitOpsBackupTestService(t)
	syncRecord := env.createBackup(t, types.GitOpsSync{Mode: types.GitOpsSyncModeBidirectional})
	before := env.reload(t, syncRecord.ID)
	require.NotNil(t, before.LastBackupSnapshot)
	require.Equal(t, "main", before.Branch)

	// Transient remote failure: unreachable repository fails the branch switch without wiping the baseline.
	require.NoError(t, env.db.Model(&gitrepoInternal.GitRepository{}).
		Where("id = ?", "repo-backup").
		Update("url", env.repoURL+"/missing.git").Error)

	_, err := env.service.UpdateSync(t.Context(), "0", syncRecord.ID, SyncUpdate{
		Request:   types.GitOpsSync{Branch: "feature"},
		Submitted: map[string]bool{"branch": true},
		Actor:     types.SystemUser,
	})
	require.ErrorIs(t, err, common.ErrUnavailable)

	afterUnavailable := env.reload(t, syncRecord.ID)
	assert.Equal(t, "main", afterUnavailable.Branch)
	assert.Equal(t, before.LastBackupSnapshot, afterUnavailable.LastBackupSnapshot)

	// Context cancellation during remote check fails the branch switch without wiping the baseline.
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)

	require.NoError(t, env.db.Model(&gitrepoInternal.GitRepository{}).
		Where("id = ?", "repo-backup").
		Update("url", "git://"+ln.Addr().String()+"/backups.git").Error)

	updateCtx, cancelUpdate := context.WithCancel(t.Context())
	defer cancelUpdate()

	defer func() { _ = ln.Close() }()

	// The connection stays open so only cancellation can end the remote call.
	returned := make(chan struct{})
	stoppedByCancel := make(chan bool, 1)
	go func() {
		conn, acceptErr := ln.Accept()
		if acceptErr != nil {
			stoppedByCancel <- false
			return
		}
		defer func() { _ = conn.Close() }()
		cancelUpdate()
		select {
		case <-returned:
			stoppedByCancel <- true
		case <-time.After(10 * time.Second):
			stoppedByCancel <- false
		}
	}()

	_, err = env.service.UpdateSync(updateCtx, "0", syncRecord.ID, SyncUpdate{
		Request:   types.GitOpsSync{Branch: "feature"},
		Submitted: map[string]bool{"branch": true},
		Actor:     types.SystemUser,
	})
	close(returned)
	require.True(t, <-stoppedByCancel, "update should return on cancellation while the remote is still connected")
	require.ErrorIs(t, err, common.ErrTimeout)

	afterCancel := env.reload(t, syncRecord.ID)
	assert.Equal(t, "main", afterCancel.Branch)
	assert.Equal(t, before.LastBackupSnapshot, afterCancel.LastBackupSnapshot)
}

func TestGitOpsBidirectional_RedeploysAfterLocalComposeEditPush(t *testing.T) {
	env := setupGitOpsBackupTestService(t)
	syncRecord := env.createBackup(t, types.GitOpsSync{
		Mode:              types.GitOpsSyncModeBidirectional,
		RedeployAfterSync: true,
	})
	initial := env.reload(t, syncRecord.ID)
	require.Equal(t, "success", kit.FromPtr(initial.LastSyncStatus))
	assert.False(t, initial.PendingRedeploy)

	// No changes since initial sync: does not trigger a redeploy.
	headBefore := env.remoteHead(t)
	noop, err := env.service.PerformSync(t.Context(), SyncRequest{
		EnvironmentID: "0",
		SyncID:        syncRecord.ID,
		Actor:         types.SystemUser,
	})
	require.NoError(t, err)
	assert.True(t, noop.Success)
	assert.Equal(t, headBefore, env.remoteHead(t))
	assert.False(t, env.reload(t, syncRecord.ID).PendingRedeploy)

	// Editing the compose file in Arcane pushes the change and attempts to redeploy.
	updatedCompose := "services:\n  app:\n    image: nginx:1.29-alpine\n"
	writeBackupProjectFile(t, env.projectPath, "compose.yaml", updatedCompose)

	result, err := env.service.PerformSync(t.Context(), SyncRequest{
		EnvironmentID: "0",
		SyncID:        syncRecord.ID,
		Actor:         types.SystemUser,
	})
	require.ErrorIs(t, err, common.ErrRedeployAfterSyncFailed)
	assert.False(t, result.Success)
	assert.NotEqual(t, headBefore, env.remoteHead(t))
	assertFileContents(t, filepath.Join(env.checkoutRemote(t), "backups", "demo"), map[string]string{
		"compose.yaml": updatedCompose,
	})

	stored := env.reload(t, syncRecord.ID)
	assert.True(t, stored.PendingRedeploy)
	assert.Equal(t, "failed", kit.FromPtr(stored.LastSyncStatus))
	assert.False(t, stored.BackupPending)
}

func TestGitOpsSync_RedeployPolicyNeverSkipsRedeploy(t *testing.T) {
	env := setupGitOpsBackupTestService(t)

	// Mark the project as running in the DB so a default ("running") policy would attempt a redeploy.
	require.NoError(t, env.db.Model(&projectInternal.Project{}).Where("id = ?", env.project.ID).Update("status", projectInternal.ProjectStatusRunning).Error)

	// Conflicting redeployPolicy + redeployAfterSync is rejected.
	_, err := env.service.CreateSync(t.Context(), "0", SyncUpdate{
		Request: types.GitOpsSync{
			Name:              "conflict-sync",
			RepositoryID:      "repo-backup",
			Branch:            "main",
			ComposePath:       "apps/demo/compose.yaml",
			RedeployPolicy:    types.GitOpsRedeployPolicyNever,
			RedeployAfterSync: true,
		},
		Submitted: map[string]bool{"redeployPolicy": true, "redeployAfterSync": true},
		Actor:     types.SystemUser,
	})
	require.ErrorIs(t, err, common.ErrValidation)

	// Swarm stacks do not support files-only redeploy policy.
	_, err = env.service.CreateSync(t.Context(), "0", SyncUpdate{
		Request: types.GitOpsSync{
			Name:           "stack-files-only",
			RepositoryID:   "repo-backup",
			Branch:         "main",
			ComposePath:    "apps/demo/compose.yaml",
			TargetType:     "swarm_stack",
			RedeployPolicy: types.GitOpsRedeployPolicyNever,
		},
		Submitted: map[string]bool{"redeployPolicy": true},
		Actor:     types.SystemUser,
	})
	require.ErrorIs(t, err, common.ErrValidation)

	// Empty redeployPolicy alongside redeployAfterSync: true resolves to "always" instead of conflicting.
	resolved, err := resolveRedeployPolicy(
		types.GitOpsSync{RedeployPolicy: "", RedeployAfterSync: true},
		map[string]bool{"redeployPolicy": true, "redeployAfterSync": true},
		"",
	)
	require.NoError(t, err)
	assert.Equal(t, types.GitOpsRedeployPolicyAlways, resolved)

	// Incoming repository-side change with redeployPolicy: "never" updates project files without redeploying.
	syncRecord := env.createBackup(t, types.GitOpsSync{
		Mode:           types.GitOpsSyncModeBidirectional,
		RedeployPolicy: types.GitOpsRedeployPolicyNever,
	})
	require.Equal(t, types.GitOpsRedeployPolicyNever, syncRecord.RedeployPolicy)
	assert.False(t, syncRecord.RedeployAfterSync)

	remoteCompose := "services:\n  app:\n    image: nginx:1.29-alpine\n"
	pushRemoteBackupFiles(t, env, "update compose from git", map[string]string{
		"compose.yaml": remoteCompose,
	}, nil)

	result, err := env.service.PerformSync(t.Context(), SyncRequest{
		EnvironmentID: "0",
		SyncID:        syncRecord.ID,
		Actor:         types.SystemUser,
	})
	require.NoError(t, err)
	assert.True(t, result.Success)
	assertFileContents(t, env.projectPath, map[string]string{
		"compose.yaml": remoteCompose,
	})

	stored := env.reload(t, syncRecord.ID)
	assert.False(t, stored.PendingRedeploy)
	assert.Equal(t, "success", kit.FromPtr(stored.LastSyncStatus))
	assert.Equal(t, types.GitOpsRedeployPolicyNever, stored.RedeployPolicy)
}
