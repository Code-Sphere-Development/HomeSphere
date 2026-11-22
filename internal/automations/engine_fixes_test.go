package automations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/events"
	"smarthome/internal/health"
	"smarthome/internal/identity"
	"smarthome/internal/policy"
	"smarthome/internal/settings"
)

// ruleFor stores an enabled event rule owned by owner and loads it.
func (f *engineFixture) ruleFor(t *testing.T, owner policy.Actor, triggers, conditions, actions string) Automation {
	t.Helper()
	a, err := f.svc.Create(context.Background(), NewRule{Name: "Regel", Kind: KindEvent, Enabled: true, OwnerUserID: owner.UserID,
		RunMode: RunQueued, Definition: json.RawMessage(f.subst(eventDef(triggers, conditions, actions)))})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.eng.Reload(context.Background(), a.ID); err != nil {
		t.Fatal(err)
	}
	return a
}

// demote takes the administrator right from the fixture's owner (another
// administrator exists, so the owner is not the last one).
func (f *engineFixture) demote(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	f.adminUser(t, fmt.Sprintf("second%d", time.Now().UnixNano()))
	u, err := f.ident.GetUser(ctx, f.owner.UserID)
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

// E1: a wait on a platform problem of a rule whose owner was demoted ends
// the run refused at the first matching occurrence; further occurrences
// add no steps.
func TestWaitPlatformHealthRefusalEndsRun(t *testing.T) {
	f := newEngineFixture(t)
	a := f.rule(t, RunQueued, false, pressTrigger, ``,
		`{"type":"wait","until":{"type":"health","kind":"plugin_down"},"timeout_seconds":600},`+fanOn)
	f.demote(t)
	f.press(t, "press")
	f.waitTimers(t, 1)
	f.clock.Advance(time.Minute)
	f.pluginDown(t)
	f.pluginDown(t)
	tr := f.waitTraces(t, a.ID, 1)
	refused := 0
	for _, s := range steps(t, tr[0]) {
		if s.Result == StepRefused {
			refused++
			if s.Reason != ReasonOwnerNotAdmin || s.Path != "actions[0]" {
				t.Fatalf("refused step %+v", s)
			}
		}
	}
	if refused != 1 || tr[0].Result != ResultRefused {
		t.Fatalf("result %s, %d refused steps: %s", tr[0].Result, refused, tr[0].Steps)
	}
	wantCalls(t, f.sim.taken())
}

// E2: platform health is decided from the owner cache. A miss fails
// closed and refills in the background; "user:<id>" invalidates one entry,
// "role:" clears all.
func TestOwnerCacheFailsClosedAndRefills(t *testing.T) {
	f := newEngineFixture(t)
	a := f.rule(t, RunQueued, false, `{"type":"health","kind":"mass_outage","plugin_id":"sim"}`, ``, `{"type":"stop"}`)
	if !f.eng.ownerReadsPlatform(a) {
		t.Fatal("cache not filled when the rule was loaded")
	}
	f.eng.clearOwners()
	if f.eng.ownerReadsPlatform(a) {
		t.Fatal("a miss must fail closed")
	}
	waitFor(t, "refill", func() bool { return f.eng.ownerReadsPlatform(a) })

	cached := func() bool {
		f.eng.owners.mu.Lock()
		defer f.eng.owners.mu.Unlock()
		_, ok := f.eng.owners.m[f.owner.UserID]
		return ok
	}
	f.bus.Publish(events.Event{Kind: events.KindPolicyChanged, Payload: "role:any"})
	f.settle(t)
	if cached() {
		t.Fatal("role change did not clear the cache")
	}
	if _, err := f.eng.ownerLookup(context.Background(), f.owner.UserID); err != nil {
		t.Fatal(err)
	}

	f.demote(t) // publishes user:<owner>
	waitFor(t, "demotion seen", func() bool {
		info, ok := f.eng.ownerCached(f.owner.UserID)
		return ok && !info.readsPlatform()
	})
}

// E2: refused platform health occurrences are traced at most once per rule
// and trigger per 10 minutes.
func TestRefusedHealthTraceThrottled(t *testing.T) {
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
	tr := f.waitTraces(t, a.ID, 1)
	if tr[0].Result != ResultRefused || tr[0].Error != ReasonOwnerNotAdmin {
		t.Fatalf("trace %s %q", tr[0].Result, tr[0].Error)
	}
	f.clock.Advance(9 * time.Minute)
	outage()
	time.Sleep(50 * time.Millisecond)
	if n := len(f.traces(t, a.ID)); n != 1 {
		t.Fatalf("%d traces within the throttle window", n)
	}
	f.clock.Advance(time.Minute)
	outage()
	f.waitTraces(t, a.ID, 2)
}

// failingUsers is a user lookup that fails for every user.
type failingUsers struct{ err error }

func (u failingUsers) GetSubject(context.Context, string) (policy.Subject, error) {
	return policy.Subject{}, u.err
}

// Cheap item: a transient lookup failure is no missing owner, neither for
// a run (reason error) nor for the health problem.
func TestOwnerLookupErrorIsNotOwnerMissing(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	a := f.rule(t, RunQueued, false, pressTrigger, ``, fanOn)

	broken := NewEngine(EngineDeps{Store: f.svc, Devices: f.reg, Bus: f.bus, Helpers: f.help,
		Users: failingUsers{errors.New("database is locked")}, Clock: f.clock, Location: time.UTC})
	if _, ok := problemOf(broken.Problems(ctx), KindAutomationOwnerMissing); ok {
		t.Fatal("transient error raised owner_missing")
	}
	if _, reason, err := broken.ownerActor(ctx, a); err == nil || reason != ReasonError {
		t.Fatalf("transient error: reason %q err %v", reason, err)
	}

	gone := NewEngine(EngineDeps{Store: f.svc, Devices: f.reg, Bus: f.bus, Helpers: f.help,
		Users: failingUsers{identity.ErrNotFound}, Clock: f.clock, Location: time.UTC})
	if p, ok := problemOf(gone.Problems(ctx), KindAutomationOwnerMissing); !ok || !slices.Equal(problemIDs(t, p), []string{a.ID}) {
		t.Fatalf("missing owner: %+v ok=%v", p, ok)
	}
	if _, reason, _ := gone.ownerActor(ctx, a); reason != ReasonOwnerMissing {
		t.Fatalf("missing owner: reason %q", reason)
	}
}

// E3: at least 3 refused runs within an hour make a rule an
// automation_refused problem; refusals for a missing owner, disabled and
// paused rules and old runs do not count. automation_failing stays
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
	rec(ownerGone.ID, ResultRefused, ReasonOwnerMissing, 3, now.Add(-time.Minute))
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
		Users: policy.NewIdentityLookup(f.ident), Notifier: f.notes, Clock: f.clock, Location: time.UTC,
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

// Cheap item: the trace of a group command names only the excluded members
// the owner may see; the others are counted.
func TestExcludedMembersHiddenFromTrace(t *testing.T) {
	f := newEngineFixture(t)
	group := groupOf(t, f, "lamp", "fan")
	bob := f.user(t, "bob")
	f.grant(t, bob, policy.TargetCapability, f.caps["lamp"], policy.LevelControl)
	f.grant(t, bob, policy.TargetCapability, f.caps["button"], policy.LevelView)
	a := f.ruleFor(t, bob, pressTrigger, ``, `{"type":"command","capability_id":"`+group+`","name":"turn_on"}`)
	annaCommands(t, f, f.caps["fan"], "turn_off")
	f.settle(t)
	f.sim.taken()
	f.press(t, "press")
	tr := f.waitTraces(t, a.ID, 1)[0]
	s := stepAt(t, tr, "actions[0]")
	v, _ := s.Value.(map[string]any)
	if strings.Contains(string(tr.Steps), f.caps["fan"]) || fmt.Sprint(v["excluded"]) != "[]" || v["excluded_hidden"] != float64(1) {
		t.Fatalf("trace reveals a hidden member: %s", tr.Steps)
	}
	wantCalls(t, f.sim.taken(), "lamp:turn_on")
}

// Cheap item: a wait for an event counts only occurrences on capabilities
// the owner may see at that time.
func TestWaitEventRechecksView(t *testing.T) {
	f := newEngineFixture(t)
	bob := f.user(t, "bob")
	f.grant(t, bob, policy.TargetCapability, f.caps["lamp"], policy.LevelControl)
	g := f.grant(t, bob, policy.TargetCapability, f.caps["button"], policy.LevelView)
	a := f.ruleFor(t, bob, `{"type":"state","capability_id":"$lamp","to":"on"}`, ``,
		`{"type":"wait","until":{"type":"event","capability_id":"$button","events":["press"]},"timeout_seconds":60,"continue_on_timeout":false}`)
	f.report(t, "lamp", `{"on":true}`)
	f.waitTimers(t, 1)
	if err := f.pst.Delete(context.Background(), g.ID); err != nil {
		t.Fatal(err)
	}
	f.settle(t)
	waitFor(t, "grant revoked", func() bool {
		lv, err := f.reg.CapabilityLevel(context.Background(), bob, f.caps["button"])
		return err == nil && lv == policy.LevelNone
	})
	f.press(t, "press")
	time.Sleep(50 * time.Millisecond)
	f.clock.Advance(time.Minute)
	tr := f.waitTraces(t, a.ID, 1)[0]
	if tr.Result != ResultTimeout {
		t.Fatalf("wait satisfied by an occurrence the owner cannot see: %s %s", tr.Result, tr.Steps)
	}
}

// Cheap item: device health of a capability the owner cannot see is
// skipped without a trace; one the owner sees fires.
func TestDeviceHealthSkippedWithoutView(t *testing.T) {
	f := newEngineFixture(t)
	bob := f.user(t, "bob")
	f.grant(t, bob, policy.TargetCapability, f.caps["lamp"], policy.LevelView)
	a := f.ruleFor(t, bob, `{"type":"health","kind":"unavailable"}`, ``, `{"type":"stop"}`)
	unavailable := func(ext string) {
		f.bus.Publish(events.Event{Kind: events.KindHealth, Payload: devices.HealthEvent{Problem: "unavailable", CapabilityID: f.caps[ext]}})
		f.settle(t)
	}
	for range 2 { // a miss and a cached decision
		unavailable("fan")
		f.eng.bg.Wait()
	}
	if n := len(f.traces(t, a.ID)); n != 0 {
		t.Fatalf("%d traces for a capability the owner cannot see", n)
	}
	unavailable("lamp")
	tr := f.waitTraces(t, a.ID, 1)
	var trig TriggerInfo
	if err := json.Unmarshal(tr[0].Trigger, &trig); err != nil || trig.CapabilityID != f.caps["lamp"] {
		t.Fatalf("trigger %s", tr[0].Trigger)
	}
}

// E2 follow-up: after a role change (or lost events) cleared the owner
// cache, a platform health occurrence of an administrator's rule is decided
// in the background and runs; it is neither lost nor refused.
func TestPlatformHealthAfterCacheClearRuns(t *testing.T) {
	f := newEngineFixture(t)
	a := f.rule(t, RunQueued, false, `{"type":"health","kind":"mass_outage","plugin_id":"sim"}`, ``, `{"type":"stop"}`)
	for i := range 2 {
		if i == 0 {
			f.bus.Publish(events.Event{Kind: events.KindPolicyChanged, Payload: "role:any"})
		} else {
			f.eng.clearOwners() // as on lost bus events
		}
		f.bus.Publish(events.Event{Kind: events.KindHealth, Payload: health.MassOutage{PluginID: "sim", Unavailable: 5, Total: 6}})
		f.settle(t)
		tr := f.waitTraces(t, a.ID, i+1)
		if tr[i].Result != ResultOK {
			t.Fatalf("run %d after a cache clear: %s %q", i, tr[i].Result, tr[i].Error)
		}
	}
	// A demoted owner whose entry is not cached is still refused.
	f.demote(t)
	f.eng.clearOwners()
	f.bus.Publish(events.Event{Kind: events.KindHealth, Payload: health.MassOutage{PluginID: "sim", Unavailable: 5, Total: 6}})
	f.settle(t)
	if tr := f.waitTraces(t, a.ID, 3); tr[2].Result != ResultRefused || tr[2].Error != ReasonOwnerNotAdmin {
		t.Fatalf("demoted owner: %s %q", tr[2].Result, tr[2].Error)
	}
}

// Invalidating one owner does not discard another owner's fill in flight.
func TestInvalidateOwnerKeepsOtherFills(t *testing.T) {
	f := newEngineFixture(t)
	c := &f.eng.owners
	c.mu.Lock()
	gen, ugen := c.gen, c.userGen[f.owner.UserID]
	c.mu.Unlock()
	f.eng.invalidateOwner("someone-else")
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gen != gen || c.userGen[f.owner.UserID] != ugen {
		t.Fatal("invalidating another user made this owner's fill stale")
	}
}
