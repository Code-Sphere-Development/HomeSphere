package main

import (
	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

// Settings are exposes with category "config" (child lock, window
// detection, calibration, sensor source …) and write-only exposes without
// a state of their own. They become capabilities of their own so an
// automation can set them; they never take part in a main function:
//
//   - binary: settable -> switch, read-only -> binary sensor
//   - numeric: settable -> number (min/max/step/unit), read-only -> sensor
//   - enum with one value (calibrate, identify): button, "press" sends the value
//   - enum with several values: settable -> select, read-only -> sensor
//   - text: stays on the plugin's device page
//
// All of them are created disabled (Diagnostic) so a device does not get a
// pile of new rows; an administrator enables the ones needed. Buttons are
// the exception (nothing to read, one deliberate action), except "identify".
// Commands on them are for administrators only (attribute "admin_only",
// enforced by the core). They carry no display hint: generated dashboards (Raumklima, Sicherheit …)
// pick capabilities by display type and so never show them.

// settingsGroup is the box of the administration's device page.
var settingsGroup = nameEntry{"Einstellungen", "Settings"}

func (m *mapper) setting(e z2mExpose) {
	if e.Property == "" {
		return
	}
	c := pluginsdk.Capability{Name: m.nameOf(e), Diagnostic: true}
	b := binding{Prop: e.Property, Setting: true}
	attrs := map[string]any{}
	switch e.Type {
	case "binary":
		b.On, b.Off, b.Toggle = e.ValueOn, e.ValueOff, e.ValueTog
		if b.On == nil {
			b.On, b.Off = true, false
		}
		c.Type = pluginsdk.TypeBinarySensor
		if e.settable() {
			c.Type = pluginsdk.TypeSwitch
		} else if !e.published() {
			return
		}
	case "numeric":
		if e.settable() {
			c.Type = pluginsdk.TypeNumber
			b.RangeMin, b.RangeMax, b.RangeStep = e.ValueMin, e.ValueMax, e.ValueStep
			if e.ValueMin != nil {
				attrs["min"] = *e.ValueMin
			}
			if e.ValueMax != nil {
				attrs["max"] = *e.ValueMax
			}
			if e.ValueStep != nil {
				attrs["step"] = *e.ValueStep
			}
		} else if e.published() {
			c.Type = pluginsdk.TypeSensor
		} else {
			return
		}
		if e.Unit != "" {
			attrs["unit"] = e.Unit
		}
	case "enum":
		values := e.stringValues()
		switch {
		case e.settable() && len(values) == 1:
			c.Type = pluginsdk.TypeButton
			c.Diagnostic = e.Name == "identify"
			b.On = values[0]
		case e.settable() && len(values) > 1:
			c.Type = pluginsdk.TypeSelect
			b.Modes = values
			attrs["options"] = values
			if l := valueLabels(m.loc, values); l != nil {
				attrs["value_labels"] = l
			}
		case !e.settable() && e.published() && len(values) > 0:
			c.Type = pluginsdk.TypeSensor
			if l := valueLabels(m.loc, values); l != nil {
				attrs["value_labels"] = l
			}
		default:
			return
		}
	default:
		return
	}
	if c.Type != pluginsdk.TypeButton {
		attrs["group"] = settingsGroup.in(m.loc)
	}
	switch c.Type {
	case pluginsdk.TypeSwitch, pluginsdk.TypeNumber, pluginsdk.TypeSelect, pluginsdk.TypeButton:
		// Settings were administrators' business (plugin page) before: the
		// core takes commands for these from administrators only. Reading
		// the value stays with everyone who may view the device.
		attrs["admin_only"] = true
	}
	if len(attrs) > 0 {
		c.Attributes = attrs
	}
	if m.add(c, b, e.Property) {
		m.settingIDs[m.ieee+"/"+e.Property] = true
	}
}
