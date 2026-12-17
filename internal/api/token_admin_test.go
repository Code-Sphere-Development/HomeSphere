package api

import (
	"context"
	"net/http"
	"smarthome/internal/plugins"
	"sort"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/identity"
)

// adminTokenEnv has an administrator browser, a second administrator (so
// the first can be demoted) and a client without cookies for bearer calls.
type adminTokenEnv struct {
	e     *env
	admin *browser
	user  identity.User
	api   *browser
}

func newAdminTokenEnv(t *testing.T) adminTokenEnv {
	t.Helper()
	e := newEnv(t)
	admin, u := e.adminBrowser("admin")
	e.user("second", pw, true)
	api := e.browser()
	api.origin = ""
	return adminTokenEnv{e: e, admin: admin, user: u, api: api}
}

// token creates a token for the administrator through the API.
func (x adminTokenEnv) token(t *testing.T, scope map[string]any) string {
	t.Helper()
	r := x.admin.do("POST", "/api/v1/admin/tokens", map[string]any{"user_id": x.user.ID, "name": "t", "scope": scope})
	if r.status != http.StatusCreated {
		t.Fatalf("create token %v: %d %s", scope, r.status, r.raw)
	}
	return r.body["token"].(string)
}

func TestAdminTokenAccess(t *testing.T) {
	t.Parallel()
	x := newAdminTokenEnv(t)
	plain := x.token(t, map[string]any{})
	adm := x.token(t, map[string]any{"admin": true})
	ro := x.token(t, map[string]any{"admin": true, "read_only": true})

	// Without the right: as before.
	if r := x.api.do("GET", "/api/v1/admin/users", nil, bearer(plain)...); r.status != 403 {
		t.Fatalf("token without right: %d %s", r.status, r.raw)
	}
	// With the right and an administrator as its user.
	if r := x.api.do("GET", "/api/v1/admin/users", nil, bearer(adm)...); r.status != 200 {
		t.Fatalf("admin token GET: %d %s", r.status, r.raw)
	}
	r := x.api.do("POST", "/api/v1/admin/areas", map[string]any{"name": "Keller"}, bearer(adm)...)
	if r.status != http.StatusCreated && r.status != 200 {
		t.Fatalf("admin token POST: %d %s", r.status, r.raw)
	}
	// The change is audited for the token.
	found := false
	for _, a := range x.e.auditEntries() {
		if a.ActorKind == "token" && a.ActorID == x.user.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("token action not audited as token: %+v", x.e.auditEntries())
	}
	// Read-only: safe methods only.
	if r := x.api.do("GET", "/api/v1/admin/users", nil, bearer(ro)...); r.status != 200 {
		t.Fatalf("read-only admin token GET: %d %s", r.status, r.raw)
	}
	if r := x.api.do("POST", "/api/v1/admin/areas", map[string]any{"name": "Dach"}, bearer(ro)...); r.status != 403 {
		t.Fatalf("read-only admin token POST: %d %s", r.status, r.raw)
	}
	// A token never manages tokens.
	for _, c := range []struct{ m, p string }{
		{"GET", "/api/v1/admin/tokens"}, {"POST", "/api/v1/admin/tokens"}, {"DELETE", "/api/v1/admin/tokens/x"},
	} {
		if r := x.api.do(c.m, c.p, map[string]any{"user_id": x.user.ID, "name": "n", "scope": map[string]any{"admin": true}}, bearer(adm)...); r.status != 403 {
			t.Errorf("admin token %s %s: %d %s", c.m, c.p, r.status, r.raw)
		}
	}
	// The recovery key and personal data stay with sessions.
	for _, c := range []struct{ m, p string }{
		{"POST", "/api/v1/admin/recovery-key"}, {"PATCH", "/api/v1/me"}, {"POST", "/api/v1/auth/logout"},
	} {
		if r := x.api.do(c.m, c.p, map[string]any{}, bearer(adm)...); r.status != 403 {
			t.Errorf("admin token %s %s: %d %s", c.m, c.p, r.status, r.raw)
		}
	}

	// The user loses the role: the token stops working at once.
	u, err := x.e.ids.GetUser(context.Background(), x.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	u.IsAdmin = false
	if err := x.e.ids.UpdateUser(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	if r := x.api.do("GET", "/api/v1/admin/users", nil, bearer(adm)...); r.status != 403 {
		t.Fatalf("token of demoted user: %d %s", r.status, r.raw)
	}
	// A disabled user's token is no credential at all.
	u.IsAdmin, u.Disabled = true, true
	if err := x.e.ids.UpdateUser(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	if r := x.api.do("GET", "/api/v1/admin/users", nil, bearer(adm)...); r.status != 401 && r.status != 403 {
		t.Fatalf("token of disabled user: %d %s", r.status, r.raw)
	}
}

func TestAdminTokenGrantRules(t *testing.T) {
	t.Parallel()
	x := newAdminTokenEnv(t)
	// Not together with targets.
	r := x.admin.do("POST", "/api/v1/admin/tokens", map[string]any{"user_id": x.user.ID, "name": "t",
		"scope": map[string]any{"admin": true, "targets": []any{map[string]any{"kind": "all"}}}})
	if r.status != 400 {
		t.Fatalf("admin with targets: %d %s", r.status, r.raw)
	}
	// Not for a user who is no administrator (the right would be inert and
	// wake up with a later promotion).
	anna := x.e.user("anna", pw, false)
	r = x.admin.do("POST", "/api/v1/admin/tokens", map[string]any{"user_id": anna.ID, "name": "t", "scope": map[string]any{"admin": true}})
	if r.status != 400 {
		t.Fatalf("admin token for non-admin user: %d %s", r.status, r.raw)
	}
	// A non-administrator cannot create tokens at all, so no admin tokens.
	nb := x.e.browser()
	nb.login("anna", pw)
	if r := nb.do("POST", "/api/v1/admin/tokens", map[string]any{"user_id": anna.ID, "name": "t", "scope": map[string]any{"admin": true}}); r.status != 403 {
		t.Fatalf("non-admin grants admin token: %d %s", r.status, r.raw)
	}
	// The list shows the right.
	x.token(t, map[string]any{"admin": true})
	list := x.admin.do("GET", "/api/v1/admin/tokens", nil)
	tokens := list.body["tokens"].([]any)
	if len(tokens) != 1 || tokens[0].(map[string]any)["scope"].(map[string]any)["admin"] != true {
		t.Fatalf("list: %s", list.raw)
	}
}

// TestAdminTokenSweep calls every /admin route with an administration
// token: none may panic (the connection would break), and none may refuse
// it for being a token, except the session-only ones.
func TestAdminTokenSweep(t *testing.T) {
	t.Parallel()
	x := newAdminTokenEnv(t)
	adm := x.token(t, map[string]any{"admin": true})
	var routes []string
	err := chi.Walk(x.e.handler.s.apiRouter().(chi.Routes), func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if strings.HasPrefix(route, "/admin/") {
			routes = append(routes, method+" "+route)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(routes)
	if len(routes) < 50 {
		t.Fatalf("only %d admin routes found", len(routes))
	}
	for _, rt := range routes {
		method, route, _ := strings.Cut(rt, " ")
		path := "/api/v1" + route
		for strings.Contains(path, "{") {
			i, j := strings.Index(path, "{"), strings.Index(path, "}")
			path = path[:i] + "x" + path[j+1:]
		}
		path = strings.ReplaceAll(path, "*", "x")
		var body any
		if method != "GET" && method != "HEAD" && method != "DELETE" {
			body = map[string]any{}
		}
		r := x.api.do(method, path, body, bearer(adm)...)
		sessionOnly := strings.HasPrefix(route, "/admin/tokens") || route == "/admin/recovery-key"
		switch {
		case r.status == 500:
			t.Errorf("%s: %d %s", rt, r.status, r.raw)
		case sessionOnly && r.status != 403:
			t.Errorf("%s should stay session-only: %d %s", rt, r.status, r.raw)
		case !sessionOnly && (strings.Contains(string(r.raw), "administrators only") || strings.Contains(string(r.raw), "signed-in session is required")):
			t.Errorf("%s refused an administration token: %d %s", rt, r.status, r.raw)
		}
	}
}

// TestAdminTokenPluginActions: plugin actions are not split into reading
// and changing ones, so only a full admin token may run a plugin's admin
// actions; a read-only one may not.
func TestAdminTokenPluginActions(t *testing.T) {
	t.Parallel()
	x := newAdminTokenEnv(t)
	x.e.plugins.addPlugin(plugins.PluginStatus{ID: "sim", Name: simManifest().Name, Manifest: simManifest()})
	act := func(tok string) result {
		return x.api.do("POST", "/api/v1/plugins/sim/actions/trigger_event", map[string]any{"x": 1}, bearer(tok)...)
	}
	if r := act(x.token(t, map[string]any{"admin": true})); r.status != 200 {
		t.Fatalf("admin token: %d %s", r.status, r.raw)
	}
	if r := act(x.token(t, map[string]any{"admin": true, "read_only": true})); r.status != 403 {
		t.Fatalf("read-only admin token: %d %s", r.status, r.raw)
	}
	if r := act(x.token(t, map[string]any{})); r.status != 403 {
		t.Fatalf("token without the right: %d %s", r.status, r.raw)
	}
}
