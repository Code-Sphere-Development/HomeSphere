// Package contract is the command catalog of the core: which capability types
// exist, which commands each accepts (with typed, bounded parameters) and which
// display types may be used for which capability type. Plugins use it in their
// tests to check that they handle every command the core can send.
//
// The data is only the embedded commands.json, which the core keeps current
// with a golden test (go test ./internal/devices -run TestContract -update).
package contract

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
)

// Parameter kinds.
const (
	ParamNumber = "number"
	ParamString = "string"
	ParamColor  = "color" // "#rrggbb"
	ParamBool   = "bool"
	ParamText   = "text" // free text, bounded by the capability's min_length, max_length and pattern attributes
)

// Param describes one command parameter; Min and Max are nil if unbounded.
type Param struct {
	Name string   `json:"name"`
	Kind string   `json:"kind"`
	Min  *float64 `json:"min,omitempty"`
	Max  *float64 `json:"max,omitempty"`
	// Enum, if set, lists the only accepted values of a string parameter.
	Enum []string `json:"enum,omitempty"`
	// Optional parameters may be omitted.
	Optional bool `json:"optional,omitempty"`
}

// Command describes a command a capability type accepts.
type Command struct {
	Name   string  `json:"name"`
	Params []Param `json:"params,omitempty"`
}

// Catalog is the JSON shape of commands.json. CapabilityTypes maps every
// capability type to its commands (empty for types without commands);
// DisplayTypes maps every display type to the capability types it is
// compatible with.
type Catalog struct {
	CapabilityTypes map[string][]Command `json:"capability_types"`
	DisplayTypes    map[string][]string  `json:"display_types"`
}

//go:embed commands.json
var raw []byte

var catalog = mustParse(raw)

func mustParse(b []byte) Catalog {
	var c Catalog
	if err := json.Unmarshal(b, &c); err != nil {
		panic(fmt.Sprintf("contract: commands.json: %v", err))
	}
	return c
}

// Types returns all capability types, sorted.
func Types() []string {
	out := make([]string, 0, len(catalog.CapabilityTypes))
	for t := range catalog.CapabilityTypes {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

// Commands returns the commands a capability of type t accepts. The result is
// a copy; types without commands (and unknown types) return nil.
func Commands(t string) []Command {
	src := catalog.CapabilityTypes[t]
	if len(src) == 0 {
		return nil
	}
	out := make([]Command, len(src))
	for i, c := range src {
		out[i] = Command{Name: c.Name, Params: append([]Param(nil), c.Params...)}
		for j, p := range out[i].Params {
			p.Min, p.Max = copyFloat(p.Min), copyFloat(p.Max)
			p.Enum = append([]string(nil), p.Enum...)
			if len(p.Enum) == 0 {
				p.Enum = nil
			}
			out[i].Params[j] = p
		}
	}
	return out
}

// DisplayCompatible reports whether a capability of type t may be shown as
// display type d. Unknown display types are compatible with nothing.
func DisplayCompatible(d, t string) bool {
	for _, ct := range catalog.DisplayTypes[d] {
		if ct == t {
			return true
		}
	}
	return false
}

func copyFloat(f *float64) *float64 {
	if f == nil {
		return nil
	}
	v := *f
	return &v
}
