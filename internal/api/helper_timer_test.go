package api

import (
	"net/http"
	"testing"
)

func TestNumbersAndTimersAdminOnly(t *testing.T) {
	e := newEnv(t)
	e.adminBrowser("admin")
	e.user("anna", pw, false)
	anna := e.browser()
	anna.login("anna", pw)
	anon := e.browser()
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/v1/admin/numbers"}, {"POST", "/api/v1/admin/numbers"},
		{"PATCH", "/api/v1/admin/numbers/x"}, {"DELETE", "/api/v1/admin/numbers/x"},
		{"GET", "/api/v1/admin/timers"}, {"POST", "/api/v1/admin/timers"},
		{"PATCH", "/api/v1/admin/timers/x"}, {"DELETE", "/api/v1/admin/timers/x"},
		{"POST", "/api/v1/admin/timers/x/start"}, {"POST", "/api/v1/admin/timers/x/pause"},
		{"POST", "/api/v1/admin/timers/x/cancel"}, {"POST", "/api/v1/admin/timers/x/finish"},
	} {
		var body any
		if c.method == "POST" {
			body = map[string]any{"name": "x", "min": 0, "max": 1, "duration_seconds": 60}
		}
		if r := anna.do(c.method, c.path, body); r.status != http.StatusForbidden {
			t.Errorf("non-admin %s %s: %d", c.method, c.path, r.status)
		}
		if r := anon.do(c.method, c.path, body); r.status != http.StatusUnauthorized {
			t.Errorf("anonymous %s %s: %d", c.method, c.path, r.status)
		}
	}
}

func TestNumbersCrudSortedAndAudited(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.adminBrowser("admin")
	r := admin.do("POST", "/api/v1/admin/numbers", map[string]any{"name": "Komfort", "min": 16, "max": 24, "step": 0.5, "unit": "°C", "initial": 21})
	if r.status != http.StatusCreated || r.body["value"] != 21.0 || r.body["unit"] != "°C" {
		t.Fatalf("create: %d %s", r.status, r.raw)
	}
	id, _ := r.body["id"].(string)
	if r := admin.do("POST", "/api/v1/admin/numbers", map[string]any{"name": "Absenk", "min": 10, "max": 20}); r.status != http.StatusCreated || r.body["step"] != 1.0 {
		t.Fatalf("create with defaults: %d %s", r.status, r.raw)
	}
	for name, body := range map[string]map[string]any{
		"duplicate":  {"name": "komfort", "min": 0, "max": 1},
		"no bounds":  {"name": "X"},
		"min = max":  {"name": "X", "min": 1, "max": 1},
		"bad step":   {"name": "X", "min": 0, "max": 1, "step": -1},
		"empty name": {"name": " ", "min": 0, "max": 1},
	} {
		want := http.StatusBadRequest
		if name == "duplicate" {
			want = http.StatusConflict
		}
		if r := admin.do("POST", "/api/v1/admin/numbers", body); r.status != want {
			t.Errorf("%s: %d %s", name, r.status, r.raw)
		}
	}
	list, _ := admin.do("GET", "/api/v1/admin/numbers", nil).body["numbers"].([]any)
	if len(list) != 2 || list[0].(map[string]any)["name"] != "Absenk" {
		t.Fatalf("list sorted by name: %v", list)
	}
	if r := admin.do("PATCH", "/api/v1/admin/numbers/"+id, map[string]any{"max": 20}); r.status != http.StatusOK || r.body["value"] != 20.0 {
		t.Fatalf("patch: %d %s", r.status, r.raw)
	}
	if r := admin.do("PATCH", "/api/v1/admin/numbers/"+id, map[string]any{}); r.status != http.StatusBadRequest {
		t.Fatalf("empty patch: %d", r.status)
	}
	if r := admin.do("DELETE", "/api/v1/admin/numbers/"+id, nil); r.status != http.StatusNoContent {
		t.Fatalf("delete: %d", r.status)
	}
	if r := admin.do("DELETE", "/api/v1/admin/numbers/"+id, nil); r.status != http.StatusNotFound {
		t.Fatalf("delete again: %d", r.status)
	}
	seen := map[string]int{}
	for _, en := range e.auditEntries() {
		seen[en.Action]++
	}
	if seen["number.create"] != 2 || seen["number.update"] != 1 || seen["number.delete"] != 1 {
		t.Fatalf("audit actions: %v", seen)
	}
}

func TestTimersCrudControlAndAudited(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.adminBrowser("admin")
	r := admin.do("POST", "/api/v1/admin/timers", map[string]any{"name": "Waschmaschine", "duration_seconds": 5400})
	if r.status != http.StatusCreated || r.body["state"] != "idle" || r.body["duration_seconds"] != 5400.0 {
		t.Fatalf("create: %d %s", r.status, r.raw)
	}
	id, _ := r.body["id"].(string)
	admin.do("POST", "/api/v1/admin/timers", map[string]any{"name": "Ei", "duration_seconds": 600})
	if r := admin.do("POST", "/api/v1/admin/timers", map[string]any{"name": "ei", "duration_seconds": 60}); r.status != http.StatusConflict {
		t.Fatalf("duplicate: %d", r.status)
	}
	if r := admin.do("POST", "/api/v1/admin/timers", map[string]any{"name": "X", "duration_seconds": 0}); r.status != http.StatusBadRequest {
		t.Fatalf("zero duration: %d", r.status)
	}
	list, _ := admin.do("GET", "/api/v1/admin/timers", nil).body["timers"].([]any)
	if len(list) != 2 || list[0].(map[string]any)["name"] != "Ei" {
		t.Fatalf("list sorted by name: %v", list)
	}
	// start (with and without a duration), pause, cancel, finish
	if r := admin.do("POST", "/api/v1/admin/timers/"+id+"/start", nil); r.status != http.StatusOK || r.body["state"] != "active" || r.body["remaining_seconds"] != 5400.0 {
		t.Fatalf("start: %d %s", r.status, r.raw)
	}
	if r := admin.do("POST", "/api/v1/admin/timers/"+id+"/start", map[string]any{"duration_seconds": 30}); r.status != http.StatusOK || r.body["remaining_seconds"] != 30.0 {
		t.Fatalf("start with a duration: %d %s", r.status, r.raw)
	}
	if r := admin.do("POST", "/api/v1/admin/timers/"+id+"/pause", nil); r.status != http.StatusOK || r.body["state"] != "paused" {
		t.Fatalf("pause: %d %s", r.status, r.raw)
	}
	if r := admin.do("POST", "/api/v1/admin/timers/"+id+"/cancel", nil); r.status != http.StatusOK || r.body["state"] != "idle" {
		t.Fatalf("cancel: %d %s", r.status, r.raw)
	}
	admin.do("POST", "/api/v1/admin/timers/"+id+"/start", nil)
	if r := admin.do("POST", "/api/v1/admin/timers/"+id+"/finish", nil); r.status != http.StatusOK || r.body["state"] != "idle" {
		t.Fatalf("finish: %d %s", r.status, r.raw)
	}
	if r := admin.do("POST", "/api/v1/admin/timers/nope/start", nil); r.status != http.StatusNotFound {
		t.Fatalf("unknown: %d", r.status)
	}
	if r := admin.do("PATCH", "/api/v1/admin/timers/"+id, map[string]any{"name": "Wäsche", "duration_seconds": 3600}); r.status != http.StatusOK || r.body["name"] != "Wäsche" {
		t.Fatalf("patch: %d %s", r.status, r.raw)
	}
	if r := admin.do("DELETE", "/api/v1/admin/timers/"+id, nil); r.status != http.StatusNoContent {
		t.Fatalf("delete: %d", r.status)
	}
	seen := map[string]int{}
	for _, en := range e.auditEntries() {
		seen[en.Action]++
	}
	if seen["timer.create"] != 2 || seen["timer.start"] != 3 || seen["timer.pause"] != 1 || seen["timer.cancel"] != 1 ||
		seen["timer.finish"] != 1 || seen["timer.update"] != 1 || seen["timer.delete"] != 1 {
		t.Fatalf("audit actions: %v", seen)
	}
}
