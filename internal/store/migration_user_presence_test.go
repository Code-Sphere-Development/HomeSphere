package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// Migration 0061: presence belongs to users. A person linked to a user stays
// that user's presence with sources and debounce time; of several persons
// with one user the oldest keeps the link and the others become "not
// assigned" (nothing is deleted); persons without a user stay as they are; a
// user cannot get two persons any more.
func TestMigrationUserPresence(t *testing.T) {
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
	const target = "0061_user_presence.sql"
	apply(func(n string) bool { return n < target })
	if applied == 0 || names[applied] != target {
		t.Fatalf("migration 0061 not next after %d migrations (next %q)", applied, names[applied])
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for _, u := range []string{"u1", "u2"} {
		exec(`INSERT INTO users (id, username, display_name, kind, created_at) VALUES (?, ?, ?, 'person', 'x')`, u, u, strings.ToUpper(u))
	}
	exec(`INSERT INTO devices (id, name, created_at) VALUES ('d1', 'Sensor', 'x')`)
	exec(`INSERT INTO capabilities (id, device_id, key, name, type) VALUES ('c1', 'd1', 'occ', 'Belegung', 'binary_sensor')`)
	person := func(id, name string, user any, debounce int, created string) {
		exec(`INSERT INTO helper_persons (id, name, user_id, debounce_seconds, created_at) VALUES (?,?,?,?,?)`, id, name, user, debounce, created)
		exec(`INSERT INTO helper_person_sources (person_id, capability_id) VALUES (?, 'c1')`, id)
	}
	person("p1", "Anna", "u1", 60, "2026-01-01T00:00:00Z")
	person("p2", "Anna zweit", "u1", 120, "2026-02-01T00:00:00Z")
	person("p3", "Ben", "u2", 300, "2026-01-01T00:00:00Z")
	person("p4", "Gast", nil, 180, "2026-01-01T00:00:00Z")

	apply(func(n string) bool { return n <= target })

	type row struct {
		user     *string
		debounce int
		sources  int
	}
	got := map[string]row{}
	rows, err := db.QueryContext(ctx, `SELECT p.id, p.user_id, p.debounce_seconds,
		(SELECT COUNT(*) FROM helper_person_sources s WHERE s.person_id = p.id) FROM helper_persons p`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id string
		var r row
		if err := rows.Scan(&id, &r.user, &r.debounce, &r.sources); err != nil {
			t.Fatal(err)
		}
		got[id] = r
	}
	rows.Close()
	if len(got) != 4 {
		t.Fatalf("persons after migration: %d, want 4 (nothing is dropped)", len(got))
	}
	for id, want := range map[string]struct {
		user     string
		debounce int
	}{"p1": {"u1", 60}, "p2": {"", 120}, "p3": {"u2", 300}, "p4": {"", 180}} {
		r := got[id]
		if (want.user == "") != (r.user == nil) || r.user != nil && *r.user != want.user {
			t.Errorf("%s: user %v, want %q", id, r.user, want.user)
		}
		if r.debounce != want.debounce || r.sources != 1 {
			t.Errorf("%s: debounce %d sources %d, want %d and 1", id, r.debounce, r.sources, want.debounce)
		}
	}
	if _, err := db.ExecContext(ctx, `UPDATE helper_persons SET user_id = 'u1' WHERE id = 'p4'`); err == nil {
		t.Fatal("a second person for a user was accepted")
	}
	// Any number of persons without a user is fine.
	exec(`UPDATE helper_persons SET user_id = NULL WHERE id = 'p3'`)
}
