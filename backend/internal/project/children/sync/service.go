package sync

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"

	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/types/v3"
)

type (
	ProjectFilesUpdate struct {
		BeforeEnvWrite      func(...string) error
		BeforeComposeWrite  func() error
		ComposeContent      *string
		EnvContent          *string
		OverrideContent     *string
		SyncEnvContent      *string
		AppliedSyncEnv      *string
		ProjectPath         string
		ProjectName         string
		ProjectsDirectory   string
		ProjectRoot         string
		ComposeFileName     string
		RestoreOverrideName string
	}

	GitSyncEnvUpdate struct {
		gitEnvContent *string
		// EffectiveContent is the merged .env content, or nil when none is kept.
		EffectiveContent *string
		overrideContent  string
		State            projects.ProjectEnvState
	}
)

func persistEffectiveEnvContent(ctx context.Context, req ProjectFilesUpdate) error {
	projectPath, projectsDirectory, envContent := req.ProjectPath, req.ProjectRoot, *req.EnvContent
	state, err := projects.ReadProjectEnvState(ctx, projectPath)
	if err != nil {
		return fmt.Errorf("read project env state: %w", err)
	}

	// WriteManagedEnvFile skips unreadable paths for git sync; an explicit env save would be dropped silently.
	for _, name := range kit.Ternary(
		state.HasGitSource,
		[]string{projects.EffectiveEnvFileName, projects.OverrideEnvFileName},
		[]string{projects.EffectiveEnvFileName},
	) {
		if entry, statErr := (acfs.Host{}).Stat(ctx, filepath.Join(projectPath, name), acfs.StatOptions{FollowFinal: true}); statErr == nil && entry.IsDirectory {
			return fmt.Errorf("cannot save environment: %s is a directory", name)
		}
	}

	if state.HasGitSource && state.HasEffective && envContent == state.EffectiveContent {
		storedEffectiveContent, buildErr := projects.BuildEffectiveEnvContent(state.GitContent, state.OverrideContent, nil)
		if buildErr == nil && envContent == storedEffectiveContent {
			if req.BeforeEnvWrite != nil {
				return req.BeforeEnvWrite()
			}
			return nil
		}
	}

	if req.BeforeEnvWrite != nil {
		paths := []string{projects.EffectiveEnvFileName}
		if state.HasGitSource || state.HasOverride {
			paths = append(paths, projects.GitSourceEnvFileName, projects.OverrideEnvFileName)
		}
		if checkErr := req.BeforeEnvWrite(paths...); checkErr != nil {
			return checkErr
		}
	}
	if !state.HasGitSource {
		if state.HasOverride {
			if removeProjectFileErr := projects.RemoveProjectFile(ctx, projectsDirectory, projectPath, projects.OverrideEnvFileName); removeProjectFileErr != nil {
				return removeProjectFileErr
			}
		}
		return projects.WriteManagedEnvFile(ctx, projectsDirectory, projectPath, projects.EffectiveEnvFileName, state.EffectiveUnreadable, envContent)
	}

	storedGitContent := state.GitContent
	if dropErr := state.DropRemovedSyncEnv(req.SyncEnvContent, req.AppliedSyncEnv, envContent); dropErr != nil {
		return fmt.Errorf("drop removed sync variables: %w", dropErr)
	}

	overrideContent, err := projects.BuildOverrideEnvContent(state.GitContent, envContent)
	if err != nil {
		return fmt.Errorf("build override env content: %w", err)
	}

	effectiveContent, err := projects.BuildEffectiveEnvContent(state.GitContent, overrideContent, nil)
	if err != nil {
		return fmt.Errorf("build effective env content: %w", err)
	}

	if writeManagedEnvFileErr := projects.WriteManagedEnvFile(
		ctx,
		projectsDirectory,
		projectPath,
		projects.EffectiveEnvFileName,
		state.EffectiveUnreadable,
		effectiveContent,
	); writeManagedEnvFileErr != nil {
		return writeManagedEnvFileErr
	}
	if state.GitContent != storedGitContent {
		if writeGitEnvErr := projects.WriteManagedEnvFile(ctx, projectsDirectory, projectPath, projects.GitSourceEnvFileName, state.GitSourceUnreadable, state.GitContent); writeGitEnvErr != nil {
			return writeGitEnvErr
		}
	}

	return projects.WriteManagedEnvFile(ctx, projectsDirectory, projectPath, projects.OverrideEnvFileName, state.OverrideUnreadable, overrideContent)
}

func ResolveStoredEffectiveEnvContent(state projects.ProjectEnvState) (string, error) {
	if state.HasEffective {
		return state.EffectiveContent, nil
	}
	if state.HasGitSource || state.HasOverride {
		effectiveContent, err := projects.BuildEffectiveEnvContent(state.GitContent, state.OverrideContent, nil)
		if err != nil {
			return "", fmt.Errorf("build effective env content: %w", err)
		}
		return effectiveContent, nil
	}
	return state.DirectContent, nil
}

func effectiveEnvContentForUpdate(ctx context.Context, projectPath string, envContent *string) (*string, error) {
	if envContent != nil {
		return envContent, nil
	}

	// A sync without git env content resolves exactly the stored effective content.
	update, err := PrepareGitSyncEnvUpdate(ctx, projectPath, nil, false)
	if err != nil {
		return nil, err
	}
	return update.EffectiveContent, nil
}

func ensureEffectiveEnvFile(ctx context.Context, req ProjectFilesUpdate) error {
	projectPath, projectsDirectory := req.ProjectPath, req.ProjectRoot
	state, err := projects.ReadProjectEnvState(ctx, projectPath)
	if err != nil {
		return fmt.Errorf("read project env state: %w", err)
	}
	if !state.HasGitSource && !state.HasOverride {
		return nil
	}
	if req.BeforeEnvWrite != nil {
		paths := []string{projects.EffectiveEnvFileName}
		if !state.HasGitSource {
			paths = append(paths, projects.OverrideEnvFileName)
		}
		if checkErr := req.BeforeEnvWrite(paths...); checkErr != nil {
			return checkErr
		}
	}

	if !state.HasGitSource {
		if removeErr := projects.RemoveProjectFile(ctx, projectsDirectory, projectPath, projects.OverrideEnvFileName); removeErr != nil {
			return removeErr
		}
		effectiveContent, resolveErr := ResolveStoredEffectiveEnvContent(state)
		if resolveErr != nil {
			return resolveErr
		}
		return projects.WriteManagedEnvFile(ctx, projectsDirectory, projectPath, projects.EffectiveEnvFileName, state.EffectiveUnreadable, effectiveContent)
	}

	effectiveContent, err := projects.BuildEffectiveEnvContent(state.GitContent, state.OverrideContent, nil)
	if err != nil {
		return fmt.Errorf("build effective env content: %w", err)
	}

	return projects.WriteManagedEnvFile(ctx, projectsDirectory, projectPath, projects.EffectiveEnvFileName, state.EffectiveUnreadable, effectiveContent)
}

func PersistUpdatedProjectFiles(ctx context.Context, req ProjectFilesUpdate) error {
	if req.ComposeContent == nil && req.OverrideContent == nil {
		if req.EnvContent != nil {
			return persistEffectiveEnvContent(ctx, req)
		}
		return nil
	}

	baseContent, _, err := kit.Ternary(req.ComposeContent != nil, func() (string, string, error) {
		return *req.ComposeContent, "", nil
	}, func() (string, string, error) {
		return projects.ReadProjectFiles(ctx, req.ProjectPath, "")
	})()
	if err != nil {
		return fmt.Errorf("failed to read project files: %w", err)
	}
	effectiveEnvContent, err := effectiveEnvContentForUpdate(ctx, req.ProjectPath, req.EnvContent)
	if err != nil {
		return fmt.Errorf("invalid compose file: %w", err)
	}
	valOverride, valOverrideName := projects.ResolveEffectiveOverrideForValidation(ctx, req.ProjectPath, req.OverrideContent)
	if validateErr := projects.ValidateComposeContentForUpdate(ctx, projects.ValidateComposeRequest{
		ProjectsDirectory: req.ProjectsDirectory,
		ProjectPath:       req.ProjectPath,
		ProjectName:       req.ProjectName,
		ComposeContent:    baseContent,
		EnvContent:        effectiveEnvContent,
		OverrideContent:   valOverride,
		OverrideFileName:  valOverrideName,
	}); validateErr != nil {
		return fmt.Errorf("invalid compose file: %w", validateErr)
	}

	// Check the editor's original selection before a submitted .env can retarget it.
	if req.EnvContent != nil {
		if persistErr := persistEffectiveEnvContent(ctx, req); persistErr != nil {
			return fmt.Errorf("failed to save project files: %w", persistErr)
		}
	} else if req.ComposeContent != nil {
		if ensureErr := ensureEffectiveEnvFile(ctx, req); ensureErr != nil {
			return fmt.Errorf("failed to save project files: %w", ensureErr)
		}
	}
	// Both submitted and rebuilt environments can change the Compose write target.
	if req.BeforeComposeWrite != nil {
		if captureErr := req.BeforeComposeWrite(); captureErr != nil {
			return captureErr
		}
	}
	if req.ComposeContent != nil {
		if writeErr := projects.WriteComposeFile(ctx, projects.ComposeFileWrite{
			ProjectsRoot:       req.ProjectRoot,
			GlobalEnvDirectory: req.ProjectsDirectory,
			DirPath:            req.ProjectPath,
			Content:            *req.ComposeContent,
			FileName:           req.ComposeFileName,
		}); writeErr != nil {
			return fmt.Errorf("failed to save project files: %w", writeErr)
		}
	}
	if req.RestoreOverrideName != "" {
		return projects.WriteComposeOverrideFile(ctx, req.ProjectRoot, req.ProjectPath, req.OverrideContent, req.RestoreOverrideName)
	}
	if overrideErr := projects.ApplyOverrideFileChange(ctx, req.ProjectRoot, req.ProjectPath, req.OverrideContent); overrideErr != nil {
		return fmt.Errorf("failed to save project files: %w", overrideErr)
	}
	return nil
}

func PrepareGitSyncEnvUpdate(ctx context.Context, projectPath string, gitEnvContent *string, keepLocal bool) (GitSyncEnvUpdate, error) {
	state, err := projects.ReadProjectEnvState(ctx, projectPath)
	if err != nil {
		return GitSyncEnvUpdate{}, fmt.Errorf("read project env state: %w", err)
	}

	if gitEnvContent == nil {
		effectiveContent, resolveStoredEffectiveEnvContentErr := ResolveStoredEffectiveEnvContent(state)
		if resolveStoredEffectiveEnvContentErr != nil {
			return GitSyncEnvUpdate{}, resolveStoredEffectiveEnvContentErr
		}
		return GitSyncEnvUpdate{
			State:            state,
			EffectiveContent: kit.Ternary(effectiveContent == "" && !state.HasEffective && !state.HasGitSource && !state.HasOverride, nil, &effectiveContent),
		}, nil
	}

	overrideContent, err := func() (string, error) {
		switch {
		case state.HasGitSource:
			content, buildErr := projects.BuildOverrideEnvContent(state.GitContent, state.OverrideContent)
			return content, kit.Ternary(buildErr == nil, nil, fmt.Errorf("build override env content: %w", buildErr))
		case state.HasOverride || keepLocal:
			storedContent, resolveErr := ResolveStoredEffectiveEnvContent(state)
			if resolveErr != nil {
				return "", resolveErr
			}
			content, buildErr := projects.BuildOverrideEnvContent(*gitEnvContent, storedContent)
			return content, kit.Ternary(buildErr == nil, nil, fmt.Errorf("build override env content: %w", buildErr))
		case strings.TrimSpace(state.DirectContent) != "":
			content, buildErr := projects.BuildAdditiveOverrideEnvContent(*gitEnvContent, state.DirectContent)
			return content, kit.Ternary(buildErr == nil, nil, fmt.Errorf("build override env content: %w", buildErr))
		}
		return "", nil
	}()
	if err != nil {
		return GitSyncEnvUpdate{}, err
	}

	effectiveContent, err := projects.BuildEffectiveEnvContent(*gitEnvContent, overrideContent, nil)
	if err != nil {
		return GitSyncEnvUpdate{}, fmt.Errorf("build effective env content: %w", err)
	}
	return GitSyncEnvUpdate{
		State:            state,
		gitEnvContent:    gitEnvContent,
		overrideContent:  overrideContent,
		EffectiveContent: &effectiveContent,
	}, nil
}

func PersistGitSyncEnvFiles(ctx context.Context, projectPath, projectsDirectory string, update GitSyncEnvUpdate) error {
	if update.gitEnvContent == nil {
		if update.State.HasGitSource {
			if err := projects.RemoveProjectFile(ctx, projectsDirectory, projectPath, projects.GitSourceEnvFileName); err != nil {
				return err
			}
		}
		if update.State.HasOverride {
			if err := projects.RemoveProjectFile(ctx, projectsDirectory, projectPath, projects.OverrideEnvFileName); err != nil {
				return err
			}
		}
		if update.EffectiveContent != nil || update.State.HasEffective || update.State.HasGitSource || update.State.HasOverride {
			return projects.WriteManagedEnvFile(ctx, projectsDirectory, projectPath, projects.EffectiveEnvFileName, update.State.EffectiveUnreadable, kit.FromPtr(update.EffectiveContent))
		}
		if update.State.EffectiveUnreadable {
			slog.WarnContext(ctx, "skipping permission-locked .env file; leaving it untouched", "projectPath", projectPath)
			return nil
		}
		return nil
	}

	if update.EffectiveContent == nil {
		return errors.New("missing effective env content for git sync update")
	}

	if err := projects.WriteManagedEnvFile(ctx, projectsDirectory, projectPath, projects.EffectiveEnvFileName, update.State.EffectiveUnreadable, *update.EffectiveContent); err != nil {
		return err
	}
	if err := projects.WriteManagedEnvFile(ctx, projectsDirectory, projectPath, projects.GitSourceEnvFileName, update.State.GitSourceUnreadable, *update.gitEnvContent); err != nil {
		return err
	}
	return projects.WriteManagedEnvFile(ctx, projectsDirectory, projectPath, projects.OverrideEnvFileName, update.State.OverrideUnreadable, update.overrideContent)
}

func ApplyGitSyncEnv(ctx context.Context, projectPath, projectsDirectory string, gitEnvContent *string, keepLocal bool) (before, after string, err error) {
	update, err := PrepareGitSyncEnvUpdate(ctx, projectPath, gitEnvContent, keepLocal)
	if err != nil {
		return "", "", fmt.Errorf("failed to resolve git env state: %w", err)
	}
	if persistErr := PersistGitSyncEnvFiles(ctx, projectPath, projectsDirectory, update); persistErr != nil {
		return "", "", fmt.Errorf("failed to sync git env files: %w", persistErr)
	}
	return update.State.DirectContent, kit.FromPtr(update.EffectiveContent), nil
}

func LoadComposeMetadata(
	ctx context.Context,
	cache types.ComposeCache[types.ComposeIdentity],
	dirPath, dirName, projectsDirectory string,
	autoInjectEnv bool,
	pathMapper *projects.PathMapper,
) (types.ComposeIdentity, error) {
	normName := projects.NormalizeProjectName(dirName)
	composeFile, err := projects.DetectComposeFile(ctx, projectsDirectory, dirPath)
	if err != nil {
		return types.ComposeIdentity{ResolvedProjectName: normName}, err
	}
	fingerprint := fmt.Sprintf("%q|%q|%q|%t|%#v|%v", composeFile, normName, projectsDirectory, autoInjectEnv, pathMapper, ctx.Value(projects.GitCommitKey{}))
	if cached, ok := cache.Get(ctx, dirPath, fingerprint); ok {
		return cached, nil
	}

	// Load unnamed first so COMPOSE_PROJECT_NAME from .env wins; fall back to
	// the normalized directory name when that fails.
	dependencies := types.ComposeDependencies{}
	loadedAt := time.Now()
	proj, loadErr := projects.LoadComposeProject(ctx, projects.LoadOptions{
		ComposeFile:       composeFile,
		ProjectsDirectory: projectsDirectory,
		AutoInjectEnv:     autoInjectEnv,
		PathMapper:        pathMapper,
		Dependencies:      &dependencies,
	})
	if loadErr != nil {
		dependencies = types.ComposeDependencies{}
		proj, err = projects.LoadComposeProject(ctx, projects.LoadOptions{
			ComposeFile:       composeFile,
			ProjectName:       normName,
			ProjectsDirectory: projectsDirectory,
			AutoInjectEnv:     autoInjectEnv,
			PathMapper:        pathMapper,
			Dependencies:      &dependencies,
		})
		if err != nil {
			return types.ComposeIdentity{ResolvedProjectName: normName}, err
		}
	}
	composeFiles, envFiles, composeMeta, ok := projects.ComposeCacheDependencies(ctx, proj, dependencies, composeFile, projectsDirectory, autoInjectEnv)
	meta := types.ComposeIdentity{
		ServiceCount:        len(proj.Services),
		ResolvedProjectName: cmp.Or(proj.Name, normName),
		// Keep a COMPOSE_PROJECT_NAME override so containers match.
		ComposeProjectName:       kit.Ternary(proj.Name != "" && proj.Name != normName, new(proj.Name), nil),
		ExplicitProjectName:      loadErr == nil && proj.Name != "" && proj.Name != normName,
		ComposeFile:              kit.Ternary(ok, composeFile, ""),
		ProjectTags:              composeMeta.ProjectTags,
		ProjectTagsAuthoritative: composeMeta.ProjectTagsAuthoritative,
	}

	if ok {
		if setErr := cache.Set(ctx, dirPath, fingerprint, dirPath, projectsDirectory, composeFile, composeFiles, envFiles, loadedAt, meta); setErr != nil {
			slog.DebugContext(ctx, "failed to cache compose metadata", "path", dirPath, "error", setErr)
		}
	}
	return meta, nil
}
