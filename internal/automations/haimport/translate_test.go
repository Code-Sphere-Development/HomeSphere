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
			 "triggers":[{"type":"state","capability_id":"cap:binary_sensor.iphone_zuhause","key":"state","to":"off","for_seconds":180}],
			 "conditions":[{"type":"state","capability_id":"cap:input_boolean.gast_modus","key":"state","to":"off"}],
			 "actions":[{"type":"command","capability_id":"cap:light.wohnzimmer","name":"turn_off"},
			            {"type":"command","capability_id":"cap:light.flur","name":"turn_off"},
			            {"type":"command","capability_id":"cap:switch.steckdose_tv","name":"turn_off"}]}`,
		},
		{ // motion light with wait and delay
			id: "1700000000002", name: "Flur: Licht bei Bewegung", mode: "restart", queue: 10, status: StatusTranslatable,
			def: `{"version":1,
			 "triggers":[{"type":"state","capability_id":"cap:binary_sensor.bewegung_flur","key":"state","to":"on"}],
			 "conditions":[{"type":"state","capability_id":"cap:sensor.helligkeit_flur","key":"state","op":"lt","value":30}],
			 "actions":[{"type":"command","capability_id":"cap:light.flur","name":"set_brightness","args":{"value":60}},
			            {"type":"wait","until":{"type":"state","capability_id":"cap:binary_sensor.bewegung_flur","key":"state","to":"off","for_seconds":120},"timeout_seconds":600},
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
			gaps: []string{"note:event_name@triggers[0]", "omit:unsupported_action@actions[1]"},
		},
		{ // sun based cover
			id: "1700000000004", name: "Rollos bei Sonnenuntergang schließen", mode: "single", queue: 10, status: StatusTranslatable,
			def: `{"version":1,
			 "triggers":[{"type":"sun","event":"sunset","offset_minutes":-30}],
			 "conditions":[{"type":"weekday","weekdays":["mon","tue","wed","thu","fri"]},
			               {"type":"state","capability_id":"cap:cover.rollo_wohnzimmer","key":"state","to":"open"}],
			 "actions":[{"type":"command","capability_id":"cap:cover.rollo_wohnzimmer","name":"close"},
			            {"type":"command","capability_id":"cap:cover.rollo_schlafzimmer","name":"set_position","args":{"value":30}}]}`,
		},
		{ // notify on leak: notify target noted, wait_template is a gap
			id: "1700000000005", name: "Wasserleck Küche", mode: "single", queue: 10, status: StatusPartial,
			def: `{"version":1,
			 "triggers":[{"type":"state","capability_id":"cap:binary_sensor.wassersensor_kueche","key":"state","to":"on"}],
			 "conditions":[],
			 "actions":[{"type":"notify","level":"info","title":"Wasser!","body":"Leck in der Küche erkannt","recipients":{"admins":true}},
			            {"type":"command","capability_id":"cap:switch.wasserventil","name":"turn_off"},
			            {"type":"command","capability_id":"cap:light.flur","name":"set_color","args":{"rgb":"#ff0000"}}]}`,
			gaps: []string{"note:notify_target@actions[0]", "omit:template@actions[3]", "omit:cut_after_gap@actions[4]"},
		},
		{ // legacy keys: the template inside the or loosens the condition, so no rule
			id: "1700000000007", name: "Morgens Haustür und Licht", mode: "single", queue: 10, status: StatusUntranslatable,
			gaps: []string{"note:ha_start@trigger[0]", "omit:template@condition[0].conditions[1]", "omit:incomplete_condition@condition[0]",
				"loosened:incomplete_condition@condition[0]", "omit:security_relevant@action[1]"},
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
			if c.def == "" {
				if len(a.Definition) != 0 {
					t.Errorf("definition = %s", a.Definition)
				}
			} else {
				jsonEqual(t, a.Definition, c.def)
			}
			if got := codes(gaps); !slices.Equal(got, c.gaps) && !(len(got) == 0 && len(c.gaps) == 0) {
				t.Errorf("gaps = %v, want %v", got, c.gaps)
			}
			if c.def != "" {
				if err := validate(t, a); err != nil {
					t.Errorf("platform validation: %v", err)
				}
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
	want := []string{"omit:unknown_entity@triggers[0].entity_id", "omit:unknown_entity@actions[0]"}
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
		`{"type":"state","capability_id":"cap:sensor.helligkeit_flur","key":"state","op":"gt","value":10}`,
		`{"type":"state","capability_id":"cap:sensor.helligkeit_flur","key":"state","op":"lt","value":5,"for_seconds":60}`,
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
		"omit:unsupported_option@triggers[1].from", "omit:unsupported_option@triggers[2].to", "omit:unsupported_option@triggers[3].not_to",
		"omit:unsupported_option@triggers[6]", "omit:invalid_value@triggers[7].above", "note:approximation@triggers[8]",
		"omit:unsupported_option@triggers[9].hours", "note:approximation@triggers[10].at[0]", "omit:unsupported_option@triggers[10].at[1]",
		"omit:unsupported_option@triggers[10].at[2]", "note:approximation@triggers[12].offset", "omit:unsupported_trigger@triggers[13]",
		"omit:unsupported_trigger@triggers[14]", "note:disabled_node@triggers[15]",
	}
	if g := codes(gaps); !slices.Equal(g, wantGaps) {
		t.Errorf("gaps:\n%s\nwant:\n%s", strings.Join(g, "\n"), strings.Join(wantGaps, "\n"))
	}
}

func TestServiceCalls(t *testing.T) {
	cfg := `{"alias":"x","triggers":[{"trigger":"time","at":"07:00"}],"actions":[
	  {"action":"light.turn_on","entity_id":"light.flur","data":{"color_temp_kelvin":2700,"brightness":128}},
	  {"action":"light.turn_on","entity_id":"light.flur","data":{"brightness_step_pct":10}},
	  {"service":"homeassistant.turn_off","target":{"entity_id":["switch.steckdose_tv","light.flur"]}},
	  {"action":"light.turn_on","target":{"area_id":"flur"}},
	  {"action":"light.turn_on","data":{"entity_id":"light.flur"}},
	  {"action":"climate.set_temperature","target":{"entity_id":"climate.wohnzimmer"},"data":{"temperature":21.5,"hvac_mode":"heat"}},
	  {"action":"climate.set_hvac_mode","target":{"entity_id":"climate.wohnzimmer"},"data":{"hvac_mode":"off"}},
	  {"action":"fan.set_percentage","target":{"entity_id":"fan.bad"},"data":{"percentage":150}},
	  {"action":"media_player.volume_set","target":{"entity_id":"media_player.tv"},"data":{"volume_level":0.25}},
	  {"action":"number.set_value","target":{"entity_id":"number.helligkeit"},"data":{"value":"42"}},
	  {"action":"script.turn_on","target":{"entity_id":"script.gute_nacht"}},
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
	if !strings.Contains(string(a.Definition), `{"type":"brightness_step","capability_id":"cap:light.flur","step":10}`) {
		t.Errorf("no relative brightness action in %s", a.Definition)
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
	for _, w := range []string{"target_scope@actions[3].target.area_id",
		"unsupported_service@actions[3]", "invalid_value@actions[7]", "unknown_entity@actions[11]",
		"unsupported_service@actions[12]", "unsupported_service@actions[13]"} {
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
