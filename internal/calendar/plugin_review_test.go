package calendar

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"smarthome/internal/provider"
	"smarthome/internal/provider/providertest"
)

// A failing database must not look like "not a plugin calendar": Materialize
// would expand the (object-less) calendar and wipe its occurrences.
func TestMaterializeKeepsPluginOccurrencesOnDatabaseError(t *testing.T) {
	e := newPluginEnv(t)
	src, cals := e.source()
	if err := e.svc.SyncNow(e.ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	before := len(e.titles(admin))
	ctx, cancel := context.WithCancel(e.ctx)
	cancel()
	if err := e.st.Materialize(ctx, cals["Termine"].ID, time.UTC); err == nil {
		t.Fatal("a failing lookup was swallowed")
	}
	if got := len(e.titles(admin)); got != before || before == 0 {
		t.Fatalf("occurrences %d, want %d", got, before)
	}
	if plugin, err := e.st.isPluginCalendar(e.ctx, "missing"); err != nil || plugin {
		t.Fatalf("missing calendar: %v %v", plugin, err)
	}
}

// Two calendars may use the same key: the trigger log needs them apart.
func TestPluginKeysAreUniquePerCalendar(t *testing.T) {
	e := newPluginEnv(t)
	e.fake.Do("ts", func(p *providertest.Plugin) {
		p.Occs["c1"] = []provider.Occurrence{{Key: "same", Title: "a", Start: "2026-11-26", AllDay: true}}
		p.Occs["c2"] = []provider.Occurrence{{Key: "same", Title: "b", Start: "2026-11-26", AllDay: true}}
	})
	src, _ := e.source()
	if err := e.svc.SyncNow(e.ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	occs, _ := e.st.Occurrences(e.ctx, admin, time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), nil)
	if len(occs) != 2 || occs[0].Key == occs[1].Key {
		t.Fatalf("keys %+v", occs)
	}
}

// null instead of a list keeps what is stored and is its own error class.
func TestNullOccurrencesKeepTheStoredOnes(t *testing.T) {
	e := newPluginEnv(t)
	src, _ := e.source()
	if err := e.svc.SyncNow(e.ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	e.fake.Do("ts", func(p *providertest.Plugin) { p.Null["occurrences"] = true })
	var re *RemoteError
	if err := e.svc.SyncNow(e.ctx, src.ID); !errors.As(err, &re) || re.Class != ClassPluginError {
		t.Fatalf("null occurrences: %v", err)
	}
	if n := len(e.titles(admin)); n != 2 {
		t.Fatalf("%d occurrences left", n)
	}
	e.fake.Do("ts", func(p *providertest.Plugin) { p.Null["calendars"] = true })
	if _, err := e.svc.DiscoverPlugin(e.ctx, "ts"); !errors.As(err, &re) || re.Class != ClassPluginError {
		t.Fatalf("null calendars: %v", err)
	}
}

func TestDiscoverPluginCaps(t *testing.T) {
	e := newPluginEnv(t)
	e.fake.Do("ts", func(p *providertest.Plugin) {
		p.Calendars = nil
		for i := 0; i < maxPluginCalendars+50; i++ {
			p.Calendars = append(p.Calendars, provider.CalendarInfo{ID: fmt.Sprintf("c%04d", i), Name: fmt.Sprintf("%0300d", i)})
		}
	})
	got, err := e.svc.DiscoverPlugin(e.ctx, "ts")
	if err != nil || len(got) != maxPluginCalendars {
		t.Fatalf("%d calendars, %v", len(got), err)
	}
	if n := len([]rune(got[0].Name)); n > MaxCalNameLen {
		t.Fatalf("name of %d characters", n)
	}
}

// A flood of ResyncSoon is one sync per pause, not one per call.
func TestResyncSoonHasAMinimumPause(t *testing.T) {
	e := newPluginEnv(t)
	src, _ := e.source()
	var wg sync.WaitGroup
	start := func() time.Time { return e.svc.startDue(e.ctx, e.clock.Now(), &wg, func() {}) }

	e.svc.ResyncSoon(src.ID)
	start() // syncs
	wg.Wait()
	calls := e.fake.Count("calendar/occurrences")
	if calls == 0 {
		t.Fatal("the first request did not sync")
	}
	for i := 0; i < 100; i++ {
		e.svc.ResyncSoon(src.ID)
		start()
	}
	wg.Wait()
	if n := e.fake.Count("calendar/occurrences"); n != calls {
		t.Fatalf("%d more syncs within the pause", (n-calls)/2)
	}
	// After the pause the request is served, once.
	e.clock.Set(e.clock.Now().Add(forcedPause + time.Second))
	start()
	wg.Wait()
	if n := e.fake.Count("calendar/occurrences"); n <= calls {
		t.Fatal("the held-back request was dropped")
	}
	calls = e.fake.Count("calendar/occurrences")
	start()
	wg.Wait()
	if n := e.fake.Count("calendar/occurrences"); n != calls {
		t.Fatal("the request was served twice")
	}
}
