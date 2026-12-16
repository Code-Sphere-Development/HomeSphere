package store

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
)

// Migration 0072 adds zones.is_primary: existing zones stay as they are (not
// primary, is_home untouched), and the database allows at most one primary
// zone.
func TestMigrationZonePrimary(t *testing.T) {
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
	const target = "0072_zone_primary.sql"
	at := slices.Index(names, target)
	if at < 0 {
		t.Fatal("migration 0072 not found")
	}
	for _, n := range names[:at] {
		body, err := migrationFS.ReadFile("migrations/" + n)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, string(body)); err != nil {
			t.Fatalf("%s: %v", n, err)
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES (?, 'x')`, n); err != nil {
			t.Fatal(err)
		}
	}
	exec := func(q string, args ...any) error {
		_, err := db.ExecContext(ctx, q, args...)
		return err
	}
	if err := exec(`INSERT INTO zones (id, name, latitude, longitude, radius_m, is_home, created_at) VALUES ('a','Wohnung',52.5,13.4,100,1,'x'), ('b','Arbeit',52.6,13.4,100,0,'x')`); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	var primaries, homes int
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(SUM(is_primary),0), COALESCE(SUM(is_home),0) FROM zones`).Scan(&primaries, &homes); err != nil {
		t.Fatal(err)
	}
	if primaries != 0 || homes != 1 {
		t.Fatalf("primaries %d homes %d", primaries, homes)
	}
	if err := exec(`UPDATE zones SET is_primary = 1 WHERE id = 'a'`); err != nil {
		t.Fatal(err)
	}
	if err := exec(`UPDATE zones SET is_primary = 1 WHERE id = 'b'`); err == nil {
		t.Fatal("a second primary zone was accepted")
	}
	// Migrating again changes nothing.
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
}
