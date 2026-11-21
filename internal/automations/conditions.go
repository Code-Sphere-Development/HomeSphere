package automations

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/policy"
)

// tri is the outcome of a condition: undetermined when it cannot be
// decided (a capability unavailable or unknown, no right, unsupported).
type tri int8

const (
	triFalse tri = iota
	triTrue
	triUndetermined
)

func (t tri) String() string {
	switch t {
	case triTrue:
		return CondTrue
	case triFalse:
		return CondFalse
	}
	return CondUndetermined
}

func triOf(b bool) tri {
	if b {
		return triTrue
	}
	return triFalse
}

// condResult is a leaf's outcome with what it saw.
type condResult struct {
	t      tri
	value  any
	capID  string
	reason string
}

// evalCondition evaluates n; steps (if non-nil) receives a step per node.
// on_undetermined on a node turns its undetermined outcome into true or
// false.
func (r *runner) evalCondition(ctx context.Context, n *Node, path string, steps *[]Step) tri {
	var res condResult
	switch n.Type {
	case "and", "or":
		res.t = triOf(n.Type == "and")
		for i := range n.Items {
			t := r.evalCondition(ctx, &n.Items[i], fmt.Sprintf("%s.items[%d]", path, i), steps)
			if n.Type == "and" && t == triFalse || n.Type == "or" && t == triTrue {
				res.t = t
				break
			}
			if t == triUndetermined {
				res.t = triUndetermined
			}
		}
	case "not":
		if len(n.Items) == 1 {
			switch r.evalCondition(ctx, &n.Items[0], path+".items[0]", steps) {
			case triTrue:
				res.t = triFalse
			case triFalse:
				res.t = triTrue
			default:
				res.t = triUndetermined
			}
		} else {
			res = condResult{t: triUndetermined, reason: ReasonInvalid}
		}
	default:
		res = r.evalLeaf(ctx, n)
	}
	step := Step{Path: path, Type: n.Type, CapabilityID: res.capID, Value: res.value, Reason: res.reason}
	if res.t == triUndetermined && n.OnUndetermined != nil {
		res.t = triOf(*n.OnUndetermined)
		step.Reason = joinReason(step.Reason, "on_undetermined")
	}
	step.Result = res.t.String()
	if steps != nil {
		step.At = r.e.deps.Clock.Now()
		*steps = append(*steps, step)
	}
	return res.t
}

func joinReason(a, b string) string {
	if a == "" {
		return b
	}
	return a + "," + b
}

func (r *runner) evalLeaf(ctx context.Context, n *Node) condResult {
	now := r.e.deps.Clock.Now().In(r.e.deps.Location)
	switch n.Type {
	case "state":
		st, res, ok := r.readState(ctx, n.CapabilityID)
		if !ok {
			return res
		}
		v, ok := capValue(st, n.Key)
		if !ok {
			return condResult{t: triUndetermined, capID: n.CapabilityID, reason: ReasonNoValue}
		}
		res.value = v
		res.t = triOf(stateTargetHolds(*n, v))
		if res.t == triTrue && n.ForSeconds > 0 {
			// "for at least": since when the value is held, as observed by
			// the engine (repeated identical reports do not restart it).
			// Not observed since start: undetermined.
			since, ok := r.e.valueSince(n.CapabilityID, n.Key, v)
			switch {
			case !ok:
				res.t, res.reason = triUndetermined, ReasonSinceUnknown
			case now.Sub(since) < time.Duration(n.ForSeconds)*time.Second:
				res.t = triFalse
			}
		}
		return res
	case "mode":
		capID, err := r.e.modeCapability(ctx, n.ModeID)
		if err != nil {
			return condResult{t: triUndetermined, reason: ReasonMissing}
		}
		st, res, ok := r.readState(ctx, capID)
		if !ok {
			return res
		}
		v, ok := modeValue(st)
		if !ok {
			return condResult{t: triUndetermined, capID: capID, reason: ReasonNoValue}
		}
		res.value = v
		if n.To == nil {
			b, isBool := v.(bool)
			s, _ := v.(string)
			res.t = triOf(isBool && b || s != "")
		} else {
			res.t = triOf(match(v, n.To))
		}
		return res
	case "presence":
		capID, err := r.e.presenceCapability(ctx, n.PersonID)
		if err != nil {
			return condResult{t: triUndetermined, reason: ReasonMissing}
		}
		st, res, ok := r.readState(ctx, capID)
		if !ok {
			return res
		}
		p, ok := presentValue(st)
		if !ok {
			return condResult{t: triUndetermined, capID: capID, reason: ReasonNoValue}
		}
		res.value = presenceWord(p)
		res.t = triOf(match(res.value, n.To))
		return res
	case "time_window":
		from, _ := n.From.(string)
		to, _ := n.To.(string)
		f, ok1 := minutesOf(from)
		t, ok2 := minutesOf(to)
		if !ok1 || !ok2 {
			return condResult{t: triUndetermined, reason: ReasonInvalid}
		}
		m := now.Hour()*60 + now.Minute()
		in := f == t || (f < t && m >= f && m < t) || (f > t && (m >= f || m < t))
		return condResult{t: triOf(in), value: now.Format("15:04")}
	case "weekday":
		d := strings.ToLower(now.Weekday().String()[:3])
		return condResult{t: triOf(slices.Contains(n.Weekdays, d)), value: d}
	default:
		// sun (needs the location, Task 5) and script (Task 7).
		return condResult{t: triUndetermined, reason: ReasonUnsupported}
	}
}

func minutesOf(s string) (int, bool) {
	if !timeRe.MatchString(s) {
		return 0, false
	}
	return int(s[0]-'0')*600 + int(s[1]-'0')*60 + int(s[3]-'0')*10 + int(s[4]-'0'), true
}

// readState reads a capability's state as the owner (view right needed).
// ok is false with an undetermined result if it cannot be read or is not
// available.
func (r *runner) readState(ctx context.Context, capID string) (devices.CapState, condResult, bool) {
	res := condResult{t: triUndetermined, capID: capID}
	lv, err := r.e.deps.Devices.CapabilityLevel(ctx, r.actor, capID)
	switch {
	case errors.Is(err, devices.ErrNotFound):
		res.reason = ReasonMissing
		return devices.CapState{}, res, false
	case err != nil:
		res.reason = ReasonError
		return devices.CapState{}, res, false
	case lv < policy.LevelView:
		res.reason = ReasonNoRight
		return devices.CapState{}, res, false
	}
	st, err := r.e.deps.Devices.State(ctx, capID)
	if err != nil {
		res.reason = ReasonError
		return devices.CapState{}, res, false
	}
	switch st.Availability {
	case devices.AvailAvailable:
		res.t = triFalse
		return st, res, true
	case devices.AvailUnavailable:
		res.reason = ReasonUnavailable
	default:
		res.reason = ReasonUnknown
	}
	return st, res, false
}

// conditionCaps returns the capabilities a condition reads (to re-check a
// waiting condition when one of them changes).
func (e *Engine) conditionCaps(ctx context.Context, n *Node, out map[string]bool) {
	switch n.Type {
	case "state":
		out[n.CapabilityID] = true
	case "mode":
		if id, err := e.modeCapability(ctx, n.ModeID); err == nil {
			out[id] = true
		}
	case "presence":
		if id, err := e.presenceCapability(ctx, n.PersonID); err == nil {
			out[id] = true
		}
	case "and", "or", "not":
		for i := range n.Items {
			e.conditionCaps(ctx, &n.Items[i], out)
		}
	}
}

// sinceEntry is the last observed value of a capability key and when it
// changed to it; a zero since means unknown (no change observed since the
// engine or the rule started).
type sinceEntry struct {
	value any
	ok    bool
	since time.Time
}

// snapshotSinceLocked records the current value of a watched capability
// without a known since; e.mu is held.
func (e *Engine) snapshotSinceLocked(capID string, st devices.CapState) {
	for k := range e.watchSince[capID] {
		if e.since[capID] == nil {
			e.since[capID] = map[string]*sinceEntry{}
		}
		if e.since[capID][k] != nil {
			continue
		}
		v, ok := capValue(st, k)
		e.since[capID][k] = &sinceEntry{value: v, ok: ok}
	}
}

// observeSinceLocked follows a state change of a watched capability: a
// changed value (or availability) starts a new since; repeating the same
// value does not; e.mu is held.
func (e *Engine) observeSinceLocked(capID string, st devices.CapState, now time.Time) {
	for k := range e.watchSince[capID] {
		if e.since[capID] == nil {
			e.since[capID] = map[string]*sinceEntry{}
		}
		v, ok := capValue(st, k)
		en := e.since[capID][k]
		if en == nil {
			e.since[capID][k] = &sinceEntry{value: v, ok: ok}
			continue
		}
		if en.ok == ok && valuesEqual(en.value, v) {
			continue
		}
		en.value, en.ok, en.since = v, ok, time.Time{}
		if ok {
			en.since = now
		}
	}
}

// valueSince returns since when the capability key has had value v; ok is
// false if that is not known.
func (e *Engine) valueSince(capID, key string, v any) (time.Time, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	en := e.since[capID][key]
	if en == nil || !en.ok || en.since.IsZero() || !valuesEqual(en.value, v) {
		return time.Time{}, false
	}
	return en.since, true
}

// collectSince records the capability keys read by "for at least" state
// conditions in n.
func (rt *ruleRT) collectSince(n *Node) {
	if n == nil {
		return
	}
	if n.Type == "state" && n.ForSeconds > 0 && n.CapabilityID != "" {
		if rt.sinceKeys[n.CapabilityID] == nil {
			rt.sinceKeys[n.CapabilityID] = map[string]bool{}
		}
		rt.sinceKeys[n.CapabilityID][n.Key] = true
	}
	for i := range n.Items {
		rt.collectSince(&n.Items[i])
	}
}

func (rt *ruleRT) collectSinceActions(list []Node) {
	for i := range list {
		n := &list[i]
		rt.collectSince(n.Condition)
		if n.Until != nil && conditionTypes[n.Until.Type] {
			rt.collectSince(n.Until)
		}
		rt.collectSinceActions(n.Then)
		rt.collectSinceActions(n.Else)
		rt.collectSinceActions(n.Default)
		for _, o := range n.Options {
			rt.collectSince(o.Condition)
			rt.collectSinceActions(o.Actions)
		}
	}
}
