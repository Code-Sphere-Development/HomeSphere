package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/events"
	"smarthome/internal/identity"
	"smarthome/internal/plugins"
	"smarthome/internal/policy"
	"smarthome/internal/secrets"
	"smarthome/internal/settings"
	"smarthome/internal/store"
)

// These tests run the real plugin binary under the core's plugin host and
// device registry.

var (
	buildOnce sync.Once
	binDir    string
	buildErr  error
)

// pluginBinary builds cmd/plugin-hass once per test run.
func pluginBinary(t *testing.T) string {
	t.Helper()
	buildOnce.Do(func() {
		binDir, buildErr = os.MkdirTemp("", "hassbin")
		if buildErr != nil {
			return
		}
		cmd := exec.Command("go", "build", "-o", filepath.Join(binDir, "plugin-hass"), ".")
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
		out, err := cmd.CombinedOutput()
		if err != nil {
			buildErr = &buildError{err, string(out)}
		}
	})
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	return filepath.Join(binDir, "plugin-hass")
}

type buildError struct {
	err error
	out string
}

func (e *buildError) Error() string { return "build plugin-hass: " + e.err.Error() + "\n" + e.out }

func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	code := m.Run()
	if binDir != "" {
		os.RemoveAll(binDir)
	}
	os.Exit(code)
}

type hostEnv struct {
	db   *store.DB
	reg  *devices.Registry
	host *plugins.Host
}

// newHostEnv sets up the core (store, policy, registry, plugin host) with
// plugins/hass and the freshly built binary as its only plugin.
func newHostEnv(t *testing.T) *hostEnv {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(filepath.Join(t.TempDir(), "d.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	bus := events.New()
	ident := identity.NewService(db, bus)
	pst := policy.NewStore(db, bus)
	eng := policy.NewEngine(pst, policy.NewIdentityLookup(ident), nil)
	engCtx, cancel := context.WithCancel(ctx)
	engDone := make(chan struct{})
	go func() { eng.Run(engCtx); close(engDone) }()
	t.Cleanup(func() { cancel(); <-engDone })
	reg := devices.NewRegistry(db, bus, eng, pst)
	box, err := secrets.LoadOrCreate(filepath.Join(t.TempDir(), "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	st := settings.New(db)
	plugins.RegisterSettings(st)
	devices.RegisterSettings(st)

	// Unix socket paths are limited to 104 bytes on macOS; t.TempDir is too long.
	root, err := os.MkdirTemp("/tmp", "hh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	dir := filepath.Join(root, "p", "hass")
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("..", "..", "plugins", "hass"))); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(dir, "plugin-hass")) // a local make build
	if err := os.Symlink(pluginBinary(t), filepath.Join(dir, "plugin-hass")); err != nil {
		t.Fatal(err)
	}
	host := plugins.NewHost(plugins.HostConfig{
		BundledDirs: []string{filepath.Join(root, "p")},
		RunDir:      filepath.Join(root, "run"),
		DataDir:     filepath.Join(root, "data"),
		DB:          db,
		Settings:    st,
	}, reg, box, bus, plugins.ExecLauncher{})
	if err := host.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Stop)
	return &hostEnv{db: db, reg: reg, host: host}
}

func (e *hostEnv) status(t *testing.T) plugins.PluginStatus {
	t.Helper()
	for _, s := range e.host.List(context.Background()) {
		if s.ID == "hass" {
			return s
		}
	}
	t.Fatal("hass plugin not discovered")
	return plugins.PluginStatus{}
}

func (e *hostEnv) configure(t *testing.T, url, token string) {
	t.Helper()
	ctx := context.Background()
	cfg, _ := json.Marshal(map[string]string{"url": url, "token": token})
	if err := e.host.SetConfig(ctx, "hass", cfg); err != nil {
		t.Fatal(err)
	}
	if err := e.host.Enable(ctx, "hass"); err != nil {
		t.Fatal(err)
	}
}

func (e *hostEnv) count(t *testing.T, query string) int {
	t.Helper()
	var n int
	if err := e.db.QueryRow(query).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestHostReadyWhileHAUnreachable(t *testing.T) {
	e := newHostEnv(t)
	if s := e.status(t); s.Builtin || s.Enabled {
		t.Fatalf("hass must be neither builtin nor enabled by default: %+v", s)
	}
	f := newFakeHA(t)
	f.setDown(true)
	start := time.Now()
	e.configure(t, f.url(), f.token)
	waitFor(t, "plugin ready", func() bool { return e.status(t).Status == plugins.StatusReady })
	t.Logf("ready after %s with HA unreachable", time.Since(start))
	f.setDown(false)
	waitFor(t, "devices imported after HA came up", func() bool {
		return e.count(t, `SELECT count(*) FROM plugin_devices WHERE plugin_id = 'hass'`) == 10
	})
	if s := e.status(t); s.Status != plugins.StatusReady || s.Restarts24h != 0 {
		t.Errorf("status = %+v", s)
	}
}

// TestInitialImportThroughHost measures the initial import of a synthetic
// installation of Collin's size through the real plugin host and registry.
func TestInitialImportThroughHost(t *testing.T) {
	e := newHostEnv(t)
	f := newFakeHA(t)
	areas, devs, ents, states := syntheticRegistry(220, 1900)
	f.setResult("config/area_registry/list", areas)
	f.setResult("config/device_registry/list", devs)
	f.setResult("config/entity_registry/list", ents)
	f.setResult("get_states", states)

	start := time.Now()
	e.configure(t, f.url(), f.token)
	var devicesAt time.Duration
	waitAvailable := func() bool {
		if devicesAt == 0 && e.count(t, `SELECT count(*) FROM plugin_devices WHERE plugin_id = 'hass'`) == 220 {
			devicesAt = time.Since(start)
		}
		return e.count(t, `SELECT count(*) FROM capability_sources cs JOIN capability_state st
			ON st.capability_id = cs.capability_id WHERE cs.plugin_id = 'hass' AND st.availability = 'available'`) == 1900
	}
	limit := 60 * time.Second
	if raceEnabled { // the race detector slows the core's SQLite path down ~30x
		limit = 180 * time.Second
	}
	deadline := time.Now().Add(limit)
	for !waitAvailable() {
		if time.Now().After(deadline) {
			t.Fatalf("import did not finish within %s", limit)
		}
		time.Sleep(20 * time.Millisecond)
	}
	elapsed := time.Since(start)
	t.Logf("initial import through host: 220 devices after %s, 1900 states after %s", devicesAt, elapsed)
	if n := e.count(t, `SELECT count(*) FROM devices`); n != 220 {
		t.Errorf("%d devices in the core, want 220", n)
	}
	if !raceEnabled && elapsed > 10*time.Second {
		t.Errorf("initial import took %s, want < 10s", elapsed)
	}
}
