package calendar

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"smarthome/internal/events"
	"smarthome/internal/provider"
	"smarthome/internal/store"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

// Calendars of plugins. A plugin that declares provides: [calendar]
// supplies calendars; an administrator adds a source of kind "plugin" and
// chooses some of them. The sync (the same scheduler as for CalDAV and ICS)
// asks the plugin for the occurrences of the window (Window) and stores
// them in calendar_occurrences directly: there are no calendar objects,
// the plugin has resolved recurrences itself. Automations (calendar_event,
// calendar_active), widgets and rights work on the occurrences as for any
// calendar. A plugin calendar the plugin reports as writable accepts the
// event writes of write.go (create, change, delete a one-off event, level
// edit); the plugin carries them out in its source and the next sync shows
// the result.

// Error classes of a plugin source (Source.LastError).
const (
	ClassPluginUnavailable = "plugin_unavailable" // not running, not reachable
	ClassPluginError       = "plugin_error"       // the plugin failed or answered nonsense
	ClassPluginAuth        = "plugin_auth"        // the plugin reports its sign-in at the service as expired or refused (pluginsdk.CodeAuthFailed)
)

// DefaultPluginIntervalMin is the sync interval of a new plugin source.
const DefaultPluginIntervalMin = 5

// Limits of what a plugin may report.
const (
	maxKeyLen          = 500 // key of an occurrence
	maxUIDLen          = 200
	maxPluginCalendars = 500
	// maxOccurrenceSpan cuts the length of one occurrence.
	maxOccurrenceSpan = 366 * 24 * time.Hour
)

var pluginIDRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{1,31}$`)

// ValidPluginID reports whether id is a plugin ID (the backup import checks
// it).
func ValidPluginID(id string) bool { return pluginIDRe.MatchString(id) }

// ValidPluginCalendarID reports whether id is usable as the id of a
// calendar of a plugin.
func ValidPluginCalendarID(id string) bool {
	return id != "" && len(id) <= MaxURLLen && !strings.ContainsFunc(id, unicode.IsControl)
}

// UseProvider sets the client the plugin sources ask. Without one, their
// syncs fail with class plugin_unavailable.
func (s *Service) UseProvider(p provider.Client) { s.prov = p }

// Plugins returns the enabled plugins that provide calendars.
func (s *Service) Plugins(ctx context.Context) []provider.Info {
	if s.prov == nil {
		return nil
	}
	return s.prov.Providers(ctx, provider.KindCalendar)
}

// DiscoverPlugin asks a plugin for its calendars (RemoteURL is the
// plugin's calendar id), sorted by name. A plugin that does not provide
// calendars is ErrInvalid; failures are a *RemoteError with the class.
func (s *Service) DiscoverPlugin(ctx context.Context, pluginID string) ([]RemoteCalendar, error) {
	if s.prov == nil || !slices.ContainsFunc(s.prov.Providers(ctx, provider.KindCalendar), func(i provider.Info) bool { return i.ID == pluginID }) {
		return nil, invalid("plugin_id")
	}
	var infos []provider.CalendarInfo
	if err := s.prov.Request(ctx, pluginID, provider.KindCalendar, provider.OpCalendars, nil, &infos); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &RemoteError{Class: pluginClass(err)}
	}
	if infos == nil { // null is no answer
		return nil, &RemoteError{Class: ClassPluginError}
	}
	out := make([]RemoteCalendar, 0, len(infos))
	seen := map[string]bool{}
	for _, c := range infos {
		if !ValidPluginCalendarID(c.ID) || seen[c.ID] || len(out) >= maxPluginCalendars {
			continue
		}
		seen[c.ID] = true
		out = append(out, RemoteCalendar{RemoteURL: c.ID, Name: cutRunes(strings.TrimSpace(c.Name), MaxCalNameLen), Color: c.Color,
			Writable: c.Writable})
	}
	slices.SortStableFunc(out, func(a, b RemoteCalendar) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out, nil
}

// DiscoveredPluginCalendars returns the chosen calendars of a plugin
// source as the plugin lists them: name and color default to the plugin's;
// an id the plugin does not list is ErrInvalid (as with CalDAV, nothing
// unknown can be planted).
func (s *Service) DiscoveredPluginCalendars(ctx context.Context, pluginID string, want []RemoteCalendar) ([]RemoteCalendar, error) {
	found, err := s.DiscoverPlugin(ctx, pluginID)
	if err != nil {
		return nil, err
	}
	byID := map[string]RemoteCalendar{}
	for _, c := range found {
		byID[c.RemoteURL] = c
	}
	out := make([]RemoteCalendar, 0, len(want))
	for _, w := range want {
		c, ok := byID[w.RemoteURL]
		if !ok {
			return nil, invalid("calendars")
		}
		if strings.TrimSpace(w.Name) != "" {
			c.Name = w.Name
		}
		if w.Color != "" {
			c.Color = w.Color
		}
		out = append(out, c)
	}
	return out, nil
}

// pluginClass is the error class of a failed provider request.
func pluginClass(err error) string {
	if errors.Is(err, provider.ErrUnavailable) {
		return ClassPluginUnavailable
	}
	var pe *provider.Error
	if errors.As(err, &pe) && pe.Code == pluginsdk.CodeAuthFailed {
		return ClassPluginAuth
	}
	return ClassPluginError
}

// fetchPlugin syncs the calendars of a plugin source: the plugin's
// occurrences of the window replace the stored ones. class is the error
// class of the first failing calendar; the stored occurrences of a failing
// calendar stay. err is a local (database, context) failure.
func (s *Service) fetchPlugin(ctx context.Context, src Source, cals []Calendar, changed *[]string) (class string, err error) {
	if s.prov == nil || !s.prov.Available(src.PluginID) {
		return ClassPluginUnavailable, nil
	}
	from, to := Window(s.clock.Now())
	loc := s.location()
	s.refreshWritable(ctx, src, cals)
	for _, c := range cals {
		var occs []provider.Occurrence
		rerr := s.prov.Request(ctx, src.PluginID, provider.KindCalendar, provider.OpOccurrences,
			provider.OccurrencesRequest{CalendarID: c.RemoteURL, Start: from, End: to}, &occs)
		if rerr != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			if class == "" {
				class = pluginClass(rerr)
			}
			continue
		}
		if occs == nil { // null is no answer (an empty calendar is "[]"): keep what is stored
			if class == "" {
				class = ClassPluginError
			}
			continue
		}
		before, err := s.digest(ctx, c.ID)
		if err != nil {
			return "", err
		}
		if err := s.st.ReplaceOccurrences(ctx, c.ID, convertOccurrences(c.ID, occs, loc, from, to)); err != nil {
			if errors.Is(err, ErrNotFound) {
				continue // calendar removed meanwhile
			}
			return "", err
		}
		after, err := s.digest(ctx, c.ID)
		if err != nil {
			return "", err
		}
		if before != after {
			*changed = append(*changed, c.ID)
		}
	}
	return class, nil
}

// refreshWritable adopts a change of the Writable flag the plugin reports
// for its calendars (e.g. after the account's rights in the source changed).
// Best effort: a plugin that does not answer keeps the stored flags.
func (s *Service) refreshWritable(ctx context.Context, src Source, cals []Calendar) {
	var infos []provider.CalendarInfo
	if err := s.prov.Request(ctx, src.PluginID, provider.KindCalendar, provider.OpCalendars, nil, &infos); err != nil || infos == nil {
		return
	}
	writable := map[string]bool{}
	for _, i := range infos {
		writable[i.ID] = i.Writable
	}
	for _, c := range cals {
		if w, ok := writable[c.RemoteURL]; ok && w != c.Writable {
			if err := s.st.SetCalendarWritable(ctx, c.ID, w); err != nil && !errors.Is(err, ErrNotFound) {
				slog.Warn("calendar: updating the writable flag", "calendar", c.ID, "err", err)
			}
		}
	}
}

// SetCalendarWritable stores the writable flag of a plugin calendar.
func (s *Store) SetCalendarWritable(ctx context.Context, calID string, writable bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE calendars SET writable = ?, updated_at = ? WHERE id = ?`,
		b2i(writable), store.FormatTime(s.now()), calID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// occRow is an occurrence ready for calendar_occurrences.
type occRow struct {
	key, uid, title, location, description string
	start, end                             time.Time
	allDay, recurring                      bool
}

// parseWhen reads a time of a plugin: RFC 3339, a wall-clock time without
// zone (read in loc) or a date. dateOnly says it was a date.
func parseWhen(v string, loc *time.Location) (t time.Time, dateOnly, ok bool) {
	v = strings.TrimSpace(v)
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t, false, true
	}
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02T15:04"} {
		if t, err := time.ParseInLocation(layout, v, loc); err == nil {
			return t, false, true
		}
	}
	if t, err := time.ParseInLocation("2006-01-02", v, loc); err == nil {
		return t, true, true
	}
	return time.Time{}, false, false
}

func midnight(t time.Time, loc *time.Location) time.Time {
	y, m, d := t.In(loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, loc)
}

func cutRunes(s string, n int) string {
	if utf8.RuneCountInString(s) > n {
		return string([]rune(s)[:n])
	}
	return s
}

// convertOccurrences turns the occurrences of a plugin into rows: all-day
// events at local midnight (end exclusive, at least one day), timed events
// with end not before start, texts cut to their limits. Occurrences
// without key or a start that cannot be read are dropped, as are those
// outside the window [from, to]; a repeated key keeps the first, a duration
// is cut to a year, keys are prefixed with the calendar id, at most MaxOccurrencesPerCalendar (the earliest) stay.
// Sorted by start, then key.
func convertOccurrences(calID string, occs []provider.Occurrence, loc *time.Location, from, to time.Time) []occRow {
	var rows []occRow
	seen := map[string]bool{}
	for _, o := range occs {
		if o.Key == "" || len(o.Key) > maxKeyLen || seen[o.Key] || strings.ContainsFunc(o.Key, unicode.IsControl) {
			continue
		}
		start, startDate, ok := parseWhen(o.Start, loc)
		if !ok {
			continue
		}
		// The key carries the calendar id: the trigger log of automations is
		// keyed by occ_key only, and two calendars may use the same key.
		r := occRow{key: calID + "/" + o.Key, uid: cutRunes(o.UID, maxUIDLen), allDay: o.AllDay, recurring: o.Recurring,
			title: cutRunes(strings.TrimSpace(o.Title), MaxTitleLen), location: cutRunes(o.Location, MaxLocationLen),
			description: cutRunes(o.Description, MaxDescriptionLen)}
		if r.uid == "" {
			r.uid = cutRunes(o.Key, maxUIDLen)
		}
		end, endDate, endOK := parseWhen(o.End, loc)
		if r.allDay {
			r.start = midnight(start, loc)
			switch {
			case !endOK:
				r.end = r.start.AddDate(0, 0, 1)
			case endDate:
				r.end = end // exclusive date
			default:
				r.end = midnight(end, loc)
			}
			if !r.end.After(r.start) {
				r.end = midnight(r.start.AddDate(0, 0, 1), loc)
			}
		} else {
			r.start = start
			if startDate {
				r.start = midnight(start, loc)
			}
			r.end = r.start
			if endOK && end.After(r.start) {
				r.end = end
			}
		}
		seen[o.Key] = true
		if span := r.start.Add(maxOccurrenceSpan); r.end.After(span) {
			r.end = span
		}
		// Only what overlaps the window asked for.
		inWindow := r.start.Before(to) && r.end.After(from)
		if r.start.Equal(r.end) { // a point in time
			inWindow = !r.start.Before(from) && r.start.Before(to)
		}
		if !inWindow {
			continue
		}
		rows = append(rows, r)
	}
	slices.SortStableFunc(rows, func(a, b occRow) int {
		if c := a.start.Compare(b.start); c != 0 {
			return c
		}
		return strings.Compare(a.key, b.key)
	})
	if len(rows) > MaxOccurrencesPerCalendar {
		rows = rows[:MaxOccurrencesPerCalendar]
	}
	return rows
}

// ReplaceOccurrences replaces the occurrences of a plugin calendar with
// rows in one transaction. A missing calendar is ErrNotFound.
func (s *Store) ReplaceOccurrences(ctx context.Context, calID string, rows []occRow) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		if ok, err := exists(ctx, tx, "calendars", calID); err != nil {
			return err
		} else if !ok {
			return ErrNotFound
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM calendar_occurrences WHERE calendar_id = ?`, calID); err != nil {
			return err
		}
		for _, o := range rows {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO calendar_occurrences(calendar_id, href, uid, occ_key,
				start_utc, end_utc, all_day, title, location, description, private, recurring)
				VALUES (?,'',?,?,?,?,?,?,?,?,0,?)`, calID, o.uid, o.key, store.FormatTime(o.start), store.FormatTime(o.end),
				b2i(o.allDay), o.title, o.location, o.description, b2i(o.recurring)); err != nil {
				return err
			}
		}
		return nil
	})
}

// isPluginCalendar reports whether the calendar belongs to a plugin source.
func (s *Store) isPluginCalendar(ctx context.Context, calID string) (bool, error) {
	var kind string
	err := s.db.QueryRowContext(ctx, `SELECT s.kind FROM calendars c JOIN calendar_sources s ON s.id = c.source_id
		WHERE c.id = ?`, calID).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil // missing calendar: the caller reports it
	}
	if err != nil { // never treat a failing database as "not a plugin calendar": Materialize would wipe the occurrences
		return false, err
	}
	return kind == KindPlugin, nil
}

// sourcesOfPlugin returns the ids of the plugin sources of a plugin; with
// calendarIDs (plugin calendar ids) only those that have one of them.
func (s *Store) sourcesOfPlugin(ctx context.Context, pluginID string, calendarIDs []string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT s.id FROM calendar_sources s JOIN calendars c ON c.source_id = s.id
		WHERE s.kind = 'plugin' AND s.plugin_id = ? ORDER BY s.id`, pluginID)
	if err != nil {
		return nil, err
	}
	var all []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		all = append(all, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(calendarIDs) == 0 {
		return all, err
	}
	var out []string
	for _, id := range all {
		cals, err := s.ListCalendars(ctx, id)
		if err != nil {
			return nil, err
		}
		if slices.ContainsFunc(cals, func(c Calendar) bool { return slices.Contains(calendarIDs, c.RemoteURL) }) {
			out = append(out, id)
		}
	}
	return out, nil
}

// statusSettle is how long after a status change of a plugin its sources
// are synced (the plugin needs a moment to report Ready).
const statusSettle = 2 * time.Second

// watchProviders syncs plugin sources at once when their plugin reports
// ProviderChanged, and shortly after it changed its status. It returns
// when ctx ends.
func (s *Service) watchProviders(ctx context.Context) {
	if s.bus == nil {
		return
	}
	sub := s.bus.SubscribeWithStats(64, events.KindProviderChanged, events.KindPluginStatus)
	defer sub.Cancel()
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-sub.C:
			var ids []string
			var err error
			delay := time.Duration(0)
			switch p := ev.Payload.(type) {
			case provider.ChangedEvent:
				if p.Kind != provider.KindCalendar {
					continue
				}
				ids, err = s.st.sourcesOfPlugin(ctx, p.PluginID, p.IDs)
			case provider.StatusEvent:
				ids, err = s.st.sourcesOfPlugin(ctx, p.ProviderPluginID(), nil)
				delay = statusSettle
			default:
				continue
			}
			if err != nil {
				slog.Error("calendar: plugin sources of an event", "err", err)
				continue
			}
			resync := func() {
				for _, id := range ids {
					s.ResyncSoon(id)
				}
			}
			if delay == 0 {
				resync()
			} else if len(ids) > 0 {
				time.AfterFunc(delay, resync)
			}
		}
	}
}
