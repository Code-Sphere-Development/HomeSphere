package api

import (
	"testing"

	"smarthome/internal/plugins"
)

// addDeviceManifest is a plugin with one page that declares itself as the
// way to add its devices.
func addDeviceManifest(id, title string, onlyEnabled bool) plugins.Manifest {
	return plugins.Manifest{ID: id, Name: plugins.LocalizedText{"de": id, "en": id},
		UI: plugins.UI{
			Pages: []plugins.Page{{ID: "pair", Title: plugins.LocalizedText{"de": "Koppeln", "en": "Pair"}, Element: id + "-pair",
				Script: "ui/pair.js", Min: plugins.MinAdmin}},
			AddDevice: &plugins.AddDevice{Page: "pair", Title: plugins.LocalizedText{"de": title, "en": title + " (en)"},
				Description: plugins.LocalizedText{"de": "Beschreibung", "en": "Description"}, Icon: "mdi:chip", OnlyEnabled: onlyEnabled},
		}}
}

// TestAdminAddDeviceOptions: the add_device entries of the plugins and the
// core's HA import, enabled ones by title first, then the disabled ones
// (leading to the plugin list); only_enabled entries vanish while disabled;
// plugins without add_device are not listed; admins only.
func TestAdminAddDeviceOptions(t *testing.T) {
	e := newEnv(t)
	add := func(id, title string, enabled bool, status, lastErr string, onlyEnabled bool) {
		m := addDeviceManifest(id, title, onlyEnabled)
		e.plugins.addPlugin(plugins.PluginStatus{ID: id, Name: m.Name, Manifest: m, Enabled: enabled, Status: status, LastError: lastErr})
	}
	add("zigbee", "Zigbee-Gerät koppeln", true, plugins.StatusReady, "", false)
	add("matter", "matter-Gerät hinzufügen", true, plugins.StatusBackoff, "no thread border router", false)
	add("hue", "Philips Hue Bridge verbinden", false, plugins.StatusDisabled, "", false)
	add("simulator", "Simulator-Gerät", false, plugins.StatusDisabled, "", true)
	e.plugins.addPlugin(plugins.PluginStatus{ID: "plain", Name: simManifest().Name, Manifest: simManifest(), Enabled: true, Status: plugins.StatusReady})
	e.plugins.addPlugin(plugins.PluginStatus{ID: haPluginID, Name: plugins.LocalizedText{"de": "Home Assistant"},
		Manifest: plugins.Manifest{ID: haPluginID}, Enabled: true, Status: plugins.StatusReady})

	admin, _ := e.signedIn("admin", true)
	r := admin.do("GET", "/api/v1/admin/add-device-options", nil)
	if r.status != 200 {
		t.Fatalf("options: %d %s", r.status, r.raw)
	}
	type row struct{ id, href, status, reason string }
	var got []row
	for _, o := range listOf(r, "options") {
		got = append(got, row{o["id"].(string), o["href"].(string), o["status"].(string), o["reason"].(string)})
	}
	want := []row{
		// by title, case-insensitively: "Aus …" < "matter-…" < "Zigbee-…"
		{"core:ha-import", "/admin/ha-import?from=add", "ready", ""},
		{"matter", "/p/matter/pair?from=add", "not_ready", "no thread border router"},
		{"zigbee", "/p/zigbee/pair?from=add", "ready", ""},
		{"hue", "/admin/plugins", "disabled", ""},
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("row %d: got %v, want %v", i, got[i], want[i])
		}
	}
	z := listOf(r, "options")[2]
	if z["plugin_id"] != "zigbee" || z["icon"] != "mdi:chip" || z["title"].(map[string]any)["en"] != "Zigbee-Gerät koppeln (en)" ||
		z["description"].(map[string]any)["de"] != "Beschreibung" || z["plugin_status"] != "ready" {
		t.Fatalf("zigbee entry: %v", z)
	}

	// The HA import follows the bridge plugin's state.
	e.plugins.find(haPluginID).Enabled = false
	r = admin.do("GET", "/api/v1/admin/add-device-options", nil)
	// Now among the disabled ones, by title: "Aus …" before "Philips …".
	if os := listOf(r, "options"); len(os) != 4 || os[2]["id"] != "core:ha-import" || os[2]["status"] != "disabled" ||
		os[2]["href"] != "/admin/plugins" {
		t.Fatalf("ha import with disabled bridge: %s", r.raw)
	}

	b, _ := e.signedIn("anna", false)
	if r := b.do("GET", "/api/v1/admin/add-device-options", nil); r.status != 403 {
		t.Fatalf("as user: %d", r.status)
	}
}

// TestAdminAddDeviceOptionsEmpty: without such plugins the list is empty
// (and not null); without the bridge plugin there is no HA import.
func TestAdminAddDeviceOptionsEmpty(t *testing.T) {
	e := newEnv(t)
	e.plugins.addPlugin(plugins.PluginStatus{ID: "sim", Name: simManifest().Name, Manifest: simManifest(), Enabled: true, Status: plugins.StatusReady})
	admin, _ := e.signedIn("admin", true)
	r := admin.do("GET", "/api/v1/admin/add-device-options", nil)
	if os, ok := r.body["options"].([]any); r.status != 200 || !ok || len(os) != 0 {
		t.Fatalf("options: %d %s", r.status, r.raw)
	}
}
