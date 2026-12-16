package devices

import (
	"testing"

	"smarthome/internal/policy"
)

// TestGroupMembersAreVisibleLeaves: a group lists the leaves the actor can
// see, nested groups resolved; hidden members do not appear.
func TestGroupMembersAreVisibleLeaves(t *testing.T) {
	f := newFixture(t)
	f.commands(t)
	anna := f.user(t, "anna", false)
	admin := f.user(t, "admin", true)
	w1 := f.contact(t, anna, "w1", "window")
	w2 := f.contact(t, anna, "w2", "window")
	hidden := f.contact(t, policy.Actor{}, "w3", "window")
	_, inner := f.group(t, "Innen", "", w2, hidden)
	_, outer := f.group(t, "Außen", "", w1, inner)

	if got := f.viewOf(t, anna, outer).Members; len(got) != 2 || got[0] != w1 || got[1] != w2 {
		t.Fatalf("anna sees %v, want [%s %s]", got, w1, w2)
	}
	if got := f.viewOf(t, anna, inner).Members; len(got) != 1 || got[0] != w2 {
		t.Fatalf("anna sees inner %v, want [%s]", got, w2)
	}
	if got := f.viewOf(t, admin, outer).Members; len(got) != 3 {
		t.Fatalf("admin sees %v, want 3 leaves", got)
	}
	if got := f.viewOf(t, admin, w1).Members; got != nil {
		t.Fatalf("leaf has members %v", got)
	}
}
