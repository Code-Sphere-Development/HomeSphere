package main

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

const (
	berlinLat, berlinLon = 52.52, 13.405
	tromsoLat, tromsoLon = 69.6492, 18.9553
)

type report struct {
	id     string
	avail  pluginsdk.Availability
	reason string
	value  any
}

// fakeOut records what the engine reports.
type fakeOut struct {
	mu      sync.Mutex
	all     []report
	cur     map[string]report
	devices []pluginsdk.Device
}

func newFakeOut() *fakeOut { return &fakeOut{cur: map[string]report{}} }

func (f *fakeOut) UpsertDevice(d pluginsdk.Device) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.devices = append(f.devices, d)
	return nil
}

func (f *fakeOut) StateWithReason(id string, avail pluginsdk.Availability, reason string, v any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := report{id, avail, reason, v}
	f.all = append(f.all, r)
	f.cur[id] = r
	return nil
}

func (f *fakeOut) Logf(string, string, ...any) {}

func (f *fakeOut) value(t *testing.T, id string) any {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.cur[id]
	if !ok {
		t.Fatalf("%s never reported", id)
	}
	if r.avail != pluginsdk.Available {
		t.Fatalf("%s unavailable (%s)", id, r.reason)
	}
	return r.value.(map[string]any)["value"]
}

func (f *fakeOut) on(t *testing.T, id string) bool {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cur[id].value.(map[string]any)["on"].(bool)
}

func (f *fakeOut) events() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, r := range f.all {
		if r.id == capEvent {
			out = append(out, r.value.(map[string]any)["event"].(string))
		}
	}
	return out
}

// clock is an injectable time source.
type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func berlin(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("no tzdata")
	}
	return loc
}

func newTestEngine(t *testing.T, start time.Time, lat, lon float64, zone string) (*engine, *fakeOut, *clock) {
	t.Helper()
	out, clk := newFakeOut(), &clock{t: start}
	e := newEngine(out, clk.now, "de")
	e.setLocation(lat, lon, zone, true)
	return e, out, clk
}

func TestPhaseBoundaries(t *testing.T) {
	for _, c := range []struct {
		elev float64
		want string
	}{
		{30, phaseDay}, {0, phaseDay}, {-0.8, phaseDay},
		{-0.834, phaseCivil}, {-3, phaseCivil}, {-5.99, phaseCivil},
		{-6, phaseNautical}, {-9, phaseNautical}, {-11.99, phaseNautical},
		{-12, phaseAstronomical}, {-15, phaseAstronomical}, {-17.99, phaseAstronomical},
		{-18, phaseNight}, {-40, phaseNight},
	} {
		if got := phaseOf(c.elev); got != c.want {
			t.Errorf("phaseOf(%v) = %s, want %s", c.elev, got, c.want)
		}
	}
}

func TestStatesAtBerlinSummerNoon(t *testing.T) {
	loc := berlin(t)
	e, out, clk := newTestEngine(t, time.Date(2026, 6, 21, 13, 8, 0, 0, loc), berlinLat, berlinLon, "Europe/Berlin")
	clk.t = time.Date(2026, 6, 21, 13, 8, 0, 0, loc)
	e.tick(clk.t)

	if !out.on(t, capAbove) {
		t.Error("sun not above the horizon at noon")
	}
	if el := out.value(t, capElev).(float64); el < 60 || el > 62 {
		t.Errorf("elevation %v", el)
	}
	if az := out.value(t, capAzimuth).(float64); az < 175 || az > 185 {
		t.Errorf("azimuth %v", az)
	}
	if got := out.value(t, capPhase); got != phaseDay {
		t.Errorf("phase %v", got)
	}
	sunrise, _ := time.Parse(time.RFC3339, out.value(t, "sunrise").(string))
	if h, m, _ := sunrise.In(loc).Clock(); h != 4 || m < 42 || m > 44 {
		t.Errorf("sunrise %v", sunrise.In(loc))
	}
	if l := out.value(t, capLength).(float64); l < 1005 || l > 1015 { // 16 h 50 min
		t.Errorf("day length %v min", l)
	}
	// No astronomical twilight in Berlin at midsummer: unavailable with a reason.
	for _, id := range []string{"dawn_astronomical", "dusk_astronomical"} {
		r := out.cur[id]
		if r.avail != pluginsdk.Unavailable || !strings.Contains(r.reason, "nicht") {
			t.Errorf("%s = %+v, want unavailable with reason", id, r)
		}
	}
	// Next sunrise is tomorrow's, next sunset today's.
	nr, _ := time.Parse(time.RFC3339, out.value(t, capNextRise).(string))
	ns, _ := time.Parse(time.RFC3339, out.value(t, capNextSet).(string))
	if nr.In(loc).Day() != 22 || ns.In(loc).Day() != 21 {
		t.Errorf("next sunrise %v, next sunset %v", nr.In(loc), ns.In(loc))
	}
}

func TestPolarNightAndDay(t *testing.T) {
	oslo, err := time.LoadLocation("Europe/Oslo")
	if err != nil {
		t.Skip("no tzdata")
	}
	e, out, clk := newTestEngine(t, time.Date(2026, 12, 21, 12, 0, 0, 0, oslo), tromsoLat, tromsoLon, "Europe/Oslo")
	clk.t = time.Date(2026, 12, 21, 12, 0, 0, 0, oslo)
	e.tick(clk.t)
	for _, id := range []string{"sunrise", "sunset"} {
		r := out.cur[id]
		if r.avail != pluginsdk.Unavailable || !strings.Contains(r.reason, "Polarnacht") {
			t.Errorf("polar night %s = %+v", id, r)
		}
	}
	if out.on(t, capAbove) {
		t.Error("sun above the horizon in the polar night")
	}
	if l := out.value(t, capLength).(float64); l != 0 {
		t.Errorf("polar night day length %v", l)
	}
	if r := out.cur[capNextRise]; r.avail != pluginsdk.Available {
		t.Errorf("next sunrise in the polar night: %+v (the sun returns in January)", r)
	} else if nr, _ := time.Parse(time.RFC3339, r.value.(map[string]any)["value"].(string)); nr.Month() != time.January {
		t.Errorf("next sunrise %v, want January", nr)
	}

	e2, out2, clk2 := newTestEngine(t, time.Date(2026, 6, 21, 12, 0, 0, 0, oslo), tromsoLat, tromsoLon, "Europe/Oslo")
	clk2.t = time.Date(2026, 6, 21, 12, 0, 0, 0, oslo)
	e2.tick(clk2.t)
	for _, id := range []string{"sunrise", "sunset"} {
		r := out2.cur[id]
		if r.avail != pluginsdk.Unavailable || !strings.Contains(r.reason, "Polartag") {
			t.Errorf("polar day %s = %+v", id, r)
		}
	}
	if !out2.on(t, capAbove) {
		t.Error("midnight sun: sun not above the horizon")
	}
	if l := out2.value(t, capLength).(float64); l != 1440 {
		t.Errorf("polar day length %v", l)
	}
	if got := out2.value(t, capPhase); got != phaseDay {
		t.Errorf("polar day phase %v", got)
	}
}

func TestWithoutLocationEverythingIsUnavailable(t *testing.T) {
	out, clk := newFakeOut(), &clock{t: time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC)}
	e := newEngine(out, clk.now, "de")
	e.setLocation(0, 0, "", false)
	e.tick(clk.t)
	ids := stateCapabilities()
	if len(ids) != 17-1 {
		t.Fatalf("%d state capabilities", len(ids))
	}
	for _, id := range ids {
		r, ok := out.cur[id]
		if !ok || r.avail != pluginsdk.Unavailable || r.reason != textsDE.noLocation || r.value != nil {
			t.Errorf("%s = %+v", id, r)
		}
	}
	if !strings.Contains(textsDE.noLocation, "Standort fehlt") || !strings.Contains(textsDE.noLocation, "Einstellungen") {
		t.Errorf("reason %q", textsDE.noLocation)
	}
	if got := out.events(); len(got) != 0 {
		t.Errorf("events without a location: %v", got)
	}
	// English reason in an English system.
	out2 := newFakeOut()
	e2 := newEngine(out2, clk.now, "en")
	e2.setLocation(0, 0, "", false)
	if r := out2.cur[capElev]; r.reason != textsEN.noLocation {
		t.Errorf("en reason %q", r.reason)
	}
}

func TestEventsFireInOrderOverOneDay(t *testing.T) {
	loc := berlin(t)
	start := time.Date(2026, 6, 21, 0, 0, 0, 0, loc)
	e, out, clk := newTestEngine(t, start, berlinLat, berlinLon, "Europe/Berlin")
	// Advance in real engine steps: the wake time, then a tick there.
	end := time.Date(2026, 6, 22, 0, 5, 0, 0, loc)
	for steps := 0; clk.t.Before(end); steps++ {
		if steps > 5000 {
			t.Fatal("too many steps")
		}
		next := e.wake(clk.t)
		if !next.After(clk.t) {
			t.Fatalf("wake %v not after now %v", next, clk.t)
		}
		clk.t = next.Add(50 * time.Millisecond)
		e.tick(clk.t)
	}
	want := []string{"nautical_dawn", "civil_dawn", "sunrise", "solar_noon", "sunset", "civil_dusk", "nautical_dusk"}
	if got := out.events(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("events = %v, want %v", got, want)
	}
	// Seq increases with every event (the same event twice in a row is told apart).
	seq := 0
	for _, r := range out.all {
		if r.id == capEvent {
			s := r.value.(map[string]any)["seq"].(int)
			if s != seq+1 {
				t.Errorf("seq %d after %d", s, seq)
			}
			seq = s
		}
	}
}

func TestEventFiresAtItsInstantNotAtTheNextMinute(t *testing.T) {
	loc := berlin(t)
	e, _, clk := newTestEngine(t, time.Date(2026, 6, 21, 4, 40, 10, 0, loc), berlinLat, berlinLon, "Europe/Berlin")
	rise := e.dayOf(clk.t).times[3]
	if !rise.ok {
		t.Fatal("no sunrise")
	}
	w := e.wake(clk.t)
	if !w.Equal(rise.t) && !w.Before(rise.t) {
		t.Errorf("wake %v after the sunrise %v", w, rise.t)
	}
	if w.After(clk.t.Truncate(time.Minute).Add(time.Minute)) {
		t.Errorf("wake %v later than the next minute", w)
	}
	// Right before the sunrise the next wake is the sunrise itself.
	clk.t = rise.t.Add(-2 * time.Second)
	if w := e.wake(clk.t); !w.Equal(rise.t) {
		t.Errorf("wake %v, want the sunrise %v", w, rise.t)
	}
}

func TestMidnightRolloverRecomputesTheTimes(t *testing.T) {
	loc := berlin(t)
	e, out, clk := newTestEngine(t, time.Date(2026, 6, 21, 23, 58, 0, 0, loc), berlinLat, berlinLon, "Europe/Berlin")
	before := out.value(t, "sunrise").(string)
	if !strings.HasPrefix(before, "2026-06-21T04:4") {
		t.Fatalf("sunrise before midnight %s", before)
	}
	clk.t = time.Date(2026, 6, 21, 23, 59, 30, 0, loc)
	e.tick(clk.t)
	if got := out.value(t, "sunrise").(string); got != before {
		t.Errorf("sunrise changed before midnight: %s", got)
	}
	clk.t = time.Date(2026, 6, 22, 0, 0, 30, 0, loc)
	e.tick(clk.t)
	after := out.value(t, "sunrise").(string)
	if !strings.HasPrefix(after, "2026-06-22T04:4") || after == before {
		t.Errorf("sunrise after midnight %s (before %s)", after, before)
	}
	if got := out.value(t, "sunset").(string); !strings.HasPrefix(got, "2026-06-22T") {
		t.Errorf("sunset after midnight %s", got)
	}
}

func TestEventsAcrossMidnightAndGaps(t *testing.T) {
	loc := berlin(t)
	// A span over midnight collects the events of both days, in order.
	e, _, _ := newTestEngine(t, time.Date(2026, 6, 21, 23, 0, 0, 0, loc), berlinLat, berlinLon, "Europe/Berlin")
	evs := e.eventsBetween(time.Date(2026, 6, 21, 23, 30, 0, 0, loc), time.Date(2026, 6, 22, 5, 0, 0, 0, loc))
	var names []string
	for _, ev := range evs {
		names = append(names, ev.event)
	}
	if strings.Join(names, ",") != "nautical_dusk,nautical_dawn,civil_dawn,sunrise" {
		t.Errorf("events over midnight = %v", names)
	}

	// A long gap (suspended host): events in between are not fired.
	out, clk := newFakeOut(), &clock{t: time.Date(2026, 6, 21, 3, 0, 0, 0, loc)}
	e2 := newEngine(out, clk.now, "de")
	e2.setLocation(berlinLat, berlinLon, "Europe/Berlin", true)
	clk.t = time.Date(2026, 6, 21, 14, 0, 0, 0, loc)
	e2.tick(clk.t)
	if got := out.events(); len(got) != 0 {
		t.Errorf("events after an 11 hour gap: %v", got)
	}
	// Normal operation continues afterwards.
	clk.t = time.Date(2026, 6, 21, 21, 40, 0, 0, loc)
	e2.tick(time.Date(2026, 6, 21, 21, 30, 0, 0, loc))
	e2.tick(clk.t)
	if got := out.events(); strings.Join(got, ",") != "sunset" {
		t.Errorf("events = %v, want sunset", got)
	}
}

func TestNoEventsForThePastOnStartAndLocationChange(t *testing.T) {
	loc := berlin(t)
	// Start in the evening: nothing of the morning fires.
	e, out, clk := newTestEngine(t, time.Date(2026, 6, 21, 20, 0, 0, 0, loc), berlinLat, berlinLon, "Europe/Berlin")
	if got := out.events(); len(got) != 0 {
		t.Fatalf("events at start: %v", got)
	}
	// A location change moves every time; the engine reports again at once
	// and does not fire what lies between the old and the new instants.
	before := out.value(t, "sunrise").(string)
	clk.t = time.Date(2026, 6, 21, 20, 0, 30, 0, loc)
	e.setLocation(40.71, -74.0, "America/New_York", true) // New York
	after := out.value(t, "sunrise").(string)
	if after == before || !strings.HasSuffix(after, "-04:00") {
		t.Errorf("sunrise before %s, after the location change %s", before, after)
	}
	if got := out.events(); len(got) != 0 {
		t.Errorf("events after the location change: %v", got)
	}
	// And the location can disappear again.
	e.setLocation(0, 0, "", false)
	if r := out.cur[capElev]; r.avail != pluginsdk.Unavailable {
		t.Errorf("elevation after the location was removed: %+v", r)
	}
	e.setLocation(berlinLat, berlinLon, "Europe/Berlin", true)
	if r := out.cur[capElev]; r.avail != pluginsdk.Available {
		t.Errorf("elevation after the location is back: %+v", r)
	}
}

func TestUnchangedStatesAreNotReportedAgain(t *testing.T) {
	loc := berlin(t)
	e, out, clk := newTestEngine(t, time.Date(2026, 6, 21, 12, 0, 0, 0, loc), berlinLat, berlinLon, "Europe/Berlin")
	n := len(out.all)
	clk.t = clk.t.Add(time.Minute)
	e.tick(clk.t)
	// Only elevation and azimuth move within a minute at noon.
	if d := len(out.all) - n; d > 2 {
		t.Errorf("%d states reported for one idle minute, want elevation and azimuth at most", d)
	}
}

func TestDeviceDescription(t *testing.T) {
	out := newFakeOut()
	e := newEngine(out, time.Now, "de")
	d := e.device()
	if d.Name != "Sonne" || d.ExternalID != deviceID {
		t.Errorf("device %q %q", d.ExternalID, d.Name)
	}
	types := map[string]string{}
	for _, c := range d.Capabilities {
		if c.ExternalID == "" || c.Name == "" || c.Key != c.ExternalID {
			t.Errorf("capability %+v", c)
		}
		types[c.ExternalID] = c.Type
	}
	if len(d.Capabilities) != 17 {
		t.Errorf("%d capabilities, want 17", len(d.Capabilities))
	}
	for id, want := range map[string]string{capAbove: "binary_sensor", capElev: "sensor", capAzimuth: "sensor",
		capPhase: "sensor", capLength: "sensor", capEvent: "event", "sunrise": "sensor", capNextSet: "sensor"} {
		if types[id] != want {
			t.Errorf("%s has type %q, want %q", id, types[id], want)
		}
	}
	for _, c := range d.Capabilities {
		isTime := c.ExternalID == capNextRise || c.ExternalID == capNextSet || strings.HasPrefix(c.ExternalID, "dawn_") ||
			strings.HasPrefix(c.ExternalID, "dusk_") || c.ExternalID == "sunrise" || c.ExternalID == "sunset" || c.ExternalID == "solar_noon"
		if isTime != (c.DisplayHint == "timestamp") {
			t.Errorf("%s: display hint %q", c.ExternalID, c.DisplayHint)
		}
	}
	// Names exist in both languages for every capability.
	for _, tx := range []langTexts{textsDE, textsEN} {
		for _, c := range d.Capabilities {
			if tx.names[c.ExternalID] == "" {
				t.Errorf("no name for %s in %q", c.ExternalID, tx.deviceName)
			}
		}
		for _, p := range []string{phaseNight, phaseAstronomical, phaseNautical, phaseCivil, phaseDay} {
			if tx.phases[p] == "" {
				t.Errorf("no label for %s", p)
			}
		}
	}
	// The event capability lists the events it fires.
	var evs []string
	for _, c := range d.Capabilities {
		if c.ExternalID == capEvent {
			evs = c.Attributes["events"].([]string)
		}
	}
	if len(evs) != 9 || evs[0] != "astronomical_dawn" || evs[3] != "sunrise" || evs[4] != "solar_noon" || evs[8] != "astronomical_dusk" {
		t.Errorf("events %v", evs)
	}
}
