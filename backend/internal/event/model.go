package event

import (
	"time"

	"getarcane.dev/arcane/v3/internal/database"
)

type (
	EventType     string
	EventSeverity string

	Event struct {
		database.BaseModel

		Timestamp time.Time `json:"timestamp" sortable:"true"`

		DeduplicationKey *string       `json:"-" gorm:"uniqueIndex:idx_events_deduplication_key"`
		ResourceType     *string       `json:"resourceType,omitempty" sortable:"true"`
		ResourceID       *string       `json:"resourceId,omitempty" sortable:"true"`
		ResourceName     *string       `json:"resourceName,omitempty" sortable:"true"`
		UserID           *string       `json:"userId,omitempty" sortable:"true"`
		Username         *string       `json:"username,omitempty" sortable:"true"`
		EnvironmentID    *string       `json:"environmentId,omitempty"`
		Metadata         database.JSON `json:"metadata,omitempty" gorm:"type:text"`
		Type             EventType     `json:"type" sortable:"true"`
		Severity         EventSeverity `json:"severity" sortable:"true"`
		Title            string        `json:"title" sortable:"true"`
		Description      string        `json:"description"`
	}
)

const (
	EventTypeContainerDie                 EventType     = "container.die"
	EventTypeContainerOOM                 EventType     = "container.oom"
	EventTypeContainerRename              EventType     = "container.rename"
	EventTypeContainerUnhealthy           EventType     = "container.unhealthy"
	EventTypeImageUntag                   EventType     = "image.untag"
	EventTypeImageImport                  EventType     = "image.import"
	EventTypeImagePrune                   EventType     = "image.prune"
	EventTypeVolumePrune                  EventType     = "volume.prune"
	EventTypeNetworkPrune                 EventType     = "network.prune"
	EventTypeContainerStart               EventType     = "container.start"
	EventTypeContainerStop                EventType     = "container.stop"
	EventTypeContainerRestart             EventType     = "container.restart"
	EventTypeContainerDelete              EventType     = "container.delete"
	EventTypeContainerCreate              EventType     = "container.create"
	EventTypeContainerScan                EventType     = "container.scan"
	EventTypeContainerUpdate              EventType     = "container.update"
	EventTypeContainerDeploy              EventType     = "container.deploy"
	EventTypeContainerKill                EventType     = "container.kill"
	EventTypeContainerPause               EventType     = "container.pause"
	EventTypeContainerUnpause             EventType     = "container.unpause"
	EventTypeContainerError               EventType     = "container.error"
	EventTypeImagePull                    EventType     = "image.pull"
	EventTypeImageLoad                    EventType     = "image.load"
	EventTypeImageTag                     EventType     = "image.tag"
	EventTypeImageCommit                  EventType     = "image.commit"
	EventTypeImageDelete                  EventType     = "image.delete"
	EventTypeImageScan                    EventType     = "image.scan"
	EventTypeImageError                   EventType     = "image.error"
	EventTypeImageVulnerabilityScan       EventType     = "image.vulnerability_scan"
	EventTypeProjectDeploy                EventType     = "project.deploy"
	EventTypeProjectDelete                EventType     = "project.delete"
	EventTypeProjectStart                 EventType     = "project.start"
	EventTypeProjectStop                  EventType     = "project.stop"
	EventTypeProjectCreate                EventType     = "project.create"
	EventTypeProjectUpdate                EventType     = "project.update"
	EventTypeProjectError                 EventType     = "project.error"
	EventTypeProjectJobRun                EventType     = "project.job.run"
	EventTypeGitRepositoryCreate          EventType     = "git.repository.create"
	EventTypeGitRepositoryUpdate          EventType     = "git.repository.update"
	EventTypeGitRepositoryDelete          EventType     = "git.repository.delete"
	EventTypeGitRepositoryTest            EventType     = "git.repository.test"
	EventTypeGitRepositoryError           EventType     = "git.repository.error"
	EventTypeGitSyncCreate                EventType     = "git.sync.create"
	EventTypeGitSyncUpdate                EventType     = "git.sync.update"
	EventTypeGitSyncDelete                EventType     = "git.sync.delete"
	EventTypeGitSyncRun                   EventType     = "git.sync.run"
	EventTypeGitSyncError                 EventType     = "git.sync.error"
	EventTypeVolumeCreate                 EventType     = "volume.create"
	EventTypeVolumeRename                 EventType     = "volume.rename"
	EventTypeVolumeDelete                 EventType     = "volume.delete"
	EventTypeVolumeError                  EventType     = "volume.error"
	EventTypeVolumeFileCreate             EventType     = "volume.file.create"
	EventTypeVolumeFileDelete             EventType     = "volume.file.delete"
	EventTypeVolumeFileUpload             EventType     = "volume.file.upload"
	EventTypeVolumeFileUpdate             EventType     = "volume.file.update"
	EventTypeVolumeWorkspaceUpdate        EventType     = "volume.workspace.update"
	EventTypeVolumeBackupCreate           EventType     = "volume.backup.create"
	EventTypeVolumeBackupDelete           EventType     = "volume.backup.delete"
	EventTypeVolumeBackupRestore          EventType     = "volume.backup.restore"
	EventTypeVolumeBackupRestoreFiles     EventType     = "volume.backup.restore_files"
	EventTypeVolumeBackupDownload         EventType     = "volume.backup.download"
	EventTypeNetworkCreate                EventType     = "network.create"
	EventTypeNetworkDelete                EventType     = "network.delete"
	EventTypeNetworkConnect               EventType     = "network.connect"
	EventTypeNetworkDisconnect            EventType     = "network.disconnect"
	EventTypeNetworkError                 EventType     = "network.error"
	EventTypeSystemPrune                  EventType     = "system.prune"
	EventTypeUserLogin                    EventType     = "user.login"
	EventTypeUserLogout                   EventType     = "user.logout"
	EventTypeFederatedExchange            EventType     = "federated.exchange"
	EventTypeSystemAutoUpdate             EventType     = "system.auto_update"
	EventTypeSystemUpgrade                EventType     = "system.upgrade"
	EventTypeEnvironmentCreate            EventType     = "environment.create"
	EventTypeEnvironmentConnect           EventType     = "environment.connect"
	EventTypeEnvironmentDisconnect        EventType     = "environment.disconnect"
	EventTypeEnvironmentUpdate            EventType     = "environment.update"
	EventTypeEnvironmentDelete            EventType     = "environment.delete"
	EventTypeEnvironmentApiKeyRegenerated EventType     = "environment.api_key.regenerated"
	EventTypeEnvironmentMTLSCAGenerated   EventType     = "environment.mtls.ca_generated"
	EventTypeEnvironmentMTLSCertIssued    EventType     = "environment.mtls.cert_issued"
	EventTypeEnvironmentMTLSEnroll        EventType     = "environment.mtls.enroll"
	EventTypeEnvironmentMTLSDownload      EventType     = "environment.mtls.download"
	EventTypeEnvironmentTunnelRestarted   EventType     = "environment.tunnel.restarted"
	EventTypeEnrollmentTokenCreate        EventType     = "enrollment_token.create"
	EventTypeEnrollmentTokenDelete        EventType     = "enrollment_token.delete"
	EventTypeEnrollmentTokenReveal        EventType     = "enrollment_token.reveal"
	EventTypeWebhookCreate                EventType     = "webhook.create"
	EventTypeWebhookUpdate                EventType     = "webhook.update"
	EventTypeWebhookDelete                EventType     = "webhook.delete"
	EventTypeWebhookTrigger               EventType     = "webhook.trigger"
	EventTypeNotificationSend             EventType     = "notification.send"
	EventTypeLifecycleExecute             EventType     = "lifecycle.execute"
	EventTypeMetricsThresholdExceeded     EventType     = "metrics.threshold_exceeded"
	EventTypeMetricsThresholdResolved     EventType     = "metrics.threshold_resolved"
	EventSeverityInfo                     EventSeverity = "info"
	EventSeverityWarning                  EventSeverity = "warning"
	EventSeverityError                    EventSeverity = "error"
	EventSeveritySuccess                  EventSeverity = "success"
)

func (Event) TableName() string {
	return "events"
}
