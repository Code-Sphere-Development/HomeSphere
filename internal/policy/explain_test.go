package policy

import (
	"context"
	"errors"
	"math/rand"
	"testing"
	"time"
)

// TestExplainResolveMatchesResolve: on random grant sets Explain yields
// exactly Resolve's level, and the grant it names is one that applies (same
// subject, valid now, targets the capability's tier) with that level.
func TestExplainResolveMatchesResolve(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	users := []string{"U1", "U2"}
	roles := []string{"R1", "R2", "R3"}
	caps := []CapRef{{"C1", "D1", "A1"}, {"C2", "D1", "A1"}, {"C3", "D2", "A2"}, {"C4", "D3", ""}}
	pick := func(s []string) string { return s[rng.Intn(len(s))] }
	randomGrant := func(i int) Grant {
		g := Grant{ID: string(rune('a'+i%26)) + string(rune('a'+i/26)), Level: Level(rng.Intn(3))}
		if rng.Intn(2) == 0 {
			g.UserID = pick(users)
		} else {
			g.RoleID = pick(roles)
		}
		c := caps[rng.Intn(len(caps))]
		switch rng.Intn(4) {
		case 0:
			g.Target = TargetAll
		case 1:
			g.Target, g.TargetID = TargetArea, pick([]string{"A1", "A2"})
		case 2:
			g.Target, g.TargetID = TargetDevice, c.DeviceID
		default:
			g.Target, g.TargetID = TargetCapability, c.CapabilityID
		}
		switch rng.Intn(4) {
		case 0:
			f := now.Add(time.Duration(rng.Intn(5)-2) * time.Hour)
			g.ValidFrom = &f
		case 1:
			u := now.Add(time.Duration(rng.Intn(5)-2) * time.Hour)
			g.ValidUntil = &u
		}
		return g
	}
	for iter := 0; iter < 3000; iter++ {
		n := rng.Intn(12)
		grants := make([]Grant, n)
		for i := range grants {
			grants[i] = randomGrant(i)
		}
		sub := Subject{UserID: pick(users), RoleIDs: []string{pick(roles), pick(roles)},
			IsAdmin: rng.Intn(10) == 0, Disabled: rng.Intn(10) == 0}
		for _, c := range caps {
			want := Resolve(sub, c, grants, now)
			got, via := ExplainResolve(sub, c, grants, now)
			if got != want {
				t.Fatalf("iter %d %+v: explain %d, resolve %d (grants %+v, sub %+v)", iter, c, got, want, grants, sub)
			}
			if via == nil {
				if got != LevelNone && !(sub.IsAdmin && !sub.Disabled) {
					t.Fatalf("iter %d: level %d without grant", iter, got)
				}
				continue
			}
			if sub.IsAdmin || sub.Disabled {
				t.Fatalf("iter %d: grant named for admin/disabled subject", iter)
			}
			if via.Level != got || !via.forSubject(sub) || !via.validAt(now) {
				t.Fatalf("iter %d: grant %+v does not explain level %d", iter, via, got)
			}
			if !tierMatches(*via, c) {
				t.Fatalf("iter %d: grant %+v does not target %+v", iter, via, c)
			}
		}
	}
}

func tierMatches(g Grant, c CapRef) bool {
	switch g.Target {
	case TargetCapability:
		return g.TargetID == c.CapabilityID
	case TargetDevice:
		return g.TargetID == c.DeviceID
	case TargetArea:
		return c.AreaID != "" && g.TargetID == c.AreaID
	default:
		return g.Target == TargetAll
	}
}

func TestExplainResolvePrefersUserGrant(t *testing.T) {
	sub := Subject{UserID: "U", RoleIDs: []string{"R"}}
	c := CapRef{"C", "D", "A"}
	ug := Grant{ID: "g-user", UserID: "U", Target: TargetDevice, TargetID: "D", Level: LevelView}
	rg := Grant{ID: "g-role", RoleID: "R", Target: TargetDevice, TargetID: "D", Level: LevelControl}
	all := Grant{ID: "g-all", RoleID: "R", Target: TargetAll, Level: LevelControl}
	lv, via := ExplainResolve(sub, c, []Grant{rg, all, ug}, now)
	if lv != LevelView || via == nil || via.ID != "g-user" {
		t.Fatalf("got %d via %+v, want view via g-user", lv, via)
	}
}

func TestStoreGet(t *testing.T) {
	f := newFixture(t)
	u := f.user(t, "u", false)
	until := now.Add(time.Hour)
	g := f.create(t, Grant{UserID: u.ID, Target: TargetDevice, TargetID: "D1", Level: LevelView, ValidUntil: &until})
	got, err := f.st.Get(context.Background(), g.ID)
	if err != nil || got.ID != g.ID || got.UserID != u.ID || got.TargetID != "D1" || got.ValidUntil == nil ||
		!got.ValidUntil.Equal(until) {
		t.Fatalf("Get = %+v, %v", got, err)
	}
	if _, err := f.st.Get(context.Background(), "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
}
