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
	WidgetBatteryList   = "battery_list"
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
	return genTile // alarm, door, window, motion, water, smoke, co, fan, heating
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
// without gaps beyond what the sizes force. The layout has one tab, main,
// with the subheader chips of subheaderFor. Templates without device content (and unknown
// ones) yield no sections. The Energie dashboard is made from the power and
// energy sensors the viewer sees (generateEnergy). The Aufgaben dashboard is made from
// lists, the task lists the viewer may see (in their order), instead; the
// Kalender dashboard is the same for everyone (its widgets show the
// calendars each viewer may see).
func Generate(template string, visible []devices.DeviceView, lists []TaskList, ff FormFactor) LayoutV2 {
	cols := Columns(ff)
	secs := []SectionV2{}
	switch template {
	case TemplateHealth:
		// The list shows status and count above the problems; batteries get a
		// tile of their own, side by side where the grid is wide enough.
		w := cols
		if cols >= 12 {
			w = cols / 2
		}
		secs = append(secs, SectionV2{ID: "s1", Widgets: []WidgetV2{
			{ID: "w1", Type: "health_list", W: w, H: 4},
			{ID: "w2", Type: "battery_list", W: w, H: 4}}})
		return withSubheader(Place(singleTab(false, secs), cols), subheaderFor(template, visible, lists))
	case TemplateEnergy:
		return generateEnergy(visible, ff)
	case TemplateTodo:
		return withSubheader(generateTodo(lists, ff), subheaderFor(template, visible, lists))
	case TemplateCalendar:
		return withSubheader(generateCalendar(ff), subheaderFor(template, visible, lists))
	}
	tpl, ok := LookupTemplate(template)
	if !ok || !tpl.Available {
		return singleTab(false, secs)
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
		if k := len(secs); k == 0 || secs[k-1].AreaID != areaID {
			secs = append(secs, SectionV2{ID: "s" + strconv.Itoa(k+1), Title: title, AreaID: areaID, Widgets: []WidgetV2{}})
		}
		g := generatedFor(template, e.dev, e.cap)
		sz := g.size.of(ff)
		n++
		s := &secs[len(secs)-1]
		s.Widgets = append(s.Widgets, WidgetV2{ID: "w" + strconv.Itoa(n), Type: g.typ, W: min(sz.W, cols), H: sz.H,
			CapabilityID: e.cap.ID, ReadOnly: e.cap.Level < policy.LevelControl})
	}
	return withSubheader(Place(singleTab(false, secs), cols), subheaderFor(template, visible, lists))
}

// withSubheader sets the subheader of the (only) tab of l.
func withSubheader(l LayoutV2, sub []SubWidget) LayoutV2 {
	l.Tabs[0].Subheader = sub
	return l
}

// subheaderFor builds the subheader chips of a template dashboard from what
// the viewer sees: a chip appears only when a capability of its display type
// is visible (level view or higher) or, for tasks, a list is. Ids are i1, i2, ….
func subheaderFor(template string, visible []devices.DeviceView, lists []TaskList) []SubWidget {
	has := map[devices.DisplayType]bool{}
	type alarm struct {
		name, dev, capID string
		ro               bool
	}
	var alarms []alarm
	for _, d := range visible {
		for _, c := range d.Capabilities {
			if c.Level < policy.LevelView {
				continue
			}
			has[c.DisplayType] = true
			if c.DisplayType == "alarm" {
				alarms = append(alarms, alarm{strings.ToLower(d.Name), d.ID, c.ID, c.Level < policy.LevelControl})
			}
		}
	}
	sub := []SubWidget{}
	add := func(typ string, w SubWidget, cfg map[string]string) {
		w.ID, w.Type = "i"+strconv.Itoa(len(sub)+1), typ
		if cfg != nil {
			w.Config, _ = json.Marshal(cfg)
		}
		sub = append(sub, w)
	}
	chip := func(typ string, dt devices.DisplayType) {
		if has[dt] {
			add(typ, SubWidget{}, map[string]string{"display_type": string(dt)})
		}
	}
	switch template {
	case TemplateClimate:
		chip("info_average", "temperature")
		chip("info_average", "humidity")
	case TemplateSecurity:
		chip("info_count", "window")
		chip("info_count", "door")
		if len(alarms) > 0 {
			sort.Slice(alarms, func(i, j int) bool {
				a, b := alarms[i], alarms[j]
				if a.name != b.name {
					return a.name < b.name
				}
				if a.dev != b.dev {
					return a.dev < b.dev
				}
				return a.capID < b.capID
			})
			add("info_value", SubWidget{CapabilityID: alarms[0].capID, ReadOnly: alarms[0].ro}, nil)
		}
	case TemplateLighting:
		chip("info_count", "light")
	case TemplateMedia:
		chip("info_count", "media_player")
	case TemplateTodo:
		if len(lists) > 0 {
			add("info_tasks", SubWidget{}, nil)
		}
	case TemplateEnergy:
		power, meter := energySources(visible)
		if power {
			add("info_power", SubWidget{}, nil)
		}
		if meter {
			add("info_energy", SubWidget{}, nil)
		}
	case TemplateHealth:
		add("info_health", SubWidget{}, nil)
	case TemplateCalendar:
		// The selection chip first: it filters the agenda and the month, which
		// follow it (follow_selection) without changing the shared layout.
		add("info_calendar_select", SubWidget{}, nil)
		add("info_calendar", SubWidget{}, nil)
	}
	return sub
}

// Sizes of the Energie dashboard: the consumption chart beside the current
// power where the grid is wide enough, the per-device table below, all
// stacked on tablets and phones.
var (
	genEnergyUsage    = generated{"energy_usage", tileSize{Size{4, 5}, Size{8, 5}, Size{8, 5}}}
	genPowerList      = generated{"power_list", tileSize{Size{4, 4}, Size{8, 4}, Size{4, 5}}}
	genEnergyByDevice = generated{"energy_by_device", tileSize{Size{4, 5}, Size{8, 5}, Size{12, 4}}}
)

// energySources tells whether the viewer sees a device with power (W/kW)
// and one with an energy counter (kWh). Groups repeat their members and do
// not count.
func energySources(visible []devices.DeviceView) (power, meter bool) {
	for _, d := range visible {
		if d.IsGroup {
			continue
		}
		for _, c := range d.Capabilities {
			if c.Level < policy.LevelView {
				continue
			}
			switch kind, _ := devices.EnergyOf(c); kind {
			case devices.EnergyPower:
				power = true
			case devices.EnergyMeter:
				meter = true
			}
		}
	}
	return power, meter
}

// generateEnergy builds the Energie dashboard from what the viewer sees:
// the consumption chart and the per-device table when there is an energy
// counter, the list of current power when there is a power sensor, in one
// untitled section (the widgets read their data themselves, with the
// viewer's rights). A lone widget takes the full width. Without either
// there is nothing to show: no sections and no chips, and the page explains
// what provides energy data.
func generateEnergy(visible []devices.DeviceView, ff FormFactor) LayoutV2 {
	cols := Columns(ff)
	power, meter := energySources(visible)
	var ws []WidgetV2
	add := func(g generated, alone bool) {
		sz := g.size.of(ff)
		w := WidgetV2{ID: "w" + strconv.Itoa(len(ws)+1), Type: g.typ, W: min(sz.W, cols), H: sz.H}
		if alone {
			w.W = cols
		}
		ws = append(ws, w)
	}
	if meter {
		add(genEnergyUsage, !power)
	}
	if power {
		add(genPowerList, !meter)
	}
	if meter {
		add(genEnergyByDevice, false)
	}
	secs := []SectionV2{}
	if len(ws) > 0 {
		secs = append(secs, SectionV2{ID: "s1", Widgets: ws})
	}
	return withSubheader(Place(singleTab(false, secs), cols), subheaderFor(TemplateEnergy, visible, nil))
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
// headers). A single list spans the full width and the page height.
func generateTodo(lists []TaskList, ff FormFactor) LayoutV2 {
	cols := Columns(ff)
	secs := []SectionV2{}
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
		secs = append(secs, SectionV2{ID: "s1",
			Widgets: []WidgetV2{widget(genChoreWeek, map[string]any{"list_ids": recurring})}})
	}
	for _, l := range lists {
		w := widget(genTaskList, map[string]any{"list_id": l.ID})
		if len(lists) == 1 {
			w.W = cols // the only list takes the whole width
		}
		// The section is as wide as its widget: lists sit side by side. No
		// title: the widget shows the list's name itself (and none without
		// view, should the list's rights change).
		secs = append(secs, SectionV2{ID: "s" + strconv.Itoa(len(secs)+1), W: w.W,
			Widgets: []WidgetV2{w}})
	}
	// The only list fills the page (fit: the rows share the viewport
	// height) instead of scrolling in a small tile.
	return Place(singleTab(len(lists) == 1, secs), cols)
}

// Sizes of the Kalender dashboard: the agenda beside the month where the
// grid is wide enough, above it on tablets and phones.
var (
	genAgenda = generated{"calendar_agenda", tileSize{Size{4, 5}, Size{8, 4}, Size{4, 7}}}
	genMonth  = generated{"calendar_month", tileSize{Size{4, 7}, Size{8, 7}, Size{8, 7}}}
)

// generateCalendar builds the Kalender dashboard: one untitled section with
// the agenda over 14 days and the month, both over every calendar the
// viewer may see (no calendar_ids: the widgets ask with the viewer's
// rights, so nothing in the layout depends on who reads it).
func generateCalendar(ff FormFactor) LayoutV2 {
	cols := Columns(ff)
	widget := func(id string, g generated, cfg any) WidgetV2 {
		sz := g.size.of(ff)
		raw, _ := json.Marshal(cfg)
		return WidgetV2{ID: id, Type: g.typ, W: min(sz.W, cols), H: sz.H, Config: raw}
	}
	secs := []SectionV2{{ID: "s1", Widgets: []WidgetV2{
		widget("w1", genAgenda, map[string]any{"days": 14, "follow_selection": true}),
		widget("w2", genMonth, map[string]any{"follow_selection": true})}}}
	return Place(singleTab(false, secs), cols)
}

// restrictToVisible returns a stored layout as the viewer may see it:
// widgets whose references (capability, device, and the area of an area
// widget) are outside what the viewer sees are dropped, areas the viewer
// cannot see are cleared from sections (with their title) and widgets,
// sections left empty by this are dropped, so are widgets
// missing the reference their type is bound to, and ReadOnly follows the
// viewer's level on the capability. Subheader widgets follow the same
// rules, except that one naming an area the viewer cannot see is dropped
// (it is about that area). Areas are visible when they hold a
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
	// restrict returns w as the viewer sees it, or false to drop it.
	restrict := func(w WidgetV2) (WidgetV2, bool) {
		w.ReadOnly = false
		binding := BindNone
		if spec, ok := cat.Lookup(w.Type); ok {
			binding = spec.Binding
		}
		if !bindingSatisfied(w, binding) {
			return w, false
		}
		if w.DeviceID != "" && !devs[w.DeviceID] {
			return w, false
		}
		if w.CapabilityID != "" {
			lvl, ok := levels[w.CapabilityID]
			if !ok {
				return w, false
			}
			w.ReadOnly = lvl < policy.LevelControl
		}
		if binding == BindArea && !areas[w.AreaID] {
			return w, false
		}
		if w.AreaID != "" && !areas[w.AreaID] {
			w.AreaID = ""
		}
		return w, true
	}
	out := l
	out.Tabs = make([]TabV3, 0, len(l.Tabs))
	for _, t := range l.Tabs {
		nt := TabV3{ID: t.ID, Subheader: make([]SubWidget, 0, len(t.Subheader)), Sections: make([]SectionV2, 0, len(t.Sections))}
		for _, sw := range t.Subheader {
			if sw.AreaID != "" && !areas[sw.AreaID] {
				continue
			}
			w, ok := restrict(sw.asWidget())
			if !ok {
				continue
			}
			sw.ReadOnly = w.ReadOnly
			nt.Subheader = append(nt.Subheader, sw)
		}
		for _, s := range t.Sections {
			ns := s
			if ns.AreaID != "" && !areas[ns.AreaID] {
				ns.AreaID, ns.Title = "", "" // the area (and its name) is not the viewer's to know
			}
			ns.Widgets = make([]WidgetV2, 0, len(s.Widgets))
			for _, w := range s.Widgets {
				if w, ok := restrict(w); ok {
					ns.Widgets = append(ns.Widgets, w)
				}
			}
			if len(ns.Widgets) == 0 && len(s.Widgets) > 0 {
				continue // everything in it is hidden from the viewer
			}
			nt.Sections = append(nt.Sections, ns)
		}
		out.Tabs = append(out.Tabs, nt)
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
