package scheduler

import (
	"context"

	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	imageInternal "getarcane.dev/arcane/v3/internal/image"
	"getarcane.dev/arcane/v3/internal/scheduler/flow"
	scheduleutil "getarcane.dev/arcane/v3/internal/scheduler/schedule"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/types/v3"
)

const (
	AutoPatchJobName     = "auto-patch"
	autoPatchDefaultCron = "0 3 * * *"
)

func NewAutoPatchJob(engine *flow.Engine, imageService *imageInternal.ImageService, settingsService *settingsInternal.SettingsService, dockerService *dockerInternal.DockerClientService) *flow.Job {
	return &flow.Job{
		Engine:   engine,
		Workflow: imageService.PatchWorkflow(),
		JobName:  AutoPatchJobName,
		ScheduleFn: func(ctx context.Context) string {
			return scheduleutil.Or(ctx, settingsService.GetStringSetting(ctx, "imageAutoPatchInterval"), autoPatchDefaultCron, AutoPatchJobName)
		},
		ShouldRunFn: func(ctx context.Context) bool {
			return dockerService.LocalDockerEnabled() && settingsService.IsFeatureEnabled(ctx, types.FeatureVulnerabilityManagement) && settingsService.GetBoolSetting(ctx, "imageAutoPatchEnabled")
		},
	}
}
