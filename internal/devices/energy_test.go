package devices

import (
	"encoding/json"
	"testing"
)

func TestEnergyOf(t *testing.T) {
	mk := func(typ CapType, attrs, reported string) CapabilityView {
		c := CapabilityView{Capability: Capability{Type: typ}}
		if attrs != "" {
			c.Attributes = json.RawMessage(attrs)
		}
		if reported != "" {
			c.State.Reported = json.RawMessage(reported)
		}
		return c
	}
	cases := []struct {
		name string
		c    CapabilityView
		kind EnergyKind
		f    float64
	}{
		{"watt", mk(CapSensor, `{"unit":"W"}`, ""), EnergyPower, 1},
		{"kilowatt", mk(CapSensor, `{"unit":"kW"}`, ""), EnergyPower, 1000},
		{"kwh", mk(CapSensor, `{"unit":"kWh"}`, ""), EnergyMeter, 1},
		{"wh", mk(CapSensor, `{"unit":"Wh"}`, ""), EnergyMeter, 0.001},
		{"mwh", mk(CapSensor, `{"unit":"MWh"}`, ""), EnergyMeter, 1000},
		{"unit from state", mk(CapSensor, `{}`, `{"value":3,"unit":"kWh"}`), EnergyMeter, 1},
		{"attribute wins", mk(CapSensor, `{"unit":"W"}`, `{"value":3,"unit":"kWh"}`), EnergyPower, 1},
		{"case and blanks", mk(CapSensor, `{"unit":" KWH "}`, ""), EnergyMeter, 1},
		{"other unit", mk(CapSensor, `{"unit":"°C"}`, ""), EnergyNone, 0},
		{"no unit", mk(CapSensor, "", ""), EnergyNone, 0},
		{"not a sensor", mk(CapNumber, `{"unit":"W"}`, ""), EnergyNone, 0},
	}
	for _, c := range cases {
		if k, f := EnergyOf(c.c); k != c.kind || f != c.f {
			t.Errorf("%s: got %q/%v want %q/%v", c.name, k, f, c.kind, c.f)
		}
	}
}
