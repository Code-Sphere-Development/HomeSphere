package dashboards

import (
	"encoding/json"
	"testing"
)

// visible_if: the shape is checked, old layouts without it stay valid, and it survives decoding.
func TestVisibleIf(t *testing.T) {
	mk := func(v *VisibleIf) LayoutV2 {
		return oneSection(WidgetV2{ID: "a", Type: "text", W: 2, H: 1, VisibleIf: v})
	}
	val := func(s string) json.RawMessage { return json.RawMessage(s) }
	if err := Validate(mk(nil), 12, BuiltinCatalog(), noRefs{}); err != nil {
		t.Fatalf("without visible_if: %v", err)
	}
	for _, v := range []*VisibleIf{
		{CapabilityID: "c1", Op: "eq", Value: val(`"on"`)},
		{CapabilityID: "c1", Op: "ne", Value: val(`true`)},
		{CapabilityID: "c1", Op: "gt", Value: val(`20.5`)},
		{CapabilityID: "c1", Op: "lt", Value: val(`0`)},
	} {
		if err := Validate(mk(v), 12, BuiltinCatalog(), noRefs{}); err != nil {
			t.Errorf("%+v: %v", v, err)
		}
	}
	for _, v := range []*VisibleIf{
		{Op: "eq", Value: val(`1`)},
		{CapabilityID: "c1", Op: "like", Value: val(`1`)},
		{CapabilityID: "c1", Op: "eq"},
		{CapabilityID: "c1", Op: "eq", Value: val(`null`)},
		{CapabilityID: "c1", Op: "eq", Value: val(`[1]`)},
		{CapabilityID: "c1", Op: "gt", Value: val(`"x"`)},
	} {
		wantCode(t, Validate(mk(v), 12, BuiltinCatalog(), noRefs{}), CodeInvalidConfig)
	}
	head := `{"version":3,"fit":false,"tabs":[{"id":"main","subheader":[],"sections":[{"id":"s1","title":"","area_id":"","collapsible":false,"widgets":[`
	tail := `]}]}]}`
	l, err := DecodeLayout([]byte(head + `{"id":"a","type":"text","w":2,"h":1,"visible_if":{"capability_id":"c1","op":"eq","value":"home"}}` + tail))
	if err != nil || l.Tabs[0].Sections[0].Widgets[0].VisibleIf == nil || l.Tabs[0].Sections[0].Widgets[0].VisibleIf.Op != "eq" {
		t.Fatalf("decode: %+v %v", l, err)
	}
	if _, err := DecodeLayout([]byte(head + `{"id":"a","type":"text","w":2,"h":1,"visible_if":{"capability_id":"c","op":"eq","value":1,"extra":1}}` + tail)); err == nil {
		t.Fatal("unknown field in visible_if accepted")
	}
}
