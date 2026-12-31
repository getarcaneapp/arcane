package types

import (
	"errors"
	"strings"
	"time"
)

type (
	BackupFileEntry struct {
		Path        string `json:"path"`
		Name        string `json:"name"`
		IsDirectory bool   `json:"isDirectory"`
	}

	BackupRestoreSelection struct {
		Search    string   `json:"search,omitempty"`
		Paths     []string `json:"paths,omitempty"`
		SelectAll bool     `json:"selectAll,omitempty"`
	}

	DiscoverBackupsRequest struct {
		Destination     VolumeBackupDestination `json:"destination,omitempty" enum:"local,s3" doc:"Repository to scan; s3 when omitted"`
		S3DestinationID string                  `json:"s3DestinationId,omitempty" trim:"true" doc:"S3 destination to scan for this instance's existing backups"`
	}

	BackupRepositoryObservation struct {
		Reason            string
		Snapshots         []string
		Available         bool
		SnapshotAvailable bool
	}

	BackupRequester struct {
		UserID        string `json:"userId"`
		APIKeyID      string `json:"apiKeyId,omitempty"`
		EnvironmentID string `json:"environmentId"`
		Permission    string `json:"permission"`
		ResourceType  string `json:"resourceType,omitempty"`
		ResourceID    string `json:"resourceId,omitempty"`
	}

	RemoteDestinationUsage struct {
		InUse bool `json:"inUse"`
	}

	RemoteDestination struct {
		CreatedAt        time.Time  `json:"createdAt" readOnly:"true"`
		UpdatedAt        *time.Time `json:"updatedAt,omitempty" readOnly:"true"`
		ID               string     `json:"id" readOnly:"true"`
		Name             string     `json:"name" required:"false" minLength:"1" unorm:"nfc" trim:"true" doc:"Display name of the destination; must not be empty"`
		Type             string     `json:"type,omitempty" enum:"s3,sftp,google_drive" doc:"Storage that keeps the backups; s3 when omitted"`
		Endpoint         string     `json:"endpoint,omitempty" doc:"S3-compatible host and optional port, empty for AWS S3; useSsl replaces an http:// or https:// prefix. SFTP server and optional port"`
		Bucket           string     `json:"bucket" required:"false" doc:"Bucket that stores the backups; must not be empty for S3"`
		Region           string     `json:"region" required:"false" doc:"Bucket region; required when endpoint is empty, otherwise empty signs requests for us-east-1"`
		AccessKeyID      string     `json:"accessKeyId" required:"false" doc:"Access key ID, SFTP username or Google OAuth client ID; must not be empty"`
		SecretAccessKey  string     `json:"secretAccessKey,omitempty" writeOnly:"true" doc:"S3 secret, SFTP password or key, or Google sign-in secret; empty keeps it if the connection is unchanged"`
		HostKey          string     `json:"hostKey,omitempty" doc:"SFTP server host key, such as ssh-ed25519 AAAA...; when empty, the key the server presents during the connection test is saved"`
		Prefix           string     `json:"prefix,omitempty" doc:"Key prefix or folder for Arcane's backups; surrounding slashes are dropped, except the leading one of an absolute SFTP path"`
		UseSSL           bool       `json:"useSsl" required:"false" doc:"https or http for a custom endpoint; AWS S3 (no endpoint) always uses https"`
		ForcePathStyle   bool       `json:"forcePathStyle" required:"false" doc:"Put the bucket in the path, as most self-hosted stores need; false uses virtual-hosted style"`
		SecretConfigured bool       `json:"secretConfigured" readOnly:"true"`
	}

	RemoteDestinationAuthorizationRequest struct {
		AccessKeyID     string `json:"accessKeyId" minLength:"1" doc:"Google OAuth client ID of the type TVs and Limited Input devices"`
		SecretAccessKey string `json:"secretAccessKey" minLength:"1" doc:"Google OAuth client secret"`
		DeviceCode      string `json:"deviceCode,omitempty" doc:"Device code from the first call, sent after access is allowed on the Google page"`
	}

	RemoteDestinationAuthorization struct {
		DeviceCode      string `json:"deviceCode,omitempty"`
		UserCode        string `json:"userCode,omitempty" doc:"Code to enter on the Google page"`
		VerificationURL string `json:"verificationUrl,omitempty" doc:"Google page that takes the user code"`
		SecretAccessKey string `json:"secretAccessKey,omitempty" doc:"Secret to save with the destination; empty until access is allowed on the Google page"`
	}

	RemoteDestinationTest struct {
		Message string `json:"message"`
		HostKey string `json:"hostKey,omitempty" doc:"SFTP server host key seen by the test; save it with the destination"`
	}

	RemoteDestinationSyncRequest struct {
		Destinations []RemoteDestination `json:"destinations"`
	}

	SystemBackupDestination string

	SystemBackupRun struct {
		CreatedAt         time.Time               `json:"createdAt"`
		RemoteAvailable   *bool                   `json:"remoteAvailable,omitempty"`
		ActivityID        string                  `json:"activityId,omitempty"`
		ID                string                  `json:"id"`
		Status            string                  `json:"status" enum:"running,failed,succeeded"`
		Trigger           string                  `json:"trigger" enum:"manual,scheduled,safety,manager,discovered"`
		Destination       SystemBackupDestination `json:"destination" enum:"local,s3,local_s3"`
		LocalSnapshotID   string                  `json:"localSnapshotId,omitempty"`
		RemoteSnapshotID  string                  `json:"remoteSnapshotId,omitempty"`
		S3DestinationID   string                  `json:"s3DestinationId,omitempty"`
		S3DestinationName string                  `json:"s3DestinationName,omitempty"`
		PolicyID          string                  `json:"policyId,omitempty"`
		Error             string                  `json:"error,omitempty"`
		Size              int64                   `json:"size"`
	}

	SystemBackupPolicy struct {
		LastRun           *SystemBackupRun          `json:"lastRun,omitempty"`
		ID                string                    `json:"id"`
		Schedule          string                    `json:"schedule"`
		S3DestinationID   string                    `json:"s3DestinationId,omitempty"`
		S3DestinationName string                    `json:"s3DestinationName,omitempty"`
		SelectionMode     SystemVolumeSelectionMode `json:"selectionMode" enum:"all,allowlist,blocklist"`
		EnvironmentIDs    []string                  `json:"environmentIds"`
		RetentionCount    int                       `json:"retentionCount"`
		Enabled           bool                      `json:"enabled"`
		LocalEnabled      bool                      `json:"localEnabled"`
		S3Enabled         bool                      `json:"s3Enabled"`
	}

	UpdateBackupPolicy struct {
		ID              string `json:"id,omitempty"`
		Schedule        string `json:"schedule"`
		S3DestinationID string `json:"s3DestinationId,omitempty" trim:"true"`
		RetentionCount  int    `json:"retentionCount"`
		Enabled         bool   `json:"enabled"`
		StopContainers  bool   `json:"stopContainers,omitempty"`
		LocalEnabled    bool   `json:"localEnabled"`
		S3Enabled       bool   `json:"s3Enabled"`
	}

	UpdateSystemBackupPolicy struct {
		SelectionMode  SystemVolumeSelectionMode `json:"selectionMode,omitempty" enum:",all,allowlist,blocklist"`
		EnvironmentIDs []string                  `json:"environmentIds,omitempty"`
		UpdateBackupPolicy
	}

	SystemBackupPolicyCollection struct {
		Policies          []SystemBackupPolicy `json:"policies"`
		RecoveryKeyStored bool                 `json:"recoveryKeyStored"`
		// Lets users who cannot list environments still see that system backups need the manager's Docker.
		LocalDockerEnabled bool `json:"localDockerEnabled"`
	}

	UpdateSystemBackupPolicies struct {
		Policies []UpdateSystemBackupPolicy `json:"policies"`
	}

	SystemBackupOption struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		Available bool   `json:"available"`
	}

	SystemBackupRecoveryKeyStatus struct {
		Configured bool `json:"configured"`
	}

	SystemBackupRecoveryKey struct {
		RecoveryKey string `json:"recoveryKey"`
	}

	RecoveryKeyCheckStatus string

	SystemBackupRecoveryKeyCheck struct {
		Repositories []BackupRepositoryKeyCheck `json:"repositories"`
	}

	BackupRepositoryKeyCheck struct {
		Kind              BackupRepositoryKind    `json:"kind" enum:"system,volumes"`
		Destination       SystemBackupDestination `json:"destination" enum:"local,s3"`
		S3DestinationID   string                  `json:"s3DestinationId,omitempty"`
		S3DestinationName string                  `json:"s3DestinationName,omitempty"`
		InstanceID        string                  `json:"instanceId,omitempty"`
		Status            RecoveryKeyCheckStatus  `json:"status" enum:"valid,invalid,missing,error"`
		Error             string                  `json:"error,omitempty"`
		Snapshots         int                     `json:"snapshots"`
	}

	CreateSystemBackupRequest struct {
		ID              string                    `json:"id,omitempty"`
		Destination     SystemBackupDestination   `json:"destination,omitempty"`
		S3DestinationID string                    `json:"s3DestinationId,omitempty" trim:"true"`
		RecoveryKey     string                    `json:"recoveryKey,omitempty"`
		PolicyID        string                    `json:"policyId,omitempty"`
		SelectionMode   SystemVolumeSelectionMode `json:"selectionMode,omitempty"`
		EnvironmentIDs  []string                  `json:"environmentIds,omitempty"`
	}

	RestoreSystemBackupFilesRequest struct {
		RecoveryKey string `json:"recoveryKey"`
		BackupRestoreSelection
	}

	UploadSystemBackupRequest struct {
		S3DestinationID string `json:"s3DestinationId" trim:"true"`
		RecoveryKey     string `json:"recoveryKey"`
	}

	DeleteSystemBackupRequest struct {
		RecoveryKey string `json:"recoveryKey,omitempty"`
	}

	DiscoverSystemBackupsRequest struct {
		Destination     SystemBackupDestination `json:"destination,omitempty" enum:"local,s3" doc:"Repository to scan; s3 when omitted"`
		S3DestinationID string                  `json:"s3DestinationId" trim:"true"`
		RecoveryKey     string                  `json:"recoveryKey"`
	}

	BackupManagementType string

	BackupRepositoryKind string

	SystemVolumeSelectionMode string

	SystemVolumeBackupPolicy struct {
		LastRun           *SystemBackupRun          `json:"lastRun,omitempty"`
		ID                string                    `json:"id"`
		Schedule          string                    `json:"schedule"`
		S3DestinationID   string                    `json:"s3DestinationId,omitempty"`
		S3DestinationName string                    `json:"s3DestinationName,omitempty"`
		SelectionMode     SystemVolumeSelectionMode `json:"selectionMode" enum:"all,allowlist,blocklist"`
		VolumeNames       []string                  `json:"volumeNames"`
		RetentionCount    int                       `json:"retentionCount"`
		Enabled           bool                      `json:"enabled"`
		StopContainers    bool                      `json:"stopContainers"`
		LocalEnabled      bool                      `json:"localEnabled"`
		S3Enabled         bool                      `json:"s3Enabled"`
		IgnoreAnonymous   bool                      `json:"ignoreAnonymous"`
	}

	UpdateSystemVolumeBackupPolicy struct {
		SelectionMode SystemVolumeSelectionMode `json:"selectionMode" enum:",all,allowlist,blocklist"`
		VolumeNames   []string                  `json:"volumeNames"`
		UpdateBackupPolicy

		IgnoreAnonymous bool `json:"ignoreAnonymous"`
	}

	SystemVolumeBackupPolicyCollection struct {
		Policies []SystemVolumeBackupPolicy `json:"policies"`
	}

	UpdateSystemVolumeBackupPolicies struct {
		Policies []UpdateSystemVolumeBackupPolicy `json:"policies"`
	}

	SystemVolumeBackupCustomRun struct {
		Destination     SystemBackupDestination   `json:"destination"`
		S3DestinationID string                    `json:"s3DestinationId,omitempty" trim:"true"`
		SelectionMode   SystemVolumeSelectionMode `json:"selectionMode"`
		VolumeNames     []string                  `json:"volumeNames"`
		StopContainers  bool                      `json:"stopContainers"`
		IgnoreAnonymous bool                      `json:"ignoreAnonymous"`
	}

	RunSystemVolumeBackupsRequest struct {
		Custom   *SystemVolumeBackupCustomRun `json:"custom,omitempty"`
		PolicyID string                       `json:"policyId,omitempty"`
	}

	SystemVolumeBackupOption struct {
		Name      string `json:"name"`
		Anonymous bool   `json:"anonymous"`
		Available bool   `json:"available"`
	}

	SystemVolumeBackupFailure struct {
		VolumeName string `json:"volumeName"`
		Error      string `json:"error"`
	}

	SystemVolumeBackupRunResult struct {
		Failures  []SystemVolumeBackupFailure `json:"failures"`
		Matched   int                         `json:"matched"`
		Succeeded int                         `json:"succeeded"`
		Failed    int                         `json:"failed"`
		Skipped   int                         `json:"skipped"`
	}

	SystemVolumeBackupHistoryEntry struct {
		EnvironmentTag
		CreatedAt         time.Time               `json:"createdAt" sortable:"true"`
		RemoteAvailable   *bool                   `json:"remoteAvailable,omitempty" gorm:"-"`
		ID                string                  `json:"id" sortable:"true"`
		Status            string                  `json:"status" enum:"running,failed,succeeded" sortable:"true"`
		Trigger           string                  `json:"trigger" enum:"manual,scheduled,safety,manager,discovered" sortable:"true"`
		Destination       SystemBackupDestination `json:"destination" enum:"local,s3,local_s3" sortable:"true"`
		Format            string                  `json:"format,omitempty" enum:"archive,rustic"`
		LocalSnapshotID   string                  `json:"localSnapshotId,omitempty"`
		RemoteSnapshotID  string                  `json:"remoteSnapshotId,omitempty"`
		RemoteInstanceID  string                  `json:"remoteInstanceId,omitempty"`
		S3DestinationID   string                  `json:"s3DestinationId,omitempty"`
		S3DestinationName string                  `json:"s3DestinationName,omitempty"`
		PolicyID          string                  `json:"policyId,omitempty"`
		Error             string                  `json:"error,omitempty"`
		Type              BackupManagementType    `json:"type" enum:"system,volume,project" sortable:"true"`
		ResourceType      string                  `json:"resourceType"`
		ResourceName      string                  `json:"resourceName" sortable:"true"`
		ResourceID        string                  `json:"resourceId,omitempty" doc:"ID of the backed up project"`
		ResourceMissing   bool                    `json:"resourceMissing,omitempty" doc:"True when the backed up project no longer exists"`
		Size              int64                   `json:"size" sortable:"true"`
	}

	BackupRepositoryStats struct {
		UpdatedAt         time.Time               `json:"updatedAt"`
		ID                string                  `json:"id"`
		Kind              BackupRepositoryKind    `json:"kind" enum:"system,volumes"`
		Destination       SystemBackupDestination `json:"destination" enum:"local,s3"`
		S3DestinationID   string                  `json:"s3DestinationId,omitempty"`
		S3DestinationName string                  `json:"s3DestinationName,omitempty"`
		SnapshotCount     int64                   `json:"snapshotCount"`
		StoredBytes       int64                   `json:"storedBytes" doc:"Bytes the repository occupies in storage"`
		RawBytes          int64                   `json:"rawBytes" doc:"Uncompressed size of the unique data the repository holds"`
		LogicalBytes      int64                   `json:"logicalBytes" doc:"Combined size of every snapshot before deduplication"`
	}

	BackupStorageStats struct {
		LastBackup   *SystemVolumeBackupHistoryEntry `json:"lastBackup,omitempty"`
		Repositories []BackupRepositoryStats         `json:"repositories"`
	}

	BackupRunAccepted struct {
		ActivityID string `json:"activityId"`
		Status     string `json:"status"`
	}

	BackupSeriesRetention struct {
		SeriesIDs     []string
		Keep          int
		IncludeRemote bool
	}

	// UnmanagedBackupSweep's Within, when set, limits a recheck to the batch it already locked.
	UnmanagedBackupSweep struct {
		Now       time.Time
		Within    []string
		Retention time.Duration
	}
)

const (
	SystemBackupDestinationLocal   SystemBackupDestination = "local"
	SystemBackupDestinationS3      SystemBackupDestination = "s3"
	SystemBackupDestinationLocalS3 SystemBackupDestination = "local_s3"

	RemoteDestinationTypeS3          = "s3"
	RemoteDestinationTypeSFTP        = "sftp"
	RemoteDestinationTypeGoogleDrive = "google_drive"

	RecoveryKeyCheckValid   RecoveryKeyCheckStatus = "valid"
	RecoveryKeyCheckInvalid RecoveryKeyCheckStatus = "invalid"
	RecoveryKeyCheckMissing RecoveryKeyCheckStatus = "missing"
	RecoveryKeyCheckError   RecoveryKeyCheckStatus = "error"

	SystemBackupStatusRunning    = "running"
	SystemBackupStatusSucceeded  = "succeeded"
	SystemBackupStatusFailed     = "failed"
	SystemBackupTriggerManual    = "manual"
	SystemBackupTriggerScheduled = "scheduled"
	SystemBackupTriggerSafety    = "safety"
	SystemBackupTriggerManager   = "manager"

	BackupManagementTypeSystem     BackupManagementType      = "system"
	BackupManagementTypeVolume     BackupManagementType      = "volume"
	BackupManagementTypeProject    BackupManagementType      = "project"
	BackupRepositoryKindSystem     BackupRepositoryKind      = "system"
	BackupRepositoryKindVolumes    BackupRepositoryKind      = "volumes"
	SystemVolumePolicyPrefix                                 = "system-volume:"
	GlobalProjectPolicyPrefix                                = "global-project:"
	SystemVolumeManualSeriesOwner                            = "manual"
	SystemVolumeSelectionAll       SystemVolumeSelectionMode = "all"
	SystemVolumeSelectionAllowlist SystemVolumeSelectionMode = "allowlist"
	SystemVolumeSelectionBlocklist SystemVolumeSelectionMode = "blocklist"

	VolumeBackupStatusRunning     = "running"
	VolumeBackupStatusSucceeded   = "succeeded"
	VolumeBackupStatusFailed      = "failed"
	VolumeBackupTriggerManual     = "manual"
	VolumeBackupTriggerScheduled  = "scheduled"
	VolumeBackupTriggerSafety     = "safety"
	VolumeBackupTriggerDiscovered = "discovered"
)

func (r DiscoverBackupsRequest) Validate() error {
	if r.Destination != VolumeBackupDestinationLocal && strings.TrimSpace(r.S3DestinationID) == "" {
		return &FieldError{Field: "s3DestinationId", Err: errors.New("select an S3 destination to discover")}
	}
	return nil
}

func (m SystemVolumeSelectionMode) Valid() bool {
	return m == SystemVolumeSelectionAll || m == SystemVolumeSelectionAllowlist || m == SystemVolumeSelectionBlocklist
}

func (m SystemVolumeSelectionMode) Selects(listed bool) bool {
	return m == SystemVolumeSelectionAll || (m == SystemVolumeSelectionAllowlist && listed) || (m == SystemVolumeSelectionBlocklist && !listed)
}

func BackupManagementTypeForPolicy(policyID string) BackupManagementType {
	if strings.HasPrefix(policyID, GlobalProjectPolicyPrefix) {
		return BackupManagementTypeProject
	}
	return BackupManagementTypeVolume
}
