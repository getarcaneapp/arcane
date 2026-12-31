package activity

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"maps"
	"math"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"

	kit "kit.getarcane.app"
	"kit.getarcane.app/concurrency"

	"getarcane.dev/arcane/v3/internal/activity/children/pubsub"
	"getarcane.dev/arcane/v3/internal/activity/children/slots"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/arcane/v3/pkg/sqlite"
	"getarcane.dev/arcane/v3/pkg/timeouts"
	"getarcane.dev/types/v3"
)

type (
	ActivityService struct {
		Changes *concurrency.Signal[types.Activity]
		db      *database.DB
		pubsub  *pubsub.Service
		slots   *slots.Service
		running map[string]context.CancelCauseFunc

		publishLocks [64]sync.Mutex

		runningMu sync.Mutex
	}

	StartActivityRequest         = activity.StartRequest
	UpdateActivityRequest        = activity.UpdateRequest
	AppendActivityMessageRequest = activity.AppendMessageRequest
)

const (
	defaultActivityRetentionDays = 30
	defaultActivityHistoryLimit  = 1000
	defaultActivityMessages      = 500
	cancelledMessage             = "Cancelled by user"
	maxMessageLength             = 8192

	staleImageUpdateCheckAge    = 6 * time.Hour
	abandonedActivityGrace      = 2 * time.Minute
	abandonedActivitySweepLimit = 500

	remoteActivityPageCeiling = 100
)

var (
	ErrActivityNotCancelable = errors.New("activity is not cancelable")

	terminalActivityStatuses = []types.ActivityStatus{
		types.ActivityStatusSuccess,
		types.ActivityStatusFailed,
		types.ActivityStatusCancelled,
	}

	backupActions = []string{
		"create_volume_backup",
		"create_system_backup",
		"run_system_volume_backups",
		"scheduled_volume_backup",
		"scheduled_system_backup",
	}
)

func NewActivityService(db *database.DB, settingsService *settingsInternal.SettingsService) *ActivityService {
	changes := concurrency.NewSignal[types.Activity]()
	return &ActivityService{
		Changes: changes,
		db:      db,
		pubsub:  pubsub.NewService(changes),
		slots:   slots.NewService(settingsService),
		running: map[string]context.CancelCauseFunc{},
	}
}

func (s *ActivityService) Track(ctx context.Context, activityID string) context.Context {
	activityID = strings.TrimSpace(activityID)
	if activityID == "" {
		return ctx
	}

	workCtx, cancel := context.WithCancelCause(ctx)
	s.runningMu.Lock()
	if existing, ok := s.running[activityID]; ok {
		// Replace any stale registration to avoid leaking the prior context.
		existing(nil)
	}
	s.running[activityID] = cancel
	s.runningMu.Unlock()
	return workCtx
}

func (s *ActivityService) RequestCancel(activityID string) bool {
	activityID = strings.TrimSpace(activityID)
	if activityID == "" {
		return false
	}

	s.runningMu.Lock()
	cancel, ok := s.running[activityID]
	s.runningMu.Unlock()
	if !ok {
		return false
	}
	cancel(activity.ErrCanceled)
	return true
}

func (s *ActivityService) StartActivity(ctx context.Context, req StartActivityRequest) (*types.Activity, error) {
	if req.ID != "" {
		existing, err := s.db.GetActivity(ctx, req.ID)
		if err == nil {
			return new(activityToDTO(existing)), nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("failed to load activity: %w", err)
		}
	}

	now := time.Now().UTC()
	environmentID := cmp.Or(strings.TrimSpace(req.EnvironmentID), "0")

	// Queue-opted activities take a concurrency slot up front when one is
	// free; otherwise they are created as queued and AwaitActivitySlot blocks
	// until a slot opens.
	status := types.ActivityStatusRunning
	var slotRelease func()
	if req.Queue {
		if req.DeferSlot {
			status = types.ActivityStatusQueued
		} else if release, ok := s.slots.TryAcquire(ctx, environmentID).Get(); ok {
			slotRelease = release
		} else {
			status = types.ActivityStatusQueued
		}
	}

	startedBy := activity.RecordedActor(ctx, kit.FromPtr(req.StartedBy))
	model := database.Activity{ //exhaustruct:enforce
		ID:                   cmp.Or(req.ID, uuid.New().String()),
		CreatedAt:            now,
		UpdatedAt:            &now,
		EnvironmentID:        environmentID,
		Type:                 string(cmp.Or(req.Type, types.ActivityTypeAutoUpdate)),
		Status:               string(status),
		ResourceType:         req.ResourceType,
		ResourceID:           req.ResourceID,
		ResourceName:         req.ResourceName,
		Progress:             clampProgressPtr(req.Progress),
		Step:                 new(storedText(req.Step)),
		LatestMessage:        new(storedText(req.LatestMessage)),
		StartedByUserID:      kit.NonZeroPtr(strings.TrimSpace(startedBy.ID)),
		StartedByUsername:    kit.NonZeroPtr(strings.TrimSpace(startedBy.Username)),
		StartedByDisplayName: kit.NonZeroPtr(strings.TrimSpace(kit.FromPtr(startedBy.DisplayName))),
		StartedAt:            now,
		EndedAt:              nil,
		DurationMs:           nil,
		Error:                nil,
		Metadata:             database.JSONFromMap(req.Metadata),
		BatchID:              cmp.Or(req.BatchID, kit.NonZeroPtr(activity.ActivityBatchIDFromContext(ctx))),
	}

	created, err := s.db.CreateActivity(ctx, database.CreateActivityParams(model))
	if err != nil || created == 0 {
		if slotRelease != nil {
			slotRelease()
		}
		if err != nil {
			return nil, fmt.Errorf("failed to create activity: %w", err)
		}
		// A concurrent start with the same ID created it first.
		var existing database.Activity
		err = s.db.InTx(ctx, func(tx *database.Queries) error {
			var loadErr error
			existing, loadErr = tx.GetActivity(ctx, model.ID)
			return loadErr
		})
		if err != nil {
			return nil, fmt.Errorf("failed to load activity: %w", err)
		}
		return new(activityToDTO(existing)), nil
	}
	if slotRelease != nil {
		s.slots.Register(model.ID, slotRelease)
	}

	dto := activityToDTO(model)
	s.pubsub.PublishActivity(dto)
	return &dto, nil
}

// StartTrackedActivity holds the cancellation lock across persistence and
// registration, so cancellation cannot treat the new row as untracked.
func (s *ActivityService) StartTrackedActivity(ctx context.Context, req StartActivityRequest) (*types.Activity, context.Context, error) {
	s.runningMu.Lock()
	defer s.runningMu.Unlock()
	started, err := s.StartActivity(ctx, req)
	if err != nil {
		return nil, nil, err
	}
	workCtx, cancel := context.WithCancelCause(ctx)
	s.running[started.ID] = cancel
	return started, workCtx, nil
}

func (s *ActivityService) AwaitActivitySlot(ctx context.Context, activityID, environmentID string) error {
	activityID = strings.TrimSpace(activityID)
	if activityID == "" {
		return errors.New("activity id is required")
	}
	environmentID = cmp.Or(strings.TrimSpace(environmentID), "0")

	acquired, err := s.slots.Await(ctx, activityID, environmentID)
	if err != nil || !acquired {
		return err
	}

	if _, updateErr := s.UpdateActivity(ctx, activityID, UpdateActivityRequest{Status: types.ActivityStatusRunning}); updateErr != nil {
		slog.WarnContext(ctx, "failed to mark queued activity running", "activityId", activityID, "error", updateErr)
	}
	return nil
}

func (s *ActivityService) AwaitActivitySlotBounded(ctx context.Context, activityID, environmentID string) error {
	slotCtx, cancel := context.WithTimeout(ctx, timeouts.DefaultActivitySlotWait)
	defer cancel()
	if err := s.AwaitActivitySlot(slotCtx, activityID, environmentID); err != nil {
		if ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
			return common.Classify(common.ErrTimeout, errors.New("timed out waiting for a free activity slot; other long-running activities are holding all slots"))
		}
		return err
	}
	return nil
}

func (s *ActivityService) UpdateActivity(ctx context.Context, activityID string, req UpdateActivityRequest) (*types.Activity, error) {
	activityID = strings.TrimSpace(activityID)
	if activityID == "" {
		return nil, errors.New("activity id is required")
	}

	// Hold the per-activity publish lock across commit and publish so this
	// snapshot cannot be overtaken on the stream by a concurrent append batch
	// that committed earlier but would publish later.
	lock := s.publishLock(activityID)
	lock.Lock()
	defer lock.Unlock()

	updated, err := s.db.UpdateActivity(ctx, database.UpdateActivityParams{ //exhaustruct:enforce
		Status:         kit.NonZeroPtr(string(req.Status)),
		ResourceName:   kit.Ternary(req.ResourceName == nil, nil, new(storedText(kit.FromPtr(req.ResourceName)))),
		Progress:       clampProgressPtr(req.Progress),
		Step:           kit.Ternary(req.Step == nil, nil, new(storedText(kit.FromPtr(req.Step)))),
		LatestMessage:  kit.Ternary(req.LatestMessage == nil, nil, new(storedText(kit.FromPtr(req.LatestMessage)))),
		Error:          kit.Ternary(req.Error == nil, nil, new(storedText(kit.FromPtr(req.Error)))),
		Metadata:       database.JSONFromMap(req.Metadata),
		EndedAt:        nil,
		DurationMs:     nil,
		UpdatedAt:      new(time.Now().UTC()),
		ID:             activityID,
		OnlyUnfinished: false,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errors.New("activity not found")
	}
	if err != nil {
		return nil, fmt.Errorf("failed to update activity: %w", err)
	}

	dto := activityToDTO(updated)
	s.pubsub.PublishActivity(dto)
	return &dto, nil
}

func (s *ActivityService) AppendMessage(ctx context.Context, activityID string, req AppendActivityMessageRequest) (*types.ActivityMessage, error) {
	messages, err := s.AppendMessages(ctx, activityID, []AppendActivityMessageRequest{req})
	if err != nil || len(messages) == 0 {
		return nil, err
	}
	return &messages[0], nil
}

func (s *ActivityService) AppendMessages(ctx context.Context, activityID string, reqs []AppendActivityMessageRequest) ([]types.ActivityMessage, error) {
	activityID = strings.TrimSpace(activityID)
	if activityID == "" {
		return nil, errors.New("activity id is required")
	}

	messages, update := buildAppendBatch(activityID, reqs)
	if len(messages) == 0 {
		return nil, nil
	}

	lock := s.publishLock(activityID)
	lock.Lock()
	defer lock.Unlock()

	// The Writer drain cannot replay a lost batch, so retry like CompleteActivity.
	var current database.Activity
	updatedActive := false
	if err := s.retryWrite(ctx, activityID, "message batch", func(tx *database.Queries) error {
		var err error
		current, err = tx.UpdateActivityOutput(ctx, update)
		updatedActive = err == nil
		if errors.Is(err, sql.ErrNoRows) {
			current, err = tx.GetActivity(ctx, activityID)
		}
		if errors.Is(err, sql.ErrNoRows) {
			return errors.New("activity not found")
		}
		if err != nil {
			return fmt.Errorf("failed to update activity latest message: %w", err)
		}
		if err = tx.InsertRows(ctx, (*database.Queries).CreateActivityMessage, messages); err != nil {
			return fmt.Errorf("failed to append activity message: %w", err)
		}
		return nil
	}); err != nil {
		return nil, err
	}

	out := make([]types.ActivityMessage, 0, len(messages))
	for _, message := range messages {
		dto := messageToDTO(database.ActivityMessage(message))
		s.pubsub.PublishMessage(current.EnvironmentID, types.ActivityType(current.Type), dto)
		out = append(out, dto)
	}
	if updatedActive {
		s.pubsub.PublishActivity(activityToDTO(current))
	}
	return out, nil
}

func messageToDTO(message database.ActivityMessage) types.ActivityMessage {
	return types.ActivityMessage{ //exhaustruct:enforce
		ID:         message.ID,
		ActivityID: message.ActivityID,
		Level:      types.ActivityMessageLevel(message.Level),
		Message:    message.Message,
		Payload:    database.JSONFromMap(message.Payload),
		CreatedAt:  message.CreatedAt,
	}
}

func buildAppendBatch(activityID string, reqs []AppendActivityMessageRequest) ([]database.CreateActivityMessageParams, database.UpdateActivityOutputParams) {
	now := time.Now().UTC()
	messages := make([]database.CreateActivityMessageParams, 0, len(reqs))
	latestMessage := ""
	var latestProgress *int
	latestStep := ""
	for _, req := range reqs {
		messageText := storedText(req.Message)
		if messageText == "" {
			continue
		}
		if len(messageText) > maxMessageLength {
			messageText = strings.ToValidUTF8(messageText[:maxMessageLength], "")
		}

		messages = append(messages, database.CreateActivityMessageParams{ //exhaustruct:enforce
			ID: uuid.New().String(),
			// Spread inside the shared timestamp so the created_at sort
			// used for retrieval keeps the original line order.
			CreatedAt:  now.Add(time.Duration(len(messages)) * time.Microsecond),
			UpdatedAt:  &now,
			ActivityID: activityID,
			Level:      string(cmp.Or(req.Level, types.ActivityMessageLevelInfo)),
			Message:    messageText,
			Payload:    database.JSONFromMap(req.Payload),
		})

		latestMessage = messageText
		if req.Progress != nil {
			latestProgress = req.Progress
		}
		latestStep = cmp.Or(storedText(req.Step), latestStep)
	}
	return messages, database.UpdateActivityOutputParams{ //exhaustruct:enforce
		LatestMessage: &latestMessage,
		Progress:      clampProgressPtr(latestProgress),
		Step:          kit.NonZeroPtr(latestStep),
		UpdatedAt:     &now,
		ID:            activityID,
	}
}

func (s *ActivityService) retryWrite(ctx context.Context, activityID, what string, write func(tx *database.Queries) error) error {
	const attempts = 3
	for attempt := 1; ; attempt++ {
		err := s.db.InTx(ctx, write)
		if err == nil || attempt == attempts || !sqlite.IsRetryableWriteError(err) {
			return err
		}
		slog.WarnContext(ctx, "retrying activity write", "write", what, "activityId", activityID, "attempt", attempt, "error", err)
		select {
		case <-ctx.Done():
			return errors.Join(err, context.Cause(ctx))
		case <-time.After(250 * time.Millisecond * time.Duration(attempt)):
		}
	}
}

func (s *ActivityService) CompleteActivity(ctx context.Context, activityID string, status types.ActivityStatus, finalMessage string, errMessage *string, finalStep ...string) (*types.Activity, error) {
	if !slices.Contains(terminalActivityStatuses, status) {
		status = types.ActivityStatusSuccess
	}

	activityID = strings.TrimSpace(activityID)
	if activityID == "" {
		return nil, errors.New("activity id is required")
	}

	// The activity is reaching a terminal state; release any cancel
	// registration (a nil cause keeps an earlier ErrCanceled) and free its slot.
	s.runningMu.Lock()
	cancel, tracked := s.running[activityID]
	delete(s.running, activityID)
	s.runningMu.Unlock()
	if tracked {
		cancel(nil)
	}
	s.slots.Release(activityID)

	// Detach from cancellation so the terminal write always lands — completion is
	// often triggered precisely because the work context was cancelled.
	ctx = context.WithoutCancel(ctx)

	now := time.Now().UTC()
	var model database.Activity
	// A lost terminal write leaves the activity stuck in running forever.
	if err := s.retryWrite(ctx, activityID, "terminal status", func(tx *database.Queries) error {
		existing, err := tx.GetActivity(ctx, activityID)
		if err != nil {
			return fmt.Errorf("failed to load activity: %w", err)
		}
		model, err = tx.UpdateActivity(ctx, finishedActivity(existing, status, finalMessage, errMessage, finalStep, now, false))
		if err != nil {
			return fmt.Errorf("failed to complete activity: %w", err)
		}
		return nil
	}); err != nil {
		return nil, err
	}

	if strings.TrimSpace(finalMessage) != "" {
		level := types.ActivityMessageLevelSuccess
		switch status {
		case types.ActivityStatusFailed:
			level = types.ActivityMessageLevelError
		case types.ActivityStatusCancelled:
			level = types.ActivityMessageLevelWarning
		case types.ActivityStatusQueued, types.ActivityStatusRunning, types.ActivityStatusSuccess:
		}
		activityCtx := activity.ActivityRuntimeContext(ctx, nil)
		if _, err := s.AppendMessage(activityCtx, activityID, AppendActivityMessageRequest{
			Level:   level,
			Message: finalMessage,
		}); err != nil {
			slog.DebugContext(ctx, "failed to append final activity message", "activityId", activityID, "error", err)
		}
	}

	dto := s.publishTerminalSnapshot(ctx, model)
	return &dto, nil
}

func (s *ActivityService) publishTerminalSnapshot(ctx context.Context, model database.Activity) types.Activity {
	lock := s.publishLock(model.ID)
	lock.Lock()
	defer lock.Unlock()

	fresh, err := s.db.GetActivity(ctx, model.ID)
	if err != nil {
		slog.DebugContext(ctx, "failed to reload activity for terminal publish", "activityId", model.ID, "error", err)
	} else {
		model = fresh
	}
	dto := activityToDTO(model)
	s.pubsub.PublishActivity(dto)
	return dto
}

func (s *ActivityService) CancelActivity(ctx context.Context, environmentID, activityID, requestedBy string) (*types.Activity, error) {
	activityID = strings.TrimSpace(activityID)
	if activityID == "" {
		return nil, errors.New("activity id is required")
	}
	environmentID = cmp.Or(strings.TrimSpace(environmentID), "0")

	model, err := s.db.GetEnvironmentActivity(ctx, database.GetEnvironmentActivityParams{ID: activityID, EnvironmentID: environmentID})
	if err != nil {
		return nil, err
	}
	if model.Type == string(types.ActivityTypeJobRun) || slices.Contains(terminalActivityStatuses, types.ActivityStatus(model.Status)) {
		return nil, ErrActivityNotCancelable
	}

	requestedBy = cmp.Or(strings.TrimSpace(requestedBy), "a user")
	writeCtx := activity.ActivityRuntimeContext(ctx, nil)
	if _, err = s.AppendMessage(writeCtx, activityID, AppendActivityMessageRequest{
		Level:   types.ActivityMessageLevelWarning,
		Message: "Cancellation requested by " + requestedBy,
	}); err != nil {
		slog.DebugContext(ctx, "failed to append cancellation message", "activityId", activityID, "error", err)
	}

	if s.RequestCancel(activityID) {
		return new(activityToDTO(model)), nil
	}

	// Untracked work (e.g. after a process restart, or a queued activity with no
	// runner): finalize directly, but only if it is still active to avoid
	// clobbering a concurrently-completing activity.
	finalized, err := s.db.UpdateActivity(writeCtx, finishedActivity(model, types.ActivityStatusCancelled, cancelledMessage, nil, nil, time.Now().UTC(), true))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrActivityNotCancelable
	}
	if err != nil {
		return nil, fmt.Errorf("failed to cancel activity: %w", err)
	}

	dto := s.publishTerminalSnapshot(writeCtx, finalized)
	return &dto, nil
}

func (s *ActivityService) FailStaleImageUpdateChecks(ctx context.Context) (int64, error) {
	return s.finalizeSwept(ctx, "stale image update check",
		database.ListUnfinishedActivitiesParams{ //exhaustruct:enforce
			Status:        new(string(types.ActivityStatusRunning)),
			Type:          new(string(types.ActivityTypeImageUpdateCheck)),
			ExcludedType:  nil,
			StartedBefore: new(time.Now().UTC().Add(-staleImageUpdateCheckAge)),
			ExcludedIds:   nil,
			PageSize:      math.MaxInt64,
		},
		func(database.ListUnfinishedActivitiesRow) (types.ActivityStatus, string) {
			return types.ActivityStatusFailed, "Image update check failed because it was stale after Arcane restarted"
		},
		"Image update check failed",
	)
}

func (s *ActivityService) finalizeSwept(
	ctx context.Context,
	label string,
	params database.ListUnfinishedActivitiesParams,
	resolve func(database.ListUnfinishedActivitiesRow) (types.ActivityStatus, string),
	finalStep ...string,
) (int64, error) {
	candidates, err := s.db.ListUnfinishedActivities(ctx, params)
	if err != nil {
		return 0, fmt.Errorf("find %s activities: %w", label, err)
	}
	var finalized int64
	var errs []error
	for _, candidate := range candidates {
		status, message := resolve(candidate)
		if status == "" {
			continue
		}
		errMessage := kit.Ternary(status == types.ActivityStatusFailed, new(message), nil)
		if _, completeErr := s.CompleteActivity(ctx, candidate.ID, status, message, errMessage, finalStep...); completeErr != nil {
			errs = append(errs, fmt.Errorf("finalize %s activity %s: %w", label, candidate.ID, completeErr))
			continue
		}
		finalized++
	}
	return finalized, errors.Join(errs...)
}

func (s *ActivityService) FailAbandonedActivities(ctx context.Context) (int64, error) {
	s.runningMu.Lock()
	trackedIDs := slices.Collect(maps.Keys(s.running))
	s.runningMu.Unlock()
	candidates, err := s.db.ListUnfinishedActivities(ctx, database.ListUnfinishedActivitiesParams{ //exhaustruct:enforce
		Status:        nil,
		Type:          nil,
		ExcludedType:  new(string(types.ActivityTypeJobRun)),
		StartedBefore: new(time.Now().UTC().Add(-abandonedActivityGrace)),
		ExcludedIds:   trackedIDs,
		PageSize:      abandonedActivitySweepLimit,
	})
	if err != nil {
		return 0, fmt.Errorf("find abandoned activities: %w", err)
	}
	now := time.Now().UTC()
	durations := make(database.JSON, len(candidates))
	// A worker may have Tracked its activity since the snapshot above.
	s.runningMu.Lock()
	for _, candidate := range candidates {
		if _, tracked := s.running[candidate.ID]; !tracked {
			durations[candidate.ID] = now.Sub(candidate.StartedAt).Milliseconds()
		}
	}
	s.runningMu.Unlock()
	if len(durations) == 0 {
		return 0, nil
	}

	// Status-guarded so a worker completing concurrently wins.
	finalized, err := s.db.FailAbandonedActivities(ctx, database.FailAbandonedActivitiesParams{ //exhaustruct:enforce
		Message:   new("Activity was marked failed because its worker is no longer running"),
		EndedAt:   &now,
		Durations: durations,
	})
	if err != nil {
		return 0, fmt.Errorf("sweep abandoned activities: %w", err)
	}

	for _, item := range finalized {
		s.slots.Release(item.ID)
		s.publishTerminalSnapshot(ctx, item)
	}

	return int64(len(finalized)), nil
}

func (s *ActivityService) ResolveOrphanedQueuedActivities(ctx context.Context, protectedIDs ...string) (int64, error) {
	return s.finalizeSwept(ctx, "orphaned queued",
		database.ListUnfinishedActivitiesParams{ //exhaustruct:enforce
			Status:        new(string(types.ActivityStatusQueued)),
			Type:          nil,
			ExcludedType:  new(string(types.ActivityTypeJobRun)),
			StartedBefore: nil,
			ExcludedIds:   protectedIDs,
			PageSize:      math.MaxInt64,
		},
		func(database.ListUnfinishedActivitiesRow) (types.ActivityStatus, string) {
			return types.ActivityStatusFailed, "Queued activity was interrupted by an Arcane restart"
		},
	)
}

func (s *ActivityService) PatchActivityMetadata(ctx context.Context, activityID string, patch database.JSON) error {
	activityID = strings.TrimSpace(activityID)
	if activityID == "" {
		return errors.New("activity id is required")
	}
	if len(patch) == 0 {
		return nil
	}

	return s.db.InTx(ctx, func(tx *database.Queries) error {
		record, err := tx.GetActivityForUpdate(ctx, activityID)
		if err != nil {
			return fmt.Errorf("failed to load activity: %w", err)
		}
		merged := database.JSON{}
		maps.Copy(merged, record.Metadata)
		maps.Copy(merged, patch)
		if err = tx.SetActivityMetadata(ctx, database.SetActivityMetadataParams{ //exhaustruct:enforce
			Metadata:  merged,
			UpdatedAt: new(time.Now().UTC()),
			ID:        activityID,
		}); err != nil {
			return fmt.Errorf("failed to patch activity metadata: %w", err)
		}
		return nil
	})
}

func (s *ActivityService) ResolveStaleAutoUpdateActivities(ctx context.Context, protectedIDs ...string) (int64, error) {
	return s.finalizeSwept(ctx, "stale auto-update",
		database.ListUnfinishedActivitiesParams{ //exhaustruct:enforce
			Status:        new(string(types.ActivityStatusRunning)),
			Type:          new(string(types.ActivityTypeAutoUpdate)),
			ExcludedType:  nil,
			StartedBefore: nil,
			ExcludedIds:   protectedIDs,
			PageSize:      math.MaxInt64,
		},
		func(candidate database.ListUnfinishedActivitiesRow) (types.ActivityStatus, string) {
			if selfUpdate, _ := candidate.Metadata["selfUpdateTriggered"].(bool); selfUpdate {
				return types.ActivityStatusSuccess, "Auto-update completed — Arcane restarted with the updated image"
			}
			return types.ActivityStatusFailed, "Auto-update interrupted by Arcane restart"
		},
	)
}

func finishedActivity(
	model database.Activity,
	status types.ActivityStatus,
	finalMessage string,
	errMessage *string,
	finalStep []string,
	now time.Time,
	onlyUnfinished bool,
) database.UpdateActivityParams {
	return database.UpdateActivityParams{ //exhaustruct:enforce
		Status:         new(string(status)),
		ResourceName:   nil,
		Progress:       kit.Ternary(status == types.ActivityStatusSuccess, new(100), nil),
		Step:           kit.NonZeroPtr(storedText(cmp.Or(finalStep...))),
		LatestMessage:  kit.NonZeroPtr(storedText(finalMessage)),
		Error:          kit.NonZeroPtr(storedText(kit.FromPtr(errMessage))),
		Metadata:       nil,
		EndedAt:        &now,
		DurationMs:     new(now.Sub(model.StartedAt).Milliseconds()),
		UpdatedAt:      &now,
		ID:             model.ID,
		OnlyUnfinished: onlyUnfinished,
	}
}

func (s *ActivityService) ListActivitiesPaginated(ctx context.Context, environmentID string, params pagination.QueryParams) ([]types.Activity, pagination.Response, error) {
	environmentID = cmp.Or(strings.TrimSpace(environmentID), "0")

	hiddenType := hiddenActivityType(ctx, environmentID, authz.PermActivitiesList)

	// Matches the Activity Center's own search fields.
	var search *string
	if term := strings.TrimSpace(params.Search); term != "" {
		search = new("%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(term) + "%")
	}
	statuses := pagination.FilterValues(params.Filters["status"])
	activityTypes := pagination.FilterValues(params.Filters["type"])
	resourceTypes := pagination.FilterValues(params.Filters["resourceType"])

	totalItems := kit.FromPtr(params.KnownTotal)
	var err error
	if params.NeedsCount() {
		totalItems, err = s.db.CountActivities(ctx, database.CountActivitiesParams{ //exhaustruct:enforce
			EnvironmentID: environmentID,
			HiddenType:    hiddenType,
			Search:        search,
			Statuses:      statuses,
			Types:         activityTypes,
			ResourceTypes: resourceTypes,
		})
		if err != nil {
			return nil, pagination.Response{}, fmt.Errorf("failed to paginate activities: %w", err)
		}
	}

	offset, limit := params.OffsetLimit()
	pageSize := kit.Ternary(limit < 0, math.MaxInt64, int64(limit))
	var activities []database.Activity
	if params.Sort == "" {
		// Active rows sort by created_at (immutable) and terminal rows by ended_at
		// (set once), so a row's position only changes on the active->terminal
		// transition instead of on every progress update.
		activities, err = s.db.ListRecentActivities(ctx, database.ListRecentActivitiesParams{ //exhaustruct:enforce
			EnvironmentID: environmentID,
			HiddenType:    hiddenType,
			Search:        search,
			Statuses:      statuses,
			Types:         activityTypes,
			ResourceTypes: resourceTypes,
			PageSize:      pageSize,
			PageStart:     int64(offset),
		})
	} else {
		sortName := strings.ToLower(params.Sort[:1]) + params.Sort[1:]
		activities, err = s.db.ListActivities(ctx, database.ListActivitiesParams{ //exhaustruct:enforce
			EnvironmentID: environmentID,
			HiddenType:    hiddenType,
			Search:        search,
			Statuses:      statuses,
			Types:         activityTypes,
			ResourceTypes: resourceTypes,
			SortDesc:      kit.Ternary(params.Order == pagination.SortDesc, sortName, ""),
			SortAsc:       kit.Ternary(params.Order == pagination.SortDesc, "", sortName),
			PageSize:      pageSize,
			PageStart:     int64(offset),
		})
	}
	if err != nil {
		return nil, pagination.Response{}, fmt.Errorf("failed to paginate activities: %w", err)
	}
	activities, paginationResp := pagination.Page(params.Params, activities, totalItems)

	out := make([]types.Activity, 0, len(activities))
	for _, item := range activities {
		out = append(out, activityToDTO(item))
	}
	return out, paginationResp, nil
}

func (s *ActivityService) GetActivityDetail(ctx context.Context, environmentID, activityID string, limit int) (*types.ActivityDetail, error) {
	if limit <= 0 || limit > defaultActivityMessages {
		limit = defaultActivityMessages
	}

	model, err := s.db.GetEnvironmentActivity(ctx, database.GetEnvironmentActivityParams{ID: activityID, EnvironmentID: environmentID})
	if err != nil {
		return nil, fmt.Errorf("failed to load activity: %w", err)
	}

	messages, err := s.db.ListActivityMessages(ctx, database.ListActivityMessagesParams{ActivityID: activityID, PageSize: int64(limit)})
	if err != nil {
		return nil, fmt.Errorf("failed to load activity messages: %w", err)
	}

	outMessages := make([]types.ActivityMessage, 0, len(messages))
	for _, message := range slices.Backward(messages) {
		outMessages = append(outMessages, messageToDTO(message))
	}

	return &types.ActivityDetail{ //exhaustruct:enforce
		Activity: activityToDTO(model),
		Messages: outMessages,
	}, nil
}

func (s *ActivityService) PruneHistory(ctx context.Context, retentionDays, maxEntries int) (int64, error) {
	if retentionDays < 0 {
		retentionDays = defaultActivityRetentionDays
	}
	if maxEntries < 0 {
		maxEntries = defaultActivityHistoryLimit
	}

	var deleted int64
	if err := s.db.InTx(ctx, func(tx *database.Queries) error {
		if retentionDays > 0 {
			count, err := tx.DeleteActivitiesBefore(ctx, new(time.Now().UTC().Add(-time.Duration(retentionDays)*24*time.Hour)))
			if err != nil {
				return fmt.Errorf("failed to delete activities older than retention window: %w", err)
			}
			deleted += count
		}
		if maxEntries > 0 {
			count, err := tx.DeleteExcessActivities(ctx, int64(maxEntries))
			if err != nil {
				return fmt.Errorf("failed to delete excess activities: %w", err)
			}
			deleted += count
		}
		return nil
	}); err != nil {
		return 0, err
	}

	return deleted, nil
}

func (s *ActivityService) DeleteHistory(ctx context.Context, environmentID string) (int64, error) {
	environmentID = cmp.Or(strings.TrimSpace(environmentID), "0")

	deleted, err := s.db.DeleteActivityHistory(ctx, database.DeleteActivityHistoryParams{ //exhaustruct:enforce
		EnvironmentID: environmentID,
		HiddenType:    hiddenActivityType(ctx, environmentID, authz.PermActivitiesDelete),
	})
	if err != nil {
		return 0, fmt.Errorf("failed to delete activity history: %w", err)
	}
	return deleted, nil
}

func (s *ActivityService) publishLock(activityID string) *sync.Mutex {
	h := fnv.New32a()
	_, _ = h.Write([]byte(activityID))
	return &s.publishLocks[h.Sum32()%uint32(len(s.publishLocks))]
}

func activityToDTO(model database.Activity) types.Activity {
	return types.Activity{
		ID:                  model.ID,
		EnvironmentID:       model.EnvironmentID,
		SourceEnvironmentID: model.EnvironmentID,
		BatchID:             kit.PointerToOption(model.BatchID).ToPointer(),
		Type:                types.ActivityType(model.Type),
		Status:              types.ActivityStatus(model.Status),
		ResourceType:        kit.PointerToOption(model.ResourceType).ToPointer(),
		ResourceID:          kit.PointerToOption(model.ResourceID).ToPointer(),
		ResourceName:        kit.PointerToOption(model.ResourceName).ToPointer(),
		Progress:            clampProgressPtr(model.Progress),
		Step:                kit.FromPtr(model.Step),
		LatestMessage:       kit.FromPtr(model.LatestMessage),
		StartedBy: func() *types.ActivityStartedBy {
			username := strings.TrimSpace(kit.FromPtr(model.StartedByUsername))
			if username == "" {
				return &types.ActivityStartedBy{Username: "System"}
			}
			return &types.ActivityStartedBy{
				Username:    username,
				UserID:      strings.TrimSpace(kit.FromPtr(model.StartedByUserID)),
				DisplayName: strings.TrimSpace(kit.FromPtr(model.StartedByDisplayName)),
			}
		}(),
		StartedAt:  model.StartedAt,
		EndedAt:    kit.PointerToOption(model.EndedAt).ToPointer(),
		DurationMs: kit.PointerToOption(model.DurationMs).ToPointer(),
		Error:      kit.PointerToOption(model.Error).ToPointer(),
		Metadata:   database.JSONFromMap(model.Metadata),
		CreatedAt:  model.CreatedAt,
		UpdatedAt:  kit.PointerToOption(model.UpdatedAt).ToPointer(),
	}
}

func clampProgressPtr(value *int) *int {
	if value == nil {
		return nil
	}
	return new(min(max(*value, 0), 100))
}

func storedText(value string) string {
	return strings.TrimSpace(strings.ToValidUTF8(strings.ReplaceAll(value, "\x00", ""), "\uFFFD"))
}

func (s *ActivityService) FailInterruptedBackups(ctx context.Context, protectedIDs ...string) error {
	_, err := s.finalizeSwept(ctx, "interrupted backup",
		database.ListUnfinishedActivitiesParams{ //exhaustruct:enforce
			Status:        nil,
			Type:          nil,
			ExcludedType:  nil,
			StartedBefore: nil,
			ExcludedIds:   protectedIDs,
			PageSize:      math.MaxInt64,
		},
		func(candidate database.ListUnfinishedActivitiesRow) (types.ActivityStatus, string) {
			s.runningMu.Lock()
			_, tracked := s.running[candidate.ID]
			s.runningMu.Unlock()
			if action, _ := candidate.Metadata["action"].(string); tracked || !slices.Contains(backupActions, action) {
				return "", ""
			}
			return types.ActivityStatusFailed, "Backup interrupted by Arcane restart"
		},
	)
	return err
}

func (s *ActivityService) SyncJobRun(ctx context.Context, run types.SchedulerRun, name string) error {
	if run.ActivityID == "" {
		return errors.New("job activity ID is required")
	}
	lock := s.publishLock(run.ActivityID)
	lock.Lock()
	defer lock.Unlock()
	model := jobActivity(run, name)
	changed := false
	if err := s.db.InTx(ctx, func(tx *database.Queries) error {
		existing, err := tx.GetActivityForUpdate(ctx, run.ActivityID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil && existing.Type != string(types.ActivityTypeJobRun) {
			return errors.New("job activity identity belongs to another operation")
		}
		if stamp, ok := existing.Metadata["runUpdatedAt"].(string); ok {
			previous, parseErr := time.Parse(time.RFC3339Nano, stamp)
			if parseErr == nil && !previous.Before(run.UpdatedAt) {
				if existing.EnvironmentID == model.EnvironmentID {
					return nil
				}
				existing.EnvironmentID = model.EnvironmentID
				model = existing
			}
		}
		saved, err := tx.SaveJobActivity(ctx, database.SaveJobActivityParams(model))
		if err == nil && saved == 0 {
			return errors.New("job activity identity belongs to another operation")
		}
		changed = true
		return err
	}); err != nil {
		return fmt.Errorf("synchronize job activity: %w", err)
	}
	if changed {
		// Ordinary activities cannot reopen. Job summaries can, after an explicit
		// retry; the publish lock and durable timestamp reject stale snapshots.
		s.pubsub.Reopen(model.ID)
		s.pubsub.PublishActivity(activityToDTO(model))
	}
	return nil
}

func (s *ActivityService) ResolveOrphanedJobRuns(ctx context.Context, finished map[string]types.SchedulerRun, protectedIDs ...string) (int64, error) {
	candidates, err := s.db.ListUnfinishedActivities(ctx, database.ListUnfinishedActivitiesParams{ //exhaustruct:enforce
		Status:        nil,
		Type:          new(string(types.ActivityTypeJobRun)),
		ExcludedType:  nil,
		StartedBefore: nil,
		ExcludedIds:   protectedIDs,
		PageSize:      math.MaxInt64,
	})
	if err != nil {
		return 0, fmt.Errorf("find orphaned job run activities: %w", err)
	}
	var resolved int64
	var errs []error
	for _, candidate := range candidates {
		finalized, resolveErr := s.resolveOrphanedJobRun(ctx, candidate.ID, finished)
		if resolveErr != nil {
			errs = append(errs, fmt.Errorf("finalize orphaned job run activity %s: %w", candidate.ID, resolveErr))
			continue
		}
		if finalized {
			resolved++
		}
	}
	return resolved, errors.Join(errs...)
}

func (s *ActivityService) resolveOrphanedJobRun(ctx context.Context, activityID string, finished map[string]types.SchedulerRun) (bool, error) {
	lock := s.publishLock(activityID)
	lock.Lock()
	defer lock.Unlock()
	var model database.Activity
	unfinished := false
	if err := s.db.InTx(ctx, func(tx *database.Queries) error {
		existing, err := tx.GetActivityForUpdate(ctx, activityID)
		if err != nil {
			return err
		}
		unfinished = !slices.Contains(terminalActivityStatuses, types.ActivityStatus(existing.Status))
		if !unfinished {
			return nil
		}
		run, found := finished[activityID]
		if !found {
			trigger, _ := existing.Metadata["trigger"].(string)
			domainActivityID, _ := existing.Metadata["domainActivityId"].(string)
			run = types.SchedulerRun{
				ActivityID:    existing.ID,
				ID:            kit.FromPtr(existing.BatchID),
				JobID:         kit.FromPtr(existing.ResourceID),
				EnvironmentID: existing.EnvironmentID,
				Trigger:       trigger,
				RequestedBy:   kit.FromPtr(existing.StartedByUserID),
				Status:        types.RunStatusFailed,
				CreatedAt:     existing.StartedAt,
				UpdatedAt:     time.Now().UTC(),
				Outcome: types.SchedulerOutcome{
					Status:     types.RunStatusFailed,
					Message:    "Job run no longer exists; its result was not recorded",
					ActivityID: domainActivityID,
				},
			}
		}
		model = jobActivity(run, kit.FromPtr(existing.ResourceName))
		_, err = tx.SaveJobActivity(ctx, database.SaveJobActivityParams(model))
		return err
	}); err != nil {
		return false, err
	}
	if unfinished {
		s.pubsub.PublishActivity(activityToDTO(model))
	}
	return unfinished, nil
}

func jobActivity(run types.SchedulerRun, name string) database.Activity {
	status := types.ActivityStatusQueued
	switch run.Status {
	case types.RunStatusRunning:
		status = types.ActivityStatusRunning
	case types.RunStatusSucceeded, types.RunStatusSkipped:
		status = types.ActivityStatusSuccess
	case types.RunStatusFailed, types.RunStatusPartial, types.RunStatusNeedsAttention:
		status = types.ActivityStatusFailed
	case types.RunStatusCanceled:
		status = types.ActivityStatusCancelled
	case types.RunStatusQueued, types.RunStatusWaiting, types.RunStatusRetrying:
	}
	message := storedText(cmp.Or(run.Outcome.Message, name+": "+string(run.Status)))
	createdAt, updatedAt := run.CreatedAt.UTC(), run.UpdatedAt.UTC()
	terminal := slices.Contains(terminalActivityStatuses, status)
	return database.Activity{ //exhaustruct:enforce
		ID:                   run.ActivityID,
		CreatedAt:            createdAt,
		UpdatedAt:            &updatedAt,
		EnvironmentID:        run.EnvironmentID,
		BatchID:              new(run.ID),
		Type:                 string(types.ActivityTypeJobRun),
		Status:               string(status),
		ResourceType:         new("job"),
		ResourceID:           new(run.JobID),
		ResourceName:         new(name),
		Progress:             nil,
		StartedByUserID:      kit.NonZeroPtr(run.RequestedBy),
		StartedByUsername:    kit.NonZeroPtr(run.RequestedBy),
		StartedByDisplayName: nil,
		StartedAt:            createdAt,
		Step:                 new(string(run.Status)),
		LatestMessage:        &message,
		EndedAt:              kit.Ternary(terminal, &updatedAt, nil),
		DurationMs:           kit.Ternary(terminal, new(max(int64(0), updatedAt.Sub(createdAt).Milliseconds())), nil),
		Error:                kit.Ternary(status == types.ActivityStatusFailed, &message, nil),
		Metadata: database.JSON{
			"jobId":            run.JobID,
			"runId":            run.ID,
			"environmentId":    run.EnvironmentID,
			"jobStatus":        string(run.Status),
			"trigger":          run.Trigger,
			"attemptCount":     run.AttemptCount,
			"runUpdatedAt":     updatedAt.Format(time.RFC3339Nano),
			"domainActivityId": run.Outcome.ActivityID,
		},
	}
}

func normalizeRemoteActivityParams(params pagination.QueryParams) pagination.QueryParams {
	params.Start = max(params.Start, 0)
	switch {
	case params.Limit == -1:
	case params.Limit <= 0:
		params.Limit = 20
	case params.Limit > remoteActivityPageCeiling:
		params.Limit = remoteActivityPageCeiling
	}
	return params
}

func collectActivityWindow(params pagination.Params, fetchPage func(start, limit int) ([]types.Activity, pagination.Response, error)) ([]types.Activity, pagination.Response, error) {
	if params.Limit == -1 {
		return fetchPage(0, -1)
	}
	window := params.Start + params.Limit
	var rows []types.Activity
	var page pagination.Response
	for len(rows) < window {
		limit := min(remoteActivityPageCeiling, window-len(rows))
		items, metadata, err := fetchPage(len(rows), limit)
		if err != nil {
			return nil, pagination.Response{}, err
		}
		rows = append(rows, items...)
		page = metadata
		if len(items) < limit || !page.HasNextPage {
			break
		}
	}
	return rows, page, nil
}

func (s *ActivityService) ListRemoteActivities(
	ctx context.Context,
	environmentID string,
	remote []types.Activity,
	remotePage pagination.Response,
	params pagination.QueryParams,
) ([]types.Activity, pagination.Response, error) {
	params = normalizeRemoteActivityParams(params)
	knownTotal := params.KnownTotal
	activities, localPage, err := collectActivityWindow(params.Params, func(start, limit int) ([]types.Activity, pagination.Response, error) {
		local := params
		local.Start, local.Limit, local.KnownTotal = start, limit, knownTotal
		items, page, err := s.ListActivitiesPaginated(ctx, environmentID, local)
		knownTotal = &page.TotalItems
		return items, page, err
	})
	if err != nil {
		return nil, pagination.Response{}, err
	}
	for _, item := range remote {
		item.EnvironmentID = environmentID
		activities = append(activities, item)
	}
	total := max(remotePage.TotalItems, 0) + localPage.TotalItems
	config := pagination.Config[types.Activity]{SortBindings: []pagination.SortBinding[types.Activity]{{
		Fn: func(a, b types.Activity) int { return compareActivities(a, b, params) },
	}}}
	hasNextPage := remotePage.HasNextPage || localPage.HasNextPage || len(activities) > params.Start+params.Limit
	pageParams := params
	pageParams.Order = pagination.SortAsc
	activities = config.OrderAndPaginate(activities, pageParams)
	if params.SkipCount && params.Limit != -1 {
		return activities, pagination.Response{
			TotalPages:   pagination.UnknownTotal,
			TotalItems:   pagination.UnknownTotal,
			CurrentPage:  params.Start/params.Limit + 1,
			ItemsPerPage: params.Limit,
			HasNextPage:  hasNextPage,
		}, nil
	}
	return activities, pagination.BuildResponse(total, 0, params), nil
}

func (s *ActivityService) AggregateActivities(ctx context.Context, params pagination.QueryParams) (types.Paginated[types.Activity], error) {
	collection, err := httpx.CollectEnvironments[types.Paginated[types.Activity]](ctx, url.Values{"includeTotal": {"true"}})
	if err != nil {
		return types.Paginated[types.Activity]{}, err
	}

	pages := make([]pagination.EnvironmentPage[types.Activity], 0, len(collection.Results))
	var totalPages int64
	var hasNextPage bool
	for _, result := range collection.Results {
		pages = append(pages, pagination.EnvironmentPage[types.Activity]{
			Environment:    result.Environment,
			Items:          result.Value.Data,
			Total:          result.Value.Pagination.TotalItems,
			TotalAvailable: cmp.Or(result.Value.Pagination.GrandTotalItems, result.Value.Pagination.TotalItems),
		})
		totalPages = max(totalPages, result.Value.Pagination.TotalPages)
		hasNextPage = hasNextPage || result.Value.Pagination.HasNextPage
	}
	data, resp := pagination.MergeEnvironmentPages(pagination.Config[types.Activity]{
		SortBindings: []pagination.SortBinding[types.Activity]{{
			Key: kit.Ternary(params.Sort == "environment", "", params.Sort),
			Fn: func(a, b types.Activity) int {
				return compareActivities(a, b, pagination.QueryParams{SortParams: pagination.SortParams{Sort: kit.Ternary(params.Sort == "environment", "", params.Sort)}})
			},
		}},
	}, pages, pagination.QueryParams{
		SearchQuery: params.SearchQuery,
		SortParams: pagination.SortParams{
			Sort:  params.Sort,
			Order: kit.Ternary(params.Sort == "", pagination.SortAsc, params.Order),
		},
		Params:  pagination.Params{Limit: -1},
		Filters: params.Filters,
	})
	page := pagination.BuildResponse(resp.TotalItems, resp.GrandTotalItems, params)

	return types.Paginated[types.Activity]{
		Success: true,
		Data:    data,
		Pagination: types.PaginationResponse{
			TotalPages:      max(totalPages, 1),
			TotalItems:      page.TotalItems,
			CurrentPage:     page.CurrentPage,
			ItemsPerPage:    page.ItemsPerPage,
			GrandTotalItems: page.GrandTotalItems,
			HasNextPage:     hasNextPage,
		},
		FailedEnvironments: collection.Failures,
	}, nil
}

func compareActivities(a, b types.Activity, params pagination.QueryParams) int {
	if params.Sort == "" {
		aActive := a.Status == types.ActivityStatusQueued || a.Status == types.ActivityStatusRunning
		bActive := b.Status == types.ActivityStatusQueued || b.Status == types.ActivityStatusRunning
		if aActive != bActive {
			return kit.Ternary(aActive, -1, 1)
		}
		aTime, bTime := a.CreatedAt, b.CreatedAt
		if a.EndedAt != nil {
			aTime = *a.EndedAt
		}
		if b.EndedAt != nil {
			bTime = *b.EndedAt
		}
		return cmp.Or(bTime.Compare(aTime), strings.Compare(b.ID, a.ID))
	}

	var result int
	switch params.Sort {
	case "environmentId":
		result = strings.Compare(a.EnvironmentID, b.EnvironmentID)
	case "type":
		result = cmp.Compare(a.Type, b.Type)
	case "status":
		result = cmp.Compare(a.Status, b.Status)
	case "resourceType":
		result = strings.Compare(kit.FromPtr(a.ResourceType), kit.FromPtr(b.ResourceType))
	case "resourceName":
		result = strings.Compare(kit.FromPtr(a.ResourceName), kit.FromPtr(b.ResourceName))
	case "startedAt":
		result = a.StartedAt.Compare(b.StartedAt)
	case "createdAt":
		result = a.CreatedAt.Compare(b.CreatedAt)
	case "updatedAt":
		result = kit.FromPtr(a.UpdatedAt).Compare(kit.FromPtr(b.UpdatedAt))
	case "endedAt":
		result = kit.FromPtr(a.EndedAt).Compare(kit.FromPtr(b.EndedAt))
	case "durationMs":
		result = cmp.Compare(kit.FromPtr(a.DurationMs), kit.FromPtr(b.DurationMs))
	}
	if params.Order == pagination.SortDesc {
		result = -result
	}
	return cmp.Or(result, strings.Compare(a.ID, b.ID))
}
