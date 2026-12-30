package notification

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	mobyEvents "github.com/moby/moby/api/types/events"

	kit "kit.getarcane.app"
	"kit.getarcane.app/docker/streams/bus"

	"getarcane.dev/arcane/v3/pkg/notifications"
	"getarcane.dev/arcane/v3/pkg/selfcontainer"
	"getarcane.dev/arcane/v3/pkg/timeouts"
	"getarcane.dev/types/v3"
)

type containerEventFilter struct {
	expectedDie map[string]time.Time
	notified    map[string]time.Time
	mu          sync.Mutex
}

const (
	// One notification per container and event type in this window, so a crash loop does not repeat it.
	containerEventCooldown = 5 * time.Minute
	// A die this soon after a kill or OOM is explained by it and is not a crash of its own.
	containerExpectedDieWindow = 5 * time.Minute
	containerEventBufferSize   = 64
	containerEventMaxSends     = 4
)

func newContainerEventFilter() *containerEventFilter {
	return &containerEventFilter{expectedDie: map[string]time.Time{}, notified: map[string]time.Time{}}
}

// classify returns the notification a container event emitted at the given time should send, if any.
func (f *containerEventFilter) classify(msg mobyEvents.Message, at time.Time) (types.NotificationDispatchContainerEvent, bool) {
	// Arcane's own helper containers (such as secret provider runs) exit on their own and are not user crashes.
	if internal, _ := kit.ParseBool(msg.Actor.Attributes[selfcontainer.InternalResourceLabel]); internal {
		return types.NotificationDispatchContainerEvent{}, false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	id := msg.Actor.ID
	var eventType notifications.NotificationEventType
	var exitCode string
	switch msg.Action {
	case mobyEvents.ActionKill:
		// Reload signals do not stop the container, so no die follows them.
		switch msg.Actor.Attributes["signal"] {
		case "1", "10", "12":
		default:
			f.expectedDie[id] = at
		}
		return types.NotificationDispatchContainerEvent{}, false
	case mobyEvents.ActionStart:
		delete(f.expectedDie, id)
		return types.NotificationDispatchContainerEvent{}, false
	case mobyEvents.ActionDestroy:
		delete(f.expectedDie, id)
		for _, notifiedType := range []notifications.NotificationEventType{
			notifications.NotificationEventContainerOOM,
			notifications.NotificationEventContainerDied,
			notifications.NotificationEventContainerUnhealthy,
		} {
			delete(f.notified, id+string(notifiedType))
		}
		return types.NotificationDispatchContainerEvent{}, false
	case mobyEvents.ActionOOM:
		f.expectedDie[id] = at
		eventType = notifications.NotificationEventContainerOOM
	case mobyEvents.ActionHealthStatusUnhealthy:
		eventType = notifications.NotificationEventContainerUnhealthy
	case mobyEvents.ActionDie:
		expectedAt, expected := f.expectedDie[id]
		delete(f.expectedDie, id)
		exitCode = msg.Actor.Attributes["exitCode"]
		if exitCode == "" || exitCode == "0" || (expected && at.Sub(expectedAt) < containerExpectedDieWindow) {
			return types.NotificationDispatchContainerEvent{}, false
		}
		eventType = notifications.NotificationEventContainerDied
	default:
		return types.NotificationDispatchContainerEvent{}, false
	}
	key := id + string(eventType)
	if last, ok := f.notified[key]; ok && at.Sub(last) < containerEventCooldown {
		return types.NotificationDispatchContainerEvent{}, false
	}
	f.prune(at)
	f.notified[key] = at
	return types.NotificationDispatchContainerEvent{
		EventType:     string(eventType),
		ContainerName: msg.Actor.Attributes["name"],
		ContainerID:   id,
		ExitCode:      exitCode,
	}, true
}

// forget drops an event that needed no notification, so its cooldown cannot hide a later crash.
func (f *containerEventFilter) forget(containerEvent types.NotificationDispatchContainerEvent) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.notified, containerEvent.ContainerID+containerEvent.EventType)
}

// prune drops entries of containers that were stopped or killed without being removed.
func (f *containerEventFilter) prune(now time.Time) {
	for key, at := range f.notified {
		if now.Sub(at) >= containerEventCooldown {
			delete(f.notified, key)
		}
	}
	for id, at := range f.expectedDie {
		if now.Sub(at) >= containerExpectedDieWindow {
			delete(f.expectedDie, id)
		}
	}
}

// stoppedOnPurpose tells a requested stop from a crash on Podman, which sends no kill event before the die.
func (s *NotificationService) stoppedOnPurpose(ctx context.Context, msg mobyEvents.Message, stoppedByUser func(context.Context, string) (bool, error)) bool {
	ctx, cancel := context.WithTimeout(ctx, timeouts.DefaultDockerAPI)
	defer cancel()
	stopped, err := stoppedByUser(ctx, msg.Actor.ID)
	if err == nil {
		return stopped
	}
	// A recreated container is often removed before it can be inspected. 143 means it exited on SIGTERM.
	return msg.Actor.Attributes["exitCode"] == "143" ||
		s.eventSvc.ShouldSuppressDaemonEvent(string(msg.Type), msg.Actor.ID, msg.Actor.Attributes["name"], msg.Actor.Attributes["com.docker.compose.project"])
}

// WatchContainerEvents sends notifications for container OOM kills, crashes and failing health checks.
func (s *NotificationService) WatchContainerEvents(ctx context.Context, eventBus *bus.DockerEventBus, stoppedByUser func(context.Context, string) (bool, error)) error {
	messages, unsubscribe := eventBus.Subscribe(mobyEvents.ContainerEventType, bus.SubscribeOptions{Buffer: new(containerEventBufferSize)})
	defer unsubscribe()
	filter := newContainerEventFilter()
	sends := make(chan struct{}, containerEventMaxSends)
	for {
		select {
		case <-ctx.Done():
			return nil
		case msg, ok := <-messages:
			if !ok {
				return errors.New("docker container event subscription closed")
			}
			// Events missed during a disconnect are replayed later, so arrival time can be far off.
			containerEvent, notify := filter.classify(msg, time.Unix(0, msg.TimeNano))
			if !notify {
				continue
			}
			// Working off the event loop keeps a slow engine or provider from making the bus drop events.
			go func() {
				if msg.Action == mobyEvents.ActionDie && s.stoppedOnPurpose(ctx, msg, stoppedByUser) {
					filter.forget(containerEvent)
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
