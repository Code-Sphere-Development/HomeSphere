package automations

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/events"
	"smarthome/internal/health"
	"smarthome/internal/settings"
)

// ruleFor stores an enabled event rule and loads it (the rules of Bob in the
// tests of old were owned by a user with limited rights; rules have no
// owner and run as the system now).
func (f *engineFixture) ruleFor(t *testing.T, triggers, conditions, actions string) Automation {
	t.Helper()
	a, err := f.svc.Create(context.Background(), NewRule{Name: "Regel", Kind: KindEvent, Enabled: true,
		RunMode: RunQueued, Definition: json.RawMessage(f.subst(eventDef(triggers, conditions, actions)))})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.eng.Reload(context.Background(), a.ID); err != nil {
		t.Fatal(err)
	}
	return a
}

// demote takes the administrator right from the fixture's administrator
// (another one exists, so it is not the last).
func (f *engineFixture) demote(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	f.adminUser(t, fmt.Sprintf("second%d", time.Now().UnixNano()))
	u, err := f.ident.GetUser(ctx, f.admin.UserID)
	if err != nil {
		t.Fatal(err)
	}
	u.IsAdmin = false
	if err := f.ident.UpdateUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	f.settle(t)
}

func (f *engineFixture) pluginDown(t *testing.T) {
	t.Helper()
	f.bus.Publish(events.Event{Kind: events.KindHealth, Payload: health.ProblemEvent{Opened: true,
		Problem: health.Problem{Kind: health.KindPluginDown, PluginID: "sim"}}})
	f.settle(t)
}

// Rules run as the system: a wait on a platform problem is satisfied
// whoever created the rule and whatever became of the accounts.
func TestWaitPlatformHealthRunsAsSystem(t *testing.T) {
	f := newEngineFixture(t)
	a := f.rule(t, RunQueued, false, pressTrigger, ``,
		`{"type":"wait","until":{"type":"health","kind":"plugin_down"},"timeout_seconds":600},`+fanOn)
	f.demote(t)
	f.press(t, "press")
	f.waitTimers(t, 1)
	f.clock.Advance(time.Minute)
	f.pluginDown(t)
	tr := f.waitTraces(t, a.ID, 1)
	if tr[0].Result != ResultOK {
		t.Fatalf("result %s %q: %s", tr[0].Result, tr[0].Error, tr[0].Steps)
	}
	for _, s := range steps(t, tr[0]) {
		if s.Result == StepRefused {
			t.Fatalf("refused step %+v", s)
		}
	}
	if got := f.sim.taken(); len(got) != 1 {
		t.Fatalf("calls %v", got)
	}
}

// A trigger on platform problems fires for every occurrence, with the rule
// created by anybody and after the administrator was demoted (no owner
// decides about it; no refusal traces, no throttling).
func TestPlatformHealthTriggerFires(t *testing.T) {
	f := newEngineFixture(t)
	a := f.rule(t, RunQueued, false, `{"type":"health","kind":"mass_outage","plugin_id":"sim"}`, ``, `{"type":"stop"}`)
	f.demote(t)
	outage := func() {
		f.bus.Publish(events.Event{Kind: events.KindHealth, Payload: health.MassOutage{PluginID: "sim", Unavailable: 5, Total: 6}})
		f.settle(t)
	}
	for range 3 {
		outage()
	}
	tr := f.waitTraces(t, a.ID, 3)
	for _, x := range tr {
		if x.Result == ResultRefused {
			t.Fatalf("trace %s %q", x.Result, x.Error)
		}
	}
}

// E3: at least 3 refused runs within an hour make a rule an
// automation_refused problem; refusals recorded for an owner who was missing,
// disabled or no administrator (traces from before rules lost their owner),
// disabled and paused rules and old runs do not count. automation_failing stays
// error-only, and both skip disabled rules.
func TestRefusedRunsHealthProblem(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	refused := f.rule(t, RunQueued, false, pressTrigger, ``, fanOn)
	ownerGone := f.rule(t, RunQueued, false, pressTrigger, ``, fanOn)
	few := f.rule(t, RunQueued, false, pressTrigger, ``, fanOn)
	disabled := f.rule(t, RunQueued, false, pressTrigger, ``, fanOn)
	paused := f.rule(t, RunQueued, false, pressTrigger, ``, fanOn)
	now := f.clock.Now()
	rec := func(id, result, errText string, n int, at time.Time) {
		t.Helper()
		for range n {
			if _, err := f.svc.RecordTrace(ctx, Trace{AutomationID: id, StartedAt: at, Result: result, Error: errText}); err != nil {
				t.Fatal(err)
			}
		}
	}
	rec(refused.ID, ResultRefused, "actions[0]: "+ReasonNoRight, 2, now.Add(-10*time.Minute))
	rec(refused.ID, ResultRefused, "actions[0]: "+ReasonSecurity, 1, now.Add(-time.Minute))
	rec(ownerGone.ID, ResultRefused, ReasonOwnerMissing, 1, now.Add(-time.Minute))
	rec(ownerGone.ID, ResultRefused, ReasonOwnerDisabled, 1, now.Add(-time.Minute))
	rec(ownerGone.ID, ResultRefused, ReasonOwnerNotAdmin, 1, now.Add(-time.Minute))
	rec(few.ID, ResultRefused, ReasonPIN, 2, now.Add(-time.Minute))
	rec(few.ID, ResultRefused, ReasonPIN, 2, now.Add(-2*time.Hour))
	rec(few.ID, ResultError, "actions[0]: error", 3, now.Add(-time.Minute))
	rec(disabled.ID, ResultRefused, ReasonNoRight, 3, now.Add(-time.Minute))
	rec(disabled.ID, ResultError, ReasonError, 3, now.Add(-time.Minute))
	rec(paused.ID, ResultRefused, ReasonNoRight, 3, now.Add(-time.Minute))
	if _, err := f.svc.SetEnabled(ctx, disabled.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.SetPaused(ctx, paused.ID, PausedFlapping, f.caps["fan"]); err != nil {
		t.Fatal(err)
	}

	ps := f.problems(t)
	p, ok := problemOf(ps, KindAutomationRefused)
	if !ok || !slices.Equal(problemIDs(t, p), []string{refused.ID}) || p.Severity != health.SeverityProblem || p.IsDevice() {
		t.Fatalf("refused problem: %+v ok=%v", p, ok)
	}
	if runs, _ := p.Detail["runs"].(map[string]int); runs[refused.ID] != 3 {
		t.Fatalf("runs %v", p.Detail["runs"])
	}
	fp, ok := problemOf(ps, KindAutomationFailing)
	if !ok || !slices.Equal(problemIDs(t, fp), []string{few.ID}) {
		t.Fatalf("failing problem: %+v ok=%v", fp, ok)
	}
}

// E4: the location is cached and reloaded only after a location setting
// changed.
func TestSettingsGeoCached(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	st := settings.New(f.db)
	RegisterSettings(st)
	geo := SettingsGeo(st)
	g1, g2 := geo(), geo()
	if g1.Set || g1.Loc != nil || g2 != g1 {
		t.Fatalf("defaults %+v %+v", g1, g2)
	}
	if err := st.Set(ctx, SettingTimezone, "Europe/Berlin"); err != nil {
		t.Fatal(err)
	}
	if err := st.Set(ctx, SettingLatitude, 50.9); err != nil {
		t.Fatal(err)
	}
	g3 := geo()
	if g3.Loc == nil || g3.Loc.String() != "Europe/Berlin" || !g3.Set || g3.Lat != 50.9 {
		t.Fatalf("after change %+v", g3)
	}
	if g4 := geo(); g4.Loc != g3.Loc {
		t.Fatal("location loaded again without a change")
	}
}

// E4: only time windows, weekdays and sun leaves read the location, and the
// health check reads it once, not per rule.
func TestGeoReadOnlyWhenNeeded(t *testing.T) {
	f := newEngineFixture(t)
	var calls atomic.Int64
	f.eng.Close()
	eng := NewEngine(EngineDeps{Store: f.svc, Devices: f.reg, Bus: f.bus, Helpers: f.help,
		Notifier: f.notes, Clock: f.clock, Location: time.UTC,
		Geo: func() Geo { calls.Add(1); return Geo{} }})
	f.mu.Lock()
	f.eng = eng
	f.mu.Unlock()
	eng.onEvent = func(ev events.Event) {
		if b, ok := ev.Payload.(barrier); ok {
			f.mu.Lock()
			ch := f.barriers[b.n]
			f.mu.Unlock()
			close(ch)
		}
	}
	if err := eng.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(eng.Close)
	a := f.rule(t, RunQueued, false, pressTrigger, `{"type":"state","capability_id":"$sensor","to":"on"}`, fanOn)
	for range 2 {
		f.rule(t, RunQueued, false, pressTrigger, ``, fanOn)
	}
	calls.Store(0)
	f.press(t, "press")
	if tr := f.waitTraces(t, a.ID, 1); tr[0].Result != ResultOK {
		t.Fatalf("result %s %s", tr[0].Result, tr[0].Error)
	}
	f.eng.runs.Wait()
	if n := calls.Load(); n != 0 {
		t.Fatalf("state condition read the location %d times", n)
	}
	eng.Problems(context.Background())
	if n := calls.Load(); n != 1 {
		t.Fatalf("health check read the location %d times", n)
	}
}

// lockLeaves lets people command the leaves of group at different times:
// the second leaf first (its lock ends earlier), then the first one 30
// minutes later. It returns the leaves.
func lockLeaves(t *testing.T, f *engineFixture, group string) []string {
	t.Helper()
	leaves, err := f.reg.LeafCapabilities(context.Background(), group)
	if err != nil || len(leaves) != 2 {
		t.Fatalf("leaves %v %v", leaves, err)
	}
	annaCommands(t, f, leaves[1], "turn_off")
	f.settle(t)
	f.clock.Advance(30 * time.Minute)
	annaCommands(t, f, leaves[0], "turn_off")
	f.settle(t)
	f.sim.taken()
	return leaves
}

// E5: a group whose members are all locked waits for the earliest lock,
// whatever the members' order.
func TestGroupLockWaitsForEarliest(t *testing.T) {
	f := newEngineFixture(t)
	group := groupOf(t, f, "lamp", "fan")
	groupOn := `{"type":"command","capability_id":"` + group + `","name":"turn_on"}`
	f.report(t, "sensor", `{"on":false}`)
	sr := f.stateRule(t, sensorOn, groupOn, "", 0, &Override{Kind: OverrideMinutes, Value: 120})
	start := f.clock.Now()
	leaves := lockLeaves(t, f, group)
	f.report(t, "sensor", `{"on":true}`)
	f.stateIdle(t, sr.ID)
	wantCalls(t, f.sim.taken())
	s := wantLockedTrace(t, f, sr.ID)
	want := start.Add(120 * time.Minute).UTC().Format(time.RFC3339)
	if v, _ := s.Value.(map[string]any); v["until"] != want || v["capability_id"] != leaves[1] {
		t.Fatalf("lock %v, want until %s on %s", s.Value, want, leaves[1])
	}
	// The earlier lock ends 90 minutes after the second command.
	f.clock.Advance(89 * time.Minute)
	f.stateIdle(t, sr.ID)
	wantCalls(t, f.sim.taken())
	f.clock.Advance(2 * time.Minute)
	f.stateIdle(t, sr.ID)
	ext := map[string]string{f.caps["lamp"]: "lamp", f.caps["fan"]: "fan"}
	wantCalls(t, f.sim.taken(), ext[leaves[1]]+":turn_on")
}

// Cheap item: a mode lock ends at the 24 h cap even if the mode never
// changes; the state rule wakes up for it.
func TestModeLockCapWakesStateRule(t *testing.T) {
	ctx := context.Background()
	f := newEngineFixture(t)
	m, err := f.help.CreateMode(ctx, "Nacht", "switch", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	f.settle(t)
	sr := f.stateRule(t, sensorOn, lampOn, lampOff, 0, &Override{Kind: OverrideUntilMode, Value: m.ID})
	f.sim.taken()
	annaCommands(t, f, f.caps["lamp"], "turn_off")
	f.settle(t)
	f.sim.taken()
	toggleSensor(t, f, sr.ID)
	wantCalls(t, f.sim.taken())
	wantLockedTrace(t, f, sr.ID)
	if !f.eng.LockedRules()[sr.ID] {
		t.Fatal("locked rule not reported (U1)")
	}
	f.clock.Advance(23*time.Hour + 59*time.Minute)
	f.stateIdle(t, sr.ID)
	wantCalls(t, f.sim.taken())
	f.clock.Advance(time.Minute)
	f.stateIdle(t, sr.ID)
	wantCalls(t, f.sim.taken(), "lamp:turn_on")
	if f.eng.LockedRules()[sr.ID] {
		t.Fatal("rule still reported locked after the lock ended")
	}
}

// The trace of a group command names the members left out for a manual
// override (rules see everything, so none is hidden).
func TestExcludedMembersNamedInTrace(t *testing.T) {
	f := newEngineFixture(t)
	group := groupOf(t, f, "lamp", "fan")
	a := f.ruleFor(t, pressTrigger, ``, `{"type":"command","capability_id":"`+group+`","name":"turn_on"}`)
	annaCommands(t, f, f.caps["fan"], "turn_off")
	f.settle(t)
	f.sim.taken()
	f.press(t, "press")
	tr := f.waitTraces(t, a.ID, 1)[0]
	s := stepAt(t, tr, "actions[0]")
	v, _ := s.Value.(map[string]any)
	if fmt.Sprint(v["excluded"]) != "["+f.caps["fan"]+"]" || v["excluded_hidden"] != nil {
		t.Fatalf("excluded members in the trace: %s", tr.Steps)
	}
	wantCalls(t, f.sim.taken(), "lamp:turn_on")
}

// Device health of a capability that is not visible (a disabled device) is
// skipped without a trace; one that is visible fires.
func TestDeviceHealthSkippedForDisabledDevice(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	if err := f.reg.UpsertFromPlugin(ctx, "sim", devices.PluginDevice{ExternalID: "dev2", Name: "Aussen",
		Capabilities: []devices.PluginCapability{{ExternalID: "away", Key: "away", Name: "Fenster", Type: devices.CapBinarySensor}}}); err != nil {
		t.Fatal(err)
	}
	away, err := f.reg.CapabilityBySource(ctx, "sim", "away")
	if err != nil {
		t.Fatal(err)
	}
	var dev string
	if err := f.db.QueryRow(`SELECT device_id FROM capabilities WHERE id = ?`, away).Scan(&dev); err != nil {
		t.Fatal(err)
	}
	off := true
	if err := f.reg.UpdateDevice(ctx, dev, devices.DevicePatch{Disabled: &off}); err != nil {
		t.Fatal(err)
	}
	f.settle(t)
	a := f.rule(t, RunQueued, false, `{"type":"health","kind":"unavailable"}`, ``, `{"type":"stop"}`)
	unavailable := func(capID string) {
		f.bus.Publish(events.Event{Kind: events.KindHealth, Payload: devices.HealthEvent{Problem: "unavailable", CapabilityID: capID}})
		f.settle(t)
	}
	for range 2 { // a miss and a cached decision
		unavailable(away)
		f.eng.bg.Wait()
	}
	if n := len(f.traces(t, a.ID)); n != 0 {
		t.Fatalf("%d traces for a capability of a disabled device", n)
	}
	unavailable(f.caps["lamp"])
	tr := f.waitTraces(t, a.ID, 1)
	var trig TriggerInfo
	if err := json.Unmarshal(tr[0].Trigger, &trig); err != nil || trig.CapabilityID != f.caps["lamp"] {
		t.Fatalf("trigger %s", tr[0].Trigger)
	}
}
