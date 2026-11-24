package calendar

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"smarthome/internal/policy"
)

// vevent wraps one VEVENT; extra are further content lines.
func vevent(uid, summary string, extra ...string) string {
	lines := []string{"BEGIN:VCALENDAR", "VERSION:2.0", "BEGIN:VEVENT", "UID:" + uid, "SUMMARY:" + summary}
	lines = append(lines, extra...)
	lines = append(lines, "END:VEVENT", "END:VCALENDAR")
	return strings.Join(lines, "\r\n") + "\r\n"
}

func (f *fixture) objects(cal Calendar, objs ...Object) {
	f.t.Helper()
	if err := f.st.ReplaceObjects(f.ctx, cal.ID, objs, "ctag"); err != nil {
		f.t.Fatal(err)
	}
	if err := f.st.Materialize(f.ctx, cal.ID, time.UTC); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) occurrenceRows(cal Calendar) map[string]string {
	f.t.Helper()
	rows, err := f.db.QueryContext(f.ctx, `SELECT occ_key, start_utc FROM calendar_occurrences WHERE calendar_id = ?`, cal.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, s string
		if err := rows.Scan(&k, &s); err != nil {
			f.t.Fatal(err)
		}
		out[k] = s
	}
	return out
}

func (f *fixture) problems(cal Calendar) map[string]string {
	f.t.Helper()
	objs, err := f.st.Objects(f.ctx, cal.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	out := map[string]string{}
	for _, o := range objs {
		out[o.Href] = o.Problem
	}
	return out
}

func TestMaterializeWindowAndProblems(t *testing.T) {
	f := newFixture(t) // now = 2026-11-24 10:00 UTC; window 2026-10-25 .. 2027-12-28
	cal := f.calendar("Familie")
	f.objects(cal,
		Object{Href: "in.ics", UID: "in", ICS: vevent("in", "Drin", "DTSTART:20261201T100000Z", "DTEND:20261201T110000Z")},
		Object{Href: "old.ics", UID: "old", ICS: vevent("old", "Alt", "DTSTART:20250101T100000Z", "DTEND:20250101T110000Z")},
		Object{Href: "far.ics", UID: "far", ICS: vevent("far", "Fern", "DTSTART:20280101T100000Z", "DTEND:20280101T110000Z")},
		Object{Href: "week.ics", UID: "week", ICS: vevent("week", "Woche", "DTSTART:20261130T080000Z", "DTEND:20261130T090000Z", "RRULE:FREQ=WEEKLY;COUNT=3")},
		Object{Href: "hourly.ics", UID: "hourly", ICS: vevent("hourly", "Stuendlich", "DTSTART:20261201T080000Z", "DTEND:20261201T083000Z", "RRULE:FREQ=HOURLY")},
		Object{Href: "tz.ics", UID: "tz", ICS: vevent("tz", "Zone", "DTSTART;TZID=Mars/Olympus:20261202T080000", "DTEND;TZID=Mars/Olympus:20261202T090000")},
		Object{Href: "day.ics", UID: "day", ICS: vevent("day", "Tag", "DTSTART;VALUE=DATE:20261231", "DTEND;VALUE=DATE:20270102")},
		Object{Href: "bad.ics", UID: "bad", ICS: "not an icalendar"},
	)
	rows := f.occurrenceRows(cal)
	want := []string{"in", "week/20261130T080000Z", "week/20261207T080000Z", "week/20261214T080000Z", "hourly/20261201T080000Z", "tz", "day"}
	for _, k := range want {
		if _, ok := rows[k]; !ok {
			t.Errorf("missing occurrence %q in %v", k, rows)
		}
	}
	for _, k := range []string{"old", "far"} {
		if _, ok := rows[k]; ok {
			t.Errorf("occurrence %q outside the window stored", k)
		}
	}
	if len(rows) != len(want) {
		t.Errorf("rows = %v", rows)
	}
	pr := f.problems(cal)
	if pr["hourly.ics"] != ProblemRRuleUnsupported || pr["tz.ics"] != ProblemTZUnknown || pr["in.ics"] != "" || pr["week.ics"] != "" {
		t.Errorf("problems = %v", pr)
	}
	// All-day: local midnight of the platform zone as an instant.
	berlin, _ := time.LoadLocation("Europe/Berlin")
	if err := f.st.Materialize(f.ctx, cal.ID, berlin); err != nil {
		t.Fatal(err)
	}
	if got := f.occurrenceRows(cal)["day"]; !strings.HasPrefix(got, "2026-12-30T23:00:00") {
		t.Errorf("all-day start = %s, want 2026-12-30T23:00 UTC", got)
	}
	// Re-running replaces, never duplicates; a shifted clock moves the window.
	f.now = f.now.AddDate(1, 0, 0)
	if err := f.st.Materialize(f.ctx, cal.ID, time.UTC); err != nil {
		t.Fatal(err)
	}
	rows = f.occurrenceRows(cal)
	if _, ok := rows["in"]; ok {
		t.Error("expired occurrence kept")
	}
	if _, ok := rows["far"]; !ok {
		t.Errorf("window did not move: %v", rows)
	}
	if err := f.st.MaterializeAll(f.ctx, time.UTC); err != nil {
		t.Fatal(err)
	}
	if err := f.st.Materialize(f.ctx, "nope", time.UTC); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing calendar: %v", err)
	}
}

func TestObjectLimit(t *testing.T) {
	mk := func(n int) []Object {
		var objs []Object
		for i := 0; i < n; i++ {
			uid := fmt.Sprintf("e%05d", i)
			objs = append(objs, Object{Href: uid + ".ics", UID: uid, ICS: vevent(uid, "T", "DTSTART:20261201T100000Z", "DTEND:20261201T110000Z")})
		}
		return objs
	}
	f := newFixture(t)
	cal := f.calendar("Voll")
	f.objects(cal, mk(MaxObjects)...)
	got, _ := f.st.Objects(f.ctx, cal.ID)
	if len(got) != MaxObjects || got[len(got)-1].Problem != "" {
		t.Fatalf("exactly %d: kept %d, last problem %q", MaxObjects, len(got), got[len(got)-1].Problem)
	}
	f.objects(cal, mk(MaxObjects+1)...)
	got, _ = f.st.Objects(f.ctx, cal.ID)
	if len(got) != MaxObjects || got[0].Href != "e00000.ics" || got[len(got)-1].Href != fmt.Sprintf("e%05d.ics", MaxObjects-1) {
		t.Fatalf("kept %d objects, first %s", len(got), got[0].Href)
	}
	if got[len(got)-1].Problem != ProblemTruncated || got[0].Problem != "" {
		t.Errorf("problems first=%q last=%q", got[0].Problem, got[len(got)-1].Problem)
	}
}

func TestMaterializeAllContinuesOnError(t *testing.T) {
	f := newFixture(t)
	a := f.calendar("A")
	b := f.calendar("B")
	f.objects(a, Object{Href: "a.ics", UID: "a", ICS: vevent("a", "A", "DTSTART:20261201T100000Z", "DTEND:20261201T110000Z")})
	f.objects(b, Object{Href: "b.ics", UID: "b", ICS: vevent("b", "B", "DTSTART:20261201T100000Z", "DTEND:20261201T110000Z")})
	f.exec(`DELETE FROM calendar_occurrences`)
	// A trigger makes inserts into calendar A fail.
	f.exec(`CREATE TRIGGER fail_a BEFORE INSERT ON calendar_occurrences WHEN NEW.calendar_id = '` + a.ID + `'
		BEGIN SELECT RAISE(ABORT, 'boom'); END`)
	if err := f.st.MaterializeAll(f.ctx, time.UTC); err == nil {
		t.Fatal("expected error")
	}
	if len(f.occurrenceRows(b)) != 1 {
		t.Error("calendar B not materialized after A failed")
	}
}

// access fixture: calendar "Familie" (view for vu, edit for eu, private event),
// calendar "Privat" (nobody but admin).
func occFixture(t *testing.T) (*fixture, Calendar, Calendar) {
	f := newFixture(t)
	fam := f.calendar("Familie")
	priv := f.calendar("Privat")
	f.user("vu")
	f.user("eu")
	if err := f.st.SetAccess(f.ctx, fam.ID, []AccessEntry{{UserID: "vu", Level: LevelView}, {UserID: "eu", Level: LevelEdit}}); err != nil {
		t.Fatal(err)
	}
	f.objects(fam,
		Object{Href: "pub.ics", UID: "pub", ICS: vevent("pub", "Zahnarzt", "DTSTART:20261125T130000Z", "DTEND:20261125T140000Z", "LOCATION:Praxis", "DESCRIPTION:Notiz")},
		Object{Href: "sec.ics", UID: "sec", ICS: vevent("sec", "Therapie", "DTSTART:20261126T130000Z", "DTEND:20261126T140000Z", "LOCATION:Ort", "DESCRIPTION:Geheim", "CLASS:CONFIDENTIAL")},
		Object{Href: "rec.ics", UID: "rec", ICS: vevent("rec", "Woechentlich", "DTSTART:20261127T080000Z", "DTEND:20261127T090000Z", "RRULE:FREQ=WEEKLY;COUNT=2")},
	)
	f.objects(priv, Object{Href: "x.ics", UID: "x", ICS: vevent("x", "Fremd", "DTSTART:20261125T100000Z", "DTEND:20261125T110000Z")})
	return f, fam, priv
}

func TestOccurrencesFilterAndMask(t *testing.T) {
	f, fam, priv := occFixture(t)
	from := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)
	to := from.AddDate(0, 0, 20)
	titles := func(sub policy.Subject, ids ...string) []string {
		occ, err := f.st.Occurrences(f.ctx, sub, from, to, ids)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, o := range occ {
			out = append(out, o.Title)
		}
		return out
	}
	if got := titles(policy.Subject{UserID: "nobody"}); len(got) != 0 {
		t.Errorf("no access sees %v", got)
	}
	if got := titles(policy.Subject{UserID: "vu"}, priv.ID); len(got) != 0 {
		t.Errorf("foreign calendar id leaked %v", got)
	}
	if got := titles(policy.Subject{UserID: "vu", Disabled: true}); len(got) != 0 {
		t.Errorf("disabled sees %v", got)
	}
	if got := titles(policy.Subject{UserID: "admin", IsAdmin: true}); len(got) != 5 {
		t.Errorf("admin sees %v", got)
	}
	if got := titles(policy.Subject{UserID: "admin", IsAdmin: true}, fam.ID); len(got) != 4 {
		t.Errorf("admin filtered sees %v", got)
	}

	// Viewer: private masked, others intact, nothing editable.
	occ, _ := f.st.Occurrences(f.ctx, policy.Subject{UserID: "vu"}, from, to, nil)
	if len(occ) != 4 {
		t.Fatalf("viewer sees %d", len(occ))
	}
	for _, o := range occ {
		switch o.UID {
		case "sec":
			if !o.Private || o.Title != "" || o.Location != "" || o.Description != "" {
				t.Errorf("not masked: %+v", o)
			}
		case "pub":
			if o.Private || o.Title != "Zahnarzt" || o.Location != "Praxis" || o.Description != "Notiz" {
				t.Errorf("pub: %+v", o)
			}
		}
		if o.Editable {
			t.Errorf("viewer: editable %+v", o)
		}
	}
	// Editor: unmasked; editable only for one-off events in writable CalDAV calendars.
	occ, _ = f.st.Occurrences(f.ctx, policy.Subject{UserID: "eu"}, from, to, nil)
	for _, o := range occ {
		wantEdit := !o.Recurring
		if o.Editable != wantEdit {
			t.Errorf("editable(%s) = %v", o.Key, o.Editable)
		}
		if o.UID == "sec" && (o.Private || o.Title != "Therapie" || o.Description != "Geheim") {
			t.Errorf("editor masked: %+v", o)
		}
		if o.CalendarName != "Familie" {
			t.Errorf("calendar name %q", o.CalendarName)
		}
	}
	// Read-only calendar or ICS source: never editable even with edit.
	f.exec(`UPDATE calendars SET writable = 0 WHERE id = ?`, fam.ID)
	occ, _ = f.st.Occurrences(f.ctx, policy.Subject{UserID: "eu"}, from, to, nil)
	for _, o := range occ {
		if o.Editable {
			t.Errorf("read-only calendar editable: %+v", o)
		}
	}
	f.exec(`UPDATE calendars SET writable = 1 WHERE id = ?`, fam.ID)
	f.exec(`UPDATE calendar_sources SET kind = 'ics' WHERE id = ?`, fam.SourceID)
	occ, _ = f.st.Occurrences(f.ctx, policy.Subject{UserID: "eu"}, from, to, nil)
	for _, o := range occ {
		if o.Editable {
			t.Errorf("ICS editable: %+v", o)
		}
	}
	// Range: only what overlaps [from,to).
	occ, _ = f.st.Occurrences(f.ctx, policy.Subject{IsAdmin: true, UserID: "a"}, time.Date(2026, 11, 26, 13, 30, 0, 0, time.UTC), time.Date(2026, 11, 26, 13, 31, 0, 0, time.UTC), nil)
	if len(occ) != 1 || occ[0].UID != "sec" {
		t.Errorf("range = %+v", occ)
	}
}

func TestOccurrencesSortOrder(t *testing.T) {
	f := newFixture(t)
	b := f.calendar("Bravo")
	a := f.calendar("alpha")
	day := "DTSTART;VALUE=DATE:20261201"
	f.objects(b,
		Object{Href: "1.ics", UID: "1", ICS: vevent("1", "zeta", "DTSTART:20261201T000000Z", "DTEND:20261201T010000Z")},
		Object{Href: "2.ics", UID: "2", ICS: vevent("2", "Same", "DTSTART:20261201T090000Z", "DTEND:20261201T100000Z")},
		Object{Href: "3.ics", UID: "3", ICS: vevent("3", "Ganz", day, "DTEND;VALUE=DATE:20261202")},
		Object{Href: "4.ics", UID: "4", ICS: vevent("4", "Fruehe", "DTSTART:20261130T220000Z", "DTEND:20261130T230000Z")},
	)
	f.objects(a,
		Object{Href: "5.ics", UID: "5", ICS: vevent("5", "same", "DTSTART:20261201T090000Z", "DTEND:20261201T100000Z")},
		Object{Href: "6.ics", UID: "6", ICS: vevent("6", "Alpha", "DTSTART:20261201T090000Z", "DTEND:20261201T100000Z")},
	)
	occ, err := f.st.Occurrences(f.ctx, policy.Subject{UserID: "a", IsAdmin: true},
		time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC), nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, o := range occ {
		got = append(got, o.UID)
	}
	// 4 (earlier), 3 (all-day before the 00:00 timed 1), 1, then at 09:00:
	// Alpha(6), same(5, alpha) before Same(2, Bravo) by calendar name.
	want := []string{"4", "3", "1", "6", "5", "2"}
	if !slices.Equal(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
}

func TestMaterializeOccurrenceBudget(t *testing.T) {
	f := newFixture(t)
	cal := f.calendar("Viel")
	var objs []Object
	for i := 0; i < 140; i++ {
		uid := fmt.Sprintf("d%03d", i)
		objs = append(objs, Object{Href: uid + ".ics", UID: uid,
			ICS: vevent(uid, "T", "DTSTART:20261201T080000Z", "DTEND:20261201T090000Z", "RRULE:FREQ=DAILY;COUNT=1000")})
	}
	f.objects(cal, objs...)
	var n int
	if err := f.db.QueryRowContext(f.ctx, `SELECT COUNT(*) FROM calendar_occurrences WHERE calendar_id = ?`, cal.ID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != MaxOccurrencesPerCalendar {
		t.Fatalf("occurrences = %d, want %d", n, MaxOccurrencesPerCalendar)
	}
	pr := f.problems(cal)
	flagged := 0
	for _, p := range pr {
		if p == ProblemTruncated {
			flagged++
		}
	}
	if flagged == 0 {
		t.Errorf("no object flagged truncated: %v", pr)
	}
}

func TestReplaceObjectsOversizedObject(t *testing.T) {
	f := newFixture(t)
	cal := f.calendar("Gross")
	big := vevent("big", "Gross", "DTSTART:20261201T100000Z", "DTEND:20261201T110000Z", "DESCRIPTION:"+strings.Repeat("x", MaxObjectBytes))
	f.objects(cal,
		Object{Href: "big.ics", UID: "big", ICS: big},
		Object{Href: "ok.ics", UID: "ok", ICS: vevent("ok", "Klein", "DTSTART:20261201T100000Z", "DTEND:20261201T110000Z")},
	)
	objs, _ := f.st.Objects(f.ctx, cal.ID)
	if len(objs) != 2 || objs[0].ICS != "" || objs[0].Problem != ProblemTruncated || objs[1].Problem != "" {
		t.Fatalf("objects = %+v", objs)
	}
	if rows := f.occurrenceRows(cal); len(rows) != 1 {
		t.Errorf("rows = %v", rows)
	}
}

func TestMaterializeObjectsIsolated(t *testing.T) {
	f := newFixture(t)
	cal := f.calendar("Iso")
	f.objects(cal,
		Object{Href: "a.ics", UID: "u", ICS: vevent("u", "Serie", "DTSTART:20261201T080000Z", "DTEND:20261201T090000Z", "RRULE:FREQ=DAILY;COUNT=3")},
		Object{Href: "b.ics", UID: "u", ICS: vevent("u", "Weg", "RECURRENCE-ID:20261202T080000Z", "DTSTART:20261202T080000Z", "DTEND:20261202T090000Z", "STATUS:CANCELLED")},
	)
	rows := f.occurrenceRows(cal)
	if len(rows) != 3 {
		t.Fatalf("rows = %v", rows)
	}
	var href string
	if err := f.db.QueryRowContext(f.ctx, `SELECT href FROM calendar_occurrences WHERE calendar_id = ? AND occ_key LIKE '%20261202%'`, cal.ID).Scan(&href); err != nil || href != "a.ics" {
		t.Fatalf("href = %q, %v", href, err)
	}
}

func TestRemoteCalendarURLValidation(t *testing.T) {
	f := newFixture(t)
	for _, u := range []string{"javascript:alert(1)", "file:///etc/passwd", "ftp://x/c", "https://u:p@host/c/", "/relative/", "webcal://host/c.ics"} {
		_, err := f.st.CreateSource(f.ctx, Source{Kind: KindCalDAV, Name: "x", URL: "https://example.org/"}, nil,
			[]RemoteCalendar{{RemoteURL: u, Name: "c"}})
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("caldav calendar %q: %v", u, err)
		}
	}
	if _, err := f.st.CreateSource(f.ctx, Source{Kind: KindCalDAV, Name: "lan", URL: "http://192.168.1.5/dav/"}, nil,
		[]RemoteCalendar{{RemoteURL: "http://192.168.1.5/dav/c/", Name: "c"}}); err != nil {
		t.Errorf("LAN url rejected: %v", err)
	}
	if _, err := f.st.CreateSource(f.ctx, Source{Kind: KindICS, Name: "u", URL: "https://u:p@host/a.ics"}, nil, nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("userinfo source url: %v", err)
	}
}

func TestCalendarProblemsDistinctSorted(t *testing.T) {
	f := newFixture(t)
	bad := f.calendar("Problem")
	f.objects(bad,
		Object{Href: "h1.ics", UID: "h1", ICS: vevent("h1", "A", "DTSTART:20261201T080000Z", "DTEND:20261201T083000Z", "RRULE:FREQ=HOURLY")},
		Object{Href: "h2.ics", UID: "h2", ICS: vevent("h2", "B", "DTSTART:20261202T080000Z", "DTEND:20261202T083000Z", "RRULE:FREQ=HOURLY")},
		Object{Href: "tz.ics", UID: "tz", ICS: vevent("tz", "Z", "DTSTART;TZID=Mars/Olympus:20261202T080000", "DTEND;TZID=Mars/Olympus:20261202T090000")},
	)
	ok := f.calendar("Fein")
	f.objects(ok, Object{Href: "in.ics", UID: "in", ICS: vevent("in", "Drin", "DTSTART:20261201T100000Z", "DTEND:20261201T110000Z")})
	got, err := f.st.CalendarProblems(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{ProblemRRuleUnsupported, ProblemTZUnknown}
	if len(got) != 1 || !slices.Equal(got[bad.ID], want) {
		t.Fatalf("problems = %v, want only %s: %v", got, bad.ID, want)
	}
}
