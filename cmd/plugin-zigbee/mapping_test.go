package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

func TestMapH1DoubleRocker(t *testing.T) {
	d, binds := mapDevice(fixture(t, "aqara_h1_double_rocker"), "en")
	want := []string{"54ef44100123abcd/action_both", "54ef44100123abcd/action_left", "54ef44100123abcd/action_right",
		"54ef44100123abcd/device_temperature", "54ef44100123abcd/linkquality", "54ef44100123abcd/state_left", "54ef44100123abcd/state_right"}
	if got := legacyCapIDs(d, binds); !slices.Equal(got, want) {
		t.Fatalf("capabilities = %v, want %v", got, want)
	}
	for _, side := range []string{"left", "right"} {
		sw := capByID(t, d, "54ef44100123abcd/state_"+side)
		if sw.Type != pluginsdk.TypeSwitch || !sw.ConfirmsState {
			t.Errorf("state_%s = %+v", side, sw)
		}
		ev := capByID(t, d, "54ef44100123abcd/action_"+side)
		if ev.Type != pluginsdk.TypeEvent || ev.ConfirmsState {
			t.Errorf("action_%s = %+v", side, ev)
		}
		events, _ := ev.Attributes["events"].([]string)
		if !slices.Equal(events, []string{"press", "double_press", "long_press", "long_release"}) {
			t.Errorf("action_%s events = %v", side, events)
		}
		if b := bindingByID(t, binds, ev.ExternalID); b.Suffix != side || b.Prop != "action" {
			t.Errorf("binding %+v", b)
		}
	}
	if b := bindingByID(t, binds, "54ef44100123abcd/state_left"); b.Prop != "state_left" {
		t.Errorf("binding %+v", b)
	}
	// What nothing maps is still reported, as a disabled diagnostic value.
	if dt := capByID(t, d, "54ef44100123abcd/device_temperature"); !dt.Diagnostic || dt.Type != pluginsdk.TypeSensor || dt.Attributes["unit"] != "°C" {
		t.Errorf("device_temperature = %+v", dt)
	}
	if capByID(t, d, "54ef44100123abcd/linkquality").Diagnostic {
		t.Error("known sensor marked diagnostic")
	}
	if d.Manufacturer != "Aqara" || d.Model != "WS-EUK02" || d.Name != "Flur Schalter" {
		t.Errorf("device = %+v", d)
	}
}

func TestMapFP300(t *testing.T) {
	d, binds := mapDevice(fixture(t, "aqara_fp300"), "en")
	want := []string{"54ef44100aa11bb2/battery", "54ef44100aa11bb2/humidity", "54ef44100aa11bb2/illuminance",
		"54ef44100aa11bb2/linkquality", "54ef44100aa11bb2/presence", "54ef44100aa11bb2/target_distance",
		"54ef44100aa11bb2/temperature", "54ef44100aa11bb2/voltage"}
	if got := legacyCapIDs(d, binds); !slices.Equal(got, want) {
		t.Fatalf("capabilities = %v, want %v", got, want)
	}
	p := capByID(t, d, "54ef44100aa11bb2/presence")
	if p.Type != pluginsdk.TypeBinarySensor || p.DisplayHint != "motion" {
		t.Errorf("presence = %+v", p)
	}
	temp := capByID(t, d, "54ef44100aa11bb2/temperature")
	if temp.Type != pluginsdk.TypeSensor || temp.DisplayHint != "temperature" || temp.Attributes["unit"] != "°C" {
		t.Errorf("temperature = %+v", temp)
	}
	if capByID(t, d, "54ef44100aa11bb2/battery").DisplayHint != "battery" {
		t.Error("battery hint")
	}
}

func TestMapE1Thermostat(t *testing.T) {
	d, binds := mapDevice(fixture(t, "aqara_e1_srts_a01"), "en")
	c := capByID(t, d, "54ef4410015566ff/climate")
	if c.Type != pluginsdk.TypeClimate || c.Attributes["min_temperature"] != 5.0 || c.Attributes["max_temperature"] != 30.0 ||
		c.Attributes["temperature_step"] != 0.5 || !slices.Equal(c.Attributes["modes"].([]string), []string{"off", "heat"}) {
		t.Errorf("climate = %+v", c)
	}
	if c.ConfirmsState {
		t.Error("a battery thermostat reports its setpoint late: no confirmation")
	}
	b := bindingByID(t, binds, c.ExternalID)
	if b.SetpointProp != "occupied_heating_setpoint" || b.ModeProp != "system_mode" || b.TempProp != "local_temperature" {
		t.Errorf("binding = %+v", b)
	}
	st, ok := b.state(map[string]any{"occupied_heating_setpoint": 21.5, "local_temperature": 20.4,
		"system_mode": "heat", "running_state": "heat"})
	if !ok || st["target_temperature"] != 21.5 || st["current_temperature"] != 20.4 || st["mode"] != "heat" || st["hvac_action"] != "heating" {
		t.Errorf("state = %v", st)
	}
	if capByID(t, d, "54ef4410015566ff/battery").Type != pluginsdk.TypeSensor {
		t.Error("battery sensor missing")
	}
}

func TestHVACActionNormalized(t *testing.T) {
	for in, want := range map[string]string{"heat": "heating", "cool": "cooling", "idle": "idle", "fan_only": "fan", "IDLE": "idle", "dry": "dry"} {
		if got := hvacAction(in); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

// A variant of the E1 TRV exposes system_mode as a writable enum of its own
// (not as a feature of the climate): it becomes the climate's mode.
func TestMapE1ThermostatStandaloneSystemMode(t *testing.T) {
	d := fixture(t, "aqara_e1_srts_a01")
	climate := &d.Definition.Exposes[0]
	var mode z2mExpose
	features := climate.Features[:0]
	for _, f := range climate.Features {
		if f.Name == "system_mode" {
			mode = f
			continue
		}
		features = append(features, f)
	}
	if mode.Name == "" {
		t.Fatal("fixture has no system_mode feature")
	}
	climate.Features = features
	d.Definition.Exposes = append(d.Definition.Exposes, mode)
	dev, binds := mapDevice(d, "en")
	c := capByID(t, dev, "54ef4410015566ff/climate")
	if !slices.Equal(c.Attributes["modes"].([]string), []string{"off", "heat"}) {
		t.Errorf("climate = %+v", c)
	}
	b := bindingByID(t, binds, c.ExternalID)
	if b.ModeProp != "system_mode" {
		t.Fatalf("binding = %+v", b)
	}
	if st, ok := b.state(map[string]any{"occupied_heating_setpoint": 20.0, "system_mode": "off"}); !ok || st["mode"] != "off" {
		t.Errorf("state = %v", st)
	}
	if p, err := commandPayload(b, "set_mode", map[string]any{"mode": "heat"}); err != nil || p["system_mode"] != "heat" {
		t.Errorf("set_mode payload = %v %v", p, err)
	}
	for _, id := range capIDs(dev) {
		if strings.Contains(id, "system_mode") {
			t.Errorf("standalone system_mode became a capability of its own: %s", id)
		}
	}
}

func TestMapColorBulb(t *testing.T) {
	d, binds := mapDevice(fixture(t, "hue_color_bulb"), "en")
	if got := legacyCapIDs(d, binds); !slices.Equal(got, []string{"00178801089abcde/linkquality", "00178801089abcde/state"}) {
		t.Fatalf("capabilities = %v", got)
	}
	l := capByID(t, d, "00178801089abcde/state")
	if l.Type != pluginsdk.TypeLight || l.Attributes["min_kelvin"] != 2000.0 || l.Attributes["max_kelvin"] != 6536.0 ||
		!slices.Equal(l.Attributes["color_modes"].([]string), []string{"color_temp", "xy"}) {
		t.Errorf("light = %+v", l)
	}
	b := bindingByID(t, binds, l.ExternalID)
	if b.BrightnessProp != "brightness" || b.BrightnessMax != 254 || b.ColorTempProp != "color_temp" || b.ColorProp != "color" || b.ColorKind != "xy" {
		t.Errorf("binding = %+v", b)
	}
	st, _ := b.state(map[string]any{"state": "ON", "brightness": 127.0, "color_temp": 250.0,
		"color": map[string]any{"x": 0.7006, "y": 0.2993}})
	if st["on"] != true || st["brightness"] != 50.0 || st["color_temp"] != 4000.0 || st["color"] != "#ff0000" {
		t.Errorf("state = %v", st)
	}
}

func TestMapINSPELNING(t *testing.T) {
	d, binds := mapDevice(fixture(t, "ikea_inspelning"), "en")
	want := []string{"943469fffe123456/current", "943469fffe123456/energy", "943469fffe123456/linkquality",
		"943469fffe123456/power", "943469fffe123456/state", "943469fffe123456/voltage"}
	if got := legacyCapIDs(d, binds); !slices.Equal(got, want) {
		t.Fatalf("capabilities = %v, want %v", got, want)
	}
	sw := capByID(t, d, "943469fffe123456/state")
	if sw.Type != pluginsdk.TypeSwitch || sw.DisplayHint != "outlet" {
		t.Errorf("switch = %+v", sw)
	}
	if p := capByID(t, d, "943469fffe123456/power"); p.Type != pluginsdk.TypeSensor || p.Attributes["unit"] != "W" {
		t.Errorf("power = %+v", p)
	}
}

func TestMapSensorsAndContact(t *testing.T) {
	d, binds := mapDevice(fixture(t, "aqara_mccgq11lm"), "en")
	c := capByID(t, d, "00158d0002c3d4e5/contact")
	if c.Type != pluginsdk.TypeBinarySensor || c.DisplayHint != "door" {
		t.Errorf("contact = %+v", c)
	}
	b := bindingByID(t, binds, c.ExternalID)
	// Zigbee2MQTT: contact true is closed; "on" is open.
	if st, _ := b.state(map[string]any{"contact": false}); st["on"] != true {
		t.Errorf("open door = %v", st)
	}
	if st, _ := b.state(map[string]any{"contact": true}); st["on"] != false {
		t.Errorf("closed door = %v", st)
	}
	d, binds = mapDevice(fixture(t, "aqara_wsdcgq11lm"), "en")
	for _, p := range []string{"temperature", "humidity", "pressure"} {
		if capByID(t, d, "00158d0001a2b3c4/"+p).Type != pluginsdk.TypeSensor {
			t.Errorf("%s is no sensor", p)
		}
	}
	b = bindingByID(t, binds, "00158d0001a2b3c4/temperature")
	if st, _ := b.state(map[string]any{"temperature": 21.37}); st["value"] != 21.37 {
		t.Errorf("state = %v", st)
	}
}

func TestMapBILRESA(t *testing.T) {
	d, _ := mapDevice(fixture(t, "ikea_bilresa"), "en")
	for _, btn := range []string{"dots_1", "dots_2"} {
		ev := capByID(t, d, "943469fffe778899/action_"+btn)
		if got := ev.Attributes["events"].([]string); !slices.Equal(got, []string{"press", "double_press", "long_press", "long_release"}) {
			t.Errorf("%s events = %v", btn, got)
		}
	}
	// Vendor actions without a gesture are passed through on the plain capability.
	ev := capByID(t, d, "943469fffe778899/action")
	got := ev.Attributes["events"].([]string)
	for _, want := range []string{"dots_1_initial_press", "scroll_clockwise", "scroll_counterclockwise"} {
		if !slices.Contains(got, want) {
			t.Errorf("action events %v lack %s", got, want)
		}
	}
}

func TestMapUnsupportedDevice(t *testing.T) {
	d, binds := mapDevice(fixture(t, "unsupported_device"), "en")
	if len(d.Capabilities) != 1 || d.Capabilities[0].Type != pluginsdk.TypeGeneric || d.Capabilities[0].ExternalID != "0123456789abcdef/generic" {
		t.Fatalf("capabilities = %+v", d.Capabilities)
	}
	if len(binds) != 1 || d.Name != "Unbekanntes Ding" || d.Manufacturer != "_TZ9999_xyz" || d.Model != "TS9999" {
		t.Errorf("device = %+v, bindings = %+v", d, binds)
	}
}

// Devices with odd definitions never panic and are still reported.
func TestMapOddDefinitions(t *testing.T) {
	for _, def := range []string{
		`{"ieee_address":"0xAA","definition":null}`,
		`{"ieee_address":"0xAA","definition":{"exposes":null}}`,
		`{"ieee_address":"0xAA","definition":{"exposes":[{"type":"mystery","features":[{"type":"x"}]},{"type":"light"},{"type":"switch"},{"type":"climate"},{"type":"cover"},{"type":"fan"},{"type":"lock"},{"type":"numeric"},{"type":"enum","name":"action"},{"type":"binary","name":"contact"}]}}`,
		`{"ieee_address":"0xAA","definition":{"exposes":[{"type":"enum","name":"action","property":"action","values":[1,2,null]}]}}`,
	} {
		var d z2mDevice
		if err := json.Unmarshal([]byte(def), &d); err != nil {
			t.Fatalf("%s: %v", def, err)
		}
		dev, binds := mapDevice(d, "en")
		if len(dev.Capabilities) == 0 || len(dev.Capabilities) != len(binds) || dev.Name != "0xAA" {
			t.Errorf("%s: device = %+v", def, dev)
		}
	}
}

func TestDeviceHasIEEEIdentifier(t *testing.T) {
	d, _ := mapDevice(z2mDevice{IEEEAddress: "0X00:15:8D:00:01:A2:B3:C4", FriendlyName: "x"}, "en")
	if len(d.Identifiers) != 1 || d.Identifiers[0] != (pluginsdk.Identifier{Kind: "ieee", Value: "00158d0001a2b3c4"}) {
		t.Errorf("identifiers = %+v", d.Identifiers)
	}
	if d.ExternalID != "00158d0001a2b3c4" {
		t.Errorf("external id = %s", d.ExternalID)
	}
	d, _ = mapDevice(fixture(t, "aqara_wsdcgq11lm"), "en")
	if d.Identifiers[0].Value != "00158d0001a2b3c4" || d.ExternalID != "00158d0001a2b3c4" {
		t.Errorf("device = %+v", d)
	}
}

func TestLegacyInterviewFlags(t *testing.T) {
	yes, no := true, false
	for _, c := range []struct {
		d    z2mDevice
		want string
	}{
		{z2mDevice{InterviewState: "failed"}, "FAILED"},
		{z2mDevice{Interviewing: &yes, InterviewCompleted: &no}, "IN_PROGRESS"},
		{z2mDevice{Interviewing: &no, InterviewCompleted: &yes}, "SUCCESSFUL"},
		{z2mDevice{Interviewing: &no, InterviewCompleted: &no}, "FAILED"},
		{z2mDevice{}, "SUCCESSFUL"},
	} {
		if got := c.d.interview(); got != c.want {
			t.Errorf("%+v: %s, want %s", c.d, got, c.want)
		}
	}
}

func TestDiagnosticSensorCarriesTextValues(t *testing.T) {
	b := binding{Type: pluginsdk.TypeSensor, Prop: "power_on_behavior"}
	if r, ok := b.state(map[string]any{"power_on_behavior": "previous"}); !ok || r["value"] != "previous" {
		t.Fatalf("enum value: %v %v", r, ok)
	}
	if r, _ := b.state(map[string]any{"power_on_behavior": 12.5}); r["value"] != 12.5 {
		t.Fatalf("number value: %v", r)
	}
}

// legacyCapIDs are the sorted IDs of the capabilities that are no settings:
// the ones a device had before settings were mapped. They must never change.
func legacyCapIDs(d pluginsdk.Device, binds []binding) []string {
	var out []string
	for _, c := range d.Capabilities {
		isSetting := false
		for _, b := range binds {
			if b.CapID == c.ExternalID && b.Setting {
				isSetting = true
			}
		}
		if !isSetting {
			out = append(out, c.ExternalID)
		}
	}
	slices.Sort(out)
	return out
}
