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

// TestPreserveOnMoveRandomized checks the rewrite on random grant sets: for
// every user, at now and at every future validity boundary, the level on the
// moved capability is the same before (old device/area) and after (new
// device/area, rewritten grants, grants on the old device deleted as a merge
// does). Capabilities that do not move must not change either.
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

		added := preserveOnMove(gs, subjects, []CapMove{{From: from, To: to}, {From: other, To: otherTo}}, now)
		for _, g := range added {
			if err := validate(g); err != nil {
				t.Fatalf("iter %d: invalid grant %+v: %v", iter, g, err)
			}
		}
		var after []Grant
		for _, g := range append(append([]Grant{}, gs...), added...) {
			if g.Target == TargetDevice && g.TargetID == from.DeviceID {
				continue // MergeDevices deletes grants on the merged device
			}
			after = append(after, g)
		}
		for _, s := range subjects {
			for _, at := range boundaryInstants(append(append([]Grant{}, gs...), added...)) {
				for _, p := range []struct{ before, after CapRef }{{from, to}, {other, otherTo}, {stay, stay}} {
					b, a := Resolve(s, p.before, gs, at), Resolve(s, p.after, after, at)
					if b != a {
						t.Fatalf("iter %d: user %s roles %v cap %s at %s: before %d after %d\ngrants %s\nadded %s",
							iter, s.UserID, s.RoleIDs, p.before.CapabilityID, at.Sub(now), b, a, dump(gs), dump(added))
					}
				}
			}
		}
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
	added := preserveOnMove(gs, []Subject{{UserID: "u1"}},
		[]CapMove{{From: CapRef{"C", "F", ""}, To: CapRef{"C", "I", ""}}}, now)
	if len(added) != 1 || added[0].Target != TargetCapability || added[0].TargetID != "C" ||
		added[0].UserID != "u1" || added[0].Level != LevelControl {
		t.Fatalf("added %s", dump(added))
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
		n, err = f.st.PreserveOnMoveTx(ctx, tx, []CapMove{{From: from, To: to}}, now)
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
