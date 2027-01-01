package project

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"path/filepath"
	"strings"
	"time"
	"uuid"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"
	"kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	projectdetails "getarcane.dev/arcane/v3/internal/project/children/details"
	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/types/v3"
)

type (
	pendingRevision struct {
		row             database.CreateProjectRevisionParams
		fileName        string
		overrideName    string
		createdOverride string
		limit           int
		multiFile       bool
	}

	revisionRequest struct {
		project             *database.Project
		directory           string
		actor               string
		source              string
		restoreOverrideName string
		edit                types.ProjectEdit
	}

	snapshotFiles struct {
		file         string
		overridePath string
		multiFile    bool
	}
)

func (files snapshotFiles) snapshot(content, override string) types.ComposeSnapshot {
	overrideName := kit.Ternary(files.overridePath != "", filepath.Base(files.overridePath), "")
	return types.ComposeSnapshot{ //exhaustruct:enforce
		MultiFile:        files.multiFile,
		ComposeFileName:  filepath.Base(files.file),
		ComposeContent:   content,
		OverrideFileName: kit.Ternary(overrideName != "", &overrideName, nil),
		OverrideContent:  kit.Ternary(overrideName != "", &override, nil),
	}
}

func composeHash(snapshot types.ComposeSnapshot) string {
	data, err := json.Marshal(snapshot)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func (files snapshotFiles) read(ctx context.Context, path string) (types.ComposeSnapshot, error) {
	root := acfs.Root{Path: path}
	logical, err := root.LogicalPath(files.file)
	if err != nil {
		return types.ComposeSnapshot{}, err
	}
	content, err := root.ReadFile(ctx, logical)
	if err != nil {
		return types.ComposeSnapshot{}, fmt.Errorf("read Compose file for history: %w", err)
	}
	var override string
	if files.overridePath != "" {
		data, readErr := root.ReadFile(ctx, "/"+filepath.Base(files.overridePath))
		if readErr != nil {
			return types.ComposeSnapshot{}, fmt.Errorf("read Compose override for history: %w", readErr)
		}
		override = string(data)
	}
	return files.snapshot(string(content), override), nil
}

func (s *ProjectService) currentSnapshot(ctx context.Context, req revisionRequest) (types.ComposeSnapshot, error) {
	proj := req.project
	file, err := s.ResolveProjectComposeFile(ctx, proj)
	if err != nil {
		return types.ComposeSnapshot{}, err
	}
	switch filepath.Base(file) {
	case projects.EffectiveEnvFileName, projects.GitSourceEnvFileName, projects.OverrideEnvFileName, projects.GlobalEnvFileName:
		return types.ComposeSnapshot{}, common.Classify(common.ErrBadRequest, errors.New("an environment file cannot be used as a Compose history source"))
	}
	selection, err := projects.ComposeFileEnvSelection(ctx, req.directory, proj.Path)
	if err != nil {
		return types.ComposeSnapshot{}, err
	}
	files := snapshotFiles{
		file:         file,
		overridePath: projectdetails.SelectedOverridePath(ctx, proj.Path, selection),
		multiFile:    len(selection) > 1,
	}
	current, err := files.read(ctx, proj.Path)
	if err != nil {
		return types.ComposeSnapshot{}, err
	}
	if req.edit.ExpectedComposeHash != "" && composeHash(current) != req.edit.ExpectedComposeHash {
		return types.ComposeSnapshot{}, common.Classify(common.ErrConflict, errors.New("the Compose files changed since the editor was opened; refresh before saving"))
	}
	// Explicit override edits also need a recovery copy of an inactive file.
	if files.overridePath == "" && len(selection) > 0 && (req.edit.OverrideContent != nil || req.edit.RemoveOverride) {
		return snapshotFiles{
			file:         file,
			overridePath: projects.DetectComposeOverrideFile(ctx, proj.Path),
			multiFile:    files.multiFile,
		}.read(ctx, proj.Path)
	}
	return current, nil
}

func (s *ProjectService) checkComposeEdit(ctx context.Context, proj *database.Project, dir string, edit types.ProjectEdit) (string, error) {
	if edit.ExpectedComposeHash != "" {
		if _, err := s.currentSnapshot(ctx, revisionRequest{project: proj, directory: dir, edit: edit}); err != nil {
			return "", err
		}
	}
	if edit.RestoreRevisionID == "" {
		return "", nil
	}
	revision, err := s.GetProjectRevision(ctx, proj.ID, edit.RestoreRevisionID)
	if err != nil {
		return "", err
	}
	if !revision.RestoreSupported || edit.ExpectedComposeHash == "" {
		return "", common.Classify(common.ErrConflict, errors.New("cannot restore this revision to the current Compose file selection"))
	}
	if edit.EnvContent != nil {
		env, envErr := projects.BuildValidationEnvironment(ctx, dir, proj.Path, edit.EnvContent)
		if envErr != nil {
			return "", fmt.Errorf("validate restore environment: %w", envErr)
		}
		opts, selectionErr := projects.ParseComposeEnvOptions(ctx, proj.Path, env)
		if selectionErr != nil {
			return "", selectionErr
		}
		if !restoreSelectionCompatible(ctx, proj, revision.ComposeSnapshot, opts.ConfigFiles) {
			return "", common.Classify(common.ErrConflict, errors.New("cannot restore this revision with the submitted COMPOSE_FILE selection"))
		}
	}
	if edit.RemoveOverride || edit.OverrideContent == nil || (strings.TrimSpace(*edit.OverrideContent) == "" && kit.FromPtr(revision.OverrideContent) != *edit.OverrideContent) {
		return "", nil
	}
	return kit.FromPtr(revision.OverrideFileName), nil
}

func (s *ProjectService) captureRevision(ctx context.Context, req revisionRequest) (*pendingRevision, error) {
	edit := req.edit
	limit := s.settingsService.GetIntSetting(ctx, "composeHistoryLimit")
	if limit == 0 && edit.ExpectedComposeHash == "" {
		return nil, nil
	}
	current, err := s.currentSnapshot(ctx, req)
	if errors.Is(err, common.ErrProjectComposeFileNotFound) && edit.ExpectedComposeHash == "" {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	composeChanged := edit.ComposeContent != nil && *edit.ComposeContent != current.ComposeContent
	overrideChanged := false
	switch {
	case req.restoreOverrideName != "":
		overrideChanged = req.restoreOverrideName != kit.FromPtr(current.OverrideFileName) || kit.FromPtr(edit.OverrideContent) != kit.FromPtr(current.OverrideContent)
	case edit.RemoveOverride || (edit.OverrideContent != nil && strings.TrimSpace(*edit.OverrideContent) == ""):
		overrideChanged = current.OverrideContent != nil
	case edit.OverrideContent != nil:
		overrideChanged = *edit.OverrideContent != kit.FromPtr(current.OverrideContent)
	}
	if limit == 0 || (!composeChanged && !overrideChanged) {
		return nil, nil
	}
	data, err := json.Marshal(current)
	if err != nil {
		return nil, fmt.Errorf("encode Compose revision: %w", err)
	}
	encrypted, err := crypto.Encrypt(string(data))
	if err != nil {
		return nil, fmt.Errorf("encrypt Compose revision: %w", err)
	}
	now := time.Now().UTC()
	pending := &pendingRevision{
		limit:           limit,
		fileName:        current.ComposeFileName,
		overrideName:    kit.FromPtr(current.OverrideFileName),
		createdOverride: kit.Ternary(overrideChanged && current.OverrideFileName == nil, cmp.Or(req.restoreOverrideName, projects.DefaultComposeOverrideFileName), ""),
		multiFile:       current.MultiFile,
		row: database.CreateProjectRevisionParams{ //exhaustruct:enforce
			ID:          uuid.New().String(),
			CreatedAt:   now,
			UpdatedAt:   &now,
			ProjectID:   req.project.ID,
			Content:     encrypted,
			ContentHash: fmt.Sprintf("%x", sha256.Sum256(data)),
			CreatedBy:   cmp.Or(req.actor, "Arcane"),
			Source:      req.source,
		},
	}
	if err = s.db.CreateProjectRevision(ctx, pending.row); err != nil {
		return nil, fmt.Errorf("save Compose revision: %w", err)
	}
	return pending, nil
}

func (s *ProjectService) finishRevision(ctx context.Context, pending *pendingRevision, rollbackPath string) {
	if pending == nil {
		return
	}
	ctx = context.WithoutCancel(ctx)
	if rollbackPath != "" {
		// Keep the recovery copy unless rollback restored both file contents and absence.
		if pending.createdOverride != "" {
			_, statErr := acfs.Root{Path: rollbackPath}.Stat(ctx, "/"+pending.createdOverride, acfs.StatOptions{})
			if !errors.Is(statErr, fs.ErrNotExist) {
				return
			}
		}
		current, err := snapshotFiles{
			file:         filepath.Join(rollbackPath, pending.fileName),
			overridePath: pending.overrideName,
			multiFile:    pending.multiFile,
		}.read(ctx, rollbackPath)
		if err != nil || composeHash(current) != pending.row.ContentHash {
			return
		}
	}
	var err error
	if rollbackPath != "" {
		err = s.db.DeleteProjectRevision(ctx, database.DeleteProjectRevisionParams{ProjectID: pending.row.ProjectID, ID: pending.row.ID})
	} else {
		err = s.db.PruneProjectRevisions(ctx, database.PruneProjectRevisionsParams{ProjectID: pending.row.ProjectID, Keep: int64(pending.limit)})
	}
	if err != nil {
		slog.WarnContext(ctx, "Failed to clean up Compose revisions", "projectId", pending.row.ProjectID, "error", err)
	}
}
