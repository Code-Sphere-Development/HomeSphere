package api

import (
	"fmt"
	"strings"
	"testing"
)

func tabsPath(id string) string { return "/api/v1/admin/dashboards/" + id + "/tabs" }

func tabIDsOf(body map[string]any) string {
	var out []string
	for _, t := range body["tabs"].([]any) {
		out = append(out, t.(map[string]any)["id"].(string))
	}
	return strings.Join(out, ",")
}

func TestPutTabsAndGet(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	id, slug := newDash(t, admin, "Eigenes", nil)

	g := admin.do("GET", dashPath+"/"+slug+"?form_factor=desktop", nil)
	if g.status != 200 || tabIDsOf(g.body) != "main" {
		t.Fatalf("implicit: %d %s", g.status, g.raw)
	}
	body := map[string]any{"tabs": []any{
		map[string]any{"id": "main", "title": "Übersicht", "icon": ""},
		map[string]any{"id": "og", "title": "Obergeschoss", "icon": "mdi:stairs"}}}
	if r := admin.do("PUT", tabsPath(id), body); r.status != 200 || tabIDsOf(r.body) != "main,og" {
		t.Fatalf("put: %d %s", r.status, r.raw)
	}
	// The change is audited with the new tab ids.
	found := false
	for _, a := range e.auditEntries() {
		if a.Action == "dashboard.tabs.put" && a.TargetID == id && strings.Contains(fmt.Sprint(a.Details), "og") {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("audit dashboard.tabs.put missing")
	}
	g = admin.do("GET", dashPath+"/"+slug+"?form_factor=desktop", nil)
	lay := g.body["layout"].(map[string]any)
	if tabIDsOf(g.body) != "main,og" || len(lay["tabs"].([]any)) != 2 {
		t.Fatalf("get: %s", g.raw)
	}

	// Pruning bumps the revision: the old one conflicts.
	put := func(rev int, layout map[string]any) result {
		return admin.do("PUT", layoutPath(id, "desktop"), map[string]any{"revision": rev, "layout": layout})
	}
	v3 := map[string]any{"version": 3, "fit": false, "tabs": []any{
		map[string]any{"id": "main", "subheader": []any{}, "sections": []any{}},
		map[string]any{"id": "og", "subheader": []any{}, "sections": []any{}}}}
	if r := put(0, v3); r.status != 200 || r.body["revision"] != float64(1) {
		t.Fatalf("layout: %d %s", r.status, r.raw)
	}
	body["tabs"] = body["tabs"].([]any)[:1]
	if r := admin.do("PUT", tabsPath(id), body); r.status != 200 {
		t.Fatalf("remove: %d %s", r.status, r.raw)
	}
	if r := put(1, v3); r.status != 409 || r.errCode() != "layout_conflict" {
		t.Fatalf("stale: %d %s", r.status, r.raw)
	}

	// Refusals.
	bad := func(tabs any) result { return admin.do("PUT", tabsPath(id), map[string]any{"tabs": tabs}) }
	if r := bad([]any{map[string]any{"id": "Ober Geschoss", "title": "x", "icon": ""}}); r.status != 400 || r.errCode() != "invalid_input" || !strings.Contains(string(r.raw), "tabs[0].id") {
		t.Fatalf("bad id: %d %s", r.status, r.raw)
	}
	many := []any{}
	for i := 0; i < 13; i++ {
		many = append(many, map[string]any{"id": "t" + string(rune('a'+i)), "title": "T", "icon": ""})
	}
	if r := bad(many); r.status != 400 {
		t.Fatalf("13 tabs: %d %s", r.status, r.raw)
	}
	if r := bad([]any{}); r.status != 200 || tabIDsOf(r.body) != "main" {
		t.Fatalf("empty: %d %s", r.status, r.raw)
	}
	// A standard dashboard has no own tabs.
	stdID, _ := newDash(t, admin, "Licht", map[string]any{"template": "lighting"})
	if r := admin.do("PUT", tabsPath(stdID), body); r.status != 400 || r.errCode() != "template_dashboard" {
		t.Fatalf("standard: %d %s", r.status, r.raw)
	}
	if r := admin.do("PUT", tabsPath("missing"), body); r.status != 404 {
		t.Fatalf("unknown: %d", r.status)
	}
	// A non-admin cannot.
	user, _ := e.signedIn("anna", false)
	if r := user.do("PUT", tabsPath(id), body); r.status != 403 {
		t.Fatalf("user: %d %s", r.status, r.raw)
	}
}
