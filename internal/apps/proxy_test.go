package apps

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

const testPlatform = "http://platform.test"

// upstreamSeen records what the upstream received.
type upstreamSeen struct {
	mu   sync.Mutex
	hits int
	last *http.Request
}

func (u *upstreamSeen) record(r *http.Request) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.hits++
	u.last = r.Clone(context.Background())
}

func (u *upstreamSeen) get() (int, *http.Request) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.hits, u.last
}

type proxyEnv struct {
	t      *testing.T
	up     *httptest.Server
	seen   *upstreamSeen
	auth   *Auth
	sess   *fakeSessions
	acc    *fakeAccess
	app    App
	srv    *httptest.Server
	client *http.Client

	mu     sync.Mutex
	audits []string
}

// newProxyEnv starts an upstream serving upHandler (after recording the
// request) and the app handler in front of it. tune may change the app and
// the options before the handler is built.
func newProxyEnv(t *testing.T, upHandler http.HandlerFunc, tune func(e *proxyEnv, opts *ProxyOptions)) *proxyEnv {
	t.Helper()
	e := &proxyEnv{t: t, seen: &upstreamSeen{}, sess: &fakeSessions{valid: true}, acc: &fakeAccess{allow: true}}
	if upHandler == nil {
		upHandler = func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "upstream") }
	}
	e.up = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.seen.record(r)
		upHandler(w, r)
	}))
	t.Cleanup(e.up.Close)
	e.auth = NewAuth(e.sess, e.acc, time.Now)
	e.app = App{ID: "app1", Slug: "my-app", Name: "My App", UpstreamURL: e.up.URL, Port: 8100}
	opts := ProxyOptions{Audit: func(action string, _ *http.Request) {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.audits = append(e.audits, action)
	}}
	if tune != nil {
		tune(e, &opts)
	}
	h := NewAppHandler(e.app, e.auth, func(*http.Request) string { return testPlatform }, opts)
	e.srv = httptest.NewServer(h)
	t.Cleanup(e.srv.Close)
	e.client = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return e
}

// session returns a valid app session token.
func (e *proxyEnv) session() string {
	e.t.Helper()
	s, ok := e.auth.Redeem(e.app.ID, e.auth.IssueTicket(e.app.ID, "plat", "u1"), "")
	if !ok {
		e.t.Fatal("redeem failed")
	}
	return s
}

func (e *proxyEnv) do(method, path string, hdr ...string) *http.Response {
	e.t.Helper()
	req, err := http.NewRequest(method, e.srv.URL+path, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Add(hdr[i], hdr[i+1])
	}
	resp, err := e.client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func (e *proxyEnv) get(path string, hdr ...string) *http.Response {
	e.t.Helper()
	return e.do(http.MethodGet, path, hdr...)
}

// authed GETs path with a valid app session cookie.
func (e *proxyEnv) authed(path string, hdr ...string) *http.Response {
	e.t.Helper()
	return e.get(path, append([]string{"Cookie", "sh_app_app1=" + e.session()}, hdr...)...)
}

func respCookie(resp *http.Response, name string) *http.Cookie {
	for _, c := range resp.Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func body(t *testing.T, resp *http.Response) string {
	t.Helper()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func wantPlatformRedirect(t *testing.T, resp *http.Response, next string) {
	t.Helper()
	want := testPlatform + "/apps/my-app?next=" + url.QueryEscape(next)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != want {
		t.Fatalf("got %d %q, want 303 %q", resp.StatusCode, resp.Header.Get("Location"), want)
	}
}

func TestEnterSetsCookieAndRedirects(t *testing.T) {
	e := newProxyEnv(t, nil, nil)
	tk := e.auth.IssueTicket("app1", "plat", "u1")
	resp := e.get("/__smarthome/enter?ticket=" + url.QueryEscape(tk) + "&next=" + url.QueryEscape("/dash?x=1"))
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/dash?x=1" {
		t.Fatalf("got %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	c := respCookie(resp, "sh_app_app1")
	if c == nil {
		t.Fatal("no app cookie")
	}
	if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.Secure || c.MaxAge != 0 || !c.Expires.IsZero() || c.Domain != "" {
		t.Fatalf("cookie attributes: %+v", c)
	}
	if !e.auth.Check(context.Background(), "app1", c.Value) {
		t.Fatal("cookie value is not a valid app session")
	}
	if hits, _ := e.seen.get(); hits != 0 {
		t.Fatal("enter reached the upstream")
	}
	// The ticket is used up: a replay ends at the platform.
	resp = e.get("/__smarthome/enter?ticket=" + url.QueryEscape(tk) + "&next=/dash")
	wantPlatformRedirect(t, resp, "/dash")
	if respCookie(resp, "sh_app_app1") != nil && respCookie(resp, "sh_app_app1").MaxAge >= 0 {
		t.Fatal("replayed ticket set a cookie")
	}

	// Over HTTPS the cookie is Secure.
	h := NewAppHandler(e.app, e.auth, func(*http.Request) string { return testPlatform }, ProxyOptions{})
	ts := httptest.NewTLSServer(h)
	defer ts.Close()
	cl := ts.Client()
	cl.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	r2, err := cl.Get(ts.URL + "/__smarthome/enter?ticket=" + url.QueryEscape(e.auth.IssueTicket("app1", "plat", "u1")))
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Body.Close()
	if c := respCookie(r2, "sh_app_app1"); c == nil || !c.Secure {
		t.Fatalf("https cookie not Secure: %+v", c)
	}
}

// TestEnterRejectsForeignPlatformSession: a ticket redeemed in a browser
// with another platform session (or a conflicting pair) sets no cookie and
// ends in the no-cookie redirect.
func TestEnterRejectsForeignPlatformSession(t *testing.T) {
	e := newProxyEnv(t, nil, nil)
	for _, cookie := range []string{"sh_session=other", "sh_session=plat; sh_session=plat"} {
		tk := e.auth.IssueTicket("app1", "plat", "u1")
		resp := e.get("/__smarthome/enter?ticket="+url.QueryEscape(tk)+"&next=/x", "Cookie", cookie)
		wantPlatformRedirect(t, resp, "/x")
		if c := respCookie(resp, "sh_app_app1"); c != nil && c.MaxAge >= 0 {
			t.Fatalf("%q: cookie set", cookie)
		}
	}
	tk := e.auth.IssueTicket("app1", "plat", "u1")
	resp := e.get("/__smarthome/enter?ticket="+url.QueryEscape(tk)+"&next=/x", "Cookie", "sh_session=plat")
	if resp.StatusCode != http.StatusSeeOther || respCookie(resp, "sh_app_app1") == nil {
		t.Fatalf("matching platform session refused: %d", resp.StatusCode)
	}
}

func TestUnsafeNextFallsBackToRoot(t *testing.T) {
	e := newProxyEnv(t, nil, nil)
	for _, next := range []string{"//evil", "/\\evil", "http://x", "", "evil", "/\t/evil", "/\n/evil", "/%2F/evil"} {
		tk := e.auth.IssueTicket("app1", "plat", "u1")
		resp := e.get("/__smarthome/enter?ticket=" + url.QueryEscape(tk) + "&next=" + url.QueryEscape(next))
		loc := resp.Header.Get("Location")
		if next == "/%2F/evil" {
			// A percent-encoded slash is a plain local path, not a scheme-relative URL.
			if loc != next {
				t.Fatalf("next %q: Location %q", next, loc)
			}
			continue
		}
		if resp.StatusCode != http.StatusSeeOther || loc != "/" {
			t.Fatalf("next %q: got %d %q, want /", next, resp.StatusCode, loc)
		}
	}
}

func TestNoCookieRedirectsToPlatform(t *testing.T) {
	e := newProxyEnv(t, nil, nil)
	resp := e.get("/some/path?a=b&c=d")
	wantPlatformRedirect(t, resp, "/some/path?a=b&c=d")

	// An unknown app session is cleared and redirected the same way.
	resp = e.get("/x", "Cookie", "sh_app_app1=bogus")
	wantPlatformRedirect(t, resp, "/x")
	if c := respCookie(resp, "sh_app_app1"); c == nil || c.MaxAge >= 0 {
		t.Fatalf("stale cookie not cleared: %+v", c)
	}
	if hits, _ := e.seen.get(); hits != 0 {
		t.Fatal("unauthenticated request reached the upstream")
	}
}

func TestPlatformCookiesStripped(t *testing.T) {
	e := newProxyEnv(t, nil, nil)
	resp := e.get("/", "Cookie", "sh_session=s; kuma=1; sh_app_app1="+e.session()+"; sh_app_x=y; other=a=b")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	_, r := e.seen.get()
	if got := r.Header.Values("Cookie"); len(got) != 1 || got[0] != "kuma=1; other=a=b" {
		t.Fatalf("upstream Cookie = %q", got)
	}

	// Only platform cookies: the header disappears.
	e.authed("/")
	if _, r := e.seen.get(); len(r.Header.Values("Cookie")) != 0 {
		t.Fatalf("upstream Cookie = %q", r.Header.Values("Cookie"))
	}
}

func TestUpstreamCannotSetPlatformCookie(t *testing.T) {
	e := newProxyEnv(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Add("Set-Cookie", "sh_session=evil; Path=/")
		w.Header().Add("Set-Cookie", "sh_app_app1=evil; Path=/")
		w.Header().Add("Set-Cookie", " sh_x=1")
		w.Header().Add("Set-Cookie", "sh_nameless")
		w.Header().Add("Set-Cookie", "own=1; Path=/")
	}, nil)
	resp := e.authed("/")
	if got := resp.Header.Values("Set-Cookie"); len(got) != 1 || got[0] != "own=1; Path=/" {
		t.Fatalf("Set-Cookie = %q", got)
	}
}

func TestLocationRewritten(t *testing.T) {
	var upURL string
	e := newProxyEnv(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sub/own":
			w.Header().Set("Location", upURL+"/sub/login?x=1#f")
		case "/sub/foreign":
			w.Header().Set("Location", "https://example.org/login")
		case "/sub/relative":
			w.Header().Set("Location", "/elsewhere")
		case "/sub/outside":
			w.Header().Set("Location", upURL+"/other")
		}
		w.WriteHeader(http.StatusFound)
	}, func(e *proxyEnv, _ *ProxyOptions) {
		upURL = e.up.URL
		e.app.UpstreamURL = e.up.URL + "/sub"
	})
	cases := map[string]string{
		"/own":      e.srv.URL + "/login?x=1#f",
		"/foreign":  "https://example.org/login",
		"/relative": "/elsewhere",
		"/outside":  e.srv.URL + "/other",
	}
	for path, want := range cases {
		if got := e.authed(path).Header.Get("Location"); got != want {
			t.Fatalf("%s: Location %q, want %q", path, got, want)
		}
	}
}

func TestFrameHeaders(t *testing.T) {
	e := newProxyEnv(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Frame-Options", "DENY")
		switch r.URL.Path {
		case "/csp":
			w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'")
		case "/csp2":
			w.Header().Add("Content-Security-Policy", "default-src 'self'")
			w.Header().Add("Content-Security-Policy", "script-src 'self'; FRAME-ANCESTORS 'self', img-src *")
			w.Header().Set("Content-Security-Policy-Report-Only", "frame-ancestors 'none'")
		}
	}, nil)

	resp := e.authed("/csp")
	if resp.Header.Get("X-Frame-Options") != "" {
		t.Fatal("X-Frame-Options kept")
	}
	if got := resp.Header.Values("Content-Security-Policy"); len(got) != 1 || got[0] != "default-src 'self'; frame-ancestors "+testPlatform {
		t.Fatalf("CSP = %q", got)
	}

	resp = e.authed("/none")
	if got := resp.Header.Values("Content-Security-Policy"); len(got) != 1 || got[0] != "frame-ancestors "+testPlatform {
		t.Fatalf("CSP without upstream CSP = %q", got)
	}

	resp = e.authed("/csp2")
	want := []string{
		"default-src 'self'; frame-ancestors " + testPlatform,
		"script-src 'self'; frame-ancestors " + testPlatform + ", img-src *; frame-ancestors " + testPlatform,
	}
	got := resp.Header.Values("Content-Security-Policy")
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("CSP = %q, want %q", got, want)
	}
	if ro := resp.Header.Get("Content-Security-Policy-Report-Only"); ro != "frame-ancestors 'none'" {
		t.Fatalf("Report-Only changed: %q", ro)
	}
}

func TestUpstreamPathPrefix(t *testing.T) {
	e := newProxyEnv(t, nil, func(e *proxyEnv, _ *ProxyOptions) { e.app.UpstreamURL = e.up.URL + "/sub/" })
	e.authed("/x/y?q=1", "X-Forwarded-For", "6.6.6.6", "X-Forwarded-Host", "evil")
	_, r := e.seen.get()
	if r.URL.Path != "/sub/x/y" || r.URL.RawQuery != "q=1" {
		t.Fatalf("upstream got %s?%s", r.URL.Path, r.URL.RawQuery)
	}
	upHost := strings.TrimPrefix(e.up.URL, "http://")
	srvHost := strings.TrimPrefix(e.srv.URL, "http://")
	if r.Host != upHost {
		t.Fatalf("Host = %q, want %q", r.Host, upHost)
	}
	if r.Header.Get("X-Forwarded-For") != "127.0.0.1" || r.Header.Get("X-Forwarded-Host") != srvHost || r.Header.Get("X-Forwarded-Proto") != "http" {
		t.Fatalf("X-Forwarded: %v", r.Header)
	}
}

func TestUpstreamDown502(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dead := "http://" + ln.Addr().String()
	ln.Close()
	e := newProxyEnv(t, nil, func(e *proxyEnv, _ *ProxyOptions) { e.app.UpstreamURL = dead })

	resp := e.authed("/")
	b := body(t, resp)
	if resp.StatusCode != http.StatusBadGateway || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") ||
		resp.Header.Get("Cache-Control") != "no-store" || !strings.Contains(b, "App nicht erreichbar") {
		t.Fatalf("got %d %v %q", resp.StatusCode, resp.Header, b)
	}
	if strings.Contains(b, "http://") || strings.Contains(b, "https://") || strings.Contains(b, "src=") {
		t.Fatalf("error page loads external resources: %q", b)
	}
	resp = e.authed("/", "Accept-Language", "en-US,en;q=0.9,de;q=0.5")
	if b := body(t, resp); !strings.Contains(b, "App unreachable") {
		t.Fatalf("english page: %q", b)
	}
	resp = e.authed("/", "Accept-Language", "fr, de;q=0.8, en;q=0.5")
	if b := body(t, resp); !strings.Contains(b, "App nicht erreichbar") {
		t.Fatalf("german preferred: %q", b)
	}
}

func TestSmarthomePathsNotProxied(t *testing.T) {
	e := newProxyEnv(t, nil, nil)
	for _, p := range []string{"/__smarthome/other", "/__smarthome/", "/__smarthome", "/__smarthome/enter/x"} {
		if resp := e.authed(p); resp.StatusCode != http.StatusNotFound {
			t.Fatalf("%s: status %d", p, resp.StatusCode)
		}
	}
	if hits, _ := e.seen.get(); hits != 0 {
		t.Fatal("/__smarthome/ reached the upstream")
	}

	sess := e.session()
	resp := e.get("/__smarthome/logout", "Cookie", "sh_app_app1="+sess)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != testPlatform+"/" {
		t.Fatalf("logout: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if c := respCookie(resp, "sh_app_app1"); c == nil || c.MaxAge >= 0 {
		t.Fatalf("logout did not clear cookie: %+v", c)
	}
	if e.auth.Check(context.Background(), "app1", sess) {
		t.Fatal("logout did not end the app session")
	}
}

func TestCookieConflictOnAppOrigin(t *testing.T) {
	e := newProxyEnv(t, nil, nil)
	resp := e.get("/p", "Cookie", "sh_app_app1="+e.session()+"; sh_app_app1=forged")
	wantPlatformRedirect(t, resp, "/p")
	if c := respCookie(resp, "sh_app_app1"); c == nil || c.MaxAge >= 0 {
		t.Fatalf("conflicting cookie not cleared: %+v", c)
	}
	if hits, _ := e.seen.get(); hits != 0 {
		t.Fatal("conflicting request reached the upstream")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.audits) != 1 || e.audits[0] != "auth.cookie_conflict" {
		t.Fatalf("audits = %v", e.audits)
	}
}

// wsEcho is an upstream that echoes WebSocket messages and reports when
// its side of the connection ends.
func wsEcho(ended chan<- struct{}) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		defer func() {
			if ended != nil {
				close(ended)
			}
		}()
		for {
			typ, b, err := c.Read(context.Background())
			if err != nil {
				return
			}
			if err := c.Write(context.Background(), typ, b); err != nil {
				return
			}
		}
	}
}

func (e *proxyEnv) dialWS(path string) *websocket.Conn {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	h := http.Header{"Cookie": {"sh_app_app1=" + e.session() + "; sh_session=s"}}
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(e.srv.URL, "http")+path, &websocket.DialOptions{HTTPHeader: h})
	if err != nil {
		e.t.Fatalf("dial: %v", err)
	}
	e.t.Cleanup(func() { c.CloseNow() })
	return c
}

func echo(t *testing.T, c *websocket.Conn, msg string) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Write(ctx, websocket.MessageText, []byte(msg)); err != nil {
		return err
	}
	_, b, err := c.Read(ctx)
	if err == nil && string(b) != msg {
		t.Fatalf("echo %q, want %q", b, msg)
	}
	return err
}

func TestWebSocketProxied(t *testing.T) {
	e := newProxyEnv(t, wsEcho(nil), nil)
	c := e.dialWS("/ws")
	if err := echo(t, c, "hello"); err != nil {
		t.Fatal(err)
	}
	if _, r := e.seen.get(); strings.Contains(r.Header.Get("Cookie"), "sh_") {
		t.Fatalf("upgrade request carried platform cookies: %q", r.Header.Get("Cookie"))
	}
	c.Close(websocket.StatusNormalClosure, "")
}

func TestWebSocketClosedOnRevoke(t *testing.T) {
	ended := make(chan struct{})
	e := newProxyEnv(t, wsEcho(ended), func(e *proxyEnv, opts *ProxyOptions) {
		opts.WSRecheck = 50 * time.Millisecond
		e.auth.RecheckTTL = 0
	})
	c := e.dialWS("/ws")
	if err := echo(t, c, "one"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond) // several rechecks pass while allowed
	if err := echo(t, c, "two"); err != nil {
		t.Fatalf("closed while still allowed: %v", err)
	}

	e.acc.mu.Lock()
	e.acc.allow = false
	e.acc.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, _, err := c.Read(ctx); err == nil || ctx.Err() != nil {
		t.Fatalf("connection not closed after revoke: %v (ctx %v)", err, ctx.Err())
	}
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
		t.Fatal("upstream side not closed after revoke")
	}
}
