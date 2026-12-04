package lovelace

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"smarthome/internal/dashboards"
)

// fakeResolver knows invented entities; the capability ID is "c:<entity>".
type fakeResolver struct {
	caps      map[string]Cap
	calendars map[string]string
	printer   string
}

func (f fakeResolver) Entity(id string) (Cap, bool) { c, ok := f.caps[id]; return c, ok }
func (f fakeResolver) Calendar(id string) (string, bool) {
	c, ok := f.calendars[id]
	return c, ok
}
func (f fakeResolver) Printer() (string, bool) { return f.printer, f.printer != "" }

func newResolver() fakeResolver {
	m := map[string]Cap{}
	add := func(id, typ, display, area string) {
		m[id] = Cap{ID: "c:" + id, Type: typ, Display: display, AreaID: area, DeviceID: "d:" + id}
	}
	add("light.kueche", "light", "", "a-kitchen")
	add("light.stehlampe", "light", "", "")
	add("switch.leselampe", "switch", "", "")
	add("climate.wohnen", "climate", "", "a-living")
	add("lock.eingang", "lock", "", "")
	add("input_button.tueren", "button", "", "")
	add("input_number.komfort", "number", "", "")
	add("timer.waesche", "sensor", "", "")
	add("person.max", "binary_sensor", "presence", "")
	add("weather.home", "sensor", "", "")
	add("sensor.speed_down", "sensor", "", "")
	add("binary_sensor.fenster_1_contact", "binary_sensor", "window", "a-living")
	add("binary_sensor.balkon_tuer_contact", "binary_sensor", "door", "a-living")
	add("binary_sensor.wohnen_presence", "binary_sensor", "motion", "a-living")
	add("binary_sensor.wohnen_bett", "binary_sensor", "motion", "a-living")
	add("binary_sensor.bad_presence", "binary_sensor", "motion", "")
	add("sensor.wohnen_temperatur", "sensor", "temperature", "a-living")
	add("sensor.wohnen_humidity", "sensor", "humidity", "a-living")
	add("sensor.kueche_temperatur", "sensor", "temperature", "")
	add("sensor.tuer_battery", "sensor", "battery", "")
	add("sensor.fenster_battery", "sensor", "battery", "")
	add("sensor.fernbedienung_battery", "sensor", "battery", "")
	add("media_player.musik", "media_player", "", "")
	add("media_player.tv", "media_player", "", "")
	add("camera.hof", "camera", "", "")
	add("sensor.nachrichten", "sensor", "", "")
	return fakeResolver{caps: m, calendars: map[string]string{"calendar.familie": "cal-1", "calendar.feiertage": "cal-2"}, printer: "dev-printer"}
}

type refs struct{}

func (refs) CapabilityExists(context.Context, string) (bool, error) { return true, nil }
func (refs) DeviceExists(context.Context, string) (bool, error)     { return true, nil }
func (refs) AreaExists(context.Context, string) (bool, error)       { return true, nil }

// translate parses cfg and checks that every produced layout passes the platform's validation.
func translate(t *testing.T, cfg string) Result {
	t.Helper()
	res, err := Translate(json.RawMessage(cfg), newResolver(), "Fallback")
	if err != nil {
		t.Fatal(err)
	}
	for ff, l := range res.Layouts() {
		cols := dashboards.Columns(ff)
		if err := dashboards.Validate(l, cols, dashboards.BuiltinCatalog(), refs{}); err != nil {
			t.Fatalf("layout %s: %v\n%s", ff, err, mustJSON(l))
		}
	}
	return res
}

func mustJSON(v any) string { b, _ := json.MarshalIndent(v, "", " "); return string(b) }

// widgets returns the grid widgets of the first tab by type, in order.
func widgets(l dashboards.LayoutV2) []dashboards.WidgetV2 {
	var out []dashboards.WidgetV2
	for _, s := range l.Tabs[0].Sections {
		out = append(out, s.Widgets...)
	}
	return out
}

func find(ws []dashboards.WidgetV2, typ string) *dashboards.WidgetV2 {
	for i := range ws {
		if ws[i].Type == typ {
			return &ws[i]
		}
	}
	return nil
}

func cfgOf(t *testing.T, w *dashboards.WidgetV2) map[string]any {
	t.Helper()
	if w == nil {
		t.Fatal("widget missing")
	}
	var m map[string]any
	if len(w.Config) > 0 {
		if err := json.Unmarshal(w.Config, &m); err != nil {
			t.Fatal(err)
		}
	}
	return m
}

func itemFor(res Result, substr string) *Item {
	for i := range res.Items {
		if strings.Contains(res.Items[i].Card, substr) {
			return &res.Items[i]
		}
	}
	return nil
}

func view(cards string) string {
	return `{"title":"Test","views":[{"type":"sections","sections":[{"type":"grid","cards":` + cards + `}]}]}`
}

// Each card kind: the widget, its config and the report status.
func TestCards(t *testing.T) {
	cases := []struct {
		name   string
		card   string
		widget string
		status Status
		code   string
		check  func(t *testing.T, w *dashboards.WidgetV2)
	}{
		{"weather", `{"type":"weather-forecast","entity":"weather.home","forecast_type":"daily"}`, "weather", Adopted, "",
			func(t *testing.T, w *dashboards.WidgetV2) {
				if cfgOf(t, w)["capability_id"] != "c:weather.home" {
					t.Error("capability")
				}
			}},
		{"glance windows", `{"type":"glance","title":"Fenster","columns":3,"entities":[{"entity":"binary_sensor.fenster_1_contact","name":"Links"},"binary_sensor.balkon_tuer_contact"]}`,
			"opening_list", Adopted, "", func(t *testing.T, w *dashboards.WidgetV2) {
				c := cfgOf(t, w)
				if ids, _ := c["include_ids"].([]any); len(ids) != 2 || ids[0] != "c:binary_sensor.fenster_1_contact" || ids[1] != "c:binary_sensor.balkon_tuer_contact" {
					t.Errorf("include_ids %v", c["include_ids"])
				}
				if c["layout"] != "grid" || c["columns"] != float64(3) {
					t.Errorf("config %v", c)
				}
				if c["labels"].(map[string]any)["c:binary_sensor.fenster_1_contact"] != "Links" {
					t.Errorf("labels %v", c)
				}
			}},
		{"entities batteries", `{"type":"entities","entities":[{"entity":"sensor.tuer_battery","name":"Tür","icon":"mdi:door"},"sensor.fenster_battery"]}`,
			"battery_list", Adopted, "", func(t *testing.T, w *dashboards.WidgetV2) {
				c := cfgOf(t, w)
				ids := c["include_ids"].([]any)
				if len(ids) != 2 || ids[0] != "c:sensor.tuer_battery" {
					t.Errorf("include_ids %v", ids)
				}
				if c["icons"].(map[string]any)["c:sensor.tuer_battery"] != "mdi:door" {
					t.Errorf("icons %v", c)
				}
			}},
		{"temperatures", `{"type":"custom:entities-background-card","entities":[{"entity":"sensor.wohnen_temperatur","name":"Wohnen","color":"#ff7043"},"sensor.wohnen_humidity"]}`,
			"temperature_list", Replaced, CodeColors, func(t *testing.T, w *dashboards.WidgetV2) {
				c := cfgOf(t, w)
				if c["show_sparkline"] != true || c["colors"].(map[string]any)["c:sensor.wohnen_temperatur"] != "red" {
					t.Errorf("config %v", c)
				}
			}},
		{"tile light vertical", `{"type":"tile","entity":"light.kueche","name":"Küche","vertical":true,"hide_state":true}`, "light", Adopted, "",
			func(t *testing.T, w *dashboards.WidgetV2) {
				c := cfgOf(t, w)
				if c["layout"] != "vertical" || c["show_state"] != false || c["name"] != "Küche" {
					t.Errorf("config %v", c)
				}
			}},
		{"tile climate", `{"type":"tile","entity":"climate.wohnen","features":[{"type":"target-temperature"}]}`, "climate", Adopted, "", nil},
		{"tile lock", `{"type":"tile","entity":"lock.eingang"}`, "lock", Adopted, "", nil},
		{"tile with action", `{"type":"tile","entity":"switch.leselampe","tap_action":{"action":"perform-action","perform_action":"x.y"}}`, "tile", Replaced, CodeAction, nil},
		{"bubble button", `{"type":"custom:bubble-card","card_type":"button","entity":"switch.leselampe","name":"Lese"}`, "tile", Replaced, CodePill,
			func(t *testing.T, w *dashboards.WidgetV2) {
				if cfgOf(t, w)["style"] != "pill" {
					t.Error("pill")
				}
			}},
		{"bubble slider light", `{"type":"custom:bubble-card","card_type":"button","button_type":"slider","entity":"light.stehlampe"}`, "light", Replaced, CodePill, nil},
		{"bubble slider number", `{"type":"custom:bubble-card","card_type":"button","button_type":"slider","entity":"input_number.komfort"}`, "number", Replaced, CodePill, nil},
		{"bubble climate", `{"type":"custom:bubble-card","card_type":"climate","entity":"climate.wohnen"}`, "climate", Replaced, CodePill,
			func(t *testing.T, w *dashboards.WidgetV2) {
				if cfgOf(t, w)["style"] != "pill" {
					t.Error("pill")
				}
			}},
		{"bubble popup", `{"type":"custom:bubble-card","card_type":"pop-up","hash":"#x"}`, "", Impossible, CodeUnsupportedCard, nil},
		{"mushroom room", `{"type":"custom:mushroom-template-card","primary":"Wohnen","secondary":"{{ 'Belegt' if is_state('binary_sensor.wohnen_presence','on') else 'Frei' }} · {{ states('sensor.wohnen_temperatur') }} °C · {{ states('sensor.wohnen_humidity') }} %","icon":"{{ 'mdi:sofa' if is_state('binary_sensor.wohnen_presence','on') else 'mdi:sofa-outline' }}","badge_icon":"{{ 'mdi:sleep' if is_state('binary_sensor.wohnen_bett','on') }}"}`,
			"room", Replaced, CodeBestEffort, func(t *testing.T, w *dashboards.WidgetV2) {
				c := cfgOf(t, w)
				if w.AreaID != "a-living" || c["occupancy_capability_id"] != "c:binary_sensor.wohnen_presence" ||
					c["temperature_capability_id"] != "c:sensor.wohnen_temperatur" || c["humidity_capability_id"] != "c:sensor.wohnen_humidity" ||
					c["bed_capability_id"] != "c:binary_sensor.wohnen_bett" || c["icon"] != "mdi:sofa" || c["name"] != "Wohnen" {
					t.Errorf("room %v area %q", c, w.AreaID)
				}
			}},
		{"mushroom room without area", `{"type":"custom:mushroom-template-card","primary":"Bad","secondary":"{{ is_state('binary_sensor.bad_presence','on') }}"}`,
			"tile", Replaced, CodeNoArea, nil},
		{"mushroom template without entity", `{"type":"custom:mushroom-template-card","primary":"Hallo"}`, "", Impossible, CodeTemplate, nil},
		{"media shortcuts", `{"type":"custom:mini-media-player","entity":"media_player.musik","shortcuts":{"buttons":[{"name":"Mix","type":"playlist","id":"spotify:playlist:1"},{"name":"Radio","type":"source"}]}}`,
			"media", Replaced, CodeExtraOptions, func(t *testing.T, w *dashboards.WidgetV2) {
				sc := cfgOf(t, w)["shortcuts"].([]any)
				if len(sc) != 1 || sc[0].(map[string]any)["kind"] != "playlists" {
					t.Errorf("shortcuts %v", sc)
				}
			}},
		{"media control", `{"type":"media-control","entity":"media_player.tv"}`, "media", Adopted, "", nil},
		{"camera", `{"type":"picture-entity","entity":"camera.hof","name":"Hof"}`, "camera", Adopted, "", nil},
		{"calendar pro", `{"type":"custom:calendar-card-pro","entities":["calendar.familie",{"entity":"calendar.feiertage"},"calendar.unbekannt"],"days_to_show":4,"compact_events_to_show":3,"weather":{"entity":"weather.home"}}`,
			"calendar_agenda", Replaced, CodeCalendars, func(t *testing.T, w *dashboards.WidgetV2) {
				c := cfgOf(t, w)
				if c["days"] != float64(4) || c["max_events"] != float64(3) || c["compact"] != true ||
					c["weather_capability_id"] != "c:weather.home" || len(c["calendar_ids"].([]any)) != 2 {
					t.Errorf("config %v", c)
				}
			}},
		{"auto-entities battery", `{"type":"custom:auto-entities","card":{"type":"entities","title":"Akkus"},"filter":{"include":[{"entity_id":"sensor.*_battery","attributes":{"device_class":"battery"}}],"exclude":[{"entity_id":"sensor.fernbedienung_battery"},{"state":"unavailable"}]},"sort":{"method":"state","numeric":true,"count":5}}`,
			"battery_list", Replaced, CodeBestEffort, func(t *testing.T, w *dashboards.WidgetV2) {
				c := cfgOf(t, w)
				if c["limit"] != float64(5) || c["exclude_ids"].([]any)[0] != "c:sensor.fernbedienung_battery" {
					t.Errorf("config %v", c)
				}
			}},
		{"auto-entities other", `{"type":"custom:auto-entities","filter":{"include":[{"domain":"light"}]},"card":{"type":"entities"}}`, "", Impossible, CodeDynamic, nil},
		{"markdown news", "{\"type\":\"markdown\",\"title\":\"Nachrichten\",\"content\":\"{% set stale = state_attr('sensor.nachrichten','veraltet') %}{% for n in state_attr('sensor.nachrichten','schlagzeilen')[:5] %}{{ n.titel[:58] }} {{ n.quelle }} {{ n.alter }} {{ n.link }} {{ n.kategorie }} {% if n.wichtig %}**!**{% endif %}{% endfor %}\"}",
			"news_list", Replaced, CodeBestEffort, func(t *testing.T, w *dashboards.WidgetV2) {
				c := cfgOf(t, w)
				if w.CapabilityID != "c:sensor.nachrichten" || c["key"] != "schlagzeilen" || c["max_items"] != float64(5) ||
					c["field_title"] != "titel" || c["field_source"] != "quelle" || c["field_age"] != "alter" ||
					c["field_link"] != "link" || c["field_category"] != "kategorie" || c["field_important"] != "wichtig" ||
					c["truncate"] != float64(58) || c["stale_key"] != "veraltet" {
					t.Errorf("config %v", c)
				}
			}},
		{"markdown plain", `{"type":"markdown","content":"Hallo Welt"}`, "text", Adopted, "", nil},
		{"markdown rich", `{"type":"markdown","content":"# Titel\n- a\n- b"}`, "text", Replaced, CodeMarkdown, nil},
		{"markdown template only", `{"type":"markdown","content":"{{ states('sensor.x') }}"}`, "", Impossible, CodeTemplate, nil},
		{"printer", `{"type":"custom:ha-bambulab-print_status-card","style":"simple"}`, "printer", Replaced, CodeBestEffort,
			func(t *testing.T, w *dashboards.WidgetV2) {
				if w.DeviceID != "dev-printer" {
					t.Error("device")
				}
			}},
		{"unknown card", `{"type":"custom:fancy-card"}`, "", Impossible, CodeUnsupportedCard, nil},
		{"unknown entity", `{"type":"tile","entity":"light.gibt_es_nicht"}`, "", Impossible, CodeUnknownEntity, nil},
		{"number tile", `{"type":"tile","entity":"input_number.komfort"}`, "number", Adopted, "", nil},
		{"timer tile", `{"type":"tile","entity":"timer.waesche"}`, "timer", Adopted, "", nil},
		{"clock", `{"type":"clock"}`, "clock", Adopted, "", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := translate(t, view("["+c.card+"]"))
			ws := widgets(res.Desktop)
			if c.widget == "" {
				if len(ws) != 0 {
					t.Fatalf("expected no widget, got %v", mustJSON(ws))
				}
			} else if w := find(ws, c.widget); w == nil {
				t.Fatalf("no %s widget in %s", c.widget, mustJSON(ws))
			} else if c.check != nil {
				c.check(t, w)
			}
			found := false
			for _, it := range res.Items {
				if it.Status == c.status && it.Code == c.code {
					found = true
				}
			}
			if !found {
				t.Errorf("no item %s/%q in %+v", c.status, c.code, res.Items)
			}
		})
	}
}

func TestPersonAndBadges(t *testing.T) {
	res := translate(t, `{"views":[{"type":"sections","badges":[
		"person.max",
		{"type":"entity","entity":"timer.waesche","name":"Wäsche"},
		{"type":"entity","entity":"sensor.speed_down","visibility":[{"condition":"screen","media_query":"(min-width: 768px)"}]},
		{"type":"entity","entity":"weather.home"},
		{"type":"entity","entity":"sensor.gibt_es_nicht"}],
		"sections":[{"type":"grid","cards":[{"type":"glance","entities":["person.max"]}]}]}]}`)
	sub := res.Desktop.Tabs[0].Subheader
	var types []string
	for _, s := range sub {
		types = append(types, s.Type)
	}
	if strings.Join(types, ",") != "info_count,info_timer,info_value,info_weather" {
		t.Fatalf("subheader %v", types)
	}
	if sub[1].CapabilityID != "c:timer.waesche" || !strings.Contains(string(sub[1].Config), "Wäsche") {
		t.Errorf("timer %+v", sub[1])
	}
	// The speedtest badge is only on tablet/desktop.
	if len(res.Phone.Tabs[0].Subheader) != 3 {
		t.Errorf("phone subheader %d", len(res.Phone.Tabs[0].Subheader))
	}
	if itemFor(res, "badge · sensor.gibt_es_nicht") == nil {
		t.Error("unknown badge not reported")
	}
	if w := find(widgets(res.Desktop), "presence"); w == nil {
		t.Error("presence widget")
	}
}

func TestVisibility(t *testing.T) {
	res := translate(t, view(`[
		{"type":"tile","entity":"light.kueche","visibility":[{"condition":"screen","media_query":"(min-width: 768px)"}]},
		{"type":"tile","entity":"lock.eingang"},
		{"type":"media-control","entity":"media_player.tv","visibility":[{"condition":"state","entity":"media_player.musik","state_not":"playing"}]},
		{"type":"conditional","conditions":[{"entity":"light.kueche","state":"on"}],"card":{"type":"tile","entity":"light.stehlampe"}},
		{"type":"tile","entity":"switch.leselampe","visibility":[{"condition":"screen","media_query":"(max-width: 1000px) and (min-width: 600px)"}]},
		{"type":"tile","entity":"climate.wohnen","visibility":[{"condition":"user","users":["x"]}]}]`))
	has := func(l dashboards.LayoutV2, typ, capID string) bool {
		for _, w := range widgets(l) {
			if w.Type == typ && w.CapabilityID == capID {
				return true
			}
		}
		return false
	}
	if !has(res.Desktop, "light", "c:light.kueche") || has(*res.Phone, "light", "c:light.kueche") {
		t.Error("min-width 768 should hide the light on the phone only")
	}
	if !has(*res.Phone, "lock", "c:lock.eingang") {
		t.Error("lock on phone")
	}
	// tablet differs from desktop for the 600-1000 px card (shown on the tablet, hidden on the desktop)
	if res.Tablet == nil || !has(*res.Tablet, "tile", "c:switch.leselampe") || has(res.Desktop, "tile", "c:switch.leselampe") {
		t.Error("tablet layout")
	}
	m := find(widgets(res.Desktop), "media")
	if m == nil || m.VisibleIf == nil || m.VisibleIf.Op != "ne" || string(m.VisibleIf.Value) != `"playing"` || m.VisibleIf.CapabilityID != "c:media_player.musik" {
		t.Errorf("media visible_if %+v", m)
	}
	var cond *dashboards.WidgetV2
	for i, w := range widgets(res.Desktop) {
		if w.CapabilityID == "c:light.stehlampe" {
			cond = &widgets(res.Desktop)[i]
		}
	}
	if cond == nil || cond.VisibleIf == nil || cond.VisibleIf.Op != "eq" || string(cond.VisibleIf.Value) != `"on"` {
		t.Errorf("conditional %+v", cond)
	}
	if it := itemFor(res, "climate"); it == nil || it.Code != CodeVisibility {
		t.Errorf("unsupported condition not reported: %+v", res.Items)
	}
}

func TestLayoutStructure(t *testing.T) {
	cfg := `{"title":"Zuhause","views":[
	 {"title":"Übersicht","path":"home","type":"sections","max_columns":3,"sections":[
	  {"type":"grid","cards":[
	    {"type":"heading","heading":"Wetter"},
	    {"type":"weather-forecast","entity":"weather.home","grid_options":{"columns":"full","rows":3}}]},
	  {"type":"grid","column_span":2,"cards":[
	    {"type":"horizontal-stack","cards":[{"type":"tile","entity":"light.kueche"},{"type":"tile","entity":"light.stehlampe"}]},
	    {"type":"vertical-stack","cards":[{"type":"tile","entity":"lock.eingang"},{"type":"media-control","entity":"media_player.tv"}]}]},
	  {"type":"grid","visibility":[{"condition":"screen","media_query":"(min-width: 1024px)"}],"cards":[{"type":"camera","entity":"camera.hof"},{"type":"picture-entity","entity":"camera.hof"}]}]},
	 {"title":"Alt","type":"masonry","cards":[{"type":"entities","title":"Akkus","entities":["sensor.tuer_battery"]}]}]}`
	res := translate(t, cfg)
	if res.Title != "Zuhause" {
		t.Errorf("title %q", res.Title)
	}
	if len(res.Tabs) != 2 || res.Tabs[0].ID != "home" || res.Tabs[0].Title != "Übersicht" || res.Tabs[1].ID != "alt" {
		t.Fatalf("tabs %+v", res.Tabs)
	}
	d := res.Desktop.Tabs[0]
	if len(d.Sections) != 3 || d.Sections[0].Title != "Wetter" || d.Sections[0].W != 4 || d.Sections[1].W != 8 {
		t.Fatalf("sections %s", mustJSON(d.Sections))
	}
	w0 := d.Sections[0].Widgets[0]
	if w0.Type != "weather" || w0.W != 4 || w0.H != 3 {
		t.Errorf("weather %+v", w0)
	}
	// Two tiles side by side in the 8-column section: 6/12 of 8 = 4 each.
	if a, b := d.Sections[1].Widgets[0], d.Sections[1].Widgets[1]; a.W != 4 || b.W != 4 {
		t.Errorf("stack widths %d %d", a.W, b.W)
	}
	// The section visible from 1024 px on is neither on the phone nor on the tablet.
	if len(res.Phone.Tabs[0].Sections) != 2 {
		t.Errorf("phone sections %d", len(res.Phone.Tabs[0].Sections))
	}
	if res.Tablet == nil || len(res.Tablet.Tabs[0].Sections) != 2 {
		t.Errorf("tablet layout %+v", res.Tablet)
	}
	for _, s := range res.Phone.Tabs[0].Sections {
		if s.W != 0 {
			t.Errorf("phone section width %d", s.W)
		}
		for _, w := range s.Widgets {
			if w.W > 4 {
				t.Errorf("phone widget %+v", w)
			}
		}
	}
	// Masonry view.
	if len(res.Desktop.Tabs[1].Sections) != 1 {
		t.Errorf("masonry sections %d", len(res.Desktop.Tabs[1].Sections))
	}
}

func TestSingleViewUsesImplicitTab(t *testing.T) {
	res := translate(t, view(`[{"type":"tile","entity":"light.kueche"}]`))
	if len(res.Tabs) != 0 || res.Desktop.Tabs[0].ID != dashboards.MainTab {
		t.Errorf("tabs %+v / %s", res.Tabs, res.Desktop.Tabs[0].ID)
	}
	if res.Tablet != nil {
		t.Error("no tablet layout expected")
	}
}

func TestMixedEntitiesSplit(t *testing.T) {
	res := translate(t, view(`[{"type":"entities","title":"Mix","entities":["light.kueche","sensor.tuer_battery","binary_sensor.wohnen_presence","binary_sensor.bad_presence"]}]`))
	var types []string
	for _, w := range widgets(res.Desktop) {
		types = append(types, w.Type)
	}
	if strings.Join(types, ",") != "text,light,battery_list,room,tile" {
		t.Errorf("types %v", types)
	}
	if it := res.Items[len(res.Items)-1]; it.Status != Replaced {
		t.Errorf("items %+v", res.Items)
	}
}

func TestInvalidConfig(t *testing.T) {
	for _, cfg := range []string{`[]`, `{"views":[]}`, `{"views":[{"cards":[]}],"x":`, ``} {
		if _, err := Translate(json.RawMessage(cfg), newResolver(), "x"); err == nil {
			t.Errorf("%q: error expected", cfg)
		}
	}
}

func TestMediaQuery(t *testing.T) {
	cases := []struct {
		q    string
		show [3]bool
		ok   bool
	}{
		{"(min-width: 768px)", [3]bool{false, true, true}, true},
		{"(max-width: 767px)", [3]bool{true, false, false}, true},
		{"(min-width:1024px)", [3]bool{false, false, true}, true},
		{"screen and (min-width: 600px) and (max-width: 1000px)", [3]bool{false, true, false}, true},
		{"(orientation: portrait)", [3]bool{}, false},
		{"(min-width: 768px), print", [3]bool{}, false},
		{"", [3]bool{}, false},
	}
	for _, c := range cases {
		show, ok := mediaVisible(c.q)
		if ok != c.ok || (ok && show != c.show) {
			t.Errorf("%q: %v %v", c.q, show, ok)
		}
	}
}

func TestHexColorName(t *testing.T) {
	for in, want := range map[string]string{"#ff7043": "red", "#29b6f6": "cyan", "#90a4ae": "slate", "#26a69a": "teal", "#7e57c2": "violet", "#ffa726": "orange", "nope": ""} {
		if got := hexColorName(in); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}
