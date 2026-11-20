package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// Errors of CheckSchema.
var (
	// ErrSchemaNewer: the database has migrations this binary does not
	// know (it was written by a newer version).
	ErrSchemaNewer = errors.New("store: database schema is newer than this version")
	// ErrSchemaOutdated: migrations of this binary are not applied yet.
	ErrSchemaOutdated = errors.New("store: database schema is outdated")
)

// migrationNames returns the embedded migration files in order.
func migrationNames() ([]string, error) {
	entries, err := migrationFS.ReadDir("migrations")
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}

// CheckSchema compares the migrations recorded in q's schema_migrations
// with the embedded ones: ErrSchemaNewer if q has one this binary does not
// know, ErrSchemaOutdated if one of this binary is missing (Migrate would
// apply it), nil if they are the same. A database without
// schema_migrations is not one of the core's (error).
func CheckSchema(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}) error {
	names, err := migrationNames()
	if err != nil {
		return err
	}
	known := make(map[string]bool, len(names))
	for _, n := range names {
		known[n] = true
	}
	rows, err := q.QueryContext(ctx, `SELECT version FROM schema_migrations`)
	if err != nil {
		return fmt.Errorf("store: read schema version: %w", err)
	}
	defer rows.Close()
	applied := map[string]bool{}
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return err
		}
		if !known[v] {
			return fmt.Errorf("%w (unknown migration %s)", ErrSchemaNewer, v)
		}
		applied[v] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(applied) < len(names) {
		return ErrSchemaOutdated
	}
	return nil
}

// Migrate applies all embedded migrations/*.sql files not yet recorded in
// schema_migrations, in file name order. Each file runs in its own transaction.
func Migrate(db *DB) error {
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version    TEXT PRIMARY KEY,
		applied_at TEXT
	)`); err != nil {
		return fmt.Errorf("store: create schema_migrations: %w", err)
	}
	names, err := migrationNames()
	if err != nil {
		return err
	}
	for _, name := range names {
		var exists int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = ?`, name).Scan(&exists); err != nil {
			return err
		}
		if exists > 0 {
			continue
		}
		body, err := migrationFS.ReadFile("migrations/" + name)
		if err != nil {
			return err
		}
		err = db.Tx(ctx, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, string(body)); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES (?, ?)`,
				name, FormatTime(time.Now()))
			return err
		})
		if err != nil {
			return fmt.Errorf("store: migration %s: %w", name, err)
		}
	}
	return nil
}
