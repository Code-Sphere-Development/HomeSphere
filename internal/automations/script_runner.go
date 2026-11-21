package automations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"smarthome/internal/devices"
)

// scriptHost is the ScriptAPI of a run: everything a script does goes
// through the runner's own paths with the owner as actor (reads check the
// view right; commands, set_mode and notifications are the engine's, with
// the security/PIN re-check, manual override, flapping detection and dry-run
// rule of the actions of the same name). Calls come from the VM goroutine,
// one at a time.
type scriptHost struct {
	r        *runner
	ctx      context.Context
	path     string
	readOnly bool // a condition: no commands, mode changes or notifications
	logs     []string
	n        int // counter of the steps the script caused
}

var errReadOnly = errors.New("not allowed in a condition")

func (h *scriptHost) next(kind string) string {
	p := fmt.Sprintf("%s.%s[%d]", h.path, kind, h.n)
	h.n++
	return p
}

func unavailableState(reason string) map[string]any {
	return map[string]any{"available": false, "availability": reason, "value": nil, "reported": nil}
}

func (h *scriptHost) State(capID string) (map[string]any, error) {
	st, res, ok := h.r.readState(h.ctx, capID)
	if !ok {
		if res.reason == ReasonUnavailable || res.reason == ReasonUnknown {
			return unavailableState(res.reason), nil
		}
		return nil, fmt.Errorf("%s: %s", res.reason, capID)
	}
	m, _ := reportedMap(st)
	v, _ := capValue(st, "")
	return map[string]any{"available": true, "availability": "available", "value": v, "reported": m}, nil
}

func (h *scriptHost) Mode(modeID string) (any, error) {
	capID, err := h.r.e.modeCapability(h.ctx, modeID)
	if err != nil {
		return nil, fmt.Errorf("%s: mode %s", ReasonMissing, modeID)
	}
	st, res, ok := h.r.readState(h.ctx, capID)
	if !ok {
		if res.reason == ReasonUnavailable || res.reason == ReasonUnknown {
			return nil, nil
		}
		return nil, fmt.Errorf("%s: mode %s", res.reason, modeID)
	}
	v, _ := modeValue(st)
	return v, nil
}

func (h *scriptHost) Present(person string) (any, error) {
	if person == "" {
		person = "anyone"
	}
	capID, err := h.r.e.presenceCapability(h.ctx, person)
	if err != nil {
		return nil, fmt.Errorf("%s: person %s", ReasonMissing, person)
	}
	st, res, ok := h.r.readState(h.ctx, capID)
	if !ok {
		if res.reason == ReasonUnavailable || res.reason == ReasonUnknown {
			return nil, nil
		}
		return nil, fmt.Errorf("%s: person %s", res.reason, person)
	}
	if p, ok := presentValue(st); ok {
		return p, nil
	}
	return nil, nil
}

func (h *scriptHost) Command(capID, name string, args map[string]any) (map[string]any, error) {
	if h.readOnly {
		return nil, errReadOnly
	}
	s, ok := h.r.commandStep(h.ctx, h.next("commands"), "script", capID, devices.Command{Name: name, Args: args})
	out := map[string]any{"ok": ok, "result": s.Result}
	if s.Reason != "" {
		out["reason"] = s.Reason
	}
	if s.Error != "" {
		out["error"] = s.Error
	}
	return out, nil
}

func (h *scriptHost) SetMode(modeID string, value any) (bool, error) {
	if h.readOnly {
		return false, errReadOnly
	}
	n := Node{Type: "set_mode", ModeID: modeID, Value: value}
	return h.r.setMode(h.ctx, &n, h.next("set_mode")), nil
}

func (h *scriptHost) Notify(m map[string]any) (bool, error) {
	if h.readOnly {
		return false, errReadOnly
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return false, err
	}
	var n Node
	if err := json.Unmarshal(raw, &n); err != nil {
		return false, fmt.Errorf("%s: %w", ReasonInvalid, err)
	}
	n.Type = "notify"
	h.r.notify(h.ctx, &n, h.next("notify"))
	last := h.r.steps[len(h.r.steps)-1]
	return last.Result == StepOK || last.Result == StepWouldRun, nil
}

func (h *scriptHost) Log(msg string) { h.logs = append(h.logs, msg) }
func (h *scriptHost) Now() time.Time { return h.r.e.deps.Clock.Now() }
func (h *scriptHost) Trigger() map[string]any {
	raw, _ := json.Marshal(h.r.trig)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	return m
}

// script runs a script action; it returns false if the script failed (the
// step says why). Commands the script sent are steps of their own; one that
// failed does not end the script (it sees ok: false) but still marks the run.
func (r *runner) script(ctx context.Context, n *Node, path string) bool {
	h := &scriptHost{r: r, ctx: ctx, path: path}
	v, err := RunScript(ctx, n.Source, h, ScriptTimeLimit)
	s := Step{Path: path, Type: n.Type}
	out := map[string]any{}
	if len(h.logs) > 0 {
		out["log"] = h.logs
	}
	switch {
	case err == nil:
		s.Result = StepOK
		if v != nil && v.Export() != nil {
			if raw, e := json.Marshal(v.Export()); e == nil {
				out["return"] = json.RawMessage(raw)
			}
		}
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		s.Result = StepCancelled
	case errors.Is(err, ErrScriptTimeout):
		s.Result, s.Reason, s.Error = StepError, ReasonTimeout, err.Error()
	default:
		s.Result, s.Reason, s.Error = StepError, ReasonError, err.Error()
	}
	if len(out) > 0 {
		s.Value = out
	}
	r.add(s)
	return s.Result == StepOK
}

// scriptCondition evaluates a script condition. It must return a boolean;
// an error, a timeout or any other value leaves the condition undetermined.
func (r *runner) scriptCondition(ctx context.Context, n *Node) condResult {
	h := &scriptHost{r: r, ctx: ctx, path: "condition", readOnly: true}
	v, err := RunScript(ctx, n.Source, h, ScriptTimeLimit)
	if err != nil {
		reason := ReasonError
		if errors.Is(err, ErrScriptTimeout) {
			reason = ReasonTimeout
		}
		return condResult{t: triUndetermined, reason: reason, value: err.Error()}
	}
	b, ok := v.Export().(bool)
	if !ok {
		return condResult{t: triUndetermined, reason: ReasonInvalid,
			value: fmt.Sprintf("script must return a boolean, got %s", describeJS(v.Export()))}
	}
	var value any = b
	if len(h.logs) > 0 {
		value = map[string]any{"result": b, "log": h.logs}
	}
	return condResult{t: triOf(b), value: value}
}

func describeJS(v any) string {
	if v == nil {
		return "null/undefined"
	}
	return fmt.Sprintf("%T", v)
}
