package api

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"smarthome/internal/dashboards"
	"smarthome/internal/devices"
)

const marketTemplate = `{
  "format": 1,
  "id": "wohnzimmer-kompakt",
  "title": {"de": "Wohnzimmer kompakt", "en": "Living room compact"},
  "icon": "mdi:sofa",
  "slots": [
    {"id": "licht", "kind": "capability", "capability_type": "light",
     "label": {"de": "Deckenlicht", "en": "Ceiling light"}},
    {"id": "temp", "kind": "capability", "capability_type": "sensor",
     "label": {"de": "Temperatur", "en": "Temperature"}, "optional": true},
    {"id": "raum", "kind": "area", "label": {"de": "Raum", "en": "Room"}}
  ],
  "layout": {"version": 2, "fit": true, "sections": [
    {"id": "s1", "title": "Wohnzimmer", "slot": "raum", "widgets": [
      {"id": "w1", "type": "light", "w": 2, "h": 1, "slot": "licht"},
      {"id": "w2", "type": "value", "w": 2, "h": 1, "slot": "temp"}
    ]}
  ]}
}`

func TestCreateDashboardFromMarketTemplate(t *testing.T) {
	ts := dashboards.NewTemplateStore(filepath.Join(t.TempDir(), "templates"))
	if err := ts.Put("wohnzimmer-kompakt", []byte(marketTemplate)); err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, func(d *Deps) { d.Dashboards.SetMarketTemplates(ts) })
	admin, _ := e.signedIn("admin", true)
	user, _ := e.signedIn("anna", false)
	_, caps := e.simDevice("Lampe", capOf("lamp.l", "light", devices.CapLight))
	area, err := e.devices.CreateArea(context.Background(), "Wohnzimmer")
	if err != nil {
		t.Fatal(err)
	}

	// The template list carries source and, for market ones, the slots.
	tpls := listOf(admin.do("GET", dashPath+"/templates", nil), "templates")
	last := tpls[len(tpls)-1]
	if tpls[0]["source"] != "builtin" || last["source"] != "market" || last["id"] != "wohnzimmer-kompakt" ||
		last["title"] != "Wohnzimmer kompakt" || len(last["slots"].([]any)) != 3 {
		t.Fatalf("templates %v", tpls)
	}

	create := func(slots map[string]any) result {
		body := map[string]any{"template": "wohnzimmer-kompakt"}
		if slots != nil {
			body["slots"] = slots
		}
		return admin.do("POST", "/api/v1/admin/dashboards", body)
	}
	if r := create(map[string]any{"raum": area.ID}); r.status != 400 || r.errCode() != "slot_missing" {
		t.Fatalf("missing slot: %d %s", r.status, r.raw)
	}
	if r := create(nil); r.status != 400 || r.errCode() != "slot_missing" {
		t.Fatalf("no slots: %d %s", r.status, r.raw)
	}
	if r := create(map[string]any{"licht": caps["lamp.l"], "raum": area.ID, "sofa": "x"}); r.status != 400 || r.errCode() != "slot_unknown" {
		t.Fatalf("unknown slot: %d %s", r.status, r.raw)
	}
	if r := create(map[string]any{"licht": "does-not-exist", "raum": area.ID}); r.status != 400 || r.errCode() != "unknown_ref" {
		t.Fatalf("unknown capability: %d %s", r.status, r.raw)
	}
	if r := admin.do("POST", "/api/v1/admin/dashboards", map[string]any{"template": "lighting", "slots": map[string]any{"a": "b"}}); r.status != 400 {
		t.Fatalf("slots for a built-in template: %d %s", r.status, r.raw)
	}
	if r := user.do("POST", "/api/v1/admin/dashboards", map[string]any{"template": "wohnzimmer-kompakt",
		"slots": map[string]any{"licht": caps["lamp.l"], "raum": area.ID}}); r.status != 403 {
		t.Fatalf("non-admin: %d", r.status)
	}

	r := create(map[string]any{"licht": caps["lamp.l"], "raum": area.ID})
	if r.status != 201 || r.body["title"] != "Wohnzimmer kompakt" || r.body["icon"] != "mdi:sofa" || r.body["template"] != nil {
		t.Fatalf("create: %d %s", r.status, r.raw)
	}
	id, slug := r.body["id"].(string), r.body["slug"].(string)
	g := admin.do("GET", dashPath+"/"+slug+"?form_factor=desktop", nil)
	sec := mainSections(g.body["layout"])[0].(map[string]any)
	ws := sec["widgets"].([]any)
	if g.status != 200 || sec["area_id"] != area.ID || len(ws) != 1 || ws[0].(map[string]any)["capability_id"] != caps["lamp.l"] {
		t.Fatalf("layout: %d %s", g.status, g.raw)
	}

	// Export: a download with slots instead of the ids.
	x := admin.do("GET", dashPath+"/"+id+"/template", nil)
	if x.status != 200 || !strings.HasPrefix(x.header.Get("Content-Type"), "application/json") ||
		x.header.Get("Content-Disposition") != `attachment; filename="`+slug+`.json"` {
		t.Fatalf("export: %d %v %s", x.status, x.header, x.raw)
	}
	if strings.Contains(string(x.raw), caps["lamp.l"]) || strings.Contains(string(x.raw), area.ID) {
		t.Fatalf("export leaks ids: %s", x.raw)
	}
	tpl, err := dashboards.ParseTemplate(x.raw, dashboards.PortableWidgetType, dashboards.IsCapabilityType)
	if err != nil {
		t.Fatalf("export does not parse: %v\n%s", err, x.raw)
	}
	slots, _ := json.Marshal(tpl.Slots)
	if tpl.ID != slug || len(tpl.Slots) != 2 || tpl.Slots[0].Kind != "area" || tpl.Slots[0].Label["de"] != "Wohnzimmer" ||
		tpl.Slots[1].CapabilityType != "light" || tpl.Slots[1].Label["de"] != "light" {
		t.Fatalf("exported %s %s", tpl.ID, slots)
	}
	if r := user.do("GET", dashPath+"/"+id+"/template", nil); r.status != 403 {
		t.Fatalf("export as non-admin: %d", r.status)
	}
	if r := admin.do("GET", dashPath+"/nope/template", nil); r.status != 404 {
		t.Fatalf("export unknown: %d", r.status)
	}
}

const marketTemplateTabs = `{
  "format": 1,
  "id": "zwei-tabs",
  "title": {"de": "Zwei Tabs", "en": "Two tabs"},
  "slots": [
    {"id": "temp", "kind": "capability", "capability_type": "sensor", "label": {"de": "Temperatur", "en": "Temperature"}},
    {"id": "licht", "kind": "capability", "capability_type": "light", "label": {"de": "Licht", "en": "Light"}}
  ],
  "tabs": [
    {"id": "klima", "title": {"de": "Klima", "en": "Climate"}},
    {"id": "licht", "title": {"de": "Licht", "en": "Lights"}}
  ],
  "layout": {"version": 3, "fit": false, "tabs": [
    {"id": "klima", "subheader": [{"id": "i1", "type": "info_value", "slot": "temp"}], "sections": []},
    {"id": "licht", "sections": [
      {"id": "s2", "title": "Licht", "widgets": [{"id": "w2", "type": "light", "w": 2, "h": 1, "slot": "licht"}]}
    ]}
  ]}
}`

func TestCreateDashboardFromMarketTemplateTabs(t *testing.T) {
	ts := dashboards.NewTemplateStore(filepath.Join(t.TempDir(), "templates"))
	if err := ts.Put("zwei-tabs", []byte(marketTemplateTabs)); err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, func(d *Deps) { d.Dashboards.SetMarketTemplates(ts) })
	admin, _ := e.signedIn("admin", true)
	_, caps := e.simDevice("Sensor", capOf("s.t", "temp", devices.CapSensor), capOf("s.l", "light", devices.CapLight))

	r := admin.do("POST", "/api/v1/admin/dashboards", map[string]any{"template": "zwei-tabs",
		"slots": map[string]any{"temp": caps["s.t"], "licht": caps["s.l"]}})
	if r.status != 201 {
		t.Fatalf("create: %d %s", r.status, r.raw)
	}
	id, slug := r.body["id"].(string), r.body["slug"].(string)
	g := admin.do("GET", dashPath+"/"+slug+"?form_factor=desktop", nil)
	tabs, _ := g.body["tabs"].([]any)
	if g.status != 200 || len(tabs) != 2 || tabs[0].(map[string]any)["title"] != "Klima" || tabs[1].(map[string]any)["id"] != "licht" {
		t.Fatalf("tabs: %d %s", g.status, g.raw)
	}
	lt := g.body["layout"].(map[string]any)["tabs"].([]any)
	if sub := lt[0].(map[string]any)["subheader"].([]any); len(sub) != 1 || sub[0].(map[string]any)["capability_id"] != caps["s.t"] {
		t.Fatalf("subheader: %s", g.raw)
	}

	x := admin.do("GET", dashPath+"/"+id+"/template", nil)
	if x.status != 200 || strings.Contains(string(x.raw), caps["s.t"]) {
		t.Fatalf("export: %d %s", x.status, x.raw)
	}
	tpl, err := dashboards.ParseTemplate(x.raw, dashboards.PortableWidgetType, dashboards.IsCapabilityType)
	if err != nil || len(tpl.Tabs) != 2 || tpl.Tabs[0].Title["de"] != "Klima" || len(tpl.Slots) != 2 {
		t.Fatalf("exported template: %v %s", err, x.raw)
	}
}
