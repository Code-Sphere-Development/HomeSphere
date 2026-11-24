package api

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"smarthome/internal/devices"
	"smarthome/internal/plugins"
)

const haImportPath = "/api/v1/admin/ha-import/automations"

// haFixtures loads the HA bridge plugin's synthetic automation fixtures as
// list_automations returns them (see internal/automations/haimport/testdata/automations/README.md).
func haFixtures(t *testing.T) json.RawMessage {
	t.Helper()
	dir := filepath.Join("..", "automations", "haimport", "testdata")
	var states []struct {
		EntityID   string         `json:"entity_id"`
		State      string         `json:"state"`
		Attributes map[string]any `json:"attributes"`
	}
	b, err := os.ReadFile(filepath.Join(dir, "states_automations.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &states); err != nil {
		t.Fatal(err)
	}
	var list []map[string]any
	for _, s := range states {
		id, _ := s.Attributes["id"].(string)
		a := map[string]any{"id": id, "entity_id": s.EntityID, "alias": s.Attributes["friendly_name"], "enabled": s.State == "on"}
		if id == "" {
			a["error"] = "no_id"
		} else {
			cfg, err := os.ReadFile(filepath.Join(dir, "automations", id+".json"))
			if err != nil {
				t.Fatal(err)
			}
			a["config"] = json.RawMessage(cfg)
		}
		list = append(list, a)
	}
	out, _ := json.Marshal(map[string]any{"automations": list})
	return out
}

// haEnv is an environment with a running hass plugin whose devices carry the
// entities of the fixtures and whose list_automations returns the fixtures.
func haEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv(t)
	e.plugins.addPlugin(plugins.PluginStatus{ID: "hass", Enabled: true, Status: plugins.StatusReady,
		Name: plugins.LocalizedText{"de": "Home Assistant", "en": "Home Assistant"}})
	e.plugins.mu.Lock()
	e.plugins.actionResult = haFixtures(t)
	e.plugins.mu.Unlock()
	caps := map[string]devices.CapType{
		"binary_sensor.iphone_zuhause": devices.CapBinarySensor, "input_boolean.gast_modus": devices.CapSwitch,
		"light.wohnzimmer": devices.CapLight, "light.flur": devices.CapLight, "light.leselampe": devices.CapLight,
		"switch.steckdose_tv": devices.CapSwitch, "switch.wasserventil": devices.CapSwitch,
		"binary_sensor.bewegung_flur": devices.CapBinarySensor, "sensor.helligkeit_flur": devices.CapSensor,
		"event.taster_wohnzimmer": devices.CapEvent, "cover.rollo_wohnzimmer": devices.CapCover,
		"cover.rollo_schlafzimmer": devices.CapCover, "binary_sensor.wassersensor_kueche": devices.CapBinarySensor,
		"lock.haustuer": devices.CapLock,
	}
	for ent, typ := range caps {
		err := e.devices.UpsertFromPlugin(context.Background(), "hass", devices.PluginDevice{ExternalID: "entity:" + ent, Name: ent,
			Capabilities: []devices.PluginCapability{capOf(ent, ent, typ)}})
		if err != nil {
			t.Fatal(err)
		}
	}
	return e
}

func TestHAImportAdminOnly(t *testing.T) {
	e := haEnv(t)
	e.user("anna", pw, false)
	anna := e.browser()
	anna.login("anna", pw)
	anon := e.browser()
	for _, c := range []struct{ method, path string }{
		{"GET", haImportPath}, {"POST", haImportPath + "/1700000000001"},
	} {
		if r := anna.do(c.method, c.path, nil); r.status != http.StatusForbidden {
			t.Errorf("non-admin %s %s: %d", c.method, c.path, r.status)
		}
		if r := anon.do(c.method, c.path, nil); r.status != http.StatusUnauthorized {
			t.Errorf("anonymous %s %s: %d", c.method, c.path, r.status)
		}
	}
	if len(e.plugins.actions) != 0 {
		t.Errorf("plugin actions called without admin: %v", e.plugins.actions)
	}
}

func TestHAImportEmptyStates(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.adminBrowser("admin")
	r := admin.do("GET", haImportPath, nil)
	if r.status != http.StatusOK || r.body["available"] != false || r.body["reason"] != "no_plugin" {
		t.Fatalf("no plugin: %d %s", r.status, r.raw)
	}
	e.plugins.addPlugin(plugins.PluginStatus{ID: "hass", Enabled: false, Status: plugins.StatusDisabled})
	r = admin.do("GET", haImportPath, nil)
	if r.body["available"] != false || r.body["reason"] != "not_running" {
		t.Fatalf("disabled: %s", r.raw)
	}
	if r := admin.do("POST", haImportPath+"/1700000000001", nil); r.status != http.StatusServiceUnavailable || r.errCode() != "ha_unavailable" {
		t.Fatalf("import without bridge: %d %s", r.status, r.raw)
	}
	if len(e.plugins.actions) != 0 {
		t.Errorf("actions = %v", e.plugins.actions)
	}
}

func TestHAImportListSortedWithStatus(t *testing.T) {
	e := haEnv(t)
	admin, _ := e.adminBrowser("admin")
	r := admin.do("GET", haImportPath, nil)
	if r.status != http.StatusOK || r.body["available"] != true {
		t.Fatalf("list: %d %s", r.status, r.raw)
	}
	list, _ := r.body["automations"].([]any)
	var aliases []string
	byID := map[string]map[string]any{}
	for _, x := range list {
		m := x.(map[string]any)
		aliases = append(aliases, m["alias"].(string))
		byID[m["id"].(string)] = m
	}
	want := []string{"Aus YAML ohne ID", "Flur: Licht bei Bewegung", "Gast-Modus", "Morgens Haustür und Licht",
		"Niemand zu Hause: Lichter aus", "Rollos bei Sonnenuntergang schließen", "Taster Wohnzimmer: Doppelklick", "Wasserleck Küche"}
	if strings.Join(aliases, "|") != strings.Join(want, "|") {
		t.Fatalf("order = %q", aliases)
	}
	status := func(id string) string { s, _ := byID[id]["status"].(string); return s }
	for id, want := range map[string]string{"1700000000001": "translatable", "1700000000002": "translatable",
		"1700000000003": "partial", "1700000000004": "translatable", "1700000000005": "partial",
		"1700000000006": "untranslatable", "1700000000007": "untranslatable", "": "untranslatable"} {
		if got := status(id); got != want {
			t.Errorf("status of %q = %q, want %q", id, got, want)
		}
	}
	if byID["1700000000006"]["suggestion"] != "mode" || byID["1700000000001"]["suggestion"] != "" {
		t.Errorf("suggestions: %v / %v", byID["1700000000006"]["suggestion"], byID["1700000000001"]["suggestion"])
	}
	gaps, _ := byID["1700000000003"]["gaps"].([]any)
	found := false
	for _, g := range gaps {
		m := g.(map[string]any)
		found = found || (m["path"] == "actions[1]" && m["code"] == "unsupported_action" && m["severity"] == "omit")
	}
	if !found {
		t.Errorf("gaps of automation 3: %v", gaps)
	}
	if g, _ := byID[""]["gaps"].([]any); len(g) != 1 || g[0].(map[string]any)["code"] != "source_no_id" {
		t.Errorf("gaps without id: %v", g)
	}
	if byID["1700000000007"]["ha_enabled"] != false || byID["1700000000001"]["ha_enabled"] != true {
		t.Error("ha_enabled")
	}
	loosened := false
	for _, g := range byID["1700000000007"]["gaps"].([]any) {
		loosened = loosened || g.(map[string]any)["severity"] == "loosened"
	}
	if !loosened {
		t.Error("automation 7 has no loosened gap")
	}
	// The lock of automation 7 is never commanded.
	hasSecurity := false
	for _, g := range byID["1700000000007"]["gaps"].([]any) {
		hasSecurity = hasSecurity || g.(map[string]any)["code"] == "security_relevant"
	}
	if !hasSecurity {
		t.Error("no security gap for the lock")
	}
	// Reading only: the one plugin action is list_automations.
	for _, a := range e.plugins.actions {
		if a != "hass/list_automations" {
			t.Errorf("unexpected plugin action %s", a)
		}
	}
}

func TestHAImportCreatesDisabledRule(t *testing.T) {
	e := haEnv(t)
	admin, adminUser := e.adminBrowser("admin")
	r := admin.do("POST", haImportPath+"/1700000000005", nil)
	if r.status != http.StatusCreated || r.body["status"] != "partial" {
		t.Fatalf("import: %d %s", r.status, r.raw)
	}
	rule, _ := r.body["automation"].(map[string]any)
	if rule["enabled"] != false || rule["origin"] != "ha_import" || rule["origin_ref"] != "1700000000005" ||
		rule["owner_user_id"] != adminUser.ID || rule["name"] != "Wasserleck Küche" || rule["kind"] != "event" ||
		rule["allow_security"] != false {
		t.Fatalf("rule = %v", rule)
	}
	if g, _ := r.body["gaps"].([]any); len(g) == 0 {
		t.Error("no gaps in the answer")
	}
	// The editor's API sees it, disabled.
	id := rule["id"].(string)
	if g := admin.do("GET", autoPath+"/"+id, nil); g.status != http.StatusOK || g.body["enabled"] != false {
		t.Fatalf("get: %d %s", g.status, g.raw)
	}
	// Marked as imported; a second import is refused.
	list := admin.do("GET", haImportPath, nil).body["automations"].([]any)
	for _, x := range list {
		m := x.(map[string]any)
		want := ""
		if m["id"] == "1700000000005" {
			want = id
		}
		if m["imported_rule_id"] != want {
			t.Errorf("imported_rule_id of %v = %v, want %q", m["id"], m["imported_rule_id"], want)
		}
	}
	if r := admin.do("POST", haImportPath+"/1700000000005", nil); r.status != http.StatusConflict || r.errCode() != "ha_already_imported" {
		t.Fatalf("second import: %d %s", r.status, r.raw)
	}
	// Untranslatable, unknown and malformed ids.
	if r := admin.do("POST", haImportPath+"/1700000000006", nil); r.status != http.StatusUnprocessableEntity || r.errCode() != "ha_untranslatable" {
		t.Fatalf("untranslatable: %d %s", r.status, r.raw)
	}
	// A translation that would loosen the rule (loosened gap) is refused too.
	if r := admin.do("POST", haImportPath+"/1700000000007", nil); r.status != http.StatusUnprocessableEntity || r.errCode() != "ha_untranslatable" {
		t.Fatalf("loosened: %d %s", r.status, r.raw)
	}
	if r := admin.do("POST", haImportPath+"/nope", nil); r.status != http.StatusNotFound {
		t.Fatalf("unknown: %d %s", r.status, r.raw)
	}
	if r := admin.do("POST", haImportPath+"/"+strings.Repeat("x", 300), nil); r.status != http.StatusBadRequest {
		t.Fatalf("long id: %d", r.status)
	}
	// Audited with the origin, not with the definition.
	var entries int
	for _, en := range e.auditEntries() {
		if en.Action == "automation.import" {
			entries++
			if en.TargetID != id {
				t.Errorf("audit target = %q", en.TargetID)
			}
			if b, _ := json.Marshal(en.Details); strings.Contains(string(b), "definition") || !strings.Contains(string(b), "1700000000005") {
				t.Errorf("audit details = %s", b)
			}
		}
	}
	if entries != 1 {
		t.Errorf("audit automation.import = %d", entries)
	}
	// Only the read action ever reached the plugin.
	for _, a := range e.plugins.actions {
		if a != "hass/list_automations" {
			t.Errorf("unexpected plugin action %s", a)
		}
	}
}

// An automation whose HA ID the import route would refuse is never offered
// as importable (gap source_bad_id).
func TestHAImportBadIDNotOffered(t *testing.T) {
	e := haEnv(t)
	cfg, err := os.ReadFile(filepath.Join("..", "automations", "haimport", "testdata", "automations", "1700000000001.json"))
	if err != nil {
		t.Fatal(err)
	}
	bad := "bad id/../x"
	out, _ := json.Marshal(map[string]any{"automations": []map[string]any{
		{"id": bad, "entity_id": "automation.bad", "alias": "Böse", "enabled": true, "config": json.RawMessage(cfg)}}})
	e.plugins.mu.Lock()
	e.plugins.actionResult = out
	e.plugins.mu.Unlock()
	admin, _ := e.adminBrowser("admin")
	r := admin.do("GET", haImportPath, nil)
	list, _ := r.body["automations"].([]any)
	if r.status != http.StatusOK || len(list) != 1 {
		t.Fatalf("list: %d %s", r.status, r.raw)
	}
	it := list[0].(map[string]any)
	gaps, _ := it["gaps"].([]any)
	if it["status"] != "untranslatable" || len(gaps) != 1 || gaps[0].(map[string]any)["code"] != "source_bad_id" {
		t.Fatalf("bad id offered: %s", r.raw)
	}
}
