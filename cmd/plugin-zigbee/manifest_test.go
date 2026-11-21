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

// TestManifestValid loads plugins/zigbee/plugin.yaml (with a stand-in for the
// binary that make build creates) and checks the configuration schema and
// that every title key has a German and an English text.
func TestManifestValid(t *testing.T) {
	src := filepath.Join("..", "..", "plugins", "zigbee")
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(src)); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(dir, "plugin-zigbee"))
	if err := os.WriteFile(filepath.Join(dir, "plugin-zigbee"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	m, err := plugins.LoadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "zigbee" || !m.Builtin || m.Executable != "plugin-zigbee" || !m.NeedsContains(plugins.NeedMQTT) ||
		len(m.MQTTTopics) != 1 || m.MQTTTopics[0] != "zigbee2mqtt" {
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
			Title   string          `json:"title"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	p := schema.Properties
	if len(schema.Required) != 0 || p["mqtt_password"].Format != "password" || string(p["mode"].Default) != `"builtin"` ||
		len(p["mode"].Enum) != 2 || len(p["level"].Enum) != 3 || string(p["base_topic"].Default) != `"zigbee2mqtt"` ||
		string(p["channel"].Default) != "11" || string(p["restore_settings"].Default) != `"auto"` {
		t.Errorf("schema properties = %+v", p)
	}
	for _, lang := range []string{"de", "en"} {
		var texts map[string]string
		b, err := os.ReadFile(filepath.Join(src, "i18n", lang+".json"))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, &texts); err != nil {
			t.Fatal(err)
		}
		for name, prop := range p {
			if texts[prop.Title] == "" {
				t.Errorf("%s: no text for %s (%s)", lang, prop.Title, name)
			}
			for _, e := range prop.Enum {
				if texts[prop.Title+"."+e] == "" {
					t.Errorf("%s: no text for %s.%s", lang, prop.Title, e)
				}
			}
		}
	}
}

// TestZigbeeManifestPagesValid: the four pages exist with their scripts, are
// admin-only like every action, and the UI scripts only import files that
// exist and only use texts that exist in German and English.
func TestZigbeeManifestPagesValid(t *testing.T) {
	src := filepath.Join("..", "..", "plugins", "zigbee")
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(src)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin-zigbee"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	m, err := plugins.LoadManifest(dir) // checks that every page script exists
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"overview": "zigbee-overview-page", "pair": "zigbee-pairing-page", "device": "zigbee-device-page", "map": "zigbee-map-page"}
	if len(m.UI.Pages) != len(want) {
		t.Fatalf("pages = %+v, want %d", m.UI.Pages, len(want))
	}
	for _, p := range m.UI.Pages {
		if want[p.ID] != p.Element || p.Min != plugins.MinAdmin || p.Title["de"] == "" || p.Title["en"] == "" {
			t.Errorf("page %+v", p)
		}
		delete(want, p.ID)
	}
	if len(want) != 0 {
		t.Errorf("missing pages: %v", want)
	}
	for _, a := range m.UI.Actions {
		if a.Min != plugins.MinAdmin {
			t.Errorf("action %s: min %q, want admin", a.ID, a.Min)
		}
	}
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
	files, err := filepath.Glob(filepath.Join(src, "ui", "*.js"))
	if err != nil || len(files) == 0 {
		t.Fatalf("ui files: %v %v", files, err)
	}
	importRE := regexp.MustCompile(`from '\./([^']+)'`)
	keyRE := regexp.MustCompile("['`](zigbee\\.[A-Za-z0-9_.]*[A-Za-z0-9_])['`]")
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range importRE.FindAllStringSubmatch(string(b), -1) {
			if _, err := os.Stat(filepath.Join(src, "ui", imp[1])); err != nil {
				t.Errorf("%s imports a missing file: %v", filepath.Base(f), err)
			}
		}
		for _, k := range keyRE.FindAllStringSubmatch(string(b), -1) {
			for lang, tx := range texts {
				if tx[k[1]] == "" {
					t.Errorf("%s uses %s: no %s text", filepath.Base(f), k[1], lang)
				}
			}
		}
		if strings.Contains(string(b), "innerHTML") {
			t.Errorf("%s uses innerHTML", filepath.Base(f))
		}
	}
	// Keys built at run time: every value of these families has a text.
	for _, fam := range [][]string{
		{"zigbee.signal.", "good", "fair", "weak", "unknown"},
		{"zigbee.type.", "Coordinator", "Router", "EndDevice"},
		{"zigbee.interview.", "PENDING", "IN_PROGRESS", "SUCCESSFUL", "FAILED"},
		{"zigbee.ota.state.", "up_to_date", "available", "failed", "updating", "unknown", "not_supported"},
		{"zigbee.pair.stage.", stageJoined, stageInterviewing, stageDone, stageFailed},
		{"zigbee.hint.", hintFewRouters, hintWeakLink, hintCoordOverloaded, hintMissingFromMap},
		{"zigbee.err.", "level_too_low", "invalid_name", "name_taken"},
	} {
		for _, v := range fam[1:] {
			for lang, tx := range texts {
				if tx[fam[0]+v] == "" {
					t.Errorf("no %s text for %s%s", lang, fam[0], v)
				}
			}
		}
	}
}
