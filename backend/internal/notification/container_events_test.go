package notification

import (
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"

	mobyEvents "github.com/moby/moby/api/types/events"

	"getarcane.dev/arcane/v3/pkg/notifications"
)

func containerEventMessage(id string, action mobyEvents.Action, attributes map[string]string) mobyEvents.Message {
	attrs := map[string]string{"name": id + "-name"}
	for key, value := range attributes {
		attrs[key] = value
	}
	return mobyEvents.Message{Type: mobyEvents.ContainerEventType, Action: action, Actor: mobyEvents.Actor{ID: id, Attributes: attrs}}
}

func TestContainerEventFilterClassify(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	type step struct {
		wantType  notifications.NotificationEventType
		wantExit  string
		msg       mobyEvents.Message
		after     time.Duration
		wantEvent bool
	}
	died := notifications.NotificationEventContainerDied
	tests := []struct {
		name  string
		steps []step
	}{
		{
			name:  "crash notifies with exit code",
			steps: []step{{msg: containerEventMessage("a", mobyEvents.ActionDie, map[string]string{"exitCode": "1"}), wantEvent: true, wantType: died, wantExit: "1"}},
		},
		{
			name:  "clean exit is ignored",
			steps: []step{{msg: containerEventMessage("a", mobyEvents.ActionDie, map[string]string{"exitCode": "0"})}},
		},
		{
			name: "stop is ignored",
			steps: []step{
				{msg: containerEventMessage("a", mobyEvents.ActionKill, map[string]string{"signal": "15"})},
				{msg: containerEventMessage("a", mobyEvents.ActionDie, map[string]string{"exitCode": "143"}), after: 10 * time.Second},
			},
		},
		{
			name: "crash long after an earlier kill notifies",
			steps: []step{
				{msg: containerEventMessage("a", mobyEvents.ActionKill, map[string]string{"signal": "9"})},
				{msg: containerEventMessage("a", mobyEvents.ActionDie, map[string]string{"exitCode": "2"}), after: time.Hour, wantEvent: true, wantType: died, wantExit: "2"},
			},
		},
		{
			name: "oom notifies once without a following died",
			steps: []step{
				{msg: containerEventMessage("a", mobyEvents.ActionOOM, nil), wantEvent: true, wantType: notifications.NotificationEventContainerOOM},
				{msg: containerEventMessage("a", mobyEvents.ActionDie, map[string]string{"exitCode": "137"})},
			},
		},
		{
			name: "crash after an oom restart notifies",
			steps: []step{
				{msg: containerEventMessage("a", mobyEvents.ActionOOM, nil), wantEvent: true, wantType: notifications.NotificationEventContainerOOM},
				{msg: containerEventMessage("a", mobyEvents.ActionDie, map[string]string{"exitCode": "137"})},
				{msg: containerEventMessage("a", mobyEvents.ActionStart, nil)},
				{msg: containerEventMessage("a", mobyEvents.ActionDie, map[string]string{"exitCode": "1"}), after: 10 * time.Second, wantEvent: true, wantType: died, wantExit: "1"},
			},
		},
		{
			name: "oom loop does not report crashes",
			steps: []step{
				{msg: containerEventMessage("a", mobyEvents.ActionOOM, nil), wantEvent: true, wantType: notifications.NotificationEventContainerOOM},
				{msg: containerEventMessage("a", mobyEvents.ActionDie, map[string]string{"exitCode": "137"})},
				{msg: containerEventMessage("a", mobyEvents.ActionStart, nil)},
				{msg: containerEventMessage("a", mobyEvents.ActionOOM, nil), after: 10 * time.Second},
				{msg: containerEventMessage("a", mobyEvents.ActionDie, map[string]string{"exitCode": "137"})},
			},
		},
		{
			name: "reload signal does not hide a crash",
			steps: []step{
				{msg: containerEventMessage("a", mobyEvents.ActionKill, map[string]string{"signal": "1"})},
				{msg: containerEventMessage("a", mobyEvents.ActionDie, map[string]string{"exitCode": "2"}), after: 10 * time.Second, wantEvent: true, wantType: died, wantExit: "2"},
			},
		},
		{
			name: "crash after unhealthy notifies",
			steps: []step{
				{msg: containerEventMessage("a", mobyEvents.ActionHealthStatusUnhealthy, nil), wantEvent: true, wantType: notifications.NotificationEventContainerUnhealthy},
				{msg: containerEventMessage("a", mobyEvents.ActionDie, map[string]string{"exitCode": "1"}), after: time.Minute, wantEvent: true, wantType: died, wantExit: "1"},
			},
		},
		{
			name:  "unhealthy notifies",
			steps: []step{{msg: containerEventMessage("a", mobyEvents.ActionHealthStatusUnhealthy, nil), wantEvent: true, wantType: notifications.NotificationEventContainerUnhealthy}},
		},
		{
			name: "crash loop notifies again after the cooldown",
			steps: []step{
				{msg: containerEventMessage("a", mobyEvents.ActionDie, map[string]string{"exitCode": "1"}), wantEvent: true, wantType: died, wantExit: "1"},
				{msg: containerEventMessage("a", mobyEvents.ActionDie, map[string]string{"exitCode": "1"}), after: time.Minute},
				{msg: containerEventMessage("a", mobyEvents.ActionDie, map[string]string{"exitCode": "1"}), after: containerEventCooldown, wantEvent: true, wantType: died, wantExit: "1"},
			},
		},
		{
			name: "cooldown is per container",
			steps: []step{
				{msg: containerEventMessage("a", mobyEvents.ActionDie, map[string]string{"exitCode": "1"}), wantEvent: true, wantType: died, wantExit: "1"},
				{msg: containerEventMessage("b", mobyEvents.ActionDie, map[string]string{"exitCode": "1"}), wantEvent: true, wantType: died, wantExit: "1"},
			},
		},
		{
			name: "destroy resets the cooldown",
			steps: []step{
				{msg: containerEventMessage("a", mobyEvents.ActionDie, map[string]string{"exitCode": "1"}), wantEvent: true, wantType: died, wantExit: "1"},
				{msg: containerEventMessage("a", mobyEvents.ActionDestroy, nil)},
				{msg: containerEventMessage("a", mobyEvents.ActionDie, map[string]string{"exitCode": "1"}), wantEvent: true, wantType: died, wantExit: "1"},
			},
		},
		{
			name:  "other actions are ignored",
			steps: []step{{msg: containerEventMessage("a", mobyEvents.ActionStart, nil)}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			filter := newContainerEventFilter()
			now := start
			for i, s := range tt.steps {
				now = now.Add(s.after)
				got, ok := filter.classify(s.msg, now)
				require.Equal(t, s.wantEvent, ok, "step %d", i)
				if !ok {
					continue
				}
				require.Equal(t, string(s.wantType), got.EventType, "step %d", i)
				require.Equal(t, s.wantExit, got.ExitCode, "step %d", i)
				require.Equal(t, s.msg.Actor.ID, got.ContainerID, "step %d", i)
				require.Equal(t, s.msg.Actor.ID+"-name", got.ContainerName, "step %d", i)
			}
		})
	}
}
