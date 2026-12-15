package helpers

import (
	"testing"

	"smarthome/internal/devices"
)

// The person's capability lists its sources, so the Anwesenheit widget can
// show a person's devices under the person.
func TestPersonCapabilityListsSources(t *testing.T) {
	f := newFixture(t)
	src := f.source(t, "phone", devices.CapBinarySensor)
	p := f.person(t, "Anna", nil, src)
	var attrs string
	if err := f.db.QueryRow(`SELECT attributes FROM capabilities WHERE id = ?`, f.capExt(t, personExt(p.ID))).Scan(&attrs); err != nil {
		t.Fatal(err)
	}
	if want := `{"display_hint":"presence","sources":["` + src + `"]}`; attrs != want {
		t.Fatalf("attributes = %s, want %s", attrs, want)
	}
}
