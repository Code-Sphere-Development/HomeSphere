package main

import "testing"

func capNames(t *testing.T, exposes, loc string) map[string]string {
	t.Helper()
	dev, _ := mapDevice(inlineDevice(t, exposes), loc)
	out := map[string]string{}
	for _, c := range dev.Capabilities {
		out[c.Key] = c.Name
	}
	return out
}

const namesExposes = `
{"type":"switch","endpoint":"left","features":[{"type":"binary","name":"state","property":"state_left","access":7,"value_on":"ON","value_off":"OFF"}]},
{"type":"switch","endpoint":"l2","features":[{"type":"binary","name":"state","property":"state_l2","access":7,"value_on":"ON","value_off":"OFF"}]},
{"type":"numeric","name":"temperature","label":"Temperature","property":"temperature","access":1,"unit":"°C"},
{"type":"numeric","name":"temperature","label":"Temperature","property":"temperature_2","endpoint":"2","access":1,"unit":"°C"},
{"type":"numeric","name":"linkquality","label":"Linkquality","property":"linkquality","access":1},
{"type":"binary","name":"battery_low","label":"Battery low","property":"battery_low","access":1,"value_on":true,"value_off":false},
{"type":"binary","name":"child_lock","label":"Child lock","property":"child_lock","access":7,"value_on":"LOCK","value_off":"UNLOCK"},
{"type":"enum","name":"power_on_behavior","label":"Power-on behavior","property":"power_on_behavior","access":7,"values":["off","on","toggle","previous"]},
{"type":"numeric","name":"flux_capacitor_level","label":"Flux level","property":"flux_capacitor_level","access":1},
{"type":"numeric","name":"strange_value","property":"strange_value","access":1},
{"type":"enum","name":"action","property":"action","access":1,"values":["1_single","2_double","on"]}`

func TestCapabilityNames(t *testing.T) {
	de := capNames(t, namesExposes, "de")
	en := capNames(t, namesExposes, "en")
	for key, want := range map[string][2]string{
		"state_left":        {"Schalter links", "Switch left"},
		"state_l2":          {"Schalter 2", "Switch 2"},
		"temperature":       {"Temperatur", "Temperature"},
		"temperature_2":     {"Temperatur 2", "Temperature 2"},
		"linkquality":       {"Verbindungsqualität", "Link quality"},
		"battery_low":       {"Batterie schwach", "Battery low"},
		"child_lock":        {"Kindersicherung", "Child lock"},
		"power_on_behavior": {"Einschaltverhalten", "Power-on behavior"},
		"action_1":          {"Taste 1", "Button 1"},
		"action_2":          {"Taste 2", "Button 2"},
	} {
		if de[key] != want[0] || en[key] != want[1] {
			t.Errorf("%s: de %q (want %q), en %q (want %q)", key, de[key], want[0], en[key], want[1])
		}
	}
}

func TestUnknownNameFallback(t *testing.T) {
	// The expose label wins over the humanized key; without a label the key is humanized.
	for _, loc := range []string{"de", "en", ""} {
		n := capNames(t, namesExposes, loc)
		if n["flux_capacitor_level"] != "Flux level" || n["strange_value"] != "Strange value" {
			t.Errorf("%q: unknown names %q, %q", loc, n["flux_capacitor_level"], n["strange_value"])
		}
	}
}

func TestExposeNameSuffix(t *testing.T) {
	for _, c := range []struct{ key, endpoint, want string }{
		{"state_right", "", "Schalter rechts"},
		{"power_l3", "", "Leistung 3"},
		{"power", "left", "Leistung links"},
		{"color_temp_startup", "", "Color temp startup"}, // not a side or number: stays unknown
		{"", "", ""},
	} {
		if got := exposeName("de", c.key, c.endpoint, ""); got != c.want {
			t.Errorf("exposeName(%q, %q) = %q, want %q", c.key, c.endpoint, got, c.want)
		}
	}
}

func TestDeviceNameStaysUntranslated(t *testing.T) {
	d, _ := mapDevice(inlineDevice(t, namesExposes), "de")
	if d.Name != "inline" {
		t.Errorf("device name %q", d.Name)
	}
}

func capAttrs(t *testing.T, exposes, loc, key string) map[string]any {
	t.Helper()
	dev, _ := mapDevice(inlineDevice(t, exposes), loc)
	for _, c := range dev.Capabilities {
		if c.Key == key {
			return c.Attributes
		}
	}
	t.Fatalf("no capability %s", key)
	return nil
}

func TestValueAndModeLabels(t *testing.T) {
	de := capAttrs(t, namesExposes, "de", "power_on_behavior")["value_labels"].(map[string]string)
	if de["off"] != "Aus" || de["on"] != "An" || de["toggle"] != "Umschalten" || de["previous"] != "Wie zuvor" {
		t.Errorf("de labels %v", de)
	}
	en := capAttrs(t, namesExposes, "en", "power_on_behavior")["value_labels"].(map[string]string)
	if en["toggle"] != "Toggle" || en["previous"] != "Previous" {
		t.Errorf("en labels %v", en)
	}
	climate := `{"type":"climate","features":[{"type":"numeric","name":"occupied_heating_setpoint","property":"occupied_heating_setpoint","access":7},
{"type":"enum","name":"system_mode","property":"system_mode","access":7,"values":["off","heat","auto","vendor_x"]}]}`
	a := capAttrs(t, climate, "de", "climate")
	ml := a["mode_labels"].(map[string]string)
	if ml["heat"] != "Heizen" || ml["auto"] != "Automatisch" || len(ml) != 3 {
		t.Errorf("mode labels %v", ml) // unknown vendor_x stays out
	}
	if m := a["modes"].([]string); m[3] != "vendor_x" {
		t.Errorf("modes stay raw: %v", m)
	}
}

func TestGenericCapabilityName(t *testing.T) {
	for loc, want := range map[string]string{"de": "Allgemein", "en": "Generic"} {
		if n := capNames(t, `{"type":"switch","features":[]}`, loc)["generic"]; n != want {
			t.Errorf("%s: %q", loc, n)
		}
	}
}
