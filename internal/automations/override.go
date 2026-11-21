package automations

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/policy"
	"smarthome/internal/store"
)

// ReasonManualOverride: a command of the rule was skipped because a person
// commanded the capability (Step.Value says until when).
const ReasonManualOverride = "manual_override"

// overrideLock is the manual-override lock of one rule on one capability:
// until a time (Until), or until the mode capability UntilCap no longer has
// the value UntilValue it had when the lock was set (Until zero).
type overrideLock struct {
	Until      time.Time
	UntilCap   string
	UntilValue any
}

// describe is the lock as shown in a trace step.
func (l overrideLock) describe() map[string]any {
	if l.UntilCap != "" {
		return map[string]any{"until_mode_capability": l.UntilCap}
	}
	return map[string]any{"until": l.Until}
}

type lockKey struct{ rule, capID string }

// overrides holds the manual-override locks (in memory, persisted in
// automation_overrides so a restart keeps them). A command by a person
// (user or token actor, not an automation) on a capability locks every
// loaded rule that commands it, for as long as the rule's override setting
// says; locked commands are skipped and traced.
type overrides struct {
	e *Engine

	mu     sync.Mutex
	locks  map[lockKey]overrideLock
	timers map[lockKey]*lockTimer
	closed bool
}

// lockTimer is the expiry timer of a time lock.
type lockTimer struct{ t Timer }

func newOverrides(e *Engine) *overrides {
	return &overrides{e: e, locks: map[lockKey]overrideLock{}, timers: map[lockKey]*lockTimer{}}
}

// load reads the persisted locks (expired time locks are dropped).
func (o *overrides) load(ctx context.Context) error {
	stored, err := o.e.deps.Store.listOverrides(ctx)
	if err != nil {
		return err
	}
	now := o.e.deps.Clock.Now()
	for k, l := range stored {
		if l.UntilCap == "" && !now.Before(l.Until) {
			o.e.deps.Store.deleteOverride(ctx, k.rule, k.capID)
			continue
		}
		o.set(k, l)
	}
	return nil
}

// set stores a lock in memory and arms its expiry.
func (o *overrides) set(k lockKey, l overrideLock) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed {
		return
	}
	if lt := o.timers[k]; lt != nil {
		lt.t.Stop()
		delete(o.timers, k)
	}
	o.locks[k] = l
	if l.UntilCap == "" {
		d := l.Until.Sub(o.e.deps.Clock.Now())
		if d < 0 {
			d = 0
		}
		// The callback takes o.mu, so it sees lt.t set.
		lt := &lockTimer{}
		lt.t = o.e.deps.Clock.AfterFunc(d, func() { o.expired(k, lt) })
		o.timers[k] = lt
	}
}

// expired releases a time lock whose end has come and lets a state rule
// reconcile its target.
func (o *overrides) expired(k lockKey, lt *lockTimer) {
	o.mu.Lock()
	if o.closed || o.timers[k] != lt {
		o.mu.Unlock()
		return
	}
	delete(o.timers, k)
	delete(o.locks, k)
	o.mu.Unlock()
	o.forget(k)
	o.e.pokeState(k.rule)
}

// release removes a lock (memory and store).
func (o *overrides) release(k lockKey) {
	o.mu.Lock()
	if lt := o.timers[k]; lt != nil {
		lt.t.Stop()
		delete(o.timers, k)
	}
	_, had := o.locks[k]
	delete(o.locks, k)
	o.mu.Unlock()
	if had {
		o.forget(k)
	}
}

func (o *overrides) forget(k lockKey) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	o.e.deps.Store.deleteOverride(ctx, k.rule, k.capID)
}

func (o *overrides) close() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.closed = true
	for k, lt := range o.timers {
		lt.t.Stop()
		delete(o.timers, k)
	}
}

// lock sets the lock of rule a on capID after a manual command at at,
// according to the rule's override setting; "never" sets none. A newer
// manual command replaces an older lock.
func (o *overrides) lock(ctx context.Context, a Automation, capID string, at time.Time) {
	l, ok := o.e.lockFor(ctx, a.Override, at)
	if !ok {
		return
	}
	k := lockKey{a.ID, capID}
	o.set(k, l)
	if err := o.e.deps.Store.saveOverride(ctx, k.rule, k.capID, l, at); err != nil {
		slog.Error("automations: store manual override", "automation", a.ID, "capability", capID, "err", err)
	}
}

// locked returns the lock of rule on capID, if one holds at now. A time
// lock that ended and a mode lock whose mode changed are released here
// (also when the change was missed while the core was down).
func (o *overrides) locked(ctx context.Context, rule, capID string, now time.Time) (overrideLock, bool) {
	k := lockKey{rule, capID}
	o.mu.Lock()
	l, ok := o.locks[k]
	o.mu.Unlock()
	if !ok {
		return overrideLock{}, false
	}
	if l.UntilCap == "" {
		if now.Before(l.Until) {
			return l, true
		}
		o.release(k)
		return overrideLock{}, false
	}
	st, err := o.e.deps.Devices.State(ctx, l.UntilCap)
	if err != nil {
		return l, true
	}
	v, ok := modeValue(st)
	if !ok || valuesEqual(v, l.UntilValue) {
		// An unavailable mode is no change.
		return l, true
	}
	o.release(k)
	return overrideLock{}, false
}

// waitingOn returns the rules with a lock until the mode capability capID
// changes.
func (o *overrides) waitingOn(capID string) []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	var out []string
	for k, l := range o.locks {
		if l.UntilCap == capID {
			out = append(out, k.rule)
		}
	}
	return out
}

// lockFor computes the lock an override setting sets for a manual command
// at at. An unusable setting (unknown kind, a mode that cannot be resolved)
// falls back to the default of 60 minutes: a person's command must not be
// overridden right away because of a broken setting.
func (e *Engine) lockFor(ctx context.Context, ov Override, at time.Time) (overrideLock, bool) {
	fallback := overrideLock{Until: at.Add(60 * time.Minute)}
	switch ov.Kind {
	case OverrideNever:
		return overrideLock{}, false
	case OverrideMinutes:
		if n, ok := number(ov.Value); ok && n > 0 {
			return overrideLock{Until: at.Add(time.Duration(n * float64(time.Minute)))}, true
		}
	case OverrideUntilTime:
		if s, ok := ov.Value.(string); ok {
			if t := nextTimeOccurrence(at, e.geo().Loc, s, nil); !t.IsZero() {
				return overrideLock{Until: t}, true
			}
		}
	case OverrideUntilMode:
		if id, ok := ov.Value.(string); ok {
			capID, err := e.modeCapability(ctx, id)
			if err == nil {
				var v any
				if st, err := e.deps.Devices.State(ctx, capID); err == nil {
					v, _ = modeValue(st)
				}
				return overrideLock{UntilCap: capID, UntilValue: v}, true
			}
			slog.Warn("automations: override mode not found, locking 60 minutes", "mode", id, "err", err)
		}
	}
	return fallback, true
}

// manualCommand locks the loaded rules commanding one of the capabilities
// a person just commanded.
func (e *Engine) manualCommand(ctx context.Context, ev devices.CommandEvent) {
	if ev.Automation != nil || (ev.ActorKind != policy.ActorUser && ev.ActorKind != policy.ActorToken) {
		return
	}
	at := ev.At
	if at.IsZero() {
		at = e.deps.Clock.Now()
	}
	caps := append([]string{ev.CapabilityID}, ev.Members...)
	type hit struct {
		a     Automation
		capID string
	}
	var hits []hit
	e.mu.Lock()
	for _, rt := range e.rules {
		for _, c := range caps {
			if rt.cmdCaps[c] {
				hits = append(hits, hit{rt.a, c})
			}
		}
	}
	for _, s := range e.states {
		for _, c := range caps {
			if s.commands(c) {
				hits = append(hits, hit{s.a, c})
			}
		}
	}
	e.mu.Unlock()
	for _, h := range hits {
		e.overrides.lock(ctx, h.a, h.capID, at)
	}
}

// Persistence of the locks.

func (s *Service) saveOverride(ctx context.Context, rule, capID string, l overrideLock, at time.Time) error {
	var until any
	if l.UntilCap == "" {
		until = store.FormatTime(l.Until)
	}
	v, err := json.Marshal(l.UntilValue)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO automation_overrides(automation_id, capability_id, until, until_cap, until_value, created_at)
		VALUES (?,?,?,?,?,?) ON CONFLICT(automation_id, capability_id) DO UPDATE SET until = excluded.until,
		until_cap = excluded.until_cap, until_value = excluded.until_value, created_at = excluded.created_at`,
		rule, capID, until, l.UntilCap, string(v), store.FormatTime(at))
	return err
}

func (s *Service) deleteOverride(ctx context.Context, rule, capID string) {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM automation_overrides WHERE automation_id = ? AND capability_id = ?`,
		rule, capID); err != nil {
		slog.Error("automations: delete manual override", "automation", rule, "capability", capID, "err", err)
	}
}

func (s *Service) listOverrides(ctx context.Context) (map[lockKey]overrideLock, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT automation_id, capability_id, until, until_cap, until_value
		FROM automation_overrides ORDER BY automation_id, capability_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[lockKey]overrideLock{}
	for rows.Next() {
		var k lockKey
		var until *string
		var l overrideLock
		var v string
		if err := rows.Scan(&k.rule, &k.capID, &until, &l.UntilCap, &v); err != nil {
			return nil, err
		}
		if until != nil {
			l.Until, _ = store.ParseTime(*until)
		}
		_ = json.Unmarshal([]byte(v), &l.UntilValue)
		out[k] = l
	}
	return out, rows.Err()
}
