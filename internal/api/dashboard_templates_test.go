package api

import (
	"path/filepath"
	"testing"

	"smarthome/internal/dashboards"
)

// An installed marketplace template file is never offered, applied or
// exported (Task 8): only the built-in standard dashboards are templates.
const marketTemplate = `{
  "format": 1,
  "id": "wohnzimmer-kompakt",
  "title": {"de": "Wohnzimmer kompakt", "en": "Living room compact"},
  "slots": [{"id": "raum", "kind": "area", "label": {"de": "Raum", "en": "Room"}}],
  "layout": {"version": 2, "fit": true, "sections": [{"id": "s1", "title": "Wohnzimmer", "slot": "raum", "widgets": []}]}
}`

func TestDashboardTemplatesBuiltinOnly(t *testing.T) {
	ts := dashboards.NewTemplateStore(filepath.Join(t.TempDir(), "templates"))
	if err := ts.Put("wohnzimmer-kompakt", []byte(marketTemplate)); err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, func(d *Deps) { d.Dashboards.SetMarketTemplates(ts) })
	admin, _ := e.signedIn("admin", true)
	user, _ := e.signedIn("anna", false)

	tpls := listOf(admin.do("GET", dashPath+"/templates", nil), "templates")
	if len(tpls) == 0 {
		t.Fatal("no templates")
	}
	for _, x := range tpls {
		if x["id"] == "wohnzimmer-kompakt" || x["source"] == "market" {
			t.Fatalf("market template listed: %v", tpls)
		}
	}

	create := admin.do("POST", "/api/v1/admin/dashboards", map[string]any{"template": "wohnzimmer-kompakt", "slots": map[string]any{"raum": "x"}})
	if create.status != 400 || create.errCode() != "invalid_template" {
		t.Fatalf("market template create: %d %s", create.status, create.raw)
	}
	if r := admin.do("POST", "/api/v1/admin/dashboards", map[string]any{"template": "lighting", "slots": map[string]any{"a": "b"}}); r.status != 400 {
		t.Fatalf("slots for a built-in template: %d %s", r.status, r.raw)
	}
	if r := admin.do("POST", "/api/v1/admin/dashboards", map[string]any{"template": "lighting"}); r.status != 201 {
		t.Fatalf("built-in create: %d %s", r.status, r.raw)
	}

	// The export route is gone.
	for _, c := range []*browser{admin, user} {
		if r := c.do("GET", dashPath+"/anything/template", nil); r.status != 404 {
			t.Fatalf("export route: %d", r.status)
		}
	}
}
