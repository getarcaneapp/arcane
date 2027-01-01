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
		scans       map[liveScanKey]*liveSession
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
		session    *liveSession
		stopLookup context.CancelFunc
		progress   int
	}

	liveScanKey struct {
		environmentID string
		userID        string
		batchID       string
	}

	liveSession struct {
		updates               chan types.ApnsActivityState
		scanKey               liveScanKey
		start                 sync.Once
		total, done, progress int
		failed, cancelled     int
	}
)

const (
	liveActivityType = "live_activity"
	liveStartDelay   = 5 * time.Second
	scanBatchGrace   = 2 * time.Second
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
		paired := false
		if s.Enabled(ctx) && !s.repairRequired(ctx) {
			var err error
			if paired, err = s.db.HasApnsDevices(ctx); err != nil {
				slog.WarnContext(ctx, "Failed to check Live Activity devices", "error", err)
				continue
			}
		}
		if !paired && stop != nil {
			stop()
			stop = nil
		}
		if paired && stop == nil {
			watchCtx, cancel := context.WithCancel(ctx)
			tracker := &liveTracker{
				service:     s,
				resolveName: environments.Service().ResolveEnvironmentName,
				runs:        map[liveKey]liveRun{},
				scans:       map[liveScanKey]*liveSession{},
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
	l.mu.Lock()
	defer l.mu.Unlock()
	visible := map[string]bool{}
	for _, item := range event.Activities {
		visible[item.ID] = true
		l.record(ctx, item)
	}
	if event.Type != "snapshot" {
		return
	}
	for key, run := range l.runs {
		if key.environmentID != event.EnvironmentID {
			continue
		}
		if visible[key.id] {
			if run.stopLookup != nil {
				run.stopLookup()
				l.runs[key] = liveRun{
					updated:  run.updated,
					session:  run.session,
					progress: run.progress,
				}
			}
		} else if run.stopLookup == nil {
			lookupCtx, cancel := context.WithCancel(ctx)
			l.runs[key] = liveRun{
				updated:    run.updated,
				session:    run.session,
				progress:   run.progress,
				stopLookup: cancel,
			}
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
	l.mu.Lock()
	defer l.mu.Unlock()
	l.record(ctx, item)
}

// Hold l.mu across a snapshot so a waking watcher sees the entire batch.
func (l *liveTracker) record(ctx context.Context, item types.Activity) {
	if item.ID == "" || item.EnvironmentID == "" {
		return
	}
	key := liveKey{environmentID: item.EnvironmentID, id: item.ID}
	updated := cmp.Or(kit.FromPtr(item.UpdatedAt), kit.FromPtr(item.EndedAt), item.StartedAt)
	run, exists := l.runs[key]
	if ctx.Err() != nil || updated.Before(run.updated) {
		return
	}
	// A shared snapshot may arrive after the terminal callback. Only a newer retry can reopen the ID.
	ended, finished := l.finished.Peek(key)
	if finished && !updated.After(ended) {
		return
	}
	active := item.Status == types.ActivityStatusQueued || item.Status == types.ActivityStatusRunning
	if !active {
		l.finished.Set(cache.Entry[liveKey, time.Time]{Key: key, Value: updated})
		// Remote snapshots can first show a batch member after it has finished.
		if !exists && (finished || item.Type != types.ActivityTypeVulnerabilityScan || kit.FromPtr(item.BatchID) == "") {
			return
		}
	}

	session := run.session
	if !exists {
		session = l.sessionFor(item)
		if session == nil {
			return
		}
		session.total++
		if active {
			session.start.Do(func() { go l.watch(ctx, key, activityTitle(item), session) })
		}
	}
	progress := min(max(kit.FromPtr(item.Progress), 0), 100)
	if active {
		l.runs[key] = liveRun{
			updated:    updated,
			session:    session,
			stopLookup: run.stopLookup,
			progress:   progress,
		}
	} else {
		if run.stopLookup != nil {
			run.stopLookup()
		}
		delete(l.runs, key)
		progress = 100
		session.done++
		switch item.Status {
		case types.ActivityStatusFailed:
			session.failed++
		case types.ActivityStatusCancelled:
			session.cancelled++
		}
	}
	session.progress += progress - run.progress
	state := activityState(item)
	if session.total > 1 {
		state = session.scanState()
	}
	// Discard stale progress even while the final state is held for the next wave.
	select {
	case <-session.updates:
	default:
	}
	if session.done == session.total && session.scanKey.userID != "" {
		if session.scanKey.batchID != "" {
			// Scan All submits requests in waves. A brief gap need not end the batch.
			total := session.total
			time.AfterFunc(scanBatchGrace, func() {
				l.mu.Lock()
				defer l.mu.Unlock()
				if l.scans[session.scanKey] == session && session.total == total {
					delete(l.scans, session.scanKey)
					session.updates <- state
				}
			})
			return
		}
		delete(l.scans, session.scanKey)
	}
	session.updates <- state
}

func (l *liveTracker) sessionFor(item types.Activity) *liveSession {
	userID := strings.TrimSpace(kit.FromPtr(item.StartedBy).UserID)
	if userID == "" || userID == "agent" || (item.Type == types.ActivityTypeJobRun && item.Metadata["trigger"] != "manual") {
		return nil
	}
	var scanKey liveScanKey
	if item.Type == types.ActivityTypeVulnerabilityScan {
		// Clients without batch IDs share one session for overlapping scans by the same user.
		scanKey = liveScanKey{
			environmentID: item.EnvironmentID,
			userID:        userID,
			batchID:       kit.FromPtr(item.BatchID),
		}
		if session := l.scans[scanKey]; session != nil {
			return session
		}
	}
	session := &liveSession{updates: make(chan types.ApnsActivityState, 1), scanKey: scanKey}
	if item.Type == types.ActivityTypeVulnerabilityScan {
		l.scans[scanKey] = session
	}
	return session
}

func (s *liveSession) scanState() types.ApnsActivityState {
	phase, state := fmt.Sprintf("%d of %d scans finished", s.done, s.total), "running"
	if s.done == s.total {
		switch {
		case s.failed > 0:
			phase, state = "Failed", "failure"
		case s.cancelled > 0:
			phase, state = "Cancelled", "failure"
		default:
			phase, state = "Complete", "success"
		}
	}
	return types.ApnsActivityState{ //exhaustruct:enforce
		Phase:    phase,
		State:    state,
		Progress: new(float64(s.progress) / float64(100*s.total)),
	}
}

func (l *liveTracker) watch(ctx context.Context, key liveKey, title string, session *liveSession) {
	// Let short operations finish and start longer ones at their latest progress.
	select {
	case <-ctx.Done():
	case <-time.After(liveStartDelay):
	}

	// During the grace period wait for the next wave or the delayed end.
	for ctx.Err() == nil {
		var state types.ApnsActivityState
		select {
		case <-ctx.Done():
			continue
		case state = <-session.updates:
		}
		if state.State != "running" {
			break
		}
		l.mu.Lock()
		if session.done == session.total {
			l.mu.Unlock()
			continue
		}
		if session.total > 1 || session.scanKey.batchID != "" {
			title = "Vulnerability scans"
		}
		if session.total > 1 {
			state = session.scanState()
		}
		l.mu.Unlock()
		l.deliver(ctx, key, title, state, session.updates)
		break
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	if l.scans[session.scanKey] == session {
		delete(l.scans, session.scanKey)
	}
	if session.done == session.total {
		return
	}
	// A cancelled or expired delivery may still have displaced remote members.
	for member, run := range l.runs {
		if run.session == session {
			if run.stopLookup != nil {
				run.stopLookup()
			}
			delete(l.runs, member)
		}
	}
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
		for batch := range slices.Chunk(recipients, maxRecipients) {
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
		status, _, result, postErr := s.postEvent(ctx, channelID, raw, signer)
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
