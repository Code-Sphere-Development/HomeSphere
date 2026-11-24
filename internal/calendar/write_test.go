package calendar

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"smarthome/internal/calendar/caldavtest"
	"smarthome/internal/calendar/ical"
	"smarthome/internal/events"
	"smarthome/internal/policy"
)

func strp(s string) *string { return &s }

func TestCreateEventWritesAndSyncs(t *testing.T) {
	e := newSvcEnv(t, nil)
	ch, cancel := e.bus.Subscribe(4, events.KindCalendarsChanged)
	defer cancel()
	src, cals := e.davSource("Konto", pw(davPass), "work")
	work := cals["work"]
	start := time.Date(2026, 11, 25, 9, 0, 0, 0, time.UTC)
	uid, err := e.svc.CreateEvent(e.ctx, admin, work.ID, ical.NewEvent{Title: "  Zahnarzt ", Location: "Praxis",
		Start: start, End: start.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(uid, "@homesphere") || len(uid) != 26+len("@homesphere") {
		t.Fatalf("uid = %q", uid)
	}
	ics, _, ok := e.fake.Object("work", uid+".ics")
	if !ok || !strings.Contains(ics, "SUMMARY:Zahnarzt\r\n") || !strings.Contains(ics, "UID:"+uid) {
		t.Fatalf("server object = %q, %v", ics, ok)
	}
	// Synced right away: stored, expanded, announced.
	if rows := e.occurrenceRows(work); !strings.HasPrefix(rows[uid], "2026-11-25T09:00:00") {
		t.Fatalf("occurrences = %v", rows)
	}
	if ev := recv(t, ch); ev.Payload.(ChangedEvent).CalendarIDs[0] != work.ID {
		t.Fatalf("announced %+v", ev.Payload)
	}
	if s := e.getSource(src.ID); s.LastSyncAt == nil {
		t.Fatal("sync after write not recorded")
	}

	// All-day: End is the last day (inclusive), stored exclusive.
	day := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	uid2, err := e.svc.CreateEvent(e.ctx, admin, work.ID, ical.NewEvent{Title: "Urlaub", AllDay: true, Start: day, End: day})
	if err != nil {
		t.Fatal(err)
	}
	ics, _, _ = e.fake.Object("work", uid2+".ics")
	if !strings.Contains(ics, "DTSTART;VALUE=DATE:20261127") || !strings.Contains(ics, "DTEND;VALUE=DATE:20261128") {
		t.Fatalf("all-day object = %q", ics)
	}

	for name, ne := range map[string]ical.NewEvent{
		"empty title":     {Title: " ", Start: start, End: start.Add(time.Hour)},
		"long title":      {Title: strings.Repeat("x", 201), Start: start, End: start.Add(time.Hour)},
		"long location":   {Title: "a", Location: strings.Repeat("x", 201), Start: start, End: start.Add(time.Hour)},
		"long text":       {Title: "a", Description: strings.Repeat("x", 4001), Start: start, End: start.Add(time.Hour)},
		"end at start":    {Title: "a", Start: start, End: start},
		"all-day reverse": {Title: "a", AllDay: true, Start: day, End: day.AddDate(0, 0, -1)},
	} {
		if _, err := e.svc.CreateEvent(e.ctx, admin, work.ID, ne); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
}

// oneOffEnv is a synced calendar holding the one-off event "x".
func oneOffEnv(t *testing.T) (*svcEnv, Source, Calendar) {
	e := newSvcEnv(t, nil)
	src, cals := e.davSource("Konto", pw(davPass), "work")
	e.fake.PutObject("work", "x.ics", timed("x", "Alt", "20261125T100000Z", "20261125T110000Z", "X-FOO;A=b:keep me"))
	if err := e.sync(src.ID); err != nil {
		t.Fatal(err)
	}
	return e, src, cals["work"]
}

func TestUpdateEventConflict(t *testing.T) {
	e, _, work := oneOffEnv(t)
	// Changed on the server after our sync.
	e.fake.PutObject("work", "x.ics", timed("x", "Woanders", "20261125T100000Z", "20261125T110000Z"))
	err := e.svc.UpdateEvent(e.ctx, admin, work.ID, "x", ical.EventPatch{Title: strp("Mein Titel")})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("err = %v, want ErrConflict", err)
	}
	if ics, _, _ := e.fake.Object("work", "x.ics"); !strings.Contains(ics, "SUMMARY:Woanders") {
		t.Fatalf("server object overwritten: %q", ics)
	}
	occ, _ := e.st.Occurrences(e.ctx, admin, e.now, e.now.Add(48*time.Hour), nil)
	if len(occ) != 1 || occ[0].Title != "Woanders" {
		t.Fatalf("not synced after conflict: %+v", occ)
	}

	// With the fresh copy the update goes through.
	newStart := time.Date(2026, 11, 25, 14, 0, 0, 0, time.UTC)
	newEnd := newStart.Add(time.Hour)
	if err := e.svc.UpdateEvent(e.ctx, admin, work.ID, "x", ical.EventPatch{Title: strp("Mein Titel"),
		Start: &newStart, End: &newEnd}); err != nil {
		t.Fatal(err)
	}
	ics, _, _ := e.fake.Object("work", "x.ics")
	if !strings.Contains(ics, "SUMMARY:Mein Titel") || !strings.Contains(ics, "SEQUENCE:1") {
		t.Fatalf("server object = %q", ics)
	}
	occ, _ = e.st.Occurrences(e.ctx, admin, e.now, e.now.Add(48*time.Hour), nil)
	if len(occ) != 1 || occ[0].Title != "Mein Titel" || !occ[0].Start.Equal(newStart) {
		t.Fatalf("occurrences = %+v", occ)
	}

	// Moving the start past the end is refused.
	late := time.Date(2026, 11, 25, 16, 0, 0, 0, time.UTC)
	if err := e.svc.UpdateEvent(e.ctx, admin, work.ID, "x", ical.EventPatch{Start: &late}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("start after end: err = %v", err)
	}
}

func TestUpdateKeepsForeignLinesAndDeletes(t *testing.T) {
	e, _, work := oneOffEnv(t)
	if err := e.svc.UpdateEvent(e.ctx, admin, work.ID, "x", ical.EventPatch{Location: strp("Küche")}); err != nil {
		t.Fatal(err)
	}
	ics, _, _ := e.fake.Object("work", "x.ics")
	if !strings.Contains(ics, "X-FOO;A=b:keep me") || !strings.Contains(ics, "LOCATION:Küche") {
		t.Fatalf("server object = %q", ics)
	}
	if err := e.svc.DeleteEvent(e.ctx, admin, work.ID, "x"); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := e.fake.Object("work", "x.ics"); ok {
		t.Fatal("object still on the server")
	}
	if rows := e.occurrenceRows(work); len(rows) != 0 {
		t.Fatalf("occurrences after delete = %v", rows)
	}
	if err := e.svc.DeleteEvent(e.ctx, admin, work.ID, "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete again: err = %v", err)
	}
}

func TestUpdateRecurringRefused(t *testing.T) {
	e := newSvcEnv(t, nil)
	src, cals := e.davSource("Konto", pw(davPass), "work")
	work := cals["work"]
	e.fake.PutObject("work", "r.ics", timed("r", "Jour fixe", "20261125T100000Z", "20261125T110000Z", "RRULE:FREQ=WEEKLY"))
	e.fake.PutObject("work", "d1.ics", timed("d", "Doppelt", "20261126T100000Z", "20261126T110000Z"))
	e.fake.PutObject("work", "d2.ics", timed("d", "Doppelt", "20261127T100000Z", "20261127T110000Z"))
	if err := e.sync(src.ID); err != nil {
		t.Fatal(err)
	}
	before := len(e.fake.Requests())
	if err := e.svc.UpdateEvent(e.ctx, admin, work.ID, "r", ical.EventPatch{Title: strp("x")}); !errors.Is(err, ErrRecurring) {
		t.Fatalf("update recurring: %v", err)
	}
	if err := e.svc.DeleteEvent(e.ctx, admin, work.ID, "r"); !errors.Is(err, ErrRecurring) {
		t.Fatalf("delete recurring: %v", err)
	}
	if err := e.svc.UpdateEvent(e.ctx, admin, work.ID, "d", ical.EventPatch{Title: strp("x")}); !errors.Is(err, ErrAmbiguous) {
		t.Fatalf("update ambiguous: %v", err)
	}
	if err := e.svc.UpdateEvent(e.ctx, admin, work.ID, "nope", ical.EventPatch{Title: strp("x")}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update unknown: %v", err)
	}
	if n := len(e.fake.Requests()); n != before {
		t.Fatalf("%d requests sent for refused writes", n-before)
	}
}

func TestWriteNeedsEdit(t *testing.T) {
	e, _, work := oneOffEnv(t)
	e.user("viewer")
	e.user("editor")
	e.user("stranger")
	if err := e.st.SetAccess(e.ctx, work.ID, []AccessEntry{{UserID: "viewer", Level: LevelView},
		{UserID: "editor", Level: LevelEdit}}); err != nil {
		t.Fatal(err)
	}
	viewer, editor := policy.Subject{UserID: "viewer"}, policy.Subject{UserID: "editor"}
	start := time.Date(2026, 11, 25, 9, 0, 0, 0, time.UTC)
	ne := ical.NewEvent{Title: "Neu", Start: start, End: start.Add(time.Hour)}

	if _, err := e.svc.CreateEvent(e.ctx, policy.Subject{UserID: "stranger"}, work.ID, ne); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stranger: %v", err)
	}
	if _, err := e.svc.CreateEvent(e.ctx, policy.Subject{UserID: "editor", Disabled: true}, work.ID, ne); !errors.Is(err, ErrNotFound) {
		t.Fatalf("disabled editor: %v", err)
	}
	if _, err := e.svc.CreateEvent(e.ctx, viewer, work.ID, ne); !errors.Is(err, ErrForbidden) {
		t.Fatalf("viewer create: %v", err)
	}
	if err := e.svc.UpdateEvent(e.ctx, viewer, work.ID, "x", ical.EventPatch{Title: strp("y")}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("viewer update: %v", err)
	}
	if err := e.svc.DeleteEvent(e.ctx, viewer, work.ID, "x"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("viewer delete: %v", err)
	}
	if _, err := e.svc.CreateEvent(e.ctx, editor, "missing", ne); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing calendar: %v", err)
	}
	if err := e.svc.UpdateEvent(e.ctx, editor, work.ID, "x", ical.EventPatch{Title: strp("Vom Editor")}); err != nil {
		t.Fatalf("editor update: %v", err)
	}

	// A calendar the server does not let us write, and an ICS subscription.
	if err := e.st.SetCalendars(e.ctx, work.SourceID, []RemoteCalendar{{RemoteURL: work.RemoteURL, Writable: false}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.CreateEvent(e.ctx, editor, work.ID, ne); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("read-only calendar: %v", err)
	}
	ics, err := e.st.CreateSource(e.ctx, Source{Kind: KindICS, Name: "Abo", URL: e.srv.URL + "/feed.ics"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	icsCals, _ := e.st.ListCalendars(e.ctx, ics.ID)
	if _, err := e.svc.CreateEvent(e.ctx, admin, icsCals[0].ID, ne); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("ics calendar: %v", err)
	}
}

func TestUpdateGoneOnServerConflicts(t *testing.T) {
	e, _, work := oneOffEnv(t)
	objPath := e.fake.CalendarPath("work") + "x.ics"
	e.fake.SetFailure(objPath, caldavtest.Failure{Status: http.StatusNotFound})
	e.fake.DeleteObject("work", "x.ics")
	if err := e.svc.UpdateEvent(e.ctx, admin, work.ID, "x", ical.EventPatch{Title: strp("y")}); !errors.Is(err, ErrConflict) {
		t.Fatalf("err = %v, want ErrConflict", err)
	}
	if rows := e.occurrenceRows(work); len(rows) != 0 {
		t.Fatalf("not synced after conflict: %v", rows)
	}
}

func TestUpdateDoesNotChangeCallerStrings(t *testing.T) {
	e, _, work := oneOffEnv(t)
	title, loc := "  Neu  ", " Ort "
	if err := e.svc.UpdateEvent(e.ctx, admin, work.ID, "x", ical.EventPatch{Title: &title, Location: &loc}); err != nil {
		t.Fatal(err)
	}
	if title != "  Neu  " || loc != " Ort " {
		t.Fatalf("caller strings changed: %q %q", title, loc)
	}
	if ics, _, _ := e.fake.Object("work", "x.ics"); !strings.Contains(ics, "SUMMARY:Neu\r\n") {
		t.Fatalf("server object = %q", ics)
	}
}
