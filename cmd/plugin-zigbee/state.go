package main

import (
	"fmt"
	"math"
	"strings"

	"smarthome/pkg/pluginsdk"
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
			r["hvac_action"] = s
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
	if h, ok := c["hex"].(string); ok && hexColor.MatchString(h) {
		return strings.ToLower(h), true
	}
	if x, ok := toFloat(c["x"]); ok {
		if y, ok := toFloat(c["y"]); ok && y > 0 {
			return xyToHex(x, y), true
		}
	}
	if h, ok := toFloat(c["hue"]); ok {
		if s, ok := toFloat(c["saturation"]); ok {
			return hsToHex(h, s), true
		}
	}
	if r, ok := toFloat(c["r"]); ok {
		g, _ := toFloat(c["g"])
		bl, _ := toFloat(c["b"])
		return rgbHex(r, g, bl), true
	}
	return "", false
}

func clamp01(v float64) float64 { return math.Min(math.Max(v, 0), 1) }

func rgbHex(r, g, b float64) string {
	c := func(v float64) int { return int(math.Round(math.Min(math.Max(v, 0), 255))) }
	return fmt.Sprintf("#%02x%02x%02x", c(r), c(g), c(b))
}

func gamma(v float64) float64 {
	if v <= 0.0031308 {
		return 12.92 * v
	}
	return 1.055*math.Pow(v, 1/2.4) - 0.055
}

func ungamma(v float64) float64 {
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

// xyToHex converts CIE 1931 x/y (at full brightness) to sRGB.
func xyToHex(x, y float64) string {
	z := 1 - x - y
	bigX, bigZ := x/y, z/y // Y = 1
	r := bigX*1.656492 - 0.354851 - bigZ*0.255038
	g := -bigX*0.707196 + 1.655397 + bigZ*0.036152
	b := bigX*0.051713 - 0.121364 + bigZ*1.011530
	r, g, b = math.Max(r, 0), math.Max(g, 0), math.Max(b, 0)
	if m := math.Max(r, math.Max(g, b)); m > 1 {
		r, g, b = r/m, g/m, b/m
	}
	return rgbHex(gamma(r)*255, gamma(g)*255, gamma(b)*255)
}

// hexToXY is the inverse of xyToHex up to brightness.
func hexToXY(hex string) (x, y float64, ok bool) {
	if !hexColor.MatchString(hex) {
		return 0, 0, false
	}
	var c [3]float64
	for i := range c {
		var n int
		fmt.Sscanf(hex[1+2*i:3+2*i], "%02x", &n)
		c[i] = ungamma(float64(n) / 255)
	}
	bigX := c[0]*0.664511 + c[1]*0.154324 + c[2]*0.162028
	bigY := c[0]*0.283881 + c[1]*0.668433 + c[2]*0.047685
	bigZ := c[0]*0.000088 + c[1]*0.072310 + c[2]*0.986039
	sum := bigX + bigY + bigZ
	if sum == 0 {
		return 0, 0, false
	}
	return bigX / sum, bigY / sum, true
}

// hsToHex converts hue (0-360) and saturation (0-100) at full value.
func hsToHex(h, s float64) string {
	h = math.Mod(math.Mod(h, 360)+360, 360) / 60
	s = clamp01(s / 100)
	c := s
	x := c * (1 - math.Abs(math.Mod(h, 2)-1))
	m := 1 - c
	var r, g, b float64
	switch int(h) {
	case 0:
		r, g, b = c, x, 0
	case 1:
		r, g, b = x, c, 0
	case 2:
		r, g, b = 0, c, x
	case 3:
		r, g, b = 0, x, c
	case 4:
		r, g, b = x, 0, c
	default:
		r, g, b = c, 0, x
	}
	return rgbHex((r+m)*255, (g+m)*255, (b+m)*255)
}
