package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// TestZonesAdmin: zone CRUD with validation, a room's zone set and
// cleared, deleting a zone leaves its rooms without one; admin only; every
// change is audited.
func TestZonesAdmin(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	user, _ := e.signedIn("anna", false)
	if r := user.do("GET", "/api/v1/admin/zones", nil); r.status != http.StatusForbidden {
		t.Fatalf("zones as user: %d", r.status)
	}
	for name, body := range map[string]map[string]any{
		"empty name":      {"name": " "},
		"lat only":        {"name": "A", "latitude": 1.0},
		"lat range":       {"name": "A", "latitude": 91.0, "longitude": 0.0},
		"lon range":       {"name": "A", "latitude": 0.0, "longitude": -181.0},
		"radius low":      {"name": "A", "latitude": 0.0, "longitude": 0.0, "radius_m": 9},
		"radius high":     {"name": "A", "latitude": 0.0, "longitude": 0.0, "radius_m": 50001},
		"radius no place": {"name": "A", "radius_m": 100},
		"icon not mdi":    {"name": "A", "icon": "<img src=x>"},
		"icon bad chars":  {"name": "A", "icon": "mdi:Home Outline"},
		"radius fraction": {"name": "A", "latitude": 0.0, "longitude": 0.0, "radius_m": 100.5},
	} {
		if r := admin.do("POST", "/api/v1/admin/zones", body); r.status != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, r.status, r.raw)
		}
	}
	p := admin.do("POST", "/api/v1/admin/zones", map[string]any{"name": "Parkplatz", "address": "Weg 1", "latitude": 52.5, "longitude": 13.4})
	if p.status != http.StatusCreated || p.body["radius_m"] != float64(100) || p.body["latitude"] != 52.5 {
		t.Fatalf("create: %d %s", p.status, p.raw)
	}
	pid := p.body["id"].(string)
	admin.do("POST", "/api/v1/admin/zones", map[string]any{"name": "Arbeit"})

	r := admin.do("GET", "/api/v1/admin/zones", nil)
	zones := listOf(r, "zones")
	if len(zones) != 2 || zones[0]["name"] != "Arbeit" || zones[0]["latitude"] != nil {
		t.Fatalf("list by name: %s", r.raw)
	}

	if r := admin.do("PATCH", "/api/v1/admin/zones/"+pid, map[string]any{"radius_m": 500}); r.status != 200 || r.body["radius_m"] != float64(500) {
		t.Fatalf("radius: %d %s", r.status, r.raw)
	}
	if r := admin.do("PATCH", "/api/v1/admin/zones/"+pid, map[string]any{"longitude": nil}); r.status != http.StatusBadRequest {
		t.Fatalf("half location: %d", r.status)
	}
	if r := admin.do("PATCH", "/api/v1/admin/zones/"+pid, map[string]any{"latitude": nil, "longitude": nil, "address": ""}); r.status != 200 || r.body["latitude"] != nil || r.body["radius_m"] != nil {
		t.Fatalf("clear location: %d %s", r.status, r.raw)
	}
	if r := admin.do("PATCH", "/api/v1/admin/zones/nope", map[string]any{"name": "X"}); r.status != http.StatusNotFound {
		t.Fatalf("patch unknown: %d", r.status)
	}

	// Rooms: zone_id on create, patch (set, clear), and in the list.
	if r := admin.do("POST", "/api/v1/admin/areas", map[string]any{"name": "X", "zone_id": "nope"}); r.status != http.StatusBadRequest {
		t.Fatalf("room in unknown zone: %d", r.status)
	}
	room := admin.do("POST", "/api/v1/admin/areas", map[string]any{"name": "Garage", "zone_id": pid})
	if room.status != http.StatusCreated || room.body["zone_id"] != pid {
		t.Fatalf("room in zone: %d %s", room.status, room.raw)
	}
	roomID := room.body["id"].(string)
	if r := admin.do("PATCH", "/api/v1/admin/areas/"+roomID, map[string]any{"zone_id": nil}); r.status != 200 || r.body["zone_id"] != nil {
		t.Fatalf("clear zone: %d %s", r.status, r.raw)
	}
	admin.do("PATCH", "/api/v1/admin/areas/"+roomID, map[string]any{"zone_id": pid})
	r = admin.do("GET", "/api/v1/admin/areas", nil)
	if z := listOf(r, "zones"); len(z) != 2 || z[1]["room_count"] != float64(1) {
		t.Fatalf("areas carry zones: %s", r.raw)
	}
	if r := admin.do("DELETE", "/api/v1/admin/zones/"+pid, nil); r.status != http.StatusNoContent {
		t.Fatalf("delete: %d", r.status)
	}
	if r := admin.do("DELETE", "/api/v1/admin/zones/"+pid, nil); r.status != http.StatusNotFound {
		t.Fatalf("delete twice: %d", r.status)
	}
	r = admin.do("GET", "/api/v1/admin/areas", nil)
	rooms := listOf(r, "areas")
	if len(rooms) != 1 || rooms[0]["zone_id"] != nil {
		t.Fatalf("room keeps deleted zone: %s", r.raw)
	}

	got := map[string]bool{}
	for _, en := range e.auditEntries() {
		got[en.Action] = true
	}
	for _, a := range []string{"zone.create", "zone.update", "zone.delete", "area.update", "area.create"} {
		if !got[a] {
			t.Errorf("not audited: %s", a)
		}
	}
}

// TestZoneIsHome: is_home is stored, returned and patchable; default false.
func TestZoneIsHome(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	p := admin.do("POST", "/api/v1/admin/zones", map[string]any{"name": "Wohnung", "is_home": true})
	if p.status != http.StatusCreated || p.body["is_home"] != true {
		t.Fatalf("create: %d %s", p.status, p.raw)
	}
	id := p.body["id"].(string)
	if r := admin.do("PATCH", "/api/v1/admin/zones/"+id, map[string]any{"name": "Flat"}); r.status != 200 || r.body["is_home"] != true {
		t.Fatalf("patch without flag keeps it: %d %s", r.status, r.raw)
	}
	if r := admin.do("PATCH", "/api/v1/admin/zones/"+id, map[string]any{"is_home": false}); r.status != 200 || r.body["is_home"] != false {
		t.Fatalf("clear: %d %s", r.status, r.raw)
	}
	q := admin.do("POST", "/api/v1/admin/zones", map[string]any{"name": "Arbeit"})
	if q.body["is_home"] != false {
		t.Fatalf("default: %s", q.raw)
	}
}

// TestZonePrimary: at most one primary zone, it needs a location, counts as
// home, is listed first, cannot be deleted or lose its location while it is
// primary, and changes are audited.
func TestZonePrimary(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	user, _ := e.signedIn("anna", false)
	if r := admin.do("POST", "/api/v1/admin/zones", map[string]any{"name": "Ohne Ort", "is_primary": true}); r.status != http.StatusBadRequest || r.errCode() != "zone_primary_place" {
		t.Fatalf("primary without a place: %d %s", r.status, r.raw)
	}
	a := admin.do("POST", "/api/v1/admin/zones", map[string]any{"name": "Wohnung", "latitude": 52.5, "longitude": 13.4, "is_primary": true})
	if a.status != http.StatusCreated || a.body["is_primary"] != true || a.body["is_home"] != true {
		t.Fatalf("create primary: %d %s", a.status, a.raw)
	}
	aid := a.body["id"].(string)
	b := admin.do("POST", "/api/v1/admin/zones", map[string]any{"name": "Arbeit", "latitude": 52.6, "longitude": 13.4})
	if b.body["is_primary"] != false {
		t.Fatalf("default: %s", b.raw)
	}
	bid := b.body["id"].(string)
	// The list: the primary one first, although "Arbeit" comes first by name.
	if l := listOf(admin.do("GET", "/api/v1/admin/zones", nil), "zones"); len(l) != 2 || l[0]["id"] != aid {
		t.Fatalf("order: %v", l)
	}
	// Not deletable, location stays, is_home stays on while primary.
	if r := admin.do("DELETE", "/api/v1/admin/zones/"+aid, nil); r.status != http.StatusConflict || r.errCode() != "zone_primary_delete" {
		t.Fatalf("delete primary: %d %s", r.status, r.raw)
	}
	if r := admin.do("PATCH", "/api/v1/admin/zones/"+aid, map[string]any{"latitude": nil, "longitude": nil, "radius_m": nil}); r.status != http.StatusBadRequest || r.errCode() != "zone_primary_place" {
		t.Fatalf("remove the place: %d %s", r.status, r.raw)
	}
	if r := admin.do("PATCH", "/api/v1/admin/zones/"+aid, map[string]any{"is_home": false}); r.status != 200 || r.body["is_home"] != true || r.body["is_primary"] != true {
		t.Fatalf("is_home stays: %d %s", r.status, r.raw)
	}
	// Another zone becomes primary: the first one is not any more.
	if r := admin.do("PATCH", "/api/v1/admin/zones/"+bid, map[string]any{"is_primary": true}); r.status != 200 || r.body["is_primary"] != true {
		t.Fatalf("switch: %d %s", r.status, r.raw)
	}
	var primaries int
	for _, z := range listOf(admin.do("GET", "/api/v1/admin/zones", nil), "zones") {
		if z["is_primary"] == true {
			primaries++
			if z["id"] != bid {
				t.Fatalf("wrong primary: %v", z)
			}
		}
		if z["id"] == aid && z["is_home"] != true {
			t.Fatalf("the former primary keeps counting as home: %v", z)
		}
	}
	if primaries != 1 {
		t.Fatalf("%d primaries", primaries)
	}
	// The former one can be deleted now; the primary flag can be taken away.
	if r := admin.do("DELETE", "/api/v1/admin/zones/"+aid, nil); r.status != http.StatusNoContent {
		t.Fatalf("delete former: %d %s", r.status, r.raw)
	}
	if r := admin.do("PATCH", "/api/v1/admin/zones/"+bid, map[string]any{"is_primary": false}); r.status != 200 || r.body["is_primary"] != false {
		t.Fatalf("unset: %d %s", r.status, r.raw)
	}
	if r := user.do("PATCH", "/api/v1/admin/zones/"+bid, map[string]any{"is_primary": true}); r.status != http.StatusForbidden {
		t.Fatalf("as user: %d", r.status)
	}
	var audited bool
	for _, en := range e.auditEntries() {
		if raw, ok := en.Details.(json.RawMessage); ok && en.Action == "zone.update" && strings.Contains(string(raw), `"is_primary"`) {
			audited = true
		}
	}
	if !audited {
		t.Error("is_primary not audited")
	}
}
