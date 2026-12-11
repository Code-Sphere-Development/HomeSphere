package backup

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"smarthome/internal/calendar"
	"smarthome/internal/dashboards"
	"smarthome/internal/identity"
	"smarthome/internal/secrets"
	"smarthome/internal/store"
	"smarthome/internal/tasks"
)

// IDs of the seeded configuration (inserted out of ID order on purpose).
const (
	roleFamily = "01ROLEFAMILY0000000000000A"
	roleGuests = "01ROLEGUESTS0000000000000B"
	areaKitch  = "01AREAKITCHEN000000000000A"
	areaLiving = "01AREALIVING0000000000000B"
	devLamp    = "01DEVLAMP0000000000000000A"
	devLock    = "01DEVLOCK0000000000000000B"
	capLamp    = "01CAPLAMP0000000000000000A"
	capLock    = "01CAPLOCK0000000000000000B"
	devGroup   = "01DEVGROUP000000000000000C"
	capGroup   = "01CAPGROUP000000000000000C"
	userAdmin  = "01USERADMIN00000000000000A"
	userAnna   = "01USERANNA000000000000000B"
	grantRole  = "01GRANTROLE00000000000000A"
	grantUser  = "01GRANTUSER00000000000000B"
	dashHome   = "01DASHHOME000000000000000A"

	tokenHash  = "tokenhash5e6f7a8b9c0d1e2f3a4b5c6d7e8f9a0b1c2d3e4f5a6b7c8d9e0f1a2b"
	inviteHash = "invitehash6f7a8b9c0d1e2f3a4b5c6d7e8f9a0b1c2d3e4f5a6b7c8d9e0f1a2b"
	trustHash  = "trusthash7a8b9c0d1e2f3a4b5c6d7e8f9a0b1c2d3e4f5a6b7c8d9e0f1a2b3c"
)

// seed fills db with one of everything that is exported, and with
// credentials and secrets that must never be.
func seed(t *testing.T, db *store.DB, box *secrets.Box) {
	t.Helper()
	pw, err := identity.HashPassword("korrekt-pferd-batterie")
	if err != nil {
		t.Fatal(err)
	}
	pin, err := identity.HashPassword("1234")
	if err != nil {
		t.Fatal(err)
	}
	totp, _ := box.Seal([]byte("JBSWY3DPEHPK3PXP"))
	pluginSecret, _ := box.Seal([]byte(`"ha-long-lived-token"`))
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO settings (key, value) VALUES ('lockout_window', '1800000000000'), ('password_min_length', '12'),
		('backup_schedule', '"04:15"'), ('unregistered_leftover', '1')`)
	exec(`INSERT INTO roles (id, name, require_2fa, created_at) VALUES (?, 'Gäste', 0, 'x'), (?, 'Familie', 1, 'x')`,
		roleGuests, roleFamily)
	exec(`INSERT INTO floors (id, name, level, icon, created_at) VALUES ('01FLOORGROUND000000000000A', 'Erdgeschoss', 0, '', 'x')`)
	// Küche: "no floor" is the administrator's decision; Keller was deleted.
	exec(`INSERT INTO areas (id, name, position, floor_id, floor_manual, created_at) VALUES (?, 'Wohnzimmer', 1, '01FLOORGROUND000000000000A', 0, 'x'), (?, 'Küche', 0, NULL, 1, 'x')`,
		areaLiving, areaKitch)
	exec(`INSERT INTO deleted_floor_names (name, deleted_at) VALUES ('Keller', 'x')`)
	exec(`INSERT INTO devices (id, name, area_id, manufacturer, model, category, area_from_import, created_at)
		VALUES (?, 'Haustür', ?, 'Nuki', 'Smart Lock 4', 'lock', 0, 'x'), (?, 'Stehlampe', ?, 'IKEA', 'TRADFRI', 'light', 1, 'x')`,
		devLock, areaLiving, devLamp, areaKitch)
	exec(`INSERT INTO capabilities (id, device_id, key, name, type, display_override, security_relevant, confirms_state,
		require_pin, expected_offline, offline_windows, stale_after_seconds, attributes, position)
		VALUES (?, ?, 'lock', 'Schloss', 'lock', '', 1, 1, 1, 0, '[]', NULL, '{}', 0),
		       (?, ?, 'light', 'Licht', 'light', '', 0, 0, 0, 1, '[{"from":"22:00","to":"06:00"}]', 600,
		        '{"min_mireds":153,"max_mireds":500,"effects":["blink"]}', 0)`,
		capLock, devLock, capLamp, devLamp)
	// The lamp's names are the plugin's; the lock's are unknown (NULL).
	exec(`UPDATE devices SET plugin_name = 'Stehlampe' WHERE id = ?`, devLamp)
	exec(`UPDATE capabilities SET plugin_name = 'Licht' WHERE id = ?`, capLamp)
	exec(`INSERT INTO capability_state (capability_id, availability, reported) VALUES (?, 'available', '{"locked":true}'), (?, 'available', '{"on":true}')`,
		capLock, capLamp)
	exec(`INSERT INTO capability_sources VALUES (?, 'hass', 'lock.front', 'lock.front'), (?, 'hass', 'light.lamp', 'light.lamp')`,
		capLock, capLamp)
	exec(`INSERT INTO plugin_devices VALUES ('hass', 'lock.front', ?), ('hass', 'light.lamp', ?)`, devLock, devLamp)
	exec(`INSERT INTO manual_assignments VALUES ('hass', 'light.lamp', ?)`, devLamp)
	exec(`INSERT INTO devices (id, name, area_id, is_group, created_at) VALUES (?, 'Alle Lichter', NULL, 1, 'x')`, devGroup)
	exec(`INSERT INTO capabilities (id, device_id, key, name, type, position) VALUES (?, ?, 'group', 'Alle Lichter', 'light', 0)`,
		capGroup, devGroup)
	exec(`INSERT INTO capability_state (capability_id) VALUES (?)`, capGroup)
	exec(`INSERT INTO group_members VALUES (?, ?, 0)`, capGroup, capLamp)
	exec(`INSERT INTO users (id, username, display_name, kind, password_hash, pin_hash, locale, is_admin, disabled, created_at,
		totp_secret, totp_last_step) VALUES (?, 'anna', 'Anna', 'person', ?, ?, 'en', 0, 0, 'x', ?, 7),
		(?, 'admin', 'Admin', 'person', ?, '', 'de', 1, 0, 'x', '', 0)`,
		userAnna, pw, pin, totp, userAdmin, pw)
	exec(`INSERT INTO user_roles VALUES (?, ?), (?, ?)`, userAnna, roleGuests, userAnna, roleFamily)
	exec(`INSERT INTO totp_recovery_codes VALUES ('rc1', ?, ?, 'x', NULL)`, userAnna, pw)
	exec(`INSERT INTO api_tokens (id, user_id, name, token_hash, scope_json, created_at) VALUES ('t1', ?, 'Grafana', ?, '{}', 'x')`,
		userAdmin, tokenHash)
	exec(`INSERT INTO invites (id, token_hash, role_ids_json, expires_at, created_at) VALUES ('i1', ?, '[]', 'x', 'x')`, inviteHash)
	exec(`INSERT INTO clients (id, user_id, name, created_at, last_seen_at, trust_hash) VALUES ('c1', ?, 'Handy', 'x', 'x', ?)`,
		userAnna, trustHash)
	exec(`INSERT INTO grants (id, user_id, role_id, target_kind, target_id, level, valid_from, valid_until, created_at)
		VALUES (?, ?, NULL, 'capability', ?, 2, '2026-11-20T08:00:00.000000000Z', '2026-11-27T08:00:00.000000000Z', 'x'),
		       (?, NULL, ?, 'area', ?, 1, NULL, NULL, 'x')`,
		grantUser, userAnna, capLamp, grantRole, roleFamily, areaLiving)
	exec(`INSERT INTO dashboards (id, slug, title, icon, nav_icon, show_in_sidebar, position, template, created_at)
		VALUES (?, 'zuhause', 'Zuhause', 'home', NULL, 1, 0, NULL, 'x')`, dashHome)
	exec(`INSERT INTO dashboard_layouts(dashboard_id, form_factor, layout_json) VALUES (?, 'phone', '{"widgets":[{"type":"tile","capability_id":"`+capLamp+`","w":2}],"columns":4}'),
		(?, 'desktop', '{"columns":12,"widgets":[]}')`, dashHome, dashHome)
	exec(`INSERT INTO dashboard_tabs(dashboard_id, id, title, icon, position) VALUES (?, 'og', 'Obergeschoss', 'mdi:stairs', 1), (?, 'main', 'Übersicht', '', 0)`, dashHome, dashHome)
	exec(`INSERT INTO access_entries (id, resource_kind, resource_id, user_id, role_id, allowed)
		VALUES ('a2', 'dashboard', ?, ?, NULL, 0), ('a1', 'dashboard', ?, NULL, ?, 1)`, dashHome, userAnna, dashHome, roleFamily)
	exec(`INSERT INTO plugins (id, enabled, config_json, secret_fields, updated_at) VALUES ('simulator', 1, '{}', '{}', 'x'),
		('hass', 1, '{"url":"http://ha.local:8123","options":{"read_only":true}}', ?, 'x')`, `{"/token":"`+pluginSecret+`"}`)
}

func seededFixture(t *testing.T) (*fixture, *secrets.Box) {
	t.Helper()
	f := newFixture(t)
	box, err := secrets.LoadOrCreate(f.layout.SecretKey())
	if err != nil {
		t.Fatal(err)
	}
	seed(t, f.db, box)
	return f, box
}

func export(t *testing.T, f *fixture) Bundle {
	t.Helper()
	b, err := f.svc.Export(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestExportContainsNoSecrets(t *testing.T) {
	f, _ := seededFixture(t)
	b := export(t, f)
	if got := slices.Sorted(func(yield func(string) bool) {
		for name := range b {
			if !yield(name) {
				return
			}
		}
	}); fmt.Sprint(got) != fmt.Sprint(slices.Sorted(slices.Values(Files))) {
		t.Fatalf("files %v", got)
	}
	var all bytes.Buffer
	for _, name := range Files {
		all.Write(b[name])
	}
	text := all.String()
	for _, forbidden := range []string{"v1:", "argon2", "totp", "password_hash", "pin_hash", "JBSWY3DP",
		"ha-long-lived-token", tokenHash, inviteHash, trustHash, "Grafana", "Handy", "recovery"} {
		if strings.Contains(strings.ToLower(text), strings.ToLower(forbidden)) {
			t.Errorf("export contains %q", forbidden)
		}
	}
	// The secret field of the plugin is there, as null.
	var plugins []Plugin
	if err := yaml.Unmarshal(b["plugins.yaml"], &plugins); err != nil {
		t.Fatal(err)
	}
	if len(plugins) != 2 || plugins[0].ID != "hass" {
		t.Fatalf("plugins %+v", plugins)
	}
	cfg, _ := plugins[0].Config.(map[string]any)
	if v, ok := cfg["token"]; !ok || v != nil {
		t.Fatalf("secret field not exported as null: %#v", cfg)
	}
	if cfg["url"] != "http://ha.local:8123" {
		t.Fatalf("config %#v", cfg)
	}
	// History and audit are not exported.
	if strings.Contains(text, "locked") {
		t.Error("export contains state")
	}
}

func TestExportDeterministic(t *testing.T) {
	f, _ := seededFixture(t)
	first := export(t, f)
	// Touch rows in a different order: same content, same export.
	if _, err := f.db.Exec(`UPDATE dashboard_layouts SET layout_json = '{"widgets":[],"columns":12}' WHERE form_factor = 'desktop'`); err != nil {
		t.Fatal(err)
	}
	second := export(t, f)
	for _, name := range Files {
		if !bytes.Equal(first[name], second[name]) {
			t.Errorf("%s differs:\n%s\n---\n%s", name, first[name], second[name])
		}
	}
	var roles []Role
	if err := yaml.Unmarshal(first["roles.yaml"], &roles); err != nil {
		t.Fatal(err)
	}
	if len(roles) != 2 || roles[0].ID != roleFamily || roles[1].ID != roleGuests {
		t.Fatalf("roles not sorted by ID: %+v", roles)
	}
	var users []User
	if err := yaml.Unmarshal(first["users.yaml"], &users); err != nil {
		t.Fatal(err)
	}
	if len(users) != 2 || users[0].ID != userAdmin || fmt.Sprint(users[1].Roles) != fmt.Sprint([]string{roleFamily, roleGuests}) {
		t.Fatalf("users %+v", users)
	}
	var st map[string]any
	if err := yaml.Unmarshal(first["settings.yaml"], &st); err != nil {
		t.Fatal(err)
	}
	if st["lockout_window"] != "30m" || st["password_min_length"] != 12 || st["backup_schedule"] != "04:15" {
		t.Fatalf("settings %#v", st)
	}
	if _, ok := st["unregistered_leftover"]; ok {
		t.Fatal("unregistered setting exported")
	}
}

func TestBundleZipAndDir(t *testing.T) {
	f, _ := seededFixture(t)
	b := export(t, f)
	var buf bytes.Buffer
	if err := b.WriteZip(&buf); err != nil {
		t.Fatal(err)
	}
	fromZip, err := ReadZip(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "export")
	if err := b.WriteDir(dir); err != nil {
		t.Fatal(err)
	}
	fromDir, err := ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range Files {
		if !bytes.Equal(b[name], fromZip[name]) || !bytes.Equal(b[name], fromDir[name]) {
			t.Errorf("%s differs after zip/dir round trip", name)
		}
	}
	// Zip entries are size-limited (no zip bombs).
	var bomb bytes.Buffer
	zw := zip.NewWriter(&bomb)
	w, _ := zw.Create("devices.yaml")
	_, _ = w.Write(bytes.Repeat([]byte(" "), maxFileBytes+1))
	zw.Close()
	if _, err := ReadZip(bomb.Bytes()); !errors.Is(err, ErrInvalidImport) {
		t.Fatalf("oversized entry: %v", err)
	}
	if _, err := ReadZip([]byte("not a zip")); !errors.Is(err, ErrInvalidImport) {
		t.Fatalf("garbage: %v", err)
	}
}

// importInto imports b into a fresh, empty database and returns its
// fixture.
func importInto(t *testing.T, b Bundle, opts ImportOptions) (*fixture, []Change) {
	t.Helper()
	g := newFixture(t)
	changes, err := g.svc.Import(context.Background(), b, opts)
	if err != nil {
		t.Fatal(err)
	}
	return g, changes
}

// freshInstall is a target as the server leaves it after its first start
// and the setup: default dashboards and one administrator.
func freshInstall(t *testing.T) *fixture {
	t.Helper()
	g := newFixture(t)
	if err := dashboards.New(g.db).EnsureDefaults(context.Background()); err != nil {
		t.Fatal(err)
	}
	ids := identity.NewService(g.db, nil)
	if _, err := ids.CreateUser(context.Background(), identity.NewUser{Username: "setup", Password: "korrekt-pferd-batterie",
		IsAdmin: true}); err != nil {
		t.Fatal(err)
	}
	return g
}

func TestExportImportRoundTrip(t *testing.T) {
	f, _ := seededFixture(t)
	ctx := context.Background()
	// The source has its own default dashboards (other IDs than the target's).
	if err := dashboards.New(f.db).EnsureDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	first := export(t, f)
	g := freshInstall(t)
	changes, err := g.svc.Import(ctx, first, ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range changes {
		if c.Action == ActionUnchanged {
			t.Errorf("into a fresh install: %+v", c)
		}
	}
	second := export(t, g)
	for _, name := range Files {
		if name == "users.yaml" {
			continue
		}
		if !bytes.Equal(first[name], second[name]) {
			t.Errorf("%s differs:\n%s\n---\n%s", name, first[name], second[name])
		}
	}
	// Users arrive disabled (they have no password yet); the setup admin
	// stays as it was.
	var want, got []User
	if err := yaml.Unmarshal(first["users.yaml"], &want); err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal(second["users.yaml"], &got); err != nil {
		t.Fatal(err)
	}
	for i := range want {
		want[i].Disabled = true
	}
	var setup *User
	others := got[:0:0]
	for i := range got {
		if got[i].Username == "setup" {
			setup = &got[i]
		} else {
			others = append(others, got[i])
		}
	}
	if setup == nil || !setup.IsAdmin || setup.Disabled {
		t.Fatalf("setup admin %+v", setup)
	}
	if fmt.Sprintf("%+v", want) != fmt.Sprintf("%+v", others) {
		t.Errorf("users:\n%+v\n%+v", want, others)
	}
	// Importing the same again changes nothing.
	changes, err = g.svc.Import(ctx, second, ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range changes {
		if c.Action != ActionUnchanged {
			t.Errorf("second import: %+v", c)
		}
	}
	// A state row exists for every imported capability (the registry
	// expects one).
	var n int
	if err := g.db.QueryRow(`SELECT COUNT(*) FROM capabilities c LEFT JOIN capability_state s ON s.capability_id = c.id
		WHERE s.capability_id IS NULL`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("capabilities without state: %d %v", n, err)
	}
}

// TestDashboardTabsRoundTrip: tabs are exported in order and imported
// again; a backup without tabs imports as no rows.
func TestDashboardTabsRoundTrip(t *testing.T) {
	f, _ := seededFixture(t)
	ctx := context.Background()
	first := export(t, f)
	if !bytes.Contains(first["dashboards.yaml"], []byte("Obergeschoss")) {
		t.Fatalf("tabs missing:\n%s", first["dashboards.yaml"])
	}
	g := freshInstall(t)
	if _, err := g.svc.Import(ctx, first, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	rows, err := g.db.Query(`SELECT id, title, icon FROM dashboard_tabs WHERE dashboard_id = ? ORDER BY position`, dashHome)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var a, b, c string
		if err := rows.Scan(&a, &b, &c); err != nil {
			t.Fatal(err)
		}
		got = append(got, a+"|"+b+"|"+c)
	}
	if fmt.Sprint(got) != "[main|Übersicht| og|Obergeschoss|mdi:stairs]" {
		t.Fatalf("tabs: %v", got)
	}
	// An older backup without a tabs key leaves no rows.
	var ds []Dashboard
	if err := yaml.Unmarshal(first["dashboards.yaml"], &ds); err != nil {
		t.Fatal(err)
	}
	for i := range ds {
		ds[i].Tabs = nil
	}
	if _, err := g.svc.Import(ctx, Bundle{"dashboards.yaml": mustYAML(t, ds)}, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := g.db.QueryRow(`SELECT COUNT(*) FROM dashboard_tabs`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("rows left: %d %v", n, err)
	}
}

// TestImportRefusesBadTabs: the import uses the dashboard tab rules
// (dashboards.ValidateTabs) and refuses own tabs on a standard dashboard.
func TestImportRefusesBadTabs(t *testing.T) {
	f, _ := seededFixture(t)
	ctx := context.Background()
	b := export(t, f)
	tpl := "lighting"
	with := func(ds []Dashboard) Bundle {
		out := Bundle{}
		for k, v := range b {
			out[k] = v
		}
		out["dashboards.yaml"] = mustYAML(t, ds)
		return out
	}
	for name, edit := range map[string]func(d *Dashboard){
		"control char": func(d *Dashboard) { d.Tabs = []Tab{{ID: "og", Title: "O\tG"}} },
		"long title":   func(d *Dashboard) { d.Tabs = []Tab{{ID: "og", Title: strings.Repeat("x", 41)}} },
		"bad id":       func(d *Dashboard) { d.Tabs = []Tab{{ID: "O G", Title: "OG"}} },
		"standard":     func(d *Dashboard) { d.Template = &tpl },
	} {
		var ds []Dashboard
		if err := yaml.Unmarshal(b["dashboards.yaml"], &ds); err != nil {
			t.Fatal(err)
		}
		for i := range ds {
			if ds[i].ID == dashHome {
				edit(&ds[i])
			}
		}
		g := freshInstall(t)
		if _, err := g.svc.Import(ctx, with(ds), ImportOptions{}); !errors.Is(err, ErrInvalidImport) || !strings.Contains(err.Error(), "tab") {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A padded title is trimmed before its length is checked.
	var ds []Dashboard
	if err := yaml.Unmarshal(b["dashboards.yaml"], &ds); err != nil {
		t.Fatal(err)
	}
	for i := range ds {
		if ds[i].ID == dashHome {
			ds[i].Tabs = []Tab{{ID: "og", Title: " " + strings.Repeat("x", 40) + " "}}
		}
	}
	g := freshInstall(t)
	if _, err := g.svc.Import(ctx, with(ds), ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	var title string
	if err := g.db.QueryRow(`SELECT title FROM dashboard_tabs WHERE dashboard_id = ?`, dashHome).Scan(&title); err != nil || title != strings.Repeat("x", 40) {
		t.Fatalf("title %q %v", title, err)
	}
}

func TestImportDropsOrphanTabContent(t *testing.T) {
	f, _ := seededFixture(t)
	ctx := context.Background()
	b := export(t, f)
	var ds []Dashboard
	if err := yaml.Unmarshal(b["dashboards.yaml"], &ds); err != nil {
		t.Fatal(err)
	}
	for i := range ds {
		if ds[i].ID == dashHome {
			ds[i].Layouts["desktop"] = map[string]any{"version": 3, "fit": false, "tabs": []any{
				map[string]any{"id": "main", "subheader": []any{}, "sections": []any{}},
				map[string]any{"id": "gone", "subheader": []any{}, "sections": []any{}}}}
		}
	}
	g := freshInstall(t)
	b["dashboards.yaml"] = mustYAML(t, ds)
	if _, err := g.svc.Import(ctx, b, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := g.db.QueryRow(`SELECT layout_json FROM dashboard_layouts WHERE dashboard_id = ? AND form_factor = 'desktop'`, dashHome).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(raw, "gone") || !strings.Contains(raw, `"main"`) {
		t.Fatalf("layout: %s", raw)
	}
}

func TestImportAdoptsDefaultDashboard(t *testing.T) {
	f, _ := seededFixture(t)
	ctx := context.Background()
	if err := dashboards.New(f.db).EnsureDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	b := export(t, f)
	g := freshInstall(t)
	// The target's admin put its "lighting" default into the navigation.
	var oldID, userID string
	if err := g.db.QueryRow(`SELECT id FROM dashboards WHERE template = 'lighting'`).Scan(&oldID); err != nil {
		t.Fatal(err)
	}
	if err := g.db.QueryRow(`SELECT id FROM users WHERE username = 'setup'`).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	if _, err := g.db.Exec(`INSERT INTO nav_prefs (user_id, dashboard_id, visible) VALUES (?, ?, 0)`, userID, oldID); err != nil {
		t.Fatal(err)
	}
	if _, err := g.db.Exec(`INSERT INTO start_prefs (user_id, dashboard_id) VALUES (?, ?)`, userID, oldID); err != nil {
		t.Fatal(err)
	}
	if _, err := g.svc.Import(ctx, b, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	var newID string
	if err := g.db.QueryRow(`SELECT id FROM dashboards WHERE template = 'lighting'`).Scan(&newID); err != nil {
		t.Fatal(err)
	}
	var srcID string
	if err := f.db.QueryRow(`SELECT id FROM dashboards WHERE template = 'lighting'`).Scan(&srcID); err != nil {
		t.Fatal(err)
	}
	if newID != srcID || newID == oldID {
		t.Fatalf("default not adopted: %s (source %s, old %s)", newID, srcID, oldID)
	}
	var nav, start string
	if err := g.db.QueryRow(`SELECT dashboard_id FROM nav_prefs WHERE user_id = ?`, userID).Scan(&nav); err != nil {
		t.Fatal(err)
	}
	if err := g.db.QueryRow(`SELECT dashboard_id FROM start_prefs WHERE user_id = ?`, userID).Scan(&start); err != nil {
		t.Fatal(err)
	}
	if nav != newID || start != newID {
		t.Fatalf("preferences not moved: nav %s start %s", nav, start)
	}
}

func TestImportConflictsNameBothIDs(t *testing.T) {
	f, _ := seededFixture(t)
	ctx := context.Background()
	b := export(t, f)
	g := freshInstall(t)
	// A different user with the same username.
	var setupID string
	if err := g.db.QueryRow(`SELECT id FROM users WHERE username = 'setup'`).Scan(&setupID); err != nil {
		t.Fatal(err)
	}
	users := bytes.ReplaceAll(b["users.yaml"], []byte("username: admin"), []byte("username: SETUP"))
	_, err := g.svc.Import(ctx, Bundle{"users.yaml": users, "roles.yaml": b["roles.yaml"]}, ImportOptions{})
	if !errors.Is(err, ErrInvalidImport) || !strings.Contains(err.Error(), setupID) || !strings.Contains(err.Error(), userAdmin) {
		t.Fatalf("username collision: %v", err)
	}
	// A dashboard (not a default) with a slug in use by another one.
	ds := bytes.ReplaceAll(b["dashboards.yaml"], []byte("slug: zuhause"), []byte("slug: beleuchtung"))
	_, err = g.svc.Import(ctx, Bundle{"dashboards.yaml": ds, "users.yaml": users, "roles.yaml": b["roles.yaml"]}, ImportOptions{})
	if !errors.Is(err, ErrInvalidImport) {
		t.Fatalf("slug collision: %v", err)
	}
	ds = bytes.ReplaceAll(b["dashboards.yaml"], []byte("slug: zuhause"), []byte("slug: beleuchtung"))
	var dlist []Dashboard
	_ = yaml.Unmarshal(ds, &dlist)
	for i := range dlist {
		dlist[i].Access = nil
	}
	_, err = g.svc.Import(ctx, Bundle{"dashboards.yaml": mustYAML(t, dlist)}, ImportOptions{})
	if !errors.Is(err, ErrInvalidImport) || !strings.Contains(err.Error(), "beleuchtung") || !strings.Contains(err.Error(), dashHome) {
		t.Fatalf("slug collision message: %v", err)
	}
}

func TestImportRejectsDeviceRuleViolations(t *testing.T) {
	f, _ := seededFixture(t)
	ctx := context.Background()
	cases := map[string]func(b Bundle){
		"lock in a light group": func(b Bundle) {
			var gs []Device
			_ = yaml.Unmarshal(b["groups.yaml"], &gs)
			gs[0].Capabilities[0].Members = []string{capLamp, capLock}
			b["groups.yaml"] = mustYAML(t, gs)
		},
		"group without members": func(b Bundle) {
			var gs []Device
			_ = yaml.Unmarshal(b["groups.yaml"], &gs)
			gs[0].Capabilities[0].Members = nil
			b["groups.yaml"] = mustYAML(t, gs)
		},
		"duplicate member": func(b Bundle) {
			var gs []Device
			_ = yaml.Unmarshal(b["groups.yaml"], &gs)
			gs[0].Capabilities[0].Members = []string{capLamp, capLamp}
			b["groups.yaml"] = mustYAML(t, gs)
		},
		"unknown capability type": func(b Bundle) {
			var ds []Device
			_ = yaml.Unmarshal(b["devices.yaml"], &ds)
			ds[0].Capabilities = append(ds[0].Capabilities, Capability{ID: "01CAPNEW", Key: "x", Name: "X", Type: "teleporter"})
			b["devices.yaml"] = mustYAML(t, ds)
		},
		"incompatible display override": func(b Bundle) {
			var ds []Device
			_ = yaml.Unmarshal(b["devices.yaml"], &ds)
			ds[1].Capabilities[0].DisplayOverride = "light" // the lock
			b["devices.yaml"] = mustYAML(t, ds)
		},
		"lock not security relevant": func(b Bundle) {
			var ds []Device
			_ = yaml.Unmarshal(b["devices.yaml"], &ds)
			ds[1].Capabilities[0].SecurityRelevant = false
			b["devices.yaml"] = mustYAML(t, ds)
		},
		"grant valid_until before valid_from": func(b Bundle) {
			var gs []Grant
			_ = yaml.Unmarshal(b["grants.yaml"], &gs)
			gs[1].ValidFrom, gs[1].ValidUntil = gs[1].ValidUntil, gs[1].ValidFrom
			b["grants.yaml"] = mustYAML(t, gs)
		},
		"unsupported locale": func(b Bundle) {
			var us []User
			_ = yaml.Unmarshal(b["users.yaml"], &us)
			us[1].Locale = "fr"
			b["users.yaml"] = mustYAML(t, us)
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			b := export(t, f)
			mutate(b)
			before := export(t, f)
			if _, err := f.svc.Import(ctx, b, ImportOptions{}); !errors.Is(err, ErrInvalidImport) {
				t.Fatalf("Import = %v", err)
			}
			after := export(t, f)
			for _, n := range Files {
				if !bytes.Equal(before[n], after[n]) {
					t.Errorf("failed import changed %s", n)
				}
			}
		})
	}
}

func TestImportGroupTypeIsDerived(t *testing.T) {
	f, _ := seededFixture(t)
	ctx := context.Background()
	b := export(t, f)
	// A switch joins the light group (whose type in the file stays light).
	var ds []Device
	_ = yaml.Unmarshal(b["devices.yaml"], &ds)
	ds[0].Capabilities = append(ds[0].Capabilities, Capability{ID: "01CAPPLUG", Key: "plug", Name: "Steckdose", Type: "switch"})
	b["devices.yaml"] = mustYAML(t, ds)
	var gs []Device
	_ = yaml.Unmarshal(b["groups.yaml"], &gs)
	gs[0].Capabilities[0].Members = append(gs[0].Capabilities[0].Members, "01CAPPLUG")
	b["groups.yaml"] = mustYAML(t, gs)
	if _, err := f.svc.Import(ctx, b, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	var typ string
	if err := f.db.QueryRow(`SELECT type FROM capabilities WHERE id = ?`, capGroup).Scan(&typ); err != nil {
		t.Fatal(err)
	}
	// The file still says light; the derived type wins.
	if typ != "switch" {
		t.Fatalf("group type %s", typ)
	}
}

func TestReimportKeepsUsersWithoutPasswordDisabled(t *testing.T) {
	f, _ := seededFixture(t)
	ctx := context.Background()
	b := export(t, f)
	g := freshInstall(t)
	if _, err := g.svc.Import(ctx, b, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	// The original export says disabled: false; still no password here.
	if _, err := g.svc.Import(ctx, b, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	var disabled bool
	if err := g.db.QueryRow(`SELECT disabled FROM users WHERE id = ?`, userAnna).Scan(&disabled); err != nil {
		t.Fatal(err)
	}
	if !disabled {
		t.Fatal("re-import enabled a user without password")
	}
}

func TestImportPluginSecretIsSealed(t *testing.T) {
	f, _ := seededFixture(t)
	ctx := context.Background()
	b := export(t, f)
	var ps []Plugin
	if err := yaml.Unmarshal(b["plugins.yaml"], &ps); err != nil {
		t.Fatal(err)
	}
	ps[0].Config.(map[string]any)["token"] = "neues-geheimnis"
	b["plugins.yaml"] = mustYAML(t, ps)
	if _, err := f.svc.Import(ctx, b, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	var cfg, sec string
	if err := f.db.QueryRow(`SELECT config_json, secret_fields FROM plugins WHERE id = 'hass'`).Scan(&cfg, &sec); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(cfg+sec, "neues-geheimnis") || !strings.Contains(sec, "v1:") {
		t.Fatalf("secret stored in plain text: %s / %s", cfg, sec)
	}
	if again := export(t, f); strings.Contains(string(again["plugins.yaml"]), "neues-geheimnis") {
		t.Fatal("secret re-exported")
	}
	// Against the schema: rejected; a plugin that is not installed too.
	for name, mutate := range map[string]func([]Plugin) []Plugin{
		"invalid": func(ps []Plugin) []Plugin {
			ps[0].Config.(map[string]any)["url"] = 8123
			return ps
		},
		"not installed": func(ps []Plugin) []Plugin {
			return append(ps, Plugin{ID: "zigbee", Enabled: true, Config: map[string]any{}})
		},
	} {
		var fresh []Plugin
		_ = yaml.Unmarshal(export(t, f)["plugins.yaml"], &fresh)
		if _, err := f.svc.Import(ctx, Bundle{"plugins.yaml": mustYAML(t, mutate(fresh))}, ImportOptions{}); !errors.Is(err, ErrInvalidImport) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestImportKeepsCredentialsAndSecrets(t *testing.T) {
	f, box := seededFixture(t)
	ctx := context.Background()
	b := export(t, f)
	var users []User
	if err := yaml.Unmarshal(b["users.yaml"], &users); err != nil {
		t.Fatal(err)
	}
	users[1].DisplayName = "Anna B."
	users[1].Locale = "de"
	b["users.yaml"] = mustYAML(t, users)
	var before struct{ pw, pin, totp, secrets string }
	row := `SELECT u.password_hash, u.pin_hash, u.totp_secret, p.secret_fields FROM users u, plugins p WHERE u.id = ? AND p.id = 'hass'`
	if err := f.db.QueryRow(row, userAnna).Scan(&before.pw, &before.pin, &before.totp, &before.secrets); err != nil {
		t.Fatal(err)
	}
	changes, err := f.svc.Import(ctx, b, ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := changed(changes); fmt.Sprint(got) != fmt.Sprint([]string{"user/" + userAnna + "/update"}) {
		t.Fatalf("changes %v", got)
	}
	var after struct{ pw, pin, totp, secrets string }
	if err := f.db.QueryRow(row, userAnna).Scan(&after.pw, &after.pin, &after.totp, &after.secrets); err != nil {
		t.Fatal(err)
	}
	if before != after {
		t.Fatal("credentials or plugin secrets changed by import")
	}
	var name string
	var disabled bool
	if err := f.db.QueryRow(`SELECT display_name, disabled FROM users WHERE id = ?`, userAnna).Scan(&name, &disabled); err != nil {
		t.Fatal(err)
	}
	if name != "Anna B." || disabled {
		t.Fatalf("existing user: %q disabled=%v", name, disabled)
	}
	// The plugin's stored secret still opens.
	if !strings.Contains(after.secrets, "v1:") {
		t.Fatal("plugin secret lost")
	}
	_ = box
}

func mustYAML(t *testing.T, v any) []byte {
	t.Helper()
	b, err := yaml.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// changed lists the changes that are not "unchanged".
func changed(cs []Change) []string {
	var out []string
	for _, c := range cs {
		if c.Action != ActionUnchanged {
			out = append(out, c.Kind+"/"+c.ID+"/"+c.Action)
		}
	}
	return out
}

func TestImportDryRunChangesNothing(t *testing.T) {
	f, _ := seededFixture(t)
	ctx := context.Background()
	b := export(t, f)
	var areas []Area
	if err := yaml.Unmarshal(b["areas.yaml"], &areas); err != nil {
		t.Fatal(err)
	}
	areas[0].Name = "Wohnküche"
	areas = append(areas, Area{ID: "01AREANEW00000000000000000", Name: "Garten", Position: 2})
	b["areas.yaml"] = mustYAML(t, areas)
	before := export(t, f)
	changes, err := f.svc.Import(ctx, b, ImportOptions{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"area/" + areaKitch + "/update", "area/01AREANEW00000000000000000/create"}
	if got := changed(changes); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("changes %v, want %v", got, want)
	}
	after := export(t, f)
	for _, name := range Files {
		if !bytes.Equal(before[name], after[name]) {
			t.Errorf("dry run changed %s", name)
		}
	}
	if len(changes) < 10 {
		t.Errorf("unchanged entities missing from the list: %d entries", len(changes))
	}
}

func TestImportRejectsUnknownReferences(t *testing.T) {
	f, _ := seededFixture(t)
	ctx := context.Background()
	mutate := map[string]func(b Bundle){
		"user with unknown role": func(b Bundle) {
			var users []User
			_ = yaml.Unmarshal(b["users.yaml"], &users)
			users[1].Roles = append(users[1].Roles, "01ROLEMISSING")
			users[1].DisplayName = "changed"
			b["users.yaml"] = mustYAML(t, users)
		},
		"area on unknown floor": func(b Bundle) {
			var areas []Area
			_ = yaml.Unmarshal(b["areas.yaml"], &areas)
			missing := "01FLOORMISSING"
			areas[0].FloorID = &missing
			b["areas.yaml"] = mustYAML(t, areas)
		},
		"device in unknown area": func(b Bundle) {
			var devs []Device
			_ = yaml.Unmarshal(b["devices.yaml"], &devs)
			missing := "01AREAMISSING"
			devs[0].AreaID = &missing
			b["devices.yaml"] = mustYAML(t, devs)
		},
		"grant on unknown device": func(b Bundle) {
			var gs []Grant
			_ = yaml.Unmarshal(b["grants.yaml"], &gs)
			gs[0].TargetKind, gs[0].TargetID = "device", "01DEVMISSING"
			b["grants.yaml"] = mustYAML(t, gs)
		},
		"group with unknown member": func(b Bundle) {
			var gs []Device
			_ = yaml.Unmarshal(b["groups.yaml"], &gs)
			gs[0].Capabilities[0].Members = []string{"01CAPMISSING"}
			b["groups.yaml"] = mustYAML(t, gs)
		},
		"dashboard access for unknown user": func(b Bundle) {
			var ds []Dashboard
			_ = yaml.Unmarshal(b["dashboards.yaml"], &ds)
			ds[0].Access = append(ds[0].Access, Access{UserID: "01USERMISSING", Allowed: true})
			b["dashboards.yaml"] = mustYAML(t, ds)
		},
		"unknown setting": func(b Bundle) {
			b["settings.yaml"] = append(bytes.Clone(b["settings.yaml"]), []byte("no_such_setting: 1\n")...)
		},
		"invalid setting value": func(b Bundle) {
			b["settings.yaml"] = []byte("password_min_length: 3\n")
		},
		"unknown field": func(b Bundle) {
			b["areas.yaml"] = []byte("- id: X\n  name: Y\n  position: 0\n  colour: red\n")
		},
	}
	for name, m := range mutate {
		t.Run(name, func(t *testing.T) {
			b := export(t, f)
			// A valid change next to the broken one: nothing at all is applied.
			var areas []Area
			_ = yaml.Unmarshal(b["areas.yaml"], &areas)
			areas[0].Name = "darf nicht ankommen"
			b["areas.yaml"] = mustYAML(t, areas)
			m(b)
			before := export(t, f)
			_, err := f.svc.Import(ctx, b, ImportOptions{})
			if !errors.Is(err, ErrInvalidImport) {
				t.Fatalf("Import = %v", err)
			}
			after := export(t, f)
			for _, name := range Files {
				if !bytes.Equal(before[name], after[name]) {
					t.Errorf("failed import changed %s", name)
				}
			}
		})
	}
}

func TestImportRefusesOwnAdminChange(t *testing.T) {
	f, _ := seededFixture(t)
	ctx := context.Background()
	b := export(t, f)
	var users []User
	if err := yaml.Unmarshal(b["users.yaml"], &users); err != nil {
		t.Fatal(err)
	}
	users[0].IsAdmin = false // the importing admin themself
	b["users.yaml"] = mustYAML(t, users)
	if _, err := f.svc.Import(ctx, b, ImportOptions{ActorUserID: userAdmin}); !errors.Is(err, ErrInvalidImport) {
		t.Fatalf("own demotion: %v", err)
	}
	users[0].IsAdmin, users[0].Disabled = true, true
	b["users.yaml"] = mustYAML(t, users)
	if _, err := f.svc.Import(ctx, b, ImportOptions{ActorUserID: userAdmin}); !errors.Is(err, ErrInvalidImport) {
		t.Fatalf("own disabling: %v", err)
	}
	// Without an importing user (the CLI) the last active admin is still kept.
	if _, err := f.svc.Import(ctx, b, ImportOptions{}); !errors.Is(err, ErrInvalidImport) {
		t.Fatalf("last admin disabled: %v", err)
	}
	// Someone else may be made admin.
	users[0].Disabled = false
	users[1].IsAdmin = true
	b["users.yaml"] = mustYAML(t, users)
	if _, err := f.svc.Import(ctx, b, ImportOptions{ActorUserID: userAdmin}); err != nil {
		t.Fatal(err)
	}
}

func TestImportNewUserIsDisabledWithoutCredentials(t *testing.T) {
	f, _ := seededFixture(t)
	ctx := context.Background()
	b := export(t, f)
	var users []User
	if err := yaml.Unmarshal(b["users.yaml"], &users); err != nil {
		t.Fatal(err)
	}
	users = append(users, User{ID: "01USERNEW00000000000000000", Username: "berta", DisplayName: "Berta",
		Kind: "person", Locale: "de", IsAdmin: true, Roles: []string{roleGuests}})
	b["users.yaml"] = mustYAML(t, users)
	if _, err := f.svc.Import(ctx, b, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	var pw string
	var disabled bool
	var roles int
	if err := f.db.QueryRow(`SELECT password_hash, disabled, (SELECT COUNT(*) FROM user_roles WHERE user_id = users.id)
		FROM users WHERE id = '01USERNEW00000000000000000'`).Scan(&pw, &disabled, &roles); err != nil {
		t.Fatal(err)
	}
	if pw != "" || !disabled || roles != 1 {
		t.Fatalf("new user: pw=%q disabled=%v roles=%d", pw, disabled, roles)
	}
}

func TestImportPluginConfigKeepsSecrets(t *testing.T) {
	f, box := seededFixture(t)
	ctx := context.Background()
	b := export(t, f)
	var plugins []Plugin
	if err := yaml.Unmarshal(b["plugins.yaml"], &plugins); err != nil {
		t.Fatal(err)
	}
	plugins[0].Config.(map[string]any)["url"] = "http://ha2.local:8123"
	plugins[0].Enabled = false
	b["plugins.yaml"] = mustYAML(t, plugins)
	var reloaded []Change
	f.svc.cfg.OnImported = func(_ context.Context, cs []Change) { reloaded = cs }
	if _, err := f.svc.Import(ctx, b, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := changed(reloaded); fmt.Sprint(got) != "[plugin/hass/update]" {
		t.Fatalf("OnImported got %v", got)
	}
	var cfg, sec string
	var enabled bool
	if err := f.db.QueryRow(`SELECT config_json, secret_fields, enabled FROM plugins WHERE id = 'hass'`).Scan(&cfg, &sec, &enabled); err != nil {
		t.Fatal(err)
	}
	if cfg != `{"options":{"read_only":true},"url":"http://ha2.local:8123"}` || enabled {
		t.Fatalf("config %s enabled=%v", cfg, enabled)
	}
	if n, err := CheckSecrets(ctx, f.db, box); err != nil || n != 0 || !strings.Contains(sec, "/token") {
		t.Fatalf("secret lost: %s %d %v", sec, n, err)
	}
	// A dry run does not call OnImported (nor BeforeImport).
	reloaded = nil
	f.svc.cfg.BeforeImport = func(context.Context) func(context.Context, []Change) {
		t.Error("BeforeImport called for a dry run")
		return nil
	}
	if _, err := f.svc.Import(ctx, b, ImportOptions{DryRun: true}); err != nil || reloaded != nil {
		t.Fatalf("dry run: %v %v", err, reloaded)
	}
	// BeforeImport runs before the import; its func after it, with the changes.
	plugins[0].Enabled = true
	b["plugins.yaml"] = mustYAML(t, plugins)
	var order []string
	f.svc.cfg.OnImported = func(context.Context, []Change) { order = append(order, "imported") }
	f.svc.cfg.BeforeImport = func(context.Context) func(context.Context, []Change) {
		var enabled bool
		if err := f.db.QueryRow(`SELECT enabled FROM plugins WHERE id = 'hass'`).Scan(&enabled); err != nil || enabled {
			t.Errorf("BeforeImport saw enabled=%v %v, want the state before", enabled, err)
		}
		order = append(order, "before")
		return func(_ context.Context, cs []Change) {
			order = append(order, "after "+fmt.Sprint(changed(cs)))
		}
	}
	if _, err := f.svc.Import(ctx, b, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(order); got != "[before imported after [plugin/hass/update]]" {
		t.Fatalf("hook order %s", got)
	}
}

func TestImportSkipsUnwritableTargetDir(t *testing.T) {
	f, _ := seededFixture(t)
	ctx := context.Background()
	target := t.TempDir()
	if err := f.settings.SetJSON(ctx, SettingTargetDir, mustJSONString(target)); err != nil {
		t.Fatal(err)
	}
	b := export(t, f)
	if !strings.Contains(string(b["settings.yaml"]), target) {
		t.Fatalf("settings.yaml %s", b["settings.yaml"])
	}
	// The new server does not have the share.
	b["settings.yaml"] = bytes.ReplaceAll(b["settings.yaml"], []byte(target), []byte("/mnt/not-mounted-here"))
	g := freshInstall(t)
	want := Change{Kind: "setting", ID: SettingTargetDir, Action: ActionSkipped, Reason: ReasonNotWritable}
	for _, dry := range []bool{true, false} {
		changes, err := g.svc.Import(ctx, b, ImportOptions{DryRun: dry})
		if err != nil {
			t.Fatalf("dry=%v: %v", dry, err)
		}
		found := false
		for _, c := range changes {
			if c.Kind == want.Kind && c.ID == want.ID {
				found = c == want
			}
		}
		if !found {
			t.Fatalf("dry=%v: no skip entry in %+v", dry, changes)
		}
		if n := Summarize(changes); n[ActionSkipped] != 1 {
			t.Fatalf("summary %v", n)
		}
	}
	g.settings.Reload()
	if dir, err := g.settings.GetString(ctx, SettingTargetDir); err != nil || dir != "" {
		t.Fatalf("target dir %q %v", dir, err)
	}
	// Other settings arrived; a relative path is still an error.
	if n, _ := g.settings.GetInt(ctx, "password_min_length"); n != 12 {
		t.Fatalf("password_min_length %d", n)
	}
	b["settings.yaml"] = []byte("backup_target_dir: relative/dir\n")
	if _, err := g.svc.Import(ctx, b, ImportOptions{}); !errors.Is(err, ErrInvalidImport) {
		t.Fatalf("relative path: %v", err)
	}
}

// Imported layouts get a revision above the replaced ones: an editor
// still holding the old layout (or "none") gets a conflict instead of
// silently overwriting the import.
func TestImportRaisesLayoutRevisions(t *testing.T) {
	f, _ := seededFixture(t)
	ctx := context.Background()
	b := export(t, f)
	if _, err := f.db.Exec(`UPDATE dashboard_layouts SET revision = 5 WHERE dashboard_id = ? AND form_factor = 'desktop'`, dashHome); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`INSERT INTO dashboard_layout_floor (dashboard_id, form_factor, revision) VALUES (?, 'phone', 3)`, dashHome); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Import(ctx, b, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	revs := map[string]int{}
	rows, err := f.db.Query(`SELECT form_factor, revision FROM dashboard_layouts WHERE dashboard_id = ?`, dashHome)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var ff string
		var rev int
		if err := rows.Scan(&ff, &rev); err != nil {
			t.Fatal(err)
		}
		revs[ff] = rev
	}
	rows.Close()
	if revs["desktop"] != 6 || revs["phone"] != 4 {
		t.Fatalf("revisions %v", revs)
	}
	svc := dashboards.New(f.db)
	l := dashboards.EmptyLayout()
	for ff, stale := range map[dashboards.FormFactor]int{dashboards.FFDesktop: 5, dashboards.FFPhone: 0} {
		if _, err := svc.SetLayout(ctx, dashHome, ff, stale, l, nil); !errors.Is(err, dashboards.ErrLayoutConflict) {
			t.Errorf("%s with stale revision %d: %v", ff, stale, err)
		}
	}
}

// TestFloorDecisionsRoundTrip: floor_manual and the deleted floor names
// survive export and import; an export of an older version (without
// either) still imports, a floor in it counting as decided.
func TestFloorDecisionsRoundTrip(t *testing.T) {
	f, _ := seededFixture(t)
	b := export(t, f)
	g, _ := importInto(t, b, ImportOptions{})
	var manual []string
	rows, err := g.db.Query(`SELECT name FROM areas WHERE floor_manual = 1 ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		manual = append(manual, n)
	}
	rows.Close()
	if fmt.Sprint(manual) != "[Küche]" {
		t.Fatalf("floor_manual after import: %v", manual)
	}
	var deleted string
	if err := g.db.QueryRow(`SELECT group_concat(name) FROM deleted_floor_names`).Scan(&deleted); err != nil || deleted != "Keller" {
		t.Fatalf("deleted floor names: %q %v", deleted, err)
	}

	old := Bundle{"floors.yaml": b["floors.yaml"], "areas.yaml": []byte(`- id: ` + areaLiving + `
  name: Wohnzimmer
  position: 1
  floor_id: 01FLOORGROUND000000000000A
- id: ` + areaKitch + `
  name: Küche
  position: 0
  floor_id: null
`)}
	h, _ := importInto(t, old, ImportOptions{})
	var living, kitchen int
	if err := h.db.QueryRow(`SELECT floor_manual FROM areas WHERE id = ?`, areaLiving).Scan(&living); err != nil {
		t.Fatal(err)
	}
	if err := h.db.QueryRow(`SELECT floor_manual FROM areas WHERE id = ?`, areaKitch).Scan(&kitchen); err != nil {
		t.Fatal(err)
	}
	if living != 1 || kitchen != 0 {
		t.Fatalf("old export: floor_manual %d %d", living, kitchen)
	}
}

const (
	listClean   = "01LISTCLEAN000000000000A"
	listGarden  = "01LISTGARDEN00000000000B"
	taskVacuum  = "01TASKVACUUM00000000000A"
	taskBulbs   = "01TASKBULBS000000000000B"
	taskDone    = "01TASKDONE0000000000000C"
	personAnna  = "01USERCARL00000000000000A" // a user (tasks name users)
	personBen   = "01USERBEN000000000000000B"
	vacuumRule  = `{"freq":"weekly","interval":1,"weekdays":["mo","th"],"mode":"fixed"}`
	taskSeedSQL = `INSERT INTO task_lists (id, name, icon, area_id, person_id, notify_due, notify_overdue_time, created_at, updated_at)
		VALUES (?, 'Putzplan', 'mdi:broom', ?, ?, 1, '', 'x', 'x'), (?, 'Garten', 'mdi:flower', NULL, NULL, 0, '07:30', 'x', 'x')`
)

// seedTasks adds two lists (one with the overdue digest off), access entries
// of a user and a role, a recurring task with rotation, an open and a done
// one-off task; assignee, rotation and list person are users.
func seedTasks(t *testing.T, db *store.DB) {
	t.Helper()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	seedPersons(t, db)
	exec(taskSeedSQL, listClean, areaKitch, personAnna, listGarden)
	exec(`INSERT INTO task_list_access (list_id, user_id, role_id, level) VALUES (?, ?, NULL, 'edit'), (?, NULL, ?, 'view'), (?, NULL, ?, 'complete')`,
		listClean, userAnna, listClean, roleFamily, listGarden, roleGuests)
	exec(`INSERT INTO tasks (id, list_id, title, notes, due_date, due_time, assignee_id, recurrence, rotation, created_at, updated_at)
		VALUES (?, ?, 'Staubsaugen', 'Erst Flur', '2026-11-26', '18:00', ?, ?, ?, 'x', 'x'),
		(?, ?, 'Glühbirnen', '', NULL, NULL, NULL, '', '', 'x', 'x')`,
		taskVacuum, listClean, personBen, vacuumRule, `["`+personBen+`","`+personAnna+`"]`, taskBulbs, listGarden)
	exec(`INSERT INTO tasks (id, list_id, title, notes, due_date, recurrence, rotation, done_at, created_at, updated_at)
		VALUES (?, ?, 'Fertig', '', '2026-11-01', '', '', '2026-11-02T10:00:00.000000000Z', 'x', 'x')`, taskDone, listClean)
}

func seedPersons(t *testing.T, db *store.DB) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO users (id, username, display_name, kind, created_at)
		VALUES (?, 'carl', 'Carl', 'person', 'x'), (?, 'ben', 'Ben', 'person', 'x')`,
		personAnna, personBen); err != nil {
		t.Fatal(err)
	}
}

func TestExportImportTasksRoundTrip(t *testing.T) {
	f, _ := seededFixture(t)
	seedTasks(t, f.db)
	first := export(t, f)
	if strings.Contains(string(first["tasks.yaml"]), "Fertig") {
		t.Errorf("done one-off task exported:\n%s", first["tasks.yaml"])
	}
	if !strings.Contains(string(first["task_lists.yaml"]), `notify_overdue_time: ""`) {
		t.Errorf("digest off not exported as empty string:\n%s", first["task_lists.yaml"])
	}
	g := newFixture(t)
	ctx := context.Background()
	if _, err := g.svc.Import(ctx, first, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	second := export(t, g)
	for _, name := range []string{"task_lists.yaml", "tasks.yaml"} {
		if !bytes.Equal(first[name], second[name]) {
			t.Errorf("%s differs:\n%s\n---\n%s", name, first[name], second[name])
		}
	}
	var digest string
	if err := g.db.QueryRow(`SELECT notify_overdue_time FROM task_lists WHERE id = ?`, listClean).Scan(&digest); err != nil || digest != "" {
		t.Fatalf("digest time %q %v", digest, err)
	}
	// Importing the same again changes nothing.
	changes, err := g.svc.Import(ctx, second, ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range changes {
		if c.Action != ActionUnchanged {
			t.Errorf("second import: %+v", c)
		}
	}
	// An export of an older version has neither file.
	old := Bundle{"roles.yaml": first["roles.yaml"]}
	if _, err := newFixture(t).svc.Import(ctx, old, ImportOptions{}); err != nil {
		t.Fatalf("old export: %v", err)
	}
}

func TestImportTasksMissingPerson(t *testing.T) {
	f, _ := seededFixture(t)
	seedTasks(t, f.db)
	b := export(t, f)
	// The target knows Ben only; Carl (list person, rotation) is a missing
	// user. The list also has an access entry of a user that does not exist
	// there.
	var lists []TaskList
	if err := yaml.Unmarshal(b["task_lists.yaml"], &lists); err != nil {
		t.Fatal(err)
	}
	for i := range lists {
		if lists[i].ID == listClean {
			lists[i].Access = append(lists[i].Access, TaskAccess{UserID: "01USERGONE0000000000000000", Level: "view"})
		}
	}
	b["task_lists.yaml"] = mustYAML(t, lists)
	without := func(drop ...string) Bundle {
		var users []User
		if err := yaml.Unmarshal(b["users.yaml"], &users); err != nil {
			t.Fatal(err)
		}
		users = slices.DeleteFunc(users, func(u User) bool { return slices.Contains(drop, u.ID) })
		c := Bundle{}
		for k, v := range b {
			c[k] = v
		}
		c["users.yaml"] = mustYAML(t, users)
		return c
	}
	g := newFixture(t)
	if _, err := g.svc.Import(context.Background(), without(personAnna), ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	var person sql.NullString
	if err := g.db.QueryRow(`SELECT person_id FROM task_lists WHERE id = ?`, listClean).Scan(&person); err != nil || person.Valid {
		t.Fatalf("list person %v %v", person, err)
	}
	var assignee, rotation string
	if err := g.db.QueryRow(`SELECT COALESCE(assignee_id,''), rotation FROM tasks WHERE id = ?`, taskVacuum).Scan(&assignee, &rotation); err != nil {
		t.Fatal(err)
	}
	if assignee != personBen || rotation != `["`+personBen+`"]` {
		t.Fatalf("assignee %q rotation %q", assignee, rotation)
	}
	// Ben is kept; with no such users at all both go empty.
	h := newFixture(t)
	if _, err := h.svc.Import(context.Background(), without(personAnna, personBen), ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := h.db.QueryRow(`SELECT COALESCE(assignee_id,''), rotation FROM tasks WHERE id = ?`, taskVacuum).Scan(&assignee, &rotation); err != nil {
		t.Fatal(err)
	}
	if assignee != "" || rotation != "" {
		t.Fatalf("assignee %q rotation %q", assignee, rotation)
	}
	// The entry of the missing user was skipped, the others stay.
	var n int
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM task_list_access WHERE list_id = ?`, listClean).Scan(&n); err != nil || n != 2 {
		t.Fatalf("entries %d %v", n, err)
	}
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM task_list_access WHERE list_id = ? AND role_id = ?`, listClean, roleFamily).Scan(&n); err != nil || n != 1 {
		t.Fatalf("role entries %d %v", n, err)
	}
}

func TestImportTasksNormalizesAndRejects(t *testing.T) {
	ctx := context.Background()
	lists := []TaskList{{ID: listClean, Name: "  Putzplan ", Icon: "", NotifyDue: true, NotifyOverdueTime: "18:00"}}
	g := newFixture(t)
	if _, err := g.svc.Import(ctx, Bundle{"task_lists.yaml": mustYAML(t, lists)}, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	var name, icon string
	if err := g.db.QueryRow(`SELECT name, icon FROM task_lists WHERE id = ?`, listClean).Scan(&name, &icon); err != nil {
		t.Fatal(err)
	}
	if name != "Putzplan" || icon != tasks.DefaultIcon {
		t.Fatalf("name %q icon %q", name, icon)
	}
	lists[0].Icon = strings.Repeat("x", 101)
	if _, err := newFixture(t).svc.Import(ctx, Bundle{"task_lists.yaml": mustYAML(t, lists)}, ImportOptions{}); !errors.Is(err, ErrInvalidImport) {
		t.Fatalf("long icon: %v", err)
	}
	lists[0].Icon = ""
	for name, bad := range map[string]Task{
		"unknown list": {ID: taskBulbs, ListID: "nope", Title: "A"},
		"bad rule":     {ID: taskBulbs, ListID: listClean, Title: "A", DueDate: "2026-11-26", Recurrence: &TaskRule{Freq: "weekly", Interval: 0, Mode: "fixed"}},
	} {
		h := newFixture(t)
		b := Bundle{"task_lists.yaml": mustYAML(t, lists), "tasks.yaml": mustYAML(t, []Task{bad})}
		_, err := h.svc.Import(ctx, b, ImportOptions{})
		if !errors.Is(err, ErrInvalidImport) || !strings.Contains(err.Error(), `task "`+taskBulbs+`"`) {
			t.Fatalf("%s: %v", name, err)
		}
		var n int
		if err := h.db.QueryRow(`SELECT COUNT(*) FROM task_lists`).Scan(&n); err != nil || n != 0 {
			t.Fatalf("%s: lists applied: %d %v", name, n, err)
		}
	}
}

func TestImportTasksRejectsRepeatedAccessAndLongRotation(t *testing.T) {
	ctx := context.Background()
	for name, l := range map[string]TaskList{
		"user twice": {ID: listClean, Name: "Putzplan", Access: []TaskAccess{{UserID: "u1", Level: "view"}, {UserID: "u1", Level: "edit"}}},
		"role twice": {ID: listClean, Name: "Putzplan", Access: []TaskAccess{{RoleID: "r1", Level: "view"}, {RoleID: "r1", Level: "view"}}},
	} {
		g := newFixture(t)
		_, err := g.svc.Import(ctx, Bundle{"task_lists.yaml": mustYAML(t, []TaskList{l})}, ImportOptions{})
		if !errors.Is(err, ErrInvalidImport) || !strings.Contains(err.Error(), "repeated") {
			t.Fatalf("%s: %v", name, err)
		}
	}
	rotation := make([]string, tasks.MaxRotation+1)
	for i := range rotation {
		rotation[i] = fmt.Sprintf("p%d", i)
	}
	b := Bundle{
		"task_lists.yaml": mustYAML(t, []TaskList{{ID: listClean, Name: "Putzplan"}}),
		"tasks.yaml": mustYAML(t, []Task{{ID: taskBulbs, ListID: listClean, Title: "A", DueDate: "2026-11-26",
			Recurrence: &TaskRule{Freq: "daily", Interval: 1, Mode: "fixed"}, Rotation: rotation}}),
	}
	if _, err := newFixture(t).svc.Import(ctx, b, ImportOptions{}); !errors.Is(err, ErrInvalidImport) || !strings.Contains(err.Error(), "rotation") {
		t.Fatalf("long rotation: %v", err)
	}
}

// TestDashboardBackgroundRoundTrip: the background setting travels in
// dashboards.yaml; the image does not, so an imported "image" without a
// file on the target becomes "none" (with a file it stays).
func TestDashboardBackgroundRoundTrip(t *testing.T) {
	f, _ := seededFixture(t)
	ctx := context.Background()
	set := func(bg string) {
		if _, err := f.db.Exec(`UPDATE dashboards SET background = ? WHERE id = ?`, bg, dashHome); err != nil {
			t.Fatal(err)
		}
	}
	read := func(g *fixture) string {
		var bg string
		if err := g.db.QueryRow(`SELECT background FROM dashboards WHERE id = ?`, dashHome).Scan(&bg); err != nil {
			t.Fatal(err)
		}
		return bg
	}

	set(`{"kind":"preset","preset":"forest"}`)
	b := export(t, f)
	if !bytes.Contains(b["dashboards.yaml"], []byte("forest")) {
		t.Fatalf("background missing:\n%s", b["dashboards.yaml"])
	}
	g := freshInstall(t)
	if _, err := g.svc.Import(ctx, b, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := read(g); got != `{"kind":"preset","preset":"forest"}` {
		t.Fatalf("preset: %s", got)
	}

	set(`{"kind":"image","dim":60}`)
	b = export(t, f)
	g = freshInstall(t)
	if _, err := g.svc.Import(ctx, b, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := read(g); got != `{"kind":"none"}` {
		t.Fatalf("image without file: %s", got)
	}
	g = freshInstall(t)
	dir := g.layout.DashboardBackgrounds()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, dashHome), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := g.svc.Import(ctx, b, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := read(g); got != `{"kind":"image","dim":60}` {
		t.Fatalf("image with file: %s", got)
	}

	// Older backups have no background; an unknown preset is refused.
	var ds []Dashboard
	if err := yaml.Unmarshal(b["dashboards.yaml"], &ds); err != nil {
		t.Fatal(err)
	}
	for i := range ds {
		ds[i].Background = Background{}
	}
	g = freshInstall(t)
	if _, err := g.svc.Import(ctx, b, ImportOptions{}); err != nil { // users and roles for the access lists
		t.Fatal(err)
	}
	if _, err := g.svc.Import(ctx, Bundle{"dashboards.yaml": mustYAML(t, ds)}, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := read(g); got != `{"kind":"none"}` {
		t.Fatalf("no entry: %s", got)
	}
	for i := range ds {
		ds[i].Background = Background{Kind: "preset", Preset: "neon"}
	}
	if _, err := g.svc.Import(ctx, Bundle{"dashboards.yaml": mustYAML(t, ds)}, ImportOptions{}); !errors.Is(err, ErrInvalidImport) {
		t.Fatalf("bad preset: %v", err)
	}
}

func TestDashboardFillGapsRoundTrip(t *testing.T) {
	f, _ := seededFixture(t)
	ctx := context.Background()
	read := func(g *fixture) bool {
		var v int
		if err := g.db.QueryRow(`SELECT fill_gaps FROM dashboards WHERE id = ?`, dashHome).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v != 0
	}
	if _, err := f.db.Exec(`UPDATE dashboards SET fill_gaps = 0 WHERE id = ?`, dashHome); err != nil {
		t.Fatal(err)
	}
	b := export(t, f)
	g := freshInstall(t)
	if _, err := g.svc.Import(ctx, b, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	if read(g) {
		t.Fatal("fill_gaps=false lost in the round trip")
	}

	// An older backup has no entry: the dashboard is "on" again.
	var ds []Dashboard
	if err := yaml.Unmarshal(b["dashboards.yaml"], &ds); err != nil {
		t.Fatal(err)
	}
	for i := range ds {
		ds[i].FillGaps = nil
	}
	if _, err := g.svc.Import(ctx, Bundle{"dashboards.yaml": mustYAML(t, ds)}, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	if !read(g) {
		t.Fatal("missing fill_gaps should import as on")
	}
}

const (
	calSrcCaldav = "01CALSRCCALDAV000000000A"
	calSrcICS    = "01CALSRCICS00000000000B"
	calFamily    = "01CALFAMILY00000000000A"
	calWork      = "01CALWORK0000000000000B"
	calHolidays  = "01CALHOLIDAYS00000000C"
	calPassword  = "geheim-kalender-passwort"
)

// seedCalendars adds a CalDAV source with a sealed password and two
// calendars (access of a user and a role) and an ICS source with one.
func seedCalendars(t *testing.T, f *fixture) (sealed string) {
	t.Helper()
	sealed, err := f.box.Seal([]byte(calPassword))
	if err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := f.db.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO calendar_sources (id, kind, name, url, username, secret, interval_min, last_sync_at, last_error, created_at, updated_at)
		VALUES (?, 'caldav', 'Nextcloud', 'https://cloud.example/dav', 'anna', ?, 30, 'x', '', 'x', 'x'),
		(?, 'ics', 'Feiertage', 'https://example.org/feiertage.ics', '', '', 60, 'x', '', 'x', 'x')`,
		calSrcCaldav, sealed, calSrcICS)
	exec(`INSERT INTO calendars (id, source_id, remote_url, name, color, writable, ctag, created_at, updated_at) VALUES
		(?, ?, 'https://cloud.example/dav/family/', 'Familie', '#3366cc', 1, 'ctag-1', 'x', 'x'),
		(?, ?, 'https://cloud.example/dav/work/', 'Arbeit', '', 0, 'ctag-2', 'x', 'x'),
		(?, ?, 'https://example.org/feiertage.ics', 'Feiertage', '#ff0000', 0, 'ctag-3', 'x', 'x')`,
		calFamily, calSrcCaldav, calWork, calSrcCaldav, calHolidays, calSrcICS)
	exec(`INSERT INTO calendar_access (calendar_id, user_id, role_id, level) VALUES (?, ?, NULL, 'edit'), (?, NULL, ?, 'view')`,
		calFamily, userAnna, calFamily, roleFamily)
	return sealed
}

func TestExportOmitsCalendarSecret(t *testing.T) {
	f, _ := seededFixture(t)
	sealed := seedCalendars(t, f)
	raw := string(export(t, f)["calendars.yaml"])
	for _, bad := range []string{calPassword, sealed, "secret", "ctag", "last_sync", "last_error"} {
		if strings.Contains(raw, bad) {
			t.Errorf("calendars.yaml contains %q:\n%s", bad, raw)
		}
	}
	if !strings.Contains(raw, "Nextcloud") || !strings.Contains(raw, "Familie") {
		t.Errorf("calendars.yaml incomplete:\n%s", raw)
	}
}

func TestCalendarRoundTrip(t *testing.T) {
	f, _ := seededFixture(t)
	seedCalendars(t, f)
	first := export(t, f)
	g := newFixture(t)
	ctx := context.Background()
	if _, err := g.svc.Import(ctx, first, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	second := export(t, g)
	if !bytes.Equal(first["calendars.yaml"], second["calendars.yaml"]) {
		t.Errorf("calendars.yaml differs:\n%s\n---\n%s", first["calendars.yaml"], second["calendars.yaml"])
	}
	var secret, lastErr string
	if err := g.db.QueryRow(`SELECT secret, last_error FROM calendar_sources WHERE id = ?`, calSrcCaldav).Scan(&secret, &lastErr); err != nil {
		t.Fatal(err)
	}
	if secret != "" || lastErr != "secret_missing" {
		t.Fatalf("new source: secret %q last_error %q", secret, lastErr)
	}
	var n int
	if err := g.db.QueryRow(`SELECT COUNT(*) FROM calendar_access WHERE calendar_id = ?`, calFamily).Scan(&n); err != nil || n != 2 {
		t.Fatalf("access entries %d %v", n, err)
	}
	// Importing the same again changes nothing.
	changes, err := g.svc.Import(ctx, second, ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range changes {
		if (c.Kind == "calendar_source" || c.Kind == "calendar") && c.Action != ActionUnchanged {
			t.Errorf("second import: %+v", c)
		}
	}
}

func TestImportChangedURLDropsSecret(t *testing.T) {
	f, _ := seededFixture(t)
	sealed := seedCalendars(t, f)
	ctx := context.Background()
	b := export(t, f)
	var srcs []CalendarSource
	if err := yaml.Unmarshal(b["calendars.yaml"], &srcs); err != nil {
		t.Fatal(err)
	}
	read := func() (secret, lastErr, ctag string) {
		t.Helper()
		if err := f.db.QueryRow(`SELECT secret, last_error FROM calendar_sources WHERE id = ?`, calSrcCaldav).Scan(&secret, &lastErr); err != nil {
			t.Fatal(err)
		}
		if err := f.db.QueryRow(`SELECT ctag FROM calendars WHERE id = ?`, calFamily).Scan(&ctag); err != nil {
			t.Fatal(err)
		}
		return
	}
	// Unchanged url and username keep the secret and the ctags.
	if _, err := f.svc.Import(ctx, Bundle{"calendars.yaml": mustYAML(t, srcs)}, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	if secret, lastErr, ctag := read(); secret != sealed || lastErr != "" || ctag != "ctag-1" {
		t.Fatalf("unchanged: %q %q %q", secret, lastErr, ctag)
	}
	for i := range srcs {
		if srcs[i].ID == calSrcCaldav {
			srcs[i].URL = "https://other.example/dav"
		}
	}
	if _, err := f.svc.Import(ctx, Bundle{"calendars.yaml": mustYAML(t, srcs)}, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	if secret, lastErr, ctag := read(); secret != "" || lastErr != "secret_missing" || ctag != "" {
		t.Fatalf("changed url: %q %q %q", secret, lastErr, ctag)
	}
}

// A calendar whose remote_url changes (same source, same host) loses its
// stored change tag: it belongs to the old collection.
func TestImportChangedCalendarURLResetsCTag(t *testing.T) {
	f, _ := seededFixture(t)
	seedCalendars(t, f)
	b := export(t, f)
	var srcs []CalendarSource
	if err := yaml.Unmarshal(b["calendars.yaml"], &srcs); err != nil {
		t.Fatal(err)
	}
	for i := range srcs {
		for j := range srcs[i].Calendars {
			if srcs[i].Calendars[j].ID == calFamily {
				srcs[i].Calendars[j].RemoteURL = "https://cloud.example/dav/familie-neu/"
			}
		}
	}
	if _, err := f.svc.Import(context.Background(), Bundle{"calendars.yaml": mustYAML(t, srcs)}, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	ctag := func(id string) string {
		t.Helper()
		var c string
		if err := f.db.QueryRow(`SELECT ctag FROM calendars WHERE id = ?`, id).Scan(&c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	if got := ctag(calFamily); got != "" {
		t.Errorf("moved calendar ctag = %q, want empty", got)
	}
	if got := ctag(calWork); got != "ctag-2" {
		t.Errorf("unchanged calendar ctag = %q, want ctag-2", got)
	}
}

// A calendar URL moved to (or added on) another host than the source URL
// clears the stored password: the file must not steer it to a foreign host.
func TestImportForeignCalendarHostDropsSecret(t *testing.T) {
	f, _ := seededFixture(t)
	sealed := seedCalendars(t, f)
	ctx := context.Background()
	b := export(t, f)
	var srcs []CalendarSource
	if err := yaml.Unmarshal(b["calendars.yaml"], &srcs); err != nil {
		t.Fatal(err)
	}
	secret := func() (string, string) {
		t.Helper()
		var s, e string
		if err := f.db.QueryRow(`SELECT secret, last_error FROM calendar_sources WHERE id = ?`, calSrcCaldav).Scan(&s, &e); err != nil {
			t.Fatal(err)
		}
		return s, e
	}
	set := func(mod func(*CalendarSource)) {
		t.Helper()
		for i := range srcs {
			if srcs[i].ID == calSrcCaldav {
				mod(&srcs[i])
			}
		}
		if _, err := f.svc.Import(ctx, Bundle{"calendars.yaml": mustYAML(t, srcs)}, ImportOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	// Another path on the same host (case and default port differ) keeps it.
	set(func(s *CalendarSource) {
		for i := range s.Calendars {
			if s.Calendars[i].ID == calFamily {
				s.Calendars[i].RemoteURL = "https://Cloud.Example:443/dav/familie/"
			}
		}
	})
	if s, e := secret(); s != sealed || e != "" {
		t.Fatalf("same host: %q %q", s, e)
	}
	// Moved to a foreign host: gone.
	set(func(s *CalendarSource) {
		for i := range s.Calendars {
			if s.Calendars[i].ID == calFamily {
				s.Calendars[i].RemoteURL = "https://evil.example/loot/"
			}
		}
	})
	if s, e := secret(); s != "" || e != "secret_missing" {
		t.Fatalf("moved to a foreign host: %q %q", s, e)
	}
	// A new calendar on a foreign host does the same.
	if _, err := f.db.Exec(`UPDATE calendar_sources SET secret = ?, last_error = '' WHERE id = ?`, sealed, calSrcCaldav); err != nil {
		t.Fatal(err)
	}
	set(func(s *CalendarSource) {
		s.Calendars = append(s.Calendars, Calendar{ID: "01NEWCALENDAR0000000000000", RemoteURL: "http://evil.example:8080/x/", Name: "Neu"})
	})
	if s, e := secret(); s != "" || e != "secret_missing" {
		t.Fatalf("new foreign calendar: %q %q", s, e)
	}
}

// An ICS calendar's remote_url is its source URL: a file pointing an
// existing ICS source's calendar elsewhere (where FetchICS would send the
// source's password) is refused and changes nothing.
func TestImportICSCalendarMustUseSourceURL(t *testing.T) {
	f, _ := seededFixture(t)
	seedCalendars(t, f)
	if _, err := f.db.Exec(`UPDATE calendar_sources SET username = 'u', secret = 'sealed' WHERE id = ?`, calSrcICS); err != nil {
		t.Fatal(err)
	}
	for name, remote := range map[string]string{"foreign host": "https://evil.example/x.ics",
		"other path": "https://example.org/other.ics"} {
		src := calSrc(calSrcICS, "ics", "https://example.org/feiertage.ics", calOf(calHolidays, remote))
		_, err := f.svc.Import(context.Background(), Bundle{"calendars.yaml": mustYAML(t, []CalendarSource{src})}, ImportOptions{})
		if !errors.Is(err, ErrInvalidImport) {
			t.Errorf("%s: err %v, want ErrInvalidImport", name, err)
		}
	}
	var remote, secret string
	if err := f.db.QueryRow(`SELECT c.remote_url, s.secret FROM calendars c JOIN calendar_sources s ON s.id = c.source_id
		WHERE c.id = ?`, calHolidays).Scan(&remote, &secret); err != nil {
		t.Fatal(err)
	}
	if remote != "https://example.org/feiertage.ics" || secret != "sealed" {
		t.Fatalf("after refused imports: %q %q", remote, secret)
	}
}

func calSrc(id, kind, url string, cals ...Calendar) CalendarSource {
	return CalendarSource{ID: id, Kind: kind, Name: "Quelle", URL: url, IntervalMin: 15, Calendars: cals}
}

func calOf(id, remote string) Calendar {
	return Calendar{ID: id, RemoteURL: remote, Name: "Kal"}
}

func TestImportCalendarRejectsInvalid(t *testing.T) {
	ok := "https://cloud.example/dav"
	cal := func() Calendar { return calOf(calFamily, "https://cloud.example/dav/f/") }
	mod := func(f func(*CalendarSource)) CalendarSource {
		s := calSrc(calSrcCaldav, "caldav", ok, cal())
		f(&s)
		return s
	}
	cases := map[string]CalendarSource{
		"javascript url":   mod(func(s *CalendarSource) { s.URL = "javascript:alert(1)" }),
		"file url":         mod(func(s *CalendarSource) { s.URL = "file:///etc/passwd" }),
		"userinfo":         mod(func(s *CalendarSource) { s.URL = "https://u:p@cloud.example/dav" }),
		"webcal on caldav": mod(func(s *CalendarSource) { s.URL = "webcal://cloud.example/x.ics" }),
		"empty host":       mod(func(s *CalendarSource) { s.URL = "https:///dav" }),
		"remote file":      mod(func(s *CalendarSource) { s.Calendars[0].RemoteURL = "file:///etc/passwd" }),
		"remote webcal":    mod(func(s *CalendarSource) { s.Calendars[0].RemoteURL = "webcal://x.example/a.ics" }),
		"bad kind":         mod(func(s *CalendarSource) { s.Kind = "exchange" }),
		"interval low":     mod(func(s *CalendarSource) { s.IntervalMin = 1 }),
		"interval high":    mod(func(s *CalendarSource) { s.IntervalMin = 100000 }),
		"bad colour":       mod(func(s *CalendarSource) { s.Calendars[0].Color = "red" }),
		"access both": mod(func(s *CalendarSource) {
			s.Calendars[0].Access = []CalendarAccess{{UserID: userAnna, RoleID: roleFamily, Level: "view"}}
		}),
		"access neither": mod(func(s *CalendarSource) { s.Calendars[0].Access = []CalendarAccess{{Level: "view"}} }),
		"access repeated": mod(func(s *CalendarSource) {
			s.Calendars[0].Access = []CalendarAccess{{UserID: userAnna, Level: "view"}, {UserID: userAnna, Level: "edit"}}
		}),
		"access level": mod(func(s *CalendarSource) {
			s.Calendars[0].Access = []CalendarAccess{{UserID: userAnna, Level: "complete"}}
		}),
	}
	for name, s := range cases {
		f, _ := seededFixture(t)
		_, err := f.svc.Import(context.Background(), Bundle{"calendars.yaml": mustYAML(t, []CalendarSource{s})}, ImportOptions{})
		if !errors.Is(err, ErrInvalidImport) {
			t.Errorf("%s: err %v, want ErrInvalidImport", name, err)
		}
	}
	// Webcal is fine for ICS.
	f, _ := seededFixture(t)
	s := calSrc(calSrcICS, "ics", "webcal://x.example/a.ics", calOf(calHolidays, "webcal://x.example/a.ics"))
	if _, err := f.svc.Import(context.Background(), Bundle{"calendars.yaml": mustYAML(t, []CalendarSource{s})}, ImportOptions{}); err != nil {
		t.Fatalf("webcal ics: %v", err)
	}
}

func TestImportCalendarLimits(t *testing.T) {
	ctx := context.Background()
	f, _ := seededFixture(t)
	var srcs []CalendarSource
	for i := 0; i <= calendar.MaxSources; i++ {
		srcs = append(srcs, calSrc(fmt.Sprintf("01SRC%020d", i), "ics", "https://x.example/a.ics"))
	}
	if _, err := f.svc.Import(ctx, Bundle{"calendars.yaml": mustYAML(t, srcs)}, ImportOptions{}); !errors.Is(err, ErrInvalidImport) {
		t.Fatalf("21 sources: %v", err)
	}
	var n int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM calendar_sources`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("not rolled back: %d %v", n, err)
	}
	// Existing rows plus new ones exceeding the calendar limit.
	seedCalendars(t, f)
	var cals []Calendar
	for i := 0; i < calendar.MaxCalendars; i++ {
		cals = append(cals, calOf(fmt.Sprintf("01CAL%020d", i), fmt.Sprintf("https://x.example/%d.ics", i)))
	}
	s := calSrc("01SRCNEW0000000000000000", "ics", "https://x.example/a.ics", cals...)
	if _, err := f.svc.Import(ctx, Bundle{"calendars.yaml": mustYAML(t, []CalendarSource{s})}, ImportOptions{}); !errors.Is(err, ErrInvalidImport) {
		t.Fatalf("calendar limit: %v", err)
	}
}

func TestImportChangedKindDropsSecretAndNoReparent(t *testing.T) {
	ctx := context.Background()
	f, _ := seededFixture(t)
	seedCalendars(t, f)
	var srcs []CalendarSource
	if err := yaml.Unmarshal(export(t, f)["calendars.yaml"], &srcs); err != nil {
		t.Fatal(err)
	}
	// Moving a calendar to another source is refused.
	moved := []CalendarSource{srcs[0], srcs[1]}
	moved[1].Calendars = append(moved[1].Calendars, Calendar{ID: calFamily, RemoteURL: "https://x.example/m.ics", Name: "M"})
	if _, err := f.svc.Import(ctx, Bundle{"calendars.yaml": mustYAML(t, moved)}, ImportOptions{}); !errors.Is(err, ErrInvalidImport) {
		t.Fatalf("reparent: %v", err)
	}
	for i := range srcs {
		if srcs[i].ID == calSrcCaldav {
			// An ICS calendar's remote_url must be the source URL.
			srcs[i].Kind = "ics"
			srcs[i].Calendars = []Calendar{{ID: calFamily, RemoteURL: srcs[i].URL, Name: "Familie"}}
		}
	}
	if _, err := f.svc.Import(ctx, Bundle{"calendars.yaml": mustYAML(t, srcs)}, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	var secret, lastErr, ctag string
	if err := f.db.QueryRow(`SELECT secret, last_error FROM calendar_sources WHERE id = ?`, calSrcCaldav).Scan(&secret, &lastErr); err != nil {
		t.Fatal(err)
	}
	if err := f.db.QueryRow(`SELECT ctag FROM calendars WHERE id = ?`, calFamily).Scan(&ctag); err != nil {
		t.Fatal(err)
	}
	if secret != "" || lastErr != "secret_missing" || ctag != "" {
		t.Fatalf("kind change: %q %q %q", secret, lastErr, ctag)
	}
}
