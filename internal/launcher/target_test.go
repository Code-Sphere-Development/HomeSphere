package launcher

import (
	"os"
	"path/filepath"
	"slices"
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

func nodeTree(t *testing.T) (info ManifestInfo, node string) {
	t.Helper()
	asOwner(t)
	dir := pluginTree(t)
	if err := os.MkdirAll(filepath.Join(dir, "dist"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "dist", "index.js"), []byte("//\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(filepath.Dir(dir), "nodebin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	node = filepath.Join(bin, "node")
	if err := os.WriteFile(node, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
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

	t.Run("node writable by others", func(t *testing.T) {
		if err := os.Chmod(node, 0o777); err != nil {
			t.Fatal(err)
		}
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
	fi, _ := os.Stat(dev)
	gid := fi.Sys().(*syscall.Stat_t).Gid
	if got := serialGroups(dir); !slices.Contains(got, gid) || !slices.IsSorted(got) {
		t.Fatalf("serialGroups = %v, want it to contain %d", got, gid)
	}
}
