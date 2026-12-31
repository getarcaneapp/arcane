package gitops

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"

	"getarcane.dev/arcane/v3/internal/database"
	projectInternal "getarcane.dev/arcane/v3/internal/project"
	"getarcane.dev/types/v3"
)

func (s *GitOpsSyncService) checkDrift(ctx context.Context, record *projectInternal.GitOpsSync) (*types.GitOpsDrift, error) {
	// A discovery sync owns no files itself.
	if record.Mode == types.GitOpsSyncModeDiscover {
		return nil, s.checkDiscoveredDrift(ctx, record.ID)
	}
	var files, runtime []string
	var filesKnown, runtimeKnown bool
	if record.TargetType == "swarm_stack" {
		dir, services, err := s.swarmService.GitOpsStackState(ctx, record.EnvironmentID, record.ProjectName)
		if dir != "" {
			files, filesKnown = managedFileChanges(ctx, dir, record.ManagedHashes)
		}
		if err == nil && record.DeployedServices != nil {
			runtime = stackRuntimeChanges(record.DeployedServices, services)
			runtimeKnown = true
		}
	} else if record.Project != nil && record.Mode != types.GitOpsSyncModeBackup {
		hashes := record.ManagedHashes
		if record.Mode == types.GitOpsSyncModeBidirectional {
			hashes = record.BackupSnapshot()
		}
		files, filesKnown = managedFileChanges(ctx, record.Project.Path, hashes)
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
	encoded, err := json.Marshal(drift)
	if err != nil {
		return drift, err
	}
	return drift, s.db.SetGitOpsDrift(ctx, database.SetGitOpsDriftParams{ //exhaustruct:enforce
		Drift:            new(string(encoded)),
		ID:               record.ID,
		CheckedUpdatedAt: record.UpdatedAt,
	})
}

func (s *GitOpsSyncService) checkDiscoveredDrift(ctx context.Context, parentID string) error {
	rows, err := s.db.ListDiscoveredGitOpsSyncs(ctx, &parentID)
	if err != nil {
		return err
	}
	projectIDs := make(database.IDs, 0, len(rows))
	for _, row := range rows {
		if row.ProjectID != nil {
			projectIDs = append(projectIDs, *row.ProjectID)
		}
	}
	projectsByID := make(map[string]*database.Project, len(projectIDs))
	if len(projectIDs) > 0 {
		records, projectsErr := s.db.ListAllProjects(ctx, projectIDs)
		if projectsErr != nil {
			return projectsErr
		}
		for i := range records {
			projectsByID[records[i].ID] = &records[i]
		}
	}
	for _, row := range rows {
		child, loadErr := projectInternal.LoadGitOpsSync(row)
		if loadErr != nil {
			err = errors.Join(err, loadErr)
			continue
		}
		child.Project = projectsByID[kit.FromPtr(row.ProjectID)]
		_, childErr := s.checkDrift(ctx, child)
		err = errors.Join(err, childErr)
	}
	return err
}

func stackRuntimeChanges(expected *projectInternal.GitOpsDeployment, services map[string]types.SwarmServiceSummary) []string {
	var changes []string
	for name, want := range expected.Services {
		actual, ok := services[name]
		if !ok {
			changes = append(changes, name+": missing service")
			continue
		}
		// Swarm may pin a tag to a digest when resolving the service image.
		image, _, _ := strings.Cut(actual.Image, "@")
		if actual.Image != want.Image && image != want.Image {
			changes = append(changes, name+": image changed")
		}
		switch {
		case actual.Mode != cmp.Or(want.Mode, "replicated"):
			changes = append(changes, name+": service mode changed")
		case strings.HasPrefix(actual.Mode, "replicated") && actual.Replicas != uint64(max(0, want.Replicas)):
			changes = append(changes, fmt.Sprintf("%s: %d replicas, expected %d", name, actual.Replicas, want.Replicas))
		// Swarm accepts a service update before its tasks have started or drained.
		case !strings.HasSuffix(actual.Mode, "-job") && actual.RunningReplicas != actual.Replicas && time.Since(actual.UpdatedAt) > 30*time.Second:
			changes = append(changes, fmt.Sprintf("%s: %d of %d replicas running", name, actual.RunningReplicas, actual.Replicas))
		}
	}
	for name := range services {
		if _, ok := expected.Services[name]; !ok {
			changes = append(changes, name+": unexpected service")
		}
	}
	slices.Sort(changes)
	return changes
}

func managedFileChanges(ctx context.Context, dir string, hashes map[string]string) ([]string, bool) {
	if len(hashes) == 0 {
		return nil, false
	}
	root := acfs.Root{Path: dir}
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
