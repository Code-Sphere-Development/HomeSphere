package plugins

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"smarthome/internal/devices"
)

func TestBackoffSequence(t *testing.T) {
	var b backoff
	var got []time.Duration
	for range 12 {
		got = append(got, b.next(0))
	}
	want := []time.Duration{1, 2, 4, 8, 16, 32, 64, 128, 256, 300, 300, 300}
	for i := range want {
		if got[i] != want[i]*time.Second {
			t.Fatalf("delays %v", got)
		}
	}
	if d := b.next(59 * time.Second); d != 300*time.Second {
		t.Fatalf("short ready period reset the backoff: %v", d)
	}
	if d := b.next(60 * time.Second); d != time.Second {
		t.Fatalf("ready for 60s: %v, want 1s", d)
	}
	if d := b.next(0); d != 2*time.Second {
		t.Fatalf("after reset: %v", d)
	}
}

func TestRestarts24h(t *testing.T) {
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	r := restartLog{}
	r.add(now.Add(-25 * time.Hour))
	r.add(now.Add(-23 * time.Hour))
	r.add(now)
	if n := r.count(now); n != 2 {
		t.Fatalf("count %d, want 2", n)
	}
	if n := r.count(now.Add(23*time.Hour + time.Minute)); n != 1 {
		t.Fatalf("count later %d, want 1", n)
	}
}

// sleepRecorder replaces Host.sleep: it records the delays and returns at
// once.
type sleepRecorder struct {
	mu     sync.Mutex
	sleeps []time.Duration
}

func (r *sleepRecorder) sleep(ctx context.Context, d time.Duration) error {
	r.mu.Lock()
	r.sleeps = append(r.sleeps, d)
	r.mu.Unlock()
	return ctx.Err()
}

func (r *sleepRecorder) taken() []time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]time.Duration(nil), r.sleeps...)
}

func TestSupervisorBackoffGrows(t *testing.T) {
	e := newEnv(t, fakeSpec{id: "fake", builtin: true, env: []string{"FAKE_CRASH=always"}})
	rec := &sleepRecorder{}
	e.host.sleep = rec.sleep
	e.start(t)
	waitFor(t, "three restarts", func() bool { return len(rec.taken()) >= 3 })
	got := rec.taken()[:3]
	if got[0] != time.Second || got[1] != 2*time.Second || got[2] != 4*time.Second {
		t.Fatalf("delays %v", got)
	}
}

func TestStartTimeoutRestarts(t *testing.T) {
	e := newEnv(t, fakeSpec{id: "slow", builtin: true, env: []string{"FAKE_HANG_START=1"}})
	if err := e.settings.Set(context.Background(), SettingStartTimeout, 200*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	e.seedAvailable(t, "slow")
	rec := &sleepRecorder{}
	e.host.sleep = rec.sleep
	e.start(t)
	waitFor(t, "restart after start timeout", func() bool { return len(rec.taken()) >= 1 })
	waitFor(t, "last error", func() bool { return strings.Contains(e.status(t, "slow").LastError, "ready") })
	// Never ready: its capabilities are unavailable, not left "unknown".
	e.waitReported(t, "slow", "cap1", devices.AvailUnavailable, `{"on":true}`)

	// Disabling a plugin that never connected also marks them unavailable.
	if err := e.host.Disable(context.Background(), "slow"); err != nil {
		t.Fatal(err)
	}
	if err := e.reg.SetPluginAvailability(context.Background(), "slow", devices.AvailUnknown, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := e.host.Disable(context.Background(), "slow"); err != nil {
		t.Fatal(err)
	}
	e.waitReported(t, "slow", "cap1", devices.AvailUnavailable, `{"on":true}`)
}
