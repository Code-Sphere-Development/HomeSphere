package mobile

import (
	"encoding/json"
	"fmt"
	"math"
	"time"

	"smarthome/internal/devices"
)

// Keys of the capabilities of a mobile device (stable: automations, grants
// and dashboards refer to the capabilities by them). The external ID of a
// capability is "<device id>:<key>".
const (
	KeyPresence     = "presence"
	KeyZone         = "zone"
	KeyLocation     = "location"
	KeyBattery      = "battery"
	KeyBatteryState = "battery_state"
	KeyLastReport   = "last_report"
	KeyConnectivity = "connectivity"
)

// Battery states a device may report.
var batteryStates = []string{"charging", "full", "unplugged", "unknown"}

func validBatteryState(s string) bool {
	for _, v := range batteryStates {
		if v == s {
			return true
		}
	}
	return false
}

func extID(deviceID, key string) string { return deviceID + ":" + key }

// texts holds the display names of the core-owned device per language
// ("de" and "en"; anything else falls back to German, the system default).
var texts = map[string]map[string]string{
	"de": {
		KeyPresence: "Anwesenheit", KeyZone: "Zone", KeyLocation: "Standort", KeyBattery: "Akku",
		KeyBatteryState: "Ladezustand", KeyLastReport: "Letzte Meldung", KeyConnectivity: "Erreichbarkeit",
		HomeZoneID: "Zuhause", AwayZoneID: "Unterwegs",
		"charging": "Lädt", "full": "Voll", "unplugged": "Nicht am Strom", "unknown": "Unbekannt",
	},
	"en": {
		KeyPresence: "Presence", KeyZone: "Zone", KeyLocation: "Location", KeyBattery: "Battery",
		KeyBatteryState: "Charging state", KeyLastReport: "Last report", KeyConnectivity: "Connectivity",
		HomeZoneID: "Home", AwayZoneID: "Away",
		"charging": "Charging", "full": "Full", "unplugged": "Unplugged", "unknown": "Unknown",
	},
}

func tr(locale, key string) string {
	if m, ok := texts[locale]; ok {
		return m[key]
	}
	return texts["de"][key]
}

// deviceSpec is the device as it is reported to the registry: the
// capabilities with names and labels in the system language. zones are
// the zones the app knows (their names label the zone capability).
func deviceSpec(d Device, zones []Zone, locale string) devices.PluginDevice {
	// "home" is the value of the primary zone and is labelled with its name
	// (the plain word only while there is none); every other zone is
	// labelled with its own name.
	zoneLabels := map[string]any{HomeZoneID: tr(locale, HomeZoneID), AwayZoneID: tr(locale, AwayZoneID)}
	for _, z := range zones {
		if z.Primary {
			zoneLabels[HomeZoneID] = z.Name
		} else {
			zoneLabels[z.ID] = z.Name
		}
	}
	stateLabels := map[string]any{}
	for _, s := range batteryStates {
		stateLabels[s] = tr(locale, s)
	}
	cap := func(key string, typ devices.CapType, hint string, attrs map[string]any) devices.PluginCapability {
		return devices.PluginCapability{ExternalID: extID(d.ID, key), Key: key, Name: tr(locale, key), Type: typ,
			DisplayHint: hint, Attributes: attrs}
	}
	return devices.PluginDevice{
		ExternalID:   d.ID,
		Name:         d.Name,
		Manufacturer: "Apple",
		Model:        d.Model,
		Capabilities: []devices.PluginCapability{
			cap(KeyPresence, devices.CapBinarySensor, "presence", nil),
			cap(KeyZone, devices.CapSensor, "", map[string]any{"value_labels": zoneLabels}),
			// Where a person is, is not for the history: shown live, never stored.
			cap(KeyLocation, devices.CapSensor, "", map[string]any{"history": false}),
			cap(KeyBattery, devices.CapSensor, "battery", map[string]any{"unit": "%"}),
			cap(KeyBatteryState, devices.CapSensor, "", map[string]any{"value_labels": stateLabels}),
			cap(KeyLastReport, devices.CapSensor, "timestamp", nil),
			cap(KeyConnectivity, devices.CapBinarySensor, "connectivity", nil),
		},
	}
}

// State payloads (JSON the registry stores as the reported value).

func onState(on bool) json.RawMessage { return mustJSON(map[string]any{"on": on}) }

func valueState(v any) json.RawMessage { return mustJSON(map[string]any{"value": v}) }

func locationState(l Location) json.RawMessage {
	var acc any
	if l.AccuracyM != nil {
		acc = *l.AccuracyM
	}
	return mustJSON(map[string]any{
		"latitude": *l.Latitude, "longitude": *l.Longitude, "accuracy_m": acc,
		"timestamp": l.Timestamp.UTC().Format(time.RFC3339),
		// Plain text for lists and widgets that show one value.
		"value": fmt.Sprintf("%.5f, %.5f", *l.Latitude, *l.Longitude),
	})
}

func batteryLevelState(level float64) json.RawMessage { return valueState(math.Round(level)) }

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // only maps of plain values are passed
	}
	return b
}
