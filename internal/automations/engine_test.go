package automations

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"smarthome/internal/audit"
	"smarthome/internal/devices"
	"smarthome/internal/events"
	"smarthome/internal/health"
	"smarthome/internal/helpers"
	"smarthome/internal/identity"
	"smarthome/internal/policy"
	"smarthome/internal/settings"
	"smarthome/internal/store"
)

func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	os.Exit(m.Run())
}

// engineClock is a manual Clock; due timers fire during Advance.
type engineClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*engineTimer
}

type engineTimer struct {
	c       *engineClock
	at      time.Time
	f       func()
	stopped bool
}

func (c *engineClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *engineClock) AfterFunc(d time.Duration, f func()) Timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &engineTimer{c: c, at: c.now.Add(d), f: f}
	c.timers = append(c.timers, t)
	return t
}

func (t *engineTimer) Stop() bool {
	t.c.mu.Lock()
	defer t.c.mu.Unlock()
	was := !t.stopped
	t.stopped = true
	return was
}

func (c *engineClock) pending() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, t := range c.timers {
		if !t.stopped {
			n++
		}
	}
	return n
}

// Advance moves time forward, firing due timers in order.
func (c *engineClock) Advance(d time.Duration) {
	c.mu.Lock()
	target := c.now.Add(d)
	c.mu.Unlock()
	for {
		c.mu.Lock()
		var next *engineTimer
		for _, t := range c.timers {
			if !t.stopped && !t.at.After(target) && (next == nil || t.at.Before(next.at)) {
				next = t
			}
		}
		if next == nil {
			c.now = target
			c.mu.Unlock()
			return
		}
		next.stopped = true
		c.now = next.at
		c.mu.Unlock()
		next.f()
	}
}

// simDispatcher is the plugin "sim": it records commands and reports the
// resulting state back at once, like a device confirming.
type simDispatcher struct {
	mu    sync.Mutex
	reg   *devices.Registry
	clock *engineClock
	calls []string // "ext:command"
	sent  []string // "ext:command" with the arguments, e.g. "k1:set_brightness map[value:75]"
	// hang, if set, makes Dispatch signal entered and block until ctx ends.
	hang    bool
	entered chan struct{}
}

func (d *simDispatcher) Dispatch(ctx context.Context, pluginID, ext string, cmd devices.Command) error {
	d.mu.Lock()
	d.calls = append(d.calls, ext+":"+cmd.Name)
	d.sent = append(d.sent, ext+":"+cmd.Name+" "+fmt.Sprint(cmd.Args))
	hang, entered := d.hang, d.entered
	d.mu.Unlock()
	if hang {
		close(entered)
		<-ctx.Done()
		return ctx.Err()
	}
	var rep string
	switch cmd.Name {
	case "turn_on", "turn_off":
		rep = fmt.Sprintf(`{"on":%v}`, cmd.Name == "turn_on")
	case "lock", "unlock":
		rep = fmt.Sprintf(`{"locked":%v}`, cmd.Name == "lock")
	default:
		return nil
	}
	return d.reg.ApplyStateFromPlugin(ctx, pluginID, ext, devices.AvailAvailable, "", json.RawMessage(rep), d.clock.Now())
}

// takenWithArgs is taken with the arguments of each command.
func (d *simDispatcher) takenWithArgs() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := d.sent
	d.sent, d.calls = nil, nil
	return out
}

func (d *simDispatcher) taken() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := d.calls
	d.calls = nil
	return out
}

type fakeNotifier struct {
	mu     sync.Mutex
	sent   []Notification
	onSend func()
}

func (n *fakeNotifier) Send(_ context.Context, msg Notification, _ string) error {
	n.mu.Lock()
	n.sent = append(n.sent, msg)
	hook := n.onSend
	n.mu.Unlock()
	if hook != nil {
		hook()
	}
	return nil
}

func (n *fakeNotifier) count() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.sent)
}

type engineFixture struct {
	db     *store.DB
	bus    *events.Bus
	ident  *identity.Service
	pst    *policy.Store
	reg    *devices.Registry
	help   *helpers.Service
	svc    *Service
	eng    *Engine
	clock  *engineClock
	sim    *simDispatcher
	notes  *fakeNotifier
	mqtt   *fakeMQTT
	audit  *audit.Log
	owner  policy.Actor
	caps   map[string]string // ext -> capability ID
	marker int

	mu       sync.Mutex
	barriers map[int]chan struct{}
	block    chan struct{} // blocks the engine's event loop while set
	// afterDeliver, if set, runs in the engine loop after delivery.
	afterDeliver func(events.Event)
}

type barrier struct{ n int }

func newEngineFixture(t *testing.T) *engineFixture {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "e.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	bus := events.New()
	ident := identity.NewService(db, bus)
	pst := policy.NewStore(db, bus)
	pe := policy.NewEngine(pst, policy.NewIdentityLookup(ident), nil)
	done := make(chan struct{})
	go func() { pe.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	reg := devices.NewRegistry(db, bus, pe, pst)
	st := settings.New(db)
	devices.RegisterSettings(st)
	clock := &engineClock{now: time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)}
	f := &engineFixture{db: db, bus: bus, ident: ident, pst: pst, reg: reg, clock: clock,
		sim: &simDispatcher{reg: reg, clock: clock}, notes: &fakeNotifier{}, mqtt: &fakeMQTT{}, audit: audit.New(db),
		caps: map[string]string{}, barriers: map[int]chan struct{}{}}
	f.help = helpers.New(db, reg, bus)
	reg.ConfigureCommands(devices.CommandConfig{
		Dispatcher: helpers.NewDispatcher(f.help, f.sim),
		Audit:      f.audit,
		PINs:       ident,
		Settings:   st,
		Now:        clock.Now,
		AfterFunc:  func(time.Duration, func()) {},
	})
	if err := f.help.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.help.Close)
	f.svc = New(db, NewRegistryRefs(reg, f.help, ident, nil, nil))
	// Manual commands go to the current engine (startEngine replaces it).
	reg.OnManualCommand(func(ctx context.Context, c devices.ManualCommand) {
		f.mu.Lock()
		eng := f.eng
		f.mu.Unlock()
		if eng != nil {
			eng.RecordManualCommand(ctx, c)
		}
	})
	err = reg.UpsertFromPlugin(ctx, "sim", devices.PluginDevice{ExternalID: "dev", Name: "Flur", Capabilities: []devices.PluginCapability{
		{ExternalID: "lamp", Key: "lamp", Name: "Lampe", Type: devices.CapLight},
		{ExternalID: "fan", Key: "fan", Name: "Lüfter", Type: devices.CapSwitch},
		{ExternalID: "sensor", Key: "sensor", Name: "Fenster", Type: devices.CapBinarySensor},
		{ExternalID: "button", Key: "button", Name: "Taster", Type: devices.CapEvent},
		{ExternalID: "lock", Key: "lock", Name: "Schloss", Type: devices.CapLock},
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, ext := range []string{"lamp", "fan", "sensor", "button", "lock"} {
		id, err := reg.CapabilityBySource(ctx, "sim", ext)
		if err != nil {
			t.Fatal(err)
		}
		f.caps[ext] = id
	}
	f.report(t, "lamp", `{"on":false}`)
	f.report(t, "fan", `{"on":false}`)
	f.report(t, "sensor", `{"on":true}`)
	f.report(t, "lock", `{"locked":false}`)
	f.report(t, "button", `{"event":"single","seq":0}`)
	f.owner = f.adminUser(t, "owner")
	f.grant(t, f.owner, policy.TargetAll, "", policy.LevelControl)
	f.startEngine(t)
	return f
}

// startEngine creates and starts a new engine on the fixture (closed at
// the end of the test).
func (f *engineFixture) startEngine(t *testing.T) {
	t.Helper()
	eng := NewEngine(EngineDeps{Store: f.svc, Devices: f.reg, Bus: f.bus, Helpers: f.help,
		Users: policy.NewIdentityLookup(f.ident), Notifier: f.notes, Clock: f.clock, Location: time.UTC, Audit: f.audit, MQTT: f.mqtt, TopicGuard: f.svc})
	f.mu.Lock()
	f.eng = eng
	f.mu.Unlock()
	f.eng.onEvent = func(ev events.Event) {
		f.mu.Lock()
		blk := f.block
		f.mu.Unlock()
		if blk != nil {
			<-blk
		}
		if b, ok := ev.Payload.(barrier); ok {
			f.mu.Lock()
			ch := f.barriers[b.n]
			f.mu.Unlock()
			close(ch)
		}
	}
	f.eng.afterDeliver = func(ev events.Event) {
		f.mu.Lock()
		h := f.afterDeliver
		f.mu.Unlock()
		if h != nil {
			h(ev)
		}
	}
	if err := f.eng.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.eng.Close)
}

func (f *engineFixture) user(t *testing.T, name string) policy.Actor {
	return f.newUser(t, name, false)
}

// adminUser is a user the health triggers of platform problems are allowed for.
func (f *engineFixture) adminUser(t *testing.T, name string) policy.Actor {
	return f.newUser(t, name, true)
}

func (f *engineFixture) newUser(t *testing.T, name string, admin bool) policy.Actor {
	t.Helper()
	u, err := f.ident.CreateUser(context.Background(), identity.NewUser{Username: name, DisplayName: name, Kind: identity.KindPerson, IsAdmin: admin})
	if err != nil {
		t.Fatal(err)
	}
	return policy.Actor{Kind: policy.ActorUser, UserID: u.ID}
}

func (f *engineFixture) grant(t *testing.T, a policy.Actor, kind policy.TargetKind, id string, lv policy.Level) policy.Grant {
	t.Helper()
	g, err := f.pst.Create(context.Background(), policy.Grant{UserID: a.UserID, Target: kind, TargetID: id, Level: lv})
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// report sets a sim capability's state and waits until the engine has
// seen it.
func (f *engineFixture) report(t *testing.T, ext, reported string) {
	t.Helper()
	f.reportAvail(t, ext, devices.AvailAvailable, reported)
}

func (f *engineFixture) reportAvail(t *testing.T, ext string, avail devices.Availability, reported string) {
	t.Helper()
	var rep json.RawMessage
	if reported != "" {
		rep = json.RawMessage(reported)
	}
	if err := f.reg.ApplyStateFromPlugin(context.Background(), "sim", ext, avail, "", rep, f.clock.Now()); err != nil {
		t.Fatal(err)
	}
	f.settle(t)
}

var seq int64 = 100

func (f *engineFixture) press(t *testing.T, event string) {
	t.Helper()
	seq++
	f.report(t, "button", fmt.Sprintf(`{"event":%q,"seq":%d}`, event, seq))
}

// settle waits until the engine processed every event published so far.
func (f *engineFixture) settle(t *testing.T) {
	t.Helper()
	if f.eng == nil {
		return
	}
	f.mu.Lock()
	f.marker++
	n := f.marker
	ch := make(chan struct{})
	f.barriers[n] = ch
	f.mu.Unlock()
	f.bus.Publish(events.Event{Kind: events.KindHealth, Payload: barrier{n}})
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("engine did not process events")
	}
}

// waitFor polls cond for up to 5 s.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func (f *engineFixture) traces(t *testing.T, id string) []Trace {
	t.Helper()
	list, _, err := f.svc.Traces(context.Background(), id, MaxTraceLimit, "")
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// waitTraces waits until the rule has n traces and returns them oldest first.
func (f *engineFixture) waitTraces(t *testing.T, id string, n int) []Trace {
	t.Helper()
	var list []Trace
	waitFor(t, fmt.Sprintf("%d traces", n), func() bool { list = f.traces(t, id); return len(list) >= n })
	if len(list) != n {
		t.Fatalf("%d traces, want %d: %+v", len(list), n, list)
	}
	for i, j := 0, len(list)-1; i < j; i, j = i+1, j-1 {
		list[i], list[j] = list[j], list[i]
	}
	return list
}

// waitTimers waits until n timers are armed (a run waits in delay/wait).
func (f *engineFixture) waitTimers(t *testing.T, n int) {
	t.Helper()
	waitFor(t, fmt.Sprintf("%d armed timers", n), func() bool { return f.clock.pending() == n })
}

// rule stores an enabled event rule and loads it into the engine.
func (f *engineFixture) rule(t *testing.T, mode string, allowSecurity bool, triggers, conditions, actions string) Automation {
	t.Helper()
	def := strings.NewReplacer("$lamp", f.caps["lamp"], "$fan", f.caps["fan"], "$sensor", f.caps["sensor"],
		"$button", f.caps["button"], "$lock", f.caps["lock"]).Replace(eventDef(triggers, conditions, actions))
	a, err := f.svc.Create(context.Background(), NewRule{Name: "Regel", Kind: KindEvent, Enabled: true, OwnerUserID: f.owner.UserID,
		RunMode: mode, AllowSecurity: allowSecurity, Definition: json.RawMessage(def)})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.eng.Reload(context.Background(), a.ID); err != nil {
		t.Fatal(err)
	}
	return a
}

func steps(t *testing.T, tr Trace) []Step {
	t.Helper()
	var s []Step
	if err := json.Unmarshal(tr.Steps, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func stepAt(t *testing.T, tr Trace, path string) Step {
	t.Helper()
	for _, s := range steps(t, tr) {
		if s.Path == path {
			return s
		}
	}
	t.Fatalf("no step %s in %s", path, tr.Steps)
	return Step{}
}

func wantCalls(t *testing.T, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("commands %v, want %v", got, want)
	}
}

const (
	pressTrigger = `{"type":"event","capability_id":"$button","events":["press"]}`
	fanOn        = `{"type":"command","capability_id":"$fan","name":"turn_on"}`
)

func TestStateTriggerFromTo(t *testing.T) {
	f := newEngineFixture(t)
	a := f.rule(t, RunQueued, false, `{"type":"state","capability_id":"$lamp","from":"off","to":"on"}`, ``, fanOn)
	f.report(t, "lamp", `{"on":true}`)
	tr := f.waitTraces(t, a.ID, 1)
	if tr[0].Result != ResultOK {
		t.Fatalf("result %s %s", tr[0].Result, tr[0].Error)
	}
	var trig TriggerInfo
	if err := json.Unmarshal(tr[0].Trigger, &trig); err != nil || trig.From != "off" || trig.To != "on" || trig.CapabilityID != f.caps["lamp"] {
		t.Fatalf("trigger %s %v", tr[0].Trigger, err)
	}
	wantCalls(t, f.sim.taken(), "fan:turn_on")

	f.report(t, "lamp", `{"on":false}`) // to does not match
	// unavailable → available "on" is not a state change (restart protection).
	f.reportAvail(t, "lamp", devices.AvailUnavailable, "")
	f.report(t, "lamp", `{"on":true}`)
	f.reportAvail(t, "lamp", devices.AvailUnknown, "")
	f.report(t, "lamp", `{"on":false}`)
	f.report(t, "lamp", `{"on":true}`) // a real change again
	f.waitTraces(t, a.ID, 2)

	// key + op: fires when brightness crosses 50, not while it stays above.
	b := f.rule(t, RunQueued, false, `{"type":"state","capability_id":"$lamp","key":"brightness","op":"gt","value":50}`, ``, fanOn)
	f.report(t, "lamp", `{"on":true,"brightness":30}`)
	f.report(t, "lamp", `{"on":true,"brightness":60}`)
	f.report(t, "lamp", `{"on":true,"brightness":70}`)
	f.waitTraces(t, b.ID, 1)
	f.report(t, "lamp", `{"on":true,"brightness":40}`)
	f.report(t, "lamp", `{"on":true,"brightness":55}`)
	f.waitTraces(t, b.ID, 2)
}

func TestStateTriggerFor(t *testing.T) {
	f := newEngineFixture(t)
	a := f.rule(t, RunQueued, false, `{"type":"state","capability_id":"$lamp","to":"on","for_seconds":60}`, ``, fanOn)
	f.report(t, "lamp", `{"on":true}`)
	f.clock.Advance(30 * time.Second)
	f.report(t, "lamp", `{"on":false}`) // contrary change cancels
	if n := f.clock.pending(); n != 0 {
		t.Fatalf("%d timers after contrary change", n)
	}
	f.clock.Advance(60 * time.Second)
	f.settle(t)
	if n := len(f.traces(t, a.ID)); n != 0 {
		t.Fatalf("%d runs although the state did not hold", n)
	}
	f.report(t, "lamp", `{"on":true}`)
	f.report(t, "lamp", `{"on":true,"brightness":10}`) // same value: still holds
	f.clock.Advance(59 * time.Second)
	if n := len(f.traces(t, a.ID)); n != 0 {
		t.Fatalf("fired early")
	}
	f.clock.Advance(time.Second)
	tr := f.waitTraces(t, a.ID, 1)
	if tr[0].Result != ResultOK {
		t.Fatalf("result %s %s", tr[0].Result, tr[0].Error)
	}
	wantCalls(t, f.sim.taken(), "fan:turn_on")
}

func TestEventTriggerDoublePress(t *testing.T) {
	f := newEngineFixture(t)
	a := f.rule(t, RunQueued, false, `{"type":"event","capability_id":"$button","events":["double"]}`, ``, fanOn)
	f.press(t, "single")
	f.press(t, "double")
	f.report(t, "button", fmt.Sprintf(`{"event":"double","seq":%d}`, seq)) // same seq: no new event
	f.press(t, "double")
	tr := f.waitTraces(t, a.ID, 2)
	var trig TriggerInfo
	if err := json.Unmarshal(tr[0].Trigger, &trig); err != nil || trig.Type != "event" || trig.Event != "double" || trig.Seq == 0 {
		t.Fatalf("trigger %s", tr[0].Trigger)
	}
	if got := f.sim.taken(); len(got) != 2 {
		t.Fatalf("commands %v", got)
	}
}

func TestConditionUndeterminedOnUnavailable(t *testing.T) {
	f := newEngineFixture(t)
	a := f.rule(t, RunQueued, false, pressTrigger, `{"type":"state","capability_id":"$sensor","to":"on"}`, fanOn)
	f.reportAvail(t, "sensor", devices.AvailUnavailable, "")
	f.press(t, "press")
	tr := f.waitTraces(t, a.ID, 1)
	if tr[0].Result != ResultUndetermined || !strings.Contains(tr[0].Error, ReasonUnavailable) || !strings.Contains(tr[0].Error, f.caps["sensor"]) {
		t.Fatalf("trace %s %q", tr[0].Result, tr[0].Error)
	}
	if s := stepAt(t, tr[0], "conditions[0]"); s.Result != CondUndetermined || s.Reason != ReasonUnavailable {
		t.Fatalf("step %+v", s)
	}
	wantCalls(t, f.sim.taken())
	// A state never reported (unknown) is undetermined too, also inside or.
	f.reportAvail(t, "sensor", devices.AvailUnknown, "")
	f.press(t, "press")
	tr = f.waitTraces(t, a.ID, 2)
	if tr[1].Result != ResultUndetermined || !strings.Contains(tr[1].Error, ReasonUnknown) {
		t.Fatalf("trace %s %q", tr[1].Result, tr[1].Error)
	}
	// Available again: the condition decides.
	f.report(t, "sensor", `{"on":false}`)
	f.press(t, "press")
	tr = f.waitTraces(t, a.ID, 3)
	if tr[2].Result != ResultConditionFalse {
		t.Fatalf("trace %s", tr[2].Result)
	}
	if s := stepAt(t, tr[2], "conditions[0]"); s.Value != "off" {
		t.Fatalf("step %+v", s)
	}
}

func TestOnUndeterminedOverride(t *testing.T) {
	f := newEngineFixture(t)
	yes := f.rule(t, RunQueued, false, pressTrigger, `{"type":"state","capability_id":"$sensor","to":"on","on_undetermined":true}`, fanOn)
	no := f.rule(t, RunQueued, false, pressTrigger, `{"type":"state","capability_id":"$sensor","to":"on","on_undetermined":false}`, fanOn)
	// Kleene logic: or(undetermined, true) is true without override.
	or := f.rule(t, RunQueued, false, pressTrigger,
		`{"type":"or","items":[{"type":"state","capability_id":"$sensor","to":"on"},{"type":"state","capability_id":"$lamp","to":"off"}]}`, `{"type":"stop"}`)
	f.reportAvail(t, "sensor", devices.AvailUnavailable, "")
	f.press(t, "press")
	ty := f.waitTraces(t, yes.ID, 1)
	tn := f.waitTraces(t, no.ID, 1)
	to := f.waitTraces(t, or.ID, 1)
	if ty[0].Result != ResultOK {
		t.Fatalf("on_undetermined true: %s %s", ty[0].Result, ty[0].Error)
	}
	if s := stepAt(t, ty[0], "conditions[0]"); s.Result != CondTrue || !strings.Contains(s.Reason, "on_undetermined") {
		t.Fatalf("step %+v", s)
	}
	if tn[0].Result != ResultConditionFalse {
		t.Fatalf("on_undetermined false: %s", tn[0].Result)
	}
	if to[0].Result != ResultOK {
		t.Fatalf("or: %s %s", to[0].Result, to[0].Error)
	}
	if got := f.sim.taken(); len(got) != 1 {
		t.Fatalf("commands %v", got)
	}
}

// Review Focus 2: an owner who lost the right, was disabled or deleted gets
// the actions refused, visibly in the trace; nothing is sent.
func TestOwnerWithoutRightRefused(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	anna := f.user(t, "anna")
	// anna sees the button but may not control the fan.
	g := f.grant(t, anna, policy.TargetCapability, f.caps["button"], policy.LevelView)
	a := f.rule(t, RunQueued, false, pressTrigger, ``, fanOn)
	owner := anna.UserID
	if _, err := f.svc.Update(ctx, a.ID, a.Revision, Patch{OwnerUserID: &owner}); err != nil {
		t.Fatal(err)
	}
	if err := f.eng.Reload(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	f.press(t, "press")
	tr := f.waitTraces(t, a.ID, 1)
	if tr[0].Result != ResultRefused || !strings.Contains(tr[0].Error, ReasonNoRight) {
		t.Fatalf("no control right: %s %q", tr[0].Result, tr[0].Error)
	}
	if s := stepAt(t, tr[0], "actions[0]"); s.Result != StepRefused || s.Reason != ReasonNoRight || s.CapabilityID != f.caps["fan"] {
		t.Fatalf("step %+v", s)
	}
	wantCalls(t, f.sim.taken())

	// Without view on the trigger the run is refused before anything.
	if err := f.pst.Delete(ctx, g.ID); err != nil {
		t.Fatal(err)
	}
	f.press(t, "press")
	tr = f.waitTraces(t, a.ID, 2)
	if tr[1].Result != ResultRefused || stepAt(t, tr[1], "trigger").Reason != ReasonNoRight {
		t.Fatalf("no view on trigger: %s %s", tr[1].Result, tr[1].Steps)
	}

	// Disabled owner.
	f.grant(t, anna, policy.TargetAll, "", policy.LevelControl)
	u, err := f.ident.GetUser(ctx, anna.UserID)
	if err != nil {
		t.Fatal(err)
	}
	u.Disabled = true
	if err := f.ident.UpdateUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	f.press(t, "press")
	tr = f.waitTraces(t, a.ID, 3)
	if tr[2].Result != ResultRefused || tr[2].Error != ReasonOwnerDisabled {
		t.Fatalf("disabled owner: %s %q", tr[2].Result, tr[2].Error)
	}

	// Deleted owner.
	if err := f.ident.DeleteUser(ctx, anna.UserID); err != nil {
		t.Fatal(err)
	}
	f.press(t, "press")
	tr = f.waitTraces(t, a.ID, 4)
	if tr[3].Result != ResultRefused || tr[3].Error != ReasonOwnerMissing {
		t.Fatalf("deleted owner: %s %q", tr[3].Result, tr[3].Error)
	}
	wantCalls(t, f.sim.taken())
}

func TestSecurityCapRequiresAllowSecurity(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	plain := f.rule(t, RunQueued, false, pressTrigger, ``, `{"type":"command","capability_id":"$lamp","name":"turn_on"}`)
	allowed := f.rule(t, RunQueued, true, pressTrigger, ``,
		`{"type":"command","capability_id":"$lock","name":"lock"},{"type":"command","capability_id":"$lamp","name":"turn_off"}`)
	// The lamp becomes security relevant after the rules were saved.
	yes := true
	if err := f.reg.UpdateCapability(ctx, f.caps["lamp"], devices.CapabilityPatch{SecurityRelevant: &yes}); err != nil {
		t.Fatal(err)
	}
	f.press(t, "press")
	tp := f.waitTraces(t, plain.ID, 1)
	ta := f.waitTraces(t, allowed.ID, 1)
	if s := stepAt(t, tp[0], "actions[0]"); tp[0].Result != ResultRefused || s.Reason != ReasonSecurity {
		t.Fatalf("plain rule: %s %+v", tp[0].Result, s)
	}
	if ta[0].Result != ResultOK {
		t.Fatalf("allowed rule: %s %s", ta[0].Result, ta[0].Error)
	}
	got := f.sim.taken()
	if strings.Join(got, ",") != "lock:lock,lamp:turn_off" {
		t.Fatalf("commands %v", got)
	}
	// PIN protected: never, not even with allow_security.
	if err := f.reg.UpdateCapability(ctx, f.caps["lock"], devices.CapabilityPatch{RequirePIN: &yes}); err != nil {
		t.Fatal(err)
	}
	f.press(t, "press")
	ta = f.waitTraces(t, allowed.ID, 2)
	if s := stepAt(t, ta[1], "actions[0]"); ta[1].Result != ResultRefused || s.Reason != ReasonPIN {
		t.Fatalf("pin: %s %+v", ta[1].Result, s)
	}
	for _, c := range f.sim.taken() {
		if strings.HasPrefix(c, "lock:") {
			t.Fatalf("PIN-protected lock commanded: %v", c)
		}
	}
	// The audit names the automation as actor.
	es, _, err := f.audit.List(ctx, audit.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range es {
		if e.Action == audit.ActionCommand && e.TargetID == f.caps["lock"] && e.Result == devices.ResultOK {
			found = strings.HasPrefix(e.ActorName, "Automation Regel (für ") && e.ActorID == f.owner.UserID
		}
	}
	if !found {
		t.Fatal("no audit entry with the automation actor")
	}
}

// Review Focus 3: a burst during a run is queued, nothing is lost; events
// arriving before a wait starts are buffered for it.
func TestQueuedKeepsEventsDuringWait(t *testing.T) {
	f := newEngineFixture(t)
	a := f.rule(t, RunQueued, false, pressTrigger, ``, fanOn+`,{"type":"delay","seconds":10}`)
	for range 4 {
		f.press(t, "press")
	}
	for i := 1; i <= 4; i++ {
		f.waitTimers(t, 1)
		f.clock.Advance(10 * time.Second)
		f.waitTraces(t, a.ID, i)
	}
	for _, tr := range f.traces(t, a.ID) {
		if tr.Result != ResultOK {
			t.Fatalf("result %s %s", tr.Result, tr.Error)
		}
	}
	if got := f.sim.taken(); len(got) != 4 {
		t.Fatalf("commands %v", got)
	}
	if f.eng.DroppedRuns(a.ID) != 0 {
		t.Fatal("runs dropped")
	}

	// The release arrives while the run is still in its delay; the wait
	// that follows finds it.
	b := f.rule(t, RunQueued, false, `{"type":"event","capability_id":"$button","events":["hold"]}`, ``,
		`{"type":"delay","seconds":5},{"type":"wait","until":{"type":"event","capability_id":"$button","events":["release"]},"timeout_seconds":60},`+fanOn)
	f.press(t, "hold")
	f.waitTimers(t, 1)
	f.press(t, "release")
	f.clock.Advance(5 * time.Second)
	tr := f.waitTraces(t, b.ID, 1)
	if s := stepAt(t, tr[0], "actions[1]"); s.Result != StepSatisfied {
		t.Fatalf("wait %+v", s)
	}
	wantCalls(t, f.sim.taken(), "fan:turn_on")

	// A waiting condition is re-checked on changes of its capability.
	c := f.rule(t, RunQueued, false, `{"type":"event","capability_id":"$button","events":["long"]}`, ``,
		`{"type":"wait","until":{"type":"state","capability_id":"$sensor","to":"off"},"timeout_seconds":60},`+fanOn)
	f.press(t, "long")
	f.waitTimers(t, 1)
	f.report(t, "sensor", `{"on":false}`)
	tr = f.waitTraces(t, c.ID, 1)
	if s := stepAt(t, tr[0], "actions[0]"); s.Result != StepSatisfied {
		t.Fatalf("condition wait %+v", s)
	}
}

// Review Focus 3: in single mode a burst during a run is dropped visibly.
func TestSingleDropsVisibly(t *testing.T) {
	f := newEngineFixture(t)
	a := f.rule(t, RunSingle, false, pressTrigger, ``, fanOn+`,{"type":"delay","seconds":10}`)
	f.press(t, "press")
	f.waitTimers(t, 1)
	for range 3 {
		f.press(t, "press")
	}
	f.settle(t)
	// The drops are written as one trace when the run ends, not on the
	// event loop.
	if n := len(f.traces(t, a.ID)); n != 0 {
		t.Fatalf("%d traces while running", n)
	}
	if d := f.eng.DroppedRuns(a.ID); d != 3 {
		t.Fatalf("dropped %d", d)
	}
	if s := f.eng.Stats(); s.RunsDropped != 3 || s.RunsStarted != 1 {
		t.Fatalf("stats %+v", s)
	}
	f.clock.Advance(10 * time.Second)
	tr := byResult(f.waitTraces(t, a.ID, 2))
	if tr[ResultOK] == nil {
		t.Fatalf("no ok run: %+v", tr)
	}
	d := tr[ResultDropped]
	if d == nil || d.Error != ReasonAlreadyRunning || stepAt(t, *d, "run").Value != float64(3) {
		t.Fatalf("drop trace %+v", d)
	}
	if got := f.sim.taken(); len(got) != 1 {
		t.Fatalf("commands %v", got)
	}

	// queued drops beyond its limit.
	ctx := context.Background()
	limit := 1
	q := f.rule(t, RunQueued, false, pressTrigger, ``, `{"type":"delay","seconds":10}`)
	if _, err := f.svc.Update(ctx, q.ID, q.Revision, Patch{QueueLimit: &limit}); err != nil {
		t.Fatal(err)
	}
	if err := f.eng.Reload(ctx, q.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Delete(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.eng.Reload(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	f.press(t, "press") // runs
	f.waitTimers(t, 1)
	f.press(t, "press") // queued
	f.press(t, "press") // dropped
	f.clock.Advance(10 * time.Second)
	tq := byResult(f.waitTraces(t, q.ID, 2))
	if d := tq[ResultDropped]; d == nil || d.Error != ReasonQueueFull || stepAt(t, *d, "run").Value != float64(1) {
		t.Fatalf("queue full: %+v", tq)
	}
	f.waitTimers(t, 1)
	f.clock.Advance(10 * time.Second)
	f.waitTraces(t, q.ID, 3)
}

// byResult indexes traces by result (the last one per result wins).
func byResult(list []Trace) map[string]*Trace {
	m := map[string]*Trace{}
	for i := range list {
		m[list[i].Result] = &list[i]
	}
	return m
}

func TestRestartModeCancels(t *testing.T) {
	f := newEngineFixture(t)
	a := f.rule(t, RunRestart, false, pressTrigger, ``, `{"type":"delay","seconds":10},`+fanOn)
	f.press(t, "press")
	f.waitTimers(t, 1)
	f.clock.Advance(5 * time.Second)
	f.press(t, "press")
	tr := f.waitTraces(t, a.ID, 1)
	if tr[0].Result != ResultCancelled {
		t.Fatalf("first run %s %s", tr[0].Result, tr[0].Error)
	}
	f.waitTimers(t, 1)
	f.clock.Advance(5 * time.Second) // the first run's delay would end now
	f.settle(t)
	if got := f.sim.taken(); len(got) != 0 {
		t.Fatalf("cancelled run sent %v", got)
	}
	f.clock.Advance(5 * time.Second)
	tr = f.waitTraces(t, a.ID, 2)
	if tr[1].Result != ResultOK {
		t.Fatalf("second run %s", tr[1].Result)
	}
	wantCalls(t, f.sim.taken(), "fan:turn_on")

	// Disabling a rule cancels its run.
	f.press(t, "press")
	f.waitTimers(t, 1)
	if _, err := f.svc.SetEnabled(context.Background(), a.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := f.eng.Reload(context.Background(), a.ID); err != nil {
		t.Fatal(err)
	}
	tr = f.waitTraces(t, a.ID, 3)
	if tr[2].Result != ResultCancelled {
		t.Fatalf("disabled: %s", tr[2].Result)
	}
	f.press(t, "press")
	if n := len(f.traces(t, a.ID)); n != 3 {
		t.Fatalf("disabled rule ran: %d traces", n)
	}
}

func TestDryRunSendsNothing(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	m, err := f.help.CreateMode(ctx, "Nacht", helpers.KindSwitch, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	a := f.rule(t, RunQueued, false, pressTrigger, `{"type":"state","capability_id":"$sensor","to":"on"}`,
		fanOn+`,{"type":"set_mode","mode_id":"`+m.ID+`","value":true},{"type":"notify","level":"warning","title":"x"},{"type":"delay","seconds":600},`+
			`{"type":"wait","until":{"type":"event","capability_id":"$button","events":["press"]}},{"type":"stop"}`)
	tr, err := f.eng.DryRun(ctx, a.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if tr.Result != ResultOK || tr.ID != "" {
		t.Fatalf("dry run %s %s %q", tr.Result, tr.Error, tr.ID)
	}
	want := map[string]string{"conditions[0]": CondTrue, "actions[0]": StepWouldRun, "actions[1]": StepWouldRun,
		"actions[2]": StepWouldRun, "actions[3]": StepSkipped, "actions[4]": StepWouldWait, "actions[5]": StepStopped}
	for p, r := range want {
		if s := stepAt(t, tr, p); s.Result != r {
			t.Errorf("%s: %s, want %s", p, s.Result, r)
		}
	}
	var trig TriggerInfo
	if err := json.Unmarshal(tr.Trigger, &trig); err != nil || !trig.Simulated || trig.Type != "event" || trig.Event != "press" {
		t.Fatalf("trigger %s", tr.Trigger)
	}
	wantCalls(t, f.sim.taken())
	if f.notes.count() != 0 {
		t.Fatal("notification sent in dry run")
	}
	if v, _ := f.help.ModeValue(ctx, m.ID); v != false {
		t.Fatal("mode changed in dry run")
	}
	if n := len(f.traces(t, a.ID)); n != 0 {
		t.Fatalf("dry run stored %d traces", n)
	}
	if f.clock.pending() != 0 {
		t.Fatal("dry run armed a timer")
	}
	// A simulated trigger and an owner without control: refused, still nothing sent.
	anna := f.user(t, "anna")
	f.grant(t, anna, policy.TargetAll, "", policy.LevelView)
	owner := anna.UserID
	if a, err = f.svc.Update(ctx, a.ID, a.Revision, Patch{OwnerUserID: &owner}); err != nil {
		t.Fatal(err)
	}
	tr, err = f.eng.DryRun(ctx, a.ID, &TriggerInfo{Type: "event", CapabilityID: f.caps["button"], Event: "press"})
	if err != nil {
		t.Fatal(err)
	}
	if tr.Result != ResultRefused || stepAt(t, tr, "actions[0]").Reason != ReasonNoRight {
		t.Fatalf("dry run as viewer: %s %s", tr.Result, tr.Steps)
	}
	wantCalls(t, f.sim.taken())
}

func TestTraceRecordsSteps(t *testing.T) {
	f := newEngineFixture(t)
	a := f.rule(t, RunQueued, false, pressTrigger, `{"type":"state","capability_id":"$sensor","to":"on"}`,
		`{"type":"if","condition":{"type":"state","capability_id":"$lamp","to":"off"},"then":[`+fanOn+`],"else":[{"type":"stop"}]},`+
			`{"type":"choose","options":[{"condition":{"type":"state","capability_id":"$fan","to":"off"},"actions":[{"type":"stop"}]}],"default":[{"type":"notify","title":"Lüfter an"}]},`+
			`{"type":"command","capability_id":"$lamp","name":"set_brightness","args":{"value":500}}`)
	f.press(t, "press")
	tr := f.waitTraces(t, a.ID, 1)[0]
	if tr.FinishedAt == nil || tr.StartedAt.IsZero() {
		t.Fatalf("times %+v", tr)
	}
	var trig TriggerInfo
	if err := json.Unmarshal(tr.Trigger, &trig); err != nil || trig.CapabilityID != f.caps["button"] || trig.Event != "press" {
		t.Fatalf("trigger %s", tr.Trigger)
	}
	c := stepAt(t, tr, "conditions[0]")
	if c.Result != CondTrue || c.Value != "on" || c.CapabilityID != f.caps["sensor"] {
		t.Fatalf("condition %+v", c)
	}
	if s := stepAt(t, tr, "actions[0]"); s.Result != StepThen {
		t.Fatalf("if %+v", s)
	}
	cmd := stepAt(t, tr, "actions[0].then[0]")
	if cmd.Result != StepOK || cmd.Command != "turn_on" || cmd.CapabilityID != f.caps["fan"] || !cmd.Pending {
		t.Fatalf("command %+v", cmd)
	}
	if s := stepAt(t, tr, "actions[1]"); s.Result != StepOK || s.Value != "default" {
		t.Fatalf("choose %+v", s)
	}
	if s := stepAt(t, tr, "actions[1].default[0]"); s.Result != StepOK || f.notes.count() != 1 {
		t.Fatalf("notify %+v", s)
	}
	// An invalid command fails the step and the run, visibly.
	if s := stepAt(t, tr, "actions[2]"); s.Result != StepError || s.Reason != ReasonInvalid {
		t.Fatalf("invalid command %+v", s)
	}
	if tr.Result != ResultError || !strings.HasPrefix(tr.Error, "actions[2]: invalid") {
		t.Fatalf("result %s %q", tr.Result, tr.Error)
	}
}

func TestBusTriggerKinds(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	m, err := f.help.CreateMode(ctx, "Urlaub", helpers.KindSwitch, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	f.settle(t)
	mode := f.rule(t, RunQueued, false, `{"type":"mode","mode_id":"`+m.ID+`","to":true}`, ``, `{"type":"stop"}`)
	avail := f.rule(t, RunQueued, false, `{"type":"availability","capability_id":"$lamp","to":"unavailable"}`, ``, `{"type":"stop"}`)
	hl := f.rule(t, RunQueued, false, `{"type":"health","kind":"mass_outage","plugin_id":"sim"}`, ``, `{"type":"stop"}`)
	setMode := f.rule(t, RunQueued, false, pressTrigger, ``, `{"type":"set_mode","mode_id":"`+m.ID+`","value":true}`)

	f.press(t, "press") // set_mode turns the mode on → mode trigger
	if tr := f.waitTraces(t, setMode.ID, 1); tr[0].Result != ResultOK {
		t.Fatalf("set_mode %s %s", tr[0].Result, tr[0].Error)
	}
	f.settle(t)
	tr := f.waitTraces(t, mode.ID, 1)
	var trig TriggerInfo
	_ = json.Unmarshal(tr[0].Trigger, &trig)
	if trig.From != false || trig.To != true {
		t.Fatalf("mode trigger %s", tr[0].Trigger)
	}
	if v, _ := f.help.ModeValue(ctx, m.ID); v != true {
		t.Fatal("mode not set")
	}

	f.reportAvail(t, "lamp", devices.AvailUnavailable, "")
	f.waitTraces(t, avail.ID, 1)
	f.report(t, "lamp", `{"on":true}`)
	f.reportAvail(t, "lamp", devices.AvailUnknown, "")
	f.reportAvail(t, "lamp", devices.AvailUnavailable, "") // from unknown: no
	f.settle(t)
	if n := len(f.traces(t, avail.ID)); n != 1 {
		t.Fatalf("availability fired %d times", n)
	}

	// The mass outage is matched once, from its MassOutage payload.
	f.bus.Publish(events.Event{Kind: events.KindHealth, Payload: health.ProblemEvent{Opened: true,
		Problem: health.Problem{Kind: health.KindMassOutage, PluginID: "sim"}}})
	f.bus.Publish(events.Event{Kind: events.KindHealth, Payload: health.MassOutage{PluginID: "sim", Unavailable: 5, Total: 6}})
	f.bus.Publish(events.Event{Kind: events.KindHealth, Payload: health.MassOutage{PluginID: "other", Unavailable: 5, Total: 6}})
	f.settle(t)
	tr = f.waitTraces(t, hl.ID, 1)
	_ = json.Unmarshal(tr[0].Trigger, &trig)
	if trig.Kind != health.KindMassOutage || trig.PluginID != "sim" || trig.Detail["unavailable"] != float64(5) {
		t.Fatalf("health trigger %s", tr[0].Trigger)
	}
}

func TestDroppedBusEventsCounted(t *testing.T) {
	f := newEngineFixture(t)
	// Fill the engine's buffer while its loop is blocked.
	block := make(chan struct{})
	f.mu.Lock()
	f.block = block
	f.mu.Unlock()
	for i := 0; i < busBuffer+20; i++ {
		f.bus.Publish(events.Event{Kind: events.KindHealth, Payload: struct{}{}})
	}
	f.mu.Lock()
	f.block = nil
	f.mu.Unlock()
	close(block)
	waitFor(t, "drop count", func() bool { return f.eng.Stats().BusDropped > 0 })
}

// The occurrence that starts a run is not seen by that run's own wait.
func TestTriggerNotInOwnWait(t *testing.T) {
	f := newEngineFixture(t)
	a := f.rule(t, RunQueued, false, pressTrigger, ``,
		`{"type":"wait","until":{"type":"event","capability_id":"$button","events":["press"]},"timeout_seconds":60},`+fanOn)
	f.press(t, "press")
	f.waitTimers(t, 1)
	f.settle(t)
	if n := len(f.traces(t, a.ID)); n != 0 {
		t.Fatalf("the trigger completed its own wait (%d traces)", n)
	}
	wantCalls(t, f.sim.taken())
	f.press(t, "press") // completes the first run's wait, starts the next run
	tr := f.waitTraces(t, a.ID, 1)
	if s := stepAt(t, tr[0], "actions[0]"); s.Result != StepSatisfied || tr[0].Result != ResultOK {
		t.Fatalf("first run %s %+v", tr[0].Result, s)
	}
	wantCalls(t, f.sim.taken(), "fan:turn_on")
	f.waitTimers(t, 1) // the second run waits for a third press
}

func TestReloadSerializedAndRevisionForcesReinstall(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	a := f.rule(t, RunQueued, false, pressTrigger, ``, fanOn)
	loaded := func() *ruleRT {
		f.eng.mu.Lock()
		defer f.eng.mu.Unlock()
		return f.eng.rules[a.ID]
	}
	// Every Update bumps the revision, so each patch reinstalls.
	limit, mode, yes := 3, RunSingle, true
	ov := Override{Kind: OverrideNever}
	for _, p := range []Patch{{QueueLimit: &limit}, {RunMode: &mode}, {AllowSecurity: &yes}, {Override: &ov}} {
		before := loaded()
		cur, err := f.svc.Get(ctx, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		if a, err = f.svc.Update(ctx, a.ID, cur.Revision, p); err != nil {
			t.Fatal(err)
		}
		if err := f.eng.Reload(ctx, a.ID); err != nil {
			t.Fatal(err)
		}
		if after := loaded(); after == before || after.a.Revision != a.Revision {
			t.Fatalf("patch %+v not reinstalled", p)
		}
	}
	// A reload without a change keeps the loaded rule.
	before := loaded()
	if err := f.eng.Reload(ctx, a.ID); err != nil || loaded() != before {
		t.Fatalf("unchanged rule reinstalled (%v)", err)
	}
	// Concurrent reloads never resurrect a disabled rule.
	for i := 0; i < 20; i++ {
		if _, err := f.svc.SetEnabled(ctx, a.ID, true); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		for range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_ = f.eng.Reload(ctx, a.ID)
			}()
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := f.svc.SetEnabled(ctx, a.ID, false); err != nil {
				t.Error(err)
			}
			_ = f.eng.Reload(ctx, a.ID)
		}()
		wg.Wait()
		if loaded() != nil {
			t.Fatalf("iteration %d: disabled rule still loaded", i)
		}
	}
}

func TestCommandFailureStopsRun(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	m, err := f.help.CreateMode(ctx, "Gast", helpers.KindSwitch, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	note := `{"type":"notify","title":"danach"}`
	stop := f.rule(t, RunQueued, false, pressTrigger, ``, fanOn+`,`+note)
	cont := f.rule(t, RunQueued, false, pressTrigger, ``, `{"type":"command","capability_id":"$fan","name":"turn_on","continue_on_error":true},`+note)
	badMode := f.rule(t, RunQueued, false, `{"type":"event","capability_id":"$button","events":["mode"]}`, ``,
		`{"type":"set_mode","mode_id":"`+m.ID+`","value":5},`+note)
	f.reportAvail(t, "fan", devices.AvailUnavailable, "")
	f.press(t, "press")
	ts := f.waitTraces(t, stop.ID, 1)[0]
	tc := f.waitTraces(t, cont.ID, 1)[0]
	if ts.Result != ResultError || stepAt(t, ts, "actions[0]").Result != StepUnavailable || len(steps(t, ts)) != 1 {
		t.Fatalf("default stops: %s %s", ts.Result, ts.Steps)
	}
	if tc.Result != ResultError || stepAt(t, tc, "actions[1]").Result != StepOK {
		t.Fatalf("continue_on_error: %s %s", tc.Result, tc.Steps)
	}
	if n := f.notes.count(); n != 1 {
		t.Fatalf("%d notifications, want 1 (only the continuing rule)", n)
	}
	f.press(t, "mode")
	tm := f.waitTraces(t, badMode.ID, 1)[0]
	if tm.Result != ResultError || len(steps(t, tm)) != 1 || f.notes.count() != 1 {
		t.Fatalf("set_mode failure: %s %s", tm.Result, tm.Steps)
	}

	// Wait timeout continues by default; continue_on_timeout false ends the run.
	wait := `{"type":"wait","until":{"type":"event","capability_id":"$button","events":["never"]},"timeout_seconds":30`
	goOn := f.rule(t, RunQueued, false, `{"type":"event","capability_id":"$button","events":["w1"]}`, ``, wait+`},`+note)
	end := f.rule(t, RunQueued, false, `{"type":"event","capability_id":"$button","events":["w2"]}`, ``, wait+`,"continue_on_timeout":false},`+note)
	f.press(t, "w1")
	f.press(t, "w2")
	f.waitTimers(t, 2)
	f.clock.Advance(30 * time.Second)
	tg := f.waitTraces(t, goOn.ID, 1)[0]
	te := f.waitTraces(t, end.ID, 1)[0]
	if tg.Result != ResultOK || stepAt(t, tg, "actions[0]").Result != StepTimeout || stepAt(t, tg, "actions[1]").Result != StepOK {
		t.Fatalf("timeout continues: %s %s", tg.Result, tg.Steps)
	}
	if te.Result != ResultTimeout || len(steps(t, te)) != 1 {
		t.Fatalf("timeout ends: %s %s", te.Result, te.Steps)
	}
	if n := f.notes.count(); n != 2 {
		t.Fatalf("%d notifications, want 2", n)
	}
}

// "for at least" counts from the last change of the value, observed by the
// engine; a device repeating the same value does not restart it. A value
// whose start is unknown (seen first at load or after an outage) is
// observed from then on: undetermined until the duration has been observed.
func TestForAtLeastIgnoresRepeatedReports(t *testing.T) {
	f := newEngineFixture(t)
	a := f.rule(t, RunQueued, false, pressTrigger, `{"type":"state","capability_id":"$sensor","to":"on","for_seconds":60}`, `{"type":"stop"}`)
	f.press(t, "press") // sensor was on before the rule loaded: start unknown
	tr := f.waitTraces(t, a.ID, 1)
	if tr[0].Result != ResultUndetermined || stepAt(t, tr[0], "conditions[0]").Reason != ReasonSinceUnknown {
		t.Fatalf("unknown since: %s %s", tr[0].Result, tr[0].Steps)
	}
	f.clock.Advance(61 * time.Second)
	f.press(t, "press") // observed for 61 s: holds
	tr = f.waitTraces(t, a.ID, 2)
	if tr[1].Result != ResultOK {
		t.Fatalf("observed 61 s: %s %s", tr[1].Result, tr[1].Steps)
	}
	f.report(t, "sensor", `{"on":false}`)
	f.report(t, "sensor", `{"on":true}`) // an edge: the value starts now
	for range 2 {
		f.clock.Advance(20 * time.Second)
		f.report(t, "sensor", `{"on":true}`) // periodic re-send of the same value
	}
	f.press(t, "press") // 40 s after a known start: false
	tr = f.waitTraces(t, a.ID, 3)
	if tr[2].Result != ResultConditionFalse {
		t.Fatalf("after 40 s: %s %s", tr[2].Result, tr[2].Steps)
	}
	f.clock.Advance(20 * time.Second)
	f.report(t, "sensor", `{"on":true}`)
	f.press(t, "press") // 60 s, although the last report is 0 s old
	tr = f.waitTraces(t, a.ID, 4)
	if tr[3].Result != ResultOK {
		t.Fatalf("after 60 s: %s %s", tr[3].Result, tr[3].Steps)
	}
	// After an outage the start is unknown again.
	f.reportAvail(t, "sensor", devices.AvailUnavailable, "")
	f.report(t, "sensor", `{"on":true}`)
	f.clock.Advance(30 * time.Second)
	f.press(t, "press")
	tr = f.waitTraces(t, a.ID, 5)
	if tr[4].Result != ResultUndetermined || stepAt(t, tr[4], "conditions[0]").Reason != ReasonSinceUnknown {
		t.Fatalf("30 s after outage: %s %s", tr[4].Result, tr[4].Steps)
	}
	f.clock.Advance(31 * time.Second)
	f.press(t, "press")
	tr = f.waitTraces(t, a.ID, 6)
	if tr[5].Result != ResultOK {
		t.Fatalf("61 s after outage: %s %s", tr[5].Result, tr[5].Steps)
	}
}

// A wait for a condition with "for at least" completes when the duration
// is reached, without a further event.
func TestWaitForAtLeastRechecks(t *testing.T) {
	f := newEngineFixture(t)
	a := f.rule(t, RunQueued, false, pressTrigger, ``,
		`{"type":"wait","until":{"type":"state","capability_id":"$sensor","to":"off","for_seconds":30},"timeout_seconds":120},`+fanOn)
	f.press(t, "press") // sensor is on: waits
	f.waitTimers(t, 1)
	f.report(t, "sensor", `{"on":false}`) // edge; holds once 30 s passed
	f.waitTimers(t, 2)                    // timeout + recheck
	f.clock.Advance(30 * time.Second)
	tr := f.waitTraces(t, a.ID, 1)
	if s := stepAt(t, tr[0], "actions[0]"); s.Result != StepSatisfied || tr[0].Result != ResultOK {
		t.Fatalf("wait %s %+v", tr[0].Result, s)
	}
	wantCalls(t, f.sim.taken(), "fan:turn_on")
	if n := f.clock.pending(); n != 0 {
		t.Fatalf("%d timers left", n)
	}
}

// A command in flight when the run is cancelled is recorded as cancelled,
// not as an error.
func TestCancelDuringCommand(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	a := f.rule(t, RunQueued, false, pressTrigger, ``, fanOn+`,{"type":"notify","title":"x"}`)
	entered := make(chan struct{})
	f.sim.mu.Lock()
	f.sim.hang, f.sim.entered = true, entered
	f.sim.mu.Unlock()
	f.press(t, "press")
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("command not sent")
	}
	if _, err := f.svc.SetEnabled(ctx, a.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := f.eng.Reload(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	tr := f.waitTraces(t, a.ID, 1)[0]
	if tr.Result != ResultCancelled || stepAt(t, tr, "actions[0]").Result != StepCancelled || len(steps(t, tr)) != 1 {
		t.Fatalf("cancelled command: %s %q %s", tr.Result, tr.Error, tr.Steps)
	}
	if f.notes.count() != 0 {
		t.Fatal("run went on after cancel")
	}
}

// Drops still collected when a rule closes are written, not lost.
func TestDropsFlushedOnClose(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	a := f.rule(t, RunSingle, false, pressTrigger, ``, `{"type":"stop"}`)
	f.eng.mu.Lock()
	rt := f.eng.rules[a.ID]
	f.eng.mu.Unlock()
	rt.mu.Lock()
	rt.dropLocked(TriggerInfo{Type: "event", At: f.clock.Now()}, ReasonAlreadyRunning)
	rt.dropLocked(TriggerInfo{Type: "event", At: f.clock.Now()}, ReasonAlreadyRunning)
	rt.mu.Unlock()
	if _, err := f.svc.SetEnabled(ctx, a.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := f.eng.Reload(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	tr := f.waitTraces(t, a.ID, 1)[0]
	if tr.Result != ResultDropped || stepAt(t, tr, "run").Value != float64(2) {
		t.Fatalf("drop trace %s %s", tr.Result, tr.Steps)
	}
}

// A cancel arriving after the last action ran does not relabel the run.
func TestLateCancelKeepsResult(t *testing.T) {
	f := newEngineFixture(t)
	a := f.rule(t, RunQueued, false, pressTrigger, ``, `{"type":"notify","title":"x"}`)
	var def EventDefinition
	if err := json.Unmarshal(a.Definition, &def); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := &run{ctx: ctx, cancel: cancel}
	f.notes.mu.Lock()
	f.notes.onSend = func() { r.cancelled.Store(true); cancel() }
	f.notes.mu.Unlock()
	tr := f.eng.runRule(ctx, a, def, TriggerInfo{Type: "event", CapabilityID: f.caps["button"]}, r, false)
	if tr.Result != ResultOK {
		t.Fatalf("result %s %s", tr.Result, tr.Error)
	}
}

// The wait arms its re-check timer on the very event that changes the
// value: the "value since" record is updated before the event reaches the
// waiting run. The engine loop is held right after delivery (before
// anything else could update state) until the timer is armed.
func TestWaitArmsRecheckOnChangingEvent(t *testing.T) {
	f := newEngineFixture(t)
	a := f.rule(t, RunQueued, false, pressTrigger, ``,
		`{"type":"wait","until":{"type":"state","capability_id":"$sensor","to":"off","for_seconds":30},"timeout_seconds":120},`+fanOn)
	f.press(t, "press")
	f.waitTimers(t, 1) // timeout only
	armed := make(chan bool, 1)
	f.mu.Lock()
	f.afterDeliver = func(ev events.Event) {
		se, ok := ev.Payload.(devices.StateEvent)
		if !ok || se.CapabilityID != f.caps["sensor"] {
			return
		}
		deadline := time.Now().Add(2 * time.Second)
		for f.clock.pending() < 2 && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		armed <- f.clock.pending() == 2
	}
	f.mu.Unlock()
	f.report(t, "sensor", `{"on":false}`)
	if !<-armed {
		t.Fatal("the wait did not arm its re-check on the changing event")
	}
	f.mu.Lock()
	f.afterDeliver = nil
	f.mu.Unlock()
	f.clock.Advance(30 * time.Second)
	if tr := f.waitTraces(t, a.ID, 1); stepAt(t, tr[0], "actions[0]").Result != StepSatisfied {
		t.Fatalf("wait %s", tr[0].Steps)
	}
}

// Platform health reaches only rules of enabled administrators, also after
// the owner was demoted (validation alone runs on writes only).
func TestPlatformHealthRefusedAfterOwnerDemoted(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	f.adminUser(t, "second") // so the owner is not the last administrator
	hl := f.rule(t, RunQueued, false, `{"type":"health","kind":"mass_outage","plugin_id":"sim"}`, ``, `{"type":"stop"}`)
	wait := f.rule(t, RunQueued, false, pressTrigger, ``, `{"type":"wait","until":{"type":"health","kind":"plugin_down"},"timeout_seconds":60}`)
	outage := func() {
		f.bus.Publish(events.Event{Kind: events.KindHealth, Payload: health.MassOutage{PluginID: "sim", Unavailable: 5, Total: 6}})
		f.settle(t)
	}
	outage()
	if tr := f.waitTraces(t, hl.ID, 1); tr[0].Result != ResultOK {
		t.Fatalf("admin owner: %s %s", tr[0].Result, tr[0].Error)
	}

	u, err := f.ident.GetUser(ctx, f.owner.UserID)
	if err != nil {
		t.Fatal(err)
	}
	u.IsAdmin = false
	if err := f.ident.UpdateUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	outage()
	tr := f.waitTraces(t, hl.ID, 2)
	if tr[1].Result != ResultRefused || tr[1].Error != ReasonOwnerNotAdmin || stepAt(t, tr[1], "trigger").Reason != ReasonOwnerNotAdmin {
		t.Fatalf("demoted owner: %s %q %s", tr[1].Result, tr[1].Error, tr[1].Steps)
	}

	// A wait on a platform problem is not satisfied either.
	f.press(t, "press")
	f.settle(t)
	f.bus.Publish(events.Event{Kind: events.KindHealth, Payload: health.ProblemEvent{Opened: true, Problem: health.Problem{Kind: health.KindPluginDown, PluginID: "sim"}}})
	f.settle(t)
	time.Sleep(200 * time.Millisecond)
	for _, s := range f.traces(t, wait.ID) {
		if strings.Contains(string(s.Steps), "satisfied") {
			t.Fatalf("wait satisfied by a platform problem: %s", s.Steps)
		}
	}
}

// The guard the HA import generates for a condition step ("if not C then
// stop", the negation true while C is undetermined) stops the run when C
// cannot be decided, like HA, where such a run fails.
func TestImportedConditionStepStopsWhenUndetermined(t *testing.T) {
	f := newEngineFixture(t)
	guard := `{"type":"if","condition":{"type":"not","on_undetermined":true,"items":[{"type":"state","capability_id":"$sensor","to":"on"}]},"then":[{"type":"stop"}]}`
	a := f.rule(t, RunQueued, false, pressTrigger, "", guard+","+fanOn)

	f.reportAvail(t, "sensor", devices.AvailUnavailable, "")
	f.press(t, "press")
	f.waitTraces(t, a.ID, 1)
	wantCalls(t, f.sim.taken()) // undetermined: stopped, no command

	f.report(t, "sensor", `{"on":false}`)
	f.press(t, "press")
	f.waitTraces(t, a.ID, 2)
	wantCalls(t, f.sim.taken()) // false: stopped

	f.report(t, "sensor", `{"on":true}`)
	f.press(t, "press")
	f.waitTraces(t, a.ID, 3)
	if got := f.sim.taken(); len(got) != 1 { // true: goes on
		t.Fatalf("commands %v", got)
	}
}
