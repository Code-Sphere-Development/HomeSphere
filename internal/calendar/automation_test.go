package calendar

import (
	"context"
	"errors"
	"testing"
	"time"

	"smarthome/internal/automations"
	"smarthome/internal/events"
	"smarthome/internal/identity"
	"smarthome/internal/policy"
)

// fakeUsers is a policy.UserLookup; unknown ids are identity.ErrNotFound.
type fakeUsers map[string]policy.Subject

func (u fakeUsers) GetSubject(_ context.Context, id string) (policy.Subject, error) {
	s, ok := u[id]
	if !ok {
		return policy.Subject{}, identity.ErrNotFound
	}
	return s, nil
}

// calFire is one trigger occurrence a watch received.
type calFire struct {
	rule string
	info automations.TriggerInfo
}

type autoFixture struct {
	*fixture
	clock *testClock
	users fakeUsers
	loc   *time.Location
	auto  *Automations
	fam   Calendar
	fires chan calFire
}

// newAutoFixture: calendar "Familie" where vu has view and eu edit, users
// admin (administrator) and nu (no entry); the clock at 2026-11-24 10:00
// UTC, the platform zone UTC.
func newAutoFixture(t *testing.T) *autoFixture {
	f := &autoFixture{fixture: newFixture(t), loc: time.UTC, fires: make(chan calFire, 64)}
	f.clock = &testClock{now: f.now}
	f.st.now = f.clock.Now
	for _, id := range []string{"vu", "eu", "nu", "admin"} {
		f.user(id)
	}
	f.users = fakeUsers{"vu": {UserID: "vu"}, "eu": {UserID: "eu"}, "nu": {UserID: "nu"},
		"admin": {UserID: "admin", IsAdmin: true}}
	f.fam = f.calendar("Familie")
	f.setAccess(f.fam, AccessEntry{UserID: "vu", Level: LevelView}, AccessEntry{UserID: "eu", Level: LevelEdit})
	f.restart()
	return f
}

// restart replaces the bridge by a new one (a restart of the core).
func (f *autoFixture) restart() {
	f.auto = NewAutomations(f.st, f.users, nil, f.clock, func() *time.Location { return f.loc })
}

func (f *autoFixture) setAccess(c Calendar, entries ...AccessEntry) {
	f.t.Helper()
	if err := f.st.SetAccess(f.ctx, c.ID, entries); err != nil {
		f.t.Fatal(err)
	}
}

// events replaces the objects of c and materialises them in f.loc.
func (f *autoFixture) events(c Calendar, objs ...Object) {
	f.t.Helper()
	if err := f.st.ReplaceObjects(f.ctx, c.ID, objs, "ctag"); err != nil {
		f.t.Fatal(err)
	}
	if err := f.st.Materialize(f.ctx, c.ID, f.loc); err != nil {
		f.t.Fatal(err)
	}
}

// arm arms node n as trigger 0 of rule id owned by owner.
func (f *autoFixture) arm(id, owner string, n automations.Node) func() {
	f.t.Helper()
	n.Type = "calendar_event"
	stop, ok := f.auto.Arm(automations.Automation{ID: id, OwnerUserID: owner}, 0, n, func(info automations.TriggerInfo) {
		f.fires <- calFire{id, info}
	})
	if !ok {
		f.t.Fatal("calendar_event not armed")
	}
	return stop
}

// at sets the clock and runs one check; it returns the fires.
func (f *autoFixture) at(t time.Time) []calFire {
	f.t.Helper()
	f.clock.Set(t)
	if _, err := f.auto.checkDue(f.ctx); err != nil {
		f.t.Fatal(err)
	}
	var out []calFire
	for {
		select {
		case x := <-f.fires:
			out = append(out, x)
		default:
			return out
		}
	}
}

// logRows counts the trigger log entries of a rule.
func (f *autoFixture) logRows(rule string) int {
	f.t.Helper()
	var n int
	if err := f.db.QueryRowContext(f.ctx, `SELECT COUNT(*) FROM calendar_trigger_log WHERE automation_id = ?`, rule).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func utc(day, hour, minute int) time.Time {
	return time.Date(2026, 11, day, hour, minute, 0, 0, time.UTC)
}

func wantRules(t *testing.T, fs []calFire, rules ...string) {
	t.Helper()
	got := map[string]int{}
	for _, x := range fs {
		got[x.rule]++
	}
	if len(fs) != len(rules) {
		t.Fatalf("fires %+v, want rules %v", fs, rules)
	}
	for _, r := range rules {
		if got[r] != 1 {
			t.Fatalf("fires %+v, want rules %v", fs, rules)
		}
	}
}

func eventVars(t *testing.T, x calFire) map[string]any {
	t.Helper()
	ev, ok := x.info.Detail["event"].(map[string]any)
	if !ok {
		t.Fatalf("no event variables in %+v", x.info)
	}
	return ev
}

func wantVars(t *testing.T, x calFire, want map[string]any) {
	t.Helper()
	ev := eventVars(t, x)
	if len(ev) != 6 {
		t.Fatalf("event variables %v", ev)
	}
	for k, v := range want {
		if ev[k] != v {
			t.Fatalf("event.%s = %v, want %v (all %v)", k, ev[k], v, ev)
		}
	}
}

func TestCalendarTriggerStartOffset(t *testing.T) {
	f := newAutoFixture(t)
	f.events(f.fam,
		Object{Href: "a.ics", UID: "a", ICS: vevent("a", "Zahnarzt", "DTSTART:20261124T120000Z", "DTEND:20261124T130000Z", "LOCATION:Praxis")},
		Object{Href: "b.ics", UID: "b", ICS: vevent("b", "Sport", "DTSTART:20261124T150000Z", "DTEND:20261124T160000Z")})
	f.arm("before", "vu", automations.Node{Edge: "start", OffsetMin: -30})
	f.arm("after", "vu", automations.Node{Edge: "start", OffsetMin: 15, Match: "ZAHN"})
	f.arm("end", "vu", automations.Node{Edge: "end", CalendarIDs: []string{f.fam.ID}})

	next, err := f.auto.checkDue(f.ctx)
	if err != nil || !next.Equal(utc(24, 11, 0)) {
		t.Fatalf("next %v %v, want 11:00 (the hourly recheck before 11:30)", next, err)
	}
	f.clock.Set(utc(24, 11, 0))
	if next, err = f.auto.checkDue(f.ctx); err != nil || !next.Equal(utc(24, 11, 30)) {
		t.Fatalf("next %v %v, want 11:30", next, err)
	}
	if fs := f.at(utc(24, 11, 29)); len(fs) != 0 {
		t.Fatalf("fired early: %+v", fs)
	}
	fs := f.at(utc(24, 11, 30))
	wantRules(t, fs, "before")
	x := fs[0]
	if x.info.Type != "calendar_event" || x.info.Index != 0 || x.info.Detail["calendar_id"] != f.fam.ID ||
		x.info.Detail["occ_key"] != "a" || x.info.Detail["edge"] != "start" || x.info.Detail["fire_at"] != "2026-11-24T11:30:00Z" {
		t.Fatalf("info %+v", x.info)
	}
	wantVars(t, x, map[string]any{"title": "Zahnarzt", "calendar": "Familie", "start": "2026-11-24T12:00:00Z",
		"end": "2026-11-24T13:00:00Z", "location": "Praxis", "all_day": false})
	if fs := f.at(utc(24, 11, 31)); len(fs) != 0 {
		t.Fatalf("fired again: %+v", fs)
	}
	wantRules(t, f.at(utc(24, 12, 15)), "after") // match on the title, case-insensitive
	wantRules(t, f.at(utc(24, 13, 0)), "end")
	wantRules(t, f.at(utc(24, 14, 30)), "before") // Sport; "after" does not match it
	wantRules(t, f.at(utc(24, 16, 0)), "end")
	if n := f.logRows("before"); n != 2 {
		t.Fatalf("%d log rows, want 2", n)
	}

	// Variables in the platform zone.
	f.loc, _ = time.LoadLocation("Europe/Berlin")
	f.events(f.fam, Object{Href: "c.ics", UID: "c", ICS: vevent("c", "Kino", "DTSTART:20261125T190000Z", "DTEND:20261125T210000Z")})
	f.restart()
	f.arm("berlin", "vu", automations.Node{Edge: "start"})
	fs = f.at(utc(25, 19, 0))
	wantRules(t, fs, "berlin")
	wantVars(t, fs[0], map[string]any{"start": "2026-11-25T20:00:00+01:00", "end": "2026-11-25T22:00:00+01:00"})
}

// TestCalendarTriggerRun drives the trigger through Run's timer: the fire
// time is planned, the timer fires, the trigger fires; calendars_changed
// replans.
func TestCalendarTriggerRun(t *testing.T) {
	f := newAutoFixture(t)
	bus := events.New()
	f.auto = NewAutomations(f.st, f.users, bus, f.clock, nil)
	f.events(f.fam, Object{Href: "a.ics", UID: "a", ICS: vevent("a", "Zahnarzt", "DTSTART:20261124T120000Z", "DTEND:20261124T130000Z")})
	f.arm("r", "vu", automations.Node{Edge: "start", OffsetMin: -30})
	ctx, cancel := context.WithCancel(f.ctx)
	done := make(chan struct{})
	go func() { f.auto.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })

	f.clock.step(t, utc(24, 11, 30))
	select {
	case x := <-f.fires:
		if x.rule != "r" || x.info.Detail["occ_key"] != "a" {
			t.Fatalf("fire %+v", x)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no fire at 11:30")
	}
	// A new event in the past five minutes fires once calendars_changed
	// arrives (sync right after its fire time).
	f.events(f.fam,
		Object{Href: "a.ics", UID: "a", ICS: vevent("a", "Zahnarzt", "DTSTART:20261124T120000Z", "DTEND:20261124T130000Z")},
		Object{Href: "b.ics", UID: "b", ICS: vevent("b", "Neu", "DTSTART:20261124T115800Z", "DTEND:20261124T130000Z")})
	f.clock.Set(utc(24, 11, 31))
	bus.Publish(events.Event{Kind: events.KindCalendarsChanged, Payload: ChangedEvent{CalendarIDs: []string{f.fam.ID}}})
	select {
	case x := <-f.fires:
		if x.rule != "r" || x.info.Detail["occ_key"] != "b" {
			t.Fatalf("fire %+v", x)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no fire after calendars_changed")
	}
}

func TestCalendarTriggerEndAllDay(t *testing.T) {
	f := newAutoFixture(t)
	f.loc, _ = time.LoadLocation("Europe/Berlin")
	f.restart()
	f.events(f.fam, Object{Href: "u.ics", UID: "u", ICS: vevent("u", "Urlaub", "DTSTART;VALUE=DATE:20261125", "DTEND;VALUE=DATE:20261127")})
	f.arm("end", "vu", automations.Node{Edge: "end", OffsetMin: -60})
	f.arm("start", "vu", automations.Node{Edge: "start", Match: "urlaub"})

	// All-day: 00:00 to 24:00 platform time, i.e. 25.11. 00:00 CET
	// (24.11. 23:00 UTC) to 27.11. 00:00 CET (26.11. 23:00 UTC).
	if fs := f.at(utc(24, 22, 59)); len(fs) != 0 {
		t.Fatalf("fired early: %+v", fs)
	}
	fs := f.at(utc(24, 23, 0))
	wantRules(t, fs, "start")
	wantVars(t, fs[0], map[string]any{"title": "Urlaub", "start": "2026-11-25", "end": "2026-11-26", "all_day": true})
	if fs := f.at(utc(26, 21, 59)); len(fs) != 0 {
		t.Fatalf("fired early: %+v", fs)
	}
	fs = f.at(utc(26, 22, 0))
	wantRules(t, fs, "end")
	if fs[0].info.Detail["fire_at"] != "2026-11-26T23:00:00+01:00" {
		t.Fatalf("fire_at %v", fs[0].info.Detail["fire_at"])
	}
}

func TestCalendarTriggerNoDoubleAfterRestart(t *testing.T) {
	f := newAutoFixture(t)
	f.events(f.fam, Object{Href: "a.ics", UID: "a", ICS: vevent("a", "Zahnarzt", "DTSTART:20261124T120000Z", "DTEND:20261124T130000Z")})
	f.arm("r", "vu", automations.Node{Edge: "start"})
	wantRules(t, f.at(utc(24, 12, 0)), "r")

	// Restart two minutes later: the fire time is within the catch-up
	// window but logged, so it does not fire again.
	f.restart()
	f.arm("r", "vu", automations.Node{Edge: "start"})
	if fs := f.at(utc(24, 12, 2)); len(fs) != 0 {
		t.Fatalf("fired again after a restart: %+v", fs)
	}
	// A rule that had not fired yet (the core was down at 12:00) catches
	// up within five minutes.
	f.arm("other", "vu", automations.Node{Edge: "start"})
	wantRules(t, f.at(utc(24, 12, 4)), "other")
	if n := f.logRows("r"); n != 1 {
		t.Fatalf("%d log rows, want 1", n)
	}
}

func TestCalendarTriggerNoDoubleAfterSync(t *testing.T) {
	f := newAutoFixture(t)
	f.events(f.fam, Object{Href: "a.ics", UID: "a", ICS: vevent("a", "Zahnarzt", "DTSTART:20261124T120000Z", "DTEND:20261124T130000Z")})
	f.arm("r", "vu", automations.Node{Edge: "start"})
	wantRules(t, f.at(utc(24, 12, 0)), "r")
	// A sync replaces the occurrences (new etag, changed title, same time
	// and occ_key): nothing fires again.
	f.events(f.fam, Object{Href: "a.ics", UID: "a", ETag: "2", ICS: vevent("a", "Zahnarzt Dr. B", "DTSTART:20261124T120000Z", "DTEND:20261124T130000Z")})
	if fs := f.at(utc(24, 12, 1)); len(fs) != 0 {
		t.Fatalf("fired again after a sync: %+v", fs)
	}
	// Occurrences of a recurring event have their own keys: each fires.
	f.events(f.fam, Object{Href: "w.ics", UID: "w", ICS: vevent("w", "Lauf", "DTSTART:20261124T140000Z", "DTEND:20261124T150000Z", "RRULE:FREQ=DAILY;COUNT=2")})
	fs := f.at(utc(24, 14, 0))
	wantRules(t, fs, "r")
	if fs[0].info.Detail["occ_key"] != "w/20261124T140000Z" {
		t.Fatalf("occ_key %v", fs[0].info.Detail["occ_key"])
	}
	f.events(f.fam, Object{Href: "w.ics", UID: "w", ICS: vevent("w", "Lauf", "DTSTART:20261124T140000Z", "DTEND:20261124T150000Z", "RRULE:FREQ=DAILY;COUNT=2")})
	if fs := f.at(utc(24, 14, 3)); len(fs) != 0 {
		t.Fatalf("fired again after a sync: %+v", fs)
	}
	wantRules(t, f.at(utc(25, 14, 0)), "r")
}

func TestCalendarTriggerNoCatchUpAfterFiveMinutes(t *testing.T) {
	f := newAutoFixture(t)
	f.events(f.fam, Object{Href: "a.ics", UID: "a", ICS: vevent("a", "Zahnarzt", "DTSTART:20261124T120000Z", "DTEND:20261124T130000Z")})
	// The core comes up at 12:05:01: 12:00 lies more than five minutes back.
	f.arm("late", "vu", automations.Node{Edge: "start"})
	if fs := f.at(utc(24, 12, 5).Add(time.Second)); len(fs) != 0 {
		t.Fatalf("caught up after more than five minutes: %+v", fs)
	}
	if n := f.logRows("late"); n != 0 {
		t.Fatalf("%d log rows", n)
	}
	// Exactly five minutes still fires.
	f.restart()
	f.arm("edge", "vu", automations.Node{Edge: "start"})
	wantRules(t, f.at(utc(24, 12, 5)), "edge")
}

func TestCalendarTriggerMovedFiresAtNewTime(t *testing.T) {
	f := newAutoFixture(t)
	f.events(f.fam,
		Object{Href: "a.ics", UID: "a", ICS: vevent("a", "Zahnarzt", "DTSTART:20261124T120000Z", "DTEND:20261124T130000Z")},
		Object{Href: "b.ics", UID: "b", ICS: vevent("b", "Sport", "DTSTART:20261124T150000Z", "DTEND:20261124T160000Z")})
	f.arm("r", "vu", automations.Node{Edge: "start", OffsetMin: -30})
	wantRules(t, f.at(utc(24, 11, 30)), "r")

	// a is moved after it fired, b before: each fires at its new time,
	// b never at its old one.
	f.events(f.fam,
		Object{Href: "a.ics", UID: "a", ICS: vevent("a", "Zahnarzt", "DTSTART:20261124T140000Z", "DTEND:20261124T150000Z", "SEQUENCE:1")},
		Object{Href: "b.ics", UID: "b", ICS: vevent("b", "Sport", "DTSTART:20261124T170000Z", "DTEND:20261124T180000Z", "SEQUENCE:1")})
	if fs := f.at(utc(24, 11, 31)); len(fs) != 0 {
		t.Fatalf("fired: %+v", fs)
	}
	fs := f.at(utc(24, 13, 30))
	wantRules(t, fs, "r")
	if fs[0].info.Detail["occ_key"] != "a" {
		t.Fatalf("fire %+v", fs[0])
	}
	if fs := f.at(utc(24, 14, 30)); len(fs) != 0 {
		t.Fatalf("b fired at its old time: %+v", fs)
	}
	fs = f.at(utc(24, 16, 30))
	wantRules(t, fs, "r")
	if fs[0].info.Detail["occ_key"] != "b" {
		t.Fatalf("fire %+v", fs[0])
	}

	// The offset is edited (re-armed): the new fire time fires.
	f.events(f.fam, Object{Href: "c.ics", UID: "c", ICS: vevent("c", "Kino", "DTSTART:20261124T200000Z", "DTEND:20261124T210000Z")})
	stop := f.arm("o", "vu", automations.Node{Edge: "start", OffsetMin: -60})
	wantRules(t, f.at(utc(24, 19, 0)), "o")
	stop()
	f.arm("o", "vu", automations.Node{Edge: "start", OffsetMin: -10})
	wantRules(t, f.at(utc(24, 19, 30)), "r")
	wantRules(t, f.at(utc(24, 19, 50)), "o")
}

func TestCalendarTriggerCancelledDropped(t *testing.T) {
	f := newAutoFixture(t)
	f.events(f.fam,
		Object{Href: "a.ics", UID: "a", ICS: vevent("a", "Zahnarzt", "DTSTART:20261124T120000Z", "DTEND:20261124T130000Z")},
		Object{Href: "b.ics", UID: "b", ICS: vevent("b", "Sport", "DTSTART:20261124T150000Z", "DTEND:20261124T160000Z")})
	f.arm("r", "vu", automations.Node{Edge: "start"})
	if next, err := f.auto.checkDue(f.ctx); err != nil || !next.Equal(utc(24, 11, 0)) {
		t.Fatalf("next %v %v", next, err)
	}
	// a is cancelled, b deleted on the server before their fire times.
	f.events(f.fam, Object{Href: "a.ics", UID: "a", ICS: vevent("a", "Zahnarzt", "DTSTART:20261124T120000Z", "DTEND:20261124T130000Z", "STATUS:CANCELLED")})
	if fs := f.at(utc(24, 12, 0)); len(fs) != 0 {
		t.Fatalf("cancelled event fired: %+v", fs)
	}
	if fs := f.at(utc(24, 15, 0)); len(fs) != 0 {
		t.Fatalf("deleted event fired: %+v", fs)
	}
	if n := f.logRows("r"); n != 0 {
		t.Fatalf("%d log rows", n)
	}
}

func TestCalendarTriggerPrivateMatchNeedsEdit(t *testing.T) {
	f := newAutoFixture(t)
	f.events(f.fam, Object{Href: "p.ics", UID: "p", ICS: vevent("p", "Arzt Therapie", "DTSTART:20261124T120000Z",
		"DTEND:20261124T130000Z", "LOCATION:Praxis", "CLASS:PRIVATE")})
	f.arm("view-match", "vu", automations.Node{Edge: "start", Match: "arzt"})
	f.arm("view-other", "vu", automations.Node{Edge: "start", Match: "kino"})
	f.arm("view-all", "vu", automations.Node{Edge: "start"})
	f.arm("edit-match", "eu", automations.Node{Edge: "start", Match: "arzt"})
	f.arm("admin-match", "admin", automations.Node{Edge: "start", Match: "therapie"})
	f.arm("none", "nu", automations.Node{Edge: "start"})
	fs := f.at(utc(24, 12, 0))
	wantRules(t, fs, "view-all", "edit-match", "admin-match")
	for _, x := range fs {
		switch x.rule {
		case "view-all":
			// Below edit: time yes, title and location no.
			wantVars(t, x, map[string]any{"title": "", "location": "", "calendar": "Familie", "start": "2026-11-24T12:00:00Z"})
		default:
			wantVars(t, x, map[string]any{"title": "Arzt Therapie", "location": "Praxis"})
		}
	}
	if n := f.logRows("view-match"); n != 0 {
		t.Fatalf("%d log rows for a private event the owner cannot read", n)
	}
}

func TestCalendarTriggerOwnerLostView(t *testing.T) {
	f := newAutoFixture(t)
	other := f.calendar("Arbeit")
	f.setAccess(other, AccessEntry{UserID: "vu", Level: LevelView})
	f.events(f.fam, Object{Href: "a.ics", UID: "a", ICS: vevent("a", "Zahnarzt", "DTSTART:20261124T120000Z", "DTEND:20261124T130000Z")})
	f.events(other, Object{Href: "b.ics", UID: "b", ICS: vevent("b", "Meeting", "DTSTART:20261124T120000Z", "DTEND:20261124T130000Z")})
	f.arm("listed", "vu", automations.Node{Edge: "start", CalendarIDs: []string{f.fam.ID}})
	f.arm("all", "vu", automations.Node{Edge: "start"})
	if next, err := f.auto.checkDue(f.ctx); err != nil || !next.Equal(utc(24, 11, 0)) {
		t.Fatalf("next %v %v", next, err)
	}
	// vu loses view on Familie before the fire time: no fire, no log row
	// for its event; the other calendar still counts for "all".
	f.setAccess(f.fam)
	fs := f.at(utc(24, 12, 0))
	wantRules(t, fs, "all")
	if fs[0].info.Detail["calendar_id"] != other.ID {
		t.Fatalf("fire %+v", fs[0])
	}
	if n := f.logRows("listed"); n != 0 {
		t.Fatalf("%d log rows", n)
	}
	// A deleted or disabled owner has no rights either.
	f.users["vu"] = policy.Subject{UserID: "vu", Disabled: true}
	f.events(other, Object{Href: "c.ics", UID: "c", ICS: vevent("c", "Später", "DTSTART:20261124T140000Z", "DTEND:20261124T150000Z")})
	if fs := f.at(utc(24, 14, 0)); len(fs) != 0 {
		t.Fatalf("disabled owner: %+v", fs)
	}
	delete(f.users, "vu")
	if fs := f.at(utc(24, 14, 1)); len(fs) != 0 {
		t.Fatalf("deleted owner: %+v", fs)
	}
	if n := f.logRows("all"); n != 1 {
		t.Fatalf("%d log rows, want 1", n)
	}
}

func TestCalendarActiveCondition(t *testing.T) {
	f := newAutoFixture(t)
	work := f.calendar("Arbeit") // nobody but admins
	f.events(f.fam,
		Object{Href: "u.ics", UID: "u", ICS: vevent("u", "Urlaub", "DTSTART;VALUE=DATE:20261124", "DTEND;VALUE=DATE:20261126")},
		Object{Href: "p.ics", UID: "p", ICS: vevent("p", "Arzt", "DTSTART:20261124T120000Z", "DTEND:20261124T130000Z", "CLASS:CONFIDENTIAL")})
	f.events(work, Object{Href: "m.ics", UID: "m", ICS: vevent("m", "Meeting", "DTSTART:20261124T090000Z", "DTEND:20261124T110000Z")})
	actor := func(id string) policy.Actor {
		return policy.Actor{Kind: policy.ActorUser, UserID: id, Subject: f.users[id]}
	}
	at := utc(24, 10, 0)
	for _, c := range []struct {
		owner  string
		calIDs []string
		match  string
		at     time.Time
		want   bool
		err    error
	}{
		{"vu", nil, "", at, true, nil},
		{"vu", nil, "URLAUB", at, true, nil},
		{"vu", nil, "meeting", at, false, nil}, // the work calendar is invisible to vu
		{"admin", nil, "meeting", at, true, nil},
		{"vu", []string{f.fam.ID}, "urlaub", at, true, nil},
		{"vu", []string{f.fam.ID}, "kino", at, false, nil},
		{"vu", []string{work.ID}, "", at, false, automations.ErrCalendarNoRight},
		{"vu", []string{f.fam.ID, "ghost"}, "", at, false, automations.ErrCalendarMissing},
		{"admin", []string{work.ID}, "meeting", utc(24, 11, 0), false, nil}, // end is exclusive
		{"vu", []string{f.fam.ID}, "", utc(26, 0, 0), false, nil},           // after the all-day event
		// The private event at 12:00: matches only without match below edit.
		{"vu", nil, "arzt", utc(24, 12, 30), false, nil},
		{"eu", nil, "arzt", utc(24, 12, 30), true, nil},
		{"nu", nil, "", at, false, nil},
	} {
		got, err := f.auto.CalendarActive(f.ctx, actor(c.owner), c.calIDs, c.match, c.at)
		if got != c.want || !errors.Is(err, c.err) {
			t.Errorf("%+v: %v %v", c, got, err)
		}
	}
	// vu without match during the private event: true (the "Urlaub" one
	// runs as well, so check with the private one alone).
	f.events(f.fam, Object{Href: "p.ics", UID: "p", ICS: vevent("p", "Arzt", "DTSTART:20261124T120000Z", "DTEND:20261124T130000Z", "CLASS:CONFIDENTIAL")})
	if got, err := f.auto.CalendarActive(f.ctx, actor("vu"), nil, "", utc(24, 12, 30)); err != nil || !got {
		t.Fatalf("private without match: %v %v", got, err)
	}
	if got, err := f.auto.CalendarActive(f.ctx, actor("vu"), nil, "arzt", utc(24, 12, 30)); err != nil || got {
		t.Fatalf("private with match below edit: %v %v", got, err)
	}
}

func TestCalendarAllows(t *testing.T) {
	f := newAutoFixture(t)
	for _, c := range []struct {
		user, cal       string
		exists, allowed bool
	}{
		{"vu", f.fam.ID, true, true},
		{"eu", f.fam.ID, true, true},
		{"nu", f.fam.ID, true, false},
		{"admin", f.fam.ID, true, true},
		{"ghost", f.fam.ID, true, false},
		{"vu", "nope", false, false},
	} {
		exists, allowed, err := f.auto.CalendarAllows(f.ctx, c.user, c.cal)
		if err != nil || exists != c.exists || allowed != c.allowed {
			t.Errorf("%+v: %v %v %v", c, exists, allowed, err)
		}
	}
	if _, ok := f.auto.Arm(automations.Automation{ID: "r"}, 0, automations.Node{Type: "task_due"}, func(automations.TriggerInfo) {}); ok {
		t.Fatal("armed a task trigger")
	}
	// A stopped watch does not fire.
	f.events(f.fam, Object{Href: "a.ics", UID: "a", ICS: vevent("a", "Zahnarzt", "DTSTART:20261124T120000Z", "DTEND:20261124T130000Z")})
	stop := f.arm("r", "vu", automations.Node{Edge: "start"})
	stop()
	if fs := f.at(utc(24, 12, 0)); len(fs) != 0 {
		t.Fatalf("stopped watch fired: %+v", fs)
	}
}
