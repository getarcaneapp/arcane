package job

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/robfig/cron/v3"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/fx"
	"gorm.io/gorm"

	kit "kit.getarcane.app"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	"getarcane.dev/arcane/v3/internal/job/children/remote"
	"getarcane.dev/arcane/v3/internal/job/children/runtime"
	kvInternal "getarcane.dev/arcane/v3/internal/kv"
	roleInternal "getarcane.dev/arcane/v3/internal/role"
	"getarcane.dev/arcane/v3/internal/scheduler/runs"
	"getarcane.dev/arcane/v3/internal/scheduler/schedule"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/logging"
	"getarcane.dev/types/v3"
)

type (
	JobService struct {
		scheduler    types.JobController
		lifecycleCtx context.Context
		runCount     metric.Int64Counter
		runDuration  metric.Float64Histogram
		activeRuns   metric.Int64UpDownCounter

		activity    *activityInternal.ActivityService
		runs        *runs.Coordinator
		remote      *remote.Service
		environment *environmentInternal.EnvironmentService
		roles       *roleInternal.RoleService
		db          *database.DB
		settings    *settingsInternal.SettingsService
		cfg         *config.Config
		location    *time.Location

		OnEnvironmentHealthReschedule func(ctx context.Context)
		RunEnvironmentHealthNow       func(ctx context.Context) error
		activityMu                    sync.Mutex
	}

	JobServiceParams struct {
		fx.In

		DB               *database.DB
		LocalSettings    *settingsInternal.SettingsService
		Config           *config.Config
		Coordinator      *runs.Coordinator
		Roles            *roleInternal.RoleService
		LocalEnvironment *environmentInternal.EnvironmentService
		LocalActivity    *activityInternal.ActivityService
		Ctx              context.Context
		Scheduler        types.JobController
	}
)

func NewJobService(p JobServiceParams) *JobService {
	meter := otel.Meter(logging.InstrumentationName)
	runCount, runCountErr := meter.Int64Counter("arcane.job.runs",
		metric.WithDescription("Executed job runs by outcome"), metric.WithUnit("{run}"))
	runDuration, runDurationErr := meter.Float64Histogram("arcane.job.duration",
		metric.WithDescription("Job run duration by outcome"), metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(0.01, 0.05, 0.1, 0.5, 1, 5, 10, 30, 60, 120, 300, 600, 1800, 3600))
	activeRuns, activeRunsErr := meter.Int64UpDownCounter("arcane.job.active",
		metric.WithDescription("Job runs currently executing"), metric.WithUnit("{run}"))
	if err := errors.Join(runCountErr, runDurationErr, activeRunsErr); err != nil {
		otel.Handle(err)
	}

	service := &JobService{
		scheduler:    p.Scheduler,
		lifecycleCtx: p.Ctx,
		activity:     p.LocalActivity,
		runs:         p.Coordinator,
		remote:       remote.New(p.Coordinator, kvInternal.NewKVService(p.DB), p.LocalEnvironment),
		environment:  p.LocalEnvironment,
		roles:        p.Roles,
		db:           p.DB,
		settings:     p.LocalSettings,
		cfg:          p.Config,
		location:     p.Config.GetLocation(),
		runCount:     runCount,
		runDuration:  runDuration,
		activeRuns:   activeRuns,
	}
	p.Coordinator.SetExecutor(service.executeRun, service.reconcileRun)
	p.Coordinator.SetObserver(service)
	return service
}

func (s *JobService) GetJobSchedules(ctx context.Context) types.JobScheduleConfig {
	return types.JobScheduleConfig{
		EnvironmentHealthInterval:      s.settings.GetStringSetting(ctx, "environmentHealthInterval"),
		EventCleanupInterval:           s.settings.GetStringSetting(ctx, "eventCleanupInterval"),
		ExpiredSessionsCleanupInterval: s.settings.GetStringSetting(ctx, "expiredSessionsCleanupInterval"),
		AutoUpdateInterval:             s.settings.GetStringSetting(ctx, "autoUpdateInterval"),
		DockerClientRefreshInterval:    s.settings.GetStringSetting(ctx, "dockerClientRefreshInterval"),
		PollingInterval:                s.settings.GetStringSetting(ctx, "pollingInterval"),
		ScheduledPruneInterval:         s.settings.GetStringSetting(ctx, "scheduledPruneInterval"),
		VulnerabilityScanInterval:      s.settings.GetStringSetting(ctx, "vulnerabilityScanInterval"),
		ImageAutoPatchInterval:         s.settings.GetStringSetting(ctx, "imageAutoPatchInterval"),
		AutoHealInterval:               s.settings.GetStringSetting(ctx, "autoHealInterval"),
	}
}

func (s *JobService) UpdateJobSchedules(ctx context.Context, updates types.JobScheduleConfig, submitted map[string]bool) (types.JobScheduleConfig, error) {
	current := s.GetJobSchedules(ctx)

	fields := []struct {
		key     string
		current string
		update  string
	}{
		{
			key:     "environmentHealthInterval",
			current: current.EnvironmentHealthInterval,
			update:  updates.EnvironmentHealthInterval,
		},
		{
			key:     "eventCleanupInterval",
			current: current.EventCleanupInterval,
			update:  updates.EventCleanupInterval,
		},
		{
			key:     "expiredSessionsCleanupInterval",
			current: current.ExpiredSessionsCleanupInterval,
			update:  updates.ExpiredSessionsCleanupInterval,
		},
		{
			key:     "autoUpdateInterval",
			current: current.AutoUpdateInterval,
			update:  updates.AutoUpdateInterval,
		},
		{
			key:     "dockerClientRefreshInterval",
			current: current.DockerClientRefreshInterval,
			update:  updates.DockerClientRefreshInterval,
		},
		{
			key:     "pollingInterval",
			current: current.PollingInterval,
			update:  updates.PollingInterval,
		},
		{
			key:     "scheduledPruneInterval",
			current: current.ScheduledPruneInterval,
			update:  updates.ScheduledPruneInterval,
		},
		{
			key:     "vulnerabilityScanInterval",
			current: current.VulnerabilityScanInterval,
			update:  updates.VulnerabilityScanInterval,
		},
		{
			key:     "imageAutoPatchInterval",
			current: current.ImageAutoPatchInterval,
			update:  updates.ImageAutoPatchInterval,
		},
		{
			key:     "autoHealInterval",
			current: current.AutoHealInterval,
			update:  updates.AutoHealInterval,
		},
	}

	for _, field := range fields {
		if !submitted[field.key] || field.update == "" {
			continue
		}
		if _, err := schedule.Normalize(field.update, field.key); err != nil {
			return types.JobScheduleConfig{}, common.Classify(common.ErrValidation, &types.FieldError{Field: field.key, Err: fmt.Errorf("invalid cron expression for %s: %w", field.key, err)})
		}
	}

	changedKeys := make([]string, 0, len(fields))
	previousValues := make([]types.SettingUpdate, 0, len(fields))
	valuesToUpdate := make([]types.SettingUpdate, 0, len(fields))
	for _, field := range fields {
		if !submitted[field.key] || field.update == field.current {
			continue
		}
		changedKeys = append(changedKeys, field.key)
		previousValues = append(previousValues, types.SettingUpdate{Key: field.key, Value: field.current})
		valuesToUpdate = append(valuesToUpdate, types.SettingUpdate{Key: field.key, Value: field.update})
	}

	if len(valuesToUpdate) == 0 {
		return s.GetJobSchedules(ctx), nil
	}
	if err := s.settings.UpdateSettingValues(ctx, valuesToUpdate); err != nil {
		return types.JobScheduleConfig{}, fmt.Errorf("failed to update job schedules: %w", err)
	}

	if err := s.RescheduleJobsForSettingKeys(ctx, changedKeys); err != nil {
		return types.JobScheduleConfig{}, errors.Join(fmt.Errorf("failed to apply job schedule update: %w", err), func() error {
			if restoreErr := s.settings.UpdateSettingValues(ctx, previousValues); restoreErr != nil {
				return fmt.Errorf("failed to restore previous job schedules: %w", restoreErr)
			}
			if rescheduleErr := s.RescheduleJobsForSettingKeys(ctx, changedKeys); rescheduleErr != nil {
				return fmt.Errorf("failed to restore runtime job schedules: %w", rescheduleErr)
			}
			return nil
		}())
	}

	return s.GetJobSchedules(ctx), nil
}

func (s *JobService) RescheduleJobsForSettingKeys(ctx context.Context, changedKeys []string) error {
	var rescheduleErrors []error
	for jobID, jobMeta := range types.GetAllJobMetadata() {
		affected := slices.ContainsFunc([]string{jobMeta.SettingsKey, jobMeta.EnabledKey}, func(key string) bool {
			return key != "" && slices.Contains(changedKeys, key)
		})
		if !affected {
			continue
		}
		if s.cfg.AgentEnabled && jobMeta.ManagerOnly {
			slog.DebugContext(ctx, "Skipping manager-only job reschedule in agent mode", "job", jobID)
			continue
		}

		// environment-health fans out to per-environment dynamic jobs; delegate the
		// reschedule to environment.EnvironmentService instead of looking up a single job.
		if jobID == "environment-health" {
			if s.OnEnvironmentHealthReschedule == nil {
				rescheduleErrors = append(rescheduleErrors, errors.New("environment-health rescheduler not initialized"))
				continue
			}
			s.OnEnvironmentHealthReschedule(s.lifecycleCtx)
			continue
		}

		// Continuous bus watchers have no cron entry to reschedule; notify the
		// watcher so it re-reads its poll schedule instead.
		if jobMeta.IsContinuous {
			if jobID == "image-polling" {
				if err := s.settings.NotifySettingsChanges(s.lifecycleCtx, "pollingInterval"); err != nil {
					rescheduleErrors = append(rescheduleErrors, err)
				}
			}
			continue
		}

		job, ok := s.scheduler.GetJob(jobID)
		if !ok {
			rescheduleErrors = append(rescheduleErrors, fmt.Errorf("job %s not found in scheduler", jobID))
			continue
		}

		slog.DebugContext(ctx, "Processing job setting change", "job", jobID, "settingsKey", jobMeta.SettingsKey, "enabledKey", jobMeta.EnabledKey)
		if err := s.scheduler.AddJob(s.lifecycleCtx, job); err != nil {
			rescheduleErrors = append(rescheduleErrors, fmt.Errorf("reschedule job %s: %w", jobID, err))
			continue
		}

		runtimeState, ok := s.scheduler.GetJobRuntimeState(jobID)
		if !ok {
			rescheduleErrors = append(rescheduleErrors, fmt.Errorf("job %s has no runtime scheduler state", jobID))
			continue
		}

		conditional, isConditional := job.(types.ConditionalJob)
		expectedSchedule := kit.Ternary(isConditional && !conditional.ShouldSchedule(s.lifecycleCtx), "", job.Schedule(s.lifecycleCtx))
		if runtimeState.Schedule != expectedSchedule {
			rescheduleErrors = append(rescheduleErrors, fmt.Errorf("job %s runtime schedule %q does not match requested schedule %q", jobID, runtimeState.Schedule, expectedSchedule))
		}
	}

	return errors.Join(rescheduleErrors...)
}

func requiresLocalDocker(jobID string) bool {
	return slices.Contains([]string{
		"auto-update",
		"auto-patch",
		"auto-heal",
		"scheduled-prune",
		"vulnerability-scan",
		"image-polling",
		"docker-client-refresh",
		"filesystem-watcher",
	}, jobID)
}

func (s *JobService) ListJobs(ctx context.Context) (*types.JobListResponse, error) {
	allMetadata := types.GetAllJobMetadata()
	jobs := make([]types.JobStatus, 0, len(allMetadata))
	records, err := runtime.LoadRecords(ctx, s.runs, "0", nil)
	if err != nil {
		return nil, err
	}

	for _, jobMeta := range allMetadata {
		// Local Docker jobs do not run when local Docker is off, whatever the saved settings say.
		localDockerOff := !s.cfg.LocalDockerEnabled && requiresLocalDocker(jobMeta.ID)
		spec := func() string {
			switch {
			case localDockerOff:
				return ""
			// Continuous jobs with a settings key (image-polling) are event-driven but
			// also poll on that cron schedule, so surface the real expression.
			case jobMeta.IsContinuous && jobMeta.SettingsKey == "":
				return "continuous"
			case jobMeta.ID == "analytics-heartbeat":
				return "automatic (checked hourly; sent once per 24h)"
			case jobMeta.SettingsKey == "":
				return ""
			}
			return s.settings.GetStringSetting(ctx, jobMeta.SettingsKey)
		}()
		_, registered := s.scheduler.GetJob(jobMeta.ID)
		useRuntimeState := !localDockerOff && registered && (jobMeta.SettingsKey != "" || jobMeta.ID == "upgrade-log-cleanup") && jobMeta.ID != "environment-health"
		nextRun, nextRunErr := records.NextRun(ctx, jobMeta.ID)
		jobs = append(jobs, jobMeta.ToJobStatus(
			cmp.Or(kit.Ternary(useRuntimeState && nextRunErr == nil, records.ByJob[jobMeta.ID].Schedule, ""), spec),
			kit.Ternary(useRuntimeState, nextRun, func() *time.Time {
				if spec == "" || spec == "continuous" {
					return nil
				}
				sched, parseErr := cron.ParseStandard("CRON_TZ=" + s.location.String() + " " + spec)
				if parseErr != nil {
					return nil
				}
				return new(sched.Next(time.Now().In(s.location)))
			}()),
			!localDockerOff && (jobMeta.EnabledKey == "" || s.settings.GetBoolSetting(ctx, jobMeta.EnabledKey)),
			s.evaluatePrerequisites(ctx, jobMeta),
		))
	}

	statuses := runtime.ApplyStatuses(ctx, s.scheduler, "0", jobs, records)
	slices.SortFunc(statuses, func(left, right types.JobStatus) int {
		return strings.Compare(left.ID, right.ID)
	})

	return &types.JobListResponse{
		Jobs:        statuses,
		IsAgent:     s.cfg.AgentEnabled,
		DurableRuns: true,
		ObservedAt:  time.Now().UTC(),
		Timezone:    s.cfg.TimezoneName(),
	}, nil
}

func (s *JobService) evaluatePrerequisites(ctx context.Context, localMeta types.JobMetadata) []types.JobPrerequisite {
	prerequisites := make([]types.JobPrerequisite, 0, len(localMeta.Prerequisites))

	for _, prereq := range localMeta.Prerequisites {
		prerequisites = append(prerequisites, types.JobPrerequisite{
			SettingKey: prereq.SettingKey,
			Label:      prereq.Label,
			IsMet:      s.settings.GetBoolSetting(ctx, prereq.SettingKey),
		})
	}

	return prerequisites
}

func (s *JobService) ActivityID(run types.SchedulerRun) string {
	// A remotely delivered run already has a summary on its accepting manager.
	if run.Trigger == "remote" {
		return ""
	}
	if run.Trigger != "manual" &&
		!slices.Contains([]string{"auto-update", "auto-patch", "auto-heal", "scheduled-prune", "vulnerability-scan"}, run.JobID) &&
		!strings.HasPrefix(run.JobID, "gitops-sync:") && !strings.HasPrefix(run.JobID, "volume-backup:") && !strings.HasPrefix(run.JobID, "system-backup:") {
		return ""
	}
	return uuid.New().String()
}

func (s *JobService) SyncRunActivity(ctx context.Context, run types.SchedulerRun) error {
	s.activityMu.Lock()
	defer s.activityMu.Unlock()
	current, err := s.runs.Get(ctx, run.EnvironmentID, run.JobID, run.ID)
	if errors.Is(err, runs.ErrRunNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if current.ActivityID == "" {
		return nil
	}
	metadata, found := types.GetJobMetadata(current.JobID)
	return s.activity.SyncJobRun(ctx, runtime.ProjectRunOutcome(current), kit.Ternary(found, metadata.Name, current.JobID))
}

func (s *JobService) ReconcileStartupActivities(ctx context.Context, extraProtectedIDs ...string) error {
	records, err := s.runs.Records(ctx)
	if err != nil {
		return err
	}
	protected := append([]string(nil), extraProtectedIDs...)
	finished := map[string]types.SchedulerRun{}
	for _, record := range records {
		for _, run := range slices.Concat(record.Runs, slices.Collect(maps.Values(record.Receipts))) {
			if run.Status.Terminal() {
				if run.ActivityID != "" {
					finished[run.ActivityID] = runtime.ProjectRunOutcome(run)
				}
				continue
			}
			if run.ActivityID != "" {
				protected = append(protected, run.ActivityID)
			}
			if run.Outcome.ActivityID != "" {
				protected = append(protected, run.Outcome.ActivityID)
			}
			for _, target := range run.Outcome.Targets {
				if target.ActivityID != "" {
					protected = append(protected, target.ActivityID)
				}
			}
		}
	}
	if failInterruptedBackupsErr := s.activity.FailInterruptedBackups(ctx, protected...); failInterruptedBackupsErr != nil {
		return failInterruptedBackupsErr
	}
	if _, failStaleImageUpdateChecksErr := s.activity.FailStaleImageUpdateChecks(ctx); failStaleImageUpdateChecksErr != nil {
		return failStaleImageUpdateChecksErr
	}
	if _, resolveStaleAutoUpdateActivitiesErr := s.activity.ResolveStaleAutoUpdateActivities(ctx, protected...); resolveStaleAutoUpdateActivitiesErr != nil {
		return resolveStaleAutoUpdateActivitiesErr
	}
	if _, resolveOrphanedQueuedActivitiesErr := s.activity.ResolveOrphanedQueuedActivities(ctx, protected...); resolveOrphanedQueuedActivitiesErr != nil {
		return resolveOrphanedQueuedActivitiesErr
	}
	_, err = s.activity.ResolveOrphanedJobRuns(ctx, finished, protected...)
	return err
}

func (s *JobService) Submit(ctx context.Context, request types.SchedulerRequest) (types.SchedulerRun, error) {
	request = types.SchedulerRequest{ //exhaustruct:enforce
		RunID:            request.RunID,
		JobID:            request.JobID,
		EnvironmentID:    cmp.Or(request.EnvironmentID, "0"),
		Trigger:          request.Trigger,
		RequestedWithKey: request.RequestedWithKey,
		RequestedBy:      request.RequestedBy,
	}
	if request.EnvironmentID != "0" {
		if s.cfg.AgentEnabled {
			return types.SchedulerRun{}, errors.New("agents cannot queue work for another environment")
		}
		env, err := s.environment.GetEnvironmentByID(ctx, request.EnvironmentID)
		if err != nil {
			return types.SchedulerRun{}, err
		}
		if !env.Enabled {
			return types.SchedulerRun{}, errors.New("environment is disabled")
		}
		metadata, ok := types.GetJobMetadata(request.JobID)
		if !strings.HasPrefix(request.JobID, "gitops-sync:") && !strings.HasPrefix(request.JobID, "volume-backup:") && (!ok || metadata.ManagerOnly || !metadata.CanRunManually) {
			return types.SchedulerRun{}, errors.New("job is not remotely runnable")
		}
	} else if err := s.validateLocalJob(ctx, request.JobID); err != nil {
		return types.SchedulerRun{}, err
	}
	if err := s.authorizeRun(
		ctx,
		types.SchedulerRun{
			Trigger:          request.Trigger,
			RequestedBy:      request.RequestedBy,
			RequestedWithKey: request.RequestedWithKey,
			EnvironmentID:    request.EnvironmentID,
		},
	); err != nil {
		return types.SchedulerRun{}, err
	}
	return s.runs.Submit(ctx, request)
}

func (s *JobService) validateLocalJob(ctx context.Context, jobID string) error {
	if metadata, ok := types.GetJobMetadata(jobID); ok {
		if !metadata.CanRunManually {
			return errors.New("job cannot be run manually")
		}
		if s.cfg.AgentEnabled && metadata.ManagerOnly {
			return errors.New("job is manager-only")
		}
		if !s.cfg.LocalDockerEnabled && requiresLocalDocker(jobID) {
			return errors.New("job is disabled")
		}
		if metadata.EnabledKey != "" && !s.settings.GetBoolSetting(ctx, metadata.EnabledKey) {
			return errors.New("job is disabled")
		}
		if slices.ContainsFunc(s.evaluatePrerequisites(ctx, metadata), func(prereq types.JobPrerequisite) bool { return !prereq.IsMet }) {
			return errors.New("job prerequisites are not met")
		}
		if metadata.IsContinuous || jobID == "environment-health" {
			return nil
		}
	}
	job, ok := s.scheduler.GetJob(jobID)
	if !ok {
		return errors.New("job is not registered")
	}
	if conditional, localOk := job.(types.ConditionalJob); localOk && !conditional.ShouldSchedule(ctx) {
		return errors.New("job is disabled")
	}
	return nil
}

func (s *JobService) authorizeRun(ctx context.Context, run types.SchedulerRun) error {
	if run.RequestedBy == "" {
		if run.Trigger == "manual" && !s.cfg.AgentEnabled {
			return errors.New("requesting user unavailable")
		}
		return nil
	}
	permissions, err := s.roles.ResolveExecutionPermissions(ctx, run.RequestedBy, run.RequestedWithKey)
	if err != nil {
		return err
	}
	if !permissions.Allows(authz.PermJobsRun, run.EnvironmentID) {
		return errors.New("requesting user no longer has permission to run jobs")
	}
	return nil
}

func (s *JobService) executeRun(ctx context.Context, run types.SchedulerRun) (result types.SchedulerOutcome, runErr error) {
	// Entity-scoped jobs ("gitops-sync:<id>") share one span name and metric series per job type.
	jobType, _, _ := strings.Cut(run.JobID, ":")
	ctx, span := otel.Tracer(logging.InstrumentationName).Start(ctx, "job "+jobType, trace.WithAttributes(
		attribute.String("arcane.job.id", run.JobID),
		attribute.String("arcane.job.run_id", run.ID),
		attribute.String("arcane.environment.id", run.EnvironmentID),
	))
	jobAttr := attribute.String("arcane.job.id", jobType)
	started := time.Now()
	s.activeRuns.Add(ctx, 1, metric.WithAttributes(jobAttr))
	defer func() {
		outcomeAttr := attribute.String("arcane.job.outcome", string(result.Status))
		span.SetAttributes(outcomeAttr)
		logging.EndSpan(span, runErr)
		// Record against a non-canceled context so shutdown-interrupted runs still count.
		metricCtx := context.WithoutCancel(ctx)
		attrs := metric.WithAttributes(jobAttr, outcomeAttr)
		s.activeRuns.Add(metricCtx, -1, metric.WithAttributes(jobAttr))
		s.runCount.Add(metricCtx, 1, attrs)
		s.runDuration.Record(metricCtx, time.Since(started).Seconds(), attrs)
	}()

	if err := s.authorizeRun(ctx, run); err != nil {
		return types.SchedulerOutcome{Status: types.RunStatusFailed}, err
	}
	if run.EnvironmentID != "0" {
		return s.remote.Deliver(ctx, run)
	}
	if requiresLocalDocker(run.JobID) ||
		strings.HasPrefix(run.JobID, "gitops-sync:") || strings.HasPrefix(run.JobID, "volume-backup:") || strings.HasPrefix(run.JobID, "system-backup:") {
		status, err := s.environment.TestConnection(ctx, "0")
		if errors.Is(err, common.ErrLocalDockerDisabled) {
			// Waiting would retry forever; local Docker stays off until the manager restarts.
			return types.SchedulerOutcome{Status: types.RunStatusCanceled, Message: "Local Docker is disabled"}, nil
		}
		if err != nil || status != "online" {
			return types.SchedulerOutcome{Status: types.RunStatusWaiting, Message: "Waiting for Docker"}, err
		}
	}
	ctx = s.runs.ExecutionContext(ctx, run, "")
	if run.JobID == "environment-health" && s.RunEnvironmentHealthNow != nil {
		return classifyOutcome(run.JobID, types.SchedulerOutcome{}, s.RunEnvironmentHealthNow(ctx))
	}
	if metadata, ok := types.GetJobMetadata(run.JobID); ok && metadata.IsContinuous {
		if err := s.validateLocalJob(ctx, run.JobID); err != nil {
			return types.SchedulerOutcome{Status: types.RunStatusCanceled}, err
		}
		return classifyOutcome(run.JobID, types.SchedulerOutcome{}, s.scheduler.RunBusWatcherNow(ctx, run.JobID))
	}
	job, ok := s.scheduler.GetJob(run.JobID)
	if !ok {
		return types.SchedulerOutcome{
			Status:  kit.Ternary(run.JobID == "auto-update" && run.AttemptCount > 1, types.RunStatusFailed, types.RunStatusCanceled),
			Message: "Job or target no longer exists",
		}, nil
	}
	if conditional, localOk := job.(types.ConditionalJob); localOk && !conditional.ShouldSchedule(ctx) {
		return types.SchedulerOutcome{
			Status:  kit.Ternary(run.JobID == "auto-update" && run.AttemptCount > 1, types.RunStatusFailed, types.RunStatusCanceled),
			Message: "Job is disabled",
		}, nil
	}
	outcome, err := job.Run(ctx)
	return classifyOutcome(run.JobID, outcome, err)
}

func classifyOutcome(jobID string, outcome types.SchedulerOutcome, err error) (types.SchedulerOutcome, error) {
	if resultErr, ok := errors.AsType[*types.SchedulerOutcomeError](err); ok {
		outcome = resultErr.Outcome
	}
	return types.SchedulerOutcome{ //exhaustruct:enforce
		Status: func() types.RunStatus {
			switch outcome.Status {
			case types.RunStatusNeedsAttention:
				return types.RunStatusFailed
			case types.RunStatusWaiting, types.RunStatusRetrying, types.RunStatusFailed, types.RunStatusPartial, types.RunStatusCanceled, types.RunStatusSkipped:
				return outcome.Status
			case types.RunStatusQueued, types.RunStatusRunning, types.RunStatusSucceeded:
			}
			var networkErr net.Error
			switch {
			case err == nil:
				return cmp.Or(outcome.Status, types.RunStatusSucceeded)
			case safeJob(jobID) && (errors.As(err, &networkErr) || errors.Is(err, context.DeadlineExceeded)):
				return types.RunStatusRetrying
			case outcome.Status == "" || outcome.Status == types.RunStatusSucceeded:
				return types.RunStatusFailed
			}
			return outcome.Status
		}(),
		Message:    outcome.Message,
		ActivityID: outcome.ActivityID,
		Targets:    outcome.Targets,
		Steps:      outcome.Steps,
	}, err
}

func safeJob(jobID string) bool {
	switch jobID {
	case "image-polling", "environment-health", "docker-client-refresh", "event-cleanup", "expired-sessions-cleanup", "activity-sweep", "upload-sessions-cleanup",
		"git-clone-scratch-cleanup", "analytics-heartbeat", "apns-outbox", "vulnerability-scan":
		return true
	}
	return strings.HasPrefix(jobID, "environment-health:")
}

func (s *JobService) reconcileRun(ctx context.Context, run types.SchedulerRun) (types.SchedulerOutcome, error) {
	if err := s.authorizeRun(ctx, run); err != nil {
		return types.SchedulerOutcome{Status: types.RunStatusFailed}, err
	}
	if run.EnvironmentID != "0" {
		return s.executeRun(ctx, run)
	}
	if job, ok := s.scheduler.GetJob(run.JobID); ok {
		if reconciler, localOk := job.(types.SchedulerReconciler); localOk {
			return reconciler.Reconcile(s.runs.ExecutionContext(ctx, run, ""), run)
		}
	}
	if safeJob(run.JobID) {
		return s.executeRun(ctx, run)
	}
	var activityIDs []string
	for _, target := range run.Outcome.Targets {
		if run.JobID != "auto-update" && target.Status != types.RunStatusSucceeded && target.Status != types.RunStatusSkipped && target.ActivityID != "" {
			activityIDs = append(activityIDs, target.ActivityID)
		}
	}
	var records []activityInternal.Activity
	if len(activityIDs) > 0 {
		if err := s.db.WithContext(ctx).Select("id", "status").Where("id IN ?", activityIDs).Find(&records).Error; err != nil {
			return types.SchedulerOutcome{Status: types.RunStatusFailed}, err
		}
	}
	statusByID := make(map[string]types.ActivityStatus, len(records))
	for _, record := range records {
		statusByID[record.ID] = record.Status
	}
	// A successful activity proves only that target, never the entire batch.
	targets := make([]types.TargetOutcome, 0, len(run.Outcome.Targets))
	for index, target := range run.Outcome.Targets {
		if run.JobID == "auto-update" || target.Status == types.RunStatusSucceeded || target.Status == types.RunStatusSkipped {
			targets = append(targets, target)
			continue
		}
		if target.ActivityID == "" {
			return types.SchedulerOutcome{
				Status:  types.RunStatusFailed,
				Message: "Interrupted operation has no confirmed outcome",
				Targets: slices.Concat(targets, run.Outcome.Targets[index:]),
			}, nil
		}
		status, found := statusByID[target.ActivityID]
		if !found {
			return types.SchedulerOutcome{Status: types.RunStatusFailed}, gorm.ErrRecordNotFound
		}
		if status != types.ActivityStatusSuccess {
			return types.SchedulerOutcome{
				Status:  types.RunStatusFailed,
				Message: "Interrupted operation has no confirmed completion",
				Targets: slices.Concat(targets, run.Outcome.Targets[index:]),
			}, nil
		}
		targets = append(targets, types.TargetOutcome{ //exhaustruct:enforce
			RecoveryData: target.RecoveryData,
			ResourceType: target.ResourceType,
			ID:           target.ID,
			Status:       types.RunStatusSucceeded,
			Message:      target.Message,
			ActivityID:   target.ActivityID,
		})
	}
	return types.SchedulerOutcome{
		Status:  types.RunStatusFailed,
		Message: "Interrupted operation has no confirmed completion",
		Targets: targets,
	}, nil
}

// Remote retries follow the delivery protocol and retain confirmed target progress.
func (s *JobService) RetryRun(ctx context.Context, environmentID, jobID, runID string) (types.SchedulerRun, error) {
	if environmentID != "0" {
		run, err := s.runs.Get(ctx, environmentID, jobID, runID)
		if errors.Is(err, runs.ErrRunNotFound) {
			return s.remote.MutateAgentRun(ctx, environmentID, jobID, runID, "retry")
		}
		if err != nil {
			return run, err
		}
		if authorizeRunErr := s.authorizeRun(ctx, run); authorizeRunErr != nil {
			return run, authorizeRunErr
		}
		return s.remote.RetryRun(ctx, run)
	}
	if err := s.validateLocalJob(ctx, jobID); err != nil {
		return types.SchedulerRun{}, err
	}
	run, err := s.runs.Get(ctx, environmentID, jobID, runID)
	if err != nil {
		return types.SchedulerRun{}, err
	}
	if job, ok := s.scheduler.GetJob(jobID); ok {
		if validator, localOk := job.(types.SchedulerRetryValidator); localOk {
			if validateRetryErr := validator.ValidateRetry(ctx, run); validateRetryErr != nil {
				return run, validateRetryErr
			}
		}
	}
	return s.runs.Retry(ctx, environmentID, jobID, runID)
}

func (s *JobService) ListRemoteJobs(ctx context.Context, environmentID string) (*types.JobListResponse, error) {
	catalog, err := s.remote.Catalog(ctx, environmentID)
	if err != nil {
		return nil, err
	}
	records, err := runtime.LoadRecords(ctx, s.runs, environmentID, catalog.Jobs)
	if err != nil {
		return nil, err
	}
	jobs := runtime.ApplyStatuses(ctx, s.scheduler, environmentID, catalog.Jobs, records)
	slices.SortFunc(jobs, func(left, right types.JobStatus) int { return strings.Compare(left.ID, right.ID) })
	return &types.JobListResponse{ //exhaustruct:enforce
		DurableRuns: catalog.DurableRuns,
		ObservedAt:  catalog.ObservedAt,
		Timezone:    catalog.Timezone,
		Offline:     catalog.Offline,
		Jobs:        jobs,
		IsAgent:     catalog.IsAgent,

		Environments:       nil,
		FailedEnvironments: nil,
	}, nil
}

func (s *JobService) AggregateJobs(ctx context.Context) (types.JobListResponse, error) {
	collection, err := httpx.CollectEnvironments[types.JobListResponse](ctx, nil)
	if err != nil {
		return types.JobListResponse{}, err
	}
	environments := make([]types.EnvironmentData[types.JobListResponse], 0, len(collection.Results))
	var observedAt time.Time
	durableRuns := len(collection.Results) > 0
	for _, result := range collection.Results {
		environments = append(environments, types.EnvironmentData[types.JobListResponse]{
			Environment: result.Environment,
			Data:        result.Value,
		})
		if result.Value.ObservedAt.After(observedAt) {
			observedAt = result.Value.ObservedAt
		}
		durableRuns = durableRuns && result.Value.DurableRuns
	}
	return types.JobListResponse{
		ObservedAt:         observedAt,
		DurableRuns:        durableRuns,
		Environments:       environments,
		FailedEnvironments: collection.Failures,
	}, nil
}

func (s *JobService) AggregateJobSchedules(ctx context.Context) (types.JobScheduleConfig, error) {
	collection, err := httpx.CollectEnvironments[types.JobScheduleConfig](ctx, nil)
	if err != nil {
		return types.JobScheduleConfig{}, err
	}
	environments := make([]types.EnvironmentData[types.JobScheduleConfig], 0, len(collection.Results))
	for _, result := range collection.Results {
		environments = append(environments, types.EnvironmentData[types.JobScheduleConfig]{
			Environment: result.Environment,
			Data:        result.Value,
		})
	}
	return types.JobScheduleConfig{
		Environments:       environments,
		FailedEnvironments: collection.Failures,
	}, nil
}

func (s *JobService) ListRuns(ctx context.Context, environmentID, jobID string, page, limit int) (types.SchedulerRunList, error) {
	if environmentID == "0" {
		result, err := s.runs.List(ctx, environmentID, jobID, page, limit)
		if err == nil && result.Total == 0 {
			err = s.requireJob(ctx, environmentID, jobID)
		}
		return result, err
	}
	merged, err := s.remote.Runs(ctx, environmentID, jobID)
	if err == nil && len(merged) == 0 {
		err = s.requireJob(ctx, environmentID, jobID)
	}
	if err != nil {
		return types.SchedulerRunList{}, err
	}
	localRuns := make([]types.SchedulerRun, 0, len(merged))
	for _, run := range merged {
		localRuns = append(localRuns, runtime.ProjectRunOutcome(run))
	}
	slices.SortFunc(localRuns, func(left, right types.SchedulerRun) int {
		if left.CreatedAt.Equal(right.CreatedAt) {
			return strings.Compare(left.ID, right.ID)
		}
		return right.CreatedAt.Compare(left.CreatedAt)
	})
	page = max(page, 1)
	limit = min(max(limit, 1), 100)
	start := kit.Ternary(page-1 <= len(localRuns)/limit, min((page-1)*limit, len(localRuns)), len(localRuns))
	return types.SchedulerRunList{
		Runs:  localRuns[start:min(start+limit, len(localRuns))],
		Total: len(localRuns),
		Page:  page,
		Limit: limit,
	}, nil
}

func (s *JobService) requireJob(ctx context.Context, environmentID, jobID string) error {
	if _, registered := s.scheduler.GetJob(jobID); registered && environmentID == "0" {
		return nil
	}
	catalog, err := func() (*types.JobListResponse, error) {
		if environmentID != "0" {
			return s.ListRemoteJobs(ctx, environmentID)
		}
		return s.ListJobs(ctx)
	}()
	if err != nil {
		return err
	}
	listed := slices.ContainsFunc(catalog.Jobs, func(job types.JobStatus) bool {
		return job.ID == jobID || slices.ContainsFunc(job.Children, func(child types.JobStatus) bool { return child.ID == jobID })
	})
	if listed || catalog.Offline {
		return nil
	}
	return runs.ErrJobNotFound
}

func (s *JobService) GetRun(ctx context.Context, environmentID, jobID, runID string) (types.SchedulerRun, error) {
	run, err := s.runs.Get(ctx, environmentID, jobID, runID)
	if environmentID == "0" || !errors.Is(err, runs.ErrRunNotFound) {
		return runtime.ProjectRunOutcome(run), err
	}
	run, err = s.remote.AgentRun(ctx, environmentID, jobID, runID)
	if err != nil {
		return types.SchedulerRun{}, err
	}
	return runtime.ProjectRunOutcome(run), nil
}

func (s *JobService) CancelRun(ctx context.Context, environmentID, jobID, runID string) (types.SchedulerRun, error) {
	_, err := s.runs.Get(ctx, environmentID, jobID, runID)
	if environmentID != "0" && errors.Is(err, runs.ErrRunNotFound) {
		return s.remote.MutateAgentRun(ctx, environmentID, jobID, runID, "cancel")
	}
	if err != nil {
		return types.SchedulerRun{}, err
	}
	return s.runs.Cancel(ctx, environmentID, jobID, runID)
}
