package plugins

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"smarthome/internal/pluginpkg"
)

// stagePlugin writes a market plugin id of version into staging/<id>
// with private modes (as the core's umask leaves them), replacing an
// earlier one. extra is appended to the manifest.
func stagePlugin(t *testing.T, staging, id, version, extra string) string {
	t.Helper()
	dir := filepath.Join(staging, id)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "ui"), 0o700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"plugin.yaml": fmt.Sprintf("id: %s\nname: {de: Markt, en: Market}\nversion: %s\nprotocol: 1\nexecutable: run\n%s",
			id, version, extra),
		"run":         "#!/bin/sh\n",
		"ui/page.js":  "//",
		"version.txt": version,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func installedVersion(t *testing.T, dir string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "version.txt"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func wantMode(t *testing.T, path string, want fs.FileMode) {
	t.Helper()
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := fi.Mode().Perm(); got != want {
		t.Fatalf("%s: mode %o, want %o", path, got, want)
	}
}

func wantMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("%s exists (%v)", path, err)
	}
}

func TestExecInstallerInstallRollback(t *testing.T) {
	// The core runs with umask 077: the installer must set modes itself.
	old := syscall.Umask(0o077)
	t.Cleanup(func() { syscall.Umask(old) })
	root := t.TempDir()
	in := ExecInstaller{MarketDir: filepath.Join(root, "market", "plugins"),
		StagingDir: filepath.Join(root, "core", "market", "staging"), DataDir: filepath.Join(root, "plugins")}
	ctx := context.Background()
	cur := filepath.Join(in.MarketDir, "mk")

	if err := in.Rollback(ctx, "mk"); err == nil {
		t.Fatal("rollback without a previous version succeeded")
	}
	stagePlugin(t, in.StagingDir, "mk", "1.0.0", "")
	if err := in.Install(ctx, "mk"); err != nil {
		t.Fatal(err)
	}
	if v := installedVersion(t, cur); v != "1.0.0" {
		t.Fatalf("installed %s", v)
	}
	wantMode(t, cur, 0o755)
	wantMode(t, filepath.Join(cur, "ui"), 0o755)
	wantMode(t, filepath.Join(cur, "ui", "page.js"), 0o644)
	wantMode(t, filepath.Join(cur, "plugin.yaml"), 0o644)
	wantMode(t, filepath.Join(cur, "run"), 0o755)
	wantMissing(t, cur+".prev")
	wantMissing(t, cur+".new")
	got := DiscoverOrigins(nil, nil, in.MarketDir)
	if len(got) != 1 || got[0].Manifest.ID != "mk" || got[0].Origin != OriginMarket {
		t.Fatalf("discovered %+v", got)
	}

	// Update: the current version becomes the previous one.
	stagePlugin(t, in.StagingDir, "mk", "2.0.0", "")
	if err := in.Install(ctx, "mk"); err != nil {
		t.Fatal(err)
	}
	if v, p := installedVersion(t, cur), installedVersion(t, cur+".prev"); v != "2.0.0" || p != "1.0.0" {
		t.Fatalf("after update: current %s, previous %s", v, p)
	}
	// A third version replaces the old previous one.
	stagePlugin(t, in.StagingDir, "mk", "3.0.0", "")
	if err := in.Install(ctx, "mk"); err != nil {
		t.Fatal(err)
	}
	if v, p := installedVersion(t, cur), installedVersion(t, cur+".prev"); v != "3.0.0" || p != "2.0.0" {
		t.Fatalf("after second update: current %s, previous %s", v, p)
	}

	// Rollback swaps both ways.
	if err := in.Rollback(ctx, "mk"); err != nil {
		t.Fatal(err)
	}
	if v, p := installedVersion(t, cur), installedVersion(t, cur+".prev"); v != "2.0.0" || p != "3.0.0" {
		t.Fatalf("after rollback: current %s, previous %s", v, p)
	}
	wantMissing(t, cur+".swap")
	if err := in.Rollback(ctx, "mk"); err != nil {
		t.Fatal(err)
	}
	if v := installedVersion(t, cur); v != "3.0.0" {
		t.Fatalf("after second rollback: %s", v)
	}

	// Uninstall removes every version, Purge the data directory.
	if err := os.MkdirAll(filepath.Join(in.DataDir, "mk"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := in.Uninstall(ctx, "mk"); err != nil {
		t.Fatal(err)
	}
	wantMissing(t, cur)
	wantMissing(t, cur+".prev")
	if _, err := os.Stat(filepath.Join(in.DataDir, "mk")); err != nil {
		t.Fatalf("data directory removed by uninstall: %v", err)
	}
	if err := in.Purge(ctx, "mk"); err != nil {
		t.Fatal(err)
	}
	wantMissing(t, filepath.Join(in.DataDir, "mk"))
}

func TestExecInstallerRefuses(t *testing.T) {
	root := t.TempDir()
	in := ExecInstaller{MarketDir: filepath.Join(root, "market"), StagingDir: filepath.Join(root, "staging"),
		DataDir: filepath.Join(root, "plugins")}
	ctx := context.Background()
	cur := filepath.Join(in.MarketDir, "mk")
	stagePlugin(t, in.StagingDir, "mk", "1.0.0", "")
	if err := in.Install(ctx, "mk"); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name  string
		stage func(dir string)
	}{
		{"symlink", func(dir string) {
			if err := os.Symlink("/etc/passwd", filepath.Join(dir, "ui", "link.js")); err != nil {
				t.Fatal(err)
			}
		}},
		{"hardlink", func(dir string) {
			if err := os.Link(filepath.Join(dir, "run"), filepath.Join(dir, "run2")); err != nil {
				t.Fatal(err)
			}
		}},
		{"fifo", func(dir string) {
			if err := syscall.Mkfifo(filepath.Join(dir, "fifo"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"builtin", func(dir string) { stagePlugin(t, in.StagingDir, "mk", "2.0.0", "builtin: true\n") }},
		{"other id", func(dir string) {
			m := "id: other\nname: {de: X, en: X}\nversion: 2.0.0\nprotocol: 1\nexecutable: run\n"
			if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(m), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"invalid manifest", func(dir string) {
			if err := os.Remove(filepath.Join(dir, "run")); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := stagePlugin(t, in.StagingDir, "mk", "2.0.0", "")
			c.stage(dir)
			err := in.Install(ctx, "mk")
			if err == nil {
				t.Fatal("install succeeded")
			}
			t.Log(err)
			// The installed version is untouched, nothing is left behind.
			if v := installedVersion(t, cur); v != "1.0.0" {
				t.Fatalf("current version %s", v)
			}
			wantMissing(t, cur+".new")
			wantMissing(t, cur+".prev")
		})
	}

	// The staging directory itself must not be a symlink.
	other := stagePlugin(t, t.TempDir(), "mk", "2.0.0", "")
	if err := os.RemoveAll(filepath.Join(in.StagingDir, "mk")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, filepath.Join(in.StagingDir, "mk")); err != nil {
		t.Fatal(err)
	}
	if err := in.Install(ctx, "mk"); !errors.Is(err, pluginpkg.ErrUnsafe) {
		t.Fatalf("symlinked staging directory: %v", err)
	}
	for _, id := range []string{"../x", "mk.prev", ""} {
		for name, op := range map[string]func(context.Context, string) error{
			"install": in.Install, "rollback": in.Rollback, "uninstall": in.Uninstall, "purge": in.Purge} {
			if err := op(ctx, id); err == nil {
				t.Fatalf("%s %q succeeded", name, id)
			}
		}
	}
}
