package stream

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"smarthome/internal/health"
	"smarthome/internal/plugins"
	"smarthome/internal/stream/go2rtctest"
)

// envFake makes the test binary act as go2rtc (see TestMain): it reads the
// generated configuration and serves the test double where it says.
const envFake = "STREAM_TEST_FAKE_GO2RTC"

func TestMain(m *testing.M) {
	if os.Getenv(envFake) == "1" {
		fakeGo2RTC()
		return
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	os.Exit(m.Run())
}

// fakeGo2RTC is the main of the fake go2rtc process: -config <path>.
func fakeGo2RTC() {
	if len(os.Args) != 3 || os.Args[1] != "-config" {
		fmt.Fprintln(os.Stderr, "usage: -config <path>")
		os.Exit(2)
	}
	raw, err := os.ReadFile(os.Args[2])
	if err != nil {
		os.Exit(3)
	}
	var c go2rtcConfig
	if err := yaml.Unmarshal(raw, &c); err != nil {
		os.Exit(4)
	}
	d := go2rtctest.New()
	d.Username, d.Password = c.API.Username, c.API.Password
	ln, err := net.Listen("tcp", c.API.Listen)
	if err != nil {
		os.Exit(5)
	}
	if c.SRTP != nil {
		pc, err := net.ListenPacket("udp", c.SRTP.Listen)
		if err != nil {
			os.Exit(6)
		}
		defer pc.Close()
	}
	fmt.Println("[api] listen addr=" + c.API.Listen + " src=rtsp://user:secret@cam/x?token=abc")
	_ = http.Serve(ln, d)
}

// fakeSource is the plugin side: it counts requests and answers from a
// list (the last answer repeats).
type fakeSource struct {
	mu      sync.Mutex
	answers []plugins.StreamSource
	err     error
	calls   int
}

func (f *fakeSource) StreamSource(_ context.Context, _ string) (plugins.StreamSource, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.err != nil {
		return plugins.StreamSource{}, f.err
	}
	i := min(f.calls-1, len(f.answers)-1)
	return f.answers[i], nil
}

func (f *fakeSource) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// fakeClock drives Now and AfterFunc.
type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*fakeTimer
}

type fakeTimer struct {
	at      time.Time
	f       func()
	stopped bool
}

func newClock() *fakeClock { return &fakeClock{now: time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)} }

func (c *fakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }

func (c *fakeClock) AfterFunc(d time.Duration, f func()) func() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &fakeTimer{at: c.now.Add(d), f: f}
	c.timers = append(c.timers, t)
	return func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		was := !t.stopped
		t.stopped = true
		return was
	}
}

// pending is the number of armed timers.
func (c *fakeClock) pending() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, t := range c.timers {
		if !t.stopped {
			n++
		}
	}
	return n
}

// Advance moves the clock and runs the timers that became due.
func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	var due []func()
	for _, t := range c.timers {
		if !t.stopped && !t.at.After(c.now) {
			t.stopped = true
			due = append(due, t.f)
		}
	}
	c.mu.Unlock()
	for _, f := range due {
		f()
	}
}

// newTestManager returns a Manager on a go2rtc test double.
func newTestManager(t *testing.T, src *fakeSource) (*Manager, *go2rtctest.Double, *fakeClock) {
	t.Helper()
	d := go2rtctest.New()
	srv := d.Start()
	t.Cleanup(srv.Close)
	clock := newClock()
	m := New(Config{Sources: src, Endpoint: &Endpoint{BaseURL: srv.URL, Username: d.Username, Password: d.Password},
		Now: clock.Now, AfterFunc: clock.AfterFunc})
	t.Cleanup(m.Close)
	return m, d, clock
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func mjpegSource() plugins.StreamSource {
	return plugins.StreamSource{URL: "http://127.0.0.1:9/camera.mjpeg", Kind: plugins.StreamMJPEG}
}

// TestGeneratedConfigBindsLoopbackOnly: every listener of go2rtc is on
// 127.0.0.1, the RTSP server is off, the API needs a password (also from
// loopback), serves only the paths the core uses and allows no foreign
// origin; risky modules do not run.
func TestGeneratedConfigBindsLoopbackOnly(t *testing.T) {
	raw, err := buildConfig(41001, 41002, "user", "secret", nil)
	if err != nil {
		t.Fatal(err)
	}
	var tree map[string]map[string]any
	if err := yaml.Unmarshal(raw, &tree); err != nil {
		t.Fatalf("not YAML: %v\n%s", err, raw)
	}
	listens := 0
	for section, m := range tree {
		for k, v := range m {
			if k != "listen" && !strings.HasSuffix(k, "_listen") {
				continue
			}
			s, _ := v.(string)
			if s == "" {
				continue
			}
			listens++
			host, _, err := net.SplitHostPort(s)
			if err != nil || host != "127.0.0.1" {
				t.Fatalf("%s.%s = %q: not bound to 127.0.0.1", section, k, s)
			}
		}
	}
	if listens != 2 {
		t.Fatalf("expected API and WebRTC listeners, got %d:\n%s", listens, raw)
	}
	if tree["api"]["listen"] != "127.0.0.1:41001" || tree["webrtc"]["listen"] != "127.0.0.1:41002" {
		t.Fatalf("ports: %s", raw)
	}
	if v, ok := tree["rtsp"]["listen"]; !ok || v != "" {
		t.Fatalf("RTSP server not disabled: %s", raw)
	}
	if _, ok := tree["api"]["origin"]; ok {
		t.Fatalf("api.origin set: %s", raw)
	}
	if tree["api"]["username"] != "user" || tree["api"]["password"] != "secret" || tree["api"]["local_auth"] != true {
		t.Fatalf("API auth: %s", raw)
	}
	paths := fmt.Sprint(tree["api"]["allow_paths"])
	if paths != "[/api/streams /api/ws]" {
		t.Fatalf("allow_paths %s", paths)
	}
	if ice, ok := tree["webrtc"]["ice_servers"].([]any); !ok || len(ice) != 0 {
		t.Fatalf("default STUN servers not replaced: %s", raw)
	}
	modules := fmt.Sprint(tree["app"]["modules"])
	for _, bad := range []string{"homekit", "srtp", "hass", "rtmp", "exec", "ffmpeg", "ngrok", "webtorrent", "onvif", "debug"} {
		if strings.Contains(" "+strings.Trim(modules, "[]")+" ", " "+bad+" ") {
			t.Fatalf("module %s enabled: %s", bad, modules)
		}
	}
	if tree["log"]["output"] != "stdout" {
		t.Fatalf("log: %s", raw)
	}
}

// TestTwoViewersShareOneStream: the second viewer of a camera reuses the
// stream (one plugin request, one registration in go2rtc).
func TestTwoViewersShareOneStream(t *testing.T) {
	src := &fakeSource{answers: []plugins.StreamSource{mjpegSource()}}
	m, d, _ := newTestManager(t, src)
	ctx := context.Background()
	a, err := m.Open(ctx, "cam1", "anna")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := m.Open(ctx, "cam1", "bob")
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if puts, _, _ := d.Counts(); puts != 1 || src.count() != 1 {
		t.Fatalf("puts %d, plugin requests %d", puts, src.count())
	}
	if a.s != b.s {
		t.Fatal("not the same stream")
	}
	streams := d.Streams()
	if len(streams) != 1 || streams[a.s.name] != "http://127.0.0.1:9/camera.mjpeg" {
		t.Fatalf("streams %v", streams)
	}
}

// TestStreamRemovedAfterLastViewer: the stream is deleted in go2rtc 30 s
// after the last viewer left, not earlier; a viewer coming back in time
// reuses it.
func TestStreamRemovedAfterLastViewer(t *testing.T) {
	src := &fakeSource{answers: []plugins.StreamSource{mjpegSource()}}
	m, d, clock := newTestManager(t, src)
	ctx := context.Background()
	a, _ := m.Open(ctx, "cam1", "anna")
	b, _ := m.Open(ctx, "cam1", "bob")
	a.Close()
	a.Close() // idempotent
	if clock.pending() != 0 {
		t.Fatal("removal scheduled while a viewer remains")
	}
	b.Close()
	clock.Advance(RemoveDelay - time.Second)
	if _, deletes, _ := d.Counts(); deletes != 0 || len(d.Streams()) != 1 {
		t.Fatal("removed before 30 s")
	}
	// Back in time: reused, the removal is cancelled.
	c, err := m.Open(ctx, "cam1", "anna")
	if err != nil {
		t.Fatal(err)
	}
	clock.Advance(time.Hour)
	if puts, deletes, _ := d.Counts(); puts != 1 || deletes != 0 || src.count() != 1 {
		t.Fatalf("reuse: puts %d deletes %d plugin %d", puts, deletes, src.count())
	}
	c.Close()
	clock.Advance(RemoveDelay)
	waitFor(t, "delete", func() bool { _, deletes, _ := d.Counts(); return deletes == 1 })
	if len(d.Streams()) != 0 {
		t.Fatalf("still registered: %v", d.Streams())
	}
	// A new viewer gets a new stream.
	e, err := m.Open(ctx, "cam1", "anna")
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if puts, _, _ := d.Counts(); puts != 2 || src.count() != 2 {
		t.Fatalf("after removal: puts %d plugin %d", puts, src.count())
	}
}

// TestExpiredSourceAskedOnce: a source that is already expired is asked
// for once more; expired again, it is refused. A stream whose source
// expired is not reused.
func TestExpiredSourceAskedOnce(t *testing.T) {
	clockNow := newClock().Now()
	expired := plugins.StreamSource{URL: "http://cam/x.m3u8", Kind: plugins.StreamHLS, ExpiresAt: clockNow.Add(-time.Second)}
	fresh := plugins.StreamSource{URL: "http://cam/y.m3u8", Kind: plugins.StreamHLS, ExpiresAt: clockNow.Add(time.Minute)}

	src := &fakeSource{answers: []plugins.StreamSource{expired, fresh}}
	m, d, clock := newTestManager(t, src)
	s, err := m.Open(context.Background(), "cam1", "anna")
	if err != nil {
		t.Fatal(err)
	}
	if src.count() != 2 || d.Streams()[s.s.name] != "http://cam/y.m3u8" {
		t.Fatalf("plugin %d, streams %v", src.count(), d.Streams())
	}
	s.Close()
	clock.Advance(2 * time.Minute) // source expired, removal due as well
	if _, err := m.Open(context.Background(), "cam1", "anna"); !errors.Is(err, ErrInvalidSource) {
		// fresh is now expired too: asked twice more, refused.
		t.Fatalf("expired again: %v", err)
	}
	if src.count() != 4 {
		t.Fatalf("plugin requests %d", src.count())
	}

	src2 := &fakeSource{answers: []plugins.StreamSource{expired}}
	m2, d2, _ := newTestManager(t, src2)
	if _, err := m2.Open(context.Background(), "cam1", "anna"); !errors.Is(err, ErrInvalidSource) {
		t.Fatalf("always expired: %v", err)
	}
	if puts, _, _ := d2.Counts(); src2.count() != 2 || puts != 0 {
		t.Fatalf("plugin %d puts %d", src2.count(), puts)
	}
}

func TestSourceURLTooLongAndPluginErrors(t *testing.T) {
	long := plugins.StreamSource{URL: "http://cam/" + strings.Repeat("a", MaxSourceURL), Kind: plugins.StreamMJPEG}
	m, d, _ := newTestManager(t, &fakeSource{answers: []plugins.StreamSource{long}})
	if _, err := m.Open(context.Background(), "cam1", "anna"); !errors.Is(err, ErrInvalidSource) {
		t.Fatalf("long URL: %v", err)
	}
	pe := &plugins.PluginError{PluginID: "sim", Code: "unsupported"}
	m2, d2, _ := newTestManager(t, &fakeSource{err: pe})
	if _, err := m2.Open(context.Background(), "cam1", "anna"); !errors.As(err, &pe) {
		t.Fatalf("plugin error: %v", err)
	}
	for _, dd := range []*go2rtctest.Double{d, d2} {
		if puts, _, _ := dd.Counts(); puts != 0 {
			t.Fatal("registered anyway")
		}
	}
	// A failed open leaves nothing behind: the next one asks again.
	if _, err := m2.Open(context.Background(), "cam1", "anna"); !errors.As(err, &pe) {
		t.Fatalf("again: %v", err)
	}
}

func TestSourceStringForGo2RTC(t *testing.T) {
	hk := "homekit://192.168.1.5:55443?client_id=C&client_private=ab&device_id=AA%3ABB"
	cases := map[plugins.StreamSource]string{
		{URL: hk, Kind: plugins.StreamHomeKit}:                                 hk,
		{URL: "rtsp://u:p@cam/s#backchannel=1", Kind: plugins.StreamRTSP}:      "rtsp://u:p@cam/s",
		{URL: "https://cam/whep", Kind: plugins.StreamWebRTCWHEP}:              "webrtc:https://cam/whep",
		{URL: "http://cam/x.m3u8?token=t", Kind: plugins.StreamHLS}:            "http://cam/x.m3u8?token=t",
		{URL: "http://cam/x.mjpeg#header=X-Evil:1", Kind: plugins.StreamMJPEG}: "http://cam/x.mjpeg",
	}
	for in, want := range cases {
		if got := go2rtcSource(in); got != want {
			t.Errorf("%v: %q, want %q", in, got, want)
		}
	}
}

// TestMissingBinaryUnavailable: without go2rtc, Open fails with
// ErrUnavailable and the plugin is not asked.
func TestMissingBinaryUnavailable(t *testing.T) {
	src := &fakeSource{answers: []plugins.StreamSource{mjpegSource()}}
	m := New(Config{Sources: src, Binary: filepath.Join(t.TempDir(), "go2rtc")})
	defer m.Close()
	if _, err := m.Open(context.Background(), "cam1", "anna"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("got %v", err)
	}
	if src.count() != 0 {
		t.Fatal("plugin asked")
	}
	if p := m.Problems(context.Background()); len(p) != 0 {
		t.Fatalf("missing binary is no crash loop: %v", p)
	}
}

func TestBinaryFromEnvironment(t *testing.T) {
	t.Setenv(EnvBinary, "/opt/x/go2rtc")
	if m := New(Config{}); m.binary != "/opt/x/go2rtc" {
		t.Fatalf("binary %q", m.binary)
	}
	t.Setenv(EnvBinary, "")
	if m := New(Config{}); m.binary != DefaultBinary {
		t.Fatalf("binary %q", m.binary)
	}
}

// script writes an executable shell script.
func script(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "go2rtc")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// TestStartsGo2RTCProcess: go2rtc is started on the first Open with the
// generated configuration (the test binary plays go2rtc), streams are
// registered with it, and Close stops it.
func TestStartsGo2RTCProcess(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := script(t, envFake+`=1 exec "`+exe+`" "$@"`)
	src := &fakeSource{answers: []plugins.StreamSource{mjpegSource()}}
	m := New(Config{Sources: src, Binary: bin})
	s, err := m.Open(context.Background(), "cam1", "anna")
	if err != nil {
		m.Close()
		t.Fatal(err)
	}
	m.mu.Lock()
	p := m.proc
	m.mu.Unlock()
	if p == nil || !strings.HasPrefix(p.ep.BaseURL, "http://127.0.0.1:") || p.ep.Password == "" {
		t.Fatalf("process %+v", p)
	}
	fi, err := os.Stat(p.dir)
	if err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("config dir: %v %v", fi, err)
	}
	if fi, err := os.Stat(filepath.Join(p.dir, "go2rtc.yaml")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("config file: %v %v", fi, err)
	}
	// The API refuses requests without the password.
	resp, err := http.Get(p.ep.BaseURL + "/api/streams")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("without password: %d", resp.StatusCode)
	}
	// A second camera uses the same process.
	s2, err := m.Open(context.Background(), "cam2", "anna")
	if err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	same := m.proc == p
	m.mu.Unlock()
	if !same {
		t.Fatal("second process started")
	}
	s.Close()
	s2.Close()
	m.Close()
	select {
	case <-p.done:
	case <-time.After(5 * time.Second):
		t.Fatal("go2rtc not stopped")
	}
	if _, err := os.Stat(p.dir); !os.IsNotExist(err) {
		t.Fatalf("config dir left behind: %v", err)
	}
	if p := m.Problems(context.Background()); len(p) != 0 {
		t.Fatalf("stop counted as crash: %v", p)
	}
	if _, err := m.Open(context.Background(), "cam1", "anna"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("after Close: %v", err)
	}
}

// TestCrashLoopIsHealthProblem: a go2rtc that keeps exiting is restarted
// only after a growing backoff and reported as a health problem.
func TestCrashLoopIsHealthProblem(t *testing.T) {
	clock := newClock()
	src := &fakeSource{answers: []plugins.StreamSource{mjpegSource()}}
	m := New(Config{Sources: src, Binary: script(t, "exit 1"), Now: clock.Now, AfterFunc: clock.AfterFunc})
	defer m.Close()
	ctx := context.Background()
	for i := range crashLimit {
		if _, err := m.Open(ctx, "cam1", "anna"); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("attempt %d: %v", i, err)
		}
		// Within the backoff: not even tried.
		if _, err := m.Open(ctx, "cam1", "anna"); !errors.Is(err, ErrUnavailable) || !strings.Contains(err.Error(), "restarts in") {
			t.Fatalf("attempt %d during backoff: %v", i, err)
		}
		if i < crashLimit-1 && len(m.Problems(ctx)) != 0 {
			t.Fatalf("problem after %d exits", i+1)
		}
		clock.Advance(maxBackoff)
	}
	ps := m.Problems(ctx)
	if len(ps) != 1 || ps[0].Kind != health.KindStreamProxyCrashing || ps[0].Detail["exits"] != crashLimit {
		t.Fatalf("problems %+v", ps)
	}
	if src.count() != 0 {
		t.Fatal("plugin asked without go2rtc")
	}
	// Out of the window: resolved.
	clock.Advance(crashWindow)
	if ps := m.Problems(ctx); len(ps) != 0 {
		t.Fatalf("not resolved: %+v", ps)
	}
}

// TestBackoffGrows: consecutive failures double the wait, up to the cap.
func TestBackoffGrows(t *testing.T) {
	clock := newClock()
	m := New(Config{Sources: &fakeSource{}, Now: clock.Now})
	var waits []time.Duration
	for range 9 {
		m.recordExitLocked("x")
		waits = append(waits, m.notBefore.Sub(clock.Now()))
	}
	want := []time.Duration{1, 2, 4, 8, 16, 32, 60, 60, 60}
	for i, w := range want {
		if waits[i] != w*time.Second {
			t.Fatalf("waits %v", waits)
		}
	}
}

func TestLogMasksSecrets(t *testing.T) {
	var buf strings.Builder
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&lockedWriter{w: &buf}, nil)))
	defer slog.SetDefault(old)
	forwardLog(strings.NewReader("[streams] error url=rtsp://admin:hunter2@cam/live?token=abc123 x\n\n"))
	out := buf.String()
	if strings.Contains(out, "hunter2") || strings.Contains(out, "abc123") || !strings.Contains(out, "rtsp://***@cam/live?***") {
		t.Fatalf("log: %s", out)
	}
}

type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// TestLogForwardingSurvivesLongLines: a line longer than any buffer is
// truncated (secrets cut inside it stay masked), the next lines are still
// forwarded, and go2rtc's writes never block.
func TestLogForwardingSurvivesLongLines(t *testing.T) {
	var buf strings.Builder
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&lockedWriter{w: &buf}, nil)))
	defer slog.SetDefault(old)
	r, w := io.Pipe()
	done := make(chan struct{})
	go func() { forwardLog(r); close(done) }()
	long := strings.Repeat("x", maxLogLine-10) + " rtsp://admin:hunter2secretsecret@cam/" + strings.Repeat("y", 70<<10)
	writes := make(chan error, 1)
	go func() {
		_, err := io.WriteString(w, long+"\nafter the long line\n"+strings.Repeat("z", 100<<10)+"\n")
		_ = w.Close()
		writes <- err
	}()
	select {
	case err := <-writes:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("writer blocked")
	}
	<-done
	out := buf.String()
	if !strings.Contains(out, "after the long line") || strings.Contains(out, "hunter2") || strings.Contains(out, strings.Repeat("y", maxLogLine)) {
		t.Fatalf("log (%d bytes) wrong: %.300s", len(out), out)
	}
}

// TestRegistrationErrorHidesSource: a failing registration does not carry
// the source URL (credentials, tokens) in its error.
func TestRegistrationErrorHidesSource(t *testing.T) {
	d := go2rtctest.New()
	srv := d.Start()
	srv.Close() // go2rtc unreachable
	src := &fakeSource{answers: []plugins.StreamSource{{URL: "rtsp://admin:hunter2@cam/live?token=abc123", Kind: plugins.StreamRTSP}}}
	m := New(Config{Sources: src, Endpoint: &Endpoint{BaseURL: srv.URL, Username: "u", Password: "p"}})
	defer m.Close()
	_, err := m.Open(context.Background(), "cam1", "anna")
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("got %v", err)
	}
	for _, bad := range []string{"hunter2", "abc123", "admin", "cam/live", "src="} {
		if strings.Contains(err.Error(), bad) {
			t.Fatalf("error leaks %q: %v", bad, err)
		}
	}
	if maskSecrets("x rtsp://a:b@h/p?t=1") != "x rtsp://***@h/p?***" {
		t.Fatal(maskSecrets("x rtsp://a:b@h/p?t=1"))
	}
}

// TestStartRaceDeadProcessNotKept: go2rtc dying between the readiness
// check and its registration is a failed start, not a stored dead process.
func TestStartRaceDeadProcessNotKept(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := script(t, envFake+`=1 exec "`+exe+`" "$@"`)
	src := &fakeSource{answers: []plugins.StreamSource{mjpegSource()}}
	m := New(Config{Sources: src, Binary: bin})
	defer m.Close()
	m.afterReady = func(p *process) {
		_ = p.cmd.Process.Kill()
		<-p.done
	}
	if _, err := m.Open(context.Background(), "cam1", "anna"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("got %v", err)
	}
	m.mu.Lock()
	proc, exits := m.proc, len(m.exits)
	m.mu.Unlock()
	if proc != nil || exits != 1 {
		t.Fatalf("proc %v, exits %d", proc, exits)
	}
	if src.count() != 0 {
		t.Fatal("plugin asked")
	}
}

// TestStartSurvivesViewerLeaving: a viewer whose request ends while go2rtc
// is starting neither aborts the start nor counts as a crash.
func TestStartSurvivesViewerLeaving(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := script(t, `sleep 0.5; `+envFake+`=1 exec "`+exe+`" "$@"`)
	src := &fakeSource{answers: []plugins.StreamSource{mjpegSource()}}
	m := New(Config{Sources: src, Binary: bin})
	defer m.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, _ = m.Open(ctx, "cam1", "anna") // the viewer left: any outcome
	m.mu.Lock()
	proc, exits := m.proc, len(m.exits)
	m.mu.Unlock()
	if exits != 0 || proc == nil {
		t.Fatalf("proc %v, exits %d", proc, exits)
	}
	if ps := m.Problems(context.Background()); len(ps) != 0 {
		t.Fatalf("problems %+v", ps)
	}
	// The next viewer uses the running go2rtc.
	s, err := m.Open(context.Background(), "cam1", "bob")
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
}

// TestExpiredSourceKeepsCurrentViewers: a new viewer after the source
// expired gets a fresh stream; the old one stays registered for its
// viewers and is deleted when the last of them leaves.
func TestExpiredSourceKeepsCurrentViewers(t *testing.T) {
	now := newClock().Now()
	first := plugins.StreamSource{URL: "http://cam/a.m3u8", Kind: plugins.StreamHLS, ExpiresAt: now.Add(time.Minute)}
	second := plugins.StreamSource{URL: "http://cam/b.m3u8", Kind: plugins.StreamHLS, ExpiresAt: now.Add(time.Hour)}
	src := &fakeSource{answers: []plugins.StreamSource{first, second}}
	m, d, clock := newTestManager(t, src)
	ctx := context.Background()
	a, err := m.Open(ctx, "cam1", "anna")
	if err != nil {
		t.Fatal(err)
	}
	b, err := m.Open(ctx, "cam1", "bob")
	if err != nil {
		t.Fatal(err)
	}
	clock.Advance(2 * time.Minute) // first source expired
	c, err := m.Open(ctx, "cam1", "carl")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if c.s == a.s {
		t.Fatal("expired stream reused")
	}
	old := a.s.name
	time.Sleep(50 * time.Millisecond) // a wrong background delete would have run
	if puts, deletes, _ := d.Counts(); puts != 2 || deletes != 0 {
		t.Fatalf("puts %d deletes %d", puts, deletes)
	}
	if _, ok := d.Streams()[old]; !ok {
		t.Fatal("old stream removed while watched")
	}
	a.Close()
	time.Sleep(50 * time.Millisecond)
	if _, deletes, _ := d.Counts(); deletes != 0 {
		t.Fatal("removed while bob still watches")
	}
	b.Close()
	waitFor(t, "delete of the old stream", func() bool { _, deletes, _ := d.Counts(); return deletes == 1 })
	streams := d.Streams()
	if _, ok := streams[old]; ok || streams[c.s.name] != "http://cam/b.m3u8" {
		t.Fatalf("streams %v", streams)
	}
}

// TestHomeKitSourceMaskedInLog: go2rtc's log lines naming a homekit source
// do not carry its key material.
func TestHomeKitSourceMaskedInLog(t *testing.T) {
	line := "streams: dial homekit://192.168.1.5:55443?client_id=C&client_private=deadbeef&device_id=AA%3ABB failed"
	if got := maskSecrets(line); strings.Contains(got, "deadbeef") || strings.Contains(got, "client_private") {
		t.Fatal(got)
	}
}

// TestHomeKitConfigBindsOneLocalAddress: with a HomeKit camera the SRTP
// receiver is configured on exactly one local address, never on all
// interfaces; every other listener stays on loopback; without a HomeKit
// camera neither module runs.
func TestHomeKitConfigBindsOneLocalAddress(t *testing.T) {
	raw, err := buildConfig(41001, 41002, "user", "secret", &homeKitConfig{addr: "192.168.1.2:41003"})
	if err != nil {
		t.Fatal(err)
	}
	var tree map[string]map[string]any
	if err := yaml.Unmarshal(raw, &tree); err != nil {
		t.Fatal(err)
	}
	for section, m := range tree {
		for k, v := range m {
			s, _ := v.(string)
			if s == "" || (k != "listen" && !strings.HasSuffix(k, "_listen")) {
				continue
			}
			host, _, err := net.SplitHostPort(s)
			if err != nil {
				t.Fatalf("%s.%s = %q", section, k, s)
			}
			if section == "srtp" {
				if host != "192.168.1.2" {
					t.Fatalf("srtp.listen = %q", s)
				}
				continue
			}
			if host != "127.0.0.1" {
				t.Fatalf("%s.%s = %q: not loopback", section, k, s)
			}
		}
	}
	if tree["srtp"]["listen"] != "192.168.1.2:41003" {
		t.Fatalf("srtp: %s", raw)
	}
	mods := fmt.Sprint(tree["app"]["modules"])
	if !strings.Contains(mods, "homekit") || !strings.Contains(mods, "srtp") {
		t.Fatalf("modules %s", mods)
	}
	plain, _ := buildConfig(41001, 41002, "user", "secret", nil)
	if strings.Contains(string(plain), "srtp") || strings.Contains(string(plain), "homekit") {
		t.Fatalf("HomeKit configured without a camera:\n%s", plain)
	}
	for _, bad := range []string{":41003", "0.0.0.0:41003", "[::]:41003", "0.0.0.0:0", "192.168.1.2:0", "", "x"} {
		if _, err := buildConfig(1, 2, "u", "p", &homeKitConfig{addr: bad}); err == nil {
			t.Errorf("srtp address %q accepted", bad)
		}
	}
}

// hkTestManager is a Manager on fake go2rtc processes (the test binary) with
// a fake clock; routes maps camera addresses to the local address "routing"
// to them.
func hkTestManager(t *testing.T, src *fakeSource, routes map[string]string) (*Manager, *fakeClock) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := script(t, envFake+`=1 exec "`+exe+`" "$@"`)
	old := routeLocalAddr
	routeLocalAddr = func(dst netip.Addr) (netip.Addr, error) {
		r, ok := routes[dst.String()]
		if !ok {
			t.Errorf("unexpected route to %v", dst)
		}
		return netip.MustParseAddr(r), nil
	}
	t.Cleanup(func() { routeLocalAddr = old })
	clock := newClock()
	m := New(Config{Sources: src, Binary: bin, Now: clock.Now, AfterFunc: clock.AfterFunc})
	t.Cleanup(m.Close)
	return m, clock
}

func hkSource(host string) plugins.StreamSource {
	return plugins.StreamSource{Kind: plugins.StreamHomeKit,
		URL: "homekit://" + host + ":55443?client_id=C&client_private=ab&device_id=D"}
}

// byCap answers per capability.
type byCap map[string]plugins.StreamSource

func (b byCap) StreamSource(_ context.Context, id string) (plugins.StreamSource, error) {
	return b[id], nil
}

// TestHomeKitUsesItsOwnGo2RTC: a HomeKit camera gets a go2rtc of its own on
// the address routing to it; the plain one (and its streams) is not touched
// and has no HomeKit; a second camera over the same address shares the
// HomeKit one.
func TestHomeKitUsesItsOwnGo2RTC(t *testing.T) {
	src := byCap{"plain": mjpegSource(), "hk1": hkSource("192.168.7.7"), "hk2": hkSource("192.168.7.8")}
	m, _ := hkTestManager(t, &fakeSource{}, map[string]string{"192.168.7.7": "127.0.0.1", "192.168.7.8": "127.0.0.1"})
	m.cfg.Sources = src
	plain, err := m.Open(context.Background(), "plain", "anna")
	if err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	first := m.proc
	m.mu.Unlock()
	raw, _ := os.ReadFile(filepath.Join(first.dir, "go2rtc.yaml"))
	if first.srtpIP.IsValid() || strings.Contains(string(raw), "srtp") || strings.Contains(string(raw), "homekit") {
		t.Fatalf("plain go2rtc has HomeKit:\n%s", raw)
	}
	h1, err := m.Open(context.Background(), "hk1", "anna")
	if err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	hk := m.hk[netip.MustParseAddr("127.0.0.1")]
	same := m.proc == first
	plainGone := plain.s.gone
	m.mu.Unlock()
	if hk == nil || hk == first || !same || plainGone || hk.users != 1 {
		t.Fatalf("hk %+v same %v plainGone %v", hk, same, plainGone)
	}
	raw, _ = os.ReadFile(filepath.Join(hk.dir, "go2rtc.yaml"))
	var c go2rtcConfig
	if err := yaml.Unmarshal(raw, &c); err != nil || c.SRTP == nil {
		t.Fatalf("config: %v\n%s", err, raw)
	}
	host, port, err := net.SplitHostPort(c.SRTP.Listen)
	if err != nil || host != "127.0.0.1" || port == "0" {
		t.Fatalf("srtp.listen = %q", c.SRTP.Listen)
	}
	if err := checkSRTPOwner(hk.cmd.Process.Pid, c.SRTP.Listen, "/proc"); err != nil {
		t.Fatalf("owner: %v", err)
	}
	h2, err := m.Open(context.Background(), "hk2", "anna")
	if err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	n, users := len(m.hk), hk.users
	m.mu.Unlock()
	if n != 1 || users != 2 {
		t.Fatalf("processes %d users %d", n, users)
	}
	h1.Close()
	h2.Close()
	plain.Close()
}

// TestHomeKitReceiverEndsWithItsLastStream: after the last HomeKit stream is
// gone (RemoveDelay) and HomeKitGrace, the HomeKit go2rtc and its SRTP
// receiver end; the plain go2rtc stays. A viewer coming back in time keeps
// it.
func TestHomeKitReceiverEndsWithItsLastStream(t *testing.T) {
	src := byCap{"plain": mjpegSource(), "hk": hkSource("192.168.7.7")}
	m, clock := hkTestManager(t, &fakeSource{}, map[string]string{"192.168.7.7": "127.0.0.1"})
	m.cfg.Sources = src
	plain, err := m.Open(context.Background(), "plain", "anna")
	if err != nil {
		t.Fatal(err)
	}
	defer plain.Close()
	ip := netip.MustParseAddr("127.0.0.1")
	h, err := m.Open(context.Background(), "hk", "anna")
	if err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	hk := m.hk[ip]
	m.mu.Unlock()
	h.Close()
	clock.Advance(RemoveDelay) // the stream is removed
	// A viewer comes back within the grace period: the receiver stays.
	clock.Advance(HomeKitGrace - time.Second)
	h, err = m.Open(context.Background(), "hk", "anna")
	if err != nil {
		t.Fatal(err)
	}
	clock.Advance(2 * time.Second)
	m.mu.Lock()
	still := m.hk[ip] == hk && !hk.stopping
	m.mu.Unlock()
	if !still {
		t.Fatal("receiver stopped while a stream uses it")
	}
	h.Close()
	clock.Advance(RemoveDelay)
	clock.Advance(HomeKitGrace)
	select {
	case <-hk.done:
	case <-time.After(5 * time.Second):
		t.Fatal("HomeKit go2rtc still running")
	}
	m.mu.Lock()
	left, plainStill := len(m.hk), m.proc != nil && !m.proc.stopping
	m.mu.Unlock()
	if left != 0 || !plainStill {
		t.Fatalf("hk %d plain %v", left, plainStill)
	}
}

// TestHomeKitDifferentAddressesSeparate: cameras reached over different local
// addresses get a receiver each, bound to its own address.
func TestHomeKitDifferentAddressesSeparate(t *testing.T) {
	if l, err := net.ListenPacket("udp", "127.0.0.2:0"); err != nil {
		t.Skip("127.0.0.2 is not available here")
	} else {
		l.Close()
	}
	src := byCap{"a": hkSource("192.168.7.7"), "b": hkSource("10.9.9.9")}
	m, _ := hkTestManager(t, &fakeSource{}, map[string]string{"192.168.7.7": "127.0.0.1", "10.9.9.9": "127.0.0.2"})
	m.cfg.Sources = src
	for _, id := range []string{"a", "b"} {
		if _, err := m.Open(context.Background(), id, "anna"); err != nil {
			t.Fatal(err)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.hk) != 2 || m.hk[netip.MustParseAddr("127.0.0.1")] == nil || m.hk[netip.MustParseAddr("127.0.0.2")] == nil {
		t.Fatalf("processes: %v", m.hk)
	}
}

// TestHomeKitRestartsAreThrottled: a HomeKit go2rtc that died is not started
// again within HomeKitMinInterval; other streams are unaffected.
func TestHomeKitRestartsAreThrottled(t *testing.T) {
	src := byCap{"plain": mjpegSource(), "hk": hkSource("192.168.7.7")}
	m, clock := hkTestManager(t, &fakeSource{}, map[string]string{"192.168.7.7": "127.0.0.1"})
	m.cfg.Sources = src
	plain, err := m.Open(context.Background(), "plain", "anna")
	if err != nil {
		t.Fatal(err)
	}
	defer plain.Close()
	if _, err := m.Open(context.Background(), "hk", "anna"); err != nil {
		t.Fatal(err)
	}
	ip := netip.MustParseAddr("127.0.0.1")
	m.mu.Lock()
	hk := m.hk[ip]
	m.mu.Unlock()
	_ = hk.cmd.Process.Kill()
	waitFor(t, "hk process gone", func() bool { m.mu.Lock(); defer m.mu.Unlock(); return m.hk[ip] == nil })
	if _, err := m.Open(context.Background(), "hk", "anna"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("immediate restart: %v", err)
	}
	m.mu.Lock()
	plainOK := !plain.s.gone && m.proc != nil
	m.mu.Unlock()
	if !plainOK {
		t.Fatal("plain stream was dropped")
	}
	clock.Advance(HomeKitMinInterval + time.Second)
	if _, err := m.Open(context.Background(), "hk", "anna"); err != nil {
		t.Fatalf("after the interval: %v", err)
	}
}

// TestSRTPOwnerCheck: a port nobody holds is not ready yet, a port held by
// the process is accepted, a port held by someone else is refused (the
// race for the freed port is lost).
func TestSRTPOwnerCheck(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	addr := pc.LocalAddr().String()
	port := pc.LocalAddr().(*net.UDPAddr).Port
	free, _ := net.ListenPacket("udp", "127.0.0.1:0")
	freeAddr := free.LocalAddr().String()
	free.Close()
	if err := checkSRTPOwner(1, freeAddr, t.TempDir()); !errors.Is(err, errSRTPNotBound) {
		t.Fatalf("free port: %v", err)
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "42", "fd"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "net"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("socket:[777]", filepath.Join(root, "42", "fd", "5")); err != nil {
		t.Fatal(err)
	}
	table := func(inode string) {
		line := fmt.Sprintf("header\n  1: 0100007F:%04X 00000000:0000 07 00000000:00000000 00:00000000 00000000  1000        0 %s 2 0000000000000000 0\n", port, inode)
		if err := os.WriteFile(filepath.Join(root, "net", "udp"), []byte(line), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	table("777")
	if err := checkSRTPOwner(42, addr, root); err != nil {
		t.Fatalf("own socket: %v", err)
	}
	table("999") // somebody else's socket
	if err := checkSRTPOwner(42, addr, root); !errors.Is(err, errSRTPForeign) {
		t.Fatalf("foreign socket: %v", err)
	}
	if err := awaitSRTPOwner(context.Background(), 42, addr, root); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("await: %v", err)
	}
	// Linux: an owner that cannot be proven is a failure (fail closed), also
	// when /proc is missing or does not list the port.
	oldOS := hostOS
	defer func() { hostOS = oldOS }()
	hostOS = "linux"
	if err := checkSRTPOwner(42, addr, t.TempDir()); !errors.Is(err, errSRTPUnverifiable) {
		t.Fatalf("no /proc on linux: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "net", "udp"), []byte("header\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkSRTPOwner(42, addr, root); !errors.Is(err, errSRTPUnverifiable) {
		t.Fatalf("port not listed on linux: %v", err)
	}
	if err := awaitSRTPOwner(context.Background(), 42, addr, t.TempDir()); !errors.Is(err, ErrUnavailable) || !strings.Contains(err.Error(), "cannot verify") {
		t.Fatalf("await: %v", err)
	}
	// Other (development) systems: only the binding is checked.
	hostOS = "darwin"
	if err := checkSRTPOwner(42, addr, t.TempDir()); err != nil {
		t.Fatalf("no /proc elsewhere: %v", err)
	}
}

func TestHomeKitCameraAddress(t *testing.T) {
	if a, err := homeKitCamera("homekit://192.168.1.5:1?client_private=secret"); err != nil || a != netip.MustParseAddr("192.168.1.5") {
		t.Fatalf("%v %v", a, err)
	}
	for _, u := range []string{"homekit://cam.local:1?client_private=secret", "homekit://[fe80::1%25en0]:1?client_private=secret", "::bad"} {
		_, err := homeKitCamera(u)
		if !errors.Is(err, ErrInvalidSource) || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: %v", u, err)
		}
	}
}
