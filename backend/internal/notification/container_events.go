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
	// One notification per container in this window, so a crash loop or an OOM kill's
	// following die event does not repeat it.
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
		f.killed[id] = now
		return result, false
	case mobyEvents.ActionDestroy:
		delete(f.killed, id)
		delete(f.notified, id)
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
		result.EventType = string(notifications.NotificationEventContainerDied)
		result.ExitCode = exitCode
	default:
		return result, false
	}
	if last, ok := f.notified[id]; ok && now.Sub(last) < containerEventCooldown {
		return result, false
	}
	f.notified[id] = now
	return result, true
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
			if err := s.SendContainerEventNotification(ctx, containerEvent); err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "Failed to send container event notification", "container", containerEvent.ContainerName, "event", containerEvent.EventType, "error", err)
			}
		}
	}
}
