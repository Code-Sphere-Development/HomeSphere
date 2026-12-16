package devices

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"testing"
	"time"

	"smarthome/internal/audit"
	"smarthome/internal/events"
	"smarthome/internal/policy"
	"smarthome/internal/settings"
)

type dispatchCall struct {
	plugin, ext string
	cmd         Command
}

type fakeDispatcher struct {
	mu    sync.Mutex
	calls []dispatchCall
	err   error
}

func (d *fakeDispatcher) Dispatch(_ context.Context, pluginID, extCapID string, cmd Command) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.calls = append(d.calls, dispatchCall{pluginID, extCapID, cmd})
	return d.err
}

func (d *fakeDispatcher) taken() []dispatchCall {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := d.calls
	d.calls = nil
	return out
}

// fakeClock fires AfterFunc callbacks synchronously from Advance.
type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []fakeTimer
}

type fakeTimer struct {
	at time.Time
	f  func()
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) AfterFunc(d time.Duration, f func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.timers = append(c.timers, fakeTimer{c.now.Add(d), f})
}

func (c *fakeClock) pending() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.timers)
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	var due []func()
	keep := c.timers[:0]
	for _, t := range c.timers {
		if !t.at.After(c.now) {
			due = append(due, t.f)
		} else {
			keep = append(keep, t)
		}
	}
	c.timers = keep
	c.mu.Unlock()
	for _, f := range due {
		f()
	}
}

type cmdEnv struct {
	disp     *fakeDispatcher
	clock    *fakeClock
	log      *audit.Log
	settings *settings.Service

	mu       sync.Mutex
	pinFails []string
}

func (e *cmdEnv) failures() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.pinFails...)
}

func (f *fixture) commands(t *testing.T) *cmdEnv {
	t.Helper()
	s := settings.New(f.db)
	RegisterSettings(s)
	env := &cmdEnv{disp: &fakeDispatcher{}, clock: &fakeClock{now: t0}, log: audit.New(f.db), settings: s}
	f.reg.ConfigureCommands(CommandConfig{
		Dispatcher: env.disp,
		Audit:      env.log,
		PINs:       f.ident,
		Settings:   s,
		ActorName: func(_ context.Context, a policy.Actor) string {
			if a.UserID == "" {
				return "" // the system, as in the app
			}
			return "name-of-" + a.UserID
		},
		PINFailureHook: func(_ context.Context, userID string) {
			env.mu.Lock()
			defer env.mu.Unlock()
			env.pinFails = append(env.pinFails, userID)
		},
		Now:       env.clock.Now,
		AfterFunc: env.clock.AfterFunc,
	})
	return env
}

// report sets the plugin state of the capability with external id ext.
func (f *fixture) report(t *testing.T, ext string, avail Availability, reported string) {
	t.Helper()
	var rep json.RawMessage
	if reported != "" {
		rep = raw(reported)
	}
	if err := f.reg.ApplyStateFromPlugin(context.Background(), "p", ext, avail, "", rep, t0); err != nil {
		t.Fatal(err)
	}
}

// controllable creates an available capability of type typ that actor a may control.
func (f *fixture) controllable(t *testing.T, a policy.Actor, typ CapType, ext string) string {
	t.Helper()
	c := f.capability(t, f.device(t, "Gerät "+ext, "", ""), string(typ), typ, ext)
	f.report(t, ext, AvailAvailable, `{"on":false}`)
	if a.UserID != "" {
		f.grant(t, a, policy.TargetCapability, c, policy.LevelControl)
	}
	return c
}

func (f *fixture) auditEntries(t *testing.T, env *cmdEnv) []audit.Entry {
	t.Helper()
	es, _, err := env.log.List(context.Background(), audit.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	return es
}

func TestExecuteForbiddenLooksLikeNotFound(t *testing.T) {
	f := newFixture(t)
	env := f.commands(t)
	ctx := context.Background()
	anna := f.user(t, "anna", false)
	c := f.controllable(t, policy.Actor{}, CapSwitch, "e1")
	on := Command{Name: "turn_on"}
	if _, err := f.reg.Execute(ctx, anna, c, on, ExecOptions{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("level none: want ErrNotFound, got %v", err)
	}
	if _, err := f.reg.Execute(ctx, anna, "no-such-capability", on, ExecOptions{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: want ErrNotFound, got %v", err)
	}
	f.grant(t, anna, policy.TargetCapability, c, policy.LevelView)
	if _, err := f.reg.Execute(ctx, anna, c, on, ExecOptions{}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("level view: want ErrForbidden, got %v", err)
	}
	if n := len(env.disp.taken()); n != 0 {
		t.Fatalf("%d dispatches without right", n)
	}
	f.grant(t, anna, policy.TargetCapability, c, policy.LevelControl)
	res, err := f.reg.Execute(ctx, anna, c, on, ExecOptions{})
	if err != nil || !res.Pending {
		t.Fatalf("control: %+v %v", res, err)
	}
	calls := env.disp.taken()
	if len(calls) != 1 || calls[0].plugin != "p" || calls[0].ext != "e1" || calls[0].cmd.Name != "turn_on" {
		t.Fatalf("dispatch %+v", calls)
	}
	if s := f.state(t, c); !s.Pending || string(s.Desired) != `{"on":true}` {
		t.Fatalf("desired %+v", s)
	}
}

func TestExecuteRequiresConfirmForLock(t *testing.T) {
	f := newFixture(t)
	env := f.commands(t)
	ctx := context.Background()
	anna := f.user(t, "anna", false)
	c := f.controllable(t, anna, CapLock, "lock1")
	unlock := Command{Name: "unlock"}
	if _, err := f.reg.Execute(ctx, anna, c, unlock, ExecOptions{}); !errors.Is(err, ErrConfirmationRequired) {
		t.Fatalf("want ErrConfirmationRequired, got %v", err)
	}
	if n := len(env.disp.taken()); n != 0 {
		t.Fatal("dispatched without confirmation")
	}
	if s := f.state(t, c); s.Pending {
		t.Fatal("desired set without confirmation")
	}
	res, err := f.reg.Execute(ctx, anna, c, unlock, ExecOptions{Confirm: true})
	if err != nil || !res.Pending {
		t.Fatalf("confirmed: %+v %v", res, err)
	}
	if calls := env.disp.taken(); len(calls) != 1 || calls[0].cmd.Name != "unlock" {
		t.Fatalf("dispatch %+v", calls)
	}
	if s := f.state(t, c); string(s.Desired) != `{"locked":false}` {
		t.Fatalf("desired %s", s.Desired)
	}
}

func TestExecuteRequiresPINWhenConfigured(t *testing.T) {
	f := newFixture(t)
	env := f.commands(t)
	ctx := context.Background()
	anna := f.user(t, "anna", false)
	c := f.controllable(t, anna, CapSwitch, "e1")
	yes := true
	if err := f.reg.UpdateCapability(ctx, c, CapabilityPatch{RequirePIN: &yes}); err != nil {
		t.Fatal(err)
	}
	if err := f.ident.SetPIN(ctx, anna.UserID, "4711"); err != nil {
		t.Fatal(err)
	}
	on := Command{Name: "turn_on"}
	if _, err := f.reg.Execute(ctx, anna, c, on, ExecOptions{}); !errors.Is(err, ErrPINInvalid) {
		t.Fatalf("no PIN: want ErrPINInvalid, got %v", err)
	}
	if n := len(env.failures()); n != 0 {
		t.Fatalf("missing PIN counted as failure (%d)", n)
	}
	if _, err := f.reg.Execute(ctx, anna, c, on, ExecOptions{PIN: "0000"}); !errors.Is(err, ErrPINInvalid) {
		t.Fatalf("wrong PIN: want ErrPINInvalid, got %v", err)
	}
	if got := env.failures(); len(got) != 1 || got[0] != anna.UserID {
		t.Fatalf("PIN failure hook calls %v", got)
	}
	if n := len(env.disp.taken()); n != 0 {
		t.Fatal("dispatched without PIN")
	}
	if _, err := f.reg.Execute(ctx, anna, c, on, ExecOptions{PIN: "4711"}); err != nil {
		t.Fatalf("right PIN: %v", err)
	}
	if n := len(env.disp.taken()); n != 1 {
		t.Fatalf("%d dispatches", n)
	}
}

func TestExecuteRejectsOutOfRangeArgs(t *testing.T) {
	f := newFixture(t)
	env := f.commands(t)
	ctx := context.Background()
	anna := f.user(t, "anna", false)
	c := f.controllable(t, anna, CapLight, "l1")
	for i, cmd := range []Command{
		{Name: "set_brightness", Args: map[string]any{"value": 101}},
		{Name: "set_brightness", Args: map[string]any{"value": -1.0}},
		{Name: "set_brightness", Args: map[string]any{}},
		{Name: "set_brightness", Args: map[string]any{"value": "50"}},
		{Name: "set_brightness", Args: map[string]any{"value": 50, "extra": 1}},
		{Name: "set_color", Args: map[string]any{"rgb": "#zzzzzz"}},
		{Name: "set_color_temp", Args: map[string]any{"kelvin": 1000}},
		{Name: "unlock"},
		{Name: "fly"},
		{Name: "turn_on", Args: map[string]any{"value": 1}},
	} {
		if _, err := f.reg.Execute(ctx, anna, c, cmd, ExecOptions{}); !errors.Is(err, ErrInvalidCommand) {
			t.Errorf("case %d %+v: want ErrInvalidCommand, got %v", i, cmd, err)
		}
	}
	if n := len(env.disp.taken()); n != 0 {
		t.Fatalf("%d invalid commands dispatched", n)
	}
	for _, cmd := range []Command{
		{Name: "set_brightness", Args: map[string]any{"value": 100}},
		{Name: "set_brightness", Args: map[string]any{"value": json.Number("0")}},
		{Name: "set_color", Args: map[string]any{"rgb": "#FFaa00"}},
		{Name: "set_color_temp", Args: map[string]any{"kelvin": 2700.0}},
	} {
		if _, err := f.reg.Execute(ctx, anna, c, cmd, ExecOptions{}); err != nil {
			t.Errorf("%+v: %v", cmd, err)
		}
	}
	if s := f.state(t, c); string(s.Desired) != `{"color_temp":2700}` {
		t.Fatalf("desired %s", s.Desired)
	}
}

func TestExecuteUnavailable(t *testing.T) {
	f := newFixture(t)
	env := f.commands(t)
	ctx := context.Background()
	anna := f.user(t, "anna", false)
	c := f.controllable(t, anna, CapSwitch, "e1")
	f.report(t, "e1", AvailUnavailable, "")
	if _, err := f.reg.Execute(ctx, anna, c, Command{Name: "turn_on"}, ExecOptions{}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("want ErrUnavailable, got %v", err)
	}
	if n := len(env.disp.taken()); n != 0 {
		t.Fatal("dispatched to unavailable capability")
	}
	// unknown availability (no report yet) is not "unavailable"
	f.report(t, "e1", AvailUnknown, "")
	if _, err := f.reg.Execute(ctx, anna, c, Command{Name: "turn_on"}, ExecOptions{}); err != nil {
		t.Fatalf("unknown availability: %v", err)
	}
}

func TestExecuteWritesAuditEvenOnFailure(t *testing.T) {
	f := newFixture(t)
	env := f.commands(t)
	ctx := context.Background()
	anna := f.user(t, "anna", false)
	c := f.controllable(t, anna, CapLock, "lock1")
	env.disp.err = errors.New("plugin gone")
	_, err := f.reg.Execute(ctx, anna, c, Command{Name: "lock"}, ExecOptions{Confirm: true})
	if err == nil || !errors.Is(err, env.disp.err) {
		t.Fatalf("want dispatch error, got %v", err)
	}
	if s := f.state(t, c); s.Pending {
		t.Fatalf("desired kept after failed dispatch: %+v", s)
	}
	es := f.auditEntries(t, env)
	if len(es) != 1 {
		t.Fatalf("%d audit entries", len(es))
	}
	e := es[0]
	if e.Action != audit.ActionCommand || e.Result != ResultDispatchFailed || e.TargetID != c || !e.SecurityRelevant ||
		e.ActorID != anna.UserID || e.ActorKind != "user" || e.ActorName != "name-of-"+anna.UserID || !e.TS.Equal(t0) {
		t.Fatalf("entry %+v", e)
	}
	var d map[string]any
	if err := json.Unmarshal(e.Details.(json.RawMessage), &d); err != nil || d["command"] != "lock" {
		t.Fatalf("details %s", e.Details)
	}

	// rejected attempts are recorded too, success as ok
	env.disp.err = nil
	bob := f.user(t, "bob", false)
	f.grant(t, bob, policy.TargetCapability, c, policy.LevelView)
	if _, err := f.reg.Execute(ctx, bob, c, Command{Name: "unlock"}, ExecOptions{Confirm: true}); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if _, err := f.reg.Execute(ctx, anna, c, Command{Name: "unlock"}, ExecOptions{Confirm: true}); err != nil {
		t.Fatal(err)
	}
	var results []string
	for _, e := range f.auditEntries(t, env) {
		results = append(results, e.ActorID+":"+e.Result)
	}
	sort.Strings(results)
	want := []string{anna.UserID + ":" + ResultDispatchFailed, anna.UserID + ":" + ResultOK, bob.UserID + ":" + ResultForbidden}
	sort.Strings(want)
	if len(results) != 3 || results[0] != want[0] || results[1] != want[1] || results[2] != want[2] {
		t.Fatalf("audit results %v, want %v", results, want)
	}
}

func TestUnconfirmedCommandEmitsHealthEvent(t *testing.T) {
	f := newFixture(t)
	env := f.commands(t)
	ctx := context.Background()
	anna := f.user(t, "anna", false)
	f.upsert(t, "p", PluginDevice{ExternalID: "d1", Name: "Lampe", Capabilities: []PluginCapability{
		{ExternalID: "c1", Key: "power", Type: CapSwitch, ConfirmsState: true},
		{ExternalID: "c2", Key: "power2", Type: CapSwitch}}})
	confirming, silent := f.capOf(t, "p", "c1").ID, f.capOf(t, "p", "c2").ID
	for _, c := range []string{confirming, silent} {
		f.grant(t, anna, policy.TargetCapability, c, policy.LevelControl)
	}
	f.report(t, "c1", AvailAvailable, `{"on":false}`)
	health, cancel := f.bus.Subscribe(8, events.KindHealth)
	defer cancel()

	// confirms_state = 0: no deadline
	if _, err := f.reg.Execute(ctx, anna, silent, Command{Name: "turn_on"}, ExecOptions{}); err != nil {
		t.Fatal(err)
	}
	if n := env.clock.pending(); n != 0 {
		t.Fatalf("%d timers for a capability that does not confirm", n)
	}

	// confirmed in time: no event
	if _, err := f.reg.Execute(ctx, anna, confirming, Command{Name: "turn_on"}, ExecOptions{}); err != nil {
		t.Fatal(err)
	}
	f.report(t, "c1", AvailAvailable, `{"on":true}`)
	env.clock.Advance(11 * time.Second)
	if len(health) != 0 {
		t.Fatalf("health event although confirmed: %+v", <-health)
	}

	// not confirmed: event after 10 s, not before
	if _, err := f.reg.Execute(ctx, anna, confirming, Command{Name: "turn_off"}, ExecOptions{}); err != nil {
		t.Fatal(err)
	}
	env.clock.Advance(9 * time.Second)
	if len(health) != 0 {
		t.Fatal("health event before the deadline")
	}
	env.clock.Advance(2 * time.Second)
	if len(health) != 1 {
		t.Fatalf("%d health events", len(health))
	}
	ev := (<-health).Payload.(HealthEvent)
	if ev.Problem != HealthCommandUnconfirmed || ev.CapabilityID != confirming || ev.Command != "turn_off" {
		t.Fatalf("event %+v", ev)
	}
	s := f.state(t, confirming)
	if !s.Pending || !s.Unconfirmed || string(s.Desired) != `{"on":false}` {
		t.Fatalf("desired must stay for display: %+v", s)
	}
	// the next report clears it, even if it does not match
	f.report(t, "c1", AvailAvailable, `{"on":true}`)
	if s := f.state(t, confirming); s.Pending || s.Unconfirmed {
		t.Fatalf("not cleared by next report: %+v", s)
	}

	// the deadline is a runtime setting
	if err := env.settings.Set(ctx, SettingCommandConfirmTimeout, 30*time.Second); err != nil {
		t.Fatal(err)
	}
	if _, err := f.reg.Execute(ctx, anna, confirming, Command{Name: "turn_off"}, ExecOptions{}); err != nil {
		t.Fatal(err)
	}
	env.clock.Advance(20 * time.Second)
	if len(health) != 0 {
		t.Fatal("old deadline used")
	}
	env.clock.Advance(10 * time.Second)
	if len(health) != 1 {
		t.Fatal("no event at the new deadline")
	}
}

func TestTokenScopeReadOnlyCannotExecute(t *testing.T) {
	f := newFixture(t)
	env := f.commands(t)
	ctx := context.Background()
	anna := f.user(t, "anna", false)
	c := f.controllable(t, anna, CapSwitch, "e1")
	tok := policy.Actor{Kind: policy.ActorToken, UserID: anna.UserID, TokenID: "t1", Scope: &policy.TokenScope{ReadOnly: true}}
	if _, err := f.reg.Execute(ctx, tok, c, Command{Name: "turn_on"}, ExecOptions{}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("read-only token: want ErrForbidden, got %v", err)
	}
	tok.Scope = &policy.TokenScope{}
	if _, err := f.reg.Execute(ctx, tok, c, Command{Name: "turn_on"}, ExecOptions{}); err != nil {
		t.Fatalf("full token: %v", err)
	}
	if n := len(env.disp.taken()); n != 1 {
		t.Fatalf("%d dispatches", n)
	}
	es := f.auditEntries(t, env)
	if len(es) != 2 || es[0].ActorKind != "token" {
		t.Fatalf("audit %+v", es)
	}
}

func TestExecuteNotConfigured(t *testing.T) {
	f := newFixture(t)
	anna := f.user(t, "anna", true)
	c := f.controllable(t, policy.Actor{}, CapSwitch, "e1")
	if _, err := f.reg.Execute(context.Background(), anna, c, Command{Name: "turn_on"}, ExecOptions{}); err == nil {
		t.Fatal("executed without a configured command path")
	}
}

func TestExecuteAutomationMarkerInAudit(t *testing.T) {
	f := newFixture(t)
	env := f.commands(t)
	anna := f.user(t, "anna", false)
	c := f.controllable(t, anna, CapSwitch, "e1")
	ctx := WithAutomation(context.Background(), AutomationRef{ID: "rule1", Name: "Flurlicht"})
	if _, err := f.reg.Execute(ctx, anna, c, Command{Name: "turn_on"}, ExecOptions{}); err != nil {
		t.Fatal(err)
	}
	if ref, ok := AutomationFrom(ctx); !ok || ref.ID != "rule1" {
		t.Fatalf("marker %+v %v", ref, ok)
	}
	es := f.auditEntries(t, env)
	if len(es) != 1 {
		t.Fatalf("entries %+v", es)
	}
	e := es[0]
	if e.ActorKind != "user" || e.ActorID != anna.UserID || e.ActorName != "Automation Flurlicht (für name-of-"+anna.UserID+")" {
		t.Fatalf("actor %q %q %q", e.ActorKind, e.ActorID, e.ActorName)
	}
	var d map[string]any
	if err := json.Unmarshal(e.Details.(json.RawMessage), &d); err != nil || d["automation_id"] != "rule1" {
		t.Fatalf("details %s %v", e.Details, err)
	}
	// Without the marker the actor is the user.
	if _, err := f.reg.Execute(context.Background(), anna, c, Command{Name: "turn_off"}, ExecOptions{}); err != nil {
		t.Fatal(err)
	}
	if es := f.auditEntries(t, env); es[0].ActorName != "name-of-"+anna.UserID && es[1].ActorName != "name-of-"+anna.UserID {
		t.Fatalf("unmarked actor %q / %q", es[0].ActorName, es[1].ActorName)
	}
}

// TestExecutePublishesCommandEvent: a sent command is announced with its
// actor and automation marker (group commands with the members reached);
// a refused one is not.
func TestExecutePublishesCommandEvent(t *testing.T) {
	f := newFixture(t)
	f.commands(t)
	ctx := context.Background()
	anna := f.user(t, "anna", false)
	c1 := f.controllable(t, anna, CapSwitch, "e1")
	c2 := f.controllable(t, anna, CapSwitch, "e2")
	g, err := f.reg.CreateGroup(ctx, "G", "", "switch", []string{c1, c2})
	if err != nil {
		t.Fatal(err)
	}
	dd, err := f.reg.GetDevice(ctx, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	group := dd.Capabilities[0].ID
	sub := f.bus.SubscribeWithStats(16, events.KindCommand)
	defer sub.Cancel()
	next := func() CommandEvent {
		t.Helper()
		select {
		case ev := <-sub.C:
			return ev.Payload.(CommandEvent)
		case <-time.After(5 * time.Second):
			t.Fatal("no command event")
		}
		return CommandEvent{}
	}

	if _, err := f.reg.Execute(ctx, anna, c1, Command{Name: "turn_on"}, ExecOptions{}); err != nil {
		t.Fatal(err)
	}
	if ev := next(); ev.CapabilityID != c1 || ev.Command != "turn_on" || ev.ActorKind != policy.ActorUser ||
		ev.UserID != anna.UserID || ev.Automation != nil || len(ev.Members) != 0 || !ev.At.Equal(t0) {
		t.Fatalf("user command event %+v", ev)
	}
	actx := WithAutomation(ctx, AutomationRef{ID: "r1", Name: "Regel"})
	if _, err := f.reg.Execute(actx, anna, group, Command{Name: "turn_off"}, ExecOptions{}); err != nil {
		t.Fatal(err)
	}
	ev := next()
	sort.Strings(ev.Members)
	want := []string{c1, c2}
	sort.Strings(want)
	if ev.CapabilityID != group || ev.Automation == nil || ev.Automation.ID != "r1" ||
		len(ev.Members) != 2 || ev.Members[0] != want[0] || ev.Members[1] != want[1] {
		t.Fatalf("group automation command event %+v", ev)
	}
	f.report(t, "e1", AvailUnavailable, "")
	if _, err := f.reg.Execute(ctx, anna, c1, Command{Name: "turn_on"}, ExecOptions{}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("want ErrUnavailable, got %v", err)
	}
	select {
	case ev := <-sub.C:
		t.Fatalf("event for a refused command: %+v", ev)
	default:
	}
}

func TestExpectedReported(t *testing.T) {
	for _, c := range []struct {
		cmd  Command
		rep  string
		want string
	}{
		{Command{Name: "turn_on"}, ``, `map[on:true]`},
		{Command{Name: "lock"}, ``, `map[locked:true]`},
		{Command{Name: "open"}, `{"position":30}`, `map[position:100]`},
		{Command{Name: "close"}, `{"position":30}`, `map[position:0]`},
		{Command{Name: "open"}, `{"state":"closed"}`, `map[]`},
		{Command{Name: "close"}, ``, `map[]`},
		{Command{Name: "set_position", Args: map[string]any{"value": 40.0}}, ``, `map[position:40]`},
		{Command{Name: "toggle"}, `{"on":true}`, `map[on:false]`},
		{Command{Name: "stop"}, ``, `map[]`},
	} {
		var rep json.RawMessage
		if c.rep != "" {
			rep = raw(c.rep)
		}
		if got := fmt.Sprint(ExpectedReported(c.cmd, rep)); got != c.want {
			t.Errorf("%s: %s, want %s", c.cmd.Name, got, c.want)
		}
	}
}

// TestManualCommandHook: a person's command runs the hooks synchronously
// (group: with the members reached); an automation's command does not.
func TestManualCommandHook(t *testing.T) {
	f := newFixture(t)
	f.commands(t)
	ctx := context.Background()
	anna := f.user(t, "anna", false)
	c1 := f.controllable(t, anna, CapSwitch, "e1")
	c2 := f.controllable(t, anna, CapSwitch, "e2")
	g, err := f.reg.CreateGroup(ctx, "G", "", "switch", []string{c1, c2})
	if err != nil {
		t.Fatal(err)
	}
	dd, err := f.reg.GetDevice(ctx, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	group := dd.Capabilities[0].ID
	var got []ManualCommand
	f.reg.OnManualCommand(func(_ context.Context, c ManualCommand) { got = append(got, c) })
	if _, err := f.reg.Execute(ctx, anna, group, Command{Name: "turn_on"}, ExecOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.reg.Execute(WithAutomation(ctx, AutomationRef{ID: "r"}), anna, c1, Command{Name: "turn_off"}, ExecOptions{}); err != nil {
		t.Fatal(err)
	}
	want := []string{c1, c2}
	sort.Strings(want)
	if len(got) != 1 || got[0].CapabilityID != group || fmt.Sprint(got[0].Members) != fmt.Sprint(want) ||
		got[0].UserID != anna.UserID || !got[0].At.Equal(t0) {
		t.Fatalf("hook calls %+v", got)
	}
	leaves, err := f.reg.LeafCapabilities(ctx, group)
	if err != nil || fmt.Sprint(leaves) != fmt.Sprint(want) {
		t.Fatalf("leaves %v %v", leaves, err)
	}
	if leaves, err := f.reg.LeafCapabilities(ctx, c1); err != nil || fmt.Sprint(leaves) != fmt.Sprint([]string{c1}) {
		t.Fatalf("leaf of a capability %v %v", leaves, err)
	}
	if _, err := f.reg.LeafCapabilities(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
}
