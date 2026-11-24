package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
	"smarthome/internal/devices"
)

// fixtures are anonymized Home Assistant registry dumps (testdata/*.json).
type fixtures struct {
	areas    []Area
	devices  []HADevice
	entities []Entity
	states   []State
}

func loadJSON(t testing.TB, name string, v any) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

func loadFixtures(t testing.TB) fixtures {
	t.Helper()
	var f fixtures
	loadJSON(t, "area_registry.json", &f.areas)
	loadJSON(t, "device_registry.json", &f.devices)
	loadJSON(t, "entity_registry.json", &f.entities)
	loadJSON(t, "states.json", &f.states)
	return f
}

func mapFixtures(t testing.TB) map[string]pluginsdk.Device {
	t.Helper()
	f := loadFixtures(t)
	out := map[string]pluginsdk.Device{}
	for _, d := range MapRegistry(f.areas, nil, f.devices, f.entities, f.states) {
		if _, dup := out[d.ExternalID]; dup {
			t.Fatalf("duplicate device %s", d.ExternalID)
		}
		out[d.ExternalID] = d
	}
	return out
}

// Device IDs of the fixtures.
const (
	devFritzBox   = "a1f0c2d3e4f5a6b7c8d9e0f1a2b3c4d5"
	devFritzHue   = "b2e1d3c4b5a6978877665544332211aa" // FRITZ!Box tracked device of the Hue Bridge
	devHueBridge  = "c3d2e1f0a9b8c7d6e5f4a3b2c1d0e9f8"
	devHueLamp    = "d4c3b2a1f0e9d8c7b6a5f4e3d2c1b0a9"
	devZ2MSensor  = "e5f4a3b2c1d0e9f8a7b6c5d4e3f2a1b0"
	devMatterLock = "f6a5b4c3d2e1f0a9b8c7d6e5f4a3b2c1"
	devZHAPlug    = "0a1b2c3d4e5f60718293a4b5c6d7e8f9"
	devTado       = "1b2c3d4e5f60718293a4b5c6d7e8f90a"
)

func capOf(t testing.TB, devs map[string]pluginsdk.Device, entityID string) (pluginsdk.Device, pluginsdk.Capability) {
	t.Helper()
	for _, d := range devs {
		for _, c := range d.Capabilities {
			if c.ExternalID == entityID {
				return d, c
			}
		}
	}
	t.Fatalf("capability %s not mapped", entityID)
	return pluginsdk.Device{}, pluginsdk.Capability{}
}

func hasCap(devs map[string]pluginsdk.Device, entityID string) bool {
	for _, d := range devs {
		for _, c := range d.Capabilities {
			if c.ExternalID == entityID {
				return true
			}
		}
	}
	return false
}

func TestMapDomainToCapType(t *testing.T) {
	want := map[string]string{
		"light": "light", "switch": "switch", "lock": "lock", "cover": "cover", "climate": "climate", "fan": "fan",
		"vacuum": "vacuum", "sensor": "sensor", "binary_sensor": "binary_sensor", "camera": "camera",
		"media_player": "media_player", "button": "button", "number": "number", "select": "select",
		"alarm_control_panel": "alarm", "scene": "button", "script": "button", "input_boolean": "switch",
		"input_number": "number", "input_select": "select",
		"automation": "generic", "sun": "generic", "weather": "generic", "person": "generic", "input_button": "generic",
	}
	for domain, typ := range want {
		if got := capTypeOf(domain); got != typ {
			t.Errorf("capTypeOf(%q) = %q, want %q", domain, got, typ)
		}
		if !slices.Contains(allCapTypes, typ) {
			t.Errorf("%s: %q is not a capability type", domain, typ)
		}
	}
	devs := mapFixtures(t)
	for entity, typ := range map[string]string{
		"light.leselampe": "light", "lock.haustur": "lock", "input_boolean.urlaubsmodus": "switch",
		"scene.abendlicht": "button", "climate.heizung_wohnzimmer": "climate", "binary_sensor.haustur_door": "binary_sensor",
	} {
		if _, c := capOf(t, devs, entity); c.Type != typ {
			t.Errorf("%s: type %q, want %q", entity, c.Type, typ)
		}
	}
}

var allCapTypes = []string{"switch", "light", "lock", "cover", "climate", "fan", "vacuum", "alarm", "sensor",
	"binary_sensor", "number", "select", "camera", "media_player", "button", "generic"}

func identifiersOf(d pluginsdk.Device) map[string][]string {
	out := map[string][]string{}
	for _, id := range d.Identifiers {
		out[id.Kind] = append(out[id.Kind], id.Value)
	}
	return out
}

func TestMapIdentifiers(t *testing.T) {
	devs := mapFixtures(t)
	cases := map[string]map[string][]string{
		devFritzBox:  {"mac": {"3ca62f112233"}, "name": {"FRITZ!Box 7590"}},
		devFritzHue:  {"mac": {"001788aabbcc"}, "name": {"Philips-hue"}},
		devHueBridge: {"mac": {"001788aabbcc"}, "serial": {"001788aabbcc"}, "name": {"Hue Bridge"}},
		devHueLamp:   {"name": {"Leselampe"}}, // name_by_user wins over name
		devZ2MSensor: {"ieee": {"00158d0001a2b3c4"}, "name": {"Klima Wohnzimmer"}},
		devMatterLock: {"matter": {"deviceid_0000000000000001-0000000000000005-MatterNodeDevice"},
			"serial": {"NK4A1B2C3D"}, "name": {"Haustür"}},
		devZHAPlug: {"ieee": {"00124b0022334455"}, "name": {"Kaffeemaschine"}},
		// serial_number "unknown" is passed on; the core drops placeholders.
		devTado: {"serial": {"unknown"}, "name": {"Heizung Wohnzimmer"}},
	}
	for id, want := range cases {
		d, ok := devs[id]
		if !ok {
			t.Errorf("device %s not mapped", id)
			continue
		}
		if got := identifiersOf(d); !reflect.DeepEqual(got, want) {
			t.Errorf("%s (%s): identifiers %v, want %v", id, d.Name, got, want)
		}
	}
	// FRITZ!Box tracked device and the Hue Bridge share the MAC, so the core
	// merges the internet switch into the real bridge.
	if identifiersOf(devs[devFritzHue])["mac"][0] != identifiersOf(devs[devHueBridge])["mac"][0] {
		t.Error("FRITZ!Box device and Hue Bridge do not share the MAC")
	}
}

func TestMapIdentifierParsing(t *testing.T) {
	cases := []struct {
		dev  HADevice
		want map[string][]string
	}{
		{HADevice{ID: "1", Name: "a", Identifiers: []Pair{{"mqtt", "zigbee2mqtt_0x00158D0001A2B3C4"}}},
			map[string][]string{"ieee": {"00158d0001a2b3c4"}, "name": {"a"}}},
		{HADevice{ID: "2", Name: "b", Identifiers: []Pair{{"mqtt", "zigbee2mqtt_bridge_0x00124b0000000001"}}},
			map[string][]string{"name": {"b"}}}, // the Z2M bridge device itself is no Zigbee device
		{HADevice{ID: "3", Name: "c", Connections: []Pair{{"mac", "AA-BB-CC-DD-EE-FF"}, {"upnp", "uuid:1"}}},
			map[string][]string{"mac": {"aabbccddeeff"}, "name": {"c"}}},
		{HADevice{ID: "4", Name: "d", Identifiers: []Pair{{"zha", "00:15:8d:00:01:a2:b3:c4"}},
			Connections: []Pair{{"zigbee", "00:15:8d:00:01:a2:b3:c4"}}},
			map[string][]string{"ieee": {"00158d0001a2b3c4"}, "name": {"d"}}},
		{HADevice{ID: "5", Name: "", NameByUser: ""}, map[string][]string{}},
		{HADevice{ID: "6", Name: "f", Identifiers: []Pair{{"matter", "serial_ABC123"}}},
			map[string][]string{"serial": {"ABC123"}, "name": {"f"}}},
	}
	for _, c := range cases {
		got := identifiersOf(pluginsdk.Device{Identifiers: deviceIdentifiers(c.dev)})
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("device %s: identifiers %v, want %v", c.dev.ID, got, c.want)
		}
	}
}

func TestPairToleratesNonStrings(t *testing.T) {
	var d HADevice
	if err := json.Unmarshal([]byte(`{"id":"x","identifiers":[["integration", 12345], ["a"]],"connections":null}`), &d); err != nil {
		t.Fatal(err)
	}
	if len(d.Identifiers) != 2 || d.Identifiers[0] != (Pair{"integration", "12345"}) || d.Identifiers[1] != (Pair{"a", ""}) {
		t.Errorf("identifiers = %v", d.Identifiers)
	}
}

func TestDisabledEntitiesSkipped(t *testing.T) {
	devs := mapFixtures(t)
	if hasCap(devs, "sensor.klima_wohnzimmer_linkquality") {
		t.Error("disabled entity mapped")
	}
	if _, ok := devs["entity:automation.flurlicht_nachts"]; ok {
		t.Error("disabled standalone entity became a device")
	}
	// Hidden entities are kept and marked.
	_, c := capOf(t, devs, "sensor.klima_wohnzimmer_battery")
	if c.Attributes["hidden"] != true {
		t.Errorf("hidden entity attributes = %v", c.Attributes)
	}
}

func TestStandaloneEntityBecomesDevice(t *testing.T) {
	devs := mapFixtures(t)
	d, ok := devs["entity:input_boolean.urlaubsmodus"]
	if !ok {
		t.Fatalf("standalone entity not mapped; devices %v", slices.Collect(mapsKeys(devs)))
	}
	if d.Name != "Urlaubsmodus" || d.SuggestedArea != "Wohnzimmer" || len(d.Capabilities) != 1 ||
		d.Capabilities[0].ExternalID != "input_boolean.urlaubsmodus" || d.Capabilities[0].Type != "switch" {
		t.Errorf("device = %+v", d)
	}
	if got := identifiersOf(d); !reflect.DeepEqual(got, map[string][]string{"name": {"Urlaubsmodus"}}) {
		t.Errorf("identifiers = %v", got)
	}
	// Entities only in get_states (no registry entry) are not imported.
	if _, ok := devs["entity:sun.sun"]; ok {
		t.Error("state-only entity imported")
	}
	// 8 HA devices + 2 enabled standalone entities.
	if len(devs) != 10 {
		t.Errorf("%d devices, want 10: %v", len(devs), slices.Collect(mapsKeys(devs)))
	}
}

func mapsKeys(m map[string]pluginsdk.Device) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// TestSuggestedFloor: the floor of the suggested area goes along; without
// a floor registry (older HA) or a floor of the area, none.
func TestSuggestedFloor(t *testing.T) {
	f := loadFixtures(t)
	eg := 0
	floors := []Floor{{FloorID: "erdgeschoss", Name: "Erdgeschoss", Level: &eg}, {FloorID: "og", Name: "Obergeschoss"}}
	devs := map[string]pluginsdk.Device{}
	for _, d := range MapRegistry(f.areas, floors, f.devices, f.entities, f.states) {
		devs[d.ExternalID] = d
	}
	if d := devs[devHueLamp]; d.SuggestedArea != "Küche" || d.SuggestedFloor != "Erdgeschoss" || d.SuggestedFloorLevel != 0 {
		t.Errorf("lamp: %q / %q %d", d.SuggestedArea, d.SuggestedFloor, d.SuggestedFloorLevel)
	}
	if d := devs[devZ2MSensor]; d.SuggestedFloor != "Erdgeschoss" {
		t.Errorf("sensor (Wohnzimmer): floor %q", d.SuggestedFloor)
	}
	for id, d := range devs {
		if (d.SuggestedArea == "" || d.SuggestedArea == "Flur" || d.SuggestedArea == "Büro") && d.SuggestedFloor != "" {
			t.Errorf("%s in %q: floor %q", id, d.SuggestedArea, d.SuggestedFloor)
		}
	}
	for _, d := range MapRegistry(f.areas, nil, f.devices, f.entities, f.states) {
		if d.SuggestedFloor != "" {
			t.Errorf("without floor registry: %s floor %q", d.ExternalID, d.SuggestedFloor)
		}
	}
}

func TestDeviceFields(t *testing.T) {
	devs := mapFixtures(t)
	lamp := devs[devHueLamp]
	if lamp.Name != "Leselampe" || lamp.Manufacturer != "Signify Netherlands B.V." || lamp.Model != "Hue color lamp" {
		t.Errorf("lamp = %+v", lamp)
	}
	// The entity's area overrides the device's area.
	if lamp.SuggestedArea != "Küche" {
		t.Errorf("lamp area = %q, want Küche (entity area)", lamp.SuggestedArea)
	}
	if devs[devZ2MSensor].SuggestedArea != "Wohnzimmer" {
		t.Errorf("sensor area = %q", devs[devZ2MSensor].SuggestedArea)
	}
	if devs[devFritzHue].SuggestedArea != "" {
		t.Errorf("tracked device area = %q", devs[devFritzHue].SuggestedArea)
	}
	// Capability names: registry name, original name, friendly name.
	for entity, name := range map[string]string{
		"binary_sensor.haustur_door":          "Türkontakt",
		"sensor.klima_wohnzimmer_temperature": "Temperature",
		"light.leselampe":                     "Leselampe",
	} {
		if _, c := capOf(t, devs, entity); c.Name != name {
			t.Errorf("%s: name %q, want %q", entity, c.Name, name)
		}
	}
	// Devices and capabilities come sorted.
	f := loadFixtures(t)
	list := MapRegistry(f.areas, nil, f.devices, f.entities, f.states)
	if !slices.IsSortedFunc(list, func(a, b pluginsdk.Device) int { return cmpStr(a.ExternalID, b.ExternalID) }) {
		t.Error("devices not sorted by external id")
	}
	for _, d := range list {
		if !slices.IsSortedFunc(d.Capabilities, func(a, b pluginsdk.Capability) int { return cmpStr(a.ExternalID, b.ExternalID) }) {
			t.Errorf("%s: capabilities not sorted", d.ExternalID)
		}
	}
}

func cmpStr(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func TestDisplayHints(t *testing.T) {
	devs := mapFixtures(t)
	for entity, hint := range map[string]string{
		"switch.kaffeemaschine":               "outlet",
		"binary_sensor.haustur_door":          "door",
		"sensor.klima_wohnzimmer_temperature": "temperature",
		"sensor.klima_wohnzimmer_humidity":    "humidity",
		"sensor.klima_wohnzimmer_battery":     "battery",
		"light.leselampe":                     "",
	} {
		if _, c := capOf(t, devs, entity); c.DisplayHint != hint {
			t.Errorf("%s: hint %q, want %q", entity, c.DisplayHint, hint)
		}
	}
	cases := []struct{ domain, class, want string }{
		{"binary_sensor", "window", "window"}, {"binary_sensor", "garage_door", "door"},
		{"binary_sensor", "motion", "motion"}, {"binary_sensor", "occupancy", "motion"},
		{"binary_sensor", "moisture", "water"}, {"sensor", "pm25", "air_quality"}, {"sensor", "carbon_dioxide", "air_quality"},
		{"switch", "outlet", "outlet"}, {"sensor", "door", ""}, {"lock", "door", ""}, {"binary_sensor", "smoke", ""},
	}
	for _, c := range cases {
		if got := displayHint(c.domain, c.class); got != c.want {
			t.Errorf("displayHint(%s, %s) = %q, want %q", c.domain, c.class, got, c.want)
		}
	}
	// Every hint the bridge can produce must be compatible with the type.
	for key, hint := range displayHints {
		if !devices.DisplayCompatible(devices.DisplayType(hint), devices.CapType(capTypeOf(key.domain))) {
			t.Errorf("%s/%s: hint %q incompatible with %s", key.domain, key.class, hint, capTypeOf(key.domain))
		}
	}
}

func TestConfirmsState(t *testing.T) {
	devs := mapFixtures(t)
	for entity, want := range map[string]bool{
		"light.leselampe":            true,
		"lock.haustur":               true,
		"switch.kaffeemaschine":      true,
		"input_boolean.urlaubsmodus": true,
		"climate.heizung_wohnzimmer": false, // no hvac_action attribute
		"scene.abendlicht":           false,
	} {
		if _, c := capOf(t, devs, entity); c.ConfirmsState != want {
			t.Errorf("%s: ConfirmsState %v, want %v", entity, c.ConfirmsState, want)
		}
	}
	st := State{EntityID: "climate.x", State: "heat", Attributes: map[string]any{"hvac_action": "heating"}}
	ds := MapRegistry(nil, nil, nil, []Entity{{EntityID: "climate.x"}, {EntityID: "button.y"}, {EntityID: "script.z"}},
		[]State{st})
	for _, d := range ds {
		want := d.ExternalID == "entity:climate.x"
		if d.Capabilities[0].ConfirmsState != want {
			t.Errorf("%s: ConfirmsState %v, want %v", d.ExternalID, d.Capabilities[0].ConfirmsState, want)
		}
	}
}

func TestUnavailableMapsToAvailability(t *testing.T) {
	cases := []struct {
		state string
		want  pluginsdk.Availability
	}{
		{"unavailable", pluginsdk.Unavailable}, {"unknown", pluginsdk.Unknown}, {"on", pluginsdk.Available},
	}
	for _, c := range cases {
		avail, rep := MapState("switch", &State{EntityID: "switch.x", State: c.state})
		if avail != c.want {
			t.Errorf("%s: availability %s, want %s", c.state, avail, c.want)
		}
		if c.want != pluginsdk.Available && rep != nil {
			t.Errorf("%s: reported %v, want none", c.state, rep)
		}
	}
	if avail, rep := MapState("switch", nil); avail != pluginsdk.Unknown || rep != nil {
		t.Errorf("missing state: %s %v", avail, rep)
	}
	// The fixture's plug is unavailable.
	f := loadFixtures(t)
	for _, s := range f.states {
		if s.EntityID == "switch.kaffeemaschine" {
			if avail, _ := MapState("switch", &s); avail != pluginsdk.Unavailable {
				t.Errorf("plug availability %s", avail)
			}
		}
	}
}

func TestBrightnessScaling(t *testing.T) {
	for raw, want := range map[float64]float64{255: 100, 128: 50, 0: 0, 1: 0, 3: 1, 254: 100} {
		_, rep := MapState("light", &State{EntityID: "light.x", State: "on", Attributes: map[string]any{"brightness": raw}})
		if rep["brightness"] != want {
			t.Errorf("brightness %v -> %v, want %v", raw, rep["brightness"], want)
		}
	}
	// set_brightness p reaches HA as round(p*2.55) and comes back as p.
	for p := 0; p <= 100; p++ {
		haValue := float64(int(float64(p)*255/100 + 0.5))
		_, rep := MapState("light", &State{EntityID: "light.x", State: "on", Attributes: map[string]any{"brightness": haValue}})
		if rep["brightness"] != float64(p) {
			t.Errorf("round trip %d -> %v -> %v", p, haValue, rep["brightness"])
		}
	}
	_, rep := MapState("light", &State{EntityID: "light.x", State: "off", Attributes: map[string]any{"brightness": nil}})
	if _, ok := rep["brightness"]; ok || rep["on"] != false {
		t.Errorf("off light = %v", rep)
	}
}

func TestStateMapping(t *testing.T) {
	cases := []struct {
		domain string
		st     State
		want   map[string]any
	}{
		{"light", State{State: "on", Attributes: map[string]any{"brightness": 255.0, "color_temp_kelvin": 2702.0,
			"rgb_color": []any{255.0, 167.0, 87.0}}},
			map[string]any{"state": "on", "on": true, "brightness": 100.0, "color_temp": 2702.0, "color": "#ffa757"}},
		{"switch", State{State: "off"}, map[string]any{"state": "off", "on": false}},
		{"input_boolean", State{State: "on"}, map[string]any{"state": "on", "on": true}},
		{"lock", State{State: "locked"}, map[string]any{"state": "locked", "locked": true}},
		{"lock", State{State: "unlocked"}, map[string]any{"state": "unlocked", "locked": false}},
		{"lock", State{State: "jammed"}, map[string]any{"state": "jammed"}},
		{"climate", State{State: "heat", Attributes: map[string]any{"temperature": 21.5, "current_temperature": 20.6,
			"hvac_action": "heating"}},
			map[string]any{"state": "heat", "mode": "heat", "target_temperature": 21.5, "current_temperature": 20.6,
				"hvac_action": "heating"}},
		{"sensor", State{State: "21.4", Attributes: map[string]any{"unit_of_measurement": "°C"}},
			map[string]any{"state": "21.4", "value": 21.4, "unit": "°C"}},
		{"sensor", State{State: "sunny"}, map[string]any{"state": "sunny", "value": "sunny"}},
		{"binary_sensor", State{State: "on"}, map[string]any{"state": "on", "on": true}},
		{"cover", State{State: "open", Attributes: map[string]any{"current_position": 60.0}},
			map[string]any{"state": "open", "position": 60.0}},
		{"fan", State{State: "on", Attributes: map[string]any{"percentage": 33.0}},
			map[string]any{"state": "on", "on": true, "percentage": 33.0}},
		{"media_player", State{State: "playing", Attributes: map[string]any{"volume_level": 0.25}},
			map[string]any{"state": "playing", "on": true, "playing": true, "volume": 25.0}},
		{"media_player", State{State: "off"}, map[string]any{"state": "off", "on": false, "playing": false}},
		{"alarm_control_panel", State{State: "armed_away"}, map[string]any{"state": "armed_away", "mode": "armed_away"}},
		{"number", State{State: "12.5"}, map[string]any{"state": "12.5", "value": 12.5}},
		{"input_number", State{State: "3"}, map[string]any{"state": "3", "value": 3.0}},
		{"select", State{State: "eco"}, map[string]any{"state": "eco", "option": "eco"}},
		{"input_select", State{State: "Abend"}, map[string]any{"state": "Abend", "option": "Abend"}},
		{"vacuum", State{State: "docked"}, map[string]any{"state": "docked"}},
		{"automation", State{State: "on"}, map[string]any{"state": "on"}},
	}
	for _, c := range cases {
		c.st.EntityID = c.domain + ".x"
		avail, rep := MapState(c.domain, &c.st)
		if avail != pluginsdk.Available || !reflect.DeepEqual(rep, c.want) {
			t.Errorf("%s %q: %s %v, want %v", c.domain, c.st.State, avail, rep, c.want)
		}
	}
}

// syntheticRegistry builds a registry of nDev devices with nEnt enabled
// entities in total, spread over the mapped domains, all available.
func syntheticRegistry(nDev, nEnt int) ([]Area, []HADevice, []Entity, []State) {
	areas := make([]Area, 12)
	for i := range areas {
		areas[i] = Area{AreaID: fmt.Sprintf("area_%d", i), Name: fmt.Sprintf("Raum %d", i)}
	}
	devs := make([]HADevice, nDev)
	for i := range devs {
		devs[i] = HADevice{ID: fmt.Sprintf("dev%05d", i), Name: fmt.Sprintf("Gerät %d", i), Manufacturer: "Acme",
			Model: "M1", AreaID: areas[i%len(areas)].AreaID,
			Connections: []Pair{{"mac", fmt.Sprintf("02:00:00:00:%02x:%02x", i/256, i%256)}}}
	}
	type kind struct {
		domain string
		state  string
		attrs  map[string]any
	}
	kinds := []kind{
		{"sensor", "21.5", map[string]any{"unit_of_measurement": "°C", "device_class": "temperature"}},
		{"sensor", "48", map[string]any{"unit_of_measurement": "%", "device_class": "humidity"}},
		{"binary_sensor", "off", map[string]any{"device_class": "door"}},
		{"light", "on", map[string]any{"brightness": 128.0, "color_temp_kelvin": 3000.0}},
		{"switch", "off", nil},
		{"sensor", "87", map[string]any{"unit_of_measurement": "%", "device_class": "battery"}},
		{"number", "5", map[string]any{"min": 0.0, "max": 10.0, "step": 1.0}},
		{"select", "eco", map[string]any{"options": []any{"eco", "comfort"}}},
		{"climate", "heat", map[string]any{"temperature": 21.0, "current_temperature": 20.5, "hvac_action": "idle"}},
		{"cover", "open", map[string]any{"current_position": 100.0}},
	}
	ents := make([]Entity, 0, nEnt)
	states := make([]State, 0, nEnt)
	for i := 0; i < nEnt; i++ {
		k := kinds[i%len(kinds)]
		id := fmt.Sprintf("%s.e%05d", k.domain, i)
		ents = append(ents, Entity{EntityID: id, DeviceID: devs[i%nDev].ID, Platform: "synthetic",
			OriginalName: fmt.Sprintf("Entität %d", i)})
		attrs := map[string]any{"friendly_name": fmt.Sprintf("Entität %d", i)}
		for ak, av := range k.attrs {
			attrs[ak] = av
		}
		states = append(states, State{EntityID: id, State: k.state, Attributes: attrs})
	}
	return areas, devs, ents, states
}

func TestInitialImportPerformance(t *testing.T) {
	areas, devs, ents, states := syntheticRegistry(220, 1900)
	start := time.Now()
	out := MapRegistry(areas, nil, devs, ents, states)
	for _, d := range out {
		for _, c := range d.Capabilities {
			MapState(domainOf(c.ExternalID), nil)
		}
	}
	elapsed := time.Since(start)
	t.Logf("MapRegistry: 220 devices / 1900 entities in %s", elapsed)
	if elapsed > 500*time.Millisecond {
		t.Errorf("MapRegistry took %s, want < 500ms", elapsed)
	}
	n := 0
	for _, d := range out {
		n += len(d.Capabilities)
	}
	if len(out) != 220 || n != 1900 {
		t.Errorf("%d devices / %d capabilities, want 220 / 1900", len(out), n)
	}
}

func TestServiceCallMapping(t *testing.T) {
	call, err := buildServiceCall("light.wohnzimmer", "set_brightness", map[string]any{"value": 40.0})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(call)
	want := `{"domain":"light","service":"turn_on","service_data":{"brightness_pct":40},"target":{"entity_id":"light.wohnzimmer"}}`
	if string(b) != want {
		t.Errorf("call = %s\nwant   %s", b, want)
	}
	cases := []struct {
		entity, cmd string
		args        map[string]any
		domain, svc string
		data        map[string]any
	}{
		{"lock.haustur", "unlock", nil, "lock", "unlock", nil},
		{"lock.haustur", "lock", nil, "lock", "lock", nil},
		{"button.restart", "press", nil, "button", "press", nil},
		{"scene.abendlicht", "press", nil, "scene", "turn_on", nil},
		{"script.gute_nacht", "press", nil, "script", "turn_on", nil},
		{"light.x", "set_color_temp", map[string]any{"kelvin": 2700.0}, "light", "turn_on", map[string]any{"color_temp_kelvin": 2700.0}},
		{"light.x", "set_color", map[string]any{"rgb": "#ffa757"}, "light", "turn_on", map[string]any{"rgb_color": []int{255, 167, 87}}},
		{"input_boolean.x", "toggle", nil, "input_boolean", "toggle", nil},
		{"cover.x", "set_position", map[string]any{"value": 30.0}, "cover", "set_cover_position", map[string]any{"position": 30.0}},
		{"cover.x", "stop", nil, "cover", "stop_cover", nil},
		{"climate.x", "set_mode", map[string]any{"mode": "heat"}, "climate", "set_hvac_mode", map[string]any{"hvac_mode": "heat"}},
		{"climate.x", "set_target_temperature", map[string]any{"value": 21.5}, "climate", "set_temperature", map[string]any{"temperature": 21.5}},
		{"fan.x", "set_percentage", map[string]any{"value": 50.0}, "fan", "set_percentage", map[string]any{"percentage": 50.0}},
		{"vacuum.x", "return_home", nil, "vacuum", "return_to_base", nil},
		{"alarm_control_panel.x", "arm_night", nil, "alarm_control_panel", "alarm_arm_night", nil},
		{"alarm_control_panel.x", "disarm", nil, "alarm_control_panel", "alarm_disarm", nil},
		{"input_number.x", "set_value", map[string]any{"value": 3.0}, "input_number", "set_value", map[string]any{"value": 3.0}},
		{"select.x", "select_option", map[string]any{"option": "eco"}, "select", "select_option", map[string]any{"option": "eco"}},
		{"media_player.x", "set_volume", map[string]any{"value": 25.0}, "media_player", "volume_set", map[string]any{"volume_level": 0.25}},
		{"media_player.x", "next", nil, "media_player", "media_next_track", nil},
	}
	for _, c := range cases {
		call, err := buildServiceCall(c.entity, c.cmd, c.args)
		if err != nil {
			t.Errorf("%s %s: %v", c.entity, c.cmd, err)
			continue
		}
		if call.Domain != c.domain || call.Service != c.svc || !reflect.DeepEqual(call.ServiceData, c.data) ||
			!reflect.DeepEqual(call.Target, map[string]any{"entity_id": c.entity}) {
			t.Errorf("%s %s: %+v, want %s.%s %v", c.entity, c.cmd, call, c.domain, c.svc, c.data)
		}
	}
}

// TestServiceTableCoversAllCommands: every command the core offers for a
// capability type (devices.Commands) maps to a service call for every HA
// domain that becomes that type.
func TestServiceTableCoversAllCommands(t *testing.T) {
	domainsByType := map[string][]string{}
	for _, d := range []string{"light", "switch", "lock", "cover", "climate", "fan", "vacuum", "sensor", "binary_sensor",
		"camera", "media_player", "button", "number", "select", "alarm_control_panel", "scene", "script",
		"input_boolean", "input_number", "input_select", "automation"} {
		typ := capTypeOf(d)
		domainsByType[typ] = append(domainsByType[typ], d)
	}
	n := 0
	for _, typ := range allCapTypes {
		for _, spec := range devices.Commands(devices.CapType(typ)) {
			args := map[string]any{}
			for _, p := range spec.Params {
				switch p.Kind {
				case devices.ParamNumber:
					args[p.Name] = 50.0
					if p.Min != nil && *p.Min > 50 {
						args[p.Name] = *p.Min
					}
				case devices.ParamColor:
					args[p.Name] = "#102030"
				default:
					args[p.Name] = "heat"
				}
			}
			for _, domain := range domainsByType[typ] {
				n++
				if _, err := buildServiceCall(domain+".x", spec.Name, args); err != nil {
					t.Errorf("%s (%s) %s: %v", domain, typ, spec.Name, err)
				}
			}
		}
	}
	if n < 40 {
		t.Errorf("only %d domain/command pairs checked", n)
	}
	for _, c := range []struct{ entity, cmd string }{
		{"sensor.x", "turn_on"}, {"automation.x", "turn_on"}, {"light.x", "explode"}, {"lock.x", "toggle"},
	} {
		_, err := buildServiceCall(c.entity, c.cmd, nil)
		if code := errCode(err); code != "unsupported" {
			t.Errorf("%s %s: error %v, want unsupported", c.entity, c.cmd, err)
		}
	}
	for _, c := range []struct {
		entity, cmd string
		args        map[string]any
	}{
		{"light.x", "set_brightness", nil}, {"light.x", "set_brightness", map[string]any{"value": "x"}},
		{"light.x", "set_color", map[string]any{"rgb": "red"}}, {"select.x", "select_option", map[string]any{"option": 1.0}},
	} {
		if code := errCode(func() error { _, err := buildServiceCall(c.entity, c.cmd, c.args); return err }()); code != "invalid_args" {
			t.Errorf("%s %s %v: code %q, want invalid_args", c.entity, c.cmd, c.args, code)
		}
	}
}

func errCode(err error) string {
	var e *pluginsdk.Error
	if err == nil {
		return ""
	}
	if errors.As(err, &e) {
		return e.Code
	}
	return "?"
}
