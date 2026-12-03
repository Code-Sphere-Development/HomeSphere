package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"smarthome/internal/apps"
	"smarthome/internal/plugins"
)

// oauthManifest: plugin "gcal" with two pages, the add-device page and
// the oauth_callback action; "plain" has no such action.
func oauthManifest(id string, withCallback bool) plugins.Manifest {
	m := plugins.Manifest{ID: id, Name: plugins.LocalizedText{"de": "Google", "en": "Google"}, UI: plugins.UI{
		Pages: []plugins.Page{
			{ID: "add", Title: plugins.LocalizedText{"de": "Hinzufügen", "en": "Add"}, Element: "g-add-page", Script: "ui/g.js", Min: plugins.MinAdmin},
			{ID: "overview", Title: plugins.LocalizedText{"de": "Übersicht", "en": "Overview"}, Element: "g-page", Script: "ui/g.js", Min: plugins.MinAdmin},
		},
		AddDevice: &plugins.AddDevice{Page: "add", Title: plugins.LocalizedText{"de": "a", "en": "a"},
			Description: plugins.LocalizedText{"de": "b", "en": "b"}, Icon: "mdi:google"},
		Actions: []plugins.Action{{ID: "status", Min: plugins.MinAdmin}},
	}}
	if withCallback {
		m.UI.Actions = append(m.UI.Actions, plugins.Action{ID: "oauth_callback", Min: plugins.MinAdmin})
	}
	return m
}

func (e *env) oauthPlugins() {
	for id, cb := range map[string]bool{"gcal": true, "plain": false} {
		m := oauthManifest(id, cb)
		e.plugins.addPlugin(plugins.PluginStatus{ID: id, Name: m.Name, Manifest: m, Enabled: true, Status: plugins.StatusReady})
	}
}

// get sends a plain GET without following redirects; host overrides the
// Host header, hdr are further headers.
func (b *browser) get(path, host string, hdr ...string) result {
	b.e.t.Helper()
	req, err := http.NewRequest("GET", b.e.srv.URL+path, nil)
	if err != nil {
		b.e.t.Fatal(err)
	}
	if host != "" {
		req.Host = host
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	c := *b.client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := c.Do(req)
	if err != nil {
		b.e.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := result{status: resp.StatusCode, header: resp.Header, raw: raw, resp: resp}
	_ = json.Unmarshal(raw, &out.body)
	return out
}

const oauthPath = "/api/v1/plugins/gcal/oauth/callback"

// issueState asks the platform for a sign-in state, as a plugin page does.
func issueState(t *testing.T, b *browser, plugin string) string {
	t.Helper()
	r := b.do("POST", "/api/v1/plugins/"+plugin+"/actions/oauth_redirect_uri", nil)
	res, _ := r.body["result"].(map[string]any)
	st, _ := res["state"].(string)
	if r.status != 200 || st == "" {
		t.Fatalf("issue state: %d %s", r.status, r.raw)
	}
	return st
}

// cbURL is the callback address with a freshly issued state.
func cbURL(t *testing.T, b *browser, query string) string {
	t.Helper()
	return oauthPath + "?" + query + "&state=" + url.QueryEscape(issueState(t, b, "gcal"))
}

func TestOAuthCallbackAccess(t *testing.T) {
	e := newEnv(t)
	e.oauthPlugins()
	admin, _ := e.signedIn("admin", true)
	anna, _ := e.signedIn("anna", false)
	q := "?code=C&state=S"

	// Not signed in: the login page, and nothing reached the plugin.
	r := e.browser().get(oauthPath+q, "")
	if r.status != http.StatusFound || r.header.Get("Location") != "/login" {
		t.Fatalf("anonymous: %d %v", r.status, r.header)
	}
	// Not an administrator.
	if r := anna.get(oauthPath+q, ""); r.status != http.StatusForbidden {
		t.Fatalf("user: %d %s", r.status, r.raw)
	}
	// An API token is no browser session.
	if r := admin.get(oauthPath+q, "", "Authorization", "Bearer nonsense"); r.status != http.StatusForbidden && r.status != http.StatusFound {
		t.Fatalf("token: %d", r.status)
	}
	// Unknown plugin.
	if r := admin.get("/api/v1/plugins/nope/oauth/callback"+q, ""); r.status != http.StatusNotFound {
		t.Fatalf("unknown plugin: %d %s", r.status, r.raw)
	}
	// A plugin without the action: an error page, the plugin is not asked.
	r = admin.get("/api/v1/plugins/plain/oauth/callback"+q, "")
	if r.status != http.StatusNotImplemented || !strings.HasPrefix(r.header.Get("Content-Type"), "text/html") ||
		!strings.Contains(string(r.raw), "<a href=\"/\">") {
		t.Fatalf("plugin without the action: %d %s", r.status, r.raw)
	}
	if len(e.plugins.actions) != 0 {
		t.Fatalf("plugin was asked: %v", e.plugins.actions)
	}
}

func TestOAuthCallbackForwardsAndRedirects(t *testing.T) {
	e := newEnv(t)
	e.oauthPlugins()
	admin, _ := e.signedIn("admin", true)
	code := "4/0A+b/c%d="
	state := issueState(t, admin, "gcal")

	loc := func(r result) *url.URL {
		t.Helper()
		if r.status != http.StatusFound {
			t.Fatalf("status %d %s", r.status, r.raw)
		}
		u, err := url.Parse(r.header.Get("Location"))
		if err != nil || u.IsAbs() || u.Host != "" || !strings.HasPrefix(u.Path, "/") || strings.HasPrefix(u.Path, "//") {
			t.Fatalf("redirect target %q is not a path of this origin", r.header.Get("Location"))
		}
		return u
	}

	// Success: parameters arrive exactly as sent; the landing page is the
	// overview (not the add-device page) unless the plugin names one.
	e.plugins.actionResult = json.RawMessage(`{"ok":true}`)
	r := admin.get(oauthPath+"?code="+url.QueryEscape(code)+"&state="+url.QueryEscape(state), "")
	if u := loc(r); u.Path != "/p/gcal/overview" || u.Query().Get("oauth") != "ok" || u.Query().Get("reason") != "" {
		t.Fatalf("success redirect %v", u)
	}
	if r.header.Get("Cache-Control") != "no-store" || r.header.Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("headers %v", r.header)
	}
	var got map[string]string
	if err := json.Unmarshal(e.plugins.payloads[0], &got); err != nil {
		t.Fatal(err)
	}
	if got["code"] != code || got["state"] != state || got["error"] != "" || got["error_description"] != "" ||
		got["redirect_uri"] != e.srv.URL+oauthPath || e.plugins.actions[0] != "gcal/oauth_callback" {
		t.Fatalf("forwarded %v %v", got, e.plugins.actions)
	}

	// The plugin names a page (only its own pages count).
	e.plugins.actionResult = json.RawMessage(`{"ok":true,"page":"add"}`)
	if u := loc(admin.get(cbURL(t, admin, "code=C"), "")); u.Path != "/p/gcal/add" {
		t.Fatalf("named page: %v", u)
	}
	e.plugins.actionResult = json.RawMessage(`{"ok":true,"page":"../../evil"}`)
	if u := loc(admin.get(cbURL(t, admin, "code=C"), "")); u.Path != "/p/gcal/overview" {
		t.Fatalf("foreign page: %v", u)
	}

	// An error of the service is forwarded (and carries no code).
	e.plugins.actionResult = json.RawMessage(`{"ok":false,"error":"access_denied"}`)
	r = admin.get(cbURL(t, admin, "error=access_denied&error_description="+url.QueryEscape("User said no")), "")
	if u := loc(r); u.Query().Get("oauth") != "error" || u.Query().Get("reason") != "access_denied" {
		t.Fatalf("error redirect %v", u)
	}
	_ = json.Unmarshal(e.plugins.payloads[len(e.plugins.payloads)-1], &got)
	if got["error"] != "access_denied" || got["error_description"] != "User said no" || got["code"] != "" || got["state"] == "" {
		t.Fatalf("forwarded error %v", got)
	}

	// The plugin's own failure codes: only well-formed ones reach the URL.
	e.plugins.actionResult = nil
	for err, want := range map[error]string{
		&plugins.PluginError{Code: "state_mismatch", Message: "x"}: "state_mismatch",
		&plugins.PluginError{Code: "Bad Code & <b>", Message: "x"}: "error",
		plugins.ErrTimeout:           "timeout",
		errors.New("plugin crashed"): "unavailable",
		&plugins.PluginError{Code: "session_expired", Message: "x"}: "session_expired",
	} {
		e.plugins.actionErr = err
		u := loc(admin.get(cbURL(t, admin, "code=C"), ""))
		if u.Query().Get("oauth") != "error" || u.Query().Get("reason") != want {
			t.Errorf("%v: redirect %v, want reason %q", err, u, want)
		}
	}
	e.plugins.actionErr = nil

	// Malformed callbacks never reach the plugin.
	n := len(e.plugins.actions)
	for name, q := range map[string]string{
		"no state":        "?code=C",
		"nothing":         "?state=S",
		"huge code":       "?state=S&code=" + strings.Repeat("a", maxOAuthCode+1),
		"huge state":      "?code=C&state=" + strings.Repeat("a", maxOAuthState+1),
		"huge error":      "?state=S&error=" + strings.Repeat("a", maxOAuthError+1),
		"bad error":       "?state=S&error=" + url.QueryEscape("a b<"),
		"huge error text": "?state=S&error=x&error_description=" + strings.Repeat("a", maxOAuthDesc+1),
	} {
		if r := admin.get(oauthPath+q, ""); r.status != http.StatusBadRequest {
			t.Errorf("%s: %d", name, r.status)
		}
	}
	if len(e.plugins.actions) != n {
		t.Fatalf("malformed callbacks reached the plugin: %v", e.plugins.actions[n:])
	}
}

// lockedBuffer collects log output of any goroutine.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

func TestOAuthCallbackNeverLogsSecrets(t *testing.T) {
	e := newEnv(t)
	e.oauthPlugins()
	admin, _ := e.signedIn("admin", true)
	var logs lockedBuffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })

	const code, forged = "SECRET-AUTH-CODE-123", "SECRET-STATE-456"
	var states []string
	issued := func() string { st := issueState(t, admin, "gcal"); states = append(states, st); return st }
	for _, res := range []struct {
		result json.RawMessage
		err    error
	}{{json.RawMessage(`{"ok":true}`), nil}, {nil, &plugins.PluginError{Code: "state_mismatch", Message: "code " + code}}, {nil, errors.New("boom " + forged)}} {
		e.plugins.actionResult, e.plugins.actionErr = res.result, res.err
		admin.get(oauthPath+"?code="+code+"&state="+issued(), "")
	}
	admin.get(oauthPath+"?code="+code+"&state="+issued()+"&error="+strings.Repeat("x", 500), "")
	admin.get(oauthPath+"?code="+code+"&state="+forged, "") // rejected: never reaches the plugin
	secrets := append([]string{code, forged}, states...)
	for _, sec := range secrets {
		if s := logs.String(); strings.Contains(s, sec) {
			t.Fatalf("secret %q in the log: %s", sec, s)
		}
		for _, en := range e.auditEntries() {
			raw, _ := json.Marshal(en)
			if strings.Contains(string(raw), sec) {
				t.Fatalf("secret %q in the audit entry: %s", sec, raw)
			}
		}
	}
	found := false
	for _, en := range e.auditEntries() {
		found = found || en.Action == "plugin.oauth_callback"
	}
	if !found {
		t.Fatal("callback not audited")
	}
}

func TestOAuthRedirectURIAction(t *testing.T) {
	e := newEnv(t)
	e.oauthPlugins()
	admin, _ := e.signedIn("admin", true)
	anna, _ := e.signedIn("anna", false)
	post := func(b *browser, plugin string) map[string]any {
		t.Helper()
		r := b.do("POST", "/api/v1/plugins/"+plugin+"/actions/oauth_redirect_uri", nil)
		if r.status != 200 {
			t.Fatalf("%s: %d %s", plugin, r.status, r.raw)
		}
		return r.body["result"].(map[string]any)
	}

	// Without apps.platform_url the address of the request is used; the
	// test server is on 127.0.0.1, which services accept over http.
	res := post(admin, "gcal")
	if res["redirect_uri"] != e.srv.URL+oauthPath || res["source"] != "request" || res["usable"] != true || res["hint"] != "no_public_url" {
		t.Fatalf("request address: %v", res)
	}
	// Admins only; plugins without oauth_callback do not get the action
	// (then it is simply an unknown action).
	if r := anna.do("POST", "/api/v1/plugins/gcal/actions/oauth_redirect_uri", nil); r.status != 403 && r.status != 404 {
		t.Fatalf("user: %d", r.status)
	}
	if r := admin.do("POST", "/api/v1/plugins/plain/actions/oauth_redirect_uri", nil); r.status != 404 {
		t.Fatalf("plugin without the action: %d %s", r.status, r.raw)
	}
	if len(e.plugins.actions) != 0 {
		t.Fatalf("the platform answers this itself, the plugin was asked: %v", e.plugins.actions)
	}

	set := func(v string) {
		t.Helper()
		if err := e.settings.Set(context.Background(), apps.SettingPlatformURL, v); err != nil {
			t.Fatal(err)
		}
	}
	for name, c := range map[string]struct {
		setting, uri, source, hint string
		usable                     bool
	}{
		"https public url": {"https://home.example.org", "https://home.example.org" + oauthPath, "public_url", "", true},
		"trailing slash":   {"https://home.example.org/", "https://home.example.org" + oauthPath, "public_url", "", true},
		"https with port":  {"https://Home.Example.org:8443", "https://home.example.org:8443" + oauthPath, "public_url", "", true},
		"bare host":        {"home.example.org", "https://home.example.org" + oauthPath, "public_url", "", true},
		"http public url":  {"http://home.example.org", "http://home.example.org" + oauthPath, "public_url", "insecure_http", false},
		"http localhost":   {"http://localhost:8080", "http://localhost:8080" + oauthPath, "public_url", "", true},
		"http 127.0.0.1":   {"http://127.0.0.1:8080", "http://127.0.0.1:8080" + oauthPath, "public_url", "", true},
		"https ip address": {"https://192.168.1.5", "https://192.168.1.5" + oauthPath, "public_url", "ip_address", false},
		"http private ip":  {"http://192.168.1.5:8080", "http://192.168.1.5:8080" + oauthPath, "public_url", "ip_address", false},
	} {
		set(c.setting)
		res := post(admin, "gcal")
		if res["redirect_uri"] != c.uri || res["source"] != c.source || res["hint"] != c.hint || res["usable"] != c.usable {
			t.Errorf("%s: %v", name, res)
		}
	}
	// A path in the setting is no origin: the request's address is used.
	set("https://home.example.org/sub")
	if res := post(admin, "gcal"); res["source"] != "request" {
		t.Errorf("setting with a path: %v", res)
	}
	set("")

	// Behind a trusted proxy the forwarded scheme and the Host apply.
	if err := e.settings.Set(context.Background(), SettingTrustedProxies, []string{"127.0.0.0/8"}); err != nil {
		t.Fatal(err)
	}
	r := admin.do("POST", "/api/v1/plugins/gcal/actions/oauth_redirect_uri", nil, "X-Forwarded-Proto", "https",
		"Origin", "https://"+strings.TrimPrefix(e.srv.URL, "http://"))
	if res, _ := r.body["result"].(map[string]any); r.status != 200 || res["usable"] != true ||
		res["redirect_uri"] != "https://"+strings.TrimPrefix(e.srv.URL, "http://")+oauthPath {
		t.Fatalf("forwarded: %d %s", r.status, r.raw)
	}
}

// The platform owns the state: a callback needs a state issued to this very
// session for this plugin, once, within its lifetime.
func TestOAuthCallbackStateIsPlatformOwned(t *testing.T) {
	e := newEnv(t)
	e.oauthPlugins()
	m := oauthManifest("other", true)
	e.plugins.addPlugin(plugins.PluginStatus{ID: "other", Name: m.Name, Manifest: m, Enabled: true, Status: plugins.StatusReady})
	admin, _ := e.signedIn("admin", true)
	admin2, _ := e.signedIn("admin2", true)
	e.plugins.actionResult = json.RawMessage(`{"ok":true}`)
	reach := func() int { return len(e.plugins.actions) }
	rejected := func(r result) {
		t.Helper()
		if r.status != http.StatusBadRequest || !strings.HasPrefix(r.header.Get("Content-Type"), "text/html") {
			t.Fatalf("want the state error page, got %d %s", r.status, r.raw)
		}
	}

	// A state nobody issued (a forged callback).
	rejected(admin.get(oauthPath+"?code=C&state=made-up", ""))
	// A state of another session.
	st := issueState(t, admin, "gcal")
	rejected(admin2.get(oauthPath+"?code=C&state="+st, ""))
	if reach() != 0 {
		t.Fatal("a rejected callback reached the plugin")
	}
	// A foreign attempt does not use it up: the owner's callback still works.
	// A state issued for another plugin is refused here and stays good there.
	other := issueState(t, admin, "other")
	rejected(admin.get(oauthPath+"?code=C&state="+other, ""))
	if r := admin.get("/api/v1/plugins/other/oauth/callback?code=C&state="+other, ""); r.status != http.StatusFound {
		t.Fatalf("state of the other plugin: %d %s", r.status, r.raw)
	}
	// A signed-out session's states are gone.
	gone := issueState(t, admin2, "gcal")
	if r := admin2.do("POST", "/api/v1/auth/logout", nil); r.status != http.StatusNoContent {
		t.Fatalf("logout: %d", r.status)
	}
	if _, still := e.handler.s.oauthStates.m[gone]; still {
		t.Fatal("state survived the sign-out")
	}
	// The same state works once, then never again.
	if r := admin.get(oauthPath+"?code=C&state="+st, ""); r.status != http.StatusFound {
		t.Fatalf("valid state: %d %s", r.status, r.raw)
	}
	rejected(admin.get(oauthPath+"?code=C&state="+st, ""))
	// Errors reported by the service need the state as well.
	rejected(admin.get(oauthPath+"?error=access_denied&state=made-up", ""))
	if reach() != 2 {
		t.Fatalf("plugin calls: %v", e.plugins.actions)
	}
	// The pseudo action needs a session: a token has none.
	if r := admin.do("POST", "/api/v1/plugins/gcal/actions/oauth_redirect_uri", nil, "Authorization", "Bearer x"); r.status == 200 {
		t.Fatalf("token issued a state: %s", r.raw)
	}
}

func TestOAuthStatesExpireAndAreBounded(t *testing.T) {
	var o oauthStates
	now := time.Now()
	issue := func(user string) string {
		st, ok := o.issue(user, "sess-"+user, "p", now)
		if !ok {
			t.Fatal("issue refused")
		}
		return st
	}
	st := issue("u")
	if o.consume(st, "sess-u", "p", now.Add(oauthStateTTL+time.Second)) {
		t.Fatal("expired state accepted")
	}
	st = issue("u")
	if !o.consume(st, "sess-u", "p", now.Add(oauthStateTTL-time.Second)) {
		t.Fatal("fresh state refused")
	}
	// A foreign or wrong-plugin attempt neither succeeds nor spends the state.
	st = issue("a")
	if o.consume(st, "sess-b", "p", now) || o.consume(st, "sess-a", "q", now) {
		t.Fatal("state accepted for another session or plugin")
	}
	if !o.consume(st, "sess-a", "p", now) {
		t.Fatal("a foreign attempt spent the state")
	}
	// One session cannot push out the states of another; it only loses its own oldest.
	keep := issue("victim")
	first := issue("greedy")
	for i := 0; i < maxOAuthStatesPerUser+3; i++ {
		issue("greedy")
	}
	if !o.consume(keep, "sess-victim", "p", now) {
		t.Fatal("another session evicted a state")
	}
	if o.consume(first, "sess-greedy", "p", now) {
		t.Fatal("the oldest state of a greedy session survived")
	}
	n := 0
	for _, v := range o.m {
		if v.user == "greedy" {
			n++
		}
	}
	if n != maxOAuthStatesPerUser {
		t.Fatalf("session holds %d states, want %d", n, maxOAuthStatesPerUser)
	}
	// The global limit refuses instead of evicting.
	var g oauthStates
	for i := 0; i < maxOAuthStates; i++ {
		if _, ok := g.issue(fmt.Sprint("u", i), "s", "p", now); !ok {
			t.Fatalf("refused early at %d", i)
		}
	}
	if _, ok := g.issue("one-more", "s", "p", now); ok || len(g.m) != maxOAuthStates {
		t.Fatalf("limit not enforced: %d", len(g.m))
	}
}

// The request's Host is the client's: it only becomes a redirect address if
// it is a loopback name or listed in allowed_origins.
func TestOAuthRedirectIgnoresForeignHost(t *testing.T) {
	e := newEnv(t)
	e.oauthPlugins()
	srv := e.handler.s
	uri := func(host string) oauthRedirect {
		req := httptest.NewRequest("GET", "https://"+host+"/", nil) // TLS set: https
		return srv.oauthRedirectURI(req, "gcal")
	}
	if r := uri("evil.example.net"); r.URI != "" || r.Usable || r.Hint != "invalid_host" {
		t.Fatalf("foreign host: %+v", r)
	}
	if r := uri("localhost:8443"); r.URI != "https://localhost:8443"+oauthPath || !r.Usable {
		t.Fatalf("loopback host: %+v", r)
	}
	if err := e.settings.Set(context.Background(), SettingAllowedOrigins, []string{"https://home.example.org"}); err != nil {
		t.Fatal(err)
	}
	if r := uri("home.example.org"); r.URI != "https://home.example.org"+oauthPath || !r.Usable {
		t.Fatalf("listed host: %+v", r)
	}
	if r := uri("evil.example.net"); r.URI != "" || r.Hint != "invalid_host" {
		t.Fatalf("unlisted host: %+v", r)
	}
	// apps.platform_url, when set, always wins over the Host header.
	if err := e.settings.Set(context.Background(), apps.SettingPlatformURL, "https://platform.example.org"); err != nil {
		t.Fatal(err)
	}
	if r := uri("evil.example.net"); r.URI != "https://platform.example.org"+oauthPath || r.Source != "public_url" {
		t.Fatalf("public url: %+v", r)
	}
}
