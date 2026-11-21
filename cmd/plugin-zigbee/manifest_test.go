package main

import (
	"encoding/json"
	"os"
	"path/filepath"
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
