package calendar

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"smarthome/internal/policy"
	"smarthome/internal/secrets"
	"smarthome/internal/store"
)

type fixture struct {
	t   *testing.T
	db  *store.DB
	st  *Store
	box *secrets.Box
	now time.Time
	ctx context.Context
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	box, err := secrets.LoadOrCreate(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, db: db, box: box, now: time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC), ctx: context.Background()}
	f.st = NewStore(db, box, func() time.Time { return f.now })
	return f
}

func (f *fixture) exec(q string, args ...any) {
	f.t.Helper()
	if _, err := f.db.ExecContext(f.ctx, q, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) user(id string) {
	f.exec(`INSERT INTO users(id, username, display_name, kind, created_at) VALUES (?,?,?,'person',?)`,
		id, id, id, store.FormatTime(f.now))
}

func (f *fixture) role(id string) {
	f.exec(`INSERT INTO roles(id, name, created_at) VALUES (?,?,?)`, id, id, store.FormatTime(f.now))
}

func (f *fixture) source(kind, name string, cals ...RemoteCalendar) Source {
	f.t.Helper()
	s, err := f.st.CreateSource(f.ctx, Source{Kind: kind, Name: name, URL: "https://example.org/" + name}, nil, cals)
	if err != nil {
		f.t.Fatal(err)
	}
	return s
}

// calendar creates a CalDAV source with one writable calendar.
func (f *fixture) calendar(name string) Calendar {
	f.t.Helper()
	s := f.source(KindCalDAV, "src-"+name, RemoteCalendar{RemoteURL: "https://example.org/" + name + "/", Name: name, Writable: true})
	cs, err := f.st.ListCalendars(f.ctx, s.ID)
	if err != nil || len(cs) != 1 {
		f.t.Fatalf("calendars: %v %v", cs, err)
	}
	return cs[0]
}

func TestSourceSecretSealed(t *testing.T) {
	f := newFixture(t)
	pw := "geheim-app-passwort"
	s, err := f.st.CreateSource(f.ctx, Source{Kind: KindCalDAV, Name: "iCloud", URL: "https://caldav.icloud.com", Username: "me"}, &pw, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !s.HasSecret {
		t.Fatal("HasSecret false")
	}
	var raw string
	if err := f.db.QueryRowContext(f.ctx, `SELECT secret FROM calendar_sources WHERE id = ?`, s.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if raw == "" || strings.Contains(raw, pw) {
		t.Fatalf("stored secret not sealed: %q", raw)
	}
	if got, err := f.st.SourceSecret(f.ctx, s.ID); err != nil || got != pw {
		t.Fatalf("SourceSecret = %q, %v", got, err)
	}
	// nil keeps, "" clears.
	name := "iCloud 2"
	if s, err = f.st.UpdateSource(f.ctx, s.ID, SourcePatch{Name: &name}); err != nil || !s.HasSecret {
		t.Fatalf("keep: %+v %v", s, err)
	}
	empty := ""
	if s, err = f.st.UpdateSource(f.ctx, s.ID, SourcePatch{Password: &empty}); err != nil || s.HasSecret {
		t.Fatalf("clear: %+v %v", s, err)
	}
	if got, _ := f.st.SourceSecret(f.ctx, s.ID); got != "" {
		t.Fatalf("secret after clear = %q", got)
	}
	// An unreadable sealed value.
	f.exec(`UPDATE calendar_sources SET secret = 'v1:garbage' WHERE id = ?`, s.ID)
	if _, err := f.st.SourceSecret(f.ctx, s.ID); !errors.Is(err, ErrSecretUnreadable) {
		t.Fatalf("err = %v", err)
	}
}

func TestLevelDecision(t *testing.T) {
	entries := []AccessEntry{
		{UserID: "u1", Level: LevelView},
		{RoleID: "r1", Level: LevelEdit},
		{RoleID: "r2", Level: LevelView},
	}
	cases := []struct {
		name string
		sub  policy.Subject
		want Level
	}{
		{"admin", policy.Subject{UserID: "x", IsAdmin: true}, LevelEdit},
		{"disabled admin", policy.Subject{UserID: "x", IsAdmin: true, Disabled: true}, LevelNone},
		{"user entry beats role", policy.Subject{UserID: "u1", RoleIDs: []string{"r1"}}, LevelView},
		{"highest role", policy.Subject{UserID: "u2", RoleIDs: []string{"r2", "r1"}}, LevelEdit},
		{"single role", policy.Subject{UserID: "u2", RoleIDs: []string{"r2"}}, LevelView},
		{"none", policy.Subject{UserID: "u3", RoleIDs: []string{"r9"}}, LevelNone},
	}
	for _, c := range cases {
		if got := Decide(entries, c.sub); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}

	f := newFixture(t)
	cal := f.calendar("Familie")
	f.user("u1")
	f.role("r1")
	if err := f.st.SetAccess(f.ctx, cal.ID, []AccessEntry{{UserID: "u1", Level: LevelView}, {RoleID: "r1", Level: LevelEdit}}); err != nil {
		t.Fatal(err)
	}
	if lvl, err := f.st.LevelFor(f.ctx, policy.Subject{UserID: "u1", RoleIDs: []string{"r1"}}, cal.ID); err != nil || lvl != LevelView {
		t.Fatalf("LevelFor = %q, %v", lvl, err)
	}
	if _, err := f.st.LevelFor(f.ctx, policy.Subject{UserID: "u1"}, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing calendar: %v", err)
	}
	vis, err := f.st.VisibleCalendars(f.ctx, policy.Subject{UserID: "u9"})
	if err != nil || len(vis) != 0 {
		t.Fatalf("visible = %v, %v", vis, err)
	}
	vis, _ = f.st.VisibleCalendars(f.ctx, policy.Subject{UserID: "u1"})
	if len(vis) != 1 || vis[0].Level != LevelView {
		t.Fatalf("visible = %+v", vis)
	}
	for _, bad := range [][]AccessEntry{
		{{Level: LevelView}},
		{{UserID: "u1", RoleID: "r1", Level: LevelView}},
		{{UserID: "u1", Level: "complete"}},
		{{UserID: "u1", Level: LevelView}, {UserID: "u1", Level: LevelEdit}},
		{{UserID: "ghost", Level: LevelView}},
	} {
		if err := f.st.SetAccess(f.ctx, cal.ID, bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("SetAccess(%v) = %v", bad, err)
		}
	}
	all, err := f.st.AllAccess(f.ctx)
	if err != nil || len(all[cal.ID]) != 2 {
		t.Fatalf("AllAccess = %v, %v", all, err)
	}
}

func TestCalendarLimits(t *testing.T) {
	f := newFixture(t)
	for i := 0; i < MaxSources; i++ {
		f.source(KindICS, fmt.Sprintf("abo%02d", i))
	}
	if _, err := f.st.CreateSource(f.ctx, Source{Kind: KindICS, Name: "zu viel", URL: "https://example.org/x"}, nil, nil); !errors.Is(err, ErrLimit) {
		t.Fatalf("21st source: %v", err)
	}
	srcs, _ := f.st.ListSources(f.ctx)
	if len(srcs) != MaxSources {
		t.Fatalf("sources = %d", len(srcs))
	}
	if err := f.st.DeleteSource(f.ctx, srcs[0].ID); err != nil {
		t.Fatal(err)
	}
	// 19 calendars exist; one CalDAV source can bring 31 more, not 32.
	mk := func(n int) []RemoteCalendar {
		var rcs []RemoteCalendar
		for i := 0; i < n; i++ {
			rcs = append(rcs, RemoteCalendar{RemoteURL: fmt.Sprintf("https://example.org/c%d/", i), Name: fmt.Sprintf("C%d", i)})
		}
		return rcs
	}
	if _, err := f.st.CreateSource(f.ctx, Source{Kind: KindCalDAV, Name: "big", URL: "https://example.org/b"}, nil, mk(32)); !errors.Is(err, ErrLimit) {
		t.Fatalf("32 calendars: %v", err)
	}
	if srcs, _ := f.st.ListSources(f.ctx); len(srcs) != MaxSources-1 {
		t.Fatal("failed create left a source behind")
	}
	s, err := f.st.CreateSource(f.ctx, Source{Kind: KindCalDAV, Name: "big", URL: "https://example.org/b"}, nil, mk(31))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.st.SetCalendars(f.ctx, s.ID, mk(32)); !errors.Is(err, ErrLimit) {
		t.Fatalf("SetCalendars over limit: %v", err)
	}
	if cs, _ := f.st.ListCalendars(f.ctx, s.ID); len(cs) != 31 {
		t.Fatalf("calendars changed on ErrLimit: %d", len(cs))
	}
	if err := f.st.SetCalendars(f.ctx, s.ID, mk(2)); err != nil {
		t.Fatal(err)
	}
	if cs, _ := f.st.ListCalendars(f.ctx, s.ID); len(cs) != 2 || cs[0].Name != "C0" || cs[1].Name != "C1" {
		t.Fatalf("calendars = %+v", cs)
	}

	// Validation of name and color.
	c, _ := f.st.ListCalendars(f.ctx, s.ID)
	long := strings.Repeat("x", MaxCalNameLen+1)
	bad := "red"
	empty := ""
	good := "#AABBCC"
	for _, p := range []CalendarPatch{{Name: &empty}, {Name: &long}, {Color: &bad}} {
		if _, err := f.st.UpdateCalendar(f.ctx, c[0].ID, p); !errors.Is(err, ErrInvalid) {
			t.Errorf("patch %+v: %v", p, err)
		}
	}
	u, err := f.st.UpdateCalendar(f.ctx, c[0].ID, CalendarPatch{Color: &good})
	if err != nil || u.Color != "#aabbcc" {
		t.Fatalf("color: %+v %v", u, err)
	}
	if u, err = f.st.UpdateCalendar(f.ctx, c[0].ID, CalendarPatch{Color: &empty}); err != nil || u.Color != "" {
		t.Fatalf("clear color: %+v %v", u, err)
	}
	if _, err := f.st.CreateSource(f.ctx, Source{Kind: KindICS, Name: "a", URL: "https://x", IntervalMin: 4}, nil, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("interval: %v", err)
	}
}

func TestDeleteSourceCascades(t *testing.T) {
	f := newFixture(t)
	cal := f.calendar("Familie")
	f.user("u1")
	if err := f.st.SetAccess(f.ctx, cal.ID, []AccessEntry{{UserID: "u1", Level: LevelView}}); err != nil {
		t.Fatal(err)
	}
	if err := f.st.ReplaceObjects(f.ctx, cal.ID, []Object{{Href: "a.ics", UID: "a", ICS: vevent("a", "Termin", "DTSTART:20261201T100000Z", "DTEND:20261201T110000Z")}}, "c1"); err != nil {
		t.Fatal(err)
	}
	if err := f.st.Materialize(f.ctx, cal.ID, time.UTC); err != nil {
		t.Fatal(err)
	}
	if err := f.st.DeleteSource(f.ctx, cal.SourceID); err != nil {
		t.Fatal(err)
	}
	for _, tbl := range []string{"calendar_sources", "calendars", "calendar_access", "calendar_objects", "calendar_occurrences"} {
		var n int
		if err := f.db.QueryRowContext(f.ctx, `SELECT COUNT(*) FROM `+tbl).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s: %d rows left (%v)", tbl, n, err)
		}
	}
	if err := f.st.DeleteSource(f.ctx, cal.SourceID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}

func TestUpdateICSSourceURLMovesCalendar(t *testing.T) {
	f := newFixture(t)
	src := f.source(KindICS, "Muell")
	u := "https://example.org/neu.ics"
	if _, err := f.st.UpdateSource(f.ctx, src.ID, SourcePatch{URL: &u}); err != nil {
		t.Fatal(err)
	}
	cs, _ := f.st.ListCalendars(f.ctx, src.ID)
	if len(cs) != 1 || cs[0].RemoteURL != u {
		t.Fatalf("calendars = %+v", cs)
	}
}

// The old feed's validators must not be sent to a new ICS URL (it could
// answer 304 forever); an unchanged URL keeps them.
func TestUpdateICSSourceURLResetsFeedTag(t *testing.T) {
	f := newFixture(t)
	src := f.source(KindICS, "Muell")
	f.exec(`UPDATE calendars SET ctag = 'etag-1|lm-1' WHERE source_id = ?`, src.ID)
	ctag := func() string {
		t.Helper()
		cs, err := f.st.ListCalendars(f.ctx, src.ID)
		if err != nil || len(cs) != 1 {
			t.Fatalf("calendars: %v %v", cs, err)
		}
		return cs[0].CTag
	}
	same := src.URL
	if _, err := f.st.UpdateSource(f.ctx, src.ID, SourcePatch{URL: &same}); err != nil {
		t.Fatal(err)
	}
	if got := ctag(); got != "etag-1|lm-1" {
		t.Fatalf("same url: ctag = %q", got)
	}
	u := "https://example.org/neu.ics"
	if _, err := f.st.UpdateSource(f.ctx, src.ID, SourcePatch{URL: &u}); err != nil {
		t.Fatal(err)
	}
	if got := ctag(); got != "" {
		t.Fatalf("new url: ctag = %q, want empty", got)
	}
}

func TestUpdateSourceDropsSecretOnNewTarget(t *testing.T) {
	f := newFixture(t)
	pw := "geheim"
	mk := func() Source {
		s, err := f.st.CreateSource(f.ctx, Source{Kind: KindCalDAV, Name: "S" + ulid(), URL: "https://a.example.org", Username: "me"}, &pw, nil)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	newURL, newUser, sameURL, sameUser, newPW := "https://evil.example.org", "other", "https://a.example.org", "me", "neu"
	for name, c := range map[string]struct {
		patch SourcePatch
		keep  bool
	}{
		"new url":             {SourcePatch{URL: &newURL}, false},
		"new username":        {SourcePatch{Username: &newUser}, false},
		"new url with new pw": {SourcePatch{URL: &newURL, Password: &newPW}, true},
		"same url and user":   {SourcePatch{URL: &sameURL, Username: &sameUser}, true},
	} {
		s := mk()
		got, err := f.st.UpdateSource(f.ctx, s.ID, c.patch)
		if err != nil || got.HasSecret != c.keep {
			t.Errorf("%s: HasSecret = %v, %v; want %v", name, got.HasSecret, err, c.keep)
		}
	}
}

var sourceSeq int

func ulid() string { sourceSeq++; return fmt.Sprint(sourceSeq) }
