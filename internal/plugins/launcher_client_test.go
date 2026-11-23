package plugins

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeLauncher is the launcher side of a LauncherClient test: it records
// the raw request lines and lets the test answer them.
type fakeLauncher struct {
	conn net.Conn
	reqs chan string
}

func newFakeLauncher(t *testing.T, dataDir string) (*LauncherClient, *fakeLauncher) {
	t.Helper()
	core, l := net.Pipe()
	f := &fakeLauncher{conn: l, reqs: make(chan string, 16)}
	go func() {
		sc := bufio.NewScanner(l)
		for sc.Scan() {
			f.reqs <- sc.Text()
		}
		close(f.reqs)
	}()
	c := NewLauncherClient(core, dataDir)
	t.Cleanup(func() { c.Close(); l.Close() })
	return c, f
}

func (f *fakeLauncher) expect(t *testing.T, want string) {
	t.Helper()
	select {
	case got := <-f.reqs:
		if got != want {
			t.Fatalf("request %s, want %s", got, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("no request, want %s", want)
	}
}

func (f *fakeLauncher) reply(t *testing.T, format string, args ...any) {
	t.Helper()
	if _, err := io.WriteString(f.conn, fmt.Sprintf(format, args...)+"\n"); err != nil {
		t.Fatal(err)
	}
}

func specFor(dataDir, id string) LaunchSpec {
	return LaunchSpec{PluginID: id, Executable: "/ignored/" + id, Dir: "/ignored",
		DataDir: filepath.Join(dataDir, "plugins", id), Socket: filepath.Join(dataDir, "run", "plugins", id+".sock")}
}

type startResult struct {
	p   Process
	err error
}

func startAsync(c *LauncherClient, ctx context.Context, spec LaunchSpec) chan startResult {
	ch := make(chan startResult, 1)
	go func() {
		p, err := c.Start(ctx, spec)
		ch <- startResult{p, err}
	}()
	return ch
}

func waitAsync(p Process) chan error {
	ch := make(chan error, 1)
	go func() { ch <- p.Wait() }()
	return ch
}

func recvErr(t *testing.T, ch chan error) error {
	t.Helper()
	select {
	case err := <-ch:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("Wait did not return")
		return nil
	}
}

func TestLauncherClientSendsOnlyThePluginID(t *testing.T) {
	data := "/data"
	c, f := newFakeLauncher(t, data)
	res := startAsync(c, context.Background(), specFor(data, "alpha"))
	f.expect(t, `{"op":"start","plugin_id":"alpha"}`)
	f.reply(t, `{"event":"started","plugin_id":"alpha"}`)
	r := <-res
	if r.err != nil {
		t.Fatal(r.err)
	}
	wait := waitAsync(r.p)
	f.reply(t, `{"event":"exit","plugin_id":"alpha","code":3}`)
	if err := recvErr(t, wait); err == nil || !strings.Contains(err.Error(), "3") {
		t.Fatalf("Wait = %v, want exit status 3", err)
	}

	// The ID is free again.
	res = startAsync(c, context.Background(), specFor(data, "alpha"))
	f.expect(t, `{"op":"start","plugin_id":"alpha"}`)
	f.reply(t, `{"event":"started","plugin_id":"alpha"}`)
	r = <-res
	if r.err != nil {
		t.Fatal(r.err)
	}
	wait = waitAsync(r.p)
	f.reply(t, `{"event":"exit","plugin_id":"alpha","code":0}`)
	if err := recvErr(t, wait); err != nil {
		t.Fatalf("Wait = %v, want nil", err)
	}
}

func TestLauncherClientStartError(t *testing.T) {
	c, f := newFakeLauncher(t, "/data")
	res := startAsync(c, context.Background(), specFor("/data", "alpha"))
	f.expect(t, `{"op":"start","plugin_id":"alpha"}`)
	f.reply(t, `{"event":"error","plugin_id":"alpha","message":"unknown plugin"}`)
	if r := <-res; r.err == nil || !strings.Contains(r.err.Error(), "unknown plugin") {
		t.Fatalf("Start = %v", r.err)
	}
}

func TestLauncherClientStopAndKill(t *testing.T) {
	c, f := newFakeLauncher(t, "/data")
	ctx, cancel := context.WithCancel(context.Background())
	res := startAsync(c, ctx, specFor("/data", "alpha"))
	f.expect(t, `{"op":"start","plugin_id":"alpha"}`)
	f.reply(t, `{"event":"started","plugin_id":"alpha"}`)
	r := <-res
	if r.err != nil {
		t.Fatal(r.err)
	}
	cancel()
	f.expect(t, `{"op":"stop","plugin_id":"alpha"}`)
	if err := r.p.Kill(); err != nil {
		t.Fatal(err)
	}
	f.expect(t, `{"op":"kill","plugin_id":"alpha"}`)
	wait := waitAsync(r.p)
	f.reply(t, `{"event":"exit","plugin_id":"alpha","code":-1}`)
	if err := recvErr(t, wait); err == nil {
		t.Fatal("Wait = nil after a kill")
	}
}

func TestLauncherClientRejectsForeignPaths(t *testing.T) {
	c, f := newFakeLauncher(t, "/data")
	for _, spec := range []LaunchSpec{
		{PluginID: "alpha", DataDir: "/elsewhere/alpha", Socket: "/data/run/plugins/alpha.sock"},
		{PluginID: "alpha", DataDir: "/data/plugins/alpha", Socket: "/tmp/alpha.sock"},
	} {
		if _, err := c.Start(context.Background(), spec); err == nil {
			t.Fatalf("Start(%+v) accepted", spec)
		}
	}
	select {
	case req := <-f.reqs:
		t.Fatalf("request sent: %s", req)
	default:
	}
}

func TestLauncherClientConnectionLost(t *testing.T) {
	c, f := newFakeLauncher(t, "/data")
	res := startAsync(c, context.Background(), specFor("/data", "alpha"))
	f.expect(t, `{"op":"start","plugin_id":"alpha"}`)
	f.reply(t, `{"event":"started","plugin_id":"alpha"}`)
	r := <-res
	if r.err != nil {
		t.Fatal(r.err)
	}
	wait := waitAsync(r.p)
	pending := startAsync(c, context.Background(), specFor("/data", "beta"))
	f.expect(t, `{"op":"start","plugin_id":"beta"}`)
	f.conn.Close()
	if err := recvErr(t, wait); err == nil {
		t.Fatal("Wait = nil after the launcher went away")
	}
	select {
	case r := <-pending:
		if r.err == nil {
			t.Fatal("pending Start succeeded after the launcher went away")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("pending Start did not return")
	}
	if _, err := c.Start(context.Background(), specFor("/data", "gamma")); err == nil {
		t.Fatal("Start succeeded without a launcher")
	}
}

func TestHostIsolationEnabled(t *testing.T) {
	if NewHost(HostConfig{}, nil, nil, nil, ExecLauncher{}).IsolationEnabled() {
		t.Fatal("ExecLauncher reported as isolating")
	}
	c, _ := newFakeLauncher(t, "/data")
	if !NewHost(HostConfig{}, nil, nil, nil, c).IsolationEnabled() {
		t.Fatal("LauncherClient not reported as isolating")
	}
}

func operateAsync(f func(context.Context, string) error, ctx context.Context, id string) chan error {
	ch := make(chan error, 1)
	go func() { ch <- f(ctx, id) }()
	return ch
}

// TestLauncherClientInstallWaitsForDone: the market operations send only
// op and plugin ID and wait for the launcher's answer to that op; events
// of a running plugin do not end the wait, and only one operation per
// plugin can be outstanding.
func TestLauncherClientInstallWaitsForDone(t *testing.T) {
	c, f := newFakeLauncher(t, "/data")
	res := operateAsync(c.Install, context.Background(), "demo")
	f.expect(t, `{"op":"install","plugin_id":"demo"}`)
	if err := c.Rollback(context.Background(), "demo"); err == nil || !strings.Contains(err.Error(), "still running") {
		t.Fatalf("concurrent Rollback = %v, want refusal", err)
	}
	// A start error (no op) and the answer to another op are not the answer.
	f.reply(t, `{"event":"error","plugin_id":"demo","message":"start failed"}`)
	f.reply(t, `{"event":"done","op":"purge","plugin_id":"demo"}`)
	select {
	case err := <-res:
		t.Fatalf("Install returned %v before its answer", err)
	case <-time.After(100 * time.Millisecond):
	}
	f.reply(t, `{"event":"done","op":"install","plugin_id":"demo"}`)
	if err := recvErr(t, res); err != nil {
		t.Fatalf("Install = %v", err)
	}

	for _, tc := range []struct {
		op string
		fn func(context.Context, string) error
	}{{"rollback", c.Rollback}, {"uninstall", c.Uninstall}, {"purge", c.Purge}} {
		res := operateAsync(tc.fn, context.Background(), "demo")
		f.expect(t, fmt.Sprintf(`{"op":%q,"plugin_id":"demo"}`, tc.op))
		f.reply(t, `{"event":"error","op":%q,"plugin_id":"demo","message":"plugin demo is running"}`, tc.op)
		if err := recvErr(t, res); err == nil || !strings.Contains(err.Error(), "is running") {
			t.Fatalf("%s = %v, want the launcher's error", tc.op, err)
		}
	}

	// A cancelled operation stays outstanding until the launcher answers.
	ctx, cancel := context.WithCancel(context.Background())
	res = operateAsync(c.Install, ctx, "demo")
	f.expect(t, `{"op":"install","plugin_id":"demo"}`)
	cancel()
	if err := recvErr(t, res); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled Install = %v", err)
	}
	if err := c.Uninstall(context.Background(), "demo"); err == nil {
		t.Fatal("Uninstall accepted while the install is unanswered")
	}
	f.reply(t, `{"event":"done","op":"install","plugin_id":"demo"}`)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		c.mu.Lock()
		n := len(c.ops)
		c.mu.Unlock()
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("late answer not taken")
		}
	}
	res = operateAsync(c.Uninstall, context.Background(), "demo")
	f.expect(t, `{"op":"uninstall","plugin_id":"demo"}`)
	f.conn.Close()
	if err := recvErr(t, res); !errors.Is(err, ErrLauncherGone) {
		t.Fatalf("Uninstall after the launcher went away = %v", err)
	}
}
