package dashboards

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestValidateMapAdditionalProperties(t *testing.T) {
	cat := schemaCatalog{`{"type":"object","properties":{"labels":{"type":"object","maxProperties":2,
		"additionalProperties":{"type":"string","maxLength":5}}}}`}
	mk := func(cfg string) LayoutV2 {
		return oneSection(WidgetV2{ID: "a", Type: "x-demo", W: 1, H: 1, Config: json.RawMessage(cfg)})
	}
	for _, bad := range []string{`{"labels":{"a":1}}`, `{"labels":{"a":"toolong"}}`, `{"labels":{"a":"x","b":"y","c":"z"}}`, `{"labels":[]}`} {
		wantCode(t, Validate(mk(bad), 4, cat, noRefs{}), CodeInvalidConfig)
	}
	for _, good := range []string{`{}`, `{"labels":{}}`, `{"labels":{"cap-1":"Tür","b":"Bad"}}`} {
		if err := Validate(mk(good), 4, cat, noRefs{}); err != nil {
			t.Errorf("%s: %v", good, err)
		}
	}
}

// The built-in list widgets accept their display options and refuse malformed ones.
func TestBuiltinDisplayOptions(t *testing.T) {
	mk := func(typ, cfg string) LayoutV2 {
		return oneSection(WidgetV2{ID: "a", Type: typ, W: 4, H: 4, Config: json.RawMessage(cfg)})
	}
	good := map[string]string{
		"battery_list":     `{"limit":5,"include_ids":["c1","c2"],"exclude_ids":["c3"],"show_bar":false,"show_date":false,"show_icon":false,"show_area":true,"labels":{"c1":"Küche"},"icons":{"c1":"mdi:door"}}`,
		"temperature_list": `{"show_humidity":false,"show_trend":false,"show_area":false,"labels":{"c1":"Bad"}}`,
		"opening_list":     `{"layout":"grid","columns":4,"show_status":false,"show_icon":true,"labels":{"c1":"Haustür"},"icons":{"c1":"mdi:door"}}`,
		"presence":         `{"show_detail":false,"show_icon":false,"labels":{"c1":"Collin"}}`,
		"power_list":       `{"show_bar":false,"labels":{"d1":"Ofen"}}`,
		"energy_by_device": `{"show_share":false,"labels":{"d1":"Ofen"}}`,
	}
	for typ, cfg := range good {
		if err := Validate(mk(typ, cfg), 12, BuiltinCatalog(), noRefs{}); err != nil {
			t.Errorf("%s %s: %v", typ, cfg, err)
		}
	}
	bad := map[string]string{
		"battery_list": `{"limit":0}`,
		"opening_list": `{"layout":"cards"}`,
		"presence":     `{"labels":{"c1":7}}`,
	}
	for typ, cfg := range bad {
		wantCode(t, Validate(mk(typ, cfg), 12, BuiltinCatalog(), noRefs{}), CodeInvalidConfig)
	}
	long := `{"labels":{"c1":"` + strings.Repeat("x", 61) + `"}}`
	wantCode(t, Validate(mk("presence", long), 12, BuiltinCatalog(), noRefs{}), CodeInvalidConfig)
}

// The id lists of the built-in widgets are capped: at most 500 entries of at
// most 128 characters (the validator enforces maxItems and maxLength of
// arrays and their items).
func TestBuiltinIDListCaps(t *testing.T) {
	mk := func(typ, cfg string) LayoutV2 {
		return oneSection(WidgetV2{ID: "a", Type: typ, W: 4, H: 4, Config: json.RawMessage(cfg)})
	}
	list := func(n int, id string) string {
		items := make([]string, n)
		for i := range items {
			items[i] = `"` + id + `"`
		}
		return "[" + strings.Join(items, ",") + "]"
	}
	for _, typ := range []string{"opening_list", "presence", "battery_list"} {
		for _, key := range []string{"include_ids", "exclude_ids"} {
			if err := Validate(mk(typ, `{"`+key+`":`+list(500, strings.Repeat("a", 128))+`}`), 12, BuiltinCatalog(), noRefs{}); err != nil {
				t.Errorf("%s %s at the limit: %v", typ, key, err)
			}
			wantCode(t, Validate(mk(typ, `{"`+key+`":`+list(501, "a")+`}`), 12, BuiltinCatalog(), noRefs{}), CodeInvalidConfig)
			wantCode(t, Validate(mk(typ, `{"`+key+`":`+list(1, strings.Repeat("a", 129))+`}`), 12, BuiltinCatalog(), noRefs{}), CodeInvalidConfig)
		}
	}
}
