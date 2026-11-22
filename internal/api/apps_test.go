package api

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"smarthome/internal/apps"
)

// fakeApps routes one app hostname and reports fixed frame origins.
type fakeApps struct {
	host    string
	origins []string
	handler http.Handler
}

func (f *fakeApps) HostHandler(host string) (http.Handler, bool) {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if f.host != "" && strings.EqualFold(host, f.host) {
		return f.handler, true
	}
	return nil, false
}

func (f *fakeApps) FrameOrigins(*http.Request) []string { return f.origins }

// rawDo sends a request with the given Host and headers, without a cookie
// jar, and returns the response with its body read.
func rawDo(t *testing.T, e *env, method, host, path string, hdr ...string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(method, e.srv.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if host != "" {
		req.Host = host
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Add(hdr[i], hdr[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func TestHostRouting(t *testing.T) {
	t.Parallel()
	var sawClientIP atomic.Value
	apps := &fakeApps{host: "kuma.example.org", handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawClientIP.Store(ClientIP(r.Context()))
		_, _ = io.WriteString(w, "app:"+r.Method)
	})}
	e := newEnv(t, func(d *Deps) { d.Apps = apps })

	for _, host := range []string{"kuma.example.org", "KUMA.example.org:8080"} {
		resp, body := rawDo(t, e, "GET", host, "/api/v1/ping")
		if body != "app:GET" {
			t.Fatalf("Host %q: %d %q", host, resp.StatusCode, body)
		}
		// realIP ran; the core's own headers did not (the proxy sets its
		// own frame-ancestors).
		if ip, _ := sawClientIP.Load().(string); ip != "127.0.0.1" {
			t.Fatalf("realIP not applied: %q", ip)
		}
		if resp.Header.Get("X-Frame-Options") != "" || resp.Header.Get("Content-Security-Policy") != "" {
			t.Fatalf("core security headers on an app response: %v", resp.Header)
		}
	}
	// The core's Origin check does not apply to the app origin (the proxy
	// has its own).
	if _, body := rawDo(t, e, "POST", "kuma.example.org", "/x"); body != "app:POST" {
		t.Fatalf("POST to app host: %q", body)
	}
	// The platform host serves the platform: API and SPA.
	resp, body := rawDo(t, e, "GET", "", "/api/v1/ping")
	if resp.StatusCode != 200 || !strings.Contains(body, `"ok":true`) {
		t.Fatalf("platform API: %d %q", resp.StatusCode, body)
	}
	resp, body = rawDo(t, e, "GET", "", "/")
	if resp.StatusCode != 200 || strings.HasPrefix(body, "app:") || resp.Header.Get("X-Frame-Options") != "DENY" {
		t.Fatalf("platform SPA: %d %q", resp.StatusCode, body)
	}
}

func TestFrameSrcContainsAppOrigins(t *testing.T) {
	t.Parallel()
	apps := &fakeApps{origins: []string{"http://127.0.0.1:8100", "https://kuma.example.org", "http://x; script-src *"}}
	e := newEnv(t, func(d *Deps) { d.Apps = apps })
	r := e.browser().do("GET", "/api/v1/auth/state", nil)
	csp := r.header.Get("Content-Security-Policy")
	if got := cspDirective(csp, "frame-src"); got != "frame-src 'self' http://127.0.0.1:8100 https://kuma.example.org" {
		t.Fatalf("frame-src %q in %q", got, csp)
	}
	if cspDirective(csp, "frame-ancestors") != "frame-ancestors 'none'" || cspDirective(csp, "script-src") != "" {
		t.Fatalf("CSP %q", csp)
	}
	// Without apps the platform frames only itself.
	e2 := newEnv(t)
	csp = e2.browser().do("GET", "/api/v1/auth/state", nil).header.Get("Content-Security-Policy")
	if got := cspDirective(csp, "frame-src"); got != "frame-src 'self'" {
		t.Fatalf("frame-src without apps %q", got)
	}
}

func TestDuplicateSessionCookieSignsOut(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("anna", pw, false)
	token := cookie(e.browser().login("anna", pw), sessionCookie).Value

	resp, body := rawDo(t, e, "GET", "", "/api/v1/me", "Cookie", sessionCookie+"=planted; "+sessionCookie+"="+token)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("two session cookies: %d %s", resp.StatusCode, body)
	}
	// Expired for every path the browser may have sent a duplicate with.
	cleared := map[string]bool{}
	for _, c := range resp.Cookies() {
		if c.Name == sessionCookie && c.MaxAge < 0 && c.Domain == "" {
			cleared[c.Path] = true
		}
	}
	for _, p := range []string{"/", "/api", "/api/", "/api/v1", "/api/v1/", "/api/v1/me"} {
		if !cleared[p] {
			t.Fatalf("session cookie not cleared for %s: %v", p, resp.Header.Values("Set-Cookie"))
		}
	}
	entries := e.auditEntries()
	if len(entries) == 0 || entries[0].Action != "auth.cookie_conflict" || !entries[0].SecurityRelevant {
		t.Fatalf("audit %+v", entries)
	}
	// The real session is not ended: alone, the cookie still works.
	if resp, body := rawDo(t, e, "GET", "", "/api/v1/me", "Cookie", sessionCookie+"="+token); resp.StatusCode != 200 {
		t.Fatalf("single cookie afterwards: %d %s", resp.StatusCode, body)
	}
}

func TestCookiePathPrefixes(t *testing.T) {
	t.Parallel()
	got := strings.Join(cookiePathPrefixes("/api/v1/me"), " ")
	if got != "/ /api /api/ /api/v1 /api/v1/ /api/v1/me" {
		t.Fatalf("prefixes %q", got)
	}
	if got := strings.Join(cookiePathPrefixes("/"), " "); got != "/" {
		t.Fatalf("root %q", got)
	}
	if got := strings.Join(cookiePathPrefixes("/a;b/c"), " "); got != "/" {
		t.Fatalf("invalid byte %q", got)
	}
	if n := len(cookiePathPrefixes(strings.Repeat("/x", 100))); n != maxConflictPaths {
		t.Fatalf("not capped: %d", n)
	}
}

// TestPlantedPathCookieCleared: a duplicate planted with Path=/api is
// expired by the conflict, so signing in again works (no lasting lockout).
func TestPlantedPathCookieCleared(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("anna", pw, false)
	b := e.browser()
	u, _ := url.Parse(e.srv.URL + "/api/v1/me")
	b.client.Jar.SetCookies(u, []*http.Cookie{{Name: sessionCookie, Value: "planted", Path: "/api"}})
	b.login("anna", pw)
	if r := b.do("GET", "/api/v1/me", nil); r.status != http.StatusUnauthorized {
		t.Fatalf("with planted duplicate: %d %s", r.status, r.raw)
	}
	b.login("anna", pw)
	if r := b.do("GET", "/api/v1/me", nil); r.status != 200 {
		t.Fatalf("after signing in again: %d %s", r.status, r.raw)
	}
}

// TestConflictClearsPlatformDomains: with apps.platform_url set, the
// duplicates are also expired as Domain cookies of its host and parent.
func TestConflictClearsPlatformDomains(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	apps.RegisterSettings(e.settings)
	if err := e.settings.Set(context.Background(), apps.SettingPlatformURL, "https://home.example.org"); err != nil {
		t.Fatal(err)
	}
	resp, _ := rawDo(t, e, "GET", "", "/api/v1/me", "Cookie", sessionCookie+"=a; "+sessionCookie+"=b")
	domains := map[string]bool{}
	for _, c := range resp.Cookies() {
		if c.Name == sessionCookie && c.MaxAge < 0 && c.Path == "/api" {
			domains[c.Domain] = true
		}
	}
	if !domains[""] || !domains["home.example.org"] || !domains["example.org"] || len(domains) != 3 {
		t.Fatalf("domains %v: %v", domains, resp.Header.Values("Set-Cookie"))
	}
}

func TestAppOriginCannotPostToPlatform(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("anna", pw, false)
	b := e.browser()
	b.login("anna", pw)
	host, _, _ := net.SplitHostPort(strings.TrimPrefix(e.srv.URL, "http://"))
	appOrigin := "http://" + host + ":8100"

	b.origin = appOrigin
	if r := b.do("PATCH", "/api/v1/me", map[string]string{"display_name": "pwned"}); r.status != http.StatusForbidden {
		t.Fatalf("POST from app origin: %d %s", r.status, r.raw)
	}
	if r := b.do("POST", "/api/v1/auth/logout", nil); r.status != http.StatusForbidden {
		t.Fatalf("logout from app origin: %d %s", r.status, r.raw)
	}
	r := b.do("GET", "/api/v1/me", nil, "Origin", appOrigin)
	if r.status != 200 {
		t.Fatalf("GET: %d", r.status)
	}
	for k := range r.header {
		if strings.HasPrefix(strings.ToLower(k), "access-control-allow-") {
			t.Fatalf("CORS header %s on a platform response", k)
		}
	}
}

func TestAppSessions(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	u := e.user("anna", pw, false)
	token := cookie(e.browser().login("anna", pw), sessionCookie).Value
	checker := NewAppSessions(e.ids, e.settings)
	ctx := context.Background()

	sub, ok := checker.Subject(ctx, token)
	if !ok || sub.UserID != u.ID || sub.IsAdmin || sub.Disabled {
		t.Fatalf("valid session: %+v %v", sub, ok)
	}
	if _, ok := checker.Subject(ctx, "nope"); ok {
		t.Fatal("unknown token accepted")
	}
	if _, ok := checker.Subject(ctx, ""); ok {
		t.Fatal("empty token accepted")
	}
	// Sessions mfaGate holds back are refused: second factor pending ...
	bob := e.user("bob", pw, false)
	e.enrollDirect(bob.ID, time.Now())
	pending := cookie(e.browser().login("bob", pw), sessionCookie).Value
	if _, ok := checker.Subject(ctx, pending); ok {
		t.Fatal("MFA-pending session accepted")
	}
	// ... or two-factor authentication still to be set up (admins).
	e.user("root", pw, true)
	enroll := cookie(e.browser().login("root", pw), sessionCookie).Value
	if _, ok := checker.Subject(ctx, enroll); ok {
		t.Fatal("enrollment-required session accepted")
	}

	u.Disabled = true
	if err := e.ids.UpdateUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	if _, ok := checker.Subject(ctx, token); ok {
		t.Fatal("disabled user accepted")
	}
}
