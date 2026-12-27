package scheduler

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"time"

	"kit.getarcane.app/acfs"
	"kit.getarcane.app/concurrency"
	"kit.getarcane.app/tripwire"

	projectInternal "getarcane.dev/arcane/v3/internal/project"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	templateInternal "getarcane.dev/arcane/v3/internal/template"
	"getarcane.dev/arcane/v3/pkg/paths"
	"getarcane.dev/arcane/v3/pkg/projects"
)

type (
	FilesystemWatcherJob struct {
		projectService   *projectInternal.ProjectService
		templateService  *templateInternal.TemplateService
		settingsService  *settingsInternal.SettingsService
		lifecycleCtx     context.Context
		projectsWatcher  *tripwire.Watcher[string]
		templatesWatcher *tripwire.Watcher[struct{}]
		restart          chan struct{}
		restartMu        sync.Mutex
		mu               sync.Mutex
		stopped          bool
	}
)

var errWatcherStopped = errors.New("filesystem watcher stopped")

func NewFilesystemWatcherJob(
	ctx context.Context,
	projectService *projectInternal.ProjectService,
	templateService *templateInternal.TemplateService,
	settingsService *settingsInternal.SettingsService,
) (*FilesystemWatcherJob, error) {
	return &FilesystemWatcherJob{
		projectService:  projectService,
		templateService: templateService,
		settingsService: settingsService,
		lifecycleCtx:    ctx,
		restart:         make(chan struct{}, 1),
	}, nil
}

func (j *FilesystemWatcherJob) Name() string { return "filesystem-watcher" }

func (j *FilesystemWatcherJob) RunNow(ctx context.Context) error {
	if err := j.RestartProjectsWatcher(ctx); err != nil {
		return err
	}
	return j.RestartTemplatesWatcher(ctx)
}

func (j *FilesystemWatcherJob) Start(ctx context.Context) error {
	attempt := 0
	for ctx.Err() == nil {
		if startErr := j.RunNow(ctx); startErr != nil {
			slog.WarnContext(ctx, "Filesystem watcher startup failed; retrying", "error", startErr)
			if (concurrency.Backoff{Base: 5 * time.Second, Max: 5 * time.Minute}).Sleep(ctx, attempt) != nil {
				return nil
			}
			attempt++
			continue
		}
		attempt = 0
		select {
		case <-ctx.Done():
			return nil
		case <-j.restart:
		}
	}
	return nil
}

func (j *FilesystemWatcherJob) RequestRestart() {
	select {
	case j.restart <- struct{}{}:
	default:
	}
}

func (j *FilesystemWatcherJob) Stop(ctx context.Context) error {
	j.mu.Lock()
	j.stopped = true
	projectsWatcher, templatesWatcher := j.projectsWatcher, j.templatesWatcher
	j.projectsWatcher, j.templatesWatcher = nil, nil
	j.mu.Unlock()
	var err error
	if projectsWatcher != nil {
		err = projectsWatcher.Stop()
	}
	if templatesWatcher != nil {
		err = errors.Join(err, templatesWatcher.Stop())
	}
	return err
}

func (j *FilesystemWatcherJob) RestartProjectsWatcher(ctx context.Context) error {
	slog.InfoContext(ctx, "Restarting projects filesystem watcher")
	if err := ctx.Err(); err != nil {
		return err
	}
	j.restartMu.Lock()
	defer j.restartMu.Unlock()

	localSettings := j.settingsService.GetSettingsConfig()
	enabledRoots, err := j.projectService.EnabledProjectsRoots(ctx)
	if err != nil {
		return err
	}
	roots := slices.Clip(enabledRoots[:1])
	for _, root := range enabledRoots[1:] {
		if _, statErr := (acfs.Host{}).Stat(ctx, root, acfs.StatOptions{FollowFinal: true}); statErr != nil {
			slog.WarnContext(ctx, "Skipping projects filesystem watcher for unavailable projects directory", "path", root, "error", statErr)
			continue
		}
		roots = append(roots, root)
	}
	if runtime.GOOS == "linux" {
		slog.WarnContext(ctx,
			"Projects filesystem watcher is monitoring directories recursively; very deep trees may require increasing fs.inotify.max_user_watches",
			"paths", roots,
			"sysctl", "fs.inotify.max_user_watches")
	}

	watcher, err := tripwire.New(tripwire.Config[string]{
		Roots: roots,
		Key: func(e tripwire.Event) (string, bool) {
			return e.Logical, projects.IsProjectFile(filepath.Base(e.Path)) && !projects.PathHasSegment(e.Rel, projects.IsIgnoredProjectDirName)
		},
		OnBatch: func(ctx context.Context, batch tripwire.Batch[string]) {
			j.mu.Lock()
			defer j.mu.Unlock()
			if j.stopped || ctx.Err() != nil {
				return
			}
			slog.InfoContext(ctx, "Filesystem change detected, syncing projects")
			if syncErr := j.projectService.SyncProjectsFromFileSystem(ctx); syncErr != nil {
				slog.ErrorContext(ctx, "Failed to sync projects after filesystem change", "error", syncErr)
			} else {
				slog.InfoContext(ctx, "Project sync completed after filesystem change")
			}
			j.projectService.HandleProjectFilesChanged(ctx, batch.Keys)
		},
		SkipDir:        projects.IsIgnoredProjectDirName,
		Debounce:       500 * time.Millisecond,
		MaxDepth:       localSettings.ProjectScanMaxDepth.AsInt(),
		FollowSymlinks: localSettings.FollowProjectSymlinks.IsTrue(),
	})
	if err != nil {
		return err
	}
	if startErr := watcher.Start(j.lifecycleCtx); startErr != nil { //nolint:contextcheck // watcher lifetime belongs to the application, not this replacement task.
		return startErr
	}
	slog.InfoContext(ctx, "Projects filesystem watcher started", "paths", roots)

	return j.replaceWatcher(ctx, &j.projectsWatcher, watcher, func(syncCtx context.Context) {
		if syncErr := j.projectService.SyncProjectsFromFileSystem(syncCtx); syncErr != nil {
			slog.ErrorContext(syncCtx, "Initial project sync after watcher start failed", "error", syncErr)
		}
	})
}

func (j *FilesystemWatcherJob) RestartTemplatesWatcher(ctx context.Context) error {
	slog.InfoContext(ctx, "Restarting templates filesystem watcher")
	if err := ctx.Err(); err != nil {
		return err
	}
	j.restartMu.Lock()
	defer j.restartMu.Unlock()

	localSettings := j.settingsService.GetSettingsConfig()
	roots, err := j.projectService.EnabledProjectsRoots(ctx)
	if err != nil {
		return err
	}
	templatesDir, err := paths.GetTemplatesDirectory(ctx, localSettings.TemplatesDirectory.Value)
	if err != nil {
		return err
	}
	initialSync := func(syncCtx context.Context) {
		if syncErr := j.templateService.SyncLocalTemplatesFromFilesystem(syncCtx); syncErr != nil {
			slog.ErrorContext(syncCtx, "Initial template sync failed", "error", syncErr)
		}
	}

	// Watching overlapping trees would auto-import local templates as projects.
	for _, root := range roots {
		if paths.IsSafeSubdirectory(root, templatesDir) || paths.IsSafeSubdirectory(templatesDir, root) {
			slog.ErrorContext(ctx,
				"Templates and projects directories overlap; templates watcher disabled",
				"projectsDirectory", root,
				"templatesDirectory", templatesDir)
			return j.replaceWatcher(ctx, &j.templatesWatcher, nil, initialSync)
		}
	}

	watcher, err := tripwire.New(tripwire.Config[struct{}]{
		Roots: []string{templatesDir},
		Key: func(e tripwire.Event) (struct{}, bool) {
			return struct{}{}, projects.IsProjectFile(filepath.Base(e.Path)) && !projects.PathHasSegment(e.Rel, projects.IsIgnoredProjectDirName)
		},
		OnBatch: func(ctx context.Context, _ tripwire.Batch[struct{}]) {
			j.mu.Lock()
			defer j.mu.Unlock()
			if j.stopped || ctx.Err() != nil {
				return
			}
			if syncErr := j.templateService.SyncLocalTemplatesFromFilesystem(ctx); syncErr != nil {
				slog.ErrorContext(ctx, "Failed to sync templates after filesystem change", "error", syncErr)
			}
		},
		SkipDir:  projects.IsIgnoredProjectDirName,
		Debounce: 3 * time.Second,
		MaxDepth: 1,
	})
	if err != nil {
		return err
	}
	if startErr := watcher.Start(j.lifecycleCtx); startErr != nil { //nolint:contextcheck // watcher lifetime belongs to the application, not this replacement task.
		return startErr
	}
	slog.InfoContext(ctx, "Templates filesystem watcher started", "path", templatesDir)

	return j.replaceWatcher(ctx, &j.templatesWatcher, watcher, initialSync)
}

func (j *FilesystemWatcherJob) replaceWatcher[K comparable](ctx context.Context, slot **tripwire.Watcher[K], watcher *tripwire.Watcher[K], initialSync func(context.Context)) error {
	j.mu.Lock()
	if j.stopped {
		j.mu.Unlock()
		if watcher == nil {
			return errWatcherStopped
		}
		return errors.Join(errWatcherStopped, watcher.Stop())
	}
	previous := *slot
	*slot = watcher
	j.mu.Unlock()

	var err error
	if previous != nil {
		err = previous.Stop()
	}

	j.mu.Lock()
	defer j.mu.Unlock()
	if !j.stopped && ctx.Err() == nil {
		initialSync(ctx)
	}
	return err
}
