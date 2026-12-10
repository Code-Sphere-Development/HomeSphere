package haimport

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"smarthome/internal/automations"
)

type adminRefs struct{ testRefs }

func (adminRefs) OwnerIsAdmin(context.Context, string) (bool, error) { return true, nil }

func TestMQTTPublishImport(t *testing.T) {
	cfg := `{"alias":"Wand","triggers":[{"trigger":"time","at":"07:00:00"}],"actions":[
	  {"action":"mqtt.publish","data":{"topic":"magicmirror/light","payload":"ON","retain":true,"qos":1}},
	  {"action":"mqtt.publish","data":{"topic":"magicmirror/count","payload":42}},
	  {"action":"mqtt.publish","data":{"topic":"magicmirror/clear"}},
	  {"action":"mqtt.publish","data":{"topic":"{{ t }}","payload":"x"}},
	  {"action":"mqtt.publish","data":{"topic":"a/#","payload":"x"}},
	  {"action":"mqtt.publish","data":{"topic":"a/b","payload":"{{ x }}"}},
	  {"action":"mqtt.publish","data":{"topic":"a/b","payload":"x","qos":3}},
	  {"action":"mqtt.publish","data":{"topic":"a/b","payload":"x","evaluate_payload":true}},
	  {"action":"mqtt.publish","data":{"payload":"x"}},
	  {"action":"mqtt.publish","data":{"topic":"a/b","payload":{"k":1}}}]}`
	a, gaps := Translate(json.RawMessage(cfg), testResolver())
	want := []string{"omit:template@actions[3].data.topic", "omit:invalid_value@actions[4].data.topic", "omit:template@actions[5].data.payload",
		"omit:invalid_value@actions[6].data.qos", "omit:ignored_data@actions[7].data.evaluate_payload", "omit:invalid_value@actions[8].data.topic",
		"omit:invalid_value@actions[9].data.payload"}
	if got := codes(gaps); !slices.Equal(got, want) {
		t.Errorf("gaps %v, want %v", got, want)
	}
	jsonEqual(t, a.Definition, `{"version":1,"triggers":[{"type":"time","at":"07:00"}],"conditions":[],"actions":[
	  {"type":"mqtt_publish","topic":"magicmirror/light","payload":"ON","retain":true,"qos":1},
	  {"type":"mqtt_publish","topic":"magicmirror/count","payload":"42"},
	  {"type":"mqtt_publish","topic":"magicmirror/clear"}]}`)
	a.OwnerUserID, a.OriginRef = "owner", "ha-id"
	if err := automations.Validate(a, adminRefs{}); err != nil {
		t.Errorf("platform validation: %v", err)
	}
	// Only an administrator owner may have such a rule.
	if err := validate(t, a); err == nil {
		t.Error("a rule of a non-administrator publishing MQTT was accepted")
	}
}
