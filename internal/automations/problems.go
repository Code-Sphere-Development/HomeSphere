package automations

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"smarthome/internal/health"
	"smarthome/internal/store"
)

// Health problem kinds of the automations (flapping: see flapping.go).
// They are platform problems: only administrators see them, and they name
// rules by ID only, never by name or device.
const (
	KindAutomationBrokenReference = "automation_broken_reference"
	KindAutomationOwnerMissing    = "automation_owner_missing"
	KindAutomationEventsDropped   = "automation_events_dropped"
	KindAutomationFailing         = "automation_failing"
	KindAutomationRefused         = "automation_refused"
	KindAutomationNoLocation      = "automation_no_location"
	KindAutomationSensorUncovered = "automation_sensor_uncovered"
)

// Thresholds.
const (
	// FailingRuns failed runs within FailingWindow make a rule failing.
	FailingRuns   = 3
	FailingWindow = time.Hour
	// RefusedRuns refused runs within RefusedWindow make a rule refused
	// (the owner lacks a right, a security or PIN rule blocks a command).
	RefusedRuns   = 3
	RefusedWindow = time.Hour
	// droppedWindow: bus drops are reported for this long after the last.
	droppedWindow = time.Hour
)

// Problems implements health.ProblemSource. Each kind is one problem
// listing the rule IDs concerned, and clears once nothing is left:
//   - automation_flapping: rules paused for flapping,
//   - automation_override_store_failed: a manual command could not be
//     recorded,
//   - automation_broken_reference: enabled rules naming a deleted device,
//     capability, mode or person,
//   - automation_owner_missing: enabled rules whose owner was deleted or
//     disabled; their runs are refused (trace owner_missing/owner_disabled)
//     and they run again once the owner is enabled again or a new owner is
//     set (Patch.OwnerUserID),
//   - automation_events_dropped: the engine lost bus events within the
//     last hour,
//   - automation_failing: rules with at least FailingRuns failed runs in
//     the last hour (result error only),
//   - automation_refused: rules with at least RefusedRuns refused runs in
//     the last hour; refusals for a missing or disabled owner are left out
//     (automation_owner_missing reports them),
//   - automation_no_location: sun triggers without a home location.
func (e *Engine) Problems(ctx context.Context) []health.Problem {
	var out []health.Problem
	if f := e.storeFail.Load(); f != nil {
		out = append(out, health.Problem{Kind: KindOverrideStoreFailed, Severity: health.SeverityProblem, Since: f.at,
			Detail: map[string]any{"error": f.err}})
	}
	now := e.deps.Clock.Now()
	if p, ok := e.droppedProblem(now); ok {
		out = append(out, p)
	}
	list, err := e.deps.Store.List(ctx)
	if err != nil {
		return out
	}
	var flapIDs, flapCaps, ownerIDs, ownerUsers, locIDs []string
	geoSet := e.geo().Set
	for _, a := range list {
		if a.PausedReason == PausedFlapping {
			flapIDs = append(flapIDs, a.ID)
			if c := a.PausedCapabilityID; c != "" && !slices.Contains(flapCaps, c) {
				flapCaps = append(flapCaps, c)
			}
		}
		if !a.Enabled || a.PausedReason != "" {
			continue
		}
		// A failed lookup is no evidence: only a missing or disabled
		// account is reported.
		if info, err := e.ownerLookup(ctx, a.OwnerUserID); err == nil && (info.missing || info.disabled) {
			ownerIDs = append(ownerIDs, a.ID)
			if !slices.Contains(ownerUsers, a.OwnerUserID) {
				ownerUsers = append(ownerUsers, a.OwnerUserID)
			}
		}
		if !geoSet && hasSunTrigger(a) {
			locIDs = append(locIDs, a.ID)
		}
	}
	add := func(kind, sev string, ids []string, extra map[string]any) {
		if len(ids) == 0 {
			return
		}
		slices.Sort(ids)
		d := map[string]any{"automation_ids": ids}
		for k, v := range extra {
			d[k] = v
		}
		out = append(out, health.Problem{Kind: kind, Severity: sev, Detail: d})
	}
	slices.Sort(flapCaps)
	slices.Sort(ownerUsers)
	add(KindAutomationFlapping, health.SeverityProblem, flapIDs, map[string]any{"capability_ids": flapCaps})
	add(KindAutomationOwnerMissing, health.SeverityProblem, ownerIDs, map[string]any{"owner_user_ids": ownerUsers})
	add(KindAutomationNoLocation, health.SeverityWarning, locIDs, nil)
	if p, ok := e.uncoveredSensors(ctx, list); ok {
		out = append(out, p)
	}
	if ids, err := e.deps.Store.BrokenReferences(ctx); err == nil {
		add(KindAutomationBrokenReference, health.SeverityProblem, ids, nil)
	}
	if failing, err := e.deps.Store.FailingRules(ctx, now.Add(-FailingWindow), FailingRuns); err == nil {
		ids := make([]string, 0, len(failing))
		for id := range failing {
			ids = append(ids, id)
		}
		add(KindAutomationFailing, health.SeverityProblem, ids, map[string]any{"runs": failing, "window_seconds": int(FailingWindow.Seconds())})
	}
	if refused, err := e.deps.Store.RefusedRules(ctx, now.Add(-RefusedWindow), RefusedRuns); err == nil {
		ids := make([]string, 0, len(refused))
		for id := range refused {
			ids = append(ids, id)
		}
		add(KindAutomationRefused, health.SeverityProblem, ids, map[string]any{"runs": refused, "window_seconds": int(RefusedWindow.Seconds())})
	}
	return out
}

// uncoveredSensors reports the water sensors no enabled rule watches, once
// the water leak default was deleted or modified (while it is intact it
// grows with the sensors by itself). The problem carries capability IDs.
func (e *Engine) uncoveredSensors(ctx context.Context, list []Automation) (health.Problem, bool) {
	if e.deps.WaterSensors == nil {
		return health.Problem{}, false
	}
	ruleID, rev, found, err := e.deps.Store.DefaultRule(ctx, DefaultWaterLeak)
	if err != nil || !found {
		return health.Problem{}, false
	}
	if i := slices.IndexFunc(list, func(a Automation) bool { return a.ID == ruleID }); i >= 0 && list[i].Revision == rev {
		return health.Problem{}, false
	}
	watched := map[string]bool{}
	for _, a := range list {
		if !a.Enabled || a.PausedReason != "" || a.Kind != KindEvent {
			continue
		}
		var d EventDefinition
		if json.Unmarshal(a.Definition, &d) != nil {
			continue
		}
		for _, t := range d.Triggers {
			if t.CapabilityID != "" {
				watched[t.CapabilityID] = true
			}
		}
	}
	var ids []string
	for _, c := range e.deps.WaterSensors(ctx) {
		if !watched[c] {
			ids = append(ids, c)
		}
	}
	if len(ids) == 0 {
		return health.Problem{}, false
	}
	slices.Sort(ids)
	return health.Problem{Kind: KindAutomationSensorUncovered, Severity: health.SeverityWarning,
		Detail: map[string]any{"capability_ids": ids}}, true
}

// droppedProblem tracks the engine's bus drops: the problem stays open
// until droppedWindow passed without a new drop.
func (e *Engine) droppedProblem(now time.Time) (health.Problem, bool) {
	total := e.Stats().BusDropped
	e.dropMu.Lock()
	defer e.dropMu.Unlock()
	if total > e.dropTotal {
		if e.dropLast.IsZero() || now.Sub(e.dropLast) >= droppedWindow {
			e.dropSince = now
		}
		e.dropLast = now
	}
	e.dropTotal = total
	if e.dropLast.IsZero() || now.Sub(e.dropLast) >= droppedWindow {
		return health.Problem{}, false
	}
	return health.Problem{Kind: KindAutomationEventsDropped, Severity: health.SeverityProblem, Since: e.dropSince,
		Detail: map[string]any{"dropped": total}}, true
}

// hasSunTrigger reports whether an event rule has a sun trigger.
func hasSunTrigger(a Automation) bool {
	if a.Kind != KindEvent {
		return false
	}
	var d EventDefinition
	if json.Unmarshal(a.Definition, &d) != nil {
		return false
	}
	return slices.ContainsFunc(d.Triggers, func(n Node) bool { return n.Type == "sun" })
}

// BrokenReferences returns the IDs of the enabled rules (not paused) that
// refer to a device, capability, mode or person that no longer exists.
// Other validation problems are not reported here.
func (s *Service) BrokenReferences(ctx context.Context) ([]string, error) {
	list, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, a := range list {
		if !a.Enabled || a.PausedReason != "" {
			continue
		}
		err := validateRule(ctx, a, s.refs, s)
		var ve *Error
		if errors.As(err, &ve) && ve.Code == CodeUnknownRef {
			ids = append(ids, a.ID)
		}
	}
	return ids, nil
}

// FailingRules returns, per enabled rule that is not paused, the number of
// failed runs (result error) started since, for the rules with at least min
// of them.
func (s *Service) FailingRules(ctx context.Context, since time.Time, min int) (map[string]int, error) {
	return s.countRuns(ctx, ResultError, since, min)
}

// RefusedRules is FailingRules for refused runs, leaving out refusals for a
// missing or disabled owner.
func (s *Service) RefusedRules(ctx context.Context, since time.Time, min int) (map[string]int, error) {
	return s.countRuns(ctx, ResultRefused, since, min, ReasonOwnerMissing, ReasonOwnerDisabled)
}

// countRuns counts, per enabled rule that is not paused, the runs with the
// result started since whose error is none of skipErrors, for the rules
// with at least min of them.
func (s *Service) countRuns(ctx context.Context, result string, since time.Time, min int, skipErrors ...string) (map[string]int, error) {
	q := `SELECT t.automation_id, COUNT(*) FROM automation_traces t JOIN automations a ON a.id = t.automation_id
		WHERE a.enabled = 1 AND a.paused_reason = '' AND t.result = ? AND t.started_at >= ?`
	args := []any{result, store.FormatTime(since)}
	for _, e := range skipErrors {
		q += ` AND t.error <> ?`
		args = append(args, e)
	}
	q += ` GROUP BY t.automation_id HAVING COUNT(*) >= ?`
	args = append(args, min)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}
