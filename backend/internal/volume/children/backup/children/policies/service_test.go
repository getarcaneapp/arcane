package policies

import (
	"context"
	"testing"

	"github.com/go-openapi/testify/v2/require"

	backupInternal "getarcane.dev/arcane/v3/internal/backup"
	databaseTesting "getarcane.dev/arcane/v3/internal/database/testing"
	destinationInternal "getarcane.dev/arcane/v3/internal/destination"
	"getarcane.dev/types/v3"
)

type (
	volumeBackupPolicyScheduler struct {
		jobs      map[string]types.SchedulerJob
		submitted []types.SchedulerRequest
	}
)

func noLatestRun(context.Context, string) (*types.VolumeBackupEntry, error) {
	return nil, nil
}

func (s *volumeBackupPolicyScheduler) AddJob(_ context.Context, job types.SchedulerJob) error {
	s.jobs[job.Name()] = job
	return nil
}

func (s *volumeBackupPolicyScheduler) RemoveJob(_ context.Context, name string) {
	delete(s.jobs, name)
}

func (s *volumeBackupPolicyScheduler) HasJob(name string) bool {
	_, ok := s.jobs[name]
	return ok
}

func TestVolumeBackupPolicy_UpdateRegistersIndependentJobsAndSettings(t *testing.T) {
	db := databaseTesting.New(t)
	jobScheduler := &volumeBackupPolicyScheduler{jobs: make(map[string]types.SchedulerJob)}
	service := NewService(Dependencies{
		Policies: backupInternal.NewPolicies(db),
		RemoteDestinations: destinationInternal.NewRemoteDestinationService(destinationInternal.RemoteDestinationServiceParams{
			DB:                    db,
			CheckRemoteReferences: func(context.Context, string) error { return nil },
		}),
		LatestRun: noLatestRun,
		Ctx:       t.Context(),
		Scheduler: jobScheduler,
	})

	collection, err := service.UpdateBackupPolicies(t.Context(), "app-data", []types.UpdateBackupPolicy{
		{Enabled: true, Schedule: "*/15 * * * *", RetentionCount: 5, StopContainers: true, LocalEnabled: true},
		{Enabled: true, Schedule: "0 2 * * *", RetentionCount: 30, LocalEnabled: true},
	})
	require.NoError(t, err)
	require.Len(t, collection.Policies, 2)
	require.Equal(t, 5, collection.Policies[0].RetentionCount)
	require.True(t, collection.Policies[0].StopContainers)
	require.Equal(t, 30, collection.Policies[1].RetentionCount)
	require.Len(t, jobScheduler.jobs, 2)

	firstID := collection.Policies[0].ID
	collection, err = service.UpdateBackupPolicies(t.Context(), "app-data", []types.UpdateBackupPolicy{{
		ID: firstID, Schedule: "*/30 * * * *", RetentionCount: 9, LocalEnabled: true,
	}})
	require.NoError(t, err)
	require.Len(t, collection.Policies, 1)
	require.Equal(t, firstID, collection.Policies[0].ID)
	require.Equal(t, 9, collection.Policies[0].RetentionCount)
	require.Empty(t, jobScheduler.jobs)
}

func (s *volumeBackupPolicyScheduler) Submit(_ context.Context, request types.SchedulerRequest) (types.SchedulerRun, error) {
	s.submitted = append(s.submitted, request)
	return types.SchedulerRun{ID: request.RunID, JobID: request.JobID, EnvironmentID: request.EnvironmentID, Status: types.RunStatusQueued}, nil
}
