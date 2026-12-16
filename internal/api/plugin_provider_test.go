package api

import (
	"slices"
	"strings"
	"testing"
	"time"

	"smarthome/internal/provider"
	"smarthome/internal/provider/providertest"
)

// providerPlugin: plugin "tsrc" provides the task lists l1 (open item
// "Geheimer Plan", due today) and l2, and the calendar c1 with the event
// "Geheimtermin" tomorrow.
func (e *env) providerPlugin() {
	e.prov.Add("tsrc", "TasksSphere", provider.KindTasks, provider.KindCalendar)
	today := e.tasks.Today().String()
	start := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Hour)
	e.prov.Do("tsrc", func(p *providertest.Plugin) {
		p.Lists = []provider.TaskList{{ID: "l1", Name: "Haushalt", HasDueDates: true}, {ID: "l2", Name: "Einkauf"}}
		p.Items["l1"] = []provider.TaskItem{{ID: "i1", Title: "Geheimer Plan", DueDate: today}}
		p.Items["l2"] = []provider.TaskItem{{ID: "c1", Title: "Milch"}}
		p.Calendars = []provider.CalendarInfo{{ID: "c1", Name: "Termine", Color: "#336699"}}
		p.Occs["c1"] = []provider.Occurrence{{Key: "e1", UID: "e1", Title: "Geheimtermin",
			Start: start.Format(time.RFC3339), End: start.Add(time.Hour).Format(time.RFC3339)}}
	})
}

// adopt adopts list ext of plugin tsrc as admin and returns the list id.
func adoptTaskList(t *testing.T, admin *browser, ext string) string {
	t.Helper()
	r := admin.do("POST", adminTaskPath+"/plugins/tsrc/adopt", map[string]any{"lists": []string{ext}})
	if r.status != 201 {
		t.Fatalf("adopt %s: %d %s", ext, r.status, r.raw)
	}
	lists := listOf(r, "lists")
	if len(lists) != 1 {
		t.Fatalf("adopted %v", lists)
	}
	return lists[0]["id"].(string)
}

func TestAdminAdoptsPluginTaskLists(t *testing.T) {
	e := newEnv(t)
	e.providerPlugin()
	e.prov.Add("plain", "Ohne Aufgaben", provider.KindCalendar)
	admin, _ := e.signedIn("admin", true)
	anna, _ := e.signedIn("anna", false)

	// Admin only.
	for _, c := range []struct{ method, path string }{
		{"GET", adminTaskPath + "/plugins"}, {"POST", adminTaskPath + "/plugins/tsrc/adopt"}, {"POST", adminTaskPath + "/lists/x/sync"},
	} {
		if r := anna.do(c.method, c.path, map[string]any{"lists": []string{"l1"}}); r.status != 403 {
			t.Errorf("%s %s as user: %d", c.method, c.path, r.status)
		}
	}
	r := admin.do("GET", adminTaskPath+"/plugins", nil)
	plugins := listOf(r, "plugins")
	if r.status != 200 || len(plugins) != 1 || plugins[0]["id"] != "tsrc" || plugins[0]["name"] != "TasksSphere" || plugins[0]["available"] != true {
		t.Fatalf("plugins: %d %s", r.status, r.raw)
	}
	lists := plugins[0]["lists"].([]any)
	if len(lists) != 2 || lists[0].(map[string]any)["name"] != "Einkauf" || lists[1].(map[string]any)["list_id"] != "" {
		t.Fatalf("plugin lists (by name, none adopted): %v", lists)
	}

	// Bad requests.
	if r := admin.do("POST", adminTaskPath+"/plugins/tsrc/adopt", map[string]any{"lists": []string{}}); r.status != 400 {
		t.Errorf("empty adopt: %d", r.status)
	}
	if r := admin.do("POST", adminTaskPath+"/plugins/tsrc/adopt", map[string]any{"lists": []string{"zz"}}); r.status != 400 || r.errCode() != CodeInvalidInput {
		t.Errorf("unknown list: %d %s", r.status, r.raw)
	}
	if r := admin.do("POST", adminTaskPath+"/plugins/plain/adopt", map[string]any{"lists": []string{"l1"}}); r.status != 400 {
		t.Errorf("plugin without tasks: %d %s", r.status, r.raw)
	}

	id := adoptTaskList(t, admin, "l1")
	r = admin.do("GET", taskPath+"/lists/"+id, nil)
	list := r.body["list"].(map[string]any)
	if r.status != 200 || list["source"] != "plugin" || list["plugin_id"] != "tsrc" || list["has_due_dates"] != true ||
		list["source_unavailable"] != false || list["source_error"] != "" || list["level"] != "edit" || list["open_count"] != float64(1) {
		t.Fatalf("list: %d %s", r.status, r.raw)
	}
	tasks := listOf(r, "tasks")
	if len(tasks) != 1 || tasks[0]["title"] != "Geheimer Plan" || tasks[0]["external"] != true || tasks[0]["recurring"] != false {
		t.Fatalf("tasks %v", tasks)
	}
	if r := admin.do("GET", adminTaskPath+"/lists", nil); listOf(r, "lists")[0]["source"] != "plugin" {
		t.Fatalf("admin lists %s", r.raw)
	}
	// Audited.
	if !e.audited("task_list.adopt", "task_list", id) {
		t.Fatal("no audit entry task_list.adopt")
	}
	// The checklist has no due dates.
	chk := adoptTaskList(t, admin, "l2")
	if r := admin.do("POST", taskPath+"/lists/"+chk+"/tasks", map[string]any{"title": "Brot", "due_date": "2026-12-24"}); r.status != 400 {
		t.Errorf("due date on a checklist: %d %s", r.status, r.raw)
	}
	// Adopted lists are marked.
	r = admin.do("GET", adminTaskPath+"/plugins", nil)
	if l := listOf(r, "plugins")[0]["lists"].([]any); l[0].(map[string]any)["list_id"] != chk || l[1].(map[string]any)["list_id"] != id {
		t.Fatalf("adopted marks %v", l)
	}
}

func TestPluginTaskListHiddenEverywhere(t *testing.T) {
	e := newEnv(t)
	e.providerPlugin()
	admin, _ := e.signedIn("admin", true)
	anna, annaID := e.signedIn("anna", false)
	bob, _ := e.signedIn("bob", false)
	id := adoptTaskList(t, admin, "l1")
	task := listOf(admin.do("GET", taskPath+"/lists/"+id, nil), "tasks")[0]
	taskID := task["id"].(string)
	today := e.tasks.Today().String()

	// Nobody but the admin sees it: lists, list, week, writes, history.
	for _, who := range []struct {
		name string
		b    *browser
	}{{"anna", anna}, {"bob", bob}} {
		lists := listOf(who.b.do("GET", taskPath+"/lists", nil), "lists")
		if len(lists) != 0 {
			t.Fatalf("%s sees %v", who.name, lists)
		}
		for _, c := range []struct {
			method, path string
			body         any
		}{
			{"GET", taskPath + "/lists/" + id, nil},
			{"POST", taskPath + "/lists/" + id + "/tasks", map[string]any{"title": "x"}},
			{"PATCH", taskPath + "/" + taskID, map[string]any{"title": "x"}},
			{"DELETE", taskPath + "/" + taskID, nil},
			{"POST", taskPath + "/" + taskID + "/complete", map[string]any{"expected_due": today}},
			{"POST", taskPath + "/" + taskID + "/undo", nil},
			{"POST", taskPath + "/" + taskID + "/reopen", nil},
			{"GET", taskPath + "/" + taskID + "/history", nil},
		} {
			if r := who.b.do(c.method, c.path, c.body); r.status != 404 {
				t.Errorf("%s %s %s: %d %s", who.name, c.method, c.path, r.status, r.raw)
			}
		}
		r := who.b.do("GET", taskPath+"/week?lists="+id, nil)
		if r.status != 200 || len(listOf(r, "rows")) != 0 || strings.Contains(string(r.raw), "Geheimer Plan") {
			t.Fatalf("%s week: %d %s", who.name, r.status, r.raw)
		}
		// The combined view neither.
		r = who.b.do("GET", taskPath+"/all", nil)
		if r.status != 200 || strings.Contains(string(r.raw), id) || strings.Contains(string(r.raw), "Geheimer Plan") {
			t.Fatalf("%s combined view: %d %s", who.name, r.status, r.raw)
		}
	}
	if n := e.prov.Count("tasks/complete") + e.prov.Count("tasks/delete") + e.prov.Count("tasks/update") + e.prov.Count("tasks/create"); n != 0 {
		t.Fatalf("the plugin was asked %d times to change something on behalf of users without access", n)
	}

	// The Aufgaben dashboard of a user with another list does not carry it.
	other := newTaskList(t, admin, "Eigene")
	setTaskAccess(t, admin, other, userLevel(annaID, "complete"))
	newTask(t, admin, other, map[string]any{"title": "x", "due_date": today, "recurrence": weeklyRule(time.Now())})
	dash, slug := newDash(t, admin, "", map[string]any{"template": "todo"})
	allow(t, admin, dash, annaID)
	r := anna.do("GET", "/api/v1/dashboards/"+slug+"?form_factor=desktop", nil)
	if r.status != 200 || strings.Contains(string(r.raw), id) || strings.Contains(string(r.raw), "Geheimer Plan") {
		t.Fatalf("dashboard of anna leaks the plugin list: %d %s", r.status, r.raw)
	}
	// The admin's combined view carries it (the dashboard layout names no list).
	if r := admin.do("GET", taskPath+"/all", nil); !strings.Contains(string(r.raw), id) {
		t.Fatalf("the admin's combined view lacks the plugin list: %s", r.raw)
	}

	// Granted: the list works for anna at her level, and only then.
	setTaskAccess(t, admin, id, userLevel(annaID, "complete"))
	lists := listOf(anna.do("GET", taskPath+"/lists", nil), "lists")
	var seen bool
	for _, l := range lists {
		seen = seen || l["id"] == id
	}
	if !seen {
		t.Fatalf("anna after the grant sees %v", lists)
	}
	if r := anna.do("PATCH", taskPath+"/"+taskID, map[string]any{"title": "x"}); r.status != 403 {
		t.Fatalf("complete level edits: %d %s", r.status, r.raw)
	}
	r = anna.do("POST", taskPath+"/"+taskID+"/complete", map[string]any{"expected_due": today})
	if r.status != 200 || r.body["done_at"] == nil || r.body["done_by"] != annaID {
		t.Fatalf("anna completes: %d %s", r.status, r.raw)
	}
	var done bool
	e.prov.Do("tsrc", func(p *providertest.Plugin) { done = p.Items["l1"][0].Done })
	if !done {
		t.Fatal("the completion did not reach the plugin")
	}
	if r := bob.do("GET", taskPath+"/lists/"+id, nil); r.status != 404 {
		t.Fatalf("bob after anna got access: %d", r.status)
	}
}

func TestPluginTaskErrorsAreToldApart(t *testing.T) {
	e := newEnv(t)
	e.providerPlugin()
	admin, _ := e.signedIn("admin", true)
	id := adoptTaskList(t, admin, "l1")
	taskID := listOf(admin.do("GET", taskPath+"/lists/"+id, nil), "tasks")[0]["id"].(string)
	today := e.tasks.Today().String()

	e.prov.Do("tsrc", func(p *providertest.Plugin) { p.Fail["complete"] = "boom"; p.Fail["create"] = "boom" })
	r := admin.do("POST", taskPath+"/"+taskID+"/complete", map[string]any{"expected_due": today})
	if r.status != 502 || r.errCode() != CodeSourceError || strings.Contains(string(r.raw), "boom") {
		t.Fatalf("failing plugin: %d %s", r.status, r.raw)
	}
	if r := admin.do("POST", taskPath+"/lists/"+id+"/tasks", map[string]any{"title": "x"}); r.status != 502 || r.errCode() != CodeSourceError {
		t.Fatalf("failing create: %d %s", r.status, r.raw)
	}
	if got := listOf(admin.do("GET", taskPath+"/lists/"+id, nil), "tasks"); len(got) != 1 || got[0]["done_at"] != nil {
		t.Fatalf("mirror changed by a failed write: %v", got)
	}

	e.prov.Do("tsrc", func(p *providertest.Plugin) { p.Down = true })
	r = admin.do("POST", taskPath+"/"+taskID+"/complete", map[string]any{"expected_due": today})
	if r.status != 503 || r.errCode() != CodeSourceUnavailable {
		t.Fatalf("down plugin: %d %s", r.status, r.raw)
	}
	r = admin.do("GET", taskPath+"/lists/"+id, nil)
	list := r.body["list"].(map[string]any)
	if r.status != 200 || list["source_unavailable"] != true || len(listOf(r, "tasks")) != 1 {
		t.Fatalf("a list of an unreachable plugin is shown, read-only: %d %s", r.status, r.raw)
	}
	if r := admin.do("POST", adminTaskPath+"/lists/"+id+"/sync", nil); r.status != 503 || r.errCode() != CodeSourceUnavailable {
		t.Fatalf("sync of a down plugin: %d %s", r.status, r.raw)
	}
	e.prov.Do("tsrc", func(p *providertest.Plugin) { p.Down = false })
	if r := admin.do("POST", adminTaskPath+"/lists/"+id+"/sync", nil); r.status != 200 || r.body["source_error"] != "" {
		t.Fatalf("sync after recovery: %d %s", r.status, r.raw)
	}
}

func TestPluginTasksChangedWSFiltered(t *testing.T) {
	e := newEnv(t)
	e.providerPlugin()
	admin, _ := e.signedIn("admin", true)
	anna, annaID := e.signedIn("anna", false)
	bob, _ := e.signedIn("bob", false)
	id := adoptTaskList(t, admin, "l1")
	setTaskAccess(t, admin, id, userLevel(annaID, "view"))
	aws, uws, bws := admin.ws(), anna.ws(), bob.ws()
	for i, w := range []*wsClient{aws, uws, bws} {
		w.subscribe(i + 1)
	}

	// A change in the source is announced to those who may see the list.
	e.prov.Do("tsrc", func(p *providertest.Plugin) { p.Items["l1"][0].Title = "Neu in der Quelle" })
	if err := e.tasks.SyncList(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if ids := expectTasksChanged(t, aws); !slices.Equal(ids, []string{id}) {
		t.Fatalf("admin ids %v", ids)
	}
	if ids := expectTasksChanged(t, uws); !slices.Equal(ids, []string{id}) {
		t.Fatalf("anna ids %v", ids)
	}
	noTasksChanged(t, "bob", bws)

	// So is the source going away.
	e.prov.Do("tsrc", func(p *providertest.Plugin) { p.Down = true })
	_ = e.tasks.SyncList(t.Context(), id)
	expectTasksChanged(t, aws)
	expectTasksChanged(t, uws)
	noTasksChanged(t, "bob", bws)
}

func newPluginCalSource(t *testing.T, admin *browser) (string, string) {
	t.Helper()
	r := admin.do("POST", adminCalPath+"/sources", map[string]any{"kind": "plugin", "name": "TasksSphere", "plugin_id": "tsrc",
		"calendars": []map[string]any{{"url": "c1"}}})
	if r.status != 201 {
		t.Fatalf("create plugin source: %d %s", r.status, r.raw)
	}
	id := r.body["id"].(string)
	if r := admin.do("POST", adminCalPath+"/sources/"+id+"/sync", nil); r.status != 200 {
		t.Fatalf("sync: %d %s", r.status, r.raw)
	}
	cals := r.body["calendars"].([]any)
	if len(cals) != 1 {
		t.Fatalf("calendars %v", cals)
	}
	return id, cals[0].(map[string]any)["id"].(string)
}

func TestAdminAddsPluginCalendarSource(t *testing.T) {
	e := newEnv(t)
	e.providerPlugin()
	e.prov.Add("tasksonly", "Nur Aufgaben", provider.KindTasks)
	admin, _ := e.signedIn("admin", true)
	anna, _ := e.signedIn("anna", false)

	for _, c := range []struct{ method, path string }{{"GET", adminCalPath + "/plugins"}, {"POST", adminCalPath + "/sources/discover"}} {
		if r := anna.do(c.method, c.path, map[string]any{"kind": "plugin", "plugin_id": "tsrc"}); r.status != 403 {
			t.Errorf("%s %s as user: %d", c.method, c.path, r.status)
		}
	}
	r := admin.do("GET", adminCalPath+"/plugins", nil)
	if ps := listOf(r, "plugins"); r.status != 200 || len(ps) != 1 || ps[0]["id"] != "tsrc" || ps[0]["available"] != true {
		t.Fatalf("plugins: %d %s", r.status, r.raw)
	}
	r = admin.do("POST", adminCalPath+"/sources/discover", map[string]any{"kind": "plugin", "plugin_id": "tsrc"})
	if cs := listOf(r, "calendars"); r.status != 200 || len(cs) != 1 || cs[0]["url"] != "c1" || cs[0]["name"] != "Termine" {
		t.Fatalf("discover: %d %s", r.status, r.raw)
	}
	for name, body := range map[string]map[string]any{
		"plugin without calendars": {"kind": "plugin", "name": "x", "plugin_id": "tasksonly", "calendars": []map[string]any{{"url": "c1"}}},
		"unknown calendar":         {"kind": "plugin", "name": "x", "plugin_id": "tsrc", "calendars": []map[string]any{{"url": "zz"}}},
		"with a url":               {"kind": "plugin", "name": "x", "plugin_id": "tsrc", "url": "https://example.org", "calendars": []map[string]any{{"url": "c1"}}},
		"no calendars":             {"kind": "plugin", "name": "x", "plugin_id": "tsrc"},
	} {
		if r := admin.do("POST", adminCalPath+"/sources", body); r.status != 400 {
			t.Errorf("%s: %d %s", name, r.status, r.raw)
		}
	}
	e.prov.Do("tsrc", func(p *providertest.Plugin) { p.Down = true })
	r = admin.do("POST", adminCalPath+"/sources/discover", map[string]any{"kind": "plugin", "plugin_id": "tsrc"})
	if r.status != 502 || !strings.Contains(string(r.raw), "plugin_unavailable") {
		t.Fatalf("discover of a down plugin: %d %s", r.status, r.raw)
	}
	e.prov.Do("tsrc", func(p *providertest.Plugin) { p.Down = false })

	srcID, _ := newPluginCalSource(t, admin)
	src := listOf(admin.do("GET", adminCalPath+"/sources", nil), "sources")[0]
	if src["id"] != srcID || src["kind"] != "plugin" || src["plugin_id"] != "tsrc" || src["url"] != "" || src["last_error"] != "" {
		t.Fatalf("source %v", src)
	}
	if !e.audited("calendar_source.create", "calendar_source", srcID) {
		t.Fatal("no audit entry calendar_source.create")
	}
	// The plugin's calendars cannot be swapped for unknown ones afterwards.
	if r := admin.do("PATCH", adminCalPath+"/sources/"+srcID+"/calendars", map[string]any{"calendars": []map[string]any{{"url": "zz"}}}); r.status != 400 {
		t.Fatalf("patch calendars: %d %s", r.status, r.raw)
	}
	// Name and interval are all a plugin source has to edit: no address needed.
	if r := admin.do("PATCH", adminCalPath+"/sources/"+srcID, map[string]any{"name": "Google", "interval_min": 10}); r.status != 200 {
		t.Fatalf("patch plugin source: %d %s", r.status, r.raw)
	}
	src = listOf(admin.do("GET", adminCalPath+"/sources", nil), "sources")[0]
	if src["name"] != "Google" || src["interval_min"] != float64(10) || src["url"] != "" {
		t.Fatalf("source after patch %v", src)
	}
	// A plugin that reports an expired sign-in shows as class plugin_auth.
	e.prov.Do("tsrc", func(p *providertest.Plugin) { p.Fail["occurrences"] = "auth_failed" })
	r = admin.do("POST", adminCalPath+"/sources/"+srcID+"/sync", nil)
	if r.status != 502 || !strings.Contains(string(r.raw), "plugin_auth") {
		t.Fatalf("sync with an expired sign-in: %d %s", r.status, r.raw)
	}
	src = listOf(admin.do("GET", adminCalPath+"/sources", nil), "sources")[0]
	if src["last_error"] != "plugin_auth" {
		t.Fatalf("source %v", src)
	}
}

func TestPluginCalendarHiddenAndReadOnly(t *testing.T) {
	e := newEnv(t)
	e.providerPlugin()
	admin, _ := e.signedIn("admin", true)
	anna, annaID := e.signedIn("anna", false)
	bob, _ := e.signedIn("bob", false)
	srcID, calID := newPluginCalSource(t, admin)

	for name, b := range map[string]*browser{"anna": anna, "bob": bob} {
		if cals := listOf(b.do("GET", calPath, nil), "calendars"); len(cals) != 0 {
			t.Fatalf("%s sees %v", name, cals)
		}
		r := eventsIn(t, b, "&calendars="+calID)
		if len(listOf(r, "events")) != 0 || strings.Contains(string(r.raw), "Geheimtermin") || strings.Contains(string(r.raw), calID) {
			t.Fatalf("%s sees the plugin calendar: %s", name, r.raw)
		}
		if r := b.do("POST", calPath+"/"+calID+"/events", map[string]any{"title": "x", "start": tomorrow().Format(time.RFC3339), "end": tomorrow().Add(time.Hour).Format(time.RFC3339)}); r.status != 404 {
			t.Fatalf("%s writes: %d %s", name, r.status, r.raw)
		}
	}
	r := eventsIn(t, admin, "")
	evs := listOf(r, "events")
	if len(evs) != 1 || evs[0]["title"] != "Geheimtermin" || evs[0]["editable"] != false || evs[0]["color"] != "#336699" {
		t.Fatalf("admin events %v", evs)
	}
	setCalAccess(t, admin, calID, userLevel(annaID, "edit"))
	if evs := listOf(eventsIn(t, anna, ""), "events"); len(evs) != 1 || evs[0]["editable"] != false {
		t.Fatalf("anna events %v", evs)
	}
	if evs := listOf(eventsIn(t, bob, ""), "events"); len(evs) != 0 {
		t.Fatalf("bob events %v", evs)
	}
	// Even with edit the calendar is read-only.
	cal := listOf(anna.do("GET", calPath, nil), "calendars")[0]
	if cal["level"] != "edit" || cal["writable"] != false {
		t.Fatalf("calendar %v", cal)
	}
	body := map[string]any{"title": "x", "start": tomorrow().Format(time.RFC3339), "end": tomorrow().Add(time.Hour).Format(time.RFC3339)}
	if r := anna.do("POST", calPath+"/"+calID+"/events", body); r.status != 409 || r.errCode() != CodeCalendarReadOnly {
		t.Fatalf("create: %d %s", r.status, r.raw)
	}
	if r := anna.do("DELETE", calPath+"/"+calID+"/events/e1", nil); r.status != 409 || r.errCode() != CodeCalendarReadOnly {
		t.Fatalf("delete: %d %s", r.status, r.raw)
	}
	// A failing plugin shows up as a sync error class, occurrences stay.
	e.prov.Do("tsrc", func(p *providertest.Plugin) { p.Down = true })
	if r := admin.do("POST", adminCalPath+"/sources/"+srcID+"/sync", nil); r.status != 502 || !strings.Contains(string(r.raw), "plugin_unavailable") {
		t.Fatalf("sync of a down plugin: %d %s", r.status, r.raw)
	}
	if evs := listOf(eventsIn(t, admin, ""), "events"); len(evs) != 1 {
		t.Fatalf("events of an unreachable plugin %v", evs)
	}
}

// A calendar the plugin reports as writable takes event writes over the
// normal calendar API (levels as for CalDAV), and plugin refusals map to
// the usual answers.
func TestPluginCalendarEventWrites(t *testing.T) {
	e := newEnv(t)
	e.providerPlugin()
	e.prov.Do("tsrc", func(p *providertest.Plugin) { p.Calendars[0].Writable = true })
	admin, _ := e.signedIn("admin", true)
	anna, annaID := e.signedIn("anna", false)
	_, calID := newPluginCalSource(t, admin)
	setCalAccess(t, admin, calID, userLevel(annaID, "view"))
	day := tomorrow()
	body := map[string]any{"title": " Treffen ", "location": "Café", "start": day.Format(time.RFC3339), "end": day.Add(time.Hour).Format(time.RFC3339)}

	if cal := listOf(admin.do("GET", calPath, nil), "calendars")[0]; cal["writable"] != true {
		t.Fatalf("calendar %v", cal)
	}
	if r := anna.do("POST", calPath+"/"+calID+"/events", body); r.status != 403 {
		t.Fatalf("viewer create: %d %s", r.status, r.raw)
	}
	r := admin.do("POST", calPath+"/"+calID+"/events", body)
	if r.status != 201 || r.body["uid"] == "" {
		t.Fatalf("create: %d %s", r.status, r.raw)
	}
	uid := r.body["uid"].(string)
	find := func() map[string]any {
		for _, ev := range listOf(eventsIn(t, admin, ""), "events") {
			if ev["uid"] == uid {
				return ev
			}
		}
		return nil
	}
	if ev := find(); ev == nil || ev["title"] != "Treffen" || ev["location"] != "Café" || ev["editable"] != true {
		t.Fatalf("created event %v", ev)
	}
	if r := admin.do("PATCH", calPath+"/"+calID+"/events/"+uid, map[string]any{"title": "Besprechung"}); r.status != 200 {
		t.Fatalf("patch: %d %s", r.status, r.raw)
	}
	if ev := find(); ev == nil || ev["title"] != "Besprechung" {
		t.Fatalf("patched event %v", ev)
	}
	e.prov.Do("tsrc", func(p *providertest.Plugin) { p.Fail["update_event"] = "conflict" })
	if r := admin.do("PATCH", calPath+"/"+calID+"/events/"+uid, map[string]any{"title": "x"}); r.status != 409 || r.errCode() != CodeCalendarConflict {
		t.Fatalf("conflict: %d %s", r.status, r.raw)
	}
	e.prov.Do("tsrc", func(p *providertest.Plugin) { delete(p.Fail, "update_event"); p.Fail["delete_event"] = "boom" })
	if r := admin.do("DELETE", calPath+"/"+calID+"/events/"+uid, nil); r.status != 502 || !strings.Contains(string(r.raw), "plugin_error") {
		t.Fatalf("failing plugin: %d %s", r.status, r.raw)
	}
	e.prov.Do("tsrc", func(p *providertest.Plugin) { delete(p.Fail, "delete_event") })
	if r := admin.do("DELETE", calPath+"/"+calID+"/events/"+uid, nil); r.status != 200 && r.status != 204 {
		t.Fatalf("delete: %d %s", r.status, r.raw)
	}
	if ev := find(); ev != nil {
		t.Fatalf("deleted event still listed: %v", ev)
	}
}

func TestPluginCalendarsChangedWSFiltered(t *testing.T) {
	e := newEnv(t)
	e.providerPlugin()
	admin, _ := e.signedIn("admin", true)
	anna, annaID := e.signedIn("anna", false)
	bob, _ := e.signedIn("bob", false)
	srcID, calID := newPluginCalSource(t, admin)
	setCalAccess(t, admin, calID, userLevel(annaID, "view"))
	aws, uws, bws := admin.ws(), anna.ws(), bob.ws()
	for i, w := range []*wsClient{aws, uws, bws} {
		w.subscribe(i + 1)
	}
	e.prov.Do("tsrc", func(p *providertest.Plugin) {
		p.Occs["c1"] = append(p.Occs["c1"], provider.Occurrence{Key: "e2", Title: "Neu", Start: time.Now().UTC().Add(48 * time.Hour).Format(time.RFC3339)})
	})
	if r := admin.do("POST", adminCalPath+"/sources/"+srcID+"/sync", nil); r.status != 200 {
		t.Fatalf("sync: %d %s", r.status, r.raw)
	}
	if ids := expectCalendarsChanged(t, aws); !slices.Equal(ids, []string{calID}) {
		t.Fatalf("admin ids %v", ids)
	}
	if ids := expectCalendarsChanged(t, uws); !slices.Equal(ids, []string{calID}) {
		t.Fatalf("anna ids %v", ids)
	}
	noCalendarsChanged(t, "bob", bws)
}

// audited reports whether an audit entry of the action for the target exists.
func (e *env) audited(action, kind, id string) bool {
	for _, a := range e.auditEntries() {
		if a.Action == action && a.TargetKind == kind && a.TargetID == id && a.Result == "ok" {
			return true
		}
	}
	return false
}
