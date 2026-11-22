package automations

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"smarthome/internal/health"
	"smarthome/internal/policy"
)

func problemOf(ps []health.Problem, kind string) (health.Problem, bool) {
	for _, p := range ps {
		if p.Kind == kind {
			return p, true
		}
	}
	return health.Problem{}, false
}

func problemIDs(t *testing.T, p health.Problem) []string {
	t.Helper()
	ids, _ := p.Detail["automation_ids"].([]string)
	return ids
}

func (f *engineFixture) problems(t *testing.T) []health.Problem {
	t.Helper()
	return f.eng.Problems(context.Background())
}

func (f *engineFixture) defaultsInput() DefaultsInput {
	return DefaultsInput{OwnerUserID: f.owner.UserID, Locale: "de", Capabilities: []DefaultCap{
		{ID: f.caps["sensor"], DisplayType: "water"}, {ID: f.caps["lamp"], DisplayType: "light"},
		{ID: f.caps["lock"], DisplayType: "door"}}}
}

func (f *engineFixture) names(t *testing.T) []string {
	t.Helper()
	list, err := f.svc.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, a := range list {
		if a.Enabled || a.OwnerUserID != f.owner.UserID {
			t.Fatalf("default %q must be disabled and owned by the given owner: %+v", a.Name, a)
		}
		out = append(out, a.Name)
	}
	slices.Sort(out)
	return out
}

func TestDefaultsCreatedOnceDisabled(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()

	// Without devices only the health based defaults can exist.
	in := f.defaultsInput()
	none := in
	none.Capabilities = nil
	if err := f.svc.EnsureDefaults(ctx, none); err != nil {
		t.Fatal(err)
	}
	if got := f.names(t); len(got) != 3 {
		t.Fatalf("without devices: %v", got)
	}
	// The device-bound ones follow once such devices exist.
	if err := f.svc.EnsureDefaults(ctx, in); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.EnsureDefaults(ctx, in); err != nil {
		t.Fatal(err)
	}
	if got := f.names(t); len(got) != 5 {
		t.Fatalf("after devices: %v", got)
	}

	// The water leak rule is critical, goes to the administrators and
	// names the sensor.
	list, _ := f.svc.List(ctx)
	for _, a := range list {
		if a.Name != "Wasserleck" {
			continue
		}
		var d EventDefinition
		if err := json.Unmarshal(a.Definition, &d); err != nil {
			t.Fatal(err)
		}
		n := d.Actions[0]
		if n.Level != LevelCritical || n.Recipients == nil || !n.Recipients.Admins ||
			len(d.Triggers) != 1 || d.Triggers[0].CapabilityID != f.caps["sensor"] {
			t.Fatalf("water leak rule: %+v", d)
		}
	}

	// A deleted default stays deleted across "restarts".
	for _, a := range list {
		if err := f.svc.Delete(ctx, a.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.svc.EnsureDefaults(ctx, in); err != nil {
		t.Fatal(err)
	}
	if got := f.names(t); len(got) != 0 {
		t.Fatalf("resurrected: %v", got)
	}
	// No owner: nothing happens.
	if err := f.svc.EnsureDefaults(ctx, DefaultsInput{}); err != nil {
		t.Fatal(err)
	}
}

// annaRule stores an enabled rule owned by a fresh user.
func (f *engineFixture) annaRule(t *testing.T, trigger string) (Automation, policy.Actor) {
	t.Helper()
	anna := f.user(t, "anna")
	f.grant(t, anna, policy.TargetAll, "", policy.LevelControl)
	def := strings.NewReplacer("$lamp", f.caps["lamp"], "$button", f.caps["button"], "$sensor", f.caps["sensor"]).
		Replace(eventDef(trigger, ``, `{"type":"command","capability_id":"$lamp","name":"turn_on"}`))
	a, err := f.svc.Create(context.Background(), NewRule{Name: "Annas Regel", Kind: KindEvent, Enabled: true,
		OwnerUserID: anna.UserID, Definition: json.RawMessage(def)})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.eng.Reload(context.Background(), a.ID); err != nil {
		t.Fatal(err)
	}
	return a, anna
}

// Review Focus 2: a deleted or disabled owner is a health problem naming
// the rule; the rule does not run (refused, see TestOwnerWithoutRightRefused)
// and resumes with the owner enabled again or a new owner.
func TestOwnerGoneHealthProblem(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	a, anna := f.annaRule(t, pressTriggerFor)
	if _, ok := problemOf(f.problems(t), KindAutomationOwnerMissing); ok {
		t.Fatal("problem without a cause")
	}

	// Disabled owner: problem, and the rule does not act.
	u, err := f.ident.GetUser(ctx, anna.UserID)
	if err != nil {
		t.Fatal(err)
	}
	u.Disabled = true
	if err := f.ident.UpdateUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	p, ok := problemOf(f.problems(t), KindAutomationOwnerMissing)
	if !ok || !slices.Equal(problemIDs(t, p), []string{a.ID}) || p.Severity != health.SeverityProblem || p.IsDevice() {
		t.Fatalf("problem: %+v ok=%v", p, ok)
	}
	f.press(t, "press")
	tr := f.waitTraces(t, a.ID, 1)
	if tr[0].Result != ResultRefused || tr[0].Error != ReasonOwnerDisabled {
		t.Fatalf("run with disabled owner: %s %q", tr[0].Result, tr[0].Error)
	}
	wantCalls(t, f.sim.taken())

	// Enabled again: the problem clears and the rule runs.
	u.Disabled = false
	if err := f.ident.UpdateUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	if _, ok := problemOf(f.problems(t), KindAutomationOwnerMissing); ok {
		t.Fatal("problem after the owner was enabled")
	}
	f.press(t, "press")
	tr = f.waitTraces(t, a.ID, 2)
	if tr[1].Result != ResultOK {
		t.Fatalf("run with enabled owner: %s %q", tr[1].Result, tr[1].Error)
	}
	f.sim.taken()

	// Deleted owner: problem; a new owner (Patch.OwnerUserID) resolves it.
	if err := f.ident.DeleteUser(ctx, anna.UserID); err != nil {
		t.Fatal(err)
	}
	if p, ok := problemOf(f.problems(t), KindAutomationOwnerMissing); !ok || !slices.Equal(problemIDs(t, p), []string{a.ID}) {
		t.Fatalf("deleted owner: %+v ok=%v", p, ok)
	}
	cur, err := f.svc.Get(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	owner := f.owner.UserID
	if _, err := f.svc.Update(ctx, a.ID, cur.Revision, Patch{OwnerUserID: &owner}); err != nil {
		t.Fatal(err)
	}
	if _, ok := problemOf(f.problems(t), KindAutomationOwnerMissing); ok {
		t.Fatal("problem after reassigning the owner")
	}
	// A disabled rule is nobody's problem.
	if _, err := f.svc.SetEnabled(ctx, a.ID, false); err != nil {
		t.Fatal(err)
	}
}

const pressTriggerFor = `{"type":"event","capability_id":"$button","events":["press"]}`

func TestBrokenReferenceProblem(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	a, _ := f.annaRule(t, `{"type":"state","capability_id":"$sensor","to":"on"}`)
	if _, ok := problemOf(f.problems(t), KindAutomationBrokenReference); ok {
		t.Fatal("problem without a cause")
	}
	devs, err := f.reg.ListDevices(ctx)
	if err != nil || len(devs) == 0 {
		t.Fatal(err)
	}
	var sensorDev string
	for _, d := range devs {
		for _, c := range d.Capabilities {
			if c.ID == f.caps["sensor"] {
				sensorDev = d.ID
			}
		}
	}
	if err := f.reg.DeleteDevice(ctx, sensorDev); err != nil {
		t.Fatal(err)
	}
	p, ok := problemOf(f.problems(t), KindAutomationBrokenReference)
	if !ok || !slices.Equal(problemIDs(t, p), []string{a.ID}) || p.IsDevice() {
		t.Fatalf("problem: %+v ok=%v", p, ok)
	}
	// No names in the problem.
	if _, has := p.Detail["name"]; has {
		t.Fatalf("detail leaks: %+v", p.Detail)
	}
	if _, err := f.svc.SetEnabled(ctx, a.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, ok := problemOf(f.problems(t), KindAutomationBrokenReference); ok {
		t.Fatal("a disabled rule is reported")
	}
}

func TestFailingRuleProblem(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	a, _ := f.annaRule(t, pressTriggerFor)
	rec := func(result string, ago time.Duration) {
		t.Helper()
		at := f.clock.Now().Add(-ago)
		if _, err := f.svc.RecordTrace(ctx, Trace{AutomationID: a.ID, StartedAt: at, FinishedAt: &at, Trigger: json.RawMessage(`{}`),
			Steps: json.RawMessage(`[]`), Result: result}); err != nil {
			t.Fatal(err)
		}
	}
	rec(ResultError, 10*time.Minute)
	rec(ResultError, 20*time.Minute)
	rec(ResultRefused, 5*time.Minute) // not a failure
	rec(ResultError, 2*time.Hour)     // outside the window
	if _, ok := problemOf(f.problems(t), KindAutomationFailing); ok {
		t.Fatal("two failures are no problem")
	}
	rec(ResultError, 30*time.Minute)
	p, ok := problemOf(f.problems(t), KindAutomationFailing)
	if !ok || !slices.Equal(problemIDs(t, p), []string{a.ID}) {
		t.Fatalf("problem: %+v ok=%v", p, ok)
	}
	// The failures age out of the window.
	f.clock.Advance(FailingWindow)
	if _, ok := problemOf(f.problems(t), KindAutomationFailing); ok {
		t.Fatal("problem after the window passed")
	}
}

func TestNoLocationProblem(t *testing.T) {
	f := newEngineFixture(t)
	a, _ := f.annaRule(t, `{"type":"sun","event":"sunset"}`)
	p, ok := problemOf(f.problems(t), KindAutomationNoLocation)
	if !ok || !slices.Equal(problemIDs(t, p), []string{a.ID}) {
		t.Fatalf("problem: %+v ok=%v", p, ok)
	}
	f.eng.deps.Geo = func() Geo { return Geo{Lat: 52, Lon: 13, Set: true, Loc: time.UTC} }
	if _, ok := problemOf(f.problems(t), KindAutomationNoLocation); ok {
		t.Fatal("problem with a location")
	}
}

func TestEventsDroppedProblem(t *testing.T) {
	f := newEngineFixture(t)
	if _, ok := problemOf(f.problems(t), KindAutomationEventsDropped); ok {
		t.Fatal("problem without drops")
	}
	// Simulate the bus counter moving.
	now := f.clock.Now()
	f.eng.dropMu.Lock()
	f.eng.dropLast, f.eng.dropSince, f.eng.dropTotal = now, now, 5
	f.eng.dropMu.Unlock()
	if p, ok := problemOf(f.problems(t), KindAutomationEventsDropped); !ok || p.Since != now {
		t.Fatalf("problem: %+v ok=%v", p, ok)
	}
	f.clock.Advance(droppedWindow)
	if _, ok := problemOf(f.problems(t), KindAutomationEventsDropped); ok {
		t.Fatal("problem after a quiet hour")
	}
}
