package automations

import (
	"testing"
	"time"
)

// A time trigger with several times fires at each of them, on the chosen
// weekdays only; the list order does not matter.
func TestTimeTriggerSeveralTimes(t *testing.T) {
	berlin := mustLoc(t, "Europe/Berlin")
	// 2026-11-21 is a Saturday.
	start := time.Date(2026, 11, 21, 12, 0, 0, 0, berlin)
	n := Node{Type: "time", Times: []string{"20:00", "08:00"}, Weekdays: []string{"mon", "tue"}}
	clock, _, f, _ := armTest(t, start, Geo{Loc: berlin}, n)
	clock.Advance(4 * 24 * time.Hour) // until Wednesday 25th 12:00
	at := func(d, h int) time.Time { return time.Date(2026, 11, d, h, 0, 0, 0, berlin) }
	wantTimes(t, f.times(), at(23, 8), at(23, 20), at(24, 8), at(24, 20))
	if n := clock.pending(); n != 1 {
		t.Fatalf("%d timers pending, want 1", n)
	}
}

// At and a one-element Times mean the same.
func TestTimeTriggerAtEqualsTimes(t *testing.T) {
	berlin := mustLoc(t, "Europe/Berlin")
	start := time.Date(2026, 6, 1, 12, 0, 0, 0, berlin)
	run := func(n Node) []time.Time {
		clock, _, f, _ := armTest(t, start, Geo{Loc: berlin}, n)
		clock.Advance(48 * time.Hour)
		return f.times()
	}
	a := run(Node{Type: "time", At: "07:15"})
	b := run(Node{Type: "time", Times: []string{"07:15"}})
	wantTimes(t, b, a...)
}

// Two times that both fall into the skipped hour of the spring-forward day
// fire once, at the first valid minute.
func TestTimeTriggerSeveralTimesDST(t *testing.T) {
	berlin := mustLoc(t, "Europe/Berlin")
	at := func(y int, m time.Month, d, h, mi int) time.Time { return time.Date(y, m, d, h, mi, 0, 0, berlin) }
	clock, _, f, _ := armTest(t, at(2026, 3, 28, 12, 0), Geo{Loc: berlin}, Node{Type: "time", Times: []string{"02:15", "02:45", "08:00"}})
	clock.Advance(24 * time.Hour)
	wantTimes(t, f.times(), at(2026, 3, 29, 3, 0), at(2026, 3, 29, 8, 0))
}

func TestValidateTimeTrigger(t *testing.T) {
	def := func(trig string) string { return eventDef(trig, ``, okAction) }
	ok := func(trig string) {
		t.Helper()
		if err := Validate(rule(def(trig)), newRefs()); err != nil {
			t.Errorf("%s: %v", trig, err)
		}
	}
	bad := func(trig, code, path string) {
		t.Helper()
		err := Validate(rule(def(trig)), newRefs())
		wantCode(t, err, code)
		var e *Error
		if errorsAs(err, &e) && e.Path != path {
			t.Errorf("%s: path %q, want %q", trig, e.Path, path)
		}
	}
	ok(`{"type":"time","at":"08:00"}`)
	ok(`{"type":"time","times":["08:00","20:00"],"weekdays":["mon"]}`)
	bad(`{"type":"time"}`, CodeMissingField, "triggers[0].at")
	bad(`{"type":"time","at":"08:00","times":["20:00"]}`, CodeInvalidValue, "triggers[0].times")
	bad(`{"type":"time","times":["08:00","25:00"]}`, CodeInvalidValue, "triggers[0].times[1]")
	bad(`{"type":"time","times":["08:00","08:00"]}`, CodeInvalidValue, "triggers[0].times[1]")
}
