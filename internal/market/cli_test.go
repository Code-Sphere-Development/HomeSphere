package market

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"smarthome/internal/pluginpkg"
)

func run(t *testing.T, env map[string]string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errb bytes.Buffer
	code = RunCLI(args, &out, &errb, func(k string) string { return env[k] }, http.DefaultClient)
	return code, out.String(), errb.String()
}

func write(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

func pluginDir(t *testing.T, builtin bool) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "demo")
	y := "id: demo\nname: {de: Demo, en: Demo}\nversion: 1.0.0\nprotocol: 1\nexecutable: demo.sh\n"
	if builtin {
		y += "builtin: true\n"
	}
	write(t, filepath.Join(dir, "plugin.yaml"), y, 0o644)
	write(t, filepath.Join(dir, "demo.sh"), "#!/bin/sh\n", 0o755)
	write(t, filepath.Join(dir, "ui/page.js"), "// page\n", 0o644)
	return dir
}

func widgetDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "weather")
	write(t, filepath.Join(dir, "widget.yaml"), "id: weather\nversion: 1.0.0\ntitle: {de: Wetter, en: Weather}\nicon: \"mdi:weather-cloudy\"\nelement: x-weather-card\nmodule: widget.js\nsizes: {min: {w: 2, h: 1}, max: {w: 6, h: 3}, default: {desktop: {w: 4, h: 2}}}\nbinding: capability\ndisplay_types: [temperature]\n", 0o644)
	write(t, filepath.Join(dir, "widget.js"), "export {}\n", 0o644)
	write(t, filepath.Join(dir, "i18n/de.json"), "{}\n", 0o644)
	return dir
}

// source builds a signed-ready source directory and returns it with the
// packages.yaml path and the keys.
func source(t *testing.T) (work, out, yamlPath string) {
	t.Helper()
	work = t.TempDir()
	out = filepath.Join(work, "public")
	if code, _, e := run(t, nil, "pack", pluginDir(t, false), "--type", "plugin", "--out", filepath.Join(work, "demo.tar.gz")); code != 0 {
		t.Fatalf("pack plugin: %s", e)
	}
	if code, _, e := run(t, nil, "pack", widgetDir(t), "--type", "widget", "--out", filepath.Join(work, "weather.zip")); code != 0 {
		t.Fatalf("pack widget: %s", e)
	}
	write(t, filepath.Join(work, "icon.png"), "png-bytes", 0o644)
	yamlPath = filepath.Join(work, "packages.yaml")
	write(t, yamlPath, `name: Test-Quelle
packages:
  - type: plugin
    id: demo
    name: {de: Demo}
    icon: {url: "http://example.invalid/icon.png", file: icon.png}
    versions:
      - version: 1.0.0
        released: "2026-11-01"
        artifacts:
          - {platform: any, url: "http://example.invalid/demo.tar.gz", file: demo.tar.gz}
  - type: widget
    id: weather
    name: {de: Wetter}
    versions:
      - version: 1.0.0
        released: "2026-11-02"
        artifacts:
          - {platform: any, url: "http://example.invalid/weather.zip", file: weather.zip}
`, 0o644)
	return work, out, yamlPath
}

func TestKeygenWritesNoFile(t *testing.T) {
	cwd := t.TempDir()
	t.Chdir(cwd)
	code, out, errs := run(t, nil, "keygen")
	if code != 0 {
		t.Fatal(errs)
	}
	sk, err := ParseSecretKey(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(errs, sk.Public().String()) || strings.Contains(errs, "secret") {
		t.Errorf("stderr = %q", errs)
	}
	if entries, _ := os.ReadDir(cwd); len(entries) != 0 {
		t.Errorf("keygen wrote files: %v", entries)
	}
}

func TestSignNeedsKeyEnv(t *testing.T) {
	code, _, errs := run(t, nil, "sign", t.TempDir())
	if code != 2 || !strings.Contains(errs, SecretKeyEnv) {
		t.Errorf("code=%d stderr=%q", code, errs)
	}
}

func TestIndexSignVerifyRoundTrip(t *testing.T) {
	_, out, yamlPath := source(t)
	if code, _, e := run(t, nil, "index", yamlPath, "--out", out); code != 0 {
		t.Fatal(e)
	}
	_, sk, pk := keyEnv(t)
	if code, _, e := run(t, map[string]string{SecretKeyEnv: sk}, "sign", out); code != 0 {
		t.Fatal(e)
	}
	code, stdout, e := run(t, nil, "verify", out, "--key", pk)
	if code != 0 || !strings.Contains(stdout, "Seriennummer 1, 2 Pakete") {
		t.Fatalf("verify dir: code=%d out=%q err=%q", code, stdout, e)
	}
	raw, _ := os.ReadFile(filepath.Join(out, "index.json"))
	if strings.Contains(string(raw), `"file"`) || !strings.HasSuffix(string(raw), "}\n") || !strings.Contains(string(raw), "\n  \"packages\"") {
		t.Errorf("index.json shape: %s", raw)
	}

	srv := httptest.NewServer(http.FileServer(http.Dir(out)))
	defer srv.Close()
	if code, stdout, e := run(t, nil, "verify", srv.URL, "--key", pk); code != 0 || !strings.Contains(stdout, "OK") {
		t.Fatalf("verify url: code=%d out=%q err=%q", code, stdout, e)
	}
}

func keyEnv(t *testing.T) (env map[string]string, sk, pk string) {
	t.Helper()
	s, p, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{SecretKeyEnv: s.String()}, s.String(), p.String()
}

func TestIndexDownloadsWithoutFile(t *testing.T) {
	work, out, _ := source(t)
	tgz, _ := os.ReadFile(filepath.Join(work, "demo.tar.gz"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(tgz) }))
	defer srv.Close()
	y := filepath.Join(work, "dl.yaml")
	write(t, y, "name: Q\npackages:\n  - type: plugin\n    id: demo\n    name: {de: Demo}\n    versions:\n      - version: 1.0.0\n        released: \"2026-11-01\"\n        artifacts:\n          - {platform: any, url: \""+srv.URL+"/x\"}\n", 0o644)
	if code, _, e := run(t, nil, "index", y, "--out", out); code != 0 {
		t.Fatal(e)
	}
	raw, _ := os.ReadFile(filepath.Join(out, "index.json"))
	idx, err := ParseIndex(raw)
	if err != nil || idx.Packages[0].Versions[0].Artifacts[0].SHA256 != sha256Hex(tgz) {
		t.Fatalf("idx=%+v err=%v", idx, err)
	}
}

func TestIndexIncrementsSerial(t *testing.T) {
	_, out, yamlPath := source(t)
	for want := int64(1); want <= 3; want++ {
		if code, _, e := run(t, nil, "index", yamlPath, "--out", out); code != 0 {
			t.Fatal(e)
		}
		raw, _ := os.ReadFile(filepath.Join(out, "index.json"))
		idx, err := ParseIndex(raw)
		if err != nil || idx.Serial != want {
			t.Fatalf("serial = %d, want %d (err %v)", idx.Serial, want, err)
		}
	}
}

func TestVerifyDetectsTamper(t *testing.T) {
	_, out, yamlPath := source(t)
	env, _, pk := keyEnv(t)
	run(t, nil, "index", yamlPath, "--out", out)
	if code, _, e := run(t, env, "sign", out); code != 0 {
		t.Fatal(e)
	}
	p := filepath.Join(out, "index.json")
	raw, _ := os.ReadFile(p)
	write(t, p, strings.Replace(string(raw), "Test-Quelle", "Fremde-Quelle", 1), 0o644)
	if code, _, e := run(t, nil, "verify", out, "--key", pk); code != 1 || !strings.Contains(e, "Signatur") {
		t.Errorf("code=%d stderr=%q", code, e)
	}
}

func TestPackRefusesBuiltin(t *testing.T) {
	code, _, e := run(t, nil, "pack", pluginDir(t, true), "--type", "plugin", "--out", filepath.Join(t.TempDir(), "x.tar.gz"))
	if code != 1 || !strings.Contains(e, "builtin") {
		t.Errorf("code=%d stderr=%q", code, e)
	}
}

func TestPackPluginRoundTripsThroughExtract(t *testing.T) {
	dir := pluginDir(t, false)
	tgz := filepath.Join(t.TempDir(), "p.tar.gz")
	code, out, e := run(t, nil, "pack", dir, "--type", "plugin", "--out", tgz)
	if code != 0 {
		t.Fatal(e)
	}
	f, err := os.Open(tgz)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	dst := t.TempDir()
	if err := pluginpkg.ExtractTarGz(f, dst, pluginpkg.PluginLimits); err != nil {
		t.Fatal(err)
	}
	if err := pluginpkg.CheckTree(dst, pluginpkg.PluginLimits); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dst, "demo.sh")); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(filepath.Join(dst, "ui/page.js")); err != nil {
		t.Error(err)
	}
	raw, _ := os.ReadFile(tgz)
	if want := sha256Hex(raw); !strings.HasPrefix(out, want+" ") {
		t.Errorf("printed %q, want sha %s", out, want)
	}
}

func TestPackTemplateAndOutInsidePlugin(t *testing.T) {
	d := t.TempDir()
	good := filepath.Join(d, "good.json")
	write(t, good, templateJSON("wohnzimmer", "x-weather"), 0o644)
	if code, _, e := run(t, nil, "pack", good, "--type", "template", "--out", filepath.Join(d, "o.json")); code != 0 {
		t.Fatal(e)
	}
	for name, data := range map[string]string{
		"format":       strings.Replace(templateJSON("wohnzimmer", "clock"), `"format": 1`, `"format": 2`, 1),
		"real id":      strings.Replace(templateJSON("wohnzimmer", "clock"), `"slot": "licht"`, `"capability_id": "c1"`, 1),
		"unknown type": templateJSON("wohnzimmer", "toaster"),
	} {
		bad := filepath.Join(d, "bad.json")
		write(t, bad, data, 0o644)
		if code, _, _ := run(t, nil, "pack", bad, "--type", "template", "--out", filepath.Join(d, "o2.json")); code != 1 {
			t.Errorf("bad template accepted: %s", name)
		}
	}
	pd := pluginDir(t, false)
	if code, _, _ := run(t, nil, "pack", pd, "--type", "plugin", "--out", filepath.Join(pd, "o.tar.gz")); code != 1 {
		t.Errorf("out inside plugin dir accepted")
	}
}

// templateJSON is template id with a light slot and a widget of type extra.
func templateJSON(id, extra string) string {
	return `{"format": 1, "id": "` + id + `", "title": {"de": "Wohnzimmer", "en": "Living room"},
  "slots": [{"id": "licht", "kind": "capability", "capability_type": "light", "label": {"de": "Licht", "en": "Light"}}],
  "layout": {"version": 2, "sections": [{"id": "s1", "title": "", "widgets": [
    {"id": "w1", "type": "light", "w": 2, "h": 1, "slot": "licht"},
    {"id": "w2", "type": "` + extra + `", "w": 2, "h": 2}]}]}}`
}

func TestUsageErrors(t *testing.T) {
	for _, args := range [][]string{nil, {"bogus"}, {"pack"}, {"pack", "x", "--type", "plugin"}, {"verify", "x"}} {
		if code, _, _ := run(t, nil, args...); code != 2 {
			t.Errorf("%v: code %d, want 2", args, code)
		}
	}
}
