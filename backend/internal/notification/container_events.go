package notification

import (
	"context"
	"errors"
	"log/slog"
	"time"

	mobyEvents "github.com/moby/moby/api/types/events"

	"kit.getarcane.app/docker/streams/bus"

	"getarcane.dev/arcane/v3/pkg/notifications"
	"getarcane.dev/types/v3"
)

type containerEventFilter struct {
	killed   map[string]time.Time
	notified map[string]time.Time
}

const (
	// One notification per container and event type in this window, so a crash loop does not repeat it.
	containerEventCooldown = 5 * time.Minute
	// Docker emits kill before the die of a stop, restart or recreate, which are not failures.
	containerStopWindow      = 5 * time.Minute
	containerEventBufferSize = 64
)

func newContainerEventFilter() *containerEventFilter {
	return &containerEventFilter{killed: map[string]time.Time{}, notified: map[string]time.Time{}}
}

// classify returns the notification a container event should send, if any.
func (f *containerEventFilter) classify(msg mobyEvents.Message, now time.Time) (types.NotificationDispatchContainerEvent, bool) {
	id := msg.Actor.ID
	result := types.NotificationDispatchContainerEvent{ContainerID: id, ContainerName: msg.Actor.Attributes["name"]}
	switch msg.Action {
	case mobyEvents.ActionKill:
		// Reload signals do not stop the container, so no die follows them.
		switch msg.Actor.Attributes["signal"] {
		case "1", "10", "12":
		default:
			f.killed[id] = now
		}
		return result, false
	case mobyEvents.ActionDestroy:
		delete(f.killed, id)
		for _, eventType := range []notifications.NotificationEventType{
			notifications.NotificationEventContainerOOM,
			notifications.NotificationEventContainerDied,
			notifications.NotificationEventContainerUnhealthy,
		} {
			delete(f.notified, id+string(eventType))
		}
		return result, false
	case mobyEvents.ActionOOM:
		result.EventType = string(notifications.NotificationEventContainerOOM)
	case mobyEvents.ActionHealthStatusUnhealthy:
		result.EventType = string(notifications.NotificationEventContainerUnhealthy)
	case mobyEvents.ActionDie:
		killedAt, killed := f.killed[id]
		delete(f.killed, id)
		exitCode := msg.Actor.Attributes["exitCode"]
		if exitCode == "" || exitCode == "0" || (killed && now.Sub(killedAt) < containerStopWindow) {
			return result, false
		}
		// An OOM kill is followed by a die, which the OOM notification already covers.
		if oomAt, ok := f.notified[id+string(notifications.NotificationEventContainerOOM)]; ok && now.Sub(oomAt) < containerEventCooldown {
			return result, false
		}
		result.EventType = string(notifications.NotificationEventContainerDied)
		result.ExitCode = exitCode
	default:
		return result, false
	}
	key := id + result.EventType
	if last, ok := f.notified[key]; ok && now.Sub(last) < containerEventCooldown {
		return result, false
	}
	f.prune(now)
	f.notified[key] = now
	return result, true
}

// prune drops entries of containers that were stopped or killed without being removed.
func (f *containerEventFilter) prune(now time.Time) {
	for key, at := range f.notified {
		if now.Sub(at) >= containerEventCooldown {
			delete(f.notified, key)
		}
	}
	for id, at := range f.killed {
		if now.Sub(at) >= containerStopWindow {
			delete(f.killed, id)
		}
	}
}

// WatchContainerEvents sends notifications for container OOM kills, crashes and failing health checks.
func (s *NotificationService) WatchContainerEvents(ctx context.Context, eventBus *bus.DockerEventBus) error {
	messages, unsubscribe := eventBus.Subscribe(mobyEvents.ContainerEventType, bus.SubscribeOptions{Buffer: new(containerEventBufferSize)})
	defer unsubscribe()
	filter := newContainerEventFilter()
	for {
		select {
		case <-ctx.Done():
			return nil
		case msg, ok := <-messages:
			if !ok {
				return errors.New("docker container event subscription closed")
			}
			containerEvent, notify := filter.classify(msg, time.Now())
			if !notify {
				continue
			}
			// Sending off the event loop keeps a slow provider from making the bus drop events.
			go func() {
				if err := s.SendContainerEventNotification(ctx, containerEvent); err != nil && ctx.Err() == nil {
					slog.WarnContext(ctx, "Failed to send container event notification", "container", containerEvent.ContainerName, "event", containerEvent.EventType, "error", err)
				}
			}()
		}
	}
}
