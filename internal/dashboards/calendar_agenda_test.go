package dashboards

import (
	"encoding/json"
	"testing"
)

// calendar_agenda: days 1-31, compact with max_events, weather source.
func TestCalendarAgendaOptions(t *testing.T) {
	mk := func(cfg string) LayoutV2 {
		return oneSection(WidgetV2{ID: "a", Type: "calendar_agenda", W: 4, H: 5, Config: json.RawMessage(cfg)})
	}
	for _, good := range []string{`{"days":31}`, `{"days":1,"compact":true,"max_events":3}`, `{"weather_capability_id":"c1","max_items":10}`} {
		if err := Validate(mk(good), 12, BuiltinCatalog(), noRefs{}); err != nil {
			t.Errorf("%s: %v", good, err)
		}
	}
	for _, bad := range []string{`{"days":32}`, `{"days":0}`, `{"max_events":0}`, `{"max_events":51}`, `{"compact":"yes"}`, `{"weather_capability_id":3}`} {
		wantCode(t, Validate(mk(bad), 12, BuiltinCatalog(), noRefs{}), CodeInvalidConfig)
	}
}
