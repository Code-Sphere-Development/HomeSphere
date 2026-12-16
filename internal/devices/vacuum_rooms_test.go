package devices

import (
	"encoding/json"
	"errors"
	"testing"
)

func vacuumCommandNames(attrs string) []string {
	var out []string
	for _, c := range CommandsFor(CapVacuum, json.RawMessage(attrs)) {
		out = append(out, c.Name)
	}
	return out
}

// clean_rooms is offered only for a robot that reports rooms; the four basic
// commands are always there.
func TestVacuumCleanRoomsOnlyWithRooms(t *testing.T) {
	basic := []string{"start", "stop", "pause", "return_home"}
	cases := []struct {
		name  string
		attrs string
		want  []string
	}{
		{"no attributes", ``, basic},
		{"empty object", `{}`, basic},
		{"empty list", `{"rooms":[]}`, basic},
		{"entries without a usable id or name", `{"rooms":[{"id":"a b","name":"X"},{"id":"1","name":" "},{"name":"Y"},"z",3]}`, basic},
		{"a string id", `{"rooms":[{"id":"16","name":"Küche"}]}`, append(append([]string{}, basic...), "clean_rooms")},
		{"a numeric id", `{"rooms":[{"id":3,"name":"Bad"}]}`, append(append([]string{}, basic...), "clean_rooms")},
	}
	for _, c := range cases {
		attrs := c.attrs
		if attrs == "" {
			attrs = "null"
		}
		got := vacuumCommandNames(attrs)
		if len(got) != len(c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%s: %v, want %v", c.name, got, c.want)
			}
		}
	}
}

func TestVacuumCleanRoomsArguments(t *testing.T) {
	specs := CommandsFor(CapVacuum, json.RawMessage(`{"rooms":[{"id":"1","name":"Küche"},{"id":"2","name":"Bad"}]}`))
	for _, ok := range []string{"1", "1,2", "a_b-c.d:e,16"} {
		if _, err := validateCommand(specs, Command{Name: "clean_rooms", Args: map[string]any{"rooms": ok}}); err != nil {
			t.Errorf("%q refused: %v", ok, err)
		}
	}
	for _, bad := range []string{"", ",", "1,", ",1", "1,,2", "1 2", "1;rm", "../x", "ä"} {
		if _, err := validateCommand(specs, Command{Name: "clean_rooms", Args: map[string]any{"rooms": bad}}); !errors.Is(err, ErrInvalidCommand) {
			t.Errorf("%q accepted (%v)", bad, err)
		}
	}
	if _, err := validateCommand(specs, Command{Name: "clean_rooms", Args: map[string]any{}}); !errors.Is(err, ErrInvalidCommand) {
		t.Errorf("missing rooms accepted: %v", err)
	}
	// A robot without rooms refuses the command altogether.
	plain := CommandsFor(CapVacuum, json.RawMessage(`{}`))
	if _, err := validateCommand(plain, Command{Name: "clean_rooms", Args: map[string]any{"rooms": "1"}}); !errors.Is(err, ErrInvalidCommand) {
		t.Errorf("clean_rooms without rooms accepted: %v", err)
	}
}
