package haimport

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"smarthome/internal/automations"
)

// The invariant of the import: it may only omit behaviour, never loosen it.

func tr(t *testing.T, cfg string) (automations.Automation, []Gap) {
	t.Helper()
	return Translate(json.RawMessage(cfg), testResolver())
}

const trig = `"triggers":[{"trigger":"time","at":"07:00"}]`

func hasGap(gaps []Gap, code, path string) bool {
	return slices.ContainsFunc(gaps, func(g Gap) bool { return g.Code == code && (path == "" || g.Path == path) })
}

func hasSeverity(gaps []Gap, sev string) bool {
	return slices.ContainsFunc(gaps, func(g Gap) bool { return g.Severity == sev })
}

// C1: a condition step that cannot be translated cuts the rest of its sequence.
func TestConditionStepLostCutsTheSequence(t *testing.T) {
	a, gaps := tr(t, `{"alias":"Heizung",`+trig+`,"actions":[
	  {"action":"light.turn_on","target":{"entity_id":"light.flur"}},
	  {"condition":"template","value_template":"{{ is_state('binary_sensor.fenster','off') }}"},
	  {"action":"climate.set_hvac_mode","target":{"entity_id":"climate.wohnzimmer"},"data":{"hvac_mode":"heat"}}]}`)
	if err := validate(t, a); err != nil {
		t.Fatal(err)
	}
	var d automations.EventDefinition
	_ = json.Unmarshal(a.Definition, &d)
	if len(d.Actions) != 1 || d.Actions[0].Name != "turn_on" {
		t.Fatalf("actions = %s", a.Definition)
	}
	if !hasGap(gaps, CodeTemplate, "actions[1]") || !hasGap(gaps, CodeCutAfterGap, "actions[2]") || Status(a, gaps) != StatusPartial {
		t.Errorf("gaps = %v status %s", codes(gaps), Status(a, gaps))
	}
	// Nothing before the guard: nothing left, no rule.
	a, gaps = tr(t, `{"alias":"Heizung",`+trig+`,"actions":[
	  {"condition":"template","value_template":"{{ 1 }}"},
	  {"action":"climate.set_hvac_mode","target":{"entity_id":"climate.wohnzimmer"},"data":{"hvac_mode":"heat"}}]}`)
	if len(a.Definition) != 0 || Status(a, gaps) != StatusUntranslatable || !hasGap(gaps, CodeCutAfterGap, "actions[1]") {
		t.Errorf("definition %s gaps %v", a.Definition, codes(gaps))
	}
	// The cut reaches enclosing sequences too.
	a, gaps = tr(t, `{"alias":"x",`+trig+`,"actions":[
	  {"action":"light.turn_on","target":{"entity_id":"light.flur"}},
	  {"if":[{"condition":"state","entity_id":"light.flur","state":"on"}],"then":[{"action":"light.turn_off","target":{"entity_id":"light.flur"}},{"condition":"template","value_template":"{{ 1 }}"},{"action":"light.toggle","target":{"entity_id":"light.flur"}}]},
	  {"action":"switch.turn_off","target":{"entity_id":"switch.steckdose_tv"}}]}`)
	var d2 automations.EventDefinition
	if len(a.Definition) == 0 {
		t.Fatalf("no rule: %v", codes(gaps))
	}
	_ = json.Unmarshal(a.Definition, &d2)
	if hasGap(gaps, CodeCutAfterGap, "actions[2]") == false || len(d2.Actions) != 2 {
		t.Errorf("actions = %s gaps %v", a.Definition, codes(gaps))
	}
}

// C2: after a lost option, later options and the default are left out.
func TestChooseKeepsOnlyOptionsBeforeTheFirstLost(t *testing.T) {
	cfg := func(opts string) string {
		return `{"alias":"x",` + trig + `,"actions":[{"choose":[` + opts + `],"default":[{"action":"light.turn_off","target":{"entity_id":"light.flur"}}]}]}`
	}
	opt := func(ent, svc string) string {
		return fmt.Sprintf(`{"conditions":[{"condition":"state","entity_id":"%s","state":"on"}],"sequence":[{"action":"%s","target":{"entity_id":"light.leselampe"}}]}`, ent, svc)
	}
	lost := `{"conditions":[{"condition":"template","value_template":"{{ 1 }}"}],"sequence":[{"action":"light.toggle","target":{"entity_id":"light.leselampe"}}]}`
	a, gaps := tr(t, cfg(opt("light.flur", "light.turn_on")+","+lost+","+opt("light.wohnzimmer", "light.turn_off")))
	if err := validate(t, a); err != nil {
		t.Fatal(err)
	}
	jsonEqual(t, a.Definition, `{"version":1,"triggers":[{"type":"time","at":"07:00"}],"conditions":[],"actions":[
	  {"type":"if","condition":{"type":"state","capability_id":"cap:light.flur","to":"on"},
	   "then":[{"type":"command","capability_id":"cap:light.leselampe","name":"turn_on"}]}]}`)
	for _, w := range [][2]string{{CodeUnsupportedAction, "actions[0].choose[1]"}, {CodeCutAfterGap, "actions[0].choose[2]"}, {CodeCutAfterGap, "actions[0].default"}} {
		if !hasGap(gaps, w[0], w[1]) {
			t.Errorf("missing %v in %v", w, codes(gaps))
		}
	}
	// All options fine: an if/else chain with the default at its end.
	a, gaps = tr(t, cfg(opt("light.flur", "light.turn_on")+","+opt("light.wohnzimmer", "light.turn_off")))
	if err := validate(t, a); err != nil {
		t.Fatal(err)
	}
	var d automations.EventDefinition
	_ = json.Unmarshal(a.Definition, &d)
	first := d.Actions[0]
	if first.Type != "if" || len(first.Else) != 1 || first.Else[0].Type != "if" || len(first.Else[0].Else) != 1 ||
		first.Else[0].Else[0].Name != "turn_off" || Status(a, gaps) != StatusTranslatable {
		t.Errorf("chain = %s gaps %v", a.Definition, codes(gaps))
	}
	// The first option lost: no choose at all, not even the default.
	a, gaps = tr(t, cfg(lost+","+opt("light.flur", "light.turn_on")))
	if len(a.Definition) != 0 || !hasGap(gaps, CodeCutAfterGap, "actions[0].default") {
		t.Errorf("definition %s gaps %v", a.Definition, codes(gaps))
	}
}

// C3: completeness reaches into nested groups.
func TestIncompleteNestedConditionsAreNeverUsed(t *testing.T) {
	tmpl := `{"condition":"template","value_template":"{{ 1 }}"}`
	st := func(e string) string { return `{"condition":"state","entity_id":"` + e + `","state":"on"}` }
	for name, cond := range map[string]string{
		"not(or(A,T))":     `{"condition":"not","conditions":[{"condition":"or","conditions":[` + st("light.flur") + `,` + tmpl + `]}]}`,
		"or(and(A,T),B)":   `{"condition":"or","conditions":[{"condition":"and","conditions":[` + st("light.flur") + `,` + tmpl + `]},` + st("light.wohnzimmer") + `]}`,
		"and(or(A,T),B)":   `{"condition":"and","conditions":[{"condition":"or","conditions":[` + st("light.flur") + `,` + tmpl + `]},` + st("light.wohnzimmer") + `]}`,
		"unknown entity":   `{"condition":"state","entity_id":["light.flur","light.gibtsnicht"],"state":"on"}`,
		"numeric unknown":  `{"condition":"numeric_state","entity_id":["sensor.helligkeit_flur","sensor.gibtsnicht"],"below":3}`,
		"time bad weekday": `{"condition":"time","after":"07:00","weekday":["mon","xyz"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			// As a rule condition: no rule.
			a, gaps := tr(t, `{"alias":"x",`+trig+`,"conditions":[`+cond+`],"actions":[{"action":"light.turn_on","target":{"entity_id":"light.flur"}}]}`)
			if len(a.Definition) != 0 || Status(a, gaps) != StatusUntranslatable || !hasSeverity(gaps, SeverityLoosened) {
				t.Errorf("rule condition: definition %s gaps %v", a.Definition, codes(gaps))
			}
			// As a guard of if: the if is left out.
			a, gaps = tr(t, `{"alias":"x",`+trig+`,"actions":[{"action":"switch.turn_on","target":{"entity_id":"switch.steckdose_tv"}},
			  {"if":[`+cond+`],"then":[{"action":"light.turn_on","target":{"entity_id":"light.flur"}}]}]}`)
			var d automations.EventDefinition
			_ = json.Unmarshal(a.Definition, &d)
			if len(d.Actions) != 1 || hasSeverity(gaps, SeverityLoosened) {
				t.Errorf("if guard: actions %s gaps %v", a.Definition, codes(gaps))
			}
		})
	}
}

// I4: lost delays and waits cut the rest; data that changes meaning omits the command.
func TestLostDelayAndWaitCutTheRest(t *testing.T) {
	for name, lostStep := range map[string]string{
		"delay template":        `{"delay":"{{ 5 }}"}`,
		"wait_template":         `{"wait_template":"{{ true }}"}`,
		"wait_for_trigger lost": `{"wait_for_trigger":[{"trigger":"mqtt"}]}`,
		"wait timeout template": `{"wait_for_trigger":[{"trigger":"state","entity_id":"light.flur","to":"off"}],"timeout":"{{ 5 }}"}`,
	} {
		t.Run(name, func(t *testing.T) {
			a, gaps := tr(t, `{"alias":"x",`+trig+`,"actions":[{"action":"light.turn_on","target":{"entity_id":"light.flur"}},`+lostStep+`,
			  {"action":"light.turn_off","target":{"entity_id":"light.flur"}},{"delay":3}]}`)
			var d automations.EventDefinition
			_ = json.Unmarshal(a.Definition, &d)
			if len(d.Actions) != 1 || !hasGap(gaps, CodeCutAfterGap, "actions[2]") || !hasGap(gaps, CodeCutAfterGap, "actions[3]") {
				t.Errorf("actions %s gaps %v", a.Definition, codes(gaps))
			}
		})
	}
	// An omitted if holding a stop cuts as well: the stop is behaviour.
	a, gaps := tr(t, `{"alias":"x",`+trig+`,"actions":[{"action":"light.turn_on","target":{"entity_id":"light.flur"}},
	  {"if":"{{ x }}","then":[{"stop":"x"}]},{"action":"light.turn_off","target":{"entity_id":"light.flur"}}]}`)
	var d automations.EventDefinition
	_ = json.Unmarshal(a.Definition, &d)
	if len(d.Actions) != 1 || !hasGap(gaps, CodeCutAfterGap, "actions[2]") {
		t.Errorf("stop: actions %s gaps %v", a.Definition, codes(gaps))
	}
}

func TestMeaningChangingDataOmitsTheCommand(t *testing.T) {
	a, gaps := tr(t, `{"alias":"x",`+trig+`,"actions":[
	  {"action":"light.turn_on","target":{"entity_id":"light.flur"},"data":{"brightness_step_pct":-10}},
	  {"action":"light.turn_on","target":{"entity_id":"light.flur"},"data":{"brightness_pct":10,"effect":"x"}},
	  {"action":"light.turn_on","target":{"entity_id":"light.flur"},"data":{"transition":3}}]}`)
	var d automations.EventDefinition
	_ = json.Unmarshal(a.Definition, &d)
	if len(d.Actions) != 1 || d.Actions[0].Name != "turn_on" || len(d.Actions[0].Args) != 0 {
		t.Fatalf("actions = %s", a.Definition)
	}
	if !hasGap(gaps, CodeIgnoredData, "actions[0].data.brightness_step_pct") || !hasGap(gaps, CodeIgnoredData, "actions[1].data.effect") {
		t.Errorf("gaps = %v", codes(gaps))
	}
}

// I5: the condition step stops when its condition is undetermined.
func TestConditionStepStopsWhenUndetermined(t *testing.T) {
	a, _ := tr(t, `{"alias":"x",`+trig+`,"actions":[{"condition":"state","entity_id":"light.flur","state":"on"},
	  {"action":"light.turn_off","target":{"entity_id":"light.flur"}}]}`)
	if err := validate(t, a); err != nil {
		t.Fatal(err)
	}
	var d automations.EventDefinition
	_ = json.Unmarshal(a.Definition, &d)
	g := d.Actions[0]
	if g.Type != "if" || g.Condition.Type != "not" || g.Condition.OnUndetermined == nil || !*g.Condition.OnUndetermined ||
		len(g.Then) != 1 || g.Then[0].Type != "stop" {
		t.Errorf("guard = %s", a.Definition)
	}
}

// I6: bounds on entities and gaps.
func TestEntityAndGapCaps(t *testing.T) {
	var ids []string
	for i := 0; i < 80; i++ {
		ids = append(ids, fmt.Sprintf(`"light.x%d"`, i))
	}
	list := "[" + strings.Join(ids, ",") + "]"
	calls := 0
	res := ResolverFunc(func(id string) (Cap, bool) {
		calls++
		return Cap{ID: "cap:" + id, Type: "light"}, true
	})
	cfg := `{"alias":"x","triggers":[{"trigger":"state","entity_id":` + list + `,"to":"on"}],"actions":[{"action":"light.turn_off","target":{"entity_id":` + list + `}}]}`
	a, gaps := Translate(json.RawMessage(cfg), res)
	var d automations.EventDefinition
	_ = json.Unmarshal(a.Definition, &d)
	if len(d.Triggers) != maxEntities || len(d.Actions) != maxEntities || calls != 2*maxEntities || !hasGap(gaps, CodeTooManyEntities, "") {
		t.Errorf("triggers %d actions %d resolved %d gaps %v", len(d.Triggers), len(d.Actions), calls, codes(gaps))
	}
	// A condition over too many entities is refused as a whole.
	cfg = `{"alias":"x",` + trig + `,"conditions":[{"condition":"state","entity_id":` + list + `,"state":"on"}],"actions":[{"delay":1},{"action":"light.toggle","target":{"entity_id":"light.flur"}}]}`
	a, gaps = Translate(json.RawMessage(cfg), res)
	if len(a.Definition) != 0 || !hasSeverity(gaps, SeverityLoosened) {
		t.Errorf("condition: %s %v", a.Definition, codes(gaps))
	}
	// Gaps are capped; a loosened one is never lost.
	var acts []string
	for i := 0; i < 400; i++ {
		acts = append(acts, `{"action":"light.gibtsnicht"}`)
	}
	acts = append(acts, `{"action":"light.toggle","target":{"entity_id":"light.flur"}}`)
	cfg = `{"alias":"x",` + trig + `,"conditions":[{"condition":"template","value_template":"{{ 1 }}"}],"actions":[` + strings.Join(acts, ",") + `]}`
	a, gaps = Translate(json.RawMessage(cfg), testResolver())
	if len(gaps) > maxGaps+2 || !hasGap(gaps, CodeTooManyGaps, "") || !hasSeverity(gaps, SeverityLoosened) || len(a.Definition) != 0 {
		t.Errorf("%d gaps, loosened %v, capped %v, definition %q", len(gaps), hasSeverity(gaps, SeverityLoosened), hasGap(gaps, CodeTooManyGaps, ""), a.Definition)
	}
}

func TestTemplatesNeverBecomeScripts(t *testing.T) {
	cfg := `{"id":"x","alias":"T",
	 "triggers":[{"trigger":"template","value_template":"{{ states('sensor.x') | int > 3 }}"},
	             {"trigger":"state","entity_id":"light.flur","to":"{{ 'on' }}"},
	             {"trigger":"state","entity_id":"light.flur","to":"on"}],
	 "actions":[{"action":"light.turn_on","target":{"entity_id":"light.flur"},"data":{"brightness_pct":"{{ 50 }}"}},
	            {"action":"notify.notify","data":{"title":"{{ trigger.to_state.name }}","message":"{% if true %}x{% endif %}"}},
	            {"action":"{{ 'light.turn_on' }}","target":{"entity_id":"light.flur"}},
	            {"action":"python_script.exec","data":{"source":"import os"}},
	            {"action":"shell_command.rm"},
	            {"action":"light.turn_off","target":{"entity_id":"light.flur"}},
	            {"wait_template":"{{ true }}"}]}`
	a, gaps := Translate(json.RawMessage(cfg), testResolver())
	if len(a.Definition) == 0 {
		t.Fatalf("no rule: %v", codes(gaps))
	}
	if err := validate(t, a); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{`"script"`, "{{", "{%", "python_script", "shell_command", "import os"} {
		if strings.Contains(string(a.Definition), bad) {
			t.Errorf("definition contains %s: %s", bad, a.Definition)
		}
	}
	var d automations.EventDefinition
	_ = json.Unmarshal(a.Definition, &d)
	if len(d.Triggers) != 1 || len(d.Actions) != 2 || d.Actions[0].Type != "notify" || d.Actions[0].Title != "T" || d.Actions[0].Body != "T" {
		t.Errorf("definition = %s", a.Definition)
	}
}

func TestWaitForTrigger(t *testing.T) {
	a, gaps := tr(t, `{"alias":"x",`+trig+`,"actions":[
	  {"wait_for_trigger":[{"trigger":"state","entity_id":"light.flur","to":"off"}],"timeout":"00:01:00","continue_on_timeout":false},
	  {"delay":0},
	  {"delay":{"hours":1,"minutes":1}}]}`)
	if err := validate(t, a); err != nil {
		t.Fatal(err)
	}
	jsonEqual(t, a.Definition, `{"version":1,"triggers":[{"type":"time","at":"07:00"}],"conditions":[],"actions":[
	  {"type":"wait","until":{"type":"state","capability_id":"cap:light.flur","to":"off"},"timeout_seconds":60,"continue_on_timeout":false},
	  {"type":"delay","seconds":3660}]}`)
	if Status(a, gaps) != StatusTranslatable {
		t.Errorf("status %s %v", Status(a, gaps), codes(gaps))
	}
}

func TestConditionsAndFlow(t *testing.T) {
	a, gaps := tr(t, `{"alias":"x",`+trig+`,
	 "conditions":[
	   {"condition":"or","conditions":[{"condition":"state","entity_id":"light.flur","state":"on"},{"condition":"numeric_state","entity_id":"sensor.helligkeit_flur","above":1,"below":9}]},
	   {"condition":"not","conditions":[{"condition":"state","entity_id":"light.flur","state":["on","off"]}]},
	   {"condition":"time","after":"22:00:00","before":"06:00:00"},
	   {"condition":"time","after":"22:00"},
	   {"condition":"sun","after":"sunset","after_offset":"-01:00:00","before":"sunrise"}],
	 "actions":[
	   {"if":[{"condition":"state","entity_id":"light.flur","state":"on"}],"then":[{"delay":2}],"else":[{"delay":3}]},
	   {"sequence":[{"delay":4}]},
	   {"stop":"fertig"}]}`)
	if err := validate(t, a); err != nil {
		t.Fatal(err)
	}
	jsonEqual(t, a.Definition, `{"version":1,"triggers":[{"type":"time","at":"07:00"}],
	 "conditions":[
	  {"type":"or","items":[{"type":"state","capability_id":"cap:light.flur","to":"on"},
	     {"type":"and","items":[{"type":"state","capability_id":"cap:sensor.helligkeit_flur","op":"gt","value":1},{"type":"state","capability_id":"cap:sensor.helligkeit_flur","op":"lt","value":9}]}]},
	  {"type":"not","items":[{"type":"or","items":[{"type":"state","capability_id":"cap:light.flur","to":"on"},{"type":"state","capability_id":"cap:light.flur","to":"off"}]}]},
	  {"type":"time_window","from":"22:00","to":"06:00"},
	  {"type":"time_window","from":"22:00","to":"23:59"},
	  {"type":"and","items":[{"type":"sun","event":"sunset","when":"after","offset_minutes":-60},{"type":"sun","event":"sunrise","when":"before"}]}],
	 "actions":[
	  {"type":"if","condition":{"type":"state","capability_id":"cap:light.flur","to":"on"},"then":[{"type":"delay","seconds":2}],"else":[{"type":"delay","seconds":3}]},
	  {"type":"delay","seconds":4},
	  {"type":"stop"}]}`)
	if Status(a, gaps) != StatusPartial && Status(a, gaps) != StatusTranslatable {
		t.Error("status")
	}
}

func defOf(t *testing.T, a automations.Automation) automations.EventDefinition {
	t.Helper()
	var d automations.EventDefinition
	_ = json.Unmarshal(a.Definition, &d)
	return d
}

// Round 2, item 1: data the translation cannot read omits the command.
func TestUnreadableServiceDataOmitsTheCommand(t *testing.T) {
	for name, act := range map[string]string{
		"data_template": `{"service":"light.turn_on","entity_id":"light.flur","data_template":{"brightness_pct":"{{ 10 }}"}}`,
		"data string":   `{"action":"light.turn_on","target":{"entity_id":"light.flur"},"data":"{{ {'brightness_pct': 10} }}"}`,
		"service_data":  `{"action":"light.turn_on","target":{"entity_id":"light.flur"},"service_data":"x"}`,
	} {
		t.Run(name, func(t *testing.T) {
			a, gaps := tr(t, `{"alias":"x",`+trig+`,"actions":[`+act+`,{"action":"light.turn_off","target":{"entity_id":"light.leselampe"}}]}`)
			d := defOf(t, a)
			if len(d.Actions) != 1 || d.Actions[0].Name != "turn_off" || !hasSeverity(gaps, SeverityOmit) || !hasGap(gaps, CodeIgnoredData, "") {
				t.Errorf("actions %s gaps %v", a.Definition, codes(gaps))
			}
		})
	}
}

// Round 2, item 2: an or without an enabled member is false in HA.
func TestOrWithoutEnabledMembersIsIncomplete(t *testing.T) {
	a, gaps := tr(t, `{"alias":"x",`+trig+`,"conditions":[{"condition":"or","conditions":[{"condition":"state","entity_id":"light.flur","state":"on","enabled":false}]}],
	  "actions":[{"action":"light.turn_on","target":{"entity_id":"light.flur"}}]}`)
	if len(a.Definition) != 0 || !hasSeverity(gaps, SeverityLoosened) {
		t.Errorf("definition %s gaps %v", a.Definition, codes(gaps))
	}
	// An and of disabled members holds, as in HA.
	a, gaps = tr(t, `{"alias":"x",`+trig+`,"conditions":[{"condition":"and","conditions":[{"condition":"state","entity_id":"light.flur","state":"on","enabled":false}]}],
	  "actions":[{"action":"light.turn_on","target":{"entity_id":"light.flur"}}]}`)
	if len(a.Definition) == 0 || hasSeverity(gaps, SeverityLoosened) {
		t.Errorf("and: definition %s gaps %v", a.Definition, codes(gaps))
	}
}

// Round 2, item 3a: a device condition with for is not a plain is_on.
func TestDeviceConditionWithForIsIncomplete(t *testing.T) {
	a, gaps := tr(t, `{"alias":"x",`+trig+`,"conditions":[{"condition":"device","type":"is_on","entity_id":"light.flur","device_id":"d","domain":"light","for":{"minutes":5}}],
	  "actions":[{"action":"light.turn_on","target":{"entity_id":"light.leselampe"}}]}`)
	if len(a.Definition) != 0 || !hasSeverity(gaps, SeverityLoosened) {
		t.Errorf("definition %s gaps %v", a.Definition, codes(gaps))
	}
	// Without for it translates.
	a, _ = tr(t, `{"alias":"x",`+trig+`,"conditions":[{"condition":"device","type":"is_on","entity_id":"light.flur","device_id":"d","domain":"light"}],
	  "actions":[{"action":"light.turn_on","target":{"entity_id":"light.leselampe"}}]}`)
	if len(a.Definition) == 0 {
		t.Error("device condition without for not translated")
	}
}

// Round 2, item 3b: script.<name> waits for the script; leaving it out cuts the rest.
func TestScriptCallByNameCutsTheRest(t *testing.T) {
	a, gaps := tr(t, `{"alias":"x",`+trig+`,"actions":[{"action":"light.turn_on","target":{"entity_id":"light.flur"}},
	  {"action":"script.gute_nacht"},{"action":"light.turn_off","target":{"entity_id":"light.flur"}}]}`)
	d := defOf(t, a)
	if len(d.Actions) != 1 || !hasGap(gaps, CodeUnsupportedSvc, "actions[1]") || !hasGap(gaps, CodeCutAfterGap, "actions[2]") {
		t.Errorf("actions %s gaps %v", a.Definition, codes(gaps))
	}
}

// Round 2, item 3c: unknown keys of a trigger omit it, of a condition make it incomplete.
func TestUnknownKeysOmitTriggersAndLoosenConditions(t *testing.T) {
	a, gaps := tr(t, `{"alias":"x","triggers":[{"trigger":"time","at":"07:00","weekday":["mon"]},{"trigger":"state","entity_id":"light.flur","to":"on","bogus":1}],
	  "actions":[{"action":"light.turn_on","target":{"entity_id":"light.flur"}}]}`)
	if len(a.Definition) != 0 || Status(a, gaps) != StatusUntranslatable || !hasGap(gaps, CodeUnsupportedOption, "triggers[0]") || !hasGap(gaps, CodeUnsupportedOption, "triggers[1]") {
		t.Errorf("definition %s gaps %v", a.Definition, codes(gaps))
	}
	// A good trigger stays, the unknown-key one is omitted.
	a, gaps = tr(t, `{"alias":"x","triggers":[{"trigger":"time","at":"07:00","weekday":["mon"]},{"trigger":"time","at":"08:00","alias":"morning"}],
	  "actions":[{"action":"light.turn_on","target":{"entity_id":"light.flur"}}]}`)
	if d := defOf(t, a); len(d.Triggers) != 1 || d.Triggers[0].At != "08:00" || Status(a, gaps) != StatusPartial {
		t.Errorf("definition %s gaps %v", a.Definition, codes(gaps))
	}
	a, gaps = tr(t, `{"alias":"x",`+trig+`,"conditions":[{"condition":"time","after":"07:00","bogus":true}],"actions":[{"action":"light.turn_on","target":{"entity_id":"light.flur"}}]}`)
	if len(a.Definition) != 0 || !hasSeverity(gaps, SeverityLoosened) {
		t.Errorf("condition: %s %v", a.Definition, codes(gaps))
	}
}

// Round 2, item 3d: an unknown key, a non-object or an unknown item in an action list cuts the rest.
func TestUnknownActionItemsCutTheRest(t *testing.T) {
	for name, bad := range map[string]string{
		"unknown key":  `{"action":"light.turn_on","target":{"entity_id":"light.flur"},"bogus":1}`,
		"string item":  `"{{ is_state('light.flur','on') }}"`,
		"unknown item": `{"frobnicate":true}`,
		"delay option": `{"delay":5,"bogus":1}`,
	} {
		t.Run(name, func(t *testing.T) {
			a, gaps := tr(t, `{"alias":"x",`+trig+`,"actions":[{"action":"light.turn_on","target":{"entity_id":"light.flur"}},`+bad+`,
			  {"action":"light.turn_off","target":{"entity_id":"light.leselampe"}}]}`)
			d := defOf(t, a)
			if len(d.Actions) != 1 || !hasGap(gaps, CodeCutAfterGap, "actions[2]") {
				t.Errorf("actions %s gaps %v", a.Definition, codes(gaps))
			}
		})
	}
	// continue_on_error stays harmless.
	a, _ := tr(t, `{"alias":"x",`+trig+`,"actions":[{"action":"light.turn_on","target":{"entity_id":"light.flur"},"continue_on_error":true,"alias":"a"}]}`)
	if len(a.Definition) == 0 {
		t.Error("continue_on_error blocked the action")
	}
}
