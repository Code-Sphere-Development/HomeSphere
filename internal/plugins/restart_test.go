package plugins

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func restartLauncher(env map[string][]string) *slowExitLauncher {
	return &slowExitLauncher{testLauncher: testLauncher{env: env}, running: map[string]int{}}
}

// Restart ends the plugin's process and starts a new one: no overlap, no
// crash counted.
func TestRestartStartsPluginAgain(t *testing.T) {
	sl := restartLauncher(map[string][]string{})
	e := newEnvWithLauncher(t, func(string) Launcher { return sl }, fakeSpec{id: "fake", builtin: true})
	e.start(t)
	e.waitReady(t, "fake")
	sup := e.supervisor("fake")

	if err := e.host.Restart(context.Background(), "fake"); err != nil {
		t.Fatal(err)
	}
	if e.supervisor("fake") == sup {
		t.Fatal("supervisor not replaced")
	}
	e.waitReady(t, "fake")
	sl.mu.Lock()
	defer sl.mu.Unlock()
	if sl.starts != 2 || sl.overlap || sl.running["fake"] != 1 {
		t.Fatalf("starts %d overlap %v running %d", sl.starts, sl.overlap, sl.running["fake"])
	}
	if s := e.status(t, "fake"); s.Restarts24h != 0 {
		t.Fatalf("restarts_24h %d after a requested restart", s.Restarts24h)
	}
	if n := e.host.RecentCrashes("fake", time.Hour); n != 0 {
		t.Fatalf("%d crashes counted", n)
	}
}

// A plugin waiting in a backoff is started at once, and the restart is no
// restart in the sense of restarts_24h.
func TestRestartSkipsBackoff(t *testing.T) {
	sl := restartLauncher(map[string][]string{"fake": {"FAKE_CRASH=once"}})
	e := newEnvWithLauncher(t, func(string) Launcher { return sl }, fakeSpec{id: "fake", builtin: true})
	var mu sync.Mutex
	sleeping := 0
	e.host.sleep = func(ctx context.Context, d time.Duration) error { // a backoff that never ends by itself
		mu.Lock()
		sleeping++
		mu.Unlock()
		<-ctx.Done()
		return ctx.Err()
	}
	e.start(t)
	waitFor(t, "backoff", func() bool { return e.status(t, "fake").Status == StatusBackoff })

	if err := e.host.Restart(context.Background(), "fake"); err != nil {
		t.Fatal(err)
	}
	e.waitReady(t, "fake") // FAKE_CRASH=once: the second run stays up
	if s := e.status(t, "fake"); s.Restarts24h != 0 {
		t.Fatalf("restarts_24h %d", s.Restarts24h)
	}
	mu.Lock()
	defer mu.Unlock()
	if sleeping != 1 {
		t.Fatalf("backoffs %d, want 1", sleeping)
	}
}

func TestRestartErrors(t *testing.T) {
	e := newEnv(t, fakeSpec{id: "fake", builtin: true})
	e.start(t)
	ctx := context.Background()
	e.waitReady(t, "fake")
	if err := e.host.Restart(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	if err := e.host.Disable(ctx, "fake"); err != nil {
		t.Fatal(err)
	}
	if err := e.host.Restart(ctx, "fake"); !errors.Is(err, ErrDisabled) {
		t.Fatalf("disabled: %v", err)
	}
	if s := e.status(t, "fake"); s.Status != StatusDisabled {
		t.Fatalf("a refused restart changed the status: %+v", s)
	}
}
