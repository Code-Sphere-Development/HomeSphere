package calendar

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"smarthome/internal/calendar/caldav"
	"smarthome/internal/calendar/ical"
	"smarthome/internal/ids"
	"smarthome/internal/policy"
	"smarthome/internal/provider"
)

// Errors of the event writes (spec §6). ErrNotFound also covers a
// calendar the subject cannot see.
var (
	// ErrForbidden: the subject can see the calendar but has no edit.
	ErrForbidden = errors.New("calendar: forbidden")
	// ErrReadOnly: an ICS subscription, a calendar the server does not let
	// us write, or an object that cannot be read.
	ErrReadOnly = errors.New("calendar: read-only")
	// ErrRecurring: the event is not a one-off event (RRULE, RDATE,
	// RECURRENCE-ID or several VEVENTs in its object).
	ErrRecurring = errors.New("calendar: recurring event")
	// ErrConflict: the event changed on the server (412); the calendar has
	// been synced again.
	ErrConflict = errors.New("calendar: conflict")
	// ErrAmbiguous: several objects carry the UID.
	ErrAmbiguous = errors.New("calendar: ambiguous uid")
)

// afterWriteTimeout bounds the sync after a write.
const afterWriteTimeout = 60 * time.Second

// Event field limits (spec §6).
const (
	MaxTitleLen       = 200
	MaxLocationLen    = 200
	MaxDescriptionLen = 4000
)

// writeTarget is a calendar the subject may write to, with its source.
type writeTarget struct {
	cal Calendar
	src Source
}

// target checks level edit and a writable CalDAV or plugin calendar.
func (s *Service) target(ctx context.Context, sub policy.Subject, calID string) (writeTarget, error) {
	lvl, err := s.st.LevelFor(ctx, sub, calID)
	if err != nil {
		return writeTarget{}, err
	}
	if !lvl.AtLeast(LevelView) {
		return writeTarget{}, ErrNotFound
	}
	if !lvl.AtLeast(LevelEdit) {
		return writeTarget{}, ErrForbidden
	}
	cal, err := s.st.GetCalendar(ctx, calID)
	if err != nil {
		return writeTarget{}, err
	}
	src, err := s.st.GetSource(ctx, cal.SourceID)
	if err != nil {
		return writeTarget{}, err
	}
	if (src.Kind != KindCalDAV && src.Kind != KindPlugin) || !cal.Writable {
		return writeTarget{}, ErrReadOnly
	}
	return writeTarget{cal: cal, src: src}, nil
}

// writeClient builds the client for a write; a failure is a *RemoteError.
func (s *Service) writeClient(ctx context.Context, t writeTarget) (*caldav.Client, error) {
	cals, err := s.st.ListCalendars(ctx, t.src.ID)
	if err != nil {
		return nil, err
	}
	client, _, skip, class, err := s.client(ctx, t.src, cals)
	if err != nil {
		return nil, err
	}
	if class == "" {
		class = skip[t.cal.ID] // a calendar we may not send the credentials to
	}
	if class != "" {
		return nil, &RemoteError{Class: class}
	}
	return client, nil
}

// afterWrite syncs the source of a written calendar right away; its
// failure is recorded on the source but does not fail the write. The sync
// outlives a cancelled request (bounded by afterWriteTimeout), so the copy
// never misses a change made on the server.
func (s *Service) afterWrite(ctx context.Context, sourceID string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), afterWriteTimeout)
	defer cancel()
	if err := s.SyncNow(ctx, sourceID); err != nil {
		slog.Warn("calendar: sync after write", "source", sourceID, "err", err)
	}
}

// writeError maps a failed PUT/DELETE: 412 → ErrConflict (after a sync),
// other failures → *RemoteError.
func (s *Service) writeError(ctx context.Context, sourceID string, err error) error {
	if errors.Is(err, caldav.ErrPreconditionFailed) {
		s.afterWrite(ctx, sourceID)
		return ErrConflict
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return &RemoteError{Class: caldav.ErrorClass(err)}
}

// checkText validates title, location and description (nil: not set) and
// returns trimmed copies; the caller's strings are never changed.
func checkText(title, location, description *string) (t, l, d *string, err error) {
	if title != nil {
		v := strings.TrimSpace(*title)
		if n := utf8.RuneCountInString(v); n < 1 || n > MaxTitleLen {
			return nil, nil, nil, invalid("title")
		}
		t = &v
	}
	if location != nil {
		v := strings.TrimSpace(*location)
		if utf8.RuneCountInString(v) > MaxLocationLen {
			return nil, nil, nil, invalid("location")
		}
		l = &v
	}
	if description != nil {
		v := *description
		if utf8.RuneCountInString(v) > MaxDescriptionLen {
			return nil, nil, nil, invalid("description")
		}
		d = &v
	}
	return t, l, d, nil
}

// dayStart is local midnight in loc of the calendar date t carries (in its
// own zone, so a date parsed in any zone keeps its day).
func dayStart(t time.Time, loc *time.Location) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, loc)
}

// CreateEvent creates a one-off event in a writable CalDAV calendar (level
// edit) with a new UID "<ulid>@homesphere" (PUT, If-None-Match: *) and
// syncs the calendar. Title 1-200, location up to 200, description up to
// 4000 characters; a timed event must end after it starts. For an all-day
// event Start and End are dates (the calendar date each time carries):
// End is the last day (inclusive, not before Start); it is stored
// exclusive. Errors: ErrNotFound, ErrForbidden, ErrReadOnly, ErrInvalid,
// ErrConflict, *RemoteError.
func (s *Service) CreateEvent(ctx context.Context, sub policy.Subject, calID string, e ical.NewEvent) (string, error) {
	t, err := s.target(ctx, sub, calID)
	if err != nil {
		return "", err
	}
	title, location, description, err := checkText(&e.Title, &e.Location, &e.Description)
	if err != nil {
		return "", err
	}
	e.Title, e.Location, e.Description = *title, *location, *description
	loc := s.location()
	if e.AllDay {
		start, end := dayStart(e.Start, loc), dayStart(e.End, loc)
		if end.Before(start) {
			return "", invalid("end")
		}
		e.Start, e.End = start, end.AddDate(0, 0, 1)
	} else if !e.End.After(e.Start) {
		return "", invalid("end")
	}
	if t.src.Kind == KindPlugin {
		return s.createPluginEvent(ctx, t, e, loc)
	}
	e.UID = ids.New() + "@homesphere"
	ics := ical.BuildEvent(e, loc, s.clock.Now())
	href := e.UID + ".ics" // one segment; the client escapes it and keeps it inside the collection
	client, err := s.writeClient(ctx, t)
	if err != nil {
		return "", err
	}
	if _, err := client.Put(ctx, t.cal.RemoteURL, href, ics, "", true); err != nil {
		return "", s.writeError(ctx, t.src.ID, err)
	}
	s.afterWrite(ctx, t.src.ID)
	return e.UID, nil
}

// oneOff finds the object of a one-off event by UID and returns it with
// its single VEVENT.
func (s *Service) oneOff(ctx context.Context, calID, uid string) (Object, ical.Event, error) {
	objs, err := s.st.Objects(ctx, calID)
	if err != nil {
		return Object{}, ical.Event{}, err
	}
	var found []Object
	for _, o := range objs {
		if o.UID == uid {
			found = append(found, o)
		}
	}
	switch {
	case uid == "" || len(found) == 0:
		return Object{}, ical.Event{}, ErrNotFound
	case len(found) > 1:
		return Object{}, ical.Event{}, ErrAmbiguous
	}
	o := found[0]
	comp, err := ical.Parse(strings.NewReader(o.ICS))
	if err != nil {
		return Object{}, ical.Event{}, ErrReadOnly
	}
	evs := ical.Events(comp, s.location())
	if len(evs) == 0 {
		return Object{}, ical.Event{}, ErrReadOnly
	}
	if len(evs) != 1 || !evs[0].OneOff() {
		return Object{}, ical.Event{}, ErrRecurring
	}
	return o, evs[0], nil
}

// EventAllDay reports whether a one-off event is an all-day event, for
// callers that must match the form of new times to it (level edit needed,
// errors as UpdateEvent's lookups: ErrNotFound, ErrForbidden, ErrReadOnly,
// ErrRecurring, ErrAmbiguous).
func (s *Service) EventAllDay(ctx context.Context, sub policy.Subject, calID, uid string) (bool, error) {
	t, err := s.target(ctx, sub, calID)
	if err != nil {
		return false, err
	}
	if t.src.Kind == KindPlugin {
		cur, err := s.pluginOneOff(ctx, calID, uid)
		return cur.allDay, err
	}
	_, ev, err := s.oneOff(ctx, calID, uid)
	return ev.AllDay, err
}

// UpdateEvent changes a one-off event (level edit, writable CalDAV
// calendar): only the properties set in p, every other line stays,
// SEQUENCE is bumped, PUT with If-Match. Then the calendar is synced. The
// rules of CreateEvent apply to the resulting event; times are checked
// only when p changes one. Changing AllDay needs Start and End. Errors:
// ErrNotFound, ErrForbidden, ErrReadOnly, ErrRecurring, ErrAmbiguous,
// ErrInvalid, ErrConflict, *RemoteError.
func (s *Service) UpdateEvent(ctx context.Context, sub policy.Subject, calID, uid string, p ical.EventPatch) error {
	t, err := s.target(ctx, sub, calID)
	if err != nil {
		return err
	}
	var o Object
	var cur currentEvent
	if t.src.Kind == KindPlugin {
		cur, err = s.pluginOneOff(ctx, calID, uid)
	} else {
		var ev ical.Event
		o, ev, err = s.oneOff(ctx, calID, uid)
		cur = currentEvent{allDay: ev.AllDay, start: ev.Start, end: ev.End}
	}
	if err != nil {
		return err
	}
	// p is a copy; the trimmed strings go into it, not into the caller's.
	if p.Title, p.Location, p.Description, err = checkText(p.Title, p.Location, p.Description); err != nil {
		return err
	}
	if p.AllDay != nil && *p.AllDay == cur.allDay {
		p.AllDay = nil
	}
	if p.AllDay != nil && (p.Start == nil || p.End == nil) {
		return invalid("all_day")
	}
	if p.Start != nil || p.End != nil {
		allDay := cur.allDay
		if p.AllDay != nil {
			allDay = *p.AllDay
		}
		start, end := cur.start, cur.end
		loc := s.location()
		if p.Start != nil {
			start = *p.Start
			if allDay {
				start = dayStart(start, loc)
			}
		}
		if p.End != nil {
			end = *p.End
			if allDay {
				end = dayStart(end, loc).AddDate(0, 0, 1)
			}
		}
		if !end.After(start) {
			return invalid("end")
		}
		if p.Start != nil {
			p.Start = &start
		}
		if p.End != nil {
			p.End = &end
		}
	}
	if t.src.Kind == KindPlugin {
		return s.updatePluginEvent(ctx, t, uid, cur, p)
	}
	ics, err := ical.Patch(o.ICS, p, s.clock.Now())
	if err != nil {
		return ErrReadOnly
	}
	client, err := s.writeClient(ctx, t)
	if err != nil {
		return err
	}
	if _, err := client.Put(ctx, t.cal.RemoteURL, o.Href, ics, o.ETag, false); err != nil {
		if caldav.ErrorClass(err) == caldav.ClassNotFound {
			err = caldav.ErrPreconditionFailed // gone on the server: like a changed ETag
		}
		return s.writeError(ctx, t.src.ID, err)
	}
	s.afterWrite(ctx, t.src.ID)
	return nil
}

// DeleteEvent deletes a one-off event (level edit, writable CalDAV
// calendar) with If-Match and syncs the calendar. An event already gone
// on the server is ErrConflict. Errors as UpdateEvent.
func (s *Service) DeleteEvent(ctx context.Context, sub policy.Subject, calID, uid string) error {
	t, err := s.target(ctx, sub, calID)
	if err != nil {
		return err
	}
	if t.src.Kind == KindPlugin {
		if _, err := s.pluginOneOff(ctx, calID, uid); err != nil {
			return err
		}
		err := s.prov.Request(ctx, t.src.PluginID, provider.KindCalendar, provider.OpEventDelete,
			provider.DeleteEventRequest{CalendarID: t.cal.RemoteURL, UID: uid}, nil)
		return s.finishPluginWrite(ctx, t, err)
	}
	o, _, err := s.oneOff(ctx, calID, uid)
	if err != nil {
		return err
	}
	client, err := s.writeClient(ctx, t)
	if err != nil {
		return err
	}
	if err := client.Delete(ctx, t.cal.RemoteURL, o.Href, o.ETag); err != nil {
		if caldav.ErrorClass(err) == caldav.ClassNotFound {
			err = caldav.ErrPreconditionFailed
		}
		return s.writeError(ctx, t.src.ID, err)
	}
	s.afterWrite(ctx, t.src.ID)
	return nil
}
