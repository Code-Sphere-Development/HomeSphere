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

// target checks level edit and a writable CalDAV calendar.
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
	if src.Kind != KindCalDAV || !cal.Writable {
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
	client, _, class, err := s.client(ctx, t.src, cals)
	if err != nil {
		return nil, err
	}
	if class != "" {
		return nil, &RemoteError{Class: class}
	}
	return client, nil
}

// afterWrite syncs the source of a written calendar right away; its
// failure is recorded on the source but does not fail the write.
func (s *Service) afterWrite(ctx context.Context, sourceID string) {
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

func checkText(title, location, description *string) error {
	if title != nil {
		*title = strings.TrimSpace(*title)
		if n := utf8.RuneCountInString(*title); n < 1 || n > MaxTitleLen {
			return invalid("title")
		}
	}
	if location != nil {
		*location = strings.TrimSpace(*location)
		if utf8.RuneCountInString(*location) > MaxLocationLen {
			return invalid("location")
		}
	}
	if description != nil && utf8.RuneCountInString(*description) > MaxDescriptionLen {
		return invalid("description")
	}
	return nil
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
	if err := checkText(&e.Title, &e.Location, &e.Description); err != nil {
		return "", err
	}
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
	o, ev, err := s.oneOff(ctx, calID, uid)
	if err != nil {
		return err
	}
	if err := checkText(p.Title, p.Location, p.Description); err != nil {
		return err
	}
	if p.AllDay != nil && *p.AllDay == ev.AllDay {
		p.AllDay = nil
	}
	if p.AllDay != nil && (p.Start == nil || p.End == nil) {
		return invalid("all_day")
	}
	if p.Start != nil || p.End != nil {
		allDay := ev.AllDay
		if p.AllDay != nil {
			allDay = *p.AllDay
		}
		start, end := ev.Start, ev.End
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
	ics, err := ical.Patch(o.ICS, p, s.clock.Now())
	if err != nil {
		return ErrReadOnly
	}
	client, err := s.writeClient(ctx, t)
	if err != nil {
		return err
	}
	if _, err := client.Put(ctx, t.cal.RemoteURL, o.Href, ics, o.ETag, false); err != nil {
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
