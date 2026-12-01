package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// Migration 0056 rebuilds calendar_sources (its CHECK on kind cannot be
// altered): on a populated database the calendars and everything hanging on
// them must survive the DROP of the parent, and the new kind must work.
func TestMigrationCalendarPluginSourcesKeepsData(t *testing.T) {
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
	const target = "0056_calendar_plugin_sources.sql"
	var applied int
	for _, n := range names {
		if n >= target {
			break
		}
		body, err := migrationFS.ReadFile("migrations/" + n)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, string(body)); err != nil {
			t.Fatalf("%s: %v", n, err)
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO schema_migrations VALUES (?, '')`, n); err != nil {
			t.Fatal(err)
		}
		applied++
	}
	if applied == 0 || !strings.HasPrefix(names[applied], "0056") {
		t.Fatalf("migration 0056 not found after %d migrations (next %q)", applied, names[applied])
	}
	for _, q := range []string{
		`INSERT INTO users(id, username, display_name, kind, created_at) VALUES ('u1','u1','u1','person','2026-01-01T00:00:00Z')`,
		`INSERT INTO calendar_sources(id, kind, name, url, username, secret, interval_min, last_error, created_at, updated_at)
			VALUES ('s1','caldav','Anna','https://example.org','anna','sealed',15,'auth','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')`,
		`INSERT INTO calendars(id, source_id, remote_url, name, color, writable, ctag, created_at, updated_at)
			VALUES ('c1','s1','https://example.org/c1/','Privat','#112233',1,'tag','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')`,
		`INSERT INTO calendar_access(calendar_id, user_id, level) VALUES ('c1','u1','view')`,
		`INSERT INTO calendar_objects(calendar_id, href, uid, etag, ics) VALUES ('c1','a.ics','a','e','BEGIN:VCALENDAR')`,
		`INSERT INTO calendar_occurrences(calendar_id, href, uid, occ_key, start_utc, end_utc, title)
			VALUES ('c1','a.ics','a','a','2026-01-02T00:00:00Z','2026-01-02T01:00:00Z','Termin')`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}

	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	count := func(q string) int {
		var n int
		if err := db.QueryRowContext(ctx, q).Scan(&n); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return n
	}
	for _, c := range []struct {
		q    string
		want int
	}{
		{`SELECT COUNT(*) FROM calendar_sources WHERE id = 's1' AND secret = 'sealed' AND plugin_id = '' AND last_error = 'auth'`, 1},
		{`SELECT COUNT(*) FROM calendars WHERE id = 'c1' AND ctag = 'tag' AND writable = 1`, 1},
		{`SELECT COUNT(*) FROM calendar_access`, 1},
		{`SELECT COUNT(*) FROM calendar_objects`, 1},
		{`SELECT COUNT(*) FROM calendar_occurrences`, 1},
		{`SELECT COUNT(*) FROM sqlite_temp_master WHERE name LIKE 'mig_%'`, 0},
	} {
		if got := count(c.q); got != c.want {
			t.Errorf("%s = %d, want %d", c.q, got, c.want)
		}
	}
	// Foreign keys still hold and cascade; the new kind is accepted, an
	// unknown one is not.
	if _, err := db.ExecContext(ctx, `INSERT INTO calendar_sources(id, kind, name, plugin_id, created_at, updated_at)
		VALUES ('s2','plugin','TasksSphere','tasks','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')`); err != nil {
		t.Fatalf("plugin source: %v", err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO calendar_sources(id, kind, name, created_at, updated_at)
		VALUES ('s3','weather','x','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')`); err == nil {
		t.Fatal("unknown source kind accepted")
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM calendar_sources WHERE id = 's1'`); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT COUNT(*) FROM calendars`) + count(`SELECT COUNT(*) FROM calendar_occurrences`) + count(`SELECT COUNT(*) FROM calendar_access`); n != 0 {
		t.Fatalf("cascade after the rebuild left %d rows", n)
	}
}
