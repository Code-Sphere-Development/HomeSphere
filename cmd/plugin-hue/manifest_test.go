package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"smarthome/internal/plugins"
)

// loadManifest loads plugins/hue/plugin.yaml with a stand-in for the binary
// that make build creates, and returns the manifest and the source directory.
func loadManifest(t *testing.T) (plugins.Manifest, string) {
	t.Helper()
	src := filepath.Join("..", "..", "plugins", "hue")
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(src)); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(dir, "plugin-hue"))
	if err := os.WriteFile(filepath.Join(dir, "plugin-hue"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	m, err := plugins.LoadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	return m, src
}

func readTexts(t *testing.T, src string) map[string]map[string]string {
	t.Helper()
	texts := map[string]map[string]string{}
	for _, lang := range []string{"de", "en"} {
		b, err := os.ReadFile(filepath.Join(src, "i18n", lang+".json"))
		if err != nil {
			t.Fatal(err)
		}
		tx := map[string]string{}
		if err := json.Unmarshal(b, &tx); err != nil {
			t.Fatal(err)
		}
		texts[lang] = tx
	}
	return texts
}

// TestManifestValid: the manifest loads, the page and every action are
// admin-only, and the configuration schema has texts in both languages.
func TestManifestValid(t *testing.T) {
	m, src := loadManifest(t)
	if m.ID != "hue" || !m.Builtin || m.Executable != "plugin-hue" || len(m.Needs) != 0 {
		t.Errorf("manifest = %+v", m)
	}
	if len(m.UI.Pages) != 1 || m.UI.Pages[0].ID != "hue" || m.UI.Pages[0].Element != "hue-page" || m.UI.Pages[0].Min != plugins.MinAdmin ||
		m.UI.Pages[0].Title["de"] == "" || m.UI.Pages[0].Title["en"] == "" {
		t.Errorf("pages = %+v", m.UI.Pages)
	}
	got := map[string]bool{}
	for _, a := range m.UI.Actions {
		got[a.ID] = true
		if a.Min != plugins.MinAdmin {
			t.Errorf("action %s: min %q, want admin", a.ID, a.Min)
		}
	}
	for _, want := range []string{"discover", "pair", "status", "unpair"} {
		if !got[want] {
			t.Errorf("action %s missing", want)
		}
	}
	raw, err := os.ReadFile(filepath.Join(src, "schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Required   []string                          `json:"required"`
		Properties map[string]struct{ Title string } `json:"properties"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	if len(schema.Required) != 0 || schema.Properties["bridge_host"].Title == "" {
		t.Errorf("schema = %+v", schema)
	}
	for lang, tx := range readTexts(t, src) {
		for name, p := range schema.Properties {
			if tx[p.Title] == "" {
				t.Errorf("%s: no text for %s (%s)", lang, p.Title, name)
			}
		}
	}
}

// TestPageTextsComplete: the page script only uses texts that exist in
// German and English (also the error codes the plugin can send), both
// languages have the same keys, and the script builds no HTML strings.
func TestPageTextsComplete(t *testing.T) {
	_, src := loadManifest(t)
	texts := readTexts(t, src)
	for k := range texts["de"] {
		if texts["en"][k] == "" {
			t.Errorf("en lacks %s", k)
		}
	}
	for k := range texts["en"] {
		if texts["de"][k] == "" {
			t.Errorf("de lacks %s", k)
		}
	}
	b, err := os.ReadFile(filepath.Join(src, "ui", "hue-page.js"))
	if err != nil {
		t.Fatal(err)
	}
	js := string(b)
	for _, k := range regexp.MustCompile("['`](hue\\.[A-Za-z0-9_.]*[A-Za-z0-9_])['`]").FindAllStringSubmatch(js, -1) {
		for lang, tx := range texts {
			if tx[k[1]] == "" {
				t.Errorf("hue-page.js uses %s: no %s text", k[1], lang)
			}
		}
	}
	// the error codes the plugin reports in the pairing status and actions
	for _, code := range []string{"link_button_not_pressed", "bridge_unreachable", "certificate_mismatch", "not_a_hue_bridge", "save_failed", "invalid_args", "discovery_failed"} {
		for lang, tx := range texts {
			if tx["hue.err."+code] == "" {
				t.Errorf("no %s text for hue.err.%s", lang, code)
			}
		}
	}
	for _, bad := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "import "} {
		if strings.Contains(js, bad) {
			t.Errorf("hue-page.js contains %q", bad)
		}
	}
}
