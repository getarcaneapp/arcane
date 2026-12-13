package scheduler

import (
	"context"

	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	"getarcane.dev/arcane/v3/internal/scheduler/flow"
	"getarcane.dev/arcane/v3/internal/scheduler/schedule"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	updaterInternal "getarcane.dev/arcane/v3/internal/updater"
)

const (
	autoUpdateDefaultSchedule = "0 0 * * *"
)

// Interrupted runs that cannot resume fall back to frozen-plan recovery.
func NewAutoUpdateJob(
	engine *flow.Engine,
	updaterService *updaterInternal.UpdaterService,
	settingsService *settingsInternal.SettingsService,
	dockerService *dockerInternal.DockerClientService,
) *flow.Job {
	return &flow.Job{
		Engine:   engine,
		Workflow: updaterService.AutoUpdateWorkflow(),
		JobName:  "auto-update",
		ScheduleFn: func(ctx context.Context) string {
			return schedule.Or(ctx, settingsService.GetStringSetting(ctx, "autoUpdateInterval"), autoUpdateDefaultSchedule, "auto-update")
		},
		ShouldRunFn: func(ctx context.Context) bool {
			return dockerService.LocalDockerEnabled() && settingsService.GetBoolSetting(ctx, "autoUpdate") && settingsService.GetBoolSetting(ctx, "pollingEnabled")
		},
		FallbackFn:      updaterService.ReconcilePending,
		ValidateRetryFn: updaterService.ValidateAutoUpdateRetry,
	}
}
