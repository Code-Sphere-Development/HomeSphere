package store

import (
	"context"
	"path/filepath"
	"testing"
)

// Migration 0063: users get an optional e-mail address. Existing users keep
// all data (e-mail NULL, several without one are fine); set addresses are
// unique ignoring case.
func TestMigrationUserEmail(t *testing.T) {
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, `CREATE TABLE schema_migrations (version TEXT PRIMARY KEY, applied_at TEXT)`); err != nil {
		t.Fatal(err)
	}
	names, err := migrationNames()
	if err != nil {
		t.Fatal(err)
	}
	const target = "0063_user_email.sql"
	applied := 0
	apply := func(upTo func(string) bool) {
		t.Helper()
		for ; applied < len(names) && upTo(names[applied]); applied++ {
			body, err := migrationFS.ReadFile("migrations/" + names[applied])
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.ExecContext(ctx, string(body)); err != nil {
				t.Fatalf("%s: %v", names[applied], err)
			}
		}
	}
	apply(func(n string) bool { return n < target })
	if applied == 0 || names[applied] != target {
		t.Fatalf("migration 0063 not next (next %q)", names[applied])
	}
	for _, u := range []string{"u1", "u2"} {
		if _, err := db.ExecContext(ctx, `INSERT INTO users (id, username, display_name, kind, created_at) VALUES (?, ?, ?, 'person', 'x')`, u, u, u); err != nil {
			t.Fatal(err)
		}
	}
	apply(func(n string) bool { return n <= target })
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE email IS NULL`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("users without e-mail: %d %v", n, err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE users SET email = 'A@Example.org' WHERE id = 'u1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE users SET email = 'a@example.ORG' WHERE id = 'u2'`); err == nil {
		t.Fatal("duplicate e-mail (case-insensitive) accepted")
	}
}
