package devices

import (
	"encoding/json"
	"math"
	"regexp"
	"strconv"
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
	CapText         CapType = "text"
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
	ParamBool   ParamKind = "bool"
	// ParamText is free text: unlike ParamString it may be empty and is
	// bounded by MinLen/MaxLen (a text capability's attributes) and Pattern.
	ParamText ParamKind = "text"
)

// Bounds of a text capability (attributes min_length, max_length, pattern).
const (
	TextDefaultMax = 255
	TextHardMax    = 1000
	// TextMaxPatternLen and TextMaxPatternGroups cap a pattern's size and
	// complexity. Go's regexp is linear time (no backtracking), so these
	// limits are defense in depth against absurd patterns.
	TextMaxPatternLen    = 200
	TextMaxPatternGroups = 10
)

// ParamSpec describes one command parameter; Min and Max are nil if unbounded.
type ParamSpec struct {
	Name     string
	Kind     ParamKind
	Min, Max *float64
	// Enum, if set, lists the only accepted string values.
	Enum []string
	// Optional parameters may be omitted.
	Optional bool
	// MinLen and MaxLen bound a ParamText in characters (MaxLen 0: TextHardMax);
	// Pattern, if set, must match the whole text.
	MinLen, MaxLen int
	Pattern        string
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
func boolean(name string) ParamSpec { return ParamSpec{Name: name, Kind: ParamBool} }
func text(name string) ParamSpec    { return ParamSpec{Name: name, Kind: ParamText, MaxLen: TextHardMax} }
func enum(name string, values ...string) ParamSpec {
	return ParamSpec{Name: name, Kind: ParamString, Enum: values}
}
func optional(p ParamSpec) ParamSpec { p.Optional = true; return p }
func percent(name string) ParamSpec  { return ranged(name, 0, 100) }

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
	CapVacuum:  {cmd("start"), cmd("stop"), cmd("pause"), cmd("return_home"), cmd("clean_rooms", text("rooms"))},
	CapAlarm:   {cmd("arm_home"), cmd("arm_away"), cmd("arm_night"), cmd("disarm")},
	CapNumber:  {cmd("set_value", num("value"))},
	CapSelect:  {cmd("select_option", str("option"))},
	CapMediaPlayer: {cmd("turn_on"), cmd("turn_off"), cmd("play"), cmd("pause"), cmd("next"), cmd("previous"),
		cmd("set_volume", percent("value")),
		cmd("mute", boolean("muted")),
		cmd("select_source", str("source")),
		cmd("shuffle", boolean("shuffle")),
		cmd("repeat", enum("mode", "off", "all", "one")),
		cmd("play_media", str("id"), optional(str("kind"))),
		cmd("send_key", str("key"))},
	CapButton: {cmd("press")},
	CapText:   {cmd("set_value", text("value"))},
	// sensor, binary_sensor, camera, event, generic: no commands
}

// optionalCommands are offered only when the capability's attributes say
// the device supports them: a lock's "open" (pull the latch, the door
// springs open) needs "unlatch": true; "unlock" then only unbolts. A media
// player's mute, select_source, shuffle, repeat, play_media and send_key
// must be listed in its attribute "supported_commands" (the basic
// commands are always offered). A vacuum's clean_rooms is offered only when
// it reports rooms (attribute "rooms": a list of {id, name}).
var optionalCommands = map[CapType]map[string]func(attrs map[string]any) bool{
	CapLock:   {"open": func(a map[string]any) bool { return a["unlatch"] == true }},
	CapVacuum: {"clean_rooms": hasRooms},
	CapMediaPlayer: {
		"mute":          supportsListed("mute"),
		"select_source": supportsListed("select_source"),
		"shuffle":       supportsListed("shuffle"),
		"repeat":        supportsListed("repeat"),
		"play_media":    supportsListed("play_media"),
		"send_key":      supportsListed("send_key"),
	},
}

// RoomIDPattern is what the id of one of a vacuum's rooms may look like;
// clean_rooms takes the chosen ids joined by commas.
const RoomIDPattern = `[A-Za-z0-9_.:-]{1,64}`

var roomIDRE = regexp.MustCompile(`^` + RoomIDPattern + `$`)

// hasRooms reports whether a vacuum's attributes list at least one room
// (an object with a usable "id" and a non-empty "name").
func hasRooms(a map[string]any) bool {
	arr, _ := a["rooms"].([]any)
	for _, e := range arr {
		m, ok := e.(map[string]any)
		if !ok {
			continue
		}
		id := ""
		switch v := m["id"].(type) {
		case string:
			id = v
		case float64:
			id = strconv.FormatFloat(v, 'f', -1, 64)
		}
		if name, _ := m["name"].(string); roomIDRE.MatchString(id) && strings.TrimSpace(name) != "" {
			return true
		}
	}
	return false
}

func supportsListed(name string) func(map[string]any) bool {
	return func(a map[string]any) bool {
		for _, v := range stringList(a["supported_commands"]) {
			if v == name {
				return true
			}
		}
		return false
	}
}

// stringList reads a JSON array of strings; other values give nil.
func stringList(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, e := range arr {
		if s, ok := e.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

// TextBounds reads a text capability's attributes min_length, max_length
// and pattern. Out-of-range lengths fall back to the defaults (0 and
// TextDefaultMax; the maximum never exceeds TextHardMax). ok is false if
// the pattern is invalid or too large: the capability then accepts nothing.
func TextBounds(attrs map[string]any) (minLen, maxLen int, pattern string, ok bool) {
	minLen, maxLen = 0, TextDefaultMax
	if n, isNum := toNumber(attrs["min_length"]); isNum && n >= 0 && n <= TextHardMax {
		minLen = int(n)
	}
	if n, isNum := toNumber(attrs["max_length"]); isNum && n >= 1 {
		maxLen = int(math.Min(n, TextHardMax))
	}
	if maxLen < minLen {
		minLen, maxLen = 0, TextDefaultMax
	}
	if p, isStr := attrs["pattern"].(string); isStr && p != "" {
		if !ValidTextPattern(p) {
			return 0, 0, "", false
		}
		pattern = p
	}
	return minLen, maxLen, pattern, true
}

// ValidTextPattern reports whether p is a usable text pattern: a Go regexp
// of at most TextMaxPatternLen bytes with at most TextMaxPatternGroups
// groups.
func ValidTextPattern(p string) bool {
	if len(p) > TextMaxPatternLen {
		return false
	}
	re, err := regexp.Compile(p)
	return err == nil && re.NumSubexp() <= TextMaxPatternGroups
}

// AdminOnly reports whether the plugin marked a capability (attribute
// "admin_only": true) as one only administrators may command: device
// settings such as a child lock or a valve calibration. Everyone with the
// right to view it still sees its state; Execute refuses the others and
// the API offers them no commands.
func AdminOnly(attrs json.RawMessage) bool {
	if !strings.Contains(string(attrs), `"admin_only"`) {
		return false
	}
	var a struct {
		AdminOnly bool `json:"admin_only"`
	}
	return json.Unmarshal(attrs, &a) == nil && a.AdminOnly
}

// CommandsFor returns the commands one capability accepts: those of its
// type, without optional ones its attributes (a JSON object) do not enable,
// and with parameters bounded by the attributes (text length and pattern,
// the keys of a media player).
func CommandsFor(t CapType, attrs json.RawMessage) []CommandSpec {
	all := Commands(t)
	opt := optionalCommands[t]
	if len(opt) == 0 && t != CapText {
		return all
	}
	var a map[string]any
	_ = json.Unmarshal(attrs, &a)
	out := all[:0]
	for _, c := range all {
		if allowed, ok := opt[c.Name]; ok && !allowed(a) {
			continue
		}
		switch {
		case t == CapText && c.Name == "set_value":
			minLen, maxLen, pattern, ok := TextBounds(a)
			if !ok {
				continue
			}
			c.Params[0].MinLen, c.Params[0].MaxLen, c.Params[0].Pattern = minLen, maxLen, pattern
		case t == CapVacuum && c.Name == "clean_rooms":
			// One or more room ids, joined by commas.
			c.Params[0].Pattern = RoomIDPattern + `(?:,` + RoomIDPattern + `)*`
		case t == CapMediaPlayer && c.Name == "send_key":
			// Only the keys the device declares; without a list any key name.
			c.Params[0].Enum = stringList(a["keys"])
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
	"presence":     {CapBinarySensor}, // a person: on = at home / online
	"temperature":  {CapSensor},
	"humidity":     {CapSensor},
	"battery":      {CapSensor},
	"air_quality":  {CapSensor},
	"timestamp":    {CapSensor}, // a point in time (RFC 3339), shown in the viewer's zone and language
	"heating":      {CapClimate, CapSwitch},

	// Kinds of cover (the automatic choice stays "cover"). The wording and
	// the symbol differ, the commands do not. "window_cover" is a motorized
	// window and has its own key because "window" is the contact of a
	// binary_sensor, which the opening lists and the Sicherheit dashboard
	// evaluate by display type alone.
	"shade":        {CapCover}, // Rollladen
	"blind":        {CapCover}, // Jalousie
	"curtain":      {CapCover},
	"awning":       {CapCover}, // Markise: extends and retracts
	"garage":       {CapCover},
	"gate":         {CapCover},
	"window_cover": {CapCover},
	"desk":         {CapCover}, // height-adjustable desk: up, down, height

	"switch":        {CapSwitch},
	"lock":          {CapLock},
	"cover":         {CapCover},
	"climate":       {CapClimate},
	"fan":           {CapFan},
	"vacuum":        {CapVacuum},
	"alarm":         {CapAlarm},
	"sensor":        {CapSensor},
	"binary_sensor": {CapBinarySensor},
	"text":          {CapText},
	"announce":      {CapText}, // text that is spoken or shown, not stored (a speaker's announcement)
	"time":          {CapText}, // a time of day "HH:MM", picked with a time picker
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
	"desk":    "desk", // a height-adjustable desk reports as a cover: shown as a desk, not as a roller shutter
}

// coverHintAlias maps the device classes of Home Assistant and ESPHome that
// differ from our display types, for a cover's display_hint.
var coverHintAlias = map[string]DisplayType{
	"shutter": "shade",
	"window":  "window_cover",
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
		if json.Unmarshal(c.Attributes, &a) == nil {
			hint := DisplayType(a.Hint)
			if alias, ok := coverHintAlias[a.Hint]; ok && c.Type == CapCover {
				hint = alias
			}
			if DisplayCompatible(hint, c.Type) {
				return hint
			}
		}
	}
	return DisplayType(c.Type)
}

// IsAnnounce reports whether c is a text capability in announce mode:
// attributes.mode "announce" or the display type "announce". The text is
// spoken or shown, not stored, so a command on it sets no desired state
// and is not confirmed by a reported value.
func IsAnnounce(c Capability) bool {
	if c.Type != CapText {
		return false
	}
	if EffectiveDisplayType(c, "") == "announce" {
		return true
	}
	var a struct {
		Mode string `json:"mode"`
	}
	return len(c.Attributes) > 0 && json.Unmarshal(c.Attributes, &a) == nil && a.Mode == "announce"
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
