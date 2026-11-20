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
// widgets that point at capabilities or devices outside visible are
// dropped and ReadOnly follows the viewer's level. Widgets without
// capability and device stay.
func restrictToVisible(l Layout, visible []devices.DeviceView, ff FormFactor) Layout {
	levels := map[string]policy.Level{}
	devs := map[string]bool{}
	for _, d := range visible {
		devs[d.ID] = true
		for _, c := range d.Capabilities {
			levels[c.ID] = c.Level
		}
	}
	out := Layout{Sections: make([]Section, 0, len(l.Sections))}
	for _, s := range l.Sections {
		ns := s
		ns.Compact = ff == FFPhone
		ns.Widgets = make([]Widget, 0, len(s.Widgets))
		for _, w := range s.Widgets {
			if w.DeviceID != "" && !devs[w.DeviceID] {
				continue
			}
			if w.CapabilityID != "" {
				lvl, ok := levels[w.CapabilityID]
				if !ok || lvl < policy.LevelView {
					continue
				}
				w.ReadOnly = lvl < policy.LevelControl
			}
			ns.Widgets = append(ns.Widgets, w)
		}
		out.Sections = append(out.Sections, ns)
	}
	return out
}
