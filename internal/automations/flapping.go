package automations

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/health"
)

// Flapping: rules commanding the same capability back and forth.
const (
	// FlapWindow is the sliding window per capability.
	FlapWindow = 10 * time.Minute
	// FlapMaxChanges direction changes within the window are tolerated;
	// one more pauses the rules involved, if at least FlapMinRules rules
	// sent the commands.
	FlapMaxChanges = 6
	FlapMinRules   = 2

	// KindAutomationFlapping is the health problem of rules paused for
	// flapping.
	KindAutomationFlapping = "automation_flapping"

	// ResultPaused: the trace of a rule the engine paused (Error says why).
	ResultPaused = "paused"
	// ReasonFlapping: the rule was paused for flapping.
	ReasonFlapping = "flapping"
)

// flapKeys are the reported keys whose expected value is a command's
// direction: commands are opposite if they lead to different values.
var flapKeys = []string{"on", "locked", "position"}

// flapDirection is the direction of cmd ("on=true", "position=40"); ok is
// false for commands without one (they are not counted).
func flapDirection(cmd devices.Command) (string, bool) {
	if cmd.Name == "toggle" {
		return "", false // depends on the state; not a direction
	}
	if cmd.Name == "open" || cmd.Name == "close" {
		return "position=" + cmd.Name, true
	}
	exp := devices.ExpectedReported(cmd, nil)
	for _, k := range flapKeys {
		if v, ok := exp[k]; ok {
			return fmt.Sprintf("%s=%v", k, v), true
		}
	}
	return "", false
}

type flapCmd struct {
	at        time.Time
	rule, dir string
}

// flapDetector keeps, per capability, the automation commands of the last
// FlapWindow.
type flapDetector struct {
	mu    sync.Mutex
	byCap map[string][]flapCmd
}

func newFlapDetector() *flapDetector { return &flapDetector{byCap: map[string][]flapCmd{}} }

// observe records a command of rule on capID with direction dir at now. It
// returns the rules to pause (sorted) when the commands in the window
// changed direction more than FlapMaxChanges times and came from at least
// FlapMinRules rules; the window of the capability then starts afresh.
func (d *flapDetector) observe(capID, rule, dir string, now time.Time) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	list := d.byCap[capID]
	i := 0
	for i < len(list) && now.Sub(list[i].at) > FlapWindow {
		i++
	}
	list = append(list[i:], flapCmd{at: now, rule: rule, dir: dir})
	d.byCap[capID] = list
	changes := 0
	var rules []string
	for j, c := range list {
		if j > 0 && c.dir != list[j-1].dir {
			changes++
		}
		if !slices.Contains(rules, c.rule) {
			rules = append(rules, c.rule)
		}
	}
	if changes <= FlapMaxChanges || len(rules) < FlapMinRules {
		return nil
	}
	delete(d.byCap, capID)
	slices.Sort(rules)
	return rules
}

// observeFlap counts a sent automation command of rule a and pauses the
// rules involved in flapping. It returns the paused rules if a is one of
// them (the caller records its own run as paused), else nil.
func (e *Engine) observeFlap(a Automation, capID string, cmd devices.Command) []string {
	dir, ok := flapDirection(cmd)
	if !ok {
		return nil
	}
	ids := e.flap.observe(capID, a.ID, dir, e.deps.Clock.Now())
	if len(ids) == 0 {
		return nil
	}
	e.pauseFlapping(capID, ids, a.ID)
	if slices.Contains(ids, a.ID) {
		return ids
	}
	return nil
}

// pauseFlapping pauses the rules (persisted with the capability: they stay
// paused across restarts until an administrator resumes them) and stops
// them. Each gets a trace saying why, except self, whose running run is
// recorded as paused by its caller.
func (e *Engine) pauseFlapping(capID string, ids []string, self string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	e.reloadMu.Lock()
	defer e.reloadMu.Unlock()
	now := e.deps.Clock.Now()
	for _, id := range ids {
		if _, err := e.deps.Store.SetPaused(ctx, id, PausedFlapping, capID); err != nil {
			slog.Error("automations: pause flapping rule", "automation", id, "err", err)
			continue
		}
		e.remove(id)
		slog.Warn("automations: rule paused for flapping", "automation", id, "capability", capID, "rules", ids)
		if id == self {
			continue
		}
		steps := []Step{{Path: "run", Type: "flapping", Result: ResultPaused, Reason: ReasonFlapping, CapabilityID: capID,
			Value: ids, At: now}}
		e.record(Trace{AutomationID: id, StartedAt: now, FinishedAt: &now, Trigger: mustJSON(TriggerInfo{Type: "flapping",
			CapabilityID: capID, At: now}), Steps: mustJSON(steps), Result: ResultPaused, Error: ReasonFlapping})
	}
}

// Problems implements health.ProblemSource: rules paused for flapping are
// one problem automation_flapping naming them and the capabilities they
// fought over; a manual command that could not be recorded is
// automation_override_store_failed (until one is recorded again).
func (e *Engine) Problems(ctx context.Context) []health.Problem {
	var out []health.Problem
	if f := e.storeFail.Load(); f != nil {
		out = append(out, health.Problem{Kind: KindOverrideStoreFailed, Severity: health.SeverityProblem, Since: f.at,
			Detail: map[string]any{"error": f.err}})
	}
	list, err := e.deps.Store.List(ctx)
	if err != nil {
		return out
	}
	var ids, caps []string
	for _, a := range list {
		if a.PausedReason != PausedFlapping {
			continue
		}
		ids = append(ids, a.ID)
		if c := a.PausedCapabilityID; c != "" && !slices.Contains(caps, c) {
			caps = append(caps, c)
		}
	}
	if len(ids) == 0 {
		return out
	}
	slices.Sort(ids)
	slices.Sort(caps)
	return append(out, health.Problem{Kind: KindAutomationFlapping, Severity: health.SeverityProblem,
		Detail: map[string]any{"automation_ids": ids, "capability_ids": caps}})
}
