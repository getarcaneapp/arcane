package apns

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"

	kit "kit.getarcane.app"
	"kit.getarcane.app/cache"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	"getarcane.dev/arcane/v3/internal/common"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/types/v3"
)

type (
	liveTracker struct {
		service     *ApnsService
		resolveName func(context.Context, string) string
		runs        map[liveKey]liveRun
		finished    cache.Cache[liveKey, time.Time]
		mu          sync.Mutex
	}

	liveKey struct {
		environmentID string
		id            string
	}

	liveBatch struct {
		eventID    string
		recipients []string
	}

	liveRun struct {
		updated    time.Time
		updates    chan types.ApnsActivityState
		stopLookup context.CancelFunc
	}
)

const (
	liveActivityType = "live_activity"
	liveLifetime     = 8 * time.Hour
)

func (s *ApnsService) notifyDevicesChanged() {
	select {
	case s.devicesChanged <- struct{}{}:
	default:
	}
}

func (s *ApnsService) RunLiveActivities(ctx context.Context, activities *activityInternal.Module, environments *environmentInternal.Module) {
	unsubscribe := s.settings.SubscribeSettingsChanges([]string{"apnsEnabled"}, func([]types.SettingUpdate) { s.notifyDevicesChanged() })
	defer unsubscribe()
	s.notifyDevicesChanged()
	var stop func()
	for {
		select {
		case <-ctx.Done():
			if stop != nil {
				stop()
			}
			return
		case <-s.devicesChanged:
		}
		var count int64
		if s.Enabled(ctx) && !s.repairRequired(ctx) {
			if err := s.db.WithContext(ctx).Model(&Device{}).Count(&count).Error; err != nil {
				slog.WarnContext(ctx, "Failed to check Live Activity devices", "error", err)
				continue
			}
		}
		if count == 0 && stop != nil {
			stop()
			stop = nil
		}
		if count > 0 && stop == nil {
			watchCtx, cancel := context.WithCancel(ctx)
			tracker := &liveTracker{
				service:     s,
				resolveName: environments.Service().ResolveEnvironmentName,
				runs:        map[liveKey]liveRun{},
				finished:    cache.Cache[liveKey, time.Time]{Capacity: 8192},
			}
			unsub := tracker.subscribe(watchCtx, activities.Service())
			stop = func() { unsub(); cancel() }
			go tracker.watchRemote(watchCtx, activities.Handler(), environments.Handler())
		}
	}
}

func (l *liveTracker) subscribe(ctx context.Context, activities *activityInternal.ActivityService) func() {
	unsubscribe := activities.Changes.Subscribe(func(item types.Activity) { l.publish(ctx, item) })
	items, _, err := activities.ListActivitiesPaginated(ctx, environmentInternal.LocalEnvironmentID, pagination.QueryParams{
		Limit:   -1,
		Filters: map[string]string{"status": "queued,running"},
	})
	if err != nil {
		slog.WarnContext(ctx, "Failed to load active local activities", "error", err)
	}
	for _, item := range items {
		l.publish(ctx, item)
	}
	return unsubscribe
}

func (l *liveTracker) watchRemote(ctx context.Context, activities *activityInternal.ActivityHandler, environments *environmentInternal.EnvironmentHandler) {
	// Share the manager's stream pollers even without an open client. Each send checks the recipient's own grants.
	permissions := authz.NewPermissionSet()
	permissions.AddGlobal(authz.PermEnvironmentsList, authz.PermActivitiesList, authz.PermActivitiesRead)
	ctx = context.WithValue(ctx, middleware.ContextKeyUserPermissions, permissions)
	events := make(chan types.ActivityStreamEvent)
	go environments.RunRemoteChangePollers(ctx, permissions)
	go activities.RunRemoteStreamPollers(ctx, permissions, 100, events)
	for {
		select {
		case <-ctx.Done():
			return
		case event := <-events:
			l.remoteSnapshot(ctx, activities, event)
		}
	}
}

func (l *liveTracker) remoteSnapshot(ctx context.Context, activities *activityInternal.ActivityHandler, event types.ActivityStreamEvent) {
	visible := map[string]bool{}
	for _, item := range event.Activities {
		visible[item.ID] = true
		l.publish(ctx, item)
	}
	if event.Type != "snapshot" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for key, run := range l.runs {
		if key.environmentID != event.EnvironmentID {
			continue
		}
		if visible[key.id] {
			if run.stopLookup != nil {
				run.stopLookup()
				l.runs[key] = liveRun{updated: run.updated, updates: run.updates}
			}
		} else if run.stopLookup == nil {
			lookupCtx, cancel := context.WithCancel(ctx)
			l.runs[key] = liveRun{updated: run.updated, updates: run.updates, stopLookup: cancel}
			go l.followMissing(lookupCtx, activities, key)
		}
	}
}

// A displaced row can still be running, and unchanged first pages produce no further snapshots.
func (l *liveTracker) followMissing(ctx context.Context, activities *activityInternal.ActivityHandler, key liveKey) {
	for ctx.Err() == nil {
		lookupCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		detail, err := activities.GetActivity(lookupCtx, &activityInternal.GetActivityInput{
			EnvironmentID: key.environmentID, ActivityID: key.id, Limit: 1,
		})
		cancel()
		if err == nil && detail.Body.Data.Activity.ID == key.id {
			l.publish(ctx, detail.Body.Data.Activity)
		} else if err != nil && ctx.Err() == nil {
			slog.DebugContext(ctx, "Failed to look up displaced Live Activity", "activityId", key.id, "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(10 * time.Second):
		}
	}
}

func (l *liveTracker) publish(ctx context.Context, item types.Activity) {
	if item.ID == "" || item.EnvironmentID == "" {
		return
	}
	key := liveKey{environmentID: item.EnvironmentID, id: item.ID}
	updated := cmp.Or(kit.FromPtr(item.UpdatedAt), kit.FromPtr(item.EndedAt), item.StartedAt)
	l.mu.Lock()
	defer l.mu.Unlock()
	run, exists := l.runs[key]
	if ctx.Err() != nil || updated.Before(run.updated) {
		return
	}
	// A shared snapshot may arrive after the terminal callback. Only a newer retry can reopen the ID.
	if ended, ok := l.finished.Peek(key); ok && !updated.After(ended) {
		return
	}
	state := activityState(item)
	switch {
	case item.Status != types.ActivityStatusQueued && item.Status != types.ActivityStatusRunning:
		l.finished.Set(cache.Entry[liveKey, time.Time]{Key: key, Value: updated})
		if !exists {
			return
		}
		if run.stopLookup != nil {
			run.stopLookup()
		}
		delete(l.runs, key)
	case !exists:
		updates := make(chan types.ApnsActivityState, 1)
		l.runs[key] = liveRun{updated: updated, updates: updates}
		title := activityTitle(item)
		go func() {
			l.deliver(ctx, key, title, state, updates)
			l.mu.Lock()
			if current := l.runs[key]; current.updates == updates {
				if current.stopLookup != nil {
					current.stopLookup()
				}
				delete(l.runs, key)
			}
			l.mu.Unlock()
		}()
		return
	default:
		l.runs[key] = liveRun{updated: updated, updates: run.updates, stopLookup: run.stopLookup}
	}
	// Never wait for the relay under an activity's publish lock. Only the newest pending state matters.
	select {
	case <-run.updates:
	default:
	}
	run.updates <- state
}

func (l *liveTracker) deliver(ctx context.Context, key liveKey, title string, state types.ApnsActivityState, updates <-chan types.ApnsActivityState) {
	ctx, cancel := context.WithTimeout(ctx, liveLifetime)
	defer cancel()
	id := uuid.New().String()
	name := truncate(l.resolveName(ctx, key.environmentID), 100)
	attributes := &types.ApnsActivityAttributes{ //exhaustruct:enforce
		ActivityID:      id,
		Title:           title,
		SymbolName:      "waveform.path.ecg",
		EnvironmentName: name,
	}
	started := 0
	var pending []liveBatch
	var send <-chan time.Time
start:
	for backoff := time.Second; ; backoff = min(backoff*2, 30*time.Second) {
		queued, remaining, err := l.service.sendLive(ctx, key.environmentID, types.ApnsLiveActivity{
			Event:          "start",
			AttributesType: "DeployActivityAttributes",
			Attributes:     attributes,
			ContentState:   state,
		}, pending)
		pending = remaining
		started += queued
		if err == nil || ctx.Err() != nil {
			break
		}
		slog.WarnContext(ctx, "Failed to start Live Activity", "activityId", key.id, "error", err)
		if !errors.Is(err, common.ErrApnsRelay) {
			break
		}
		retry := time.After(backoff)
		for {
			select {
			case <-ctx.Done():
				return
			case state = <-updates:
				if state.State != "running" {
					if started == 0 {
						return
					}
					// End any batches that succeeded before the failure.
					send = time.After(time.Second)
					break start
				}
			case <-retry:
				continue start
			}
		}
	}
	// ActivityKit orders by whole seconds. Keep the latest progress while waiting for the next send.
	next := time.Now().Add(time.Second)
	retries := 0
	for {
		select {
		case <-ctx.Done():
			return
		case update := <-updates:
			if update.Phase == state.Phase && update.State == state.State && kit.PointerToOption(update.Progress) == kit.PointerToOption(state.Progress) {
				continue
			}
			state = update
			if started == 0 {
				if state.State != "running" {
					return
				}
				continue
			}
			retries = 0
			send = time.After(time.Until(next))
			continue
		case <-send:
			send = nil
		}
		event, dismissal := "update", int64(0)
		if state.State != "running" {
			event = "end"
			dismissal = time.Now().Add(kit.Ternary(state.Phase == "Failed", 8*time.Second, 4*time.Second)).Unix()
		}
		queued, _, sendErr := l.service.sendLive(ctx, key.environmentID, types.ApnsLiveActivity{
			Event:         event,
			ActivityID:    id,
			ContentState:  state,
			DismissalDate: dismissal,
		}, nil)
		if sendErr != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "Failed to send Live Activity", "activityId", key.id, "event", event, "error", sendErr)
		}
		next = time.Now().Add(time.Second)
		// Token registration can lag a fast operation. The relay consumes even a zero-delivery event ID.
		if queued < started && retries < 4 {
			send = time.After(time.Second << retries)
			retries++
		} else if event == "end" {
			return
		}
	}
}

func (s *ApnsService) sendLive(ctx context.Context, environmentID string, activity types.ApnsLiveActivity, pending []liveBatch) (int, []liveBatch, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	recipients, err := s.recipients(ctx, environmentID, liveActivityType)
	if err != nil || len(recipients) == 0 {
		return 0, pending, err
	}
	channelID, signer, err := s.EnsureChannel(ctx)
	if err != nil {
		return 0, pending, err
	}
	attributes := kit.FromPtr(activity.Attributes)
	if pending == nil {
		for batch := range slices.Chunk(recipients, 500) {
			pending = append(pending, liveBatch{eventID: uuid.New().String(), recipients: batch})
		}
	} else {
		// A timed-out start may already be queued. Recheck access without moving devices between event IDs.
		allowed := make(map[string]bool, len(recipients))
		for _, id := range recipients {
			allowed[id] = true
		}
		for i, batch := range pending {
			ids := slices.DeleteFunc(batch.recipients, func(id string) bool { return !allowed[id] })
			pending[i] = liveBatch{eventID: batch.eventID, recipients: ids}
		}
	}
	total := 0
	for i, batch := range pending {
		if len(batch.recipients) == 0 {
			continue
		}
		raw, marshalErr := json.Marshal(types.ApnsEnvelope{
			Version:         1,
			Type:            liveActivityType,
			EventID:         batch.eventID,
			ChannelID:       channelID,
			OccurredAt:      time.Now().UTC(),
			RecipientIDs:    batch.recipients,
			EnvironmentID:   environmentID,
			EnvironmentName: attributes.EnvironmentName,
			Title:           attributes.Title,
			Body:            kit.Ternary(activity.Event == "start", truncate(activity.ContentState.Phase+" · "+attributes.EnvironmentName, maxBodyLen), ""),
			LiveActivity:    &activity,
		})
		if marshalErr != nil {
			return total, pending[i:], fmt.Errorf("marshal Live Activity: %w", marshalErr)
		}
		status, _, result, postErr := s.postEvent(ctx, raw, signer)
		if postErr != nil {
			return total, pending[i:], postErr
		}
		if status == http.StatusTooManyRequests || status == http.StatusRequestTimeout || status >= 500 {
			return total, pending[i:], fmt.Errorf("live activity relay returned %d: %w", status, common.ErrApnsRelay)
		}
		if status != http.StatusAccepted && status != http.StatusOK {
			return total, pending[i:], fmt.Errorf("live activity relay returned %d", status)
		}
		if activity.Event == "start" && result.Duplicate {
			// The relay omits the original count, so allow every eligible phone time to register its token.
			total += len(batch.recipients)
		} else {
			total += result.Queued
		}
	}
	return total, nil, nil
}

func activityTitle(item types.Activity) string {
	name := string(item.Type)
	if item.Type == types.ActivityTypeResourceAction {
		action, _ := item.Metadata["action"].(string)
		name = cmp.Or(action, name)
	}
	name = strings.ReplaceAll(cmp.Or(name, "activity"), "_", " ")
	name = strings.ToUpper(name[:1]) + name[1:]
	if target := strings.TrimSpace(kit.FromPtr(item.ResourceName)); target != "" {
		name += ": " + target
	}
	return truncate(name, maxTitleLen)
}

func activityState(item types.Activity) types.ApnsActivityState {
	phase, state := cmp.Or(strings.TrimSpace(item.Step), "Running"), "running"
	switch item.Status {
	case types.ActivityStatusQueued:
		phase = "Queued"
	case types.ActivityStatusRunning:
	case types.ActivityStatusSuccess:
		phase, state = "Complete", "success"
	case types.ActivityStatusFailed:
		phase, state = "Failed", "failure"
	case types.ActivityStatusCancelled:
		phase, state = "Cancelled", "failure"
	}
	return types.ApnsActivityState{ //exhaustruct:enforce
		Phase: truncate(phase, 100),
		State: state,
		Progress: func() *float64 {
			if item.Status == types.ActivityStatusSuccess {
				return new(1.0)
			}
			if progress, ok := kit.PointerToOption(item.Progress).Get(); ok {
				return new(float64(min(max(progress, 0), 100)) / 100)
			}
			return nil
		}(),
	}
}
