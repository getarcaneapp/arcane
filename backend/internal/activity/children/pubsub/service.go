package pubsub

import (
	"cmp"
	"context"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	kit "kit.getarcane.app"
	"kit.getarcane.app/concurrency"

	"getarcane.dev/types/v3"
)

type (
	Service struct {
		changes           *concurrency.Signal[types.Activity]
		subscribers       map[int]*subscriber
		terminalPublished map[string]time.Time
		lastTerminalSweep time.Time
		nextSubID         int

		subscribersMu sync.RWMutex

		terminalPublishedMu sync.Mutex
	}

	subscriber struct {
		ch   chan types.ActivityStreamEvent
		done chan struct{}
		wake chan struct{}

		pendingActivity map[string]*pendingStreamEvent
		environmentID   string
		queue           []*pendingStreamEvent
		messageCount    int

		mu     sync.Mutex
		missed bool
	}

	pendingStreamEvent struct {
		event types.ActivityStreamEvent
	}
)

const (
	terminalPublishRetention    = 10 * time.Minute
	subscriberMessageQueueLimit = 256
)

func NewService(changes *concurrency.Signal[types.Activity]) *Service {
	return &Service{
		changes:           changes,
		subscribers:       map[int]*subscriber{},
		terminalPublished: map[string]time.Time{},
	}
}

func (sub *subscriber) enqueue(event types.ActivityStreamEvent) {
	sub.mu.Lock()
	if event.Type == "activity" && event.ActivityID != "" {
		if pending, ok := sub.pendingActivity[event.ActivityID]; ok {
			pending.event = event
			sub.mu.Unlock()
			return
		}
	} else {
		if sub.messageCount >= subscriberMessageQueueLimit {
			sub.dropOldestMessageLocked()
		}
		sub.messageCount++
	}
	entry := &pendingStreamEvent{event: event}
	sub.queue = append(sub.queue, entry)
	if event.Type == "activity" && event.ActivityID != "" {
		sub.pendingActivity[event.ActivityID] = entry
	}
	sub.mu.Unlock()

	select {
	case sub.wake <- struct{}{}:
	default:
	}
}

func (sub *subscriber) dropOldestMessageLocked() {
	for i, entry := range sub.queue {
		if entry.event.Type == "activity" && entry.event.ActivityID != "" {
			continue
		}
		sub.queue = slices.Delete(sub.queue, i, i+1)
		sub.messageCount--
		sub.missed = true
		ctx := context.Background() //nolint:forbidigo // Subscriber buffer trimming runs outside any request context.
		slog.WarnContext(ctx, "activity subscriber message buffer full; snapshot will be sent on next heartbeat",
			"environmentId", sub.environmentID)
		return
	}
}

func (sub *subscriber) next() kit.Option[types.ActivityStreamEvent] {
	sub.mu.Lock()
	defer sub.mu.Unlock()

	if len(sub.queue) == 0 {
		return kit.None[types.ActivityStreamEvent]()
	}
	entry := sub.queue[0]
	sub.queue[0] = nil
	sub.queue = sub.queue[1:]
	event := entry.event
	if event.Type == "activity" && event.ActivityID != "" {
		if sub.pendingActivity[event.ActivityID] == entry {
			delete(sub.pendingActivity, event.ActivityID)
		}
	} else {
		sub.messageCount--
	}
	return kit.Some(event)
}

func (sub *subscriber) pump() {
	defer close(sub.ch)
	for {
		event, ok := sub.next().Get()
		if !ok {
			select {
			case <-sub.wake:
				continue
			case <-sub.done:
				return
			}
		}
		select {
		case sub.ch <- event:
		case <-sub.done:
			return
		}
	}
}

func (s *Service) Subscribe(environmentID string) (<-chan types.ActivityStreamEvent, func() bool, func()) {
	ch := make(chan types.ActivityStreamEvent, 64)
	sub := &subscriber{
		environmentID:   cmp.Or(strings.TrimSpace(environmentID), "0"),
		ch:              ch,
		done:            make(chan struct{}),
		wake:            make(chan struct{}, 1),
		pendingActivity: map[string]*pendingStreamEvent{},
	}
	s.subscribersMu.Lock()
	s.nextSubID++
	id := s.nextSubID
	s.subscribers[id] = sub
	s.subscribersMu.Unlock()
	go sub.pump()

	missedEvents := func() bool {
		s.subscribersMu.RLock()
		localSub, ok := s.subscribers[id]
		s.subscribersMu.RUnlock()
		if !ok {
			return false
		}

		localSub.mu.Lock()
		defer localSub.mu.Unlock()
		if !localSub.missed {
			return false
		}
		localSub.missed = false
		return true
	}

	unsubscribe := func() {
		s.subscribersMu.Lock()
		localSub, ok := s.subscribers[id]
		if ok {
			delete(s.subscribers, id)
		}
		s.subscribersMu.Unlock()
		if ok {
			// The pump goroutine owns ch and closes it on shutdown.
			close(localSub.done)
		}
	}

	return ch, missedEvents, unsubscribe
}

func (s *Service) PublishActivity(item types.Activity) {
	if !s.admit(item) {
		return
	}
	s.publish(item.EnvironmentID, types.ActivityStreamEvent{
		Type:       "activity",
		ActivityID: item.ID,
		Activity:   &item,
		Timestamp:  time.Now(),
	})
	s.changes.Publish(item)
}

func (s *Service) PublishMessage(environmentID string, activityType types.ActivityType, message types.ActivityMessage) {
	s.publish(environmentID, types.ActivityStreamEvent{
		Type:         "message",
		ActivityID:   message.ActivityID,
		ActivityType: activityType,
		Message:      &message,
		Timestamp:    time.Now(),
	})
}

// Reopen clears the terminal latch for an activity whose lifecycle can
// legitimately restart, such as a retried job summary.
func (s *Service) Reopen(activityID string) {
	s.terminalPublishedMu.Lock()
	delete(s.terminalPublished, activityID)
	s.terminalPublishedMu.Unlock()
}

func (s *Service) admit(item types.Activity) bool {
	s.terminalPublishedMu.Lock()
	defer s.terminalPublishedMu.Unlock()
	if !slices.Contains([]types.ActivityStatus{types.ActivityStatusSuccess, types.ActivityStatusFailed, types.ActivityStatusCancelled}, item.Status) {
		publishedAt, sealed := s.terminalPublished[item.ID]
		if sealed && time.Since(publishedAt) > terminalPublishRetention {
			delete(s.terminalPublished, item.ID)
			return true
		}
		return !sealed
	}
	now := time.Now()
	if now.Sub(s.lastTerminalSweep) >= time.Minute {
		maps.DeleteFunc(s.terminalPublished, func(_ string, publishedAt time.Time) bool {
			return now.Sub(publishedAt) > terminalPublishRetention
		})
		s.lastTerminalSweep = now
	}
	s.terminalPublished[item.ID] = now
	return true
}

func (s *Service) publish(environmentID string, event types.ActivityStreamEvent) {
	s.subscribersMu.RLock()
	subs := make([]*subscriber, 0, len(s.subscribers))
	for _, sub := range s.subscribers {
		if sub.environmentID == environmentID {
			subs = append(subs, sub)
		}
	}
	s.subscribersMu.RUnlock()

	for _, sub := range subs {
		// Source labeling mutates activity fields independently for each subscriber.
		subscriberEvent := event
		if event.Activity != nil {
			subscriberEvent.Activity = new(*event.Activity)
		}
		subscriberEvent.Activities = slices.Clone(event.Activities)
		sub.enqueue(subscriberEvent)
	}
}
