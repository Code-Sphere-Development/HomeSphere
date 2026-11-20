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
	e, _ := newEnv(t)
	var gotIP string
	var gotHTTPS bool
	h := realIP(e.settings)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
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
	e, _ := newEnv(t)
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
	e, _ := newEnv(t)
	r := e.browser().do("GET", "/api/v1/auth/state", nil)
	csp := r.header.Get("Content-Security-Policy")
	if !strings.HasPrefix(csp, "default-src 'self'; img-src 'self' data: blob:;") || !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Fatalf("CSP %q", csp)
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
	// Plugin UI files are not core pages: no frame options.
	req := httptest.NewRequest("GET", "/api/v1/plugins/sim/assets/ui/control.js", nil)
	rec := httptest.NewRecorder()
	securityHeaders(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).ServeHTTP(rec, req)
	if rec.Header().Get("X-Frame-Options") != "" || strings.Contains(rec.Header().Get("Content-Security-Policy"), "frame-ancestors") {
		t.Fatalf("plugin asset headers %v", rec.Header())
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("nosniff missing on plugin asset")
	}
}
