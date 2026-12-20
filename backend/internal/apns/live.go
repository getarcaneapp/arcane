package apns

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"

	kit "kit.getarcane.app"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/types/v3"
)

type (
	liveTracker struct {
		service     *ApnsService
		resolveName func(context.Context, string) string
		runs        map[liveKey]*liveRun
		mu          sync.Mutex
	}

	liveKey struct {
		environmentID string
		id            string
	}

	liveRun struct {
		updated time.Time
		updates chan types.ApnsActivityState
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
				runs:        make(map[liveKey]*liveRun),
			}
			unsub := activities.Service().Changes.Subscribe(func(item types.Activity) { tracker.publish(watchCtx, item) })
			stop = func() { unsub(); cancel() }
			go tracker.watchRemote(watchCtx, activities.Handler(), environments.Handler())
		}
	}
}

func (l *liveTracker) watchRemote(ctx context.Context, activities *activityInternal.ActivityHandler, environments *environmentInternal.EnvironmentHandler) {
	// Share the manager's stream pollers even without an open client. Each send checks the recipient's own grants.
	permissions := authz.NewPermissionSet()
	permissions.AddGlobal(authz.PermEnvironmentsList, authz.PermActivitiesList)
	events := make(chan types.ActivityStreamEvent)
	go environments.RunRemoteChangePollers(ctx, permissions)
	go activities.RunRemoteStreamPollers(ctx, permissions, 100, events)
	for {
		select {
		case <-ctx.Done():
			return
		case event := <-events:
			for _, item := range event.Activities {
				l.publish(ctx, item)
			}
		}
	}
}

func (l *liveTracker) publish(ctx context.Context, item types.Activity) {
	if item.ID == "" || item.EnvironmentID == "" || ctx.Err() != nil {
		return
	}
	key := liveKey{environmentID: item.EnvironmentID, id: item.ID}
	updated := cmp.Or(kit.FromPtr(item.UpdatedAt), item.StartedAt)
	l.mu.Lock()
	defer l.mu.Unlock()
	run := l.runs[key]
	active := item.Status == types.ActivityStatusQueued || item.Status == types.ActivityStatusRunning
	if run == nil && !active {
		return // Completed history in a remote snapshot is not a new activity.
	}
	if run != nil && updated.Before(run.updated) {
		return
	}
	state := activityState(item)
	if run == nil {
		run = &liveRun{updated: updated, updates: make(chan types.ApnsActivityState, 1)}
		l.runs[key] = run
		title := activityTitle(item)
		go func() {
			l.deliver(ctx, key, title, state, run.updates)
			l.mu.Lock()
			if l.runs[key] == run {
				delete(l.runs, key)
			}
			l.mu.Unlock()
		}()
		return
	}
	if !active {
		delete(l.runs, key) // A retried job may immediately reuse the same activity ID.
	}
	run.updated = updated
	// Never wait for the relay under an activity's publish lock. Only the newest pending state matters.
	select {
	case <-run.updates:
	default:
	}
	run.updates <- state
}

func (l *liveTracker) deliver(ctx context.Context, key liveKey, title string, initial types.ApnsActivityState, updates <-chan types.ApnsActivityState) {
	ctx, cancel := context.WithTimeout(ctx, liveLifetime)
	defer cancel()
	id := uuid.New().String()
	name := truncate(l.resolveName(ctx, key.environmentID), 100)
	started, err := l.service.sendLive(ctx, key.environmentID, types.ApnsLiveActivity{
		Event:          "start",
		AttributesType: "DeployActivityAttributes",
		Attributes: &types.ApnsActivityAttributes{ //exhaustruct:enforce
			ActivityID:      id,
			Title:           title,
			SymbolName:      "waveform.path.ecg",
			EnvironmentName: name,
		},
		ContentState: initial,
	})
	if err != nil && ctx.Err() == nil {
		slog.WarnContext(ctx, "Failed to start Live Activity", "activityId", key.id, "error", err)
	}
	// ActivityKit orders by whole seconds. Keep the latest progress while waiting for the next send.
	state := initial
	next := time.Now().Add(time.Second)
	var send <-chan time.Time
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
		queued, sendErr := l.service.sendLive(ctx, key.environmentID, types.ApnsLiveActivity{
			Event:         event,
			ActivityID:    id,
			ContentState:  state,
			DismissalDate: dismissal,
		})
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

func (s *ApnsService) sendLive(ctx context.Context, environmentID string, activity types.ApnsLiveActivity) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	recipients, err := s.recipients(ctx, environmentID, liveActivityType)
	if err != nil || len(recipients) == 0 {
		return 0, err
	}
	channelID, signer, err := s.EnsureChannel(ctx)
	if err != nil {
		return 0, err
	}
	attributes := kit.FromPtr(activity.Attributes)
	body := ""
	if activity.Event == "start" {
		body = truncate(activity.ContentState.Phase+" · "+attributes.EnvironmentName, maxBodyLen)
	}
	total := 0
	for batch := range slices.Chunk(recipients, 500) {
		raw, marshalErr := json.Marshal(types.ApnsEnvelope{
			Version:         1,
			Type:            liveActivityType,
			EventID:         uuid.New().String(),
			ChannelID:       channelID,
			OccurredAt:      time.Now().UTC(),
			RecipientIDs:    batch,
			EnvironmentID:   environmentID,
			EnvironmentName: attributes.EnvironmentName,
			Title:           attributes.Title,
			Body:            body,
			LiveActivity:    &activity,
		})
		if marshalErr != nil {
			return total, fmt.Errorf("marshal Live Activity: %w", marshalErr)
		}
		status, _, queued, postErr := s.postEvent(ctx, raw, signer)
		if postErr != nil {
			return total, postErr
		}
		if status != http.StatusAccepted && status != http.StatusOK {
			return total, fmt.Errorf("live activity relay returned %d", status)
		}
		total += queued
	}
	return total, nil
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
	var progress *float64
	if item.Progress != nil {
		progress = new(float64(min(max(*item.Progress, 0), 100)) / 100)
	}
	switch item.Status {
	case types.ActivityStatusQueued:
		phase = "Queued"
	case types.ActivityStatusRunning:
	case types.ActivityStatusSuccess:
		phase, state, progress = "Complete", "success", new(1.0)
	case types.ActivityStatusFailed:
		phase, state = "Failed", "failure"
	case types.ActivityStatusCancelled:
		phase, state = "Cancelled", "failure"
	}
	return types.ApnsActivityState{ //exhaustruct:enforce
		Phase:    truncate(phase, 100),
		State:    state,
		Progress: progress,
	}
}
