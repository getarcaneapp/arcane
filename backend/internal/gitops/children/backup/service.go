package backup

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	gitrepoInternal "getarcane.dev/arcane/v3/internal/gitrepo"
	projectInternal "getarcane.dev/arcane/v3/internal/project"
	"getarcane.dev/arcane/v3/pkg/gitutil"
	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/types/v3"
)

type (
	Service struct {
		db             *database.DB
		repoService    *gitrepoInternal.GitRepositoryService
		projectService *projectInternal.ProjectService
		eventService   *eventInternal.EventService
		logError       func(context.Context, *projectInternal.GitOpsSync, types.Actor, string)
		branchLock     func(repositoryID, branch string) *sync.Mutex
	}

	Params struct {
		DB             *database.DB
		RepoService    *gitrepoInternal.GitRepositoryService
		ProjectService *projectInternal.ProjectService
		EventService   *eventInternal.EventService
		LogError       func(context.Context, *projectInternal.GitOpsSync, types.Actor, string)
		BranchLock     func(repositoryID, branch string) *sync.Mutex
	}

	backupPathRules struct {
		projectPath string
		mode        string
		saved       []string
	}

	backupCreateConfig struct {
		project     *projectInternal.Project
		directory   string
		composeFile string
		paths       []string
	}

	backupSnapshot struct {
		hashes map[string]string
		files  []git.CommitFile
	}

	PerformOptions struct {
		Plan       *PullPlan
		BeforePush func(context.Context) error
		Attempt    int
		Adopt      bool
	}

	PerformResult struct {
		Result    *types.GitOpsSyncResult
		Commit    string
		Committed bool
	}

	PlanRequest struct {
		Sync     *projectInternal.GitOpsSync
		Actor    types.Actor
		Result   *types.GitOpsSyncResult
		Strategy string
	}

	RecordPullRequest struct {
		Sync   *projectInternal.GitOpsSync
		Result *types.GitOpsSyncResult
		Plan   *PullPlan
		Actor  types.Actor
	}

	PullPlan struct {
		Baseline   map[string]string
		Expected   map[string]string
		Checkout   *git.WriteCheckout
		Env        *string
		Files      []projects.SyncFile
		Removed    []string
		EnvChanged bool
	}

	pullMerge struct {
		plan      *PullPlan
		changes   []types.GitOpsBackupFileChange
		conflicts []types.GitOpsBackupFileChange
	}

	backupAnalysis struct {
		state     string
		changes   []types.GitOpsBackupFileChange
		conflicts []types.GitOpsBackupFileChange
		remove    []string
	}

	backupRecord struct {
		startedAt time.Time
		commit    string
		committed bool
	}
)

const (
	DefaultBackupIntervalMinutes = 5
	DefaultBackupSaveDebounce    = 10 * time.Second
	BackupPushAttempts           = 3
	BackupStatusRunning          = "running"
	BackupStatusConflict         = "conflict"
	BackupCommitFileLines        = 20
	BackupSnapshotMaxRetry       = 3
	LegacyBackupManifestFileName = ".arcane-backup.json"
	BackupPreviewClean           = "clean"
	BackupPreviewChanges         = "changes"
	BackupPreviewConflict        = "conflict"
	BackupPreviewOccupied        = "destination_occupied"
	BackupChangeAdded            = "added"
	BackupChangeModified         = "modified"
	BackupChangeRemoved          = "removed"
	DefaultBackupHistoryLimit    = 20
	BackupModeExecutable         = ":x"
	BackupModeRegular            = ":-"
	backupBranchCheckTimeout     = 30 * time.Second
)

func New(p Params) *Service {
	return &Service{
		db:             p.DB,
		repoService:    p.RepoService,
		projectService: p.ProjectService,
		eventService:   p.EventService,
		logError:       p.LogError,
		branchLock:     p.BranchLock,
	}
}

func (s *Service) ApplyCreate(ctx context.Context, tx *gorm.DB, req types.GitOpsSync, submitted map[string]bool, syncRecord *projectInternal.GitOpsSync) error {
	backupConfig, err := s.prepareBackupCreate(ctx, tx, req)
	if err != nil {
		return err
	}
	if backupConfig.project != nil {
		syncRecord.ProjectID = &backupConfig.project.ID
		syncRecord.ProjectName = backupConfig.project.Name
	}
	syncRecord.TargetType = "project"
	syncRecord.BackupDirectory = backupConfig.directory
	syncRecord.ComposePath = path.Join(backupConfig.directory, backupConfig.composeFile)
	syncRecord.BackupPaths = database.StringSlice(backupConfig.paths)
	syncRecord.CommitMessage = strings.TrimSpace(req.CommitMessage)
	syncRecord.BackupOnSave = kit.Ternary(submitted["backupOnSave"], req.BackupOnSave, true)
	syncRecord.AutoSync = kit.Ternary(submitted["autoSync"], req.AutoSync, true)
	syncRecord.SyncInterval = kit.Ternary(submitted["syncInterval"], req.SyncInterval, DefaultBackupIntervalMinutes)
	return nil
}

func (s *Service) prepareBackupCreate(ctx context.Context, tx *gorm.DB, req types.GitOpsSync) (*backupCreateConfig, error) {
	projectID := strings.TrimSpace(kit.FromPtr(req.ProjectID))
	if projectID == "" && (req.Mode != types.GitOpsSyncModeBidirectional || len(req.BackupPaths) > 0) {
		return nil, common.Classify(common.ErrValidation, &types.FieldError{Field: "projectId", Err: errors.New("a project is required for a backup sync and to choose backup paths")})
	}
	directory, err := kit.NormalizeRelativePath(req.BackupDirectory)
	if err == nil && slices.Contains(strings.Split(directory, "/"), ".git") {
		err = errors.New("backup directory must not contain a .git segment")
	}
	if err == nil && len(directory) >= 2 && directory[1] == ':' && unicode.IsLetter(rune(directory[0])) {
		err = errors.New("backup directory must not start with a drive letter")
	}
	if err != nil {
		return nil, common.Classify(common.ErrValidation, &types.FieldError{Field: "backupDirectory", Err: err})
	}
	if ensureBackupDestinationFreeErr := ensureBackupDestinationFree(tx, "", req.RepositoryID, req.Branch, directory); ensureBackupDestinationFreeErr != nil {
		return nil, ensureBackupDestinationFreeErr
	}
	if projectID == "" {
		return &backupCreateConfig{
			directory:   directory,
			composeFile: path.Base(cmp.Or(strings.TrimSpace(req.ComposePath), projects.DefaultComposeFileName)),
		}, nil
	}
	project, err := projectInternal.LockProjectForSync(tx, projectID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(kit.FromPtr(project.GitOpsManagedBy)) != "" {
		return nil, common.Classify(common.ErrConflict, errors.New("project is deployed from Git; disconnect that sync before backing it up"))
	}
	var existing int64
	if countBackupsErr := tx.Model(&projectInternal.GitOpsSync{}).
		Where("mode IN ? AND project_id = ?", projectInternal.GitOpsPushModes, project.ID).
		Count(&existing).Error; countBackupsErr != nil {
		return nil, fmt.Errorf("failed to check existing backups: %w", countBackupsErr)
	}
	if existing > 0 {
		return nil, common.Classify(common.ErrConflict, errors.New("project already has a Git backup; disconnect it first"))
	}

	if ensureProjectPathUnderRootErr := s.projectService.EnsureProjectPathUnderRoot(ctx, project); ensureProjectPathUnderRootErr != nil {
		return nil, ensureProjectPathUnderRootErr
	}
	composeFile, _, err := s.backupComposeFiles(ctx, project)
	if err != nil {
		return nil, common.Classify(common.ErrValidation, &types.FieldError{Field: "projectId", Err: err})
	}
	paths, err := normalizeBackupPaths(ctx, backupPathRules{projectPath: project.Path, mode: req.Mode}, req.BackupPaths)
	if err != nil {
		return nil, common.Classify(common.ErrValidation, &types.FieldError{Field: "backupPaths", Err: err})
	}
	return &backupCreateConfig{
		project:     project,
		directory:   directory,
		paths:       paths,
		composeFile: composeFile,
	}, nil
}

func (s *Service) ApplyModeUpdates(ctx context.Context, current *projectInternal.GitOpsSync, req types.GitOpsSync, submitted map[string]bool, updates map[string]any) error {
	if !slices.Contains(projectInternal.GitOpsPushModes, current.Mode) {
		return nil
	}
	repositoryID := kit.Ternary(submitted["repositoryId"], req.RepositoryID, current.RepositoryID)
	branch := kit.Ternary(submitted["branch"], req.Branch, current.Branch)
	if repositoryID != current.RepositoryID || branch != current.Branch {
		if err := ensureBackupDestinationFree(s.db.WithContext(ctx), current.ID, repositoryID, branch, current.BackupDirectory); err != nil {
			return err
		}
		contains, err := s.branchContainsLastSync(ctx, current, repositoryID, branch)
		if err != nil {
			return err
		}
		if !contains {
			updates["last_backup_snapshot"] = nil
		}
		updates["backup_conflict"] = false
		updates["backup_failure_reason"] = nil
	}
	if submitted["backupPaths"] {
		project, found, err := s.projectService.FindProjectByID(ctx, kit.FromPtr(current.ProjectID))
		if err != nil {
			return fmt.Errorf("failed to get project %s: %w", kit.FromPtr(current.ProjectID), err)
		}
		if !found {
			return common.ErrProjectNotFound
		}
		paths, err := normalizeBackupPaths(ctx, backupPathRules{projectPath: project.Path, mode: current.Mode, saved: current.BackupPaths}, req.BackupPaths)
		if err != nil {
			return common.Classify(common.ErrValidation, &types.FieldError{Field: "backupPaths", Err: err})
		}
		updates["backup_paths"] = database.StringSlice(paths)
	}
	if submitted["backupOnSave"] {
		updates["backup_on_save"] = req.BackupOnSave
	}
	if submitted["commitMessage"] {
		updates["commit_message"] = strings.TrimSpace(req.CommitMessage)
	}
	return nil
}

// A new branch that already holds the last synced commit keeps the snapshot, so its newer commits pull instead of conflicting.
func (s *Service) branchContainsLastSync(ctx context.Context, current *projectInternal.GitOpsSync, repositoryID, branch string) (bool, error) {
	lastCommit := kit.FromPtr(current.LastSyncCommit)
	if current.Mode != types.GitOpsSyncModeBidirectional || repositoryID != current.RepositoryID || lastCommit == "" || kit.FromPtr(current.LastBackupSnapshot) == "" {
		return false, nil
	}
	if current.Repository == nil {
		return false, common.Classify(common.ErrNotFound, errors.New("repository not found"))
	}

	checkCtx, cancel := context.WithTimeout(ctx, backupBranchCheckTimeout)
	defer cancel()

	authConfig, err := s.repoService.GetAuthConfig(checkCtx, current.Repository)
	if err != nil {
		slog.WarnContext(ctx, "Failed to load repository credentials for branch history check", "syncId", current.ID, "branch", branch, "error", err)
		return false, fmt.Errorf("failed to load repository credentials to verify branch %q history: %w", branch, err)
	}

	remoteHead, exists, err := s.repoService.RemoteBranchHead(checkCtx, current.Repository.URL, branch, authConfig)
	if err != nil {
		slog.WarnContext(ctx, "Failed to inspect target branch before switching branch", "syncId", current.ID, "branch", branch, "error", err)
		return false, classifyBranchCheckError(checkCtx, branch, err)
	}
	if !exists {
		return false, nil
	}
	if remoteHead == lastCommit {
		return true, nil
	}

	checkout, err := s.repoService.CheckoutForWrite(checkCtx, current.Repository.URL, branch, authConfig, 0)
	if err != nil {
		slog.WarnContext(ctx, "Failed to clone target branch for history check", "syncId", current.ID, "branch", branch, "error", err)
		return false, classifyBranchCheckError(checkCtx, branch, err)
	}
	defer s.repoService.DiscardCheckout(checkCtx, checkout)

	contains, err := checkout.Contains(checkCtx, lastCommit)
	if err != nil {
		slog.WarnContext(ctx, "Failed to check target branch history", "syncId", current.ID, "branch", branch, "error", err)
		return false, classifyBranchCheckError(checkCtx, branch, err)
	}
	return contains, nil
}

func classifyBranchCheckError(ctx context.Context, branch string, err error) error {
	switch {
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded):
		return common.Classify(common.ErrTimeout, fmt.Errorf("timed out verifying history for branch %q: %w", branch, err))
	case errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled):
		return common.Classify(common.ErrTimeout, fmt.Errorf("canceled verifying history for branch %q: %w", branch, err))
	default:
		return common.Classify(common.ErrUnavailable, fmt.Errorf("failed to verify history for branch %q: %w", branch, err))
	}
}

func (s *Service) loadBackupProject(ctx context.Context, localSync *projectInternal.GitOpsSync, actor types.Actor, result *types.GitOpsSyncResult) (*projectInternal.Project, error) {
	if localSync.Repository == nil {
		return nil, s.failBackup(ctx, localSync, result, actor, types.GitOpsBackupFailureRepository, "Repository not found", errors.New("repository not found"), false)
	}
	if strings.TrimSpace(kit.FromPtr(localSync.ProjectID)) == "" {
		return nil, s.failBackup(ctx, localSync, result, actor, types.GitOpsBackupFailureProjectMissing, "Project not linked", errors.New("backup sync has no project"), false)
	}
	project, found, err := s.projectService.FindProjectByID(ctx, *localSync.ProjectID)
	if err != nil {
		err = fmt.Errorf("failed to get project %s: %w", *localSync.ProjectID, err)
		return nil, s.failBackup(ctx, localSync, result, actor, types.GitOpsBackupFailureProjectMissing, "Failed to load project", err, false)
	}
	if !found {
		return nil, s.failBackup(ctx, localSync, result, actor, types.GitOpsBackupFailureProjectMissing, "Project not found", fmt.Errorf("project %s no longer exists", *localSync.ProjectID), false)
	}
	if ensureProjectPathUnderRootErr := s.projectService.EnsureProjectPathUnderRoot(ctx, project); ensureProjectPathUnderRootErr != nil {
		return nil, s.failBackup(ctx, localSync, result, actor, types.GitOpsBackupFailureProjectMissing, "Project directory is unavailable", ensureProjectPathUnderRootErr, false)
	}
	return project, nil
}

func (s *Service) Perform(ctx context.Context, localSync *projectInternal.GitOpsSync, actor types.Actor, result *types.GitOpsSyncResult, opts PerformOptions) (PerformResult, error) {
	project, err := s.loadBackupProject(ctx, localSync, actor, result)
	if err != nil {
		return PerformResult{Result: result}, err
	}
	authConfig, err := s.repoService.GetAuthConfig(ctx, localSync.Repository)
	if err != nil {
		return PerformResult{Result: result}, s.failBackup(ctx, localSync, result, actor, types.GitOpsBackupFailureAuth, "Failed to get authentication config", err, false)
	}
	identity, err := s.repoService.GetCommitIdentity(ctx, localSync.Repository)
	if err != nil {
		return PerformResult{Result: result}, s.failBackup(ctx, localSync, result, actor, types.GitOpsBackupFailureAuth, "Failed to load commit identity", err, false)
	}

	startedAt := time.Now()
	markBackupRunningErr := s.db.WithContext(ctx).Model(&projectInternal.GitOpsSync{}).
		Where("id = ?", localSync.ID).Update("last_sync_status", BackupStatusRunning).Error
	if markBackupRunningErr != nil {
		slog.ErrorContext(ctx, "Failed to mark git backup running", "error", markBackupRunningErr, "syncId", localSync.ID)
	}

	baseline := kit.FromPtr(opts.Plan).Baseline
	if baseline == nil {
		baseline = localSync.BackupSnapshot()
	}
	snapshot, err := s.snapshotLiveProject(ctx, localSync, project, slices.Collect(maps.Keys(baseline)))
	if err != nil {
		return PerformResult{Result: result}, s.failBackup(ctx, localSync, result, actor, backupFailureReason(err), "Failed to snapshot project files", err, false)
	}

	// A bidirectional plan already holds this lock from checkout through push.
	if opts.Plan == nil {
		lock := s.branchLock(localSync.RepositoryID, localSync.Branch)
		lock.Lock()
		defer lock.Unlock()
	}

	for attempt := opts.Attempt + 1; attempt <= BackupPushAttempts; attempt++ {
		outcome, retry, commitBackupErr := s.commitBackup(ctx, localSync, project, actor, result, authConfig, identity, snapshot, baseline, opts, startedAt)
		if !retry {
			return outcome, commitBackupErr
		}
		if attempt == BackupPushAttempts {
			break
		}
		slog.InfoContext(ctx, "git backup push rejected; retrying with a fresh checkout", "syncId", localSync.ID, "attempt", attempt, "error", commitBackupErr)
		// Bidirectional sync must replan the pull before trying another push.
		if opts.Plan != nil {
			return outcome, commitBackupErr
		}
	}
	return PerformResult{Result: result}, s.failBackup(
		ctx,
		localSync,
		result,
		actor,
		types.GitOpsBackupFailurePushRejected,
		"Push rejected by remote",
		fmt.Errorf(
			"another writer kept updating branch %s; giving up after %d attempts",
			localSync.Branch,
			BackupPushAttempts,
		),
		false,
	)
}

func (s *Service) snapshotLiveProject(ctx context.Context, localSync *projectInternal.GitOpsSync, project *projectInternal.Project, tracked []string) (*backupSnapshot, error) {
	unlock, err := s.projectService.LockProject(ctx, "snapshot project for git push", project.ID)
	for errors.Is(err, common.ErrProjectLocked) {
		unlock, err = s.projectService.LockProject(ctx, "snapshot project for git push", project.ID)
	}
	if err != nil {
		return nil, err
	}
	defer unlock()
	_, found, err := s.projectService.FindProjectByID(ctx, project.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to get project %s: %w", project.ID, err)
	}
	if !found {
		return nil, common.ErrProjectNotFound
	}
	return s.buildBackupSnapshot(ctx, localSync, project, tracked)
}

// Plan transfers ownership of the checkout to the caller on success.
func (s *Service) Plan(ctx context.Context, req PlanRequest) (plan *PullPlan, err error) {
	project, err := s.loadBackupProject(ctx, req.Sync, req.Actor, req.Result)
	if err != nil {
		return nil, err
	}
	authConfig, err := s.repoService.GetAuthConfig(ctx, req.Sync.Repository)
	if err != nil {
		return nil, s.failBackup(ctx, req.Sync, req.Result, req.Actor, types.GitOpsBackupFailureAuth, "Failed to get authentication config", err, false)
	}
	checkout, err := s.repoService.CheckoutForWrite(ctx, req.Sync.Repository.URL, req.Sync.Branch, authConfig, 1)
	if err != nil {
		return nil, s.failBackup(ctx, req.Sync, req.Result, req.Actor, backupFailureReason(err), "Failed to prepare repository checkout", err, false)
	}
	defer func() {
		if err != nil {
			s.repoService.DiscardCheckout(ctx, checkout)
		}
	}()

	selection, overrides, err := s.backupSelection(ctx, req.Sync, project)
	if err != nil {
		return nil, s.failBackup(ctx, req.Sync, req.Result, req.Actor, backupFailureReason(err), "Failed to snapshot project files", err, false)
	}
	remote, err := s.readRemoteBackup(ctx, req.Sync, checkout.RepoPath, slices.Concat(selection, overrides))
	if err != nil {
		return nil, s.failBackup(ctx, req.Sync, req.Result, req.Actor, backupFailureReason(err), "Failed to read remote backup", err, false)
	}
	baseline := req.Sync.BackupSnapshot()
	snapshot, err := s.buildBackupSnapshot(ctx, req.Sync, project, slices.Concat(slices.Collect(maps.Keys(remote)), slices.Collect(maps.Keys(baseline))))
	if err != nil {
		return nil, s.failBackup(ctx, req.Sync, req.Result, req.Actor, backupFailureReason(err), "Failed to snapshot project files", err, false)
	}

	merge := mergeBackupStates(checkout, req.Strategy, remote, snapshot.hashes, baseline)
	plan = merge.plan
	collisions, err := pullCollisions(ctx, project.Path, plan)
	if err != nil {
		return nil, s.failBackup(ctx, req.Sync, req.Result, req.Actor, types.GitOpsBackupFailureUnreadableFiles, "Failed to inspect project files", err, false)
	}
	conflicts := slices.Concat(merge.conflicts, collisions)
	if len(conflicts) > 0 {
		return nil, s.failBackup(
			ctx,
			req.Sync,
			req.Result,
			req.Actor,
			types.GitOpsBackupFailureConflict,
			"Files changed in both Arcane and the repository",
			fmt.Errorf("%d file(s) changed in both Arcane and the repository since the last sync: %s", len(conflicts), changedPathList(conflicts)),
			true,
		)
	}
	envPath := path.Join(req.Sync.BackupDirectory, projects.EffectiveEnvFileName)
	if s.repoService.FileExists(ctx, checkout.RepoPath, envPath) {
		content, readErr := s.repoService.ReadFile(ctx, checkout.RepoPath, envPath)
		if readErr != nil {
			return nil, s.failBackup(ctx, req.Sync, req.Result, req.Actor, types.GitOpsBackupFailureRepository, "Failed to read remote backup", readErr, false)
		}
		state, stateErr := projects.ReadProjectEnvState(ctx, project.Path)
		if stateErr != nil {
			return nil, s.failBackup(ctx, req.Sync, req.Result, req.Actor, types.GitOpsBackupFailureUnreadableFiles, "Failed to inspect project files", stateErr, false)
		}
		plan.Env, plan.EnvChanged = &content, content != state.GitContent
	}
	return plan, nil
}

func mergeBackupStates(checkout *git.WriteCheckout, strategy string, remote map[string]projects.SyncFile, local, baseline map[string]string) pullMerge {
	merge := pullMerge{
		plan: &PullPlan{
			Baseline: make(map[string]string, len(remote)),
			Expected: make(map[string]string),
			Checkout: checkout,
		},
	}
	for file, content := range remote {
		merge.plan.Baseline[file] = kit.SHA256Hex(content.Content) + kit.Ternary(content.Executable, BackupModeExecutable, BackupModeRegular)
	}
	files := slices.Concat(slices.Collect(maps.Keys(local)), slices.Collect(maps.Keys(merge.plan.Baseline)), slices.Collect(maps.Keys(baseline)))
	slices.Sort(files)
	for _, file := range slices.Compact(files) {
		localHash, remoteHash := local[file], merge.plan.Baseline[file]
		base := kit.Ternary(sameBackupState(localHash, baseline[file]), localHash, baseline[file])
		switch {
		case localHash == remoteHash:
		case remoteHash == base || localHash != base && strategy == types.GitOpsBackupConflictUseArcane:
			merge.changes = append(merge.changes, types.GitOpsBackupFileChange{Path: file, Change: backupChangeKind(remoteHash, localHash)})
		case localHash != base && strategy != types.GitOpsBackupConflictUseRepository:
			merge.changes = append(merge.changes, types.GitOpsBackupFileChange{Path: file, Change: BackupChangeModified})
			merge.conflicts = append(merge.conflicts, types.GitOpsBackupFileChange{Path: file, Change: BackupChangeModified})
		default:
			merge.changes = append(merge.changes, types.GitOpsBackupFileChange{Path: file, Change: backupChangeKind(localHash, remoteHash)})
			merge.plan.Expected[file], _, _ = strings.Cut(localHash, ":")
			if remoteHash == "" {
				merge.plan.Removed = append(merge.plan.Removed, file)
				continue
			}
			merge.plan.Files = append(merge.plan.Files, remote[file])
		}
	}
	return merge
}

func backupChangeKind(from, to string) string {
	switch {
	case to == "":
		return BackupChangeRemoved
	case from == "":
		return BackupChangeAdded
	}
	return BackupChangeModified
}

func pullCollisions(ctx context.Context, projectPath string, plan *PullPlan) ([]types.GitOpsBackupFileChange, error) {
	var collisions []types.GitOpsBackupFileChange
	for _, file := range plan.Files {
		segments := strings.Split(file.RelativePath, "/")
		blocked := false
		for depth := 1; depth < len(segments) && !blocked; depth++ {
			dir := strings.Join(segments[:depth], "/")
			entry, err := acfs.Root{Path: projectPath}.Stat(ctx, "/"+dir, acfs.StatOptions{})
			switch {
			case errors.Is(err, fs.ErrNotExist):
				blocked = true
			case err != nil:
				return nil, fmt.Errorf("cannot inspect %s: %w", dir, err)
			case !entry.IsDirectory:
				blocked = true
				if !slices.Contains(plan.Removed, dir) {
					collisions = append(collisions, types.GitOpsBackupFileChange{Path: dir, Change: BackupChangeModified})
				}
			}
		}
		if blocked {
			continue
		}
		occupied, err := localFilesOutside(ctx, projectPath, file.RelativePath, plan.Removed)
		if err != nil {
			return nil, err
		}
		if occupied {
			collisions = append(collisions, types.GitOpsBackupFileChange{Path: file.RelativePath, Change: BackupChangeModified})
		}
	}
	return collisions, nil
}

func localFilesOutside(ctx context.Context, projectPath, directory string, removed []string) (bool, error) {
	entry, err := acfs.Root{Path: projectPath}.Stat(ctx, "/"+directory, acfs.StatOptions{})
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("cannot inspect %s: %w", directory, err)
	case !entry.IsDirectory:
		return false, nil
	}
	occupied := false
	visit := func(child acfs.Entry) error {
		occupied = occupied || !child.IsDirectory && !slices.Contains(removed, strings.TrimPrefix(child.Path, "/"))
		return nil
	}
	if _, walkErr := (acfs.Root{Path: projectPath}).Walk(ctx, "/"+directory, acfs.WalkOptions{}, visit); walkErr != nil {
		return false, fmt.Errorf("cannot inspect %s: %w", directory, walkErr)
	}
	return occupied, nil
}

func (s *Service) readRemoteBackup(ctx context.Context, localSync *projectInternal.GitOpsSync, repoPath string, selection []string) (map[string]projects.SyncFile, error) {
	root := path.Join("/", localSync.BackupDirectory)
	prefix := strings.TrimSuffix(root, "/") + "/"
	maxFiles, maxTotalSize := localSync.MaxSyncFiles, localSync.MaxSyncTotalSize
	files := make(map[string]projects.SyncFile)
	var totalSize int64
	executable, executableErr := git.ExecutableFiles(repoPath)
	if executableErr != nil {
		return nil, executableErr
	}
	selected := indexBackupPaths(selection)
	_, err := acfs.Root{Path: repoPath}.Walk(ctx, root, acfs.WalkOptions{}, func(entry acfs.Entry) error {
		relative := strings.TrimPrefix(entry.Path, prefix)
		switch {
		case entry.IsDirectory && (entry.Name == ".git" || projects.IsInternalScratchDirName(entry.Name)):
			return fs.SkipDir
		case entry.IsDirectory || !inBackupScope(selected, localSync.SyncDirectory, relative):
			return nil
		case entry.IsSymlink:
			return fmt.Errorf("repository path %s is a symbolic link, which cannot be pulled into the project: %w", relative, git.ErrSelectionInvalid)
		case maxFiles > 0 && len(files) >= maxFiles:
			return fmt.Errorf("file count limit exceeded (max %d files): %w", maxFiles, git.ErrSelectionLimits)
		case maxTotalSize > 0 && totalSize+entry.Size > maxTotalSize:
			return fmt.Errorf("total size limit exceeded (max %d bytes): %w", maxTotalSize, git.ErrSelectionLimits)
		}
		content, err := acfs.Root{Path: repoPath}.ReadFile(ctx, entry.Path)
		if err != nil {
			return fmt.Errorf("failed to read remote backup file %s: %w", relative, err)
		}
		totalSize += int64(len(content))
		if maxTotalSize > 0 && totalSize > maxTotalSize {
			return fmt.Errorf("total size limit exceeded (max %d bytes): %w", maxTotalSize, git.ErrSelectionLimits)
		}
		files[relative] = projects.SyncFile{RelativePath: relative, Content: content, Executable: executable[strings.TrimPrefix(entry.Path, "/")]}
		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return files, nil
}

func (
	s *Service,
) commitBackup(
	ctx context.Context,
	localSync *projectInternal.GitOpsSync,
	project *projectInternal.Project,
	actor types.Actor,
	result *types.GitOpsSyncResult,
	authConfig git.AuthConfig,
	identity git.CommitIdentity,
	snapshot *backupSnapshot,
	baseline map[string]string,
	opts PerformOptions,
	startedAt time.Time,
) (
	PerformResult,
	bool,
	error,
) {
	checkout := kit.FromPtr(opts.Plan).Checkout
	if checkout == nil {
		var err error
		checkout, err = s.repoService.CheckoutForWrite(ctx, localSync.Repository.URL, localSync.Branch, authConfig, 1)
		if err != nil {
			return PerformResult{Result: result}, false, s.failBackup(ctx, localSync, result, actor, backupFailureReason(err), "Failed to prepare repository checkout", err, false)
		}
		defer s.repoService.DiscardCheckout(ctx, checkout)
	} else {
		head, exists, err := s.repoService.RemoteBranchHead(ctx, localSync.Repository.URL, localSync.Branch, authConfig)
		if err == nil && !exists && !checkout.BranchExists {
			// A new branch starts from the default branch, or no commit on an empty remote.
			head, _, err = s.repoService.RemoteRefHead(ctx, localSync.Repository.URL, "HEAD", authConfig)
		}
		if err != nil {
			return PerformResult{Result: result}, false, s.failBackup(ctx, localSync, result, actor, backupFailureReason(err), "Failed to verify repository checkout", err, false)
		}
		if exists != checkout.BranchExists || head != checkout.HeadCommit {
			return PerformResult{Result: result}, true, git.ErrPushRejected
		}
	}

	analysis, err := analyzeBackup(ctx, checkout.RepoPath, localSync.BackupDirectory, snapshot, baseline, opts.Adopt)
	if err != nil {
		return PerformResult{Result: result}, false, s.failBackup(ctx, localSync, result, actor, types.GitOpsBackupFailureRepository, "Failed to read remote backup", err, false)
	}
	switch analysis.state {
	case BackupPreviewClean:
		if checkout.BranchExists {
			if recordBackupSuccessErr := s.recordBackupSuccess(ctx, localSync, snapshot, backupRecord{
				startedAt: startedAt,
				commit:    checkout.HeadCommit,
			}); recordBackupSuccessErr != nil {
				return PerformResult{Result: result}, false, s.failBackup(ctx, localSync, result, actor, types.GitOpsBackupFailureSnapshot, "Failed to record backup", recordBackupSuccessErr, false)
			}
			result.Success = true
			result.Message = "Repository already contains the current files for project " + project.Name
			return PerformResult{Result: result, Commit: checkout.HeadCommit}, false, nil
		}
	case BackupPreviewConflict:
		return PerformResult{Result: result}, false, s.failBackup(
			ctx,
			localSync,
			result,
			actor,
			types.GitOpsBackupFailureConflict,
			"Backup files changed in the repository",
			fmt.Errorf(
				"%d backup file(s) changed in the repository since the last backup: %s",
				len(
					analysis.conflicts,
				),
				changedPathList(
					analysis.conflicts,
				),
			),
			true,
		)
	case BackupPreviewOccupied:
		return PerformResult{Result: result}, false, s.failBackup(
			ctx,
			localSync,
			result,
			actor,
			types.GitOpsBackupFailureDestinationOccupied,
			"Backup directory already contains unrelated files",
			fmt.Errorf(
				"directory %s on branch %s already contains files that are not an Arcane backup",
				localSync.BackupDirectory,
				localSync.Branch,
			),
			true,
		)
	}

	var message strings.Builder
	if localSync.CommitMessage != "" {
		message.WriteString(strings.NewReplacer("{project}", project.Name, "{user}", actor.Username).Replace(localSync.CommitMessage))
	} else {
		fmt.Fprintf(&message, "Back up %s from Arcane", project.Name)
		if actor.Username != "" && actor.ID != types.SystemUser.ID {
			fmt.Fprintf(&message, " (%s)", actor.Username)
		}
	}
	message.WriteString("\n")
	for _, change := range analysis.changes[:min(len(analysis.changes), BackupCommitFileLines)] {
		fmt.Fprintf(&message, "\n%s %s", change.Change, change.Path)
	}
	if extra := len(analysis.changes) - BackupCommitFileLines; extra > 0 {
		fmt.Fprintf(&message, "\n... and %d more", extra)
	}
	request := git.CommitRequest{
		Message:     message.String(),
		AuthorName:  identity.Name,
		AuthorEmail: identity.Email,
		SignKey:     identity.SignKey,
	}
	for _, file := range snapshot.files {
		request.Files = append(request.Files, git.CommitFile{Path: path.Join(localSync.BackupDirectory, file.Path), Content: file.Content, Executable: file.Executable})
	}
	for _, removed := range analysis.remove {
		request.Remove = append(request.Remove, path.Join(localSync.BackupDirectory, removed))
	}
	legacyManifest := path.Join(localSync.BackupDirectory, LegacyBackupManifestFileName)
	if exists, existsErr := (acfs.Root{Path: checkout.RepoPath}).Exists(ctx, "/"+legacyManifest); existsErr == nil && exists {
		request.Remove = append(request.Remove, legacyManifest)
	}

	if opts.BeforePush != nil && (analysis.state != BackupPreviewClean || len(request.Remove) > 0) {
		if beforeErr := opts.BeforePush(ctx); beforeErr != nil {
			return PerformResult{Result: result}, false, s.failBackup(ctx, localSync, result, actor, types.GitOpsBackupFailureSnapshot, "Failed to record pending redeploy", beforeErr, false)
		}
	}

	commit, committed, err := s.repoService.CommitAndPush(ctx, checkout, request, authConfig)
	if err != nil {
		if errors.Is(err, git.ErrPushRejected) {
			return PerformResult{Result: result}, true, err
		}
		return PerformResult{Result: result}, false, s.failBackup(ctx, localSync, result, actor, backupFailureReason(err), "Failed to push backup", err, false)
	}

	if recordCommittedBackupErr := s.recordBackupSuccess(ctx, localSync, snapshot, backupRecord{
		startedAt: startedAt,
		commit:    commit,
		committed: committed,
	}); recordCommittedBackupErr != nil {
		return PerformResult{Result: result}, false, s.failBackup(ctx, localSync, result, actor, types.GitOpsBackupFailureSnapshot, "Failed to record backup", recordCommittedBackupErr, false)
	}
	result.Success = true
	result.Message = fmt.Sprintf("Backed up %d file(s) for project %s to %s", len(snapshot.files), project.Name, localSync.BackupDirectory)
	if _, eventErr := s.eventService.CreateEvent(ctx, eventInternal.CreateEventRequest{
		Type:          eventInternal.EventTypeGitSyncRun,
		Severity:      eventInternal.EventSeveritySuccess,
		Title:         "Git backup completed",
		Description:   fmt.Sprintf("Backed up project '%s' to '%s' (%s)", project.Name, localSync.BackupDirectory, commit[:min(len(commit), 12)]),
		ResourceType:  new("git_sync"),
		ResourceID:    new(localSync.ID),
		ResourceName:  new(localSync.Name),
		UserID:        new(actor.ID),
		Username:      new(actor.Username),
		EnvironmentID: new(localSync.EnvironmentID),
	}); eventErr != nil {
		slog.WarnContext(ctx, "Failed to record git backup audit event", "syncId", localSync.ID, "commit", commit, "error", eventErr)
	}
	slog.InfoContext(ctx, "Git backup completed", "syncId", localSync.ID, "project", project.Name, "commit", commit, "committed", committed)
	return PerformResult{Result: result, Commit: commit, Committed: committed}, false, nil
}

func (s *Service) recordBackupSuccess(ctx context.Context, localSync *projectInternal.GitOpsSync, snapshot *backupSnapshot, record backupRecord) error {
	now := time.Now()
	paths := make([]string, 0, len(snapshot.files))
	for _, file := range snapshot.files {
		paths = append(paths, file.Path)
	}
	hashes, err := json.Marshal(snapshot.hashes, json.Deterministic(true))
	if err != nil {
		return fmt.Errorf("failed to encode backup snapshot: %w", err)
	}
	updates := map[string]any{
		"last_sync_status":      "success",
		"last_sync_at":          now,
		"last_sync_error":       nil,
		"last_backup_snapshot":  string(hashes),
		"backup_conflict":       false,
		"backup_failure_reason": nil,
		"synced_files":          projectInternal.EncodeSyncedFiles(paths),
	}
	if record.commit != "" {
		updates["last_sync_commit"] = record.commit
	}
	if record.committed || localSync.LastBackupAt == nil {
		updates["last_backup_at"] = now
	}
	if recordBackupSuccessErr := s.db.WithContext(ctx).Model(&projectInternal.GitOpsSync{}).Where("id = ?", localSync.ID).Updates(updates).Error; recordBackupSuccessErr != nil {
		slog.ErrorContext(ctx, "Failed to record git backup success", "error", recordBackupSuccessErr, "syncId", localSync.ID)
	}
	if clearBackupPendingErr := s.db.WithContext(ctx).Model(&projectInternal.GitOpsSync{}).
		Where("id = ? AND (backup_pending_since IS NULL OR backup_pending_since <= ?)", localSync.ID, record.startedAt).
		Updates(map[string]any{"backup_pending": false, "backup_pending_since": nil}).Error; clearBackupPendingErr != nil {
		slog.ErrorContext(ctx, "Failed to clear git backup pending flag", "error", clearBackupPendingErr, "syncId", localSync.ID)
	}
	return nil
}

func (s *Service) RecordPull(ctx context.Context, req RecordPullRequest) error {
	if len(req.Plan.Files) == 0 && len(req.Plan.Removed) == 0 {
		return nil
	}
	hashes := make(map[string]string)
	maps.Copy(hashes, req.Sync.BackupSnapshot())
	for _, file := range req.Plan.Files {
		hashes[file.RelativePath] = req.Plan.Baseline[file.RelativePath]
	}
	for _, file := range req.Plan.Removed {
		delete(hashes, file)
	}
	encoded, err := json.Marshal(hashes, json.Deterministic(true))
	if err != nil {
		return s.failBackup(ctx, req.Sync, req.Result, req.Actor, types.GitOpsBackupFailureSnapshot, "Failed to record pulled files", fmt.Errorf("failed to encode backup snapshot: %w", err), false)
	}
	// Update the in-memory baseline too, so a retry recognizes files already pulled.
	if updateErr := s.db.WithContext(ctx).Model(req.Sync).Omit(clause.Associations).Update("last_backup_snapshot", string(encoded)).Error; updateErr != nil {
		return s.failBackup(ctx, req.Sync, req.Result, req.Actor, types.GitOpsBackupFailureSnapshot, "Failed to record pulled files", updateErr, false)
	}
	return nil
}

func (
	s *Service,
) failBackup(
	ctx context.Context,
	localSync *projectInternal.GitOpsSync,
	result *types.GitOpsSyncResult,
	actor types.Actor,
	reason, message string,
	failure error,
	needsAttention bool,
) error {
	errMsg := failure.Error()
	result.Message = message
	result.Error = new(errMsg)
	status := kit.Ternary(needsAttention, BackupStatusConflict, "failed")
	updates := map[string]any{
		"last_sync_at":          time.Now(),
		"last_sync_status":      status,
		"last_sync_error":       errMsg,
		"backup_conflict":       needsAttention,
		"backup_failure_reason": reason,
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if err := s.db.WithContext(writeCtx).Model(&projectInternal.GitOpsSync{}).Where("id = ?", localSync.ID).Updates(updates).Error; err != nil {
		slog.ErrorContext(ctx, "Failed to record git backup failure", "error", err, "syncId", localSync.ID)
	}
	s.logError(writeCtx, localSync, actor, errMsg)
	if needsAttention {
		return common.Classify(common.ErrConflict, fmt.Errorf("%s: %w", message, failure))
	}
	return fmt.Errorf("%s: %w", message, failure)
}

func (s *Service) Preview(previewCtx context.Context, syncRecord *projectInternal.GitOpsSync) (*types.GitOpsBackupPreview, error) {
	if syncRecord.ProjectID == nil {
		return nil, common.Classify(common.ErrNotFound, errors.New("backup sync has no project"))
	}
	project, found, err := s.projectService.FindProjectByID(previewCtx, *syncRecord.ProjectID)
	if err != nil {
		return nil, fmt.Errorf("failed to get project %s: %w", *syncRecord.ProjectID, err)
	}
	if !found {
		return nil, common.ErrProjectNotFound
	}
	if ensureProjectPathUnderRootErr := s.projectService.EnsureProjectPathUnderRoot(previewCtx, project); ensureProjectPathUnderRootErr != nil {
		return nil, ensureProjectPathUnderRootErr
	}
	authConfig, err := s.repoService.GetAuthConfig(previewCtx, syncRecord.Repository)
	if err != nil {
		return nil, err
	}
	checkout, err := s.repoService.CheckoutForWrite(previewCtx, syncRecord.Repository.URL, syncRecord.Branch, authConfig, 1)
	if err != nil {
		return nil, fmt.Errorf("failed to clone repository: %w", err)
	}
	defer s.repoService.DiscardCheckout(previewCtx, checkout)

	baseline := syncRecord.BackupSnapshot()
	var remote map[string]projects.SyncFile
	if syncRecord.Mode == types.GitOpsSyncModeBidirectional {
		selection, overrides, selectionErr := s.backupSelection(previewCtx, syncRecord, project)
		if selectionErr != nil {
			return nil, common.Classify(common.ErrBadRequest, selectionErr)
		}
		if remote, err = s.readRemoteBackup(previewCtx, syncRecord, checkout.RepoPath, slices.Concat(selection, overrides)); err != nil {
			return nil, common.Classify(common.ErrBadRequest, err)
		}
	}
	snapshot, err := s.buildBackupSnapshot(previewCtx, syncRecord, project, slices.Concat(slices.Collect(maps.Keys(remote)), slices.Collect(maps.Keys(baseline))))
	if err != nil {
		return nil, common.Classify(common.ErrBadRequest, err)
	}
	files := make([]string, 0, len(snapshot.files))
	for _, file := range snapshot.files {
		files = append(files, file.Path)
	}
	if syncRecord.Mode != types.GitOpsSyncModeBidirectional {
		analysis, analyzeErr := analyzeBackup(previewCtx, checkout.RepoPath, syncRecord.BackupDirectory, snapshot, baseline, false)
		if analyzeErr != nil {
			return nil, analyzeErr
		}
		return &types.GitOpsBackupPreview{
			State:        analysis.state,
			RemoteCommit: checkout.HeadCommit,
			Changes:      analysis.changes,
			Conflicts:    analysis.conflicts,
			Files:        files,
		}, nil
	}

	merge := mergeBackupStates(checkout, "", remote, snapshot.hashes, baseline)
	collisions, err := pullCollisions(previewCtx, project.Path, merge.plan)
	if err != nil {
		return nil, err
	}
	conflicts := slices.Concat(merge.conflicts, collisions)
	state := BackupPreviewChanges
	switch {
	case len(conflicts) > 0:
		state = BackupPreviewConflict
	case len(merge.changes) == 0:
		state = BackupPreviewClean
	}
	return &types.GitOpsBackupPreview{
		State:        state,
		RemoteCommit: checkout.HeadCommit,
		Changes:      merge.changes,
		Conflicts:    conflicts,
		Files:        files,
	}, nil
}

func (s *Service) backupComposeFiles(ctx context.Context, project *projectInternal.Project) (string, []string, error) {
	composePath, err := s.projectService.ResolveProjectComposeFile(ctx, project)
	if err != nil {
		return "", nil, err
	}
	relative, err := filepath.Rel(project.Path, composePath)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", nil, fmt.Errorf("compose file %s is outside the project directory", composePath)
	}
	primary := filepath.ToSlash(relative)
	overrides := make([]string, 0, len(projects.ComposeOverrideFileCandidates))
	for _, candidate := range projects.ComposeOverrideFileCandidates {
		overrides = append(overrides, path.Join(path.Dir(primary), candidate))
	}
	return primary, overrides, nil
}

func (s *Service) backupSelection(ctx context.Context, localSync *projectInternal.GitOpsSync, project *projectInternal.Project) ([]string, []string, error) {
	primary, overrides, err := s.backupComposeFiles(ctx, project)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", err.Error(), git.ErrSelectionInvalid)
	}
	paths := slices.Clone([]string(localSync.BackupPaths))
	selected := indexBackupPaths(paths)
	if !backupSelectionCovers(selected, primary) {
		selected[primary] = true
		paths = append(paths, primary)
	}
	for _, override := range overrides {
		if backupSelectionCovers(selected, override) {
			continue
		}
		if exists, existsErr := (acfs.Root{Path: project.Path}).Exists(ctx, "/"+override); existsErr == nil && exists {
			selected[override] = true
			paths = append(paths, override)
		}
	}
	return paths, overrides, nil
}

func (s *Service) buildBackupSnapshot(ctx context.Context, localSync *projectInternal.GitOpsSync, project *projectInternal.Project, tracked []string) (*backupSnapshot, error) {
	selection, _, err := s.backupSelection(ctx, localSync, project)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(selection))
	for _, selected := range selection {
		if localSync.Mode == types.GitOpsSyncModeBidirectional {
			if exists, existsErr := (acfs.Root{Path: project.Path}).Exists(ctx, "/"+selected); existsErr == nil && !exists {
				continue
			}
		}
		paths = append(paths, selected)
	}
	if localSync.SyncDirectory && len(tracked) > 0 {
		selected := indexBackupPaths(paths)
		for _, file := range tracked {
			if backupSelectionCovers(selected, file) || !inBackupScope(nil, true, file) {
				continue
			}
			if exists, existsErr := (acfs.Root{Path: project.Path}).Exists(ctx, "/"+file); existsErr == nil && exists {
				selected[file] = true
				paths = append(paths, file)
			}
		}
	}
	skipFile := func(name string) bool {
		return !inBackupScope(nil, true, name)
	}
	options := git.CollectOptions{
		MaxFiles:     localSync.MaxSyncFiles,
		MaxTotalSize: localSync.MaxSyncTotalSize,
		SkipDir:      projects.IsInternalScratchDirName,
		SkipFile:     skipFile,
	}

	for range BackupSnapshotMaxRetry {
		files, collectFilesErr := git.CollectFiles(ctx, project.Path, paths, options)
		if collectFilesErr != nil {
			return nil, collectFilesErr
		}
		snapshot := &backupSnapshot{files: files, hashes: make(map[string]string, len(files))}
		for _, file := range files {
			snapshot.hashes[file.Path] = kit.SHA256Hex(file.Content) + kit.Ternary(file.Executable, BackupModeExecutable, BackupModeRegular)
		}

		stable := true
		for _, file := range files {
			content, readFileErr := acfs.Root{Path: project.Path}.ReadFile(ctx, "/"+file.Path)
			if readFileErr != nil {
				return nil, fmt.Errorf("cannot re-read %s: %v: %w", file.Path, readFileErr.Error(), git.ErrSelectionUnreadable)
			}
			if !bytes.Equal(content, file.Content) {
				stable = false
				break
			}
		}
		if stable {
			return snapshot, nil
		}
	}
	return nil, fmt.Errorf("project files changed while the backup snapshot was being taken: %w", git.ErrSelectionInvalid)
}

func analyzeBackup(ctx context.Context, repoPath, directory string, snapshot *backupSnapshot, baseline map[string]string, adopt bool) (backupAnalysis, error) {
	analysis := backupAnalysis{conflicts: []types.GitOpsBackupFileChange{}}
	entries, err := acfs.Root{Path: repoPath}.List(ctx, "/"+directory)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return analysis, fmt.Errorf("failed to inspect remote backup directory: %w", err)
	}
	occupied := err == nil && len(entries) > 0
	remote := make(map[string]string)
	if occupied {
		executable, executableErr := git.ExecutableFiles(repoPath)
		if executableErr != nil {
			return analysis, executableErr
		}
		for _, owned := range []map[string]string{baseline, snapshot.hashes} {
			for file := range owned {
				if _, done := remote[file]; done {
					continue
				}
				content, readErr := acfs.Root{Path: repoPath}.ReadFile(ctx, "/"+path.Join(directory, file))
				if errors.Is(readErr, fs.ErrNotExist) {
					continue
				}
				if readErr != nil {
					return analysis, fmt.Errorf("failed to read remote backup file %s: %w", file, readErr)
				}
				remote[file] = kit.SHA256Hex(content) + kit.Ternary(executable[path.Join(directory, file)], BackupModeExecutable, BackupModeRegular)
			}
		}
	}

	analysis.changes = diffBackupHashes(snapshot.hashes, remote)
	for file := range remote {
		if _, ok := snapshot.hashes[file]; !ok {
			analysis.remove = append(analysis.remove, file)
		}
	}
	slices.Sort(analysis.remove)

	switch {
	case len(analysis.changes) == 0:
		analysis.state = BackupPreviewClean
	case adopt:
		analysis.state = BackupPreviewChanges
	case baseline == nil && occupied:
		analysis.state = BackupPreviewOccupied
	case baseline == nil:
		analysis.state = BackupPreviewChanges
	default:
		analysis.conflicts = diffBackupHashes(remote, baseline)
		analysis.state = BackupPreviewChanges
		if len(analysis.conflicts) > 0 {
			analysis.state = BackupPreviewConflict
		}
	}
	return analysis, nil
}

func (s *Service) cloneBackupBranch(ctx context.Context, syncRecord *projectInternal.GitOpsSync) (string, func(), error) {
	authConfig, err := s.repoService.GetAuthConfig(ctx, syncRecord.Repository)
	if err != nil {
		return "", func() {}, err
	}
	checkout, err := s.repoService.CheckoutForWrite(ctx, syncRecord.Repository.URL, syncRecord.Branch, authConfig, 0)
	if err != nil {
		return "", func() {}, fmt.Errorf("failed to clone repository: %w", err)
	}
	cleanup := func() { s.repoService.DiscardCheckout(ctx, checkout) }
	if !checkout.BranchExists {
		return "", cleanup, nil
	}
	return checkout.RepoPath, cleanup, nil
}

func (s *Service) History(historyCtx context.Context, syncRecord *projectInternal.GitOpsSync, limit int) (*types.GitOpsBackupHistoryResponse, error) {
	repoPath, cleanup, err := s.cloneBackupBranch(historyCtx, syncRecord)
	defer cleanup()
	if err != nil {
		return nil, err
	}
	response := &types.GitOpsBackupHistoryResponse{Entries: []types.GitOpsBackupHistoryEntry{}}
	if repoPath == "" {
		return response, nil
	}
	if limit <= 0 {
		limit = DefaultBackupHistoryLimit
	}
	entries, err := s.repoService.DirectoryHistory(historyCtx, repoPath, syncRecord.BackupDirectory, limit)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		response.Entries = append(response.Entries, types.GitOpsBackupHistoryEntry{Commit: entry.Hash, Author: entry.Author, Message: entry.Message, Date: entry.Date, Files: entry.Files})
	}
	return response, nil
}

func (s *Service) Revision(revisionCtx context.Context, syncRecord *projectInternal.GitOpsSync, commit string) (*types.GitOpsBackupRevision, error) {
	commit = strings.TrimSpace(commit)
	repoPath, cleanup, err := s.cloneBackupBranch(revisionCtx, syncRecord)
	defer cleanup()
	if err != nil {
		return nil, err
	}
	if repoPath == "" {
		return nil, common.Classify(common.ErrNotFound, errors.New("revision not found"))
	}
	entry, diffs, err := s.repoService.CommitDiff(revisionCtx, repoPath, commit, syncRecord.BackupDirectory)
	if errors.Is(err, git.ErrInvalidCommit) {
		return nil, common.Classify(common.ErrBadRequest, err)
	}
	if err != nil {
		return nil, common.Classify(common.ErrNotFound, err)
	}
	revision := &types.GitOpsBackupRevision{
		Entry: types.GitOpsBackupHistoryEntry{Commit: entry.Hash, Author: entry.Author, Message: entry.Message, Date: entry.Date, Files: entry.Files},
		Diffs: []types.GitOpsBackupFileDiff{},
	}
	for _, diff := range diffs {
		revision.Diffs = append(revision.Diffs, types.GitOpsBackupFileDiff{Path: diff.Path, Patch: diff.Patch})
	}
	return revision, nil
}

func diffBackupHashes(local, remote map[string]string) []types.GitOpsBackupFileChange {
	var changes []types.GitOpsBackupFileChange
	for file, hash := range local {
		remoteHash, ok := remote[file]
		switch {
		case !ok:
			changes = append(changes, types.GitOpsBackupFileChange{Path: file, Change: BackupChangeAdded})
		case !sameBackupState(remoteHash, hash):
			changes = append(changes, types.GitOpsBackupFileChange{Path: file, Change: BackupChangeModified})
		}
	}
	for file := range remote {
		if _, ok := local[file]; !ok {
			changes = append(changes, types.GitOpsBackupFileChange{Path: file, Change: BackupChangeRemoved})
		}
	}
	slices.SortFunc(changes, func(a, b types.GitOpsBackupFileChange) int { return strings.Compare(a.Path, b.Path) })
	return changes
}

func changedPathList(changes []types.GitOpsBackupFileChange) string {
	names := make([]string, 0, BackupCommitFileLines+1)
	for _, change := range changes[:min(len(changes), BackupCommitFileLines)] {
		names = append(names, change.Path)
	}
	if len(changes) > BackupCommitFileLines {
		names = append(names, "...")
	}
	return strings.Join(names, ", ")
}

func sameBackupState(a, b string) bool {
	hashA, modeA, knownA := strings.Cut(a, ":")
	hashB, modeB, knownB := strings.Cut(b, ":")
	return hashA == hashB && (!knownA || !knownB || modeA == modeB)
}

func inBackupScope(selection map[string]bool, wholeDirectory bool, file string) bool {
	if selection[file] {
		return true
	}
	segments := strings.Split(file, "/")
	for _, dir := range segments[:len(segments)-1] {
		if dir == ".git" || projects.IsInternalScratchDirName(dir) {
			return false
		}
	}
	name := segments[len(segments)-1]
	if slices.Contains(projects.ReservedRootEnvFiles, name) || strings.HasPrefix(name, ".env.") || strings.HasSuffix(name, ".env") {
		return false
	}
	return wholeDirectory || backupSelectionCovers(selection, file)
}

func indexBackupPaths(paths []string) map[string]bool {
	selected := make(map[string]bool, len(paths))
	for _, name := range paths {
		selected[name] = true
	}
	return selected
}

func backupSelectionCovers(selected map[string]bool, file string) bool {
	for !selected[file] {
		i := strings.LastIndexByte(file, '/')
		if i < 0 {
			return false
		}
		file = file[:i]
	}
	return true
}

func normalizeBackupPaths(ctx context.Context, rules backupPathRules, raw []string) ([]string, error) {
	normalized := make([]string, 0, len(raw))
	for _, entry := range raw {
		cleaned, err := kit.NormalizeRelativePath(entry)
		if err != nil {
			return nil, fmt.Errorf("invalid backup path %q: %w", entry, err)
		}
		localBase := path.Base(cleaned)
		if localBase == projects.GitSourceEnvFileName || localBase == projects.GlobalEnvFileName || slices.Contains(strings.Split(cleaned, "/"), ".git") {
			return nil, fmt.Errorf("backup path %q is reserved", entry)
		}
		normalized = append(normalized, cleaned)
		if rules.mode != types.GitOpsSyncModeBidirectional {
			continue
		}
		if slices.Contains(projects.ReservedRootEnvFiles, cleaned) {
			return nil, fmt.Errorf("backup path %q is an Arcane-managed env file and cannot be synced both ways", entry)
		}
		exists, err := acfs.Root{Path: rules.projectPath}.Exists(ctx, "/"+cleaned)
		if err != nil {
			return nil, fmt.Errorf("cannot inspect backup path %q: %w", entry, err)
		}
		if !exists && !slices.Contains(rules.saved, cleaned) {
			return nil, fmt.Errorf("backup path %q does not exist in the project", entry)
		}
	}
	normalized = kit.Unique(normalized)
	slices.Sort(normalized)
	return normalized, nil
}

func backupFailureReason(err error) string {
	switch {
	case errors.Is(err, common.ErrProjectNotFound):
		return types.GitOpsBackupFailureProjectMissing
	case errors.Is(err, git.ErrSelectionUnreadable):
		return types.GitOpsBackupFailureUnreadableFiles
	case errors.Is(err, git.ErrSelectionLimits):
		return types.GitOpsBackupFailureLimits
	case errors.Is(err, git.ErrSelectionInvalid):
		return types.GitOpsBackupFailureSnapshot
	}
	message := strings.ToLower(err.Error())
	for _, marker := range []string{"authentication", "authorization", "ssh", "credential"} {
		if strings.Contains(message, marker) {
			return types.GitOpsBackupFailureAuth
		}
	}
	return types.GitOpsBackupFailureRepository
}

func ensureBackupDestinationFree(tx *gorm.DB, excludeSyncID, repositoryID, branch, directory string) error {
	var others []projectInternal.GitOpsSync
	q := tx.Select("id", "backup_directory").
		Where("mode IN ? AND repository_id = ? AND branch = ?", projectInternal.GitOpsPushModes, repositoryID, branch)
	if excludeSyncID != "" {
		q = q.Where("id <> ?", excludeSyncID)
	}
	if err := q.Find(&others).Error; err != nil {
		return fmt.Errorf("failed to check backup destinations: %w", err)
	}
	for _, other := range others {
		if other.BackupDirectory == directory || strings.HasPrefix(other.BackupDirectory, directory+"/") || strings.HasPrefix(directory, other.BackupDirectory+"/") {
			return common.Classify(common.ErrConflict, fmt.Errorf("backup directory %q overlaps with an existing backup at %q on this branch", directory, other.BackupDirectory))
		}
	}
	return nil
}
