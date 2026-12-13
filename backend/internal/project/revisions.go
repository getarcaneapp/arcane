package project

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"path/filepath"

	"gorm.io/gorm"

	"kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/types/v3"
)

func (s *ProjectService) ListProjectRevisions(ctx context.Context, projectID string, params pagination.QueryParams) ([]types.ProjectRevision, pagination.Response, error) {
	proj, err := s.GetProjectFromDatabaseByID(ctx, projectID)
	if err != nil {
		return nil, pagination.Response{}, err
	}

	query := s.db.WithContext(ctx).Model(&ProjectRevision{}).
		Select("id", "created_at", "created_by", "source").
		Where("project_id = ?", proj.ID).
		Order("created_at DESC").Order("id DESC")
	var revisions []types.ProjectRevision
	page, err := pagination.PaginateAndSortDB(params, query, &revisions)
	if err != nil {
		return nil, pagination.Response{}, fmt.Errorf("list project revisions: %w", err)
	}
	return revisions, page, nil
}

func (s *ProjectService) GetProjectRevision(ctx context.Context, projectID, revisionID string) (types.ProjectRevisionDetail, error) {
	proj, err := s.GetProjectFromDatabaseByID(ctx, projectID)
	if err != nil {
		return types.ProjectRevisionDetail{}, err
	}
	var row ProjectRevision
	err = s.db.WithContext(ctx).Where("project_id = ? AND id = ?", proj.ID, revisionID).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return types.ProjectRevisionDetail{}, common.Classify(common.ErrNotFound, errors.New("project revision not found"))
	}
	if err != nil {
		return types.ProjectRevisionDetail{}, fmt.Errorf("read project revision: %w", err)
	}
	payload, err := crypto.Decrypt(row.Content)
	if err != nil {
		return types.ProjectRevisionDetail{}, fmt.Errorf("decrypt project revision: %w", err)
	}
	var snapshot types.ComposeSnapshot
	if err = json.Unmarshal([]byte(payload), &snapshot); err != nil {
		return types.ProjectRevisionDetail{}, errors.New("invalid project revision")
	}
	managed, err := s.gitOwnedProjectSync(ctx, proj)
	if err != nil {
		return types.ProjectRevisionDetail{}, err
	}
	file, fileErr := s.ResolveProjectComposeFile(ctx, proj)
	dir, dirErr := s.GetProjectsDirectory(ctx)
	selection, selectionErr := projects.ComposeFileEnvSelection(ctx, dir, proj.Path)
	// An explicit COMPOSE_FILE selection disables automatic overrides.
	compatible := len(selection) == 0 || (len(selection) == 1 && snapshot.OverrideFileName == nil && projects.DetectComposeOverrideFile(ctx, proj.Path) == "")
	supported := !proj.IsArchived && managed == nil && !snapshot.MultiFile && compatible &&
		fileErr == nil && dirErr == nil && selectionErr == nil &&
		file == filepath.Join(proj.Path, snapshot.ComposeFileName)
	return types.ProjectRevisionDetail{ //exhaustruct:enforce
		ProjectRevision: types.ProjectRevision{ //exhaustruct:enforce
			ID:        row.ID,
			CreatedBy: row.CreatedBy,
			CreatedAt: row.CreatedAt,
			Source:    row.Source,
		},
		ComposeSnapshot:  snapshot,
		RestoreSupported: supported,
	}, nil
}
