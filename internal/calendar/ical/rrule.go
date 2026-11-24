package ical

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ErrUnsupported marks a recurrence rule using parts outside the supported
// subset (spec §5): such events show only their first occurrence.
var ErrUnsupported = errors.New("ical: unsupported recurrence rule")

// Freq is the FREQ of a rule.
type Freq int

// Supported frequencies.
const (
	FreqDaily Freq = iota + 1
	FreqWeekly
	FreqMonthly
	FreqYearly
)

// WeekdayNum is one BYDAY entry: N = 0 for every such weekday, otherwise
// the Nth (negative: from the end) within the month or year.
type WeekdayNum struct {
	N   int
	Day time.Weekday
}

// RRule is a parsed recurrence rule. Raw is the rule text. Unsupported is
// set by Events for a rule ParseRRule rejected; the other fields are then
// empty.
type RRule struct {
	Raw         string
	Unsupported bool
	Freq        Freq
	Interval    int
	Count       int       // 0 = no COUNT
	Until       time.Time // inclusive; zero = no UNTIL
	ByDay       []WeekdayNum
	ByMonthDay  []int
	ByMonth     []int
	BySetPos    []int
	WeekStart   time.Weekday
}

// Iteration bounds: more periods than maxPeriods counts as truncation;
// maxEmptyPeriods consecutive periods without a match end the series (a
// rule like BYMONTH=2;BYMONTHDAY=31 never matches). The empty limit is far
// above the longest real gap (Feb 29 with FREQ=DAILY: 8 years ≈ 2900 days).
const (
	maxPeriods      = 100000
	maxEmptyPeriods = 10000
)

var weekdays = map[string]time.Weekday{
	"SU": time.Sunday, "MO": time.Monday, "TU": time.Tuesday, "WE": time.Wednesday,
	"TH": time.Thursday, "FR": time.Friday, "SA": time.Saturday,
}

// ParseRRule parses an RRULE value. dtstart supplies the zone of a
// floating or DATE UNTIL. Parts outside the supported subset yield an
// error wrapping ErrUnsupported; malformed values a plain error.
func ParseRRule(s string, dtstart time.Time) (*RRule, error) {
	r := &RRule{Raw: s, Interval: 1, WeekStart: time.Monday}
	var parts [][2]string
	for _, part := range strings.Split(strings.TrimSpace(s), ";") {
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			return nil, fmt.Errorf("ical: malformed rule part %q", part)
		}
		parts = append(parts, [2]string{strings.ToUpper(strings.TrimSpace(k)), strings.ToUpper(strings.TrimSpace(v))})
	}
	// FREQ first: BYDAY ordinals and BYMONTHDAY depend on it.
	for _, p := range parts {
		if p[0] != "FREQ" {
			continue
		}
		switch p[1] {
		case "DAILY":
			r.Freq = FreqDaily
		case "WEEKLY":
			r.Freq = FreqWeekly
		case "MONTHLY":
			r.Freq = FreqMonthly
		case "YEARLY":
			r.Freq = FreqYearly
		case "HOURLY", "MINUTELY", "SECONDLY":
			return nil, fmt.Errorf("%w: FREQ=%s", ErrUnsupported, p[1])
		default:
			return nil, fmt.Errorf("ical: unknown FREQ %q", p[1])
		}
	}
	if r.Freq == 0 {
		return nil, errors.New("ical: rule without FREQ")
	}
	for _, p := range parts {
		k, v := p[0], p[1]
		var err error
		switch k {
		case "FREQ":
		case "INTERVAL":
			r.Interval, err = intIn(v, 1, 1<<20)
		case "COUNT":
			r.Count, err = intIn(v, 1, 1<<30)
		case "UNTIL":
			r.Until, err = parseUntil(v, dtstart.Location())
		case "BYMONTH":
			r.ByMonth, err = intList(v, 1, 12, false)
		case "BYMONTHDAY":
			if r.Freq == FreqWeekly {
				return nil, fmt.Errorf("%w: BYMONTHDAY with WEEKLY", ErrUnsupported)
			}
			r.ByMonthDay, err = intList(v, 1, 31, true)
		case "BYSETPOS":
			r.BySetPos, err = intList(v, 1, 366, true)
		case "BYDAY":
			r.ByDay, err = parseByDay(v, r.Freq)
		case "WKST":
			d, ok := weekdays[v]
			if !ok {
				err = fmt.Errorf("ical: bad WKST %q", v)
			}
			r.WeekStart = d
		default: // BYWEEKNO, BYYEARDAY, BYHOUR, BYMINUTE, BYSECOND, X-…
			return nil, fmt.Errorf("%w: %s", ErrUnsupported, k)
		}
		if err != nil {
			return nil, err
		}
	}
	return r, nil
}

func intIn(v string, lo, hi int) (int, error) {
	n, err := strconv.Atoi(v)
	if err != nil || n < lo || n > hi {
		return 0, fmt.Errorf("ical: bad number %q", v)
	}
	return n, nil
}

// intList parses "1,-1,15"; values must lie in lo..hi (or -hi..-lo when
// neg is allowed).
func intList(v string, lo, hi int, neg bool) ([]int, error) {
	var out []int
	for _, s := range strings.Split(v, ",") {
		n, err := strconv.Atoi(strings.TrimPrefix(s, "+"))
		if err != nil {
			return nil, fmt.Errorf("ical: bad number %q", s)
		}
		a := n
		if neg && a < 0 {
			a = -a
		}
		if a < lo || a > hi {
			return nil, fmt.Errorf("ical: number out of range %q", s)
		}
		out = append(out, n)
	}
	return out, nil
}

func parseByDay(v string, f Freq) ([]WeekdayNum, error) {
	var out []WeekdayNum
	for _, s := range strings.Split(v, ",") {
		if len(s) < 2 {
			return nil, fmt.Errorf("ical: bad BYDAY %q", s)
		}
		d, ok := weekdays[s[len(s)-2:]]
		if !ok {
			return nil, fmt.Errorf("ical: bad BYDAY %q", s)
		}
		n := 0
		if num := s[:len(s)-2]; num != "" {
			var err error
			if n, err = strconv.Atoi(strings.TrimPrefix(num, "+")); err != nil || n == 0 || n < -53 || n > 53 {
				return nil, fmt.Errorf("ical: bad BYDAY %q", s)
			}
			if f != FreqMonthly && f != FreqYearly {
				return nil, fmt.Errorf("%w: BYDAY ordinal with FREQ other than MONTHLY/YEARLY", ErrUnsupported)
			}
		}
		out = append(out, WeekdayNum{N: n, Day: d})
	}
	return out, nil
}

// parseUntil reads UNTIL: a DATE means the whole day in loc, a floating
// DATE-TIME is in loc, "Z" is UTC.
func parseUntil(v string, loc *time.Location) (time.Time, error) {
	if len(v) == 8 {
		d, err := parseDate(v)
		if err != nil {
			return time.Time{}, err
		}
		return time.Date(d.Year(), d.Month(), d.Day(), 23, 59, 59, 999999999, loc), nil
	}
	if strings.HasSuffix(v, "Z") {
		loc, v = time.UTC, v[:len(v)-1]
	}
	t, err := time.ParseInLocation("20060102T150405", v, loc)
	if err != nil {
		return time.Time{}, errBadTime
	}
	return t, nil
}

// each yields the instance starts of the rule in ascending order, starting
// with dtstart (which always counts as the first instance, RFC 5545
// §3.8.5.3), in dtstart's zone with dtstart's wall-clock time. It stops
// when yield returns false, at COUNT/UNTIL, or at the first instance at or
// after before. hint is the earliest time the caller cares about: without
// COUNT, whole periods before it are skipped. capped reports that the
// iteration bound was hit before the series ended.
func (r *RRule) each(dtstart, hint, before time.Time, yield func(time.Time) bool) (capped bool) {
	loc := dtstart.Location()
	emitted := 0
	emit := func(t time.Time) bool {
		if !r.Until.IsZero() && t.After(r.Until) {
			return false
		}
		if !t.Before(before) {
			return false
		}
		emitted++
		if r.Count > 0 && emitted > r.Count {
			return false
		}
		return yield(t)
	}
	if !emit(dtstart) {
		return false
	}

	byMonth, byMonthDay, byDay := r.ByMonth, r.ByMonthDay, r.ByDay
	if len(byMonthDay) == 0 && len(byDay) == 0 {
		switch r.Freq {
		case FreqYearly:
			if len(byMonth) == 0 {
				byMonth = []int{int(dtstart.Month())}
			}
			byMonthDay = []int{dtstart.Day()}
		case FreqMonthly:
			byMonthDay = []int{dtstart.Day()}
		case FreqWeekly:
			byDay = []WeekdayNum{{Day: dtstart.Weekday()}}
		}
	}
	interval := max(r.Interval, 1)
	d0 := time.Date(dtstart.Year(), dtstart.Month(), dtstart.Day(), 0, 0, 0, 0, time.UTC)
	if r.Freq == FreqWeekly {
		d0 = d0.AddDate(0, 0, -((int(d0.Weekday()) - int(r.WeekStart) + 7) % 7))
	}
	periodStart := func(k int) time.Time {
		switch r.Freq {
		case FreqDaily:
			return d0.AddDate(0, 0, k*interval)
		case FreqWeekly:
			return d0.AddDate(0, 0, 7*k*interval)
		case FreqMonthly:
			return time.Date(d0.Year(), d0.Month()+time.Month(k*interval), 1, 0, 0, 0, 0, time.UTC)
		default:
			return time.Date(d0.Year()+k*interval, 1, 1, 0, 0, 0, 0, time.UTC)
		}
	}
	k := 0
	if r.Count == 0 && hint.After(dtstart) {
		h := hint.In(loc)
		ta := time.Date(h.Year(), h.Month(), h.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -1)
		switch r.Freq {
		case FreqDaily:
			k = int(ta.Sub(d0).Hours()/24) / interval
		case FreqWeekly:
			k = int(ta.Sub(d0).Hours()/24) / 7 / interval
		case FreqMonthly:
			k = ((ta.Year()-d0.Year())*12 + int(ta.Month()) - int(d0.Month())) / interval
		default:
			k = (ta.Year() - d0.Year()) / interval
		}
		k = max(k, 0)
	}
	scopeYear := r.Freq == FreqYearly && len(byMonth) == 0
	empty := 0
	for periods := 0; ; periods, k = periods+1, k+1 {
		if periods >= maxPeriods {
			return true
		}
		ps := periodStart(k)
		local := time.Date(ps.Year(), ps.Month(), ps.Day(), 0, 0, 0, 0, loc)
		if !local.Before(before) || (!r.Until.IsZero() && local.After(r.Until)) {
			return false
		}
		var days []time.Time
		var end time.Time
		switch r.Freq {
		case FreqDaily:
			end = ps.AddDate(0, 0, 1)
		case FreqWeekly:
			end = ps.AddDate(0, 0, 7)
		case FreqMonthly:
			end = ps.AddDate(0, 1, 0)
		default:
			end = ps.AddDate(1, 0, 0)
		}
		for d := ps; d.Before(end); d = d.AddDate(0, 0, 1) {
			if matchDay(d, byMonth, byMonthDay, byDay, scopeYear) {
				days = append(days, d)
			}
		}
		days = applySetPos(days, r.BySetPos)
		if len(days) == 0 {
			if empty++; empty >= maxEmptyPeriods {
				return false
			}
			continue
		}
		empty = 0
		for _, d := range days {
			t := time.Date(d.Year(), d.Month(), d.Day(), dtstart.Hour(), dtstart.Minute(), dtstart.Second(), dtstart.Nanosecond(), loc)
			if !t.After(dtstart) {
				continue
			}
			if !emit(t) {
				return false
			}
		}
	}
}

// matchDay applies BYMONTH, BYMONTHDAY and BYDAY to one civil date (UTC
// midnight). BYDAY ordinals count within the year when scopeYear is set,
// otherwise within the month.
func matchDay(d time.Time, byMonth, byMonthDay []int, byDay []WeekdayNum, scopeYear bool) bool {
	if len(byMonth) > 0 && !slices.Contains(byMonth, int(d.Month())) {
		return false
	}
	dim := daysIn(d.Year(), d.Month())
	if len(byMonthDay) > 0 {
		ok := false
		for _, v := range byMonthDay {
			if v == d.Day() || (v < 0 && dim+v+1 == d.Day()) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	if len(byDay) == 0 {
		return true
	}
	var pos, neg int
	if scopeYear {
		diy := time.Date(d.Year(), 12, 31, 0, 0, 0, 0, time.UTC).YearDay()
		yd := d.YearDay()
		pos, neg = (yd-1)/7+1, -((diy-yd)/7 + 1)
	} else {
		pos, neg = (d.Day()-1)/7+1, -((dim-d.Day())/7 + 1)
	}
	for _, w := range byDay {
		if w.Day == d.Weekday() && (w.N == 0 || w.N == pos || w.N == neg) {
			return true
		}
	}
	return false
}

func daysIn(y int, m time.Month) int {
	return time.Date(y, m+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// applySetPos keeps the BYSETPOS positions of a sorted period set.
func applySetPos(days []time.Time, setPos []int) []time.Time {
	if len(setPos) == 0 || len(days) == 0 {
		return days
	}
	keep := make([]bool, len(days))
	for _, p := range setPos {
		i := p - 1
		if p < 0 {
			i = len(days) + p
		}
		if i >= 0 && i < len(days) {
			keep[i] = true
		}
	}
	var out []time.Time
	for i, d := range days {
		if keep[i] {
			out = append(out, d)
		}
	}
	return out
}
