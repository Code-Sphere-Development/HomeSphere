package tasks

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"smarthome/internal/automations"
	"smarthome/internal/events"
	"smarthome/internal/notify"
)

// testClock is a manual clock: timers fire inside Advance.
type testClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*testTimer
}

type testTimer struct {
	mu      sync.Mutex
	at      time.Time
	f       func()
	stopped bool
}

func (t *testTimer) Stop() bool { t.mu.Lock(); defer t.mu.Unlock(); t.stopped = true; return true }

func (c *testClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }

func (c *testClock) Set(t time.Time) { c.mu.Lock(); defer c.mu.Unlock(); c.now = t }

func (c *testClock) AfterFunc(d time.Duration, f func()) automations.Timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &testTimer{at: c.now.Add(d), f: f}
	c.timers = append(c.timers, t)
	return t
}

// Advance moves time forward, running due timers in order at their time.
func (c *testClock) Advance(d time.Duration) {
	end := c.Now().Add(d)
	for {
		c.mu.Lock()
		var next *testTimer
		for _, t := range c.timers {
			t.mu.Lock()
			if !t.stopped && !t.at.After(end) && (next == nil || t.at.Before(next.at)) {
				next = t
			}
			t.mu.Unlock()
		}
		if next == nil {
			c.now = end
			c.mu.Unlock()
			return
		}
		next.Stop()
		if next.at.After(c.now) {
			c.now = next.at
		}
		c.mu.Unlock()
		next.f()
	}
}

// fakeNotifier records the notifications sent.
type fakeNotifier struct {
	mu   sync.Mutex
	sent []notify.Notification
	ch   chan notify.Notification
	// result, if set, decides the outcome of a send.
	result func(notify.Notification) (notify.SendResult, error)
}

func (n *fakeNotifier) Send(_ context.Context, msg notify.Notification, origin string) (notify.SendResult, error) {
	n.mu.Lock()
	n.sent = append(n.sent, msg)
	n.mu.Unlock()
	if origin != "tasks" {
		panic("origin " + origin)
	}
	if n.ch != nil {
		n.ch <- msg
	}
	if n.result != nil {
		return n.result(msg)
	}
	return notify.SendResult{Delivered: msg.Recipients.UserIDs}, nil
}

// take returns and forgets the notifications sent so far.
func (n *fakeNotifier) take() []notify.Notification {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := n.sent
	n.sent = nil
	return out
}

type remindFixture struct {
	*fixture
	clock *testClock
	n     *fakeNotifier
}

func newRemindFixture(t *testing.T) *remindFixture {
	f := newFixture(t)
	return &remindFixture{fixture: f, clock: &testClock{now: f.now}, n: &fakeNotifier{}}
}

// reminder returns a new planner, as after a restart.
func (f *remindFixture) reminder() *Reminder {
	return NewReminder(f.st, f.n, f.clock, nil, nil)
}

// check runs one check at the given UTC time of 2026-11-23.
func (f *remindFixture) check(hhmm string) time.Time {
	f.t.Helper()
	at, _ := time.Parse("15:04", hhmm)
	f.clock.Set(time.Date(2026, 11, 23, at.Hour(), at.Minute(), 0, 0, time.UTC))
	next, err := f.reminder().check(context.Background())
	if err != nil {
		f.t.Fatal(err)
	}
	return next
}

func (f *remindFixture) access(l List, entries ...AccessEntry) {
	f.t.Helper()
	if err := f.st.SetAccess(context.Background(), l.ID, entries); err != nil {
		f.t.Fatal(err)
	}
}

func recipients(n notify.Notification) []string {
	ids := slices.Clone(n.Recipients.UserIDs)
	slices.Sort(ids)
	return ids
}

func TestRemindersOncePerDue(t *testing.T) {
	f := newRemindFixture(t)
	f.user("u1")
	l := f.list("Putzplan")
	f.access(l, AccessEntry{UserID: "u1", Level: LevelComplete})
	untimed := f.task(Task{ListID: l.ID, Title: "Bad", DueDate: "2026-11-23"})
	timed := f.task(Task{ListID: l.ID, Title: "Müll", DueDate: "2026-11-23", DueTime: "12:00"})
	f.task(Task{ListID: l.ID, Title: "Morgen", DueDate: "2026-11-24"})
	f.task(Task{ListID: l.ID, Title: "Ohne Datum"})

	// 10:00: the untimed task (default 08:00) is due, the timed one next.
	next := f.check("10:00")
	got := f.n.take()
	if len(got) != 1 || got[0].Title != "Fällig: Bad (Putzplan)" || got[0].Level != notify.LevelInfo ||
		got[0].Key != "task:"+untimed.ID+":2026-11-23" || !slices.Equal(recipients(got[0]), []string{"u1"}) {
		t.Fatalf("first check: %+v", got)
	}
	if want := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC); !next.Equal(want) {
		t.Fatalf("next %v, want %v", next, want)
	}
	// A restart (new planner) and the clock set back send nothing again.
	f.check("10:05")
	f.check("09:00")
	if got := f.n.take(); len(got) != 0 {
		t.Fatalf("resent after restart: %+v", got)
	}
	// 12:00 the timed one, once; then the next wake is midnight.
	f.check("12:00")
	next = f.check("12:30")
	if got := f.n.take(); len(got) != 1 || got[0].Key != "task:"+timed.ID+":2026-11-23" {
		t.Fatalf("timed: %+v", got)
	}
	if want := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC); !next.Equal(want) {
		t.Fatalf("next %v, want midnight", next)
	}
	if n := f.count("task_reminders"); n != 2 {
		t.Fatalf("task_reminders %d", n)
	}
	// Moving the time of an occurrence already reminded sends nothing.
	if _, err := f.st.UpdateTask(context.Background(), Task{ID: untimed.ID, ListID: l.ID, Title: "Bad",
		DueDate: "2026-11-23", DueTime: "13:00"}); err != nil {
		t.Fatal(err)
	}
	f.check("14:00")
	if got := f.n.take(); len(got) != 0 {
		t.Fatalf("changed time of a reminded occurrence resent: %+v", got)
	}
}

func TestReminderRecipientsFiltered(t *testing.T) {
	f := newRemindFixture(t)
	for _, u := range []string{"viewer", "completer", "editor", "stranger", "disabled", "admin", "member"} {
		f.user(u)
	}
	f.exec(`UPDATE users SET disabled = 1 WHERE id = 'disabled'`)
	f.exec(`UPDATE users SET is_admin = 1 WHERE id = 'admin'`)
	f.role("r1")
	f.exec(`INSERT INTO user_roles(user_id, role_id) VALUES ('member','r1')`)
	f.person("p1")
	f.exec(`UPDATE helper_persons SET user_id = 'stranger' WHERE id = 'p1'`)
	l := f.list("Putzplan")
	l.NotifyOverdueTime = "09:00"
	if _, err := f.st.UpdateList(context.Background(), l); err != nil {
		t.Fatal(err)
	}
	f.access(l, AccessEntry{UserID: "viewer", Level: LevelView}, AccessEntry{UserID: "completer", Level: LevelComplete},
		AccessEntry{UserID: "editor", Level: LevelEdit}, AccessEntry{UserID: "disabled", Level: LevelEdit},
		AccessEntry{RoleID: "r1", Level: LevelComplete})
	// Assigned to a person whose user has no access: that user gets
	// nothing, the complete holders get it instead.
	f.task(Task{ListID: l.ID, Title: "Bad", DueDate: "2026-11-23", AssigneeID: "p1"})
	f.task(Task{ListID: l.ID, Title: "Alt", DueDate: "2026-11-20", AssigneeID: "p1"})

	f.check("10:00")
	want := []string{"admin", "completer", "editor", "member"}
	got := f.n.take()
	var users []string
	for _, n := range got {
		switch {
		case strings.HasPrefix(n.Key, "task:"):
			if !slices.Equal(recipients(n), want) {
				t.Fatalf("due recipients %v, want %v", recipients(n), want)
			}
		case strings.HasPrefix(n.Key, "tasks-overdue:"):
			users = append(users, recipients(n)...)
		}
	}
	if len(got) != 1+len(want) || !slices.Equal(users, want) {
		t.Fatalf("sent %+v", got)
	}
}

func TestOverdueDigest(t *testing.T) {
	f := newRemindFixture(t)
	f.user("u1")
	f.user("u2")
	f.exec(`UPDATE users SET locale = 'en' WHERE id = 'u2'`)
	a := f.list("Putzplan")
	a.NotifyOverdueTime = "18:00"
	if _, err := f.st.UpdateList(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	b := f.list("Einkauf")
	b.NotifyOverdueTime = "18:00"
	if _, err := f.st.UpdateList(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	off := f.list("Ohne Sammelmeldung")
	f.access(a, AccessEntry{UserID: "u1", Level: LevelComplete}, AccessEntry{UserID: "u2", Level: LevelComplete})
	f.access(b, AccessEntry{UserID: "u1", Level: LevelEdit})
	f.access(off, AccessEntry{UserID: "u1", Level: LevelEdit})
	f.task(Task{ListID: a.ID, Title: "Bad", DueDate: "2026-11-21"})
	f.task(Task{ListID: a.ID, Title: "Küche", DueDate: "2026-11-22", DueTime: "07:00"})
	f.task(Task{ListID: b.ID, Title: "Milch", DueDate: "2026-11-01"})
	f.task(Task{ListID: off.ID, Title: "Egal", DueDate: "2026-11-01"})
	done := f.task(Task{ListID: a.ID, Title: "Erledigt", DueDate: "2026-11-20"})
	f.exec(`UPDATE tasks SET done_at = ? WHERE id = ?`, "2026-11-21T10:00:00Z", done.ID)

	if next := f.check("10:00"); !next.Equal(time.Date(2026, 11, 23, 18, 0, 0, 0, time.UTC)) {
		t.Fatalf("next %v, want 18:00", next)
	}
	if got := f.n.take(); len(got) != 0 {
		t.Fatalf("digest before its time: %+v", got)
	}
	f.check("18:00")
	got := f.n.take()
	if len(got) != 2 {
		t.Fatalf("digests %+v", got)
	}
	slices.SortFunc(got, func(x, y notify.Notification) int { return strings.Compare(x.Key, y.Key) })
	if g := got[0]; g.Title != "3 Aufgaben überfällig" || g.Body != "Einkauf (1), Putzplan (2)" ||
		g.Key != "tasks-overdue:u1:2026-11-23" || !slices.Equal(recipients(g), []string{"u1"}) {
		t.Fatalf("digest u1 %+v", g)
	}
	if g := got[1]; g.Title != "2 tasks overdue" || g.Body != "Putzplan (2)" || g.Key != "tasks-overdue:u2:2026-11-23" {
		t.Fatalf("digest u2 %+v", g)
	}
	// Once a day: a restart sends nothing more.
	f.check("19:00")
	if got := f.n.take(); len(got) != 0 {
		t.Fatalf("digest resent: %+v", got)
	}
	// A task overdue since then brings a new digest, cumulative, to its
	// recipients only.
	f.task(Task{ListID: b.ID, Title: "Brot", DueDate: "2026-11-22"})
	f.check("19:30")
	if got := f.n.take(); len(got) != 1 || got[0].Title != "4 Aufgaben überfällig" ||
		got[0].Body != "Einkauf (2), Putzplan (2)" || !slices.Equal(recipients(got[0]), []string{"u1"}) {
		t.Fatalf("later digest %+v", got)
	}
}

// Two lists with digest times 5 minutes apart: the notifier merges the
// second digest into the first (same key), so the second must carry the
// full set.
func TestOverdueDigestCumulativeAcrossLists(t *testing.T) {
	f := newRemindFixture(t)
	f.user("u1")
	a := f.list("Putzplan")
	a.NotifyOverdueTime = "18:00"
	b := f.list("Einkauf")
	b.NotifyOverdueTime = "18:05"
	for _, l := range []List{a, b} {
		if _, err := f.st.UpdateList(context.Background(), l); err != nil {
			t.Fatal(err)
		}
		f.access(l, AccessEntry{UserID: "u1", Level: LevelComplete})
	}
	f.task(Task{ListID: a.ID, Title: "Bad", DueDate: "2026-11-22"})
	f.task(Task{ListID: b.ID, Title: "Milch", DueDate: "2026-11-21"})
	f.task(Task{ListID: b.ID, Title: "Brot", DueDate: "2026-11-21"})

	if next := f.check("18:00"); !next.Equal(time.Date(2026, 11, 23, 18, 5, 0, 0, time.UTC)) {
		t.Fatalf("next %v, want 18:05", next)
	}
	if got := f.n.take(); len(got) != 1 || got[0].Title != "1 Aufgabe überfällig" || got[0].Body != "Putzplan (1)" {
		t.Fatalf("18:00 %+v", got)
	}
	f.check("18:05")
	got := f.n.take()
	if len(got) != 1 || got[0].Title != "3 Aufgaben überfällig" || got[0].Body != "Einkauf (2), Putzplan (1)" ||
		got[0].Key != "tasks-overdue:u1:2026-11-23" {
		t.Fatalf("18:05 %+v", got)
	}
	f.check("18:10")
	if got := f.n.take(); len(got) != 0 {
		t.Fatalf("resent %+v", got)
	}
}

func TestDueReminderSendFailures(t *testing.T) {
	f := newRemindFixture(t)
	f.user("u1")
	f.user("u2")
	l := f.list("Putzplan")
	f.access(l, AccessEntry{UserID: "u1", Level: LevelComplete}, AccessEntry{UserID: "u2", Level: LevelComplete})
	f.task(Task{ListID: l.ID, Title: "Bad", DueDate: "2026-11-23", DueTime: "09:00"})

	// Nobody got it: the record is withdrawn, retried after a minute.
	f.n.result = func(notify.Notification) (notify.SendResult, error) {
		return notify.SendResult{}, errors.New("db down")
	}
	if next := f.check("10:00"); !next.Equal(time.Date(2026, 11, 23, 10, 1, 0, 0, time.UTC)) {
		t.Fatalf("next %v, want retry at 10:01", next)
	}
	if n := f.count("task_reminders"); n != 0 || len(f.n.take()) != 1 {
		t.Fatalf("failed send recorded: %d", n)
	}
	// Partly delivered before an error: final, no resend.
	f.n.result = func(notify.Notification) (notify.SendResult, error) {
		return notify.SendResult{Delivered: []string{"u1"}}, errors.New("channel failed")
	}
	if next := f.check("10:01"); !next.Equal(time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("next %v, want midnight", next)
	}
	f.n.result = nil
	f.check("10:02")
	if got := f.n.take(); len(got) != 1 {
		t.Fatalf("partial delivery resent: %+v", got)
	}

	// No recipients left (notifier view): final as well.
	f.task(Task{ListID: l.ID, Title: "Küche", DueDate: "2026-11-23", DueTime: "09:00"})
	f.n.result = func(notify.Notification) (notify.SendResult, error) {
		return notify.SendResult{}, notify.ErrNoRecipients
	}
	if next := f.check("10:03"); !next.Equal(time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("next %v, want midnight", next)
	}
	f.check("10:04")
	if got := f.n.take(); len(got) != 1 || f.count("task_reminders") != 2 {
		t.Fatalf("no-recipients retried: %+v", got)
	}
}

// A due_time on the day the clocks go forward in a non-UTC zone.
func TestDueReminderDSTDay(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip(err)
	}
	f := newRemindFixture(t)
	f.st.SetLocation(func() *time.Location { return berlin })
	f.user("u1")
	l := f.list("Putzplan")
	f.access(l, AccessEntry{UserID: "u1", Level: LevelComplete})
	tk := f.task(Task{ListID: l.ID, Title: "Uhren", DueDate: "2026-03-29", DueTime: "10:00"})
	r := f.reminder()

	// 01:30 CET (00:30 UTC), before the switch at 02:00 CET.
	f.clock.Set(time.Date(2026, 3, 29, 0, 30, 0, 0, time.UTC))
	next, err := r.check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// 10:00 CEST is 08:00 UTC.
	if want := time.Date(2026, 3, 29, 8, 0, 0, 0, time.UTC); !next.Equal(want) {
		t.Fatalf("next %v, want %v", next.UTC(), want)
	}
	f.clock.Set(time.Date(2026, 3, 29, 7, 59, 0, 0, time.UTC))
	if _, err := r.check(context.Background()); err != nil || len(f.n.take()) != 0 {
		t.Fatalf("sent early (%v)", err)
	}
	f.clock.Set(time.Date(2026, 3, 29, 8, 0, 0, 0, time.UTC))
	next, err = r.check(context.Background())
	if got := f.n.take(); err != nil || len(got) != 1 || got[0].Key != "task:"+tk.ID+":2026-03-29" {
		t.Fatalf("at 10:00 CEST: %+v (%v)", got, err)
	}
	// Midnight of March 30 in Berlin is 22:00 UTC.
	if want := time.Date(2026, 3, 29, 22, 0, 0, 0, time.UTC); !next.Equal(want) {
		t.Fatalf("next %v, want local midnight %v", next.UTC(), want)
	}
}

func TestReminderNoUserFallsBackToCompleteHolders(t *testing.T) {
	f := newRemindFixture(t)
	for _, u := range []string{"viewer", "completer", "linked"} {
		f.user(u)
	}
	f.person("nobody") // no linked user
	f.person("p2")
	f.exec(`UPDATE helper_persons SET user_id = 'linked' WHERE id = 'p2'`)
	l := f.list("Putzplan")
	f.access(l, AccessEntry{UserID: "viewer", Level: LevelView}, AccessEntry{UserID: "completer", Level: LevelComplete},
		AccessEntry{UserID: "linked", Level: LevelView})
	t1 := f.task(Task{ListID: l.ID, Title: "Ohne Benutzer", DueDate: "2026-11-23", AssigneeID: "nobody"})
	t2 := f.task(Task{ListID: l.ID, Title: "Mit Benutzer", DueDate: "2026-11-23", AssigneeID: "p2"})
	t3 := f.task(Task{ListID: l.ID, Title: "Niemand", DueDate: "2026-11-23"})

	f.check("10:00")
	byKey := map[string][]string{}
	for _, n := range f.n.take() {
		byKey[n.Key] = recipients(n)
	}
	for id, want := range map[string][]string{t1.ID: {"completer"}, t2.ID: {"linked"}, t3.ID: {"completer"}} {
		if got := byKey["task:"+id+":2026-11-23"]; !slices.Equal(got, want) {
			t.Fatalf("task %s: recipients %v, want %v", id, got, want)
		}
	}
}

func TestReminderListSettingsOff(t *testing.T) {
	f := newRemindFixture(t)
	f.user("u1")
	l := f.list("Still")
	l.NotifyDue, l.NotifyOverdueTime = false, ""
	if _, err := f.st.UpdateList(context.Background(), l); err != nil {
		t.Fatal(err)
	}
	f.access(l, AccessEntry{UserID: "u1", Level: LevelEdit})
	f.task(Task{ListID: l.ID, Title: "Heute", DueDate: "2026-11-23", DueTime: "20:00"})
	f.task(Task{ListID: l.ID, Title: "Alt", DueDate: "2026-11-01"})

	if next := f.check("10:00"); !next.Equal(time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("next %v, want midnight", next)
	}
	f.check("23:59")
	if got := f.n.take(); len(got) != 0 {
		t.Fatalf("sent with reminders off: %+v", got)
	}
	if n := f.count("task_reminders"); n != 0 {
		t.Fatalf("task_reminders %d", n)
	}
}

func TestReminderRunWakesAndRecomputes(t *testing.T) {
	f := newRemindFixture(t)
	f.user("u1")
	l := f.list("Putzplan")
	f.access(l, AccessEntry{UserID: "u1", Level: LevelComplete})
	timed := f.task(Task{ListID: l.ID, Title: "Mittag", DueDate: "2026-11-23", DueTime: "12:00"})
	f.n.ch = make(chan notify.Notification, 4)
	bus := events.New()
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		NewReminder(f.st, f.n, f.clock, func(context.Context) string { return "09:30" }, bus).Run(ctx)
		close(stopped)
	}()
	defer func() {
		cancel()
		<-stopped
	}()
	wait := func(what string) notify.Notification {
		t.Helper()
		select {
		case n := <-f.n.ch:
			return n
		case <-time.After(5 * time.Second):
			t.Fatalf("no notification: %s", what)
		}
		return notify.Notification{}
	}

	// A task added later is noticed through tasks_changed; its default
	// time (09:30) has passed.
	waitTimer(t, f.clock)
	added := f.task(Task{ListID: l.ID, Title: "Später", DueDate: "2026-11-23"})
	bus.Publish(events.Event{Kind: events.KindTasksChanged, Payload: ChangedEvent{ListIDs: []string{l.ID}}})
	if n := wait("tasks_changed"); n.Key != "task:"+added.ID+":2026-11-23" {
		t.Fatalf("after change %+v", n)
	}
	// The timer wakes the planner at 12:00 (re-armed at least hourly).
	deadline := time.Now().Add(5 * time.Second)
	for {
		select {
		case n := <-f.n.ch:
			if n.Key != "task:"+timed.ID+":2026-11-23" || f.clock.Now().Day() != 23 {
				t.Fatalf("timer %+v at %v", n, f.clock.Now())
			}
			return
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("no notification: timer")
		}
		waitTimer(t, f.clock)
		f.clock.Advance(15 * time.Minute)
		time.Sleep(time.Millisecond)
	}
}

// waitTimer waits until the planner armed a timer that has not fired.
func waitTimer(t *testing.T, c *testClock) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		armed := false
		for _, tm := range c.timers {
			tm.mu.Lock()
			armed = armed || !tm.stopped
			tm.mu.Unlock()
		}
		c.mu.Unlock()
		if armed {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("no timer armed")
}
