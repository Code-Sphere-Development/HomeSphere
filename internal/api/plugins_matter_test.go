package api

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"smarthome/internal/devices"
	"smarthome/internal/plugins"
	"smarthome/internal/policy"
)

var matterSrc = filepath.Join("..", "..", "plugins", "matter")

// matterManifest loads the real plugins/matter/plugin.yaml (with a stand-in
// for dist/main.js, which make matter builds).
func matterManifest(t *testing.T) plugins.Manifest {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(matterSrc)); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "dist"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "dist", "main.js"), []byte("export {};\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := plugins.LoadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// TestMatterManifestValid: runtime node with dist/main.js, the page and all
// actions admin-only, the UI scripts only import files that exist, use no
// innerHTML and only texts that exist in German and English.
func TestMatterManifestValid(t *testing.T) {
	m := matterManifest(t)
	if m.ID != "matter" || !m.Builtin || m.Runtime != plugins.RuntimeNode || m.Executable != "dist/main.js" || len(m.Needs) != 0 {
		t.Errorf("manifest = %+v", m)
	}
	// The overview and the pairing page (opened in the "Gerät hinzufügen" dialog).
	wantPages := map[string]string{"matter": "matter-page", "pair": "matter-pair-page"}
	if len(m.UI.Pages) != len(wantPages) {
		t.Errorf("pages = %+v", m.UI.Pages)
	}
	for _, pg := range m.UI.Pages {
		if wantPages[pg.ID] != pg.Element || pg.Script != "ui/matter-page.js" || pg.Min != plugins.MinAdmin || pg.Title["de"] == "" || pg.Title["en"] == "" {
			t.Errorf("page %+v", pg)
		}
	}
	if m.UI.AddDevice == nil || m.UI.AddDevice.Page != "pair" {
		t.Errorf("add_device = %+v", m.UI.AddDevice)
	}
	var ids []string
	for _, a := range m.UI.Actions {
		ids = append(ids, a.ID)
		if a.Min != plugins.MinAdmin {
			t.Errorf("action %s: min %q, want admin", a.ID, a.Min)
		}
	}
	for _, want := range []string{"commission", "commission_status", "decommission", "open_commissioning_window", "list_nodes", "interview", "takeover_candidates"} {
		if !slices.Contains(ids, want) {
			t.Errorf("action %s missing (have %v)", want, ids)
		}
	}

	texts := map[string]map[string]string{}
	for _, lang := range []string{"de", "en"} {
		b, err := os.ReadFile(filepath.Join(matterSrc, "i18n", lang+".json"))
		if err != nil {
			t.Fatal(err)
		}
		tx := map[string]string{}
		if err := json.Unmarshal(b, &tx); err != nil {
			t.Fatal(err)
		}
		texts[lang] = tx
	}
	for k := range texts["de"] {
		if texts["en"][k] == "" {
			t.Errorf("no English text for %s", k)
		}
	}
	files, err := filepath.Glob(filepath.Join(matterSrc, "ui", "*.js"))
	if err != nil || len(files) == 0 {
		t.Fatalf("ui files: %v %v", files, err)
	}
	importRE := regexp.MustCompile(`from '\./([^']+)'`)
	keyRE := regexp.MustCompile("['`](matter\\.[A-Za-z0-9_.]*[A-Za-z0-9_])['`]")
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range importRE.FindAllStringSubmatch(string(b), -1) {
			if _, err := os.Stat(filepath.Join(matterSrc, "ui", imp[1])); err != nil {
				t.Errorf("%s imports a missing file: %v", filepath.Base(f), err)
			}
		}
		for _, k := range keyRE.FindAllStringSubmatch(string(b), -1) {
			for lang, tx := range texts {
				if tx[k[1]] == "" {
					t.Errorf("%s uses %s: no %s text", filepath.Base(f), k[1], lang)
				}
			}
		}
		if strings.Contains(string(b), "innerHTML") {
			t.Errorf("%s uses innerHTML", filepath.Base(f))
		}
	}
	// Error codes of the plugin the page translates (matter.err.<code>).
	for _, code := range []string{"invalid_code", "wrong_code", "not_found", "commission_failed", "busy", "unreachable", "unknown_node", "decommission_failed", "unavailable"} {
		for lang, tx := range texts {
			if tx["matter.err."+code] == "" {
				t.Errorf("no %s text for matter.err.%s", lang, code)
			}
		}
	}
}

// TestMatterActionsAdminOnly: with the real manifest, a user with control on
// a Matter device may neither run a management action nor load the page
// script; an administrator may (Review Focus 4).
func TestMatterActionsAdminOnly(t *testing.T) {
	e := newEnv(t)
	man := matterManifest(t)
	e.plugins.addPlugin(plugins.PluginStatus{ID: "matter", Name: man.Name, Manifest: man})
	e.plugins.assets["matter/ui/matter-page.js"] = "export {}"
	admin, _ := e.signedIn("admin", true)
	user, uid := e.signedIn("anna", false)

	d := devices.PluginDevice{ExternalID: "7", Name: "Lock", Identifiers: []devices.Identifier{{Kind: devices.IDSerial, Value: "SN7"}},
		Capabilities: []devices.PluginCapability{capOf("7/1/lock", "1_lock", devices.CapLock)}}
	if err := e.devices.UpsertFromPlugin(context.Background(), "matter", d); err != nil {
		t.Fatal(err)
	}
	var devID string
	if err := e.db.QueryRow(`SELECT device_id FROM plugin_devices WHERE plugin_id='matter' AND external_device_id='7'`).Scan(&devID); err != nil {
		t.Fatal(err)
	}
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetDevice, TargetID: devID, Level: policy.LevelControl})

	for _, action := range []string{"commission", "commission_status", "decommission", "open_commissioning_window", "list_nodes", "interview", "takeover_candidates"} {
		if r := user.do("POST", "/api/v1/plugins/matter/actions/"+action, map[string]any{"node_id": "7", "code": "34970112332"}); r.status != 403 {
			t.Errorf("%s as control user: %d %s", action, r.status, r.raw)
		}
	}
	if n := len(e.plugins.actions); n != 0 {
		t.Fatalf("the plugin received %v", e.plugins.actions)
	}
	if r := user.do("GET", "/api/v1/plugins/matter/manifest-ui", nil); r.status != 404 {
		t.Fatalf("control user manifest-ui: %d %s", r.status, r.raw)
	}
	if r := user.do("GET", "/api/v1/plugins/matter/assets/ui/matter-page.js", nil); r.status != 404 {
		t.Fatalf("page script for control user: %d", r.status)
	}

	if r := admin.do("POST", "/api/v1/plugins/matter/actions/list_nodes", map[string]any{}); r.status != 200 {
		t.Fatalf("list_nodes as admin: %d %s", r.status, r.raw)
	}
	if r := admin.do("GET", "/api/v1/plugins/matter/assets/ui/matter-page.js", nil); r.status != 200 {
		t.Fatalf("page script for admin: %d", r.status)
	}
}
