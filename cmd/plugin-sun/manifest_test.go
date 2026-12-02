package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"smarthome/internal/plugins"
)

// TestManifestValid loads plugins/sun/plugin.yaml (with a stand-in for the
// binary that make build creates).
func TestManifestValid(t *testing.T) {
	src := filepath.Join("..", "..", "plugins", "sun")
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(src)); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(dir, "plugin-sun"))
	if err := os.WriteFile(filepath.Join(dir, "plugin-sun"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	m, err := plugins.LoadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "sun" || !m.Builtin || m.Executable != "plugin-sun" || m.Name["de"] != "Sonne" || m.Name["en"] != "Sun" {
		t.Errorf("manifest = %+v", m)
	}
	if !m.NeedsContains(plugins.NeedLocation) || m.NeedsContains(plugins.NeedMQTT) || len(m.Devices) != 0 {
		t.Errorf("needs = %v, devices = %v: the sun needs the location and nothing else", m.Needs, m.Devices)
	}
}

// TestShippedInTheImage checks that the plugin is built by make build and
// by the Docker image build and that the image's plugin tree contains it.
func TestShippedInTheImage(t *testing.T) {
	read := func(parts ...string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(append([]string{"..", ".."}, parts...)...))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for file, wants := range map[string][]string{
		"Makefile": {"go build -o plugins/sun/plugin-sun ./cmd/plugin-sun"},
		filepath.Join("deploy", "Dockerfile"): {
			"-o /out/plugin-sun ./cmd/plugin-sun", "for id in zigbee sun; do", "/out/plugins/sun/plugin-sun"},
		".gitignore":    {"/plugins/sun/plugin-sun"},
		".dockerignore": {"plugins/sun/plugin-sun"},
	} {
		content := read(file)
		for _, w := range wants {
			if !strings.Contains(content, w) {
				t.Errorf("%s does not contain %q", file, w)
			}
		}
	}
}
