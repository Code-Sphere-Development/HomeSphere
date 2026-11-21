package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"smarthome/internal/plugins"
)

func TestHardwareAdminOnly(t *testing.T) {
	e := newEnv(t)
	e.plugins.addPlugin(plugins.PluginStatus{ID: "zigbee"})
	e.user("anna", pw, false)
	anna := e.browser()
	anna.login("anna", pw)
	anon := e.browser()
	body := map[string]any{"path": "/dev/ttyUSB0", "adapter": "zstack"}
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/v1/admin/hardware"},
		{"POST", "/api/v1/admin/hardware/refresh"},
		{"POST", "/api/v1/admin/hardware/activate-zigbee"},
	} {
		if r := anna.do(c.method, c.path, body); r.status != http.StatusForbidden {
			t.Errorf("non-admin %s %s: %d", c.method, c.path, r.status)
		}
		if r := anon.do(c.method, c.path, body); r.status != http.StatusUnauthorized {
			t.Errorf("anonymous %s %s: %d", c.method, c.path, r.status)
		}
	}
	if p := e.plugins.find("zigbee"); p.Enabled || len(e.plugins.config["zigbee"]) != 0 {
		t.Fatal("non-admin activate changed the plugin")
	}
}

func TestHardwareReport(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.adminBrowser("admin")
	for _, r := range []result{admin.do("GET", "/api/v1/admin/hardware", nil), admin.do("POST", "/api/v1/admin/hardware/refresh", nil)} {
		if r.status != 200 {
			t.Fatalf("status %d: %s", r.status, r.raw)
		}
		if c, ok := r.body["coordinators"].([]any); !ok || len(c) != 0 {
			t.Fatalf("coordinators: %s", r.raw)
		}
		if _, ok := r.body["matter"].(map[string]any); !ok || r.body["checked_at"] == nil {
			t.Fatalf("report: %s", r.raw)
		}
	}
}

func TestActivateZigbeeWritesConfig(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.adminBrowser("admin")
	e.plugins.addPlugin(plugins.PluginStatus{ID: "zigbee"})
	e.plugins.config["zigbee"] = json.RawMessage(`{"mode":"external","mqtt_host":"10.0.0.2","channel":15,"password":"********"}`)

	const path = "/dev/serial/by-id/usb-ITead_Sonoff-if00-port0"
	r := admin.do("POST", "/api/v1/admin/hardware/activate-zigbee", map[string]any{"path": path, "adapter": "zstack"})
	if r.status != http.StatusNoContent {
		t.Fatalf("activate: %d %s", r.status, r.raw)
	}
	var cfg map[string]any
	if err := json.Unmarshal(e.plugins.config["zigbee"], &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg["mode"] != "builtin" || cfg["serial_port"] != path || cfg["adapter"] != "zstack" ||
		cfg["mqtt_host"] != "10.0.0.2" || cfg["channel"] != float64(15) || cfg["password"] != plugins.Masked {
		t.Fatalf("config: %v", cfg)
	}
	if !e.plugins.find("zigbee").Enabled {
		t.Fatal("plugin not enabled")
	}
	found := false
	for _, en := range e.auditEntries() {
		found = found || en.Action == "hardware.activate_zigbee"
	}
	if !found {
		t.Fatal("no audit entry hardware.activate_zigbee")
	}
}

func TestActivateZigbeeErrors(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.adminBrowser("admin")
	url := "/api/v1/admin/hardware/activate-zigbee"
	r := admin.do("POST", url, map[string]any{"path": "/dev/ttyUSB0", "adapter": "zstack"})
	if r.status != http.StatusNotFound || r.errCode() != "plugin_not_found" {
		t.Fatalf("no plugin: %d %s", r.status, r.raw)
	}
	e.plugins.addPlugin(plugins.PluginStatus{ID: "zigbee"})
	for _, body := range []map[string]any{
		{"path": "/etc/passwd", "adapter": "zstack"},
		{"path": "/dev/../etc/passwd", "adapter": "zstack"},
		{"path": "/dev//ttyUSB0", "adapter": "zstack"},
		{"path": "/dev/serial/by-id/../../sda", "adapter": "zstack"},
		{"path": "/dev/ttyUSB0", "adapter": "bogus"},
		{"path": "/dev/ttyUSB0"},
	} {
		if r := admin.do("POST", url, body); r.status != http.StatusBadRequest {
			t.Errorf("%v: %d %s", body, r.status, r.raw)
		}
	}
	if e.plugins.find("zigbee").Enabled {
		t.Fatal("rejected request enabled the plugin")
	}
}
