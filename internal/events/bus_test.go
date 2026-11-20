package events_test

import (
	"sync"
	"testing"
	"time"

	"smarthome/internal/events"
)

func recv(t *testing.T, ch <-chan events.Event) (events.Event, bool) {
	t.Helper()
	select {
	case ev, ok := <-ch:
		return ev, ok
	case <-time.After(time.Second):
		t.Fatal("timeout waiting for event")
		return events.Event{}, false
	}
}

func TestPublishReachesMatchingSubscribers(t *testing.T) {
	bus := events.New()
	states, cancelStates := bus.Subscribe(4, events.KindState)
	defer cancelStates()
	all, cancelAll := bus.Subscribe(4)
	defer cancelAll()
	health, cancelHealth := bus.Subscribe(4, events.KindHealth, events.KindPluginStatus)
	defer cancelHealth()

	bus.Publish(events.Event{Kind: events.KindState, Payload: "p"})

	if ev, _ := recv(t, states); ev.Kind != events.KindState || ev.Payload != "p" || ev.At.IsZero() {
		t.Fatalf("unexpected event %+v", ev)
	}
	if ev, _ := recv(t, all); ev.Kind != events.KindState {
		t.Fatalf("unexpected event %+v", ev)
	}
	select {
	case ev := <-health:
		t.Fatalf("health subscriber got %+v", ev)
	default:
	}
}

func TestSlowSubscriberDoesNotBlockPublish(t *testing.T) {
	bus := events.New()
	sub := bus.SubscribeWithStats(1, events.KindState)
	defer sub.Cancel()

	start := time.Now()
	for i := 0; i < 1000; i++ {
		bus.Publish(events.Event{Kind: events.KindState, Payload: i})
	}
	if d := time.Since(start); d > 50*time.Millisecond {
		t.Fatalf("publish blocked: %v", d)
	}
	if got := sub.Dropped(); got != 999 {
		t.Fatalf("Dropped = %d, want 999", got)
	}
	if got := bus.Dropped(sub.ID()); got != 999 {
		t.Fatalf("bus.Dropped = %d, want 999", got)
	}
	if got := bus.DroppedTotal(); got != 999 {
		t.Fatalf("DroppedTotal = %d, want 999", got)
	}
}

func TestUnsubscribeClosesChannel(t *testing.T) {
	bus := events.New()
	ch, cancel := bus.Subscribe(1)
	cancel()
	cancel() // idempotent
	if _, ok := <-ch; ok {
		t.Fatal("channel should be closed")
	}
	bus.Publish(events.Event{Kind: events.KindState}) // must not panic
}

func TestConcurrentUse(t *testing.T) {
	bus := events.New()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				bus.Publish(events.Event{Kind: events.KindState})
			}
		}()
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				ch, cancel := bus.Subscribe(2)
				select {
				case <-ch:
				default:
				}
				cancel()
			}
		}()
	}
	wg.Wait()
}
