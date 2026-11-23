package tasks

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"smarthome/internal/policy"
	"smarthome/internal/store"
)

type fixture struct {
	t   *testing.T
	db  *store.DB
	st  *Store
	now time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, db: db, now: time.Date(2026, 11, 23, 10, 0, 0, 0, time.UTC)}
	f.st = NewStore(db, func() time.Time { return f.now })
	f.st.SetLocation(func() *time.Location { return time.UTC })
	return f
}

func (f *fixture) exec(q string, args ...any) {
	f.t.Helper()
	if _, err := f.db.ExecContext(context.Background(), q, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) person(id string) {
	f.exec(`INSERT INTO helper_persons(id, name, created_at) VALUES (?,?,?)`, id, "Person "+id, store.FormatTime(f.now))
}

func (f *fixture) user(id string) {
	f.exec(`INSERT INTO users(id, username, display_name, kind, created_at) VALUES (?,?,?,'person',?)`,
		id, id, id, store.FormatTime(f.now))
}

func (f *fixture) role(id string) {
	f.exec(`INSERT INTO roles(id, name, created_at) VALUES (?,?,?)`, id, id, store.FormatTime(f.now))
}

func (f *fixture) list(name string) List {
	f.t.Helper()
	l, err := f.st.CreateList(context.Background(), List{Name: name, NotifyDue: true})
	if err != nil {
		f.t.Fatal(err)
	}
	return l
}

func (f *fixture) task(t Task) Task {
	f.t.Helper()
	got, err := f.st.CreateTask(context.Background(), t)
	if err != nil {
		f.t.Fatal(err)
	}
	return got
}

func (f *fixture) count(table string) int {
	f.t.Helper()
	var n int
	if err := f.db.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM `+table).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func TestListCRUDCascade(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.person("p1")
	f.exec(`INSERT INTO areas(id, name, created_at) VALUES ('a1','Bad',?)`, store.FormatTime(f.now))
	l := f.list("  Putzplan  ")
	if l.Name != "Putzplan" || l.Icon != DefaultIcon || l.NotifyOverdueTime != "" || !l.NotifyDue {
		t.Fatalf("defaults (empty overdue time = no digest): %+v", l)
	}
	f.list("Liste 10")
	f.list("liste 2")
	all, err := f.st.ListLists(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, x := range all {
		names = append(names, x.Name)
	}
	if !slices.Equal(names, []string{"liste 2", "Liste 10", "Putzplan"}) {
		t.Fatalf("order: %v", names)
	}

	l.AreaID, l.PersonID, l.NotifyDue, l.NotifyOverdueTime, l.Icon = "a1", "p1", false, "19:30", "mdi:broom"
	if l, err = f.st.UpdateList(ctx, l); err != nil || l.AreaID != "a1" || l.PersonID != "p1" || l.NotifyDue || l.NotifyOverdueTime != "19:30" {
		t.Fatalf("update: %+v %v", l, err)
	}
	for _, bad := range []List{
		{ID: l.ID, Name: " "},
		{ID: l.ID, Name: strings.Repeat("x", 101)},
		{ID: l.ID, Name: "x", AreaID: "nope"},
		{ID: l.ID, Name: "x", PersonID: "nope"},
		{ID: l.ID, Name: "x", NotifyOverdueTime: "25:00"},
	} {
		if _, err := f.st.UpdateList(ctx, bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	if _, err := f.st.UpdateList(ctx, List{ID: "nope", Name: "x"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update missing: %v", err)
	}

	// Deleting the area and person clears the references.
	f.exec(`DELETE FROM areas WHERE id = 'a1'`)
	f.exec(`DELETE FROM helper_persons WHERE id = 'p1'`)
	if l, _ = f.st.GetList(ctx, l.ID); l.AreaID != "" || l.PersonID != "" {
		t.Fatalf("set null: %+v", l)
	}

	f.user("u1")
	if err := f.st.SetAccess(ctx, l.ID, []AccessEntry{{UserID: "u1", Level: LevelView}}); err != nil {
		t.Fatal(err)
	}
	task := f.task(Task{ListID: l.ID, Title: "Bad putzen"})
	f.exec(`INSERT INTO task_completions(id, task_id, done_at) VALUES ('c1', ?, ?)`, task.ID, store.FormatTime(f.now))
	f.exec(`INSERT INTO task_reminders(task_id, due_date, kind, sent_at) VALUES (?, '2026-11-23', 'due', ?)`, task.ID, store.FormatTime(f.now))
	if err := f.st.DeleteList(ctx, l.ID); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"tasks", "task_list_access", "task_completions", "task_reminders"} {
		if n := f.count(table); n != 0 {
			t.Errorf("%s: %d rows left", table, n)
		}
	}
	if _, err := f.st.GetList(ctx, l.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get deleted: %v", err)
	}
	if err := f.st.DeleteList(ctx, l.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete twice: %v", err)
	}
}

func TestTaskValidation(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.person("p1")
	f.person("p2")
	l := f.list("Putzplan")
	weekly := &Rule{Freq: FreqWeekly, Interval: 1, Weekdays: []string{"mo"}, Mode: ModeFixed}

	got := f.task(Task{ListID: l.ID, Title: " Fenster ", Notes: "innen", DueDate: "2026-11-30", DueTime: "09:30",
		Rule: weekly, Rotation: []string{"p2", "p1"}, CreatedBy: "u1"})
	if got.Title != "Fenster" || got.AssigneeID != "p2" || got.Rule == nil || got.Rule.JSON() != weekly.JSON() ||
		!slices.Equal(got.Rotation, []string{"p2", "p1"}) || got.CreatedBy != "u1" || got.DueTime != "09:30" {
		t.Fatalf("created: %+v", got)
	}

	cases := []struct {
		t     Task
		field string
	}{
		{Task{Title: " "}, "title"},
		{Task{Title: strings.Repeat("ä", 201)}, "title"},
		{Task{Title: "x", Notes: strings.Repeat("n", 4001)}, "notes"},
		{Task{Title: "x", DueDate: "2026-02-30"}, "due_date"},
		{Task{Title: "x", DueTime: "09:00"}, "due_time"},
		{Task{Title: "x", DueDate: "2026-11-30", DueTime: "9:00"}, "due_time"},
		{Task{Title: "x", Rule: weekly}, "due_date"},
		{Task{Title: "x", DueDate: "2026-11-30", Rule: &Rule{Freq: FreqDaily, Interval: 0, Mode: ModeFixed}}, "recurrence.interval"},
		{Task{Title: "x", DueDate: "2026-11-30", Rotation: []string{"p1"}}, "rotation"},
		{Task{Title: "x", DueDate: "2026-11-30", Rule: weekly, Rotation: []string{"p1", "p1"}}, "rotation"},
		{Task{Title: "x", DueDate: "2026-11-30", Rule: weekly, Rotation: []string{"p1", "ghost"}}, "rotation"},
		{Task{Title: "x", AssigneeID: "ghost"}, "assignee_id"},
	}
	for _, c := range cases {
		c.t.ListID = l.ID
		_, err := f.st.CreateTask(ctx, c.t)
		if !errors.Is(err, ErrInvalid) || !strings.HasSuffix(err.Error(), ": "+c.field) {
			t.Errorf("%+v: %v, want %s", c.t, err, c.field)
		}
	}
	if _, err := f.st.CreateTask(ctx, Task{ListID: "nope", Title: "x"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing list: %v", err)
	}

	// Update replaces the editable fields; a rule removed makes a one-off.
	got.Title, got.Rule, got.Rotation, got.AssigneeID, got.DueTime = "Fenster putzen", nil, nil, "p1", ""
	upd, err := f.st.UpdateTask(ctx, got)
	if err != nil || upd.Title != "Fenster putzen" || upd.Rule != nil || upd.Rotation != nil || upd.AssigneeID != "p1" || upd.CreatedBy != "u1" {
		t.Fatalf("update: %+v %v", upd, err)
	}
	// Editing a done one-off keeps it done; giving it a rule reopens it.
	f.exec(`UPDATE tasks SET done_at = ?, done_by = 'u1' WHERE id = ?`, store.FormatTime(f.now), upd.ID)
	upd.Notes = "außen"
	if upd, err = f.st.UpdateTask(ctx, upd); err != nil || upd.DoneAt == nil || upd.DoneBy != "u1" {
		t.Fatalf("edit done one-off: %+v %v", upd, err)
	}
	upd.Rule = weekly
	if upd, err = f.st.UpdateTask(ctx, upd); err != nil || upd.DoneAt != nil || upd.DoneBy != "" || upd.Rule == nil {
		t.Fatalf("rule on done one-off: %+v %v", upd, err)
	}
	upd.Rule = nil
	if _, err := f.st.UpdateTask(ctx, Task{ID: "nope", Title: "x"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update missing: %v", err)
	}
	// A deleted person leaves the task without assignee.
	f.exec(`DELETE FROM helper_persons WHERE id = 'p1'`)
	if upd, _ = f.st.GetTask(ctx, upd.ID); upd.AssigneeID != "" {
		t.Fatalf("assignee after delete: %q", upd.AssigneeID)
	}
	if err := f.st.DeleteTask(ctx, upd.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.GetTask(ctx, upd.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get deleted: %v", err)
	}
}

func TestTaskSortOrder(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	l := f.list("Putzplan")
	f.task(Task{ListID: l.ID, Title: "undated b"})
	f.task(Task{ListID: l.ID, Title: "Undated A"})
	f.task(Task{ListID: l.ID, Title: "today untimed", DueDate: "2026-11-23"})
	f.task(Task{ListID: l.ID, Title: "today 18", DueDate: "2026-11-23", DueTime: "18:00"})
	f.task(Task{ListID: l.ID, Title: "today 08", DueDate: "2026-11-23", DueTime: "08:00"})
	f.task(Task{ListID: l.ID, Title: "overdue", DueDate: "2026-11-01"})
	f.task(Task{ListID: l.ID, Title: "Task 10", DueDate: "2026-12-01"})
	f.task(Task{ListID: l.ID, Title: "task 2", DueDate: "2026-12-01"})
	old := f.task(Task{ListID: l.ID, Title: "done long ago"})
	recent := f.task(Task{ListID: l.ID, Title: "done yesterday"})
	recent2 := f.task(Task{ListID: l.ID, Title: "done today"})
	f.exec(`UPDATE tasks SET done_at = ? WHERE id = ?`, store.FormatTime(f.now.AddDate(0, 0, -10)), old.ID)
	f.exec(`UPDATE tasks SET done_at = ? WHERE id = ?`, store.FormatTime(f.now.AddDate(0, 0, -1)), recent.ID)
	f.exec(`UPDATE tasks SET done_at = ? WHERE id = ?`, store.FormatTime(f.now.Add(-time.Hour)), recent2.ID)

	titles := func(includeDone bool) []string {
		ts, err := f.st.ListTasks(ctx, l.ID, includeDone, f.st.Today())
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, x := range ts {
			out = append(out, x.Title)
		}
		return out
	}
	open := []string{"overdue", "today 08", "today 18", "today untimed", "task 2", "Task 10", "Undated A", "undated b"}
	if got := titles(false); !slices.Equal(got, open) {
		t.Fatalf("open: %v", got)
	}
	if got := titles(true); !slices.Equal(got, append(open, "done today", "done yesterday")) {
		t.Fatalf("with done: %v", got)
	}
	f.st.SetDoneVisibleDays(func(context.Context) int { return 30 })
	if got := titles(true); len(got) != len(open)+3 || got[len(got)-1] != "done long ago" {
		t.Fatalf("30 days: %v", got)
	}
}

func TestLevelDecision(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for _, u := range []string{"u1", "u2", "u3", "u4"} {
		f.user(u)
	}
	for _, r := range []string{"r1", "r2", "r3"} {
		f.role(r)
	}
	a, b := f.list("A"), f.list("B")
	if err := f.st.SetAccess(ctx, a.ID, []AccessEntry{
		{RoleID: "r1", Level: LevelEdit},
		{UserID: "u1", Level: LevelView},
		{RoleID: "r2", Level: LevelView},
		{RoleID: "r3", Level: LevelComplete},
	}); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		sub  policy.Subject
		want Level
	}{
		{"user beats role", policy.Subject{UserID: "u1", RoleIDs: []string{"r1"}}, LevelView},
		{"highest role", policy.Subject{UserID: "u2", RoleIDs: []string{"r2", "r3"}}, LevelComplete},
		{"admin", policy.Subject{UserID: "u3", IsAdmin: true}, LevelEdit},
		{"disabled", policy.Subject{UserID: "u1", RoleIDs: []string{"r1"}, Disabled: true}, LevelNone},
		{"disabled admin", policy.Subject{UserID: "u3", IsAdmin: true, Disabled: true}, LevelNone},
		{"none", policy.Subject{UserID: "u4"}, LevelNone},
	}
	for _, c := range cases {
		got, err := f.st.LevelFor(ctx, c.sub, a.ID)
		if err != nil || got != c.want {
			t.Errorf("%s: %q %v, want %q", c.name, got, err, c.want)
		}
	}
	if _, err := f.st.LevelFor(ctx, policy.Subject{IsAdmin: true}, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing list: %v", err)
	}

	// Visible lists: only those with at least view, by name.
	vis, err := f.st.VisibleLists(ctx, policy.Subject{UserID: "u2", RoleIDs: []string{"r3"}})
	if err != nil || len(vis) != 1 || vis[0].ID != a.ID || vis[0].Level != LevelComplete {
		t.Fatalf("visible u2: %+v %v", vis, err)
	}
	if vis, _ = f.st.VisibleLists(ctx, policy.Subject{UserID: "u4"}); len(vis) != 0 {
		t.Fatalf("visible u4: %+v", vis)
	}
	if vis, _ = f.st.VisibleLists(ctx, policy.Subject{UserID: "u3", IsAdmin: true}); len(vis) != 2 || vis[0].ID != a.ID || vis[1].ID != b.ID {
		t.Fatalf("visible admin: %+v", vis)
	}

	// Access list order and validation.
	acc, err := f.st.Access(ctx, a.ID)
	if err != nil || len(acc) != 4 || acc[0].UserID != "u1" || acc[1].RoleID != "r1" {
		t.Fatalf("access: %+v %v", acc, err)
	}
	for _, bad := range [][]AccessEntry{
		{{Level: LevelView}},
		{{UserID: "u1", RoleID: "r1", Level: LevelView}},
		{{UserID: "u1", Level: "admin"}},
		{{UserID: "u1", Level: LevelNone}},
		{{UserID: "u1", Level: LevelView}, {UserID: "u1", Level: LevelEdit}},
		{{UserID: "ghost", Level: LevelView}},
		{{RoleID: "ghost", Level: LevelView}},
	} {
		if err := f.st.SetAccess(ctx, a.ID, bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	if acc, _ = f.st.Access(ctx, a.ID); len(acc) != 4 {
		t.Fatalf("failed SetAccess changed the list: %+v", acc)
	}
	if err := f.st.SetAccess(ctx, "nope", nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("set missing: %v", err)
	}
	if !LevelEdit.AtLeast(LevelComplete) || LevelView.AtLeast(LevelComplete) || !LevelNone.AtLeast(LevelNone) || LevelNone.AtLeast(LevelView) {
		t.Fatal("AtLeast")
	}
}

// The schema holds one entry per user or role and list, also against
// writers that bypass SetAccess (NULLs never collide in a plain UNIQUE).
func TestAccessUniqueInSchema(t *testing.T) {
	f := newFixture(t)
	f.user("u1")
	f.role("r1")
	l := f.list("Küche")
	ins := `INSERT INTO task_list_access(list_id, user_id, role_id, level) VALUES (?,?,?,?)`
	f.exec(ins, l.ID, "u1", nil, "view")
	f.exec(ins, l.ID, nil, "r1", "view")
	if _, err := f.db.ExecContext(context.Background(), ins, l.ID, "u1", nil, "edit"); err == nil {
		t.Fatal("second user entry accepted")
	}
	if _, err := f.db.ExecContext(context.Background(), ins, l.ID, nil, "r1", "edit"); err == nil {
		t.Fatal("second role entry accepted")
	}
	// The same user on another list is fine.
	f.exec(ins, f.list("Bad").ID, "u1", nil, "view")
}

func TestUntilNextDay(t *testing.T) {
	f := newFixture(t) // 2026-11-23 10:00 UTC
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip(err)
	}
	f.st.SetLocation(func() *time.Location { return berlin })
	// 11:00 in Berlin: 13 hours to midnight.
	if got := f.st.UntilNextDay(); got != 13*time.Hour {
		t.Fatalf("until next day %v", got)
	}
	if got := f.st.NextDay(); !got.Equal(f.now.Add(13 * time.Hour)) {
		t.Fatalf("next day %v", got)
	}
}
