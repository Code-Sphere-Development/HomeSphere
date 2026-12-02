package devices

import (
	"bytes"
	"encoding/json"
	"flag"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"sort"
	"strconv"
	"testing"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/contract"
)

var updateContract = flag.Bool("update", false, "rewrite sdk/go/contract/commands.json")

const contractFile = "../../sdk/go/contract/commands.json"

// allCapTypes returns every CapType constant declared in captypes.go. The core
// has no list of its own (KnownCapType is derived from displayCompat), so the
// source is the authority; this way a new type cannot silently drop out.
func allCapTypes(t *testing.T) []CapType {
	f, err := parser.ParseFile(token.NewFileSet(), "captypes.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []CapType
	for _, d := range f.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			continue
		}
		for _, sp := range gd.Specs {
			vs := sp.(*ast.ValueSpec)
			if id, ok := vs.Type.(*ast.Ident); !ok || id.Name != "CapType" {
				continue
			}
			for _, v := range vs.Values {
				val, err := strconv.Unquote(v.(*ast.BasicLit).Value)
				if err != nil {
					t.Fatal(err)
				}
				out = append(out, CapType(val))
			}
		}
	}
	return out
}

// coreCatalog builds the command catalog from the core tables.
func coreCatalog(t *testing.T) contract.Catalog {
	cat := contract.Catalog{
		CapabilityTypes: map[string][]contract.Command{},
		DisplayTypes:    map[string][]string{},
	}
	for d, types := range displayCompat {
		list := make([]string, len(types))
		for i, ct := range types {
			list[i] = string(ct)
		}
		sort.Strings(list)
		cat.DisplayTypes[string(d)] = list
	}
	for _, ct := range allCapTypes(t) {
		if !KnownCapType(ct) {
			t.Errorf("capability type %q has no display type of its own", ct)
		}
		cmds := []contract.Command{}
		for _, c := range Commands(ct) {
			cc := contract.Command{Name: c.Name}
			for _, p := range c.Params {
				cp := contract.Param{Name: p.Name, Kind: string(p.Kind), Min: p.Min, Max: p.Max, Enum: p.Enum, Optional: p.Optional}
				if p.Kind == ParamText { // length in characters: 0 up to the hard maximum
					lo, hi := float64(0), float64(TextHardMax)
					cp.Min, cp.Max = &lo, &hi
				}
				cc.Params = append(cc.Params, cp)
			}
			cmds = append(cmds, cc)
		}
		cat.CapabilityTypes[string(ct)] = cmds
	}
	return cat
}

// TestContract keeps the SDK's embedded command catalog in sync with the core.
func TestContract(t *testing.T) {
	got, err := json.MarshalIndent(coreCatalog(t), "", "  ") // map keys are sorted
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	if *updateContract {
		if err := os.WriteFile(contractFile, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(contractFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s is out of date; run: go test ./internal/devices -run TestContract -update", contractFile)
	}
}
