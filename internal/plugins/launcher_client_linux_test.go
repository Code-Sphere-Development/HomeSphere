//go:build linux

package plugins

import (
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"smarthome/internal/launcher"
)

// TestHostWithIsolatingLauncher runs the fake plugin through the real
// launcher (in-process, as root) and the LauncherClient: the plugin runs
// as its own UID and still reaches the core over its socket.
func TestHostWithIsolatingLauncher(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root (run with make test-linux)")
	}
	e := newEnvWithLauncher(t, func(root string) Launcher {
		srv, err := launcher.NewServer(launcher.Config{DataDir: root, CoreUID: 0, CoreGID: 0, Stderr: os.Stderr,
			Resolve: func(id string) (launcher.Target, error) {
				for _, m := range Discover([]string{filepath.Join(root, "p")}) {
					if m.ID == id {
						return launcher.Target{Exe: filepath.Join(m.Dir, m.Executable)}, nil
					}
				}
				return launcher.Target{}, launcher.ErrUnknownPlugin
			}})
		if err != nil {
			t.Fatal(err)
		}
		core, l := net.Pipe()
		done := make(chan struct{})
		go func() { _ = srv.Serve(l); close(done) }()
		c := NewLauncherClient(core, root)
		t.Cleanup(func() { c.Close(); <-done; srv.Close() })
		return c
	}, fakeSpec{id: "fake", builtin: true})
	if !e.host.IsolationEnabled() {
		t.Fatal("isolation not reported")
	}
	e.start(t)
	e.waitReady(t, "fake")
	e.waitReported(t, "fake", "cap1", "available", `{"on":false}`)

	root := filepath.Dir(filepath.Dir(e.host.cfg.RunDir))
	fi, err := os.Stat(filepath.Join(root, "plugins", "fake"))
	if err != nil {
		t.Fatal(err)
	}
	if uid := fi.Sys().(*syscall.Stat_t).Uid; uid < launcher.UIDBase {
		t.Fatalf("plugin data dir owned by %d, want a plugin UID", uid)
	}
}
