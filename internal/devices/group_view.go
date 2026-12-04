package devices

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"smarthome/internal/policy"
)

// groupVis is a group's state as one actor sees it.
type groupVis struct {
	st      CapState
	visible bool
}

// visibleState returns the state of capability id as seen by an actor
// with the given leaf levels: a leaf as stored (visible at Level ≥ View);
// a group derived like recomputeGroupStateTx but only over its visible
// direct members (nested groups recursively, visible if one of their
// members is). With every member visible this is exactly the stored state,
// so hidden members cannot be inferred from counts or availability.
func visibleState(id string, g groupGraph, levels map[string]policy.Level, states map[string]CapState, memo map[string]groupVis) (CapState, bool) {
	if !g.isGroup[id] {
		return states[id], levels[id] >= policy.LevelView
	}
	if m, ok := memo[id]; ok {
		return m.st, m.visible
	}
	memo[id] = groupVis{} // cycles are rejected on write; guard anyway
	var rep groupReport
	var avg levelAvg
	anyAvail, anyUnknown := false, false
	var reportedAt *time.Time
	for _, m := range g.members[id] {
		st, ok := visibleState(m, g, levels, states, memo)
		if !ok {
			continue
		}
		rep.MemberCount++
		if st.ReportedAt != nil && (reportedAt == nil || st.ReportedAt.After(*reportedAt)) {
			t := *st.ReportedAt
			reportedAt = &t
		}
		switch st.Availability {
		case AvailAvailable:
			anyAvail = true
			if rawOn(st.Reported) {
				rep.OnCount++
			}
			avg.add(st.Reported)
		case AvailUnavailable:
		default:
			anyUnknown = true
		}
	}
	rep.On = rep.OnCount > 0
	avg.fill(&rep)
	st := states[id]
	// The latest report of a visible member: the stored time also moves
	// when a hidden member reports.
	st.ReportedAt = reportedAt
	switch {
	case anyAvail:
		st.Availability = AvailAvailable
	case anyUnknown || rep.MemberCount == 0:
		st.Availability = AvailUnknown
	default:
		st.Availability = AvailUnavailable
	}
	b, _ := json.Marshal(rep)
	st.Reported = b
	v := groupVis{st: st, visible: rep.MemberCount > 0}
	memo[id] = v
	return v.st, v.visible
}

func rawOn(reported json.RawMessage) bool {
	var v struct {
		On bool `json:"on"`
	}
	return len(reported) > 0 && json.Unmarshal(reported, &v) == nil && v.On
}

// GroupStateFor returns the state of the group capability groupCapID as
// the actor sees it (see ListVisible: derived over the members the actor
// can see). visible is false if the actor sees no member.
func (r *Registry) GroupStateFor(ctx context.Context, a policy.Actor, groupCapID string) (CapState, bool, error) {
	eval, err := r.engine.Evaluator(ctx, a)
	if err != nil {
		return CapState{}, false, err
	}
	g, err := loadGroupGraph(ctx, r.db)
	if err != nil {
		return CapState{}, false, err
	}
	if !g.isGroup[groupCapID] {
		return CapState{}, false, ErrNotFound
	}
	out, err := r.groupStates(ctx, eval, g, []string{groupCapID})
	if err != nil {
		return CapState{}, false, err
	}
	st, ok := out[groupCapID]
	return st, ok, nil
}

// GroupStatesFor is GroupStateFor for many groups at once, with one
// permission evaluator, one group graph and one state query: the result
// holds the groups the actor sees at least one member of. IDs that are not
// group capabilities are left out.
func (r *Registry) GroupStatesFor(ctx context.Context, a policy.Actor, groupCapIDs []string) (map[string]CapState, error) {
	eval, err := r.engine.Evaluator(ctx, a)
	if err != nil {
		return nil, err
	}
	g, err := loadGroupGraph(ctx, r.db)
	if err != nil {
		return nil, err
	}
	var groups []string
	for _, id := range groupCapIDs {
		if g.isGroup[id] {
			groups = append(groups, id)
		}
	}
	return r.groupStates(ctx, eval, g, groups)
}

// groupStates derives the visible state of the given groups (all in g).
func (r *Registry) groupStates(ctx context.Context, eval func(policy.CapRef) policy.Level, g groupGraph, groups []string) (map[string]CapState, error) {
	out := map[string]CapState{}
	if len(groups) == 0 {
		return out, nil
	}
	// The groups, their nested groups and their leaves.
	var ids, leaves []string
	seen, seenLeaf := map[string]bool{}, map[string]bool{}
	var walk func(string)
	walk = func(id string) {
		if seen[id] {
			return
		}
		seen[id] = true
		ids = append(ids, id)
		for _, m := range g.members[id] {
			walk(m)
		}
	}
	for _, grp := range groups {
		walk(grp)
		for _, l := range g.leaves(grp) {
			if !seenLeaf[l] {
				seenLeaf[l] = true
				leaves = append(leaves, l)
			}
		}
	}
	refs, err := capRefs(ctx, r.db, leaves)
	if err != nil {
		return nil, err
	}
	levels := map[string]policy.Level{}
	for _, ref := range refs {
		levels[ref.CapabilityID] = eval(ref)
	}
	states := map[string]CapState{}
	for start := 0; start < len(ids); start += stateBatch {
		chunk := ids[start:min(start+stateBatch, len(ids))]
		if err := loadStates(ctx, r.db, chunk, states); err != nil {
			return nil, err
		}
	}
	memo := map[string]groupVis{}
	for _, grp := range groups {
		if st, ok := visibleState(grp, g, levels, states, memo); ok {
			out[grp] = st
		}
	}
	return out, nil
}

// stateBatch bounds the IDs of one state query (SQLite variable limit).
const stateBatch = 500

// loadStates adds the state of the given capabilities to states.
func loadStates(ctx context.Context, q querier, ids []string, states map[string]CapState) error {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := q.QueryContext(ctx, `SELECT c.id, `+stateCols+` FROM capabilities c
		LEFT JOIN capability_state s ON s.capability_id = c.id
		WHERE c.id IN (?`+strings.Repeat(",?", len(ids)-1)+`)`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var raw stateRaw
		if err := rows.Scan(append([]any{&id}, raw.dest()...)...); err != nil {
			return err
		}
		if states[id], err = raw.state(); err != nil {
			return err
		}
	}
	return rows.Err()
}

// GroupAncestors maps every capability that is a group member to the
// group capabilities containing it, directly or through nested groups
// (sorted). A member's state change can change each of their states as an
// actor sees them.
func (r *Registry) GroupAncestors(ctx context.Context) (map[string][]string, error) {
	g, err := loadGroupGraph(ctx, r.db)
	if err != nil {
		return nil, err
	}
	parents := map[string][]string{}
	for grp, ms := range g.members {
		for _, m := range ms {
			parents[m] = append(parents[m], grp)
		}
	}
	out := map[string][]string{}
	for id := range parents {
		seen := map[string]bool{}
		queue := append([]string(nil), parents[id]...)
		for len(queue) > 0 {
			p := queue[0]
			queue = queue[1:]
			if seen[p] {
				continue
			}
			seen[p] = true
			queue = append(queue, parents[p]...)
		}
		for p := range seen {
			out[id] = append(out[id], p)
		}
		sort.Strings(out[id])
	}
	return out, nil
}
