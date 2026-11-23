package api

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/plugins"
	"smarthome/internal/policy"
)

const testRuntime = "/* sandbox runtime */"

// marketManifest is a market plugin with one page (view) and one widget;
// as "sim" it provides the capabilities of e.simDevice.
func marketManifest(id string) plugins.Manifest {
	return plugins.Manifest{ID: id, Name: plugins.LocalizedText{"en": id},
		UI: plugins.UI{
			Pages: []plugins.Page{{ID: "status", Title: plugins.LocalizedText{"en": "Status"}, Element: id + "-status",
				Script: "ui/status.js", Min: plugins.MinView}},
			Widgets: []plugins.Widget{{Type: "gauge", Script: "ui/gauge.js"}},
		}}
}

// sandboxEnv: plugin "sim" from the marketplace (enabled) with files,
// plugin "other" (market, enabled) with files, and a stub runtime.
func sandboxEnv(t *testing.T, opts ...func(*Deps)) *env {
	t.Helper()
	e := newEnv(t, opts...)
	for _, id := range []string{"sim", "other"} {
		m := marketManifest(id)
		e.plugins.addPlugin(plugins.PluginStatus{ID: id, Name: m.Name, Origin: plugins.OriginMarket, Enabled: true, Manifest: m})
		e.plugins.assets[id+"/ui/status.js"] = "status-" + id
		e.plugins.assets[id+"/ui/gauge.js"] = "gauge-" + id
		e.plugins.assets[id+"/ui/logo.svg"] = "<svg/>"
	}
	e.handler.s.sandboxRuntime = func() ([]byte, bool) { return []byte(testRuntime), true }
	return e
}

// viewer signs in a user with view rights on a sim device (and so on
// plugin "sim") and returns the browser, the user ID and the device's
// capability IDs.
func (e *env) sandboxViewer(name string) (*browser, string, map[string]string) {
	e.t.Helper()
	b, uid := e.signedIn(name, false)
	dev, caps := e.simDevice("cam-"+name, capOf("cam-"+name+".c", "camera", devices.CapCamera),
		capOf("cam-"+name+".p", "power", devices.CapSwitch))
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetDevice, TargetID: dev, Level: policy.LevelView})
	return b, uid, caps
}

func issueToken(t *testing.T, b *browser, body map[string]any) (string, result) {
	t.Helper()
	r := b.do("POST", "/api/v1/sandbox/tokens", body)
	tok, _ := r.body["token"].(string)
	return tok, r
}

func mustToken(t *testing.T, b *browser, body map[string]any) string {
	t.Helper()
	tok, r := issueToken(t, b, body)
	if r.status != http.StatusOK || tok == "" {
		t.Fatalf("token %v: %d %s", body, r.status, r.raw)
	}
	if r.body["base_url"] != "/sandbox/"+tok+"/" {
		t.Fatalf("base_url %v", r.body["base_url"])
	}
	if r.body["expires_in"] != float64(sandboxTokenTTL/time.Second) {
		t.Fatalf("expires_in %v", r.body["expires_in"])
	}
	return tok
}

// sandboxGet fetches a path without cookies, as the frame does.
func sandboxGet(t *testing.T, e *env, path string) (*http.Response, string) {
	t.Helper()
	return rawDo(t, e, "GET", "", path)
}

func TestTokenBoundToSession(t *testing.T) {
	e := sandboxEnv(t)
	b, _, _ := e.sandboxViewer("anna")
	tok := mustToken(t, b, map[string]any{"kind": "page", "origin": "plugin:sim"})
	if resp, body := sandboxGet(t, e, "/sandbox/"+tok+"/assets/ui/status.js"); resp.StatusCode != 200 || body != "status-sim" {
		t.Fatalf("asset with token: %d %q", resp.StatusCode, body)
	}
	// A cookie of another session does not help an unknown token.
	other, _, _ := e.sandboxViewer("bob")
	if r := other.do("GET", "/sandbox/"+tok+"x/frame.html", nil); r.status != 404 {
		t.Fatalf("unknown token: %d", r.status)
	}
	// The session is deleted behind the token's back (client revoked,
	// password changed elsewhere): the token is dead at once.
	tok2 := mustToken(t, b, map[string]any{"kind": "page", "origin": "plugin:sim"})
	var hash string
	if err := e.db.QueryRow(`SELECT id_hash FROM sessions s JOIN users u ON u.id = s.user_id WHERE u.username = 'anna'`).
		Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`DELETE FROM sessions WHERE id_hash = ?`, hash); err != nil {
		t.Fatal(err)
	}
	if resp, _ := sandboxGet(t, e, "/sandbox/"+tok2+"/frame.html"); resp.StatusCode != 404 {
		t.Fatalf("token of a deleted session: %d", resp.StatusCode)
	}
	// Sign-out drops the tokens of that session.
	c, _, _ := e.sandboxViewer("carl")
	tok3 := mustToken(t, c, map[string]any{"kind": "page", "origin": "plugin:sim"})
	if r := c.do("POST", "/api/v1/auth/logout", nil); r.status != 204 {
		t.Fatalf("logout: %d", r.status)
	}
	if resp, _ := sandboxGet(t, e, "/sandbox/"+tok3+"/frame.html"); resp.StatusCode != 404 {
		t.Fatalf("token after sign-out: %d", resp.StatusCode)
	}
	if e.handler.s.sandbox.count() != 0 {
		t.Fatalf("tokens left after their sessions ended: %d", e.handler.s.sandbox.count())
	}
}

func TestSandboxTokenExpiry(t *testing.T) {
	clock := &fakeClock{t: time.Now()}
	st := NewSandboxTokens(clock.now)
	tok := st.Issue(TokenSpec{SessionID: "s1", UserID: "u", Kind: SandboxPage, Origin: "plugin:sim"})
	if _, ok := st.lookup(tok); !ok {
		t.Fatal("fresh token not found")
	}
	clock.add(sandboxTokenTTL - time.Second)
	if _, ok := st.lookup(tok); !ok {
		t.Fatal("token expired early")
	}
	clock.add(2 * time.Second)
	if _, ok := st.lookup(tok); ok {
		t.Fatal("token valid after 12 h")
	}
	// Only the hash is kept.
	for k := range st.byHash {
		if strings.Contains(k, tok) || k == tok {
			t.Fatal("token stored in clear")
		}
	}
	tokA := st.Issue(TokenSpec{SessionID: "s1", UserID: "u", Kind: SandboxPage, Origin: "plugin:sim"})
	tokB := st.Issue(TokenSpec{SessionID: "s2", UserID: "u", Kind: SandboxPage, Origin: "plugin:sim"})
	st.DropSession("s1")
	if _, ok := st.lookup(tokA); ok {
		t.Fatal("DropSession kept the token")
	}
	if _, ok := st.lookup(tokB); !ok {
		t.Fatal("DropSession dropped another session's token")
	}
	st.DropUserSessions("u", "s3")
	if _, ok := st.lookup(tokB); ok {
		t.Fatal("DropUserSessions kept the token")
	}
}

func TestTokenOriginScope(t *testing.T) {
	e := sandboxEnv(t)
	b, _, _ := e.sandboxViewer("anna")
	tok := mustToken(t, b, map[string]any{"kind": "widget", "origin": "plugin:sim"})
	if resp, body := sandboxGet(t, e, "/sandbox/"+tok+"/assets/ui/gauge.js"); resp.StatusCode != 200 || body != "gauge-sim" {
		t.Fatalf("own asset: %d %q", resp.StatusCode, body)
	}
	// "other" exists and has the same file, but the token is for "sim".
	for _, p := range []string{"/assets/../other/ui/gauge.js", "/assets/other/ui/gauge.js", "/assets/ui/missing.js",
		"/assets/../../api/v1/me", "/nothing"} {
		if resp, body := sandboxGet(t, e, "/sandbox/"+tok+p); resp.StatusCode != 404 || strings.Contains(body, "other") {
			t.Fatalf("%s: %d %q", p, resp.StatusCode, body)
		}
	}
	// A package token reaches that package's files only.
	admin, _ := e.signedIn("admin", true)
	if r := admin.upload("package", widgetZip(t, testWidgetManifest, map[string]string{"i18n/de.json": `{"a":"b"}`})); r.status != 200 {
		t.Fatalf("upload: %d %s", r.status, r.raw)
	}
	ptok := mustToken(t, b, map[string]any{"kind": "widget", "origin": "package:weather"})
	if resp, body := sandboxGet(t, e, "/sandbox/"+ptok+"/assets/widget.js"); resp.StatusCode != 200 || !strings.Contains(body, "x-weather-card") {
		t.Fatalf("package asset: %d %q", resp.StatusCode, body)
	}
	if resp, _ := sandboxGet(t, e, "/sandbox/"+ptok+"/assets/ui/gauge.js"); resp.StatusCode != 404 {
		t.Fatalf("plugin file under package token: %d", resp.StatusCode)
	}
	if resp, _ := sandboxGet(t, e, "/sandbox/"+ptok+"/assets/widget.yaml"); resp.StatusCode != 404 {
		t.Fatalf("manifest under package token: %d", resp.StatusCode)
	}
	// Rights are checked when the file is fetched: a page file needs page
	// rights, which a widget token's user without grants lacks.
	nobody, _ := e.signedIn("nobody", false)
	wtok := mustToken(t, nobody, map[string]any{"kind": "widget", "origin": "plugin:sim"})
	if resp, _ := sandboxGet(t, e, "/sandbox/"+wtok+"/assets/ui/status.js"); resp.StatusCode != 404 {
		t.Fatalf("page file without page rights: %d", resp.StatusCode)
	}
	if resp, _ := sandboxGet(t, e, "/sandbox/"+wtok+"/assets/ui/gauge.js"); resp.StatusCode != 200 {
		t.Fatalf("widget script without page rights: %d", resp.StatusCode)
	}
	// Disabling the plugin ends the widget script, too.
	if err := e.plugins.Disable(context.Background(), "sim"); err != nil {
		t.Fatal(err)
	}
	if resp, _ := sandboxGet(t, e, "/sandbox/"+wtok+"/assets/ui/gauge.js"); resp.StatusCode != 404 {
		t.Fatalf("widget script of a disabled plugin: %d", resp.StatusCode)
	}
}

func TestSnapshotOnlyBoundCaps(t *testing.T) {
	e := sandboxEnv(t)
	e.plugins.snapshot, e.plugins.snapshotType = []byte("PNG"), "image/png"
	b, uid, caps := e.sandboxViewer("anna")
	cam := caps["cam-anna.c"]
	// A second camera the user may see, but not bound into the token.
	dev2, caps2 := e.simDevice("cam2", capOf("cam2.c", "camera", devices.CapCamera))
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetDevice, TargetID: dev2, Level: policy.LevelView})
	tok := mustToken(t, b, map[string]any{"kind": "widget", "origin": "plugin:sim", "capability_ids": []string{cam}})

	resp, body := sandboxGet(t, e, "/sandbox/"+tok+"/snapshot/"+cam)
	if resp.StatusCode != 200 || body != "PNG" || resp.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("bound snapshot: %d %q", resp.StatusCode, body)
	}
	if resp.Header.Get("Access-Control-Allow-Origin") != "null" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("snapshot headers %v", resp.Header)
	}
	if resp, _ := sandboxGet(t, e, "/sandbox/"+tok+"/snapshot/"+caps2["cam2.c"]); resp.StatusCode != 404 {
		t.Fatalf("unbound snapshot: %d", resp.StatusCode)
	}
	// A page token binds no capabilities.
	ptok := mustToken(t, b, map[string]any{"kind": "page", "origin": "plugin:sim"})
	if resp, _ := sandboxGet(t, e, "/sandbox/"+ptok+"/snapshot/"+cam); resp.StatusCode != 404 {
		t.Fatalf("snapshot under a page token: %d", resp.StatusCode)
	}
	// Revoking the grant ends the bound snapshot (checked per request).
	grants, err := e.grants.ListForSubject(context.Background(), policy.Subject{UserID: uid})
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range grants {
		if err := e.grants.Delete(context.Background(), g.ID); err != nil {
			t.Fatal(err)
		}
	}
	for deadline := time.Now().Add(5 * time.Second); ; {
		resp, _ := sandboxGet(t, e, "/sandbox/"+tok+"/snapshot/"+cam)
		if resp.StatusCode == 404 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("snapshot after the grant was revoked: %d", resp.StatusCode)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestFrameHeaders(t *testing.T) {
	e := sandboxEnv(t)
	b, _, _ := e.sandboxViewer("anna")
	tok := mustToken(t, b, map[string]any{"kind": "page", "origin": "plugin:sim"})
	base := e.srv.URL + "/sandbox/" + tok + "/"
	wantCSP := "sandbox allow-scripts; default-src 'none'; script-src " + base + "; style-src " + base +
		" 'unsafe-inline'; img-src " + base + " data: blob:; font-src " + base + "; connect-src 'none'; frame-ancestors 'self'"

	resp, body := sandboxGet(t, e, "/sandbox/"+tok+"/frame.html")
	if resp.StatusCode != 200 || body != `<!doctype html><meta charset=utf-8><script type=module src="runtime.js"></script>` {
		t.Fatalf("frame: %d %q", resp.StatusCode, body)
	}
	check := func(what string, resp *http.Response, ctype string) {
		t.Helper()
		h := resp.Header
		if got := h.Get("Content-Security-Policy"); got != wantCSP {
			t.Errorf("%s CSP\n got %q\nwant %q", what, got, wantCSP)
		}
		for k, want := range map[string]string{"Access-Control-Allow-Origin": "null", "X-Content-Type-Options": "nosniff",
			"Cache-Control": "private, no-store", "Referrer-Policy": "no-referrer", "Content-Type": ctype, "X-Frame-Options": ""} {
			if got := h.Get(k); got != want {
				t.Errorf("%s %s = %q, want %q", what, k, got, want)
			}
		}
		if h.Get("Set-Cookie") != "" {
			t.Errorf("%s sets a cookie", what)
		}
	}
	check("frame.html", resp, "text/html; charset=utf-8")
	resp, body = sandboxGet(t, e, "/sandbox/"+tok+"/runtime.js")
	if resp.StatusCode != 200 || body != testRuntime {
		t.Fatalf("runtime: %d %q", resp.StatusCode, body)
	}
	check("runtime.js", resp, "text/javascript; charset=utf-8")
	// Assets: ACAO null; non-scripts stay inert documents.
	resp, _ = sandboxGet(t, e, "/sandbox/"+tok+"/assets/ui/logo.svg")
	if resp.StatusCode != 200 || resp.Header.Get("Access-Control-Allow-Origin") != "null" ||
		!strings.HasPrefix(resp.Header.Get("Content-Security-Policy"), "sandbox; default-src 'none'") ||
		resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("svg asset: %d %v", resp.StatusCode, resp.Header)
	}
	// The core ignores cookies under /sandbox/: no token, no frame.
	if r := b.do("GET", "/sandbox/x/frame.html", nil); r.status != 404 || r.header.Get("Access-Control-Allow-Origin") != "null" {
		t.Fatalf("frame without token, with cookie: %d", r.status)
	}
	// Without a runtime build the runtime is a 404, the frame still loads.
	e.handler.s.sandboxRuntime = func() ([]byte, bool) { return nil, false }
	if resp, _ := sandboxGet(t, e, "/sandbox/"+tok+"/runtime.js"); resp.StatusCode != 404 {
		t.Fatalf("missing runtime: %d", resp.StatusCode)
	}
	// Only GET and HEAD.
	if resp, _ := rawDo(t, e, "POST", "", "/sandbox/"+tok+"/frame.html", "Origin", e.srv.URL); resp.StatusCode == 200 {
		t.Fatal("POST to the frame answered 200")
	}
}

func TestNonSandboxResponsesDenyFraming(t *testing.T) {
	e := sandboxEnv(t)
	b, _, caps := e.sandboxViewer("anna")
	e.plugins.snapshot, e.plugins.snapshotType = []byte("PNG"), "image/png"
	admin, _ := e.signedIn("admin", true)
	if r := admin.upload("package", widgetZip(t, testWidgetManifest, map[string]string{"i18n/de.json": `{"a":"b"}`})); r.status != 200 {
		t.Fatalf("upload: %d %s", r.status, r.raw)
	}
	for _, tc := range []struct {
		who  *browser
		path string
	}{
		{b, "/api/v1/me"},
		{b, "/api/v1/plugins"},
		{b, "/api/v1/plugins/sim/assets/ui/status.js"},
		{b, "/api/v1/plugins/sim/assets/ui/logo.svg"},
		{b, "/api/v1/widgets/weather/assets/widget.js"},
		{b, "/api/v1/widgets/weather/assets/i18n/de.json"},
		{b, "/api/v1/capabilities/" + caps["cam-anna.c"] + "/snapshot"},
		{b, "/api/v1/unknown"},
		{b, "/"},
		{b, "/dashboards/home"},
		{b, "/sandbox%2Fx/frame.html"},
	} {
		r := tc.who.do("GET", tc.path, nil)
		csp := r.header.Get("Content-Security-Policy")
		if cspDirective(csp, "frame-ancestors") != "frame-ancestors 'none'" || r.header.Get("X-Frame-Options") != "DENY" {
			t.Errorf("%s (%d): CSP %q, XFO %q", tc.path, r.status, csp, r.header.Get("X-Frame-Options"))
		}
		if r.header.Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%s: ACAO %q", tc.path, r.header.Get("Access-Control-Allow-Origin"))
		}
	}
}

// TestAppResponsesKeepTheirFraming: an app-proxied response on an app
// origin keeps the proxy's frame-ancestors (the platform) and gets no
// X-Frame-Options from the core (Ruling R3).
func TestAppResponsesKeepTheirFraming(t *testing.T) {
	apps := &fakeApps{host: "kuma.example.org", handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "frame-ancestors http://platform.example")
		_, _ = io.WriteString(w, "app")
	})}
	e := newEnv(t, func(d *Deps) { d.Apps = apps })
	for _, p := range []string{"/", "/api/v1/me", "/sandbox/x/frame.html"} {
		resp, body := rawDo(t, e, "GET", "kuma.example.org", p)
		if body != "app" || resp.Header.Get("X-Frame-Options") != "" ||
			resp.Header.Values("Content-Security-Policy")[0] != "frame-ancestors http://platform.example" ||
			len(resp.Header.Values("Content-Security-Policy")) != 1 || resp.Header.Get("Access-Control-Allow-Origin") != "" {
			t.Fatalf("%s: %q %v", p, body, resp.Header)
		}
	}
}

func TestTokenRequiresRight(t *testing.T) {
	e := sandboxEnv(t)
	viewer, _, caps := e.sandboxViewer("anna")
	nobody, _ := e.signedIn("nobody", false)
	cam := caps["cam-anna.c"]
	// A market plugin that is not enabled: its widgets are not listed.
	e.plugins.addPlugin(plugins.PluginStatus{ID: "disabled", Origin: plugins.OriginMarket, Manifest: marketManifest("disabled")})

	for _, tc := range []struct {
		name string
		b    *browser
		body map[string]any
		want int
	}{
		{"page with rights", viewer, map[string]any{"kind": "page", "origin": "plugin:sim"}, 200},
		{"named page with rights", viewer, map[string]any{"kind": "page", "origin": "plugin:sim", "page": "status"}, 200},
		{"page without rights", nobody, map[string]any{"kind": "page", "origin": "plugin:sim"}, 404},
		{"unknown page", viewer, map[string]any{"kind": "page", "origin": "plugin:sim", "page": "nope"}, 404},
		{"unknown plugin", viewer, map[string]any{"kind": "page", "origin": "plugin:nope"}, 404},
		{"page of a package", viewer, map[string]any{"kind": "page", "origin": "package:weather"}, 400},
		{"widget of everybody", nobody, map[string]any{"kind": "widget", "origin": "plugin:sim"}, 200},
		{"named widget", nobody, map[string]any{"kind": "widget", "origin": "plugin:sim", "widget_type": "p-sim-gauge"}, 200},
		{"unknown widget", nobody, map[string]any{"kind": "widget", "origin": "plugin:sim", "widget_type": "p-sim-nope"}, 404},
		{"widget of a disabled plugin", viewer, map[string]any{"kind": "widget", "origin": "plugin:disabled"}, 404},
		{"unknown package", viewer, map[string]any{"kind": "widget", "origin": "package:nope"}, 404},
		{"visible capability", viewer, map[string]any{"kind": "widget", "origin": "plugin:sim", "capability_ids": []string{cam}}, 200},
		{"invisible capability", nobody, map[string]any{"kind": "widget", "origin": "plugin:sim", "capability_ids": []string{cam}}, 404},
		{"unknown capability", viewer, map[string]any{"kind": "widget", "origin": "plugin:sim", "capability_ids": []string{"nope"}}, 404},
		{"capabilities on a page", viewer, map[string]any{"kind": "page", "origin": "plugin:sim", "capability_ids": []string{cam}}, 400},
		{"bad kind", viewer, map[string]any{"kind": "app", "origin": "plugin:sim"}, 400},
		{"bad origin", viewer, map[string]any{"kind": "page", "origin": "sim"}, 400},
	} {
		if _, r := issueToken(t, tc.b, tc.body); r.status != tc.want {
			t.Errorf("%s: %d %s", tc.name, r.status, r.raw)
		}
	}
	// Anonymous callers and API tokens get none.
	if _, r := issueToken(t, e.browser(), map[string]any{"kind": "widget", "origin": "plugin:sim"}); r.status != 401 {
		t.Fatalf("anonymous: %d", r.status)
	}
}

func TestWidgetListSandboxedFlag(t *testing.T) {
	e := sandboxEnv(t)
	b, _, _ := e.sandboxViewer("anna")
	bm := marketManifest("hand")
	e.plugins.addPlugin(plugins.PluginStatus{ID: "hand", Origin: plugins.OriginManual, Enabled: true, Manifest: bm})
	admin, _ := e.signedIn("admin", true)
	if r := admin.upload("package", widgetZip(t, testWidgetManifest, nil)); r.status != 200 {
		t.Fatalf("upload: %d %s", r.status, r.raw)
	}
	want := map[string]bool{"p-sim-gauge": true, "p-other-gauge": true, "p-hand-gauge": false, "x-weather": true}
	r := b.do("GET", "/api/v1/widgets", nil)
	got := map[string]bool{}
	for _, w := range listOf(r, "widgets") {
		s, ok := w["sandboxed"].(bool)
		if !ok {
			t.Fatalf("no sandboxed flag: %v", w)
		}
		got[w["type"].(string)] = s
	}
	for k, v := range want {
		if g, ok := got[k]; !ok || g != v {
			t.Errorf("%s: sandboxed %v (listed %v), want %v", k, g, ok, v)
		}
	}
	// The plugin page list says so per plugin.
	r = b.do("GET", "/api/v1/plugins", nil)
	for _, p := range listOf(r, "plugins") {
		if p["plugin_id"] == "sim" && p["sandboxed"] != true {
			t.Errorf("sim not sandboxed: %v", p)
		}
	}
	r = admin.do("GET", "/api/v1/plugins", nil)
	seen := false
	for _, p := range listOf(r, "plugins") {
		if p["plugin_id"] == "hand" {
			seen = true
			if p["sandboxed"] != false {
				t.Errorf("hand-placed plugin sandboxed: %v", p)
			}
		}
	}
	if !seen {
		t.Fatal("hand-placed plugin not listed for the admin")
	}
}
