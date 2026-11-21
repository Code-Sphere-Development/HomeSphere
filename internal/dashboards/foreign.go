package dashboards

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// Foreign widget types come from plugin manifests (ui.widgets, type
// p-<plugin>-<type>) and uploaded widget packages (widget.yaml, type
// x-<id>). Both declare them with a WidgetDecl; the core checks the
// declaration here and validates layouts against the resulting WidgetSpec
// like for built-in types.

var (
	// ElementPattern is a valid custom element name (as for plugin pages).
	ElementPattern     = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)+$`)
	iconPattern        = regexp.MustCompile(`^mdi:[a-z0-9-]{1,64}$`)
	displayTypePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
)

// Limits of a widget declaration.
const (
	maxTitleRunes      = 100
	maxDisplayTypes    = 32
	maxConfigSchemaLen = 16 << 10
)

// WidgetDecl declares a foreign widget type: titles (de and en), an
// "mdi:<name>" icon, the custom element that renders it, its sizes in grid
// cells, its binding (capability, device, group, area or none; display
// types only for capability), and a JSON Schema subset for its config.
type WidgetDecl struct {
	Title        map[string]string `yaml:"title" json:"title"`
	Icon         string            `yaml:"icon" json:"icon"`
	Element      string            `yaml:"element" json:"element"`
	Sizes        WidgetSizes       `yaml:"sizes" json:"sizes"`
	Binding      string            `yaml:"binding" json:"binding"`
	DisplayTypes []string          `yaml:"display_types" json:"display_types,omitempty"`
	ConfigSchema map[string]any    `yaml:"config_schema" json:"config_schema,omitempty"`
}

var formFactors = []FormFactor{FFPhone, FFTablet, FFDesktop}

// Validate checks the declaration and fills in missing default sizes (the
// minimum size, narrowed to the form factor's columns).
func (d *WidgetDecl) Validate() error {
	for _, l := range []string{"de", "en"} {
		t := strings.TrimSpace(d.Title[l])
		if t == "" || len([]rune(t)) > maxTitleRunes {
			return fmt.Errorf("title needs de and en (at most %d characters)", maxTitleRunes)
		}
	}
	if d.Icon != "" && !iconPattern.MatchString(d.Icon) {
		return fmt.Errorf("icon %q must be mdi:<name>", d.Icon)
	}
	if !ElementPattern.MatchString(d.Element) {
		return fmt.Errorf("element %q is not a custom element name", d.Element)
	}
	switch d.Binding {
	case BindCapability, BindDevice, BindGroup, BindArea, BindNone:
	default:
		return fmt.Errorf("binding %q must be capability, device, group, area or none", d.Binding)
	}
	if len(d.DisplayTypes) > 0 && d.Binding != BindCapability {
		return fmt.Errorf("display_types only for binding capability")
	}
	if len(d.DisplayTypes) > maxDisplayTypes {
		return fmt.Errorf("at most %d display_types", maxDisplayTypes)
	}
	for _, dt := range d.DisplayTypes {
		if !displayTypePattern.MatchString(dt) {
			return fmt.Errorf("display type %q invalid", dt)
		}
	}
	if err := d.validateSizes(); err != nil {
		return err
	}
	if d.ConfigSchema != nil {
		raw, err := json.Marshal(d.ConfigSchema)
		if err != nil {
			return fmt.Errorf("config_schema: %v", err)
		}
		if len(raw) > maxConfigSchemaLen {
			return fmt.Errorf("config_schema larger than %d bytes", maxConfigSchemaLen)
		}
		if t, has := d.ConfigSchema["type"]; has && t != "object" {
			return fmt.Errorf(`config_schema must describe an object ("type": "object")`)
		}
	}
	return nil
}

func (d *WidgetDecl) validateSizes() error {
	s := &d.Sizes
	if s.Min.W < 1 || s.Min.H < 1 || s.Max.W < s.Min.W || s.Max.H < s.Min.H ||
		s.Max.W > Columns(FFDesktop) || s.Max.H > maxWidgetH {
		return fmt.Errorf("sizes: need 1 ≤ min ≤ max, at most %d×%d", Columns(FFDesktop), maxWidgetH)
	}
	for k := range s.Default {
		if k != string(FFPhone) && k != string(FFTablet) && k != string(FFDesktop) {
			return fmt.Errorf("sizes.default: unknown form factor %q", k)
		}
	}
	if s.Default == nil {
		s.Default = map[string]Size{}
	}
	for _, ff := range formFactors {
		cols := Columns(ff)
		lo, hi := min(s.Min.W, cols), min(s.Max.W, cols)
		def, ok := s.Default[string(ff)]
		if !ok {
			s.Default[string(ff)] = Size{W: lo, H: s.Min.H}
			continue
		}
		if def.W < lo || def.W > hi || def.H < s.Min.H || def.H > s.Max.H {
			return fmt.Errorf("sizes.default.%s: %d×%d outside the limits", ff, def.W, def.H)
		}
	}
	return nil
}

// Spec is the WidgetSpec of a validated declaration.
func (d WidgetDecl) Spec() WidgetSpec {
	var schema json.RawMessage
	if d.ConfigSchema != nil {
		schema, _ = json.Marshal(d.ConfigSchema) // checked by Validate
	}
	return WidgetSpec{MinW: d.Sizes.Min.W, MinH: d.Sizes.Min.H, MaxW: d.Sizes.Max.W, MaxH: d.Sizes.Max.H,
		Binding: d.Binding, ConfigSchema: schema}
}

// SpecMap is a fixed set of widget types.
type SpecMap map[string]WidgetSpec

// Lookup implements WidgetCatalog.
func (m SpecMap) Lookup(t string) (WidgetSpec, bool) { s, ok := m[t]; return s, ok }

// Catalogs consults several catalogs in order; the first that knows a
// type answers.
type Catalogs []WidgetCatalog

// Lookup implements WidgetCatalog.
func (cs Catalogs) Lookup(t string) (WidgetSpec, bool) {
	for _, c := range cs {
		if c == nil {
			continue
		}
		if s, ok := c.Lookup(t); ok {
			return s, true
		}
	}
	return WidgetSpec{}, false
}
