package main

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginutil"
)

func inlineDevice(t *testing.T, exposes string) z2mDevice {
	t.Helper()
	var d z2mDevice
	raw := `{"ieee_address":"0xAABBCCDDEEFF0011","friendly_name":"inline","type":"Router","definition":{"exposes":[` + exposes + `]}}`
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		t.Fatal(err)
	}
	return d
}

func inlineBinding(t *testing.T, exposes, suffix string) binding {
	t.Helper()
	_, binds := mapDevice(inlineDevice(t, exposes), "en")
	return bindingByID(t, binds, "aabbccddeeff0011/"+suffix)
}

const (
	lockExpose  = `{"type":"lock","features":[{"type":"binary","name":"state","property":"state","access":7,"value_on":"LOCK","value_off":"UNLOCK"},{"type":"enum","name":"lock_state","property":"lock_state","access":1,"values":["not_fully_locked","locked","unlocked"]}]}`
	coverExpose = `{"type":"cover","features":[{"type":"enum","name":"state","property":"state","access":7,"values":["OPEN","CLOSE","STOP"]},{"type":"numeric","name":"position","property":"position","access":7,"value_min":0,"value_max":100}]}`
	fanExpose   = `{"type":"fan","features":[{"type":"binary","name":"state","property":"state","access":7,"value_on":"ON","value_off":"OFF"},{"type":"enum","name":"mode","property":"mode","access":7,"values":["off","low","medium","high","auto"]}]}`
	noOffFan    = `{"type":"fan","features":[{"type":"binary","name":"state","property":"state","access":7,"value_on":"ON","value_off":"OFF"},{"type":"enum","name":"mode","property":"mode","access":7,"values":["low","medium","high"]}]}`
	trvExpose   = `{"type":"climate","features":[{"type":"numeric","name":"current_heating_setpoint","property":"current_heating_setpoint","access":7,"value_min":5,"value_max":35,"value_step":0.5},{"type":"enum","name":"system_mode","property":"system_mode","access":7,"values":["off","auto","heat"]}]}`
)

func TestCommandPayloads(t *testing.T) {
	bulb := func() binding {
		_, b := mapDevice(fixture(t, "hue_color_bulb"), "en")
		return bindingByID(t, b, "00178801089abcde/state")
	}()
	h2 := func() binding {
		_, b := mapDevice(fixture(t, "aqara_h2"), "en")
		return bindingByID(t, b, "54ef4410004e5f6a/state")
	}()
	h1 := func() binding {
		_, b := mapDevice(fixture(t, "aqara_h1_double_rocker"), "en")
		return bindingByID(t, b, "54ef44100123abcd/state_right")
	}()
	e1 := func() binding {
		_, b := mapDevice(fixture(t, "aqara_e1_srts_a01"), "en")
		return bindingByID(t, b, "54ef4410015566ff/climate")
	}()
	lock := inlineBinding(t, lockExpose, "state")
	cover := inlineBinding(t, coverExpose, "cover")
	fan := inlineBinding(t, fanExpose, "fan")
	trv := inlineBinding(t, trvExpose, "climate")

	type m = map[string]any
	for _, c := range []struct {
		name string
		b    binding
		cmd  string
		args m
		want m
	}{
		{"switch on", h2, "turn_on", nil, m{"state": "ON"}},
		{"switch off", h2, "turn_off", nil, m{"state": "OFF"}},
		{"switch toggle", h2, "toggle", nil, m{"state": "TOGGLE"}},
		{"channel", h1, "turn_on", nil, m{"state_right": "ON"}},
		{"light on", bulb, "turn_on", nil, m{"state": "ON"}},
		{"light off", bulb, "turn_off", nil, m{"state": "OFF"}},
		{"brightness 50", bulb, "set_brightness", m{"value": 50.0}, m{"brightness": 127.0}},
		{"brightness 100", bulb, "set_brightness", m{"value": 100.0}, m{"brightness": 254.0}},
		{"brightness 0", bulb, "set_brightness", m{"value": 0.0}, m{"brightness": 0.0}},
		{"color temp 4000", bulb, "set_color_temp", m{"kelvin": 4000.0}, m{"color_temp": 250.0}},
		{"color temp 2700", bulb, "set_color_temp", m{"kelvin": 2700.0}, m{"color_temp": 370.0}},
		{"color", bulb, "set_color", m{"rgb": "#FF8800"}, m{"color": m{"hex": "#ff8800"}}},
		{"lock", lock, "lock", nil, m{"state": "LOCK"}},
		{"unlock", lock, "unlock", nil, m{"state": "UNLOCK"}},
		{"cover open", cover, "open", nil, m{"state": "OPEN"}},
		{"cover close", cover, "close", nil, m{"state": "CLOSE"}},
		{"cover stop", cover, "stop", nil, m{"state": "STOP"}},
		{"cover position", cover, "set_position", m{"value": 40.0}, m{"position": 40.0}},
		{"climate mode", e1, "set_mode", m{"mode": "heat"}, m{"system_mode": "heat"}},
		{"climate target (occupied)", e1, "set_target_temperature", m{"value": 21.5}, m{"occupied_heating_setpoint": 21.5}},
		{"climate target (current)", trv, "set_target_temperature", m{"value": 19.0}, m{"current_heating_setpoint": 19.0}},
		{"climate mode (trv)", trv, "set_mode", m{"mode": "auto"}, m{"system_mode": "auto"}},
		{"fan on", fan, "turn_on", nil, m{"state": "ON"}},
		{"fan off", fan, "turn_off", nil, m{"state": "OFF"}},
		{"fan 20%", fan, "set_percentage", m{"value": 20.0}, m{"mode": "low"}},
		{"fan 60%", fan, "set_percentage", m{"value": 60.0}, m{"mode": "medium"}},
		{"fan 100%", fan, "set_percentage", m{"value": 100.0}, m{"mode": "high"}},
		{"fan 0%", fan, "set_percentage", m{"value": 0.0}, m{"mode": "off"}},
		{"fan 0% without off mode", inlineBinding(t, noOffFan, "fan"), "set_percentage", m{"value": 0.0}, m{"state": "OFF"}},
		{"color temp at the range end", bulb, "set_color_temp", m{"kelvin": 2000.0}, m{"color_temp": 500.0}},
	} {
		got, err := commandPayload(c.b, c.cmd, c.args)
		if err != nil || !reflect.DeepEqual(got, map[string]any(c.want)) {
			t.Errorf("%s: payload = %v (err %v), want %v", c.name, got, err, c.want)
		}
	}

	for _, c := range []struct {
		name string
		b    binding
		cmd  string
		args map[string]any
		code string
	}{
		{"brightness range", bulb, "set_brightness", map[string]any{"value": 101.0}, "invalid_args"},
		{"brightness missing", bulb, "set_brightness", nil, "invalid_args"},
		{"brightness type", bulb, "set_brightness", map[string]any{"value": "50"}, "invalid_args"},
		{"color format", bulb, "set_color", map[string]any{"rgb": "red"}, "invalid_args"},
		{"setpoint range", e1, "set_target_temperature", map[string]any{"value": 40.0}, "invalid_args"},
		{"unknown mode", e1, "set_mode", map[string]any{"mode": "cool"}, "invalid_args"},
		{"switch has no brightness", h2, "set_brightness", map[string]any{"value": 5.0}, "unsupported"},
		{"lock has no toggle", lock, "toggle", nil, "unsupported"},
		{"no color on a white-only light", inlineBinding(t, `{"type":"light","features":[{"type":"binary","name":"state","property":"state","access":7,"value_on":"ON","value_off":"OFF"}]}`, "state"),
			"set_color", map[string]any{"rgb": "#ffffff"}, "unsupported"},
		{"color temp below the light's range", bulb, "set_color_temp", map[string]any{"kelvin": 1500.0}, "invalid_args"},
		{"color temp above the light's range", bulb, "set_color_temp", map[string]any{"kelvin": 9000.0}, "invalid_args"},
		{"fan 0% without off mode or state", inlineBinding(t, `{"type":"fan","features":[{"type":"enum","name":"mode","property":"mode","access":7,"values":["low","high"]}]}`, "fan"),
			"set_percentage", map[string]any{"value": 0.0}, "invalid_args"},
		{"unknown command", h2, "explode", nil, "unsupported"},
	} {
		_, err := commandPayload(c.b, c.cmd, c.args)
		var e *pluginsdk.Error
		if !errors.As(err, &e) || e.Code != c.code {
			t.Errorf("%s: err = %v, want code %s", c.name, err, c.code)
		}
	}

	// Sensors and events accept no command.
	_, binds := mapDevice(fixture(t, "aqara_wsdcgq11lm"), "en")
	if _, err := commandPayload(binds[0], "turn_on", nil); err == nil {
		t.Error("a sensor accepted a command")
	}
}

func TestReadOnlyRejectsCommands(t *testing.T) {
	b, out, pub := newTestBridge(t, "aqara_h2", "hue_color_bulb", "aqara_h1_double_rocker")
	b.configure(testBase, levelReadOnly)
	for id, cmds := range map[string][]string{
		"54ef4410004e5f6a/state":      {"turn_on", "turn_off", "toggle"},
		"00178801089abcde/state":      {"set_brightness", "set_color"},
		"54ef44100123abcd/state_left": {"turn_on"},
	} {
		for _, c := range cmds {
			err := b.command(id, c, map[string]any{"value": 10.0, "rgb": "#ffffff"})
			var e *pluginsdk.Error
			if !errors.As(err, &e) || e.Code != "read_only" {
				t.Errorf("%s %s: err = %v, want read_only", id, c, err)
			}
		}
	}
	if len(pub.msgs) != 0 {
		t.Errorf("read-only published %v", pub.msgs)
	}
	_ = out
	// Back to control: the same command goes out.
	b.configure(testBase, levelControl)
	if err := b.command("54ef4410004e5f6a/state", "turn_on", nil); err != nil {
		t.Fatal(err)
	}
	if len(pub.msgs) != 1 || pub.msgs[0].Topic != "zigbee2mqtt/Wohnzimmer Schalter/set" || pub.msgs[0].Payload != `{"state":"ON"}` {
		t.Errorf("published %v", pub.msgs)
	}
}

func TestCommandUnavailableAndUnknown(t *testing.T) {
	b, _, pub := newTestBridge(t, "aqara_h2")
	var e *pluginsdk.Error
	if err := b.command("nope/state", "turn_on", nil); !errors.As(err, &e) || e.Code != "unknown_capability" {
		t.Errorf("err = %v", err)
	}
	b.handleMessage(testBase+"/bridge/state", []byte(`{"state":"offline"}`), false)
	if err := b.command("54ef4410004e5f6a/state", "turn_on", nil); !errors.Is(err, pluginsdk.ErrUnavailable) {
		t.Errorf("err = %v, want unavailable", err)
	}
	b.handleMessage(testBase+"/bridge/state", []byte(`{"state":"online"}`), false)
	pub.err = errors.New("boom")
	if err := b.command("54ef4410004e5f6a/state", "turn_on", nil); !errors.As(err, &e) || e.Code != "mqtt_error" {
		t.Errorf("err = %v, want mqtt_error", err)
	}
}

// A commanded color temperature and color come back in other units; the
// reported values map back to what was commanded so the core can confirm.
func TestLightCommandsAreConfirmable(t *testing.T) {
	b, out, _ := newTestBridge(t, "hue_color_bulb")
	const id = "00178801089abcde/state"
	if err := b.command(id, "set_color_temp", map[string]any{"kelvin": 1500.0}); err == nil {
		t.Error("kelvin below the light's range was accepted")
	}
	if err := b.command(id, "set_color_temp", map[string]any{"kelvin": 2700.0}); err != nil {
		t.Fatal(err)
	}
	b.feed("Stehlampe", `{"state":"ON","brightness":254,"color_temp":370}`)
	if st, _ := out.last(id); st.Reported["color_temp"] != 2700.0 {
		t.Errorf("state = %v, want color_temp 2700", st.Reported)
	}
	if err := b.command(id, "set_color", map[string]any{"rgb": "#3366cc"}); err != nil {
		t.Fatal(err)
	}
	x, y, _ := pluginutil.HexToXY("#3366cc")
	b.feed("Stehlampe", `{"color":{"x":`+jsonNum(x+0.0003)+`,"y":`+jsonNum(y-0.0002)+`}}`)
	if st, _ := out.last(id); st.Reported["color"] != "#3366cc" {
		t.Errorf("state = %v, want color #3366cc", st.Reported)
	}
	b.feed("Stehlampe", `{"color":{"x":0.17,"y":0.7}}`) // someone else changed the color
	if st, _ := out.last(id); st.Reported["color"] == "#3366cc" {
		t.Errorf("a different color was reported as the commanded one: %v", st.Reported)
	}
}

func jsonNum(f float64) string { b, _ := json.Marshal(f); return string(b) }

func TestColorConversions(t *testing.T) {
	for _, hex := range []string{"#ff0000", "#00ff00", "#0000ff", "#ffffff", "#3366cc", "#ff8800"} {
		x, y, ok := pluginutil.HexToXY(hex)
		if !ok {
			t.Fatal(hex)
		}
		if got := pluginutil.XYToHex(x, y); got != hex {
			// xy carries no brightness: a color is only recovered up to scaling.
			t.Logf("%s -> (%.4f, %.4f) -> %s", hex, x, y, got)
		}
	}
	if got := pluginutil.HSToHex(0, 100); got != "#ff0000" {
		t.Errorf("hs red = %s", got)
	}
	if got := pluginutil.HSToHex(120, 100); got != "#00ff00" {
		t.Errorf("hs green = %s", got)
	}
	if got := pluginutil.HSToHex(240, 0); got != "#ffffff" {
		t.Errorf("hs white = %s", got)
	}
	if got, ok := colorHex(map[string]any{"hex": "#ABCDEF"}); !ok || got != "#abcdef" {
		t.Errorf("hex = %s", got)
	}
}

// set_percentage 50 goes out as mode medium; the reported mode must come
// back as the commanded 50 so the core can confirm.
func TestFanPercentageIsConfirmable(t *testing.T) {
	b, out, _ := newTestBridge(t)
	b.handleMessage(testBase+"/bridge/devices", []byte(`[{"ieee_address":"0xAABBCCDDEEFF0011","friendly_name":"Fan","type":"Router","definition":{"exposes":[`+fanExpose+`]}}]`), false)
	const id = "aabbccddeeff0011/fan"
	if err := b.command(id, "set_percentage", map[string]any{"value": 50.0}); err != nil {
		t.Fatal(err)
	}
	b.feed("Fan", `{"state":"ON","mode":"medium"}`)
	if st, _ := out.last(id); st.Reported["percentage"] != 50.0 {
		t.Errorf("state = %v, want percentage 50", st.Reported)
	}
	b.feed("Fan", `{"state":"ON","mode":"high"}`) // changed elsewhere
	if st, _ := out.last(id); st.Reported["percentage"] != 100.0 {
		t.Errorf("state = %v, want percentage 100", st.Reported)
	}
	// Off without an off mode: via the state property.
	b.handleMessage(testBase+"/bridge/devices", []byte(`[{"ieee_address":"0xAABBCCDDEEFF0011","friendly_name":"Fan","type":"Router","definition":{"exposes":[`+noOffFan+`]}}]`), false)
	if err := b.command(id, "set_percentage", map[string]any{"value": 0.0}); err != nil {
		t.Fatal(err)
	}
	b.feed("Fan", `{"state":"OFF","mode":"low"}`)
	if st, _ := out.last(id); st.Reported["on"] != false || st.Reported["percentage"] != 0.0 {
		t.Errorf("state = %v, want off and percentage 0", st.Reported)
	}
}

// A JSON null is unknown, not off.
func TestNullStateIsNotOff(t *testing.T) {
	b, out, _ := newTestBridge(t, "aqara_h2", "hue_color_bulb")
	b.feed("Wohnzimmer Schalter", `{"state":null,"linkquality":50}`)
	if st, ok := out.last("54ef4410004e5f6a/state"); ok && st.Reported != nil {
		if _, has := st.Reported["on"]; has {
			t.Errorf("switch: %v", st.Reported)
		}
	}
	b.feed("Stehlampe", `{"state":null,"brightness":254}`)
	st, _ := out.last("00178801089abcde/state")
	if _, has := st.Reported["on"]; has || st.Reported["brightness"] != 100.0 {
		t.Errorf("light: %v", st.Reported)
	}
	fan := inlineBinding(t, fanExpose, "fan")
	if s, _ := fan.state(map[string]any{"state": nil}); s["on"] != nil {
		t.Errorf("fan: %v", s)
	}
	lock := inlineBinding(t, lockExpose, "state")
	if s, _ := lock.state(map[string]any{"state": nil, "lock_state": "locked"}); s["locked"] != true {
		t.Errorf("lock: %v", s)
	}
	if s, ok := lock.state(map[string]any{"state": nil}); ok {
		t.Errorf("lock: %v", s)
	}
}

// A fan memo ends with the next fan command, with a report that shows the
// mode was changed elsewhere, and with a new device definition.
func TestFanMemoIsCommandScoped(t *testing.T) {
	b, out, _ := newTestBridge(t)
	list := func(expose string) []byte {
		return []byte(`[{"ieee_address":"0xAABBCCDDEEFF0011","friendly_name":"Fan","type":"Router","definition":{"exposes":[` + expose + `]}}]`)
	}
	b.handleMessage(testBase+"/bridge/devices", list(fanExpose), false)
	const id = "aabbccddeeff0011/fan"
	pct := func() any { st, _ := out.last(id); return st.Reported["percentage"] }

	// Bad arguments never create a memo.
	if err := b.command(id, "set_percentage", map[string]any{"value": "x"}); err == nil {
		t.Fatal("bad value accepted")
	}
	if b.memo[id] != nil {
		t.Error("a memo was created for a rejected command")
	}

	// Another command ends it.
	_ = b.command(id, "set_percentage", map[string]any{"value": 50.0})
	b.feed("Fan", `{"state":"ON","mode":"medium"}`)
	if pct() != 50.0 {
		t.Fatalf("percentage = %v", pct())
	}
	_ = b.command(id, "turn_on", nil)
	b.feed("Fan", `{"state":"ON","mode":"medium"}`)
	if pct() != 66.0 {
		t.Errorf("percentage after turn_on = %v, want 66", pct())
	}

	// Mode changed elsewhere after a confirming report: spent.
	_ = b.command(id, "set_percentage", map[string]any{"value": 50.0})
	b.feed("Fan", `{"mode":"medium"}`)
	b.feed("Fan", `{"mode":"high"}`)
	b.feed("Fan", `{"mode":"medium"}`)
	if pct() != 66.0 {
		t.Errorf("percentage = %v, want 66 (memo spent)", pct())
	}

	// A changed definition drops it.
	_ = b.command(id, "set_percentage", map[string]any{"value": 50.0})
	b.handleMessage(testBase+"/bridge/devices", list(noOffFan), false)
	b.feed("Fan", `{"state":"ON","mode":"medium"}`)
	if pct() != 66.0 {
		t.Errorf("percentage after redefinition = %v, want 66", pct())
	}
}

func TestReversedMiredRangeIsNoRange(t *testing.T) {
	bulb := inlineBinding(t, `{"type":"light","features":[{"type":"binary","name":"state","property":"state","access":7,"value_on":"ON","value_off":"OFF"},
	  {"type":"numeric","name":"color_temp","property":"color_temp","access":7,"value_min":500,"value_max":153}]}`, "state")
	if bulb.MiredMin != 0 || bulb.MiredMax != 0 {
		t.Fatalf("range kept: %+v", bulb)
	}
	got, err := commandPayload(bulb, "set_color_temp", map[string]any{"kelvin": 4000.0})
	if err != nil || got["color_temp"] != 250.0 {
		t.Errorf("payload = %v, %v", got, err)
	}
	d, _ := mapDevice(inlineDevice(t, `{"type":"light","features":[{"type":"binary","name":"state","property":"state","access":7},{"type":"numeric","name":"color_temp","property":"color_temp","access":7,"value_min":500,"value_max":153}]}`), "en")
	if _, has := d.Capabilities[0].Attributes["min_kelvin"]; has {
		t.Errorf("attributes = %v", d.Capabilities[0].Attributes)
	}
}

// A lock whose state turns null (and has no lock_state) must not stay
// "locked" in the core: the update is a report without `locked`, never
// skipped or nil (the core keeps the previous value for a nil report).
func TestLockNullStateReplacesLocked(t *testing.T) {
	b, out, _ := newTestBridge(t)
	b.handleMessage(testBase+"/bridge/devices", []byte(`[{"ieee_address":"0xAABBCCDDEEFF0011","friendly_name":"Tür","type":"Router","definition":{"exposes":[`+
		`{"type":"lock","features":[{"type":"binary","name":"state","property":"state","access":7,"value_on":"LOCK","value_off":"UNLOCK"}]}]}}]`), false)
	const id = "aabbccddeeff0011/state"
	b.feed("Tür", `{"state":"LOCK"}`)
	if st, _ := out.last(id); st.Reported["locked"] != true {
		t.Fatalf("state = %+v", st)
	}
	n := out.mark()
	b.feed("Tür", `{"state":null}`)
	got := out.after(n)
	if len(got) != 1 || got[0].ID != id || got[0].Reported == nil || got[0].Reported["locked"] != nil {
		t.Fatalf("null update reported %+v, want an empty (non-nil) state", got)
	}
	// Also when the cached null is replayed after the device was unavailable.
	b.handleMessage(testBase+"/Tür/availability", []byte(`offline`), false)
	n = out.mark()
	b.handleMessage(testBase+"/Tür/availability", []byte(`online`), false)
	got = out.after(n)
	if len(got) != 1 || got[0].Reported == nil || got[0].Reported["locked"] != nil {
		t.Errorf("after online reported %+v", got)
	}
}

const lockDevices = `[{"ieee_address":"0xAABBCCDDEEFF0011","friendly_name":"Tür","type":"Router","definition":{"exposes":[` +
	`{"type":"lock","features":[{"type":"binary","name":"state","property":"state","access":7,"value_on":"LOCK","value_off":"UNLOCK"},` +
	`{"type":"enum","name":"lock_state","property":"lock_state","access":1,"values":["locked","unlocked","not_fully_locked"]}]}]}}]`

// After a lost MQTT connection Zigbee2MQTT replays no device state (it
// retains none): a lock must not come back as available and "locked" from
// the cache of before the outage.
func TestLockStateDroppedOnReconnect(t *testing.T) {
	b, out, _ := newTestBridge(t)
	b.handleMessage(testBase+"/bridge/devices", []byte(lockDevices), true)
	const id = "aabbccddeeff0011/state"
	b.feed("Tür", `{"state":"LOCK","lock_state":"locked","battery":80}`)
	if st, _ := out.last(id); st.Reported["locked"] != true {
		t.Fatalf("state = %+v", st)
	}
	b.setConnected(false)
	b.setConnected(true)
	n := out.mark()
	b.handleMessage(testBase+"/bridge/state", []byte(`{"state":"online"}`), true)
	got := out.after(n)
	if len(got) != 1 || got[0].Avail != pluginsdk.Available || got[0].Reported == nil || got[0].Reported["locked"] != nil {
		t.Fatalf("after reconnect reported %+v, want available with an empty state", got)
	}
	// A fresh payload reports the lock again.
	b.feed("Tür", `{"state":"UNLOCK","lock_state":"unlocked"}`)
	if st, _ := out.last(id); st.Reported["locked"] != false {
		t.Fatalf("fresh state = %+v", st)
	}
}

func TestLockStateDroppedWhenDeviceOffline(t *testing.T) {
	b, out, _ := newTestBridge(t)
	b.handleMessage(testBase+"/bridge/devices", []byte(lockDevices), true)
	const id = "aabbccddeeff0011/state"
	b.feed("Tür", `{"state":"LOCK","lock_state":"locked"}`)
	b.handleMessage(testBase+"/Tür/availability", []byte(`{"state":"offline"}`), false)
	if st, _ := out.last(id); st.Avail != pluginsdk.Unavailable {
		t.Fatalf("offline: %+v", st)
	}
	n := out.mark()
	b.handleMessage(testBase+"/Tür/availability", []byte(`{"state":"online"}`), false)
	got := out.after(n)
	if len(got) != 1 || got[0].Avail != pluginsdk.Available || got[0].Reported == nil || got[0].Reported["locked"] != nil {
		t.Fatalf("after online reported %+v, want an empty state", got)
	}
}

// A late OnUp/OnDown of a replaced MQTT connection must not change the
// bridge's connection state.
func TestStaleConnectionCallbacksIgnored(t *testing.T) {
	b, _, _ := newTestBridge(t)
	h := &handler{b: b, connGen: 2}
	h.connChanged(1, false) // the old connection reports its loss late
	if !b.connected {
		t.Fatal("stale OnDown marked the current connection down")
	}
	h.connChanged(2, false)
	if b.connected {
		t.Fatal("current OnDown ignored")
	}
	h.connChanged(1, true)
	if b.connected {
		t.Fatal("stale OnUp marked the bridge connected")
	}
}
