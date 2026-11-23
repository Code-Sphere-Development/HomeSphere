package plugins

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// assetHost returns a host knowing one plugin "simulator" built from a
// writePluginDir directory with extra files added.
func assetHost(t *testing.T, extra map[string]string) (*Host, string) {
	t.Helper()
	dir := writePluginDir(t, exampleManifest)
	for name, body := range extra {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m, err := LoadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	h := NewHost(HostConfig{}, nil, nil, nil, nil)
	h.plugins[m.ID] = &plugin{man: m}
	return h, dir
}

func serve(h *Host, pluginID, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeAsset(rec, httptest.NewRequest(http.MethodGet, "/x", nil), pluginID, path)
	return rec
}

func TestAssetServesScriptWithHeaders(t *testing.T) {
	h, _ := assetHost(t, map[string]string{"ui/control.js": "console.log(1)", "ui/style.css": "a{}", "ui/d.json": "{}",
		"ui/i.svg": "<svg/>", "ui/p.png": "x", "ui/f.woff2": "x", "ui/sub/x.js": "x"})
	for path, ct := range map[string]string{"ui/control.js": "text/javascript", "ui/style.css": "text/css",
		"ui/d.json": "application/json", "ui/i.svg": "image/svg+xml", "ui/p.png": "image/png", "ui/f.woff2": "font/woff2",
		"ui/sub/x.js": "text/javascript"} {
		rec := serve(h, "simulator", path)
		if rec.Code != 200 {
			t.Errorf("%s: status %d", path, rec.Code)
			continue
		}
		if got := rec.Header().Get("Content-Type"); got != ct {
			t.Errorf("%s: Content-Type %q, want %q", path, got, ct)
		}
		if rec.Header().Get("Cache-Control") != "no-cache" {
			t.Errorf("%s: Cache-Control %q", path, rec.Header().Get("Cache-Control"))
		}
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: missing nosniff", path)
		}
	}
}

func TestAssetPathTraversalRejected(t *testing.T) {
	h, _ := assetHost(t, nil)
	for _, p := range []string{"../plugin.yaml", "ui/../plugin.yaml", "ui/../../x.js", "/etc/passwd", "ui/%2e%2e/plugin.yaml",
		"ui\\..\\plugin.yaml", "", "ui/", "ui", "ui/nonexistent.js", "ui/\x00.js"} {
		if rec := serve(h, "simulator", p); rec.Code != 404 {
			t.Errorf("%q: status %d, want 404", p, rec.Code)
		}
	}
	if rec := serve(h, "nosuchplugin", "ui/control.js"); rec.Code != 404 {
		t.Errorf("unknown plugin: status %d", rec.Code)
	}
}

func TestAssetOnlyFromUIDir(t *testing.T) {
	h, _ := assetHost(t, map[string]string{"secret.js": "x", "i18n/de.css": "x", "ui/notes.txt": "x", "ui/run.sh": "x"})
	// (The translation files themselves are served: TestAssetTranslationFiles.)
	for _, p := range []string{"plugin.yaml", "schema.json", "plugin-simulator", "secret.js", "i18n/de.css"} {
		if rec := serve(h, "simulator", p); rec.Code != 404 {
			t.Errorf("%s: status %d, want 404", p, rec.Code)
		}
	}
	// Unknown extensions are not served even from ui/.
	for _, p := range []string{"ui/notes.txt", "ui/run.sh"} {
		if rec := serve(h, "simulator", p); rec.Code != 404 {
			t.Errorf("%s: status %d, want 404", p, rec.Code)
		}
	}
}

func TestAssetSymlinkEscapingUIRejected(t *testing.T) {
	h, dir := assetHost(t, map[string]string{"outside.js": "secret"})
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "o.js"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{
		"ui/file.js":  filepath.Join(outside, "o.js"), // absolute, outside the plugin
		"ui/rel.js":   "../outside.js",                // relative, still in the plugin dir but outside ui/
		"ui/yaml.css": "../plugin.yaml",
	} {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
		if rec := serve(h, "simulator", name); rec.Code != 404 {
			t.Errorf("%s: status %d, want 404", name, rec.Code)
		}
	}
	if err := os.Symlink(outside, filepath.Join(dir, "ui", "dir")); err != nil {
		t.Fatal(err)
	}
	if rec := serve(h, "simulator", "ui/dir/o.js"); rec.Code != 404 {
		t.Errorf("symlinked directory: status %d, want 404", rec.Code)
	}
	// A symlink staying inside ui/ is fine.
	if err := os.WriteFile(filepath.Join(dir, "ui", "real.js"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real.js", filepath.Join(dir, "ui", "alias.js")); err != nil {
		t.Fatal(err)
	}
	if rec := serve(h, "simulator", "ui/alias.js"); rec.Code != 200 {
		t.Errorf("symlink inside ui/: status %d, want 200", rec.Code)
	}
}

func TestAssetManifestScriptOutsideUIDir(t *testing.T) {
	manifest := `id: simulator
name: {de: Simulator, en: Simulator}
version: 0.1.0
protocol: 1
executable: plugin-simulator
ui:
  pages: [{id: control, title: {de: A, en: A}, icon: "mdi:x", element: sim-control-page, script: page.js}]
`
	dir := t.TempDir()
	for n, b := range map[string]string{"plugin.yaml": manifest, "plugin-simulator": "#!/bin/sh\n", "page.js": "x", "other.js": "x"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(b), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m, err := LoadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	h := NewHost(HostConfig{}, nil, nil, nil, nil)
	h.plugins[m.ID] = &plugin{man: m}
	if rec := serve(h, "simulator", "page.js"); rec.Code != 200 {
		t.Errorf("manifest script: status %d, want 200", rec.Code)
	}
	if rec := serve(h, "simulator", "other.js"); rec.Code != 404 {
		t.Errorf("other file: status %d, want 404", rec.Code)
	}
}

func TestAssetUIDirSymlinkRejected(t *testing.T) {
	h, dir := assetHost(t, nil)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "o.js"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(dir, "ui")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "ui")); err != nil {
		t.Fatal(err)
	}
	if rec := serve(h, "simulator", "ui/o.js"); rec.Code != 404 {
		t.Errorf("status %d, want 404", rec.Code)
	}
}

func TestAssetTranslationFiles(t *testing.T) {
	h, _ := assetHost(t, map[string]string{"i18n/de.json": `{"sim.title":"Simulator"}`, "i18n/fr.json": "{}", "i18n/other.json": "{}"})
	rec := serve(h, "simulator", "i18n/de.json")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/json" || rec.Body.String() != `{"sim.title":"Simulator"}` {
		t.Fatalf("de.json: %d %q %s", rec.Code, rec.Header().Get("Content-Type"), rec.Body)
	}
	// Only the languages the core offers, nothing else from the directory.
	for _, p := range []string{"i18n/fr.json", "i18n/other.json", "plugin.yaml"} {
		if rec := serve(h, "simulator", p); rec.Code != http.StatusNotFound {
			t.Errorf("%s: %d", p, rec.Code)
		}
	}
}
