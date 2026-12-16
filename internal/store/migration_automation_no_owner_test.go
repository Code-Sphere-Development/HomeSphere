package store

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// schemaOf describes everything of table that migration 0071 must leave as
// it was apart from the dropped column: the columns (type, null rule,
// default, primary key position), the indexes with their columns, the
// foreign keys of the table and onto it, and the triggers on it.
func schemaOf(t *testing.T, ctx context.Context, db *DB, table string) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	query := func(key, q string, cols int) {
		t.Helper()
		rows, err := db.QueryContext(ctx, q)
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		defer rows.Close()
		for rows.Next() {
			vals := make([]sql.NullString, cols)
			dest := make([]any, cols)
			for i := range vals {
				dest[i] = &vals[i]
			}
			if err := rows.Scan(dest...); err != nil {
				t.Fatal(err)
			}
			parts := make([]string, cols)
			for i, v := range vals {
				parts[i] = v.String
			}
			out[key] = append(out[key], strings.Join(parts, "|"))
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
	}
	// name, type, notnull, default, pk
	query("columns", fmt.Sprintf(`SELECT name, type, "notnull", COALESCE(dflt_value,''), pk FROM pragma_table_info('%s') ORDER BY cid`, table), 5)
	// origin distinguishes explicit indexes from those of PRIMARY KEY/UNIQUE
	query("indexes", fmt.Sprintf(`SELECT l.name, l."unique", l.origin, l.partial,
		(SELECT group_concat(i.name, ',') FROM pragma_index_info(l.name) i) FROM pragma_index_list('%s') l ORDER BY l.name`, table), 5)
	query("foreign_keys", fmt.Sprintf(`SELECT "table", "from", "to", on_update, on_delete FROM pragma_foreign_key_list('%s') ORDER BY id, seq`, table), 5)
	query("triggers", fmt.Sprintf(`SELECT name, sql FROM sqlite_master WHERE type = 'trigger' AND tbl_name = '%s' ORDER BY name`, table), 2)
	query("index_sql", fmt.Sprintf(`SELECT name, sql FROM sqlite_master WHERE type = 'index' AND tbl_name = '%s' AND sql IS NOT NULL ORDER BY name`, table), 2)
	// Foreign keys of other tables pointing at this one.
	query("referenced_by", fmt.Sprintf(`SELECT m.name, f."from", f."to", f.on_delete FROM sqlite_master m, pragma_foreign_key_list(m.name) f
		WHERE m.type = 'table' AND f."table" = '%s' ORDER BY m.name`, table), 4)
	return out
}

// Migration 0071: automations lose their owner. The column owner_user_id is
// dropped and nothing else changes: the other columns, the index, the
// foreign keys onto the table, the number of rows and the values of every
// other column stay as they were, for rules of existing owners, of a
// deleted user and of no user at all. It is also what runs when an older
// backup (schema from before) is restored and then migrated.
func TestMigrationAutomationNoOwner(t *testing.T) {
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
	const target = "0071_automation_no_owner.sql"
	if names[len(names)-1] != target {
		t.Fatalf("migration 0071 is not the last one (last %q)", names[len(names)-1])
	}
	// The schema of the version before: all migrations but 0071, recorded
	// like a database of that version (or an older backup of it).
	for _, n := range names[:len(names)-1] {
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
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO users (id, username, display_name, kind, created_at) VALUES ('u1','anna','Anna','person','x'), ('u2','ben','Ben','person','x')`)
	// owner_user_id has no foreign key: u3 never existed here (a deleted
	// user), the empty one is an imported rule without an owner.
	const ins = `INSERT INTO automations (id, name, description, kind, enabled, owner_user_id, run_mode, queue_limit, allow_security,
		override_json, definition_json, origin, origin_ref, created_at, updated_at, revision, paused_reason, paused_capability_id)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`
	exec(ins, "a1", "Flur", "Licht im Flur", "event", 1, "u1", "queued", 10, 0, `{"kind":"minutes","value":60}`, `{"version":1}`, "manual", "", "2026-01-01T00:00:00Z", "2026-01-02T00:00:00Z", 3, "", "")
	exec(ins, "a2", "Heizung", "", "state", 1, "u2", "single", 1, 1, `{"kind":"never"}`, `{"version":1,"x":[1,2]}`, "manual", "", "2026-02-01T00:00:00Z", "2026-02-02T00:00:00Z", 1, "", "")
	exec(ins, "a3", "Waise", "Besitzer gelöscht", "event", 0, "u3-gone", "parallel", 5, 0, `{"kind":"minutes","value":5}`, `{"version":1}`, "ha_import", "ha-1", "2026-03-01T00:00:00Z", "2026-03-02T00:00:00Z", 7, "flapping", "cap-1")
	exec(ins, "a4", "Ohne", "", "event", 1, "", "restart", 2, 0, `{"kind":"minutes","value":1}`, `{"version":1}`, "manual", "", "2026-04-01T00:00:00Z", "2026-04-02T00:00:00Z", 2, "", "")
	exec(`INSERT INTO automation_traces (id, automation_id, started_at, finished_at, trigger_json, steps_json, result, error) VALUES
		('t1','a1','2026-01-03T00:00:00Z','2026-01-03T00:00:01Z','{}','[]','ok',''),
		('t2','a3','2026-03-03T00:00:00Z',NULL,'{}','[{"reason":"owner_missing"}]','refused','owner_missing')`)

	// Everything but the dropped column, read before and after.
	const others = `id, name, description, kind, enabled, run_mode, queue_limit, allow_security, override_json, definition_json,
		origin, origin_ref, created_at, updated_at, revision, paused_reason, paused_capability_id`
	dump := func(table, cols, order string) []string {
		t.Helper()
		rows, err := db.QueryContext(ctx, `SELECT `+cols+` FROM `+table+` ORDER BY `+order)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		n := len(mustColumns(t, rows))
		var out []string
		for rows.Next() {
			vals := make([]sql.NullString, n)
			dest := make([]any, n)
			for i := range vals {
				dest[i] = &vals[i]
			}
			if err := rows.Scan(dest...); err != nil {
				t.Fatal(err)
			}
			var parts []string
			for _, v := range vals {
				parts = append(parts, fmt.Sprintf("%v/%s", v.Valid, v.String))
			}
			out = append(out, strings.Join(parts, "|"))
		}
		return out
	}
	rulesBefore := dump("automations", others, "id")
	tracesBefore := dump("automation_traces", "*", "id")
	schemaBefore := schemaOf(t, ctx, db, "automations")
	tracesSchemaBefore := schemaOf(t, ctx, db, "automation_traces")
	if len(rulesBefore) != 4 {
		t.Fatalf("%d rules before", len(rulesBefore))
	}

	// What an update (or the migration after restoring an older backup) runs.
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}

	if got := dump("automations", others, "id"); !reflect.DeepEqual(got, rulesBefore) {
		t.Errorf("rules changed:\n before %v\n after  %v", rulesBefore, got)
	}
	if got := dump("automation_traces", "*", "id"); !reflect.DeepEqual(got, tracesBefore) {
		t.Errorf("traces changed:\n before %v\n after  %v", tracesBefore, got)
	}
	after := schemaOf(t, ctx, db, "automations")
	var cols []string
	for _, c := range schemaBefore["columns"] {
		if !strings.HasPrefix(c, "owner_user_id|") {
			cols = append(cols, c)
		}
	}
	if len(cols) != len(schemaBefore["columns"])-1 {
		t.Fatalf("owner_user_id not found in the schema before: %v", schemaBefore["columns"])
	}
	if !reflect.DeepEqual(after["columns"], cols) {
		t.Errorf("columns:\n want %v\n got  %v", cols, after["columns"])
	}
	for _, k := range []string{"indexes", "foreign_keys", "triggers", "index_sql", "referenced_by"} {
		if !reflect.DeepEqual(after[k], schemaBefore[k]) {
			t.Errorf("%s changed:\n before %v\n after  %v", k, schemaBefore[k], after[k])
		}
	}
	if len(after["index_sql"]) == 0 || len(after["referenced_by"]) == 0 {
		t.Errorf("the checks saw no index or foreign key to compare: %v", after)
	}
	if got := schemaOf(t, ctx, db, "automation_traces"); !reflect.DeepEqual(got, tracesSchemaBefore) {
		t.Errorf("automation_traces schema changed:\n before %v\n after  %v", tracesSchemaBefore, got)
	}
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('automations') WHERE name = 'owner_user_id'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("owner_user_id still there: %d %v", n, err)
	}
	// Nothing else mentions an owner of rules.
	rows, err := db.QueryContext(ctx, `SELECT m.name, p.name FROM sqlite_master m, pragma_table_info(m.name) p
		WHERE m.type = 'table' AND (m.name LIKE 'automation%' OR m.name LIKE 'calendar_trigger%') AND p.name LIKE '%owner%'`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var tbl, col string
		_ = rows.Scan(&tbl, &col)
		t.Errorf("%s.%s remains", tbl, col)
	}
	rows.Close()
	// The database is consistent, the table works, and traces still follow
	// their rule (cascade).
	var fk int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_foreign_key_check`).Scan(&fk); err != nil || fk != 0 {
		t.Fatalf("foreign_key_check: %d %v", fk, err)
	}
	var ok string
	if err := db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&ok); err != nil || ok != "ok" {
		t.Fatalf("integrity_check: %q %v", ok, err)
	}
	exec(`DELETE FROM automations WHERE id = 'a3'`)
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM automation_traces WHERE automation_id = 'a3'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("traces of the deleted rule: %d %v", n, err)
	}
	// A second run changes nothing (the migration is recorded).
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := CheckSchema(ctx, db); err != nil {
		t.Fatal(err)
	}
}

func mustColumns(t *testing.T, rows *sql.Rows) []string {
	t.Helper()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	return cols
}
