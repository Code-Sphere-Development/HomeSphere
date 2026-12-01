// Package audit is the audit log: who did what to which target, with which
// result. Entries are written by the command path (devices.Registry.Execute)
// and by the API layer for administrative changes; the actor's display name
// is resolved by the caller and stored as it was at the time.
package audit

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"smarthome/internal/ids"
	"smarthome/internal/policy"
	"smarthome/internal/settings"
	"smarthome/internal/store"
)

// Settings keys for retention, in days.
const (
	SettingRetentionSecurityDays = "audit_retention_security_days"
	SettingRetentionDays         = "audit_retention_days"

	defaultRetentionSecurityDays = 365
	defaultRetentionDays         = 90
)

// RegisterSettings declares the audit settings with their defaults.
func RegisterSettings(s *settings.Service) {
	s.Register(SettingRetentionSecurityDays, defaultRetentionSecurityDays, settings.Positive)
	s.Register(SettingRetentionDays, defaultRetentionDays, settings.Positive)
}

// ActionCommand is the action of a device command entry.
const ActionCommand = "command"

// Result of an administrative change recorded through AdminEntry.
const ResultOK = "ok"

// Actor is who performed an action. ID is the user ID (for tokens the
// token's user, TokenID the token); empty for the system.
type Actor struct {
	Kind, ID, TokenID, Name string
}

// ActorOf converts a policy actor; name is the display name resolved by the
// caller.
func ActorOf(a policy.Actor, name string) Actor {
	out := Actor{ID: a.UserID, Name: name}
	switch a.Kind {
	case policy.ActorUser:
		out.Kind = "user"
	case policy.ActorToken:
		out.Kind, out.TokenID = "token", a.TokenID
	case policy.ActorSystem:
		out.Kind, out.ID = "system", ""
	default:
		out.Kind = "unknown"
	}
	return out
}

// Entry is one audit log record. Details is any JSON-encodable value when
// recording; entries read back carry it as json.RawMessage. A zero TS is set
// to the current time by Record.
type Entry struct {
	ID                               string
	TS                               time.Time
	ActorKind, ActorID, ActorName    string
	Action                           string
	TargetKind, TargetID, TargetName string
	Details                          any
	Result                           string
	SecurityRelevant                 bool
}

func withToken(a Actor, details map[string]any) map[string]any {
	if a.TokenID != "" {
		details["token_id"] = a.TokenID
	}
	return details
}

// CommandEntry builds the entry for a device command on a capability.
// result is "ok" or the reason it failed (see devices.Result*).
func CommandEntry(a Actor, capabilityID, capabilityName, command string, args map[string]any, result string, securityRelevant bool) Entry {
	d := map[string]any{"command": command}
	if len(args) > 0 {
		d["args"] = args
	}
	return Entry{
		ActorKind: a.Kind, ActorID: a.ID, ActorName: a.Name,
		Action:     ActionCommand,
		TargetKind: "capability", TargetID: capabilityID, TargetName: capabilityName,
		Details: withToken(a, d), Result: result, SecurityRelevant: securityRelevant,
	}
}

// ActionCameraStream is the action of a camera live view entry.
const ActionCameraStream = "camera.stream"

// CameraStreamEntry builds the entry for the start of a camera live view
// (cameras are security relevant: who watched which camera when).
func CameraStreamEntry(a Actor, capabilityID, capabilityName string) Entry {
	return Entry{
		ActorKind: a.Kind, ActorID: a.ID, ActorName: a.Name,
		Action:     ActionCameraStream,
		TargetKind: "capability", TargetID: capabilityID, TargetName: capabilityName,
		Details: withToken(a, map[string]any{}), Result: ResultOK, SecurityRelevant: true,
	}
}

// AdminEntry builds the entry for an administrative change (users, roles,
// grants, device patches, merges, tokens, invitations, plugin
// configuration). action names it, e.g. "user.update"; details describes the
// change and is stored under "change". Administrative changes are security
// relevant: they decide who may do what.
func AdminEntry(a Actor, action, targetKind, targetID, targetName string, details any) Entry {
	d := map[string]any{}
	if details != nil {
		d["change"] = details
	}
	return Entry{
		ActorKind: a.Kind, ActorID: a.ID, ActorName: a.Name,
		Action:     action,
		TargetKind: targetKind, TargetID: targetID, TargetName: targetName,
		Details: withToken(a, d), Result: ResultOK, SecurityRelevant: true,
	}
}

// Log reads and writes the audit log.
type Log struct {
	db       *store.DB
	settings *settings.Service
	now      func() time.Time
}

// New creates the log. Without UseSettings, Prune uses the default
// retention (365 days for security relevant entries, 90 otherwise).
func New(db *store.DB) *Log { return &Log{db: db, now: time.Now} }

// UseSettings makes Prune read the retention from s (see RegisterSettings).
func (l *Log) UseSettings(s *settings.Service) { l.settings = s }

// Record writes an entry.
func (l *Log) Record(ctx context.Context, e Entry) error {
	if e.Action == "" || e.ActorKind == "" {
		return errors.New("audit: action and actor kind required")
	}
	details := "{}"
	if e.Details != nil {
		b, err := json.Marshal(e.Details)
		if err != nil {
			return fmt.Errorf("audit: encode details: %w", err)
		}
		details = string(b)
	}
	if e.TS.IsZero() {
		e.TS = l.now()
	}
	if e.ID == "" {
		e.ID = ids.New()
	}
	sec := 0
	if e.SecurityRelevant {
		sec = 1
	}
	_, err := l.db.ExecContext(ctx, `INSERT INTO audit_log (id, ts, actor_kind, actor_id, actor_name, action,
		target_kind, target_id, target_name, details, result, security_relevant) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		e.ID, store.FormatTime(e.TS), e.ActorKind, e.ActorID, e.ActorName, e.Action,
		e.TargetKind, e.TargetID, e.TargetName, details, e.Result, sec)
	return err
}

// Filter selects entries. Zero fields do not filter. From is inclusive, To
// exclusive. Limit defaults to 100 and is capped at 1000. Cursor is the next
// value of a previous List call.
type Filter struct {
	ActorID, TargetID string
	From, To          time.Time
	SecurityOnly      bool
	Limit             int
	Cursor            string
}

// ErrInvalidCursor is returned by List for a cursor it did not hand out.
var ErrInvalidCursor = errors.New("audit: invalid cursor")

func encodeCursor(ts, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(ts + "|" + id))
}

func decodeCursor(c string) (string, string, error) {
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err == nil {
		if ts, id, ok := strings.Cut(string(b), "|"); ok && ts != "" && id != "" {
			return ts, id, nil
		}
	}
	return "", "", ErrInvalidCursor
}

// List returns entries newest first (ts, then id, descending). next is the
// cursor for the following page, empty on the last page.
func (l *Log) List(ctx context.Context, f Filter) ([]Entry, string, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 1000 {
		limit = 1000
	}
	var conds []string
	var args []any
	add := func(cond string, a ...any) { conds = append(conds, cond); args = append(args, a...) }
	if f.ActorID != "" {
		add(`actor_id = ?`, f.ActorID)
	}
	if f.TargetID != "" {
		add(`target_id = ?`, f.TargetID)
	}
	if !f.From.IsZero() {
		add(`ts >= ?`, store.FormatTime(f.From))
	}
	if !f.To.IsZero() {
		add(`ts < ?`, store.FormatTime(f.To))
	}
	if f.SecurityOnly {
		add(`security_relevant = 1`)
	}
	if f.Cursor != "" {
		ts, id, err := decodeCursor(f.Cursor)
		if err != nil {
			return nil, "", err
		}
		add(`(ts < ? OR (ts = ? AND id < ?))`, ts, ts, id)
	}
	where := ""
	if len(conds) > 0 {
		where = "WHERE " + strings.Join(conds, " AND ")
	}
	rows, err := l.db.QueryContext(ctx, `SELECT id, ts, actor_kind, actor_id, actor_name, action, target_kind,
		target_id, target_name, details, result, security_relevant FROM audit_log `+where+`
		ORDER BY ts DESC, id DESC LIMIT ?`, append(args, limit+1)...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var out []Entry
	for rows.Next() {
		var (
			e           Entry
			ts, details string
			sec         int
		)
		if err := rows.Scan(&e.ID, &ts, &e.ActorKind, &e.ActorID, &e.ActorName, &e.Action, &e.TargetKind,
			&e.TargetID, &e.TargetName, &details, &e.Result, &sec); err != nil {
			return nil, "", err
		}
		if e.TS, err = store.ParseTime(ts); err != nil {
			return nil, "", fmt.Errorf("audit: entry %s: bad ts: %w", e.ID, err)
		}
		e.Details, e.SecurityRelevant = json.RawMessage(details), sec != 0
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		last := out[limit-1]
		next = encodeCursor(store.FormatTime(last.TS), last.ID)
	}
	return out, next, nil
}

// CountActions counts the entries with one of the given actions at or
// after since (health check many_failed_logins).
func (l *Log) CountActions(ctx context.Context, actions []string, since time.Time) (int, error) {
	if len(actions) == 0 {
		return 0, nil
	}
	args := []any{store.FormatTime(since)}
	for _, a := range actions {
		args = append(args, a)
	}
	var n int
	err := l.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_log WHERE ts >= ?
		AND action IN (?`+strings.Repeat(",?", len(actions)-1)+`)`, args...).Scan(&n)
	return n, err
}

// CountCommandsOK counts, per capability, the device commands sent
// successfully (result "ok") at or after since; capabilities without any
// are left out (health: failure rate of unresponsive devices).
func (l *Log) CountCommandsOK(ctx context.Context, capIDs []string, since time.Time) (map[string]int, error) {
	out := map[string]int{}
	const batch = 500
	for start := 0; start < len(capIDs); start += batch {
		chunk := capIDs[start:min(start+batch, len(capIDs))]
		args := []any{ActionCommand, ResultOK, store.FormatTime(since)}
		for _, id := range chunk {
			args = append(args, id)
		}
		rows, err := l.db.QueryContext(ctx, `SELECT target_id, COUNT(*) FROM audit_log
			WHERE action = ? AND result = ? AND ts >= ? AND target_kind = 'capability'
			AND target_id IN (?`+strings.Repeat(",?", len(chunk)-1)+`) GROUP BY target_id`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			var n int
			if err := rows.Scan(&id, &n); err != nil {
				rows.Close()
				return nil, err
			}
			out[id] = n
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (l *Log) retention(ctx context.Context, key string, def int) (int, error) {
	if l.settings == nil {
		return def, nil
	}
	d, err := l.settings.GetInt(ctx, key)
	if err != nil {
		return 0, err
	}
	if d < 1 { // a misconfiguration must not wipe the log
		d = 1
	}
	return d, nil
}

// Prune deletes entries older than the retention relative to now: security
// relevant ones after audit_retention_security_days, others after
// audit_retention_days. It returns the number of deleted entries.
func (l *Log) Prune(ctx context.Context, now time.Time) (int, error) {
	secDays, err := l.retention(ctx, SettingRetentionSecurityDays, defaultRetentionSecurityDays)
	if err != nil {
		return 0, err
	}
	days, err := l.retention(ctx, SettingRetentionDays, defaultRetentionDays)
	if err != nil {
		return 0, err
	}
	cutoff := func(d int) string { return store.FormatTime(now.Add(-time.Duration(d) * 24 * time.Hour)) }
	total := 0
	err = l.db.Tx(ctx, func(tx *sql.Tx) error {
		total = 0 // the transaction may run again
		for _, q := range []struct {
			sec  int
			days int
		}{{1, secDays}, {0, days}} {
			res, err := tx.ExecContext(ctx, `DELETE FROM audit_log WHERE security_relevant = ? AND ts < ?`, q.sec, cutoff(q.days))
			if err != nil {
				return err
			}
			n, _ := res.RowsAffected()
			total += int(n)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return total, nil
}
