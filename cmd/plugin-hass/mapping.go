package main

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

// Home Assistant registry and state shapes, as returned by
// config/area_registry/list, config/floor_registry/list (HA 2024.4 and
// later), config/device_registry/list,
// config/entity_registry/list and get_states. Only the fields the bridge
// uses are decoded; null decodes as "".

// Area is an entry of the area registry; FloorID is empty without a floor
// (or before HA knew floors).
type Area struct {
	AreaID  string `json:"area_id"`
	Name    string `json:"name"`
	FloorID string `json:"floor_id"`
}

// Floor is an entry of the floor registry. Level is null if not set in HA.
type Floor struct {
	FloorID string `json:"floor_id"`
	Name    string `json:"name"`
	Level   *int   `json:"level"`
}

// HADevice is an entry of the device registry.
type HADevice struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	NameByUser   string `json:"name_by_user"`
	Manufacturer string `json:"manufacturer"`
	Model        string `json:"model"`
	SerialNumber string `json:"serial_number"`
	AreaID       string `json:"area_id"`
	Connections  []Pair `json:"connections"`
	Identifiers  []Pair `json:"identifiers"`
}

// Pair is one (domain, value) tuple of a device's connections or
// identifiers. Integrations occasionally put non-string values there; they
// are converted to their JSON text instead of failing the whole import.
type Pair [2]string

// UnmarshalJSON implements json.Unmarshaler.
func (p *Pair) UnmarshalJSON(b []byte) error {
	var raw []json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	*p = Pair{}
	for i := 0; i < len(raw) && i < 2; i++ {
		var s string
		if json.Unmarshal(raw[i], &s) != nil {
			s = string(raw[i])
		}
		p[i] = s
	}
	return nil
}

// Entity is an entry of the entity registry. DeviceClass is the user's
// override, OriginalDeviceClass the integration's; HA's list command may
// omit both, then the device_class state attribute applies.
type Entity struct {
	EntityID            string `json:"entity_id"`
	DeviceID            string `json:"device_id"`
	AreaID              string `json:"area_id"`
	Platform            string `json:"platform"`
	Name                string `json:"name"`
	OriginalName        string `json:"original_name"`
	DisabledBy          string `json:"disabled_by"`
	HiddenBy            string `json:"hidden_by"`
	DeviceClass         string `json:"device_class"`
	OriginalDeviceClass string `json:"original_device_class"`
}

// State is an entity state of get_states or a state_changed event.
type State struct {
	EntityID   string         `json:"entity_id"`
	State      string         `json:"state"`
	Attributes map[string]any `json:"attributes"`
}

// standalonePrefix prefixes the external device ID of an entity without a
// device.
const standalonePrefix = "entity:"

// domainCapTypes maps HA domains to capability types; others are generic.
var domainCapTypes = map[string]string{
	"light": pluginsdk.TypeLight, "switch": pluginsdk.TypeSwitch, "lock": pluginsdk.TypeLock,
	"cover": pluginsdk.TypeCover, "climate": pluginsdk.TypeClimate, "fan": pluginsdk.TypeFan,
	"vacuum": pluginsdk.TypeVacuum, "sensor": pluginsdk.TypeSensor, "binary_sensor": pluginsdk.TypeBinarySensor,
	"camera": pluginsdk.TypeCamera, "media_player": pluginsdk.TypeMediaPlayer, "button": pluginsdk.TypeButton,
	"number": pluginsdk.TypeNumber, "select": pluginsdk.TypeSelect,
	"alarm_control_panel": pluginsdk.TypeAlarm,
	"scene":               pluginsdk.TypeButton, "script": pluginsdk.TypeButton,
	"input_boolean": pluginsdk.TypeSwitch, "input_number": pluginsdk.TypeNumber, "input_select": pluginsdk.TypeSelect,
}

func capTypeOf(domain string) string {
	if t, ok := domainCapTypes[domain]; ok {
		return t
	}
	return pluginsdk.TypeGeneric
}

// domainOf returns the domain of an entity ID ("light.x" -> "light").
func domainOf(entityID string) string {
	d, _, _ := strings.Cut(entityID, ".")
	return d
}

type hintKey struct{ domain, class string }

// displayHints maps a domain and HA device class to a display type; each is
// compatible with the domain's capability type (checked by a test).
var displayHints = map[hintKey]string{
	{"switch", "outlet"}:                           "outlet",
	{"binary_sensor", "door"}:                      "door",
	{"binary_sensor", "garage_door"}:               "door",
	{"binary_sensor", "window"}:                    "window",
	{"binary_sensor", "motion"}:                    "motion",
	{"binary_sensor", "occupancy"}:                 "motion",
	{"binary_sensor", "presence"}:                  "motion",
	{"binary_sensor", "moisture"}:                  "water",
	{"sensor", "temperature"}:                      "temperature",
	{"sensor", "humidity"}:                         "humidity",
	{"sensor", "battery"}:                          "battery",
	{"sensor", "aqi"}:                              "air_quality",
	{"sensor", "carbon_dioxide"}:                   "air_quality",
	{"sensor", "pm1"}:                              "air_quality",
	{"sensor", "pm25"}:                             "air_quality",
	{"sensor", "pm10"}:                             "air_quality",
	{"sensor", "volatile_organic_compounds"}:       "air_quality",
	{"sensor", "volatile_organic_compounds_parts"}: "air_quality",
}

func displayHint(domain, class string) string { return displayHints[hintKey{domain, class}] }

// MapRegistry turns HA's registries and states into devices: every HA
// device becomes a device (ExternalID = device id), every enabled entity a
// capability (ExternalID = entity id), entities without a device a device
// of their own (ExternalID = "entity:" + entity id). Disabled entities are
// skipped, hidden ones kept (attribute hidden). Entities that only appear in
// states (no registry entry) are not imported. Devices and capabilities are
// sorted by external ID. The floor of the suggested area goes along as
// SuggestedFloor (HA without floors: none).
func MapRegistry(areas []Area, floors []Floor, devices []HADevice, entities []Entity, states []State) []pluginsdk.Device {
	areaNames := make(map[string]string, len(areas))
	floorByID := make(map[string]Floor, len(floors))
	for _, f := range floors {
		floorByID[f.FloorID] = f
	}
	floorOfArea := make(map[string]Floor, len(areas)) // by area name, the first area of that name
	for _, a := range areas {
		areaNames[a.AreaID] = a.Name
		if f, ok := floorByID[a.FloorID]; ok && strings.TrimSpace(f.Name) != "" {
			if _, dup := floorOfArea[a.Name]; !dup {
				floorOfArea[a.Name] = f
			}
		}
	}
	stateByID := make(map[string]*State, len(states))
	for i := range states {
		stateByID[states[i].EntityID] = &states[i]
	}
	sorted := make([]*Entity, 0, len(entities))
	for i := range entities {
		if entities[i].DisabledBy == "" && entities[i].EntityID != "" {
			sorted = append(sorted, &entities[i])
		}
	}
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].EntityID < sorted[j].EntityID })

	out := make([]pluginsdk.Device, 0, len(devices)+16)
	index := make(map[string]int, len(devices)) // device id -> position in out
	entityArea := make(map[string]string, len(devices))
	for _, d := range devices {
		if d.ID == "" {
			continue
		}
		if _, dup := index[d.ID]; dup {
			continue
		}
		index[d.ID] = len(out)
		out = append(out, pluginsdk.Device{ExternalID: d.ID, Name: deviceName(d), Manufacturer: d.Manufacturer,
			Model: d.Model, SuggestedArea: areaNames[d.AreaID], Identifiers: deviceIdentifiers(d)})
	}
	for _, e := range sorted {
		st := stateByID[e.EntityID]
		c := mapCapability(e, st)
		if i, ok := index[e.DeviceID]; ok && e.DeviceID != "" {
			out[i].Capabilities = append(out[i].Capabilities, c)
			if _, seen := entityArea[e.DeviceID]; !seen && areaNames[e.AreaID] != "" {
				entityArea[e.DeviceID] = areaNames[e.AreaID]
			}
			continue
		}
		var ids []pluginsdk.Identifier
		if c.Name != "" {
			ids = []pluginsdk.Identifier{{Kind: "name", Value: c.Name}}
		}
		out = append(out, pluginsdk.Device{ExternalID: standalonePrefix + e.EntityID, Name: c.Name,
			SuggestedArea: areaNames[e.AreaID], Identifiers: ids, Capabilities: []pluginsdk.Capability{c}})
	}
	// The area of an entity (an explicit override in HA) wins over the
	// device's area; with several, the first entity by ID.
	for id, area := range entityArea {
		out[index[id]].SuggestedArea = area
	}
	for i := range out {
		if f, ok := floorOfArea[out[i].SuggestedArea]; ok && out[i].SuggestedArea != "" {
			out[i].SuggestedFloor = strings.TrimSpace(f.Name)
			if f.Level != nil {
				out[i].SuggestedFloorLevel = *f.Level
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ExternalID < out[j].ExternalID })
	return out
}

func deviceName(d HADevice) string {
	if n := strings.TrimSpace(d.NameByUser); n != "" {
		return n
	}
	if n := strings.TrimSpace(d.Name); n != "" {
		return n
	}
	return d.ID
}

// deviceIdentifiers derives the identifiers of an HA device: connections
// mac -> mac, zigbee -> ieee; identifiers zigbee2mqtt_0x… -> ieee,
// zha -> ieee, matter -> matter (matter serial_… -> serial);
// serial_number -> serial; name_by_user or name -> name. The core
// normalizes the values and drops malformed ones.
func deviceIdentifiers(d HADevice) []pluginsdk.Identifier {
	var ids []pluginsdk.Identifier
	add := func(kind, value string) {
		value = strings.TrimSpace(value)
		if value == "" {
			return
		}
		for _, id := range ids {
			if id.Kind == kind && id.Value == value {
				return
			}
		}
		ids = append(ids, pluginsdk.Identifier{Kind: kind, Value: value})
	}
	for _, c := range d.Connections {
		switch c[0] {
		case "mac":
			add("mac", normalizeHex(c[1]))
		case "zigbee":
			add("ieee", normalizeHex(c[1]))
		}
	}
	for _, p := range d.Identifiers {
		switch {
		case strings.HasPrefix(p[1], "zigbee2mqtt_0x"):
			add("ieee", normalizeHex(strings.TrimPrefix(p[1], "zigbee2mqtt_0x")))
		case p[0] == "zha":
			add("ieee", normalizeHex(p[1]))
		case p[0] == "matter" && strings.HasPrefix(p[1], "serial_"):
			add("serial", strings.TrimPrefix(p[1], "serial_"))
		case p[0] == "matter":
			add("matter", p[1])
		}
	}
	add("serial", d.SerialNumber)
	if n := strings.TrimSpace(d.NameByUser); n != "" {
		add("name", n)
	} else {
		add("name", d.Name)
	}
	return ids
}

// normalizeHex lowercases a MAC or IEEE address and removes separators and
// a 0x prefix.
func normalizeHex(v string) string {
	v = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(v)), "0x")
	return strings.NewReplacer(":", "", "-", "", ".", "").Replace(v)
}

// noConfirm lists domains whose commands have no state to confirm.
var noConfirm = map[string]bool{"button": true, "scene": true, "script": true}

func mapCapability(e *Entity, st *State) pluginsdk.Capability {
	domain := domainOf(e.EntityID)
	typ := capTypeOf(domain)
	var attrs map[string]any
	if st != nil {
		attrs = st.Attributes
	}
	class := e.DeviceClass
	if class == "" {
		class = e.OriginalDeviceClass
	}
	if class == "" {
		class, _ = attrs["device_class"].(string)
	}
	c := pluginsdk.Capability{ExternalID: e.EntityID, Key: e.EntityID, Name: entityName(e, attrs), Type: typ,
		DisplayHint: displayHint(domain, class)}
	_, controllable := serviceTable[domain]
	c.ConfirmsState = controllable && !noConfirm[domain]
	if typ == pluginsdk.TypeClimate {
		_, hasAction := attrs["hvac_action"]
		c.ConfirmsState = hasAction
	}
	c.Attributes = capabilityAttributes(typ, attrs)
	if e.HiddenBy != "" {
		if c.Attributes == nil {
			c.Attributes = map[string]any{}
		}
		c.Attributes["hidden"] = true
	}
	return c
}

func entityName(e *Entity, attrs map[string]any) string {
	for _, n := range []string{e.Name, e.OriginalName} {
		if n = strings.TrimSpace(n); n != "" {
			return n
		}
	}
	if n, _ := attrs["friendly_name"].(string); strings.TrimSpace(n) != "" {
		return strings.TrimSpace(n)
	}
	return e.EntityID
}

// staticAttributes lists per capability type the HA state attributes that
// describe the capability (ranges, options, units) rather than its value;
// they become capability attributes under the given names.
var staticAttributes = map[string]map[string]string{
	pluginsdk.TypeSensor: {"unit_of_measurement": "unit"},
	pluginsdk.TypeNumber: {"min": "min", "max": "max", "step": "step", "unit_of_measurement": "unit"},
	pluginsdk.TypeSelect: {"options": "options"},
	pluginsdk.TypeLight: {"min_color_temp_kelvin": "min_kelvin", "max_color_temp_kelvin": "max_kelvin",
		"supported_color_modes": "color_modes"},
	pluginsdk.TypeClimate: {"min_temp": "min_temperature", "max_temp": "max_temperature",
		"target_temp_step": "temperature_step", "hvac_modes": "modes"},
}

func capabilityAttributes(typ string, attrs map[string]any) map[string]any {
	var out map[string]any
	for from, to := range staticAttributes[typ] {
		if v, ok := attrs[from]; ok && v != nil {
			if out == nil {
				out = map[string]any{}
			}
			out[to] = v
		}
	}
	return out
}

// MapState turns an HA state into the availability and reported state of
// the capability (state keys per pluginsdk "State keys"); HA's raw state is
// kept under "state". "unavailable" and "unknown" carry no value; a missing
// state is unknown.
func MapState(domain string, st *State) (pluginsdk.Availability, map[string]any) {
	if st == nil {
		return pluginsdk.Unknown, nil
	}
	switch st.State {
	case "unavailable":
		return pluginsdk.Unavailable, nil
	case "unknown", "":
		return pluginsdk.Unknown, nil
	}
	a := st.Attributes
	r := map[string]any{"state": st.State}
	setNum := func(key string, v any) {
		if f, ok := number(v); ok {
			r[key] = f
		}
	}
	switch capTypeOf(domain) {
	case pluginsdk.TypeSwitch, pluginsdk.TypeBinarySensor:
		r["on"] = st.State == "on"
	case pluginsdk.TypeLight:
		r["on"] = st.State == "on"
		if b, ok := number(a["brightness"]); ok {
			r["brightness"] = math.Round(b * 100 / 255)
		}
		if k, ok := number(a["color_temp_kelvin"]); ok {
			r["color_temp"] = math.Round(k)
		}
		if c, ok := rgbHex(a["rgb_color"]); ok {
			r["color"] = c
		}
	case pluginsdk.TypeLock:
		switch st.State {
		case "locked":
			r["locked"] = true
		case "unlocked", "open":
			r["locked"] = false
		}
	case pluginsdk.TypeCover:
		setNum("position", a["current_position"])
	case pluginsdk.TypeClimate:
		r["mode"] = st.State
		setNum("target_temperature", a["temperature"])
		setNum("current_temperature", a["current_temperature"])
		if v, ok := a["hvac_action"].(string); ok {
			r["hvac_action"] = v
		}
	case pluginsdk.TypeFan:
		r["on"] = st.State == "on"
		setNum("percentage", a["percentage"])
	case pluginsdk.TypeAlarm:
		r["mode"] = st.State
	case pluginsdk.TypeSensor:
		if f, err := strconv.ParseFloat(st.State, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			r["value"] = f
		} else {
			r["value"] = st.State
		}
		if u, ok := a["unit_of_measurement"].(string); ok && u != "" {
			r["unit"] = u
		}
	case pluginsdk.TypeNumber:
		if f, err := strconv.ParseFloat(st.State, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			r["value"] = f
		}
	case pluginsdk.TypeSelect:
		r["option"] = st.State
	case pluginsdk.TypeMediaPlayer:
		r["on"] = st.State != "off" && st.State != "standby"
		r["playing"] = st.State == "playing"
		if v, ok := number(a["volume_level"]); ok {
			r["volume"] = math.Round(v * 100)
		}
	}
	return pluginsdk.Available, r
}

// number returns v as float64 if it is a JSON number.
func number(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

// rgbHex formats HA's rgb_color [r, g, b] as "#rrggbb".
func rgbHex(v any) (string, bool) {
	list, ok := v.([]any)
	if !ok || len(list) != 3 {
		return "", false
	}
	var c [3]int
	for i, x := range list {
		f, ok := number(x)
		if !ok || f < 0 || f > 255 {
			return "", false
		}
		c[i] = int(math.Round(f))
	}
	return fmt.Sprintf("#%02x%02x%02x", c[0], c[1], c[2]), true
}
