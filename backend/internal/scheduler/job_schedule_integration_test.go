package scheduler

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	jobInternal "getarcane.dev/arcane/v3/internal/job"
	kvInternal "getarcane.dev/arcane/v3/internal/kv"
	roleInternal "getarcane.dev/arcane/v3/internal/role"
	"getarcane.dev/arcane/v3/internal/scheduler/runs"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	francistest "getarcane.dev/arcane/v3/pkg/francis/testing"
	"getarcane.dev/types/v3"
)

func TestDeprecatedImagePollingSchedulePersistsWithoutRuntimeJob(t *testing.T) {
	ctx := t.Context()
	databasePath := filepath.Join(t.TempDir(), "arcane.db")
	db, settingsService := openJobScheduleTestDatabase(t, ctx, databasePath)

	appConfig := &config.Config{Timezone: "UTC", LocalDockerEnabled: true}
	lifecycleCtx, cancelLifecycle := context.WithCancel(t.Context())
	jobScheduler := newJobSchedulerForTest(t, lifecycleCtx, appConfig.GetLocation())

	jobRuntime := francistest.New(t)
	jobCoordinator := runs.New(kvInternal.NewKVService(db), jobRuntime.Service(), appConfig.GetLocation())
	require.NoError(t, jobCoordinator.Register(jobRuntime))
	francistest.Start(t, jobRuntime)
	jobService := jobInternal.NewJobService(jobInternal.JobServiceParams{
		DB:            db,
		LocalSettings: settingsService,
		Config:        appConfig,
		Coordinator:   jobCoordinator,
		Roles:         roleInternal.NewRoleService(db),
		LocalEnvironment: environmentInternal.NewEnvironmentService(environmentInternal.EnvironmentServiceParams{
			DB: db,
		}),
		LocalActivity: activityInternal.NewActivityService(db, settingsService),
		Ctx:           lifecycleCtx,
		Scheduler:     jobScheduler,
	})
	require.NoError(t, jobScheduler.StartScheduler(t.Context()))

	_, ok := jobScheduler.GetJobRuntimeState("image-polling")
	require.False(t, ok)
	require.Empty(t, jobScheduler.ListRegisteredJobs())

	requestedSchedule := "0 8 * * *"
	updatedSchedules, err := jobService.UpdateJobSchedules(ctx, types.JobScheduleConfig{
		PollingInterval: requestedSchedule,
	}, map[string]bool{"pollingInterval": true})
	require.NoError(t, err)
	require.Equal(t, requestedSchedule, updatedSchedules.PollingInterval)

	var persisted settingsInternal.SettingVariable
	require.NoError(t, db.WithContext(ctx).First(&persisted, "key = ?", "pollingInterval").Error)
	require.Equal(t, requestedSchedule, persisted.Value)
	require.Equal(t, requestedSchedule, settingsService.GetStringSetting(ctx, "pollingInterval"))

	_, ok = jobScheduler.GetJobRuntimeState("image-polling")
	require.False(t, ok)
	require.Empty(t, jobScheduler.ListRegisteredJobs())

	jobs, err := jobService.ListJobs(ctx)
	require.NoError(t, err)
	imagePollingStatus := findJobStatus(t, jobs, "image-polling")
	require.Equal(t, requestedSchedule, imagePollingStatus.Schedule)
	require.NotNil(t, imagePollingStatus.NextRun)
	require.True(t, imagePollingStatus.IsContinuous)
	require.Equal(t, "pollingInterval", imagePollingStatus.SettingsKey)

	cancelLifecycle()
	require.NoError(t, stopJobSchedulerForTest(t.Context(), jobScheduler))
	closeJobScheduleTestDatabase(t, db)

	restartDB, restartSettingsService := openJobScheduleTestDatabase(t, ctx, databasePath)
	restartLifecycleCtx, cancelRestartLifecycle := context.WithCancel(t.Context())
	restartScheduler := newJobSchedulerForTest(t, restartLifecycleCtx, appConfig.GetLocation())
	restartRuntime := francistest.New(t)
	restartCoordinator := runs.New(kvInternal.NewKVService(restartDB), restartRuntime.Service(), appConfig.GetLocation())
	require.NoError(t, restartCoordinator.Register(restartRuntime))
	francistest.Start(t, restartRuntime)
	restartJobService := jobInternal.NewJobService(jobInternal.JobServiceParams{
		DB:            restartDB,
		LocalSettings: restartSettingsService,
		Config:        appConfig,
		Coordinator:   restartCoordinator,
		Roles:         roleInternal.NewRoleService(restartDB),
		LocalEnvironment: environmentInternal.NewEnvironmentService(environmentInternal.EnvironmentServiceParams{
			DB: restartDB,
		}),
		LocalActivity: activityInternal.NewActivityService(restartDB, restartSettingsService),
		Ctx:           restartLifecycleCtx,
		Scheduler:     restartScheduler,
	})
	require.NoError(t, restartScheduler.StartScheduler(t.Context()))
	t.Cleanup(func() {
		cancelRestartLifecycle()
		require.NoError(t, stopJobSchedulerForTest(context.WithoutCancel(t.Context()), restartScheduler))
		closeJobScheduleTestDatabase(t, restartDB)
	})

	_, ok = restartScheduler.GetJobRuntimeState("image-polling")
	require.False(t, ok)
	require.Empty(t, restartScheduler.ListRegisteredJobs())
	require.Equal(t, requestedSchedule, restartSettingsService.GetStringSetting(ctx, "pollingInterval"))

	restartedJobs, err := restartJobService.ListJobs(ctx)
	require.NoError(t, err)
	require.Equal(t, requestedSchedule, findJobStatus(t, restartedJobs, "image-polling").Schedule)

	require.NoError(t, restartSettingsService.SetBoolSetting(ctx, "pollingEnabled", false))
	disabledSchedule := "0 9 * * *"
	_, err = restartJobService.UpdateJobSchedules(ctx, types.JobScheduleConfig{PollingInterval: disabledSchedule}, map[string]bool{"pollingInterval": true})
	require.NoError(t, err)

	_, ok = restartScheduler.GetJobRuntimeState("image-polling")
	require.False(t, ok)
	require.Empty(t, restartScheduler.ListRegisteredJobs())

	disabledJobs, err := restartJobService.ListJobs(ctx)
	require.NoError(t, err)
	disabledStatus := findJobStatus(t, disabledJobs, "image-polling")
	require.False(t, disabledStatus.Enabled)
	require.Equal(t, disabledSchedule, disabledStatus.Schedule)
}

func openJobScheduleTestDatabase(t *testing.T, ctx context.Context, databasePath string) (*database.DB, *settingsInternal.SettingsService) {
	t.Helper()

	gormDB, err := gorm.Open(sqlite.Open(databasePath), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	require.NoError(t, gormDB.AutoMigrate(&settingsInternal.SettingVariable{}, &kvInternal.KVEntry{}))

	db := &database.DB{DB: gormDB}
	settingsService, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)
	require.NoError(t, settingsService.LoadDatabaseSettings(ctx))

	return db, settingsService
}

func closeJobScheduleTestDatabase(t *testing.T, db *database.DB) {
	t.Helper()

	sqlDB, err := db.DB.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())
}

func findJobStatus(t *testing.T, jobs *types.JobListResponse, jobID string) types.JobStatus {
	t.Helper()

	for _, job := range jobs.Jobs {
		if job.ID == jobID {
			return job
		}
	}
	require.FailNowf(t, "unexpected failure", "job %q not found", jobID)
	return types.JobStatus{}
}
