package runs

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"hash/maphash"
	"maps"
	"math/rand/v2"
	"slices"
	"time"
	"uuid"

	"github.com/italypaleale/francis/actor"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	kvInternal "getarcane.dev/arcane/v3/internal/kv"
	"getarcane.dev/types/v3"
)

const (
	queuePrefix  = "jobs."
	retainedRuns = 50
	detailedRuns = 10
)

var (
	compactableStatuses = []types.RunStatus{types.RunStatusSucceeded, types.RunStatusSkipped, types.RunStatusCanceled}

	ErrRunNotFound = errors.New("job run not found")
	ErrJobNotFound = errors.New("job not found")
	ErrRunConflict = errors.New("job run state changed")
)

func (q *Coordinator) mutate(ctx context.Context, environmentID, jobID string, change func(*types.SchedulerQueueRecord) error, runIDs ...string) error {
	id := kit.SHA256Hex(environmentID + "\x00" + jobID)
	q.runtime.NameActor(id, jobID+"@"+environmentID)
	for attempt := range 20 {
		if attempt > 0 {
			delay := 5 * time.Millisecond << min(attempt-1, 5)
			timer := time.NewTimer(delay/2 + rand.N(delay/2))
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
		swapped, err := func() (bool, error) {
			defer q.mutations.Lock(id)()
			var state types.SchedulerCoordinatorState
			if err := q.service.GetState(ctx, coordinatorType, id, &state); err != nil && !errors.Is(err, actor.ErrStateNotFound) {
				return false, err
			}
			if _, err := q.compactActivity(ctx, id, state.PendingActivitySync); err != nil {
				return false, err
			}
			if prepareMutationErr := q.prepareMutation(&state, environmentID, jobID, change, runIDs...); prepareMutationErr != nil {
				return false, prepareMutationErr
			}
			result, err := q.service.Invoke(ctx, coordinatorType, id, "replace", state)
			if err != nil {
				return false, err
			}
			var swapped bool
			decodeErr := result.Decode(&swapped)
			return swapped, decodeErr
		}()
		if err != nil || swapped {
			return err
		}
	}
	return common.Classify(common.ErrUnavailable, errors.New("job coordinator state is busy; retry mutation"))
}

func (q *Coordinator) prepareMutation(state *types.SchedulerCoordinatorState, environmentID, jobID string, change func(*types.SchedulerQueueRecord) error, runIDs ...string) error {
	normalizeRecordTimes(&state.Record)
	previousRuns := slices.Clone(state.Record.Runs[:kit.Ternary(len(state.PendingActivitySync) > 0, len(state.Record.Runs), 0)])
	var digest maphash.Hash
	previous, versions, err := snapshotRuns(state.Record, &digest, runIDs...)
	if err != nil {
		return err
	}
	if state.Record.JobID == "" {
		state.Record = types.SchedulerQueueRecord{JobID: jobID, EnvironmentID: environmentID}
	}
	if changeErr := change(&state.Record); changeErr != nil {
		return changeErr
	}
	preserveUnsyncedRuns(state, previousRuns)
	for i := range state.Record.Runs {
		if !q.associateActivity(&state.Record.Runs[i]) && len(runIDs) > 0 && !slices.Contains(runIDs, state.Record.Runs[i].ID) {
			continue
		}
		if markChangedActivityErr := markChangedActivity(state, &state.Record.Runs[i], previous, versions, &digest); markChangedActivityErr != nil {
			return markChangedActivityErr
		}
	}
	for id, run := range state.Record.Receipts {
		if !q.associateActivity(&run) && len(runIDs) > 0 && !slices.Contains(runIDs, id) {
			continue
		}
		if markChangedActivityErr2 := markChangedActivity(state, &run, previous, versions, &digest); markChangedActivityErr2 != nil {
			return markChangedActivityErr2
		}
		state.Record.Receipts[id] = run
	}
	pruneDispatches(state)
	return nil
}

func snapshotRuns(record types.SchedulerQueueRecord, digest *maphash.Hash, runIDs ...string) (map[string]uint64, map[string]time.Time, error) {
	digests := make(map[string]uint64, len(record.Runs)+len(record.Receipts))
	versions := make(map[string]time.Time, len(record.Runs)+len(record.Receipts))
	for _, runs := range [][]types.SchedulerRun{record.Runs, slices.Collect(maps.Values(record.Receipts))} {
		for _, run := range runs {
			versions[run.ID] = run.UpdatedAt
			if len(runIDs) > 0 && !slices.Contains(runIDs, run.ID) {
				continue
			}
			sum, err := activityDigest(digest, run)
			if err != nil {
				return nil, nil, err
			}
			digests[run.ID] = sum
		}
	}
	return digests, versions, nil
}

func preserveUnsyncedRuns(state *types.SchedulerCoordinatorState, previous []types.SchedulerRun) {
	retained := make(map[string]types.SchedulerRun, len(state.Record.Runs))
	for _, run := range state.Record.Runs {
		retained[run.ID] = run
	}
	restore := false
	for _, run := range previous {
		_, exists := retained[run.ID]
		if _, pending := state.PendingActivitySync[run.ID]; pending && !exists {
			// Activity projection must not extend completed run retention.
			if run.Status.Terminal() {
				if _, archived := state.Record.Receipts[run.ID]; !archived {
					delete(state.PendingActivitySync, run.ID)
				}
				continue
			}
			retained[run.ID] = run
			delete(state.Record.Receipts, run.ID)
			restore = true
		}
	}
	if !restore {
		return
	}
	// Keep history chronological when pending activity updates prevent pruning.
	runs := make([]types.SchedulerRun, 0, len(retained))
	for _, run := range previous {
		if current, exists := retained[run.ID]; exists {
			runs = append(runs, current)
			delete(retained, run.ID)
		}
	}
	for _, run := range state.Record.Runs {
		if _, exists := retained[run.ID]; exists {
			runs = append(runs, run)
		}
	}
	state.Record.Runs = runs
}

func pruneDispatches(state *types.SchedulerCoordinatorState) {
	attempts := make(map[string]int, len(state.Record.Runs))
	for _, run := range state.Record.Runs {
		attempts[run.ID] = run.AttemptCount
	}
	for key, intent := range state.Dispatches {
		attempt, retained := attempts[intent.RunID]
		if !retained || intent.Attempt < attempt-99 {
			delete(state.Dispatches, key)
		}
	}
}

func (q *Coordinator) Records(ctx context.Context) ([]types.SchedulerQueueRecord, error) {
	entries, err := listStates[struct{ Record types.SchedulerQueueRecord }](ctx, q.service, coordinatorType)
	if err != nil {
		return nil, err
	}
	records := make([]types.SchedulerQueueRecord, 0, len(entries))
	for _, entry := range entries {
		normalizeRecordTimes(&entry.State.Record)
		q.runtime.NameActor(entry.ActorID, entry.State.Record.JobID+"@"+entry.State.Record.EnvironmentID)
		records = append(records, entry.State.Record)
	}
	return records, nil
}

func (q *Coordinator) StoredRecords(ctx context.Context, environmentID string, jobIDs []string) ([]types.SchedulerQueueRecord, error) {
	records := []types.SchedulerQueueRecord{}
	cursor := ""
	for {
		page, err := q.service.ListStates(ctx, coordinatorType, &actor.ListStatesOpts{After: cursor, Limit: 100})
		if err != nil {
			return nil, fmt.Errorf("list job coordinator IDs: %w", err)
		}
		for _, jobID := range jobIDs {
			id := kit.SHA256Hex(environmentID + "\x00" + jobID)
			if !slices.ContainsFunc(page.States, func(state actor.StateInfo) bool { return state.ActorID == id }) {
				continue
			}
			record, recordErr := q.Record(ctx, environmentID, jobID)
			if recordErr != nil {
				return nil, recordErr
			}
			records = append(records, record)
		}
		cursor = page.AfterID()
		if cursor == "" {
			return records, nil
		}
	}
}

func (q *Coordinator) states(ctx context.Context) ([]types.SchedulerCoordinatorState, error) {
	entries, err := listStates[types.SchedulerCoordinatorState](ctx, q.service, coordinatorType)
	if err != nil {
		return nil, err
	}
	acknowledged, err := q.acknowledgements(ctx)
	if err != nil {
		return nil, err
	}
	states := make([]types.SchedulerCoordinatorState, 0, len(entries))
	for _, entry := range entries {
		normalizeRecordTimes(&entry.State.Record)
		dropAcknowledged(entry.State.PendingActivitySync, acknowledged[entry.ActorID])
		q.runtime.NameActor(entry.ActorID, entry.State.Record.JobID+"@"+entry.State.Record.EnvironmentID)
		states = append(states, entry.State)
	}
	return states, nil
}

func (q *Coordinator) summaries(ctx context.Context) ([]coordinatorSummary, error) {
	entries, err := listStates[coordinatorSummary](ctx, q.service, coordinatorType)
	if err != nil {
		return nil, err
	}
	var acknowledged map[string]map[string]time.Time
	if slices.ContainsFunc(entries, func(entry stateEntry[coordinatorSummary]) bool { return len(entry.State.PendingActivitySync) > 0 }) {
		if acknowledged, err = q.acknowledgements(ctx); err != nil {
			return nil, err
		}
	}
	summaries := make([]coordinatorSummary, 0, len(entries))
	for _, entry := range entries {
		dropAcknowledged(entry.State.PendingActivitySync, acknowledged[entry.ActorID])
		q.runtime.NameActor(entry.ActorID, entry.State.Record.JobID+"@"+entry.State.Record.EnvironmentID)
		summaries = append(summaries, entry.State)
	}
	return summaries, nil
}

func listStates[T any](ctx context.Context, service *actor.Service, actorType string) ([]stateEntry[T], error) {
	entries := []stateEntry[T]{}
	cursor := ""
	for {
		page, err := service.ListStates(ctx, actorType, &actor.ListStatesOpts{IncludeData: true, After: cursor, Limit: 100})
		if err != nil {
			return nil, fmt.Errorf("list job coordinator states: %w", err)
		}
		for _, entry := range page.States {
			var state T
			if decodeErr := entry.Data.Decode(&state); decodeErr != nil {
				return nil, fmt.Errorf("decode job coordinator %q: %w", entry.ActorID, decodeErr)
			}
			entries = append(entries, stateEntry[T]{State: state, ActorID: entry.ActorID})
		}
		cursor = page.AfterID()
		if cursor == "" {
			return entries, nil
		}
	}
}

func (q *Coordinator) Record(ctx context.Context, environmentID, jobID string) (types.SchedulerQueueRecord, error) {
	var state types.SchedulerCoordinatorState
	if err := q.service.GetState(ctx, coordinatorType, kit.SHA256Hex(environmentID+"\x00"+jobID), &state); err != nil && !errors.Is(err, actor.ErrStateNotFound) {
		return types.SchedulerQueueRecord{}, err
	}
	normalizeRecordTimes(&state.Record)
	return state.Record, nil
}

func (q *Coordinator) Get(ctx context.Context, environmentID, jobID, runID string) (types.SchedulerRun, error) {
	record, err := q.Record(ctx, environmentID, jobID)
	if err != nil {
		return types.SchedulerRun{}, err
	}
	for _, run := range record.Runs {
		if run.ID == runID {
			q.associateActivity(&run)
			return run, nil
		}
	}
	if run, ok := record.Receipts[runID]; ok {
		q.associateActivity(&run)
		return run, nil
	}
	return types.SchedulerRun{}, ErrRunNotFound
}

func (q *Coordinator) listRecords(ctx context.Context, environmentID, jobID string) ([]types.SchedulerQueueRecord, error) {
	if jobID == "" {
		return q.Records(ctx)
	}
	record, err := q.Record(ctx, environmentID, jobID)
	return []types.SchedulerQueueRecord{record}, err
}

func (q *Coordinator) List(ctx context.Context, environmentID, jobID string, page, limit int) (types.SchedulerRunList, error) {
	records, err := q.listRecords(ctx, environmentID, jobID)
	if err != nil {
		return types.SchedulerRunList{}, err
	}
	runs := []types.SchedulerRun{}
	for _, record := range records {
		if record.EnvironmentID == environmentID && (jobID == "" || record.JobID == jobID) {
			runs = append(runs, record.Runs...)
		}
	}
	slices.SortFunc(runs, func(a, b types.SchedulerRun) int { return b.CreatedAt.Compare(a.CreatedAt) })
	page = max(1, page)
	limit = min(100, max(1, limit))
	start := len(runs)
	if page-1 <= len(runs)/limit {
		start = min(len(runs), (page-1)*limit)
	}
	end := min(len(runs), start+limit)
	return types.SchedulerRunList{Runs: runs[start:end], Total: len(runs), Page: page, Limit: limit}, nil
}

func (q *Coordinator) UpdateRun(ctx context.Context, run types.SchedulerRun, change func(*types.SchedulerRun) error) error {
	wake := false
	err := q.mutate(ctx, run.EnvironmentID, run.JobID, func(record *types.SchedulerQueueRecord) error {
		for index := range record.Runs {
			if record.Runs[index].ID == run.ID {
				previous := record.Runs[index].Status
				if err := change(&record.Runs[index]); err != nil {
					return err
				}
				wake = previous != types.RunStatusQueued && record.Runs[index].Status == types.RunStatusQueued
				return nil
			}
		}
		if receipt, found := record.Receipts[run.ID]; found {
			if err := change(&receipt); err != nil {
				return err
			}
			if !receipt.Status.Terminal() {
				return errors.New("archived runs cannot be restarted")
			}
			record.Receipts[run.ID] = receipt
			return nil
		}
		return ErrRunNotFound
	}, run.ID)
	if err == nil && wake {
		q.signal()
	}
	if err == nil && run.ActivityID != "" {
		q.observeRun(ctx, run)
	}
	return err
}

func (q *Coordinator) prune(ctx context.Context, states []types.SchedulerCoordinatorState) error {
	now := time.Now().UTC()
	for _, state := range states {
		record := types.SchedulerQueueRecord{Runs: slices.Clone(state.Record.Runs), Receipts: maps.Clone(state.Record.Receipts)}
		if pruneRuns(&record, now) {
			if mutateErr := q.mutate(ctx, state.Record.EnvironmentID, state.Record.JobID, func(current *types.SchedulerQueueRecord) error {
				pruneRuns(current, now)
				return nil
			}); mutateErr != nil {
				return fmt.Errorf("prune job %q in environment %q: %w", state.Record.JobID, state.Record.EnvironmentID, mutateErr)
			}
		}
		if state.Record.Schedule != "" || len(state.PendingActivitySync) > 0 || len(record.Runs) > 0 || len(record.Receipts) > 0 {
			continue
		}
		if _, removeErr := q.service.Invoke(ctx, coordinatorType, kit.SHA256Hex(state.Record.EnvironmentID+"\x00"+state.Record.JobID), "remove", nil); removeErr != nil {
			return fmt.Errorf("remove job %q in environment %q: %w", state.Record.JobID, state.Record.EnvironmentID, removeErr)
		}
	}
	return nil
}

func pruneRuns(record *types.SchedulerQueueRecord, now time.Time) bool {
	changed := false
	terminal := 0
	for index, run := range slices.Backward(record.Runs) {
		if !run.Status.Terminal() || ((run.RemoteDeliveryAttempted || run.RemoteAccepted) && !run.RemoteSettled) {
			continue
		}
		terminal++
		if terminal <= retainedRuns && now.Sub(run.UpdatedAt) < 7*24*time.Hour {
			if terminal > detailedRuns && slices.Contains(compactableStatuses, run.Status) && (run.Attempts != nil || run.Outcome.Targets != nil) {
				record.Runs[index].Attempts = nil
				record.Runs[index].Outcome.Targets = nil
				changed = true
			}
			continue
		}
		if separateTrigger(run.Trigger) {
			if record.Receipts == nil {
				record.Receipts = make(map[string]types.SchedulerRun)
			}
			run.Attempts = nil
			run.Outcome.Targets = nil
			record.Receipts[run.ID] = run
		}
		record.Runs = append(record.Runs[:index], record.Runs[index+1:]...)
		changed = true
	}
	return changed
}

func New(store *kvInternal.KVService, service *actor.Service, location *time.Location) *Coordinator {
	if location == nil {
		location = time.UTC
	}
	return &Coordinator{store: store, service: service, location: location, owner: uuid.New().String(), wake: make(chan struct{}, 1), done: make(chan struct{})}
}

func (q *Coordinator) SetExecutor(execute, reconcile func(context.Context, types.SchedulerRun) (types.SchedulerOutcome, error)) {
	q.execute = execute
	q.reconcile = reconcile
}

func (q *Coordinator) ScheduleState(ctx context.Context, jobID string) (types.SchedulerQueueRecord, *time.Time, error) {
	var state struct {
		Record struct{ JobID, EnvironmentID, Schedule, ScheduleJobID string }
	}
	if err := q.service.GetState(ctx, coordinatorType, kit.SHA256Hex("0\x00"+jobID), &state); err != nil {
		return types.SchedulerQueueRecord{}, nil, err
	}
	record := types.SchedulerQueueRecord{
		JobID:         state.Record.JobID,
		EnvironmentID: state.Record.EnvironmentID,
		Schedule:      state.Record.Schedule,
		ScheduleJobID: state.Record.ScheduleJobID,
	}
	nextRun, err := q.NextRun(ctx, record)
	return record, nextRun, err
}

func (q *Coordinator) NextRun(ctx context.Context, record types.SchedulerQueueRecord) (*time.Time, error) {
	if record.ScheduleJobID == "" {
		return nil, nil
	}
	job, err := q.service.GetJob(ctx, record.ScheduleJobID)
	if errors.Is(err, actor.ErrJobNotFound) || (err == nil && job.Status.IsTerminal()) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return new(job.DueTime.UTC()), nil
}

func (q *Coordinator) Activate() { q.enabled.Store(true); q.signal() }

func markChangedActivity(state *types.SchedulerCoordinatorState, run *types.SchedulerRun, previous map[string]uint64, previousUpdated map[string]time.Time, digest *maphash.Hash) error {
	normalizeRunTimes(run)
	if run.ActivityID == "" {
		return nil
	}
	sum, err := activityDigest(digest, *run)
	if err != nil {
		return err
	}
	if previousDigest, found := previous[run.ID]; found && previousDigest == sum {
		return nil
	}
	if run.UpdatedAt.IsZero() || run.UpdatedAt.Equal(previousUpdated[run.ID]) {
		run.UpdatedAt = time.Now().UTC()
	}
	if state.PendingActivitySync == nil {
		state.PendingActivitySync = make(map[string]time.Time)
	}
	state.PendingActivitySync[run.ID] = run.UpdatedAt
	return nil
}

func activityDigest(digest *maphash.Hash, run types.SchedulerRun) (uint64, error) {
	if slices.Contains(compactableStatuses, run.Status) {
		run.Attempts = nil
		run.Outcome.Targets = nil
	}
	digest.Reset()
	if err := json.MarshalWrite(digest, run); err != nil {
		return 0, err
	}
	return digest.Sum64(), nil
}

func markActivitySync(state *types.SchedulerCoordinatorState, run types.SchedulerRun) {
	if run.ActivityID == "" {
		return
	}
	if state.PendingActivitySync == nil {
		state.PendingActivitySync = make(map[string]time.Time)
	}
	state.PendingActivitySync[run.ID] = run.UpdatedAt
}

func normalizeRecordTimes(record *types.SchedulerQueueRecord) {
	for i := range record.Runs {
		normalizeRunTimes(&record.Runs[i])
	}
	for id, run := range record.Receipts {
		normalizeRunTimes(&run)
		record.Receipts[id] = run
	}
}

func normalizeRunTimes(run *types.SchedulerRun) {
	run.CreatedAt = run.CreatedAt.UTC()
	run.UpdatedAt = run.UpdatedAt.UTC()
	normalizeTimePointer(run.StartedAt)
	normalizeTimePointer(run.FinishedAt)
	normalizeTimePointer(run.NextAttempt)
	normalizeTimePointer(run.LastConfirmedAt)
	for i := range run.Attempts {
		run.Attempts[i].StartedAt = run.Attempts[i].StartedAt.UTC()
		normalizeTimePointer(run.Attempts[i].FinishedAt)
	}
}

func normalizeLegacyRun(run *types.SchedulerRun) bool {
	if run.Status != types.RunStatusNeedsAttention {
		return false
	}
	run.Owner = ""
	run.NextAttempt = nil
	if run.EnvironmentID != "0" && (run.RemoteDeliveryAttempted || run.RemoteAccepted) && !run.RemoteSettled {
		run.Status = types.RunStatusWaiting
		run.FinishedAt = nil
	} else {
		run.Status = types.RunStatusFailed
		run.Outcome.Status = types.RunStatusFailed
		if run.FinishedAt == nil {
			run.FinishedAt = new(run.UpdatedAt)
		}
	}
	run.UpdatedAt = time.Now().UTC()
	return true
}

func normalizeTimePointer(value *time.Time) {
	if value != nil {
		*value = value.UTC()
	}
}
