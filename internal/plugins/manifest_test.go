package plugins

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const exampleManifest = `id: simulator                # ^[a-z][a-z0-9_-]{1,31}$
name: {de: Simulator, en: Simulator}
version: 0.1.0
protocol: 1
executable: plugin-simulator # relativ zum Plugin-Verzeichnis
config_schema: schema.json   # optional, JSON Schema 2020-12
builtin: true
ui:
  pages:   [{id: control, title: {de: Steuerpult, en: Control}, icon: "mdi:flask", element: sim-control-page, script: ui/control.js}]
  actions: [{id: trigger_event, min: admin}]   # min: admin | control | view
translations: i18n           # optional, i18n/de.json, i18n/en.json
`

const exampleSchema = `{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "type": "object",
  "properties": {
    "host": {"type": "string"},
    "token": {"type": "string", "format": "password"}
  },
  "additionalProperties": false
}`

// writePluginDir creates a plugin directory with the given manifest and the
// files the example manifest refers to.
func writePluginDir(t *testing.T, manifest string) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"plugin.yaml":      manifest,
		"plugin-simulator": "#!/bin/sh\n",
		"schema.json":      exampleSchema,
		"ui/control.js":    "",
		"i18n/de.json":     "{}",
		"i18n/en.json":     "{}",
	}
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestManifestValidation(t *testing.T) {
	m, err := LoadManifest(writePluginDir(t, exampleManifest))
	if err != nil {
		t.Fatalf("example manifest: %v", err)
	}
	if m.ID != "simulator" || m.Name["de"] != "Simulator" || m.Version != "0.1.0" || m.Protocol != 1 ||
		!m.Builtin || m.Executable != "plugin-simulator" || m.ConfigSchema != "schema.json" || m.Translations != "i18n" {
		t.Fatalf("manifest %+v", m)
	}
	if len(m.UI.Pages) != 1 || m.UI.Pages[0].Element != "sim-control-page" || m.UI.Pages[0].Title["en"] != "Control" ||
		m.UI.Pages[0].Icon != "mdi:flask" || m.UI.Pages[0].Script != "ui/control.js" {
		t.Fatalf("pages %+v", m.UI.Pages)
	}
	if len(m.UI.Actions) != 1 || m.UI.Actions[0].ID != "trigger_event" || m.UI.Actions[0].Min != "admin" {
		t.Fatalf("actions %+v", m.UI.Actions)
	}

	bad := map[string]func(string) string{
		"invalid id":     func(s string) string { return strings.Replace(s, "id: simulator", "id: Simulator", 1) },
		"id too short":   func(s string) string { return strings.Replace(s, "id: simulator", "id: s", 1) },
		"id too long":    func(s string) string { return strings.Replace(s, "id: simulator", "id: s"+strings.Repeat("x", 32), 1) },
		"protocol 2":     func(s string) string { return strings.Replace(s, "protocol: 1", "protocol: 2", 1) },
		"unknown field":  func(s string) string { return s + "colour: blue\n" },
		"unknown nested": func(s string) string { return strings.Replace(s, "min: admin}", "min: admin, max: view}", 1) },
		"bad min":        func(s string) string { return strings.Replace(s, "min: admin", "min: root", 1) },
		"missing name en": func(s string) string {
			return strings.Replace(s, "name: {de: Simulator, en: Simulator}", "name: {de: Simulator}", 1)
		},
		"missing version": func(s string) string { return strings.Replace(s, "version: 0.1.0\n", "", 1) },
		"executable escapes": func(s string) string {
			return strings.Replace(s, "executable: plugin-simulator", "executable: ../x", 1)
		},
		"executable missing": func(s string) string {
			return strings.Replace(s, "executable: plugin-simulator", "executable: nope", 1)
		},
		"schema missing": func(s string) string {
			return strings.Replace(s, "config_schema: schema.json", "config_schema: nope.json", 1)
		},
		"duplicate action": func(s string) string {
			return strings.Replace(s, "[{id: trigger_event, min: admin}]", "[{id: a, min: admin}, {id: a, min: view}]", 1)
		},
		"bad element":         func(s string) string { return strings.Replace(s, "element: sim-control-page", "element: page", 1) },
		"script escapes":      func(s string) string { return strings.Replace(s, "script: ui/control.js", "script: /etc/passwd", 1) },
		"translations absent": func(s string) string { return strings.Replace(s, "translations: i18n", "translations: lang", 1) },
	}
	for name, mutate := range bad {
		t.Run(name, func(t *testing.T) {
			if _, err := LoadManifest(writePluginDir(t, mutate(exampleManifest))); err == nil {
				t.Fatal("want error")
			}
		})
	}

	t.Run("invalid schema", func(t *testing.T) {
		dir := writePluginDir(t, exampleManifest)
		if err := os.WriteFile(filepath.Join(dir, "schema.json"), []byte(`{"type": 5}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadManifest(dir); err == nil {
			t.Fatal("want error")
		}
	})
}

// A password field the host cannot locate would be stored and returned in
// plain text, so such a schema is rejected.
func TestManifestRejectsUnreachablePasswordFields(t *testing.T) {
	schemas := map[string]string{
		"$ref": `{"type":"object","$defs":{"secret":{"type":"string","format":"password"}},
			"properties":{"token":{"$ref":"#/$defs/secret"}}}`,
		"allOf":   `{"type":"object","allOf":[{"properties":{"token":{"type":"string","format":"password"}}}]}`,
		"items":   `{"type":"object","properties":{"keys":{"type":"array","items":{"type":"string","format":"password"}}}}`,
		"if/then": `{"type":"object","if":{"required":["a"]},"then":{"properties":{"b":{"format":"password"}}}}`,
	}
	for name, schema := range schemas {
		t.Run(name, func(t *testing.T) {
			dir := writePluginDir(t, exampleManifest)
			if err := os.WriteFile(filepath.Join(dir, "schema.json"), []byte(schema), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadManifest(dir); err == nil || !strings.Contains(err.Error(), "password") {
				t.Fatalf("want rejection, got %v", err)
			}
		})
	}
	// Nested properties are supported.
	dir := writePluginDir(t, exampleManifest)
	ok := `{"type":"object","properties":{"auth":{"type":"object","properties":{"token":{"type":"string","format":"password"}}}}}`
	if err := os.WriteFile(filepath.Join(dir, "schema.json"), []byte(ok), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadManifest(dir); err != nil {
		t.Fatalf("nested password field: %v", err)
	}
}

// TestPageMin: a page's min defaults to admin (Spec 6.x: plugin UI is for
// administrators unless declared otherwise); view and control are allowed,
// anything else is invalid.
func TestPageMin(t *testing.T) {
	m, err := LoadManifest(writePluginDir(t, exampleManifest))
	if err != nil {
		t.Fatal(err)
	}
	if m.UI.Pages[0].Min != MinAdmin {
		t.Fatalf("default page min %q, want admin", m.UI.Pages[0].Min)
	}
	viewManifest := strings.Replace(exampleManifest, "script: ui/control.js}", "script: ui/control.js, min: view}", 1)
	if m, err = LoadManifest(writePluginDir(t, viewManifest)); err != nil || m.UI.Pages[0].Min != MinView {
		t.Fatalf("view page: %v %+v", err, m.UI.Pages)
	}
	badManifest := strings.Replace(exampleManifest, "script: ui/control.js}", "script: ui/control.js, min: root}", 1)
	if _, err := LoadManifest(writePluginDir(t, badManifest)); err == nil {
		t.Fatal("page min root accepted")
	}
}

// TestManifestAddDevice: ui.add_device names one of the plugin's pages and
// has German and English texts; without it a manifest has no entry.
func TestManifestAddDevice(t *testing.T) {
	const entry = "  add_device: {page: control, title: {de: Simulator-Gerät, en: Simulator device}, " +
		"description: {de: Gerät anlegen, en: Create a device}, icon: \"mdi:flask\", only_enabled: true}\n"
	withEntry := func(e string) string {
		return strings.Replace(exampleManifest, "translations: i18n", strings.TrimSuffix(e, "\n")+"\ntranslations: i18n", 1)
	}
	m, err := LoadManifest(writePluginDir(t, exampleManifest))
	if err != nil || m.UI.AddDevice != nil {
		t.Fatalf("without add_device: %v %+v", err, m.UI.AddDevice)
	}
	// add_device belongs to ui: insert it after the actions line.
	valid := strings.Replace(exampleManifest, "# min: admin | control | view\n", "# min: admin | control | view\n"+entry, 1)
	m, err = LoadManifest(writePluginDir(t, valid))
	if err != nil {
		t.Fatalf("valid add_device: %v", err)
	}
	a := m.UI.AddDevice
	if a == nil || a.Page != "control" || a.Title["en"] != "Simulator device" || a.Description["de"] != "Gerät anlegen" ||
		a.Icon != "mdi:flask" || !a.OnlyEnabled {
		t.Fatalf("add_device %+v", a)
	}
	bad := map[string]string{
		"unknown page":      strings.Replace(entry, "page: control", "page: nope", 1),
		"missing page":      strings.Replace(entry, "page: control, ", "", 1),
		"title without en":  strings.Replace(entry, ", en: Simulator device}", "}", 1),
		"no description":    strings.Replace(entry, "description: {de: Gerät anlegen, en: Create a device}, ", "", 1),
		"description no de": strings.Replace(entry, "{de: Gerät anlegen, en: Create a device}", "{en: Create a device}", 1),
		"unknown field":     strings.Replace(entry, "only_enabled: true", "colour: blue", 1),
	}
	for name, e := range bad {
		t.Run(name, func(t *testing.T) {
			man := strings.Replace(exampleManifest, "# min: admin | control | view\n", "# min: admin | control | view\n"+e, 1)
			if _, err := LoadManifest(writePluginDir(t, man)); err == nil {
				t.Fatal("want error")
			}
		})
	}
	// Outside ui it is an unknown top-level field.
	if _, err := LoadManifest(writePluginDir(t, withEntry(strings.TrimPrefix(entry, "  ")))); err == nil {
		t.Fatal("top-level add_device accepted")
	}
}

func TestLoadTranslations(t *testing.T) {
	dir := writePluginDir(t, exampleManifest)
	if err := os.WriteFile(filepath.Join(dir, "i18n", "de.json"), []byte(`{"a.b": "Eins"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "i18n", "en.json"), []byte(`[1]`), 0o644); err != nil { // not an object
		t.Fatal(err)
	}
	m, err := LoadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	tr := m.LoadTranslations()
	if tr["de"]["a.b"] != "Eins" {
		t.Fatalf("de missing: %v", tr)
	}
	if _, ok := tr["en"]; ok {
		t.Fatalf("invalid en file served: %v", tr)
	}
	big := `{"k": "` + strings.Repeat("x", maxTranslationBytes) + `"}`
	if err := os.WriteFile(filepath.Join(dir, "i18n", "en.json"), []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.LoadTranslations()["en"]; ok {
		t.Fatal("oversized file served")
	}
}

func TestManifestRuntimeNode(t *testing.T) {
	m, err := LoadManifest(writePluginDir(t, exampleManifest+
		"runtime: node\nneeds: [mqtt]\ndevices: [serial]\nmqtt_topics: [zigbee2mqtt]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if m.Runtime != RuntimeNode || !m.NeedsContains(NeedMQTT) || len(m.Devices) != 1 || m.Devices[0] != DeviceSerial ||
		len(m.MQTTTopics) != 1 || m.MQTTTopics[0] != "zigbee2mqtt" {
		t.Fatalf("manifest %+v", m)
	}
	plain, err := LoadManifest(writePluginDir(t, exampleManifest))
	if err != nil || plain.Runtime != "" || plain.Needs != nil || plain.Devices != nil {
		t.Fatalf("defaults: %+v, %v", plain, err)
	}
}

func TestManifestRejectsUnknownRuntime(t *testing.T) {
	for _, rt := range []string{"python", "Node", "docker"} {
		if _, err := LoadManifest(writePluginDir(t, exampleManifest+"runtime: "+rt+"\n")); err == nil {
			t.Errorf("runtime %q accepted", rt)
		}
	}
}

func TestManifestRejectsUnknownNeeds(t *testing.T) {
	for _, extra := range []string{"needs: [network]\n", "needs: [mqtt, root]\n",
		"mqtt_topics: [a]\n", // without needs: [mqtt]
		"needs: [mqtt]\nmqtt_topics: ['a/#']\n", "needs: [mqtt]\nmqtt_topics: ['']\n",
		"needs: [mqtt]\nmqtt_topics: ['$SYS']\n", "needs: [mqtt]\nmqtt_topics: ['/a']\n"} {
		if _, err := LoadManifest(writePluginDir(t, exampleManifest+extra)); err == nil {
			t.Errorf("%q accepted", extra)
		}
	}
}

func TestManifestDevicesRequiresBuiltin(t *testing.T) {
	notBuiltin := strings.Replace(exampleManifest, "builtin: true", "builtin: false", 1)
	if _, err := LoadManifest(writePluginDir(t, notBuiltin+"devices: [serial]\n")); err == nil {
		t.Fatal("devices accepted for a non-builtin plugin")
	}
	if _, err := LoadManifest(writePluginDir(t, exampleManifest+"devices: [usb]\n")); err == nil {
		t.Fatal("unknown device accepted")
	}
	if _, err := LoadManifest(writePluginDir(t, notBuiltin)); err != nil {
		t.Fatal(err)
	}
}

// "helpers" is the core's own device source: no plugin may claim it.
func TestHelpersPluginIDReserved(t *testing.T) {
	_, err := LoadManifest(writePluginDir(t, strings.Replace(exampleManifest, "id: simulator", "id: helpers", 1)))
	if err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Fatalf("want reserved-id error, got %v", err)
	}
}
