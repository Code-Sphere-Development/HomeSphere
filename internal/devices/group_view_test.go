package devices

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"smarthome/internal/policy"
)

func groupViewState(t *testing.T, st CapState) groupReport {
	t.Helper()
	var r groupReport
	if err := json.Unmarshal(st.Reported, &r); err != nil {
		t.Fatalf("group reported %s: %v", st.Reported, err)
	}
	return r
}

// TestGroupStateOverVisibleMembers: a user's view of a group counts only
// the members the user can see (recursively); hidden members change
// nothing, administrators see the stored state.
func TestGroupStateOverVisibleMembers(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	u := f.user(t, "u", false)
	admin := f.user(t, "adm", true)
	a := f.controllable(t, u, CapSwitch, "a")
	b := f.controllable(t, policy.Actor{}, CapSwitch, "b") // hidden from u
	c := f.controllable(t, u, CapLight, "c")
	_, inner := f.group(t, "Innen", "", b, c)
	_, outer := f.group(t, "Außen", "", a, inner)
	f.report(t, "b", AvailAvailable, `{"on":true}`)
	f.report(t, "a", AvailUnavailable, "")

	find := func(list []DeviceView, capID string) CapState {
		for _, d := range list {
			for _, cv := range d.Capabilities {
				if cv.ID == capID {
					return cv.State
				}
			}
		}
		t.Fatalf("capability %s not visible", capID)
		return CapState{}
	}
	list, err := f.reg.ListVisible(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	// inner for u: only c (off, available) – b's "on" is not counted.
	if r := groupViewState(t, find(list, inner)); r.On || r.OnCount != 0 || r.MemberCount != 1 {
		t.Fatalf("inner for user: %+v", r)
	}
	if st := find(list, outer); st.Availability != AvailAvailable {
		t.Fatalf("outer availability for user %s", st.Availability)
	}
	if r := groupViewState(t, find(list, outer)); r.On || r.OnCount != 0 || r.MemberCount != 2 {
		t.Fatalf("outer for user: %+v", r)
	}
	st, ok, err := f.reg.GroupStateFor(ctx, u, inner)
	if err != nil || !ok || groupViewState(t, st).MemberCount != 1 || groupViewState(t, st).OnCount != 0 {
		t.Fatalf("GroupStateFor user: %+v %v %v", st, ok, err)
	}
	// The administrator sees the stored state.
	list, err = f.reg.ListVisible(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	if r := groupViewState(t, find(list, inner)); !r.On || r.OnCount != 1 || r.MemberCount != 2 {
		t.Fatalf("inner for admin: %+v", r)
	}
	stored, _ := f.reg.State(ctx, inner)
	if got := find(list, inner); string(got.Reported) != string(stored.Reported) || got.Availability != stored.Availability {
		t.Fatalf("admin %s/%s, stored %s/%s", got.Reported, got.Availability, stored.Reported, stored.Availability)
	}
	// Nobody else sees the group.
	other := f.user(t, "o", false)
	if _, ok, err := f.reg.GroupStateFor(ctx, other, inner); err != nil || ok {
		t.Fatalf("invisible group: %v %v", ok, err)
	}
	anc, err := f.reg.GroupAncestors(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := anc[b]; !slices.Contains(got, inner) || !slices.Contains(got, outer) {
		t.Fatalf("ancestors of b: %v", got)
	}
	if got := anc[inner]; !slices.Equal(got, []string{outer}) {
		t.Fatalf("ancestors of inner: %v", got)
	}
}

// TestGroupReportedAtFromVisibleMembers: the user's group view carries the
// latest report time of a visible member, not the stored one that a
// hidden member moves.
func TestGroupReportedAtFromVisibleMembers(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	u := f.user(t, "u", false)
	a := f.controllable(t, u, CapSwitch, "a")
	b := f.controllable(t, policy.Actor{}, CapSwitch, "b")
	_, gc := f.group(t, "G", "", a, b)
	if err := f.reg.ApplyStateFromPlugin(ctx, "p", "b", AvailAvailable, "", raw(`{"on":true}`), t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	st, ok, err := f.reg.GroupStateFor(ctx, u, gc)
	if err != nil || !ok || st.ReportedAt == nil || !st.ReportedAt.Equal(t0) {
		t.Fatalf("user group reported_at %v (ok %v, %v), want %v", st.ReportedAt, ok, err, t0)
	}
}

// TestUpdateGroupAtomic: an invalid part of a group change leaves the
// whole group unchanged.
func TestUpdateGroupAtomic(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := f.controllable(t, policy.Actor{}, CapSwitch, "a")
	g, _ := f.group(t, "Alt", "", a)
	name := "Neu"
	for _, p := range []GroupPatch{
		{Name: &name, MemberIDs: &[]string{}},
		{Name: &name, AreaID: ptr("missing")},
		{Name: &name, DisplayType: ptr("lock")},
	} {
		if err := f.reg.UpdateGroup(ctx, g, p); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%+v: %v", p, err)
		}
		if d, _ := f.reg.GetDevice(ctx, g); d.Name != "Alt" {
			t.Fatalf("partially applied: %+v", d)
		}
	}
	if err := f.reg.UpdateGroup(ctx, g, GroupPatch{Name: &name, DisplayType: ptr("light")}); err != nil {
		t.Fatal(err)
	}
	if d, _ := f.reg.GetDevice(ctx, g); d.Name != "Neu" || d.Capabilities[0].DisplayOverride != "light" {
		t.Fatalf("not applied: %+v", d)
	}
	other := f.device(t, "x", "", "")
	if err := f.reg.UpdateGroup(ctx, other, GroupPatch{Name: &name}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("non-group: %v", err)
	}
}

func ptr(s string) *string { return &s }
