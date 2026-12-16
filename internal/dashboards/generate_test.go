package dashboards

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"testing"

	"smarthome/internal/devices"
	"smarthome/internal/policy"
)

func widgetIDs(l LayoutV2) [][]string {
	out := [][]string{}
	for _, s := range l.Tabs[0].Sections {
		ids := []string{}
		for _, w := range s.Widgets {
			ids = append(ids, w.CapabilityID)
		}
		out = append(out, ids)
	}
	return out
}

func TestGenerateLightingIncludesOutletDisplayedAsLight(t *testing.T) {
	room := &devices.Area{ID: "a1", Name: "Wohnzimmer"}
	vis := []devices.DeviceView{
		devView("d1", "Lampe", room, capView("c-light", "Licht", devices.CapLight, "light", policy.LevelControl)),
		devView("d2", "Stecker Stehlampe", room, capView("c-plug-light", "Schalter", devices.CapSwitch, "light", policy.LevelControl)),
		devView("d3", "Stecker Kaffee", room, capView("c-plug", "Schalter", devices.CapSwitch, "outlet", policy.LevelControl)),
		devView("d4", "Fernseher", room, capView("c-media", "Player", devices.CapMediaPlayer, "media_player", policy.LevelControl)),
	}
	grp := devView("g1", "Alle Lichter", nil, capView("c-group", "Gruppe", devices.CapLight, "light", policy.LevelControl))
	grp.IsGroup = true
	vis = append(vis, grp)

	l := Generate("lighting", vis, nil, FFDesktop)
	want := [][]string{{"c-light", "c-plug-light"}, {"c-group"}}
	if got := widgetIDs(l); !reflect.DeepEqual(got, want) {
		t.Fatalf("lighting: got %v want %v", got, want)
	}
	if l.Tabs[0].Sections[1].Widgets[0].Type != "group" || l.Tabs[0].Sections[0].Widgets[0].Type != "light" {
		t.Errorf("widget kinds: %+v", l)
	}
	if got := widgetIDs(Generate("media", vis, nil, FFDesktop)); !reflect.DeepEqual(got, [][]string{{"c-media"}}) {
		t.Errorf("media: %v", got)
	}
}

// A contact group (windows, doors) repeats its members: the generated
// Sicherheit dashboard is the same with or without it.
func TestGenerateSecurityIgnoresContactGroups(t *testing.T) {
	room := &devices.Area{ID: "a1", Name: "Wohnzimmer"}
	vis := []devices.DeviceView{
		devView("d1", "Fenster", room, capView("c-win", "Kontakt", devices.CapBinarySensor, "window", policy.LevelView)),
		devView("d2", "Tür", room, capView("c-door", "Kontakt", devices.CapBinarySensor, "door", policy.LevelView)),
	}
	grp := devView("g1", "Alle Fenster", nil, capView("c-group", "Gruppe", devices.CapBinarySensor, "window", policy.LevelView))
	grp.IsGroup = true
	for _, ff := range []FormFactor{FFPhone, FFDesktop} {
		without := Generate("security", vis, nil, ff)
		with := Generate("security", append(append([]devices.DeviceView{}, vis...), grp), nil, ff)
		if !reflect.DeepEqual(with, without) {
			t.Errorf("%s: a contact group changed the Sicherheit dashboard: %v vs %v", ff, widgetIDs(with), widgetIDs(without))
		}
	}
}

func TestGenerateTemplateMapping(t *testing.T) {
	var caps []devices.CapabilityView
	add := func(id string, typ devices.CapType, disp devices.DisplayType) {
		caps = append(caps, capView(id, id, typ, disp, policy.LevelView))
	}
	add("lock", devices.CapLock, "lock")
	add("alarm", devices.CapAlarm, "alarm")
	add("camera", devices.CapCamera, "camera")
	add("door", devices.CapBinarySensor, "door")
	add("window", devices.CapBinarySensor, "window")
	add("motion", devices.CapBinarySensor, "motion")
	add("water", devices.CapBinarySensor, "water")
	add("plain-bin", devices.CapBinarySensor, "binary_sensor")
	add("climate", devices.CapClimate, "climate")
	add("fan", devices.CapFan, "fan")
	add("temp", devices.CapSensor, "temperature")
	add("hum", devices.CapSensor, "humidity")
	add("air", devices.CapSensor, "air_quality")
	add("heat", devices.CapSwitch, "heating")
	add("battery", devices.CapSensor, "battery")
	add("cover", devices.CapCover, "cover")
	vis := []devices.DeviceView{devView("d", "Dev", nil, caps...)}
	flat := func(tpl string) []string {
		var out []string
		for _, ids := range widgetIDs(Generate(tpl, vis, nil, FFTablet)) {
			out = append(out, ids...)
		}
		sort.Strings(out) // within one device: capability order, not under test
		return out
	}
	if got, want := flat("security"), []string{"alarm", "camera", "door", "lock", "motion", "water", "window"}; !reflect.DeepEqual(got, want) {
		t.Errorf("security %v", got)
	}
	// The measured values (temp, hum, air) of a device share one device_values card (no capability of its own).
	if got, want := flat("climate"), []string{"", "climate", "fan", "heat"}; !reflect.DeepEqual(got, want) {
		t.Errorf("climate %v", got)
	}
	if got := widgetRefs(Generate("climate", vis, nil, FFTablet))[0]; !reflect.DeepEqual(got, []string{"climate", "heat", "fan", "dev:d"}) {
		t.Errorf("climate order %v", got)
	}
	if got := flat("energy"); len(got) != 0 {
		t.Errorf("energy %v", got)
	}
	h := Generate("health", vis, nil, FFTablet)
	if len(h.Tabs[0].Sections) != 1 || len(h.Tabs[0].Sections[0].Widgets) != 2 ||
		h.Tabs[0].Sections[0].Widgets[0].Type != "health_list" || h.Tabs[0].Sections[0].Widgets[1].Type != "battery_list" {
		t.Errorf("health %+v", h)
	}
}

func TestGenerateHidesInvisibleAndMarksReadOnly(t *testing.T) {
	// Generate only knows the visible views: a capability that is not in the
	// input (no view right) can never appear.
	vis := []devices.DeviceView{
		devView("d1", "A", nil,
			capView("ro", "ro", devices.CapLight, "light", policy.LevelView),
			capView("rw", "rw", devices.CapLight, "light", policy.LevelControl)),
	}
	l := Generate("lighting", vis, nil, FFPhone)
	if got := widgetIDs(l); !reflect.DeepEqual(got, [][]string{{"ro", "rw"}}) {
		t.Fatalf("%v", got)
	}
	if !l.Tabs[0].Sections[0].Widgets[0].ReadOnly || l.Tabs[0].Sections[0].Widgets[1].ReadOnly {
		t.Errorf("read only flags: %+v", l.Tabs[0].Sections[0].Widgets)
	}
	// Nothing visible: no sections (an empty array, not null).
	if l := Generate("lighting", nil, nil, FFDesktop); l.Tabs[0].Sections == nil || len(l.Tabs[0].Sections) != 0 {
		t.Errorf("empty: %#v", l.Tabs[0].Sections)
	}
}

func TestGenerateSectionOrder(t *testing.T) {
	// Rooms by floor (level), then name; the old position orders nothing.
	ground := &devices.Floor{ID: "eg", Name: "Erdgeschoss", Level: 0}
	upper := &devices.Floor{ID: "og", Name: "Obergeschoss", Level: 1}
	kitchen := &devices.Area{ID: "k", Name: "Küche", Position: 0, Floor: ground}
	living := &devices.Area{ID: "w", Name: "Wohnzimmer", Position: 9, Floor: ground}
	bath := &devices.Area{ID: "b", Name: "Bad", Position: 1, Floor: upper}
	light := func(id string) devices.CapabilityView {
		return capView(id, id, devices.CapLight, "light", policy.LevelControl)
	}
	vis := []devices.DeviceView{
		devView("d0", "Flurlicht", nil, light("c-hall")),
		devView("d1", "Zeta", kitchen, light("c-zeta")),
		devView("d2", "alpha", kitchen, light("c-alpha")),
		devView("d3", "Stehlampe", living, light("c-stand")),
		devView("d4", "Spiegel", bath, light("c-mirror")),
	}
	l := Generate("lighting", vis, nil, FFDesktop)
	var areas []string
	for _, s := range l.Tabs[0].Sections {
		areas = append(areas, s.AreaID)
	}
	if !reflect.DeepEqual(areas, []string{"k", "w", "b", ""}) {
		t.Fatalf("section order %v", areas)
	}
	if l.Tabs[0].Sections[0].Title != "Küche" || l.Tabs[0].Sections[3].Title != "" {
		t.Errorf("titles %+v", l.Tabs[0].Sections)
	}
	if got := widgetIDs(l)[0]; !reflect.DeepEqual(got, []string{"c-alpha", "c-zeta"}) {
		t.Errorf("widgets by device name: %v", got)
	}
}

func TestLayoutFallbackOrder(t *testing.T) {
	if !reflect.DeepEqual(FallbackOrder(FFPhone), []FormFactor{FFPhone, FFTablet, FFDesktop}) ||
		!reflect.DeepEqual(FallbackOrder(FFTablet), []FormFactor{FFTablet, FFDesktop}) ||
		!reflect.DeepEqual(FallbackOrder(FFDesktop), []FormFactor{FFDesktop, FFTablet, FFPhone}) {
		t.Fatal("fallback order")
	}
	f := newFixture(t)
	ctx := context.Background()
	d := f.dash("Eigenes")
	mk := func(title string) LayoutV2 {
		return singleTab(false, []SectionV2{{ID: "s1", Title: title, Widgets: []WidgetV2{}}})
	}
	title := func(ff FormFactor) string {
		l, ok, err := f.svc.StoredLayout(ctx, d.ID, ff)
		if err != nil || !ok {
			t.Fatalf("%s: %v %v", ff, ok, err)
		}
		return l.Layout.Tabs[0].Sections[0].Title
	}
	set := func(ff FormFactor, title string) {
		t.Helper()
		if _, err := f.svc.SetLayout(ctx, d.ID, ff, 0, mk(title), noRefs{}); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok, _ := f.svc.StoredLayout(ctx, d.ID, FFPhone); ok {
		t.Fatal("no layouts yet")
	}
	set(FFPhone, "phone")
	if title(FFPhone) != "phone" || title(FFDesktop) != "phone" {
		t.Fatal("only phone: desktop falls back through tablet to phone")
	}
	if _, ok, _ := f.svc.StoredLayout(ctx, d.ID, FFTablet); ok {
		t.Fatal("tablet never falls back to the smaller phone layout")
	}
	set(FFTablet, "tablet")
	if title(FFPhone) != "phone" || title(FFTablet) != "tablet" || title(FFDesktop) != "tablet" {
		t.Fatal("phone+tablet")
	}
	set(FFDesktop, "desktop")
	if title(FFDesktop) != "desktop" {
		t.Fatal("desktop")
	}
	// Phone missing: tablet before desktop.
	if _, err := f.db.Exec(`DELETE FROM dashboard_layouts WHERE form_factor = 'phone'`); err != nil {
		t.Fatal(err)
	}
	if title(FFPhone) != "tablet" {
		t.Fatal("phone falls back to tablet first")
	}
}

func TestLayoutForCustomDashboard(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	d := f.dash("Eigenes")
	vis := []devices.DeviceView{devView("d1", "A", nil, capView("c1", "c1", devices.CapLight, "light", policy.LevelView))}
	// No stored layout: empty.
	v, err := f.svc.LayoutFor(ctx, d, vis, nil, FFDesktop)
	if err != nil || v.Layout.Version != 3 || len(v.Layout.Tabs[0].Sections) != 0 || v.Revision != 0 || v.InheritedFrom != "" {
		t.Fatalf("%+v %v", v, err)
	}
	// Stored widgets pointing at capabilities the viewer cannot see are dropped; read-only follows the level.
	stored := singleTab(false, []SectionV2{{ID: "s1", Widgets: []WidgetV2{
		{ID: "w1", Type: "tile", W: 2, H: 1, CapabilityID: "c1"},
		{ID: "w2", Type: "tile", W: 2, H: 1, CapabilityID: "hidden"},
		{ID: "w3", Type: "text", W: 2, H: 1}}}})
	if _, err := f.svc.SetLayout(ctx, d.ID, FFDesktop, 0, stored, noRefs{}); err != nil {
		t.Fatal(err)
	}
	v, err = f.svc.LayoutFor(ctx, d, vis, nil, FFDesktop)
	if err != nil {
		t.Fatal(err)
	}
	w := v.Layout.Tabs[0].Sections[0].Widgets
	if len(w) != 2 || w[0].CapabilityID != "c1" || !w[0].ReadOnly || w[1].Type != "text" || w[1].X == nil || v.Revision != 1 {
		t.Fatalf("%+v rev %d", w, v.Revision)
	}
	// Phone reads the desktop layout? No: phone falls back phone -> tablet -> desktop.
	v, err = f.svc.LayoutFor(ctx, d, vis, nil, FFPhone)
	if err != nil || v.InheritedFrom != FFDesktop || v.Revision != 0 {
		t.Fatalf("inherited %+v %v", v, err)
	}
	// A template dashboard is generated, never read from storage.
	tpl := Dashboard{ID: d.ID, Template: "lighting"}
	v, err = f.svc.LayoutFor(ctx, tpl, vis, nil, FFDesktop)
	if err != nil || len(v.Layout.Tabs[0].Sections) != 1 || v.Layout.Tabs[0].Sections[0].Widgets[0].CapabilityID != "c1" ||
		v.Layout.Tabs[0].Sections[0].Widgets[0].X == nil {
		t.Fatalf("%+v %v", v, err)
	}
}

// TestRestrictToVisibleDeviceOnlyWidget: a stored widget that names a device
// (with or without capability) the viewer cannot see is dropped, so the
// device ID does not leak; a visible device's widget of a device-bound type
// stays; a capability-bound widget with only a device is dropped (nothing to
// show); an area widget needs a visible area.
func TestRestrictToVisibleDeviceOnlyWidget(t *testing.T) {
	room := &devices.Area{ID: "a1", Name: "Raum"}
	vis := []devices.DeviceView{devView("d1", "A", room, capView("c1", "c1", devices.CapLight, "light", policy.LevelControl))}
	stored := singleTab(false, []SectionV2{{ID: "s", Widgets: []WidgetV2{
		{ID: "1", Type: "group", DeviceID: "d1"},
		{ID: "2", Type: "group", DeviceID: "hidden"},
		{ID: "3", Type: "tile", CapabilityID: "c1", DeviceID: "hidden"},
		{ID: "4", Type: "tile", DeviceID: "d1"},
		{ID: "5", Type: "area", AreaID: "a1"},
		{ID: "6", Type: "area", AreaID: "elsewhere"},
		{ID: "7", Type: "text"}}}})
	var got []string
	for _, w := range restrictToVisible(stored, vis, BuiltinCatalog()).Tabs[0].Sections[0].Widgets {
		got = append(got, w.ID)
	}
	if !reflect.DeepEqual(got, []string{"1", "5", "7"}) {
		t.Fatalf("%v", got)
	}
}

// TestRestrictClearsInvisibleAreas: names of areas the viewer cannot see do
// not reach the viewer through section titles or widget area ids.
func TestRestrictClearsInvisibleAreas(t *testing.T) {
	room := &devices.Area{ID: "a1", Name: "Sichtbar"}
	vis := []devices.DeviceView{devView("d1", "A", room, capView("c1", "c1", devices.CapLight, "light", policy.LevelControl))}
	stored := singleTab(false, []SectionV2{
		{ID: "s1", Title: "Sichtbar", AreaID: "a1", Widgets: []WidgetV2{{ID: "1", Type: "tile", CapabilityID: "c1", AreaID: "secret"}}},
		{ID: "s2", Title: "Geheimraum", AreaID: "secret", Widgets: []WidgetV2{{ID: "2", Type: "text"}}},
		{ID: "s3", Title: "Geheim leer", AreaID: "secret", Widgets: []WidgetV2{{ID: "3", Type: "tile", CapabilityID: "hidden"}}},
	})
	got := restrictToVisible(stored, vis, BuiltinCatalog()).Tabs[0].Sections
	if len(got) != 2 || got[0].Title != "Sichtbar" || got[0].AreaID != "a1" || got[0].Widgets[0].AreaID != "" ||
		got[1].ID != "s2" || got[1].Title != "" || got[1].AreaID != "" {
		t.Fatalf("%+v", got)
	}
}

func TestRestrictKeepsExtraAreas(t *testing.T) {
	stored := singleTab(false, []SectionV2{{ID: "s1", Title: "Leer", AreaID: "empty", Widgets: []WidgetV2{{ID: "1", Type: "text", AreaID: "empty"}}},
		{ID: "s2", Title: "Noch leerer", AreaID: "empty"}})
	got := restrictToVisible(stored, nil, BuiltinCatalog(), "empty").Tabs[0].Sections
	if len(got) != 2 || got[0].Title != "Leer" || got[0].AreaID != "empty" || got[0].Widgets[0].AreaID != "empty" || got[1].Title != "Noch leerer" {
		t.Fatalf("%+v", got)
	}
}

func genAllCaps() []devices.DeviceView {
	room := &devices.Area{ID: "a1", Name: "Wohnzimmer"}
	mk := func(id string, typ devices.CapType, disp devices.DisplayType) devices.CapabilityView {
		return capView(id, id, typ, disp, policy.LevelControl)
	}
	return []devices.DeviceView{
		devView("d1", "Alles", room,
			mk("light", devices.CapLight, "light"), mk("lock", devices.CapLock, "lock"),
			mk("camera", devices.CapCamera, "camera"), mk("door", devices.CapBinarySensor, "door"),
			mk("climate", devices.CapClimate, "climate"), mk("temp", devices.CapSensor, "temperature"),
			mk("hum", devices.CapSensor, "humidity"), mk("media", devices.CapMediaPlayer, "media_player")),
	}
}

func TestGenerateValidAndFitsEveryTemplateAndFormFactor(t *testing.T) {
	vis := genAllCaps()
	for _, tpl := range []string{"lighting", "media", "security", "climate", "health"} {
		for _, ff := range []FormFactor{FFPhone, FFTablet, FFDesktop} {
			l := Generate(tpl, vis, nil, ff)
			if len(l.Tabs[0].Sections) == 0 {
				t.Fatalf("%s/%s: empty", tpl, ff)
			}
			if err := Validate(l, Columns(ff), BuiltinCatalog(), noRefs{}); err != nil {
				t.Errorf("%s/%s: %v", tpl, ff, err)
			}
			for _, s := range l.Tabs[0].Sections {
				for _, w := range s.Widgets {
					if w.X == nil || w.Y == nil || *w.X+w.W > Columns(ff) {
						t.Errorf("%s/%s: %s outside grid: %+v", tpl, ff, w.ID, w)
					}
				}
			}
		}
	}
}

func TestGenerateSizesPerFormFactor(t *testing.T) {
	vis := genAllCaps()
	size := func(tpl string, ff FormFactor, typ string) [2]int {
		for _, s := range Generate(tpl, vis, nil, ff).Tabs[0].Sections {
			for _, w := range s.Widgets {
				if w.Type == typ {
					return [2]int{w.W, w.H}
				}
			}
		}
		t.Fatalf("%s/%s: no %s", tpl, ff, typ)
		return [2]int{}
	}
	cases := []struct {
		tpl, typ string
		want     map[FormFactor][2]int
	}{
		{"lighting", "light", map[FormFactor][2]int{FFPhone: {2, 1}, FFTablet: {2, 1}, FFDesktop: {3, 1}}},
		{"climate", "climate", map[FormFactor][2]int{FFPhone: {4, 2}, FFTablet: {8, 1}, FFDesktop: {5, 1}}},
		{"climate", "device_values", map[FormFactor][2]int{FFPhone: {4, 1}, FFTablet: {4, 1}, FFDesktop: {4, 1}}},
		{"security", "lock", map[FormFactor][2]int{FFPhone: {2, 1}, FFTablet: {2, 1}, FFDesktop: {3, 1}}},
		{"security", "camera", map[FormFactor][2]int{FFPhone: {4, 2}, FFTablet: {4, 3}, FFDesktop: {6, 3}}},
		{"security", "tile", map[FormFactor][2]int{FFPhone: {2, 1}, FFTablet: {2, 1}, FFDesktop: {3, 1}}},
		{"media", "media", map[FormFactor][2]int{FFPhone: {4, 4}, FFTablet: {8, 4}, FFDesktop: {4, 4}}}, // a player without keys: now playing, transport, volume
		{"health", "health_list", map[FormFactor][2]int{FFPhone: {4, 4}, FFTablet: {8, 4}, FFDesktop: {6, 4}}},
		{"health", "battery_list", map[FormFactor][2]int{FFPhone: {4, 4}, FFTablet: {8, 4}, FFDesktop: {6, 4}}},
	}
	for _, c := range cases {
		for ff, want := range c.want {
			if got := size(c.tpl, ff, c.typ); got != want {
				t.Errorf("%s %s %s: got %v want %v", c.tpl, c.typ, ff, got, want)
			}
		}
	}
}

func TestGenerateClimateGroupsByArea(t *testing.T) {
	ground := &devices.Floor{ID: "eg", Name: "EG"}
	living := &devices.Area{ID: "w", Name: "Wohnzimmer", Floor: ground}
	bed := &devices.Area{ID: "b", Name: "Schlafzimmer"} // without floor: after the floors
	lvl := policy.LevelControl
	vis := []devices.DeviceView{
		devView("d1", "Thermostat Bett", bed, capView("c-bed", "t", devices.CapClimate, "climate", lvl)),
		devView("d2", "Thermostat Wohn", living, capView("c-liv", "t", devices.CapClimate, "climate", lvl)),
		devView("d3", "Sensor Wohn", living, capView("c-temp", "t", devices.CapSensor, "temperature", lvl),
			capView("c-hum", "h", devices.CapSensor, "humidity", lvl)),
		devView("d4", "Flur", nil, capView("c-air", "a", devices.CapSensor, "air_quality", lvl)),
	}
	l := Generate("climate", vis, nil, FFDesktop)
	if got, want := widgetRefs(l), [][]string{{"c-liv", "dev:d3"}, {"c-bed"}, {"dev:d4"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
	if l.Tabs[0].Sections[0].AreaID != "w" || l.Tabs[0].Sections[1].AreaID != "b" || l.Tabs[0].Sections[2].AreaID != "" {
		t.Errorf("areas %+v", l.Tabs[0].Sections)
	}
	for _, s := range l.Tabs[0].Sections {
		for _, w := range s.Widgets {
			if w.Type == "area" {
				t.Errorf("no area widget expected: %+v", w)
			}
		}
	}
	if err := Validate(l, 12, BuiltinCatalog(), noRefs{}); err != nil {
		t.Fatal(err)
	}
}

func TestGenerateLightsPackDensely(t *testing.T) {
	var vis []devices.DeviceView
	for i := 0; i < 20; i++ {
		id := fmt.Sprintf("l%02d", i)
		vis = append(vis, devView(id, id, nil, capView("c"+id, id, devices.CapLight, "light", policy.LevelControl)))
	}
	for _, c := range []struct {
		ff   FormFactor
		rows int
	}{{FFDesktop, 5}, {FFTablet, 5}, {FFPhone, 10}} {
		l := Generate("lighting", vis, nil, c.ff)
		cols, bottom, cells := Columns(c.ff), 0, 0
		perRow := map[int]int{}
		for _, w := range l.Tabs[0].Sections[0].Widgets {
			bottom = max(bottom, *w.Y+w.H)
			cells += w.W * w.H
			perRow[*w.Y] += w.W
		}
		if bottom > c.rows {
			t.Errorf("%s: %d rows, want at most %d", c.ff, bottom, c.rows)
		}
		if density := float64(cells) / float64(bottom*cols); density < 0.8 {
			t.Errorf("%s: density %.2f", c.ff, density)
		}
		for y := 0; y < bottom-1; y++ { // every row but the last is full
			if perRow[y] < cols-1 {
				t.Errorf("%s: row %d holds %d of %d cells", c.ff, y, perRow[y], cols)
			}
		}
	}
}

func TestConvertStoresPerFormFactorLayouts(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	tpl, err := f.svc.Create(ctx, NewDashboard{Title: "Klima", Template: "security"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Convert(ctx, tpl.ID, genAllCaps(), nil); err != nil {
		t.Fatal(err)
	}
	for ff, wantW := range map[FormFactor]int{FFPhone: 4, FFTablet: 4, FFDesktop: 6} {
		st, ok, err := f.svc.StoredLayout(ctx, tpl.ID, ff)
		if err != nil || !ok {
			t.Fatalf("%s: %v %v", ff, ok, err)
		}
		found := false
		for _, w := range st.Layout.Tabs[0].Sections[0].Widgets {
			if w.Type == "camera" {
				found = w.W == wantW
			}
		}
		if !found {
			t.Errorf("%s: camera not %d wide", ff, wantW)
		}
	}
}

func TestGenerateTodo(t *testing.T) {
	lists := []TaskList{{ID: "l-bad", Recurring: true}, {ID: "l-ein"}, {ID: "l-kue", Recurring: true}}
	cfg := func(w WidgetV2) map[string]any {
		var m map[string]any
		if err := json.Unmarshal(w.Config, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	for _, ff := range []FormFactor{FFPhone, FFTablet, FFDesktop} {
		l := Generate(TemplateTodo, nil, lists, ff)
		if err := Validate(l, Columns(ff), BuiltinCatalog(), noRefs{}); err != nil {
			t.Fatalf("%s: %v", ff, err)
		}
		if len(l.Tabs[0].Sections) != 2 {
			t.Fatalf("%s: %d sections", ff, len(l.Tabs[0].Sections))
		}
		// On top the cleaning plan over the lists with recurring tasks.
		chore := l.Tabs[0].Sections[0].Widgets[0]
		if chore.Type != "chore_week" || chore.W != Columns(ff) || !reflect.DeepEqual(cfg(chore)["list_ids"], []any{"l-bad", "l-kue"}) {
			t.Fatalf("%s: chore %+v %s", ff, chore, chore.Config)
		}
		// Then the combined view over all lists, naming none of them.
		s := l.Tabs[0].Sections[1]
		w := s.Widgets[0]
		if s.Title != "" || len(s.Widgets) != 1 || w.Type != "task_list" || cfg(w)["all_lists"] != true || cfg(w)["list_id"] != nil ||
			w.W != Columns(ff) || s.W != w.W {
			t.Fatalf("%s: section %+v %s", ff, s, w.Config)
		}
		if w.X == nil || w.Y == nil {
			t.Fatalf("%s: unplaced %+v", ff, w)
		}
		if l.Fit {
			t.Fatalf("%s: fit with a cleaning plan", ff)
		}
	}
	// Without recurring tasks there is no cleaning plan and the combined
	// view fills the page; without lists nothing.
	for _, ff := range []FormFactor{FFPhone, FFTablet, FFDesktop} {
		one := Generate(TemplateTodo, nil, lists[1:2], ff)
		if len(one.Tabs[0].Sections) != 1 || one.Tabs[0].Sections[0].Widgets[0].Type != "task_list" || !one.Fit {
			t.Fatalf("%s: no recurring: %+v fit=%v", ff, one.Tabs[0].Sections, one.Fit)
		}
		if err := Validate(one, Columns(ff), BuiltinCatalog(), noRefs{}); err != nil {
			t.Fatalf("%s: %v", ff, err)
		}
	}
	if l := Generate(TemplateTodo, nil, nil, FFTablet); l.Tabs[0].Sections == nil || len(l.Tabs[0].Sections) != 0 {
		t.Fatalf("no lists: %+v", l)
	}
}

func TestGenerateCalendarDashboard(t *testing.T) {
	type tile struct {
		typ        string
		x, y, w, h int
		cfg        string
	}
	want := map[FormFactor][]tile{
		// Side by side on the desktop, one above the other on tablets and phones.
		FFDesktop: {{"calendar_agenda", 0, 0, 4, 7, `{"days":14,"follow_selection":true}`}, {"calendar_month", 4, 0, 8, 7, `{"follow_selection":true}`}},
		FFTablet:  {{"calendar_agenda", 0, 0, 8, 4, `{"days":14,"follow_selection":true}`}, {"calendar_month", 0, 4, 8, 7, `{"follow_selection":true}`}},
		FFPhone:   {{"calendar_agenda", 0, 0, 4, 5, `{"days":14,"follow_selection":true}`}, {"calendar_month", 0, 5, 4, 7, `{"follow_selection":true}`}},
	}
	for ff, tiles := range want {
		// Devices and task lists change nothing: the widgets show the viewer's calendars themselves.
		l := Generate(TemplateCalendar, genAllCaps(), []TaskList{{ID: "l1"}}, ff)
		if len(l.Tabs) != 1 || len(l.Tabs[0].Sections) != 1 {
			t.Fatalf("%s: %+v", ff, l)
		}
		sec := l.Tabs[0].Sections[0]
		if sec.Title != "" || sec.AreaID != "" || len(sec.Widgets) != len(tiles) {
			t.Fatalf("%s: section %+v", ff, sec)
		}
		for i, w := range sec.Widgets {
			if w.X == nil || w.Y == nil {
				t.Fatalf("%s: widget %d not placed", ff, i)
			}
			got := tile{w.Type, *w.X, *w.Y, w.W, w.H, string(w.Config)}
			if got != tiles[i] || w.CapabilityID != "" || w.DeviceID != "" {
				t.Errorf("%s: widget %d = %+v, want %+v", ff, i, got, tiles[i])
			}
		}
		if got := subSummary(l); !reflect.DeepEqual(got, []string{"i1:info_calendar_select::", "i2:info_calendar::"}) {
			t.Errorf("%s: subheader %v", ff, got)
		}
		if err := Validate(l, Columns(ff), BuiltinCatalog(), noRefs{}); err != nil {
			t.Errorf("%s: %v", ff, err)
		}
	}
	if tpl, ok := LookupTemplate(TemplateCalendar); !ok || !tpl.Available || tpl.Title != "Kalender" {
		t.Fatalf("template %+v", tpl)
	}
}

func TestConvertRefusesCalendar(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if err := f.svc.EnsureDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	d, err := f.svc.GetBySlug(ctx, "kalender")
	if err != nil || d.Template != TemplateCalendar {
		t.Fatalf("default Kalender dashboard: %+v %v", d, err)
	}
	// A stored copy would lose the audience (whoever sees a calendar).
	if _, err := f.svc.Convert(ctx, d.ID, nil, nil); !errors.Is(err, ErrNotConvertible) {
		t.Fatalf("convert calendar: %v", err)
	}
	if _, err := f.svc.ExportTemplate(ctx, d, nil, nil, func(string, string) string { return "" },
		func(string) string { return "" }); !errors.Is(err, ErrNotConvertible) {
		t.Fatalf("export calendar: %v", err)
	}
}

func TestConvertRefusesTodo(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if err := f.svc.EnsureDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	d, err := f.svc.GetBySlug(ctx, "aufgaben")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Convert(ctx, d.ID, nil, []TaskList{{ID: "l1"}}); !errors.Is(err, ErrNotConvertible) {
		t.Fatalf("convert todo: %v", err)
	}
	if d2, _ := f.svc.Get(ctx, d.ID); d2.Template != TemplateTodo {
		t.Fatalf("still a standard dashboard: %+v", d2)
	}
	// Nor is it exported as a template (it would carry the admin's lists).
	if _, err := f.svc.ExportTemplate(ctx, d, nil, []TaskList{{ID: "l1"}}, func(string, string) string { return "" },
		func(string) string { return "" }); !errors.Is(err, ErrNotConvertible) {
		t.Fatalf("export todo: %v", err)
	}
}

// TestRestrictSubheader: a sub widget whose capability or area the viewer
// cannot see is dropped; ReadOnly follows the level.
func TestRestrictSubheader(t *testing.T) {
	room := &devices.Area{ID: "a1", Name: "Raum"}
	vis := []devices.DeviceView{devView("d1", "A", room, capView("c1", "c1", devices.CapSensor, "temperature", policy.LevelView))}
	stored := LayoutV2{Version: LayoutVersion, Tabs: []TabV3{{ID: "main", Sections: []SectionV2{}, Subheader: []SubWidget{
		{ID: "1", Type: "info_value", CapabilityID: "c1"},
		{ID: "2", Type: "info_value", CapabilityID: "hidden"},
		{ID: "3", Type: "info_count", AreaID: "a1", Config: json.RawMessage(`{"display_type":"window"}`)},
		{ID: "4", Type: "info_count", AreaID: "secret", Config: json.RawMessage(`{"display_type":"window"}`)},
		{ID: "5", Type: "info_value"},
		{ID: "6", Type: "info_health"}}}}}
	got := restrictToVisible(stored, vis, BuiltinCatalog()).Tabs[0].Subheader
	var ids []string
	for _, w := range got {
		ids = append(ids, w.ID)
	}
	if !reflect.DeepEqual(ids, []string{"1", "3", "6"}) || !got[0].ReadOnly {
		t.Fatalf("%+v", got)
	}
}

// TestGenerateSingleTab: every template yields one tab main with a non-nil
// subheader and section list.
func TestGenerateSingleTab(t *testing.T) {
	for _, tpl := range []string{TemplateLighting, TemplateHealth, TemplateTodo, "unknown"} {
		l := Generate(tpl, genAllCaps(), nil, FFDesktop)
		if l.Version != 3 || len(l.Tabs) != 1 || l.Tabs[0].ID != MainTab || l.Tabs[0].Subheader == nil || l.Tabs[0].Sections == nil {
			t.Errorf("%s: %+v", tpl, l)
		}
	}
}

func subSummary(l LayoutV2) []string {
	out := []string{}
	for _, s := range l.Tabs[0].Subheader {
		out = append(out, s.ID+":"+s.Type+":"+s.CapabilityID+":"+string(s.Config))
	}
	return out
}

func TestGenerateSubheaders(t *testing.T) {
	room := &devices.Area{ID: "a1", Name: "Flur"}
	vis := []devices.DeviceView{
		devView("d1", "Zeta Alarm", room, capView("c-al-z", "A", devices.CapAlarm, "alarm", policy.LevelControl)),
		devView("d2", "alpha Alarm", room, capView("c-al-a", "A", devices.CapAlarm, "alarm", policy.LevelView),
			capView("c-win", "W", devices.CapSensor, "window", policy.LevelView),
			capView("c-t", "T", devices.CapSensor, "temperature", policy.LevelView)),
		devView("d3", "Lampe", room, capView("c-l", "L", devices.CapLight, "light", policy.LevelControl),
			capView("c-hid", "H", devices.CapSensor, "humidity", policy.LevelNone)),
	}
	cfg := func(k string) string { return `{"display_type":"` + k + `"}` }
	cases := []struct {
		tpl   string
		lists []TaskList
		want  []string
	}{
		{"climate", nil, []string{"i1:info_average::" + cfg("temperature")}},
		{"security", nil, []string{"i1:info_count::" + cfg("window"), "i2:info_value:c-al-a:"}},
		{"lighting", nil, []string{"i1:info_count::" + cfg("light"), "i2:lights_off::"}},
		{"media", nil, []string{}},
		{"todo", nil, []string{}},
		{"todo", []TaskList{{ID: "l1"}}, []string{"i1:info_tasks::"}},
		{"health", nil, []string{"i1:info_health::"}},
		{"calendar", nil, []string{"i1:info_calendar_select::", "i2:info_calendar::"}},
	}
	for _, c := range cases {
		for _, ff := range []FormFactor{FFPhone, FFDesktop} {
			l := Generate(c.tpl, vis, c.lists, ff)
			if got := subSummary(l); !reflect.DeepEqual(got, c.want) {
				t.Errorf("%s/%s: got %v want %v", c.tpl, ff, got, c.want)
			}
		}
	}
	l := Generate("security", vis, nil, FFDesktop)
	if !l.Tabs[0].Subheader[1].ReadOnly {
		t.Error("view-level alarm must be read-only")
	}
	// Door and media player chips appear once such capabilities are visible.
	more := append(append([]devices.DeviceView{}, vis...),
		devView("d4", "Haustür", room, capView("c-door", "D", devices.CapBinarySensor, "door", policy.LevelView)),
		devView("d5", "Radio", room, capView("c-mp", "M", devices.CapMediaPlayer, "media_player", policy.LevelControl)))
	for tpl, want := range map[string][]string{
		"security": {"i1:info_count::" + cfg("window"), "i2:info_count::" + cfg("door"), "i3:info_value:c-al-a:"},
		"media":    {"i1:info_count::" + cfg("media_player")},
	} {
		if got := subSummary(Generate(tpl, more, nil, FFDesktop)); !reflect.DeepEqual(got, want) {
			t.Errorf("%s with door/media: got %v want %v", tpl, got, want)
		}
	}
}

func TestGenerateSubheadersValidate(t *testing.T) {
	vis := genAllCaps()
	lists := []TaskList{{ID: "l1", Recurring: true}}
	for _, tpl := range []string{"lighting", "media", "security", "climate", "health", "todo", "calendar"} {
		for _, ff := range []FormFactor{FFPhone, FFTablet, FFDesktop} {
			l := Generate(tpl, vis, lists, ff)
			if len(l.Tabs[0].Subheader) == 0 {
				t.Errorf("%s/%s: no subheader", tpl, ff)
			}
			if err := Validate(l, Columns(ff), BuiltinCatalog(), noRefs{}); err != nil {
				t.Errorf("%s/%s: %v", tpl, ff, err)
			}
		}
	}
}

func energyCap(id, unit string, lvl policy.Level) devices.CapabilityView {
	c := capView(id, id, devices.CapSensor, "sensor", lvl)
	c.Attributes = json.RawMessage(`{"unit":"` + unit + `"}`)
	return c
}

func TestGenerateEnergy(t *testing.T) {
	both := []devices.DeviceView{devView("d1", "Steckdose", nil, energyCap("p", "W", policy.LevelView), energyCap("e", "kWh", policy.LevelView))}
	onlyMeter := []devices.DeviceView{devView("d1", "Zähler", nil, energyCap("e", "Wh", policy.LevelView))}
	onlyPower := []devices.DeviceView{devView("d1", "Herd", nil, energyCap("p", "kW", policy.LevelView))}
	types := func(l LayoutV2) []string {
		out := []string{}
		for _, s := range l.Tabs[0].Sections {
			for _, w := range s.Widgets {
				out = append(out, w.Type)
			}
		}
		return out
	}
	subs := func(l LayoutV2) []string {
		out := []string{}
		for _, s := range l.Tabs[0].Subheader {
			out = append(out, s.Type)
		}
		return out
	}
	for _, ff := range []FormFactor{FFPhone, FFTablet, FFDesktop} {
		cols := Columns(ff)
		cases := []struct {
			name   string
			vis    []devices.DeviceView
			widget []string
			chips  []string
			full   bool // every widget spans the whole width
		}{
			// The four figure cards replace the two chips: the subheader stays empty.
			{"both", both, []string{"energy_stats", "energy_usage", "power_list", "energy_flow", "energy_by_device"}, []string{}, false},
			{"meter only", onlyMeter, []string{"energy_stats", "energy_usage", "energy_flow", "energy_by_device"}, []string{}, false},
			{"power only", onlyPower, []string{"energy_stats", "power_list", "energy_flow"}, []string{}, true},
		}
		for _, c := range cases {
			l := Generate("energy", c.vis, nil, ff)
			if got := types(l); !reflect.DeepEqual(got, c.widget) {
				t.Errorf("%s/%s: widgets %v want %v", c.name, ff, got, c.widget)
			}
			if got := subs(l); !reflect.DeepEqual(got, c.chips) {
				t.Errorf("%s/%s: chips %v want %v", c.name, ff, got, c.chips)
			}
			if err := Validate(l, cols, BuiltinCatalog(), noRefs{}); err != nil {
				t.Errorf("%s/%s: %v", c.name, ff, err)
			}
			for _, w := range l.Tabs[0].Sections[0].Widgets {
				if w.X == nil || w.Y == nil || *w.X+w.W > cols {
					t.Errorf("%s/%s: %s outside grid: %+v", c.name, ff, w.ID, w)
				}
				if c.full && w.W != cols {
					t.Errorf("%s/%s: %s not full width: %d", c.name, ff, w.Type, w.W)
				}
			}
		}
	}
	// Sizes per form factor (the consumption chart beside the power list on desktop).
	size := func(ff FormFactor, typ string) [2]int {
		for _, w := range Generate("energy", both, nil, ff).Tabs[0].Sections[0].Widgets {
			if w.Type == typ {
				return [2]int{w.W, w.H}
			}
		}
		t.Fatalf("%s: no %s", ff, typ)
		return [2]int{}
	}
	for typ, want := range map[string]map[FormFactor][2]int{
		"energy_stats":     {FFPhone: {4, 4}, FFTablet: {8, 2}, FFDesktop: {12, 2}},
		"energy_usage":     {FFPhone: {4, 5}, FFTablet: {8, 5}, FFDesktop: {8, 5}},
		"power_list":       {FFPhone: {4, 2}, FFTablet: {8, 2}, FFDesktop: {4, 2}}, // one device: two rows are enough
		"energy_by_device": {FFPhone: {4, 3}, FFTablet: {8, 3}, FFDesktop: {12, 3}},
	} {
		for ff, w := range want {
			if got := size(ff, typ); got != w {
				t.Errorf("%s %s: got %v want %v", typ, ff, got, w)
			}
		}
	}
	// Desktop: the figures on top, chart and power side by side, the diagram and the ranking below, each over the full width.
	d := Generate("energy", both, nil, FFDesktop).Tabs[0].Sections[0].Widgets
	if *d[1].Y != *d[2].Y || *d[1].Y <= *d[0].Y || *d[3].Y <= *d[1].Y || *d[4].Y <= *d[3].Y || d[3].W != 12 || d[4].W != 12 {
		t.Errorf("desktop placement: %+v", d)
	}
	// Phone: everything in one column, in the order of the page.
	p := Generate("energy", both, nil, FFPhone).Tabs[0].Sections[0].Widgets
	for i := 1; i < len(p); i++ {
		if *p[i].Y < *p[i-1].Y+p[i-1].H {
			t.Errorf("phone stacking: %+v", p)
		}
	}
}

// The two lists are as high as their rows need, up to the size of the table.
func TestGenerateEnergyListsFollowTheirContent(t *testing.T) {
	devs := func(n int) []devices.DeviceView {
		var out []devices.DeviceView
		for i := 0; i < n; i++ {
			id := strconv.Itoa(i)
			out = append(out, devView("d"+id, "Steckdose "+id, nil, energyCap("p"+id, "W", policy.LevelView), energyCap("e"+id, "kWh", policy.LevelView)))
		}
		return out
	}
	h := func(n int, ff FormFactor, typ string) int {
		for _, w := range Generate("energy", devs(n), nil, ff).Tabs[0].Sections[0].Widgets {
			if w.Type == typ {
				return w.H
			}
		}
		t.Fatalf("no %s", typ)
		return 0
	}
	for _, c := range []struct {
		n         int
		ff        FormFactor
		typ       string
		want      int
		whyBounds string
	}{
		{3, FFDesktop, "power_list", 3, ""},
		{10, FFDesktop, "power_list", 5, "up to the size of the table"},
		{10, FFTablet, "power_list", 4, "up to the size of the table"},
		{3, FFDesktop, "energy_by_device", 4, "the share bar and the price note"},
		{1, FFDesktop, "energy_by_device", 3, ""},
		// The diagram follows its rows (here 3 rooms: one without area): a wide screen needs less than a phone.
		{3, FFDesktop, "energy_flow", 4, "at least four rows"},
		{3, FFPhone, "energy_flow", 4, ""},
		{3, FFPhone, "energy_by_device", 4, "the period switch wraps on a phone"},
		{12, FFDesktop, "energy_by_device", 4, "up to the size of the table"},
	} {
		if got := h(c.n, c.ff, c.typ); got != c.want {
			t.Errorf("%d devices, %s, %s: height %d, want %d (%s)", c.n, c.ff, c.typ, got, c.want, c.whyBounds)
		}
	}
	// The chart keeps its height; nothing overlaps or leaves the grid at any size.
	for _, n := range []int{1, 3, 10} {
		for _, ff := range []FormFactor{FFPhone, FFTablet, FFDesktop} {
			if err := Validate(Generate("energy", devs(n), nil, ff), Columns(ff), BuiltinCatalog(), noRefs{}); err != nil {
				t.Errorf("%d/%s: %v", n, ff, err)
			}
			if got := h(n, ff, "energy_usage"); got != 5 {
				t.Errorf("%d/%s: chart height %d", n, ff, got)
			}
		}
	}
}

func TestGenerateEnergyShowsOnlyWhatTheViewerSees(t *testing.T) {
	grp := devView("g", "Gruppe", nil, energyCap("ge", "kWh", policy.LevelView), energyCap("gp", "W", policy.LevelView))
	grp.IsGroup = true
	number := energyCap("n", "W", policy.LevelView)
	number.Type = devices.CapNumber // only sensors measure
	vis := []devices.DeviceView{
		devView("d1", "Temperatur", nil, capView("t", "t", devices.CapSensor, "temperature", policy.LevelView)),
		devView("d2", "Versteckt", nil, energyCap("hp", "W", policy.LevelNone), energyCap("he", "kWh", policy.LevelNone)),
		devView("d3", "Zahl", nil, number),
		grp,
	}
	for _, ff := range []FormFactor{FFPhone, FFDesktop} {
		l := Generate("energy", vis, nil, ff)
		// Empty state: no sections (an empty array, not null) and no chips; the page explains.
		if l.Tabs[0].Sections == nil || len(l.Tabs[0].Sections) != 0 || len(l.Tabs[0].Subheader) != 0 {
			t.Errorf("%s: %+v", ff, l.Tabs[0])
		}
		if err := Validate(l, Columns(ff), BuiltinCatalog(), noRefs{}); err != nil {
			t.Errorf("%s: %v", ff, err)
		}
	}
	if l := Generate("energy", nil, nil, FFTablet); len(l.Tabs[0].Sections) != 0 {
		t.Errorf("nothing visible: %+v", l)
	}
}

// The Beleuchtung dashboard puts "Aus" into the heading of every room and
// "Alle aus" into the subheader; no other template gets either.
func TestGenerateLightingLightsOffAction(t *testing.T) {
	room := &devices.Area{ID: "a1", Name: "Wohnzimmer"}
	vis := []devices.DeviceView{
		devView("d1", "Lampe", room, capView("c-light", "Licht", devices.CapLight, "light", policy.LevelControl)),
		devView("d2", "Stehlampe", nil, capView("c-lamp", "Licht", devices.CapLight, "light", policy.LevelControl)),
		devView("d3", "Fernseher", room, capView("c-media", "Player", devices.CapMediaPlayer, "media_player", policy.LevelControl)),
	}
	for _, ff := range []FormFactor{FFPhone, FFTablet, FFDesktop} {
		l := Generate("lighting", vis, nil, ff)
		if len(l.Tabs[0].Sections) != 2 {
			t.Fatalf("%s: sections %+v", ff, l.Tabs[0].Sections)
		}
		for _, s := range l.Tabs[0].Sections {
			if s.Action != SectionActionLightsOff {
				t.Errorf("%s: section %s action %q", ff, s.ID, s.Action)
			}
		}
		var types []string
		for _, c := range l.Tabs[0].Subheader {
			types = append(types, c.Type)
		}
		if !reflect.DeepEqual(types, []string{"info_count", "lights_off"}) {
			t.Errorf("%s: chips %v", ff, types)
		}
	}
	// Without a light: no chip either.
	if sub := Generate("lighting", vis[2:], nil, FFDesktop).Tabs[0].Subheader; len(sub) != 0 {
		t.Errorf("no lights: chips %+v", sub)
	}
	for _, tpl := range []string{"media", "security", "climate", "covers", "health"} {
		l := Generate(tpl, vis, nil, FFDesktop)
		for _, s := range l.Tabs[0].Sections {
			if s.Action != "" {
				t.Errorf("%s: action %q", tpl, s.Action)
			}
		}
		for _, c := range l.Tabs[0].Subheader {
			if c.Type == "lights_off" {
				t.Errorf("%s: lights_off chip", tpl)
			}
		}
	}
}

// The diagram's height follows the devices and rooms; it may be taller than the lists.
func TestGenerateEnergyFlowFollowsRoomsAndDevices(t *testing.T) {
	rooms := []*devices.Area{{ID: "a1", Name: "Wohnzimmer"}, {ID: "a2", Name: "Küche"}, {ID: "a3", Name: "Flur"}}
	var vis []devices.DeviceView
	for i := 0; i < 13; i++ {
		id := strconv.Itoa(i)
		d := devView("d"+id, "Steckdose "+id, nil, energyCap("p"+id, "W", policy.LevelView), energyCap("e"+id, "kWh", policy.LevelView))
		if i < 12 {
			d.Area = rooms[i%3]
		}
		vis = append(vis, d)
	}
	if n, r := energyShape(vis); n != 13 || r != 4 { // three rooms and one device without a room
		t.Fatalf("shape %d devices in %d rooms", n, r)
	}
	h := func(ff FormFactor) int {
		for _, w := range Generate("energy", vis, nil, ff).Tabs[0].Sections[0].Widgets {
			if w.Type == "energy_flow" {
				return w.H
			}
		}
		t.Fatal("no energy_flow")
		return 0
	}
	if d, p := h(FFDesktop), h(FFPhone); d < 7 || d > maxFlowRows || p <= d || p > maxFlowRows {
		t.Errorf("flow heights: desktop %d, phone %d", d, p)
	}
	for _, ff := range []FormFactor{FFPhone, FFTablet, FFDesktop} {
		if err := Validate(Generate("energy", vis, nil, ff), Columns(ff), BuiltinCatalog(), noRefs{}); err != nil {
			t.Errorf("%s: %v", ff, err)
		}
	}
}
