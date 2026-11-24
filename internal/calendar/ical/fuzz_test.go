package ical

import (
	"strings"
	"testing"
	"time"
)

// FuzzParse checks that hostile input never panics anywhere in the read
// path (Parse → Events → Expand).
func FuzzParse(f *testing.F) {
	f.Add(cal(ev("UID:a", "DTSTART;TZID=Europe/Berlin:20261124T090000", "RRULE:FREQ=MONTHLY;BYDAY=-1FR;BYSETPOS=1", "EXDATE:20261125T080000Z")...))
	f.Add(cal(ev("UID:b", "DTSTART;VALUE=DATE:20240229", "DURATION:P1W", "RRULE:FREQ=YEARLY;BYMONTHDAY=-1;BYMONTH=2;UNTIL=20300101")...))
	f.Add(cal(ev("UID:c", "RECURRENCE-ID;VALUE=DATE:20261124", "DTSTART:20261124", `SUMMARY:a\`, "RDATE;VALUE=PERIOD:20261124T080000Z/PT1H")...))
	f.Add("BEGIN:VCALENDAR\r\nX;A=\"b\",c;D=e:f\r\n g\r\nEND:VCALENDAR\r\n")
	f.Fuzz(func(t *testing.T, in string) {
		c, err := Parse(strings.NewReader(in))
		if err != nil {
			return
		}
		from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		Expand(Events(c, time.UTC), from, from.AddDate(1, 0, 0))
	})
}

// FuzzPatch checks that Patch never panics and keeps foreign lines.
func FuzzPatch(f *testing.F) {
	f.Add(cal(ev("UID:a", "DTSTART:20261124T080000Z", "X-KEEP:1")...))
	f.Add("BEGIN:VEVENT\nSUMMARY;X=\"a:b\":c\n d\nEND:VEVENT")
	f.Fuzz(func(t *testing.T, in string) {
		title := "t"
		start := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
		out, err := Patch(in, EventPatch{Title: &title, Start: &start, End: &start}, start)
		if err == nil && strings.Contains(in, "\nX-KEEP:1\r\n") && !strings.Contains(out, "\nX-KEEP:1\r\n") {
			t.Fatalf("lost foreign line:\n%s", out)
		}
	})
}
