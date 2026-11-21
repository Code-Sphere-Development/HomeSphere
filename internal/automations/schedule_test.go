package automations

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"smarthome/internal/settings"
	"smarthome/internal/store"
)

func mustLoc(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Skipf("time zone data %s unavailable: %v", name, err)
	}
	return loc
}

// TestSunTimesBerlin checks the NOAA calculation against published sunrise
// and sunset times for Berlin (52.52 N, 13.405 E), taken from
// timeanddate.com/sun/germany/berlin (summer and winter solstice, rounded
// to the minute): 2026-06-21 04:43 / 21:33 CEST, 2026-12-21 08:15 / 15:54 CET.
// The tolerance is 2 minutes.
func TestSunTimesBerlin(t *testing.T) {
	berlin := mustLoc(t, "Europe/Berlin")
	for _, c := range []struct {
		date, rise, set string
	}{
		{"2026-06-21", "04:43", "21:33"},
		{"2026-12-21", "08:15", "15:54"},
	} {
		day, _ := time.ParseInLocation("2006-01-02", c.date, berlin)
		rise, set, ok := SunTimes(day, 52.52, 13.405, berlin)
		if !ok {
			t.Fatalf("%s: no sun times", c.date)
		}
		for _, x := range []struct {
			name string
			got  time.Time
			want string
		}{{"sunrise", rise, c.rise}, {"sunset", set, c.set}} {
			want, _ := time.ParseInLocation("2006-01-02 15:04", c.date+" "+x.want, berlin)
			if d := x.got.Sub(want); d < -2*time.Minute || d > 2*time.Minute {
				t.Errorf("%s %s = %s, want %s +-2m", c.date, x.name, x.got.Format("15:04:05"), x.want)
			}
		}
	}
}

func TestSunTimesFarEast(t *testing.T) {
	// The local day's event may lie on another UTC day (Auckland, UTC+13 in
	// summer): sunrise must still fall on the requested local date.
	akl := mustLoc(t, "Pacific/Auckland")
	day := time.Date(2026, 1, 10, 12, 0, 0, 0, akl)
	rise, set, ok := SunTimes(day, -36.85, 174.76, akl)
	if !ok || rise.Day() != 10 || set.Day() != 10 || rise.Hour() < 5 || rise.Hour() > 7 {
		t.Fatalf("Auckland: %v %v %v", rise, set, ok)
	}
}

func TestPolarSunTimes(t *testing.T) {
	oslo := mustLoc(t, "Europe/Oslo")
	for _, d := range []time.Time{time.Date(2026, 6, 21, 12, 0, 0, 0, oslo), time.Date(2026, 12, 21, 12, 0, 0, 0, oslo)} {
		if _, _, ok := SunTimes(d, 69.65, 18.96, oslo); ok { // Tromso
			t.Errorf("%s: want no sun times (polar day / night)", d.Format("2006-01-02"))
		}
	}
}

// fired records the occurrences of a scheduler entry.
type fired struct {
	mu  sync.Mutex
	at  []time.Time
	idx []int
}

func (f *fired) fire(i TriggerInfo) {
	f.mu.Lock()
	f.at = append(f.at, i.At)
	f.idx = append(f.idx, i.Index)
	f.mu.Unlock()
}

func (f *fired) times() []time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]time.Time(nil), f.at...)
}

func armTest(t *testing.T, start time.Time, geo Geo, n Node) (*engineClock, *scheduler, *fired, func()) {
	t.Helper()
	clock := &engineClock{now: start}
	s := newScheduler(clock, func() Geo { return geo }, func(Automation, int, Node, string, time.Time) {})
	f := &fired{}
	stop, ok := s.Arm(Automation{ID: "a"}, 0, n, f.fire)
	if !ok {
		t.Fatalf("scheduler did not arm %s", n.Type)
	}
	return clock, s, f, stop
}

func wantTimes(t *testing.T, got []time.Time, want ...time.Time) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("fired %v, want %v", got, want)
	}
	for i := range want {
		if !got[i].Equal(want[i]) {
			t.Errorf("fire %d at %s, want %s", i, got[i], want[i])
		}
	}
}

// TestTimeTriggerDST: a time trigger fires exactly once per day, also on the
// days the clocks change. A time that does not exist (02:30 on the
// spring-forward day) fires at the next valid minute (03:00); a time that
// occurs twice (02:30 on the fall-back day) fires at its first occurrence.
func TestTimeTriggerDST(t *testing.T) {
	berlin := mustLoc(t, "Europe/Berlin")
	geo := Geo{Loc: berlin}
	at := func(y int, m time.Month, d, h, mi int) time.Time { return time.Date(y, m, d, h, mi, 0, 0, berlin) }
	n := Node{Type: "time", At: "02:30"}

	t.Run("spring forward", func(t *testing.T) {
		clock, _, f, _ := armTest(t, at(2026, 3, 28, 12, 0), geo, n)
		clock.Advance(24 * time.Hour) // until 29 March 12:00, after the change
		wantTimes(t, f.times(), at(2026, 3, 29, 3, 0))
		if got := f.times()[0].UTC(); got != time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC) {
			t.Errorf("fired at %s UTC", got)
		}
		clock.Advance(24 * time.Hour) // 30 March: the normal 02:30 again
		wantTimes(t, f.times(), at(2026, 3, 29, 3, 0), at(2026, 3, 30, 2, 30))
	})
	t.Run("fall back", func(t *testing.T) {
		clock, _, f, _ := armTest(t, at(2026, 10, 24, 12, 0), geo, n)
		clock.Advance(48 * time.Hour)                           // until 26 October 11:00 CET, past the repeated hour
		first := time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC) // 02:30 CEST
		next := at(2026, 10, 26, 2, 30)
		wantTimes(t, f.times(), first, next)
	})
	t.Run("ordinary day", func(t *testing.T) {
		clock, _, f, _ := armTest(t, at(2026, 6, 1, 12, 0), geo, n)
		clock.Advance(72 * time.Hour)
		wantTimes(t, f.times(), at(2026, 6, 2, 2, 30), at(2026, 6, 3, 2, 30), at(2026, 6, 4, 2, 30))
	})
}

func TestWeekdays(t *testing.T) {
	berlin := mustLoc(t, "Europe/Berlin")
	// 2026-11-21 is a Saturday.
	start := time.Date(2026, 11, 21, 12, 0, 0, 0, berlin)
	clock, _, f, _ := armTest(t, start, Geo{Loc: berlin}, Node{Type: "time", At: "07:00", Weekdays: []string{"mon", "wed"}})
	clock.Advance(9 * 24 * time.Hour)
	at := func(d int) time.Time { return time.Date(2026, 11, d, 7, 0, 0, 0, berlin) }
	wantTimes(t, f.times(), at(23), at(25), at(30))
}

func TestIntervalTrigger(t *testing.T) {
	start := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
	clock, s, f, stop := armTest(t, start, Geo{Loc: time.UTC}, Node{Type: "interval", Minutes: 15})
	clock.Advance(14 * time.Minute)
	wantTimes(t, f.times())
	clock.Advance(46 * time.Minute) // 60 minutes in
	wantTimes(t, f.times(), start.Add(15*time.Minute), start.Add(30*time.Minute), start.Add(45*time.Minute), start.Add(60*time.Minute))
	s.reschedule() // a location change keeps the phase and does not double the timers
	if n := clock.pending(); n != 1 {
		t.Fatalf("%d timers pending, want 1", n)
	}
	clock.Advance(15 * time.Minute)
	if n := len(f.times()); n != 5 {
		t.Fatalf("%d fires after reschedule, want 5", n)
	}
	stop()
	if n := clock.pending(); n != 0 {
		t.Fatalf("%d timers pending after stop", n)
	}
	clock.Advance(time.Hour)
	if n := len(f.times()); n != 5 {
		t.Fatalf("fired after stop: %d", n)
	}
}

func TestSunTrigger(t *testing.T) {
	berlin := mustLoc(t, "Europe/Berlin")
	geo := Geo{Lat: 52.52, Lon: 13.405, Loc: berlin, Set: true}
	day := time.Date(2026, 6, 21, 0, 0, 0, 0, berlin)
	rise, set, _ := SunTimes(day, geo.Lat, geo.Lon, berlin)
	clock, _, f, _ := armTest(t, day, geo, Node{Type: "sun", Event: "sunrise", OffsetMinutes: -30})
	clock.Advance(29 * time.Hour)
	wantTimes(t, f.times(), rise.Add(-30*time.Minute), mustSunTrigger(t, geo, day.AddDate(0, 0, 1), "sunrise", -30))

	clock, _, f, _ = armTest(t, day, geo, Node{Type: "sun", Event: "sunset", OffsetMinutes: 45})
	clock.Advance(23 * time.Hour)
	wantTimes(t, f.times(), set.Add(45*time.Minute))
}

func mustSunTrigger(t *testing.T, g Geo, day time.Time, event string, offset int) time.Time {
	t.Helper()
	ev, ok := sunEventOf(day, g, event)
	if !ok {
		t.Fatal("no sun event")
	}
	return ev.Add(time.Duration(offset) * time.Minute)
}

// TestPolarSunSkipped: on days without a sunrise the sun trigger does not
// fire and the skip is reported once per day, not once per wake-up.
func TestPolarSunSkipped(t *testing.T) {
	oslo := mustLoc(t, "Europe/Oslo")
	geo := Geo{Lat: 69.65, Lon: 18.96, Loc: oslo, Set: true}
	clock := &engineClock{now: time.Date(2026, 6, 21, 8, 0, 0, 0, oslo)}
	var mu sync.Mutex
	var reasons []string
	s := newScheduler(clock, func() Geo { return geo }, func(_ Automation, _ int, _ Node, reason string, _ time.Time) {
		mu.Lock()
		reasons = append(reasons, reason)
		mu.Unlock()
	})
	f := &fired{}
	stop, _ := s.Arm(Automation{ID: "a"}, 0, Node{Type: "sun", Event: "sunrise"}, f.fire)
	defer stop()
	count := func() int { mu.Lock(); defer mu.Unlock(); return len(reasons) }
	clock.Advance(10 * time.Hour) // still 21 June (hourly wake-ups)
	if count() != 1 {
		t.Fatalf("skip traced %d times on the first day, want 1", count())
	}
	clock.Advance(24 * time.Hour) // 22 June
	if count() != 2 || reasons[0] != ReasonNoSunEvent {
		t.Fatalf("skips %v, want one per day", reasons)
	}
	if len(f.times()) != 0 {
		t.Fatalf("fired on polar days: %v", f.times())
	}
}

func TestSunTriggerWithoutLocation(t *testing.T) {
	var reasons []string
	clock := &engineClock{now: time.Date(2026, 6, 21, 8, 0, 0, 0, time.UTC)}
	s := newScheduler(clock, func() Geo { return Geo{Loc: time.UTC} }, func(_ Automation, _ int, _ Node, reason string, _ time.Time) {
		reasons = append(reasons, reason)
	})
	stop, _ := s.Arm(Automation{ID: "a"}, 0, Node{Type: "sun", Event: "sunrise"}, func(TriggerInfo) { t.Error("fired") })
	defer stop()
	clock.Advance(10 * time.Hour)
	if len(reasons) != 1 || reasons[0] != ReasonNoLocation {
		t.Fatalf("reasons %v", reasons)
	}
}

// TestRescheduleOnLocationChange: a new time zone moves the next occurrence.
func TestRescheduleOnLocationChange(t *testing.T) {
	berlin, tokyo := mustLoc(t, "Europe/Berlin"), mustLoc(t, "Asia/Tokyo")
	cur := Geo{Loc: berlin}
	var mu sync.Mutex
	geo := func() Geo { mu.Lock(); defer mu.Unlock(); return cur }
	clock := &engineClock{now: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)}
	s := newScheduler(clock, geo, func(Automation, int, Node, string, time.Time) {})
	f := &fired{}
	stop, _ := s.Arm(Automation{ID: "a"}, 0, Node{Type: "time", At: "08:00"}, f.fire)
	defer stop()
	mu.Lock()
	cur = Geo{Loc: tokyo}
	mu.Unlock()
	s.reschedule()
	if n := clock.pending(); n != 1 {
		t.Fatalf("%d timers, want 1", n)
	}
	clock.Advance(24 * time.Hour)
	wantTimes(t, f.times(), time.Date(2026, 6, 2, 8, 0, 0, 0, tokyo)) // 08:00 in Tokyo, not in Berlin
}

// The engine arms time triggers of its rules, runs them, and leaves no timer
// behind when the rule is disabled or the engine closed.
func TestEngineTimeTrigger(t *testing.T) {
	f := newEngineFixture(t)
	a := f.rule(t, RunQueued, false, `{"type":"time","at":"12:30"}`, ``, fanOn)
	if n := f.clock.pending(); n != 1 {
		t.Fatalf("%d timers after install, want 1", n)
	}
	f.clock.Advance(29 * time.Minute)
	if got := f.sim.taken(); len(got) != 0 {
		t.Fatalf("ran early: %v", got)
	}
	f.clock.Advance(time.Minute)
	trs := f.waitTraces(t, a.ID, 1)
	if trs[0].Result != ResultOK {
		t.Fatalf("result %s: %s", trs[0].Result, trs[0].Error)
	}
	var info TriggerInfo
	if err := json.Unmarshal(trs[0].Trigger, &info); err != nil || info.Type != "time" || info.Index != 0 {
		t.Fatalf("trigger %s", trs[0].Trigger)
	}
	if got := f.sim.taken(); len(got) != 1 || got[0] != "fan:turn_on" {
		t.Fatalf("commands %v", got)
	}
	if _, err := f.svc.SetEnabled(context.Background(), a.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := f.eng.Reload(context.Background(), a.ID); err != nil {
		t.Fatal(err)
	}
	if n := f.clock.pending(); n != 0 {
		t.Fatalf("%d timers after disabling, want 0", n)
	}
}

func TestEngineCloseStopsScheduleTimers(t *testing.T) {
	f := newEngineFixture(t)
	f.rule(t, RunQueued, false, `{"type":"time","at":"12:30"},{"type":"interval","minutes":5},{"type":"sun","event":"sunset"}`, ``, fanOn)
	if f.clock.pending() == 0 {
		t.Fatal("no timers armed")
	}
	f.eng.Close()
	if n := f.clock.pending(); n != 0 {
		t.Fatalf("%d timers left after Close", n)
	}
}

func TestEngineSunCondition(t *testing.T) {
	f := newEngineFixture(t)
	berlin := mustLoc(t, "Europe/Berlin")
	var mu sync.Mutex
	geo := Geo{Lat: 52.52, Lon: 13.405, Loc: berlin, Set: true}
	f.eng.deps.Geo = func() Geo { mu.Lock(); defer mu.Unlock(); return geo }
	day := time.Date(2026, 6, 21, 0, 0, 0, 0, berlin)
	_, set, _ := SunTimes(day, geo.Lat, geo.Lon, berlin)
	trig := `{"type":"event","capability_id":"$button","events":["single"]}`
	after := f.rule(t, RunQueued, false, trig, `{"type":"sun","event":"sunset","when":"after","offset_minutes":-60}`, fanOn)

	f.clock.now = set.Add(-61 * time.Minute)
	f.press(t, "single")
	f.waitTraces(t, after.ID, 1)
	if tr := f.traces(t, after.ID)[0]; tr.Result != ResultConditionFalse {
		t.Fatalf("an hour before sunset-60: %s", tr.Result)
	}
	f.clock.now = set.Add(-59 * time.Minute)
	f.press(t, "single")
	waitFor(t, "second trace", func() bool { return len(f.traces(t, after.ID)) == 2 })
	if tr := f.traces(t, after.ID)[0]; tr.Result != ResultOK {
		t.Fatalf("after sunset-60: %s (%s)", tr.Result, tr.Error)
	}

	// Without coordinates (or on a polar day) the condition is undetermined.
	mu.Lock()
	geo = Geo{Loc: berlin}
	mu.Unlock()
	f.press(t, "single")
	waitFor(t, "third trace", func() bool { return len(f.traces(t, after.ID)) == 3 })
	if tr := f.traces(t, after.ID)[0]; tr.Result != ResultUndetermined {
		t.Fatalf("no location: %s", tr.Result)
	}
}

// A sun trigger that cannot happen is traced once per day, as skipped.
func TestEngineSunTriggerSkipTrace(t *testing.T) {
	f := newEngineFixture(t) // no coordinates
	a := f.rule(t, RunQueued, false, `{"type":"sun","event":"sunrise"}`, ``, fanOn)
	trs := f.waitTraces(t, a.ID, 1)
	if trs[0].Result != ResultSkipped || trs[0].Error != ReasonNoLocation {
		t.Fatalf("trace %s / %s", trs[0].Result, trs[0].Error)
	}
	f.clock.Advance(10 * time.Hour)
	f.settle(t)
	if n := len(f.traces(t, a.ID)); n != 1 {
		t.Fatalf("%d traces on the same day, want 1", n)
	}
}

func TestLocationSettings(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "l.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	st := settings.New(db)
	RegisterSettings(st)
	ctx := context.Background()
	bad := map[string]string{SettingLatitude: `91`, SettingLongitude: `-180.5`, SettingTimezone: `"Mars/Base"`}
	for k, v := range bad {
		if err := st.Check(k, json.RawMessage(v)); err == nil {
			t.Errorf("%s=%s accepted", k, v)
		}
	}
	if g := SettingsGeo(st)(); g.Set || g.Loc != nil {
		t.Fatalf("default geo %+v", g)
	}
	for k, v := range map[string]string{SettingLatitude: `52.52`, SettingLongitude: `13.405`, SettingTimezone: `"Europe/Berlin"`} {
		if err := st.SetJSON(ctx, k, json.RawMessage(v)); err != nil {
			t.Fatalf("%s: %v", k, err)
		}
	}
	g := SettingsGeo(st)()
	if !g.Set || g.Lat != 52.52 || g.Lon != 13.405 || g.Loc == nil || g.Loc.String() != "Europe/Berlin" {
		t.Fatalf("geo %+v", g)
	}
}
