package notification

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	mobyEvents "github.com/moby/moby/api/types/events"

	kit "kit.getarcane.app"
	"kit.getarcane.app/docker/streams/bus"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/pkg/notifications"
	"getarcane.dev/arcane/v3/pkg/selfcontainer"
	"getarcane.dev/arcane/v3/pkg/timeouts"
	"getarcane.dev/types/v3"
)

type (
	containerEventFilter struct {
		expectedDie map[string]expectedDie
		notified    map[string]time.Time
		persistent  map[string]struct{}
		mu          sync.Mutex
	}

	expectedDie struct {
		at time.Time
		// Podman does not name the signal it sent, so it may have been a reload.
		unnamedSignal bool
	}

	// podmanInspector answers what Podman's container events leave out.
	podmanInspector interface {
		ContainerStoppedByUser(ctx context.Context, containerID, unit string, diedAt time.Time) (bool, error)
		PersistentContainers(ctx context.Context, containerIDs ...string) ([]string, error)
	}
)

const (
	// One notification per container and event type in this window, so a crash loop does not repeat it.
	containerEventCooldown = 5 * time.Minute
	// A die this soon after a kill or OOM is explained by it and is not a crash of its own.
	containerExpectedDieWindow = 5 * time.Minute
	// Only this soon after a die does the engine's current state still explain it.
	containerStopCheckWindow = 10 * time.Second
	containerEventBufferSize = 64
	containerEventMaxSends   = 4
)

// terminatedExitCodes are the exit codes of SIGHUP, SIGINT, SIGQUIT, SIGKILL and SIGTERM.
var terminatedExitCodes = []string{"129", "130", "131", "137", "143"}

func newContainerEventFilter() *containerEventFilter {
	return &containerEventFilter{
		expectedDie: map[string]expectedDie{},
		notified:    map[string]time.Time{},
		persistent:  map[string]struct{}{},
	}
}

// classify returns the notification a container event emitted at the given time calls for, if any.
func (f *containerEventFilter) classify(msg mobyEvents.Message, at time.Time) (types.NotificationDispatchContainerEvent, bool) {
	// Arcane's own helper containers (such as secret provider runs) exit on their own and are not user crashes.
	if internal, _ := kit.ParseBool(msg.Actor.Attributes[selfcontainer.InternalResourceLabel]); internal {
		return types.NotificationDispatchContainerEvent{}, false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	id := msg.Actor.ID
	_, podman := msg.Actor.Attributes["podId"]
	var eventType notifications.NotificationEventType
	var exitCode string
	switch msg.Action {
	case mobyEvents.ActionKill:
		// Reload signals do not stop the container, so no die follows them.
		switch msg.Actor.Attributes["signal"] {
		case "1", "10", "12":
		default:
			f.expectedDie[id] = expectedDie{at: at, unnamedSignal: podman}
		}
		return types.NotificationDispatchContainerEvent{}, false
	case mobyEvents.ActionRestart:
		// Podman sends restart before the die it causes. Docker sends it after the new start, when no die is due.
		if podman {
			f.expectedDie[id] = expectedDie{at: at}
		}
		return types.NotificationDispatchContainerEvent{}, false
	case mobyEvents.ActionStart:
		delete(f.expectedDie, id)
		return types.NotificationDispatchContainerEvent{}, false
	case mobyEvents.ActionRemove, mobyEvents.ActionDestroy:
		delete(f.expectedDie, id)
		delete(f.persistent, id)
		for _, notifiedType := range []notifications.NotificationEventType{
			notifications.NotificationEventContainerOOM,
			notifications.NotificationEventContainerDied,
			notifications.NotificationEventContainerUnhealthy,
		} {
			delete(f.notified, id+string(notifiedType))
		}
		return types.NotificationDispatchContainerEvent{}, false
	case mobyEvents.ActionOOM:
		f.expectedDie[id] = expectedDie{at: at}
		eventType = notifications.NotificationEventContainerOOM
	case mobyEvents.ActionHealthStatusUnhealthy:
		eventType = notifications.NotificationEventContainerUnhealthy
	case mobyEvents.ActionDie:
		cause, expected := f.expectedDie[id]
		delete(f.expectedDie, id)
		exitCode = msg.Actor.Attributes["exitCode"]
		if cause.unnamedSignal {
			expected = slices.Contains(terminatedExitCodes, exitCode) && msg.Actor.Attributes["oomKilled"] != "true"
		}
		if exitCode == "" || exitCode == "0" || (expected && at.Sub(cause.at) < containerExpectedDieWindow) {
			return types.NotificationDispatchContainerEvent{}, false
		}
		eventType = notifications.NotificationEventContainerDied
	default:
		return types.NotificationDispatchContainerEvent{}, false
	}
	// Checked before the engine is asked about a die, so a crash loop does not ask on every exit.
	if f.coolingDown(id+string(eventType), at) {
		return types.NotificationDispatchContainerEvent{}, false
	}
	return types.NotificationDispatchContainerEvent{
		EventType:     string(eventType),
		ContainerName: msg.Actor.Attributes["name"],
		ContainerID:   id,
		ExitCode:      exitCode,
	}, true
}

// setPersistent records containers that Podman keeps after they exit.
func (f *containerEventFilter) setPersistent(containerIDs []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, id := range containerIDs {
		f.persistent[id] = struct{}{}
	}
}

// recall returns whether Podman keeps a container after it exits, and whether it was just sent an unnamed signal.
func (f *containerEventFilter) recall(containerID string, at time.Time) (persistent, signalled bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, persistent = f.persistent[containerID]
	cause := f.expectedDie[containerID]
	return persistent, cause.unnamedSignal && at.Sub(cause.at) < containerExpectedDieWindow
}

// claim starts the cooldown of a notification and reports whether it may be sent.
func (f *containerEventFilter) claim(containerEvent types.NotificationDispatchContainerEvent, at time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := containerEvent.ContainerID + containerEvent.EventType
	if f.coolingDown(key, at) {
		return false
	}
	f.prune(at)
	f.notified[key] = at
	return true
}

func (f *containerEventFilter) coolingDown(key string, at time.Time) bool {
	last, ok := f.notified[key]
	return ok && at.Sub(last) < containerEventCooldown
}

// prune drops entries of containers that were stopped or killed without being removed.
func (f *containerEventFilter) prune(now time.Time) {
	for key, at := range f.notified {
		if now.Sub(at) >= containerEventCooldown {
			delete(f.notified, key)
		}
	}
	for id, cause := range f.expectedDie {
		if now.Sub(cause.at) >= containerExpectedDieWindow {
			delete(f.expectedDie, id)
		}
	}
}

// stoppedOnPurpose tells a requested stop from a crash on Podman, which sends no kill event before the die.
func (s *NotificationService) stoppedOnPurpose(ctx context.Context, msg mobyEvents.Message, persistent, signalled bool, inspector podmanInspector) bool {
	ctx, cancel := context.WithTimeout(ctx, timeouts.DefaultDockerAPI)
	defer cancel()
	attributes := msg.Actor.Attributes
	diedAt := time.Unix(0, msg.TimeNano)
	stopped, err := inspector.ContainerStoppedByUser(ctx, msg.Actor.ID, types.QuadletUnit(attributes), diedAt)
	if err == nil && !stopped {
		return false
	}
	// Podman only removes --rm containers by itself, so any other that is already gone was removed on request.
	removed := persistent && errors.Is(err, common.ErrNotFound)
	// A crash replayed after a disconnect may have been stopped or removed long after it happened.
	if (stopped || removed) && time.Since(diedAt) < containerStopCheckWindow {
		return true
	}
	// Podman cannot tell, so only a SIGTERM exit or an Arcane operation counts. 137 may be an OOM kill, and right after
	// a signal the operation may have been a reload.
	return attributes["exitCode"] == "143" ||
		(!signalled && s.eventSvc.Correlation.ShouldSuppress(string(msg.Type), msg.Actor.ID, attributes["name"], attributes["com.docker.compose.project"]))
}

// WatchContainerEvents sends notifications for container OOM kills, crashes and failing health checks.
func (s *NotificationService) WatchContainerEvents(ctx context.Context, eventBus *bus.DockerEventBus, inspector podmanInspector) error {
	messages, unsubscribe := eventBus.Subscribe(mobyEvents.ContainerEventType, bus.SubscribeOptions{Buffer: new(containerEventBufferSize)})
	defer unsubscribe()
	filter := newContainerEventFilter()
	sends := make(chan struct{}, containerEventMaxSends)
	learnPersistent := func(containerIDs ...string) {
		lookupCtx, cancel := context.WithTimeout(ctx, timeouts.DefaultDockerAPI)
		defer cancel()
		persistent, err := inspector.PersistentContainers(lookupCtx, containerIDs...)
		if err != nil {
			if !errors.Is(err, common.ErrPodmanNotDetected) && ctx.Err() == nil {
				slog.DebugContext(ctx, "Failed to read which containers Podman keeps after they exit", "error", err)
			}
			return
		}
		filter.setPersistent(persistent)
	}
	go learnPersistent()
	decided := make(chan struct{})
	close(decided)
	for {
		select {
		case <-ctx.Done():
			return nil
		case msg, ok := <-messages:
			if !ok {
				return errors.New("docker container event subscription closed")
			}
			// Events missed during a disconnect are replayed later, so arrival time can be far off.
			at := time.Unix(0, msg.TimeNano)
			persistent, signalled := filter.recall(msg.Actor.ID, at)
			containerEvent, notify := filter.classify(msg, at)
			if _, podman := msg.Actor.Attributes["podId"]; podman && msg.Action == mobyEvents.ActionStart && !persistent {
				go learnPersistent(msg.Actor.ID)
			}
			if !notify {
				continue
			}
			// Checks run at the same time but are decided in event order, which the cooldown depends on.
			previous, current := decided, make(chan struct{})
			decided = current
			// Working off the event loop keeps a slow engine or provider from making the bus drop events.
			go func() {
				stopped := msg.Action == mobyEvents.ActionDie && s.stoppedOnPurpose(ctx, msg, persistent, signalled, inspector)
				<-previous
				send := !stopped && filter.claim(containerEvent, at)
				close(current)
				if !send {
					return
				}
				select {
				case sends <- struct{}{}:
					defer func() { <-sends }()
				case <-ctx.Done():
					return
				}
				if err := s.SendContainerEventNotification(ctx, containerEvent); err != nil && ctx.Err() == nil {
					slog.WarnContext(ctx, "Failed to send container event notification", "container", containerEvent.ContainerName, "event", containerEvent.EventType, "error", err)
				}
			}()
		}
	}
}
