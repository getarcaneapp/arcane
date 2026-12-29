package gitops

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	goGit "github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/go-git/go-git/v6/plumbing/transport"
	"gorm.io/gorm/clause"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"

	"getarcane.dev/arcane/v3/internal/common"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	gitopssync "getarcane.dev/arcane/v3/internal/gitops/children/sync"
	projectInternal "getarcane.dev/arcane/v3/internal/project"
	"getarcane.dev/arcane/v3/internal/scheduler/jobcontext"
	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/types/v3"
)

type (
	discoveredStack struct {
		ComposePath string
		RelDir      string
		Name        string
		ProjectName string
	}

	commitDiffResult struct {
		paths     []string
		available bool
	}

	discoverCounters struct {
		total     int
		created   int
		synced    int
		unchanged int
		removed   int
		skipped   int
	}
)

const discoverShallowDepth = 32

func (s *GitOpsSyncService) performDiscover(
	ctx, syncCtx context.Context,
	syncTimeout time.Duration,
	parent *projectInternal.GitOpsSync,
	req SyncRequest,
	result *types.GitOpsSyncResult,
) (*types.GitOpsSyncResult, error) {
	if parent.Repository == nil {
		return result, s.failDiscoverSync(ctx, result, parent, req.Actor, "Repository not found", errors.New("repository not found"))
	}

	authConfig, err := s.repoService.GetAuthConfig(syncCtx, parent.Repository)
	if err != nil {
		return result, s.failDiscoverSync(ctx, result, parent, req.Actor, "Failed to get authentication config", err)
	}

	depth := 1
	if kit.FromPtr(parent.LastSyncCommit) != "" {
		depth = discoverShallowDepth
	}
	repoPath, err := s.repoService.Clone(syncCtx, parent.Repository.URL, parent.Branch, authConfig, depth)
	if err != nil {
		if !errors.Is(err, transport.ErrAuthenticationRequired) && !errors.Is(err, transport.ErrAuthorizationFailed) && !errors.Is(err, transport.ErrRepositoryNotFound) {
			err = common.Classify(common.ErrUnavailable, err)
		}
		return result, s.failDiscoverSync(ctx, result, parent, req.Actor, "Failed to clone repository", err)
	}
	defer s.repoService.Discard(context.WithoutCancel(ctx), repoPath)

	repo, err := goGit.PlainOpen(repoPath)
	if err != nil {
		return result, s.failDiscoverSync(ctx, result, parent, req.Actor, "Failed to open repository", err)
	}
	defer func() { _ = repo.Close() }()

	head, err := repo.Head()
	if err != nil {
		return result, s.failDiscoverSync(ctx, result, parent, req.Actor, "GitOps source revision is unavailable", err)
	}
	headHash := head.Hash()
	headCommit, err := repo.CommitObject(headHash)
	if err != nil {
		return result, s.failDiscoverSync(ctx, result, parent, req.Actor, "Failed to read HEAD commit", err)
	}
	commitMessage, _, _ := strings.Cut(strings.TrimSpace(headCommit.Message), "\n")
	clone := gitopssync.CloneSource{
		RepoPath:      repoPath,
		CommitHash:    headHash.String(),
		CommitMessage: commitMessage,
	}

	stacks, err := scanDiscoveredStacks(syncCtx, repoPath, parent)
	if err != nil {
		return result, s.failDiscoverSync(ctx, result, parent, req.Actor, "Failed to scan repository for compose files", err)
	}

	return s.reconcileDiscoveredStacks(ctx, syncCtx, syncTimeout, parent, req, result, repo, headCommit, clone, stacks)
}

func scanDiscoveredStacks(ctx context.Context, repoPath string, parent *projectInternal.GitOpsSync) ([]discoveredStack, error) {
	basePath, err := cleanDiscoverPath(parent.DiscoverPath)
	if err != nil {
		return nil, err
	}
	root := acfs.Root{Path: repoPath}
	startLogical := "/"
	if basePath != "" {
		startLogical = "/" + basePath
		stat, statErr := root.Stat(ctx, startLogical, acfs.StatOptions{})
		if statErr != nil {
			if errors.Is(statErr, fs.ErrNotExist) {
				return nil, fmt.Errorf("discovery path %q not found in repository", basePath)
			}
			return nil, fmt.Errorf("inspect discovery path %q: %w", basePath, statErr)
		}
		if !stat.IsDirectory {
			return nil, fmt.Errorf("discovery path %q is not a directory", basePath)
		}
	}

	var stacks []discoveredStack
	if walkErr := walkDiscoverDir(ctx, root, basePath, startLogical, parent, &stacks); walkErr != nil {
		return nil, walkErr
	}
	slices.SortFunc(stacks, func(a, b discoveredStack) int {
		return strings.Compare(a.ComposePath, b.ComposePath)
	})

	seenProjects := make(map[string]string, len(stacks))
	for _, stack := range stacks {
		key := projects.SanitizeProjectName(stack.ProjectName)
		if existing, exists := seenProjects[key]; exists {
			return nil, fmt.Errorf("discovered compose files %q and %q map to the same project name %q", existing, stack.ComposePath, key)
		}
		seenProjects[key] = stack.ComposePath
	}
	return stacks, nil
}

func walkDiscoverDir(
	ctx context.Context,
	root acfs.Root,
	basePath, logicalDir string,
	parent *projectInternal.GitOpsSync,
	stacks *[]discoveredStack,
) error {
	entries, err := root.List(ctx, logicalDir)
	if err != nil {
		return fmt.Errorf("list directory %q: %w", logicalDir, err)
	}

	files := make(map[string]struct{}, len(entries))
	var subdirs []acfs.Entry
	for _, entry := range entries {
		if entry.Name == ".git" || strings.HasPrefix(entry.Name, ".") {
			continue
		}
		if entry.IsDirectory {
			subdirs = append(subdirs, entry)
			continue
		}
		files[entry.Name] = struct{}{}
	}

	for _, candidate := range projects.ComposeFileCandidates {
		if _, found := files[candidate]; !found {
			continue
		}
		repoRelDir := strings.TrimPrefix(logicalDir, "/")
		composePath := path.Join(repoRelDir, candidate)
		relDir := relativeToBase(basePath, repoRelDir)
		relCompose := path.Join(kit.Ternary(relDir == ".", "", relDir), candidate)
		if matchesDiscoverFilters(parent.DiscoverInclude, parent.DiscoverExclude, relDir, relCompose) {
			*stacks = append(*stacks, discoveredStack{
				ComposePath: composePath,
				RelDir:      relDir,
				Name:        discoverChildSyncName(parent.Name, relDir),
				ProjectName: discoverProjectName(parent.Name, relDir),
			})
		}
		// Do not descend into subdirectories once a compose file defines a stack here.
		return nil
	}

	slices.SortFunc(subdirs, func(a, b acfs.Entry) int {
		return strings.Compare(a.Name, b.Name)
	})
	for _, dir := range subdirs {
		if walkErr := walkDiscoverDir(ctx, root, basePath, dir.Path, parent, stacks); walkErr != nil {
			return walkErr
		}
	}
	return nil
}

func relativeToBase(basePath, repoRelDir string) string {
	if basePath == "" {
		return cmp.Or(repoRelDir, ".")
	}
	if repoRelDir == basePath {
		return "."
	}
	return cmp.Or(strings.TrimPrefix(repoRelDir, basePath+"/"), ".")
}

func matchesDiscoverFilters(include, exclude []string, relDir, relCompose string) bool {
	if len(include) > 0 {
		matched := slices.ContainsFunc(include, func(pattern string) bool {
			return matchDiscoverPattern(pattern, relDir, relCompose)
		})
		if !matched {
			return false
		}
	}
	if len(exclude) > 0 {
		excluded := slices.ContainsFunc(exclude, func(pattern string) bool {
			return matchDiscoverPattern(pattern, relDir, relCompose)
		})
		if excluded {
			return false
		}
	}
	return true
}

func discoverChildSyncName(parentName, relDir string) string {
	if relDir == "." || relDir == "" {
		return parentName
	}
	return parentName + "/" + relDir
}

func discoverProjectName(parentName, relDir string) string {
	if relDir == "." || relDir == "" {
		return projects.SanitizeProjectName(parentName)
	}
	return projects.SanitizeProjectName(strings.ReplaceAll(relDir, "/", "-"))
}

func (s *GitOpsSyncService) reconcileDiscoveredStacks(
	ctx, syncCtx context.Context,
	syncTimeout time.Duration,
	parent *projectInternal.GitOpsSync,
	req SyncRequest,
	result *types.GitOpsSyncResult,
	repo *goGit.Repository,
	headCommit *object.Commit,
	clone gitopssync.CloneSource,
	stacks []discoveredStack,
) (*types.GitOpsSyncResult, error) {
	var existingChildren []projectInternal.GitOpsSync
	if err := s.db.WithContext(syncCtx).
		Where("environment_id = ? AND parent_sync_id = ?", parent.EnvironmentID, parent.ID).
		Find(&existingChildren).Error; err != nil {
		return result, s.failDiscoverSync(ctx, result, parent, req.Actor, "Failed to load managed child syncs", err)
	}
	childByPath := make(map[string]*projectInternal.GitOpsSync, len(existingChildren))
	for i := range existingChildren {
		existingChildren[i].Repository = parent.Repository
		childByPath[path.Clean(filepath.ToSlash(existingChildren[i].ComposePath))] = &existingChildren[i]
	}

	var standalonePaths []string
	if err := s.db.WithContext(syncCtx).Model(&projectInternal.GitOpsSync{}).
		Where("environment_id = ? AND repository_id = ? AND branch = ? AND parent_sync_id IS NULL AND mode <> ?",
			parent.EnvironmentID, parent.RepositoryID, parent.Branch, types.GitOpsSyncModeDiscover).
		Pluck("compose_path", &standalonePaths).Error; err != nil {
		return result, s.failDiscoverSync(ctx, result, parent, req.Actor, "Failed to check existing GitOps syncs", err)
	}
	standaloneSet := make(map[string]struct{}, len(standalonePaths))
	for _, p := range standalonePaths {
		if cleaned := path.Clean(filepath.ToSlash(strings.TrimSpace(p))); cleaned != "" && cleaned != "." {
			standaloneSet[cleaned] = struct{}{}
		}
	}

	run, hasRun := jobcontext.Run(ctx)
	manualAlwaysRedeploy := !req.ChangedFilesOnly &&
		parent.EffectiveRedeployPolicy() == types.GitOpsRedeployPolicyAlways &&
		(!hasRun || run.Trigger == "manual" || (run.JobID == "" && run.Trigger == ""))

	diffCache := make(map[string]commitDiffResult)
	discoveredSet := make(map[string]struct{}, len(stacks))
	counts := discoverCounters{total: len(stacks)}
	var failures []string

	for _, stack := range stacks {
		cleanedPath := path.Clean(filepath.ToSlash(stack.ComposePath))
		discoveredSet[cleanedPath] = struct{}{}

		if _, occupied := standaloneSet[cleanedPath]; occupied {
			counts.skipped++
			continue
		}

		child, exists := childByPath[cleanedPath]
		isNew := !exists
		configChanged := false
		if isNew {
			var createErr error
			child, createErr = s.createDiscoveredChildSync(syncCtx, parent, stack)
			if createErr != nil {
				failures = append(failures, fmt.Sprintf("%s: %v", stack.ProjectName, createErr))
				continue
			}
			counts.created++
		} else {
			var updateErr error
			configChanged, updateErr = s.syncDiscoveredChildConfig(syncCtx, parent, child, stack)
			if updateErr != nil {
				failures = append(failures, fmt.Sprintf("%s: %v", stack.ProjectName, updateErr))
				continue
			}
		}

		needsSync := isNew || configChanged || manualAlwaysRedeploy ||
			child.PendingRedeploy ||
			kit.FromPtr(child.LastSyncStatus) != "success" ||
			childNeedsSyncForRevision(syncCtx, repo, headCommit, child, diffCache)

		if !needsSync {
			if touchErr := s.db.WithContext(syncCtx).Model(&projectInternal.GitOpsSync{}).
				Where("id = ?", child.ID).
				Updates(map[string]any{"last_sync_at": time.Now(), "last_sync_commit": clone.CommitHash}).Error; touchErr != nil {
				slog.WarnContext(ctx, "Failed to update unchanged child sync timestamp", "syncId", child.ID, "error", touchErr)
			}
			counts.unchanged++
			continue
		}

		if syncErr := s.runDiscoveredChildSync(ctx, syncCtx, syncTimeout, child, req, clone); syncErr != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", child.Name, syncErr))
			continue
		}
		counts.synced++
	}

	for composePath, child := range childByPath {
		if _, stillPresent := discoveredSet[composePath]; stillPresent {
			continue
		}
		if rmErr := s.removeDiscoveredChildSync(syncCtx, parent, child, req.Actor); rmErr != nil {
			failures = append(failures, fmt.Sprintf("remove %s: %v", child.Name, rmErr))
			continue
		}
		counts.removed++
	}

	summary := formatDiscoverSummary(counts)
	if len(failures) > 0 {
		errMsg := strings.Join(failures, "; ")
		result.Success = false
		result.Message = summary
		result.Error = &errMsg
		s.updateDiscoverStatus(ctx, parent, "failed", errMsg, "")
		return result, fmt.Errorf("discovery completed with %d failure(s): %s", len(failures), errMsg)
	}

	s.updateDiscoverStatus(ctx, parent, "success", "", clone.CommitHash)
	result.Success = true
	result.Message = summary
	_, _ = s.eventService.CreateEvent(ctx, eventInternal.CreateEventRequest{
		Type:          eventInternal.EventTypeGitSyncRun,
		Severity:      eventInternal.EventSeveritySuccess,
		Title:         "Git discovery sync completed",
		Description:   fmt.Sprintf("Synced discovery '%s': %s", parent.Name, summary),
		ResourceType:  new("git_sync"),
		ResourceID:    new(parent.ID),
		ResourceName:  new(parent.Name),
		UserID:        new(req.Actor.ID),
		Username:      new(req.Actor.Username),
		EnvironmentID: new(parent.EnvironmentID),
	})
	return result, nil
}

func (s *GitOpsSyncService) createDiscoveredChildSync(
	ctx context.Context,
	parent *projectInternal.GitOpsSync,
	stack discoveredStack,
) (*projectInternal.GitOpsSync, error) {
	if err := validateSwarmStackName(parent.TargetType, stack.ProjectName); err != nil {
		return nil, err
	}
	parentID := parent.ID
	child := &projectInternal.GitOpsSync{
		Name:                 stack.Name,
		EnvironmentID:        parent.EnvironmentID,
		RepositoryID:         parent.RepositoryID,
		Repository:           parent.Repository,
		ParentSyncID:         &parentID,
		Branch:               parent.Branch,
		ComposePath:          stack.ComposePath,
		EnvContent:           cloneStringPtr(parent.EnvContent),
		TargetType:           parent.TargetType,
		ProjectName:          stack.ProjectName,
		Mode:                 types.GitOpsSyncModeDeploy,
		AutoSync:             false,
		SyncInterval:         parent.SyncInterval,
		SyncDirectory:        parent.SyncDirectory,
		PullImageAfterSync:   parent.PullImageAfterSync,
		RedeployAfterSync:    parent.EffectiveRedeployPolicy() == types.GitOpsRedeployPolicyAlways,
		RedeployPolicy:       parent.EffectiveRedeployPolicy(),
		MaxSyncFiles:         parent.MaxSyncFiles,
		MaxSyncTotalSize:     parent.MaxSyncTotalSize,
		MaxSyncBinarySize:    parent.MaxSyncBinarySize,
		PreDeployScriptPath:  cloneStringPtr(parent.PreDeployScriptPath),
		PreDeployRunnerImage: cloneStringPtr(parent.PreDeployRunnerImage),
		PreDeployEnv:         cloneStringPtr(parent.PreDeployEnv),
		PreDeployExtraMounts: cloneStringPtr(parent.PreDeployExtraMounts),
		PreDeployTimeoutSec:  parent.PreDeployTimeoutSec,
		PreDeployNetworkMode: parent.PreDeployNetworkMode,
	}
	// Select("*") persists explicit zero values (such as unlimited sync limits and auto_sync = false).
	if err := s.db.WithContext(ctx).Select("*").Omit("Environment", "Repository", "Project").Create(child).Error; err != nil { //nolint:unqueryvet // intentional Select("*") to persist explicit zero values
		return nil, fmt.Errorf("create child sync: %w", err)
	}
	return child, nil
}

func (s *GitOpsSyncService) syncDiscoveredChildConfig(
	ctx context.Context,
	parent, child *projectInternal.GitOpsSync,
	stack discoveredStack,
) (bool, error) {
	updates := make(map[string]any)
	policy := parent.EffectiveRedeployPolicy()
	if child.Name != stack.Name {
		updates["name"] = stack.Name
		child.Name = stack.Name
	}
	if child.RepositoryID != parent.RepositoryID {
		updates["repository_id"] = parent.RepositoryID
		child.RepositoryID = parent.RepositoryID
	}
	if child.Branch != parent.Branch {
		updates["branch"] = parent.Branch
		child.Branch = parent.Branch
	}
	if child.TargetType != parent.TargetType {
		updates["target_type"] = parent.TargetType
		child.TargetType = parent.TargetType
	}
	if child.SyncDirectory != parent.SyncDirectory {
		updates["sync_directory"] = parent.SyncDirectory
		child.SyncDirectory = parent.SyncDirectory
	}
	if child.PullImageAfterSync != parent.PullImageAfterSync {
		updates["pull_image_after_sync"] = parent.PullImageAfterSync
		child.PullImageAfterSync = parent.PullImageAfterSync
	}
	if child.EffectiveRedeployPolicy() != policy {
		updates["redeploy_policy"] = policy
		updates["redeploy_after_sync"] = policy == types.GitOpsRedeployPolicyAlways
		child.RedeployPolicy = policy
		child.RedeployAfterSync = policy == types.GitOpsRedeployPolicyAlways
	}
	if !equalStringPtr(child.EnvContent, parent.EnvContent) {
		nextEnv := cloneStringPtr(parent.EnvContent)
		if nextEnv == nil && child.EnvContent != nil {
			nextEnv = new("")
		}
		updates["env_content"] = nextEnv
		child.EnvContent = nextEnv
	}
	if child.MaxSyncFiles != parent.MaxSyncFiles {
		updates["max_sync_files"] = parent.MaxSyncFiles
		child.MaxSyncFiles = parent.MaxSyncFiles
	}
	if child.MaxSyncTotalSize != parent.MaxSyncTotalSize {
		updates["max_sync_total_size"] = parent.MaxSyncTotalSize
		child.MaxSyncTotalSize = parent.MaxSyncTotalSize
	}
	if child.MaxSyncBinarySize != parent.MaxSyncBinarySize {
		updates["max_sync_binary_size"] = parent.MaxSyncBinarySize
		child.MaxSyncBinarySize = parent.MaxSyncBinarySize
	}
	if !equalStringPtr(child.PreDeployScriptPath, parent.PreDeployScriptPath) {
		updates["pre_deploy_script_path"] = cloneStringPtr(parent.PreDeployScriptPath)
		child.PreDeployScriptPath = cloneStringPtr(parent.PreDeployScriptPath)
	}
	if !equalStringPtr(child.PreDeployRunnerImage, parent.PreDeployRunnerImage) {
		updates["pre_deploy_runner_image"] = cloneStringPtr(parent.PreDeployRunnerImage)
		child.PreDeployRunnerImage = cloneStringPtr(parent.PreDeployRunnerImage)
	}
	if !equalStringPtr(child.PreDeployEnv, parent.PreDeployEnv) {
		updates["pre_deploy_env"] = cloneStringPtr(parent.PreDeployEnv)
		child.PreDeployEnv = cloneStringPtr(parent.PreDeployEnv)
	}
	if !equalStringPtr(child.PreDeployExtraMounts, parent.PreDeployExtraMounts) {
		updates["pre_deploy_extra_mounts"] = cloneStringPtr(parent.PreDeployExtraMounts)
		child.PreDeployExtraMounts = cloneStringPtr(parent.PreDeployExtraMounts)
	}
	if child.PreDeployTimeoutSec != parent.PreDeployTimeoutSec {
		updates["pre_deploy_timeout_sec"] = parent.PreDeployTimeoutSec
		child.PreDeployTimeoutSec = parent.PreDeployTimeoutSec
	}
	if child.PreDeployNetworkMode != parent.PreDeployNetworkMode {
		updates["pre_deploy_network_mode"] = parent.PreDeployNetworkMode
		child.PreDeployNetworkMode = parent.PreDeployNetworkMode
	}
	if len(updates) == 0 {
		return false, nil
	}
	if err := s.db.WithContext(ctx).Model(child).Omit(clause.Associations).Updates(updates).Error; err != nil {
		return false, fmt.Errorf("update child sync config: %w", err)
	}
	return true, nil
}

func (s *GitOpsSyncService) runDiscoveredChildSync(
	ctx, syncCtx context.Context,
	syncTimeout time.Duration,
	child *projectInternal.GitOpsSync,
	req SyncRequest,
	clone gitopssync.CloneSource,
) error {
	lease, err := s.jobs.Acquire(syncCtx, child.ID)
	if err != nil {
		return fmt.Errorf("failed to acquire sync lock: %w", err)
	}
	defer lease.Release(ctx)

	child.MaxSyncFiles, child.MaxSyncTotalSize, child.MaxSyncBinarySize = s.getEffectiveSyncLimits(syncCtx, child)
	childResult := &types.GitOpsSyncResult{
		Success:  false,
		SyncedAt: time.Now(),
	}
	_, syncErr := s.sync.RunFromClone(ctx, syncTimeout, child, req.Actor, childResult, clone)
	if report := child.Deployment; report != nil && ctx.Err() == nil {
		s.projectService.Deployments.Publish(*report)
	}
	if projectID := kit.FromPtr(child.ProjectID); projectID != "" {
		if project, found, findErr := s.projectService.FindProjectByID(ctx, projectID); findErr != nil {
			slog.WarnContext(ctx, "Failed to load project after discovered Git sync", "syncId", child.ID, "error", findErr)
		} else if found {
			s.projectService.HandleProjectFilesChanged(ctx, []string{project.Path})
		}
	}
	if _, driftErr := s.GetSyncStatus(syncCtx, GetSyncStatusInput{
		EnvironmentID: child.EnvironmentID,
		SyncID:        child.ID,
		CheckDrift:    true,
	}); driftErr != nil {
		slog.WarnContext(syncCtx, "Failed to check GitOps drift for discovered sync", "syncId", child.ID, "error", driftErr)
	}
	return syncErr
}

func (s *GitOpsSyncService) removeDiscoveredChildSync(
	ctx context.Context,
	parent, child *projectInternal.GitOpsSync,
	actor types.Actor,
) error {
	if parent.DiscoverPrune && child.TargetType != "swarm_stack" {
		if projectID := kit.FromPtr(child.ProjectID); projectID != "" {
			if err := s.projectService.DestroyProject(ctx, projectID, types.ProjectDestroyOptions{
				RemoveFiles:   true,
				RemoveVolumes: false,
			}, actor); err != nil && !errors.Is(err, common.ErrProjectNotFound) {
				return fmt.Errorf("destroy pruned project: %w", err)
			}
		}
	}
	return s.DeleteSync(ctx, child.EnvironmentID, child.ID, SyncDelete{
		Actor:       actor,
		RemoveStack: parent.DiscoverPrune && child.TargetType == "swarm_stack",
	})
}

func childNeedsSyncForRevision(
	ctx context.Context,
	repo *goGit.Repository,
	headCommit *object.Commit,
	child *projectInternal.GitOpsSync,
	diffCache map[string]commitDiffResult,
) bool {
	previousHex := kit.FromPtr(child.LastSyncCommit)
	if previousHex == "" {
		return true
	}
	if previousHex == headCommit.Hash.String() {
		return false
	}
	diff, ok := diffCache[previousHex]
	if !ok {
		diff = computeCommitDiffPaths(ctx, repo, previousHex, headCommit)
		diffCache[previousHex] = diff
	}
	if !diff.available {
		return true
	}
	return childAffectedByPaths(child, diff.paths)
}

func computeCommitDiffPaths(ctx context.Context, repo *goGit.Repository, previousHex string, headCommit *object.Commit) commitDiffResult {
	previousHash, ok := plumbing.FromHex(previousHex)
	if !ok {
		return commitDiffResult{}
	}
	base, err := repo.CommitObject(previousHash)
	if err != nil {
		return commitDiffResult{}
	}
	before, err := base.Tree()
	if err != nil {
		return commitDiffResult{}
	}
	after, err := headCommit.Tree()
	if err != nil {
		return commitDiffResult{}
	}
	changes, err := object.DiffTreeWithOptions(ctx, before, after, nil)
	if err != nil {
		return commitDiffResult{}
	}
	paths := make([]string, 0, len(changes)*2)
	for _, change := range changes {
		if change.From.Name != "" {
			paths = append(paths, change.From.Name)
		}
		if change.To.Name != "" {
			paths = append(paths, change.To.Name)
		}
	}
	return commitDiffResult{paths: paths, available: true}
}

func childAffectedByPaths(child *projectInternal.GitOpsSync, changedPaths []string) bool {
	cleanedCompose := path.Clean(filepath.ToSlash(child.ComposePath))
	cleanedOverride := path.Clean(filepath.ToSlash(child.ComposeOverridePath))
	dir := path.Dir(cleanedCompose)
	for _, name := range changedPaths {
		if name == cleanedCompose || (child.ComposeOverridePath != "" && name == cleanedOverride) || name == path.Join(dir, ".env") {
			return true
		}
		if child.SyncDirectory && (dir == "." || strings.HasPrefix(name, dir+"/")) {
			return true
		}
		if child.ComposeOverridePath == "" && path.Dir(name) == dir && slices.Contains(projects.ComposeOverrideFileCandidates, path.Base(name)) {
			return true
		}
	}
	return false
}

func (s *GitOpsSyncService) failDiscoverSync(
	ctx context.Context,
	result *types.GitOpsSyncResult,
	parent *projectInternal.GitOpsSync,
	actor types.Actor,
	message string,
	err error,
) error {
	errMsg := err.Error()
	result.Success = false
	result.Message = message
	result.Error = &errMsg
	s.updateDiscoverStatus(ctx, parent, "failed", errMsg, "")
	_, _ = s.eventService.CreateEvent(ctx, eventInternal.CreateEventRequest{
		Type:          eventInternal.EventTypeGitSyncError,
		Severity:      eventInternal.EventSeverityError,
		Title:         "Git discovery sync failed",
		Description:   fmt.Sprintf("Failed to sync '%s': %s", parent.Name, errMsg),
		ResourceType:  new("git_sync"),
		ResourceID:    new(parent.ID),
		ResourceName:  new(parent.Name),
		UserID:        new(actor.ID),
		Username:      new(actor.Username),
		EnvironmentID: new(parent.EnvironmentID),
	})
	return err
}

func (s *GitOpsSyncService) updateDiscoverStatus(ctx context.Context, parent *projectInternal.GitOpsSync, status, errorMsg, commitHash string) {
	updates := map[string]any{
		"last_sync_at":     time.Now(),
		"last_sync_status": status,
		"last_sync_error":  kit.Ternary(errorMsg != "", new(errorMsg), nil),
	}
	if commitHash != "" {
		updates["last_sync_commit"] = commitHash
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if err := s.db.WithContext(writeCtx).Model(&projectInternal.GitOpsSync{}).Where("id = ?", parent.ID).Updates(updates).Error; err != nil {
		slog.ErrorContext(ctx, "Failed to update discovery sync status", "error", err, "syncId", parent.ID)
	}
}

func formatDiscoverSummary(c discoverCounters) string {
	parts := []string{
		fmt.Sprintf("%d synced", c.synced),
		fmt.Sprintf("%d unchanged", c.unchanged),
	}
	if c.created > 0 {
		parts = append([]string{fmt.Sprintf("%d created", c.created)}, parts...)
	}
	if c.removed > 0 {
		parts = append(parts, fmt.Sprintf("%d removed", c.removed))
	}
	if c.skipped > 0 {
		parts = append(parts, fmt.Sprintf("%d skipped", c.skipped))
	}
	return fmt.Sprintf("Discovered %d stack(s) (%s)", c.total, strings.Join(parts, ", "))
}

func cloneStringPtr(p *string) *string {
	if p == nil {
		return nil
	}
	return new(*p)
}

func equalStringPtr(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func validateDiscoverSyncOptions(req types.GitOpsSync) (string, []string, []string, error) {
	discoverPath, err := cleanDiscoverPath(req.DiscoverPath)
	if err != nil {
		return "", nil, nil, err
	}
	include, err := normalizeDiscoverPatterns("discoverInclude", req.DiscoverInclude)
	if err != nil {
		return "", nil, nil, err
	}
	exclude, err := normalizeDiscoverPatterns("discoverExclude", req.DiscoverExclude)
	if err != nil {
		return "", nil, nil, err
	}
	return discoverPath, include, exclude, nil
}
