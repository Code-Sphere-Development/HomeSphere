package backup

import (
	"context"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// An export of before tasks named users carries helper person ids: they map
// to the person's user; a task whose assignee has no user keeps its exported
// name as "assignment needed".
func TestImportTasksLegacyPersonIDs(t *testing.T) {
	f, _ := seededFixture(t)
	seedTasks(t, f.db)
	b := export(t, f)
	g := newFixture(t)
	ctx := context.Background()
	if _, err := g.svc.Import(ctx, b, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := g.db.Exec(`INSERT INTO helper_persons (id, name, user_id, created_at) VALUES
		('01PERSONLEGACY0000000000A', 'Ben', ?, 'x'), ('01PERSONGUEST00000000000B', 'Gast', NULL, 'x')`, personBen); err != nil {
		t.Fatal(err)
	}
	var tasks []Task
	if err := yaml.Unmarshal(b["tasks.yaml"], &tasks); err != nil {
		t.Fatal(err)
	}
	for i := range tasks {
		switch tasks[i].ID {
		case taskVacuum:
			tasks[i].AssigneeID, tasks[i].Rotation = "01PERSONLEGACY0000000000A", []string{"01PERSONLEGACY0000000000A", "01PERSONGUEST00000000000B"}
		case taskBulbs:
			tasks[i].AssigneeID, tasks[i].AssignName = "01PERSONGUEST00000000000B", "Gast"
		}
	}
	b["tasks.yaml"] = mustYAML(t, tasks)
	if _, err := g.svc.Import(ctx, b, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	var assignee, rotation, name string
	var needs int
	query := func(id string) {
		t.Helper()
		if err := g.db.QueryRow(`SELECT COALESCE(assignee_id,''), rotation, assign_name, needs_assignment FROM tasks WHERE id = ?`, id).
			Scan(&assignee, &rotation, &name, &needs); err != nil {
			t.Fatal(err)
		}
	}
	query(taskVacuum)
	if assignee != personBen || rotation != `["`+personBen+`"]` || needs != 0 {
		t.Fatalf("person -> user: %q %q %d", assignee, rotation, needs)
	}
	query(taskBulbs)
	if assignee != "" || name != "Gast" || needs != 1 {
		t.Fatalf("person without user: %q %q %d", assignee, name, needs)
	}
	// The name survives the next round trip.
	if !strings.Contains(string(export(t, g)["tasks.yaml"]), "assign_name: Gast") {
		t.Fatal("assign_name not exported")
	}
}
