package automations

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestValidateTriggerIDs(t *testing.T) {
	two := func(a, b string) string {
		return `{"type":"event","capability_id":"button","events":["pressed"],"id":` + a + `},` +
			`{"type":"state","capability_id":"lamp","to":"on","id":` + b + `}`
	}
	ok := rule(eventDef(two(`"press"`, `"lamp on"`), `{"type":"trigger","ids":["press","lamp on"]}`, okAction))
	if err := Validate(ok, newRefs()); err != nil {
		t.Fatal(err)
	}
	// IDs are optional, and a rule without any is as valid as before.
	if err := Validate(rule(eventDef(okTrigger, ``, okAction)), newRefs()); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name, def, code, path string
	}{
		{"duplicate", eventDef(two(`"x"`, `"x"`), ``, okAction), CodeInvalidValue, "triggers[1].id"},
		{"too long", eventDef(two(`"`+strings.Repeat("a", MaxTriggerIDLen+1)+`"`, `"b"`), ``, okAction), CodeInvalidValue, "triggers[0].id"},
		{"blanks", eventDef(two(`" x"`, `"b"`), ``, okAction), CodeInvalidValue, "triggers[0].id"},
		{"control character", eventDef(two(`"a\nb"`, `"b"`), ``, okAction), CodeInvalidValue, "triggers[0].id"},
		{"unknown id", eventDef(two(`"a"`, `"b"`), `{"type":"trigger","ids":["a","c"]}`, okAction), CodeUnknownRef, "conditions[0].ids[1]"},
		{"no ids", eventDef(two(`"a"`, `"b"`), `{"type":"trigger"}`, okAction), CodeMissingField, "conditions[0].ids"},
		{"nested", eventDef(two(`"a"`, `"b"`), `{"type":"not","items":[{"type":"trigger","ids":["zz"]}]}`, okAction), CodeUnknownRef, "conditions[0].items[0].ids[0]"},
		{"in an if", eventDef(two(`"a"`, `"b"`), ``, `{"type":"if","condition":{"type":"trigger","ids":["q"]},"then":[`+okAction+`]}`),
			CodeUnknownRef, "actions[0].condition.ids[0]"},
	}
	for _, c := range cases {
		err := Validate(rule(c.def), newRefs())
		wantCode(t, err, c.code)
		var e *Error
		if errorsAs(err, &e) && e.Path != c.path {
			t.Errorf("%s: path %q, want %q", c.name, e.Path, c.path)
		}
	}

	// A state rule has no triggers: the condition cannot be used there.
	st := rule(`{"version":1,"condition":{"type":"trigger","ids":["a"]},"target":{"capability_id":"lamp","name":"turn_off"},"else_target":null,"delay_seconds":0}`)
	st.Kind = KindState
	wantCode(t, Validate(st, newRefs()), CodeInvalidValue)
}

func errorsAs(err error, e **Error) bool {
	x, ok := err.(*Error)
	if ok {
		*e = x
	}
	return ok
}

// A rule with two triggers: the trigger condition tells which one started the
// run, the trace carries the ID and scripts read it as ctx.trigger.id.
func TestTriggerConditionPicksTrigger(t *testing.T) {
	f := newEngineFixture(t)
	a := f.rule(t, RunQueued, false,
		`{"type":"event","capability_id":"$button","events":["press"],"id":"taste"},`+
			`{"type":"state","capability_id":"$sensor","to":"off","id":"fenster zu"},`+
			`{"type":"state","capability_id":"$lamp","to":"on"}`,
		`{"type":"trigger","ids":["taste","fenster zu"]}`,
		`{"type":"if","condition":{"type":"trigger","ids":["taste"]},"then":[{"type":"command","capability_id":"$fan","name":"turn_on"}],`+
			`"else":[{"type":"command","capability_id":"$fan","name":"turn_off"}]}`)

	f.press(t, "press")
	tr := f.waitTraces(t, a.ID, 1)
	if tr[0].Result != ResultOK {
		t.Fatalf("result %s %s", tr[0].Result, tr[0].Error)
	}
	var trig TriggerInfo
	if err := json.Unmarshal(tr[0].Trigger, &trig); err != nil || trig.ID != "taste" || trig.Index != 0 {
		t.Fatalf("trigger %s %v", tr[0].Trigger, err)
	}
	if s := stepAt(t, tr[0], "conditions[0]"); s.Result != CondTrue || s.Value != "taste" {
		t.Fatalf("condition step %+v", s)
	}
	wantCalls(t, f.sim.taken(), "fan:turn_on")

	f.report(t, "sensor", `{"on":false}`) // second trigger: the else branch
	tr = f.waitTraces(t, a.ID, 2)
	if err := json.Unmarshal(tr[1].Trigger, &trig); err != nil || trig.ID != "fenster zu" {
		t.Fatalf("trigger %s %v", tr[1].Trigger, err)
	}
	wantCalls(t, f.sim.taken(), "fan:turn_off")

	// A trigger without an ID is never matched by the condition.
	f.report(t, "lamp", `{"on":true}`)
	tr = f.waitTraces(t, a.ID, 3)
	if tr[2].Result != ResultConditionFalse {
		t.Fatalf("result %s", tr[2].Result)
	}
	wantCalls(t, f.sim.taken())
}

func TestTriggerIDInScripts(t *testing.T) {
	f := newEngineFixture(t)
	a := f.rule(t, RunQueued, false,
		`{"type":"event","capability_id":"$button","events":["press"],"id":"taste"}`,
		`{"type":"script","source":"return ctx.trigger.id === 'taste'"}`,
		`{"type":"command","capability_id":"$fan","name":"turn_on"}`)
	f.press(t, "press")
	tr := f.waitTraces(t, a.ID, 1)
	if tr[0].Result != ResultOK {
		t.Fatalf("result %s %s", tr[0].Result, tr[0].Error)
	}
}

// A dry run takes the ID from the trigger the simulation names, by index or by ID.
func TestDryRunTriggerID(t *testing.T) {
	f := newEngineFixture(t)
	a := f.rule(t, RunQueued, false,
		`{"type":"event","capability_id":"$button","events":["press"],"id":"taste"},`+
			`{"type":"state","capability_id":"$sensor","to":"off","id":"zu"}`,
		`{"type":"trigger","ids":["zu"]}`, fanOn)
	ctx := context.Background()
	tr, err := f.eng.DryRun(ctx, a.ID, nil) // the first trigger
	if err != nil || tr.Result != ResultConditionFalse {
		t.Fatalf("default simulation: %v %+v", err, tr)
	}
	tr, err = f.eng.DryRun(ctx, a.ID, &TriggerInfo{Type: "state", Index: 1})
	if err != nil || tr.Result != ResultOK {
		t.Fatalf("by index: %v %s %s", err, tr.Result, tr.Error)
	}
	tr, err = f.eng.DryRun(ctx, a.ID, &TriggerInfo{Type: "state", ID: "zu"})
	if err != nil || tr.Result != ResultOK {
		t.Fatalf("by id: %v %s %s", err, tr.Result, tr.Error)
	}
}
