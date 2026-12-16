package main

import (
	"fmt"
	"math"
	"strings"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginutil"
)

// toFloat returns v as a number if it is a JSON number.
func toFloat(v any) (float64, bool) {
	f, ok := v.(float64)
	return f, ok && !math.IsNaN(f) && !math.IsInf(f, 0)
}

// touches reports whether a payload carries any property the capability
// reads.
func (b binding) touches(payload map[string]any) bool {
	if b.Type == pluginsdk.TypeGeneric {
		return len(payload) > 0
	}
	for _, p := range []string{b.Prop, b.BrightnessProp, b.ColorTempProp, b.ColorProp, b.PositionProp,
		b.ModeProp, b.SetpointProp, b.TempProp, b.RunningProp, b.LockStateProp} {
		if _, ok := payload[p]; p != "" && ok {
			return true
		}
	}
	return false
}

// carriesExtras says whether battery and linkquality are merged into the
// capability's state: every capability except events and the two sensors
// themselves.
func (b binding) carriesExtras() bool {
	return b.Type != pluginsdk.TypeEvent && b.Prop != "battery" && b.Prop != "linkquality"
}

// state translates the device's accumulated payload into the capability's
// state keys (pluginsdk "State keys"); keys the payload lacks are left out.
// The second result is false if nothing could be derived.
func (b binding) state(raw map[string]any) (map[string]any, bool) {
	r := map[string]any{}
	switch b.Type {
	case pluginsdk.TypeSwitch:
		if v, ok := raw[b.Prop]; ok && v != nil {
			r["on"] = sameValue(v, b.On)
		}
	case pluginsdk.TypeBinarySensor:
		if v, ok := raw[b.Prop]; ok && v != nil {
			r["on"] = sameValue(v, b.On)
		}
	case pluginsdk.TypeSensor:
		if f, ok := toFloat(raw[b.Prop]); ok {
			r["value"] = f
		} else if s, ok := raw[b.Prop].(string); ok {
			r["value"] = s // enum and text values (diagnostic capabilities)
		}
	case pluginsdk.TypeNumber:
		if f, ok := toFloat(raw[b.Prop]); ok {
			r["value"] = f
		}
	case pluginsdk.TypeSelect:
		if s, ok := raw[b.Prop].(string); ok {
			r["option"] = s
		}
	case pluginsdk.TypeLight:
		b.lightState(raw, r)
	case pluginsdk.TypeLock:
		if s, ok := raw[b.LockStateProp].(string); ok && b.LockStateProp != "" {
			switch strings.ToLower(s) {
			case "locked":
				r["locked"] = true
			case "unlocked":
				r["locked"] = false
			}
		} else if v, ok := raw[b.Prop]; ok && v != nil {
			r["locked"] = sameValue(v, b.On) || strings.EqualFold(fmt.Sprint(v), "locked")
		}
	case pluginsdk.TypeCover:
		if f, ok := toFloat(raw[b.PositionProp]); ok && b.PositionProp != "" {
			r["position"] = f
		}
	case pluginsdk.TypeClimate:
		if s, ok := raw[b.ModeProp].(string); ok && b.ModeProp != "" {
			r["mode"] = s
		}
		if f, ok := toFloat(raw[b.SetpointProp]); ok && b.SetpointProp != "" {
			r["target_temperature"] = f
		}
		if f, ok := toFloat(raw[b.TempProp]); ok && b.TempProp != "" {
			r["current_temperature"] = f
		}
		if s, ok := raw[b.RunningProp].(string); ok && b.RunningProp != "" {
			r["hvac_action"] = hvacAction(s)
		}
	case pluginsdk.TypeFan:
		mode, hasMode := raw[b.ModeProp].(string)
		if v, ok := raw[b.Prop]; ok && v != nil && b.Prop != "" {
			r["on"] = sameValue(v, b.On)
		} else if hasMode && b.ModeProp != "" {
			r["on"] = !strings.EqualFold(mode, "off")
		}
		if hasMode && b.ModeProp != "" {
			r["percentage"] = fanPercentage(mode)
		}
	case pluginsdk.TypeGeneric:
		for k, v := range raw {
			r[k] = v
		}
	}
	return r, len(r) > 0
}

// fanPercentage is the percentage a fan mode stands for (0 for off and
// unknown modes such as auto).
func fanPercentage(mode string) float64 {
	for _, s := range fanSteps {
		if strings.EqualFold(s.mode, mode) {
			return s.percent
		}
	}
	return 0
}

func (b binding) lightState(raw, r map[string]any) {
	if v, ok := raw[b.Prop]; ok && v != nil {
		r["on"] = sameValue(v, b.On)
	}
	if f, ok := toFloat(raw[b.BrightnessProp]); ok && b.BrightnessProp != "" && b.BrightnessMax > 0 {
		r["brightness"] = math.Round(f * 100 / b.BrightnessMax)
	}
	if f, ok := toFloat(raw[b.ColorTempProp]); ok && b.ColorTempProp != "" && f > 0 {
		r["color_temp"] = math.Round(1e6 / f)
	}
	if c, ok := raw[b.ColorProp].(map[string]any); ok && b.ColorProp != "" {
		if hex, ok := colorHex(c); ok {
			r["color"] = hex
		}
	}
}

// colorHex converts a Zigbee2MQTT color object (hex, x/y, hue/saturation or
// r/g/b) to "#rrggbb".
func colorHex(c map[string]any) (string, bool) {
	if h, ok := c["hex"].(string); ok && pluginutil.HexColor.MatchString(h) {
		return strings.ToLower(h), true
	}
	if x, ok := toFloat(c["x"]); ok {
		if y, ok := toFloat(c["y"]); ok && y > 0 {
			return pluginutil.XYToHex(x, y), true
		}
	}
	if h, ok := toFloat(c["hue"]); ok {
		if s, ok := toFloat(c["saturation"]); ok {
			return pluginutil.HSToHex(h, s), true
		}
	}
	if r, ok := toFloat(c["r"]); ok {
		g, _ := toFloat(c["g"])
		bl, _ := toFloat(c["b"])
		return pluginutil.RGBHex(r, g, bl), true
	}
	return "", false
}

// hvacAction maps Zigbee2MQTT's running_state to the hvac_action words the
// Home Assistant plugin reports (heating, cooling, idle, fan), so the same
// thermostat state reads the same whichever plugin it comes from. Other
// values pass through.
func hvacAction(running string) string {
	switch strings.ToLower(running) {
	case "heat", "heating":
		return "heating"
	case "cool", "cooling":
		return "cooling"
	case "idle", "off":
		return "idle"
	case "fan_only", "fan":
		return "fan"
	}
	return running
}
