package dashboards

import (
	"encoding/json"
	"testing"
)

// The tile family accepts style (pill) and layout (vertical) and refuses other values.
func TestTileStyleOptions(t *testing.T) {
	mk := func(typ, cfg string) LayoutV2 {
		return oneSection(WidgetV2{ID: "a", Type: typ, W: 2, H: 1, CapabilityID: "c1", Config: json.RawMessage(cfg)})
	}
	for _, typ := range []string{"tile", "light", "climate"} {
		for _, good := range []string{`{"style":"pill"}`, `{"style":"default","layout":"vertical"}`, `{"layout":"horizontal","show_state":false}`} {
			if err := Validate(mk(typ, good), 12, BuiltinCatalog(), noRefs{}); err != nil {
				t.Errorf("%s %s: %v", typ, good, err)
			}
		}
		for _, bad := range []string{`{"style":"round"}`, `{"layout":"diagonal"}`, `{"style":1}`} {
			wantCode(t, Validate(mk(typ, bad), 12, BuiltinCatalog(), noRefs{}), CodeInvalidConfig)
		}
	}
}
