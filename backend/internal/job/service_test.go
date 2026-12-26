package job

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	"getarcane.dev/arcane/v3/internal/job/children/runtime"
	kvInternal "getarcane.dev/arcane/v3/internal/kv"
	roleInternal "getarcane.dev/arcane/v3/internal/role"
	"getarcane.dev/arcane/v3/internal/scheduler/runs"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	francistest "getarcane.dev/arcane/v3/pkg/francis/testing"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/types/v3"
)

type (
	fakeJobScheduler struct {
		jobs               map[string]types.SchedulerJob
		runtimeStates      map[string]types.JobRuntimeState
		rescheduled        []string
		rescheduleContexts []context.Context
		rescheduleErr      error
		busWatcherRuns     []string
		busWatcherContexts []context.Context
	}

	fakeJob struct {
		name string
	}
)

func setupSettingsTestDB(t *testing.T) *database.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&settingsInternal.SettingVariable{}, &kvInternal.KVEntry{}, &activityInternal.Activity{}, &activityInternal.ActivityMessage{}))
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	return &database.DB{DB: db}
}

func newSettingsServiceForTest(t testing.TB, ctx context.Context, db *database.DB) (*settingsInternal.SettingsService, error) {
	t.Helper()
	service, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    ctx,
		DB:     db,
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	if err == nil {
		t.Cleanup(func() { require.NoError(t, service.Stop(context.WithoutCancel(ctx))) })
	}
	return service, err
}

func newJobCoordinatorForTest(t *testing.T, db *database.DB) *runs.Coordinator {
	t.Helper()
	francisRuntime := francistest.New(t)
	coordinator := runs.New(kvInternal.NewKVService(db), francisRuntime.Service(), time.UTC)
	require.NoError(t, coordinator.Register(francisRuntime))
	return coordinator
}

func newJobServiceForTest(t *testing.T, ctx context.Context, db *database.DB, settingsService *settingsInternal.SettingsService, cfg *config.Config, scheduler types.JobController) *JobService {
	t.Helper()
	service := NewJobService(JobServiceParams{
		DB:            db,
		LocalSettings: settingsService,
		Config:        cfg,
		Coordinator:   newJobCoordinatorForTest(t, db),
		Roles:         roleInternal.NewRoleService(db),
		LocalEnvironment: environmentInternal.NewEnvironmentService(environmentInternal.EnvironmentServiceParams{
			DB:              db,
			SettingsService: settingsService,
		}),
		LocalActivity: activityInternal.NewActivityService(db, settingsService),
		Ctx:           ctx,
		Scheduler:     scheduler,
	})
	return service
}

func TestApplyRunStatusFollowsLatestExecution(t *testing.T) {
	now := time.Now().UTC()
	failed := types.SchedulerRun{
		ID:            "failed",
		EnvironmentID: "0",
		Status:        types.RunStatusFailed,
		CreatedAt:     now.Add(-time.Hour),
		UpdatedAt:     now,
		Outcome:       types.SchedulerOutcome{Status: types.RunStatusFailed, Message: "clone failed"},
	}
	succeeded := types.SchedulerRun{
		ID:            "succeeded",
		EnvironmentID: "0",
		Status:        types.RunStatusSucceeded,
		CreatedAt:     now.Add(-time.Minute),
		UpdatedAt:     now.Add(-time.Minute),
		FinishedAt:    new(now.Add(-time.Minute)),
	}
	for _, history := range [][]types.SchedulerRun{{failed, succeeded}, {succeeded, failed}} {
		status := runtime.ApplyRunStatus(types.JobStatus{LastRun: new(failed), LastError: failed.Outcome.Message}, history)
		require.Equal(t, succeeded.ID, status.LastRun.ID)
		require.Empty(t, status.LastError)
		require.Equal(t, "clone failed", history[0].Outcome.Message+history[1].Outcome.Message)
	}
	// An acknowledgement updates an old failure's revision, not its execution time.
	acknowledged := types.SchedulerRun{
		ID:            failed.ID,
		EnvironmentID: failed.EnvironmentID,
		Status:        failed.Status,
		CreatedAt:     failed.CreatedAt,
		UpdatedAt:     now.Add(time.Hour),
		Outcome:       failed.Outcome,
	}
	status := runtime.ApplyRunStatus(types.JobStatus{LastRun: new(succeeded)}, []types.SchedulerRun{acknowledged})
	require.Equal(t, succeeded.ID, status.LastRun.ID)
	require.Empty(t, status.LastError)
	// A real retry of the older run becomes the latest execution.
	retried := types.SchedulerRun{
		ID:            acknowledged.ID,
		EnvironmentID: acknowledged.EnvironmentID,
		Status:        acknowledged.Status,
		CreatedAt:     acknowledged.CreatedAt,
		UpdatedAt:     acknowledged.UpdatedAt,
		StartedAt:     new(now.Add(time.Second)),
		Outcome:       acknowledged.Outcome,
		Attempts:      []types.SchedulerAttempt{{Number: 2, StartedAt: now.Add(time.Second)}},
	}
	status = runtime.ApplyRunStatus(status, []types.SchedulerRun{retried})
	require.Equal(t, retried.ID, status.LastRun.ID)
	require.Equal(t, "clone failed", status.LastError)
	status = runtime.ApplyRunStatus(
		types.JobStatus{
			CurrentRun: &types.SchedulerRun{
				ID:            succeeded.ID,
				EnvironmentID: succeeded.EnvironmentID,
				Status:        types.RunStatusRunning,
				CreatedAt:     succeeded.CreatedAt,
				UpdatedAt:     succeeded.UpdatedAt,
				FinishedAt:    succeeded.FinishedAt,
			},
			LastRun:     status.LastRun,
			LastSuccess: status.LastSuccess,
			LastError:   status.LastError,
		},
		[]types.SchedulerRun{{
			ID:            succeeded.ID,
			EnvironmentID: succeeded.EnvironmentID,
			Status:        succeeded.Status,
			CreatedAt:     succeeded.CreatedAt,
			UpdatedAt:     now.Add(2 * time.Second),
			FinishedAt:    succeeded.FinishedAt,
		}},
	)
	require.Nil(t, status.CurrentRun)
	running := types.SchedulerRun{
		ID:            retried.ID,
		EnvironmentID: retried.EnvironmentID,
		Status:        types.RunStatusRunning,
		CreatedAt:     retried.CreatedAt,
		UpdatedAt:     now.Add(2 * time.Hour),
		StartedAt:     retried.StartedAt,
		Outcome:       retried.Outcome,
		Attempts:      retried.Attempts,
	}
	status = runtime.ApplyRunStatus(status, []types.SchedulerRun{running})
	require.Equal(t, running.ID, status.CurrentRun.ID)
	require.Empty(t, status.LastError)

	// A later manual failure stays visible while older work waits to retry.
	retrying := types.SchedulerRun{
		ID:            running.ID,
		EnvironmentID: running.EnvironmentID,
		Status:        types.RunStatusRetrying,
		CreatedAt:     running.CreatedAt,
		UpdatedAt:     running.UpdatedAt,
		StartedAt:     running.StartedAt,
		NextAttempt:   new(now.Add(time.Hour)),
		Outcome:       running.Outcome,
		Attempts:      running.Attempts,
	}
	manualFailure := types.SchedulerRun{
		ID:            "manual-failure",
		EnvironmentID: running.EnvironmentID,
		Status:        types.RunStatusFailed,
		CreatedAt:     now.Add(time.Minute),
		UpdatedAt:     running.UpdatedAt,
		Outcome:       types.SchedulerOutcome{Status: running.Outcome.Status, Message: "latest manual failure"},
	}
	laterSuccess := types.SchedulerRun{
		ID:            succeeded.ID,
		EnvironmentID: succeeded.EnvironmentID,
		Status:        succeeded.Status,
		CreatedAt:     now.Add(2 * time.Minute),
		UpdatedAt:     now.Add(2 * time.Second),
		FinishedAt:    succeeded.FinishedAt,
	}
	for _, history := range [][]types.SchedulerRun{{retrying, manualFailure}, {manualFailure, retrying}} {
		status = runtime.ApplyRunStatus(types.JobStatus{}, history)
		require.Equal(t, retrying.ID, status.CurrentRun.ID)
		require.Equal(t, manualFailure.ID, status.LastRun.ID)
		require.Equal(t, manualFailure.Outcome.Message, status.LastError)
		status = runtime.ApplyRunStatus(status, []types.SchedulerRun{laterSuccess})
		require.Empty(t, status.LastError)
	}

	cloneErr := errors.New("failed to clone repository: network is unreachable")
	outcome, runErr := classifyOutcome("gitops-sync:project", types.SchedulerOutcome{}, cloneErr)
	require.ErrorIs(t, runErr, cloneErr)
	require.Equal(t, types.RunStatusFailed, outcome.Status)
	outcome, runErr = classifyOutcome("environment-health:0", types.SchedulerOutcome{}, context.DeadlineExceeded)
	require.ErrorIs(t, runErr, context.DeadlineExceeded)
	require.Equal(t, types.RunStatusRetrying, outcome.Status)
	outcome, runErr = classifyOutcome("auto-update", types.SchedulerOutcome{Status: types.RunStatusPartial}, cloneErr)
	require.ErrorIs(t, runErr, cloneErr)
	require.Equal(t, types.RunStatusPartial, outcome.Status)
}

func TestJobService_UpdateJobSchedules_UsesLifecycleContextForReschedule(t *testing.T) {
	ctx := t.Context()
	db := setupSettingsTestDB(t)

	settingsSvc, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)

	type lifecycleContextKey struct{}
	lifecycleCtx := context.WithValue(t.Context(), lifecycleContextKey{}, true)
	requestCtx, cancelRequest := context.WithCancel(t.Context())

	fakeScheduler := newFakeJobScheduler("auto-update")
	jobSvc := newJobServiceForTest(t, lifecycleCtx, db, settingsSvc, &config.Config{}, fakeScheduler)

	_, err = jobSvc.UpdateJobSchedules(requestCtx, types.JobScheduleConfig{
		AutoUpdateInterval: "*/10 * * * *",
	}, map[string]bool{"autoUpdateInterval": true})
	require.NoError(t, err)

	cancelRequest()

	require.Len(t, fakeScheduler.rescheduleContexts, 1)
	require.NoError(t, fakeScheduler.rescheduleContexts[0].Err())
	require.Equal(t, true, fakeScheduler.rescheduleContexts[0].Value(lifecycleContextKey{}))
}

func TestJobService_UpdateJobSchedules_RejectsInvalidCronWithoutChangingSetting(t *testing.T) {
	ctx := t.Context()
	db := setupSettingsTestDB(t)

	settingsSvc, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)
	require.NoError(t, settingsSvc.LoadDatabaseSettings(ctx))

	fakeScheduler := newFakeJobScheduler()
	jobSvc := newJobServiceForTest(t, ctx, db, settingsSvc, &config.Config{}, fakeScheduler)

	_, err = jobSvc.UpdateJobSchedules(ctx, types.JobScheduleConfig{
		PollingInterval: "not a cron expression",
	}, map[string]bool{"pollingInterval": true})
	require.ErrorContains(t, err, "invalid cron expression for pollingInterval")
	require.Equal(t, "0 * * * *", settingsSvc.GetStringSetting(ctx, "pollingInterval"))
	require.Empty(t, fakeScheduler.rescheduled)
}

func TestJobService_UpdateJobSchedules_RestoresPreviousScheduleWhenRescheduleFails(t *testing.T) {
	ctx := t.Context()
	db := setupSettingsTestDB(t)

	settingsSvc, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)
	require.NoError(t, settingsSvc.LoadDatabaseSettings(ctx))

	fakeScheduler := &fakeJobScheduler{
		jobs:          map[string]types.SchedulerJob{"auto-update": fakeJob{name: "auto-update"}},
		runtimeStates: map[string]types.JobRuntimeState{},
		rescheduleErr: errors.New("scheduler unavailable"),
	}
	jobSvc := newJobServiceForTest(t, ctx, db, settingsSvc, &config.Config{}, fakeScheduler)

	_, err = jobSvc.UpdateJobSchedules(ctx, types.JobScheduleConfig{
		AutoUpdateInterval: "0 8 * * *",
	}, map[string]bool{"autoUpdateInterval": true})
	require.ErrorContains(t, err, "scheduler unavailable")
	require.Equal(t, "0 0 * * *", settingsSvc.GetStringSetting(ctx, "autoUpdateInterval"))

	var persisted settingsInternal.SettingVariable
	require.NoError(t, db.WithContext(ctx).First(&persisted, "key = ?", "autoUpdateInterval").Error)
	require.Equal(t, "0 0 * * *", persisted.Value)
}

func newFakeJobScheduler(jobIDs ...string) *fakeJobScheduler {
	jobs := make(map[string]types.SchedulerJob, len(jobIDs))
	for _, jobID := range jobIDs {
		jobs[jobID] = fakeJob{name: jobID}
	}

	return &fakeJobScheduler{
		jobs:          jobs,
		runtimeStates: make(map[string]types.JobRuntimeState),
	}
}

func (s *fakeJobScheduler) GetJob(jobID string) (types.SchedulerJob, bool) {
	job, ok := s.jobs[jobID]
	return job, ok
}

func (s *fakeJobScheduler) GetJobRuntimeState(jobID string) (types.JobRuntimeState, bool) {
	state, ok := s.runtimeStates[jobID]
	return state, ok
}

func (s *fakeJobScheduler) AddJob(ctx context.Context, job types.SchedulerJob) error {
	s.rescheduled = append(s.rescheduled, job.Name())
	s.rescheduleContexts = append(s.rescheduleContexts, ctx)
	if s.rescheduleErr != nil {
		return s.rescheduleErr
	}

	s.runtimeStates[job.Name()] = types.JobRuntimeState{
		Schedule:  job.Schedule(ctx),
		Scheduled: true,
	}
	return nil
}

func (s *fakeJobScheduler) RunBusWatcherNow(ctx context.Context, watcherID string) error {
	s.busWatcherRuns = append(s.busWatcherRuns, watcherID)
	s.busWatcherContexts = append(s.busWatcherContexts, ctx)
	return nil
}

func (j fakeJob) Name() string {
	return j.name
}

func (j fakeJob) Schedule(context.Context) string {
	return "0 0 * * *"
}

func (j fakeJob) Run(context.Context) (types.SchedulerOutcome, error) {
	return types.SchedulerOutcome{Status: types.RunStatusSucceeded}, nil
}

func jobScopeContext(t *testing.T, bodies map[string]any) context.Context {
	t.Helper()
	return httpx.WithEnvironmentScope(t.Context(), &httpx.EnvironmentScope{
		IDs:     []string{"a", "b", "c"},
		Request: httptest.NewRequest(http.MethodGet, "/api/agents/a,b,c/jobs", http.NoBody),
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, ok := bodies[strings.Split(strings.TrimPrefix(r.URL.Path, "/api/agents/"), "/")[0]]
			if !ok {
				w.WriteHeader(http.StatusBadGateway)
				_, _ = w.Write([]byte(`{"detail":"environment offline"}`))
				return
			}
			_ = json.MarshalWrite(w, body)
		}),
		Resolve: func(_ context.Context, id string) (types.EnvironmentRef, error) {
			return types.EnvironmentRef{ID: id, Name: "Env " + id}, nil
		},
	})
}

func TestJobService_AggregateJobsKeepsEnvironmentBreakdown(t *testing.T) {
	older := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	newer := older.Add(time.Hour)
	ctx := jobScopeContext(t, map[string]any{
		"a": types.JobListResponse{
			Jobs:        []types.JobStatus{{ID: "prune"}},
			ObservedAt:  older,
			DurableRuns: true,
		},
		"b": types.JobListResponse{
			Jobs:        []types.JobStatus{{ID: "auto-heal"}},
			ObservedAt:  newer,
			DurableRuns: false,
		},
	})

	body, err := (&JobService{}).AggregateJobs(ctx)
	require.NoError(t, err)

	require.Empty(t, body.Jobs)
	require.True(t, body.ObservedAt.Equal(newer))
	require.False(t, body.DurableRuns)
	require.Len(t, body.Environments, 2)
	byEnvironment := map[string][]types.JobStatus{}
	for _, environment := range body.Environments {
		byEnvironment[environment.Environment.ID] = environment.Data.Jobs
	}
	require.Equal(t, "prune", byEnvironment["a"][0].ID)
	require.Equal(t, "auto-heal", byEnvironment["b"][0].ID)
	require.Equal(t, []types.EnvironmentFailure{{Environment: types.EnvironmentRef{ID: "c", Name: "c"}, Message: "environment offline"}}, body.FailedEnvironments)
}
