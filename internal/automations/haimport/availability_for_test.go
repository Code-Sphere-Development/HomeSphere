package haimport

import (
	"encoding/json"
	"slices"
	"testing"
)

// to: unavailable for: 30 minutes becomes an availability trigger that waits.
func TestUnavailableForBecomesAvailabilityWait(t *testing.T) {
	cfg := `{"alias":"Offline","triggers":[
	  {"trigger":"state","entity_id":"binary_sensor.wassersensor_kueche","to":"unavailable","for":"00:30:00"},
	  {"trigger":"state","entity_id":"binary_sensor.bewegung_flur","to":"unavailable"},
	  {"trigger":"state","entity_id":"light.flur","from":"on","to":"unavailable"}],
	  "actions":[{"action":"light.turn_on","target":{"entity_id":"light.flur"}}]}`
	a, gaps := Translate(json.RawMessage(cfg), testResolver())
	if got, want := codes(gaps), []string{"omit:unsupported_option@triggers[2]"}; !slices.Equal(got, want) {
		t.Errorf("gaps %v, want %v", got, want)
	}
	jsonEqual(t, a.Definition, `{"version":1,"triggers":[
	  {"type":"availability","capability_id":"cap:binary_sensor.wassersensor_kueche","to":"unavailable","for_seconds":1800},
	  {"type":"availability","capability_id":"cap:binary_sensor.bewegung_flur","to":"unavailable"}],
	  "conditions":[],"actions":[{"type":"command","capability_id":"cap:light.flur","name":"turn_on"}]}`)
	if err := validate(t, a); err != nil {
		t.Errorf("platform validation: %v", err)
	}
}
