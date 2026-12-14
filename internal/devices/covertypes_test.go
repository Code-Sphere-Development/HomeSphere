package devices

import "testing"

var coverKinds = []DisplayType{"shade", "blind", "curtain", "awning", "garage", "gate", "window_cover", "desk"}

func TestCoverKindsOnlyForCover(t *testing.T) {
	var types []CapType
	for typ := range commandTable {
		types = append(types, typ)
	}
	types = append(types, CapSensor, CapBinarySensor, CapCamera, CapGeneric)
	for _, d := range coverKinds {
		for _, typ := range types {
			if got, want := DisplayCompatible(d, typ), typ == CapCover; got != want {
				t.Errorf("DisplayCompatible(%s, %s) = %v", d, typ, got)
			}
		}
	}
	// "window" stays the contact of a binary_sensor: a cover is never shown as it.
	if DisplayCompatible("window", CapCover) {
		t.Error("a cover must not be shown as window")
	}
}

func TestEffectiveDisplayTypeCoverPrecedence(t *testing.T) {
	cover := func(override, hint string) Capability {
		c := Capability{Type: CapCover, DisplayOverride: override}
		if hint != "" {
			c.Attributes = raw(`{"display_hint":"` + hint + `"}`)
		}
		return c
	}
	for _, c := range []struct {
		name, override, hint, category string
		want                           DisplayType
	}{
		{"default", "", "", "", "cover"},
		{"hint beats default", "", "garage", "", "garage"},
		{"override beats hint", "desk", "garage", "", "desk"},
		{"incompatible override falls back to hint", "light", "garage", "", "garage"},
		{"unknown hint", "", "teleporter", "", "cover"},
		{"HA class shutter", "", "shutter", "", "shade"},
		{"HA class window", "", "window", "", "window_cover"},
		{"category window does not touch a cover", "", "", "window", "cover"},
	} {
		if got := EffectiveDisplayType(cover(c.override, c.hint), c.category); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}
