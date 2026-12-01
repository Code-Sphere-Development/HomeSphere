package history

import (
	"context"
	"fmt"
	"testing"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/events"
)

func TestDeferredKeepsOrderPerCapability(t *testing.T) {
	e := newEnv(t)
	id, _ := e.capability(t, devices.CapSensor)
	w := brokenWriter(t, e)
	base := time.Now().Add(-time.Hour)
	// Values alternate, so every event differs from its predecessor and a
	// misordered comparison with the last value would drop real ones.
	ev := func(i int) events.Event {
		return events.Event{Kind: events.KindState, At: base.Add(time.Duration(i) * time.Second),
			Payload: devices.StateEvent{CapabilityID: id, State: devices.CapState{
				Availability: devices.AvailAvailable, Reported: []byte(fmt.Sprintf(`{"v":%d}`, i%2))}}}
	}
	total := insertChunk + 50
	for i := 0; i < total; i++ {
		w.add(ev(i)) // all deferred: the lookups fail
	}
	w.db = e.db
	w.lookupRetryAt = time.Time{}
	w.retryDeferred(context.Background(), false) // the first insertChunk
	w.add(ev(total))                             // a live event: queues behind the rest
	if len(w.deferred) != 51 {
		t.Fatalf("deferred = %d, want 51: the live event overtook older ones", len(w.deferred))
	}
	w.retryDeferred(context.Background(), false)
	if !w.flushCtx(context.Background(), 1) {
		t.Fatal("flush failed")
	}
	if n := e.count(t); n != total+1 {
		t.Fatalf("rows = %d, want %d: a later value was dropped by a misordered comparison", n, total+1)
	}
}

func TestIntakeContinuesWhileLocked(t *testing.T) {
	// A long busy timeout: only the flush timeout and the pause after a failed
	// flush keep the Run loop reading.
	e := newEnvBusy(t, 30*time.Second)
	id, _ := e.capability(t, devices.CapSensor)
	lockWrites(t, e)
	w, _ := e.start(t, Config{Buffer: 64, MaxBatch: 10, FlushInterval: time.Hour, FlushTimeout: 100 * time.Millisecond})
	base := time.Now()
	for i := 0; i < 300; i++ {
		e.publish(id, devices.AvailAvailable, fmt.Sprintf(`{"v":%d}`, i), base.Add(time.Duration(i)*time.Millisecond))
		time.Sleep(2 * time.Millisecond)
	}
	if d := w.Dropped(); d != 0 {
		t.Fatalf("dropped %d events: the writer stopped reading the bus", d)
	}
	if f := w.flushFailures.Load(); f > 2 {
		t.Fatalf("%d failed flushes: every event started another one", f)
	}
}

func TestPendingOverflowIsCounted(t *testing.T) {
	e := newBusyEnv(t)
	id, _ := e.capability(t, devices.CapSensor)
	w := NewWriter(e.db, e.bus, Config{})
	t.Cleanup(w.sub.Cancel)
	lockWrites(t, e)
	for i := 0; i < maxPending+5; i++ {
		w.pending = append(w.pending, row{capID: id, ts: "t", avail: "available"})
	}
	if w.flushCtx(context.Background(), 1) {
		t.Fatal("flush succeeded under a lock")
	}
	if w.Lost() != 5 || len(w.pending) != maxPending {
		t.Fatalf("lost = %d, pending = %d; want 5 and %d", w.Lost(), len(w.pending), maxPending)
	}
}
