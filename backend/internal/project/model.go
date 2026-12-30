package project

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	gitrepoInternal "getarcane.dev/arcane/v3/internal/gitrepo"
	"getarcane.dev/types/v3"
)

type (
	ProjectRevision struct {
		database.BaseModel
		ProjectID   string
		Content     string `json:"-"`
		ContentHash string
		CreatedBy   string
		Source      string
	}

	ProjectStatus string

	Project struct {
		database.BaseModel

		DirName            *string    `json:"dir_name"`
		StatusReason       *string    `json:"status_reason"`
		GitOpsManagedBy    *string    `json:"gitops_managed_by,omitempty" gorm:"column:gitops_managed_by"`
		ComposeProjectName *string    `json:"compose_project_name,omitempty" gorm:"column:compose_project_name"`
		BuildImageRefsJSON *string    `json:"-" gorm:"column:build_image_refs_json"`
		ArchivedAt         *time.Time `json:"archived_at,omitempty" gorm:"column:archived_at"`

		Name          string        `json:"name" sortable:"true" gorm:"index:idx_projects_name"`
		Path          string        `json:"path" sortable:"true" gorm:"uniqueIndex"`
		Status        ProjectStatus `json:"status" sortable:"true"`
		ImageRefsJSON string        `json:"image_refs_json,omitempty" gorm:"column:image_refs_json"`
		ServiceCount  int           `json:"service_count" sortable:"true"`
		RunningCount  int           `json:"running_count" sortable:"true"`
		IsArchived    bool          `json:"is_archived" gorm:"column:is_archived;default:false;index"`
	}

	ProjectTag struct {
		ProjectID string `json:"projectId" gorm:"column:project_id;primaryKey"`
		Name      string `json:"name" gorm:"column:name;primaryKey"`
		Source    string `json:"source" gorm:"column:source;primaryKey"`
		Color     string `json:"color" gorm:"column:color;not null;default:gray"`
	}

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
		Deployment       *types.NotificationDispatchDeployment `json:"-" gorm:"-"`
		ManagedHashes    map[string]string                     `json:"-" gorm:"serializer:json;type:text"`
		DeployedServices *GitOpsDeployment                     `json:"-" gorm:"serializer:json;type:text"`
		Drift            *types.GitOpsDrift                    `json:"drift,omitempty" gorm:"serializer:json;type:text"`
		database.BaseModel

		Environment    *environmentInternal.Environment `json:"environment,omitempty" gorm:"foreignKey:EnvironmentID"`
		Repository     *gitrepoInternal.GitRepository   `json:"repository,omitempty" gorm:"foreignKey:RepositoryID"`
		ProjectID      *string                          `json:"projectId,omitempty" sortable:"true"`
		Project        *Project                         `json:"project,omitempty" gorm:"foreignKey:ProjectID"`
		ParentSyncID   *string                          `json:"parentSyncId,omitempty" gorm:"column:parent_sync_id;index:idx_gitops_syncs_parent_sync_id"`
		SyncedFiles    *string                          `json:"syncedFiles,omitempty" gorm:"column:synced_files"` // JSON array of synced file paths
		LastSyncAt     *time.Time                       `json:"lastSyncAt,omitempty" sortable:"true"`
		LastSyncStatus *string                          `json:"lastSyncStatus,omitempty" search:"status,success,failed,pending,error"`
		LastSyncError  *string                          `json:"lastSyncError,omitempty"`
		LastSyncCommit *string                          `json:"lastSyncCommit,omitempty" search:"commit,hash,sha,revision"`

		PreDeployScriptPath    *string    `json:"preDeployScriptPath,omitempty" gorm:"column:pre_deploy_script_path" search:"lifecycle,hook,pre-deploy,script,path"`
		PreDeployRunnerImage   *string    `json:"preDeployRunnerImage,omitempty" gorm:"column:pre_deploy_runner_image"`
		PreDeployEnv           *string    `json:"preDeployEnv,omitempty" gorm:"column:pre_deploy_env"`                  // KEY=VALUE lines, one per line; same format as .env files
		PreDeployExtraMounts   *string    `json:"preDeployExtraMounts,omitempty" gorm:"column:pre_deploy_extra_mounts"` // docker -v style "src:tgt[:ro|:rw]" entries, one per line
		EnvContent             *string    `json:"envContent,omitempty" gorm:"column:env_content"`
		AppliedEnvContent      *string    `json:"-" gorm:"column:applied_env_content"`
		PreDeployLastRunAt     *time.Time `json:"preDeployLastRunAt,omitempty" gorm:"column:pre_deploy_last_run_at" sortable:"true"`
		PreDeployLastRunStatus *string    `json:"preDeployLastRunStatus,omitempty" gorm:"column:pre_deploy_last_run_status" sortable:"true"` // "success" | "failed" | "timeout"
		PreDeployLastRunOutput *string    `json:"preDeployLastRunOutput,omitempty" gorm:"column:pre_deploy_last_run_output"`                 // truncated stdout+stderr
		BackupPendingSince     *time.Time `json:"backupPendingSince,omitempty" gorm:"column:backup_pending_since"`
		BackupFailureReason    *string    `json:"backupFailureReason,omitempty" gorm:"column:backup_failure_reason"`
		LastBackupAt           *time.Time `json:"lastBackupAt,omitempty" gorm:"column:last_backup_at" sortable:"true"`
		LastBackupSnapshot     *string    `json:"-" gorm:"column:last_backup_snapshot"`
		Name                   string     `json:"name" sortable:"true" search:"sync,gitops,automation,deploy,deployment,continuous"`
		EnvironmentID          string     `json:"environmentId" sortable:"true"`
		RepositoryID           string     `json:"repositoryId" sortable:"true"`
		Branch                 string     `json:"branch" sortable:"true" search:"branch,main,master,develop,feature,release"`
		ComposePath            string     `json:"composePath" sortable:"true" search:"compose,docker-compose,path,file,yaml,yml"`
		ComposeOverridePath    string     `json:"composeOverridePath" gorm:"column:compose_override_path;not null;default:''"`
		TargetType             string     `json:"targetType" gorm:"column:target_type;default:'project'"` // "project" or "swarm_stack"
		ProjectName            string     `json:"projectName" sortable:"true" search:"project,name,stack,application,service"`
		// Docker network mode for the runner: "none" denies access; "bridge", "host", or a named network enables it.
		PreDeployNetworkMode string `json:"preDeployNetworkMode" gorm:"column:pre_deploy_network_mode;default:'none'"`

		// Sync mode: "deploy" applies a single compose stack, "backup" pushes project files,
		// "bidirectional" does both, and "discover" scans a repository and manages child deploy syncs.
		Mode                string               `json:"mode" gorm:"column:mode;default:'deploy'" sortable:"true" search:"mode,backup,deploy,discover,direction"`
		BackupDirectory     string               `json:"backupDirectory" gorm:"column:backup_directory" sortable:"true" search:"backup,directory,destination,folder"`
		ClonePath           string               `json:"-" gorm:"-"` // checkout shared by a discovery run; read instead of cloning and never discarded
		DiscoverPath        string               `json:"discoverPath" gorm:"column:discover_path;not null;default:''" sortable:"true" search:"discover,directory,path,folder"`
		CommitMessage       string               `json:"commitMessage" gorm:"column:commit_message;not null;default:''"`
		RedeployPolicy      string               `json:"redeployPolicy" gorm:"column:redeploy_policy;not null;default:'running'"`
		BackupPaths         database.StringSlice `json:"backupPaths" gorm:"column:backup_paths;type:text"`
		DiscoverInclude     database.StringSlice `json:"discoverInclude" gorm:"column:discover_include;type:text"`
		DiscoverExclude     database.StringSlice `json:"discoverExclude" gorm:"column:discover_exclude;type:text"`
		SyncInterval        int                  `json:"syncInterval" sortable:"true" search:"interval,frequency,schedule,cron,minutes"` // in minutes
		MaxSyncFiles        int                  `json:"maxSyncFiles" gorm:"column:max_sync_files"`                                      // 0 = unlimited; env var overrides take precedence
		MaxSyncTotalSize    int64                `json:"maxSyncTotalSize" gorm:"column:max_sync_total_size"`                             // bytes; 0 = unlimited; env var overrides take precedence
		MaxSyncBinarySize   int64                `json:"maxSyncBinarySize" gorm:"column:max_sync_binary_size"`                           // bytes; 0 = unlimited; env var overrides take precedence
		PreDeployTimeoutSec int                  `json:"preDeployTimeoutSec" gorm:"column:pre_deploy_timeout_sec;default:60"`
		Attempt             int                  `json:"-" gorm:"-"` // scheduler attempt of this run, 0 outside the scheduler
		ChangedFilesOnly    bool                 `json:"-" gorm:"-"`
		AutoSync            bool                 `json:"autoSync" sortable:"true" search:"auto,automatic,sync,continuous,scheduled"`
		SyncDirectory       bool                 `json:"syncDirectory" gorm:"column:sync_directory"`
		PullImageAfterSync  bool                 `json:"pullImageAfterSync" gorm:"column:pull_image_after_sync;default:false"`
		RedeployAfterSync   bool                 `json:"redeployAfterSync" gorm:"column:redeploy_after_sync;default:false"`
		PendingRedeploy     bool                 `json:"-" gorm:"column:pending_redeploy;not null;default:false"`
		DiscoverPrune       bool                 `json:"discoverPrune" gorm:"column:discover_prune;not null;default:false"`

		BackupOnSave   bool `json:"backupOnSave" gorm:"column:backup_on_save"`
		BackupPending  bool `json:"backupPending" gorm:"column:backup_pending;default:false"`
		BackupConflict bool `json:"backupConflict" gorm:"column:backup_conflict;default:false"`
	}
)

const (
	ProjectStatusRunning          ProjectStatus = types.ProjectStatusRunning
	ProjectStatusStopped          ProjectStatus = types.ProjectStatusStopped
	ProjectStatusPartiallyRunning ProjectStatus = types.ProjectStatusPartiallyRunning
	ProjectStatusUnknown          ProjectStatus = types.ProjectStatusUnknown
	ProjectStatusDeploying        ProjectStatus = types.ProjectStatusDeploying
	ProjectStatusStopping         ProjectStatus = types.ProjectStatusStopping
	ProjectStatusRestarting       ProjectStatus = types.ProjectStatusRestarting
)

var GitOpsPushModes = []string{types.GitOpsSyncModeBackup, types.GitOpsSyncModeBidirectional}

func (Project) TableName() string {
	return "projects"
}

func (ProjectTag) TableName() string {
	return "project_tags"
}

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

func (GitOpsSync) TableName() string {
	return "gitops_syncs"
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

func LockProjectForSync(tx *gorm.DB, projectID string) (*Project, error) {
	var project Project
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", projectID).First(&project).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, common.ErrProjectNotFound
		}
		return nil, fmt.Errorf("failed to get project %s: %w", projectID, err)
	}
	return &project, nil
}
