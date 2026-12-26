package runs

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/italypaleale/francis/actor"
	"github.com/italypaleale/francis/host/local"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/pkg/francis"
	"getarcane.dev/types/v3"
)

type (
	coordinatorActor struct {
		q        *Coordinator
		id       string
		revision uint64
	}

	executorActor struct {
		q *Coordinator
	}
)

const (
	coordinatorType     = "job-coordinator"
	activityAckType     = "job-activity-ack"
	executorType        = "job-executor"
	outcomePersistGrace = 30 * time.Second
	coordinatorIdleWake = 2 * time.Minute
)

func (q *Coordinator) Register(runtime *francis.Runtime) error {
	q.runtime = runtime
	if err := runtime.RegisterActor(coordinatorType, func(id string, _ *actor.Service) actor.Actor {
		return &coordinatorActor{id: id, q: q}
	}); err != nil {
		return err
	}
	return runtime.RegisterActor(
		executorType,
		func(_ string, _ *actor.Service) actor.Actor {
			return &executorActor{q: q}
		},
		local.WithCompletedJobRetention(7*24*time.Hour),
	)
}

func (a *coordinatorActor) Invoke(ctx context.Context, method string, data actor.Envelope) (any, error) {
	revision := a.revision
	a.revision = 0
	switch method {
	case "replace":
		return a.replace(ctx, data, revision)
	case "activity-synced":
		var command types.SchedulerActivitySyncCommand
		if err := data.Decode(&command); err != nil {
			return nil, err
		}
		acknowledged := map[string]time.Time{}
		if err := a.q.service.GetState(ctx, activityAckType, a.id, &acknowledged); err != nil && !errors.Is(err, actor.ErrStateNotFound) {
			return nil, err
		}
		acknowledged[command.RunID] = command.UpdatedAt
		return nil, a.q.service.SetState(ctx, activityAckType, a.id, acknowledged, nil)
	}
	var state types.SchedulerCoordinatorState
	if err := a.q.service.GetState(ctx, coordinatorType, a.id, &state); err != nil && !errors.Is(err, actor.ErrStateNotFound) {
		return nil, err
	}
	normalizeRecordTimes(&state.Record)
	if _, err := a.q.compactActivity(ctx, a.id, state.PendingActivitySync); err != nil {
		return nil, err
	}
	switch method {
	case "repair":
		return nil, a.flush(ctx, &state)
	case "install":
		var command types.SchedulerScheduleCommand
		if err := data.Decode(&command); err != nil {
			return nil, err
		}
		return nil, a.install(ctx, state, command)
	case "remove":
		if state.Record.Schedule != "" || len(state.PendingActivitySync) > 0 || len(state.Record.Runs) > 0 || len(state.Record.Receipts) > 0 {
			return false, nil
		}
		if err := a.q.service.DeleteState(ctx, activityAckType, a.id); err != nil && !errors.Is(err, actor.ErrStateNotFound) {
			return nil, err
		}
		if err := a.q.service.DeleteState(ctx, coordinatorType, a.id); err != nil && !errors.Is(err, actor.ErrStateNotFound) {
			return nil, err
		}
		return true, nil
	case "import":
		var command types.SchedulerCoordinatorImport
		if err := data.Decode(&command); err != nil {
			return nil, err
		}
		if state.Imported {
			if state.ImportHash != command.SourceHash {
				return nil, errors.New("legacy job record changed during import")
			}
			return true, nil
		}
		if state.Revision != 0 {
			return nil, errors.New("native job state exists before legacy import")
		}
		state.ImportHash = command.SourceHash
		state.Record = command.Record
		for _, run := range state.Record.Runs {
			markActivitySync(&state, run)
		}
		state.Imported = true
		state.Revision = 1
		return true, a.q.service.SetState(ctx, coordinatorType, a.id, state, nil)
	default:
		return nil, fmt.Errorf("unknown coordinator command: %s", method)
	}
}

func (a *coordinatorActor) replace(ctx context.Context, data actor.Envelope, revision uint64) (any, error) {
	var next types.SchedulerCoordinatorState
	if err := data.Decode(&next); err != nil {
		return nil, err
	}
	if revision == 0 || next.Revision > revision {
		var current struct{ Revision uint64 }
		if err := a.q.service.GetState(ctx, coordinatorType, a.id, &current); err != nil && !errors.Is(err, actor.ErrStateNotFound) {
			return nil, err
		}
		revision = current.Revision
	}
	if next.Revision != revision {
		a.revision = revision
		return false, nil
	}
	acknowledged, err := a.q.compactActivity(ctx, a.id, next.PendingActivitySync)
	if err != nil {
		return nil, err
	}
	next.Revision++
	if setErr := a.q.service.SetState(ctx, coordinatorType, a.id, next, nil); setErr != nil {
		return nil, setErr
	}
	retained := make(map[string]time.Time, len(acknowledged))
	for runID, version := range acknowledged {
		if _, pending := next.PendingActivitySync[runID]; pending {
			retained[runID] = version
		}
	}
	if len(retained) < len(acknowledged) {
		if ackErr := a.q.service.SetState(ctx, activityAckType, a.id, retained, nil); ackErr != nil {
			slog.WarnContext(ctx, "Job activity acknowledgements were not compacted", "jobId", next.Record.JobID, "environmentId", next.Record.EnvironmentID, "error", ackErr)
		}
	}
	if slices.ContainsFunc(next.Record.Runs, func(run types.SchedulerRun) bool { return run.Status == types.RunStatusRunning }) {
		a.revision = next.Revision
		return true, nil
	}
	// Acceptance is persisted; dispatch failures are retried.
	if flushErr := a.flush(ctx, &next); flushErr != nil {
		slog.WarnContext(ctx, "Job dispatch requires reconciliation", "jobId", next.Record.JobID, "environmentId", next.Record.EnvironmentID, "error", flushErr)
		a.q.signal()
		return true, nil
	}
	a.revision = next.Revision
	return true, nil
}

func (a *coordinatorActor) flush(ctx context.Context, state *types.SchedulerCoordinatorState) error {
	if !a.q.enabled.Load() {
		return nil
	}
	record := &state.Record
	var selected *types.SchedulerRun
	for i := range record.Runs {
		if record.Runs[i].Status == types.RunStatusRunning {
			selected = &record.Runs[i]
			break
		}
	}
	var retryAt time.Time
	if selected == nil {
		selected, retryAt = a.q.nextRun(record.Runs)
	}
	if selected == nil {
		if retryAt.IsZero() {
			return nil
		}
		name := fmt.Sprintf("retry-%d", retryAt.UnixNano())
		return a.q.service.SetAlarm(ctx, coordinatorType, a.id, name, actor.AlarmProperties{DueTime: retryAt})
	}
	if selected.Status == types.RunStatusRunning {
		active, err := a.reconcileDispatch(ctx, state, *selected)
		if err != nil {
			return err
		}
		if active {
			return nil
		}
	}
	return a.dispatchRun(ctx, state, *selected, selected.AttemptCount+1)
}

func (a *coordinatorActor) reconcileDispatch(ctx context.Context, state *types.SchedulerCoordinatorState, run types.SchedulerRun) (bool, error) {
	key := fmt.Sprintf("%s-%d", run.ID, run.AttemptCount)
	previous, exists := state.Dispatches[key]
	if !exists {
		return false, nil
	}
	if previous.JobID == "" {
		command := types.SchedulerExecutionCommand{
			EnvironmentID: run.EnvironmentID,
			JobID:         run.JobID,
			RunID:         run.ID,
			Attempt:       run.AttemptCount,
		}
		id, _, err := a.q.service.Dispatch(ctx, executorType, a.id, "execute", command, actor.WithIdempotencyKey(key))
		if err != nil {
			return false, err
		}
		previous.JobID = id
		state.Dispatches[key] = previous
		state.Revision++
		if setStateErr := a.q.service.SetState(ctx, coordinatorType, a.id, *state, nil); setStateErr != nil {
			return false, setStateErr
		}
	}
	job, err := a.q.service.GetJob(ctx, previous.JobID)
	if errors.Is(err, actor.ErrJobNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return !job.Status.IsTerminal() && job.ActorType == executorType, nil
}

func (a *coordinatorActor) dispatchRun(ctx context.Context, state *types.SchedulerCoordinatorState, run types.SchedulerRun, attempt int) error {
	key := fmt.Sprintf("%s-%d", run.ID, attempt)
	if state.Dispatches == nil {
		state.Dispatches = make(map[string]types.SchedulerDispatchIntent)
	}
	intent := state.Dispatches[key]
	if intent.JobID != "" {
		job, err := a.q.service.GetJob(ctx, intent.JobID)
		if err == nil && !job.Status.IsTerminal() && job.ActorType == executorType {
			return nil
		}
		if err != nil && !errors.Is(err, actor.ErrJobNotFound) {
			return err
		}
		if err == nil {
			if deleteJobErr := a.q.service.DeleteJob(ctx, job.ActorType, a.id, intent.JobID); deleteJobErr != nil && !errors.Is(deleteJobErr, actor.ErrJobNotFound) {
				return deleteJobErr
			}
		}
	}
	state.Dispatches[key] = types.SchedulerDispatchIntent{RunID: run.ID, Attempt: attempt}
	state.Revision++
	if err := a.q.service.SetState(ctx, coordinatorType, a.id, *state, nil); err != nil {
		return err
	}
	options := []actor.JobOption{actor.WithIdempotencyKey(key)}
	if run.NextAttempt != nil && run.NextAttempt.After(time.Now()) {
		options = append(options, actor.WithJobDueTime(*run.NextAttempt))
	}
	command := types.SchedulerExecutionCommand{
		EnvironmentID: run.EnvironmentID,
		JobID:         run.JobID,
		RunID:         run.ID,
		Attempt:       attempt,
	}
	id, _, err := a.q.service.Dispatch(ctx, executorType, a.id, "execute", command, options...)
	if err != nil {
		return err
	}
	state.Dispatches[key] = types.SchedulerDispatchIntent{RunID: run.ID, Attempt: attempt, JobID: id}
	state.Revision++
	return a.q.service.SetState(ctx, coordinatorType, a.id, *state, nil)
}

func (a *coordinatorActor) Alarm(ctx context.Context, name string, _ actor.Envelope) error {
	a.revision = 0
	if !a.q.enabled.Load() || !strings.HasPrefix(name, "retry-") {
		return nil
	}
	var state types.SchedulerCoordinatorState
	if err := a.q.service.GetState(ctx, coordinatorType, a.id, &state); err != nil && !errors.Is(err, actor.ErrStateNotFound) {
		return err
	}
	normalizeRecordTimes(&state.Record)
	return a.flush(ctx, &state)
}

func (a *coordinatorActor) Job(ctx context.Context, method string, _ actor.Envelope) error {
	a.revision = 0
	if method != "tick" {
		return errors.Join(fmt.Errorf("unknown coordinator job: %s", method), actor.ErrJobPermanentFailure)
	}
	if !a.q.enabled.Load() {
		return actor.ErrJobRejected
	}
	var state types.SchedulerCoordinatorState
	if err := a.q.service.GetState(ctx, coordinatorType, a.id, &state); err != nil && !errors.Is(err, actor.ErrStateNotFound) {
		return err
	}
	normalizeRecordTimes(&state.Record)
	if state.Record.Schedule == "" {
		return nil
	}
	if !slices.ContainsFunc(state.Record.Runs, func(run types.SchedulerRun) bool {
		return !separateTrigger(run.Trigger) && !run.Status.Terminal() && run.Status != types.RunStatusNeedsAttention
	}) {
		now := time.Now().UTC()
		run := types.SchedulerRun{
			ID:            uuid.New().String(),
			EnvironmentID: state.Record.EnvironmentID,
			JobID:         state.Record.JobID,
			Trigger:       "scheduled",
			Status:        types.RunStatusQueued,
			CreatedAt:     now,
			UpdatedAt:     now,
		}
		a.q.associateActivity(&run)
		next := types.SchedulerCoordinatorState{
			Dispatches:          state.Dispatches,
			PendingActivitySync: state.PendingActivitySync,
			ImportHash:          state.ImportHash,
			Record: types.SchedulerQueueRecord{
				Receipts:      state.Record.Receipts,
				JobID:         state.Record.JobID,
				EnvironmentID: state.Record.EnvironmentID,
				Schedule:      state.Record.Schedule,
				ScheduleJobID: state.Record.ScheduleJobID,
				Runs:          append(state.Record.Runs, run),
			},
			Revision: state.Revision + 1,
			Imported: state.Imported,
		}
		markActivitySync(&next, run)
		if !slices.ContainsFunc(state.Record.Runs, func(run types.SchedulerRun) bool {
			return !run.Status.Terminal() && run.Status != types.RunStatusNeedsAttention
		}) {
			if err := a.dispatchRun(ctx, &next, run, 1); err != nil {
				return err
			}
			a.revision = next.Revision
			if run.ActivityID != "" {
				a.q.signal()
			} else if a.q.recheck.CompareAndSwap(false, true) {
				time.AfterFunc(15*time.Second, func() {
					a.q.recheck.Store(false)
					a.q.signal()
				})
			}
			return nil
		}
		if err := a.q.service.SetState(ctx, coordinatorType, a.id, next, nil); err != nil {
			return err
		}
		state = next
	}
	if err := a.flush(ctx, &state); err != nil {
		return err
	}
	a.revision = state.Revision
	a.q.signal()
	return nil
}

func (a *coordinatorActor) install(ctx context.Context, state types.SchedulerCoordinatorState, command types.SchedulerScheduleCommand) error {
	spec := kit.Ternary(command.Schedule == "", "", "CRON_TZ="+a.q.location.String()+" "+command.Schedule)
	if state.Record.ScheduleJobID == "" && command.Schedule == "" && state.Record.Schedule == "" {
		return nil
	}
	if state.Record.ScheduleJobID != "" {
		job, err := a.q.service.GetJob(ctx, state.Record.ScheduleJobID)
		if err != nil && !errors.Is(err, actor.ErrJobNotFound) {
			return err
		}
		if err == nil && !job.Status.IsTerminal() && job.Cron == spec {
			return nil
		}
		if deleteErr := a.q.service.DeleteJob(ctx, coordinatorType, a.id, state.Record.ScheduleJobID); deleteErr != nil && !errors.Is(deleteErr, actor.ErrJobNotFound) {
			return deleteErr
		}
	}
	if command.Schedule == "" && len(state.PendingActivitySync) == 0 && len(state.Record.Runs) == 0 && len(state.Record.Receipts) == 0 {
		if err := a.q.service.DeleteState(ctx, activityAckType, a.id); err != nil && !errors.Is(err, actor.ErrStateNotFound) {
			return err
		}
		if err := a.q.service.DeleteState(ctx, coordinatorType, a.id); err != nil && !errors.Is(err, actor.ErrStateNotFound) {
			return err
		}
		return nil
	}
	scheduleJobID, err := func() (string, error) {
		if spec == "" {
			return "", nil
		}
		id, _, dispatchErr := a.q.service.Dispatch(ctx, coordinatorType, a.id, "tick", nil, actor.WithJobCron(spec), actor.WithIdempotencyKey(a.id))
		return id, dispatchErr
	}()
	if err != nil {
		return err
	}
	return a.q.service.SetState(ctx, coordinatorType, a.id, types.SchedulerCoordinatorState{
		Dispatches:          state.Dispatches,
		PendingActivitySync: state.PendingActivitySync,
		ImportHash:          state.ImportHash,
		Record: types.SchedulerQueueRecord{
			Receipts:      state.Record.Receipts,
			JobID:         cmp.Or(state.Record.JobID, command.JobID),
			EnvironmentID: cmp.Or(state.Record.EnvironmentID, "0"),
			Schedule:      command.Schedule,
			ScheduleJobID: scheduleJobID,
			Runs:          state.Record.Runs,
		},
		Revision: state.Revision + 1,
		Imported: state.Imported,
	}, nil)
}

func (q *Coordinator) repair(ctx context.Context, states []coordinatorSummary, all bool) (busy bool, err error) {
	unfinished := func(state coordinatorSummary) bool {
		return slices.ContainsFunc(state.Record.Runs, func(run runSummary) bool {
			return !run.Status.Terminal() && run.Status != types.RunStatusNeedsAttention
		})
	}
	for _, state := range states {
		if !all && !unfinished(state) {
			continue
		}
		if _, invokeErr := q.service.Invoke(ctx, coordinatorType, kit.SHA256Hex(state.Record.EnvironmentID+"\x00"+state.Record.JobID), "repair", nil); invokeErr != nil {
			return false, invokeErr
		}
	}
	return slices.ContainsFunc(states, unfinished), nil
}

func (q *Coordinator) importLegacy(ctx context.Context) error {
	entries, err := q.store.ListByPrefix(ctx, queuePrefix)
	if err != nil {
		return fmt.Errorf("list legacy job records: %w", err)
	}
	for _, entry := range entries {
		marker := "francis-import/" + entry.Key
		_, done, getErr := q.store.Get(ctx, marker)
		if getErr != nil {
			return fmt.Errorf("import legacy job record %q: %w", entry.Key, getErr)
		}
		if done {
			continue
		}
		var record types.SchedulerQueueRecord
		if unmarshalErr := json.Unmarshal([]byte(entry.Value), &record); unmarshalErr != nil {
			return fmt.Errorf("decode legacy job record %q: %w", entry.Key, unmarshalErr)
		}
		id := kit.SHA256Hex(record.EnvironmentID + "\x00" + record.JobID)
		if entry.Key != queuePrefix+id {
			return fmt.Errorf("invalid legacy job key %q for job %q in environment %q", entry.Key, record.JobID, record.EnvironmentID)
		}
		sourceHash := kit.SHA256Hex(entry.Value)
		command := types.SchedulerCoordinatorImport{Record: record, SourceHash: sourceHash}
		if _, invokeErr := q.service.Invoke(ctx, coordinatorType, id, "import", command); invokeErr != nil {
			return fmt.Errorf("import legacy job record %q: %w", entry.Key, invokeErr)
		}
		var imported types.SchedulerCoordinatorState
		if getStateErr := q.service.GetState(ctx, coordinatorType, id, &imported); getStateErr != nil {
			return fmt.Errorf("import legacy job record %q: %w", entry.Key, getStateErr)
		}
		if !imported.Imported || imported.ImportHash != sourceHash {
			return fmt.Errorf("legacy import verification failed for job %q in environment %q", record.JobID, record.EnvironmentID)
		}
		if imported.Record.EnvironmentID != record.EnvironmentID || imported.Record.JobID != record.JobID {
			return fmt.Errorf("legacy import identity mismatch for record %q", entry.Key)
		}
		if setErr := q.store.Set(ctx, marker, "complete"); setErr != nil {
			return fmt.Errorf("import legacy job record %q: %w", entry.Key, setErr)
		}
	}
	return nil
}

func (a *executorActor) Job(ctx context.Context, _ string, data actor.Envelope) error {
	q := a.q
	q.mu.Lock()
	lifetime := q.lifecycleCtx
	q.mu.Unlock()
	if lifetime != nil {
		workCtx, cancel := context.WithCancel(ctx)
		stop := context.AfterFunc(lifetime, cancel) //nolint:contextcheck // Application shutdown cancels work before the host drains its jobs.
		defer stop()
		defer cancel()
		ctx = workCtx
		if lifetime.Err() != nil {
			cancel()
		}
	}
	if !q.enabled.Load() {
		return actor.ErrJobRejected
	}
	var command types.SchedulerExecutionCommand
	if err := data.Decode(&command); err != nil {
		return errors.Join(err, actor.ErrJobPermanentFailure)
	}
	claim, err := q.claimExecution(ctx, command)
	if err != nil {
		return err
	}
	if claim.Deferred {
		return actor.ErrJobRejected
	}
	if !claim.Claimed {
		return nil
	}
	outcome, runErr := func() (outcome types.SchedulerOutcome, err error) {
		defer func() {
			if recovered := recover(); recovered != nil {
				outcome = types.SchedulerOutcome{Status: types.RunStatusFailed, Message: "Job panicked; inspect logs before retrying"}
				err = fmt.Errorf("job panic: %v", recovered)
				slog.ErrorContext(ctx, "Job panicked", "runId", claim.Run.ID, "error", err)
			}
		}()
		if claim.Reconcile && q.reconcile != nil {
			return q.reconcile(ctx, claim.Run)
		}
		return q.execute(ctx, claim.Run)
	}()
	// Domain recovery may still report uncertainty; job runs finish as failures.
	status := cmp.Or(outcome.Status, kit.Ternary(runErr != nil, types.RunStatusFailed, types.RunStatusSucceeded))
	outcome = types.SchedulerOutcome{
		Status:     kit.Ternary(status == types.RunStatusNeedsAttention, types.RunStatusFailed, status),
		Message:    cmp.Or(outcome.Message, kit.Ternary(runErr != nil, fmt.Sprint(runErr), "")),
		ActivityID: outcome.ActivityID,
		Targets:    outcome.Targets,
		Steps:      outcome.Steps,
	}
	if runErr != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return cmp.Or(q.persistOutcome(ctx, claim.Run, outcome), ctx.Err())
	}
	persistCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	defer context.AfterFunc(ctx, func() { time.AfterFunc(outcomePersistGrace, cancel) })()
	go func() {
		select {
		case <-actor.HaltingFromContext(ctx):
			cancel()
		case <-persistCtx.Done():
		}
	}()
	return cmp.Or(q.persistOutcome(persistCtx, claim.Run, outcome), ctx.Err())
}

func (q *Coordinator) claimExecution(ctx context.Context, command types.SchedulerExecutionCommand) (types.SchedulerExecutionClaim, error) {
	var claim types.SchedulerExecutionClaim
	err := q.mutate(ctx, command.EnvironmentID, command.JobID, func(record *types.SchedulerQueueRecord) error {
		claim = types.SchedulerExecutionClaim{}
		for i := range record.Runs {
			current := &record.Runs[i]
			if current.ID != command.RunID {
				continue
			}
			if current.Status.Terminal() || current.Status == types.RunStatusNeedsAttention {
				return nil
			}
			if current.AttemptCount > command.Attempt {
				return nil
			}
			if current.AttemptCount == command.Attempt && current.Status != types.RunStatusRunning {
				return nil
			}
			// Executor turns serialize attempts for this coordinator.
			now := time.Now().UTC()
			if current.NextAttempt != nil && current.NextAttempt.After(now) {
				claim = types.SchedulerExecutionClaim{Deferred: true}
				return nil
			}
			reconcile := current.Status == types.RunStatusRunning
			current.Status = types.RunStatusRunning
			current.Owner = q.owner + "/" + uuid.New().String()
			current.UpdatedAt = now
			// Manager claims track delivery; accepted agent runs keep execution timestamps.
			if current.EnvironmentID == "0" || !current.RemoteAccepted {
				current.StartedAt = &now
			}
			current.NextAttempt = nil
			current.AttemptCount = command.Attempt
			current.Attempts = append(current.Attempts, types.SchedulerAttempt{Number: current.AttemptCount, StartedAt: now})
			if len(current.Attempts) > 100 {
				current.Attempts = current.Attempts[len(current.Attempts)-100:]
			}
			claim = types.SchedulerExecutionClaim{
				Run:       *current,
				Claimed:   true,
				Reconcile: reconcile,
			}
			return nil
		}
		return nil
	})
	return claim, err
}
