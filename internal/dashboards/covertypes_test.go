package dashboards

import (
	"reflect"
	"sort"
	"testing"

	"smarthome/internal/devices"
	"smarthome/internal/policy"
)

// A desk (a cover shown as desk) belongs to no template; a garage door or gate
// is security relevant and joins the Sicherheit dashboard; shutters and the
// like belong to the Rollläden dashboard only.
func TestGenerateCoverKinds(t *testing.T) {
	var caps []devices.CapabilityView
	for _, d := range []devices.DisplayType{"cover", "shade", "blind", "curtain", "awning", "window_cover", "desk", "garage", "gate"} {
		caps = append(caps, capView(string(d), string(d), devices.CapCover, d, policy.LevelControl))
	}
	vis := []devices.DeviceView{devView("d", "Dev", nil, caps...)}
	for _, tpl := range []string{"lighting", "media", "climate", "security", "covers"} {
		var got []string
		for _, ids := range widgetIDs(Generate(tpl, vis, nil, FFTablet)) {
			got = append(got, ids...)
		}
		sort.Strings(got)
		var want []string
		switch tpl {
		case "security":
			want = []string{"garage", "gate"}
		case "covers":
			want = []string{"awning", "blind", "cover", "curtain", "shade", "window_cover"}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v, want %v", tpl, got, want)
		}
	}
}

// The Rollläden dashboard: covers grouped by room as cover tiles two rows
// high (with the open / stop / close buttons), one chip counts the open ones.
func TestGenerateCoversDashboard(t *testing.T) {
	living := &devices.Area{ID: "a1", Name: "Wohnzimmer"}
	bath := &devices.Area{ID: "a2", Name: "Bad"}
	vis := []devices.DeviceView{
		devView("d1", "Rollladen Süd", living, capView("c1", "Position", devices.CapCover, "shade", policy.LevelControl)),
		devView("d2", "Jalousie", bath, capView("c2", "Position", devices.CapCover, "blind", policy.LevelView)),
		devView("d3", "Lampe", bath, capView("c3", "An", devices.CapSwitch, "light", policy.LevelControl)),
	}
	l := Generate("covers", vis, nil, FFDesktop)
	if len(l.Tabs[0].Sections) != 2 {
		t.Fatalf("sections %+v", l.Tabs[0].Sections)
	}
	for i, area := range []string{"Bad", "Wohnzimmer"} { // by room name
		s := l.Tabs[0].Sections[i]
		if s.Title != area || len(s.Widgets) != 1 || s.Widgets[0].Type != "cover" || s.Widgets[0].W != 3 || s.Widgets[0].H != 2 {
			t.Errorf("section %d: %+v", i, s)
		}
	}
	if !l.Tabs[0].Sections[0].Widgets[0].ReadOnly || l.Tabs[0].Sections[1].Widgets[0].ReadOnly {
		t.Error("read only follows the level")
	}
	sub := l.Tabs[0].Subheader
	if len(sub) != 1 || sub[0].Type != "info_count" || string(sub[0].Config) != `{"display_type":"cover"}` {
		t.Errorf("subheader %+v", sub)
	}
	// Without a cover: nothing, no chip.
	empty := Generate("covers", vis[2:], nil, FFPhone)
	if len(empty.Tabs[0].Sections) != 0 || len(empty.Tabs[0].Subheader) != 0 {
		t.Errorf("no covers: %+v", empty.Tabs[0])
	}
}
