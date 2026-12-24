package pubsub

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-openapi/testify/v2/require"

	"kit.getarcane.app/concurrency"

	"getarcane.dev/types/v3"
)

func TestSubscribeMarksMissedEventsWhenBufferFull(t *testing.T) {
	service := NewService(concurrency.NewSignal[types.Activity]())

	events, missedEvents, unsubscribe := service.Subscribe("0")
	defer unsubscribe()

	// Message-type events are not coalesced; overflowing the delivery channel
	// plus the bounded pending FIFO must flag missed events so the stream
	// handler resends a snapshot.
	total := cap(events) + subscriberMessageQueueLimit + 50
	for range total {
		service.publish("0", types.ActivityStreamEvent{Type: "message"})
	}
	require.True(t, missedEvents())
	require.False(t, missedEvents())
}

func TestTerminalPublishExpiresWithoutAnotherCompletion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		service := NewService(concurrency.NewSignal[types.Activity]())
		require.True(t, service.admit(types.Activity{ID: "act-1", Status: types.ActivityStatusSuccess}))
		progress := types.Activity{ID: "act-1", Status: types.ActivityStatusRunning}

		time.Sleep(terminalPublishRetention)
		require.False(t, service.admit(progress))
		time.Sleep(time.Nanosecond)
		require.True(t, service.admit(progress))
	})
}
