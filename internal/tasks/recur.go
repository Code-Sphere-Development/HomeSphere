package tasks

import (
	"bytes"
	"encoding/json"
	"slices"
	"time"
)

// Frequencies and modes of a Rule.
const (
	FreqDaily   = "daily"
	FreqWeekly  = "weekly"
	FreqMonthly = "monthly"
	FreqYearly  = "yearly"

	// ModeFixed follows the plan: completing jumps to the first planned
	// date after today, dates in between are recorded as skipped.
	ModeFixed = "fixed"
	// ModeAfterDone counts the interval from the day of completion.
	ModeAfterDone = "after_done"

	maxInterval = 365
	// maxSkipped caps the skipped dates one completion records.
	maxSkipped = 50
	// maxSteps bounds the occurrence loops (a guard; the loops jump close
	// to the target date, so real rules need a handful of steps).
	maxSteps = 100000
)

// weekdayOffsets maps the weekday codes of a Rule to days after Monday.
var weekdayOffsets = map[string]int{"mo": 0, "tu": 1, "we": 2, "th": 3, "fr": 4, "sa": 5, "su": 6}

// Rule is the recurrence of a task (stored as JSON, spec §5). Weekdays
// apply to weekly fixed rules, Monthday to monthly and (with Month) yearly
// fixed rules; after_done rules count Interval units from the day of
// completion and carry neither.
type Rule struct {
	Freq     string   `json:"freq"`
	Interval int      `json:"interval"`
	Weekdays []string `json:"weekdays,omitempty"`
	Monthday int      `json:"monthday,omitempty"`
	Month    int      `json:"month,omitempty"`
	Mode     string   `json:"mode"`
}

// ParseRule parses and validates a stored or submitted rule; "" is no rule
// (nil, nil).
func ParseRule(s string) (*Rule, error) {
	if s == "" {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(s)))
	dec.DisallowUnknownFields()
	var r Rule
	if err := dec.Decode(&r); err != nil {
		return nil, invalid("recurrence")
	}
	if err := r.Validate(); err != nil {
		return nil, err
	}
	return &r, nil
}

// JSON returns the stored form of the rule.
func (r Rule) JSON() string {
	b, _ := json.Marshal(r)
	return string(b)
}

// Validate checks the rule against spec §5.
func (r Rule) Validate() error {
	if r.Interval < 1 || r.Interval > maxInterval {
		return invalid("recurrence.interval")
	}
	if r.Mode != ModeFixed && r.Mode != ModeAfterDone {
		return invalid("recurrence.mode")
	}
	fixed := r.Mode == ModeFixed
	switch r.Freq {
	case FreqDaily:
	case FreqWeekly:
		if fixed && len(r.Weekdays) == 0 {
			return invalid("recurrence.weekdays")
		}
		seen := map[string]bool{}
		for _, w := range r.Weekdays {
			if _, ok := weekdayOffsets[w]; !ok || seen[w] {
				return invalid("recurrence.weekdays")
			}
			seen[w] = true
		}
	case FreqMonthly:
		if fixed && (r.Monthday < 1 || r.Monthday > 31) {
			return invalid("recurrence.monthday")
		}
	case FreqYearly:
		if fixed && (r.Month < 1 || r.Month > 12) {
			return invalid("recurrence.month")
		}
		// Feb 29 is allowed (it falls on Feb 28 in other years), Feb 30 not.
		if fixed && (r.Monthday < 1 || r.Monthday > daysIn(2024, time.Month(max(r.Month, 1)))) {
			return invalid("recurrence.monthday")
		}
	default:
		return invalid("recurrence.freq")
	}
	if len(r.Weekdays) > 0 && (r.Freq != FreqWeekly || !fixed) {
		return invalid("recurrence.weekdays")
	}
	if r.Monthday != 0 && ((r.Freq != FreqMonthly && r.Freq != FreqYearly) || !fixed) {
		return invalid("recurrence.monthday")
	}
	if r.Month != 0 && (r.Freq != FreqYearly || !fixed) {
		return invalid("recurrence.month")
	}
	return nil
}

// Next returns the due date after completing a recurring task due on due.
// A fixed rule jumps to its first planned date after today (and after due,
// for a task completed early); the planned dates passed over (after due and
// before today; a date on today is the one just done) are returned as
// skipped, the latest maxSkipped of them. An after_done rule returns doneOn plus the interval and skips
// nothing.
func Next(r Rule, due, doneOn, today Date) (next Date, skipped []Date) {
	if r.Mode == ModeAfterDone {
		return r.advance(doneOn), nil
	}
	after := due
	if today.After(after) {
		after = today
	}
	r.forEachAfter(due, due, func(d Date) bool {
		if d.After(after) {
			next = d
			return false
		}
		// A planned date on today itself is the one just done, not skipped.
		if !d.Before(today) {
			return true
		}
		if len(skipped) == maxSkipped {
			skipped = skipped[1:]
		}
		skipped = append(skipped, d)
		return true
	})
	return next, skipped
}

// Occurrences returns the planned dates in [from, to] of a task whose
// series starts at first (the current due date): for a fixed rule all
// dates of the plan from first on, for an after_done rule only first
// itself (later dates depend on the day of completion).
func Occurrences(r Rule, first, from, to Date) []Date {
	var out []Date
	if !first.Before(from) && !first.After(to) {
		out = append(out, first)
	}
	if r.Mode != ModeFixed {
		return out
	}
	start := from.AddDays(-1)
	if start.Before(first) {
		start = first
	}
	r.forEachAfter(first, start, func(d Date) bool {
		if d.After(to) {
			return false
		}
		out = append(out, d)
		return true
	})
	return out
}

// advance returns d plus the interval (after_done); a month or year step
// that lands on a missing day takes the last day of the month.
func (r Rule) advance(d Date) Date {
	switch r.Freq {
	case FreqWeekly:
		return d.AddDays(7 * r.Interval)
	case FreqMonthly:
		y, m := monthAt(monthIndex(d) + r.Interval)
		return clampedDate(y, m, d.D)
	case FreqYearly:
		return clampedDate(d.Y+r.Interval, d.M, d.D)
	default:
		return d.AddDays(r.Interval)
	}
}

func monthIndex(d Date) int { return d.Y*12 + int(d.M) - 1 }

func monthAt(i int) (int, time.Month) { return i / 12, time.Month(i%12 + 1) }

// forEachAfter calls fn with each planned date of the fixed rule, for the
// series starting at anchor, that lies after both anchor and after, in
// ascending order, until fn returns false. The step counter k starts close
// to after, so long gaps cost no iterations.
func (r Rule) forEachAfter(anchor, after Date, fn func(Date) bool) {
	ok := func(d Date) bool { return d.After(after) && d.After(anchor) }
	steps := 0
	switch r.Freq {
	case FreqDaily:
		k := max(0, anchor.daysUntil(after)/r.Interval)
		for ; steps < maxSteps; k, steps = k+1, steps+1 {
			if d := anchor.AddDays(k * r.Interval); ok(d) && !fn(d) {
				return
			}
		}
	case FreqWeekly:
		offs := make([]int, 0, len(r.Weekdays))
		for _, w := range r.Weekdays {
			offs = append(offs, weekdayOffsets[w])
		}
		slices.Sort(offs)
		monday := anchor.AddDays(-((int(anchor.Weekday()) + 6) % 7))
		k := max(0, monday.daysUntil(after)/7/r.Interval)
		for ; steps < maxSteps; k, steps = k+1, steps+1 {
			week := monday.AddDays(7 * k * r.Interval)
			for _, o := range offs {
				if d := week.AddDays(o); ok(d) && !fn(d) {
					return
				}
			}
		}
	case FreqMonthly:
		base := monthIndex(anchor)
		k := max(0, (monthIndex(after)-base)/r.Interval)
		for ; steps < maxSteps; k, steps = k+1, steps+1 {
			y, m := monthAt(base + k*r.Interval)
			if d := clampedDate(y, m, r.Monthday); ok(d) && !fn(d) {
				return
			}
		}
	case FreqYearly:
		k := max(0, (after.Y-anchor.Y)/r.Interval)
		for ; steps < maxSteps; k, steps = k+1, steps+1 {
			if d := clampedDate(anchor.Y+k*r.Interval, time.Month(r.Month), r.Monthday); ok(d) && !fn(d) {
				return
			}
		}
	}
}
