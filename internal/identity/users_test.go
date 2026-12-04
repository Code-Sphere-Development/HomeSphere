package identity

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"smarthome/internal/events"
	"smarthome/internal/store"
)

func newSvc(t *testing.T) (*Service, *events.Bus, *store.DB) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "i.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	bus := events.New()
	return NewService(db, bus), bus, db
}

func mustUser(t *testing.T, s *Service, nu NewUser) User {
	t.Helper()
	u, err := s.CreateUser(context.Background(), nu)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestUsernameCaseInsensitiveUnique(t *testing.T) {
	s, _, _ := newSvc(t)
	mustUser(t, s, NewUser{Username: "Collin"})
	if _, err := s.CreateUser(context.Background(), NewUser{Username: "collin"}); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("want ErrDuplicate, got %v", err)
	}
}

func TestCannotRemoveLastAdmin(t *testing.T) {
	s, _, _ := newSvc(t)
	ctx := context.Background()
	admin := mustUser(t, s, NewUser{Username: "a", IsAdmin: true})
	// a disabled second admin does not count
	other := mustUser(t, s, NewUser{Username: "b", IsAdmin: true})
	other.Disabled = true
	if err := s.UpdateUser(ctx, other); err != nil {
		t.Fatal(err)
	}

	if err := s.DeleteUser(ctx, admin.ID); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("delete: %v", err)
	}
	d := admin
	d.Disabled = true
	if err := s.UpdateUser(ctx, d); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("disable: %v", err)
	}
	d = admin
	d.IsAdmin = false
	if err := s.UpdateUser(ctx, d); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("demote: %v", err)
	}
	// an active service admin does not count either
	mustUser(t, s, NewUser{Username: "svc", Kind: KindService, IsAdmin: true})
	if err := s.DeleteUser(ctx, admin.ID); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("delete with service admin: %v", err)
	}
	// with a second active admin, removal works
	mustUser(t, s, NewUser{Username: "c", IsAdmin: true})
	if err := s.DeleteUser(ctx, admin.ID); err != nil {
		t.Fatal(err)
	}
}

func TestDeleteRoleRemovesMemberships(t *testing.T) {
	s, _, db := newSvc(t)
	ctx := context.Background()
	u := mustUser(t, s, NewUser{Username: "u"})
	r, err := s.CreateRole(ctx, "Familie", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetUserRoles(ctx, u.ID, []string{r.ID}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetUser(ctx, u.ID); len(got.RoleIDs) != 1 {
		t.Fatalf("roles: %v", got.RoleIDs)
	}
	if err := s.DeleteRole(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM user_roles`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("user_roles count=%d err=%v", n, err)
	}
	if err := s.SetUserRoles(ctx, u.ID, []string{r.ID}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown role: %v", err)
	}
}

func TestServiceAccountCannotPasswordLogin(t *testing.T) {
	s, _, db := newSvc(t)
	ctx := context.Background()
	svc := mustUser(t, s, NewUser{Username: "bot", Kind: KindService, Password: "secret"})
	if _, err := s.Authenticate(ctx, "bot", "secret", ClientProof{}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("want ErrInvalidCredentials, got %v", err)
	}
	// even a hash forced into the row must not allow login
	h, _ := HashPassword("secret")
	if _, err := db.Exec(`UPDATE users SET password_hash=? WHERE id=?`, h, svc.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(ctx, "bot", "secret", ClientProof{}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("forced hash: %v", err)
	}
}

func TestAuthenticate(t *testing.T) {
	s, _, _ := newSvc(t)
	ctx := context.Background()
	u := mustUser(t, s, NewUser{Username: "Anna", Password: "pw1"})
	got, err := s.Authenticate(ctx, "anna", "pw1", ClientProof{})
	if err != nil || got.ID != u.ID {
		t.Fatalf("login: %+v %v", got, err)
	}
	for _, c := range [][2]string{{"anna", "bad"}, {"nobody", "pw1"}} {
		if _, err := s.Authenticate(ctx, c[0], c[1], ClientProof{}); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("%v: %v", c, err)
		}
	}
	u.Disabled = true
	mustUser(t, s, NewUser{Username: "adm", IsAdmin: true})
	if err := s.UpdateUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(ctx, "anna", "pw1", ClientProof{}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("disabled: %v", err)
	}
	if err := s.SetPassword(ctx, u.ID, "pw2"); err != nil {
		t.Fatal(err)
	}
	u.Disabled = false
	_ = s.UpdateUser(ctx, u)
	if _, err := s.Authenticate(ctx, "anna", "pw2", ClientProof{}); err != nil {
		t.Fatal(err)
	}
}

func TestPIN(t *testing.T) {
	s, _, _ := newSvc(t)
	ctx := context.Background()
	u := mustUser(t, s, NewUser{Username: "p"})
	if ok, err := s.CheckPIN(ctx, u.ID, "1234"); ok || err != nil {
		t.Fatalf("no pin: %v %v", ok, err)
	}
	if err := s.SetPIN(ctx, u.ID, "1234"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.CheckPIN(ctx, u.ID, "1234"); !ok {
		t.Fatal("correct pin rejected")
	}
	if ok, _ := s.CheckPIN(ctx, u.ID, "0000"); ok {
		t.Fatal("wrong pin accepted")
	}
	if _, err := s.CheckPIN(ctx, "missing", "1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
}

func TestListUsersSorted(t *testing.T) {
	s, _, _ := newSvc(t)
	mustUser(t, s, NewUser{Username: "z1", DisplayName: "bea"})
	mustUser(t, s, NewUser{Username: "b2", DisplayName: "Anna"})
	mustUser(t, s, NewUser{Username: "a2", DisplayName: "Anna"})
	mustUser(t, s, NewUser{Username: "c3", DisplayName: "Carl"})
	got, err := s.ListUsers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"a2", "b2", "z1", "c3"}
	for i, u := range got {
		if u.Username != want[i] {
			t.Fatalf("pos %d: got %s want %s", i, u.Username, want[i])
		}
	}
}

func TestListRolesSorted(t *testing.T) {
	s, _, _ := newSvc(t)
	ctx := context.Background()
	for _, n := range []string{"beta", "Alpha", "gamma"} {
		if _, err := s.CreateRole(ctx, n, false); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := s.ListRoles(ctx)
	if len(got) != 3 || got[0].Name != "Alpha" || got[1].Name != "beta" || got[2].Name != "gamma" {
		t.Fatalf("order: %+v", got)
	}
}

func TestRoleChangePublishesPolicyChanged(t *testing.T) {
	s, bus, _ := newSvc(t)
	ctx := context.Background()
	ch, cancel := bus.Subscribe(16, events.KindPolicyChanged)
	defer cancel()
	expect := func(step string) {
		t.Helper()
		select {
		case ev := <-ch:
			if ev.Kind != events.KindPolicyChanged {
				t.Fatalf("%s: kind %s", step, ev.Kind)
			}
		case <-time.After(time.Second):
			t.Fatalf("%s: no policy_changed event", step)
		}
	}
	r, _ := s.CreateRole(ctx, "r", false)
	expect("create")
	u := mustUser(t, s, NewUser{Username: "u"})
	expect("create user")
	_ = s.SetUserRoles(ctx, u.ID, []string{r.ID})
	expect("set roles")
	r.Require2FA = true
	_ = s.UpdateRole(ctx, r)
	expect("update")
	_ = s.DeleteRole(ctx, r.ID)
	expect("delete")
}

func TestUpdateProfileTouchesOnlyProfile(t *testing.T) {
	s, bus, _ := newSvc(t)
	ctx := context.Background()
	mustUser(t, s, NewUser{Username: "admin", IsAdmin: true})
	u := mustUser(t, s, NewUser{Username: "anna", IsAdmin: true})
	u.IsAdmin, u.Disabled = false, true // an admin demotes and disables anna
	if err := s.UpdateUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	ch, cancel := bus.Subscribe(4)
	defer cancel()
	if err := s.UpdateProfile(ctx, u.ID, "  Anna B. ", "en", nil); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetUser(ctx, u.ID)
	if got.DisplayName != "Anna B." || got.Locale != "en" || got.IsAdmin || !got.Disabled || got.Username != "anna" {
		t.Fatalf("after UpdateProfile: %+v", got)
	}
	select {
	case e := <-ch:
		t.Fatalf("UpdateProfile published %+v", e)
	default:
	}
	// Empty values keep the column.
	if err := s.UpdateProfile(ctx, u.ID, "", "de", nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetUser(ctx, u.ID); got.DisplayName != "Anna B." || got.Locale != "de" {
		t.Fatalf("partial update: %+v", got)
	}
	if err := s.UpdateProfile(ctx, u.ID, "x", "fr", nil); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("bad locale: %v", err)
	}
	if err := s.UpdateProfile(ctx, "nobody", "x", "de", nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown user: %v", err)
	}
}

func TestAdminsWithoutMFA(t *testing.T) {
	s, _, db := newSvc(t)
	ctx := context.Background()
	a1 := mustUser(t, s, NewUser{Username: "zora", IsAdmin: true})
	a2 := mustUser(t, s, NewUser{Username: "anna", IsAdmin: true})
	mustUser(t, s, NewUser{Username: "bert"})
	a3 := mustUser(t, s, NewUser{Username: "carl", IsAdmin: true})
	if _, err := db.Exec(`UPDATE users SET totp_secret = 'v1:x' WHERE id = ?`, a2.ID); err != nil {
		t.Fatal(err)
	}
	a3.Disabled = true
	if err := s.UpdateUser(ctx, a3); err != nil {
		t.Fatal(err)
	}
	got, err := s.AdminsWithoutMFA(ctx)
	if err != nil || len(got) != 1 || got[0].ID != a1.ID {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestUserEmail(t *testing.T) {
	s, _, _ := newSvc(t)
	ctx := context.Background()
	a := mustUser(t, s, NewUser{Username: "anna", Email: "  Anna@Example.org "})
	if a.Email != "anna@example.org" { // stored lower-case
		t.Fatalf("email %q", a.Email)
	}
	b := mustUser(t, s, NewUser{Username: "ben"})
	if b.Email != "" {
		t.Fatalf("no email expected, got %q", b.Email)
	}
	mustUser(t, s, NewUser{Username: "cleo"}) // several users without e-mail are fine
	for _, bad := range []string{"nope", "a@b", "Anna <a@b.de>", "a b@c.de", strings.Repeat("a", 250) + "@b.de"} {
		if _, err := NormalizeEmail(bad); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%q accepted: %v", bad, err)
		}
	}
	if _, err := s.CreateUser(ctx, NewUser{Username: "x", Email: "bad"}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("create with a bad address: %v", err)
	}
	// Unique ignoring case: create, profile and admin update.
	if _, err := s.CreateUser(ctx, NewUser{Username: "dup", Email: "ANNA@example.org"}); !errors.Is(err, ErrDuplicateEmail) {
		t.Fatalf("duplicate on create: %v", err)
	}
	dup := "anna@EXAMPLE.org"
	if err := s.UpdateProfile(ctx, b.ID, "", "", &dup); !errors.Is(err, ErrDuplicateEmail) {
		t.Fatalf("duplicate on profile: %v", err)
	}
	b.Email = dup
	if err := s.UpdateUser(ctx, b); !errors.Is(err, ErrDuplicateEmail) {
		t.Fatalf("duplicate on update: %v", err)
	}
	// Profile: set, keep (nil), remove (empty).
	mine := "ben@example.org"
	if err := s.UpdateProfile(ctx, b.ID, "", "", &mine); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateProfile(ctx, b.ID, "Ben B.", "", nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetUser(ctx, b.ID); got.Email != mine {
		t.Fatalf("kept: %q", got.Email)
	}
	empty := " "
	if err := s.UpdateProfile(ctx, b.ID, "", "", &empty); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetUser(ctx, b.ID); got.Email != "" {
		t.Fatalf("removed: %q", got.Email)
	}
}

func TestDeleteUserReleasesTasks(t *testing.T) {
	s, _, db := newSvc(t)
	ctx := context.Background()
	mustUser(t, s, NewUser{Username: "admin", IsAdmin: true})
	u := mustUser(t, s, NewUser{Username: "anna", DisplayName: "Anna Müller"})
	o := mustUser(t, s, NewUser{Username: "ben"})
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO task_lists(id, name, created_at, updated_at) VALUES ('l','L','x','x')`)
	ins := `INSERT INTO tasks(id, list_id, title, notes, assignee_id, rotation, assign_email, assign_source, created_at, updated_at)
		VALUES (?, 'l', ?, ?, ?, ?, ?, ?, 'x', 'x')`
	exec(ins, "t1", "assigned", "", u.ID, "", "anna@example.org", "k")
	exec(ins, "t2", "other", "", o.ID, "", "", "")
	exec(ins, "t3", "rot", "memo", nil, `["`+o.ID+`","`+u.ID+`"]`, "", "")
	exec(ins, "t4", "rot alone", "", nil, `["`+u.ID+`"]`, "", "")
	if err := s.DeleteUser(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	type row struct {
		assignee                    *string
		needs                       int
		name, email, rotation, note string
	}
	get := func(id string) row {
		var r row
		if err := db.QueryRowContext(ctx, `SELECT assignee_id, needs_assignment, assign_name, assign_email, rotation, notes FROM tasks WHERE id = ?`, id).
			Scan(&r.assignee, &r.needs, &r.name, &r.email, &r.rotation, &r.note); err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := get("t1"); r.assignee != nil || r.needs != 1 || r.name != "Anna Müller" || r.email != "" {
		t.Fatalf("t1 %+v", r)
	}
	if r := get("t2"); r.assignee == nil || *r.assignee != o.ID || r.needs != 0 {
		t.Fatalf("t2 %+v", r)
	}
	if r := get("t3"); r.rotation != `["`+o.ID+`"]` || r.note != "memo\n[Früherer Wechselplan: Anna Müller]" {
		t.Fatalf("t3 %+v", r)
	}
	if r := get("t4"); r.rotation != "" || r.note != "[Früherer Wechselplan: Anna Müller]" {
		t.Fatalf("t4 %+v", r)
	}
}

func TestNormalizeEmailASCIILowerCase(t *testing.T) {
	if got, err := NormalizeEmail(" Ben@Example.ORG "); err != nil || got != "ben@example.org" {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := NormalizeEmail("bén@example.org"); err == nil {
		t.Fatal("non-ASCII address must be rejected")
	}
}
