package plugins

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// widgetManifest is the example manifest with a widget (ui: comes right
// before translations:).
var widgetManifest = strings.Replace(exampleManifest, "translations:", `  widgets:
    - type: scene
      title: {de: Szene, en: Scene}
      icon: "mdi:palette"
      element: sim-scene-widget
      script: ui/control.js
      sizes: {min: {w: 1, h: 1}, max: {w: 4, h: 2}, default: {desktop: {w: 2, h: 1}}}
      binding: capability
      display_types: [light]
      config_schema: {type: object, properties: {label: {type: string, maxLength: 20}}, additionalProperties: false}
translations:`, 1)

func TestManifestWidgets(t *testing.T) {
	m, err := LoadManifest(writePluginDir(t, widgetManifest))
	if err != nil {
		t.Fatalf("manifest with widgets: %v", err)
	}
	if len(m.UI.Widgets) != 1 {
		t.Fatalf("widgets %+v", m.UI.Widgets)
	}
	w := m.UI.Widgets[0]
	if w.Type != "scene" || w.Element != "sim-scene-widget" || w.Binding != "capability" || w.Title["en"] != "Scene" {
		t.Fatalf("widget %+v", w)
	}
	// Missing defaults are filled with the minimum size (narrowed to the columns).
	if d := w.Sizes.Default; d["desktop"].W != 2 || d["phone"].W != 1 || d["tablet"].H != 1 {
		t.Fatalf("defaults %+v", d)
	}
	spec, ok := WidgetCatalog([]Manifest{m}).Lookup("p-simulator-scene")
	if !ok || spec.MaxW != 4 || spec.Binding != "capability" || !strings.Contains(string(spec.ConfigSchema), `"maxLength":20`) {
		t.Fatalf("catalog spec %+v %v", spec, ok)
	}
	if !IsWidgetScript(m, "ui/control.js") || IsWidgetScript(m, "plugin-simulator") {
		t.Fatal("IsWidgetScript")
	}

	bad := map[string][2]string{
		"bad type":                         {"type: scene", "type: Scene"},
		"type too short":                   {"type: scene", "type: s"},
		"type with underscore":             {"type: scene", "type: my_scene"},
		"bad element":                      {"element: sim-scene-widget", "element: scene"},
		"script not js":                    {"      script: ui/control.js", "      script: i18n/de.json"},
		"script missing":                   {"      script: ui/control.js", "      script: ui/missing.js"},
		"script outside":                   {"      script: ui/control.js", "      script: ../control.js"},
		"bad binding":                      {"binding: capability", "binding: everything"},
		"display types without capability": {"binding: capability", "binding: none"},
		"min above max":                    {"min: {w: 1, h: 1}", "min: {w: 5, h: 1}"},
		"max too wide":                     {"max: {w: 4, h: 2}", "max: {w: 13, h: 2}"},
		"zero size":                        {"min: {w: 1, h: 1}", "min: {w: 0, h: 1}"},
		"default outside":                  {"desktop: {w: 2, h: 1}", "desktop: {w: 6, h: 1}"},
		"unknown form factor":              {"desktop: {w: 2, h: 1}", "watch: {w: 2, h: 1}"},
		"missing en title":                 {"{de: Szene, en: Scene}", "{de: Szene}"},
		"bad icon":                         {`"mdi:palette"`, `"<svg>"`},
		"schema not object":                {"config_schema: {type: object,", "config_schema: {type: string,"},
		"unknown field":                    {"binding: capability", "binding: capability\n      colour: blue"},
	}
	for name, r := range bad {
		src := strings.Replace(widgetManifest, r[0], r[1], 1)
		if src == widgetManifest {
			t.Fatalf("%s: replacement did not apply", name)
		}
		if _, err := LoadManifest(writePluginDir(t, src)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	entry := strings.SplitN(strings.SplitN(widgetManifest, "  widgets:\n", 2)[1], "translations:", 2)[0]
	dup := strings.Replace(widgetManifest, "  widgets:\n", "  widgets:\n"+entry, 1)
	if _, err := LoadManifest(writePluginDir(t, dup)); err == nil {
		t.Error("duplicate widget type accepted")
	}
}

func TestPluginWidgetsDuplicateFullType(t *testing.T) {
	a := Manifest{ID: "a", UI: UI{Widgets: []Widget{{Type: "b-c"}}}}
	ab := Manifest{ID: "a-b", UI: UI{Widgets: []Widget{{Type: "c"}, {Type: "d"}}}}
	got := PluginWidgets([]Manifest{ab, a})
	if len(got) != 2 || got[0].PluginID != "a" || got[0].Type != "p-a-b-c" || got[1].Type != "p-a-b-d" {
		t.Fatalf("%+v", got)
	}
}

// The catalog is taken from the host when the app is built, before Start
// discovers the plugins: it must see them afterwards (and only enabled ones).
func TestHostWidgetCatalogIsLive(t *testing.T) {
	e := newEnv(t, fakeSpec{id: "wid", builtin: true, extra: `  widgets:
    - type: scene
      title: {de: Szene, en: Scene}
      element: wid-scene-widget
      script: scene.js
      sizes: {min: {w: 1, h: 1}, max: {w: 2, h: 2}}
      binding: none
`})
	if err := os.WriteFile(filepath.Join(e.host.cfg.BundledDirs[0], "wid", "scene.js"), []byte("//"), 0o644); err != nil {
		t.Fatal(err)
	}
	cat := e.host.WidgetCatalog()
	if _, ok := cat.Lookup("p-wid-scene"); ok {
		t.Fatal("known before Start")
	}
	e.start(t)
	spec, ok := cat.Lookup("p-wid-scene")
	if !ok || spec.MaxW != 2 || spec.Binding != "none" {
		t.Fatalf("after Start: %+v %v", spec, ok)
	}
	if err := e.host.Disable(context.Background(), "wid"); err != nil {
		t.Fatal(err)
	}
	if _, ok := cat.Lookup("p-wid-scene"); ok {
		t.Fatal("disabled plugin's widget still known")
	}
	if err := e.host.Enable(context.Background(), "wid"); err != nil {
		t.Fatal(err)
	}
	if _, ok := cat.Lookup("p-wid-scene"); !ok {
		t.Fatal("re-enabled plugin's widget unknown")
	}
}

// A duplicate full type is logged once, not on every build of the list.
func TestPluginWidgetsDuplicateLoggedOnce(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	a := Manifest{ID: "dupa", UI: UI{Widgets: []Widget{{Type: "b-c"}}}}
	ab := Manifest{ID: "dupa-b", UI: UI{Widgets: []Widget{{Type: "c"}}}}
	for range 3 {
		PluginWidgets([]Manifest{a, ab})
	}
	if n := strings.Count(buf.String(), "declared twice"); n != 1 {
		t.Fatalf("logged %d times:\n%s", n, buf.String())
	}
}
