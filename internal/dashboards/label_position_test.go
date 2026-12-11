package dashboards

import (
	"encoding/json"
	"testing"
)

// label_position (above | below) is accepted by the widgets that show a label
// with a value, refused for other values; stored layouts without it stay valid.
func TestLabelPositionOption(t *testing.T) {
	grid := func(typ string, ref WidgetV2, cfg string) LayoutV2 {
		ref.ID, ref.Type, ref.W, ref.H = "a", typ, 3, 1
		if cfg != "" {
			ref.Config = json.RawMessage(cfg)
		}
		return oneSection(ref)
	}
	for _, c := range []struct {
		typ string
		ref WidgetV2
	}{
		{"climate", WidgetV2{CapabilityID: "c1"}},
		{"device_values", WidgetV2{DeviceID: "d1"}},
	} {
		for _, good := range []string{``, `{}`, `{"label_position":"above"}`, `{"label_position":"below"}`} {
			if err := Validate(grid(c.typ, c.ref, good), 12, BuiltinCatalog(), noRefs{}); err != nil {
				t.Errorf("%s %q: %v", c.typ, good, err)
			}
		}
		for _, bad := range []string{`{"label_position":"left"}`, `{"label_position":1}`} {
			wantCode(t, Validate(grid(c.typ, c.ref, bad), 12, BuiltinCatalog(), noRefs{}), CodeInvalidConfig)
		}
	}
}

// The info chips with a label take label_position; the calendar selection has none.
func TestLabelPositionInfoChips(t *testing.T) {
	has := map[string]bool{}
	for _, s := range BuiltinSpecs() {
		if s.Zone != ZoneSubheader {
			continue
		}
		var schema struct {
			Properties map[string]json.RawMessage `json:"properties"`
		}
		if len(s.ConfigSchema) > 0 {
			if err := json.Unmarshal(s.ConfigSchema, &schema); err != nil {
				t.Fatalf("%s: %v", s.Type, err)
			}
		}
		_, has[s.Type] = schema.Properties["label_position"]
	}
	for _, typ := range []string{"info_value", "info_average", "info_count", "info_power", "info_energy", "info_weather", "info_tasks", "info_health", "info_calendar", "info_timer"} {
		if !has[typ] {
			t.Errorf("%s: no label_position in the config schema", typ)
		}
	}
	if has["info_calendar_select"] {
		t.Error("info_calendar_select has no label and must not get label_position")
	}

	chip := func(typ string, cfg string) LayoutV2 {
		l := oneSection()
		w := SubWidget{ID: "i1", Type: typ}
		if typ == "info_average" {
			cfg = `{"display_type":"temperature",` + cfg[1:]
		}
		w.Config = json.RawMessage(cfg)
		l.Tabs[0].Subheader = []SubWidget{w}
		return l
	}
	for _, typ := range []string{"info_tasks", "info_health", "info_power", "info_energy", "info_average"} {
		if err := Validate(chip(typ, `{"label_position":"below"}`), 12, BuiltinCatalog(), noRefs{}); err != nil {
			t.Errorf("%s below: %v", typ, err)
		}
		wantCode(t, Validate(chip(typ, `{"label_position":"x"}`), 12, BuiltinCatalog(), noRefs{}), CodeInvalidConfig)
	}
}

// device_values is bound to a device and needs one.
func TestDeviceValuesBinding(t *testing.T) {
	w := WidgetV2{ID: "a", Type: "device_values", W: 3, H: 1}
	wantCode(t, Validate(oneSection(w), 12, BuiltinCatalog(), noRefs{}), CodeUnknownRef)
	w.DeviceID = "d1"
	if err := Validate(oneSection(w), 12, BuiltinCatalog(), noRefs{}); err != nil {
		t.Error(err)
	}
	for _, size := range [][2]int{{3, 1}, {7, 1}, {12, 1}, {4, 2}} {
		w.W, w.H = size[0], size[1]
		if err := Validate(oneSection(w), 12, BuiltinCatalog(), noRefs{}); err != nil {
			t.Errorf("%v: %v", size, err)
		}
	}
	c := WidgetV2{ID: "c", Type: "climate", W: 8, H: 1, CapabilityID: "c1"}
	if err := Validate(oneSection(c), 12, BuiltinCatalog(), noRefs{}); err != nil {
		t.Errorf("climate 8x1: %v", err)
	}
}
