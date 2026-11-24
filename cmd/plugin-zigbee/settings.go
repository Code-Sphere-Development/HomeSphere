package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

// settingField is a device setting (an expose with category config that can
// be written) for the plugin page's form.
type settingField struct {
	Property string   `json:"property"`
	Type     string   `json:"type"` // binary, numeric, enum, text
	Label    string   `json:"label"`
	Unit     string   `json:"unit,omitempty"`
	Min      *float64 `json:"min,omitempty"`
	Max      *float64 `json:"max,omitempty"`
	Step     *float64 `json:"step,omitempty"`
	Values   []any    `json:"values,omitempty"` // enum values; binary: the on and off value
	Value    any      `json:"value"`

	on, off any // binary: what Zigbee2MQTT expects for true and false
}

// settingFields returns the settings among the exposes in their order;
// value is the device's last reported value (null if unknown). Exposes of
// other categories and of unknown types are skipped.
func settingFields(exposes []z2mExpose, raw map[string]any) []settingField {
	out := []settingField{}
	seen := map[string]bool{}
	var walk func(es []z2mExpose)
	walk = func(es []z2mExpose) {
		for _, e := range es {
			if e.Category == "config" && e.settable() && e.Property != "" && !seen[e.Property] {
				switch e.Type {
				case "binary", "numeric", "enum", "text":
					seen[e.Property] = true
					f := settingField{Property: e.Property, Type: e.Type, Label: firstNonEmpty(e.Label, e.Name, e.Property),
						Unit: e.Unit, Min: e.ValueMin, Max: e.ValueMax, Step: e.ValueStep, Value: raw[e.Property]}
					switch e.Type {
					case "enum":
						f.Values = e.Values
					case "binary":
						f.on, f.off = e.ValueOn, e.ValueOff
						if f.on == nil {
							f.on, f.off = true, false
						}
						f.Values = []any{f.on, f.off}
					}
					out = append(out, f)
					continue
				}
			}
			walk(e.Features)
		}
	}
	if len(exposes) > 0 {
		walk(exposes)
	}
	return out
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}

func (h *handler) deviceSettings(ieee string) (deviceSnapshot, []settingField, error) {
	d, err := h.device(ieee)
	if err != nil {
		return d, nil, err
	}
	var exposes []z2mExpose
	if d.dev.Definition != nil {
		exposes = d.dev.Definition.Exposes
	}
	return d, settingFields(exposes, d.raw), nil
}

func (h *handler) actionGetSettings(_ context.Context, raw json.RawMessage) (any, error) {
	var a ieeeArgs
	if err := decodeArgs(raw, &a); err != nil {
		return nil, err
	}
	_, fields, err := h.deviceSettings(a.IEEE)
	if err != nil {
		return nil, err
	}
	return map[string]any{"fields": fields}, nil
}

// coerce checks a value against the field and returns what is sent to
// Zigbee2MQTT.
func (f settingField) coerce(v any) (any, error) {
	bad := func(format string, args ...any) (any, error) {
		return nil, pluginsdk.Errorf("invalid_value", "%s: %s", f.Property, fmt.Sprintf(format, args...))
	}
	switch f.Type {
	case "binary":
		if b, ok := v.(bool); ok {
			if b {
				return f.on, nil
			}
			return f.off, nil
		}
		for _, allowed := range f.Values {
			if sameValue(v, allowed) {
				return allowed, nil
			}
		}
		return bad("must be true or false")
	case "numeric":
		n, ok := toFloat(v)
		if !ok {
			return bad("must be a number")
		}
		if f.Min != nil && n < *f.Min || f.Max != nil && n > *f.Max {
			return bad("out of range")
		}
		return n, nil
	case "enum":
		for _, allowed := range f.Values {
			if sameValue(v, allowed) {
				return allowed, nil
			}
		}
		return bad("not one of the allowed values")
	default:
		s, ok := v.(string)
		if !ok {
			return bad("must be text")
		}
		return s, nil
	}
}

func (h *handler) actionSetSettings(_ context.Context, raw json.RawMessage) (any, error) {
	var a struct {
		IEEE   string         `json:"ieee"`
		Values map[string]any `json:"values"`
	}
	if err := decodeArgs(raw, &a); err != nil {
		return nil, err
	}
	if len(a.Values) == 0 {
		return nil, pluginsdk.Errorf("invalid_payload", "values is empty")
	}
	d, fields, err := h.deviceSettings(a.IEEE)
	if err != nil {
		return nil, err
	}
	byProp := map[string]settingField{}
	for _, f := range fields {
		byProp[f.Property] = f
	}
	payload := map[string]any{}
	props := make([]string, 0, len(a.Values))
	for p := range a.Values {
		props = append(props, p)
	}
	slices.Sort(props)
	for _, p := range props {
		f, ok := byProp[p]
		if !ok {
			return nil, pluginsdk.Errorf("unknown_setting", "%s is not a setting of %s", p, d.dev.FriendlyName)
		}
		v, err := f.coerce(a.Values[p])
		if err != nil {
			return nil, err
		}
		payload[p] = v
	}
	if err := h.publishSet(d.dev.FriendlyName, payload); err != nil {
		return nil, err
	}
	if h.backups.enabled() {
		// Zigbee2MQTT sends no confirmation: snapshot once the device reports
		// the values (checkExpected, also run now in case they are unchanged).
		h.backups.expectValues(d.ieee, payload)
		go h.checkExpected(d.ieee)
	}
	return map[string]any{"ok": true}, nil
}

// publishSet sends settings to <base>/<name>/set.
func (h *handler) publishSet(name string, payload map[string]any) error {
	if strings.ContainsAny(name, "#+") || name == "" {
		return pluginsdk.Errorf("invalid_name", "the device name %q cannot be used as a topic", name)
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return pluginsdk.Errorf("plugin_error", "encoding the settings: %v", err)
	}
	if err := h.Publish(h.b.baseTopic()+"/"+name+"/set", body); err != nil {
		var pe *pluginsdk.Error
		if errors.As(err, &pe) {
			return err
		}
		return pluginsdk.Errorf("mqtt_error", "%v", err)
	}
	return nil
}
