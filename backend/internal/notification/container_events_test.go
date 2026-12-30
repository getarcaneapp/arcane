package notification

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"

	mobyEvents "github.com/moby/moby/api/types/events"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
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
			name: "podman restart is ignored",
			steps: []step{
				{msg: containerEventMessage("a", mobyEvents.ActionRestart, map[string]string{"podId": ""})},
				{msg: containerEventMessage("a", mobyEvents.ActionDie, map[string]string{"exitCode": "1"})},
				{msg: containerEventMessage("a", mobyEvents.ActionStart, nil)},
				{msg: containerEventMessage("a", mobyEvents.ActionDie, map[string]string{"exitCode": "2"}), wantEvent: true, wantType: died, wantExit: "2"},
			},
		},
		{
			name: "crash after a docker restart notifies",
			steps: []step{
				{msg: containerEventMessage("a", mobyEvents.ActionStart, nil)},
				{msg: containerEventMessage("a", mobyEvents.ActionRestart, nil)},
				{msg: containerEventMessage("a", mobyEvents.ActionDie, map[string]string{"exitCode": "2"}), wantEvent: true, wantType: died, wantExit: "2"},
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
			name: "crash after an oom restart notifies",
			steps: []step{
				{msg: containerEventMessage("a", mobyEvents.ActionOOM, nil), wantEvent: true, wantType: notifications.NotificationEventContainerOOM},
				{msg: containerEventMessage("a", mobyEvents.ActionDie, map[string]string{"exitCode": "137"})},
				{msg: containerEventMessage("a", mobyEvents.ActionStart, nil)},
				{msg: containerEventMessage("a", mobyEvents.ActionDie, map[string]string{"exitCode": "1"}), after: 10 * time.Second, wantEvent: true, wantType: died, wantExit: "1"},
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
			name: "crash loop notifies again after the cooldown",
			steps: []step{
				{msg: containerEventMessage("a", mobyEvents.ActionDie, map[string]string{"exitCode": "1"}), wantEvent: true, wantType: died, wantExit: "1"},
				{msg: containerEventMessage("a", mobyEvents.ActionDie, map[string]string{"exitCode": "1"}), after: time.Minute},
				{msg: containerEventMessage("a", mobyEvents.ActionDie, map[string]string{"exitCode": "1"}), after: containerEventCooldown, wantEvent: true, wantType: died, wantExit: "1"},
			},
		},
		{
			name: "older crash replayed after a newer one notifies and keeps the newer cooldown",
			steps: []step{
				{msg: containerEventMessage("a", mobyEvents.ActionDie, map[string]string{"exitCode": "1"}), wantEvent: true, wantType: died, wantExit: "1"},
				{msg: containerEventMessage("a", mobyEvents.ActionDie, map[string]string{"exitCode": "2"}), after: -containerEventCooldown, wantEvent: true, wantType: died, wantExit: "2"},
				{msg: containerEventMessage("a", mobyEvents.ActionDie, map[string]string{"exitCode": "3"}), after: containerEventCooldown + time.Minute},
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
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			filter := newContainerEventFilter()
			now := start
			for i, s := range tt.steps {
				now = now.Add(s.after)
				got, ok := filter.classify(s.msg, now)
				ok = ok && filter.claim(got, now)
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

func TestStoppedOnPurpose(t *testing.T) {
	errUnknown := errors.New("podman cannot tell")
	errGone := common.Classify(common.ErrNotFound, errors.New("no such container"))
	compose := map[string]string{"com.docker.compose.project": "web", "com.docker.compose.oneoff": "False"}
	oneOff := map[string]string{"com.docker.compose.project": "web", "com.docker.compose.oneoff": "True"}
	tests := []struct {
		err      error
		labels   map[string]string
		name     string
		exitCode string
		stopped  bool
		updating bool
		want     bool
	}{
		{name: "stop with any exit code", exitCode: "1", stopped: true, want: true},
		{name: "crash", exitCode: "1", labels: compose},
		{name: "crash during an arcane operation", exitCode: "1", labels: compose, updating: true},
		{name: "crash after a reload signal", exitCode: "1", labels: compose, err: errUnknown},
		{name: "sigkill after a reload signal", exitCode: "137", labels: compose, err: errUnknown},
		{name: "sigterm after a reload signal", exitCode: "143", labels: compose, err: errUnknown, want: true},
		{name: "arcane stop after a reload signal", exitCode: "1", labels: compose, err: errUnknown, updating: true, want: true},
		{name: "removed compose service", exitCode: "137", labels: compose, err: errGone, want: true},
		{name: "removed compose one-off", exitCode: "1", labels: oneOff, err: errGone},
		{name: "removed container", exitCode: "137", err: errGone},
		{name: "removed container after sigterm", exitCode: "143", err: errGone, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := newNotificationTestService(t, setupNotificationTestDB(t), &config.Config{})
			if tt.updating {
				defer svc.eventSvc.BeginComposeSuppressionWindow("web")()
			}
			msg := containerEventMessage("a", mobyEvents.ActionDie, tt.labels)
			msg.Actor.Attributes["exitCode"] = tt.exitCode
			require.Equal(t, tt.want, svc.stoppedOnPurpose(t.Context(), msg, func(context.Context, string, time.Time) (bool, error) {
				return tt.stopped, tt.err
			}))
		})
	}
}
