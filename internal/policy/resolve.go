package policy

import "time"

func (g Grant) validAt(now time.Time) bool {
	if g.ValidFrom != nil && now.Before(*g.ValidFrom) {
		return false
	}
	if g.ValidUntil != nil && !now.Before(*g.ValidUntil) {
		return false
	}
	return true
}

func (g Grant) forSubject(s Subject) bool {
	if g.UserID != "" {
		return g.UserID == s.UserID
	}
	for _, r := range s.RoleIDs {
		if g.RoleID == r {
			return true
		}
	}
	return false
}

// Resolve computes the effective level of s on c. It is pure. A disabled
// subject always gets LevelNone. The most
// specific matching tier (capability, device, area, all) decides; inside a
// tier user grants win over role grants, and among role grants the highest
// level wins. No matching grant means LevelNone.
func Resolve(s Subject, c CapRef, grants []Grant, now time.Time) Level {
	if s.Disabled {
		return LevelNone
	}
	if s.IsAdmin {
		return LevelControl
	}
	tiers := [...]struct {
		kind TargetKind
		id   string
		skip bool
	}{
		{TargetCapability, c.CapabilityID, false},
		{TargetDevice, c.DeviceID, false},
		{TargetArea, c.AreaID, c.AreaID == ""},
		{TargetAll, "", false},
	}
	for _, t := range tiers {
		if t.skip {
			continue
		}
		var (
			userSeen, roleSeen bool
			userMax, roleMax   Level
		)
		for _, g := range grants {
			if g.Target != t.kind || g.TargetID != t.id || !g.forSubject(s) || !g.validAt(now) {
				continue
			}
			if g.UserID != "" {
				if !userSeen || g.Level > userMax {
					userMax = g.Level
				}
				userSeen = true
			} else {
				if !roleSeen || g.Level > roleMax {
					roleMax = g.Level
				}
				roleSeen = true
			}
		}
		switch {
		case userSeen:
			return userMax
		case roleSeen:
			return roleMax
		}
	}
	return LevelNone
}

// ExplainResolve computes the same level as Resolve and returns the grant
// that decided it: the first grant (in the order given) with the winning
// level in the deciding tier and group (user grants before role grants).
// The grant is nil when no grant decided: no matching grant (LevelNone), a
// disabled subject (LevelNone) or an administrator (LevelControl). Used to
// show administrators which grant is in effect ("what may user X do?").
func ExplainResolve(s Subject, c CapRef, grants []Grant, now time.Time) (Level, *Grant) {
	if s.Disabled {
		return LevelNone, nil
	}
	if s.IsAdmin {
		return LevelControl, nil
	}
	tiers := [...]struct {
		kind TargetKind
		id   string
		skip bool
	}{
		{TargetCapability, c.CapabilityID, false},
		{TargetDevice, c.DeviceID, false},
		{TargetArea, c.AreaID, c.AreaID == ""},
		{TargetAll, "", false},
	}
	for _, t := range tiers {
		if t.skip {
			continue
		}
		var userBest, roleBest *Grant
		for i := range grants {
			g := &grants[i]
			if g.Target != t.kind || g.TargetID != t.id || !g.forSubject(s) || !g.validAt(now) {
				continue
			}
			if g.UserID != "" {
				if userBest == nil || g.Level > userBest.Level {
					userBest = g
				}
			} else if roleBest == nil || g.Level > roleBest.Level {
				roleBest = g
			}
		}
		for _, best := range []*Grant{userBest, roleBest} {
			if best != nil {
				out := *best
				return out.Level, &out
			}
		}
	}
	return LevelNone, nil
}
