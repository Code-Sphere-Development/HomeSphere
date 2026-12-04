package api

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	taskPath      = "/api/v1/tasks"
	adminTaskPath = "/api/v1/admin/tasks"
)

// newTaskList creates a list as admin and returns its id.
func newTaskList(t *testing.T, admin *browser, name string) string {
	t.Helper()
	r := admin.do("POST", adminTaskPath+"/lists", map[string]any{"name": name})
	if r.status != 201 {
		t.Fatalf("create list %s: %d %s", name, r.status, r.raw)
	}
	return r.body["id"].(string)
}

// setTaskAccess replaces a list's access list as admin.
func setTaskAccess(t *testing.T, admin *browser, listID string, entries ...map[string]any) {
	t.Helper()
	if entries == nil {
		entries = []map[string]any{}
	}
	if r := admin.do("PUT", adminTaskPath+"/lists/"+listID+"/access", entries); r.status != 200 {
		t.Fatalf("access %s: %d %s", listID, r.status, r.raw)
	}
}

func userLevel(userID, level string) map[string]any {
	return map[string]any{"user_id": userID, "level": level}
}

// newTask creates a task through b and returns its body.
func newTask(t *testing.T, b *browser, listID string, body map[string]any) map[string]any {
	t.Helper()
	r := b.do("POST", taskPath+"/lists/"+listID+"/tasks", body)
	if r.status != 201 {
		t.Fatalf("create task: %d %s", r.status, r.raw)
	}
	return r.body
}

func weeklyRule(today time.Time) map[string]any {
	wd := []string{"su", "mo", "tu", "we", "th", "fr", "sa"}[today.Weekday()]
	return map[string]any{"freq": "weekly", "interval": 1, "weekdays": []string{wd}, "mode": "fixed"}
}

func TestTaskAPIHidesForeignLists(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	anna, annaID := e.signedIn("anna", false)
	mine := newTaskList(t, admin, "Küche")
	foreign := newTaskList(t, admin, "Bad")
	setTaskAccess(t, admin, mine, userLevel(annaID, "edit"))
	today := e.tasks.Today().String()
	rule := weeklyRule(time.Now())
	newTask(t, admin, mine, map[string]any{"title": "Spülen", "due_date": today, "recurrence": rule})
	ft := newTask(t, admin, foreign, map[string]any{"title": "Putzen", "due_date": today, "recurrence": rule})
	ftID := ft["id"].(string)

	lists := listOf(anna.do("GET", taskPath+"/lists", nil), "lists")
	if len(lists) != 1 || lists[0]["id"] != mine || lists[0]["level"] != "edit" || lists[0]["open_count"] != float64(1) {
		t.Fatalf("lists %v", lists)
	}
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"GET", taskPath + "/lists/" + foreign, nil},
		{"GET", taskPath + "/lists/" + foreign + "?include=done", nil},
		{"POST", taskPath + "/lists/" + foreign + "/tasks", map[string]any{"title": "x"}},
		{"PATCH", taskPath + "/" + ftID, map[string]any{"title": "x"}},
		{"DELETE", taskPath + "/" + ftID, nil},
		{"POST", taskPath + "/" + ftID + "/complete", map[string]any{"expected_due": today}},
		{"POST", taskPath + "/" + ftID + "/undo", nil},
		{"POST", taskPath + "/" + ftID + "/reopen", nil},
		{"GET", taskPath + "/" + ftID + "/history", nil},
		{"GET", taskPath + "/lists/nope", nil},
		{"PATCH", taskPath + "/nope", map[string]any{"title": "x"}},
	} {
		if r := anna.do(c.method, c.path, c.body); r.status != 404 || r.errCode() != CodeNotFound {
			t.Errorf("%s %s: %d %s", c.method, c.path, r.status, r.raw)
		}
	}
	// The week view leaves the foreign list out.
	r := anna.do("GET", taskPath+"/week?lists="+mine+","+foreign, nil)
	if r.status != 200 {
		t.Fatalf("week: %d %s", r.status, r.raw)
	}
	rows := listOf(r, "rows")
	if len(rows) != 1 || rows[0]["list_id"] != mine {
		t.Fatalf("week rows %v", rows)
	}
	if strings.Contains(string(r.raw), foreign) || strings.Contains(string(r.raw), ftID) {
		t.Fatalf("week reveals the foreign list: %s", r.raw)
	}
	if days, _ := r.body["days"].([]any); len(days) != 7 {
		t.Fatalf("days %v", r.body["days"])
	}
	// The foreign task is untouched.
	got, err := e.tasks.GetTask(t.Context(), ftID)
	if err != nil || got.Title != "Putzen" || got.DueDate != today {
		t.Fatalf("foreign task %+v %v", got, err)
	}
	// The admin endpoints are for administrators.
	if r := anna.do("GET", adminTaskPath+"/lists", nil); r.status != 403 {
		t.Fatalf("admin lists as user: %d", r.status)
	}
	// Anonymous callers get nothing.
	if r := e.browser().do("GET", taskPath+"/lists", nil); r.status != 401 {
		t.Fatalf("anonymous: %d", r.status)
	}
}

func TestTaskAPILevels(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	viewer, viewerID := e.signedIn("viewer", false)
	ticker, tickerID := e.signedIn("ticker", false)
	editor, editorID := e.signedIn("editor", false)
	list := newTaskList(t, admin, "Haushalt")
	setTaskAccess(t, admin, list, userLevel(viewerID, "view"), userLevel(tickerID, "complete"), userLevel(editorID, "edit"))
	task := newTask(t, admin, list, map[string]any{"title": "Müll"})
	id := task["id"].(string)

	// view: reads, cannot complete.
	if r := viewer.do("GET", taskPath+"/lists/"+list, nil); r.status != 200 || len(listOf(r, "tasks")) != 1 {
		t.Fatalf("viewer get: %d %s", r.status, r.raw)
	}
	if r := viewer.do("GET", taskPath+"/"+id+"/history", nil); r.status != 200 {
		t.Fatalf("viewer history: %d %s", r.status, r.raw)
	}
	if r := viewer.do("POST", taskPath+"/"+id+"/complete", map[string]any{"expected_due": ""}); r.status != 403 || r.errCode() != CodeForbidden {
		t.Fatalf("viewer complete: %d %s", r.status, r.raw)
	}
	// complete: ticks, reopens and undoes, cannot edit.
	r := ticker.do("POST", taskPath+"/"+id+"/complete", map[string]any{"expected_due": ""})
	if r.status != 200 || r.body["done_at"] == nil || r.body["done_by"] != tickerID || r.body["last_done_by"] != tickerID {
		t.Fatalf("ticker complete: %d %s", r.status, r.raw)
	}
	if r := ticker.do("POST", taskPath+"/"+id+"/reopen", nil); r.status != 200 || r.body["done_at"] != nil {
		t.Fatalf("ticker reopen: %d %s", r.status, r.raw)
	}
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"PATCH", taskPath + "/" + id, map[string]any{"title": "x"}},
		{"DELETE", taskPath + "/" + id, nil},
		{"POST", taskPath + "/lists/" + list + "/tasks", map[string]any{"title": "x"}},
	} {
		for name, b := range map[string]*browser{"viewer": viewer, "ticker": ticker} {
			if r := b.do(c.method, c.path, c.body); r.status != 403 || r.errCode() != CodeForbidden {
				t.Errorf("%s %s %s: %d %s", name, c.method, c.path, r.status, r.raw)
			}
		}
	}
	// edit: creates, changes, deletes.
	created := newTask(t, editor, list, map[string]any{"title": " Fenster ", "notes": "innen"})
	if created["title"] != "Fenster" || created["recurring"] != false || created["recurrence"] != nil {
		t.Fatalf("created %v", created)
	}
	cid := created["id"].(string)
	today := e.tasks.Today().String()
	r = editor.do("PATCH", taskPath+"/"+cid, map[string]any{"due_date": today, "recurrence": weeklyRule(time.Now())})
	if r.status != 200 || r.body["recurring"] != true || r.body["due_date"] != today || r.body["notes"] != "innen" {
		t.Fatalf("patch: %d %s", r.status, r.raw)
	}
	if r := editor.do("PATCH", taskPath+"/"+cid, map[string]any{"recurrence": nil}); r.status != 200 || r.body["recurring"] != false {
		t.Fatalf("patch clear rule: %d %s", r.status, r.raw)
	}
	if r := editor.do("PATCH", taskPath+"/"+cid, map[string]any{"title": ""}); r.status != 400 || r.errCode() != CodeInvalidInput ||
		!strings.Contains(string(r.raw), "invalid: title") {
		t.Fatalf("patch invalid: %d %s", r.status, r.raw)
	}
	if r := editor.do("PATCH", taskPath+"/"+cid, map[string]any{"recurrence": map[string]any{"freq": "weekly", "interval": 0, "mode": "fixed"}}); r.status != 400 ||
		!strings.Contains(string(r.raw), "invalid: recurrence.interval") {
		t.Fatalf("patch invalid rule: %d %s", r.status, r.raw)
	}
	if r := editor.do("DELETE", taskPath+"/"+cid, nil); r.status != 204 {
		t.Fatalf("delete: %d %s", r.status, r.raw)
	}
	if r := editor.do("PATCH", taskPath+"/"+cid, map[string]any{"title": "x"}); r.status != 404 {
		t.Fatalf("deleted task: %d", r.status)
	}
}

func TestCompleteRequiresExpectedDue(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	list := newTaskList(t, admin, "Putzplan")
	today := e.tasks.Today()
	task := newTask(t, admin, list, map[string]any{"title": "Flur", "due_date": today.String(), "recurrence": weeklyRule(time.Now())})
	id := task["id"].(string)
	if task["overdue"] != false || task["recurring"] != true || task["last_done_at"] != nil {
		t.Fatalf("task %v", task)
	}
	complete := func(body any) result { return admin.do("POST", taskPath+"/"+id+"/complete", body) }
	if r := complete(map[string]any{}); r.status != 400 || r.errCode() != CodeInvalidInput || !strings.Contains(string(r.raw), "expected_due") {
		t.Fatalf("no expected_due: %d %s", r.status, r.raw)
	}
	if r := complete(map[string]any{"expected_due": today.AddDays(-1).String()}); r.status != 409 || r.errCode() != CodeAlreadyDone {
		t.Fatalf("wrong expected_due: %d %s", r.status, r.raw)
	}
	r := complete(map[string]any{"expected_due": today.String()})
	if r.status != 200 || r.body["due_date"] != today.AddDays(7).String() || r.body["last_done_at"] == nil {
		t.Fatalf("complete: %d %s", r.status, r.raw)
	}
	// A second tick of the same due date (another user, a double click).
	if r := complete(map[string]any{"expected_due": today.String()}); r.status != 409 || r.errCode() != CodeAlreadyDone {
		t.Fatalf("again: %d %s", r.status, r.raw)
	}
	h := listOf(admin.do("GET", taskPath+"/"+id+"/history", nil), "history")
	if len(h) != 1 || h[0]["due_date"] != today.String() || h[0]["skipped"] != false {
		t.Fatalf("history %v", h)
	}
	if r := admin.do("POST", taskPath+"/"+id+"/undo", nil); r.status != 200 || r.body["due_date"] != today.String() {
		t.Fatalf("undo: %d %s", r.status, r.raw)
	}
	if r := admin.do("POST", taskPath+"/"+id+"/undo", nil); r.status != 409 || r.errCode() != CodeUndoExpired {
		t.Fatalf("undo again: %d %s", r.status, r.raw)
	}
	// A recurring task cannot be reopened.
	if r := admin.do("POST", taskPath+"/"+id+"/reopen", nil); r.status != 400 || r.errCode() != CodeInvalidInput {
		t.Fatalf("reopen recurring: %d %s", r.status, r.raw)
	}
}

func TestAdminListsAndAccess(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	anna, annaID := e.signedIn("anna", false)
	ctx := t.Context()
	role, err := e.ids.CreateRole(ctx, "Familie", false)
	if err != nil {
		t.Fatal(err)
	}

	r := admin.do("POST", adminTaskPath+"/lists", map[string]any{"name": "zimmer 10"})
	if r.status != 201 || r.body["notify_due"] != true || r.body["notify_overdue_time"] != "18:00" ||
		r.body["icon"] != "mdi:format-list-checks" || r.body["level"] != "edit" {
		t.Fatalf("create: %d %s", r.status, r.raw)
	}
	z10 := r.body["id"].(string)
	r = admin.do("POST", adminTaskPath+"/lists", map[string]any{"name": "Zimmer 9", "notify_due": false, "notify_overdue_time": "19:30"})
	if r.status != 201 || r.body["notify_due"] != false || r.body["notify_overdue_time"] != "19:30" {
		t.Fatalf("create without due reminders: %d %s", r.status, r.raw)
	}
	z9 := r.body["id"].(string)
	r = admin.do("POST", adminTaskPath+"/lists", map[string]any{"name": "Zimmer 8", "notify_overdue_time": ""})
	if r.status != 201 || r.body["notify_overdue_time"] != "" {
		t.Fatalf("create without overdue digest: %d %s", r.status, r.raw)
	}
	if r := admin.do("DELETE", adminTaskPath+"/lists/"+r.body["id"].(string), nil); r.status != 204 {
		t.Fatalf("delete: %d %s", r.status, r.raw)
	}
	if r := admin.do("POST", adminTaskPath+"/lists", map[string]any{"name": " "}); r.status != 400 || !strings.Contains(string(r.raw), "invalid: name") {
		t.Fatalf("invalid name: %d %s", r.status, r.raw)
	}
	if r := admin.do("POST", adminTaskPath+"/lists", map[string]any{"name": "x", "notify_overdue_time": "25:00"}); r.status != 400 ||
		!strings.Contains(string(r.raw), "invalid: notify_overdue_time") {
		t.Fatalf("invalid time: %d %s", r.status, r.raw)
	}
	r = admin.do("PATCH", adminTaskPath+"/lists/"+z9, map[string]any{"icon": "mdi:broom"})
	if r.status != 200 || r.body["icon"] != "mdi:broom" || r.body["name"] != "Zimmer 9" || r.body["notify_due"] != false {
		t.Fatalf("patch: %d %s", r.status, r.raw)
	}
	if r := admin.do("PATCH", adminTaskPath+"/lists/nope", map[string]any{"icon": "x"}); r.status != 404 {
		t.Fatalf("patch missing: %d", r.status)
	}

	// Access: replaced as a whole, user entries first.
	entries := []map[string]any{{"role_id": role.ID, "level": "view"}, userLevel(annaID, "complete")}
	r = admin.do("PUT", adminTaskPath+"/lists/"+z9+"/access", entries)
	if r.status != 200 {
		t.Fatalf("put access: %d %s", r.status, r.raw)
	}
	got := listOf(admin.do("GET", adminTaskPath+"/lists/"+z9+"/access", nil), "access")
	if len(got) != 2 || got[0]["user_id"] != annaID || got[0]["level"] != "complete" || got[1]["role_id"] != role.ID {
		t.Fatalf("access %v", got)
	}
	for _, bad := range []any{
		[]map[string]any{{"user_id": annaID, "level": "owner"}},
		[]map[string]any{{"user_id": annaID, "role_id": role.ID, "level": "view"}},
		[]map[string]any{{"user_id": "nobody", "level": "view"}},
		[]map[string]any{userLevel(annaID, "view"), userLevel(annaID, "edit")},
	} {
		if r := admin.do("PUT", adminTaskPath+"/lists/"+z9+"/access", bad); r.status != 400 || !strings.Contains(string(r.raw), "invalid: access") {
			t.Errorf("%v: %d %s", bad, r.status, r.raw)
		}
	}
	if got := listOf(admin.do("GET", adminTaskPath+"/lists/"+z9+"/access", nil), "access"); len(got) != 2 {
		t.Fatalf("access changed by a refused PUT: %v", got)
	}
	if r := admin.do("GET", adminTaskPath+"/lists/nope/access", nil); r.status != 404 {
		t.Fatalf("access of missing list: %d", r.status)
	}
	if l := listOf(anna.do("GET", taskPath+"/lists", nil), "lists"); len(l) != 1 || l[0]["id"] != z9 || l[0]["level"] != "complete" {
		t.Fatalf("anna's lists %v", l)
	}

	// The admin list: by name (natural), with counts and access.
	yesterday := e.tasks.Today().AddDays(-1).String()
	newTask(t, admin, z10, map[string]any{"title": "a", "due_date": yesterday})
	newTask(t, admin, z10, map[string]any{"title": "b"})
	all := listOf(admin.do("GET", adminTaskPath+"/lists", nil), "lists")
	if len(all) != 2 || all[0]["id"] != z9 || all[1]["id"] != z10 {
		t.Fatalf("order %v", all)
	}
	if all[1]["open_count"] != float64(2) || all[1]["overdue_count"] != float64(1) || len(all[0]["access"].([]any)) != 2 ||
		len(all[1]["access"].([]any)) != 0 {
		t.Fatalf("admin lists %v", all)
	}

	if r := admin.do("DELETE", adminTaskPath+"/lists/"+z9, nil); r.status != 204 {
		t.Fatalf("delete: %d %s", r.status, r.raw)
	}
	if r := admin.do("DELETE", adminTaskPath+"/lists/"+z9, nil); r.status != 404 {
		t.Fatalf("delete again: %d", r.status)
	}
	if r := anna.do("GET", taskPath+"/lists/"+z9, nil); r.status != 404 {
		t.Fatalf("deleted list: %d", r.status)
	}
	for _, c := range []struct{ method, path string }{
		{"POST", adminTaskPath + "/lists"}, {"PATCH", adminTaskPath + "/lists/" + z10}, {"DELETE", adminTaskPath + "/lists/" + z10},
		{"GET", adminTaskPath + "/lists/" + z10 + "/access"}, {"PUT", adminTaskPath + "/lists/" + z10 + "/access"},
	} {
		if r := anna.do(c.method, c.path, map[string]any{}); r.status != 403 {
			t.Errorf("anna %s %s: %d", c.method, c.path, r.status)
		}
	}
}

// expectTasksChanged reads until a tasks_changed message arrives and
// returns its list ids.
func expectTasksChanged(t *testing.T, w *wsClient) []string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		m, err := w.read(time.Until(deadline))
		if err != nil {
			t.Fatalf("waiting for tasks_changed: %v", err)
		}
		if m["type"] != "tasks_changed" {
			continue
		}
		if len(m) != 2 {
			t.Fatalf("tasks_changed carries more than list ids: %v", m)
		}
		var ids []string
		for _, id := range m["list_ids"].([]any) {
			ids = append(ids, id.(string))
		}
		return ids
	}
}

func noTasksChanged(t *testing.T, name string, w *wsClient) {
	t.Helper()
	for _, m := range w.collect(300 * time.Millisecond) {
		if m["type"] == "tasks_changed" {
			t.Fatalf("%s got %v", name, m)
		}
	}
}

func TestTasksChangedFiltered(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	anna, annaID := e.signedIn("anna", false)
	bob, _ := e.signedIn("bob", false)
	shared := newTaskList(t, admin, "Küche")
	secret := newTaskList(t, admin, "Geheim")
	setTaskAccess(t, admin, shared, userLevel(annaID, "view"))

	aws, uws, bws := admin.ws(), anna.ws(), bob.ws()
	for i, w := range []*wsClient{aws, uws, bws} {
		w.subscribe(i + 1)
	}

	task := newTask(t, admin, shared, map[string]any{"title": "Spülen"})
	if ids := expectTasksChanged(t, aws); !slices.Equal(ids, []string{shared}) {
		t.Fatalf("admin ids %v", ids)
	}
	if ids := expectTasksChanged(t, uws); !slices.Equal(ids, []string{shared}) {
		t.Fatalf("anna ids %v", ids)
	}
	// A change of a list anna cannot see reaches the admin only.
	newTask(t, admin, secret, map[string]any{"title": "Tresor"})
	if ids := expectTasksChanged(t, aws); !slices.Equal(ids, []string{secret}) {
		t.Fatalf("admin ids %v", ids)
	}
	// Several lists: anna is told only of the one she sees.
	e.announceTasksForTest([]string{secret, shared})
	if ids := expectTasksChanged(t, aws); !slices.Equal(ids, []string{secret, shared}) {
		t.Fatalf("admin ids %v", ids)
	}
	if ids := expectTasksChanged(t, uws); !slices.Equal(ids, []string{shared}) {
		t.Fatalf("anna ids %v", ids)
	}
	// Losing access is announced to the one who lost it.
	setTaskAccess(t, admin, shared)
	expectTasksChanged(t, aws)
	if ids := expectTasksChanged(t, uws); !slices.Equal(ids, []string{shared}) {
		t.Fatalf("anna ids after losing access %v", ids)
	}
	if r := admin.do("PATCH", taskPath+"/"+task["id"].(string), map[string]any{"title": "Abwasch"}); r.status != 200 {
		t.Fatalf("patch: %d %s", r.status, r.raw)
	}
	expectTasksChanged(t, aws)
	noTasksChanged(t, "anna without access", uws)
	noTasksChanged(t, "bob", bws)

	// Deleting a list tells those who could see it.
	uws2 := anna.ws()
	uws2.subscribe(9)
	setTaskAccess(t, admin, secret, userLevel(annaID, "view"))
	expectTasksChanged(t, uws2)
	if r := admin.do("DELETE", adminTaskPath+"/lists/"+secret, nil); r.status != 204 {
		t.Fatalf("delete: %d", r.status)
	}
	if ids := expectTasksChanged(t, uws2); !slices.Equal(ids, []string{secret}) {
		t.Fatalf("anna ids after delete %v", ids)
	}
}

// announceTasksForTest publishes tasks_changed for several lists, as a
// change spanning lists (automations) would.
func (e *env) announceTasksForTest(listIDs []string) {
	(&server{deps: Deps{Bus: e.bus}}).announceTasks(listIDs, nil)
}

func TestTaskAudit(t *testing.T) {
	e := newEnv(t)
	admin, adminID := e.signedIn("admin", true)
	list := newTaskList(t, admin, "Garten")
	if r := admin.do("PATCH", adminTaskPath+"/lists/"+list, map[string]any{"name": "Garten hinten"}); r.status != 200 {
		t.Fatalf("patch list: %d", r.status)
	}
	setTaskAccess(t, admin, list, userLevel(adminID, "edit"))
	task := newTask(t, admin, list, map[string]any{"title": "Rasen mähen", "notes": "geheime Notiz"})
	id := task["id"].(string)
	steps := []struct {
		method, path string
		body         any
	}{
		{"PATCH", taskPath + "/" + id, map[string]any{"title": "Rasen"}},
		{"POST", taskPath + "/" + id + "/complete", map[string]any{"expected_due": ""}},
		{"POST", taskPath + "/" + id + "/undo", nil},
		{"DELETE", taskPath + "/" + id, nil},
		{"DELETE", adminTaskPath + "/lists/" + list, nil},
	}
	for _, s := range steps {
		if r := admin.do(s.method, s.path, s.body); r.status >= 300 {
			t.Fatalf("%s %s: %d %s", s.method, s.path, r.status, r.raw)
		}
	}
	want := []string{"task_list.create", "task_list.update", "task_list.access", "task.create", "task.update",
		"task.complete", "task.undo", "task.delete", "task_list.delete"}
	var got []string
	for _, a := range slices.Backward(e.auditEntries()) {
		if !strings.HasPrefix(a.Action, "task") {
			continue
		}
		got = append(got, a.Action)
		raw, _ := json.Marshal(a.Details)
		for _, secret := range []string{"Garten", "Rasen", "geheime"} {
			if strings.Contains(string(raw), secret) || strings.Contains(a.TargetName, secret) {
				t.Errorf("%s carries %q: %s", a.Action, secret, raw)
			}
		}
		wantKind, wantID := "task", id
		if strings.HasPrefix(a.Action, "task_list.") {
			wantKind, wantID = "task_list", list
		}
		if a.TargetKind != wantKind || a.TargetID != wantID || a.ActorID != adminID || a.Result != "ok" {
			t.Errorf("%s: %+v", a.Action, a)
		}
		// Rights are security relevant, ticking is not.
		if a.SecurityRelevant != strings.HasPrefix(a.Action, "task_list.") {
			t.Errorf("%s security relevant %v", a.Action, a.SecurityRelevant)
		}
		if wantKind == "task" && !strings.Contains(string(raw), list) {
			t.Errorf("%s without list id: %s", a.Action, raw)
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("actions %v, want %v", got, want)
	}
}

// TestTodoDashboardShowsOnlyOwnLists: the Aufgaben dashboard is generated
// from the viewer's lists; a foreign list (its id and name) never appears.
func TestTodoDashboardShowsOnlyOwnLists(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	anna, annaID := e.signedIn("anna", false)
	mine := newTaskList(t, admin, "Küche")
	foreign := newTaskList(t, admin, "Geheim")
	setTaskAccess(t, admin, mine, userLevel(annaID, "complete"))
	newTask(t, admin, mine, map[string]any{"title": "Spülen", "due_date": e.tasks.Today().String(), "recurrence": weeklyRule(time.Now())})
	newTask(t, admin, foreign, map[string]any{"title": "x", "due_date": e.tasks.Today().String(), "recurrence": weeklyRule(time.Now())})
	id, slug := newDash(t, admin, "", map[string]any{"template": "todo"})
	allow(t, admin, id, annaID)

	r := anna.do("GET", "/api/v1/dashboards/"+slug+"?form_factor=desktop", nil)
	if r.status != 200 {
		t.Fatalf("dashboard: %d %s", r.status, r.raw)
	}
	if strings.Contains(string(r.raw), foreign) || strings.Contains(string(r.raw), "Geheim") {
		t.Fatalf("foreign list leaked: %s", r.raw)
	}
	var out struct {
		Layout struct {
			Tabs []struct {
				Sections []struct {
					Title   string `json:"title"`
					Widgets []struct {
						Type   string         `json:"type"`
						Config map[string]any `json:"config"`
					} `json:"widgets"`
				} `json:"sections"`
			} `json:"tabs"`
		} `json:"layout"`
	}
	if err := json.Unmarshal(r.raw, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Layout.Tabs) != 1 {
		t.Fatalf("layout %s", r.raw)
	}
	s := out.Layout.Tabs[0].Sections
	if len(s) != 2 || s[0].Widgets[0].Type != "chore_week" || s[1].Title != "" || s[1].Widgets[0].Type != "task_list" ||
		s[1].Widgets[0].Config["all_lists"] != true || s[1].Widgets[0].Config["list_id"] != nil {
		t.Fatalf("layout %s", r.raw)
	}
	// The admin sees both lists.
	r = admin.do("GET", "/api/v1/dashboards/"+slug+"?form_factor=desktop", nil)
	if !strings.Contains(string(r.raw), foreign) {
		t.Fatalf("admin layout %s", r.raw)
	}
	// It cannot be converted: a stored copy would carry the admin's lists to everyone.
	if r := admin.do("POST", "/api/v1/admin/dashboards/"+id+"/convert", nil); r.status != 400 || r.errCode() != "not_convertible" {
		t.Fatalf("convert: %d %s", r.status, r.raw)
	}
}

// TestTaskUsers: least privilege. An editor of a list gets all users
// (anyone may be assigned); a view-only user only those the tasks of their
// lists name; a user without lists none. Views carry the names they need.
func TestTaskUsers(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	anna, annaID := e.signedIn("anna", false)
	vera, veraID := e.signedIn("vera", false)
	bob, _ := e.signedIn("bob", false)
	ids := map[string]string{}
	for _, n := range []string{"Zoe", "Ben", "Carl"} {
		ids[n] = e.user(n, pw, false).ID
	}
	l := newTaskList(t, admin, "Küche")
	setTaskAccess(t, admin, l, userLevel(annaID, "edit"), userLevel(veraID, "view"))
	today := e.tasks.Today().String()
	newTask(t, admin, l, map[string]any{"title": "Spülen", "due_date": today, "assignee_id": ids["Zoe"],
		"recurrence": weeklyRule(time.Now()), "rotation": []string{ids["Zoe"], ids["Ben"]}})

	names := func(b *browser) []string {
		var out []string
		for _, p := range listOf(b.do("GET", taskPath+"/users", nil), "users") {
			if _, ok := p["username"]; ok {
				t.Fatalf("only id and name: %v", p)
			}
			out = append(out, p["name"].(string))
		}
		return out
	}
	if got := names(anna); !slices.IsSortedFunc(got, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) }) || !slices.Contains(got, "Ben") || !slices.Contains(got, "Carl") ||
		!slices.Contains(got, "Zoe") || !slices.Contains(got, "vera") {
		t.Fatalf("editor (all users, by name): %v", got)
	}
	if got := names(vera); !slices.Equal(got, []string{"Ben", "Zoe"}) { // Carl is named nowhere
		t.Fatalf("view-only: %v", got)
	}
	if got := names(bob); len(got) != 0 {
		t.Fatalf("no lists: %v", got)
	}
	// The list and week views carry the names (and the platform's today).
	r := vera.do("GET", taskPath+"/lists/"+l, nil)
	ts := listOf(r, "tasks")
	if len(ts) != 1 || ts[0]["assignee_name"] != "Zoe" || r.body["today"] != today || r.body["next_day_at"] == nil {
		t.Fatalf("list view %s", r.raw)
	}
	r = vera.do("GET", taskPath+"/week?lists="+l, nil)
	if r.status != 200 || r.body["today"] != today || !strings.Contains(string(r.raw), `"person_name":"Zoe"`) {
		t.Fatalf("week view %s", r.raw)
	}
}

// A PATCH based on the version before a completion is 409 conflict and
// leaves the advanced due date alone.
func TestPatchTaskExpectedUpdatedAt(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	list := newTaskList(t, admin, "Putzplan")
	today := e.tasks.Today()
	task := newTask(t, admin, list, map[string]any{"title": "Flur", "due_date": today.String(), "recurrence": weeklyRule(time.Now())})
	id, stale := task["id"].(string), task["updated_at"]
	if stale == nil || stale == "" {
		t.Fatalf("no updated_at: %v", task)
	}
	r := admin.do("POST", taskPath+"/"+id+"/complete", map[string]any{"expected_due": today.String()})
	if r.status != 200 {
		t.Fatalf("complete: %d %s", r.status, r.raw)
	}
	fresh := r.body["updated_at"]
	r = admin.do("PATCH", taskPath+"/"+id, map[string]any{"expected_updated_at": stale, "title": "Flur wischen"})
	if r.status != 409 || r.errCode() != CodeConflict {
		t.Fatalf("stale patch: %d %s", r.status, r.raw)
	}
	r = admin.do("GET", taskPath+"/lists/"+list, nil)
	if got := listOf(r, "tasks"); len(got) != 1 || got[0]["due_date"] != today.AddDays(7).String() || got[0]["title"] != "Flur" {
		t.Fatalf("after stale patch: %v", got)
	}
	r = admin.do("PATCH", taskPath+"/"+id, map[string]any{"expected_updated_at": fresh, "title": "Flur wischen"})
	if r.status != 200 || r.body["title"] != "Flur wischen" || r.body["due_date"] != today.AddDays(7).String() {
		t.Fatalf("current patch: %d %s", r.status, r.raw)
	}
	// Without expected_updated_at the edit is applied as before.
	if r := admin.do("PATCH", taskPath+"/"+id, map[string]any{"notes": "x"}); r.status != 200 {
		t.Fatalf("unchecked patch: %d %s", r.status, r.raw)
	}
}

func TestTaskWeekStartBounded(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	if r := admin.do("GET", taskPath+"/week?start=9999-01-01", nil); r.status != 400 || r.errCode() != CodeInvalidInput ||
		!strings.Contains(string(r.raw), "invalid: start") {
		t.Fatalf("far start: %d %s", r.status, r.raw)
	}
	if r := admin.do("GET", taskPath+"/week?start="+e.tasks.Today().AddDays(7).String(), nil); r.status != 200 {
		t.Fatalf("next week: %d %s", r.status, r.raw)
	}
}

// An import changes task views of any list: tasks_changed reaches who can
// see the lists, nobody else.
func TestImportAnnouncesTasks(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	anna, annaID := e.signedIn("anna", false)
	bob, _ := e.signedIn("bob", false)
	list := newTaskList(t, admin, "Küche")
	setTaskAccess(t, admin, list, userLevel(annaID, "view"))
	zoe := e.user("Zoe", pw, false).ID
	newTask(t, admin, list, map[string]any{"title": "Spülen", "assignee_id": zoe})

	dry := anna.ws()
	dry.subscribe(1)
	r := admin.do("GET", "/api/v1/admin/export", nil)
	if r.status != 200 {
		t.Fatalf("export: %d", r.status)
	}
	export := r.raw
	if r = admin.doRaw("POST", "/api/v1/admin/import?dry_run=true", "application/zip", export); r.status != 200 {
		t.Fatalf("dry run: %d %s", r.status, r.raw)
	}
	// (Reading with a timeout ends the connection: fresh ones below.)
	noTasksChanged(t, "anna after a dry run", dry)

	uws, bws := anna.ws(), bob.ws()
	uws.subscribe(2)
	bws.subscribe(3)
	if r = admin.doRaw("POST", "/api/v1/admin/import", "application/zip", export); r.status != 200 {
		t.Fatalf("import: %d %s", r.status, r.raw)
	}
	if ids := expectTasksChanged(t, uws); !slices.Equal(ids, []string{list}) {
		t.Fatalf("anna ids after import %v", ids)
	}
	noTasksChanged(t, "bob", bws)
}

// TestAllTasksCombinedView: the combined endpoint lists the tasks of every
// visible list in the standard order and leaks nothing of foreign lists,
// neither through the lists parameter nor through the answer.
func TestAllTasksCombinedView(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	anna, annaID := e.signedIn("anna", false)
	kitchen := newTaskList(t, admin, "Küche")
	bath := newTaskList(t, admin, "Bad")
	secret := newTaskList(t, admin, "Geheim")
	setTaskAccess(t, admin, kitchen, userLevel(annaID, "edit"))
	setTaskAccess(t, admin, bath, userLevel(annaID, "view"))
	today := e.tasks.Today()
	yesterday := today.AddDays(-1).String()
	tomorrow := today.AddDays(1).String()
	newTask(t, admin, kitchen, map[string]any{"title": "Zeta", "due_date": tomorrow})
	newTask(t, admin, kitchen, map[string]any{"title": "Ohne Datum"})
	newTask(t, admin, bath, map[string]any{"title": "Fenster", "due_date": yesterday})
	newTask(t, admin, bath, map[string]any{"title": "Alpha", "due_date": tomorrow})
	hidden := newTask(t, admin, secret, map[string]any{"title": "Streng geheim", "due_date": yesterday})

	r := anna.do("GET", taskPath+"/all", nil)
	if r.status != 200 {
		t.Fatalf("all: %d %s", r.status, r.raw)
	}
	var titles []string
	for _, tk := range listOf(r, "tasks") {
		titles = append(titles, tk["title"].(string))
	}
	// Overdue first, then by due date, undated last; ties by title.
	if want := []string{"Fenster", "Alpha", "Zeta", "Ohne Datum"}; !slices.Equal(titles, want) {
		t.Fatalf("order %v, want %v", titles, want)
	}
	lists := listOf(r, "lists")
	if len(lists) != 2 || lists[0]["name"] != "Bad" || lists[1]["name"] != "Küche" || lists[0]["level"] != "view" || lists[1]["level"] != "edit" {
		t.Fatalf("lists %v", lists)
	}
	for _, leak := range []string{secret, hidden["id"].(string), "Geheim"} {
		if strings.Contains(string(r.raw), leak) {
			t.Fatalf("combined view leaks %q: %s", leak, r.raw)
		}
	}
	if r.body["today"] != today.String() {
		t.Fatalf("today %v", r.body["today"])
	}

	// Narrowing by lists: foreign and unknown ids are ignored, not refused.
	r = anna.do("GET", taskPath+"/all?lists="+bath+","+secret+",nope", nil)
	if r.status != 200 || len(listOf(r, "tasks")) != 2 || len(listOf(r, "lists")) != 1 || strings.Contains(string(r.raw), secret) {
		t.Fatalf("narrowed: %d %s", r.status, r.raw)
	}
	r = anna.do("GET", taskPath+"/all?lists="+secret, nil)
	if r.status != 200 || len(listOf(r, "tasks")) != 0 || len(listOf(r, "lists")) != 0 {
		t.Fatalf("only foreign: %d %s", r.status, r.raw)
	}

	// The administrator sees all three lists.
	r = admin.do("GET", taskPath+"/all", nil)
	if len(listOf(r, "lists")) != 3 || len(listOf(r, "tasks")) != 5 {
		t.Fatalf("admin: %s", r.raw)
	}
	// Completed one-off tasks only come with include=done.
	one := newTask(t, admin, kitchen, map[string]any{"title": "Einmalig"})
	if r := admin.do("POST", taskPath+"/"+one["id"].(string)+"/complete", map[string]any{"expected_due": ""}); r.status != 200 {
		t.Fatalf("complete: %d %s", r.status, r.raw)
	}
	if r := admin.do("GET", taskPath+"/all", nil); strings.Contains(string(r.raw), "Einmalig") {
		t.Fatalf("done task without include: %s", r.raw)
	}
	r = admin.do("GET", taskPath+"/all?include=done", nil)
	got := listOf(r, "tasks")
	if len(got) != 6 || got[len(got)-1]["title"] != "Einmalig" {
		t.Fatalf("include=done: %s", r.raw)
	}
	// Anonymous callers get nothing.
	if r := e.browser().do("GET", taskPath+"/all", nil); r.status != 401 {
		t.Fatalf("anonymous: %d", r.status)
	}
}

// The name and e-mail a source sent as assignee are only shown to callers who
// can edit the list; everyone else gets the needs_assignment flag alone.
func TestTaskAssignDetailsOnlyForEditors(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	ed, edID := e.signedIn("edith", false)
	viewer, viewID := e.signedIn("vera", false)
	list := newTaskList(t, admin, "Küche")
	setTaskAccess(t, admin, list, userLevel(edID, "edit"), userLevel(viewID, "view"))
	tk := newTask(t, admin, list, map[string]any{"title": "Spülen"})
	id := tk["id"].(string)
	if _, err := e.db.ExecContext(t.Context(), `UPDATE tasks SET needs_assignment = 1, assign_name = 'Dora', assign_email = 'dora@example.org' WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{taskPath + "/lists/" + list, taskPath + "/all"} {
		for _, c := range []struct {
			who  *browser
			full bool
		}{{admin, true}, {ed, true}, {viewer, false}} {
			r := c.who.do("GET", path, nil)
			ts := listOf(r, "tasks")
			if r.status != 200 || len(ts) != 1 {
				t.Fatalf("%s: %d %s", path, r.status, r.raw)
			}
			tv := ts[0]
			if tv["needs_assignment"] != true {
				t.Fatalf("%s: flag missing %v", path, tv)
			}
			if c.full != (tv["assign_name"] == "Dora" && tv["assign_email"] == "dora@example.org") {
				t.Fatalf("%s full=%v: %v", path, c.full, tv)
			}
			if !c.full && (tv["assign_name"] != "" || tv["assign_email"] != "") {
				t.Fatalf("%s leaks details: %v", path, tv)
			}
		}
	}
	if r := ed.do("PATCH", taskPath+"/"+id, map[string]any{"notes": "x"}); r.status != 200 || r.body["assign_email"] != "dora@example.org" {
		t.Fatalf("patch as editor: %d %s", r.status, r.raw)
	}
}
