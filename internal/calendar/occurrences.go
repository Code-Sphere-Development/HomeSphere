package calendar

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"smarthome/internal/calendar/ical"
	"smarthome/internal/devices"
	"smarthome/internal/policy"
	"smarthome/internal/store"
)

// problemRank orders object problems: rrule_unsupported before truncated
// before tz_unknown.
func problemRank(p string) int {
	switch p {
	case ProblemRRuleUnsupported:
		return 3
	case ProblemTruncated:
		return 2
	case ProblemTZUnknown:
		return 1
	}
	return 0
}

func worse(a, b string) string {
	if problemRank(b) > problemRank(a) {
		return b
	}
	return a
}

// ReplaceObjects replaces the raw copy of a calendar with objs and stores
// the calendar's change tag in one transaction. At most MaxObjects (5000)
// objects are kept, the first ones by href; when objects were cut, the last
// kept one gets problem "truncated" (Materialize keeps it); an object
// handed in with problem "truncated" (the caller cut its input) keeps it.
// All other problems are reset; an object larger than MaxObjectBytes is stored with
// empty data and problem "truncated"; Materialize computes them. Occurrences stay until the
// next Materialize.
func (s *Store) ReplaceObjects(ctx context.Context, calID string, objs []Object, ctag string) error {
	sorted := slices.Clone(objs)
	slices.SortStableFunc(sorted, func(a, b Object) int { return cmp.Compare(a.Href, b.Href) })
	sorted = slices.CompactFunc(sorted, func(a, b Object) bool { return a.Href == b.Href })
	cut := len(sorted) > MaxObjects
	if cut {
		sorted = sorted[:MaxObjects]
	}
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		if ok, err := exists(ctx, tx, "calendars", calID); err != nil {
			return err
		} else if !ok {
			return ErrNotFound
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM calendar_objects WHERE calendar_id = ?`, calID); err != nil {
			return err
		}
		for i, o := range sorted {
			problem := ""
			if o.Problem == ProblemTruncated || (cut && i == len(sorted)-1) {
				problem = ProblemTruncated
			}
			if len(o.ICS) > MaxObjectBytes {
				// Too big to keep: stored without data so the object stays
				// listed with the hint.
				o.ICS, problem = "", ProblemTruncated
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO calendar_objects(calendar_id, href, uid, etag, ics, problem)
				VALUES (?,?,?,?,?,?)`, calID, o.Href, o.UID, o.ETag, o.ICS, problem); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `UPDATE calendars SET ctag = ?, updated_at = ? WHERE id = ?`,
			ctag, store.FormatTime(s.now()), calID)
		return err
	})
}

// Objects returns the stored objects of a calendar by href.
func (s *Store) Objects(ctx context.Context, calID string) ([]Object, error) {
	return loadObjects(ctx, s.db, calID)
}

func loadObjects(ctx context.Context, q queryer, calID string) ([]Object, error) {
	rows, err := q.QueryContext(ctx, `SELECT href, uid, etag, ics, problem FROM calendar_objects
		WHERE calendar_id = ? ORDER BY href`, calID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Object{}
	for rows.Next() {
		var o Object
		if err := rows.Scan(&o.Href, &o.UID, &o.ETag, &o.ICS, &o.Problem); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// Materialize re-parses the objects of a calendar, expands them into the
// window around now (see Window; all-day events and floating times in loc)
// and replaces the calendar's occurrences in one transaction. It also
// stores one problem per object (the worst of its events). Each object is
// expanded on its own; a repeated occ_key keeps the first object by href.
// At most MaxOccurrencesPerCalendar occurrences are kept (the earliest by
// start); the objects of dropped ones are flagged truncated. Objects that
// do not parse are skipped.
func (s *Store) Materialize(ctx context.Context, calID string, loc *time.Location) error {
	if loc == nil {
		loc = time.Local
	}
	from, to := Window(s.now())
	if ok, err := exists(ctx, s.db, "calendars", calID); err != nil {
		return err
	} else if !ok {
		return ErrNotFound
	}
	// A plugin calendar has no objects: its occurrences come from the
	// plugin (ReplaceOccurrences) and must not be expanded away.
	if plugin, err := s.isPluginCalendar(ctx, calID); err != nil || plugin {
		return err
	}
	objs, err := loadObjects(ctx, s.db, calID)
	if err != nil {
		return err
	}
	// Every object is expanded on its own: RFC 4791 keeps all components of
	// a UID in one resource, so an override or cancellation in one object
	// must not touch another's occurrences.
	type row struct {
		ical.Occurrence
		obj int
	}
	objProblem := make([]string, len(objs))
	var rows []row
	seen := map[string]bool{}
	sortRows := func() {
		slices.SortStableFunc(rows, func(a, b row) int {
			if c := a.Start.Compare(b.Start); c != 0 {
				return c
			}
			if c := cmp.Compare(a.Key, b.Key); c != 0 {
				return c
			}
			return cmp.Compare(a.obj, b.obj)
		})
	}
	// cut keeps the earliest MaxOccurrencesPerCalendar rows and flags the
	// objects the dropped ones belonged to.
	cut := func() {
		sortRows()
		for _, r := range rows[MaxOccurrencesPerCalendar:] {
			objProblem[r.obj] = worse(objProblem[r.obj], ProblemTruncated)
		}
		rows = rows[:MaxOccurrencesPerCalendar]
	}
	for i, o := range objs {
		if o.Problem == ProblemTruncated {
			objProblem[i] = ProblemTruncated
		}
		comp, err := ical.Parse(strings.NewReader(o.ICS))
		if err != nil {
			continue
		}
		events := ical.Events(comp, loc)
		for _, e := range events {
			objProblem[i] = worse(objProblem[i], e.Problem)
		}
		occs, problems := ical.Expand(events, from, to)
		for _, p := range problems {
			objProblem[i] = worse(objProblem[i], p)
		}
		for _, oc := range occs {
			if seen[oc.Key] {
				continue // same occ_key in an earlier object (by href): first wins
			}
			seen[oc.Key] = true
			rows = append(rows, row{oc, i})
		}
		if len(rows) > 2*MaxOccurrencesPerCalendar {
			cut()
		}
	}
	if len(rows) > MaxOccurrencesPerCalendar {
		cut()
	}
	sortRows()

	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM calendar_occurrences WHERE calendar_id = ?`, calID); err != nil {
			return err
		}
		stmt, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO calendar_occurrences(calendar_id, href, uid, occ_key,
			start_utc, end_utc, all_day, title, location, description, private, recurring)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, o := range rows {
			e := o.Event
			if _, err := stmt.ExecContext(ctx, calID, objs[o.obj].Href, e.UID, o.Key, store.FormatTime(o.Start),
				store.FormatTime(o.End), b2i(o.AllDay), e.Summary, e.Location, e.Description,
				b2i(e.Private), b2i(o.Recurring)); err != nil {
				return err
			}
		}
		for i, o := range objs {
			if _, err := tx.ExecContext(ctx, `UPDATE calendar_objects SET problem = ? WHERE calendar_id = ? AND href = ?`,
				objProblem[i], calID, o.Href); err != nil {
				return err
			}
		}
		return nil
	})
}

// MaterializeAll runs Materialize for every calendar (the daily rerun that
// moves the window along). A failing calendar does not stop the others;
// the errors are joined.
func (s *Store) MaterializeAll(ctx context.Context, loc *time.Location) error {
	cals, err := s.ListCalendars(ctx, "")
	if err != nil {
		return err
	}
	var errs []error
	for _, c := range cals {
		if err := s.Materialize(ctx, c.ID, loc); err != nil {
			errs = append(errs, fmt.Errorf("calendar %s: %w", c.ID, err))
		}
	}
	return errors.Join(errs...)
}

// Occurrences returns the occurrences overlapping [from, to) of the
// calendars the subject can see (calIDs empty: all visible ones; ids the
// subject cannot see are ignored). Private events are masked for viewers
// below edit on their calendar. Sorted by start, all-day first, title
// (case-insensitive), calendar name.
func (s *Store) Occurrences(ctx context.Context, sub policy.Subject, from, to time.Time, calIDs []string) ([]Occurrence, error) {
	out := []Occurrence{}
	visible, err := s.VisibleCalendars(ctx, sub)
	if err != nil {
		return nil, err
	}
	var want map[string]bool
	if len(calIDs) > 0 {
		want = map[string]bool{}
		for _, id := range calIDs {
			want[id] = true
		}
	}
	type info struct {
		cal      CalendarWithLevel
		editable bool
	}
	infos := map[string]info{}
	kinds := map[string]string{}
	rows, err := s.db.QueryContext(ctx, `SELECT id, kind FROM calendar_sources`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id, kind string
		if err := rows.Scan(&id, &kind); err != nil {
			rows.Close()
			return nil, err
		}
		kinds[id] = kind
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, c := range visible {
		if want != nil && !want[c.ID] {
			continue
		}
		infos[c.ID] = info{cal: c, editable: c.Level.AtLeast(LevelEdit) && c.Writable && (kinds[c.SourceID] == KindCalDAV || kinds[c.SourceID] == KindPlugin)}
	}
	if len(infos) == 0 {
		return out, nil
	}
	f, t := store.FormatTime(from), store.FormatTime(to)
	rs, err := s.db.QueryContext(ctx, `SELECT calendar_id, href, uid, occ_key, start_utc, end_utc, all_day, title,
		location, description, private, recurring FROM calendar_occurrences
		WHERE start_utc < ? AND (end_utc > ? OR (start_utc = end_utc AND start_utc >= ?))`, t, f, f)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	for rs.Next() {
		var o Occurrence
		var start, end string
		var allDay, private, recurring int
		if err := rs.Scan(&o.CalendarID, &o.Href, &o.UID, &o.Key, &start, &end, &allDay, &o.Title, &o.Location,
			&o.Description, &private, &recurring); err != nil {
			return nil, err
		}
		in, ok := infos[o.CalendarID]
		if !ok {
			continue
		}
		o.Start, _ = store.ParseTime(start)
		o.End, _ = store.ParseTime(end)
		o.AllDay, o.Recurring = allDay != 0, recurring != 0
		o.CalendarName, o.Color = in.cal.Name, in.cal.Color
		if private != 0 && !in.cal.Level.AtLeast(LevelEdit) {
			o.Title, o.Location, o.Description, o.Private = "", "", "", true
		} else {
			o.Private = false
		}
		o.Editable = in.editable && !o.Recurring
		out = append(out, o)
	}
	if err := rs.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(out, func(a, b Occurrence) int {
		if c := a.Start.Compare(b.Start); c != 0 {
			return c
		}
		if a.AllDay != b.AllDay {
			if a.AllDay {
				return -1
			}
			return 1
		}
		if c := cmp.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)); c != 0 {
			return c
		}
		if c := devices.NaturalCompare(a.CalendarName, b.CalendarName); c != 0 {
			return c
		}
		if c := cmp.Compare(a.CalendarID, b.CalendarID); c != 0 {
			return c
		}
		return cmp.Compare(a.Key, b.Key)
	})
	return out, nil
}
