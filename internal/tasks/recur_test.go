package tasks

import (
	"errors"
	"slices"
	"testing"
	"time"
)

func d(s string) Date {
	v, err := ParseDate(s)
	if err != nil {
		panic(err)
	}
	return v
}

func ds(xs []Date) []string {
	out := make([]string, len(xs))
	for i, x := range xs {
		out[i] = x.String()
	}
	return out
}

func TestNextWeeklyWeekdays(t *testing.T) {
	r := Rule{Freq: FreqWeekly, Interval: 1, Weekdays: []string{"th", "mo"}, Mode: ModeFixed}
	// 2026-11-23 is a Monday.
	cases := []struct{ due, today, want string }{
		{"2026-11-23", "2026-11-23", "2026-11-26"}, // Mo → Th
		{"2026-11-26", "2026-11-26", "2026-11-30"}, // Th → next Mo
		{"2026-11-23", "2026-11-20", "2026-11-26"}, // completed early: after due
	}
	for _, c := range cases {
		next, skipped := Next(r, d(c.due), d(c.today), d(c.today))
		if next.String() != c.want || len(skipped) != 0 {
			t.Errorf("due %s today %s: next %s skipped %v, want %s", c.due, c.today, next, ds(skipped), c.want)
		}
	}
	// Across the DST change (2026-10-25 in Europe) nothing shifts: dates
	// are civil dates.
	next, _ := Next(r, d("2026-10-22"), d("2026-10-22"), d("2026-10-22"))
	if next.String() != "2026-10-26" {
		t.Fatalf("DST week: %s", next)
	}
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("no tzdata")
	}
	// 23:30 UTC on Oct 25 is already Oct 26 in Berlin.
	if got := DateOf(time.Date(2026, 10, 25, 23, 30, 0, 0, time.UTC), berlin); got.String() != "2026-10-26" {
		t.Fatalf("DateOf: %s", got)
	}
}

func TestNextMonthEnd(t *testing.T) {
	r := Rule{Freq: FreqMonthly, Interval: 1, Monthday: 31, Mode: ModeFixed}
	want := []string{"2026-02-28", "2026-03-31", "2026-04-30", "2026-05-31"}
	due := d("2026-01-31")
	for _, w := range want {
		due, _ = Next(r, due, due, due)
		if due.String() != w {
			t.Fatalf("got %s, want %s", due, w)
		}
	}
	// after_done from Jan 31 lands on the month's last day.
	a := Rule{Freq: FreqMonthly, Interval: 1, Mode: ModeAfterDone}
	if next, _ := Next(a, d("2026-01-10"), d("2026-01-31"), d("2026-01-31")); next.String() != "2026-02-28" {
		t.Fatalf("after_done month end: %s", next)
	}
}

func TestNextFeb29(t *testing.T) {
	r := Rule{Freq: FreqYearly, Interval: 1, Month: 2, Monthday: 29, Mode: ModeFixed}
	due := d("2028-02-29")
	for _, w := range []string{"2029-02-28", "2030-02-28", "2031-02-28", "2032-02-29"} {
		due, _ = Next(r, due, due, due)
		if due.String() != w {
			t.Fatalf("got %s, want %s", due, w)
		}
	}
	a := Rule{Freq: FreqYearly, Interval: 1, Mode: ModeAfterDone}
	if next, _ := Next(a, d("2028-02-29"), d("2028-02-29"), d("2028-02-29")); next.String() != "2029-02-28" {
		t.Fatalf("after_done Feb 29: %s", next)
	}
}

func TestNextFixedLateSkips(t *testing.T) {
	r := Rule{Freq: FreqWeekly, Interval: 1, Weekdays: []string{"mo"}, Mode: ModeFixed}
	// Due Mo Nov 2, completed two weeks late on We Nov 18: Nov 9 and 16
	// were skipped, next is Nov 23.
	next, skipped := Next(r, d("2026-11-02"), d("2026-11-18"), d("2026-11-18"))
	if next.String() != "2026-11-23" || !slices.Equal(ds(skipped), []string{"2026-11-09", "2026-11-16"}) {
		t.Fatalf("next %s skipped %v", next, ds(skipped))
	}
	// A planned date on today itself is the one just done: not skipped,
	// and next is after today.
	next, skipped = Next(r, d("2026-11-02"), d("2026-11-16"), d("2026-11-16"))
	if next.String() != "2026-11-23" || !slices.Equal(ds(skipped), []string{"2026-11-09"}) {
		t.Fatalf("on planned day: next %s skipped %v", next, ds(skipped))
	}
	// Daily, 200 days late: at most 50 skipped, the latest ones.
	dr := Rule{Freq: FreqDaily, Interval: 1, Mode: ModeFixed}
	next, skipped = Next(dr, d("2026-01-01"), d("2026-07-20"), d("2026-07-20"))
	if next.String() != "2026-07-21" || len(skipped) != maxSkipped {
		t.Fatalf("daily: next %s, %d skipped", next, len(skipped))
	}
	if skipped[0].String() != "2026-05-31" || skipped[49].String() != "2026-07-19" {
		t.Fatalf("daily skipped range %s..%s", skipped[0], skipped[49])
	}
}

func TestNextAfterDone(t *testing.T) {
	r := Rule{Freq: FreqDaily, Interval: 3, Mode: ModeAfterDone}
	next, skipped := Next(r, d("2026-11-01"), d("2026-11-20"), d("2026-11-20"))
	if next.String() != "2026-11-23" || skipped != nil {
		t.Fatalf("next %s skipped %v", next, skipped)
	}
	w := Rule{Freq: FreqWeekly, Interval: 2, Mode: ModeAfterDone}
	if next, _ := Next(w, d("2026-11-01"), d("2026-11-20"), d("2026-11-20")); next.String() != "2026-12-04" {
		t.Fatalf("weekly after_done: %s", next)
	}
}

func TestNextInterval(t *testing.T) {
	cases := []struct {
		r              Rule
		due, today, nx string
		skipped        int
	}{
		{Rule{Freq: FreqDaily, Interval: 3, Mode: ModeFixed}, "2026-11-01", "2026-11-01", "2026-11-04", 0},
		{Rule{Freq: FreqDaily, Interval: 3, Mode: ModeFixed}, "2026-11-01", "2026-11-08", "2026-11-10", 2},
		// Every second week on Mo and Fr, anchored at the week of due.
		{Rule{Freq: FreqWeekly, Interval: 2, Weekdays: []string{"mo", "fr"}, Mode: ModeFixed}, "2026-11-23", "2026-11-23", "2026-11-27", 0},
		{Rule{Freq: FreqWeekly, Interval: 2, Weekdays: []string{"mo", "fr"}, Mode: ModeFixed}, "2026-11-27", "2026-11-27", "2026-12-07", 0},
		{Rule{Freq: FreqMonthly, Interval: 3, Monthday: 15, Mode: ModeFixed}, "2026-01-15", "2026-01-15", "2026-04-15", 0},
		{Rule{Freq: FreqMonthly, Interval: 3, Monthday: 15, Mode: ModeFixed}, "2026-11-15", "2026-11-15", "2027-02-15", 0},
		{Rule{Freq: FreqYearly, Interval: 2, Month: 3, Monthday: 1, Mode: ModeFixed}, "2026-03-01", "2029-01-01", "2030-03-01", 1},
	}
	for i, c := range cases {
		next, skipped := Next(c.r, d(c.due), d(c.today), d(c.today))
		if next.String() != c.nx || len(skipped) != c.skipped {
			t.Errorf("case %d: next %s skipped %v, want %s / %d", i, next, ds(skipped), c.nx, c.skipped)
		}
	}
}

func TestOccurrencesWeek(t *testing.T) {
	r := Rule{Freq: FreqWeekly, Interval: 1, Weekdays: []string{"mo", "th"}, Mode: ModeFixed}
	// Week Mo Nov 30 – Su Dec 6, series starting Nov 26.
	got := ds(Occurrences(r, d("2026-11-26"), d("2026-11-30"), d("2026-12-06")))
	if !slices.Equal(got, []string{"2026-11-30", "2026-12-03"}) {
		t.Fatalf("weekly: %v", got)
	}
	// The series start counts even if it is not a planned weekday; earlier
	// days of the week are not part of the series.
	got = ds(Occurrences(r, d("2026-11-25"), d("2026-11-23"), d("2026-11-29")))
	if !slices.Equal(got, []string{"2026-11-25", "2026-11-26"}) {
		t.Fatalf("start week: %v", got)
	}
	daily := Rule{Freq: FreqDaily, Interval: 2, Mode: ModeFixed}
	got = ds(Occurrences(daily, d("2026-11-01"), d("2026-11-23"), d("2026-11-29")))
	if !slices.Equal(got, []string{"2026-11-23", "2026-11-25", "2026-11-27", "2026-11-29"}) {
		t.Fatalf("daily: %v", got)
	}
	after := Rule{Freq: FreqDaily, Interval: 1, Mode: ModeAfterDone}
	if got = ds(Occurrences(after, d("2026-11-24"), d("2026-11-23"), d("2026-11-29"))); !slices.Equal(got, []string{"2026-11-24"}) {
		t.Fatalf("after_done: %v", got)
	}
	if got = ds(Occurrences(after, d("2026-12-24"), d("2026-11-23"), d("2026-11-29"))); len(got) != 0 {
		t.Fatalf("after_done outside: %v", got)
	}
}

func TestRuleValidate(t *testing.T) {
	ok := []string{
		`{"freq":"weekly","interval":1,"weekdays":["mo","th"],"mode":"fixed"}`,
		`{"freq":"monthly","interval":1,"monthday":1,"mode":"fixed"}`,
		`{"freq":"daily","interval":3,"mode":"after_done"}`,
		`{"freq":"yearly","interval":1,"monthday":29,"month":2,"mode":"fixed"}`,
		`{"freq":"weekly","interval":365,"mode":"after_done"}`,
	}
	for _, s := range ok {
		r, err := ParseRule(s)
		if err != nil {
			t.Errorf("%s: %v", s, err)
			continue
		}
		if r.JSON() != s {
			t.Errorf("round trip: %s → %s", s, r.JSON())
		}
	}
	bad := []string{
		`{"freq":"hourly","interval":1,"mode":"fixed"}`,
		`{"freq":"daily","interval":0,"mode":"fixed"}`,
		`{"freq":"daily","interval":366,"mode":"fixed"}`,
		`{"freq":"daily","interval":1,"mode":"sometimes"}`,
		`{"freq":"weekly","interval":1,"mode":"fixed"}`,
		`{"freq":"weekly","interval":1,"weekdays":["mo","mo"],"mode":"fixed"}`,
		`{"freq":"weekly","interval":1,"weekdays":["xx"],"mode":"fixed"}`,
		`{"freq":"weekly","interval":1,"weekdays":["mo"],"mode":"after_done"}`,
		`{"freq":"daily","interval":1,"weekdays":["mo"],"mode":"fixed"}`,
		`{"freq":"monthly","interval":1,"mode":"fixed"}`,
		`{"freq":"monthly","interval":1,"monthday":32,"mode":"fixed"}`,
		`{"freq":"monthly","interval":1,"monthday":1,"month":2,"mode":"fixed"}`,
		`{"freq":"yearly","interval":1,"monthday":30,"month":2,"mode":"fixed"}`,
		`{"freq":"yearly","interval":1,"monthday":1,"month":13,"mode":"fixed"}`,
		`{"freq":"daily","interval":1,"mode":"fixed","extra":1}`,
		`not json`,
	}
	for _, s := range bad {
		if _, err := ParseRule(s); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", s, err)
		}
	}
	if r, err := ParseRule(""); r != nil || err != nil {
		t.Fatalf("empty: %v %v", r, err)
	}
}
