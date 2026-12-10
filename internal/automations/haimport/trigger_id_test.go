package haimport

import (
	"encoding/json"
	"slices"
	"testing"

	"smarthome/internal/automations"
)

// HA ids on triggers become platform trigger ids; condition: trigger in a
// choose becomes a trigger condition on them, so the choose is importable.
func TestTriggerIDsAndConditionTrigger(t *testing.T) {
	cfg := `{"id":"t1","alias":"Taster","mode":"queued",
	  "triggers":[
	    {"trigger":"state","entity_id":"binary_sensor.bewegung_flur","to":"on","id":"an"},
	    {"trigger":"state","entity_id":"binary_sensor.bewegung_flur","to":"off","for":"00:00:10","id":"aus"},
	    {"trigger":"time","at":"07:00:00","id":"aus"}],
	  "actions":[{"choose":[
	      {"conditions":[{"condition":"trigger","id":"an"}],"sequence":[{"action":"light.turn_on","target":{"entity_id":"light.flur"}}]},
	      {"conditions":[{"condition":"trigger","id":["aus","gibtsnicht"]}],"sequence":[{"action":"light.turn_off","target":{"entity_id":"light.flur"}}]}]}]}`
	a, gaps := Translate(json.RawMessage(cfg), testResolver())
	if got := Status(a, gaps); got != StatusTranslatable {
		t.Fatalf("status %s: %v", got, codes(gaps))
	}
	want := []string{"note:unknown_trigger_id@actions[0].choose[1].conditions[0].id[1]"}
	if got := codes(gaps); !slices.Equal(got, want) {
		t.Errorf("gaps %v, want %v", got, want)
	}
	jsonEqual(t, a.Definition, `{"version":1,
	  "triggers":[
	    {"type":"state","capability_id":"cap:binary_sensor.bewegung_flur","key":"state","to":"on","id":"an"},
	    {"type":"state","capability_id":"cap:binary_sensor.bewegung_flur","key":"state","to":"off","for_seconds":10,"id":"aus"},
	    {"type":"time","at":"07:00","id":"aus-2"}],
	  "conditions":[],
	  "actions":[
	    {"type":"if","condition":{"type":"trigger","ids":["an"]},
	     "then":[{"type":"command","capability_id":"cap:light.flur","name":"turn_on"}],
	     "else":[{"type":"if","condition":{"type":"trigger","ids":["aus","aus-2"]},
	              "then":[{"type":"command","capability_id":"cap:light.flur","name":"turn_off"}]}]}]}`)
	if err := validate(t, a); err != nil {
		t.Fatalf("platform validation: %v", err)
	}
}

// A condition on a trigger that was left out cannot hold; without any usable
// id it is incomplete (a guard is never loosened), so the option is dropped.
func TestConditionTriggerOfOmittedTrigger(t *testing.T) {
	cfg := `{"alias":"X","triggers":[
	    {"trigger":"state","entity_id":"light.gibtsnicht","to":"on","id":"weg"},
	    {"trigger":"time","at":"07:00:00","id":"morgen"}],
	  "conditions":[{"condition":"trigger","id":"morgen"}],
	  "actions":[{"action":"light.turn_on","target":{"entity_id":"light.leselampe"}},{"choose":[
	      {"conditions":[{"condition":"trigger","id":"weg"}],"sequence":[{"action":"light.turn_on","target":{"entity_id":"light.flur"}}]},
	      {"conditions":[{"condition":"trigger","id":"morgen"}],"sequence":[{"action":"light.turn_off","target":{"entity_id":"light.flur"}}]}]}]}`
	a, gaps := Translate(json.RawMessage(cfg), testResolver())
	if got := Status(a, gaps); got != StatusPartial {
		t.Fatalf("status %s: %v", got, codes(gaps))
	}
	var d automations.EventDefinition
	if err := json.Unmarshal(a.Definition, &d); err != nil {
		t.Fatal(err)
	}
	if len(d.Triggers) != 1 || d.Triggers[0].ID != "morgen" || len(d.Conditions) != 1 || d.Conditions[0].Type != "trigger" {
		t.Fatalf("definition %s", a.Definition)
	}
	// The first option is lost, so the second one is cut too: only the
	// action before the choose remains.
	if len(d.Actions) != 1 || d.Actions[0].Type != "command" {
		t.Fatalf("actions %s", a.Definition)
	}
}

func TestTriggerIDsAreOnlyTakenFromTheRulesOwnTriggers(t *testing.T) {
	// The id of a trigger inside wait_for_trigger is dropped (it would not
	// be one of the rule's triggers), and an unusable id is noted.
	cfg := `{"alias":"W","triggers":[{"trigger":"time","at":"07:00:00","id":"ok"},
	      {"trigger":"time","at":"08:00:00","id":"  "}],
	  "actions":[{"wait_for_trigger":[{"trigger":"state","entity_id":"light.flur","to":"on","id":"drin"}],"timeout":60},
	             {"action":"light.turn_on","target":{"entity_id":"light.flur"}}]}`
	a, gaps := Translate(json.RawMessage(cfg), testResolver())
	if Status(a, gaps) == StatusUntranslatable {
		t.Fatalf("untranslatable: %v", codes(gaps))
	}
	var d automations.EventDefinition
	if err := json.Unmarshal(a.Definition, &d); err != nil {
		t.Fatal(err)
	}
	if d.Triggers[0].ID != "ok" || d.Triggers[1].ID != "" {
		t.Errorf("trigger ids %q %q", d.Triggers[0].ID, d.Triggers[1].ID)
	}
	if d.Actions[0].Until == nil || d.Actions[0].Until.ID != "" {
		t.Errorf("wait trigger %+v", d.Actions[0].Until)
	}
	if !slices.Contains(codes(gaps), "note:invalid_value@triggers[1].id") {
		t.Errorf("gaps %v", codes(gaps))
	}
	if err := validate(t, a); err != nil {
		t.Error(err)
	}
}
