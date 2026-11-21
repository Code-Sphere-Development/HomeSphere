package dashboards

import (
	"sort"
	"strings"

	"smarthome/internal/devices"
	"smarthome/internal/policy"
)

// FormFactor is the kind of Endgerät a layout is for.
type FormFactor string

// Form factors.
const (
	FFPhone   FormFactor = "phone"
	FFTablet  FormFactor = "tablet"
	FFDesktop FormFactor = "desktop"
)

// ParseFormFactor returns the form factor named s.
func ParseFormFactor(s string) (FormFactor, bool) {
	switch ff := FormFactor(s); ff {
	case FFPhone, FFTablet, FFDesktop:
		return ff, true
	}
	return "", false
}

// FallbackOrder is the order in which layouts are tried for ff: phone →
// tablet → desktop, tablet → desktop, desktop → tablet → phone.
func FallbackOrder(ff FormFactor) []FormFactor {
	switch ff {
	case FFPhone:
		return []FormFactor{FFPhone, FFTablet, FFDesktop}
	case FFTablet:
		return []FormFactor{FFTablet, FFDesktop}
	}
	return []FormFactor{FFDesktop, FFTablet, FFPhone}
}

// Widget kinds.
const (
	WidgetCapability    = "capability"
	WidgetGroup         = "group"
	WidgetHealthSummary = "health_summary"
	WidgetHealthList    = "health_list"
	WidgetPlaceholder   = "placeholder"
)

// Layout is the content of a dashboard for one form factor.
type Layout struct {
	Sections []Section `json:"sections"`
}

// Section groups widgets, usually by area (AreaID "" is "without area";
// Title is then empty and the UI names it). Compact marks the phone layout:
// one widget per row.
type Section struct {
	Title   string   `json:"title"`
	AreaID  string   `json:"area_id"`
	Compact bool     `json:"compact"`
	Widgets []Widget `json:"widgets"`
}

// Widget is one element of a section. DeviceID is an optional reference
// that follows device merges.
type Widget struct {
	Kind         string `json:"kind"`
	CapabilityID string `json:"capability_id,omitempty"`
	DeviceID     string `json:"device_id,omitempty"`
	ReadOnly     bool   `json:"read_only"`
}

// Generate builds the layout of a template dashboard from the devices the
// viewer may see (devices.Registry.ListVisible): it can show nothing else.
// Sections follow the area order (without area last), widgets the device
// name; ReadOnly is set below control level. Templates without device
// content (and unknown ones) yield no sections.
func Generate(template string, visible []devices.DeviceView, ff FormFactor) Layout {
	out := Layout{Sections: []Section{}}
	if template == TemplateHealth {
		out.Sections = append(out.Sections, Section{Compact: ff == FFPhone, Widgets: []Widget{
			{Kind: WidgetHealthSummary}, {Kind: WidgetHealthList}}})
		return out
	}
	tpl, ok := LookupTemplate(template)
	if !ok || !tpl.Available {
		return out
	}
	type entry struct {
		dev  devices.DeviceView
		cap  devices.CapabilityView
		name string
	}
	var entries []entry
	for _, d := range visible {
		for _, c := range d.Capabilities {
			if tpl.shows[c.DisplayType] && c.Level >= policy.LevelView {
				entries = append(entries, entry{d, c, strings.ToLower(d.Name)})
			}
		}
	}
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if (a.dev.Area == nil) != (b.dev.Area == nil) {
			return a.dev.Area != nil
		}
		if a.dev.Area != nil && b.dev.Area != nil && a.dev.Area.ID != b.dev.Area.ID {
			pa, pb := a.dev.Area, b.dev.Area
			if pa.Position != pb.Position {
				return pa.Position < pb.Position
			}
			if an, bn := strings.ToLower(pa.Name), strings.ToLower(pb.Name); an != bn {
				return an < bn
			}
			return pa.ID < pb.ID
		}
		if a.name != b.name {
			return a.name < b.name
		}
		if a.dev.ID != b.dev.ID {
			return a.dev.ID < b.dev.ID
		}
		if a.cap.Position != b.cap.Position {
			return a.cap.Position < b.cap.Position
		}
		if an, bn := strings.ToLower(a.cap.Name), strings.ToLower(b.cap.Name); an != bn {
			return an < bn
		}
		return a.cap.ID < b.cap.ID
	})
	for _, e := range entries {
		areaID, title := "", ""
		if e.dev.Area != nil {
			areaID, title = e.dev.Area.ID, e.dev.Area.Name
		}
		if n := len(out.Sections); n == 0 || out.Sections[n-1].AreaID != areaID {
			out.Sections = append(out.Sections, Section{Title: title, AreaID: areaID, Compact: ff == FFPhone, Widgets: []Widget{}})
		}
		kind := WidgetCapability
		if e.dev.IsGroup {
			kind = WidgetGroup
		}
		s := &out.Sections[len(out.Sections)-1]
		s.Widgets = append(s.Widgets, Widget{Kind: kind, CapabilityID: e.cap.ID, ReadOnly: e.cap.Level < policy.LevelControl})
	}
	return out
}

// restrictToVisible returns a stored layout as the viewer may see it:
// widgets whose references (capability, device, and the area of an area
// widget) are outside what the viewer sees are dropped, areas the viewer
// cannot see are cleared from sections (with their title) and widgets,
// sections left empty by this are dropped, so are widgets
// missing the reference their type is bound to, and ReadOnly follows the
// viewer's level on the capability. Areas are visible when they hold a
// visible device or are listed in extraAreas (administrators: every area,
// so that what they read and save back loses nothing). Widgets of types bound to nothing stay.
func restrictToVisible(l LayoutV2, visible []devices.DeviceView, cat WidgetCatalog, extraAreas ...string) LayoutV2 {
	levels := map[string]policy.Level{}
	devs := map[string]bool{}
	areas := map[string]bool{}
	for _, d := range visible {
		for _, c := range d.Capabilities {
			if c.Level >= policy.LevelView {
				levels[c.ID] = c.Level
				devs[d.ID] = true
				if d.Area != nil {
					areas[d.Area.ID] = true
				}
			}
		}
	}
	for _, a := range extraAreas {
		areas[a] = true
	}
	out := l
	out.Sections = make([]SectionV2, 0, len(l.Sections))
	for _, s := range l.Sections {
		ns := s
		if ns.AreaID != "" && !areas[ns.AreaID] {
			ns.AreaID, ns.Title = "", "" // the area (and its name) is not the viewer's to know
		}
		ns.Widgets = make([]WidgetV2, 0, len(s.Widgets))
		for _, w := range s.Widgets {
			w.ReadOnly = false
			binding := BindNone
			if spec, ok := cat.Lookup(w.Type); ok {
				binding = spec.Binding
			}
			if !bindingSatisfied(w, binding) {
				continue
			}
			if w.DeviceID != "" && !devs[w.DeviceID] {
				continue
			}
			if w.CapabilityID != "" {
				lvl, ok := levels[w.CapabilityID]
				if !ok {
					continue
				}
				w.ReadOnly = lvl < policy.LevelControl
			}
			if binding == BindArea && !areas[w.AreaID] {
				continue
			}
			if w.AreaID != "" && !areas[w.AreaID] {
				w.AreaID = ""
			}
			ns.Widgets = append(ns.Widgets, w)
		}
		if len(ns.Widgets) == 0 && len(s.Widgets) > 0 {
			continue // everything in it is hidden from the viewer
		}
		out.Sections = append(out.Sections, ns)
	}
	return out
}

func bindingSatisfied(w WidgetV2, binding string) bool {
	switch binding {
	case BindCapability:
		return w.CapabilityID != ""
	case BindDevice:
		return w.DeviceID != ""
	case BindGroup:
		return w.DeviceID != "" || w.CapabilityID != ""
	case BindArea:
		return w.AreaID != ""
	}
	return true
}
