package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"smarthome/internal/devices"
)

const mobileApp1 = "0b3a6f0e-1d2c-4b5a-9c7d-8e9f0a1b2c3d"
const mobileApp2 = "7c1d2e3f-4a5b-4c6d-8e7f-90a1b2c3d4e5"

func mobileBody(name, app string) map[string]any {
	return map[string]any{"name": name, "model": "iPhone17,1", "os_version": "26.1", "app_version": "0.1.0", "app_id": app}
}

// appClient is the app: Bearer only, no cookie, no Origin.
func (e *env) appClient() *browser {
	b := e.browser()
	b.origin = ""
	return b
}

func bearer(token string) []string { return []string{"Authorization", "Bearer " + token} }

func (e *env) registerApp(b *browser, name, app string) (id, token string) {
	e.t.Helper()
	r := b.do("POST", "/api/v1/mobile/devices", mobileBody(name, app))
	if r.status != http.StatusCreated {
		e.t.Fatalf("register: %d %s", r.status, r.raw)
	}
	return r.body["device_id"].(string), r.body["token"].(string)
}

// setHome makes a Bereich "Wohnung" (radius 100 m) around the point the
// primary one: the home of the phones.
func (e *env) setHome(lat, lon float64) {
	e.t.Helper()
	r := 100
	if _, err := e.devices.CreateZone(context.Background(), devices.ZoneInput{Name: "Wohnung", Latitude: &lat, Longitude: &lon, RadiusM: &r, IsPrimary: true}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) mobileState(deviceID, key string) map[string]any {
	e.t.Helper()
	capID, err := e.devices.CapabilityBySource(context.Background(), devices.MobileAppPluginID, deviceID+":"+key)
	if err != nil {
		e.t.Fatal(err)
	}
	st, err := e.devices.State(context.Background(), capID)
	if err != nil {
		e.t.Fatal(err)
	}
	var m map[string]any
	_ = json.Unmarshal(st.Reported, &m)
	return m
}

func report(loc map[string]any) map[string]any { return map[string]any{"location": loc} }

func fix(lat, lon, acc float64, at time.Time) map[string]any {
	return map[string]any{"latitude": lat, "longitude": lon, "accuracy_m": acc, "timestamp": at.UTC().Format(time.RFC3339)}
}

func TestMobileRegister(t *testing.T) {
	e := newEnv(t)
	e.setHome(52.5, 13.4)
	user, uid := e.signedIn("anna", false)

	r := user.do("POST", "/api/v1/mobile/devices", mobileBody("Annas iPhone", mobileApp1))
	if r.status != http.StatusCreated {
		t.Fatalf("register: %d %s", r.status, r.raw)
	}
	id, token := r.body["device_id"].(string), r.body["token"].(string)
	// The format the app validates.
	idRe := regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`) // a URL path segment
	tokRe := regexp.MustCompile(`^[A-Za-z0-9_.~+/=-]{1,512}$`)
	if !idRe.MatchString(id) || !tokRe.MatchString(token) || !strings.HasPrefix(token, "shm_") || len(token) < 40 {
		t.Fatalf("id %q token %q", id, token)
	}
	if r.body["report_interval_s"] != float64(900) {
		t.Fatalf("interval %v", r.body["report_interval_s"])
	}
	zones := r.body["zones"].([]any)
	if len(zones) != 1 {
		t.Fatalf("zones %v", zones)
	}
	z := zones[0].(map[string]any)
	if z["id"] == "home" || z["id"] == "" || z["home"] != true || z["primary"] != true || z["radius_m"] != float64(100) || z["latitude"] != 52.5 || z["longitude"] != 13.4 || z["name"] != "Wohnung" {
		t.Fatalf("zone %v", z)
	}
	if cc := r.header.Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("Cache-Control %q", cc)
	}

	// The list of the user's apps has no token and shows the device.
	l := user.do("GET", "/api/v1/me/mobile-devices", nil)
	devs := listOf(l, "devices")
	if len(devs) != 1 || devs[0]["id"] != id || devs[0]["name"] != "Annas iPhone" || devs[0]["online"] != false || strings.Contains(string(l.raw), token) {
		t.Fatalf("list: %s", l.raw)
	}
	// Another user sees nothing of it.
	other, _ := e.signedIn("bob", false)
	if devs := listOf(other.do("GET", "/api/v1/me/mobile-devices", nil), "devices"); len(devs) != 0 {
		t.Fatalf("bob sees %v", devs)
	}

	// The device appears in the owner's device list, not in bob's.
	if !strings.Contains(string(user.do("GET", "/api/v1/devices", nil).raw), "Annas iPhone") {
		t.Fatal("owner does not see the device")
	}
	if strings.Contains(string(other.do("GET", "/api/v1/devices", nil).raw), "Annas iPhone") {
		t.Fatal("bob sees the device")
	}
	_ = uid

	// Registering again: same device, new token, the old one is dead.
	r2 := user.do("POST", "/api/v1/mobile/devices", mobileBody("Annas iPhone 2", mobileApp1))
	if r2.status != http.StatusCreated || r2.body["device_id"] != id || r2.body["token"] == token {
		t.Fatalf("re-register: %d %s", r2.status, r2.raw)
	}
	app := e.appClient()
	if r := app.do("GET", "/api/v1/mobile/devices/"+id+"/zones", nil, bearer(token)...); r.status != 401 {
		t.Fatalf("old token: %d", r.status)
	}
	if r := app.do("GET", "/api/v1/mobile/devices/"+id+"/zones", nil, bearer(r2.body["token"].(string))...); r.status != 200 {
		t.Fatalf("new token: %d %s", r.status, r.raw)
	}
	// A second installation is a second device.
	id2, _ := e.registerApp(user, "iPad", mobileApp2)
	if id2 == id {
		t.Fatal("same device for another app_id")
	}
}

func TestMobileRegisterAuth(t *testing.T) {
	e := newEnv(t)
	user, uid := e.signedIn("anna", false)

	// Anonymous: 401. Session without Origin: 403 (like any unsafe request).
	if r := e.appClient().do("POST", "/api/v1/mobile/devices", mobileBody("x", mobileApp1)); r.status != 403 && r.status != 401 {
		t.Fatalf("anonymous: %d", r.status)
	}
	noOrigin := e.browser()
	noOrigin.login("anna", pw)
	noOrigin.origin = ""
	if r := noOrigin.do("POST", "/api/v1/mobile/devices", mobileBody("x", mobileApp1)); r.status != 403 {
		t.Fatalf("session without Origin: %d %s", r.status, r.raw)
	}
	if r := user.do("POST", "/api/v1/mobile/devices", mobileBody("x", mobileApp1), "Origin", "https://evil.example"); r.status != 403 {
		t.Fatalf("foreign Origin: %d", r.status)
	}

	// An unrestricted API token of the user may register (no Origin).
	ctx := context.Background()
	tok, _, err := e.ids.CreateToken(ctx, uid, "script", json.RawMessage(`{"read_only":false,"targets":[],"metrics":false}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	app := e.appClient()
	r := app.do("POST", "/api/v1/mobile/devices", mobileBody("Per Token", mobileApp1), bearer(tok)...)
	if r.status != http.StatusCreated {
		t.Fatalf("bearer: %d %s", r.status, r.raw)
	}
	// Restricted tokens may not.
	for name, scope := range map[string]string{
		"read only": `{"read_only":true,"targets":[],"metrics":false}`,
		"targets":   `{"read_only":false,"targets":[{"kind":"area","id":"x"}],"metrics":false}`,
	} {
		restricted, _, err := e.ids.CreateToken(ctx, uid, name, json.RawMessage(scope), nil)
		if err != nil {
			t.Fatal(err)
		}
		if r := app.do("POST", "/api/v1/mobile/devices", mobileBody("x", mobileApp2), bearer(restricted)...); r.status != 403 {
			t.Errorf("%s token: %d %s", name, r.status, r.raw)
		}
	}
}

func TestMobileRegisterValidation(t *testing.T) {
	e := newEnv(t)
	user, _ := e.signedIn("anna", false)
	for name, body := range map[string]map[string]any{
		"empty name":      mobileBody(" ", mobileApp1),
		"name too long":   mobileBody(strings.Repeat("n", 65), mobileApp1),
		"bad app id":      mobileBody("x", "123"),
		"missing app id":  {"name": "x"},
		"unknown field":   {"name": "x", "app_id": mobileApp1, "admin": true},
		"name not string": {"name": 5, "app_id": mobileApp1},
	} {
		if r := user.do("POST", "/api/v1/mobile/devices", body); r.status != 400 || r.errCode() != "invalid_input" {
			t.Errorf("%s: %d %s", name, r.status, r.raw)
		}
	}
}

func TestMobileReport(t *testing.T) {
	e := newEnv(t)
	e.setHome(52.5, 13.4)
	anna, _ := e.signedIn("anna", false)
	bob, _ := e.signedIn("bob", false)
	idA, tokA := e.registerApp(anna, "A", mobileApp1)
	idB, tokB := e.registerApp(bob, "B", mobileApp2)
	app := e.appClient()
	url := func(id string) string { return "/api/v1/mobile/devices/" + id + "/report" }

	now := time.Now()
	r := app.do("POST", url(idA), map[string]any{
		"location":    fix(52.5, 13.4, 35, now.Add(-5*time.Second)),
		"battery":     map[string]any{"level": 82, "state": "charging"},
		"app_version": "0.1.1", "os_version": "26.2",
	}, bearer(tokA)...)
	if r.status != 200 || r.body["report_interval_s"] != float64(900) || len(r.body["zones"].([]any)) != 1 {
		t.Fatalf("report: %d %s", r.status, r.raw)
	}
	if e.mobileState(idA, "presence")["on"] != true || e.mobileState(idA, "zone")["value"] != "home" ||
		e.mobileState(idA, "battery")["value"] != float64(82) || e.mobileState(idA, "battery_state")["value"] != "charging" ||
		e.mobileState(idA, "connectivity")["on"] != true || e.mobileState(idA, "last_report")["value"] == nil {
		t.Fatal("states after the report")
	}
	if l := listOf(anna.do("GET", "/api/v1/me/mobile-devices", nil), "devices"); l[0]["online"] != true || l[0]["app_version"] != "0.1.1" || l[0]["zone"] != "home" {
		t.Fatalf("list after report: %v", l)
	}

	// Token scoping: A's token cannot report for B (and the reverse), a
	// device token cannot do anything else, a user's API token is no device token.
	for name, c := range map[string]struct {
		path  string
		token string
	}{
		"A's token on B": {url(idB), tokA},
		"B's token on A": {url(idA), tokB},
		"garbage":        {url(idA), "shm_" + strings.Repeat("x", 43)},
		"no token":       {url(idA), ""},
		"unknown device": {url("nope"), tokA},
		"wrong scheme":   {url(idA), "Basic " + tokA},
	} {
		hdr := bearer(c.token)
		if c.token == "" {
			hdr = nil
		}
		if name == "wrong scheme" {
			hdr = []string{"Authorization", c.token}
		}
		// Without a Bearer header the Origin check answers first (403).
		want := 401
		if hdr == nil || name == "wrong scheme" {
			want = 403
		}
		if r := app.do("POST", c.path, map[string]any{}, hdr...); r.status != want {
			t.Errorf("%s: %d %s", name, r.status, r.raw)
		}
	}
	if bState := e.mobileState(idB, "zone"); bState != nil {
		t.Fatalf("B was reported for: %v", bState)
	}
	for _, p := range []string{"/api/v1/devices", "/api/v1/me", "/api/v1/admin/users", "/api/v1/mobile/devices/" + idB + "/zones", "/api/v1/ws"} {
		if r := app.do("GET", p, nil, bearer(tokA)...); r.status == 200 && p != "/api/v1/ws" {
			t.Errorf("device token opens %s", p)
		}
	}
	if r := app.do("POST", "/api/v1/mobile/devices", mobileBody("x", mobileApp2), bearer(tokA)...); r.status != 401 {
		t.Errorf("device token registers: %d", r.status)
	}
	// A session cookie is no credential for a report.
	if r := anna.do("POST", url(idA), map[string]any{}); r.status != 401 {
		t.Errorf("session on report: %d", r.status)
	}

	// Validation.
	for name, body := range map[string]map[string]any{
		"future":        report(fix(52.5, 13.4, 5, time.Now().Add(10*time.Minute))),
		"bad latitude":  report(fix(95, 13.4, 5, now)),
		"bad longitude": report(fix(52.5, 200, 5, now)),
		"bad accuracy":  report(fix(52.5, 13.4, -5, now)),
		"no timestamp":  report(map[string]any{"latitude": 1.0, "longitude": 1.0, "accuracy_m": 1.0}),
		"bad time":      report(map[string]any{"latitude": 1.0, "longitude": 1.0, "accuracy_m": 1.0, "timestamp": "yesterday"}),
		"level 120":     {"battery": map[string]any{"level": 120}},
		"state":         {"battery": map[string]any{"state": "boom"}},
		"unknown field": {"foo": 1},
	} {
		if r := app.do("POST", url(idA), body, bearer(tokA)...); r.status != 400 || r.errCode() != "invalid_input" {
			t.Errorf("%s: %d %s", name, r.status, r.raw)
		}
	}
	if e.mobileState(idA, "zone")["value"] != "home" {
		t.Fatal("an invalid report changed the zone")
	}

	// A stale position is ignored (200), a newer one counts.
	if r := app.do("POST", url(idA), report(fix(53.5, 13.4, 10, now.Add(-time.Hour))), bearer(tokA)...); r.status != 200 {
		t.Fatalf("stale: %d", r.status)
	}
	if e.mobileState(idA, "zone")["value"] != "home" {
		t.Fatal("a stale position moved the zone")
	}
	if r := app.do("POST", url(idA), report(fix(53.5, 13.4, 10, now)), bearer(tokA)...); r.status != 200 {
		t.Fatalf("newer: %d", r.status)
	}
	if e.mobileState(idA, "zone")["value"] != "away" || e.mobileState(idA, "presence")["on"] != false {
		t.Fatal("a newer position did not count")
	}

	// Zones endpoint.
	zr := app.do("GET", "/api/v1/mobile/devices/"+idA+"/zones", nil, bearer(tokA)...)
	if zr.status != 200 || len(listOf(zr, "zones")) != 1 {
		t.Fatalf("zones: %d %s", zr.status, zr.raw)
	}
}

func TestMobileReportRateLimit(t *testing.T) {
	e := newEnv(t)
	anna, _ := e.signedIn("anna", false)
	idA, tokA := e.registerApp(anna, "A", mobileApp1)
	idB, tokB := e.registerApp(anna, "B", mobileApp2)
	app := e.appClient()
	path := "/api/v1/mobile/devices/" + idA + "/report"
	for i := range 60 {
		if r := app.do("POST", path, map[string]any{}, bearer(tokA)...); r.status != 200 {
			t.Fatalf("report %d: %d %s", i, r.status, r.raw)
		}
	}
	r := app.do("POST", path, map[string]any{}, bearer(tokA)...)
	if r.status != http.StatusTooManyRequests || r.errCode() != "rate_limited" || r.header.Get("Retry-After") == "" {
		t.Fatalf("61st report: %d %s", r.status, r.raw)
	}
	// Per device: the other one is not affected.
	if r := app.do("POST", "/api/v1/mobile/devices/"+idB+"/report", map[string]any{}, bearer(tokB)...); r.status != 200 {
		t.Fatalf("other device: %d", r.status)
	}
	// After the minute the budget is back (a rejected client waits a full minute).
	e.rateClock.add(2 * time.Minute)
	if r := app.do("POST", path, map[string]any{}, bearer(tokA)...); r.status != 200 {
		t.Fatalf("after the minute: %d", r.status)
	}
}

func TestMobileRemove(t *testing.T) {
	e := newEnv(t)
	anna, _ := e.signedIn("anna", false)
	bob, _ := e.signedIn("bob", false)
	admin, _ := e.signedIn("root", true)
	app := e.appClient()
	del := func(id string) string { return "/api/v1/mobile/devices/" + id }

	idA, tokA := e.registerApp(anna, "A", mobileApp1)
	idB, tokB := e.registerApp(bob, "B", mobileApp1)

	// Another user cannot remove it (and learns nothing), nor can anonymous.
	if r := bob.do("DELETE", del(idA), nil); r.status != 404 {
		t.Fatalf("other user: %d", r.status)
	}
	if r := app.do("DELETE", del(idA), nil); r.status != 403 { // no Origin, no Bearer
		t.Fatalf("anonymous: %d", r.status)
	}
	anon := e.browser()
	if r := anon.do("DELETE", del(idA), nil); r.status != 401 {
		t.Fatalf("anonymous with Origin: %d", r.status)
	}
	// Another device's token cannot.
	if r := app.do("DELETE", del(idA), nil, bearer(tokB)...); r.status != 401 {
		t.Fatalf("other device token: %d", r.status)
	}
	if r := app.do("POST", "/api/v1/mobile/devices/"+idA+"/report", map[string]any{}, bearer(tokA)...); r.status != 200 {
		t.Fatalf("device untouched: %d", r.status)
	}

	// The owner removes it with the session: 401 for the token afterwards.
	if r := anna.do("DELETE", del(idA), nil); r.status != 204 {
		t.Fatalf("owner: %d %s", r.status, r.raw)
	}
	if r := app.do("POST", "/api/v1/mobile/devices/"+idA+"/report", map[string]any{}, bearer(tokA)...); r.status != 401 {
		t.Fatalf("report after delete: %d", r.status)
	}
	if r := anna.do("DELETE", del(idA), nil); r.status != 404 {
		t.Fatalf("twice: %d", r.status)
	}
	if strings.Contains(string(anna.do("GET", "/api/v1/devices", nil).raw), "iPhone") {
		t.Fatal("device still listed")
	}

	// An administrator removes anyone's.
	if r := admin.do("DELETE", del(idB), nil); r.status != 204 {
		t.Fatalf("admin: %d %s", r.status, r.raw)
	}
	// The device token signs out of the app.
	idC, tokC := e.registerApp(anna, "C", mobileApp2)
	if r := app.do("DELETE", del(idC), nil, bearer(tokC)...); r.status != 204 {
		t.Fatalf("device token: %d %s", r.status, r.raw)
	}
	if r := app.do("GET", del(idC)+"/zones", nil, bearer(tokC)...); r.status != 401 {
		t.Fatalf("zones after sign-out: %d", r.status)
	}

	// Audit: register and remove, by whom; never a token.
	got := map[string]int{}
	for _, en := range e.auditEntries() {
		if strings.HasPrefix(en.Action, "mobile.") {
			got[en.Action]++
		}
		raw, _ := json.Marshal(en)
		for _, tok := range []string{tokA, tokB, tokC} {
			if strings.Contains(string(raw), tok) {
				t.Fatalf("token in audit entry %s", raw)
			}
		}
	}
	if got["mobile.register"] != 3 || got["mobile.remove"] != 3 {
		t.Fatalf("audit %v", got)
	}
}

func TestMobileAdminDeleteDeviceRevokesToken(t *testing.T) {
	e := newEnv(t)
	anna, _ := e.signedIn("anna", false)
	admin, _ := e.signedIn("root", true)
	id, tok := e.registerApp(anna, "A", mobileApp1)
	capID, err := e.devices.CapabilityBySource(context.Background(), devices.MobileAppPluginID, id+":presence")
	if err != nil {
		t.Fatal(err)
	}
	c, _ := e.devices.GetCapability(context.Background(), capID)
	if r := admin.do("DELETE", "/api/v1/admin/devices/"+c.DeviceID, nil); r.status != 204 {
		t.Fatalf("delete device: %d %s", r.status, r.raw)
	}
	if r := e.appClient().do("POST", "/api/v1/mobile/devices/"+id+"/report", map[string]any{}, bearer(tok)...); r.status != 401 {
		t.Fatalf("token after the device was deleted: %d", r.status)
	}
}

func TestMobileDeletedOrDisabledUserLosesDevices(t *testing.T) {
	e := newEnv(t)
	anna, aid := e.signedIn("anna", false)
	admin, _ := e.signedIn("root", true)
	id, tok := e.registerApp(anna, "A", mobileApp1)
	app := e.appClient()
	if r := admin.do("PATCH", "/api/v1/admin/users/"+aid, map[string]any{"disabled": true}); r.status != 200 {
		t.Fatalf("disable: %d %s", r.status, r.raw)
	}
	if r := app.do("POST", "/api/v1/mobile/devices/"+id+"/report", map[string]any{}, bearer(tok)...); r.status != 401 {
		t.Fatalf("disabled user's device: %d", r.status)
	}
	if r := admin.do("DELETE", "/api/v1/admin/users/"+aid, nil); r.status != 204 {
		t.Fatalf("delete user: %d", r.status)
	}
	if _, err := e.devices.CapabilityBySource(context.Background(), devices.MobileAppPluginID, id+":presence"); err == nil {
		t.Fatal("registry device of a deleted user remains")
	}
}

func TestMobileTokenNeverInResponsesOrLogs(t *testing.T) {
	e := newEnv(t)
	e.setHome(52.5, 13.4)
	anna, _ := e.signedIn("anna", false)
	id, tok := e.registerApp(anna, "A", mobileApp1)
	app := e.appClient()
	var all strings.Builder
	for _, r := range []result{
		app.do("POST", "/api/v1/mobile/devices/"+id+"/report", report(fix(52.5, 13.4, 5, time.Now())), bearer(tok)...),
		app.do("GET", "/api/v1/mobile/devices/"+id+"/zones", nil, bearer(tok)...),
		anna.do("GET", "/api/v1/me/mobile-devices", nil),
		anna.do("GET", "/api/v1/devices", nil),
	} {
		all.Write(r.raw)
	}
	if strings.Contains(all.String(), tok) || strings.Contains(all.String(), tok[4:]) {
		t.Fatal("token in a later response")
	}
	// The device's ID is the only thing that identifies it in the registry.
	var n int
	if err := e.db.QueryRow(fmt.Sprintf(`SELECT COUNT(*) FROM mobile_devices WHERE token_hash LIKE '%%%s%%'`, tok[4:12])).Scan(&n); err != nil || n != 0 {
		t.Fatalf("token stored in plain text: %d %v", n, err)
	}
}
