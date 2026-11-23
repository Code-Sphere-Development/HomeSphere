package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"smarthome/internal/apps"
	"smarthome/internal/events"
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
// duplicates are also expired as Domain cookies of every dotted suffix of
// its host (a trailing dot dropped), for the first four path prefixes.
func TestConflictClearsPlatformDomains(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	apps.RegisterSettings(e.settings)
	if err := e.settings.Set(context.Background(), apps.SettingPlatformURL, "https://a.home.example.org."); err != nil {
		t.Fatal(err)
	}
	resp, _ := rawDo(t, e, "GET", "", "/api/v1/me", "Cookie", sessionCookie+"=a; "+sessionCookie+"=b")
	domains := map[string]map[string]bool{}
	for _, c := range resp.Cookies() {
		if c.Name == sessionCookie && c.MaxAge < 0 {
			if domains[c.Domain] == nil {
				domains[c.Domain] = map[string]bool{}
			}
			domains[c.Domain][c.Path] = true
		}
	}
	for _, d := range []string{"", "a.home.example.org", "home.example.org", "example.org"} {
		if !domains[d]["/api"] {
			t.Fatalf("domain %q not cleared: %v", d, resp.Header.Values("Set-Cookie"))
		}
	}
	if len(domains) != 4 || len(domains["example.org"]) != 4 || !domains[""]["/api/v1/me"] || domains["example.org"]["/api/v1/me"] {
		t.Fatalf("domains %v", domains)
	}
}

// TestCookieConflictAuditRateLimited: one audit row per client and minute.
func TestCookieConflictAuditRateLimited(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	count := func() int {
		n := 0
		for _, en := range e.auditEntries() {
			if en.Action == "auth.cookie_conflict" {
				n++
			}
		}
		return n
	}
	for range 3 {
		rawDo(t, e, "GET", "", "/api/v1/me", "Cookie", sessionCookie+"=a; "+sessionCookie+"=b")
	}
	if n := count(); n != 1 {
		t.Fatalf("audit rows %d, want 1", n)
	}
	e.rateClock.add(61 * time.Second)
	rawDo(t, e, "GET", "", "/api/v1/me", "Cookie", sessionCookie+"=a; "+sessionCookie+"=b")
	if n := count(); n != 2 {
		t.Fatalf("audit rows after a minute %d, want 2", n)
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
	e.requireAdmin2FA(true)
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

const (
	appsPath      = "/api/v1/apps"
	adminAppsPath = "/api/v1/admin/apps"
)

// newApp creates an external app as an admin and returns its ID.
func newApp(t *testing.T, admin *browser, name string, extra map[string]any) string {
	t.Helper()
	body := map[string]any{"name": name, "upstream_url": "http://127.0.0.1:9"}
	for k, v := range extra {
		body[k] = v
	}
	r := admin.do("POST", adminAppsPath, body)
	if r.status != 201 {
		t.Fatalf("create %q: %d %s", name, r.status, r.raw)
	}
	return r.body["id"].(string)
}

func allowApp(t *testing.T, admin *browser, appID string, userIDs ...string) {
	t.Helper()
	var list []map[string]any
	for _, u := range userIDs {
		list = append(list, map[string]any{"user_id": u, "allowed": true})
	}
	if r := admin.do("PUT", adminAppsPath+"/"+appID+"/access", list); r.status != 200 {
		t.Fatalf("access: %d %s", r.status, r.raw)
	}
}

func TestListAppsFiltersByAccess(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	anna, annaID := e.signedIn("anna", false)
	bob, bobID := e.signedIn("bob", false)
	a := newApp(t, admin, "Alpha", nil)
	newApp(t, admin, "Beta", nil)
	allowApp(t, admin, a, annaID, bobID)

	r := admin.do("GET", appsPath, nil)
	if got := listOf(r, "apps"); r.status != 200 || len(got) != 2 {
		t.Fatalf("admin: %d %s", r.status, r.raw)
	}
	r = anna.do("GET", appsPath, nil)
	got := listOf(r, "apps")
	if len(got) != 1 || got[0]["id"] != a || got[0]["name"] != "Alpha" || got[0]["open_mode"] != "frame" {
		t.Fatalf("anna: %d %s", r.status, r.raw)
	}
	keys := map[string]bool{}
	for k := range got[0] {
		keys[k] = true
	}
	for _, k := range []string{"id", "slug", "name", "icon", "open_mode", "status"} {
		delete(keys, k)
	}
	if len(keys) != 0 || got[0]["slug"] != "alpha" || got[0]["status"] == "" {
		t.Fatalf("fields: %s", r.raw)
	}

	// A disabled user sees none (the session is gone or the list empty).
	u, err := e.ids.GetUser(context.Background(), bobID)
	if err != nil {
		t.Fatal(err)
	}
	u.Disabled = true
	if err := e.ids.UpdateUser(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	if r := bob.do("GET", appsPath, nil); len(listOf(r, "apps")) != 0 {
		t.Fatalf("disabled: %d %s", r.status, r.raw)
	}
}

func TestLaunchWithoutRight404(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	anna, _ := e.signedIn("anna", false)
	id := newApp(t, admin, "Alpha", nil)
	hidden := anna.do("POST", appsPath+"/"+id+"/launch", map[string]string{})
	missing := anna.do("POST", appsPath+"/gibt-es-nicht/launch", map[string]string{})
	if hidden.status != 404 || missing.status != 404 || string(hidden.raw) != string(missing.raw) {
		t.Fatalf("no existence leak: %d %s vs %d %s", hidden.status, hidden.raw, missing.status, missing.raw)
	}
}

func TestLaunchReturnsTicketURL(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	id := newApp(t, admin, "Alpha", map[string]any{"port": 8123})
	r := admin.do("POST", appsPath+"/"+id+"/launch", map[string]string{"next": "/a b?x=1&y=2"})
	if r.status != 200 {
		t.Fatalf("launch: %d %s", r.status, r.raw)
	}
	raw, _ := r.body["url"].(string)
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	host, _, _ := net.SplitHostPort(strings.TrimPrefix(e.srv.URL, "http://"))
	if u.Scheme != "http" || u.Host != net.JoinHostPort(host, "8123") || u.Path != "/__smarthome/enter" {
		t.Fatalf("url: %s", raw)
	}
	if u.Query().Get("next") != "/a b?x=1&y=2" || u.Query().Get("ticket") == "" {
		t.Fatalf("query: %s", raw)
	}
	// The launch origin is one the core page may frame.
	req := httptest.NewRequest("GET", "/", nil)
	req.Host = strings.TrimPrefix(e.srv.URL, "http://")
	a, err := e.appSvc.Store.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	origin, err := e.appSvc.Manager.AppOrigin(a, req)
	if err != nil || !strings.HasPrefix(raw, origin+"/") || !slices.Contains(e.appSvc.Manager.FrameOrigins(req), origin) {
		t.Fatalf("origin %q (%v) not in %v", origin, err, e.appSvc.Manager.FrameOrigins(req))
	}
	// An unsafe next falls back to "/".
	r = admin.do("POST", appsPath+"/"+id+"/launch", map[string]string{"next": "//evil.example"})
	u, _ = url.Parse(r.body["url"].(string))
	if r.status != 200 || u.Query().Get("next") != "/" {
		t.Fatalf("unsafe next: %d %s", r.status, r.raw)
	}
	// No body at all is fine too.
	if r := admin.do("POST", appsPath+"/"+id+"/launch", nil); r.status != 200 {
		t.Fatalf("no body: %d %s", r.status, r.raw)
	}
}

func TestLaunchHostnameModeOrigin(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	if err := e.settings.Set(context.Background(), apps.SettingPlatformURL, "https://home.example.org"); err != nil {
		t.Fatal(err)
	}
	id := newApp(t, admin, "Alpha", map[string]any{"hostname": "alpha.example.org"})
	r := admin.do("POST", appsPath+"/"+id+"/launch", map[string]string{})
	if raw, _ := r.body["url"].(string); r.status != 200 || !strings.HasPrefix(raw, "https://alpha.example.org/__smarthome/enter?ticket=") {
		t.Fatalf("launch: %d %s", r.status, r.raw)
	}
}

func TestLaunchRequiresCookieSession(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	u := e.user("anna", pw, false)
	id := newApp(t, admin, "Alpha", nil)
	allowApp(t, admin, id, u.ID)
	token, _, err := e.ids.CreateToken(context.Background(), u.ID, "Skript", json.RawMessage(`{}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	api := e.browser()
	api.origin = ""
	if r := api.do("POST", appsPath+"/"+id+"/launch", map[string]string{}, "Authorization", "Bearer "+token); r.status != 403 {
		t.Fatalf("token launch: %d %s", r.status, r.raw)
	}
	if r := e.browser().do("POST", appsPath+"/"+id+"/launch", map[string]string{}); r.status != 401 {
		t.Fatalf("anonymous launch: %d %s", r.status, r.raw)
	}
}

func TestAdminAppsNonAdmin403(t *testing.T) {
	e := newEnv(t)
	anna, _ := e.signedIn("anna", false)
	for _, c := range []struct{ method, path string }{
		{"GET", adminAppsPath}, {"POST", adminAppsPath}, {"GET", adminAppsPath + "/x"}, {"PATCH", adminAppsPath + "/x"},
		{"DELETE", adminAppsPath + "/x"}, {"GET", adminAppsPath + "/x/access"}, {"PUT", adminAppsPath + "/x/access"},
		{"PUT", adminAppsPath + "/order"},
	} {
		if r := anna.do(c.method, c.path, map[string]any{}); r.status != 403 {
			t.Fatalf("%s %s: %d %s", c.method, c.path, r.status, r.raw)
		}
	}
}

func TestAdminCreateValidation(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	for field, body := range map[string]map[string]any{
		"name":         {"name": "", "upstream_url": "http://h"},
		"upstream_url": {"name": "x", "upstream_url": "ftp://h"},
		"open_mode":    {"name": "x", "upstream_url": "http://h", "open_mode": "popup"},
		"port":         {"name": "x", "upstream_url": "http://h", "port": 22},
		"hostname":     {"name": "x", "upstream_url": "http://h", "hostname": "no.platform.url"},
	} {
		r := admin.do("POST", adminAppsPath, body)
		msg, _ := r.body["error"].(map[string]any)["message"].(string)
		if r.status != 400 || r.errCode() != "invalid_input" || !strings.Contains(msg, field) {
			t.Fatalf("%s: %d %s", field, r.status, r.raw)
		}
	}
	if r := admin.do("POST", adminAppsPath, map[string]any{"name": "x", "upstream_url": "http://h", "kind": "installed"}); r.status != 400 {
		t.Fatalf("unknown field kind: %d %s", r.status, r.raw)
	}
	// Defaults and the admin shape.
	r := admin.do("POST", adminAppsPath, map[string]any{"name": "Grafana", "upstream_url": "http://127.0.0.1:3000"})
	if r.status != 201 || r.body["slug"] != "grafana" || r.body["kind"] != "external" || r.body["open_mode"] != "frame" ||
		r.body["port"] != float64(8100) || r.body["origin"] == "" || r.body["port_busy"] != false || r.body["status"] == "" {
		t.Fatalf("created: %d %s", r.status, r.raw)
	}
	id := r.body["id"].(string)
	if r := admin.do("PATCH", adminAppsPath+"/"+id, map[string]any{"upstream_url": "nope"}); r.status != 400 ||
		!strings.Contains(string(r.raw), "upstream_url") {
		t.Fatalf("patch invalid: %d %s", r.status, r.raw)
	}
	r = admin.do("PATCH", adminAppsPath+"/"+id, map[string]any{"name": "Grafana 2", "open_mode": "tab"})
	if r.status != 200 || r.body["name"] != "Grafana 2" || r.body["open_mode"] != "tab" {
		t.Fatalf("patch: %d %s", r.status, r.raw)
	}
	if r := admin.do("GET", adminAppsPath+"/"+id, nil); r.status != 200 || r.body["id"] != id {
		t.Fatalf("get: %d %s", r.status, r.raw)
	}
	if r := admin.do("GET", adminAppsPath+"/nope", nil); r.status != 404 {
		t.Fatalf("get unknown: %d", r.status)
	}
	if r := admin.do("GET", adminAppsPath, nil); r.status != 200 || len(listOf(r, "apps")) != 1 {
		t.Fatalf("list: %d %s", r.status, r.raw)
	}
	if r := admin.do("DELETE", adminAppsPath+"/"+id, nil); r.status != 204 {
		t.Fatalf("delete: %d %s", r.status, r.raw)
	}
	if r := admin.do("DELETE", adminAppsPath+"/"+id, nil); r.status != 404 {
		t.Fatalf("delete again: %d", r.status)
	}
}

func TestAdminConflict409(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	newApp(t, admin, "Alpha", map[string]any{"port": 8150})
	r := admin.do("POST", adminAppsPath, map[string]any{"name": "Beta", "upstream_url": "http://h", "port": 8150})
	if r.status != 409 || r.errCode() != "conflict" {
		t.Fatalf("duplicate port: %d %s", r.status, r.raw)
	}
}

func TestDeleteInstalled409(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	a, err := e.appSvc.Store.Create(context.Background(), apps.NewApp{Name: "HA", UpstreamURL: "http://h", Kind: apps.KindInstalled, CatalogID: "ha"})
	if err != nil {
		t.Fatal(err)
	}
	r := admin.do("DELETE", adminAppsPath+"/"+a.ID, nil)
	if r.status != 409 || r.errCode() != "app_installed" {
		t.Fatalf("delete installed: %d %s", r.status, r.raw)
	}
	if _, err := e.appSvc.Store.Get(context.Background(), a.ID); err != nil {
		t.Fatal(err)
	}
}

func TestOrder(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	a := newApp(t, admin, "Alpha", nil)
	b := newApp(t, admin, "Beta", nil)
	if r := admin.do("PUT", adminAppsPath+"/order", map[string]any{"ids": []string{a}}); r.status != 400 {
		t.Fatalf("partial order: %d %s", r.status, r.raw)
	}
	if r := admin.do("PUT", adminAppsPath+"/order", map[string]any{"ids": []string{b, a}}); r.status != 204 {
		t.Fatalf("order: %d %s", r.status, r.raw)
	}
	var ids []string
	for _, it := range listOf(admin.do("GET", adminAppsPath, nil), "apps") {
		ids = append(ids, it["id"].(string))
	}
	if !slices.Equal(ids, []string{b, a}) {
		t.Fatalf("order after: %v", ids)
	}
	var ids2 []string
	for _, it := range listOf(admin.do("GET", appsPath, nil), "apps") {
		ids2 = append(ids2, it["id"].(string))
	}
	if !slices.Equal(ids2, []string{b, a}) || !e.hasAudit("app.order", "") {
		t.Fatalf("user list order: %v", ids2)
	}
}

func TestAccessPutAudited(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	_, annaID := e.signedIn("anna", false)
	id := newApp(t, admin, "Alpha", nil)
	allowApp(t, admin, id, annaID)
	r := admin.do("GET", adminAppsPath+"/"+id+"/access", nil)
	acc := listOf(r, "access")
	if r.status != 200 || len(acc) != 1 || acc[0]["user_id"] != annaID || acc[0]["allowed"] != true {
		t.Fatalf("get access: %d %s", r.status, r.raw)
	}
	if r := admin.do("PUT", adminAppsPath+"/"+id+"/access", []map[string]any{{"user_id": "nope", "allowed": true}}); r.status != 400 {
		t.Fatalf("unknown user: %d %s", r.status, r.raw)
	}
	if r := admin.do("PUT", adminAppsPath+"/nope/access", []map[string]any{}); r.status != 404 {
		t.Fatalf("unknown app: %d %s", r.status, r.raw)
	}
	for _, act := range []string{"app.create", "app.access"} {
		if !e.hasAudit(act, "") {
			t.Fatalf("audit %s missing", act)
		}
	}
	for _, en := range e.auditEntries() {
		if en.Action == "app.access" && (en.TargetKind != "app" || en.TargetID != id) {
			t.Fatalf("audit target: %+v", en)
		}
	}
}

// TestAppStatusDownWhenPortBusy: an app whose port could not be bound is
// down for its users, whatever the upstream check says.
func TestAppStatusDownWhenPortBusy(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	e.appSvc.Manager.Listen = func(string, string) (net.Listener, error) { return nil, errors.New("address in use") }
	id := newApp(t, admin, "Alpha", nil)
	for _, it := range listOf(admin.do("GET", appsPath, nil), "apps") {
		if it["id"] == id && it["status"] != "down" {
			t.Fatalf("status %v, want down", it["status"])
		}
	}
}

// TestReloadSurvivesCancelledRequest: the listeners follow a change even
// when the client hung up right after it was stored.
func TestReloadSurvivesCancelledRequest(t *testing.T) {
	e := newEnv(t)
	if _, err := e.appSvc.Store.Create(context.Background(), apps.NewApp{Name: "Alpha", UpstreamURL: "http://h"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	e.handler.s.reloadApps(ctx, e.appSvc)
	r := httptest.NewRequest("GET", "/", nil)
	r.Host = "home.local"
	if got := e.appSvc.Manager.FrameOrigins(r); len(got) != 1 {
		t.Fatalf("frame origins after reload %v", got)
	}
}

// TestAppChangesAnnounced: every change of the app list or its access is
// put on the bus, and open WebSockets pass it on as apps_changed.
func TestAppChangesAnnounced(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	sub := e.bus.SubscribeWithStats(16, events.KindAppsChanged)
	defer sub.Cancel()
	expect := func(what string) {
		t.Helper()
		select {
		case <-sub.C:
		case <-time.After(2 * time.Second):
			t.Fatalf("%s: no apps_changed event", what)
		}
	}
	ws := admin.ws()
	ws.subscribe(1) // the ack proves the connection listens on the bus
	a := newApp(t, admin, "Alpha", nil)
	expect("create")
	ws.expect("apps_changed")
	if r := admin.do("PATCH", adminAppsPath+"/"+a, map[string]any{"name": "Beta"}); r.status != 200 {
		t.Fatalf("patch: %d %s", r.status, r.raw)
	}
	expect("update")
	allowApp(t, admin, a)
	expect("access")
	if r := admin.do("PUT", adminAppsPath+"/order", map[string]any{"ids": []string{a}}); r.status != 204 {
		t.Fatalf("order: %d %s", r.status, r.raw)
	}
	expect("order")
	if r := admin.do("DELETE", adminAppsPath+"/"+a, nil); r.status != 204 {
		t.Fatalf("delete: %d %s", r.status, r.raw)
	}
	expect("delete")
}

// TestPlatformURLRefusedForAppHost: apps.platform_url must not name the
// host of a hostname app.
func TestPlatformURLRefusedForAppHost(t *testing.T) {
	e := newEnv(t)
	apps.RegisterSettings(e.settings)
	admin, _ := e.signedIn("admin", true)
	if r := admin.do("PATCH", "/api/v1/admin/settings", map[string]any{apps.SettingPlatformURL: "https://home.example.org/"}); r.status != 200 {
		t.Fatalf("set platform url: %d %s", r.status, r.raw)
	}
	newApp(t, admin, "Grafana", map[string]any{"hostname": "grafana.example.org"})
	if r := admin.do("PATCH", "/api/v1/admin/settings", map[string]any{apps.SettingPlatformURL: "https://Grafana.example.org"}); r.status != 400 {
		t.Fatalf("platform url on an app host: %d %s", r.status, r.raw)
	}
	if v, _ := e.settings.GetString(context.Background(), apps.SettingPlatformURL); v != "https://home.example.org/" {
		t.Fatalf("setting changed to %q", v)
	}
}
