package fakez2m

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"

	"smarthome/internal/mqtt"
	"smarthome/internal/store"
)

const deviceJSON = `{"ieee_address":"0x54ef4410004e5f6a","type":"Router","friendly_name":"Lampe","supported":true,
 "interview_state":"SUCCESSFUL","definition":{"model":"M","vendor":"V","exposes":[]}}`

type env struct {
	url, user, pass string
	fake            *Fake
	client          paho.Client
	mu              sync.Mutex
	msgs            []msg
}

type msg struct {
	Topic    string
	Payload  string
	Retained bool
}

func setup(t *testing.T) *env {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	b, err := mqtt.New(db, mqtt.Options{LocalAddr: "127.0.0.1:0", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	user, pass, _ := b.IssueSessionAccount("fake", []string{"zigbee2mqtt"})
	e := &env{url: b.LocalURL(), user: user, pass: pass}

	// A test client that watches everything; it connects first so it also
	// sees what the fake publishes at startup (retained or not).
	o := paho.NewClientOptions().AddBroker(e.url).SetUsername(user).SetPassword(pass).SetClientID("watcher").SetCleanSession(true)
	e.client = paho.NewClient(o)
	if tok := e.client.Connect(); !tok.WaitTimeout(5*time.Second) || tok.Error() != nil {
		t.Fatalf("connect: %v", tok.Error())
	}
	t.Cleanup(func() { e.client.Disconnect(0) })
	e.client.Subscribe("zigbee2mqtt/#", 1, func(_ paho.Client, m paho.Message) {
		e.mu.Lock()
		e.msgs = append(e.msgs, msg{m.Topic(), string(m.Payload()), m.Retained()})
		e.mu.Unlock()
	}).Wait()

	e.fake = New(e.url, user, pass, "zigbee2mqtt", []byte(deviceJSON))
	ctx, cancel := context.WithCancel(context.Background())
	if err := e.fake.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); e.fake.Stop() })
	return e
}

func (e *env) publish(t *testing.T, topic, payload string) {
	t.Helper()
	if tok := e.client.Publish("zigbee2mqtt/"+topic, 1, false, payload); !tok.WaitTimeout(5*time.Second) || tok.Error() != nil {
		t.Fatalf("publish: %v", tok.Error())
	}
}

func (e *env) find(topic string, match func(string) bool) (msg, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, m := range e.msgs {
		if m.Topic == "zigbee2mqtt/"+topic && (match == nil || match(m.Payload)) {
			return m, true
		}
	}
	return msg{}, false
}

func (e *env) wait(t *testing.T, what, topic string, match func(string) bool) msg {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if m, ok := e.find(topic, match); ok {
			return m
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s on %s", what, topic)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func contains(s string) func(string) bool {
	return func(p string) bool { return strings.Contains(p, s) }
}

func TestPublishesBridgeTopics(t *testing.T) {
	e := setup(t)
	if m := e.wait(t, "bridge state", "bridge/state", contains("online")); m.Payload != `{"state":"online"}` {
		t.Errorf("state = %s", m.Payload)
	}
	m := e.wait(t, "devices", "bridge/devices", nil)
	var devs []map[string]any
	if err := json.Unmarshal([]byte(m.Payload), &devs); err != nil {
		t.Fatal(err)
	}
	if len(devs) != 2 || devs[0]["type"] != "Coordinator" || devs[1]["friendly_name"] != "Lampe" {
		t.Errorf("devices = %v", devs)
	}
	e.wait(t, "availability", "Lampe/availability", contains("online"))
	e.wait(t, "info", "bridge/info", nil)
	e.fake.SetAvailability("Lampe", false)
	e.wait(t, "offline", "Lampe/availability", contains("offline"))
}

func TestRequestsAreAnsweredAndRecorded(t *testing.T) {
	e := setup(t)
	e.publish(t, "bridge/request/permit_join", `{"time":254,"transaction":"abc-1"}`)
	m := e.wait(t, "response", "bridge/response/permit_join", nil)
	var resp map[string]any
	if err := json.Unmarshal([]byte(m.Payload), &resp); err != nil {
		t.Fatal(err)
	}
	data, _ := resp["data"].(map[string]any)
	if resp["status"] != "ok" || resp["transaction"] != "abc-1" || data["time"] != 254.0 {
		t.Errorf("response = %v", resp)
	}

	e.fake.FailNext("request/device/rename", "friendly_name is already in use")
	e.publish(t, "bridge/request/device/rename", `{"from":"Lampe","to":"Lampe","transaction":"abc-2"}`)
	m = e.wait(t, "error response", "bridge/response/device/rename", nil)
	if !strings.Contains(m.Payload, `"status":"error"`) || !strings.Contains(m.Payload, "already in use") ||
		!strings.Contains(m.Payload, `"transaction":"abc-2"`) {
		t.Errorf("response = %s", m.Payload)
	}
	// Only the next one fails.
	e.publish(t, "bridge/request/device/rename", `{"from":"Lampe","to":"Neu","transaction":"abc-3"}`)
	e.wait(t, "ok response", "bridge/response/device/rename", contains(`"status":"ok"`))

	reqs := e.fake.Requests()
	if len(reqs) != 3 || reqs[0].Topic != "bridge/request/permit_join" || !strings.Contains(string(reqs[2].Payload), "Neu") {
		t.Errorf("requests = %+v", reqs)
	}
}

func TestSetIsEchoedAsState(t *testing.T) {
	e := setup(t)
	e.publish(t, "Lampe/set", `{"state":"ON","brightness":127}`)
	e.wait(t, "echo", "Lampe", contains(`"brightness":127`))
	e.publish(t, "Lampe/set", `{"state":"TOGGLE"}`)
	e.wait(t, "toggled", "Lampe", contains(`"state":"OFF"`))
	e.publish(t, "Unbekannt/set", `{"state":"ON"}`) // unknown device: no echo, not recorded
	e.fake.FailNext("Lampe/set", "x")
	e.publish(t, "Lampe/set", `{"state":"ON"}`) // not echoed
	time.Sleep(200 * time.Millisecond)
	e.publish(t, "Lampe/set", `{"brightness":10}`)
	e.wait(t, "echo after the failure", "Lampe", contains(`"brightness":10`))
	if m, ok := e.find("Lampe", func(p string) bool {
		return strings.Contains(p, `"brightness":10`) && strings.Contains(p, `"state":"ON"`)
	}); ok {
		t.Errorf("the failed set was applied: %s", m.Payload)
	}
	if n := len(e.fake.Requests()); n != 4 {
		t.Errorf("%d requests recorded, want 4", n)
	}
}

func TestDelay(t *testing.T) {
	e := setup(t)
	e.fake.Delay("Lampe/set", 300*time.Millisecond)
	start := time.Now()
	e.publish(t, "Lampe/set", `{"state":"ON"}`)
	e.wait(t, "echo", "Lampe", contains(`"state":"ON"`))
	if time.Since(start) < 250*time.Millisecond {
		t.Errorf("echo after %v, want the delay", time.Since(start))
	}
}

func TestPressAndReport(t *testing.T) {
	e := setup(t)
	e.fake.Report("Lampe", map[string]any{"linkquality": 77})
	e.fake.Press("Lampe", "double")
	e.wait(t, "action", "Lampe", contains(`"action":"double"`))
	m := e.wait(t, "action reset", "Lampe", contains(`"action":""`))
	if !strings.Contains(m.Payload, `"linkquality":77`) {
		t.Errorf("payload = %s, want the device state in it", m.Payload)
	}
}

func TestStopPublishesOffline(t *testing.T) {
	e := setup(t)
	e.wait(t, "online", "bridge/state", contains("online"))
	e.fake.Stop()
	e.wait(t, "offline", "bridge/state", contains("offline"))
}

func TestFixtureFormats(t *testing.T) {
	f := New("tcp://x", "", "", "z", []byte(`[`+deviceJSON+`,`+deviceJSON+`]`), []byte(deviceJSON))
	if len(f.devices) != 3 {
		t.Errorf("%d devices", len(f.devices))
	}
	defer func() {
		if recover() == nil {
			t.Error("a broken fixture was accepted")
		}
	}()
	New("tcp://x", "", "", "z", []byte(`nope`))
}

func TestAddDevice(t *testing.T) {
	e := setup(t)
	const second = `{"ieee_address":"0x00158d0002c3d4e5","type":"EndDevice","friendly_name":"Kontakt","supported":true,
 "interview_state":"SUCCESSFUL","definition":{"model":"M2","vendor":"V","exposes":[]}}`
	name, ieee, err := e.fake.AddDevice([]byte(second))
	if err != nil || name != "Kontakt" || ieee != "0x00158d0002c3d4e5" {
		t.Fatalf("AddDevice = %q %q %v", name, ieee, err)
	}
	if got := strings.Join(e.fake.DeviceNames(), ","); got != "Kontakt,Lampe" {
		t.Errorf("names = %s", got)
	}
	if _, _, err := e.fake.AddDevice([]byte(second)); err == nil {
		t.Error("adding the same device twice succeeded")
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		e.mu.Lock()
		found := false
		for _, m := range e.msgs {
			if m.Topic == "zigbee2mqtt/bridge/devices" && strings.Contains(m.Payload, "Kontakt") {
				found = true
			}
		}
		e.mu.Unlock()
		if found {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("bridge/devices does not list the new device")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
