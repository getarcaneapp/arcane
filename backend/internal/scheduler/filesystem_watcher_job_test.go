package scheduler

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"

	"kit.getarcane.app/tripwire"

	"getarcane.dev/arcane/v3/internal/config"
	projectInternal "getarcane.dev/arcane/v3/internal/project"
	templateInternal "getarcane.dev/arcane/v3/internal/template"
)

func TestFilesystemWatcherJob_ConcurrentProjectRestartsAreSerialized(t *testing.T) {
	job := newFilesystemWatcherTestJob(t)

	restartErrors := make(chan error, 2)
	var callers sync.WaitGroup
	callers.Add(2)
	for range 2 {
		go func() {
			defer callers.Done()
			restartErrors <- job.RestartProjectsWatcher(t.Context())
		}()
	}
	callers.Wait()
	close(restartErrors)
	for restartErr := range restartErrors {
		require.NoError(t, restartErr)
	}
	job.mu.Lock()
	earlyWatcher := job.projectsWatcher
	job.mu.Unlock()
	require.NotNil(t, earlyWatcher)
	require.NoError(t, job.Start(t.Context()))
	job.mu.Lock()
	startedWatcher := job.projectsWatcher
	job.mu.Unlock()
	require.NotSame(t, earlyWatcher, startedWatcher)

	stopCtx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	require.NoError(t, job.Stop(stopCtx))
}

func TestFilesystemWatcherJob_RequestRestartRearmsSupervisor(t *testing.T) {
	job := newFilesystemWatcherTestJob(t)

	superviseCtx, cancelSupervise := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- job.Supervise(superviseCtx) }()

	currentWatcher := func() *tripwire.Watcher[string] {
		job.mu.Lock()
		defer job.mu.Unlock()
		return job.projectsWatcher
	}
	require.Eventually(t, func() bool { return currentWatcher() != nil }, 5*time.Second, 10*time.Millisecond)
	firstWatcher := currentWatcher()

	job.RequestRestart()
	require.Eventually(t, func() bool { return currentWatcher() != firstWatcher }, 5*time.Second, 10*time.Millisecond)

	cancelSupervise()
	require.NoError(t, <-done)
	stopCtx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	require.NoError(t, job.Stop(stopCtx))
}

func newFilesystemWatcherTestJob(t *testing.T) *FilesystemWatcherJob {
	t.Helper()

	db, settingsService, kvService := setupAnalyticsStateServices(t)
	require.NoError(t, db.AutoMigrate(&projectInternal.Project{}, &projectInternal.ProjectTag{}, &templateInternal.TemplateRegistry{}, &templateInternal.ComposeTemplate{}))
	require.NoError(t, settingsService.UpdateSetting(t.Context(), "projectsDirectory", t.TempDir()))
	require.NoError(t, settingsService.UpdateSetting(t.Context(), "templatesDirectory", t.TempDir()))

	job, err := NewFilesystemWatcherJob(
		t.Context(),
		projectInternal.NewProjectService(projectInternal.ProjectServiceParams{
			DB:              db,
			SettingsService: settingsService,
			Config:          &config.Config{},
			KVService:       kvService,
		}),
		templateInternal.NewTemplateService(t.Context(), db, nil, settingsService),
		settingsService,
	)
	require.NoError(t, err)
	return job
}

func TestFilesystemWatcherJob_SkipsUnavailableProjectsDirectory(t *testing.T) {
	job := newFilesystemWatcherTestJob(t)
	missing := filepath.Join(t.TempDir(), "missing")
	require.NoError(t, job.settingsService.UpdateSetting(t.Context(), "projectsDirectories",
		`[{"path":"`+t.TempDir()+`","enabled":true},{"path":"`+missing+`","enabled":true}]`))

	require.NoError(t, job.RestartProjectsWatcher(t.Context()))
	job.mu.Lock()
	watcher := job.projectsWatcher
	job.mu.Unlock()
	require.NotNil(t, watcher)
	require.DirNotExists(t, missing)

	stopCtx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	require.NoError(t, job.Stop(stopCtx))
}
