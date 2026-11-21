package main

import (
	"reflect"
	"strings"
	"testing"

	"smarthome/pkg/pluginsdk"
)

func TestMapLightColor(t *testing.T) {
	res := loadFixtures(t)
	dev, binds, ok := mapDevice(res, "d-lamp")
	if !ok || dev.Name != "Stehlampe" || dev.Model != "LCT015" || dev.SuggestedArea != "Wohnzimmer" {
		t.Fatalf("device = %+v ok=%v", dev, ok)
	}
	if !reflect.DeepEqual(capIDs(dev), []string{"d-lamp.light"}) {
		t.Fatalf("caps = %v", capIDs(dev))
	}
	c := capByID(t, dev, "d-lamp.light")
	if c.Type != pluginsdk.TypeLight || !c.ConfirmsState || c.Attributes["min_kelvin"] != 2000.0 || c.Attributes["max_kelvin"] != 6536.0 ||
		!reflect.DeepEqual(c.Attributes["color_modes"], []string{"color_temp", "xy"}) {
		t.Errorf("capability = %+v", c)
	}
	st := binds[0].state(res, nil)
	hex, _ := st["color"].(string)
	if st["on"] != true || st["brightness"] != 40.0 || !strings.HasPrefix(hex, "#ff") || len(hex) != 7 {
		t.Errorf("state = %v", st)
	}
	if _, has := st["color_temp"]; has {
		t.Errorf("color_temp reported although mirek is null: %v", st)
	}
	// color temperature mode: mirek 370 -> 2703 K
	res["light"]["l-lamp"]["color_temperature"] = map[string]any{"mirek": 370.0, "mirek_valid": true,
		"mirek_schema": map[string]any{"mirek_minimum": 153.0, "mirek_maximum": 500.0}}
	if st := binds[0].state(res, nil); st["color_temp"] != 2703.0 {
		t.Errorf("state = %v", st)
	}
	// unknown values are left out, never reported as off
	res["light"]["l-lamp"]["on"] = map[string]any{"on": nil}
	res["light"]["l-lamp"]["dimming"] = map[string]any{"brightness": nil}
	if st := binds[0].state(res, nil); st["on"] != nil || st["brightness"] != nil {
		t.Errorf("unknown state = %v", st)
	}
}

func TestMapPlugIsSwitch(t *testing.T) {
	res := loadFixtures(t)
	dev, binds, ok := mapDevice(res, "d-plug")
	if !ok || !reflect.DeepEqual(capIDs(dev), []string{"d-plug.switch"}) {
		t.Fatalf("device = %+v", dev)
	}
	c := capByID(t, dev, "d-plug.switch")
	if c.Type != pluginsdk.TypeSwitch || c.DisplayHint != "outlet" || !c.ConfirmsState {
		t.Errorf("capability = %+v", c)
	}
	if st := binds[0].state(res, nil); !reflect.DeepEqual(st, map[string]any{"on": false}) {
		t.Errorf("state = %v", st)
	}
}

func TestMapSensors(t *testing.T) {
	res := loadFixtures(t)
	dev, binds, ok := mapDevice(res, "d-motion")
	if !ok || !reflect.DeepEqual(capIDs(dev), []string{"d-motion.battery", "d-motion.light_level", "d-motion.motion", "d-motion.temperature"}) {
		t.Fatalf("caps = %v", capIDs(dev))
	}
	want := map[string]map[string]any{
		"d-motion.motion":      {"on": false},
		"d-motion.temperature": {"value": 21.35},
		"d-motion.light_level": {"value": 100.0}, // 10^((20001-1)/10000) lx
		"d-motion.battery":     {"value": 87.0},
	}
	for _, b := range binds {
		if got := b.state(res, nil); !reflect.DeepEqual(got, want[b.CapID]) {
			t.Errorf("%s: state = %v, want %v", b.CapID, got, want[b.CapID])
		}
	}
	if capByID(t, dev, "d-motion.motion").Type != pluginsdk.TypeBinarySensor ||
		capByID(t, dev, "d-motion.temperature").Attributes["unit"] != "°C" {
		t.Errorf("types: %+v", dev.Capabilities)
	}
	// motion_valid=false: unknown, not "no motion"
	res["motion"]["m-motion"]["motion"] = map[string]any{"motion": false, "motion_valid": false}
	for _, b := range binds {
		if b.Kind == kindMotion {
			if got := b.state(res, nil); len(got) != 0 {
				t.Errorf("invalid motion reported as %v", got)
			}
		}
	}
}

func TestMapDimmerButtons(t *testing.T) {
	res := loadFixtures(t)
	dev, _, ok := mapDevice(res, "d-dimmer")
	want := []string{"d-dimmer.battery", "d-dimmer.button.1", "d-dimmer.button.2", "d-dimmer.button.3", "d-dimmer.button.4"}
	if !ok || !reflect.DeepEqual(capIDs(dev), want) {
		t.Fatalf("caps = %v", capIDs(dev))
	}
	if c := capByID(t, dev, "d-dimmer.button.3"); c.Type != pluginsdk.TypeEvent || c.Name != "Button 3" {
		t.Errorf("button = %+v", c)
	}
	for ev, want := range map[string]string{"short_release": "press", "long_press": "long_press", "long_release": "long_release",
		"double_short_release": "double_press", "multi_press_3": "multi_press_3"} {
		if got, ok := mapButtonEvent(ev); !ok || got != want {
			t.Errorf("%s -> %q %v, want %q", ev, got, ok, want)
		}
	}
	for _, ev := range []string{"initial_press", "repeat", ""} {
		if got, ok := mapButtonEvent(ev); ok {
			t.Errorf("%q is reported as %q", ev, got)
		}
	}
	if e := buttonEvent(map[string]any{"button": map[string]any{"button_report": map[string]any{"event": "long_press"}, "last_event": "x"}}); e != "long_press" {
		t.Errorf("button_report event = %q", e)
	}
}

func TestScenesSelectSorted(t *testing.T) {
	res := loadFixtures(t)
	dev, binds, ok := mapRoom(res, "r-living")
	if !ok || dev.ExternalID != "room:r-living" || dev.Name != "Wohnzimmer" || dev.SuggestedArea != "Wohnzimmer" {
		t.Fatalf("room device = %+v ok=%v", dev, ok)
	}
	c := capByID(t, dev, "room:r-living.scene")
	if c.Type != pluginsdk.TypeSelect || !reflect.DeepEqual(c.Attributes["options"], []string{"Energie tanken", "Entspannen", "Konzentrieren"}) {
		t.Errorf("select = %+v", c) // sorted by name; the zone scene is not a room scene
	}
	if st := binds[0].state(res, nil); !reflect.DeepEqual(st, map[string]any{"option": "Energie tanken"}) {
		t.Errorf("state = %v", st)
	}
	res["scene"]["s-energy"]["status"] = map[string]any{"active": "inactive"}
	if st := binds[0].state(res, nil); len(st) != 0 {
		t.Errorf("no active scene: state = %v", st)
	}
	if _, _, ok := mapRoom(res, "r-hall"); ok {
		t.Error("a room without scenes got a device")
	}
}

func TestHueIEEEIdentifier(t *testing.T) {
	res := loadFixtures(t)
	dev, _, _ := mapDevice(res, "d-lamp")
	if !reflect.DeepEqual(dev.Identifiers, []pluginsdk.Identifier{{Kind: "ieee", Value: "001788010baabbcc"}}) {
		t.Errorf("identifiers = %v", dev.Identifiers)
	}
	if _, _, ok := mapDevice(res, "d-bridge"); ok {
		t.Error("the bridge itself is reported as a device")
	}
	if got := normalizeIEEE("0x00:17:88-01.0B:AA:BB:CC"); got != "001788010baabbcc" {
		t.Errorf("normalizeIEEE = %q", got)
	}
}

func TestXYRoundTrip(t *testing.T) {
	for _, hex := range []string{"#ff0000", "#00ff00", "#0000ff", "#ffa500"} {
		x, y, ok := hexToXY(hex)
		if !ok {
			t.Fatal(hex)
		}
		if got := xyToHex(x, y); got != hex {
			t.Errorf("%s -> %v,%v -> %s", hex, x, y, got)
		}
	}
}
