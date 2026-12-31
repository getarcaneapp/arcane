package sync

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	goGit "github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/transport"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"
	kitfs "kit.getarcane.app/fs"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	gitrepoInternal "getarcane.dev/arcane/v3/internal/gitrepo"
	projectInternal "getarcane.dev/arcane/v3/internal/project"
	"getarcane.dev/arcane/v3/internal/scheduler/jobcontext"
	swarmInternal "getarcane.dev/arcane/v3/internal/swarm"
	"getarcane.dev/arcane/v3/pkg/gitutil"
	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/types/v3"
)

type (
	Service struct {
		db             *database.DB
		repoService    *gitrepoInternal.GitRepositoryService
		projectService *projectInternal.ProjectService
		swarmService   *swarmInternal.SwarmService
		eventService   *eventInternal.EventService
		logError       func(context.Context, *projectInternal.GitOpsSync, types.Actor, string)
		unregisterJob  func(context.Context, string)
		discover       func(context.Context, *projectInternal.GitOpsSync, types.Actor, string, bool) (string, error)
	}
	syncRevision struct {
		Commit string `json:"commit"`
	}
	preparedSyncSource struct {
		envContent       *string
		overrideContent  *string
		pull             *PullRequest
		repoPath         string
		commitHash       string
		commitMessage    string
		composeContent   string
		overrideFileName string
		// replay marks a retry of a pinned revision, which redeploys even when the files are unchanged.
		replay bool
	}
	stagedDirectorySync struct {
		project       *database.Project
		gitEnvContent *string
		stagePath     string
		// stageLogical is stagePath relative to the projects directory, the root every staging mutation is confined to.
		stageLogical    string
		composeFileName string
		expected        map[string]string
		syncFiles       []projects.SyncFile
		syncedFiles     []string
		oldSyncedFiles  []string
		// backupScope names every live path promotion may create, rewrite or delete.
		backupScope     projects.ProjectUpdateBackupScope
		serviceCount    int
		contentsChanged bool
		partial         bool
	}

	PullRequest struct {
		Sync        *projectInternal.GitOpsSync
		Actor       types.Actor
		Result      *types.GitOpsSyncResult
		Expected    map[string]string
		Env         *string
		Commit      string
		Files       []projects.SyncFile
		Removed     []string
		EnvChanged  bool
		DeferDeploy bool
	}

	PullResult struct {
		Result      *types.GitOpsSyncResult
		Changed     bool
		NeedsDeploy bool
	}

	Params struct {
		DB             *database.DB
		RepoService    *gitrepoInternal.GitRepositoryService
		ProjectService *projectInternal.ProjectService
		SwarmService   *swarmInternal.SwarmService
		EventService   *eventInternal.EventService
		LogError       func(context.Context, *projectInternal.GitOpsSync, types.Actor, string)
		UnregisterJob  func(context.Context, string)
		// Discover syncs every stack found in the checkout at repoPath and returns a summary; replay marks a retry of a pinned revision.
		Discover func(ctx context.Context, sync *projectInternal.GitOpsSync, actor types.Actor, repoPath string, replay bool) (string, error)
	}
)

func New(p Params) *Service {
	return &Service{
		db:             p.DB,
		repoService:    p.RepoService,
		projectService: p.ProjectService,
		swarmService:   p.SwarmService,
		eventService:   p.EventService,
		logError:       p.LogError,
		unregisterJob:  p.UnregisterJob,
		discover:       p.Discover,
	}
}

func (s *Service) Unchanged(ctx context.Context, sync *projectInternal.GitOpsSync) bool {
	if run, ok := jobcontext.Run(ctx); ok && run.Trigger == "manual" && sync.EffectiveRedeployPolicy() == types.GitOpsRedeployPolicyAlways {
		return false
	}
	if slices.Contains(projectInternal.GitOpsPushModes, sync.Mode) || sync.PendingRedeploy || kit.FromPtr(sync.LastSyncStatus) != "success" || sync.Repository == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	authConfig, err := s.repoService.GetAuthConfig(ctx, sync.Repository)
	if err != nil {
		return false
	}
	head, exists, err := s.repoService.RemoteBranchHead(ctx, sync.Repository.URL, sync.Branch, authConfig)
	if err != nil || !exists || head != kit.FromPtr(sync.LastSyncCommit) {
		return false
	}
	now := time.Now().UTC()
	unchanged, err := s.db.SetGitOpsSyncUnchanged(ctx, database.SetGitOpsSyncUnchangedParams{ //exhaustruct:enforce
		LastSyncAt:     &now,
		UpdatedAt:      &now,
		ID:             sync.ID,
		LastSyncCommit: &head,
	})
	if err != nil || unchanged == 0 {
		return false
	}
	sync.LastSyncAt, sync.UpdatedAt = &now, &now
	return true
}

func (s *Service) Run(ctx context.Context, sourceTimeout time.Duration, sync *projectInternal.GitOpsSync, actor types.Actor, result *types.GitOpsSyncResult) (*types.GitOpsSyncResult, error) {
	pinned := ""
	if run, ok := jobcontext.Run(ctx); ok {
		index := slices.IndexFunc(run.Outcome.Targets, func(target types.TargetOutcome) bool {
			return target.ID == sync.ID && len(target.RecoveryData) > 0
		})
		var revision syncRevision
		if index >= 0 {
			if err := json.Unmarshal(run.Outcome.Targets[index].RecoveryData, &revision); err != nil {
				return result, err
			}
		}
		pinned = revision.Commit
	}
	if pinned != "" && !sync.PendingRedeploy && kit.FromPtr(sync.LastSyncCommit) == pinned && kit.FromPtr(sync.LastSyncStatus) == "success" {
		result.Success = true
		result.Message = "Revision " + pinned + " is already synced"
		return result, nil
	}

	stageCtx, cancelStage := context.WithTimeout(ctx, sourceTimeout)
	defer cancelStage()

	source, err := s.prepareSyncSource(stageCtx, sync, result, actor, pinned)
	if source != nil && sync.ClonePath == "" {
		defer s.repoService.Discard(ctx, source.repoPath)
	}
	if err != nil {
		return result, err
	}

	if result.Skipped {
		// A discovered stack nobody touches must not fall behind the shallow history its next comparison needs.
		if sync.ClonePath != "" {
			s.updateSyncStatus(ctx, sync, "success", "", source.commitHash, nil, nil)
		}
		return result, nil
	}
	if sync.Mode == types.GitOpsSyncModeDiscover {
		summary, discoverErr := s.discover(ctx, sync, actor, source.repoPath, source.replay)
		if discoverErr != nil {
			return result, s.failSync(ctx, result, sync, actor, cmp.Or(summary, "Failed to discover stacks"), discoverErr)
		}
		s.updateSyncStatus(ctx, sync, "success", "", source.commitHash, nil, nil)
		result.Success, result.Message = true, summary
		s.logCompleted(ctx, sync, actor, "Git sync completed", fmt.Sprintf("Successfully synced '%s': %s", sync.Name, summary))
		return result, nil
	}
	var syncFiles []projects.SyncFile
	if sync.SyncDirectory {
		if syncFiles, err = s.walkAndParseSyncDirectory(stageCtx, sync, source); err != nil {
			return result, s.failSync(ctx, result, sync, actor, "Failed to walk directory", err)
		}
	}
	res, _, _, err := s.deliver(ctx, stageCtx, sync, actor, result, source, syncFiles)
	return res, err
}

func (s *Service) Pull(ctx, stageCtx context.Context, req PullRequest) (PullResult, error) {
	if len(req.Files) == 0 && len(req.Removed) == 0 && !req.EnvChanged && !req.Sync.PendingRedeploy && req.Sync.EnvContent == nil {
		req.Result.Success = true
		req.Result.Message = "No repository changes to pull"
		return PullResult{Result: req.Result}, nil
	}
	if err := s.projectService.DropRemovedSyncEnv(ctx, req.Sync); err != nil {
		return PullResult{Result: req.Result}, s.failSync(ctx, req.Result, req.Sync, req.Actor, "Failed to drop removed sync variables", err)
	}
	run, _ := jobcontext.Run(ctx)
	source := &preparedSyncSource{
		commitHash: req.Commit,
		pull:       &req,
		replay: slices.ContainsFunc(run.Outcome.Targets, func(recorded types.TargetOutcome) bool {
			return recorded.ID == req.Sync.ID+":deploy"
		}),
	}
	res, changed, needsDeploy, err := s.deliver(ctx, stageCtx, req.Sync, req.Actor, req.Result, source, req.Files)
	return PullResult{Result: res, Changed: changed, NeedsDeploy: needsDeploy}, err
}

func (s *Service) MarkPendingRedeploy(ctx context.Context, sync *projectInternal.GitOpsSync) error {
	if sync.TargetType == "swarm_stack" || sync.PendingRedeploy {
		return nil
	}
	if !s.shouldRedeploy(ctx, sync, kit.FromPtr(sync.ProjectID)) {
		return nil
	}
	if err := s.setPendingRedeploy(ctx, sync.ID, true); err != nil {
		return fmt.Errorf("failed to record pending redeploy: %w", err)
	}
	sync.PendingRedeploy = true
	return nil
}

func (s *Service) ClearPendingRedeploy(ctx context.Context, sync *projectInternal.GitOpsSync) {
	if !sync.PendingRedeploy {
		return
	}
	if err := s.setPendingRedeploy(ctx, sync.ID, false); err != nil {
		slog.WarnContext(ctx, "Failed to clear unused pending redeploy after Git sync", "error", err, "syncId", sync.ID)
		return
	}
	sync.PendingRedeploy = false
}

func (s *Service) Deploy(ctx context.Context, sync *projectInternal.GitOpsSync, actor types.Actor, result *types.GitOpsSyncResult, commit string) error {
	if sync.TargetType == "swarm_stack" {
		return nil
	}
	projectID := kit.FromPtr(sync.ProjectID)
	if projectID == "" {
		return nil
	}
	project, found, err := s.projectService.FindProjectByID(ctx, projectID)
	if err != nil {
		return s.failSync(ctx, result, sync, actor, "Failed to load project for redeploy", fmt.Errorf("failed to get project %s: %w", projectID, err))
	}
	if !found {
		return nil
	}
	pendingBefore := sync.PendingRedeploy
	shouldRedeploy := s.shouldRedeploy(ctx, sync, project.ID)
	if !pendingBefore && !shouldRedeploy && !sync.PullImageAfterSync {
		return nil
	}
	if shouldRedeploy {
		if markErr := s.setPendingRedeploy(ctx, sync.ID, true); markErr != nil {
			return s.failSync(ctx, result, sync, actor, "Failed to record pending redeploy", markErr)
		}
		sync.PendingRedeploy = true
	}
	run, _ := jobcontext.Run(ctx)
	source := &preparedSyncSource{
		commitHash: commit,
		replay: slices.ContainsFunc(run.Outcome.Targets, func(recorded types.TargetOutcome) bool {
			return recorded.ID == sync.ID+":deploy"
		}),
	}
	if err = s.deployOnce(ctx, sync, project, actor, source); err != nil {
		errMsg := err.Error()
		result.Success = false
		result.Message = "Sync completed but redeploy failed"
		result.Error = &errMsg
		s.updateSyncStatus(ctx, sync, "failed", errMsg, commit, nil, nil)
		s.logError(ctx, sync, actor, errMsg)
		return err
	}
	return nil
}

func (s *Service) deliver(
	ctx, stageCtx context.Context,
	sync *projectInternal.GitOpsSync,
	actor types.Actor,
	result *types.GitOpsSyncResult,
	source *preparedSyncSource,
	syncFiles []projects.SyncFile,
) (*types.GitOpsSyncResult, bool, bool, error) {
	pendingBefore := sync.PendingRedeploy
	if markErr := s.MarkPendingRedeploy(ctx, sync); markErr != nil {
		return result, false, false, s.failSync(ctx, result, sync, actor, "Failed to record pending redeploy", markErr)
	}
	commit := kit.Ternary(sync.TargetType == "swarm_stack", "", source.commitHash)
	ctx, stageCtx = context.WithValue(ctx, projects.GitCommitKey{}, commit), context.WithValue(stageCtx, projects.GitCommitKey{}, commit)
	project, syncedFiles, changed, err := s.syncTarget(ctx, stageCtx, sync, actor, result, source, syncFiles)
	policy := sync.EffectiveRedeployPolicy()
	explicitDeploy := source.pull == nil && RedeploysUnchanged(ctx, sync)
	deployRequested := changed || source.replay || pendingBefore || explicitDeploy
	if !pendingBefore && !errors.Is(err, common.ErrProjectRollbackFailed) && (err != nil || !deployRequested) {
		s.ClearPendingRedeploy(ctx, sync)
	}
	if err != nil {
		return result, false, false, err
	}
	switch {
	case source.pull != nil:
		syncedFiles = nil
	case syncedFiles == nil:
		syncedFiles = []string{filepath.Base(sync.ComposePath)}
		if source.overrideFileName != "" {
			syncedFiles = append(syncedFiles, source.overrideFileName)
		}
	}

	filesOnly := policy == types.GitOpsRedeployPolicyNever && !sync.PullImageAfterSync && !pendingBefore
	needsDeploy := project != nil && !filesOnly && deployRequested
	if needsDeploy && !kit.FromPtr(source.pull).DeferDeploy {
		if sync.LastSyncCommit == nil {
			if commitErr := s.db.SetGitOpsSyncCommit(ctx, database.SetGitOpsSyncCommitParams{ //exhaustruct:enforce
				LastSyncCommit: &commit,
				UpdatedAt:      new(time.Now().UTC()),
				ID:             sync.ID,
			}); commitErr != nil {
				slog.WarnContext(ctx, "Failed to record first Git sync commit", "error", commitErr, "syncId", sync.ID)
			}
		}
		if err = s.deployOnce(ctx, sync, project, actor, source); err != nil {
			// The files reached disk, so the row keeps their revision and list.
			errMsg := err.Error()
			result.Message = "Sync completed but redeploy failed"
			result.Error = &errMsg
			s.updateSyncStatus(ctx, sync, "failed", errMsg, source.commitHash, syncedFiles, nil)
			s.logError(ctx, sync, actor, errMsg)
			return result, changed, needsDeploy, err
		}
	}

	var hashes map[string]string
	if source.pull == nil {
		hashes = s.managedHashes(ctx, project, source, syncFiles, sync.ManagedHashes)
	}
	s.updateSyncStatus(ctx, sync, "success", "", source.commitHash, syncedFiles, hashes)
	result.Success = true
	targetKind, targetName := "swarm stack", sync.ProjectName
	if project != nil {
		targetKind, targetName = "project", project.Name
	}
	s.logCompleted(ctx, sync, actor, kit.Ternary(project == nil, "Git sync completed for stack", "Git sync completed"),
		fmt.Sprintf("Successfully synced '%s' to %s '%s'", sync.Name, targetKind, targetName))
	slog.InfoContext(ctx, "GitOps sync completed", "syncId", sync.ID, "target", targetName)
	return result, changed, needsDeploy, nil
}

func (s *Service) logCompleted(ctx context.Context, sync *projectInternal.GitOpsSync, actor types.Actor, title, description string) {
	_, _ = s.eventService.CreateEvent(ctx, eventInternal.CreateEventRequest{
		Type:          eventInternal.EventTypeGitSyncRun,
		Severity:      eventInternal.EventSeveritySuccess,
		Title:         title,
		Description:   description,
		ResourceType:  new("git_sync"),
		ResourceID:    new(sync.ID),
		ResourceName:  new(sync.Name),
		UserID:        new(actor.ID),
		Username:      new(actor.Username),
		EnvironmentID: new(sync.EnvironmentID),
	})
}

func (s *Service) syncTarget(
	ctx, stageCtx context.Context,
	sync *projectInternal.GitOpsSync,
	actor types.Actor,
	result *types.GitOpsSyncResult,
	source *preparedSyncSource,
	syncFiles []projects.SyncFile,
) (*database.Project, []string, bool, error) {
	var project *database.Project
	var syncedFiles []string
	changed := false
	var err error
	// A single-file sync saves only the compose, override and .env: other files they reference never reach the target.
	// A swarm stack first deploys from the clone, where files .env.global references exist, then redeploys without them.
	globalEnvDir := ""
	if !sync.SyncDirectory && sync.TargetType == "swarm_stack" {
		if globalEnvDir, err = s.projectService.GetProjectsDirectory(ctx); err != nil {
			return nil, nil, false, s.failSync(ctx, result, sync, actor, "Failed to get projects directory", err)
		}
	}
	if !sync.SyncDirectory && projects.ComposeEnvRequiresDirectorySync(ctx, projects.DirectorySyncCheck{
		GlobalEnvDirectory: globalEnvDir,
		ComposePath:        sync.ComposePath,
		OverrideFileName:   source.overrideFileName,
		EnvContent:         source.envContent,
	}) {
		return nil, nil, false, s.failSync(ctx, result, sync, actor, "COMPOSE_FILE or COMPOSE_ENV_FILES references additional files",
			errors.New("the synced .env or global variables reference additional files via COMPOSE_FILE or COMPOSE_ENV_FILES; enable \"Sync entire directory\" for this sync"))
	}
	switch {
	case sync.TargetType == "swarm_stack":
		swarmFiles := make([]types.SwarmSyncFile, len(syncFiles))
		for i, file := range syncFiles {
			swarmFiles[i] = types.SwarmSyncFile{RelativePath: file.RelativePath, Content: file.Content}
			syncedFiles = append(syncedFiles, file.RelativePath)
		}
		composeDir := path.Dir(path.Join("/", filepath.ToSlash(sync.ComposePath)))
		// The stack saves its override as compose.override.yaml: also write it under its own name to the stack source
		// and clone working dir so COMPOSE_FILE resolves identical content on first deploy and later redeploys.
		if !sync.SyncDirectory && source.overrideFileName != "" && source.overrideFileName != projects.DefaultComposeOverrideFileName {
			overrideBytes := []byte(kit.FromPtr(source.overrideContent))
			swarmFiles = append(swarmFiles, types.SwarmSyncFile{RelativePath: source.overrideFileName, Content: overrideBytes})
			if writeErr := (acfs.Root{Path: source.repoPath}).Write(stageCtx, path.Join(composeDir, source.overrideFileName), overrideBytes, acfs.WriteOptions{Mode: kitfs.FilePerm}); writeErr != nil {
				return nil, nil, false, s.failSync(ctx, result, sync, actor, "Failed to write compose override file", writeErr)
			}
		}
		if !sync.SyncDirectory && sync.EnvContent != nil {
			if writeErr := (acfs.Root{Path: source.repoPath}).Write(stageCtx, path.Join(composeDir, ".env"), []byte(kit.FromPtr(source.envContent)), acfs.WriteOptions{Mode: kitfs.FilePerm}); writeErr != nil {
				return nil, nil, false, s.failSync(ctx, result, sync, actor, "Failed to write sync environment variables", writeErr)
			}
		}
		// Swarm tasks pull with only the auth embedded in the service spec, so registry auth is always resolved.
		request := types.SwarmStackDeployRequest{
			Name:             sync.ProjectName,
			ComposeContent:   source.composeContent,
			OverrideContent:  kit.FromPtr(source.overrideContent),
			EnvContent:       kit.FromPtr(source.envContent),
			Files:            swarmFiles,
			Prune:            true,
			WithRegistryAuth: true,
			// Directory syncs deploy from the saved stack source, which outlives the temporary clone; "" selects it.
			WorkingDir: kit.Ternary(sync.SyncDirectory, "", filepath.Join(source.repoPath, filepath.FromSlash(composeDir))),
			// Neither the repository nor the sync supplies variables, so the stack's saved .env stays in effect.
			KeepSavedEnv: source.envContent == nil,
		}
		started := time.Now()
		model, deployErr := s.swarmService.DeployStack(stageCtx, sync.EnvironmentID, request)
		var failure string
		if deployErr != nil {
			failure = deployErr.Error()
		}
		sync.Deployment = source.deployment(sync, &types.NotificationDispatchDeployment{
			Project: sync.ProjectName,
			Elapsed: time.Since(started).Round(time.Millisecond).String(),
			Failure: failure,
		})
		if deployErr != nil {
			return nil, nil, false, s.failSync(ctx, result, sync, actor, "Failed to deploy swarm stack", deployErr)
		}
		sync.DeployedServices = projectInternal.NewGitOpsDeployment(model)
		result.Message = fmt.Sprintf("Successfully deployed swarm stack %s from %s", sync.ProjectName, sync.ComposePath)
	case source.pull != nil:
		if project, syncedFiles, _, changed, err = s.syncProjectDirectory(stageCtx, sync, syncFiles, source.pull, actor); err != nil {
			message := kit.Ternary(errors.Is(err, common.ErrGitOpsSyncProjectBindingBroken), "GitOps project binding broken", "Failed to pull repository changes into the project")
			return nil, nil, false, s.failSync(ctx, result, sync, actor, message, err)
		}
		result.Message = fmt.Sprintf("Pulled %d changed file(s) into project %s", max(len(source.pull.Files)+len(source.pull.Removed), kit.Ternary(changed, 1, 0)), project.Name)
	case sync.SyncDirectory:
		if project, syncedFiles, _, changed, err = s.syncProjectDirectory(stageCtx, sync, syncFiles, nil, actor); err != nil {
			message := kit.Ternary(errors.Is(err, common.ErrGitOpsSyncProjectBindingBroken), "GitOps project binding broken", "Failed to sync project directory")
			return nil, nil, false, s.failSync(ctx, result, sync, actor, message, err)
		}
		result.Message = fmt.Sprintf("Successfully synced directory with %d files to project %s", len(syncedFiles), project.Name)
	default:
		if project, changed, err = s.syncComposeFile(stageCtx, sync, actor, result, source); err != nil {
			return nil, nil, false, err
		}
		result.Message = fmt.Sprintf("Successfully synced compose file from %s to project %s", sync.ComposePath, project.Name)
	}
	return project, syncedFiles, changed, nil
}

func (s *Service) deployOnce(ctx context.Context, sync *projectInternal.GitOpsSync, project *database.Project, actor types.Actor, source *preparedSyncSource) error {
	revision, err := json.Marshal(syncRevision{Commit: source.commitHash})
	if err != nil {
		return err
	}
	target := types.TargetOutcome{ResourceType: "gitops_deploy", ID: sync.ID + ":deploy", Status: types.RunStatusRunning, RecoveryData: revision}
	previous, _ := jobcontext.Run(ctx)
	if index := slices.IndexFunc(previous.Outcome.Targets, func(recorded types.TargetOutcome) bool { return recorded.ID == target.ID }); source.replay && index >= 0 {
		recorded := previous.Outcome.Targets[index]
		deployed := syncRevision{Commit: source.commitHash}
		if len(recorded.RecoveryData) > 0 {
			if decodeErr := json.Unmarshal(recorded.RecoveryData, &deployed); decodeErr != nil {
				return decodeErr
			}
		}
		switch {
		case recorded.Status == types.RunStatusRunning:
			return errors.New("the interrupted deploy may already have run its lifecycle hooks; redeploy the project to finish it")
		case recorded.Status == types.RunStatusSucceeded && deployed.Commit == source.commitHash:
			return nil
		}
	}
	if progressErr := jobcontext.Progress(ctx, target); progressErr != nil {
		return progressErr
	}
	deployErr := s.redeployIfRunningAfterSync(context.WithValue(ctx, projects.GitCommitKey{}, source.commitHash), sync, project, actor, source)
	// Interrupted mid-deploy, its effects are unknown, so the deploy stays running for the replay to refuse.
	if ctx.Err() != nil {
		return cmp.Or(deployErr, ctx.Err())
	}
	target.Status = kit.Ternary(deployErr == nil, types.RunStatusSucceeded, types.RunStatusFailed)
	return errors.Join(deployErr, jobcontext.Progress(ctx, target))
}

func (s *Service) prepareSyncSource(ctx context.Context, sync *projectInternal.GitOpsSync, result *types.GitOpsSyncResult, actor types.Actor, pinned string) (*preparedSyncSource, error) {
	repository := sync.Repository
	if repository == nil {
		return nil, s.failSync(ctx, result, sync, actor, "Repository not found", errors.New("repository not found"))
	}
	repoPath := sync.ClonePath
	if repoPath == "" {
		authConfig, err := s.repoService.GetAuthConfig(ctx, repository)
		if err != nil {
			return nil, s.failSync(ctx, result, sync, actor, "Failed to get authentication config", err)
		}
		// Replaying a pinned revision needs full history.
		depth := 1
		if pinned != "" {
			depth = 0
		} else if sync.ChangedFilesOnly || sync.Mode == types.GitOpsSyncModeDiscover {
			depth = 32
		}
		repoPath, err = s.repoService.Clone(ctx, repository.URL, sync.Branch, authConfig, depth)
		if err != nil {
			// Anything but a rejected or missing repository is worth another attempt.
			if !errors.Is(err, transport.ErrAuthenticationRequired) && !errors.Is(err, transport.ErrAuthorizationFailed) && !errors.Is(err, transport.ErrRepositoryNotFound) {
				err = common.Classify(common.ErrUnavailable, err)
			}
			return nil, s.failSync(ctx, result, sync, actor, "Failed to clone repository", err)
		}
	}
	source := &preparedSyncSource{repoPath: repoPath, replay: pinned != ""}

	repo, err := goGit.PlainOpen(repoPath)
	if err != nil {
		return source, s.failSync(ctx, result, sync, actor, "Failed to open repository", err)
	}
	defer func() { _ = repo.Close() }()
	head, err := repo.Head()
	if err != nil {
		return source, s.failSync(ctx, result, sync, actor, "GitOps source revision is unavailable", err)
	}
	hash := head.Hash()
	if pinned != "" && pinned != hash.String() {
		var ok bool
		hash, ok = plumbing.FromHex(pinned)
		if !ok || hash.IsZero() {
			return source, s.failSync(ctx, result, sync, actor, "Invalid pinned revision", git.ErrInvalidCommit)
		}
		tree, treeErr := repo.Worktree()
		if treeErr != nil {
			return source, s.failSync(ctx, result, sync, actor, "Failed to open repository worktree", treeErr)
		}
		if checkoutErr := tree.Checkout(&goGit.CheckoutOptions{Hash: hash}); checkoutErr != nil {
			return source, s.failSync(ctx, result, sync, actor, "Failed to check out revision "+pinned, checkoutErr)
		}
	}
	source.commitHash = hash.String()
	if commit, loadErr := repo.CommitObject(hash); loadErr == nil {
		source.commitMessage, _, _ = strings.Cut(strings.TrimSpace(commit.Message), "\n")
		if sync.ChangedFilesOnly && unaffected(ctx, repo, commit, sync) {
			result.Success, result.Skipped, result.Message = true, true, "No managed files changed"
			return source, nil
		}
	}
	revision, err := json.Marshal(syncRevision{Commit: source.commitHash})
	if err != nil {
		return source, s.failSync(ctx, result, sync, actor, "Failed to record sync revision", err)
	}
	progress := types.TargetOutcome{ResourceType: "gitops_sync", ID: sync.ID, Status: types.RunStatusRunning, RecoveryData: revision}
	if progressErr := jobcontext.Progress(ctx, progress); progressErr != nil {
		return source, progressErr
	}
	if sync.Mode == types.GitOpsSyncModeDiscover {
		return source, nil
	}

	if !s.repoService.FileExists(ctx, repoPath, sync.ComposePath) {
		return source, s.failSync(ctx, result, sync, actor, "Compose file not found at "+sync.ComposePath, errors.New("compose file not found: "+sync.ComposePath))
	}
	source.composeContent, err = s.repoService.ReadFile(ctx, repoPath, sync.ComposePath)
	if err != nil {
		return source, s.failSync(ctx, result, sync, actor, "Failed to read compose file", err)
	}

	composeDir := filepath.Dir(sync.ComposePath)
	envPath := filepath.Join(composeDir, ".env")
	if s.repoService.FileExists(ctx, repoPath, envPath) {
		if content, readErr := s.repoService.ReadFile(ctx, repoPath, envPath); readErr != nil {
			slog.WarnContext(ctx, "Failed to read .env file", "path", envPath, "error", readErr)
		} else {
			source.envContent = &content
		}
	}

	if err = s.resolveSyncOverride(ctx, sync, source); err != nil {
		return source, s.failSync(ctx, result, sync, actor, "Failed to read compose override file", err)
	}

	if err = s.projectService.DropRemovedSyncEnv(ctx, sync); err != nil {
		return source, s.failSync(ctx, result, sync, actor, "Failed to drop removed sync variables", err)
	}

	// A non-nil empty value means the variables were cleared; it still replaces the git layer so their old values go.
	if sync.EnvContent != nil {
		merged, mergeErr := projects.BuildEffectiveEnvContent(kit.FromPtr(source.envContent), *sync.EnvContent, nil)
		if mergeErr != nil {
			return source, s.failSync(ctx, result, sync, actor, "Failed to merge sync environment variables", mergeErr)
		}
		source.envContent = &merged
	}
	return source, nil
}

func (s *Service) resolveSyncOverride(ctx context.Context, sync *projectInternal.GitOpsSync, source *preparedSyncSource) error {
	if overridePath := strings.TrimSpace(sync.ComposeOverridePath); overridePath != "" {
		if !s.repoService.FileExists(ctx, source.repoPath, overridePath) {
			return errors.New("compose override file not found: " + overridePath)
		}
		content, err := s.repoService.ReadFile(ctx, source.repoPath, overridePath)
		if err != nil {
			return err
		}
		source.overrideContent = &content
		source.overrideFileName = overrideFileNameFor(overridePath)
		return nil
	}

	composeDir := filepath.Dir(sync.ComposePath)
	name, content, found, err := projects.ResolveComposeOverride(
		func(name string) bool {
			return s.repoService.FileExists(ctx, source.repoPath, filepath.Join(composeDir, name))
		},
		func(name string) (string, error) {
			return s.repoService.ReadFile(ctx, source.repoPath, filepath.Join(composeDir, name))
		},
	)
	if err != nil || !found {
		return err
	}
	source.overrideContent = &content
	source.overrideFileName = name
	return nil
}

func (s *Service) syncComposeFile(
	ctx context.Context, sync *projectInternal.GitOpsSync, actor types.Actor, result *types.GitOpsSyncResult, source *preparedSyncSource,
) (*database.Project, bool, error) {
	slog.InfoContext(ctx, "Using single file sync mode", "syncId", sync.ID, "composePath", sync.ComposePath)
	if projectID := kit.FromPtr(sync.ProjectID); projectID != "" {
		project, found, err := s.projectService.FindProjectByID(ctx, projectID)
		if err != nil {
			return nil, false, s.failSync(ctx, result, sync, actor, "Failed to load existing project", fmt.Errorf("failed to get project %s: %w", projectID, err))
		}
		if !found {
			slog.WarnContext(ctx, "Existing project not found; GitOps project binding is broken", "projectId", projectID, "syncId", sync.ID)
			bindingErr := common.Classify(common.ErrGitOpsSyncProjectBindingBroken, fmt.Errorf("GitOps sync project binding broken: sync %s references missing project %s", sync.ID, projectID))
			return nil, false, s.failSync(ctx, result, sync, actor, "GitOps project binding broken", bindingErr)
		}
		_, changed, err := s.projectService.ApplyGitSyncProjectFiles(ctx, project.ID, source.composeContent, source.envContent, source.overrideContent, source.overrideFileName, sync, actor)
		if err != nil {
			return nil, false, s.failSync(ctx, result, sync, actor, "Failed to update project files", err)
		}
		slog.InfoContext(ctx, "Updated project files", "projectName", project.Name, "projectId", project.ID, "changed", changed)
		return project, changed, nil
	}

	// The non-suffixing create: a name collision means the binding is broken, never a "-N" duplicate.
	project, err := s.projectService.CreateProject(ctx, projectInternal.CreateProjectOptions{
		EnvContent:      source.envContent,
		GitOpsSync:      sync,
		Actor:           actor,
		Name:            sync.ProjectName,
		ComposeContent:  source.composeContent,
		ComposeFileName: kit.Ternary(sync.Mode == types.GitOpsSyncModeBidirectional, filepath.Base(sync.ComposePath), ""),
		ExactName:       true,
	})
	if errors.Is(err, projects.ErrProjectDirExists) || errors.Is(err, common.ErrProjectWorkspaceConflict) {
		err = common.Classify(common.ErrGitOpsSyncProjectBindingBroken, fmt.Errorf("GitOps sync project binding broken: sync %s cannot create project %q: a project or directory with that name "+
			"already exists; refusing to create a duplicate", sync.ID, projects.SanitizeProjectName(sync.ProjectName)))
		return nil, false, s.failSync(ctx, result, sync, actor, "GitOps project binding broken", err)
	}
	if err != nil {
		return nil, false, s.failSync(ctx, result, sync, actor, "Failed to create project", err)
	}
	if _, _, err = s.projectService.ApplyGitSyncProjectFiles(ctx, project.ID, source.composeContent, source.envContent, source.overrideContent, source.overrideFileName, sync, actor); err != nil {
		return nil, false, s.failSync(ctx, result, sync, actor, "Failed to sync project env files", err)
	}
	slog.InfoContext(ctx, "Created project for GitOps sync", "projectName", sync.ProjectName, "projectId", project.ID)
	return project, true, nil
}

func (s *Service) shouldRedeploy(ctx context.Context, sync *projectInternal.GitOpsSync, projectID string) bool {
	switch sync.EffectiveRedeployPolicy() {
	case types.GitOpsRedeployPolicyNever:
		return false
	case types.GitOpsRedeployPolicyAlways:
		return true
	default:
		return s.projectRunning(ctx, projectID)
	}
}

func (s *Service) redeployIfRunningAfterSync(ctx context.Context, sync *projectInternal.GitOpsSync, project *database.Project, actor types.Actor, source *preparedSyncSource) error {
	policy := sync.EffectiveRedeployPolicy()
	if policy == types.GitOpsRedeployPolicyNever {
		if sync.PendingRedeploy {
			s.ClearPendingRedeploy(ctx, sync)
		}
		if sync.PullImageAfterSync {
			return s.pullImagesAfterSync(ctx, project, actor)
		}
		return nil
	}
	running := s.projectRunning(ctx, project.ID)
	switch {
	case running || policy == types.GitOpsRedeployPolicyAlways || sync.PendingRedeploy:
		slog.InfoContext(ctx, "Redeploying project after Git sync", "projectName", project.Name, "projectId", project.ID, "wasRunning", running, "pending", sync.PendingRedeploy)
		redeployErr := s.projectService.RedeployProject(ctx, projectInternal.RedeployRequest{ProjectID: project.ID, Actor: actor, Options: &types.ProjectDeployOptions{Build: true}, Sync: sync})
		sync.Deployment = source.deployment(sync, sync.Deployment)
		if redeployErr == nil || errors.Is(redeployErr, common.ErrSelfRedeployBlocked) {
			if clearErr := s.setPendingRedeploy(ctx, sync.ID, false); clearErr != nil {
				slog.WarnContext(ctx, "Failed to clear pending redeploy after Git sync", "error", clearErr, "syncId", sync.ID)
			} else {
				sync.PendingRedeploy = false
			}
		}
		if redeployErr != nil {
			slog.ErrorContext(ctx, "Failed to redeploy project after Git sync", "error", redeployErr, "projectId", project.ID)
			return common.Classify(common.ErrRedeployAfterSyncFailed, fmt.Errorf("redeploy failed: %w", redeployErr))
		}
	case sync.PullImageAfterSync:
		return s.pullImagesAfterSync(ctx, project, actor)
	}
	return nil
}

func (s *Service) pullImagesAfterSync(ctx context.Context, project *database.Project, actor types.Actor) error {
	slog.InfoContext(ctx, "Pulling project images after Git sync (no redeploy)", "projectName", project.Name, "projectId", project.ID)
	if pullErr := s.projectService.PullProjectImages(ctx, project.ID, io.Discard, actor, nil); pullErr != nil {
		slog.ErrorContext(ctx, "failed to pull project images after Git sync", "error", pullErr, "projectId", project.ID)
		return common.Classify(common.ErrRedeployAfterSyncFailed, fmt.Errorf("post-sync image pull failed: %w", pullErr))
	}
	return nil
}

func (s *Service) projectRunning(ctx context.Context, projectID string) bool {
	if projectID == "" {
		return false
	}
	details, err := s.projectService.GetProjectDetails(ctx, projectID, types.ProjectDetailsOptions{})
	return err == nil && (details.Status == string(projectInternal.ProjectStatusRunning) || details.Status == string(projectInternal.ProjectStatusPartiallyRunning))
}

func (s *Service) setPendingRedeploy(ctx context.Context, id string, pending bool) error {
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	return s.db.SetGitOpsPendingRedeploy(writeCtx, database.SetGitOpsPendingRedeployParams{ //exhaustruct:enforce
		PendingRedeploy: pending,
		UpdatedAt:       new(time.Now().UTC()),
		ID:              id,
	})
}

// Hash only the delivered payload; local overrides, reserved env files and bind mounts are not Git-owned.
func (s *Service) managedHashes(ctx context.Context, project *database.Project, source *preparedSyncSource, files []projects.SyncFile, previous map[string]string) map[string]string {
	hashes := make(map[string]string, len(files))
	if len(files) == 0 && project != nil {
		compose, err := s.projectService.ResolveProjectComposeFile(ctx, project)
		if err != nil {
			return nil
		}
		hashes[filepath.Base(compose)] = kit.SHA256Hex([]byte(source.composeContent))
		if source.overrideFileName != "" {
			hashes[source.overrideFileName] = kit.SHA256Hex([]byte(kit.FromPtr(source.overrideContent)))
		}
	}
	// A previously managed file may now be a directory containing delivered files.
	if len(files) > 0 {
		for name := range previous {
			hashes[name] = ""
		}
	}
	for _, file := range files {
		if slices.Contains(projects.ReservedRootEnvFiles, file.RelativePath) {
			continue
		}
		for dir := path.Dir(file.RelativePath); dir != "." && dir != "/"; dir = path.Dir(dir) {
			delete(hashes, dir)
		}
		hashes[file.RelativePath] = kit.SHA256Hex(file.Content)
	}
	if project == nil {
		// Swarm persists canonical filenames even when the repository uses other names.
		hashes[projects.DefaultComposeFileName] = kit.SHA256Hex([]byte(source.composeContent))
		if content := kit.FromPtr(source.overrideContent); content != "" {
			hashes[projects.DefaultComposeOverrideFileName] = kit.SHA256Hex([]byte(content))
			if source.overrideFileName != "" {
				hashes[source.overrideFileName] = hashes[projects.DefaultComposeOverrideFileName]
			}
		}
	}
	// The reverse: a previously managed directory may now be a delivered file.
	for name, hash := range hashes {
		for dir := path.Dir(name); hash == "" && dir != "." && dir != "/"; dir = path.Dir(dir) {
			if hashes[dir] != "" {
				delete(hashes, name)
				break
			}
		}
	}
	return hashes
}

func (s *Service) updateSyncStatus(ctx context.Context, sync *projectInternal.GitOpsSync, status, errorMsg, commitHash string, syncedFiles []string, hashes map[string]string) {
	services, err := json.Marshal(sync.DeployedServices)
	if err != nil {
		slog.ErrorContext(ctx, "Failed to encode deployed services", "error", err, "syncId", sync.ID)
		return
	}
	delivered := syncedFiles != nil && status == "success"
	now := time.Now().UTC()
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if err = s.db.RecordGitOpsSync(writeCtx, database.RecordGitOpsSyncParams{ //exhaustruct:enforce
		LastSyncAt:          &now,
		LastSyncStatus:      &status,
		LastSyncError:       kit.NonZeroPtr(errorMsg),
		LastSyncCommit:      kit.NonZeroPtr(commitHash),
		SetSyncedFiles:      syncedFiles != nil,
		SyncedFiles:         projectInternal.EncodeSyncedFiles(syncedFiles),
		SetManagedHashes:    delivered,
		ManagedHashes:       hashes,
		SetDeployedServices: delivered && sync.TargetType == "swarm_stack",
		DeployedServices:    kit.Ternary(sync.DeployedServices != nil, new(string(services)), nil),
		UpdatedAt:           &now,
		ID:                  sync.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "Failed to update sync status", "error", err, "syncId", sync.ID)
	}
}

func (s *Service) failSync(ctx context.Context, result *types.GitOpsSyncResult, sync *projectInternal.GitOpsSync, actor types.Actor, message string, err error) error {
	errMsg := err.Error()
	result.Message = message
	result.Error = &errMsg
	s.updateSyncStatus(ctx, sync, "failed", errMsg, "", nil, nil)
	s.logError(ctx, sync, actor, errMsg)
	if errors.Is(err, common.ErrGitOpsSyncProjectBindingBroken) {
		if disableErr := s.db.DisableGitOpsAutoSync(context.WithoutCancel(ctx), database.DisableGitOpsAutoSyncParams{ //exhaustruct:enforce
			UpdatedAt: new(time.Now().UTC()),
			ID:        sync.ID,
		}); disableErr != nil {
			slog.ErrorContext(ctx, "Failed to disable GitOps auto-sync after broken project binding", "syncId", sync.ID, "error", disableErr)
		}
		sync.AutoSync = false
		s.unregisterJob(ctx, sync.ID)
	}
	return err
}

func (s *Service) syncProjectDirectory(
	ctx context.Context,
	sync *projectInternal.GitOpsSync,
	syncFiles []projects.SyncFile,
	pull *PullRequest,
	actor types.Actor,
) (*database.Project, []string, bool, bool, error) {
	projectsDir, err := s.projectService.GetProjectsDirectory(ctx)
	if err != nil {
		return nil, nil, false, false, fmt.Errorf("failed to get projects directory: %w", err)
	}
	stageLogical, err := acfs.Root{Path: projectsDir}.MkdirTemp(ctx, "/", ".gitops-sync-stage-*")
	if err != nil {
		// acfs reports the path relative to the projects directory, so a bare error reads like a write to the filesystem root.
		if errors.Is(err, os.ErrPermission) {
			return nil, nil, false, false, fmt.Errorf(
				"failed to create staging directory: projects directory %s is not writable by the runtime user (uid %d, gid %d); fix its ownership or set PUID/PGID to a user that can write to it: %w",
				projectsDir, os.Geteuid(), os.Getegid(), err,
			)
		}
		return nil, nil, false, false, fmt.Errorf("failed to create staging directory in projects directory %s: %w", projectsDir, err)
	}
	stage := &stagedDirectorySync{
		stagePath:       filepath.Join(projectsDir, filepath.FromSlash(strings.TrimPrefix(stageLogical, "/"))),
		stageLogical:    stageLogical,
		composeFileName: filepath.Base(sync.ComposePath),
		// Older syncs may still track .env, which cleanup would delete from the stage before the env merge reads it.
		oldSyncedFiles: slices.DeleteFunc(
			kit.Ternary(pull != nil, kit.FromPtr(pull).Removed, sync.SyncedFileList()),
			func(path string) bool { return slices.Contains(projects.ReservedRootEnvFiles, path) },
		),
		expected:        kit.FromPtr(pull).Expected,
		gitEnvContent:   kit.FromPtr(pull).Env,
		contentsChanged: pull == nil || len(pull.Files) > 0 || len(pull.Removed) > 0,
		partial:         pull != nil,
	}
	// The stage must go even after ctx was cancelled: acfs refuses work on a cancelled context.
	defer func() {
		if stage.stagePath != "" {
			_ = acfs.Root{Path: projectsDir}.RemoveAll(context.WithoutCancel(ctx), stageLogical)
		}
	}()

	// Reserved root env files are Arcane's bookkeeping and only come from the env merge, which takes a committed .env as its git source.
	for _, file := range syncFiles {
		switch {
		case !slices.Contains(projects.ReservedRootEnvFiles, file.RelativePath):
			stage.syncFiles = append(stage.syncFiles, file)
			stage.syncedFiles = append(stage.syncedFiles, file.RelativePath)
		case file.RelativePath == projects.EffectiveEnvFileName:
			stage.gitEnvContent = new(string(file.Content))
		default:
			slog.WarnContext(ctx, "dropping reserved Arcane env file from git payload; will be re-derived from override merge", "path", file.RelativePath)
		}
	}
	if sync.EnvContent != nil && strings.TrimSpace(sync.ComposeOverridePath) == "" {
		merged, mergeErr := projects.BuildEffectiveEnvContent(kit.FromPtr(stage.gitEnvContent), *sync.EnvContent, nil)
		if mergeErr != nil {
			return nil, nil, false, false, fmt.Errorf("failed to merge sync environment variables: %w", mergeErr)
		}
		stage.gitEnvContent = &merged
	}

	if stage.project, err = s.DirectoryProject(ctx, sync); err != nil {
		return nil, nil, false, false, err
	}
	if stage.project != nil {
		project, unlock, lockErr := s.projectService.LockMutableProjectWorkspace(ctx, "sync git project directory", stage.project.ID)
		if lockErr != nil {
			return nil, nil, false, false, lockErr
		}
		defer unlock()
		stage.project = project
		if prepareErr := prepareStageFromProject(ctx, projectsDir, stage); prepareErr != nil {
			return nil, nil, false, false, prepareErr
		}
	} else if seedErr := s.seedStageEnvFromCandidateDir(ctx, sync, projectsDir, stage.stagePath); seedErr != nil {
		return nil, nil, false, false, seedErr
	}

	preEnvContent, postEnvContent, err := s.applyDirectorySync(ctx, stage.stagePath, stage)
	if err != nil {
		return nil, nil, false, false, err
	}
	if stage.project != nil && projects.EnvContentChanged(preEnvContent, postEnvContent) {
		stage.contentsChanged = true
	}
	if stage.serviceCount, err = s.projectService.ValidateComposeDirectory(ctx, sync.ProjectName, stage.stagePath, stage.composeFileName); err != nil {
		return nil, nil, false, false, fmt.Errorf("invalid compose file: %w", err)
	}

	if stage.project == nil {
		if recordErr := projectInternal.RecordAppliedSyncEnv(ctx, s.db.Queries, sync); recordErr != nil {
			return nil, nil, false, false, recordErr
		}
		project, createErr := s.createDirectorySyncProject(ctx, sync, stage, actor)
		if createErr != nil {
			return nil, nil, false, false, createErr
		}
		return project, stage.syncedFiles, true, true, nil
	}
	project, err := s.updateDirectorySyncProject(ctx, sync, stage)
	if err != nil {
		return nil, nil, false, false, err
	}
	return project, stage.syncedFiles, false, stage.contentsChanged, nil
}

func prepareStageFromProject(ctx context.Context, projectsDir string, stage *stagedDirectorySync) error {
	var staleFiles []string
	if !stage.partial {
		stale, staleErr := projects.StaleComposeFiles(ctx, stage.project.Path, stage.composeFileName, stage.syncedFiles)
		if staleErr != nil {
			return fmt.Errorf("failed to detect stale compose files: %w", staleErr)
		}
		staleFiles = stale
	}
	stage.backupScope.Paths = slices.Concat(stage.syncedFiles, stage.oldSyncedFiles, staleFiles,
		[]string{projects.EffectiveEnvFileName, projects.GitSourceEnvFileName, projects.OverrideEnvFileName})
	if linkErr := linkProjectIntoStage(ctx, stage.project.Path, stage.stagePath, stage.backupScope.Paths); linkErr != nil {
		return fmt.Errorf("failed to stage current project files: %w", linkErr)
	}
	if _, seedErr := seedStageEnvFromDir(ctx, stage.project.Path, projectsDir, stage.stagePath); seedErr != nil {
		return seedErr
	}
	if stage.partial {
		return nil
	}
	changed, err := projects.DirectorySyncContentsChanged(ctx, stage.project.Path, stage.syncFiles, stage.oldSyncedFiles, stage.composeFileName)
	if err != nil {
		return fmt.Errorf("failed to compare staged directory changes: %w", err)
	}
	stage.contentsChanged = changed
	return nil
}

func (s *Service) seedStageEnvFromCandidateDir(ctx context.Context, sync *projectInternal.GitOpsSync, projectsDir, stagePath string) error {
	candidatePath := filepath.Join(projectsDir, projects.SanitizeProjectName(sync.ProjectName))
	entry, err := (acfs.Host{}).Stat(ctx, candidatePath, acfs.StatOptions{FollowFinal: true})
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect pre-existing project directory %s: %w", candidatePath, err)
	}
	if !entry.IsDirectory {
		return nil
	}
	state, err := seedStageEnvFromDir(ctx, candidatePath, projectsDir, stagePath)
	if err != nil || state.HasEffective || (!state.HasGitSource && !state.HasOverride) {
		return err
	}
	// Only .env.git and/or project.env exist, so derive .env from them.
	merged, err := projects.BuildEffectiveEnvContent(state.GitContent, state.OverrideContent, nil)
	if err != nil {
		return fmt.Errorf("build effective env from pre-existing project: %w", err)
	}
	if writeErr := projects.WriteProjectFile(ctx, projectsDir, stagePath, projects.EffectiveEnvFileName, merged); writeErr != nil {
		return fmt.Errorf("seed stage .env: %w", writeErr)
	}
	return nil
}

func (s *Service) DirectoryProject(ctx context.Context, sync *projectInternal.GitOpsSync) (*database.Project, error) {
	projectID := kit.FromPtr(sync.ProjectID)
	if projectID != "" {
		project, found, err := s.projectService.FindProjectByID(ctx, projectID)
		if err != nil {
			return nil, fmt.Errorf("failed to get project %s: %w", projectID, err)
		}
		if found {
			if rootErr := s.projectService.EnsureProjectPathUnderRoot(ctx, project); rootErr != nil {
				return nil, rootErr
			}
			return project, s.projectService.EnsureGitOpsProjectLinked(ctx, sync, project)
		}
		slog.WarnContext(ctx, "Existing project not found, attempting recovery", "projectId", projectID, "syncId", sync.ID)
	}

	project, err := s.recoverProject(ctx, sync)
	if projectID != "" && project == nil {
		cause := cmp.Or(err, errors.New("no unique recovery candidate was found"))
		return nil, common.Classify(common.ErrGitOpsSyncProjectBindingBroken, fmt.Errorf("GitOps sync project binding broken: sync %s references missing project %s: %w", sync.ID, projectID, cause))
	}
	return project, err
}

func (s *Service) recoverProject(ctx context.Context, sync *projectInternal.GitOpsSync) (*database.Project, error) {
	managed, err := s.db.ListGitOpsManagedProjects(ctx, &sync.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to list GitOps-managed projects for sync %s: %w", sync.ID, err)
	}
	var recovered []database.Project
	for i := range managed {
		if rootErr := s.projectService.EnsureProjectPathUnderRoot(ctx, &managed[i]); rootErr != nil {
			return nil, rootErr
		}
		if _, composeErr := s.projectService.ResolveProjectComposeFile(ctx, &managed[i]); composeErr == nil {
			recovered = append(recovered, managed[i])
		} else if !errors.Is(composeErr, common.ErrProjectComposeFileNotFound) {
			return nil, composeErr
		}
	}
	switch len(recovered) {
	case 0:
	case 1:
		return &recovered[0], s.projectService.EnsureGitOpsProjectLinked(ctx, sync, &recovered[0])
	default:
		return nil, fmt.Errorf("multiple GitOps-managed projects match sync %s; refusing automatic relink", sync.ID)
	}
	// The repository names a discovered stack, so a directory that matches may be someone else's project.
	if sync.ParentSyncID != nil {
		return nil, nil
	}

	projectsDir, err := s.projectService.GetProjectsDirectory(ctx)
	if err != nil {
		return nil, err
	}
	entries, err := acfs.Root{Path: projectsDir}.List(ctx, "/")
	if err != nil {
		return nil, fmt.Errorf("failed to list projects directory %s: %w", projectsDir, err)
	}
	composeFileName := strings.TrimSpace(filepath.Base(sync.ComposePath))
	if composeFileName == "" || composeFileName == "." {
		return nil, nil
	}

	prefix := projects.SanitizeProjectName(sync.ProjectName)
	var matches []string
	for _, entry := range entries {
		// acfs reports a symlink as a non-directory, so adoption never follows one; Arcane's own scratch dirs never qualify.
		if !entry.IsDirectory || projects.IsInternalScratchDirName(entry.Name) || (prefix != "" && entry.Name != prefix && !strings.HasPrefix(entry.Name, prefix+"-")) {
			continue
		}
		candidatePath := filepath.Join(projectsDir, entry.Name)
		composeEntry, statErr := acfs.Root{Path: projectsDir}.Stat(ctx, path.Join(entry.Path, composeFileName), acfs.StatOptions{FollowFinal: true})
		switch {
		case statErr == nil && !composeEntry.IsDirectory:
			matches = append(matches, candidatePath)
		case statErr != nil && !errors.Is(statErr, fs.ErrNotExist):
			return nil, fmt.Errorf("failed to inspect recovery candidate %s: %w", filepath.Join(candidatePath, composeFileName), statErr)
		}
	}
	switch len(matches) {
	case 0:
		return nil, nil
	case 1:
	default:
		return nil, fmt.Errorf("multiple candidate project directories match sync %s; refusing automatic relink", sync.ID)
	}

	project, err := s.db.GetProjectByPath(ctx, matches[0])
	if err == nil {
		if ensureErr := s.projectService.EnsureProjectPathUnderRoot(ctx, &project); ensureErr != nil {
			return nil, ensureErr
		}
		return &project, s.projectService.EnsureGitOpsProjectLinked(ctx, sync, &project)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("failed to get project by path %s: %w", matches[0], err)
	}

	project = database.Project{
		Name:            sync.ProjectName,
		DirName:         new(filepath.Base(matches[0])),
		Path:            matches[0],
		Status:          projectInternal.ProjectStatusUnknown,
		StatusReason:    new("Project recovered from existing GitOps-managed directory"),
		GitOpsManagedBy: &sync.ID,
	}
	if project.ServiceCount, err = s.projectService.CountServicesFromCompose(ctx, project); err != nil {
		slog.WarnContext(ctx, "Failed to count services while recovering GitOps project", "syncId", sync.ID, "path", matches[0], "error", err)
	}
	if createErr := s.projectService.CreateGitOpsManagedProject(ctx, projectInternal.GitOpsProjectRequest{
		Sync:      sync,
		Project:   &project,
		SkipEvent: true,
	}); createErr != nil {
		return nil, createErr
	}
	return &project, nil
}

func (s *Service) walkAndParseSyncDirectory(ctx context.Context, sync *projectInternal.GitOpsSync, source *preparedSyncSource) ([]projects.SyncFile, error) {
	slog.InfoContext(ctx, "Starting directory walk", "syncId", sync.ID, "composePath", sync.ComposePath)

	composeFileName := filepath.Base(sync.ComposePath)
	selectedOverride := sync.TargetType != "swarm_stack" && strings.TrimSpace(sync.ComposeOverridePath) != ""
	envContent := source.envContent
	var excluded []string
	if selectedOverride {
		var selectionErr error
		envContent, excluded, selectionErr = projects.SelectSyncOverride(envContent, composeFileName, source.overrideFileName)
		if selectionErr != nil {
			return nil, fmt.Errorf("select compose override: %w", selectionErr)
		}
	}
	walkResult, err := s.repoService.WalkDirectory(ctx, source.repoPath, sync.ComposePath, git.DirectoryWalkOptions{
		Exclude:       excluded,
		MaxFiles:      sync.MaxSyncFiles,
		MaxTotalSize:  sync.MaxSyncTotalSize,
		MaxBinarySize: sync.MaxSyncBinarySize,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to walk directory: %w", err)
	}

	slog.InfoContext(ctx, "Directory walk complete",
		"syncId", sync.ID,
		"totalFiles", walkResult.TotalFiles,
		"totalSize", walkResult.TotalSize,
		"skippedBinaries", walkResult.SkippedBinaries)

	// WalkDirectory roots the walk at filepath.Dir(sync.ComposePath), so the
	// compose file is always emitted at the top level as filepath.Base(sync.ComposePath).
	composeFound := false
	usePreparedEnv := selectedOverride && envContent != nil
	syncFiles := make([]projects.SyncFile, 0, len(walkResult.Files))
	for _, f := range walkResult.Files {
		if usePreparedEnv && f.RelativePath == projects.EffectiveEnvFileName {
			continue
		}
		syncFiles = append(syncFiles, projects.SyncFile{
			RelativePath: f.RelativePath,
			Content:      f.Content,
			Executable:   f.Executable,
		})
		if f.RelativePath == composeFileName {
			composeFound = true
		}
	}

	if !composeFound {
		return nil, fmt.Errorf("compose file %s not found in walked directory", composeFileName)
	}

	if selectedOverride {
		content := kit.FromPtr(source.overrideContent)
		if sync.MaxSyncFiles > 0 && walkResult.TotalFiles >= sync.MaxSyncFiles {
			return nil, fmt.Errorf("file count limit exceeded (max %d files)", sync.MaxSyncFiles)
		}
		if sync.MaxSyncTotalSize > 0 && walkResult.TotalSize+int64(len(content)) > sync.MaxSyncTotalSize {
			return nil, fmt.Errorf("total size limit exceeded (max %d bytes)", sync.MaxSyncTotalSize)
		}
		syncFiles = append(syncFiles, projects.SyncFile{RelativePath: source.overrideFileName, Content: []byte(content)})
	}
	if usePreparedEnv {
		syncFiles = append(syncFiles, projects.SyncFile{RelativePath: projects.EffectiveEnvFileName, Content: []byte(*envContent)})
	}
	return syncFiles, nil
}

func (s *Service) applyDirectorySync(ctx context.Context, targetPath string, stage *stagedDirectorySync) (string, string, error) {
	projectRoot, rootErr := s.projectService.ProjectRootDirectory(ctx, targetPath)
	if rootErr != nil {
		return "", "", fmt.Errorf("failed to get projects directory: %w", rootErr)
	}
	if len(stage.oldSyncedFiles) > 0 {
		if err := projects.CleanupRemovedFiles(ctx, projectRoot, targetPath, stage.oldSyncedFiles, stage.syncedFiles); err != nil {
			return "", "", fmt.Errorf("failed to clean removed synced files: %w", err)
		}
	}
	if stage.partial {
		for _, removed := range stage.oldSyncedFiles {
			if slices.Contains(stage.syncedFiles, removed) {
				continue
			}
			if _, statErr := (acfs.Root{Path: targetPath}).Stat(ctx, "/"+removed, acfs.StatOptions{}); statErr == nil {
				return "", "", fmt.Errorf("failed to remove %s from the project", removed)
			}
		}
	}

	if !stage.partial {
		if err := projects.RemoveStaleComposeFiles(ctx, targetPath, stage.composeFileName, stage.syncedFiles); err != nil {
			return "", "", fmt.Errorf("failed to remove stale compose files: %w", err)
		}
	}

	if _, err := projects.WriteSyncedDirectory(ctx, projectRoot, targetPath, stage.syncFiles); err != nil {
		return "", "", fmt.Errorf("failed to write staged sync files: %w", err)
	}

	return s.projectService.ApplyGitSyncEnvToDirectory(ctx, targetPath, projectRoot, stage.gitEnvContent, stage.partial)
}

func (s *Service) createDirectorySyncProject(ctx context.Context, sync *projectInternal.GitOpsSync, stage *stagedDirectorySync, actor types.Actor) (*database.Project, error) {
	projectsDir, err := s.projectService.GetProjectsDirectory(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get projects directory: %w", err)
	}

	basePath := filepath.Join(projectsDir, projects.SanitizeProjectName(sync.ProjectName))
	projectPath, folderName, err := projects.CreateExactDir(ctx, projectsDir, basePath, sync.ProjectName, kitfs.DirPerm)
	if err != nil {
		if errors.Is(err, projects.ErrProjectDirExists) {
			return nil, common.Classify(
				common.ErrGitOpsSyncProjectBindingBroken,
				fmt.Errorf(
					"GitOps sync project binding broken: sync %s cannot create project %q: a directory with that name "+
						"already exists; refusing to create a duplicate",
					sync.ID,
					projects.SanitizeProjectName(
						sync.ProjectName,
					),
				),
			)
		}
		return nil, fmt.Errorf("failed to create project directory: %w", err)
	}

	projectLogical, err := acfs.Root{Path: projectsDir}.LogicalPath(projectPath)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve created project directory: %w", err)
	}
	project := &database.Project{
		Name:         sync.ProjectName,
		DirName:      new(folderName),
		Path:         projectPath,
		Status:       projectInternal.ProjectStatusStopped,
		ServiceCount: stage.serviceCount,
		RunningCount: 0,
	}

	if createGitOpsManagedProjectErr := s.projectService.CreateGitOpsManagedProject(ctx, projectInternal.GitOpsProjectRequest{
		Sync:    sync,
		Project: project,
		Actor:   actor,
		Promote: func(promoteCtx context.Context) error {
			if removeErr := (acfs.Root{Path: projectsDir}).Remove(promoteCtx, projectLogical); removeErr != nil {
				return fmt.Errorf("failed to prepare project directory: %w", removeErr)
			}
			if renameErr := (acfs.Root{Path: projectsDir}).Rename(promoteCtx, stage.stageLogical, projectLogical); renameErr != nil {
				return fmt.Errorf("failed to promote staged project directory: %w", renameErr)
			}
			stage.stagePath = ""

			// Use the host path like updateDirectorySyncProject: acfs.Root.Chmod relies on
			// fd-relative chmod that fails with ENOENT on some kernels and containers.
			if chmodErr := (acfs.Host{}).Chmod(promoteCtx, projectPath, kitfs.DirPerm); chmodErr != nil {
				_ = acfs.Root{Path: projectsDir}.RemoveAll(promoteCtx, projectLogical)
				return fmt.Errorf("failed to set project directory permissions: %w", chmodErr)
			}
			return nil
		},
	}); createGitOpsManagedProjectErr != nil {
		_ = acfs.Root{Path: projectsDir}.Remove(context.WithoutCancel(ctx), projectLogical)
		return nil, createGitOpsManagedProjectErr
	}

	return project, nil
}

func (s *Service) updateDirectorySyncProject(ctx context.Context, sync *projectInternal.GitOpsSync, stage *stagedDirectorySync) (*database.Project, error) {
	project := stage.project
	projectPath := filepath.Clean(project.Path)
	existed := true
	projectRoot, rootErr := s.projectService.ProjectRootDirectory(ctx, projectPath)
	if rootErr != nil {
		return nil, fmt.Errorf("failed to get projects directory: %w", rootErr)
	}
	if stage.partial {
		if verifyErr := verifyPullExpectations(ctx, projectPath, stage.expected); verifyErr != nil {
			return nil, verifyErr
		}
	}

	if entry, err := (acfs.Host{}).Stat(ctx, projectPath, acfs.StatOptions{FollowFinal: true}); err == nil {
		if !entry.IsDirectory {
			return nil, fmt.Errorf("project path is not a directory: %s", projectPath)
		}
	} else if errors.Is(err, os.ErrNotExist) {
		existed = false
		if mkdirAllErr := (acfs.Host{}).MkdirAll(ctx, projectPath, kitfs.DirPerm); mkdirAllErr != nil {
			return nil, fmt.Errorf("failed to recreate project directory: %w", mkdirAllErr)
		}
		if chmodErr := (acfs.Host{}).Chmod(ctx, projectPath, kitfs.DirPerm); chmodErr != nil {
			return nil, fmt.Errorf("failed to set project directory permissions: %w", chmodErr)
		}
	} else {
		return nil, fmt.Errorf("failed to inspect current project directory: %w", err)
	}

	// Rollback must run even after ctx was cancelled: acfs refuses work on a
	// cancelled context.
	cleanupCtx := context.WithoutCancel(ctx)
	var backup *projects.ProjectUpdateBackup
	keepBackup := false
	if existed {
		var removeBackup func()
		var err error
		backup, removeBackup, err = projects.BackupProjectDirectory(ctx, projectRoot, projectPath, ".gitops-backup-*", stage.backupScope)
		if err != nil {
			return nil, fmt.Errorf("failed to back up current project directory: %w", err)
		}
		defer func() {
			if !keepBackup {
				removeBackup()
			}
		}()
	}

	restore := func(cause error) error {
		var restoreErr error
		if existed {
			restoreErr = projects.RestoreProjectDirectoryBackup(cleanupCtx, projectRoot, projectPath, backup)
		} else {
			restoreErr = acfs.Root{Path: filepath.Dir(projectPath)}.RemoveAll(cleanupCtx, "/"+filepath.Base(projectPath))
		}
		if restoreErr == nil {
			return cause
		}
		if backup != nil {
			// Kept so the previous configuration can be recovered by hand.
			keepBackup = true
			slog.ErrorContext(ctx, "Failed to restore project directory after sync promotion failure; backup kept", "projectPath", projectPath, "backupPath", backup.BackupDir, "error", restoreErr)
		}
		return errors.Join(cause, common.Classify(common.ErrProjectRollbackFailed, fmt.Errorf("rollback project directory: %w", restoreErr)))
	}

	if _, _, err := s.applyDirectorySync(ctx, projectPath, stage); err != nil {
		return nil, restore(fmt.Errorf("failed to promote staged project directory: %w", err))
	}

	if err := s.db.InTx(ctx, func(tx *database.Queries) error {
		updated, err := tx.SetGitOpsProjectServices(ctx, database.SetGitOpsProjectServicesParams{ //exhaustruct:enforce
			ServiceCount: stage.serviceCount,
			SyncID:       &sync.ID,
			UpdatedAt:    new(time.Now().UTC()),
			ID:           project.ID,
		})
		if err != nil {
			return fmt.Errorf("failed to update project metadata after directory sync: %w", err)
		}
		if updated == 0 {
			return common.Classify(common.ErrConflict, fmt.Errorf("project %s was deleted or is managed by a different GitOps sync", project.ID))
		}
		if _, err = tx.LockGitOpsSync(ctx, sync.ID); errors.Is(err, sql.ErrNoRows) {
			return common.Classify(common.ErrNotFound, fmt.Errorf("GitOps sync %s was deleted", sync.ID))
		}
		if err != nil {
			return fmt.Errorf("failed to lock GitOps sync %s: %w", sync.ID, err)
		}
		return projectInternal.RecordAppliedSyncEnv(ctx, tx, sync)
	}); err != nil {
		return nil, restore(err)
	}

	return project, nil
}

func verifyPullExpectations(ctx context.Context, projectPath string, expected map[string]string) error {
	var changed []string
	root := acfs.Root{Path: projectPath}
	visit := func(child acfs.Entry) error {
		if _, planned := expected[strings.TrimPrefix(child.Path, "/")]; !child.IsDirectory && !planned {
			changed = append(changed, strings.TrimPrefix(child.Path, "/"))
		}
		return nil
	}
	for file, hash := range expected {
		content, err := root.ReadFile(ctx, "/"+file)
		switch {
		case errors.Is(err, acfs.ErrIsDirectory):
			if _, walkErr := root.Walk(ctx, "/"+file, acfs.WalkOptions{}, visit); walkErr != nil {
				return fmt.Errorf("failed to inspect %s before pulling: %w", file, walkErr)
			}
		case errors.Is(err, syscall.ENOTDIR):
			if !plannedAncestor(expected, file) {
				changed = append(changed, file)
			}
		case err != nil && !errors.Is(err, fs.ErrNotExist):
			return fmt.Errorf("failed to re-read %s before pulling: %w", file, err)
		}
		if kit.Ternary(err == nil, kit.SHA256Hex(content), "") != hash {
			changed = append(changed, file)
		}
	}
	if len(changed) > 0 {
		slices.Sort(changed)
		changed = slices.Compact(changed)
		return common.Classify(common.ErrConflict, fmt.Errorf("project files changed while repository changes were being pulled: %s", strings.Join(changed, ", ")))
	}
	return nil
}

func plannedAncestor(expected map[string]string, file string) bool {
	segments := strings.Split(file, "/")
	for depth := 1; depth < len(segments); depth++ {
		if _, planned := expected[strings.Join(segments[:depth], "/")]; planned {
			return true
		}
	}
	return false
}

func seedStageEnvFromDir(ctx context.Context, sourceDir, projectsDir, stagePath string) (projects.ProjectEnvState, error) {
	state, err := projects.ReadProjectEnvState(ctx, sourceDir)
	if err != nil {
		return state, fmt.Errorf("read env files from %s: %w", sourceDir, err)
	}
	if state.HasGitSource {
		if writeProjectFileErr := projects.WriteProjectFile(ctx, projectsDir, stagePath, projects.GitSourceEnvFileName, state.GitContent); writeProjectFileErr != nil {
			return state, fmt.Errorf("seed stage .env.git: %w", writeProjectFileErr)
		}
	}
	if state.HasOverride {
		if writeOverrideEnvErr := projects.WriteProjectFile(ctx, projectsDir, stagePath, projects.OverrideEnvFileName, state.OverrideContent); writeOverrideEnvErr != nil {
			return state, fmt.Errorf("seed stage project.env: %w", writeOverrideEnvErr)
		}
	}
	if state.HasEffective {
		if writeEffectiveEnvErr := projects.WriteProjectFile(ctx, projectsDir, stagePath, projects.EffectiveEnvFileName, state.DirectContent); writeEffectiveEnvErr != nil {
			return state, fmt.Errorf("seed stage .env: %w", writeEffectiveEnvErr)
		}
	}
	return state, nil
}

func linkProjectIntoStage(ctx context.Context, livePath, stagePath string, scopePaths []string) error {
	scope := make(map[string]struct{}, len(scopePaths))
	ancestors := make(map[string]struct{})
	for _, scopePath := range scopePaths {
		cleaned := path.Clean(filepath.ToSlash(scopePath))
		scope[cleaned] = struct{}{}
		for dir := path.Dir(cleaned); dir != "." && dir != "/"; dir = path.Dir(dir) {
			ancestors[dir] = struct{}{}
		}
	}

	var link func(rel string) error
	link = func(rel string) error {
		entries, err := (acfs.Host{}).List(ctx, filepath.Join(livePath, filepath.FromSlash(rel)))
		if err != nil {
			return kit.Ternary(rel == "" && errors.Is(err, fs.ErrNotExist), nil, err)
		}
		for _, entry := range entries {
			entryRel := path.Join(rel, entry.Name)
			if _, touched := scope[entryRel]; touched {
				continue
			}
			stageEntry := filepath.Join(stagePath, filepath.FromSlash(entryRel))
			if _, isAncestor := ancestors[entryRel]; isAncestor && entry.IsDirectory {
				if mkdirErr := (acfs.Host{}).Mkdir(ctx, stageEntry, kitfs.DirPerm); mkdirErr != nil {
					return mkdirErr
				}
				if linkErr := link(entryRel); linkErr != nil {
					return linkErr
				}
				continue
			}
			if symlinkErr := (acfs.Host{}).Symlink(ctx, filepath.Join(livePath, filepath.FromSlash(entryRel)), stageEntry); symlinkErr != nil {
				return symlinkErr
			}
		}
		return nil
	}
	return link("")
}
