package store

import (
	"context"
	"path/filepath"
	"testing"
)

// Migration 0062: tasks reference users. Persons with a linked user map to
// it, unlinked ones to the one user of the same name; the rest keeps its name
// ("Zuweisung nötig"), rotation members without a user are noted, and no
// task, completion, reminder or access entry is lost.
func TestMigrationTaskUsers(t *testing.T) {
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
	const target = "0062_task_users.sql"
	apply(func(n string) bool { return n < target })
	if applied == 0 || names[applied] != target {
		t.Fatalf("migration 0062 not next (next %q)", names[applied])
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for _, u := range [][2]string{{"u1", "Anna"}, {"u2", "Ben"}, {"u3", "Clara"}, {"u4", "Clara"}} {
		exec(`INSERT INTO users (id, username, display_name, kind, created_at) VALUES (?, ?, ?, 'person', 'x')`, u[0], "name-"+u[0], u[1])
	}
	person := func(id, name string, user any) {
		exec(`INSERT INTO helper_persons (id, name, user_id, created_at) VALUES (?,?,?,'2026-01-01T00:00:00Z')`, id, name, user)
	}
	person("p1", "Anna P", "u1") // linked
	person("p2", "ben", nil)     // unlinked, one user named Ben
	person("p3", "Clara", nil)   // two users named Clara: ambiguous
	person("p4", "Dora", nil)    // nobody
	exec(`INSERT INTO task_lists (id, name, person_id, created_at, updated_at) VALUES ('l1','Haus','p1','x','x'), ('l2','Garten','p4','x','x')`)
	exec(`INSERT INTO task_list_access (list_id, user_id, level) VALUES ('l1','u1','edit')`)
	exec(`INSERT INTO tasks (id, list_id, title, notes, assignee_id, recurrence, rotation, created_at, updated_at) VALUES
		('t1','l1','A','n','p1','','','x','x'),
		('t2','l1','B','','p4','','','x','x'),
		('t3','l1','C','','p3','{"kind":"daily"}','["p1","p4","p2","p3"]','x','x'),
		('t4','l1','D','',NULL,'','','x','x')`)
	exec(`INSERT INTO task_completions (id, task_id, done_at, person_id) VALUES ('c1','t1','x','p1'), ('c2','t1','x','p4'), ('c3','t4','x',NULL)`)
	exec(`INSERT INTO task_reminders (task_id, due_date, kind, sent_at) VALUES ('t1','2026-01-01','due','x')`)

	apply(func(n string) bool { return n <= target })

	type task struct {
		assignee, name, rotation, notes string
		needs                           int
	}
	got := map[string]task{}
	rows, err := db.QueryContext(ctx, `SELECT id, COALESCE(assignee_id,''), assign_name, needs_assignment, rotation, notes FROM tasks`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id string
		var r task
		if err := rows.Scan(&id, &r.assignee, &r.name, &r.needs, &r.rotation, &r.notes); err != nil {
			t.Fatal(err)
		}
		got[id] = r
	}
	rows.Close()
	want := map[string]task{
		"t1": {"u1", "", "", "n", 0},
		"t2": {"", "Dora", "", "", 1},
		"t3": {"", "Clara", `["u1","u2"]`, "[Früherer Wechselplan: Dora, Clara]", 1},
		"t4": {"", "", "", "", 0},
	}
	if len(got) != len(want) {
		t.Fatalf("tasks after migration: %d, want %d", len(got), len(want))
	}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("%s: %+v, want %+v", id, got[id], w)
		}
	}
	var n int
	for q, w := range map[string]int{
		`SELECT COUNT(*) FROM task_completions`:                               3,
		`SELECT COUNT(*) FROM task_completions WHERE person_id = 'u1'`:        1,
		`SELECT COUNT(*) FROM task_completions WHERE person_id IS NULL`:       2,
		`SELECT COUNT(*) FROM task_reminders`:                                 1,
		`SELECT COUNT(*) FROM task_list_access`:                               1,
		`SELECT COUNT(*) FROM task_lists WHERE id='l1' AND person_id='u1'`:    1,
		`SELECT COUNT(*) FROM task_lists WHERE id='l2' AND person_id IS NULL`: 1,
	} {
		if err := db.QueryRowContext(ctx, q).Scan(&n); err != nil || n != w {
			t.Errorf("%s = %d (%v), want %d", q, n, err, w)
		}
	}
	// The foreign keys now point at users: a person id is no assignee.
	if _, err := db.ExecContext(ctx, `UPDATE tasks SET assignee_id = 'p1' WHERE id = 't4'`); err == nil {
		t.Fatal("a person id was accepted as assignee")
	}
	exec(`UPDATE tasks SET assignee_id = 'u2' WHERE id = 't4'`)
	exec(`DELETE FROM task_lists WHERE id = 'l1'`) // cascades still work
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks`).Scan(&n); err != nil || n != 0 {
		t.Errorf("tasks after list delete = %d (%v)", n, err)
	}
}
