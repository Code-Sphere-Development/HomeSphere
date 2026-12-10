package automations

import (
	"context"
	"errors"
	"log/slog"

	"smarthome/internal/audit"
	"smarthome/internal/helpers"
	"smarthome/internal/policy"
)

// timerAction starts, pauses, cancels or finishes a timer helper as the
// rule's owner, who needs control on the timer (its state capability) as for
// any device; a timer that is gone ends the run (step missing). Like a
// command, it is audited with the rule as actor. It returns false if the
// timer could not be controlled (the step says why).
func (r *runner) timerAction(ctx context.Context, n *Node, path string) bool {
	e := r.e
	s := Step{Path: path, Type: n.Type, Command: n.Action, Value: map[string]any{"timer_id": n.TimerID}}
	finish := func(result, reason string, err error) bool {
		s.Result, s.Reason = result, reason
		if err != nil {
			s.Error = err.Error()
		}
		r.add(s)
		return result == StepOK || result == StepWouldRun
	}
	capID, err := e.timerCapability(ctx, n.TimerID)
	if err != nil {
		return finish(StepError, ReasonMissing, nil)
	}
	s.CapabilityID = capID
	lv, err := e.deps.Devices.CapabilityLevel(ctx, r.actor, capID)
	switch {
	case err != nil:
		return finish(StepError, ReasonError, err)
	case lv < policy.LevelControl:
		return finish(StepRefused, ReasonNoRight, nil)
	case r.dry:
		return finish(StepWouldRun, "", nil)
	}
	// The change is made whole even if the run is cancelled meanwhile.
	wctx := context.WithoutCancel(ctx)
	var t helpers.Timer
	switch n.Action {
	case "start":
		t, err = e.deps.Helpers.StartTimer(wctx, n.TimerID, n.Seconds)
	case "pause":
		t, err = e.deps.Helpers.PauseTimer(wctx, n.TimerID)
	case "cancel":
		t, err = e.deps.Helpers.CancelTimer(wctx, n.TimerID)
	case "finish":
		t, err = e.deps.Helpers.FinishTimer(wctx, n.TimerID)
	default:
		return finish(StepError, ReasonInvalid, nil)
	}
	switch {
	case errors.Is(err, helpers.ErrNotFound):
		return finish(StepError, ReasonMissing, nil)
	case errors.Is(err, helpers.ErrInvalid):
		return finish(StepError, ReasonInvalid, err)
	case err != nil:
		return finish(StepError, ReasonError, err)
	}
	s.Value = map[string]any{"timer_id": n.TimerID, "name": t.Name, "state": t.State, "remaining_seconds": t.RemainingSeconds}
	e.auditTimer(wctx, r.a, n, t)
	return finish(StepOK, "", nil)
}

// auditTimer records that a rule controlled a timer: not security relevant
// (timers run often), kept like ordinary entries.
func (e *Engine) auditTimer(ctx context.Context, by Automation, n *Node, t helpers.Timer) {
	if e.deps.Audit == nil {
		return
	}
	entry := audit.AdminEntry(audit.Actor{Kind: "user", ID: by.OwnerUserID, Name: "Automation " + by.Name},
		"timer."+n.Action, "timer", t.ID, t.Name, map[string]any{"by_automation": by.ID, "state": t.State})
	entry.SecurityRelevant = false
	if err := e.deps.Audit.Record(ctx, entry); err != nil {
		slog.Error("automations: audit timer", "timer", t.ID, "err", err)
	}
}
