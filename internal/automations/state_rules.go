package automations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"smarthome/internal/devices"
)

// ReadyWait bounds how long a loaded state rule waits for the capabilities
// it reads and commands to be reported (availability no longer unknown)
// before it is evaluated anyway; capabilities still not reported then make
// it undetermined (skipped, traced).
const ReadyWait = 2 * time.Minute

// Trigger types of state rule traces.
const (
	TriggerReconcile = "reconcile" // first evaluation after loading (core start, enable, change)
	TriggerEvaluate  = "evaluate"  // a relevant change, a delay or override that ended, time passing
)

// Reasons of state rule steps.
const (
	ReasonAlreadyRight   = "already_right"   // the target already has the commanded state
	ReasonNotPredictable = "not_predictable" // the command's result cannot be compared; sent only when the outcome changes
	ReasonNotReported    = "not_reported"    // still not reported after ReadyWait
)

// stateBranch is the outcome of a state rule's condition.
type stateBranch int8

const (
	branchNone stateBranch = iota // undetermined, or nothing pending
	branchTarget
	branchElse
)

// stateRT is a loaded state rule. A worker goroutine evaluates it whenever
// it is poked (coalesced): when a capability its condition reads changes,
// when its delay elapsed, when a manual override on its target ended, when
// time passes for time-dependent conditions, and while it waits for its
// capabilities to be reported after loading.
//
// Evaluation: the condition (as the owner) selects the target (true) or the
// else target (false); undetermined selects nothing. A target that already
// has the commanded state is not commanded again. Changes of the target
// itself do not cause an evaluation (a device switched by hand is not
// switched back at once), and a command whose result cannot be predicted is
// only sent when the outcome changes - never in the first evaluation after
// loading, which must not toggle anything after a restart.
type stateRT struct {
	e         *Engine
	a         Automation
	def       StateDefinition
	condCaps  map[string]bool // capabilities the condition reads
	targets   []string        // capabilities of target and else target
	sinceKeys map[string]map[string]bool
	timeDep   bool // the condition depends on the time of day

	ctx    context.Context
	cancel context.CancelFunc
	kick   chan struct{}
	// pending counts pokes not yet evaluated (0: idle; tests wait for it).
	pending atomic.Int32

	mu         sync.Mutex
	reconciled bool  // evaluated once after loading
	waitOver   bool  // ReadyWait passed
	waitTimer  Timer // ReadyWait
	tickTimer  Timer // next time-based re-check
	delayFor   stateBranch
	delayDue   bool
	delayTimer Timer
	applied    stateBranch // last outcome brought about or found in place
	lastKey    string      // outcome of the last trace (dedupes traces)
	targetWait bool        // the last evaluation could not use the target (unavailable, unreported)
	lockCap    string      // a manual override holds until this mode capability changes
	lockTimer  Timer       // a manual override ends: evaluate again
	closed     bool
}

// compileState parses a state rule and resolves what it reads.
func (e *Engine) compileState(ctx context.Context, a Automation) (*stateRT, error) {
	var def StateDefinition
	if err := json.Unmarshal(a.Definition, &def); err != nil {
		return nil, fmt.Errorf("automations: rule %s: definition unreadable: %w", a.ID, err)
	}
	if def.Condition == nil || def.Target == nil {
		return nil, fmt.Errorf("automations: rule %s: condition and target are required", a.ID)
	}
	s := &stateRT{e: e, a: a, def: def, condCaps: map[string]bool{}, sinceKeys: map[string]map[string]bool{},
		kick: make(chan struct{}, 1)}
	e.conditionCaps(ctx, def.Condition, s.condCaps)
	addSinceKeys(s.sinceKeys, def.Condition)
	s.timeDep = timeDependent(def.Condition)
	for _, t := range []*Node{def.Target, def.ElseTarget} {
		if t != nil && t.CapabilityID != "" {
			s.targets = append(s.targets, t.CapabilityID)
		}
	}
	return s, nil
}

// timeDependent reports whether a condition changes with the time of day
// (calendar_active: with the occurrences starting and ending).
func timeDependent(n *Node) bool {
	switch n.Type {
	case "time_window", "weekday", "sun", "calendar_active":
		return true
	}
	for i := range n.Items {
		if timeDependent(&n.Items[i]) {
			return true
		}
	}
	return false
}

// start runs the worker and arms the readiness deadline; the caller added
// the worker to e.runs (under e.mu, so Close cannot be waiting already).
func (s *stateRT) start() {
	go s.loop()
	s.mu.Lock()
	if !s.closed {
		s.waitTimer = s.e.deps.Clock.AfterFunc(ReadyWait, func() {
			s.mu.Lock()
			s.waitOver = true
			s.mu.Unlock()
			s.poke()
		})
	}
	s.mu.Unlock()
	s.poke()
}

func (s *stateRT) loop() {
	defer s.e.runs.Done()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.kick:
			if s.ctx.Err() != nil {
				return
			}
			s.evaluate()
			s.pending.Add(-1)
		}
	}
}

// poke asks for an evaluation (coalesced).
func (s *stateRT) poke() {
	s.pending.Add(1)
	select {
	case s.kick <- struct{}{}:
	default:
		s.pending.Add(-1) // an evaluation is queued already
	}
}

// pokeIfWaitingOn pokes the rule after a state change of capID if it
// waits for it: a target not reported yet after loading, a target that was
// unavailable or unreported at the last evaluation (retried until it
// reconciles), or the mode whose change ends a manual override.
func (s *stateRT) pokeIfWaitingOn(capID string) {
	s.mu.Lock()
	waiting := s.lockCap != "" && s.lockCap == capID
	if !s.reconciled || s.targetWait {
		waiting = waiting || slices.Contains(s.targets, capID)
	}
	s.mu.Unlock()
	if waiting {
		s.poke()
	}
}

// close stops the rule: timers end, the worker exits (not waited for: a
// rule may be closed from its own evaluation).
func (s *stateRT) close() {
	s.mu.Lock()
	s.closed = true
	for _, t := range []Timer{s.waitTimer, s.tickTimer, s.delayTimer, s.lockTimer} {
		if t != nil {
			t.Stop()
		}
	}
	s.mu.Unlock()
	s.cancel()
}

// evaluate is one evaluation (worker goroutine only).
func (s *stateRT) evaluate() {
	e, ctx := s.e, s.ctx
	now := e.deps.Clock.Now()
	s.mu.Lock()
	first, waitOver := !s.reconciled, s.waitOver
	s.mu.Unlock()
	info := TriggerInfo{Type: TriggerEvaluate, At: now}
	if first {
		info.Type = TriggerReconcile
	}
	rn := &runner{e: e, a: s.a, trig: info}
	actor, reason, err := e.ownerActor(ctx, s.a)
	if err != nil {
		s.setReconciled()
		rn.steps = append(rn.steps, Step{Path: "owner", Type: "owner", Result: StepRefused, Reason: reason,
			Error: err.Error(), At: now})
		s.finish(rn, now, "refused:"+reason, ResultRefused, reason, first)
		return
	}
	rn.actor = actor
	if first {
		if !waitOver && !s.ready(ctx) {
			return
		}
		s.setReconciled()
	}
	s.clearWaits()
	t := rn.evalCondition(ctx, s.def.Condition, "condition", &rn.steps)
	s.armTick(now)
	var (
		b    stateBranch
		node *Node
		path string
	)
	switch t {
	case triTrue:
		b, node, path = branchTarget, s.def.Target, "target"
	case triFalse:
		b, node, path = branchElse, s.def.ElseTarget, "else_target"
	default:
		s.cancelDelay()
		s.finish(rn, now, "undetermined", ResultUndetermined, "condition: "+rn.undeterminedReason("condition"), first)
		return
	}
	key := path
	if node == nil {
		s.cancelDelay()
		s.setApplied(b)
		s.finish(rn, now, key, ResultConditionFalse, "", first)
		return
	}
	args, err := decodeArgs(node.Args)
	if err != nil {
		rn.add(Step{Path: path, Type: "command", Result: StepError, Reason: ReasonInvalid, CapabilityID: node.CapabilityID,
			Error: err.Error()})
		s.finish(rn, now, key+":invalid", ResultError, rn.firstErr, first)
		return
	}
	cmd := devices.Command{Name: node.Name, Args: args}
	right, predictable, why := s.alreadyRight(ctx, node.CapabilityID, cmd)
	switch {
	case why != "":
		// The target is not reported (yet) or unavailable: nothing can be
		// compared or sent.
		s.cancelDelay()
		s.mu.Lock()
		s.targetWait = true
		s.mu.Unlock()
		rn.steps = append(rn.steps, Step{Path: path, Type: "command", Result: CondUndetermined, Reason: why,
			CapabilityID: node.CapabilityID, Command: cmd.Name, At: now})
		s.finish(rn, now, key+":"+why, ResultUndetermined, path+": "+why+" ("+node.CapabilityID+")", first)
		return
	case predictable && right:
		s.cancelDelay()
		s.setApplied(b)
		rn.steps = append(rn.steps, Step{Path: path, Type: "command", Result: StepSatisfied, Reason: ReasonAlreadyRight,
			CapabilityID: node.CapabilityID, Command: cmd.Name, At: now})
		s.finish(rn, now, key+":right", ResultOK, "", first)
		return
	case !predictable:
		s.mu.Lock()
		same := s.applied == b
		s.mu.Unlock()
		if same || first {
			s.cancelDelay()
			s.setApplied(b)
			rn.steps = append(rn.steps, Step{Path: path, Type: "command", Result: StepSatisfied, Reason: ReasonNotPredictable,
				CapabilityID: node.CapabilityID, Command: cmd.Name, At: now})
			s.finish(rn, now, key+":unchanged", ResultOK, "", first)
			return
		}
	}
	if s.def.DelaySeconds > 0 && !s.delayElapsed(b) {
		return
	}
	ok := rn.command(ctx, path, "command", node.CapabilityID, cmd)
	last := rn.steps[len(rn.steps)-1]
	switch {
	case rn.pausedBy != nil:
		// This command paused the rule for flapping.
		p := *rn.pausedBy
		p.At = e.deps.Clock.Now()
		rn.steps = append(rn.steps, p)
		s.finish(rn, now, "", ResultPaused, ReasonFlapping, true)
	case last.Result == StepSkipped:
		s.waitForLock(rn.lock, now)
		s.finish(rn, now, key+":locked:"+last.Reason, ResultSkipped, last.Reason, first)
	case ok:
		// Group members left out for a manual override are commanded
		// once their lock ends.
		s.waitForLock(rn.lock, now)
		s.setApplied(b)
		s.finish(rn, now, "", ResultOK, "", true)
	case last.Result == StepCancelled:
		s.finish(rn, now, key+":cancelled", ResultCancelled, "", true)
	default:
		if last.Result == StepUnavailable {
			// Retry when the target reports again.
			s.mu.Lock()
			s.targetWait = true
			s.mu.Unlock()
		}
		res := ResultError
		if rn.refused {
			res = ResultRefused
		}
		s.finish(rn, now, key+":failed:"+last.Reason, res, rn.firstErr, first)
	}
}

// finish records the trace of an evaluation unless its outcome (key) is
// the same as that of the last recorded one; force records it anyway.
func (s *stateRT) finish(rn *runner, started time.Time, key, result, errText string, force bool) {
	s.mu.Lock()
	if !force && key == s.lastKey {
		s.mu.Unlock()
		return
	}
	s.lastKey = key
	s.mu.Unlock()
	fin := s.e.deps.Clock.Now()
	s.e.record(Trace{AutomationID: s.a.ID, StartedAt: started, FinishedAt: &fin, Trigger: mustJSON(rn.trig),
		Steps: mustJSON(rn.steps), Result: result, Error: errText})
}

// clearWaits forgets what the last evaluation waited for.
func (s *stateRT) clearWaits() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.targetWait, s.lockCap = false, ""
	if s.lockTimer != nil {
		s.lockTimer.Stop()
		s.lockTimer = nil
	}
}

// waitForLock arranges an evaluation when the manual override l ends: at
// its time, or when its mode changes.
func (s *stateRT) waitForLock(l *overrideLock, now time.Time) {
	if l == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	end := l.Until
	if l.UntilCap != "" {
		// Until the mode changes, but at the latest at the 24 h cap.
		s.lockCap, end = l.UntilCap, l.CapEnd
		if end.IsZero() {
			return
		}
	}
	d := end.Sub(now)
	if d < 0 {
		d = 0
	}
	s.lockTimer = s.e.deps.Clock.AfterFunc(d, s.poke)
}

func (s *stateRT) setReconciled() {
	s.mu.Lock()
	s.reconciled = true
	if s.waitTimer != nil {
		s.waitTimer.Stop()
		s.waitTimer = nil
	}
	s.mu.Unlock()
}

func (s *stateRT) setApplied(b stateBranch) {
	s.mu.Lock()
	s.applied = b
	s.mu.Unlock()
}

// ready reports whether every capability the rule reads or commands is
// reported (availability not unknown). The plugin host resets the
// availability of all plugin capabilities to unknown when the core starts
// and a plugin reports it once it is connected, so this also means the
// providing plugins are ready; helper capabilities are always reported.
// Missing capabilities count as ready (the evaluation reports them).
func (s *stateRT) ready(ctx context.Context) bool {
	for id := range s.condCaps {
		if !s.reported(ctx, id) {
			return false
		}
	}
	for _, id := range s.targets {
		if !s.reported(ctx, id) {
			return false
		}
	}
	return true
}

func (s *stateRT) reported(ctx context.Context, capID string) bool {
	st, err := s.e.deps.Devices.State(ctx, capID)
	return err != nil || st.Availability != devices.AvailUnknown
}

// alreadyRight compares the state cmd leads to with the target's current
// state (a pending desired state counts as reached; a group's stored state
// is derived from its members). predictable is false for commands whose
// result is not known in advance. why is a reason code if the target
// cannot be compared (unavailable, not reported, missing).
func (s *stateRT) alreadyRight(ctx context.Context, capID string, cmd devices.Command) (right, predictable bool, why string) {
	st, err := s.e.deps.Devices.State(ctx, capID)
	switch {
	case errors.Is(err, devices.ErrNotFound):
		return false, false, ReasonMissing
	case err != nil:
		return false, false, ReasonError
	case st.Availability == devices.AvailUnavailable:
		return false, false, ReasonUnavailable
	case st.Availability != devices.AvailAvailable:
		return false, false, ReasonNotReported
	}
	if cmd.Name == "toggle" {
		return false, false, ""
	}
	exp := devices.ExpectedReported(cmd, st.Reported)
	if exp == nil {
		return false, false, ""
	}
	cur := map[string]any{}
	_ = json.Unmarshal(st.Reported, &cur)
	if st.Pending && len(st.Desired) > 0 {
		var d map[string]any
		if json.Unmarshal(st.Desired, &d) == nil {
			for k, v := range d {
				cur[k] = v
			}
		}
	}
	for k, want := range exp {
		got, ok := cur[k]
		if !ok || !match(got, want) {
			return false, true, ""
		}
	}
	// A group is on as soon as one member is: "turn on" is only right
	// when all its members are on.
	if on, _ := exp["on"].(bool); on {
		if total, ok := number(cur["member_count"]); ok {
			if n, _ := number(cur["on_count"]); n < total {
				return false, true, ""
			}
		}
	}
	return true, true, ""
}

// delayElapsed implements delay_seconds: the outcome b must hold for the
// delay before it is brought about. It arms the delay for a new outcome
// and reports true once the delay of b elapsed (consuming it).
func (s *stateRT) delayElapsed(b stateBranch) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.delayFor == b {
		if s.delayDue {
			s.delayFor, s.delayDue = branchNone, false
			return true
		}
		return false
	}
	if s.delayTimer != nil {
		s.delayTimer.Stop()
	}
	s.delayFor, s.delayDue = b, false
	if s.closed {
		return false
	}
	var t Timer
	fire := func() {
		s.mu.Lock()
		if s.delayFor != b || s.delayTimer != t {
			s.mu.Unlock()
			return
		}
		s.delayDue = true
		s.mu.Unlock()
		s.poke()
	}
	t = s.e.deps.Clock.AfterFunc(time.Duration(s.def.DelaySeconds)*time.Second, fire)
	s.delayTimer = t
	return false
}

// cancelDelay drops a pending delay (the outcome changed or holds already).
func (s *stateRT) cancelDelay() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.delayTimer != nil {
		s.delayTimer.Stop()
		s.delayTimer = nil
	}
	s.delayFor, s.delayDue = branchNone, false
}

// armTick schedules the next evaluation for conditions that change with
// time: the next minute for time windows, weekdays and sun conditions, and
// the moment a "for at least" duration may be reached.
func (s *stateRT) armTick(now time.Time) {
	var d time.Duration
	found := false
	if s.timeDep {
		d, found = now.Truncate(time.Minute).Add(time.Minute).Sub(now), true
	}
	if fd, ok := s.e.nextForCheck(s.def.Condition, now); ok && (!found || fd < d) {
		d, found = fd, true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tickTimer != nil {
		s.tickTimer.Stop()
		s.tickTimer = nil
	}
	if !found || s.closed {
		return
	}
	s.tickTimer = s.e.deps.Clock.AfterFunc(d, s.poke)
}

// installState compiles a state rule and replaces the running copy.
func (e *Engine) installState(ctx context.Context, a Automation) error {
	s, err := e.compileState(ctx, a)
	if err != nil {
		e.remove(a.ID)
		return err
	}
	e.mu.Lock()
	if !e.started || e.closed {
		e.mu.Unlock()
		return nil
	}
	s.ctx, s.cancel = context.WithCancel(e.baseCtx)
	oldEvent, oldState := e.rules[a.ID], e.states[a.ID]
	delete(e.rules, a.ID)
	e.states[a.ID] = s
	e.reindexLocked()
	e.runs.Add(1) // the worker, started below
	e.mu.Unlock()
	if oldEvent != nil {
		oldEvent.close()
	}
	if oldState != nil {
		oldState.close()
	}
	for id := range s.sinceKeys {
		st, err := e.deps.Devices.State(ctx, id)
		if err != nil {
			continue
		}
		e.mu.Lock()
		e.snapshotSinceLocked(id, st, e.deps.Clock.Now())
		e.mu.Unlock()
	}
	s.start()
	return nil
}
