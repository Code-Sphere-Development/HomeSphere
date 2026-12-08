package identity

import (
	"context"
	"database/sql"
	"errors"
	"sort"

	"smarthome/internal/store"
)

// MaxExtraEmails is the number of additional addresses a user may have.
const MaxExtraEmails = 10

// loadEmails returns the additional addresses of a user, sorted.
func loadEmails(ctx context.Context, q queryer, userID string) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT email FROM user_emails WHERE user_id = ? ORDER BY email`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var e string
		if err := rows.Scan(&e); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

type rowQueryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// emailTaken reports whether another user than userID has the (normalized)
// address, as primary or as additional address.
func emailTaken(ctx context.Context, q rowQueryer, userID, email string) (bool, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM users WHERE lower(email) = ? AND id <> ?) +
		(SELECT COUNT(*) FROM user_emails WHERE lower(email) = ? AND user_id <> ?)`,
		email, userID, email, userID).Scan(&n)
	return n > 0, err
}

// NormalizeEmails validates, normalizes (see NormalizeEmail), de-duplicates
// and sorts a list of additional addresses. Empty entries are dropped; more
// than MaxExtraEmails is ErrInvalidInput.
func NormalizeEmails(in []string) ([]string, error) {
	seen := map[string]bool{}
	out := []string{}
	for _, e := range in {
		n, err := NormalizeEmail(e)
		if err != nil {
			return nil, err
		}
		if n == "" || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	if len(out) > MaxExtraEmails {
		return nil, ErrInvalidInput
	}
	sort.Strings(out)
	return out, nil
}

// SetUserEmails replaces the additional addresses of a user with the given
// list. An address that is another user's primary or additional address, or
// the user's own primary address, is ErrDuplicateEmail; an invalid one or too
// many ErrInvalidInput. It returns the stored list.
func (s *Service) SetUserEmails(ctx context.Context, userID string, emails []string) ([]string, error) {
	list, err := NormalizeEmails(emails)
	if err != nil {
		return nil, err
	}
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		var primary string
		err := tx.QueryRowContext(ctx, `SELECT COALESCE(lower(email), '') FROM users WHERE id = ?`, userID).Scan(&primary)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		for _, e := range list {
			if e == primary {
				return ErrDuplicateEmail
			}
			if taken, err := emailTaken(ctx, tx, userID, e); err != nil {
				return err
			} else if taken {
				return ErrDuplicateEmail
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM user_emails WHERE user_id = ?`, userID); err != nil {
			return err
		}
		now := store.FormatTime(s.now())
		for _, e := range list {
			if _, err := tx.ExecContext(ctx, `INSERT INTO user_emails(user_id, email, created_at) VALUES (?,?,?)`, userID, e, now); err != nil {
				return err
			}
		}
		return nil
	})
	if isUnique(err) {
		return nil, ErrDuplicateEmail
	}
	if err != nil {
		return nil, err
	}
	return list, nil
}

// claimPrimaryEmail checks a new primary address inside tx: another user's
// primary or additional address is ErrDuplicateEmail. The user's own
// additional entry of the same address is removed (it becomes the primary).
func claimPrimaryEmail(ctx context.Context, tx *sql.Tx, userID, email string) error {
	if email == "" {
		return nil
	}
	if taken, err := emailTaken(ctx, tx, userID, email); err != nil {
		return err
	} else if taken {
		return ErrDuplicateEmail
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM user_emails WHERE user_id = ? AND lower(email) = ?`, userID, email)
	return err
}
