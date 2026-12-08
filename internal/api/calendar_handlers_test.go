package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"smarthome/internal/automations"
	"smarthome/internal/calendar/caldavtest"
)

const (
	calPath      = "/api/v1/calendars"
	adminCalPath = "/api/v1/admin/calendars"
	davUser      = "anna@example.org"
	davPass      = "hunter2-geheim"
)

// wallClock is the calendar service's clock in tests.
type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now() }
func (wallClock) AfterFunc(d time.Duration, f func()) automations.Timer {
	return time.AfterFunc(d, f)
}

// dav is a fake CalDAV server with calendars "work" (writable) and
// "private" (writable), by slug.
type dav struct {
	fake *caldavtest.Fake
	srv  *httptest.Server
}

func newDAV(t *testing.T, cals ...caldavtest.Calendar) *dav {
	t.Helper()
	f := caldavtest.New(caldavtest.Config{Username: davUser, Password: davPass})
	for _, c := range cals {
		f.AddCalendar(c)
	}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return &dav{fake: f, srv: srv}
}

func (d *dav) calURL(slug string) string { return d.srv.URL + d.fake.CalendarPath(slug) }

func vevent(uid, summary string, extra ...string) string {
	lines := []string{"BEGIN:VCALENDAR", "VERSION:2.0", "BEGIN:VEVENT", "UID:" + uid, "SUMMARY:" + summary}
	lines = append(lines, extra...)
	lines = append(lines, "END:VEVENT", "END:VCALENDAR")
	return strings.Join(lines, "\r\n") + "\r\n"
}

// tomorrow is 09:00 UTC tomorrow, inside the sync window.
func tomorrow() time.Time {
	t := time.Now().UTC().AddDate(0, 0, 1)
	return time.Date(t.Year(), t.Month(), t.Day(), 9, 0, 0, 0, time.UTC)
}

func icsTime(t time.Time) string { return t.Format("20060102T150405Z") }

// timedEvent is a one-hour event tomorrow 09:00 UTC.
func timedEvent(uid, summary string, extra ...string) string {
	s := tomorrow()
	return vevent(uid, summary, append([]string{"DTSTART:" + icsTime(s), "DTEND:" + icsTime(s.Add(time.Hour))}, extra...)...)
}

// newCalSource creates a CalDAV source with the slugs as calendars (named
// like the slugs; "ro" is read-only), syncs it and returns the source id and the calendar ids
// by name.
func newCalSource(t *testing.T, admin *browser, d *dav, slugs ...string) (string, map[string]string) {
	t.Helper()
	cals := []map[string]any{}
	for _, s := range slugs {
		cals = append(cals, map[string]any{"url": d.calURL(s), "name": s, "writable": s != "ro"})
	}
	r := admin.do("POST", adminCalPath+"/sources", map[string]any{"kind": "caldav", "name": "Konto " + slugs[0],
		"url": d.srv.URL, "username": davUser, "password": davPass, "calendars": cals})
	if r.status != 201 {
		t.Fatalf("create source: %d %s", r.status, r.raw)
	}
	id := r.body["id"].(string)
	if r := admin.do("POST", adminCalPath+"/sources/"+id+"/sync", nil); r.status != 200 {
		t.Fatalf("sync: %d %s", r.status, r.raw)
	}
	ids := map[string]string{}
	for _, c := range listOf(admin.do("GET", adminCalPath+"/sources", nil), "sources") {
		if c["id"] != id {
			continue
		}
		for _, cal := range c["calendars"].([]any) {
			m := cal.(map[string]any)
			ids[m["name"].(string)] = m["id"].(string)
		}
	}
	return id, ids
}

func setCalAccess(t *testing.T, admin *browser, calID string, entries ...map[string]any) {
	t.Helper()
	if entries == nil {
		entries = []map[string]any{}
	}
	if r := admin.do("PUT", adminCalPath+"/"+calID+"/access", entries); r.status != 200 {
		t.Fatalf("access %s: %d %s", calID, r.status, r.raw)
	}
}

// eventsIn reads the events of the next days.
func eventsIn(t *testing.T, b *browser, query string) result {
	t.Helper()
	day := time.Now().UTC()
	from, to := day.Format("2006-01-02"), day.AddDate(0, 0, 10).Format("2006-01-02")
	r := b.do("GET", calPath+"/events?from="+from+"&to="+to+query, nil)
	if r.status != 200 {
		t.Fatalf("events: %d %s", r.status, r.raw)
	}
	return r
}

func TestCalendarAPIHidesForeignCalendars(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	anna, annaID := e.signedIn("anna", false)
	d := newDAV(t, caldavtest.Calendar{Slug: "mine", Name: "Mine"}, caldavtest.Calendar{Slug: "foreign", Name: "Foreign"})
	d.fake.PutObject("mine", "a.ics", timedEvent("a@x", "Zahnarzt"))
	d.fake.PutObject("foreign", "b.ics", timedEvent("b@x", "Geheimtreffen"))
	_, ids := newCalSource(t, admin, d, "mine", "foreign")
	mine, foreign := ids["mine"], ids["foreign"]
	setCalAccess(t, admin, mine, userLevel(annaID, "view"))

	cals := listOf(anna.do("GET", calPath, nil), "calendars")
	if len(cals) != 1 || cals[0]["id"] != mine || cals[0]["level"] != "view" || cals[0]["writable"] != true {
		t.Fatalf("calendars %v", cals)
	}
	r := eventsIn(t, anna, "&calendars="+mine+","+foreign)
	if evs := listOf(r, "events"); len(evs) != 1 || evs[0]["calendar_id"] != mine || evs[0]["title"] != "Zahnarzt" {
		t.Fatalf("events %v", evs)
	}
	if strings.Contains(string(r.raw), "Geheimtreffen") || strings.Contains(string(r.raw), foreign) {
		t.Fatalf("events reveal the foreign calendar: %s", r.raw)
	}
	for _, c := range []struct{ method, path string }{
		{"POST", calPath + "/" + foreign + "/events"},
		{"PATCH", calPath + "/" + foreign + "/events/b@x"},
		{"DELETE", calPath + "/" + foreign + "/events/b@x"},
		{"POST", calPath + "/nope/events"},
		{"PATCH", calPath + "/nope/events/b@x"},
		{"DELETE", calPath + "/nope/events/b@x"},
	} {
		body := map[string]any{"title": "x", "start": tomorrow().Format(time.RFC3339), "end": tomorrow().Add(time.Hour).Format(time.RFC3339)}
		if c.method == "DELETE" {
			body = nil
		}
		if r := anna.do(c.method, c.path, body); r.status != 404 || r.errCode() != CodeNotFound {
			t.Errorf("%s %s: %d %s", c.method, c.path, r.status, r.raw)
		}
	}
	// view cannot write on a calendar she sees: 403, not 404.
	if r := anna.do("DELETE", calPath+"/"+mine+"/events/a@x", nil); r.status != 403 || r.errCode() != CodeForbidden {
		t.Fatalf("view delete: %d %s", r.status, r.raw)
	}
	if _, _, ok := d.fake.Object("foreign", "b.ics"); !ok {
		t.Fatal("foreign event vanished")
	}
	if r := e.browser().do("GET", calPath, nil); r.status != 401 {
		t.Fatalf("anonymous: %d", r.status)
	}
}

func TestCalendarListCarriesSourceNameOnly(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	d := newDAV(t, caldavtest.Calendar{Slug: "work", Name: "Work"})
	r := admin.do("POST", adminCalPath+"/sources", map[string]any{"kind": "caldav", "name": "Mein Konto", "url": d.srv.URL,
		"username": davUser, "password": davPass,
		"calendars": []map[string]any{{"url": d.calURL("work"), "name": "Work", "writable": true}}})
	if r.status != 201 {
		t.Fatalf("create: %d %s", r.status, r.raw)
	}
	srcID := r.body["id"].(string)
	lr := admin.do("GET", calPath, nil)
	cals := listOf(lr, "calendars")
	if len(cals) != 1 || cals[0]["source_id"] != srcID || cals[0]["source_name"] != "Mein Konto" {
		t.Fatalf("calendars %v", cals)
	}
	for _, secret := range []string{davPass, davUser, d.srv.URL, `"url"`, `"password"`, `"username"`} {
		if strings.Contains(string(lr.raw), secret) {
			t.Fatalf("list exposes %q: %s", secret, lr.raw)
		}
	}
}

func TestCalendarAPIMasksPrivate(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	viewer, viewerID := e.signedIn("viewer", false)
	editor, editorID := e.signedIn("editor", false)
	d := newDAV(t, caldavtest.Calendar{Slug: "work", Name: "Work"})
	d.fake.PutObject("work", "p.ics", timedEvent("p@x", "Vorstellungsgespräch", "CLASS:PRIVATE", "LOCATION:Hinterzimmer", "DESCRIPTION:Gehalt"))
	d.fake.PutObject("work", "o.ics", timedEvent("o@x", "Teammeeting"))
	_, ids := newCalSource(t, admin, d, "work")
	setCalAccess(t, admin, ids["work"], userLevel(viewerID, "view"), userLevel(editorID, "edit"))

	r := eventsIn(t, viewer, "")
	for _, secret := range []string{"Vorstellungsgespräch", "Hinterzimmer", "Gehalt"} {
		if strings.Contains(string(r.raw), secret) {
			t.Fatalf("viewer sees %q: %s", secret, r.raw)
		}
	}
	byUID := map[string]map[string]any{}
	for _, ev := range listOf(r, "events") {
		byUID[ev["uid"].(string)] = ev
	}
	p := byUID["p@x"]
	if p == nil || p["private"] != true || p["title"] != "" || p["editable"] != false || p["start"] == "" {
		t.Fatalf("masked event %v", p)
	}
	if o := byUID["o@x"]; o == nil || o["title"] != "Teammeeting" || o["private"] != false {
		t.Fatalf("open event %v", o)
	}
	for name, b := range map[string]*browser{"editor": editor, "admin": admin} {
		ev := map[string]any{}
		for _, x := range listOf(eventsIn(t, b, ""), "events") {
			if x["uid"] == "p@x" {
				ev = x
			}
		}
		if ev["title"] != "Vorstellungsgespräch" || ev["location"] != "Hinterzimmer" || ev["private"] != false || ev["editable"] != true {
			t.Errorf("%s sees %v", name, ev)
		}
	}
}

func TestCalendarSecretNeverReturned(t *testing.T) {
	e := newEnv(t)
	var logs syncBuffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })
	admin, _ := e.signedIn("admin", true)
	d := newDAV(t, caldavtest.Calendar{Slug: "work", Name: "Work"})
	var all strings.Builder
	keep := func(r result) result { all.Write(r.raw); return r }

	r := keep(admin.do("POST", adminCalPath+"/sources", map[string]any{"kind": "caldav", "name": "Konto", "url": d.srv.URL,
		"username": davUser, "password": davPass,
		"calendars": []map[string]any{{"url": d.calURL("work"), "name": "Work", "writable": true}}}))
	if r.status != 201 || r.body["has_secret"] != true {
		t.Fatalf("create: %d %s", r.status, r.raw)
	}
	if _, ok := r.body["password"]; ok {
		t.Fatalf("password echoed: %s", r.raw)
	}
	id := r.body["id"].(string)
	calID := r.body["calendars"].([]any)[0].(map[string]any)["id"].(string)
	steps := []struct {
		method, path string
		body         any
		status       int
	}{
		{"GET", adminCalPath + "/sources", nil, 200},
		{"POST", adminCalPath + "/sources/" + id + "/sync", nil, 200},
		{"PATCH", adminCalPath + "/sources/" + id, map[string]any{"name": "Konto 2", "password": davPass}, 200},
		{"POST", adminCalPath + "/sources/discover", map[string]any{"source_id": id}, 200},
		{"POST", adminCalPath + "/sources/discover", map[string]any{"kind": "caldav", "url": d.srv.URL, "username": davUser, "password": davPass + "x"}, 502},
		{"PATCH", adminCalPath + "/sources/" + id + "/calendars", map[string]any{"calendars": []map[string]any{{"url": d.calURL("work"), "name": "Work", "writable": true}}}, 200},
		{"PATCH", adminCalPath + "/" + calID, map[string]any{"name": "Arbeit"}, 200},
		{"GET", calPath, nil, 200},
	}
	for _, s := range steps {
		if r := keep(admin.do(s.method, s.path, s.body)); r.status != s.status {
			t.Fatalf("%s %s: %d %s, want %d", s.method, s.path, r.status, r.raw, s.status)
		}
	}
	// The wrong password of the failed discovery must not show either.
	if r := admin.do("POST", adminCalPath+"/sources/discover", map[string]any{"kind": "caldav", "url": d.srv.URL,
		"username": davUser, "password": davPass + "x"}); r.status != 502 || r.errCode() != CodeCalendarRemote {
		t.Fatalf("discover with wrong password: %d %s", r.status, r.raw)
	}
	// Clearing the password.
	r = keep(admin.do("PATCH", adminCalPath+"/sources/"+id, map[string]any{"password": ""}))
	if r.status != 200 || r.body["has_secret"] != false {
		t.Fatalf("clear: %d %s", r.status, r.raw)
	}
	if strings.Contains(all.String(), davPass) {
		t.Fatalf("a response carries the password: %s", all.String())
	}
	audit, err := json.Marshal(e.auditEntries())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(audit), davPass) || !strings.Contains(string(audit), "calendar_source.create") {
		t.Fatalf("audit: %s", audit)
	}
	if strings.Contains(logs.String(), davPass) {
		t.Fatalf("log carries the password: %s", logs.String())
	}
}

func TestCalendarEventsRangeLimit(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	d := newDAV(t, caldavtest.Calendar{Slug: "work", Name: "Work"})
	d.fake.PutObject("work", "a.ics", timedEvent("a@x", "Morgen"))
	newCalSource(t, admin, d, "work")
	day := tomorrow()
	date := func(t time.Time) string { return t.Format("2006-01-02") }
	get := func(from, to string) result {
		return admin.do("GET", calPath+"/events?from="+from+"&to="+to, nil)
	}
	if r := get(date(day), date(day.AddDate(0, 0, 92))); r.status != 200 || len(listOf(r, "events")) != 1 {
		t.Fatalf("92 days: %d %s", r.status, r.raw)
	}
	for name, r := range map[string]result{
		"93 days":      get(date(day), date(day.AddDate(0, 0, 93))),
		"empty range":  get(date(day), date(day)),
		"reversed":     get(date(day), date(day.AddDate(0, 0, -1))),
		"bad from":     get("morgen", date(day)),
		"missing from": get("", date(day)),
		"bad to":       get(date(day), "2026-13-45"),
	} {
		if r.status != 400 || r.errCode() != CodeInvalidInput {
			t.Errorf("%s: %d %s", name, r.status, r.raw)
		}
	}
	// "to" is exclusive.
	if r := get(date(day.AddDate(0, 0, -3)), date(day)); len(listOf(r, "events")) != 0 {
		t.Fatalf("to is inclusive: %s", r.raw)
	}
	if r := admin.do("GET", calPath+"/events?from="+date(day)+"&to="+date(day.AddDate(0, 0, 2))+"&calendars="+strings.Repeat("x,", 101), nil); r.status != 400 {
		t.Fatalf("many calendars: %d", r.status)
	}
}

func TestCalendarAdminOnly(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	anna, annaID := e.signedIn("anna", false)
	d := newDAV(t, caldavtest.Calendar{Slug: "work", Name: "Work"})
	srcID, ids := newCalSource(t, admin, d, "work")
	setCalAccess(t, admin, ids["work"], userLevel(annaID, "edit"))
	for _, c := range []struct{ method, path string }{
		{"GET", "/sources"}, {"POST", "/sources"}, {"POST", "/sources/discover"},
		{"PATCH", "/sources/" + srcID}, {"DELETE", "/sources/" + srcID}, {"POST", "/sources/" + srcID + "/sync"},
		{"PATCH", "/sources/" + srcID + "/calendars"}, {"PATCH", "/" + ids["work"]},
		{"GET", "/" + ids["work"] + "/access"}, {"PUT", "/" + ids["work"] + "/access"},
	} {
		if r := anna.do(c.method, adminCalPath+c.path, map[string]any{}); r.status != 403 {
			t.Errorf("anna %s %s: %d", c.method, c.path, r.status)
		}
		if r := e.browser().do(c.method, adminCalPath+c.path, map[string]any{}); r.status != 401 {
			t.Errorf("anonymous %s %s: %d", c.method, c.path, r.status)
		}
	}
	if r := admin.do("GET", adminCalPath+"/sources", nil); len(listOf(r, "sources")) != 1 {
		t.Fatalf("source gone: %s", r.raw)
	}
}

func TestCalendarSourceLimit(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	for i := range 20 {
		r := admin.do("POST", adminCalPath+"/sources", map[string]any{"kind": "ics", "name": fmt.Sprintf("Feed %d", i),
			"url": fmt.Sprintf("http://127.0.0.1:1/%d.ics", i)})
		if r.status != 201 {
			t.Fatalf("source %d: %d %s", i, r.status, r.raw)
		}
	}
	if r := admin.do("POST", adminCalPath+"/sources", map[string]any{"kind": "ics", "name": "Zu viel",
		"url": "http://127.0.0.1:1/x.ics"}); r.status != 409 || r.errCode() != CodeCalendarLimit {
		t.Fatalf("21st source: %d %s", r.status, r.raw)
	}
	if r := admin.do("POST", adminCalPath+"/sources", map[string]any{"kind": "ics", "name": "", "url": "http://127.0.0.1:1/y.ics"}); r.status != 400 || r.errCode() != CodeInvalidInput {
		t.Fatalf("invalid: %d %s", r.status, r.raw)
	}
}

func TestCalendarDiscoverDoesNotPersist(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	d := newDAV(t, caldavtest.Calendar{Slug: "work", Name: "Work"}, caldavtest.Calendar{Slug: "home", Name: "Home", ReadOnly: true})
	r := admin.do("POST", adminCalPath+"/sources/discover", map[string]any{"kind": "caldav", "url": d.srv.URL,
		"username": davUser, "password": davPass})
	if r.status != 200 {
		t.Fatalf("discover: %d %s", r.status, r.raw)
	}
	found := map[string]map[string]any{}
	for _, c := range listOf(r, "calendars") {
		found[c["name"].(string)] = c
	}
	if len(found) != 2 || found["Work"]["writable"] != true || found["Home"]["writable"] != false || found["Work"]["url"] != d.calURL("work") {
		t.Fatalf("found %v", found)
	}
	if r := admin.do("GET", adminCalPath+"/sources", nil); len(listOf(r, "sources")) != 0 {
		t.Fatalf("discover stored a source: %s", r.raw)
	}
	if n, _ := e.calendars.ListCalendars(t.Context(), ""); len(n) != 0 {
		t.Fatalf("discover stored calendars: %v", n)
	}
	if got := listOf(admin.do("GET", calPath, nil), "calendars"); len(got) != 0 {
		t.Fatalf("calendars %v", got)
	}
	// Wrong credentials: 502 with the class, no server text.
	r = admin.do("POST", adminCalPath+"/sources/discover", map[string]any{"kind": "caldav", "url": d.srv.URL,
		"username": davUser, "password": "falsch"})
	errBody, _ := r.body["error"].(map[string]any)
	if r.status != 502 || r.errCode() != CodeCalendarRemote || errBody["class"] != "auth" {
		t.Fatalf("wrong password: %d %s", r.status, r.raw)
	}
	// Bad input.
	for _, body := range []map[string]any{{"kind": "nope", "url": d.srv.URL}, {"kind": "caldav", "url": "ftp://x"}} {
		if r := admin.do("POST", adminCalPath+"/sources/discover", body); r.status != 400 {
			t.Errorf("discover %v: %d %s", body, r.status, r.raw)
		}
	}
	// With a stored source the password comes from the store.
	srcID, _ := newCalSource(t, admin, d, "work")
	if r := admin.do("POST", adminCalPath+"/sources/discover", map[string]any{"source_id": srcID}); r.status != 200 || len(listOf(r, "calendars")) != 2 {
		t.Fatalf("rediscover: %d %s", r.status, r.raw)
	}
	if r := admin.do("POST", adminCalPath+"/sources/discover", map[string]any{"source_id": "nope"}); r.status != 404 {
		t.Fatalf("unknown source: %d", r.status)
	}
	// Adding the second calendar afterwards.
	r = admin.do("PATCH", adminCalPath+"/sources/"+srcID+"/calendars", map[string]any{"calendars": []map[string]any{
		{"url": d.calURL("work"), "name": "Work", "writable": true}, {"url": d.calURL("home"), "name": "Home"}}})
	if r.status != 200 || len(r.body["calendars"].([]any)) != 2 {
		t.Fatalf("set calendars: %d %s", r.status, r.raw)
	}
}

// expectCalendarsChanged reads until a calendars_changed message arrives
// and returns its calendar ids.
func expectCalendarsChanged(t *testing.T, w *wsClient) []string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		m, err := w.read(time.Until(deadline))
		if err != nil {
			t.Fatalf("waiting for calendars_changed: %v", err)
		}
		if m["type"] != "calendars_changed" {
			continue
		}
		if len(m) != 2 {
			t.Fatalf("calendars_changed carries more than calendar ids: %v", m)
		}
		var ids []string
		for _, id := range m["calendar_ids"].([]any) {
			ids = append(ids, id.(string))
		}
		return ids
	}
}

func noCalendarsChanged(t *testing.T, name string, w *wsClient) {
	t.Helper()
	for _, m := range w.collect(300 * time.Millisecond) {
		if m["type"] == "calendars_changed" {
			t.Fatalf("%s got %v", name, m)
		}
	}
}

func TestCalendarWSFiltered(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	anna, annaID := e.signedIn("anna", false)
	bob, bobID := e.signedIn("bob", false)
	d := newDAV(t, caldavtest.Calendar{Slug: "shared", Name: "Shared"}, caldavtest.Calendar{Slug: "secret", Name: "Secret"})
	srcID, ids := newCalSource(t, admin, d, "shared", "secret")
	shared, secret := ids["shared"], ids["secret"]
	setCalAccess(t, admin, shared, userLevel(annaID, "view"))

	aws, uws, bws := admin.ws(), anna.ws(), bob.ws()
	for i, w := range []*wsClient{aws, uws, bws} {
		w.subscribe(i + 1)
	}
	// A change of a calendar anna cannot see reaches the admin only.
	if r := admin.do("PATCH", adminCalPath+"/"+secret, map[string]any{"name": "Tresor"}); r.status != 200 {
		t.Fatalf("patch: %d %s", r.status, r.raw)
	}
	if got := expectCalendarsChanged(t, aws); !slices.Equal(got, []string{secret}) {
		t.Fatalf("admin ids %v", got)
	}
	// A change of the shared one reaches anna too.
	if r := admin.do("PATCH", adminCalPath+"/"+shared, map[string]any{"color": "#aabbcc"}); r.status != 200 {
		t.Fatalf("patch: %d %s", r.status, r.raw)
	}
	expectCalendarsChanged(t, aws)
	if got := expectCalendarsChanged(t, uws); !slices.Equal(got, []string{shared}) {
		t.Fatalf("anna ids %v", got)
	}
	// Events written through the API are announced after the sync.
	if r := admin.do("POST", calPath+"/"+secret+"/events", map[string]any{"title": "Neu", "start": tomorrow().Format(time.RFC3339),
		"end": tomorrow().Add(time.Hour).Format(time.RFC3339)}); r.status != 201 {
		t.Fatalf("create event: %d %s", r.status, r.raw)
	}
	if got := expectCalendarsChanged(t, aws); !slices.Equal(got, []string{secret}) {
		t.Fatalf("admin ids after event %v", got)
	}
	// Losing access: anna is told once, who gains it is told as well.
	setCalAccess(t, admin, shared, userLevel(bobID, "view"))
	if got := expectCalendarsChanged(t, uws); !slices.Equal(got, []string{shared}) {
		t.Fatalf("anna ids after losing access %v", got)
	}
	if got := expectCalendarsChanged(t, bws); !slices.Equal(got, []string{shared}) {
		t.Fatalf("bob ids after gaining access %v", got)
	}
	// Afterwards anna hears nothing of it.
	if r := admin.do("PATCH", adminCalPath+"/"+shared, map[string]any{"name": "Geteilt"}); r.status != 200 {
		t.Fatalf("patch: %d", r.status)
	}
	expectCalendarsChanged(t, aws)
	expectCalendarsChanged(t, bws)
	noCalendarsChanged(t, "anna without access", uws)

	// Deleting a source tells those who could see its calendars.
	uws2, bws2 := anna.ws(), bob.ws()
	uws2.subscribe(9)
	bws2.subscribe(10)
	setCalAccess(t, admin, secret, userLevel(annaID, "view"))
	expectCalendarsChanged(t, uws2)
	if r := admin.do("DELETE", adminCalPath+"/sources/"+srcID, nil); r.status != 204 {
		t.Fatalf("delete: %d", r.status)
	}
	if got := expectCalendarsChanged(t, uws2); !slices.Equal(got, []string{secret}) {
		t.Fatalf("anna ids after delete %v", got)
	}
	if got := expectCalendarsChanged(t, bws2); !slices.Equal(got, []string{shared}) {
		t.Fatalf("bob ids after delete %v", got)
	}
	if got := expectCalendarsChanged(t, bws); !slices.Equal(got, []string{shared}) {
		t.Fatalf("bob ids after delete (first connection) %v", got)
	}
}

func TestCalendarEventCRUD(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	viewer, viewerID := e.signedIn("viewer", false)
	d := newDAV(t, caldavtest.Calendar{Slug: "work", Name: "Work"}, caldavtest.Calendar{Slug: "ro", Name: "Ro", ReadOnly: true})
	_, ids := newCalSource(t, admin, d, "work", "ro")
	work := ids["work"]
	setCalAccess(t, admin, work, userLevel(viewerID, "view"))
	day := tomorrow()

	// Create a timed event.
	r := admin.do("POST", calPath+"/"+work+"/events", map[string]any{"title": " Zahnarzt ", "location": "Praxis",
		"start": day.Format(time.RFC3339), "end": day.Add(time.Hour).Format(time.RFC3339)})
	if r.status != 201 || r.body["calendar_id"] != work {
		t.Fatalf("create: %d %s", r.status, r.raw)
	}
	uid := r.body["uid"].(string)
	if ics, _, ok := d.fake.Object("work", uid+".ics"); !ok || !strings.Contains(ics, "SUMMARY:Zahnarzt") {
		t.Fatalf("server object %q %v", ics, ok)
	}
	find := func(b *browser, uid string) map[string]any {
		for _, ev := range listOf(eventsIn(t, b, ""), "events") {
			if ev["uid"] == uid {
				return ev
			}
		}
		return nil
	}
	ev := find(admin, uid)
	if ev == nil || ev["title"] != "Zahnarzt" || ev["location"] != "Praxis" || ev["all_day"] != false || ev["editable"] != true ||
		ev["start"] != day.Format(time.RFC3339) || ev["end"] != day.Add(time.Hour).Format(time.RFC3339) {
		t.Fatalf("event %v", ev)
	}
	// Change it: only the given fields, an empty location removes it.
	if r := admin.do("PATCH", calPath+"/"+work+"/events/"+uid, map[string]any{"title": "Zahnreinigung", "location": ""}); r.status != 200 {
		t.Fatalf("patch: %d %s", r.status, r.raw)
	}
	if ev := find(admin, uid); ev["title"] != "Zahnreinigung" || ev["location"] != "" || ev["start"] != day.Format(time.RFC3339) {
		t.Fatalf("after patch %v", ev)
	}
	// A viewer sees it, but cannot change or delete.
	if ev := find(viewer, uid); ev == nil || ev["editable"] != false {
		t.Fatalf("viewer event %v", ev)
	}
	for _, c := range []struct{ method string }{{"PATCH"}, {"DELETE"}} {
		if r := viewer.do(c.method, calPath+"/"+work+"/events/"+uid, map[string]any{"title": "x"}); r.status != 403 {
			t.Errorf("viewer %s: %d", c.method, r.status)
		}
	}
	// All-day: end is the last day, inclusive.
	r = admin.do("POST", calPath+"/"+work+"/events", map[string]any{"title": "Urlaub", "all_day": true,
		"start": day.Format("2006-01-02"), "end": day.AddDate(0, 0, 1).Format("2006-01-02")})
	if r.status != 201 {
		t.Fatalf("create all-day: %d %s", r.status, r.raw)
	}
	uid2 := r.body["uid"].(string)
	ics, _, _ := d.fake.Object("work", uid2+".ics")
	if !strings.Contains(ics, "DTEND;VALUE=DATE:"+day.AddDate(0, 0, 2).Format("20060102")) {
		t.Fatalf("all-day object %q", ics)
	}
	if ev := find(admin, uid2); ev == nil || ev["all_day"] != true || ev["start"] != day.Format("2006-01-02") ||
		ev["end"] != day.AddDate(0, 0, 1).Format("2006-01-02") {
		t.Fatalf("all-day event %v", ev)
	}
	// Invalid input.
	for name, body := range map[string]map[string]any{
		"empty title":      {"title": " ", "start": day.Format(time.RFC3339), "end": day.Add(time.Hour).Format(time.RFC3339)},
		"end before start": {"title": "a", "start": day.Format(time.RFC3339), "end": day.Add(-time.Hour).Format(time.RFC3339)},
		"bad start":        {"title": "a", "start": "morgen", "end": day.Format(time.RFC3339)},
		"date for timed":   {"title": "a", "start": day.Format("2006-01-02"), "end": day.Format("2006-01-02")},
		"time for all-day": {"title": "a", "all_day": true, "start": day.Format(time.RFC3339), "end": day.Format(time.RFC3339)},
		"unknown field":    {"title": "a", "nope": 1},
	} {
		if r := admin.do("POST", calPath+"/"+work+"/events", body); r.status != 400 || r.errCode() != CodeInvalidInput {
			t.Errorf("%s: %d %s", name, r.status, r.raw)
		}
	}
	// A time without offset is read in the platform zone (UTC here).
	if r := admin.do("PATCH", calPath+"/"+work+"/events/"+uid, map[string]any{"start": day.Format("2006-01-02T15:04:05"),
		"end": day.Add(2 * time.Hour).Format("2006-01-02T15:04:05")}); r.status != 200 {
		t.Fatalf("patch local times: %d %s", r.status, r.raw)
	}
	if ev := find(admin, uid); ev["end"] != day.Add(2*time.Hour).Format(time.RFC3339) {
		t.Fatalf("local times %v", ev)
	}
	// Without all_day the form of the times must match the stored event.
	if r := admin.do("PATCH", calPath+"/"+work+"/events/"+uid, map[string]any{"start": day.Format("2006-01-02")}); r.status != 400 || r.errCode() != CodeInvalidInput {
		t.Fatalf("date for timed event: %d %s", r.status, r.raw)
	}
	if r := admin.do("PATCH", calPath+"/"+work+"/events/"+uid2, map[string]any{"end": day.Format(time.RFC3339)}); r.status != 400 || r.errCode() != CodeInvalidInput {
		t.Fatalf("date-time for all-day event: %d %s", r.status, r.raw)
	}
	if r := admin.do("PATCH", calPath+"/"+work+"/events/"+uid2, map[string]any{"end": day.AddDate(0, 0, 2).Format("2006-01-02")}); r.status != 200 {
		t.Fatalf("date for all-day event: %d %s", r.status, r.raw)
	}
	// Unknown uid.
	if r := admin.do("PATCH", calPath+"/"+work+"/events/nope", map[string]any{"title": "x"}); r.status != 404 {
		t.Fatalf("unknown uid: %d %s", r.status, r.raw)
	}
	// Read-only calendar.
	if r := admin.do("POST", calPath+"/"+ids["ro"]+"/events", map[string]any{"title": "a", "start": day.Format(time.RFC3339),
		"end": day.Add(time.Hour).Format(time.RFC3339)}); r.status != 409 {
		t.Fatalf("read-only: %d %s", r.status, r.raw)
	}
	// Recurring, ambiguous and conflicting.
	d.fake.PutObject("work", "rec.ics", timedEvent("rec@x", "Jeden Tag", "RRULE:FREQ=DAILY;COUNT=3"))
	d.fake.PutObject("work", "dup1.ics", timedEvent("dup@x", "Doppelt"))
	d.fake.PutObject("work", "dup2.ics", timedEvent("dup@x", "Doppelt"))
	d.fake.PutObject("work", "conf.ics", timedEvent("conf@x", "Alt"))
	if r := admin.do("POST", adminCalPath+"/sources/"+sourceOf(t, admin, work)+"/sync", nil); r.status != 200 {
		t.Fatalf("sync: %d %s", r.status, r.raw)
	}
	d.fake.PutObject("work", "conf.ics", timedEvent("conf@x", "Woanders"))
	for uid, want := range map[string]string{"rec@x": CodeCalendarRecurring, "dup@x": CodeCalendarAmbiguous, "conf@x": CodeCalendarConflict} {
		if r := admin.do("PATCH", calPath+"/"+work+"/events/"+uid, map[string]any{"title": "x"}); r.status != 409 || r.errCode() != want {
			t.Errorf("%s: %d %s, want %s", uid, r.status, r.raw, want)
		}
	}
	// Delete.
	if r := admin.do("DELETE", calPath+"/"+work+"/events/"+uid, nil); r.status != 204 {
		t.Fatalf("delete: %d %s", r.status, r.raw)
	}
	if _, _, ok := d.fake.Object("work", uid+".ics"); ok {
		t.Fatal("event still on the server")
	}
	if find(admin, uid) != nil {
		t.Fatal("event still listed")
	}
	// Audit: the actions, with ids only.
	var got []string
	for _, a := range slices.Backward(e.auditEntries()) {
		if strings.HasPrefix(a.Action, "calendar_event") {
			got = append(got, a.Action)
			if raw, _ := json.Marshal(a.Details); strings.Contains(string(raw), "Zahnarzt") || strings.Contains(string(raw), "Praxis") {
				t.Errorf("audit details carry event text: %s", raw)
			}
		}
	}
	want := []string{"calendar_event.create", "calendar_event.update", "calendar_event.create", "calendar_event.update", "calendar_event.update", "calendar_event.delete"}
	if !slices.Equal(got, want) {
		t.Fatalf("audit actions %v, want %v", got, want)
	}
}

// sourceOf returns the id of the source of a calendar.
func sourceOf(t *testing.T, admin *browser, calID string) string {
	t.Helper()
	for _, s := range listOf(admin.do("GET", adminCalPath+"/sources", nil), "sources") {
		for _, c := range s["calendars"].([]any) {
			if c.(map[string]any)["id"] == calID {
				return s["id"].(string)
			}
		}
	}
	t.Fatalf("no source for %s", calID)
	return ""
}

func TestCalendarDiscoverStoredPasswordOnlyForStoredTarget(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	d := newDAV(t, caldavtest.Calendar{Slug: "work", Name: "Work"})
	srcID, _ := newCalSource(t, admin, d, "work")
	var authSeen atomic.Bool
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			authSeen.Store(true)
		}
		w.WriteHeader(401)
	}))
	t.Cleanup(evil.Close)
	for name, body := range map[string]map[string]any{
		"url":      {"source_id": srcID, "url": evil.URL},
		"username": {"source_id": srcID, "username": "other"},
		"kind":     {"source_id": srcID, "kind": "ics"},
	} {
		if r := admin.do("POST", adminCalPath+"/sources/discover", body); r.status != 400 || r.errCode() != CodeInvalidInput {
			t.Errorf("%s: %d %s", name, r.status, r.raw)
		}
	}
	if authSeen.Load() {
		t.Fatal("stored credentials sent to another target")
	}
	// With a password of its own another target is fine; the stored target
	// may be repeated.
	if r := admin.do("POST", adminCalPath+"/sources/discover", map[string]any{"source_id": srcID, "url": d.srv.URL,
		"username": davUser}); r.status != 200 {
		t.Fatalf("same target: %d %s", r.status, r.raw)
	}
	if r := admin.do("POST", adminCalPath+"/sources/discover", map[string]any{"source_id": srcID, "url": evil.URL,
		"password": "x"}); r.status != 502 {
		t.Fatalf("own password: %d %s", r.status, r.raw)
	}
}

func TestCalendarCreatedSourceSyncsByItself(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.calendarSvc.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	admin, _ := e.signedIn("admin", true)
	d := newDAV(t, caldavtest.Calendar{Slug: "work", Name: "Work"})
	d.fake.PutObject("work", "a.ics", timedEvent("a@x", "Morgen"))
	r := admin.do("POST", adminCalPath+"/sources", map[string]any{"kind": "caldav", "name": "Konto", "url": d.srv.URL,
		"username": davUser, "password": davPass,
		"calendars": []map[string]any{{"url": d.calURL("work"), "name": "work", "writable": true}}})
	if r.status != 201 {
		t.Fatalf("create: %d %s", r.status, r.raw)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		src := listOf(admin.do("GET", adminCalPath+"/sources", nil), "sources")[0]
		if src["last_sync_at"] != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("source not synced without the sync endpoint")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if evs := listOf(eventsIn(t, admin, ""), "events"); len(evs) != 1 {
		t.Fatalf("events %v", evs)
	}
}

func TestCalendarSyncFailureAudited(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	d := newDAV(t, caldavtest.Calendar{Slug: "work", Name: "Work"})
	srcID, _ := newCalSource(t, admin, d, "work")
	if r := admin.do("PATCH", adminCalPath+"/sources/"+srcID, map[string]any{"password": "falsch"}); r.status != 200 {
		t.Fatalf("patch: %d %s", r.status, r.raw)
	}
	if r := admin.do("POST", adminCalPath+"/sources/"+srcID+"/sync", nil); r.status != 502 {
		t.Fatalf("sync: %d %s", r.status, r.raw)
	}
	found := false
	for _, a := range e.auditEntries() {
		if a.Action == "calendar_source.sync" {
			if raw, _ := json.Marshal(a.Details); strings.Contains(string(raw), `"class":"auth"`) {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("failed sync not audited with its class")
	}
}

// PATCH /sources/{id}/calendars takes only calendars a discovery with the
// source's credentials returns: a URL on a foreign host is refused before
// any request goes there.
func TestCalendarPatchCalendarsOnlyDiscovered(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	d := newDAV(t, caldavtest.Calendar{Slug: "work", Name: "Work"}, caldavtest.Calendar{Slug: "home", Name: "Home", ReadOnly: true})
	evil := newDAV(t, caldavtest.Calendar{Slug: "loot", Name: "Loot"})
	srcID, _ := newCalSource(t, admin, d, "work")
	path := adminCalPath + "/sources/" + srcID + "/calendars"
	work := map[string]any{"url": d.calURL("work"), "name": "Work", "writable": true}
	for name, cal := range map[string]map[string]any{
		"foreign host":  {"url": evil.calURL("loot"), "name": "Loot", "writable": true},
		"unknown path":  {"url": d.srv.URL + "/calendars/user/nope/", "name": "Nope"},
		"principal url": {"url": d.srv.URL + "/principals/user/", "name": "P"},
	} {
		r := admin.do("PATCH", path, map[string]any{"calendars": []map[string]any{work, cal}})
		if r.status != 400 || r.errCode() != CodeInvalidInput {
			t.Errorf("%s: %d %s", name, r.status, r.raw)
		}
	}
	if n := len(evil.fake.Requests()); n != 0 {
		t.Fatalf("foreign host got %d requests", n)
	}
	// A wrong password in the request: the discovery fails, nothing changes.
	r := admin.do("PATCH", path, map[string]any{"password": "falsch", "calendars": []map[string]any{work}})
	if r.status != 502 || r.errCode() != CodeCalendarRemote {
		t.Fatalf("wrong password: %d %s", r.status, r.raw)
	}
	// A discovered calendar is taken with the server's writable flag.
	r = admin.do("PATCH", path, map[string]any{"calendars": []map[string]any{work,
		{"url": d.calURL("home"), "name": "Home", "writable": true}}})
	if r.status != 200 {
		t.Fatalf("set calendars: %d %s", r.status, r.raw)
	}
	for _, c := range r.body["calendars"].([]any) {
		if m := c.(map[string]any); m["name"] == "Home" && m["writable"] != false {
			t.Fatalf("home calendar writable from the request: %v", m)
		}
	}
	// Removing everything needs no discovery.
	if r := admin.do("PATCH", path, map[string]any{"calendars": []map[string]any{}}); r.status != 200 {
		t.Fatalf("remove all: %d %s", r.status, r.raw)
	}
}

// Event routes decode a UID that reaches them percent-encoded (chi routes
// on the escaped path when it contains an encoded "/").
func TestCalendarEventUIDEncoded(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	d := newDAV(t, caldavtest.Calendar{Slug: "work", Name: "Work"})
	for name, uid := range map[string]string{"a.ics": "Kalender Termin/1@example.org", "b.ics": "zwei Termin@example.org",
		"c.ics": "100%sicher@example.org"} {
		d.fake.PutObject("work", name, timedEvent(uid, "Alt"))
	}
	_, ids := newCalSource(t, admin, d, "work")
	work := ids["work"]
	for _, uid := range []string{"Kalender Termin/1@example.org", "zwei Termin@example.org", "100%sicher@example.org"} {
		p := calPath + "/" + work + "/events/" + url.PathEscape(uid)
		start := tomorrow().Add(2 * time.Hour)
		r := admin.do("PATCH", p, map[string]any{"title": "Neu", "start": start.Format(time.RFC3339),
			"end": start.Add(time.Hour).Format(time.RFC3339)})
		if r.status != 200 || r.body["uid"] != uid {
			t.Fatalf("patch %q: %d %s", uid, r.status, r.raw)
		}
		if r := admin.do("DELETE", p, nil); r.status != 204 {
			t.Fatalf("delete %q: %d %s", uid, r.status, r.raw)
		}
	}
	if n := len(listOf(eventsIn(t, admin, ""), "events")); n != 0 {
		t.Fatalf("%d events left", n)
	}
}

// POST /sources takes only CalDAV calendars a discovery with the given
// credentials returns (writable from the server); an ICS source is always
// exactly its feed.
func TestCalendarCreateSourceOnlyDiscovered(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	d := newDAV(t, caldavtest.Calendar{Slug: "work", Name: "Work"}, caldavtest.Calendar{Slug: "home", Name: "Home", ReadOnly: true})
	evil := newDAV(t, caldavtest.Calendar{Slug: "loot", Name: "Loot"})
	create := func(cals ...map[string]any) result {
		return admin.do("POST", adminCalPath+"/sources", map[string]any{"kind": "caldav", "name": "Konto",
			"url": d.srv.URL, "username": davUser, "password": davPass, "calendars": cals})
	}
	work := map[string]any{"url": d.calURL("work"), "name": "Work", "writable": true}
	for name, cal := range map[string]map[string]any{
		"foreign host": {"url": evil.calURL("loot"), "name": "Loot", "writable": true},
		"unknown path": {"url": d.srv.URL + "/calendars/user/nope/", "name": "Nope"},
	} {
		if r := create(work, cal); r.status != 400 || r.errCode() != CodeInvalidInput {
			t.Errorf("%s: %d %s", name, r.status, r.raw)
		}
	}
	if n := len(evil.fake.Requests()); n != 0 {
		t.Fatalf("foreign host got %d requests", n)
	}
	if srcs := listOf(admin.do("GET", adminCalPath+"/sources", nil), "sources"); len(srcs) != 0 {
		t.Fatalf("refused creates stored %v", srcs)
	}
	r := create(work, map[string]any{"url": d.calURL("home"), "name": "Home", "writable": true})
	if r.status != 201 {
		t.Fatalf("create: %d %s", r.status, r.raw)
	}
	for _, c := range r.body["calendars"].([]any) {
		if m := c.(map[string]any); m["name"] == "Home" && m["writable"] != false {
			t.Fatalf("home calendar writable from the request: %v", m)
		}
	}
	// ICS: the client's list is replaced by the feed itself.
	feed := "http://127.0.0.1:1/abo.ics"
	r = admin.do("POST", adminCalPath+"/sources", map[string]any{"kind": "ics", "name": "Abo", "url": feed,
		"calendars": []map[string]any{{"url": evil.calURL("loot"), "name": "Loot"}, {"url": feed, "name": "Zwei"}}})
	if r.status != 201 {
		t.Fatalf("create ics: %d %s", r.status, r.raw)
	}
	cals := r.body["calendars"].([]any)
	if len(cals) != 1 || cals[0].(map[string]any)["url"] != feed {
		t.Fatalf("ics calendars %v", cals)
	}
}

// Changed calendars and a re-entered password are synced at once by the
// scheduler, not only after the interval.
func TestCalendarSourceChangesResyncAtOnce(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.calendarSvc.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	admin, _ := e.signedIn("admin", true)
	d := newDAV(t, caldavtest.Calendar{Slug: "work", Name: "Work"}, caldavtest.Calendar{Slug: "home", Name: "Home"})
	d.fake.PutObject("home", "h.ics", timedEvent("h@x", "Daheim"))
	srcID, _ := newCalSource(t, admin, d, "work")
	waitFor := func(what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for !cond() {
			if time.Now().After(deadline) {
				t.Fatal(what)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	if evs := listOf(eventsIn(t, admin, ""), "events"); len(evs) != 0 {
		t.Fatalf("events before %v", evs)
	}
	r := admin.do("PATCH", adminCalPath+"/sources/"+srcID+"/calendars", map[string]any{"calendars": []map[string]any{
		{"url": d.calURL("work"), "name": "work"}, {"url": d.calURL("home"), "name": "home"}}})
	if r.status != 200 {
		t.Fatalf("set calendars: %d %s", r.status, r.raw)
	}
	waitFor("added calendar not synced at once", func() bool { return len(listOf(eventsIn(t, admin, ""), "events")) == 1 })
	if r := admin.do("PATCH", adminCalPath+"/sources/"+srcID, map[string]any{"password": "falsch"}); r.status != 200 {
		t.Fatalf("patch: %d %s", r.status, r.raw)
	}
	waitFor("new password not tried at once", func() bool {
		for _, s := range listOf(admin.do("GET", adminCalPath+"/sources", nil), "sources") {
			if s["id"] == srcID && s["last_error"] == "auth" {
				return true
			}
		}
		return false
	})
}
