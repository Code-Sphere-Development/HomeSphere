package lovelace

import (
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"
)

func list(v any) []any {
	l, _ := v.([]any)
	return l
}

func str(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return s
}

func mp(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func num(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		if !math.IsNaN(x) && !math.IsInf(x, 0) {
			return x, true
		}
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(x), 64); err == nil {
			return f, true
		}
	}
	return 0, false
}

func flag(m map[string]any, k string, def bool) bool {
	if b, ok := m[k].(bool); ok {
		return b
	}
	return def
}

var entityRe = regexp.MustCompile(`^[a-z0-9_]+\.[a-z0-9_]+$`)

func domain(id string) string {
	d, _, _ := strings.Cut(id, ".")
	return d
}

func raw(m map[string]any) json.RawMessage {
	if len(m) == 0 {
		return nil
	}
	b, err := json.Marshal(m)
	if err != nil {
		return nil
	}
	return b
}

// iconOf returns a usable icon name of a card or entity row.
func iconOf(m map[string]any) string {
	ic := str(m, "icon")
	if ic == "" || strings.Contains(ic, "{") || len([]rune(ic)) > 64 {
		return ""
	}
	return ic
}

// hexColorName returns the nearest of the color names a HomeSphere list
// knows for a "#rrggbb" color ("" if the text is no such color).
func hexColorName(s string) string {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(s) != 6 {
		return ""
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return ""
	}
	r, g, b := float64(v>>16&255)/255, float64(v>>8&255)/255, float64(v&255)/255
	mx, mn := math.Max(r, math.Max(g, b)), math.Min(r, math.Min(g, b))
	d := mx - mn
	if mx == 0 || d/mx < 0.18 {
		return "slate"
	}
	var h float64
	switch mx {
	case r:
		h = math.Mod((g-b)/d, 6)
	case g:
		h = (b-r)/d + 2
	default:
		h = (r-g)/d + 4
	}
	h *= 60
	if h < 0 {
		h += 360
	}
	switch {
	case h < 20:
		return "red"
	case h < 40:
		return "orange"
	case h < 52:
		return "amber"
	case h < 65:
		return "yellow"
	case h < 160:
		return "green"
	case h < 182:
		return "teal"
	case h < 200:
		return "cyan"
	case h < 235:
		return "blue"
	case h < 255:
		return "indigo"
	case h < 295:
		return "violet"
	case h < 345:
		return "pink"
	}
	return "red"
}
