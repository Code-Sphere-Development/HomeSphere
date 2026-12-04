package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"smarthome/internal/identity"
)

const pw = "korrekt-pferd-batterie"

func TestSetupOnlyOnce(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	b := e.browser()
	st := b.do("GET", "/api/v1/auth/state", nil)
	if st.status != 200 || st.body["setup_required"] != true || st.body["authenticated"] != false {
		t.Fatalf("state before setup: %d %s", st.status, st.raw)
	}
	r := b.do("POST", "/api/v1/auth/setup", map[string]string{"username": "collin", "password": pw,
		"display_name": "Collin", "locale": "de"})
	if r.status != http.StatusCreated {
		t.Fatalf("setup: %d %s", r.status, r.raw)
	}
	if u, _ := r.body["user"].(map[string]any); u["is_admin"] != true || u["display_name"] != "Collin" {
		t.Fatalf("setup user: %s", r.raw)
	}
	if cookie(r, sessionCookie) == nil {
		t.Fatal("setup did not start a session")
	}
	st = b.do("GET", "/api/v1/auth/state", nil)
	if st.body["setup_required"] != false || st.body["authenticated"] != true || st.body["mfa_pending"] != false {
		t.Fatalf("state after setup: %s", st.raw)
	}
	r = e.browser().do("POST", "/api/v1/auth/setup", map[string]string{"username": "mallory", "password": pw})
	if r.status != http.StatusConflict || r.errCode() != "conflict" {
		t.Fatalf("second setup: %d %s", r.status, r.raw)
	}
	if acts := e.auditEntries(); len(acts) == 0 || acts[0].Action != "auth.setup" {
		t.Fatalf("setup not audited: %+v", acts)
	}
}

func TestSetupValidatesInput(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	b := e.browser()
	for _, body := range []map[string]string{
		{"username": "collin", "password": "kurz"},
		{"username": " ", "password": pw},
		{"username": "collin", "password": pw, "locale": "fr"},
	} {
		if r := b.do("POST", "/api/v1/auth/setup", body); r.status != 400 || r.errCode() != "invalid_input" {
			t.Errorf("%v: %d %s", body, r.status, r.raw)
		}
	}
	if r := b.do("POST", "/api/v1/auth/setup", map[string]any{"username": "x", "password": pw, "extra": 1}); r.status != 400 {
		t.Errorf("unknown field: %d", r.status)
	}
}

func TestLoginSetsHttpOnlyCookie(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("anna", pw, false)
	b := e.browser()
	r := b.login("anna", pw)
	if r.body["mfa_pending"] != false {
		t.Fatalf("login body %s", r.raw)
	}
	sc := cookie(r, sessionCookie)
	if sc == nil || !sc.HttpOnly || sc.SameSite != http.SameSiteLaxMode || sc.Secure || sc.Path != "/" {
		t.Fatalf("session cookie %+v", sc)
	}
	if sc.MaxAge != int((30 * 24 * time.Hour).Seconds()) {
		t.Fatalf("session cookie max-age %d", sc.MaxAge)
	}
	cc := cookie(r, clientCookie)
	if cc == nil || !cc.HttpOnly || cc.MaxAge != 400*24*3600 {
		t.Fatalf("client cookie %+v", cc)
	}
	me := b.do("GET", "/api/v1/me", nil)
	if me.status != 200 || me.body["username"] != "anna" {
		t.Fatalf("me: %d %s", me.status, me.raw)
	}
	if c, _ := me.body["client"].(map[string]any); c["id"] != cc.Value {
		t.Fatalf("me client %s, cookie %s", me.raw, cc.Value)
	}
	// A second login from the same browser reuses its client.
	b.login("anna", pw)
	if list := b.do("GET", "/api/v1/me/clients", nil); len(list.body["clients"].([]any)) != 1 {
		t.Fatalf("clients after second login: %s", list.raw)
	}
	if acts := e.auditEntries(); acts[0].Action != "auth.login" || acts[0].ActorName != "anna" {
		t.Fatalf("login audit %+v", acts[0])
	}
}

func TestSecureCookieBehindTrustedProxy(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("anna", pw, false)
	b := e.browser()
	hdr := []string{"X-Forwarded-Proto", "https"}
	r := b.do("POST", "/api/v1/auth/login", map[string]string{"username": "anna", "password": pw}, hdr...)
	if c := cookie(r, sessionCookie); c == nil || c.Secure {
		t.Fatalf("untrusted X-Forwarded-Proto honoured: %+v", c)
	}
	if err := e.settings.Set(context.Background(), SettingTrustedProxies, []string{"127.0.0.0/8"}); err != nil {
		t.Fatal(err)
	}
	// The browser is on the proxy's HTTPS origin now.
	b.origin = strings.Replace(e.srv.URL, "http://", "https://", 1)
	r = b.do("POST", "/api/v1/auth/login", map[string]string{"username": "anna", "password": pw}, hdr...)
	if c := cookie(r, sessionCookie); c == nil || !c.Secure {
		t.Fatalf("cookie not Secure behind trusted HTTPS proxy: %+v", c)
	}
}

func TestLoginFailureAudited(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("anna", pw, false)
	r := e.browser().do("POST", "/api/v1/auth/login", map[string]string{"username": "anna", "password": "falsch-falsch-123"})
	if r.status != http.StatusUnauthorized || r.errCode() != "invalid_credentials" || cookie(r, sessionCookie) != nil {
		t.Fatalf("wrong password: %d %s", r.status, r.raw)
	}
	acts := e.auditEntries()
	if len(acts) != 1 || acts[0].Action != "auth.login_failed" || acts[0].ActorName != "anna" || acts[0].Result != "invalid_credentials" || !acts[0].SecurityRelevant {
		t.Fatalf("failure audit %+v", acts)
	}
	if strings.Contains(string(acts[0].Details.(json.RawMessage)), "falsch") {
		t.Fatal("password in audit log")
	}
}

func TestSessionStoredHashedViaAPI(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("anna", pw, false)
	r := e.browser().login("anna", pw)
	token := cookie(r, sessionCookie).Value
	var stored string
	if err := e.db.QueryRow(`SELECT id_hash FROM sessions`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored == token || strings.Contains(stored, token) {
		t.Fatal("database contains the cookie token")
	}
}

func TestLogout(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("anna", pw, false)
	b := e.browser()
	b.login("anna", pw)
	r := b.do("POST", "/api/v1/auth/logout", nil)
	if r.status != http.StatusNoContent {
		t.Fatalf("logout: %d %s", r.status, r.raw)
	}
	if c := cookie(r, sessionCookie); c == nil || c.MaxAge >= 0 {
		t.Fatalf("session cookie not cleared: %+v", c)
	}
	if me := b.do("GET", "/api/v1/me", nil); me.status != 401 {
		t.Fatalf("me after logout: %d", me.status)
	}
	if acts := e.auditEntries(); acts[0].Action != "auth.logout" {
		t.Fatalf("logout audit %+v", acts[0])
	}
}

func TestUnauthenticatedGets401(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	b := e.browser()
	for _, p := range []string{"/api/v1/devices", "/api/v1/me", "/api/v1/me/clients", "/api/v1/admin/users/x/clients"} {
		r := b.do("GET", p, nil)
		if r.status != http.StatusUnauthorized || r.errCode() != "unauthenticated" {
			t.Errorf("%s: %d %s", p, r.status, r.raw)
		}
	}
	// A forged session cookie is no session.
	req, _ := http.NewRequest("GET", e.srv.URL+"/api/v1/me", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: "forged"})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatalf("forged cookie: %d", resp.StatusCode)
	}
}

func TestNotFoundAndPing(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("anna", pw, false)
	b := e.browser()
	if r := b.do("GET", "/api/v1/ping", nil); r.status != 200 || r.body["ok"] != true {
		t.Fatalf("ping: %d %s", r.status, r.raw)
	}
	// Non-API paths belong to the SPA (public, no data): index or placeholder.
	r := b.do("GET", "/somewhere", nil)
	if r.status != 200 || !strings.HasPrefix(r.header.Get("Content-Type"), "text/html") {
		t.Fatalf("non-API path: %d %s %s", r.status, r.header.Get("Content-Type"), r.raw)
	}
	if csp := r.header.Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'none'") ||
		!strings.HasPrefix(cspDirective(csp, "script-src"), "script-src 'self'") || cspDirective(csp, "connect-src") != "connect-src 'self'" {
		t.Fatalf("SPA CSP: %q", csp)
	}
	// Only /api/v1 is the API: other /api/ paths are plain 404s, never the SPA.
	if r := b.do("GET", "/api/other", nil); r.status != 404 || strings.HasPrefix(r.header.Get("Content-Type"), "text/html") {
		t.Fatalf("/api/other: %d %s", r.status, r.header.Get("Content-Type"))
	}
	if r := b.do("GET", "/_app/immutable/missing.js", nil); r.status != 404 {
		t.Fatalf("missing asset: %d", r.status)
	}
	if r := b.do("GET", "/manifest.webmanifest", nil); r.status != 200 && r.status != 404 {
		t.Fatalf("manifest: %d", r.status)
	}
	b.login("anna", pw)
	if r := b.do("GET", "/api/v1/nope", nil); r.status != 404 || r.errCode() != "not_found" {
		t.Fatalf("unknown API path: %d %s", r.status, r.raw)
	}
	if r := b.do("DELETE", "/api/v1/me", nil); r.status != 405 || r.errCode() != "method_not_allowed" {
		t.Fatalf("wrong method: %d %s", r.status, r.raw)
	}
}

func TestNonAdminCannotAccessAdmin(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.user("admin", pw, true)
	anna := e.user("anna", pw, false)
	b := e.browser()
	b.login("anna", pw)
	for _, p := range []string{"/api/v1/admin/users/" + admin.ID + "/clients", "/api/v1/admin/unknown"} {
		if r := b.do("GET", p, nil); r.status != http.StatusForbidden || r.errCode() != "forbidden" {
			t.Errorf("non-admin %s: %d %s", p, r.status, r.raw)
		}
	}
	a := e.browser()
	a.login("admin", pw)
	e.enrollTOTP(a)
	r := a.do("GET", "/api/v1/admin/users/"+anna.ID+"/clients", nil)
	if r.status != 200 || len(r.body["clients"].([]any)) != 1 {
		t.Fatalf("admin list: %d %s", r.status, r.raw)
	}
	if r := a.do("GET", "/api/v1/admin/users/unknown/clients", nil); r.status != 404 || r.errCode() != "not_found" {
		t.Fatalf("unknown user: %d %s", r.status, r.raw)
	}
	cid := r.body["clients"].([]any)[0].(map[string]any)["id"].(string)
	if r := a.do("DELETE", "/api/v1/admin/users/"+anna.ID+"/clients/"+cid, nil); r.status != 204 {
		t.Fatalf("admin revoke: %d %s", r.status, r.raw)
	}
	if r := b.do("GET", "/api/v1/me", nil); r.status != 401 {
		t.Fatalf("session survived admin revoke: %d", r.status)
	}
}

func TestRevokeClientEndsSession(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("anna", pw, false)
	phone, laptop := e.browser(), e.browser()
	phone.login("anna", pw)
	laptop.login("anna", pw)
	list := laptop.do("GET", "/api/v1/me/clients", nil)
	clients := list.body["clients"].([]any)
	if len(clients) != 2 {
		t.Fatalf("clients: %s", list.raw)
	}
	var phoneID string
	for _, c := range clients {
		m := c.(map[string]any)
		if m["current"] != true {
			phoneID = m["id"].(string)
		}
	}
	if phoneID == "" {
		t.Fatalf("no current flag: %s", list.raw)
	}
	if r := laptop.do("DELETE", "/api/v1/me/clients/"+phoneID, nil); r.status != http.StatusNoContent {
		t.Fatalf("revoke: %d %s", r.status, r.raw)
	}
	if r := phone.do("GET", "/api/v1/me", nil); r.status != http.StatusUnauthorized {
		t.Fatalf("revoked client still signed in: %d", r.status)
	}
	if r := laptop.do("GET", "/api/v1/me", nil); r.status != 200 {
		t.Fatalf("own session ended: %d", r.status)
	}
	if acts := e.auditEntries(); acts[0].Action != "client.revoke" || acts[0].TargetID != phoneID {
		t.Fatalf("revoke audit %+v", acts[0])
	}
	// The phone logs in again: its revoked client is not reused.
	phone.login("anna", pw)
	list = laptop.do("GET", "/api/v1/me/clients", nil)
	if n := len(list.body["clients"].([]any)); n != 3 {
		t.Fatalf("clients after re-login: %s", list.raw)
	}
}

func TestClientPatchAndCopy(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("anna", pw, false)
	other := e.user("ben", pw, false)
	a, b := e.browser(), e.browser()
	a.login("anna", pw)
	b.login("anna", pw)
	me := a.do("GET", "/api/v1/me", nil)
	aID := me.body["client"].(map[string]any)["id"].(string)
	bID := b.do("GET", "/api/v1/me", nil).body["client"].(map[string]any)["id"].(string)
	r := a.do("PATCH", "/api/v1/me/clients/"+aID, map[string]any{"name": "iPad Küche", "form_factor_override": "tablet", "theme": "dark"})
	if r.status != 200 || r.body["name"] != "iPad Küche" || r.body["form_factor_override"] != "tablet" {
		t.Fatalf("patch: %d %s", r.status, r.raw)
	}
	if r := a.do("PATCH", "/api/v1/me/clients/"+aID, map[string]any{"form_factor_override": "watch"}); r.status != 400 {
		t.Fatalf("bad form factor: %d", r.status)
	}
	if r := a.do("POST", "/api/v1/me/clients/"+aID+"/copy-settings-to/"+bID, nil); r.status != 204 {
		t.Fatalf("copy: %d %s", r.status, r.raw)
	}
	if r := b.do("GET", "/api/v1/me", nil); r.body["client"].(map[string]any)["form_factor_override"] != "tablet" ||
		r.body["client"].(map[string]any)["theme"] != "dark" {
		t.Fatalf("not copied: %s", r.raw)
	}
	r = a.do("PATCH", "/api/v1/me/clients/"+aID, map[string]any{"form_factor_override": nil})
	if r.status != 200 || r.body["form_factor_override"] != nil || r.body["name"] != "iPad Küche" {
		t.Fatalf("clear: %d %s", r.status, r.raw)
	}
	c, _ := e.ids.CreateClient(context.Background(), other.ID, "fremd", "")
	if r := a.do("PATCH", "/api/v1/me/clients/"+c.ID, map[string]any{"name": "x"}); r.status != 404 {
		t.Fatalf("foreign client patch: %d", r.status)
	}
	if r := a.do("DELETE", "/api/v1/me/clients/"+c.ID, nil); r.status != 404 {
		t.Fatalf("foreign client delete: %d", r.status)
	}
}

func TestPasswordMinLength(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("anna", pw, false)
	b, other := e.browser(), e.browser()
	b.login("anna", pw)
	other.login("anna", pw)
	r := b.do("POST", "/api/v1/me/password", map[string]string{"current": pw, "new": "123456789"})
	if r.status != 400 || r.errCode() != "invalid_input" {
		t.Fatalf("9 chars: %d %s", r.status, r.raw)
	}
	r = b.do("POST", "/api/v1/me/password", map[string]string{"current": "falsch-falsch", "new": "neues-passwort-1"})
	if r.status != 403 || r.errCode() != "invalid_credentials" {
		t.Fatalf("wrong current: %d %s", r.status, r.raw)
	}
	r = b.do("POST", "/api/v1/me/password", map[string]string{"current": pw, "new": "neues-passwort-1"})
	if r.status != 204 {
		t.Fatalf("change: %d %s", r.status, r.raw)
	}
	if _, err := e.ids.Authenticate(context.Background(), "anna", "neues-passwort-1", identity.ClientProof{}); err != nil {
		t.Fatalf("new password: %v", err)
	}
	if r := b.do("GET", "/api/v1/me", nil); r.status != 200 {
		t.Fatalf("own session ended by password change: %d", r.status)
	}
	if r := other.do("GET", "/api/v1/me", nil); r.status != 401 {
		t.Fatalf("other session survived password change: %d", r.status)
	}
	if acts := e.auditEntries(); acts[0].Action != "user.password_change" {
		t.Fatalf("password audit %+v", acts[0])
	}
	// The minimum is a setting.
	if err := e.settings.Set(context.Background(), identity.SettingPasswordMinLength, 20); err != nil {
		t.Fatal(err)
	}
	r = b.do("POST", "/api/v1/me/password", map[string]string{"current": "neues-passwort-1", "new": "neues-passwort-2"})
	if r.status != 400 {
		t.Fatalf("16 chars with minimum 20: %d", r.status)
	}
}

func TestSetPIN(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	u := e.user("anna", pw, false)
	b := e.browser()
	b.login("anna", pw)
	for _, tc := range []struct {
		password, pin string
		status        int
	}{
		{"falsch-falsch", "1234", 403},
		{pw, "123", 400},
		{pw, "123456789", 400},
		{pw, "12a4", 400},
		{pw, "4711", 204},
	} {
		r := b.do("POST", "/api/v1/me/pin", map[string]string{"password": tc.password, "pin": tc.pin})
		if r.status != tc.status {
			t.Errorf("%q/%q: %d %s", tc.password, tc.pin, r.status, r.raw)
		}
	}
	if ok, _ := e.ids.CheckPIN(context.Background(), u.ID, "4711"); !ok {
		t.Fatal("PIN not set")
	}
	if acts := e.auditEntries(); acts[0].Action != "user.pin_change" {
		t.Fatalf("pin audit %+v", acts[0])
	}
}

func TestPatchMe(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("anna", pw, false)
	b := e.browser()
	b.login("anna", pw)
	r := b.do("PATCH", "/api/v1/me", map[string]string{"display_name": "Anna B.", "locale": "en"})
	if r.status != 200 || r.body["display_name"] != "Anna B." || r.body["locale"] != "en" {
		t.Fatalf("patch me: %d %s", r.status, r.raw)
	}
	if r := b.do("PATCH", "/api/v1/me", map[string]string{"locale": "xx"}); r.status != 400 {
		t.Fatalf("bad locale: %d", r.status)
	}
	if r := b.do("PATCH", "/api/v1/me", map[string]string{"display_name": "  "}); r.status != 400 {
		t.Fatalf("empty display name: %d", r.status)
	}
}

func TestBearerTokenWithoutOrigin(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	u := e.user("anna", pw, false)
	token, _, err := e.ids.CreateToken(context.Background(), u.ID, "Skript", json.RawMessage(`{}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	api := e.browser()
	api.origin = ""
	// The Origin check lets the token through; the profile is not a token's
	// business (signed-in session required).
	r := api.do("PATCH", "/api/v1/me", map[string]string{"display_name": "Skript"}, "Authorization", "Bearer "+token)
	if r.status != 403 || r.errCode() != "forbidden" || !strings.Contains(string(r.raw), "session") {
		t.Fatalf("token PATCH /me without Origin: %d %s", r.status, r.raw)
	}
	if got, _ := e.ids.GetUser(context.Background(), u.ID); got.DisplayName != "anna" {
		t.Fatalf("token changed the profile: %q", got.DisplayName)
	}
	if r := api.do("GET", "/api/v1/me", nil, "Authorization", "Bearer sh_bad"); r.status != 401 {
		t.Fatalf("bad token: %d", r.status)
	}
	// Personal credentials and clients need a signed-in session.
	for _, p := range []string{"/api/v1/me", "/api/v1/me/clients"} {
		if r := api.do("GET", p, nil, "Authorization", "Bearer "+token); r.status != 403 {
			t.Fatalf("token on %s: %d %s", p, r.status, r.raw)
		}
	}
	// A bearer header does not lend a cookie session its Origin exemption.
	b := e.browser()
	b.login("anna", pw)
	b.origin = ""
	r = b.do("PATCH", "/api/v1/me", map[string]string{"display_name": "x"}, "Authorization", "Bearer sh_bad")
	if r.status != 401 {
		t.Fatalf("cookie with bad bearer: %d %s", r.status, r.raw)
	}
}

func TestInternalErrorNotLeaked(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("anna", pw, false)
	b := e.browser()
	b.login("anna", pw)
	e.db.Close()
	r := b.do("GET", "/api/v1/me", nil)
	if r.status != 500 || r.errCode() != "internal" {
		t.Fatalf("closed db: %d %s", r.status, r.raw)
	}
	if strings.Contains(strings.ToLower(string(r.raw)), "sql") {
		t.Fatalf("internal error text leaked: %s", r.raw)
	}
}

// TestPatchMeCannotUndoDemotion: a PATCH /me that was authenticated before
// an admin demoted and disabled the user must not write the stale
// is_admin/disabled flags of its session snapshot back.
func TestPatchMeCannotUndoDemotion(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("admin", pw, true)
	anna := e.user("anna", pw, true)
	ctx := context.Background()
	stale := anna // what authenticate loaded before the demotion
	anna.IsAdmin, anna.Disabled = false, true
	if err := e.ids.UpdateUser(ctx, anna); err != nil {
		t.Fatal(err)
	}
	s := &server{deps: Deps{Identity: e.ids, Settings: e.settings}}
	req := httptest.NewRequest("PATCH", "/api/v1/me", strings.NewReader(`{"display_name":"Anna"}`))
	req = req.WithContext(context.WithValue(req.Context(), ctxAuth, &authInfo{actor: userActor(stale), user: stale}))
	rec := httptest.NewRecorder()
	s.patchMe(rec, req)
	if rec.Code != 200 {
		t.Fatalf("patch: %d %s", rec.Code, rec.Body)
	}
	got, _ := e.ids.GetUser(ctx, anna.ID)
	if got.IsAdmin || !got.Disabled || got.DisplayName != "Anna" {
		t.Fatalf("after PATCH /me: %+v", got)
	}
}

// TestSetupOnlyViaLocalHost: against DNS rebinding, the first-run setup is
// only accepted on an IP literal, localhost, a .local name or an origin
// listed in allowed_origins.
func TestSetupOnlyViaLocalHost(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	setupAs := func(host string) result {
		t.Helper()
		body := strings.NewReader(`{"username":"collin","password":"` + pw + `"}`)
		req, _ := http.NewRequest("POST", e.srv.URL+"/api/v1/auth/setup", body)
		req.Host = host
		req.Header.Set("Origin", "http://"+host)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		out := result{status: resp.StatusCode, resp: resp}
		_ = json.NewDecoder(resp.Body).Decode(&out.body)
		return out
	}
	r := setupAs("rebind.evil.example")
	if r.status != http.StatusForbidden || r.errCode() != "host_not_allowed" {
		t.Fatalf("foreign host: %d %v", r.status, r.body)
	}
	if req, _ := e.ids.SetupRequired(context.Background()); !req {
		t.Fatal("setup happened through a foreign host")
	}
	for _, h := range []string{"localhost:8080", "smarthome.local", "[::1]:8080"} {
		if !setupHostAllowed(h, false, nil) {
			t.Errorf("%s refused", h)
		}
	}
	for _, h := range []string{"home.example.org", "local", "evil.localhost.example", "smarthome.local.evil.example"} {
		if setupHostAllowed(h, false, nil) {
			t.Errorf("%s accepted", h)
		}
	}
	if err := e.settings.Set(context.Background(), SettingAllowedOrigins, []string{"http://home.example.org:8080"}); err != nil {
		t.Fatal(err)
	}
	if r := setupAs("home.example.org:8080"); r.status != http.StatusCreated {
		t.Fatalf("listed origin: %d %v", r.status, r.body)
	}
}

func TestThemePreferenceInheritance(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("anna", pw, false)
	a, b := e.browser(), e.browser()
	a.login("anna", pw)
	b.login("anna", pw)
	me := a.do("GET", "/api/v1/me", nil)
	if me.body["theme"] != "auto" || me.body["user_theme"] != nil || me.body["client"].(map[string]any)["theme"] != nil {
		t.Fatalf("default: %s", me.raw)
	}
	aID := me.body["client"].(map[string]any)["id"].(string)

	// The user's value applies to every client without its own.
	r := a.do("PATCH", "/api/v1/me", map[string]any{"theme": "dark"})
	if r.status != 200 || r.body["theme"] != "dark" || r.body["user_theme"] != "dark" {
		t.Fatalf("user theme: %d %s", r.status, r.raw)
	}
	if r := b.do("GET", "/api/v1/me", nil); r.body["theme"] != "dark" {
		t.Fatalf("user theme on other client: %s", r.raw)
	}

	// The client's value beats the user's, on that client only.
	r = a.do("PATCH", "/api/v1/me/clients/"+aID, map[string]any{"theme": "light"})
	if r.status != 200 || r.body["theme"] != "light" {
		t.Fatalf("client theme: %d %s", r.status, r.raw)
	}
	if r := a.do("GET", "/api/v1/me", nil); r.body["theme"] != "light" || r.body["user_theme"] != "dark" {
		t.Fatalf("client override: %s", r.raw)
	}
	if r := b.do("GET", "/api/v1/me", nil); r.body["theme"] != "dark" {
		t.Fatalf("override leaked to other client: %s", r.raw)
	}

	// Explicit "auto" on the client also beats the user's value.
	a.do("PATCH", "/api/v1/me/clients/"+aID, map[string]any{"theme": "auto"})
	if r := a.do("GET", "/api/v1/me", nil); r.body["theme"] != "auto" {
		t.Fatalf("client auto: %s", r.raw)
	}

	// Clearing both falls back to the default.
	if r := a.do("PATCH", "/api/v1/me/clients/"+aID, map[string]any{"theme": nil}); r.status != 200 || r.body["theme"] != nil {
		t.Fatalf("clear client: %d %s", r.status, r.raw)
	}
	r = a.do("PATCH", "/api/v1/me", map[string]any{"theme": nil})
	if r.status != 200 || r.body["theme"] != "auto" || r.body["user_theme"] != nil {
		t.Fatalf("clear user: %d %s", r.status, r.raw)
	}

	// Invalid values are rejected and change nothing.
	for _, bad := range []any{"blue", "", 1} {
		if r := a.do("PATCH", "/api/v1/me", map[string]any{"theme": bad}); r.status != 400 {
			t.Fatalf("user theme %v: %d", bad, r.status)
		}
		if r := a.do("PATCH", "/api/v1/me/clients/"+aID, map[string]any{"theme": bad}); r.status != 400 {
			t.Fatalf("client theme %v: %d", bad, r.status)
		}
	}
	if r := a.do("GET", "/api/v1/me", nil); r.body["theme"] != "auto" {
		t.Fatalf("after invalid: %s", r.raw)
	}
}

func TestClientKioskSettings(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("anna", pw, false)
	a, b := e.browser(), e.browser()
	a.login("anna", pw)
	b.login("anna", pw)
	aID := a.do("GET", "/api/v1/me", nil).body["client"].(map[string]any)["id"].(string)
	bID := b.do("GET", "/api/v1/me", nil).body["client"].(map[string]any)["id"].(string)
	c := a.do("GET", "/api/v1/me", nil).body["client"].(map[string]any)
	if c["kiosk"] != false || c["kiosk_idle_minutes"] != float64(5) || c["kiosk_dim"] != nil {
		t.Fatalf("defaults: %v", c)
	}
	patch := func(body map[string]any) result { return a.do("PATCH", "/api/v1/me/clients/"+aID, body) }
	r := patch(map[string]any{"kiosk": true, "kiosk_idle_minutes": 10, "kiosk_dim": map[string]any{"from": "22:00", "to": "06:00"}})
	dim, _ := r.body["kiosk_dim"].(map[string]any)
	if r.status != 200 || r.body["kiosk"] != true || r.body["kiosk_idle_minutes"] != float64(10) || dim["from"] != "22:00" || dim["to"] != "06:00" {
		t.Fatalf("set: %d %s", r.status, r.raw)
	}
	for name, body := range map[string]map[string]any{
		"idle 0":      {"kiosk_idle_minutes": 0},
		"idle 121":    {"kiosk_idle_minutes": 121},
		"bad time":    {"kiosk_dim": map[string]any{"from": "25:00", "to": "06:00"}},
		"no colon":    {"kiosk_dim": map[string]any{"from": "2200", "to": "06:00"}},
		"half window": {"kiosk_dim": map[string]any{"from": "22:00", "to": ""}},
		"empty span":  {"kiosk_dim": map[string]any{"from": "07:00", "to": "07:00"}},
		"not object":  {"kiosk_dim": "22:00"},
	} {
		if r := patch(body); r.status != 400 {
			t.Fatalf("%s: %d %s", name, r.status, r.raw)
		}
	}
	if r := patch(map[string]any{"kiosk_idle_minutes": 120}); r.status != 200 || r.body["kiosk_idle_minutes"] != float64(120) {
		t.Fatalf("idle 120: %d %s", r.status, r.raw)
	}
	if r := a.do("POST", "/api/v1/me/clients/"+aID+"/copy-settings-to/"+bID, nil); r.status != 204 {
		t.Fatalf("copy: %d", r.status)
	}
	bc := b.do("GET", "/api/v1/me", nil).body["client"].(map[string]any)
	if bc["kiosk"] != true || bc["kiosk_idle_minutes"] != float64(120) || bc["kiosk_dim"] == nil {
		t.Fatalf("not copied: %v", bc)
	}
	if r := patch(map[string]any{"kiosk": false, "kiosk_dim": nil}); r.status != 200 || r.body["kiosk"] != false || r.body["kiosk_dim"] != nil {
		t.Fatalf("clear: %d %s", r.status, r.raw)
	}
}

// The e-mail address is a profile field: editable by the user and by admins,
// validated, unique ignoring case, and visible to the user and admins only.
func TestUserEmail(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	anna, annaID := e.signedIn("anna", false)
	ben, benID := e.signedIn("ben", false)
	r := anna.do("PATCH", "/api/v1/me", map[string]string{"email": " Anna@Example.org "})
	if r.status != 200 || r.body["email"] != "anna@example.org" {
		t.Fatalf("set email: %d %s", r.status, r.raw)
	}
	if r := anna.do("GET", "/api/v1/me", nil); r.body["email"] != "anna@example.org" {
		t.Fatalf("me: %s", r.raw)
	}
	for _, bad := range []string{"nope", "a@b", "Anna <a@b.de>"} {
		if r := anna.do("PATCH", "/api/v1/me", map[string]string{"email": bad}); r.status != 400 {
			t.Errorf("%q: %d", bad, r.status)
		}
	}
	if r := ben.do("PATCH", "/api/v1/me", map[string]string{"email": "ANNA@example.org"}); r.status != 409 {
		t.Fatalf("duplicate: %d %s", r.status, r.raw)
	}
	if r := admin.do("GET", "/api/v1/admin/users/"+annaID, nil); r.body["email"] != "anna@example.org" {
		t.Fatalf("admin view: %s", r.raw)
	}
	if r := admin.do("PATCH", "/api/v1/admin/users/"+benID, map[string]string{"email": "anna@example.org"}); r.status != 409 {
		t.Fatalf("admin duplicate: %d %s", r.status, r.raw)
	}
	if r := admin.do("PATCH", "/api/v1/admin/users/"+benID, map[string]string{"email": "ben@example.org"}); r.status != 200 || r.body["email"] != "ben@example.org" {
		t.Fatalf("admin set: %d %s", r.status, r.raw)
	}
	if r := admin.do("PATCH", "/api/v1/admin/users/"+benID, map[string]string{"email": "bad"}); r.status != 400 {
		t.Fatalf("admin invalid: %d", r.status)
	}
	// Other users' addresses are never sent to non-admins.
	for _, path := range []string{"/api/v1/tasks/users", "/api/v1/auth/state"} {
		if r := anna.do("GET", path, nil); strings.Contains(string(r.raw), "ben@example.org") {
			t.Fatalf("%s leaks an e-mail address: %s", path, r.raw)
		}
	}
}
