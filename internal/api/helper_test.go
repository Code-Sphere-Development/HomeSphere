package api

import (
	"net/http"
	"testing"

	"smarthome/internal/devices"
)

func TestModesAdminOnly(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.adminBrowser("admin")
	e.user("anna", pw, false)
	anna := e.browser()
	anna.login("anna", pw)
	anon := e.browser()
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/v1/admin/modes"},
		{"POST", "/api/v1/admin/modes"},
		{"PATCH", "/api/v1/admin/modes/x"},
		{"DELETE", "/api/v1/admin/modes/x"},
	} {
		var body any
		if c.method == "POST" {
			body = map[string]any{"name": "Nacht", "kind": "switch"}
		}
		if r := anna.do(c.method, c.path, body); r.status != http.StatusForbidden {
			t.Errorf("non-admin %s %s: %d", c.method, c.path, r.status)
		}
		if r := anon.do(c.method, c.path, body); r.status != http.StatusUnauthorized {
			t.Errorf("anonymous %s %s: %d", c.method, c.path, r.status)
		}
	}
	list, _ := admin.do("GET", "/api/v1/admin/modes", nil).body["modes"].([]any)
	if len(list) != 0 {
		t.Fatalf("non-admin POST created a mode: %v", list)
	}
}

func TestModesCrudSortedAndAudited(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.adminBrowser("admin")
	r := admin.do("POST", "/api/v1/admin/modes", map[string]any{"name": "Nacht", "kind": "switch", "initial": true})
	if r.status != http.StatusCreated || r.body["on"] != true {
		t.Fatalf("create: %d %s", r.status, r.raw)
	}
	nightID, _ := r.body["id"].(string)
	r = admin.do("POST", "/api/v1/admin/modes", map[string]any{"name": "Abend", "kind": "select", "options": []string{"Hell", "Kino"}, "initial": "Kino"})
	if r.status != http.StatusCreated || r.body["option"] != "Kino" {
		t.Fatalf("create select: %d %s", r.status, r.raw)
	}
	if r := admin.do("POST", "/api/v1/admin/modes", map[string]any{"name": "nacht", "kind": "switch"}); r.status != http.StatusConflict {
		t.Fatalf("duplicate name: %d", r.status)
	}
	if r := admin.do("POST", "/api/v1/admin/modes", map[string]any{"name": "X", "kind": "select", "options": []string{"a"}}); r.status != http.StatusBadRequest {
		t.Fatalf("one option: %d", r.status)
	}
	list, _ := admin.do("GET", "/api/v1/admin/modes", nil).body["modes"].([]any)
	if len(list) != 2 || list[0].(map[string]any)["name"] != "Abend" {
		t.Fatalf("list sorted by name: %v", list)
	}
	if r := admin.do("PATCH", "/api/v1/admin/modes/"+nightID, map[string]any{"name": "Schlaf"}); r.status != http.StatusOK || r.body["name"] != "Schlaf" {
		t.Fatalf("patch: %d %s", r.status, r.raw)
	}
	if r := admin.do("PATCH", "/api/v1/admin/modes/"+nightID, map[string]any{}); r.status != http.StatusBadRequest {
		t.Fatalf("empty patch: %d", r.status)
	}
	if r := admin.do("DELETE", "/api/v1/admin/modes/"+nightID, nil); r.status != http.StatusNoContent {
		t.Fatalf("delete: %d", r.status)
	}
	if r := admin.do("DELETE", "/api/v1/admin/modes/"+nightID, nil); r.status != http.StatusNotFound {
		t.Fatalf("delete again: %d", r.status)
	}
	seen := map[string]int{}
	for _, en := range e.auditEntries() {
		seen[en.Action]++
	}
	if seen["mode.create"] != 2 || seen["mode.update"] != 1 || seen["mode.delete"] != 1 {
		t.Fatalf("audit actions: %v", seen)
	}
}

func TestPersonsAdminOnly(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.adminBrowser("admin")
	e.user("anna", pw, false)
	anna := e.browser()
	anna.login("anna", pw)
	anon := e.browser()
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/v1/admin/persons"},
		{"POST", "/api/v1/admin/persons"},
		{"PATCH", "/api/v1/admin/persons/x"},
		{"DELETE", "/api/v1/admin/persons/x"},
	} {
		var body any
		if c.method == "POST" {
			body = map[string]any{"name": "Anna"}
		}
		if r := anna.do(c.method, c.path, body); r.status != http.StatusForbidden {
			t.Errorf("non-admin %s %s: %d", c.method, c.path, r.status)
		}
		if r := anon.do(c.method, c.path, body); r.status != http.StatusUnauthorized {
			t.Errorf("anonymous %s %s: %d", c.method, c.path, r.status)
		}
	}
	list, _ := admin.do("GET", "/api/v1/admin/persons", nil).body["persons"].([]any)
	if len(list) != 0 {
		t.Fatalf("non-admin POST created a person: %v", list)
	}
}

func TestPersonsCrudSortedAndAudited(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.adminBrowser("admin")
	_, caps := e.simDevice("sensor", devices.PluginCapability{ExternalID: "occ", Key: "occ", Name: "Occ", Type: devices.CapBinarySensor})
	r := admin.do("POST", "/api/v1/admin/persons", map[string]any{"name": "Zoe", "sources": []string{caps["occ"]}, "debounce_seconds": 60})
	if r.status != http.StatusCreated || r.body["debounce_seconds"] != float64(60) {
		t.Fatalf("create: %d %s", r.status, r.raw)
	}
	zoeID, _ := r.body["id"].(string)
	if r := admin.do("POST", "/api/v1/admin/persons", map[string]any{"name": "anna"}); r.status != http.StatusCreated || r.body["debounce_seconds"] != float64(180) {
		t.Fatalf("create default: %d %s", r.status, r.raw)
	}
	if r := admin.do("POST", "/api/v1/admin/persons", map[string]any{"name": "ZOE"}); r.status != http.StatusConflict {
		t.Fatalf("duplicate: %d", r.status)
	}
	if r := admin.do("POST", "/api/v1/admin/persons", map[string]any{"name": "X", "sources": []string{"nope"}}); r.status != http.StatusBadRequest {
		t.Fatalf("unknown source: %d", r.status)
	}
	list, _ := admin.do("GET", "/api/v1/admin/persons", nil).body["persons"].([]any)
	if len(list) != 2 || list[0].(map[string]any)["name"] != "anna" {
		t.Fatalf("sorted by name: %v", list)
	}
	if r := admin.do("PATCH", "/api/v1/admin/persons/"+zoeID, map[string]any{"debounce_seconds": 120}); r.status != http.StatusOK || r.body["debounce_seconds"] != float64(120) {
		t.Fatalf("patch: %d %s", r.status, r.raw)
	}
	if r := admin.do("PATCH", "/api/v1/admin/persons/"+zoeID, map[string]any{}); r.status != http.StatusBadRequest {
		t.Fatalf("empty patch: %d", r.status)
	}
	if r := admin.do("DELETE", "/api/v1/admin/persons/"+zoeID, nil); r.status != http.StatusNoContent {
		t.Fatalf("delete: %d", r.status)
	}
	if r := admin.do("DELETE", "/api/v1/admin/persons/"+zoeID, nil); r.status != http.StatusNotFound {
		t.Fatalf("delete again: %d", r.status)
	}
	seen := map[string]int{}
	for _, en := range e.auditEntries() {
		seen[en.Action]++
	}
	if seen["person.create"] != 2 || seen["person.update"] != 1 || seen["person.delete"] != 1 {
		t.Fatalf("audit actions: %v", seen)
	}
}
