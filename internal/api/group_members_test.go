package api

import (
	"context"
	"strings"
	"testing"

	"smarthome/internal/devices"
	"smarthome/internal/policy"
)

// TestGroupMembersHideInvisibleCapabilities: the members of a group
// capability (single device and list) are the visible leaves, nested
// groups resolved.
func TestGroupMembersHideInvisibleCapabilities(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	b, uid := e.signedIn("anna", false)
	_, c1 := e.simDevice("a", capOf("a.l", "light", devices.CapLight))
	_, c2 := e.simDevice("b", capOf("b.l", "light", devices.CapLight))
	_, c3 := e.simDevice("c", capOf("c.l", "light", devices.CapLight))
	vis1, vis2, hidden := c1["a.l"], c2["b.l"], c3["c.l"]
	for _, id := range []string{vis1, vis2} {
		e.grant(policy.Grant{UserID: uid, Target: policy.TargetCapability, TargetID: id, Level: policy.LevelView})
	}
	inner, err := e.devices.CreateGroup(ctx, "Innen", "", "", []string{vis2, hidden})
	if err != nil {
		t.Fatal(err)
	}
	icd, _ := e.devices.GetDevice(ctx, inner.ID)
	outer, err := e.devices.CreateGroup(ctx, "Außen", "", "", []string{vis1, icd.Capabilities[0].ID})
	if err != nil {
		t.Fatal(err)
	}
	members := func(c map[string]any) []any { m, _ := c["members"].([]any); return m }
	check := func(m []any, want ...string) {
		t.Helper()
		if len(m) != len(want) {
			t.Fatalf("members %v, want %v", m, want)
		}
		for i := range want {
			if m[i] != want[i] {
				t.Fatalf("members %v, want %v", m, want)
			}
		}
	}
	r := b.do("GET", "/api/v1/devices/"+outer.ID, nil)
	if r.status != 200 {
		t.Fatalf("%d %s", r.status, r.raw)
	}
	check(members(r.body["capabilities"].([]any)[0].(map[string]any)), vis1, vis2)
	if strings.Contains(string(r.raw), hidden) {
		t.Fatalf("hidden ID leaked: %s", r.raw)
	}
	r = b.do("GET", "/api/v1/devices", nil)
	for _, d := range r.body["devices"].([]any) {
		dm := d.(map[string]any)
		c := dm["capabilities"].([]any)[0].(map[string]any)
		switch dm["id"] {
		case outer.ID:
			check(members(c), vis1, vis2)
		case inner.ID:
			check(members(c), vis2)
		default:
			if _, ok := c["members"]; ok {
				t.Fatalf("leaf has members: %v", c)
			}
		}
	}
	if strings.Contains(string(r.raw), hidden) {
		t.Fatal("hidden ID leaked in list")
	}
}
