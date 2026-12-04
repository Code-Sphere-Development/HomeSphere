package dashboards

import (
	"encoding/json"
	"testing"
)

// temperature_list: colours come from the fixed palette only; sparkline is a boolean.
func TestTemperatureListColorsAndSparkline(t *testing.T) {
	mk := func(cfg string) LayoutV2 {
		return oneSection(WidgetV2{ID: "a", Type: "temperature_list", W: 4, H: 4, Config: json.RawMessage(cfg)})
	}
	for _, good := range []string{
		`{"show_sparkline":true,"colors":{"c1":"teal","c2":"orange"}}`,
		`{"include_ids":["c1","c2"],"colors":{}}`,
	} {
		if err := Validate(mk(good), 12, BuiltinCatalog(), noRefs{}); err != nil {
			t.Errorf("%s: %v", good, err)
		}
	}
	for _, bad := range []string{
		`{"colors":{"c1":"hotpink"}}`,
		`{"colors":{"c1":"#ff0000"}}`,
		`{"colors":{"c1":"url(x)"}}`,
		`{"colors":["teal"]}`,
		`{"show_sparkline":"yes"}`,
	} {
		wantCode(t, Validate(mk(bad), 12, BuiltinCatalog(), noRefs{}), CodeInvalidConfig)
	}
}
