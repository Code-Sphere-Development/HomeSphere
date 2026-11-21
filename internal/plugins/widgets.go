package plugins

import (
	"log/slog"
	"sort"
	"strings"

	"smarthome/internal/dashboards"
)

// PluginWidget is a widget of a plugin with its dashboard type.
type PluginWidget struct {
	PluginID string
	Type     string // p-<plugin>-<type>
	Widget   Widget
}

// PluginWidgets lists the widgets the manifests contribute, by plugin ID
// and then manifest order. Plugin IDs may contain "-", so two plugins can
// declare the same full type ("a" with "b-c", "a-b" with "c"): the plugin
// with the smaller ID keeps it, the other one is logged and left out.
func PluginWidgets(mans []Manifest) []PluginWidget {
	sorted := append([]Manifest(nil), mans...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })
	seen := map[string]bool{}
	var out []PluginWidget
	for _, m := range sorted {
		for _, w := range m.UI.Widgets {
			t := WidgetType(m.ID, w.Type)
			if seen[t] {
				slog.Warn("plugins: widget type declared twice, ignored", "plugin", m.ID, "type", t)
				continue
			}
			seen[t] = true
			out = append(out, PluginWidget{PluginID: m.ID, Type: t, Widget: w})
		}
	}
	return out
}

// WidgetCatalog returns the widget types the manifests contribute.
func WidgetCatalog(mans []Manifest) dashboards.SpecMap {
	out := dashboards.SpecMap{}
	for _, pw := range PluginWidgets(mans) {
		out[pw.Type] = pw.Widget.Spec()
	}
	return out
}

// WidgetCatalog returns the widget types of the enabled plugins as a live
// catalog: every lookup reads the host's current plugins, so it works when
// obtained before Start (which discovers the plugins) and follows Enable
// and Disable.
func (h *Host) WidgetCatalog() dashboards.WidgetCatalog { return hostWidgetCatalog{h} }

type hostWidgetCatalog struct{ h *Host }

func (c hostWidgetCatalog) Lookup(t string) (dashboards.WidgetSpec, bool) {
	if !strings.HasPrefix(t, "p-") {
		return dashboards.WidgetSpec{}, false
	}
	return WidgetCatalog(c.h.enabledManifests()).Lookup(t)
}

// enabledManifests returns the manifests of the enabled plugins.
func (h *Host) enabledManifests() []Manifest {
	h.mu.Lock()
	defer h.mu.Unlock()
	mans := make([]Manifest, 0, len(h.plugins))
	for _, p := range h.plugins {
		if p.enabled {
			mans = append(mans, p.man)
		}
	}
	return mans
}
