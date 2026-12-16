package dashboards

import (
	"encoding/json"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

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
	// Tiles with a name and a state line: two cells where the screen is narrow, three on the
	// desktop (12 columns: two cells are only about a sixth of the width and cut names and states).
	wideOnDesktop = tileSize{Size{2, 1}, Size{2, 1}, Size{3, 1}}
	genGroup      = generated{"group", wideOnDesktop}
	genTile       = generated{"tile", wideOnDesktop}
	genLight      = generated{"light", tileSize{Size{2, 1}, Size{2, 1}, Size{3, 1}}}
	// Heating in the Raumklima dashboard: one row high (symbol, name and state,
	// − target +) where there is room, two rows on the phone where the stepper
	// moves below the name.
	genClimat = generated{"climate", tileSize{Size{4, 2}, Size{8, 1}, Size{5, 1}}}
	genValue  = generated{"value", tileSize{Size{1, 1}, Size{2, 1}, Size{2, 1}}}
	genLock   = generated{"lock", wideOnDesktop}
	genCamera = generated{"camera", tileSize{Size{4, 2}, Size{4, 3}, Size{6, 3}}}
	// Covers: two rows high, so the tile carries the open / stop / close buttons.
	genCover = generated{"cover", tileSize{Size{2, 2}, Size{2, 2}, Size{3, 2}}}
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
		sz := mediaSize(c)
		wide := Size{W: mediaColsTablet, H: sz.H}
		return generated{"media", tileSize{sz, wide, sz}}
	case "cover", "shade", "blind", "curtain", "awning", "window_cover":
		return genCover
	}
	return genTile // alarm, door, window, motion, water, smoke, co, fan, heating
}

// climateValueTypes are the display types of the measured values that the
// Raumklima dashboard gathers into one device_values card per device.
var climateValueTypes = []devices.DisplayType{"temperature", "humidity", "air_quality"}

func isClimateValue(dt devices.DisplayType) bool {
	for _, v := range climateValueTypes {
		if dt == v {
			return true
		}
	}
	return false
}

// isHeating tells whether a capability of the Raumklima dashboard is a
// heating (a thermostat or a radiator): it comes first in its room and a room
// with one comes first in the dashboard.
func isHeating(dt devices.DisplayType) bool { return dt == "climate" || dt == "heating" }

// Width estimate of a device_values card (rem). The card is made of the
// device name (bold, one line, room for the "…" menu) and a row of values:
// each a round symbol, a gap and the wider of its label (small, about 0.4 rem
// per character) and its value (bold, about 0.6 rem per character; a measured
// value such as "23,6 °C" or "1013,2 hPa" is taken as valueChars long). The
// card's padding and the gaps between the values are added. A grid column is
// taken as colRem wide including its gap; the numbers are deliberately on the
// safe side (too wide wastes a little room, too narrow cuts values off).
const (
	dvPadding   = 1.5  // left and right padding of the card
	dvMenu      = 2.0  // room kept free for the "…" menu next to the name
	dvIcon      = 2.0  // round symbol
	dvIconGap   = 0.5  // symbol to text
	dvValueGap  = 1.5  // between two values
	dvNameChar  = 0.55 // bold device name
	dvLabelChar = 0.4  // small label
	dvValueChar = 0.6  // bold value
	valueChars  = 8    // "23,6 °C", "1013 hPa"
	// Column width incl. gap per form factor: desktop 5.5 rem; on a tablet
	// (8 columns) and a phone (4 columns) the columns are narrower.
	colRemDesktop = 5.5
	colRemTablet  = 5.0
	colRemPhone   = 5.0
)

// deviceValuesSize is the size of a device_values card for a device called
// name with values labelled labels (one entry per value; "" when unknown). The
// width follows the room the name and the row of values need (at least 3
// columns, at most the grid). When the row does not fit even the whole grid,
// the card is two rows high and the values spread over two rows; on a phone
// that is from three values on (they stand in two columns there).
func deviceValuesSize(name string, labels []string, ff FormFactor) Size {
	nameW := float64(utf8.RuneCountInString(name))*dvNameChar + dvMenu + dvPadding
	row := dvPadding - dvValueGap
	for _, l := range labels {
		lw := float64(utf8.RuneCountInString(l)) * dvLabelChar
		row += dvIcon + dvIconGap + max(lw, valueChars*dvValueChar) + dvValueGap
	}
	need := max(nameW, row)
	cols, colRem := Columns(ff), colRemDesktop
	switch ff {
	case FFTablet:
		colRem = colRemTablet
	case FFPhone:
		colRem = colRemPhone
	}
	if ff == FFPhone {
		// One column of the phone grid is the whole width: the values stand in
		// two columns from three on, or when the row is too wide for one.
		h := 1
		if len(labels) >= 3 || row > float64(cols)*colRem {
			h = 2
		}
		return Size{W: cols, H: h}
	}
	w, h := max(3, int(math.Ceil(need/colRem))), 1
	if w > cols {
		w, h = cols, 2
	}
	return Size{W: w, H: h}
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
	case TemplateMap:
		return generateMap(ff)
	}
	tpl, ok := LookupTemplate(template)
	if !ok || !tpl.Available {
		return singleTab(false, secs)
	}
	// The Raumklima dashboard gathers the measured values of a device into one
	// device_values card and puts heating first (see below).
	climate := template == TemplateClimate
	type entry struct {
		dev  devices.DeviceView
		cap  devices.CapabilityView // the capability of a tile; the first value of a device_values card
		vals []devices.CapabilityView
		name string
		heat bool
	}
	var entries []entry
	heatAreas := map[string]bool{}
	for _, d := range visible {
		var vals []devices.CapabilityView
		for _, c := range d.Capabilities {
			if !tpl.shows[c.DisplayType] || c.Level < policy.LevelView {
				continue
			}
			// A contact group (windows, doors) repeats its members: it never
			// joins a generated dashboard, so Sicherheit stays as it is.
			if d.IsGroup && c.Type == devices.CapBinarySensor {
				continue
			}
			if climate && !d.IsGroup && isClimateValue(c.DisplayType) {
				vals = append(vals, c)
				continue
			}
			e := entry{dev: d, cap: c, name: strings.ToLower(d.Name), heat: climate && isHeating(c.DisplayType)}
			if e.heat && d.Area != nil {
				heatAreas[d.Area.ID] = true
			}
			entries = append(entries, e)
		}
		if len(vals) > 0 {
			entries = append(entries, entry{dev: d, cap: vals[0], vals: vals, name: strings.ToLower(d.Name)})
		}
	}
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if climate {
			// Rooms with a heating first; the rest (rooms without one, then no room) keep their order.
			if ha, hb := a.dev.Area != nil && heatAreas[a.dev.Area.ID], b.dev.Area != nil && heatAreas[b.dev.Area.ID]; ha != hb {
				return ha
			}
		}
		if c := devices.CompareAreas(a.dev.Area, b.dev.Area); c != 0 {
			return c < 0 // floor, then room name; no room last
		}
		if climate && a.heat != b.heat {
			return a.heat // heating first in its room, then the devices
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
			sec := SectionV2{ID: "s" + strconv.Itoa(k+1), Title: title, AreaID: areaID, Widgets: []WidgetV2{}}
			if template == TemplateLighting {
				sec.Action = SectionActionLightsOff // "Aus" in the heading of each room
			}
			secs = append(secs, sec)
		}
		n++
		s := &secs[len(secs)-1]
		id := "w" + strconv.Itoa(n)
		if e.vals != nil {
			labels := make([]string, len(e.vals))
			for i, c := range e.vals {
				labels[i] = c.Name
			}
			sz := deviceValuesSize(e.dev.Name, labels, ff)
			types := make([]string, len(climateValueTypes))
			for i, dt := range climateValueTypes {
				types[i] = string(dt)
			}
			cfg, _ := json.Marshal(map[string]any{"display_types": types})
			s.Widgets = append(s.Widgets, WidgetV2{ID: id, Type: "device_values", W: min(sz.W, cols), H: sz.H, DeviceID: e.dev.ID, Config: cfg})
			continue
		}
		g := generatedFor(template, e.dev, e.cap)
		sz := g.size.of(ff)
		w := WidgetV2{ID: id, Type: g.typ, W: min(sz.W, cols), H: sz.H, CapabilityID: e.cap.ID, ReadOnly: e.cap.Level < policy.LevelControl}
		if climate && g.typ == "climate" {
			// A flame; the tile turns orange while it heats (active_color).
			w.Config = json.RawMessage(`{"icon":"mdi:fire","active_color":"orange"}`)
		}
		s.Widgets = append(s.Widgets, w)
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
		if has["light"] {
			add("lights_off", SubWidget{}, nil) // "Alle aus"
		}
	case TemplateMedia:
		chip("info_count", "media_player")
	case TemplateCovers:
		// "x open" counts every kind of cover of the dashboard (see aggregated in the web).
		if has["cover"] || has["shade"] || has["blind"] || has["curtain"] || has["awning"] || has["window_cover"] {
			add("info_count", SubWidget{}, map[string]string{"display_type": "cover"})
		}
	case TemplateTodo:
		if len(lists) > 0 {
			add("info_tasks", SubWidget{}, nil)
		}
	case TemplateEnergy:
		// No chips: the figures are the widget energy_stats on top of the page.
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
// stacked on tablets and phones. The two lists are only as high as their
// rows need (rowsHeight), at most as high as the sizes below.
var (
	genEnergyUsage    = generated{"energy_usage", tileSize{Size{4, 5}, Size{8, 5}, Size{8, 5}}}
	genPowerList      = generated{"power_list", tileSize{Size{4, 4}, Size{8, 4}, Size{4, 5}}}
	genEnergyByDevice = generated{"energy_by_device", tileSize{Size{4, 5}, Size{8, 5}, Size{12, 5}}}
	// The figure cards above everything (two by two on a phone), and the
	// distribution diagram over the full width; its height follows its rows.
	genEnergyStats = generated{"energy_stats", tileSize{Size{4, 4}, Size{8, 2}, Size{12, 2}}}
	genEnergyFlow  = generated{"energy_flow", tileSize{Size{4, 10}, Size{8, 7}, Size{12, 7}}}
)

// Estimated heights (px) of the rows of the two lists and of what stands
// around them (padding, title, header line, footnote), and of one grid row
// (--tile-row 4.5 rem plus the gap of 0.5 rem). Deliberately on the safe side:
// too high wastes a little room, too low would hide rows behind a scrollbar.
const (
	powerBase, powerRow       = 104, 28 // title with total, footnote
	byDeviceBase, byDeviceRow = 100, 31 // title with the period switch, table header
	byDevicePhoneExtra        = 44      // the period switch wraps below the title on narrow screens
	gridRowPx, gridGapPx      = 72, 8
	maxListRows               = 6
	maxMediaRows              = 12
	// Below 11 rem the table of devices drops its period switch (EnergyByDevice.svelte): three rows.
	minPowerRows, minByDeviceRows = 2, 3
	byDeviceTop                   = 4 // devices with a row of their own; the rest folds into "n weitere" (EnergyByDevice.svelte)
)

// The distribution diagram: head with the period switch, the sum, the room
// chips and the note around it; per device row and per room (gap and label)
// on a wide screen, per room block and device row on a phone.
const (
	flowBase, flowRow, flowRoom                = 150, 22, 24
	flowPhoneBase, flowPhoneRoom, flowPhoneRow = 160, 52, 33
	maxFlowRows                                = 16
)

// rowsHeight is the number of grid rows (at least minRows) that hold px of
// content, within the limits of the lists.
func rowsHeight(px, minRows int) int {
	h := (px + gridGapPx + gridRowPx + gridGapPx - 1) / (gridRowPx + gridGapPx)
	return min(max(h, minRows), maxListRows)
}

// energyShape counts the devices with power or an energy counter and the
// rooms they stand in (devices without a room count as one more room): what
// the height of the distribution diagram follows.
func energyShape(visible []devices.DeviceView) (devs, rooms int) {
	seen := map[string]bool{}
	for _, d := range visible {
		if d.IsGroup {
			continue
		}
		var measures bool
		for _, c := range d.Capabilities {
			if c.Level < policy.LevelView {
				continue
			}
			if kind, _ := devices.EnergyOf(c); kind == devices.EnergyPower || kind == devices.EnergyMeter {
				measures = true
			}
		}
		if !measures {
			continue
		}
		devs++
		id := ""
		if d.Area != nil {
			id = d.Area.ID
		}
		seen[id] = true
	}
	return devs, len(seen)
}

// energySources tells whether the viewer sees a device with power (W/kW)
// and one with an energy counter (kWh). Groups repeat their members and do
// not count.
func energySources(visible []devices.DeviceView) (power, meter bool) {
	p, m := energyDevices(visible)
	return p > 0, m > 0
}

// energyDevices counts the devices the viewer sees with a power sensor and
// with an energy counter (see energySources).
func energyDevices(visible []devices.DeviceView) (power, meter int) {
	for _, d := range visible {
		if d.IsGroup {
			continue
		}
		var hasPower, hasMeter bool
		for _, c := range d.Capabilities {
			if c.Level < policy.LevelView {
				continue
			}
			switch kind, _ := devices.EnergyOf(c); kind {
			case devices.EnergyPower:
				hasPower = true
			case devices.EnergyMeter:
				hasMeter = true
			}
		}
		if hasPower {
			power++
		}
		if hasMeter {
			meter++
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
	nPower, nMeter := energyDevices(visible)
	power, meter := nPower > 0, nMeter > 0
	var ws []WidgetV2
	// h > 0 replaces the height of the size table (the list is only as high as its rows).
	add := func(g generated, alone bool, h int) {
		sz := g.size.of(ff)
		w := WidgetV2{ID: "w" + strconv.Itoa(len(ws)+1), Type: g.typ, W: min(sz.W, cols), H: sz.H}
		if h > 0 {
			w.H = min(sz.H, h)
		}
		if alone {
			w.W = cols
		}
		ws = append(ws, w)
	}
	if power || meter {
		add(genEnergyStats, true, 0)
	}
	if meter {
		add(genEnergyUsage, !power, 0)
	}
	if power {
		add(genPowerList, !meter, rowsHeight(powerBase+powerRow*nPower, minPowerRows))
	}
	if power || meter {
		nDev, nRoom := energyShape(visible)
		px := flowBase + flowRow*nDev + flowRoom*nRoom
		if ff == FFPhone {
			px = flowPhoneBase + flowPhoneRoom*nRoom + flowPhoneRow*nDev
		}
		// Taller than the lists' limit if the diagram needs it.
		h := (px + gridGapPx + gridRowPx + gridGapPx - 1) / (gridRowPx + gridGapPx)
		ws = append(ws, WidgetV2{ID: "w" + strconv.Itoa(len(ws)+1), Type: genEnergyFlow.typ, W: cols, H: min(maxFlowRows, max(h, 4))})
	}
	if meter {
		rows := min(nMeter, byDeviceTop+1)
		px := byDeviceBase + byDeviceRow*rows + 22 + 20 // the share bar and the price note
		if ff == FFPhone {
			px += byDevicePhoneExtra
		}
		add(genEnergyByDevice, true, rowsHeight(px, minByDeviceRows))
	}
	secs := []SectionV2{}
	if len(ws) > 0 {
		secs = append(secs, SectionV2{ID: "s1", Widgets: ws})
	}
	return withSubheader(Place(singleTab(false, secs), cols), subheaderFor(TemplateEnergy, visible, nil))
}

// Sizes of the Aufgaben dashboard: the cleaning plan over the full width
// (a day list on phones, so taller), below it the combined task view.
var (
	genChoreWeek = generated{"chore_week", tileSize{Size{4, 6}, Size{8, 4}, Size{12, 4}}}
	genTaskList  = generated{"task_list", tileSize{Size{4, 6}, Size{8, 6}, Size{12, 6}}}
)

// generateTodo builds the Aufgaben dashboard: on top the cleaning plan over
// the lists having recurring tasks (if any), then one section with the
// combined task view ("Alle Aufgaben": task_list with all_lists, which asks
// with the viewer's rights, so the layout names no list). Without a visible
// list the dashboard stays empty. Without a cleaning plan the combined view
// fills the page height.
func generateTodo(lists []TaskList, ff FormFactor) LayoutV2 {
	cols := Columns(ff)
	secs := []SectionV2{}
	if len(lists) == 0 {
		return Place(singleTab(false, secs), cols)
	}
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
	w := widget(genTaskList, map[string]any{"all_lists": true})
	w.W = cols
	secs = append(secs, SectionV2{ID: "s" + strconv.Itoa(len(secs)+1), W: w.W, Widgets: []WidgetV2{w}})
	return Place(singleTab(len(recurring) == 0, secs), cols)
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

// Media player card of the Medien dashboard: one large card per device,
// built like the details dialog (now playing and transport, volume, pickers
// and, when the device offers keys, the remote control below). The width is
// four columns on a phone and a desktop, the whole grid on a tablet; the
// height follows the content, estimated in px like the energy lists:
// deliberately on the safe side (the card does not scroll at its default size).
const (
	mediaPad       = 24  // padding of the card
	mediaGap       = 4   // least gap between two blocks; the card spreads the rest of the frame over the gaps
	mediaHeader    = 41  // name and state (two lines)
	mediaNowCover  = 80  // cover beside title and artist
	mediaNowIdle   = 19  // "Nichts wird abgespielt"
	mediaNowText   = 43  // title and artist
	mediaNowAlbum  = 62  // title, artist and album
	mediaProgress  = 19  // progress bar with times
	mediaRow       = 44  // transport row, toggles row, volume row with a mute key
	mediaVolume    = 22  // volume slider alone
	mediaField     = 61  // a labelled select
	mediaLabel     = 19  // "Fernbedienung"
	mediaDpad      = 192 // round d-pad (12 rem)
	mediaKeyRow    = 56  // back/home/menu, extra keys
	mediaRocker    = 110 // a rocker with both keys (two keys and the caption); with one key 66
	mediaRound     = 64  // play/pause alone
	mediaRemoteGap = 12
	mediaSlack     = 4
	mediaCols      = 4 // the full phone, a third of a desktop
	// A tablet column is only about 60 px wide: four columns (240 px) would wrap the
	// rockers and the transport row, so a card takes the whole grid there.
	mediaColsTablet = 8
	mediaExtraRow   = 4 // extra keys per row in a card of four columns
)

// The keys of the three groups of the remote control (the rest are extra keys).
var mediaPadKeys = map[string]bool{"up": true, "down": true, "left": true, "right": true, "select": true}
var mediaNavKeys = map[string]bool{"back": true, "home": true, "menu": true}
var mediaBottomKeys = map[string]bool{"play_pause": true, "volume_up": true, "volume_down": true, "channel_up": true, "channel_down": true}

// mediaSize is the size of the card of media player capability c.
func mediaSize(c devices.CapabilityView) Size {
	var a map[string]any
	if len(c.Attributes) > 0 {
		_ = json.Unmarshal(c.Attributes, &a)
	}
	listed := func(key, value string) bool {
		arr, _ := a[key].([]any)
		for _, v := range arr {
			if s, _ := v.(string); s == value {
				return true
			}
		}
		return false
	}
	count := func(key string) int { arr, _ := a[key].([]any); return len(arr) }
	// What the card draws: header, now playing (a cover only when the device reports
	// one now, text lines only for what it reports), the progress bar when
	// position and duration are reported, the transport row, shuffle/repeat in a
	// row of their own, the volume row (with a mute key when offered).
	var rep map[string]any
	if len(c.State.Reported) > 0 {
		_ = json.Unmarshal(c.State.Reported, &rep)
	}
	has := func(key string) bool { v, ok := rep[key]; s, isStr := v.(string); return ok && (!isStr || s != "") }
	now := mediaNowIdle
	switch {
	case has("media_image_url"):
		now = mediaNowCover
	case has("media_album"):
		now = mediaNowAlbum
	case has("media_title") || has("media_artist"):
		now = mediaNowText
	}
	px, blocks := mediaPad+mediaHeader+now+mediaRow+mediaVolume, 4
	if listed("supported_commands", "mute") {
		px += mediaRow - mediaVolume
	}
	if has("position") && has("duration") {
		px, blocks = px+mediaProgress, blocks+1
	}
	if listed("supported_commands", "shuffle") || listed("supported_commands", "repeat") {
		px, blocks = px+mediaRow, blocks+1
	}
	if listed("supported_commands", "select_source") && count("source_list") > 0 {
		px, blocks = px+mediaField, blocks+1
	}
	if listed("supported_commands", "play_media") && count("media_list") > 0 {
		px, blocks = px+mediaField, blocks+1
	}
	if listed("supported_commands", "send_key") {
		px, blocks = px+mediaLabel+mediaGap+mediaRemote(a), blocks+1
	}
	px += (blocks-1)*mediaGap + mediaSlack
	return Size{W: mediaCols, H: min(max((px+gridGapPx+gridRowPx+gridGapPx-1)/(gridRowPx+gridGapPx), 3), maxMediaRows)} // (the same safe-side rounding as rowsHeight)
}

// mediaRemote is the height of the remote control of a device with the
// attributes a: the d-pad, back/home/menu and the bottom row, each only when
// the device offers one of its keys (none declared: all common keys), and the
// further keys it declares in rows below.
func mediaRemote(a map[string]any) int {
	arr, _ := a["keys"].([]any)
	var pad, nav, round bool
	rocker := 0 // keys of the taller rocker
	extra := 0
	if len(arr) == 0 {
		pad, nav, round, rocker = true, true, true, 2
	}
	has := map[string]bool{}
	for _, v := range arr {
		k, _ := v.(string)
		switch {
		case mediaPadKeys[k]:
			pad = true
		case mediaNavKeys[k]:
			nav = true
		case mediaBottomKeys[k]:
			has[k] = true
			if k == "play_pause" {
				round = true
			}
		case k != "":
			extra++
		}
	}
	for _, pair := range [][2]string{{"volume_up", "volume_down"}, {"channel_up", "channel_down"}} {
		n := 0
		for _, k := range pair {
			if has[k] {
				n++
			}
		}
		rocker = max(rocker, n)
	}
	bottom := mediaRound
	if rocker > 0 {
		bottom = mediaRocker
		if rocker == 1 {
			bottom = 66
		}
	}
	px, parts := 0, 0
	for _, p := range []struct {
		on bool
		h  int
	}{{pad, mediaDpad}, {nav, mediaKeyRow}, {round || rocker > 0, bottom}, {extra > 0, ((extra + mediaExtraRow - 1) / mediaExtraRow) * mediaKeyRow}} {
		if p.on {
			px += p.h
			parts++
		}
	}
	if parts > 1 {
		px += (parts - 1) * mediaRemoteGap
	}
	return px
}
