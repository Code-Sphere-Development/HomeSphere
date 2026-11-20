package identity

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"smarthome/internal/ids"
	"smarthome/internal/store"
)

// Role groups users for grants and policy.
type Role struct {
	ID, Name   string
	Require2FA bool
}

// CreateRole inserts a role. Names are unique.
func (s *Service) CreateRole(ctx context.Context, name string, require2FA bool) (Role, error) {
	if strings.TrimSpace(name) == "" {
		return Role{}, errors.New("identity: role name required")
	}
	id := ids.New()
	_, err := s.db.ExecContext(ctx, `INSERT INTO roles(id, name, require_2fa, created_at) VALUES (?,?,?,?)`,
		id, name, b2i(require2FA), store.FormatTime(time.Now()))
	if isUnique(err) {
		return Role{}, ErrDuplicate
	}
	if err != nil {
		return Role{}, err
	}
	s.publish("role:" + id)
	return Role{ID: id, Name: name, Require2FA: require2FA}, nil
}

// ListRoles returns all roles sorted by name.
func (s *Service) ListRoles(ctx context.Context) ([]Role, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, require_2fa FROM roles ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Role
	for rows.Next() {
		var r Role
		var req int
		if err := rows.Scan(&r.ID, &r.Name, &req); err != nil {
			return nil, err
		}
		r.Require2FA = req != 0
		out = append(out, r)
	}
	return out, rows.Err()
}

// UpdateRole changes a role's name and 2FA requirement.
func (s *Service) UpdateRole(ctx context.Context, r Role) error {
	if strings.TrimSpace(r.Name) == "" {
		return errors.New("identity: role name required")
	}
	res, err := s.db.ExecContext(ctx, `UPDATE roles SET name=?, require_2fa=? WHERE id=?`, r.Name, b2i(r.Require2FA), r.ID)
	if isUnique(err) {
		return ErrDuplicate
	}
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	s.publish("role:" + r.ID)
	return nil
}

// DeleteRole removes a role; memberships cascade.
func (s *Service) DeleteRole(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM roles WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	s.publish("role:" + id)
	return nil
}

// SetUserRoles replaces the user's role memberships atomically.
func (s *Service) SetUserRoles(ctx context.Context, userID string, roleIDs []string) error {
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		var one int
		if err := tx.QueryRowContext(ctx, `SELECT 1 FROM users WHERE id = ?`, userID).Scan(&one); errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM user_roles WHERE user_id = ?`, userID); err != nil {
			return err
		}
		for _, rid := range roleIDs {
			if err := tx.QueryRowContext(ctx, `SELECT 1 FROM roles WHERE id = ?`, rid).Scan(&one); errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			} else if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO user_roles(user_id, role_id) VALUES (?,?)`, userID, rid); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.publish("user:" + userID)
	return nil
}
