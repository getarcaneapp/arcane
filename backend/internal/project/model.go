package project

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"time"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/types/v3"
)

type (
	GitOpsDeployment struct {
		Name     string
		Services map[string]GitOpsService
		Disabled []string
	}

	GitOpsService struct {
		Image    string
		Mode     string `json:",omitempty"`
		Replicas int
		Job      bool
	}

	GitOpsSync struct {
		Deployment       *types.NotificationDispatchDeployment
		Drift            *types.GitOpsDrift
		DeployedServices *GitOpsDeployment
		Repository       *database.GitRepository
		Project          *database.Project
		ClonePath        string // checkout shared by a discovery run; read instead of cloning and never discarded
		database.GitOpsSync

		Attempt          int // scheduler attempt of this run, 0 outside the scheduler
		ChangedFilesOnly bool
	}
)

const (
	ProjectStatusRunning          = types.ProjectStatusRunning
	ProjectStatusStopped          = types.ProjectStatusStopped
	ProjectStatusPartiallyRunning = types.ProjectStatusPartiallyRunning
	ProjectStatusUnknown          = types.ProjectStatusUnknown
	ProjectStatusDeploying        = types.ProjectStatusDeploying
	ProjectStatusStopping         = types.ProjectStatusStopping
	ProjectStatusRestarting       = types.ProjectStatusRestarting
)

var GitOpsPushModes = []string{types.GitOpsSyncModeBackup, types.GitOpsSyncModeBidirectional}

func (s GitOpsSync) EffectiveRedeployPolicy() string {
	switch s.RedeployPolicy {
	case types.GitOpsRedeployPolicyAlways, types.GitOpsRedeployPolicyNever, types.GitOpsRedeployPolicyRunning:
		return s.RedeployPolicy
	}
	if s.RedeployAfterSync {
		return types.GitOpsRedeployPolicyAlways
	}
	return types.GitOpsRedeployPolicyRunning
}

func (s GitOpsSync) BackupState() string {
	if !slices.Contains(GitOpsPushModes, s.Mode) {
		return ""
	}
	status := kit.FromPtr(s.LastSyncStatus)
	switch {
	case status == "running":
		return types.GitOpsBackupStateBackingUp
	case s.BackupConflict:
		return types.GitOpsBackupStateNeedsAttention
	case status == "failed":
		return types.GitOpsBackupStateFailed
	case !s.AutoSync && !s.BackupOnSave:
		return types.GitOpsBackupStatePaused
	case s.BackupPending:
		return types.GitOpsBackupStatePending
	case s.LastBackupAt != nil:
		return types.GitOpsBackupStateBackedUp
	default:
		return types.GitOpsBackupStateNever
	}
}

func LoadGitOpsSync(row database.GitOpsSync) (*GitOpsSync, error) {
	sync := GitOpsSync{GitOpsSync: row}
	if err := errors.Join(
		database.JSONScan(&sync.Drift, kit.FromPtr(row.Drift)),
		database.JSONScan(&sync.DeployedServices, kit.FromPtr(row.DeployedServices)),
	); err != nil {
		return nil, fmt.Errorf("failed to read stored state of GitOps sync %s: %w", row.ID, err)
	}
	return &sync, nil
}

func (s GitOpsSync) SyncedFileList() []string {
	if kit.FromPtr(s.SyncedFiles) == "" {
		return nil
	}
	var files []string
	if err := json.Unmarshal([]byte(*s.SyncedFiles), &files); err != nil {
		return nil
	}
	return files
}

func (s GitOpsSync) BackupSnapshot() map[string]string {
	if kit.FromPtr(s.LastBackupSnapshot) == "" {
		return nil
	}
	var hashes map[string]string
	if err := json.Unmarshal([]byte(*s.LastBackupSnapshot), &hashes); err != nil {
		return nil
	}
	return hashes
}

func EncodeSyncedFiles(files []string) *string {
	if len(files) == 0 {
		return nil
	}
	data, err := json.Marshal(files)
	if err != nil {
		return nil
	}
	return new(string(data))
}

func LockProjectForSync(ctx context.Context, tx *database.Queries, projectID string) (*database.Project, error) {
	project, err := tx.GetProjectForUpdate(ctx, projectID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, common.ErrProjectNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get project %s: %w", projectID, err)
	}
	return &project, nil
}

func RecordAppliedSyncEnv(ctx context.Context, tx *database.Queries, gitOpsSync *GitOpsSync) error {
	if gitOpsSync == nil || gitOpsSync.EnvContent == nil {
		return nil
	}
	recorded, err := tx.SetAppliedGitOpsSyncEnv(ctx, database.SetAppliedGitOpsSyncEnvParams{ //exhaustruct:enforce
		UpdatedAt:  new(time.Now().UTC()),
		ID:         gitOpsSync.ID,
		EnvContent: gitOpsSync.EnvContent,
	})
	if err != nil {
		return fmt.Errorf("failed to record applied sync variables: %w", err)
	}
	if recorded == 0 {
		return common.Classify(common.ErrConflict, errors.New("the sync variables changed while the sync was running; sync again"))
	}
	return nil
}
