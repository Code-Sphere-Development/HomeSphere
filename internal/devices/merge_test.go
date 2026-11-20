package devices

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"smarthome/internal/events"
	"smarthome/internal/policy"
)

func (f *fixture) role(t *testing.T, name string) string {
	t.Helper()
	r, err := f.ident.CreateRole(context.Background(), name, false)
	if err != nil {
		t.Fatal(err)
	}
	return r.ID
}

func (f *fixture) setRoles(t *testing.T, a policy.Actor, roleIDs ...string) {
	t.Helper()
	if err := f.ident.SetUserRoles(context.Background(), a.UserID, roleIDs); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) roleGrant(t *testing.T, roleID string, kind policy.TargetKind, id string, l policy.Level, until *time.Time) {
	t.Helper()
	if _, err := f.pst.Create(context.Background(), policy.Grant{RoleID: roleID, Target: kind, TargetID: id, Level: l, ValidUntil: until}); err != nil {
		t.Fatal(err)
	}
}

// levels returns the effective level of every actor on every capability,
// keyed by actor user ID and capability ID, through the Engine.
func (f *fixture) levels(t *testing.T, actors []policy.Actor) map[[2]string]policy.Level {
	t.Helper()
	ctx := context.Background()
	rows, err := f.db.Query(`SELECT c.id, c.device_id, COALESCE(d.area_id,'') FROM capabilities c JOIN devices d ON d.id = c.device_id`)
	if err != nil {
		t.Fatal(err)
	}
	var refs []policy.CapRef
	for rows.Next() {
		var c policy.CapRef
		if err := rows.Scan(&c.CapabilityID, &c.DeviceID, &c.AreaID); err != nil {
			t.Fatal(err)
		}
		refs = append(refs, c)
	}
	rows.Close()
	out := map[[2]string]policy.Level{}
	for _, a := range actors {
		for _, c := range refs {
			l, err := f.eng.Level(ctx, a, c)
			if err != nil {
				t.Fatal(err)
			}
			out[[2]string{a.UserID, c.CapabilityID}] = l
		}
	}
	return out
}

func TestMergePreservesEffectiveRights(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a1, a2 := f.area(t, "Flur"), f.area(t, "Büro")
	f.upsert(t, "hass", PluginDevice{ExternalID: "from", Name: "Von", SuggestedArea: "Flur",
		Capabilities: []PluginCapability{sw("from.1"), sw("from.2"), sw("from.3")}})
	f.upsert(t, "fritz", PluginDevice{ExternalID: "into", Name: "Nach", SuggestedArea: "Büro",
		Capabilities: []PluginCapability{sw("into.1")}})
	f.upsert(t, "hass", PluginDevice{ExternalID: "other", Name: "Andere", SuggestedArea: "Flur",
		Capabilities: []PluginCapability{sw("other.1")}})
	from, into := f.deviceOf(t, "hass", "from"), f.deviceOf(t, "fritz", "into")
	other := f.deviceOf(t, "hass", "other")
	f1, f2 := f.capOf(t, "hass", "from.1").ID, f.capOf(t, "hass", "from.2").ID
	i1 := f.capOf(t, "fritz", "into.1").ID

	anna, ben, carl, dora, emil := f.user(t, "anna", false), f.user(t, "ben", false), f.user(t, "carl", false),
		f.user(t, "dora", false), f.user(t, "emil", false)
	admin := f.user(t, "admin", true)
	kids, guests := f.role(t, "kinder"), f.role(t, "gaeste")
	f.setRoles(t, ben, kids)
	f.setRoles(t, carl, kids, guests)
	f.setRoles(t, dora, guests)
	later := time.Now().Add(48 * time.Hour)

	// all
	f.grant(t, anna, policy.TargetAll, "", policy.LevelView)
	f.roleGrant(t, guests, policy.TargetAll, "", policy.LevelView, nil)
	// area: old area of from (must keep applying), area of into
	f.grant(t, carl, policy.TargetArea, a1.ID, policy.LevelControl)
	f.roleGrant(t, kids, policy.TargetArea, a1.ID, policy.LevelView, &later)
	f.roleGrant(t, guests, policy.TargetArea, a2.ID, policy.LevelNone, nil)
	f.grant(t, emil, policy.TargetArea, a2.ID, policy.LevelControl)
	// device: from (rewritten), into (must not spread to moved capabilities), other
	f.grant(t, ben, policy.TargetDevice, from, policy.LevelControl)
	f.roleGrant(t, guests, policy.TargetDevice, from, policy.LevelControl, nil)
	f.grant(t, anna, policy.TargetDevice, into, policy.LevelControl)
	f.roleGrant(t, kids, policy.TargetDevice, into, policy.LevelControl, nil)
	f.grant(t, dora, policy.TargetDevice, other, policy.LevelControl)
	// capability: on moved capabilities (stay), on into's capability
	f.roleGrant(t, kids, policy.TargetCapability, f1, policy.LevelNone, nil)
	f.grant(t, carl, policy.TargetCapability, f2, policy.LevelView)
	f.grant(t, dora, policy.TargetCapability, i1, policy.LevelView)

	actors := []policy.Actor{anna, ben, carl, dora, emil, admin}
	before := f.levels(t, actors)
	pc, cancel := f.bus.Subscribe(8, events.KindPolicyChanged)
	defer cancel()

	res, err := f.reg.MergeDevices(ctx, into, from)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.ReducedAccess) != 0 {
		t.Fatalf("fixture without tier conflicts reduced access: %+v", res.ReducedAccess)
	}
	after := f.levels(t, actors)
	if len(after) != len(before) {
		t.Fatalf("pairs before %d after %d", len(before), len(after))
	}
	for k, b := range before {
		if a, ok := after[k]; !ok || a != b {
			t.Errorf("user %s capability %s: before %d after %d (present %v)", k[0], k[1], b, a, ok)
		}
	}
	if len(pc) == 0 {
		t.Fatal("no policy_changed event")
	}
	if n := f.count(t, `SELECT COUNT(*) FROM grants WHERE target_kind='device' AND target_id=?`, from); n != 0 {
		t.Fatalf("%d grants left on merged device", n)
	}
	if _, err := f.reg.GetDevice(ctx, from); !errors.Is(err, ErrNotFound) {
		t.Fatalf("merged device survived: %v", err)
	}
	d, _ := f.reg.GetDevice(ctx, into)
	if len(d.Capabilities) != 4 || d.AreaID != a2.ID {
		t.Fatalf("into after merge: %+v", d)
	}
}

func TestMergeMovesSourcesAndPinsCapabilities(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.upsert(t, "hass", PluginDevice{ExternalID: "from", Name: "Von", Capabilities: []PluginCapability{sw("from.1")}})
	f.upsert(t, "fritz", PluginDevice{ExternalID: "into", Name: "Nach", Capabilities: []PluginCapability{sw("into.1")}})
	from, into := f.deviceOf(t, "hass", "from"), f.deviceOf(t, "fritz", "into")
	var mu sync.Mutex
	var calls [][2]string
	f.reg.OnDeviceMerged(func(ctx context.Context, fromID, intoID string) error {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, [2]string{fromID, intoID})
		return errors.New("hook failure is logged, not returned")
	})
	if _, err := f.reg.MergeDevices(ctx, into, from); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || calls[0] != [2]string{from, into} {
		t.Fatalf("hook calls %v", calls)
	}
	if got := f.deviceOf(t, "hass", "from"); got != into {
		t.Fatalf("plugin device points to %s", got)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM manual_assignments WHERE plugin_id='hass' AND external_capability_id='from.1' AND device_id=?`, into); n != 1 {
		t.Fatal("no manual assignment for moved capability")
	}
	// Re-import keeps everything on into; no new device appears.
	f.upsert(t, "hass", PluginDevice{ExternalID: "from", Name: "Von", Capabilities: []PluginCapability{sw("from.1"), sw("from.2")}})
	if n := f.count(t, `SELECT COUNT(*) FROM devices`); n != 1 {
		t.Fatalf("devices = %d after re-import", n)
	}
	if c := f.capOf(t, "hass", "from.2"); c.DeviceID != into {
		t.Fatalf("new capability on %s", c.DeviceID)
	}
	for _, tc := range []struct{ into, from string }{{into, into}, {into, "nope"}, {"nope", into}} {
		if _, err := f.reg.MergeDevices(ctx, tc.into, tc.from); err == nil {
			t.Errorf("merge %v: want error", tc)
		}
	}
}

func TestAcceptSuggestionMerges(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	ip := []Identifier{{Kind: "ip", Value: "10.0.0.9"}}
	f.upsert(t, "hass", PluginDevice{ExternalID: "a", Name: "A", Identifiers: ip, Capabilities: []PluginCapability{sw("a.1")}})
	f.upsert(t, "fritz", PluginDevice{ExternalID: "b", Name: "B", Identifiers: ip, Capabilities: []PluginCapability{sw("b.1")}})
	f.upsert(t, "zwave", PluginDevice{ExternalID: "c", Name: "C", Identifiers: ip, Capabilities: []PluginCapability{sw("c.1")}})
	sugs, err := f.reg.ListSuggestions(ctx)
	if err != nil || len(sugs) != 3 {
		t.Fatalf("suggestions %+v %v", sugs, err)
	}
	for i := 1; i < len(sugs); i++ {
		if sugs[i].CreatedAt.After(sugs[i-1].CreatedAt) {
			t.Fatalf("not sorted by created_at desc: %+v", sugs)
		}
	}
	devA := f.deviceOf(t, "hass", "a")
	var pick Suggestion
	for _, s := range sugs {
		if s.DeviceA == devA || s.DeviceB == devA {
			if (s.DeviceA == f.deviceOf(t, "fritz", "b")) || (s.DeviceB == f.deviceOf(t, "fritz", "b")) {
				pick = s
			}
		}
	}
	if _, err := f.reg.AcceptSuggestion(ctx, pick.ID); err != nil {
		t.Fatal(err)
	}
	if f.deviceOf(t, "hass", "a") != f.deviceOf(t, "fritz", "b") {
		t.Fatal("accept did not merge")
	}
	if _, err := f.reg.AcceptSuggestion(ctx, pick.ID); !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrInvalid) {
		t.Fatalf("second accept: %v", err)
	}
}

func TestSplitCapabilityCreatesDevice(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	u := f.user(t, "anna", false)
	a := f.area(t, "Flur")
	f.upsert(t, "hass", PluginDevice{ExternalID: "a", Name: "Leiste", SuggestedArea: "Flur",
		Capabilities: []PluginCapability{sw("a.1"), {ExternalID: "a.2", Key: "power", Name: "Dose 2", Type: CapSwitch}}})
	dev := f.deviceOf(t, "hass", "a")
	c2 := f.capOf(t, "hass", "a.2")
	f.grant(t, u, policy.TargetDevice, dev, policy.LevelControl)
	newID, err := f.reg.SplitCapability(ctx, c2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if newID == dev || newID == "" {
		t.Fatalf("new device id %q", newID)
	}
	nd, err := f.reg.GetDevice(ctx, newID)
	if err != nil || len(nd.Capabilities) != 1 || nd.Capabilities[0].ID != c2.ID || nd.AreaID != a.ID || nd.Name != "Dose 2" {
		t.Fatalf("new device %+v %v", nd, err)
	}
	if old, _ := f.reg.GetDevice(ctx, dev); len(old.Capabilities) != 1 {
		t.Fatalf("old device %+v", old)
	}
	if l, _ := f.eng.Level(ctx, u, policy.CapRef{CapabilityID: c2.ID, DeviceID: newID, AreaID: a.ID}); l != policy.LevelControl {
		t.Fatalf("rights changed by split: %d", l)
	}
	f.upsert(t, "hass", PluginDevice{ExternalID: "a", Name: "Leiste",
		Capabilities: []PluginCapability{sw("a.1"), sw("a.2")}})
	if c := f.capOf(t, "hass", "a.2"); c.DeviceID != newID {
		t.Fatalf("re-import moved split capability back to %s", c.DeviceID)
	}
	if _, err := f.reg.SplitCapability(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("split unknown: %v", err)
	}
}

// TestMergeNeverTurnsRoleRightsIntoPersonalGrants: role R has Control via
// the merged device, user U only View via its area; areas differ. The merge
// may reduce U (reported), but after U leaves R it must not keep Control.
func TestMergeNeverTurnsRoleRightsIntoPersonalGrants(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a1 := f.area(t, "Flur")
	f.area(t, "Büro")
	f.upsert(t, "hass", PluginDevice{ExternalID: "from", Name: "Von", SuggestedArea: "Flur", Capabilities: []PluginCapability{sw("from.1")}})
	f.upsert(t, "fritz", PluginDevice{ExternalID: "into", Name: "Nach", SuggestedArea: "Büro", Capabilities: []PluginCapability{sw("into.1")}})
	from, into := f.deviceOf(t, "hass", "from"), f.deviceOf(t, "fritz", "into")
	c := f.capOf(t, "hass", "from.1").ID
	u := f.user(t, "ulla", false)
	r := f.role(t, "r")
	f.setRoles(t, u, r)
	f.roleGrant(t, r, policy.TargetDevice, from, policy.LevelControl, nil)
	f.grant(t, u, policy.TargetArea, a1.ID, policy.LevelView)

	res, err := f.reg.MergeDevices(ctx, into, from)
	if err != nil {
		t.Fatal(err)
	}
	want := ReducedAccess{UserID: u.UserID, CapabilityID: c, Before: policy.LevelControl, After: policy.LevelView}
	if len(res.ReducedAccess) != 1 || res.ReducedAccess[0] != want {
		t.Fatalf("reduced %+v, want %+v", res.ReducedAccess, want)
	}
	d, _ := f.reg.GetDevice(ctx, into)
	ref := policy.CapRef{CapabilityID: c, DeviceID: into, AreaID: d.AreaID}
	if l, _ := f.eng.Level(ctx, u, ref); l != policy.LevelView {
		t.Fatalf("after merge %d, want View", l)
	}
	f.setRoles(t, u)
	if l, _ := f.eng.Level(ctx, u, ref); l > policy.LevelView {
		t.Fatalf("after leaving the role U keeps %d (more than its own View)", l)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM grants WHERE user_id = ? AND level > 1`, u.UserID); n != 0 {
		t.Fatalf("%d personal grants above View", n)
	}
}
