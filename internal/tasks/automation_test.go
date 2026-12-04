package tasks

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"smarthome/internal/automations"
	"smarthome/internal/events"
	"smarthome/internal/identity"
	"smarthome/internal/policy"
)

// TestMain keeps the log lines of skipped triggers and failed reminders
// out of the test output.
func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	os.Exit(m.Run())
}

// fakeUsers is a policy.UserLookup; unknown ids are identity.ErrNotFound.
type fakeUsers map[string]policy.Subject

func (u fakeUsers) GetSubject(_ context.Context, id string) (policy.Subject, error) {
	s, ok := u[id]
	if !ok {
		return policy.Subject{}, identity.ErrNotFound
	}
	return s, nil
}

// fired is one trigger occurrence a watch received.
type fired struct {
	rule string
	info automations.TriggerInfo
}

type autoFixture struct {
	*fixture
	clock *testClock
	auto  *Automations
	bus   *events.Bus
	fires chan fired
}

// newAutoFixture: users u1 (no admin), u2 and admin; persons p1, p2; the
// clock at 2026-11-23 07:00 UTC with the default due time 09:00.
func newAutoFixture(t *testing.T) *autoFixture {
	f := &autoFixture{fixture: newFixture(t), bus: events.New(), fires: make(chan fired, 64)}
	f.clock = &testClock{now: time.Date(2026, 11, 23, 7, 0, 0, 0, time.UTC)}
	f.st.now = f.clock.Now
	f.st.SetBus(f.bus)
	for _, id := range []string{"u1", "u2", "admin"} {
		f.user(id)
	}
	f.person("p1")
	f.person("p2")
	users := fakeUsers{"u1": {UserID: "u1"}, "u2": {UserID: "u2"}, "admin": {UserID: "admin", IsAdmin: true}}
	f.auto = NewAutomations(f.st, users, f.bus, f.clock, func(context.Context) string { return "09:00" })
	return f
}

func (f *autoFixture) access(l List, entries ...AccessEntry) {
	f.t.Helper()
	if err := f.st.SetAccess(context.Background(), l.ID, entries); err != nil {
		f.t.Fatal(err)
	}
}

// arm arms a trigger of rule id owned by owner; its occurrences go to f.fires.
func (f *autoFixture) arm(id, owner string, n automations.Node) func() {
	f.t.Helper()
	stop, ok := f.auto.Arm(automations.Automation{ID: id, OwnerUserID: owner}, 0, n, func(info automations.TriggerInfo) {
		f.fires <- fired{id, info}
	})
	if !ok {
		f.t.Fatalf("%s not armed", n.Type)
	}
	return stop
}

// check runs one due check at the clock's time and returns the fires.
func (f *autoFixture) check() []fired {
	f.t.Helper()
	if _, err := f.auto.checkDue(context.Background()); err != nil {
		f.t.Fatal(err)
	}
	return f.drain()
}

func (f *autoFixture) drain() []fired {
	var out []fired
	for {
		select {
		case x := <-f.fires:
			out = append(out, x)
		default:
			return out
		}
	}
}

// rulesFor returns the rule ids of the fires of task taskID.
func rulesFor(fs []fired, taskID string) []string {
	var out []string
	for _, x := range fs {
		if x.info.Detail["task_id"] == taskID {
			out = append(out, x.rule)
		}
	}
	return out
}

func (f *autoFixture) wait(what string) fired {
	f.t.Helper()
	select {
	case x := <-f.fires:
		return x
	case <-time.After(5 * time.Second):
		f.t.Fatalf("timed out waiting for %s", what)
		return fired{}
	}
}

func TestTaskTriggersFire(t *testing.T) {
	ctx := context.Background()

	t.Run("due", func(t *testing.T) {
		f := newAutoFixture(t)
		bad, kitchen := f.list("Bad"), f.list("Küche")
		f.access(bad, AccessEntry{UserID: "u1", Level: LevelView})
		f.auto.since = f.clock.Now()
		a := f.task(Task{ListID: bad.ID, Title: "Waschbecken", DueDate: "2026-11-23", DueTime: "08:00", AssigneeID: "p1"})
		b := f.task(Task{ListID: bad.ID, Title: "Spiegel", DueDate: "2026-11-23"}) // default time 09:00
		f.task(Task{ListID: bad.ID, Title: "Fliesen", DueDate: "2026-11-23", DueTime: "10:00"})
		f.task(Task{ListID: bad.ID, Title: "gestern", DueDate: "2026-11-22"})                // passed before the start
		f.task(Task{ListID: bad.ID, Title: "früh", DueDate: "2026-11-23", DueTime: "06:00"}) // passed before the start
		f.task(Task{ListID: bad.ID, Title: "ohne Datum"})
		d := f.task(Task{ListID: kitchen.ID, Title: "Herd", DueDate: "2026-11-23", DueTime: "08:00"})

		f.arm("all", "u1", automations.Node{Type: "task_due"})
		f.arm("one", "u1", automations.Node{Type: "task_due", TaskID: a.ID})
		f.arm("p2", "u1", automations.Node{Type: "task_due", PersonID: "p2"})
		f.arm("blind", "u2", automations.Node{Type: "task_due"}) // no view anywhere
		f.arm("kitchen", "admin", automations.Node{Type: "task_due", ListID: kitchen.ID})
		f.arm("done", "u1", automations.Node{Type: "task_completed"})

		next, err := f.auto.checkDue(ctx)
		if err != nil || !next.Equal(time.Date(2026, 11, 23, 8, 0, 0, 0, time.UTC)) {
			t.Fatalf("next %v %v, want 08:00", next, err)
		}
		if fs := f.drain(); len(fs) != 0 {
			t.Fatalf("fired before any due instant: %+v", fs)
		}

		f.clock.Set(time.Date(2026, 11, 23, 8, 0, 0, 0, time.UTC))
		fs := f.check()
		if got := rulesFor(fs, a.ID); len(got) != 2 || !(got[0] == "all" && got[1] == "one" || got[0] == "one" && got[1] == "all") {
			t.Fatalf("fires for a: %v (all %+v)", got, fs)
		}
		if got := rulesFor(fs, d.ID); len(got) != 1 || got[0] != "kitchen" {
			t.Fatalf("fires for d (u1 cannot view the kitchen): %v", got)
		}
		if len(fs) != 3 {
			t.Fatalf("fires %+v", fs)
		}
		for _, x := range fs {
			if x.rule != "all" {
				continue
			}
			want := map[string]any{"list_id": bad.ID, "task_id": a.ID, "title": "Waschbecken", "due_date": "2026-11-23",
				"person_id": "p1", "done_by": ""}
			if x.info.Type != "task_due" || len(x.info.Detail) != len(want) {
				t.Fatalf("info %+v", x.info)
			}
			for k, v := range want {
				if x.info.Detail[k] != v {
					t.Fatalf("detail %s = %v, want %v", k, x.info.Detail[k], v)
				}
			}
		}
		// Once per occurrence.
		if fs := f.check(); len(fs) != 0 {
			t.Fatalf("fired again: %+v", fs)
		}

		f.clock.Set(time.Date(2026, 11, 23, 9, 30, 0, 0, time.UTC))
		if got := rulesFor(f.check(), b.ID); len(got) != 1 || got[0] != "all" {
			t.Fatalf("fires for b at the default time: %v", got)
		}

		// A task created after its due instant does not fire for it (a
		// rule creating tasks on task_due would feed itself).
		f.task(Task{ListID: bad.ID, Title: "spät", DueDate: "2026-11-23", DueTime: "09:00"})
		if fs := f.check(); len(fs) != 0 {
			t.Fatalf("task created after its due instant fired: %+v", fs)
		}

		// The owner lost view: skipped.
		f.access(bad)
		f.clock.Set(time.Date(2026, 11, 23, 10, 0, 0, 0, time.UTC))
		if fs := f.check(); len(fs) != 0 {
			t.Fatalf("fired without view: %+v", fs)
		}
		f.access(bad, AccessEntry{UserID: "u1", Level: LevelView})
		if fs := f.check(); len(fs) != 0 {
			t.Fatalf("the 10:00 occurrence fired after view came back: %+v", fs)
		}

		// After a restart, nothing that passed while down fires.
		f.auto = NewAutomations(f.st, fakeUsers{"u1": {UserID: "u1"}}, f.bus, f.clock, func(context.Context) string { return "09:00" })
		f.clock.Set(time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC))
		f.auto.since = f.clock.Now()
		f.arm("all", "u1", automations.Node{Type: "task_due"})
		if fs := f.check(); len(fs) != 0 {
			t.Fatalf("fired after a restart: %+v", fs)
		}
		// Every occurrence of a recurring task fires once.
		e := f.task(Task{ListID: bad.ID, Title: "Lüften", DueDate: "2026-11-23", DueTime: "13:00",
			Rule: &Rule{Freq: FreqDaily, Interval: 1, Mode: ModeFixed}})
		f.clock.Set(time.Date(2026, 11, 23, 13, 0, 0, 0, time.UTC))
		if got := rulesFor(f.check(), e.ID); len(got) != 1 {
			t.Fatalf("fires for e: %v", got)
		}
		if _, err := f.st.Complete(ctx, policy.Subject{UserID: "admin", IsAdmin: true}, e.ID, "2026-11-23"); err != nil {
			t.Fatal(err)
		}
		f.clock.Set(time.Date(2026, 11, 24, 13, 0, 0, 0, time.UTC))
		fs = f.check()
		if got := rulesFor(fs, e.ID); len(got) != 1 || fs[0].info.Detail["due_date"] != "2026-11-24" {
			t.Fatalf("fires for e's next occurrence: %+v", fs)
		}
	})

	t.Run("completed", func(t *testing.T) {
		f := newAutoFixture(t)
		bad, kitchen := f.list("Bad"), f.list("Küche")
		f.access(bad, AccessEntry{UserID: "u1", Level: LevelComplete})
		a := f.task(Task{ListID: bad.ID, Title: "Waschbecken", DueDate: "2026-11-23", AssigneeID: "p1"})
		b := f.task(Task{ListID: bad.ID, Title: "Spiegel", AssigneeID: "p2"})
		k := f.task(Task{ListID: kitchen.ID, Title: "Herd", AssigneeID: "p1"})
		timed := f.task(Task{ListID: bad.ID, Title: "Fenster", DueDate: "2026-11-23", DueTime: "08:00"})
		f.arm("p1", "u1", automations.Node{Type: "task_completed", PersonID: "p1"})
		f.arm("list", "u1", automations.Node{Type: "task_completed", ListID: bad.ID})
		f.arm("due", "u1", automations.Node{Type: "task_due"})

		runCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { f.auto.Run(runCtx); close(done) }()
		t.Cleanup(func() { cancel(); <-done })

		// task_due fires at the due instant through Run's timer.
		deadline := time.Now().Add(5 * time.Second)
		for {
			f.clock.mu.Lock()
			n := len(f.clock.timers)
			f.clock.mu.Unlock()
			if n > 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("Run armed no timer")
			}
			time.Sleep(time.Millisecond)
		}
		f.clock.Advance(time.Hour)
		if x := f.wait("task_due"); x.rule != "due" || x.info.Detail["task_id"] != timed.ID {
			t.Fatalf("fire %+v", x)
		}

		// The kitchen task is invisible to u1: nothing fires for it. Events
		// are handled in order, so the next fire is of the bathroom task.
		if _, err := f.st.Complete(ctx, policy.Subject{UserID: "admin", IsAdmin: true}, k.ID, ""); err != nil {
			t.Fatal(err)
		}
		if _, err := f.st.Complete(ctx, policy.Subject{UserID: "u1"}, a.ID, "2026-11-23"); err != nil {
			t.Fatal(err)
		}
		got := map[string]fired{}
		for range 2 {
			x := f.wait("task_completed")
			got[x.rule] = x
		}
		want := map[string]any{"list_id": bad.ID, "task_id": a.ID, "title": "Waschbecken", "due_date": "2026-11-23",
			"person_id": "p1", "done_by": "u1"}
		for _, r := range []string{"p1", "list"} {
			x, ok := got[r]
			if !ok || x.info.Type != "task_completed" {
				t.Fatalf("rule %s: %+v", r, got)
			}
			for key, v := range want {
				if x.info.Detail[key] != v {
					t.Fatalf("rule %s detail %s = %v, want %v", r, key, x.info.Detail[key], v)
				}
			}
		}
		// The person filter: p2's task fires the list rule only.
		if _, err := f.st.Complete(ctx, policy.Subject{UserID: "u1"}, b.ID, ""); err != nil {
			t.Fatal(err)
		}
		if x := f.wait("task_completed of b"); x.rule != "list" || x.info.Detail["task_id"] != b.ID {
			t.Fatalf("fire %+v", x)
		}
		select {
		case x := <-f.fires:
			t.Fatalf("unexpected fire %+v", x)
		case <-time.After(50 * time.Millisecond):
		}
	})

	t.Run("arm", func(t *testing.T) {
		f := newAutoFixture(t)
		if _, ok := f.auto.Arm(automations.Automation{ID: "r"}, 0, automations.Node{Type: "time", At: "08:00"}, func(automations.TriggerInfo) {}); ok {
			t.Fatal("armed a time trigger")
		}
		bad := f.list("Bad")
		f.access(bad, AccessEntry{UserID: "u1", Level: LevelView})
		f.auto.since = f.clock.Now()
		f.task(Task{ListID: bad.ID, Title: "x", DueDate: "2026-11-23", DueTime: "08:00"})
		stop := f.arm("r", "u1", automations.Node{Type: "task_due"})
		stop()
		f.clock.Set(time.Date(2026, 11, 23, 8, 0, 0, 0, time.UTC))
		if fs := f.check(); len(fs) != 0 {
			t.Fatalf("stopped watch fired: %+v", fs)
		}
	})
}

func TestTaskCreateActionNeedsEdit(t *testing.T) {
	ctx := context.Background()
	f := newAutoFixture(t)
	l := f.list("Küche")
	f.role("r1")
	f.access(l, AccessEntry{UserID: "u1", Level: LevelComplete}, AccessEntry{RoleID: "r1", Level: LevelEdit})
	changed, cancel := f.bus.Subscribe(4, events.KindTasksChanged)
	defer cancel()
	in := func(n int) *int { return &n }
	nt := automations.NewTask{ListID: l.ID, Title: "Müll", Notes: "blaue Tonne", AssigneeID: "p1", DueInDays: in(3)}

	// complete is not enough, neither is nothing (u2) or a disabled editor.
	for _, sub := range []policy.Subject{{UserID: "u1"}, {UserID: "u2"}, {UserID: "u2", RoleIDs: []string{"r1"}, Disabled: true}} {
		if _, err := f.auto.CreateTask(ctx, policy.Actor{UserID: sub.UserID, Subject: sub}, nt, false); !errors.Is(err, automations.ErrTaskNoRight) {
			t.Fatalf("%+v: %v, want ErrTaskNoRight", sub, err)
		}
		if _, err := f.auto.CreateTask(ctx, policy.Actor{UserID: sub.UserID, Subject: sub}, nt, true); !errors.Is(err, automations.ErrTaskNoRight) {
			t.Fatalf("dry %+v: %v, want ErrTaskNoRight", sub, err)
		}
	}
	editor := policy.Actor{UserID: "u2", Subject: policy.Subject{UserID: "u2", RoleIDs: []string{"r1"}}}
	if id, err := f.auto.CreateTask(ctx, editor, nt, true); err != nil || id != "" {
		t.Fatalf("dry run: %q %v", id, err)
	}
	if n := f.count("tasks"); n != 0 {
		t.Fatalf("%d tasks after refusals and a dry run", n)
	}
	id, err := f.auto.CreateTask(ctx, editor, nt, false)
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.st.GetTask(ctx, id)
	if err != nil || got.ListID != l.ID || got.Title != "Müll" || got.Notes != "blaue Tonne" || got.AssigneeID != "p1" ||
		got.DueDate != "2026-11-26" || got.CreatedBy != "u2" || got.Rule != nil {
		t.Fatalf("created %+v %v", got, err)
	}
	select {
	case ev := <-changed:
		if ce, ok := ev.Payload.(ChangedEvent); !ok || len(ce.ListIDs) != 1 || ce.ListIDs[0] != l.ID {
			t.Fatalf("event %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("no tasks_changed")
	}
	// Today (0 days) and undated.
	nt.DueInDays = in(0)
	if id, err = f.auto.CreateTask(ctx, editor, nt, false); err != nil {
		t.Fatal(err)
	}
	if got, _ = f.st.GetTask(ctx, id); got.DueDate != "2026-11-23" {
		t.Fatalf("due today: %+v", got)
	}
	nt.DueInDays = nil
	if id, err = f.auto.CreateTask(ctx, editor, nt, false); err != nil {
		t.Fatal(err)
	}
	if got, _ = f.st.GetTask(ctx, id); got.DueDate != "" {
		t.Fatalf("undated: %+v", got)
	}
	// A missing list; an invalid task (the store's check).
	if _, err := f.auto.CreateTask(ctx, editor, automations.NewTask{ListID: "nope", Title: "x"}, false); !errors.Is(err, automations.ErrTaskListMissing) {
		t.Fatalf("missing list: %v", err)
	}
	if _, err := f.auto.CreateTask(ctx, editor, automations.NewTask{ListID: l.ID, Title: "x", AssigneeID: "nope"}, false); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown assignee: %v", err)
	}
}

func TestTaskListAllows(t *testing.T) {
	ctx := context.Background()
	f := newAutoFixture(t)
	l := f.list("Bad")
	f.access(l, AccessEntry{UserID: "u1", Level: LevelView})
	task := f.task(Task{ListID: l.ID, Title: "x"})
	for _, c := range []struct {
		user, list, level string
		exists, allowed   bool
	}{
		{"u1", l.ID, automations.TaskLevelView, true, true},
		{"u1", l.ID, automations.TaskLevelEdit, true, false},
		{"u2", l.ID, automations.TaskLevelView, true, false},
		{"admin", l.ID, automations.TaskLevelEdit, true, true},
		{"ghost", l.ID, automations.TaskLevelView, true, false},
		{"u1", "nope", automations.TaskLevelView, false, false},
	} {
		exists, allowed, err := f.auto.TaskListAllows(ctx, c.user, c.list, c.level)
		if err != nil || exists != c.exists || allowed != c.allowed {
			t.Errorf("%+v: %v %v %v", c, exists, allowed, err)
		}
	}
	if listID, ok, err := f.auto.TaskListOf(ctx, task.ID); err != nil || !ok || listID != l.ID {
		t.Fatalf("task list: %q %v %v", listID, ok, err)
	}
	if _, ok, err := f.auto.TaskListOf(ctx, "nope"); err != nil || ok {
		t.Fatalf("missing task: %v %v", ok, err)
	}
}

// An automation saved while tasks still named helper persons carries a
// person id in person_id: the filter maps it to the person's user.
func TestTaskTriggerAcceptsLegacyPersonID(t *testing.T) {
	ctx := context.Background()
	f := newAutoFixture(t)
	l := f.list("Bad")
	f.access(l, AccessEntry{UserID: "u1", Level: LevelView})
	f.exec(`INSERT INTO helper_persons(id, name, user_id, created_at) VALUES ('hp1','Eins','p1','x')`)
	f.arm("legacy", "u1", automations.Node{Type: "task_completed", PersonID: "hp1"})
	f.arm("current", "u1", automations.Node{Type: "task_completed", PersonID: "p1"})

	f.auto.dispatch(ctx, triggerTaskCompleted, CompletedEvent{ListID: l.ID, TaskID: "t", PersonID: "p2"})
	if fs := f.drain(); len(fs) != 0 {
		t.Fatalf("fired for another user: %+v", fs)
	}
	f.auto.dispatch(ctx, triggerTaskCompleted, CompletedEvent{ListID: l.ID, TaskID: "t", PersonID: "p1"})
	got := map[string]bool{}
	for _, x := range f.drain() {
		got[x.rule] = true
	}
	if len(got) != 2 || !got["legacy"] || !got["current"] {
		t.Fatalf("fired %v, want both rules", got)
	}
}
