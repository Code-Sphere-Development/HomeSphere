package automations

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"smarthome/internal/audit"
	"smarthome/internal/mqtt"
	"smarthome/internal/policy"
)

// fakeMQTT records what a rule publishes (no broker, no network).
type fakeMQTT struct {
	mu   sync.Mutex
	sent []published
	err  error
}

type published struct {
	Topic, Payload string
	Retain         bool
	QoS            byte
}

func (m *fakeMQTT) Publish(topic string, payload []byte, retain bool, qos byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return m.err
	}
	m.sent = append(m.sent, published{topic, string(payload), retain, qos})
	return nil
}

func (m *fakeMQTT) take() []published {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.sent
	m.sent = nil
	return out
}

func pub(topic, payloadJSON string) string {
	return fmt.Sprintf(`{"type":"mqtt_publish","topic":%q,"payload":%s}`, topic, payloadJSON)
}

// secRule is a rule that may publish (MQTT needs allow_security).
func secRule(def string) Automation {
	a := rule(def)
	a.AllowSecurity = true
	return a
}

func TestValidateMQTTPublish(t *testing.T) {
	for _, ok := range []string{
		pub("home/light", `"on"`),
		`{"type":"mqtt_publish","topic":"a/b","payload":"{\"d\":\"{device}\",\"v\":\"{value}\",\"s\":{\"x\":1}}","format":"json","retain":true,"qos":2,"continue_on_error":true}`,
		`{"type":"mqtt_publish","topic":"a/b"}`, // an empty payload (clears a retained message)
		`{"type":"mqtt_publish","topic":"a/b","payload":"{state:lamp}"}`,
	} {
		if err := Validate(secRule(eventDef(okTrigger, ``, ok)), newRefs()); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, c := range []struct{ name, action, code string }{
		{"no topic", `{"type":"mqtt_publish","payload":"x"}`, CodeMissingField},
		{"wildcard", pub("a/#", `"x"`), CodeInvalidValue},
		{"internal topic", pub("$SYS/x", `"x"`), CodeInvalidValue},
		{"qos", `{"type":"mqtt_publish","topic":"a","qos":3}`, CodeInvalidValue},
		{"negative qos", `{"type":"mqtt_publish","topic":"a","qos":-1}`, CodeInvalidValue},
		{"format", `{"type":"mqtt_publish","topic":"a","format":"xml"}`, CodeInvalidValue},
		{"json payload that is no json", `{"type":"mqtt_publish","topic":"a","payload":"on","format":"json"}`, CodeInvalidValue},
		{"placeholder outside a json string", `{"type":"mqtt_publish","topic":"a","payload":"{\"t\": {value}}","format":"json"}`, CodeInvalidValue},
		{"payload too large", `{"type":"mqtt_publish","topic":"a","payload":"` + strings.Repeat("x", mqtt.MaxPublishPayload+1) + `"}`, CodeInvalidValue},
		{"unknown capability in the payload", `{"type":"mqtt_publish","topic":"a","payload":"{state:ghost}"}`, CodeUnknownRef},
	} {
		wantCode(t, Validate(secRule(eventDef(okTrigger, ``, c.action)), newRefs()), c.code)
	}
	// Only for rules of administrators.
	refs := newRefs()
	refs.nonAdmins = map[string]bool{"u1": true}
	wantCode(t, Validate(secRule(eventDef(okTrigger, ``, pub("a/b", `"x"`))), refs), CodeOwnerNotAdmin)
}

func TestMQTTPublishAction(t *testing.T) {
	f := newEngineFixture(t)
	temp, _ := addThermometer(t, f)
	a := f.rule(t, RunQueued, true,
		`{"type":"state","capability_id":"`+temp+`","op":"gt","value":20,"id":"warm"}`, ``,
		`{"type":"mqtt_publish","topic":"wall/temperature","payload":"{device}: {value} ({trigger_id}) lamp {state:$lamp}","retain":true,"qos":1}`)
	f.report(t, "temp", `{"value":21.5}`)
	tr := f.waitTraces(t, a.ID, 1)[0]
	if tr.Result != ResultOK {
		t.Fatalf("%s %s", tr.Result, tr.Steps)
	}
	got := f.mqtt.take()
	if len(got) != 1 || got[0] != (published{"wall/temperature", "Thermometer: 21,5 °C (warm) lamp aus", true, 1}) {
		t.Fatalf("published %+v", got)
	}
	// Audited with topic and size, not the payload, and not as security relevant.
	list, _, err := f.audit.List(context.Background(), audit.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range list {
		if e.Action == "mqtt.publish" {
			found = true
			if e.SecurityRelevant || e.TargetName != "wall/temperature" || strings.Contains(fmt.Sprint(e.Details), "Thermometer") {
				t.Errorf("audit entry %+v", e)
			}
		}
	}
	if !found {
		t.Fatal("no audit entry")
	}
}

// In the json format the values of placeholders are escaped, so a device
// name cannot break out of the string or add fields.
func TestMQTTPublishJSONEscapesValues(t *testing.T) {
	f := newEngineFixture(t)
	_, text := addThermometer(t, f)
	f.report(t, "text", `{"value":"x\" , \"admin\": true, \"y\":\"\\"}`)
	a := f.rule(t, RunQueued, true, pressTrigger, ``,
		`{"type":"mqtt_publish","topic":"t","format":"json","payload":"{\"text\":\"{state:`+text+`}\",\"n\":1}"}`)
	f.press(t, "press")
	tr := f.waitTraces(t, a.ID, 1)[0]
	if tr.Result != ResultOK {
		t.Fatalf("%s %s", tr.Result, tr.Steps)
	}
	got := f.mqtt.take()
	if len(got) != 1 {
		t.Fatalf("published %+v", got)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(got[0].Payload), &doc); err != nil {
		t.Fatalf("payload %q is no JSON: %v", got[0].Payload, err)
	}
	if len(doc) != 2 || doc["n"] != 1.0 || doc["text"] != `x" , "admin": true, "y":"\` {
		t.Fatalf("document %v", doc)
	}
}

func TestMQTTPublishFailuresAndRights(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	a := f.rule(t, RunQueued, true, pressTrigger, ``, pub("a/b", `"x"`)+`,`+fanOn)
	// The broker is not running: the step says unavailable and the run ends.
	f.mqtt.err = mqtt.ErrNotRunning
	f.press(t, "press")
	tr := f.waitTraces(t, a.ID, 1)[0]
	if tr.Result != ResultError || stepAt(t, tr, "actions[0]").Result != StepUnavailable {
		t.Fatalf("not running: %s %s", tr.Result, tr.Steps)
	}
	wantCalls(t, f.sim.taken())
	// Dry run publishes nothing.
	f.mqtt.err = nil
	dry, err := f.eng.DryRun(ctx, a.ID, nil)
	if err != nil || stepAt(t, dry, "actions[0]").Result != StepWouldRun || len(f.mqtt.take()) != 0 {
		t.Fatalf("dry run: %v %s", err, dry.Steps)
	}
	// The owner is no administrator any more: refused at run time.
	f.adminUser(t, "second")
	u, err := f.ident.GetUser(ctx, f.owner.UserID)
	if err != nil {
		t.Fatal(err)
	}
	u.IsAdmin = false
	if err := f.ident.UpdateUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	f.press(t, "press")
	tr = f.waitTraces(t, a.ID, 2)[1]
	if tr.Result != ResultRefused || stepAt(t, tr, "actions[0]").Reason != ReasonOwnerNotAdmin || len(f.mqtt.take()) != 0 {
		t.Fatalf("demoted owner: %s %s", tr.Result, tr.Steps)
	}
}

// An engine without a broker cannot publish.
func TestMQTTPublishWithoutABroker(t *testing.T) {
	f := newEngineFixture(t)
	a := f.rule(t, RunQueued, true, pressTrigger, ``, pub("a/b", `"x"`))
	plain := NewEngine(EngineDeps{Store: f.svc, Devices: f.reg, Bus: f.bus, Helpers: f.help, Users: policy.NewIdentityLookup(f.ident),
		Clock: f.clock, Location: time.UTC})
	tr, err := plain.DryRun(context.Background(), a.ID, nil)
	if err != nil || tr.Result != ResultError || stepAt(t, tr, "actions[0]").Reason != ReasonUnsupported {
		t.Fatalf("%v %s %s", err, tr.Result, tr.Steps)
	}
}

// Topics of plugins and of the core are not for rules, and publishing needs
// allow_security, as steering a device behind a PIN or a lock does.
func TestMQTTPublishGuardsTopicsAndNeedsPermission(t *testing.T) {
	// Saving: reserved topics and the missing permission.
	wantCode(t, Validate(secRule(eventDef(okTrigger, ``, pub("smarthome/x", `"x"`))), newRefs()), CodeInvalidValue)
	wantCode(t, Validate(rule(eventDef(okTrigger, ``, pub("a/b", `"x"`))), newRefs()), CodeSecurityNotAllow)

	f := newEngineFixture(t)
	f.svc.UseTopicGuard(func(_ context.Context, topic string) error { return CheckReservedTopic(topic, []string{"zigbee2mqtt"}) })
	ctx := context.Background()
	wantCode(t, func() error {
		_, err := f.svc.Draft(ctx, NewRule{Name: "x", Kind: KindEvent, OwnerUserID: f.owner.UserID, AllowSecurity: true,
			Definition: []byte(eventDef(`{"type":"event","capability_id":"`+f.caps["button"]+`","events":["press"]}`, ``, pub("zigbee2mqtt/bridge/request/permit_join", `"x"`)))})
		return err
	}(), CodeInvalidValue)
	for _, bad := range []string{"zigbee2mqtt", "zigbee2mqtt/Lampe/set", "smarthome/a", "homesphere"} {
		if f.svc.CheckPublishTopic(ctx, bad) == nil {
			t.Errorf("%s allowed", bad)
		}
	}
	if err := f.svc.CheckPublishTopic(ctx, "zigbee2mqttx/a"); err != nil {
		t.Errorf("a neighbour name is no prefix: %v", err)
	}

	// Running: a plugin can come after saving (guard asked again), and a rule without the permission is refused.
	a := f.rule(t, RunQueued, true, pressTrigger, ``, pub("late/plugin/set", `"x"`))
	f.press(t, "press")
	f.waitTraces(t, a.ID, 1)
	if len(f.mqtt.take()) != 1 {
		t.Fatal("not published before the plugin existed")
	}
	f.svc.UseTopicGuard(func(_ context.Context, topic string) error { return CheckReservedTopic(topic, []string{"late/plugin"}) })
	f.press(t, "press")
	tr := f.waitTraces(t, a.ID, 2)[1]
	if s := stepAt(t, tr, "actions[0]"); tr.Result != ResultRefused || s.Reason != ReasonReservedTopic || len(f.mqtt.take()) != 0 {
		t.Fatalf("reserved topic at run time: %s %s", tr.Result, tr.Steps)
	}
	// A stored rule that lost its permission is refused too.
	if _, err := f.db.Exec(`UPDATE automations SET allow_security = 0, revision = revision + 1 WHERE id = ?`, a.ID); err != nil {
		t.Fatal(err)
	}
	f.svc.UseTopicGuard(nil)
	if err := f.eng.Reload(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	f.press(t, "press")
	tr = f.waitTraces(t, a.ID, 3)[2]
	if s := stepAt(t, tr, "actions[0]"); s.Reason != ReasonSecurity || len(f.mqtt.take()) != 0 {
		t.Fatalf("without the permission: %s %s", tr.Result, tr.Steps)
	}
}
