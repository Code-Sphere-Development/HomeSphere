package devices

import (
	"encoding/json"
	"strings"
)

// CapType is the kind of a capability (Spec 7.2).
type CapType string

// Capability types.
const (
	CapSwitch       CapType = "switch"
	CapLight        CapType = "light"
	CapLock         CapType = "lock"
	CapCover        CapType = "cover"
	CapClimate      CapType = "climate"
	CapFan          CapType = "fan"
	CapVacuum       CapType = "vacuum"
	CapAlarm        CapType = "alarm"
	CapSensor       CapType = "sensor"
	CapBinarySensor CapType = "binary_sensor"
	CapNumber       CapType = "number"
	CapSelect       CapType = "select"
	CapCamera       CapType = "camera"
	CapMediaPlayer  CapType = "media_player"
	CapButton       CapType = "button"
	CapEvent        CapType = "event"
	CapGeneric      CapType = "generic"
)

// ParamKind is the value kind of a command parameter.
type ParamKind string

// Parameter kinds.
const (
	ParamNumber ParamKind = "number"
	ParamString ParamKind = "string"
	ParamColor  ParamKind = "color" // "#rrggbb"
)

// ParamSpec describes one command parameter; Min and Max are nil if unbounded.
type ParamSpec struct {
	Name     string
	Kind     ParamKind
	Min, Max *float64
}

// CommandSpec describes a command a capability type accepts.
type CommandSpec struct {
	Name   string
	Params []ParamSpec
}

func cmd(name string, params ...ParamSpec) CommandSpec {
	return CommandSpec{Name: name, Params: params}
}

func ranged(name string, lo, hi float64) ParamSpec {
	return ParamSpec{Name: name, Kind: ParamNumber, Min: &lo, Max: &hi}
}

func num(name string) ParamSpec     { return ParamSpec{Name: name, Kind: ParamNumber} }
func str(name string) ParamSpec     { return ParamSpec{Name: name, Kind: ParamString} }
func color(name string) ParamSpec   { return ParamSpec{Name: name, Kind: ParamColor} }
func percent(name string) ParamSpec { return ranged(name, 0, 100) }

var switchCommands = []CommandSpec{cmd("turn_on"), cmd("turn_off"), cmd("toggle")}

var commandTable = map[CapType][]CommandSpec{
	CapSwitch: switchCommands,
	CapLight: append(append([]CommandSpec{}, switchCommands...),
		cmd("set_brightness", percent("value")),
		cmd("set_color_temp", ranged("kelvin", 1500, 9000)),
		cmd("set_color", color("rgb"))),
	CapLock:    {cmd("lock"), cmd("unlock"), cmd("open")},
	CapCover:   {cmd("open"), cmd("close"), cmd("stop"), cmd("set_position", percent("value"))},
	CapClimate: {cmd("set_mode", str("mode")), cmd("set_target_temperature", num("value"))},
	CapFan:     {cmd("turn_on"), cmd("turn_off"), cmd("set_percentage", percent("value"))},
	CapVacuum:  {cmd("start"), cmd("stop"), cmd("pause"), cmd("return_home")},
	CapAlarm:   {cmd("arm_home"), cmd("arm_away"), cmd("arm_night"), cmd("disarm")},
	CapNumber:  {cmd("set_value", num("value"))},
	CapSelect:  {cmd("select_option", str("option"))},
	CapMediaPlayer: {cmd("turn_on"), cmd("turn_off"), cmd("play"), cmd("pause"), cmd("next"), cmd("previous"),
		cmd("set_volume", percent("value"))},
	CapButton: {cmd("press")},
	// sensor, binary_sensor, camera, event, generic: no commands
}

// optionalCommands are offered only when the capability's attributes say
// the device supports them: a lock's "open" (pull the latch, the door
// springs open) needs "unlatch": true; "unlock" then only unbolts.
var optionalCommands = map[CapType]map[string]string{
	CapLock: {"open": "unlatch"},
}

// CommandsFor returns the commands one capability accepts: those of its
// type, without optional ones its attributes (a JSON object) do not enable.
func CommandsFor(t CapType, attrs json.RawMessage) []CommandSpec {
	all := Commands(t)
	opt := optionalCommands[t]
	if len(opt) == 0 {
		return all
	}
	var a map[string]any
	_ = json.Unmarshal(attrs, &a)
	out := all[:0]
	for _, c := range all {
		if flag, ok := opt[c.Name]; ok && a[flag] != true {
			continue
		}
		out = append(out, c)
	}
	return out
}

// Commands returns the commands a capability of type t accepts. The result
// is a copy; types without commands (and unknown types) return nil.
func Commands(t CapType) []CommandSpec {
	src := commandTable[t]
	if len(src) == 0 {
		return nil
	}
	out := make([]CommandSpec, len(src))
	for i, c := range src {
		out[i] = CommandSpec{Name: c.Name, Params: append([]ParamSpec(nil), c.Params...)}
	}
	return out
}

// DefaultSecurityRelevant says whether capabilities of type t are security
// relevant by default. For these types (lock, alarm, camera) it is not a
// default but a rule: they are always security relevant.
func DefaultSecurityRelevant(t CapType) bool {
	switch t {
	case CapLock, CapAlarm, CapCamera:
		return true
	}
	return false
}

// DisplayType is how a capability is presented (icon, wording, standard
// dashboards). Only the display types in displayCompat exist, each usable
// only for the capability types listed there.
type DisplayType string

// displayCompat lists every known display type with the capability types it
// may be used for. Every capability type is a display type compatible with
// itself. lock, alarm and camera appear nowhere else and nothing else
// appears for them: "ein Schloss ist ein Schloss" – a security relevant
// capability can neither be disguised nor can something be disguised as one.
// event (button presses) is isolated the same way: view only, shown only as
// itself, and nothing else is shown as event.
var displayCompat = map[DisplayType][]CapType{
	"light":        {CapLight, CapSwitch},
	"outlet":       {CapSwitch},
	"door":         {CapBinarySensor},
	"window":       {CapBinarySensor},
	"motion":       {CapBinarySensor},
	"water":        {CapBinarySensor},
	"smoke":        {CapBinarySensor},
	"co":           {CapBinarySensor},
	"connectivity": {CapBinarySensor}, // online/reachable: connected or disconnected
	"temperature":  {CapSensor},
	"humidity":     {CapSensor},
	"battery":      {CapSensor},
	"air_quality":  {CapSensor},
	"timestamp":    {CapSensor}, // a point in time (RFC 3339), shown in the viewer's zone and language
	"heating":      {CapClimate, CapSwitch},

	"switch":        {CapSwitch},
	"lock":          {CapLock},
	"cover":         {CapCover},
	"climate":       {CapClimate},
	"fan":           {CapFan},
	"vacuum":        {CapVacuum},
	"alarm":         {CapAlarm},
	"sensor":        {CapSensor},
	"binary_sensor": {CapBinarySensor},
	"number":        {CapNumber},
	"select":        {CapSelect},
	"camera":        {CapCamera},
	"media_player":  {CapMediaPlayer},
	"button":        {CapButton},
	"event":         {CapEvent},
	"generic":       {CapGeneric},
}

// DisplayCompatible reports whether a capability of type t may be shown as d.
// Unknown display types are compatible with nothing.
func DisplayCompatible(d DisplayType, t CapType) bool {
	for _, ct := range displayCompat[d] {
		if ct == t {
			return true
		}
	}
	return false
}

// categoryDisplay maps a device category to a display type. It applies only
// to capabilities compatible with that display type.
var categoryDisplay = map[string]DisplayType{
	"lamp":    "light",
	"outlet":  "outlet",
	"heating": "heating",
	"window":  "window",
	"door":    "door",
}

// EffectiveDisplayType resolves the presentation of c on a device with the
// given category: the capability's own override, then the category mapping,
// then the plugin hint (attributes.display_hint), then the capability type.
// Each candidate is used only if it is compatible with the capability type;
// unknown and incompatible values are skipped.
func EffectiveDisplayType(c Capability, deviceCategory string) DisplayType {
	if d := DisplayType(c.DisplayOverride); d != "" && DisplayCompatible(d, c.Type) {
		return d
	}
	if d, ok := categoryDisplay[deviceCategory]; ok && DisplayCompatible(d, c.Type) {
		return d
	}
	if len(c.Attributes) > 0 {
		var a struct {
			Hint string `json:"display_hint"`
		}
		if json.Unmarshal(c.Attributes, &a) == nil && DisplayCompatible(DisplayType(a.Hint), c.Type) {
			return DisplayType(a.Hint)
		}
	}
	return DisplayType(c.Type)
}

// KnownCapType reports whether t is a capability type.
func KnownCapType(t CapType) bool { return DisplayCompatible(DisplayType(t), t) }

// mobileCategories are device categories that move with a person (phone,
// watch, tablet): they have no room unless one is set, do not count as
// "ohne Raum" and can belong to a person.
var mobileCategories = map[string]bool{"phone": true, "smartphone": true, "watch": true, "tablet": true, "mobile": true}

// IsMobileCategory reports whether a device category is a mobile one (any case).
func IsMobileCategory(category string) bool {
	return mobileCategories[strings.ToLower(strings.TrimSpace(category))]
}
