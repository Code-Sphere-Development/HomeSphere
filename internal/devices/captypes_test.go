package devices

import "testing"

func TestCommandsTableMatchesSpec(t *testing.T) {
	has := func(typ CapType, name string) bool {
		for _, c := range Commands(typ) {
			if c.Name == name {
				return true
			}
		}
		return false
	}
	for _, name := range []string{"turn_on", "turn_off", "toggle", "set_brightness", "set_color_temp", "set_color"} {
		if !has(CapLight, name) {
			t.Errorf("light lacks %s", name)
		}
	}
	if has(CapSwitch, "set_brightness") || !has(CapSwitch, "toggle") {
		t.Error("switch commands wrong")
	}
	for _, typ := range []CapType{CapSensor, CapBinarySensor, CapGeneric, CapCamera} {
		if n := len(Commands(typ)); n != 0 {
			t.Errorf("%s has %d commands", typ, n)
		}
	}
	for typ, want := range map[CapType]int{
		CapLock: 2, CapCover: 4, CapClimate: 2, CapFan: 3, CapVacuum: 4, CapAlarm: 4,
		CapNumber: 1, CapSelect: 1, CapMediaPlayer: 7, CapButton: 1, CapSwitch: 3, CapLight: 6,
	} {
		if got := len(Commands(typ)); got != want {
			t.Errorf("%s: %d commands, want %d", typ, got, want)
		}
	}
	for _, c := range Commands(CapLight) {
		if c.Name == "set_brightness" {
			p := c.Params[0]
			if p.Name != "value" || p.Min == nil || *p.Min != 0 || *p.Max != 100 {
				t.Errorf("set_brightness params %+v", p)
			}
		}
		if c.Name == "set_color_temp" {
			p := c.Params[0]
			if p.Name != "kelvin" || *p.Min != 1500 || *p.Max != 9000 {
				t.Errorf("set_color_temp params %+v", p)
			}
		}
		if c.Name == "set_color" && c.Params[0].Name != "rgb" {
			t.Error("set_color param")
		}
	}
	if Commands("nonsense") != nil {
		t.Error("unknown type must have no commands")
	}
	// mutating the result must not corrupt the table
	Commands(CapLock)[0].Name = "x"
	if Commands(CapLock)[0].Name != "lock" {
		t.Error("table is shared")
	}
}

func TestDefaultSecurityRelevant(t *testing.T) {
	for _, typ := range []CapType{CapLock, CapAlarm, CapCamera} {
		if !DefaultSecurityRelevant(typ) {
			t.Errorf("%s should be security relevant", typ)
		}
	}
	for _, typ := range []CapType{CapSwitch, CapLight, CapSensor, CapCover} {
		if DefaultSecurityRelevant(typ) {
			t.Errorf("%s should not be", typ)
		}
	}
}

func TestEffectiveDisplayType(t *testing.T) {
	sw := Capability{Type: CapSwitch}
	if got := EffectiveDisplayType(sw, ""); got != "switch" {
		t.Errorf("plain switch: %s", got)
	}
	ov := Capability{Type: CapSwitch, DisplayOverride: "light"}
	if got := EffectiveDisplayType(ov, ""); got != "light" {
		t.Errorf("override: %s", got)
	}
	if got := EffectiveDisplayType(sw, "lamp"); got != "light" {
		t.Errorf("lamp category: %s", got)
	}
	if got := EffectiveDisplayType(sw, "outlet"); got != "outlet" {
		t.Errorf("outlet category: %s", got)
	}
	ov.DisplayOverride = "outlet"
	if got := EffectiveDisplayType(ov, "lamp"); got != "outlet" {
		t.Errorf("override must beat category: %s", got)
	}
	// incompatible category is ignored
	if got := EffectiveDisplayType(Capability{Type: CapLock}, "lamp"); got != "lock" {
		t.Errorf("incompatible category: %s", got)
	}
	if got := EffectiveDisplayType(Capability{Type: CapBinarySensor}, "window"); got != "window" {
		t.Errorf("window: %s", got)
	}
	if got := EffectiveDisplayType(Capability{Type: CapSwitch}, "window"); got != "switch" {
		t.Errorf("window on switch: %s", got)
	}
	// plugin hint after category, before type
	hint := Capability{Type: CapBinarySensor, Attributes: raw(`{"display_hint":"motion"}`)}
	if got := EffectiveDisplayType(hint, ""); got != "motion" {
		t.Errorf("hint: %s", got)
	}
	if got := EffectiveDisplayType(hint, "door"); got != "door" {
		t.Errorf("category before hint: %s", got)
	}
	bad := Capability{Type: CapSensor, Attributes: raw(`not json`)}
	if got := EffectiveDisplayType(bad, ""); got != "sensor" {
		t.Errorf("bad attributes: %s", got)
	}
}
