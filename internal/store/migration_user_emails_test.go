package store

import (
	"context"
	"path/filepath"
	"testing"
)

// Migration 0067: additional e-mail addresses; unique ignoring case across
// users, removed with the user.
func TestMigrationUserEmails(t *testing.T) {
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) error {
		_, err := db.ExecContext(ctx, q, args...)
		return err
	}
	for _, u := range []string{"u1", "u2"} {
		if err := exec(`INSERT INTO users (id, username, display_name, kind, created_at) VALUES (?, ?, ?, 'person', 'x')`, u, u, u); err != nil {
			t.Fatal(err)
		}
	}
	if err := exec(`INSERT INTO user_emails (user_id, email, created_at) VALUES ('u1', 'A@Example.org', 'x')`); err != nil {
		t.Fatal(err)
	}
	if err := exec(`INSERT INTO user_emails (user_id, email, created_at) VALUES ('u2', 'a@example.ORG', 'x')`); err == nil {
		t.Fatal("duplicate (case-insensitive) accepted")
	}
	if err := exec(`PRAGMA foreign_keys = ON`); err != nil {
		t.Fatal(err)
	}
	if err := exec(`DELETE FROM users WHERE id = 'u1'`); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM user_emails`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("rows after cascade: %d %v", n, err)
	}
}
