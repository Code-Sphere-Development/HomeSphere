package haimport

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"smarthome/internal/automations"
	"smarthome/internal/devices"
)

func jsonEqual(t *testing.T, got json.RawMessage, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("got %q: %v", got, err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("want %q: %v", want, err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("definition\n got %s\nwant %s", got, want)
	}
}

// TestFixtures translates the five representative synthetic automations
// (and two more): expected definition, gaps by node path, status, and that
// the platform's own validation accepts every result.
func TestFixtures(t *testing.T) {
	cases := []struct {
		id, name, mode string
		queue          int
		status         string
		def            string
		gaps           []string
	}{
		{ // presence switch: nobody home for 3 minutes
			id: "1700000000001", name: "Niemand zu Hause: Lichter aus", mode: "single", queue: 10, status: StatusTranslatable,
			def: `{"version":1,
			 "triggers":[{"type":"state","capability_id":"cap:binary_sensor.iphone_zuhause","to":"off","for_seconds":180}],
			 "conditions":[{"type":"state","capability_id":"cap:input_boolean.gast_modus","to":"off"}],
			 "actions":[{"type":"command","capability_id":"cap:light.wohnzimmer","name":"turn_off"},
			            {"type":"command","capability_id":"cap:light.flur","name":"turn_off"},
			            {"type":"command","capability_id":"cap:switch.steckdose_tv","name":"turn_off"}]}`,
		},
		{ // motion light with wait and delay
			id: "1700000000002", name: "Flur: Licht bei Bewegung", mode: "restart", queue: 10, status: StatusTranslatable,
			def: `{"version":1,
			 "triggers":[{"type":"state","capability_id":"cap:binary_sensor.bewegung_flur","to":"on"}],
			 "conditions":[{"type":"state","capability_id":"cap:sensor.helligkeit_flur","op":"lt","value":30}],
			 "actions":[{"type":"command","capability_id":"cap:light.flur","name":"set_brightness","args":{"value":60}},
			            {"type":"wait","until":{"type":"state","capability_id":"cap:binary_sensor.bewegung_flur","to":"off","for_seconds":120},"timeout_seconds":600},
			            {"type":"delay","seconds":30},
			            {"type":"command","capability_id":"cap:light.flur","name":"turn_off"}]}`,
			gaps: []string{"note:ignored_data@actions[0].data.transition"},
		},
		{ // button double press, repeat is not translatable
			id: "1700000000003", name: "Taster Wohnzimmer: Doppelklick", mode: "queued", queue: 5, status: StatusPartial,
			def: `{"version":1,
			 "triggers":[{"type":"event","capability_id":"cap:event.taster_wohnzimmer","events":["double"]}],
			 "conditions":[],
			 "actions":[{"type":"command","capability_id":"cap:light.leselampe","name":"toggle"}]}`,
			gaps: []string{"note:event_name@triggers[0]", "gap:unsupported_action@actions[1]"},
		},
		{ // sun based cover
			id: "1700000000004", name: "Rollos bei Sonnenuntergang schließen", mode: "single", queue: 10, status: StatusTranslatable,
			def: `{"version":1,
			 "triggers":[{"type":"sun","event":"sunset","offset_minutes":-30}],
			 "conditions":[{"type":"weekday","weekdays":["mon","tue","wed","thu","fri"]},
			               {"type":"state","capability_id":"cap:cover.rollo_wohnzimmer","to":"open"}],
			 "actions":[{"type":"command","capability_id":"cap:cover.rollo_wohnzimmer","name":"close"},
			            {"type":"command","capability_id":"cap:cover.rollo_schlafzimmer","name":"set_position","args":{"value":30}}]}`,
		},
		{ // notify on leak: notify target noted, wait_template is a gap
			id: "1700000000005", name: "Wasserleck Küche", mode: "single", queue: 10, status: StatusPartial,
			def: `{"version":1,
			 "triggers":[{"type":"state","capability_id":"cap:binary_sensor.wassersensor_kueche","to":"on"}],
			 "conditions":[],
			 "actions":[{"type":"notify","level":"info","title":"Wasser!","body":"Leck in der Küche erkannt","recipients":{"admins":true}},
			            {"type":"command","capability_id":"cap:switch.wasserventil","name":"turn_off"},
			            {"type":"command","capability_id":"cap:light.flur","name":"set_color","args":{"rgb":"#ff0000"}},
			            {"type":"notify","level":"info","title":"Wasserleck Küche","body":"Leck behoben","recipients":{"admins":true}}]}`,
			gaps: []string{"note:notify_target@actions[0]", "gap:template@actions[3]", "note:notify_target@actions[4]"},
		},
		{ // legacy keys, HA start, template condition, lock
			id: "1700000000007", name: "Morgens Haustür und Licht", mode: "single", queue: 10, status: StatusPartial,
			def: `{"version":1,
			 "triggers":[{"type":"time","at":"06:30"}],
			 "conditions":[{"type":"state","capability_id":"cap:input_boolean.gast_modus","to":"on"}],
			 "actions":[{"type":"command","capability_id":"cap:light.wohnzimmer","name":"turn_on"}]}`,
			gaps: []string{"note:ha_start@trigger[0]", "gap:template@condition[0].conditions[1]", "gap:security_relevant@action[1]"},
		},
	}
	for _, c := range cases {
		t.Run(c.id, func(t *testing.T) {
			a, gaps := Translate(fixture(t, c.id), testResolver())
			if a.Name != c.name || a.RunMode != c.mode || a.QueueLimit != c.queue || a.Kind != automations.KindEvent ||
				a.Origin != automations.OriginHAImport || a.Enabled {
				t.Errorf("rule = %+v", a)
			}
			if got := Status(a, gaps); got != c.status {
				t.Errorf("status = %s, want %s (%v)", got, c.status, codes(gaps))
			}
			jsonEqual(t, a.Definition, c.def)
			if got := codes(gaps); !slices.Equal(got, c.gaps) && !(len(got) == 0 && len(c.gaps) == 0) {
				t.Errorf("gaps = %v, want %v", got, c.gaps)
			}
			if err := validate(t, a); err != nil {
				t.Errorf("platform validation: %v", err)
			}
		})
	}
}

func TestNoActionsIsUntranslatableAndSuggestsMode(t *testing.T) {
	cfg := fixture(t, "1700000000006")
	a, gaps := Translate(cfg, testResolver())
	if Status(a, gaps) != StatusUntranslatable || len(a.Definition) != 0 {
		t.Errorf("status = %s (%v)", Status(a, gaps), codes(gaps))
	}
	if !HasNoActions(cfg) {
		t.Error("HasNoActions = false for the toggle-only automation")
	}
	if HasNoActions(fixture(t, "1700000000001")) {
		t.Error("HasNoActions = true for an automation with actions")
	}
	if HasNoActions(json.RawMessage(`not json`)) {
		t.Error("HasNoActions on garbage")
	}
}

func TestUnknownEntityLeavesNodeOut(t *testing.T) {
	cfg := `{"id":"x","alias":"A","triggers":[{"trigger":"state","entity_id":["light.wohnzimmer","light.gibtsnicht"],"to":"on"}],
	  "actions":[{"action":"light.turn_on","target":{"entity_id":["light.flur","light.gibtsnicht"]}}]}`
	a, gaps := Translate(json.RawMessage(cfg), testResolver())
	if Status(a, gaps) != StatusPartial {
		t.Fatalf("status = %s", Status(a, gaps))
	}
	want := []string{"gap:unknown_entity@triggers[0].entity_id", "gap:unknown_entity@actions[0]"}
	if got := codes(gaps); !slices.Equal(got, want) {
		t.Errorf("gaps = %v", got)
	}
	if gaps[0].Detail != "light.gibtsnicht" {
		t.Errorf("detail = %q", gaps[0].Detail)
	}
	if err := validate(t, a); err != nil {
		t.Error(err)
	}
	// Nothing resolvable: no rule.
	a, _ = Translate(json.RawMessage(`{"alias":"A","triggers":[{"trigger":"state","entity_id":"light.gibtsnicht","to":"on"}],"actions":[{"delay":5}]}`), testResolver())
	if len(a.Definition) != 0 {
		t.Errorf("definition without trigger: %s", a.Definition)
	}
}

func TestTemplatesNeverBecomeScripts(t *testing.T) {
	cfg := `{"id":"x","alias":"T",
	 "triggers":[{"trigger":"template","value_template":"{{ states('sensor.x') | int > 3 }}"},
	             {"trigger":"state","entity_id":"light.flur","to":"{{ 'on' }}"},
	             {"trigger":"state","entity_id":"light.flur","to":"on"}],
	 "conditions":[{"condition":"template","value_template":"{{ true }}"}, "{{ 1 == 1 }}"],
	 "actions":[{"wait_template":"{{ true }}"},
	            {"delay":"{{ 5 }}"},
	            {"action":"light.turn_on","target":{"entity_id":"light.flur"},"data":{"brightness_pct":"{{ 50 }}"}},
	            {"action":"notify.notify","data":{"title":"{{ trigger.to_state.name }}","message":"{% if true %}x{% endif %}"}},
	            {"action":"{{ 'light.turn_on' }}","target":{"entity_id":"light.flur"}},
	            {"action":"python_script.exec","data":{"source":"import os"}},
	            {"action":"shell_command.rm"},
	            {"action":"light.turn_off","target":{"entity_id":"light.flur"}}]}`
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
	if err := json.Unmarshal(a.Definition, &d); err != nil {
		t.Fatal(err)
	}
	if len(d.Triggers) != 1 || len(d.Conditions) != 0 || len(d.Actions) != 2 {
		t.Errorf("definition = %s", a.Definition)
	}
	// The notification has fallback texts, no template text.
	if d.Actions[0].Type != "notify" || d.Actions[0].Title != "T" || d.Actions[0].Body != "T" {
		t.Errorf("notify = %+v", d.Actions[0])
	}
}

func TestSecurityAndPINAreNeverCommanded(t *testing.T) {
	res := ResolverFunc(func(id string) (Cap, bool) {
		switch id {
		case "light.pin":
			return Cap{ID: "cap:light.wohnzimmer", Type: "light", RequirePIN: true}, true
		case "light.sec":
			return Cap{ID: "cap:light.flur", Type: "light", SecurityRelevant: true}, true
		}
		return testResolver().Resolve(id)
	})
	cfg := `{"alias":"S","triggers":[{"trigger":"time","at":"07:00:00"}],
	  "actions":[{"action":"light.turn_on","target":{"entity_id":["light.pin","light.sec","light.leselampe"]}},
	             {"action":"lock.unlock","target":{"entity_id":"lock.haustuer"}},
	             {"action":"alarm_control_panel.alarm_disarm","target":{"entity_id":"alarm_control_panel.x"}}]}`
	a, gaps := Translate(json.RawMessage(cfg), res)
	if err := validate(t, a); err != nil {
		t.Fatal(err)
	}
	var codesSeen []string
	for _, g := range gaps {
		codesSeen = append(codesSeen, g.Code)
	}
	for _, want := range []string{CodePIN, CodeSecurity} {
		if !slices.Contains(codesSeen, want) {
			t.Errorf("no %s gap in %v", want, codes(gaps))
		}
	}
	var d automations.EventDefinition
	_ = json.Unmarshal(a.Definition, &d)
	if len(d.Actions) != 1 || d.Actions[0].CapabilityID != "cap:light.leselampe" {
		t.Errorf("actions = %s", a.Definition)
	}
}

func TestSizeAndDepthAreBounded(t *testing.T) {
	big := `{"alias":"x","description":"` + strings.Repeat("a", MaxConfigBytes) + `"}`
	if a, gaps := Translate(json.RawMessage(big), testResolver()); len(a.Definition) != 0 || gaps[0].Code != CodeTooLarge {
		t.Errorf("too large: %v", codes(gaps))
	}
	deep := strings.Repeat(`{"sequence":[`, 60) + `{"delay":5}` + strings.Repeat(`]}`, 60)
	cfg := `{"alias":"x","triggers":[{"trigger":"time","at":"07:00"}],"actions":[` + deep + `]}`
	if a, gaps := Translate(json.RawMessage(cfg), testResolver()); len(a.Definition) != 0 || gaps[0].Code != CodeTooDeep {
		t.Errorf("too deep: %v", codes(gaps))
	}
	// Nesting within the JSON limit but beyond the platform's: left out, valid.
	nest := `{"delay":5}`
	for i := 0; i < 15; i++ {
		nest = `{"if":[{"condition":"state","entity_id":"light.flur","state":"on"}],"then":[` + nest + `]}`
	}
	cfg = `{"alias":"x","triggers":[{"trigger":"time","at":"07:00"}],"actions":[{"delay":1},` + nest + `]}`
	a, gaps := Translate(json.RawMessage(cfg), testResolver())
	if len(a.Definition) == 0 {
		t.Fatalf("no rule: %v", codes(gaps))
	}
	if err := validate(t, a); err != nil {
		t.Errorf("deep rule invalid: %v", err)
	}
	if !slices.ContainsFunc(gaps, func(g Gap) bool { return g.Code == CodeTooDeep }) {
		t.Errorf("no too_deep gap: %v", codes(gaps))
	}
}

func TestTooManyNodesStayValid(t *testing.T) {
	var acts []string
	for i := 0; i < 150; i++ {
		acts = append(acts, `{"action":"light.toggle","target":{"entity_id":"light.flur"}}`)
	}
	cfg := `{"alias":"x","triggers":[{"trigger":"time","at":"07:00"}],"actions":[` + strings.Join(acts, ",") + `]}`
	a, gaps := Translate(json.RawMessage(cfg), testResolver())
	if err := validate(t, a); err != nil {
		t.Fatalf("invalid: %v", err)
	}
	if !slices.ContainsFunc(gaps, func(g Gap) bool { return g.Code == CodeTooMany }) {
		t.Errorf("no too_many gap: %v", codes(gaps))
	}
	// A flood of visited nodes (with nothing emitted) is cut off as well.
	cfg = `{"alias":"x","triggers":[{"trigger":"time","at":"07:00"}],"actions":[{"delay":1},` + strings.Repeat(`{"repeat":{}},`, 5000) + `{"delay":1}]}`
	a, gaps = Translate(json.RawMessage(cfg), testResolver())
	if Status(a, gaps) != StatusPartial || len(gaps) > 3000 {
		t.Errorf("flood: status %s, %d gaps", Status(a, gaps), len(gaps))
	}
}

func TestGarbageDoesNotPanicOrTranslate(t *testing.T) {
	for _, in := range []string{``, `null`, `[]`, `"x"`, `{`, `{"use_blueprint":{"path":"x.yaml"}}`,
		`{"triggers":5,"actions":"x"}`, `{"triggers":[null,1,"a",[]],"actions":[null,{}, {"action":5},{"choose":5},{"if":5},{"wait_for_trigger":5}]}`,
		`{"triggers":[{"trigger":"state"}],"actions":[{"delay":{"hours":"x"}}]}`} {
		a, gaps := Translate(json.RawMessage(in), testResolver())
		if len(a.Definition) != 0 {
			t.Errorf("%q translated to %s", in, a.Definition)
		}
		if len(gaps) == 0 {
			t.Errorf("%q: no gaps", in)
		}
	}
}

func TestStateAndNumericTriggers(t *testing.T) {
	cfg := `{"alias":"x","actions":[{"delay":1},{"action":"light.toggle","target":{"entity_id":"light.flur"}}],"triggers":[
	  {"trigger":"state","entity_id":"binary_sensor.bewegung_flur","to":"unavailable"},
	  {"trigger":"state","entity_id":"binary_sensor.bewegung_flur","to":"on","from":"unavailable"},
	  {"trigger":"state","entity_id":"binary_sensor.bewegung_flur","to":["on","off"]},
	  {"trigger":"state","entity_id":"binary_sensor.bewegung_flur","not_to":"on"},
	  {"trigger":"numeric_state","entity_id":"sensor.helligkeit_flur","above":10},
	  {"trigger":"numeric_state","entity_id":"sensor.helligkeit_flur","below":"5","for":{"minutes":1}},
	  {"trigger":"numeric_state","entity_id":"sensor.helligkeit_flur","above":10,"below":20},
	  {"trigger":"numeric_state","entity_id":"sensor.helligkeit_flur","above":"sensor.limit"},
	  {"trigger":"time_pattern","minutes":"/15"},
	  {"trigger":"time_pattern","hours":"3","minutes":"/15"},
	  {"trigger":"time","at":["06:00:30","input_datetime.x",{"entity_id":"input_datetime.y"}]},
	  {"trigger":"sun","event":"sunrise","offset":3600},
	  {"trigger":"sun","event":"sunrise","offset":"+00:00:30"},
	  {"trigger":"homeassistant","event":"shutdown"},
	  {"trigger":"mqtt","topic":"x"},
	  {"trigger":"time","at":"07:00","enabled":false}]}`
	a, gaps := Translate(json.RawMessage(cfg), testResolver())
	var d automations.EventDefinition
	if err := json.Unmarshal(a.Definition, &d); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, n := range d.Triggers {
		b, _ := json.Marshal(n)
		got = append(got, string(b))
	}
	want := []string{
		`{"type":"availability","capability_id":"cap:binary_sensor.bewegung_flur","to":"unavailable"}`,
		`{"type":"state","capability_id":"cap:sensor.helligkeit_flur","op":"gt","value":10}`,
		`{"type":"state","capability_id":"cap:sensor.helligkeit_flur","op":"lt","value":5,"for_seconds":60}`,
		`{"type":"interval","minutes":15}`,
		`{"type":"time","at":"06:00"}`,
		`{"type":"sun","event":"sunrise","offset_minutes":60}`,
		`{"type":"sun","event":"sunrise","offset_minutes":1}`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("triggers:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if err := validate(t, a); err != nil {
		t.Error(err)
	}
	wantGaps := []string{
		"gap:unsupported_option@triggers[1].from", "gap:unsupported_option@triggers[2].to", "gap:unsupported_option@triggers[3].not_to",
		"gap:unsupported_option@triggers[6]", "gap:invalid_value@triggers[7].above", "note:approximation@triggers[8]",
		"gap:unsupported_option@triggers[9].hours", "note:approximation@triggers[10].at[0]", "gap:unsupported_option@triggers[10].at[1]",
		"gap:unsupported_option@triggers[10].at[2]", "note:approximation@triggers[12].offset", "gap:unsupported_trigger@triggers[13]",
		"gap:unsupported_trigger@triggers[14]", "note:disabled_node@triggers[15]",
	}
	if g := codes(gaps); !slices.Equal(g, wantGaps) {
		t.Errorf("gaps:\n%s\nwant:\n%s", strings.Join(g, "\n"), strings.Join(wantGaps, "\n"))
	}
}

func TestConditionsAndFlow(t *testing.T) {
	cfg := `{"alias":"x","triggers":[{"trigger":"time","at":"07:00"}],
	 "conditions":[
	   {"condition":"or","conditions":[{"condition":"state","entity_id":"light.flur","state":"on"},{"condition":"numeric_state","entity_id":"sensor.helligkeit_flur","above":1,"below":9}]},
	   {"condition":"not","conditions":[{"condition":"state","entity_id":"light.flur","state":["on","off"]}]},
	   {"condition":"not","conditions":[{"condition":"template","value_template":"{{ 1 }}"}]},
	   {"condition":"time","after":"22:00:00","before":"06:00:00"},
	   {"condition":"time","after":"22:00"},
	   {"condition":"sun","after":"sunset","after_offset":"-01:00:00","before":"sunrise"},
	   {"condition":"state","entity_id":"light.flur","state":"unavailable"}],
	 "actions":[
	   {"choose":[{"conditions":[{"condition":"state","entity_id":"light.flur","state":"on"}],"sequence":[{"action":"light.turn_off","target":{"entity_id":"light.flur"}}]},
	              {"conditions":"{{ true }}","sequence":[{"delay":3}]}],
	    "default":[{"action":"light.turn_on","target":{"entity_id":"light.flur"}}]},
	   {"choose":[{"conditions":[{"condition":"template","value_template":"{{ 1 }}"}],"sequence":[{"delay":3}]}],"default":[{"delay":9}]},
	   {"if":[{"condition":"state","entity_id":"light.flur","state":"on"}],"then":[{"delay":2}],"else":[{"delay":3}]},
	   {"if":[{"condition":"template","value_template":"{{ 1 }}"}],"then":[{"delay":2}]},
	   {"condition":"state","entity_id":"light.flur","state":"on"},
	   {"sequence":[{"delay":4}]},
	   {"stop":"fertig"}]}`
	a, gaps := Translate(json.RawMessage(cfg), testResolver())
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
	  {"type":"choose","options":[{"condition":{"type":"state","capability_id":"cap:light.flur","to":"on"},"actions":[{"type":"command","capability_id":"cap:light.flur","name":"turn_off"}]}],
	   "default":[{"type":"command","capability_id":"cap:light.flur","name":"turn_on"}]},
	  {"type":"if","condition":{"type":"state","capability_id":"cap:light.flur","to":"on"},"then":[{"type":"delay","seconds":2}],"else":[{"type":"delay","seconds":3}]},
	  {"type":"if","condition":{"type":"not","items":[{"type":"state","capability_id":"cap:light.flur","to":"on"}]},"then":[{"type":"stop"}]},
	  {"type":"delay","seconds":4},
	  {"type":"stop"}]}`)
	var paths []string
	for _, g := range gaps {
		paths = append(paths, g.Code+"@"+g.Path)
	}
	for _, want := range []string{"template@conditions[2].conditions[0]", "unsupported_condition@conditions[2]",
		"unsupported_option@conditions[6].state", "template@actions[0].choose[1].conditions[0]", "unsupported_action@actions[1]",
		"unsupported_action@actions[3]"} {
		if !slices.Contains(paths, want) {
			t.Errorf("missing gap %s in %v", want, paths)
		}
	}
}

func TestServiceCalls(t *testing.T) {
	cfg := `{"alias":"x","triggers":[{"trigger":"time","at":"07:00"}],"actions":[
	  {"action":"light.turn_on","entity_id":"light.flur","data":{"color_temp_kelvin":2700,"brightness":128,"effect":"colorloop"}},
	  {"service":"homeassistant.turn_off","target":{"entity_id":["switch.steckdose_tv","light.flur"]}},
	  {"action":"light.turn_on","target":{"area_id":"flur"}},
	  {"action":"light.turn_on","data":{"entity_id":"light.flur"}},
	  {"action":"climate.set_temperature","target":{"entity_id":"climate.wohnzimmer"},"data":{"temperature":21.5,"hvac_mode":"heat"}},
	  {"action":"climate.set_hvac_mode","target":{"entity_id":"climate.wohnzimmer"},"data":{"hvac_mode":"off"}},
	  {"action":"fan.set_percentage","target":{"entity_id":"fan.bad"},"data":{"percentage":150}},
	  {"action":"media_player.volume_set","target":{"entity_id":"media_player.tv"},"data":{"volume_level":0.25}},
	  {"action":"number.set_value","target":{"entity_id":"number.helligkeit"},"data":{"value":"42"}},
	  {"action":"script.gute_nacht"},
	  {"action":"scene.turn_on","target":{"entity_id":"scene.nicht_da"}},
	  {"scene":"light.flur"},
	  {"action":"switch.turn_on","target":{"entity_id":"light.flur"}},
	  {"action":"input_boolean.turn_on","target":{"entity_id":"input_boolean.gast_modus"}}]}`
	a, gaps := Translate(json.RawMessage(cfg), testResolver())
	if err := validate(t, a); err != nil {
		t.Fatal(err)
	}
	var d automations.EventDefinition
	_ = json.Unmarshal(a.Definition, &d)
	var got []string
	for _, n := range d.Actions {
		args := ""
		if len(n.Args) > 0 {
			args = string(n.Args)
		}
		got = append(got, fmt.Sprintf("%s %s %s", strings.TrimPrefix(n.CapabilityID, "cap:"), n.Name, args))
	}
	if len(got) == 0 {
		t.Fatal("no actions")
	}
	for _, w := range []string{
		`light.flur set_color_temp {"kelvin":2700}`, `light.flur set_brightness {"value":50}`,
		`switch.steckdose_tv turn_off `, `climate.wohnzimmer set_mode {"mode":"heat"}`,
		`climate.wohnzimmer set_target_temperature {"value":21.5}`, `climate.wohnzimmer set_mode {"mode":"off"}`,
		`media_player.tv set_volume {"value":25}`, `number.helligkeit set_value {"value":42}`, `script.gute_nacht press `,
		`input_boolean.gast_modus turn_on `,
	} {
		if !slices.Contains(got, w) {
			t.Errorf("missing command %q in %q", w, got)
		}
	}
	var gapCodes []string
	for _, g := range gaps {
		gapCodes = append(gapCodes, g.Code+"@"+g.Path)
	}
	for _, w := range []string{"ignored_data@actions[0].data.effect", "target_scope@actions[2].target.area_id",
		"unsupported_service@actions[2]", "invalid_value@actions[6]", "unknown_entity@actions[10]",
		"unsupported_service@actions[11]", "unsupported_service@actions[12]"} {
		if !slices.Contains(gapCodes, w) {
			t.Errorf("missing gap %s in %v", w, gapCodes)
		}
	}
}

// TestCommandsExistForTheirType: every command the mapping produces is a
// command of the capability type the HA bridge gives the domain.
func TestCommandsExistForTheirType(t *testing.T) {
	domainType := map[string]devices.CapType{
		"light": devices.CapLight, "switch": devices.CapSwitch, "input_boolean": devices.CapSwitch, "lock": devices.CapLock,
		"cover": devices.CapCover, "climate": devices.CapClimate, "fan": devices.CapFan, "vacuum": devices.CapVacuum,
		"alarm_control_panel": devices.CapAlarm, "number": devices.CapNumber, "input_number": devices.CapNumber,
		"select": devices.CapSelect, "input_select": devices.CapSelect, "media_player": devices.CapMediaPlayer,
		"button": devices.CapButton, "scene": devices.CapButton, "script": devices.CapButton,
	}
	samples := []map[string]any{
		{}, {"brightness_pct": 40.0}, {"position": 40.0}, {"percentage": 40.0}, {"value": 4.0}, {"volume_level": 0.4},
		{"hvac_mode": "heat"}, {"temperature": 20.0}, {"option": "x"},
	}
	for domain, svcs := range services {
		typ, ok := domainType[domain]
		if !ok {
			t.Errorf("domain %s has no type in the test", domain)
			continue
		}
		offered := map[string]bool{}
		for _, c := range devices.Commands(typ) {
			offered[c.Name] = true
		}
		for svc, h := range svcs {
			produced := false
			for _, data := range samples {
				cmds, err := h(data, map[string]bool{})
				if err != nil {
					continue
				}
				for _, c := range cmds {
					produced = true
					if !offered[c.name] {
						t.Errorf("%s.%s produces %s, which %s does not offer", domain, svc, c.name, typ)
					}
				}
			}
			if !produced {
				t.Errorf("%s.%s produced nothing for any sample", domain, svc)
			}
		}
	}
}

func TestWaitForTrigger(t *testing.T) {
	cfg := `{"alias":"x","triggers":[{"trigger":"time","at":"07:00"}],"actions":[
	  {"wait_for_trigger":[{"trigger":"state","entity_id":"light.flur","to":"off"},{"trigger":"state","entity_id":"light.wohnzimmer","to":"off"}]},
	  {"wait_for_trigger":[{"trigger":"state","entity_id":"light.flur","to":"off"}],"timeout":"00:01:00","continue_on_timeout":false},
	  {"wait_for_trigger":[{"trigger":"mqtt"}]},
	  {"wait_for_trigger":[{"trigger":"state","entity_id":"light.flur","to":"off"}],"timeout":"{{ 5 }}"},
	  {"delay":0},
	  {"delay":{"hours":1,"minutes":1}}]}`
	a, gaps := Translate(json.RawMessage(cfg), testResolver())
	if err := validate(t, a); err != nil {
		t.Fatal(err)
	}
	jsonEqual(t, a.Definition, `{"version":1,"triggers":[{"type":"time","at":"07:00"}],"conditions":[],"actions":[
	  {"type":"wait","until":{"type":"state","capability_id":"cap:light.flur","to":"off"},"timeout_seconds":60,"continue_on_timeout":false},
	  {"type":"delay","seconds":3660}]}`)
	if Status(a, gaps) != StatusPartial {
		t.Error("status")
	}
}
