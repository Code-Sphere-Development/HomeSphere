package identity

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func TestUserExtraEmails(t *testing.T) {
	s, _, db := newSvc(t)
	ctx := context.Background()
	anna := mustUser(t, s, NewUser{Username: "anna", Email: "anna@example.org"})
	ben := mustUser(t, s, NewUser{Username: "ben", Email: "ben@example.org"})

	// Stored lower-case, trimmed, de-duplicated, sorted; empty entries dropped.
	got, err := s.SetUserEmails(ctx, anna.ID, []string{" Z@Example.org", "a2@example.org", "z@example.ORG", ""})
	if err != nil || fmt.Sprint(got) != "[a2@example.org z@example.org]" {
		t.Fatalf("set: %v %v", got, err)
	}
	u, err := s.GetUser(ctx, anna.ID)
	if err != nil || fmt.Sprint(u.Emails) != "[a2@example.org z@example.org]" {
		t.Fatalf("get: %v %v", u.Emails, err)
	}
	all, _ := s.ListUsers(ctx)
	for _, x := range all {
		if x.ID == anna.ID && len(x.Emails) != 2 {
			t.Fatalf("list: %v", x.Emails)
		}
	}

	// Conflicts: another user's primary or extra (case-insensitive), own primary.
	for _, c := range []string{"ANNA@example.org", "Ben@Example.org", "Z@example.org"} {
		if _, err := s.SetUserEmails(ctx, ben.ID, []string{c}); !errors.Is(err, ErrDuplicateEmail) {
			t.Errorf("extra %q for ben: %v", c, err)
		}
	}
	if _, err := s.SetUserEmails(ctx, anna.ID, []string{"anna@EXAMPLE.org"}); !errors.Is(err, ErrDuplicateEmail) {
		t.Errorf("own primary as extra: %v", err)
	}
	// A failed set leaves the old list.
	if u, _ := s.GetUser(ctx, anna.ID); len(u.Emails) != 2 {
		t.Fatalf("list changed by failed set: %v", u.Emails)
	}
	// Primary conflicts with another user's extra: profile, update, create.
	x := "z@example.org"
	if err := s.UpdateProfile(ctx, ben.ID, "", "", &x); !errors.Is(err, ErrDuplicateEmail) {
		t.Fatalf("profile primary vs extra: %v", err)
	}
	ben.Email = "A2@example.org"
	if err := s.UpdateUser(ctx, ben); !errors.Is(err, ErrDuplicateEmail) {
		t.Fatalf("update primary vs extra: %v", err)
	}
	if _, err := s.CreateUser(ctx, NewUser{Username: "new", Email: "z@example.org"}); !errors.Is(err, ErrDuplicateEmail) {
		t.Fatalf("create primary vs extra: %v", err)
	}
	// Promoting an own extra to primary removes the extra entry.
	p := "z@example.org"
	if err := s.UpdateProfile(ctx, anna.ID, "", "", &p); err != nil {
		t.Fatal(err)
	}
	if u, _ := s.GetUser(ctx, anna.ID); u.Email != "z@example.org" || fmt.Sprint(u.Emails) != "[a2@example.org]" {
		t.Fatalf("after promote: %q %v", u.Email, u.Emails)
	}
	// Limits and validation.
	many := make([]string, MaxExtraEmails+1)
	for i := range many {
		many[i] = fmt.Sprintf("m%d@example.org", i)
	}
	if _, err := s.SetUserEmails(ctx, ben.ID, many); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("too many: %v", err)
	}
	if _, err := s.SetUserEmails(ctx, ben.ID, []string{"nope"}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("invalid: %v", err)
	}
	if _, err := s.SetUserEmails(ctx, "missing", nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown user: %v", err)
	}
	// Clearing works; cascade on user deletion.
	if _, err := s.SetUserEmails(ctx, anna.ID, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetUserEmails(ctx, ben.ID, []string{"b2@example.org"}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteUser(ctx, ben.ID); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM user_emails`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("rows after delete: %d %v", n, err)
	}
	// The unique index also guards the table itself, case-insensitively.
	if _, err := db.ExecContext(ctx, `INSERT INTO user_emails(user_id, email, created_at) VALUES (?, 'Q@x.org', 'x')`, anna.ID); err != nil {
		t.Fatal(err)
	}
	other := mustUser(t, s, NewUser{Username: "other"})
	if _, err := db.ExecContext(ctx, `INSERT INTO user_emails(user_id, email, created_at) VALUES (?, 'q@X.org', 'x')`, other.ID); err == nil {
		t.Fatal("case-insensitive duplicate accepted by the index")
	}
}
