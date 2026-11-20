package policy

import (
	"context"
	"database/sql"
	"fmt"
	"math/rand"
	"sort"
	"testing"
	"time"
)

// boundaryInstants returns now and every future validity boundary (and the
// instant just before it) of gs, sorted.
func boundaryInstants(gs []Grant) []time.Time {
	out := []time.Time{now}
	for _, g := range gs {
		for _, t := range []*time.Time{g.ValidFrom, g.ValidUntil} {
			if t != nil && t.After(now) {
				out = append(out, *t, t.Add(-time.Nanosecond))
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Before(out[j]) })
	return out
}

// TestPreserveOnMoveRandomized checks the rewrite on random grant sets. For
// every user, at now and at every future validity boundary: the level on a
// moved capability after the move (new device/area, rewritten grants, grants
// on the old device deleted as a merge does) never exceeds the level before;
// without its roles the user never gets more than its own grants gave; an
// unmoved capability does not change; ReducedAccess lists exactly the
// (user, capability) pairs that lost access at the time of the move.
func TestPreserveOnMoveRandomized(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	users := []string{"u1", "u2", "u3", "u4"}
	roles := []string{"r1", "r2", "r3"}
	times := []time.Time{now.Add(-time.Hour), now.Add(time.Hour), now.Add(2 * time.Hour), now.Add(3 * time.Hour)}
	targets := []struct {
		k  TargetKind
		id string
	}{
		{TargetAll, ""}, {TargetArea, "AF"}, {TargetArea, "AI"}, {TargetDevice, "F"}, {TargetDevice, "I"},
		{TargetCapability, "C"}, {TargetCapability, "C2"}, {TargetCapability, "CI"},
	}
	reducedTotal, addedTotal := 0, 0
	for iter := 0; iter < 3000; iter++ {
		sameArea := iter%4 == 0
		from := CapRef{CapabilityID: "C", DeviceID: "F", AreaID: "AF"}
		other := CapRef{CapabilityID: "C2", DeviceID: "F", AreaID: "AF"}
		to := CapRef{CapabilityID: "C", DeviceID: "I", AreaID: "AI"}
		stay := CapRef{CapabilityID: "CI", DeviceID: "I", AreaID: "AI"}
		if sameArea {
			to.AreaID, stay.AreaID = "AF", "AF"
		}
		if iter%7 == 0 {
			from.AreaID, other.AreaID = "", ""
		}
		otherTo := other
		otherTo.DeviceID, otherTo.AreaID = to.DeviceID, to.AreaID

		var subjects []Subject
		for _, u := range users {
			s := Subject{UserID: u}
			for _, r := range roles {
				if rng.Intn(2) == 0 {
					s.RoleIDs = append(s.RoleIDs, r)
				}
			}
			subjects = append(subjects, s)
		}
		var gs []Grant
		for i, n := 0, rng.Intn(14); i < n; i++ {
			tg := targets[rng.Intn(len(targets))]
			g := Grant{ID: fmt.Sprint("g", i), Target: tg.k, TargetID: tg.id, Level: Level(rng.Intn(3))}
			if rng.Intn(2) == 0 {
				g.UserID = users[rng.Intn(len(users))]
			} else {
				g.RoleID = roles[rng.Intn(len(roles))]
			}
			if rng.Intn(4) == 0 {
				a, b := rng.Intn(len(times)), rng.Intn(len(times))
				if a > b {
					a, b = b, a
				}
				if a != b {
					g.ValidFrom, g.ValidUntil = &times[a], &times[b]
				} else if rng.Intn(2) == 0 {
					g.ValidUntil = &times[a]
				} else {
					g.ValidFrom = &times[a]
				}
			}
			gs = append(gs, g)
		}

		added, reduced := preserveOnMove(gs, subjects, []CapMove{{From: from, To: to}, {From: other, To: otherTo}}, now)
		for _, g := range added {
			if err := validate(g); err != nil {
				t.Fatalf("iter %d: invalid grant %+v: %v", iter, g, err)
			}
			if g.ValidUntil != nil && !g.ValidUntil.After(now) {
				t.Fatalf("iter %d: dead grant created %s", iter, dump([]Grant{g}))
			}
		}
		var after []Grant
		for _, g := range append(append([]Grant{}, gs...), added...) {
			if g.Target == TargetDevice && g.TargetID == from.DeviceID {
				continue // MergeDevices deletes grants on the merged device
			}
			after = append(after, g)
		}
		fail := func(s Subject, c string, at time.Time, b, a Level, msg string) {
			t.Fatalf("iter %d: %s: user %s roles %v cap %s at %s: before %d after %d\ngrants %s\nadded %s",
				iter, msg, s.UserID, s.RoleIDs, c, at.Sub(now), b, a, dump(gs), dump(added))
		}
		wantReduced := map[[2]string]bool{}
		for _, s := range subjects {
			own := Subject{UserID: s.UserID}
			for _, at := range boundaryInstants(append(append([]Grant{}, gs...), added...)) {
				for _, p := range []struct{ before, after CapRef }{{from, to}, {other, otherTo}, {stay, stay}} {
					b, a := Resolve(s, p.before, gs, at), Resolve(s, p.after, after, at)
					if p.before == stay && b != a {
						fail(s, p.before.CapabilityID, at, b, a, "unmoved capability changed")
					}
					if a > b {
						fail(s, p.before.CapabilityID, at, b, a, "level rose")
					}
					if at.Equal(now) && a < b {
						wantReduced[[2]string{s.UserID, p.before.CapabilityID}] = true
					}
				}
				// No personal grant created by the move carries more than
				// the user's own grants gave before: role rights are never
				// turned into personal grants.
				for _, g := range added {
					if g.UserID != s.UserID || !g.validAt(at) {
						continue
					}
					src := from
					if g.TargetID == other.CapabilityID {
						src = other
					}
					if ob := Resolve(own, src, gs, at); g.Level > ob {
						fail(own, g.TargetID, at, ob, g.Level, "personal grant exceeds own grants")
					}
				}
			}
		}
		got := map[[2]string]bool{}
		for _, r := range reduced {
			k := [2]string{r.UserID, r.CapabilityID}
			if got[k] || r.After >= r.Before {
				t.Fatalf("iter %d: bad reduced entry %+v", iter, r)
			}
			got[k] = true
		}
		if len(got) != len(wantReduced) {
			t.Fatalf("iter %d: reduced %v, want %v\ngrants %s\nadded %s", iter, got, wantReduced, dump(gs), dump(added))
		}
		for k := range wantReduced {
			if !got[k] {
				t.Fatalf("iter %d: reduced %v, want %v", iter, got, wantReduced)
			}
		}
		reducedTotal += len(reduced)
		if len(added) > 0 {
			addedTotal++
		}
	}
	// Equality where there are no tier conflicts is pinned by the devices
	// test; here make sure the generator exercises both outcomes.
	if reducedTotal == 0 || addedTotal == 0 {
		t.Fatalf("generator too weak: reduced %d, iterations with added grants %d", reducedTotal, addedTotal)
	}
}

func dump(gs []Grant) string {
	out := ""
	for _, g := range gs {
		sub := "u:" + g.UserID
		if g.RoleID != "" {
			sub = "r:" + g.RoleID
		}
		out += fmt.Sprintf("\n  %s %s/%s=%d", sub, g.Target, g.TargetID, g.Level)
		if g.ValidFrom != nil {
			out += " from " + g.ValidFrom.Sub(now).String()
		}
		if g.ValidUntil != nil {
			out += " until " + g.ValidUntil.Sub(now).String()
		}
	}
	return out
}

// TestPreserveOnMoveSimpleRewrite pins the common case: a device grant on the
// old device becomes a capability grant, nothing else is created.
func TestPreserveOnMoveSimpleRewrite(t *testing.T) {
	gs := []Grant{user("u1", TargetDevice, "F", LevelControl)}
	added, reduced := preserveOnMove(gs, []Subject{{UserID: "u1"}},
		[]CapMove{{From: CapRef{"C", "F", ""}, To: CapRef{"C", "I", ""}}}, now)
	if len(added) != 1 || added[0].Target != TargetCapability || added[0].TargetID != "C" ||
		added[0].UserID != "u1" || added[0].Level != LevelControl || len(reduced) != 0 {
		t.Fatalf("added %s reduced %+v", dump(added), reduced)
	}
}

func TestPreserveOnMoveTxWritesGrants(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	u := f.user(t, "u", false)
	a := Actor{Kind: ActorUser, UserID: u.ID}
	f.create(t, Grant{UserID: u.ID, Target: TargetDevice, TargetID: "F", Level: LevelControl})
	from, to := CapRef{"C", "F", ""}, CapRef{"C", "I", ""}
	if l := f.level(t, a, from); l != LevelControl {
		t.Fatalf("got %d", l)
	}
	var n int
	if err := f.db.Tx(ctx, func(tx *sql.Tx) error {
		var err error
		n, _, err = f.st.PreserveOnMoveTx(ctx, tx, []CapMove{{From: from, To: to}}, now)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("created %d grants, want 1", n)
	}
	f.st.NotifyChanged()
	if l := f.level(t, a, to); l != LevelControl {
		t.Fatalf("after move got %d", l)
	}
}

// TestPreserveOnMoveIgnoresExpiredGrants: an expired device grant neither
// decides the tier nor is copied; the live area grant is.
func TestPreserveOnMoveIgnoresExpiredGrants(t *testing.T) {
	past := now.Add(-time.Hour)
	gs := []Grant{
		role("R", TargetDevice, "F", LevelView).until(past),
		role("R", TargetArea, "AF", LevelControl),
	}
	u := Subject{UserID: "U", RoleIDs: []string{"R"}}
	m := CapMove{From: CapRef{"C", "F", "AF"}, To: CapRef{"C", "I", "AI"}}
	added, reduced := preserveOnMove(gs, []Subject{u}, []CapMove{m}, now)
	if len(added) != 1 || added[0].RoleID != "R" || added[0].Target != TargetCapability ||
		added[0].Level != LevelControl || added[0].ValidUntil != nil || len(reduced) != 0 {
		t.Fatalf("added %s reduced %+v", dump(added), reduced)
	}
	if l := Resolve(u, m.To, append(gs, added...), now); l != LevelControl {
		t.Fatalf("after move %d", l)
	}
}

// TestPreserveOnMoveNeverPersonalizesRoleRights is the reviewer's case: role
// R has Control via device(F), user U View via area(AF), areas differ. U
// must not get a personal Control grant; the loss is reported instead.
func TestPreserveOnMoveNeverPersonalizesRoleRights(t *testing.T) {
	gs := []Grant{role("R", TargetDevice, "F", LevelControl), user("U", TargetArea, "AF", LevelView)}
	u := Subject{UserID: "U", RoleIDs: []string{"R"}}
	m := CapMove{From: CapRef{"C", "F", "AF"}, To: CapRef{"C", "I", "AI"}}
	added, reduced := preserveOnMove(gs, []Subject{u}, []CapMove{m}, now)
	for _, g := range added {
		if g.UserID == "U" && g.Level > LevelView {
			t.Fatalf("role right personalized: %s", dump(added))
		}
	}
	after := append(gs, added...)
	if l := Resolve(Subject{UserID: "U"}, m.To, after, now); l > LevelView {
		t.Fatalf("after leaving the role U has %d", l)
	}
	if len(reduced) != 1 || reduced[0] != (ReducedAccess{UserID: "U", CapabilityID: "C", Before: LevelControl, After: LevelView}) {
		t.Fatalf("reduced %+v", reduced)
	}
}
