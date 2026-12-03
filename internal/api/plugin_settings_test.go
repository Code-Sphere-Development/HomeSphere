package api

import "testing"

func TestSchemaHasFields(t *testing.T) {
	for s, want := range map[string]bool{
		`{"type":"object","properties":{}}`: false,
		`{"type":"object"}`:                 false,
		`not json`:                          false,
		`{"type":"object","properties":{"a":{"type":"string"}}}`: true,
	} {
		if got := schemaHasFields([]byte(s)); got != want {
			t.Errorf("%s: %v, want %v", s, got, want)
		}
	}
}
