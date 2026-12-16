package main

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

// Zigbee2MQTT 2.x shapes of <base>/bridge/devices. Only the fields the
// plugin uses are decoded; everything unknown is ignored, so partial or
// future payloads never fail the whole list.

// z2mDevice is one entry of bridge/devices.
type z2mDevice struct {
	IEEEAddress  string `json:"ieee_address"`
	FriendlyName string `json:"friendly_name"`
	Type         string `json:"type"` // Coordinator, Router, EndDevice
	PowerSource  string `json:"power_source"`
	Supported    *bool  `json:"supported"`
	Disabled     bool   `json:"disabled"`
	Manufacturer string `json:"manufacturer"`
	ModelID      string `json:"model_id"`
	// InterviewState is PENDING, IN_PROGRESS, SUCCESSFUL or FAILED (2.x).
	// Older versions send the two booleans instead.
	InterviewState     string         `json:"interview_state"`
	Interviewing       *bool          `json:"interviewing"`
	InterviewCompleted *bool          `json:"interview_completed"`
	Definition         *z2mDefinition `json:"definition"`
}

type z2mDefinition struct {
	Model   string      `json:"model"`
	Vendor  string      `json:"vendor"`
	Exposes []z2mExpose `json:"exposes"`
	// OTA support: supports_ota (bool) in bridge/devices; older or
	// differing builds carry ota (bool or an object) instead.
	SupportsOTA *bool           `json:"supports_ota"`
	OTA         json.RawMessage `json:"ota"`
}

// z2mExpose is an entry of definition.exposes: a specific type (light,
// switch, lock, cover, climate, fan) with features, or a generic one
// (binary, numeric, enum, text, composite, list).
type z2mExpose struct {
	Type      string      `json:"type"`
	Name      string      `json:"name"`
	Label     string      `json:"label"`
	Property  string      `json:"property"`
	Endpoint  string      `json:"endpoint"`
	Access    int         `json:"access"` // bit 1 published, 2 settable, 4 gettable
	Category  string      `json:"category"`
	Unit      string      `json:"unit"`
	Values    []any       `json:"values"`
	ValueMin  *float64    `json:"value_min"`
	ValueMax  *float64    `json:"value_max"`
	ValueStep *float64    `json:"value_step"`
	ValueOn   any         `json:"value_on"`
	ValueOff  any         `json:"value_off"`
	ValueTog  any         `json:"value_toggle"`
	Features  []z2mExpose `json:"features"`
}

// Interview states.
const (
	interviewOK     = "SUCCESSFUL"
	interviewFailed = "FAILED"
)

// interview returns the normalized interview state; without any
// information the device counts as interviewed.
func (d z2mDevice) interview() string {
	if s := strings.ToUpper(d.InterviewState); s != "" {
		return s
	}
	switch {
	case d.InterviewCompleted != nil && *d.InterviewCompleted:
		return interviewOK
	case d.Interviewing != nil && *d.Interviewing:
		return "IN_PROGRESS"
	case d.InterviewCompleted != nil:
		return interviewFailed
	}
	return interviewOK
}

// normalizeIEEE returns an IEEE address the way the core normalizes it:
// lowercase, without separators and 0x prefix.
func normalizeIEEE(v string) string {
	v = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(v)), "0x")
	return strings.NewReplacer(":", "", "-", "", ".", "").Replace(v)
}

func (e z2mExpose) published() bool { return e.Access == 0 || e.Access&1 != 0 }
func (e z2mExpose) settable() bool  { return e.Access&2 != 0 }

func (e z2mExpose) feature(names ...string) *z2mExpose {
	for i := range e.Features {
		for _, n := range names {
			if e.Features[i].Name == n {
				return &e.Features[i]
			}
		}
	}
	return nil
}

func (e z2mExpose) stringValues() []string {
	var out []string
	for _, v := range e.Values {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// binding links one capability to the Zigbee2MQTT properties it reads
// (state) and writes (commands). The property names are exact payload keys.
type binding struct {
	CapID  string // external capability ID: <ieee>/<suffix>
	Device string // IEEE (normalized)
	Type   string // capability type

	// Main property: the on/off or lock state, the sensor's value, the
	// action. Switch, light, lock, cover, fan also use it for commands.
	Prop string
	// On, Off, Toggle are the payload values of the state property.
	On, Off, Toggle any

	BrightnessProp string
	BrightnessMax  float64
	ColorTempProp  string
	MiredMin       float64 // 0: unknown
	MiredMax       float64
	ColorProp      string // "color"
	ColorKind      string // "xy" or "hs"

	PositionProp string   // cover
	StateValues  []string // cover: OPEN/CLOSE/STOP as the device spells them

	ModeProp      string // climate system_mode, fan mode
	Modes         []string
	SetpointProp  string
	SetpointMin   *float64
	SetpointMax   *float64
	TempProp      string // climate local_temperature
	RunningProp   string // climate running_state
	LockStateProp string // lock lock_state

	Suffix string // event capabilities: the button

	// Settings (number, select, button and the switches and binary sensors
	// of config exposes): Setting marks them, so they never count as the
	// device's main function; RangeMin/RangeMax bound a number; for a select
	// Modes lists the options; a button sends On as the value of Prop.
	Setting                       bool
	RangeMin, RangeMax, RangeStep *float64
}

// extraStateKeys are merged into the state of every capability of a device
// (health reads them) except event capabilities, which report only
// event and seq.
var extraStateKeys = []string{"battery", "linkquality"}

type sensorSpec struct{ hint string }

// sensorExposes are the numeric exposes that become sensor capabilities,
// by expose name; others are skipped.
var sensorExposes = map[string]sensorSpec{
	"temperature": {"temperature"}, "humidity": {"humidity"}, "pressure": {}, "illuminance": {},
	"illuminance_lux": {}, "power": {}, "energy": {}, "voltage": {}, "current": {},
	"co2": {"air_quality"}, "pm25": {"air_quality"}, "voc": {"air_quality"},
	"battery": {"battery"}, "linkquality": {},
}

// binaryExposes are the binary exposes that become binary sensors; the
// value is the display hint. "on" always means the alarming/active side
// (value_on of the expose: open for contact, detected for presence).
var binaryExposes = map[string]string{
	"occupancy": "motion", "presence": "motion", "contact": "door", "water_leak": "water",
	"smoke": "smoke", "carbon_monoxide": "co", "vibration": "", "tamper": "",
}

// mapDevice turns a Zigbee2MQTT device into a core device and the bindings
// of its capabilities. Unknown exposes are skipped; a device with nothing
// mappable gets one generic capability, so it is still reported.
func mapDevice(d z2mDevice, loc string) (pluginsdk.Device, []binding) {
	ieee := normalizeIEEE(d.IEEEAddress)
	name := strings.TrimSpace(d.FriendlyName)
	if name == "" {
		name = d.IEEEAddress
	}
	dev := pluginsdk.Device{ExternalID: ieee, Name: name, Manufacturer: d.Manufacturer, Model: d.ModelID,
		Identifiers: []pluginsdk.Identifier{{Kind: "ieee", Value: ieee}}}
	var exposes []z2mExpose
	if d.Definition != nil {
		if d.Definition.Vendor != "" {
			dev.Manufacturer = d.Definition.Vendor
		}
		if d.Definition.Model != "" {
			dev.Model = d.Definition.Model
		}
		exposes = d.Definition.Exposes
	}
	m := &mapper{loc: loc, ieee: ieee, seen: map[string]bool{}, settingIDs: map[string]bool{},
		confirms: d.Type == "Router" || strings.HasPrefix(strings.ToLower(d.PowerSource), "mains")}
	// Some thermostats (e.g. the Aqara E1 TRV in some Zigbee2MQTT versions)
	// expose system_mode as a writable enum of its own next to the climate
	// instead of as its feature: the climate takes it as its mode.
	for _, e := range exposes {
		if e.Type == "enum" && e.Name == "system_mode" && e.Property != "" && e.settable() && e.Category != "config" {
			m.modes = append(m.modes, e)
		}
	}
	var settings []z2mExpose
	for _, e := range exposes {
		if e.Category == "config" {
			settings = append(settings, e) // after everything else, see setting
			continue
		}
		switch e.Type {
		case "light":
			m.light(e)
		case "switch":
			m.switchLike(e, pluginsdk.TypeSwitch)
		case "lock":
			m.lock(e)
		case "cover":
			m.cover(e)
		case "climate":
			m.climate(e)
		case "fan":
			m.fan(e)
		case "binary":
			if !m.binarySensor(e) && !m.diagnostic(e) && e.settable() {
				settings = append(settings, e) // write-only: nothing to show, but to set
			}
		case "numeric":
			if !m.sensor(e) && !m.diagnostic(e) && e.settable() {
				settings = append(settings, e)
			}
		case "enum":
			if e.Name == "action" {
				m.actions(e)
			} else if !slices.ContainsFunc(m.modes, func(x z2mExpose) bool { return x.Property == e.Property }) {
				// a standalone system_mode is the climate's mode already
				if !m.diagnostic(e) && e.settable() {
					settings = append(settings, e)
				}
			}
		case "text":
			m.diagnostic(e)
		}
	}
	// Settings come last: they only add capabilities and never take the ID
	// of one the device had before (IDs are unique per device).
	for _, e := range settings {
		m.setting(e)
	}
	m.outletHint()
	// Diagnostics and settings alone do not make a device: it still gets its
	// generic capability.
	if !slices.ContainsFunc(m.caps, func(c pluginsdk.Capability) bool { return !c.Diagnostic && !m.settingIDs[c.ExternalID] }) {
		m.add(pluginsdk.Capability{Key: "generic", Name: exposeName(loc, "generic", "", ""), Type: pluginsdk.TypeGeneric},
			binding{Type: pluginsdk.TypeGeneric}, "generic")
	}
	dev.Capabilities = m.caps
	return dev, m.bindings
}

type mapper struct {
	loc      string // system language
	ieee     string
	confirms bool
	modes    []z2mExpose // standalone writable system_mode enums
	seen     map[string]bool
	// settingIDs are the capabilities made by setting.
	settingIDs map[string]bool
	caps       []pluginsdk.Capability
	bindings   []binding
}

// add registers a capability under <ieee>/<suffix>; duplicates are dropped.
func (m *mapper) add(c pluginsdk.Capability, b binding, suffix string) bool {
	id := m.ieee + "/" + suffix
	if m.seen[id] {
		return false
	}
	m.seen[id] = true
	c.ExternalID, c.Key = id, suffix
	b.CapID, b.Device = id, m.ieee
	b.Type = c.Type
	m.caps = append(m.caps, c)
	m.bindings = append(m.bindings, b)
	return true
}

// outletHint shows a lone measuring switch as an outlet.
func (m *mapper) outletHint() {
	switches, measures := 0, false
	for _, b := range m.bindings {
		switch {
		case b.Setting:
		case b.Type == pluginsdk.TypeSwitch:
			switches++
		case b.Type == pluginsdk.TypeSensor && (strings.HasSuffix(b.CapID, "/power") || strings.HasSuffix(b.CapID, "/energy")):
			measures = true
		}
	}
	if switches != 1 || !measures {
		return
	}
	for i := range m.caps {
		if m.caps[i].Type == pluginsdk.TypeSwitch && !m.settingIDs[m.caps[i].ExternalID] {
			m.caps[i].DisplayHint = "outlet"
		}
	}
}

func (m *mapper) stateFeature(e z2mExpose) *z2mExpose {
	f := e.feature("state")
	if f == nil || f.Property == "" {
		return nil
	}
	return f
}

func onOffToggle(f *z2mExpose, on, off any) (any, any, any) {
	if f.ValueOn != nil {
		on = f.ValueOn
	}
	if f.ValueOff != nil {
		off = f.ValueOff
	}
	var tog any = "TOGGLE"
	if f.ValueTog != nil {
		tog = f.ValueTog
	}
	return on, off, tog
}

func (m *mapper) switchLike(e z2mExpose, typ string) {
	f := m.stateFeature(e)
	if f == nil {
		return
	}
	b := binding{Prop: f.Property}
	b.On, b.Off, b.Toggle = onOffToggle(f, "ON", "OFF")
	m.add(pluginsdk.Capability{Name: exposeName(m.loc, "switch", e.Endpoint, ""), Type: typ, ConfirmsState: m.confirms && f.settable()},
		b, f.Property)
}

func (m *mapper) light(e z2mExpose) {
	f := m.stateFeature(e)
	if f == nil {
		return
	}
	b := binding{Prop: f.Property, BrightnessMax: 254}
	b.On, b.Off, b.Toggle = onOffToggle(f, "ON", "OFF")
	attrs := map[string]any{}
	var modes []string
	if br := e.feature("brightness"); br != nil && br.Property != "" {
		b.BrightnessProp = br.Property
		if br.ValueMax != nil && *br.ValueMax > 0 {
			b.BrightnessMax = *br.ValueMax
		}
	}
	if ct := e.feature("color_temp"); ct != nil && ct.Property != "" {
		b.ColorTempProp = ct.Property
		modes = append(modes, "color_temp")
		if ct.ValueMin != nil && ct.ValueMax != nil && *ct.ValueMin > 0 && *ct.ValueMax > *ct.ValueMin {
			// A reversed or empty range is a broken definition: no range.
			b.MiredMin, b.MiredMax = *ct.ValueMin, *ct.ValueMax
			attrs["min_kelvin"] = math.Round(1e6 / b.MiredMax)
			attrs["max_kelvin"] = math.Round(1e6 / b.MiredMin)
		}
	}
	for _, kind := range []string{"xy", "hs"} {
		if c := e.feature("color_" + kind); c != nil && c.Property != "" && b.ColorProp == "" {
			b.ColorProp, b.ColorKind = c.Property, kind
			modes = append(modes, kind)
		}
	}
	if len(modes) > 0 {
		attrs["color_modes"] = modes
	}
	c := pluginsdk.Capability{Name: exposeName(m.loc, "light", e.Endpoint, ""), Type: pluginsdk.TypeLight,
		ConfirmsState: m.confirms && f.settable()}
	if len(attrs) > 0 {
		c.Attributes = attrs
	}
	m.add(c, b, f.Property)
}

func (m *mapper) lock(e z2mExpose) {
	f := m.stateFeature(e)
	if f == nil {
		return
	}
	b := binding{Prop: f.Property}
	b.On, b.Off, b.Toggle = onOffToggle(f, "LOCK", "UNLOCK")
	if ls := e.feature("lock_state"); ls != nil {
		b.LockStateProp = ls.Property
	}
	m.add(pluginsdk.Capability{Name: exposeName(m.loc, "lock", e.Endpoint, ""), Type: pluginsdk.TypeLock, ConfirmsState: f.settable()}, b, f.Property)
}

func (m *mapper) cover(e z2mExpose) {
	st := m.stateFeature(e)
	pos := e.feature("position")
	if pos != nil && pos.Property == "" {
		pos = nil
	}
	if st == nil && pos == nil {
		return
	}
	b := binding{}
	if st != nil {
		b.Prop, b.StateValues = st.Property, st.stringValues()
	}
	if pos != nil {
		b.PositionProp = pos.Property
	}
	m.add(pluginsdk.Capability{Name: exposeName(m.loc, "cover", e.Endpoint, ""), Type: pluginsdk.TypeCover,
		ConfirmsState: m.confirms && pos != nil && pos.settable()}, b, "cover"+endpointSuffix(e.Endpoint))
}

func endpointSuffix(ep string) string {
	if ep == "" {
		return ""
	}
	return "_" + ep
}

func (m *mapper) climate(e z2mExpose) {
	b := binding{}
	attrs := map[string]any{}
	for _, name := range []string{"occupied_heating_setpoint", "current_heating_setpoint"} {
		if f := e.feature(name); f != nil && f.Property != "" {
			b.SetpointProp = f.Property
			b.SetpointMin, b.SetpointMax = f.ValueMin, f.ValueMax
			if f.ValueMin != nil {
				attrs["min_temperature"] = *f.ValueMin
			}
			if f.ValueMax != nil {
				attrs["max_temperature"] = *f.ValueMax
			}
			if f.ValueStep != nil {
				attrs["temperature_step"] = *f.ValueStep
			}
			break
		}
	}
	f := e.feature("system_mode")
	if f == nil || f.Property == "" {
		f = m.standaloneMode(e.Endpoint)
	}
	if f != nil && f.Property != "" {
		b.ModeProp, b.Modes = f.Property, f.stringValues()
		if len(b.Modes) > 0 {
			attrs["modes"] = b.Modes
			if l := valueLabels(m.loc, b.Modes); l != nil {
				attrs["mode_labels"] = l
			}
		}
	}
	if f := e.feature("local_temperature"); f != nil {
		b.TempProp = f.Property
	}
	if f := e.feature("running_state"); f != nil {
		b.RunningProp = f.Property
	}
	if b.SetpointProp == "" && b.ModeProp == "" {
		return
	}
	c := pluginsdk.Capability{Name: exposeName(m.loc, "climate", e.Endpoint, ""), Type: pluginsdk.TypeClimate,
		ConfirmsState: m.confirms && b.SetpointProp != ""}
	if len(attrs) > 0 {
		c.Attributes = attrs
	}
	m.add(c, b, "climate"+endpointSuffix(e.Endpoint))
}

// standaloneMode returns the standalone system_mode enum of the endpoint
// (nil if there is none).
func (m *mapper) standaloneMode(endpoint string) *z2mExpose {
	for i := range m.modes {
		if m.modes[i].Endpoint == endpoint {
			return &m.modes[i]
		}
	}
	return nil
}

func (m *mapper) fan(e z2mExpose) {
	st := m.stateFeature(e)
	mode := e.feature("mode")
	if st == nil && (mode == nil || mode.Property == "") {
		return
	}
	b := binding{}
	if st != nil {
		b.Prop = st.Property
		b.On, b.Off, b.Toggle = onOffToggle(st, "ON", "OFF")
	}
	if mode != nil {
		b.ModeProp, b.Modes = mode.Property, mode.stringValues()
	}
	m.add(pluginsdk.Capability{Name: exposeName(m.loc, "fan", e.Endpoint, ""), Type: pluginsdk.TypeFan, ConfirmsState: m.confirms},
		b, "fan"+endpointSuffix(e.Endpoint))
}

// nameOf is the display name of a generic expose: from the names table by
// expose name (or property), else the expose label, else the humanized name.
func (m *mapper) nameOf(e z2mExpose) string {
	key := e.Name
	if key == "" {
		key = e.Property
	}
	return exposeName(m.loc, key, e.Endpoint, e.Label)
}

func (m *mapper) sensor(e z2mExpose) bool {
	// Known names are handled here (even when unusable); unknown ones are
	// left to diagnostic.
	spec, ok := sensorExposes[e.Name]
	if !ok {
		return false
	}
	if e.Property == "" || !e.published() {
		return true
	}
	c := pluginsdk.Capability{Name: m.nameOf(e), Type: pluginsdk.TypeSensor, DisplayHint: spec.hint}
	if e.Unit != "" {
		c.Attributes = map[string]any{"unit": e.Unit}
	}
	m.add(c, binding{Prop: e.Property}, e.Property)
	return true
}

func (m *mapper) binarySensor(e z2mExpose) bool {
	// Known names are handled here (even when unusable); unknown ones are
	// left to diagnostic.
	hint, ok := binaryExposes[e.Name]
	if !ok {
		return false
	}
	if e.Property == "" || !e.published() {
		return true
	}
	b := binding{Prop: e.Property, On: e.ValueOn, Off: e.ValueOff}
	if b.On == nil {
		// Zigbee2MQTT's contact is true when closed; "on" is open.
		b.On, b.Off = e.Name != "contact", e.Name == "contact"
	}
	m.add(pluginsdk.Capability{Name: m.nameOf(e), Type: pluginsdk.TypeBinarySensor, DisplayHint: hint}, b, e.Property)
	return true
}

// diagnostic reports an expose nothing else maps as a disabled raw value
// (sensor; binary ones as binary sensor), so everything the device sends
// can be shown and used.
// It reports whether it made a capability.
func (m *mapper) diagnostic(e z2mExpose) bool {
	if e.Property == "" || !e.published() {
		return false
	}
	c := pluginsdk.Capability{Name: m.nameOf(e), Type: pluginsdk.TypeSensor, Diagnostic: true}
	b := binding{Prop: e.Property}
	if e.Type == "binary" {
		c.Type = pluginsdk.TypeBinarySensor
		b.On, b.Off = e.ValueOn, e.ValueOff
		if b.On == nil {
			b.On, b.Off = true, false
		}
	} else if e.Unit != "" {
		c.Attributes = map[string]any{"unit": e.Unit}
	}
	if e.Type == "enum" {
		// The state keeps the raw value; the labels only change how it is shown.
		if l := valueLabels(m.loc, e.stringValues()); l != nil {
			if c.Attributes == nil {
				c.Attributes = map[string]any{}
			}
			c.Attributes["value_labels"] = l
		}
	}
	return m.add(c, b, e.Property)
}

// actions turns the action enum into one event capability per button.
func (m *mapper) actions(e z2mExpose) {
	events := map[string][]string{} // suffix -> event names
	var suffixes []string
	for _, v := range e.stringValues() {
		suffix, ev := mapAction(v)
		if _, ok := events[suffix]; !ok {
			suffixes = append(suffixes, suffix)
		}
		if !contains(events[suffix], ev) {
			events[suffix] = append(events[suffix], ev)
		}
	}
	if len(suffixes) == 0 {
		suffixes, events[""] = []string{""}, nil
	}
	sort.Strings(suffixes)
	for _, s := range suffixes {
		sort.SliceStable(events[s], func(i, j int) bool { return eventRank(events[s][i]) < eventRank(events[s][j]) })
		name := exposeName(m.loc, "action", "", "")
		if s != "" {
			name = exposeName(m.loc, "button", "", "") + " " + suffixName(m.loc, s)
		}
		m.add(pluginsdk.Capability{Name: name, Type: pluginsdk.TypeEvent,
			Attributes: map[string]any{"events": append([]string{}, events[s]...)}},
			binding{Prop: e.Property, Suffix: s}, strings.TrimPrefix(eventCapID("", s), "/"))
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// eventCapID returns the capability ID of an event capability.
func eventCapID(ieee, suffix string) string {
	if suffix == "" {
		return ieee + "/action"
	}
	return ieee + "/action_" + suffix
}

// sameValue compares a JSON value with an expose value (true, "ON", 1),
// case-insensitive for strings.
func sameValue(v, want any) bool {
	if want == nil {
		return false
	}
	if a, ok := v.(string); ok {
		b, ok := want.(string)
		return ok && strings.EqualFold(a, b)
	}
	return fmt.Sprint(v) == fmt.Sprint(want)
}
