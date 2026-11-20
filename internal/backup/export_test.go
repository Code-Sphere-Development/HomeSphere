package backup

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"smarthome/internal/identity"
	"smarthome/internal/secrets"
	"smarthome/internal/store"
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
	exec(`INSERT INTO areas (id, name, position, created_at) VALUES (?, 'Wohnzimmer', 1, 'x'), (?, 'Küche', 0, 'x')`,
		areaLiving, areaKitch)
	exec(`INSERT INTO devices (id, name, area_id, manufacturer, model, category, area_from_import, created_at)
		VALUES (?, 'Haustür', ?, 'Nuki', 'Smart Lock 4', 'lock', 0, 'x'), (?, 'Stehlampe', ?, 'IKEA', 'TRADFRI', 'light', 1, 'x')`,
		devLock, areaLiving, devLamp, areaKitch)
	exec(`INSERT INTO capabilities (id, device_id, key, name, type, display_override, security_relevant, confirms_state,
		require_pin, expected_offline, offline_windows, stale_after_seconds, attributes, position)
		VALUES (?, ?, 'lock', 'Schloss', 'lock', '', 1, 1, 1, 0, '[]', NULL, '{}', 0),
		       (?, ?, 'light', 'Licht', 'light', 'switch', 0, 0, 0, 1, '[{"from":"22:00","to":"06:00"}]', 600,
		        '{"min_mireds":153,"max_mireds":500,"effects":["blink"]}', 0)`,
		capLock, devLock, capLamp, devLamp)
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
	exec(`INSERT INTO dashboard_layouts VALUES (?, 'phone', '{"widgets":[{"type":"tile","capability_id":"`+capLamp+`","w":2}],"columns":4}'),
		(?, 'desktop', '{"columns":12,"widgets":[]}')`, dashHome, dashHome)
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

func TestExportImportRoundTrip(t *testing.T) {
	f, _ := seededFixture(t)
	first := export(t, f)
	g, changes := importInto(t, first, ImportOptions{})
	for _, c := range changes {
		if c.Action != ActionCreate {
			t.Errorf("into an empty database: %+v", c)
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
	// Users arrive disabled (they have no password yet); otherwise equal.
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
	if fmt.Sprintf("%+v", want) != fmt.Sprintf("%+v", got) {
		t.Errorf("users:\n%+v\n%+v", want, got)
	}
	// Importing the same again changes nothing.
	changes, err := g.svc.Import(context.Background(), second, ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range changes {
		if c.Action != ActionUnchanged {
			t.Errorf("second import: %+v", c)
		}
	}
	// The imported capability state is not part of it, but a state row
	// exists for every imported capability (the registry expects one).
	var n int
	if err := g.db.QueryRow(`SELECT COUNT(*) FROM capabilities c LEFT JOIN capability_state s ON s.capability_id = c.id
		WHERE s.capability_id IS NULL`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("capabilities without state: %d %v", n, err)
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
	// A dry run does not call OnImported.
	reloaded = nil
	if _, err := f.svc.Import(ctx, b, ImportOptions{DryRun: true}); err != nil || reloaded != nil {
		t.Fatalf("dry run: %v %v", err, reloaded)
	}
}
