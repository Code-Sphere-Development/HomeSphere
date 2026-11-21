package main

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"

	"smarthome/pkg/pluginsdk"
)

// resources is the bridge's data as the CLIP v2 API delivers it:
// resource type -> resource id -> JSON object. Eventstream updates are
// merged into it (mergeResource), so it always holds the full state.
type resources map[string]map[string]map[string]any

// resourceTypes are the types the plugin loads (GET /clip/v2/resource/<type>).
var resourceTypes = []string{"device", "light", "motion", "temperature", "light_level", "button",
	"device_power", "zigbee_connectivity", "room", "scene"}

// Kinds of binding.
const (
	kindLight       = "light"
	kindPlug        = "plug"
	kindMotion      = "motion"
	kindTemperature = "temperature"
	kindLightLevel  = "light_level"
	kindBattery     = "battery"
	kindButton      = "button"
	kindScene       = "scene"
)

// binding says where a capability's state comes from and where its commands
// go.
type binding struct {
	CapID   string
	Type    string
	Kind    string
	ResID   string  // Hue resource id (light, motion, button, device_power …)
	Control int     // button: control_id
	Room    string  // scene select: room id
	HasCT   bool    // light: supports color temperature
	HasXY   bool    // light: supports color
	HasDim  bool    // light: supports brightness
	MirekLo float64 // light: mirek_schema (0: unknown)
	MirekHi float64
}

// --- JSON access -----------------------------------------------------------

func dig(m map[string]any, path ...string) any {
	var cur any = m
	for _, p := range path {
		mm, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = mm[p]
	}
	return cur
}

func digStr(m map[string]any, path ...string) string {
	s, _ := dig(m, path...).(string)
	return s
}

func digNum(m map[string]any, path ...string) (float64, bool) {
	f, ok := dig(m, path...).(float64)
	return f, ok && !math.IsNaN(f) && !math.IsInf(f, 0)
}

func digBool(m map[string]any, path ...string) (bool, bool) {
	b, ok := dig(m, path...).(bool)
	return b, ok
}

// mergeResource merges a partial update into a resource: objects are
// merged recursively (updates often carry only the changed members of
// "color_temperature" or "dimming"), everything else is replaced; null is
// kept as null (unknown).
func mergeResource(dst, upd map[string]any) {
	for k, v := range upd {
		if um, ok := v.(map[string]any); ok {
			if dm, ok := dst[k].(map[string]any); ok {
				mergeResource(dm, um)
				continue
			}
		}
		dst[k] = v
	}
}

// rid returns the rid of a {"rid", "rtype"} reference.
func rid(v any) (id, typ string) {
	m, _ := v.(map[string]any)
	id, _ = m["rid"].(string)
	typ, _ = m["rtype"].(string)
	return
}

// --- names -----------------------------------------------------------------

func lowerLess(a, b string) bool {
	la, lb := strings.ToLower(a), strings.ToLower(b)
	if la != lb {
		return la < lb
	}
	return a < b
}

var nonHex = regexp.MustCompile(`[^0-9a-f]`)

// normalizeIEEE: "00:17:88:01:0B:AA:BB:CC" -> "001788010baabbcc" (the form
// the Zigbee plugin uses, so the core recognizes the same device).
func normalizeIEEE(mac string) string {
	return nonHex.ReplaceAllString(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(mac)), "0x"), "")
}

func roomDeviceID(roomID string) string { return "room:" + roomID }

// --- device mapping ----------------------------------------------------------

// services lists a device's service references of one type, in the device's
// order.
func (r resources) services(dev map[string]any, typ string) []string {
	var ids []string
	list, _ := dev["services"].([]any)
	for _, s := range list {
		if id, t := rid(s); t == typ && id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

// roomOf returns the id and name of the room a device belongs to.
func (r resources) roomOf(devID string) (id, name string) {
	var ids []string
	for k := range r["room"] {
		ids = append(ids, k)
	}
	sort.Strings(ids)
	for _, rid0 := range ids {
		children, _ := r["room"][rid0]["children"].([]any)
		for _, c := range children {
			if cid, _ := rid(c); cid == devID {
				return rid0, digStr(r["room"][rid0], "metadata", "name")
			}
		}
	}
	return "", ""
}

// mapDevice turns a Hue device into a core device and the bindings of its
// capabilities. false: nothing to report (the bridge itself, devices
// without a mappable service).
func mapDevice(r resources, devID string) (pluginsdk.Device, []binding, bool) {
	d := r["device"][devID]
	if d == nil {
		return pluginsdk.Device{}, nil, false
	}
	name := strings.TrimSpace(digStr(d, "metadata", "name"))
	if name == "" {
		name = devID
	}
	model := digStr(d, "product_data", "model_id")
	if model == "" {
		model = digStr(d, "product_data", "product_name")
	}
	dev := pluginsdk.Device{ExternalID: devID, Name: name, Manufacturer: digStr(d, "product_data", "manufacturer_name"), Model: model}
	_, dev.SuggestedArea = r.roomOf(devID)
	for _, zid := range r.services(d, "zigbee_connectivity") {
		if mac := normalizeIEEE(digStr(r["zigbee_connectivity"][zid], "mac_address")); mac != "" {
			dev.Identifiers = append(dev.Identifiers, pluginsdk.Identifier{Kind: "ieee", Value: mac})
		}
	}
	plug := digStr(d, "metadata", "archetype") == "plug" || digStr(d, "product_data", "product_archetype") == "plug"
	var binds []binding
	add := func(c pluginsdk.Capability, b binding) {
		c.ExternalID, b.CapID = devID+"."+c.Key, devID+"."+c.Key
		b.Type = c.Type
		dev.Capabilities = append(dev.Capabilities, c)
		binds = append(binds, b)
	}
	for _, id := range r.services(d, "light") {
		l := r["light"][id]
		if l == nil {
			continue
		}
		if plug {
			add(pluginsdk.Capability{Key: "switch", Name: "Switch", Type: pluginsdk.TypeSwitch, DisplayHint: "outlet", ConfirmsState: true},
				binding{Kind: kindPlug, ResID: id})
			continue
		}
		add(lightCapability(l), lightBinding(l, id))
	}
	for _, id := range r.services(d, "motion") {
		add(pluginsdk.Capability{Key: "motion", Name: "Motion", Type: pluginsdk.TypeBinarySensor, DisplayHint: "motion"},
			binding{Kind: kindMotion, ResID: id})
	}
	for _, id := range r.services(d, "temperature") {
		add(pluginsdk.Capability{Key: "temperature", Name: "Temperature", Type: pluginsdk.TypeSensor, DisplayHint: "temperature",
			Attributes: map[string]any{"unit": "°C"}}, binding{Kind: kindTemperature, ResID: id})
	}
	for _, id := range r.services(d, "light_level") {
		add(pluginsdk.Capability{Key: "light_level", Name: "Illuminance", Type: pluginsdk.TypeSensor,
			Attributes: map[string]any{"unit": "lx"}}, binding{Kind: kindLightLevel, ResID: id})
	}
	for _, id := range r.services(d, "device_power") {
		add(pluginsdk.Capability{Key: "battery", Name: "Battery", Type: pluginsdk.TypeSensor, DisplayHint: "battery",
			Attributes: map[string]any{"unit": "%"}}, binding{Kind: kindBattery, ResID: id})
	}
	for _, id := range r.services(d, "button") {
		n, ok := digNum(r["button"][id], "metadata", "control_id")
		if !ok {
			continue
		}
		c := int(n)
		add(pluginsdk.Capability{Key: fmt.Sprintf("button.%d", c), Name: fmt.Sprintf("Button %d", c), Type: pluginsdk.TypeEvent,
			Attributes: map[string]any{"events": []string{pluginsdk.EventPress, pluginsdk.EventDoublePress, pluginsdk.EventLongPress, pluginsdk.EventLongRelease}}},
			binding{Kind: kindButton, ResID: id, Control: c})
	}
	if len(binds) == 0 {
		return pluginsdk.Device{}, nil, false
	}
	sort.SliceStable(dev.Capabilities, func(i, j int) bool { return dev.Capabilities[i].ExternalID < dev.Capabilities[j].ExternalID })
	sort.SliceStable(binds, func(i, j int) bool { return binds[i].CapID < binds[j].CapID })
	return dev, binds, true
}

func lightBinding(l map[string]any, id string) binding {
	b := binding{Kind: kindLight, ResID: id}
	b.HasDim = l["dimming"] != nil
	b.HasCT = l["color_temperature"] != nil
	b.HasXY = l["color"] != nil
	lo, okLo := digNum(l, "color_temperature", "mirek_schema", "mirek_minimum")
	hi, okHi := digNum(l, "color_temperature", "mirek_schema", "mirek_maximum")
	if okLo && okHi && lo > 0 && hi > lo {
		b.MirekLo, b.MirekHi = lo, hi
	}
	return b
}

func lightCapability(l map[string]any) pluginsdk.Capability {
	b := lightBinding(l, "")
	attrs := map[string]any{}
	var modes []string
	if b.HasCT {
		modes = append(modes, "color_temp")
		if b.MirekLo > 0 {
			attrs["min_kelvin"] = math.Round(1e6 / b.MirekHi)
			attrs["max_kelvin"] = math.Round(1e6 / b.MirekLo)
		}
	}
	if b.HasXY {
		modes = append(modes, "xy")
	}
	if len(modes) > 0 {
		attrs["color_modes"] = modes
	}
	c := pluginsdk.Capability{Key: "light", Name: "Light", Type: pluginsdk.TypeLight, ConfirmsState: true}
	if len(attrs) > 0 {
		c.Attributes = attrs
	}
	return c
}

// sceneNames returns the names of a room's scenes (rooms only, not zones),
// sorted by name, without duplicates, and name -> scene id (the lowest id
// of equally named scenes).
func (r resources) sceneNames(roomID string) ([]string, map[string]string) {
	var ids []string
	for id := range r["scene"] {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	byName := map[string]string{}
	var names []string
	for _, id := range ids {
		s := r["scene"][id]
		if gid, typ := rid(s["group"]); gid != roomID || typ != "room" {
			continue
		}
		n := strings.TrimSpace(digStr(s, "metadata", "name"))
		if n == "" {
			continue
		}
		if _, dup := byName[n]; !dup {
			byName[n] = id
			names = append(names, n)
		}
	}
	sort.Slice(names, func(i, j int) bool { return lowerLess(names[i], names[j]) })
	return names, byName
}

// mapRoom is the pseudo device of a room: one select with the room's
// scenes. false: no such room or no scenes.
func mapRoom(r resources, roomID string) (pluginsdk.Device, []binding, bool) {
	room := r["room"][roomID]
	if room == nil {
		return pluginsdk.Device{}, nil, false
	}
	names, _ := r.sceneNames(roomID)
	if len(names) == 0 {
		return pluginsdk.Device{}, nil, false
	}
	name := strings.TrimSpace(digStr(room, "metadata", "name"))
	if name == "" {
		name = roomID
	}
	id := roomDeviceID(roomID)
	capID := id + ".scene"
	dev := pluginsdk.Device{ExternalID: id, Name: name, Manufacturer: "Signify", Model: "Hue room", SuggestedArea: name,
		Capabilities: []pluginsdk.Capability{{ExternalID: capID, Key: "scene", Name: "Scene", Type: pluginsdk.TypeSelect,
			ConfirmsState: true, Attributes: map[string]any{"options": names}}}}
	return dev, []binding{{CapID: capID, Type: pluginsdk.TypeSelect, Kind: kindScene, Room: roomID}}, true
}

// --- state mapping -------------------------------------------------------------

// lux converts Hue's light level (10000 * log10(lux) + 1) to lux.
func lux(level float64) float64 {
	return math.Round(math.Pow(10, (level-1)/10000)*10) / 10
}

// firstNum returns the first known number of the paths; valid names the
// "…_valid" flag next to the first path (false means unknown).
func firstNum(m map[string]any, valid []string, paths ...[]string) (float64, bool) {
	if len(valid) > 0 {
		if v, ok := digBool(m, valid...); ok && !v {
			return 0, false
		}
	}
	for _, p := range paths {
		if f, ok := digNum(m, p...); ok {
			return f, true
		}
	}
	return 0, false
}

// state translates the resources into the capability's state keys
// (pluginsdk "State keys"). Unknown values are left out, so an unknown state
// is the empty object.
func (b binding) state(r resources, memo *cmdMemo) map[string]any {
	st := map[string]any{}
	switch b.Kind {
	case kindPlug:
		if v, ok := digBool(r["light"][b.ResID], "on", "on"); ok {
			st["on"] = v
		}
	case kindLight:
		b.lightState(r["light"][b.ResID], memo, st)
	case kindMotion:
		m := r["motion"][b.ResID]
		if m == nil {
			break
		}
		if v, ok := digBool(m, "motion", "motion_valid"); ok && !v {
			break
		}
		if v, ok := digBool(m, "motion", "motion"); ok {
			st["on"] = v
		} else if v, ok := digBool(m, "motion", "motion_report", "motion"); ok {
			st["on"] = v
		}
	case kindTemperature:
		if f, ok := firstNum(r["temperature"][b.ResID], []string{"temperature", "temperature_valid"},
			[]string{"temperature", "temperature"}, []string{"temperature", "temperature_report", "temperature"}); ok {
			st["value"] = f
		}
	case kindLightLevel:
		if f, ok := firstNum(r["light_level"][b.ResID], []string{"light", "light_level_valid"},
			[]string{"light", "light_level"}, []string{"light", "light_level_report", "light_level"}); ok {
			st["value"] = lux(f)
		}
	case kindBattery:
		if f, ok := digNum(r["device_power"][b.ResID], "power_state", "battery_level"); ok {
			st["value"] = f
		}
	case kindScene:
		names, byName := r.sceneNames(b.Room)
		for _, n := range names {
			if a := digStr(r["scene"][byName[n]], "status", "active"); a != "" && a != "inactive" {
				st["option"] = n
				break
			}
		}
	}
	return st
}

func (b binding) lightState(l map[string]any, memo *cmdMemo, st map[string]any) {
	if l == nil {
		return
	}
	if v, ok := digBool(l, "on", "on"); ok {
		st["on"] = v
	}
	if f, ok := digNum(l, "dimming", "brightness"); ok {
		v := math.Round(f)
		if memo != nil && memo.brightness != nil {
			if math.Abs(f-*memo.brightness) <= 1 {
				v = *memo.brightness
			} else {
				memo.brightness = nil // changed elsewhere since: the memo is spent
			}
		}
		st["brightness"] = v
	}
	if valid, ok := digBool(l, "color_temperature", "mirek_valid"); !ok || valid {
		if mirek, ok := digNum(l, "color_temperature", "mirek"); ok && mirek > 0 {
			k := math.Round(1e6 / mirek)
			if memo != nil && memo.kelvin != nil {
				if mirek == memo.mirek {
					k = *memo.kelvin
				} else {
					memo.kelvin = nil
				}
			}
			st["color_temp"] = k
		}
	}
	x, okx := digNum(l, "color", "xy", "x")
	y, oky := digNum(l, "color", "xy", "y")
	if okx && oky && y > 0 {
		hex := xyToHex(x, y)
		if memo != nil && memo.hex != "" {
			if math.Abs(x-memo.x) < xyTolerance && math.Abs(y-memo.y) < xyTolerance {
				hex = memo.hex
			} else {
				memo.hex = ""
			}
		}
		st["color"] = hex
	}
}

// buttonEvent returns the last event of a button resource ("" if none).
func buttonEvent(btn map[string]any) string {
	if e := digStr(btn, "button", "button_report", "event"); e != "" {
		return e
	}
	return digStr(btn, "button", "last_event")
}

// mapButtonEvent translates a Hue button event to the unified event name;
// false: not reported (initial_press: the press is reported on release;
// repeat: sent every 0.5 s while held). Unknown events pass through.
func mapButtonEvent(ev string) (string, bool) {
	switch ev {
	case "", "initial_press", "repeat":
		return "", false
	case "short_release":
		return pluginsdk.EventPress, true
	case "double_short_release":
		return pluginsdk.EventDoublePress, true
	case "long_press":
		return pluginsdk.EventLongPress, true
	case "long_release":
		return pluginsdk.EventLongRelease, true
	}
	return ev, true
}

// --- color math (CIE 1931 xy <-> sRGB, as in the Zigbee plugin) ---------------

const xyTolerance = 0.01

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

// xyToHex converts xy (at full intensity: the brightness is a separate
// state key) to "#rrggbb".
func xyToHex(x, y float64) string {
	z := 1 - x - y
	bigX, bigZ := x/y, z/y
	r := bigX*1.656492 - 0.354851 - bigZ*0.255038
	g := -bigX*0.707196 + 1.655397 + bigZ*0.036152
	b := bigX*0.051713 - 0.121364 + bigZ*1.011530
	r, g, b = math.Max(r, 0), math.Max(g, 0), math.Max(b, 0)
	if m := math.Max(r, math.Max(g, b)); m > 1 {
		r, g, b = r/m, g/m, b/m
	}
	return rgbHex(gamma(r)*255, gamma(g)*255, gamma(b)*255)
}

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// hexToXY is the inverse of xyToHex up to intensity.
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
