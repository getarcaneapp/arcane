package scheduler

import (
	"context"

	"getarcane.dev/arcane/v3/internal/scheduler/flow"
	"getarcane.dev/arcane/v3/internal/scheduler/schedule"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	variableInternal "getarcane.dev/arcane/v3/internal/variable"
)

const (
	ProviderRefreshJobName = "provider-refresh"
)

func NewProviderRefreshJob(engine *flow.Engine, variableService *variableInternal.VariableService, settingsService *settingsInternal.SettingsService) *flow.Job {
	return &flow.Job{
		Engine:   engine,
		Workflow: variableService.RefreshWorkflow(),
		JobName:  ProviderRefreshJobName,
		ScheduleFn: func(ctx context.Context) string {
			return schedule.Or(ctx, settingsService.GetStringSetting(ctx, "providerRefreshInterval"), "0 * * * *", ProviderRefreshJobName)
		},
		ShouldRunFn: func(ctx context.Context) bool {
			return settingsService.GetBoolSetting(ctx, "providerRefreshEnabled")
		},
	}
}
