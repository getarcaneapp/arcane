package gitops

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/moby/patternmatcher"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	gitopssync "getarcane.dev/arcane/v3/internal/gitops/children/sync"
	projectInternal "getarcane.dev/arcane/v3/internal/project"
	"getarcane.dev/arcane/v3/internal/scheduler/jobcontext"
	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/types/v3"
)

type discoveredStack struct {
	composePath string
	syncName    string
	projectName string
}

func (s *GitOpsSyncService) discover(ctx context.Context, parent *projectInternal.GitOpsSync, actor types.Actor, repoPath string) (string, error) {
	stacks, err := s.scanStacks(ctx, parent, repoPath)
	if err != nil {
		return "", err
	}
	var records []projectInternal.GitOpsSync
	if err = s.db.WithContext(ctx).
		Where("environment_id = ? AND (parent_sync_id = ? OR (repository_id = ? AND branch = ?))", parent.EnvironmentID, parent.ID, parent.RepositoryID, parent.Branch).
		Find(&records).Error; err != nil {
		return "", fmt.Errorf("failed to load existing syncs: %w", err)
	}
	// Keyed by directory, so renaming a compose file keeps its project.
	children := make(map[string]projectInternal.GitOpsSync)
	claimed := make(map[string]bool)
	for _, record := range records {
		composePath := path.Clean(filepath.ToSlash(strings.TrimSpace(record.ComposePath)))
		if kit.FromPtr(record.ParentSyncID) == parent.ID {
			children[path.Dir(composePath)] = record
		} else {
			claimed[composePath] = true
		}
	}

	var created, synced, unchanged, removed, skipped int
	var failures []string
	// Removed first, so a stack that moved can reuse its ports.
	for dir, child := range children {
		if slices.ContainsFunc(stacks, func(stack discoveredStack) bool { return path.Dir(stack.composePath) == dir }) {
			continue
		}
		// A changed filter also drops stacks, but only a compose file missing from Git is pruned.
		prune := parent.DiscoverPrune && !s.repoService.FileExists(ctx, repoPath, child.ComposePath)
		if removeErr := s.removeDiscoveredSync(ctx, child, actor, prune); removeErr != nil {
			failures = append(failures, fmt.Sprintf("remove %s: %v", child.Name, removeErr))
			continue
		}
		removed++
	}
	for _, stack := range stacks {
		if claimed[stack.composePath] {
			skipped++
			continue
		}
		child, exists := children[path.Dir(stack.composePath)]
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
		case result.Skipped:
			unchanged++
		default:
			synced++
		}
	}

	summary := fmt.Sprintf("Discovered %d stack(s): %d created, %d synced, %d unchanged, %d removed, %d skipped",
		len(stacks), created, synced, unchanged, removed, skipped)
	if len(failures) > 0 {
		// Only the text is kept: a broken project binding would otherwise turn off auto-sync for every stack.
		return summary, errors.New(strings.Join(failures, "; "))
	}
	return summary, nil
}

func (s *GitOpsSyncService) scanStacks(ctx context.Context, parent *projectInternal.GitOpsSync, repoPath string) ([]discoveredStack, error) {
	include, includeErr := patternmatcher.New(kit.Ternary(len(parent.DiscoverInclude) > 0, parent.DiscoverInclude, database.StringSlice{"**"}))
	exclude, excludeErr := patternmatcher.New(parent.DiscoverExclude)
	if err := errors.Join(includeErr, excludeErr); err != nil {
		return nil, fmt.Errorf("invalid discovery pattern: %w", err)
	}

	root := path.Join("/", parent.DiscoverPath)
	var stacks []discoveredStack
	visit := func(dir string) (bool, error) {
		index := slices.IndexFunc(projects.ComposeFileCandidates, func(name string) bool {
			return s.repoService.FileExists(ctx, repoPath, path.Join(dir, name))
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
	if _, err := (acfs.Root{Path: repoPath}).Walk(ctx, root, acfs.WalkOptions{}, func(entry acfs.Entry) error {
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

// saveDiscoveredSync creates the stack's sync when it has none, then applies the settings it inherits from its parent.
func (s *GitOpsSyncService) saveDiscoveredSync(ctx context.Context, parent, child *projectInternal.GitOpsSync, stack discoveredStack) error {
	if child.ID == "" {
		*child = projectInternal.GitOpsSync{
			ParentSyncID:  &parent.ID,
			EnvironmentID: parent.EnvironmentID,
			RepositoryID:  parent.RepositoryID,
			ProjectName:   stack.projectName,
			Mode:          types.GitOpsSyncModeDeploy,
			SyncInterval:  parent.SyncInterval,
		}
	}
	if err := validateSwarmStackName(parent.TargetType, child.ProjectName); err != nil {
		return err
	}
	if child.ID == "" {
		if _, err := s.insertSyncRecord(ctx, child, types.GitOpsSync{Name: stack.syncName, RepositoryID: parent.RepositoryID}, nil, child.Mode); err != nil {
			return err
		}
	}

	envContent := parent.EnvContent
	if envContent == nil && child.EnvContent != nil {
		envContent = new("")
	}
	updates := make(map[string]any)
	for column, value := range map[string][2]any{
		"name":                    {child.Name, stack.syncName},
		"repository_id":           {child.RepositoryID, parent.RepositoryID},
		"branch":                  {child.Branch, parent.Branch},
		"compose_path":            {child.ComposePath, stack.composePath},
		"env_content":             {child.EnvContent, envContent},
		"target_type":             {child.TargetType, parent.TargetType},
		"sync_directory":          {child.SyncDirectory, parent.SyncDirectory},
		"pull_image_after_sync":   {child.PullImageAfterSync, parent.PullImageAfterSync},
		"redeploy_policy":         {child.RedeployPolicy, parent.RedeployPolicy},
		"redeploy_after_sync":     {child.RedeployAfterSync, parent.RedeployAfterSync},
		"max_sync_files":          {child.MaxSyncFiles, parent.MaxSyncFiles},
		"max_sync_total_size":     {child.MaxSyncTotalSize, parent.MaxSyncTotalSize},
		"max_sync_binary_size":    {child.MaxSyncBinarySize, parent.MaxSyncBinarySize},
		"pre_deploy_script_path":  {child.PreDeployScriptPath, parent.PreDeployScriptPath},
		"pre_deploy_runner_image": {child.PreDeployRunnerImage, parent.PreDeployRunnerImage},
		"pre_deploy_env":          {child.PreDeployEnv, parent.PreDeployEnv},
		"pre_deploy_extra_mounts": {child.PreDeployExtraMounts, parent.PreDeployExtraMounts},
		"pre_deploy_timeout_sec":  {child.PreDeployTimeoutSec, parent.PreDeployTimeoutSec},
		"pre_deploy_network_mode": {child.PreDeployNetworkMode, parent.PreDeployNetworkMode},
	} {
		if !reflect.DeepEqual(value[0], value[1]) {
			updates[column] = value[1]
		}
	}
	if len(updates) == 0 {
		return nil
	}
	updates["last_sync_status"] = "pending"
	if err := s.db.WithContext(ctx).Model(&projectInternal.GitOpsSync{}).Where("id = ?", child.ID).Updates(updates).Error; err != nil {
		return fmt.Errorf("failed to update sync: %w", err)
	}
	return nil
}

func (s *GitOpsSyncService) removeDiscoveredSync(ctx context.Context, child projectInternal.GitOpsSync, actor types.Actor, prune bool) error {
	if projectID := kit.FromPtr(child.ProjectID); prune && projectID != "" {
		if err := s.projectService.DestroyProject(ctx, projectID, types.ProjectDestroyOptions{RemoveFiles: true}, actor); err != nil && !errors.Is(err, common.ErrProjectNotFound) {
			return err
		}
	}
	return s.DeleteSync(ctx, child.EnvironmentID, child.ID, SyncDelete{Actor: actor, RemoveStack: prune})
}
