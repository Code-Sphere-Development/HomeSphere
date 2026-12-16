package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"smarthome/internal/automations"
	"smarthome/internal/devices"
)

const autoPath = "/api/v1/admin/automations"

func eventRule(name, capID, actCap string) map[string]any {
	return map[string]any{"name": name, "kind": "event", "definition": map[string]any{
		"version":  1,
		"triggers": []any{map[string]any{"type": "event", "capability_id": capID, "events": []string{"pressed"}}},
		"actions":  []any{map[string]any{"type": "command", "capability_id": actCap, "name": "turn_on"}},
	}}
}

func TestAutomationsAdminOnly(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.adminBrowser("admin")
	e.user("anna", pw, false)
	anna := e.browser()
	anna.login("anna", pw)
	anon := e.browser()
	for _, c := range []struct{ method, path string }{
		{"GET", autoPath}, {"POST", autoPath}, {"GET", autoPath + "/x"}, {"PATCH", autoPath + "/x"},
		{"DELETE", autoPath + "/x"}, {"POST", autoPath + "/x/enable"}, {"POST", autoPath + "/x/disable"},
		{"GET", autoPath + "/x/traces"},
	} {
		var body any
		if c.method == "POST" || c.method == "PATCH" {
			body = map[string]any{}
		}
		if r := anna.do(c.method, c.path, body); r.status != http.StatusForbidden {
			t.Errorf("non-admin %s %s: %d", c.method, c.path, r.status)
		}
		if r := anon.do(c.method, c.path, body); r.status != http.StatusUnauthorized {
			t.Errorf("anonymous %s %s: %d", c.method, c.path, r.status)
		}
	}
	list, _ := admin.do("GET", autoPath, nil).body["automations"].([]any)
	if len(list) != 0 {
		t.Fatalf("unexpected rules: %v", list)
	}
}

func TestAutomationsCrudSortAndAudit(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.adminBrowser("admin")
	anna := e.user("anna", pw, false)
	_, caps := e.simDevice("Lampe", capOf("btn", "btn", devices.CapEvent), capOf("lamp", "lamp", devices.CapLight))

	r := admin.do("POST", autoPath, eventRule("Zimmer", caps["btn"], caps["lamp"]))
	if _, has := r.body["owner_user_id"]; has || r.status != http.StatusCreated || r.body["revision"] != float64(1) ||
		r.body["run_mode"] != "queued" || r.body["queue_limit"] != float64(10) || r.body["enabled"] != false {
		t.Fatalf("create: %d %s", r.status, r.raw)
	}
	id, _ := r.body["id"].(string)
	// Rules have no owner: the old field is accepted and ignored (an
	// existing user, an unknown one, an empty one), and never answered.
	for i, owner := range []any{anna.ID, "ghost", "", nil} {
		body := eventRule("Alpha", caps["btn"], caps["lamp"])
		body["owner_user_id"] = owner
		r := admin.do("POST", autoPath, body)
		if _, has := r.body["owner_user_id"]; has || r.status != http.StatusCreated {
			t.Fatalf("create with owner_user_id %v: %d %s", owner, r.status, r.raw)
		}
		if i > 0 { // keep one "Alpha" for the list below
			if d := admin.do("DELETE", autoPath+"/"+r.body["id"].(string), nil); d.status != http.StatusNoContent {
				t.Fatalf("delete: %d", d.status)
			}
		}
	}
	// Validation codes reach the client.
	bad := eventRule("Kaputt", "does-not-exist", caps["lamp"])
	if r := admin.do("POST", autoPath, bad); r.status != http.StatusBadRequest || r.errCode() != "unknown_ref" {
		t.Fatalf("unknown ref: %d %s", r.status, r.raw)
	}
	if r := admin.do("POST", autoPath, map[string]any{"name": "x", "kind": "event", "bogus": 1}); r.status != http.StatusBadRequest {
		t.Fatalf("unknown field: %d", r.status)
	}
	list, _ := admin.do("GET", autoPath, nil).body["automations"].([]any)
	if len(list) != 2 || list[0].(map[string]any)["name"] != "Alpha" || list[1].(map[string]any)["name"] != "Zimmer" {
		t.Fatalf("list sorted by name: %v", list)
	}
	if r := admin.do("GET", autoPath+"/"+id, nil); r.status != http.StatusOK || r.body["name"] != "Zimmer" {
		t.Fatalf("get: %d %s", r.status, r.raw)
	}
	if r := admin.do("GET", autoPath+"/ghost", nil); r.status != http.StatusNotFound {
		t.Fatalf("get missing: %d", r.status)
	}
	// Patch: needs the revision; the old owner field is ignored.
	if r := admin.do("PATCH", autoPath+"/"+id, map[string]any{"name": "Neu"}); r.status != http.StatusBadRequest {
		t.Fatalf("patch without revision: %d", r.status)
	}
	r = admin.do("PATCH", autoPath+"/"+id, map[string]any{"revision": 1, "name": "Neu", "owner_user_id": anna.ID})
	if _, has := r.body["owner_user_id"]; has || r.status != http.StatusOK || r.body["name"] != "Neu" || r.body["revision"] != float64(2) {
		t.Fatalf("patch: %d %s", r.status, r.raw)
	}
	// Enable and disable keep the revision.
	if r := admin.do("POST", autoPath+"/"+id+"/enable", nil); r.status != http.StatusOK || r.body["enabled"] != true || r.body["revision"] != float64(2) {
		t.Fatalf("enable: %d %s", r.status, r.raw)
	}
	if r := admin.do("POST", autoPath+"/"+id+"/disable", nil); r.status != http.StatusOK || r.body["enabled"] != false {
		t.Fatalf("disable: %d %s", r.status, r.raw)
	}
	if r := admin.do("POST", autoPath+"/ghost/enable", nil); r.status != http.StatusNotFound {
		t.Fatalf("enable missing: %d", r.status)
	}
	if r := admin.do("DELETE", autoPath+"/"+id, nil); r.status != http.StatusNoContent {
		t.Fatalf("delete: %d", r.status)
	}
	if r := admin.do("DELETE", autoPath+"/"+id, nil); r.status != http.StatusNotFound {
		t.Fatalf("delete again: %d", r.status)
	}
	seen := map[string]int{}
	for _, en := range e.auditEntries() {
		seen[en.Action]++
	}
	// (the loop over the old owner field made four more rules and deleted three.)
	for action, n := range map[string]int{"automation.create": 5, "automation.update": 1, "automation.enable": 1,
		"automation.disable": 1, "automation.delete": 4} {
		if seen[action] != n {
			t.Errorf("audit %s = %d, want %d (%v)", action, seen[action], n, seen)
		}
	}
}

func TestAutomationRevisionConflict(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.adminBrowser("admin")
	_, caps := e.simDevice("Lampe", capOf("btn", "btn", devices.CapEvent), capOf("lamp", "lamp", devices.CapLight))
	r := admin.do("POST", autoPath, eventRule("Regel", caps["btn"], caps["lamp"]))
	id, _ := r.body["id"].(string)
	if r := admin.do("PATCH", autoPath+"/"+id, map[string]any{"revision": 1, "description": "a"}); r.status != http.StatusOK {
		t.Fatalf("first save: %d %s", r.status, r.raw)
	}
	r = admin.do("PATCH", autoPath+"/"+id, map[string]any{"revision": 1, "description": "b"})
	if r.status != http.StatusConflict || r.errCode() != "automation_conflict" {
		t.Fatalf("stale save: %d %s", r.status, r.raw)
	}
	if got := admin.do("GET", autoPath+"/"+id, nil); got.body["description"] != "a" || got.body["revision"] != float64(2) {
		t.Fatalf("stale save changed the rule: %s", got.raw)
	}
}

func TestAutomationSecurityRules(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.adminBrowser("admin")
	_, caps := e.simDevice("Tür", capOf("btn", "btn", devices.CapEvent), capOf("lock", "lock", devices.CapLock))
	rule := eventRule("Tür auf", caps["btn"], caps["lock"])
	if r := admin.do("POST", autoPath, rule); r.status != http.StatusBadRequest || r.errCode() != "security_not_allowed" {
		t.Fatalf("lock without allow_security: %d %s", r.status, r.raw)
	}
	rule["allow_security"] = true
	if r := admin.do("POST", autoPath, rule); r.status != http.StatusCreated {
		t.Fatalf("lock with allow_security: %d %s", r.status, r.raw)
	}
	pin := true
	if err := e.devices.UpdateCapability(context.Background(), caps["lock"], devices.CapabilityPatch{RequirePIN: &pin}); err != nil {
		t.Fatal(err)
	}
	if r := admin.do("POST", autoPath, rule); r.status != http.StatusBadRequest || r.errCode() != "pin_protected" {
		t.Fatalf("PIN-protected: %d %s", r.status, r.raw)
	}
}

func TestAutomationTracesNewestFirst(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.adminBrowser("admin")
	_, caps := e.simDevice("Lampe", capOf("btn", "btn", devices.CapEvent), capOf("lamp", "lamp", devices.CapLight))
	r := admin.do("POST", autoPath, eventRule("Regel", caps["btn"], caps["lamp"]))
	id, _ := r.body["id"].(string)
	if r := admin.do("GET", autoPath+"/"+id+"/traces", nil); r.status != http.StatusOK || len(r.body["traces"].([]any)) != 0 {
		t.Fatalf("empty traces: %d %s", r.status, r.raw)
	}
	svc := automations.New(e.db, nil)
	base := time.Date(2026, 11, 21, 8, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		if _, err := svc.RecordTrace(context.Background(), automations.Trace{AutomationID: id, StartedAt: base.Add(time.Duration(i) * time.Hour), Result: "ok"}); err != nil {
			t.Fatal(err)
		}
	}
	r = admin.do("GET", autoPath+"/"+id+"/traces?limit=2", nil)
	list, _ := r.body["traces"].([]any)
	next, _ := r.body["next_cursor"].(string)
	if len(list) != 2 || next == "" || list[0].(map[string]any)["started_at"] != "2026-11-21T10:00:00Z" {
		t.Fatalf("page 1: %s", r.raw)
	}
	r = admin.do("GET", autoPath+"/"+id+"/traces?limit=2&cursor="+next, nil)
	list, _ = r.body["traces"].([]any)
	if len(list) != 1 || r.body["next_cursor"] != "" || list[0].(map[string]any)["started_at"] != "2026-11-21T08:00:00Z" {
		t.Fatalf("page 2: %s", r.raw)
	}
	for _, q := range []string{"?limit=0", "?limit=x", "?limit=1000", "?cursor=garbage"} {
		if r := admin.do("GET", autoPath+"/"+id+"/traces"+q, nil); r.status != http.StatusBadRequest {
			t.Errorf("traces%s: %d", q, r.status)
		}
	}
	if r := admin.do("GET", autoPath+"/ghost/traces", nil); r.status != http.StatusNotFound {
		t.Fatalf("missing rule: %d", r.status)
	}
}

func TestAutomationMergeRewritesDeviceRefs(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.adminBrowser("admin")
	devA, capsA := e.simDevice("A", capOf("a.btn", "btn", devices.CapEvent))
	devB, _ := e.simDevice("B", capOf("b.l", "l", devices.CapLight))
	rule := eventRule("Gesundheit", capsA["a.btn"], capsA["a.btn"])
	rule["definition"].(map[string]any)["triggers"] = []any{map[string]any{"type": "health", "kind": "offline", "device_id": devB}}
	r := admin.do("POST", autoPath, rule)
	if r.status != http.StatusCreated {
		t.Fatalf("create: %d %s", r.status, r.raw)
	}
	id, _ := r.body["id"].(string)
	if _, err := e.devices.MergeDevices(context.Background(), devA, devB); err != nil {
		t.Fatal(err)
	}
	got := admin.do("GET", autoPath+"/"+id, nil)
	trig := got.body["definition"].(map[string]any)["triggers"].([]any)[0].(map[string]any)
	if trig["device_id"] != devA || got.body["revision"] != float64(2) {
		t.Fatalf("after merge: %s", got.raw)
	}
}

// fakeAutomationEngine records reloads and answers dry runs.
type fakeAutomationEngine struct {
	mu      sync.Mutex
	reloads []string
	trigger *automations.TriggerInfo
	drafts  []automations.Automation
	locked  map[string]bool
}

func (f *fakeAutomationEngine) DryRunRule(_ context.Context, a automations.Automation, trig *automations.TriggerInfo) (automations.Trace, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.drafts = append(f.drafts, a)
	f.trigger = trig
	return automations.Trace{AutomationID: a.ID, Result: automations.ResultOK, Steps: json.RawMessage(`[]`), Trigger: json.RawMessage(`null`)}, nil
}

func (f *fakeAutomationEngine) LockedRules() map[string]bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.locked
}

func (f *fakeAutomationEngine) Reload(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reloads = append(f.reloads, id)
	return nil
}

func (f *fakeAutomationEngine) DryRun(_ context.Context, id string, trig *automations.TriggerInfo) (automations.Trace, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if id == "ghost" {
		return automations.Trace{}, automations.ErrNotFound
	}
	f.trigger = trig
	return automations.Trace{AutomationID: id, Result: automations.ResultOK, Steps: json.RawMessage(`[]`), Trigger: json.RawMessage(`null`)}, nil
}

func TestAutomationChangesReloadEngineAndDryRun(t *testing.T) {
	fe := &fakeAutomationEngine{}
	e := newEnv(t, func(d *Deps) { d.AutomationEngine = fe })
	admin, _ := e.adminBrowser("admin")
	_, caps := e.simDevice("Lampe", capOf("btn", "btn", devices.CapEvent), capOf("lamp", "lamp", devices.CapLight))
	r := admin.do("POST", autoPath, eventRule("Regel", caps["btn"], caps["lamp"]))
	id, _ := r.body["id"].(string)
	admin.do("PATCH", autoPath+"/"+id, map[string]any{"revision": 1, "name": "Neu"})
	admin.do("POST", autoPath+"/"+id+"/enable", nil)
	admin.do("POST", autoPath+"/"+id+"/disable", nil)
	// A failed change does not reload.
	admin.do("PATCH", autoPath+"/"+id, map[string]any{"revision": 1, "name": "Alt"})

	r = admin.do("POST", autoPath+"/"+id+"/dry-run", map[string]any{"trigger": map[string]any{"type": "event", "event": "pressed"}})
	if r.status != http.StatusOK || r.body["result"] != "ok" || r.body["automation_id"] != id {
		t.Fatalf("dry run: %d %s", r.status, r.raw)
	}
	if fe.trigger == nil || fe.trigger.Event != "pressed" {
		t.Fatalf("simulated trigger %+v", fe.trigger)
	}
	if r := admin.do("POST", autoPath+"/"+id+"/dry-run", nil); r.status != http.StatusOK || fe.trigger != nil {
		t.Fatalf("dry run without body: %d %s", r.status, r.raw)
	}
	if r := admin.do("POST", autoPath+"/ghost/dry-run", nil); r.status != http.StatusNotFound {
		t.Fatalf("dry run missing: %d", r.status)
	}
	e.user("anna", pw, false)
	anna := e.browser()
	anna.login("anna", pw)
	if r := anna.do("POST", autoPath+"/"+id+"/dry-run", nil); r.status != http.StatusForbidden {
		t.Fatalf("dry run as non-admin: %d", r.status)
	}
	if r := admin.do("DELETE", autoPath+"/"+id, nil); r.status != http.StatusNoContent {
		t.Fatalf("delete: %d", r.status)
	}
	fe.mu.Lock()
	defer fe.mu.Unlock()
	if got := strings.Join(fe.reloads, ","); got != strings.Repeat(id+",", 4)+id {
		t.Fatalf("reloads %v", fe.reloads)
	}
}

func TestAutomationResume(t *testing.T) {
	fe := &fakeAutomationEngine{}
	e := newEnv(t, func(d *Deps) { d.AutomationEngine = fe })
	admin, _ := e.adminBrowser("admin")
	_, caps := e.simDevice("Lampe", capOf("btn", "btn", devices.CapEvent), capOf("lamp", "lamp", devices.CapLight))
	id, _ := admin.do("POST", autoPath, eventRule("Regel", caps["btn"], caps["lamp"])).body["id"].(string)
	if _, err := e.db.Exec(`UPDATE automations SET paused_reason = 'flapping' WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	if r := admin.do("GET", autoPath+"/"+id, nil); r.body["paused_reason"] != "flapping" {
		t.Fatalf("paused: %s", r.raw)
	}
	e.user("anna", pw, false)
	anna := e.browser()
	anna.login("anna", pw)
	if r := anna.do("POST", autoPath+"/"+id+"/resume", nil); r.status != http.StatusForbidden {
		t.Fatalf("resume as non-admin: %d", r.status)
	}
	r := admin.do("POST", autoPath+"/"+id+"/resume", nil)
	if r.status != http.StatusOK || r.body["paused_reason"] != "" || r.body["revision"] != float64(1) {
		t.Fatalf("resume: %d %s", r.status, r.raw)
	}
	// Resuming a rule that is not paused changes nothing.
	if r := admin.do("POST", autoPath+"/"+id+"/resume", nil); r.status != http.StatusOK {
		t.Fatalf("resume again: %d", r.status)
	}
	if r := admin.do("POST", autoPath+"/ghost/resume", nil); r.status != http.StatusNotFound {
		t.Fatalf("resume missing: %d", r.status)
	}
	n := 0
	for _, en := range e.auditEntries() {
		if en.Action == "automation.resume" {
			n++
		}
	}
	fe.mu.Lock()
	defer fe.mu.Unlock()
	if n != 1 || strings.Join(fe.reloads, ",") != id+","+id {
		t.Fatalf("audit %d, reloads %v", n, fe.reloads)
	}
}

// Dry run of an unsaved definition: validated like on saving, admin only,
// nothing stored.
func TestAutomationDryRunDraft(t *testing.T) {
	fe := &fakeAutomationEngine{}
	e := newEnv(t, func(d *Deps) { d.AutomationEngine = fe })
	admin, _ := e.adminBrowser("admin")
	_, caps := e.simDevice("Lampe", capOf("btn", "btn", devices.CapEvent), capOf("lamp", "lamp", devices.CapLight))
	body := eventRule("Entwurf", caps["btn"], caps["lamp"])
	body["owner_user_id"] = "ghost" // old clients still send it
	body["trigger"] = map[string]any{"type": "event", "event": "pressed"}
	r := admin.do("POST", autoPath+"/dry-run", body)
	if r.status != http.StatusOK || r.body["result"] != "ok" {
		t.Fatalf("draft dry run: %d %s", r.status, r.raw)
	}
	if len(fe.drafts) != 1 || fe.drafts[0].ID != "" || fe.trigger == nil {
		t.Fatalf("draft %+v trigger %+v", fe.drafts, fe.trigger)
	}
	if list, _ := admin.do("GET", autoPath, nil).body["automations"].([]any); len(list) != 0 {
		t.Fatalf("a dry run stored a rule: %v", list)
	}
	bad := eventRule("Kaputt", "does-not-exist", caps["lamp"])
	if r := admin.do("POST", autoPath+"/dry-run", bad); r.status != http.StatusBadRequest || r.errCode() != "unknown_ref" {
		t.Fatalf("invalid draft: %d %s", r.status, r.raw)
	}
	e.user("anna", pw, false)
	anna := e.browser()
	anna.login("anna", pw)
	if r := anna.do("POST", autoPath+"/dry-run", body); r.status != http.StatusForbidden {
		t.Fatalf("draft dry run as non-admin: %d", r.status)
	}
}

// The list says which rules are built-in defaults.
func TestAutomationListMarksDefaults(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.adminBrowser("admin")
	_, caps := e.simDevice("Lampe", capOf("btn", "btn", devices.CapEvent), capOf("lamp", "lamp", devices.CapLight))
	own, _ := admin.do("POST", autoPath, eventRule("Eigene", caps["btn"], caps["lamp"])).body["id"].(string)
	if err := e.automations.EnsureDefaults(context.Background(), automations.DefaultsInput{Locale: "de"}); err != nil {
		t.Fatal(err)
	}
	list, _ := admin.do("GET", autoPath, nil).body["automations"].([]any)
	got := map[string]string{}
	for _, it := range list {
		m := it.(map[string]any)
		got[m["id"].(string)], _ = m["default_id"].(string)
	}
	defaults := 0
	for id, d := range got {
		if id == own && d != "" {
			t.Fatalf("own rule marked as default %q", d)
		}
		if d == automations.DefaultMassOutage {
			defaults++
			if one := admin.do("GET", autoPath+"/"+id, nil); one.body["default_id"] != d {
				t.Fatalf("get: %s", one.raw)
			}
		}
	}
	if defaults != 1 || len(got) < 4 {
		t.Fatalf("defaults %d of %v", defaults, got)
	}
}

// U1: the list shows per rule the last run with its result and whether a
// manual override holds it off (null / "" / false without).
func TestAutomationListStatus(t *testing.T) {
	fe := &fakeAutomationEngine{}
	e := newEnv(t, func(d *Deps) { d.AutomationEngine = fe })
	admin, _ := e.adminBrowser("admin")
	_, caps := e.simDevice("Lampe", capOf("btn", "btn", devices.CapEvent), capOf("lamp", "lamp", devices.CapLight))
	ran, _ := admin.do("POST", autoPath, eventRule("A lief", caps["btn"], caps["lamp"])).body["id"].(string)
	idle, _ := admin.do("POST", autoPath, eventRule("B nie", caps["btn"], caps["lamp"])).body["id"].(string)
	base := time.Date(2026, 11, 21, 8, 0, 0, 0, time.UTC)
	for i, res := range []string{automations.ResultOK, automations.ResultRefused} {
		if _, err := e.automations.RecordTrace(context.Background(), automations.Trace{AutomationID: ran,
			StartedAt: base.Add(time.Duration(i) * time.Minute), Result: res}); err != nil {
			t.Fatal(err)
		}
	}
	fe.mu.Lock()
	fe.locked = map[string]bool{idle: true}
	fe.mu.Unlock()
	r := admin.do("GET", autoPath, nil)
	list, _ := r.body["automations"].([]any)
	if r.status != http.StatusOK || len(list) != 2 {
		t.Fatalf("list: %d %s", r.status, r.raw)
	}
	a, b := list[0].(map[string]any), list[1].(map[string]any)
	if a["id"] != ran || a["last_result"] != automations.ResultRefused || a["last_run_at"] != "2026-11-21T08:01:00Z" || a["locked"] != false {
		t.Fatalf("rule that ran: %v", a)
	}
	if b["id"] != idle || b["last_result"] != "" || b["last_run_at"] != nil || b["locked"] != true {
		t.Fatalf("rule that never ran: %v", b)
	}
	if r := admin.do("GET", autoPath+"/"+ran, nil); r.body["last_result"] != automations.ResultRefused {
		t.Fatalf("get: %s", r.raw)
	}
}
