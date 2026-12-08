package tasks

import (
	"testing"

	"smarthome/internal/provider"
)

func TestMatchUsesAdditionalAddresses(t *testing.T) {
	d := &userDir{users: []dirUser{
		{id: "anna", name: "Anna", username: "anna", email: "anna@example.org", extra: []string{"a.mueller@corp.example"}},
		{id: "ben", name: "Ben", username: "ben", extra: []string{"ben@home.example"}}, // only an additional address
		{id: "mallory", name: "Mallory", username: "ben@home.example"},
		{id: "nomail", name: "No", username: "nomail@x.example"},
	}}
	if got := d.match("A.Mueller@CORP.example", ""); got != "anna" {
		t.Fatalf("additional address: %q", got)
	}
	// Ben has an address (only an extra), so mallory's look-alike user name
	// does not compete.
	if got := d.match("ben@home.example", ""); got != "ben" {
		t.Fatalf("extra-only user: %q", got)
	}
	if got := d.match("nomail@x.example", ""); got != "nomail" {
		t.Fatalf("username fallback: %q", got)
	}
	// Several users with the address stop the matching.
	d.users = append(d.users, dirUser{id: "dup", name: "Dup", username: "dup", extra: []string{"anna@example.org"}})
	if got := d.match("anna@example.org", "Anna"); got != "" {
		t.Fatalf("ambiguous address must not match: %q", got)
	}
}

func TestAutoAssignViaAdditionalAddress(t *testing.T) {
	f := newAssignFixture(t)
	f.exec(`INSERT INTO user_emails(user_id, email, created_at) VALUES ('u-clara', 'clara@private.example', 'x')`)
	l := f.adopt("l1")
	got := f.report(l, &provider.TaskAssignee{Email: "Clara@Private.example"})
	if got.AssigneeID != "u-clara" || got.NeedsAssignment {
		t.Fatalf("task %+v", got)
	}
}
