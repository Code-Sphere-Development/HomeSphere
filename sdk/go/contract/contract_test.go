package contract

import "testing"

func TestCatalog(t *testing.T) {
	for _, typ := range []string{"light", "switch", "climate", "lock"} {
		if _, ok := catalog.CapabilityTypes[typ]; !ok {
			t.Errorf("type %q missing", typ)
		}
	}
	hasColor := false
	for _, c := range Commands("light") {
		for _, p := range c.Params {
			if p.Kind == ParamColor {
				hasColor = true
			}
		}
	}
	if !hasColor {
		t.Error("light has no command with a color parameter")
	}
	if !DisplayCompatible("light", "switch") || DisplayCompatible("lock", "switch") {
		t.Error("display compatibility wrong")
	}
	if len(Types()) < 4 {
		t.Errorf("Types() = %v", Types())
	}
}
