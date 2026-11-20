package policy

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"smarthome/internal/events"
	"smarthome/internal/ids"
	"smarthome/internal/store"
)

// Errors returned by Store.
var (
	ErrNotFound = errors.New("policy: grant not found")
	ErrInvalid  = errors.New("policy: invalid grant")
)

// GrantView is a Grant with display data for listings.
type GrantView struct {
	Grant
	SubjectName string
}

// Store persists grants.
type Store struct {
	db  *store.DB
	bus *events.Bus
	gen atomic.Uint64 // bumped on every change made through this Store
}

// NewStore creates the grants store. bus may be nil.
func NewStore(db *store.DB, bus *events.Bus) *Store { return &Store{db: db, bus: bus} }

func (s *Store) changed(what string) {
	s.gen.Add(1)
	if s.bus != nil {
		s.bus.Publish(events.Event{Kind: events.KindPolicyChanged, Payload: what})
	}
}

// ValidateGrant checks a grant's fields (subject, target kind, level,
// validity window) like Create does, without looking anything up; errors
// wrap ErrInvalid. For the configuration import.
func ValidateGrant(g Grant) error { return validate(g) }

func validate(g Grant) error {
	if (g.UserID == "") == (g.RoleID == "") {
		return fmt.Errorf("%w: exactly one of user and role required", ErrInvalid)
	}
	if !g.Target.Valid() {
		return fmt.Errorf("%w: unknown target kind %q", ErrInvalid, g.Target)
	}
	if (g.Target == TargetAll) != (g.TargetID == "") {
		return fmt.Errorf("%w: target id must be empty exactly for kind all", ErrInvalid)
	}
	if g.Level < LevelNone || g.Level > LevelControl {
		return fmt.Errorf("%w: level %d", ErrInvalid, g.Level)
	}
	if g.ValidFrom != nil && g.ValidUntil != nil && !g.ValidUntil.After(*g.ValidFrom) {
		return fmt.Errorf("%w: valid_until must be after valid_from", ErrInvalid)
	}
	return nil
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func fmtTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return store.FormatTime(*t)
}

// Create stores a new grant (a fresh ID is assigned) and returns it.
func (s *Store) Create(ctx context.Context, g Grant) (Grant, error) {
	if err := validate(g); err != nil {
		return Grant{}, err
	}
	g.ID = ids.New()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO grants (id, user_id, role_id, target_kind, target_id, level, valid_from, valid_until, created_at)
		 VALUES (?,?,?,?,?,?,?,?,?)`,
		g.ID, nullStr(g.UserID), nullStr(g.RoleID), string(g.Target), g.TargetID, int(g.Level),
		fmtTime(g.ValidFrom), fmtTime(g.ValidUntil), store.FormatTime(time.Now()))
	if err != nil {
		return Grant{}, err
	}
	s.changed("grant:" + g.ID)
	return g, nil
}

// Update replaces all fields of the grant with g.ID.
func (s *Store) Update(ctx context.Context, g Grant) error {
	if err := validate(g); err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE grants SET user_id=?, role_id=?, target_kind=?, target_id=?, level=?, valid_from=?, valid_until=? WHERE id=?`,
		nullStr(g.UserID), nullStr(g.RoleID), string(g.Target), g.TargetID, int(g.Level),
		fmtTime(g.ValidFrom), fmtTime(g.ValidUntil), g.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	s.changed("grant:" + g.ID)
	return nil
}

// Delete removes a grant.
func (s *Store) Delete(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM grants WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	s.changed("grant:" + id)
	return nil
}

// DeleteByTarget removes all grants pointing at the given area, device or
// capability. Called when the target is deleted so no grant is left dangling.
func (s *Store) DeleteByTarget(ctx context.Context, kind TargetKind, id string) error {
	if err := checkDeleteTarget(kind, id); err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM grants WHERE target_kind = ? AND target_id = ?`, string(kind), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		s.changed(fmt.Sprintf("target:%s:%s", kind, id))
	}
	return nil
}

// DeleteByTargetTx is DeleteByTarget inside the caller's transaction, so the
// grants vanish atomically with their target. It returns the number of
// deleted grants and publishes nothing: after a successful commit with n > 0
// the caller must call NotifyChanged.
func (s *Store) DeleteByTargetTx(ctx context.Context, tx *sql.Tx, kind TargetKind, id string) (int, error) {
	if err := checkDeleteTarget(kind, id); err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM grants WHERE target_kind = ? AND target_id = ?`, string(kind), id)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

func checkDeleteTarget(kind TargetKind, id string) error {
	if kind == TargetAll || !kind.Valid() || id == "" {
		return fmt.Errorf("%w: cannot delete by target %q/%q", ErrInvalid, kind, id)
	}
	return nil
}

// NotifyChanged announces grant changes made in a committed transaction
// through the *Tx methods: the Engine cache is invalidated and
// events.KindPolicyChanged is published.
func (s *Store) NotifyChanged() { s.changed("tx") }

const grantCols = `g.id, g.user_id, g.role_id, g.target_kind, g.target_id, g.level, g.valid_from, g.valid_until`

func scanGrant(r interface{ Scan(...any) error }, extra ...any) (Grant, error) {
	var (
		g        Grant
		uid, rid sql.NullString
		kind     string
		lvl      int
		vf, vu   sql.NullString
	)
	dest := append([]any{&g.ID, &uid, &rid, &kind, &g.TargetID, &lvl, &vf, &vu}, extra...)
	if err := r.Scan(dest...); err != nil {
		return Grant{}, err
	}
	g.UserID, g.RoleID, g.Target, g.Level = uid.String, rid.String, TargetKind(kind), Level(lvl)
	for _, p := range []struct {
		in  sql.NullString
		out **time.Time
	}{{vf, &g.ValidFrom}, {vu, &g.ValidUntil}} {
		if !p.in.Valid {
			continue
		}
		t, err := store.ParseTime(p.in.String)
		if err != nil {
			return Grant{}, fmt.Errorf("policy: grant %s: bad time %q: %w", g.ID, p.in.String, err)
		}
		*p.out = &t
	}
	return g, nil
}

// Get returns the grant with the given ID (ErrNotFound if there is none).
func (s *Store) Get(ctx context.Context, id string) (Grant, error) {
	g, err := scanGrant(s.db.QueryRowContext(ctx, `SELECT `+grantCols+` FROM grants g WHERE g.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Grant{}, ErrNotFound
	}
	return g, err
}

// loadAll returns every grant (stable order by ID); used by the Engine cache.
func (s *Store) loadAll(ctx context.Context) ([]Grant, error) { return loadAllFrom(ctx, s.db) }

// loadAllFrom is loadAll on any querier (the database or a transaction).
func loadAllFrom(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}) ([]Grant, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+grantCols+` FROM grants g ORDER BY g.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Grant
	for rows.Next() {
		g, err := scanGrant(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// ListForSubject returns the grants of the user and of all the subject's
// roles, sorted by target kind (all, area, device, capability), target ID, ID.
func (s *Store) ListForSubject(ctx context.Context, sub Subject) ([]Grant, error) {
	all, err := s.loadAll(ctx)
	if err != nil {
		return nil, err
	}
	var out []Grant
	for _, g := range all {
		if g.forSubject(sub) {
			out = append(out, g)
		}
	}
	sortGrants(out)
	return out, nil
}

var kindOrder = map[TargetKind]int{TargetAll: 0, TargetArea: 1, TargetDevice: 2, TargetCapability: 3}

func sortGrants(gs []Grant) {
	sortSlice(gs, func(a, b Grant) bool {
		if kindOrder[a.Target] != kindOrder[b.Target] {
			return kindOrder[a.Target] < kindOrder[b.Target]
		}
		if a.TargetID != b.TargetID {
			return a.TargetID < b.TargetID
		}
		return a.ID < b.ID
	})
}

// ListAll returns all grants for administration, sorted by subject name
// (case-insensitive), then target kind (all, area, device, capability), then
// target display name (case-insensitive; targets without a name sort by id).
func (s *Store) ListAll(ctx context.Context) ([]GrantView, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+grantCols+`, COALESCE(u.display_name, r.name, '')
		FROM grants g
		LEFT JOIN users u ON u.id = g.user_id
		LEFT JOIN roles r ON r.id = g.role_id
		LEFT JOIN areas ta ON g.target_kind = 'area' AND ta.id = g.target_id
		LEFT JOIN devices td ON g.target_kind = 'device' AND td.id = g.target_id
		LEFT JOIN capabilities tc ON g.target_kind = 'capability' AND tc.id = g.target_id
		ORDER BY COALESCE(u.display_name, r.name) COLLATE NOCASE,
		         COALESCE(g.user_id, g.role_id),
		         CASE g.target_kind WHEN 'all' THEN 0 WHEN 'area' THEN 1 WHEN 'device' THEN 2 ELSE 3 END,
		         COALESCE(ta.name, td.name, tc.name, g.target_id) COLLATE NOCASE,
		         g.target_id, g.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []GrantView
	for rows.Next() {
		var name string
		g, err := scanGrant(rows, &name)
		if err != nil {
			return nil, err
		}
		out = append(out, GrantView{Grant: g, SubjectName: name})
	}
	return out, rows.Err()
}
