//go:build linux

package launcher

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
	"golang.org/x/sys/unix"

	"smarthome/internal/pluginpkg"
)

// loadTestManifest stands in for plugins.LoadManifest (which this package
// cannot import): it reads the fields install looks at.
func loadTestManifest(dir string) (ManifestInfo, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "plugin.yaml"))
	if err != nil {
		return ManifestInfo{}, err
	}
	var m struct {
		ID         string `yaml:"id"`
		Executable string `yaml:"executable"`
		Runtime    string `yaml:"runtime"`
		Builtin    bool   `yaml:"builtin"`
	}
	if err := yaml.Unmarshal(raw, &m); err != nil {
		return ManifestInfo{}, err
	}
	return ManifestInfo{ID: m.ID, Dir: dir, ManifestName: "plugin.yaml", Executable: m.Executable,
		Runtime: m.Runtime, Builtin: m.Builtin}, nil
}

// plugin returns the files of a valid market plugin id with version
// marker version.
func plugin(id, version string) map[string]string {
	return map[string]string{
		"plugin.yaml":     fmt.Sprintf("id: %s\nversion: 1.0.0\nprotocol: 1\nexecutable: bin/plugin\n", id),
		"bin/plugin":      "#!/bin/sh\n",
		"version.txt":     version,
		"ui/page.js":      "export {}\n",
		"ui/i18n/de.json": "{}",
	}
}

func (e *rootEnv) staging(id string) string {
	return filepath.Join(e.data, "core", "market", "staging", id)
}

func (e *rootEnv) market(name string) string {
	return filepath.Join(e.data, "market", "plugins", name)
}

// stage writes files as the core would unpack them into its staging
// directory (owned by the core, odd modes the launcher must not keep).
func (e *rootEnv) stage(t *testing.T, id string, files map[string]string) {
	t.Helper()
	dir := e.staging(id)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{filepath.Join(e.data, "core", "market"), filepath.Dir(dir), dir} {
		if err := os.Mkdir(d, 0o700); err != nil && !os.IsExist(err) {
			t.Fatal(err)
		}
		chownCore(t, d)
	}
	for name, content := range files {
		p := filepath.Join(dir, name)
		for d := filepath.Dir(p); d != dir; d = filepath.Dir(d) {
			if err := os.MkdirAll(d, 0o777); err != nil {
				t.Fatal(err)
			}
			chownCore(t, d)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, 0o666); err != nil {
			t.Fatal(err)
		}
		chownCore(t, p)
	}
}

// op sends a market operation and returns the launcher's answer.
func (e *rootEnv) op(t *testing.T, op, id string) Event {
	t.Helper()
	e.send(t, op, id)
	ev := e.event(t)
	if ev.Op != op || ev.PluginID != id {
		t.Fatalf("%s %s: answer %+v", op, id, ev)
	}
	return ev
}

func (e *rootEnv) mustOp(t *testing.T, op, id string) {
	t.Helper()
	if ev := e.op(t, op, id); ev.Event != EventDone {
		t.Fatalf("%s %s: %+v", op, id, ev)
	}
}

func (e *rootEnv) refused(t *testing.T, op, id, want string) {
	t.Helper()
	ev := e.op(t, op, id)
	if ev.Event != EventError || !strings.Contains(ev.Message, want) {
		t.Fatalf("%s %s: %+v, want error containing %q", op, id, ev, want)
	}
	t.Log(ev.Message)
}

func readVersion(t *testing.T, dir string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "version.txt"))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func assertMissing(t *testing.T, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Errorf("%s exists (err %v)", p, err)
		}
	}
}

func assertOwnerMode(t *testing.T, path string, uid int, mode fs.FileMode) {
	t.Helper()
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	st := fi.Sys().(*syscall.Stat_t)
	if int(st.Uid) != uid || int(st.Gid) != uid || fi.Mode() != mode {
		t.Errorf("%s: %d:%d %v, want %d:%d %v", path, st.Uid, st.Gid, fi.Mode(), uid, uid, mode)
	}
}

func TestInstallCopiesRootOwnedModes(t *testing.T) {
	e := newRootEnv(t)
	e.stage(t, "demo", plugin("demo", "v1"))
	e.mustOp(t, OpInstall, "demo")

	assertOwnerMode(t, filepath.Join(e.data, "market"), 0, fs.ModeDir|0o755)
	assertOwnerMode(t, e.market(""), 0, fs.ModeDir|0o755)
	dir := e.market("demo")
	n := 0
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		n++
		rel, _ := filepath.Rel(dir, p)
		switch {
		case d.IsDir():
			assertOwnerMode(t, p, 0, fs.ModeDir|0o755)
		case rel == "bin/plugin":
			assertOwnerMode(t, p, 0, 0o755)
		default:
			assertOwnerMode(t, p, 0, 0o644)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n != 9 { // root, bin, ui, ui/i18n and five files
		t.Errorf("%d entries copied, want 9", n)
	}
	if v := readVersion(t, dir); v != "v1" {
		t.Errorf("version %q", v)
	}
	// What start will run passes the launcher's trust check.
	if _, err := ResolveTarget(ManifestInfo{Dir: dir, ManifestName: "plugin.yaml", Executable: "bin/plugin"}); err != nil {
		t.Errorf("ResolveTarget: %v", err)
	}
	assertMissing(t, e.market("demo"+suffixNew), e.market("demo"+suffixPrev))

	// runtime node: the script is read by node and stays 0644.
	files := plugin("noder", "v1")
	files["plugin.yaml"] = "id: noder\nruntime: node\nexecutable: main.js\n"
	files["main.js"] = "console.log(1)\n"
	e.stage(t, "noder", files)
	e.mustOp(t, OpInstall, "noder")
	assertOwnerMode(t, filepath.Join(e.market("noder"), "main.js"), 0, 0o644)
	assertOwnerMode(t, filepath.Join(e.market("noder"), "bin", "plugin"), 0, 0o644)
}

func TestInstallKeepsPrevious(t *testing.T) {
	e := newRootEnv(t)
	// A stale <id>.new that is a symlink is removed, never followed.
	victim := filepath.Join(filepath.Dir(e.data), "victim")
	mkdir(t, victim)
	if err := os.WriteFile(filepath.Join(victim, "keep"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.stage(t, "demo", plugin("demo", "v1"))
	if err := os.MkdirAll(e.market(""), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, e.market("demo"+suffixNew)); err != nil {
		t.Fatal(err)
	}
	e.mustOp(t, OpInstall, "demo")
	if _, err := os.Stat(filepath.Join(victim, "keep")); err != nil {
		t.Fatalf("symlink target touched: %v", err)
	}
	if v := readVersion(t, e.market("demo")); v != "v1" {
		t.Fatalf("version %q", v)
	}

	for i, want := range []struct{ cur, prev string }{{"v2", "v1"}, {"v3", "v2"}} {
		e.stage(t, "demo", plugin("demo", want.cur))
		e.mustOp(t, OpInstall, "demo")
		if cur, prev := readVersion(t, e.market("demo")), readVersion(t, e.market("demo"+suffixPrev)); cur != want.cur || prev != want.prev {
			t.Fatalf("install %d: current %q previous %q, want %q %q", i+2, cur, prev, want.cur, want.prev)
		}
	}
	assertMissing(t, e.market("demo"+suffixNew))
}

func TestRollbackSwaps(t *testing.T) {
	e := newRootEnv(t)
	e.refused(t, OpRollback, "demo", "no previous version")
	e.stage(t, "demo", plugin("demo", "v1"))
	e.mustOp(t, OpInstall, "demo")
	e.refused(t, OpRollback, "demo", "no previous version")
	e.stage(t, "demo", plugin("demo", "v2"))
	e.mustOp(t, OpInstall, "demo")

	for _, want := range []struct{ cur, prev string }{{"v1", "v2"}, {"v2", "v1"}} {
		e.mustOp(t, OpRollback, "demo")
		if cur, prev := readVersion(t, e.market("demo")), readVersion(t, e.market("demo"+suffixPrev)); cur != want.cur || prev != want.prev {
			t.Fatalf("after rollback: current %q previous %q, want %q %q", cur, prev, want.cur, want.prev)
		}
		assertMissing(t, e.market("demo"+suffixSwap))
	}

	// Without a current version the previous one becomes current.
	if err := os.RemoveAll(e.market("demo")); err != nil {
		t.Fatal(err)
	}
	e.mustOp(t, OpRollback, "demo")
	if v := readVersion(t, e.market("demo")); v != "v1" {
		t.Fatalf("version %q, want v1", v)
	}
	assertMissing(t, e.market("demo"+suffixPrev))
}

func TestInstallRefusedWhileRunning(t *testing.T) {
	e := newRootEnv(t, "sleeper")
	e.stage(t, "sleeper", plugin("sleeper", "v1"))
	e.send(t, OpStart, "sleeper")
	if ev := e.event(t); ev.Event != EventStarted {
		t.Fatalf("start: %+v", ev)
	}
	e.waitReady(t, "sleeper")
	for _, op := range []string{OpInstall, OpRollback, OpUninstall, OpPurge} {
		e.refused(t, op, "sleeper", "is running")
	}
	assertMissing(t, e.market("sleeper"))
	if _, err := os.Stat(filepath.Join(e.data, "plugins", "sleeper")); err != nil {
		t.Fatalf("data directory: %v", err)
	}
	e.send(t, OpStop, "sleeper")
	if ev := e.event(t); ev.Event != EventExit {
		t.Fatalf("stop: %+v", ev)
	}
	e.mustOp(t, OpInstall, "sleeper")
}

// TestInstallRejectsTamperedStaging: whatever the core puts into (or
// swaps into) its staging directory, install refuses it and leaves the
// installed version alone. Nothing checks the staging tree before the
// copy, so the copy must refuse on its own.
func TestInstallRejectsTamperedStaging(t *testing.T) {
	e := newRootEnv(t)
	base := filepath.Dir(e.data)
	secret := filepath.Join(base, "secret")
	if err := os.WriteFile(secret, []byte("root only"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.stage(t, "demo", plugin("demo", "good"))
	e.mustOp(t, OpInstall, "demo")

	cases := []struct {
		name   string
		tamper func(t *testing.T, dir string)
		want   string
	}{
		{"symlink to a file", func(t *testing.T, dir string) {
			p := filepath.Join(dir, "ui", "passwd")
			if err := os.Symlink("/etc/passwd", p); err != nil {
				t.Fatal(err)
			}
			chownCore(t, p)
		}, "not a regular file or directory"},
		{"symlink to a directory", func(t *testing.T, dir string) {
			p := filepath.Join(dir, "etc")
			if err := os.Symlink("/etc", p); err != nil {
				t.Fatal(err)
			}
			chownCore(t, p)
		}, "not a regular file or directory"},
		{"hardlink to a root file", func(t *testing.T, dir string) {
			if err := os.Link(secret, filepath.Join(dir, "ui", "secret")); err != nil {
				t.Fatal(err)
			}
		}, "hardlink"},
		{"hardlink inside staging", func(t *testing.T, dir string) {
			if err := os.Link(filepath.Join(dir, "version.txt"), filepath.Join(dir, "ui", "again")); err != nil {
				t.Fatal(err)
			}
		}, "hardlink"},
		{"fifo", func(t *testing.T, dir string) {
			p := filepath.Join(dir, "pipe")
			if err := unix.Mkfifo(p, 0o644); err != nil {
				t.Fatal(err)
			}
			chownCore(t, p)
		}, "not a regular file or directory"},
		{"file not owned by the core", func(t *testing.T, dir string) {
			if err := os.WriteFile(filepath.Join(dir, "rootfile"), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "not by the core"},
		{"staging directory is a symlink", func(t *testing.T, dir string) {
			elsewhere := filepath.Join(filepath.Dir(dir), "elsewhere")
			if err := os.Rename(dir, elsewhere); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(elsewhere, dir); err != nil {
				t.Fatal(err)
			}
			chownCore(t, dir)
		}, "open staging directory"},
		{"too many entries", func(t *testing.T, dir string) {
			for i := range pluginpkg.PluginLimits.MaxEntries {
				p := filepath.Join(dir, "ui", fmt.Sprintf("f%d", i))
				if err := os.WriteFile(p, nil, 0o644); err != nil {
					t.Fatal(err)
				}
				chownCore(t, p)
			}
		}, "entries"},
		{"id mismatch", func(t *testing.T, dir string) {
			p := filepath.Join(dir, "plugin.yaml")
			if err := os.WriteFile(p, []byte("id: other\nexecutable: bin/plugin\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "does not match"},
		{"builtin", func(t *testing.T, dir string) {
			p := filepath.Join(dir, "plugin.yaml")
			if err := os.WriteFile(p, []byte("id: demo\nexecutable: bin/plugin\nbuiltin: true\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "builtin"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e.stage(t, "demo", plugin("demo", "bad"))
			tc.tamper(t, e.staging("demo"))
			e.refused(t, OpInstall, "demo", tc.want)
			if v := readVersion(t, e.market("demo")); v != "good" {
				t.Fatalf("installed version changed to %q", v)
			}
			assertMissing(t, e.market("demo"+suffixNew), e.market("demo"+suffixPrev))
			_ = os.RemoveAll(filepath.Join(filepath.Dir(e.staging("demo")), "elsewhere"))
		})
	}
	if raw, err := os.ReadFile(secret); err != nil || string(raw) != "root only" {
		t.Fatalf("secret: %q %v", raw, err)
	}
}

func TestUninstallKeepsDataPurgeRemoves(t *testing.T) {
	e := newRootEnv(t, "alpha")
	e.run(t, "alpha") // data directory and UID
	e.stage(t, "alpha", plugin("alpha", "v1"))
	e.mustOp(t, OpInstall, "alpha")
	e.stage(t, "alpha", plugin("alpha", "v2"))
	e.mustOp(t, OpInstall, "alpha")

	e.mustOp(t, OpUninstall, "alpha")
	assertMissing(t, e.market("alpha"), e.market("alpha"+suffixPrev), e.market("alpha"+suffixNew))
	data := filepath.Join(e.data, "plugins", "alpha")
	if _, err := os.Stat(filepath.Join(data, "result.json")); err != nil {
		t.Fatalf("data removed by uninstall: %v", err)
	}
	if _, ok := readUIDs(t, e.data)["alpha"]; !ok {
		t.Fatal("uid dropped by uninstall")
	}
	e.mustOp(t, OpUninstall, "alpha") // nothing left: still done

	// The plugin may have left symlinks in its data; purge removes them
	// without following.
	base := filepath.Dir(e.data)
	victimDir := filepath.Join(base, "victimdir")
	mkdir(t, victimDir)
	victimFile := filepath.Join(victimDir, "keep")
	if err := os.WriteFile(victimFile, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	mkdir(t, filepath.Join(data, "a", "b"))
	for link, target := range map[string]string{"a/b/file": victimFile, "dirlink": victimDir} {
		if err := os.Symlink(target, filepath.Join(data, link)); err != nil {
			t.Fatal(err)
		}
	}
	e.mustOp(t, OpPurge, "alpha")
	assertMissing(t, data)
	if _, err := os.Stat(victimFile); err != nil {
		t.Fatalf("symlink target removed: %v", err)
	}
	uids := readUIDs(t, e.data)
	if _, ok := uids["alpha"]; ok {
		t.Fatal("uid still assigned after purge")
	}
	if len(uids) != 1 || uids[retiredKey(UIDBase)] != UIDBase {
		t.Fatalf("uid of alpha not retired: %v", uids)
	}
	e.mustOp(t, OpPurge, "alpha")
}

// TestPurgeOnlyRemovedMarketPlugins: purge refuses an ID of the fixed
// plugin directories and a market plugin that is still installed; their
// data and UIDs stay. A purged plugin's UID is never assigned again, not
// even to the same ID.
func TestPurgeOnlyRemovedMarketPlugins(t *testing.T) {
	e := newRootEnv(t, "bundled", "alpha", "beta")
	e.fixed = []string{"bundled"}
	e.run(t, "bundled")
	e.refused(t, OpPurge, "bundled", "not a market plugin")
	if _, err := os.Stat(filepath.Join(e.data, "plugins", "bundled")); err != nil {
		t.Fatalf("data of the bundled plugin: %v", err)
	}
	bundledUID, ok := readUIDs(t, e.data)["bundled"]
	if !ok {
		t.Fatal("uid of the bundled plugin dropped")
	}

	e.run(t, "alpha")
	e.stage(t, "alpha", plugin("alpha", "v1"))
	e.mustOp(t, OpInstall, "alpha")
	e.refused(t, OpPurge, "alpha", "uninstall it first")
	if _, err := os.Stat(filepath.Join(e.data, "plugins", "alpha")); err != nil {
		t.Fatalf("data of the installed plugin: %v", err)
	}
	alphaUID := readUIDs(t, e.data)["alpha"]
	e.mustOp(t, OpUninstall, "alpha")
	e.mustOp(t, OpPurge, "alpha")

	e.run(t, "beta")
	chownCore(t, filepath.Join(e.data, "run", "plugins", "alpha.sock")) // as the core recreates it
	e.run(t, "alpha")
	uids := readUIDs(t, e.data)
	if uids["bundled"] != bundledUID || uids["beta"] == alphaUID || uids["alpha"] == alphaUID {
		t.Fatalf("retired uid %d assigned again: %v", alphaUID, uids)
	}
}

// TestCopyRefusesSwappedEntries: an entry the core swaps between the
// copy's stat and its open (here: handed to the open directly) is refused
// by the open and the check of the opened descriptor; a FIFO does not
// block the launcher.
func TestCopyRefusesSwappedEntries(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	for name, target := range map[string]string{"flink": "/etc/passwd", "dlink": "/etc"} {
		if err := os.Symlink(target, filepath.Join(src, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := unix.Mkfifo(filepath.Join(src, "fifo"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "hard"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(src, "hard"), filepath.Join(src, "hard2")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "file"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	open := func(p string) int {
		fd, err := unix.Open(p, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { unix.Close(fd) })
		return fd
	}
	srcFD, dstFD := open(src), open(dst)
	var st unix.Stat_t
	if err := unix.Fstat(srcFD, &st); err != nil {
		t.Fatal(err)
	}
	c := &treeCopy{limits: pluginpkg.PluginLimits, owner: uint32(os.Getuid()), dev: uint64(st.Dev)} //nolint:unconvert // per-arch types
	for _, tc := range []struct {
		name string
		dir  bool
	}{{"flink", false}, {"fifo", false}, {"hard", false}, {"dlink", true}, {"file", true}} {
		done := make(chan error, 1)
		go func() {
			if tc.dir {
				done <- c.subdir(srcFD, dstFD, tc.name, tc.name)
			} else {
				done <- c.file(srcFD, dstFD, tc.name, tc.name)
			}
		}()
		select {
		case err := <-done:
			if !errors.Is(err, pluginpkg.ErrUnsafe) {
				t.Errorf("%s: %v, want ErrUnsafe", tc.name, err)
			}
			t.Logf("%s: %v", tc.name, err)
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: copy blocked", tc.name)
		}
		if _, err := os.Lstat(filepath.Join(dst, tc.name)); !os.IsNotExist(err) {
			t.Errorf("%s: created in the copy", tc.name)
		}
	}
}

// TestInstallDoesNotWalkSymlinkedStaging: the core can replace a component
// of the staging path with a symlink to a directory only root may read.
// Install must not look inside it, nor tell the core what is there.
func TestInstallDoesNotWalkSymlinkedStaging(t *testing.T) {
	e := newRootEnv(t)
	hidden := filepath.Join(filepath.Dir(e.data), "rootonly")
	mkdir(t, filepath.Join(hidden, "demo"))
	const name = "distinctive-root-only-name"
	if err := unix.Mkfifo(filepath.Join(hidden, "demo", name), 0o600); err != nil {
		t.Fatal(err)
	}
	staging := filepath.Dir(e.staging("demo"))
	mkdir(t, filepath.Dir(staging))
	chownCore(t, filepath.Dir(staging))
	if err := os.Symlink(hidden, staging); err != nil {
		t.Fatal(err)
	}
	chownCore(t, staging)
	ev := e.op(t, OpInstall, "demo")
	if ev.Event != EventError || strings.Contains(ev.Message, name) || strings.Contains(ev.Message, hidden) {
		t.Fatalf("answer %+v", ev)
	}
	assertMissing(t, e.market("demo"), e.market("demo"+suffixNew))
}

// TestRemoveIsBounded: a directory that keeps filling up while it is
// removed (a leftover plugin process) ends removal with an error instead
// of blocking the request loop.
func TestRemoveIsBounded(t *testing.T) {
	dir := t.TempDir()
	mkdir(t, filepath.Join(dir, "data", "sub"))
	parent, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(parent)
	n := 0
	removeBatchHook = func(fd int) {
		n++
		f, err := unix.Openat(fd, fmt.Sprintf("refill%d", n), unix.O_CREAT|unix.O_WRONLY|unix.O_CLOEXEC, 0o600)
		if err == nil {
			unix.Close(f)
		}
	}
	t.Cleanup(func() { removeBatchHook = nil })
	err = removeAllAt(parent, "data")
	if err == nil || !strings.Contains(err.Error(), "keeps filling up") {
		t.Fatalf("removeAllAt = %v, want keeps filling up", err)
	}
	if n != maxRemovePasses {
		t.Fatalf("%d passes, want %d", n, maxRemovePasses)
	}

	// Without refills the same tree goes.
	removeBatchHook = nil
	if err := removeAllAt(parent, "data"); err != nil {
		t.Fatal(err)
	}
	assertMissing(t, filepath.Join(dir, "data"))
}
