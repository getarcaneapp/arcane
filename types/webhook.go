package types

import (
	"time"
)

type (
	WebhookTargets struct {
		TargetMode       string   `json:"targetMode,omitempty" required:"false" enum:"selected,all,repository"`
		RepositoryID     string   `json:"repositoryId,omitempty" required:"false" doc:"Git repository for repository mode"`
		Branch           string   `json:"branch,omitempty" required:"false" doc:"Limit GitOps syncs to this branch"`
		ResourceIDs      []string `json:"resourceIds" required:"false" doc:"Selected project or GitOps sync IDs"`
		ChangedFilesOnly bool     `json:"changedFilesOnly" required:"false" doc:"Skip deploy syncs with no changes to managed files"`
		SkipDisabled     bool     `json:"skipDisabled" required:"false" doc:"Skip GitOps syncs with automatic sync or their repository disabled"`
	}

	Webhook struct {
		CreatedAt       time.Time  `json:"createdAt" readOnly:"true" doc:"Creation timestamp"`
		LastTriggeredAt *time.Time `json:"lastTriggeredAt,omitempty" readOnly:"true" doc:"Timestamp of last successful trigger"`
		EnvironmentTag
		ID          string `json:"id" readOnly:"true" doc:"Webhook ID"`
		Name        string `json:"name" required:"false" minLength:"1" maxLength:"255" doc:"Human-readable name for this webhook" unorm:"nfc" trim:"true"`
		TokenPrefix string `json:"tokenPrefix" readOnly:"true" doc:"Masked token prefix for identification"`
		TargetType  string `json:"targetType" required:"false" doc:"Resource type this webhook targets" enum:"container,project,updater,gitops,provider"`
		ActionType  string `json:"actionType" required:"false" doc:"Action to run; supported values depend on targetType." enum:"update,start,stop,restart,redeploy,up,down,run,sync,refresh"`
		TargetID    string `json:"targetId" required:"false" doc:"Container ID, project ID, GitOps sync ID, or provider ID to target. Leave empty for 'updater' webhooks."`
		TargetName  string `json:"targetName,omitempty" readOnly:"true" doc:"Resolved target resource name when available"`
		WebhookTargets
		Enabled bool `json:"enabled" required:"false" doc:"Whether the webhook is active"`
	}

	WebhookCreated struct {
		CreatedAt  time.Time `json:"createdAt" doc:"Creation timestamp"`
		ID         string    `json:"id" doc:"Webhook ID"`
		Name       string    `json:"name" doc:"Webhook name"`
		Token      string    `json:"token" doc:"Full webhook token — store this securely, it will not be shown again"`
		TargetType string    `json:"targetType" doc:"Target type"`
		ActionType string    `json:"actionType" doc:"Action type"`
		TargetID   string    `json:"targetId" doc:"Target resource ID"`
		WebhookTargets
	}
)
