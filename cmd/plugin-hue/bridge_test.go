package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginutil"
)

func TestPinRejectsWrongCN(t *testing.T) {
	fb := newFakeBridge(t, "ffeeddccbbaa9988") // not the bridge ID the plugin is paired with
	cl := newHueClient(*pairedCreds(fb))
	_, err := cl.getResource(context.Background(), "/resource/light")
	if !errors.Is(err, errPin) || !strings.Contains(err.Error(), "ffeeddccbbaa9988") {
		t.Fatalf("err = %v, want a pin error", err)
	}
	// through the plugin: refused, logged, nothing reported
	_, s, _ := startPlugin(t, fb, pairedCreds(fb))
	waitFor(t, "pin error in the log", func() bool { return s.hasLog("does not match its ID") })
	if s.deviceCount() != 0 || s.stateCount() != 0 || fb.streamCount() != 0 {
		t.Errorf("devices=%d states=%d streams=%d after a refused connection", s.deviceCount(), s.stateCount(), fb.streamCount())
	}
	// the right CN is accepted, whatever its case
	ok := newFakeBridge(t, strings.ToUpper(fakeBridgeID))
	if _, err := newHueClient(*pairedCreds(ok)).getResource(context.Background(), "/resource/light"); err != nil {
		t.Errorf("matching CN: %v", err)
	}
}

func TestEventstreamUpdatesState(t *testing.T) {
	fb := newFakeBridge(t, fakeBridgeID)
	h, s, _ := startPlugin(t, fb, pairedCreds(fb))
	waitState(t, s, "d-lamp.light", func(r stateRec) bool { return r.Avail == pluginsdk.Available && r.Reported["on"] == true })
	waitFor(t, "connected", func() bool { return h.b.isConnected() }) // the snapshot is reported under the bridge lock
	for _, id := range []string{"d-lamp", "d-plug", "d-motion", "d-dimmer", "room:r-living"} {
		if _, ok := s.device(id); !ok {
			t.Errorf("device %s not reported", id)
		}
	}
	if _, ok := s.device("d-bridge"); ok {
		t.Error("the bridge is reported as a device")
	}
	if st := h.status(); st["connected"] != true || st["paired"] != true || st["bridge_id"] != fakeBridgeID {
		t.Errorf("status = %v", st)
	}
	if r, _ := s.last("d-motion.temperature"); r.Reported["value"] != 21.35 || r.Reported["battery"] != 87.0 {
		t.Errorf("temperature state = %v (battery is merged into the state)", r.Reported)
	}

	// the recorded stream: light off, then initial_press + short_release of button 2
	fb.send(string(fixtureBytes(t, "eventstream.txt")))
	waitState(t, s, "d-lamp.light", func(r stateRec) bool { return r.Reported["on"] == false && r.Reported["brightness"] == 40.0 })
	press := waitState(t, s, "d-dimmer.button.2", func(r stateRec) bool { return r.Reported["event"] != nil })
	if press.Reported["event"] != "press" || press.Avail != pluginsdk.Available || len(press.Reported) != 2 {
		t.Errorf("button 2 = %+v, want only {event: press, seq}", press)
	}
	seq1 := press.Reported["seq"].(float64)
	if seq1 < 1e12 {
		t.Errorf("seq %v does not start at the plugin start time in ms", seq1)
	}
	// the same event twice in a row: a new, larger seq
	fb.sendEvents("update", `{"id":"b-2","type":"button","button":{"last_event":"short_release"}}`)
	waitState(t, s, "d-dimmer.button.2", func(r stateRec) bool { v, _ := r.Reported["seq"].(float64); return v > seq1 })
	// repeat and initial_press are not events
	before := countEvents(s, "d-dimmer.button.2")
	fb.sendEvents("update", `{"id":"b-2","type":"button","button":{"last_event":"repeat"}}`,
		`{"id":"b-2","type":"button","button":{"last_event":"initial_press"}}`,
		`{"id":"b-2","type":"button","button":{"last_event":"long_press"}}`)
	waitState(t, s, "d-dimmer.button.2", func(r stateRec) bool { return r.Reported["event"] == "long_press" })
	if got := countEvents(s, "d-dimmer.button.2"); got != before+1 {
		t.Errorf("%d events after repeat+initial_press+long_press, want %d", got, before+1)
	}

	// partial update of a nested object is merged; an unknown value replaces the state (no "on", never false)
	fb.sendEvents("update", `{"id":"l-lamp","type":"light","dimming":{"brightness":75.4}}`)
	waitState(t, s, "d-lamp.light", func(r stateRec) bool { return r.Reported["brightness"] == 75.0 && r.Reported["on"] == false })
	fb.sendEvents("update", `{"id":"m-motion","type":"motion","motion":{"motion":null,"motion_valid":false}}`)
	r := waitState(t, s, "d-motion.motion", func(r stateRec) bool { _, on := r.Reported["on"]; return r.Reported != nil && !on })
	if r.Avail != pluginsdk.Available || len(r.Reported) != 1 || r.Reported["battery"] != 87.0 {
		t.Errorf("motion = %+v", r)
	}
}

func countEvents(s *recSink, id string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, r := range s.states {
		if r.ID == id && r.Reported["event"] != nil {
			n++
		}
	}
	return n
}

// TestEventstreamReconnect: the server drops the stream, the plugin
// reconnects and the states continue. A quick reconnect is silent: no device
// is reported bridge_offline (that could trip the core's mass-outage problem).
func TestEventstreamReconnect(t *testing.T) {
	fb := newFakeBridge(t, fakeBridgeID)
	h, s, _ := startPlugin(t, fb, pairedCreds(fb))
	waitState(t, s, "d-lamp.light", func(r stateRec) bool { return r.Avail == pluginsdk.Available })
	waitFor(t, "all devices", func() bool { return s.deviceCount() == 6 })
	devices := s.deviceCount()
	// the bridge changes while the stream is down
	fb.mu.Lock()
	var lights map[string]any
	_ = json.Unmarshal(fb.data["light"], &lights)
	lights["data"].([]any)[0].(map[string]any)["on"] = map[string]any{"on": false} // l-lamp
	fb.data["light"], _ = json.Marshal(lights)
	fb.mu.Unlock()
	fb.drop()
	waitFor(t, "second stream", func() bool { return fb.streamCount() >= 2 })
	waitState(t, s, "d-lamp.light", func(r stateRec) bool { return r.Avail == pluginsdk.Available && r.Reported["on"] == false })
	fb.sendEvents("update", `{"id":"l-lamp","type":"light","on":{"on":true}}`)
	waitState(t, s, "d-lamp.light", func(r stateRec) bool { return r.Avail == pluginsdk.Available && r.Reported["on"] == true })
	if got := s.deviceCount(); got != devices {
		t.Errorf("%d devices reported after reconnect, was %d", got, devices)
	}
	s.mu.Lock()
	for _, r := range s.states {
		if r.Avail == pluginsdk.Unavailable && r.Reason == pluginsdk.ReasonBridgeOffline {
			t.Errorf("quiet reconnect reported %s bridge_offline", r.ID)
		}
	}
	s.mu.Unlock()
	if !h.b.isConnected() {
		t.Error("not connected again")
	}
}

// TestEventstreamOfflineAfterGrace: when the reconnect does not work within
// the grace period, every capability is bridge_offline without a value, and
// the states continue when the bridge is back.
func TestEventstreamOfflineAfterGrace(t *testing.T) {
	fb := newFakeBridge(t, fakeBridgeID)
	h, s, _ := startPlugin(t, fb, pairedCreds(fb))
	h.b.mu.Lock()
	h.b.grace = 60 * time.Millisecond
	h.b.mu.Unlock()
	waitState(t, s, "d-lamp.light", func(r stateRec) bool { return r.Avail == pluginsdk.Available })
	fb.mu.Lock()
	fb.refuse = true
	fb.mu.Unlock()
	fb.drop()
	r := waitState(t, s, "d-lamp.light", func(r stateRec) bool { return r.Avail == pluginsdk.Unavailable })
	if r.Reason != pluginsdk.ReasonBridgeOffline || r.Reported != nil {
		t.Errorf("while disconnected: %+v, want bridge_offline without a value", r)
	}
	for _, id := range []string{"d-plug.switch", "d-dimmer.button.1", "room:r-living.scene"} {
		waitState(t, s, id, func(r stateRec) bool { return r.Reason == pluginsdk.ReasonBridgeOffline })
	}
	if err := h.Command(context.Background(), "d-lamp.light", "turn_on", nil); !errors.Is(err, pluginsdk.ErrUnavailable) {
		t.Errorf("command while offline: %v", err)
	}
	fb.mu.Lock()
	fb.refuse = false
	fb.mu.Unlock()
	waitState(t, s, "d-lamp.light", func(r stateRec) bool { return r.Avail == pluginsdk.Available && r.Reported["on"] == true })
}

// TestBridgeGraceUnit: setConnected(false) alone is silent; sync within the
// grace period cancels it; without a sync the devices go offline.
func TestBridgeGraceUnit(t *testing.T) {
	s := &recSink{}
	b := newBridge(s, nil, time.Now())
	b.grace = time.Hour
	b.sync(loadFixtures(t))
	n := s.stateCount()
	b.setConnected(false)
	if s.stateCount() != n || !b.offlineIs(false) {
		t.Error("a lost connection was reported at once")
	}
	b.sync(loadFixtures(t))
	if r, _ := s.last("d-lamp.light"); r.Avail != pluginsdk.Available {
		t.Errorf("after sync: %+v", r)
	}
	b.grace = 20 * time.Millisecond
	b.setConnected(false)
	waitState(t, s, "d-lamp.light", func(r stateRec) bool { return r.Reason == pluginsdk.ReasonBridgeOffline })
	b.sync(loadFixtures(t))
	waitState(t, s, "d-lamp.light", func(r stateRec) bool { return r.Avail == pluginsdk.Available })
}

func (b *bridge) offlineIs(v bool) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.offline == v
}

func TestReadEventsLimit(t *testing.T) {
	var got int
	count := func(evs []hueEvent) { got += len(evs) }
	// a normal message passes
	msg := "data: [{\"type\":\"update\",\"data\":[]}]\n\n"
	if err := readEvents(strings.NewReader(msg+msg), 1024, count); err != nil || got != 2 {
		t.Fatalf("got %d err %v", got, err)
	}
	// one huge line without a newline: aborted at the limit, not buffered
	r := &countingReader{r: strings.NewReader("data: " + strings.Repeat("x", 10<<20))}
	if err := readEvents(r, 1<<20, count); !errors.Is(err, errTooLarge) {
		t.Fatalf("err = %v, want errTooLarge", err)
	}
	if r.n > 1<<20+128<<10 {
		t.Errorf("read %d bytes before giving up", r.n)
	}
	// many small lines add up to a too large message
	big := strings.Repeat("data: "+strings.Repeat("y", 1000)+"\n", 2000)
	if err := readEvents(strings.NewReader(big), 1<<20, count); !errors.Is(err, errTooLarge) {
		t.Fatalf("err = %v", err)
	}
}

type countingReader struct {
	r io.Reader
	n int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

func TestMapMultipleServices(t *testing.T) {
	res := loadFixtures(t)
	dev, binds, ok := mapDevice(res, "d-multi")
	want := []string{"d-multi.light.1", "d-multi.light.2", "d-multi.temperature.1", "d-multi.temperature.2"}
	if !ok || !reflect.DeepEqual(capIDs(dev), want) { // no battery: device_power has no battery_level
		t.Fatalf("caps = %v", capIDs(dev))
	}
	seen := map[string]bool{}
	for _, c := range dev.Capabilities {
		if seen[c.Key] {
			t.Errorf("duplicate key %s", c.Key)
		}
		seen[c.Key] = true
	}
	// numbered in the order of the service ids, whatever the device lists first
	byID := map[string]binding{}
	for _, b := range binds {
		byID[b.CapID] = b
	}
	if byID["d-multi.light.1"].ResID != "l-multi-a" || byID["d-multi.light.2"].ResID != "l-multi-b" {
		t.Errorf("bindings = %+v", byID)
	}
	if st := byID["d-multi.temperature.2"].state(res, nil); st["value"] != 23.5 {
		t.Errorf("state = %v", st)
	}
	if capByID(t, dev, "d-multi.light.2").Name != "Light 2" {
		t.Errorf("names: %+v", dev.Capabilities)
	}
	// single services keep their plain keys
	if d, _, _ := mapDevice(res, "d-lamp"); !reflect.DeepEqual(capIDs(d), []string{"d-lamp.light"}) {
		t.Errorf("lamp = %v", capIDs(d))
	}
}

// TestPinRejectsSameCNOtherKey: the bridge ID is public, so a certificate
// with the right CN but another key is refused once the key is pinned.
func TestPinRejectsSameCNOtherKey(t *testing.T) {
	real := newFakeBridge(t, fakeBridgeID)
	fake := newFakeBridge(t, fakeBridgeID) // same CN, its own self-signed key
	creds := pairedCreds(real)
	creds.Host = fake.host()
	if _, err := newHueClient(*creds).getResource(context.Background(), "/resource/light"); !errors.Is(err, errPin) {
		t.Fatalf("err = %v, want a pin error", err)
	}
	h, s, _ := startPlugin(t, fake, creds)
	waitFor(t, "pin error in the log", func() bool { return s.hasLog("pinned key") })
	waitFor(t, "status error", func() bool { return h.status()["connection_error"] == "certificate_mismatch" })
	if s.deviceCount() != 0 || fake.streamCount() != 0 {
		t.Errorf("devices=%d streams=%d after a refused connection", s.deviceCount(), fake.streamCount())
	}
	if _, err := newHueClient(*pairedCreds(real)).getResource(context.Background(), "/resource/light"); err != nil {
		t.Errorf("the pinned bridge: %v", err)
	}
}

func TestEventstreamAvailability(t *testing.T) {
	fb := newFakeBridge(t, fakeBridgeID)
	_, s, _ := startPlugin(t, fb, pairedCreds(fb))
	// the fixture's dimmer has connectivity_issue
	r := waitState(t, s, "d-dimmer.battery", func(r stateRec) bool { return r.Avail != "" })
	if r.Avail != pluginsdk.Unavailable || r.Reason != pluginsdk.ReasonNoResponse {
		t.Errorf("dimmer = %+v", r)
	}
	if r, _ := s.last("d-lamp.light"); r.Avail != pluginsdk.Available {
		t.Errorf("lamp = %+v", r)
	}
	fb.sendEvents("update", `{"id":"z-dimmer","type":"zigbee_connectivity","status":"connected"}`)
	waitState(t, s, "d-dimmer.battery", func(r stateRec) bool { return r.Avail == pluginsdk.Available && r.Reported["value"] == 64.0 })
	fb.sendEvents("update", `{"id":"z-lamp","type":"zigbee_connectivity","status":"disconnected"}`)
	waitState(t, s, "d-lamp.light", func(r stateRec) bool { return r.Reason == pluginsdk.ReasonNoResponse })
}

func TestEventstreamStructureChanges(t *testing.T) {
	fb := newFakeBridge(t, fakeBridgeID)
	_, s, _ := startPlugin(t, fb, pairedCreds(fb))
	waitState(t, s, "room:r-living.scene", func(r stateRec) bool { return r.Reported["option"] == "Energie tanken" })
	// a scene is recalled elsewhere: the select follows
	fb.sendEvents("update", `{"id":"s-energy","type":"scene","status":{"active":"inactive"}}`, `{"id":"s-relax","type":"scene","status":{"active":"static"}}`)
	waitState(t, s, "room:r-living.scene", func(r stateRec) bool { return r.Reported["option"] == "Entspannen" })
	// a new scene shows up in the options, sorted
	fb.sendEvents("add", `{"id":"s-new","type":"scene","metadata":{"name":"Abend"},"group":{"rid":"r-living","rtype":"room"},"status":{"active":"inactive"}}`)
	waitFor(t, "options", func() bool {
		d, _ := s.device("room:r-living")
		o, _ := d.Capabilities[0].Attributes["options"].([]string)
		return len(o) == 4 && o[0] == "Abend"
	})
	// a device is deleted
	fb.sendEvents("delete", `{"id":"d-plug","type":"device"}`)
	waitFor(t, "removal", func() bool { s.mu.Lock(); defer s.mu.Unlock(); return len(s.removed) > 0 && s.removed[0] == "d-plug" })
}

func TestCommandsBrightnessColor(t *testing.T) {
	fb := newFakeBridge(t, fakeBridgeID)
	h, s, _ := startPlugin(t, fb, pairedCreds(fb))
	waitState(t, s, "d-lamp.light", func(r stateRec) bool { return r.Avail == pluginsdk.Available })
	ctx := context.Background()
	cmd := func(cap, name string, args map[string]any) error { return h.Command(ctx, cap, name, args) }
	lastPut := func() putRec {
		l := fb.putLog()
		if len(l) == 0 {
			t.Fatal("no PUT")
		}
		return l[len(l)-1]
	}

	if err := cmd("d-lamp.light", "set_brightness", map[string]any{"value": 55.0}); err != nil {
		t.Fatal(err)
	}
	if p := lastPut(); p.Path != "/clip/v2/resource/light/l-lamp" || p.Body != `{"dimming":{"brightness":55}}` {
		t.Errorf("brightness PUT = %+v", p)
	}
	// Hue reports 55.4: the commanded value is what the core confirms
	fb.sendEvents("update", `{"id":"l-lamp","type":"light","dimming":{"brightness":55.4}}`)
	waitState(t, s, "d-lamp.light", func(r stateRec) bool { return r.Reported["brightness"] == 55.0 })
	// changed elsewhere: the memo is spent
	fb.sendEvents("update", `{"id":"l-lamp","type":"light","dimming":{"brightness":20.6}}`)
	waitState(t, s, "d-lamp.light", func(r stateRec) bool { return r.Reported["brightness"] == 21.0 })

	if err := cmd("d-lamp.light", "set_color_temp", map[string]any{"kelvin": 2700.0}); err != nil {
		t.Fatal(err)
	}
	if p := lastPut(); p.Body != `{"color_temperature":{"mirek":370}}` {
		t.Errorf("color temp PUT = %+v", p)
	}
	fb.sendEvents("update", `{"id":"l-lamp","type":"light","color_temperature":{"mirek":370,"mirek_valid":true}}`)
	waitState(t, s, "d-lamp.light", func(r stateRec) bool { return r.Reported["color_temp"] == 2700.0 }) // not 2703

	if err := cmd("d-lamp.light", "set_color", map[string]any{"rgb": "#2060C0"}); err != nil {
		t.Fatal(err)
	}
	p := lastPut()
	if !strings.HasPrefix(p.Body, `{"color":{"xy":{"x":0.`) || strings.Contains(p.Body, "dimming") {
		t.Errorf("color PUT = %+v", p)
	}
	x, y, _ := pluginutil.HexToXY("#2060c0")
	fb.sendEvents("update", `{"id":"l-lamp","type":"light","color":{"xy":{"x":`+ftoa(x+0.004)+`,"y":`+ftoa(y-0.004)+`}}}`)
	waitState(t, s, "d-lamp.light", func(r stateRec) bool { return r.Reported["color"] == "#2060c0" })

	// kelvin outside the light's mirek range: refused before anything is sent
	puts := len(fb.putLog())
	for _, k := range []float64{1500, 9000} {
		err := cmd("d-lamp.light", "set_color_temp", map[string]any{"kelvin": k})
		var pe *pluginsdk.Error
		if !errors.As(err, &pe) || pe.Code != "invalid_args" {
			t.Errorf("kelvin %v: %v, want invalid_args", k, err)
		}
	}
	for _, bad := range []map[string]any{{"value": 101.0}, {"value": "x"}, {}} {
		if err := cmd("d-lamp.light", "set_brightness", bad); err == nil {
			t.Errorf("brightness %v accepted", bad)
		}
	}
	if err := cmd("d-lamp.light", "set_color", map[string]any{"rgb": "red"}); err == nil {
		t.Error("bad color accepted")
	}
	if err := cmd("d-lamp.light", "bogus", nil); err == nil {
		t.Error("unknown command accepted")
	}
	if err := cmd("nope", "turn_on", nil); err == nil {
		t.Error("unknown capability accepted")
	}
	if got := len(fb.putLog()); got != puts {
		t.Errorf("%d PUTs after refused commands", got-puts)
	}

	// on/off/toggle, plug, scene
	_ = cmd("d-lamp.light", "turn_off", nil)
	if p := lastPut(); p.Body != `{"on":{"on":false}}` {
		t.Errorf("turn_off PUT = %+v", p)
	}
	_ = cmd("d-plug.switch", "toggle", nil) // plug is off in the fixture
	if p := lastPut(); p.Path != "/clip/v2/resource/light/l-plug" || p.Body != `{"on":{"on":true}}` {
		t.Errorf("toggle PUT = %+v", p)
	}
	if err := cmd("d-plug.switch", "set_brightness", map[string]any{"value": 1.0}); err == nil {
		t.Error("plug accepted set_brightness")
	}
	if err := cmd("room:r-living.scene", "select_option", map[string]any{"option": "Konzentrieren"}); err != nil {
		t.Fatal(err)
	}
	if p := lastPut(); p.Path != "/clip/v2/resource/scene/s-focus" || p.Body != `{"recall":{"action":"active"}}` {
		t.Errorf("scene PUT = %+v", p)
	}
	if err := cmd("room:r-living.scene", "select_option", map[string]any{"option": "Zonenszene"}); err == nil {
		t.Error("a zone scene is selectable")
	}

	// while the bridge is unreachable commands say so
	fb.mu.Lock()
	fb.refuse = true
	fb.mu.Unlock()
	fb.drop()
	waitFor(t, "disconnected", func() bool { return !h.b.isConnected() })
	if err := cmd("d-lamp.light", "turn_on", nil); !errors.Is(err, pluginsdk.ErrUnavailable) {
		t.Errorf("command while offline: %v", err)
	}
}

func ftoa(f float64) string { return strings.TrimRight(strings.TrimRight(strconvF(f), "0"), ".") }

// A known bridge without a pinned key is not trusted by its CN alone.
func TestPinRequiredForKnownBridge(t *testing.T) {
	fb := newFakeBridge(t, fakeBridgeID)
	c := *pairedCreds(fb)
	c.KeyPin = ""
	_, err := newHueClient(c).getResource(context.Background(), "/resource/light")
	if !errors.Is(err, errPin) || !strings.Contains(err.Error(), "no pinned key") {
		t.Fatalf("err = %v, want a pin error", err)
	}
}
