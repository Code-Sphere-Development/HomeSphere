package main

import (
	"encoding/json"
	"math"
	"strings"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginutil"
)

// numArg returns the number argument name.
func numArg(args map[string]any, name string) (float64, error) {
	var f float64
	switch n := args[name].(type) {
	case float64:
		f = n
	case int:
		f = float64(n)
	case json.Number:
		var err error
		if f, err = n.Float64(); err != nil {
			return 0, pluginsdk.Errorf("invalid_args", "argument %q must be a number", name)
		}
	default:
		return 0, pluginsdk.Errorf("invalid_args", "argument %q must be a number", name)
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, pluginsdk.Errorf("invalid_args", "argument %q must be a finite number", name)
	}
	return f, nil
}

func inRange(args map[string]any, name string, lo, hi float64) (float64, error) {
	v, err := numArg(args, name)
	if err != nil {
		return 0, err
	}
	if v < lo || v > hi {
		return 0, pluginsdk.Errorf("invalid_args", "argument %q must be between %v and %v", name, lo, hi)
	}
	return v, nil
}

func unsupported(b binding, name string) error {
	return pluginsdk.Errorf("unsupported", "command %s is not supported for %s", name, b.CapID)
}

// commandPayload builds the <base>/<name>/set payload of a command for the
// capability, using the SDK's commands and arguments (devices.Commands).
// Unknown commands fail with "unsupported", bad arguments with
// "invalid_args".
func commandPayload(b binding, name string, args map[string]any) (map[string]any, error) {
	switch b.Type {
	case pluginsdk.TypeSwitch:
		return onOffCommand(b, name)
	case pluginsdk.TypeLight:
		return lightCommand(b, name, args)
	case pluginsdk.TypeLock:
		switch name {
		case "lock":
			return map[string]any{b.Prop: b.On}, nil
		case "unlock":
			return map[string]any{b.Prop: b.Off}, nil
		}
	case pluginsdk.TypeCover:
		return coverCommand(b, name, args)
	case pluginsdk.TypeClimate:
		return climateCommand(b, name, args)
	case pluginsdk.TypeFan:
		return fanCommand(b, name, args)
	case pluginsdk.TypeNumber:
		if name == "set_value" {
			return numberCommand(b, args)
		}
	case pluginsdk.TypeSelect:
		if name == "select_option" {
			opt, _ := args["option"].(string)
			if !contains(b.Modes, opt) {
				return nil, pluginsdk.Errorf("invalid_args", "option must be one of %s", strings.Join(b.Modes, ", "))
			}
			return map[string]any{b.Prop: opt}, nil
		}
	case pluginsdk.TypeButton:
		if name == "press" {
			return map[string]any{b.Prop: b.On}, nil
		}
	}
	return nil, unsupported(b, name)
}

// numberCommand sets a number setting. The value must be finite and within
// the range the expose declares; an expose without any bound is refused
// (a setting of unknown range could be driven to nonsense), and a declared
// step is respected by rounding to the nearest step from the minimum (or 0).
func numberCommand(b binding, args map[string]any) (map[string]any, error) {
	if b.RangeMin == nil && b.RangeMax == nil {
		return nil, pluginsdk.Errorf("unsupported", "%s declares no range: it cannot be set from here", b.CapID)
	}
	lo, hi := math.Inf(-1), math.Inf(1)
	if b.RangeMin != nil {
		lo = *b.RangeMin
	}
	if b.RangeMax != nil {
		hi = *b.RangeMax
	}
	v, err := inRange(args, "value", lo, hi) // finite: numArg refuses NaN and Inf
	if err != nil {
		return nil, err
	}
	if b.RangeStep != nil && *b.RangeStep > 0 {
		base := 0.0
		if b.RangeMin != nil {
			base = *b.RangeMin
		}
		v = base + math.Round((v-base) / *b.RangeStep)**b.RangeStep
		v = math.Round(v*1e6) / 1e6
		if v < lo || v > hi {
			return nil, pluginsdk.Errorf("invalid_args", "argument \"value\" must be between %v and %v", lo, hi)
		}
	}
	return map[string]any{b.Prop: v}, nil
}

func onOffCommand(b binding, name string) (map[string]any, error) {
	switch name {
	case "turn_on":
		return map[string]any{b.Prop: b.On}, nil
	case "turn_off":
		return map[string]any{b.Prop: b.Off}, nil
	case "toggle":
		if b.Toggle == nil {
			return nil, unsupported(b, name) // a setting without a toggle value
		}
		return map[string]any{b.Prop: b.Toggle}, nil
	}
	return nil, unsupported(b, name)
}

func lightCommand(b binding, name string, args map[string]any) (map[string]any, error) {
	switch name {
	case "set_brightness":
		if b.BrightnessProp == "" {
			return nil, unsupported(b, name)
		}
		v, err := inRange(args, "value", 0, 100)
		if err != nil {
			return nil, err
		}
		return map[string]any{b.BrightnessProp: math.Round(v * b.BrightnessMax / 100)}, nil
	case "set_color_temp":
		if b.ColorTempProp == "" {
			return nil, unsupported(b, name)
		}
		k, err := inRange(args, "kelvin", 1000, 20000)
		if err != nil {
			return nil, err
		}
		mired := math.Round(1e6 / k)
		if b.MiredMin > 0 && b.MiredMax > b.MiredMin && (mired < b.MiredMin || mired > b.MiredMax) {
			// Not clamped: a clamped value could not be confirmed against
			// the kelvin the user asked for.
			return nil, pluginsdk.Errorf("invalid_args", "argument \"kelvin\" must be between %v and %v for this light",
				math.Round(1e6/b.MiredMax), math.Round(1e6/b.MiredMin))
		}
		return map[string]any{b.ColorTempProp: mired}, nil
	case "set_color":
		if b.ColorProp == "" {
			return nil, unsupported(b, name)
		}
		hex, _ := args["rgb"].(string)
		if !pluginutil.HexColor.MatchString(hex) {
			return nil, pluginsdk.Errorf("invalid_args", `argument "rgb" must be "#rrggbb"`)
		}
		return map[string]any{b.ColorProp: map[string]any{"hex": strings.ToLower(hex)}}, nil
	}
	return onOffCommand(b, name)
}

func coverCommand(b binding, name string, args map[string]any) (map[string]any, error) {
	word := map[string]string{"open": "OPEN", "close": "CLOSE", "stop": "STOP"}
	switch name {
	case "open", "close", "stop":
		if b.Prop == "" {
			return nil, unsupported(b, name)
		}
		return map[string]any{b.Prop: spell(b.StateValues, word[name])}, nil
	case "set_position":
		if b.PositionProp == "" {
			return nil, unsupported(b, name)
		}
		v, err := inRange(args, "value", 0, 100)
		if err != nil {
			return nil, err
		}
		return map[string]any{b.PositionProp: v}, nil
	}
	return nil, unsupported(b, name)
}

// spell returns the device's spelling of want from its enum values.
func spell(values []string, want string) string {
	for _, v := range values {
		if strings.EqualFold(v, want) {
			return v
		}
	}
	return want
}

func climateCommand(b binding, name string, args map[string]any) (map[string]any, error) {
	switch name {
	case "set_mode":
		mode, _ := args["mode"].(string)
		if b.ModeProp == "" {
			return nil, unsupported(b, name)
		}
		if mode == "" || (len(b.Modes) > 0 && !contains(b.Modes, mode)) {
			return nil, pluginsdk.Errorf("invalid_args", "mode must be one of %s", strings.Join(b.Modes, ", "))
		}
		return map[string]any{b.ModeProp: mode}, nil
	case "set_target_temperature":
		if b.SetpointProp == "" {
			return nil, unsupported(b, name)
		}
		lo, hi := math.Inf(-1), math.Inf(1)
		if b.SetpointMin != nil {
			lo = *b.SetpointMin
		}
		if b.SetpointMax != nil {
			hi = *b.SetpointMax
		}
		v, err := inRange(args, "value", lo, hi)
		if err != nil {
			return nil, err
		}
		return map[string]any{b.SetpointProp: v}, nil
	}
	return nil, unsupported(b, name)
}

// fanSteps are the speeds Zigbee2MQTT fans know and the percentage each
// stands for (see fanPercentage).
var fanSteps = []struct {
	mode    string
	percent float64
}{{"low", 33}, {"medium", 66}, {"high", 100}}

func fanCommand(b binding, name string, args map[string]any) (map[string]any, error) {
	switch name {
	case "turn_on", "turn_off":
		if b.Prop == "" {
			return nil, unsupported(b, name)
		}
		if name == "turn_on" {
			return map[string]any{b.Prop: b.On}, nil
		}
		return map[string]any{b.Prop: b.Off}, nil
	case "set_percentage":
		if b.ModeProp == "" {
			return nil, unsupported(b, name)
		}
		v, err := inRange(args, "value", 0, 100)
		if err != nil {
			return nil, err
		}
		if v == 0 {
			if contains(b.Modes, "off") {
				return map[string]any{b.ModeProp: "off"}, nil
			}
			if b.Prop != "" {
				return map[string]any{b.Prop: b.Off}, nil
			}
			return nil, pluginsdk.Errorf("invalid_args", "the fan cannot be set to 0%%: it has no off mode")
		}
		for _, s := range fanSteps {
			if v <= s.percent && contains(b.Modes, s.mode) {
				return map[string]any{b.ModeProp: s.mode}, nil
			}
		}
		return nil, pluginsdk.Errorf("unsupported", "the fan has no matching speed for %v%%", v)
	}
	return nil, unsupported(b, name)
}
