// Package events provides a non-blocking in-process publish/subscribe bus.
package events

import (
	"sync"
	"sync/atomic"
	"time"
)

// Event kinds.
const (
	KindState         = "state"
	KindDeviceEvent   = "device_event"
	KindDeviceChanged = "device_changed"
	KindPolicyChanged = "policy_changed"
	KindPluginStatus  = "plugin_status"
	// KindHealth carries health.ProblemEvent (a problem opened or resolved)
	// and, additionally when a mass outage opens, health.MassOutage
	// (plugin, unavailable and total devices). Subscribers must switch on
	// the payload type.
	KindHealth           = "health"
	KindDashboardChanged = "dashboard_changed"
	// KindCommand carries devices.CommandEvent: a command was sent
	// successfully (who sent it, to which capabilities).
	KindCommand = "command"
	// KindNotification carries notify.Event: an entry of a user's
	// notification center was added or changed (delivered to that user only).
	KindNotification = "notification"
	// KindAppsChanged (no payload): an app was added, changed, removed or
	// reordered, or its access list changed; navigations reload their apps.
	KindAppsChanged = "apps_changed"
	// KindMarketChanged (no payload): a marketplace source, its index or an
	// installed package changed; marketplace pages reload.
	KindMarketChanged = "market_changed"
	// KindTasksChanged carries tasks.ChangedEvent: task lists or their
	// tasks changed (the ids of the lists); only sessions that may see one
	// of them are told.
	KindTasksChanged = "tasks_changed"
	// KindCalendarsChanged carries calendar.ChangedEvent: calendars or
	// their occurrences changed (the ids of the calendars); only sessions
	// that may see one of them are told.
	KindCalendarsChanged = "calendars_changed"
	// KindTaskCompleted carries tasks.CompletedEvent: a task was completed
	// (automation triggers; not forwarded to sessions).
	KindTaskCompleted = "task_completed"
	// KindProviderChanged carries provider.ChangedEvent: a plugin that
	// provides tasks or calendars reported changes (task and calendar
	// services reconcile; not forwarded to sessions).
	KindProviderChanged = "provider_changed"
)

// Event is a single message on the bus.
type Event struct {
	Kind    string
	Payload any
	At      time.Time
}

// Subscription is a live subscription with observable drop statistics.
type Subscription struct {
	C <-chan Event

	id      uint64
	ch      chan Event
	kinds   map[string]struct{} // nil = all kinds
	dropped atomic.Uint64
	bus     *Bus
}

// ID identifies the subscription for Bus.Dropped.
func (s *Subscription) ID() uint64 { return s.id }

// Dropped returns the number of events discarded because the buffer was full.
func (s *Subscription) Dropped() uint64 { return s.dropped.Load() }

// Cancel removes the subscription and closes its channel. Idempotent.
func (s *Subscription) Cancel() { s.bus.remove(s) }

// Bus fans events out to subscribers without ever blocking the publisher.
// It is safe for concurrent use.
type Bus struct {
	mu           sync.RWMutex
	subs         map[uint64]*Subscription
	nextID       uint64
	droppedTotal atomic.Uint64
}

// New creates an empty bus.
func New() *Bus {
	return &Bus{subs: make(map[uint64]*Subscription)}
}

// Publish delivers ev to all matching subscribers. If a subscriber's buffer
// is full the event is dropped for that subscriber only. A zero At is set to now.
func (b *Bus) Publish(ev Event) {
	if ev.At.IsZero() {
		ev.At = time.Now()
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	for _, s := range b.subs {
		if s.kinds != nil {
			if _, ok := s.kinds[ev.Kind]; !ok {
				continue
			}
		}
		select {
		case s.ch <- ev:
		default:
			s.dropped.Add(1)
			b.droppedTotal.Add(1)
		}
	}
}

// Subscribe registers a subscriber with the given buffer size. With no kinds
// it receives all events. The returned func unsubscribes and closes the channel.
func (b *Bus) Subscribe(buffer int, kinds ...string) (<-chan Event, func()) {
	s := b.SubscribeWithStats(buffer, kinds...)
	return s.C, s.Cancel
}

// SubscribeWithStats is like Subscribe but returns a handle exposing the
// subscriber ID and its drop counter.
func (b *Bus) SubscribeWithStats(buffer int, kinds ...string) *Subscription {
	if buffer < 0 {
		buffer = 0
	}
	ch := make(chan Event, buffer)
	s := &Subscription{C: ch, ch: ch, bus: b}
	if len(kinds) > 0 {
		s.kinds = make(map[string]struct{}, len(kinds))
		for _, k := range kinds {
			s.kinds[k] = struct{}{}
		}
	}
	b.mu.Lock()
	b.nextID++
	s.id = b.nextID
	b.subs[s.id] = s
	b.mu.Unlock()
	return s
}

// Dropped returns the drop count of an active subscriber (0 if unknown).
func (b *Bus) Dropped(subscriberID uint64) uint64 {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if s, ok := b.subs[subscriberID]; ok {
		return s.Dropped()
	}
	return 0
}

// Subscribers returns the number of active subscribers (for tests that must
// wait until a service has subscribed).
func (b *Bus) Subscribers() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.subs)
}

// DroppedTotal returns the total number of dropped deliveries across all
// subscribers, including ones that have since unsubscribed.
func (b *Bus) DroppedTotal() uint64 { return b.droppedTotal.Load() }

func (b *Bus) remove(s *Subscription) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.subs[s.id]; !ok {
		return
	}
	delete(b.subs, s.id)
	close(s.ch)
}
