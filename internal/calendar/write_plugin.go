package calendar

import (
	"context"
	"errors"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
	"smarthome/internal/calendar/ical"
	"smarthome/internal/provider"
	"smarthome/internal/store"
)

// Event writes of plugin calendars (see write.go for the rules they share
// with CalDAV): the core checks level, texts and times, then the plugin
// carries the write out in its source (provider operations create_event,
// update_event, delete_event). Events are addressed by the UID the plugin
// reports in its occurrences; the sync after a write shows the result.

// currentEvent is the stored state of an event, as far as an update needs.
type currentEvent struct {
	allDay     bool
	start, end time.Time // end exclusive, as stored
}

// pluginRequest sends a write operation; without a provider client the
// plugin is unavailable.
func (s *Service) pluginRequest(ctx context.Context, t writeTarget, op string, in, out any) error {
	if s.prov == nil {
		return provider.ErrUnavailable
	}
	return s.prov.Request(ctx, t.src.PluginID, provider.KindCalendar, op, in, out)
}

// pluginOneOff finds the stored occurrence of the event uid of a plugin
// calendar. A recurring event (one of its occurrences is recurring, or
// the plugin reports several for the UID) is not writable.
func (s *Service) pluginOneOff(ctx context.Context, calID, uid string) (currentEvent, error) {
	rows, err := s.st.occurrencesOfUID(ctx, calID, uid)
	if err != nil {
		return currentEvent{}, err
	}
	switch {
	case uid == "" || len(rows) == 0:
		return currentEvent{}, ErrNotFound
	case len(rows) > 1:
		for _, r := range rows {
			if r.recurring {
				return currentEvent{}, ErrRecurring
			}
		}
		return currentEvent{}, ErrAmbiguous
	case rows[0].recurring:
		return currentEvent{}, ErrRecurring
	}
	return currentEvent{allDay: rows[0].allDay, start: rows[0].start, end: rows[0].end}, nil
}

// occurrencesOfUID returns the stored occurrences of a calendar with a UID.
func (s *Store) occurrencesOfUID(ctx context.Context, calID, uid string) ([]occRow, error) {
	rs, err := s.db.QueryContext(ctx, `SELECT start_utc, end_utc, all_day, recurring FROM calendar_occurrences
		WHERE calendar_id = ? AND uid = ? ORDER BY start_utc LIMIT 3`, calID, uid)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	var out []occRow
	for rs.Next() {
		var start, end string
		var allDay, recurring int
		if err := rs.Scan(&start, &end, &allDay, &recurring); err != nil {
			return nil, err
		}
		r := occRow{allDay: allDay != 0, recurring: recurring != 0}
		r.start, _ = store.ParseTime(start)
		r.end, _ = store.ParseTime(end)
		out = append(out, r)
	}
	return out, rs.Err()
}

// when renders a time for the plugin: a date for all-day events (the
// calendar day in loc), otherwise an RFC 3339 instant.
func when(t time.Time, allDay bool, loc *time.Location) string {
	if allDay {
		return t.In(loc).Format(time.DateOnly)
	}
	return t.In(loc).Format(time.RFC3339)
}

// createPluginEvent creates the (already checked and normalized) event in
// the plugin calendar. For all-day events e.End is exclusive.
func (s *Service) createPluginEvent(ctx context.Context, t writeTarget, e ical.NewEvent, loc *time.Location) (string, error) {
	var res provider.CreatedEvent
	err := s.pluginRequest(ctx, t, provider.OpEventCreate, provider.CreateEventRequest{
		CalendarID: t.cal.RemoteURL, Title: e.Title, Description: e.Description, Location: e.Location,
		Start: when(e.Start, e.AllDay, loc), End: when(e.End, e.AllDay, loc), AllDay: e.AllDay}, &res)
	if err == nil && (res.UID == "" || len([]rune(res.UID)) > maxUIDLen) {
		err = provider.ErrInvalidReply
	}
	if err := s.finishPluginWrite(ctx, t, err); err != nil {
		return "", err
	}
	return res.UID, nil
}

// updatePluginEvent sends the changed fields of p (whose times are checked
// and, for all-day events, already exclusive). A change of a time or of
// all_day carries the resulting start, end and all_day.
func (s *Service) updatePluginEvent(ctx context.Context, t writeTarget, uid string, cur currentEvent, p ical.EventPatch) error {
	req := provider.UpdateEventRequest{CalendarID: t.cal.RemoteURL, UID: uid,
		Title: p.Title, Location: p.Location, Description: p.Description}
	if p.Start != nil || p.End != nil || p.AllDay != nil {
		allDay := cur.allDay
		if p.AllDay != nil {
			allDay = *p.AllDay
		}
		start, end := cur.start, cur.end
		if p.Start != nil {
			start = *p.Start
		}
		if p.End != nil {
			end = *p.End
		}
		loc := s.location()
		ss, es := when(start, allDay, loc), when(end, allDay, loc)
		req.Start, req.End, req.AllDay = &ss, &es, &allDay
	}
	return s.finishPluginWrite(ctx, t, s.pluginRequest(ctx, t, provider.OpEventUpdate, req, nil))
}

// finishPluginWrite maps the outcome of a write request to the errors of
// the event API and, on success or a conflict, syncs the source (so the
// copy shows the result or the newer state).
func (s *Service) finishPluginWrite(ctx context.Context, t writeTarget, err error) error {
	if err == nil {
		s.afterWrite(ctx, t.src.ID)
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var pe *provider.Error
	if errors.As(err, &pe) {
		switch pe.Code {
		case pluginsdk.CodeEventConflict, pluginsdk.CodeEventNotFound:
			s.afterWrite(ctx, t.src.ID)
			return ErrConflict
		case pluginsdk.CodeEventReadOnly:
			return ErrReadOnly
		case pluginsdk.CodeEventRecurring:
			return ErrRecurring
		}
	}
	if errors.Is(err, provider.ErrUnsupported) {
		return ErrReadOnly
	}
	return &RemoteError{Class: pluginClass(err)}
}
