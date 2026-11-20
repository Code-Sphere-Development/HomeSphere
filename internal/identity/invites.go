package identity

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"

	"smarthome/internal/ids"
	"smarthome/internal/store"
)

// inviteTokenBytes is the entropy of an invitation token (base64url in the
// link); only its SHA-256 is stored.
const inviteTokenBytes = 32

// ErrInviteInvalid is returned for unknown, used, expired and deleted
// invitations.
var ErrInviteInvalid = errors.New("identity: invitation invalid")

// Invite is an invitation to create an account with the given roles.
// CreatedBy and UsedBy are empty if unknown (user deleted) or unused.
type Invite struct {
	ID                   string
	RoleIDs              []string
	ExpiresAt, CreatedAt time.Time
	CreatedBy            string
	UsedAt               *time.Time
	UsedBy               string
}

// CreateInvite creates an invitation valid for validFor and returns its
// token (shown once). All roles must exist (ErrNotFound); validFor must be
// positive (ErrInvalidInput).
func (s *Service) CreateInvite(ctx context.Context, createdBy string, roleIDs []string, validFor time.Duration) (string, Invite, error) {
	now := s.now()
	if validFor <= 0 {
		return "", Invite{}, ErrInvalidInput
	}
	expiresAt := now.Add(validFor)
	roles := dedupe(roleIDs)
	raw := make([]byte, inviteTokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", Invite{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	rolesJSON, err := json.Marshal(roles)
	if err != nil {
		return "", Invite{}, err
	}
	inv := Invite{ID: ids.New(), RoleIDs: roles, ExpiresAt: expiresAt.UTC(), CreatedAt: now, CreatedBy: createdBy}
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		for _, rid := range roles {
			var one int
			if err := tx.QueryRowContext(ctx, `SELECT 1 FROM roles WHERE id = ?`, rid).Scan(&one); errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			} else if err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO invites(id, token_hash, role_ids_json, expires_at, created_by, created_at)
			VALUES (?,?,?,?,?,?)`, inv.ID, hashToken(token), string(rolesJSON), store.FormatTime(inv.ExpiresAt),
			nullIfEmpty(createdBy), store.FormatTime(now))
		return err
	})
	if err != nil {
		return "", Invite{}, err
	}
	return token, inv, nil
}

func dedupe(in []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, v := range in {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

func nullIfEmpty(v string) any {
	if v == "" {
		return nil
	}
	return v
}

const inviteCols = `id, role_ids_json, expires_at, created_at, created_by, used_at, used_by`

func scanInvite(r rowScanner) (Invite, error) {
	var inv Invite
	var roles, expires, created string
	var by, usedAt, usedBy sql.NullString
	if err := r.Scan(&inv.ID, &roles, &expires, &created, &by, &usedAt, &usedBy); err != nil {
		return Invite{}, err
	}
	if err := json.Unmarshal([]byte(roles), &inv.RoleIDs); err != nil {
		return Invite{}, err
	}
	if inv.RoleIDs == nil {
		inv.RoleIDs = []string{}
	}
	var err error
	if inv.ExpiresAt, err = store.ParseTime(expires); err != nil {
		return Invite{}, err
	}
	if inv.CreatedAt, err = store.ParseTime(created); err != nil {
		return Invite{}, err
	}
	if inv.UsedAt, err = parseNullTime(usedAt); err != nil {
		return Invite{}, err
	}
	inv.CreatedBy, inv.UsedBy = by.String, usedBy.String
	return inv, nil
}

// ListInvites returns all invitations, newest first.
func (s *Service) ListInvites(ctx context.Context) ([]Invite, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+inviteCols+` FROM invites ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Invite{}
	for rows.Next() {
		inv, err := scanInvite(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, inv)
	}
	return out, rows.Err()
}

// DeleteInvite removes an invitation (used or not).
func (s *Service) DeleteInvite(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM invites WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// validInvite loads the open invitation of token; ErrInviteInvalid if it is
// unknown, used or expired.
func (s *Service) validInvite(ctx context.Context, q queryRower, token string) (Invite, error) {
	if token == "" {
		return Invite{}, ErrInviteInvalid
	}
	inv, err := scanInvite(q.QueryRowContext(ctx, `SELECT `+inviteCols+` FROM invites WHERE token_hash = ?`, hashToken(token)))
	if errors.Is(err, sql.ErrNoRows) {
		return Invite{}, ErrInviteInvalid
	}
	if err != nil {
		return Invite{}, err
	}
	if inv.UsedAt != nil || !s.now().Before(inv.ExpiresAt) {
		return Invite{}, ErrInviteInvalid
	}
	return inv, nil
}

// LookupInvite checks an invitation token. require2FA reports whether one
// of its (still existing) roles requires two-factor authentication.
func (s *Service) LookupInvite(ctx context.Context, token string) (inv Invite, require2FA bool, err error) {
	inv, err = s.validInvite(ctx, s.db, token)
	if err != nil {
		return Invite{}, false, err
	}
	for _, rid := range inv.RoleIDs {
		var req int
		err := s.db.QueryRowContext(ctx, `SELECT require_2fa FROM roles WHERE id = ?`, rid).Scan(&req)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return Invite{}, false, err
		}
		if req != 0 {
			return inv, true, nil
		}
	}
	return inv, false, nil
}

// AcceptInvite creates a person (never an admin) with the invitation's
// roles and marks the invitation used, in one transaction: an invitation
// is used at most once, and a failure (ErrDuplicate username) leaves it
// open. Roles deleted since the invitation was made are skipped.
func (s *Service) AcceptInvite(ctx context.Context, token string, nu NewUser) (User, Invite, error) {
	nu.Kind, nu.IsAdmin = KindPerson, false
	nu, hash, err := prepareUser(nu)
	if err != nil {
		return User{}, Invite{}, err
	}
	var id string
	var inv Invite
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		var err error
		if inv, err = s.validInvite(ctx, tx, token); err != nil {
			return err
		}
		if id, err = s.insertUser(ctx, tx, nu, hash); err != nil {
			return err
		}
		for _, rid := range inv.RoleIDs {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO user_roles(user_id, role_id)
				SELECT ?, id FROM roles WHERE id = ?`, id, rid); err != nil {
				return err
			}
		}
		res, err := tx.ExecContext(ctx, `UPDATE invites SET used_at = ?, used_by = ? WHERE id = ? AND used_at IS NULL`,
			store.FormatTime(s.now()), id, inv.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrInviteInvalid
		}
		return nil
	})
	if err != nil {
		return User{}, Invite{}, err
	}
	s.publish("user:" + id)
	u, err := s.GetUser(ctx, id)
	return u, inv, err
}
