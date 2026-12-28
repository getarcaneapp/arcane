package project

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"sync"

	composeTypes "github.com/compose-spec/compose-go/v2/types"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	kit "kit.getarcane.app"
	"kit.getarcane.app/builds/api"

	buildInternal "getarcane.dev/arcane/v3/internal/build"
	imageupdateInternal "getarcane.dev/arcane/v3/internal/imageupdate"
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
		gitOpsSyncs          map[string]GitOpsSync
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
		reason  string
		project Project
	}

	tagStore struct {
		tx *gorm.DB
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

func (env *projectMetadataEnv) withGitCommit(ctx context.Context, proj *Project) context.Context {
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

func deleteProjectWithTags(tx *gorm.DB, projectID string) error {
	if err := tx.Where("project_id = ?", projectID).Delete(&ProjectTag{}).Error; err != nil {
		return fmt.Errorf("delete project tags: %w", err)
	}
	if err := tx.Where("mode IN ? AND project_id = ?", GitOpsPushModes, projectID).Delete(&GitOpsSync{}).Error; err != nil {
		return fmt.Errorf("delete project git backups: %w", err)
	}
	if err := tx.Delete(&Project{}, "id = ?", projectID).Error; err != nil {
		return fmt.Errorf("delete project: %w", err)
	}
	// After the project row: that delete waits for an update check holding the row lock, so its rows are visible here.
	if err := tx.Where("project_id = ?", projectID).Delete(&imageupdateInternal.ImageUpdateRecord{}).Error; err != nil {
		return fmt.Errorf("delete project image updates: %w", err)
	}
	return nil
}

func insertProject(tx *gorm.DB, gitOpsSync *GitOpsSync, project *Project) error {
	if err := tx.Create(project).Error; err != nil {
		return err
	}
	if gitOpsSync == nil {
		return nil
	}
	return linkGitOpsProject(tx, gitOpsSync, project)
}

func deleteCreatedProject(tx *gorm.DB, gitOpsSync *GitOpsSync, projectID string) error {
	if gitOpsSync != nil {
		if err := tx.Model(&GitOpsSync{}).Where("id = ? AND project_id = ?", gitOpsSync.ID, projectID).Update("project_id", nil).Error; err != nil {
			return fmt.Errorf("unlink GitOps sync: %w", err)
		}
	}
	return deleteProjectWithTags(tx, projectID)
}

func linkGitOpsProject(tx *gorm.DB, gitOpsSync *GitOpsSync, project *Project) error {
	if kit.FromPtr(gitOpsSync.ProjectID) != project.ID {
		if err := tx.Model(&GitOpsSync{}).Where("id = ?", gitOpsSync.ID).Update("project_id", project.ID).Error; err != nil {
			return fmt.Errorf("failed to update sync with project ID: %w", err)
		}
	}
	if kit.FromPtr(project.GitOpsManagedBy) != gitOpsSync.ID {
		if err := tx.Model(&Project{}).Where("id = ?", project.ID).Update("gitops_managed_by", gitOpsSync.ID).Error; err != nil {
			return fmt.Errorf("failed to mark project as GitOps-managed: %w", err)
		}
	}
	return nil
}

func projectRecord(p Project) types.ProjectRecord {
	return types.ProjectRecord{
		ID:                 p.ID,
		Name:               p.Name,
		DirName:            p.DirName,
		Path:               p.Path,
		Status:             string(p.Status),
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

func projectRecords(projectsList []Project) []types.ProjectRecord {
	records := make([]types.ProjectRecord, len(projectsList))
	for i, p := range projectsList {
		records[i] = projectRecord(p)
	}
	return records
}

func (s tagStore) CountTag(projectID, name string, source types.ProjectTagSource) (int64, error) {
	var count int64
	err := s.tx.Model(&ProjectTag{}).Where("project_id = ? AND name = ? AND source = ?", projectID, name, source).Count(&count).Error
	return count, err
}

func (s tagStore) CountSource(projectID string, source types.ProjectTagSource) (int64, error) {
	var count int64
	err := s.tx.Model(&ProjectTag{}).Where("project_id = ? AND source = ?", projectID, source).Count(&count).Error
	return count, err
}

func (s tagStore) StoredColor(name string) (types.ProjectTagColor, bool, error) {
	var row ProjectTag
	err := s.tx.Where("name = ?", name).Order("source DESC, color").First(&row).Error
	switch {
	case err == nil:
		return types.ProjectTagColor(row.Color), true, nil
	case errors.Is(err, gorm.ErrRecordNotFound):
		return "", false, nil
	default:
		return "", false, err
	}
}

func (s tagStore) Insert(rows []types.ProjectTagAssignment) error {
	tagRows := make([]ProjectTag, 0, len(rows))
	for _, row := range rows {
		tagRows = append(tagRows, ProjectTag{ProjectID: row.ProjectID, Name: row.Name, Source: string(row.Source), Color: string(row.Color)})
	}
	return s.tx.Create(tagRows).Error
}

func (s tagStore) InsertIgnoringConflict(row types.ProjectTagAssignment) error {
	tagRow := ProjectTag{ProjectID: row.ProjectID, Name: row.Name, Source: string(row.Source), Color: string(row.Color)}
	return s.tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&tagRow).Error
}

func (s tagStore) DeleteTag(projectID, name string, source types.ProjectTagSource) error {
	return s.tx.Where("project_id = ? AND name = ? AND source = ?", projectID, name, source).Delete(&ProjectTag{}).Error
}

func (s tagStore) DeleteSource(projectID string, source types.ProjectTagSource) error {
	return s.tx.Where("project_id = ? AND source = ?", projectID, source).Delete(&ProjectTag{}).Error
}

func projectEnvDetails(ctx context.Context, projectPath string) (string, bool, error) {
	envState, err := projects.ReadProjectEnvState(ctx, projectPath)
	if err != nil {
		return "", false, fmt.Errorf("failed to read project env state: %w", err)
	}
	content, err := projectsync.ResolveStoredEffectiveEnvContent(envState)
	return content, envState.HasEffective || envState.HasGitSource || envState.HasOverride, err
}
