package gitops

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/moby/patternmatcher"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	gitopssync "getarcane.dev/arcane/v3/internal/gitops/children/sync"
	projectInternal "getarcane.dev/arcane/v3/internal/project"
	"getarcane.dev/arcane/v3/internal/scheduler/flow"
	"getarcane.dev/arcane/v3/internal/scheduler/jobcontext"
	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/types/v3"
)

type discoveredStack struct {
	composePath string
	syncName    string
	projectName string
}

func (s *GitOpsSyncService) discover(ctx context.Context, parent *projectInternal.GitOpsSync, actor types.Actor, repoPath string, replay bool) (string, error) {
	stacks, err := s.scanStacks(ctx, parent, repoPath)
	if err != nil {
		return "", err
	}
	records, err := s.db.ListDiscoverableGitOpsSyncs(ctx, database.ListDiscoverableGitOpsSyncsParams{ //exhaustruct:enforce
		EnvironmentID: parent.EnvironmentID,
		ParentSyncID:  &parent.ID,
		RepositoryID:  parent.RepositoryID,
		Branch:        parent.Branch,
	})
	if err != nil {
		return "", fmt.Errorf("failed to load existing syncs: %w", err)
	}
	var children []database.GitOpsSync
	childrenByDir := make(map[string]database.GitOpsSync)
	claimed := make(map[string]bool)
	for _, record := range records {
		composePath := repositoryPath(record.ComposePath)
		if kit.FromPtr(record.ParentSyncID) == parent.ID {
			children = append(children, record)
			childrenByDir[path.Dir(composePath)] = record
		} else {
			claimed[composePath] = true
		}
	}

	found := len(stacks)
	// A stack stays with the sync that first delivered it; one that never did gives way.
	stacks = slices.DeleteFunc(stacks, func(stack discoveredStack) bool {
		return claimed[stack.composePath] && childrenByDir[path.Dir(stack.composePath)].LastSyncCommit == nil
	})

	matched, unmatched := matchDiscoveredSyncs(stacks, children, parent.TargetType)

	var created, synced, unchanged, removed int
	var failures []string
	retry := false
	// Removed first, so a stack that moved can reuse its ports.
	for _, child := range unmatched {
		if replay {
			// The pinned revision can be older than a run that finished since, so a stack missing from it may be new.
			failures = append(failures, fmt.Sprintf("remove %s: left for the next run", child.Name))
			continue
		}
		if stopErr := s.stillDiscovering(ctx, parent); stopErr != nil {
			return "", stopErr
		}
		// Changed settings also drop stacks, but only a compose file deleted from the stack's own source is pruned.
		prune := parent.DiscoverPrune && child.RepositoryID == parent.RepositoryID && child.Branch == parent.Branch && child.TargetType == parent.TargetType &&
			!s.repoService.FileExists(ctx, repoPath, child.ComposePath)
		if removeErr := s.removeDiscoveredSync(ctx, child, actor, prune); removeErr != nil {
			failures = append(failures, fmt.Sprintf("remove %s: %v", child.Name, removeErr))
			continue
		}
		removed++
	}
	for i, stack := range stacks {
		if stopErr := s.stillDiscovering(ctx, parent); stopErr != nil {
			return "", stopErr
		}
		child := matched[i]
		exists := child.ID != ""
		if saveErr := s.saveDiscoveredSync(ctx, parent, &child, stack); saveErr != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", stack.syncName, saveErr))
			continue
		}
		if !exists {
			created++
		}
		result, syncErr := s.PerformSync(ctx, SyncRequest{
			EnvironmentID:    parent.EnvironmentID,
			SyncID:           child.ID,
			Actor:            actor,
			Attempt:          parent.Attempt,
			ChangedFilesOnly: parent.ChangedFilesOnly || !gitopssync.RedeploysUnchanged(ctx, parent),
			clonePath:        repoPath,
		})
		syncErr = errors.Join(syncErr, jobcontext.Progress(ctx, types.TargetOutcome{
			ResourceType: "gitops_sync",
			ID:           child.ID,
			Status:       kit.Ternary(syncErr == nil, types.RunStatusSucceeded, types.RunStatusFailed),
		}))
		switch {
		case syncErr != nil:
			failures = append(failures, fmt.Sprintf("%s: %v", stack.syncName, syncErr))
			retry = retry || flow.Retryable(syncErr)
		case result.Skipped:
			unchanged++
		default:
			synced++
		}
	}

	summary := fmt.Sprintf("Discovered %d stack(s): %d created, %d synced, %d unchanged, %d removed, %d skipped",
		found, created, synced, unchanged, removed, found-len(stacks))
	if len(failures) > 0 {
		// Only the text is kept: a broken project binding would otherwise turn off auto-sync for every stack.
		err = errors.New(strings.Join(failures, "; "))
		if retry {
			err = common.Classify(common.ErrUnavailable, err)
		}
		return summary, err
	}
	return summary, nil
}

// matchDiscoveredSyncs pairs discovered stacks with existing child syncs.
// Exact directory matches win first (preserving compose-file renames in place); remaining stacks
// rebind to a unique unmatched child with the same project name and target type so moving stacks
// under a new directory or changing discoverPath keeps the existing sync and project binding.
func matchDiscoveredSyncs(stacks []discoveredStack, children []database.GitOpsSync, targetType string) ([]database.GitOpsSync, []database.GitOpsSync) {
	matched := make([]database.GitOpsSync, len(stacks))
	used := make([]bool, len(children))

	dirIndex := make(map[string]int, len(children))
	for i, child := range children {
		dirIndex[path.Dir(repositoryPath(child.ComposePath))] = i
	}
	for i, stack := range stacks {
		if childIdx, ok := dirIndex[path.Dir(stack.composePath)]; ok && !used[childIdx] {
			matched[i] = children[childIdx]
			used[childIdx] = true
		}
	}

	byProject := make(map[string][]int)
	for i, child := range children {
		if !used[i] && child.TargetType == targetType && child.ProjectName != "" {
			byProject[child.ProjectName] = append(byProject[child.ProjectName], i)
		}
	}
	for i, stack := range stacks {
		if matched[i].ID != "" {
			continue
		}
		if candidates := byProject[stack.projectName]; len(candidates) == 1 && !used[candidates[0]] {
			matched[i] = children[candidates[0]]
			used[candidates[0]] = true
		}
	}

	var unmatched []database.GitOpsSync
	for i, child := range children {
		if !used[i] {
			unmatched = append(unmatched, child)
		}
	}
	return matched, unmatched
}

// stillDiscovering stops a run whose sync was deleted, because its stacks no longer belong to it.
func (s *GitOpsSyncService) stillDiscovering(ctx context.Context, parent *projectInternal.GitOpsSync) error {
	if _, err := s.getSyncByID(ctx, parent.EnvironmentID, parent.ID, false); err != nil {
		return fmt.Errorf("discovery stopped: %w", err)
	}
	return nil
}

func (s *GitOpsSyncService) scanStacks(ctx context.Context, parent *projectInternal.GitOpsSync, repoPath string) ([]discoveredStack, error) {
	include, includeErr := patternmatcher.New(kit.Ternary(len(parent.DiscoverInclude) > 0, parent.DiscoverInclude, database.StringSlice{"**"}))
	exclude, excludeErr := patternmatcher.New(parent.DiscoverExclude)
	if err := errors.Join(includeErr, excludeErr); err != nil {
		return nil, fmt.Errorf("invalid discovery pattern: %w", err)
	}

	root := path.Join("/", parent.DiscoverPath)
	checkout := acfs.Root{Path: repoPath}
	var stacks []discoveredStack
	visit := func(dir string) (bool, error) {
		index := slices.IndexFunc(projects.ComposeFileCandidates, func(name string) bool {
			entry, statErr := checkout.Stat(ctx, path.Join(dir, name), acfs.StatOptions{FollowFinal: true})
			return statErr == nil && !entry.IsDirectory
		})
		if index < 0 {
			return false, nil
		}
		relativeDir := strings.Trim(strings.TrimPrefix(dir, root), "/")
		relativePath := path.Join(relativeDir, projects.ComposeFileCandidates[index])
		included, matchIncludeErr := include.MatchesOrParentMatches(relativePath)
		excluded, matchExcludeErr := exclude.MatchesOrParentMatches(relativePath)
		if err := errors.Join(matchIncludeErr, matchExcludeErr); err != nil || !included || excluded {
			return true, err
		}
		stack := discoveredStack{
			composePath: strings.TrimPrefix(path.Join(dir, projects.ComposeFileCandidates[index]), "/"),
			syncName:    strings.TrimSuffix(parent.Name+"/"+relativeDir, "/"),
			projectName: projects.SanitizeProjectName(kit.Ternary(relativeDir == "", parent.Name, strings.ReplaceAll(relativeDir, "/", "-"))),
		}
		if other := slices.IndexFunc(stacks, func(found discoveredStack) bool { return found.projectName == stack.projectName }); other >= 0 {
			return true, fmt.Errorf("%q and %q map to the same project name %q", stacks[other].composePath, stack.composePath, stack.projectName)
		}
		stacks = append(stacks, stack)
		return true, nil
	}

	// Compose files below a stack belong to that stack, so the walk stops there.
	if found, err := visit(root); err != nil || found {
		return stacks, err
	}
	if _, err := checkout.Walk(ctx, root, acfs.WalkOptions{}, func(entry acfs.Entry) error {
		if !entry.IsDirectory || entry.IsSymlink {
			return nil
		}
		if strings.HasPrefix(entry.Name, ".") {
			return fs.SkipDir
		}
		found, visitErr := visit(entry.Path)
		if visitErr == nil && found {
			return fs.SkipDir
		}
		return visitErr
	}); err != nil {
		return nil, fmt.Errorf("failed to scan %q for compose files: %w", root, err)
	}
	return stacks, nil
}

func repositoryPath(composePath string) string {
	return strings.TrimPrefix(path.Join("/", filepath.ToSlash(strings.TrimSpace(composePath))), "/")
}

// saveDiscoveredSync creates the stack's sync when it has none, then applies the settings it inherits from its parent.
func (s *GitOpsSyncService) saveDiscoveredSync(ctx context.Context, parent *projectInternal.GitOpsSync, child *database.GitOpsSync, stack discoveredStack) error {
	if err := validateSwarmStackName(parent.TargetType, cmp.Or(child.ProjectName, stack.projectName)); err != nil {
		return err
	}
	if child.ID == "" {
		if parent.TargetType == "swarm_stack" {
			if _, services, err := s.swarmService.GitOpsStackState(ctx, parent.EnvironmentID, stack.projectName); err == nil && len(services) > 0 {
				return common.Classify(common.ErrConflict, fmt.Errorf("a swarm stack named %q already exists; refusing to replace it", stack.projectName))
			}
		}
		created, err := s.createDiscoveredSync(ctx, parent, stack)
		if err != nil {
			return err
		}
		*child = created
	}

	if _, changed := inheritSettings(parent, *child, stack); !changed {
		return nil
	}
	// A run that is already going would replace the pending status with its own result.
	lease, err := s.waitForSync(ctx, child.ID)
	if err != nil {
		return err
	}
	defer lease.Release(ctx)
	return s.db.InTx(ctx, func(tx *database.Queries) error {
		current, currentErr := tx.GetGitOpsSyncForUpdate(ctx, child.ID)
		if currentErr != nil {
			return fmt.Errorf("failed to get sync: %w", currentErr)
		}
		if kit.FromPtr(current.ParentSyncID) != parent.ID {
			return common.Classify(common.ErrConflict, fmt.Errorf("sync %q no longer belongs to this discovery sync", current.Name))
		}
		update, _ := inheritSettings(parent, current, stack)
		if updateErr := tx.UpdateGitOpsSync(ctx, update); updateErr != nil {
			return fmt.Errorf("failed to update sync: %w", updateErr)
		}
		return nil
	})
}

func (s *GitOpsSyncService) createDiscoveredSync(ctx context.Context, parent *projectInternal.GitOpsSync, stack discoveredStack) (database.GitOpsSync, error) {
	child := projectInternal.GitOpsSync{
		ParentSyncID:         &parent.ID,
		Name:                 stack.syncName,
		EnvironmentID:        parent.EnvironmentID,
		RepositoryID:         parent.RepositoryID,
		Branch:               parent.Branch,
		ComposePath:          stack.composePath,
		ProjectName:          stack.projectName,
		Mode:                 types.GitOpsSyncModeDeploy,
		SyncInterval:         parent.SyncInterval,
		LastSyncStatus:       new("pending"),
		EnvContent:           parent.EnvContent,
		TargetType:           parent.TargetType,
		SyncDirectory:        parent.SyncDirectory,
		PullImageAfterSync:   parent.PullImageAfterSync,
		RedeployPolicy:       parent.RedeployPolicy,
		RedeployAfterSync:    parent.RedeployAfterSync,
		MaxSyncFiles:         parent.MaxSyncFiles,
		MaxSyncTotalSize:     parent.MaxSyncTotalSize,
		MaxSyncBinarySize:    parent.MaxSyncBinarySize,
		PreDeployScriptPath:  parent.PreDeployScriptPath,
		PreDeployRunnerImage: parent.PreDeployRunnerImage,
		PreDeployEnv:         parent.PreDeployEnv,
		PreDeployExtraMounts: parent.PreDeployExtraMounts,
		PreDeployTimeoutSec:  parent.PreDeployTimeoutSec,
		PreDeployNetworkMode: parent.PreDeployNetworkMode,
	}
	err := s.db.InTx(ctx, func(tx *database.Queries) error {
		_, lockErr := tx.LockGitOpsSync(ctx, parent.ID)
		if errors.Is(lockErr, sql.ErrNoRows) {
			return common.Classify(common.ErrNotFound, errors.New("the discovery sync was deleted"))
		}
		if lockErr != nil {
			return fmt.Errorf("failed to lock discovery sync: %w", lockErr)
		}
		siblings, listErr := tx.ListDiscoveredComposePaths(ctx, &parent.ID)
		if listErr != nil {
			return fmt.Errorf("failed to load existing syncs: %w", listErr)
		}
		if index := slices.IndexFunc(siblings, func(sibling database.ListDiscoveredComposePathsRow) bool {
			return path.Dir(repositoryPath(sibling.ComposePath)) == path.Dir(stack.composePath)
		}); index >= 0 {
			existing, getErr := tx.GetGitOpsSync(ctx, siblings[index].ID)
			child.GitOpsSync = existing
			return getErr
		}
		return s.createSyncRecord(ctx, tx, &child)
	})
	return child.GitOpsSync, err
}

func inheritSettings(parent *projectInternal.GitOpsSync, child database.GitOpsSync, stack discoveredStack) (database.UpdateGitOpsSyncParams, bool) {
	envContent := parent.EnvContent
	if envContent == nil && child.EnvContent != nil {
		envContent = new("")
	}
	changed := !reflect.DeepEqual([]any{
		child.RepositoryID, child.Branch, child.ComposePath, child.EnvContent, child.TargetType, child.SyncDirectory, child.PullImageAfterSync,
		child.RedeployPolicy, child.RedeployAfterSync, child.MaxSyncFiles, child.MaxSyncTotalSize, child.MaxSyncBinarySize,
		child.PreDeployScriptPath, child.PreDeployRunnerImage, child.PreDeployEnv, child.PreDeployExtraMounts, child.PreDeployTimeoutSec, child.PreDeployNetworkMode,
	}, []any{
		parent.RepositoryID, parent.Branch, stack.composePath, envContent, parent.TargetType, parent.SyncDirectory, parent.PullImageAfterSync,
		parent.RedeployPolicy, parent.RedeployAfterSync, parent.MaxSyncFiles, parent.MaxSyncTotalSize, parent.MaxSyncBinarySize,
		parent.PreDeployScriptPath, parent.PreDeployRunnerImage, parent.PreDeployEnv, parent.PreDeployExtraMounts, parent.PreDeployTimeoutSec, parent.PreDeployNetworkMode,
	})
	return database.UpdateGitOpsSyncParams{
		ID:                      child.ID,
		UpdatedAt:               new(time.Now().UTC()),
		Name:                    &stack.syncName,
		RepositoryID:            &parent.RepositoryID,
		Branch:                  &parent.Branch,
		ComposePath:             &stack.composePath,
		SetEnvContent:           true,
		EnvContent:              envContent,
		TargetType:              &parent.TargetType,
		SyncDirectory:           &parent.SyncDirectory,
		PullImageAfterSync:      &parent.PullImageAfterSync,
		RedeployPolicy:          &parent.RedeployPolicy,
		RedeployAfterSync:       &parent.RedeployAfterSync,
		MaxSyncFiles:            new(int64(parent.MaxSyncFiles)),
		MaxSyncTotalSize:        &parent.MaxSyncTotalSize,
		MaxSyncBinarySize:       &parent.MaxSyncBinarySize,
		SetPreDeployScriptPath:  true,
		PreDeployScriptPath:     parent.PreDeployScriptPath,
		SetPreDeployRunnerImage: true,
		PreDeployRunnerImage:    parent.PreDeployRunnerImage,
		SetPreDeployEnv:         true,
		PreDeployEnv:            parent.PreDeployEnv,
		SetPreDeployExtraMounts: true,
		PreDeployExtraMounts:    parent.PreDeployExtraMounts,
		PreDeployTimeoutSec:     new(int64(parent.PreDeployTimeoutSec)),
		PreDeployNetworkMode:    &parent.PreDeployNetworkMode,
		// A new name alone needs no sync.
		LastSyncStatus: kit.Ternary(changed, new("pending"), nil),
	}, changed || child.Name != stack.syncName
}

func (s *GitOpsSyncService) removeDiscoveredSync(ctx context.Context, child database.GitOpsSync, actor types.Actor, prune bool) error {
	lease, err := s.waitForSync(ctx, child.ID)
	if err != nil {
		return err
	}
	defer lease.Release(ctx)
	current, err := s.db.GetGitOpsSync(ctx, child.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to get sync: %w", err)
	}
	if kit.FromPtr(current.ParentSyncID) != kit.FromPtr(child.ParentSyncID) {
		return common.Classify(common.ErrConflict, errors.New("the sync no longer belongs to this discovery sync"))
	}
	if projectID := kit.FromPtr(current.ProjectID); prune && projectID != "" && current.TargetType != "swarm_stack" {
		project, found, findErr := s.projectService.FindProjectByID(ctx, projectID)
		if findErr != nil {
			return fmt.Errorf("failed to get project %s: %w", projectID, findErr)
		}
		if found && kit.FromPtr(project.GitOpsManagedBy) == current.ID {
			destroyErr := s.projectService.DestroyProject(ctx, projectID, types.ProjectDestroyOptions{RemoveFiles: true}, actor)
			if destroyErr != nil && !errors.Is(destroyErr, common.ErrProjectNotFound) {
				return destroyErr
			}
		}
	}
	return s.deleteLeasedSync(ctx, current, SyncDelete{Actor: actor, RemoveStack: prune})
}
