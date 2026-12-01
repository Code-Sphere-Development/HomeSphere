package dashboards

import (
	"context"
	"errors"
	"slices"
	"testing"

	"smarthome/internal/identity"
	"smarthome/internal/policy"
)

func TestCanOpenUserBeatsRole(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	u, other := f.user("anna"), f.user("bob")
	r1, r2 := f.role("a"), f.role("b")
	d := f.dash("Wohnzimmer")

	if f.svc.CanOpen(ctx, KindDashboard, d.ID, sub(u, r1.ID)) {
		t.Fatal("default must be deny")
	}
	if !f.svc.CanOpen(ctx, KindDashboard, d.ID, policyAdmin()) {
		t.Fatal("admin always may open")
	}
	// A role allows, another denies: one allowed is enough.
	if err := f.svc.SetAccess(ctx, KindDashboard, d.ID, []AccessEntry{{RoleID: r1.ID, Allowed: true}, {RoleID: r2.ID, Allowed: false}}); err != nil {
		t.Fatal(err)
	}
	if !f.svc.CanOpen(ctx, KindDashboard, d.ID, sub(u, r1.ID, r2.ID)) {
		t.Fatal("one allowing role is enough")
	}
	if f.svc.CanOpen(ctx, KindDashboard, d.ID, sub(u, r2.ID)) {
		t.Fatal("denying role only: no")
	}
	// The user entry beats the role entries, in both directions.
	if err := f.svc.SetAccess(ctx, KindDashboard, d.ID, []AccessEntry{
		{RoleID: r1.ID, Allowed: true}, {UserID: u.ID, Allowed: false}, {UserID: other.ID, Allowed: true}}); err != nil {
		t.Fatal(err)
	}
	if f.svc.CanOpen(ctx, KindDashboard, d.ID, sub(u, r1.ID)) {
		t.Fatal("user deny must beat role allow")
	}
	if !f.svc.CanOpen(ctx, KindDashboard, d.ID, sub(other)) {
		t.Fatal("user allow without role")
	}
	// Disabled users never open anything.
	s := sub(other)
	s.Disabled = true
	if f.svc.CanOpen(ctx, KindDashboard, d.ID, s) {
		t.Fatal("disabled")
	}
	// Invalid entries.
	if err := f.svc.SetAccess(ctx, KindDashboard, d.ID, []AccessEntry{{UserID: u.ID, RoleID: r1.ID}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("both ids: %v", err)
	}
	if err := f.svc.SetAccess(ctx, KindDashboard, d.ID, []AccessEntry{{UserID: "nope"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown user: %v", err)
	}
	if err := f.svc.SetAccess(ctx, KindDashboard, d.ID, []AccessEntry{{UserID: u.ID}, {UserID: u.ID, Allowed: true}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("duplicate: %v", err)
	}
	// The failed calls changed nothing.
	if !f.svc.CanOpen(ctx, KindDashboard, d.ID, sub(other)) {
		t.Fatal("failed SetAccess must roll back")
	}
}

func TestDeleteRoleAndUserRemovesAccessEntries(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	u, r := f.user("anna"), f.role("a")
	d := f.dash("X")
	if err := f.svc.SetAccess(ctx, KindDashboard, d.ID, []AccessEntry{{UserID: u.ID, Allowed: true}, {RoleID: r.ID, Allowed: true}}); err != nil {
		t.Fatal(err)
	}
	if err := f.ids.DeleteRole(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	list, err := f.svc.Access(ctx, KindDashboard, d.ID)
	if err != nil || len(list) != 1 || list[0].UserID != u.ID {
		t.Fatalf("access after role delete: %+v %v", list, err)
	}
}

func TestTemplateAudience(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if err := f.svc.EnsureDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	todo, err := f.svc.GetBySlug(ctx, "aufgaben")
	if err != nil {
		t.Fatal(err)
	}
	media, err := f.svc.GetBySlug(ctx, "medien")
	if err != nil {
		t.Fatal(err)
	}
	anna, bob := f.user("anna"), f.user("bob")
	asked := 0
	f.svc.SetTemplateAudience(TemplateTodo, func(_ context.Context, s policy.Subject) bool {
		asked++
		return s.UserID == anna.ID // anna sees a task list
	})
	// API tokens (no session mark) are not admitted through the audience.
	if f.svc.CanOpen(ctx, KindDashboard, todo.ID, sub(anna)) {
		t.Fatal("audience without a session")
	}
	ctx = WithSessionViewer(ctx)
	if !f.svc.CanOpen(ctx, KindDashboard, todo.ID, sub(anna)) || f.svc.CanOpen(ctx, KindDashboard, todo.ID, sub(bob)) {
		t.Fatal("audience decides the Aufgaben dashboard")
	}
	if !f.svc.CanOpen(ctx, KindDashboard, media.ID, sub(anna)) {
		t.Fatal("default dashboards are open to everyone")
	}
	disabled := sub(anna)
	disabled.Disabled = true
	if f.svc.CanOpen(ctx, KindDashboard, todo.ID, disabled) {
		t.Fatal("disabled")
	}
	// The navigation lists it as well, asking the audience once.
	asked = 0
	n, err := f.svc.Navigation(ctx, sub(anna), "")
	if err != nil {
		t.Fatal(err)
	}
	if got := navIDs(n); !slices.Contains(got, "aufgaben") || !slices.Contains(got, "medien") || len(got) != len(defaultTemplates)-1 || asked != 1 {
		t.Fatalf("navigation %v (asked %d)", got, asked)
	}
	// An explicit user deny beats the audience.
	if err := f.svc.SetAccess(ctx, KindDashboard, todo.ID, []AccessEntry{{UserID: anna.ID, Allowed: false}}); err != nil {
		t.Fatal(err)
	}
	if f.svc.CanOpen(ctx, KindDashboard, todo.ID, sub(anna)) {
		t.Fatal("deny must beat the audience")
	}
	if n, _ := f.svc.Navigation(ctx, sub(anna), ""); slices.Contains(navIDs(n), "aufgaben") {
		t.Fatalf("navigation after deny %v", navIDs(n))
	}
}

func TestDefaultDashboardsOpenToEveryone(t *testing.T) {
	f := newFixture(t)
	ctx := WithSessionViewer(context.Background())
	if err := f.svc.EnsureDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	media, err := f.svc.GetBySlug(ctx, "medien")
	if err != nil {
		t.Fatal(err)
	}
	anna, bob := f.user("anna"), f.user("bob")
	if !f.svc.CanOpen(ctx, KindDashboard, media.ID, sub(anna)) || !f.svc.CanOpen(ctx, KindDashboard, media.ID, sub(bob)) {
		t.Fatal("default dashboard open to every user")
	}
	// A dashboard of another kind of origin stays closed.
	own, err := f.svc.Create(ctx, NewDashboard{Title: "Eigenes"})
	if err != nil {
		t.Fatal(err)
	}
	if f.svc.CanOpen(ctx, KindDashboard, own.ID, sub(anna)) {
		t.Fatal("own dashboards stay closed without a grant")
	}
	// The user hides it for themselves through the navigation prefs.
	n, err := f.svc.Navigation(ctx, sub(anna), "")
	if err != nil || !slices.Contains(navIDs(n), "medien") {
		t.Fatalf("navigation %v %v", navIDs(n), err)
	}
	hide := false
	if err := f.svc.SetNavPrefs(ctx, sub(anna), "", []NavPref{{DashboardID: media.ID, Visible: &hide}}); err != nil {
		t.Fatal(err)
	}
	n, _ = f.svc.Navigation(ctx, sub(anna), "")
	for _, it := range n.Items {
		if it.Slug == "medien" && it.Visible {
			t.Fatal("hidden dashboard still visible in the sidebar")
		}
	}
	// An explicit role deny restricts it for that role.
	role := f.role("kids")
	if err := f.svc.SetAccess(ctx, KindDashboard, media.ID, []AccessEntry{{RoleID: role.ID, Allowed: false}}); err != nil {
		t.Fatal(err)
	}
	kid := sub(bob, role.ID)
	if f.svc.CanOpen(ctx, KindDashboard, media.ID, kid) || !f.svc.CanOpen(ctx, KindDashboard, media.ID, sub(anna)) {
		t.Fatal("role deny restricts only that role")
	}
}

func TestDefaultDashboardAudienceRules(t *testing.T) {
	f := newFixture(t)
	ctx := WithSessionViewer(context.Background())
	if err := f.svc.EnsureDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	media, err := f.svc.GetBySlug(ctx, "medien")
	if err != nil {
		t.Fatal(err)
	}
	a, b, c := f.user("anna"), f.user("bob"), f.user("carl")
	role := f.role("kids")
	open := func(u identity.User, roles ...string) bool {
		return f.svc.CanOpen(ctx, KindDashboard, media.ID, sub(u, roles...))
	}
	inNav := func(u identity.User) bool {
		n, err := f.svc.Navigation(ctx, sub(u), "")
		if err != nil {
			t.Fatal(err)
		}
		return slices.Contains(navIDs(n), "medien")
	}
	set := func(e ...AccessEntry) {
		if err := f.svc.SetAccess(ctx, KindDashboard, media.ID, e); err != nil {
			t.Fatal(err)
		}
	}
	// No entries: everyone.
	if !open(a) || !open(b) || !inNav(b) {
		t.Fatal("no entries: everyone")
	}
	// Allow list: final, only A (also in the navigation).
	set(AccessEntry{UserID: a.ID, Allowed: true})
	if !open(a) || open(b) || open(c) || !inNav(a) || inNav(b) {
		t.Fatal("allow-only-A: others must be refused")
	}
	// Allow list for a role.
	set(AccessEntry{RoleID: role.ID, Allowed: true})
	if !open(b, role.ID) || open(a) || inNav(a) {
		t.Fatal("allow-only-role")
	}
	// User deny: the rest stays open.
	set(AccessEntry{UserID: a.ID, Allowed: false})
	if open(a) || !open(b) || inNav(a) || !inNav(b) {
		t.Fatal("user deny")
	}
	// Role deny.
	set(AccessEntry{RoleID: role.ID, Allowed: false})
	if open(b, role.ID) || !open(b) || !open(a) {
		t.Fatal("role deny")
	}
}
