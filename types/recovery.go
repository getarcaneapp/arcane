package types

import (
	"time"

	mobyMount "github.com/moby/moby/api/types/mount"
)

type (
	RecoveryManifest struct {
		CreatedAt            time.Time         `json:"createdAt"`
		Environment          map[string]string `json:"environment"`
		ArcaneVersion        string            `json:"arcaneVersion"`
		BackupID             string            `json:"backupId,omitempty"`
		ActivityID           string            `json:"activityId,omitempty"`
		DataPath             string            `json:"dataPath,omitempty"`
		ProjectsPath         string            `json:"projectsPath,omitempty"`
		DatabasePath         string            `json:"databasePath,omitempty"`
		ExcludedProjectRoots []string          `json:"excludedProjectRoots,omitempty"`
		FormatVersion        int               `json:"formatVersion"`
	}

	RecoveryRestoreTarget struct {
		Path   string            `json:"path"`
		Mounts []mobyMount.Mount `json:"mounts"`
	}

	RecoveryRestoreRepository struct {
		Environment []string          `json:"environment"`
		Mounts      []mobyMount.Mount `json:"mounts"`
	}

	RecoveryRestoreStage struct {
		Swap       *RecoveryRestoreSwap      `json:"swap,omitempty"`
		Target     RecoveryRestoreTarget     `json:"target"`
		SnapshotID string                    `json:"snapshotId"`
		SourcePath string                    `json:"sourcePath"`
		Globs      []string                  `json:"globs,omitempty"`
		Repository RecoveryRestoreRepository `json:"repository"`
	}

	RecoveryRestoreSwap struct {
		Directory string   `json:"directory"`
		ID        string   `json:"id"`
		Preserve  []string `json:"preserve"`
	}

	RecoveryRestoreRequest struct {
		SafetyBackup               *RecoverySafetyBackup  `json:"safetyBackup,omitempty"`
		BackupID                   string                 `json:"backupId"`
		ContainerID                string                 `json:"containerId"`
		ContainerImage             string                 `json:"containerImage"`
		SnapshotID                 string                 `json:"snapshotId"`
		LocalSnapshotID            string                 `json:"localSnapshotId,omitempty"`
		RemoteSnapshotID           string                 `json:"remoteSnapshotId,omitempty"`
		S3DestinationID            string                 `json:"s3DestinationId,omitempty"`
		RecoveryKey                string                 `json:"recoveryKey"`
		RusticImage                string                 `json:"rusticImage"`
		ProjectsSetting            string                 `json:"projectsSetting,omitempty"`
		ProjectsDirectoriesSetting string                 `json:"projectsDirectoriesSetting,omitempty"`
		TemplatesSetting           string                 `json:"templatesSetting,omitempty"`
		FollowSymlinksSetting      string                 `json:"followSymlinksSetting,omitempty"`
		ProjectScanMaxDepthSetting string                 `json:"projectScanMaxDepthSetting,omitempty"`
		ProjectScanSkipDirsSetting string                 `json:"projectScanSkipDirsSetting,omitempty"`
		NetworkMode                string                 `json:"networkMode,omitempty"`
		DataDirectory              string                 `json:"dataDirectory,omitempty"`
		DatabaseURLs               []string               `json:"databaseUrls,omitempty"`
		Stages                     []RecoveryRestoreStage `json:"stages"`
		RollbackStages             []RecoveryRestoreStage `json:"rollbackStages,omitempty"`
		Size                       int64                  `json:"size,omitempty"`
		ProjectsIncluded           bool                   `json:"projectsIncluded"`
	}

	RecoveryDatabaseSource struct {
		DataDirectory string
		DatabaseName  string
		DatabaseURL   string
		IsPostgres    bool
	}

	RecoverySafetyBackup struct {
		CreatedAt       time.Time `json:"createdAt"`
		ID              string    `json:"id"`
		LocalSnapshotID string    `json:"localSnapshotId"`
		Size            int64     `json:"size"`
	}
)

const (
	RecoveryManifestFormatVersion         = 4
	RecoveryManifestProjectsFormatVersion = 3
	RecoveryPostgresDumpName              = ".arcane-postgres.dump"
)
