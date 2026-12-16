package automations

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"smarthome/internal/store"
)

// Run results (Trace.Result).
const (
	ResultOK             = "ok"
	ResultError          = "error"
	ResultRefused        = "refused"
	ResultConditionFalse = "condition_false"
	ResultUndetermined   = "undetermined"
	ResultDropped        = "dropped"
	ResultCancelled      = "cancelled"
	ResultSkipped        = "skipped" // a sun trigger without sunrise/sunset that day; a state rule's command under manual override
	ResultTimeout        = "timeout" // a wait timed out with continue_on_timeout false
)

// Condition step results.
const (
	CondTrue         = "true"
	CondFalse        = "false"
	CondUndetermined = "undetermined"
)

// Action step results.
const (
	StepOK          = "ok"
	StepRefused     = "refused"
	StepError       = "error"
	StepUnavailable = "unavailable"
	StepWouldRun    = "would_run" // dry run
	StepSkipped     = "skipped"   // dry run: delay not waited
	StepSatisfied   = "satisfied"
	StepWouldWait   = "would_wait" // dry run
	StepTimeout     = "timeout"
	StepCancelled   = "cancelled"
	StepStopped     = "stopped"
	StepThen        = "then"
	StepElse        = "else"
	StepNone        = "none" // if/choose: no branch taken
)

// Reasons (Step.Reason, Trace.Error of dropped and refused runs). They are
// codes; the UI translates them.
const (
	// ReasonOwnerMissing, ReasonOwnerDisabled and ReasonOwnerNotAdmin are
	// only found in traces written before rules lost their owner (they now
	// run as the system); the UI still translates them, and the health
	// problem automation_refused leaves them out.
	ReasonOwnerMissing   = "owner_missing"
	ReasonOwnerDisabled  = "owner_disabled"
	ReasonOwnerNotAdmin  = "owner_not_admin"
	ReasonNoRight        = "no_right"
	ReasonDeviceDisabled = "device_disabled"
	ReasonSecurity       = "security_not_allowed"
	ReasonPIN            = "pin_protected"
	ReasonMissing        = "missing"
	ReasonUnavailable    = "unavailable"
	ReasonUnknown        = "unknown"
	ReasonNoValue        = "no_value"
	ReasonUnsupported    = "unsupported"
	ReasonInvalid        = "invalid"
	ReasonError          = "error"
	ReasonAlreadyRunning = "already_running"
	ReasonQueueFull      = "queue_full"
	ReasonEventsLost     = "events_lost"
	ReasonSinceUnknown   = "since_unknown"
	ReasonTimeout        = "timeout"
	// ReasonSelf: a rule tried to switch itself (an automation action).
	ReasonSelf = "self"
	// ReasonNotDimmable: a light that reports no brightness while on.
	ReasonNotDimmable = "not_dimmable"
	// ReasonNoTarget: an action aimed at the lights of a room (or a group)
	// found none the rule may control.
	ReasonNoTarget = "no_target"
	// ReasonReservedTopic: an MQTT topic of the core or a plugin.
	ReasonReservedTopic = "reserved_topic"
	// ReasonRateLimited: a rule was switched too often by automations (a loop).
	ReasonRateLimited = "rate_limited"
)

// Step is one evaluated condition or executed action of a run.
type Step struct {
	Path          string    `json:"path"`
	Type          string    `json:"type"`
	Result        string    `json:"result"`
	Reason        string    `json:"reason,omitempty"`
	CapabilityID  string    `json:"capability_id,omitempty"`
	Command       string    `json:"command,omitempty"`
	Value         any       `json:"value,omitempty"`
	Pending       bool      `json:"pending,omitempty"`
	Skipped       []string  `json:"skipped,omitempty"`
	SkippedHidden int       `json:"skipped_hidden,omitempty"`
	Error         string    `json:"error,omitempty"`
	At            time.Time `json:"at"`
}

// Trace retention: the last TraceKeepRuns runs per rule, none older than
// TraceKeepAge.
const (
	TraceKeepRuns = 200
	TraceKeepAge  = 30 * 24 * time.Hour
)

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage(`null`)
	}
	return b
}

// record stores a trace and prunes old ones. It runs even while the engine
// shuts down (the run's own context may be cancelled).
func (e *Engine) record(t Trace) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := e.deps.Store.RecordTrace(ctx, t); err != nil {
		if !errors.Is(err, ErrNotFound) { // the rule was deleted meanwhile
			slog.Error("automations: record trace", "automation", t.AutomationID, "err", err)
		}
		return
	}
	if err := e.deps.Store.PruneTraces(ctx, t.AutomationID, TraceKeepRuns, e.deps.Clock.Now().Add(-TraceKeepAge)); err != nil {
		slog.Error("automations: prune traces", "automation", t.AutomationID, "err", err)
	}
}

// LastRun is when a rule last ran (its newest trace) and with what result.
type LastRun struct {
	At     time.Time
	Result string
}

// LastRuns returns the newest trace of every rule that has one (one index
// lookup per rule).
func (s *Service) LastRuns(ctx context.Context) (map[string]LastRun, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT a.id, t.started_at, t.result FROM automations a
		JOIN automation_traces t ON t.id = (SELECT id FROM automation_traces WHERE automation_id = a.id
		  ORDER BY started_at DESC, id DESC LIMIT 1)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]LastRun{}
	for rows.Next() {
		var id, at, result string
		if err := rows.Scan(&id, &at, &result); err != nil {
			return nil, err
		}
		t, err := store.ParseTime(at)
		if err != nil {
			return nil, err
		}
		out[id] = LastRun{At: t, Result: result}
	}
	return out, rows.Err()
}

// PruneTraces keeps the newest keep traces of a rule and deletes those that
// started before before.
func (s *Service) PruneTraces(ctx context.Context, id string, keep int, before time.Time) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM automation_traces WHERE automation_id = ? AND (started_at < ? OR id IN (
		SELECT id FROM automation_traces WHERE automation_id = ? ORDER BY started_at DESC, id DESC LIMIT -1 OFFSET ?))`,
		id, store.FormatTime(before), id, keep)
	return err
}
