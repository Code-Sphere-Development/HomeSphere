package main

import (
	"os"
	"path/filepath"
	"testing"

	"smarthome/internal/plugins"
)

// TestManifestValid loads plugins/simulator/plugin.yaml (with a stand-in for
// the binary that make build creates) and checks the actions the control page
// and the tests rely on are declared.
func TestManifestValid(t *testing.T) {
	src := filepath.Join("..", "..", "plugins", "simulator")
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(src)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin-simulator"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	m, err := plugins.LoadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, a := range m.UI.Actions {
		got[a.ID] = true
	}
	for _, id := range []string{"trigger_event", "set_failure_mode", "list_devices", "crash"} {
		if !got[id] {
			t.Errorf("action %s not declared", id)
		}
	}
	if len(m.UI.Pages) != 1 || m.UI.Pages[0].Element != "sim-control-page" {
		t.Errorf("pages = %+v", m.UI.Pages)
	}
}
