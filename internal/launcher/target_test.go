package launcher

import (
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// asOwner makes files of the current user count as root's for the test.
func asOwner(t *testing.T) {
	t.Helper()
	old := rootUID
	rootUID = uint32(os.Geteuid())
	t.Cleanup(func() { rootUID = old })
}

// nodeTree builds a plugin and a node binary below /opt: trustedBinary
// checks every ancestor directory, and /tmp is world-writable. Root only.
func nodeTree(t *testing.T) (info ManifestInfo, node string) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("needs root (run with make test-linux)")
	}
	base, err := os.MkdirTemp("/opt", "shnode")
	if err != nil {
		t.Skipf("no /opt: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	if err := os.Chmod(base, 0o755); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "p")
	bin := filepath.Join(base, "nodebin", "deep")
	for _, d := range []string{filepath.Join(dir, "dist"), bin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range map[string]string{
		filepath.Join(dir, "plugin.yaml"):      "id: x\n",
		filepath.Join(dir, "dist", "index.js"): "//\n",
		filepath.Join(bin, "node"):             "#!/bin/sh\n",
	} {
		if err := os.WriteFile(name, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	node = filepath.Join(bin, "node")
	t.Setenv(EnvNode, node)
	return ManifestInfo{Dir: dir, ManifestName: "plugin.yaml", Executable: "dist/index.js", Runtime: RuntimeNode}, node
}

func TestResolveNodeTarget(t *testing.T) {
	info, node := nodeTree(t)
	got, err := ResolveTarget(info)
	if err != nil {
		t.Fatal(err)
	}
	if got.Exe != node || !slices.Equal(got.Args, []string{filepath.Join(info.Dir, "dist", "index.js")}) || len(got.ExtraGroups) != 0 {
		t.Fatalf("target = %+v", got)
	}

	t.Run("explicit node path wins over the environment", func(t *testing.T) {
		t.Setenv(EnvNode, "/nonexistent/node")
		explicit := info
		explicit.Node = node
		if got, err := ResolveTarget(explicit); err != nil || got.Exe != node {
			t.Fatalf("target = %+v, %v", got, err)
		}
	})
	t.Run("node writable by others", func(t *testing.T) {
		if err := os.Chmod(node, 0o777); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(node, 0o755)
		if _, err := ResolveTarget(info); err == nil || !strings.Contains(err.Error(), "owned by root") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("writable grandparent directory", func(t *testing.T) {
		gp := filepath.Dir(filepath.Dir(node))
		if err := os.Chmod(gp, 0o777); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(gp, 0o755)
		if _, err := ResolveTarget(info); err == nil || !strings.Contains(err.Error(), "owned by root") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("script outside the plugin directory", func(t *testing.T) {
		bad := info
		bad.Executable = "../x.js"
		if _, err := ResolveTarget(bad); err == nil {
			t.Fatal("script outside the plugin directory accepted")
		}
	})
	t.Run("unknown runtime", func(t *testing.T) {
		bad := info
		bad.Runtime = "python"
		if _, err := ResolveTarget(bad); err == nil {
			t.Fatal("unknown runtime accepted")
		}
	})
}

func TestLauncherNode(t *testing.T) {
	t.Setenv(EnvNode, "")
	if got, err := launcherNode("/usr/bin/node"); err != nil || got != "/usr/bin/node" {
		t.Fatalf("explicit: %q, %v", got, err)
	}
	if _, err := launcherNode("node"); err == nil {
		t.Fatal("relative node path accepted")
	}
	t.Setenv("PATH", "/nonexistent") // the launcher's lookup must not use PATH
	if got, err := launcherNode(""); err == nil {
		if !strings.HasPrefix(got, "/usr/") && !strings.HasPrefix(got, "/bin/") && !strings.HasPrefix(got, "/sbin/") {
			t.Fatalf("lookup returned %q outside the safe path", got)
		}
	}
}

func TestResolveNativeTargetHasNoArgs(t *testing.T) {
	asOwner(t)
	dir := pluginTree(t)
	got, err := ResolveTarget(ManifestInfo{Dir: dir, ManifestName: "plugin.yaml", Executable: "bin/run"})
	if err != nil || got.Exe != filepath.Join(dir, "bin", "run") || got.Args != nil || got.ExtraGroups != nil {
		t.Fatalf("target = %+v, %v", got, err)
	}
}

func TestResolveSerialOnlyForBuiltin(t *testing.T) {
	asOwner(t)
	dir := pluginTree(t)
	info := ManifestInfo{Dir: dir, ManifestName: "plugin.yaml", Executable: "bin/run", Devices: []string{DeviceSerial}}
	if _, err := ResolveTarget(info); err == nil {
		t.Fatal("serial device granted to a non-builtin plugin")
	}
	info.Builtin = true
	if _, err := ResolveTarget(info); err != nil {
		t.Fatal(err)
	}
}

func TestSerialGroups(t *testing.T) {
	dir := t.TempDir()
	dev := filepath.Join(dir, "ttyUSB0")
	if err := os.WriteFile(dev, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dev, filepath.Join(dir, "usb-adapter")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "gone"), filepath.Join(dir, "dangling")); err != nil {
		t.Fatal(err)
	}
	// Regular files are no serial devices: no group from them.
	fi, _ := os.Stat(dev)
	gid := fi.Sys().(*syscall.Stat_t).Gid
	if got := serialGroups(dir); slices.Contains(got, gid) && gid != 0 && !slices.Contains(got, dialoutGID(t)) {
		t.Fatalf("serialGroups = %v took the group of a regular file", got)
	}
	if slices.Contains(serialGroups(dir), 0) {
		t.Fatal("root group granted")
	}
}

func dialoutGID(t *testing.T) uint32 {
	t.Helper()
	g, err := user.LookupGroup("dialout")
	if err != nil {
		return 0
	}
	n, _ := strconv.ParseUint(g.Gid, 10, 32)
	return uint32(n)
}
