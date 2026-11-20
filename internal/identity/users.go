package identity

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"smarthome/internal/events"
	"smarthome/internal/ids"
	"smarthome/internal/store"
)

// Errors returned by Service.
var (
	ErrNotFound           = errors.New("identity: not found")
	ErrDuplicate          = errors.New("identity: duplicate")
	ErrInvalidCredentials = errors.New("identity: invalid credentials")
	ErrLastAdmin          = errors.New("identity: cannot remove the last active admin")
)

// User kinds.
const (
	KindPerson  = "person"
	KindService = "service"
)

// User is an account. Hashes are never exposed.
type User struct {
	ID, Username, DisplayName, Kind, Locale string
	IsAdmin, Disabled                       bool
	RoleIDs                                 []string
	CreatedAt                               time.Time
}

// NewUser is the input for CreateUser. Password is optional (required for
// nothing here; service accounts never get one).
type NewUser struct {
	Username, DisplayName, Kind, Locale, Password string
	IsAdmin                                       bool
}

// Service manages users and roles.
type Service struct {
	db  *store.DB
	bus *events.Bus
}

// NewService creates the identity service. bus may be nil.
func NewService(db *store.DB, bus *events.Bus) *Service {
	return &Service{db: db, bus: bus}
}

func (s *Service) publish(what string) {
	if s.bus != nil {
		s.bus.Publish(events.Event{Kind: events.KindPolicyChanged, Payload: what})
	}
}

func isUnique(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

const userCols = `id, username, display_name, kind, locale, is_admin, disabled, created_at`

type rowScanner interface{ Scan(...any) error }

func scanUser(r rowScanner) (User, error) {
	var u User
	var admin, disabled int
	var created string
	if err := r.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Kind, &u.Locale, &admin, &disabled, &created); err != nil {
		return User{}, err
	}
	u.IsAdmin, u.Disabled = admin != 0, disabled != 0
	u.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	return u, nil
}

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func loadRoleIDs(ctx context.Context, q queryer, userID string) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT role_id FROM user_roles WHERE user_id = ? ORDER BY role_id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// CreateUser inserts a user. Usernames are unique case-insensitively.
func (s *Service) CreateUser(ctx context.Context, nu NewUser) (User, error) {
	if strings.TrimSpace(nu.Username) == "" {
		return User{}, errors.New("identity: username required")
	}
	if nu.Kind == "" {
		nu.Kind = KindPerson
	}
	if nu.Kind != KindPerson && nu.Kind != KindService {
		return User{}, fmt.Errorf("identity: invalid kind %q", nu.Kind)
	}
	if nu.Locale == "" {
		nu.Locale = "de"
	}
	if nu.DisplayName == "" {
		nu.DisplayName = nu.Username
	}
	hash := ""
	if nu.Password != "" && nu.Kind == KindPerson {
		var err error
		if hash, err = HashPassword(nu.Password); err != nil {
			return User{}, err
		}
	}
	id := ids.New()
	_, err := s.db.ExecContext(ctx, `INSERT INTO users(id, username, display_name, kind, password_hash, locale, is_admin, created_at)
		VALUES (?,?,?,?,?,?,?,?)`, id, nu.Username, nu.DisplayName, nu.Kind, hash, nu.Locale, b2i(nu.IsAdmin),
		time.Now().UTC().Format(time.RFC3339Nano))
	if isUnique(err) {
		return User{}, ErrDuplicate
	}
	if err != nil {
		return User{}, err
	}
	s.publish("user:" + id)
	return s.GetUser(ctx, id)
}

// GetUser returns a user with role IDs.
func (s *Service) GetUser(ctx context.Context, id string) (User, error) {
	u, err := scanUser(s.db.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, err
	}
	if u.RoleIDs, err = loadRoleIDs(ctx, s.db, id); err != nil {
		return User{}, err
	}
	return u, nil
}

// ListUsers returns all users sorted by display name, then username.
func (s *Service) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+userCols+` FROM users ORDER BY display_name COLLATE NOCASE, username`)
	if err != nil {
		return nil, err
	}
	var out []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	for i := range out {
		if out[i].RoleIDs, err = loadRoleIDs(ctx, s.db, out[i].ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// otherActiveAdmins counts active person admins excluding userID.
func otherActiveAdmins(ctx context.Context, tx *sql.Tx, userID string) (int, error) {
	var n int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE is_admin=1 AND disabled=0 AND kind='person' AND id <> ?`, userID).Scan(&n)
	return n, err
}

func isActiveAdmin(u User) bool { return u.IsAdmin && !u.Disabled && u.Kind == KindPerson }

// UpdateUser updates username, display name, locale, admin and disabled
// flags. Kind and roles are not changed here. Demoting or disabling the
// last active admin fails with ErrLastAdmin.
func (s *Service) UpdateUser(ctx context.Context, u User) error {
	if strings.TrimSpace(u.Username) == "" {
		return errors.New("identity: username required")
	}
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		cur, err := scanUser(tx.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id = ?`, u.ID))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if isActiveAdmin(cur) && !(u.IsAdmin && !u.Disabled) {
			if n, err := otherActiveAdmins(ctx, tx, u.ID); err != nil {
				return err
			} else if n == 0 {
				return ErrLastAdmin
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE users SET username=?, display_name=?, locale=?, is_admin=?, disabled=? WHERE id=?`,
			u.Username, u.DisplayName, u.Locale, b2i(u.IsAdmin), b2i(u.Disabled), u.ID)
		return err
	})
	if isUnique(err) {
		return ErrDuplicate
	}
	if err != nil {
		return err
	}
	s.publish("user:" + u.ID)
	return nil
}

// DeleteUser removes a user (role memberships cascade). Deleting the last
// active admin fails with ErrLastAdmin.
func (s *Service) DeleteUser(ctx context.Context, id string) error {
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		cur, err := scanUser(tx.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id = ?`, id))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if isActiveAdmin(cur) {
			if n, err := otherActiveAdmins(ctx, tx, id); err != nil {
				return err
			} else if n == 0 {
				return ErrLastAdmin
			}
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, id)
		return err
	})
	if err != nil {
		return err
	}
	s.publish("user:" + id)
	return nil
}

func (s *Service) setHash(ctx context.Context, col, id, secret string) error {
	hash, err := HashPassword(secret)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE users SET `+col+` = ? WHERE id = ?`, hash, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetPassword sets a person's password. Service accounts cannot have one.
func (s *Service) SetPassword(ctx context.Context, userID, pw string) error {
	if pw == "" {
		return errors.New("identity: empty password")
	}
	u, err := s.GetUser(ctx, userID)
	if err != nil {
		return err
	}
	if u.Kind != KindPerson {
		return errors.New("identity: service accounts cannot have a password")
	}
	return s.setHash(ctx, "password_hash", userID, pw)
}

// SetPIN sets the user's PIN (stored as an Argon2id hash).
func (s *Service) SetPIN(ctx context.Context, userID, pin string) error {
	if pin == "" {
		return errors.New("identity: empty PIN")
	}
	return s.setHash(ctx, "pin_hash", userID, pin)
}

// CheckPIN verifies a PIN. It returns (false, nil) when no PIN is set.
func (s *Service) CheckPIN(ctx context.Context, userID, pin string) (bool, error) {
	var hash string
	err := s.db.QueryRowContext(ctx, `SELECT pin_hash FROM users WHERE id = ?`, userID).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	if err != nil {
		return false, err
	}
	if hash == "" {
		return false, nil
	}
	return VerifyPassword(hash, pin)
}

// dummyHash equalises timing for unknown users.
var dummyHash, _ = HashPassword("dummy-password-for-timing")

// Authenticate verifies username and password. Unknown, disabled and
// service accounts, and wrong passwords, all yield ErrInvalidCredentials.
func (s *Service) Authenticate(ctx context.Context, username, pw string) (User, error) {
	var id, hash string
	err := s.db.QueryRowContext(ctx, `SELECT id, password_hash FROM users WHERE username = ?`, username).Scan(&id, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		_, _ = VerifyPassword(dummyHash, pw)
		return User{}, ErrInvalidCredentials
	}
	if err != nil {
		return User{}, err
	}
	if hash == "" {
		_, _ = VerifyPassword(dummyHash, pw)
		return User{}, ErrInvalidCredentials
	}
	ok, err := VerifyPassword(hash, pw)
	if err != nil || !ok {
		return User{}, ErrInvalidCredentials
	}
	u, err := s.GetUser(ctx, id)
	if err != nil {
		return User{}, err
	}
	if u.Disabled || u.Kind != KindPerson {
		return User{}, ErrInvalidCredentials
	}
	return u, nil
}
