package api

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"smarthome/internal/devices"
	"smarthome/internal/plugins"
	"smarthome/internal/policy"
)

// zigbeeManifest loads the real plugins/zigbee/plugin.yaml (with a stand-in
// for the binary that make build creates).
func zigbeeManifest(t *testing.T) plugins.Manifest {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("..", "..", "plugins", "zigbee"))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin-zigbee"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	m, err := plugins.LoadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

const zigbeeIEEE = "00124b0012345678"

// zigbeeDevice reports a device of plugin "zigbee" with its IEEE identifier.
func (e *env) zigbeeDevice(name string) string {
	e.t.Helper()
	d := devices.PluginDevice{ExternalID: zigbeeIEEE, Name: name, Identifiers: []devices.Identifier{{Kind: devices.IDIEEE, Value: "0x" + zigbeeIEEE}},
		Capabilities: []devices.PluginCapability{capOf(zigbeeIEEE+".power", "power", devices.CapSwitch)}}
	if err := e.devices.UpsertFromPlugin(context.Background(), "zigbee", d); err != nil {
		e.t.Fatal(err)
	}
	var devID string
	if err := e.db.QueryRow(`SELECT device_id FROM plugin_devices WHERE plugin_id='zigbee' AND external_device_id=?`, zigbeeIEEE).Scan(&devID); err != nil {
		e.t.Fatal(err)
	}
	return devID
}

// TestZigbeeActionsAdminOnly: with the real manifest, a user with control on
// a Zigbee device may not run management actions nor load the page scripts;
// an administrator may (Review Focus 4).
func TestZigbeeActionsAdminOnly(t *testing.T) {
	e := newEnv(t)
	man := zigbeeManifest(t)
	e.plugins.addPlugin(plugins.PluginStatus{ID: "zigbee", Name: man.Name, Manifest: man})
	e.plugins.assets["zigbee/ui/zigbee-overview.js"] = "export {}"
	admin, _ := e.signedIn("admin", true)
	user, uid := e.signedIn("anna", false)
	dev := e.zigbeeDevice("Lamp")
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetDevice, TargetID: dev, Level: policy.LevelControl})

	for _, action := range []string{"rename", "remove", "permit_join", "set_settings", "ota_update", "restore_settings", "network_map", "list_devices"} {
		if r := user.do("POST", "/api/v1/plugins/zigbee/actions/"+action, map[string]any{"ieee": zigbeeIEEE, "name": "x"}); r.status != 403 {
			t.Errorf("%s as control user: %d %s", action, r.status, r.raw)
		}
	}
	if n := len(e.plugins.actions); n != 0 {
		t.Fatalf("the plugin received %v", e.plugins.actions)
	}
	r := user.do("GET", "/api/v1/plugins/zigbee/manifest-ui", nil)
	if r.status != 404 { // nothing is revealed, not even that the plugin has pages
		t.Fatalf("control user manifest-ui: %d %s", r.status, r.raw)
	}
	if r := user.do("GET", "/api/v1/plugins/zigbee/assets/ui/zigbee-overview.js", nil); r.status != 404 {
		t.Fatalf("page script for control user: %d", r.status)
	}
	if r := user.do("GET", "/api/v1/plugins", nil); r.status != 200 {
		t.Fatalf("plugins: %d", r.status)
	} else {
		for _, p := range listOf(r, "plugins") {
			if p["plugin_id"] == "zigbee" {
				t.Fatalf("control user sees the zigbee plugin: %s", r.raw)
			}
		}
	}

	if r := admin.do("POST", "/api/v1/plugins/zigbee/actions/rename", map[string]any{"ieee": zigbeeIEEE, "name": "Desk"}); r.status != 200 {
		t.Fatalf("rename as admin: %d %s", r.status, r.raw)
	}
	r = admin.do("GET", "/api/v1/plugins/zigbee/manifest-ui", nil)
	var ids []string
	for _, p := range listOf(r, "pages") {
		ids = append(ids, p["id"].(string))
	}
	slices.Sort(ids)
	if !slices.Equal(ids, []string{"device", "map", "overview", "pair"}) {
		t.Fatalf("admin pages: %v", ids)
	}
	if r := admin.do("GET", "/api/v1/plugins/zigbee/assets/ui/zigbee-overview.js", nil); r.status != 200 {
		t.Fatalf("page script for admin: %d", r.status)
	}
}

// TestAdminDevicesListSources: the admin device list names the plugin
// devices behind each device with their identifiers, so the pairing page
// can find the core device of a freshly paired Zigbee device by its IEEE.
func TestAdminDevicesListSources(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	dev := e.zigbeeDevice("Lamp")
	r := admin.do("GET", "/api/v1/admin/devices", nil)
	var found bool
	for _, d := range listOf(r, "devices") {
		if d["id"] != dev {
			continue
		}
		srcs, _ := d["sources"].([]any)
		if len(srcs) != 1 {
			t.Fatalf("sources: %v", d["sources"])
		}
		s := srcs[0].(map[string]any)
		ids, _ := s["identifiers"].([]any)
		if s["plugin_id"] != "zigbee" || s["external_id"] != zigbeeIEEE || len(ids) != 1 ||
			ids[0].(map[string]any)["kind"] != "ieee" || ids[0].(map[string]any)["value"] != zigbeeIEEE {
			t.Fatalf("source: %v", s)
		}
		found = true
	}
	if !found {
		t.Fatalf("device not listed: %s", r.raw)
	}
}
