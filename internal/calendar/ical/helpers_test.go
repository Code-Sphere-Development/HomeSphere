package ical

import (
	"strings"
	"testing"
	"time"
)

// cal wraps VEVENT lines (or anything else) into a VCALENDAR with CRLF.
func cal(lines ...string) string {
	all := append([]string{"BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//Test//EN"}, lines...)
	all = append(all, "END:VCALENDAR")
	return strings.Join(all, "\r\n") + "\r\n"
}

func berlin(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func mustEvents(t *testing.T, raw string, platform *time.Location) []Event {
	t.Helper()
	c, err := Parse(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return Events(c, platform)
}

func expandRaw(t *testing.T, raw string, from, to time.Time) ([]Occurrence, map[string]string) {
	t.Helper()
	return Expand(mustEvents(t, raw, berlin(t)), from, to)
}

func keys(occ []Occurrence) []string {
	out := make([]string, len(occ))
	for i, o := range occ {
		out[i] = o.Key
	}
	return out
}

func utcStarts(occ []Occurrence) []string {
	out := make([]string, len(occ))
	for i, o := range occ {
		out[i] = o.Start.UTC().Format(time.RFC3339)
	}
	return out
}

func eqStrings(t *testing.T, what string, got, want []string) {
	t.Helper()
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("%s:\n got  %v\n want %v", what, got, want)
	}
}
