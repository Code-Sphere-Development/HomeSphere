package automations

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/store"
)

// ReasonManualOverride: a command of the rule was skipped because a person
// commanded the capability (Step.Value says until when).
const ReasonManualOverride = "manual_override"

// overrideFallback is the lock of an override setting that cannot be
// applied (unknown kind, a mode that could not be read at the time of the
// manual command): a person's command must not be overridden at once.
const overrideFallback = 60 * time.Minute

// manualRecord is the last command a person sent to a capability, with the
// values of the "until mode change" modes at that time.
type manualRecord struct {
	CapabilityID string
	At           time.Time
	Modes        map[string]any // mode capability ID -> value
}

// overrideLock is a lock a manual command sets on a rule's command: until
// a time (Until), or until the mode capability UntilCap no longer has the
// value it had at the manual command (Until zero).
type overrideLock struct {
	CapabilityID string // the capability the person commanded
	Until        time.Time
	UntilCap     string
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
// "until mode change" override settings. It works whether or not the engine
// runs.
func (e *Engine) RecordManualCommand(ctx context.Context, c devices.ManualCommand) {
	at := c.At
	if at.IsZero() {
		at = e.deps.Clock.Now()
	}
	modes := e.modeSnapshot(ctx)
	caps := append([]string{c.CapabilityID}, c.Members...)
	slices.Sort(caps)
	for _, id := range slices.Compact(caps) {
		if err := e.deps.Store.saveManual(ctx, manualRecord{CapabilityID: id, At: at, Modes: modes}, c.UserID); err != nil {
			slog.Error("automations: record manual command", "capability", id, "err", err)
		}
	}
}

// modeSnapshot reads the modes named by until_mode settings of the stored
// rules (also disabled and paused ones). A mode that cannot be read is left
// out; a rule waiting for it then falls back to overrideFallback.
func (e *Engine) modeSnapshot(ctx context.Context) map[string]any {
	out := map[string]any{}
	list, err := e.deps.Store.List(ctx)
	if err != nil {
		return out
	}
	for _, a := range list {
		id, ok := a.Override.Value.(string)
		if a.Override.Kind != OverrideUntilMode || !ok {
			continue
		}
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

// manualLock returns the lock a manual command sets on rule a commanding
// capID at now: a person's command on capID, or on any capability a group
// capID reaches, that is still within the rule's override setting.
func (e *Engine) manualLock(ctx context.Context, a Automation, capID string, now time.Time) (overrideLock, bool) {
	if a.Override.Kind == OverrideNever {
		return overrideLock{}, false
	}
	ids := []string{capID}
	if leaves, err := e.deps.Devices.LeafCapabilities(ctx, capID); err == nil {
		ids = append(ids, leaves...)
	}
	recs, err := e.deps.Store.manualRecords(ctx, ids)
	if err != nil {
		slog.Error("automations: read manual commands", "capability", capID, "err", err)
		return overrideLock{}, false
	}
	for _, rec := range recs {
		if l, held := e.lockOf(ctx, a.Override, rec, now); held {
			return l, true
		}
	}
	return overrideLock{}, false
}

// lockOf applies an override setting to a manual command: the lock it
// sets and whether it still holds at now.
func (e *Engine) lockOf(ctx context.Context, ov Override, rec manualRecord, now time.Time) (overrideLock, bool) {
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
		snap, ok := rec.Modes[capID]
		if !ok {
			break // not readable at the time of the command: fallback
		}
		l.Until, l.UntilCap = time.Time{}, capID
		st, err := e.deps.Devices.State(ctx, capID)
		if err != nil {
			return l, true
		}
		v, ok := modeValue(st)
		// An unavailable mode is no change.
		return l, !ok || valuesEqual(v, snap)
	}
	return l, now.Before(l.Until)
}

// Persistence of manual commands.

func (s *Service) saveManual(ctx context.Context, rec manualRecord, userID string) error {
	modes, err := json.Marshal(rec.Modes)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO automation_manual_commands(capability_id, at, user_id, modes_json)
		VALUES (?,?,?,?) ON CONFLICT(capability_id) DO UPDATE SET at = excluded.at, user_id = excluded.user_id,
		modes_json = excluded.modes_json`, rec.CapabilityID, store.FormatTime(rec.At), userID, string(modes))
	if err != nil && strings.Contains(err.Error(), "FOREIGN KEY constraint failed") {
		return nil // the capability was deleted meanwhile
	}
	return err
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
		var at, modes string
		err := s.db.QueryRowContext(ctx, `SELECT at, modes_json FROM automation_manual_commands WHERE capability_id = ?`,
			id).Scan(&at, &modes)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		rec := manualRecord{CapabilityID: id, Modes: map[string]any{}}
		rec.At, _ = store.ParseTime(at)
		_ = json.Unmarshal([]byte(modes), &rec.Modes)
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
