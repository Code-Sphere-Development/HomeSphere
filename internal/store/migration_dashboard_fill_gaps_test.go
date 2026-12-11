package store

import (
	"context"
	"path/filepath"
	"testing"
)

// Migration 0069: fill_gaps is additive; existing dashboards keep 1.
func TestMigrationDashboardFillGaps(t *testing.T) {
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
	const target = "0069_dashboard_fill_gaps.sql"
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
		t.Fatalf("migration 0069 not next (next %q)", names[applied])
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO dashboards (id, slug, title, icon, show_in_sidebar, position, created_at) VALUES ('d1', 'alt', 'Alt', 'mdi:home', 1, 0, 'x')`); err != nil {
		t.Fatal(err)
	}
	apply(func(n string) bool { return n <= target })
	var fill int
	if err := db.QueryRowContext(ctx, `SELECT fill_gaps FROM dashboards WHERE id = 'd1'`).Scan(&fill); err != nil || fill != 1 {
		t.Fatalf("existing dashboard: fill_gaps=%d err=%v", fill, err)
	}
}
