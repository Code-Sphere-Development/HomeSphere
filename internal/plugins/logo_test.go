package plugins

import (
	"os"
	"path/filepath"
	"testing"
)

// logoFor loads exampleManifest with `logo: <rel>` and the given extra files.
func logoFor(t *testing.T, rel string, files map[string][]byte) string {
	t.Helper()
	dir := writePluginDir(t, exampleManifest+"logo: "+rel+"\n")
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m, err := LoadManifest(dir)
	if err != nil {
		t.Fatalf("a bad logo must not fail the manifest: %v", err)
	}
	return m.Logo
}

func TestManifestLogo(t *testing.T) {
	svg := []byte("<svg/>")
	cases := map[string]struct {
		rel   string
		files map[string][]byte
		want  string
	}{
		"valid svg":     {"ui/logo.svg", map[string][]byte{"ui/logo.svg": svg}, "ui/logo.svg"},
		"valid webp":    {"ui/l.webp", map[string][]byte{"ui/l.webp": svg}, "ui/l.webp"},
		"cleaned":       {"./ui//logo.png", map[string][]byte{"ui/logo.png": svg}, "ui/logo.png"},
		"missing":       {"ui/none.svg", nil, ""},
		"traversal":     {"../logo.svg", nil, ""},
		"absolute":      {"/etc/logo.svg", nil, ""},
		"bad extension": {"ui/logo.gif", map[string][]byte{"ui/logo.gif": svg}, ""},
		"too large":     {"ui/big.svg", map[string][]byte{"ui/big.svg": make([]byte, MaxLogoBytes+1)}, ""},
		"max size":      {"ui/ok.svg", map[string][]byte{"ui/ok.svg": make([]byte, MaxLogoBytes)}, "ui/ok.svg"},
		"directory":     {"ui/d.svg", map[string][]byte{"ui/d.svg/x": svg}, ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := logoFor(t, c.rel, c.files); got != c.want {
				t.Fatalf("Logo = %q, want %q", got, c.want)
			}
		})
	}
}

func TestAssetServesLogoWithETag(t *testing.T) {
	dir := writePluginDir(t, exampleManifest+"logo: brand/logo.svg\n")
	if err := os.MkdirAll(filepath.Join(dir, "brand"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "brand/logo.svg"), []byte("<svg/>"), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := LoadManifest(dir)
	if err != nil || m.Logo != "brand/logo.svg" {
		t.Fatalf("manifest: %v %q", err, m.Logo)
	}
	h := NewHost(HostConfig{}, nil, nil, nil, nil)
	h.plugins[m.ID] = &plugin{man: m}
	rec := serve(h, "simulator", "brand/logo.svg")
	if rec.Code != 200 || rec.Header().Get("ETag") == "" || rec.Header().Get("Content-Type") != "image/svg+xml" {
		t.Fatalf("logo: %d %v", rec.Code, rec.Header())
	}
	if rec := serve(h, "simulator", "brand/other.svg"); rec.Code != 404 {
		t.Fatalf("other file outside ui/: %d", rec.Code)
	}
	// Grown past the limit after loading: no longer served.
	if err := os.WriteFile(filepath.Join(dir, "brand/logo.svg"), make([]byte, MaxLogoBytes+1), 0o644); err != nil {
		t.Fatal(err)
	}
	if rec := serve(h, "simulator", "brand/logo.svg"); rec.Code != 404 {
		t.Fatalf("oversized logo served: %d", rec.Code)
	}
}
