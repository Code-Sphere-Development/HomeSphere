package ical

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func ev(lines ...string) []string {
	return append(append([]string{"BEGIN:VEVENT"}, lines...), "END:VEVENT")
}

func TestExpandWeeklyAcrossDST(t *testing.T) {
	ber := berlin(t)
	raw := cal(ev("UID:w", "SUMMARY:Montag", "DTSTART;TZID=Europe/Berlin:20261019T090000",
		"DTEND;TZID=Europe/Berlin:20261019T100000", "RRULE:FREQ=WEEKLY;BYDAY=MO")...)
	occ, probs := expandRaw(t, raw, time.Date(2026, 10, 19, 0, 0, 0, 0, ber), time.Date(2026, 11, 10, 0, 0, 0, 0, ber))
	eqStrings(t, "keys", keys(occ), []string{"w/20261019T070000Z", "w/20261026T080000Z", "w/20261102T080000Z", "w/20261109T080000Z"})
	for _, o := range occ {
		if s := o.Start.In(ber); s.Hour() != 9 || o.End.Sub(o.Start) != time.Hour || !o.Recurring || o.Event.Summary != "Montag" {
			t.Fatalf("occurrence %+v", o)
		}
	}
	if len(probs) != 0 {
		t.Fatalf("problems %v", probs)
	}
}

func TestExpandMonthlyLastFriday(t *testing.T) {
	ber := berlin(t)
	want := []string{"20260130", "20260227", "20260327", "20260424", "20260529"}
	for _, rule := range []string{"FREQ=MONTHLY;BYDAY=-1FR", "FREQ=MONTHLY;BYDAY=FR;BYSETPOS=-1", "FREQ=YEARLY;BYMONTH=1,2,3,4,5;BYDAY=-1FR"} {
		raw := cal(ev("UID:f", "DTSTART;TZID=Europe/Berlin:20260130T180000", "RRULE:"+rule)...)
		occ, _ := expandRaw(t, raw, time.Date(2026, 1, 1, 0, 0, 0, 0, ber), time.Date(2026, 6, 1, 0, 0, 0, 0, ber))
		var got []string
		for _, o := range occ {
			s := o.Start.In(ber)
			if s.Weekday() != time.Friday || s.Hour() != 18 {
				t.Fatalf("%s: %v", rule, s)
			}
			got = append(got, s.Format("20060102"))
		}
		eqStrings(t, rule, got, want)
	}
	// Second Monday of each month.
	raw := cal(ev("UID:m", "DTSTART;TZID=Europe/Berlin:20261109T180000", "RRULE:FREQ=MONTHLY;BYDAY=2MO;COUNT=3")...)
	occ, _ := expandRaw(t, raw, time.Date(2026, 1, 1, 0, 0, 0, 0, ber), time.Date(2028, 1, 1, 0, 0, 0, 0, ber))
	var got []string
	for _, o := range occ {
		got = append(got, o.Start.In(ber).Format("20060102"))
	}
	eqStrings(t, "2MO", got, []string{"20261109", "20261214", "20270111"})
}

func TestExpandMonthday31(t *testing.T) {
	ber := berlin(t)
	from, to := time.Date(2026, 1, 1, 0, 0, 0, 0, ber), time.Date(2026, 8, 1, 0, 0, 0, 0, ber)
	cases := map[string][]string{
		"FREQ=MONTHLY;BYMONTHDAY=31": {"20260131", "20260331", "20260531", "20260731"},
		"FREQ=MONTHLY":               {"20260131", "20260331", "20260531", "20260731"},
		"FREQ=MONTHLY;BYMONTHDAY=-1": {"20260131", "20260228", "20260331", "20260430", "20260531", "20260630", "20260731"},
		// Never matches after DTSTART: only DTSTART itself, and it terminates.
		"FREQ=YEARLY;BYMONTH=2;BYMONTHDAY=31": {"20260131"},
		"FREQ=DAILY;BYMONTH=2;BYMONTHDAY=30":  {"20260131"},
	}
	for rule, want := range cases {
		raw := cal(ev("UID:d", "DTSTART;TZID=Europe/Berlin:20260131T100000", "RRULE:"+rule)...)
		occ, _ := expandRaw(t, raw, from, to)
		var got []string
		for _, o := range occ {
			got = append(got, o.Start.In(ber).Format("20060102"))
		}
		eqStrings(t, rule, got, want)
	}
	// A never-matching rule with a far-away window still terminates quickly.
	raw := cal(ev("UID:d", "DTSTART;TZID=Europe/Berlin:20260131T100000", "RRULE:FREQ=DAILY;BYMONTH=2;BYMONTHDAY=31")...)
	start := time.Now()
	occ, _ := expandRaw(t, raw, time.Date(2900, 1, 1, 0, 0, 0, 0, ber), time.Date(2901, 1, 1, 0, 0, 0, 0, ber))
	if len(occ) != 0 || time.Since(start) > 2*time.Second {
		t.Fatalf("never-matching: %d occurrences in %v", len(occ), time.Since(start))
	}
}

func TestExpandYearlyFeb29(t *testing.T) {
	ber := berlin(t)
	raw := cal(ev("UID:leap", "DTSTART;VALUE=DATE:20240229", "RRULE:FREQ=YEARLY")...)
	occ, _ := expandRaw(t, raw, time.Date(2024, 1, 1, 0, 0, 0, 0, ber), time.Date(2033, 1, 1, 0, 0, 0, 0, ber))
	eqStrings(t, "keys", keys(occ), []string{"leap/20240229", "leap/20280229", "leap/20320229"})
	for _, o := range occ {
		if !o.AllDay || o.Start.Location().String() != "Europe/Berlin" || o.Start.Hour() != 0 || !o.End.Equal(o.Start.AddDate(0, 0, 1)) {
			t.Fatalf("all-day occurrence %+v", o)
		}
	}
}

func TestExpandCountUntil(t *testing.T) {
	ber := berlin(t)
	wide := func(raw string) []string {
		occ, _ := expandRaw(t, raw, time.Date(2026, 1, 1, 0, 0, 0, 0, ber), time.Date(2028, 1, 1, 0, 0, 0, 0, ber))
		return utcStarts(occ)
	}
	eqStrings(t, "count", wide(cal(ev("UID:c", "DTSTART;TZID=Europe/Berlin:20261124T090000", "RRULE:FREQ=DAILY;COUNT=3")...)),
		[]string{"2026-11-24T08:00:00Z", "2026-11-25T08:00:00Z", "2026-11-26T08:00:00Z"})
	eqStrings(t, "until inclusive", wide(cal(ev("UID:c", "DTSTART;TZID=Europe/Berlin:20261124T090000", "RRULE:FREQ=DAILY;UNTIL=20261126T080000Z")...)),
		[]string{"2026-11-24T08:00:00Z", "2026-11-25T08:00:00Z", "2026-11-26T08:00:00Z"})
	eqStrings(t, "until date", wide(cal(ev("UID:c", "DTSTART;VALUE=DATE:20261124", "RRULE:FREQ=DAILY;UNTIL=20261125")...)),
		[]string{"2026-11-23T23:00:00Z", "2026-11-24T23:00:00Z"})
	// Tue/Thu every other week, 4 times, starting on a Tuesday.
	eqStrings(t, "interval byday count", wide(cal(ev("UID:c", "DTSTART:20261124T080000Z", "RRULE:FREQ=WEEKLY;INTERVAL=2;BYDAY=TU,TH;COUNT=4")...)),
		[]string{"2026-11-24T08:00:00Z", "2026-11-26T08:00:00Z", "2026-12-08T08:00:00Z", "2026-12-10T08:00:00Z"})
	// COUNT also counts instances before the window.
	raw := cal(ev("UID:c", "DTSTART:20261120T080000Z", "RRULE:FREQ=DAILY;COUNT=5")...)
	occ, _ := expandRaw(t, raw, time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC), time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
	eqStrings(t, "count before window", utcStarts(occ), []string{"2026-11-23T08:00:00Z", "2026-11-24T08:00:00Z"})
	// A running occurrence (started before from, ends after) is included; to is exclusive.
	raw = cal(ev("UID:r", "DTSTART:20261123T230000Z", "DTEND:20261124T010000Z", "RRULE:FREQ=DAILY")...)
	occ, _ = expandRaw(t, raw, time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 25, 23, 0, 0, 0, time.UTC))
	eqStrings(t, "running", utcStarts(occ), []string{"2026-11-23T23:00:00Z", "2026-11-24T23:00:00Z"})
}

func TestExpandExdateOtherNotation(t *testing.T) {
	ber := berlin(t)
	raw := cal(ev("UID:x", "DTSTART;TZID=Europe/Berlin:20261124T090000", "RRULE:FREQ=DAILY;COUNT=6",
		"EXDATE:20261125T080000Z",
		"EXDATE;TZID=America/New_York:20261126T030000,20261129T030000",
		"EXDATE;VALUE=DATE:20261127",
		"RDATE;TZID=Europe/Berlin:20261201T120000")...)
	occ, _ := expandRaw(t, raw, time.Date(2026, 11, 1, 0, 0, 0, 0, ber), time.Date(2026, 12, 31, 0, 0, 0, 0, ber))
	eqStrings(t, "starts", utcStarts(occ), []string{"2026-11-24T08:00:00Z", "2026-11-28T08:00:00Z", "2026-12-01T11:00:00Z"})
	eqStrings(t, "keys", keys(occ), []string{"x/20261124T080000Z", "x/20261128T080000Z", "x/20261201T110000Z"})
}

func overrideCal(extra ...string) string {
	lines := ev("UID:o", "SUMMARY:Serie", "DTSTART;TZID=Europe/Berlin:20261102T090000",
		"DTEND;TZID=Europe/Berlin:20261102T100000", "RRULE:FREQ=WEEKLY")
	return cal(append(lines, extra...)...)
}

func TestExpandOverrideMoved(t *testing.T) {
	ber := berlin(t)
	raw := overrideCal(ev("UID:o", "SUMMARY:Verschoben", "RECURRENCE-ID;TZID=Europe/Berlin:20261109T090000",
		"DTSTART;TZID=Europe/Berlin:20261110T140000", "DTEND;TZID=Europe/Berlin:20261110T150000", "SEQUENCE:1")...)
	// Moved into the window from outside (Nov 30 → Nov 20), given in UTC notation.
	raw = strings.Replace(raw, "END:VCALENDAR", strings.Join(ev("UID:o", "SUMMARY:Vorgezogen", "RECURRENCE-ID:20261130T080000Z",
		"DTSTART:20261120T080000Z", "DTEND:20261120T090000Z"), "\r\n")+"\r\nEND:VCALENDAR", 1)
	occ, _ := expandRaw(t, raw, time.Date(2026, 11, 1, 0, 0, 0, 0, ber), time.Date(2026, 11, 24, 0, 0, 0, 0, ber))
	eqStrings(t, "keys", keys(occ), []string{"o/20261102T080000Z", "o/20261109T080000Z", "o/20261116T080000Z", "o/20261130T080000Z", "o/20261123T080000Z"})
	if occ[1].Event.Summary != "Verschoben" || occ[1].Start.In(ber).Hour() != 14 || !occ[1].Recurring {
		t.Fatalf("override: %+v", occ[1])
	}
	if occ[3].Event.Summary != "Vorgezogen" {
		t.Fatalf("pulled-in override: %+v", occ[3])
	}
}

func TestExpandCancelledOverride(t *testing.T) {
	ber := berlin(t)
	from, to := time.Date(2026, 11, 1, 0, 0, 0, 0, ber), time.Date(2026, 11, 24, 0, 0, 0, 0, ber)
	raw := overrideCal(ev("UID:o", "RECURRENCE-ID;TZID=Europe/Berlin:20261109T090000", "STATUS:CANCELLED",
		"DTSTART;TZID=Europe/Berlin:20261109T090000")...)
	occ, _ := expandRaw(t, raw, from, to)
	eqStrings(t, "keys", keys(occ), []string{"o/20261102T080000Z", "o/20261116T080000Z", "o/20261123T080000Z"})

	occ, _ = expandRaw(t, strings.Replace(overrideCal(), "SUMMARY:Serie", "STATUS:CANCELLED", 1), from, to)
	if len(occ) != 0 {
		t.Fatalf("cancelled master: %v", keys(occ))
	}
	occ, _ = expandRaw(t, cal(ev("UID:one", "STATUS:CANCELLED", "DTSTART:20261110T080000Z")...), from, to)
	if len(occ) != 0 {
		t.Fatalf("cancelled one-off: %v", keys(occ))
	}
}

func TestExpandAllDayMultiDay(t *testing.T) {
	ber := berlin(t)
	raw := cal(append(ev("UID:a", "DTSTART;VALUE=DATE:20261030", "DTEND;VALUE=DATE:20261102"),
		ev("UID:dst", "DTSTART;VALUE=DATE:20261024", "DTEND;VALUE=DATE:20261027")...)...)
	occ, probs := expandRaw(t, raw, time.Date(2026, 11, 1, 0, 0, 0, 0, ber), time.Date(2026, 11, 2, 0, 0, 0, 0, ber))
	eqStrings(t, "running across month", keys(occ), []string{"a"})
	o := occ[0]
	if !o.AllDay || o.Recurring || !o.Start.Equal(time.Date(2026, 10, 30, 0, 0, 0, 0, ber)) || !o.End.Equal(time.Date(2026, 11, 2, 0, 0, 0, 0, ber)) {
		t.Fatalf("occurrence %+v", o)
	}
	occ, _ = expandRaw(t, raw, time.Date(2026, 10, 20, 0, 0, 0, 0, ber), time.Date(2026, 10, 28, 0, 0, 0, 0, ber))
	eqStrings(t, "dst", keys(occ), []string{"dst"})
	if e := occ[0].End.In(ber); e.Hour() != 0 || e.Day() != 27 || occ[0].End.Sub(occ[0].Start) != 73*time.Hour {
		t.Fatalf("across DST: %v – %v", occ[0].Start, occ[0].End)
	}
	if len(probs) != 0 {
		t.Fatalf("problems %v", probs)
	}
}

func TestExpandUnsupportedRule(t *testing.T) {
	ber := berlin(t)
	from, to := time.Date(2026, 11, 1, 0, 0, 0, 0, ber), time.Date(2026, 12, 1, 0, 0, 0, 0, ber)
	for _, rule := range []string{"FREQ=HOURLY", "FREQ=WEEKLY;BYWEEKNO=3", "FREQ=DAILY;BYHOUR=9,10", "FREQ=YEARLY;BYYEARDAY=1", "FREQ=WEEKLY;BYDAY=1MO", "GARBAGE"} {
		raw := cal(append(ev("UID:u", "DTSTART:20261110T080000Z", "RRULE:"+rule),
			ev("UID:outside", "DTSTART:20250110T080000Z", "RRULE:"+rule)...)...)
		occ, probs := expandRaw(t, raw, from, to)
		eqStrings(t, rule, keys(occ), []string{"u/20261110T080000Z"})
		if probs["u"] != ProblemRRuleUnsupported || probs["outside"] != ProblemRRuleUnsupported || !occ[0].Recurring {
			t.Fatalf("%s: problems %v", rule, probs)
		}
	}
	if _, err := ParseRRule("FREQ=HOURLY", time.Now()); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

func TestExpandCap(t *testing.T) {
	ber := berlin(t)
	raw := cal(ev("UID:cap", "DTSTART;TZID=Europe/Berlin:20200101T090000", "RRULE:FREQ=DAILY")...)
	occ, probs := expandRaw(t, raw, time.Date(2026, 1, 1, 0, 0, 0, 0, ber), time.Date(2029, 1, 1, 0, 0, 0, 0, ber))
	if len(occ) != MaxOccurrences || probs["cap"] != ProblemTruncated {
		t.Fatalf("got %d occurrences, problems %v", len(occ), probs)
	}
	if first := occ[0].Start.In(ber); first.Format("20060102") != "20260101" {
		t.Fatalf("first %v", first)
	}
	// The usual window (30 days back, 400 forward) is not truncated.
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, ber)
	occ, probs = expandRaw(t, raw, now.AddDate(0, 0, -30), now.AddDate(0, 0, 400))
	if len(occ) != 430 || len(probs) != 0 {
		t.Fatalf("window: %d %v", len(occ), probs)
	}
	// COUNT prevents skipping ahead; the period bound stops it and flags truncation.
	start := time.Now()
	raw = cal(ev("UID:old", "DTSTART:00010101T000000Z", "RRULE:FREQ=DAILY;COUNT=1000000")...)
	occ, probs = expandRaw(t, raw, time.Date(2026, 1, 1, 0, 0, 0, 0, ber), time.Date(2027, 1, 1, 0, 0, 0, 0, ber))
	if len(occ) != 0 || probs["old"] != ProblemTruncated || time.Since(start) > 5*time.Second {
		t.Fatalf("bounded: %d %v %v", len(occ), probs, time.Since(start))
	}
	// Results are sorted by start across UIDs.
	var lines []string
	for i := 5; i > 0; i-- {
		lines = append(lines, ev(fmt.Sprintf("UID:s%d", i), fmt.Sprintf("DTSTART:202611%02dT080000Z", i))...)
	}
	occ, _ = expandRaw(t, cal(lines...), time.Date(2026, 11, 1, 0, 0, 0, 0, ber), time.Date(2026, 12, 1, 0, 0, 0, 0, ber))
	eqStrings(t, "sorted", keys(occ), []string{"s1", "s2", "s3", "s4", "s5"})
}
