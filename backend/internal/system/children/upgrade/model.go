package upgrade

import "getarcane.dev/types/v3"

const (
	UpgradeJobStatusPendingRestart    = "pending_restart"
	UpgradeJobStatusRunning           = "running"
	UpgradeJobStatusCompleted         = "completed"
	UpgradeJobStatusFailed            = "failed"
	UpgradeResultStatusPending        = "pending"
	UpgradeResultStatusUpdating       = "updating"
	UpgradeResultStatusUpdated        = "updated"
	UpgradeResultStatusTriggered      = "triggered"
	UpgradeResultStatusUpToDate       = "up_to_date"
	UpgradeResultStatusSkippedOffline = "skipped_offline"
	UpgradeResultStatusFailed         = "failed"

	UpgradeStageChecking     = "checking"
	UpgradeStageStarting     = "starting"
	UpgradeStagePulling      = "pulling"
	UpgradeStageUpgrading    = "upgrading"
	UpgradeStageReconnecting = "reconnecting"
	UpgradeStageVerifying    = "verifying"
)

func clearStage(r types.UpgradeJobResult) types.UpgradeJobResult {
	return types.UpgradeJobResult{ //exhaustruct:enforce
		EnvironmentID:   r.EnvironmentID,
		EnvironmentName: r.EnvironmentName,
		Status:          r.Status,
		FromVersion:     r.FromVersion,
		FromDigest:      r.FromDigest,
		ToVersion:       r.ToVersion,
		Stage:           "",
		StageStartedAt:  nil,
		Percent:         r.Percent,
		Logs:            r.Logs,
		Error:           r.Error,
	}
}
