package automations

import (
	"slices"
	"sync"
	"time"
)

// Timer is a started timer of a Clock.
type Timer interface{ Stop() bool }

// Clock is the engine's time source: for_seconds, delay and wait timeouts
// and the time, sun and interval triggers run on it (replaced in tests).
type Clock interface {
	Now() time.Time
	AfterFunc(d time.Duration, f func()) Timer
}

type realClock struct{}

func (realClock) Now() time.Time                            { return time.Now() }
func (realClock) AfterFunc(d time.Duration, f func()) Timer { return time.AfterFunc(d, f) }

// maxSleep bounds one timer: the next occurrence is recomputed at least
// hourly, so a jump of the wall clock (NTP, resume from sleep) cannot make
// a trigger fire hours off.
const maxSleep = time.Hour

// Reasons of a skipped sun trigger.
const (
	ReasonNoLocation = "no_location"  // no coordinates configured
	ReasonNoSunEvent = "no_sun_event" // polar day or night
)

// scheduler is the built-in TriggerSource for time, sun and interval
// triggers. Each armed trigger owns one timer on the clock.
type scheduler struct {
	clock Clock
	geo   func() Geo
	// skipped records a sun occurrence that cannot happen (once per day).
	skipped func(a Automation, idx int, n Node, reason string, at time.Time)

	mu      sync.Mutex
	entries map[*schedEntry]struct{}
}

func newScheduler(c Clock, geo func() Geo, skipped func(Automation, int, Node, string, time.Time)) *scheduler {
	return &scheduler{clock: c, geo: geo, skipped: skipped, entries: map[*schedEntry]struct{}{}}
}

// schedEntry is one armed trigger.
type schedEntry struct {
	s    *scheduler
	a    Automation
	idx  int
	n    Node
	fire func(TriggerInfo)

	anchor time.Time // interval: when it was armed

	mu      sync.Mutex
	timer   Timer
	gen     int       // invalidates timers of earlier schedules
	last    time.Time // the occurrence fired last
	skipDay string    // local date whose skip was traced
	stopped bool
}

// Arm implements TriggerSource.
func (s *scheduler) Arm(a Automation, idx int, n Node, fire func(TriggerInfo)) (func(), bool) {
	switch n.Type {
	case "time", "sun", "interval":
	default:
		return nil, false
	}
	e := &schedEntry{s: s, a: a, idx: idx, n: n, fire: fire, anchor: s.clock.Now()}
	s.mu.Lock()
	s.entries[e] = struct{}{}
	s.mu.Unlock()
	e.schedule()
	return e.stop, true
}

func (e *schedEntry) stop() {
	e.mu.Lock()
	e.stopped = true
	if e.timer != nil {
		e.timer.Stop()
		e.timer = nil
	}
	e.mu.Unlock()
	e.s.mu.Lock()
	delete(e.s.entries, e)
	e.s.mu.Unlock()
}

func (s *scheduler) reschedule() {
	s.mu.Lock()
	list := make([]*schedEntry, 0, len(s.entries))
	for e := range s.entries {
		if e.n.Type != "interval" {
			list = append(list, e)
		}
	}
	s.mu.Unlock()
	for _, e := range list {
		e.schedule()
	}
}

// schedule (re)starts the entry's timer for its next occurrence.
func (e *schedEntry) schedule() {
	e.mu.Lock()
	if e.stopped {
		e.mu.Unlock()
		return
	}
	// Read under e.mu, so a concurrent schedule cannot compute from an
	// older time or location and win.
	now := e.s.clock.Now()
	g := e.s.geo()
	if e.timer != nil {
		e.timer.Stop()
		e.timer = nil
	}
	e.gen++
	gen := e.gen
	from := now
	if e.last.After(from) {
		from = e.last
	}
	var next, wake time.Time
	var skip string
	switch e.n.Type {
	case "time":
		next = nextTimesOccurrence(from, g.Loc, e.n.timeList(), e.n.Weekdays)
		wake = next
	case "interval":
		step := time.Duration(e.n.Minutes) * time.Minute
		k := from.Sub(e.anchor)/step + 1
		if k < 1 {
			k = 1
		}
		next = e.anchor.Add(k * step)
		wake = next
	case "sun":
		next, skip = nextSunOccurrence(from, now, g, e.n)
		// Wake at local midnight in any case, to trace the skip of the
		// new day and to notice a day that has events again.
		wake = nextLocalMidnight(now, g.Loc)
		if !next.IsZero() && next.Before(wake) {
			wake = next
		}
	}
	var trace string
	if skip != "" {
		day := now.In(g.Loc).Format("2006-01-02")
		if e.skipDay != day {
			e.skipDay = day
			trace = skip
		}
	}
	d := wake.Sub(now)
	if d < 0 {
		d = 0
	}
	if d > maxSleep {
		d = maxSleep
	}
	e.timer = e.s.clock.AfterFunc(d, func() { e.wake(gen, next) })
	e.mu.Unlock()
	if trace != "" {
		e.s.skipped(e.a, e.idx, e.n, trace, now)
	}
}

// wake runs when the timer of schedule generation gen is due: it fires
// next if that has come, and schedules the following occurrence.
func (e *schedEntry) wake(gen int, next time.Time) {
	e.mu.Lock()
	if e.stopped || e.gen != gen {
		e.mu.Unlock()
		return
	}
	now := e.s.clock.Now()
	due := !next.IsZero() && !now.Before(next)
	if due {
		e.last = next
	}
	e.mu.Unlock()
	if due {
		e.fire(TriggerInfo{Type: e.n.Type, Index: e.idx, Event: e.n.Event, At: next})
	}
	e.schedule()
}

// timeList is the times of day of a time trigger: At or Times, valid ones
// only, without duplicates, in order.
func (n Node) timeList() []string {
	var out []string
	for _, s := range append([]string{n.At}, n.Times...) {
		if timeRe.MatchString(s) && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	slices.Sort(out)
	return out
}

// nextTimesOccurrence is the first occurrence after from of any of the
// times (HH:MM); each is placed on the local clock on its own (see
// wallInstant), so the daylight saving rules are those of a single time.
func nextTimesOccurrence(from time.Time, loc *time.Location, times, weekdays []string) time.Time {
	var next time.Time
	for _, at := range times {
		if t := nextTimeOccurrence(from, loc, at, weekdays); !t.IsZero() && (next.IsZero() || t.Before(next)) {
			next = t
		}
	}
	return next
}

// nextTimeOccurrence is the first occurrence after from of "at" (HH:MM) in
// loc on one of weekdays (empty: every day).
func nextTimeOccurrence(from time.Time, loc *time.Location, at string, weekdays []string) time.Time {
	mins, ok := minutesOf(at)
	if !ok {
		return time.Time{}
	}
	y, m, d := from.In(loc).Date()
	for i := 0; i < 9; i++ {
		day := time.Date(y, m, d+i, 12, 0, 0, 0, loc)
		if len(weekdays) > 0 && !slices.Contains(weekdays, weekdayCode(day)) {
			continue
		}
		if c := wallInstant(day, mins, loc); c.After(from) {
			return c
		}
	}
	return time.Time{}
}

func weekdayCode(t time.Time) string {
	return [...]string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}[t.Weekday()]
}

// wallInstant is the instant the local clock of day first shows mins
// (minutes after midnight). A time that does not exist (spring forward)
// is the first valid minute after it; one that occurs twice (fall back)
// is its first occurrence.
func wallInstant(day time.Time, mins int, loc *time.Location) time.Time {
	y, m, d := day.Date()
	start := time.Date(y, m, d, 0, 0, 0, 0, loc)
	next := time.Date(y, m, d+1, 0, 0, 0, 0, loc)
	_, o1 := start.Zone()
	_, o2 := next.Zone()
	if o1 == o2 {
		return time.Date(y, m, d, mins/60, mins%60, 0, 0, loc)
	}
	// A day with a transition: walk its minutes.
	for t := start; t.Before(next.Add(time.Hour)); t = t.Add(time.Minute) {
		ty, tm, td := t.Date()
		if ty != y || tm != m || td != d || t.Hour()*60+t.Minute() >= mins {
			return t
		}
	}
	return next
}

func nextLocalMidnight(now time.Time, loc *time.Location) time.Time {
	y, m, d := now.In(loc).Date()
	return time.Date(y, m, d+1, 0, 0, 0, 0, loc)
}

// nextSunOccurrence is the first sun event of n after from. skip is a
// reason code if the local day of now has no such event (traced by the
// caller, once per day).
func nextSunOccurrence(from, now time.Time, g Geo, n Node) (next time.Time, skip string) {
	if !g.Set {
		return time.Time{}, ReasonNoLocation
	}
	offset := time.Duration(n.OffsetMinutes) * time.Minute
	y, m, d := from.In(g.Loc).Date()
	for i := -1; i <= 3; i++ {
		day := time.Date(y, m, d+i, 12, 0, 0, 0, g.Loc)
		t, ok := sunEventOf(day, g, n.Event)
		if !ok {
			continue
		}
		if t = t.Add(offset); t.After(from) && (next.IsZero() || t.Before(next)) {
			next = t
		}
	}
	if _, ok := sunEventOf(now, g, n.Event); !ok {
		skip = ReasonNoSunEvent
	}
	return next, skip
}

// sunEventOf is sunrise or sunset (event) of the local day of t.
func sunEventOf(t time.Time, g Geo, event string) (time.Time, bool) {
	rise, set, ok := SunTimes(t, g.Lat, g.Lon, g.Loc)
	if !ok {
		return time.Time{}, false
	}
	if event == "sunrise" {
		return rise, true
	}
	return set, true
}
