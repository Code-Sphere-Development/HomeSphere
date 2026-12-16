package main

import (
	"math"
	"slices"
	"testing"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

// aqara_e1_srts_a01_full is hand-authored from the Zigbee2MQTT device page
// of the SRTS-A01 (exposes, access, values, ranges); the categories
// (config/diagnostic) are the ones Zigbee2MQTT uses for such exposes but
// were not captured from a real device.
const srtsIEEE = "54ef4410015566aa"

func TestSRTSSettingsAreMapped(t *testing.T) {
	d, binds := mapDevice(fixture(t, "aqara_e1_srts_a01_full"), "de")

	// The capabilities of the plain thermostat stay exactly as they were.
	old, oldBinds := mapDevice(fixture(t, "aqara_e1_srts_a01"), "de")
	for _, oc := range old.Capabilities {
		nc := capByID(t, d, srtsIEEE+"/"+oc.Key)
		oc.ExternalID, nc.ExternalID = "", ""
		if oc.Name != nc.Name || oc.Type != nc.Type || oc.Diagnostic != nc.Diagnostic || oc.DisplayHint != nc.DisplayHint {
			t.Errorf("%s changed: %+v -> %+v", oc.Key, oc, nc)
		}
	}
	_ = oldBinds

	want := map[string]struct {
		typ  string
		diag bool
	}{
		"child_lock":                 {pluginsdk.TypeSwitch, true},
		"sensor":                     {pluginsdk.TypeSelect, true},
		"external_temperature_input": {pluginsdk.TypeNumber, true},
		"calibrate":                  {pluginsdk.TypeButton, false},
		"window_detection":           {pluginsdk.TypeSwitch, true},
		"valve_detection":            {pluginsdk.TypeSwitch, true},
		"away_preset_temperature":    {pluginsdk.TypeNumber, true},
		"schedule":                   {pluginsdk.TypeSwitch, true},
		"identify":                   {pluginsdk.TypeButton, true},
		// read-only: as before, diagnostic raw values
		"calibrated":         {pluginsdk.TypeBinarySensor, true},
		"window_open":        {pluginsdk.TypeBinarySensor, true},
		"valve_alarm":        {pluginsdk.TypeBinarySensor, true},
		"setup":              {pluginsdk.TypeBinarySensor, true},
		"power_outage_count": {pluginsdk.TypeSensor, true},
	}
	for key, w := range want {
		c := capByID(t, d, srtsIEEE+"/"+key)
		if c.Type != w.typ || c.Diagnostic != w.diag || c.DisplayHint != "" {
			t.Errorf("%s = %+v, want %s diagnostic=%v without hint", key, c, w.typ, w.diag)
		}
	}
	if slices.Contains(capIDs(d), srtsIEEE+"/schedule_settings") {
		t.Error("a text setting stays on the plugin page")
	}
	if c := capByID(t, d, srtsIEEE+"/calibrate"); c.Name != "Kalibrieren" {
		t.Errorf("calibrate name = %q", c.Name)
	}
	if c := capByID(t, d, srtsIEEE+"/away_preset_temperature"); c.Name != "Abwesenheits-Temperatur" ||
		c.Attributes["min"] != -10.0 || c.Attributes["max"] != 35.0 || c.Attributes["unit"] != "°C" || c.Attributes["group"] != "Einstellungen" {
		t.Errorf("away temperature = %+v", c)
	}
	if c := capByID(t, d, srtsIEEE+"/sensor"); !slices.Equal(c.Attributes["options"].([]string), []string{"internal", "external"}) {
		t.Errorf("sensor = %+v", c)
	}
	for _, b := range binds {
		if b.Type == pluginsdk.TypeClimate && b.Setting {
			t.Error("climate is no setting")
		}
	}
}

func TestSettingCommandsAndState(t *testing.T) {
	_, binds := mapDevice(fixture(t, "aqara_e1_srts_a01_full"), "en")
	get := func(key string) binding { return bindingByID(t, binds, srtsIEEE+"/"+key) }
	type m = map[string]any
	for _, c := range []struct {
		key, cmd string
		args     m
		want     m
	}{
		{"calibrate", "press", nil, m{"calibrate": "calibrate"}},
		{"child_lock", "turn_on", nil, m{"child_lock": "LOCK"}},
		{"child_lock", "turn_off", nil, m{"child_lock": "UNLOCK"}},
		{"window_detection", "turn_on", nil, m{"window_detection": true}},
		{"valve_detection", "turn_off", nil, m{"valve_detection": false}},
		{"away_preset_temperature", "set_value", m{"value": 12.0}, m{"away_preset_temperature": 12.0}},
		{"sensor", "select_option", m{"option": "external"}, m{"sensor": "external"}},
	} {
		got, err := commandPayload(get(c.key), c.cmd, c.args)
		if err != nil || !payloadEqual(got, c.want) {
			t.Errorf("%s %s = %v, %v; want %v", c.key, c.cmd, got, err, c.want)
		}
	}
	for _, c := range []struct {
		key, cmd string
		args     map[string]any
	}{
		{"away_preset_temperature", "set_value", map[string]any{"value": 40.0}},
		{"sensor", "select_option", map[string]any{"option": "bogus"}},
		{"calibrate", "turn_on", nil},
		{"child_lock", "toggle", nil}, // no toggle value known
	} {
		if _, err := commandPayload(get(c.key), c.cmd, c.args); err == nil {
			t.Errorf("%s %s: no error", c.key, c.cmd)
		}
	}
	if st, ok := get("child_lock").state(map[string]any{"child_lock": "LOCK"}); !ok || st["on"] != true {
		t.Errorf("child lock state = %v", st)
	}
	if st, ok := get("away_preset_temperature").state(map[string]any{"away_preset_temperature": 12.0}); !ok || st["value"] != 12.0 {
		t.Errorf("number state = %v", st)
	}
	if st, ok := get("sensor").state(map[string]any{"sensor": "internal"}); !ok || st["option"] != "internal" {
		t.Errorf("select state = %v", st)
	}
	if _, ok := get("calibrate").state(map[string]any{"calibrate": "calibrate"}); ok {
		t.Error("a button has no state")
	}
}

// Settings that can be commanded are marked for the core as admin only;
// capabilities the device had before are not, and read-only settings need
// no mark (everybody who may view the device may read them).
func TestSettingsAreAdminOnly(t *testing.T) {
	d, _ := mapDevice(fixture(t, "aqara_e1_srts_a01_full"), "en")
	for _, c := range d.Capabilities {
		want := slices.Contains([]string{"child_lock", "sensor", "external_temperature_input", "calibrate", "window_detection",
			"valve_detection", "away_preset_temperature", "schedule", "identify"}, c.Key)
		if got := c.Attributes["admin_only"] == true; got != want {
			t.Errorf("%s: admin_only = %v, want %v", c.Key, got, want)
		}
	}
}

func TestNumberSettingBoundsAndStep(t *testing.T) {
	lo, hi, step := -10.0, 35.0, 0.5
	b := binding{Prop: "x", Type: pluginsdk.TypeNumber, RangeMin: &lo, RangeMax: &hi, RangeStep: &step, CapID: "d/x"}
	for in, want := range map[float64]float64{12: 12, 12.2: 12, 12.3: 12.5, -10: -10, 35: 35} {
		got, err := commandPayload(b, "set_value", map[string]any{"value": in})
		if err != nil || got["x"] != want {
			t.Errorf("%v -> %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []float64{-10.1, 35.1, math.NaN(), math.Inf(1)} {
		if _, err := commandPayload(b, "set_value", map[string]any{"value": in}); err == nil {
			t.Errorf("%v accepted", in)
		}
	}
	// Without any declared bound nothing is accepted; one bound is enough.
	open := binding{Prop: "x", Type: pluginsdk.TypeNumber, CapID: "d/x"}
	if _, err := commandPayload(open, "set_value", map[string]any{"value": 5.0}); err == nil {
		t.Error("a number without range accepted")
	}
	open.RangeMax = &hi
	if _, err := commandPayload(open, "set_value", map[string]any{"value": 5.0}); err != nil {
		t.Errorf("one bound: %v", err)
	}
	if _, err := commandPayload(open, "set_value", map[string]any{"value": 40.0}); err == nil {
		t.Error("above the max accepted")
	}
}

func payloadEqual(a, b map[string]any) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// A write-only enum without category (calibrate on firmware that does not
// mark it as config) is a button as well.
func TestWriteOnlyEnumWithoutCategoryIsButton(t *testing.T) {
	dev := fixture(t, "aqara_e1_srts_a01_full")
	for i := range dev.Definition.Exposes {
		if dev.Definition.Exposes[i].Name == "calibrate" {
			dev.Definition.Exposes[i].Category = ""
			dev.Definition.Exposes[i].Access = 2
		}
	}
	d, _ := mapDevice(dev, "en")
	if c := capByID(t, d, srtsIEEE+"/calibrate"); c.Type != pluginsdk.TypeButton || c.Name != "Calibrate" || c.Diagnostic {
		t.Errorf("calibrate = %+v", c)
	}
}

// A press goes out as <base>/<friendly name>/set with the value of the enum.
func TestPressPublishesToZigbee2MQTT(t *testing.T) {
	b, _, pub := newTestBridge(t, "aqara_e1_srts_a01_full")
	b.configure(testBase, levelControl)
	if err := b.command(srtsIEEE+"/calibrate", "press", nil); err != nil {
		t.Fatal(err)
	}
	if len(pub.msgs) != 1 || pub.msgs[0].Topic != "zigbee2mqtt/Bad Heizung/set" || pub.msgs[0].Payload != `{"calibrate":"calibrate"}` {
		t.Errorf("published %v", pub.msgs)
	}
}

// Settings never turn a switch into "the" switch of the device and never
// replace the generic capability of a device without a main function.
func TestSettingsDoNotChangeMainFunction(t *testing.T) {
	d, binds := mapDevice(fixture(t, "ikea_inspelning"), "en")
	if sw := capByID(t, d, "943469fffe123456/state"); sw.DisplayHint != "outlet" {
		t.Errorf("outlet hint lost: %+v", sw)
	}
	cl := capByID(t, d, "943469fffe123456/child_lock")
	if cl.Type != pluginsdk.TypeSwitch || !cl.Diagnostic || cl.DisplayHint != "" {
		t.Errorf("child lock = %+v", cl)
	}
	_ = binds

	// Only settings and diagnostics: still a generic capability.
	only := z2mDevice{IEEEAddress: "0x1", FriendlyName: "x", Definition: &z2mDefinition{Exposes: []z2mExpose{
		{Type: "enum", Name: "calibrate", Property: "calibrate", Access: 2, Category: "config", Values: []any{"calibrate"}}}}}
	d, _ = mapDevice(only, "en")
	if !slices.Contains(capIDs(d), "1/generic") {
		t.Errorf("capabilities = %v", capIDs(d))
	}
}
