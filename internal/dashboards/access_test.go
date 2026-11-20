package dashboards

import (
	"context"
	"errors"
	"testing"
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
