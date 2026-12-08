package identity

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"slices"
	"strings"
	"sync"
	"time"

	"smarthome/internal/events"
	"smarthome/internal/ids"
	"smarthome/internal/secrets"
	"smarthome/internal/settings"
	"smarthome/internal/store"
)

// Errors returned by Service.
var (
	ErrNotFound           = errors.New("identity: not found")
	ErrDuplicate          = errors.New("identity: duplicate")
	ErrInvalidCredentials = errors.New("identity: invalid credentials")
	ErrLastAdmin          = errors.New("identity: cannot remove the last active admin")
	ErrInvalidInput       = errors.New("identity: invalid input")
	ErrDuplicateEmail     = errors.New("identity: e-mail address already in use")
)

// User kinds.
const (
	KindPerson  = "person"
	KindService = "service"
)

// User is an account. Hashes are never exposed.
type User struct {
	ID, Username, DisplayName, Kind, Locale string
	Email                                   string   // "" = none; unique ignoring case (primary)
	Emails                                  []string // additional addresses, sorted; unique across all users
	Theme                                   string   // "" = not set (inherits ThemeAuto)
	IsAdmin, Disabled                       bool
	RoleIDs                                 []string
	CreatedAt                               time.Time
}

// NewUser is the input for CreateUser. Password is optional (required for
// nothing here; service accounts never get one).
type NewUser struct {
	Username, DisplayName, Kind, Locale, Password string
	Email                                         string // optional
	IsAdmin                                       bool
}

// Service manages users and roles.
type Service struct {
	db       *store.DB
	bus      *events.Bus
	now      func() time.Time // clock of sessions, clients, lockout, TOTP, tokens, invitations
	settings *settings.Service
	box      *secrets.Box

	// afterVerify, if set, runs right after a slow credential check
	// (tests: a lock triggered meanwhile).
	afterVerify func()
}

// NewService creates the identity service. bus may be nil.
func NewService(db *store.DB, bus *events.Bus) *Service {
	return &Service{db: db, bus: bus, now: time.Now}
}

// UseSettings makes the service read the lockout settings from s (see
// RegisterSettings); without it the defaults apply. Call it before use.
func (s *Service) UseSettings(st *settings.Service) { s.settings = st }

// UseSecretBox sets the box that seals TOTP secrets; two-factor enrollment
// and verification fail without it. Call it before use.
func (s *Service) UseSecretBox(b *secrets.Box) { s.box = b }

// SetClock replaces the service's clock (tests). Call it before use.
func (s *Service) SetClock(now func() time.Time) { s.now = now }

func (s *Service) publish(what string) {
	if s.bus != nil {
		s.bus.Publish(events.Event{Kind: events.KindPolicyChanged, Payload: what})
	}
}

func isUnique(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

// uniqueErr maps a unique violation: of the e-mail index to
// ErrDuplicateEmail, any other to ErrDuplicate; other errors stay.
func uniqueErr(err error) error {
	switch {
	case !isUnique(err):
		return err
	case strings.Contains(err.Error(), "idx_users_email"):
		return ErrDuplicateEmail
	}
	return ErrDuplicate
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

const userCols = `id, username, display_name, kind, locale, COALESCE(theme, ''), is_admin, disabled, created_at, COALESCE(email, '')`

type rowScanner interface{ Scan(...any) error }

func scanUser(r rowScanner) (User, error) {
	var u User
	var admin, disabled int
	var created string
	if err := r.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Kind, &u.Locale, &u.Theme, &admin, &disabled, &created, &u.Email); err != nil {
		return User{}, err
	}
	u.IsAdmin, u.Disabled = admin != 0, disabled != 0
	u.CreatedAt, _ = store.ParseTime(created)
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
	nu, hash, err := prepareUser(nu)
	if err != nil {
		return User{}, err
	}
	id, err := s.insertUser(ctx, s.db, nu, hash)
	if err != nil {
		return User{}, err
	}
	s.publish("user:" + id)
	return s.GetUser(ctx, id)
}

// maxEmailLen is the longest e-mail address (RFC 5321).
const maxEmailLen = 254

// NormalizeEmail trims an e-mail address and checks its format: empty (no
// address) or a plain address "local@domain" without display name;
// ErrInvalidInput otherwise.
func NormalizeEmail(email string) (string, error) {
	email = strings.TrimSpace(email)
	if email == "" {
		return "", nil
	}
	if len(email) > maxEmailLen {
		return "", ErrInvalidInput
	}
	a, err := mail.ParseAddress(email)
	if err != nil || a.Address != email || a.Name != "" || !strings.Contains(email[strings.LastIndex(email, "@"):], ".") {
		return "", ErrInvalidInput
	}
	// ASCII only and stored lower-case: the unique index (lower(email)), the
	// assignment matcher and every comparison then agree on equality (no
	// Unicode case-folding differences).
	for i := 0; i < len(email); i++ {
		if email[i] >= 0x80 {
			return "", ErrInvalidInput
		}
	}
	return strings.ToLower(email), nil
}

func nullEmail(email string) any {
	if email == "" {
		return nil
	}
	return email
}

// ValidateUserFields checks the fields every account needs: a username, a
// known kind and a supported locale (also used by the configuration
// import).
func ValidateUserFields(username, kind, locale string) error {
	if strings.TrimSpace(username) == "" {
		return errors.New("identity: username required")
	}
	if kind != KindPerson && kind != KindService {
		return fmt.Errorf("identity: invalid kind %q", kind)
	}
	if !ValidLocale(locale) {
		return fmt.Errorf("identity: unsupported locale %q", locale)
	}
	return nil
}

// prepareUser validates nu, fills in defaults and hashes the password.
func prepareUser(nu NewUser) (NewUser, string, error) {
	if nu.Kind == "" {
		nu.Kind = KindPerson
	}
	if nu.Locale == "" {
		nu.Locale = "de"
	}
	if err := ValidateUserFields(nu.Username, nu.Kind, nu.Locale); err != nil {
		return nu, "", err
	}
	if nu.DisplayName == "" {
		nu.DisplayName = nu.Username
	}
	var err error
	if nu.Email, err = NormalizeEmail(nu.Email); err != nil {
		return nu, "", err
	}
	hash := ""
	if nu.Password != "" && nu.Kind == KindPerson {
		if hash, err = HashPassword(nu.Password); err != nil {
			return nu, "", err
		}
	}
	return nu, hash, nil
}

type execer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

// insertUser inserts a prepared user and returns its ID.
func (s *Service) insertUser(ctx context.Context, ex execer, nu NewUser, hash string) (string, error) {
	id := ids.New()
	if nu.Email != "" {
		if taken, err := emailTaken(ctx, s.db, "", nu.Email); err != nil {
			return "", err
		} else if taken {
			return "", ErrDuplicateEmail
		}
	}
	_, err := ex.ExecContext(ctx, `INSERT INTO users(id, username, display_name, kind, password_hash, locale, is_admin, created_at, email)
		VALUES (?,?,?,?,?,?,?,?,?)`, id, nu.Username, nu.DisplayName, nu.Kind, hash, nu.Locale, b2i(nu.IsAdmin),
		store.FormatTime(s.now()), nullEmail(nu.Email))
	if isUnique(err) {
		return "", uniqueErr(err)
	}
	return id, err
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
	if u.Emails, err = loadEmails(ctx, s.db, id); err != nil {
		return User{}, err
	}
	return u, nil
}

// GetUserByUsername returns the user with that username (case-insensitive).
func (s *Service) GetUserByUsername(ctx context.Context, username string) (User, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT id FROM users WHERE username = ?`, username).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, err
	}
	return s.GetUser(ctx, id)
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
		if out[i].Emails, err = loadEmails(ctx, s.db, out[i].ID); err != nil {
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
	email, err := NormalizeEmail(u.Email)
	if err != nil {
		return err
	}
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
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
		if email != strings.ToLower(cur.Email) {
			if err := claimPrimaryEmail(ctx, tx, u.ID, email); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE users SET username=?, display_name=?, locale=?, is_admin=?, disabled=?, email=? WHERE id=?`,
			u.Username, u.DisplayName, u.Locale, b2i(u.IsAdmin), b2i(u.Disabled), nullEmail(email), u.ID)
		return err
	})
	if isUnique(err) {
		return uniqueErr(err)
	}
	if err != nil {
		return err
	}
	s.publish("user:" + u.ID)
	return nil
}

// Locales a user can choose.
var locales = map[string]bool{"de": true, "en": true}

// ValidLocale reports whether l is a supported locale.
func ValidLocale(l string) bool { return locales[l] }

// UpdateProfile changes what a user may change about themselves: display
// name, locale and e-mail address. An empty display name or locale keeps the
// stored one; a non-empty locale must be valid (ErrInvalidInput). email nil
// keeps the address, a pointer to "" removes it, else it must be a valid
// address no other user has (ErrInvalidInput, ErrDuplicateEmail). It writes no other column, so it cannot
// undo an administrator's concurrent change of admin or disabled flags,
// and it publishes nothing (no access depends on it).
func (s *Service) UpdateProfile(ctx context.Context, userID, displayName, locale string, email *string) error {
	displayName = strings.TrimSpace(displayName)
	if locale != "" && !ValidLocale(locale) {
		return ErrInvalidInput
	}
	setEmail, newEmail := 0, ""
	if email != nil {
		var err error
		if newEmail, err = NormalizeEmail(*email); err != nil {
			return err
		}
		setEmail = 1
	}
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		if setEmail == 1 {
			var cur string
			if err := tx.QueryRowContext(ctx, `SELECT COALESCE(lower(email), '') FROM users WHERE id = ?`, userID).Scan(&cur); err == nil && cur != newEmail {
				if err := claimPrimaryEmail(ctx, tx, userID, newEmail); err != nil {
					return err
				}
			}
		}
		res, err := tx.ExecContext(ctx, `UPDATE users SET display_name = COALESCE(NULLIF(?, ''), display_name),
		locale = COALESCE(NULLIF(?, ''), locale), email = CASE WHEN ? = 1 THEN ? ELSE email END WHERE id = ?`,
			displayName, locale, setEmail, nullEmail(newEmail), userID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
	if isUnique(err) {
		return uniqueErr(err)
	}
	return err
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
		if err := releaseTasks(ctx, tx, cur); err != nil {
			return err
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

// SetPassword sets a person's password and withdraws the trust of all the
// user's clients (each re-earns it with its next full login). Service
// accounts cannot have a password.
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
	if err := s.setHash(ctx, "password_hash", userID, pw); err != nil {
		return err
	}
	return s.ResetClientTrust(ctx, userID)
}

// SetPIN sets the user's PIN (stored as an Argon2id hash).
func (s *Service) SetPIN(ctx context.Context, userID, pin string) error {
	if pin == "" {
		return errors.New("identity: empty PIN")
	}
	return s.setHash(ctx, "pin_hash", userID, pin)
}

// CheckPIN verifies a PIN. It returns (false, nil) when no PIN is set and
// ErrAccountLocked while the account is locked. It does not count wrong
// PINs itself; the command path reports them through RecordFailure.
func (s *Service) CheckPIN(ctx context.Context, userID, pin string) (bool, error) {
	var hash string
	err := s.db.QueryRowContext(ctx, `SELECT pin_hash FROM users WHERE id = ?`, userID).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	if err != nil {
		return false, err
	}
	if err := s.lockBlocks(ctx, userID, ClientProof{}); err != nil {
		return false, err
	}
	if hash == "" {
		return false, nil
	}
	ok, err := VerifyPassword(hash, pin)
	s.verified()
	if err != nil || !ok {
		return ok, err
	}
	// A lock triggered by a parallel attempt during the check wins.
	if err := s.lockBlocks(ctx, userID, ClientProof{}); err != nil {
		return false, err
	}
	return true, nil
}

// fallbackDummyHash is a precomputed Argon2id hash of the dummy password
// with the production parameters, used if hashing fails at runtime.
const fallbackDummyHash = "$argon2id$v=19$m=65536,t=3,p=2$YwfZV6ZU2Re42BqhvpvR+g$OwnxxuBxNUOUnfvWs3SnlUucVfyy97C/hPNaOSJ5Z5o"

// lazyHash computes the timing dummy once, on first use: hashing takes
// 64 MiB and noticeable time, which processes that never authenticate
// (launcher, CLI) should not pay at package init.
type lazyHash struct {
	once  sync.Once
	hash  func(string) (string, error)
	value string
}

func (l *lazyHash) get() string {
	l.once.Do(func() { l.value = newDummyHash(l.hash) })
	return l.value
}

// newDummyHash hashes the dummy password, falling back to
// fallbackDummyHash (same parameters, so the same timing) on error.
func newDummyHash(hash func(string) (string, error)) string {
	h, err := hash("dummy-password-for-timing")
	if err != nil {
		slog.Warn("identity: timing dummy hash failed, using the precomputed one", "err", err)
		return fallbackDummyHash
	}
	return h
}

var dummy = lazyHash{hash: HashPassword}

// dummyHash equalises timing for unknown users.
func dummyHash() string { return dummy.get() }

// WarmTimingDummy computes the timing dummy now. The server calls it in
// the background at startup, so the first sign-in of an unknown user does
// not pay (and reveal by its timing) the one-time cost; processes that
// never authenticate leave it uncomputed.
func WarmTimingDummy() { dummyHash() }

// Authenticate verifies username and password. Unknown, disabled and
// service accounts, and wrong passwords, all yield ErrInvalidCredentials.
// A locked account yields ErrAccountLocked without checking the password.
// A wrong password counts toward the lockout (RecordFailure); if it locks
// the account, the error also carries a *LockoutTriggered. Authenticate
// does not reset the counter: the caller does that once the login is
// complete (after the second factor, if any).
//
// c is the client the attempt comes from (zero if none): a trusted client
// of the user is not blocked by the lock (see
// ErrAccountLocked). A lock triggered by a parallel attempt while the
// password was being checked wins over a correct password (the lock is
// checked again).
func (s *Service) Authenticate(ctx context.Context, username, pw string, c ClientProof) (User, error) {
	var id, hash string
	err := s.db.QueryRowContext(ctx, `SELECT id, password_hash FROM users WHERE username = ?`, username).Scan(&id, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		_, _ = VerifyPassword(dummyHash(), pw)
		return User{}, ErrInvalidCredentials
	}
	if err != nil {
		return User{}, err
	}
	if hash == "" {
		_, _ = VerifyPassword(dummyHash(), pw)
		return User{}, ErrInvalidCredentials
	}
	if err := s.lockBlocks(ctx, id, c); err != nil {
		return User{}, err
	}
	ok, err := VerifyPassword(hash, pw)
	s.verified()
	if err != nil || !ok {
		return User{}, s.failed(ctx, id, FailurePassword, c, ErrInvalidCredentials)
	}
	if err := s.lockBlocks(ctx, id, c); err != nil {
		return User{}, err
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

// CheckPassword verifies the password of a person (for re-authentication
// before changing credentials). It returns (false, nil) for a wrong
// password and for accounts without one.
func (s *Service) CheckPassword(ctx context.Context, userID, pw string) (bool, error) {
	var hash string
	err := s.db.QueryRowContext(ctx, `SELECT password_hash FROM users WHERE id = ?`, userID).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	if err != nil {
		return false, err
	}
	if hash == "" {
		_, _ = VerifyPassword(dummyHash(), pw)
		return false, nil
	}
	return VerifyPassword(hash, pw)
}

// releaseTasks detaches the tasks from a user about to be deleted, so
// nothing vanishes silently: tasks assigned to the user become unassigned
// and flagged "assignment needed" with the user's display name (assign_name),
// so they show up and can be given to someone else; the user leaves the
// rotation of every task, noted as "[Früherer Wechselplan: ...]" in the notes.
func releaseTasks(ctx context.Context, tx *sql.Tx, u User) error {
	name := strings.TrimSpace(u.DisplayName)
	if name == "" {
		name = u.Username
	}
	if _, err := tx.ExecContext(ctx, `UPDATE tasks SET assignee_id = NULL, needs_assignment = 1, assign_name = ?,
		assign_email = '', assign_source = '' WHERE assignee_id = ?`, name, u.ID); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, rotation, notes FROM tasks WHERE rotation <> ''`)
	if err != nil {
		return err
	}
	type change struct{ id, rotation, notes string }
	var changes []change
	for rows.Next() {
		var id, rot, notes string
		if err := rows.Scan(&id, &rot, &notes); err != nil {
			rows.Close()
			return err
		}
		var members []string
		if json.Unmarshal([]byte(rot), &members) != nil || !slices.Contains(members, u.ID) {
			continue
		}
		members = slices.DeleteFunc(members, func(m string) bool { return m == u.ID })
		newRot := ""
		if len(members) > 0 {
			b, _ := json.Marshal(members)
			newRot = string(b)
		}
		note := "[Früherer Wechselplan: " + name + "]"
		if notes != "" {
			note = "\n" + note
		}
		changes = append(changes, change{id, newRot, notes + note})
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, c := range changes {
		if _, err := tx.ExecContext(ctx, `UPDATE tasks SET rotation = ?, notes = ? WHERE id = ?`, c.rotation, c.notes, c.id); err != nil {
			return err
		}
	}
	return nil
}
