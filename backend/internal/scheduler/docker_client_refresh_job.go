package scheduler

import (
	"context"
	"log/slog"

	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	scheduleutil "getarcane.dev/arcane/v3/internal/scheduler/schedule"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/types/v3"
)

type (
	DockerClientRefreshJob struct {
		dockerClientService *dockerInternal.DockerClientService
		settingsService     *settingsInternal.SettingsService
	}
)

const (
	DockerClientRefreshJobName         = "docker-client-refresh"
	dockerClientRefreshDefaultSchedule = "*/5 * * * *"
)

func NewDockerClientRefreshJob(dockerClientService *dockerInternal.DockerClientService, settingsService *settingsInternal.SettingsService) *DockerClientRefreshJob {
	return &DockerClientRefreshJob{
		dockerClientService: dockerClientService,
		settingsService:     settingsService,
	}
}

func (j *DockerClientRefreshJob) Name() string {
	return DockerClientRefreshJobName
}

func (j *DockerClientRefreshJob) ShouldSchedule(context.Context) bool {
	return j.dockerClientService.LocalDockerEnabled()
}

func (j *DockerClientRefreshJob) Schedule(ctx context.Context) string {
	return scheduleutil.Or(ctx, j.settingsService.GetStringSetting(ctx, "dockerClientRefreshInterval"), dockerClientRefreshDefaultSchedule, "docker-client-refresh")
}

func (j *DockerClientRefreshJob) Run(ctx context.Context) (types.SchedulerOutcome, error) {
	if err := j.dockerClientService.RefreshClient(ctx); err != nil {
		slog.WarnContext(ctx, "Docker client refresh failed", "error", err)
		return types.SchedulerOutcome{}, err
	}

	slog.DebugContext(ctx, "Docker client refresh completed")
	return types.SchedulerOutcome{Status: types.RunStatusSucceeded}, nil
}
