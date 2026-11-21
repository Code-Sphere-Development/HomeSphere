package api

import (
	"context"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"smarthome/internal/audit"
	"smarthome/internal/devices"
	"smarthome/internal/plugins"
	"smarthome/internal/policy"
	"smarthome/internal/stream"
	"smarthome/internal/stream/go2rtctest"
)

// countingSource is the plugin side of camera streams: it counts the
// stream requests that reach it.
type countingSource struct {
	mu    sync.Mutex
	calls int
}

func (c *countingSource) StreamSource(context.Context, string) (plugins.StreamSource, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	return plugins.StreamSource{URL: "http://127.0.0.1:9/camera.mjpeg", Kind: plugins.StreamMJPEG}, nil
}

func (c *countingSource) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

// streamEnv is an API server whose camera streams go to a go2rtc test
// double.
type streamEnv struct {
	*env
	src    *countingSource
	go2rtc *go2rtctest.Double
}

func newStreamEnv(t *testing.T) *streamEnv {
	t.Helper()
	d := go2rtctest.New()
	up := d.Start()
	t.Cleanup(up.Close)
	src := &countingSource{}
	m := stream.New(stream.Config{Sources: src, Endpoint: &stream.Endpoint{BaseURL: up.URL, Username: d.Username, Password: d.Password}})
	t.Cleanup(m.Close)
	e := newEnv(t, func(d *Deps) { d.Streams = m })
	e.handler.s.streamRecheck = 50 * time.Millisecond
	return &streamEnv{env: e, src: src, go2rtc: d}
}

func (e *env) streamURL(capID string) string {
	return "ws" + strings.TrimPrefix(e.srv.URL, "http") + "/api/v1/capabilities/" + capID + "/stream"
}

// dialStream opens the camera stream as b (cookie, own Origin) plus hdr;
// it returns the connection or the HTTP status of the refusal.
func (b *browser) dialStream(capID string, hdr ...string) (*websocket.Conn, int) {
	b.e.t.Helper()
	h := http.Header{}
	if b.origin != "" {
		h.Set("Origin", b.origin)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		h.Set(hdr[i], hdr[i+1])
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, resp, err := websocket.Dial(ctx, b.e.streamURL(capID), &websocket.DialOptions{HTTPClient: b.client, HTTPHeader: h})
	if err != nil {
		if resp == nil {
			b.e.t.Fatalf("dial: %v", err)
		}
		return nil, resp.StatusCode
	}
	c.SetReadLimit(1 << 20)
	b.e.t.Cleanup(func() { c.CloseNow() })
	return c, http.StatusSwitchingProtocols
}

func streamRead(t *testing.T, c *websocket.Conn) (websocket.MessageType, string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	typ, b, err := c.Read(ctx)
	return typ, string(b), err
}

// TestCameraStreamRequiresView: without View on the camera the stream is
// refused like the snapshot (404), and the plugin is never asked for a
// source; anonymous callers, foreign origins and non-cameras are refused.
func TestCameraStreamRequiresView(t *testing.T) {
	e := newStreamEnv(t)
	anna, uid := e.signedIn("anna", false)
	bob, _ := e.signedIn("bob", false)
	camDev, caps := e.simDevice("cam", capOf("cam.c", "camera", devices.CapCamera))
	lampDev, lamps := e.simDevice("lamp", capOf("lamp.l", "light", devices.CapLight))
	cam := caps["cam.c"]
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetDevice, TargetID: camDev, Level: policy.LevelView})
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetDevice, TargetID: lampDev, Level: policy.LevelView})

	if _, status := bob.dialStream(cam); status != http.StatusNotFound {
		t.Fatalf("without grant: %d", status)
	}
	if _, status := bob.dialStream("does-not-exist"); status != http.StatusNotFound {
		t.Fatalf("unknown capability: %d", status)
	}
	if _, status := anna.dialStream(lamps["lamp.l"]); status != http.StatusBadRequest {
		t.Fatalf("not a camera: %d", status)
	}
	anon := e.browser()
	if _, status := anon.dialStream(cam); status != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", status)
	}
	if _, status := anna.dialStream(cam, "Origin", "https://evil.example"); status != http.StatusForbidden {
		t.Fatalf("foreign origin: %d", status)
	}
	if e.src.count() != 0 {
		t.Fatalf("plugin asked %d times for refused viewers", e.src.count())
	}
	if puts, _, _ := e.go2rtc.Counts(); puts != 0 {
		t.Fatal("stream registered for a refused viewer")
	}
	for _, en := range e.auditEntries() {
		if en.Action == audit.ActionCameraStream {
			t.Fatalf("refused stream audited: %+v", en)
		}
	}
	// A plain GET (no upgrade) by an allowed viewer is no stream either.
	if r := anna.do("GET", "/api/v1/capabilities/"+cam+"/stream", nil); r.status != http.StatusBadRequest || e.src.count() != 0 {
		t.Fatalf("plain GET: %d, plugin %d", r.status, e.src.count())
	}
}

// TestCameraStreamServesAndAudits: an allowed viewer gets go2rtc's frames;
// the start is audited with who and which camera.
func TestCameraStreamServesAndAudits(t *testing.T) {
	e := newStreamEnv(t)
	anna, uid := e.signedIn("anna", false)
	camDev, caps := e.simDevice("cam", capOf("cam.c", "camera", devices.CapCamera))
	cam := caps["cam.c"]
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetDevice, TargetID: camDev, Level: policy.LevelView})

	c, status := anna.dialStream(cam)
	if status != http.StatusSwitchingProtocols {
		t.Fatalf("dial: %d", status)
	}
	if err := c.Write(context.Background(), websocket.MessageText, []byte(`{"type":"mse","value":"avc1.640029"}`)); err != nil {
		t.Fatal(err)
	}
	if typ, msg, err := streamRead(t, c); err != nil || typ != websocket.MessageText || !strings.Contains(msg, `"type":"mse"`) {
		t.Fatalf("mode: %v %q %v", typ, msg, err)
	}
	if typ, msg, err := streamRead(t, c); err != nil || typ != websocket.MessageBinary || msg != "init-segment" {
		t.Fatalf("frame: %v %q %v", typ, msg, err)
	}
	if e.src.count() != 1 {
		t.Fatalf("plugin requests %d", e.src.count())
	}
	var found *audit.Entry
	for _, en := range e.auditEntries() {
		if en.Action == audit.ActionCameraStream {
			found = &en
			break
		}
	}
	if found == nil || found.ActorID != uid || found.ActorKind != "user" || found.TargetKind != "capability" ||
		found.TargetID != cam || found.TargetName != "camera" || found.Result != audit.ResultOK || !found.SecurityRelevant {
		t.Fatalf("audit entry %+v", found)
	}
	_ = c.Close(websocket.StatusNormalClosure, "")
}

// TestCameraStreamEndsWhenAccessRevoked: a viewer who loses View is cut
// off (1008) while watching.
func TestCameraStreamEndsWhenAccessRevoked(t *testing.T) {
	e := newStreamEnv(t)
	anna, uid := e.signedIn("anna", false)
	camDev, caps := e.simDevice("cam", capOf("cam.c", "camera", devices.CapCamera))
	g := e.grant(policy.Grant{UserID: uid, Target: policy.TargetDevice, TargetID: camDev, Level: policy.LevelView})
	c, status := anna.dialStream(caps["cam.c"])
	if status != http.StatusSwitchingProtocols {
		t.Fatalf("dial: %d", status)
	}
	if err := e.grants.Delete(context.Background(), g.ID); err != nil {
		t.Fatal(err)
	}
	for {
		_, _, err := streamRead(t, c)
		if err == nil {
			continue
		}
		if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
			t.Fatalf("close: %v", err)
		}
		break
	}
}

// TestCameraStreamScopedToken: API tokens are checked with their scope: a
// token limited to another device gets nothing (and the plugin is not
// asked), one for the camera's device may watch.
func TestCameraStreamScopedToken(t *testing.T) {
	e := newStreamEnv(t)
	admin, _ := e.adminBrowser("admin")
	anna := e.user("anna", pw, false)
	camDev, caps := e.simDevice("cam", capOf("cam.c", "camera", devices.CapCamera))
	otherDev, _ := e.simDevice("lamp", capOf("lamp.l", "light", devices.CapLight))
	e.grant(policy.Grant{UserID: anna.ID, Target: policy.TargetAll, Level: policy.LevelView})
	token := func(dev string) string {
		r := admin.do("POST", "/api/v1/admin/tokens", map[string]any{"user_id": anna.ID, "name": "t",
			"scope": map[string]any{"targets": []any{map[string]any{"kind": "device", "id": dev}}}})
		if r.status != 201 {
			t.Fatalf("token: %d %s", r.status, r.raw)
		}
		return r.body["token"].(string)
	}
	client := &browser{e: e.env, client: &http.Client{}} // no cookie, no Origin
	if _, status := client.dialStream(caps["cam.c"], "Authorization", "Bearer "+token(otherDev)); status != http.StatusNotFound {
		t.Fatalf("token for another device: %d", status)
	}
	if e.src.count() != 0 {
		t.Fatal("plugin asked for an out-of-scope token")
	}
	c, status := client.dialStream(caps["cam.c"], "Authorization", "Bearer "+token(camDev))
	if status != http.StatusSwitchingProtocols {
		t.Fatalf("token for the camera: %d", status)
	}
	_ = c.Close(websocket.StatusNormalClosure, "")
	var tokenAudited bool
	for _, en := range e.auditEntries() {
		if en.Action == audit.ActionCameraStream && en.ActorKind == "token" && en.ActorID == anna.ID {
			tokenAudited = true
		}
	}
	if !tokenAudited {
		t.Fatal("token stream not audited")
	}
}

// TestCameraStreamUnavailableWithoutGo2RTC: no go2rtc → 503
// stream_unavailable (the widget falls back to snapshots).
func TestCameraStreamUnavailableWithoutGo2RTC(t *testing.T) {
	src := &countingSource{}
	missing := stream.New(stream.Config{Sources: src, Binary: filepath.Join(t.TempDir(), "go2rtc")})
	t.Cleanup(missing.Close)
	for name, opt := range map[string]func(*Deps){
		"binary missing": func(d *Deps) { d.Streams = missing },
		"no service":     func(*Deps) {},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, opt)
			anna, uid := e.signedIn("anna", false)
			camDev, caps := e.simDevice("cam", capOf("cam.c", "camera", devices.CapCamera))
			e.grant(policy.Grant{UserID: uid, Target: policy.TargetDevice, TargetID: camDev, Level: policy.LevelView})
			if _, status := anna.dialStream(caps["cam.c"]); status != http.StatusServiceUnavailable {
				t.Fatalf("status %d", status)
			}
			r := anna.do("GET", "/api/v1/capabilities/"+caps["cam.c"]+"/stream", nil, "Origin", e.srv.URL,
				"Connection", "Upgrade", "Upgrade", "websocket", "Sec-WebSocket-Version", "13", "Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
			if r.status != http.StatusServiceUnavailable || r.errCode() != CodeStreamUnavailable {
				t.Fatalf("%d %s", r.status, r.raw)
			}
		})
	}
	if src.count() != 0 {
		t.Fatal("plugin asked without go2rtc")
	}
}

// TestCameraStreamClosedOnShutdown: CloseWebSockets also ends camera
// streams (1001).
func TestCameraStreamClosedOnShutdown(t *testing.T) {
	e := newStreamEnv(t)
	anna, uid := e.signedIn("anna", false)
	camDev, caps := e.simDevice("cam", capOf("cam.c", "camera", devices.CapCamera))
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetDevice, TargetID: camDev, Level: policy.LevelView})
	c, _ := anna.dialStream(caps["cam.c"])
	if err := c.Write(context.Background(), websocket.MessageText, []byte(`{"type":"mjpeg"}`)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := streamRead(t, c); err != nil {
		t.Fatal(err)
	}
	go e.handler.CloseWebSockets()
	for {
		_, _, err := streamRead(t, c)
		if err == nil {
			continue
		}
		if websocket.CloseStatus(err) != websocket.StatusGoingAway {
			t.Fatalf("close: %v", err)
		}
		break
	}
}

type secretSource struct{ src plugins.StreamSource }

func (s secretSource) StreamSource(context.Context, string) (plugins.StreamSource, error) {
	return s.src, nil
}

type syncBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

// TestCameraStreamFailuresLogNoSource: refused streams are logged with the
// capability and a reason, never with the source URL.
func TestCameraStreamFailuresLogNoSource(t *testing.T) {
	var buf syncBuf
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(old)
	secret := "rtsp://admin:hunter2@cam/live?token=abc123"
	gone := go2rtctest.New().Start()
	gone.Close()
	for name, tc := range map[string]struct {
		src  plugins.StreamSource
		want int
	}{
		"go2rtc unreachable": {plugins.StreamSource{URL: secret, Kind: plugins.StreamRTSP}, http.StatusServiceUnavailable},
		"source too long":    {plugins.StreamSource{URL: secret + strings.Repeat("a", stream.MaxSourceURL), Kind: plugins.StreamRTSP}, http.StatusBadGateway},
	} {
		t.Run(name, func(t *testing.T) {
			m := stream.New(stream.Config{Sources: secretSource{tc.src}, Endpoint: &stream.Endpoint{BaseURL: gone.URL, Username: "u", Password: "p"}})
			t.Cleanup(m.Close)
			e := newEnv(t, func(d *Deps) { d.Streams = m })
			anna, uid := e.signedIn("anna", false)
			camDev, caps := e.simDevice("cam", capOf("cam.c", "camera", devices.CapCamera))
			e.grant(policy.Grant{UserID: uid, Target: policy.TargetDevice, TargetID: camDev, Level: policy.LevelView})
			if _, status := anna.dialStream(caps["cam.c"]); status != tc.want {
				t.Fatalf("status %d", status)
			}
			out := buf.String()
			if !strings.Contains(out, caps["cam.c"]) {
				t.Fatalf("capability not logged: %s", out)
			}
			for _, bad := range []string{"hunter2", "abc123", "cam/live"} {
				if strings.Contains(out, bad) {
					t.Fatalf("log leaks %q: %s", bad, out)
				}
			}
		})
	}
}

// TestCameraStreamAuditedOnlyWhenConnected: a failed WebSocket handshake
// after the stream was opened is not audited.
func TestCameraStreamAuditedOnlyWhenConnected(t *testing.T) {
	e := newStreamEnv(t)
	anna, uid := e.signedIn("anna", false)
	camDev, caps := e.simDevice("cam", capOf("cam.c", "camera", devices.CapCamera))
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetDevice, TargetID: camDev, Level: policy.LevelView})
	r := anna.do("GET", "/api/v1/capabilities/"+caps["cam.c"]+"/stream", nil, "Origin", e.srv.URL,
		"Connection", "Upgrade", "Upgrade", "websocket", "Sec-WebSocket-Version", "12", "Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	if r.status == http.StatusSwitchingProtocols {
		t.Fatalf("handshake accepted: %d", r.status)
	}
	if e.src.count() != 1 {
		t.Fatalf("stream not opened (%d): the test does not reach Accept", e.src.count())
	}
	for _, en := range e.auditEntries() {
		if en.Action == audit.ActionCameraStream {
			t.Fatalf("audited without connection: %+v", en)
		}
	}
}
