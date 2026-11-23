package tasks

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// cellsString renders the cells of a row as "date person done/open by".
func cellsString(r WeekRow) string {
	var parts []string
	for _, c := range r.Cells {
		state := "open"
		if c.Done {
			state = "done:" + c.DoneBy
		}
		parts = append(parts, fmt.Sprintf("%s %s %s", c.Date, c.PersonID, state))
	}
	return strings.Join(parts, ", ")
}

func TestWeekViewRotationAndDone(t *testing.T) {
	f, l := completeFixture(t)
	ctx := context.Background()
	foreign := f.list("Fremd")
	f.task(Task{ListID: foreign.ID, Title: "Geheim", DueDate: "2026-11-16", Rule: weekly("mo")})
	f.task(Task{ListID: l.ID, Title: "Einmalig", DueDate: "2026-11-18"})

	// Bad: Mondays and Thursdays, three persons; done on 11-16 by ua and
	// on 11-19 by ub.
	f.now = time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)
	bad := f.task(Task{ListID: l.ID, Title: "Bad", DueDate: "2026-11-16", Rule: weekly("mo", "th"),
		Rotation: []string{"p1", "p2", "p3"}})
	got, err := f.st.Complete(ctx, subA, bad.ID, "2026-11-16")
	if err != nil {
		t.Fatal(err)
	}
	f.now = time.Date(2026, 11, 19, 10, 0, 0, 0, time.UTC)
	if _, err := f.st.Complete(ctx, subB, bad.ID, got.DueDate); err != nil {
		t.Fatal(err)
	}

	// Müll: Fridays, due 11-06, completed late today (Monday 11-23): 11-13
	// and 11-20 are skipped.
	f.now = time.Date(2026, 11, 23, 10, 0, 0, 0, time.UTC)
	muell := f.task(Task{ListID: l.ID, Title: "Müll", DueDate: "2026-11-06", Rule: weekly("fr"),
		Rotation: []string{"p1", "p2"}})
	if _, err := f.st.Complete(ctx, subA, muell.ID, "2026-11-06"); err != nil {
		t.Fatal(err)
	}

	week := func(start string, lists ...string) WeekView {
		t.Helper()
		d, _ := ParseDate(start)
		v, err := f.st.Week(ctx, subA, lists, d)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	check := func(v WeekView, want map[string]string) {
		t.Helper()
		if len(v.Rows) != len(want) {
			t.Fatalf("rows: %+v", v.Rows)
		}
		for _, r := range v.Rows {
			if got := cellsString(r); got != want[r.Title] {
				t.Errorf("%s: %q, want %q", r.Title, got, want[r.Title])
			}
		}
	}

	past := week("2026-11-16", l.ID, foreign.ID)
	if len(past.Days) != 7 || past.Days[0].String() != "2026-11-16" || past.Days[6].String() != "2026-11-22" {
		t.Fatalf("days: %v", past.Days)
	}
	if past.Rows[0].Title != "Bad" || past.Rows[1].Title != "Müll" {
		t.Fatalf("order: %+v", past.Rows)
	}
	check(past, map[string]string{
		"Bad":  "2026-11-16 p1 done:ua, 2026-11-19 p2 done:ub",
		"Müll": "2026-11-20 p1 open",
	})
	check(week("2026-11-23", l.ID), map[string]string{
		"Bad":  "2026-11-23 p3 open, 2026-11-26 p1 open",
		"Müll": "2026-11-27 p2 open",
	})
	check(week("2026-11-30"), map[string]string{
		"Bad":  "2026-11-30 p2 open, 2026-12-03 p3 open",
		"Müll": "2026-12-04 p1 open",
	})

	// Without access to any of the lists: nothing.
	d, _ := ParseDate("2026-11-16")
	if v, err := f.st.Week(ctx, subNone, []string{l.ID, foreign.ID}, d); err != nil || len(v.Rows) != 0 || len(v.Days) != 7 {
		t.Fatalf("no access: %+v %v", v, err)
	}
}
