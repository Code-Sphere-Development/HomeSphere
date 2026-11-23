package apps

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"smarthome/internal/health"
)

type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *testClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// checkEnv has a store with one app whose upstream answers with a switchable
// status (0 = close the connection without a response).
type checkEnv struct {
	*fixture
	ch     *Checker
	clock  *testClock
	app    App
	status atomic.Int32
}

func newCheckEnv(t *testing.T) *checkEnv {
	t.Helper()
	e := &checkEnv{fixture: newFixture(t), clock: &testClock{t: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}}
	e.status.Store(200)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if s := int(e.status.Load()); s != 0 {
			w.WriteHeader(s)
			return
		}
		hj, _ := w.(http.Hijacker)
		c, _, _ := hj.Hijack()
		_ = c.Close()
	}))
	t.Cleanup(up.Close)
	a, err := e.st.Create(context.Background(), NewApp{Name: "Kuma", UpstreamURL: up.URL})
	if err != nil {
		t.Fatal(err)
	}
	e.app = a
	e.ch = NewChecker(e.st, nil, e.clock.now)
	return e
}

func TestAnyHTTPResponseIsUp(t *testing.T) {
	e := newCheckEnv(t)
	e.status.Store(500)
	e.ch.CheckOnce(context.Background())
	if got := e.ch.Status(e.app.ID); got != "up" {
		t.Fatalf("status %q", got)
	}
}

func TestStatusUnknownBeforeFirstCheck(t *testing.T) {
	e := newCheckEnv(t)
	if got := e.ch.Status(e.app.ID); got != "unknown" {
		t.Fatalf("status %q", got)
	}
}

func TestThreeFailuresMakeProblem(t *testing.T) {
	e := newCheckEnv(t)
	ctx := context.Background()
	e.status.Store(0)
	first := e.clock.now()
	for i := 0; i < 2; i++ {
		e.ch.CheckOnce(ctx)
		e.clock.advance(time.Minute)
	}
	if ps := e.ch.Problems(ctx); len(ps) != 0 {
		t.Fatalf("problems after 2 failures: %v", ps)
	}
	if got := e.ch.Status(e.app.ID); got != "down" {
		t.Fatalf("status %q", got)
	}
	e.ch.CheckOnce(ctx)
	ps := e.ch.Problems(ctx)
	if len(ps) != 1 {
		t.Fatalf("problems %v", ps)
	}
	p := ps[0]
	if p.Kind != health.KindAppUnreachable || p.Severity != health.SeverityProblem || !p.Since.Equal(first) ||
		p.Detail["app_id"] != e.app.ID || p.Detail["name"] != "Kuma" {
		t.Fatalf("problem %+v", p)
	}
}

func TestRecoveryClearsProblem(t *testing.T) {
	e := newCheckEnv(t)
	ctx := context.Background()
	e.status.Store(0)
	for i := 0; i < 3; i++ {
		e.ch.CheckOnce(ctx)
	}
	if len(e.ch.Problems(ctx)) != 1 {
		t.Fatal("no problem")
	}
	e.status.Store(200)
	e.ch.CheckOnce(ctx)
	if ps := e.ch.Problems(ctx); len(ps) != 0 || e.ch.Status(e.app.ID) != "up" {
		t.Fatalf("problems %v status %q", ps, e.ch.Status(e.app.ID))
	}
	// A new run of failures starts counting from zero.
	e.status.Store(0)
	e.ch.CheckOnce(ctx)
	if len(e.ch.Problems(ctx)) != 0 {
		t.Fatal("problem after one failure")
	}
}

func TestDeletedAppLeavesState(t *testing.T) {
	e := newCheckEnv(t)
	ctx := context.Background()
	e.status.Store(0)
	for i := 0; i < 3; i++ {
		e.ch.CheckOnce(ctx)
	}
	if err := e.st.Delete(ctx, e.app.ID); err != nil {
		t.Fatal(err)
	}
	e.ch.CheckOnce(ctx)
	if len(e.ch.Problems(ctx)) != 0 || e.ch.Status(e.app.ID) != "unknown" {
		t.Fatal("state of deleted app kept")
	}
}

func TestTLSVerifyPerApp(t *testing.T) {
	e := newCheckEnv(t)
	ctx := context.Background()
	tls := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(tls.Close)
	strict, err := e.st.Create(ctx, NewApp{Name: "Strict", UpstreamURL: tls.URL})
	if err != nil {
		t.Fatal(err)
	}
	lax, err := e.st.Create(ctx, NewApp{Name: "Lax", UpstreamURL: tls.URL, TLSSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	e.ch.CheckOnce(ctx)
	if e.ch.Status(strict.ID) != "down" || e.ch.Status(lax.ID) != "up" {
		t.Fatalf("strict %q lax %q", e.ch.Status(strict.ID), e.ch.Status(lax.ID))
	}
}

func TestRedirectIsNotFollowed(t *testing.T) {
	e := newCheckEnv(t)
	var hits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	t.Cleanup(target.Close)
	rd := httptest.NewServer(http.RedirectHandler(target.URL, http.StatusFound))
	t.Cleanup(rd.Close)
	a, err := e.st.Create(context.Background(), NewApp{Name: "Redir", UpstreamURL: rd.URL})
	if err != nil {
		t.Fatal(err)
	}
	e.ch.CheckOnce(context.Background())
	if e.ch.Status(a.ID) != "up" || hits.Load() != 0 {
		t.Fatalf("status %q, redirect target hit %d times", e.ch.Status(a.ID), hits.Load())
	}
}

func TestSupervisorProblemOnlyWithInstalledApps(t *testing.T) {
	e := newCheckEnv(t)
	ctx := context.Background()
	var installed atomic.Bool
	var probeErr atomic.Value
	probeErr.Store(errors.New("socket gone"))
	e.ch.SetSupervisorProbe(func(context.Context) error { return probeErr.Load().(error) },
		func(context.Context) bool { return installed.Load() })
	supervisor := func() []health.Problem {
		var out []health.Problem
		for _, p := range e.ch.Problems(ctx) {
			if p.Kind == health.KindSupervisorUnreachable {
				out = append(out, p)
			}
		}
		return out
	}
	for i := 0; i < 5; i++ {
		e.ch.CheckOnce(ctx)
	}
	if len(supervisor()) != 0 {
		t.Fatal("problem without installed apps")
	}
	installed.Store(true)
	first := e.clock.now()
	for i := 0; i < 2; i++ {
		e.ch.CheckOnce(ctx)
		e.clock.advance(time.Minute)
	}
	if len(supervisor()) != 0 {
		t.Fatal("problem after 2 failures")
	}
	e.ch.CheckOnce(ctx)
	ps := supervisor()
	if len(ps) != 1 || ps[0].Severity != health.SeverityProblem || !ps[0].Since.Equal(first) {
		t.Fatalf("problems %+v", ps)
	}
	probeErr.Store(errors.New("x"))
	installed.Store(false)
	e.ch.CheckOnce(ctx)
	if len(supervisor()) != 0 {
		t.Fatal("problem kept after the last installed app is gone")
	}
}

func TestRunChecksUntilCancelled(t *testing.T) {
	e := newCheckEnv(t)
	e.ch.Interval = 10 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.ch.Run(ctx); close(done) }()
	deadline := time.Now().Add(3 * time.Second)
	for e.ch.Status(e.app.ID) != "up" && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not stop")
	}
	if e.ch.Status(e.app.ID) != "up" {
		t.Fatal("Run never checked")
	}
}

// A port that could not be bound is tried again once per check round.
func TestCheckRetriesBusyPorts(t *testing.T) {
	e := newCheckEnv(t)
	busy := true
	reloads := 0
	e.ch.SetPortRetry(func() bool { return busy }, func(context.Context) error { reloads++; return nil })
	e.ch.CheckOnce(context.Background())
	e.ch.CheckOnce(context.Background())
	if reloads != 2 {
		t.Fatalf("reloads with a busy port = %d, want 2", reloads)
	}
	busy = false
	e.ch.CheckOnce(context.Background())
	if reloads != 2 {
		t.Fatalf("reload without a busy port")
	}
}

func TestSupervisorSyncRunsEachRound(t *testing.T) {
	e := newCheckEnv(t)
	var rounds atomic.Int32
	e.ch.SetSupervisorSync(func(context.Context) { rounds.Add(1) })
	// No installed app and no probe: the sync runs anyway.
	for i := 0; i < 3; i++ {
		e.ch.CheckOnce(context.Background())
	}
	if n := rounds.Load(); n != 3 {
		t.Errorf("sync ran %d times", n)
	}
}
