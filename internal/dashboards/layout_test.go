package dashboards

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"smarthome/internal/devices"
	"smarthome/internal/policy"
)

func tile(id string, w, h int) WidgetV2 { return WidgetV2{ID: id, Type: "text", W: w, H: h} }

func oneSection(ws ...WidgetV2) LayoutV2 {
	return singleTab(false, []SectionV2{{ID: "s1", Widgets: ws}})
}

func TestColumns(t *testing.T) {
	if Columns(FFPhone) != 4 || Columns(FFTablet) != 8 || Columns(FFDesktop) != 12 {
		t.Fatal("columns")
	}
}

func TestConvertLayoutV1(t *testing.T) {
	raw := `{"sections":[
	  {"title":"Wohnzimmer","area_id":"a1","compact":true,"widgets":[
	    {"kind":"capability","capability_id":"c1","read_only":true},
	    {"kind":"group","capability_id":"c2","read_only":false}]},
	  {"title":"","area_id":"","compact":false,"widgets":[
	    {"kind":"health_summary","read_only":false},{"kind":"health_list","read_only":false},{"kind":"placeholder","read_only":true}]}]}`
	l, err := ConvertLayout([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	type sw struct {
		Type string
		W, H int
		Cap  string
	}
	var got [][]sw
	for _, s := range l.Tabs[0].Sections {
		var row []sw
		for _, w := range s.Widgets {
			if w.X != nil || w.Y != nil || w.ID == "" {
				t.Errorf("v1 has no positions, ids are generated: %+v", w)
			}
			row = append(row, sw{w.Type, w.W, w.H, w.CapabilityID})
		}
		got = append(got, row)
	}
	want := [][]sw{{{"tile", 2, 1, "c1"}, {"group", 2, 1, "c2"}}, {{"health_summary", 4, 1, ""}, {"health_list", 4, 3, ""}, {"text", 4, 1, ""}}}
	if l.Version != 3 || len(l.Tabs) != 1 || l.Tabs[0].ID != MainTab || len(l.Tabs[0].Subheader) != 0 ||
		!reflect.DeepEqual(got, want) || l.Tabs[0].Sections[0].Title != "Wohnzimmer" || l.Tabs[0].Sections[0].AreaID != "a1" {
		t.Fatalf("%+v", l)
	}
	if err := Validate(Place(l, 12), 12, BuiltinCatalog(), noRefs{}); err != nil {
		t.Fatalf("converted layout must validate: %v", err)
	}
	// v3 passes through, unknown versions are refused.
	again, err := ConvertLayout(mustJSON(t, l))
	if err != nil || !reflect.DeepEqual(again, l) {
		t.Fatalf("v3 passthrough: %v", err)
	}
	if _, err := ConvertLayout([]byte(`{"version":7,"sections":[]}`)); err == nil {
		t.Fatal("version 7 accepted")
	}
	if _, err := ConvertLayout([]byte(`{"sections": oops}`)); err == nil {
		t.Fatal("garbage accepted")
	}
}

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestPlaceFillsGaps(t *testing.T) {
	l := oneSection(
		WidgetV2{ID: "fixed", Type: "text", W: 2, H: 1, X: ptrInt(0), Y: ptrInt(0)},
		tile("a", 2, 1), tile("b", 2, 1), tile("c", 2, 1))
	p := Place(l, 4)
	pos := func(i int) [2]int { w := p.Tabs[0].Sections[0].Widgets[i]; return [2]int{*w.X, *w.Y} }
	if pos(0) != [2]int{0, 0} || pos(1) != [2]int{2, 0} || pos(2) != [2]int{0, 1} || pos(3) != [2]int{2, 1} {
		t.Fatalf("%v %v %v %v", pos(0), pos(1), pos(2), pos(3))
	}
	if l.Tabs[0].Sections[0].Widgets[1].X != nil {
		t.Fatal("input changed")
	}
}

type placeFixture struct {
	Name     string   `json:"name"`
	Cols     int      `json:"cols"`
	Input    LayoutV2 `json:"input"`
	Expected LayoutV2 `json:"expected"`
}

// TestPlaceFixtures runs the cases shared with the web engine
// (web/src/lib/layout/fixtures).
func TestPlaceFixtures(t *testing.T) {
	files, err := filepath.Glob("../../web/src/lib/layout/fixtures/*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("no fixtures: %v", err)
	}
	canon := func(l LayoutV2) any {
		var v any
		if err := json.Unmarshal(mustJSON(t, l), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var fx placeFixture
		if err := json.Unmarshal(raw, &fx); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		t.Run(fx.Name, func(t *testing.T) {
			if got := Place(fx.Input, fx.Cols); !reflect.DeepEqual(canon(got), canon(fx.Expected)) {
				t.Fatalf("got %s\nwant %s", mustJSON(t, got), mustJSON(t, fx.Expected))
			}
		})
	}
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var le *LayoutError
	if !errors.As(err, &le) || le.Code != code {
		t.Fatalf("want code %s, got %v", code, err)
	}
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("%v should match ErrInvalid", err)
	}
}

func TestValidateOK(t *testing.T) {
	l := singleTab(false, []SectionV2{{ID: "s1", AreaID: "a1", Widgets: []WidgetV2{
		{ID: "w1", Type: "tile", W: 2, H: 1, CapabilityID: "c1", Config: json.RawMessage(`{"x":1}`)},
		{ID: "w2", Type: "text", W: 4, H: 1}}}})
	refs := setRefs{caps: map[string]bool{"c1": true}, areas: map[string]bool{"a1": true}}
	if err := Validate(l, 4, BuiltinCatalog(), refs); err != nil {
		t.Fatal(err)
	}
}

func TestValidateTooManyWidgets(t *testing.T) {
	ws := make([]WidgetV2, MaxWidgets+1)
	for i := range ws {
		ws[i] = WidgetV2{ID: "w" + string(rune('A'+i%26)) + strings.Repeat("x", i/26), Type: "spacer", W: 1, H: 1}
	}
	wantCode(t, Validate(oneSection(ws...), 12, BuiltinCatalog(), noRefs{}), CodeTooManyWidgets)
	if err := Validate(oneSection(ws[:MaxWidgets]...), 12, BuiltinCatalog(), noRefs{}); err != nil {
		t.Fatalf("exactly %d widgets: %v", MaxWidgets, err)
	}
}

func TestValidateTooLarge(t *testing.T) {
	w := tile("w1", 2, 1)
	w.Config = mustJSON(t, map[string]string{"text": strings.Repeat("x", MaxLayoutBytes)})
	wantCode(t, Validate(oneSection(w), 4, BuiltinCatalog(), noRefs{}), CodeTooLarge)
}

func TestValidateOverlap(t *testing.T) {
	a := WidgetV2{ID: "a", Type: "text", W: 2, H: 2, X: ptrInt(0), Y: ptrInt(0)}
	b := WidgetV2{ID: "b", Type: "text", W: 2, H: 1, X: ptrInt(1), Y: ptrInt(1)}
	wantCode(t, Validate(oneSection(a, b), 4, BuiltinCatalog(), noRefs{}), CodeOverlap)
	b.X = ptrInt(2)
	if err := Validate(oneSection(a, b), 4, BuiltinCatalog(), noRefs{}); err != nil {
		t.Fatal(err)
	}
	// Auto-placed widgets never overlap fixed ones.
	if err := Validate(oneSection(a, tile("c", 2, 2), tile("d", 4, 1)), 4, BuiltinCatalog(), noRefs{}); err != nil {
		t.Fatal(err)
	}
}

func TestValidateOutOfGrid(t *testing.T) {
	cat := BuiltinCatalog()
	for name, w := range map[string]WidgetV2{
		"wider than grid": tile("a", 5, 1),
		"zero height":     tile("a", 1, 0),
		"past right edge": {ID: "a", Type: "text", W: 2, H: 1, X: ptrInt(3), Y: ptrInt(0)},
		"negative":        {ID: "a", Type: "text", W: 2, H: 1, X: ptrInt(-1), Y: ptrInt(0)},
		"above type max":  {ID: "a", Type: "tile", W: 4, H: 5, CapabilityID: "c"},
		"below type min":  {ID: "a", Type: "statistics", W: 1, H: 1, CapabilityID: "c"},
	} {
		if err := Validate(oneSection(w), 4, cat, noRefs{}); err == nil {
			t.Errorf("%s accepted", name)
		} else {
			wantCode(t, err, CodeOutOfGrid)
		}
	}
	// A type whose minimum is as wide as the grid may fill the grid.
	if err := Validate(oneSection(WidgetV2{ID: "a", Type: "calendar_month", W: 4, H: 4}), 4, cat, noRefs{}); err != nil {
		t.Fatal(err)
	}
}

func TestValidateUnknownType(t *testing.T) {
	wantCode(t, Validate(oneSection(WidgetV2{ID: "a", Type: "nope", W: 1, H: 1}), 4, BuiltinCatalog(), noRefs{}), CodeUnknownType)
}

func TestValidateUnknownRef(t *testing.T) {
	refs := setRefs{caps: map[string]bool{"c1": true}, devs: map[string]bool{"d1": true}, areas: map[string]bool{"a1": true}}
	cat := BuiltinCatalog()
	for name, l := range map[string]LayoutV2{
		"capability": oneSection(WidgetV2{ID: "a", Type: "tile", W: 2, H: 1, CapabilityID: "gone"}),
		"device":     oneSection(WidgetV2{ID: "a", Type: "tile", W: 2, H: 1, CapabilityID: "c1", DeviceID: "merged"}),
		"area":       oneSection(WidgetV2{ID: "a", Type: "area", W: 2, H: 2, AreaID: "gone"}),
		"section":    singleTab(false, []SectionV2{{ID: "s", AreaID: "gone"}}),
		"unbound":    oneSection(WidgetV2{ID: "a", Type: "tile", W: 2, H: 1}),
		"group":      oneSection(WidgetV2{ID: "a", Type: "group", W: 2, H: 1}),
	} {
		t.Run(name, func(t *testing.T) { wantCode(t, Validate(l, 4, cat, refs), CodeUnknownRef) })
	}
	if err := Validate(oneSection(WidgetV2{ID: "a", Type: "group", W: 2, H: 1, DeviceID: "d1"}), 4, cat, refs); err != nil {
		t.Fatal(err)
	}
}

type schemaCatalog struct{ schema string }

func (c schemaCatalog) Lookup(t string) (WidgetSpec, bool) {
	return WidgetSpec{MinW: 1, MinH: 1, MaxW: 4, MaxH: 4, Binding: BindNone, ConfigSchema: json.RawMessage(c.schema)}, t == "x-demo"
}

func TestValidateInvalidConfig(t *testing.T) {
	cat := schemaCatalog{`{"type":"object","required":["n"],"additionalProperties":false,"properties":{
		"n":{"type":"integer","minimum":1,"maximum":5},"mode":{"type":"string","enum":["a","b"]},"tags":{"type":"array","items":{"type":"string"}}}}`}
	mk := func(cfg string) LayoutV2 {
		return oneSection(WidgetV2{ID: "a", Type: "x-demo", W: 1, H: 1, Config: json.RawMessage(cfg)})
	}
	for _, bad := range []string{`{}`, `{"n":0}`, `{"n":6}`, `{"n":1.5}`, `{"n":"1"}`, `{"n":1,"mode":"c"}`, `{"n":1,"extra":true}`, `{"n":1,"tags":[1]}`, `[1]`, `"s"`, `{`} {
		wantCode(t, Validate(mk(bad), 4, cat, noRefs{}), CodeInvalidConfig)
	}
	for _, good := range []string{`{"n":3}`, `{"n":5,"mode":"b","tags":["x"]}`} {
		if err := Validate(mk(good), 4, cat, noRefs{}); err != nil {
			t.Errorf("%s: %v", good, err)
		}
	}
	// Without a schema any object is fine, anything else is not.
	if err := Validate(oneSection(WidgetV2{ID: "a", Type: "text", W: 1, H: 1, Config: json.RawMessage(`{"k":[1]}`)}), 4, BuiltinCatalog(), noRefs{}); err != nil {
		t.Fatal(err)
	}
	wantCode(t, Validate(oneSection(WidgetV2{ID: "a", Type: "text", W: 1, H: 1, Config: json.RawMessage(`5`)}), 4, BuiltinCatalog(), noRefs{}), CodeInvalidConfig)
	// Version and ids.
	wantCode(t, Validate(LayoutV2{Version: 1}, 4, BuiltinCatalog(), noRefs{}), CodeInvalidConfig)
	wantCode(t, Validate(oneSection(tile("a", 1, 1), tile("a", 1, 1)), 4, BuiltinCatalog(), noRefs{}), CodeInvalidConfig)
	wantCode(t, Validate(oneSection(tile("", 1, 1)), 4, BuiltinCatalog(), noRefs{}), CodeInvalidConfig)
}

// TestBuiltinSpecsMatchWebCopy keeps the Go and the web copy of the built-in
// widget specs identical, and checks the catalog covers every type.
func TestBuiltinSpecsMatchWebCopy(t *testing.T) {
	web, err := os.ReadFile("../../web/src/lib/widgets/builtin-specs.json")
	if err != nil {
		t.Fatal(err)
	}
	if string(web) != string(builtinSpecsJSON) {
		t.Fatal("web/src/lib/widgets/builtin-specs.json differs from internal/dashboards/builtin-specs.json; copy the latter over it")
	}
	var list []BuiltinSpec
	if err := json.Unmarshal(builtinSpecsJSON, &list); err != nil {
		t.Fatal(err)
	}
	want := []string{"tile", "light", "climate", "cover", "desk", "lock", "media", "media_remote", "vacuum", "printer", "value", "device_values", "graph", "statistics", "group", "area",
		"health_summary", "health_list", "battery_list", "task_list", "chore_week", "calendar_agenda", "calendar_month", "weather", "presence", "temperature_list", "opening_list", "energy_usage", "power_list", "energy_by_device", "camera", "clock", "text", "spacer",
		"info_value", "info_count", "info_average", "info_tasks", "info_health", "lights_off", "info_calendar", "info_calendar_select", "info_power", "info_energy", "info_weather", "room", "number", "timer", "info_timer", "news_list", "energy_stats", "energy_flow", "map"}
	// Configs for types whose schema requires a field.
	configs := map[string]json.RawMessage{"task_list": json.RawMessage(`{"list_id":"l1"}`),
		"info_count": json.RawMessage(`{"display_type":"window"}`), "info_average": json.RawMessage(`{"display_type":"temperature"}`)}
	var got []string
	for _, b := range list {
		got = append(got, b.Type)
		s, ok := BuiltinCatalog().Lookup(b.Type)
		if !ok || s.Binding == "" {
			t.Errorf("%s not in catalog", b.Type)
		}
		if b.Zone == ZoneSubheader {
			sw := SubWidget{ID: "a", Type: b.Type, CapabilityID: "c", Config: configs[b.Type]}
			if s.Zone != ZoneSubheader || Validate(v3(TabV3{ID: MainTab, Subheader: []SubWidget{sw}}), 12, BuiltinCatalog(), noRefs{}) != nil {
				t.Errorf("%s: invalid in a subheader", b.Type)
			}
			continue
		}
		if b.Zone != "" {
			t.Errorf("%s: zone %q", b.Type, b.Zone)
		}
		for ff, cols := range map[string]int{"phone": 4, "tablet": 8, "desktop": 12} {
			d, ok := b.Sizes.Default[ff]
			l := oneSection(WidgetV2{ID: "a", Type: b.Type, W: d.W, H: d.H, CapabilityID: "c", DeviceID: "d", AreaID: "a", Config: configs[b.Type]})
			if !ok || Validate(l, cols, BuiltinCatalog(), noRefs{}) != nil {
				t.Errorf("%s: default size for %s missing or invalid", b.Type, ff)
			}
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("types %v", got)
	}
}

func TestSetLayoutRevisions(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	d := f.dash("X")
	l := oneSection(tile("a", 2, 1))
	rev, err := f.svc.SetLayout(ctx, d.ID, FFTablet, 0, l, noRefs{})
	if err != nil || rev != 1 {
		t.Fatalf("%d %v", rev, err)
	}
	// Second creator with the same base loses.
	if _, err := f.svc.SetLayout(ctx, d.ID, FFTablet, 0, l, noRefs{}); !errors.Is(err, ErrLayoutConflict) {
		t.Fatalf("stale create: %v", err)
	}
	if rev, err = f.svc.SetLayout(ctx, d.ID, FFTablet, 1, l, noRefs{}); err != nil || rev != 2 {
		t.Fatalf("%d %v", rev, err)
	}
	if _, err := f.svc.SetLayout(ctx, d.ID, FFTablet, 1, l, noRefs{}); !errors.Is(err, ErrLayoutConflict) {
		t.Fatalf("stale update: %v", err)
	}
	if _, err := f.svc.SetLayout(ctx, d.ID, FFTablet, 7, l, noRefs{}); !errors.Is(err, ErrLayoutConflict) {
		t.Fatalf("future revision: %v", err)
	}
	if _, err := f.svc.SetLayout(ctx, d.ID, FFTablet, -1, l, noRefs{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("negative: %v", err)
	}
	if _, err := f.svc.SetLayout(ctx, "missing", FFTablet, 0, l, noRefs{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing dashboard: %v", err)
	}
	// Revisions are per form factor.
	if rev, err = f.svc.SetLayout(ctx, d.ID, FFPhone, 0, l, noRefs{}); err != nil || rev != 1 {
		t.Fatalf("phone %d %v", rev, err)
	}
	// ReadOnly is never stored; a legacy v1 row (revision 0) can be replaced.
	ro := tile("r", 2, 1)
	ro.ReadOnly = true
	if _, err := f.svc.SetLayout(ctx, d.ID, FFDesktop, 0, oneSection(ro), noRefs{}); err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := f.db.QueryRow(`SELECT layout_json FROM dashboard_layouts WHERE form_factor='desktop'`).Scan(&raw); err != nil || strings.Contains(raw, "read_only") {
		t.Fatalf("%s %v", raw, err)
	}
	if _, err := f.db.Exec(`UPDATE dashboard_layouts SET layout_json='{"sections":[]}', revision=0 WHERE form_factor='desktop'`); err != nil {
		t.Fatal(err)
	}
	if st, ok, err := f.svc.StoredLayout(ctx, d.ID, FFDesktop); err != nil || !ok || st.Layout.Version != 3 || st.Revision != 0 {
		t.Fatalf("v1 read as v3: %+v %v %v", st, ok, err)
	}
	if _, err := f.svc.SetLayout(ctx, d.ID, FFDesktop, 0, l, noRefs{}); err != nil {
		t.Fatalf("replace legacy row: %v", err)
	}
	// Template dashboards have no own layout.
	tpl, err := f.svc.Create(ctx, NewDashboard{Template: TemplateLighting})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.SetLayout(ctx, tpl.ID, FFDesktop, 0, l, noRefs{}); err == nil {
		t.Fatal("template layout accepted")
	} else {
		wantCode(t, err, CodeTemplateReadOnly)
	}
	// An invalid layout stores nothing.
	if _, err := f.svc.SetLayout(ctx, d.ID, FFDesktop, 2, oneSection(WidgetV2{ID: "a", Type: "nope", W: 1, H: 1}), noRefs{}); err == nil {
		t.Fatal("unknown type accepted")
	}
}

func TestDeleteLayoutInherits(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	d := f.dash("X")
	for _, ff := range []FormFactor{FFTablet, FFDesktop} {
		if _, err := f.svc.SetLayout(ctx, d.ID, ff, 0, oneSection(tile(string(ff), 2, 1)), noRefs{}); err != nil {
			t.Fatal(err)
		}
	}
	v, err := f.svc.LayoutFor(ctx, d, nil, nil, FFTablet)
	if err != nil || v.InheritedFrom != "" || v.Revision != 1 {
		t.Fatalf("%+v %v", v, err)
	}
	if err := f.svc.DeleteLayout(ctx, d.ID, FFTablet); err != nil {
		t.Fatal(err)
	}
	v, err = f.svc.LayoutFor(ctx, d, nil, nil, FFTablet)
	if err != nil || v.InheritedFrom != FFDesktop || v.Revision != 0 || v.Layout.Tabs[0].Sections[0].Widgets[0].ID != "desktop" {
		t.Fatalf("inherits the desktop layout: %+v %v", v, err)
	}
	if err := f.svc.DeleteLayout(ctx, d.ID, FFTablet); err != nil {
		t.Fatalf("deleting twice: %v", err)
	}
	if err := f.svc.DeleteLayout(ctx, "missing", FFTablet); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
}

func TestConvertTemplate(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	tpl, err := f.svc.Create(ctx, NewDashboard{Template: TemplateLighting})
	if err != nil {
		t.Fatal(err)
	}
	vis := []devices.DeviceView{devView("d1", "Lampe", nil, capView("c1", "Licht", devices.CapLight, "light", policy.LevelControl))}
	d, err := f.svc.Convert(ctx, tpl.ID, vis, nil)
	if err != nil || d.Template != "" || d.ID != tpl.ID {
		t.Fatalf("%+v %v", d, err)
	}
	for _, ff := range []FormFactor{FFPhone, FFTablet, FFDesktop} {
		st, ok, err := f.svc.StoredLayout(ctx, d.ID, ff)
		if err != nil || !ok || st.From != ff || st.Revision != 1 || len(st.Layout.Tabs[0].Sections) != 1 ||
			st.Layout.Tabs[0].Sections[0].Widgets[0].CapabilityID != "c1" || st.Layout.Tabs[0].Sections[0].Widgets[0].X == nil {
			t.Fatalf("%s: %+v %v %v", ff, st, ok, err)
		}
	}
	list, err := f.svc.Templates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, ti := range list {
		if ti.ID == TemplateLighting && ti.Exists {
			t.Fatal("template should be offered again")
		}
	}
	if _, err := f.svc.Convert(ctx, d.ID, vis, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("convert own dashboard: %v", err)
	}
	if _, err := f.svc.Convert(ctx, "missing", vis, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	// The template can be created again next to the converted dashboard.
	if _, err := f.svc.Create(ctx, NewDashboard{Template: TemplateLighting}); err != nil {
		t.Fatal(err)
	}
}

func TestValidateHostileSizesAreRejectedFast(t *testing.T) {
	cat := BuiltinCatalog()
	big := WidgetV2{ID: "a", Type: "text", W: 2, H: 2_000_000_000, X: ptrInt(0), Y: ptrInt(0)}
	wide := WidgetV2{ID: "a", Type: "text", W: 2_000_000_000, H: 1}
	far := WidgetV2{ID: "a", Type: "text", W: 1, H: 1, X: ptrInt(0), Y: ptrInt(1_000_000_000)}
	partial := WidgetV2{ID: "a", Type: "text", W: 1, H: 1, Y: ptrInt(1_000_000_000)}
	for name, w := range map[string]WidgetV2{"tall": big, "wide": wide, "far": far, "partial": partial} {
		t.Run(name, func(t *testing.T) {
			wantCode(t, Validate(oneSection(w, tile("b", 1, 1)), 12, cat, noRefs{}), CodeOutOfGrid)
		})
	}
	// Place itself skips hostile fixed widgets instead of walking their cells.
	_ = Place(oneSection(big, tile("b", 1, 1)), 12)
}

func TestSetLayoutRevisionSurvivesDelete(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	d := f.dash("X")
	l := oneSection(tile("a", 2, 1))
	if rev, err := f.svc.SetLayout(ctx, d.ID, FFTablet, 0, l, noRefs{}); err != nil || rev != 1 {
		t.Fatalf("%d %v", rev, err)
	}
	if err := f.svc.DeleteLayout(ctx, d.ID, FFTablet); err != nil {
		t.Fatal(err)
	}
	rev, err := f.svc.SetLayout(ctx, d.ID, FFTablet, 0, l, noRefs{}) // editor that saw "no layout"
	if err != nil || rev != 2 {
		t.Fatalf("recreate: %d %v", rev, err)
	}
	if _, err := f.svc.SetLayout(ctx, d.ID, FFTablet, 1, l, noRefs{}); !errors.Is(err, ErrLayoutConflict) {
		t.Fatalf("stale editor holding the old revision 1: %v", err)
	}
	// Delete without recreate: a stale save is refused too.
	if err := f.svc.DeleteLayout(ctx, d.ID, FFTablet); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.SetLayout(ctx, d.ID, FFTablet, 2, l, noRefs{}); !errors.Is(err, ErrLayoutConflict) {
		t.Fatalf("stale after delete: %v", err)
	}
}

// A widget whose foreign type is gone (package removed, plugin disabled)
// does not block saving the rest of the layout while it stays unchanged;
// a changed or new widget of an unknown type is still refused.
func TestSetLayoutKeepsUnchangedUnknownForeignWidgets(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	d := f.dash("X")
	foreign := SpecMap{
		"x-gauge":    {MinW: 1, MinH: 1, MaxW: 4, MaxH: 4, Binding: BindNone, ConfigSchema: json.RawMessage(`{"type":"object"}`)},
		"p-sim-dial": {MinW: 1, MinH: 1, MaxW: 4, MaxH: 4, Binding: BindNone},
	}
	f.svc.SetCatalog(Catalogs{BuiltinCatalog(), foreign})
	gauge := WidgetV2{ID: "g", Type: "x-gauge", W: 2, H: 1, Config: json.RawMessage(`{"label":"Öl", "max":10}`)}
	dial := WidgetV2{ID: "p", Type: "p-sim-dial", W: 1, H: 1}
	rev, err := f.svc.SetLayout(ctx, d.ID, FFTablet, 0, oneSection(gauge, dial, tile("a", 2, 1)), noRefs{})
	if err != nil {
		t.Fatal(err)
	}
	f.svc.SetCatalog(BuiltinCatalog()) // package removed, plugin disabled

	// Unchanged (config re-encoded, moved) plus another built-in tile: saved.
	moved := gauge
	moved.Config = json.RawMessage(`{"max":10,"label":"Öl"}`)
	moved.X, moved.Y = ptrInt(4), ptrInt(2)
	if rev, err = f.svc.SetLayout(ctx, d.ID, FFTablet, rev, oneSection(moved, dial, tile("a", 2, 1), tile("b", 1, 1)), noRefs{}); err != nil {
		t.Fatalf("unchanged foreign widgets: %v", err)
	}
	changed := map[string]WidgetV2{}
	c := gauge
	c.Config = json.RawMessage(`{"label":"Gas"}`)
	changed["config"] = c
	c = gauge
	c.W = 3
	changed["size"] = c
	c = gauge
	c.Type = "x-other"
	changed["type"] = c
	c = gauge
	c.ID = "new"
	changed["new widget"] = c
	c = gauge
	c.CapabilityID = "cap1"
	changed["binding"] = c
	for name, w := range changed {
		_, err := f.svc.SetLayout(ctx, d.ID, FFTablet, rev, oneSection(w, dial), noRefs{})
		var le *LayoutError
		if !errors.As(err, &le) || le.Code != CodeUnknownType {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Not a foreign namespace: an unknown built-in-looking type never passes.
	if _, err := f.svc.SetLayout(ctx, d.ID, FFTablet, rev, oneSection(WidgetV2{ID: "a", Type: "nope", W: 2, H: 1}), noRefs{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown plain type: %v", err)
	}
}

// TestSectionWidth: a section is 0 (full) to cols columns wide, its widgets
// live on a grid as wide as the section, and a width beyond the form
// factor's columns counts as full width when placing.
func TestSectionWidth(t *testing.T) {
	cat := BuiltinCatalog()
	half := func(w int, ws ...WidgetV2) LayoutV2 {
		return singleTab(false, []SectionV2{{ID: "a", W: w, Widgets: ws}, {ID: "b", W: w}, {ID: "c"}})
	}
	if err := Validate(half(6, tile("w1", 6, 1)), 12, cat, noRefs{}); err != nil {
		t.Fatalf("two half sections: %v", err)
	}
	if err := Validate(half(0, tile("w1", 12, 1)), 12, cat, noRefs{}); err != nil {
		t.Fatalf("w 0 = full width: %v", err)
	}
	wantCode(t, Validate(half(13), 12, cat, noRefs{}), CodeOutOfGrid)                  // wider than the dashboard
	wantCode(t, Validate(half(-1), 12, cat, noRefs{}), CodeOutOfGrid)                  // negative
	wantCode(t, Validate(half(6), 4, cat, noRefs{}), CodeOutOfGrid)                    // a phone layout has 4 columns
	wantCode(t, Validate(half(6, tile("w1", 7, 1)), 12, cat, noRefs{}), CodeOutOfGrid) // widget wider than its section
	fixed := WidgetV2{ID: "w1", Type: "text", W: 2, H: 1, X: ptrInt(5), Y: ptrInt(0)}
	wantCode(t, Validate(half(6, fixed), 12, cat, noRefs{}), CodeOutOfGrid) // past the section's right edge

	// Auto-placement wraps at the section's width, not the dashboard's.
	p := Place(half(4, tile("w1", 2, 1), tile("w2", 2, 1), tile("w3", 2, 1)), 12)
	got := [][2]int{}
	for _, w := range p.Tabs[0].Sections[0].Widgets {
		got = append(got, [2]int{*w.X, *w.Y})
	}
	if !reflect.DeepEqual(got, [][2]int{{0, 0}, {2, 0}, {0, 1}}) {
		t.Fatalf("placed %v", got)
	}
	// Read for fewer columns (inherited by the phone): the width is limited to the columns.
	if c := (SectionV2{W: 6}).Cols(4); c != 4 {
		t.Fatalf("Cols(4) of a 6 wide section = %d", c)
	}
	p = Place(half(6, tile("w1", 2, 1), tile("w2", 2, 1), tile("w3", 2, 1)), 4)
	if w := p.Tabs[0].Sections[0].Widgets[2]; *w.X != 0 || *w.Y != 1 {
		t.Fatalf("on 4 columns w3 at %d,%d", *w.X, *w.Y)
	}
}

func TestSectionWidthJSON(t *testing.T) {
	l := singleTab(false, []SectionV2{{ID: "a", W: 6, Widgets: []WidgetV2{}}, {ID: "b", Widgets: []WidgetV2{}}})
	raw, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"w":6`) || strings.Count(string(raw), `"w":`) != 1 {
		t.Fatalf("full width must be left out: %s", raw)
	}
	back, err := ParseLayout(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	if back.Tabs[0].Sections[0].W != 6 || back.Tabs[0].Sections[1].W != 0 {
		t.Fatalf("round trip: %+v", back.Tabs[0].Sections)
	}
}

func v3(tabs ...TabV3) LayoutV2 { return LayoutV2{Version: LayoutVersion, Tabs: tabs} }

// TestConvertLayoutV2ToV3: a version 2 layout becomes one tab main with
// the same sections and an empty subheader; version 3 passes through.
func TestConvertLayoutV2ToV3(t *testing.T) {
	raw := `{"version":2,"fit":true,"sections":[{"id":"s1","title":"A","area_id":"","collapsible":false,"w":6,"widgets":[{"id":"w1","type":"text","w":2,"h":1,"x":0,"y":0}]}]}`
	l, err := ConvertLayout([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if l.Version != 3 || !l.Fit || len(l.Tabs) != 1 || l.Tabs[0].ID != "main" || l.Tabs[0].Subheader == nil || len(l.Tabs[0].Subheader) != 0 {
		t.Fatalf("%+v", l)
	}
	s := l.Tabs[0].Sections
	if len(s) != 1 || s[0].ID != "s1" || s[0].Title != "A" || s[0].W != 6 || len(s[0].Widgets) != 1 || s[0].Widgets[0].ID != "w1" || *s[0].Widgets[0].X != 0 {
		t.Fatalf("sections %+v", s)
	}
	again, err := ConvertLayout(mustJSON(t, l))
	if err != nil || !reflect.DeepEqual(again, l) {
		t.Fatalf("v3 passthrough: %v %+v", err, again)
	}
	// Missing lists read as empty ones.
	empty, err := ConvertLayout([]byte(`{"version":3,"tabs":[{"id":"main"}]}`))
	if err != nil || empty.Tabs[0].Subheader == nil || empty.Tabs[0].Sections == nil {
		t.Fatalf("%+v %v", empty, err)
	}
	if _, err := ConvertLayout([]byte(`{"version":4,"tabs":[]}`)); err == nil {
		t.Fatal("version 4 accepted")
	}
}

func TestValidateZones(t *testing.T) {
	cat := BuiltinCatalog()
	inSection := v3(TabV3{ID: "main", Subheader: []SubWidget{}, Sections: []SectionV2{{ID: "s1", Widgets: []WidgetV2{
		{ID: "w1", Type: "info_count", W: 1, H: 1, Config: json.RawMessage(`{"display_type":"window"}`)}}}}})
	wantCode(t, Validate(inSection, 12, cat, noRefs{}), CodeZone)
	inSub := v3(TabV3{ID: "main", Subheader: []SubWidget{{ID: "i1", Type: "tile", CapabilityID: "c1"}}})
	wantCode(t, Validate(inSub, 12, cat, noRefs{}), CodeZone)
	if CodeZone != "wrong_zone" {
		t.Fatal(CodeZone)
	}
	ok := v3(TabV3{ID: "main", Subheader: []SubWidget{
		{ID: "i1", Type: "info_value", CapabilityID: "c1"},
		{ID: "i2", Type: "info_count", AreaID: "a1", Config: json.RawMessage(`{"display_type":"window"}`)},
		{ID: "i3", Type: "info_average", Config: json.RawMessage(`{"display_type":"humidity"}`)},
		{ID: "i4", Type: "info_tasks"}, {ID: "i5", Type: "info_health"}}})
	if err := Validate(ok, 12, cat, noRefs{}); err != nil {
		t.Fatal(err)
	}
	// Bindings, references and configs of sub widgets are checked.
	unbound := v3(TabV3{ID: "main", Subheader: []SubWidget{{ID: "i1", Type: "info_value"}}})
	wantCode(t, Validate(unbound, 12, cat, noRefs{}), CodeUnknownRef)
	gone := v3(TabV3{ID: "main", Subheader: []SubWidget{{ID: "i1", Type: "info_value", CapabilityID: "gone"}}})
	wantCode(t, Validate(gone, 12, cat, setRefs{}), CodeUnknownRef)
	badCfg := v3(TabV3{ID: "main", Subheader: []SubWidget{{ID: "i1", Type: "info_average", Config: json.RawMessage(`{"display_type":"light"}`)}}})
	wantCode(t, Validate(badCfg, 12, cat, noRefs{}), CodeInvalidConfig)
	unknown := v3(TabV3{ID: "main", Subheader: []SubWidget{{ID: "i1", Type: "info_nope"}}})
	wantCode(t, Validate(unknown, 12, cat, noRefs{}), CodeUnknownType)
}

func TestCalendarWidgetZones(t *testing.T) {
	cat := BuiltinCatalog()
	// The agenda and the month stand in sections only, the chip in the subheader only.
	grid := oneSection(WidgetV2{ID: "w1", Type: "calendar_agenda", X: ptr(0), Y: ptr(0), W: 4, H: 5, Config: json.RawMessage(`{"calendar_ids":["c1"],"days":14,"max_items":20}`)},
		WidgetV2{ID: "w2", Type: "calendar_month", X: ptr(4), Y: ptr(0), W: 8, H: 6, Config: json.RawMessage(`{"calendar_ids":[]}`)})
	if err := Validate(grid, 12, cat, noRefs{}); err != nil {
		t.Fatal(err)
	}
	for _, typ := range []string{"calendar_agenda", "calendar_month"} {
		inSub := v3(TabV3{ID: "main", Subheader: []SubWidget{{ID: "i1", Type: typ}}})
		wantCode(t, Validate(inSub, 12, cat, noRefs{}), CodeZone)
	}
	chip := v3(TabV3{ID: "main", Subheader: []SubWidget{{ID: "i1", Type: "info_calendar", Config: json.RawMessage(`{"calendar_ids":["c1","c2"]}`)}}})
	if err := Validate(chip, 12, cat, noRefs{}); err != nil {
		t.Fatal(err)
	}
	inSection := oneSection(WidgetV2{ID: "w1", Type: "info_calendar", W: 1, H: 1})
	wantCode(t, Validate(inSection, 12, cat, noRefs{}), CodeZone)
	// days is 1–31; calendar_ids holds strings.
	for _, cfg := range []string{`{"days":0}`, `{"days":32}`, `{"calendar_ids":[1]}`, `{"max_items":0}`} {
		bad := oneSection(WidgetV2{ID: "w1", Type: "calendar_agenda", W: 4, H: 5, Config: json.RawMessage(cfg)})
		wantCode(t, Validate(bad, 12, cat, noRefs{}), CodeInvalidConfig)
	}
}

func TestValidateSubheaderLimit(t *testing.T) {
	subs := make([]SubWidget, MaxSubWidgets+1)
	for i := range subs {
		subs[i] = SubWidget{ID: "i" + strconv.Itoa(i), Type: "info_health"}
	}
	wantCode(t, Validate(v3(TabV3{ID: "main", Subheader: subs}), 12, BuiltinCatalog(), noRefs{}), CodeTooManyWidgets)
	if err := Validate(v3(TabV3{ID: "main", Subheader: subs[:MaxSubWidgets]}), 12, BuiltinCatalog(), noRefs{}); err != nil {
		t.Fatalf("exactly %d: %v", MaxSubWidgets, err)
	}
	if MaxSubWidgets != 12 {
		t.Fatal(MaxSubWidgets)
	}
}

func TestValidateIDsAcrossTabs(t *testing.T) {
	cat := BuiltinCatalog()
	a := TabV3{ID: "a", Sections: []SectionV2{{ID: "s1", Widgets: []WidgetV2{tile("w1", 1, 1)}}}}
	for name, b := range map[string]TabV3{
		"widget":         {ID: "b", Sections: []SectionV2{{ID: "s2", Widgets: []WidgetV2{tile("w1", 1, 1)}}}},
		"section":        {ID: "b", Sections: []SectionV2{{ID: "s1"}}},
		"sub widget":     {ID: "b", Subheader: []SubWidget{{ID: "w1", Type: "info_health"}}},
		"tab":            {ID: "a"},
		"tab id invalid": {ID: "Not ok"},
	} {
		t.Run(name, func(t *testing.T) { wantCode(t, Validate(v3(a, b), 12, cat, noRefs{}), CodeInvalidConfig) })
	}
	if err := Validate(v3(a, TabV3{ID: "b", Sections: []SectionV2{{ID: "s2", Widgets: []WidgetV2{tile("w2", 1, 1)}}}}), 12, cat, noRefs{}); err != nil {
		t.Fatal(err)
	}
}

// TestPlacePerTab: every tab's sections are placed on their own; the
// subheader is left as it is.
func TestPlacePerTab(t *testing.T) {
	sub := []SubWidget{{ID: "i1", Type: "info_health"}}
	l := v3(TabV3{ID: "a", Subheader: sub, Sections: []SectionV2{{ID: "s1", Widgets: []WidgetV2{tile("x", 2, 1), tile("y", 2, 1)}}}},
		TabV3{ID: "b", Sections: []SectionV2{{ID: "s2", Widgets: []WidgetV2{tile("z", 2, 1)}}}})
	p := Place(l, 2)
	pos := func(w WidgetV2) [2]int { return [2]int{*w.X, *w.Y} }
	if pos(p.Tabs[0].Sections[0].Widgets[1]) != [2]int{0, 1} || pos(p.Tabs[1].Sections[0].Widgets[0]) != [2]int{0, 0} ||
		!reflect.DeepEqual(p.Tabs[0].Subheader, sub) {
		t.Fatalf("%s", mustJSON(t, p))
	}
	if l.Tabs[0].Sections[0].Widgets[0].X != nil {
		t.Fatal("input changed")
	}
}

// TestDecodeLayout: a client sends version 3 or (older clients) version
// 2; everything else is refused like an invalid layout.
func TestDecodeLayout(t *testing.T) {
	l, err := DecodeLayout([]byte(`{"version":2,"fit":true,"sections":[{"id":"s1","title":"","area_id":"","collapsible":false,"widgets":[]}]}`))
	if err != nil || l.Version != 3 || !l.Fit || len(l.Tabs) != 1 || l.Tabs[0].ID != MainTab || l.Tabs[0].Sections[0].ID != "s1" {
		t.Fatalf("v2: %+v %v", l, err)
	}
	l, err = DecodeLayout([]byte(`{"version":3,"fit":false,"tabs":[{"id":"a","subheader":[{"id":"i1","type":"info_health"}],"sections":[]}]}`))
	if err != nil || l.Tabs[0].ID != "a" || l.Tabs[0].Subheader[0].Type != "info_health" {
		t.Fatalf("v3: %+v %v", l, err)
	}
	for _, bad := range []string{`{}`, `{"version":1,"sections":[]}`, `{"version":3,"tabs":[],"extra":1}`,
		`{"version":2,"sections":[{"id":"s","widgets":[{"id":"w","oops":1}]}]}`, `[1]`, ``} {
		_, err := DecodeLayout([]byte(bad))
		wantCode(t, err, CodeInvalidConfig)
	}
}
