package api

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/identity"
	"smarthome/internal/plugins"
	"smarthome/internal/policy"
)

// TestCapabilityExceptionHiddenEverywhere (Abnahme 7.11, Funktions-Ausnahme):
// control on a device but none on one of its capabilities – the capability
// is missing from /devices, /devices/{id}, commands and WebSocket.
func TestCapabilityExceptionHiddenEverywhere(t *testing.T) {
	e := newEnv(t)
	b, uid := e.signedIn("anna", false)
	dev, caps := e.simDevice("plug", capOf("plug.power", "power", devices.CapSwitch), capOf("plug.energy", "energy", devices.CapSensor))
	power, energy := caps["plug.power"], caps["plug.energy"]
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetDevice, TargetID: dev, Level: policy.LevelControl})
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetCapability, TargetID: energy, Level: policy.LevelNone})

	r := b.do("GET", "/api/v1/devices", nil)
	list := listOf(r, "devices")
	if r.status != 200 || len(list) != 1 || !slices.Equal(capIDsIn(list[0]), []string{power}) {
		t.Fatalf("/devices: %d %s", r.status, r.raw)
	}
	if lv := list[0]["capabilities"].([]any)[0].(map[string]any)["level"]; lv != "control" {
		t.Fatalf("level %v", lv)
	}
	r = b.do("GET", "/api/v1/devices/"+dev, nil)
	if r.status != 200 || !slices.Equal(capIDsIn(r.body), []string{power}) {
		t.Fatalf("/devices/{id}: %d %s", r.status, r.raw)
	}
	if r := b.do("POST", "/api/v1/capabilities/"+energy+"/command", map[string]any{"name": "turn_on"}); r.status != 404 {
		t.Fatalf("command on hidden capability: %d %s", r.status, r.raw)
	}
	if r := b.do("GET", "/api/v1/capabilities/"+energy+"/snapshot", nil); r.status != 404 {
		t.Fatalf("snapshot of hidden capability: %d", r.status)
	}

	ws := b.ws()
	ack := ws.subscribe(1, power, energy)
	if ack["rejected"] != float64(1) {
		t.Fatalf("ack %v, want rejected 1", ack)
	}
	e.publishState(energy, dev, `{"value":1}`)
	e.publishState(power, dev, `{"on":true}`)
	if m := ws.expect("state"); m["capability_id"] != power {
		t.Fatalf("state for %v, want only %s", m["capability_id"], power)
	}
}

func TestDevicesNotVisibleWithoutGrant(t *testing.T) {
	e := newEnv(t)
	b, _ := e.signedIn("anna", false)
	dev, _ := e.simDevice("plug", capOf("plug.power", "power", devices.CapSwitch))
	if r := b.do("GET", "/api/v1/devices", nil); r.status != 200 || len(listOf(r, "devices")) != 0 {
		t.Fatalf("/devices: %d %s", r.status, r.raw)
	}
	if r := b.do("GET", "/api/v1/devices/"+dev, nil); r.status != 404 {
		t.Fatalf("/devices/{id}: %d", r.status)
	}
	if r := e.browser().do("GET", "/api/v1/devices", nil); r.status != 401 {
		t.Fatalf("anonymous: %d", r.status)
	}
}

func TestAreasOnlyWithVisibleDevices(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	b, uid := e.signedIn("anna", false)
	kitchen, _ := e.devices.CreateArea(ctx, "Küche")
	cellar, _ := e.devices.CreateArea(ctx, "Keller")
	d1, _ := e.simDevice("lamp", capOf("lamp.l", "light", devices.CapLight))
	d2, _ := e.simDevice("pump", capOf("pump.p", "power", devices.CapSwitch))
	for d, a := range map[string]string{d1: kitchen.ID, d2: cellar.ID} {
		if err := e.devices.UpdateDevice(ctx, d, devices.DevicePatch{AreaID: &a}); err != nil {
			t.Fatal(err)
		}
	}
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetDevice, TargetID: d1, Level: policy.LevelView})
	r := b.do("GET", "/api/v1/areas", nil)
	areas := listOf(r, "areas")
	if r.status != 200 || len(areas) != 1 || areas[0]["id"] != kitchen.ID || areas[0]["name"] != "Küche" {
		t.Fatalf("/areas: %d %s", r.status, r.raw)
	}
}

// TestCommandErrors maps the command path's outcomes to HTTP.
func TestCommandErrors(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	b, uid := e.signedIn("anna", false)
	admin, _ := e.signedIn("admin", true)
	dev, caps := e.simDevice("door", capOf("door.lock", "lock", devices.CapLock), capOf("door.light", "light", devices.CapLight))
	lock, light := caps["door.lock"], caps["door.light"]
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetCapability, TargetID: lock, Level: policy.LevelControl})
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetCapability, TargetID: light, Level: policy.LevelView})
	cmd := func(c *browser, capID string, body map[string]any) result {
		return c.do("POST", "/api/v1/capabilities/"+capID+"/command", body)
	}

	if r := cmd(b, lock, map[string]any{"name": "unlock"}); r.status != 409 || r.errCode() != CodeConfirmationRequired {
		t.Fatalf("without confirm: %d %s", r.status, r.raw)
	}
	r := cmd(b, lock, map[string]any{"name": "unlock", "confirm": true})
	if r.status != 200 || r.body["pending"] != true || len(r.body["skipped"].([]any)) != 0 {
		t.Fatalf("with confirm: %d %s", r.status, r.raw)
	}
	if got := e.dispatched.sent(); !slices.Equal(got, []string{"door.lock:unlock"}) {
		t.Fatalf("dispatched %v", got)
	}
	if r := cmd(b, light, map[string]any{"name": "turn_on"}); r.status != 403 || r.errCode() != CodeForbidden {
		t.Fatalf("view only: %d %s", r.status, r.raw)
	}
	if r := cmd(b, lock, map[string]any{"name": "explode", "confirm": true}); r.status != 400 || r.errCode() != CodeInvalidInput {
		t.Fatalf("unknown command: %d %s", r.status, r.raw)
	}
	if r := cmd(b, lock, map[string]any{}); r.status != 400 {
		t.Fatalf("no name: %d", r.status)
	}

	// A plugin's own message is for administrators only.
	e.dispatched.setErr(&plugins.PluginError{PluginID: "sim", Code: "jammed", Message: "bolt stuck at 3mm"})
	r = cmd(b, lock, map[string]any{"name": "lock", "confirm": true})
	if r.status != 502 || r.errCode() != "plugin_jammed" || strings.Contains(string(r.raw), "bolt") {
		t.Fatalf("plugin error for user: %d %s", r.status, r.raw)
	}
	r = cmd(admin, lock, map[string]any{"name": "lock", "confirm": true})
	if r.status != 502 || r.errCode() != "plugin_jammed" || !strings.Contains(string(r.raw), "bolt stuck") {
		t.Fatalf("plugin error for admin: %d %s", r.status, r.raw)
	}
	// A plugin cannot answer with the core's codes.
	for code, want := range map[string]string{"account_locked": "plugin_account_locked", "Bad Code!": "plugin_error", "": "plugin_error"} {
		e.dispatched.setErr(&plugins.PluginError{PluginID: "sim", Code: code})
		if r := cmd(b, lock, map[string]any{"name": "lock", "confirm": true}); r.status != 502 || r.errCode() != want {
			t.Fatalf("plugin code %q: %d %s, want %s", code, r.status, r.raw, want)
		}
	}
	e.dispatched.setErr(nil)

	if err := e.devices.ApplyStateFromPlugin(ctx, "sim", "door.lock", devices.AvailUnavailable, "", nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if r := cmd(b, lock, map[string]any{"name": "lock", "confirm": true}); r.status != 503 || r.errCode() != CodeUnavailable {
		t.Fatalf("unavailable: %d %s", r.status, r.raw)
	}
	_ = dev
}

// TestCommandPINAndLock: a capability requiring a PIN; a wrong PIN is
// pin_invalid, a locked account account_locked (423).
func TestCommandPINAndLock(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	b, uid := e.signedIn("anna", false)
	_, caps := e.simDevice("gate", capOf("gate.sw", "power", devices.CapSwitch))
	sw := caps["gate.sw"]
	yes := true
	if err := e.devices.UpdateCapability(ctx, sw, devices.CapabilityPatch{RequirePIN: &yes}); err != nil {
		t.Fatal(err)
	}
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetCapability, TargetID: sw, Level: policy.LevelControl})
	if err := e.ids.SetPIN(ctx, uid, "4711"); err != nil {
		t.Fatal(err)
	}
	cmd := func(pin string) result {
		return b.do("POST", "/api/v1/capabilities/"+sw+"/command", map[string]any{"name": "turn_on", "pin": pin})
	}
	if r := cmd("0000"); r.status != 403 || r.errCode() != CodePINInvalid {
		t.Fatalf("wrong PIN: %d %s", r.status, r.raw)
	}
	if r := cmd("4711"); r.status != 200 {
		t.Fatalf("right PIN: %d %s", r.status, r.raw)
	}
	for i := 0; i < 5; i++ {
		if _, err := e.ids.RecordFailure(ctx, uid, identity.FailurePIN, identity.ClientProof{}); err != nil {
			t.Fatal(err)
		}
	}
	if r := cmd("4711"); r.status != 423 || r.errCode() != CodeAccountLocked {
		t.Fatalf("locked: %d %s", r.status, r.raw)
	}
}

func TestSnapshot(t *testing.T) {
	e := newEnv(t)
	b, uid := e.signedIn("anna", false)
	other, _ := e.signedIn("bob", false)
	dev, caps := e.simDevice("cam", capOf("cam.c", "camera", devices.CapCamera))
	cam := caps["cam.c"]
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetDevice, TargetID: dev, Level: policy.LevelView})
	png := []byte("\x89PNG\r\n\x1a\nfake")
	e.plugins.mu.Lock()
	e.plugins.snapshot, e.plugins.snapshotType = png, "image/png"
	e.plugins.mu.Unlock()

	r := b.do("GET", "/api/v1/capabilities/"+cam+"/snapshot", nil)
	if r.status != 200 || string(r.raw) != string(png) || r.header.Get("Content-Type") != "image/png" ||
		r.header.Get("Cache-Control") != "no-store" || r.header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("snapshot: %d %v", r.status, r.header)
	}
	if r := other.do("GET", "/api/v1/capabilities/"+cam+"/snapshot", nil); r.status != 404 {
		t.Fatalf("without grant: %d", r.status)
	}
	for _, ct := range []string{"text/html", "image/svg+xml", ""} {
		e.plugins.mu.Lock()
		e.plugins.snapshotType = ct
		e.plugins.mu.Unlock()
		if r := b.do("GET", "/api/v1/capabilities/"+cam+"/snapshot", nil); r.status != 502 || r.errCode() != CodeInvalidUpstream {
			t.Fatalf("content type %q: %d %s", ct, r.status, r.raw)
		}
	}
}

func TestDeviceViewJSON(t *testing.T) {
	e := newEnv(t)
	b, uid := e.signedIn("anna", false)
	dev, caps := e.simDevice("lamp", capOf("lamp.l", "light", devices.CapLight))
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetAll, Level: policy.LevelView})
	if err := e.devices.ApplyStateFromPlugin(context.Background(), "sim", "lamp.l", devices.AvailAvailable, "",
		json.RawMessage(`{"on":true}`), time.Now()); err != nil {
		t.Fatal(err)
	}
	r := b.do("GET", "/api/v1/devices/"+dev, nil)
	c := r.body["capabilities"].([]any)[0].(map[string]any)
	st := c["state"].(map[string]any)
	if r.body["id"] != dev || r.body["area"] != nil || c["id"] != caps["lamp.l"] || c["type"] != "light" ||
		c["display_type"] != "light" || c["level"] != "view" || st["availability"] != "available" ||
		st["reported"].(map[string]any)["on"] != true || st["pending"] != false {
		t.Fatalf("view: %s", r.raw)
	}
}

// TestGroupStateHidesInvisibleMembers: a group with a member the user
// cannot see is shown with on/counts/availability over the visible members
// only, in /devices, the WebSocket and command responses.
func TestGroupStateHidesInvisibleMembers(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	b, uid := e.signedIn("anna", false)
	admin, _ := e.signedIn("admin", true)
	_, c1 := e.simDevice("lamp", capOf("lamp.l", "light", devices.CapLight))
	_, c2 := e.simDevice("safe", capOf("safe.l", "light", devices.CapLight))
	visible, hidden := c1["lamp.l"], c2["safe.l"]
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetCapability, TargetID: visible, Level: policy.LevelControl})
	g, err := e.devices.CreateGroup(ctx, "Alle", "", "", []string{visible, hidden})
	if err != nil {
		t.Fatal(err)
	}
	gd, _ := e.devices.GetDevice(ctx, g.ID)
	gcap := gd.Capabilities[0].ID
	if err := e.devices.ApplyStateFromPlugin(ctx, "sim", "safe.l", devices.AvailAvailable, "", json.RawMessage(`{"on":true}`), time.Now()); err != nil {
		t.Fatal(err)
	}
	groupReported := func(br *browser) map[string]any {
		t.Helper()
		r := br.do("GET", "/api/v1/devices/"+g.ID, nil)
		if r.status != 200 {
			t.Fatalf("group: %d %s", r.status, r.raw)
		}
		return r.body["capabilities"].([]any)[0].(map[string]any)["state"].(map[string]any)["reported"].(map[string]any)
	}
	if rep := groupReported(b); rep["on"] != false || rep["on_count"] != float64(0) || rep["member_count"] != float64(1) {
		t.Fatalf("user sees %v", rep)
	}
	if rep := groupReported(admin); rep["on"] != true || rep["on_count"] != float64(1) || rep["member_count"] != float64(2) {
		t.Fatalf("admin sees %v", rep)
	}

	ws := b.ws()
	ws.subscribe(1, gcap)
	// The hidden member changes, as the first change after subscribing and
	// again: nothing reaches the user.
	for _, rep := range []string{`{"on":false}`, `{"on":true}`} {
		if err := e.devices.ApplyStateFromPlugin(ctx, "sim", "safe.l", devices.AvailAvailable, "", json.RawMessage(rep), time.Now()); err != nil {
			t.Fatal(err)
		}
		if msgs := ws.collect(300 * time.Millisecond); len(msgs) != 0 {
			t.Fatalf("hidden member change visible: %v", msgs)
		}
		ws = b.ws() // collect closed the connection
		ws.subscribe(1, gcap)
	}
	// The visible member turns on: the group as the user sees it.
	if err := e.devices.ApplyStateFromPlugin(ctx, "sim", "lamp.l", devices.AvailAvailable, "", json.RawMessage(`{"on":true}`), time.Now()); err != nil {
		t.Fatal(err)
	}
	msgs := ws.collect(500 * time.Millisecond)
	if len(msgs) == 0 {
		t.Fatal("no group state")
	}
	for _, m := range msgs {
		rep := m["reported"].(map[string]any)
		if m["capability_id"] != gcap || rep["member_count"] != float64(1) {
			t.Fatalf("ws group state %v", m)
		}
	}
	if last := msgs[len(msgs)-1]["reported"].(map[string]any); last["on"] != true || last["on_count"] != float64(1) {
		t.Fatalf("last group state %v", last)
	}

	r := b.do("POST", "/api/v1/capabilities/"+gcap+"/command", map[string]any{"name": "turn_off"})
	if r.status != 200 {
		t.Fatalf("group command: %d %s", r.status, r.raw)
	}
	if _, ok := r.body["skipped_hidden"]; ok || len(r.body["skipped"].([]any)) != 0 {
		t.Fatalf("command response reveals hidden members: %s", r.raw)
	}
}

// TestDeviceViewCommands: every capability lists the commands the core
// accepts for it: a leaf those of its type (none for sensors), a group
// those offered over the members the caller can see.
func TestDeviceViewCommands(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	b, uid := e.signedIn("anna", false)
	admin, _ := e.signedIn("admin", true)
	_, c1 := e.simDevice("plug", capOf("plug.p", "power", devices.CapSwitch))
	_, c2 := e.simDevice("lamp", capOf("lamp.l", "light", devices.CapLight))
	sensorDev, _ := e.simDevice("temp", capOf("temp.t", "temperature", devices.CapSensor))
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetCapability, TargetID: c1["plug.p"], Level: policy.LevelControl})
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetDevice, TargetID: sensorDev, Level: policy.LevelView})
	g, err := e.devices.CreateGroup(ctx, "Alle", "", "", []string{c1["plug.p"], c2["lamp.l"]})
	if err != nil {
		t.Fatal(err)
	}
	commandsOf := func(br *browser, deviceID string) []string {
		t.Helper()
		r := br.do("GET", "/api/v1/devices/"+deviceID, nil)
		if r.status != 200 {
			t.Fatalf("device %s: %d %s", deviceID, r.status, r.raw)
		}
		raw, ok := r.body["capabilities"].([]any)[0].(map[string]any)["commands"].([]any)
		if !ok {
			t.Fatalf("no commands array: %s", r.raw)
		}
		out := []string{}
		for _, c := range raw {
			out = append(out, c.(string))
		}
		return out
	}
	if got := commandsOf(b, sensorDev); len(got) != 0 {
		t.Fatalf("sensor commands %v", got)
	}
	// The visible member is a plug: no brightness for anna; the admin sees the lamp too.
	if got := commandsOf(b, g.ID); !slices.Equal(got, []string{"turn_on", "turn_off", "toggle"}) {
		t.Fatalf("group commands for anna %v", got)
	}
	if got := commandsOf(admin, g.ID); !slices.Contains(got, "set_brightness") || !slices.Contains(got, "turn_on") {
		t.Fatalf("group commands for admin %v", got)
	}
	r := admin.do("GET", "/api/v1/devices", nil)
	for _, d := range listOf(r, "devices") {
		if d["name"] == "lamp" {
			cs := d["capabilities"].([]any)[0].(map[string]any)["commands"].([]any)
			if len(cs) != 6 || cs[3] != "set_brightness" {
				t.Fatalf("lamp commands %v", cs)
			}
		}
	}
}

// A setting (attribute admin_only) is visible with its state to everyone
// who may view it, but offers commands to administrators only; a command
// from a user with control is refused.
func TestAdminOnlyCapabilityOffersNoCommandsToUsers(t *testing.T) {
	e := newEnv(t)
	b, uid := e.signedIn("anna", false)
	admin, _ := e.signedIn("admin", true)
	cal := devices.PluginCapability{ExternalID: "trv.cal", Key: "calibrate", Name: "calibrate", Type: devices.CapButton,
		Attributes: map[string]any{"admin_only": true}}
	dev, c := e.simDevice("trv", cal)
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetDevice, TargetID: dev, Level: policy.LevelControl})
	commands := func(br *browser) []any {
		t.Helper()
		r := br.do("GET", "/api/v1/devices/"+dev, nil)
		if r.status != 200 {
			t.Fatalf("%d %s", r.status, r.raw)
		}
		return r.body["capabilities"].([]any)[0].(map[string]any)["commands"].([]any)
	}
	if got := commands(b); len(got) != 0 {
		t.Errorf("anna is offered %v", got)
	}
	if got := commands(admin); len(got) != 1 || got[0] != "press" {
		t.Errorf("admin is offered %v", got)
	}
	if r := b.do("POST", "/api/v1/capabilities/"+c["trv.cal"]+"/command", map[string]any{"name": "press"}); r.status != 403 {
		t.Errorf("anna's command: %d %s", r.status, r.raw)
	}
}

// The "sources" attribute (the phones behind a person) lists only what the
// viewer may see: a hidden source does not exist for them, not even as an ID.
func TestSourcesAttributeHidesInvisibleCapabilities(t *testing.T) {
	e := newEnv(t)
	b, uid := e.signedIn("anna", false)
	seenDev, seenCaps := e.simDevice("phone-a", capOf("phone-a.loc", "loc", devices.CapSensor))
	_, hiddenCaps := e.simDevice("phone-b", capOf("phone-b.loc", "loc", devices.CapSensor))
	seen, hidden := seenCaps["phone-a.loc"], hiddenCaps["phone-b.loc"]
	person := capOf("person.p", "p", devices.CapBinarySensor)
	person.Attributes = map[string]any{"sources": []string{seen, hidden, "gone"}, "other": 1}
	dev, _ := e.simDevice("person", person)
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetDevice, TargetID: dev, Level: policy.LevelView})
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetDevice, TargetID: seenDev, Level: policy.LevelView})

	r := b.do("GET", "/api/v1/devices/"+dev, nil)
	if r.status != 200 {
		t.Fatalf("/devices/{id}: %d %s", r.status, r.raw)
	}
	attrs := r.body["capabilities"].([]any)[0].(map[string]any)["attributes"].(map[string]any)
	got := []string{}
	for _, v := range attrs["sources"].([]any) {
		got = append(got, v.(string))
	}
	if !slices.Equal(got, []string{seen}) || attrs["other"] != float64(1) {
		t.Fatalf("attributes %v, want sources [%s] and other kept", attrs, seen)
	}
	if strings.Contains(string(r.raw), hidden) {
		t.Fatalf("hidden source leaked: %s", r.raw)
	}
}
