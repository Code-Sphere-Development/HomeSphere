package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"smarthome/internal/dashboards"
	"smarthome/internal/devices"
	"smarthome/internal/policy"
)

const dashPath = "/api/v1/dashboards"

// newDash creates a dashboard as an admin and returns its ID and slug.
func newDash(t *testing.T, admin *browser, title string, extra map[string]any) (string, string) {
	t.Helper()
	body := map[string]any{"title": title, "icon": "mdi:home"}
	for k, v := range extra {
		body[k] = v
	}
	r := admin.do("POST", "/api/v1/admin/dashboards", body)
	if r.status != 201 {
		t.Fatalf("create %q: %d %s", title, r.status, r.raw)
	}
	return r.body["id"].(string), r.body["slug"].(string)
}

func allow(t *testing.T, admin *browser, dashID string, userIDs ...string) {
	t.Helper()
	var list []map[string]any
	for _, u := range userIDs {
		list = append(list, map[string]any{"user_id": u, "allowed": true})
	}
	if r := admin.do("PUT", "/api/v1/admin/dashboards/"+dashID+"/access", list); r.status != 200 {
		t.Fatalf("access: %d %s", r.status, r.raw)
	}
}

func TestDashboardNotOpenableIs404(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	anna, annaID := e.signedIn("anna", false)
	id, slug := newDash(t, admin, "Wohnzimmer", nil)

	missing := anna.do("GET", dashPath+"/gibt-es-nicht", nil)
	hidden := anna.do("GET", dashPath+"/"+slug, nil)
	if missing.status != 404 || hidden.status != 404 || hidden.errCode() != "not_found" ||
		string(missing.raw) != string(hidden.raw) {
		t.Fatalf("no existence leak: %d %s vs %d %s", missing.status, missing.raw, hidden.status, hidden.raw)
	}
	if r := anna.do("GET", dashPath, nil); len(listOf(r, "dashboards")) != 0 {
		t.Fatalf("list leaks: %s", r.raw)
	}

	allow(t, admin, id, annaID)
	r := anna.do("GET", dashPath+"/"+slug+"?form_factor=phone", nil)
	if r.status != 200 || r.body["dashboard"].(map[string]any)["slug"] != slug {
		t.Fatalf("after access: %d %s", r.status, r.raw)
	}
	if r := anna.do("GET", dashPath+"/"+slug+"?form_factor=watch", nil); r.status != 400 || r.errCode() != "invalid_input" {
		t.Fatalf("unknown form factor: %d %s", r.status, r.raw)
	}
	if r := anna.do("GET", dashPath, nil); len(listOf(r, "dashboards")) != 1 {
		t.Fatalf("list: %s", r.raw)
	}
	// Access withdrawn: gone again.
	if r := admin.do("PUT", "/api/v1/admin/dashboards/"+id+"/access", []map[string]any{}); r.status != 200 {
		t.Fatal(r.raw)
	}
	if r := anna.do("GET", dashPath+"/"+slug, nil); r.status != 404 {
		t.Fatalf("after withdrawal: %d", r.status)
	}
}

func TestDashboardAdminCRUDAndAudit(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	anna, annaID := e.signedIn("anna", false)

	// Users cannot manage dashboards or see the template list.
	for _, c := range [][2]string{{"POST", "/api/v1/admin/dashboards"}, {"GET", "/api/v1/admin/dashboards"},
		{"GET", dashPath + "/templates"}} {
		if r := anna.do(c[0], c[1], map[string]any{"title": "x"}); r.status != 403 {
			t.Errorf("%s %s as user: %d", c[0], c[1], r.status)
		}
	}
	id, slug := newDash(t, admin, "Küche", map[string]any{"nav_icon": "mdi:stove", "show_in_sidebar": false})
	if slug != "kueche" {
		t.Fatalf("slug %q", slug)
	}
	if _, s2 := newDash(t, admin, "Küche", nil); s2 != "kueche-2" {
		t.Fatalf("second slug %q", s2)
	}
	for _, bad := range []map[string]any{{"title": ""}, {"title": "x", "slug": "new"}, {"title": "x", "slug": "Bad Slug"},
		{"title": "x", "template": "nonexistent"}, {"title": "x", "bogus": 1}} {
		if r := admin.do("POST", "/api/v1/admin/dashboards", bad); r.status != 400 {
			t.Errorf("create %v: %d %s", bad, r.status, r.raw)
		}
	}
	if r := admin.do("POST", "/api/v1/admin/dashboards", map[string]any{"title": "x", "slug": "kueche"}); r.status != 409 {
		t.Errorf("slug clash: %d", r.status)
	}
	r := admin.do("PATCH", "/api/v1/admin/dashboards/"+id, map[string]any{"title": "Kochen", "slug": "kochen", "nav_icon": "", "position": 3})
	if r.status != 200 || r.body["title"] != "Kochen" || r.body["slug"] != "kochen" || r.body["nav_icon"] != nil || r.body["position"] != float64(3) {
		t.Fatalf("patch: %d %s", r.status, r.raw)
	}
	if r := admin.do("PATCH", "/api/v1/admin/dashboards/"+id, map[string]any{"slug": "admin"}); r.status != 400 {
		t.Errorf("reserved slug: %d", r.status)
	}
	if r := admin.do("PATCH", "/api/v1/admin/dashboards/nope", map[string]any{"title": "x"}); r.status != 404 {
		t.Errorf("patch unknown: %d", r.status)
	}
	allow(t, admin, id, annaID)
	if r := admin.do("PUT", "/api/v1/admin/dashboards/"+id+"/access", []map[string]any{{"user_id": "nope", "allowed": true}}); r.status != 400 {
		t.Errorf("unknown user: %d", r.status)
	}
	list := admin.do("GET", "/api/v1/admin/dashboards", nil)
	var found bool
	for _, d := range listOf(list, "dashboards") {
		if d["id"] == id {
			found = len(d["access"].([]any)) == 1
		}
	}
	if !found {
		t.Fatalf("admin list with access: %s", list.raw)
	}
	if r := admin.do("DELETE", "/api/v1/admin/dashboards/"+id, nil); r.status != 204 {
		t.Fatalf("delete: %d", r.status)
	}
	if r := admin.do("DELETE", "/api/v1/admin/dashboards/"+id, nil); r.status != 404 {
		t.Fatalf("delete twice: %d", r.status)
	}
	for _, a := range []string{"dashboard.create", "dashboard.update", "dashboard.access", "dashboard.delete"} {
		if !e.hasAudit(a, "") {
			t.Errorf("audit %s missing", a)
		}
	}
}

func TestDashboardTemplatesEndpointOffersDeleted(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	if err := dashboards.New(e.db).EnsureDefaults(context.Background()); err != nil {
		t.Fatal(err)
	}
	r := admin.do("GET", dashPath+"/templates", nil)
	tpls := listOf(r, "templates")
	if r.status != 200 || len(tpls) != 10 || tpls[0]["id"] != "lighting" || tpls[0]["exists"] != true || tpls[1]["available"] != true {
		t.Fatalf("%d %s", r.status, r.raw)
	}
	var id string
	for _, d := range listOf(admin.do("GET", "/api/v1/admin/dashboards", nil), "dashboards") {
		if d["template"] == "lighting" {
			id = d["id"].(string)
		}
	}
	admin.do("DELETE", "/api/v1/admin/dashboards/"+id, nil)
	tpls = listOf(admin.do("GET", dashPath+"/templates", nil), "templates")
	if len(tpls) != 10 || tpls[0]["exists"] != false {
		t.Fatalf("deleted template must stay offered: %v", tpls[0])
	}
	r = admin.do("POST", "/api/v1/admin/dashboards", map[string]any{"template": "lighting"})
	if r.status != 201 || r.body["title"] != "Beleuchtung" || r.body["template"] != "lighting" {
		t.Fatalf("from template: %d %s", r.status, r.raw)
	}
}

// mainSections returns the sections of the first tab of a layout read
// back.
func mainSections(layout any) []any {
	tabs := layout.(map[string]any)["tabs"].([]any)
	return tabs[0].(map[string]any)["sections"].([]any)
}

func layoutWidgetIDs(r result) []string {
	var out []string
	lay := r.body["layout"].(map[string]any)
	for _, s := range mainSections(lay) {
		for _, w := range s.(map[string]any)["widgets"].([]any) {
			out = append(out, w.(map[string]any)["capability_id"].(string))
		}
	}
	return out
}

func TestTemplateDashboardShowsOnlyWhatUserMaySee(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	anna, annaID := e.signedIn("anna", false)
	_, ccaps := e.simDevice("Lampe", capOf("lamp.l", "light", devices.CapLight))
	_, hcaps := e.simDevice("Geheim", capOf("secret.l", "light", devices.CapLight))
	_, pcaps := e.simDevice("Stecker", capOf("plug.s", "switch", devices.CapSwitch))
	if err := e.devices.UpdateCapability(context.Background(), pcaps["plug.s"], devices.CapabilityPatch{DisplayOverride: ptrTo("light")}); err != nil {
		t.Fatal(err)
	}
	e.grant(policy.Grant{UserID: annaID, Target: policy.TargetCapability, TargetID: ccaps["lamp.l"], Level: policy.LevelControl})
	e.grant(policy.Grant{UserID: annaID, Target: policy.TargetCapability, TargetID: pcaps["plug.s"], Level: policy.LevelView})
	_ = hcaps
	id, slug := newDash(t, admin, "Licht", map[string]any{"template": "lighting"})
	allow(t, admin, id, annaID)

	r := anna.do("GET", dashPath+"/"+slug, nil)
	got := layoutWidgetIDs(r)
	if r.status != 200 || len(got) != 2 {
		t.Fatalf("anna: %d %s", r.status, r.raw)
	}
	ro := map[string]bool{}
	for _, s := range mainSections(r.body["layout"]) {
		for _, w := range s.(map[string]any)["widgets"].([]any) {
			wm := w.(map[string]any)
			ro[wm["capability_id"].(string)], _ = wm["read_only"].(bool) // absent: false
		}
	}
	if ro[ccaps["lamp.l"]] || !ro[pcaps["plug.s"]] {
		t.Errorf("read-only flags %v", ro)
	}
	if rr := admin.do("GET", dashPath+"/"+slug, nil); len(layoutWidgetIDs(rr)) != 3 {
		t.Errorf("admin sees all three: %s", rr.raw)
	}
	// The layout is version 3 with placed tiles; a token reads within its scope.
	rr := anna.do("GET", dashPath+"/"+slug+"?form_factor=phone", nil)
	lay := rr.body["layout"].(map[string]any)
	w0 := mainSections(lay)[0].(map[string]any)["widgets"].([]any)[0].(map[string]any)
	if lay["version"] != float64(3) || w0["type"] != "light" || w0["w"] != float64(2) || w0["x"] != float64(0) ||
		rr.body["revision"] != float64(0) || rr.body["inherited_from"] != nil {
		t.Errorf("phone layout: %s", rr.raw)
	}
	token, _, err := e.ids.CreateToken(context.Background(), annaID, "ro", json.RawMessage(`{}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	api := e.browser()
	if rr := api.do("GET", dashPath+"/"+slug, nil, "Authorization", "Bearer "+token); rr.status != 200 || len(layoutWidgetIDs(rr)) != 2 {
		t.Errorf("token read: %d %s", rr.status, rr.raw)
	}
}

func ptrTo[T any](v T) *T { return &v }

func TestNavigationAndStartEndpoints(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	anna, annaID := e.signedIn("anna", false)
	bob, _ := e.signedIn("bob", false)
	a, _ := newDash(t, admin, "Alpha", nil)
	b, _ := newDash(t, admin, "Beta", map[string]any{"nav_icon": "mdi:beta"})
	closed, _ := newDash(t, admin, "Zu", nil)
	allow(t, admin, a, annaID)
	allow(t, admin, b, annaID)

	clients := listOf(anna.do("GET", "/api/v1/me/clients", nil), "clients")
	clientID := clients[0]["id"].(string)
	bobClient := listOf(bob.do("GET", "/api/v1/me/clients", nil), "clients")[0]["id"].(string)

	r := anna.do("GET", "/api/v1/me/navigation?client_id="+clientID, nil)
	items := listOf(r, "items")
	if r.status != 200 || len(items) != 2 || items[0]["title"] != "Alpha" || items[0]["nav_icon"] != "mdi:home" ||
		items[1]["nav_icon"] != "mdi:beta" || r.body["start_dashboard_id"] != a {
		t.Fatalf("default navigation: %d %s", r.status, r.raw)
	}
	// The user's own order and a start dashboard; then the client's own values win.
	if r := anna.do("PUT", "/api/v1/me/navigation", map[string]any{"client_id": nil, "items": []map[string]any{
		{"dashboard_id": b, "position": -1}}}); r.status != 200 || listOf(r, "items")[0]["dashboard_id"] != b {
		t.Fatalf("put user nav: %d %s", r.status, r.raw)
	}
	if r := anna.do("PUT", "/api/v1/me/start", map[string]any{"client_id": nil, "dashboard_id": b}); r.status != 200 || r.body["start_dashboard_id"] != b {
		t.Fatalf("put start: %d %s", r.status, r.raw)
	}
	r = anna.do("PUT", "/api/v1/me/navigation", map[string]any{"client_id": clientID, "items": []map[string]any{
		{"dashboard_id": a, "position": -9, "visible": false}}})
	if r.status != 200 || listOf(r, "items")[0]["dashboard_id"] != a || listOf(r, "items")[0]["visible"] != false || r.body["start_dashboard_id"] != b {
		t.Fatalf("put client nav: %d %s", r.status, r.raw)
	}
	if r := anna.do("PUT", "/api/v1/me/start", map[string]any{"client_id": clientID, "dashboard_id": a}); r.body["start_dashboard_id"] != a {
		t.Fatalf("client start: %s", r.raw)
	}
	if r := anna.do("PUT", "/api/v1/me/start", map[string]any{"client_id": clientID, "dashboard_id": nil}); r.body["start_dashboard_id"] != b {
		t.Fatalf("clear client start falls back to user: %s", r.raw)
	}
	// Foreign or unopenable ids are refused.
	if r := anna.do("PUT", "/api/v1/me/start", map[string]any{"dashboard_id": closed}); r.status != 400 {
		t.Errorf("unopenable start: %d", r.status)
	}
	if r := anna.do("PUT", "/api/v1/me/navigation", map[string]any{"items": []map[string]any{{"dashboard_id": closed}}}); r.status != 400 {
		t.Errorf("unopenable nav: %d", r.status)
	}
	if r := anna.do("GET", "/api/v1/me/navigation?client_id="+bobClient, nil); r.status != 404 {
		t.Errorf("foreign client read: %d", r.status)
	}
	if r := anna.do("PUT", "/api/v1/me/start", map[string]any{"client_id": bobClient, "dashboard_id": a}); r.status != 404 {
		t.Errorf("foreign client write: %d", r.status)
	}
	// Tokens never write (or read) personal settings.
	token, _, _ := e.ids.CreateToken(context.Background(), annaID, "t", json.RawMessage(`{}`), nil)
	api := e.browser()
	for _, c := range [][2]string{{"PUT", "/api/v1/me/start"}, {"PUT", "/api/v1/me/navigation"}, {"GET", "/api/v1/me/navigation"}} {
		if r := api.do(c[0], c[1], map[string]any{"dashboard_id": a}, "Authorization", "Bearer "+token); r.status != http.StatusForbidden {
			t.Errorf("token %s %s: %d", c[0], c[1], r.status)
		}
	}
	// Withdrawing access to the user's start dashboard ignores it.
	allow(t, admin, a, annaID)
	r = anna.do("GET", "/api/v1/me/navigation", nil)
	if r.body["start_dashboard_id"] != b {
		t.Fatalf("user start: %s", r.raw)
	}
	allow(t, admin, a)
	allow(t, admin, b)
	r = anna.do("GET", "/api/v1/me/navigation", nil)
	if len(listOf(r, "items")) != 0 || r.body["start_dashboard_id"] != nil {
		t.Fatalf("no access: %s", r.raw)
	}
}

func TestCopyClientSettingsCopiesNavigationAndRevokeDeletesIt(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	anna, annaID := e.signedIn("anna", false)
	a, _ := newDash(t, admin, "Alpha", nil)
	b, _ := newDash(t, admin, "Beta", nil)
	allow(t, admin, a, annaID)
	allow(t, admin, b, annaID)
	src := listOf(anna.do("GET", "/api/v1/me/clients", nil), "clients")[0]["id"].(string)
	target, err := e.ids.CreateClient(context.Background(), annaID, "Wand-iPad", "ua")
	if err != nil {
		t.Fatal(err)
	}
	anna.do("PUT", "/api/v1/me/navigation", map[string]any{"client_id": src, "items": []map[string]any{{"dashboard_id": b, "position": -1, "visible": false}}})
	anna.do("PUT", "/api/v1/me/start", map[string]any{"client_id": src, "dashboard_id": b})
	// The target's old values are replaced.
	anna.do("PUT", "/api/v1/me/start", map[string]any{"client_id": target.ID, "dashboard_id": a})

	if r := anna.do("POST", "/api/v1/me/clients/"+src+"/copy-settings-to/"+target.ID, nil); r.status != 204 {
		t.Fatalf("copy: %d %s", r.status, r.raw)
	}
	r := anna.do("GET", "/api/v1/me/navigation?client_id="+target.ID, nil)
	items := listOf(r, "items")
	if items[0]["dashboard_id"] != b || items[0]["visible"] != false || r.body["start_dashboard_id"] != b {
		t.Fatalf("copied: %s", r.raw)
	}
	// Revoking a client drops its settings.
	if r := anna.do("DELETE", "/api/v1/me/clients/"+target.ID, nil); r.status != 204 {
		t.Fatalf("revoke: %d", r.status)
	}
	for _, tbl := range []string{"nav_prefs", "start_prefs"} {
		var n int
		if err := e.db.QueryRow(`SELECT COUNT(*) FROM `+tbl+` WHERE client_id = ?`, target.ID).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s of revoked client: %d (%v)", tbl, n, err)
		}
		if err := e.db.QueryRow(`SELECT COUNT(*) FROM `+tbl+` WHERE client_id = ?`, src).Scan(&n); err != nil || n != 1 {
			t.Errorf("%s of source client must stay: %d (%v)", tbl, n, err)
		}
	}
}

func TestDashboardEndpointsRequireLogin(t *testing.T) {
	e := newEnv(t)
	anon := e.browser()
	for _, p := range []string{dashPath, dashPath + "/x", dashPath + "/templates", "/api/v1/me/navigation", "/api/v1/admin/dashboards"} {
		if r := anon.do("GET", p, nil); r.status != 401 {
			t.Errorf("%s: %d", p, r.status)
		}
	}
}

// TestNavigationResetPerScope: PUT with no items clears the navigation of
// that scope (client or user) and PUT /me/start with null its start
// dashboard, so the values inherit again; the other scope is untouched.
func TestNavigationResetPerScope(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	anna, annaID := e.signedIn("anna", false)
	a, _ := newDash(t, admin, "Alpha", nil)
	b, _ := newDash(t, admin, "Beta", nil)
	allow(t, admin, a, annaID)
	allow(t, admin, b, annaID)
	clientID := listOf(anna.do("GET", "/api/v1/me/clients", nil), "clients")[0]["id"].(string)
	first := func(r result) string { return listOf(r, "items")[0]["dashboard_id"].(string) }

	anna.do("PUT", "/api/v1/me/navigation", map[string]any{"client_id": nil, "items": []map[string]any{{"dashboard_id": b, "position": -1}}})
	anna.do("PUT", "/api/v1/me/start", map[string]any{"client_id": nil, "dashboard_id": b})
	anna.do("PUT", "/api/v1/me/navigation", map[string]any{"client_id": clientID, "items": []map[string]any{
		{"dashboard_id": a, "position": -9, "visible": false}}})
	anna.do("PUT", "/api/v1/me/start", map[string]any{"client_id": clientID, "dashboard_id": a})

	// Reset the client: the user's values apply again.
	r := anna.do("PUT", "/api/v1/me/navigation", map[string]any{"client_id": clientID, "items": []map[string]any{}})
	if r.status != 200 || first(r) != b || listOf(r, "items")[1]["visible"] != true {
		t.Fatalf("client reset nav: %d %s", r.status, r.raw)
	}
	if r := anna.do("PUT", "/api/v1/me/start", map[string]any{"client_id": clientID, "dashboard_id": nil}); r.body["start_dashboard_id"] != b {
		t.Fatalf("client reset start: %s", r.raw)
	}
	// Reset the user: the dashboards' defaults apply.
	r = anna.do("PUT", "/api/v1/me/navigation", map[string]any{"client_id": nil, "items": []map[string]any{}})
	if r.status != 200 || first(r) != a {
		t.Fatalf("user reset nav: %d %s", r.status, r.raw)
	}
	if r := anna.do("PUT", "/api/v1/me/start", map[string]any{"client_id": nil, "dashboard_id": nil}); r.body["start_dashboard_id"] != a {
		t.Fatalf("user reset start: %s", r.raw)
	}
	if r := anna.do("GET", "/api/v1/me/navigation?client_id="+clientID, nil); first(r) != a || r.body["start_dashboard_id"] != a {
		t.Fatalf("after both resets: %s", r.raw)
	}
}
