package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/plugins"
	"smarthome/internal/policy"
)

func TestAdminRequiresAdminSession(t *testing.T) {
	e := newEnv(t)
	b, _ := e.signedIn("anna", false)
	for _, p := range []string{"/api/v1/admin/users", "/api/v1/admin/grants", "/api/v1/admin/devices",
		"/api/v1/admin/settings", "/api/v1/admin/plugins", "/api/v1/admin/audit"} {
		if r := b.do("GET", p, nil); r.status != 403 {
			t.Errorf("%s as user: %d", p, r.status)
		}
	}
}

// TestEffectiveRightsShowsWinningGrant (Spec 7.8 "what may user X do?"):
// each visible capability with its level and the grant that decided it.
func TestEffectiveRightsShowsWinningGrant(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	_, uid := e.signedIn("anna", false)
	ctx := context.Background()
	role, err := e.ids.CreateRole(ctx, "Gast", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ids.SetUserRoles(ctx, uid, []string{role.ID}); err != nil {
		t.Fatal(err)
	}
	dev, caps := e.simDevice("door", capOf("door.lock", "lock", devices.CapLock), capOf("door.light", "light", devices.CapLight),
		capOf("door.bell", "bell", devices.CapBinarySensor))
	roleGrant := e.grant(policy.Grant{RoleID: role.ID, Target: policy.TargetDevice, TargetID: dev, Level: policy.LevelControl})
	userGrant := e.grant(policy.Grant{UserID: uid, Target: policy.TargetCapability, TargetID: caps["door.light"], Level: policy.LevelView})
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetCapability, TargetID: caps["door.bell"], Level: policy.LevelNone})

	r := admin.do("GET", "/api/v1/admin/users/"+uid+"/effective", nil)
	if r.status != 200 {
		t.Fatalf("effective: %d %s", r.status, r.raw)
	}
	got := map[string]map[string]any{}
	for _, c := range listOf(r, "capabilities") {
		got[c["capability_id"].(string)] = c
	}
	if len(got) != 2 {
		t.Fatalf("want lock and light only: %s", r.raw)
	}
	lock := got[caps["door.lock"]]
	via := lock["via"].(map[string]any)
	if lock["level"] != "control" || lock["device_id"] != dev || via["grant_id"] != roleGrant.ID ||
		via["subject_kind"] != "role" || via["subject_id"] != role.ID || via["target_kind"] != "device" || via["target_id"] != dev {
		t.Fatalf("lock: %v", lock)
	}
	light := got[caps["door.light"]]
	via = light["via"].(map[string]any)
	if light["level"] != "view" || via["grant_id"] != userGrant.ID || via["subject_kind"] != "user" || via["subject_id"] != uid {
		t.Fatalf("light: %v", light)
	}
	if r := admin.do("GET", "/api/v1/admin/users/nobody/effective", nil); r.status != 404 {
		t.Fatalf("unknown user: %d", r.status)
	}
}

// TestAdminWritesAreAudited: every administrative write leaves an entry
// naming the administrator, the action and the target.
func TestAdminWritesAreAudited(t *testing.T) {
	e := newEnv(t)
	admin, adminID := e.signedIn("admin", true)
	dev, _ := e.simDevice("plug", capOf("plug.power", "power", devices.CapSwitch))
	e.plugins.addPlugin(plugins.PluginStatus{ID: "sim", Name: plugins.LocalizedText{"de": "Sim", "en": "Sim"}})

	must := func(r result, status int) result {
		t.Helper()
		if r.status != status {
			t.Fatalf("%d (want %d): %s", r.status, status, r.raw)
		}
		return r
	}
	role := must(admin.do("POST", "/api/v1/admin/roles", map[string]any{"name": "Gast"}), 201).body
	roleID := role["id"].(string)
	must(admin.do("PATCH", "/api/v1/admin/roles/"+roleID, map[string]any{"name": "Gäste"}), 200)
	user := must(admin.do("POST", "/api/v1/admin/users", map[string]any{"username": "gast", "password": "korrekt-pferd-batterie",
		"role_ids": []string{roleID}}), 201).body
	userID := user["id"].(string)
	if !slices.Equal(toStrings(user["role_ids"]), []string{roleID}) {
		t.Fatalf("roles not assigned: %v", user)
	}
	must(admin.do("PATCH", "/api/v1/admin/users/"+userID, map[string]any{"display_name": "Gast 1"}), 200)
	g := must(admin.do("POST", "/api/v1/admin/grants", map[string]any{"role_id": roleID, "target_kind": "device",
		"target_id": dev, "level": "control"}), 201).body
	must(admin.do("PATCH", "/api/v1/admin/grants/"+g["id"].(string), map[string]any{"level": "view"}), 200)
	must(admin.do("DELETE", "/api/v1/admin/grants/"+g["id"].(string), nil), 204)
	area := must(admin.do("POST", "/api/v1/admin/areas", map[string]any{"name": "Flur"}), 201).body
	must(admin.do("PATCH", "/api/v1/admin/devices/"+dev, map[string]any{"area_id": area["id"], "name": "Stecker"}), 200)
	// The admin room list counts the devices of each room.
	if r := listOf(admin.do("GET", "/api/v1/admin/areas", nil), "areas"); len(r) != 1 || r[0]["device_count"] != float64(1) {
		t.Fatalf("device_count: %v", r)
	}
	must(admin.do("PATCH", "/api/v1/admin/settings", map[string]any{"login_rate_per_minute": 20}), 200)
	must(admin.do("POST", "/api/v1/admin/plugins/sim/disable", nil), 204)
	must(admin.do("PUT", "/api/v1/admin/plugins/sim/config", map[string]any{"host": "x"}), 204)
	must(admin.do("DELETE", "/api/v1/admin/users/"+userID, nil), 204)
	must(admin.do("DELETE", "/api/v1/admin/roles/"+roleID, nil), 204)

	want := []string{"role.create", "role.update", "user.create", "user.update", "grant.create", "grant.update",
		"grant.delete", "area.create", "device.update", "settings.update", "plugin.disable", "plugin.config",
		"user.delete", "role.delete"}
	seen := map[string]bool{}
	for _, en := range e.auditEntries() {
		if en.ActorID == adminID && en.ActorKind == "user" && en.SecurityRelevant {
			seen[en.Action] = true
		}
		if en.Action == "plugin.config" && strings.Contains(string(en.Details.(json.RawMessage)), "\"x\"") {
			t.Fatalf("plugin config values in audit: %s", en.Details)
		}
	}
	for _, a := range want {
		if !seen[a] {
			t.Errorf("no audit entry %s", a)
		}
	}

	// The audit log is listed newest first with a cursor.
	r := must(admin.do("GET", "/api/v1/admin/audit?limit=2", nil), 200)
	entries := listOf(r, "entries")
	if len(entries) != 2 || entries[0]["action"] != "role.delete" || r.body["next_cursor"] == "" {
		t.Fatalf("audit page: %s", r.raw)
	}
	r = must(admin.do("GET", "/api/v1/admin/audit?limit=2&cursor="+r.body["next_cursor"].(string), nil), 200)
	if e2 := listOf(r, "entries"); len(e2) != 2 || e2[0]["id"] == entries[0]["id"] {
		t.Fatalf("audit page 2: %s", r.raw)
	}
	if r := admin.do("GET", "/api/v1/admin/audit?cursor=bogus", nil); r.status != 400 {
		t.Fatalf("bad cursor: %d", r.status)
	}
}

func toStrings(v any) []string {
	var out []string
	l, _ := v.([]any)
	for _, s := range l {
		out = append(out, s.(string))
	}
	return out
}

func TestLastAdminCannotBeRemoved(t *testing.T) {
	e := newEnv(t)
	admin, adminID := e.signedIn("admin", true)
	if r := admin.do("PATCH", "/api/v1/admin/users/"+adminID, map[string]any{"is_admin": false}); r.status != 409 || r.errCode() != CodeConflict {
		t.Fatalf("demote last admin: %d %s", r.status, r.raw)
	}
	if r := admin.do("PATCH", "/api/v1/admin/users/"+adminID, map[string]any{"disabled": true}); r.status != 409 {
		t.Fatalf("disable last admin: %d %s", r.status, r.raw)
	}
	if r := admin.do("DELETE", "/api/v1/admin/users/"+adminID, nil); r.status != 409 {
		t.Fatalf("delete last admin: %d %s", r.status, r.raw)
	}
}

func TestServiceAccounts(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	if r := admin.do("POST", "/api/v1/admin/users", map[string]any{"username": "bridge", "kind": "service",
		"password": "korrekt-pferd-batterie"}); r.status != 400 {
		t.Fatalf("service account with password: %d %s", r.status, r.raw)
	}
	if r := admin.do("POST", "/api/v1/admin/users", map[string]any{"username": "bridge", "kind": "service", "is_admin": true}); r.status != 400 {
		t.Fatalf("admin service account: %d %s", r.status, r.raw)
	}
	r := admin.do("POST", "/api/v1/admin/users", map[string]any{"username": "bridge", "kind": "service"})
	if r.status != 201 || r.body["kind"] != "service" {
		t.Fatalf("service account: %d %s", r.status, r.raw)
	}
	if r := admin.do("POST", "/api/v1/admin/users", map[string]any{"username": "person"}); r.status != 400 {
		t.Fatalf("person without password: %d %s", r.status, r.raw)
	}
	if r := admin.do("POST", "/api/v1/admin/users", map[string]any{"username": "bridge", "kind": "service"}); r.status != 409 {
		t.Fatalf("duplicate: %d %s", r.status, r.raw)
	}
	r = admin.do("GET", "/api/v1/admin/users", nil)
	users := listOf(r, "users")
	if r.status != 200 || len(users) != 2 || users[0]["username"] != "admin" || users[1]["username"] != "bridge" {
		t.Fatalf("users: %s", r.raw)
	}
}

func TestGrantValidation(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	_, uid := e.signedIn("anna", false)
	_, caps := e.simDevice("lamp", capOf("lamp.l", "light", devices.CapLight))
	g, err := e.devices.CreateGroup(context.Background(), "Alle Lampen", "", "", []string{caps["lamp.l"]})
	if err != nil {
		t.Fatal(err)
	}
	gd, err := e.devices.GetDevice(context.Background(), g.ID)
	if err != nil {
		t.Fatal(err)
	}
	bad := []map[string]any{
		{"user_id": uid, "target_kind": "device", "target_id": g.ID, "level": "control"},
		{"user_id": uid, "target_kind": "capability", "target_id": gd.Capabilities[0].ID, "level": "control"},
		{"user_id": uid, "target_kind": "device", "target_id": "missing", "level": "view"},
		{"user_id": "nobody", "target_kind": "all", "level": "view"},
		{"user_id": uid, "target_kind": "all", "level": "root"},
		{"user_id": uid, "role_id": "x", "target_kind": "all", "level": "view"},
		{"user_id": uid, "target_kind": "all", "level": "view", "valid_from": "2026-12-01T00:00:00Z", "valid_until": "2026-11-01T00:00:00Z"},
	}
	for _, body := range bad {
		if r := admin.do("POST", "/api/v1/admin/grants", body); r.status != 400 || r.errCode() != CodeInvalidInput {
			t.Errorf("%v: %d %s", body, r.status, r.raw)
		}
	}
	r := admin.do("POST", "/api/v1/admin/grants", map[string]any{"user_id": uid, "target_kind": "capability",
		"target_id": caps["lamp.l"], "level": "view", "valid_until": "2030-01-01T00:00:00Z"})
	if r.status != 201 || r.body["level"] != "view" || r.body["valid_until"] != "2030-01-01T00:00:00Z" {
		t.Fatalf("create: %d %s", r.status, r.raw)
	}
	r = admin.do("GET", "/api/v1/admin/grants?user_id="+uid, nil)
	if l := listOf(r, "grants"); r.status != 200 || len(l) != 1 || l[0]["subject_name"] != "anna" {
		t.Fatalf("list: %d %s", r.status, r.raw)
	}
	if l := listOf(admin.do("GET", "/api/v1/admin/grants?target_id=other", nil), "grants"); len(l) != 0 {
		t.Fatalf("filter target: %v", l)
	}
}

// TestUnknownSettingRejected: only registered keys with values of their
// type; a bad key rejects the whole request.
func TestUnknownSettingRejected(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	r := admin.do("PATCH", "/api/v1/admin/settings", map[string]any{"login_rate_per_minute": 20, "nope": 1})
	if r.status != 400 || r.errCode() != CodeInvalidInput || !strings.Contains(r.body["error"].(map[string]any)["message"].(string), "nope") {
		t.Fatalf("unknown key: %d %s", r.status, r.raw)
	}
	if n, _ := e.settings.GetInt(context.Background(), SettingLoginRatePerMinute); n != DefaultLoginRatePerMinute {
		t.Fatalf("partially applied: %d", n)
	}
	for _, body := range []map[string]any{
		{"login_rate_per_minute": "viele"},
		{"login_rate_per_minute": 0},
		{"trusted_proxies": []string{"not-an-ip"}},
		{"allowed_origins": []string{"javascript:alert(1)"}},
		{"session_lifetime": "30d"},
		{"session_lifetime": 3600000000000},
		{"session_lifetime": "30m"},
		{"password_min_length": 6},
		{"lockout_window": "10s"},
		{"command_confirm_timeout": "500ms"},
	} {
		if r := admin.do("PATCH", "/api/v1/admin/settings", body); r.status != 400 {
			t.Errorf("%v: %d %s", body, r.status, r.raw)
		}
	}
	r = admin.do("PATCH", "/api/v1/admin/settings", map[string]any{"trusted_proxies": []string{"10.0.0.0/8"},
		"session_lifetime": "48h"})
	if r.status != 200 || r.body["settings"].(map[string]any)["session_lifetime"] != "48h" {
		t.Fatalf("valid: %d %s", r.status, r.raw)
	}
	r = admin.do("GET", "/api/v1/admin/settings", nil)
	s := r.body["settings"].(map[string]any)
	if r.status != 200 || !slices.Equal(toStrings(s["trusted_proxies"]), []string{"10.0.0.0/8"}) || s["login_rate_per_minute"] == nil ||
		s["lockout_duration"] != "15m" {
		t.Fatalf("settings: %s", r.raw)
	}
}

func simManifest() plugins.Manifest {
	return plugins.Manifest{ID: "sim", Name: plugins.LocalizedText{"de": "Simulator", "en": "Simulator"},
		UI: plugins.UI{
			Pages: []plugins.Page{
				{ID: "control", Title: plugins.LocalizedText{"de": "Steuerpult", "en": "Control"}, Element: "sim-control-page",
					Script: "ui/control.js", Min: plugins.MinAdmin},
				{ID: "status", Title: plugins.LocalizedText{"de": "Status", "en": "Status"}, Element: "sim-status-page",
					Script: "ui/status.js", Min: plugins.MinView},
			},
			Actions: []plugins.Action{{ID: "trigger_event", Min: plugins.MinAdmin}, {ID: "peek", Min: plugins.MinView},
				{ID: "poke", Min: plugins.MinControl}},
		}}
}

// TestPluginActionRespectsMin: actions need their declared level; admin
// actions are refused to everybody else.
func TestPluginActionRespectsMin(t *testing.T) {
	e := newEnv(t)
	e.plugins.addPlugin(plugins.PluginStatus{ID: "sim", Name: simManifest().Name, Manifest: simManifest()})
	admin, adminID := e.signedIn("admin", true)
	viewer, uid := e.signedIn("anna", false)
	nobody, _ := e.signedIn("bob", false)
	dev, _ := e.simDevice("plug", capOf("plug.power", "power", devices.CapSwitch))
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetDevice, TargetID: dev, Level: policy.LevelView})

	act := func(b *browser, action string) result {
		return b.do("POST", "/api/v1/plugins/sim/actions/"+action, map[string]any{"x": 1})
	}
	if r := act(viewer, "trigger_event"); r.status != 403 || r.errCode() != CodeForbidden {
		t.Fatalf("admin action as viewer: %d %s", r.status, r.raw)
	}
	if r := act(viewer, "poke"); r.status != 403 {
		t.Fatalf("control action as viewer: %d %s", r.status, r.raw)
	}
	if r := act(nobody, "peek"); r.status != 403 {
		t.Fatalf("view action without rights: %d %s", r.status, r.raw)
	}
	if r := act(viewer, "peek"); r.status != 200 {
		t.Fatalf("view action as viewer: %d %s", r.status, r.raw)
	}
	if r := act(admin, "trigger_event"); r.status != 200 {
		t.Fatalf("admin action as admin: %d %s", r.status, r.raw)
	}
	if r := act(admin, "missing"); r.status != 404 {
		t.Fatalf("unknown action: %d", r.status)
	}
	if r := admin.do("POST", "/api/v1/plugins/nope/actions/peek", nil); r.status != 404 {
		t.Fatalf("unknown plugin: %d", r.status)
	}
	e.plugins.mu.Lock()
	got := slices.Clone(e.plugins.actions)
	e.plugins.mu.Unlock()
	if !slices.Equal(got, []string{"sim/peek", "sim/trigger_event"}) {
		t.Fatalf("actions sent: %v", got)
	}
	var audited bool
	for _, en := range e.auditEntries() {
		if en.Action == "plugin.action" && en.ActorID == adminID && en.TargetID == "sim" {
			audited = true
		}
	}
	if !audited {
		t.Fatal("admin plugin action not audited")
	}
}

// TestPluginPagesAndAssets: manifest-ui lists what the user may see; UI
// files only for users who may see at least one page; non-JS files are
// sandboxed.
func TestPluginPagesAndAssets(t *testing.T) {
	e := newEnv(t)
	e.plugins.addPlugin(plugins.PluginStatus{ID: "sim", Name: simManifest().Name, Manifest: simManifest()})
	e.plugins.assets["sim/ui/status.js"] = "export {}"
	e.plugins.assets["sim/ui/icon.svg"] = "<svg/>"
	admin, _ := e.signedIn("admin", true)
	viewer, uid := e.signedIn("anna", false)
	nobody, _ := e.signedIn("bob", false)
	dev, _ := e.simDevice("plug", capOf("plug.power", "power", devices.CapSwitch))
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetDevice, TargetID: dev, Level: policy.LevelView})

	ids := func(r result, key string) []string {
		var out []string
		for _, it := range listOf(r, key) {
			out = append(out, it["id"].(string))
		}
		return out
	}
	r := viewer.do("GET", "/api/v1/plugins/sim/manifest-ui", nil)
	if r.status != 200 || !slices.Equal(ids(r, "pages"), []string{"status"}) || !slices.Equal(ids(r, "actions"), []string{"peek"}) {
		t.Fatalf("viewer manifest-ui: %d %s", r.status, r.raw)
	}
	if p := listOf(r, "pages")[0]; p["script_url"] != "/api/v1/plugins/sim/assets/ui/status.js" || p["element"] != "sim-status-page" {
		t.Fatalf("page: %v", p)
	}
	r = admin.do("GET", "/api/v1/plugins/sim/manifest-ui", nil)
	if !slices.Equal(ids(r, "pages"), []string{"control", "status"}) || len(ids(r, "actions")) != 3 {
		t.Fatalf("admin manifest-ui: %s", r.raw)
	}
	if r := nobody.do("GET", "/api/v1/plugins/sim/manifest-ui", nil); r.status != 404 {
		t.Fatalf("manifest-ui without rights: %d", r.status)
	}

	r = viewer.do("GET", "/api/v1/plugins/sim/assets/ui/status.js", nil)
	if r.status != 200 || string(r.raw) != "export {}" || strings.Contains(r.header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("js asset: %d %v", r.status, r.header)
	}
	r = viewer.do("GET", "/api/v1/plugins/sim/assets/ui/icon.svg", nil)
	if r.status != 200 || r.header.Get("Content-Security-Policy") != sandboxCSP {
		t.Fatalf("svg asset: %d %v", r.status, r.header)
	}
	if r := nobody.do("GET", "/api/v1/plugins/sim/assets/ui/status.js", nil); r.status != 404 {
		t.Fatalf("asset without rights: %d", r.status)
	}
	if r := e.browser().do("GET", "/api/v1/plugins/sim/assets/ui/status.js", nil); r.status != 401 {
		t.Fatalf("anonymous asset: %d", r.status)
	}
}

// TestPluginUIList: GET /plugins lists, per plugin, exactly what
// manifest-ui would answer; plugins offering the caller nothing are left
// out (so the UI can find plugin pages without knowing plugin IDs).
func TestPluginUIList(t *testing.T) {
	e := newEnv(t)
	e.plugins.addPlugin(plugins.PluginStatus{ID: "sim", Name: simManifest().Name, Manifest: simManifest()})
	e.plugins.addPlugin(plugins.PluginStatus{ID: "bare", Name: plugins.LocalizedText{"en": "Bare"},
		Manifest: plugins.Manifest{ID: "bare", Name: plugins.LocalizedText{"en": "Bare"}}})
	admin, _ := e.signedIn("admin", true)
	viewer, uid := e.signedIn("anna", false)
	nobody, _ := e.signedIn("bob", false)
	dev, _ := e.simDevice("plug", capOf("plug.power", "power", devices.CapSwitch))
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetDevice, TargetID: dev, Level: policy.LevelView})

	r := viewer.do("GET", "/api/v1/plugins", nil)
	ps := listOf(r, "plugins")
	if r.status != 200 || len(ps) != 1 || ps[0]["plugin_id"] != "sim" {
		t.Fatalf("viewer plugins: %d %s", r.status, r.raw)
	}
	pages, _ := ps[0]["pages"].([]any)
	if len(pages) != 1 || pages[0].(map[string]any)["id"] != "status" ||
		pages[0].(map[string]any)["script_url"] != "/api/v1/plugins/sim/assets/ui/status.js" {
		t.Fatalf("viewer pages: %s", r.raw)
	}
	if name, _ := ps[0]["name"].(map[string]any); name["de"] != "Simulator" {
		t.Fatalf("name: %s", r.raw)
	}
	r = admin.do("GET", "/api/v1/plugins", nil)
	if ps := listOf(r, "plugins"); r.status != 200 || len(ps) != 1 || len(ps[0]["pages"].([]any)) != 2 {
		t.Fatalf("admin plugins: %d %s", r.status, r.raw)
	}
	r = nobody.do("GET", "/api/v1/plugins", nil)
	if ps, ok := r.body["plugins"].([]any); r.status != 200 || !ok || len(ps) != 0 {
		t.Fatalf("plugins without rights: %d %s", r.status, r.raw)
	}
	if r := e.browser().do("GET", "/api/v1/plugins", nil); r.status != 401 {
		t.Fatalf("anonymous: %d", r.status)
	}
}

func TestAdminPluginsAndConfig(t *testing.T) {
	e := newEnv(t)
	e.plugins.addPlugin(plugins.PluginStatus{ID: "sim", Name: simManifest().Name, Manifest: simManifest(), Enabled: true,
		Status: plugins.StatusReady, Origin: plugins.OriginMarket})
	admin, _ := e.signedIn("admin", true)
	r := admin.do("GET", "/api/v1/admin/plugins", nil)
	ps := listOf(r, "plugins")
	if r.status != 200 || len(ps) != 1 || ps[0]["id"] != "sim" || ps[0]["status"] != "ready" || ps[0]["enabled"] != true ||
		ps[0]["origin"] != "market" {
		t.Fatalf("plugins: %d %s", r.status, r.raw)
	}
	if r := admin.do("PUT", "/api/v1/admin/plugins/sim/config", []int{1}); r.status != 400 {
		t.Fatalf("bad config: %d %s", r.status, r.raw)
	}
	if r := admin.do("PUT", "/api/v1/admin/plugins/sim/config", map[string]any{"a": 1}); r.status != 204 {
		t.Fatalf("config: %d %s", r.status, r.raw)
	}
	if r := admin.do("GET", "/api/v1/admin/plugins/sim/config", nil); r.status != 200 || r.body["a"] != float64(1) {
		t.Fatalf("get config: %d %s", r.status, r.raw)
	}
	if r := admin.do("GET", "/api/v1/admin/plugins/sim/config-schema", nil); r.status != 404 {
		t.Fatalf("schema without config: %d %s", r.status, r.raw)
	}
	e.plugins.schemas["sim"] = json.RawMessage(`{"type":"object"}`)
	if r := admin.do("GET", "/api/v1/admin/plugins/sim/config-schema", nil); r.status != 200 ||
		r.body["schema"].(map[string]any)["type"] != "object" ||
		r.body["translations"].(map[string]any)["de"].(map[string]any)["sim.title"] != "Simulator" {
		t.Fatalf("schema: %d %s", r.status, r.raw)
	}
	if r := admin.do("GET", "/api/v1/admin/plugins/nope/config-schema", nil); r.status != 404 {
		t.Fatalf("schema of unknown plugin: %d", r.status)
	}
	if r := admin.do("POST", "/api/v1/admin/plugins/nope/enable", nil); r.status != 404 {
		t.Fatalf("unknown plugin: %d", r.status)
	}
}

func TestAdminDeviceManagement(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	d1, c1 := e.simDevice("lamp", capOf("lamp.l", "light", devices.CapLight))
	d2, c2 := e.simDevice("lamp2", capOf("lamp2.l", "light", devices.CapLight))
	must := func(r result, status int) result {
		t.Helper()
		if r.status != status {
			t.Fatalf("%d (want %d): %s", r.status, status, r.raw)
		}
		return r
	}
	r := must(admin.do("GET", "/api/v1/admin/devices?unassigned_only=true", nil), 200)
	if l := listOf(r, "devices"); len(l) != 2 {
		t.Fatalf("unassigned: %s", r.raw)
	}
	area := must(admin.do("POST", "/api/v1/admin/areas", map[string]any{"name": "Bad"}), 201).body
	must(admin.do("PATCH", "/api/v1/admin/devices/"+d1, map[string]any{"area_id": area["id"]}), 200)
	if l := listOf(must(admin.do("GET", "/api/v1/admin/devices?unassigned_only=true", nil), 200), "devices"); len(l) != 1 || l[0]["id"] != d2 {
		t.Fatalf("unassigned after move: %v", l)
	}
	// A phone has no room by nature: it does not count as "ohne Raum".
	must(admin.do("PATCH", "/api/v1/admin/devices/"+d2, map[string]any{"category": "phone"}), 200)
	if l := listOf(must(admin.do("GET", "/api/v1/admin/devices?unassigned_only=true", nil), 200), "devices"); len(l) != 0 {
		t.Fatalf("unassigned with a phone: %v", l)
	}
	must(admin.do("PATCH", "/api/v1/admin/devices/"+d2, map[string]any{"category": ""}), 200)
	// A disabled capability stays in the administration only.
	must(admin.do("PATCH", "/api/v1/admin/capabilities/"+c2["lamp2.l"], map[string]any{"disabled": true}), 200)
	for _, d := range listOf(must(admin.do("GET", "/api/v1/devices", nil), 200), "devices") {
		if d["id"] == d2 {
			t.Fatalf("device with only a disabled capability still visible: %v", d)
		}
	}
	found := false
	for _, d := range listOf(must(admin.do("GET", "/api/v1/admin/devices", nil), 200), "devices") {
		if d["id"] == d2 {
			caps := d["capabilities"].([]any)
			found = len(caps) == 1 && caps[0].(map[string]any)["disabled"] == true
		}
	}
	if !found {
		t.Fatal("admin view lacks the disabled capability")
	}
	must(admin.do("PATCH", "/api/v1/admin/capabilities/"+c2["lamp2.l"], map[string]any{"disabled": false}), 200)
	must(admin.do("PATCH", "/api/v1/admin/capabilities/"+c1["lamp.l"], map[string]any{"name": "Decke", "require_pin": true}), 200)
	if r := admin.do("PATCH", "/api/v1/admin/capabilities/"+c1["lamp.l"], map[string]any{"display_override": "lock"}); r.status != 400 {
		t.Fatalf("incompatible display: %d %s", r.status, r.raw)
	}
	grp := must(admin.do("POST", "/api/v1/admin/groups", map[string]any{"name": "Lampen",
		"member_ids": []string{c1["lamp.l"], c2["lamp2.l"]}}), 201).body
	r = must(admin.do("GET", "/api/v1/admin/groups", nil), 200)
	if l := listOf(r, "groups"); len(l) != 1 || len(toStrings(l[0]["member_ids"])) != 2 {
		t.Fatalf("groups: %s", r.raw)
	}
	must(admin.do("PATCH", "/api/v1/admin/groups/"+grp["id"].(string), map[string]any{"member_ids": []string{c1["lamp.l"]}}), 200)
	must(admin.do("DELETE", "/api/v1/admin/groups/"+grp["id"].(string), nil), 204)
	if r := admin.do("DELETE", "/api/v1/admin/groups/"+d1, nil); r.status != 404 {
		t.Fatalf("delete non-group as group: %d", r.status)
	}
	r = must(admin.do("POST", "/api/v1/admin/devices/"+d1+"/merge", map[string]any{"from_id": d2}), 200)
	if _, ok := r.body["reduced_access"].([]any); !ok {
		t.Fatalf("merge: %s", r.raw)
	}
	r = must(admin.do("POST", "/api/v1/admin/capabilities/"+c2["lamp2.l"]+"/split", nil), 200)
	if r.body["device_id"] == "" {
		t.Fatalf("split: %s", r.raw)
	}
	must(admin.do("POST", "/api/v1/admin/capabilities/"+c2["lamp2.l"]+"/assign", map[string]any{"device_id": d1}), 200)
	must(admin.do("GET", "/api/v1/admin/merge-suggestions", nil), 200)
	if r := admin.do("POST", "/api/v1/admin/merge-suggestions/nope/accept", nil); r.status != 404 {
		t.Fatalf("unknown suggestion: %d", r.status)
	}
	must(admin.do("DELETE", "/api/v1/admin/devices/"+d1, nil), 204)
	must(admin.do("DELETE", "/api/v1/admin/areas/"+area["id"].(string), nil), 204)
}

// TestGroupUpdateAtomic: an invalid part of a group change (here the
// members) applies nothing and audits nothing.
func TestGroupUpdateAtomic(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	_, c := e.simDevice("lamp", capOf("lamp.l", "light", devices.CapLight))
	g, err := e.devices.CreateGroup(context.Background(), "Alt", "", "", []string{c["lamp.l"]})
	if err != nil {
		t.Fatal(err)
	}
	r := admin.do("PATCH", "/api/v1/admin/groups/"+g.ID, map[string]any{"name": "Neu", "member_ids": []string{}})
	if r.status != 400 {
		t.Fatalf("invalid members: %d %s", r.status, r.raw)
	}
	if d, _ := e.devices.GetDevice(context.Background(), g.ID); d.Name != "Alt" {
		t.Fatalf("name applied despite invalid members: %s", d.Name)
	}
	for _, en := range e.auditEntries() {
		if en.Action == "group.update" {
			t.Fatalf("failed change audited: %+v", en)
		}
	}
	r = admin.do("PATCH", "/api/v1/admin/groups/"+g.ID, map[string]any{"name": "Neu", "display_type": "light"})
	if r.status != 200 || r.body["name"] != "Neu" || r.body["display_override"] != "light" {
		t.Fatalf("valid change: %d %s", r.status, r.raw)
	}
}

// TestAdminDeviceAvailability: the device list carries the availability of
// each capability and a summary per device over the known states: partial
// only if available and unavailable both occur; unknown ones do not count.
func TestAdminDeviceAvailability(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin, _ := e.signedIn("admin", true)
	d, _ := e.simDevice("lamp", capOf("lamp.l", "light", devices.CapLight), capOf("lamp.p", "power", devices.CapSwitch))
	now := time.Now()
	summary := func() string {
		t.Helper()
		r := admin.do("GET", "/api/v1/admin/devices", nil)
		for _, x := range listOf(r, "devices") {
			if x["id"] == d {
				return x["availability"].(string)
			}
		}
		t.Fatalf("no device: %s", r.raw)
		return ""
	}
	for _, c := range []string{"lamp.l", "lamp.p"} {
		if err := e.devices.ApplyStateFromPlugin(ctx, "sim", c, devices.AvailUnknown, "", nil, now); err != nil {
			t.Fatal(err)
		}
	}
	if got := summary(); got != "unknown" {
		t.Fatalf("no known state: %s", got)
	}
	if err := e.devices.ApplyStateFromPlugin(ctx, "sim", "lamp.l", devices.AvailAvailable, "", nil, now); err != nil {
		t.Fatal(err)
	}
	if got := summary(); got != "available" {
		t.Fatalf("available + unknown: %s", got)
	}
	if err := e.devices.ApplyStateFromPlugin(ctx, "sim", "lamp.l", devices.AvailUnavailable, "no_response", nil, now); err != nil {
		t.Fatal(err)
	}
	if got := summary(); got != "unavailable" {
		t.Fatalf("unavailable + unknown: %s", got)
	}
	if err := e.devices.ApplyStateFromPlugin(ctx, "sim", "lamp.l", devices.AvailAvailable, "", nil, now); err != nil {
		t.Fatal(err)
	}
	if err := e.devices.ApplyStateFromPlugin(ctx, "sim", "lamp.p", devices.AvailUnavailable, "no_response", nil, now); err != nil {
		t.Fatal(err)
	}
	r := admin.do("GET", "/api/v1/admin/devices", nil)
	var dev map[string]any
	for _, x := range listOf(r, "devices") {
		if x["id"] == d {
			dev = x
		}
	}
	if dev == nil || dev["availability"] != "partial" {
		t.Fatalf("device: %s", r.raw)
	}
	if err := e.devices.ApplyStateFromPlugin(ctx, "sim", "lamp.p", devices.AvailAvailable, "", nil, now); err != nil {
		t.Fatal(err)
	}
	if r := admin.do("GET", "/api/v1/admin/devices", nil); listOf(r, "devices")[0]["availability"] != "available" {
		t.Fatalf("all available: %s", r.raw)
	}
}

// TestGroupErrorCodes: membership errors carry their own codes, so the
// client can explain them without parsing the English message.
func TestGroupErrorCodes(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	d, c := e.simDevice("lamp", capOf("lamp.l", "light", devices.CapLight), capOf("lamp.t", "temp", devices.CapSensor))
	cases := []struct {
		name    string
		members []string
		code    string
	}{
		{"empty", []string{}, "group_empty"},
		{"unknown", []string{"nope"}, "group_member_invalid"},
		{"device id", []string{d}, "group_member_invalid"},
		{"not switchable", []string{c["lamp.t"]}, "group_member_invalid"},
		{"duplicate", []string{c["lamp.l"], c["lamp.l"]}, "group_member_invalid"},
	}
	for _, tc := range cases {
		r := admin.do("POST", "/api/v1/admin/groups", map[string]any{"name": "G", "member_ids": tc.members})
		if r.status != http.StatusBadRequest || r.errCode() != tc.code {
			t.Errorf("%s: %d %s", tc.name, r.status, r.raw)
		}
		if strings.Contains(string(r.raw), "devices:") {
			t.Errorf("%s: internal prefix in message: %s", tc.name, r.raw)
		}
	}
	r := admin.do("POST", "/api/v1/admin/groups", map[string]any{"name": "G", "member_ids": []string{c["lamp.l"]}})
	if r.status != http.StatusCreated {
		t.Fatalf("create: %d %s", r.status, r.raw)
	}
	g := r.body
	r = admin.do("PATCH", "/api/v1/admin/groups/"+g["id"].(string), map[string]any{"member_ids": []string{g["capability_id"].(string)}})
	if r.status != http.StatusBadRequest || r.errCode() != "group_cycle" {
		t.Fatalf("cycle: %d %s", r.status, r.raw)
	}
}

// TestPluginUITranslationsURL: a plugin with translation files tells its
// pages where they lie (served with its UI assets); one without says nothing.
func TestPluginUITranslationsURL(t *testing.T) {
	m := simManifest()
	if v := viewPluginUI(m, plugins.OriginBundled, pluginRights{admin: true}); v.TranslationsURL != "" {
		t.Fatalf("without translations: %q", v.TranslationsURL)
	}
	m.Translations = "i18n"
	if v := viewPluginUI(m, plugins.OriginBundled, pluginRights{admin: true}); v.TranslationsURL != "/api/v1/plugins/sim/assets/i18n" {
		t.Fatalf("translations_url: %q", v.TranslationsURL)
	}
}
