package app

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"

	"smarthome/internal/paths"
	"smarthome/internal/plugins"
)

const guestPassword = "korrekt-pferd-batterie"

// mustStatus fails the test unless the request answered want.
func (h *httpClient) mustStatus(want int, method, path string, body any) map[string]any {
	h.t.Helper()
	st, out := h.do(method, path, body)
	if st != want {
		h.t.Fatalf("%s %s: %d (want %d) %v", method, path, st, want, out)
	}
	return out
}

func errCode(body map[string]any) string {
	e, _ := body["error"].(map[string]any)
	c, _ := e["code"].(string)
	return c
}

// signInAdmin sets up the first administrator, signs in and enrolls TOTP.
func signInAdmin(t *testing.T, base string) *httpClient {
	t.Helper()
	admin := newClient(t, base)
	admin.mustStatus(201, "POST", "/api/v1/auth/setup", map[string]string{"username": "collin", "password": guestPassword})
	admin.mustStatus(200, "POST", "/api/v1/auth/login", map[string]string{"username": "collin", "password": guestPassword})
	begin := admin.mustStatus(200, "POST", "/api/v1/me/totp/begin", nil)
	code, err := totp.GenerateCodeCustom(begin["secret"].(string), time.Now(),
		totp.ValidateOpts{Period: 30, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1})
	if err != nil {
		t.Fatal(err)
	}
	admin.mustStatus(200, "POST", "/api/v1/me/totp/confirm", map[string]string{"code": code})
	return admin
}

// simDevices waits until the simulator's devices are imported and returns
// device and first capability ID by device name.
func simDevices(t *testing.T, admin *httpClient, names ...string) (map[string]string, map[string]string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		devs, caps := map[string]string{}, map[string]string{}
		_, body := admin.do("GET", "/api/v1/admin/devices", nil)
		list, _ := body["devices"].([]any)
		for _, it := range list {
			d := it.(map[string]any)
			name := d["name"].(string)
			devs[name] = d["id"].(string)
			if cs, _ := d["capabilities"].([]any); len(cs) > 0 {
				caps[name] = cs[0].(map[string]any)["id"].(string)
			}
		}
		complete := true
		for _, n := range names {
			complete = complete && devs[n] != "" && caps[n] != ""
		}
		if complete {
			return devs, caps
		}
		if time.Now().After(deadline) {
			t.Fatalf("simulator devices %v not imported: %v", names, body)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestGuestScenarioAPI (Abnahme 7.11) through the real app with the
// simulator: the role Gast may control sim-lock and see nothing of
// sim-camera; the guest's device list lacks the camera, its snapshot is a
// 404, unlocking needs a confirmation and is audited.
func TestGuestScenarioAPI(t *testing.T) {
	_, base := startApp(t)
	admin := signInAdmin(t, base)
	devs, caps := simDevices(t, admin, "Simulator Lock", "Simulator Camera")
	lockDev, lockCap := devs["Simulator Lock"], caps["Simulator Lock"]
	camDev, camCap := devs["Simulator Camera"], caps["Simulator Camera"]

	role := admin.mustStatus(201, "POST", "/api/v1/admin/roles", map[string]any{"name": "Gast"})
	roleID := role["id"].(string)
	admin.mustStatus(201, "POST", "/api/v1/admin/grants", map[string]any{"role_id": roleID, "target_kind": "device",
		"target_id": lockDev, "level": "control"})
	admin.mustStatus(201, "POST", "/api/v1/admin/grants", map[string]any{"role_id": roleID, "target_kind": "device",
		"target_id": camDev, "level": "none"})
	guestUser := admin.mustStatus(201, "POST", "/api/v1/admin/users", map[string]any{"username": "gast",
		"password": guestPassword, "role_ids": []string{roleID}})

	guest := newClient(t, base)
	guest.mustStatus(200, "POST", "/api/v1/auth/login", map[string]string{"username": "gast", "password": guestPassword})
	list := guest.mustStatus(200, "GET", "/api/v1/devices", nil)
	var seen []string
	for _, it := range list["devices"].([]any) {
		seen = append(seen, it.(map[string]any)["id"].(string))
	}
	if len(seen) != 1 || seen[0] != lockDev {
		t.Fatalf("guest devices %v, want only the lock %s (camera %s)", seen, lockDev, camDev)
	}
	if st, _ := guest.do("GET", "/api/v1/capabilities/"+camCap+"/snapshot", nil); st != 404 {
		t.Fatalf("guest snapshot: %d, want 404", st)
	}
	if st, body := guest.do("POST", "/api/v1/capabilities/"+lockCap+"/command", map[string]any{"name": "unlock"}); st != 409 ||
		errCode(body) != "confirmation_required" {
		t.Fatalf("unlock without confirm: %d %v", st, body)
	}
	guest.mustStatus(200, "POST", "/api/v1/capabilities/"+lockCap+"/command", map[string]any{"name": "unlock", "confirm": true})

	audit := admin.mustStatus(200, "GET", "/api/v1/admin/audit?target_id="+url.QueryEscape(lockCap), nil)
	entries, _ := audit["entries"].([]any)
	found := false
	for _, it := range entries {
		e := it.(map[string]any)
		if e["action"] == "command" && e["actor_id"] == guestUser["id"] && e["result"] == "ok" && e["security_relevant"] == true {
			found = true
		}
	}
	if !found {
		t.Fatalf("unlock not audited: %v", audit)
	}
	// The administrator still sees the camera snapshot.
	if st, _ := admin.do("GET", "/api/v1/capabilities/"+camCap+"/snapshot", nil); st != 200 {
		t.Fatalf("admin snapshot: %d", st)
	}
}

// TestPINLockoutThroughCommandAPI: wrong PINs on a capability that needs
// one count toward the account lock (devices PIN hook → identity lockout);
// once locked, the command API answers 423 account_locked.
func TestPINLockoutThroughCommandAPI(t *testing.T) {
	_, base := startApp(t)
	admin := signInAdmin(t, base)
	devs, caps := simDevices(t, admin, "Simulator Lock")
	lockDev, lockCap := devs["Simulator Lock"], caps["Simulator Lock"]
	guestUser := admin.mustStatus(201, "POST", "/api/v1/admin/users", map[string]any{"username": "gast", "password": guestPassword})
	admin.mustStatus(201, "POST", "/api/v1/admin/grants", map[string]any{"user_id": guestUser["id"], "target_kind": "device",
		"target_id": lockDev, "level": "control"})
	admin.mustStatus(200, "PATCH", "/api/v1/admin/capabilities/"+lockCap, map[string]any{"require_pin": true})

	guest := newClient(t, base)
	guest.mustStatus(200, "POST", "/api/v1/auth/login", map[string]string{"username": "gast", "password": guestPassword})
	guest.mustStatus(204, "POST", "/api/v1/me/pin", map[string]string{"password": guestPassword, "pin": "4711"})
	cmd := func(pin string) (int, map[string]any) {
		return guest.do("POST", "/api/v1/capabilities/"+lockCap+"/command", map[string]any{"name": "lock", "confirm": true, "pin": pin})
	}
	for i := 0; i < 5; i++ {
		if st, body := cmd("0000"); st != 403 || errCode(body) != "pin_invalid" {
			t.Fatalf("wrong PIN %d: %d %v", i+1, st, body)
		}
	}
	if st, body := cmd("4711"); st != 423 || errCode(body) != "account_locked" {
		t.Fatalf("after 5 wrong PINs: %d %v, want 423 account_locked", st, body)
	}
}

// TestShutdownClosesWebSockets: stopping the app closes open WebSockets
// with 1001 and waits for their run loops before the store is closed.
func TestShutdownClosesWebSockets(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(Config{Layout: paths.New(shortTempDir(t)), Listener: ln, PluginDirs: []string{pluginDir},
		Launcher: plugins.ExecLauncher{}})
	if err != nil {
		t.Fatal(err)
	}
	openAtClose := -1
	a.beforeClose = func() { openAtClose = a.api.OpenWebSockets() }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx) }()
	base := "http://" + ln.Addr().String()
	admin := signInAdmin(t, base)

	dctx, dcancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer dcancel()
	conn, _, err := websocket.Dial(dctx, "ws"+strings.TrimPrefix(base, "http")+"/api/v1/ws",
		&websocket.DialOptions{HTTPClient: admin.c, HTTPHeader: http.Header{"Origin": {base}}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if err := conn.Write(dctx, websocket.MessageText, []byte(`{"id":1,"type":"subscribe","capability_ids":[]}`)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := conn.Read(dctx); err != nil {
		t.Fatalf("ack: %v", err)
	}

	cancel()
	rctx, rcancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer rcancel()
	_, _, err = conn.Read(rctx)
	if websocket.CloseStatus(err) != websocket.StatusGoingAway {
		t.Fatalf("close status %v (%v), want 1001", websocket.CloseStatus(err), err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("app did not stop")
	}
	if openAtClose != 0 {
		t.Fatalf("%d WebSocket handlers still running when the store was closed", openAtClose)
	}
}
