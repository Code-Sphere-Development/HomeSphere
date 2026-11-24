package ical

import (
	"cmp"
	"slices"
	"time"
)

// MaxOccurrences is the cap per UID within one Expand window (spec §5).
const MaxOccurrences = 1000

// Occurrence is one instance of an event within a window. Key is the
// occ_key (Global Constraints): the UID for a one-off event, otherwise
// UID + "/" + the original start in UTC (20261124T080000Z) or, for
// all-day events, its date (20261124). Event points to the VEVENT that
// supplies the data (the master or an override), inside the slice handed
// to Expand.
type Occurrence struct {
	Key        string
	Start, End time.Time
	AllDay     bool
	Event      *Event
	Recurring  bool
}

// Expand resolves the events of one calendar into the occurrences that
// overlap [from, to): start before to and end after from (a zero-length
// occurrence counts when it starts at or after from), so running
// occurrences are included. Events are grouped by UID: the master (no
// RECURRENCE-ID; the highest SEQUENCE wins among duplicates) with its
// RRULE, RDATEs and EXDATEs, and overrides that replace single instances
// by RECURRENCE-ID. Cancelled events and overrides yield nothing; a
// cancelled master hides the whole series. An unsupported rule yields only
// the DTSTART occurrence. All-day occurrences keep Start/End as local
// midnight in the zone of their event.
//
// The result is sorted by start (then key). The second result maps UID to
// its problem (rrule_unsupported before truncated before tz_unknown);
// UIDs without a problem are absent. Problems from reading are reported
// even when no occurrence falls into the window.
func Expand(events []Event, from, to time.Time) ([]Occurrence, map[string]string) {
	var order []string
	groups := map[string][]*Event{}
	for i := range events {
		e := &events[i]
		if _, ok := groups[e.UID]; !ok {
			order = append(order, e.UID)
		}
		groups[e.UID] = append(groups[e.UID], e)
	}
	problems := map[string]string{}
	var out []Occurrence
	for _, uid := range order {
		occ, truncated := expandUID(uid, groups[uid], from, to)
		problem := ""
		for _, e := range groups[uid] {
			problem = worse(problem, e.Problem)
		}
		if truncated {
			problem = worse(problem, ProblemTruncated)
		}
		if problem != "" {
			problems[uid] = problem
		}
		out = append(out, occ...)
	}
	sortOccurrences(out)
	return out, problems
}

var problemRank = map[string]int{ProblemTZUnknown: 1, ProblemTruncated: 2, ProblemRRuleUnsupported: 3}

func worse(a, b string) string {
	if problemRank[b] > problemRank[a] {
		return b
	}
	return a
}

func sortOccurrences(occ []Occurrence) {
	slices.SortStableFunc(occ, func(a, b Occurrence) int {
		if c := a.Start.Compare(b.Start); c != 0 {
			return c
		}
		return cmp.Compare(a.Key, b.Key)
	})
}

func overlaps(start, end, from, to time.Time) bool {
	if !start.Before(to) {
		return false
	}
	if end.After(start) {
		return end.After(from)
	}
	return !start.Before(from)
}

// instanceKey formats the original start of an instance for occ_key.
func instanceKey(uid string, orig time.Time, allDay bool, loc *time.Location) string {
	if allDay {
		return uid + "/" + orig.In(loc).Format("20060102")
	}
	return uid + "/" + orig.UTC().Format("20060102T150405Z")
}

func expandUID(uid string, evs []*Event, from, to time.Time) ([]Occurrence, bool) {
	var master *Event
	var overrideList []*Event
	for _, e := range evs {
		if e.RecurrenceID != nil {
			overrideList = append(overrideList, e)
		} else if master == nil || e.Sequence > master.Sequence {
			master = e
		}
	}
	if master != nil && master.Cancelled {
		return nil, false
	}
	if master != nil && master.RRule == nil && len(master.RDates) == 0 {
		if overlaps(master.Start, master.End, from, to) {
			return []Occurrence{{Key: uid, Start: master.Start, End: master.End, AllDay: master.AllDay, Event: master}}, false
		}
		return nil, false
	}

	// Overrides keyed by the occ_key of the instance they replace.
	allDay, loc := false, time.UTC
	if master != nil {
		allDay, loc = master.AllDay, master.Start.Location()
	}
	overrides := map[string]*Event{}
	for _, o := range overrideList {
		a, l := allDay, loc
		if master == nil {
			a, l = o.AllDay, o.RecurrenceID.Location()
		}
		k := instanceKey(uid, *o.RecurrenceID, a, l)
		if have, ok := overrides[k]; !ok || o.Sequence > have.Sequence {
			overrides[k] = o
		}
	}

	var occ []Occurrence
	truncated := false
	if master != nil {
		excluded := map[string]bool{}
		for _, x := range master.ExDates {
			excluded[instanceKey(uid, x, allDay, loc)] = true
		}
		days := civilDays(master.Start, master.End)
		dur := master.End.Sub(master.Start)
		seen := map[string]bool{}
		count := 0
		add := func(orig time.Time) bool {
			k := instanceKey(uid, orig, allDay, loc)
			if seen[k] {
				return true
			}
			seen[k] = true
			if excluded[k] || (!allDay && master.exDays[orig.Format("20060102")]) || overrides[k] != nil {
				return true
			}
			end := orig.Add(dur)
			if allDay {
				end = orig.AddDate(0, 0, days)
			}
			if !overlaps(orig, end, from, to) {
				return true
			}
			if count++; count > MaxOccurrences {
				truncated = true
				return false
			}
			occ = append(occ, Occurrence{Key: k, Start: orig, End: end, AllDay: allDay, Event: master, Recurring: true})
			return true
		}
		switch {
		case master.RRule == nil:
			if add(master.Start) {
				for _, rd := range master.RDates {
					if !add(rd.In(loc)) {
						break
					}
				}
			}
		case master.RRule.Unsupported:
			add(master.Start)
		default:
			hint := from.Add(-dur - 24*time.Hour)
			ok := true
			if master.RRule.each(master.Start, hint, to, func(t time.Time) bool {
				ok = add(t)
				return ok
			}) {
				truncated = true
			}
			if ok {
				for _, rd := range master.RDates {
					if !add(rd.In(loc)) {
						break
					}
				}
			}
		}
	}
	for k, o := range overrides {
		if o.Cancelled || !overlaps(o.Start, o.End, from, to) {
			continue
		}
		occ = append(occ, Occurrence{Key: k, Start: o.Start, End: o.End, AllDay: o.AllDay, Event: o, Recurring: true})
	}
	sortOccurrences(occ)
	if len(occ) > MaxOccurrences {
		occ, truncated = occ[:MaxOccurrences], true
	}
	return occ, truncated
}
