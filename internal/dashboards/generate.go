package dashboards

import (
	"encoding/json"
	"sort"
	"strconv"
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

// tileSize is a widget size per form factor.
type tileSize struct{ phone, tablet, desktop Size }

func (t tileSize) of(ff FormFactor) Size {
	switch ff {
	case FFPhone:
		return t.phone
	case FFTablet:
		return t.tablet
	}
	return t.desktop
}

func same(w, h int) tileSize { s := Size{W: w, H: h}; return tileSize{s, s, s} }

// generated pairs a widget type with its size per form factor.
type generated struct {
	typ  string
	size tileSize
}

var (
	genGroup  = generated{"group", same(2, 1)}
	genTile   = generated{"tile", same(2, 1)}
	genLight  = generated{"light", tileSize{Size{2, 1}, Size{2, 1}, Size{3, 1}}}
	genClimat = generated{"climate", same(4, 2)}
	genValue  = generated{"value", tileSize{Size{1, 1}, Size{2, 1}, Size{2, 1}}}
	genLock   = generated{"lock", same(2, 1)}
	genCamera = generated{"camera", tileSize{Size{4, 2}, Size{4, 3}, Size{6, 3}}}
	genMedia  = generated{"media", same(4, 2)}
)

// generatedFor chooses the widget of a capability in a template dashboard.
func generatedFor(template string, d devices.DeviceView, c devices.CapabilityView) generated {
	if d.IsGroup {
		if template == TemplateLighting {
			return generated{"group", genLight.size}
		}
		return genGroup
	}
	switch c.DisplayType {
	case "light":
		return genLight
	case "climate":
		return genClimat
	case "temperature", "humidity", "air_quality":
		return genValue
	case "lock":
		return genLock
	case "camera":
		return genCamera
	case "media_player":
		return genMedia
	}
	return genTile // alarm, door, window, motion, water, fan, heating
}

// TaskList is a task list the viewer may see, for the Aufgaben dashboard
// (template todo); Recurring when it holds recurring tasks.
type TaskList struct {
	ID        string
	Recurring bool
}

// Generate builds the layout of a template dashboard for ff from the
// devices the viewer may see (devices.Registry.ListVisible): it can show
// nothing else. Sections follow the area order (without area last), widgets
// the device name; ReadOnly is set below control level. Every widget has its
// size for ff and is placed (Place), so the result fits the grid of ff
// without gaps beyond what the sizes force. Templates without device content
// (and unknown ones) yield no sections. The Aufgaben dashboard is made from
// lists, the task lists the viewer may see (in their order), instead.
func Generate(template string, visible []devices.DeviceView, lists []TaskList, ff FormFactor) LayoutV2 {
	cols := Columns(ff)
	out := LayoutV2{Version: LayoutVersion, Sections: []SectionV2{}}
	switch template {
	case TemplateHealth:
		out.Sections = append(out.Sections, SectionV2{ID: "s1", Widgets: []WidgetV2{
			{ID: "w1", Type: "health_summary", W: cols, H: 1},
			{ID: "w2", Type: "health_list", W: cols, H: 4}}})
		return Place(out, cols)
	case TemplateTodo:
		return generateTodo(lists, ff)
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
		if c := devices.CompareAreas(a.dev.Area, b.dev.Area); c != 0 {
			return c < 0 // floor, then room name; no room last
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
	n := 0
	for _, e := range entries {
		areaID, title := "", ""
		if e.dev.Area != nil {
			areaID, title = e.dev.Area.ID, e.dev.Area.Name
		}
		if k := len(out.Sections); k == 0 || out.Sections[k-1].AreaID != areaID {
			out.Sections = append(out.Sections, SectionV2{ID: "s" + strconv.Itoa(k+1), Title: title, AreaID: areaID, Widgets: []WidgetV2{}})
		}
		g := generatedFor(template, e.dev, e.cap)
		sz := g.size.of(ff)
		n++
		s := &out.Sections[len(out.Sections)-1]
		s.Widgets = append(s.Widgets, WidgetV2{ID: "w" + strconv.Itoa(n), Type: g.typ, W: min(sz.W, cols), H: sz.H,
			CapabilityID: e.cap.ID, ReadOnly: e.cap.Level < policy.LevelControl})
	}
	return Place(out, cols)
}

// Sizes of the Aufgaben dashboard: the cleaning plan over the full width
// (a day list on phones, so taller), each list in a section of its own,
// side by side where the grid is wide enough.
var (
	genChoreWeek = generated{"chore_week", tileSize{Size{4, 6}, Size{8, 4}, Size{12, 4}}}
	genTaskList  = generated{"task_list", tileSize{Size{4, 4}, Size{4, 4}, Size{6, 4}}}
)

// generateTodo builds the Aufgaben dashboard: on top the cleaning plan over
// the lists having recurring tasks (if any), then one untitled section per
// list holding its task list widget (the widgets show their own, translated
// headers).
func generateTodo(lists []TaskList, ff FormFactor) LayoutV2 {
	cols := Columns(ff)
	out := LayoutV2{Version: LayoutVersion, Sections: []SectionV2{}}
	var recurring []string
	for _, l := range lists {
		if l.Recurring {
			recurring = append(recurring, l.ID)
		}
	}
	n := 0
	widget := func(g generated, cfg any) WidgetV2 {
		n++
		sz := g.size.of(ff)
		raw, _ := json.Marshal(cfg)
		return WidgetV2{ID: "w" + strconv.Itoa(n), Type: g.typ, W: min(sz.W, cols), H: sz.H, Config: raw}
	}
	if len(recurring) > 0 {
		out.Sections = append(out.Sections, SectionV2{ID: "s1",
			Widgets: []WidgetV2{widget(genChoreWeek, map[string]any{"list_ids": recurring})}})
	}
	for _, l := range lists {
		w := widget(genTaskList, map[string]any{"list_id": l.ID})
		// The section is as wide as its widget: lists sit side by side. No
		// title: the widget shows the list's name itself (and none without
		// view, should the list's rights change).
		out.Sections = append(out.Sections, SectionV2{ID: "s" + strconv.Itoa(len(out.Sections)+1), W: w.W,
			Widgets: []WidgetV2{w}})
	}
	return Place(out, cols)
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
