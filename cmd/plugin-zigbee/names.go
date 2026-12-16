package main

import (
	"regexp"
	"strings"
)

// Display names of capabilities. They are reported at registration in the
// system language (Welcome locale) and follow the plugin until the user
// renames a capability, so they have to read well from the start. Device
// names are the user's friendly names and are never translated.

// nameEntry is one name in both languages.
type nameEntry struct{ de, en string }

func (n nameEntry) in(loc string) string {
	if loc == "en" {
		return n.en
	}
	return n.de // the system default
}

// exposeNames maps Zigbee2MQTT expose names (and property names) to display
// names. Keys without an entry fall back to the expose label, then to the
// humanized key.
var exposeNames = map[string]nameEntry{
	// types of the specific exposes
	"switch": {"Schalter", "Switch"}, "light": {"Licht", "Light"}, "lock": {"Schloss", "Lock"},
	"cover": {"Rollo", "Cover"}, "climate": {"Thermostat", "Thermostat"}, "fan": {"Ventilator", "Fan"},
	"generic": {"Allgemein", "Generic"}, "action": {"Aktion", "Action"}, "button": {"Taste", "Button"},
	// switching and light
	"state": {"Schalter", "Switch"}, "brightness": {"Helligkeit", "Brightness"},
	"color_temp": {"Farbtemperatur", "Color temperature"}, "color_xy": {"Farbe", "Color"},
	"color_hs": {"Farbe", "Color"}, "color": {"Farbe", "Color"},
	"power_on_behavior": {"Einschaltverhalten", "Power-on behavior"},
	"effect":            {"Effekt", "Effect"}, "transition": {"Übergangszeit", "Transition time"},
	"child_lock": {"Kindersicherung", "Child lock"}, "led_indication": {"LED-Anzeige", "LED indication"},
	"indicator_mode": {"Anzeigemodus", "Indicator mode"}, "backlight_mode": {"Hintergrundbeleuchtung", "Backlight mode"},
	"disable_led": {"LED aus", "LED disabled"}, "do_not_disturb": {"Nicht stören", "Do not disturb"},
	"operation_mode": {"Betriebsmodus", "Operation mode"}, "mode": {"Modus", "Mode"},
	"sensitivity": {"Empfindlichkeit", "Sensitivity"}, "motion_sensitivity": {"Bewegungsempfindlichkeit", "Motion sensitivity"},
	// climate, cover, fan, lock
	"system_mode": {"Betriebsart", "System mode"}, "preset": {"Voreinstellung", "Preset"},
	"running_state": {"Heizzustand", "Running state"}, "local_temperature": {"Raumtemperatur", "Room temperature"},
	"local_temperature_calibration": {"Temperaturkorrektur", "Temperature calibration"},
	"occupied_heating_setpoint":     {"Solltemperatur", "Target temperature"},
	"current_heating_setpoint":      {"Solltemperatur", "Target temperature"},
	"window_detection":              {"Fenstererkennung", "Window detection"}, "window_open": {"Fenster offen", "Window open"},
	"valve_detection": {"Ventilerkennung", "Valve detection"}, "valve_state": {"Ventilzustand", "Valve state"},
	"position": {"Position", "Position"}, "tilt": {"Neigung", "Tilt"}, "motor_state": {"Motorzustand", "Motor state"},
	"lock_state": {"Schlosszustand", "Lock state"}, "auto_relock": {"Automatisch verriegeln", "Auto-relock"},
	"fan_mode": {"Lüfterstufe", "Fan mode"},
	// sensors
	"temperature": {"Temperatur", "Temperature"}, "humidity": {"Luftfeuchtigkeit", "Humidity"},
	"pressure": {"Luftdruck", "Pressure"}, "illuminance": {"Helligkeit", "Illuminance"},
	"illuminance_lux": {"Helligkeit", "Illuminance"}, "co2": {"CO₂", "CO₂"},
	"pm25": {"Feinstaub PM2.5", "PM2.5"}, "pm10": {"Feinstaub PM10", "PM10"},
	"voc": {"Flüchtige organische Verbindungen", "VOC"}, "formaldehyde": {"Formaldehyd", "Formaldehyde"},
	"soil_moisture": {"Bodenfeuchtigkeit", "Soil moisture"}, "water_leak": {"Wasserleck", "Water leak"},
	"smoke": {"Rauch", "Smoke"}, "carbon_monoxide": {"Kohlenmonoxid", "Carbon monoxide"},
	"gas": {"Gas", "Gas"}, "occupancy": {"Bewegung", "Occupancy"}, "presence": {"Anwesenheit", "Presence"},
	"contact": {"Kontakt", "Contact"}, "vibration": {"Erschütterung", "Vibration"},
	"tamper": {"Manipulation", "Tamper"}, "motion": {"Bewegung", "Motion"},
	"battery": {"Batterie", "Battery"}, "battery_low": {"Batterie schwach", "Battery low"},
	"battery_state": {"Batteriezustand", "Battery state"},
	"voltage":       {"Spannung", "Voltage"}, "battery_voltage": {"Batteriespannung", "Battery voltage"},
	// power
	"power": {"Leistung", "Power"}, "energy": {"Energie", "Energy"}, "current": {"Stromstärke", "Current"},
	"produced_energy": {"Erzeugte Energie", "Produced energy"}, "power_factor": {"Leistungsfaktor", "Power factor"},
	"ac_frequency": {"Netzfrequenz", "AC frequency"}, "overload_protection": {"Überlastschutz", "Overload protection"},
	"energy_today": {"Energie heute", "Energy today"}, "energy_yesterday": {"Energie gestern", "Energy yesterday"},
	// diagnostics
	"linkquality": {"Verbindungsqualität", "Link quality"}, "update_state": {"Update-Status", "Update state"},
	"update": {"Firmware-Update", "Firmware update"}, "device_temperature": {"Gerätetemperatur", "Device temperature"},
	"last_seen": {"Zuletzt gesehen", "Last seen"}, "availability": {"Verfügbarkeit", "Availability"},
	"identify": {"Identifizieren", "Identify"}, "test": {"Test", "Test"}, "trigger_count": {"Auslösungen", "Trigger count"},
	"battery_alarm": {"Batteriealarm", "Battery alarm"}, "alarm": {"Alarm", "Alarm"},
	"sound_volume": {"Lautstärke", "Sound volume"}, "volume": {"Lautstärke", "Volume"},
	"calibrate": {"Kalibrieren", "Calibrate"}, "calibrated": {"Kalibriert", "Calibrated"},
	"sensor": {"Temperaturfühler", "Temperature sensor"}, "external_temperature_input": {"Externe Temperatur", "External temperature"},
	"valve_alarm": {"Ventilalarm", "Valve alarm"}, "away_preset_temperature": {"Abwesenheits-Temperatur", "Away temperature"},
	"schedule": {"Zeitplan", "Schedule"}, "power_outage_count": {"Stromausfälle", "Power outages"}, "setup": {"Einrichtung", "Setup"},
	"melody": {"Melodie", "Melody"}, "duration": {"Dauer", "Duration"},
}

// suffixNames name the endpoint or button suffixes of numbered or sided
// variants (state_left, l2, action_up).
var suffixNames = map[string]nameEntry{
	"left": {"links", "left"}, "right": {"rechts", "right"}, "center": {"Mitte", "center"},
	"top": {"oben", "top"}, "bottom": {"unten", "bottom"}, "up": {"hoch", "up"}, "down": {"runter", "down"},
	"front": {"vorne", "front"}, "rear": {"hinten", "rear"}, "on": {"An", "on"}, "off": {"Aus", "off"},
	"dim_up": {"heller", "brighter"}, "dim_down": {"dunkler", "dimmer"},
	"brightness_up": {"heller", "brighter"}, "brightness_down": {"dunkler", "dimmer"},
}

var channelRe = regexp.MustCompile(`^(?:l|ep|button_|btn)?(\d+)$`)

func isSuffix(s string) bool {
	_, ok := suffixNames[s]
	return ok || channelRe.MatchString(s)
}

// suffixName names an endpoint or button suffix ("l1" -> "1", "left" ->
// "links"); unknown suffixes stay as the device spells them.
func suffixName(loc, s string) string {
	if n, ok := suffixNames[s]; ok {
		return n.in(loc)
	}
	if m := channelRe.FindStringSubmatch(s); m != nil {
		return m[1]
	}
	return strings.ReplaceAll(s, "_", " ")
}

// humanize turns a property key into readable text ("power_on_behavior" ->
// "Power on behavior"); the fallback for unknown properties.
func humanize(key string) string {
	s := strings.TrimSpace(strings.ReplaceAll(key, "_", " "))
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// exposeName returns the display name of a capability for the expose
// name/property key, an optional endpoint and a fallback label. A key
// that is a known name plus a suffix ("state_left") becomes "<name> <suffix>"
// ("Schalter links"); endpoint takes precedence over a suffix of the key.
// fallback is used for unknown keys (the expose label); without it the key
// is humanized.
func exposeName(loc, key, endpoint, fallback string) string {
	suffix := endpoint
	base, ok := exposeNames[key]
	if !ok {
		// Known name plus suffix: the longest known prefix wins.
		for i := len(key) - 1; i > 0; i-- {
			if key[i] != '_' {
				continue
			}
			if b, found := exposeNames[key[:i]]; found && isSuffix(key[i+1:]) {
				base, ok = b, true
				if suffix == "" {
					suffix = key[i+1:]
				}
				break
			}
		}
	}
	var name string
	switch {
	case ok:
		name = base.in(loc)
	case fallback != "":
		name = fallback
	default:
		name = humanize(key)
	}
	if suffix != "" {
		name += " " + suffixName(loc, suffix)
	}
	return name
}
