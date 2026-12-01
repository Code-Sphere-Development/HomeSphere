package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/policy"
)

func toJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// TestDisabledDevice: an administrator disables a whole device. It leaves
// health, the user's device list and the command path, stays in the
// administration (flagged), is audited, and comes back when re-enabled.
func TestDisabledDevice(t *testing.T) {
	e := newEnv(t)
	guest, gid := e.signedIn("gast", false)
	admin, _ := e.signedIn("admin", true)
	dev, caps := e.simDevice("lamp", capOf("lamp.l", "light", devices.CapLight))
	capID := caps["lamp.l"]
	e.grant(policy.Grant{UserID: gid, Target: policy.TargetCapability, TargetID: capID, Level: policy.LevelControl})
	e.unavailable("lamp.l")
	e.healthClock.add(3 * time.Minute)
	e.checkHealth()

	problems := func() int {
		t.Helper()
		r := admin.do("GET", "/api/v1/health", nil)
		if r.status != http.StatusOK {
			t.Fatalf("%d %s", r.status, r.raw)
		}
		n := 0
		for _, p := range problemsOf(r) {
			if strings.Contains(toJSON(p), capID) || strings.Contains(toJSON(p), dev) {
				n++
			}
		}
		return n
	}
	if problems() == 0 {
		t.Fatal("the unavailable lamp is a health problem")
	}

	r := admin.do("PATCH", "/api/v1/admin/devices/"+dev, map[string]any{"disabled": true})
	if r.status != 200 || r.body["disabled"] != true {
		t.Fatalf("disable: %d %s", r.status, r.raw)
	}
	e.checkHealth()
	if problems() != 0 {
		t.Fatal("a disabled device raises no health problem")
	}
	if r := guest.do("GET", "/api/v1/devices", nil); r.status != 200 || len(listOf(r, "devices")) != 0 {
		t.Fatalf("user list: %d %s", r.status, r.raw)
	}
	if r := guest.do("POST", "/api/v1/capabilities/"+capID+"/command", map[string]any{"name": "turn_on"}); r.status != http.StatusConflict {
		t.Fatalf("command by a user with control right (409 device_disabled): %d %s", r.status, r.raw)
	}
	if r := admin.do("POST", "/api/v1/capabilities/"+capID+"/command", map[string]any{"name": "turn_on"}); r.status != http.StatusConflict {
		t.Fatalf("command by an administrator: %d %s", r.status, r.raw)
	}
	r = admin.do("GET", "/api/v1/admin/devices", nil)
	list := listOf(r, "devices")
	if r.status != 200 || len(list) != 1 || list[0]["disabled"] != true {
		t.Fatalf("admin list keeps the device: %d %s", r.status, r.raw)
	}

	// Setting the same value again changes nothing and is not audited.
	admin.do("PATCH", "/api/v1/admin/devices/"+dev, map[string]any{"disabled": true})
	r = admin.do("PATCH", "/api/v1/admin/devices/"+dev, map[string]any{"disabled": false})
	if r.status != 200 || r.body["disabled"] != false {
		t.Fatalf("enable: %d %s", r.status, r.raw)
	}
	e.checkHealth()
	if problems() == 0 {
		t.Fatal("re-enabled: the problem is back")
	}
	if r := guest.do("GET", "/api/v1/devices", nil); len(listOf(r, "devices")) != 1 {
		t.Fatalf("re-enabled: user list %s", r.raw)
	}

	count := map[string]int{}
	for _, en := range e.auditEntries() {
		if en.Action == "device.disable" || en.Action == "device.enable" {
			count[en.Action]++
			if en.TargetID != dev || !en.SecurityRelevant {
				t.Fatalf("audit entry %+v", en)
			}
		}
	}
	if count["device.disable"] != 1 || count["device.enable"] != 1 {
		t.Fatalf("audit: %v", count)
	}
}
