package gitops

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"kit.getarcane.app/acfs"

	projectInternal "getarcane.dev/arcane/v3/internal/project"
	"getarcane.dev/types/v3"
)

func (s *GitOpsSyncService) checkDrift(ctx context.Context, record *projectInternal.GitOpsSync) (*types.GitOpsDrift, error) {
	var files, runtime []string
	var filesKnown, runtimeKnown bool
	if record.Project != nil && record.Mode != types.GitOpsSyncModeBackup {
		files, filesKnown = managedFileChanges(ctx, record)
		runtime, runtimeKnown = s.projectService.GitOpsRuntimeDrift(ctx, record)
	}
	status := "unknown"
	switch {
	case len(files) > 0 && len(runtime) > 0:
		status = "both"
	case len(files) > 0:
		status = "configuration"
	case len(runtime) > 0:
		status = "runtime"
	case filesKnown && runtimeKnown:
		status = "in_sync"
	}
	drift := &types.GitOpsDrift{ //exhaustruct:enforce
		Status: status, Configuration: files, Runtime: runtime, CheckedAt: time.Now().UTC(),
	}
	err := s.db.WithContext(ctx).
		Model(&projectInternal.GitOpsSync{}).
		Where("id = ? AND updated_at = ?", record.ID, record.UpdatedAt).
		Select("Drift").
		UpdateColumns(projectInternal.GitOpsSync{Drift: drift}).
		Error
	return drift, err
}

func managedFileChanges(ctx context.Context, record *projectInternal.GitOpsSync) ([]string, bool) {
	hashes := record.ManagedHashes
	if record.Mode == types.GitOpsSyncModeBidirectional {
		hashes = record.BackupSnapshot()
	}
	if len(hashes) == 0 {
		return nil, false
	}
	root := acfs.Root{Path: record.Project.Path}
	var changes []string
	known := true
	for path, expected := range hashes {
		if ctx.Err() != nil {
			return nil, false
		}
		h := sha256.New()
		_, err := root.ReadTo(ctx, "/"+path, h, 0)
		switch {
		case errors.Is(err, os.ErrNotExist):
			if expected != "" {
				changes = append(changes, "Missing: "+path)
			}
		case errors.Is(err, acfs.ErrNotFile), errors.Is(err, acfs.ErrIsDirectory):
			changes = append(changes, "Modified: "+path)
		case err != nil:
			known = false
		case expected == "":
			changes = append(changes, "Unexpected: "+path)
		case !strings.HasPrefix(expected, hex.EncodeToString(h.Sum(nil))):
			changes = append(changes, "Modified: "+path)
		}
	}
	slices.Sort(changes)
	return changes, known
}
