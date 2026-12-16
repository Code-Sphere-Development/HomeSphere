package calendar

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"smarthome/internal/automations"
	"smarthome/internal/calendar/ical"
	"smarthome/internal/events"
	"smarthome/internal/policy"
	"smarthome/internal/provider"
	"smarthome/internal/provider/providertest"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

// pluginEnv: plugin "ts" provides the calendars c1 ("Termine") and c2
// ("Müll"); c1 has the timed event e1 and the all-day event e2.
type pluginEnv struct {
	*svcEnv
	fake *providertest.Fake
}

func newPluginEnv(t *testing.T) *pluginEnv {
	e := &pluginEnv{svcEnv: newSvcEnv(t, nil), fake: providertest.New()}
	e.fake.Add("ts", "TasksSphere", provider.KindCalendar, provider.KindTasks)
	e.fake.Add("tasksonly", "Nur Aufgaben", provider.KindTasks)
	e.fake.Do("ts", func(p *providertest.Plugin) {
		p.Calendars = []provider.CalendarInfo{{ID: "c1", Name: "Termine", Color: "#336699"}, {ID: "c2", Name: "Müll"}}
		p.Occs["c1"] = []provider.Occurrence{
			{Key: "e1", UID: "e1", Title: "Zahnarzt", Location: "Praxis", Start: "2026-11-24T12:00:00Z", End: "2026-11-24T13:00:00Z"},
			{Key: "e2", UID: "e2", Title: "Urlaub", Start: "2026-11-26", End: "2026-11-28", AllDay: true, Recurring: true},
		}
		p.Occs["c2"] = []provider.Occurrence{}
	})
	e.svc.UseProvider(e.fake)
	return e
}

// source adds the plugin source with the calendars c1 and c2 and returns
// its calendars by name.
func (e *pluginEnv) source() (Source, map[string]Calendar) {
	e.t.Helper()
	want, err := e.svc.DiscoveredPluginCalendars(e.ctx, "ts", []RemoteCalendar{{RemoteURL: "c1"}, {RemoteURL: "c2"}})
	if err != nil {
		e.t.Fatal(err)
	}
	src, err := e.st.CreateSource(e.ctx, Source{Kind: KindPlugin, Name: "TasksSphere", PluginID: "ts"}, nil, want)
	if err != nil {
		e.t.Fatal(err)
	}
	cals, err := e.st.ListCalendars(e.ctx, src.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	out := map[string]Calendar{}
	for _, c := range cals {
		out[c.Name] = c
	}
	return src, out
}

func (e *pluginEnv) titles(sub policy.Subject) []string {
	e.t.Helper()
	occs, err := e.st.Occurrences(e.ctx, sub, time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), nil)
	if err != nil {
		e.t.Fatal(err)
	}
	var out []string
	for _, o := range occs {
		out = append(out, o.Title)
	}
	return out
}

func TestPluginSourceDiscovery(t *testing.T) {
	e := newPluginEnv(t)
	got, err := e.svc.DiscoverPlugin(e.ctx, "ts")
	if err != nil || len(got) != 2 || got[0].Name != "Müll" || got[1].RemoteURL != "c1" || got[1].Color != "#336699" || got[1].Writable {
		t.Fatalf("discover (by name): %+v, %v", got, err)
	}
	if _, err := e.svc.DiscoverPlugin(e.ctx, "tasksonly"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("plugin without calendars: %v", err)
	}
	if _, err := e.svc.DiscoverPlugin(e.ctx, "nope"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown plugin: %v", err)
	}
	if _, err := e.svc.DiscoveredPluginCalendars(e.ctx, "ts", []RemoteCalendar{{RemoteURL: "zz"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a calendar the plugin does not list: %v", err)
	}
	e.fake.Do("ts", func(p *providertest.Plugin) { p.Down = true })
	var re *RemoteError
	if _, err := e.svc.DiscoverPlugin(e.ctx, "ts"); !errors.As(err, &re) || re.Class != ClassPluginUnavailable {
		t.Fatalf("unreachable plugin: %v", err)
	}
	e.fake.Do("ts", func(p *providertest.Plugin) { p.Down = false; p.Fail["calendars"] = "boom" })
	if _, err := e.svc.DiscoverPlugin(e.ctx, "ts"); !errors.As(err, &re) || re.Class != ClassPluginError {
		t.Fatalf("failing plugin: %v", err)
	}
	if p := e.svc.Plugins(e.ctx); len(p) != 1 || p[0].ID != "ts" {
		t.Fatalf("plugins %+v", p)
	}
}

func TestCreatePluginSource(t *testing.T) {
	e := newPluginEnv(t)
	cals := []RemoteCalendar{{RemoteURL: "c1", Name: "Termine", Writable: true}}
	for name, src := range map[string]Source{
		"no plugin id":  {Kind: KindPlugin, Name: "x"},
		"bad plugin id": {Kind: KindPlugin, Name: "x", PluginID: "Bad Id"},
		"url":           {Kind: KindPlugin, Name: "x", PluginID: "ts", URL: "https://example.org"},
		"username":      {Kind: KindPlugin, Name: "x", PluginID: "ts", Username: "u"},
	} {
		if _, err := e.st.CreateSource(e.ctx, src, nil, cals); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := e.st.CreateSource(e.ctx, Source{Kind: KindPlugin, Name: "x", PluginID: "ts"}, nil, nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("no calendars: %v", err)
	}
	pass := "secret"
	src, err := e.st.CreateSource(e.ctx, Source{Kind: KindPlugin, Name: "x", PluginID: "ts"}, &pass, cals)
	if err != nil {
		t.Fatal(err)
	}
	if src.Kind != KindPlugin || src.PluginID != "ts" || src.URL != "" || src.HasSecret || src.IntervalMin != DefaultPluginIntervalMin {
		t.Fatalf("source %+v", src)
	}
	cs, _ := e.st.ListCalendars(e.ctx, src.ID)
	if len(cs) != 1 || !cs[0].Writable || cs[0].RemoteURL != "c1" {
		t.Fatalf("calendar %+v (the writable flag is kept as given)", cs)
	}
	// A plugin source has no address, account or password to change.
	for _, p := range []SourcePatch{{URL: pw("https://example.org")}, {Username: pw("u")}, {Password: pw("p")}} {
		if _, err := e.st.UpdateSource(e.ctx, src.ID, p); !errors.Is(err, ErrInvalid) {
			t.Errorf("patch %+v: %v", p, err)
		}
	}
	if s, err := e.st.UpdateSource(e.ctx, src.ID, SourcePatch{Name: pw("Neu"), IntervalMin: func() *int { n := 10; return &n }()}); err != nil || s.Name != "Neu" || s.IntervalMin != 10 {
		t.Fatalf("rename: %+v %v", s, err)
	}
}

func TestPluginSyncWritesOccurrences(t *testing.T) {
	e := newPluginEnv(t)
	src, cals := e.source()
	ch, cancel := e.bus.Subscribe(8, events.KindCalendarsChanged)
	defer cancel()

	if err := e.svc.SyncNow(e.ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	if got := e.titles(admin); len(got) != 2 || got[0] != "Zahnarzt" || got[1] != "Urlaub" {
		t.Fatalf("occurrences %v", got)
	}
	occs, _ := e.st.Occurrences(e.ctx, admin, time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), nil)
	z, u := occs[0], occs[1]
	if z.Key != cals["Termine"].ID+"/e1" || z.CalendarID != cals["Termine"].ID || z.Location != "Praxis" || z.Color != "#336699" || z.Editable ||
		!z.Start.Equal(time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)) || z.Recurring {
		t.Fatalf("timed occurrence %+v", z)
	}
	if !u.AllDay || !u.Recurring || !u.Start.Equal(time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)) ||
		!u.End.Equal(time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)) || u.Editable {
		t.Fatalf("all-day occurrence %+v", u)
	}
	if got, _ := e.st.GetSource(e.ctx, src.ID); got.LastError != "" || got.LastSyncAt == nil {
		t.Fatalf("source %+v", got)
	}
	if ev := recv(t, ch); len(ev.Payload.(ChangedEvent).CalendarIDs) != 1 {
		t.Fatalf("changed %+v", ev.Payload)
	}

	// Unchanged: no announcement. Changed in the source: replaced.
	if err := e.svc.SyncNow(e.ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-ch:
		t.Fatalf("announced without a change: %+v", ev)
	case <-time.After(50 * time.Millisecond):
	}
	e.fake.Do("ts", func(p *providertest.Plugin) {
		p.Occs["c1"] = p.Occs["c1"][1:]
		p.Occs["c2"] = []provider.Occurrence{{Key: "m1", Title: "Papier", Start: "2026-11-30", AllDay: true}}
	})
	if err := e.svc.SyncNow(e.ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	if got := e.titles(admin); len(got) != 2 || got[0] != "Urlaub" || got[1] != "Papier" {
		t.Fatalf("after the source changed: %v", got)
	}
	if ev := recv(t, ch); len(ev.Payload.(ChangedEvent).CalendarIDs) != 2 {
		t.Fatalf("changed %+v", ev.Payload)
	}
	// The daily re-expansion must not wipe occurrences that have no objects.
	if err := e.svc.Rematerialize(e.ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.titles(admin); len(got) != 2 {
		t.Fatalf("after re-expansion: %v", got)
	}
	if n := e.fake.Count("calendar/occurrences"); n != 6 {
		t.Fatalf("occurrences asked %d times, want 6 (2 calendars, 3 syncs)", n)
	}
}

func TestPluginCalendarRights(t *testing.T) {
	e := newPluginEnv(t)
	src, cals := e.source()
	for _, id := range []string{"vu", "nu"} {
		e.user(id)
	}
	if err := e.st.SetAccess(e.ctx, cals["Termine"].ID, []AccessEntry{{UserID: "vu", Level: LevelView}}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SyncNow(e.ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	vu, nu := policy.Subject{UserID: "vu"}, policy.Subject{UserID: "nu"}
	if got := e.titles(vu); len(got) != 2 {
		t.Fatalf("vu sees %v", got)
	}
	if got := e.titles(nu); len(got) != 0 {
		t.Fatalf("nu sees %v", got)
	}
	if vis, _ := e.st.VisibleCalendars(e.ctx, nu); len(vis) != 0 {
		t.Fatalf("nu sees calendars %+v", vis)
	}
	if vis, _ := e.st.VisibleCalendars(e.ctx, vu); len(vis) != 1 || vis[0].Name != "Termine" {
		t.Fatalf("vu sees calendars %+v (the second calendar has no access entry)", vis)
	}
	// Asking for the hidden calendar by id shows nothing either.
	occs, err := e.st.Occurrences(e.ctx, vu, time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), []string{cals["Müll"].ID})
	if err != nil || len(occs) != 0 {
		t.Fatalf("hidden calendar by id: %+v %v", occs, err)
	}
}

func TestPluginGoneKeepsOccurrencesReadOnly(t *testing.T) {
	e := newPluginEnv(t)
	src, cals := e.source()
	if err := e.svc.SyncNow(e.ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	e.fake.Do("ts", func(p *providertest.Plugin) { p.Down = true })
	var re *RemoteError
	if err := e.svc.SyncNow(e.ctx, src.ID); !errors.As(err, &re) || re.Class != ClassPluginUnavailable {
		t.Fatalf("sync of a down plugin: %v", err)
	}
	got, _ := e.st.GetSource(e.ctx, src.ID)
	if got.LastError != ClassPluginUnavailable || got.LastSyncAt == nil {
		t.Fatalf("source %+v", got)
	}
	if titles := e.titles(admin); len(titles) != 2 {
		t.Fatalf("occurrences of an unreachable plugin are kept: %v", titles)
	}
	// Failing instead of down is its own class and keeps the occurrences.
	e.fake.Do("ts", func(p *providertest.Plugin) { p.Down = false; p.Fail["occurrences"] = "boom" })
	if err := e.svc.SyncNow(e.ctx, src.ID); !errors.As(err, &re) || re.Class != ClassPluginError {
		t.Fatalf("sync of a failing plugin: %v", err)
	}
	if titles := e.titles(admin); len(titles) != 2 {
		t.Fatalf("occurrences after a failing sync: %v", titles)
	}
	// Writing is refused: plugin calendars are read-only.
	if _, err := e.svc.CreateEvent(e.ctx, admin, cals["Termine"].ID, ical.NewEvent{Title: "x", Start: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC), End: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)}); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("create event: %v", err)
	}
	if err := e.svc.DeleteEvent(e.ctx, admin, cals["Termine"].ID, "e1"); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("delete event: %v", err)
	}
	// Removed altogether: still no panic, and the plugin is not asked.
	e.fake.Remove("ts")
	calls := len(e.fake.Calls())
	if err := e.svc.SyncNow(e.ctx, src.ID); !errors.As(err, &re) || re.Class != ClassPluginUnavailable || len(e.fake.Calls()) != calls {
		t.Fatalf("sync of a removed plugin: %v", err)
	}
	// Back: recovers.
	e.fake.Add("ts", "TasksSphere", provider.KindCalendar)
	e.fake.Do("ts", func(p *providertest.Plugin) {
		p.Occs["c1"] = []provider.Occurrence{{Key: "n1", Title: "Neu", Start: "2026-12-01", AllDay: true}}
		p.Occs["c2"] = nil
		p.Occs["c2"] = []provider.Occurrence{}
	})
	if err := e.svc.SyncNow(e.ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	if titles := e.titles(admin); len(titles) != 1 || titles[0] != "Neu" {
		t.Fatalf("after recovery: %v", titles)
	}
	if got, _ := e.st.GetSource(e.ctx, src.ID); got.LastError != "" {
		t.Fatalf("source %+v", got)
	}
}

func TestPluginCalendarEventTrigger(t *testing.T) {
	e := newPluginEnv(t)
	src, cals := e.source()
	e.user("vu")
	e.user("nu")
	if err := e.st.SetAccess(e.ctx, cals["Termine"].ID, []AccessEntry{{UserID: "vu", Level: LevelView}}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SyncNow(e.ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	auto := NewAutomations(e.st, nil, e.clock, func() *time.Location { return time.UTC })
	fires := make(chan calFire, 8)
	arm := func(id string) {
		_, ok := auto.Arm(automations.Automation{ID: id}, 0, automations.Node{Type: "calendar_event", Edge: "start"},
			func(info automations.TriggerInfo) { fires <- calFire{id, info} })
		if !ok {
			t.Fatal("not armed")
		}
	}
	arm("sees")
	e.clock.Set(time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC))
	if _, err := auto.checkDue(e.ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case x := <-fires:
		if x.rule != "sees" || x.info.Detail["occ_key"] != cals["Termine"].ID+"/e1" || x.info.Detail["calendar_id"] != cals["Termine"].ID {
			t.Fatalf("fire %+v", x)
		}
	case <-time.After(time.Second):
		t.Fatal("calendar_event did not fire for a plugin occurrence")
	}
	select {
	case x := <-fires:
		t.Fatalf("fired twice: %+v", x)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestWatchProvidersResyncsSources(t *testing.T) {
	e := newPluginEnv(t)
	src, _ := e.source()
	other, err := e.st.CreateSource(e.ctx, Source{Kind: KindPlugin, Name: "Zweite", PluginID: "ts"}, nil, []RemoteCalendar{{RemoteURL: "c2", Name: "x"}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(e.ctx)
	defer cancel()
	go e.svc.watchProviders(ctx)
	time.Sleep(50 * time.Millisecond)
	forced := func(id string) bool {
		e.svc.mu.Lock()
		defer e.svc.mu.Unlock()
		return e.svc.forced[id]
	}
	// Only the sources with the calendar are synced; other kinds are not for us.
	e.bus.Publish(events.Event{Kind: events.KindProviderChanged, Payload: provider.ChangedEvent{PluginID: "ts", Kind: provider.KindTasks}})
	e.bus.Publish(events.Event{Kind: events.KindProviderChanged, Payload: provider.ChangedEvent{PluginID: "ts", Kind: provider.KindCalendar, IDs: []string{"c2"}}})
	eventually(t, "second source resynced", func() bool { return forced(other.ID) })
	if !forced(src.ID) { // src has c1 and c2
		t.Fatal("the source holding c2 was not resynced")
	}
	e.svc.mu.Lock()
	delete(e.svc.forced, src.ID)
	delete(e.svc.forced, other.ID)
	e.svc.mu.Unlock()
	e.bus.Publish(events.Event{Kind: events.KindProviderChanged, Payload: provider.ChangedEvent{PluginID: "ts", Kind: provider.KindCalendar, IDs: []string{"zz"}}})
	time.Sleep(100 * time.Millisecond)
	if forced(src.ID) || forced(other.ID) {
		t.Fatal("resynced for a calendar of no source")
	}
}

func TestConvertOccurrences(t *testing.T) {
	berlin, _ := time.LoadLocation("Europe/Berlin")
	long := make([]rune, MaxTitleLen+10)
	for i := range long {
		long[i] = 'x'
	}
	from, to := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), time.Date(2027, 12, 31, 0, 0, 0, 0, time.UTC)
	rows := convertOccurrences("cal1", []provider.Occurrence{
		{Key: "b", Title: "naiv", Start: "2026-11-24T09:30:00", End: "2026-11-24T10:00"},
		{Key: "a", Title: "mit Zone", Start: "2026-11-24T09:30:00+01:00"},
		{Key: "c", Title: "ganztägig", Start: "2026-11-25", AllDay: true},
		{Key: "d", Title: "ganztägig mit Zeit", Start: "2026-11-25T15:00:00Z", End: "2026-11-25T16:00:00Z", AllDay: true},
		{Key: "e", Title: "Ende vor Anfang", Start: "2026-11-24T12:00:00", End: "2026-11-24T11:00:00"},
		{Key: "b", Title: "doppelt", Start: "2026-11-24T09:30:00"},
		{Key: "", Title: "ohne Schlüssel", Start: "2026-11-24"},
		{Key: "f", Title: "kaputt", Start: "morgen"},
		{Key: "g", Title: string(long), Start: "2026-11-30", UID: string(long)},
		{Key: "old", Title: "vorbei", Start: "2026-01-01T10:00:00Z", End: "2026-01-01T11:00:00Z"},
		{Key: "later", Title: "später", Start: "2028-01-01T10:00:00Z", End: "2028-01-01T11:00:00Z"},
		{Key: "long", Title: "ewig", Start: "2026-11-24T10:00:00Z", End: "2099-01-01T10:00:00Z"},
		{Key: "edge", Title: "reicht herein", Start: "2026-10-31T23:00:00Z", End: "2026-11-01T01:00:00Z"},
	}, berlin, from, to)
	if len(rows) != 8 {
		t.Fatalf("%d rows: %+v", len(rows), rows)
	}
	by := map[string]occRow{}
	for _, r := range rows {
		by[strings.TrimPrefix(r.key, "cal1/")] = r
	}
	if b := by["b"]; b.title != "naiv" || !b.start.Equal(time.Date(2026, 11, 24, 8, 30, 0, 0, time.UTC)) || !b.end.Equal(time.Date(2026, 11, 24, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("naive time is read in the platform zone: %+v", b)
	}
	if a := by["a"]; !a.start.Equal(time.Date(2026, 11, 24, 8, 30, 0, 0, time.UTC)) || !a.end.Equal(a.start) || a.uid != "a" {
		t.Fatalf("zone and defaults: %+v", a)
	}
	if c := by["c"]; !c.allDay || !c.start.Equal(time.Date(2026, 11, 24, 23, 0, 0, 0, time.UTC)) || !c.end.Equal(time.Date(2026, 11, 25, 23, 0, 0, 0, time.UTC)) {
		t.Fatalf("all-day at local midnight, one day: %+v", c)
	}
	if d := by["d"]; !d.start.Equal(time.Date(2026, 11, 24, 23, 0, 0, 0, time.UTC)) || !d.end.After(d.start) {
		t.Fatalf("all-day with times: %+v", d)
	}
	if e := by["e"]; !e.end.Equal(e.start) {
		t.Fatalf("end before start: %+v", e)
	}
	if g := by["g"]; len([]rune(g.title)) != MaxTitleLen || len([]rune(g.uid)) != maxUIDLen || g.key != "cal1/g" {
		t.Fatalf("title or uid not cut, key not prefixed: %d %d %q", len([]rune(g.title)), len([]rune(g.uid)), g.key)
	}
	if _, ok := by["old"]; ok {
		t.Fatal("an occurrence before the window is kept")
	}
	if _, ok := by["later"]; ok {
		t.Fatal("an occurrence after the window is kept")
	}
	if _, ok := by["edge"]; !ok {
		t.Fatal("an occurrence reaching into the window is dropped")
	}
	if l := by["long"]; l.end.Sub(l.start) != maxOccurrenceSpan {
		t.Fatalf("duration %v not cut", l.end.Sub(l.start))
	}
	// Sorted by start, then key.
	for i := 1; i < len(rows); i++ {
		if rows[i].start.Before(rows[i-1].start) {
			t.Fatalf("not sorted: %+v", rows)
		}
	}
}

// A plugin that reports an expired or refused sign-in (auth_failed) gets
// its own error class, in sync and in discovery; any other code stays
// plugin_error.
func TestPluginAuthFailedClass(t *testing.T) {
	e := newPluginEnv(t)
	src, _ := e.source()
	for code, want := range map[string]string{
		pluginsdk.CodeAuthFailed: ClassPluginAuth,
		"rate_limited":           ClassPluginError,
		"boom":                   ClassPluginError,
	} {
		e.fake.Do("ts", func(p *providertest.Plugin) { p.Fail["occurrences"] = code; p.Fail["calendars"] = code })
		var re *RemoteError
		if err := e.svc.SyncNow(e.ctx, src.ID); !errors.As(err, &re) || re.Class != want {
			t.Errorf("sync with %q: %v, want class %s", code, err, want)
		}
		if got, _ := e.st.GetSource(e.ctx, src.ID); got.LastError != want {
			t.Errorf("stored class with %q: %q, want %s", code, got.LastError, want)
		}
		if _, err := e.svc.DiscoverPlugin(e.ctx, "ts"); !errors.As(err, &re) || re.Class != want {
			t.Errorf("discover with %q: %v, want class %s", code, err, want)
		}
	}
	// Wrapped errors are found, too.
	if got := pluginClass(fmt.Errorf("x: %w", &provider.Error{PluginID: "ts", Code: pluginsdk.CodeAuthFailed})); got != ClassPluginAuth {
		t.Errorf("wrapped: %s", got)
	}
}
