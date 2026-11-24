package ical

import (
	"strconv"
	"strings"
	"time"
)

// Object-level problems (spec §5, Global Constraints).
const (
	ProblemRRuleUnsupported = "rrule_unsupported"
	ProblemTZUnknown        = "tz_unknown"
	ProblemTruncated        = "truncated"
)

// Event is one VEVENT. All-day events have AllDay set and Start/End at
// local midnight in the platform location (End exclusive); timed events
// carry their own zone. RRule is non-nil whenever the VEVENT has an RRULE,
// also an unsupported one (then RRule.Unsupported is set). Problem is the
// most important problem found while reading (rrule_unsupported before
// tz_unknown) or "".
type Event struct {
	UID, Summary, Location, Description string
	Start, End                          time.Time
	AllDay, Private, Cancelled          bool
	RRule                               *RRule
	RDates, ExDates                     []time.Time
	RecurrenceID                        *time.Time
	Sequence                            int
	Problem                             string

	exDays map[string]bool // EXDATE given as DATE (YYYYMMDD), for timed masters
}

// OneOff reports whether the event is a single non-recurring event: no
// RRULE, RDATE or RECURRENCE-ID (spec §6, only those are writable).
func (e *Event) OneOff() bool {
	return e.RRule == nil && len(e.RDates) == 0 && e.RecurrenceID == nil
}

// Events returns the VEVENTs found anywhere in c (not inside other VEVENTs
// such as their VALARMs). Floating times and unknown TZIDs use platform
// (nil = UTC). VEVENTs without UID or without a valid DTSTART are skipped.
func Events(c *Component, platform *time.Location) []Event {
	if platform == nil {
		platform = time.UTC
	}
	var out []Event
	var walk func(*Component)
	walk = func(c *Component) {
		if c.Name == "VEVENT" {
			if e, ok := readEvent(c, platform); ok {
				out = append(out, e)
			}
			return
		}
		for _, ch := range c.Children {
			walk(ch)
		}
	}
	if c != nil {
		walk(c)
	}
	return out
}

func readEvent(c *Component, platform *time.Location) (Event, bool) {
	var e Event
	tzBad := false
	var dtstart, dtend, dur, rrule *Prop
	for i := range c.Props {
		p := &c.Props[i]
		switch p.Name {
		case "UID":
			if e.UID == "" {
				e.UID = strings.TrimSpace(p.Value)
			}
		case "SUMMARY":
			e.Summary = unescapeText(p.Value)
		case "LOCATION":
			e.Location = unescapeText(p.Value)
		case "DESCRIPTION":
			e.Description = unescapeText(p.Value)
		case "CLASS":
			v := strings.ToUpper(strings.TrimSpace(p.Value))
			e.Private = v == "PRIVATE" || v == "CONFIDENTIAL"
		case "STATUS":
			e.Cancelled = strings.EqualFold(strings.TrimSpace(p.Value), "CANCELLED")
		case "SEQUENCE":
			if n, err := strconv.Atoi(strings.TrimSpace(p.Value)); err == nil {
				e.Sequence = n
			}
		case "DTSTART":
			dtstart = first(dtstart, p)
		case "DTEND":
			dtend = first(dtend, p)
		case "DURATION":
			dur = first(dur, p)
		case "RRULE":
			rrule = first(rrule, p)
		case "RECURRENCE-ID":
			if t, _, ok, err := parseValue(*p, p.Value, platform); err == nil {
				e.RecurrenceID = &t
				tzBad = tzBad || !ok
			}
		case "RDATE", "EXDATE":
			for _, v := range strings.Split(p.Value, ",") {
				if i := strings.IndexByte(v, '/'); i >= 0 { // VALUE=PERIOD: start only
					v = v[:i]
				}
				t, date, ok, err := parseValue(*p, v, platform)
				if err != nil {
					continue
				}
				tzBad = tzBad || !ok
				if p.Name == "RDATE" {
					e.RDates = append(e.RDates, t)
					continue
				}
				e.ExDates = append(e.ExDates, t)
				if date {
					if e.exDays == nil {
						e.exDays = map[string]bool{}
					}
					e.exDays[t.Format("20060102")] = true
				}
			}
		}
	}
	if e.UID == "" || dtstart == nil {
		return Event{}, false
	}
	start, date, ok, err := parseValue(*dtstart, dtstart.Value, platform)
	if err != nil {
		return Event{}, false
	}
	tzBad = tzBad || !ok
	e.Start, e.AllDay = start, date
	e.End = start
	switch {
	case dtend != nil:
		if end, _, ok, err := parseValue(*dtend, dtend.Value, platform); err == nil {
			tzBad = tzBad || !ok
			if date {
				end = end.In(platform)
				end = time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, platform)
			}
			if end.After(start) {
				e.End = end
			}
		}
	case dur != nil:
		if d, err := parseDuration(dur.Value); err == nil && !d.neg {
			if date {
				days := d.days
				if d.rest > 0 {
					days += int((d.rest + 24*time.Hour - 1) / (24 * time.Hour))
				}
				e.End = start.AddDate(0, 0, days)
			} else {
				e.End = start.AddDate(0, 0, d.days).Add(d.rest)
			}
		}
	}
	if date && !e.End.After(e.Start) {
		e.End = start.AddDate(0, 0, 1)
	}
	if rrule != nil {
		r, err := ParseRRule(rrule.Value, start)
		if err != nil {
			r = &RRule{Raw: rrule.Value, Unsupported: true}
		}
		e.RRule = r
	}
	switch {
	case e.RRule != nil && e.RRule.Unsupported:
		e.Problem = ProblemRRuleUnsupported
	case tzBad:
		e.Problem = ProblemTZUnknown
	}
	return e, true
}

func first(have, p *Prop) *Prop {
	if have != nil {
		return have
	}
	return p
}
