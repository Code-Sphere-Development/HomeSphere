package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"smarthome/internal/plugins"
)

// TestManifestValid loads plugins/hass/plugin.yaml (with a stand-in for the
// binary that make build creates) and checks the configuration schema.
func TestManifestValid(t *testing.T) {
	src := filepath.Join("..", "..", "plugins", "hass")
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(src)); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(dir, "plugin-hass"))
	if err := os.WriteFile(filepath.Join(dir, "plugin-hass"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	m, err := plugins.LoadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "hass" || m.Builtin || m.Executable != "plugin-hass" {
		t.Errorf("manifest = %+v", m)
	}
	raw, err := os.ReadFile(filepath.Join(src, "schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Required   []string `json:"required"`
		Properties map[string]struct {
			Type    string          `json:"type"`
			Format  string          `json:"format"`
			Enum    []string        `json:"enum"`
			Default json.RawMessage `json:"default"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	p := schema.Properties
	if p["url"].Format != "uri" || p["token"].Format != "password" || string(p["mode"].Default) != `"`+modeReadOnly+`"` ||
		len(p["mode"].Enum) != 2 || p["exclude_domains"].Type != "array" {
		t.Errorf("schema properties = %+v", p)
	}
	var excl []string
	if err := json.Unmarshal(p["exclude_domains"].Default, &excl); err != nil || !slices.Equal(excl, defaultExcludeDomains) {
		t.Errorf("exclude_domains default = %s, want %v (%v)", p["exclude_domains"].Default, defaultExcludeDomains, err)
	}
	req := map[string]bool{}
	for _, r := range schema.Required {
		req[r] = true
	}
	if !req["url"] || !req["token"] || req["mode"] {
		t.Errorf("required = %v", schema.Required)
	}
}
