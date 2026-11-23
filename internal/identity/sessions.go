package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"time"

	"smarthome/internal/settings"
	"smarthome/internal/store"
)

// Settings keys of the identity package.
const (
	// SettingSessionLifetime is how long a session lasts without use (a
	// duration; every use extends it).
	SettingSessionLifetime = "session_lifetime"
	// SettingPasswordMinLength is the minimum password length in characters.
	SettingPasswordMinLength = "password_min_length"
	// SettingRequireAdmin2FA forces administrators to set up two-factor
	// authentication before using the app. It does not affect roles with
	// require_2fa, nor the second factor of users who already enrolled.
	SettingRequireAdmin2FA = "security.require_admin_2fa"
)

// Defaults of the identity settings.
const (
	DefaultSessionLifetime   = 30 * 24 * time.Hour
	DefaultPasswordMinLength = 10
)

// RegisterSettings declares the settings of the identity package.
func RegisterSettings(s *settings.Service) {
	s.Register(SettingSessionLifetime, DefaultSessionLifetime, settings.MinDuration(time.Hour))
	s.Register(SettingPasswordMinLength, DefaultPasswordMinLength, settings.MinInt(8))
	// Off by default: the owner enables the enforcement for admins once the
	// platform is reachable from outside; until then it only gets in the way
	// of signing in.
	s.Register(SettingRequireAdmin2FA, false)
	s.Register(SettingLockoutThreshold, DefaultLockoutThreshold, settings.Positive)
	s.Register(SettingLockoutWindow, DefaultLockoutWindow, settings.MinDuration(time.Minute))
	s.Register(SettingLockoutDuration, DefaultLockoutDuration, settings.MinDuration(time.Minute))
}

// ErrSessionInvalid is returned for unknown, expired and revoked sessions
// and sessions of disabled users.
var ErrSessionInvalid = errors.New("identity: session invalid")

// sessionTouchInterval is how stale last_seen_at may get before a use of
// the session writes it (and extends the expiry) again: at most one write
// per session and interval instead of one per request.
const sessionTouchInterval = time.Minute

// sessionTokenBytes is the entropy of a session token.
const sessionTokenBytes = 32

// Session is a login session. Only the SHA-256 of its token is stored
// (IDHash); the token itself lives in the sh_session cookie.
type Session struct {
	IDHash, UserID, ClientID         string
	CreatedAt, LastSeenAt, ExpiresAt time.Time
	MFAPassed                        bool
}

// HashSessionToken returns the stored form of a session token (hex SHA-256).
func HashSessionToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// CreateSession starts a session of the user on one of the user's clients
// and returns its token. A revoked or foreign client is ErrNotFound.
// Expired sessions of all users are removed on the way.
func (s *Service) CreateSession(ctx context.Context, userID, clientID string, lifetime time.Duration, mfaPassed bool) (string, Session, error) {
	raw := make([]byte, sessionTokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", Session{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	now := s.now()
	sess := Session{IDHash: HashSessionToken(token), UserID: userID, ClientID: clientID,
		CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(lifetime), MFAPassed: mfaPassed}
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		c, err := s.ownClient(ctx, tx, userID, clientID)
		if err != nil {
			return err
		}
		if c.Revoked {
			return ErrNotFound
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, store.FormatTime(now)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO sessions(id_hash, user_id, client_id, created_at, last_seen_at, expires_at, mfa_passed)
			VALUES (?,?,?,?,?,?,?)`, sess.IDHash, userID, clientID, store.FormatTime(now), store.FormatTime(now),
			store.FormatTime(sess.ExpiresAt), b2i(mfaPassed)); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE clients SET last_seen_at = ? WHERE id = ?`, store.FormatTime(now), clientID)
		return err
	})
	if err != nil {
		return "", Session{}, err
	}
	return token, sess, nil
}

// ValidateSession resolves a session token to its session and user. It
// fails with ErrSessionInvalid for unknown or expired tokens, revoked
// clients and disabled users. Each use extends the expiry to now+lifetime,
// but the session and its client are written at most once per minute;
// touched reports whether this call did (the cookie should be renewed).
func (s *Service) ValidateSession(ctx context.Context, token string, lifetime time.Duration) (sess Session, u User, touched bool, err error) {
	if token == "" {
		return Session{}, User{}, false, ErrSessionInvalid
	}
	hash := HashSessionToken(token)
	var created, seen, expires string
	var mfa, revoked int
	err = s.db.QueryRowContext(ctx, `SELECT s.user_id, s.client_id, s.created_at, s.last_seen_at, s.expires_at,
		s.mfa_passed, c.revoked FROM sessions s JOIN clients c ON c.id = s.client_id WHERE s.id_hash = ?`, hash).
		Scan(&sess.UserID, &sess.ClientID, &created, &seen, &expires, &mfa, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, User{}, false, ErrSessionInvalid
	}
	if err != nil {
		return Session{}, User{}, false, err
	}
	sess.IDHash, sess.MFAPassed = hash, mfa != 0
	if sess.CreatedAt, err = store.ParseTime(created); err != nil {
		return Session{}, User{}, false, err
	}
	if sess.LastSeenAt, err = store.ParseTime(seen); err != nil {
		return Session{}, User{}, false, err
	}
	if sess.ExpiresAt, err = store.ParseTime(expires); err != nil {
		return Session{}, User{}, false, err
	}
	now := s.now()
	if !now.Before(sess.ExpiresAt) || revoked != 0 {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE id_hash = ?`, hash); err != nil {
			return Session{}, User{}, false, err
		}
		return Session{}, User{}, false, ErrSessionInvalid
	}
	u, err = s.GetUser(ctx, sess.UserID)
	if errors.Is(err, ErrNotFound) {
		return Session{}, User{}, false, ErrSessionInvalid
	}
	if err != nil {
		return Session{}, User{}, false, err
	}
	if u.Disabled || u.Kind != KindPerson {
		return Session{}, User{}, false, ErrSessionInvalid
	}
	if now.Sub(sess.LastSeenAt) >= sessionTouchInterval {
		sess.LastSeenAt, sess.ExpiresAt = now, now.Add(lifetime)
		err = s.db.Tx(ctx, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, `UPDATE sessions SET last_seen_at = ?, expires_at = ? WHERE id_hash = ?`,
				store.FormatTime(now), store.FormatTime(sess.ExpiresAt), hash); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, `UPDATE clients SET last_seen_at = ? WHERE id = ?`, store.FormatTime(now), sess.ClientID)
			return err
		})
		if err != nil {
			return Session{}, User{}, false, err
		}
		touched = true
	}
	return sess, u, touched, nil
}

// DeleteSession ends the session of token (logout). Unknown tokens are no
// error.
func (s *Service) DeleteSession(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE id_hash = ?`, HashSessionToken(token))
	return err
}

// DeleteOtherSessions ends all sessions of the user except the one of
// keepToken (after a password change). An empty keepToken ends all.
func (s *Service) DeleteOtherSessions(ctx context.Context, userID, keepToken string) error {
	keep := ""
	if keepToken != "" {
		keep = HashSessionToken(keepToken)
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ? AND id_hash <> ?`, userID, keep)
	return err
}
