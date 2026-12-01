package tasks

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"smarthome/internal/events"
	"smarthome/internal/policy"
	"smarthome/internal/provider"
	"smarthome/internal/provider/providertest"
)

var adminSub = policy.Subject{UserID: "admin", IsAdmin: true}

func (f *pluginFixture) completionRows(task Task) int {
	f.t.Helper()
	var n int
	if err := f.db.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM task_completions WHERE task_id = ?`, task.ID).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

// A due date that moves in the answer to our own edit is no completion.
func TestEditAndReopenNeverCountAsCompletion(t *testing.T) {
	f := newPluginFixture(t)
	ctx := context.Background()
	l := f.adopt("l1")
	f.fake.Do("ts", func(p *providertest.Plugin) { p.Items["l1"][0].Recurring = true })
	_ = f.st.SyncList(ctx, l.ID)
	task := f.tasks(l)[0]
	f.completions()

	edited := task
	edited.DueDate = "2026-12-24" // later than before
	got, err := f.st.UpdateTask(ctx, edited)
	if err != nil || got.DueDate != "2026-12-24" {
		t.Fatalf("edit: %+v %v", got, err)
	}
	if n := f.completionRows(task); n != 0 {
		t.Fatalf("an edit wrote %d completions", n)
	}
	if c := f.completions(); len(c) != 0 {
		t.Fatalf("an edit announced %+v", c)
	}
	// A reopen whose answer carries a later due date: still none.
	f.fake.Do("ts", func(p *providertest.Plugin) { p.Items["l1"][0].DueDate = "2027-01-01" })
	if _, err := f.st.Reopen(ctx, adminSub, task.ID); err == nil {
		t.Fatal("a recurring task has no reopen") // invalid("recurrence")
	}
	if n := f.completionRows(task); n != 0 {
		t.Fatalf("%d completions", n)
	}
}

// A plugin that reports its completions: moving the due date is never one,
// each reported completion fires once, also after a restart.
func TestReportedCompletionsFireOnce(t *testing.T) {
	f := newPluginFixture(t)
	ctx := context.Background()
	f.fake.Do("ts", func(p *providertest.Plugin) {
		p.Report = true
		p.Items["l1"][0].Recurring = true
		p.History["i1"] = []provider.TaskCompletion{{Planned: "2026-11-18", DoneAt: time.Date(2026, 11, 18, 9, 0, 0, 0, time.UTC)}}
	})
	l := f.adopt("l1")
	task := f.tasks(l)[0]
	if c := f.completions(); len(c) != 0 {
		t.Fatalf("history from before the mirror is no news: %+v", c)
	}
	if n := f.completionRows(task); n != 1 {
		t.Fatalf("the earlier completion is kept as history: %d rows", n)
	}

	// The due date moves, the report has no new completion: nothing.
	f.clock.Set(f.clock.Now().Add(time.Hour))
	f.fake.Do("ts", func(p *providertest.Plugin) { p.Items["l1"][0].DueDate = "2026-12-20" })
	_ = f.st.SyncList(ctx, l.ID)
	if got := f.tasks(l)[0]; got.DueDate != "2026-12-20" {
		t.Fatalf("due date %q", got.DueDate)
	}
	if c := f.completions(); len(c) != 0 {
		t.Fatalf("a moved due date is no completion: %+v", c)
	}

	// A new completion in the source: once, however often it is reported.
	at := f.clock.Now().Add(-time.Minute)
	f.fake.Do("ts", func(p *providertest.Plugin) {
		p.History["i1"] = append(p.History["i1"], provider.TaskCompletion{Planned: "2026-11-25", DoneAt: at})
	})
	for range 3 {
		_ = f.st.SyncList(ctx, l.ID)
	}
	c := f.completions()
	if len(c) != 1 || c[0].TaskID != task.ID || c[0].DueDate != "2026-11-25" {
		t.Fatalf("announced %+v", c)
	}
	// After a restart (a new store on the same database) nothing fires again.
	st2 := NewStore(f.db, f.clock.Now)
	st2.SetBus(f.bus)
	st2.UseProvider(f.fake)
	_ = st2.SyncList(ctx, l.ID)
	if c := f.completions(); len(c) != 0 {
		t.Fatalf("announced again after a restart: %+v", c)
	}
	if n := f.completionRows(task); n != 2 {
		t.Fatalf("%d completion rows, want 2", n)
	}
	// An empty (not nil) list means none and never guesses, even when the item is done.
	f.fake.Do("ts", func(p *providertest.Plugin) { p.Items["l1"][0].Done = true; p.History["i1"] = nil })
	_ = f.st.SyncList(ctx, l.ID)
	if c := f.completions(); len(c) != 0 {
		t.Fatalf("guessed despite a report: %+v", c)
	}
}

// Our own completion through a reporting plugin is announced once; when the
// source reports it later it is adopted, not counted again.
func TestOwnCompletionWithReportingPlugin(t *testing.T) {
	f := newPluginFixture(t)
	ctx := context.Background()
	f.fake.Do("ts", func(p *providertest.Plugin) { p.Report = true; p.Items["l1"][0].Recurring = true })
	l := f.adopt("l1")
	task := f.tasks(l)[0]
	f.clock.Set(f.clock.Now().Add(time.Hour))
	if _, err := f.st.Complete(ctx, adminSub, task.ID, task.DueDate); err != nil {
		t.Fatal(err)
	}
	c := f.completions()
	if len(c) != 1 || c[0].DoneBy != "admin" {
		t.Fatalf("own completion %+v", c)
	}
	for range 2 {
		_ = f.st.SyncList(ctx, l.ID)
	}
	if c := f.completions(); len(c) != 0 {
		t.Fatalf("announced again by the reconciliation: %+v", c)
	}
	if n := f.completionRows(task); n != 1 {
		t.Fatalf("%d rows", n)
	}
	// A plugin that lists it only later (its time unknown so far): adopted.
	f.exec(`UPDATE task_completions SET source_done_at = NULL`)
	f.fake.Do("ts", func(p *providertest.Plugin) {
		p.History["i1"] = []provider.TaskCompletion{{Planned: task.DueDate, DoneAt: f.clock.Now().Add(3 * time.Second)}}
	})
	_ = f.st.SyncList(ctx, l.ID)
	if c := f.completions(); len(c) != 0 || f.completionRows(task) != 1 {
		t.Fatalf("not adopted: %+v, %d rows", c, f.completionRows(task))
	}
}

// null is no answer; an empty list is, but the mirror is only emptied step by step.
func TestEmptyOrNullReplyDoesNotWipeTheMirror(t *testing.T) {
	f := newPluginFixture(t)
	ctx := context.Background()
	f.fake.Do("ts", func(p *providertest.Plugin) {
		p.Items["l1"] = nil
		for i := 1; i <= 4; i++ {
			p.Items["l1"] = append(p.Items["l1"], provider.TaskItem{ID: fmt.Sprintf("i%d", i), Title: fmt.Sprintf("Aufgabe %d", i)})
		}
	})
	l := f.adopt("l1")
	if n := len(f.tasks(l)); n != 4 {
		t.Fatalf("%d tasks", n)
	}

	f.fake.Do("ts", func(p *providertest.Plugin) { p.Null["items"] = true })
	err := f.st.SyncList(ctx, l.ID)
	if !errors.Is(err, ErrSource) || !errors.Is(err, provider.ErrInvalidReply) {
		t.Fatalf("null: %v", err)
	}
	if got, _ := f.st.GetList(ctx, l.ID); got.SyncError != SyncFailed || len(f.tasks(l)) != 4 {
		t.Fatalf("null wiped or went unnoticed: %q, %d tasks", got.SyncError, len(f.tasks(l)))
	}

	// An empty list: nothing is deleted at the first report, and when it
	// would be more than half of the list, not at the second either.
	f.fake.Do("ts", func(p *providertest.Plugin) { p.Null["items"] = false; p.Items["l1"] = []provider.TaskItem{} })
	for i := range 3 {
		if err := f.st.SyncList(ctx, l.ID); err != nil {
			t.Fatal(err)
		}
		if n := len(f.tasks(l)); n != 4 {
			t.Fatalf("report %d of an empty list deleted tasks: %d left", i+1, n)
		}
	}
	// It reappears: the marks are gone, a single missing item needs two reports.
	f.fake.Do("ts", func(p *providertest.Plugin) {
		for i := 1; i <= 4; i++ {
			p.Items["l1"] = append(p.Items["l1"], provider.TaskItem{ID: fmt.Sprintf("i%d", i), Title: fmt.Sprintf("Aufgabe %d", i)})
		}
	})
	_ = f.st.SyncList(ctx, l.ID)
	f.fake.Do("ts", func(p *providertest.Plugin) { p.Items["l1"] = p.Items["l1"][:3] })
	_ = f.st.SyncList(ctx, l.ID)
	if n := len(f.tasks(l)); n != 4 {
		t.Fatalf("deleted after one report: %d", n)
	}
	_ = f.st.SyncList(ctx, l.ID)
	if n := len(f.tasks(l)); n != 3 {
		t.Fatalf("not deleted after two reports: %d", n)
	}
	// Up to three items: the two reports are enough, even if it is the whole list.
	f.fake.Do("ts", func(p *providertest.Plugin) { p.Items["l1"] = []provider.TaskItem{} })
	_ = f.st.SyncList(ctx, l.ID)
	if n := len(f.tasks(l)); n != 3 {
		t.Fatalf("deleted after one report: %d", n)
	}
	_ = f.st.SyncList(ctx, l.ID)
	if n := len(f.tasks(l)); n != 0 {
		t.Fatalf("a small list is not emptied after two reports: %d", n)
	}
}

// The last item of a one-item list goes after two reports; 4 of 6 missing is
// held back until it has lasted for an hour.
func TestDeletionBrakeForSmallAndLargeRemovals(t *testing.T) {
	f := newPluginFixture(t)
	ctx := context.Background()
	l := f.adopt("l1") // one item: i1
	f.fake.Do("ts", func(p *providertest.Plugin) { p.Items["l1"] = []provider.TaskItem{} })
	_ = f.st.SyncList(ctx, l.ID)
	if n := len(f.tasks(l)); n != 1 {
		t.Fatalf("deleted after one report: %d", n)
	}
	_ = f.st.SyncList(ctx, l.ID)
	if n := len(f.tasks(l)); n != 0 {
		t.Fatalf("the last item of a one-item list stays: %d", n)
	}

	f.fake.Do("ts", func(p *providertest.Plugin) {
		p.Items["l1"] = nil
		for i := 1; i <= 6; i++ {
			p.Items["l1"] = append(p.Items["l1"], provider.TaskItem{ID: fmt.Sprintf("i%d", i), Title: fmt.Sprintf("A%d", i)})
		}
	})
	_ = f.st.SyncList(ctx, l.ID)
	f.fake.Do("ts", func(p *providertest.Plugin) { p.Items["l1"] = p.Items["l1"][4:] }) // 4 of 6 missing
	_ = f.st.SyncList(ctx, l.ID)
	_ = f.st.SyncList(ctx, l.ID)
	_ = f.st.SyncList(ctx, l.ID)
	if n := len(f.tasks(l)); n != 6 {
		t.Fatalf("4 of 6 not held back: %d left", n)
	}
	f.clock.Set(f.clock.Now().Add(2 * time.Hour))
	_ = f.st.SyncList(ctx, l.ID)
	if n := len(f.tasks(l)); n != 2 {
		t.Fatalf("a lasting removal is not applied: %d left", n)
	}
}

func TestNullListsReplyIsInvalid(t *testing.T) {
	f := newPluginFixture(t)
	f.fake.Do("ts", func(p *providertest.Plugin) { p.Null["lists"] = true })
	if _, err := f.st.PluginLists(context.Background(), "ts"); !errors.Is(err, provider.ErrInvalidReply) {
		t.Fatalf("null lists: %v", err)
	}
}

// Undo of a one-off task works whatever the plugin's clock says.
func TestUndoOneOffWithSkewedPluginClock(t *testing.T) {
	for name, skew := range map[string]time.Duration{"plugin clock ahead": 3 * time.Hour, "plugin clock behind": -3 * time.Hour} {
		t.Run(name, func(t *testing.T) {
			f := newPluginFixture(t)
			ctx := context.Background()
			f.fake.Now = func() time.Time { return f.clock.Now().Add(skew) }
			l := f.adopt("l1")
			task := f.tasks(l)[0]
			f.clock.Set(f.clock.Now().Add(10 * time.Minute))
			done, err := f.st.Complete(ctx, adminSub, task.ID, task.DueDate)
			if err != nil || done.DoneAt == nil {
				t.Fatalf("complete: %+v %v", done, err)
			}
			if !done.DoneAt.Equal(f.clock.Now()) {
				t.Fatalf("done_at %v is the plugin's clock, want %v", done.DoneAt, f.clock.Now())
			}
			f.clock.Set(f.clock.Now().Add(2 * time.Minute))
			back, err := f.st.Undo(ctx, adminSub, task.ID)
			if err != nil || back.DoneAt != nil {
				t.Fatalf("undo: %+v %v", back, err)
			}
			if n := f.completionRows(task); n != 0 {
				t.Fatalf("%d completion rows after undo", n)
			}
		})
	}
}

// A completion time far in the future or before the task existed is clamped.
func TestPluginDoneAtIsClamped(t *testing.T) {
	f := newPluginFixture(t)
	ctx := context.Background()
	l := f.adopt("l1")
	future := f.clock.Now().Add(48 * time.Hour)
	f.fake.Do("ts", func(p *providertest.Plugin) { p.Items["l1"][0].Done, p.Items["l1"][0].DoneAt = true, &future })
	_ = f.st.SyncList(ctx, l.ID)
	got := f.tasks(l)[0]
	if got.DoneAt == nil || got.DoneAt.After(f.clock.Now().Add(6*time.Minute)) {
		t.Fatalf("done_at %v not clamped to now+5min", got.DoneAt)
	}
	if t0 := clampDone(time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC), f.clock.Now(), f.clock.Now()); !t0.Equal(f.clock.Now()) {
		t.Fatalf("before creation: %v", t0)
	}
}

func TestLimitsOfAPluginReport(t *testing.T) {
	f := newPluginFixture(t)
	ctx := context.Background()
	l := f.adopt("l1")
	f.fake.Do("ts", func(p *providertest.Plugin) {
		p.Items["l1"] = nil
		for i := 0; i < maxPluginItems+10; i++ {
			p.Items["l1"] = append(p.Items["l1"], provider.TaskItem{ID: fmt.Sprintf("x%05d", i), Title: "t"})
		}
	})
	if err := f.st.SyncList(ctx, l.ID); err != nil {
		t.Fatal(err)
	}
	// The old item i1 is not in the cut report but stays (a cut says nothing about it).
	if n := f.count("tasks"); n != maxPluginItems+1 {
		t.Fatalf("%d tasks mirrored, want %d", n, maxPluginItems+1)
	}
	// A cut report says nothing about the rest: nothing is marked or deleted.
	for range 3 {
		_ = f.st.SyncList(ctx, l.ID)
	}
	if n := f.count("tasks"); n != maxPluginItems+1 {
		t.Fatalf("%d tasks after repeated cut reports", n)
	}

	f.fake.Do("ts", func(p *providertest.Plugin) {
		p.Lists = nil
		for i := 0; i < maxPluginLists+20; i++ {
			p.Lists = append(p.Lists, provider.TaskList{ID: fmt.Sprintf("L%04d", i), Name: fmt.Sprintf("%0300d", i)})
		}
		p.Lists = append(p.Lists, provider.TaskList{ID: string(make([]byte, maxExternalIDLen+1)), Name: "zu lang"})
	})
	lists, err := f.st.PluginLists(ctx, "ts")
	if err != nil || len(lists) != maxPluginLists {
		t.Fatalf("%d lists, %v", len(lists), err)
	}
	if n := len([]rune(lists[0].Name)); n > MaxNameLen {
		t.Fatalf("name of %d characters", n)
	}
}

func TestLockListRespectsContextAndDeleteDropsIt(t *testing.T) {
	f := newPluginFixture(t)
	l := f.adopt("l1")
	unlock, err := f.st.lockList(context.Background(), l.ID)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := f.st.SyncList(ctx, l.ID); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 2*time.Second {
		t.Fatalf("waiting for the lock ignored the context: %v after %v", err, time.Since(start))
	}
	unlock()
	if _, err := f.st.lockList(context.Background(), l.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.st.DeleteList(context.Background(), l.ID); err != nil {
		t.Fatal(err)
	}
	f.st.locksMu.Lock()
	_, kept := f.st.locks[l.ID]
	f.st.locksMu.Unlock()
	if kept {
		t.Fatal("the lock of a deleted list is kept")
	}
}

// A flood of ProviderChanged and kicks costs a bounded number of requests.
func TestFloodOfChangesIsBounded(t *testing.T) {
	f := newPluginFixture(t)
	f.st.SetPluginSyncInterval(func(context.Context) time.Duration { return time.Hour })
	f.st.SetSyncDelay(80 * time.Millisecond)
	l := f.adopt("l1")
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() { f.st.RunPluginSync(ctx2(t, stop)); close(done) }()
	defer func() { close(stop); <-done }()
	waitFor(t, "initial reconciliation", func() bool { return f.fake.Count("tasks/items") >= 2 })
	time.Sleep(200 * time.Millisecond)
	before := f.fake.Count("tasks/items")

	for i := 0; i < 300; i++ {
		f.bus.Publish(events.Event{Kind: events.KindProviderChanged, Payload: provider.ChangedEvent{PluginID: "ts", Kind: provider.KindTasks, IDs: []string{"l1"}}})
		f.st.kickList(l.ID)
	}
	time.Sleep(600 * time.Millisecond)
	if n := f.fake.Count("tasks/items") - before; n < 1 || n > 4 {
		t.Fatalf("%d reconciliations for a flood of 600 messages, want 1 to 4", n)
	}
}
