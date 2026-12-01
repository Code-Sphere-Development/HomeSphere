package main

import "strings"

// valueNames are display texts of common enum values, keyed by the
// lowercase raw value.
var valueNames = map[string]nameEntry{
	"off": {"Aus", "Off"}, "on": {"An", "On"}, "toggle": {"Umschalten", "Toggle"}, "previous": {"Wie zuvor", "Previous"},
	"auto": {"Automatisch", "Auto"}, "manual": {"Manuell", "Manual"}, "heat": {"Heizen", "Heat"}, "cool": {"Kühlen", "Cool"},
	"dry": {"Entfeuchten", "Dry"}, "fan_only": {"Nur Lüfter", "Fan only"}, "emergency_heating": {"Notheizung", "Emergency heating"},
	"schedule": {"Zeitplan", "Schedule"}, "boost": {"Boost", "Boost"}, "comfort": {"Komfort", "Comfort"}, "eco": {"Eco", "Eco"},
	"away": {"Abwesend", "Away"}, "holiday": {"Urlaub", "Holiday"}, "sleep": {"Schlafen", "Sleep"},
	"idle": {"Inaktiv", "Idle"}, "heating": {"Heizt", "Heating"}, "cooling": {"Kühlt", "Cooling"}, "fan": {"Lüfter", "Fan"},
	"available": {"Verfügbar", "Available"}, "updating": {"Wird aktualisiert", "Updating"}, "scheduled": {"Geplant", "Scheduled"},
	"low": {"Niedrig", "Low"}, "medium": {"Mittel", "Medium"}, "high": {"Hoch", "High"},
	"lock": {"Verriegelt", "Locked"}, "unlock": {"Entriegelt", "Unlocked"}, "open": {"Offen", "Open"}, "close": {"Geschlossen", "Closed"},
	"stop": {"Stopp", "Stop"},
}

// valueLabels returns raw value -> text in the system language for the
// known values (the "value_labels" and "mode_labels" attributes). The state
// keeps the raw value. Unknown values are left out; the UI shows them as
// they are. nil if nothing is known.
func valueLabels(loc string, values []string) map[string]string {
	var out map[string]string
	for _, v := range values {
		if n, ok := valueNames[strings.ToLower(v)]; ok {
			if out == nil {
				out = map[string]string{}
			}
			out[v] = n.in(loc)
		}
	}
	return out
}
