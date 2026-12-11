package dashboards

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"smarthome/internal/devices"
	"smarthome/internal/policy"
)

// widgetRefs lists per section what each widget refers to: its capability, or
// "dev:<id>" for a widget bound to a device (device_values).
func widgetRefs(l LayoutV2) [][]string {
	out := [][]string{}
	for _, s := range l.Tabs[0].Sections {
		refs := []string{}
		for _, w := range s.Widgets {
			if w.CapabilityID != "" {
				refs = append(refs, w.CapabilityID)
			} else {
				refs = append(refs, "dev:"+w.DeviceID)
			}
		}
		out = append(out, refs)
	}
	return out
}

func sectionAreas(l LayoutV2) []string {
	var out []string
	for _, s := range l.Tabs[0].Sections {
		out = append(out, s.AreaID)
	}
	return out
}

var lvl = policy.LevelControl

func sensorDev(id, name string, area *devices.Area, display ...devices.DisplayType) devices.DeviceView {
	var caps []devices.CapabilityView
	for _, d := range display {
		caps = append(caps, capView(id+"-"+string(d), string(d), devices.CapSensor, d, lvl))
	}
	return devView(id, name, area, caps...)
}

func heaterDev(id, name string, area *devices.Area) devices.DeviceView {
	return devView(id, name, area, capView(id+"-c", "Heizung", devices.CapClimate, "climate", lvl))
}

// Rooms with a heating come first, then the others, no room last; each group
// keeps floor and name order. The Raumklima template only.
func TestGenerateClimateRoomsWithHeatingFirst(t *testing.T) {
	eg := &devices.Floor{ID: "eg", Name: "EG", Level: 0}
	og := &devices.Floor{ID: "og", Name: "OG", Level: 1}
	bad := &devices.Area{ID: "bad", Name: "Badezimmer", Floor: eg}
	kueche := &devices.Area{ID: "kueche", Name: "Küche", Floor: eg}
	schlaf := &devices.Area{ID: "schlaf", Name: "Schlafzimmer", Floor: og}
	wohn := &devices.Area{ID: "wohn", Name: "Wohnzimmer", Floor: og}
	vis := []devices.DeviceView{
		sensorDev("s-flur", "Flursensor", nil, "temperature"),
		sensorDev("s-bad", "Bad Sensor", bad, "temperature"),
		sensorDev("s-kue", "Küchen Sensor", kueche, "temperature"),
		heaterDev("h-wohn", "Wohnzimmer Heizung", wohn),
		heaterDev("h-schlaf", "Schlafzimmer Heizung", schlaf),
		devView("h-rad", "Heizkoerper Flur", nil, capView("rad", "r", devices.CapSwitch, "heating", lvl)),
	}
	l := Generate("climate", vis, nil, FFDesktop)
	// heated rooms: OG rooms by name; then Bad, Küche (EG, unheated); then no room (it has a radiator, but "no room" stays last)
	if got, want := sectionAreas(l), []string{"schlaf", "wohn", "bad", "kueche", ""}; !reflect.DeepEqual(got, want) {
		t.Fatalf("rooms %v want %v", got, want)
	}
	if got := widgetRefs(l)[4]; !reflect.DeepEqual(got, []string{"rad", "dev:s-flur"}) {
		t.Errorf("no room: %v (radiator first)", got)
	}

	// other templates keep their order: floors first, no heating priority
	light := func(id, name string, a *devices.Area) devices.DeviceView {
		return devView(id, name, a, capView(id+"-l", "l", devices.CapLight, "light", lvl))
	}
	vl := []devices.DeviceView{light("l1", "A", bad), light("l2", "B", schlaf), light("l3", "C", kueche)}
	if got, want := sectionAreas(Generate("lighting", vl, nil, FFDesktop)), []string{"bad", "kueche", "schlaf"}; !reflect.DeepEqual(got, want) {
		t.Errorf("lighting %v want %v", got, want)
	}
}

// In a room the heating comes first, then the device cards, each by name.
func TestGenerateClimateHeatingFirstInRoom(t *testing.T) {
	room := &devices.Area{ID: "r", Name: "Bad"}
	vis := []devices.DeviceView{
		sensorDev("d-a", "Anwesenheit", room, "temperature", "humidity"),
		heaterDev("d-z", "Zonen Heizung", room),
		sensorDev("d-b", "Boden", room, "temperature"),
		heaterDev("d-h", "Handtuch Heizung", room),
		devView("d-fan", "Abluft", room, capView("fan", "f", devices.CapFan, "fan", lvl)),
	}
	got := widgetRefs(Generate("climate", vis, nil, FFDesktop))
	want := [][]string{{"d-h-c", "d-z-c", "fan", "dev:d-a", "dev:d-b"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v want %v", got, want)
	}
}

// One device_values card per device with the values the viewer sees; a device
// without any gets none; hidden capabilities do not count.
func TestGenerateClimateDeviceValuesOnlyVisible(t *testing.T) {
	room := &devices.Area{ID: "r", Name: "Bad"}
	hidden := capView("d1-hum", "hum", devices.CapSensor, "humidity", policy.LevelNone)
	vis := []devices.DeviceView{
		devView("d1", "Sensor", room, capView("d1-temp", "temp", devices.CapSensor, "temperature", policy.LevelView), hidden),
		devView("d2", "Nur versteckt", room, capView("d2-temp", "temp", devices.CapSensor, "temperature", policy.LevelNone)),
		devView("d3", "Batterie", room, capView("d3-b", "bat", devices.CapSensor, "battery", lvl)),
	}
	l := Generate("climate", vis, nil, FFDesktop)
	if got, want := widgetRefs(l), [][]string{{"dev:d1"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
	w := l.Tabs[0].Sections[0].Widgets[0]
	if w.Type != "device_values" || w.CapabilityID != "" || w.W != 3 || w.H != 1 {
		t.Errorf("widget %+v", w)
	}
	var cfg struct {
		DisplayTypes []string `json:"display_types"`
	}
	if err := json.Unmarshal(w.Config, &cfg); err != nil || !reflect.DeepEqual(cfg.DisplayTypes, []string{"temperature", "humidity", "air_quality"}) {
		t.Errorf("config %s (%v)", w.Config, err)
	}
	// the hidden humidity does not count: one value, so the narrow card
	if err := Validate(l, 12, BuiltinCatalog(), noRefs{}); err != nil {
		t.Error(err)
	}
}

func TestDeviceValuesSizeFollowsTheRoomNeeded(t *testing.T) {
	zuhause := []string{"Temperatur", "Gefühlte Temperatur", "Luftfeuchte", "Höchsttemperatur heute", "Tiefsttemperatur heute"}
	longName := "Ein sehr langer Gerätename eines Sensors im Badezimmer"
	cases := []struct {
		what   string
		name   string
		labels []string
		want   map[FormFactor]Size
	}{
		// real labels need ten columns on the desktop; the tablet (8) cannot take them in one row: two rows
		{"Zuhause", "Zuhause", zuhause, map[FormFactor]Size{FFDesktop: {10, 1}, FFTablet: {8, 2}, FFPhone: {4, 2}}},
		{"drei Werte", "Sensor", []string{"Temperatur", "Luftfeuchte", "Druck"}, map[FormFactor]Size{FFDesktop: {5, 1}, FFTablet: {6, 1}, FFPhone: {4, 2}}},
		{"langer Name", longName, []string{"Temperatur"}, map[FormFactor]Size{FFDesktop: {7, 1}, FFTablet: {7, 1}, FFPhone: {4, 1}}},
		{"Anwesenheit", "AnwesenheitsSensor Badezimmer", []string{"Temperatur", "Luftfeuchte"}, map[FormFactor]Size{FFDesktop: {4, 1}, FFTablet: {4, 1}, FFPhone: {4, 1}}},
		{"klein", "X", []string{""}, map[FormFactor]Size{FFDesktop: {3, 1}, FFTablet: {3, 1}, FFPhone: {4, 1}}},
	}
	for _, c := range cases {
		for ff, want := range c.want {
			if got := deviceValuesSize(c.name, c.labels, ff); got != want {
				t.Errorf("%s %s: got %v want %v", c.what, ff, got, want)
			}
		}
	}
	// never narrower than 3, never wider than the grid
	for n := 1; n <= 12; n++ {
		labels := make([]string, n)
		for _, ff := range []FormFactor{FFPhone, FFTablet, FFDesktop} {
			sz := deviceValuesSize("", labels, ff)
			if sz.W < 3 || sz.W > Columns(ff) || sz.H < 1 || sz.H > 2 {
				t.Errorf("%d values %s: %v", n, ff, sz)
			}
		}
	}
}

// Sizes of the generated cards per form factor, from 1 to 5 values and the heating.
func TestGenerateClimateSizesPerFormFactor(t *testing.T) {
	room := &devices.Area{ID: "r", Name: "Wohnzimmer"}
	var caps []devices.CapabilityView
	for i := 0; i < 5; i++ {
		caps = append(caps, capView(fmt.Sprintf("w%d", i), fmt.Sprintf("Wert %d", i), devices.CapSensor, "temperature", lvl))
	}
	vis := []devices.DeviceView{
		devView("wetter", "Zuhause", room, caps...),
		heaterDev("h", "Heizung", room),
	}
	want := map[FormFactor]map[string][2]int{
		FFDesktop: {"climate": {5, 1}, "device_values": {8, 1}},
		FFTablet:  {"climate": {8, 1}, "device_values": {8, 2}},
		FFPhone:   {"climate": {4, 2}, "device_values": {4, 2}},
	}
	for ff, byType := range want {
		l := Generate("climate", vis, nil, ff)
		if err := Validate(l, Columns(ff), BuiltinCatalog(), noRefs{}); err != nil {
			t.Errorf("%s: %v", ff, err)
		}
		for _, w := range l.Tabs[0].Sections[0].Widgets {
			if got := [2]int{w.W, w.H}; got != byType[w.Type] {
				t.Errorf("%s %s: got %v want %v", ff, w.Type, got, byType[w.Type])
			}
			if w.X == nil || w.Y == nil || *w.X+w.W > Columns(ff) {
				t.Errorf("%s %s outside the grid: %+v", ff, w.Type, w)
			}
		}
	}
}

// The heating tile gets a flame and the orange heating colour; the other
// templates and plain tiles are left alone.
func TestGenerateClimateHeatingConfig(t *testing.T) {
	room := &devices.Area{ID: "r", Name: "Bad"}
	l := Generate("climate", []devices.DeviceView{heaterDev("h", "Heizung", room)}, nil, FFDesktop)
	w := l.Tabs[0].Sections[0].Widgets[0]
	var cfg map[string]string
	if w.Type != "climate" || json.Unmarshal(w.Config, &cfg) != nil || cfg["icon"] != "mdi:fire" || cfg["active_color"] != "orange" {
		t.Errorf("heating %+v (%s)", w, w.Config)
	}
	if err := Validate(l, 12, BuiltinCatalog(), noRefs{}); err != nil {
		t.Error(err)
	}
	rad := devView("r", "Heizkoerper", room, capView("rc", "r", devices.CapSwitch, "heating", lvl))
	if w := Generate("climate", []devices.DeviceView{rad}, nil, FFDesktop).Tabs[0].Sections[0].Widgets[0]; w.Type != "tile" || len(w.Config) != 0 {
		t.Errorf("radiator %+v", w)
	}
}

// Everything the generator makes for the Raumklima dashboard places on the grid and validates, per form factor.
func TestGenerateClimateGridAndValidate(t *testing.T) {
	var vis []devices.DeviceView
	for i := 0; i < 6; i++ {
		room := &devices.Area{ID: fmt.Sprintf("r%d", i), Name: fmt.Sprintf("Raum %d", i)}
		vis = append(vis, heaterDev(fmt.Sprintf("h%d", i), "Heizung", room),
			sensorDev(fmt.Sprintf("s%d", i), "Sensor", room, "temperature", "humidity", "air_quality"))
	}
	for _, ff := range []FormFactor{FFPhone, FFTablet, FFDesktop} {
		l := Generate("climate", vis, nil, ff)
		if err := Validate(l, Columns(ff), BuiltinCatalog(), noRefs{}); err != nil {
			t.Errorf("%s: %v", ff, err)
		}
		if len(l.Tabs[0].Sections) != 6 {
			t.Errorf("%s: %d sections", ff, len(l.Tabs[0].Sections))
		}
	}
}

// restrictToVisible keeps a device card while the viewer sees the device and drops it when not.
func TestRestrictKeepsDeviceValuesOfVisibleDevices(t *testing.T) {
	room := &devices.Area{ID: "r", Name: "Bad"}
	vis := []devices.DeviceView{sensorDev("d1", "Sensor", room, "temperature")}
	l := Generate("climate", vis, nil, FFDesktop)
	if got := restrictToVisible(l, vis, BuiltinCatalog()); len(got.Tabs[0].Sections) != 1 || len(got.Tabs[0].Sections[0].Widgets) != 1 {
		t.Errorf("visible: %+v", got.Tabs[0].Sections)
	}
	if got := restrictToVisible(l, nil, BuiltinCatalog()); len(got.Tabs[0].Sections) != 0 {
		t.Errorf("hidden: %+v", got.Tabs[0].Sections)
	}
}
