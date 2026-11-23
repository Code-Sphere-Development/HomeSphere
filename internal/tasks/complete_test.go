package tasks

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"smarthome/internal/policy"
)

var (
	subA    = policy.Subject{UserID: "ua"} // complete
	subB    = policy.Subject{UserID: "ub"} // complete
	subEdit = policy.Subject{UserID: "ue"} // edit
	subView = policy.Subject{UserID: "uv"} // view
	subNone = policy.Subject{UserID: "un"} // no entry
)

// completeFixture returns a fixture with the users above, persons p1–p3
// and a list granting them their levels.
func completeFixture(t *testing.T) (*fixture, List) {
	t.Helper()
	f := newFixture(t)
	for _, u := range []string{"ua", "ub", "ue", "uv", "un"} {
		f.user(u)
	}
	for _, p := range []string{"p1", "p2", "p3"} {
		f.person(p)
	}
	l := f.list("Putzplan")
	if err := f.st.SetAccess(context.Background(), l.ID, []AccessEntry{
		{UserID: "ua", Level: LevelComplete},
		{UserID: "ub", Level: LevelComplete},
		{UserID: "ue", Level: LevelEdit},
		{UserID: "uv", Level: LevelView},
	}); err != nil {
		t.Fatal(err)
	}
	return f, l
}

func weekly(days ...string) *Rule {
	return &Rule{Freq: FreqWeekly, Interval: 1, Weekdays: days, Mode: ModeFixed}
}

func (f *fixture) history(taskID string) []Completion {
	f.t.Helper()
	h, err := f.st.History(context.Background(), subEdit, taskID, 0)
	if err != nil {
		f.t.Fatal(err)
	}
	return h
}

func TestCompleteOneOff(t *testing.T) {
	f, l := completeFixture(t)
	ctx := context.Background()
	task := f.task(Task{ListID: l.ID, Title: "Rauchmelder tauschen", AssigneeID: "p1"})

	if _, err := f.st.Complete(ctx, subNone, task.ID, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no access: %v", err)
	}
	if _, err := f.st.Complete(ctx, subView, task.ID, ""); !errors.Is(err, ErrForbidden) {
		t.Fatalf("view only: %v", err)
	}
	if _, err := f.st.Complete(ctx, subA, "nope", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	if _, err := f.st.Complete(ctx, subA, task.ID, "2026-11-30"); !errors.Is(err, ErrAlreadyDone) {
		t.Fatalf("wrong expected due: %v", err)
	}
	got, err := f.st.Complete(ctx, subA, task.ID, "")
	if err != nil || got.DoneAt == nil || !got.DoneAt.Equal(f.now) || got.DoneBy != "ua" {
		t.Fatalf("complete: %+v %v", got, err)
	}
	if _, err := f.st.Complete(ctx, subB, task.ID, ""); !errors.Is(err, ErrAlreadyDone) {
		t.Fatalf("second complete: %v", err)
	}
	h := f.history(task.ID)
	if len(h) != 1 || h[0].DoneBy != "ua" || h[0].PersonID != "p1" || h[0].DueDate != "" || h[0].Skipped {
		t.Fatalf("history: %+v", h)
	}
	if _, err := f.st.History(ctx, subNone, task.ID, 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("history without access: %v", err)
	}
	if h, err := f.st.History(ctx, subView, task.ID, 0); err != nil || len(h) != 1 {
		t.Fatalf("history with view: %+v %v", h, err)
	}
}

func TestCompleteRecurringAdvancesAndRotates(t *testing.T) {
	f, l := completeFixture(t)
	ctx := context.Background()
	// Monday 2026-11-23 is today; weekly on Mondays, three persons.
	task := f.task(Task{ListID: l.ID, Title: "Bad", DueDate: "2026-11-23", Rule: weekly("mo"),
		Rotation: []string{"p1", "p2", "p3"}})
	if task.AssigneeID != "p1" {
		t.Fatalf("default assignee %q", task.AssigneeID)
	}
	wantPersons := []string{"p2", "p3", "p1"}
	wantDue := []string{"2026-11-30", "2026-12-07", "2026-12-14"}
	due := task.DueDate
	for i := range 3 {
		got, err := f.st.Complete(ctx, subA, task.ID, due)
		if err != nil {
			t.Fatal(err)
		}
		if got.DueDate != wantDue[i] || got.AssigneeID != wantPersons[i] || got.DoneAt != nil {
			t.Fatalf("step %d: due %s assignee %s done %v", i, got.DueDate, got.AssigneeID, got.DoneAt)
		}
		due = got.DueDate
		f.now = f.now.Add(time.Second)
	}
	h := f.history(task.ID)
	if len(h) != 3 || h[0].DueDate != "2026-12-07" || h[0].PersonID != "p3" || h[2].DueDate != "2026-11-23" || h[2].PersonID != "p1" {
		t.Fatalf("history: %+v", h)
	}

	// Two weeks late: the fixed rule jumps past today, the dates in
	// between are skipped with the person who was due, the rotation moves
	// once.
	f.now = time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC) // Tuesday
	got, err := f.st.Complete(ctx, subA, task.ID, "2026-12-14")
	if err != nil || got.DueDate != "2027-01-04" || got.AssigneeID != "p2" {
		t.Fatalf("late: %+v %v", got, err)
	}
	h = f.history(task.ID)
	if len(h) != 6 || !h[0].Skipped || h[0].DueDate != "2026-12-28" || h[1].DueDate != "2026-12-21" ||
		!h[1].Skipped || h[2].Skipped || h[2].DueDate != "2026-12-14" || h[0].PersonID != "p1" || h[2].PersonID != "p1" {
		t.Fatalf("late history: %+v", h)
	}
	if h[0].DoneBy != "" || h[2].DoneBy != "ua" {
		t.Fatalf("done by: %+v", h)
	}

	// after_done counts from today and has no rotation here.
	ad := f.task(Task{ListID: l.ID, Title: "Pflanzen", DueDate: "2026-12-20", AssigneeID: "p3",
		Rule: &Rule{Freq: FreqDaily, Interval: 3, Mode: ModeAfterDone}})
	if got, err := f.st.Complete(ctx, subA, ad.ID, "2026-12-20"); err != nil || got.DueDate != "2027-01-01" || got.AssigneeID != "p3" {
		t.Fatalf("after_done: %+v %v", got, err)
	}
}

func TestCompleteConcurrentAdvancesOnce(t *testing.T) {
	f, l := completeFixture(t)
	ctx := context.Background()
	task := f.task(Task{ListID: l.ID, Title: "Müll", DueDate: "2026-11-23", Rule: weekly("mo"),
		Rotation: []string{"p1", "p2"}})
	const n = 8
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := range n {
		wg.Go(func() {
			sub := subA
			if i%2 == 1 {
				sub = subB
			}
			_, errs[i] = f.st.Complete(ctx, sub, task.ID, "2026-11-23")
		})
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case !errors.Is(err, ErrAlreadyDone):
			t.Fatalf("unexpected error: %v", err)
		}
	}
	got, _ := f.st.GetTask(ctx, task.ID)
	if ok != 1 || got.DueDate != "2026-11-30" || got.AssigneeID != "p2" || len(f.history(task.ID)) != 1 {
		t.Fatalf("ok %d, task %+v, history %+v", ok, got, f.history(task.ID))
	}
}

func TestRotationRemovedPerson(t *testing.T) {
	f, l := completeFixture(t)
	ctx := context.Background()
	f.person("p4")
	rot := []string{"p1", "p2", "p3", "p4"}

	// The next person was deleted: passed over.
	task := f.task(Task{ListID: l.ID, Title: "Flur", DueDate: "2026-11-23", Rule: weekly("mo"),
		Rotation: rot, AssigneeID: "p2"})
	f.exec(`DELETE FROM helper_persons WHERE id = 'p3'`)
	got, err := f.st.Complete(ctx, subA, task.ID, "2026-11-23")
	if err != nil || got.AssigneeID != "p4" {
		t.Fatalf("deleted next: %+v %v", got, err)
	}
	// Wrapping around still passes over the deleted person.
	if got, err = f.st.Complete(ctx, subA, task.ID, got.DueDate); err != nil || got.AssigneeID != "p1" {
		t.Fatalf("wrap: %+v %v", got, err)
	}

	// The current assignee was deleted (assignee_id became NULL): the
	// first person is next.
	task2 := f.task(Task{ListID: l.ID, Title: "Küche", DueDate: "2026-11-23", Rule: weekly("mo"),
		Rotation: []string{"p4", "p2"}, AssigneeID: "p2"})
	f.exec(`DELETE FROM helper_persons WHERE id = 'p2'`)
	if got, err = f.st.Complete(ctx, subA, task2.ID, "2026-11-23"); err != nil || got.AssigneeID != "p4" {
		t.Fatalf("deleted assignee: %+v %v", got, err)
	}

	// The current assignee was taken out of the rotation: the first
	// person is next.
	task3 := f.task(Task{ListID: l.ID, Title: "Keller", DueDate: "2026-11-23", Rule: weekly("mo"),
		Rotation: []string{"p1", "p4"}, AssigneeID: "p4"})
	task3.Rotation = []string{"p1"}
	if task3, err = f.st.UpdateTask(ctx, task3); err != nil || task3.AssigneeID != "p4" {
		t.Fatalf("update: %+v %v", task3, err)
	}
	if got, err = f.st.Complete(ctx, subA, task3.ID, "2026-11-23"); err != nil || got.AssigneeID != "p1" {
		t.Fatalf("taken out: %+v %v", got, err)
	}

	// Nobody of the rotation exists any more: the assignee stays.
	task4 := f.task(Task{ListID: l.ID, Title: "Dach", DueDate: "2026-11-23", Rule: weekly("mo"),
		Rotation: []string{"p1"}, AssigneeID: "p4"})
	f.exec(`DELETE FROM helper_persons WHERE id = 'p1'`)
	if got, err = f.st.Complete(ctx, subA, task4.ID, "2026-11-23"); err != nil || got.AssigneeID != "p4" {
		t.Fatalf("empty rotation: %+v %v", got, err)
	}
}

func TestUndoRestores(t *testing.T) {
	f, l := completeFixture(t)
	ctx := context.Background()
	task := f.task(Task{ListID: l.ID, Title: "Bad", DueDate: "2026-11-02", Rule: weekly("mo"),
		Rotation: []string{"p1", "p2"}, AssigneeID: "p2"})
	before, _ := f.st.GetTask(ctx, task.ID)

	// Three weeks late: completion plus skipped dates.
	got, err := f.st.Complete(ctx, subA, task.ID, "2026-11-02")
	if err != nil || got.DueDate != "2026-11-30" || got.AssigneeID != "p1" || len(f.history(task.ID)) != 3 {
		t.Fatalf("complete: %+v %v %+v", got, err, f.history(task.ID))
	}
	f.now = f.now.Add(9 * time.Minute)
	got, err = f.st.Undo(ctx, subA, task.ID)
	if err != nil || got.DueDate != before.DueDate || got.AssigneeID != before.AssigneeID || got.DoneAt != nil {
		t.Fatalf("undo: %+v %v", got, err)
	}
	if h := f.history(task.ID); len(h) != 0 {
		t.Fatalf("history after undo: %+v", h)
	}
	if _, err := f.st.Undo(ctx, subA, task.ID); !errors.Is(err, ErrUndoExpired) {
		t.Fatalf("nothing to undo: %v", err)
	}

	// Undo only reverts the last of two completions.
	got, _ = f.st.Complete(ctx, subA, task.ID, "2026-11-02")
	f.now = f.now.Add(time.Second)
	got, _ = f.st.Complete(ctx, subA, task.ID, got.DueDate)
	if got.DueDate != "2026-12-07" || got.AssigneeID != "p2" {
		t.Fatalf("second: %+v", got)
	}
	if got, err = f.st.Undo(ctx, subA, task.ID); err != nil || got.DueDate != "2026-11-30" || got.AssigneeID != "p1" {
		t.Fatalf("undo second: %+v %v", got, err)
	}
	if h := f.history(task.ID); len(h) != 3 {
		t.Fatalf("history keeps the first completion: %+v", h)
	}

	// One-off task.
	one := f.task(Task{ListID: l.ID, Title: "Lampe", DueDate: "2026-11-25"})
	if _, err := f.st.Complete(ctx, subA, one.ID, "2026-11-25"); err != nil {
		t.Fatal(err)
	}
	if got, err = f.st.Undo(ctx, subA, one.ID); err != nil || got.DoneAt != nil || got.DoneBy != "" || got.DueDate != "2026-11-25" {
		t.Fatalf("undo one-off: %+v %v", got, err)
	}
	if len(f.history(one.ID)) != 0 {
		t.Fatal("one-off history after undo")
	}
}

func TestUndoExpired(t *testing.T) {
	f, l := completeFixture(t)
	ctx := context.Background()
	task := f.task(Task{ListID: l.ID, Title: "Bad", DueDate: "2026-11-23", Rule: weekly("mo")})
	if _, err := f.st.Complete(ctx, subA, task.ID, "2026-11-23"); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(UndoWindow + time.Second)
	if _, err := f.st.Undo(ctx, subA, task.ID); !errors.Is(err, ErrUndoExpired) {
		t.Fatalf("expired: %v", err)
	}
	if _, err := f.st.Undo(ctx, subEdit, task.ID); !errors.Is(err, ErrUndoExpired) {
		t.Fatalf("expired for edit: %v", err)
	}
	if got, _ := f.st.GetTask(ctx, task.ID); got.DueDate != "2026-11-30" {
		t.Fatalf("task changed: %+v", got)
	}

	// An edit after completing blocks the undo even inside the window, so
	// restoring never overwrites it.
	got, err := f.st.Complete(ctx, subA, task.ID, "2026-11-30")
	if err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(time.Minute)
	got.Title = "Bad und WC"
	if _, err := f.st.UpdateTask(ctx, got); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(time.Minute)
	if _, err := f.st.Undo(ctx, subA, task.ID); !errors.Is(err, ErrUndoExpired) {
		t.Fatalf("undo after edit: %v", err)
	}
	if got, _ := f.st.GetTask(ctx, task.ID); got.DueDate != "2026-12-07" || got.Title != "Bad und WC" {
		t.Fatalf("edit overwritten: %+v", got)
	}
}

func TestUndoOtherUserNeedsEdit(t *testing.T) {
	f, l := completeFixture(t)
	ctx := context.Background()
	task := f.task(Task{ListID: l.ID, Title: "Bad", DueDate: "2026-11-23", Rule: weekly("mo")})
	if _, err := f.st.Complete(ctx, subA, task.ID, "2026-11-23"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		sub  policy.Subject
		want error
	}{
		{"no access", subNone, ErrNotFound},
		{"view", subView, ErrForbidden},
		{"other user with complete", subB, ErrForbidden},
		{"subject without user", policy.Subject{}, ErrNotFound},
	} {
		if _, err := f.st.Undo(ctx, c.sub, task.ID); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
	if got, err := f.st.Undo(ctx, subEdit, task.ID); err != nil || got.DueDate != "2026-11-23" {
		t.Fatalf("edit: %+v %v", got, err)
	}
}

func TestReopen(t *testing.T) {
	f, l := completeFixture(t)
	ctx := context.Background()
	task := f.task(Task{ListID: l.ID, Title: "Lampe"})
	if _, err := f.st.Complete(ctx, subA, task.ID, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.Reopen(ctx, subView, task.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("view: %v", err)
	}
	if _, err := f.st.Reopen(ctx, subNone, task.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("none: %v", err)
	}
	// Long after the undo window, by another user.
	f.now = f.now.Add(48 * time.Hour)
	got, err := f.st.Reopen(ctx, subB, task.ID)
	if err != nil || got.DoneAt != nil || got.DoneBy != "" {
		t.Fatalf("reopen: %+v %v", got, err)
	}
	if h := f.history(task.ID); len(h) != 0 {
		t.Fatalf("history after reopen: %+v", h)
	}
	if got, err = f.st.Reopen(ctx, subB, task.ID); err != nil || got.DoneAt != nil {
		t.Fatalf("reopen open: %+v %v", got, err)
	}
	if _, err := f.st.Complete(ctx, subA, task.ID, ""); err != nil {
		t.Fatalf("complete again: %v", err)
	}

	rec := f.task(Task{ListID: l.ID, Title: "Bad", DueDate: "2026-11-23", Rule: weekly("mo")})
	if _, err := f.st.Reopen(ctx, subA, rec.ID); !errors.Is(err, ErrInvalid) {
		t.Fatalf("recurring: %v", err)
	}
}

func TestPruneHistory(t *testing.T) {
	f, l := completeFixture(t)
	ctx := context.Background()
	task := f.task(Task{ListID: l.ID, Title: "Bad", DueDate: "2026-11-23", Rule: weekly("mo")})
	start := f.now
	due := task.DueDate
	for range 3 {
		got, err := f.st.Complete(ctx, subA, task.ID, due)
		if err != nil {
			t.Fatal(err)
		}
		due = got.DueDate
		f.now = f.now.Add(7 * 24 * time.Hour)
	}
	f.st.SetHistoryDays(func(context.Context) int { return 10 })
	f.now = start.Add(17*24*time.Hour + time.Hour) // completions 17, 10 and 3 days ago
	n, err := f.st.PruneHistory(ctx)
	if err != nil || n != 2 {
		t.Fatalf("pruned %d %v", n, err)
	}
	h := f.history(task.ID)
	if len(h) != 1 || h[0].DueDate != "2026-12-07" {
		t.Fatalf("left: %+v", h)
	}
	// Default 365 days keeps it.
	f.st.SetHistoryDays(func(context.Context) int { return DefaultHistoryDays })
	if n, err := f.st.PruneHistory(ctx); err != nil || n != 0 {
		t.Fatalf("default: %d %v", n, err)
	}
}

// An edit based on the version before a completion must not roll the
// advanced due date back (lost update).
func TestUpdateTaskIfUnchangedConflictsAfterComplete(t *testing.T) {
	f, l := completeFixture(t)
	ctx := context.Background()
	task := f.task(Task{ListID: l.ID, Title: "Bad", DueDate: "2026-11-23", Rule: weekly("mo"),
		Rotation: []string{"p1", "p2"}})
	snapshot := task // the dialog opened here
	f.now = f.now.Add(time.Second)
	done, err := f.st.Complete(ctx, subA, task.ID, task.DueDate)
	if err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(time.Second)
	stale := snapshot
	stale.Title = "Bad putzen"
	if _, err := f.st.UpdateTaskIfUnchanged(ctx, stale, snapshot.UpdatedAt); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale edit: %v", err)
	}
	got, err := f.st.GetTask(ctx, task.ID)
	if err != nil || got.DueDate != "2026-11-30" || got.AssigneeID != "p2" || got.Title != "Bad" {
		t.Fatalf("after stale edit: %+v %v", got, err)
	}
	fresh := done
	fresh.Title = "Bad putzen"
	if got, err = f.st.UpdateTaskIfUnchanged(ctx, fresh, done.UpdatedAt); err != nil || got.Title != "Bad putzen" ||
		got.DueDate != "2026-11-30" {
		t.Fatalf("current edit: %+v %v", got, err)
	}
	if _, err := f.st.UpdateTaskIfUnchanged(ctx, Task{ID: "nope", Title: "x"}, done.UpdatedAt); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
}

func TestLastCompletionNewestPerTask(t *testing.T) {
	f, l := completeFixture(t)
	ctx := context.Background()
	a := f.task(Task{ListID: l.ID, Title: "A", DueDate: "2026-11-23", Rule: weekly("mo")})
	b := f.task(Task{ListID: l.ID, Title: "B"})
	none := f.task(Task{ListID: l.ID, Title: "C"})
	due := a.DueDate
	for i := range 3 {
		f.now = f.now.Add(time.Minute)
		got, err := f.st.Complete(ctx, subA, a.ID, due)
		if err != nil {
			t.Fatal(i, err)
		}
		due = got.DueDate
	}
	if _, err := f.st.Complete(ctx, subB, b.ID, ""); err != nil {
		t.Fatal(err)
	}
	last, err := f.st.LastCompletions(ctx, l.ID)
	if err != nil || len(last) != 2 || last[a.ID].DueDate != "2026-12-07" || last[b.ID].DoneBy != "ub" {
		t.Fatalf("last completions: %+v %v", last, err)
	}
	if c, ok, err := f.st.LastCompletion(ctx, a.ID); err != nil || !ok || c != last[a.ID] {
		t.Fatalf("last completion: %+v %v %v", c, ok, err)
	}
	if _, ok, err := f.st.LastCompletion(ctx, none.ID); err != nil || ok {
		t.Fatalf("without completion: %v %v", ok, err)
	}
}
