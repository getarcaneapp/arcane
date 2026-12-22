package scheduler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"go.uber.org/fx"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	buildInternal "getarcane.dev/arcane/v3/internal/build"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	imageInternal "getarcane.dev/arcane/v3/internal/image"
	metricsInternal "getarcane.dev/arcane/v3/internal/metrics"
	"getarcane.dev/arcane/v3/internal/scheduler/schedule"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	updaterInternal "getarcane.dev/arcane/v3/internal/updater"
	"getarcane.dev/types/v3"
)

type (
	EventCleanupJob struct {
		eventService    *eventInternal.EventService
		activityService *activityInternal.ActivityService
		buildService    *buildInternal.BuildService
		imageService    *imageInternal.ImageService
		metricsService  *metricsInternal.MetricsService
		settingsService *settingsInternal.SettingsService
		updaterService  *updaterInternal.UpdaterService
	}

	EventCleanupJobParams struct {
		fx.In

		EventService    *eventInternal.EventService
		ActivityService *activityInternal.ActivityService
		BuildService    *buildInternal.BuildService
		ImageService    *imageInternal.ImageService
		MetricsService  *metricsInternal.MetricsService
		SettingsService *settingsInternal.SettingsService
		UpdaterService  *updaterInternal.UpdaterService
	}
)

const (
	EventCleanupJobName = "event-cleanup"
)

func NewEventCleanupJob(p EventCleanupJobParams) *EventCleanupJob {
	return &EventCleanupJob{
		eventService:    p.EventService,
		activityService: p.ActivityService,
		buildService:    p.BuildService,
		imageService:    p.ImageService,
		metricsService:  p.MetricsService,
		settingsService: p.SettingsService,
		updaterService:  p.UpdaterService,
	}
}

func (j *EventCleanupJob) Name() string {
	return EventCleanupJobName
}

func (j *EventCleanupJob) Schedule(ctx context.Context) string {
	return schedule.Or(ctx, j.settingsService.GetStringSetting(ctx, "eventCleanupInterval"), "0 */6 * * *", EventCleanupJobName)
}

func (j *EventCleanupJob) Run(ctx context.Context) (types.SchedulerOutcome, error) {
	slog.InfoContext(ctx, "Running event cleanup job", "jobName", EventCleanupJobName)

	var cleanupErr error
	olderThan := 36 * time.Hour
	if err := j.eventService.DeleteOldEvents(ctx, olderThan); err != nil {
		cleanupErr = fmt.Errorf("delete old events: %w", err)
	} else {
		slog.InfoContext(ctx, "Event cleanup completed successfully",
			"jobName", EventCleanupJobName,
			"olderThan", olderThan.String())
	}

	retentionDays := j.settingsService.GetIntSetting(ctx, "activityHistoryRetentionDays")
	maxEntries := j.settingsService.GetIntSetting(ctx, "activityHistoryMaxEntries")
	if deleted, err := j.activityService.PruneHistory(ctx, retentionDays, maxEntries); err != nil {
		cleanupErr = errors.Join(cleanupErr, fmt.Errorf("prune activity history: %w", err))
	} else {
		slog.InfoContext(ctx, "Activity history cleanup completed successfully",
			"jobName", EventCleanupJobName,
			"retentionDays", retentionDays,
			"maxEntries", maxEntries,
			"deleted", deleted)
	}

	buildRetentionDays := j.settingsService.GetIntSetting(ctx, "buildHistoryRetentionDays")
	if deletedBuilds, err := j.buildService.PruneHistory(ctx, buildRetentionDays); err != nil {
		cleanupErr = errors.Join(cleanupErr, fmt.Errorf("prune image build history: %w", err))
	} else {
		slog.InfoContext(ctx, "Image build history cleanup completed successfully",
			"jobName", EventCleanupJobName,
			"retentionDays", buildRetentionDays,
			"deleted", deletedBuilds)
	}

	if deletedUpdates, err := j.updaterService.PruneHistory(ctx, retentionDays); err != nil {
		cleanupErr = errors.Join(cleanupErr, fmt.Errorf("prune auto-update history: %w", err))
	} else {
		slog.InfoContext(ctx, "Auto-update history cleanup completed successfully",
			"jobName", EventCleanupJobName,
			"retentionDays", retentionDays,
			"deleted", deletedUpdates)
	}

	if deletedPatches, err := j.imageService.PrunePatchHistory(ctx, retentionDays); err != nil {
		cleanupErr = errors.Join(cleanupErr, fmt.Errorf("prune image patch history: %w", err))
	} else {
		slog.InfoContext(ctx, "Image patch history cleanup completed successfully",
			"jobName", EventCleanupJobName,
			"retentionDays", retentionDays,
			"deleted", deletedPatches)
	}

	metricsRetentionDays := j.settingsService.GetIntSetting(ctx, "metricsRetentionDays")
	if deletedSamples, err := j.metricsService.Prune(ctx, metricsRetentionDays); err != nil {
		cleanupErr = errors.Join(cleanupErr, fmt.Errorf("prune metrics history: %w", err))
	} else {
		slog.InfoContext(ctx, "Metrics history cleanup completed successfully",
			"jobName", EventCleanupJobName,
			"retentionDays", metricsRetentionDays,
			"deleted", deletedSamples)
	}

	if cleanupErr != nil {
		slog.ErrorContext(ctx, "Event cleanup job failed", "jobName", EventCleanupJobName, "error", cleanupErr)
		return types.SchedulerOutcome{}, cleanupErr
	}
	return types.SchedulerOutcome{Status: types.RunStatusSucceeded}, nil
}
