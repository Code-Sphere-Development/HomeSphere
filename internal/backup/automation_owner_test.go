package backup

import (
	"context"
	"testing"
	"time"

	"smarthome/internal/store"
)

// A backup made before automations lost their owner (the table still has
// owner_user_id, migration 0071 is not recorded) is validated, restored and
// then brought up to date by the migrations: the column is gone, every rule
// is still there with its other values.
func TestRestoreOlderBackupWithAutomationOwner(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for _, q := range []string{
		// The schema of the version before: the column returns, the
		// migration is not recorded.
		`ALTER TABLE automations ADD COLUMN owner_user_id TEXT NOT NULL DEFAULT ''`,
		`DELETE FROM schema_migrations WHERE version = '0071_automation_no_owner.sql'`,
		`INSERT INTO automations (id, name, kind, enabled, owner_user_id, definition_json, created_at, updated_at)
			VALUES ('a1','Flur','event',1,'u1','{"version":1}','x','x'),
			       ('a2','Waise','state',0,'gelöschter-benutzer','{"version":1}','x','x')`,
	} {
		if _, err := f.db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	info, err := f.svc.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.svc.StageBackup(info.Name); err != nil {
		t.Fatal(err)
	}
	f.db.Close() // the core has stopped

	if applied, err := ApplyPendingRestore(f.layout, time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)); err != nil || !applied {
		t.Fatalf("ApplyPendingRestore = %v, %v", applied, err)
	}
	db, err := store.Open(f.layout.DB())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var has int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('automations') WHERE name = 'owner_user_id'`).Scan(&has); err != nil || has != 1 {
		t.Fatalf("the restored backup should still have the column: %d %v", has, err)
	}
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('automations') WHERE name = 'owner_user_id'`).Scan(&has); err != nil || has != 0 {
		t.Fatalf("owner_user_id after the migrations: %d %v", has, err)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM automations WHERE id IN ('a1','a2') AND definition_json = '{"version":1}'`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("rules after the migrations: %d %v", n, err)
	}
	if err := store.CheckSchema(ctx, db); err != nil {
		t.Fatal(err)
	}
}
