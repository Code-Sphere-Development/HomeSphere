package plugins

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginpb"
	"smarthome/internal/audit"
	"smarthome/internal/devices"
	"smarthome/internal/events"
	"smarthome/internal/identity"
	"smarthome/internal/policy"
	"smarthome/internal/secrets"
	"smarthome/internal/settings"
	"smarthome/internal/store"
)

// fakeBin is the test plugin, built once in TestMain.
var fakeBin string

func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	dir, err := os.MkdirTemp("", "shfp")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	// Readable by every user: under isolation the plugin runs as its own UID.
	if err := os.Chmod(dir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fakeBin = filepath.Join(dir, "fakeplugin")
	cmd := exec.Command("go", "build", "-o", fakeBin, "./testdata/fakeplugin")
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "build fake plugin:", err)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// shortTempDir returns a temporary directory short enough for Unix socket
// paths below it (macOS limits them to 104 bytes; t.TempDir is too long).
func shortTempDir(t *testing.T) string {
	t.Helper()
	base := os.TempDir()
	if len(base) > 60 {
		base = "/tmp"
	}
	dir, err := os.MkdirTemp(base, "sh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// testLauncher starts plugins with ExecLauncher and adds per-plugin
// environment variables that control the fake plugin.
type testLauncher struct {
	ExecLauncher
	env map[string][]string
}

func (l *testLauncher) Start(ctx context.Context, spec LaunchSpec) (Process, error) {
	spec.Env = append(append([]string(nil), spec.Env...), l.env[spec.PluginID]...)
	return l.ExecLauncher.Start(ctx, spec)
}

// fakeSpec describes one plugin directory of a test.
type fakeSpec struct {
	id      string
	name    LocalizedText // default: the id in both languages
	builtin bool          // builtin plugins are enabled on discovery
	env     []string
	schema  string // config schema; empty: none
	extra   string // further manifest lines (needs: …)
	origin  Origin // directory the plugin is placed in (default bundled)
	version string // default 1.0.0
}

// Plugin directories below a test's root, by origin.
var originDirs = map[Origin]string{OriginBundled: "p", OriginManual: "m", OriginMarket: "market"}

// writeFakePlugin creates the directory of plugin s below root (in the
// directory of its origin) with the fake plugin as its executable.
func writeFakePlugin(t *testing.T, root string, s fakeSpec) {
	t.Helper()
	origin := s.origin
	if origin == "" {
		origin = OriginBundled
	}
	dir := filepath.Join(root, originDirs[origin], s.id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(fakeBin, filepath.Join(dir, "fakeplugin")); err != nil && !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	name := s.name
	if name == nil {
		name = LocalizedText{"de": s.id, "en": s.id}
	}
	version := s.version
	if version == "" {
		version = "1.0.0"
	}
	m := fmt.Sprintf("id: %s\nname: {de: %q, en: %q}\nversion: %s\nprotocol: 1\nexecutable: fakeplugin\nbuiltin: %t\n"+
		"ui:\n  actions: [{id: echo, min: control}]\n", s.id, name["de"], name["en"], version, s.builtin)
	m += s.extra
	if s.schema != "" {
		m += "config_schema: schema.json\n"
		if err := os.WriteFile(filepath.Join(dir, "schema.json"), []byte(s.schema), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(m), 0o644); err != nil {
		t.Fatal(err)
	}
}

type env struct {
	db       *store.DB
	bus      *events.Bus
	reg      *devices.Registry
	ident    *identity.Service
	box      *secrets.Box
	settings *settings.Service
	host     *Host
	admin    policy.Actor
	root     string // the plugin directories (originDirs) are below it
}

func newEnv(t *testing.T, specs ...fakeSpec) *env {
	t.Helper()
	return newEnvWithLauncher(t, nil, specs...)
}

// newEnvWithLauncher is newEnv with a launcher made by mk from the test's
// data directory (whose layout is the core's: <root>/run/plugins for the
// sockets, <root>/plugins for the plugins' data); nil uses testLauncher.
func newEnvWithLauncher(t *testing.T, mk func(root string) Launcher, specs ...fakeSpec) *env {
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
	RegisterSettings(st)
	devices.RegisterSettings(st)
	audit.RegisterSettings(st)

	root := shortTempDir(t)
	tl := &testLauncher{env: map[string][]string{}}
	for _, s := range specs {
		writeFakePlugin(t, root, s)
		tl.env[s.id] = s.env
	}
	var launcher Launcher = tl
	if mk != nil {
		launcher = mk(root)
	}
	host := NewHost(HostConfig{
		BundledDirs: []string{filepath.Join(root, originDirs[OriginBundled])},
		ManualDirs:  []string{filepath.Join(root, originDirs[OriginManual])},
		MarketDir:   filepath.Join(root, originDirs[OriginMarket]),
		RunDir:      filepath.Join(root, "run", "plugins"),
		DataDir:     filepath.Join(root, "plugins"),
		DB:          db,
		Settings:    st,
	}, reg, box, bus, launcher)

	u, err := ident.CreateUser(ctx, identity.NewUser{Username: "admin", DisplayName: "Admin", Kind: identity.KindPerson, IsAdmin: true})
	if err != nil {
		t.Fatal(err)
	}
	reg.ConfigureCommands(devices.CommandConfig{Dispatcher: host, Audit: audit.New(db), PINs: ident, Settings: st})
	return &env{db: db, bus: bus, reg: reg, ident: ident, box: box, settings: st, host: host,
		admin: policy.Actor{Kind: policy.ActorUser, UserID: u.ID}, root: root}
}

func (e *env) start(t *testing.T) {
	t.Helper()
	if err := e.host.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.host.Stop)
}

func (e *env) status(t *testing.T, id string) PluginStatus {
	t.Helper()
	for _, s := range e.host.List(context.Background()) {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("plugin %s not listed", id)
	return PluginStatus{}
}

// capState returns the state of the capability the plugin knows as extCapID.
func (e *env) capState(pluginID, extCapID string) (string, devices.CapState, bool) {
	var capID string
	err := e.db.QueryRow(`SELECT capability_id FROM capability_sources WHERE plugin_id = ? AND external_capability_id = ?`,
		pluginID, extCapID).Scan(&capID)
	if err != nil {
		return "", devices.CapState{}, false
	}
	st, err := e.reg.State(context.Background(), capID)
	if err != nil {
		return "", devices.CapState{}, false
	}
	return capID, st, true
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (e *env) waitReady(t *testing.T, id string) {
	t.Helper()
	waitFor(t, id+" ready", func() bool { return e.status(t, id).Status == StatusReady })
}

func (e *env) waitReported(t *testing.T, pluginID, extCapID string, avail devices.Availability, reported string) string {
	t.Helper()
	var capID string
	waitFor(t, fmt.Sprintf("%s/%s %s %s", pluginID, extCapID, avail, reported), func() bool {
		id, st, ok := e.capState(pluginID, extCapID)
		capID = id
		return ok && st.Availability == avail && string(st.Reported) == reported
	})
	return capID
}

func TestHostEndToEndWithFakePlugin(t *testing.T) {
	e := newEnv(t, fakeSpec{id: "fake", builtin: true})
	e.start(t)
	ctx := context.Background()

	e.waitReady(t, "fake")
	capID := e.waitReported(t, "fake", "cap1", devices.AvailAvailable, `{"on":false}`)

	if _, err := e.reg.Execute(ctx, e.admin, capID, devices.Command{Name: "turn_on"}, devices.ExecOptions{}); err != nil {
		t.Fatalf("execute: %v", err)
	}
	e.waitReported(t, "fake", "cap1", devices.AvailAvailable, `{"on":true}`)

	out, err := e.host.Action(ctx, "fake", "echo", json.RawMessage(`{"x":1}`))
	if err != nil || string(out) != `{"x":1}` {
		t.Fatalf("action: %s, %v", out, err)
	}
	if _, err := e.host.Action(ctx, "fake", "undeclared", nil); !errors.Is(err, ErrUnknownAction) {
		t.Fatalf("undeclared action: %v", err)
	}
	img, ct, err := e.host.Snapshot(ctx, "fake", "cap1")
	if err != nil || string(img) != "snapshot:cap1" || ct != "image/png" {
		t.Fatalf("snapshot: %q %q %v", img, ct, err)
	}
	var pe *PluginError
	if err := e.host.Dispatch(ctx, "fake", "cap1", devices.Command{Name: "explode"}); !errors.As(err, &pe) || pe.Code != "unknown_command" {
		t.Fatalf("plugin error: %v", err)
	}
	if err := e.host.Dispatch(ctx, "nope", "cap1", devices.Command{Name: "turn_on"}); !errors.Is(err, devices.ErrUnavailable) {
		t.Fatalf("unknown plugin: %v", err)
	}
}

func TestPluginCrashRestartsWithBackoff(t *testing.T) {
	e := newEnv(t, fakeSpec{id: "fake", builtin: true, env: []string{"FAKE_CRASH=once"}})
	var (
		mu             sync.Mutex
		sleeps         []time.Duration
		sawUnavailable bool
	)
	e.host.sleep = func(ctx context.Context, d time.Duration) error {
		_, st, ok := e.capState("fake", "cap1")
		mu.Lock()
		sleeps = append(sleeps, d)
		sawUnavailable = ok && st.Availability == devices.AvailUnavailable
		mu.Unlock()
		return ctx.Err()
	}
	e.start(t)

	waitFor(t, "restart", func() bool {
		s := e.status(t, "fake")
		return s.Status == StatusReady && s.Restarts24h == 1
	})
	e.waitReported(t, "fake", "cap1", devices.AvailAvailable, `{"on":false}`)

	mu.Lock()
	defer mu.Unlock()
	if len(sleeps) != 1 || sleeps[0] != time.Second {
		t.Fatalf("backoff sleeps %v, want [1s]", sleeps)
	}
	if !sawUnavailable {
		t.Fatal("capability not unavailable while the plugin was down")
	}
	var n int
	if err := e.db.QueryRow(`SELECT restarts_24h FROM plugins WHERE id = 'fake'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("restarts_24h in db = %d, %v", n, err)
	}
	// Ready again: the crash is over, its message no longer shown (restarts_24h tells it).
	if s := e.status(t, "fake"); s.LastError != "" {
		t.Fatalf("last error after recovery %q", s.LastError)
	}
}

func TestCoreKeepsRunningWhenPluginHangs(t *testing.T) {
	e := newEnv(t, fakeSpec{id: "fake", builtin: true, env: []string{"FAKE_HANG_COMMAND=1"}})
	ctx := context.Background()
	if err := e.settings.Set(ctx, SettingCommandTimeout, 300*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	e.start(t)
	e.waitReady(t, "fake")
	capID := e.waitReported(t, "fake", "cap1", devices.AvailAvailable, `{"on":false}`)

	start := time.Now()
	_, err := e.reg.Execute(ctx, e.admin, capID, devices.Command{Name: "turn_on"}, devices.ExecOptions{})
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("execute: %v, want ErrTimeout", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("took %v", d)
	}
	// The host stays usable: other requests are answered, the plugin is
	// still listed as ready.
	if out, err := e.host.Action(ctx, "fake", "echo", json.RawMessage(`"hi"`)); err != nil || string(out) != `"hi"` {
		t.Fatalf("action after hang: %s %v", out, err)
	}
	if s := e.status(t, "fake"); s.Status != StatusReady {
		t.Fatalf("status %s", s.Status)
	}
}

const secretSchema = `{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "type": "object",
  "properties": {
    "host": {"type": "string"},
    "auth": {
      "type": "object",
      "properties": {"token": {"type": "string", "format": "password"}},
      "additionalProperties": false
    }
  },
  "required": ["host"],
  "additionalProperties": false
}`

func TestSecretConfigMasked(t *testing.T) {
	e := newEnv(t, fakeSpec{id: "cfg", schema: secretSchema})
	e.start(t)
	ctx := context.Background()

	if err := e.host.SetConfig(ctx, "cfg", json.RawMessage(`{"host":"h","auth":{"token":"geheim"}}`)); err != nil {
		t.Fatal(err)
	}
	var cfgJSON, secretJSON string
	if err := e.db.QueryRow(`SELECT config_json, secret_fields FROM plugins WHERE id = 'cfg'`).Scan(&cfgJSON, &secretJSON); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(cfgJSON+secretJSON, "geheim") || !strings.Contains(secretJSON, `"v1:`) {
		t.Fatalf("stored config %s / secrets %s", cfgJSON, secretJSON)
	}
	got, err := e.host.GetConfig(ctx, "cfg")
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, got, `{"host":"h","auth":{"token":"********"}}`)

	if err := e.host.SetConfig(ctx, "cfg", json.RawMessage(`{"host":"h2","auth":{"token":"********"}}`)); err != nil {
		t.Fatal(err)
	}
	var secretAfter string
	if err := e.db.QueryRow(`SELECT secret_fields FROM plugins WHERE id = 'cfg'`).Scan(&secretAfter); err != nil {
		t.Fatal(err)
	}
	if secretAfter != secretJSON {
		t.Fatalf("masked value changed the secret: %s -> %s", secretJSON, secretAfter)
	}
	plain, err := e.host.pluginConfig(ctx, "cfg")
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, plain, `{"host":"h2","auth":{"token":"geheim"}}`)

	// Removing the field removes the secret.
	if err := e.host.SetConfig(ctx, "cfg", json.RawMessage(`{"host":"h2"}`)); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.host.GetConfig(ctx, "cfg"); string(got) != `{"host":"h2"}` {
		t.Fatalf("after removal: %s", got)
	}
}

func assertJSON(t *testing.T, got json.RawMessage, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("%s: %v", got, err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	gb, _ := json.Marshal(g)
	wb, _ := json.Marshal(w)
	if string(gb) != string(wb) {
		t.Fatalf("got %s, want %s", gb, wb)
	}
}

func TestConfigSchemaRejectsInvalid(t *testing.T) {
	e := newEnv(t, fakeSpec{id: "cfg", schema: secretSchema}, fakeSpec{id: "free"})
	e.start(t)
	ctx := context.Background()
	if err := e.host.SetConfig(ctx, "cfg", json.RawMessage(`{"host":"ok"}`)); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{`{"host":5}`, `{}`, `{"host":"h","extra":1}`, `[1]`, `"x"`, `not json`,
		`{"host":"h","auth":{"token":5}}`} {
		if err := e.host.SetConfig(ctx, "cfg", json.RawMessage(bad)); !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("%s: %v, want ErrInvalidConfig", bad, err)
		}
	}
	if got, _ := e.host.GetConfig(ctx, "cfg"); string(got) != `{"host":"ok"}` {
		t.Fatalf("config changed by rejected input: %s", got)
	}
	// Without a schema any JSON object is accepted, nothing else.
	if err := e.host.SetConfig(ctx, "free", json.RawMessage(`{"a":[1,2]}`)); err != nil {
		t.Fatal(err)
	}
	if err := e.host.SetConfig(ctx, "free", json.RawMessage(`[1]`)); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("array config: %v", err)
	}
	if err := e.host.SetConfig(ctx, "nope", json.RawMessage(`{}`)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown plugin: %v", err)
	}
}

func TestPluginsStartInParallel(t *testing.T) {
	e := newEnv(t,
		fakeSpec{id: "slow", builtin: true, env: []string{"FAKE_HANG_START=1"}},
		fakeSpec{id: "quick", builtin: true})
	e.start(t)
	e.waitReady(t, "quick")
	if s := e.status(t, "slow"); s.Status != StatusStarting {
		t.Fatalf("slow plugin status %s", s.Status)
	}
}

func TestSessionIdentityFromSocket(t *testing.T) {
	e := newEnv(t, fakeSpec{id: "slow", builtin: true, env: []string{"FAKE_HANG_START=1"}})
	e.start(t)
	sock := filepath.Join(e.host.cfg.RunDir, "slow.sock")
	waitFor(t, "socket", func() bool { _, err := os.Stat(sock); return err == nil })
	fi, err := os.Stat(sock)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode %v", fi.Mode().Perm())
	}

	for name, hello := range map[string]*pluginpb.Hello{
		"other plugin id": {ProtocolVersion: 1, PluginId: "other"},
		"protocol 2":      {ProtocolVersion: 2, PluginId: "slow"},
	} {
		t.Run(name, func(t *testing.T) {
			conn, err := grpc.NewClient("unix://"+sock, grpc.WithTransportCredentials(insecure.NewCredentials()))
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			stream, err := pluginpb.NewCoreClient(conn).Session(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err := stream.Send(&pluginpb.PluginMessage{Msg: &pluginpb.PluginMessage_Hello{Hello: hello}}); err != nil {
				t.Fatal(err)
			}
			_, err = stream.Recv()
			if c := status.Code(err); c != codes.PermissionDenied && c != codes.InvalidArgument {
				t.Fatalf("recv: %v", err)
			}
		})
	}
}

func TestEnableDisable(t *testing.T) {
	e := newEnv(t, fakeSpec{id: "fake", builtin: true})
	e.start(t)
	ctx := context.Background()
	e.waitReady(t, "fake")
	e.waitReported(t, "fake", "cap1", devices.AvailAvailable, `{"on":false}`)

	if err := e.host.Disable(ctx, "fake"); err != nil {
		t.Fatal(err)
	}
	if s := e.status(t, "fake"); s.Enabled || s.Status != StatusDisabled {
		t.Fatalf("after disable: %+v", s)
	}
	e.waitReported(t, "fake", "cap1", devices.AvailUnavailable, `{"on":false}`)
	if err := e.host.Dispatch(ctx, "fake", "cap1", devices.Command{Name: "turn_on"}); !errors.Is(err, devices.ErrUnavailable) {
		t.Fatalf("dispatch to disabled plugin: %v", err)
	}

	if err := e.host.Enable(ctx, "fake"); err != nil {
		t.Fatal(err)
	}
	e.waitReady(t, "fake")
	e.waitReported(t, "fake", "cap1", devices.AvailAvailable, `{"on":false}`)
	if err := e.host.Enable(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("enable unknown: %v", err)
	}
}

func TestListSortedByLanguage(t *testing.T) {
	e := newEnv(t,
		fakeSpec{id: "aa", name: LocalizedText{"de": "Zeta", "en": "Alpha"}},
		fakeSpec{id: "bb", name: LocalizedText{"de": "beta", "en": "Omega"}})
	e.start(t)
	ids := func(lang string) string {
		var out []string
		for _, s := range e.host.List(WithLanguage(context.Background(), lang)) {
			out = append(out, s.ID)
		}
		return strings.Join(out, ",")
	}
	if got := ids("de"); got != "bb,aa" {
		t.Fatalf("de order %s", got)
	}
	if got := ids("en"); got != "aa,bb" {
		t.Fatalf("en order %s", got)
	}
	if got := ids(""); got != "bb,aa" {
		t.Fatalf("default order %s", got)
	}
	if s := e.status(t, "aa"); s.Enabled || s.Status != StatusDisabled {
		t.Fatalf("non-builtin plugin enabled on discovery: %+v", s)
	}
}

// seedAvailable records a device of pluginID as the fake plugin reports it,
// with its capability available – as left behind by an earlier core run.
func (e *env) seedAvailable(t *testing.T, pluginID string) {
	t.Helper()
	ctx := context.Background()
	err := e.reg.UpsertFromPlugin(ctx, pluginID, devices.PluginDevice{ExternalID: "dev1", Name: "Alt " + pluginID,
		Capabilities: []devices.PluginCapability{{ExternalID: "cap1", Key: "power", Name: "Power", Type: devices.CapSwitch}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.reg.ApplyStateFromPlugin(ctx, pluginID, "cap1", devices.AvailAvailable, "", json.RawMessage(`{"on":true}`), time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestAvailabilityResetAtStart(t *testing.T) {
	e := newEnv(t, fakeSpec{id: "off"}) // not builtin: disabled
	e.seedAvailable(t, "off")
	e.seedAvailable(t, "gone") // no manifest any more
	e.start(t)
	for _, id := range []string{"off", "gone"} {
		if _, st, ok := e.capState(id, "cap1"); !ok || st.Availability != devices.AvailUnknown || string(st.Reported) != `{"on":true}` {
			t.Fatalf("%s after start: %+v", id, st)
		}
	}
}

// The core's own helper source is no plugin: a core start must not reset
// its capabilities to unknown.
func TestHelpersAvailabilityKeptAtStart(t *testing.T) {
	e := newEnv(t)
	e.seedAvailable(t, devices.HelpersPluginID)
	e.start(t)
	if _, st, ok := e.capState(devices.HelpersPluginID, "cap1"); !ok || st.Availability != devices.AvailAvailable {
		t.Fatalf("helpers capability after start: %+v", st)
	}
}

func TestServeFailureMarksUnavailable(t *testing.T) {
	e := newEnv(t, fakeSpec{id: "fake", builtin: true})
	e.seedAvailable(t, "fake")
	if err := os.MkdirAll(filepath.Dir(e.host.cfg.RunDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.host.cfg.RunDir, nil, 0o600); err != nil { // RunDir cannot be created
		t.Fatal(err)
	}
	e.start(t)
	waitFor(t, "failed", func() bool { return e.status(t, "fake").Status == StatusFailed })
	e.waitReported(t, "fake", "cap1", devices.AvailUnavailable, `{"on":true}`)
}

// TestReloadStored: an enabled flag written to the database directly (the
// configuration import) is applied by ReloadStored.
func TestReloadStored(t *testing.T) {
	e := newEnv(t, fakeSpec{id: "fake", builtin: true})
	e.start(t)
	ctx := context.Background()
	e.waitReady(t, "fake")
	if _, err := e.db.Exec(`UPDATE plugins SET enabled = 0 WHERE id = 'fake'`); err != nil {
		t.Fatal(err)
	}
	if err := e.host.ReloadStored(ctx, "fake"); err != nil {
		t.Fatal(err)
	}
	if s := e.status(t, "fake"); s.Enabled || s.Status != StatusDisabled {
		t.Fatalf("after disabling import: %+v", s)
	}
	if _, err := e.db.Exec(`UPDATE plugins SET enabled = 1 WHERE id = 'fake'`); err != nil {
		t.Fatal(err)
	}
	if err := e.host.ReloadStored(ctx, "fake"); err != nil {
		t.Fatal(err)
	}
	e.waitReady(t, "fake")
	// Unchanged and enabled: the configuration is sent again (no error).
	if err := e.host.ReloadStored(ctx, "fake"); err != nil {
		t.Fatal(err)
	}
	// Without a manifest there is nothing to apply.
	if err := e.host.ReloadStored(ctx, "not-installed"); err != nil {
		t.Fatal(err)
	}
}

// TestPrepareImportSealsAndKeepsSecrets: imported configurations are
// validated and sealed like SetConfig; null keeps the stored secret.
func TestPrepareImportSealsAndKeepsSecrets(t *testing.T) {
	e := newEnv(t, fakeSpec{id: "cfg", schema: secretSchema})
	e.start(t)
	ctx := context.Background()
	codec := NewConfigCodec(Discover(e.host.cfg.BundledDirs), e.box)
	if ptrs, ok := codec.SecretPointers("cfg"); !ok || fmt.Sprint(ptrs) != "[/auth/token]" {
		t.Fatalf("SecretPointers = %v %v", ptrs, ok)
	}
	imp := func(prep interface {
		PrepareImportTx(context.Context, *sql.Tx, string, map[string]any) (string, string, error)
	}, cfg map[string]any) error {
		return e.db.Tx(ctx, func(tx *sql.Tx) error {
			pub, sec, err := prep.PrepareImportTx(ctx, tx, "cfg", cfg)
			if err != nil {
				return err
			}
			_, err = tx.Exec(`UPDATE plugins SET config_json = ?, secret_fields = ? WHERE id = 'cfg'`, pub, sec)
			return err
		})
	}
	// A plain value is sealed, never stored as given, and masked.
	if err := imp(codec, map[string]any{"host": "h", "auth": map[string]any{"token": "geheim"}}); err != nil {
		t.Fatal(err)
	}
	var cfgJSON, secretJSON string
	if err := e.db.QueryRow(`SELECT config_json, secret_fields FROM plugins WHERE id = 'cfg'`).Scan(&cfgJSON, &secretJSON); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(cfgJSON+secretJSON, "geheim") || !strings.Contains(secretJSON, `"v1:`) {
		t.Fatalf("stored %s / %s", cfgJSON, secretJSON)
	}
	got, _ := e.host.GetConfig(ctx, "cfg")
	assertJSON(t, got, `{"host":"h","auth":{"token":"********"}}`)
	// null (the export's placeholder) keeps it; through the Host as well.
	if err := imp(e.host, map[string]any{"host": "h2", "auth": map[string]any{"token": nil}}); err != nil {
		t.Fatal(err)
	}
	plain, err := e.host.pluginConfig(ctx, "cfg")
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, plain, `{"host":"h2","auth":{"token":"geheim"}}`)
	// Invalid against the schema, unknown plugin.
	if err := imp(codec, map[string]any{"host": 5}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("invalid config: %v", err)
	}
	err = e.db.Tx(ctx, func(tx *sql.Tx) error {
		_, _, err := codec.PrepareImportTx(ctx, tx, "nope", map[string]any{})
		return err
	})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown plugin: %v", err)
	}
}

func TestHostConfigSchema(t *testing.T) {
	e := newEnv(t, fakeSpec{id: "cfg", schema: secretSchema})
	e.start(t)
	schema, tr, err := e.host.ConfigSchema("cfg")
	if err != nil || tr == nil {
		t.Fatalf("schema: %v %v", err, tr)
	}
	assertJSON(t, schema, secretSchema)
	if _, _, err := e.host.ConfigSchema("nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown plugin: %v", err)
	}
}

// camEnv starts a fake plugin with a camera and returns the camera's
// capability ID.
func camEnv(t *testing.T, stream string) (*env, string) {
	t.Helper()
	envs := []string{"FAKE_CAMERA=1"}
	if stream != "" {
		envs = append(envs, "FAKE_STREAM="+stream)
	}
	e := newEnv(t, fakeSpec{id: "fake", builtin: true, env: envs})
	e.start(t)
	e.waitReady(t, "fake")
	var capID string
	waitFor(t, "camera reported", func() bool {
		id, _, ok := e.capState("fake", "cam1")
		capID = id
		return ok
	})
	return e, capID
}

func TestStreamSource(t *testing.T) {
	e, capID := camEnv(t, "hls:http://127.0.0.1:1/live/master.m3u8")
	src, err := e.host.StreamSource(context.Background(), capID)
	if err != nil || src.Kind != StreamHLS || src.URL != "http://127.0.0.1:1/live/master.m3u8" {
		t.Fatalf("stream source: %+v, %v", src, err)
	}
	if d := time.Until(src.ExpiresAt); d < 30*time.Second || d > 2*time.Minute {
		t.Errorf("expires_at %v is not about a minute away", src.ExpiresAt)
	}
	if _, err := e.host.StreamSource(context.Background(), "nope"); !errors.Is(err, devices.ErrNotFound) {
		t.Errorf("unknown capability: %v", err)
	}
}

func TestStreamSourceUnsupportedWithoutStreamer(t *testing.T) {
	e, capID := camEnv(t, "")
	var pe *PluginError
	if _, err := e.host.StreamSource(context.Background(), capID); !errors.As(err, &pe) || pe.Code != "unsupported" {
		t.Fatalf("plugin without Stream: %v", err)
	}
}

func TestStreamSourceRejectsSchemeKindMismatch(t *testing.T) {
	for _, spec := range []string{
		"rtsp:http://cam/live", "hls:rtsp://cam/live", "mjpeg:file:///etc/passwd",
		"webrtc-whep:rtsp://cam/x", "hls:javascript:alert(1)", "hls:http://", "dash:http://cam/x",
	} {
		e, capID := camEnv(t, spec)
		if _, err := e.host.StreamSource(context.Background(), capID); !errors.Is(err, ErrInvalidReply) {
			t.Errorf("%s accepted: %v", spec, err)
		}
	}
}

func TestHomeKitAddrAllowed(t *testing.T) {
	for in, want := range map[string]bool{
		"192.168.1.5": true, "10.0.0.1": true, "172.16.0.9": true, "172.31.255.1": true, "fd00::1": true, "fc12::5": true,
		"127.0.0.1": false, "::1": false, "169.254.1.2": false, "169.254.169.254": false, "fe80::1": false,
		"::ffff:127.0.0.1": false, "::ffff:192.168.1.5": false, "::ffff:8.8.8.8": false, "0.0.0.0": false, "::": false,
		"224.0.0.1": false, "ff02::1": false, "8.8.8.8": false, "172.32.0.1": false, "2001:db8::1": false, "100.64.0.1": false,
		"fe80::1%eth0": false,
	} {
		a, err := netip.ParseAddr(in)
		if err != nil {
			t.Fatal(in, err)
		}
		if got := homeKitAddrAllowed(a); got != want {
			t.Errorf("%s: %v, want %v", in, got, want)
		}
	}
	for _, u := range []string{"homekit://127.0.0.1:5", "homekit://[::ffff:127.0.0.1]:5", "homekit://[::1]:5", "homekit://169.254.1.2:5", "homekit://[fe80::1]:5"} {
		src := StreamSource{URL: u + "?device_id=a&client_id=b&client_private=c", Kind: StreamHomeKit}
		if validateStreamSource(src) == nil {
			t.Errorf("%s accepted", u)
		}
	}
}

func TestValidateHomeKitSource(t *testing.T) {
	homeKitAllowLoopback = true // loopback fakes of the tests only
	defer func() { homeKitAllowLoopback = false }()
	q := "?device_id=AA%3ABB&device_public=ab&client_id=C&client_private=cd"
	for _, u := range []string{"homekit://192.168.1.5:55443" + q, "homekit://[fd00::1]:1" + q, "homekit://127.0.0.1:5/" + q} {
		if err := validateStreamSource(StreamSource{URL: u, Kind: StreamHomeKit}); err != nil {
			t.Errorf("%s rejected: %v", u, err)
		}
	}
	for _, u := range []string{
		"homekit://8.8.8.8:55443" + q, "homekit://camera.local:55443" + q, "homekit://192.168.1.5" + q,
		"homekit://192.168.1.5:0" + q, "http://192.168.1.5:80" + q, "homekit://u:p@192.168.1.5:5" + q,
		"homekit://192.168.1.5:5" + q + "&exec=x", "homekit://192.168.1.5:5" + q + "#x", "homekit://192.168.1.5:5/x" + q,
		"homekit://192.168.1.5:5?device_id=a&client_id=b", "homekit://192.168.1.5:5?device_id=a&client_id=b&client_private=c&client_id=d",
	} {
		err := validateStreamSource(StreamSource{URL: u, Kind: StreamHomeKit})
		if err == nil {
			t.Errorf("%s accepted", u)
		} else if strings.Contains(err.Error(), "client_private=") || strings.Contains(err.Error(), "192.168") {
			t.Errorf("error leaks the URL: %v", err)
		}
	}
}

func TestValidateStreamSource(t *testing.T) {
	for _, s := range []StreamSource{
		{URL: "rtsp://u:p@cam:554/s", Kind: StreamRTSP}, {URL: "http://h/a", Kind: StreamMJPEG},
		{URL: "https://h/a.m3u8", Kind: StreamHLS}, {URL: "HTTPS://h/whep", Kind: StreamWebRTCWHEP},
	} {
		if err := validateStreamSource(s); err != nil {
			t.Errorf("%+v rejected: %v", s, err)
		}
	}
	for _, s := range []StreamSource{
		{URL: "http://h/a", Kind: StreamRTSP}, {URL: "rtsp://h/a", Kind: StreamHLS}, {URL: "ftp://h/a", Kind: StreamMJPEG},
		{URL: "", Kind: StreamHLS}, {URL: "http://h/a", Kind: ""}, {URL: "//h/a", Kind: StreamHLS},
	} {
		if err := validateStreamSource(s); err == nil {
			t.Errorf("%+v accepted", s)
		}
	}
}

// moveDir renames below root (tests place plugin versions with it).
func moveDir(t *testing.T, root, from, to string) {
	t.Helper()
	if err := os.Rename(filepath.Join(root, from), filepath.Join(root, to)); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoverOrigins(t *testing.T) {
	root := shortTempDir(t)
	writeFakePlugin(t, root, fakeSpec{id: "aa"})
	writeFakePlugin(t, root, fakeSpec{id: "bb", origin: OriginManual})
	writeFakePlugin(t, root, fakeSpec{id: "aa", origin: OriginManual, version: "9.0.0"}) // bundled wins
	writeFakePlugin(t, root, fakeSpec{id: "aa", origin: OriginMarket, version: "9.0.0"}) // bundled wins
	// market: cc with a previous and a new version, dd only as <id>.new,
	// ee in a directory named after another ID.
	writeFakePlugin(t, root, fakeSpec{id: "cc", origin: OriginMarket, version: "1.0.0"})
	moveDir(t, root, "market/cc", "market/cc.prev")
	writeFakePlugin(t, root, fakeSpec{id: "cc", origin: OriginMarket, version: "3.0.0"})
	moveDir(t, root, "market/cc", "market/cc.new")
	writeFakePlugin(t, root, fakeSpec{id: "cc", origin: OriginMarket, version: "2.0.0"})
	writeFakePlugin(t, root, fakeSpec{id: "dd", origin: OriginMarket})
	moveDir(t, root, "market/dd", "market/dd.new")
	writeFakePlugin(t, root, fakeSpec{id: "ee", origin: OriginMarket})
	moveDir(t, root, "market/ee", "market/ff")

	got := DiscoverOrigins([]string{filepath.Join(root, "p")}, []string{filepath.Join(root, "m")}, filepath.Join(root, "market"))
	var list []string
	for _, d := range got {
		list = append(list, fmt.Sprintf("%s:%s:%s", d.Manifest.ID, d.Origin, d.Manifest.Version))
	}
	want := "aa:bundled:1.0.0 bb:manual:1.0.0 cc:market:2.0.0"
	if s := strings.Join(list, " "); s != want {
		t.Fatalf("discovered %q, want %q", s, want)
	}
	// A missing market directory is no error (created on first install).
	if got := DiscoverOrigins([]string{filepath.Join(root, "p")}, nil, filepath.Join(root, "nope")); len(got) != 1 {
		t.Fatalf("without market directory: %+v", got)
	}
}

// A restarted plugin session resets what the core marked unavailable when
// the previous one ended: buttons and rarely reported values must not stay
// unavailable until the plugin happens to report them.
func TestReadyResetsUnavailableToUnknown(t *testing.T) {
	e := newEnv(t, fakeSpec{id: "fake", builtin: true})
	ctx := context.Background()
	// A button the fake plugin never reports.
	err := e.reg.UpsertFromPlugin(ctx, "fake", devices.PluginDevice{ExternalID: "dev2", Name: "Knopf",
		Capabilities: []devices.PluginCapability{{ExternalID: "btn", Key: "run", Name: "Run", Type: devices.CapButton}}})
	if err != nil {
		t.Fatal(err)
	}
	e.start(t)
	e.waitReady(t, "fake")
	if err := e.host.Disable(ctx, "fake"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "button unavailable", func() bool {
		_, st, ok := e.capState("fake", "btn")
		return ok && st.Availability == devices.AvailUnavailable
	})
	if err := e.host.Enable(ctx, "fake"); err != nil {
		t.Fatal(err)
	}
	e.waitReady(t, "fake")
	waitFor(t, "button unknown", func() bool {
		_, st, ok := e.capState("fake", "btn")
		return ok && st.Availability == devices.AvailUnknown
	})
}

// Update leaves <id>.prev (and .new/.swap) next to the plugin; scanning the
// market directory as a plain directory must not see them as duplicates.
func TestDiscoverIgnoresInstallerDirsInPlainDirectory(t *testing.T) {
	root := shortTempDir(t)
	for _, suffix := range []string{".prev", ".new", ".swap"} {
		writeFakePlugin(t, root, fakeSpec{id: "cc", origin: OriginMarket, version: "1.0.0"})
		moveDir(t, root, "market/cc", "market/cc"+suffix)
	}
	writeFakePlugin(t, root, fakeSpec{id: "cc", origin: OriginMarket, version: "2.0.0"})
	got := Discover([]string{filepath.Join(root, "market")})
	if len(got) != 1 || got[0].ID != "cc" || got[0].Version != "2.0.0" {
		t.Fatalf("discovered %+v", got)
	}
}

func TestDiscoverSkipsMarketBuiltin(t *testing.T) {
	root := shortTempDir(t)
	writeFakePlugin(t, root, fakeSpec{id: "bundled", builtin: true})
	writeFakePlugin(t, root, fakeSpec{id: "manual", builtin: true, origin: OriginManual})
	writeFakePlugin(t, root, fakeSpec{id: "market", builtin: true, origin: OriginMarket})
	got := DiscoverOrigins([]string{filepath.Join(root, "p")}, []string{filepath.Join(root, "m")}, filepath.Join(root, "market"))
	if len(got) != 2 || got[0].Manifest.ID != "bundled" || got[1].Manifest.ID != "manual" {
		t.Fatalf("discovered %+v", got)
	}
}

func TestRescanAddsPlugin(t *testing.T) {
	e := newEnv(t, fakeSpec{id: "fake", builtin: true})
	e.start(t)
	ctx := context.Background()
	e.waitReady(t, "fake")
	if err := e.host.Rescan(ctx, "mk"); err != nil { // not installed: nothing to do
		t.Fatal(err)
	}
	if _, ok := e.host.Origin("mk"); ok {
		t.Fatal("mk known before it is installed")
	}

	writeFakePlugin(t, e.root, fakeSpec{id: "mk", origin: OriginMarket})
	if err := e.host.Rescan(ctx, "mk"); err != nil {
		t.Fatal(err)
	}
	// A new market plugin starts disabled; the other plugin keeps running.
	if s := e.status(t, "mk"); s.Origin != OriginMarket || s.Enabled || s.Status != StatusDisabled {
		t.Fatalf("after rescan: %+v", s)
	}
	if s := e.status(t, "fake"); s.Status != StatusReady || s.Origin != OriginBundled {
		t.Fatalf("other plugin: %+v", s)
	}
	if o, ok := e.host.Origin("mk"); !ok || o != OriginMarket {
		t.Fatalf("origin %q %v", o, ok)
	}
	if !e.host.HasBundled("fake") || e.host.HasBundled("mk") || e.host.HasBundled("nope") {
		t.Fatal("HasBundled")
	}
	if err := e.host.Enable(ctx, "mk"); err != nil {
		t.Fatal(err)
	}
	e.waitReady(t, "mk")
}

func TestRescanReplacesKeepsConfig(t *testing.T) {
	e := newEnv(t, fakeSpec{id: "mk", origin: OriginMarket, schema: `{"type":"object"}`})
	e.start(t)
	ctx := context.Background()
	if err := e.host.SetConfig(ctx, "mk", json.RawMessage(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}
	if err := e.host.Enable(ctx, "mk"); err != nil {
		t.Fatal(err)
	}
	e.waitReady(t, "mk")

	// Stopped keeps the enabled flag.
	if err := e.host.Stopped(ctx, "mk"); err != nil {
		t.Fatal(err)
	}
	if s := e.status(t, "mk"); !s.Enabled || s.Status != StatusStopped {
		t.Fatalf("after Stopped: %+v", s)
	}
	if err := e.host.Stopped(ctx, "mk"); err != nil { // not running: no-op
		t.Fatal(err)
	}

	writeFakePlugin(t, e.root, fakeSpec{id: "mk", origin: OriginMarket, schema: `{"type":"object"}`, version: "2.0.0"})
	if err := e.host.Rescan(ctx, "mk"); err != nil {
		t.Fatal(err)
	}
	e.waitReady(t, "mk")
	if s := e.status(t, "mk"); s.Version != "2.0.0" || !s.Enabled || s.Origin != OriginMarket {
		t.Fatalf("after rescan: %+v", s)
	}
	cfg, err := e.host.GetConfig(ctx, "mk")
	if err != nil || string(cfg) != `{"a":1}` {
		t.Fatalf("config %s, %v", cfg, err)
	}
	// Rescanning a running plugin restarts it.
	if err := e.host.Rescan(ctx, "mk"); err != nil {
		t.Fatal(err)
	}
	e.waitReady(t, "mk")
}

func TestRescanRemovesMarksUnavailable(t *testing.T) {
	e := newEnv(t, fakeSpec{id: "mk", origin: OriginMarket})
	e.start(t)
	ctx := context.Background()
	if err := e.host.Enable(ctx, "mk"); err != nil {
		t.Fatal(err)
	}
	e.waitReady(t, "mk")
	e.waitReported(t, "mk", "cap1", devices.AvailAvailable, `{"on":false}`)

	if err := os.RemoveAll(filepath.Join(e.root, "market", "mk")); err != nil {
		t.Fatal(err)
	}
	if err := e.host.Rescan(ctx, "mk"); err != nil {
		t.Fatal(err)
	}
	for _, s := range e.host.List(ctx) {
		if s.ID == "mk" {
			t.Fatalf("removed plugin still listed: %+v", s)
		}
	}
	if _, ok := e.host.Origin("mk"); ok {
		t.Fatal("removed plugin has an origin")
	}
	// The device stays, unavailable, until an administrator deletes it.
	e.waitReported(t, "mk", "cap1", devices.AvailUnavailable, `{"on":false}`)
	var enabled bool
	if err := e.db.QueryRow(`SELECT enabled FROM plugins WHERE id = 'mk'`).Scan(&enabled); err != nil || !enabled {
		t.Fatalf("plugin row: enabled %v, %v", enabled, err)
	}
}

func TestRecentCrashes(t *testing.T) {
	e := newEnv(t, fakeSpec{id: "fake", builtin: true, env: []string{"FAKE_CRASH=once"}})
	e.host.sleep = func(ctx context.Context, d time.Duration) error { return ctx.Err() }
	e.start(t)
	waitFor(t, "restart", func() bool {
		s := e.status(t, "fake")
		return s.Status == StatusReady && s.Restarts24h == 1
	})
	if n := e.host.RecentCrashes("fake", 2*time.Minute); n != 1 {
		t.Fatalf("recent crashes %d, want 1", n)
	}
	if n := e.host.RecentCrashes("nope", 2*time.Minute); n != 0 {
		t.Fatalf("crashes of unknown plugin %d", n)
	}

	var c crashLog
	t0 := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	for i := range crashLogSize + 4 {
		c.add(t0.Add(time.Duration(i) * time.Second))
	}
	if n := c.since(t0); n != crashLogSize {
		t.Fatalf("ring keeps %d, want %d", n, crashLogSize)
	}
	if n := c.since(t0.Add(time.Duration(crashLogSize+1) * time.Second)); n != 2 {
		t.Fatalf("since: %d, want 2", n)
	}
}

// slowExitLauncher is testLauncher whose processes report their exit
// only after delay, and which records a start while an earlier process of
// the same plugin is still running.
type slowExitLauncher struct {
	testLauncher
	delay time.Duration

	mu      sync.Mutex
	running map[string]int
	starts  int
	overlap bool
}

func (l *slowExitLauncher) Start(ctx context.Context, spec LaunchSpec) (Process, error) {
	proc, err := l.testLauncher.Start(ctx, spec)
	if err != nil {
		return nil, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.running[spec.PluginID] > 0 {
		l.overlap = true
	}
	l.running[spec.PluginID]++
	l.starts++
	return slowExitProcess{proc, l, spec.PluginID}, nil
}

type slowExitProcess struct {
	Process
	l  *slowExitLauncher
	id string
}

func (p slowExitProcess) Wait() error {
	err := p.Process.Wait()
	time.Sleep(p.l.delay)
	p.l.mu.Lock()
	p.l.running[p.id]--
	p.l.mu.Unlock()
	return err
}

// TestStoppedTimeoutKeepsTracking: Stopped returning early (ctx ended)
// must not let Enable or Rescan start a second supervisor while the
// first process is still exiting.
func TestStoppedTimeoutKeepsTracking(t *testing.T) {
	sl := &slowExitLauncher{testLauncher: testLauncher{env: map[string][]string{}}, delay: 300 * time.Millisecond,
		running: map[string]int{}}
	e := newEnvWithLauncher(t, func(string) Launcher { return sl }, fakeSpec{id: "fake", builtin: true})
	e.start(t)
	e.waitReady(t, "fake")

	for _, again := range []func(ctx context.Context) error{
		func(ctx context.Context) error { return e.host.Enable(ctx, "fake") },
		func(ctx context.Context) error { return e.host.Rescan(ctx, "fake") },
	} {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := e.host.Stopped(ctx, "fake"); !errors.Is(err, context.Canceled) {
			t.Fatalf("Stopped with ended ctx: %v", err)
		}
		if err := again(context.Background()); err != nil {
			t.Fatal(err)
		}
		e.waitReady(t, "fake")
	}

	// A second Stopped still waits for the process that is exiting.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := e.host.Stopped(ctx, "fake"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Stopped with ended ctx: %v", err)
	}
	if err := e.host.Stopped(ctx, "fake"); !errors.Is(err, context.Canceled) {
		t.Fatalf("second Stopped while exiting: %v", err)
	}
	if err := e.host.Stopped(context.Background(), "fake"); err != nil {
		t.Fatal(err)
	}
	sl.mu.Lock()
	if n := sl.running["fake"]; n != 0 {
		t.Fatalf("Stopped returned with %d processes running", n)
	}
	sl.mu.Unlock()
	sl.mu.Lock()
	defer sl.mu.Unlock()
	if sl.overlap || sl.starts != 3 {
		t.Fatalf("overlap %v, starts %d", sl.overlap, sl.starts)
	}
}
