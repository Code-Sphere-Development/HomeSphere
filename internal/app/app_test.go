package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"smarthome/internal/audit"
	"smarthome/internal/devices"
	"smarthome/internal/health"
	"smarthome/internal/identity"
	"smarthome/internal/mqtt"
	"smarthome/internal/paths"
	"smarthome/internal/plugins"
)

// pluginDir holds the fake plugin as plugin "simulator" (manifest and the
// binary built in TestMain).
var pluginDir string

func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	// Apps of different tests must not fight over port 1883.
	os.Setenv(mqtt.EnvListen, "127.0.0.1:0")
	dir, err := os.MkdirTemp("", "shapp")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := 1
	if err := prepareFakePlugin(dir); err != nil {
		fmt.Fprintln(os.Stderr, "prepare fake plugin:", err)
	} else {
		pluginDir = dir
		code = m.Run()
	}
	os.RemoveAll(dir)
	os.Exit(code)
}

// fakePluginManifest is the manifest of the fake plugin under the ID
// "simulator" (the tests below look the plugin up by it).
const fakePluginManifest = `id: simulator
name: {de: Simulator, en: Simulator}
version: 0.1.0
protocol: 1
executable: plugin-simulator
builtin: true
`

// prepareFakePlugin builds the plugin host tests' fake plugin
// (internal/plugins/testdata/fakeplugin) into <dir>/simulator and writes
// its manifest.
func prepareFakePlugin(dir string) error {
	dst := filepath.Join(dir, "simulator")
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dst, "plugin.yaml"), []byte(fakePluginManifest), 0o644); err != nil {
		return err
	}
	cmd := exec.Command("go", "build", "-o", filepath.Join(dst, "plugin-simulator"), "../plugins/testdata/fakeplugin")
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	return cmd.Run()
}

// fakeLauncher starts plugins with ExecLauncher and switches the fake
// plugin's lock and camera on.
type fakeLauncher struct{ plugins.ExecLauncher }

func (l fakeLauncher) Start(ctx context.Context, spec plugins.LaunchSpec) (plugins.Process, error) {
	spec.Env = append(append([]string(nil), spec.Env...), "FAKE_LOCK=1", "FAKE_CAMERA=1")
	return l.ExecLauncher.Start(ctx, spec)
}

// shortTempDir is a temporary directory short enough for the plugin
// sockets below it (Unix socket paths are limited to ~104 bytes; macOS's
// TMPDIR is long).
func shortTempDir(t *testing.T) string {
	t.Helper()
	base := os.TempDir()
	if len(base) > 60 {
		base = "/tmp"
	}
	dir, err := os.MkdirTemp(base, "sha")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

type httpClient struct {
	t    *testing.T
	base string
	c    *http.Client
}

func (h *httpClient) do(method, path string, body any) (int, map[string]any) {
	h.t.Helper()
	var rd io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, h.base+path, rd)
	if err != nil {
		h.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", h.base)
	resp, err := h.c.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func newClient(t *testing.T, base string) *httpClient {
	jar, _ := cookiejar.New(nil)
	return &httpClient{t: t, base: base, c: &http.Client{Jar: jar, Timeout: 10 * time.Second}}
}

// startApp runs an app with the fake plugin (as "simulator") on a free port until the
// test ends and returns it with its base URL.
func startApp(t *testing.T) (*App, string) {
	t.Helper()
	data := shortTempDir(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(Config{
		Layout:     paths.New(data),
		Listener:   ln,
		PluginDirs: []string{pluginDir},
		Dev:        true,
		Launcher:   fakeLauncher{},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Run: %v", err)
			}
		case <-time.After(20 * time.Second):
			t.Error("app did not stop")
		}
	})
	return a, "http://" + ln.Addr().String()
}

func TestAppServesSetupLoginAndMe(t *testing.T) {
	a, base := startApp(t)

	setup := newClient(t, base)
	if st, body := setup.do("GET", "/api/v1/auth/state", nil); st != 200 || body["setup_required"] != true {
		t.Fatalf("state: %d %v", st, body)
	}
	if st, body := setup.do("POST", "/api/v1/auth/setup", map[string]string{
		"username": "collin", "password": "korrekt-pferd-batterie", "display_name": "Collin"}); st != 201 {
		t.Fatalf("setup: %d %v", st, body)
	}

	c := newClient(t, base)
	if st, _ := c.do("GET", "/api/v1/me", nil); st != 401 {
		t.Fatalf("me before login: %d", st)
	}
	if st, body := c.do("POST", "/api/v1/auth/login", map[string]string{
		"username": "collin", "password": "korrekt-pferd-batterie"}); st != 200 {
		t.Fatalf("login: %d %v", st, body)
	}
	st, me := c.do("GET", "/api/v1/me", nil)
	if st != 200 || me["username"] != "collin" || me["is_admin"] != true {
		t.Fatalf("me: %d %v", st, me)
	}

	// The fake plugin was started by the host and reports ready.
	deadline := time.Now().Add(15 * time.Second)
	for {
		if s, lastErr := a.pluginStatus("simulator"); s == plugins.StatusReady {
			break
		} else if time.Now().After(deadline) {
			t.Fatalf("simulator status %q (%s), want ready", s, lastErr)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestNewFailsOnBadDataDir(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(Config{Layout: paths.New(file), Launcher: plugins.ExecLauncher{}}); err == nil {
		t.Fatal("New succeeded on a data directory that is a file")
	}
}

// pluginStatus is the status and last error of plugin id ("" if unknown).
func (a *App) pluginStatus(id string) (string, string) {
	for _, p := range a.host.List(context.Background()) {
		if p.ID == id {
			return p.Status, p.LastError
		}
	}
	return "", ""
}

func TestRunCallsShutdownHooks(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(Config{Layout: paths.New(shortTempDir(t)), Listener: ln, Launcher: plugins.ExecLauncher{}})
	if err != nil {
		t.Fatal(err)
	}
	called := make(chan struct{})
	a.OnShutdown(func() { close(called) })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx) }()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("app did not stop")
	}
	select {
	case <-called:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown hook not called")
	}
}

// TestWrongPINsLockAccount: the devices PIN failure hook is wired to the
// account lockout, and the lock is audited.
func TestWrongPINsLockAccount(t *testing.T) {
	a, err := New(Config{Layout: paths.New(shortTempDir(t)), Launcher: plugins.ExecLauncher{}})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	ctx := context.Background()
	u, err := a.identity.CreateUser(ctx, identity.NewUser{Username: "anna", Password: "korrekt-pferd-batterie"})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.identity.SetPIN(ctx, u.ID, "1234"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		a.pinFailed(ctx, u.ID)
	}
	if _, locked, err := a.identity.LockedUntil(ctx, u.ID); err != nil || !locked {
		t.Fatalf("not locked after 5 wrong PINs: %v", err)
	}
	if _, err := a.identity.CheckPIN(ctx, u.ID, "1234"); !errors.Is(err, identity.ErrAccountLocked) {
		t.Fatalf("PIN checked while locked: %v", err)
	}
	list, _, err := a.audit.List(ctx, audit.Filter{})
	if err != nil || len(list) == 0 || list[0].Action != "auth.lockout" || list[0].Result != "account_locked" {
		t.Fatalf("lockout not audited: %+v %v", list, err)
	}
}

// TestUnlockOffline: the CLI recovery path unlocks an account directly in
// the database (an administrator locked out of the web UI) and audits it
// as the system.
func TestUnlockOffline(t *testing.T) {
	layout := paths.New(shortTempDir(t))
	if err := Unlock(context.Background(), layout, "anna"); err == nil {
		t.Fatal("unlock without database succeeded")
	}
	a, err := New(Config{Layout: layout, Launcher: plugins.ExecLauncher{}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	u, err := a.identity.CreateUser(ctx, identity.NewUser{Username: "anna", Password: "korrekt-pferd-batterie", IsAdmin: true})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if _, err := a.identity.RecordFailure(ctx, u.ID, identity.FailurePassword, identity.ClientProof{}); err != nil {
			t.Fatal(err)
		}
	}
	if err := Unlock(ctx, layout, "nobody"); err == nil {
		t.Fatal("unlock of unknown user succeeded")
	}
	if err := Unlock(ctx, layout, "anna"); err != nil {
		t.Fatal(err)
	}
	if _, locked, err := a.identity.LockedUntil(ctx, u.ID); err != nil || locked {
		t.Fatalf("still locked: %v", err)
	}
	list, _, err := a.audit.List(ctx, audit.Filter{})
	if err != nil || len(list) == 0 || list[0].Action != "user.unlock" || list[0].ActorKind != "system" {
		t.Fatalf("unlock not audited as system: %+v %v", list, err)
	}
	a.Close()
}

// TestShutdownFlushesHistory: state changes still pending in the history
// writer when the app stops are written before the store is closed.
func TestShutdownFlushesHistory(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(Config{Layout: paths.New(shortTempDir(t)), Listener: ln, Launcher: plugins.ExecLauncher{}})
	if err != nil {
		t.Fatal(err)
	}
	bg := context.Background()
	err = a.devices.UpsertFromPlugin(bg, "p", devices.PluginDevice{ExternalID: "d", Name: "d",
		Capabilities: []devices.PluginCapability{{ExternalID: "c", Key: "k", Name: "k", Type: devices.CapSensor}}})
	if err != nil {
		t.Fatal(err)
	}
	var rows int
	a.beforeClose = func() {
		if err := a.db.QueryRow(`SELECT COUNT(*) FROM state_history WHERE reported = '{"v":1}' AND availability = 'available'`).Scan(&rows); err != nil {
			t.Error(err)
		}
	}
	// Reported before Run: the writer subscribed in New, so the event is
	// buffered; the writer flushes once per second, so this change is
	// still pending at cancel. (Other rows, such as the availability the
	// plugin host resets while starting and stopping, depend on goroutine
	// order and are not counted.)
	if err := a.devices.ApplyStateFromPlugin(bg, "p", "c", devices.AvailAvailable, "", json.RawMessage(`{"v":1}`), time.Now()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(bg)
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx) }()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("app did not stop")
	}
	if rows != 1 {
		t.Fatalf(`available state_history rows with {"v":1} at close = %d, want 1`, rows)
	}
}

// TestHealthRuns: the health checks run with the app (the fake plugin's
// capabilities are counted, plugins without isolation are reported) and
// /metrics is served, to API tokens only.
func TestHealthRuns(t *testing.T) {
	a, base := startApp(t)
	deadline := time.Now().Add(15 * time.Second)
	for {
		snap := a.health.Snapshot()
		isolation := false
		for _, p := range snap.Problems {
			isolation = isolation || p.Kind == health.KindPluginIsolationDisabled
		}
		if isolation && snap.Capabilities[devices.AvailAvailable] > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("health snapshot %+v", snap)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if st, _ := newClient(t, base).do("GET", "/metrics", nil); st != http.StatusUnauthorized {
		t.Fatalf("metrics anonymous: %d", st)
	}
}
