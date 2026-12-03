package calendar

import (
	"errors"
	"strings"
	"testing"
	"time"

	"smarthome/internal/calendar/ical"
	"smarthome/internal/policy"
	"smarthome/internal/provider"
	"smarthome/internal/provider/providertest"
)

// writablePluginEnv: like newPluginEnv, but the plugin reports c1 as writable
// (c2 stays read-only); the source is added and synced.
func writablePluginEnv(t *testing.T) (*pluginEnv, Source, map[string]Calendar) {
	t.Helper()
	e := newPluginEnv(t)
	e.fake.Do("ts", func(p *providertest.Plugin) { p.Calendars[0].Writable = true })
	src, cals := e.source()
	if err := e.svc.SyncNow(e.ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	return e, src, cals
}

func (e *pluginEnv) occ(calendar, uid string) (provider.Occurrence, bool) {
	var out provider.Occurrence
	var found bool
	e.fake.Do("ts", func(p *providertest.Plugin) {
		for _, o := range p.Occs[calendar] {
			if o.UID == uid {
				out, found = o, true
			}
		}
	})
	return out, found
}

func TestPluginWritableFlagFollowsThePlugin(t *testing.T) {
	e, src, cals := writablePluginEnv(t)
	if !cals["Termine"].Writable || cals["Müll"].Writable {
		t.Fatalf("writable flags: %+v", cals)
	}
	// A request cannot make a calendar writable that the plugin does not.
	got, err := e.svc.DiscoveredPluginCalendars(e.ctx, "ts", []RemoteCalendar{{RemoteURL: "c2", Writable: true}})
	if err != nil || got[0].Writable {
		t.Fatalf("discovered: %+v %v", got, err)
	}
	// The sync adopts a change of the plugin's report in both directions.
	e.fake.Do("ts", func(p *providertest.Plugin) { p.Calendars[0].Writable = false; p.Calendars[1].Writable = true })
	if err := e.svc.SyncNow(e.ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	cs, _ := e.st.ListCalendars(e.ctx, src.ID)
	for _, c := range cs {
		if c.Writable != (c.Name == "Müll") {
			t.Errorf("after the plugin changed: %s writable=%v", c.Name, c.Writable)
		}
	}
	// A plugin that cannot be asked keeps the stored flags.
	e.fake.Do("ts", func(p *providertest.Plugin) { p.Fail["calendars"] = "boom" })
	_ = e.svc.SyncNow(e.ctx, src.ID)
	cs, _ = e.st.ListCalendars(e.ctx, src.ID)
	for _, c := range cs {
		if c.Writable != (c.Name == "Müll") {
			t.Errorf("failing plugin: %s writable=%v", c.Name, c.Writable)
		}
	}
}

func TestPluginEventsAreEditable(t *testing.T) {
	e, _, cals := writablePluginEnv(t)
	occs, _ := e.st.Occurrences(e.ctx, admin, time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), nil)
	if len(occs) != 2 || !occs[0].Editable || occs[1].Editable { // the recurring one is not
		t.Fatalf("editable flags: %+v", occs)
	}
	_ = cals
}

func TestPluginCreateEvent(t *testing.T) {
	e, _, cals := writablePluginEnv(t)
	start := time.Date(2026, 11, 25, 9, 0, 0, 0, time.UTC)
	uid, err := e.svc.CreateEvent(e.ctx, admin, cals["Termine"].ID, ical.NewEvent{Title: "  Treffen ", Location: "Café",
		Description: "Notiz", Start: start, End: start.Add(90 * time.Minute)})
	if err != nil || uid == "" {
		t.Fatalf("create: %q %v", uid, err)
	}
	o, ok := e.occ("c1", uid)
	if !ok || o.Title != "Treffen" || o.Location != "Café" || o.Description != "Notiz" || o.AllDay ||
		o.Start != "2026-11-25T09:00:00Z" || o.End != "2026-11-25T10:30:00Z" {
		t.Fatalf("event in the source: %+v", o)
	}
	// Synced right away: the copy shows it.
	if got := e.titles(admin); len(got) != 3 {
		t.Fatalf("after create: %v", got)
	}

	// All-day: End is the last day (inclusive); the plugin gets dates, End exclusive.
	day := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	uid, err = e.svc.CreateEvent(e.ctx, admin, cals["Termine"].ID, ical.NewEvent{Title: "Ausflug", AllDay: true, Start: day, End: day.AddDate(0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	if o, _ := e.occ("c1", uid); !o.AllDay || o.Start != "2026-11-27" || o.End != "2026-11-29" {
		t.Fatalf("all-day event in the source: %+v", o)
	}

	for name, ne := range map[string]ical.NewEvent{
		"empty title":  {Title: " ", Start: start, End: start.Add(time.Hour)},
		"end at start": {Title: "a", Start: start, End: start},
		"long text":    {Title: "a", Description: strings.Repeat("x", 4001), Start: start, End: start.Add(time.Hour)},
	} {
		if _, err := e.svc.CreateEvent(e.ctx, admin, cals["Termine"].ID, ne); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if n := e.fake.Count("calendar/create_event"); n != 2 {
		t.Fatalf("%d create requests (refused ones must not reach the plugin)", n)
	}

	// A calendar the plugin reports read-only.
	if _, err := e.svc.CreateEvent(e.ctx, admin, cals["Müll"].ID, ical.NewEvent{Title: "x", Start: start, End: start.Add(time.Hour)}); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("read-only plugin calendar: %v", err)
	}
}

func TestPluginUpdateAndDeleteEvent(t *testing.T) {
	e, _, cals := writablePluginEnv(t)
	cal := cals["Termine"].ID

	if err := e.svc.UpdateEvent(e.ctx, admin, cal, "e1", ical.EventPatch{Title: strp("Zahnarzt neu"), Location: strp("")}); err != nil {
		t.Fatal(err)
	}
	if o, _ := e.occ("c1", "e1"); o.Title != "Zahnarzt neu" || o.Location != "" || o.Start != "2026-11-24T12:00:00Z" {
		t.Fatalf("after a text update: %+v", o)
	}
	if got := e.titles(admin); got[0] != "Zahnarzt neu" {
		t.Fatalf("copy after update: %v", got)
	}

	// A time change carries start, end and all_day of the resulting event.
	end := time.Date(2026, 11, 24, 14, 0, 0, 0, time.UTC)
	if err := e.svc.UpdateEvent(e.ctx, admin, cal, "e1", ical.EventPatch{End: &end}); err != nil {
		t.Fatal(err)
	}
	if o, _ := e.occ("c1", "e1"); o.Start != "2026-11-24T12:00:00Z" || o.End != "2026-11-24T14:00:00Z" || o.AllDay {
		t.Fatalf("after an end change: %+v", o)
	}
	// Timed to all-day needs both times; then the plugin gets dates.
	allDay := true
	day := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)
	if err := e.svc.UpdateEvent(e.ctx, admin, cal, "e1", ical.EventPatch{AllDay: &allDay, Start: &day}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("all_day without end: %v", err)
	}
	if err := e.svc.UpdateEvent(e.ctx, admin, cal, "e1", ical.EventPatch{AllDay: &allDay, Start: &day, End: &day}); err != nil {
		t.Fatal(err)
	}
	if o, _ := e.occ("c1", "e1"); !o.AllDay || o.Start != "2026-11-24" || o.End != "2026-11-25" {
		t.Fatalf("after switching to all-day: %+v", o)
	}
	bad := day.Add(-24 * time.Hour)
	if err := e.svc.UpdateEvent(e.ctx, admin, cal, "e1", ical.EventPatch{End: &bad}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("end before start: %v", err)
	}
	if ad, err := e.svc.EventAllDay(e.ctx, admin, cal, "e1"); err != nil || !ad {
		t.Fatalf("EventAllDay: %v %v", ad, err)
	}

	// Recurring events and unknown ones are not written (and not asked for).
	before := e.fake.Count("calendar/update_event")
	if err := e.svc.UpdateEvent(e.ctx, admin, cal, "e2", ical.EventPatch{Title: strp("x")}); !errors.Is(err, ErrRecurring) {
		t.Fatalf("recurring: %v", err)
	}
	if err := e.svc.DeleteEvent(e.ctx, admin, cal, "e2"); !errors.Is(err, ErrRecurring) {
		t.Fatalf("delete recurring: %v", err)
	}
	if err := e.svc.UpdateEvent(e.ctx, admin, cal, "nope", ical.EventPatch{Title: strp("x")}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	if e.fake.Count("calendar/update_event") != before || e.fake.Count("calendar/delete_event") != 0 {
		t.Fatal("refused writes reached the plugin")
	}

	if err := e.svc.DeleteEvent(e.ctx, admin, cal, "e1"); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.occ("c1", "e1"); ok {
		t.Fatal("event still in the source")
	}
	if got := e.titles(admin); len(got) != 1 || got[0] != "Urlaub" {
		t.Fatalf("copy after delete: %v", got)
	}
}

func TestPluginWriteErrors(t *testing.T) {
	e, _, cals := writablePluginEnv(t)
	cal := cals["Termine"].ID
	patch := ical.EventPatch{Title: strp("x")}
	start := time.Date(2026, 11, 25, 9, 0, 0, 0, time.UTC)
	create := func() error {
		_, err := e.svc.CreateEvent(e.ctx, admin, cal, ical.NewEvent{Title: "a", Start: start, End: start.Add(time.Hour)})
		return err
	}
	update := func() error { return e.svc.UpdateEvent(e.ctx, admin, cal, "e1", patch) }
	del := func() error { return e.svc.DeleteEvent(e.ctx, admin, cal, "e1") }
	for _, c := range []struct {
		op   string
		call func() error
	}{{"create_event", create}, {"update_event", update}, {"delete_event", del}} {
		for code, want := range map[string]error{"conflict": ErrConflict, "not_found": ErrConflict, "read_only": ErrReadOnly,
			"recurring": ErrRecurring, "unsupported": ErrReadOnly} {
			e.fake.Do("ts", func(p *providertest.Plugin) { p.Fail[c.op] = code })
			if err := c.call(); !errors.Is(err, want) {
				t.Errorf("%s with %q: %v, want %v", c.op, code, err, want)
			}
		}
		var re *RemoteError
		e.fake.Do("ts", func(p *providertest.Plugin) { p.Fail[c.op] = "boom" })
		if err := c.call(); !errors.As(err, &re) || re.Class != ClassPluginError {
			t.Errorf("%s failing plugin: %v", c.op, err)
		}
		e.fake.Do("ts", func(p *providertest.Plugin) { delete(p.Fail, c.op); p.Down = true })
		if err := c.call(); !errors.As(err, &re) || re.Class != ClassPluginUnavailable {
			t.Errorf("%s plugin down: %v", c.op, err)
		}
		e.fake.Do("ts", func(p *providertest.Plugin) { p.Down = false })
	}
	// A conflict syncs the calendar (the newer state shows up).
	e.fake.Do("ts", func(p *providertest.Plugin) {
		p.Fail["update_event"] = "conflict"
		p.Occs["c1"][0].Title = "Vom anderen geändert"
	})
	if err := update(); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if got := e.titles(admin); got[0] != "Vom anderen geändert" {
		t.Fatalf("copy after a conflict: %v", got)
	}
}

func TestPluginWriteNeedsEdit(t *testing.T) {
	e, _, cals := writablePluginEnv(t)
	cal := cals["Termine"].ID
	e.user("viewer")
	e.user("editor")
	if err := e.st.SetAccess(e.ctx, cal, []AccessEntry{{UserID: "viewer", Level: LevelView}, {UserID: "editor", Level: LevelEdit}}); err != nil {
		t.Fatal(err)
	}
	viewer, editor, stranger := policy.Subject{UserID: "viewer"}, policy.Subject{UserID: "editor"}, policy.Subject{UserID: "nobody"}
	start := time.Date(2026, 11, 25, 9, 0, 0, 0, time.UTC)
	ne := ical.NewEvent{Title: "Neu", Start: start, End: start.Add(time.Hour)}
	if _, err := e.svc.CreateEvent(e.ctx, viewer, cal, ne); !errors.Is(err, ErrForbidden) {
		t.Fatalf("viewer create: %v", err)
	}
	if err := e.svc.UpdateEvent(e.ctx, viewer, cal, "e1", ical.EventPatch{Title: strp("y")}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("viewer update: %v", err)
	}
	if err := e.svc.DeleteEvent(e.ctx, viewer, cal, "e1"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("viewer delete: %v", err)
	}
	if _, err := e.svc.CreateEvent(e.ctx, stranger, cal, ne); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stranger create: %v", err)
	}
	if n := e.fake.Count("calendar/create_event") + e.fake.Count("calendar/update_event") + e.fake.Count("calendar/delete_event"); n != 0 {
		t.Fatalf("%d refused writes reached the plugin", n)
	}
	if _, err := e.svc.CreateEvent(e.ctx, editor, cal, ne); err != nil {
		t.Fatalf("editor create: %v", err)
	}
}
