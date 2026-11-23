package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"smarthome/internal/dashboards"
	"smarthome/internal/plugins"
)

const testWidgetManifest = `id: weather
version: 1.0.0
title: {de: Wetter, en: Weather}
icon: "mdi:weather-cloudy"
element: x-weather-card
module: widget.js
sizes: {min: {w: 1, h: 1}, max: {w: 4, h: 2}}
binding: none
config_schema: {type: object, properties: {city: {type: string, maxLength: 10}}, additionalProperties: false}
`

func widgetZip(t *testing.T, manifest string, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	all := map[string]string{"widget.yaml": manifest, "widget.js": "customElements.define('x-weather-card', class extends HTMLElement {});"}
	for k, v := range files {
		all[k] = v
	}
	for name, body := range all {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(w, body)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// upload sends a package as multipart field "package".
func (b *browser) upload(field string, z []byte) result {
	b.e.t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile(field, "widget.zip")
	if err != nil {
		b.e.t.Fatal(err)
	}
	_, _ = fw.Write(z)
	_ = mw.Close()
	return b.doRaw("POST", "/api/v1/admin/widgets", mw.FormDataContentType(), body.Bytes())
}

func TestWidgetAdminOnly(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	user, _ := e.signedIn("anna", false)
	z := widgetZip(t, testWidgetManifest, nil)

	if r := user.upload("package", z); r.status != http.StatusForbidden {
		t.Fatalf("user upload: %d %s", r.status, r.raw)
	}
	if list, _ := e.widgets.List(context.Background()); len(list) != 0 {
		t.Fatal("user installed a package")
	}
	if r := user.do("GET", "/api/v1/admin/widgets", nil); r.status != http.StatusForbidden {
		t.Fatalf("user list: %d", r.status)
	}
	if r := admin.upload("package", z); r.status != http.StatusOK || r.body["type"] != "x-weather" {
		t.Fatalf("admin upload: %d %s", r.status, r.raw)
	}
	if r := user.do("DELETE", "/api/v1/admin/widgets/weather", nil); r.status != http.StatusForbidden {
		t.Fatalf("user delete: %d", r.status)
	}
	// API tokens, even an administrator's, are no administrators here.
	adminUser, _ := e.ids.GetUserByUsername(context.Background(), "admin")
	token, _, err := e.ids.CreateToken(context.Background(), adminUser.ID, "Skript", json.RawMessage(`{}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	api := e.browser()
	api.origin = ""
	if r := api.do("GET", "/api/v1/admin/widgets", nil, "Authorization", "Bearer "+token); r.status != http.StatusForbidden {
		t.Fatalf("token list: %d", r.status)
	}
	if r := api.do("DELETE", "/api/v1/admin/widgets/weather", nil, "Authorization", "Bearer "+token); r.status != http.StatusForbidden {
		t.Fatalf("token delete: %d", r.status)
	}
	// Package files need a signed-in session.
	if r := api.do("GET", "/api/v1/widgets/weather/assets/widget.js", nil, "Authorization", "Bearer "+token); r.status != http.StatusForbidden {
		t.Fatalf("token asset: %d", r.status)
	}
	if list, _ := e.widgets.List(context.Background()); len(list) != 1 {
		t.Fatalf("after refused deletes: %+v", list)
	}
}

func TestWidgetPackageLifecycle(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	user, _ := e.signedIn("anna", false)

	r := admin.upload("package", widgetZip(t, testWidgetManifest, map[string]string{"i18n/de.json": `{"a":"b"}`}))
	if r.status != http.StatusOK || r.body["version"] != "1.0.0" || r.body["installed_by"] != "admin" {
		t.Fatalf("install: %d %s", r.status, r.raw)
	}
	r = admin.upload("package", widgetZip(t, strings.Replace(testWidgetManifest, "1.0.0", "1.1.0", 1), nil))
	if r.status != http.StatusOK || r.body["version"] != "1.1.0" {
		t.Fatalf("update: %d %s", r.status, r.raw)
	}
	l := admin.do("GET", "/api/v1/admin/widgets", nil)
	if ws, _ := l.body["widgets"].([]any); l.status != 200 || len(ws) != 1 || ws[0].(map[string]any)["version"] != "1.1.0" {
		t.Fatalf("list: %d %s", l.status, l.raw)
	}

	// Rejected packages: a clear 400, nothing installed.
	r = admin.upload("package", widgetZip(t, testWidgetManifest, map[string]string{"../evil.js": "x"}))
	if r.status != http.StatusBadRequest || r.errCode() != CodeInvalidInput || !strings.Contains(r.body["error"].(map[string]any)["message"].(string), "evil.js") {
		t.Fatalf("zip slip: %d %s", r.status, r.raw)
	}
	if r := admin.upload("other", widgetZip(t, testWidgetManifest, nil)); r.status != http.StatusBadRequest {
		t.Fatalf("missing field: %d %s", r.status, r.raw)
	}
	if r := admin.doRaw("POST", "/api/v1/admin/widgets", "application/zip", widgetZip(t, testWidgetManifest, nil)); r.status != http.StatusBadRequest {
		t.Fatalf("not multipart: %d %s", r.status, r.raw)
	}
	big := make([]byte, 3<<20)
	for i := range big {
		big[i] = byte(i*7919 + i>>8) // poorly compressible
	}
	if r := admin.upload("package", big); r.status != http.StatusRequestEntityTooLarge || r.errCode() != CodeTooLarge {
		t.Fatalf("oversize: %d %s", r.status, r.raw)
	}

	// Every user sees the catalog; the files are served with the plugin asset headers.
	c := user.do("GET", "/api/v1/widgets", nil)
	ws, _ := c.body["widgets"].([]any)
	if c.status != 200 || len(ws) != 1 {
		t.Fatalf("catalog: %d %s", c.status, c.raw)
	}
	if w := ws[0].(map[string]any); w["type"] != "x-weather" || w["source"] != "package" || w["element"] != "x-weather-card" ||
		w["script_url"] != "/api/v1/widgets/weather/assets/widget.js" {
		t.Fatalf("catalog entry %v", w)
	}
	a := user.do("GET", "/api/v1/widgets/weather/assets/widget.js", nil)
	if a.status != 200 || a.header.Get("Content-Type") != "text/javascript" || a.header.Get("X-Content-Type-Options") != "nosniff" ||
		a.header.Get("Content-Security-Policy") != scriptAssetCSP || !strings.Contains(string(a.raw), "x-weather-card") {
		t.Fatalf("asset: %d %v %s", a.status, a.header, a.raw)
	}
	for _, p := range []string{"widget.yaml", "install.json", "../weather/widget.js", "%2e%2e/widget.js", "missing.js"} {
		if r := user.do("GET", "/api/v1/widgets/weather/assets/"+p, nil); r.status != http.StatusNotFound {
			t.Errorf("asset %s: %d", p, r.status)
		}
	}

	// Layouts accept the package type and check its config against its schema.
	id, _ := newDash(t, admin, "Eigenes", nil)
	lay := func(cfg map[string]any) map[string]any {
		return map[string]any{"version": 2, "sections": []any{map[string]any{"id": "s", "widgets": []any{
			map[string]any{"id": "a", "type": "x-weather", "w": 2, "h": 1, "config": cfg}}}}}
	}
	if r := admin.do("PUT", layoutPath(id, "desktop"), map[string]any{"revision": 0, "layout": lay(map[string]any{"city": "Köln"})}); r.status != 200 {
		t.Fatalf("package widget: %d %s", r.status, r.raw)
	}
	if r := admin.do("PUT", layoutPath(id, "desktop"), map[string]any{"revision": 1, "layout": lay(map[string]any{"city": "Köln am Rhein, Deutschland"})}); r.status != 400 || r.errCode() != "invalid_config" {
		t.Fatalf("config against schema: %d %s", r.status, r.raw)
	}

	if r := admin.do("DELETE", "/api/v1/admin/widgets/weather", nil); r.status != http.StatusNoContent {
		t.Fatalf("remove: %d %s", r.status, r.raw)
	}
	if r := admin.do("DELETE", "/api/v1/admin/widgets/weather", nil); r.status != http.StatusNotFound {
		t.Fatalf("remove again: %d", r.status)
	}
	if r := user.do("GET", "/api/v1/widgets/weather/assets/widget.js", nil); r.status != http.StatusNotFound {
		t.Fatalf("asset after remove: %d", r.status)
	}
	if r := admin.do("PUT", layoutPath(id, "desktop"), map[string]any{"revision": 1, "layout": lay(nil)}); r.status != 400 || r.errCode() != "unknown_type" {
		t.Fatalf("removed type: %d %s", r.status, r.raw)
	}

	for _, action := range []string{"widget.install", "widget.update", "widget.remove"} {
		if !e.hasAudit(action, "ok") {
			t.Errorf("audit %s missing", action)
		}
	}
}

func TestPluginWidgetsInCatalog(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	user, _ := e.signedIn("anna", false)
	decl := dashboards.WidgetDecl{Title: map[string]string{"de": "Szene", "en": "Scene"}, Element: "sim-scene-widget",
		Sizes: dashboards.WidgetSizes{Min: dashboards.Size{W: 1, H: 1}, Max: dashboards.Size{W: 4, H: 2}}, Binding: "none",
		ConfigSchema: map[string]any{"type": "object", "additionalProperties": false}}
	if err := decl.Validate(); err != nil {
		t.Fatal(err)
	}
	man := plugins.Manifest{ID: "sim", Name: plugins.LocalizedText{"de": "Sim", "en": "Sim"},
		UI: plugins.UI{Widgets: []plugins.Widget{{Type: "scene", Script: "ui/scene.js", WidgetDecl: decl}}}}
	e.plugins.addPlugin(plugins.PluginStatus{ID: "sim", Name: man.Name, Enabled: true, Manifest: man})
	e.plugins.assets["sim/ui/scene.js"] = "customElements.define('sim-scene-widget', class extends HTMLElement {});"
	e.plugins.assets["sim/ui/page.js"] = "page"

	c := user.do("GET", "/api/v1/widgets", nil)
	ws, _ := c.body["widgets"].([]any)
	if c.status != 200 || len(ws) != 1 {
		t.Fatalf("catalog: %d %s", c.status, c.raw)
	}
	if w := ws[0].(map[string]any); w["type"] != "p-sim-scene" || w["source"] != "plugin" || w["origin"] != "sim" ||
		w["script_url"] != "/api/v1/plugins/sim/assets/ui/scene.js" {
		t.Fatalf("entry %v", w)
	}
	// The widget script is served to a user without plugin rights; other UI files are not.
	if r := user.do("GET", "/api/v1/plugins/sim/assets/ui/scene.js", nil); r.status != 200 {
		t.Fatalf("widget script: %d %s", r.status, r.raw)
	}
	if r := user.do("GET", "/api/v1/plugins/sim/assets/ui/page.js", nil); r.status != 404 {
		t.Fatalf("other plugin file: %d", r.status)
	}
	// GET /plugins names the widget types of the plugins it lists.
	if v := viewPluginUI(man, plugins.OriginBundled, pluginRights{admin: true}); strings.Join(v.Widgets, ",") != "p-sim-scene" || !v.empty() {
		t.Fatalf("plugin UI view %+v", v)
	}

	id, _ := newDash(t, admin, "Eigenes", nil)
	lay := func(cfg map[string]any) map[string]any {
		return map[string]any{"version": 2, "sections": []any{map[string]any{"id": "s", "widgets": []any{
			map[string]any{"id": "a", "type": "p-sim-scene", "w": 1, "h": 1, "config": cfg}}}}}
	}
	if r := admin.do("PUT", layoutPath(id, "phone"), map[string]any{"revision": 0, "layout": lay(nil)}); r.status != 200 {
		t.Fatalf("plugin widget: %d %s", r.status, r.raw)
	}
	if r := admin.do("PUT", layoutPath(id, "phone"), map[string]any{"revision": 1, "layout": lay(map[string]any{"x": 1})}); r.status != 400 || r.errCode() != "invalid_config" {
		t.Fatalf("plugin widget config: %d %s", r.status, r.raw)
	}

	// A disabled plugin's widgets leave the catalog, layouts and its script is no longer served.
	_ = e.plugins.setEnabled("sim", false)
	if c := user.do("GET", "/api/v1/widgets", nil); strings.Contains(string(c.raw), "p-sim-scene") {
		t.Fatalf("disabled plugin listed: %s", c.raw)
	}
	if r := user.do("GET", "/api/v1/plugins/sim/assets/ui/scene.js", nil); r.status != 404 {
		t.Fatalf("widget script of a disabled plugin: %d", r.status)
	}
	// The stored widget may stay unchanged (the rest of the layout can still
	// be saved); a changed one of the unknown type is refused.
	if r := admin.do("PUT", layoutPath(id, "phone"), map[string]any{"revision": 1, "layout": lay(nil)}); r.status != 200 {
		t.Fatalf("unchanged disabled plugin widget in layout: %d %s", r.status, r.raw)
	}
	if r := admin.do("PUT", layoutPath(id, "phone"), map[string]any{"revision": 2, "layout": lay(map[string]any{"label": "x"})}); r.status != 400 || r.errCode() != "unknown_type" {
		t.Fatalf("changed disabled plugin widget in layout: %d %s", r.status, r.raw)
	}
}
