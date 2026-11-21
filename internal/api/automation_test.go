package api

import (
	"context"
	"net/http"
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

func TestAutomationsCrudOwnerSortAndAudit(t *testing.T) {
	e := newEnv(t)
	admin, adminUser := e.adminBrowser("admin")
	anna := e.user("anna", pw, false)
	_, caps := e.simDevice("Lampe", capOf("btn", "btn", devices.CapEvent), capOf("lamp", "lamp", devices.CapLight))

	r := admin.do("POST", autoPath, eventRule("Zimmer", caps["btn"], caps["lamp"]))
	if r.status != http.StatusCreated || r.body["owner_user_id"] != adminUser.ID || r.body["revision"] != float64(1) ||
		r.body["run_mode"] != "queued" || r.body["queue_limit"] != float64(10) || r.body["enabled"] != false {
		t.Fatalf("create: %d %s", r.status, r.raw)
	}
	id, _ := r.body["id"].(string)
	// Owner other than the creator: only an existing user.
	body := eventRule("Alpha", caps["btn"], caps["lamp"])
	body["owner_user_id"] = anna.ID
	if r := admin.do("POST", autoPath, body); r.status != http.StatusCreated || r.body["owner_user_id"] != anna.ID {
		t.Fatalf("create with owner: %d %s", r.status, r.raw)
	}
	body["owner_user_id"] = "ghost"
	if r := admin.do("POST", autoPath, body); r.status != http.StatusBadRequest || r.errCode() != "invalid_input" {
		t.Fatalf("unknown owner: %d %s", r.status, r.raw)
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
	// Patch: needs the revision; owner change only to an existing user.
	if r := admin.do("PATCH", autoPath+"/"+id, map[string]any{"name": "Neu"}); r.status != http.StatusBadRequest {
		t.Fatalf("patch without revision: %d", r.status)
	}
	if r := admin.do("PATCH", autoPath+"/"+id, map[string]any{"revision": 1, "owner_user_id": "ghost"}); r.status != http.StatusBadRequest {
		t.Fatalf("patch unknown owner: %d", r.status)
	}
	r = admin.do("PATCH", autoPath+"/"+id, map[string]any{"revision": 1, "name": "Neu", "owner_user_id": anna.ID})
	if r.status != http.StatusOK || r.body["name"] != "Neu" || r.body["owner_user_id"] != anna.ID || r.body["revision"] != float64(2) {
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
	for action, n := range map[string]int{"automation.create": 2, "automation.update": 1, "automation.enable": 1,
		"automation.disable": 1, "automation.delete": 1} {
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
