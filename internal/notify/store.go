package notify

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"smarthome/internal/ids"
	"smarthome/internal/store"
)

// Entry is one entry of a user's notification center.
type Entry struct {
	ID            string     `json:"id"`
	UserID        string     `json:"-"`
	Level         string     `json:"level"`
	Title         string     `json:"title"`
	Body          string     `json:"body"`
	Key           string     `json:"key"`
	CapabilityIDs []string   `json:"capability_ids"`
	CreatedAt     time.Time  `json:"created_at"`
	LastAt        time.Time  `json:"last_at"`
	ReadAt        *time.Time `json:"read_at"`
	AckedAt       *time.Time `json:"acked_at"`
	// Count is how many occurrences the entry summarizes (deduplication).
	Count int `json:"count"`

	repeats    int
	nextRepeat *time.Time
	// channels restricts the channels (empty: all), also for repetitions.
	channels []string
}

const entryCols = `id, user_id, level, title, body, key, capability_ids_json, created_at, last_at, read_at, acked_at, count, repeats, next_repeat_at, channels_json`

type rowScanner interface{ Scan(...any) error }

func scanEntry(r rowScanner) (Entry, error) {
	var e Entry
	var caps, created, last, chans string
	var read, acked, next sql.NullString
	if err := r.Scan(&e.ID, &e.UserID, &e.Level, &e.Title, &e.Body, &e.Key, &caps, &created, &last, &read, &acked,
		&e.Count, &e.repeats, &next, &chans); err != nil {
		return Entry{}, err
	}
	if err := json.Unmarshal([]byte(chans), &e.channels); err != nil {
		return Entry{}, err
	}
	e.CapabilityIDs = []string{}
	if err := json.Unmarshal([]byte(caps), &e.CapabilityIDs); err != nil {
		return Entry{}, err
	}
	// A row written before the fix holds "null", which resets the slice to nil.
	if e.CapabilityIDs == nil {
		e.CapabilityIDs = []string{}
	}
	var err error
	if e.CreatedAt, err = store.ParseTime(created); err != nil {
		return Entry{}, err
	}
	if e.LastAt, err = store.ParseTime(last); err != nil {
		return Entry{}, err
	}
	for _, f := range []struct {
		s  sql.NullString
		to **time.Time
	}{{read, &e.ReadAt}, {acked, &e.AckedAt}, {next, &e.nextRepeat}} {
		if !f.s.Valid {
			continue
		}
		t, err := store.ParseTime(f.s.String)
		if err != nil {
			return Entry{}, err
		}
		*f.to = &t
	}
	return e, nil
}

func nullTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return store.FormatTime(*t)
}

// upsert stores an occurrence for a user: it joins the entry of the same
// key and level whose last occurrence is within window (a critical one
// only while unacknowledged) and counts it, else it creates an entry. A
// merged entry is unread again. First reports a new entry.
func (s *db) upsert(ctx context.Context, userID string, level, title, body, key string, caps, channels []string, now time.Time, window time.Duration, firstRepeat *time.Time) (e Entry, first bool, err error) {
	// Never "null": the clients read a list.
	if caps == nil {
		caps = []string{}
	}
	capsJSON, err := json.Marshal(caps)
	if err != nil {
		return Entry{}, false, err
	}
	if channels == nil {
		channels = []string{}
	}
	chansJSON, err := json.Marshal(channels)
	if err != nil {
		return Entry{}, false, err
	}
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		first = false // the transaction may run again
		if key != "" {
			row := tx.QueryRowContext(ctx, `SELECT `+entryCols+` FROM notifications
				WHERE user_id = ? AND key = ? AND level = ? AND last_at >= ?
				  AND (level <> 'critical' OR acked_at IS NULL)
				ORDER BY last_at DESC, id DESC LIMIT 1`,
				userID, key, level, store.FormatTime(now.Add(-window)))
			old, err := scanEntry(row)
			switch {
			case err == nil:
				_, err = tx.ExecContext(ctx, `UPDATE notifications SET count = count + 1, last_at = ?, title = ?, body = ?,
					capability_ids_json = ?, channels_json = ?, read_at = NULL WHERE id = ?`,
					store.FormatTime(now), title, body, string(capsJSON), string(chansJSON), old.ID)
				if err != nil {
					return err
				}
				e, err = scanEntry(tx.QueryRowContext(ctx, `SELECT `+entryCols+` FROM notifications WHERE id = ?`, old.ID))
				return err
			case !errors.Is(err, sql.ErrNoRows):
				return err
			}
		}
		id := ids.New()
		if _, err := tx.ExecContext(ctx, `INSERT INTO notifications(`+entryCols+`) VALUES (?,?,?,?,?,?,?,?,?,NULL,NULL,1,0,?,?)`,
			id, userID, level, title, body, key, string(capsJSON), store.FormatTime(now), store.FormatTime(now), nullTime(firstRepeat), string(chansJSON)); err != nil {
			return err
		}
		first = true
		e, err = scanEntry(tx.QueryRowContext(ctx, `SELECT `+entryCols+` FROM notifications WHERE id = ?`, id))
		return err
	})
	return e, first, err
}

// db wraps the store for the notification tables.
type db struct{ *store.DB }

// list returns up to limit entries of a user, newest first (last
// occurrence, then ID). cursor is the next value of the previous page.
func (s *db) list(ctx context.Context, userID string, limit int, cursor string) ([]Entry, string, error) {
	q := `SELECT ` + entryCols + ` FROM notifications WHERE user_id = ?`
	args := []any{userID}
	if cursor != "" {
		at, id, ok := strings.Cut(cursor, "|")
		if !ok {
			return nil, "", ErrBadCursor
		}
		q += ` AND (last_at < ? OR (last_at = ? AND id < ?))`
		args = append(args, at, at, id)
	}
	q += ` ORDER BY last_at DESC, id DESC LIMIT ?`
	args = append(args, limit+1)
	rows, err := s.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	out := []Entry{}
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		last := out[limit-1]
		next = store.FormatTime(last.LastAt) + "|" + last.ID
	}
	return out, next, nil
}

func (s *db) unread(ctx context.Context, userID string) (n int, err error) {
	err = s.QueryRowContext(ctx, `SELECT COUNT(*) FROM notifications WHERE user_id = ? AND read_at IS NULL`, userID).Scan(&n)
	return n, err
}

// markRead marks an entry of the user read; ErrNotFound if it is not theirs.
func (s *db) markRead(ctx context.Context, userID, id string, now time.Time) error {
	res, err := s.ExecContext(ctx, `UPDATE notifications SET read_at = COALESCE(read_at, ?) WHERE id = ? AND user_id = ?`,
		store.FormatTime(now), id, userID)
	return foundOne(res, err)
}

// ack acknowledges an entry of the user (it is read then, too) and ends
// its repetitions.
func (s *db) ack(ctx context.Context, userID, id string, now time.Time) error {
	t := store.FormatTime(now)
	res, err := s.ExecContext(ctx, `UPDATE notifications SET acked_at = COALESCE(acked_at, ?), read_at = COALESCE(read_at, ?),
		next_repeat_at = NULL WHERE id = ? AND user_id = ?`, t, t, id, userID)
	return foundOne(res, err)
}

func foundOne(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// readAll marks all unread entries of the user read (critical ones stay
// unacknowledged and keep repeating).
func (s *db) readAll(ctx context.Context, userID string, now time.Time) error {
	_, err := s.ExecContext(ctx, `UPDATE notifications SET read_at = ? WHERE user_id = ? AND read_at IS NULL`,
		store.FormatTime(now), userID)
	return err
}

// deleteOne removes an entry of the user. ErrNotFound if it is not theirs,
// ErrNotDeletable if it is a critical entry still awaiting acknowledgement.
// The guard is part of the DELETE itself, so an acknowledgement racing with
// it cannot be bypassed.
func (s *db) deleteOne(ctx context.Context, userID, id string) error {
	res, err := s.ExecContext(ctx, `DELETE FROM notifications WHERE id = ? AND user_id = ?
		AND NOT (level = 'critical' AND acked_at IS NULL)`, id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 1 {
		return nil
	}
	var one int
	err = s.QueryRowContext(ctx, `SELECT 1 FROM notifications WHERE id = ? AND user_id = ?`, id, userID).Scan(&one)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return ErrNotFound
	case err != nil:
		return err
	}
	return ErrNotDeletable
}

// deleteRead removes the user's read entries that are not pending
// acknowledgement and returns how many it removed.
func (s *db) deleteRead(ctx context.Context, userID string) (int, error) {
	res, err := s.ExecContext(ctx, `DELETE FROM notifications WHERE user_id = ? AND read_at IS NOT NULL
		AND NOT (level = 'critical' AND acked_at IS NULL)`, userID)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// dueRepeats lists the entries whose repetition is due at now.
func (s *db) dueRepeats(ctx context.Context, now time.Time) ([]Entry, error) {
	rows, err := s.QueryContext(ctx, `SELECT `+entryCols+` FROM notifications
		WHERE next_repeat_at IS NOT NULL AND next_repeat_at <= ? ORDER BY next_repeat_at, id`, store.FormatTime(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Entry
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// nextRepeat is the earliest pending repetition.
func (s *db) nextRepeat(ctx context.Context) (time.Time, bool, error) {
	var v sql.NullString
	if err := s.QueryRowContext(ctx, `SELECT MIN(next_repeat_at) FROM notifications WHERE next_repeat_at IS NOT NULL`).Scan(&v); err != nil {
		return time.Time{}, false, err
	}
	if !v.Valid {
		return time.Time{}, false, nil
	}
	t, err := store.ParseTime(v.String)
	return t, err == nil, err
}

// setRepeat records a repetition (n in total) and when the next is due
// (nil: no more); an acknowledged entry is left alone. applied is false if
// the entry was acknowledged (or deleted) meanwhile.
func (s *db) setRepeat(ctx context.Context, id string, n int, next *time.Time) (applied bool, err error) {
	res, err := s.ExecContext(ctx, `UPDATE notifications SET repeats = ?, next_repeat_at = ? WHERE id = ? AND acked_at IS NULL`,
		n, nullTime(next), id)
	if err != nil {
		return false, err
	}
	rows, err := res.RowsAffected()
	if err != nil || rows == 1 {
		return rows == 1, err
	}
	// Acknowledged: make sure no due time is left behind (it would be due
	// again at once).
	_, err = s.ExecContext(ctx, `UPDATE notifications SET next_repeat_at = NULL WHERE id = ? AND acked_at IS NOT NULL`, id)
	return false, err
}

// Prefs are the notification settings of a user: quiet hours as local
// "HH:MM" (both empty: none).
type Prefs struct {
	QuietFrom string `json:"quiet_from"`
	QuietTo   string `json:"quiet_to"`
}

func (s *db) prefs(ctx context.Context, userID string) (Prefs, error) {
	var p Prefs
	err := s.QueryRowContext(ctx, `SELECT quiet_from, quiet_to FROM notify_prefs WHERE user_id = ?`, userID).Scan(&p.QuietFrom, &p.QuietTo)
	if errors.Is(err, sql.ErrNoRows) {
		return Prefs{}, nil
	}
	return p, err
}

func (s *db) putPrefs(ctx context.Context, userID string, p Prefs) error {
	_, err := s.ExecContext(ctx, `INSERT INTO notify_prefs(user_id, quiet_from, quiet_to) VALUES (?,?,?)
		ON CONFLICT(user_id) DO UPDATE SET quiet_from = excluded.quiet_from, quiet_to = excluded.quiet_to`,
		userID, p.QuietFrom, p.QuietTo)
	return err
}
