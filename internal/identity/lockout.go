package identity

import (
	"context"
	"database/sql"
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

// FailureCounting says whether a failed attempt counts toward the lockout.
// The API passes IgnoreFailures for attempts from a client IP its rate
// limit is currently throttling: such an address cannot keep an account
// locked by trickling attempts.
type FailureCounting bool

// Values of FailureCounting.
const (
	CountFailures  FailureCounting = true
	IgnoreFailures FailureCounting = false
)

// ErrAccountLocked is returned while an account is locked: no password,
// TOTP or PIN is checked then. Existing sessions stay valid.
//
// Ways out of a lock (also for the last administrator): wait for
// lockout_duration; another administrator calls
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

// checkUnlocked returns ErrAccountLocked while the account is locked.
func (s *Service) checkUnlocked(ctx context.Context, userID string) error {
	_, locked, err := s.LockedUntil(ctx, userID)
	if err != nil {
		return err
	}
	if locked {
		return ErrAccountLocked
	}
	return nil
}

// RecordFailure counts a failed attempt of kind (Failure*) against the
// account. If it reaches the threshold within the window, the account is
// locked and the returned *LockoutTriggered describes the lock. Attempts
// while the account is locked are not counted (the lock is not extended).
func (s *Service) RecordFailure(ctx context.Context, userID, kind string) (*LockoutTriggered, error) {
	p := s.lockoutPolicy(ctx)
	now := s.now()
	var out *LockoutTriggered
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		_, locked, err := lockedUntil(ctx, tx, userID, now)
		if err != nil || locked {
			return err
		}
		windowStart := store.FormatTime(now.Add(-p.window))
		if _, err := tx.ExecContext(ctx, `DELETE FROM auth_failures WHERE user_id = ? AND at <= ?`, userID, windowStart); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO auth_failures(user_id, kind, at) VALUES (?,?,?)`,
			userID, kind, store.FormatTime(now)); err != nil {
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

// failed records a failed attempt (unless counting is IgnoreFailures) and
// returns base, joined with the *LockoutTriggered if the attempt locked
// the account.
func (s *Service) failed(ctx context.Context, userID, kind string, base error, counting FailureCounting) error {
	if counting == IgnoreFailures {
		return base
	}
	lt, err := s.RecordFailure(ctx, userID, kind)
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
