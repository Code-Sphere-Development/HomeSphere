package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/calendar"
	"smarthome/internal/calendar/ical"
	"smarthome/internal/events"
	"smarthome/internal/policy"
)

// Error codes of the calendar endpoints (409 unless noted).
const (
	CodeCalendarConflict  = "calendar_conflict"  // the event changed on the server
	CodeCalendarAmbiguous = "calendar_ambiguous" // several objects carry the UID
	CodeCalendarReadOnly  = "calendar_read_only" // subscription, read-only calendar or unreadable object
	CodeCalendarRecurring = "calendar_recurring" // not a one-off event
	CodeCalendarLimit     = "calendar_limit"     // 20 sources or 50 calendars
	// CodeCalendarRemote (502): the calendar server failed. The error
	// carries "class" (auth, not_found, unreachable, timeout, too_large,
	// bad_response, secret_missing), never the server's text.
	CodeCalendarRemote = "calendar_remote"
)

const (
	// maxEventRangeDays bounds GET /calendars/events (spec §9).
	maxEventRangeDays = 92
	// maxEventCalendars bounds the calendar ids of GET /calendars/events.
	maxEventCalendars = 100

	dateLayout      = "2006-01-02"
	localTimeLayout = "2006-01-02T15:04:05"
)

// calendarRoutes registers /calendars (signed-in sessions; every answer
// filtered by the user's level on the calendar, spec §8, §9).
//
// Dates and times of events, in requests and responses: an all-day event
// has "start" and "end" as YYYY-MM-DD with "end" the LAST day (inclusive;
// the service stores it exclusive, the API converts both ways). A timed
// event has RFC 3339 times; in requests a time without offset is read in
// the platform zone, in responses times are in the platform zone. The
// "to" of /calendars/events is exclusive, like the stored range.
func (s *server) calendarRoutes(r chi.Router) {
	r.Route("/calendars", func(r chi.Router) {
		r.Get("/", s.listCalendars)
		r.Get("/events", s.calendarEvents)
		r.Post("/{id}/events", s.createCalendarEvent)
		r.Patch("/{id}/events/{uid}", s.patchCalendarEvent)
		r.Delete("/{id}/events/{uid}", s.deleteCalendarEvent)
	})
}

// calendarAdminRoutes registers /admin/calendars (requireAdmin is applied
// by the caller).
func (s *server) calendarAdminRoutes(r chi.Router) {
	r.Route("/calendars", func(r chi.Router) {
		r.Get("/sources", s.adminListCalendarSources)
		r.Post("/sources", s.adminCreateCalendarSource)
		r.Post("/sources/discover", s.adminDiscoverCalendars)
		r.Get("/plugins", s.adminCalendarPlugins)
		r.Patch("/sources/{id}", s.adminPatchCalendarSource)
		r.Delete("/sources/{id}", s.adminDeleteCalendarSource)
		r.Post("/sources/{id}/sync", s.adminSyncCalendarSource)
		r.Patch("/sources/{id}/calendars", s.adminPatchSourceCalendars)
		r.Patch("/{id}", s.adminPatchCalendar)
		r.Get("/{id}/access", s.adminGetCalendarAccess)
		r.Put("/{id}/access", s.adminPutCalendarAccess)
	})
}

func calendarSubject(r *http.Request) policy.Subject { return authFrom(r.Context()).actor.Subject }

// calendarError maps an error of the calendar store or service: no view
// is 404 (the calendar does not exist for the caller), view without edit
// 403, a failing server 502 with its error class only.
func (s *server) calendarError(w http.ResponseWriter, r *http.Request, err error) {
	var remote *calendar.RemoteError
	switch {
	case errors.Is(err, calendar.ErrNotFound):
		notFound(w, r)
	case errors.Is(err, calendar.ErrForbidden):
		writeError(w, http.StatusForbidden, CodeForbidden, "your level on this calendar does not allow this")
	case errors.Is(err, calendar.ErrLimit):
		writeError(w, http.StatusConflict, CodeCalendarLimit, "the limit of sources or calendars is reached")
	case errors.Is(err, calendar.ErrConflict):
		writeError(w, http.StatusConflict, CodeCalendarConflict, "the event was changed meanwhile")
	case errors.Is(err, calendar.ErrAmbiguous):
		writeError(w, http.StatusConflict, CodeCalendarAmbiguous, "several events carry this uid")
	case errors.Is(err, calendar.ErrReadOnly):
		writeError(w, http.StatusConflict, CodeCalendarReadOnly, "the calendar or event is read-only")
	case errors.Is(err, calendar.ErrRecurring):
		writeError(w, http.StatusConflict, CodeCalendarRecurring, "recurring events cannot be changed here")
	case errors.As(err, &remote):
		writeRemoteError(w, remote.Class)
	case errors.Is(err, calendar.ErrSecretUnreadable):
		writeRemoteError(w, calendar.ClassSecretMissing)
	case errors.Is(err, calendar.ErrInvalid):
		// The store names the field after "calendar: invalid: ".
		msg := "invalid"
		if f := strings.TrimPrefix(err.Error(), calendar.ErrInvalid.Error()+": "); f != err.Error() {
			msg += ": " + f
		}
		invalidInput(w, msg)
	default:
		internalError(w, r, err)
	}
}

// writeRemoteError answers 502 calendar_remote in the usual error
// envelope, plus the error class inside it.
func writeRemoteError(w http.ResponseWriter, class string) {
	writeJSON(w, http.StatusBadGateway, map[string]any{"error": map[string]any{
		"code": CodeCalendarRemote, "message": "the calendar server failed", "class": class}})
}

// announceCalendars publishes calendars_changed (WebSocket) for the
// calendars; before carries the former access entries of deleted calendars
// and replaced access lists.
func (s *server) announceCalendars(ids []string, before map[string][]calendar.AccessEntry) {
	if s.deps.Bus == nil || len(ids) == 0 {
		return
	}
	ids = slices.Clone(ids)
	slices.Sort(ids)
	s.deps.Bus.Publish(events.Event{Kind: events.KindCalendarsChanged,
		Payload: calendar.ChangedEvent{CalendarIDs: ids, Before: before}, At: time.Now()})
}

// calendarSnapshot is the calendars of a source and their access entries
// before a change that may remove them or their access.
type calendarSnapshot struct {
	ids    []string
	access map[string][]calendar.AccessEntry
}

func (s *server) snapshotSource(ctx context.Context, sourceID string) (calendarSnapshot, error) {
	cals, err := s.deps.Calendars.ListCalendars(ctx, sourceID)
	if err != nil {
		return calendarSnapshot{}, err
	}
	all, err := s.deps.Calendars.AllAccess(ctx)
	if err != nil {
		return calendarSnapshot{}, err
	}
	snap := calendarSnapshot{access: map[string][]calendar.AccessEntry{}}
	for _, c := range cals {
		snap.ids = append(snap.ids, c.ID)
		snap.access[c.ID] = all[c.ID]
	}
	return snap, nil
}

// announceSource announces the calendars of the source that exist now or
// existed in snap (nil: only the current ones). Errors are only logged:
// the change itself has happened.
func (s *server) announceSource(ctx context.Context, sourceID string, snap *calendarSnapshot) {
	cals, err := s.deps.Calendars.ListCalendars(ctx, sourceID)
	if err != nil {
		slog.Error("api: calendars_changed: listing calendars failed", "err", err)
		return
	}
	var ids []string
	for _, c := range cals {
		ids = append(ids, c.ID)
	}
	var before map[string][]calendar.AccessEntry
	if snap != nil {
		before = snap.access
		for _, id := range snap.ids {
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	s.announceCalendars(ids, before)
}

// platformLocation is the platform time zone.
func (s *server) platformLocation() *time.Location {
	if s.deps.CalendarLocation != nil {
		if l := s.deps.CalendarLocation(); l != nil {
			return l
		}
	}
	return time.UTC
}

// Views.

type calendarView struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Color    string `json:"color"`
	Level    string `json:"level"`
	Writable bool   `json:"writable"`
	// SourceID and SourceName name the account (calendar source) for
	// grouping in the client; only the display name, never URL or login.
	SourceID   string `json:"source_id"`
	SourceName string `json:"source_name"`
}

type occurrenceView struct {
	CalendarID   string `json:"calendar_id"`
	CalendarName string `json:"calendar_name"`
	Color        string `json:"color"`
	UID          string `json:"uid"`
	OccKey       string `json:"occ_key"`
	Start        string `json:"start"`
	End          string `json:"end"`
	AllDay       bool   `json:"all_day"`
	Title        string `json:"title"`
	Location     string `json:"location"`
	Description  string `json:"description"`
	Recurring    bool   `json:"recurring"`
	Private      bool   `json:"private"`
	Editable     bool   `json:"editable"`
}

// newOccurrenceView renders an occurrence: all-day ones as dates with the
// last day as end, timed ones as RFC 3339 in the platform zone.
func newOccurrenceView(o calendar.Occurrence, loc *time.Location) occurrenceView {
	v := occurrenceView{CalendarID: o.CalendarID, CalendarName: o.CalendarName, Color: o.Color, UID: o.UID,
		OccKey: o.Key, AllDay: o.AllDay, Title: o.Title, Location: o.Location, Description: o.Description,
		Recurring: o.Recurring, Private: o.Private, Editable: o.Editable}
	if o.AllDay {
		start, end := o.Start.In(loc), o.End.In(loc).AddDate(0, 0, -1)
		if end.Before(start) {
			end = start
		}
		v.Start, v.End = start.Format(dateLayout), end.Format(dateLayout)
	} else {
		v.Start, v.End = o.Start.In(loc).Format(time.RFC3339), o.End.In(loc).Format(time.RFC3339)
	}
	return v
}

// listCalendars answers the calendars the caller may see, by name.
func (s *server) listCalendars(w http.ResponseWriter, r *http.Request) {
	cals, err := s.deps.Calendars.VisibleCalendars(r.Context(), calendarSubject(r))
	if err != nil {
		internalError(w, r, err)
		return
	}
	sources, err := s.deps.Calendars.ListSources(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	names := make(map[string]string, len(sources))
	for _, src := range sources {
		names[src.ID] = src.Name
	}
	out := make([]calendarView, 0, len(cals))
	for _, c := range cals {
		out = append(out, calendarView{ID: c.ID, Name: c.Name, Color: c.Color, Level: string(c.Level), Writable: c.Writable,
			SourceID: c.SourceID, SourceName: names[c.SourceID]})
	}
	writeJSON(w, http.StatusOK, map[string]any{"calendars": out})
}

// calendarEvents answers the occurrences from (inclusive) to (exclusive),
// both dates in the platform zone, at most 92 days, over the calendars
// (comma separated ids; none: all visible ones; unseen ids are ignored).
func (s *server) calendarEvents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	loc := s.platformLocation()
	from, err := time.ParseInLocation(dateLayout, q.Get("from"), loc)
	if err != nil {
		invalidInput(w, "invalid: from")
		return
	}
	to, err := time.ParseInLocation(dateLayout, q.Get("to"), loc)
	if err != nil || !to.After(from) || to.After(from.AddDate(0, 0, maxEventRangeDays)) {
		invalidInput(w, "invalid: to")
		return
	}
	var calIDs []string
	for _, id := range strings.Split(q.Get("calendars"), ",") {
		if id = strings.TrimSpace(id); id != "" {
			calIDs = append(calIDs, id)
		}
	}
	if len(calIDs) > maxEventCalendars {
		invalidInput(w, "invalid: calendars")
		return
	}
	occs, err := s.deps.Calendars.Occurrences(r.Context(), calendarSubject(r), from, to, calIDs)
	if err != nil {
		internalError(w, r, err)
		return
	}
	out := make([]occurrenceView, 0, len(occs))
	for _, o := range occs {
		out = append(out, newOccurrenceView(o, loc))
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": out})
}

// parseEventTime reads an event date or time: YYYY-MM-DD (local midnight
// of the platform zone), RFC 3339 or a local time without offset.
func parseEventTime(v string, loc *time.Location) (t time.Time, dateOnly bool, ok bool) {
	if t, err := time.ParseInLocation(dateLayout, v, loc); err == nil {
		return t, true, true
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t.In(loc), false, true
	}
	if t, err := time.ParseInLocation(localTimeLayout, v, loc); err == nil {
		return t, false, true
	}
	return time.Time{}, false, false
}

// eventTime parses a field of an event body; allDay (nil: either form)
// decides whether a date or a date-time is expected.
func eventTime(w http.ResponseWriter, field, v string, allDay *bool, loc *time.Location) (time.Time, bool) {
	t, dateOnly, ok := parseEventTime(v, loc)
	if !ok || (allDay != nil && dateOnly != *allDay) {
		invalidInput(w, "invalid: "+field)
		return time.Time{}, false
	}
	return t, true
}

// createCalendarEvent creates a one-off event (level edit) and answers
// 201 with its calendar_id and uid. The occurrence appears once the
// calendar was synced (done before the answer).
func (s *server) createCalendarEvent(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title       string `json:"title"`
		Location    string `json:"location"`
		Description string `json:"description"`
		AllDay      bool   `json:"all_day"`
		Start       string `json:"start"`
		End         string `json:"end"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	loc := s.platformLocation()
	start, ok := eventTime(w, "start", req.Start, &req.AllDay, loc)
	if !ok {
		return
	}
	end, ok := eventTime(w, "end", req.End, &req.AllDay, loc)
	if !ok {
		return
	}
	calID := chi.URLParam(r, "id")
	uid, err := s.deps.CalendarService.CreateEvent(r.Context(), calendarSubject(r), calID, ical.NewEvent{
		Title: req.Title, Location: req.Location, Description: req.Description, AllDay: req.AllDay, Start: start, End: end})
	if err != nil {
		s.calendarError(w, r, err)
		return
	}
	s.recordUser(r, "calendar_event.create", "calendar_event", uid, map[string]any{"calendar_id": calID})
	writeJSON(w, http.StatusCreated, map[string]any{"calendar_id": calID, "uid": uid})
}

// patchCalendarEvent changes the given fields of a one-off event (level
// edit). An empty location or description removes it; changing all_day
// needs start and end; without all_day the form of start and end must match
// the stored event (dates for all-day, date-times for timed).
func (s *server) patchCalendarEvent(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title       *string `json:"title"`
		Location    *string `json:"location"`
		Description *string `json:"description"`
		AllDay      *bool   `json:"all_day"`
		Start       *string `json:"start"`
		End         *string `json:"end"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	loc := s.platformLocation()
	calID := chi.URLParam(r, "id")
	uid, ok := eventUID(w, r)
	if !ok {
		return
	}
	// Without all_day the times must have the form of the stored event.
	formAllDay := req.AllDay
	if formAllDay == nil && (req.Start != nil || req.End != nil) {
		cur, err := s.deps.CalendarService.EventAllDay(r.Context(), calendarSubject(r), calID, uid)
		if err != nil {
			s.calendarError(w, r, err)
			return
		}
		formAllDay = &cur
	}
	p := ical.EventPatch{Title: req.Title, Location: req.Location, Description: req.Description, AllDay: req.AllDay}
	for _, f := range []struct {
		name string
		in   *string
		out  **time.Time
	}{{"start", req.Start, &p.Start}, {"end", req.End, &p.End}} {
		if f.in == nil {
			continue
		}
		t, ok := eventTime(w, f.name, *f.in, formAllDay, loc)
		if !ok {
			return
		}
		*f.out = &t
	}
	if err := s.deps.CalendarService.UpdateEvent(r.Context(), calendarSubject(r), calID, uid, p); err != nil {
		s.calendarError(w, r, err)
		return
	}
	s.recordUser(r, "calendar_event.update", "calendar_event", uid, map[string]any{"calendar_id": calID})
	writeJSON(w, http.StatusOK, map[string]any{"calendar_id": calID, "uid": uid})
}

// eventUID is the {uid} of an event route. chi routes on the escaped path
// when the request has one (RawPath, e.g. for an encoded "/"), and then
// hands the parameter over still percent-encoded; only then it is decoded,
// so a literal "%" in an already decoded path is not decoded twice.
func eventUID(w http.ResponseWriter, r *http.Request) (string, bool) {
	uid := chi.URLParam(r, "uid")
	if r.URL.RawPath == "" {
		return uid, true
	}
	dec, err := url.PathUnescape(uid)
	if err != nil {
		invalidInput(w, "invalid: uid")
		return "", false
	}
	return dec, true
}

// deleteCalendarEvent deletes a one-off event (level edit).
func (s *server) deleteCalendarEvent(w http.ResponseWriter, r *http.Request) {
	calID := chi.URLParam(r, "id")
	uid, ok := eventUID(w, r)
	if !ok {
		return
	}
	if err := s.deps.CalendarService.DeleteEvent(r.Context(), calendarSubject(r), calID, uid); err != nil {
		s.calendarError(w, r, err)
		return
	}
	s.recordUser(r, "calendar_event.delete", "calendar_event", uid, map[string]any{"calendar_id": calID})
	w.WriteHeader(http.StatusNoContent)
}

// Admins.

type remoteCalendarView struct {
	URL      string `json:"url"`
	Name     string `json:"name"`
	Color    string `json:"color"`
	Writable bool   `json:"writable"`
}

func (v remoteCalendarView) remote() calendar.RemoteCalendar {
	return calendar.RemoteCalendar{RemoteURL: v.URL, Name: v.Name, Color: v.Color, Writable: v.Writable}
}

func remoteCalendars(in []remoteCalendarView) []calendar.RemoteCalendar {
	out := make([]calendar.RemoteCalendar, 0, len(in))
	for _, c := range in {
		out = append(out, c.remote())
	}
	return out
}

type adminCalendarView struct {
	ID       string `json:"id"`
	SourceID string `json:"source_id"`
	URL      string `json:"url"`
	Name     string `json:"name"`
	Color    string `json:"color"`
	Writable bool   `json:"writable"`
	// Problems are the distinct problem codes of its events (rrule_unsupported, tz_unknown, truncated).
	Problems []string `json:"problems,omitempty"`
}

func newAdminCalendarView(c calendar.Calendar, problems map[string][]string) adminCalendarView {
	return adminCalendarView{ID: c.ID, SourceID: c.SourceID, URL: c.RemoteURL, Name: c.Name, Color: c.Color, Writable: c.Writable, Problems: problems[c.ID]}
}

// calendarSourceView is a source with its calendars. The password is only
// writable: has_secret tells whether one is stored.
type calendarSourceView struct {
	ID          string              `json:"id"`
	Kind        string              `json:"kind"`
	Name        string              `json:"name"`
	URL         string              `json:"url"`
	PluginID    string              `json:"plugin_id"`
	Username    string              `json:"username"`
	HasSecret   bool                `json:"has_secret"`
	IntervalMin int                 `json:"interval_min"`
	LastSyncAt  *time.Time          `json:"last_sync_at"`
	LastError   string              `json:"last_error"`
	Calendars   []adminCalendarView `json:"calendars"`
}

func newCalendarSourceView(src calendar.Source, cals []calendar.Calendar, problems map[string][]string) calendarSourceView {
	v := calendarSourceView{ID: src.ID, Kind: src.Kind, Name: src.Name, URL: src.URL, PluginID: src.PluginID, Username: src.Username,
		HasSecret: src.HasSecret, IntervalMin: src.IntervalMin, LastSyncAt: src.LastSyncAt, LastError: src.LastError,
		Calendars: make([]adminCalendarView, 0, len(cals))}
	for _, c := range cals {
		if c.SourceID == src.ID {
			v.Calendars = append(v.Calendars, newAdminCalendarView(c, problems))
		}
	}
	return v
}

// writeSource answers with the current state of a source.
func (s *server) writeSource(w http.ResponseWriter, r *http.Request, status int, src calendar.Source) {
	cals, err := s.deps.Calendars.ListCalendars(r.Context(), src.ID)
	if err != nil {
		internalError(w, r, err)
		return
	}
	problems, err := s.deps.Calendars.CalendarProblems(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, status, newCalendarSourceView(src, cals, problems))
}

// adminListCalendarSources lists the sources by name with their calendars.
func (s *server) adminListCalendarSources(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	srcs, err := s.deps.Calendars.ListSources(ctx)
	if err != nil {
		internalError(w, r, err)
		return
	}
	cals, err := s.deps.Calendars.ListCalendars(ctx, "")
	if err != nil {
		internalError(w, r, err)
		return
	}
	problems, err := s.deps.Calendars.CalendarProblems(ctx)
	if err != nil {
		internalError(w, r, err)
		return
	}
	out := make([]calendarSourceView, 0, len(srcs))
	for _, src := range srcs {
		out = append(out, newCalendarSourceView(src, cals, problems))
	}
	writeJSON(w, http.StatusOK, map[string]any{"sources": out})
}

// adminCreateCalendarSource creates a source with the chosen calendars.
// A CalDAV calendar must be one a discovery with the given credentials
// returns (others are 400 invalid_input; the writable flag comes from the
// server); an ICS source always has exactly its feed as calendar. The
// first sync follows with the schedule.
func (s *server) adminCreateCalendarSource(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Kind        string               `json:"kind"`
		Name        string               `json:"name"`
		URL         string               `json:"url"`
		PluginID    string               `json:"plugin_id"`
		Username    string               `json:"username"`
		Password    *string              `json:"password"`
		IntervalMin int                  `json:"interval_min"`
		Calendars   []remoteCalendarView `json:"calendars"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	want := remoteCalendars(req.Calendars)
	if req.Kind == calendar.KindPlugin {
		// Only calendars the plugin lists (their "url" is the plugin's
		// calendar id); name and color default to the plugin's.
		var err error
		if want, err = s.deps.CalendarService.DiscoveredPluginCalendars(r.Context(), req.PluginID, want); err != nil {
			s.calendarError(w, r, err)
			return
		}
	}
	if req.Kind == calendar.KindCalDAV && calendar.ValidSourceURL(req.Kind, req.URL) {
		// No URL the server did not offer can be planted to receive the
		// password. (An invalid kind or URL is refused by the store.)
		pass := ""
		if req.Password != nil {
			pass = *req.Password
		}
		var err error
		want, err = s.deps.CalendarService.DiscoveredCalendars(r.Context(),
			calendar.Source{Kind: req.Kind, URL: req.URL, Username: req.Username}, &pass, want)
		if err != nil {
			s.calendarError(w, r, err)
			return
		}
	}
	src, err := s.deps.Calendars.CreateSource(r.Context(), calendar.Source{Kind: req.Kind, Name: req.Name, URL: req.URL,
		PluginID: req.PluginID, Username: req.Username, IntervalMin: req.IntervalMin}, req.Password, want)
	if err != nil {
		s.calendarError(w, r, err)
		return
	}
	s.recordAdmin(r, "calendar_source.create", "calendar_source", src.ID, "", map[string]any{"kind": src.Kind, "plugin_id": src.PluginID})
	s.announceSource(r.Context(), src.ID, nil)
	// The scheduler (service lifetime, not this request) syncs it at once.
	s.deps.CalendarService.SyncSoon()
	s.writeSource(w, r, http.StatusCreated, src)
}

// adminDiscoverCalendars checks a connection and answers the calendars it
// offers (and, for an ICS feed, the number of events) without storing
// anything. With source_id, kind, url, username and a missing password
// default to the stored source's. A failing server is 502 calendar_remote
// with its error class.
func (s *server) adminDiscoverCalendars(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SourceID string  `json:"source_id"`
		Kind     string  `json:"kind"`
		URL      string  `json:"url"`
		PluginID string  `json:"plugin_id"`
		Username *string `json:"username"`
		Password *string `json:"password"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	if req.Kind == calendar.KindPlugin {
		found, err := s.deps.CalendarService.DiscoverPlugin(ctx, req.PluginID)
		if err != nil {
			s.calendarError(w, r, err)
			return
		}
		out := make([]remoteCalendarView, 0, len(found))
		for _, c := range found {
			out = append(out, remoteCalendarView{URL: c.RemoteURL, Name: c.Name, Color: c.Color})
		}
		writeJSON(w, http.StatusOK, map[string]any{"calendars": out, "event_count": 0})
		return
	}
	username := ""
	if req.Username != nil {
		username = *req.Username
	}
	var password string
	if req.Password != nil {
		password = *req.Password
	}
	if req.SourceID != "" {
		src, err := s.deps.Calendars.GetSource(ctx, req.SourceID)
		if err != nil {
			s.calendarError(w, r, err)
			return
		}
		// The stored password only goes to the stored target: another
		// kind, address or account needs the password in the request.
		if req.Password == nil && ((req.Kind != "" && req.Kind != src.Kind) || (req.URL != "" && req.URL != src.URL) ||
			(req.Username != nil && *req.Username != src.Username)) {
			invalidInput(w, "invalid: password required for another kind, url or username")
			return
		}
		if req.Kind == "" {
			req.Kind = src.Kind
		}
		if req.URL == "" {
			req.URL = src.URL
		}
		if req.Username == nil {
			username = src.Username
		}
		if req.Password == nil {
			if password, err = s.deps.Calendars.SourceSecret(ctx, src.ID); err != nil {
				s.calendarError(w, r, err)
				return
			}
		}
	}
	found, count, err := s.deps.CalendarService.Discover(ctx, req.Kind, req.URL, username, password)
	if err != nil {
		s.calendarError(w, r, err)
		return
	}
	out := make([]remoteCalendarView, 0, len(found))
	for _, c := range found {
		out = append(out, remoteCalendarView{URL: c.URL, Name: c.Name, Color: c.Color, Writable: c.Writable})
	}
	writeJSON(w, http.StatusOK, map[string]any{"calendars": out, "event_count": count})
}

// adminPatchCalendarSource changes the given fields of a source; a
// password is stored when given ("" removes it), otherwise kept.
func (s *server) adminPatchCalendarSource(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name        *string `json:"name"`
		URL         *string `json:"url"`
		Username    *string `json:"username"`
		Password    *string `json:"password"`
		IntervalMin *int    `json:"interval_min"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	id := chi.URLParam(r, "id")
	src, err := s.deps.Calendars.UpdateSource(r.Context(), id, calendar.SourcePatch{Name: req.Name, URL: req.URL,
		Username: req.Username, Password: req.Password, IntervalMin: req.IntervalMin})
	if err != nil {
		s.calendarError(w, r, err)
		return
	}
	s.recordAdmin(r, "calendar_source.update", "calendar_source", id, "", nil)
	s.announceSource(r.Context(), id, nil)
	if req.Password != nil {
		// A re-entered password shows its effect at once, not only after
		// the interval.
		s.deps.CalendarService.ResyncSoon(id)
	}
	s.writeSource(w, r, http.StatusOK, src)
}

func (s *server) adminDeleteCalendarSource(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := chi.URLParam(r, "id")
	// Who could see its calendars until now is told they are gone.
	snap, err := s.snapshotSource(ctx, id)
	if err != nil {
		internalError(w, r, err)
		return
	}
	if err := s.deps.Calendars.DeleteSource(ctx, id); err != nil {
		s.calendarError(w, r, err)
		return
	}
	s.recordAdmin(r, "calendar_source.delete", "calendar_source", id, "", nil)
	s.announceCalendars(snap.ids, snap.access)
	w.WriteHeader(http.StatusNoContent)
}

// adminSyncCalendarSource syncs a source now and answers its state. A
// failing server is 502 calendar_remote (the class is also stored as
// last_error of the source).
func (s *server) adminSyncCalendarSource(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := s.deps.CalendarService.SyncNow(r.Context(), id); err != nil {
		var remote *calendar.RemoteError
		if errors.As(err, &remote) {
			s.recordAdmin(r, "calendar_source.sync", "calendar_source", id, "", map[string]any{"class": remote.Class})
		}
		s.calendarError(w, r, err)
		return
	}
	src, err := s.deps.Calendars.GetSource(r.Context(), id)
	if err != nil {
		s.calendarError(w, r, err)
		return
	}
	s.recordAdmin(r, "calendar_source.sync", "calendar_source", id, "", nil)
	s.writeSource(w, r, http.StatusOK, src)
}

// adminPatchSourceCalendars makes the calendars of a source match the
// given list (added after a discovery, others removed with their copy and
// access). Every URL must be one a discovery with the source's credentials
// (the stored password, or password in the request) returns; others are
// 400 invalid_input, so no foreign host can be planted to receive the
// password. The writable flag comes from the server.
func (s *server) adminPatchSourceCalendars(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Calendars []remoteCalendarView `json:"calendars"`
		Password  *string              `json:"password"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	id := chi.URLParam(r, "id")
	src, err := s.deps.Calendars.GetSource(ctx, id)
	if err != nil {
		s.calendarError(w, r, err)
		return
	}
	snap, err := s.snapshotSource(ctx, id)
	if err != nil {
		internalError(w, r, err)
		return
	}
	want, err := s.deps.CalendarService.DiscoveredCalendars(ctx, src, req.Password, remoteCalendars(req.Calendars))
	if err != nil {
		s.calendarError(w, r, err)
		return
	}
	if err := s.deps.Calendars.SetCalendars(ctx, id, want); err != nil {
		s.calendarError(w, r, err)
		return
	}
	s.recordAdmin(r, "calendar_source.update", "calendar_source", id, "", map[string]any{"calendars": true})
	s.announceSource(ctx, id, &snap)
	// Added calendars get their events at once, not only after the interval.
	s.deps.CalendarService.ResyncSoon(id)
	s.writeSource(w, r, http.StatusOK, src)
}

// adminPatchCalendar changes name and color of a calendar.
func (s *server) adminPatchCalendar(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name  *string `json:"name"`
		Color *string `json:"color"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	id := chi.URLParam(r, "id")
	c, err := s.deps.Calendars.UpdateCalendar(r.Context(), id, calendar.CalendarPatch{Name: req.Name, Color: req.Color})
	if err != nil {
		s.calendarError(w, r, err)
		return
	}
	s.recordAdmin(r, "calendar.update", "calendar", id, "", nil)
	s.announceCalendars([]string{id}, nil)
	problems, err := s.deps.Calendars.CalendarProblems(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, newAdminCalendarView(c, problems))
}

type calendarAccessView struct {
	UserID string `json:"user_id,omitempty"`
	RoleID string `json:"role_id,omitempty"`
	Level  string `json:"level"`
}

func viewCalendarAccess(entries []calendar.AccessEntry) []calendarAccessView {
	out := make([]calendarAccessView, 0, len(entries))
	for _, e := range entries {
		out = append(out, calendarAccessView{UserID: e.UserID, RoleID: e.RoleID, Level: string(e.Level)})
	}
	return out
}

func (s *server) adminGetCalendarAccess(w http.ResponseWriter, r *http.Request) {
	access, err := s.deps.Calendars.Access(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		s.calendarError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"access": viewCalendarAccess(access)})
}

// adminPutCalendarAccess replaces the access list of a calendar (body: the
// entries).
func (s *server) adminPutCalendarAccess(w http.ResponseWriter, r *http.Request) {
	var req []calendarAccessView
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	id := chi.URLParam(r, "id")
	before, err := s.deps.Calendars.Access(ctx, id)
	if err != nil {
		s.calendarError(w, r, err)
		return
	}
	entries := make([]calendar.AccessEntry, 0, len(req))
	for _, e := range req {
		entries = append(entries, calendar.AccessEntry{UserID: e.UserID, RoleID: e.RoleID, Level: calendar.Level(e.Level)})
	}
	if err := s.deps.Calendars.SetAccess(ctx, id, entries); err != nil {
		s.calendarError(w, r, err)
		return
	}
	after, err := s.deps.Calendars.Access(ctx, id)
	if err != nil {
		s.calendarError(w, r, err)
		return
	}
	s.recordAdmin(r, "calendar.access", "calendar", id, "", map[string]any{"access": viewCalendarAccess(after)})
	// Those who lost the calendar are told as well as those who got it.
	s.announceCalendars([]string{id}, map[string][]calendar.AccessEntry{id: before})
	writeJSON(w, http.StatusOK, map[string]any{"access": viewCalendarAccess(after)})
}

// calendarEnabled reports whether the calendar endpoints are served.
func (s *server) calendarEnabled() bool {
	return s.deps.Calendars != nil && s.deps.CalendarService != nil
}

type calendarPluginView struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Available bool   `json:"available"`
}

// adminCalendarPlugins lists the enabled plugins that provide calendars,
// by name, for adding a source of kind "plugin".
func (s *server) adminCalendarPlugins(w http.ResponseWriter, r *http.Request) {
	out := []calendarPluginView{}
	for _, p := range s.deps.CalendarService.Plugins(r.Context()) {
		out = append(out, calendarPluginView{ID: p.ID, Name: p.Name, Available: p.Available})
	}
	writeJSON(w, http.StatusOK, map[string]any{"plugins": out})
}
