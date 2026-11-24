package dashboards

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// sampleTemplate has a required light slot, an optional sensor slot and an
// area slot on its section.
const sampleTemplate = `{
  "format": 1,
  "id": "wohnzimmer-kompakt",
  "title": {"de": "Wohnzimmer kompakt", "en": "Living room compact"},
  "icon": "mdi:sofa",
  "slots": [
    {"id": "licht", "kind": "capability", "capability_type": "light",
     "label": {"de": "Deckenlicht", "en": "Ceiling light"}, "optional": false},
    {"id": "temp", "kind": "capability", "capability_type": "sensor",
     "label": {"de": "Temperatur", "en": "Temperature"}, "optional": true},
    {"id": "raum", "kind": "area", "label": {"de": "Raum", "en": "Room"}}
  ],
  "layout": {"version": 2, "fit": true, "sections": [
    {"id": "s1", "title": "Wohnzimmer", "slot": "raum", "widgets": [
      {"id": "w1", "type": "light", "w": 2, "h": 1, "slot": "licht"},
      {"id": "w2", "type": "value", "w": 2, "h": 1, "slot": "temp"},
      {"id": "w3", "type": "clock", "w": 2, "h": 1}
    ]}
  ]}
}`

func parseSample(t *testing.T, edit func(m map[string]any)) (MarketTemplate, error) {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(sampleTemplate), &m); err != nil {
		t.Fatal(err)
	}
	if edit != nil {
		edit(m)
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return ParseTemplate(raw, PortableWidgetType, IsCapabilityType)
}

func sampleWidget(m map[string]any, i int) map[string]any {
	sec := m["layout"].(map[string]any)["sections"].([]any)[0].(map[string]any)
	return sec["widgets"].([]any)[i].(map[string]any)
}

func mustSample(t *testing.T) MarketTemplate {
	t.Helper()
	tpl, err := parseSample(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	return tpl
}

func TestParseTemplateAcceptsSample(t *testing.T) {
	tpl := mustSample(t)
	if tpl.ID != "wohnzimmer-kompakt" || len(tpl.Slots) != 3 || tpl.Slots[2].Kind != SlotArea {
		t.Fatalf("parsed %+v", tpl)
	}
}

func TestParseTemplateRejectsRealID(t *testing.T) {
	cases := map[string]func(m map[string]any){
		"capability": func(m map[string]any) { sampleWidget(m, 2)["capability_id"] = "c1" },
		"device":     func(m map[string]any) { sampleWidget(m, 2)["device_id"] = "d1" },
		"area":       func(m map[string]any) { sampleWidget(m, 2)["area_id"] = "a1" },
		"section area": func(m map[string]any) {
			m["layout"].(map[string]any)["sections"].([]any)[0].(map[string]any)["area_id"] = "a1"
		},
	}
	for name, edit := range cases {
		if _, err := parseSample(t, edit); !errors.Is(err, ErrRealID) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestParseTemplateUnknownSlot(t *testing.T) {
	if _, err := parseSample(t, func(m map[string]any) { sampleWidget(m, 2)["slot"] = "fehlt" }); !errors.Is(err, ErrInvalidTemplate) ||
		!strings.Contains(err.Error(), "not declared") {
		t.Fatalf("undeclared slot: %v", err)
	}
	// A declared slot that nothing uses is refused, too.
	if _, err := parseSample(t, func(m map[string]any) { delete(sampleWidget(m, 1), "slot") }); !errors.Is(err, ErrInvalidTemplate) {
		t.Fatalf("unused slot: %v", err)
	}
	// A section slot must be an area.
	if _, err := parseSample(t, func(m map[string]any) {
		m["layout"].(map[string]any)["sections"].([]any)[0].(map[string]any)["slot"] = "licht"
		sampleWidget(m, 2)["slot"] = "raum"
		sampleWidget(m, 2)["type"] = "area"
	}); !errors.Is(err, ErrInvalidTemplate) {
		t.Fatalf("capability slot on section: %v", err)
	}
	others := map[string]func(m map[string]any){
		"format":   func(m map[string]any) { m["format"] = 2 },
		"id":       func(m map[string]any) { m["id"] = "A_b" },
		"title en": func(m map[string]any) { m["title"] = map[string]any{"de": "x"} },
		"kind":     func(m map[string]any) { m["slots"].([]any)[0].(map[string]any)["kind"] = "room" },
		"cap type": func(m map[string]any) { m["slots"].([]any)[0].(map[string]any)["capability_type"] = "toaster" },
		"dup slot": func(m map[string]any) {
			m["slots"].([]any)[1].(map[string]any)["id"] = "licht"
		},
		"layout version": func(m map[string]any) { m["layout"].(map[string]any)["version"] = 1 },
		"no layout":      func(m map[string]any) { delete(m, "layout") },
	}
	for name, edit := range others {
		if _, err := parseSample(t, edit); !errors.Is(err, ErrInvalidTemplate) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestParseTemplateUnknownWidget(t *testing.T) {
	if _, err := parseSample(t, func(m map[string]any) { sampleWidget(m, 2)["type"] = "toaster" }); !errors.Is(err, ErrInvalidTemplate) {
		t.Fatalf("unknown type: %v", err)
	}
	// Foreign types pass the portable check but not a stricter one.
	foreign := func(m map[string]any) { sampleWidget(m, 2)["type"] = "x-weather" }
	if _, err := parseSample(t, foreign); err != nil {
		t.Fatalf("portable foreign type: %v", err)
	}
	var m map[string]any
	_ = json.Unmarshal([]byte(sampleTemplate), &m)
	foreign(m)
	raw, _ := json.Marshal(m)
	builtinOnly := func(t string) bool { _, ok := builtin.Lookup(t); return ok }
	if _, err := ParseTemplate(raw, builtinOnly, IsCapabilityType); !errors.Is(err, ErrInvalidTemplate) {
		t.Fatalf("undeclared foreign type: %v", err)
	}
}

func TestApplyRequiredMissing(t *testing.T) {
	tpl := mustSample(t)
	if _, err := Apply(tpl, map[string]string{"raum": "a1"}); !errors.Is(err, ErrSlotMissing) {
		t.Fatalf("missing light: %v", err)
	}
	if _, err := Apply(tpl, map[string]string{"licht": "c1", "raum": "a1", "extra": "x"}); !errors.Is(err, ErrSlotUnknown) {
		t.Fatalf("unknown slot key: %v", err)
	}
	l, err := Apply(tpl, map[string]string{"licht": "c1", "temp": "c2", "raum": "a1"})
	if err != nil {
		t.Fatal(err)
	}
	s := l.Tabs[0].Sections[0]
	if s.AreaID != "a1" || len(s.Widgets) != 3 || s.Widgets[0].CapabilityID != "c1" || s.Widgets[1].CapabilityID != "c2" ||
		s.Widgets[2].CapabilityID != "" {
		t.Fatalf("applied %+v", l)
	}
	if err := Validate(l, Columns(FFDesktop), BuiltinCatalog(), noRefs{}); err != nil {
		t.Fatalf("applied layout invalid: %v", err)
	}
}

func TestApplyOptionalDropped(t *testing.T) {
	l, err := Apply(mustSample(t), map[string]string{"licht": "c1", "raum": "a1", "temp": ""})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, w := range l.Tabs[0].Sections[0].Widgets {
		ids = append(ids, w.ID)
	}
	if !reflect.DeepEqual(ids, []string{"w1", "w3"}) {
		t.Fatalf("widgets %v", ids)
	}
}

func newMarketFixture(t *testing.T) (*fixture, *TemplateStore) {
	t.Helper()
	f := newFixture(t)
	ts := NewTemplateStore(filepath.Join(t.TempDir(), "templates"))
	if err := ts.Put("wohnzimmer-kompakt", []byte(sampleTemplate)); err != nil {
		t.Fatal(err)
	}
	f.svc.SetMarketTemplates(ts)
	return f, ts
}

func TestApplyChecksRefs(t *testing.T) {
	f, _ := newMarketFixture(t)
	ctx := context.Background()
	refs := setRefs{caps: map[string]bool{"c1": true}, areas: map[string]bool{"a1": true}}
	n := NewDashboard{Template: "wohnzimmer-kompakt", ShowInSidebar: true}
	_, err := f.svc.CreateFromTemplate(ctx, n, map[string]string{"licht": "gone", "raum": "a1"}, refs)
	var le *LayoutError
	if !errors.As(err, &le) || le.Code != CodeUnknownRef {
		t.Fatalf("unknown capability: %v", err)
	}
	if list, _ := f.svc.List(ctx); len(list) != 0 {
		t.Fatalf("refused template created %d dashboards", len(list))
	}
	d, err := f.svc.CreateFromTemplate(ctx, n, map[string]string{"licht": "c1", "raum": "a1"}, refs)
	if err != nil {
		t.Fatal(err)
	}
	if d.Title != "Wohnzimmer kompakt" || d.Icon != "mdi:sofa" || d.Template != "" {
		t.Fatalf("dashboard %+v", d)
	}
	st, ok, err := f.svc.StoredLayout(ctx, d.ID, FFPhone) // inherited from desktop
	if err != nil || !ok || st.From != FFDesktop || st.Layout.Tabs[0].Sections[0].Widgets[0].CapabilityID != "c1" {
		t.Fatalf("stored %+v %v %v", st, ok, err)
	}
	if _, err := f.svc.CreateFromTemplate(ctx, NewDashboard{Template: "nope"}, nil, refs); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown template: %v", err)
	}
	// Made from a marketplace template, it is an own dashboard: nothing to
	// convert, and its layout stays.
	if _, err := f.svc.Convert(ctx, d.ID, nil, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("convert market dashboard: %v", err)
	}
	if st, ok, err := f.svc.StoredLayout(ctx, d.ID, FFDesktop); err != nil || !ok || st.Revision != 1 ||
		st.Layout.Tabs[0].Sections[0].Widgets[0].CapabilityID != "c1" {
		t.Fatalf("layout after convert: %+v %v %v", st, ok, err)
	}
}

// TestConvertUnknownTemplate: a standard dashboard of a template this
// version does not know (a backup of a newer one) is not converted into an
// empty layout.
func TestConvertUnknownTemplate(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	d, err := f.svc.Create(ctx, NewDashboard{Template: TemplateLighting})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`UPDATE dashboards SET template = 'from-the-future' WHERE id = ?`, d.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Convert(ctx, d.ID, nil, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("convert unknown template: %v", err)
	}
	if got, err := f.svc.Get(ctx, d.ID); err != nil || got.Template != "from-the-future" {
		t.Fatalf("dashboard changed: %+v %v", got, err)
	}
}

func TestExportRoundTrip(t *testing.T) {
	l := singleTab(true, []SectionV2{
		{ID: "a", Title: "Küche", AreaID: "area-k", Widgets: []WidgetV2{
			{ID: "w1", Type: "light", W: 2, H: 1, CapabilityID: "cap-1"},
			{ID: "w2", Type: "group", W: 2, H: 1, DeviceID: "dev-1"},
			{ID: "w3", Type: "light", W: 2, H: 1, CapabilityID: "cap-1", ReadOnly: true},
			{ID: "w4", Type: "text", W: 2, H: 1, Config: json.RawMessage(`{"text":"hi"}`)},
		}},
		{ID: "b", Title: "Flur", Widgets: []WidgetV2{
			{ID: "w5", Type: "area", W: 4, H: 3, AreaID: "area-k"},
			{ID: "w6", Type: "value", W: 2, H: 1, CapabilityID: "cap-2"},
			{ID: "w7", Type: "value", W: 2, H: 1, CapabilityID: "cap-gone"},
		}},
	})
	names := map[string]string{"area:area-k": "Küche", "capability:cap-1": "Deckenlicht", "device:dev-1": "Alle Lampen",
		"capability:cap-2": "Temperatur", "capability:cap-gone": "Alt"}
	capTypes := map[string]string{"cap-1": "light", "cap-2": "sensor"}
	tpl, err := Export(l, func(kind, id string) string { return names[kind+":"+id] }, func(id string) string { return capTypes[id] })
	if err != nil {
		t.Fatal(err)
	}
	tpl.ID, tpl.Title = "kueche", map[string]string{"de": "Küche", "en": "Küche"}
	var got []string
	for _, s := range tpl.Slots {
		got = append(got, s.ID+"="+s.Kind+"/"+s.CapabilityType+"/"+s.Label["de"])
	}
	want := []string{"s1=area//Küche", "s2=capability/light/Deckenlicht", "s3=device//Alle Lampen", "s4=capability/sensor/Temperatur"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("slots %v", got)
	}
	raw, err := json.Marshal(tpl)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"area-k", "cap-1", "dev-1", "cap-2", "cap-gone"} {
		if strings.Contains(string(raw), id) {
			t.Fatalf("export leaks %s: %s", id, raw)
		}
	}
	parsed, err := ParseTemplate(raw, PortableWidgetType, IsCapabilityType)
	if err != nil {
		t.Fatalf("export does not parse: %v\n%s", err, raw)
	}
	back, err := Apply(parsed, map[string]string{"s1": "area-k", "s2": "cap-1", "s3": "dev-1", "s4": "cap-2"})
	if err != nil {
		t.Fatal(err)
	}
	// The widget of the vanished capability is gone, the rest is unchanged.
	want2 := l
	want2.Tabs[0].Sections = append([]SectionV2(nil), l.Tabs[0].Sections...)
	want2.Tabs[0].Sections[0].Widgets = append([]WidgetV2(nil), l.Tabs[0].Sections[0].Widgets...)
	want2.Tabs[0].Sections[0].Widgets[2].ReadOnly = false
	want2.Tabs[0].Sections[1].Widgets = l.Tabs[0].Sections[1].Widgets[:2]
	if !reflect.DeepEqual(refsOf(back), refsOf(want2)) {
		t.Fatalf("round trip\n got %v\nwant %v", refsOf(back), refsOf(want2))
	}
	if string(back.Tabs[0].Sections[0].Widgets[3].Config) != `{"text":"hi"}` {
		t.Fatalf("config lost: %s", back.Tabs[0].Sections[0].Widgets[3].Config)
	}
	// A widget with two references cannot become one slot.
	l.Tabs[0].Sections[0].Widgets[1].CapabilityID = "cap-1"
	if _, err := Export(l, func(kind, id string) string { return names[kind+":"+id] }, func(id string) string { return capTypes[id] }); err == nil {
		t.Fatal("two references exported")
	}
}

// refsOf lists section/widget ids with their references.
func refsOf(l LayoutV2) []string {
	var out []string
	for _, s := range l.Tabs[0].Sections {
		out = append(out, s.ID+":"+s.AreaID)
		for _, w := range s.Widgets {
			out = append(out, s.ID+"/"+w.ID+":"+w.Type+":"+w.CapabilityID+":"+w.DeviceID+":"+w.AreaID)
		}
	}
	return out
}

func TestTemplateStore(t *testing.T) {
	_, ts := newMarketFixture(t)
	if !ts.Has("wohnzimmer-kompakt") || ts.Has("other") || ts.Has("../x") {
		t.Fatal("Has")
	}
	if !ts.Taken(TemplateLighting) || ts.Taken("wohnzimmer-kompakt") {
		t.Fatal("Taken")
	}
	if err := ts.Put("anders", []byte(sampleTemplate)); !errors.Is(err, ErrInvalidTemplate) {
		t.Fatalf("id mismatch: %v", err)
	}
	if err := ts.Put("../evil", []byte(sampleTemplate)); err == nil {
		t.Fatal("path id accepted")
	}
	second := strings.Replace(strings.Replace(sampleTemplate, `"wohnzimmer-kompakt"`, `"arbeitszimmer"`, 1),
		`"Wohnzimmer kompakt"`, `"Arbeitszimmer"`, 1)
	if err := ts.Put("arbeitszimmer", []byte(second)); err != nil {
		t.Fatal(err)
	}
	// A broken file is skipped.
	if err := os.WriteFile(filepath.Join(ts.Dir, "kaputt.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, tpl := range ts.List() {
		ids = append(ids, tpl.ID)
	}
	if !reflect.DeepEqual(ids, []string{"arbeitszimmer", "wohnzimmer-kompakt"}) {
		t.Fatalf("list %v", ids)
	}
	if err := ts.Remove("arbeitszimmer"); err != nil || ts.Has("arbeitszimmer") {
		t.Fatalf("remove: %v", err)
	}
	if err := ts.Remove("arbeitszimmer"); err != nil {
		t.Fatalf("remove twice: %v", err)
	}
	if _, err := ts.Get("arbeitszimmer"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get removed: %v", err)
	}
}

func TestTemplateIDFromSlug(t *testing.T) {
	for slug, want := range map[string]string{"wohnzimmer": "wohnzimmer", "2-og": "d-2-og", "a": "dashboard",
		strings.Repeat("ab-", 20): "ab-ab-ab-ab-ab-ab-ab-ab-ab-ab-ab"} {
		if got := templateIDFromSlug(slug); got != want {
			t.Errorf("%q: got %q want %q", slug, got, want)
		}
	}
}

// TestTemplateSectionWidth: a template keeps section widths through export,
// parse and apply; a width beyond the dashboard is refused.
func TestTemplateSectionWidth(t *testing.T) {
	l := singleTab(false, []SectionV2{
		{ID: "a", W: 6, Widgets: []WidgetV2{{ID: "w1", Type: "text", W: 2, H: 1}}},
		{ID: "b", W: 6, Widgets: []WidgetV2{}},
		{ID: "c", Widgets: []WidgetV2{}},
	})
	tpl, err := Export(l, func(string, string) string { return "" }, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	tpl.ID, tpl.Title = "halb", map[string]string{"de": "Halb", "en": "Half"}
	raw, err := json.Marshal(tpl)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseTemplate(raw, PortableWidgetType, IsCapabilityType)
	if err != nil {
		t.Fatalf("%v\n%s", err, raw)
	}
	back, err := Apply(parsed, nil)
	if err != nil {
		t.Fatal(err)
	}
	if back.Tabs[0].Sections[0].W != 6 || back.Tabs[0].Sections[1].W != 6 || back.Tabs[0].Sections[2].W != 0 {
		t.Fatalf("widths after round trip: %d %d %d", back.Tabs[0].Sections[0].W, back.Tabs[0].Sections[1].W, back.Tabs[0].Sections[2].W)
	}
	_, err = parseSample(t, func(m map[string]any) {
		m["layout"].(map[string]any)["sections"].([]any)[0].(map[string]any)["w"] = 13
	})
	if !errors.Is(err, ErrInvalidTemplate) {
		t.Fatalf("13 wide section: %v", err)
	}
}
