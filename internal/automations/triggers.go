package automations

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strconv"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/health"
	"smarthome/internal/helpers"
	"smarthome/internal/ids"
)

// TriggerInfo describes what started a run (stored as the trace's
// trigger). DryRun takes one as the simulated trigger.
type TriggerInfo struct {
	Type  string `json:"type"`
	Index int    `json:"index"`
	// ID is the ID the trigger has in the rule's definition (empty if it
	// has none); the engine fills it in from Index.
	ID           string         `json:"id,omitempty"`
	CapabilityID string         `json:"capability_id,omitempty"`
	DeviceID     string         `json:"device_id,omitempty"`
	PluginID     string         `json:"plugin_id,omitempty"`
	From         any            `json:"from,omitempty"`
	To           any            `json:"to,omitempty"`
	Event        string         `json:"event,omitempty"`
	Seq          int64          `json:"seq,omitempty"`
	Kind         string         `json:"kind,omitempty"`
	Detail       map[string]any `json:"detail,omitempty"`
	At           time.Time      `json:"at"`
	Simulated    bool           `json:"simulated,omitempty"`
}

// compiledTrigger is a trigger with its resolved capability (mode and
// presence triggers watch the helper capability).
type compiledTrigger struct {
	idx   int
	node  Node
	capID string
}

// needsPrev reports whether the trigger compares a state with the previous one.
func (t compiledTrigger) needsPrev() bool {
	switch t.node.Type {
	case "state", "availability", "mode", "presence":
		return true
	}
	return false
}

// forTimer is a pending for_seconds: the trigger fires when the new state
// still holds after the duration.
type forTimer struct {
	t     Timer
	info  TriggerInfo
	value any // the value at the edge (for triggers without to/op)
}

// onState matches a state change of a capability against the rule's
// triggers on it. Transitions from unknown/unavailable never fire state,
// mode or presence triggers (restart protection); availability triggers
// exist for those.
func (rt *ruleRT) onState(ctx context.Context, se devices.StateEvent, prev devices.CapState, known bool, at time.Time) {
	cur := se.State
	for _, t := range rt.triggers {
		if t.capID != se.CapabilityID {
			continue
		}
		n := t.node
		info := TriggerInfo{Type: n.Type, Index: t.idx, ID: n.ID, CapabilityID: se.CapabilityID, DeviceID: se.DeviceID, At: at}
		switch n.Type {
		case "state":
			rt.checkFor(t, cur)
			if !known {
				continue
			}
			from, to, ok := stateEdge(n, prev, cur)
			if !ok {
				continue
			}
			info.From, info.To = from, to
			if n.ForSeconds > 0 {
				rt.armFor(ctx, t, info, to)
				continue
			}
			rt.fire(info)
		case "availability":
			// A pending "for" ends when the device is no longer in the
			// state the trigger waits for.
			rt.checkFor(t, cur)
			if known && availabilityEdge(n, prev, cur) {
				info.From, info.To = string(prev.Availability), string(cur.Availability)
				if n.ForSeconds > 0 {
					rt.armFor(ctx, t, info, nil)
					continue
				}
				rt.fire(info)
			}
		case "mode":
			pv, okp := modeValue(prev)
			cv, okc := modeValue(cur)
			if known && okp && okc && !valuesEqual(pv, cv) && (n.To == nil || match(cv, n.To)) {
				info.From, info.To = pv, cv
				rt.fire(info)
			}
		case "presence":
			pv, okp := presentValue(prev)
			cv, okc := presentValue(cur)
			if known && okp && okc && pv != cv && match(presenceWord(cv), n.To) {
				info.From, info.To = presenceWord(pv), presenceWord(cv)
				rt.fire(info)
			}
		}
	}
}

func (rt *ruleRT) onDeviceEvent(ev devices.DeviceEvent, at time.Time) {
	for _, t := range rt.triggers {
		switch {
		case t.node.Type == "event" && eventMatches(t.node, ev):
			rt.fire(TriggerInfo{Type: "event", Index: t.idx, CapabilityID: ev.CapabilityID, DeviceID: ev.DeviceID,
				Event: ev.Event, Seq: ev.Seq, At: at})
		case t.node.Type == "timer_finished" && t.capID == ev.CapabilityID && ev.Event == helpers.TimerEventFinished:
			rt.fire(TriggerInfo{Type: "timer_finished", Index: t.idx, CapabilityID: ev.CapabilityID, DeviceID: ev.DeviceID,
				Event: ev.Event, Seq: ev.Seq, At: at, Detail: map[string]any{"timer_id": t.node.TimerID}})
		}
	}
}

// onHealth runs on the event loop: it decides from the engine's caches and
// leaves database work to background goroutines. A trigger with for_seconds
// waits that long for the problem to stay open (see armHealthFor).
func (rt *ruleRT) onHealth(h healthInfo, at time.Time) {
	for _, t := range rt.triggers {
		if t.node.Type != "health" || !h.matches(t.node) {
			continue
		}
		if t.node.ForSeconds > 0 {
			rt.armHealthFor(t, h)
			continue
		}
		rt.deliverHealth(t, h, at)
	}
}

// deliverHealth hands one health occurrence to the rule if its owner may
// have it: platform problems only for administrators, device problems only
// for capabilities the owner can see.
func (rt *ruleRT) deliverHealth(t compiledTrigger, h healthInfo, at time.Time) {
	info := TriggerInfo{Type: "health", Index: t.idx, Kind: h.kind, CapabilityID: h.capID, DeviceID: h.devID,
		PluginID: h.pluginID, Detail: h.detail, At: at}
	switch {
	case platformHealth(t.node):
		owner, known := rt.e.ownerPeek(rt.a.OwnerUserID)
		if !known {
			// Not cached (cleared by a role change or lost events):
			// decided in the background, never dropped as a miss.
			rt.fireIfPlatformOwner(info, h)
			return
		}
		if !owner.readsPlatform() {
			rt.refuseHealth(t.idx, h, at)
			return
		}
	case h.capID != "":
		// Device health of a capability the owner cannot see is
		// skipped silently (the rule must not learn about it).
		ok, known := rt.e.viewCached(rt.a.OwnerUserID, h.capID)
		if !known {
			rt.fireIfVisible(info)
			return
		}
		if !ok {
			return
		}
	}
	rt.fire(info)
}

// healthKey identifies one occurrence of a problem for one trigger.
func healthKey(idx int, h healthInfo) string {
	return strconv.Itoa(idx) + "\x00" + h.kind + "\x00" + h.capID + "\x00" + h.devID + "\x00" + h.pluginID
}

// armHealthFor starts the for_seconds wait of a health trigger unless one is
// pending for the same problem; when it expires without the problem having
// been resolved, the occurrence is delivered.
func (rt *ruleRT) armHealthFor(t compiledTrigger, h healthInfo) {
	key := healthKey(t.idx, h)
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.closed || rt.healthFor[key] != nil {
		return
	}
	ft := &forTimer{}
	d := time.Duration(t.node.ForSeconds) * time.Second
	ft.t = rt.e.deps.Clock.AfterFunc(d, func() {
		rt.mu.Lock()
		if rt.closed || rt.healthFor[key] != ft {
			rt.mu.Unlock()
			return
		}
		delete(rt.healthFor, key)
		rt.mu.Unlock()
		rt.deliverHealth(t, h, rt.e.deps.Clock.Now())
	})
	if rt.healthFor == nil {
		rt.healthFor = map[string]*forTimer{}
	}
	rt.healthFor[key] = ft
}

// onHealthResolved cancels the for_seconds waits of the problem that was
// resolved.
func (rt *ruleRT) onHealthResolved(h healthInfo) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	for _, t := range rt.triggers {
		if t.node.Type != "health" || t.node.ForSeconds <= 0 || !h.matches(t.node) {
			continue
		}
		key := healthKey(t.idx, h)
		if ft := rt.healthFor[key]; ft != nil {
			ft.t.Stop()
			delete(rt.healthFor, key)
		}
	}
}

// fireIfPlatformOwner fires info in the background once the owner is
// confirmed an enabled administrator (filling the cache); a confirmed
// non-administrator or a failed lookup is refused (fail closed).
func (rt *ruleRT) fireIfPlatformOwner(info TriggerInfo, h healthInfo) {
	e := rt.e
	e.bg.Add(1)
	go func() {
		defer e.bg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), ownerTimeout)
		defer cancel()
		if o, err := e.ownerLookup(ctx, rt.a.OwnerUserID); err == nil && o.readsPlatform() {
			rt.fire(info)
			return
		}
		rt.refuseHealth(info.Index, h, info.At)
	}()
}

// fireIfVisible fires info in the background once the owner's view right
// on its capability is confirmed (and cached).
func (rt *ruleRT) fireIfVisible(info TriggerInfo) {
	e := rt.e
	e.bg.Add(1)
	go func() {
		defer e.bg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), ownerTimeout)
		defer cancel()
		if e.canView(ctx, rt.a.OwnerUserID, info.CapabilityID) {
			rt.fire(info)
		}
	}()
}

// refuseThrottle is how often a refused platform health occurrence is
// traced per rule and trigger.
const refuseThrottle = 10 * time.Minute

// refuseHealth records that a platform health occurrence was not handed to
// a rule whose owner is no administrator (any more): at most one trace per
// rule and trigger per refuseThrottle, written off the event loop.
func (rt *ruleRT) refuseHealth(idx int, h healthInfo, at time.Time) {
	e := rt.e
	key := rt.a.ID + "\x00" + strconv.Itoa(idx)
	now := e.deps.Clock.Now()
	e.refusedMu.Lock()
	if last, ok := e.refusedAt[key]; ok && now.Sub(last) < refuseThrottle {
		e.refusedMu.Unlock()
		return
	}
	if e.refusedAt == nil {
		e.refusedAt = map[string]time.Time{}
	}
	e.refusedAt[key] = now
	e.refusedMu.Unlock()
	fin := at
	tr := Trace{ID: ids.New(), AutomationID: rt.a.ID, StartedAt: at, FinishedAt: &fin,
		Trigger: mustJSON(TriggerInfo{Type: "health", Index: idx, ID: rt.triggerID(idx), Kind: h.kind, At: at}),
		Steps:   mustJSON([]Step{{Path: "trigger", Type: "health", Result: StepRefused, Reason: ReasonOwnerNotAdmin, At: at}}),
		Result:  ResultRefused, Error: ReasonOwnerNotAdmin}
	e.bg.Add(1)
	go func() {
		defer e.bg.Done()
		e.record(tr)
	}()
}

// checkFor cancels a pending for_seconds whose state no longer holds.
func (rt *ruleRT) checkFor(t compiledTrigger, cur devices.CapState) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	ft := rt.forTimers[t.idx]
	if ft == nil || forHolds(t.node, cur, ft.value) {
		return
	}
	ft.t.Stop()
	delete(rt.forTimers, t.idx)
}

// armFor starts the for_seconds timer of trigger t unless one is pending.
// When it expires, the current state is read again (an event lost on a
// full bus buffer must not let a stale edge fire).
func (rt *ruleRT) armFor(ctx context.Context, t compiledTrigger, info TriggerInfo, value any) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.closed || rt.forTimers[t.idx] != nil {
		return
	}
	ft := &forTimer{info: info, value: value}
	d := time.Duration(t.node.ForSeconds) * time.Second
	ft.t = rt.e.deps.Clock.AfterFunc(d, func() {
		rt.mu.Lock()
		if rt.closed || rt.forTimers[t.idx] != ft {
			rt.mu.Unlock()
			return
		}
		delete(rt.forTimers, t.idx)
		rt.mu.Unlock()
		st, err := rt.e.deps.Devices.State(ctx, t.capID)
		if err != nil || !forHolds(t.node, st, ft.value) {
			return
		}
		info := ft.info
		info.At = rt.e.deps.Clock.Now()
		rt.fire(info)
	})
	rt.forTimers[t.idx] = ft
}

// forHolds reports whether the state reached by a state trigger still
// holds: its to/op, or (without them) the value reached at the edge.
func forHolds(n Node, cur devices.CapState, edgeValue any) bool {
	if n.Type == "availability" {
		return string(cur.Availability) == n.To
	}
	cv, ok := capValue(cur, n.Key)
	if !ok {
		return false
	}
	if n.To == nil && n.Op == "" {
		return valuesEqual(cv, edgeValue)
	}
	return stateTargetHolds(n, cv)
}

// stateEdge reports whether prev → cur is a transition the state trigger n
// fires on, with the compared values. Both states must be available with a
// reported value, the value must change, from must match the old value,
// to/op the new one, and an op comparison must not already have held.
func stateEdge(n Node, prev, cur devices.CapState) (from, to any, ok bool) {
	pv, okp := capValue(prev, n.Key)
	cv, okc := capValue(cur, n.Key)
	if !okp || !okc || valuesEqual(pv, cv) {
		return nil, nil, false
	}
	if n.From != nil && !match(pv, n.From) {
		return nil, nil, false
	}
	if !stateTargetHolds(n, cv) {
		return nil, nil, false
	}
	if n.Op != "" && compare(pv, n.Op, n.Value) {
		return nil, nil, false
	}
	return pv, cv, true
}

func stateTargetHolds(n Node, v any) bool {
	return (n.To == nil || match(v, n.To)) && (n.Op == "" || compare(v, n.Op, n.Value))
}

// availabilityEdge: "unavailable" fires on available → unavailable,
// "available" on unavailable → available. unknown is neither (a core
// start must not fire).
func availabilityEdge(n Node, prev, cur devices.CapState) bool {
	switch n.To {
	case "unavailable":
		return prev.Availability == devices.AvailAvailable && cur.Availability == devices.AvailUnavailable
	case "available":
		return prev.Availability == devices.AvailUnavailable && cur.Availability == devices.AvailAvailable
	}
	return false
}

func eventMatches(n Node, ev devices.DeviceEvent) bool {
	return ev.CapabilityID == n.CapabilityID && slices.Contains(n.Events, ev.Event)
}

// healthInfo is a health occurrence a health trigger can match.
type healthInfo struct {
	kind, capID, devID, pluginID string
	detail                       map[string]any
}

func (h healthInfo) matches(n Node) bool {
	return n.Kind == h.kind && (n.CapabilityID == "" || n.CapabilityID == h.capID) &&
		(n.DeviceID == "" || n.DeviceID == h.devID) && (n.PluginID == "" || n.PluginID == h.pluginID)
}

// healthOf reads a KindHealth payload. Opened problems count (resolved ones
// do not); a mass outage is taken from its MassOutage payload (with the
// device counts), not from the ProblemEvent published along with it.
func healthOf(p any) (healthInfo, bool) {
	switch v := p.(type) {
	case health.ProblemEvent:
		if !v.Opened || v.Problem.Kind == health.KindMassOutage {
			return healthInfo{}, false
		}
		pr := v.Problem
		return healthInfo{kind: pr.Kind, capID: pr.CapabilityID, devID: pr.DeviceID, pluginID: pr.PluginID,
			detail: pr.Detail}, true
	case health.MassOutage:
		return healthInfo{kind: health.KindMassOutage, pluginID: v.PluginID,
			detail: map[string]any{"unavailable": v.Unavailable, "total": v.Total}}, true
	case devices.HealthEvent:
		var d map[string]any
		if v.Command != "" {
			d = map[string]any{"command": v.Command}
		}
		return healthInfo{kind: v.Problem, capID: v.CapabilityID, devID: v.DeviceID, detail: d}, true
	}
	return healthInfo{}, false
}

// healthResolvedOf reads a resolved problem (a ProblemEvent with Opened
// false), the end of what a health trigger with for_seconds waits for.
func healthResolvedOf(p any) (healthInfo, bool) {
	v, ok := p.(health.ProblemEvent)
	if !ok || v.Opened || v.Problem.Kind == health.KindMassOutage {
		return healthInfo{}, false
	}
	pr := v.Problem
	return healthInfo{kind: pr.Kind, capID: pr.CapabilityID, devID: pr.DeviceID, pluginID: pr.PluginID}, true
}

// Values of states.

func reportedMap(st devices.CapState) (map[string]any, bool) {
	if st.Availability != devices.AvailAvailable || len(st.Reported) == 0 {
		return nil, false
	}
	var m map[string]any
	if json.Unmarshal(st.Reported, &m) != nil || m == nil {
		return nil, false
	}
	return m, true
}

// primaryKeys are the keys that carry a capability's main value, in order
// of precedence.
var primaryKeys = []string{"on", "locked", "state", "mode", "option", "value", "position", "percentage"}

// capValue is the value a state trigger or condition compares: the
// reported key, or without a key the main value ("on"/"off" for on,
// "locked"/"unlocked" for locked, else the first primary key, else the whole
// report). ok is false unless the capability is available with a report.
func capValue(st devices.CapState, key string) (any, bool) {
	m, ok := reportedMap(st)
	if !ok {
		return nil, false
	}
	if key != "" {
		v, ok := m[key]
		return v, ok
	}
	for _, k := range primaryKeys {
		v, ok := m[k]
		if !ok {
			continue
		}
		if b, isBool := v.(bool); isBool {
			switch k {
			case "on":
				return onWord(b, "on", "off"), true
			case "locked":
				return onWord(b, "locked", "unlocked"), true
			}
		}
		return v, true
	}
	return m, true
}

func onWord(b bool, yes, no string) string {
	if b {
		return yes
	}
	return no
}

// modeValue is a mode's value: a bool (switch) or the option (select).
func modeValue(st devices.CapState) (any, bool) {
	m, ok := reportedMap(st)
	if !ok {
		return nil, false
	}
	if b, ok := m["on"].(bool); ok {
		return b, true
	}
	if s, ok := m["option"].(string); ok {
		return s, true
	}
	return nil, false
}

// presentValue reads a presence capability; an uncertain presence keeps its
// last value, an unavailable one is never absent (ok false).
func presentValue(st devices.CapState) (bool, bool) {
	m, ok := reportedMap(st)
	if !ok {
		return false, false
	}
	b, ok := m["on"].(bool)
	return b, ok
}

func presenceWord(present bool) string { return onWord(present, "present", "absent") }

func valuesEqual(a, b any) bool { return reflect.DeepEqual(a, b) }

// match compares a state value with an expected one: equal values, numbers
// by value, and bools against "on"/"off" (or "true"/"false").
func match(v, want any) bool {
	if want == nil {
		return v == nil
	}
	if wf, ok := number(want); ok {
		if vf, ok := number(v); ok {
			return vf == wf
		}
		return false
	}
	switch w := want.(type) {
	case bool:
		switch x := v.(type) {
		case bool:
			return x == w
		case string:
			return x == onWord(w, "on", "off") || x == strconv.FormatBool(w)
		}
		return false
	case string:
		switch x := v.(type) {
		case string:
			return x == w
		case bool:
			return w == onWord(x, "on", "off") || w == strconv.FormatBool(x)
		}
		if vf, ok := number(v); ok {
			wf, err := strconv.ParseFloat(w, 64)
			return err == nil && wf == vf
		}
		return false
	}
	return reflect.DeepEqual(v, want)
}

// compare applies op (eq, ne, gt, lt, ge, le) to v and want. Ordering
// needs numbers; eq/ne use match.
func compare(v any, op string, want any) bool {
	switch op {
	case "eq":
		return match(v, want)
	case "ne":
		return !match(v, want)
	}
	vf, ok1 := number(v)
	wf, ok2 := number(want)
	if !ok1 || !ok2 {
		return false
	}
	switch op {
	case "gt":
		return vf > wf
	case "lt":
		return vf < wf
	case "ge":
		return vf >= wf
	case "le":
		return vf <= wf
	}
	return false
}

func number(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	case string:
		if f, err := strconv.ParseFloat(n, 64); err == nil {
			return f, true
		}
	}
	return 0, false
}
