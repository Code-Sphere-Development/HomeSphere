package health

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"smarthome/internal/audit"
	"smarthome/internal/devices"
	"smarthome/internal/events"
	"smarthome/internal/identity"
	"smarthome/internal/plugins"
)

type fakePlugins struct {
	mu       sync.Mutex
	list     []plugins.PluginStatus
	isolated bool
}

func (p *fakePlugins) List(context.Context) []plugins.PluginStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]plugins.PluginStatus(nil), p.list...)
}

func (p *fakePlugins) IsolationEnabled() bool { p.mu.Lock(); defer p.mu.Unlock(); return p.isolated }

func (p *fakePlugins) set(list ...plugins.PluginStatus) { p.mu.Lock(); p.list = list; p.mu.Unlock() }

type fakeResources struct {
	mu          sync.Mutex
	free, total uint64
	err         error
}

func (r *fakeResources) Disk(string) (uint64, uint64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.free, r.total, r.err
}

func (r *fakeResources) Memory() uint64 { return 123 << 20 }

type fakeBackup struct {
	mu    sync.Mutex
	at    time.Time
	known bool
}

func (b *fakeBackup) LastBackup(context.Context) (time.Time, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.at, b.known
}

type dropCounter struct{ n atomic.Uint64 }

func (d *dropCounter) get() uint64 { return d.n.Load() }

// TestPluginCrashVisible: a crashed plugin shows with its status, restart
// count and last error (Abnahme 7.12).
func TestPluginCrashVisible(t *testing.T) {
	f := newFixture(t)
	upd := t0.Add(-time.Minute)
	f.plugins.set(
		plugins.PluginStatus{ID: "ok", Enabled: true, Status: plugins.StatusReady},
		plugins.PluginStatus{ID: "off", Enabled: false, Status: plugins.StatusDisabled},
		plugins.PluginStatus{ID: "crashy", Enabled: true, Status: plugins.StatusBackoff, LastError: "exit status 2",
			Restarts24h: 3, UpdatedAt: upd},
		plugins.PluginStatus{ID: "broken", Enabled: true, Status: plugins.StatusFailed, LastError: "manifest: bad", UpdatedAt: upd},
		plugins.PluginStatus{ID: "orphan", Enabled: true, Status: plugins.StatusBackoff,
			LastError: "start: " + plugins.ErrLauncherGone.Error(), UpdatedAt: upd},
	)
	ps := f.check()
	p, ok := find(ps, KindPluginRestarting, "")
	if !ok || p.PluginID != "crashy" || p.Severity != SeverityWarning || p.Detail["last_error"] != "exit status 2" ||
		p.Detail["restarts_24h"] != 3 || !p.Since.Equal(upd) {
		t.Fatalf("%v %+v", ok, p)
	}
	p, ok = find(ps, KindPluginDown, "")
	if !ok || p.PluginID != "broken" || p.Severity != SeverityProblem || p.Detail["last_error"] != "manifest: bad" {
		t.Fatalf("%v %+v", ok, p)
	}
	p, ok = find(ps, KindLauncherGone, "")
	if !ok || p.PluginID != "orphan" || p.Severity != SeverityProblem {
		t.Fatalf("%v %+v", ok, p)
	}
	if len(ps) != 3 {
		t.Fatalf("%+v", ps)
	}
	if s := f.svc.Snapshot(); s.Status != StatusProblem || len(s.Plugins) != 5 {
		t.Fatalf("%+v", s)
	}
}

func TestBridgeDisconnected(t *testing.T) {
	f := newFixture(t)
	f.plugins.set(plugins.PluginStatus{ID: BridgePluginID, Enabled: true, Status: plugins.StatusReady})
	ctx := context.Background()
	if err := f.reg.UpsertFromPlugin(ctx, BridgePluginID, devices.PluginDevice{ExternalID: "x", Name: "x",
		Capabilities: []devices.PluginCapability{{ExternalID: "x.l", Key: "l", Name: "l", Type: devices.CapLight}}}); err != nil {
		t.Fatal(err)
	}
	if err := f.reg.ApplyStateFromPlugin(ctx, BridgePluginID, "x.l", devices.AvailAvailable, "", nil, t0); err != nil {
		t.Fatal(err)
	}
	if _, ok := find(f.check(), KindBridgeDisconnected, ""); ok {
		t.Fatal("connected bridge reported")
	}
	if err := f.reg.SetPluginAvailability(ctx, BridgePluginID, devices.AvailUnavailable, t0); err != nil {
		t.Fatal(err)
	}
	if p, ok := find(f.check(), KindBridgeDisconnected, ""); !ok || p.PluginID != BridgePluginID || p.Severity != SeverityProblem {
		t.Fatalf("%v %+v", ok, p)
	}
}

func TestSecurityChecks(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if ps := f.check(); len(ps) != 0 {
		t.Fatalf("%+v", ps)
	}
	admin, err := f.ids.CreateUser(ctx, identity.NewUser{Username: "admin", IsAdmin: true})
	if err != nil {
		t.Fatal(err)
	}
	p, ok := find(f.check(), KindAdminWithout2FA, "")
	if !ok || p.Detail["user_id"] != admin.ID || p.Severity != SeverityWarning {
		t.Fatalf("%v %+v", ok, p)
	}

	failed := func(n int, at time.Time) {
		for range n {
			e := audit.AdminEntry(audit.Actor{Kind: "anonymous"}, "auth.login_failed", "user", "", "x", nil)
			e.TS = at
			if err := f.audit.Record(ctx, e); err != nil {
				t.Fatal(err)
			}
		}
	}
	failed(5, t0.Add(-2*time.Hour)) // outside the hour
	failed(20, t0.Add(-10*time.Minute))
	if _, ok := find(f.check(), KindManyFailedLogins, ""); ok {
		t.Fatal("20 failures reported")
	}
	failed(1, t0.Add(-time.Minute))
	if p, ok := find(f.check(), KindManyFailedLogins, ""); !ok || p.Detail["count"] != 21 {
		t.Fatalf("%v %+v", ok, p)
	}

	f.plugins.mu.Lock()
	f.plugins.isolated = false
	f.plugins.mu.Unlock()
	if _, ok := find(f.check(), KindPluginIsolationDisabled, ""); !ok {
		t.Fatal("isolation")
	}

	f.svc.RecordInsecureAccess("203.0.113.9")
	p, ok = find(f.check(), KindInsecureExternalAccess, "")
	if !ok || p.Detail["client_ip"] != "203.0.113.9" || !p.Since.Equal(t0) {
		t.Fatalf("%v %+v", ok, p)
	}
	f.clock.add(24*time.Hour + time.Second)
	if _, ok := find(f.check(), KindInsecureExternalAccess, ""); ok {
		t.Fatal("insecure access reported after 24 h")
	}
}

func TestEventsDroppedLastHour(t *testing.T) {
	f := newFixture(t)
	if _, ok := find(f.check(), KindEventsDropped, ""); ok {
		t.Fatal("no drops yet")
	}
	f.drops.n.Add(3)
	f.clock.add(time.Minute)
	if p, ok := find(f.check(), KindEventsDropped, ""); !ok || p.Severity != SeverityWarning || !p.Since.Equal(t0.Add(time.Minute)) {
		t.Fatalf("%v %+v", ok, p)
	}
	f.clock.add(59 * time.Minute)
	if _, ok := find(f.check(), KindEventsDropped, ""); !ok {
		t.Fatal("gone within the hour")
	}
	f.clock.add(time.Minute)
	if _, ok := find(f.check(), KindEventsDropped, ""); ok {
		t.Fatal("still reported after an hour without drops")
	}
}

func TestDiskAndBackup(t *testing.T) {
	f := newFixture(t)
	f.res.mu.Lock()
	f.res.free, f.res.total = 9, 100
	f.res.mu.Unlock()
	if p, ok := find(f.check(), KindDiskLow, ""); !ok || p.Severity != SeverityWarning {
		t.Fatalf("%v %+v", ok, p)
	}
	f.res.mu.Lock()
	f.res.err = errors.New("statfs failed")
	f.res.mu.Unlock()
	if _, ok := find(f.check(), KindDiskLow, ""); ok {
		t.Fatal("disk_low without numbers")
	}
	// Unknown backup state (no backups yet, Task 18): no problem.
	if _, ok := find(f.check(), KindBackupOld, ""); ok {
		t.Fatal("backup_old without information")
	}
	f.backup.mu.Lock()
	f.backup.at, f.backup.known = t0.Add(-47*time.Hour), true
	f.backup.mu.Unlock()
	if _, ok := find(f.check(), KindBackupOld, ""); ok {
		t.Fatal("47 h is not old")
	}
	f.backup.mu.Lock()
	f.backup.at = t0.Add(-49 * time.Hour)
	f.backup.mu.Unlock()
	if p, ok := find(f.check(), KindBackupOld, ""); !ok || p.Severity != SeverityWarning {
		t.Fatalf("%v %+v", ok, p)
	}
	s := f.svc.Snapshot()
	if s.Resources.MemoryBytes != 123<<20 || s.Resources.DBBytes <= 0 {
		t.Fatalf("%+v", s.Resources)
	}
}

// TestHealthEventsPublished: opened and resolved problems go over the bus.
func TestHealthEventsPublished(t *testing.T) {
	f := newFixture(t)
	sub, cancel := f.bus.Subscribe(16, events.KindHealth)
	defer cancel()
	f.plugins.set(plugins.PluginStatus{ID: "p", Enabled: true, Status: plugins.StatusFailed})
	f.check()
	f.check() // unchanged: no second event
	f.plugins.set(plugins.PluginStatus{ID: "p", Enabled: true, Status: plugins.StatusReady})
	f.check()
	var got []ProblemEvent
	timeout := time.After(2 * time.Second)
	for len(got) < 2 {
		select {
		case ev := <-sub:
			if pe, ok := ev.Payload.(ProblemEvent); ok {
				got = append(got, pe)
			}
		case <-timeout:
			t.Fatalf("events %+v", got)
		}
	}
	if !got[0].Opened || got[0].Problem.Kind != KindPluginDown || got[1].Opened || got[1].Problem.PluginID != "p" {
		t.Fatalf("%+v", got)
	}
	select {
	case ev := <-sub:
		t.Fatalf("extra event %+v", ev)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestDailyValues(t *testing.T) {
	f := newFixture(t)
	f.capability("l", devices.PluginCapability{Type: devices.CapLight})
	f.capability("m", devices.PluginCapability{Type: devices.CapLight})
	f.report("l", devices.AvailAvailable, `{"on":true}`, t0)
	f.report("m", devices.AvailUnavailable, "", t0)
	f.clock.set(t0.Add(5 * time.Minute))
	f.check()
	ctx := context.Background()
	if err := f.svc.recordDaily(ctx); err != nil {
		t.Fatal(err)
	}
	f.clock.add(24 * time.Hour)
	f.report("m", devices.AvailAvailable, `{"on":true}`, f.clock.now())
	f.check()
	if err := f.svc.recordDaily(ctx); err != nil {
		t.Fatal(err)
	}
	ds, err := f.svc.Daily(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(ds) != 2 || ds[0].Day != "2026-11-20" || ds[0].AvailableRatio != 0.5 || ds[0].Problems != 1 ||
		ds[1].Day != "2026-11-21" || ds[1].AvailableRatio != 1 || ds[1].Problems != 0 {
		t.Fatalf("%+v", ds)
	}
	// Older than 30 days is pruned.
	f.clock.add(31 * 24 * time.Hour)
	f.check()
	if err := f.svc.recordDaily(ctx); err != nil {
		t.Fatal(err)
	}
	if ds, _ = f.svc.Daily(ctx); len(ds) != 1 {
		t.Fatalf("%+v", ds)
	}
}

func TestSortProblems(t *testing.T) {
	ps := []Problem{
		{Kind: "b", Severity: SeverityWarning, Since: t0},
		{Kind: "a", Severity: SeverityProblem, Since: t0.Add(time.Hour)},
		{Kind: "c", Severity: SeverityWarning, Since: t0.Add(-time.Hour)},
		{Kind: "d", Severity: SeverityProblem, Since: t0},
	}
	SortProblems(ps)
	var got string
	for _, p := range ps {
		got += p.Kind
	}
	if got != "dacb" {
		t.Fatal(got)
	}
	if StatusOf(nil) != StatusOK || StatusOf(ps[2:]) != StatusWarning || StatusOf(ps) != StatusProblem {
		t.Fatal("status")
	}
}

type extraSource struct {
	mu sync.Mutex
	ps []Problem
}

func (e *extraSource) Problems(context.Context) []Problem {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]Problem(nil), e.ps...)
}

// TestExtraProblemSources: problems of further sources (the backup
// package) are part of the check, with a first-seen Since.
func TestExtraProblemSources(t *testing.T) {
	f := newFixture(t)
	extra := &extraSource{ps: []Problem{{Kind: KindSecretsUnreadable, Severity: SeverityProblem, Detail: map[string]any{"count": 2}}}}
	f.svc.cfg.Extra = []ProblemSource{extra}
	p, ok := find(f.check(), KindSecretsUnreadable, "")
	if !ok || p.Severity != SeverityProblem || !p.Since.Equal(t0) {
		t.Fatalf("%v %+v", ok, p)
	}
	extra.mu.Lock()
	extra.ps = nil
	extra.mu.Unlock()
	if _, ok := find(f.check(), KindSecretsUnreadable, ""); ok {
		t.Fatal("resolved problem still reported")
	}
}
