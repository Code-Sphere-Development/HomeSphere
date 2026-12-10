package plugins

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
)

const baseTopicSchema = `{"type":"object","properties":{"base_topic":{"type":"string"}},"additionalProperties":false}`

// The reserved topics are those in effect: the manifest's plus base_topic
// from the configuration, also while the plugin is not running.
func TestReservedMQTTTopicsFollowTheConfiguration(t *testing.T) {
	e := newEnv(t, fakeSpec{id: "z2m", builtin: true, schema: baseTopicSchema,
		extra: "needs: [mqtt]\nmqtt_topics: [zigbee2mqtt, other]\n"})
	e.start(t)
	e.waitReady(t, "z2m")
	ctx := context.Background()
	has := func(topics []string, want ...string) {
		t.Helper()
		for _, w := range want {
			if !slices.Contains(topics, w) {
				t.Errorf("%v lacks %q", topics, w)
			}
		}
	}
	has(e.host.ReservedMQTTTopics(ctx), "zigbee2mqtt", "other")
	if err := e.host.SetConfig(ctx, "z2m", json.RawMessage(`{"base_topic":"z2m"}`)); err != nil {
		t.Fatal(err)
	}
	has(e.host.ReservedMQTTTopics(ctx), "z2m", "zigbee2mqtt", "other")
	e.host.Stop()
	has(e.host.ReservedMQTTTopics(ctx), "z2m", "other")
}
