package dashboards

import (
	"encoding/json"
	"strings"
	"testing"
)

// media: up to 8 shortcuts {name, kind | id}; the schema subset knows maxItems.
func TestMediaShortcuts(t *testing.T) {
	mk := func(cfg string) LayoutV2 {
		return oneSection(WidgetV2{ID: "a", Type: "media", W: 4, H: 3, CapabilityID: "c1", Config: json.RawMessage(cfg)})
	}
	eight := strings.TrimSuffix(strings.Repeat(`{"name":"X","kind":"albums"},`, 8), ",")
	nine := eight + `,{"name":"Y","id":"1"}`
	for _, good := range []string{
		`{"shortcuts":[{"name":"Playlists","kind":"playlists"},{"name":"Radio","id":"r1"}]}`,
		`{"shortcuts":[{"name":"Radio","id":"r1","kind":"tracks"}]}`,
		`{"shortcuts":[` + eight + `]}`,
		`{"shortcuts":[]}`,
	} {
		if err := Validate(mk(good), 12, BuiltinCatalog(), noRefs{}); err != nil {
			t.Errorf("%s: %v", good, err)
		}
	}
	for _, bad := range []string{
		`{"shortcuts":[` + nine + `]}`,
		`{"shortcuts":[{"kind":"albums"}]}`,
		`{"shortcuts":[{"name":"A","kind":"genres"}]}`,
		`{"shortcuts":[{"name":"A","bogus":1}]}`,
		`{"shortcuts":[{"name":"` + strings.Repeat("x", 41) + `","id":"1"}]}`,
		`{"shortcuts":"Playlists"}`,
	} {
		wantCode(t, Validate(mk(bad), 12, BuiltinCatalog(), noRefs{}), CodeInvalidConfig)
	}
}
