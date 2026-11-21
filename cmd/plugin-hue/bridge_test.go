package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"smarthome/pkg/pluginsdk"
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

func TestEventstreamReconnect(t *testing.T) {
	fb := newFakeBridge(t, fakeBridgeID)
	h, s, _ := startPlugin(t, fb, pairedCreds(fb))
	waitState(t, s, "d-lamp.light", func(r stateRec) bool { return r.Avail == pluginsdk.Available })
	devices := s.deviceCount()
	// the bridge changes while the stream is down
	fb.mu.Lock()
	fb.data["light"] = []byte(strings.Replace(string(fb.data["light"]), `"on":{"on":true}`, `"on":{"on":false}`, 1))
	fb.mu.Unlock()
	fb.drop()
	r := waitState(t, s, "d-lamp.light", func(r stateRec) bool { return r.Avail == pluginsdk.Unavailable })
	if r.Reason != pluginsdk.ReasonBridgeOffline || r.Reported != nil {
		t.Errorf("while disconnected: %+v, want bridge_offline without a value", r)
	}
	for _, id := range []string{"d-plug.switch", "d-dimmer.button.1", "room:r-living.scene"} {
		if r, _ := s.last(id); r.Reason != pluginsdk.ReasonBridgeOffline {
			t.Errorf("%s: %+v", id, r)
		}
	}
	// reconnect: states continue from the fresh snapshot, without duplicate devices
	waitFor(t, "second stream", func() bool { return fb.streamCount() >= 2 })
	waitState(t, s, "d-lamp.light", func(r stateRec) bool { return r.Avail == pluginsdk.Available && r.Reported["on"] == false })
	fb.sendEvents("update", `{"id":"l-lamp","type":"light","on":{"on":true}}`)
	waitState(t, s, "d-lamp.light", func(r stateRec) bool { return r.Avail == pluginsdk.Available && r.Reported["on"] == true })
	if got := s.deviceCount(); got != devices {
		t.Errorf("%d devices reported after reconnect, was %d", got, devices)
	}
	if !h.b.isConnected() {
		t.Error("not connected again")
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
	x, y, _ := hexToXY("#2060c0")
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
	fb.drop()
	waitState(t, s, "d-lamp.light", func(r stateRec) bool { return r.Avail == pluginsdk.Unavailable })
	if err := cmd("d-lamp.light", "turn_on", nil); !errors.Is(err, pluginsdk.ErrUnavailable) {
		t.Errorf("command while offline: %v", err)
	}
}

func ftoa(f float64) string { return strings.TrimRight(strings.TrimRight(strconvF(f), "0"), ".") }
