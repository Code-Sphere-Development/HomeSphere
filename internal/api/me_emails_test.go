package api

import (
	"fmt"
	"strings"
	"testing"
)

func TestMeEmails(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	anna, annaID := e.signedIn("anna", false)
	ben, benID := e.signedIn("ben", false)

	if r := anna.do("PATCH", "/api/v1/me", map[string]string{"email": "anna@example.org"}); r.status != 200 {
		t.Fatalf("primary: %d %s", r.status, r.raw)
	}
	r := anna.do("GET", "/api/v1/me", nil)
	if list, ok := r.body["emails"].([]any); !ok || len(list) != 0 {
		t.Fatalf("emails must be an empty list: %s", r.raw)
	}
	r = anna.do("PUT", "/api/v1/me/emails", map[string]any{"emails": []string{" Work@Corp.example", "a2@example.org"}})
	if r.status != 200 || fmt.Sprint(r.body["emails"]) != "[a2@example.org work@corp.example]" || r.body["email"] != "anna@example.org" {
		t.Fatalf("put: %d %s", r.status, r.raw)
	}
	if r := anna.do("GET", "/api/v1/me", nil); fmt.Sprint(r.body["emails"]) != "[a2@example.org work@corp.example]" {
		t.Fatalf("me: %s", r.raw)
	}
	// Conflicts: another user's extra, another user's primary, own primary.
	for _, c := range []string{"WORK@corp.example", "anna@example.org"} {
		r := ben.do("PUT", "/api/v1/me/emails", map[string]any{"emails": []string{c}})
		if r.status != 409 || !strings.Contains(string(r.raw), "email_taken") {
			t.Fatalf("%q: %d %s", c, r.status, r.raw)
		}
	}
	if r := anna.do("PUT", "/api/v1/me/emails", map[string]any{"emails": []string{"ANNA@example.org"}}); r.status != 409 {
		t.Fatalf("own primary: %d", r.status)
	}
	// A primary that is another user's extra address is taken, too.
	if r := ben.do("PATCH", "/api/v1/me", map[string]string{"email": "work@corp.example"}); r.status != 409 {
		t.Fatalf("primary vs extra: %d %s", r.status, r.raw)
	}
	// Validation: bad address, too many, unknown fields.
	if r := ben.do("PUT", "/api/v1/me/emails", map[string]any{"emails": []string{"nope"}}); r.status != 400 {
		t.Fatalf("invalid: %d", r.status)
	}
	many := make([]string, 11)
	for i := range many {
		many[i] = fmt.Sprintf("m%d@example.org", i)
	}
	if r := ben.do("PUT", "/api/v1/me/emails", map[string]any{"emails": many}); r.status != 400 {
		t.Fatalf("too many: %d", r.status)
	}
	// Admin: view, replace, conflict, clear.
	if r := admin.do("GET", "/api/v1/admin/users/"+annaID, nil); fmt.Sprint(r.body["emails"]) != "[a2@example.org work@corp.example]" {
		t.Fatalf("admin view: %s", r.raw)
	}
	if r := admin.do("PATCH", "/api/v1/admin/users/"+benID, map[string]any{"emails": []string{"a2@example.org"}}); r.status != 409 {
		t.Fatalf("admin conflict: %d %s", r.status, r.raw)
	}
	if r := admin.do("PATCH", "/api/v1/admin/users/"+benID, map[string]any{"emails": []string{"b2@example.org"}}); r.status != 200 || fmt.Sprint(r.body["emails"]) != "[b2@example.org]" {
		t.Fatalf("admin set: %d %s", r.status, r.raw)
	}
	if r := admin.do("PATCH", "/api/v1/admin/users/"+benID, map[string]any{"emails": []string{}}); r.status != 200 || fmt.Sprint(r.body["emails"]) != "[]" {
		t.Fatalf("admin clear: %d %s", r.status, r.raw)
	}
	// Other users' addresses are never sent to non-admins.
	for _, path := range []string{"/api/v1/tasks/users", "/api/v1/auth/state"} {
		if r := ben.do("GET", path, nil); strings.Contains(string(r.raw), "work@corp.example") {
			t.Fatalf("%s leaks an address: %s", path, r.raw)
		}
	}
}
