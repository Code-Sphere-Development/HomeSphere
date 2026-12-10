package automations

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"smarthome/internal/audit"
	"smarthome/internal/devices"
	"smarthome/internal/events"
	"smarthome/internal/health"
	"smarthome/internal/policy"
)

// TimerExists makes fakeRefs a TimerChecker (timer "t1").
func (f *fakeRefs) TimerExists(_ context.Context, id string) (bool, error) { return id == "t1", nil }

func TestValidateTimerNodes(t *testing.T) {
	act := func(body string) string { return `{"type":"timer",` + body + `}` }
	for _, a := range []string{
		act(`"timer_id":"t1","action":"start"`), act(`"timer_id":"t1","action":"start","seconds":90,"continue_on_error":true`),
		act(`"timer_id":"t1","action":"pause"`), act(`"timer_id":"t1","action":"cancel"`), act(`"timer_id":"t1","action":"finish"`),
	} {
		if err := Validate(rule(eventDef(okTrigger, ``, a)), newRefs()); err != nil {
			t.Errorf("%s: %v", a, err)
		}
	}
	good := eventDef(`{"type":"timer_finished","timer_id":"t1"}`, `{"type":"timer","timer_id":"t1","to":"active"}`, okAction)
	if err := Validate(rule(good), newRefs()); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, def, code string }{
		{"unknown timer", eventDef(okTrigger, ``, act(`"timer_id":"zz","action":"start"`)), CodeUnknownRef},
		{"no timer", eventDef(okTrigger, ``, act(`"action":"start"`)), CodeMissingField},
		{"no action", eventDef(okTrigger, ``, act(`"timer_id":"t1"`)), CodeMissingField},
		{"bad action", eventDef(okTrigger, ``, act(`"timer_id":"t1","action":"reset"`)), CodeInvalidValue},
		{"seconds on pause", eventDef(okTrigger, ``, act(`"timer_id":"t1","action":"pause","seconds":5`)), CodeInvalidValue},
		{"negative seconds", eventDef(okTrigger, ``, act(`"timer_id":"t1","action":"start","seconds":-1`)), CodeInvalidValue},
		{"too long", eventDef(okTrigger, ``, act(fmt.Sprintf(`"timer_id":"t1","action":"start","seconds":%d`, maxSeconds+1))), CodeInvalidValue},
		{"trigger unknown timer", eventDef(`{"type":"timer_finished","timer_id":"zz"}`, ``, okAction), CodeUnknownRef},
		{"trigger no timer", eventDef(`{"type":"timer_finished"}`, ``, okAction), CodeMissingField},
		{"condition unknown state", eventDef(okTrigger, `{"type":"timer","timer_id":"t1","to":"done"}`, okAction), CodeInvalidValue},
		{"condition no state", eventDef(okTrigger, `{"type":"timer","timer_id":"t1"}`, okAction), CodeMissingField},
		{"wait for the timer", eventDef(okTrigger, ``, `{"type":"wait","until":{"type":"timer_finished","timer_id":"t1"},"timeout_seconds":60}`), CodeInvalidValue},
	} {
		wantCode(t, Validate(rule(c.def), newRefs()), c.code)
	}
	// A RefChecker that does not know timers treats every timer as unknown.
	type onlyRefs struct{ RefChecker }
	wantCode(t, Validate(rule(good), onlyRefs{newRefs()}), CodeUnknownRef)
}

func TestValidateForSecondsOfAvailabilityAndHealth(t *testing.T) {
	trig := func(s string) string { return eventDef(s, ``, okAction) }
	for _, ok := range []string{
		`{"type":"availability","capability_id":"lamp","to":"unavailable","for_seconds":1800}`,
		`{"type":"health","kind":"unavailable","capability_id":"lamp","for_seconds":600}`,
		`{"type":"health","kind":"plugin_down","plugin_id":"hue","for_seconds":60}`,
	} {
		if err := Validate(rule(trig(ok)), newRefs()); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{
		`{"type":"availability","capability_id":"lamp","to":"unavailable","for_seconds":-1}`,
		fmt.Sprintf(`{"type":"availability","capability_id":"lamp","to":"unavailable","for_seconds":%d}`, maxSeconds+1),
		`{"type":"health","kind":"unavailable","for_seconds":-5}`,
		`{"type":"health","kind":"mass_outage","for_seconds":60}`,
		`{"type":"health","kind":"command_unconfirmed","for_seconds":60}`,
	} {
		wantCode(t, Validate(rule(trig(bad)), newRefs()), CodeInvalidValue)
	}
	// A wait awaits the occurrence, not for a duration.
	wantCode(t, Validate(rule(eventDef(okTrigger, ``, `{"type":"wait","until":{"type":"availability","capability_id":"lamp","to":"unavailable","for_seconds":60},"timeout_seconds":60}`)), newRefs()), CodeInvalidValue)
}

func (f *engineFixture) timer(t *testing.T, name string, seconds int) string {
	t.Helper()
	tm, err := f.help.CreateTimer(context.Background(), name, seconds)
	if err != nil {
		t.Fatal(err)
	}
	return tm.ID
}

// A rule reacts to a timer finishing, whatever finishes it.
func TestTimerFinishedTrigger(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	id := f.timer(t, "Wäsche", 3600)
	other := f.timer(t, "Ei", 600)
	a := f.rule(t, RunQueued, false, `{"type":"timer_finished","timer_id":"`+id+`","id":"fertig"}`, ``,
		`{"type":"notify","title":"{value} / {trigger_id}","body":"{device}","recipients":{"admins":true}},`+fanOn)

	f.help.StartTimer(ctx, id, 0)
	f.help.StartTimer(ctx, other, 0)
	f.help.FinishTimer(ctx, other) // another timer: no run
	f.settle(t)
	if n := len(f.traces(t, a.ID)); n != 0 {
		t.Fatalf("%d runs for another timer", n)
	}
	f.help.FinishTimer(ctx, id)
	tr := f.waitTraces(t, a.ID, 1)
	if tr[0].Result != ResultOK {
		t.Fatalf("result %s %s", tr[0].Result, tr[0].Steps)
	}
	var trig TriggerInfo
	if err := json.Unmarshal(tr[0].Trigger, &trig); err != nil || trig.Type != "timer_finished" || trig.Event != "finished" || trig.ID != "fertig" {
		t.Fatalf("trigger %s %v", tr[0].Trigger, err)
	}
	wantCalls(t, f.sim.taken(), "fan:turn_on")
	f.notes.mu.Lock()
	msg := f.notes.sent[0]
	f.notes.mu.Unlock()
	if msg.Title != "finished / fertig" || msg.Body != "Timer: Wäsche" {
		t.Fatalf("notification %+v", msg)
	}
	// Cancelling emits nothing.
	f.help.StartTimer(ctx, id, 0)
	f.help.CancelTimer(ctx, id)
	f.settle(t)
	if n := len(f.traces(t, a.ID)); n != 1 {
		t.Fatalf("%d runs after a cancel", n)
	}
}

func TestTimerRunsOutByItself(t *testing.T) {
	f := newEngineFixture(t)
	id := f.timer(t, "Kurz", 1)
	a := f.rule(t, RunQueued, false, `{"type":"timer_finished","timer_id":"`+id+`"}`, ``, fanOn)
	if _, err := f.help.StartTimer(context.Background(), id, 0); err != nil {
		t.Fatal(err)
	}
	f.waitTraces(t, a.ID, 1) // real time: the helpers service runs on the wall clock
}

func TestTimerActionAndCondition(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	id := f.timer(t, "Backen", 900)
	step := func(action string) string {
		return fmt.Sprintf(`{"type":"timer","timer_id":%q,"action":%q}`, id, action)
	}
	start := f.rule(t, RunQueued, false, pressTrigger, ``, step("start"))
	f.press(t, "press")
	tr := f.waitTraces(t, start.ID, 1)
	s := stepAt(t, tr[0], "actions[0]")
	if tr[0].Result != ResultOK || s.Type != "timer" || s.Command != "start" || s.CapabilityID == "" {
		t.Fatalf("start: %s %+v", tr[0].Result, s)
	}
	if v, _ := f.help.Timer(ctx, id); v.State != "active" || v.RemainingSeconds != 900 {
		t.Fatalf("timer %+v", v)
	}
	// The condition reads the state.
	cond := f.rule(t, RunQueued, false, `{"type":"event","capability_id":"$button","events":["double_press"]}`,
		fmt.Sprintf(`{"type":"timer","timer_id":%q,"to":"active"}`, id), fanOn)
	f.press(t, "double_press")
	if tr := f.waitTraces(t, cond.ID, 1); tr[0].Result != ResultOK {
		t.Fatalf("active: %s %s", tr[0].Result, tr[0].Steps)
	}
	f.help.PauseTimer(ctx, id)
	f.press(t, "double_press")
	if tr := f.waitTraces(t, cond.ID, 2); tr[1].Result != ResultConditionFalse {
		t.Fatalf("paused: %s %s", tr[1].Result, tr[1].Steps)
	}
	// With a duration of its own; pause, cancel and finish act as named.
	f.rule(t, RunQueued, false, `{"type":"event","capability_id":"$button","events":["long_press"]}`, ``,
		fmt.Sprintf(`{"type":"timer","timer_id":%q,"action":"start","seconds":60},{"type":"timer","timer_id":%q,"action":"pause"}`, id, id))
	f.press(t, "long_press")
	waitFor(t, "paused with 60 s", func() bool { v, _ := f.help.Timer(ctx, id); return v.State == "paused" && v.RemainingSeconds == 60 })

	// Audited with the rule as actor.
	list, _, err := f.audit.List(ctx, audit.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range list {
		if e.Action == "timer.start" && e.TargetID == id && strings.HasPrefix(e.ActorName, "Automation ") && !e.SecurityRelevant {
			found = true
		}
	}
	if !found {
		t.Fatalf("no audit entry in %+v", list)
	}
}

func TestTimerActionRightsAndMissing(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	id := f.timer(t, "Tee", 300)
	timerCap, err := f.reg.CapabilityBySource(ctx, devices.HelpersPluginID, "timer:"+id)
	if err != nil {
		t.Fatal(err)
	}
	// An owner who may only see the timer cannot start it.
	bob := f.user(t, "bob")
	f.grant(t, bob, policy.TargetCapability, timerCap, policy.LevelView)
	def := fmt.Sprintf(`{"version":1,"triggers":[{"type":"interval","minutes":5}],"conditions":[],"actions":[{"type":"timer","timer_id":%q,"action":"start"}]}`, id)
	a, err := f.svc.Create(ctx, NewRule{Name: "Bob", Kind: KindEvent, Enabled: true, OwnerUserID: bob.UserID, Definition: []byte(def)})
	if err != nil {
		t.Fatal(err)
	}
	tr, err := f.eng.DryRun(ctx, a.ID, nil)
	if err != nil || tr.Result != ResultRefused || stepAt(t, tr, "actions[0]").Reason != ReasonNoRight {
		t.Fatalf("dry run: %v %s %s", err, tr.Result, tr.Steps)
	}
	if v, _ := f.help.Timer(ctx, id); v.State != "idle" {
		t.Fatalf("timer %+v", v)
	}
	// An owner with control: the dry run changes nothing either.
	own := f.rule(t, RunQueued, false, pressTrigger, ``, fmt.Sprintf(`{"type":"timer","timer_id":%q,"action":"start"}`, id))
	dry, err := f.eng.DryRun(ctx, own.ID, nil)
	if err != nil || stepAt(t, dry, "actions[0]").Result != StepWouldRun {
		t.Fatalf("dry run: %v %s", err, dry.Steps)
	}
	if v, _ := f.help.Timer(ctx, id); v.State != "idle" {
		t.Fatalf("a dry run started the timer: %+v", v)
	}
	// The timer is deleted: the step says missing and the run ends.
	f.help.DeleteTimer(ctx, id)
	f.press(t, "press")
	run := f.waitTraces(t, own.ID, 1)
	if run[0].Result != ResultError || stepAt(t, run[0], "actions[0]").Reason != ReasonMissing {
		t.Fatalf("deleted timer: %s %s", run[0].Result, run[0].Steps)
	}
}

// An availability trigger with for_seconds fires only if the device stays
// unavailable that long.
func TestAvailabilityTriggerFor(t *testing.T) {
	f := newEngineFixture(t)
	a := f.rule(t, RunQueued, false, `{"type":"availability","capability_id":"$lamp","to":"unavailable","for_seconds":1800}`, ``, fanOn)
	f.reportAvail(t, "lamp", devices.AvailUnavailable, "")
	f.clock.Advance(29 * time.Minute)
	f.settle(t)
	if n := len(f.traces(t, a.ID)); n != 0 {
		t.Fatalf("%d runs before the time was up", n)
	}
	f.report(t, "lamp", `{"on":false}`) // back: cancels
	f.clock.Advance(time.Hour)
	f.settle(t)
	if n := len(f.traces(t, a.ID)); n != 0 {
		t.Fatalf("%d runs although the device came back", n)
	}
	f.reportAvail(t, "lamp", devices.AvailUnavailable, "")
	f.clock.Advance(31 * time.Minute)
	tr := f.waitTraces(t, a.ID, 1)
	if tr[0].Result != ResultOK {
		t.Fatalf("result %s %s", tr[0].Result, tr[0].Steps)
	}
	// "available" waits the same way.
	b := f.rule(t, RunQueued, false, `{"type":"availability","capability_id":"$fan","to":"available","for_seconds":60}`, ``, fanOn)
	f.reportAvail(t, "fan", devices.AvailUnavailable, "")
	f.report(t, "fan", `{"on":false}`)
	f.clock.Advance(61 * time.Second)
	f.waitTraces(t, b.ID, 1)
}

// A health trigger with for_seconds fires only if the problem stays open.
func TestHealthTriggerFor(t *testing.T) {
	f := newEngineFixture(t)
	a := f.rule(t, RunQueued, false, `{"type":"health","kind":"unavailable","capability_id":"$lamp","for_seconds":1800}`, ``, fanOn)
	prob := health.Problem{Kind: health.KindUnavailable, CapabilityID: f.caps["lamp"]}
	open := func(opened bool) {
		f.bus.Publish(events.Event{Kind: events.KindHealth, Payload: health.ProblemEvent{Opened: opened, Problem: prob}})
		f.settle(t)
	}
	open(true)
	f.clock.Advance(20 * time.Minute)
	open(true) // the same problem again does not restart the wait
	open(false)
	f.clock.Advance(time.Hour)
	f.settle(t)
	if n := len(f.traces(t, a.ID)); n != 0 {
		t.Fatalf("%d runs although the problem was resolved", n)
	}
	open(true)
	f.clock.Advance(29 * time.Minute)
	f.settle(t)
	if n := len(f.traces(t, a.ID)); n != 0 {
		t.Fatalf("%d runs before the time was up", n)
	}
	f.clock.Advance(2 * time.Minute)
	tr := f.waitTraces(t, a.ID, 1)
	var trig TriggerInfo
	if err := json.Unmarshal(tr[0].Trigger, &trig); err != nil || trig.Kind != health.KindUnavailable || trig.CapabilityID != f.caps["lamp"] {
		t.Fatalf("trigger %s %v", tr[0].Trigger, err)
	}
}
