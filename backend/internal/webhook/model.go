package webhook

import (
	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/types/v3"
)

type Webhook struct {
	database.Webhook

	Targets types.WebhookTargets
}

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
