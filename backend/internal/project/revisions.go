package project

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"math"
	"path/filepath"

	kit "kit.getarcane.app"
	"kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/types/v3"
)

func (s *ProjectService) ListProjectRevisions(ctx context.Context, projectID string, params pagination.QueryParams) ([]types.ProjectRevision, pagination.Response, error) {
	if _, external := discoveredProjectName(projectID); external {
		return nil, pagination.Response{}, common.ErrProjectExternal
	}
	proj, err := s.GetProjectFromDatabaseByID(ctx, projectID)
	if err != nil {
		return nil, pagination.Response{}, err
	}

	totalItems := kit.FromPtr(params.KnownTotal)
	if params.NeedsCount() {
		if totalItems, err = s.db.CountProjectRevisions(ctx, proj.ID); err != nil {
			return nil, pagination.Response{}, fmt.Errorf("list project revisions: %w", err)
		}
	}
	offset, limit := params.OffsetLimit()
	rows, err := s.db.ListProjectRevisions(ctx, database.ListProjectRevisionsParams{ //exhaustruct:enforce
		ProjectID: proj.ID,
		PageSize:  kit.Ternary(limit < 0, math.MaxInt64, int64(limit)),
		PageStart: int64(offset),
	})
	if err != nil {
		return nil, pagination.Response{}, fmt.Errorf("list project revisions: %w", err)
	}
	revisions := make([]types.ProjectRevision, len(rows))
	for i, row := range rows {
		revisions[i] = types.ProjectRevision(row)
	}
	revisions, page := pagination.Page(params.Params, revisions, totalItems)
	return revisions, page, nil
}

func restoreSelectionCompatible(ctx context.Context, proj *database.Project, snapshot types.ComposeSnapshot, selection []string) bool {
	if snapshot.MultiFile || len(selection) > 1 {
		return false
	}
	// Explicit COMPOSE_FILE selections disable automatic overrides.
	return len(selection) == 0 || (selection[0] == filepath.Join(proj.Path, snapshot.ComposeFileName) &&
		snapshot.OverrideFileName == nil && projects.DetectComposeOverrideFile(ctx, proj.Path) == "")
}

func (s *ProjectService) GetProjectRevision(ctx context.Context, projectID, revisionID string) (types.ProjectRevisionDetail, error) {
	if _, external := discoveredProjectName(projectID); external {
		return types.ProjectRevisionDetail{}, common.ErrProjectExternal
	}
	proj, err := s.GetProjectFromDatabaseByID(ctx, projectID)
	if err != nil {
		return types.ProjectRevisionDetail{}, err
	}
	row, err := s.db.GetProjectRevision(ctx, database.GetProjectRevisionParams{ProjectID: proj.ID, ID: revisionID})
	if errors.Is(err, sql.ErrNoRows) {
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
	supported := !proj.IsArchived && managed == nil && fileErr == nil && dirErr == nil && selectionErr == nil &&
		restoreSelectionCompatible(ctx, proj, snapshot, selection) &&
		file == filepath.Join(proj.Path, snapshot.ComposeFileName)
	return types.ProjectRevisionDetail{ //exhaustruct:enforce
		ID:               row.ID,
		CreatedBy:        row.CreatedBy,
		CreatedAt:        row.CreatedAt,
		Source:           row.Source,
		ComposeSnapshot:  snapshot,
		RestoreSupported: supported,
	}, nil
}
