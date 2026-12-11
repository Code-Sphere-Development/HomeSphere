package api

import "testing"

func TestFillGapsPatchAndDisplay(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	anna, _ := e.signedIn("anna", false)
	id, slug := newDash(t, admin, "Haus", nil)
	adminPath := "/api/v1/admin/dashboards/" + id

	// Default: on, in the display answer and in the admin list.
	g := admin.do("GET", dashPath+"/"+slug, nil)
	if v := g.body["dashboard"].(map[string]any)["fill_gaps"]; v != true {
		t.Fatalf("default in display answer: %v", v)
	}

	r := admin.do("PATCH", adminPath, map[string]any{"fill_gaps": false})
	if r.status != 200 || r.body["fill_gaps"] != false {
		t.Fatalf("patch false: %d %s", r.status, r.raw)
	}
	g = admin.do("GET", dashPath+"/"+slug, nil)
	if v := g.body["dashboard"].(map[string]any)["fill_gaps"]; v != false {
		t.Fatalf("display answer after patch: %v", v)
	}
	list := admin.do("GET", "/api/v1/admin/dashboards", nil)
	found := false
	for _, it := range list.body["dashboards"].([]any) {
		m := it.(map[string]any)
		if m["id"] == id {
			found = true
			if m["fill_gaps"] != false {
				t.Fatalf("admin list: %v", m["fill_gaps"])
			}
		}
	}
	if !found {
		t.Fatal("dashboard missing in admin list")
	}

	// A patch without the field keeps it.
	r = admin.do("PATCH", adminPath, map[string]any{"title": "Haus 2"})
	if r.status != 200 || r.body["fill_gaps"] != false {
		t.Fatalf("unrelated patch: %d %s", r.status, r.raw)
	}
	r = admin.do("PATCH", adminPath, map[string]any{"fill_gaps": true})
	if r.status != 200 || r.body["fill_gaps"] != true {
		t.Fatalf("patch true: %d %s", r.status, r.raw)
	}

	// Rights as for the background: administrators only.
	if r := anna.do("PATCH", adminPath, map[string]any{"fill_gaps": false}); r.status != 403 {
		t.Fatalf("non-admin: %d", r.status)
	}
}
