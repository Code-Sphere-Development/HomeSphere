package api

import (
	"context"
	"net/http"
	"testing"

	"smarthome/internal/devices"
	"smarthome/internal/policy"
)

// TestFloorsAdmin: floors CRUD, an area's floor set and cleared, deleting
// a floor leaves its areas without one; every change is audited.
func TestFloorsAdmin(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	user, _ := e.signedIn("anna", false)
	if r := user.do("GET", "/api/v1/admin/floors", nil); r.status != http.StatusForbidden {
		t.Fatalf("floors as user: %d", r.status)
	}
	if r := admin.do("POST", "/api/v1/admin/floors", map[string]any{"name": " ", "level": 0}); r.status != http.StatusBadRequest {
		t.Fatalf("empty name: %d", r.status)
	}
	if r := admin.do("POST", "/api/v1/admin/floors", map[string]any{"name": "Mond", "level": 1000}); r.status != http.StatusBadRequest {
		t.Fatalf("level out of range: %d", r.status)
	}
	og := admin.do("POST", "/api/v1/admin/floors", map[string]any{"name": "OG", "level": 1})
	eg := admin.do("POST", "/api/v1/admin/floors", map[string]any{"name": "EG", "level": 0})
	if og.status != http.StatusCreated || eg.status != http.StatusCreated {
		t.Fatalf("create: %s %s", og.raw, eg.raw)
	}
	ogID, egID := og.body["id"].(string), eg.body["id"].(string)
	if r := admin.do("PATCH", "/api/v1/admin/floors/"+ogID, map[string]any{"name": "Obergeschoss"}); r.status != 200 || r.body["name"] != "Obergeschoss" || r.body["level"] != float64(1) {
		t.Fatalf("patch: %d %s", r.status, r.raw)
	}
	if r := admin.do("PATCH", "/api/v1/admin/floors/nope", map[string]any{"name": "X"}); r.status != http.StatusNotFound {
		t.Fatalf("patch unknown: %d", r.status)
	}
	area := admin.do("POST", "/api/v1/admin/areas", map[string]any{"name": "Bad", "floor_id": ogID})
	if area.status != http.StatusCreated || area.body["floor_id"] != ogID {
		t.Fatalf("area on floor: %d %s", area.status, area.raw)
	}
	areaID := area.body["id"].(string)
	if r := admin.do("POST", "/api/v1/admin/areas", map[string]any{"name": "X", "floor_id": "nope"}); r.status != http.StatusBadRequest {
		t.Fatalf("area on unknown floor: %d", r.status)
	}
	admin.do("POST", "/api/v1/admin/areas", map[string]any{"name": "Küche", "floor_id": egID})
	r := admin.do("GET", "/api/v1/admin/areas", nil)
	areas, floors := listOf(r, "areas"), listOf(r, "floors")
	if len(areas) != 2 || areas[0]["name"] != "Küche" || len(floors) != 2 || floors[0]["id"] != egID {
		t.Fatalf("list: %s", r.raw)
	}
	if r := admin.do("PATCH", "/api/v1/admin/areas/"+areaID, map[string]any{"floor_id": nil}); r.status != 200 || r.body["floor_id"] != nil {
		t.Fatalf("clear floor: %d %s", r.status, r.raw)
	}
	admin.do("PATCH", "/api/v1/admin/areas/"+areaID, map[string]any{"floor_id": ogID})
	if r := admin.do("DELETE", "/api/v1/admin/floors/"+ogID, nil); r.status != http.StatusNoContent {
		t.Fatalf("delete: %d", r.status)
	}
	r = admin.do("GET", "/api/v1/admin/areas", nil)
	for _, a := range listOf(r, "areas") {
		if a["id"] == areaID && a["floor_id"] != nil {
			t.Fatalf("area keeps deleted floor: %s", r.raw)
		}
	}
	got := map[string]bool{}
	for _, en := range e.auditEntries() {
		got[en.Action] = true
	}
	for _, a := range []string{"floor.create", "floor.update", "floor.delete", "area.update"} {
		if !got[a] {
			t.Errorf("not audited: %s", a)
		}
	}
}

// TestAreasCarryVisibleFloors: /areas names the floors of the visible
// areas only.
func TestAreasCarryVisibleFloors(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	b, uid := e.signedIn("anna", false)
	eg, _ := e.devices.CreateFloor(ctx, "EG", 0, "")
	kg, _ := e.devices.CreateFloor(ctx, "Keller", -1, "")
	kitchen, _ := e.devices.CreateAreaOnFloor(ctx, "Küche", eg.ID)
	cellar, _ := e.devices.CreateAreaOnFloor(ctx, "Vorrat", kg.ID)
	d1, _ := e.simDevice("lamp", capOf("lamp.l", "light", devices.CapLight))
	d2, _ := e.simDevice("pump", capOf("pump.p", "power", devices.CapSwitch))
	for d, a := range map[string]string{d1: kitchen.ID, d2: cellar.ID} {
		if err := e.devices.UpdateDevice(ctx, d, devices.DevicePatch{AreaID: &a}); err != nil {
			t.Fatal(err)
		}
	}
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetDevice, TargetID: d1, Level: policy.LevelView})
	r := b.do("GET", "/api/v1/areas", nil)
	areas, floors := listOf(r, "areas"), listOf(r, "floors")
	if r.status != 200 || len(areas) != 1 || areas[0]["floor_id"] != eg.ID || len(floors) != 1 || floors[0]["name"] != "EG" {
		t.Fatalf("/areas: %d %s", r.status, r.raw)
	}
}
