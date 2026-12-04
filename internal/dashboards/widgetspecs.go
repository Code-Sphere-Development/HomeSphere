package dashboards

import (
	_ "embed"
	"encoding/json"
	"fmt"
)

// Widget bindings: which reference a widget needs.
const (
	BindCapability = "capability"
	BindDevice     = "device"
	BindGroup      = "group" // a group device (device_id) or one of its capabilities
	BindArea       = "area"
	BindNone       = "none"
)

// Widget zones: where a widget type may stand.
const (
	ZoneGrid      = "grid"      // a section of a tab (the default)
	ZoneSubheader = "subheader" // the subheader of a tab (info types)
)

// WidgetSpec describes a widget type: size limits in grid cells, what it is
// bound to and a JSON Schema (subset: type, enum, properties, required,
// additionalProperties, items, minimum, maximum, minLength, maxLength) for
// its config. Empty ConfigSchema accepts any config object. Zone is
// ZoneSubheader for info types; any other value (also "") means ZoneGrid.
type WidgetSpec struct {
	MinW, MinH, MaxW, MaxH int
	Binding                string
	Zone                   string
	ConfigSchema           json.RawMessage
}

// WidgetCatalog knows the registered widget types.
type WidgetCatalog interface {
	Lookup(widgetType string) (WidgetSpec, bool)
}

// builtinSpecsJSON is the single source of the built-in widget types. The
// web UI keeps an identical copy at web/src/lib/widgets/builtin-specs.json
// (a test fails if the two differ).
//
//go:embed builtin-specs.json
var builtinSpecsJSON []byte

// BuiltinSpec is one entry of builtin-specs.json (also used by the web UI).
type BuiltinSpec struct {
	Type         string          `json:"type"`
	Binding      string          `json:"binding"`
	DisplayTypes []string        `json:"display_types,omitempty"`
	Zone         string          `json:"zone,omitempty"`
	Sizes        WidgetSizes     `json:"sizes"`
	ConfigSchema json.RawMessage `json:"config_schema"`
}

// Size is a size in grid cells.
type Size struct {
	W int `json:"w" yaml:"w"`
	H int `json:"h" yaml:"h"`
}

// WidgetSizes are the size limits of a widget type in grid cells and its
// default size per form factor ("phone", "tablet", "desktop").
type WidgetSizes struct {
	Min     Size            `json:"min" yaml:"min"`
	Max     Size            `json:"max" yaml:"max"`
	Default map[string]Size `json:"default" yaml:"default"`
}

type builtinCatalog map[string]WidgetSpec

func (c builtinCatalog) Lookup(t string) (WidgetSpec, bool) { s, ok := c[t]; return s, ok }

var builtin = mustBuiltin()

func mustBuiltin() builtinCatalog {
	var list []BuiltinSpec
	if err := json.Unmarshal(builtinSpecsJSON, &list); err != nil {
		panic(fmt.Sprintf("dashboards: builtin-specs.json: %v", err))
	}
	out := make(builtinCatalog, len(list))
	for _, b := range list {
		out[b.Type] = WidgetSpec{MinW: b.Sizes.Min.W, MinH: b.Sizes.Min.H, MaxW: b.Sizes.Max.W, MaxH: b.Sizes.Max.H,
			Binding: b.Binding, Zone: b.Zone, ConfigSchema: b.ConfigSchema}
	}
	return out
}

// BuiltinCatalog returns the built-in widget types.
func BuiltinCatalog() WidgetCatalog { return builtin }

// BuiltinSpecs returns the built-in widget types with their size limits and
// default sizes (a copy; the importer of Home Assistant dashboards sizes
// widgets with it).
func BuiltinSpecs() []BuiltinSpec {
	var list []BuiltinSpec
	if err := json.Unmarshal(builtinSpecsJSON, &list); err != nil {
		panic(fmt.Sprintf("dashboards: builtin-specs.json: %v", err))
	}
	return list
}
