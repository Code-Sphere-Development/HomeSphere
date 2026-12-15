package health

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"smarthome/internal/audit"
	"smarthome/internal/devices"
	"smarthome/internal/events"
	"smarthome/internal/identity"
	"smarthome/internal/plugins"
	"smarthome/internal/policy"
	"smarthome/internal/store"
)

func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	os.Exit(m.Run())
}

// t0 is a Friday, 12:00 UTC.
var t0 = time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time  { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) set(t time.Time) { c.mu.Lock(); c.t = t; c.mu.Unlock() }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// fixture is a health service on a fresh database with fake plugins,
// resources and backup information.
type fixture struct {
	t       *testing.T
	db      *store.DB
	bus     *events.Bus
	ids     *identity.Service
	audit   *audit.Log
	reg     *devices.Registry
	clock   *clock
	plugins *fakePlugins
	res     *fakeResources
	backup  *fakeBackup
	drops   *dropCounter
	svc     *Service
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "h.db")
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	bus := events.New()
	ids := identity.NewService(db, bus)
	pst := policy.NewStore(db, bus)
	eng := policy.NewEngine(pst, policy.NewIdentityLookup(ids), nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { eng.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	f := &fixture{t: t, db: db, bus: bus, ids: ids, audit: audit.New(db), reg: devices.NewRegistry(db, bus, eng, pst),
		clock: &clock{t: t0}, plugins: &fakePlugins{isolated: true}, res: &fakeResources{free: 50, total: 100},
		backup: &fakeBackup{}, drops: &dropCounter{}}
	f.svc = New(Config{DB: db, Devices: f.reg, Bus: bus, Plugins: f.plugins, Admins: ids, Audit: f.audit,
		Backup: f.backup, Resources: f.res, DataDir: dir, DBPath: dbPath, DropCounters: []func() uint64{f.drops.get},
		Now: f.clock.now, Location: time.UTC})
	return f
}

// capability reports a device of plugin "sim" with one capability and
// returns the capability ID.
func (f *fixture) capability(ext string, pc devices.PluginCapability) string {
	f.t.Helper()
	pc.ExternalID = ext
	if pc.Key == "" {
		pc.Key = string(pc.Type)
	}
	if pc.Name == "" {
		pc.Name = pc.Key
	}
	ctx := context.Background()
	if err := f.reg.UpsertFromPlugin(ctx, "sim", devices.PluginDevice{ExternalID: "dev-" + ext, Name: ext,
		Capabilities: []devices.PluginCapability{pc}}); err != nil {
		f.t.Fatal(err)
	}
	var id string
	if err := f.db.QueryRow(`SELECT capability_id FROM capability_sources WHERE plugin_id='sim' AND external_capability_id=?`, ext).
		Scan(&id); err != nil {
		f.t.Fatal(err)
	}
	return id
}

func (f *fixture) report(ext string, a devices.Availability, reported string, at time.Time) {
	f.t.Helper()
	var rep json.RawMessage
	if reported != "" {
		rep = json.RawMessage(reported)
	}
	if err := f.reg.ApplyStateFromPlugin(context.Background(), "sim", ext, a, "", rep, at); err != nil {
		f.t.Fatal(err)
	}
}

// check runs the checks and returns the problems.
func (f *fixture) check() []Problem {
	f.t.Helper()
	if err := f.svc.Check(context.Background()); err != nil {
		f.t.Fatal(err)
	}
	return f.svc.Snapshot().Problems
}

func find(ps []Problem, kind, capID string) (Problem, bool) {
	for _, p := range ps {
		if p.Kind == kind && (capID == "" || p.CapabilityID == capID) {
			return p, true
		}
	}
	return Problem{}, false
}

func TestUnavailableAfterTwoMinutes(t *testing.T) {
	f := newFixture(t)
	c := f.capability("lamp", devices.PluginCapability{Type: devices.CapLight})
	f.report("lamp", devices.AvailUnavailable, "", t0)
	f.clock.set(t0.Add(119 * time.Second))
	if p, ok := find(f.check(), KindUnavailable, c); ok {
		t.Fatalf("too early: %+v", p)
	}
	f.clock.set(t0.Add(2 * time.Minute))
	p, ok := find(f.check(), KindUnavailable, c)
	if !ok || p.Severity != SeverityProblem || !p.Since.Equal(t0) || p.PluginID != "sim" || p.DeviceID == "" {
		t.Fatalf("%v %+v", ok, p)
	}
	if s := f.svc.Snapshot(); s.Status != StatusProblem {
		t.Fatalf("status %s", s.Status)
	}
	f.report("lamp", devices.AvailAvailable, `{"on":true}`, t0.Add(3*time.Minute))
	f.clock.set(t0.Add(3 * time.Minute))
	if _, ok := find(f.check(), KindUnavailable, c); ok {
		t.Fatal("problem stays after the device came back")
	}
	if s := f.svc.Snapshot(); s.Status != StatusOK {
		t.Fatalf("status %s", s.Status)
	}
}

// TestExpectedOfflineSuppressed: the simulator TV is unavailable by
// default; marked expected offline it raises no problem (Abnahme 7.12).
func TestExpectedOfflineSuppressed(t *testing.T) {
	f := newFixture(t)
	c := f.capability("sim-tv.player", devices.PluginCapability{Type: devices.CapMediaPlayer, ConfirmsState: true})
	f.report("sim-tv.player", devices.AvailUnavailable, `{"on":false}`, t0)
	f.clock.set(t0.Add(10 * time.Minute))
	if _, ok := find(f.check(), KindUnavailable, c); !ok {
		t.Fatal("unavailable TV not reported before it is marked")
	}
	yes := true
	if err := f.reg.UpdateCapability(context.Background(), c, devices.CapabilityPatch{ExpectedOffline: &yes}); err != nil {
		t.Fatal(err)
	}
	if ps := f.check(); len(ps) != 0 {
		t.Fatalf("expected offline still reported: %+v", ps)
	}
}

func TestOfflineWindowAcrossMidnight(t *testing.T) {
	loc := time.FixedZone("CET", 3600)
	ws := []devices.OfflineWindow{{Days: []int{5}, From: "22:00", To: "07:00"}} // Friday night
	at := func(day, hh, mm int) time.Time { return time.Date(2026, 11, day, hh, mm, 0, 0, loc) }
	for _, tc := range []struct {
		t    time.Time
		want bool
	}{
		{at(20, 21, 59), false}, // Friday before
		{at(20, 22, 0), true},   // Friday start
		{at(20, 23, 59), true},
		{at(21, 0, 0), true},    // Saturday morning: Friday's window
		{at(21, 6, 59), true},   // until 07:00
		{at(21, 7, 0), false},   // end is exclusive
		{at(21, 22, 30), false}, // Saturday night: no window
		{at(20, 3, 0), false},   // Friday morning belongs to Thursday
		{at(20, 22, 0).UTC(), true},
	} {
		if got := InOfflineWindow(ws, tc.t, loc); got != tc.want {
			t.Errorf("%v: %v, want %v", tc.t, got, tc.want)
		}
	}
	// Same-day window and a window starting on Sunday ending Monday.
	ws = []devices.OfflineWindow{{Days: []int{1}, From: "08:00", To: "09:00"}, {Days: []int{7}, From: "23:00", To: "01:00"}}
	if !InOfflineWindow(ws, at(23, 8, 30), loc) || InOfflineWindow(ws, at(23, 9, 0), loc) || !InOfflineWindow(ws, at(23, 0, 30), loc) {
		t.Error("monday windows")
	}

	// In the service: an unavailable capability in its window raises nothing.
	f := newFixture(t)
	f.svc.loc = loc
	c := f.capability("tv", devices.PluginCapability{Type: devices.CapMediaPlayer})
	win, _ := json.Marshal([]devices.OfflineWindow{{Days: []int{5}, From: "22:00", To: "07:00"}})
	if err := f.reg.UpdateCapability(context.Background(), c, devices.CapabilityPatch{OfflineWindows: win}); err != nil {
		t.Fatal(err)
	}
	f.report("tv", devices.AvailUnavailable, "", at(20, 21, 0))
	f.clock.set(at(21, 2, 0))
	if _, ok := find(f.check(), KindUnavailable, c); ok {
		t.Fatal("reported inside the window")
	}
	f.clock.set(at(21, 7, 30))
	if _, ok := find(f.check(), KindUnavailable, c); !ok {
		t.Fatal("not reported after the window")
	}
}

// noConfirm accepts every command and never reports a state, like the
// simulator in failure_mode no_confirm.
type noConfirm struct{}

func (noConfirm) Dispatch(context.Context, string, string, devices.Command) error { return nil }

// TestUnresponsiveFromNoConfirm: commands the device never confirms make
// it unresponsive after the confirmation deadline, with the failure rate
// of the last 7 days (Abnahme 7.12).
func TestUnresponsiveFromNoConfirm(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	admin, err := f.ids.CreateUser(ctx, identity.NewUser{Username: "admin", IsAdmin: true})
	if err != nil {
		t.Fatal(err)
	}
	actor := policy.Actor{Kind: policy.ActorUser, UserID: admin.ID}
	var mu sync.Mutex
	var deadlines []func()
	f.reg.ConfigureCommands(devices.CommandConfig{Dispatcher: noConfirm{}, Audit: f.audit, PINs: f.ids, Now: f.clock.now,
		AfterFunc: func(_ time.Duration, fn func()) { mu.Lock(); deadlines = append(deadlines, fn); mu.Unlock() }})
	c := f.capability("sim-lamp.light", devices.PluginCapability{Type: devices.CapLight, ConfirmsState: true})
	f.report("sim-lamp.light", devices.AvailAvailable, `{"on":false}`, t0)

	runCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	subs := f.bus.Subscribers()
	go func() { f.svc.Run(runCtx); close(done) }()
	t.Cleanup(func() { stop(); <-done })
	// Run subscribes in its goroutine: the unconfirmed command below must not
	// be published before (with one CPU the goroutine may not have run yet).
	for wait := time.Now().Add(5 * time.Second); f.bus.Subscribers() == subs; time.Sleep(time.Millisecond) {
		if time.Now().After(wait) {
			t.Fatal("health service did not subscribe")
		}
	}

	// A confirmed command first (the device reports the new state).
	if _, err := f.reg.Execute(ctx, actor, c, devices.Command{Name: "turn_on"}, devices.ExecOptions{}); err != nil {
		t.Fatal(err)
	}
	f.report("sim-lamp.light", devices.AvailAvailable, `{"on":true}`, t0)
	// Then one that is never confirmed.
	if _, err := f.reg.Execute(ctx, actor, c, devices.Command{Name: "turn_off"}, devices.ExecOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, ok := find(f.check(), KindUnresponsive, c); ok {
		t.Fatal("unresponsive before the deadline")
	}
	f.clock.add(10 * time.Second)
	mu.Lock()
	fire := deadlines
	mu.Unlock()
	for _, fn := range fire {
		fn()
	}
	var p Problem
	deadline := time.Now().Add(5 * time.Second)
	for {
		var ok bool
		if p, ok = find(f.check(), KindUnresponsive, c); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no unresponsive problem")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if p.Severity != SeverityWarning || p.Detail["failure_rate"] != 0.5 || !p.Since.Equal(t0.Add(10*time.Second)) {
		t.Fatalf("%+v", p)
	}
	// After 24 h without a further miss the problem is gone.
	f.clock.add(24*time.Hour + time.Second)
	if _, ok := find(f.check(), KindUnresponsive, c); ok {
		t.Fatal("still unresponsive after 24 h")
	}
}

func TestBatteryThresholds(t *testing.T) {
	f := newFixture(t)
	c := f.capability("sim-temp.battery", devices.PluginCapability{Key: "battery", Type: devices.CapSensor, DisplayHint: "battery",
		Attributes: map[string]any{"unit": "%"}})
	for _, tc := range []struct {
		value    float64
		severity string
	}{{87, ""}, {20, ""}, {19.5, SeverityWarning}, {10, SeverityWarning}, {9, SeverityProblem}} {
		f.report("sim-temp.battery", devices.AvailAvailable, fmt.Sprintf(`{"value":%v}`, tc.value), f.clock.now())
		p, ok := find(f.check(), KindBatteryLow, c)
		if tc.severity == "" && ok || tc.severity != "" && (!ok || p.Severity != tc.severity || p.Detail["battery"] != tc.value) {
			t.Errorf("battery %v: %v %+v", tc.value, ok, p)
		}
	}
	// The device asking for a new battery is a warning at any level.
	f.report("sim-temp.battery", devices.AvailAvailable, `{"value":90,"replace":true}`, f.clock.now())
	if p, ok := find(f.check(), KindBatteryLow, c); !ok || p.Severity != SeverityWarning || p.Detail["replace"] != true {
		t.Errorf("replace: %v %+v", ok, p)
	}
	f.report("sim-temp.battery", devices.AvailAvailable, `{"value":9}`, f.clock.now()) // back to the last level
	// A temperature sensor's value is no battery level.
	f.capability("t", devices.PluginCapability{Key: "temperature", Type: devices.CapSensor, DisplayHint: "temperature"})
	f.report("t", devices.AvailAvailable, `{"value":5}`, f.clock.now())
	if ps := f.check(); len(ps) != 1 {
		t.Fatalf("%+v", ps)
	}
}

func TestSignalWeak(t *testing.T) {
	f := newFixture(t)
	c := f.capability("z", devices.PluginCapability{Type: devices.CapBinarySensor})
	f.report("z", devices.AvailAvailable, `{"on":false,"linkquality":40}`, t0)
	if _, ok := find(f.check(), KindSignalWeak, c); ok {
		t.Fatal("40 is not weak")
	}
	f.report("z", devices.AvailAvailable, `{"on":false,"linkquality":29}`, t0)
	if p, ok := find(f.check(), KindSignalWeak, c); !ok || p.Severity != SeverityWarning || p.Detail["linkquality"] != 29.0 {
		t.Fatalf("%v %+v", ok, p)
	}
}

// TestStaleOnChange: a value the plugin declares report_on_change is not
// stale while the same plugin reports other values of the device; ordinary
// values (a hung temperature next to a heartbeat) stay stale, a merged
// device with a hung plugin is judged per plugin, and a threshold of its
// own always applies.
func TestStaleOnChange(t *testing.T) {
	seen := func(at time.Time) *time.Time { return &at }
	old, fresh := t0, t0.Add(10*time.Hour)
	static := json.RawMessage(`{"report_on_change":true}`)
	mk := func(id, plugin string, at time.Time, attrs json.RawMessage) devices.CapHealth {
		return devices.CapHealth{CapabilityID: id, DeviceID: "d1", PluginID: plugin, Type: devices.CapSensor,
			Availability: devices.AvailAvailable, LastSeenAt: seen(at), Attributes: attrs}
	}
	run := func(caps []devices.CapHealth) map[string]Problem {
		res := checkDevices(deviceInput{caps: caps, now: fresh.Add(time.Minute), loc: time.UTC})
		m := map[string]Problem{}
		for _, p := range res.problems {
			m[p.CapabilityID] = p
		}
		return m
	}
	// static value + heartbeat of the same plugin: no problem; a hung temperature is stale.
	got := run([]devices.CapHealth{mk("os", "sm", old, static), mk("load", "sm", fresh, nil), mk("temp", "sm", old, nil)})
	if len(got) != 1 || got["temp"].Kind != KindStale {
		t.Fatalf("%+v", got)
	}
	if _, ok := got["temp"].Detail["device_last_seen_at"]; ok {
		t.Fatal("an ordinary value has no device fallback")
	}
	// merged device: the heartbeat of another plugin proves nothing.
	got = run([]devices.CapHealth{mk("os", "sm", old, static), mk("load", "other", fresh, nil)})
	if p, ok := got["os"]; !ok || p.Kind != KindStale {
		t.Fatalf("%+v", got)
	}
	// with a heartbeat only in the report: the detail carries both times.
	got = run([]devices.CapHealth{mk("os", "sm", old, static), mk("load", "sm", old, nil)})
	if p := got["os"]; p.Detail["device_last_seen_at"] == nil || p.Detail["last_seen_at"] == nil {
		t.Fatalf("%+v", got)
	}
	// an own threshold stays per capability.
	d := time.Hour
	c := mk("os", "sm", old, static)
	c.StaleAfter = &d
	got = run([]devices.CapHealth{c, mk("load", "sm", fresh, nil)})
	if _, ok := got["os"]; !ok {
		t.Fatalf("%+v", got)
	}
	// a security relevant type never uses the fallback.
	b := mk("smoke", "sm", old, static)
	b.Type = devices.CapBinarySensor
	if _, ok := run([]devices.CapHealth{b, mk("load", "sm", fresh, nil)})["smoke"]; ok {
		t.Fatal("binary sensors have no default threshold; nothing to test here")
	}
}

func TestStaleSensor(t *testing.T) {
	f := newFixture(t)
	s := f.capability("s", devices.PluginCapability{Type: devices.CapSensor})
	l := f.capability("l", devices.PluginCapability{Type: devices.CapLight})
	f.report("s", devices.AvailAvailable, `{"value":1}`, t0)
	f.report("l", devices.AvailAvailable, `{"on":true}`, t0)
	f.clock.set(t0.Add(6 * time.Hour))
	if ps := f.check(); len(ps) != 0 {
		t.Fatalf("%+v", ps)
	}
	f.clock.set(t0.Add(6*time.Hour + time.Second))
	ps := f.check()
	p, ok := find(ps, KindStale, s)
	if !ok || len(ps) != 1 || p.Severity != SeverityWarning || !p.Since.Equal(t0.Add(6*time.Hour)) {
		t.Fatalf("%+v", ps)
	}
	// A threshold per capability, also for types without a default.
	d := time.Hour
	if err := f.reg.UpdateCapability(context.Background(), l, devices.CapabilityPatch{StaleAfter: &d}); err != nil {
		t.Fatal(err)
	}
	if _, ok := find(f.check(), KindStale, l); !ok {
		t.Fatal("light with stale_after not reported")
	}
}

// TestCheckFast: the checks over 2000 capabilities finish quickly.
func TestCheckFast(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for d := range 200 {
		var caps []devices.PluginCapability
		for c := range 10 {
			caps = append(caps, devices.PluginCapability{ExternalID: fmt.Sprintf("d%d.c%d", d, c), Key: fmt.Sprintf("c%d", c),
				Name: "c", Type: devices.CapSensor})
		}
		if err := f.reg.UpsertFromPlugin(ctx, "sim", devices.PluginDevice{ExternalID: fmt.Sprintf("d%d", d), Name: "d",
			Capabilities: caps}); err != nil {
			t.Fatal(err)
		}
	}
	// One unavailable capability per device; states set in bulk (the
	// registry path is tested elsewhere).
	ts := store.FormatTime(t0)
	if _, err := f.db.Exec(`INSERT OR REPLACE INTO capability_state
		(capability_id, availability, reported, reported_at, last_seen_at, availability_since)
		SELECT capability_id, CASE WHEN external_capability_id LIKE '%.c0' THEN 'unavailable' ELSE 'available' END,
		'{"value":5}', ?, ?, ? FROM capability_sources WHERE plugin_id = 'sim'`, ts, ts, ts); err != nil {
		t.Fatal(err)
	}
	f.clock.set(t0.Add(time.Hour))
	start := time.Now()
	ps := f.check()
	el := time.Since(start)
	t.Logf("check of 2000 capabilities: %v", el)
	limit := 500 * time.Millisecond
	if raceBuild {
		limit *= 4 // ~11 ms without, ~400 ms with the race detector
	}
	if el > limit {
		t.Fatalf("check took %v", el)
	}
	if len(ps) != 200 {
		t.Fatalf("%d problems", len(ps))
	}
}

// TestGraceAfterOfflineWindow: when an offline window ends, an unavailable
// or silent capability gets its grace period from the end of the window,
// not from when it went offline.
func TestGraceAfterOfflineWindow(t *testing.T) {
	loc := time.FixedZone("CET", 3600)
	at := func(day, hh, mm int) time.Time { return time.Date(2026, 11, day, hh, mm, 0, 0, loc) }
	f := newFixture(t)
	f.svc.loc = loc
	win, _ := json.Marshal([]devices.OfflineWindow{{Days: []int{5}, From: "22:00", To: "07:00"}}) // Friday night
	tv := f.capability("tv", devices.PluginCapability{Type: devices.CapMediaPlayer})
	sensor := f.capability("s", devices.PluginCapability{Type: devices.CapSensor})
	for _, c := range []string{tv, sensor} {
		if err := f.reg.UpdateCapability(context.Background(), c, devices.CapabilityPatch{OfflineWindows: win}); err != nil {
			t.Fatal(err)
		}
	}
	f.report("tv", devices.AvailUnavailable, "", at(20, 22, 0))
	f.report("s", devices.AvailAvailable, `{"value":1}`, at(20, 22, 0)) // then silent
	for _, tc := range []struct {
		t    time.Time
		want []string
	}{
		{at(21, 7, 0), nil},
		{at(21, 7, 1), nil},
		{at(21, 7, 2), []string{KindUnavailable}},
		{at(21, 13, 0), []string{KindUnavailable}},
		{at(21, 13, 0).Add(time.Second), []string{KindUnavailable, KindStale}},
	} {
		f.clock.set(tc.t)
		ps := f.check()
		var got []string
		for _, p := range ps {
			got = append(got, p.Kind)
		}
		if fmt.Sprint(got) != fmt.Sprint(tc.want) {
			t.Fatalf("%v: %v, want %v", tc.t, got, tc.want)
		}
		if p, ok := find(ps, KindUnavailable, tv); ok && !p.Since.Equal(at(21, 7, 0)) {
			t.Fatalf("since %v", p.Since)
		}
		if p, ok := find(ps, KindStale, sensor); ok && !p.Since.Equal(at(21, 13, 0)) {
			t.Fatalf("stale since %v", p.Since)
		}
	}
}

// TestBatteryOnlyWhenAvailable: battery and signal are judged on available,
// not exempt capabilities only.
func TestBatteryOnlyWhenAvailable(t *testing.T) {
	f := newFixture(t)
	b := f.capability("b", devices.PluginCapability{Key: "battery", Type: devices.CapSensor, DisplayHint: "battery"})
	f.report("b", devices.AvailUnavailable, `{"value":5,"linkquality":3}`, t0)
	if _, ok := find(f.check(), KindBatteryLow, b); ok {
		t.Fatal("battery of an unavailable sensor")
	}
	f.report("b", devices.AvailAvailable, `{"value":5,"linkquality":3}`, t0)
	yes := true
	if err := f.reg.UpdateCapability(context.Background(), b, devices.CapabilityPatch{ExpectedOffline: &yes}); err != nil {
		t.Fatal(err)
	}
	if ps := f.check(); len(ps) != 0 {
		t.Fatalf("exempt capability: %+v", ps)
	}
}

func TestUnavailableProblemCarriesReason(t *testing.T) {
	f := newFixture(t)
	c := f.capability("lamp", devices.PluginCapability{Type: devices.CapLight})
	if err := f.reg.ApplyStateFromPlugin(context.Background(), "sim", "lamp", devices.AvailUnavailable, "no_response", nil, t0); err != nil {
		t.Fatal(err)
	}
	f.clock.set(t0.Add(2 * time.Minute))
	p, ok := find(f.check(), KindUnavailable, c)
	if !ok || p.Detail["reason"] != "no_response" {
		t.Fatalf("%v %+v", ok, p)
	}
}

// TestServiceMassOutage: the service raises a mass outage and publishes
// MassOutage once; non-administrators do not see it.
func TestServiceMassOutage(t *testing.T) {
	f := newFixture(t)
	f.plugins.set(plugins.PluginStatus{ID: "sim", Enabled: true, Status: plugins.StatusReady, UpdatedAt: t0.Add(-time.Hour)})
	ch, cancel := f.bus.Subscribe(64, events.KindHealth)
	defer cancel()
	for i := 0; i < 6; i++ {
		f.capability(fmt.Sprintf("d%d", i), devices.PluginCapability{Type: devices.CapLight})
	}
	for i := 0; i < 3; i++ {
		f.report(fmt.Sprintf("d%d", i), devices.AvailUnavailable, "", t0)
	}
	f.clock.set(t0.Add(time.Minute))
	p, ok := find(f.check(), KindMassOutage, "")
	if !ok || p.PluginID != "sim" || p.Detail["unavailable"] != 3 || p.Detail["total"] != 6 || p.IsDevice() {
		t.Fatalf("%v %+v", ok, p)
	}
	f.check() // no second event
	got := 0
	for done := false; !done; {
		select {
		case ev := <-ch:
			if m, ok := ev.Payload.(MassOutage); ok && m.PluginID == "sim" && m.Unavailable == 3 && m.Total == 6 {
				got++
			}
		case <-time.After(200 * time.Millisecond):
			done = true
		}
	}
	if got != 1 {
		t.Fatalf("MassOutage events: %d", got)
	}
	for _, p := range visibleProblems(f.svc.Snapshot(), Viewer{Visible: func(string) bool { return true }}) {
		if p.Kind == KindMassOutage {
			t.Fatal("non-admin sees mass outage")
		}
	}
}

// outageSetup reports 6 devices of plugin "sim", half of them unavailable
// since t0, and sets the clock to t0+1min.
func outageSetup(t *testing.T) *fixture {
	f := newFixture(t)
	for i := 0; i < 6; i++ {
		f.capability(fmt.Sprintf("d%d", i), devices.PluginCapability{Type: devices.CapLight})
	}
	for i := 0; i < 3; i++ {
		f.report(fmt.Sprintf("d%d", i), devices.AvailUnavailable, "", t0)
	}
	f.clock.set(t0.Add(time.Minute))
	return f
}

func TestMassOutageNotAfterCoreStart(t *testing.T) {
	f := outageSetup(t)
	// The core (and with it the plugin) just started: ready 30 s ago.
	f.plugins.set(plugins.PluginStatus{ID: "sim", Enabled: true, Status: plugins.StatusReady, UpdatedAt: t0.Add(30 * time.Second)})
	if p, ok := find(f.check(), KindMassOutage, ""); ok {
		t.Fatalf("mass outage right after start: %+v", p)
	}
}

func TestMassOutageNotForCrashedOrDisabledPlugin(t *testing.T) {
	for _, st := range []plugins.PluginStatus{
		{ID: "sim", Enabled: true, Status: plugins.StatusBackoff, UpdatedAt: t0.Add(-time.Hour)},
		{ID: "sim", Enabled: true, Status: plugins.StatusStarting, UpdatedAt: t0.Add(-time.Hour)},
		{ID: "sim", Enabled: false, Status: plugins.StatusDisabled, UpdatedAt: t0.Add(-time.Hour)},
	} {
		t.Run(st.Status, func(t *testing.T) {
			f := outageSetup(t)
			// Open while ready, then the plugin crashes / is disabled: the
			// outage is dropped (plugin_down etc. report the plugin).
			f.plugins.set(plugins.PluginStatus{ID: "sim", Enabled: true, Status: plugins.StatusReady, UpdatedAt: t0.Add(-time.Hour)})
			if _, ok := find(f.check(), KindMassOutage, ""); !ok {
				t.Fatal("real outage while ready did not open")
			}
			f.plugins.set(st)
			if p, ok := find(f.check(), KindMassOutage, ""); ok {
				t.Fatalf("mass outage for %s plugin: %+v", st.Status, p)
			}
		})
	}
}

func TestMassOutageWithoutPluginInfo(t *testing.T) {
	f := outageSetup(t)
	f.plugins.set() // plugin unknown to the host (e.g. removed): not eligible
	if p, ok := find(f.check(), KindMassOutage, ""); ok {
		t.Fatalf("%+v", p)
	}
}

func TestSmokeDetectorFault(t *testing.T) {
	f := newFixture(t)
	c := f.capability("smoke", devices.PluginCapability{Key: "smoke", Type: devices.CapBinarySensor, DisplayHint: "smoke"})
	f.report("smoke", devices.AvailAvailable, `{"on":false,"fault":false,"end_of_service":false}`, f.clock.now())
	if _, ok := find(f.check(), KindDeviceFault, c); ok {
		t.Fatal("fault without one")
	}
	f.report("smoke", devices.AvailAvailable, `{"on":false,"fault":false,"end_of_service":true}`, f.clock.now())
	if p, ok := find(f.check(), KindDeviceFault, c); !ok || p.Severity != SeverityProblem || p.Detail["end_of_service"] != true {
		t.Errorf("end of service: %v %+v", ok, p)
	}
	// Other binary sensors' fields mean nothing here.
	d := f.capability("door", devices.PluginCapability{Key: "door", Type: devices.CapBinarySensor, DisplayHint: "door"})
	f.report("door", devices.AvailAvailable, `{"on":false,"fault":true}`, f.clock.now())
	if _, ok := find(f.check(), KindDeviceFault, d); ok {
		t.Error("door with fault field")
	}
}

func TestWeakRSSI(t *testing.T) {
	f := newFixture(t)
	c := f.capability("rssi", devices.PluginCapability{Key: "0_rssi", Type: devices.CapSensor, Attributes: map[string]any{"unit": "dBm"}})
	f.report("rssi", devices.AvailAvailable, `{"value":-65}`, f.clock.now())
	if _, ok := find(f.check(), KindSignalWeak, c); ok {
		t.Fatal("-65 dBm is no weak signal")
	}
	f.report("rssi", devices.AvailAvailable, `{"value":-85}`, f.clock.now())
	if p, ok := find(f.check(), KindSignalWeak, c); !ok || p.Detail["rssi"] != -85.0 {
		t.Errorf("weak: %v %+v", ok, p)
	}
}
