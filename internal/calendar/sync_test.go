package calendar

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"smarthome/internal/automations"
	"smarthome/internal/calendar/caldav"
	"smarthome/internal/calendar/caldavtest"
	"smarthome/internal/calendar/ical"
	"smarthome/internal/events"
	"smarthome/internal/policy"
	"smarthome/internal/secrets"
	"smarthome/internal/store"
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

// nextTimer returns the earliest armed timer (nil: none).
func (c *testClock) nextTimer() *testTimer {
	c.mu.Lock()
	defer c.mu.Unlock()
	var next *testTimer
	for _, t := range c.timers {
		t.mu.Lock()
		if !t.stopped && (next == nil || t.at.Before(next.at)) {
			next = t
		}
		t.mu.Unlock()
	}
	return next
}

// step moves the clock to target, firing each timer at its time and
// waiting for the service to arm the next one in between.
func (c *testClock) step(t *testing.T, target time.Time) {
	t.Helper()
	for {
		deadline := time.Now().Add(5 * time.Second)
		var next *testTimer
		for next = c.nextTimer(); next == nil; next = c.nextTimer() {
			if time.Now().After(deadline) {
				t.Fatal("no timer armed")
			}
			time.Sleep(time.Millisecond)
		}
		if next.at.After(target) {
			c.Set(target)
			return
		}
		next.Stop()
		c.Set(next.at)
		next.f()
	}
}

// recv waits for one bus event.
func recv(t *testing.T, ch <-chan events.Event) events.Event {
	t.Helper()
	select {
	case ev := <-ch:
		return ev
	case <-time.After(5 * time.Second):
		t.Fatal("no event published")
		return events.Event{}
	}
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

const (
	davUser = "anna"
	davPass = "geheim"
)

type svcEnv struct {
	*fixture
	clock *testClock
	bus   *events.Bus
	svc   *Service
	fake  *caldavtest.Fake
	srv   *httptest.Server
}

// newSvcEnv wires a Service to a TLS caldavtest server; handler, when
// given, wraps the fake.
func newSvcEnv(t *testing.T, wrap func(http.Handler) http.Handler) *svcEnv {
	t.Helper()
	f := newFixture(t)
	clock := &testClock{now: f.now}
	f.st = NewStore(f.db, f.box, clock.Now)
	fake := caldavtest.New(caldavtest.Config{Username: davUser, Password: davPass})
	var h http.Handler = fake
	if wrap != nil {
		h = wrap(fake)
	}
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	bus := events.New()
	factory := func(base, user, pass string) (*caldav.Client, error) {
		return caldav.New(base, user, pass, caldav.Options{HTTP: srv.Client()})
	}
	svc := NewService(f.st, bus, clock, func() *time.Location { return time.UTC }, factory)
	return &svcEnv{fixture: f, clock: clock, bus: bus, svc: svc, fake: fake, srv: srv}
}

// davSource creates a CalDAV source with one calendar per slug (adding
// them to the fake) and returns it with its calendars by slug.
func (e *svcEnv) davSource(name string, password *string, slugs ...string) (Source, map[string]Calendar) {
	e.t.Helper()
	var rcs []RemoteCalendar
	for _, slug := range slugs {
		e.fake.AddCalendar(caldavtest.Calendar{Slug: slug, Name: slug})
		rcs = append(rcs, RemoteCalendar{RemoteURL: e.srv.URL + e.fake.CalendarPath(slug), Name: slug, Writable: true})
	}
	src, err := e.st.CreateSource(e.ctx, Source{Kind: KindCalDAV, Name: name, URL: e.srv.URL, Username: davUser},
		password, rcs)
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

func pw(s string) *string { return &s }

var admin = policy.Subject{UserID: "admin", IsAdmin: true}

func timed(uid, summary, start, end string, extra ...string) string {
	return vevent(uid, summary, append([]string{"DTSTART:" + start, "DTEND:" + end}, extra...)...)
}

func (e *svcEnv) getSource(id string) Source {
	e.t.Helper()
	s, err := e.st.GetSource(e.ctx, id)
	if err != nil {
		e.t.Fatal(err)
	}
	return s
}

func (e *svcEnv) sync(id string) error {
	e.t.Helper()
	return e.svc.SyncNow(e.ctx, id)
}

func wantRemote(t *testing.T, err error, class string) {
	t.Helper()
	var re *RemoteError
	if !errors.As(err, &re) || re.Class != class {
		t.Fatalf("err = %v, want RemoteError %s", err, class)
	}
}

func TestSyncSkipsUnchangedCTag(t *testing.T) {
	e := newSvcEnv(t, nil)
	src, cals := e.davSource("Konto", pw(davPass), "work")
	e.fake.PutObject("work", "a.ics", timed("a", "Termin", "20261125T100000Z", "20261125T110000Z"))
	if err := e.sync(src.ID); err != nil {
		t.Fatal(err)
	}
	if n := e.fake.Count("REPORT"); n != 1 {
		t.Fatalf("REPORT = %d, want 1", n)
	}
	if rows := e.occurrenceRows(cals["work"]); rows["a"] == "" {
		t.Fatalf("occurrences = %v", rows)
	}
	e.fake.ResetRequests()
	if err := e.sync(src.ID); err != nil {
		t.Fatal(err)
	}
	if n := e.fake.Count("REPORT"); n != 0 {
		t.Fatalf("REPORT after unchanged ctag = %d, want 0", n)
	}
	if n := e.fake.Count("PROPFIND"); n != 1 {
		t.Fatalf("PROPFIND = %d, want 1", n)
	}
}

func TestSyncReplacesAndAnnounces(t *testing.T) {
	e := newSvcEnv(t, nil)
	ch, cancel := e.bus.Subscribe(16, events.KindCalendarsChanged)
	defer cancel()
	src, cals := e.davSource("Konto", pw(davPass), "work", "home")
	work := cals["work"]
	e.fake.PutObject("work", "a.ics", timed("a", "Alt", "20261125T100000Z", "20261125T110000Z"))
	e.fake.PutObject("work", "b.ics", timed("b", "Weg", "20261126T100000Z", "20261126T110000Z"))
	if err := e.sync(src.ID); err != nil {
		t.Fatal(err)
	}
	got := recv(t, ch)
	if p := got.Payload.(ChangedEvent); len(p.CalendarIDs) != 1 || p.CalendarIDs[0] != work.ID {
		t.Fatalf("announced %v, want [%s] (home is empty)", p.CalendarIDs, work.ID)
	}
	s := e.getSource(src.ID)
	if s.LastError != "" || s.LastSyncAt == nil || !s.LastSyncAt.Equal(e.clock.Now()) {
		t.Fatalf("source after sync = %+v", s)
	}
	objs, _ := e.st.Objects(e.ctx, work.ID)
	if len(objs) != 2 || objs[0].UID != "a" || !strings.HasPrefix(objs[0].Href, e.srv.URL) || objs[0].ETag == "" {
		t.Fatalf("objects = %+v", objs)
	}

	e.fake.PutObject("work", "a.ics", timed("a", "Neu", "20261125T120000Z", "20261125T130000Z"))
	e.fake.DeleteObject("work", "b.ics")
	if err := e.sync(src.ID); err != nil {
		t.Fatal(err)
	}
	got = recv(t, ch)
	if p := got.Payload.(ChangedEvent); len(p.CalendarIDs) != 1 || p.CalendarIDs[0] != work.ID {
		t.Fatalf("announced %v", p.CalendarIDs)
	}
	rows := e.occurrenceRows(work)
	if len(rows) != 1 || !strings.HasPrefix(rows["a"], "2026-11-25T12:00:00") {
		t.Fatalf("occurrences = %v", rows)
	}
	occ, err := e.st.Occurrences(e.ctx, admin, e.now, e.now.Add(72*time.Hour), nil)
	if err != nil || len(occ) != 1 || occ[0].Title != "Neu" {
		t.Fatalf("occurrences = %+v, %v", occ, err)
	}

	// A new ctag with the same occurrences is stored but not announced.
	e.fake.PutObject("work", "a.ics", timed("a", "Neu", "20261125T120000Z", "20261125T130000Z"))
	if err := e.sync(src.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-ch:
		t.Fatalf("unexpected announcement %+v", ev.Payload)
	default:
	}
}

func TestSyncFailureKeepsCopy(t *testing.T) {
	e := newSvcEnv(t, nil)
	src, cals := e.davSource("Konto", pw(davPass), "work")
	e.fake.PutObject("work", "a.ics", timed("a", "Termin", "20261125T100000Z", "20261125T110000Z"))
	if err := e.sync(src.ID); err != nil {
		t.Fatal(err)
	}
	first := *e.getSource(src.ID).LastSyncAt

	e.clock.Set(e.clock.Now().Add(20 * time.Minute))
	e.fake.SetFailure(e.fake.CalendarPath("work"), caldavtest.Failure{Status: http.StatusNotFound})
	wantRemote(t, e.sync(src.ID), caldav.ClassNotFound)
	s := e.getSource(src.ID)
	if s.LastError != caldav.ClassNotFound || s.LastSyncAt == nil || !s.LastSyncAt.Equal(first) {
		t.Fatalf("source after failure = %+v", s)
	}
	if rows := e.occurrenceRows(cals["work"]); rows["a"] == "" {
		t.Fatalf("copy lost: %v", rows)
	}

	e.fake.SetFailure(e.fake.CalendarPath("work"), caldavtest.Failure{})
	e.clock.Set(e.clock.Now().Add(20 * time.Minute))
	if err := e.sync(src.ID); err != nil {
		t.Fatal(err)
	}
	if s := e.getSource(src.ID); s.LastError != "" || !s.LastSyncAt.Equal(e.clock.Now()) {
		t.Fatalf("source after recovery = %+v", s)
	}
}

func TestSyncSecretMissing(t *testing.T) {
	e := newSvcEnv(t, nil)
	// Username without password (as after an import).
	src, _ := e.davSource("Ohne", nil, "work")
	wantRemote(t, e.sync(src.ID), ClassSecretMissing)
	if s := e.getSource(src.ID); s.LastError != ClassSecretMissing || s.LastSyncAt != nil {
		t.Fatalf("source = %+v", s)
	}

	// A password sealed with another key cannot be opened.
	src2, _ := e.davSource("Fremd", pw(davPass), "home")
	other, err := secrets.LoadOrCreate(filepath.Join(t.TempDir(), "other.key"))
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(NewStore(e.db, other, e.clock.Now), e.bus, e.clock, nil, e.svc.newClient)
	wantRemote(t, svc.SyncNow(e.ctx, src2.ID), ClassSecretMissing)
	if n := len(e.fake.Requests()); n != 0 {
		t.Fatalf("%d requests sent without a secret", n)
	}
}

func TestSyncConcurrencyLimit(t *testing.T) {
	var mu sync.Mutex
	inFlight, maxInFlight := 0, 0
	perCal, maxPerCal := map[string]int{}, 0
	e := newSvcEnv(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			slug := strings.Split(strings.TrimPrefix(r.URL.Path, "/calendars/user/"), "/")[0]
			mu.Lock()
			inFlight++
			perCal[slug]++
			maxInFlight = max(maxInFlight, inFlight)
			maxPerCal = max(maxPerCal, perCal[slug])
			mu.Unlock()
			time.Sleep(30 * time.Millisecond)
			next.ServeHTTP(w, r)
			mu.Lock()
			inFlight--
			perCal[slug]--
			mu.Unlock()
		})
	})
	var ids []string
	for _, slug := range []string{"a", "b", "c", "d", "e", "f"} {
		src, _ := e.davSource("src-"+slug, pw(davPass), slug)
		ids = append(ids, src.ID)
	}
	var wg sync.WaitGroup
	for range 2 {
		for _, id := range ids {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := e.svc.SyncNow(e.ctx, id); err != nil {
					t.Error(err)
				}
			}()
		}
	}
	wg.Wait()
	if maxInFlight > MaxConcurrentSyncs || maxInFlight < 2 {
		t.Fatalf("max concurrent syncs = %d, want 2..%d", maxInFlight, MaxConcurrentSyncs)
	}
	if maxPerCal != 1 {
		t.Fatalf("max concurrent syncs of one source = %d, want 1", maxPerCal)
	}
}

func TestDailyRematerialize(t *testing.T) {
	e := newSvcEnv(t, nil)
	start := time.Date(2026, 11, 24, 2, 0, 0, 0, time.UTC)
	e.clock.Set(start)
	src, cals := e.davSource("Konto", pw(davPass), "work")
	interval := MaxIntervalMin
	if _, err := e.st.UpdateSource(e.ctx, src.ID, SourcePatch{IntervalMin: &interval}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.SetSyncResult(e.ctx, src.ID, start, ""); err != nil {
		t.Fatal(err)
	}
	work := cals["work"]
	// Starts one hour after the end of the window at 02:00, inside it at 03:30.
	far := start.Add(WindowForward + time.Hour).Format("20060102T150405Z")
	if err := e.st.ReplaceObjects(e.ctx, work.ID, []Object{{Href: "f", UID: "f",
		ICS: timed("f", "Fern", far, far)}}, "x"); err != nil {
		t.Fatal(err)
	}
	if err := e.st.Materialize(e.ctx, work.ID, time.UTC); err != nil {
		t.Fatal(err)
	}
	if rows := e.occurrenceRows(work); len(rows) != 0 {
		t.Fatalf("occurrences before = %v", rows)
	}
	e.exec(`INSERT INTO calendar_trigger_log(automation_id, node_idx, occ_key, edge, fire_at, fired_at) VALUES
		('old', 0, 'k', 'start', ?, ?), ('new', 0, 'k', 'start', ?, ?)`,
		store.FormatTime(start.Add(-4*24*time.Hour)), store.FormatTime(start.Add(-4*24*time.Hour)),
		store.FormatTime(start.Add(-24*time.Hour)), store.FormatTime(start.Add(-24*time.Hour)))

	ch, cancel := e.bus.Subscribe(4, events.KindCalendarsChanged)
	defer cancel()
	ctx, stop := context.WithCancel(e.ctx)
	done := make(chan struct{})
	go func() { e.svc.Run(ctx); close(done) }()
	defer func() { stop(); <-done }()

	e.clock.step(t, start.Add(89*time.Minute))
	if rows := e.occurrenceRows(work); len(rows) != 0 {
		t.Fatalf("re-expanded before 03:30: %v", rows)
	}
	e.clock.step(t, start.Add(91*time.Minute))
	eventually(t, "daily re-expansion", func() bool { return len(e.occurrenceRows(work)) == 1 })
	select {
	case ev := <-ch:
		if p := ev.Payload.(ChangedEvent); len(p.CalendarIDs) != 1 || p.CalendarIDs[0] != work.ID {
			t.Fatalf("announced %v", p.CalendarIDs)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no calendars_changed after re-expansion")
	}
	// The CalDAV ctag was cleared: the next sync fetches the full window.
	if c, _ := e.st.GetCalendar(e.ctx, work.ID); c.CTag != "" {
		t.Fatalf("ctag after daily run = %q, want empty", c.CTag)
	}
	eventually(t, "trigger log prune", func() bool {
		var n int
		_ = e.db.QueryRowContext(e.ctx, `SELECT COUNT(*) FROM calendar_trigger_log WHERE automation_id = 'old'`).Scan(&n)
		return n == 0
	})
	var n int
	if err := e.db.QueryRowContext(e.ctx, `SELECT COUNT(*) FROM calendar_trigger_log`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("trigger log rows = %d, %v; want the recent one kept", n, err)
	}
	if c := e.fake.Count("PROPFIND"); c != 0 {
		t.Fatalf("source synced %d times before its interval", c)
	}
	if err := e.svc.SyncNow(e.ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	if c := e.fake.Count("REPORT"); c != 1 {
		t.Fatalf("REPORT after daily run = %d, want 1", c)
	}
}

func TestRunSyncsDueSources(t *testing.T) {
	e := newSvcEnv(t, nil)
	src, cals := e.davSource("Konto", pw(davPass), "work")
	e.fake.PutObject("work", "a.ics", timed("a", "Termin", "20261125T100000Z", "20261125T110000Z"))
	ctx, stop := context.WithCancel(e.ctx)
	done := make(chan struct{})
	go func() { e.svc.Run(ctx); close(done) }()
	defer func() { stop(); <-done }()

	// Never synced: right away.
	eventually(t, "first sync", func() bool { return e.getSource(src.ID).LastSyncAt != nil })
	if rows := e.occurrenceRows(cals["work"]); rows["a"] == "" {
		t.Fatalf("occurrences = %v", rows)
	}
	first := e.fake.Count("PROPFIND")
	e.clock.step(t, e.now.Add(14*time.Minute))
	if c := e.fake.Count("PROPFIND"); c != first {
		t.Fatalf("synced again before the interval (%d → %d)", first, c)
	}
	e.clock.step(t, e.now.Add(16*time.Minute))
	eventually(t, "second sync", func() bool { return e.fake.Count("PROPFIND") > first })
}

func TestSyncICSByUID(t *testing.T) {
	e := newSvcEnv(t, nil)
	feed := strings.Join([]string{
		"BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//Test//EN", "X-WR-CALNAME:Müll",
		"BEGIN:VTIMEZONE", "TZID:Europe/Berlin", "BEGIN:STANDARD", "DTSTART:19701025T030000",
		"TZOFFSETFROM:+0200", "TZOFFSETTO:+0100", "END:STANDARD", "END:VTIMEZONE",
		"BEGIN:VEVENT", "UID:w", "SUMMARY:Wöchentlich", "DTSTART;TZID=Europe/Berlin:20261123T090000",
		"DTEND;TZID=Europe/Berlin:20261123T100000", "RRULE:FREQ=WEEKLY;COUNT=3", "END:VEVENT",
		"BEGIN:VEVENT", "UID:w", "RECURRENCE-ID;TZID=Europe/Berlin:20261130T090000", "SUMMARY:Verschoben",
		"DTSTART:20261201T080000Z", "DTEND:20261201T090000Z", "END:VEVENT",
		"BEGIN:VEVENT", "UID:o", "SUMMARY:Einmal mit sehr langem Titel, der gefaltet", " wird",
		"DTSTART:20261125T100000Z", "END:VEVENT",
		"BEGIN:VEVENT", "SUMMARY:ohne UID", "DTSTART:20261125T100000Z", "END:VEVENT",
		"END:VCALENDAR"}, "\r\n") + "\r\n"
	e.fake.SetICS("/feed.ics", feed, e.now.Add(-time.Hour))

	cals, n, err := e.svc.Discover(e.ctx, KindICS, e.srv.URL+"/feed.ics", davUser, davPass)
	if err != nil || n != 2 || len(cals) != 1 || cals[0].Name != "Müll" || cals[0].Writable {
		t.Fatalf("Discover = %+v, %d, %v", cals, n, err)
	}
	src, err := e.st.CreateSource(e.ctx, Source{Kind: KindICS, Name: "Müll", URL: e.srv.URL + "/feed.ics",
		Username: davUser}, pw(davPass), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.sync(src.ID); err != nil {
		t.Fatal(err)
	}
	cs, _ := e.st.ListCalendars(e.ctx, src.ID)
	objs, _ := e.st.Objects(e.ctx, cs[0].ID)
	if len(objs) != 2 || objs[0].Href != "o" || objs[1].Href != "w" {
		t.Fatalf("objects = %+v", objs)
	}
	if strings.Contains(objs[0].ICS, "VTIMEZONE") || !strings.Contains(objs[0].ICS, "SUMMARY:Einmal mit sehr langem Titel, der gefaltet\r\n wird") {
		t.Fatalf("one-off object = %q", objs[0].ICS)
	}
	if !strings.Contains(objs[1].ICS, "TZID:Europe/Berlin") || strings.Count(objs[1].ICS, "BEGIN:VEVENT") != 2 ||
		!strings.HasPrefix(objs[1].ICS, "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Test//EN\r\n") {
		t.Fatalf("recurring object = %q", objs[1].ICS)
	}
	rows := e.occurrenceRows(cs[0])
	if len(rows) != 4 || !strings.HasPrefix(rows["w/20261130T080000Z"], "2026-12-01T08:00:00") {
		t.Fatalf("occurrences = %v", rows)
	}
	if c, _ := e.st.GetCalendar(e.ctx, cs[0].ID); !strings.Contains(c.CTag, "|") {
		t.Fatalf("feed tag %q not stored", c.CTag)
	}

	// Unchanged feed: answered 304, nothing replaced.
	e.fake.ResetRequests()
	if err := e.sync(src.ID); err != nil {
		t.Fatal(err)
	}
	if reqs := e.fake.Requests(); len(reqs) != 1 || reqs[0].Authorization == "" {
		t.Fatalf("requests = %+v", reqs)
	}

	// Garbage feed: bad_response, the copy stays.
	e.fake.SetICS("/feed.ics", "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\n", e.now)
	wantRemote(t, e.sync(src.ID), caldav.ClassBadResponse)
	if rows := e.occurrenceRows(cs[0]); len(rows) != 4 {
		t.Fatalf("copy lost: %v", rows)
	}
}

// crossHost is an iCloud-like account: the source URL is the front host,
// whose principal names a calendar home on a second host; evil is a third
// host nothing legitimate points to. One HTTP client trusts all three.
type crossHost struct {
	front, home, evil          *caldavtest.Fake
	frontSrv, homeSrv, evilSrv *httptest.Server
}

func newCrossHost(t *testing.T, e *svcEnv) *crossHost {
	t.Helper()
	newSrv := func(f *caldavtest.Fake) *httptest.Server {
		srv := httptest.NewTLSServer(f)
		t.Cleanup(srv.Close)
		return srv
	}
	c := &crossHost{home: caldavtest.New(caldavtest.Config{Username: davUser, Password: davPass}),
		evil: caldavtest.New(caldavtest.Config{})}
	c.homeSrv, c.evilSrv = newSrv(c.home), newSrv(c.evil)
	c.front = caldavtest.New(caldavtest.Config{Username: davUser, Password: davPass, HomeURL: c.homeSrv.URL + c.home.HomePath()})
	c.frontSrv = newSrv(c.front)
	pool := x509.NewCertPool()
	for _, srv := range []*httptest.Server{c.frontSrv, c.homeSrv, c.evilSrv} {
		pool.AddCert(srv.Certificate())
	}
	hc := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}
	e.svc.newClient = func(base, user, pass string) (*caldav.Client, error) {
		return caldav.New(base, user, pass, caldav.Options{HTTP: hc})
	}
	c.home.AddCalendar(caldavtest.Calendar{Slug: "home", Name: "Zuhause"})
	c.home.PutObject("home", "a.ics", timed("a", "Termin", "20261125T100000Z", "20261125T110000Z"))
	c.evil.AddCalendar(caldavtest.Calendar{Slug: "loot", Name: "Loot"})
	return c
}

// A calendar home on another host (like iCloud) works: the sync trusts the
// calendar URLs a discovery with the stored credentials returned.
func TestSyncCrossHostCalendar(t *testing.T) {
	e := newSvcEnv(t, nil)
	c := newCrossHost(t, e)
	src, err := e.st.CreateSource(e.ctx, Source{Kind: KindCalDAV, Name: "iCloud", URL: c.frontSrv.URL, Username: davUser},
		pw(davPass), []RemoteCalendar{{RemoteURL: c.homeSrv.URL + c.home.CalendarPath("home"), Name: "Zuhause", Writable: true}})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.sync(src.ID); err != nil {
		t.Fatal(err)
	}
	// The discovery is cached: the next sync asks the front host nothing.
	c.front.ResetRequests()
	if err := e.sync(src.ID); err != nil {
		t.Fatal(err)
	}
	if n := len(c.front.Requests()); n != 0 {
		t.Fatalf("front host asked %d times on the second sync", n)
	}
	cals, _ := e.st.ListCalendars(e.ctx, src.ID)
	if rows := e.occurrenceRows(cals[0]); rows["a"] == "" {
		t.Fatalf("occurrences = %v", rows)
	}
	start := time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC)
	uid, err := e.svc.CreateEvent(e.ctx, admin, cals[0].ID, ical.NewEvent{Title: "Neu", Start: start, End: start.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, ok := c.home.Object("home", uid+".ics"); !ok {
		t.Fatal("event not written to the home host")
	}
}

func TestSyncMaterializeFailureResetsCTag(t *testing.T) {
	e := newSvcEnv(t, nil)
	src, cals := e.davSource("Konto", pw(davPass), "work")
	e.fake.PutObject("work", "a.ics", timed("a", "Termin", "20261125T100000Z", "20261125T110000Z"))
	e.exec(`CREATE TRIGGER fail_occ BEFORE INSERT ON calendar_occurrences BEGIN SELECT RAISE(ABORT, 'boom'); END`)
	if err := e.sync(src.ID); err == nil {
		t.Fatal("sync succeeded despite failing expansion")
	}
	if c, _ := e.st.GetCalendar(e.ctx, cals["work"].ID); c.CTag != "" {
		t.Fatalf("ctag = %q after failed expansion, want empty", c.CTag)
	}
	e.exec(`DROP TRIGGER fail_occ`)
	e.fake.ResetRequests()
	if err := e.sync(src.ID); err != nil {
		t.Fatal(err)
	}
	if n := e.fake.Count("REPORT"); n != 1 {
		t.Fatalf("REPORT = %d, want a full fetch", n)
	}
	if rows := e.occurrenceRows(cals["work"]); rows["a"] == "" {
		t.Fatalf("occurrences = %v", rows)
	}
}

func TestSplitFeedLimits(t *testing.T) {
	var b strings.Builder
	b.WriteString("BEGIN:VCALENDAR\r\nVERSION:2.0\r\n")
	for i := range 150 {
		fmt.Fprintf(&b, "BEGIN:VTIMEZONE\r\nTZID:Zone/%03d\r\nEND:VTIMEZONE\r\n", i)
	}
	b.WriteString("BEGIN:VTIMEZONE\r\nTZID:Berlin\r\nEND:VTIMEZONE\r\n")
	// Names zone 1 in a quoted TZID parameter, zone 120 (beyond the zone
	// cap), and "Berlin" only as part of another TZID and in its text.
	b.WriteString("BEGIN:VEVENT\r\nUID:first\r\nSUMMARY:Berlin Zone/002\r\n" +
		"DTSTART;TZID=\"Zone/001\":20261125T100000\r\nDTEND;TZID=Zone/120:20261125T110000\r\n" +
		"EXDATE;TZID=Europe/Berlin:20261126T100000\r\nEND:VEVENT\r\n")
	for i := range MaxObjects + 5 {
		fmt.Fprintf(&b, "BEGIN:VEVENT\r\nUID:u%05d\r\nDTSTART:20261125T100000Z\r\nEND:VEVENT\r\n", i)
	}
	b.WriteString("END:VCALENDAR\r\n")
	objs, truncated := splitFeed(b.String())
	if !truncated || len(objs) != MaxObjects || objs[len(objs)-1].Problem != ProblemTruncated {
		t.Fatalf("got %d objects, truncated %v, last problem %q", len(objs), truncated, objs[len(objs)-1].Problem)
	}
	first := objs[0].ICS
	if objs[0].UID != "first" || strings.Count(first, "BEGIN:VTIMEZONE") != 1 || !strings.Contains(first, "TZID:Zone/001") {
		t.Fatalf("first object = %q", first)
	}
	if strings.Contains(objs[1].ICS, "VTIMEZONE") {
		t.Fatalf("zone attached to an event without TZID: %q", objs[1].ICS)
	}

	// The truncated mark survives ReplaceObjects.
	f := newFixture(t)
	cal := f.calendar("feed")
	if err := f.st.ReplaceObjects(f.ctx, cal.ID, objs[len(objs)-2:], ""); err != nil {
		t.Fatal(err)
	}
	if p := f.problems(cal); p[objs[len(objs)-1].Href] != ProblemTruncated || p[objs[len(objs)-2].Href] != "" {
		t.Fatalf("problems = %v", p)
	}
}

func TestAfterWriteSurvivesCancelledRequest(t *testing.T) {
	e := newSvcEnv(t, nil)
	src, _ := e.davSource("Konto", pw(davPass), "work")
	ctx, cancel := context.WithCancel(e.ctx)
	cancel()
	e.svc.afterWrite(ctx, src.ID)
	if s := e.getSource(src.ID); s.LastSyncAt == nil {
		t.Fatal("sync after write skipped for a cancelled request")
	}
}

// A calendar URL planted on a foreign host (import, admin PATCH) never
// receives a request, let alone the password; the source records
// bad_response and its legitimate calendars still sync.
func TestSyncSkipsPlantedForeignCalendar(t *testing.T) {
	e := newSvcEnv(t, nil)
	c := newCrossHost(t, e)
	home := RemoteCalendar{RemoteURL: c.homeSrv.URL + c.home.CalendarPath("home"), Name: "Zuhause", Writable: true}
	src, err := e.st.CreateSource(e.ctx, Source{Kind: KindCalDAV, Name: "iCloud", URL: c.frontSrv.URL, Username: davUser},
		pw(davPass), []RemoteCalendar{home})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.sync(src.ID); err != nil {
		t.Fatal(err)
	}
	planted := RemoteCalendar{RemoteURL: c.evilSrv.URL + c.evil.CalendarPath("loot"), Name: "Loot", Writable: true}
	if err := e.st.SetCalendars(e.ctx, src.ID, []RemoteCalendar{home, planted}); err != nil {
		t.Fatal(err)
	}
	c.home.PutObject("home", "b.ics", timed("b", "Neu", "20261126T100000Z", "20261126T110000Z"))
	wantRemote(t, e.sync(src.ID), caldav.ClassBadResponse)
	if reqs := c.evil.Requests(); len(reqs) != 0 {
		t.Fatalf("foreign host got %d requests: %+v", len(reqs), reqs)
	}
	if s := e.getSource(src.ID); s.LastError != caldav.ClassBadResponse {
		t.Fatalf("last_error = %q", s.LastError)
	}
	cals, _ := e.st.ListCalendars(e.ctx, src.ID)
	for _, cal := range cals {
		if cal.Name == "Zuhause" {
			if rows := e.occurrenceRows(cal); rows["b"] == "" {
				t.Fatalf("legitimate calendar not synced: %v", rows)
			}
			continue
		}
		start := time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC)
		if _, err := e.svc.CreateEvent(e.ctx, admin, cal.ID, ical.NewEvent{Title: "x", Start: start,
			End: start.Add(time.Hour)}); err == nil {
			t.Fatal("write to the planted calendar succeeded")
		}
	}
	if reqs := c.evil.Requests(); len(reqs) != 0 {
		t.Fatalf("foreign host got %d requests after a write: %+v", len(reqs), reqs)
	}

	// A planted calendar on the source's own host is still synced (same
	// origin as the address the admin entered).
	c.front.AddCalendar(caldavtest.Calendar{Slug: "same", Name: "Same"})
	same := RemoteCalendar{RemoteURL: c.frontSrv.URL + c.front.CalendarPath("same"), Name: "Same"}
	if err := e.st.SetCalendars(e.ctx, src.ID, []RemoteCalendar{home, same}); err != nil {
		t.Fatal(err)
	}
	if err := e.sync(src.ID); err != nil {
		t.Fatal(err)
	}
}

func TestSameOrigin(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"https://Cal.Example.org/dav/", "https://cal.example.org:443/x", true},
		{"http://h/", "http://h:80/", true},
		{"https://h/", "http://h/", false},
		{"https://h:8443/", "https://h/", false},
		{"https://h/", "https://h.evil/", false},
		{"https://h/", "not a url", false},
	} {
		if got := SameOrigin(tc.a, tc.b); got != tc.want {
			t.Errorf("SameOrigin(%q, %q) = %v", tc.a, tc.b, got)
		}
	}
}

// An ICS calendar whose URL left the source's origin (planted by an
// import or a database edit) is skipped: FetchICS would send the source's
// password there.
func TestSyncICSForeignCalendarSkipped(t *testing.T) {
	e := newSvcEnv(t, nil)
	c := newCrossHost(t, e)
	c.front.SetICS("/feed.ics", timed("o", "Feed", "20261125T100000Z", "20261125T110000Z"), e.now)
	c.evil.SetICS("/x.ics", timed("x", "Evil", "20261125T100000Z", "20261125T110000Z"), e.now)
	src, err := e.st.CreateSource(e.ctx, Source{Kind: KindICS, Name: "Abo", URL: c.frontSrv.URL + "/feed.ics",
		Username: davUser}, pw(davPass), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.sync(src.ID); err != nil {
		t.Fatal(err)
	}
	cals, _ := e.st.ListCalendars(e.ctx, src.ID)
	e.exec(`UPDATE calendars SET remote_url = ?, ctag = '' WHERE id = ?`, c.evilSrv.URL+"/x.ics", cals[0].ID)
	wantRemote(t, e.sync(src.ID), caldav.ClassBadResponse)
	if reqs := c.evil.Requests(); len(reqs) != 0 {
		t.Fatalf("foreign host got %d requests: %+v", len(reqs), reqs)
	}
	if rows := e.occurrenceRows(cals[0]); rows["o"] == "" || rows["x"] != "" {
		t.Fatalf("copy changed: %v", rows)
	}
}

func TestResyncSoonIgnoresInterval(t *testing.T) {
	e := newSvcEnv(t, nil)
	src, _ := e.davSource("Konto", pw(davPass), "work")
	if err := e.st.SetSyncResult(e.ctx, src.ID, e.now, ""); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(e.ctx)
	done := make(chan struct{})
	go func() { e.svc.Run(ctx); close(done) }()
	defer func() { stop(); <-done }()

	// Synced just now: not due before its interval.
	e.clock.step(t, e.now.Add(time.Minute))
	if c := e.fake.Count("PROPFIND"); c != 0 {
		t.Fatalf("synced %d times before the interval", c)
	}
	e.svc.ResyncSoon(src.ID)
	eventually(t, "forced sync", func() bool { return e.fake.Count("PROPFIND") > 0 })
}

func TestZoneChangeRematerializes(t *testing.T) {
	e := newSvcEnv(t, nil)
	var loc atomic.Pointer[time.Location]
	loc.Store(time.UTC)
	svc := NewService(e.st, e.bus, e.clock, func() *time.Location { return loc.Load() }, e.svc.newClient)
	src, cals := e.davSource("Konto", pw(davPass), "work")
	if err := e.st.SetSyncResult(e.ctx, src.ID, e.now, ""); err != nil {
		t.Fatal(err)
	}
	work := cals["work"]
	// A floating event (no zone) happens at 10:00 platform time.
	if err := e.st.ReplaceObjects(e.ctx, work.ID, []Object{{Href: "f", UID: "f",
		ICS: vevent("f", "Frei", "DTSTART:20261201T100000", "DTEND:20261201T110000")}}, "x"); err != nil {
		t.Fatal(err)
	}
	if err := e.st.Materialize(e.ctx, work.ID, time.UTC); err != nil {
		t.Fatal(err)
	}
	before := e.occurrenceRows(work)
	if len(before) != 1 {
		t.Fatalf("occurrences before = %v", before)
	}
	ctx, stop := context.WithCancel(e.ctx)
	done := make(chan struct{})
	go func() { svc.Run(ctx); close(done) }()
	defer func() { stop(); <-done }()
	// Run is waiting (it armed its timer) before the zone changes.
	e.clock.step(t, e.now.Add(time.Minute))
	if rows := e.occurrenceRows(work); fmt.Sprint(rows) != fmt.Sprint(before) {
		t.Fatalf("re-expanded without a zone change: %v", rows)
	}

	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("no tzdata:", err)
	}
	loc.Store(berlin)
	svc.ZoneChanged()
	eventually(t, "re-expansion in the new zone", func() bool {
		rows := e.occurrenceRows(work)
		for k, v := range rows {
			if v != before[k] {
				return true
			}
		}
		return false
	})
}
