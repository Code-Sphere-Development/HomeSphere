package backup

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

const (
	plugList    = "01PLUGLIST0000000000000A"
	plugTask    = "01PLUGTASK0000000000000A"
	plugCalSrc  = "01PLUGCALSRC00000000000A"
	plugCalendr = "01PLUGCALENDAR000000000A"
)

// seedPluginSources adds a plugin task list (access: a user, mirror row
// "Müll raus" with a local assignee) and a plugin calendar source with one
// calendar and an occurrence.
func seedPluginSources(t *testing.T, f *fixture) {
	t.Helper()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := f.db.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	seedPersons(t, f.db)
	exec(`INSERT INTO task_lists (id, name, icon, notify_due, notify_overdue_time, created_at, updated_at,
		source_kind, plugin_id, external_id, has_due_dates) VALUES (?, 'Haushalt', 'mdi:home', 1, '18:00', 'x', 'x', 'plugin', 'tasks', 'l1', 0)`, plugList)
	exec(`INSERT INTO task_list_access (list_id, user_id, role_id, level) VALUES (?, ?, NULL, 'complete')`, plugList, userAnna)
	exec(`INSERT INTO tasks (id, list_id, title, notes, assignee_id, recurrence, rotation, created_at, updated_at, external_id, external_recurring)
		VALUES (?, ?, 'Müll raus', '', ?, '', '', 'x', 'x', 'i1', 1)`, plugTask, plugList, personAnna)
	exec(`INSERT INTO calendar_sources (id, kind, name, url, username, secret, interval_min, last_error, created_at, updated_at, plugin_id)
		VALUES (?, 'plugin', 'TasksSphere', '', '', '', 5, 'plugin_unavailable', 'x', 'x', 'tasks')`, plugCalSrc)
	exec(`INSERT INTO calendars (id, source_id, remote_url, name, color, writable, ctag, created_at, updated_at)
		VALUES (?, ?, 'c1', 'Termine', '#336699', 0, '', 'x', 'x')`, plugCalendr, plugCalSrc)
	exec(`INSERT INTO calendar_access (calendar_id, user_id, role_id, level) VALUES (?, ?, NULL, 'view')`, plugCalendr, userAnna)
	exec(`INSERT INTO calendar_occurrences (calendar_id, href, uid, occ_key, start_utc, end_utc, title)
		VALUES (?, '', 'e1', 'e1', '2026-12-01T10:00:00Z', '2026-12-01T11:00:00Z', 'Arzt')`, plugCalendr)
}

func TestPluginListsAndCalendarsRoundTrip(t *testing.T) {
	f, _ := seededFixture(t)
	seedPluginSources(t, f)
	first := export(t, f)

	// The mirror is not exported; the list's source, access and the
	// calendar's plugin are. No occurrence data either.
	if strings.Contains(string(first["tasks.yaml"]), "Müll raus") {
		t.Errorf("mirror row exported:\n%s", first["tasks.yaml"])
	}
	for _, want := range []string{"source: plugin", "plugin_id: tasks", "external_id: l1", "has_due_dates: false"} {
		if !strings.Contains(string(first["task_lists.yaml"]), want) {
			t.Errorf("task_lists.yaml lacks %q:\n%s", want, first["task_lists.yaml"])
		}
	}
	if !strings.Contains(string(first["calendars.yaml"]), "plugin_id: tasks") || strings.Contains(string(first["calendars.yaml"]), "Arzt") {
		t.Errorf("calendars.yaml:\n%s", first["calendars.yaml"])
	}

	g := newFixture(t)
	seedPersons(t, g.db)
	ctx := context.Background()
	if _, err := g.svc.Import(ctx, first, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	second := export(t, g)
	for _, name := range []string{"task_lists.yaml", "tasks.yaml", "calendars.yaml"} {
		if !bytes.Equal(first[name], second[name]) {
			t.Errorf("%s differs:\n%s\n---\n%s", name, first[name], second[name])
		}
	}
	var n int
	if err := g.db.QueryRow(`SELECT COUNT(*) FROM tasks`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("tasks after import %d %v", n, err)
	}
	if err := g.db.QueryRow(`SELECT COUNT(*) FROM calendar_occurrences`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("occurrences after import %d %v", n, err)
	}
	var kind, pluginID, ext, lastErr string
	var due bool
	if err := g.db.QueryRow(`SELECT source_kind, plugin_id, external_id, has_due_dates FROM task_lists WHERE id = ?`, plugList).
		Scan(&kind, &pluginID, &ext, &due); err != nil || kind != "plugin" || pluginID != "tasks" || ext != "l1" || due {
		t.Fatalf("list %q %q %q %v %v", kind, pluginID, ext, due, err)
	}
	if err := g.db.QueryRow(`SELECT COUNT(*) FROM task_list_access WHERE list_id = ?`, plugList).Scan(&n); err != nil || n != 1 {
		t.Fatalf("access %d %v", n, err)
	}
	if err := g.db.QueryRow(`SELECT kind, plugin_id, url, last_error FROM calendar_sources WHERE id = ?`, plugCalSrc).
		Scan(&kind, &pluginID, &ext, &lastErr); err != nil || kind != "plugin" || pluginID != "tasks" || ext != "" || lastErr != "" {
		t.Fatalf("source %q %q %q %q %v", kind, pluginID, ext, lastErr, err)
	}
	// Importing the same again changes nothing.
	changes, err := g.svc.Import(ctx, second, ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range changes {
		if (c.Kind == "calendar_source" || c.Kind == "calendar" || c.Kind == "task_list") && c.Action != ActionUnchanged {
			t.Errorf("second import: %+v", c)
		}
	}
}

func TestImportPluginSourcesRejectsAndIgnores(t *testing.T) {
	f, _ := seededFixture(t)
	seedPluginSources(t, f)
	b := export(t, f)
	ctx := context.Background()

	// A file cannot add local tasks to a plugin list.
	g := newFixture(t)
	seedPersons(t, g.db)
	b2 := Bundle{}
	for k, v := range b {
		b2[k] = v
	}
	b2["tasks.yaml"] = mustYAML(t, []Task{{ID: "01INJECTED00000000000000A", ListID: plugList, Title: "eingeschmuggelt"}})
	if _, err := g.svc.Import(ctx, b2, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := g.db.QueryRow(`SELECT COUNT(*) FROM tasks`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("task in a plugin list imported: %d %v", n, err)
	}

	// A list cannot change its kind; broken plugin sources are refused.
	var lists []TaskList
	if err := yaml.Unmarshal(b["task_lists.yaml"], &lists); err != nil {
		t.Fatal(err)
	}
	for name, mod := range map[string]func(l *TaskList){
		"plugin list without external id":  func(l *TaskList) { l.ExternalID = "" },
		"plugin list with a bad plugin id": func(l *TaskList) { l.PluginID = "Bad Id" },
		"unknown source":                   func(l *TaskList) { l.Source = "cloud" },
	} {
		ls := append([]TaskList(nil), lists...)
		for i := range ls {
			if ls[i].ID == plugList {
				mod(&ls[i])
			}
		}
		if _, err := newFixture(t).svc.Import(ctx, Bundle{"task_lists.yaml": mustYAML(t, ls)}, ImportOptions{}); !errors.Is(err, ErrInvalidImport) {
			t.Errorf("%s: %v", name, err)
		}
	}
	local := append([]TaskList(nil), lists...)
	for i := range local {
		if local[i].ID == plugList {
			local[i].Source, local[i].PluginID, local[i].ExternalID = "", "", ""
		}
	}
	if _, err := f.svc.Import(ctx, Bundle{"task_lists.yaml": mustYAML(t, local)}, ImportOptions{}); !errors.Is(err, ErrInvalidImport) {
		t.Errorf("turning a plugin list into a local one: %v", err)
	}
	// Nor can an existing plugin list be pointed at another list or plugin.
	for name, mod := range map[string]func(l *TaskList){
		"other external id": func(l *TaskList) { l.ExternalID = "l2" },
		"other plugin":      func(l *TaskList) { l.PluginID = "other" },
	} {
		ls := append([]TaskList(nil), lists...)
		for i := range ls {
			if ls[i].ID == plugList {
				mod(&ls[i])
			}
		}
		if _, err := f.svc.Import(ctx, Bundle{"task_lists.yaml": mustYAML(t, ls)}, ImportOptions{}); !errors.Is(err, ErrInvalidImport) {
			t.Errorf("repointing (%s): %v", name, err)
		}
		var ext, plug string
		if err := f.db.QueryRow(`SELECT external_id, plugin_id FROM task_lists WHERE id = ?`, plugList).Scan(&ext, &plug); err != nil || ext != "l1" || plug != "tasks" {
			t.Errorf("list changed by a refused import: %q %q %v", ext, plug, err)
		}
	}

	var srcs []CalendarSource
	if err := yaml.Unmarshal(b["calendars.yaml"], &srcs); err != nil {
		t.Fatal(err)
	}
	for name, mod := range map[string]func(s *CalendarSource){
		"plugin source with a url":   func(s *CalendarSource) { s.URL = "https://example.org/" },
		"plugin source without id":   func(s *CalendarSource) { s.PluginID = "" },
		"plugin source with account": func(s *CalendarSource) { s.Username = "anna" },
		"caldav with a plugin id":    func(s *CalendarSource) { s.Kind, s.URL = "caldav", "https://example.org/dav" },
	} {
		cs := append([]CalendarSource(nil), srcs...)
		for i := range cs {
			if cs[i].ID == plugCalSrc {
				mod(&cs[i])
			}
		}
		if _, err := newFixture(t).svc.Import(ctx, Bundle{"calendars.yaml": mustYAML(t, cs)}, ImportOptions{}); !errors.Is(err, ErrInvalidImport) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
