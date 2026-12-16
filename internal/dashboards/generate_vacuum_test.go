package dashboards

import (
	"encoding/json"
	"testing"

	"smarthome/internal/devices"
	"smarthome/internal/policy"
)

func vacCap(attrs string) devices.CapabilityView {
	c := capView("c-vac", "Saugroboter", devices.CapVacuum, "vacuum", policy.LevelControl)
	c.Key = "vacuum"
	if attrs != "" {
		c.Attributes = json.RawMessage(attrs)
	}
	return c
}

func keyed(id string, typ devices.CapType, display devices.DisplayType, key string, attrs string) devices.CapabilityView {
	c := capView(id, key, typ, display, policy.LevelControl)
	c.Key = key
	if attrs != "" {
		c.Attributes = json.RawMessage(attrs)
	}
	return c
}

// A robot vacuum's card is one large card whose height follows what the
// robot can do (battery, error line, choices, rooms, further functions).
func TestVacuumSizeFollowsTheDevice(t *testing.T) {
	rooms := `{"rooms":[{"id":"1","name":"Küche"},{"id":"2","name":"Bad"},{"id":"3","name":"Flur"}]}`
	cases := []struct {
		name  string
		attrs string
		extra []devices.CapabilityView
		wantH int
	}{
		{"bare vacuum: state and the keys", ``, nil, 3},
		{"Dreame-like: battery, error, time/area, find, suction and water", ``, []devices.CapabilityView{
			keyed("b", devices.CapSensor, "battery", "battery", ""),
			keyed("e", devices.CapSensor, "sensor", "error", ""),
			keyed("t", devices.CapSensor, "sensor", "cleaning_time", ""),
			keyed("a", devices.CapSensor, "sensor", "cleaned_area", ""),
			keyed("l", devices.CapButton, "button", "locate", ""),
			keyed("s", devices.CapSelect, "select", "suction", ""),
			keyed("w", devices.CapSelect, "select", "water_volume", ""),
		}, 5},
		{"with rooms: two per row and a key", rooms, nil, 5},
		{"everything: three choices, five rooms, error line, further functions", `{"rooms":[{"id":"1","name":"a"},{"id":"2","name":"b"},{"id":"3","name":"c"},{"id":"4","name":"d"},{"id":"5","name":"e"}]}`, []devices.CapabilityView{
			keyed("b", devices.CapSensor, "battery", "battery", ""),
			keyed("e", devices.CapSensor, "sensor", "error", ""),
			keyed("t", devices.CapSensor, "sensor", "cleaning_time", ""),
			keyed("l", devices.CapButton, "button", "locate", ""),
			keyed("s", devices.CapSelect, "select", "suction", ""),
			keyed("w", devices.CapSelect, "select", "water_volume", ""),
			keyed("m", devices.CapSelect, "select", "cleaning_mode", ""),
			keyed("x", devices.CapSensor, "sensor", "main_brush_life", ""),
		}, 10},
		{"a simple robot: battery and suction", ``, []devices.CapabilityView{
			keyed("b", devices.CapSensor, "battery", "battery", ""),
			keyed("s", devices.CapSelect, "select", "suction", ""),
		}, 4},
		{"further functions add a key", ``, []devices.CapabilityView{keyed("x", devices.CapSensor, "sensor", "firmware", "")}, 3},
	}
	for _, c := range cases {
		v := vacCap(c.attrs)
		d := devView("d1", "Saugroboter", nil, append([]devices.CapabilityView{v}, c.extra...)...)
		g := generatedFor("home", d, v)
		if g.typ != "vacuum" {
			t.Fatalf("%s: type %q", c.name, g.typ)
		}
		for _, ff := range []FormFactor{FFPhone, FFTablet, FFDesktop} {
			wantW := 4
			if ff == FFTablet {
				wantW = 8
			}
			if sz := g.size.of(ff); sz.W != wantW || sz.H != c.wantH {
				t.Errorf("%s (%s): got %dx%d want %dx%d", c.name, ff, sz.W, sz.H, wantW, c.wantH)
			}
		}
	}
}

// The height never depends on what the robot reports now.
func TestVacuumSizeIgnoresTheState(t *testing.T) {
	v := vacCap(``)
	d := devView("d1", "R", nil, v, keyed("b", devices.CapSensor, "battery", "battery", ""))
	want := vacuumSize(d, v)
	for _, state := range []string{`{"state":"docked"}`, `{"state":"cleaning"}`, `{"state":"error"}`} {
		v.State.Reported = json.RawMessage(state)
		if got := vacuumSize(d, v); got != want {
			t.Errorf("%s: %v, want %v", state, got, want)
		}
	}
}

func TestVacuumSizeIsCapped(t *testing.T) {
	var rooms []map[string]string
	for i := 0; i < 64; i++ {
		rooms = append(rooms, map[string]string{"id": string(rune('a' + i%26)), "name": "Raum"})
	}
	b, _ := json.Marshal(map[string]any{"rooms": rooms})
	v := vacCap(string(b))
	d := devView("d1", "R", nil, v)
	if sz := vacuumSize(d, v); sz.H != maxMediaRows {
		t.Errorf("got %d rows, want the cap of %d", sz.H, maxMediaRows)
	}
}

func TestVacuumSpecAllowsTheCard(t *testing.T) {
	s, ok := BuiltinCatalog().Lookup("vacuum")
	if !ok || s.Binding != BindCapability {
		t.Fatalf("vacuum spec: %+v ok=%v", s, ok)
	}
	if s.MinH > 1 || s.MaxH < maxMediaRows || s.MaxW < 8 {
		t.Errorf("vacuum spec too small for the card: %+v", s)
	}
}
