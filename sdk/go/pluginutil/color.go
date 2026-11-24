// Package pluginutil holds helpers shared by the Go plugins: colour
// conversion (CIE 1931 xy, hue/saturation, sRGB) and event sequence numbers.
package pluginutil

import (
	"fmt"
	"math"
	"regexp"
)

// HexColor matches "#rrggbb".
var HexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func clamp01(v float64) float64 { return math.Min(math.Max(v, 0), 1) }

// RGBHex formats 0..255 channel values as "#rrggbb" (clamped).
func RGBHex(r, g, b float64) string {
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

// XYToHex converts CIE 1931 x/y (at full brightness) to sRGB.
func XYToHex(x, y float64) string {
	z := 1 - x - y
	bigX, bigZ := x/y, z/y // Y = 1
	r := bigX*1.656492 - 0.354851 - bigZ*0.255038
	g := -bigX*0.707196 + 1.655397 + bigZ*0.036152
	b := bigX*0.051713 - 0.121364 + bigZ*1.011530
	r, g, b = math.Max(r, 0), math.Max(g, 0), math.Max(b, 0)
	if m := math.Max(r, math.Max(g, b)); m > 1 {
		r, g, b = r/m, g/m, b/m
	}
	return RGBHex(gamma(r)*255, gamma(g)*255, gamma(b)*255)
}

// HexToXY is the inverse of XYToHex up to brightness.
func HexToXY(hex string) (x, y float64, ok bool) {
	if !HexColor.MatchString(hex) {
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

// HSToHex converts hue (0-360) and saturation (0-100) at full value.
func HSToHex(h, s float64) string {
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
	return RGBHex((r+m)*255, (g+m)*255, (b+m)*255)
}
