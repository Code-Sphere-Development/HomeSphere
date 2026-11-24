package devices

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"sort"
	"testing"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/contract"
)

var updateContract = flag.Bool("update", false, "rewrite sdk/go/contract/commands.json")

const contractFile = "../../sdk/go/contract/commands.json"

// coreCatalog builds the command catalog from the core tables.
func coreCatalog() contract.Catalog {
	cat := contract.Catalog{
		CapabilityTypes: map[string][]contract.Command{},
		DisplayTypes:    map[string][]string{},
	}
	for d, types := range displayCompat {
		list := make([]string, len(types))
		for i, t := range types {
			list[i] = string(t)
		}
		sort.Strings(list)
		cat.DisplayTypes[string(d)] = list
		if KnownCapType(CapType(d)) {
			var cmds []contract.Command
			for _, c := range Commands(CapType(d)) {
				cc := contract.Command{Name: c.Name}
				for _, p := range c.Params {
					cc.Params = append(cc.Params, contract.Param{Name: p.Name, Kind: string(p.Kind), Min: p.Min, Max: p.Max})
				}
				cmds = append(cmds, cc)
			}
			if cmds == nil {
				cmds = []contract.Command{}
			}
			cat.CapabilityTypes[string(d)] = cmds
		}
	}
	return cat
}

// TestContract keeps the SDK's embedded command catalog in sync with the core.
func TestContract(t *testing.T) {
	got, err := json.MarshalIndent(coreCatalog(), "", "  ") // map keys are sorted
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
