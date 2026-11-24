package ical

import (
	"strings"
	"testing"
	"time"
)

func TestBuildEventRoundTrip(t *testing.T) {
	ber := berlin(t)
	now := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)
	desc := "Erste Zeile; mit Komma, Backslash \\ und Umlauten äöüß äöüß äöüß äöüß äöüß äöüß äöüß\nZweite Zeile"
	timed := NewEvent{Title: "Zahnarzt, Dr. Müller", Location: "Praxis; 2. OG", Description: desc,
		Start: time.Date(2026, 12, 1, 9, 0, 0, 0, ber), End: time.Date(2026, 12, 1, 10, 30, 0, 0, ber)}
	raw := BuildEvent(timed, ber, now)
	for _, want := range []string{"BEGIN:VCALENDAR\r\n", "PRODID:-//HomeSphere//Calendar//DE\r\n", "DTSTART;TZID=Europe/Berlin:20261201T090000\r\n",
		"DTEND;TZID=Europe/Berlin:20261201T103000\r\n", "DTSTAMP:20261124T100000Z\r\n", "BEGIN:VTIMEZONE\r\nTZID:Europe/Berlin\r\n", "@homesphere\r\n"} {
		if !strings.Contains(raw, want) {
			t.Fatalf("missing %q in\n%s", want, raw)
		}
	}
	for _, l := range strings.Split(strings.TrimSuffix(raw, "\r\n"), "\r\n") {
		if len(l) > 75 {
			t.Fatalf("line longer than 75 octets: %q", l)
		}
	}
	evs := mustEvents(t, raw, time.UTC)
	if len(evs) != 1 {
		t.Fatalf("events %d", len(evs))
	}
	e := evs[0]
	if e.Summary != timed.Title || e.Location != timed.Location || e.Description != desc || !e.Start.Equal(timed.Start) || !e.End.Equal(timed.End) || e.AllDay || e.Problem != "" {
		t.Fatalf("round trip: %+v", e)
	}
	if !strings.HasSuffix(e.UID, "@homesphere") || len(e.UID) != 26+len("@homesphere") {
		t.Fatalf("uid %q", e.UID)
	}

	allDay := NewEvent{Title: "Urlaub", AllDay: true, UID: "fixed@homesphere",
		Start: time.Date(2026, 12, 24, 0, 0, 0, 0, ber), End: time.Date(2026, 12, 27, 0, 0, 0, 0, ber)}
	raw = BuildEvent(allDay, ber, now)
	if !strings.Contains(raw, "DTSTART;VALUE=DATE:20261224\r\n") || !strings.Contains(raw, "DTEND;VALUE=DATE:20261227\r\n") ||
		strings.Contains(raw, "VTIMEZONE") || strings.Contains(raw, "LOCATION") || !strings.Contains(raw, "UID:fixed@homesphere\r\n") {
		t.Fatalf("all-day:\n%s", raw)
	}
	e = mustEvents(t, raw, ber)[0]
	if !e.AllDay || !e.Start.Equal(allDay.Start) || !e.End.Equal(allDay.End) {
		t.Fatalf("all-day round trip: %+v", e)
	}

	// Folding never loops on invalid UTF-8 and never exceeds 75 octets.
	for _, l := range strings.Split(strings.TrimSuffix(fold("X:"+strings.Repeat("\x80", 200), "\r\n"), "\r\n"), "\r\n") {
		if len(l) > 75 {
			t.Fatalf("fold invalid utf-8: %q", l)
		}
	}
	// UTC platform: no TZID, Z notation.
	raw = BuildEvent(NewEvent{Title: "x", Start: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC), End: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}, time.UTC, now)
	if !strings.Contains(raw, "DTSTART:20261201T090000Z\r\n") || strings.Contains(raw, "TZID") {
		t.Fatalf("utc:\n%s", raw)
	}
}

func TestPatchKeepsForeignLines(t *testing.T) {
	ber := berlin(t)
	now := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)
	foreign := []string{
		"BEGIN:VCALENDAR",
		"PRODID:-//Other//X//EN",
		"VERSION:2.0",
		"BEGIN:VTIMEZONE",
		"TZID:Europe/Berlin",
		"END:VTIMEZONE",
		"BEGIN:VEVENT",
		"UID:keep@example",
		"X-VENDOR-THING;X-P=\"a:b\":sehr langer Wert der gefaltet wurde und so bleib",
		" en muss",
		"ATTENDEE;CN=Jemand:mailto:jemand@example.org",
	}
	original := append(append([]string{}, foreign...),
		"DTSTAMP:20200101T000000Z",
		"SUMMARY;LANGUAGE=de:Alt",
		"DTSTART;TZID=Europe/Berlin:20261201T090000",
		"DURATION:PT1H",
		"LOCATION:Bleibt",
		"SEQUENCE:2",
	)
	tail := []string{"BEGIN:VALARM", "ACTION:DISPLAY", "DESCRIPTION:Alarmtext", "TRIGGER:-PT15M", "END:VALARM", "END:VEVENT", "END:VCALENDAR"}
	original = append(original, tail...)
	raw := strings.Join(original, "\r\n") + "\r\n"

	title, desc := "Neu, besser", "Notiz"
	start, end := time.Date(2026, 12, 2, 14, 0, 0, 0, ber), time.Date(2026, 12, 2, 15, 30, 0, 0, ber)
	out, err := Patch(raw, EventPatch{Title: &title, Description: &desc, Start: &start, End: &end}, now)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(out, "\r\n"), "\r\n")
	// Every foreign line survives byte-for-byte, in order, as does LOCATION and the alarm.
	idx := 0
	for _, want := range append(append(append([]string{}, foreign...), "LOCATION:Bleibt"), tail...) {
		for idx < len(lines) && lines[idx] != want {
			idx++
		}
		if idx == len(lines) {
			t.Fatalf("line %q lost or reordered in\n%s", want, out)
		}
	}
	for _, want := range []string{"SUMMARY;LANGUAGE=de:Neu\\, besser", "DTSTART;TZID=Europe/Berlin:20261202T140000",
		"DTEND;TZID=Europe/Berlin:20261202T153000", "SEQUENCE:3", "DTSTAMP:20261124T100000Z", "LAST-MODIFIED:20261124T100000Z", "DESCRIPTION:Notiz"} {
		if !strings.Contains(out, "\r\n"+want+"\r\n") {
			t.Fatalf("missing %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "DURATION") || strings.Contains(out, "Alt\r\n") || strings.Contains(out, "20200101T000000Z") {
		t.Fatalf("stale lines in\n%s", out)
	}
	// The new DESCRIPTION goes before the alarm (properties before subcomponents).
	if strings.Index(out, "DESCRIPTION:Notiz") > strings.Index(out, "BEGIN:VALARM") {
		t.Fatalf("description after alarm:\n%s", out)
	}
	e := mustEvents(t, out, ber)[0]
	if e.Summary != title || !e.Start.Equal(start) || !e.End.Equal(end) || e.Sequence != 3 || e.Location != "Bleibt" {
		t.Fatalf("parsed patch result: %+v", e)
	}

	// Clearing the location removes the line; LF input keeps LF; all-day switch.
	empty, allDay := "", true
	ds, de := time.Date(2026, 12, 5, 0, 0, 0, 0, ber), time.Date(2026, 12, 6, 0, 0, 0, 0, ber)
	out, err = Patch(strings.ReplaceAll(raw, "\r\n", "\n"), EventPatch{Location: &empty, AllDay: &allDay, Start: &ds, End: &de}, now)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "\r") || strings.Contains(out, "LOCATION") || !strings.Contains(out, "\nDTSTART;VALUE=DATE:20261205\n") ||
		!strings.Contains(out, "\nDTEND;VALUE=DATE:20261206\n") || !strings.Contains(out, "\nSUMMARY;LANGUAGE=de:Alt\n") {
		t.Fatalf("second patch:\n%s", out)
	}

	// Errors: no single VEVENT, all-day switch without times.
	if _, err := Patch(cal(append(ev("UID:a", "DTSTART:20261124T080000Z"), ev("UID:a", "DTSTART:20261125T080000Z")...)...), EventPatch{Title: &title}, now); err == nil {
		t.Fatal("two VEVENTs: expected error")
	}
	if _, err := Patch(raw, EventPatch{AllDay: &allDay}, now); err == nil {
		t.Fatal("all-day without times: expected error")
	}
	// Missing SEQUENCE starts at 1.
	out, _ = Patch(cal(ev("UID:a", "DTSTART:20261124T080000Z")...), EventPatch{Title: &title}, now)
	if !strings.Contains(out, "\r\nSEQUENCE:1\r\n") || !strings.Contains(out, "\r\nSUMMARY:Neu\\, besser\r\n") {
		t.Fatalf("missing sequence:\n%s", out)
	}
}
