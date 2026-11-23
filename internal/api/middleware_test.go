package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRealIPOnlyFromTrustedProxy(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var gotIP string
	var gotHTTPS bool
	h := realIP(e.settings, nil)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		gotIP, gotHTTPS = ClientIP(r.Context()), requestIsHTTPS(r)
	}))
	call := func(remote, xff, proto string) {
		req := httptest.NewRequest("GET", "/api/v1/ping", nil)
		req.RemoteAddr = remote
		if xff != "" {
			req.Header.Set("X-Forwarded-For", xff)
		}
		if proto != "" {
			req.Header.Set("X-Forwarded-Proto", proto)
		}
		h.ServeHTTP(httptest.NewRecorder(), req)
	}

	call("192.168.178.2:5000", "203.0.113.7", "https")
	if gotIP != "192.168.178.2" || gotHTTPS {
		t.Fatalf("without trusted proxies: ip %s https %v", gotIP, gotHTTPS)
	}
	if err := e.settings.Set(context.Background(), SettingTrustedProxies, []string{"192.168.178.0/24"}); err != nil {
		t.Fatal(err)
	}
	call("192.168.178.2:5000", "203.0.113.7", "https")
	if gotIP != "203.0.113.7" || !gotHTTPS {
		t.Fatalf("from trusted proxy: ip %s https %v", gotIP, gotHTTPS)
	}
	// The rightmost address not belonging to a trusted proxy wins; what the
	// client wrote itself (leftmost) is ignored.
	call("192.168.178.2:5000", "6.6.6.6, 203.0.113.7, 192.168.178.3", "")
	if gotIP != "203.0.113.7" {
		t.Fatalf("chain: ip %s", gotIP)
	}
	// Garbage in X-Forwarded-For falls back to the proxy address.
	call("192.168.178.2:5000", "not-an-ip", "")
	if gotIP != "192.168.178.2" {
		t.Fatalf("garbage: ip %s", gotIP)
	}
	// An untrusted peer cannot claim anything.
	call("10.0.0.9:5000", "203.0.113.7", "https")
	if gotIP != "10.0.0.9" || gotHTTPS {
		t.Fatalf("untrusted peer: ip %s https %v", gotIP, gotHTTPS)
	}
}

func TestPostWithForeignOriginRejected(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("anna", pw, false)
	b := e.browser()
	b.login("anna", pw)

	b.origin = "https://evil.example"
	r := b.do("PATCH", "/api/v1/me", map[string]string{"display_name": "pwned"})
	if r.status != http.StatusForbidden || r.errCode() != "forbidden" {
		t.Fatalf("foreign origin: %d %s", r.status, r.raw)
	}
	// Login itself is protected (login CSRF).
	if r := b.do("POST", "/api/v1/auth/login", map[string]string{"username": "anna", "password": pw}); r.status != 403 {
		t.Fatalf("foreign origin login: %d", r.status)
	}
	b.origin = "null"
	if r := b.do("PATCH", "/api/v1/me", map[string]string{"display_name": "pwned"}); r.status != 403 {
		t.Fatalf("null origin: %d", r.status)
	}
	// A cookie session without Origin on an unsafe method is refused.
	b.origin = ""
	if r := b.do("PATCH", "/api/v1/me", map[string]string{"display_name": "pwned"}); r.status != 403 {
		t.Fatalf("no origin: %d %s", r.status, r.raw)
	}
	// GET needs no Origin.
	if r := b.do("GET", "/api/v1/me", nil); r.status != 200 || r.body["display_name"] != "anna" {
		t.Fatalf("GET: %d %s", r.status, r.raw)
	}
	// WebSocket upgrades are checked although they are GETs.
	b.origin = ""
	r = b.do("GET", "/api/v1/ws", nil, "Origin", "https://evil.example", "Connection", "Upgrade", "Upgrade", "websocket")
	if r.status != 403 {
		t.Fatalf("foreign websocket upgrade: %d %s", r.status, r.raw)
	}
	r = b.do("GET", "/api/v1/ws", nil, "Connection", "Upgrade", "Upgrade", "websocket")
	if r.status != 403 {
		t.Fatalf("websocket upgrade without origin: %d %s", r.status, r.raw)
	}
	// allowed_origins admits another origin (e.g. the name behind a proxy).
	if err := e.settings.Set(context.Background(), SettingAllowedOrigins, []string{"https://home.example.org"}); err != nil {
		t.Fatal(err)
	}
	b.origin = "https://home.example.org"
	if r := b.do("PATCH", "/api/v1/me", map[string]string{"display_name": "Anna"}); r.status != 200 {
		t.Fatalf("allowed origin: %d %s", r.status, r.raw)
	}
	b.origin = "https://HOME.example.org/"
	if r := b.do("PATCH", "/api/v1/me", map[string]string{"display_name": "Anna"}); r.status != 200 {
		t.Fatalf("allowed origin, other spelling: %d %s", r.status, r.raw)
	}
}

func TestSecurityHeaders(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	r := e.browser().do("GET", "/api/v1/auth/state", nil)
	csp := r.header.Get("Content-Security-Policy")
	if !strings.HasPrefix(csp, "default-src 'self'; img-src 'self' data: blob:;") || !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Fatalf("CSP %q", csp)
	}
	// fetch and the WebSocket go to the core only (explicit, not just via default-src).
	if got := cspDirective(csp, "connect-src"); got != "connect-src 'self'" {
		t.Fatalf("connect-src directive %q in CSP %q", got, csp)
	}
	for k, want := range map[string]string{
		"X-Content-Type-Options": "nosniff",
		"Referrer-Policy":        "same-origin",
		"X-Frame-Options":        "DENY",
		"Content-Type":           "application/json; charset=utf-8",
		"Cache-Control":          "no-store",
	} {
		if got := r.header.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	// Plugin UI files are no pages, but a sandbox frame could navigate
	// itself there: they must not be framed either (spec 10.2).
	headersOf := func(path string) http.Header {
		req := httptest.NewRequest("GET", path, nil)
		rec := httptest.NewRecorder()
		securityHeaders(nil)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).ServeHTTP(rec, req)
		return rec.Header()
	}
	h := headersOf("/api/v1/plugins/sim/assets/ui/control.js")
	if h.Get("X-Frame-Options") != "DENY" || cspDirective(h.Get("Content-Security-Policy"), "frame-ancestors") != "frame-ancestors 'none'" {
		t.Fatalf("plugin asset headers %v", h)
	}
	if h.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("nosniff missing on plugin asset")
	}
	// Under /sandbox/ (and only there, by both spellings of the path) the
	// platform may frame the response.
	h = headersOf("/sandbox/tok/frame.html")
	if h.Get("X-Frame-Options") != "" || h.Get("Content-Security-Policy") != sandboxFallbackCSP ||
		h.Get("Access-Control-Allow-Origin") != "null" || h.Get("Referrer-Policy") != "no-referrer" || h.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("sandbox headers %v", h)
	}
	for _, p := range []string{"/sandbox%2Ftok/frame.html", "/sandboxx/", "/x/sandbox/tok"} {
		if h := headersOf(p); h.Get("X-Frame-Options") != "DENY" {
			t.Fatalf("%s: headers %v", p, h)
		}
	}
}

func TestOriginSchemeAndPort(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		origin, host string
		https        bool
		allowed      []string
		want         bool
	}{
		{"http://127.0.0.1:8080", "127.0.0.1:8080", false, nil, true},
		{"http://127.0.0.1:9090", "127.0.0.1:8080", false, nil, false},      // other port
		{"http://127.0.0.1", "127.0.0.1:8080", false, nil, false},           // 80 vs 8080
		{"http://home.example:80", "home.example", false, nil, true},        // default port spelled out
		{"https://home.example", "home.example", true, nil, true},           // 443 both
		{"https://home.example:443", "home.example:443", true, nil, true},   // explicit default ports
		{"http://home.example", "home.example", true, nil, false},           // downgrade on an HTTPS request
		{"http://home.example:8443", "home.example:8443", true, nil, false}, // same port, http origin, HTTPS request
		{"https://home.example", "home.example", false, nil, false},         // 443 vs 80
		{"https://HOME.example", "home.EXAMPLE", true, nil, true},           // case
		{"https://home.example.org", "10.0.0.2:8080", true, []string{"https://home.example.org"}, true},
		{"http://home.example.org", "10.0.0.2:8080", true, []string{"http://home.example.org"}, false}, // listed, but downgrade
		{"https://home.example.org:8443", "10.0.0.2:8080", true, []string{"https://home.example.org"}, false},
		{"null", "home.example", false, nil, false},
	} {
		if got := originAllowed(tc.origin, tc.host, tc.https, tc.allowed); got != tc.want {
			t.Errorf("origin %s host %s https %v allowed %v: %v, want %v", tc.origin, tc.host, tc.https, tc.allowed, got, tc.want)
		}
	}
	e := newEnv(t)
	e.user("anna", pw, false)
	b := e.browser()
	b.origin = "http://127.0.0.1:1"
	if r := b.do("POST", "/api/v1/auth/login", map[string]string{"username": "anna", "password": pw}); r.status != 403 {
		t.Fatalf("origin with another port: %d %s", r.status, r.raw)
	}
	b.origin = strings.Replace(e.srv.URL, "http://", "https://", 1)
	if r := b.do("POST", "/api/v1/auth/login", map[string]string{"username": "anna", "password": pw}); r.status != 403 {
		t.Fatalf("https origin on a plain HTTP request: %d %s", r.status, r.raw)
	}
}

// cspDirective returns the directive named name of a CSP ("" if absent).
func cspDirective(csp, name string) string {
	for _, d := range strings.Split(csp, ";") {
		d = strings.TrimSpace(d)
		if d == name || strings.HasPrefix(d, name+" ") {
			return d
		}
	}
	return ""
}
