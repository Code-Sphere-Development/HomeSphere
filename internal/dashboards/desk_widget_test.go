package dashboards

import (
	"encoding/json"
	"testing"
)

// The desk widget: bound to a capability, suggested for the display type desk
// (not any more the cover widget, which keeps the other kinds of cover), larger
// than a tile, and its options are checked.
func TestDeskWidgetSpec(t *testing.T) {
	var desk, cover *BuiltinSpec
	specs := BuiltinSpecs()
	for i := range specs {
		switch specs[i].Type {
		case "desk":
			desk = &specs[i]
		case "cover":
			cover = &specs[i]
		}
	}
	if desk == nil || cover == nil {
		t.Fatal("desk and cover must be built in")
	}
	if desk.Binding != BindCapability || len(desk.DisplayTypes) != 1 || desk.DisplayTypes[0] != "desk" {
		t.Errorf("desk: binding %q, display types %v", desk.Binding, desk.DisplayTypes)
	}
	if desk.Sizes.Min != (Size{2, 1}) || desk.Sizes.Max.W < 6 || desk.Sizes.Max.H < 4 {
		t.Errorf("desk sizes %+v", desk.Sizes)
	}
	if def := desk.Sizes.Default["desktop"]; def.H < 2 {
		t.Errorf("the suggested desk is the large one, got %+v", def)
	}
	for _, dt := range cover.DisplayTypes {
		if dt == "desk" {
			t.Error("the cover widget is no longer offered for a desk")
		}
	}
}

func TestDeskWidgetConfig(t *testing.T) {
	mk := func(cfg string) LayoutV2 {
		return oneSection(WidgetV2{ID: "a", Type: "desk", W: 4, H: 3, CapabilityID: "c1", Config: json.RawMessage(cfg)})
	}
	for _, good := range []string{
		`{}`,
		`{"name":"Tisch","style":"pill","show_state":false}`,
		`{"height_capability_id":"none","target_capability_id":"","position_1_capability_id":"c2","position_2_name":"Stehen"}`,
		`{"position_1_name":"Sitzen","position_2_name":"Stehen","position_3_name":"Kaffee","position_4_name":"Gast"}`,
	} {
		if err := Validate(mk(good), 12, BuiltinCatalog(), noRefs{}); err != nil {
			t.Errorf("%s: %v", good, err)
		}
	}
	for _, bad := range []string{
		`{"height_capability_id":1}`,
		`{"position_1_name":"ein-viel-zu-langer-name-fuer-eine-position"}`,
		`{"style":"round"}`,
	} {
		wantCode(t, Validate(mk(bad), 12, BuiltinCatalog(), noRefs{}), CodeInvalidConfig)
	}
	// Too small for a name and a key: refused by the size limits.
	small := oneSection(WidgetV2{ID: "a", Type: "desk", W: 1, H: 1, CapabilityID: "c1"})
	if err := Validate(small, 12, BuiltinCatalog(), noRefs{}); err == nil {
		t.Error("a desk of one cell must be refused")
	}
}
