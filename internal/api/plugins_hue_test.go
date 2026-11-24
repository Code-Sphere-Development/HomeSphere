package api

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"smarthome/internal/devices"
	"smarthome/internal/plugins"
	"smarthome/internal/policy"
)

// hueManifest loads the Hue manifest from testdata/hue (a frozen copy of the
// Hue plugin repo's plugin/ directory, with a stand-in for the binary).
func hueManifest(t *testing.T) plugins.Manifest {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("testdata", "hue"))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin-hue"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	m, err := plugins.LoadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// TestHueActionsAdminOnly: with the real manifest, a user with control on a
// Hue light may neither pair, unpair, discover nor read the status, and the
// page script stays hidden; an administrator may use all of it.
func TestHueActionsAdminOnly(t *testing.T) {
	e := newEnv(t)
	man := hueManifest(t)
	e.plugins.addPlugin(plugins.PluginStatus{ID: "hue", Name: man.Name, Manifest: man})
	e.plugins.assets["hue/ui/hue-page.js"] = "export {}"
	admin, _ := e.signedIn("admin", true)
	user, uid := e.signedIn("anna", false)
	d := devices.PluginDevice{ExternalID: "d-lamp", Name: "Lamp", Capabilities: []devices.PluginCapability{capOf("d-lamp.light", "light", devices.CapLight)}}
	if err := e.devices.UpsertFromPlugin(context.Background(), "hue", d); err != nil {
		t.Fatal(err)
	}
	var devID string
	if err := e.db.QueryRow(`SELECT device_id FROM plugin_devices WHERE plugin_id='hue' AND external_device_id='d-lamp'`).Scan(&devID); err != nil {
		t.Fatal(err)
	}
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetDevice, TargetID: devID, Level: policy.LevelControl})

	for _, action := range []string{"discover", "pair", "status", "unpair"} {
		if r := user.do("POST", "/api/v1/plugins/hue/actions/"+action, map[string]any{"host": "192.168.1.2"}); r.status != 403 {
			t.Errorf("%s as control user: %d %s", action, r.status, r.raw)
		}
	}
	if n := len(e.plugins.actions); n != 0 {
		t.Fatalf("the plugin received %v", e.plugins.actions)
	}
	if r := user.do("GET", "/api/v1/plugins/hue/manifest-ui", nil); r.status != 404 {
		t.Fatalf("control user manifest-ui: %d %s", r.status, r.raw)
	}
	if r := user.do("GET", "/api/v1/plugins/hue/assets/ui/hue-page.js", nil); r.status != 404 {
		t.Fatalf("page script for control user: %d", r.status)
	}
	for _, action := range []string{"status", "pair"} {
		if r := admin.do("POST", "/api/v1/plugins/hue/actions/"+action, map[string]any{"host": "192.168.1.2"}); r.status != 200 {
			t.Fatalf("%s as admin: %d %s", action, r.status, r.raw)
		}
	}
	r := admin.do("GET", "/api/v1/plugins/hue/manifest-ui", nil)
	pages := listOf(r, "pages")
	if len(pages) != 1 || pages[0]["id"] != "hue" {
		t.Fatalf("admin pages: %s", r.raw)
	}
	if r := admin.do("GET", "/api/v1/plugins/hue/assets/ui/hue-page.js", nil); r.status != 200 {
		t.Fatalf("page script for admin: %d", r.status)
	}
}
