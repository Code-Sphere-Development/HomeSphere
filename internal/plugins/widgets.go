package plugins

import (
	"log/slog"
	"sort"
	"strings"
	"sync"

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
// with the smaller ID keeps it, the other one is logged (once per process)
// and left out.
func PluginWidgets(mans []Manifest) []PluginWidget {
	sorted := append([]Manifest(nil), mans...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })
	seen := map[string]bool{}
	var out []PluginWidget
	for _, m := range sorted {
		for _, w := range m.UI.Widgets {
			t := WidgetType(m.ID, w.Type)
			if seen[t] {
				if _, logged := loggedDuplicates.LoadOrStore(m.ID+" "+t, true); !logged {
					slog.Warn("plugins: widget type declared twice, ignored", "plugin", m.ID, "type", t)
				}
				continue
			}
			seen[t] = true
			out = append(out, PluginWidget{PluginID: m.ID, Type: t, Widget: w})
		}
	}
	return out
}

// loggedDuplicates holds the "<plugin> <type>" duplicates already logged:
// the widget list is built per request.
var loggedDuplicates sync.Map

// WidgetCatalog returns the widget types the manifests contribute.
func WidgetCatalog(mans []Manifest) dashboards.SpecMap {
	out := dashboards.SpecMap{}
	for _, pw := range PluginWidgets(mans) {
		out[pw.Type] = pw.Widget.Spec()
	}
	return out
}

// WidgetCatalog returns the widget types of the enabled plugins as a live
// catalog: it follows the host's current plugins, so it works when
// obtained before Start (which discovers the plugins) and follows Enable
// and Disable. The catalog is built once per such change (see
// invalidateWidgetsLocked).
func (h *Host) WidgetCatalog() dashboards.WidgetCatalog { return hostWidgetCatalog{h} }

type hostWidgetCatalog struct{ h *Host }

func (c hostWidgetCatalog) Lookup(t string) (dashboards.WidgetSpec, bool) {
	if !strings.HasPrefix(t, "p-") {
		return dashboards.WidgetSpec{}, false
	}
	h := c.h
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.widgets == nil {
		mans := make([]Manifest, 0, len(h.plugins))
		for _, p := range h.plugins {
			if p.enabled {
				mans = append(mans, p.man)
			}
		}
		h.widgets = WidgetCatalog(mans)
	}
	return h.widgets.Lookup(t)
}

// invalidateWidgetsLocked drops the cached widget catalog after the set of
// plugins or their enabled state changed (caller holds h.mu).
func (h *Host) invalidateWidgetsLocked() { h.widgets = nil }
