package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"smarthome/internal/devices"
	"smarthome/internal/plugins"
)

const haDashPath = "/api/v1/admin/ha-import/dashboards"

// haDashFixture is a list_dashboards result with invented entities.
func haDashFixture() json.RawMessage {
	cfg1 := `{"title":"Übersicht","views":[{"type":"sections","max_columns":2,"badges":["timer.waesche"],"sections":[
	  {"type":"grid","cards":[{"type":"heading","heading":"Licht"},
	    {"type":"tile","entity":"light.wohnzimmer","name":"Wohnen"},
	    {"type":"tile","entity":"light.gibt_es_nicht"},
	    {"type":"custom:fancy-card"}]},
	  {"type":"grid","visibility":[{"condition":"screen","media_query":"(min-width: 768px)"}],
	   "cards":[{"type":"glance","entities":["binary_sensor.fenster_wohnzimmer"]}]}]}]}`
	list := []map[string]any{
		{"url_path": "", "title": "", "mode": "storage", "default": true, "config": json.RawMessage(`{"views":[{"cards":[{"type":"custom:fancy-card"}]}]}`)},
		{"url_path": "uebersicht", "title": "Übersicht", "mode": "storage", "default": false, "config": json.RawMessage(cfg1)},
		{"url_path": "alt", "title": "alt", "mode": "storage", "default": false, "config": json.RawMessage(`{"views":[{"cards":[{"type":"tile","entity":"light.wohnzimmer"}]}]}`)},
		{"url_path": "yaml", "title": "YAML", "mode": "yaml", "default": false, "error": "unavailable"},
	}
	out, _ := json.Marshal(map[string]any{"dashboards": list})
	return out
}

func haDashEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv(t)
	e.plugins.addPlugin(plugins.PluginStatus{ID: "hass", Enabled: true, Status: plugins.StatusReady})
	e.plugins.mu.Lock()
	e.plugins.actionResult = haDashFixture()
	e.plugins.mu.Unlock()
	for ent, typ := range map[string]devices.CapType{"light.wohnzimmer": devices.CapLight, "timer.waesche": devices.CapSensor,
		"binary_sensor.fenster_wohnzimmer": devices.CapBinarySensor} {
		err := e.devices.UpsertFromPlugin(context.Background(), "hass", devices.PluginDevice{ExternalID: "entity:" + ent, Name: ent,
			Capabilities: []devices.PluginCapability{capOf(ent, ent, typ)}})
		if err != nil {
			t.Fatal(err)
		}
	}
	return e
}

func TestHADashboardsAdminOnlyAndUnavailable(t *testing.T) {
	e := newEnv(t)
	e.user("anna", pw, false)
	anna := e.browser()
	anna.login("anna", pw)
	for _, c := range []struct{ method, path string }{
		{"GET", haDashPath}, {"POST", haDashPath + "/preview"}, {"POST", haDashPath},
	} {
		if r := anna.do(c.method, c.path, map[string]any{"url_path": ""}); r.status != http.StatusForbidden {
			t.Errorf("non-admin %s %s: %d", c.method, c.path, r.status)
		}
		if r := e.browser().do(c.method, c.path, map[string]any{"url_path": ""}); r.status != http.StatusUnauthorized {
			t.Errorf("anonymous %s %s: %d", c.method, c.path, r.status)
		}
	}
	admin, _ := e.adminBrowser("admin")
	r := admin.do("GET", haDashPath, nil)
	if r.status != http.StatusOK || r.body["available"] != false || r.body["reason"] != "no_plugin" {
		t.Fatalf("no plugin: %d %s", r.status, r.raw)
	}
	e.plugins.addPlugin(plugins.PluginStatus{ID: "hass", Enabled: false, Status: plugins.StatusDisabled})
	if r := admin.do("GET", haDashPath, nil); r.body["reason"] != "not_running" {
		t.Fatalf("disabled: %s", r.raw)
	}
	if r := admin.do("POST", haDashPath, map[string]any{"url_path": "x"}); r.status != http.StatusServiceUnavailable || r.errCode() != "ha_unavailable" {
		t.Fatalf("import without bridge: %d %s", r.status, r.raw)
	}
	if len(e.plugins.actions) != 0 {
		t.Errorf("actions called: %v", e.plugins.actions)
	}
}

func TestHADashboardsList(t *testing.T) {
	e := haDashEnv(t)
	admin, _ := e.adminBrowser("admin")
	r := admin.do("GET", haDashPath, nil)
	if r.status != http.StatusOK || r.body["available"] != true {
		t.Fatalf("list: %d %s", r.status, r.raw)
	}
	var paths []string
	for _, x := range r.body["dashboards"].([]any) {
		paths = append(paths, x.(map[string]any)["url_path"].(string))
	}
	// Default first, then by lower-case title (byte order; the UI sorts by locale).
	if strings.Join(paths, "|") != "|alt|yaml|uebersicht" {
		t.Errorf("order %q", paths)
	}
	if e.plugins.actions[0] != "hass/list_dashboards" {
		t.Errorf("action %v", e.plugins.actions)
	}
}

func TestHADashboardPreviewAndImport(t *testing.T) {
	e := haDashEnv(t)
	admin, _ := e.adminBrowser("admin")
	r := admin.do("POST", haDashPath+"/preview", map[string]any{"url_path": "uebersicht"})
	if r.status != http.StatusOK {
		t.Fatalf("preview: %d %s", r.status, r.raw)
	}
	if r.body["title"] != "Übersicht (Import)" {
		t.Errorf("title %v", r.body["title"])
	}
	counts := r.body["counts"].(map[string]any)
	// heading + tile + glance (adopted with include_ids) + unknown entity + unsupported card + badge.
	if counts["impossible"] != float64(2) || counts["replaced"] != float64(0) || counts["adopted"].(float64) < 3 {
		t.Errorf("counts %v", counts)
	}
	items := r.body["items"].([]any)
	if first := items[0].(map[string]any); first["status"] != "impossible" {
		t.Errorf("report not sorted by status: %v", first)
	}
	if string(e.plugins.payloads[len(e.plugins.payloads)-1]) != `{"url_path":"uebersicht"}` {
		t.Errorf("payload %s", e.plugins.payloads[len(e.plugins.payloads)-1])
	}
	// The preview stores nothing.
	if n := len(admin.do("GET", "/api/v1/admin/dashboards", nil).body["dashboards"].([]any)); n > 0 {
		for _, d := range admin.do("GET", "/api/v1/admin/dashboards", nil).body["dashboards"].([]any) {
			if strings.Contains(d.(map[string]any)["title"].(string), "Import") {
				t.Fatal("preview created a dashboard")
			}
		}
	}

	c := admin.do("POST", haDashPath, map[string]any{"url_path": "uebersicht"})
	if c.status != http.StatusCreated {
		t.Fatalf("import: %d %s", c.status, c.raw)
	}
	d := c.body["dashboard"].(map[string]any)
	if d["title"] != "Übersicht (Import)" || d["slug"] != "ubersicht-import" && d["slug"] != "uebersicht-import" {
		t.Errorf("dashboard %v", d)
	}
	// A second import never overwrites: a new slug.
	c2 := admin.do("POST", haDashPath, map[string]any{"url_path": "uebersicht"})
	d2 := c2.body["dashboard"].(map[string]any)
	if c2.status != http.StatusCreated || d2["id"] == d["id"] || d2["slug"] == d["slug"] {
		t.Fatalf("second import: %d %s", c2.status, c2.raw)
	}
	// The stored layouts: desktop with the subheader timer, phone without the section hidden below 768 px.
	slug := d["slug"].(string)
	desk := admin.do("GET", "/api/v1/dashboards/"+slug+"?form_factor=desktop", nil)
	phone := admin.do("GET", "/api/v1/dashboards/"+slug+"?form_factor=phone", nil)
	if desk.status != http.StatusOK || phone.status != http.StatusOK {
		t.Fatalf("get: %d %d %s", desk.status, phone.status, desk.raw)
	}
	sections := func(r result) int {
		l, _ := r.body["layout"].(map[string]any)
		tabs, _ := l["tabs"].([]any)
		return len(tabs[0].(map[string]any)["sections"].([]any))
	}
	if sections(desk) != 2 || sections(phone) != 1 {
		t.Errorf("sections desktop %d phone %d\n%s", sections(desk), sections(phone), desk.raw)
	}
	if !strings.Contains(string(desk.raw), "info_timer") {
		t.Errorf("timer badge missing: %s", desk.raw)
	}
	// Audit entry without the layout.
	n := 0
	for _, en := range e.auditEntries() {
		if en.Action == "dashboard.import" {
			n++
		}
	}
	if n != 2 {
		t.Errorf("audit entries %d", n)
	}
}

func TestHADashboardImportRefusals(t *testing.T) {
	e := haDashEnv(t)
	admin, _ := e.adminBrowser("admin")
	// The default dashboard has nothing adoptable.
	if r := admin.do("POST", haDashPath, map[string]any{"url_path": ""}); r.status != http.StatusUnprocessableEntity || r.errCode() != "ha_dashboard_empty" {
		t.Fatalf("empty: %d %s", r.status, r.raw)
	}
	// Unreadable in HA.
	if r := admin.do("POST", haDashPath, map[string]any{"url_path": "yaml"}); r.status != http.StatusUnprocessableEntity || r.errCode() != "ha_untranslatable" {
		t.Fatalf("yaml: %d %s", r.status, r.raw)
	}
	// Unknown path.
	if r := admin.do("POST", haDashPath, map[string]any{"url_path": "gibts-nicht"}); r.status != http.StatusNotFound {
		t.Fatalf("unknown: %d %s", r.status, r.raw)
	}
	e.plugins.mu.Lock()
	e.plugins.actionErr = &plugins.PluginError{PluginID: "hass", Code: "not_found"}
	e.plugins.mu.Unlock()
	if r := admin.do("POST", haDashPath+"/preview", map[string]any{"url_path": "x"}); r.status != http.StatusNotFound {
		t.Fatalf("not_found from the bridge: %d %s", r.status, r.raw)
	}
	e.plugins.mu.Lock()
	e.plugins.actionErr = devices.ErrUnavailable
	e.plugins.mu.Unlock()
	if r := admin.do("GET", haDashPath, nil); r.body["available"] != false || r.body["reason"] != "unreachable" {
		t.Fatalf("unreachable: %s", r.raw)
	}
	// Bad requests.
	for _, body := range []any{map[string]any{}, map[string]any{"url_path": "a b"}, map[string]any{"url_path": strings.Repeat("x", 300)}} {
		if r := admin.do("POST", haDashPath, body); r.status != http.StatusBadRequest {
			t.Errorf("body %v: %d", body, r.status)
		}
	}
}
