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
	f.settle(t) // the engine's owner cache follows the account change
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
	f.settle(t) // the engine's owner cache follows the account change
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
	f.settle(t) // the engine's owner cache follows the account change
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

// The owner of a state rule is enabled again: the rule converges its target
// without any change of its condition.
func TestStateRuleResumesWhenOwnerEnabled(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	anna := f.user(t, "anna")
	f.grant(t, anna, policy.TargetAll, "", policy.LevelControl)
	u, err := f.ident.GetUser(ctx, anna.UserID)
	if err != nil {
		t.Fatal(err)
	}
	u.Disabled = true
	if err := f.ident.UpdateUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	def := f.subst(`{"version":1,"condition":` + sensorOn + `,"target":` + lampOn + `,"else_target":null,"delay_seconds":0}`)
	a, err := f.svc.Create(ctx, NewRule{Name: "Zustand", Kind: KindState, Enabled: true, OwnerUserID: anna.UserID,
		Definition: json.RawMessage(def)})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.eng.Reload(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	f.stateIdle(t, a.ID)
	wantCalls(t, f.sim.taken())
	if _, ok := problemOf(f.problems(t), KindAutomationOwnerMissing); !ok {
		t.Fatal("no owner problem")
	}
	u.Disabled = false
	if err := f.ident.UpdateUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "target commanded", func() bool { return len(f.sim.taken()) > 0 })
}

func TestDefaultsFollowNewSensors(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	var changed []string
	in := f.defaultsInput()
	in.OnChange = func(_ context.Context, id string) { changed = append(changed, id) }
	f.eng.deps.WaterSensors = func(context.Context) []string { return []string{f.caps["sensor"], f.caps["fan"]} }
	if err := f.svc.EnsureDefaults(ctx, in); err != nil {
		t.Fatal(err)
	}
	waterID, _, _, _ := f.svc.DefaultRule(ctx, DefaultWaterLeak)
	triggers := func() []string {
		a, err := f.svc.Get(ctx, waterID)
		if err != nil {
			t.Fatal(err)
		}
		var d EventDefinition
		_ = json.Unmarshal(a.Definition, &d)
		var out []string
		for _, tr := range d.Triggers {
			out = append(out, tr.CapabilityID)
		}
		return out
	}
	if len(triggers()) != 1 {
		t.Fatalf("triggers %v", triggers())
	}

	// A new sensor: the unmodified default grows, more than once.
	in.Capabilities = append(in.Capabilities, DefaultCap{ID: f.caps["fan"], DisplayType: "water"})
	for i := 0; i < 2; i++ {
		if err := f.svc.EnsureDefaults(ctx, in); err != nil {
			t.Fatal(err)
		}
	}
	if got := triggers(); len(got) != 2 || len(changed) != 1 || changed[0] != waterID {
		t.Fatalf("extended: %v changed %v", got, changed)
	}
	if _, ok := problemOf(f.problems(t), KindAutomationSensorUncovered); ok {
		t.Fatal("problem although the default covers every sensor")
	}

	// The user modifies the default: it is not touched any more and the
	// uncovered sensor is reported.
	if _, err := f.svc.SetEnabled(ctx, waterID, true); err != nil {
		t.Fatal(err)
	}
	a, _ := f.svc.Get(ctx, waterID)
	name := "Mein Wasserleck"
	if _, err := f.svc.Update(ctx, waterID, a.Revision, Patch{Name: &name}); err != nil {
		t.Fatal(err)
	}
	in.Capabilities = append(in.Capabilities, DefaultCap{ID: f.caps["lamp"], DisplayType: "water"})
	if err := f.svc.EnsureDefaults(ctx, in); err != nil {
		t.Fatal(err)
	}
	if len(triggers()) != 2 {
		t.Fatalf("a modified default was extended: %v", triggers())
	}
	f.eng.deps.WaterSensors = func(context.Context) []string {
		return []string{f.caps["sensor"], f.caps["fan"], f.caps["lamp"]}
	}
	p, ok := problemOf(f.problems(t), KindAutomationSensorUncovered)
	ids, _ := p.Detail["capability_ids"].([]string)
	if !ok || p.IsDevice() || !slices.Equal(ids, []string{f.caps["lamp"]}) {
		t.Fatalf("problem: %+v ok=%v", p, ok)
	}
	// Deleted default: still reported.
	if err := f.svc.Delete(ctx, waterID); err != nil {
		t.Fatal(err)
	}
	if p, ok := problemOf(f.problems(t), KindAutomationSensorUncovered); !ok || len(p.Detail["capability_ids"].([]string)) != 3 {
		t.Fatalf("deleted default: %+v ok=%v", p, ok)
	}
}

// The notify step of the default refers to the sensor that triggered.
func TestTriggerCapabilityInNotify(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	if err := f.svc.EnsureDefaults(ctx, f.defaultsInput()); err != nil {
		t.Fatal(err)
	}
	id, _, _, _ := f.svc.DefaultRule(ctx, DefaultWaterLeak)
	if _, err := f.svc.SetEnabled(ctx, id, true); err != nil {
		t.Fatal(err)
	}
	if err := f.eng.Reload(ctx, id); err != nil {
		t.Fatal(err)
	}
	f.report(t, "sensor", `{"on":false}`)
	f.report(t, "sensor", `{"on":true}`)
	waitFor(t, "notification", func() bool { return f.notes.count() == 1 })
	f.notes.mu.Lock()
	got := f.notes.sent[0]
	f.notes.mu.Unlock()
	if got.Level != LevelCritical || !got.Recipients.Admins || !slices.Equal(got.CapabilityIDs, []string{f.caps["sensor"]}) {
		t.Fatalf("notification %+v", got)
	}
	// The message names the device that triggered.
	if got.Body != "„Flur“ meldet Nässe." {
		t.Fatalf("body %q", got.Body)
	}
}

// {device} without a triggering device (a manual run) stays readable.
func TestDevicePlaceholderWithoutDevice(t *testing.T) {
	f := newEngineFixture(t)
	r := &runner{e: f.eng}
	msg := Notification{Title: "{device}", Body: "„{device}“ ist weg."}
	r.expandPlaceholders(context.Background(), &msg)
	if msg.Title != "?" || msg.Body != "„?“ ist weg." {
		t.Fatalf("%+v", msg)
	}
}

// With a triggering capability, {device} makes the message refer to it, so
// only recipients who may see the device get its name.
func TestDevicePlaceholderRefersToTrigger(t *testing.T) {
	f := newEngineFixture(t)
	r := &runner{e: f.eng, trig: TriggerInfo{CapabilityID: f.caps["sensor"]}}
	msg := Notification{Body: "„{device}“"}
	r.expandPlaceholders(context.Background(), &msg)
	if msg.Body != "„Flur“" || !slices.Equal(msg.CapabilityIDs, []string{f.caps["sensor"]}) {
		t.Fatalf("%+v", msg)
	}
}

// A trigger naming only a device (no capability to restrict the audience)
// gives no name.
func TestDevicePlaceholderDeviceOnly(t *testing.T) {
	f := newEngineFixture(t)
	c, err := f.reg.GetCapability(context.Background(), f.caps["sensor"])
	if err != nil {
		t.Fatal(err)
	}
	r := &runner{e: f.eng, trig: TriggerInfo{DeviceID: c.DeviceID}}
	msg := Notification{Body: "„{device}“"}
	r.expandPlaceholders(context.Background(), &msg)
	if msg.Body != "„?“" || len(msg.CapabilityIDs) != 0 {
		t.Fatalf("%+v", msg)
	}
}

// An unmodified default of an earlier version gets the text naming the
// device; a modified one is left alone.
func TestDefaultTextRefreshed(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	in := f.defaultsInput()
	if err := f.svc.EnsureDefaults(ctx, in); err != nil {
		t.Fatal(err)
	}
	body := func(id string) string {
		ruleID, _, _, _ := f.svc.DefaultRule(ctx, id)
		a, err := f.svc.Get(ctx, ruleID)
		if err != nil {
			t.Fatal(err)
		}
		var d EventDefinition
		if err := json.Unmarshal(a.Definition, &d); err != nil {
			t.Fatal(err)
		}
		return d.Actions[0].Body
	}
	// As stored by an earlier version: the old text, revision recorded.
	setOld := func(id string, record bool) {
		ruleID, _, _, _ := f.svc.DefaultRule(ctx, id)
		a, _ := f.svc.Get(ctx, ruleID)
		var d EventDefinition
		_ = json.Unmarshal(a.Definition, &d)
		d.Actions[0].Body = legacyBodies[id]["de"]
		u, err := f.svc.Update(ctx, a.ID, a.Revision, Patch{Definition: mustJSON(d)})
		if err != nil {
			t.Fatal(err)
		}
		if record {
			if _, err := f.svc.db.ExecContext(ctx, `UPDATE automation_flags SET revision = ? WHERE name = ?`,
				u.Revision, flagPrefix+id); err != nil {
				t.Fatal(err)
			}
		}
	}
	setOld(DefaultDeviceStale, true)
	setOld(DefaultBatteryLow, false) // changed by the user afterwards: revision differs
	if err := f.svc.EnsureDefaults(ctx, in); err != nil {
		t.Fatal(err)
	}
	if got := body(DefaultDeviceStale); got != "„{device}“ hat sich länger als erwartet nicht gemeldet." {
		t.Fatalf("stale body %q", got)
	}
	if got := body(DefaultBatteryLow); got != legacyBodies[DefaultBatteryLow]["de"] {
		t.Fatalf("modified default changed: %q", got)
	}
}

func TestSmokeDefaultWatchesSmokeAndCO(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	in := f.defaultsInput()
	in.Capabilities = []DefaultCap{{ID: f.caps["sensor"], DisplayType: "smoke"}, {ID: f.caps["lock"], DisplayType: "co"}}
	if err := f.svc.EnsureDefaults(ctx, in); err != nil {
		t.Fatal(err)
	}
	id, _, found, err := f.svc.DefaultRule(ctx, DefaultSmokeAlarm)
	if err != nil || !found {
		t.Fatalf("smoke default: found=%v err=%v", found, err)
	}
	a, err := f.svc.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	var d EventDefinition
	if err := json.Unmarshal(a.Definition, &d); err != nil {
		t.Fatal(err)
	}
	var watched []string
	for _, tr := range d.Triggers {
		watched = append(watched, tr.CapabilityID)
	}
	want := []string{f.caps["sensor"], f.caps["lock"]}
	slices.Sort(want)
	if a.Name != "Rauch- oder CO-Alarm" || d.Actions[0].Level != LevelCritical || !slices.Equal(watched, want) {
		t.Fatalf("smoke default: %q %+v", a.Name, d)
	}
}

func TestIntactDefaultDropsDeletedSensors(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	in := f.defaultsInput()
	in.Capabilities = []DefaultCap{{ID: f.caps["sensor"], DisplayType: "water"}, {ID: f.caps["fan"], DisplayType: "water"}}
	if err := f.svc.EnsureDefaults(ctx, in); err != nil {
		t.Fatal(err)
	}
	waterID, _, _, _ := f.svc.DefaultRule(ctx, DefaultWaterLeak)
	// The first sensor is gone, a smoke detector is new: the water default
	// loses the gone sensor, and the smoke default is created all the same.
	in.Capabilities = []DefaultCap{{ID: f.caps["fan"], DisplayType: "water"}, {ID: f.caps["lock"], DisplayType: "smoke"}}
	if err := f.svc.EnsureDefaults(ctx, in); err != nil {
		t.Fatal(err)
	}
	a, err := f.svc.Get(ctx, waterID)
	if err != nil {
		t.Fatal(err)
	}
	var d EventDefinition
	if err := json.Unmarshal(a.Definition, &d); err != nil {
		t.Fatal(err)
	}
	if len(d.Triggers) != 1 || d.Triggers[0].CapabilityID != f.caps["fan"] {
		t.Fatalf("water triggers: %+v", d.Triggers)
	}
	if _, _, found, _ := f.svc.DefaultRule(ctx, DefaultSmokeAlarm); !found {
		t.Fatal("smoke default missing")
	}
	// No sensor left: the default stays as it is.
	in.Capabilities = nil
	if err := f.svc.EnsureDefaults(ctx, in); err != nil {
		t.Fatal(err)
	}
	if b, _ := f.svc.Get(ctx, waterID); b.Revision != a.Revision {
		t.Fatal("default changed without sensors")
	}
}
