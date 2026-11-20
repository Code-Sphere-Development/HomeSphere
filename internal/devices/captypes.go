package devices

import "encoding/json"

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
	CapLock:    {cmd("lock"), cmd("unlock")},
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
	// sensor, binary_sensor, camera, generic: no commands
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

// DisplayType is how a capability is presented (icon, wording). It is open
// ended; CapType values are valid display types too.
type DisplayType string

// categoryDisplay maps a device category to a display type, restricted to the
// capability types it makes sense for.
var categoryDisplay = map[string]struct {
	display DisplayType
	types   []CapType
}{
	"lamp":    {"light", []CapType{CapSwitch}},
	"outlet":  {"outlet", []CapType{CapSwitch}},
	"heating": {"heating", []CapType{CapClimate, CapSwitch}},
	"window":  {"window", []CapType{CapBinarySensor}},
	"door":    {"door", []CapType{CapBinarySensor}},
}

// EffectiveDisplayType resolves the presentation of c on a device with the
// given category: the capability's own override, then the category mapping
// (only if compatible with the capability type), then the plugin hint
// (attributes.display_hint), then the capability type.
func EffectiveDisplayType(c Capability, deviceCategory string) DisplayType {
	if c.DisplayOverride != "" {
		return DisplayType(c.DisplayOverride)
	}
	if m, ok := categoryDisplay[deviceCategory]; ok {
		for _, t := range m.types {
			if t == c.Type {
				return m.display
			}
		}
	}
	if len(c.Attributes) > 0 {
		var a struct {
			Hint string `json:"display_hint"`
		}
		if json.Unmarshal(c.Attributes, &a) == nil && a.Hint != "" {
			return DisplayType(a.Hint)
		}
	}
	return DisplayType(c.Type)
}
