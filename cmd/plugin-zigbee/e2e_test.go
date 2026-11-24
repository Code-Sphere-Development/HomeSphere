package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
	"smarthome/internal/mqtt"
	"smarthome/internal/store"
	"smarthome/internal/testkit/fakez2m"
)

// testBroker is the core's embedded MQTT broker on a fixed loopback port,
// so it can be restarted on the same address.
type testBroker struct {
	*mqtt.Broker
	url, user, pass string
}

func startTestBroker(t *testing.T) *testBroker {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	b, err := mqtt.New(db, mqtt.Options{LocalAddr: addr, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	user, pass, _ := b.IssueSessionAccount("zigbee-test", []string{"zigbee2mqtt"})
	return &testBroker{Broker: b, url: b.LocalURL(), user: user, pass: pass}
}

func waitFor(t *testing.T, what string, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (r *recSink) availability(id string) (pluginsdk.Availability, string) {
	st, _ := r.last(id)
	return st.Avail, st.Reason
}

// startPlugin runs the plugin handler in external mode against the broker.
func startPlugin(t *testing.T, br *testBroker, level string) (*handler, *recSink) {
	t.Helper()
	cfg, _ := json.Marshal(map[string]any{"mode": "external", "level": level, "mqtt_url": br.url,
		"mqtt_username": br.user, "mqtt_password": br.pass})
	out := &recSink{}
	h := &handler{}
	ctx, cancel := context.WithCancel(context.Background())
	if err := h.start(ctx, out, nil, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); h.stop() })
	return h, out
}

func startFake(t *testing.T, br *testBroker, fixtures ...string) *fakez2m.Fake {
	t.Helper()
	var raw [][]byte
	for _, f := range fixtures {
		raw = append(raw, fixtureBytes(t, f))
	}
	f := fakez2m.New(br.url, br.user, br.pass, "zigbee2mqtt", raw...)
	ctx, cancel := context.WithCancel(context.Background())
	if err := f.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); f.Stop() })
	return f
}

func TestEndToEndCommandAndEvent(t *testing.T) {
	br := startTestBroker(t)
	fake := startFake(t, br, "aqara_h2", "hue_color_bulb")
	h, out := startPlugin(t, br, levelControl)
	const sw, bulb = "54ef4410004e5f6a/state", "00178801089abcde/state"
	waitFor(t, "devices available", 10*time.Second, func() bool {
		a1, _ := out.availability(sw)
		a2, _ := out.availability(bulb)
		return a1 == pluginsdk.Available && a2 == pluginsdk.Available
	})

	if err := h.Command(context.Background(), sw, "turn_on", nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "echo of turn_on", 5*time.Second, func() bool {
		st, _ := out.last(sw)
		return st.Reported["on"] == true
	})
	if err := h.Command(context.Background(), bulb, "set_brightness", map[string]any{"value": 50.0}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "echo of set_brightness", 5*time.Second, func() bool {
		st, _ := out.last(bulb)
		return st.Reported["brightness"] == 50.0
	})
	reqs := fake.Requests()
	if len(reqs) != 2 || reqs[0].Topic != "Wohnzimmer Schalter/set" || string(reqs[0].Payload) != `{"state":"ON"}` ||
		reqs[1].Topic != "Stehlampe/set" || string(reqs[1].Payload) != `{"brightness":127}` {
		t.Errorf("requests = %+v", reqs)
	}

	// The same press twice: two reports with increasing seq.
	fake.Press("Wohnzimmer Schalter", "single")
	fake.Press("Wohnzimmer Schalter", "single")
	waitFor(t, "two events", 5*time.Second, func() bool {
		n := 0
		for _, s := range out.forCap("54ef4410004e5f6a/action") {
			if s.Reported != nil {
				n++
			}
		}
		return n == 2
	})
	var seqs []float64
	for _, s := range out.forCap("54ef4410004e5f6a/action") {
		if s.Reported != nil {
			seqs = append(seqs, s.Reported["seq"].(float64))
		}
	}
	if seqs[1] <= seqs[0] {
		t.Errorf("seq = %v", seqs)
	}

	fake.SetAvailability("Stehlampe", false)
	waitFor(t, "no_response", 5*time.Second, func() bool {
		a, r := out.availability(bulb)
		return a == pluginsdk.Unavailable && r == pluginsdk.ReasonNoResponse
	})
}

func TestReadOnlyLevelSendsNothing(t *testing.T) {
	br := startTestBroker(t)
	fake := startFake(t, br, "aqara_h2")
	h, out := startPlugin(t, br, levelReadOnly)
	waitFor(t, "device available", 10*time.Second, func() bool {
		a, _ := out.availability("54ef4410004e5f6a/state")
		return a == pluginsdk.Available
	})
	err := h.Command(context.Background(), "54ef4410004e5f6a/state", "turn_on", nil)
	if e, ok := err.(*pluginsdk.Error); !ok || e.Code != "read_only" {
		t.Errorf("err = %v", err)
	}
	time.Sleep(200 * time.Millisecond)
	if n := len(fake.Requests()); n != 0 {
		t.Errorf("fake got %d requests", n)
	}
	// Raising the level at runtime takes effect without a new connection.
	cfg, _ := json.Marshal(map[string]any{"mode": "external", "level": "control", "mqtt_url": br.url,
		"mqtt_username": br.user, "mqtt_password": br.pass})
	if err := h.ConfigChanged(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	if err := h.Command(context.Background(), "54ef4410004e5f6a/state", "turn_on", nil); err != nil {
		t.Errorf("after the level change: %v", err)
	}
}

// The broker restarts together with Zigbee2MQTT (the fake stops before and
// starts again after the broker): the plugin notices the lost connection,
// reconnects, re-reads the retained bridge topics and recovers without
// duplicating devices. (The fake and the plugin are not restarted at the
// same time on purpose: a retained publish racing with a wildcard
// subscription trips the race detector inside the broker library,
// mochi-mqtt v2.7.9, not in the plugin.)
func TestReconnectAfterBrokerRestart(t *testing.T) {
	br := startTestBroker(t)
	fake := startFake(t, br, "aqara_h2", "ikea_inspelning")
	h, out := startPlugin(t, br, levelControl)
	ids := []string{"54ef4410004e5f6a/state", "943469fffe123456/state"}
	allAre := func(a pluginsdk.Availability, reason string) func() bool {
		return func() bool {
			for _, id := range ids {
				if got, r := out.availability(id); got != a || r != reason {
					return false
				}
			}
			return true
		}
	}
	waitFor(t, "devices available", 10*time.Second, allAre(pluginsdk.Available, ""))
	if out.upserts() != 2 || !h.b.isConnected() {
		t.Fatalf("%d upserts, connected %v", out.upserts(), h.b.isConnected())
	}

	fake.Stop()
	waitFor(t, "bridge_offline when Zigbee2MQTT stops", 10*time.Second, allAre(pluginsdk.Unavailable, pluginsdk.ReasonBridgeOffline))
	if err := br.Close(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the plugin to notice the lost connection", 10*time.Second, func() bool { return !h.b.isConnected() })
	if err := br.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the plugin to reconnect", 30*time.Second, h.b.isConnected)
	// Connected again, but Zigbee2MQTT's retained state is still offline.
	waitFor(t, "still bridge_offline", 5*time.Second, allAre(pluginsdk.Unavailable, pluginsdk.ReasonBridgeOffline))

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := fake.Start(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "devices available again", 30*time.Second, allAre(pluginsdk.Available, ""))

	seen := map[string]int{}
	out.mu.Lock()
	for _, d := range out.devices {
		seen[d.ExternalID]++
	}
	out.mu.Unlock()
	if len(seen) != 2 || seen["54ef4410004e5f6a"] != 1 || seen["943469fffe123456"] != 1 {
		t.Errorf("devices reported = %v, want each exactly once", seen)
	}
}

func TestStartWithoutConfigAndBrokerDown(t *testing.T) {
	// A broken configuration: the plugin starts anyway and waits.
	out := &recSink{}
	h := &handler{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := h.start(ctx, out, nil, json.RawMessage(`{"mode":"external"}`)); err != nil {
		t.Fatal(err)
	}
	if err := h.Command(ctx, "x/state", "turn_on", nil); err == nil {
		t.Error("command without devices succeeded")
	}
	// The broker is not there (yet): the plugin keeps trying in the background.
	cfg := `{"mode":"external","mqtt_url":"mqtt://127.0.0.1:1","base_topic":"zigbee2mqtt"}`
	if err := h.ConfigChanged(ctx, json.RawMessage(cfg)); err != nil {
		t.Fatal(err)
	}
	h.stop()
}
