package automations

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"smarthome/internal/audit"
)

// Auditor records the administrative changes rules make (switching other
// rules on or off); *audit.Log is one.
type Auditor interface {
	Record(ctx context.Context, e audit.Entry) error
}

// Protection against loops: a rule that switches rules (A switches B, B
// switches A) must not flip them forever. A rule cannot switch itself
// (refused when saving, skipped at run time), and one rule is switched at
// most maxSwitches times per switchWindow by automations; further changes
// are refused (reason rate_limited) until the window has passed. Switching to
// the state a rule already has changes nothing and does not count.
const (
	maxSwitches  = 10
	switchWindow = 10 * time.Minute
)

// AutomationExists implements AutomationChecker.
func (s *Service) AutomationExists(ctx context.Context, id string) (bool, error) {
	_, err := s.Get(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// recentSwitches returns the switches of rule id within the window (and
// forgets older ones).
func (e *Engine) recentSwitches(id string, now time.Time) []time.Time {
	if e.switches == nil {
		e.switches = map[string][]time.Time{}
	}
	recent := e.switches[id][:0:0]
	for _, t := range e.switches[id] {
		if now.Sub(t) < switchWindow {
			recent = append(recent, t)
		}
	}
	e.switches[id] = recent
	return recent
}

// switchAllowed reports whether rule id may be switched once more within the
// limit; noteSwitch counts a switch that was made.
func (e *Engine) switchAllowed(id string, now time.Time) bool {
	e.switchMu.Lock()
	defer e.switchMu.Unlock()
	return len(e.recentSwitches(id, now)) < maxSwitches
}

func (e *Engine) noteSwitch(id string, now time.Time) {
	e.switchMu.Lock()
	defer e.switchMu.Unlock()
	e.switches[id] = append(e.recentSwitches(id, now), now)
}

// switchLock returns the lock that serializes the switching of rule id: read,
// change and reload happen as one, so two toggles cannot both read the old
// state.
func (e *Engine) switchLock(id string) *sync.Mutex {
	e.switchMu.Lock()
	defer e.switchMu.Unlock()
	if e.switchLocks == nil {
		e.switchLocks = map[string]*sync.Mutex{}
	}
	if e.switchLocks[id] == nil {
		e.switchLocks[id] = &sync.Mutex{}
	}
	return e.switchLocks[id]
}

// ownerAdmin reports whether the rule's owner is (still) an enabled
// administrator: only they may switch rules or read their state, as only
// they edit rules.
func (r *runner) ownerAdmin(ctx context.Context) (bool, error) {
	info, err := r.e.ownerLookup(ctx, r.a.OwnerUserID)
	if err != nil {
		return false, err
	}
	return info.readsPlatform(), nil
}

// automationAction switches the rules the action names; it returns false if
// one of them could not be switched (the steps say which).
func (r *runner) automationAction(ctx context.Context, n *Node, path string) bool {
	admin, err := r.ownerAdmin(ctx)
	switch {
	case err != nil:
		r.add(Step{Path: path, Type: n.Type, Result: StepError, Reason: ReasonError, Error: err.Error()})
		return false
	case !admin:
		r.add(Step{Path: path, Type: n.Type, Result: StepRefused, Reason: ReasonOwnerNotAdmin})
		return false
	}
	ok := true
	for i, id := range n.AutomationIDs {
		if !r.switchOne(ctx, n, id, fmt.Sprintf("%s.automation_ids[%d]", path, i)) {
			ok = false
		}
	}
	return ok
}

// switchOne sets or flips the enabled state of one rule.
func (r *runner) switchOne(ctx context.Context, n *Node, id, path string) bool {
	e := r.e
	s := Step{Path: path, Type: n.Type, Value: map[string]any{"automation_id": id}}
	finish := func(result, reason string, err error) bool {
		s.Result, s.Reason = result, reason
		if err != nil {
			s.Error = err.Error()
		}
		r.add(s)
		return result == StepOK || result == StepWouldRun
	}
	if id == r.a.ID {
		return finish(StepRefused, ReasonSelf, nil)
	}
	lock := e.switchLock(id)
	lock.Lock()
	defer lock.Unlock()
	target, err := e.deps.Store.Get(ctx, id)
	switch {
	case errors.Is(err, ErrNotFound):
		return finish(StepError, ReasonMissing, nil)
	case err != nil:
		return finish(StepError, ReasonError, err)
	}
	want := !target.Enabled
	if !n.Toggle && n.Enabled != nil {
		want = *n.Enabled
	}
	s.Value = map[string]any{"automation_id": id, "name": target.Name, "enabled": want, "changed": want != target.Enabled}
	switch {
	case want == target.Enabled:
		return finish(StepOK, "", nil) // already as wanted: nothing to do, nothing to count
	case r.dry:
		return finish(StepWouldRun, "", nil)
	case !e.switchAllowed(id, e.deps.Clock.Now()):
		slog.Warn("automations: rule switched too often by automations", "automation", id, "by", r.a.ID)
		return finish(StepRefused, ReasonRateLimited, nil)
	}
	// The change is made whole even if the run is cancelled meanwhile.
	wctx := context.WithoutCancel(ctx)
	if _, err := e.deps.Store.SetEnabled(wctx, id, want); err != nil {
		return finish(StepError, ReasonError, err)
	}
	if err := e.Reload(wctx, id); err != nil {
		// The engine could not take the change over: put the old state back
		// (and count nothing), so the stored and the running state agree.
		slog.Error("automations: reload after switching", "automation", id, "err", err)
		if _, rerr := e.deps.Store.SetEnabled(wctx, id, target.Enabled); rerr != nil {
			slog.Error("automations: roll back switching", "automation", id, "err", rerr)
		} else if rerr := e.Reload(wctx, id); rerr != nil {
			slog.Error("automations: reload after rolling back", "automation", id, "err", rerr)
		}
		return finish(StepError, ReasonError, err)
	}
	e.noteSwitch(id, e.deps.Clock.Now())
	e.auditSwitch(wctx, r.a, target, want)
	return finish(StepOK, "", nil)
}

// auditSwitch records that rule by switched rule target (administrative
// change: the same entries as switching it in the UI, with the rule as
// actor).
func (e *Engine) auditSwitch(ctx context.Context, by, target Automation, enabled bool) {
	if e.deps.Audit == nil {
		return
	}
	action := "automation.disable"
	if enabled {
		action = "automation.enable"
	}
	entry := audit.AdminEntry(audit.Actor{Kind: "user", ID: by.OwnerUserID, Name: "Automation " + by.Name},
		action, "automation", target.ID, target.Name, map[string]any{"by_automation": by.ID, "enabled": enabled})
	if err := e.deps.Audit.Record(ctx, entry); err != nil {
		slog.Error("automations: audit switching", "automation", target.ID, "err", err)
	}
}

// automationActive decides the automation_active condition: every named rule
// has the enabled state the node asks for (default: on). The rule's owner
// must be an administrator, like for the action. (A paused rule counts by its
// switch, not by the pause.)
func (r *runner) automationActive(ctx context.Context, n *Node) condResult {
	admin, err := r.ownerAdmin(ctx)
	switch {
	case err != nil:
		return condResult{t: triUndetermined, reason: ReasonError}
	case !admin:
		return condResult{t: triUndetermined, reason: ReasonOwnerNotAdmin}
	}
	want := n.Enabled == nil || *n.Enabled
	all := true
	for _, id := range n.AutomationIDs {
		a, err := r.e.deps.Store.Get(ctx, id)
		switch {
		case errors.Is(err, ErrNotFound):
			return condResult{t: triUndetermined, reason: ReasonMissing}
		case err != nil:
			return condResult{t: triUndetermined, reason: ReasonError}
		}
		if a.Enabled != want {
			all = false
		}
	}
	return condResult{t: triOf(all), value: want}
}
