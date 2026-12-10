package automations

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"smarthome/internal/ids"
	"smarthome/internal/store"
)

// Service stores automations and their traces.
type Service struct {
	db   *store.DB
	refs RefChecker
	now  func() time.Time
	// guard refuses reserved MQTT topics (UseTopicGuard).
	guard func(ctx context.Context, topic string) error
}

// UseTopicGuard sets what refuses the MQTT topics rules may not publish to
// (checked when saving a rule and again when it runs).
func (s *Service) UseTopicGuard(f func(ctx context.Context, topic string) error) { s.guard = f }

// CheckPublishTopic implements TopicGuard.
func (s *Service) CheckPublishTopic(ctx context.Context, topic string) error {
	if s.guard == nil {
		return CheckReservedTopic(topic, nil)
	}
	return s.guard(ctx, topic)
}

// New returns a Service on db that checks references with refs.
func New(db *store.DB, refs RefChecker) *Service {
	return &Service{db: db, refs: refs, now: time.Now}
}

// NewRule describes a rule to create. Empty RunMode, QueueLimit 0, nil
// Override and empty Origin take the defaults (queued, 10, 60 minutes,
// manual). New rules start disabled unless Enabled is set.
type NewRule struct {
	Name, Description, Kind string
	Enabled                 bool
	OwnerUserID             string
	RunMode                 string
	QueueLimit              int
	AllowSecurity           bool
	Override                *Override
	Definition              json.RawMessage
	Origin, OriginRef       string
}

// Patch changes a rule; nil fields stay. Enabled is not part of it (see
// SetEnabled), so an editor saving an older copy cannot flip it back.
type Patch struct {
	Name, Description *string
	OwnerUserID       *string
	RunMode           *string
	QueueLimit        *int
	AllowSecurity     *bool
	Override          *Override
	Definition        json.RawMessage
}

const ruleCols = `id, name, description, kind, enabled, owner_user_id, run_mode, queue_limit, allow_security,
	override_json, definition_json, origin, origin_ref, created_at, updated_at, revision, paused_reason, paused_capability_id`

type rowScanner interface{ Scan(...any) error }

func scanRule(r rowScanner) (Automation, error) {
	var a Automation
	var enabled, allow int
	var override, def, created, updated string
	if err := r.Scan(&a.ID, &a.Name, &a.Description, &a.Kind, &enabled, &a.OwnerUserID, &a.RunMode, &a.QueueLimit, &allow,
		&override, &def, &a.Origin, &a.OriginRef, &created, &updated, &a.Revision, &a.PausedReason, &a.PausedCapabilityID); err != nil {
		return Automation{}, err
	}
	a.Enabled, a.AllowSecurity = enabled != 0, allow != 0
	if err := json.Unmarshal([]byte(override), &a.Override); err != nil {
		return Automation{}, fmt.Errorf("automations: stored override of %s: %w", a.ID, err)
	}
	a.Definition = json.RawMessage(def)
	a.CreatedAt, _ = store.ParseTime(created)
	a.UpdatedAt, _ = store.ParseTime(updated)
	return a, nil
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// compactJSON returns raw without insignificant whitespace; invalid JSON is
// returned unchanged (validation reports it).
func compactJSON(raw json.RawMessage) json.RawMessage {
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return raw
	}
	return buf.Bytes()
}

// Draft is the rule Create would store for n, validated but not stored (no
// ID, no times): an editor's unsaved copy for a dry run.
func (s *Service) Draft(ctx context.Context, n NewRule) (Automation, error) {
	a := Automation{
		Name: strings.TrimSpace(n.Name), Description: n.Description, Kind: n.Kind, Enabled: n.Enabled,
		OwnerUserID: n.OwnerUserID, RunMode: n.RunMode, QueueLimit: n.QueueLimit, AllowSecurity: n.AllowSecurity,
		Override: DefaultOverride(), Definition: compactJSON(n.Definition), Origin: n.Origin, OriginRef: n.OriginRef,
		Revision: 1,
	}
	if a.RunMode == "" {
		a.RunMode = RunQueued
	}
	if a.QueueLimit == 0 {
		a.QueueLimit = DefaultQueueLimit
	}
	if a.Origin == "" {
		a.Origin = OriginManual
	}
	if n.Override != nil {
		a.Override = *n.Override
	}
	if err := validateRule(ctx, a, s.refs, s); err != nil {
		return Automation{}, err
	}
	return a, nil
}

// Create validates and stores a rule (revision 1). A *Error (ErrInvalid) is
// returned for bad input.
func (s *Service) Create(ctx context.Context, n NewRule) (Automation, error) {
	a, err := s.Draft(ctx, n)
	if err != nil {
		return Automation{}, err
	}
	a.ID = ids.New()
	a.CreatedAt = s.now().UTC()
	a.UpdatedAt = a.CreatedAt
	override, err := json.Marshal(a.Override)
	if err != nil {
		return Automation{}, err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO automations(`+ruleCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,'','')`,
		a.ID, a.Name, a.Description, a.Kind, b2i(a.Enabled), a.OwnerUserID, a.RunMode, a.QueueLimit, b2i(a.AllowSecurity),
		string(override), string(a.Definition), a.Origin, a.OriginRef, store.FormatTime(a.CreatedAt),
		store.FormatTime(a.UpdatedAt), a.Revision)
	if err != nil {
		return Automation{}, err
	}
	return s.Get(ctx, a.ID)
}

// Get returns a rule by ID (ErrNotFound).
func (s *Service) Get(ctx context.Context, id string) (Automation, error) {
	a, err := scanRule(s.db.QueryRowContext(ctx, `SELECT `+ruleCols+` FROM automations WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Automation{}, ErrNotFound
	}
	return a, err
}

// List returns all rules sorted by name (case-insensitive), then ID.
func (s *Service) List(ctx context.Context) ([]Automation, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+ruleCols+` FROM automations ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Automation{}
	for rows.Next() {
		a, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// Update applies p to the rule if revision is its current one
// (ErrRevisionConflict otherwise), validates the result and stores it with
// the next revision.
func (s *Service) Update(ctx context.Context, id string, revision int, p Patch) (Automation, error) {
	a, err := s.Get(ctx, id)
	if err != nil {
		return Automation{}, err
	}
	if a.Revision != revision {
		return Automation{}, ErrRevisionConflict
	}
	if p.Name != nil {
		a.Name = strings.TrimSpace(*p.Name)
	}
	if p.Description != nil {
		a.Description = *p.Description
	}
	if p.OwnerUserID != nil {
		a.OwnerUserID = *p.OwnerUserID
	}
	if p.RunMode != nil {
		a.RunMode = *p.RunMode
	}
	if p.QueueLimit != nil {
		a.QueueLimit = *p.QueueLimit
	}
	if p.AllowSecurity != nil {
		a.AllowSecurity = *p.AllowSecurity
	}
	if p.Override != nil {
		a.Override = *p.Override
	}
	if len(p.Definition) > 0 {
		a.Definition = compactJSON(p.Definition)
	}
	if err := validateRule(ctx, a, s.refs, s); err != nil {
		return Automation{}, err
	}
	override, err := json.Marshal(a.Override)
	if err != nil {
		return Automation{}, err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE automations SET name=?, description=?, owner_user_id=?, run_mode=?, queue_limit=?,
		allow_security=?, override_json=?, definition_json=?, updated_at=?, revision=revision+1 WHERE id=? AND revision=?`,
		a.Name, a.Description, a.OwnerUserID, a.RunMode, a.QueueLimit, b2i(a.AllowSecurity), string(override),
		string(a.Definition), store.FormatTime(s.now()), id, revision)
	if err != nil {
		return Automation{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := s.Get(ctx, id); err != nil {
			return Automation{}, err // deleted meanwhile
		}
		return Automation{}, ErrRevisionConflict
	}
	return s.Get(ctx, id)
}

// SetEnabled switches a rule on or off. It does not change the revision.
func (s *Service) SetEnabled(ctx context.Context, id string, enabled bool) (Automation, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE automations SET enabled=?, updated_at=? WHERE id=?`,
		b2i(enabled), store.FormatTime(s.now()), id)
	if err != nil {
		return Automation{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Automation{}, ErrNotFound
	}
	return s.Get(ctx, id)
}

// SetPaused pauses a rule (reason non-empty, e.g. PausedFlapping, with the
// capability concerned) or resumes it (reason and capID ""). A paused rule
// does not run until it is resumed; the revision does not change.
func (s *Service) SetPaused(ctx context.Context, id, reason, capID string) (Automation, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE automations SET paused_reason=?, paused_capability_id=?, updated_at=? WHERE id=?`,
		reason, capID, store.FormatTime(s.now()), id)
	if err != nil {
		return Automation{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Automation{}, ErrNotFound
	}
	return s.Get(ctx, id)
}

// Delete removes a rule with its traces.
func (s *Service) Delete(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM automations WHERE id = ?`, id) // cascades traces
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Traces.

// RecordTrace stores the trace of a run (a missing ID is generated). The
// engine writes it; the rule must exist (ErrNotFound).
func (s *Service) RecordTrace(ctx context.Context, t Trace) (Trace, error) {
	if t.ID == "" {
		t.ID = ids.New()
	}
	if len(t.Trigger) == 0 {
		t.Trigger = json.RawMessage(`null`)
	}
	if len(t.Steps) == 0 {
		t.Steps = json.RawMessage(`[]`)
	}
	var fin any
	if t.FinishedAt != nil {
		fin = store.FormatTime(*t.FinishedAt)
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO automation_traces(id, automation_id, started_at, finished_at, trigger_json, steps_json, result, error)
		VALUES (?,?,?,?,?,?,?,?)`, t.ID, t.AutomationID, store.FormatTime(t.StartedAt), fin, string(t.Trigger),
		string(t.Steps), t.Result, t.Error)
	if err != nil && strings.Contains(err.Error(), "FOREIGN KEY constraint failed") {
		return Trace{}, ErrNotFound
	}
	return t, err
}

// DefaultTraceLimit and MaxTraceLimit bound a page of traces.
const (
	DefaultTraceLimit = 50
	MaxTraceLimit     = 200
)

// Traces returns a page of the rule's traces, newest first (started_at, ID
// descending). limit 0 means DefaultTraceLimit. next is the cursor for the
// following page, "" at the end. ErrNotFound for a missing rule,
// ErrInvalidCursor for a bad cursor.
func (s *Service) Traces(ctx context.Context, id string, limit int, cursor string) ([]Trace, string, error) {
	if limit <= 0 {
		limit = DefaultTraceLimit
	}
	if limit > MaxTraceLimit {
		limit = MaxTraceLimit
	}
	if _, err := s.Get(ctx, id); err != nil {
		return nil, "", err
	}
	q := `SELECT id, automation_id, started_at, finished_at, trigger_json, steps_json, result, error FROM automation_traces WHERE automation_id = ?`
	args := []any{id}
	if cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(cursor)
		ts, tid, ok := strings.Cut(string(raw), "|")
		if err != nil || !ok || tid == "" {
			return nil, "", ErrInvalidCursor
		}
		if _, err := store.ParseTime(ts); err != nil {
			return nil, "", ErrInvalidCursor
		}
		q += ` AND (started_at < ? OR (started_at = ? AND id < ?))`
		args = append(args, ts, ts, tid)
	}
	q += ` ORDER BY started_at DESC, id DESC LIMIT ?`
	args = append(args, limit+1)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	out := []Trace{}
	var starts []string
	for rows.Next() {
		var t Trace
		var started string
		var fin sql.NullString
		var trig, steps string
		if err := rows.Scan(&t.ID, &t.AutomationID, &started, &fin, &trig, &steps, &t.Result, &t.Error); err != nil {
			return nil, "", err
		}
		t.StartedAt, _ = store.ParseTime(started)
		if fin.Valid {
			ft, _ := store.ParseTime(fin.String)
			t.FinishedAt = &ft
		}
		t.Trigger, t.Steps = json.RawMessage(trig), json.RawMessage(steps)
		out = append(out, t)
		starts = append(starts, started)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > limit {
		out, starts = out[:limit], starts[:limit]
		next = base64.RawURLEncoding.EncodeToString([]byte(starts[limit-1] + "|" + out[limit-1].ID))
	}
	return out, next, nil
}

// HandleDeviceMerged points device references (device_id fields) of stored
// definitions at the surviving device (register with
// devices.Registry.OnDeviceMerged). Capability IDs survive a merge and need
// no rewrite. A definition that cannot be read is left alone and reported in
// the returned error; the others are still updated. Rewritten rules get a new
// revision so open editors see a conflict.
func (s *Service) HandleDeviceMerged(ctx context.Context, fromID, intoID string) error {
	var bad []error
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		bad = nil // the transaction may run again
		rows, err := tx.QueryContext(ctx, `SELECT id, definition_json FROM automations WHERE instr(definition_json, ?) > 0`, fromID)
		if err != nil {
			return err
		}
		type upd struct{ id, raw string }
		var todo []upd
		for rows.Next() {
			var id, raw string
			if err := rows.Scan(&id, &raw); err != nil {
				rows.Close()
				return err
			}
			nr, changed, err := rewriteDeviceRefs(raw, fromID, intoID)
			if err != nil {
				bad = append(bad, fmt.Errorf("automation %s: %w", id, err))
				continue
			}
			if changed {
				todo = append(todo, upd{id, nr})
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		for _, u := range todo {
			if _, err := tx.ExecContext(ctx, `UPDATE automations SET definition_json = ?, updated_at = ?, revision = revision + 1 WHERE id = ?`,
				u.raw, store.FormatTime(s.now()), u.id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return errors.Join(bad...)
}

// rewriteDeviceRefs replaces "device_id": from by into anywhere in the JSON
// document, leaving everything else (also unknown fields) as it is.
func rewriteDeviceRefs(raw, from, into string) (string, bool, error) {
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return "", false, err
	}
	changed := walkDeviceRefs(doc, from, into)
	if !changed {
		return raw, false, nil
	}
	out, err := json.Marshal(doc)
	return string(out), true, err
}

func walkDeviceRefs(v any, from, into string) bool {
	changed := false
	switch t := v.(type) {
	case map[string]any:
		for k, e := range t {
			if s, ok := e.(string); ok && k == "device_id" && s == from {
				t[k], changed = into, true
				continue
			}
			if walkDeviceRefs(e, from, into) {
				changed = true
			}
		}
	case []any:
		for _, e := range t {
			if walkDeviceRefs(e, from, into) {
				changed = true
			}
		}
	}
	return changed
}
