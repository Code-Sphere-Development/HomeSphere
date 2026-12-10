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
	// Only time windows, weekdays and the sun need the location.
	var geo Geo
	now := r.e.deps.Clock.Now()
	switch n.Type {
	case "time_window", "weekday", "sun":
		geo = r.e.geo()
		now = now.In(geo.Loc)
	}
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
			// If the value's start is unknown (seen first at engine/rule
			// start or after an outage), observation starts then: until
			// the duration is observed it is undetermined, afterwards it
			// holds.
			since, known, ok := r.e.valueSince(n.CapabilityID, n.Key, v)
			switch {
			case !ok:
				res.t, res.reason = triUndetermined, ReasonSinceUnknown
			case now.Sub(since) >= time.Duration(n.ForSeconds)*time.Second:
			case known:
				res.t = triFalse
			default:
				res.t, res.reason = triUndetermined, ReasonSinceUnknown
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
	case "timer":
		capID, err := r.e.timerCapability(ctx, n.TimerID)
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
		res.t = triOf(match(v, n.To))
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
	case "sun":
		if !geo.Set {
			return condResult{t: triUndetermined, reason: ReasonNoLocation}
		}
		ev, ok := sunEventOf(now, geo, n.Event)
		if !ok {
			return condResult{t: triUndetermined, reason: ReasonNoSunEvent}
		}
		ev = ev.Add(time.Duration(n.OffsetMinutes) * time.Minute)
		// "before" holds until the event, "after" from it on.
		return condResult{t: triOf(now.Before(ev) == (n.When == "before")), value: ev.Format("15:04")}
	case "script":
		return r.scriptCondition(ctx, n)
	case "trigger":
		// Which trigger started the run: false without an ID (a trigger
		// that has none, a state rule's evaluation).
		return condResult{t: triOf(r.trig.ID != "" && slices.Contains(n.IDs, r.trig.ID)), value: r.trig.ID}
	case "calendar_active":
		return r.calendarActive(ctx, n, now)
	case "automation_active":
		return r.automationActive(ctx, n)
	default:
		return condResult{t: triUndetermined, reason: ReasonUnsupported}
	}
}

// calendarActive decides calendar_active as the rule's owner.
func (r *runner) calendarActive(ctx context.Context, n *Node, now time.Time) condResult {
	cal := r.e.deps.Calendar
	if cal == nil {
		return condResult{t: triUndetermined, reason: ReasonUnsupported}
	}
	ok, err := cal.CalendarActive(ctx, r.actor, n.CalendarIDs, n.Match, now)
	switch {
	case errors.Is(err, ErrCalendarNoRight):
		return condResult{t: triUndetermined, reason: ReasonNoRight}
	case errors.Is(err, ErrCalendarMissing):
		return condResult{t: triUndetermined, reason: ReasonMissing}
	case err != nil:
		return condResult{t: triUndetermined, reason: ReasonError}
	}
	return condResult{t: triOf(ok), value: ok}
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
		if r.e.deviceDisabled(ctx, capID) {
			res.reason = ReasonDeviceDisabled
		}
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
	case "timer":
		if id, err := e.timerCapability(ctx, n.TimerID); err == nil {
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

// sinceEntry is the last observed value of a capability key and since
// when it is observed. known is true if since is the moment the value
// changed (an observed edge); false if since is only when the engine first
// saw the value (at engine or rule start, or when it returned after an
// outage). since is zero while the capability is unavailable.
type sinceEntry struct {
	value any
	ok    bool
	known bool
	since time.Time
}

// snapshotSinceLocked starts observing a watched capability at now (start
// unknown); e.mu is held.
func (e *Engine) snapshotSinceLocked(capID string, st devices.CapState, now time.Time) {
	for k := range e.watchSince[capID] {
		if e.since[capID] == nil {
			e.since[capID] = map[string]*sinceEntry{}
		}
		if e.since[capID][k] == nil {
			e.since[capID][k] = firstSighting(st, k, now)
		}
	}
}

func firstSighting(st devices.CapState, key string, now time.Time) *sinceEntry {
	v, ok := capValue(st, key)
	en := &sinceEntry{value: v, ok: ok}
	if ok {
		en.since = now
	}
	return en
}

// observeSinceLocked follows a state change of a watched capability: a
// changed value while available is an edge (known since); a value after an
// outage starts an observation with unknown start; repeating the same value
// changes nothing; e.mu is held.
func (e *Engine) observeSinceLocked(capID string, st devices.CapState, now time.Time) {
	for k := range e.watchSince[capID] {
		if e.since[capID] == nil {
			e.since[capID] = map[string]*sinceEntry{}
		}
		en := e.since[capID][k]
		if en == nil {
			e.since[capID][k] = firstSighting(st, k, now)
			continue
		}
		v, ok := capValue(st, k)
		if en.ok == ok && valuesEqual(en.value, v) {
			continue
		}
		switch {
		case en.ok && ok:
			en.since, en.known = now, true
		case ok:
			en.since, en.known = now, false
		default:
			en.since, en.known = time.Time{}, false
		}
		en.value, en.ok = v, ok
	}
}

// valueSince returns since when the capability key has been observed with
// value v and whether that is the value's real start (known); ok is false
// if the engine does not observe it with that value.
func (e *Engine) valueSince(capID, key string, v any) (since time.Time, known, ok bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	en := e.since[capID][key]
	if en == nil || !en.ok || en.since.IsZero() || !valuesEqual(en.value, v) {
		return time.Time{}, false, false
	}
	return en.since, en.known, true
}

// nextForCheck returns how long until a "for at least" state condition in
// n whose value currently holds may be reached by the passing of time (the
// shortest positive remaining duration); ok is false if there is none.
func (e *Engine) nextForCheck(n *Node, now time.Time) (time.Duration, bool) {
	var best time.Duration
	found := false
	var walk func(n *Node)
	walk = func(n *Node) {
		if n.Type == "state" && n.ForSeconds > 0 {
			e.mu.Lock()
			en := e.since[n.CapabilityID][n.Key]
			var since time.Time
			if en != nil && en.ok && stateTargetHolds(*n, en.value) {
				since = en.since
			}
			e.mu.Unlock()
			if !since.IsZero() {
				if d := since.Add(time.Duration(n.ForSeconds) * time.Second).Sub(now); d > 0 && (!found || d < best) {
					best, found = d, true
				}
			}
		}
		for i := range n.Items {
			walk(&n.Items[i])
		}
	}
	walk(n)
	return best, found
}

// collectSince records the capability keys read by "for at least" state
// conditions in n.
func (rt *ruleRT) collectSince(n *Node) { addSinceKeys(rt.sinceKeys, n) }

// addSinceKeys adds the capability keys read by "for at least" state
// conditions in n to keys.
func addSinceKeys(keys map[string]map[string]bool, n *Node) {
	if n == nil {
		return
	}
	if n.Type == "state" && n.ForSeconds > 0 && n.CapabilityID != "" {
		if keys[n.CapabilityID] == nil {
			keys[n.CapabilityID] = map[string]bool{}
		}
		keys[n.CapabilityID][n.Key] = true
	}
	for i := range n.Items {
		addSinceKeys(keys, &n.Items[i])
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
