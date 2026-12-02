package devices

import (
	"encoding/json"
	"strings"
)

// EnergyKind says what a measuring capability tells about electricity.
type EnergyKind string

// Energy kinds. The core has no display type for them: a sensor is power or
// energy by its unit (attributes.unit, else the unit its state reports), the
// way every plugin already states it.
const (
	EnergyNone  EnergyKind = ""
	EnergyPower EnergyKind = "power"  // momentary power
	EnergyMeter EnergyKind = "energy" // counter of consumed energy
)

// energyUnits maps a unit (lower case) to its kind and the factor that
// converts its values to the base unit: W for power, kWh for energy.
var energyUnits = map[string]struct {
	kind   EnergyKind
	factor float64
}{
	"w":   {EnergyPower, 1},
	"kw":  {EnergyPower, 1000},
	"wh":  {EnergyMeter, 0.001},
	"kwh": {EnergyMeter, 1},
	"mwh": {EnergyMeter, 1000},
}

// EnergyOf classifies a capability: a sensor whose unit is W/kW is power,
// one with Wh/kWh/MWh is an energy counter. factor converts its values to W
// respectively kWh. Anything else (other types, other units, no unit) is
// EnergyNone.
func EnergyOf(c CapabilityView) (kind EnergyKind, factor float64) {
	if c.Type != CapSensor {
		return EnergyNone, 0
	}
	u, ok := energyUnits[strings.ToLower(strings.TrimSpace(unitOf(c)))]
	if !ok {
		return EnergyNone, 0
	}
	return u.kind, u.factor
}

// unitOf is the unit of a sensor: from its attributes, else from its state.
func unitOf(c CapabilityView) string {
	var a struct {
		Unit string `json:"unit"`
	}
	if len(c.Attributes) > 0 && json.Unmarshal(c.Attributes, &a) == nil && a.Unit != "" {
		return a.Unit
	}
	var s struct {
		Unit string `json:"unit"`
	}
	if len(c.State.Reported) > 0 && json.Unmarshal(c.State.Reported, &s) == nil {
		return s.Unit
	}
	return ""
}
