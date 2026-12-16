package devices

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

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
		CapLock: 3, CapCover: 4, CapClimate: 2, CapFan: 3, CapVacuum: 5, CapAlarm: 4,
		CapNumber: 1, CapSelect: 1, CapText: 1, CapMediaPlayer: 13, CapButton: 1, CapSwitch: 3, CapLight: 6,
	} {
		if got := len(Commands(typ)); got != want {
			t.Errorf("%s: %d commands, want %d", typ, got, want)
		}
	}
	// "open" is optional: offered only with the attribute unlatch.
	names := func(cs []CommandSpec) (out []string) {
		for _, c := range cs {
			out = append(out, c.Name)
		}
		return out
	}
	if got := names(CommandsFor(CapLock, nil)); len(got) != 2 || got[0] != "lock" || got[1] != "unlock" {
		t.Errorf("lock without unlatch: %v", got)
	}
	if got := names(CommandsFor(CapLock, json.RawMessage(`{"unlatch":true}`))); len(got) != 3 || got[2] != "open" {
		t.Errorf("lock with unlatch: %v", got)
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

func TestDisplayCompat(t *testing.T) {
	// every capability type can be shown as itself
	for typ := range commandTable {
		if !DisplayCompatible(DisplayType(typ), typ) {
			t.Errorf("%s not compatible with itself", typ)
		}
	}
	for _, typ := range []CapType{CapSensor, CapBinarySensor, CapCamera, CapGeneric} {
		if !DisplayCompatible(DisplayType(typ), typ) {
			t.Errorf("%s not compatible with itself", typ)
		}
	}
	// "ein Schloss ist ein Schloss": lock, alarm and camera only as themselves
	for _, typ := range []CapType{CapLock, CapAlarm, CapCamera} {
		for d := range displayCompat {
			if d != DisplayType(typ) && DisplayCompatible(d, typ) {
				t.Errorf("%s may be shown as %s", typ, d)
			}
		}
	}
	for _, c := range []struct {
		d  DisplayType
		t  CapType
		ok bool
	}{
		{"light", CapLight, true}, {"light", CapSwitch, true}, {"outlet", CapSwitch, true}, {"outlet", CapLight, false},
		{"door", CapBinarySensor, true}, {"window", CapBinarySensor, true}, {"motion", CapBinarySensor, true},
		{"water", CapBinarySensor, true}, {"door", CapLock, false}, {"door", CapSwitch, false},
		{"temperature", CapSensor, true}, {"humidity", CapSensor, true}, {"battery", CapSensor, true},
		{"air_quality", CapSensor, true}, {"timestamp", CapSensor, true}, {"timestamp", CapSwitch, false}, {"heating", CapClimate, true}, {"heating", CapSwitch, true},
		{"switch", CapLock, false}, {"switch", CapLight, false}, {"warp", CapSwitch, false},
	} {
		if got := DisplayCompatible(c.d, c.t); got != c.ok {
			t.Errorf("DisplayCompatible(%s, %s) = %v", c.d, c.t, got)
		}
	}
}

func TestEffectiveDisplayTypeIgnoresIncompatible(t *testing.T) {
	lock := Capability{Type: CapLock, DisplayOverride: "door", Attributes: raw(`{"display_hint":"switch"}`)}
	if got := EffectiveDisplayType(lock, "door"); got != "lock" {
		t.Errorf("lock shown as %s", got)
	}
	if got := EffectiveDisplayType(Capability{Type: CapSensor, Attributes: raw(`{"display_hint":"warp_core"}`)}, ""); got != "sensor" {
		t.Errorf("unknown hint used: %s", got)
	}
	if got := EffectiveDisplayType(Capability{Type: CapSensor, Attributes: raw(`{"display_hint":"temperature"}`)}, ""); got != "temperature" {
		t.Errorf("compatible hint ignored: %s", got)
	}
	// an incompatible override falls through to category, hint and type
	if got := EffectiveDisplayType(Capability{Type: CapSwitch, DisplayOverride: "door"}, "outlet"); got != "outlet" {
		t.Errorf("incompatible override: %s", got)
	}
	if got := EffectiveDisplayType(Capability{Type: CapLight}, "lamp"); got != "light" {
		t.Errorf("light on lamp: %s", got)
	}
}

func TestUpdateCapabilityRejectsIncompatibleDisplay(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	d := f.device(t, "Haustür", "", "")
	lock := f.capability(t, d, "lock", CapLock, "l")
	plug := f.capability(t, d, "plug", CapSwitch, "s")
	for _, disp := range []string{"door", "switch", "light", "nonsense"} {
		v := disp
		if err := f.reg.UpdateCapability(ctx, lock, CapabilityPatch{DisplayOverride: &v}); !errors.Is(err, ErrInvalid) {
			t.Errorf("lock as %s: want ErrInvalid, got %v", disp, err)
		}
	}
	for _, disp := range []string{"light", "outlet", "heating", "switch", ""} {
		v := disp
		if err := f.reg.UpdateCapability(ctx, plug, CapabilityPatch{DisplayOverride: &v}); err != nil {
			t.Errorf("switch as %q: %v", disp, err)
		}
	}
	if c, _ := f.reg.GetCapability(ctx, lock); c.DisplayOverride != "" {
		t.Fatalf("lock override stored: %q", c.DisplayOverride)
	}
}

func TestEventTypeHasNoCommands(t *testing.T) {
	if n := len(Commands(CapEvent)); n != 0 {
		t.Fatalf("event has %d commands", n)
	}
	if !KnownCapType(CapEvent) {
		t.Fatal("event is not a known capability type")
	}
	if DefaultSecurityRelevant(CapEvent) {
		t.Fatal("event is security relevant by default")
	}
}

func TestEventDisplayCompat(t *testing.T) {
	// event is shown only as itself and nothing is shown as event
	for d, types := range displayCompat {
		for _, typ := range types {
			if (d == "event") != (typ == CapEvent) {
				t.Errorf("display %s with type %s", d, typ)
			}
		}
	}
	f := newFixture(t)
	ctx := context.Background()
	d := f.device(t, "Taster", "", "")
	ev := f.capability(t, d, "button", CapEvent, "ev")
	sw := f.capability(t, d, "plug", CapSwitch, "sw")
	light := "light"
	if err := f.reg.UpdateCapability(ctx, ev, CapabilityPatch{DisplayOverride: &light}); !errors.Is(err, ErrInvalid) {
		t.Errorf("event as light: want ErrInvalid, got %v", err)
	}
	event := "event"
	if err := f.reg.UpdateCapability(ctx, sw, CapabilityPatch{DisplayOverride: &event}); !errors.Is(err, ErrInvalid) {
		t.Errorf("switch as event: want ErrInvalid, got %v", err)
	}
	if err := f.reg.UpdateCapability(ctx, ev, CapabilityPatch{DisplayOverride: &event}); err != nil {
		t.Errorf("event as event: %v", err)
	}
}

func TestIsMobileCategory(t *testing.T) {
	for c, want := range map[string]bool{"phone": true, " Watch ": true, "TABLET": true, "light": false, "": false} {
		if got := IsMobileCategory(c); got != want {
			t.Errorf("%q: %v, want %v", c, got, want)
		}
	}
}

// A desk reports as a cover; the device category "desk" shows it as a desk
// (not as a roller shutter) and leaves its other capabilities alone.
func TestCategoryDeskShowsCoverAsDesk(t *testing.T) {
	if got := EffectiveDisplayType(Capability{Type: CapCover}, "desk"); got != "desk" {
		t.Fatalf("cover on a desk: %q, want desk", got)
	}
	if got := EffectiveDisplayType(Capability{Type: CapSensor}, "desk"); got != DisplayType(CapSensor) {
		t.Fatalf("sensor on a desk: %q, want sensor", got)
	}
	if got := EffectiveDisplayType(Capability{Type: CapCover, DisplayOverride: "blind"}, "desk"); got != "blind" {
		t.Fatalf("override wins: %q", got)
	}
}
