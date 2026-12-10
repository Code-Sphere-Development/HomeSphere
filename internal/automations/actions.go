package automations

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/events"
	"smarthome/internal/helpers"
	"smarthome/internal/policy"
)

// runner executes one run (or dry run) of a rule.
type runner struct {
	e     *Engine
	a     Automation
	actor policy.Actor
	trig  TriggerInfo
	run   *run // nil in a dry run
	dry   bool

	steps     []Step
	refused   bool
	failed    bool
	timedOut  bool // a wait timed out and ended the run
	cancelled bool // the run was cancelled before it finished
	firstErr  string

	lock     *overrideLock // the manual override (whole or of group members) of the last command
	pausedBy *Step         // this run's command paused the rule (flapping)
}

// runRule executes a run (r is nil in a dry run): owner check, conditions,
// actions. The trace is returned, not stored.
func (e *Engine) runRule(ctx context.Context, a Automation, def EventDefinition, trig TriggerInfo, r *run, dry bool) Trace {
	started := e.deps.Clock.Now()
	t := Trace{AutomationID: a.ID, StartedAt: started, Trigger: mustJSON(trig)}
	rn := &runner{e: e, a: a, trig: trig, run: r, dry: dry}
	t.Result, t.Error = rn.execute(ctx, def)
	if r != nil && r.dropped.Load() > 0 {
		rn.steps = append(rn.steps, Step{Path: "run", Type: "events", Result: StepError, Reason: ReasonEventsLost,
			Value: r.dropped.Load(), At: e.deps.Clock.Now()})
	}
	t.Steps = mustJSON(rn.steps)
	fin := e.deps.Clock.Now()
	t.FinishedAt = &fin
	return t
}

func (r *runner) execute(ctx context.Context, def EventDefinition) (result, errText string) {
	actor, reason, err := r.e.ownerActor(ctx, r.a)
	if err != nil {
		r.steps = append(r.steps, Step{Path: "owner", Type: "owner", Result: StepRefused, Reason: reason,
			Error: err.Error(), At: r.e.deps.Clock.Now()})
		return ResultRefused, reason
	}
	r.actor = actor
	// The owner must be able to see what triggered the rule.
	if capID := r.trig.CapabilityID; capID != "" {
		lv, err := r.e.deps.Devices.CapabilityLevel(ctx, actor, capID)
		if err != nil || lv < policy.LevelView {
			reason := ReasonNoRight
			if err == nil && r.e.deviceDisabled(ctx, capID) {
				reason = ReasonDeviceDisabled
			}
			r.steps = append(r.steps, Step{Path: "trigger", Type: r.trig.Type, Result: StepRefused, Reason: reason,
				CapabilityID: capID, At: r.e.deps.Clock.Now()})
			return ResultRefused, reason
		}
	}
	for i := range def.Conditions {
		path := fmt.Sprintf("conditions[%d]", i)
		switch r.evalCondition(ctx, &def.Conditions[i], path, &r.steps) {
		case triFalse:
			return ResultConditionFalse, ""
		case triUndetermined:
			return ResultUndetermined, path + ": " + r.undeterminedReason(path)
		}
	}
	r.actions(ctx, def.Actions, "actions")
	// Only a cancellation the actions saw counts: a run that finished all
	// its actions is not relabelled by a late cancel.
	switch {
	case r.pausedBy != nil:
		// The rule paused itself (which cancelled the rest of the run).
		s := *r.pausedBy
		s.At = r.e.deps.Clock.Now()
		r.steps = append(r.steps, s)
		return ResultPaused, ReasonFlapping
	case r.cancelled && r.run != nil && r.run.cancelled.Load():
		return ResultCancelled, ""
	case r.cancelled:
		return ResultCancelled, context.Canceled.Error()
	case r.refused:
		return ResultRefused, r.firstErr
	case r.failed:
		return ResultError, r.firstErr
	case r.timedOut:
		return ResultTimeout, r.firstErr
	}
	return ResultOK, ""
}

// undeterminedReason is the reason of the first undetermined leaf below path.
func (r *runner) undeterminedReason(path string) string {
	for _, s := range r.steps {
		if s.Result == CondUndetermined && len(s.Path) >= len(path) && s.Path[:len(path)] == path && s.Reason != "" {
			if s.CapabilityID != "" {
				return s.Reason + " (" + s.CapabilityID + ")"
			}
			return s.Reason
		}
	}
	return CondUndetermined
}

func (r *runner) add(s Step) {
	s.At = r.e.deps.Clock.Now()
	switch s.Result {
	case StepCancelled:
		r.cancelled = true
	case StepRefused:
		r.refused = true
	case StepError, StepUnavailable:
		r.failed = true
	}
	if (s.Result == StepRefused || s.Result == StepError || s.Result == StepUnavailable) && r.firstErr == "" {
		msg := s.Reason
		if s.Error != "" {
			msg = joinReason(msg, s.Error)
		}
		r.firstErr = s.Path + ": " + msg
	}
	r.steps = append(r.steps, s)
}

// actions runs list in order; it returns true when the run ends: stop,
// cancellation, a refused/failed/unavailable command or set_mode (unless
// the node has continue_on_error), or a wait timing out with
// continue_on_timeout false.
func (r *runner) actions(ctx context.Context, list []Node, path string) bool {
	for i := range list {
		p := fmt.Sprintf("%s[%d]", path, i)
		if !r.dry && ctx.Err() != nil {
			r.add(Step{Path: p, Type: list[i].Type, Result: StepCancelled})
			return true
		}
		if r.action(ctx, &list[i], p) {
			return true
		}
	}
	return false
}

func (r *runner) action(ctx context.Context, n *Node, path string) bool {
	switch n.Type {
	case "command":
		args, err := decodeArgs(n.Args)
		if err != nil {
			r.add(Step{Path: path, Type: n.Type, Result: StepError, Reason: ReasonInvalid, CapabilityID: n.CapabilityID, Error: err.Error()})
			return !n.ContinueOnError
		}
		ok := r.command(ctx, path, n.Type, n.CapabilityID, devices.Command{Name: n.Name, Args: args})
		return !ok && !n.ContinueOnError
	case "set_mode":
		return !r.setMode(ctx, n, path) && !n.ContinueOnError
	case "notify":
		r.notify(ctx, n, path)
	case "delay":
		if r.dry {
			r.add(Step{Path: path, Type: n.Type, Result: StepSkipped, Value: n.Seconds})
			return false
		}
		if !r.sleep(ctx, time.Duration(n.Seconds)*time.Second) {
			r.add(Step{Path: path, Type: n.Type, Result: StepCancelled})
			return true
		}
		r.add(Step{Path: path, Type: n.Type, Result: StepOK, Value: n.Seconds})
	case "wait":
		return r.wait(ctx, n, path)
	case "if":
		var t tri = triUndetermined
		if n.Condition != nil {
			t = r.evalCondition(ctx, n.Condition, path+".condition", &r.steps)
		}
		switch t {
		case triTrue:
			r.add(Step{Path: path, Type: n.Type, Result: StepThen})
			return r.actions(ctx, n.Then, path+".then")
		case triFalse:
			r.add(Step{Path: path, Type: n.Type, Result: StepElse})
			return r.actions(ctx, n.Else, path+".else")
		}
		// Undetermined: neither branch runs.
		r.add(Step{Path: path, Type: n.Type, Result: StepNone, Reason: CondUndetermined})
	case "choose":
		for i := range n.Options {
			o := &n.Options[i]
			op := fmt.Sprintf("%s.options[%d]", path, i)
			if o.Condition != nil && r.evalCondition(ctx, o.Condition, op+".condition", &r.steps) == triTrue {
				r.add(Step{Path: path, Type: n.Type, Result: StepOK, Value: i})
				return r.actions(ctx, o.Actions, op+".actions")
			}
		}
		if len(n.Default) > 0 {
			r.add(Step{Path: path, Type: n.Type, Result: StepOK, Value: "default"})
			return r.actions(ctx, n.Default, path+".default")
		}
		r.add(Step{Path: path, Type: n.Type, Result: StepNone})
	case "stop":
		r.add(Step{Path: path, Type: n.Type, Result: StepStopped})
		return true
	case "script":
		return !r.script(ctx, n, path) && !n.ContinueOnError
	case "task_create":
		return !r.taskCreate(ctx, n, path)
	case "automation":
		return !r.automationAction(ctx, n, path) && !n.ContinueOnError
	default:
		r.add(Step{Path: path, Type: n.Type, Result: StepError, Reason: ReasonUnsupported})
	}
	return false
}

func decodeArgs(raw json.RawMessage) (map[string]any, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil, nil
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, errors.New("args must be an object")
	}
	return m, nil
}

// command sends cmd to capID as the owner. The security rules are checked
// again on every command (the capability may have become security relevant
// or PIN protected after the rule was saved): PIN-protected capabilities are
// never commanded (no PIN is ever sent), security-relevant ones only by
// rules with allow_security, which is then the confirmation.
//
// A command on a capability locked by a manual override is skipped (step
// skipped, reason manual_override) and counts as done. Sent commands feed
// the flapping detector.
//
// It returns false if the command was refused, failed or the capability is
// unavailable (the step says which); the caller ends the run unless the
// node continues on errors.
func (r *runner) command(ctx context.Context, path, typ, capID string, cmd devices.Command) bool {
	_, ok := r.commandStep(ctx, path, typ, capID, cmd)
	return ok
}

// commandStep is command that also returns the recorded step. Every command
// of a rule, from a command action, set_mode, a state rule or a script,
// goes through here, so all of them are subject to the same security and
// PIN re-check, manual override, flapping detection and dry-run rule.
func (r *runner) commandStep(ctx context.Context, path, typ, capID string, cmd devices.Command) (out Step, ok bool) {
	s := Step{Path: path, Type: typ, CapabilityID: capID, Command: cmd.Name}
	defer func() { r.add(s); out = s }()
	c, err := r.e.deps.Devices.GetCapability(ctx, capID)
	switch {
	case errors.Is(err, devices.ErrNotFound):
		s.Result, s.Reason = StepError, ReasonMissing
		return out, false
	case err != nil:
		s.Result, s.Reason, s.Error = StepError, ReasonError, err.Error()
		return out, false
	case c.RequirePIN:
		s.Result, s.Reason = StepRefused, ReasonPIN
		return out, false
	case c.SecurityRelevant && !r.a.AllowSecurity:
		s.Result, s.Reason = StepRefused, ReasonSecurity
		return out, false
	}
	// A person commanded the capability (or the group, or all its
	// members): the rule keeps off it while its override setting says so.
	// Members of a group a person commanded are left out. Skipping is not
	// a failure; the run goes on.
	d := r.e.manualDecision(ctx, r.a, capID, r.e.deps.Clock.Now())
	r.lock = d.next()
	if d.all != nil {
		s.Result, s.Reason, s.Value = StepSkipped, ReasonManualOverride, d.all.describe()
		if d.unknown {
			s.Reason = ReasonOverrideUnknown
		}
		return out, true
	}
	if r.dry {
		var visible []string
		for _, id := range d.exclude {
			if lv, err := r.e.deps.Devices.CapabilityLevel(ctx, r.actor, id); err == nil && lv >= policy.LevelView {
				visible = append(visible, id)
			}
		}
		s.Value = excludedValue(visible, len(d.exclude))
		lv, err := r.e.deps.Devices.CapabilityLevel(ctx, r.actor, capID)
		if err != nil || lv < policy.LevelControl {
			s.Result, s.Reason = StepRefused, ReasonNoRight
			if err == nil && r.e.deviceDisabled(ctx, capID) {
				s.Reason = ReasonDeviceDisabled
			}
		} else {
			s.Result = StepWouldRun
		}
		return out, s.Result == StepWouldRun
	}
	mctx := devices.WithAutomation(ctx, devices.AutomationRef{ID: r.a.ID, Name: r.a.Name})
	res, err := r.e.deps.Devices.Execute(mctx, r.actor, capID, cmd,
		devices.ExecOptions{Confirm: r.a.AllowSecurity, ExcludeMembers: d.exclude})
	s.Pending, s.Skipped, s.SkippedHidden = res.Pending, res.Skipped, res.SkippedHidden
	s.Value = excludedValue(res.Excluded, len(d.exclude))
	switch {
	case err != nil && (ctx.Err() != nil || errors.Is(err, context.Canceled)):
		// Cancelled while the command was in flight (restart, reload,
		// shutdown): the run was cancelled, the command did not fail.
		s.Result = StepCancelled
	case err == nil:
		s.Result = StepOK
		if ids := r.e.observeFlap(r.a, capID, cmd); ids != nil {
			r.pausedBy = &Step{Path: "run", Type: "flapping", Result: ResultPaused, Reason: ReasonFlapping,
				CapabilityID: capID, Value: ids}
		}
	case errors.Is(err, devices.ErrForbidden), errors.Is(err, devices.ErrNotFound):
		s.Result, s.Reason = StepRefused, ReasonNoRight
	case errors.Is(err, devices.ErrConfirmationRequired):
		s.Result, s.Reason = StepRefused, ReasonSecurity
	case errors.Is(err, devices.ErrPINInvalid):
		s.Result, s.Reason = StepRefused, ReasonPIN
	case errors.Is(err, devices.ErrDeviceDisabled):
		s.Result, s.Reason = StepUnavailable, ReasonDeviceDisabled
	case errors.Is(err, devices.ErrUnavailable):
		s.Result, s.Reason = StepUnavailable, ReasonUnavailable
	case errors.Is(err, devices.ErrInvalidCommand):
		s.Result, s.Reason, s.Error = StepError, ReasonInvalid, err.Error()
	default:
		s.Result, s.Reason, s.Error = StepError, ReasonError, err.Error()
	}
	return out, s.Result == StepOK
}

// excludedValue is the step value naming the group members left out for a
// manual override: only those the owner may see (visible), the others
// counted as hidden. nil if none were left out.
func excludedValue(visible []string, total int) any {
	if total == 0 {
		return nil
	}
	if visible == nil {
		visible = []string{}
	}
	v := map[string]any{"excluded": visible, "reason": ReasonManualOverride}
	if total > len(visible) {
		v["excluded_hidden"] = total - len(visible)
	}
	return v
}

// setMode commands the mode's capability: turn_on/turn_off for a switch,
// select_option for a select. It returns false on failure (see command).
func (r *runner) setMode(ctx context.Context, n *Node, path string) bool {
	m, err := r.e.deps.Helpers.Mode(ctx, n.ModeID)
	if err != nil {
		reason := ReasonError
		if errors.Is(err, helpers.ErrNotFound) {
			reason = ReasonMissing
		}
		r.add(Step{Path: path, Type: n.Type, Result: StepError, Reason: reason, Value: n.ModeID})
		return false
	}
	capID, err := r.e.modeCapability(ctx, n.ModeID)
	if err != nil {
		r.add(Step{Path: path, Type: n.Type, Result: StepError, Reason: ReasonMissing, Value: n.ModeID})
		return false
	}
	var cmd devices.Command
	switch v := n.Value.(type) {
	case bool:
		if m.Kind == helpers.KindSwitch {
			cmd.Name = onWord(v, "turn_on", "turn_off")
		}
	case string:
		if m.Kind == helpers.KindSelect {
			cmd = devices.Command{Name: "select_option", Args: map[string]any{"option": v}}
		} else if v == "on" || v == "off" {
			cmd.Name = onWord(v == "on", "turn_on", "turn_off")
		}
	}
	if cmd.Name == "" {
		r.add(Step{Path: path, Type: n.Type, Result: StepError, Reason: ReasonInvalid, CapabilityID: capID, Value: n.Value})
		return false
	}
	return r.command(ctx, path, n.Type, capID, cmd)
}

// devicePlaceholder in a message's title or body stands for the name of the
// device that triggered the run.
const devicePlaceholder = "{device}"

// triggerDeviceName is the name of the device of the capability that
// triggered the run; "" without a triggering capability. Only a capability
// can restrict who gets the message (see expandPlaceholders), so a trigger
// naming just a device gives no name.
func (r *runner) triggerDeviceName(ctx context.Context) string {
	if r.trig.CapabilityID == "" {
		return ""
	}
	c, err := r.e.deps.Devices.GetCapability(ctx, r.trig.CapabilityID)
	if err != nil || c.DeviceID == "" {
		return ""
	}
	d, err := r.e.deps.Devices.GetDevice(ctx, c.DeviceID)
	if err != nil {
		return ""
	}
	return d.Name
}

// expandPlaceholders fills {device} in title and body; without a triggering
// device it becomes "?" (the message stays readable).
func (r *runner) expandPlaceholders(ctx context.Context, msg *Notification) {
	if !strings.Contains(msg.Title, devicePlaceholder) && !strings.Contains(msg.Body, devicePlaceholder) {
		return
	}
	name := r.triggerDeviceName(ctx)
	if name == "" {
		name = "?"
	} else if !slices.Contains(msg.CapabilityIDs, r.trig.CapabilityID) {
		// The name is only for recipients who may see the device: the
		// message refers to the triggering capability, so it reaches only
		// those (the notification service checks view on every referenced
		// capability).
		msg.CapabilityIDs = append(slices.Clone(msg.CapabilityIDs), r.trig.CapabilityID)
	}
	msg.Title = strings.ReplaceAll(msg.Title, devicePlaceholder, name)
	msg.Body = strings.ReplaceAll(msg.Body, devicePlaceholder, name)
}

func (r *runner) notify(ctx context.Context, n *Node, path string) Step {
	msg := Notification{Level: n.Level, Title: n.Title, Body: n.Body, Key: n.Key, CapabilityIDs: n.CapabilityIDs, Channels: n.Channels}
	r.expandPlaceholders(ctx, &msg)
	if n.TriggerCapability && r.trig.CapabilityID != "" && !slices.Contains(msg.CapabilityIDs, r.trig.CapabilityID) {
		msg.CapabilityIDs = append(slices.Clone(msg.CapabilityIDs), r.trig.CapabilityID)
	}
	if msg.Level == "" {
		msg.Level = LevelInfo
	}
	if n.Recipients != nil {
		msg.Recipients = Recipients{UserIDs: n.Recipients.UserIDs, RoleIDs: n.Recipients.RoleIDs, GroupIDs: n.Recipients.GroupIDs,
			AllUsers: n.Recipients.AllUsers, Admins: n.Recipients.Admins}
	}
	s := Step{Path: path, Type: n.Type, Value: msg.Level}
	if r.dry {
		s.Result = StepWouldRun
		r.add(s)
		return s
	}
	if err := r.e.deps.Notifier.Send(ctx, msg, "automation:"+r.a.ID); err != nil {
		s.Result, s.Reason, s.Error = StepError, ReasonError, err.Error()
	} else {
		s.Result = StepOK
	}
	r.add(s)
	return s
}

// taskCreate adds a task as the rule's owner; false (the run ends) if the
// list is gone, the owner lacks edit on it or the task cannot be created.
func (r *runner) taskCreate(ctx context.Context, n *Node, path string) bool {
	s := Step{Path: path, Type: n.Type, Value: n.ListID}
	tk := r.e.deps.Tasks
	if tk == nil {
		s.Result, s.Reason = StepError, ReasonUnsupported
		r.add(s)
		return false
	}
	_, err := tk.CreateTask(ctx, r.actor, NewTask{ListID: n.ListID, Title: strings.TrimSpace(n.Title), Notes: n.Notes,
		AssigneeID: n.PersonID, DueInDays: n.DueInDays}, r.dry)
	switch {
	case errors.Is(err, ErrTaskNoRight):
		s.Result, s.Reason, s.Error = StepRefused, ReasonNoRight, err.Error()
	case errors.Is(err, ErrTaskListMissing):
		s.Result, s.Reason, s.Error = StepError, ReasonMissing, err.Error()
	case err != nil:
		s.Result, s.Reason, s.Error = StepError, ReasonError, err.Error()
	case r.dry:
		s.Result = StepWouldRun
	default:
		s.Result = StepOK
	}
	r.add(s)
	return s.Result == StepOK || s.Result == StepWouldRun
}

// sleep waits d on the engine clock; false if ctx ended first.
func (r *runner) sleep(ctx context.Context, d time.Duration) bool {
	ch := make(chan struct{})
	t := r.e.deps.Clock.AfterFunc(d, func() { close(ch) })
	select {
	case <-ch:
		return true
	case <-ctx.Done():
		t.Stop()
		return false
	}
}

// wait waits until its condition holds or its event occurs, at most
// timeout_seconds (0: no limit). Events since the start of the run are
// buffered, so an event that arrived during an earlier action counts. A
// timeout continues the run unless continue_on_timeout is false, which ends
// it (result timeout). A condition with "for at least" is also re-checked
// when its duration would be reached, without waiting for a new event.
func (r *runner) wait(ctx context.Context, n *Node, path string) bool {
	until := n.Until
	if until == nil {
		r.add(Step{Path: path, Type: n.Type, Result: StepError, Reason: ReasonInvalid})
		return false
	}
	isCond := conditionTypes[until.Type]
	if isCond && r.evalCondition(ctx, until, path+".until", nil) == triTrue {
		r.add(Step{Path: path, Type: n.Type, Result: StepSatisfied})
		return false
	}
	if r.dry || r.run == nil || r.run.inbox == nil {
		r.add(Step{Path: path, Type: n.Type, Result: StepWouldWait, Value: n.TimeoutSeconds})
		return false
	}
	caps := map[string]bool{}
	if isCond {
		r.e.conditionCaps(ctx, until, caps)
	}
	// recheck fires when a "for at least" in the condition may be reached.
	var (
		recheck      chan struct{}
		recheckTimer Timer
	)
	armRecheck := func() {
		if recheckTimer != nil {
			recheckTimer.Stop()
			recheckTimer, recheck = nil, nil
		}
		if d, ok := r.e.nextForCheck(until, r.e.deps.Clock.Now()); ok {
			ch := make(chan struct{})
			recheck, recheckTimer = ch, r.e.deps.Clock.AfterFunc(d, func() { close(ch) })
		}
	}
	defer func() {
		if recheckTimer != nil {
			recheckTimer.Stop()
		}
	}()
	if isCond {
		armRecheck()
	}
	var timeout <-chan struct{}
	if n.TimeoutSeconds > 0 {
		ch := make(chan struct{})
		t := r.e.deps.Clock.AfterFunc(time.Duration(n.TimeoutSeconds)*time.Second, func() { close(ch) })
		defer t.Stop()
		timeout = ch
	}
	for {
		select {
		case <-ctx.Done():
			r.add(Step{Path: path, Type: n.Type, Result: StepCancelled})
			return true
		case <-timeout:
			s := Step{Path: path, Type: n.Type, Result: StepTimeout, Value: n.TimeoutSeconds}
			if n.ContinueOnTimeout != nil && !*n.ContinueOnTimeout {
				s.Reason = ReasonTimeout
				r.add(s)
				r.timedOut = true
				if r.firstErr == "" {
					r.firstErr = path + ": " + ReasonTimeout
				}
				return true
			}
			r.add(s)
			return false
		case <-recheck:
			if r.evalCondition(ctx, until, path+".until", nil) == triTrue {
				r.add(Step{Path: path, Type: n.Type, Result: StepSatisfied})
				return false
			}
			armRecheck()
		case ev := <-r.run.inbox:
			if isCond {
				se, ok := ev.Payload.(devices.StateEvent)
				if ok && caps[se.CapabilityID] {
					if r.evalCondition(ctx, until, path+".until", nil) == triTrue {
						r.add(Step{Path: path, Type: n.Type, Result: StepSatisfied})
						return false
					}
					armRecheck()
				}
				continue
			}
			if waitMatches(until, ev) {
				if until.Type == "health" && platformHealth(*until) {
					// The owner may have been demoted since the rule was
					// saved: the run ends refused (once, not per event).
					if info, err := r.e.ownerLookup(ctx, r.a.OwnerUserID); err != nil || !info.readsPlatform() {
						r.add(Step{Path: path, Type: n.Type, Result: StepRefused, Reason: ReasonOwnerNotAdmin})
						return true
					}
				} else if capID := eventCapability(ev); capID != "" && !r.e.canView(ctx, r.a.OwnerUserID, capID) {
					// An occurrence on a capability the owner cannot see
					// does not count.
					continue
				}
				r.add(Step{Path: path, Type: n.Type, Result: StepSatisfied})
				return false
			}
		}
	}
}

// eventCapability is the capability a device, state or health event is
// about ("" if none).
func eventCapability(ev events.Event) string {
	switch p := ev.Payload.(type) {
	case devices.DeviceEvent:
		return p.CapabilityID
	case devices.StateEvent:
		return p.CapabilityID
	default:
		if h, ok := healthOf(p); ok {
			return h.capID
		}
	}
	return ""
}

// waitMatches reports whether ev is the occurrence a wait for a trigger
// (event, availability, health) waits for.
func waitMatches(n *Node, ev events.Event) bool {
	switch p := ev.Payload.(type) {
	case devices.DeviceEvent:
		return n.Type == "event" && eventMatches(*n, p)
	case devices.StateEvent:
		return n.Type == "availability" && p.CapabilityID == n.CapabilityID && n.To == string(p.State.Availability)
	default:
		if h, ok := healthOf(p); ok {
			return n.Type == "health" && h.matches(*n)
		}
	}
	return false
}
