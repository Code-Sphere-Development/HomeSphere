package identity

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"smarthome/internal/store"
)

// Lockout settings: lockout_threshold failed attempts (password, TOTP or
// PIN) of one account within lockout_window lock it for lockout_duration.
const (
	SettingLockoutThreshold = "lockout_threshold"
	SettingLockoutWindow    = "lockout_window"
	SettingLockoutDuration  = "lockout_duration"

	DefaultLockoutThreshold = 5
	DefaultLockoutWindow    = 15 * time.Minute
	DefaultLockoutDuration  = 15 * time.Minute
)

// Kinds of failed attempts.
const (
	FailurePassword = "password"
	FailureTOTP     = "totp"
	FailurePIN      = "pin"
)

// ErrAccountLocked is returned while an account is locked: no password,
// TOTP or PIN is checked then. Existing sessions stay valid.
//
// Trusted clients: an attempt from a client (Endgerät, the sh_client
// cookie) of the same user that is not revoked, has completed a full login
// before (MarkClientTrusted) and presents that login's trust secret (the
// sh_trust cookie) is not blocked by the lock, so whoever
// locks an account by guessing does not lock its owner out. Its failures
// still count: before the lock toward the lock, during the lock toward the
// client's own trust, which it loses after lockout_threshold failures in
// lockout_window. A stolen trusted client therefore gets a bounded number
// of guesses too; the per-IP rate limit applies to it as to everyone.
//
// Ways out of a lock (also for the last administrator): sign in from a
// trusted client (above); wait for lockout_duration; another administrator
// calls
// POST /api/v1/admin/users/{id}/unlock; or, with access to the server,
// "smarthome unlock <username> --data-dir DIR" (app.Unlock), which opens
// the database directly. All of them end in ResetFailures.
var ErrAccountLocked = errors.New("identity: account locked")

// LockoutTriggered reports that a failed attempt locked the account. It is
// returned by RecordFailure and joined to the error of the failed attempt
// (find it with errors.As), so the caller can record the event.
type LockoutTriggered struct {
	UserID string
	Kind   string // the kind of the attempt that triggered it
	Until  time.Time
}

func (l *LockoutTriggered) Error() string {
	return fmt.Sprintf("identity: account %s locked until %s", l.UserID, l.Until.Format(time.RFC3339))
}

type lockoutPolicy struct {
	threshold        int
	window, duration time.Duration
}

// lockoutPolicy reads the lockout settings; unreadable or invalid values
// fall back to the defaults.
func (s *Service) lockoutPolicy(ctx context.Context) lockoutPolicy {
	p := lockoutPolicy{DefaultLockoutThreshold, DefaultLockoutWindow, DefaultLockoutDuration}
	if s.settings == nil {
		return p
	}
	if n, err := s.settings.GetInt(ctx, SettingLockoutThreshold); err == nil && n > 0 {
		p.threshold = n
	} else if err != nil {
		slog.Warn("identity: lockout threshold unreadable, using default", "err", err)
	}
	if d, err := s.settings.GetDuration(ctx, SettingLockoutWindow); err == nil && d > 0 {
		p.window = d
	} else if err != nil {
		slog.Warn("identity: lockout window unreadable, using default", "err", err)
	}
	if d, err := s.settings.GetDuration(ctx, SettingLockoutDuration); err == nil && d > 0 {
		p.duration = d
	} else if err != nil {
		slog.Warn("identity: lockout duration unreadable, using default", "err", err)
	}
	return p
}

func lockedUntil(ctx context.Context, q queryRower, userID string, now time.Time) (time.Time, bool, error) {
	var until sql.NullString
	err := q.QueryRowContext(ctx, `SELECT locked_until FROM users WHERE id = ?`, userID).Scan(&until)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, ErrNotFound
	}
	if err != nil || !until.Valid {
		return time.Time{}, false, err
	}
	t, err := store.ParseTime(until.String)
	if err != nil {
		return time.Time{}, false, err
	}
	return t, now.Before(t), nil
}

// LockedUntil reports whether the account is locked now, and until when.
func (s *Service) LockedUntil(ctx context.Context, userID string) (time.Time, bool, error) {
	return lockedUntil(ctx, s.db, userID, s.now())
}

// ClientProof identifies the client (Endgerät) an attempt comes from: its
// ID (sh_client cookie) and, if it was trusted, the trust secret
// (sh_trust cookie). The zero value is "no client".
type ClientProof struct {
	ID, TrustSecret string
}

// trustSecretBytes is the entropy of a client trust secret.
const trustSecretBytes = 32

// MarkClientTrusted records that the user completed a full login
// (password and, if enrolled, the second factor) on the client and returns
// a new trust secret for it (the sh_trust cookie; only its SHA-256 is
// stored, any earlier secret of the client becomes invalid). For a revoked
// or foreign client nothing changes and the secret is "".
func (s *Service) MarkClientTrusted(ctx context.Context, userID, clientID string) (string, error) {
	raw := make([]byte, trustSecretBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	secret := base64.RawURLEncoding.EncodeToString(raw)
	res, err := s.db.ExecContext(ctx, `UPDATE clients SET trusted_at = ?, trust_hash = ?
		WHERE id = ? AND user_id = ? AND revoked = 0`, store.FormatTime(s.now()), hashToken(secret), clientID, userID)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", nil
	}
	return secret, nil
}

// ResetClientTrust withdraws the trust of all the user's clients (after a
// change of password or second factor: trust earned with the old
// credentials must not outlive them).
func (s *Service) ResetClientTrust(ctx context.Context, userID string) error {
	return resetClientTrust(ctx, s.db, userID)
}

func resetClientTrust(ctx context.Context, ex execer, userID string) error {
	_, err := ex.ExecContext(ctx, `UPDATE clients SET trusted_at = NULL, trust_hash = NULL WHERE user_id = ?`, userID)
	return err
}

// clientTrusted reports whether c proves a trusted, not revoked client of
// the user: its ID and the matching trust secret.
func clientTrusted(ctx context.Context, q queryRower, userID string, c ClientProof) (bool, error) {
	if c.ID == "" || c.TrustSecret == "" {
		return false, nil
	}
	var n int
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM clients WHERE id = ? AND user_id = ? AND revoked = 0
		AND trusted_at IS NOT NULL AND trust_hash = ?`, c.ID, userID, hashToken(c.TrustSecret)).Scan(&n)
	return n > 0, err
}

// lockBlocks returns ErrAccountLocked while the account is locked, unless
// the attempt comes from a trusted client of the user.
func (s *Service) lockBlocks(ctx context.Context, userID string, c ClientProof) error {
	_, locked, err := s.LockedUntil(ctx, userID)
	if err != nil || !locked {
		return err
	}
	trusted, err := clientTrusted(ctx, s.db, userID, c)
	if err != nil {
		return err
	}
	if trusted {
		return nil
	}
	return ErrAccountLocked
}

// RecordFailure counts a failed attempt of kind (Failure*) against the
// account; c is the client it came from (zero if none). If the count
// reaches the threshold within the window, the account is locked and the
// returned *LockoutTriggered describes the lock. While the account is
// locked, attempts do not extend the lock; those of a trusted client count
// toward that client's trust instead (see ErrAccountLocked).
func (s *Service) RecordFailure(ctx context.Context, userID, kind string, c ClientProof) (*LockoutTriggered, error) {
	p := s.lockoutPolicy(ctx)
	now := s.now()
	var out *LockoutTriggered
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		out = nil // the transaction may run again
		_, locked, err := lockedUntil(ctx, tx, userID, now)
		if err != nil {
			return err
		}
		windowStart := store.FormatTime(now.Add(-p.window))
		if _, err := tx.ExecContext(ctx, `DELETE FROM auth_failures WHERE user_id = ? AND at <= ?`, userID, windowStart); err != nil {
			return err
		}
		if locked {
			return recordTrustedClientFailure(ctx, tx, userID, kind, c, now, p.threshold)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO auth_failures(user_id, kind, at, client_id) VALUES (?,?,?,?)`,
			userID, kind, store.FormatTime(now), nullIfEmpty(c.ID)); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM auth_failures WHERE user_id = ?`, userID).Scan(&n); err != nil {
			return err
		}
		if n < p.threshold {
			return nil
		}
		until := now.Add(p.duration)
		if _, err := tx.ExecContext(ctx, `UPDATE users SET locked_until = ? WHERE id = ?`, store.FormatTime(until), userID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM auth_failures WHERE user_id = ?`, userID); err != nil {
			return err
		}
		out = &LockoutTriggered{UserID: userID, Kind: kind, Until: until}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// recordTrustedClientFailure counts a failure during a lock against the
// trust of the client it came from, if that is trusted (others cannot
// reach a check during the lock): at the threshold the client loses its
// trust and is blocked by the lock like any other.
func recordTrustedClientFailure(ctx context.Context, tx *sql.Tx, userID, kind string, c ClientProof, now time.Time, threshold int) error {
	trusted, err := clientTrusted(ctx, tx, userID, c)
	clientID := c.ID
	if err != nil || !trusted {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO auth_failures(user_id, kind, at, client_id) VALUES (?,?,?,?)`,
		userID, kind, store.FormatTime(now), clientID); err != nil {
		return err
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM auth_failures WHERE user_id = ? AND client_id = ?`,
		userID, clientID).Scan(&n); err != nil {
		return err
	}
	if n < threshold {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE clients SET trusted_at = NULL, trust_hash = NULL WHERE id = ?`, clientID); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM auth_failures WHERE user_id = ? AND client_id = ?`, userID, clientID)
	return err
}

// failed records a failed attempt from c and returns base, joined with
// the *LockoutTriggered if the attempt locked the account.
func (s *Service) failed(ctx context.Context, userID, kind string, c ClientProof, base error) error {
	lt, err := s.RecordFailure(ctx, userID, kind, c)
	if err != nil {
		return err
	}
	if lt != nil {
		return errors.Join(base, lt)
	}
	return base
}

// verified runs the test hook after a slow credential check.
func (s *Service) verified() {
	if s.afterVerify != nil {
		s.afterVerify()
	}
}

// ResetFailures clears the account's failed attempts and any lock (after a
// complete successful login, or to unlock the account).
func (s *Service) ResetFailures(ctx context.Context, userID string) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM auth_failures WHERE user_id = ?`, userID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE users SET locked_until = NULL WHERE id = ?`, userID)
		return err
	})
}
