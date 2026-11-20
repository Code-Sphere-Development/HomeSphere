package policy

import (
	"context"
	"database/sql"
	"sort"
	"time"

	"smarthome/internal/ids"
)

// CapMove describes a capability that changes its device and/or area.
// From and To carry the same CapabilityID.
type CapMove struct {
	From, To CapRef
}

// PreserveOnMoveTx creates, inside tx, the capability grants that keep every
// user's effective level on each moved capability unchanged (see
// preserveOnMove for the rule). Call it before the capabilities are moved or
// any grant on the old device is deleted. It returns the number of created
// grants and publishes nothing: after commit the caller calls NotifyChanged.
func (s *Store) PreserveOnMoveTx(ctx context.Context, tx *sql.Tx, moves []CapMove, now time.Time) (int, error) {
	if len(moves) == 0 {
		return 0, nil
	}
	grants, err := loadAllFrom(ctx, tx)
	if err != nil {
		return 0, err
	}
	subjects, err := loadSubjects(ctx, tx)
	if err != nil {
		return 0, err
	}
	added := preserveOnMove(grants, subjects, moves, now)
	created := time.Now().UTC().Format(time.RFC3339Nano)
	for _, g := range added {
		if err := validate(g); err != nil {
			return 0, err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO grants (id, user_id, role_id, target_kind, target_id, level, valid_from, valid_until, created_at)
			 VALUES (?,?,?,?,?,?,?,?,?)`,
			ids.New(), nullStr(g.UserID), nullStr(g.RoleID), string(g.Target), g.TargetID, int(g.Level),
			fmtTime(g.ValidFrom), fmtTime(g.ValidUntil), created); err != nil {
			return 0, err
		}
	}
	return len(added), nil
}

// loadSubjects returns every user with its roles, as a permission subject.
// IsAdmin and Disabled are left false on purpose: rights are preserved for
// the underlying grants, so they stay correct if a user is later demoted or
// re-enabled.
func loadSubjects(ctx context.Context, tx *sql.Tx) ([]Subject, error) {
	rows, err := tx.QueryContext(ctx, `SELECT u.id, COALESCE(ur.role_id, '')
		FROM users u LEFT JOIN user_roles ur ON ur.user_id = u.id ORDER BY u.id, ur.role_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Subject
	for rows.Next() {
		var uid, rid string
		if err := rows.Scan(&uid, &rid); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].UserID != uid {
			out = append(out, Subject{UserID: uid})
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

// preserveOnMove returns the grants (without IDs) to add so that, for every
// move, each user's level on the capability is the same at its new place
// (To) as it was at its old place (From), now and at every later instant.
// Existing grants are never changed; the caller may afterwards delete the
// grants on the old device if no capability is left there (merge).
//
// Rule, per moved capability C:
//
//  1. Capability grants on C stay as they are: they are more specific than
//     anything else and keep deciding.
//  2. Per subject (user or role) k without a capability grant on C: let
//     "old tier" be the first of device(From), area(From), all that has a
//     grant for k, and "new tier" the first of device(To), area(To), all.
//     If they are the same tier (for example the shared area when both
//     devices are in one area, or the all tier), nothing is needed.
//     Otherwise k's grants of the old tier are copied onto C as capability
//     grants (same level and validity). So device grants on From become
//     capability grants, area grants of From's area do too when the area
//     changes (unless a device grant of k on From already decided), and a
//     subject that gains a device/area grant only at the new place is
//     shielded by a copy of what decided before (a LevelNone grant if
//     nothing did).
//  3. Step 2 is exact per subject, but Resolve combines a user's own grants
//     with all its roles' grants per tier, and validity windows make lower
//     tiers decide at some times. So every user is then checked at now and
//     at every future validity boundary; where any instant differs, the
//     step-2 copies for that user are dropped and replaced by user grants
//     on C that reproduce the old level interval by interval. Those user
//     grants dominate only that user, so the result is exact for all users
//     as they are at the time of the move. (A later change of role
//     membership is evaluated against the new grant set.)
func preserveOnMove(grants []Grant, users []Subject, moves []CapMove, now time.Time) []Grant {
	var out []Grant
	for _, m := range moves {
		out = append(out, preserveOne(grants, users, m, now)...)
	}
	return out
}

func preserveOne(grants []Grant, users []Subject, m CapMove, now time.Time) []Grant {
	oldTiers, newTiers := tiersOf(m.From), tiersOf(m.To)
	capTier := oldTiers[0]

	// Step 2: per subject key.
	keys := map[subjectKey]bool{}
	var order []subjectKey
	for _, g := range grants {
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
			for _, g := range grants {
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
		for _, g := range grants {
			if keyOf(g) == k && oldT.matches(g) {
				c := g
				c.ID, c.Target, c.TargetID = "", capTier.kind, capTier.id
				added = append(added, c)
			}
		}
	}

	// Step 3: verify every user over time; patch where needed.
	for _, u := range users {
		after := append(append([]Grant{}, grants...), added...)
		instants := futureBoundaries(after, u, now)
		same := true
		for _, at := range instants {
			if Resolve(u, m.From, grants, at) != Resolve(u, m.To, after, at) {
				same = false
				break
			}
		}
		if same {
			continue
		}
		kept := added[:0:0]
		for _, g := range added {
			if g.UserID != u.UserID {
				kept = append(kept, g)
			}
		}
		added = kept
		added = append(added, timeline(u, m.From, grants, instants, capTier)...)
	}
	return added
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

// timeline returns user grants on the capability tier that reproduce s's
// level on c at each interval [instants[i], instants[i+1]); the first starts
// open, the last ends open, adjacent intervals with equal level are joined.
func timeline(s Subject, c CapRef, grants []Grant, instants []time.Time, capTier tier) []Grant {
	var out []Grant
	for i, at := range instants {
		lv := Resolve(s, c, grants, at)
		if n := len(out); n > 0 && out[n-1].Level == lv {
			continue
		}
		g := Grant{UserID: s.UserID, Target: capTier.kind, TargetID: capTier.id, Level: lv}
		if i > 0 {
			from := at
			g.ValidFrom = &from
			prev := at
			out[len(out)-1].ValidUntil = &prev
		}
		out = append(out, g)
	}
	return out
}
