package dashboards

import (
	"encoding/json"
	"strings"
	"testing"
)

// news_list: bound to a capability, key/field names/limits/categories validated.
func TestNewsListConfig(t *testing.T) {
	mk := func(cfg string) LayoutV2 {
		return oneSection(WidgetV2{ID: "a", Type: "news_list", W: 4, H: 3, CapabilityID: "c1", Config: json.RawMessage(cfg)})
	}
	for _, good := range []string{
		`{}`,
		`{"key":"schlagzeilen","max_items":5,"truncate":58,"stale_key":"veraltet","field_title":"titel","field_link":"link","field_source":"quelle","field_age":"alter","field_category":"kategorie","field_important":"wichtig"}`,
		`{"categories":[{"name":"Monheim","emoji":"📍"},{"name":"Tech","emoji":"💻"}],"show_source":false,"show_age":false}`,
	} {
		if err := Validate(mk(good), 12, BuiltinCatalog(), noRefs{}); err != nil {
			t.Errorf("%s: %v", good, err)
		}
	}
	for _, bad := range []string{
		`{"max_items":0}`,
		`{"max_items":51}`,
		`{"truncate":-1}`,
		`{"truncate":301}`,
		`{"key":"` + strings.Repeat("k", 65) + `"}`,
		`{"categories":[{"name":"x"}]}`,
		`{"categories":[{"name":"x","emoji":"123456789"}]}`,
		`{"categories":[{"name":"x","emoji":"e","html":"<b>"}]}`,
		`{"show_source":"no"}`,
	} {
		wantCode(t, Validate(mk(bad), 12, BuiltinCatalog(), noRefs{}), CodeInvalidConfig)
	}
	// bound to a capability: without one the layout is refused
	noCap := oneSection(WidgetV2{ID: "a", Type: "news_list", W: 4, H: 3})
	wantCode(t, Validate(noCap, 12, BuiltinCatalog(), noRefs{}), CodeUnknownRef)
}
