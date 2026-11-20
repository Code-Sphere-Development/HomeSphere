//go:build linux

package main

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// procStatus returns the "Uid:" (real uid) and "PPid:" fields of a process.
func procStatus(pid int) (uid, ppid int, ok bool) {
	raw, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "status"))
	if err != nil {
		return 0, 0, false
	}
	for _, line := range strings.Split(string(raw), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		switch f[0] {
		case "Uid:":
			uid, _ = strconv.Atoi(f[1])
		case "PPid:":
			ppid, _ = strconv.Atoi(f[1])
		case "State:":
			if f[1] == "Z" {
				return 0, 0, false
			}
		}
	}
	return uid, ppid, true
}

func children(pid int) []int {
	entries, _ := os.ReadDir("/proc")
	var out []int
	for _, e := range entries {
		n, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		if _, ppid, ok := procStatus(n); ok && ppid == pid {
			out = append(out, n)
		}
	}
	return out
}

func TestServeAsRootStartsLauncherAndDropsPrivileges(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root (run with make test-linux)")
	}
	base, err := os.MkdirTemp("", "shs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	bin := filepath.Join(base, "smarthome")
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(base, "data")
	// Left behind by an earlier run as root: owned by root, too open.
	if err := os.MkdirAll(filepath.Join(data, "backups"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "secret.key"), make([]byte, 32), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(base, 0o755); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(bin, "serve", "--data-dir", data, "--listen", "127.0.0.1:18089",
		"--plugin-dir", filepath.Join(base, "plugins"))
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-exited
	})

	deadline := time.Now().Add(20 * time.Second)
	for {
		resp, err := http.Get("http://127.0.0.1:18089/api/v1/ping")
		if err == nil {
			resp.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("serve not reachable: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}

	if uid, _, ok := procStatus(cmd.Process.Pid); !ok || uid != coreUID {
		t.Fatalf("core runs as uid %d, want %d", uid, coreUID)
	}
	kids := children(cmd.Process.Pid)
	if len(kids) != 1 {
		t.Fatalf("core has children %v, want the launcher only", kids)
	}
	launcherPID := kids[0]
	if uid, _, _ := procStatus(launcherPID); uid != 0 {
		t.Fatalf("launcher runs as uid %d, want 0", uid)
	}

	for path, want := range map[string]os.FileMode{
		data:                                os.ModeDir | 0o711,
		filepath.Join(data, "backups"):      os.ModeDir | 0o700,
		filepath.Join(data, "secret.key"):   0o600,
		filepath.Join(data, "smarthome.db"): 0o600,
	} {
		fi, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if uid := int(fi.Sys().(*syscall.Stat_t).Uid); uid != coreUID || fi.Mode() != want {
			t.Errorf("%s: uid %d mode %v, want uid %d mode %v", path, uid, fi.Mode(), coreUID, want)
		}
	}

	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-exited:
		if err != nil {
			t.Fatalf("serve exited: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("serve did not stop")
	}
	exited <- nil // for the cleanup
	deadline = time.Now().Add(10 * time.Second)
	for {
		if _, _, ok := procStatus(launcherPID); !ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("launcher still running after the core stopped")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestChownForCoreFollowsNoSymlinks(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root (run with make test-linux)")
	}
	base := t.TempDir()
	data := filepath.Join(base, "data")
	victim := filepath.Join(base, "victim")
	for _, d := range []string{data, filepath.Join(victim, "plugins")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	victimKey := filepath.Join(base, "victim.key")
	if err := os.WriteFile(victimKey, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// Planted by a compromised core in its data directory.
	if err := os.Symlink(victim, filepath.Join(data, "run")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victimKey, filepath.Join(data, "secret.key")); err != nil {
		t.Fatal(err)
	}
	if err := chownForCore(data); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{victim, filepath.Join(victim, "plugins"), victimKey} {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if uid := fi.Sys().(*syscall.Stat_t).Uid; uid != 0 {
			t.Errorf("%s chowned to %d through a symlink", p, uid)
		}
	}
	fi, err := os.Stat(data)
	if err != nil {
		t.Fatal(err)
	}
	if uid := fi.Sys().(*syscall.Stat_t).Uid; uid != coreUID {
		t.Errorf("data directory owned by %d, want %d", uid, coreUID)
	}
}
