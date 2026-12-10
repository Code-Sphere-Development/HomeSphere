package automations

import (
	"context"
	"fmt"
	"testing"
	"time"

	"smarthome/internal/audit"
)

// AutomationExists makes fakeRefs an AutomationChecker (rules "a1", "a2").
func (f *fakeRefs) AutomationExists(_ context.Context, id string) (bool, error) {
	return id == "a1" || id == "a2", nil
}

func TestValidateAutomationAction(t *testing.T) {
	act := func(body string) string { return `{"type":"automation",` + body + `}` }
	ok := []string{
		act(`"automation_ids":["a1"],"enabled":false`),
		act(`"automation_ids":["a1","a2"],"enabled":true,"continue_on_error":true`),
		act(`"automation_ids":["a2"],"toggle":true`),
	}
	for _, a := range ok {
		if err := Validate(rule(eventDef(okTrigger, ``, a)), newRefs()); err != nil {
			t.Errorf("%s: %v", a, err)
		}
	}
	if err := Validate(rule(eventDef(okTrigger, `{"type":"automation_active","automation_ids":["a1"]},{"type":"automation_active","automation_ids":["a2"],"enabled":false}`, okAction)), newRefs()); err != nil {
		t.Errorf("condition: %v", err)
	}
	bad := []struct{ name, def, code string }{
		{"unknown rule", eventDef(okTrigger, ``, act(`"automation_ids":["zz"],"enabled":true`)), CodeUnknownRef},
		{"no rules", eventDef(okTrigger, ``, act(`"enabled":true`)), CodeMissingField},
		{"neither enabled nor toggle", eventDef(okTrigger, ``, act(`"automation_ids":["a1"]`)), CodeMissingField},
		{"both enabled and toggle", eventDef(okTrigger, ``, act(`"automation_ids":["a1"],"enabled":true,"toggle":true`)), CodeInvalidValue},
		{"twice", eventDef(okTrigger, ``, act(`"automation_ids":["a1","a1"],"enabled":true`)), CodeInvalidValue},
		{"empty id", eventDef(okTrigger, ``, act(`"automation_ids":[""],"enabled":true`)), CodeInvalidValue},
		{"condition without rules", eventDef(okTrigger, `{"type":"automation_active"}`, okAction), CodeMissingField},
		{"condition unknown rule", eventDef(okTrigger, `{"type":"automation_active","automation_ids":["zz"]}`, okAction), CodeUnknownRef},
		{"condition with toggle", eventDef(okTrigger, `{"type":"automation_active","automation_ids":["a1"],"toggle":true}`, okAction), CodeInvalidValue},
		{"continue_on_error elsewhere", eventDef(okTrigger, ``, `{"type":"delay","seconds":5,"continue_on_error":true}`), CodeInvalidValue},
	}
	for _, c := range bad {
		wantCode(t, Validate(rule(c.def), newRefs()), c.code)
	}

	// Switching rules is for administrators, as editing them is.
	refs := newRefs()
	refs.nonAdmins = map[string]bool{"u1": true}
	wantCode(t, Validate(rule(eventDef(okTrigger, ``, act(`"automation_ids":["a1"],"enabled":true`))), refs), CodeOwnerNotAdmin)
	wantCode(t, Validate(rule(eventDef(okTrigger, `{"type":"automation_active","automation_ids":["a1"]}`, okAction)), refs), CodeOwnerNotAdmin)

	// A rule cannot switch itself (the condition may ask about itself).
	self := rule(eventDef(okTrigger, `{"type":"automation_active","automation_ids":["a1"]}`, act(`"automation_ids":["a1"],"enabled":false`)))
	self.ID = "a1"
	wantCode(t, Validate(self, newRefs()), CodeInvalidValue)
	self = rule(eventDef(okTrigger, `{"type":"automation_active","automation_ids":["a1"]}`, okAction))
	self.ID = "a1"
	if err := Validate(self, newRefs()); err != nil {
		t.Errorf("condition on itself: %v", err)
	}
}

// A RefChecker that cannot name rules treats every rule as unknown.
func TestAutomationRefsFailClosed(t *testing.T) {
	type onlyRefs struct{ RefChecker }
	a := rule(eventDef(okTrigger, ``, `{"type":"automation","automation_ids":["a1"],"enabled":true}`))
	wantCode(t, Validate(a, onlyRefs{newRefs()}), CodeUnknownRef)
}

// fixture: rule "target" (fires on the lamp) and a switching rule (fires on the button).
func switchFixture(t *testing.T, action string) (f *engineFixture, target, sw Automation) {
	t.Helper()
	f = newEngineFixture(t)
	target = f.rule(t, RunQueued, false, `{"type":"state","capability_id":"$lamp","to":"on"}`, ``, fanOn)
	sw = f.rule(t, RunQueued, false, pressTrigger, ``, fmt.Sprintf(action, target.ID))
	return f, target, sw
}

func enabledOf(t *testing.T, f *engineFixture, id string) bool {
	t.Helper()
	a, err := f.svc.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return a.Enabled
}

func TestAutomationActionSwitchesRules(t *testing.T) {
	f, target, sw := switchFixture(t, `{"type":"automation","automation_ids":["%s"],"enabled":false}`)
	f.press(t, "press")
	tr := f.waitTraces(t, sw.ID, 1)
	if tr[0].Result != ResultOK {
		t.Fatalf("result %s %s %s", tr[0].Result, tr[0].Error, tr[0].Steps)
	}
	s := stepAt(t, tr[0], "actions[0].automation_ids[0]")
	if s.Result != StepOK || s.Type != "automation" {
		t.Fatalf("step %+v", s)
	}
	if enabledOf(t, f, target.ID) {
		t.Fatal("the rule is still enabled")
	}
	// The engine dropped it: the lamp no longer starts a run.
	f.report(t, "lamp", `{"on":true}`)
	f.settle(t)
	if n := len(f.traces(t, target.ID)); n != 0 {
		t.Fatalf("%d runs of a rule that is switched off", n)
	}
	// The change is audited, as the rule's owner acting through the rule.
	list, _, err := f.audit.List(context.Background(), audit.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range list {
		if e.Action == "automation.disable" && e.TargetID == target.ID {
			found = true
			if e.ActorID != f.owner.UserID || e.ActorName != "Automation Regel" {
				t.Errorf("actor %+v", e)
			}
		}
	}
	if !found {
		t.Fatalf("no audit entry in %+v", list)
	}
}

func TestAutomationActionEnableAndToggle(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	target := f.rule(t, RunQueued, false, `{"type":"state","capability_id":"$lamp","to":"on"}`, ``, fanOn)
	if _, err := f.svc.SetEnabled(ctx, target.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := f.eng.Reload(ctx, target.ID); err != nil {
		t.Fatal(err)
	}
	// Enable, then flip: ends off (two changes). A second rule flips it on again.
	both := f.rule(t, RunQueued, false, pressTrigger, ``,
		fmt.Sprintf(`{"type":"automation","automation_ids":["%[1]s"],"enabled":true},{"type":"automation","automation_ids":["%[1]s"],"toggle":true}`, target.ID))
	f.press(t, "press")
	tr := f.waitTraces(t, both.ID, 1)
	if tr[0].Result != ResultOK || enabledOf(t, f, target.ID) {
		t.Fatalf("enable+toggle: %s %s enabled=%v", tr[0].Result, tr[0].Steps, enabledOf(t, f, target.ID))
	}
	f.rule(t, RunQueued, false, `{"type":"event","capability_id":"$button","events":["double_press"]}`, ``,
		fmt.Sprintf(`{"type":"automation","automation_ids":["%s"],"toggle":true}`, target.ID))
	f.press(t, "double_press")
	waitFor(t, "the toggle", func() bool { return enabledOf(t, f, target.ID) })
	// The engine runs the rule again.
	f.report(t, "lamp", `{"on":true}`)
	f.waitTraces(t, target.ID, 1)
}

func TestAutomationActionIsIdempotentAndDry(t *testing.T) {
	f, target, sw := switchFixture(t, `{"type":"automation","automation_ids":["%s"],"enabled":true}`)
	f.press(t, "press") // already on: nothing changes
	tr := f.waitTraces(t, sw.ID, 1)
	s := stepAt(t, tr[0], "actions[0].automation_ids[0]")
	if s.Result != StepOK || s.Value.(map[string]any)["changed"] != false {
		t.Fatalf("step %+v", s)
	}
	if !enabledOf(t, f, target.ID) {
		t.Fatal("rule switched off")
	}

	off := f.rule(t, RunQueued, false, pressTrigger, ``, fmt.Sprintf(`{"type":"automation","automation_ids":["%s"],"enabled":false}`, target.ID))
	dry, err := f.eng.DryRun(context.Background(), off.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s := stepAt(t, dry, "actions[0].automation_ids[0]"); s.Result != StepWouldRun {
		t.Fatalf("dry step %+v", s)
	}
	if !enabledOf(t, f, target.ID) {
		t.Fatal("a dry run switched the rule")
	}
}

func TestAutomationActionTargetMissingEndsRun(t *testing.T) {
	f, target, sw := switchFixture(t, `{"type":"automation","automation_ids":["%s"],"enabled":false},`+fanOn)
	if err := f.svc.Delete(context.Background(), target.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.eng.Reload(context.Background(), target.ID); err != nil {
		t.Fatal(err)
	}
	f.press(t, "press")
	tr := f.waitTraces(t, sw.ID, 1)
	if tr[0].Result != ResultError || stepAt(t, tr[0], "actions[0].automation_ids[0]").Reason != ReasonMissing {
		t.Fatalf("result %s %s", tr[0].Result, tr[0].Steps)
	}
	wantCalls(t, f.sim.taken()) // the run ended: the fan was not switched
}

func TestAutomationActionNeedsAdminOwnerAtRunTime(t *testing.T) {
	f, target, sw := switchFixture(t, `{"type":"automation","automation_ids":["%s"],"enabled":false}`)
	f.adminUser(t, "second")
	ctx := context.Background()
	u, err := f.ident.GetUser(ctx, f.owner.UserID)
	if err != nil {
		t.Fatal(err)
	}
	u.IsAdmin = false
	if err := f.ident.UpdateUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	f.press(t, "press")
	tr := f.waitTraces(t, sw.ID, 1)
	if tr[0].Result != ResultRefused || stepAt(t, tr[0], "actions[0]").Reason != ReasonOwnerNotAdmin {
		t.Fatalf("result %s %s", tr[0].Result, tr[0].Steps)
	}
	if !enabledOf(t, f, target.ID) {
		t.Fatal("a rule of a non-administrator switched another rule")
	}
}

func TestAutomationConditionReadsEnabledState(t *testing.T) {
	f := newEngineFixture(t)
	other := f.rule(t, RunQueued, false, `{"type":"state","capability_id":"$lamp","to":"on"}`, ``, fanOn)
	cond := f.rule(t, RunQueued, false, pressTrigger,
		fmt.Sprintf(`{"type":"automation_active","automation_ids":["%s"]}`, other.ID), `{"type":"command","capability_id":"$lamp","name":"turn_on"}`)
	f.press(t, "press")
	if tr := f.waitTraces(t, cond.ID, 1); tr[0].Result != ResultOK {
		t.Fatalf("enabled: %s %s", tr[0].Result, tr[0].Steps)
	}
	if _, err := f.svc.SetEnabled(context.Background(), other.ID, false); err != nil {
		t.Fatal(err)
	}
	f.press(t, "press")
	if tr := f.waitTraces(t, cond.ID, 2); tr[1].Result != ResultConditionFalse {
		t.Fatalf("disabled: %s %s", tr[1].Result, tr[1].Steps)
	}
	if err := f.svc.Delete(context.Background(), other.ID); err != nil {
		t.Fatal(err)
	}
	f.press(t, "press")
	tr := f.waitTraces(t, cond.ID, 3)
	if tr[2].Result != ResultUndetermined || stepAt(t, tr[2], "conditions[0]").Reason != ReasonMissing {
		t.Fatalf("deleted: %s %s", tr[2].Result, tr[2].Steps)
	}
}

// Two rules switching each other on and off cannot flip forever: after the
// limit the switch is refused.
func TestAutomationSwitchingLoopIsLimited(t *testing.T) {
	f, target, sw := switchFixture(t, `{"type":"automation","automation_ids":["%s"],"toggle":true}`)
	for i := 0; i < maxSwitches+1; i++ {
		f.press(t, "press")
		f.waitTraces(t, sw.ID, i+1)
	}
	trs := f.traces(t, sw.ID) // newest first
	last := trs[0]
	if last.Result != ResultRefused || stepAt(t, last, "actions[0].automation_ids[0]").Reason != ReasonRateLimited {
		t.Fatalf("last run %s %s", last.Result, last.Steps)
	}
	// Time passes: the window is over.
	f.clock.Advance(switchWindow + time.Second)
	before := enabledOf(t, f, target.ID)
	f.press(t, "press")
	f.waitTraces(t, sw.ID, maxSwitches+2)
	if enabledOf(t, f, target.ID) == before {
		t.Fatal("the switch after the window did not apply")
	}
}

// A rule never switches itself, not even by a stale definition.
func TestAutomationActionSkipsSelf(t *testing.T) {
	f := newEngineFixture(t)
	a := f.rule(t, RunQueued, false, pressTrigger, ``, fanOn)
	// Store a definition naming the rule itself, as an older or edited-by-hand row could.
	def := fmt.Sprintf(`{"version":1,"triggers":[{"type":"event","capability_id":%q,"events":["press"]}],"conditions":[],"actions":[{"type":"automation","automation_ids":[%q],"enabled":false}]}`,
		f.caps["button"], a.ID)
	if _, err := f.db.Exec(`UPDATE automations SET definition_json = ?, revision = revision + 1 WHERE id = ?`, def, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.eng.Reload(context.Background(), a.ID); err != nil {
		t.Fatal(err)
	}
	f.press(t, "press")
	tr := f.waitTraces(t, a.ID, 1)
	if tr[0].Result != ResultRefused || stepAt(t, tr[0], "actions[0].automation_ids[0]").Reason != ReasonSelf {
		t.Fatalf("result %s %s", tr[0].Result, tr[0].Steps)
	}
	if !enabledOf(t, f, a.ID) {
		t.Fatal("the rule switched itself off")
	}
}
