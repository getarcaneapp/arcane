package scheduler

import (
	"context"
	"log/slog"

	"getarcane.dev/arcane/v3/internal/scheduler/schedule"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	variableInternal "getarcane.dev/arcane/v3/internal/variable"
	"getarcane.dev/types/v3"
)

type (
	ProviderRefreshJob struct {
		variableService *variableInternal.VariableService
		settingsService *settingsInternal.SettingsService
	}
)

const (
	ProviderRefreshJobName = "provider-refresh"
)

func NewProviderRefreshJob(variableService *variableInternal.VariableService, settingsService *settingsInternal.SettingsService) *ProviderRefreshJob {
	return &ProviderRefreshJob{
		variableService: variableService,
		settingsService: settingsService,
	}
}

func (j *ProviderRefreshJob) Name() string {
	return ProviderRefreshJobName
}

func (j *ProviderRefreshJob) ShouldSchedule(ctx context.Context) bool {
	return j.settingsService.GetBoolSetting(ctx, "providerRefreshEnabled")
}

func (j *ProviderRefreshJob) Schedule(ctx context.Context) string {
	return schedule.Or(ctx, j.settingsService.GetStringSetting(ctx, "providerRefreshInterval"), "0 * * * *", ProviderRefreshJobName)
}

func (j *ProviderRefreshJob) Run(ctx context.Context) (types.SchedulerOutcome, error) {
	if !j.ShouldSchedule(ctx) {
		return types.SchedulerOutcome{Status: types.RunStatusSkipped}, nil
	}
	if err := j.variableService.RefreshProviders(ctx); err != nil {
		slog.ErrorContext(ctx, "Secret provider refresh failed", "jobName", ProviderRefreshJobName, "error", err)
		return types.SchedulerOutcome{
			Status:  types.RunStatusFailed,
			Message: err.Error(),
		}, err
	}
	return types.SchedulerOutcome{Status: types.RunStatusSucceeded}, nil
}
