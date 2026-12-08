package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// Migration 0058 adds zones and areas.zone_id: existing rooms stay without
// a zone, deleting a zone clears zone_id of its rooms, the radius is bounded.
func TestMigrationZones(t *testing.T) {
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
	applied := map[string]struct{}{}
	apply := func(upTo func(string) bool) {
		t.Helper()
		for _, n := range names {
			if !upTo(n) {
				return
			}
			if _, ok := applied[n]; ok {
				continue
			}
			body, err := migrationFS.ReadFile("migrations/" + n)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.ExecContext(ctx, string(body)); err != nil {
				t.Fatalf("%s: %v", n, err)
			}
			applied[n] = struct{}{}
		}
	}
	const target = "0058_zones.sql"
	apply(func(n string) bool { return n < target })
	if len(applied) == 0 || !strings.HasPrefix(names[len(applied)], "0058") {
		t.Fatalf("migration 0058 not next after %d migrations (next %q)", len(applied), names[len(applied)])
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO areas (id, name, position, created_at) VALUES ('a1', 'Küche', 0, 'x')`); err != nil {
		t.Fatal(err)
	}
	apply(func(n string) bool { return n <= target })

	var zone *string
	if err := db.QueryRowContext(ctx, `SELECT zone_id FROM areas WHERE id = 'a1'`).Scan(&zone); err != nil || zone != nil {
		t.Fatalf("existing room: %v %v", zone, err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO zones (id, name, created_at) VALUES ('z1', 'Wohnung', 'x')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO zones (id, name, latitude, longitude, radius_m, created_at) VALUES ('z2', 'Zu klein', 0, 0, 9, 'x')`); err == nil {
		t.Fatal("radius 9 accepted")
	}
	if _, err := db.ExecContext(ctx, `UPDATE areas SET zone_id = 'z1' WHERE id = 'a1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE areas SET zone_id = 'nope' WHERE id = 'a1'`); err == nil {
		t.Fatal("unknown zone accepted")
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM zones WHERE id = 'z1'`); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT zone_id FROM areas WHERE id = 'a1'`).Scan(&zone); err != nil || zone != nil {
		t.Fatalf("after zone deletion: %v %v", zone, err)
	}
}

// Migration 0066 adds zones.is_home: existing zones keep 0.
func TestMigrationZoneHome(t *testing.T) {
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
	const target = "0066_zone_home.sql"
	for _, n := range names {
		if n > target {
			break
		}
		body, err := migrationFS.ReadFile("migrations/" + n)
		if err != nil {
			t.Fatal(err)
		}
		if n == target {
			if _, err := db.ExecContext(ctx, `INSERT INTO zones (id, name, created_at) VALUES ('z1', 'Wohnung', 'x')`); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := db.ExecContext(ctx, string(body)); err != nil {
			t.Fatalf("%s: %v", n, err)
		}
	}
	var home int
	if err := db.QueryRowContext(ctx, `SELECT is_home FROM zones WHERE id = 'z1'`).Scan(&home); err != nil || home != 0 {
		t.Fatalf("existing zone: %d %v", home, err)
	}
}
