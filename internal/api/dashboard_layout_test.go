package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"smarthome/internal/devices"
)

func layoutPath(id, ff string) string { return "/api/v1/admin/dashboards/" + id + "/layouts/" + ff }

func capLayout(id string, caps ...string) map[string]any {
	ws := []any{}
	for i, c := range caps {
		ws = append(ws, map[string]any{"id": "w" + string(rune('a'+i)), "type": "tile", "w": 2, "h": 1, "capability_id": c})
	}
	return map[string]any{"version": 2, "fit": false,
		"sections": []any{map[string]any{"id": "s1", "title": "", "area_id": "", "collapsible": false, "widgets": ws}}}
}

func TestPutLayoutRejectsUnknownRefs(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	devID, caps := e.simDevice("Lampe", capOf("lamp.l", "light", devices.CapLight))
	id, slug := newDash(t, admin, "Eigenes", nil)

	r := admin.do("PUT", layoutPath(id, "desktop"), map[string]any{"revision": 0, "layout": capLayout(id, caps["lamp.l"])})
	if r.status != 200 || r.body["revision"] != float64(1) {
		t.Fatalf("known ref: %d %s", r.status, r.raw)
	}
	bad := capLayout(id, caps["lamp.l"], "does-not-exist")
	r = admin.do("PUT", layoutPath(id, "desktop"), map[string]any{"revision": 1, "layout": bad})
	if r.status != 400 || r.errCode() != "unknown_ref" {
		t.Fatalf("unknown capability: %d %s", r.status, r.raw)
	}
	// A device removed by a merge is unknown, too.
	other, _ := e.simDevice("Zweite", capOf("two.l", "light", devices.CapLight))
	if _, err := e.devices.MergeDevices(context.Background(), devID, other); err != nil {
		t.Fatal(err)
	}
	gone := capLayout(id, caps["lamp.l"])
	gone["sections"].([]any)[0].(map[string]any)["widgets"].([]any)[0].(map[string]any)["device_id"] = other
	r = admin.do("PUT", layoutPath(id, "desktop"), map[string]any{"revision": 1, "layout": gone})
	if r.status != 400 || r.errCode() != "unknown_ref" {
		t.Fatalf("merged device: %d %s", r.status, r.raw)
	}
	// Nothing was stored by the refused saves.
	g := admin.do("GET", dashPath+"/"+slug+"?form_factor=desktop", nil)
	if g.body["revision"] != float64(1) {
		t.Fatalf("revision after refusals: %s", g.raw)
	}
}

func TestPutLayoutValidationCodes(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	id, _ := newDash(t, admin, "Eigenes", nil)
	sec := func(ws ...any) map[string]any {
		return map[string]any{"version": 2, "sections": []any{map[string]any{"id": "s", "widgets": ws}}}
	}
	wd := func(m map[string]any) map[string]any { m["h"] = 1; return m }
	cases := map[string]map[string]any{
		"unknown_type": sec(wd(map[string]any{"id": "a", "type": "nope", "w": 1})),
		"out_of_grid":  sec(wd(map[string]any{"id": "a", "type": "text", "w": 5})),
		"overlap": sec(map[string]any{"id": "a", "type": "text", "w": 2, "h": 2, "x": 0, "y": 0},
			map[string]any{"id": "b", "type": "text", "w": 2, "h": 1, "x": 1, "y": 1}),
		"invalid_config": sec(wd(map[string]any{"id": "a", "type": "text", "w": 1, "config": 5})),
	}
	for code, l := range cases {
		r := admin.do("PUT", layoutPath(id, "phone"), map[string]any{"revision": 0, "layout": l})
		if r.status != 400 || r.errCode() != code {
			t.Errorf("%s: %d %s", code, r.status, r.raw)
		}
	}
	if r := admin.do("PUT", layoutPath(id, "watch"), map[string]any{"revision": 0, "layout": sec()}); r.status != 400 {
		t.Errorf("bad form factor: %d", r.status)
	}
	if r := admin.do("PUT", layoutPath("nope", "phone"), map[string]any{"revision": 0, "layout": sec()}); r.status != 404 {
		t.Errorf("unknown dashboard: %d", r.status)
	}
}

func TestPutLayoutConflict(t *testing.T) {
	e := newEnv(t)
	adminA, _ := e.signedIn("admin-a", true)
	adminB, _ := e.signedIn("admin-b", true)
	_, caps := e.simDevice("Lampe", capOf("lamp.l", "light", devices.CapLight))
	id, slug := newDash(t, adminA, "Eigenes", nil)

	// Both read the empty layout (revision 0) and edit.
	if g := adminB.do("GET", dashPath+"/"+slug+"?form_factor=tablet", nil); g.body["revision"] != float64(0) {
		t.Fatalf("%s", g.raw)
	}
	a := adminA.do("PUT", layoutPath(id, "tablet"), map[string]any{"revision": 0, "layout": capLayout(id, caps["lamp.l"])})
	if a.status != 200 || a.body["revision"] != float64(1) {
		t.Fatalf("first save: %d %s", a.status, a.raw)
	}
	b := adminB.do("PUT", layoutPath(id, "tablet"), map[string]any{"revision": 0, "layout": capLayout(id)})
	if b.status != 409 || b.errCode() != "layout_conflict" {
		t.Fatalf("second save must conflict: %d %s", b.status, b.raw)
	}
	g := adminB.do("GET", dashPath+"/"+slug+"?form_factor=tablet", nil)
	if g.body["revision"] != float64(1) || len(layoutWidgetIDs(g)) != 1 {
		t.Fatalf("A's layout must survive: %s", g.raw)
	}
	if r := adminB.do("PUT", layoutPath(id, "tablet"), map[string]any{"revision": 1, "layout": capLayout(id)}); r.status != 200 || r.body["revision"] != float64(2) {
		t.Fatalf("after reload: %d %s", r.status, r.raw)
	}
}

func TestDeleteLayoutInheritsAndAudits(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	_, caps := e.simDevice("Lampe", capOf("lamp.l", "light", devices.CapLight))
	id, slug := newDash(t, admin, "Eigenes", nil)
	for _, ff := range []string{"tablet", "desktop"} {
		if r := admin.do("PUT", layoutPath(id, ff), map[string]any{"revision": 0, "layout": capLayout(id, caps["lamp.l"])}); r.status != 200 {
			t.Fatalf("%s: %d %s", ff, r.status, r.raw)
		}
	}
	g := admin.do("GET", dashPath+"/"+slug+"?form_factor=tablet", nil)
	if g.body["inherited_from"] != nil || g.body["revision"] != float64(1) {
		t.Fatalf("own: %s", g.raw)
	}
	if r := admin.do("DELETE", layoutPath(id, "tablet"), nil); r.status != 204 {
		t.Fatalf("delete: %d %s", r.status, r.raw)
	}
	g = admin.do("GET", dashPath+"/"+slug+"?form_factor=tablet", nil)
	if g.body["inherited_from"] != "desktop" || g.body["revision"] != float64(0) {
		t.Fatalf("inherits: %s", g.raw)
	}
	if r := admin.do("DELETE", layoutPath("nope", "tablet"), nil); r.status != 404 {
		t.Errorf("unknown dashboard: %d", r.status)
	}
	for _, a := range []string{"dashboard.layout.put", "dashboard.layout.delete"} {
		if !e.hasAudit(a, "") {
			t.Errorf("audit %s missing", a)
		}
	}
}

func TestLayoutAdminOnly(t *testing.T) {
	e := newEnv(t)
	admin, adminID := e.signedIn("admin", true)
	anna, annaID := e.signedIn("anna", false)
	id, _ := newDash(t, admin, "Eigenes", nil)
	allow(t, admin, id, annaID)
	// An admin's API token limited to some targets is no admin (requireAdmin
	// refuses every token).
	area, err := e.devices.CreateArea(context.Background(), "Bereich")
	if err != nil {
		t.Fatal(err)
	}
	scope := json.RawMessage(`{"targets":[{"kind":"area","id":"` + area.ID + `"}]}`)
	token, _, err := e.ids.CreateToken(context.Background(), adminID, "scoped", scope, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{{"PUT", layoutPath(id, "phone")}, {"DELETE", layoutPath(id, "phone")},
		{"POST", "/api/v1/admin/dashboards/" + id + "/convert"}} {
		if r := anna.do(c[0], c[1], map[string]any{"revision": 0, "layout": capLayout(id)}); r.status != 403 {
			t.Errorf("%s %s as user: %d", c[0], c[1], r.status)
		}
		if r := e.browser().do(c[0], c[1], map[string]any{"revision": 0, "layout": capLayout(id)}, "Authorization", "Bearer "+token); r.status != 403 || !strings.Contains(string(r.raw), "administrators only") {
			t.Errorf("%s %s with a scoped admin token: %d %s", c[0], c[1], r.status, r.raw)
		}
		if r := e.browser().do(c[0], c[1], nil); r.status != 401 {
			t.Errorf("%s %s anonymous: %d", c[0], c[1], r.status)
		}
	}
}

func TestConvertTemplate(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	_, caps := e.simDevice("Lampe", capOf("lamp.l", "light", devices.CapLight))
	id, slug := newDash(t, admin, "Licht", map[string]any{"template": "lighting"})

	if r := admin.do("PUT", layoutPath(id, "phone"), map[string]any{"revision": 0, "layout": capLayout(id)}); r.status != 400 {
		t.Fatalf("template has no own layout: %d %s", r.status, r.raw)
	}
	r := admin.do("POST", "/api/v1/admin/dashboards/"+id+"/convert", nil)
	if r.status != 200 || r.body["template"] != nil || r.body["id"] != id {
		t.Fatalf("convert: %d %s", r.status, r.raw)
	}
	for _, ff := range []string{"phone", "tablet", "desktop"} {
		g := admin.do("GET", dashPath+"/"+slug+"?form_factor="+ff, nil)
		if ids := layoutWidgetIDs(g); len(ids) != 1 || ids[0] != caps["lamp.l"] || g.body["revision"] != float64(1) || g.body["inherited_from"] != nil {
			t.Fatalf("%s after convert: %s", ff, g.raw)
		}
	}
	tpls := listOf(admin.do("GET", dashPath+"/templates", nil), "templates")
	if tpls[0]["id"] != "lighting" || tpls[0]["exists"] != false {
		t.Fatalf("template offered again: %v", tpls[0])
	}
	if r := admin.do("POST", "/api/v1/admin/dashboards/"+id+"/convert", nil); r.status != 400 {
		t.Errorf("convert twice: %d", r.status)
	}
	if r := admin.do("POST", "/api/v1/admin/dashboards/nope/convert", nil); r.status != 404 {
		t.Errorf("unknown: %d", r.status)
	}
	if !e.hasAudit("dashboard.convert", "") {
		t.Error("audit dashboard.convert missing")
	}
}

// TestLayoutKeepsEmptyAreaForAdminOnly: a section of an area without any
// device keeps title and area_id for admins (they save back what they read);
// other viewers get them cleared.
func TestLayoutKeepsEmptyAreaForAdminOnly(t *testing.T) {
	e := newEnv(t)
	admin, adminID := e.signedIn("admin", true)
	anna, annaID := e.signedIn("anna", false)
	area, err := e.devices.CreateArea(context.Background(), "Leerer Raum")
	if err != nil {
		t.Fatal(err)
	}
	id, slug := newDash(t, admin, "Eigenes", nil)
	allow(t, admin, id, annaID)
	layout := map[string]any{"version": 2, "sections": []any{map[string]any{
		"id": "s1", "title": "Leerer Raum", "area_id": area.ID, "widgets": []any{
			map[string]any{"id": "t", "type": "text", "w": 2, "h": 1}}}}}
	if r := admin.do("PUT", layoutPath(id, "desktop"), map[string]any{"revision": 0, "layout": layout}); r.status != 200 {
		t.Fatalf("%d %s", r.status, r.raw)
	}
	sec := func(b *browser) map[string]any {
		r := b.do("GET", dashPath+"/"+slug+"?form_factor=desktop", nil)
		return mainSections(r.body["layout"])[0].(map[string]any)
	}
	if s := sec(admin); s["title"] != "Leerer Raum" || s["area_id"] != area.ID {
		t.Errorf("admin: %v", s)
	}
	if s := sec(anna); s["title"] != "" || s["area_id"] != "" {
		t.Errorf("user: %v", s)
	}
	// An admin's token limited to another area must not learn this area.
	other, err := e.devices.CreateArea(context.Background(), "Anderer Raum")
	if err != nil {
		t.Fatal(err)
	}
	scope := json.RawMessage(`{"targets":[{"kind":"area","id":"` + other.ID + `"}]}`)
	token, _, err := e.ids.CreateToken(context.Background(), adminID, "scoped", scope, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := e.browser().do("GET", dashPath+"/"+slug+"?form_factor=desktop", nil, "Authorization", "Bearer "+token)
	if r.status != 200 {
		t.Fatalf("scoped token: %d %s", r.status, r.raw)
	}
	if s := mainSections(r.body["layout"])[0].(map[string]any); s["title"] != "" || s["area_id"] != "" {
		t.Errorf("scoped admin token learned the area: %v", s)
	}
}

// TestPutLayoutV3: version 3 with a subheader is stored as sent, an info
// type in a section is wrong_zone, a version other than 3 or 2 refused.
func TestPutLayoutV3(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	id, slug := newDash(t, admin, "Eigenes", nil)
	layout := map[string]any{"version": 3, "fit": false, "tabs": []any{map[string]any{"id": "main",
		"subheader": []any{map[string]any{"id": "i1", "type": "info_health"}},
		"sections":  []any{map[string]any{"id": "s1", "title": "", "area_id": "", "collapsible": false, "widgets": []any{}}}}}}
	if r := admin.do("PUT", layoutPath(id, "desktop"), map[string]any{"revision": 0, "layout": layout}); r.status != 200 {
		t.Fatalf("v3: %d %s", r.status, r.raw)
	}
	g := admin.do("GET", dashPath+"/"+slug+"?form_factor=desktop", nil)
	tab := g.body["layout"].(map[string]any)["tabs"].([]any)[0].(map[string]any)
	if sub := tab["subheader"].([]any); len(sub) != 1 || sub[0].(map[string]any)["type"] != "info_health" {
		t.Fatalf("read back: %s", g.raw)
	}
	wrong := map[string]any{"version": 3, "fit": false, "tabs": []any{map[string]any{"id": "main", "subheader": []any{},
		"sections": []any{map[string]any{"id": "s1", "widgets": []any{map[string]any{"id": "w1", "type": "info_health", "w": 1, "h": 1}}}}}}}
	if r := admin.do("PUT", layoutPath(id, "desktop"), map[string]any{"revision": 1, "layout": wrong}); r.status != 400 || r.errCode() != "wrong_zone" {
		t.Fatalf("info type in a section: %d %s", r.status, r.raw)
	}
	if r := admin.do("PUT", layoutPath(id, "desktop"), map[string]any{"revision": 1, "layout": map[string]any{"version": 1, "sections": []any{}}}); r.status != 400 || r.errCode() != "invalid_config" {
		t.Fatalf("version 1: %d %s", r.status, r.raw)
	}
}
