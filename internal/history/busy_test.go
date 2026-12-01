package history

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/events"
	"smarthome/internal/store"
)

// lockWrites makes every write of e.db fail with SQLITE_BUSY (after the short
// test busy timeout) until the returned release is called: a pooled
// connection holds BEGIN IMMEDIATE.
func lockWrites(t *testing.T, e *env) (release func()) {
	t.Helper()
	conn, err := e.db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(context.Background(), `BEGIN IMMEDIATE`); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	release = func() {
		once.Do(func() {
			_, _ = conn.ExecContext(context.Background(), `ROLLBACK`)
			conn.Close()
		})
	}
	t.Cleanup(release)
	return release
}

// newBusyEnv is an env whose writes give up quickly (one attempt, 20 ms).
func newBusyEnv(t *testing.T) *env {
	e := newEnvBusy(t, 20*time.Millisecond)
	e.db.SetTxRetry(1, time.Millisecond, time.Millisecond)
	return e
}

func TestWriterKeepsPendingWhileLocked(t *testing.T) {
	e := newBusyEnv(t)
	id, _ := e.capability(t, devices.CapSensor)
	release := lockWrites(t, e)
	e.start(t, Config{FlushInterval: 20 * time.Millisecond})
	e.publish(id, devices.AvailAvailable, `{"v":1}`, time.Now())

	time.Sleep(200 * time.Millisecond) // several failed flushes
	if n := e.count(t); n != 0 {
		t.Fatalf("rows = %d while the write lock is held", n)
	}
	release()
	eventually(t, "the pending row after the lock is released", func() bool { return e.count(t) == 1 })
}

func TestStorableLookupErrorKeepsEvent(t *testing.T) {
	e := newEnv(t)
	id, _ := e.capability(t, devices.CapSensor)

	// A writer whose database is gone: the lookup fails.
	broken, err := store.Open(filepath.Join(t.TempDir(), "gone.db"))
	if err != nil {
		t.Fatal(err)
	}
	broken.Close()
	w := NewWriter(broken, e.bus, Config{})
	t.Cleanup(w.sub.Cancel)

	w.add(events.Event{Kind: events.KindState, At: time.Now(), Payload: devices.StateEvent{
		CapabilityID: id, State: devices.CapState{Availability: devices.AvailAvailable}}})
	if len(w.deferred) != 1 || len(w.pending) != 0 {
		t.Fatalf("deferred = %d, pending = %d; want the event kept for a retry", len(w.deferred), len(w.pending))
	}
	if _, cached := w.groups[id]; cached {
		t.Fatal("a failed lookup was cached")
	}
	if w.lookupBackoff == 0 {
		t.Fatal("a failed lookup did not pause further lookups")
	}

	// The database is back (and the pause is over): the next flush looks the
	// capability up again and writes the row.
	w.db = e.db
	w.lookupRetryAt = time.Time{}
	if !w.flush(context.Background()) {
		t.Fatal("flush failed with a working database")
	}
	if n := e.count(t); n != 1 || len(w.deferred) != 0 {
		t.Fatalf("rows = %d, deferred = %d; want 1 and 0", n, len(w.deferred))
	}
}

func TestShutdownFlushRetries(t *testing.T) {
	e := newBusyEnv(t)
	id, _ := e.capability(t, devices.CapSensor)
	release := lockWrites(t, e)
	_, stop := e.start(t, Config{FlushInterval: time.Hour, ShutdownFlushAttempts: 4, ShutdownRetryWait: 60 * time.Millisecond})
	e.publish(id, devices.AvailAvailable, `{"v":1}`, time.Now())
	time.Sleep(50 * time.Millisecond) // the writer has the event buffered

	// The lock is held through the first attempt and released before the last.
	time.AfterFunc(100*time.Millisecond, release)
	stop()
	if n := e.count(t); n != 1 {
		t.Fatalf("rows = %d, want 1: the shutdown flush gave up too early", n)
	}
}

func TestShutdownFlushGivesUp(t *testing.T) {
	e := newBusyEnv(t)
	id, _ := e.capability(t, devices.CapSensor)
	lockWrites(t, e)
	_, stop := e.start(t, Config{FlushInterval: time.Hour, ShutdownFlushAttempts: 3, ShutdownRetryWait: 10 * time.Millisecond})
	e.publish(id, devices.AvailAvailable, `{"v":1}`, time.Now())
	time.Sleep(50 * time.Millisecond)

	done := make(chan struct{})
	go func() { stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown flush does not stop retrying")
	}
}

func TestPruneWaitsForStartDelay(t *testing.T) {
	e := newEnv(t)
	id, _ := e.capability(t, devices.CapSensor)
	old := store.FormatTime(time.Now().Add(-365 * 24 * time.Hour))
	if _, err := e.db.Exec(`INSERT INTO state_history (capability_id, ts, availability, reported) VALUES (?,?,?,?)`,
		id, old, "available", `{"v":1}`); err != nil {
		t.Fatal(err)
	}
	e.start(t, Config{FlushInterval: time.Hour, PruneDelay: 300 * time.Millisecond})

	time.Sleep(100 * time.Millisecond)
	if n := e.count(t); n != 1 {
		t.Fatalf("rows = %d: pruned before the start delay was over", n)
	}
	eventually(t, "prune after the start delay", func() bool { return e.count(t) == 0 })
}

func TestPruneDefaultDelayIsOneMinute(t *testing.T) {
	e := newEnv(t)
	w := NewWriter(e.db, e.bus, Config{})
	t.Cleanup(w.sub.Cancel)
	if w.cfg.PruneDelay != 60*time.Second {
		t.Fatalf("PruneDelay = %v, want 60s", w.cfg.PruneDelay)
	}
}
