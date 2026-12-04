package api

import (
	"strings"
	"testing"

	"smarthome/internal/devices"
	"smarthome/internal/plugins"
	"smarthome/internal/policy"
)

// TestPluginLogo: the logo is served with locked-down headers to users the
// plugin offers something and to admins; the listing carries logo_url.
func TestPluginLogo(t *testing.T) {
	e := newEnv(t)
	man := simManifest()
	man.Logo = "ui/logo.svg"
	e.plugins.addPlugin(plugins.PluginStatus{ID: "sim", Name: man.Name, Manifest: man})
	e.plugins.assets["sim/ui/logo.svg"] = "<svg/>"
	admin, _ := e.signedIn("admin", true)
	viewer, uid := e.signedIn("anna", false)
	nobody, _ := e.signedIn("bob", false)
	dev, _ := e.simDevice("plug", capOf("plug.power", "power", devices.CapSwitch))
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetDevice, TargetID: dev, Level: policy.LevelView})

	for name, b := range map[string]*browser{"viewer": viewer, "admin": admin} {
		r := b.do("GET", "/api/v1/plugins/sim/logo", nil)
		if r.status != 200 || string(r.raw) != "<svg/>" || r.header.Get("Content-Type") != "image/svg+xml" ||
			r.header.Get("X-Content-Type-Options") != "nosniff" || r.header.Get("Content-Security-Policy") != logoCSP {
			t.Fatalf("%s logo: %d %v", name, r.status, r.header)
		}
	}
	if !strings.Contains(logoCSP, "default-src 'none'") || !strings.Contains(logoCSP, "sandbox") {
		t.Fatalf("logoCSP too lax: %s", logoCSP)
	}
	if r := nobody.do("GET", "/api/v1/plugins/sim/logo", nil); r.status != 404 {
		t.Fatalf("logo without rights: %d", r.status)
	}
	if r := e.browser().do("GET", "/api/v1/plugins/sim/logo", nil); r.status != 401 {
		t.Fatalf("anonymous logo: %d", r.status)
	}
	if r := admin.do("GET", "/api/v1/plugins/none/logo", nil); r.status != 404 {
		t.Fatalf("unknown plugin: %d", r.status)
	}
	r := viewer.do("GET", "/api/v1/plugins", nil)
	if l := listOf(r, "plugins"); len(l) != 1 || l[0]["logo_url"] != "/api/v1/plugins/sim/logo" {
		t.Fatalf("plugins list: %s", r.raw)
	}
	plain := simManifest()
	plain.ID = "plain"
	e.plugins.addPlugin(plugins.PluginStatus{ID: "plain", Name: plain.Name, Manifest: plain})
	if r := admin.do("GET", "/api/v1/plugins/plain/logo", nil); r.status != 404 {
		t.Fatalf("no logo: %d", r.status)
	}
}
