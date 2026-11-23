//go:build linux

package launcher

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

const testCoreUID = 10000

// rootEnv is a data directory laid out as serve leaves it before the core
// launches plugins (PrepareDataDir), with the database, the key and one
// listening socket per plugin, created as the core would.
type rootEnv struct {
	data        string
	probe       string
	extraGroups []uint32 // Target.ExtraGroups of every plugin
	ids         []string
	fixed       []string // IDs of the fixed plugin directories (Config.Fixed)
	conn        net.Conn
	sc          *bufio.Scanner
	stop        func()
}

func needRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("needs root (run with make test-linux)")
	}
}

// buildProbe builds testdata/probe into a directory every user can read.
func buildProbe(t *testing.T, base string) string {
	t.Helper()
	bin := filepath.Join(base, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(bin, "probe")
	cmd := exec.Command("go", "build", "-o", out, "./testdata/probe")
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("build probe: %v", err)
	}
	return out
}

func chownCore(t *testing.T, path string) {
	t.Helper()
	if err := os.Lchown(path, testCoreUID, testCoreUID); err != nil {
		t.Fatal(err)
	}
}

func newRootEnv(t *testing.T, ids ...string) *rootEnv {
	t.Helper()
	needRoot(t)
	base, err := os.MkdirTemp("", "shl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	if err := os.Chmod(base, 0o755); err != nil {
		t.Fatal(err)
	}
	e := &rootEnv{data: filepath.Join(base, "data"), probe: buildProbe(t, base)}
	if err := PrepareDataDir(e.data, testCoreUID, testCoreUID); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"smarthome.db", "secret.key"} {
		p := filepath.Join(e.data, "core", f)
		if err := os.WriteFile(p, []byte("secret"), 0o600); err != nil {
			t.Fatal(err)
		}
		chownCore(t, p)
	}
	run := filepath.Join(e.data, "run", "plugins")
	for _, id := range ids {
		p := filepath.Join(run, id+".sock")
		lis, err := net.Listen("unix", p)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { lis.Close() })
		go func() {
			for {
				c, err := lis.Accept()
				if err != nil {
					return
				}
				c.Close()
			}
		}()
		if err := os.Chmod(p, 0o600); err != nil {
			t.Fatal(err)
		}
		chownCore(t, p)
	}
	e.ids = ids
	e.startServer(t)
	t.Cleanup(func() { e.stopServer(t) })
	return e
}

// startServer starts a launcher for the environment (as serve forks one).
func (e *rootEnv) startServer(t *testing.T) {
	t.Helper()
	srv, err := NewServer(Config{DataDir: e.data, CoreUID: testCoreUID, CoreGID: testCoreUID,
		Resolve: func(id string) (Target, error) {
			if slices.Contains(e.ids, id) {
				return Target{Exe: e.probe, ExtraGroups: e.extraGroups}, nil
			}
			return Target{}, ErrUnknownPlugin
		}, Fixed: func(id string) bool { return slices.Contains(e.fixed, id) },
		LoadManifest: loadTestManifest, Stderr: os.Stderr})
	if err != nil {
		t.Fatal(err)
	}
	core, l := net.Pipe()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(l) }()
	e.conn, e.sc = core, bufio.NewScanner(core)
	e.stop = func() {
		core.Close()
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			t.Error("Serve did not return after the connection closed")
		}
		srv.Close()
	}
}

// stopServer closes the core connection and waits for the launcher.
func (e *rootEnv) stopServer(t *testing.T) {
	t.Helper()
	if e.stop != nil {
		e.stop()
		e.stop = nil
	}
}

func (e *rootEnv) send(t *testing.T, op, id string) {
	t.Helper()
	send(t, e.conn, fmt.Sprintf(`{"op":%q,"plugin_id":%q}`, op, id))
}

func (e *rootEnv) event(t *testing.T) Event {
	t.Helper()
	return readEvent(t, e.conn, e.sc)
}

// run starts a probe and waits until it exited, returning its result.
func (e *rootEnv) run(t *testing.T, id string) map[string]any {
	t.Helper()
	e.send(t, OpStart, id)
	if ev := e.event(t); ev.Event != EventStarted || ev.PluginID != id {
		t.Fatalf("start %s: %+v", id, ev)
	}
	if ev := e.event(t); ev.Event != EventExit || ev.PluginID != id || ev.Code != 0 {
		t.Fatalf("exit %s: %+v", id, ev)
	}
	raw, err := os.ReadFile(filepath.Join(e.data, "plugins", id, "result.json"))
	if err != nil {
		t.Fatal(err)
	}
	var res map[string]any
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatal(err)
	}
	return res
}

// waitReady waits until a sleeper or ignorer probe has set up its signal
// handling.
func (e *rootEnv) waitReady(t *testing.T, id string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(e.data, "plugins", id, "ready")); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s not ready", id)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestSpawnExtraGroups: Target.ExtraGroups are the plugin's only
// supplementary groups.
func TestSpawnExtraGroups(t *testing.T) {
	e := newRootEnv(t, "alpha")
	e.extraGroups = []uint32{20123}
	res := e.run(t, "alpha")
	g, _ := res["groups"].([]any)
	if len(g) != 1 || int(g[0].(float64)) != 20123 {
		t.Fatalf("groups = %v, want [20123]", g)
	}
}

func uidOf(t *testing.T, res map[string]any) int {
	t.Helper()
	f, ok := res["uid"].(float64)
	if !ok {
		t.Fatalf("no uid in %v", res)
	}
	return int(f)
}

func TestPluginRunsAsOwnUID(t *testing.T) {
	e := newRootEnv(t, "alpha", "beta")
	a := e.run(t, "alpha")
	b := e.run(t, "beta")
	ua, ub := uidOf(t, a), uidOf(t, b)
	if ua < UIDBase || ub < UIDBase || ua == ub {
		t.Fatalf("uids alpha=%d beta=%d", ua, ub)
	}
	if gid := int(a["gid"].(float64)); gid != ua {
		t.Fatalf("gid = %d, want %d", gid, ua)
	}
	if g, _ := a["groups"].([]any); len(g) != 0 {
		t.Fatalf("supplementary groups %v", g)
	}
	if a2 := e.run(t, "alpha"); uidOf(t, a2) != ua {
		t.Fatalf("uid of alpha changed: %d → %d", ua, uidOf(t, a2))
	}

	dataA := filepath.Join(e.data, "plugins", "alpha")
	wantEnv := []string{
		"HOME=" + dataA, "LANG=C.UTF-8", "SMARTHOME_PLUGIN_DATA=" + dataA, "SMARTHOME_PLUGIN_ID=alpha",
		"SMARTHOME_PLUGIN_SOCKET=" + filepath.Join(e.data, "run", "plugins", "alpha.sock"),
	}
	var gotEnv []string
	for _, v := range a["env"].([]any) {
		gotEnv = append(gotEnv, v.(string))
	}
	slices.Sort(gotEnv)
	if !slices.Equal(gotEnv, wantEnv) {
		t.Fatalf("env = %v, want %v", gotEnv, wantEnv)
	}
	if a["wd"] != dataA || a["write_own"] != "ok" || a["own_socket"] != "ok" {
		t.Fatalf("own resources: %v", a)
	}

	for path, want := range map[string]struct {
		uid  int
		mode os.FileMode
	}{
		dataA:                             {ua, os.ModeDir | 0o700},
		filepath.Join(e.data, "plugins"):  {0, os.ModeDir | 0o711},
		filepath.Join(e.data, "launcher"): {0, os.ModeDir | 0o700},
		filepath.Join(e.data, "launcher", "uids.json"):        {0, 0o600},
		filepath.Join(e.data, "run", "plugins", "alpha.sock"): {ua, os.ModeSocket | 0o600},
	} {
		fi, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if uid := int(fi.Sys().(*syscall.Stat_t).Uid); uid != want.uid || fi.Mode() != want.mode {
			t.Errorf("%s: uid %d mode %v, want uid %d mode %v", path, uid, fi.Mode(), want.uid, want.mode)
		}
	}
	raw, err := os.ReadFile(filepath.Join(e.data, "launcher", "uids.json"))
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf(`"alpha":%d`, ua); !strings.Contains(string(raw), want) {
		t.Fatalf("uids.json = %s, want %s", raw, want)
	}
}

// TestPluginGetsTestHooks: with SMARTHOME_TEST_HOOKS=1 in the launcher's
// environment (serve hands it on, see Fork) the plugin gets it too.
func TestPluginGetsTestHooks(t *testing.T) {
	t.Setenv(EnvTestHooks, "1")
	e := newRootEnv(t, "alpha")
	res := e.run(t, "alpha")
	var env []string
	for _, v := range res["env"].([]any) {
		env = append(env, v.(string))
	}
	if !slices.Contains(env, "SMARTHOME_TEST_HOOKS=1") {
		t.Fatalf("env = %v, want SMARTHOME_TEST_HOOKS=1", env)
	}
}

func TestPluginCannotReadDatabaseOrKey(t *testing.T) {
	e := newRootEnv(t, "alpha")
	res := e.run(t, "alpha")
	for _, key := range []string{"db", "key", "uids", "list_root", "list_core"} {
		if res[key] != "permission denied" {
			t.Errorf("%s: %v, want permission denied", key, res[key])
		}
	}
}

func TestPluginCannotReadOtherPluginData(t *testing.T) {
	e := newRootEnv(t, "alpha", "beta")
	e.run(t, "alpha")
	b := e.run(t, "beta")
	a := e.run(t, "alpha")
	for name, res := range map[string]map[string]any{"alpha": a, "beta": b} {
		for _, key := range []string{"other_data", "other_socket", "list_plugins"} {
			if res[key] != "permission denied" {
				t.Errorf("%s %s: %v, want permission denied", name, key, res[key])
			}
		}
	}
}

func TestLauncherStopAndKill(t *testing.T) {
	e := newRootEnv(t, "sleeper", "ignorer")
	e.send(t, OpStart, "sleeper")
	if ev := e.event(t); ev.Event != EventStarted {
		t.Fatalf("start: %+v", ev)
	}
	e.send(t, OpStart, "sleeper")
	if ev := e.event(t); ev.Event != EventError || ev.PluginID != "sleeper" {
		t.Fatalf("second start: %+v, want error (already running)", ev)
	}
	e.waitReady(t, "sleeper")
	e.send(t, OpStop, "sleeper")
	if ev := e.event(t); ev.Event != EventExit || ev.Code != 0 {
		t.Fatalf("stop: %+v", ev)
	}

	e.send(t, OpStart, "ignorer")
	if ev := e.event(t); ev.Event != EventStarted {
		t.Fatalf("start: %+v", ev)
	}
	e.waitReady(t, "ignorer")
	e.send(t, OpKill, "ignorer")
	if ev := e.event(t); ev.Event != EventExit || ev.Code != -1 {
		t.Fatalf("kill: %+v", ev)
	}
}

func TestLauncherKillsPluginsWhenCoreGoes(t *testing.T) {
	needRoot(t)
	e := newRootEnv(t, "ignorer")
	e.send(t, OpStart, "ignorer")
	if ev := e.event(t); ev.Event != EventStarted {
		t.Fatalf("start: %+v", ev)
	}
	uids := readUIDs(t, e.data)
	e.conn.Close()
	deadline := time.Now().Add(10 * time.Second)
	for processesOf(t, uids["ignorer"]) > 0 {
		if time.Now().After(deadline) {
			t.Fatal("plugin still running after the core connection closed")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func readUIDs(t *testing.T, data string) uidMap {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(data, "launcher", "uids.json"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := parseUIDs(raw)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// processesOf counts the live (not zombie) processes running as uid.
func processesOf(t *testing.T, uid int) int {
	t.Helper()
	entries, err := os.ReadDir("/proc")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, en := range entries {
		raw, err := os.ReadFile(filepath.Join("/proc", en.Name(), "status"))
		if err != nil {
			continue
		}
		var state string
		var ruid int
		for _, line := range strings.Split(string(raw), "\n") {
			if s, ok := strings.CutPrefix(line, "State:"); ok {
				state = strings.TrimSpace(s)
			}
			if s, ok := strings.CutPrefix(line, "Uid:"); ok {
				fmt.Sscan(s, &ruid)
			}
		}
		if ruid == uid && !strings.HasPrefix(state, "Z") {
			n++
		}
	}
	return n
}

// TestUIDsSurviveResetMap: the core can rename the launcher's directory
// away (it owns <data>). The plugin directories still tell which UIDs are
// in use, so a new plugin does not inherit another plugin's UID and data.
func TestUIDsSurviveResetMap(t *testing.T) {
	e := newRootEnv(t, "alpha", "beta", "gamma")
	ua := uidOf(t, e.run(t, "alpha"))
	ub := uidOf(t, e.run(t, "beta"))
	e.stopServer(t)
	if err := os.Rename(filepath.Join(e.data, "launcher"), filepath.Join(e.data, "launcher.old")); err != nil {
		t.Fatal(err)
	}
	e.startServer(t)
	g := e.run(t, "gamma")
	if ug := uidOf(t, g); ug == ua || ug == ub {
		t.Fatalf("gamma got uid %d (alpha %d, beta %d)", ug, ua, ub)
	}
	if g["other_data"] != "permission denied" {
		t.Fatalf("gamma reads other data: %v", g["other_data"])
	}
	if ub2 := uidOf(t, e.run(t, "beta")); ub2 != ub {
		t.Fatalf("beta got uid %d, want its directory's %d", ub2, ub)
	}
	if ua2 := uidOf(t, e.run(t, "alpha")); ua2 != ua {
		t.Fatalf("alpha got uid %d, want its directory's %d", ua2, ua)
	}
}

func TestLauncherRefusesTamperedLayout(t *testing.T) {
	needRoot(t)
	t.Run("symlinked plugin data dir", func(t *testing.T) {
		e := newRootEnv(t, "alpha")
		target := filepath.Join(filepath.Dir(e.data), "elsewhere")
		if err := os.Mkdir(target, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(e.data, "plugins", "alpha")); err != nil {
			t.Fatal(err)
		}
		e.send(t, OpStart, "alpha")
		if ev := e.event(t); ev.Event != EventError {
			t.Fatalf("start: %+v, want error", ev)
		}
		fi, err := os.Stat(target)
		if err != nil {
			t.Fatal(err)
		}
		if uid := fi.Sys().(*syscall.Stat_t).Uid; uid != 0 {
			t.Fatalf("symlink target chowned to %d", uid)
		}
	})
	t.Run("socket replaced by a file", func(t *testing.T) {
		e := newRootEnv(t, "alpha")
		sock := filepath.Join(e.data, "run", "plugins", "alpha.sock")
		os.Remove(sock)
		if err := os.Symlink(filepath.Join(e.data, "core", "secret.key"), sock); err != nil {
			t.Fatal(err)
		}
		e.send(t, OpStart, "alpha")
		if ev := e.event(t); ev.Event != EventError {
			t.Fatalf("start: %+v, want error", ev)
		}
		fi, err := os.Stat(filepath.Join(e.data, "core", "secret.key"))
		if err != nil {
			t.Fatal(err)
		}
		if uid := fi.Sys().(*syscall.Stat_t).Uid; uid != testCoreUID {
			t.Fatalf("secret.key chowned to %d", uid)
		}
	})
	t.Run("launcher dir owned by the core", func(t *testing.T) {
		needRoot(t)
		data := t.TempDir()
		dir := filepath.Join(data, "launcher")
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "uids.json"), []byte(`{"alpha":20000}`), 0o600); err != nil {
			t.Fatal(err)
		}
		chownCore(t, dir)
		_, err := NewServer(Config{DataDir: data, CoreUID: testCoreUID, CoreGID: testCoreUID,
			Resolve: func(string) (Target, error) { return Target{}, ErrUnknownPlugin }})
		if err == nil || !strings.Contains(err.Error(), "launcher is owned by uid") {
			t.Fatalf("NewServer = %v, want refusal of a launcher directory the core owns", err)
		}
	})
	t.Run("data dir owned by the core", func(t *testing.T) {
		needRoot(t)
		data := t.TempDir()
		chownCore(t, data)
		_, err := NewServer(Config{DataDir: data, CoreUID: testCoreUID, CoreGID: testCoreUID,
			Resolve: func(string) (Target, error) { return Target{}, ErrUnknownPlugin }})
		if err == nil || !strings.Contains(err.Error(), "not by root") {
			t.Fatalf("NewServer = %v, want refusal of a data directory the core owns", err)
		}
	})
}

// mvAsCore renames as the core user, as a compromised core would.
func mvAsCore(t *testing.T, from, to string) (string, error) {
	t.Helper()
	mv := exec.Command("/bin/mv", from, to)
	mv.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: testCoreUID, Gid: testCoreUID, Groups: []uint32{}}}
	out, err := mv.CombinedOutput()
	return string(out), err
}

// TestCoreCannotMoveLauncherState: <data> belongs to root, so the core
// cannot rename launcher/ and plugins/ away to reset the UID map and hand
// a new plugin another plugin's UID.
func TestCoreCannotMoveLauncherState(t *testing.T) {
	e := newRootEnv(t, "alpha", "gamma")
	ua := uidOf(t, e.run(t, "alpha"))
	for _, name := range []string{"launcher", "plugins", "run", "core"} {
		p := filepath.Join(e.data, name)
		if out, err := mvAsCore(t, p, p+".old"); err == nil || !strings.Contains(out, "Permission denied") {
			t.Fatalf("core moved %s: %v %s", name, err, out)
		}
	}
	if out, err := mvAsCore(t, filepath.Join(e.data, "plugins", "alpha"), filepath.Join(e.data, "plugins", "gamma")); err == nil {
		t.Fatalf("core moved a plugin directory: %s", out)
	}
	if ug := uidOf(t, e.run(t, "gamma")); ug == ua {
		t.Fatalf("gamma got alpha's uid %d", ua)
	}
}

func TestPrepareDataDir(t *testing.T) {
	needRoot(t)
	t.Run("layout", func(t *testing.T) {
		data := filepath.Join(t.TempDir(), "data")
		if err := os.MkdirAll(filepath.Join(data, "core", "backups"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(data, "core", "secret.key"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := PrepareDataDir(data, testCoreUID, testCoreUID); err != nil {
			t.Fatal(err)
		}
		for rel, want := range map[string]struct {
			uid  int
			mode os.FileMode
		}{
			".":               {0, os.ModeDir | 0o711},
			"core":            {testCoreUID, os.ModeDir | 0o700},
			"core/backups":    {testCoreUID, os.ModeDir | 0o755},
			"core/secret.key": {testCoreUID, 0o600},
			"run":             {0, os.ModeDir | 0o711},
			"run/plugins":     {testCoreUID, os.ModeDir | 0o711},
		} {
			fi, err := os.Lstat(filepath.Join(data, rel))
			if err != nil {
				t.Fatal(err)
			}
			if uid := int(fi.Sys().(*syscall.Stat_t).Uid); uid != want.uid || fi.Mode() != want.mode {
				t.Errorf("%s: uid %d mode %v, want uid %d mode %v", rel, uid, fi.Mode(), want.uid, want.mode)
			}
		}
	})
	for name, plant := range map[string]func(t *testing.T, data, victim string){
		"symlinked data dir": nil,
		"symlinked core": func(t *testing.T, data, victim string) {
			if err := os.Symlink(filepath.Dir(victim), filepath.Join(data, "core")); err != nil {
				t.Fatal(err)
			}
		},
		"symlinked run": func(t *testing.T, data, victim string) {
			if err := os.Symlink(filepath.Dir(victim), filepath.Join(data, "run")); err != nil {
				t.Fatal(err)
			}
		},
		"symlinked key": func(t *testing.T, data, victim string) {
			mkdir(t, filepath.Join(data, "core"))
			if err := os.Symlink(victim, filepath.Join(data, "core", "secret.key")); err != nil {
				t.Fatal(err)
			}
		},
		"hardlinked database": func(t *testing.T, data, victim string) {
			mkdir(t, filepath.Join(data, "core"))
			if err := os.Link(victim, filepath.Join(data, "core", "smarthome.db")); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			base := t.TempDir()
			victimDir := filepath.Join(base, "victim")
			mkdir(t, filepath.Join(victimDir, "plugins"))
			victim := filepath.Join(victimDir, "file")
			if err := os.WriteFile(victim, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			data := filepath.Join(base, "data")
			if plant == nil {
				if err := os.Symlink(victimDir, data); err != nil {
					t.Fatal(err)
				}
			} else {
				mkdir(t, data)
				plant(t, data, victim)
			}
			if err := PrepareDataDir(data, testCoreUID, testCoreUID); err == nil {
				t.Fatal("PrepareDataDir accepted the planted entry")
			}
			for _, p := range []string{victimDir, filepath.Join(victimDir, "plugins"), victim} {
				fi, err := os.Lstat(p)
				if err != nil {
					t.Fatal(err)
				}
				if uid := fi.Sys().(*syscall.Stat_t).Uid; uid != 0 {
					t.Errorf("%s chowned to %d", p, uid)
				}
			}
		})
	}
}

func mkdir(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(p, 0o700); err != nil {
		t.Fatal(err)
	}
}

// TestSerialGroupsCharDeviceOnly: only character devices count, with their
// group; the root group never.
func TestSerialGroupsCharDeviceOnly(t *testing.T) {
	needRoot(t)
	dir := t.TempDir()
	mk := func(name string, mode uint32, gid int) {
		path := filepath.Join(dir, name+"-dev")
		if mode == syscall.S_IFCHR {
			if err := syscall.Mknod(path, mode|0o660, int(unix.Mkdev(1, 3))); err != nil {
				t.Skipf("mknod: %v", err)
			}
		} else if err := os.WriteFile(path, nil, 0o660); err != nil {
			t.Fatal(err)
		}
		if err := os.Chown(path, 0, gid); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	mk("chr", syscall.S_IFCHR, 20456)
	mk("reg", syscall.S_IFREG, 20457)
	mk("rootchr", syscall.S_IFCHR, 0)
	got := serialGroups(dir)
	if !slices.Contains(got, 20456) || slices.Contains(got, 20457) || slices.Contains(got, 0) {
		t.Fatalf("serialGroups = %v", got)
	}
}

// TestForkPassesNode: serve hands the node path to the launcher as a flag.
func TestForkPassesNode(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "args")
	exe := filepath.Join(dir, "fake")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\necho \"$@\" > "+out+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	conn, cmd, err := Fork(ForkConfig{Executable: exe, DataDir: dir, PluginDirs: []string{"/p"}, CoreUID: 1, CoreGID: 1, Node: "/opt/node/bin/node"})
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
	_ = cmd.Wait()
	raw, err := os.ReadFile(out)
	if err != nil || !strings.Contains(string(raw), "--plugin-dir /p --node /opt/node/bin/node") {
		t.Fatalf("args = %q, %v", raw, err)
	}
}
