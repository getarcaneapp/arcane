package notification

import (
	"cmp"
	"strings"

	mobyEvents "github.com/moby/moby/api/types/events"

	"getarcane.dev/arcane/v3/pkg/notifications"
	"getarcane.dev/types/v3"
)

func mapDockerContainerEvent(msg mobyEvents.Message) (types.NotificationDispatchContainerEvent, bool) {
	if msg.Type != mobyEvents.ContainerEventType || msg.Actor.ID == "" {
		return types.NotificationDispatchContainerEvent{}, false
	}

	var eventType notifications.NotificationEventType
	switch msg.Action {
	case mobyEvents.ActionStart:
		eventType = notifications.NotificationEventContainerStart
	case mobyEvents.ActionStop:
		eventType = notifications.NotificationEventContainerStop
	case mobyEvents.ActionDie:
		exitCode := strings.TrimSpace(msg.Actor.Attributes["exitCode"])
		if exitCode == "" || exitCode == "0" {
			return types.NotificationDispatchContainerEvent{}, false
		}
		eventType = notifications.NotificationEventContainerCrash
	case mobyEvents.ActionOOM:
		eventType = notifications.NotificationEventContainerOOM
	case mobyEvents.ActionHealthStatusUnhealthy:
		eventType = notifications.NotificationEventContainerUnhealthy
	case mobyEvents.ActionHealthStatusHealthy:
		eventType = notifications.NotificationEventContainerHealthy
	default:
		return types.NotificationDispatchContainerEvent{}, false
	}

	return types.NotificationDispatchContainerEvent{
		EventType:      string(eventType),
		ContainerID:    msg.Actor.ID,
		ContainerName:  cmp.Or(strings.TrimPrefix(msg.Actor.Attributes["name"], "/"), msg.Actor.ID),
		Image:          msg.Actor.Attributes["image"],
		ExitCode:       msg.Actor.Attributes["exitCode"],
		Signal:         msg.Actor.Attributes["signal"],
		ComposeProject: msg.Actor.Attributes["com.docker.compose.project"],
	}, true
}

// shouldSuppressContainerEvent returns true for lifecycle events that Arcane's own actions routinely trigger.
func shouldSuppressContainerEvent(eventType notifications.NotificationEventType) bool {
	switch eventType {
	case notifications.NotificationEventContainerStart,
		notifications.NotificationEventContainerStop,
		notifications.NotificationEventContainerCrash:
		return true
	default:
		return false
	}
}
