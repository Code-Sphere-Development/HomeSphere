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

	for _, r := range past.Rows {
		if r.Overdue || !r.OverdueSince.IsZero() {
			t.Fatalf("%s overdue: %+v", r.Title, r)
		}
	}

	// Overdue: Mondays and Thursdays, due last Monday (p1), not done by
	// today. The dates up to today stay with p1; the first one after today
	// is p2's, exactly what completing it now hands over to.
	flur := f.task(Task{ListID: l.ID, Title: "Flur", DueDate: "2026-11-16", Rule: weekly("mo", "th"),
		Rotation: []string{"p1", "p2", "p3"}})
	row := func(v WeekView, title string) WeekRow {
		t.Helper()
		for _, r := range v.Rows {
			if r.Title == title {
				return r
			}
		}
		t.Fatalf("no row %s: %+v", title, v.Rows)
		return WeekRow{}
	}
	cur := row(week("2026-11-23", l.ID), "Flur")
	if got := cellsString(cur); got != "2026-11-23 p1 open, 2026-11-26 p2 open" {
		t.Fatalf("overdue current week: %q", got)
	}
	if !cur.Overdue || cur.OverdueSince.String() != "2026-11-16" {
		t.Fatalf("overdue flag: %+v", cur)
	}
	if got := cellsString(row(week("2026-11-16", l.ID), "Flur")); got != "2026-11-16 p1 open, 2026-11-19 p1 open" {
		t.Fatalf("overdue past week: %q", got)
	}
	if got := cellsString(row(week("2026-11-30", l.ID), "Flur")); got != "2026-11-30 p3 open, 2026-12-03 p1 open" {
		t.Fatalf("overdue next week: %q", got)
	}
	done, err := f.st.Complete(ctx, subA, flur.ID, "2026-11-16")
	if err != nil || done.DueDate != "2026-11-26" || done.AssigneeID != "p2" {
		t.Fatalf("complete overdue: %+v %v", done, err)
	}
	// After completing: the completion and the skipped date come from the
	// history, one cell per date; no longer overdue. Today's planned date
	// counts as the one just done (Next): done by the same completion.
	cur = row(week("2026-11-23", l.ID), "Flur")
	if got := cellsString(cur); got != "2026-11-23 p1 done:ua, 2026-11-26 p2 open" || cur.Overdue {
		t.Fatalf("after complete: %q %+v", got, cur)
	}
	if got := cellsString(row(week("2026-11-16", l.ID), "Flur")); got != "2026-11-16 p1 done:ua, 2026-11-19 p1 open" {
		t.Fatalf("after complete, past week: %q", got)
	}

	// A history row on or after the current due date (the rule or due date
	// was edited) does not duplicate the computed cell.
	f.exec(`INSERT INTO task_completions(id, task_id, due_date, done_at, done_by, person_id, skipped)
		VALUES ('stale', ?, '2026-11-26', ?, 'ub', 'p3', 0)`, flur.ID, "2026-11-23T09:00:00.000000000Z")
	if got := cellsString(row(week("2026-11-23", l.ID), "Flur")); got != "2026-11-23 p1 done:ua, 2026-11-26 p2 open" {
		t.Fatalf("duplicate guard: %q", got)
	}

	// Without access to any of the lists: nothing.
	d, _ := ParseDate("2026-11-16")
	if v, err := f.st.Week(ctx, subNone, []string{l.ID, foreign.ID}, d); err != nil || len(v.Rows) != 0 || len(v.Days) != 7 {
		t.Fatalf("no access: %+v %v", v, err)
	}
}

func TestWeekStartBounded(t *testing.T) {
	f, l := completeFixture(t)
	ctx := context.Background()
	// Overdue since long ago, daily, two persons: the walk starts near the
	// week, the rotation still counts from today.
	f.task(Task{ListID: l.ID, Title: "Lüften", DueDate: "2020-01-01", Rule: &Rule{Freq: FreqDaily, Interval: 1, Mode: ModeFixed},
		Rotation: []string{"p1", "p2"}})
	today := f.st.Today() // 2026-11-23
	for _, start := range []Date{today.AddDays(-MaxWeekOffsetDays - 1), today.AddDays(MaxWeekOffsetDays + 1), NewDate(9999, 1, 1)} {
		if _, err := f.st.Week(ctx, subEdit, nil, start); err == nil || err.Error() != "tasks: invalid: start" {
			t.Fatalf("start %s: %v", start, err)
		}
	}
	// 364 days after today: 364 hand-overs from p1, so p1 again.
	v, err := f.st.Week(ctx, subEdit, nil, today.AddDays(364))
	if err != nil || len(v.Rows) != 1 {
		t.Fatalf("week: %+v %v", v, err)
	}
	if got := cellsString(v.Rows[0]); !strings.HasPrefix(got, "2027-11-22 p1 open, 2027-11-23 p2 open") || len(v.Rows[0].Cells) != 7 {
		t.Fatalf("cells: %s", got)
	}
	if _, err := f.st.Week(ctx, subEdit, nil, today.AddDays(-MaxWeekOffsetDays)); err != nil {
		t.Fatalf("lower bound: %v", err)
	}
}
