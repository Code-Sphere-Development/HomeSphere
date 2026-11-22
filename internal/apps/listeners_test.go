package apps

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// freePort returns a TCP port on 127.0.0.1 that was free a moment ago.
func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

type managerEnv struct {
	*fixture
	m    *Manager
	port int
	up   *httptest.Server
}

// newManagerEnv builds a Manager listening on 127.0.0.1 whose store hands
// out the single port returned.
func newManagerEnv(t *testing.T) *managerEnv {
	t.Helper()
	f := newFixture(t)
	port := freePort(t)
	f.st = NewStore(f.db, f.dash, PortRange{port, port}, func(context.Context) string { return f.platform })
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "up") }))
	t.Cleanup(up.Close)
	auth := NewAuth(&fakeSessions{valid: true}, &fakeAccess{allow: true}, time.Now)
	m := NewManager(f.st, auth, "127.0.0.1", ProxyOptions{})
	m.MainPort = 8080
	t.Cleanup(m.Close)
	return &managerEnv{fixture: f, m: m, port: port, up: up}
}

func (e *managerEnv) createApp(name string) App {
	e.t.Helper()
	a, err := e.st.Create(context.Background(), NewApp{Name: name, UpstreamURL: e.up.URL})
	if err != nil {
		e.t.Fatal(err)
	}
	return a
}

// getPort GETs / on the app port without following redirects.
func getPort(port int) (*http.Response, error) {
	c := &http.Client{Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Get("http://127.0.0.1:" + strconv.Itoa(port) + "/x")
	if err == nil {
		resp.Body.Close()
	}
	return resp, err
}

func TestManagerOpensAndClosesListeners(t *testing.T) {
	e := newManagerEnv(t)
	ctx := context.Background()
	if err := e.m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := getPort(e.port); err == nil {
		t.Fatal("port answers before any app exists")
	}
	a := e.createApp("Kuma")
	if err := e.m.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	resp, err := getPort(e.port)
	if err != nil {
		t.Fatalf("app port closed: %v", err)
	}
	// Without an app session the app origin sends the browser to the
	// platform: the request's host with the main port.
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "http://127.0.0.1:8080/apps/kuma?next=%2Fx" {
		t.Fatalf("app port: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if e.m.PortBusy(a.ID) {
		t.Fatal("open port marked busy")
	}
	if err := e.st.Delete(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.m.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := getPort(e.port); err == nil {
		t.Fatal("port still answers after the app was deleted")
	}
}

func TestPortBusyMarked(t *testing.T) {
	e := newManagerEnv(t)
	ctx := context.Background()
	blocker, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(e.port))
	if err != nil {
		t.Fatal(err)
	}
	a := e.createApp("Kuma")
	if err := e.m.Start(ctx); err != nil {
		t.Fatalf("a busy port must not fail Start: %v", err)
	}
	if !e.m.PortBusy(a.ID) || !e.m.AnyPortBusy() {
		t.Fatal("busy port not marked")
	}
	blocker.Close()
	if err := e.m.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	if e.m.PortBusy(a.ID) || e.m.AnyPortBusy() {
		t.Fatal("still marked busy after the port was freed")
	}
	if resp, err := getPort(e.port); err != nil || resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("app port after retry: %v", err)
	}
}

func TestManagerReloadConcurrent(t *testing.T) {
	e := newManagerEnv(t)
	ctx := context.Background()
	e.createApp("Kuma")
	done := make(chan struct{})
	for range 8 {
		go func() {
			defer func() { done <- struct{}{} }()
			_ = e.m.Reload(ctx)
		}()
	}
	for range 8 {
		<-done
	}
	if _, err := getPort(e.port); err != nil {
		t.Fatalf("port after concurrent reloads: %v", err)
	}
	e.m.Close()
	if _, err := getPort(e.port); err == nil {
		t.Fatal("port answers after Close")
	}
	if err := e.m.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := getPort(e.port); err == nil {
		t.Fatal("Reload after Close reopened the port")
	}
}

func TestManagerHostHandler(t *testing.T) {
	e := newManagerEnv(t)
	ctx := context.Background()
	a, err := e.st.Create(ctx, NewApp{Name: "Kuma", UpstreamURL: e.up.URL, Hostname: "kuma.example.org"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"kuma.example.org", "KUMA.Example.org:443", "kuma.example.org."} {
		h, ok := e.m.HostHandler(host)
		if !ok {
			t.Fatalf("%q not routed", host)
		}
		req := httptest.NewRequest("GET", "/x", nil)
		req.Host = host
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "https://home.example.org/apps/kuma?") {
			t.Fatalf("%q: %d %q", host, rec.Code, rec.Header().Get("Location"))
		}
	}
	for _, host := range []string{"home.example.org", "other.example.org", "", "127.0.0.1:8080"} {
		if _, ok := e.m.HostHandler(host); ok {
			t.Fatalf("%q routed to an app", host)
		}
	}
	// Hostname apps get no port listener.
	if e.m.PortBusy(a.ID) {
		t.Fatal("hostname app marked busy")
	}
	// Without platform_url a hostname app cannot know where to send the
	// browser: 400 instead of a redirect to itself.
	e.platform = ""
	h, _ := e.m.HostHandler("kuma.example.org")
	req := httptest.NewRequest("GET", "/x", nil)
	req.Host = "kuma.example.org"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("without platform url: %d", rec.Code)
	}
	// Deleted: no longer routed.
	if err := e.st.Delete(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.m.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.m.HostHandler("kuma.example.org"); ok {
		t.Fatal("deleted app still routed")
	}
}

func TestManagerMiddlewareWrapsPortHandlers(t *testing.T) {
	e := newManagerEnv(t)
	ctx := context.Background()
	e.createApp("Kuma")
	e.m.Middleware = func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Wrapped", "1")
			next.ServeHTTP(w, r)
		})
	}
	if err := e.m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	resp, err := getPort(e.port)
	if err != nil || resp.Header.Get("X-Wrapped") != "1" {
		t.Fatalf("middleware not applied: %v", err)
	}
}

func TestManagerAuditNamesApp(t *testing.T) {
	e := newManagerEnv(t)
	ctx := context.Background()
	got := make(chan string, 1)
	e.m.opts.Audit = func(action string, r *http.Request) { got <- action + " " + AuditAppID(r) }
	a := e.createApp("Kuma")
	if err := e.m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest("GET", "http://127.0.0.1:"+strconv.Itoa(e.port)+"/", nil)
	req.Header.Set("Cookie", "sh_app_"+a.ID+"=a; sh_app_"+a.ID+"=b")
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	select {
	case s := <-got:
		if s != "auth.cookie_conflict "+a.ID {
			t.Fatalf("audit %q", s)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no audit")
	}
}

// TestRemovedAppClosesIdleUpstreamConnections: a deleted app's transport
// does not keep connections to its upstream open.
func TestRemovedAppClosesIdleUpstreamConnections(t *testing.T) {
	e := newManagerEnv(t)
	ctx := context.Background()
	closed := make(chan struct{}, 4)
	up := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "up") }))
	up.Config.ConnState = func(_ net.Conn, st http.ConnState) {
		if st == http.StateClosed {
			closed <- struct{}{}
		}
	}
	up.Start()
	t.Cleanup(up.Close)
	auth := NewAuth(&fakeSessions{valid: true}, &fakeAccess{allow: true}, time.Now)
	e.m = NewManager(e.st, auth, "127.0.0.1", ProxyOptions{})
	t.Cleanup(e.m.Close)
	a, err := e.st.Create(ctx, NewApp{Name: "Kuma", UpstreamURL: up.URL})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	sess, ok := auth.Redeem(a.ID, auth.IssueTicket(a.ID, "plat", "u1"), "")
	if !ok {
		t.Fatal("redeem failed")
	}
	req, _ := http.NewRequest("GET", "http://127.0.0.1:"+strconv.Itoa(e.port)+"/", nil)
	req.Header.Set("Cookie", "sh_app_"+a.ID+"="+sess)
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(b) != "up" {
		t.Fatalf("not proxied: %d %q", resp.StatusCode, b)
	}
	if err := e.st.Delete(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.m.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("idle upstream connection kept open")
	}
}

// apps.platform_url is for hostname apps: a port app keeps the platform
// origin derived from the request even when it is set (spec 4).
func TestPortAppIgnoresPlatformURL(t *testing.T) {
	e := newManagerEnv(t)
	ctx := context.Background()
	e.platform = "https://home.example.org"
	a := e.createApp("Kuma")
	if err := e.m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	resp, err := getPort(e.port)
	if err != nil {
		t.Fatal(err)
	}
	if loc := resp.Header.Get("Location"); resp.StatusCode != http.StatusSeeOther || loc != "http://127.0.0.1:8080/apps/kuma?next=%2Fx" {
		t.Fatalf("no-cookie redirect: %d %q", resp.StatusCode, loc)
	}
	sess, ok := e.m.auth.Redeem(a.ID, e.m.auth.IssueTicket(a.ID, "plat", "u1"), "")
	if !ok {
		t.Fatal("redeem failed")
	}
	req, _ := http.NewRequest("GET", "http://127.0.0.1:"+strconv.Itoa(e.port)+"/x", nil)
	req.AddCookie(&http.Cookie{Name: "sh_app_" + a.ID, Value: sess})
	resp, err = (&http.Client{Timeout: 2 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if csp := resp.Header.Get("Content-Security-Policy"); resp.StatusCode != http.StatusOK || csp != "frame-ancestors http://127.0.0.1:8080" {
		t.Fatalf("proxied: %d CSP %q", resp.StatusCode, csp)
	}
}
