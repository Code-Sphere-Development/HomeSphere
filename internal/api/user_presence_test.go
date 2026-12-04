package api

import (
	"net/http"
	"testing"

	"smarthome/internal/devices"
	"smarthome/internal/helpers"
	"smarthome/internal/policy"
)

func TestPersonsAdminOnly(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.adminBrowser("admin")
	u := e.user("anna", pw, false)
	anna := e.browser()
	anna.login("anna", pw)
	anon := e.browser()
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/v1/admin/persons"},
		{"POST", "/api/v1/admin/persons"},
		{"PATCH", "/api/v1/admin/persons/x"},
		{"DELETE", "/api/v1/admin/persons/x"},
		{"GET", "/api/v1/admin/users/" + u.ID + "/presence"},
		{"PUT", "/api/v1/admin/users/" + u.ID + "/presence"},
	} {
		var body any
		switch c.method {
		case "PUT":
			body = map[string]any{"debounce_seconds": 60}
		case "POST":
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

// A user's presence: set by the administrator, named after the user, sorted
// by name, audited; unassigned (legacy) persons can be linked or deleted.
func TestUserPresenceCrudSortedAndAudited(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.adminBrowser("admin")
	zoe := e.user("zoe", pw, false)
	anna := e.user("anna", pw, false)
	_, caps := e.simDevice("sensor", devices.PluginCapability{ExternalID: "occ", Key: "occ", Name: "Occ", Type: devices.CapBinarySensor})

	if r := admin.do("GET", "/api/v1/admin/users/"+zoe.ID+"/presence", nil); r.status != http.StatusOK || r.body["id"] != "" {
		t.Fatalf("no presence yet: %d %s", r.status, r.raw)
	}
	if r := admin.do("PUT", "/api/v1/admin/users/"+zoe.ID+"/presence", map[string]any{}); r.status != http.StatusBadRequest {
		t.Fatalf("empty put: %d", r.status)
	}
	if r := admin.do("PUT", "/api/v1/admin/users/"+zoe.ID+"/presence", map[string]any{"sources": []string{"nope"}}); r.status != http.StatusBadRequest {
		t.Fatalf("unknown source: %d", r.status)
	}
	if r := admin.do("PUT", "/api/v1/admin/users/nope/presence", map[string]any{"debounce_seconds": 60}); r.status != http.StatusNotFound {
		t.Fatalf("unknown user: %d", r.status)
	}
	r := admin.do("PUT", "/api/v1/admin/users/"+zoe.ID+"/presence", map[string]any{"sources": []string{caps["occ"]}, "debounce_seconds": 60})
	if r.status != http.StatusOK || r.body["debounce_seconds"] != float64(60) || r.body["user_id"] != zoe.ID {
		t.Fatalf("put: %d %s", r.status, r.raw)
	}
	zoeID, _ := r.body["id"].(string)
	if zoeID == "" || r.body["name"] != zoe.DisplayName {
		t.Fatalf("named after the user: %s", r.raw)
	}
	if r := admin.do("PUT", "/api/v1/admin/users/"+anna.ID+"/presence", map[string]any{"sources": []string{caps["occ"]}}); r.status != http.StatusOK || r.body["debounce_seconds"] != float64(180) {
		t.Fatalf("second user: %d %s", r.status, r.raw)
	}
	list, _ := admin.do("GET", "/api/v1/admin/persons", nil).body["persons"].([]any)
	if len(list) != 2 || list[0].(map[string]any)["user_id"] != anna.ID {
		t.Fatalf("sorted by name: %v", list)
	}
	if r := admin.do("PUT", "/api/v1/admin/users/"+zoe.ID+"/presence", map[string]any{"debounce_seconds": 120}); r.status != http.StatusOK ||
		r.body["debounce_seconds"] != float64(120) || r.body["id"] != zoeID {
		t.Fatalf("update keeps the person: %d %s", r.status, r.raw)
	}
	// The user sees which devices count for their presence.
	me := e.browser()
	me.login("zoe", pw)
	m := me.do("GET", "/api/v1/me/presence", nil)
	srcs, _ := m.body["sources"].([]any)
	if m.status != http.StatusOK || m.body["configured"] != true || len(srcs) != 1 || srcs[0].(map[string]any)["name"] != "sensor / Occ" {
		t.Fatalf("my presence: %d %s", m.status, m.raw)
	}

	// A legacy person without a user: kept, assignable, deletable.
	legacy, err := e.helpers.CreatePerson(t.Context(), policy.Actor{}, helpers.PersonInput{Name: "Gast"})
	if err != nil {
		t.Fatal(err)
	}
	if r := admin.do("PATCH", "/api/v1/admin/persons/"+legacy.ID, map[string]any{"user_id": zoe.ID}); r.status != http.StatusBadRequest {
		t.Fatalf("a user has one presence: %d %s", r.status, r.raw)
	}
	bob := e.user("bob", pw, false)
	if r := admin.do("PATCH", "/api/v1/admin/persons/"+legacy.ID, map[string]any{"user_id": bob.ID}); r.status != http.StatusOK || r.body["id"] != legacy.ID || r.body["name"] != bob.DisplayName {
		t.Fatalf("assign: %d %s", r.status, r.raw)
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
	if seen["user.presence"] != 3 || seen["person.update"] != 1 || seen["person.delete"] != 1 {
		t.Fatalf("audit actions: %v", seen)
	}
}

// A phone registered by a user is a source of the user's presence without
// a manual step, cannot be removed from it by hand and goes with the phone.
func TestMobileAppIsPresenceSourceOfItsUser(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.adminBrowser("admin")
	u := e.user("anna", pw, false)
	anna := e.browser()
	anna.login("anna", pw)
	id, _ := e.registerApp(anna, "Annas iPhone", mobileApp1)
	r := admin.do("GET", "/api/v1/admin/users/"+u.ID+"/presence", nil)
	auto, _ := r.body["auto_sources"].([]any)
	if r.status != http.StatusOK || len(auto) != 1 || r.body["id"] == "" {
		t.Fatalf("phone is a source: %d %s", r.status, r.raw)
	}
	// Removing the source by hand does not work: the phone stays.
	r = admin.do("PUT", "/api/v1/admin/users/"+u.ID+"/presence", map[string]any{"sources": []string{}})
	if auto, _ = r.body["auto_sources"].([]any); r.status != http.StatusOK || len(auto) != 1 {
		t.Fatalf("phone stays: %d %s", r.status, r.raw)
	}
	if r := anna.do("DELETE", "/api/v1/mobile/devices/"+id, nil); r.status != http.StatusNoContent {
		t.Fatalf("remove phone: %d %s", r.status, r.raw)
	}
	r = admin.do("GET", "/api/v1/admin/users/"+u.ID+"/presence", nil)
	srcs, _ := r.body["sources"].([]any)
	if len(srcs) != 0 {
		t.Fatalf("sources after removing the phone: %s", r.raw)
	}
}
