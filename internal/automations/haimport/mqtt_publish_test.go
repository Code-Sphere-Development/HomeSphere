package haimport

import (
	"encoding/json"
	"slices"
	"testing"
)

// mqtt.publish is a gap: the action needs allow_security, which an import
// never grants.
func TestMQTTPublishIsLeftToTheAdministrator(t *testing.T) {
	cfg := `{"alias":"Wand","triggers":[{"trigger":"time","at":"07:00:00"}],"actions":[
	  {"action":"mqtt.publish","data":{"topic":"magicmirror/light","payload":"ON"}},
	  {"action":"light.turn_on","target":{"entity_id":"light.flur"}}]}`
	a, gaps := Translate(json.RawMessage(cfg), testResolver())
	if want := []string{"omit:security_relevant@actions[0]"}; !slices.Equal(codes(gaps), want) {
		t.Errorf("gaps %v, want %v", codes(gaps), want)
	}
	jsonEqual(t, a.Definition, `{"version":1,"triggers":[{"type":"time","at":"07:00"}],"conditions":[],"actions":[
	  {"type":"command","capability_id":"cap:light.flur","name":"turn_on"}]}`)
}
