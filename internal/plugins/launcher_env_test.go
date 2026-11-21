package plugins

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// TestBaseEnvPassesTestHooks: the unisolated launcher hands the test-hook
// switch on like the isolating one (launcher.PassedEnv), nothing else.
func TestBaseEnvPassesTestHooks(t *testing.T) {
	t.Setenv("SMARTHOME_TEST_HOOKS", "1")
	t.Setenv("SMARTHOME_SECRET_SOMETHING", "x")
	env := baseEnv()
	if !slices.Contains(env, "SMARTHOME_TEST_HOOKS=1") {
		t.Fatalf("baseEnv() = %v, want SMARTHOME_TEST_HOOKS=1", env)
	}
	for _, e := range env {
		if e == "SMARTHOME_SECRET_SOMETHING=x" {
			t.Fatalf("baseEnv() leaks %s", e)
		}
	}
	t.Setenv("SMARTHOME_TEST_HOOKS", "")
	if slices.Contains(baseEnv(), "SMARTHOME_TEST_HOOKS=1") {
		t.Fatal("test hooks passed although off")
	}
}

// TestExecLauncherKillsProcessGroup: what the plugin spawned dies with it
// when the context is cancelled, and Args reach the process.
func TestExecLauncherKillsProcessGroup(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "run.sh")
	body := "#!/bin/sh\nsleep 300 &\necho $! > \"$1\"\nwait\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	pidFile := filepath.Join(dir, "pid")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p, err := ExecLauncher{}.Start(ctx, LaunchSpec{PluginID: "x", Executable: script, Args: []string{pidFile},
		Dir: dir, DataDir: filepath.Join(dir, "data")})
	if err != nil {
		t.Fatal(err)
	}
	var pid int
	waitFor(t, "child pid", func() bool {
		raw, err := os.ReadFile(pidFile)
		if err != nil {
			return false
		}
		pid, err = strconv.Atoi(strings.TrimSpace(string(raw)))
		return err == nil
	})
	cancel()
	_ = p.Wait()
	waitFor(t, "child gone", func() bool {
		if syscall.Kill(pid, 0) != nil {
			return true
		}
		// Killed but not reaped (no init reaping in a container): a zombie.
		stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		return err == nil && strings.Contains(string(stat), ") Z ")
	})
}
