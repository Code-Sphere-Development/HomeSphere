package policy

import (
	"context"
	"database/sql"
	"sort"
	"time"

	"smarthome/internal/ids"
	"smarthome/internal/store"
)

// CapMove describes a capability that changes its device and/or area.
// From and To carry the same CapabilityID.
type CapMove struct {
	From, To CapRef
}

// ReducedAccess reports a user whose effective level on a moved capability
// is lower after the move than before (at the time of the move), because the
// old situation could not be reproduced without handing out more rights.
type ReducedAccess struct {
	UserID, CapabilityID string
	Before, After        Level
}

// PreserveOnMoveTx creates, inside tx, the capability grants that keep the
// users' effective levels on each moved capability as they were where that
// is possible without granting anyone more (see preserveOnMove for the
// rule). Call it before the capabilities are moved or any grant on the old
// device is deleted. It returns the number of created grants and the users
// that end up with less access (administrators and disabled users, whose
// effective level does not depend on grants, are not reported). It
// publishes nothing: after commit the caller calls NotifyChanged.
func (s *Store) PreserveOnMoveTx(ctx context.Context, tx *sql.Tx, moves []CapMove, now time.Time) (int, []ReducedAccess, error) {
	if len(moves) == 0 {
		return 0, nil, nil
	}
	grants, err := loadAllFrom(ctx, tx)
	if err != nil {
		return 0, nil, err
	}
	subjects, err := loadSubjects(ctx, tx)
	if err != nil {
		return 0, nil, err
	}
	added, reduced := preserveOnMove(grants, subjects, moves, now)
	created := store.FormatTime(time.Now())
	for _, g := range added {
		if err := validate(g); err != nil {
			return 0, nil, err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO grants (id, user_id, role_id, target_kind, target_id, level, valid_from, valid_until, created_at)
			 VALUES (?,?,?,?,?,?,?,?,?)`,
			ids.New(), nullStr(g.UserID), nullStr(g.RoleID), string(g.Target), g.TargetID, int(g.Level),
			fmtTime(g.ValidFrom), fmtTime(g.ValidUntil), created); err != nil {
			return 0, nil, err
		}
	}
	return len(added), reduced, nil
}

// loadSubjects returns every user with its roles and flags.
func loadSubjects(ctx context.Context, tx *sql.Tx) ([]Subject, error) {
	rows, err := tx.QueryContext(ctx, `SELECT u.id, u.is_admin, u.disabled, COALESCE(ur.role_id, '')
		FROM users u LEFT JOIN user_roles ur ON ur.user_id = u.id ORDER BY u.id, ur.role_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Subject
	for rows.Next() {
		var uid, rid string
		var admin, disabled bool
		if err := rows.Scan(&uid, &admin, &disabled, &rid); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].UserID != uid {
			out = append(out, Subject{UserID: uid, IsAdmin: admin, Disabled: disabled})
		}
		if rid != "" {
			last := &out[len(out)-1]
			last.RoleIDs = append(last.RoleIDs, rid)
		}
	}
	return out, rows.Err()
}

// subjectKey is the subject a grant is for: a user or a role.
type subjectKey struct{ user, role string }

func keyOf(g Grant) subjectKey { return subjectKey{g.UserID, g.RoleID} }

type tier struct {
	kind TargetKind
	id   string
}

// tiersOf lists the tiers Resolve consults for c, most specific first.
func tiersOf(c CapRef) []tier {
	ts := []tier{{TargetCapability, c.CapabilityID}, {TargetDevice, c.DeviceID}}
	if c.AreaID != "" {
		ts = append(ts, tier{TargetArea, c.AreaID})
	}
	return append(ts, tier{TargetAll, ""})
}

func (t tier) matches(g Grant) bool { return g.Target == t.kind && g.TargetID == t.id }

// preserveOnMove returns the grants (without IDs) to add for the moves and
// the users left with less access. Existing grants are never changed; the
// caller may afterwards delete the grants on the old device if no
// capability is left there (merge). Grants whose validity has ended are
// ignored throughout.
//
// The rule is restrictive ("Zusammenführen im Zweifel restriktiv"): nobody
// gets more than before, and role rights are never turned into personal
// grants. Per moved capability C:
//
//  1. Capability grants on C stay as they are: they are more specific than
//     anything else and keep deciding.
//  2. Per subject (user or role) k without a live capability grant on C:
//     let "old tier" be the first of device(From), area(From), all that has
//     a live grant for k, and "new tier" the first of device(To), area(To),
//     all. If they are the same tier (for example the shared area when both
//     devices are in one area, or the all tier), nothing is needed.
//     Otherwise k's live grants of the old tier are copied onto C as
//     capability grants of k (same level and validity). So device grants on
//     From become capability grants, area grants of From's area do too when
//     the area changes (unless a device grant of k on From already decided),
//     and a subject that gains a device/area grant only at the new place is
//     shielded by a copy of what decided before (a LevelNone grant if
//     nothing did). Role grants stay role grants.
//  3. Step 2 is exact per subject, but Resolve combines a user's own grants
//     with all its roles' grants per tier, and validity windows let lower
//     tiers decide at some times. So every user is checked at now and at
//     every future validity boundary. Where the user would get MORE than
//     before, a personal shield is added for those intervals only: a user
//     grant on C with min(level before, level from the user's own grants
//     before). The user's own step-2 copies are then re-issued only for the
//     intervals where they do not exceed the old level, because user grants
//     on one tier combine by maximum. Shields only ever lower a level and
//     never exceed what the user's own grants gave, so removing a user from
//     a role later never leaves a role right behind.
//     Where the user gets LESS than before, nothing is materialized; the
//     loss at the time of the move is reported as ReducedAccess.
func preserveOnMove(grants []Grant, users []Subject, moves []CapMove, now time.Time) ([]Grant, []ReducedAccess) {
	var out []Grant
	var reduced []ReducedAccess
	for _, m := range moves {
		added, red := preserveOne(grants, users, m, now)
		out = append(out, added...)
		reduced = append(reduced, red...)
	}
	return out, reduced
}

func preserveOne(grants []Grant, users []Subject, m CapMove, now time.Time) ([]Grant, []ReducedAccess) {
	oldTiers, newTiers := tiersOf(m.From), tiersOf(m.To)
	capTier := oldTiers[0]

	// Step 2: per subject key, on live grants only.
	var live []Grant
	for _, g := range grants {
		if g.ValidUntil == nil || g.ValidUntil.After(now) {
			live = append(live, g)
		}
	}
	keys := map[subjectKey]bool{}
	var order []subjectKey
	for _, g := range live {
		k := keyOf(g)
		if keys[k] {
			continue
		}
		for _, t := range append(oldTiers[1:], newTiers[1:]...) {
			if t.matches(g) {
				keys[k] = true
				order = append(order, k)
				break
			}
		}
	}
	firstTier := func(k subjectKey, ts []tier) (tier, bool) {
		for _, t := range ts {
			for _, g := range live {
				if keyOf(g) == k && t.matches(g) {
					return t, true
				}
			}
		}
		return tier{}, false
	}
	var added []Grant
	for _, k := range order {
		if _, hasCap := firstTier(k, oldTiers[:1]); hasCap {
			continue
		}
		oldT, oldOK := firstTier(k, oldTiers[1:])
		newT, newOK := firstTier(k, newTiers[1:])
		if oldOK == newOK && oldT == newT {
			continue
		}
		if !oldOK {
			added = append(added, Grant{UserID: k.user, RoleID: k.role, Target: capTier.kind, TargetID: capTier.id, Level: LevelNone})
			continue
		}
		for _, g := range live {
			if keyOf(g) == k && oldT.matches(g) {
				c := g
				c.ID, c.Target, c.TargetID = "", capTier.kind, capTier.id
				added = append(added, c)
			}
		}
	}

	// Step 3: per user, shield where the level would rise.
	for _, full := range users {
		u := Subject{UserID: full.UserID, RoleIDs: full.RoleIDs} // flags do not change grants
		own := Subject{UserID: full.UserID}
		after := append(append([]Grant{}, grants...), added...)
		instants := futureBoundaries(after, u, now)
		rises := false
		for _, at := range instants {
			if Resolve(u, m.To, after, at) > Resolve(u, m.From, grants, at) {
				rises = true
				break
			}
		}
		if !rises {
			continue
		}
		var mine, others []Grant
		for _, g := range added {
			if g.UserID == u.UserID {
				mine = append(mine, g)
			} else {
				others = append(others, g)
			}
		}
		// Desired personal level per interval; -1 means no personal grant.
		want := make([]Level, len(instants))
		for i, at := range instants {
			before, now2 := Resolve(u, m.From, grants, at), Resolve(u, m.To, after, at)
			switch {
			case now2 > before:
				want[i] = min(before, Resolve(own, m.From, grants, at))
			case anyValid(mine, at):
				want[i] = now2 // decided by the user's own copies, which do not exceed before
			default:
				want[i] = -1
			}
		}
		added = append(others, intervals(u.UserID, capTier, instants, want)...)
	}

	var reduced []ReducedAccess
	after := append(append([]Grant{}, grants...), added...)
	for _, full := range users {
		if full.IsAdmin || full.Disabled {
			continue
		}
		u := Subject{UserID: full.UserID, RoleIDs: full.RoleIDs}
		if b, a := Resolve(u, m.From, grants, now), Resolve(u, m.To, after, now); a < b {
			reduced = append(reduced, ReducedAccess{UserID: u.UserID, CapabilityID: capTier.id, Before: b, After: a})
		}
	}
	return added, reduced
}

func anyValid(gs []Grant, at time.Time) bool {
	for _, g := range gs {
		if g.validAt(at) {
			return true
		}
	}
	return false
}

// futureBoundaries returns now followed by every distinct validity boundary
// after now of the grants that apply to s, ascending. Resolve for s is
// constant between consecutive instants.
func futureBoundaries(grants []Grant, s Subject, now time.Time) []time.Time {
	seen := map[time.Time]bool{}
	var bs []time.Time
	for _, g := range grants {
		if !g.forSubject(s) {
			continue
		}
		for _, t := range []*time.Time{g.ValidFrom, g.ValidUntil} {
			if t != nil && t.After(now) && !seen[t.UTC()] {
				seen[t.UTC()] = true
				bs = append(bs, t.UTC())
			}
		}
	}
	sort.Slice(bs, func(i, j int) bool { return bs[i].Before(bs[j]) })
	return append([]time.Time{now}, bs...)
}

// intervals returns user grants on the capability tier with level want[i]
// during [instants[i], instants[i+1]); the first interval starts open, the
// last ends open, adjacent equal levels are joined and want[i] < 0 leaves
// the interval without a grant.
func intervals(userID string, capTier tier, instants []time.Time, want []Level) []Grant {
	var out []Grant
	open := false // the last grant in out is still running
	for i, at := range instants {
		lv := want[i]
		if open && out[len(out)-1].Level == lv {
			continue
		}
		if open {
			end := at
			out[len(out)-1].ValidUntil = &end
			open = false
		}
		if lv < 0 {
			continue
		}
		g := Grant{UserID: userID, Target: capTier.kind, TargetID: capTier.id, Level: lv}
		if i > 0 {
			start := at
			g.ValidFrom = &start
		}
		out = append(out, g)
		open = true
	}
	return out
}
