package tasks

import (
	"context"

	"smarthome/internal/policy"
)

// Decide is the level of a subject on a list whose access entries were
// loaded beforehand (spec §6, the rule of the dashboard access lists with
// levels): a disabled user gets none, an admin edit; otherwise the user's
// own entry if there is one, else the highest level of the user's roles,
// else none.
func Decide(entries []AccessEntry, sub policy.Subject) Level {
	if sub.Disabled {
		return LevelNone
	}
	if sub.IsAdmin {
		return LevelEdit
	}
	roles := make(map[string]bool, len(sub.RoleIDs))
	for _, r := range sub.RoleIDs {
		roles[r] = true
	}
	best := LevelNone
	for _, e := range entries {
		if e.UserID != "" && e.UserID == sub.UserID {
			return e.Level
		}
		if e.RoleID != "" && roles[e.RoleID] && e.Level.rank() > best.rank() {
			best = e.Level
		}
	}
	return best
}

// LevelFor returns the subject's level on a list; a missing list is
// ErrNotFound. Callers treat LevelNone like a missing list (404).
func (s *Store) LevelFor(ctx context.Context, sub policy.Subject, listID string) (Level, error) {
	if ok, err := exists(ctx, s.db, "task_lists", listID); err != nil {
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
	m, err := loadAccess(ctx, s.db, listID)
	if err != nil {
		return LevelNone, err
	}
	return Decide(m[listID], sub), nil
}

// VisibleLists returns the lists the subject has at least view on, with
// the level, by name.
func (s *Store) VisibleLists(ctx context.Context, sub policy.Subject) ([]ListWithLevel, error) {
	out := []ListWithLevel{}
	if sub.Disabled {
		return out, nil
	}
	lists, err := s.ListLists(ctx)
	if err != nil {
		return nil, err
	}
	var entries map[string][]AccessEntry
	if !sub.IsAdmin {
		if entries, err = loadAccess(ctx, s.db, ""); err != nil {
			return nil, err
		}
	}
	for _, l := range lists {
		if lvl := Decide(entries[l.ID], sub); lvl.AtLeast(LevelView) {
			out = append(out, ListWithLevel{List: l, Level: lvl})
		}
	}
	return out, nil
}
