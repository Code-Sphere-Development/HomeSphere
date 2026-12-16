package dashboards

import (
	"encoding/json"
	"strings"

	"smarthome/internal/devices"
)

// Card of a robot vacuum: one large card per device, built like the details
// dialog (state and battery, the main keys, the cleaning choices, the rooms).
// The height follows what the robot can do, never what it reports now, so the
// card keeps its height whether the robot is docked, cleaning or in error.
// The numbers are px like the media card's, deliberately on the safe side.
const (
	vacuumPad     = 24 // padding of the card
	vacuumHeader  = 32 // the name above the panel and the gap below it
	vacuumGap     = 4  // least gap between two blocks; the card spreads the rest over the gaps
	vacuumStatus  = 54 // symbol with the state and the battery
	vacuumRun     = 19 // time and area of the cleaning
	vacuumProblem = 22 // the reserved error line
	vacuumKeys    = 56 // main key, stop, dock, find
	vacuumMode    = 70 // label and a segmented choice (or a list)
	vacuumRoomRow = 52 // a row of two room keys with the gap
	vacuumRoomTop = 22 // "Räume"
	vacuumButton  = 44 // "Räume reinigen", "Weitere Funktionen"
	vacuumSlack   = 4
)

// vacuumModeKeys are the keys of the selects the card shows as choices
// (web/src/lib/vacuum.ts MODE_KEYS).
var vacuumModeKeys = []string{"suction", "water_volume", "cleaning_mode", "mop_pad_humidity"}

// vacuumSize is the size of the card of vacuum capability c of device d.
func vacuumSize(d devices.DeviceView, c devices.CapabilityView) Size {
	offered := map[string]bool{}
	for _, cmd := range devices.CommandsFor(c.Type, c.Attributes) {
		offered[cmd.Name] = true
	}
	var attrs map[string]any
	if len(c.Attributes) > 0 {
		_ = json.Unmarshal(c.Attributes, &attrs)
	}

	// What the robot's device has next to the vacuum (the keys of web/src/lib/vacuum.ts detectVacuum).
	has := map[string]bool{}
	modes, used := 0, 0
	for _, o := range d.Capabilities {
		if o.ID == c.ID {
			continue
		}
		switch {
		case o.Type == devices.CapSensor && o.DisplayType == "battery":
			if !has["battery"] {
				has["battery"] = true
				used++
			}
		case o.Type == devices.CapSensor && (o.Key == "battery" && !has["battery"]):
			has["battery"] = true
			used++
		case o.Type == devices.CapBinarySensor && o.Key == "charging",
			o.Type == devices.CapSensor && (o.Key == "error" || o.Key == "cleaning_time" || o.Key == "cleaned_area" || o.Key == "state"),
			o.Type == devices.CapButton && o.Key == "locate":
			has[o.Key] = true
			used++
		case o.Type == devices.CapSelect && isVacuumMode(o.Key):
			modes++
			used++
		case o.Type == devices.CapSensor && strings.HasSuffix(o.Key, "_life"):
			// listed under "further functions", which is a key of the card
		}
	}
	more := len(d.Capabilities)-1-used > 0

	px, blocks := vacuumPad+vacuumHeader+vacuumStatus, 1
	if has["cleaning_time"] || has["cleaned_area"] {
		px, blocks = px+vacuumRun, blocks+1
	}
	if has["error"] {
		px, blocks = px+vacuumProblem, blocks+1
	}
	if offered["start"] || offered["pause"] || offered["stop"] || offered["return_home"] || has["locate"] {
		px, blocks = px+vacuumKeys, blocks+1
	}
	px, blocks = px+modes*vacuumMode, blocks+modes
	if n := roomCount(attrs); n > 0 && offered["clean_rooms"] {
		px, blocks = px+vacuumRoomTop+((n+1)/2)*vacuumRoomRow+vacuumButton, blocks+1
	}
	if more {
		px, blocks = px+vacuumButton, blocks+1
	}
	px += (blocks-1)*vacuumGap + vacuumSlack
	return Size{W: mediaCols, H: min(max((px+gridGapPx+gridRowPx+gridGapPx-1)/(gridRowPx+gridGapPx), 3), maxMediaRows)}
}

func isVacuumMode(key string) bool {
	for _, k := range vacuumModeKeys {
		if k == key {
			return true
		}
	}
	return false
}

// roomCount counts the rooms of a vacuum's attributes (at most 64, like the card).
func roomCount(attrs map[string]any) int {
	arr, _ := attrs["rooms"].([]any)
	n := 0
	for _, e := range arr {
		m, ok := e.(map[string]any)
		if !ok {
			continue
		}
		if name, _ := m["name"].(string); strings.TrimSpace(name) != "" && m["id"] != nil {
			n++
		}
	}
	return min(n, 64)
}
