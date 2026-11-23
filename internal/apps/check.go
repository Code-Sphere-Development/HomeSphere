package apps

import (
	"context"
	"crypto/tls"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"smarthome/internal/health"
)

// Availability check values.
const (
	// CheckInterval, CheckTimeout and CheckThreshold: every app is probed
	// each interval; this many failures in a row raise a problem.
	CheckInterval  = 60 * time.Second
	CheckTimeout   = 5 * time.Second
	CheckThreshold = 3

	checkConcurrency = 8
)

// Availability states returned by Checker.Status.
const (
	StatusUp      = "up"
	StatusDown    = "down"
	StatusUnknown = "unknown"
)

// run is the state of one probed target: the failures in a row, when the
// run began, and the last result.
type run struct {
	fails int
	since time.Time
	up    bool
}

// record folds one probe result in; now is the time of the probe.
func (r *run) record(ok bool, now time.Time) {
	if ok {
		*r = run{up: true}
		return
	}
	if r.fails == 0 {
		r.since = now
	}
	r.fails++
	r.up = false
}

// appClient is the HTTP client of one app, rebuilt when the upstream
// address or the TLS option changes.
type appClient struct {
	upstream string
	skip     bool
	client   *http.Client
}

// Checker probes every app's upstream with GET and reports the results as
// health problems (health.ProblemSource). Any HTTP answer counts as up;
// connection, TLS and timeout errors count as down.
type Checker struct {
	Interval  time.Duration
	Timeout   time.Duration
	Threshold int

	st     *Store
	shared *http.Client // when set, used for every app (tests)
	now    func() time.Time

	mu      sync.Mutex
	runs    map[string]*run
	clients map[string]appClient

	probe        func(context.Context) error
	hasInstalled func(context.Context) bool
	super        run
	superSync    func(context.Context)

	portBusy   func() bool
	reloadPort func(context.Context) error
}

// NewChecker creates a Checker. A nil client makes it build one per app
// (certificate checks skipped only for apps with TLSSkipVerify, no proxy
// from the environment, no redirects followed); a given client is used for
// every app. A nil clock means time.Now.
func NewChecker(st *Store, client *http.Client, clock func() time.Time) *Checker {
	if clock == nil {
		clock = time.Now
	}
	return &Checker{Interval: CheckInterval, Timeout: CheckTimeout, Threshold: CheckThreshold,
		st: st, shared: client, now: clock, runs: map[string]*run{}, clients: map[string]appClient{}}
}

// SetSupervisorProbe makes the checker also probe the supervisor: probe
// fails when it does not answer, hasInstalled tells whether any installed
// app exists (without one the supervisor is not needed and not checked).
func (c *Checker) SetSupervisorProbe(probe func(ctx context.Context) error, hasInstalled func(ctx context.Context) bool) {
	c.mu.Lock()
	c.probe, c.hasInstalled = probe, hasInstalled
	c.mu.Unlock()
}

// SetSupervisorSync makes every check round call sync, whether or not an
// installed app exists: the marketplace re-pushes its signed indexes to a
// (re)started supervisor that lacks them (market.SupervisorApps.Sync).
func (c *Checker) SetSupervisorSync(sync func(ctx context.Context)) {
	c.mu.Lock()
	c.superSync = sync
	c.mu.Unlock()
}

// SetPortRetry makes every check round call reload when busy reports an
// app port that could not be bound (Manager.AnyPortBusy, Manager.Reload),
// so a port freed later is taken without an admin action.
func (c *Checker) SetPortRetry(busy func() bool, reload func(ctx context.Context) error) {
	c.mu.Lock()
	c.portBusy, c.reloadPort = busy, reload
	c.mu.Unlock()
}

// Run checks once at once and then every Interval until ctx is done.
func (c *Checker) Run(ctx context.Context) {
	t := time.NewTicker(c.Interval)
	defer t.Stop()
	for {
		c.CheckOnce(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// clientFor returns the client for app (c.mu held).
func (c *Checker) clientFor(app App) *http.Client {
	if c.shared != nil {
		return c.shared
	}
	if ac, ok := c.clients[app.ID]; ok && ac.upstream == app.UpstreamURL && ac.skip == app.TLSSkipVerify {
		return ac.client
	} else if ok {
		ac.client.CloseIdleConnections()
	}
	tr := &http.Transport{
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: c.Timeout}).DialContext,
		TLSClientConfig:       &tls.Config{InsecureSkipVerify: app.TLSSkipVerify}, //nolint:gosec // per-app opt-in for self-signed certificates
		TLSHandshakeTimeout:   c.Timeout,
		ResponseHeaderTimeout: c.Timeout,
		DisableKeepAlives:     true,
	}
	cl := &http.Client{
		Transport:     tr,
		Timeout:       c.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	c.clients[app.ID] = appClient{upstream: app.UpstreamURL, skip: app.TLSSkipVerify, client: cl}
	return cl
}

// check probes one app; any response is up.
func (c *Checker) check(ctx context.Context, cl *http.Client, app App) bool {
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, app.UpstreamURL, nil)
	if err != nil {
		return false
	}
	resp, err := cl.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return true
}

// CheckOnce retries busy app ports (see SetPortRetry), probes every app (a
// few at a time) and the supervisor, and forgets the state of apps that no
// longer exist.
func (c *Checker) CheckOnce(ctx context.Context) {
	c.mu.Lock()
	busy, reload := c.portBusy, c.reloadPort
	c.mu.Unlock()
	if busy != nil && reload != nil && busy() {
		if err := reload(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("apps: retry of busy app ports failed", "err", err)
		}
	}
	list, err := c.st.List(ctx)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("apps: availability check: list apps", "err", err)
		}
		return
	}
	clients := make([]*http.Client, len(list))
	c.mu.Lock()
	for i, a := range list {
		clients[i] = c.clientFor(a)
	}
	c.mu.Unlock()

	results := make([]bool, len(list))
	var wg sync.WaitGroup
	sem := make(chan struct{}, checkConcurrency)
	for i := range list {
		sem <- struct{}{}
		wg.Go(func() {
			defer func() { <-sem }()
			results[i] = c.check(ctx, clients[i], list[i])
		})
	}
	wg.Wait()
	if ctx.Err() != nil {
		return // results of an interrupted round are not failures
	}
	now := c.now()

	c.mu.Lock()
	seen := make(map[string]bool, len(list))
	for i, a := range list {
		seen[a.ID] = true
		r := c.runs[a.ID]
		if r == nil {
			r = &run{}
			c.runs[a.ID] = r
		}
		r.record(results[i], now)
	}
	for id := range c.runs {
		if !seen[id] {
			delete(c.runs, id)
		}
	}
	for id, ac := range c.clients {
		if !seen[id] {
			ac.client.CloseIdleConnections()
			delete(c.clients, id)
		}
	}
	probe, hasInstalled, superSync := c.probe, c.hasInstalled, c.superSync
	c.mu.Unlock()

	if superSync != nil {
		superSync(ctx)
	}
	if probe == nil || hasInstalled == nil {
		return
	}
	if !hasInstalled(ctx) {
		c.mu.Lock()
		c.super = run{}
		c.mu.Unlock()
		return
	}
	pctx, cancel := context.WithTimeout(ctx, c.Timeout)
	err = probe(pctx)
	cancel()
	if ctx.Err() != nil {
		return
	}
	c.mu.Lock()
	c.super.record(err == nil, now)
	c.mu.Unlock()
}

// Status returns "up", "down" (the last probe failed) or "unknown" (not
// probed yet, or no such app).
func (c *Checker) Status(appID string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	r := c.runs[appID]
	switch {
	case r == nil:
		return StatusUnknown
	case r.up:
		return StatusUp
	default:
		return StatusDown
	}
}

// Problems implements health.ProblemSource: app_unreachable per app past
// the threshold and supervisor_unreachable, each with Since at the first
// failure of the current run.
func (c *Checker) Problems(ctx context.Context) []health.Problem {
	list, err := c.st.List(ctx)
	if err != nil {
		list = nil
	}
	names := make(map[string]string, len(list))
	for _, a := range list {
		names[a.ID] = a.Name
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []health.Problem
	for _, a := range list { // List order is the apps' own sort order
		r := c.runs[a.ID]
		if r == nil || r.fails < c.Threshold {
			continue
		}
		out = append(out, health.Problem{Kind: health.KindAppUnreachable, Severity: health.SeverityProblem,
			Since: r.since, Detail: map[string]any{"app_id": a.ID, "name": names[a.ID]}})
	}
	if c.super.fails >= c.Threshold {
		out = append(out, health.Problem{Kind: health.KindSupervisorUnreachable, Severity: health.SeverityProblem,
			Since: c.super.since, Detail: map[string]any{}})
	}
	return out
}
