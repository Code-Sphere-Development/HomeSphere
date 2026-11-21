package api

import (
	"net/http"
	"strings"
	"testing"
)

func TestMQTTAccountsAdminOnly(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.adminBrowser("admin")
	e.user("anna", pw, false)
	anna := e.browser()
	anna.login("anna", pw)
	anon := e.browser()
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/v1/admin/mqtt/accounts"},
		{"POST", "/api/v1/admin/mqtt/accounts"},
		{"PATCH", "/api/v1/admin/mqtt/accounts/x"},
		{"DELETE", "/api/v1/admin/mqtt/accounts/x"},
		{"GET", "/api/v1/admin/mqtt/status"},
	} {
		var body any
		if c.method == "POST" {
			body = map[string]any{"username": "z2m", "password": "long-enough-pw1"}
		}
		if r := anna.do(c.method, c.path, body); r.status != http.StatusForbidden {
			t.Errorf("non-admin %s %s: %d", c.method, c.path, r.status)
		}
		if r := anon.do(c.method, c.path, body); r.status != http.StatusUnauthorized {
			t.Errorf("anonymous %s %s: %d", c.method, c.path, r.status)
		}
	}
	list, _ := admin.do("GET", "/api/v1/admin/mqtt/accounts", nil).body["accounts"].([]any)
	if len(list) != 0 {
		t.Fatalf("non-admin POST created an account: %v", list)
	}
}

func TestMQTTAccountPasswordNeverReturned(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.adminBrowser("admin")
	const secret = "s3cret-password-xyz"
	r := admin.do("POST", "/api/v1/admin/mqtt/accounts", map[string]any{
		"username": "z2m-remote", "password": secret,
		"acl": []map[string]any{{"pattern": "zigbee2mqtt/#", "read": true, "write": false}}})
	if r.status != http.StatusCreated {
		t.Fatalf("create: %d %s", r.status, r.raw)
	}
	id, _ := r.body["id"].(string)
	all := string(r.raw)
	r = admin.do("PATCH", "/api/v1/admin/mqtt/accounts/"+id, map[string]any{"password": secret + "2"})
	if r.status != http.StatusOK {
		t.Fatalf("patch: %d %s", r.status, r.raw)
	}
	all += string(r.raw)
	r = admin.do("GET", "/api/v1/admin/mqtt/accounts", nil)
	all += string(r.raw)
	for _, bad := range []string{secret, "password", "argon2"} {
		if strings.Contains(all, bad) {
			t.Fatalf("response contains %q: %s", bad, all)
		}
	}
	// Neither the audit log.
	for _, en := range e.auditEntries() {
		if strings.Contains(strings.ToLower(en.Action+en.TargetName), secret) {
			t.Fatal("audit contains password")
		}
		if d, ok := en.Details.(map[string]any); ok {
			for k, v := range d {
				if s, ok := v.(string); ok && strings.Contains(s, secret) || k == "password" {
					t.Fatalf("audit details leak the password: %v", d)
				}
			}
		}
	}
}

func TestMQTTAccountsListSortedAndAudited(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.adminBrowser("admin")
	ids := map[string]string{}
	for _, n := range []string{"zeta", "alpha", "mid"} {
		r := admin.do("POST", "/api/v1/admin/mqtt/accounts", map[string]any{"username": n, "password": "long-enough-pw1"})
		if r.status != http.StatusCreated {
			t.Fatalf("create %s: %d %s", n, r.status, r.raw)
		}
		ids[n], _ = r.body["id"].(string)
	}
	var got []string
	for _, a := range admin.do("GET", "/api/v1/admin/mqtt/accounts", nil).body["accounts"].([]any) {
		got = append(got, a.(map[string]any)["username"].(string))
	}
	if strings.Join(got, ",") != "alpha,mid,zeta" {
		t.Fatalf("order %v", got)
	}
	if r := admin.do("POST", "/api/v1/admin/mqtt/accounts", map[string]any{"username": "alpha", "password": "long-enough-pw1"}); r.status != http.StatusConflict {
		t.Fatalf("duplicate: %d", r.status)
	}
	if r := admin.do("POST", "/api/v1/admin/mqtt/accounts", map[string]any{"username": "x", "password": "short"}); r.status != http.StatusBadRequest {
		t.Fatalf("short password: %d", r.status)
	}
	if r := admin.do("POST", "/api/v1/admin/mqtt/accounts", map[string]any{"username": "y", "password": "long-enough-pw1",
		"acl": []map[string]any{{"pattern": "a/#/b", "read": true}}}); r.status != http.StatusBadRequest {
		t.Fatalf("bad pattern: %d", r.status)
	}
	if r := admin.do("PATCH", "/api/v1/admin/mqtt/accounts/"+ids["mid"], map[string]any{
		"acl": []map[string]any{{"pattern": "a/#", "read": true, "write": true}}}); r.status != http.StatusOK {
		t.Fatalf("patch acl: %d %s", r.status, r.raw)
	}
	if r := admin.do("PATCH", "/api/v1/admin/mqtt/accounts/nope", map[string]any{"password": "long-enough-pw1"}); r.status != http.StatusNotFound {
		t.Fatalf("patch missing: %d", r.status)
	}
	if r := admin.do("DELETE", "/api/v1/admin/mqtt/accounts/"+ids["zeta"], nil); r.status != http.StatusNoContent {
		t.Fatalf("delete: %d", r.status)
	}
	if r := admin.do("DELETE", "/api/v1/admin/mqtt/accounts/"+ids["zeta"], nil); r.status != http.StatusNotFound {
		t.Fatalf("delete twice: %d", r.status)
	}
	seen := map[string]bool{}
	for _, en := range e.auditEntries() {
		seen[en.Action] = true
	}
	for _, a := range []string{"mqtt.account.create", "mqtt.account.update", "mqtt.account.delete"} {
		if !seen[a] {
			t.Errorf("no audit entry %s", a)
		}
	}
}

func TestMQTTStatus(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.adminBrowser("admin")
	r := admin.do("GET", "/api/v1/admin/mqtt/status", nil)
	if r.status != http.StatusOK {
		t.Fatalf("%d %s", r.status, r.raw)
	}
	if r.body["enabled"] != true || r.body["lan_enabled"] != false || r.body["lan_port"] != float64(1883) ||
		r.body["connections"] != float64(0) || r.body["local_url"] == "" {
		t.Fatalf("status %v", r.body)
	}
}
