// Package store opens the SQLite database and applies schema migrations.
package store

import (
	"context"
	"database/sql"
	"fmt"
	"math/rand/v2"
	"net/url"
	"time"

	_ "modernc.org/sqlite" // pure-Go SQLite driver
)

// DB wraps *sql.DB; all query methods are promoted.
type DB struct {
	*sql.DB
	retry txRetry
}

// DefaultBusyTimeout is how long SQLite itself waits for a lock on every
// connection before it reports SQLITE_BUSY.
const DefaultBusyTimeout = 15 * time.Second

// txRetry bounds the retries of Tx after SQLITE_BUSY. SQLite's
// busy handler is unfair, so a waiter can starve even beyond the busy timeout
// while other writers keep taking the lock.
type txRetry struct {
	attempts int           // total attempts, including the first
	min, max time.Duration // backoff bounds; it doubles from min up to max, jittered
	// budget: no new attempt starts once this much time has passed since the
	// first BEGIN, so a caller (API request) waits about busy timeout + budget
	// at most instead of attempts x busy timeout.
	budget time.Duration
}

// DefaultTxBudget is the default total time budget of Tx retries.
const DefaultTxBudget = 20 * time.Second

var defaultTxRetry = txRetry{attempts: 5, min: 50 * time.Millisecond, max: time.Second, budget: DefaultTxBudget}

// Open opens (creating if needed) the SQLite database at path with WAL,
// foreign keys enforced and a 15s busy timeout on every connection.
// Read-write transactions begin IMMEDIATE (they take the write lock at BEGIN),
// so two read-then-write transactions never deadlock on a lock upgrade; the
// loser waits for the busy timeout instead of failing with SQLITE_BUSY. If the
// wait still times out, Tx tries again a few times (see Tx).
func Open(path string) (*DB, error) {
	return OpenWithBusyTimeout(path, DefaultBusyTimeout)
}

// OpenWithBusyTimeout is Open with another busy timeout; tests use a short one
// to provoke SQLITE_BUSY quickly.
func OpenWithBusyTimeout(path string, busy time.Duration) (*DB, error) {
	dsn := dsnFor(path, busy)
	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("store: open %s: %w", path, err)
	}
	if err := sqlDB.Ping(); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("store: ping %s: %w", path, err)
	}
	return &DB{DB: sqlDB, retry: defaultTxRetry}, nil
}

// TxAttempts is the number of attempts Tx makes (including the first).
func (d *DB) TxAttempts() int { return max(d.retry.attempts, 1) }

// SetTxRetry changes how often and how fast Tx retries after SQLITE_BUSY /
// SQLITE_LOCKED (attempts counts the first try). For tests; call it before
// the DB is shared between goroutines.
func (d *DB) SetTxRetry(attempts int, minDelay, maxDelay time.Duration) {
	d.retry = txRetry{attempts: max(attempts, 1), min: minDelay, max: maxDelay, budget: d.retry.budget}
}

// SetTxBudget changes the total time budget of Tx retries (0: none). For tests.
func (d *DB) SetTxBudget(b time.Duration) { d.retry.budget = b }

// dsnFor builds the driver DSN as an SQLite URI. The path is percent-escaped
// so '?', '#' and '%' in it are not taken for the query, fragment or an escape.
func dsnFor(path string, busy time.Duration) string {
	q := url.Values{}
	q.Add("_pragma", "journal_mode(WAL)")
	// synchronous=NORMAL is the recommended setting for WAL: commits no
	// longer wait for an fsync (only checkpoints do), which is what lets a
	// chatty plugin's reports be written on a slow VM disk. Trade-off: the
	// database stays consistent and durable against crashes of the
	// application, but a power loss or OS crash may roll back the last
	// commits before the most recent checkpoint. It never corrupts the file.
	q.Add("_pragma", "synchronous(NORMAL)")
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", fmt.Sprintf("busy_timeout(%d)", busy.Milliseconds()))
	q.Set("_txlock", "immediate") // modernc.org/sqlite: BEGIN IMMEDIATE for read-write tx
	u := url.URL{Scheme: "file", Opaque: (&url.URL{Path: path}).EscapedPath(), RawQuery: q.Encode()}
	return u.String()
}

// Tx runs fn in a transaction; it commits if fn returns nil, else rolls back.
// If fn panics the transaction is rolled back and the panic re-raised.
//
// If BEGIN, fn or COMMIT fail with SQLITE_BUSY, the whole
// transaction is rolled back and run again with a short, jittered backoff, up
// to a few attempts; ctx cancellation ends the wait. fn must therefore be
// safe to run again: no side effects outside tx (publishing, channel sends)
// and no state kept from an earlier run in variables it captures.
func (d *DB) Tx(ctx context.Context, fn func(*sql.Tx) error) error {
	return d.TxN(ctx, d.retry.attempts, fn)
}

// TxN is Tx with its own number of attempts (including the first), for paths
// with a deadline such as the shutdown flush.
func (d *DB) TxN(ctx context.Context, attempts int, fn func(*sql.Tx) error) error {
	if attempts < 1 {
		attempts = 1
	}
	delay := d.retry.min
	start := time.Now()
	for attempt := 1; ; attempt++ {
		err := d.txOnce(ctx, fn)
		if err == nil || !IsBusy(err) || attempt >= attempts {
			return err
		}
		if d.retry.budget > 0 && time.Since(start) >= d.retry.budget {
			return err
		}
		// Jitter in [delay/2, delay]; the delay doubles up to the maximum.
		wait := delay
		if half := int64(delay / 2); half > 0 {
			wait = delay/2 + time.Duration(rand.Int64N(half+1))
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return err
		case <-t.C:
		}
		delay = min(delay*2, d.retry.max)
	}
}

func (d *DB) txOnce(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback()
			panic(p)
		}
	}()
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// OpenReadOnly opens the SQLite file at path read-only and immutable: no
// lock, no WAL or shared-memory file is created and nothing is written. It
// is for files no one else writes (backups being checked); the file must
// not change while it is open.
func OpenReadOnly(path string) (*DB, error) {
	q := url.Values{}
	q.Set("mode", "ro")
	q.Set("immutable", "1")
	u := url.URL{Scheme: "file", Opaque: (&url.URL{Path: path}).EscapedPath(), RawQuery: q.Encode()}
	sqlDB, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, fmt.Errorf("store: open %s: %w", path, err)
	}
	if err := sqlDB.Ping(); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("store: ping %s: %w", path, err)
	}
	return &DB{DB: sqlDB, retry: defaultTxRetry}, nil
}
