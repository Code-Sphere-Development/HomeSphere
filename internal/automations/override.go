package automations

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/store"
)

// ReasonManualOverride: a command of the rule was skipped because a person
// commanded the capability (Step.Value says until when), or group members
// a person commanded were left out.
const ReasonManualOverride = "manual_override"

// ReasonOverrideUnknown: whether a person commanded the target could not be
// read; the command is skipped (fail closed) and retried after
// overrideFallback.
const ReasonOverrideUnknown = "override_unknown"

// KindOverrideStoreFailed is the health problem raised while manual
// commands cannot be recorded (their lock would be lost).
const KindOverrideStoreFailed = "automation_override_store_failed"

// maxManualAge bounds every manual lock, whatever the override setting.
const maxManualAge = 24 * time.Hour

// overrideFallback is the lock of an override setting that cannot be
// applied (unknown kind, a mode that could not be read at the time of the
// manual command): a person's command must not be overridden at once.
const overrideFallback = 60 * time.Minute

// manualRecord is the last command a person sent to a capability, with the
// values of the "until mode change" modes at that time.
type manualRecord struct {
	CapabilityID string
	At           time.Time
	Modes        map[string]any  // mode capability ID -> value
	Released     map[string]bool // mode capabilities whose change was seen
}

// overrideLock is a lock a manual command sets on a rule's command: until
// a time (Until), or until the mode capability UntilCap no longer has the
// value it had at the manual command (Until zero), at the latest until
// CapEnd (maxManualAge after the manual command).
type overrideLock struct {
	CapabilityID string // the capability the person commanded
	Until        time.Time
	UntilCap     string
	CapEnd       time.Time // set for a mode lock
}

// describe is the lock as shown in a trace step.
func (l overrideLock) describe() map[string]any {
	m := map[string]any{"capability_id": l.CapabilityID}
	if l.UntilCap != "" {
		m["until_mode_capability"] = l.UntilCap
	} else {
		m["until"] = l.Until
	}
	return m
}

// RecordManualCommand records a person's command (register with
// devices.Registry.OnManualCommand: it runs synchronously within Execute,
// so no manual command is lost). It records the commanded capability and
// the group members reached, with the current values of the modes named by
// "until mode change" override settings, in one transaction, bounded by
// recordTimeout (it runs within the person's command). A failure is logged
// and raised as health problem KindOverrideStoreFailed until a command is
// recorded again. It works whether or not the engine runs.
func (e *Engine) RecordManualCommand(ctx context.Context, c devices.ManualCommand) {
	ctx, cancel := context.WithTimeout(ctx, recordTimeout)
	defer cancel()
	at := c.At
	if at.IsZero() {
		at = e.deps.Clock.Now()
	}
	modes := e.modeSnapshot(ctx)
	caps := append([]string{c.CapabilityID}, c.Members...)
	slices.Sort(caps)
	caps = slices.Compact(caps)
	recs := make([]manualRecord, 0, len(caps))
	for _, id := range caps {
		recs = append(recs, manualRecord{CapabilityID: id, At: at, Modes: modes})
	}
	if err := e.deps.Store.saveManual(ctx, recs, c.UserID); err != nil {
		slog.Error("automations: record manual command", "capability", c.CapabilityID, "err", err)
		e.storeFail.Store(&storeFailure{at: at, err: err.Error()})
		return
	}
	e.storeFail.Store(nil)
}

// recordTimeout bounds recording a manual command.
const recordTimeout = 2 * time.Second

// storeFailure is the last failure to record a manual command.
type storeFailure struct {
	at  time.Time
	err string
}

// modeSnapshot reads the modes named by until_mode settings of the stored
// rules (also disabled and paused ones). A mode that cannot be read is left
// out; a rule waiting for it then falls back to overrideFallback.
func (e *Engine) modeSnapshot(ctx context.Context) map[string]any {
	out := map[string]any{}
	for _, id := range e.untilModeIDs(ctx) {
		capID, err := e.modeCapability(ctx, id)
		if err != nil {
			continue
		}
		if _, done := out[capID]; done {
			continue
		}
		if st, err := e.deps.Devices.State(ctx, capID); err == nil {
			if v, ok := modeValue(st); ok {
				out[capID] = v
			}
		}
	}
	return out
}

// lockDecision is what manual commands mean for one command of a rule:
// all set means the whole command is skipped (unknown: the manual commands
// could not be read); exclude lists group members left out, locks their
// locks.
type lockDecision struct {
	all     *overrideLock
	unknown bool
	exclude []string
	locks   []overrideLock
}

// next is the lock whose end should trigger a new attempt: the earliest
// time lock, else a mode lock.
func (d lockDecision) next() *overrideLock {
	if d.all != nil {
		return d.all
	}
	var best *overrideLock
	for i := range d.locks {
		l := &d.locks[i]
		switch {
		case best == nil:
			best = l
		case l.UntilCap == "" && (best.UntilCap != "" || l.Until.Before(best.Until)):
			best = l
		}
	}
	return best
}

// untilModeIDs returns the mode IDs named by until_mode settings of the
// stored rules, cached until the next reload.
func (e *Engine) untilModeIDs(ctx context.Context) []string {
	if p := e.untilModes.Load(); p != nil {
		return *p
	}
	list, err := e.deps.Store.List(ctx)
	if err != nil {
		return nil // not cached: retried next time
	}
	ids := []string{}
	for _, a := range list {
		if id, ok := a.Override.Value.(string); ok && a.Override.Kind == OverrideUntilMode && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	e.untilModes.Store(&ids)
	return ids
}

// manualDecision applies the manual commands of capID (and, for a group,
// of the capabilities it reaches) to a command rule a wants to send at now,
// by the rule's override setting. A capability is skipped if a person
// commanded it; a group is skipped if a person commanded the group or all
// its members, otherwise the members a person commanded are left out. If
// the manual commands cannot be read, the command is skipped (fail closed).
func (e *Engine) manualDecision(ctx context.Context, a Automation, capID string, now time.Time) lockDecision {
	if a.Override.Kind == OverrideNever {
		return lockDecision{}
	}
	unknown := func(err error) lockDecision {
		slog.Error("automations: read manual commands", "capability", capID, "err", err)
		return lockDecision{all: &overrideLock{CapabilityID: capID, Until: now.Add(overrideFallback)}, unknown: true}
	}
	leaves, err := e.deps.Devices.LeafCapabilities(ctx, capID)
	if err != nil {
		return unknown(err)
	}
	recs, err := e.deps.Store.manualRecords(ctx, append([]string{capID}, leaves...))
	if err != nil {
		return unknown(err)
	}
	held := map[string]overrideLock{}
	for _, rec := range recs {
		if l, ok := e.lockOf(ctx, a.Override, rec, now); ok {
			held[rec.CapabilityID] = l
		}
	}
	if l, ok := held[capID]; ok {
		return lockDecision{all: &l}
	}
	if len(leaves) == 1 && leaves[0] == capID {
		return lockDecision{}
	}
	var d lockDecision
	for _, id := range leaves {
		if l, ok := held[id]; ok {
			d.exclude = append(d.exclude, id)
			d.locks = append(d.locks, l)
		}
	}
	if len(d.exclude) == len(leaves) {
		return lockDecision{all: d.next()}
	}
	return d
}

// lockOf applies an override setting to a manual command: the lock it
// sets and whether it still holds at now.
//
// Every lock ends after maxManualAge. A mode lock whose mode was seen
// changed is used up: it does not return when the mode goes back.
func (e *Engine) lockOf(ctx context.Context, ov Override, rec manualRecord, now time.Time) (overrideLock, bool) {
	maxEnd := rec.At.Add(maxManualAge)
	if !now.Before(maxEnd) {
		return overrideLock{}, false
	}
	l := overrideLock{CapabilityID: rec.CapabilityID, Until: rec.At.Add(overrideFallback)}
	switch ov.Kind {
	case OverrideNever:
		return overrideLock{}, false
	case OverrideMinutes:
		if n, ok := number(ov.Value); ok && n > 0 {
			l.Until = rec.At.Add(time.Duration(n * float64(time.Minute)))
		}
	case OverrideUntilTime:
		if s, ok := ov.Value.(string); ok {
			if t := nextTimeOccurrence(rec.At, e.geo().Loc, s, nil); !t.IsZero() {
				l.Until = t
			}
		}
	case OverrideUntilMode:
		id, _ := ov.Value.(string)
		capID, err := e.modeCapability(ctx, id)
		if err != nil {
			break
		}
		if rec.Released[capID] {
			return overrideLock{}, false
		}
		snap, ok := rec.Modes[capID]
		if !ok {
			break // not readable at the time of the command: fallback
		}
		l.Until, l.UntilCap, l.CapEnd = time.Time{}, capID, maxEnd
		st, err := e.deps.Devices.State(ctx, capID)
		if err != nil {
			return l, true
		}
		// An unavailable mode is no change.
		if v, ok := modeValue(st); !ok || valuesEqual(v, snap) {
			return l, true
		}
		if err := e.deps.Store.releaseMode(ctx, rec, capID); err != nil {
			slog.Error("automations: release manual override", "capability", rec.CapabilityID, "err", err)
		}
		return overrideLock{}, false
	}
	if l.Until.After(maxEnd) {
		l.Until = maxEnd
	}
	return l, now.Before(l.Until)
}

// releaseMode marks the mode lock of rec as used up (unless a newer manual
// command replaced rec meanwhile).
func (s *Service) releaseMode(ctx context.Context, rec manualRecord, modeCap string) error {
	rel := []string{modeCap}
	for id := range rec.Released {
		if id != modeCap {
			rel = append(rel, id)
		}
	}
	slices.Sort(rel)
	b, err := json.Marshal(rel)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE automation_manual_commands SET released_json = ? WHERE capability_id = ? AND at = ?`,
		string(b), rec.CapabilityID, store.FormatTime(rec.At))
	return err
}

// Persistence of manual commands.

// saveManual stores manual commands in one transaction (capabilities
// deleted meanwhile are left out).
func (s *Service) saveManual(ctx context.Context, recs []manualRecord, userID string) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		for _, rec := range recs {
			modes, err := json.Marshal(rec.Modes)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO automation_manual_commands(capability_id, at, user_id, modes_json, released_json)
				SELECT ?, ?, ?, ?, '[]' WHERE EXISTS (SELECT 1 FROM capabilities WHERE id = ?)
				ON CONFLICT(capability_id) DO UPDATE SET at = excluded.at, user_id = excluded.user_id,
				modes_json = excluded.modes_json, released_json = '[]'`,
				rec.CapabilityID, store.FormatTime(rec.At), userID, string(modes), rec.CapabilityID); err != nil {
				return err
			}
		}
		return nil
	})
}

// manualRecords returns the manual commands of the given capabilities,
// sorted by capability ID.
func (s *Service) manualRecords(ctx context.Context, ids []string) ([]manualRecord, error) {
	var out []manualRecord
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		var at, modes, released string
		err := s.db.QueryRowContext(ctx, `SELECT at, modes_json, released_json FROM automation_manual_commands WHERE capability_id = ?`,
			id).Scan(&at, &modes, &released)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		rec := manualRecord{CapabilityID: id, Modes: map[string]any{}, Released: map[string]bool{}}
		rec.At, _ = store.ParseTime(at)
		_ = json.Unmarshal([]byte(modes), &rec.Modes)
		var rel []string
		_ = json.Unmarshal([]byte(released), &rel)
		for _, r := range rel {
			rec.Released[r] = true
		}
		out = append(out, rec)
	}
	slices.SortFunc(out, func(a, b manualRecord) int {
		switch {
		case a.CapabilityID < b.CapabilityID:
			return -1
		case a.CapabilityID > b.CapabilityID:
			return 1
		}
		return 0
	})
	return out, nil
}
