package stream

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"smarthome/internal/plugins"
	"smarthome/internal/stream/go2rtctest"
)

// proxyEnv serves Session.Proxy for cam1 on a WebSocket endpoint.
type proxyEnv struct {
	m       *Manager
	d       *go2rtctest.Double
	url     string
	proxied chan error
}

func newProxyEnv(t *testing.T, idle time.Duration, setup func(*go2rtctest.Double)) *proxyEnv {
	t.Helper()
	d := go2rtctest.New()
	if setup != nil {
		setup(d)
	}
	up := d.Start()
	t.Cleanup(up.Close)
	m := New(Config{Sources: &fakeSource{answers: []plugins.StreamSource{mjpegSource()}},
		Endpoint: &Endpoint{BaseURL: up.URL, Username: d.Username, Password: d.Password}, IdleTimeout: idle})
	t.Cleanup(m.Close)
	pe := &proxyEnv{m: m, d: d, proxied: make(chan error, 4)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess, err := m.Open(r.Context(), "cam1", "anna")
		if err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		defer sess.Close()
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		pe.proxied <- sess.Proxy(context.Background(), c)
	}))
	t.Cleanup(srv.Close)
	pe.url = "ws" + strings.TrimPrefix(srv.URL, "http")
	return pe
}

func (pe *proxyEnv) dial(t *testing.T) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, pe.url, nil)
	if err != nil {
		t.Fatal(err)
	}
	c.SetReadLimit(MaxUpstreamMessage)
	t.Cleanup(func() { c.CloseNow() })
	return c
}

func send(t *testing.T, c *websocket.Conn, v any) {
	t.Helper()
	b, _ := json.Marshal(v)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Write(ctx, websocket.MessageText, b); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, c *websocket.Conn) (websocket.MessageType, string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	typ, b, err := c.Read(ctx)
	return typ, string(b), err
}

func expect(t *testing.T, c *websocket.Conn, typ websocket.MessageType, want string) {
	t.Helper()
	gt, got, err := read(t, c)
	if err != nil || gt != typ || got != want {
		t.Fatalf("got %v %q (%v), want %v %q", gt, got, err, typ, want)
	}
}

func (pe *proxyEnv) wait(t *testing.T) error {
	t.Helper()
	select {
	case err := <-pe.proxied:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("proxy did not end")
		return nil
	}
}

// TestProxyPipesMSE: the browser's mode request reaches go2rtc (re-encoded),
// go2rtc's content type and frames reach the browser; when the browser
// closes, the proxy ends and go2rtc's connection is closed.
func TestProxyPipesMSE(t *testing.T) {
	pe := newProxyEnv(t, 0, func(d *go2rtctest.Double) {
		d.Extra = []string{`{"type":"webrtc/candidate","value":"x"}`, `not json`}
	})
	c := pe.dial(t)
	send(t, c, map[string]any{"type": "mse", "value": "avc1.640029,mp4a.40.2", "extra": "dropped"})
	expect(t, c, websocket.MessageText, `{"type":"mse","value":"video/mp4; codecs=\"avc1.640029\""}`)
	// Unknown control messages are not passed on.
	expect(t, c, websocket.MessageBinary, "init-segment")
	expect(t, c, websocket.MessageBinary, "media-segment")
	if got := pe.d.Received(); len(got) != 1 || got[0] != `{"type":"mse","value":"avc1.640029,mp4a.40.2"}` {
		t.Fatalf("go2rtc received %q", got)
	}
	_ = c.Close(websocket.StatusNormalClosure, "")
	if err := pe.wait(t); err != nil {
		t.Fatalf("proxy: %v", err)
	}
}

// TestProxyMJPEGFallbackHidesErrorText: go2rtc's error text (which may name
// the source) is reduced to the mode; the browser then asks for MJPEG.
func TestProxyMJPEGFallbackHidesErrorText(t *testing.T) {
	pe := newProxyEnv(t, 0, func(d *go2rtctest.Double) { d.MSEError = true })
	c := pe.dial(t)
	send(t, c, map[string]any{"type": "mse", "value": "avc1.640029"})
	expect(t, c, websocket.MessageText, `{"type":"error","value":"mse"}`)
	send(t, c, map[string]any{"type": "mjpeg", "value": "ignored"})
	expect(t, c, websocket.MessageText, `{"type":"mjpeg"}`)
	expect(t, c, websocket.MessageBinary, "init-segment")
	if got := pe.d.Received(); len(got) != 2 || got[1] != `{"type":"mjpeg"}` {
		t.Fatalf("go2rtc received %q", got)
	}
}

// TestProxyRejectsOtherClientMessages: the browser can ask for a mode,
// nothing else (no WebRTC signalling, no binary data).
func TestProxyRejectsOtherClientMessages(t *testing.T) {
	for name, msg := range map[string]func(*websocket.Conn) error{
		"webrtc": func(c *websocket.Conn) error {
			return c.Write(context.Background(), websocket.MessageText, []byte(`{"type":"webrtc/offer","value":"v=0"}`))
		},
		"binary": func(c *websocket.Conn) error {
			return c.Write(context.Background(), websocket.MessageBinary, []byte{1, 2})
		},
		"bad codecs": func(c *websocket.Conn) error {
			return c.Write(context.Background(), websocket.MessageText, []byte(`{"type":"mse","value":"a\"b"}`))
		},
		"too large": func(c *websocket.Conn) error {
			return c.Write(context.Background(), websocket.MessageText, []byte(`{"type":"mse","value":"`+strings.Repeat("a", MaxClientMessage)+`"}`))
		},
	} {
		t.Run(name, func(t *testing.T) {
			pe := newProxyEnv(t, 0, nil)
			c := pe.dial(t)
			if err := msg(c); err != nil {
				t.Fatal(err)
			}
			_, _, err := read(t, c)
			if code := websocket.CloseStatus(err); code != websocket.StatusPolicyViolation && code != websocket.StatusMessageTooBig {
				t.Fatalf("close: %v", err)
			}
			pe.wait(t)
			if got := pe.d.Received(); len(got) != 0 {
				t.Fatalf("go2rtc received %q", got)
			}
		})
	}
}

// TestProxyIdleTimeout: a stalled camera (nothing from go2rtc) ends the
// connection.
func TestProxyIdleTimeout(t *testing.T) {
	pe := newProxyEnv(t, 200*time.Millisecond, func(d *go2rtctest.Double) { d.Frames = nil })
	c := pe.dial(t)
	send(t, c, map[string]any{"type": "mse", "value": "avc1.640029"})
	expect(t, c, websocket.MessageText, `{"type":"mse","value":"video/mp4; codecs=\"avc1.640029\""}`)
	_, _, err := read(t, c)
	if websocket.CloseStatus(err) != websocket.StatusGoingAway {
		t.Fatalf("close: %v", err)
	}
	pe.wait(t)
}

// TestProxyEndsWhenGo2RTCCloses: go2rtc closing its side closes the
// browser's.
func TestProxyEndsWhenGo2RTCCloses(t *testing.T) {
	pe := newProxyEnv(t, 0, func(d *go2rtctest.Double) { d.Hold = false })
	c := pe.dial(t)
	send(t, c, map[string]any{"type": "mjpeg"})
	expect(t, c, websocket.MessageText, `{"type":"mjpeg"}`)
	expect(t, c, websocket.MessageBinary, "init-segment")
	expect(t, c, websocket.MessageBinary, "media-segment")
	if _, _, err := read(t, c); websocket.CloseStatus(err) != websocket.StatusNormalClosure {
		t.Fatalf("close: %v", err)
	}
	pe.wait(t)
}

// TestProxyStreamGone: go2rtc does not know the stream (it restarted):
// the browser is told to try again later.
func TestProxyStreamGone(t *testing.T) {
	pe := newProxyEnv(t, 0, nil)
	// Register, then make go2rtc forget it.
	s, err := pe.m.Open(context.Background(), "cam1", "x")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	req, _ := http.NewRequest(http.MethodDelete, s.s.ep.BaseURL+"/api/streams?src="+s.s.name, nil)
	req.SetBasicAuth(s.s.ep.Username, s.s.ep.Password)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	c := pe.dial(t)
	if _, _, err := read(t, c); websocket.CloseStatus(err) != websocket.StatusTryAgainLater {
		t.Fatalf("close: %v", err)
	}
	if err := pe.wait(t); err == nil {
		t.Fatal("no error")
	}
}

// TestProxyLimitsModeRequests: more than MaxModeRequests mode requests
// close the connection.
func TestProxyLimitsModeRequests(t *testing.T) {
	pe := newProxyEnv(t, 0, func(d *go2rtctest.Double) { d.Frames = nil })
	c := pe.dial(t)
	for range MaxModeRequests {
		send(t, c, map[string]any{"type": "mjpeg"})
		expect(t, c, websocket.MessageText, `{"type":"mjpeg"}`)
	}
	send(t, c, map[string]any{"type": "mjpeg"})
	if _, _, err := read(t, c); websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
		t.Fatalf("close: %v", err)
	}
	pe.wait(t)
	if got := pe.d.Received(); len(got) != MaxModeRequests {
		t.Fatalf("go2rtc received %d", len(got))
	}
}
