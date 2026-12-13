package scheduler

import (
	"context"
	"log/slog"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	"getarcane.dev/types/v3"
)

type (
	ActivitySweepJob struct {
		activityService *activityInternal.ActivityService
	}
)

const (
	ActivitySweepJobName = "activity-sweep"
)

func NewActivitySweepJob(activityService *activityInternal.ActivityService) *ActivitySweepJob {
	return &ActivitySweepJob{activityService: activityService}
}

func (j *ActivitySweepJob) Name() string {
	return ActivitySweepJobName
}

func (j *ActivitySweepJob) Schedule(_ context.Context) string {
	return "*/5 * * * *"
}

func (j *ActivitySweepJob) Run(ctx context.Context) (types.SchedulerOutcome, error) {
	swept, err := j.activityService.FailAbandonedActivities(ctx)
	if err != nil {
		slog.WarnContext(ctx, "activity sweep failed", "jobName", ActivitySweepJobName, "swept", swept, "error", err)
		return types.SchedulerOutcome{}, err
	}
	if swept > 0 {
		slog.InfoContext(ctx, "marked abandoned activities as failed", "jobName", ActivitySweepJobName, "count", swept)
	}
	return types.SchedulerOutcome{Status: types.RunStatusSucceeded}, nil
}
