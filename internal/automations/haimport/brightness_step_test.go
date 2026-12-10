package haimport

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestBrightnessStepImport(t *testing.T) {
	cfg := `{"alias":"Dimmen","triggers":[{"trigger":"time","at":"07:00:00"}],"actions":[
	  {"action":"light.turn_on","target":{"entity_id":["light.flur","light.wohnzimmer"]},"data":{"brightness_step_pct":15}},
	  {"action":"light.turn_on","target":{"entity_id":"light.flur"},"data":{"brightness_step_pct":-20,"transition":2}},
	  {"action":"light.turn_on","target":{"entity_id":"light.flur"},"data":{"brightness_step":-51}},
	  {"action":"light.turn_on","target":{"entity_id":"light.flur"},"data":{"brightness_step_pct":150}},
	  {"action":"light.turn_on","target":{"entity_id":"light.flur"},"data":{"brightness_step_pct":0}},
	  {"action":"light.turn_on","target":{"entity_id":"light.flur"},"data":{"brightness_step_pct":10,"brightness_pct":50}},
	  {"action":"light.turn_on","target":{"entity_id":"light.flur"},"data":{"brightness_step_pct":"{{ x }}"}}]}`
	a, gaps := Translate(json.RawMessage(cfg), testResolver())
	want := []string{"note:ignored_data@actions[1].data.transition", "omit:invalid_value@actions[3]", "omit:invalid_value@actions[4]",
		"omit:invalid_value@actions[5]", "omit:template@actions[6]"}
	if got := codes(gaps); !slices.Equal(got, want) {
		t.Errorf("gaps %v, want %v", got, want)
	}
	jsonEqual(t, a.Definition, `{"version":1,"triggers":[{"type":"time","at":"07:00"}],"conditions":[],"actions":[
	  {"type":"brightness_step","capability_id":"cap:light.flur","step":15},
	  {"type":"brightness_step","capability_id":"cap:light.wohnzimmer","step":15},
	  {"type":"brightness_step","capability_id":"cap:light.flur","step":-20},
	  {"type":"brightness_step","capability_id":"cap:light.flur","step":-20}]}`)
	if err := validate(t, a); err != nil {
		t.Errorf("platform validation: %v", err)
	}
}
