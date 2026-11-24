package ical

import (
	"testing"
	"time"
)

func TestEventsTimeForms(t *testing.T) {
	ber := berlin(t)
	ny, _ := time.LoadLocation("America/New_York")
	cases := []struct {
		name       string
		lines      []string
		start, end time.Time
		allDay     bool
		problem    string
	}{
		{"date", []string{"DTSTART;VALUE=DATE:20261124"},
			time.Date(2026, 11, 24, 0, 0, 0, 0, ber), time.Date(2026, 11, 25, 0, 0, 0, 0, ber), true, ""},
		{"date bare with end", []string{"DTSTART:20261124", "DTEND:20261127"},
			time.Date(2026, 11, 24, 0, 0, 0, 0, ber), time.Date(2026, 11, 27, 0, 0, 0, 0, ber), true, ""},
		{"utc", []string{"DTSTART:20261124T080000Z", "DTEND:20261124T093000Z"},
			time.Date(2026, 11, 24, 8, 0, 0, 0, time.UTC), time.Date(2026, 11, 24, 9, 30, 0, 0, time.UTC), false, ""},
		{"tzid", []string{"DTSTART;TZID=America/New_York:20261124T080000", "DTEND;TZID=America/New_York:20261124T090000"},
			time.Date(2026, 11, 24, 8, 0, 0, 0, ny), time.Date(2026, 11, 24, 9, 0, 0, 0, ny), false, ""},
		{"floating", []string{"DTSTART:20261124T090000"},
			time.Date(2026, 11, 24, 9, 0, 0, 0, ber), time.Date(2026, 11, 24, 9, 0, 0, 0, ber), false, ""},
		{"windows zone", []string{`DTSTART;TZID="W. Europe Standard Time":20261124T090000`, "DURATION:PT1H30M"},
			time.Date(2026, 11, 24, 9, 0, 0, 0, ber), time.Date(2026, 11, 24, 10, 30, 0, 0, ber), false, ""},
		{"mozilla prefix", []string{"DTSTART;TZID=/mozilla.org/20050126_1/America/New_York:20261124T080000"},
			time.Date(2026, 11, 24, 8, 0, 0, 0, ny), time.Date(2026, 11, 24, 8, 0, 0, 0, ny), false, ""},
		{"unknown tzid", []string{"DTSTART;TZID=Mars/Olympus:20261124T090000", "DTEND;TZID=Mars/Olympus:20261124T100000"},
			time.Date(2026, 11, 24, 9, 0, 0, 0, ber), time.Date(2026, 11, 24, 10, 0, 0, 0, ber), false, "tz_unknown"},
		{"date duration", []string{"DTSTART;VALUE=DATE:20261024", "DURATION:P3D"},
			time.Date(2026, 10, 24, 0, 0, 0, 0, ber), time.Date(2026, 10, 27, 0, 0, 0, 0, ber), true, ""},
		{"end before start", []string{"DTSTART:20261124T080000Z", "DTEND:20261124T070000Z"},
			time.Date(2026, 11, 24, 8, 0, 0, 0, time.UTC), time.Date(2026, 11, 24, 8, 0, 0, 0, time.UTC), false, ""},
	}
	for _, c := range cases {
		lines := append([]string{"BEGIN:VEVENT", "UID:x"}, c.lines...)
		lines = append(lines, "END:VEVENT")
		evs := mustEvents(t, cal(lines...), ber)
		if len(evs) != 1 {
			t.Fatalf("%s: %d events", c.name, len(evs))
		}
		e := evs[0]
		if !e.Start.Equal(c.start) || !e.End.Equal(c.end) || e.AllDay != c.allDay || e.Problem != c.problem {
			t.Errorf("%s: got %v – %v allDay=%v problem=%q, want %v – %v allDay=%v problem=%q",
				c.name, e.Start, e.End, e.AllDay, e.Problem, c.start, c.end, c.allDay, c.problem)
		}
		if c.allDay && (e.Start.Location() != ber || e.Start.Hour() != 0) {
			t.Errorf("%s: all-day start not local midnight: %v", c.name, e.Start)
		}
	}

	// Other properties and skipped events.
	evs := mustEvents(t, cal(
		"BEGIN:VEVENT", "UID:p", "DTSTART:20261124T080000Z", "CLASS:CONFIDENTIAL", "STATUS:CANCELLED", "SEQUENCE:4",
		"RECURRENCE-ID:20261124T080000Z", "END:VEVENT",
		"BEGIN:VEVENT", "UID:noStart", "END:VEVENT",
		"BEGIN:VEVENT", "DTSTART:20261124T080000Z", "END:VEVENT",
		"BEGIN:VEVENT", "UID:badStart", "DTSTART:2026-11-24", "END:VEVENT",
	), ber)
	if len(evs) != 1 {
		t.Fatalf("expected only the valid event, got %d", len(evs))
	}
	if e := evs[0]; !e.Private || !e.Cancelled || e.Sequence != 4 || e.RecurrenceID == nil || !e.RecurrenceID.Equal(time.Date(2026, 11, 24, 8, 0, 0, 0, time.UTC)) {
		t.Fatalf("props: %+v", e)
	}
}
