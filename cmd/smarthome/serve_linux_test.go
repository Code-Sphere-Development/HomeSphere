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

	"smarthome/internal/paths"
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

// procField returns a field of /proc/<pid>/status.
func procField(pid int, name string) string {
	raw, _ := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "status"))
	for _, line := range strings.Split(string(raw), "\n") {
		if v, ok := strings.CutPrefix(line, name); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func waitPath(t *testing.T, p string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Lstat(p); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s not created", p)
		}
		time.Sleep(20 * time.Millisecond)
	}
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
	build.Env = append(os.Environ(), "CGO_ENABLED=0") // as released
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(base, "data")
	l := paths.New(data)
	// Left behind by an earlier run as root: owned by root, too open.
	if err := os.MkdirAll(l.Backups(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(l.SecretKey(), make([]byte, 32), 0o600); err != nil {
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

	waitPath(t, l.Launcher()) // created after no_new_privs was set
	waitPath(t, l.Plugins())
	if nnp := procField(launcherPID, "NoNewPrivs:"); nnp != "1" {
		t.Errorf("launcher NoNewPrivs = %q, want 1", nnp)
	}
	for path, want := range map[string]struct {
		uid  int
		mode os.FileMode
	}{
		data:              {0, os.ModeDir | 0o711},
		l.Core():          {coreUID, os.ModeDir | 0o700},
		l.Backups():       {coreUID, os.ModeDir | 0o700},
		l.SecretKey():     {coreUID, 0o600},
		l.DB():            {coreUID, 0o600},
		l.Run():           {0, os.ModeDir | 0o711},
		l.PluginSockets(): {coreUID, os.ModeDir | 0o711},
		l.Launcher():      {0, os.ModeDir | 0o700},
		l.Plugins():       {0, os.ModeDir | 0o711},
	} {
		fi, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if uid := int(fi.Sys().(*syscall.Stat_t).Uid); uid != want.uid || fi.Mode() != want.mode {
			t.Errorf("%s: uid %d mode %v, want uid %d mode %v", path, uid, fi.Mode(), want.uid, want.mode)
		}
	}

	// The core user cannot move the root-owned state away (the attack that
	// reset the uid map: rename launcher/ and plugins/).
	for _, p := range []string{l.Launcher(), l.Plugins(), l.Run()} {
		mv := exec.Command("/bin/mv", p, p+".old")
		mv.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: coreUID, Gid: coreGID, Groups: []uint32{}}}
		out, err := mv.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "Permission denied") {
			t.Errorf("core user moved %s: err %v, output %s", p, err, out)
		}
		if _, err := os.Lstat(p); err != nil {
			t.Errorf("%s gone: %v", p, err)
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
