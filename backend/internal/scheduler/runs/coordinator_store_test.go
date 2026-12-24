package runs

import (
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"

	"getarcane.dev/types/v3"
)

func benchmarkRun(index int, created time.Time) types.SchedulerRun {
	attempts := make([]types.SchedulerAttempt, 0, 20)
	targets := make([]types.TargetOutcome, 0, 10)
	for target := range 10 {
		targets = append(targets, types.TargetOutcome{
			ResourceType: "container",
			ID:           fmt.Sprintf("target-%d-%d", index, target),
			Status:       types.RunStatusSucceeded,
			Message:      "updated",
		})
	}
	for attempt := range 20 {
		attempts = append(attempts, types.SchedulerAttempt{
			StartedAt:  created,
			FinishedAt: new(created),
			Outcome: types.SchedulerOutcome{
				Status:  types.RunStatusSucceeded,
				Message: "attempt finished",
				Targets: targets,
			},
			Number: attempt + 1,
		})
	}
	id := fmt.Sprintf("run-%03d", index)
	return types.SchedulerRun{
		CreatedAt:             created,
		UpdatedAt:             created,
		FinishedAt:            new(created),
		ActivityEnvironmentID: "0",
		ActivityID:            id,
		ID:                    id,
		JobID:                 "bench",
		EnvironmentID:         "0",
		Trigger:               "scheduled",
		Status:                types.RunStatusSucceeded,
		Outcome: types.SchedulerOutcome{
			Status:  types.RunStatusSucceeded,
			Targets: targets,
		},
		Attempts:     attempts,
		AttemptCount: 20,
	}
}

func benchmarkState(runs, receipts int) types.SchedulerCoordinatorState {
	created := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	record := types.SchedulerQueueRecord{
		Receipts:      make(map[string]types.SchedulerRun, receipts),
		JobID:         "bench",
		EnvironmentID: "0",
		Schedule:      "@every 5m",
	}
	for index := range runs {
		record.Runs = append(record.Runs, benchmarkRun(index, created))
	}
	for index := range receipts {
		run := benchmarkRun(runs+index, created)
		record.Receipts[run.ID] = types.SchedulerRun{
			CreatedAt:             run.CreatedAt,
			UpdatedAt:             run.UpdatedAt,
			ActivityEnvironmentID: run.ActivityEnvironmentID,
			ActivityID:            run.ActivityID,
			ID:                    run.ID,
			JobID:                 run.JobID,
			EnvironmentID:         run.EnvironmentID,
			Trigger:               "manual",
			Status:                run.Status,
		}
	}
	return types.SchedulerCoordinatorState{Record: record, Revision: 1}
}

func TestPrepareMutationMarksOnlyChangedActivity(t *testing.T) {
	q := &Coordinator{}
	state := benchmarkState(3, 2)
	state.Record.Runs[1].Status = types.RunStatusRunning
	unchanged := state.Record.Runs[0].UpdatedAt
	finished := unchanged.Add(time.Minute)
	explicit := unchanged.Add(2 * time.Minute)
	require.NoError(t, q.prepareMutation(&state, "0", "bench", func(record *types.SchedulerQueueRecord) error {
		record.Runs[1].Attempts[19].FinishedAt = &finished
		record.Runs[2].Status = types.RunStatusFailed
		record.Runs[2].UpdatedAt = explicit
		return nil
	}))
	require.Equal(t, []string{"run-001", "run-002"}, slices.Sorted(maps.Keys(state.PendingActivitySync)))
	require.True(t, state.Record.Runs[1].UpdatedAt.After(unchanged))
	require.Equal(t, state.Record.Runs[1].UpdatedAt, state.PendingActivitySync["run-001"])
	require.Equal(t, explicit, state.Record.Runs[2].UpdatedAt)
	require.Equal(t, explicit, state.PendingActivitySync["run-002"])
	require.Equal(t, unchanged, state.Record.Runs[0].UpdatedAt)
}

func TestPrepareMutationRestoresPendingRuns(t *testing.T) {
	q := &Coordinator{}
	state := benchmarkState(3, 0)
	state.Record.Runs[0].Status = types.RunStatusRunning
	state.PendingActivitySync = map[string]time.Time{
		"run-000": state.Record.Runs[0].UpdatedAt,
		"run-001": state.Record.Runs[1].UpdatedAt,
	}
	require.NoError(t, q.prepareMutation(&state, "0", "bench", func(record *types.SchedulerQueueRecord) error {
		record.Runs[0].Status = types.RunStatusSucceeded
		record.Runs = record.Runs[2:]
		return nil
	}))
	require.Len(t, state.Record.Runs, 2)
	require.Equal(t, "run-000", state.Record.Runs[0].ID)
	require.Equal(t, types.RunStatusRunning, state.Record.Runs[0].Status)
	require.Equal(t, "run-002", state.Record.Runs[1].ID)
	require.Equal(t, []string{"run-000"}, slices.Sorted(maps.Keys(state.PendingActivitySync)))
}

func TestPruneRunsCompactsOlderSucceededRuns(t *testing.T) {
	q := &Coordinator{}
	state := benchmarkState(retainedRuns+5, 0)
	failed := retainedRuns - detailedRuns - 2
	state.Record.Runs[failed].Status = types.RunStatusFailed
	require.NoError(t, q.prepareMutation(&state, "0", "bench", func(record *types.SchedulerQueueRecord) error {
		require.True(t, pruneRuns(record, time.Now().UTC()))
		return nil
	}))
	runs := state.Record.Runs
	require.Len(t, runs, retainedRuns)
	for index, run := range runs {
		detailed := index >= len(runs)-detailedRuns || run.Status == types.RunStatusFailed
		require.Equal(t, detailed, run.Attempts != nil, run.ID)
		require.Equal(t, detailed, run.Outcome.Targets != nil, run.ID)
	}
	require.Empty(t, state.PendingActivitySync)
}
