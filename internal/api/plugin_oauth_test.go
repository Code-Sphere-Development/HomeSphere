package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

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
	code, state := "4/0A+b/c%d=", "st-ate_1.~"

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
	if u := loc(admin.get(oauthPath+"?code=C&state=S", "")); u.Path != "/p/gcal/add" {
		t.Fatalf("named page: %v", u)
	}
	e.plugins.actionResult = json.RawMessage(`{"ok":true,"page":"../../evil"}`)
	if u := loc(admin.get(oauthPath+"?code=C&state=S", "")); u.Path != "/p/gcal/overview" {
		t.Fatalf("foreign page: %v", u)
	}

	// An error of the service is forwarded (and carries no code).
	e.plugins.actionResult = json.RawMessage(`{"ok":false,"error":"access_denied"}`)
	r = admin.get(oauthPath+"?error=access_denied&error_description="+url.QueryEscape("User said no")+"&state=S", "")
	if u := loc(r); u.Query().Get("oauth") != "error" || u.Query().Get("reason") != "access_denied" {
		t.Fatalf("error redirect %v", u)
	}
	_ = json.Unmarshal(e.plugins.payloads[len(e.plugins.payloads)-1], &got)
	if got["error"] != "access_denied" || got["error_description"] != "User said no" || got["code"] != "" || got["state"] != "S" {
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
		u := loc(admin.get(oauthPath+"?code=C&state=S", ""))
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

	const code, state = "SECRET-AUTH-CODE-123", "SECRET-STATE-456"
	for _, res := range []struct {
		result json.RawMessage
		err    error
	}{{json.RawMessage(`{"ok":true}`), nil}, {nil, &plugins.PluginError{Code: "state_mismatch", Message: "code " + code}}, {nil, errors.New("boom " + state)}} {
		e.plugins.actionResult, e.plugins.actionErr = res.result, res.err
		admin.get(oauthPath+"?code="+code+"&state="+state, "")
	}
	admin.get(oauthPath+"?code="+code+"&state="+state+"&error="+strings.Repeat("x", 500), "")
	if s := logs.String(); strings.Contains(s, code) || strings.Contains(s, state) {
		t.Fatalf("secrets in the log: %s", s)
	}
	for _, en := range e.auditEntries() {
		raw, _ := json.Marshal(en)
		if strings.Contains(string(raw), code) || strings.Contains(string(raw), state) {
			t.Fatalf("secrets in the audit entry: %s", raw)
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
