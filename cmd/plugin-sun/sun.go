package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"sync"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"

	"smarthome/internal/solar"
)

// reporter is what the sun device needs of the SDK client.
type reporter interface {
	UpsertDevice(d pluginsdk.Device) error
	StateWithReason(extCapID string, avail pluginsdk.Availability, reason string, reported any) error
	Logf(level, format string, args ...any)
}

const deviceID = "sun"

// Capability IDs (also their keys).
const (
	capAbove    = "above_horizon"
	capElev     = "elevation"
	capAzimuth  = "azimuth"
	capPhase    = "phase"
	capNextRise = "next_sunrise"
	capNextSet  = "next_sunset"
	capLength   = "day_length"
	capEvent    = "event"
)

// Phases (state of capPhase); the raw values stay English, the labels
// follow the system language.
const (
	phaseNight        = "night"
	phaseAstronomical = "astronomical_twilight"
	phaseNautical     = "nautical_twilight"
	phaseCivil        = "civil_twilight"
	phaseDay          = "day"
)

// Elevations (degrees) the phases begin at.
const (
	elevCivil        = 90 - solar.ZenithCivil
	elevNautical     = 90 - solar.ZenithNautical
	elevAstronomical = 90 - solar.ZenithAstronomical
)

// phaseOf is the phase of the sun at the given elevation.
func phaseOf(elevation float64) string {
	switch {
	case elevation > solar.HorizonElevation:
		return phaseDay
	case elevation > elevCivil:
		return phaseCivil
	case elevation > elevNautical:
		return phaseNautical
	case elevation > elevAstronomical:
		return phaseAstronomical
	}
	return phaseNight
}

// timeSpec is one time of the day: a capability that reports it and the
// event fired when it is reached.
type timeSpec struct {
	key, event string
	kind       specKind
	zenith     float64
}

type specKind int

const (
	kindDawn specKind = iota
	kindNoon
	kindDusk
)

// specs are the times of a day in the order they occur (and in which events
// of the same instant fire).
var specs = []timeSpec{
	{"dawn_astronomical", "astronomical_dawn", kindDawn, solar.ZenithAstronomical},
	{"dawn_nautical", "nautical_dawn", kindDawn, solar.ZenithNautical},
	{"dawn_civil", "civil_dawn", kindDawn, solar.ZenithCivil},
	{"sunrise", "sunrise", kindDawn, solar.ZenithSunrise},
	{"solar_noon", "solar_noon", kindNoon, 0},
	{"sunset", "sunset", kindDusk, solar.ZenithSunrise},
	{"dusk_civil", "civil_dusk", kindDusk, solar.ZenithCivil},
	{"dusk_nautical", "nautical_dusk", kindDusk, solar.ZenithNautical},
	{"dusk_astronomical", "astronomical_dusk", kindDusk, solar.ZenithAstronomical},
}

// eventNames are the values of the event capability, in the order of specs.
func eventNames() []string {
	out := make([]string, len(specs))
	for i, s := range specs {
		out[i] = s.event
	}
	return out
}

// instant is a time of a day; ok is false if it does not occur that day.
type instant struct {
	t  time.Time
	ok bool
}

// day is everything the sun does on one local calendar day.
type day struct {
	date     string // 2006-01-02 in the home's zone
	times    []instant
	noonElev float64
	length   time.Duration
}

// geo is the home's location as the engine uses it.
type geo struct {
	lat, lon float64
	zone     *time.Location
	ok       bool
}

// maxCatchup is how long a gap between two ticks may be for the events in
// between to still be fired (after a suspended host or a clock jump they are
// skipped instead: a sunrise announced hours late is wrong).
const maxCatchup = 15 * time.Minute

// engine calculates the sun's state and reports it. now is injectable for
// tests.
type engine struct {
	out    reporter
	now    func() time.Time
	locale string

	mu       sync.Mutex
	geo      geo
	days     map[string]*day
	lastSent map[string]string // capability -> what was reported last (dedup)
	lastTick time.Time
	seq      int
	next     [2]time.Time // next sunrise, next sunset (zero: not searched or none)
	nextDone [2]bool      // searched for the current location
}

func newEngine(out reporter, now func() time.Time, locale string) *engine {
	return &engine{out: out, now: now, locale: locale, days: map[string]*day{}, lastSent: map[string]string{}}
}

// setLocation applies the home's location; zone is an IANA name ("" the
// system zone). It reports immediately; the events of the time before are
// not fired.
func (e *engine) setLocation(lat, lon float64, zone string, ok bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.geo = geo{lat: lat, lon: lon, ok: ok, zone: time.Local}
	if zone != "" {
		if loc, err := time.LoadLocation(zone); err == nil {
			e.geo.zone = loc
		} else {
			e.out.Logf("warn", "unknown time zone %q, using the system zone", zone)
		}
	}
	e.days = map[string]*day{}
	e.next, e.nextDone = [2]time.Time{}, [2]bool{}
	now := e.now()
	e.lastTick = now
	e.report(now)
}

// tick reports the state at now and fires the events reached since the last
// tick.
func (e *engine) tick(now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.geo.ok && !e.lastTick.IsZero() {
		gap := now.Sub(e.lastTick)
		if gap > 0 && gap <= maxCatchup {
			for _, ev := range e.eventsBetween(e.lastTick, now) {
				e.fire(ev.event)
			}
		}
	}
	e.lastTick = now
	e.report(now)
}

type firedEvent struct {
	event string
	t     time.Time
}

// eventsBetween returns the events with from < t <= to, in order.
func (e *engine) eventsBetween(from, to time.Time) []firedEvent {
	var out []firedEvent
	// The day of from and of to (and, for long spans, all in between).
	start := e.dayStart(from)
	for d := start; ; d = d.AddDate(0, 0, 1) {
		y, m, dd := d.Date()
		if time.Date(y, m, dd, 0, 0, 0, 0, e.geo.zone).After(to) {
			break
		}
		dy := e.dayOf(d)
		for i, in := range dy.times {
			if in.ok && in.t.After(from) && !in.t.After(to) {
				out = append(out, firedEvent{specs[i].event, in.t})
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].t.Before(out[j].t) })
	return out
}

func (e *engine) dayStart(t time.Time) time.Time {
	y, m, d := t.In(e.geo.zone).Date()
	return time.Date(y, m, d, 12, 0, 0, 0, e.geo.zone)
}

// dayOf returns (and caches) the sun's day of the local day of t.
func (e *engine) dayOf(t time.Time) *day {
	t = t.In(e.geo.zone)
	key := t.Format("2006-01-02")
	if d, ok := e.days[key]; ok {
		return d
	}
	if len(e.days) > 8 { // a handful of days around today is all that is looked at
		e.days = map[string]*day{}
	}
	d := computeDay(t, e.geo)
	e.days[key] = d
	return d
}

func computeDay(t time.Time, g geo) *day {
	y, m, dd := t.In(g.zone).Date()
	date := time.Date(y, m, dd, 12, 0, 0, 0, g.zone)
	d := &day{date: date.Format("2006-01-02")}
	noon := solar.Noon(date, g.lat, g.lon, g.zone)
	d.noonElev, _ = solar.Position(noon, g.lat, g.lon)
	for _, s := range specs {
		var in instant
		switch s.kind {
		case kindNoon:
			in = instant{noon, true}
		case kindDawn:
			in.t, in.ok = solar.Rise(date, g.lat, g.lon, g.zone, s.zenith)
		case kindDusk:
			in.t, in.ok = solar.Set(date, g.lat, g.lon, g.zone, s.zenith)
		}
		d.times = append(d.times, in)
	}
	d.length = dayLength(d, date, g)
	return d
}

// dayLength is how long the sun is above the horizon on the day: 24 hours in
// polar day, none in polar night, and on the days a sunrise or sunset is
// missing the time up to or from midnight.
func dayLength(d *day, date time.Time, g geo) time.Duration {
	var rise, set instant
	for i, s := range specs {
		switch s.event {
		case "sunrise":
			rise = d.times[i]
		case "sunset":
			set = d.times[i]
		}
	}
	y, m, dd := date.Date()
	start := time.Date(y, m, dd, 0, 0, 0, 0, g.zone)
	end := time.Date(y, m, dd+1, 0, 0, 0, 0, g.zone)
	switch {
	case rise.ok && set.ok:
		if l := set.t.Sub(rise.t); l >= 0 {
			return l
		}
		return end.Sub(rise.t) + set.t.Sub(start) // the sun is up around midnight
	case rise.ok:
		return end.Sub(rise.t)
	case set.ok:
		return set.t.Sub(start)
	case d.noonElev > solar.HorizonElevation:
		return end.Sub(start)
	}
	return 0
}

// nextOccurrence finds the next sunrise (i = 0) or sunset (i = 1) after now,
// looking up to a year ahead; zero if there is none.
func (e *engine) nextOccurrence(now time.Time, i int) time.Time {
	if e.nextDone[i] && (e.next[i].IsZero() || now.Before(e.next[i])) {
		return e.next[i]
	}
	idx := 3 // sunrise in specs
	if i == 1 {
		idx = 5
	}
	e.next[i], e.nextDone[i] = time.Time{}, true
	base := e.dayStart(now)
	for n := 0; n <= 400; n++ {
		d := e.dayOf(base.AddDate(0, 0, n))
		if in := d.times[idx]; in.ok && in.t.After(now) {
			e.next[i] = in.t
			break
		}
	}
	return e.next[i]
}

// fire reports a sun event.
func (e *engine) fire(name string) {
	e.seq++
	if err := e.out.StateWithReason(capEvent, pluginsdk.Available, "",
		map[string]any{"event": name, "seq": e.seq}); err != nil {
		e.out.Logf("warn", "report event %s: %v", name, err)
	}
}

// wake returns when the next tick is due: the next full minute or an event
// before it, whichever comes first.
func (e *engine) wake(now time.Time) time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	next := now.Truncate(time.Minute).Add(time.Minute)
	if e.geo.ok {
		if evs := e.eventsBetween(now, next); len(evs) > 0 {
			next = evs[0].t
		}
	}
	return next
}

// sendState reports a state unless it equals what was reported last.
func (e *engine) sendState(id string, avail pluginsdk.Availability, reason string, value any) {
	b, _ := json.Marshal(value)
	sig := fmt.Sprintf("%s|%s|%s", avail, reason, b)
	if e.lastSent[id] == sig {
		return
	}
	if err := e.out.StateWithReason(id, avail, reason, value); err != nil {
		e.out.Logf("warn", "report %s: %v", id, err)
		return
	}
	e.lastSent[id] = sig
}

// report sends the state of every capability but the event.
func (e *engine) report(now time.Time) {
	tx := texts(e.locale)
	if !e.geo.ok {
		for _, id := range stateCapabilities() {
			e.sendState(id, pluginsdk.Unavailable, tx.noLocation, nil)
		}
		return
	}
	g := e.geo
	elev, az := solar.Position(now, g.lat, g.lon)
	e.sendState(capAbove, pluginsdk.Available, "", map[string]any{"on": elev > solar.HorizonElevation})
	e.sendState(capElev, pluginsdk.Available, "", map[string]any{"value": round(elev, 1)})
	e.sendState(capAzimuth, pluginsdk.Available, "", map[string]any{"value": round(az, 1)})
	e.sendState(capPhase, pluginsdk.Available, "", map[string]any{"value": phaseOf(elev)})

	d := e.dayOf(now)
	for i, s := range specs {
		if in := d.times[i]; in.ok {
			e.sendState(s.key, pluginsdk.Available, "", map[string]any{"value": in.t.Format(time.RFC3339)})
		} else {
			e.sendState(s.key, pluginsdk.Unavailable, tx.missing(s, d.noonElev), nil)
		}
	}
	e.sendState(capLength, pluginsdk.Available, "", map[string]any{"value": round(d.length.Minutes(), 0)})
	for i, id := range []string{capNextRise, capNextSet} {
		if t := e.nextOccurrence(now, i); !t.IsZero() {
			e.sendState(id, pluginsdk.Available, "", map[string]any{"value": t.Format(time.RFC3339)})
		} else {
			e.sendState(id, pluginsdk.Unavailable, tx.noNext, nil)
		}
	}
}

func round(v float64, decimals int) float64 {
	p := math.Pow(10, float64(decimals))
	return math.Round(v*p) / p
}

// stateCapabilities are the capabilities with a state of their own (all but
// the event).
func stateCapabilities() []string {
	ids := []string{capAbove, capElev, capAzimuth, capPhase}
	for _, s := range specs {
		ids = append(ids, s.key)
	}
	return append(ids, capLength, capNextRise, capNextSet)
}

// run ticks every minute and at every event until ctx ends.
func (e *engine) run(ctx context.Context) {
	for {
		now := e.now()
		wait := e.wake(now).Sub(now) + 50*time.Millisecond // never wake just before the instant
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
			e.tick(e.now())
		}
	}
}

// device describes the sun device with all its capabilities.
func (e *engine) device() pluginsdk.Device {
	tx := texts(e.locale)
	caps := []pluginsdk.Capability{
		{ExternalID: capAbove, Key: capAbove, Name: tx.name(capAbove), Type: pluginsdk.TypeBinarySensor},
		{ExternalID: capElev, Key: capElev, Name: tx.name(capElev), Type: pluginsdk.TypeSensor,
			Attributes: map[string]any{"unit": "°"}},
		{ExternalID: capAzimuth, Key: capAzimuth, Name: tx.name(capAzimuth), Type: pluginsdk.TypeSensor,
			Attributes: map[string]any{"unit": "°"}},
		{ExternalID: capPhase, Key: capPhase, Name: tx.name(capPhase), Type: pluginsdk.TypeSensor,
			Attributes: map[string]any{"value_labels": tx.phaseLabels()}},
	}
	for _, s := range specs {
		caps = append(caps, pluginsdk.Capability{ExternalID: s.key, Key: s.key, Name: tx.name(s.key),
			Type: pluginsdk.TypeSensor, DisplayHint: "timestamp"})
	}
	caps = append(caps,
		pluginsdk.Capability{ExternalID: capNextRise, Key: capNextRise, Name: tx.name(capNextRise),
			Type: pluginsdk.TypeSensor, DisplayHint: "timestamp"},
		pluginsdk.Capability{ExternalID: capNextSet, Key: capNextSet, Name: tx.name(capNextSet),
			Type: pluginsdk.TypeSensor, DisplayHint: "timestamp"},
		pluginsdk.Capability{ExternalID: capLength, Key: capLength, Name: tx.name(capLength), Type: pluginsdk.TypeSensor,
			Attributes: map[string]any{"unit": "min"}},
		pluginsdk.Capability{ExternalID: capEvent, Key: capEvent, Name: tx.name(capEvent), Type: pluginsdk.TypeEvent,
			Attributes: map[string]any{"events": eventNames()}},
	)
	return pluginsdk.Device{ExternalID: deviceID, Name: tx.deviceName, Manufacturer: "HomeSphere", Model: tx.deviceName,
		Capabilities: caps}
}
