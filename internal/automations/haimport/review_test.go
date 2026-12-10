package haimport

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

type selfResolver struct {
	autoResolver
	self string
}

func (r selfResolver) SelfEntity() string { return r.self }

// An automation that turns itself off (or asks for its own state) gets a gap
// of its own; the others are still switched.
func TestSelfReferenceIsAGap(t *testing.T) {
	res := selfResolver{autoResolver{testResolver(), map[string]string{"automation.praesenz": "rule-1", "automation.ich": "rule-9"}}, "automation.ich"}
	cfg := `{"alias":"Ich","triggers":[{"trigger":"time","at":"07:00:00"}],
	  "conditions":[{"condition":"state","entity_id":"automation.ich","state":"on"}],
	  "actions":[{"action":"automation.turn_off","target":{"entity_id":["automation.ich","automation.praesenz"]}},
	             {"action":"light.turn_on","target":{"entity_id":"light.flur"}}]}`
	a, gaps := Translate(json.RawMessage(cfg), res)
	got := codes(gaps)
	if !slices.Contains(got, "omit:self_reference@actions[0]") || !slices.Contains(got, "omit:self_reference@conditions[0].entity_id") {
		t.Fatalf("gaps %v", got)
	}
	if Status(a, gaps) != StatusUntranslatable {
		t.Fatalf("status %s", Status(a, gaps))
	}
	// Without the condition the rest is translated; the self call is only left out.
	a, gaps = Translate(json.RawMessage(`{"alias":"Ich","triggers":[{"trigger":"time","at":"07:00:00"}],
	  "actions":[{"action":"automation.turn_off","target":{"entity_id":["automation.ich","automation.praesenz"]}}]}`), res)
	jsonEqual(t, a.Definition, `{"version":1,"triggers":[{"type":"time","at":"07:00"}],"conditions":[],"actions":[
	  {"type":"automation","automation_ids":["rule-1"],"enabled":false}]}`)
	if want := []string{"omit:self_reference@actions[0]"}; !slices.Equal(codes(gaps), want) {
		t.Fatalf("gaps %v", codes(gaps))
	}
}

// A trigger without id: has the index as id in HA; condition: trigger "1"
// names the second trigger.
func TestDefaultTriggerIDIsTheIndex(t *testing.T) {
	cfg := `{"alias":"Index","triggers":[
	    {"trigger":"state","entity_id":"binary_sensor.bewegung_flur","to":"on"},
	    {"trigger":"state","entity_id":"binary_sensor.bewegung_flur","to":"off"},
	    {"trigger":"time","at":"07:00:00","id":"morgen"}],
	  "actions":[{"choose":[
	    {"conditions":[{"condition":"trigger","id":"1"}],"sequence":[{"action":"light.turn_off","target":{"entity_id":"light.flur"}}]},
	    {"conditions":[{"condition":"trigger","id":["0","morgen"]}],"sequence":[{"action":"light.turn_on","target":{"entity_id":"light.flur"}}]}]}]}`
	a, gaps := Translate(json.RawMessage(cfg), testResolver())
	if Status(a, gaps) != StatusTranslatable {
		t.Fatalf("status %s %v", Status(a, gaps), codes(gaps))
	}
	jsonEqual(t, a.Definition, `{"version":1,"triggers":[
	    {"type":"state","capability_id":"cap:binary_sensor.bewegung_flur","key":"state","to":"on","id":"0"},
	    {"type":"state","capability_id":"cap:binary_sensor.bewegung_flur","key":"state","to":"off","id":"1"},
	    {"type":"time","at":"07:00","id":"morgen"}],"conditions":[],"actions":[
	  {"type":"if","condition":{"type":"trigger","ids":["1"]},"then":[{"type":"command","capability_id":"cap:light.flur","name":"turn_off"}],
	   "else":[{"type":"if","condition":{"type":"trigger","ids":["0","morgen"]},"then":[{"type":"command","capability_id":"cap:light.flur","name":"turn_on"}]}]}]}`)
	// Triggers nobody names get no id (nothing changes for existing imports).
	b, _ := Translate(json.RawMessage(`{"alias":"x","triggers":[{"trigger":"time","at":"07:00:00"}],"actions":[{"action":"light.turn_on","target":{"entity_id":"light.flur"}}]}`), testResolver())
	if strings.Contains(string(b.Definition), `"id"`) {
		t.Fatalf("definition %s", b.Definition)
	}
}
