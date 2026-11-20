// Package store opens the SQLite database and applies schema migrations.
package store

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"

	_ "modernc.org/sqlite" // pure-Go SQLite driver
)

// DB wraps *sql.DB; all query methods are promoted.
type DB struct {
	*sql.DB
}

// Open opens (creating if needed) the SQLite database at path with WAL,
// foreign keys enforced and a 5s busy timeout on every connection.
// Read-write transactions begin IMMEDIATE (they take the write lock at BEGIN),
// so two read-then-write transactions never deadlock on a lock upgrade; the
// loser waits for the busy timeout instead of failing with SQLITE_BUSY.
func Open(path string) (*DB, error) {
	dsn := dsnFor(path)
	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("store: open %s: %w", path, err)
	}
	if err := sqlDB.Ping(); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("store: ping %s: %w", path, err)
	}
	return &DB{sqlDB}, nil
}

// dsnFor builds the driver DSN as an SQLite URI. The path is percent-escaped
// so '?', '#' and '%' in it are not taken for the query, fragment or an escape.
func dsnFor(path string) string {
	q := url.Values{}
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Set("_txlock", "immediate") // modernc.org/sqlite: BEGIN IMMEDIATE for read-write tx
	u := url.URL{Scheme: "file", Opaque: (&url.URL{Path: path}).EscapedPath(), RawQuery: q.Encode()}
	return u.String()
}

// Tx runs fn in a transaction; it commits if fn returns nil, else rolls back.
// If fn panics the transaction is rolled back and the panic re-raised.
func (d *DB) Tx(ctx context.Context, fn func(*sql.Tx) error) (err error) {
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
	return &DB{sqlDB}, nil
}
