package webhook

import (
	"time"

	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/types/v3"
)

type (
	Webhook struct {
		LastTriggeredAt *time.Time `json:"lastTriggeredAt,omitempty" gorm:"column:last_triggered_at"`
		database.BaseModel
		TokenHash     string               `json:"-" gorm:"column:token_hash;not null;uniqueIndex"`
		APIKeyID      string               `json:"-" gorm:"column:api_key_id;not null"`
		UserID        string               `json:"-" gorm:"column:user_id;not null"`
		Name          string               `json:"name" gorm:"column:name;not null"`
		TokenPrefix   string               `json:"tokenPrefix" gorm:"column:token_prefix;not null"`
		TargetType    string               `json:"targetType" gorm:"column:target_type;not null"`
		ActionType    string               `json:"actionType" gorm:"column:action_type;not null;default:''"`
		TargetID      string               `json:"targetId" gorm:"column:target_id;not null"`
		TargetRef     string               `json:"-" gorm:"column:target_ref;not null;default:''"`
		EnvironmentID string               `json:"environmentId" gorm:"column:environment_id;not null;default:''"`
		Targets       types.WebhookTargets `json:"-" gorm:"column:targets;serializer:json;type:text;not null"`
		Enabled       bool                 `json:"enabled" gorm:"column:enabled;not null;default:true"`
	}
)

const (
	targetSelected             = "selected"
	targetAll                  = "all"
	targetRepository           = "repository"
	WebhookTargetTypeContainer = "container"
	WebhookTargetTypeProject   = "project"
	WebhookTargetTypeUpdater   = "updater"
	WebhookTargetTypeGitOps    = "gitops"
	WebhookTargetTypeProvider  = "provider"
	WebhookActionTypeUpdate    = "update"
	WebhookActionTypeStart     = "start"
	WebhookActionTypeStop      = "stop"
	WebhookActionTypeRestart   = "restart"
	WebhookActionTypeRedeploy  = "redeploy"
	WebhookActionTypeUp        = "up"
	WebhookActionTypeDown      = "down"
	WebhookActionTypeRun       = "run"
	WebhookActionTypeSync      = "sync"
	WebhookActionTypeRefresh   = "refresh"
)

func (Webhook) TableName() string {
	return "webhooks"
}
