package dashboards

import (
	"context"
	"database/sql"
	"log/slog"
	"slices"
	"strings"

	"smarthome/internal/ids"
	"smarthome/internal/policy"
)

// Resource kinds of access lists.
const (
	KindDashboard = "dashboard"
	KindApp       = "app"
)

// AccessEntry allows or denies one user or one role (exactly one of UserID
// and RoleID is set).
type AccessEntry struct {
	UserID, RoleID string
	Allowed        bool
}

// Decide is the access decision for a resource whose entries were loaded
// beforehand (AccessAll), for callers that filter a list in one query.
func Decide(entries []AccessEntry, s policy.Subject) bool { return decide(entries, s) }

// decide applies Spec 7.3: admins always; an entry for the user beats the
// entries of roles; of the roles one allowing entry is enough; default no.
func decide(entries []AccessEntry, s policy.Subject) bool {
	if s.Disabled {
		return false
	}
	if s.IsAdmin {
		return true
	}
	roles := make(map[string]bool, len(s.RoleIDs))
	for _, r := range s.RoleIDs {
		roles[r] = true
	}
	allowedByRole := false
	for _, e := range entries {
		if e.UserID != "" && e.UserID == s.UserID {
			return e.Allowed
		}
		if e.RoleID != "" && roles[e.RoleID] && e.Allowed {
			allowedByRole = true
		}
	}
	return allowedByRole
}

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func loadEntries(ctx context.Context, q queryer, kind string) (map[string][]AccessEntry, error) {
	rows, err := q.QueryContext(ctx, `SELECT resource_id, COALESCE(user_id,''), COALESCE(role_id,''), allowed
		FROM access_entries WHERE resource_kind = ?`, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]AccessEntry{}
	for rows.Next() {
		var id string
		var e AccessEntry
		var allowed int
		if err := rows.Scan(&id, &e.UserID, &e.RoleID, &allowed); err != nil {
			return nil, err
		}
		e.Allowed = allowed != 0
		out[id] = append(out[id], e)
	}
	return out, rows.Err()
}

// CanOpen reports whether the subject may open the dashboard or app. A
// failure to read the list denies.
func (s *Service) CanOpen(ctx context.Context, kind, id string, sub policy.Subject) bool {
	if sub.Disabled {
		return false
	}
	if sub.IsAdmin {
		return true
	}
	list, err := s.Access(ctx, kind, id)
	if err != nil {
		slog.Error("dashboards: read access list", "kind", kind, "id", id, "err", err)
		return false
	}
	if decide(list, sub) {
		return true
	}
	if kind != KindDashboard || len(s.audience) == 0 || !sessionViewer(ctx) || audienceBlocked(list, sub) {
		return false
	}
	d, err := s.Get(ctx, id)
	if err != nil {
		return false
	}
	fn := s.audience[d.Template]
	return fn != nil && fn(ctx, sub)
}

type sessionViewerKey struct{}

// WithSessionViewer marks ctx as a request of a signed-in person (a
// browser session). Only those are admitted through a template audience:
// API tokens open template dashboards through access lists alone.
func WithSessionViewer(ctx context.Context) context.Context {
	return context.WithValue(ctx, sessionViewerKey{}, true)
}

func sessionViewer(ctx context.Context) bool { v, _ := ctx.Value(sessionViewerKey{}).(bool); return v }

// audienceBlocked reports whether a template audience does not apply: the
// access list holds an allow entry (an allow list is final, whoever is not on
// it stays out) or denies the user explicitly.
func audienceBlocked(entries []AccessEntry, sub policy.Subject) bool {
	for _, e := range entries {
		if e.Allowed {
			return true
		}
	}
	return deniesUser(entries, sub)
}

// deniesUser reports whether the access list denies the user explicitly
// (a user entry not allowing, else a role entry of the user not allowing):
// that beats a template audience.
func deniesUser(entries []AccessEntry, sub policy.Subject) bool {
	for _, e := range entries {
		if e.UserID != "" && e.UserID == sub.UserID {
			return !e.Allowed
		}
	}
	for _, e := range entries {
		if e.RoleID != "" && !e.Allowed && slices.Contains(sub.RoleIDs, e.RoleID) {
			return true
		}
	}
	return false
}

// SetTemplateAudience lets whoever fn admits open the dashboards of a
// template, besides those their access list allows (the Aufgaben
// dashboard: everyone who sees a task list; its widgets filter by the
// lists' own rights). An explicit user deny in the access list still wins,
// and only session requests (WithSessionViewer) are admitted this way.
// Call before serving.
func (s *Service) SetTemplateAudience(template string, fn func(ctx context.Context, sub policy.Subject) bool) {
	if s.audience == nil {
		s.audience = map[string]func(context.Context, policy.Subject) bool{}
	}
	s.audience[template] = fn
}

// openable returns the ids of the given kind the subject may open, among
// the given candidates.
func (s *Service) openable(ctx context.Context, kind string, candidates []Dashboard, sub policy.Subject) (map[string]bool, error) {
	out := make(map[string]bool, len(candidates))
	if sub.Disabled {
		return out, nil
	}
	var entries map[string][]AccessEntry
	if !sub.IsAdmin {
		var err error
		if entries, err = loadEntries(ctx, s.db, kind); err != nil {
			return nil, err
		}
	}
	admitted := map[string]bool{} // per template, asked once
	for _, d := range candidates {
		if sub.IsAdmin || decide(entries[d.ID], sub) {
			out[d.ID] = true
			continue
		}
		fn := s.audience[d.Template]
		if kind != KindDashboard || fn == nil || !sessionViewer(ctx) || audienceBlocked(entries[d.ID], sub) {
			continue
		}
		ok, asked := admitted[d.Template]
		if !asked {
			ok = fn(ctx, sub)
			admitted[d.Template] = ok
		}
		if ok {
			out[d.ID] = true
		}
	}
	return out, nil
}

// AccessAll returns the access lists of all resources of a kind by resource
// id, in one query (no entry: no key).
func (s *Service) AccessAll(ctx context.Context, kind string) (map[string][]AccessEntry, error) {
	return loadEntries(ctx, s.db, kind)
}

// Access returns the access list of a resource: user entries first, then
// role entries, each by ID.
func (s *Service) Access(ctx context.Context, kind, id string) ([]AccessEntry, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT COALESCE(user_id,''), COALESCE(role_id,''), allowed
		FROM access_entries WHERE resource_kind = ? AND resource_id = ?
		ORDER BY user_id IS NULL, user_id, role_id`, kind, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AccessEntry{}
	for rows.Next() {
		var e AccessEntry
		var allowed int
		if err := rows.Scan(&e.UserID, &e.RoleID, &allowed); err != nil {
			return nil, err
		}
		e.Allowed = allowed != 0
		out = append(out, e)
	}
	return out, rows.Err()
}

// SetAccess replaces the access list of a resource. Each entry names
// exactly one existing user or role, once; otherwise ErrInvalid and nothing
// changes.
func (s *Service) SetAccess(ctx context.Context, kind, id string, entries []AccessEntry) error {
	if kind != KindDashboard && kind != KindApp {
		return ErrInvalid
	}
	seen := map[string]bool{}
	for _, e := range entries {
		if (e.UserID == "") == (e.RoleID == "") {
			return ErrInvalid
		}
		key := "u" + e.UserID + "r" + e.RoleID
		if seen[key] {
			return ErrInvalid
		}
		seen[key] = true
	}
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM access_entries WHERE resource_kind = ? AND resource_id = ?`, kind, id); err != nil {
			return err
		}
		for _, e := range entries {
			_, err := tx.ExecContext(ctx, `INSERT INTO access_entries(id, resource_kind, resource_id, user_id, role_id, allowed)
				VALUES (?,?,?,NULLIF(?,''),NULLIF(?,''),?)`, ids.New(), kind, id, e.UserID, e.RoleID, b2i(e.Allowed))
			if err != nil {
				if strings.Contains(err.Error(), "FOREIGN KEY constraint failed") {
					return ErrInvalid
				}
				return err
			}
		}
		return nil
	})
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
