package calendar

import (
	"context"
	"database/sql"

	"smarthome/internal/policy"
)

// Decide is the level of a subject on a calendar whose access entries
// were loaded beforehand (spec §8, the rule of the task lists): a disabled
// user gets none, an admin edit; otherwise the user's own entry if there
// is one, else the highest level of the user's roles, else none.
func Decide(entries []AccessEntry, sub policy.Subject) Level {
	return policy.DecideLevel(sub, entries, LevelNone, LevelEdit, Level.rank,
		func(e AccessEntry) (string, string, Level) { return e.UserID, e.RoleID, e.Level })
}

// loadAccess returns the access entries by calendar id, of one calendar or
// (calID "") of all; user entries first, then role entries, each by id.
func loadAccess(ctx context.Context, q queryer, calID string) (map[string][]AccessEntry, error) {
	query := `SELECT calendar_id, COALESCE(user_id,''), COALESCE(role_id,''), level FROM calendar_access`
	args := []any{}
	if calID != "" {
		query += ` WHERE calendar_id = ?`
		args = append(args, calID)
	}
	rows, err := q.QueryContext(ctx, query+` ORDER BY user_id IS NULL, user_id, role_id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]AccessEntry{}
	for rows.Next() {
		var id string
		var e AccessEntry
		if err := rows.Scan(&id, &e.UserID, &e.RoleID, &e.Level); err != nil {
			return nil, err
		}
		out[id] = append(out[id], e)
	}
	return out, rows.Err()
}

// Access returns the access list of a calendar; a missing calendar is
// ErrNotFound.
func (s *Store) Access(ctx context.Context, calID string) ([]AccessEntry, error) {
	if ok, err := exists(ctx, s.db, "calendars", calID); err != nil {
		return nil, err
	} else if !ok {
		return nil, ErrNotFound
	}
	m, err := loadAccess(ctx, s.db, calID)
	if err != nil {
		return nil, err
	}
	if m[calID] == nil {
		return []AccessEntry{}, nil
	}
	return m[calID], nil
}

// AllAccess returns the access list of every calendar by calendar id; a
// calendar without entries maps to an empty slice.
func (s *Store) AllAccess(ctx context.Context) (map[string][]AccessEntry, error) {
	cals, err := s.ListCalendars(ctx, "")
	if err != nil {
		return nil, err
	}
	m, err := loadAccess(ctx, s.db, "")
	if err != nil {
		return nil, err
	}
	out := make(map[string][]AccessEntry, len(cals))
	for _, c := range cals {
		out[c.ID] = m[c.ID]
		if out[c.ID] == nil {
			out[c.ID] = []AccessEntry{}
		}
	}
	return out, nil
}

// SetAccess replaces the access list of a calendar. Each entry names
// exactly one existing user or role, once, with a valid level; otherwise
// ErrInvalid and nothing changes.
func (s *Store) SetAccess(ctx context.Context, calID string, entries []AccessEntry) error {
	seen := map[string]bool{}
	for _, e := range entries {
		if (e.UserID == "") == (e.RoleID == "") || !e.Level.Valid() {
			return invalid("access")
		}
		key := "u" + e.UserID + "r" + e.RoleID
		if seen[key] {
			return invalid("access")
		}
		seen[key] = true
	}
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		if ok, err := exists(ctx, tx, "calendars", calID); err != nil {
			return err
		} else if !ok {
			return ErrNotFound
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM calendar_access WHERE calendar_id = ?`, calID); err != nil {
			return err
		}
		for _, e := range entries {
			table, id := "users", e.UserID
			if e.RoleID != "" {
				table, id = "roles", e.RoleID
			}
			if ok, err := exists(ctx, tx, table, id); err != nil {
				return err
			} else if !ok {
				return invalid("access")
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO calendar_access(calendar_id, user_id, role_id, level)
				VALUES (?,?,?,?)`, calID, nullStr(e.UserID), nullStr(e.RoleID), string(e.Level)); err != nil {
				return err
			}
		}
		return nil
	})
}

// LevelFor returns the subject's level on a calendar; a missing calendar
// is ErrNotFound. Callers treat LevelNone like a missing calendar (404).
func (s *Store) LevelFor(ctx context.Context, sub policy.Subject, calID string) (Level, error) {
	if ok, err := exists(ctx, s.db, "calendars", calID); err != nil {
		return LevelNone, err
	} else if !ok {
		return LevelNone, ErrNotFound
	}
	if sub.Disabled {
		return LevelNone, nil
	}
	if sub.IsAdmin {
		return LevelEdit, nil
	}
	m, err := loadAccess(ctx, s.db, calID)
	if err != nil {
		return LevelNone, err
	}
	return Decide(m[calID], sub), nil
}

// VisibleCalendars returns the calendars the subject has at least view on,
// with the level, by name.
func (s *Store) VisibleCalendars(ctx context.Context, sub policy.Subject) ([]CalendarWithLevel, error) {
	out := []CalendarWithLevel{}
	if sub.Disabled {
		return out, nil
	}
	cals, err := s.ListCalendars(ctx, "")
	if err != nil {
		return nil, err
	}
	var entries map[string][]AccessEntry
	if !sub.IsAdmin {
		if entries, err = loadAccess(ctx, s.db, ""); err != nil {
			return nil, err
		}
	}
	for _, c := range cals {
		if lvl := Decide(entries[c.ID], sub); lvl.AtLeast(LevelView) {
			out = append(out, CalendarWithLevel{Calendar: c, Level: lvl})
		}
	}
	return out, nil
}
