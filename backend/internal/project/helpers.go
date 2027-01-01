package project

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"sync"
	"time"
	"uuid"

	composeTypes "github.com/compose-spec/compose-go/v2/types"

	kit "kit.getarcane.app"
	"kit.getarcane.app/builds/api"

	buildInternal "getarcane.dev/arcane/v3/internal/build"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	projectsync "getarcane.dev/arcane/v3/internal/project/children/sync"
	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/types/v3"
)

type (
	builder interface {
		BuildImage(ctx context.Context, environmentID string, req types.BuildRequest, progressWriter io.Writer, serviceName string, user *types.Actor) (*api.BuildResult, error)
		BuildSettings() api.BuildSettings
		RebuildFromSource(ctx context.Context, imageRef string, options buildInternal.SourceRebuildOptions) (bool, error)
	}

	projectMetadataEnv struct {
		projectsDirectoryErr error
		gitOpsSyncs          map[string]database.ListGitOpsSyncSourcesRow
		pathMapper           func() *projects.PathMapper
		projectsRoots        func() []types.ProjectsDirectoryStatus
		composeFiles         map[string]string
		projectsDirectory    string
		composeFilesMu       sync.Mutex
		autoInjectEnv        bool
	}

	composeNameCache struct {
		byName map[string]string
		mu     sync.RWMutex
	}

	projectCleanupDecision struct {
		project database.ListProjectIdentitiesRow
		reason  string
		onDisk  bool
	}
)

func (env *projectMetadataEnv) composeFile(projectID string, resolve func() (string, error)) (string, error) {
	if env == nil || projectID == "" {
		return resolve()
	}
	env.composeFilesMu.Lock()
	cached, ok := env.composeFiles[projectID]
	env.composeFilesMu.Unlock()
	if ok {
		return cached, nil
	}
	path, err := resolve()
	if err != nil {
		return "", err
	}
	env.composeFilesMu.Lock()
	env.composeFiles[projectID] = path
	env.composeFilesMu.Unlock()
	return path, nil
}

func (env *projectMetadataEnv) withGitCommit(ctx context.Context, proj *database.Project) context.Context {
	if env == nil || ctx.Value(projects.GitCommitKey{}) != nil {
		return ctx
	}
	return context.WithValue(ctx, projects.GitCommitKey{}, kit.FromPtr(env.gitOpsSyncs[kit.FromPtr(proj.GitOpsManagedBy)].LastSyncCommit))
}

func (c *composeNameCache) projectID(normalizedName string) kit.Option[string] {
	if normalizedName == "" {
		return kit.None[string]()
	}

	c.mu.RLock()
	defer c.mu.RUnlock()

	projectID, ok := c.byName[normalizedName]
	return kit.TupleToOption(projectID, ok)
}

func (c *composeNameCache) put(normalizedName, projectID string) {
	if normalizedName == "" || projectID == "" {
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.byName[normalizedName] = projectID
}

func (c *composeNameCache) invalidate(normalizedName string) {
	if normalizedName == "" {
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	delete(c.byName, normalizedName)
}

// replace copies byName: callers keep reading their map without the lock.
func (c *composeNameCache) replace(byName map[string]string) {
	c.mu.Lock()
	c.byName = maps.Clone(byName)
	c.mu.Unlock()
}

// knownServices drops services the Compose files no longer name: Compose rejects the whole command for one, and an empty list would mean every service.
func knownServices(model *composeTypes.Project, services []string) []string {
	all := model.AllServices()
	return slices.DeleteFunc(slices.Clone(services), func(name string) bool {
		_, ok := all[name]
		return !ok
	})
}

func deleteProject(ctx context.Context, tx *database.Queries, projectID string) error {
	if _, err := tx.LockProject(ctx, projectID); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("lock project: %w", err)
	}
	if err := tx.DeleteProjectGitBackups(ctx, &projectID); err != nil {
		return fmt.Errorf("delete project git backups: %w", err)
	}
	if err := tx.DeleteProject(ctx, projectID); err != nil {
		return fmt.Errorf("delete project: %w", err)
	}
	// After the project row: that delete waits for an update check holding the row lock, so its rows are visible here.
	if err := tx.DeleteProjectImageUpdates(ctx, projectID); err != nil {
		return fmt.Errorf("delete project image updates: %w", err)
	}
	return nil
}

func insertProject(ctx context.Context, tx *database.Queries, gitOpsSync *GitOpsSync, project *database.Project) error {
	now := time.Now().UTC()
	*project = database.Project{ //exhaustruct:enforce
		ID:                 cmp.Or(project.ID, uuid.New().String()),
		Name:               project.Name,
		DirName:            project.DirName,
		Path:               project.Path,
		Status:             project.Status,
		ServiceCount:       project.ServiceCount,
		RunningCount:       project.RunningCount,
		CreatedAt:          now,
		UpdatedAt:          &now,
		StatusReason:       project.StatusReason,
		GitOpsManagedBy:    project.GitOpsManagedBy,
		ComposeProjectName: project.ComposeProjectName,
		IsArchived:         project.IsArchived,
		ArchivedAt:         project.ArchivedAt,
		ImageRefsJSON:      project.ImageRefsJSON,
		BuildImageRefsJSON: project.BuildImageRefsJSON,
	}
	if err := tx.CreateProject(ctx, database.CreateProjectParams(*project)); err != nil {
		return err
	}
	if gitOpsSync == nil {
		return nil
	}
	return linkGitOpsProject(ctx, tx, gitOpsSync, project)
}

func deleteCreatedProject(ctx context.Context, tx *database.Queries, gitOpsSync *GitOpsSync, projectID string) error {
	if gitOpsSync != nil {
		if err := tx.UnlinkGitOpsSyncProject(ctx, database.UnlinkGitOpsSyncProjectParams{ //exhaustruct:enforce
			UpdatedAt: new(time.Now().UTC()),
			ID:        gitOpsSync.ID,
			ProjectID: &projectID,
		}); err != nil {
			return fmt.Errorf("unlink GitOps sync: %w", err)
		}
	}
	return deleteProject(ctx, tx, projectID)
}

func linkGitOpsProject(ctx context.Context, tx *database.Queries, gitOpsSync *GitOpsSync, project *database.Project) error {
	now := time.Now().UTC()
	if kit.FromPtr(project.GitOpsManagedBy) != gitOpsSync.ID {
		linked, err := tx.LinkProjectToGitOps(ctx, database.LinkProjectToGitOpsParams{ //exhaustruct:enforce
			SyncID:    &gitOpsSync.ID,
			UpdatedAt: &now,
			ID:        project.ID,
		})
		if err != nil {
			return fmt.Errorf("failed to mark project as GitOps-managed: %w", err)
		}
		if linked == 0 {
			return common.Classify(common.ErrConflict, fmt.Errorf("project %s was deleted or is already managed by a different GitOps sync", project.ID))
		}
	}
	updated, err := tx.SetGitOpsSyncProject(ctx, database.SetGitOpsSyncProjectParams{ //exhaustruct:enforce
		ProjectID: &project.ID,
		UpdatedAt: &now,
		ID:        gitOpsSync.ID,
	})
	if err != nil {
		return fmt.Errorf("failed to update sync with project ID: %w", err)
	}
	if updated == 0 {
		return common.Classify(common.ErrNotFound, fmt.Errorf("GitOps sync %s was deleted", gitOpsSync.ID))
	}
	return nil
}

func projectRecord(p database.Project) types.ProjectRecord {
	return types.ProjectRecord{
		ID:                 p.ID,
		Name:               p.Name,
		DirName:            p.DirName,
		Path:               p.Path,
		Status:             p.Status,
		StatusReason:       p.StatusReason,
		ServiceCount:       p.ServiceCount,
		RunningCount:       p.RunningCount,
		GitOpsManagedBy:    p.GitOpsManagedBy,
		ComposeProjectName: p.ComposeProjectName,
		BuildImageRefsJSON: p.BuildImageRefsJSON,
		IsArchived:         p.IsArchived,
		ArchivedAt:         p.ArchivedAt,
		CreatedAt:          p.CreatedAt,
		UpdatedAt:          p.UpdatedAt,
	}
}

func projectRecords(projectsList []database.Project) []types.ProjectRecord {
	records := make([]types.ProjectRecord, len(projectsList))
	for i, p := range projectsList {
		records[i] = projectRecord(p)
	}
	return records
}

func identityRecords(identities []database.ListProjectIdentitiesRow) []types.ProjectRecord {
	records := make([]types.ProjectRecord, len(identities))
	for i, p := range identities {
		records[i] = types.ProjectRecord{
			ID:                 p.ID,
			Name:               p.Name,
			DirName:            p.DirName,
			Path:               p.Path,
			Status:             p.Status,
			GitOpsManagedBy:    p.GitOpsManagedBy,
			ComposeProjectName: p.ComposeProjectName,
		}
	}
	return records
}

func projectEnvDetails(ctx context.Context, projectPath string) (string, bool, error) {
	envState, err := projects.ReadProjectEnvState(ctx, projectPath)
	if err != nil {
		return "", false, fmt.Errorf("failed to read project env state: %w", err)
	}
	content, err := projectsync.ResolveStoredEffectiveEnvContent(envState)
	return content, envState.HasEffective || envState.HasGitSource || envState.HasOverride, err
}
