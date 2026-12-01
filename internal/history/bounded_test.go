package history

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/events"
	"smarthome/internal/store"
)

func stateEvent(capID string, i int) events.Event {
	return events.Event{Kind: events.KindState, At: time.Now().Add(time.Duration(i) * time.Millisecond),
		Payload: devices.StateEvent{CapabilityID: capID, State: devices.CapState{
			Availability: devices.AvailAvailable, Reported: []byte(fmt.Sprintf(`{"v":%d}`, i))}}}
}

func brokenWriter(t *testing.T, e *env) *Writer {
	t.Helper()
	broken, err := store.Open(filepath.Join(t.TempDir(), "gone.db"))
	if err != nil {
		t.Fatal(err)
	}
	broken.Close()
	w := NewWriter(broken, e.bus, Config{})
	t.Cleanup(w.sub.Cancel)
	return w
}

func TestLookupFailurePausesFurtherLookups(t *testing.T) {
	e := newEnv(t)
	id, _ := e.capability(t, devices.CapSensor)
	w := brokenWriter(t, e)

	w.add(stateEvent(id, 0))
	first := w.lookupRetryAt
	if first.IsZero() || w.lookupBackoff != lookupBackoffMin {
		t.Fatalf("backoff = %v, retry at %v after the first failure", w.lookupBackoff, first)
	}
	// Further events are kept without a query: no new failure, backoff unchanged.
	for i := 1; i < 50; i++ {
		w.add(stateEvent(id, i))
	}
	if len(w.deferred) != 50 || w.lookupBackoff != lookupBackoffMin || !w.lookupRetryAt.Equal(first) {
		t.Fatalf("deferred = %d, backoff = %v: lookups were not skipped", len(w.deferred), w.lookupBackoff)
	}
	// Repeated failures double the pause up to a maximum.
	for i := 0; i < 10; i++ {
		w.lookupFailed(context.DeadlineExceeded)
	}
	if w.lookupBackoff != lookupBackoffMax {
		t.Fatalf("backoff = %v, want the maximum %v", w.lookupBackoff, lookupBackoffMax)
	}
}

func TestLookupErrorLogIsRateLimited(t *testing.T) {
	e := newEnv(t)
	w := NewWriter(e.db, e.bus, Config{})
	t.Cleanup(w.sub.Cancel)
	for i := 0; i < 20; i++ {
		w.lookupFailed(context.DeadlineExceeded)
	}
	if w.lookupSkipped != 19 {
		t.Fatalf("skipped = %d, want 19 (only the first of 20 logged)", w.lookupSkipped)
	}
}

func TestRetryDeferredIsBoundedAndBatched(t *testing.T) {
	e := newEnv(t)
	id, _ := e.capability(t, devices.CapSensor)
	w := brokenWriter(t, e)
	total := 2*insertChunk + 50
	for i := 0; i < total; i++ {
		w.add(stateEvent(id, i))
	}
	w.db = e.db
	w.lookupRetryAt = time.Time{}

	w.retryDeferred(context.Background(), false)
	if len(w.deferred) != total-insertChunk {
		t.Fatalf("deferred = %d, want %d: one call handles at most %d events", len(w.deferred), total-insertChunk, insertChunk)
	}
	if len(w.pending) != insertChunk {
		t.Fatalf("pending = %d, want %d", len(w.pending), insertChunk)
	}
	if _, cached := w.groups[id]; !cached {
		t.Fatal("the batch lookup did not fill the cache")
	}
}

func TestRetryDeferredWaitsForBackoffUnlessForced(t *testing.T) {
	e := newEnv(t)
	id, _ := e.capability(t, devices.CapSensor)
	w := brokenWriter(t, e)
	w.add(stateEvent(id, 0))
	w.db = e.db // back, but the pause is not over

	w.retryDeferred(context.Background(), false)
	if len(w.deferred) != 1 {
		t.Fatal("deferred events were looked up during the pause")
	}
	w.retryDeferred(context.Background(), true)
	if len(w.deferred) != 0 || len(w.pending) != 1 {
		t.Fatalf("deferred = %d, pending = %d after a forced retry", len(w.deferred), len(w.pending))
	}
}

func TestRetryDeferredFailureKeepsAllAndPauses(t *testing.T) {
	e := newEnv(t)
	id, _ := e.capability(t, devices.CapSensor)
	w := brokenWriter(t, e)
	for i := 0; i < 30; i++ {
		w.add(stateEvent(id, i))
	}
	w.lookupRetryAt = time.Time{}
	w.lookupBackoff = 0
	w.retryDeferred(context.Background(), false) // still broken: one failed query
	if len(w.deferred) != 30 || w.lookupBackoff == 0 {
		t.Fatalf("deferred = %d, backoff = %v; want all kept and a pause", len(w.deferred), w.lookupBackoff)
	}
}

func TestShutdownFlushHasADeadline(t *testing.T) {
	// A long busy timeout and many attempts: only the budget can end this.
	e := newEnvBusy(t, 30*time.Second)
	id, _ := e.capability(t, devices.CapSensor)
	lockWrites(t, e)
	_, stop := e.start(t, Config{FlushInterval: time.Hour, ShutdownFlushAttempts: 100,
		ShutdownRetryWait: 20 * time.Millisecond, ShutdownBudget: 300 * time.Millisecond})
	e.publish(id, devices.AvailAvailable, `{"v":1}`, time.Now())
	time.Sleep(50 * time.Millisecond)

	start := time.Now()
	stop()
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("shutdown flush took %v with a 300 ms budget", d)
	}
}

func TestDeferredLeftoverIsNoFlushFailure(t *testing.T) {
	e := newEnv(t)
	id, _ := e.capability(t, devices.CapSensor)
	w := NewWriter(e.db, e.bus, Config{})
	t.Cleanup(w.sub.Cancel)
	w.pending = append(w.pending, row{capID: id, ts: store.FormatTime(time.Now()), avail: "available"})
	w.deferred = append(w.deferred, stateEvent(id, 1))

	if !w.flushCtx(context.Background(), shutdownTxAttempts) {
		t.Fatal("flush reports failure although all pending rows were committed")
	}
	if n := e.count(t); n != 1 {
		t.Fatalf("rows = %d, want 1", n)
	}
}

func TestFirstPruneDelay(t *testing.T) {
	e := newEnv(t)
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	w := NewWriter(e.db, e.bus, Config{Now: func() time.Time { return now }, PruneInterval: time.Hour, PruneDelay: time.Minute})
	t.Cleanup(w.sub.Cancel)
	ctx := context.Background()
	set := func(age time.Duration) {
		if _, err := e.db.Exec(`INSERT INTO history_meta(id, last_pruned_at) VALUES (1, ?)
			ON CONFLICT(id) DO UPDATE SET last_pruned_at = excluded.last_pruned_at`, store.FormatTime(now.Add(-age))); err != nil {
			t.Fatal(err)
		}
	}
	if d := w.firstPruneDelay(ctx); d != overdueStartDelay {
		t.Fatalf("never pruned: %v, want %v", d, overdueStartDelay)
	}
	set(10 * time.Minute)
	if d := w.firstPruneDelay(ctx); d != 50*time.Minute {
		t.Fatalf("pruned 10 min ago: %v, want 50m", d)
	}
	set(90 * time.Minute)
	if d := w.firstPruneDelay(ctx); d != time.Minute {
		t.Fatalf("overdue by half an interval: %v, want the normal delay", d)
	}
	set(3 * time.Hour)
	if d := w.firstPruneDelay(ctx); d != overdueStartDelay {
		t.Fatalf("very overdue: %v, want %v", d, overdueStartDelay)
	}
}

func TestPruneRecordsItsTime(t *testing.T) {
	e := newEnv(t)
	e.start(t, Config{FlushInterval: time.Hour, PruneDelay: 20 * time.Millisecond})
	eventually(t, "history_meta after the first prune", func() bool {
		var n int
		_ = e.db.QueryRow(`SELECT COUNT(*) FROM history_meta`).Scan(&n)
		return n == 1
	})
}
