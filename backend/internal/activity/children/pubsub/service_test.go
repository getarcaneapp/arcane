package pubsub

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-openapi/testify/v2/require"

	kit "kit.getarcane.app"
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

func TestSubscriberClearsRemovedQueueSlots(t *testing.T) {
	sub := &subscriber{}
	for range 3 {
		sub.enqueue(types.ActivityStreamEvent{Type: "message"})
	}
	slots := sub.queue

	sub.next()
	require.Nil(t, slots[0])

	sub.mu.Lock()
	sub.dropOldestMessageLocked()
	sub.mu.Unlock()
	require.Nil(t, slots[2])
}

func TestSubscriberCoalescesProgressEvents(t *testing.T) {
	service := NewService(concurrency.NewSignal[types.Activity]())

	events, missedEvents, unsubscribe := service.Subscribe("0")
	defer unsubscribe()

	const updates = 500
	for i := 1; i <= updates; i++ {
		service.PublishActivity(types.Activity{
			ID:            "act-1",
			EnvironmentID: "0",
			Status:        types.ActivityStatusRunning,
			Progress:      new(i * 100 / updates),
		})
	}

	received := 0
	deadline := time.After(5 * time.Second)
	for {
		select {
		case event := <-events:
			received++
			require.Equal(t, "activity", event.Type)
			if kit.FromPtr(kit.FromPtr(event.Activity).Progress) == 100 {
				// The consumer was idle during publishing, so the backlog must
				// have been coalesced instead of delivered event-for-event.
				require.Less(t, received, updates)
				require.False(t, missedEvents())
				return
			}
		case <-deadline:
			require.FailNow(t, "did not receive final coalesced progress event")
		}
	}
}

func TestDropsStaleSnapshotAfterTerminalPublish(t *testing.T) {
	service := NewService(concurrency.NewSignal[types.Activity]())

	stale := types.Activity{
		ID:            "act-1",
		EnvironmentID: "0",
		Type:          types.ActivityTypeImagePull,
		Status:        types.ActivityStatusRunning,
	}
	completed := types.Activity{
		ID:            "act-1",
		EnvironmentID: "0",
		Type:          types.ActivityTypeImagePull,
		Status:        types.ActivityStatusSuccess,
	}

	events, _, unsubscribe := service.Subscribe("0")
	defer unsubscribe()

	service.PublishActivity(completed)
	select {
	case event := <-events:
		require.Equal(t, "activity", event.Type)
		require.Equal(t, types.ActivityStatusSuccess, event.Activity.Status)
	case <-time.After(5 * time.Second):
		require.FailNow(t, "terminal snapshot was not published")
	}

	require.False(t, service.admit(stale))
	require.True(t, service.admit(completed))

	service.PublishActivity(stale)
	select {
	case localEvent := <-events:
		t.Fatalf("stale non-terminal snapshot reached subscriber: %+v", localEvent)
	case <-time.After(100 * time.Millisecond):
	}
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
