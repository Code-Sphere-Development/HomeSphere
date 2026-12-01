package tasks

import (
	"context"
	"errors"
	"testing"
	"time"

	"smarthome/internal/automations"
	"smarthome/internal/events"
	"smarthome/internal/policy"
	"smarthome/internal/provider"
	"smarthome/internal/provider/providertest"
)

// pluginFixture: plugin "ts" provides tasks with the lists l1 (due dates)
// and l2 (checklist); l1 holds the open item i1, which is due on
// 2026-11-25.
type pluginFixture struct {
	*autoFixture
	fake  *providertest.Fake
	comps *events.Subscription
}

func newPluginFixture(t *testing.T) *pluginFixture {
	f := &pluginFixture{autoFixture: newAutoFixture(t), fake: providertest.New()}
	f.fake.Now = f.clock.Now
	f.fake.Add("ts", "TasksSphere", provider.KindTasks)
	f.fake.Do("ts", func(p *providertest.Plugin) {
		p.Lists = []provider.TaskList{{ID: "l1", Name: "Haushalt", HasDueDates: true}, {ID: "l2", Name: "Einkauf"}}
		p.Items["l1"] = []provider.TaskItem{{ID: "i1", Title: "Müll", DueDate: "2026-11-25"}}
		p.Items["l2"] = []provider.TaskItem{{ID: "c1", Title: "Milch"}}
	})
	f.fake.Add("other", "Anderes", provider.KindCalendar)
	f.st.UseProvider(f.fake)
	f.comps = f.bus.SubscribeWithStats(64, events.KindTaskCompleted)
	t.Cleanup(f.comps.Cancel)
	return f
}

// adopt adopts list ext of plugin ts.
func (f *pluginFixture) adopt(ext string) List {
	f.t.Helper()
	ls, err := f.st.AdoptPluginLists(context.Background(), "ts", []string{ext})
	if err != nil || len(ls) != 1 {
		f.t.Fatalf("adopt %s: %v, %v", ext, ls, err)
	}
	return ls[0]
}

func (f *pluginFixture) tasks(l List) []Task {
	f.t.Helper()
	ts, err := f.st.ListTasks(context.Background(), l.ID, true, f.st.Today())
	if err != nil {
		f.t.Fatal(err)
	}
	return ts
}

// completions returns the task_completed events published so far.
func (f *pluginFixture) completions() []CompletedEvent {
	var out []CompletedEvent
	for {
		select {
		case ev := <-f.comps.C:
			out = append(out, ev.Payload.(CompletedEvent))
		case <-time.After(50 * time.Millisecond):
			return out
		}
	}
}

func TestAdoptPluginLists(t *testing.T) {
	f := newPluginFixture(t)
	ctx := context.Background()
	got, err := f.st.PluginLists(ctx, "ts")
	if err != nil || len(got) != 2 || got[0].Name != "Einkauf" || got[1].Name != "Haushalt" || got[0].ListID != "" {
		t.Fatalf("plugin lists (by name): %+v, %v", got, err)
	}
	if _, err := f.st.PluginLists(ctx, "other"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("plugin without tasks: %v", err)
	}
	if _, err := f.st.PluginLists(ctx, "nope"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown plugin: %v", err)
	}
	if _, err := f.st.AdoptPluginLists(ctx, "ts", []string{"l1", "zz"}); !errors.Is(err, ErrInvalid) || f.count("task_lists") != 0 {
		t.Fatalf("unknown external list: %v, %d lists", err, f.count("task_lists"))
	}

	l := f.adopt("l1")
	if !l.IsPlugin() || l.PluginID != "ts" || l.ExternalID != "l1" || l.Name != "Haushalt" || !l.HasDueDates || l.SyncError != "" {
		t.Fatalf("adopted list %+v", l)
	}
	ts := f.tasks(l)
	if len(ts) != 1 || ts[0].Title != "Müll" || ts[0].DueDate != "2026-11-25" || ts[0].ExternalID != "i1" || ts[0].Rule != nil {
		t.Fatalf("mirror %+v", ts)
	}
	if acc, err := f.st.Access(ctx, l.ID); err != nil || len(acc) != 0 {
		t.Fatalf("a new list has no access entries: %v, %v", acc, err)
	}
	// Adopting again changes nothing; the checklist has no due dates.
	if again, err := f.st.AdoptPluginLists(ctx, "ts", []string{"l1"}); err != nil || len(again) != 0 || f.count("task_lists") != 1 {
		t.Fatalf("adopt twice: %v, %v", again, err)
	}
	chk := f.adopt("l2")
	if chk.HasDueDates {
		t.Fatalf("checklist %+v", chk)
	}
	if _, err := f.st.CreateTask(ctx, Task{ListID: chk.ID, Title: "Brot", DueDate: "2026-11-30"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("due date on a checklist: %v", err)
	}
	if got, _ := f.st.PluginLists(ctx, "ts"); got[0].ListID != chk.ID || got[1].ListID != l.ID {
		t.Fatalf("adopted marked: %+v", got)
	}
}

func TestPluginListRights(t *testing.T) {
	f := newPluginFixture(t)
	ctx := context.Background()
	l := f.adopt("l1")
	f.access(l, AccessEntry{UserID: "u1", Level: LevelComplete})
	u1, u2, admin := policy.Subject{UserID: "u1"}, policy.Subject{UserID: "u2"}, policy.Subject{UserID: "admin", IsAdmin: true}
	task := f.tasks(l)[0]

	if vis, _ := f.st.VisibleLists(ctx, u2); len(vis) != 0 {
		t.Fatalf("u2 sees %+v", vis)
	}
	if vis, _ := f.st.VisibleLists(ctx, u1); len(vis) != 1 || vis[0].Level != LevelComplete {
		t.Fatalf("u1 sees %+v", vis)
	}
	if vis, _ := f.st.VisibleLists(ctx, admin); len(vis) != 1 || vis[0].Level != LevelEdit {
		t.Fatalf("admin sees %+v", vis)
	}
	// Without view the task does not exist, with complete but without edit
	// it cannot be changed; the plugin is never asked in either case.
	before := len(f.fake.Calls())
	if _, err := f.st.Complete(ctx, u2, task.ID, task.DueDate); !errors.Is(err, ErrNotFound) {
		t.Fatalf("u2 completes: %v", err)
	}
	if _, err := f.st.Reopen(ctx, u2, task.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("u2 reopens: %v", err)
	}
	if _, err := f.st.History(ctx, u2, task.ID, 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("u2 reads history: %v", err)
	}
	if n := len(f.fake.Calls()); n != before {
		t.Fatalf("plugin asked %d times for denied calls", n-before)
	}
	if _, err := f.st.Week(ctx, u2, nil, f.st.Today()); err != nil {
		t.Fatal(err)
	} else if wk, _ := f.st.Week(ctx, u2, []string{l.ID}, f.st.Today()); len(wk.Rows) != 0 {
		t.Fatalf("week of u2: %+v", wk.Rows)
	}
	if _, err := f.st.Complete(ctx, u1, task.ID, task.DueDate); err != nil {
		t.Fatalf("u1 completes: %v", err)
	}
}

func TestSyncMirrorsTheSource(t *testing.T) {
	f := newPluginFixture(t)
	ctx := context.Background()
	l := f.adopt("l1")
	task := f.tasks(l)[0]
	if _, err := f.st.UpdateTask(ctx, func() Task { x := task; x.AssigneeID = "p1"; return x }()); err != nil {
		t.Fatal(err)
	}
	task = f.tasks(l)[0]
	if task.AssigneeID != "p1" {
		t.Fatalf("assignee is local: %+v", task)
	}

	// Nothing changed in the source: nothing changes here (updated_at too).
	f.clock.Set(f.clock.Now().Add(time.Minute))
	if err := f.st.SyncList(ctx, l.ID); err != nil {
		t.Fatal(err)
	}
	if again := f.tasks(l)[0]; !again.UpdatedAt.Equal(task.UpdatedAt) {
		t.Fatalf("a no-op reconciliation touched the row: %v -> %v", task.UpdatedAt, again.UpdatedAt)
	}

	ch, cancel := f.bus.Subscribe(8, events.KindTasksChanged)
	defer cancel()
	f.fake.Do("ts", func(p *providertest.Plugin) {
		p.Items["l1"][0].Title = "Müll raus"
		p.Items["l1"][0].DueTime = "07:30"
		p.Items["l1"] = append(p.Items["l1"], provider.TaskItem{ID: "i2", Title: "Bad", Notes: "putzen", Recurring: true, DueDate: "2026-11-24"})
	})
	if err := f.st.SyncList(ctx, l.ID); err != nil {
		t.Fatal(err)
	}
	ts := f.tasks(l)
	if len(ts) != 2 || ts[0].Title != "Bad" || !ts[0].ExternalRecurring || ts[0].Rule != nil || ts[1].Title != "Müll raus" ||
		ts[1].DueTime != "07:30" || ts[1].AssigneeID != "p1" {
		t.Fatalf("after the source changed: %+v", ts)
	}
	select {
	case ev := <-ch:
		if ce := ev.Payload.(ChangedEvent); len(ce.ListIDs) != 1 || ce.ListIDs[0] != l.ID {
			t.Fatalf("changed event %+v", ce)
		}
	default:
		t.Fatal("no tasks_changed after a change")
	}

	// Deleted in the source: gone here, no completion.
	f.fake.Do("ts", func(p *providertest.Plugin) { p.Items["l1"] = p.Items["l1"][:1] })
	if err := f.st.SyncList(ctx, l.ID); err != nil {
		t.Fatal(err)
	}
	if ts := f.tasks(l); len(ts) != 2 {
		t.Fatalf("missing once: not deleted yet: %+v", ts)
	}
	if err := f.st.SyncList(ctx, l.ID); err != nil { // missing twice in a row
		t.Fatal(err)
	}
	if ts := f.tasks(l); len(ts) != 1 || ts[0].ExternalID != "i1" {
		t.Fatalf("after delete in the source: %+v", ts)
	}
	if c := f.completions(); len(c) != 0 {
		t.Fatalf("deleting is no completion: %+v", c)
	}
}

func TestWritesGoToThePluginFirst(t *testing.T) {
	f := newPluginFixture(t)
	ctx := context.Background()
	l := f.adopt("l1")
	adm := policy.Subject{UserID: "admin", IsAdmin: true}
	src := func() []provider.TaskItem {
		var items []provider.TaskItem
		f.fake.Do("ts", func(p *providertest.Plugin) { items = append(items, p.Items["l1"]...) })
		return items
	}

	created, err := f.st.CreateTask(ctx, Task{ListID: l.ID, Title: "  Fenster ", Notes: "n", DueDate: "2026-11-26", CreatedBy: "admin"})
	if err != nil || created.Title != "Fenster" || created.ExternalID == "" || created.CreatedBy != "admin" {
		t.Fatalf("create: %+v, %v", created, err)
	}
	if items := src(); len(items) != 2 || items[1].ID != created.ExternalID || items[1].DueDate != "2026-11-26" {
		t.Fatalf("plugin after create: %+v", items)
	}
	if _, err := f.st.CreateTask(ctx, Task{ListID: l.ID, Title: "x", Rule: &Rule{}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("rule on a plugin list: %v", err)
	}

	edited := created
	edited.Title, edited.DueDate = "Fenster putzen", "2026-11-27"
	got, err := f.st.UpdateTask(ctx, edited)
	if err != nil || got.Title != "Fenster putzen" || got.DueDate != "2026-11-27" {
		t.Fatalf("update: %+v, %v", got, err)
	}
	if items := src(); items[1].Title != "Fenster putzen" || items[1].DueDate != "2026-11-27" {
		t.Fatalf("plugin after update: %+v", items)
	}
	// A stale edit is a conflict and does not reach the plugin.
	calls := len(f.fake.Calls())
	stale := edited
	stale.Title = "alt"
	if _, err := f.st.UpdateTaskIfUnchanged(ctx, stale, created.UpdatedAt.Add(-time.Hour)); !errors.Is(err, ErrConflict) || len(f.fake.Calls()) != calls {
		t.Fatalf("stale edit: %v, %d calls", err, len(f.fake.Calls())-calls)
	}

	done, err := f.st.Complete(ctx, adm, got.ID, got.DueDate)
	if err != nil || done.DoneAt == nil || done.DoneBy != "admin" {
		t.Fatalf("complete: %+v, %v", done, err)
	}
	if items := src(); !items[1].Done {
		t.Fatalf("plugin after complete: %+v", items)
	}
	if _, err := f.st.Complete(ctx, adm, got.ID, got.DueDate); !errors.Is(err, ErrAlreadyDone) {
		t.Fatalf("complete twice: %v", err)
	}
	re, err := f.st.Reopen(ctx, adm, got.ID)
	if err != nil || re.DoneAt != nil {
		t.Fatalf("reopen: %+v, %v", re, err)
	}
	if items := src(); items[1].Done {
		t.Fatalf("plugin after reopen: %+v", items)
	}
	if h, _ := f.st.History(ctx, adm, got.ID, 0); len(h) != 0 {
		t.Fatalf("history after reopen: %+v", h)
	}

	if err := f.st.DeleteTask(ctx, got.ID); err != nil {
		t.Fatal(err)
	}
	if items := src(); len(items) != 1 {
		t.Fatalf("plugin after delete: %+v", items)
	}
	if _, err := f.st.GetTask(ctx, got.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("mirror after delete: %v", err)
	}
}

func TestPluginFailureLeavesTheMirror(t *testing.T) {
	f := newPluginFixture(t)
	ctx := context.Background()
	l := f.adopt("l1")
	adm := policy.Subject{UserID: "admin", IsAdmin: true}
	task := f.tasks(l)[0]
	snapshot := f.tasks(l)

	for _, op := range []string{"create", "update", "delete", "complete", "uncomplete"} {
		f.fake.Do("ts", func(p *providertest.Plugin) { p.Fail[op] = "boom" })
	}
	check := func(what string, err error) {
		t.Helper()
		var pe *provider.Error
		if !errors.Is(err, ErrSource) || errors.Is(err, ErrSourceUnavailable) || !errors.As(err, &pe) || pe.Code != "boom" {
			t.Fatalf("%s: %v, want ErrSource with the plugin's code", what, err)
		}
	}
	_, err := f.st.CreateTask(ctx, Task{ListID: l.ID, Title: "neu"})
	check("create", err)
	edited := task
	edited.Title = "anders"
	_, err = f.st.UpdateTask(ctx, edited)
	check("update", err)
	check("delete", f.st.DeleteTask(ctx, task.ID))
	_, err = f.st.Complete(ctx, adm, task.ID, task.DueDate)
	check("complete", err)
	if got := f.tasks(l); len(got) != 1 || got[0].Title != snapshot[0].Title || got[0].DoneAt != nil || !got[0].UpdatedAt.Equal(snapshot[0].UpdatedAt) {
		t.Fatalf("mirror changed by failed writes: %+v", got)
	}
	if c := f.completions(); len(c) != 0 || f.count("task_completions") != 0 {
		t.Fatalf("failed completion announced or recorded: %+v", c)
	}

	// Not reachable: the same, but told apart, and no request is sent.
	f.fake.Do("ts", func(p *providertest.Plugin) { p.Down = true })
	calls := len(f.fake.Calls())
	if _, err := f.st.Complete(ctx, adm, task.ID, task.DueDate); !errors.Is(err, ErrSourceUnavailable) {
		t.Fatalf("complete while down: %v", err)
	}
	if _, err := f.st.CreateTask(ctx, Task{ListID: l.ID, Title: "neu"}); !errors.Is(err, ErrSourceUnavailable) {
		t.Fatalf("create while down: %v", err)
	}
	if len(f.fake.Calls()) != calls {
		t.Fatal("requests sent to an unreachable plugin")
	}
}

func TestPluginGoneKeepsListReadOnly(t *testing.T) {
	f := newPluginFixture(t)
	ctx := context.Background()
	l := f.adopt("l1")
	adm := policy.Subject{UserID: "admin", IsAdmin: true}
	task := f.tasks(l)[0]
	ch, cancel := f.bus.Subscribe(8, events.KindTasksChanged)
	defer cancel()

	f.fake.Remove("ts") // uninstalled
	if err := f.st.SyncList(ctx, l.ID); !errors.Is(err, ErrSourceUnavailable) {
		t.Fatalf("sync of a gone plugin: %v", err)
	}
	got, _ := f.st.GetList(ctx, l.ID)
	if got.SyncError != SyncUnavailable {
		t.Fatalf("sync error %q", got.SyncError)
	}
	select {
	case <-ch:
	default:
		t.Fatal("the change of the source state is not announced")
	}
	if ts := f.tasks(l); len(ts) != 1 || ts[0].Title != "Müll" {
		t.Fatalf("tasks of a gone plugin are kept: %+v", ts)
	}
	if _, err := f.st.Complete(ctx, adm, task.ID, task.DueDate); !errors.Is(err, ErrSourceUnavailable) {
		t.Fatalf("complete: %v", err)
	}
	// Still failing: no second announcement.
	_ = f.st.SyncList(ctx, l.ID)
	select {
	case <-ch:
		t.Fatal("announced again without a change")
	default:
	}
	// Local lists are not affected.
	loc := f.list("Lokal")
	f.task(Task{ListID: loc.ID, Title: "x"})

	// Back: the error clears and the list is writable again.
	f.fake.Add("ts", "TasksSphere", provider.KindTasks)
	f.fake.Do("ts", func(p *providertest.Plugin) {
		p.Items["l1"] = []provider.TaskItem{{ID: "i1", Title: "Müll", DueDate: "2026-11-25"}}
	})
	if err := f.st.SyncList(ctx, l.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.st.GetList(ctx, l.ID); got.SyncError != "" {
		t.Fatalf("sync error after recovery %q", got.SyncError)
	}
	if _, err := f.st.Complete(ctx, adm, task.ID, task.DueDate); err != nil {
		t.Fatalf("complete after recovery: %v", err)
	}
}

func TestExternalCompletionFiresOnce(t *testing.T) {
	f := newPluginFixture(t)
	ctx := context.Background()
	l := f.adopt("l1")
	task := f.tasks(l)[0]
	if _, err := f.st.UpdateTask(ctx, func() Task { x := task; x.AssigneeID = "p1"; return x }()); err != nil {
		t.Fatal(err)
	}
	f.arm("done", "admin", automations.Node{Type: "task_completed", ListID: l.ID})
	stop := make(chan struct{})
	go func() { f.auto.Run(ctx2(t, stop)) }()
	defer close(stop)
	time.Sleep(50 * time.Millisecond) // Run subscribes

	f.clock.Set(f.clock.Now().Add(time.Hour)) // after the task was mirrored
	done := f.clock.Now().Add(-time.Minute)
	f.fake.Do("ts", func(p *providertest.Plugin) { p.Items["l1"][0].Done, p.Items["l1"][0].DoneAt = true, &done })
	for range 3 { // later reconciliations see the same state
		if err := f.st.SyncList(ctx, l.ID); err != nil {
			t.Fatal(err)
		}
	}
	x := f.wait("task_completed")
	if x.info.Type != "task_completed" || x.info.Detail["task_id"] != task.ID || x.info.Detail["person_id"] != "p1" ||
		x.info.Detail["due_date"] != "2026-11-25" || x.info.Detail["done_by"] != "" {
		t.Fatalf("info %+v", x.info)
	}
	time.Sleep(100 * time.Millisecond)
	if more := f.drain(); len(more) != 0 {
		t.Fatalf("fired again: %+v", more)
	}
	got := f.tasks(l)[0]
	if got.DoneAt == nil || !got.DoneAt.Equal(done.UTC().Truncate(time.Millisecond)) && !got.DoneAt.Equal(done) {
		t.Fatalf("done_at %v, want %v", got.DoneAt, done)
	}
	if h, _ := f.st.History(ctx, policy.Subject{IsAdmin: true}, task.ID, 0); len(h) != 1 || h[0].DueDate != "2026-11-25" || h[0].PersonID != "p1" {
		t.Fatalf("history %+v", h)
	}

	// Reopened in the source and done again: a second completion.
	f.fake.Do("ts", func(p *providertest.Plugin) { p.Items["l1"][0].Done, p.Items["l1"][0].DoneAt = false, nil })
	_ = f.st.SyncList(ctx, l.ID)
	if got := f.tasks(l)[0]; got.DoneAt != nil {
		t.Fatalf("reopened in the source: %+v", got)
	}
	f.fake.Do("ts", func(p *providertest.Plugin) { p.Items["l1"][0].Done = true })
	_ = f.st.SyncList(ctx, l.ID)
	f.wait("second task_completed")
}

func TestOwnCompletionFiresOnce(t *testing.T) {
	f := newPluginFixture(t)
	ctx := context.Background()
	l := f.adopt("l1")
	adm := policy.Subject{UserID: "admin", IsAdmin: true}
	f.fake.Do("ts", func(p *providertest.Plugin) {
		p.Items["l1"] = append(p.Items["l1"], provider.TaskItem{ID: "r1", Title: "Wöchentlich", DueDate: "2026-11-24", Recurring: true})
	})
	_ = f.st.SyncList(ctx, l.ID)
	f.completions() // none yet
	var one, rec Task
	for _, x := range f.tasks(l) {
		if x.ExternalID == "i1" {
			one = x
		} else {
			rec = x
		}
	}

	if _, err := f.st.Complete(ctx, adm, one.ID, one.DueDate); err != nil {
		t.Fatal(err)
	}
	// "planned" is the due occurrence.
	// The reconciliation after our own write must not announce it again.
	_ = f.st.SyncList(ctx, l.ID)
	c := f.completions()
	if len(c) != 1 || c[0].TaskID != one.ID || c[0].DoneBy != "admin" {
		t.Fatalf("one-off completion announced %+v", c)
	}

	// Recurring: the plugin moves the due date; the completion is noticed
	// at once, credited to the user, and not again later.
	got, err := f.st.Complete(ctx, adm, rec.ID, rec.DueDate)
	if err != nil || got.DueDate != "2026-12-01" || got.DoneAt != nil {
		t.Fatalf("recurring complete: %+v, %v", got, err)
	}
	_ = f.st.SyncList(ctx, l.ID)
	c = f.completions()
	if len(c) != 1 || c[0].TaskID != rec.ID || c[0].DoneBy != "admin" || c[0].DueDate != "2026-11-24" {
		t.Fatalf("recurring completion announced %+v", c)
	}
	h, _ := f.st.History(ctx, adm, rec.ID, 0)
	if len(h) != 1 || h[0].DueDate != "2026-11-24" || h[0].DoneBy != "admin" {
		t.Fatalf("history %+v", h)
	}
	// Undo goes back to the planned occurrence in the source.
	back, err := f.st.Undo(ctx, adm, rec.ID)
	if err != nil {
		t.Fatalf("undo: %v", err)
	}
	if back.DueDate != "2026-11-24" {
		t.Fatalf("undo restores the due date in the mirror: %+v", back)
	}
	if h, _ := f.st.History(ctx, adm, rec.ID, 0); len(h) != 0 {
		t.Fatalf("history after undo %+v", h)
	}
}

func TestPluginTasksTriggerDue(t *testing.T) {
	f := newPluginFixture(t)
	l := f.adopt("l1") // i1 due 2026-11-25
	f.auto.since = f.clock.Now()
	f.arm("due", "admin", automations.Node{Type: "task_due", ListID: l.ID})
	f.arm("blind", "u2", automations.Node{Type: "task_due"}) // u2 cannot view the plugin list
	f.clock.Set(time.Date(2026, 11, 25, 9, 30, 0, 0, time.UTC))
	fs := f.check()
	if len(fs) != 1 || fs[0].rule != "due" || fs[0].info.Detail["title"] != "Müll" {
		t.Fatalf("fires %+v", fs)
	}
	if fs := f.check(); len(fs) != 0 {
		t.Fatalf("fired again %+v", fs)
	}
}

func TestTaskCreateActionOnPluginList(t *testing.T) {
	f := newPluginFixture(t)
	ctx := context.Background()
	l := f.adopt("l1")
	// The create action of an automation goes to the plugin like any write.
	id, err := f.auto.CreateTask(ctx, policy.Actor{Subject: policy.Subject{UserID: "admin", IsAdmin: true}, UserID: "admin"},
		automations.NewTask{ListID: l.ID, Title: "Vom Automaten"}, false)
	if err != nil || id == "" {
		t.Fatalf("create: %q, %v", id, err)
	}
	var found bool
	f.fake.Do("ts", func(p *providertest.Plugin) {
		for _, it := range p.Items["l1"] {
			found = found || it.Title == "Vom Automaten"
		}
	})
	if !found {
		t.Fatal("the plugin did not get the task")
	}
}

func TestRunPluginSyncFollowsProviderChanged(t *testing.T) {
	f := newPluginFixture(t)
	f.st.SetPluginSyncInterval(func(context.Context) time.Duration { return time.Hour })
	l := f.adopt("l1")
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() { f.st.RunPluginSync(ctx2(t, stop)); close(done) }()
	defer func() { close(stop); <-done }()
	time.Sleep(100 * time.Millisecond)

	f.fake.Do("ts", func(p *providertest.Plugin) { p.Items["l1"][0].Title = "Neu benannt" })
	f.bus.Publish(events.Event{Kind: events.KindProviderChanged, Payload: provider.ChangedEvent{PluginID: "ts", Kind: provider.KindTasks, IDs: []string{"l1"}}})
	waitFor(t, "mirror follows ProviderChanged", func() bool { return f.tasks(l)[0].Title == "Neu benannt" })

	// A change of another kind or another list is not for this plugin list.
	f.fake.Do("ts", func(p *providertest.Plugin) { p.Items["l1"][0].Title = "Nochmal" })
	f.bus.Publish(events.Event{Kind: events.KindProviderChanged, Payload: provider.ChangedEvent{PluginID: "ts", Kind: provider.KindCalendar}})
	f.bus.Publish(events.Event{Kind: events.KindProviderChanged, Payload: provider.ChangedEvent{PluginID: "ts", Kind: provider.KindTasks, IDs: []string{"l2"}}})
	time.Sleep(200 * time.Millisecond)
	if got := f.tasks(l)[0].Title; got != "Neu benannt" {
		t.Fatalf("reconciled for a foreign change: %q", got)
	}
}

func ctx2(t *testing.T, stop chan struct{}) context.Context {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-stop; cancel() }()
	return ctx
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out: %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestCleanItem(t *testing.T) {
	long := make([]rune, MaxTitleLen+50)
	for i := range long {
		long[i] = 'ä'
	}
	it, ok := cleanItem(provider.TaskItem{ID: "x", Title: string(long), DueDate: "2026-13-45", DueTime: "07:00"})
	if !ok || len([]rune(it.Title)) != MaxTitleLen || it.DueDate != "" || it.DueTime != "" {
		t.Fatalf("clean %+v", it)
	}
	if it, _ := cleanItem(provider.TaskItem{ID: "x", Title: " ", DueDate: "2026-11-30", DueTime: "25:00"}); it.Title != "–" || it.DueDate != "2026-11-30" || it.DueTime != "" {
		t.Fatalf("clean %+v", it)
	}
	if _, ok := cleanItem(provider.TaskItem{Title: "no id"}); ok {
		t.Fatal("item without id accepted")
	}
}
