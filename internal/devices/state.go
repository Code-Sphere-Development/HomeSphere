package devices

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"smarthome/internal/events"
	"smarthome/internal/store"
)

func nullJSON(m json.RawMessage) any {
	if len(m) == 0 || bytes.Equal(bytes.TrimSpace(m), []byte("null")) {
		return nil
	}
	return string(m)
}

func parseTime(s sql.NullString) (*time.Time, error) {
	if !s.Valid {
		return nil, nil
	}
	t, err := store.ParseTime(s.String)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

type rowScanner interface{ Scan(...any) error }

// stateRaw holds the nullable state columns of one row (see stateCols).
type stateRaw struct {
	avail, rep, desired, repAt, desAt, reason sql.NullString
	unconfirmed                               sql.NullInt64
}

func (r *stateRaw) dest() []any {
	return []any{&r.avail, &r.rep, &r.repAt, &r.desired, &r.desAt, &r.unconfirmed, &r.reason}
}

func (r *stateRaw) state() (CapState, error) {
	s := CapState{Availability: AvailUnknown}
	if r.avail.Valid {
		s.Availability = Availability(r.avail.String)
	}
	if r.reason.Valid {
		s.AvailabilityReason = r.reason.String
	}
	if r.rep.Valid {
		s.Reported = json.RawMessage(r.rep.String)
	}
	if r.desired.Valid {
		s.Desired = json.RawMessage(r.desired.String)
		s.Pending = true
		s.Unconfirmed = r.unconfirmed.Int64 != 0
	}
	var err error
	if s.ReportedAt, err = parseTime(r.repAt); err != nil {
		return CapState{}, err
	}
	if s.DesiredAt, err = parseTime(r.desAt); err != nil {
		return CapState{}, err
	}
	return s, nil
}

func scanState(sc rowScanner) (CapState, error) {
	var raw stateRaw
	if err := sc.Scan(raw.dest()...); err != nil {
		return CapState{}, err
	}
	return raw.state()
}

const stateCols = `s.availability, s.reported, s.reported_at, s.desired, s.desired_at, s.desired_unconfirmed, s.availability_reason`

// State returns the state of a capability (unknown if none was reported yet).
func (r *Registry) State(ctx context.Context, capID string) (CapState, error) {
	s, err := scanState(r.db.QueryRowContext(ctx, `SELECT `+stateCols+`
		FROM capabilities c LEFT JOIN capability_state s ON s.capability_id = c.id WHERE c.id = ?`, capID))
	if errors.Is(err, sql.ErrNoRows) {
		return CapState{}, ErrNotFound
	}
	return s, err
}

// storedReason is the availability_reason column value: only unavailable
// capabilities carry a reason.
func storedReason(avail Availability, reason string) any {
	if avail == AvailAvailable {
		return nil
	}
	if reason = normalizeReason(reason); reason == "" {
		return nil
	}
	return reason
}

// maxReasonRunes bounds a plugin-supplied availability reason.
const maxReasonRunes = 200

// normalizeReason makes the untrusted reason safe to store and broadcast:
// invalid UTF-8 is dropped, control characters are removed, surrounding
// space is trimmed and the text is cut at maxReasonRunes.
func normalizeReason(s string) string {
	if len(s) > 4*maxReasonRunes+64 {
		s = s[:4*maxReasonRunes+64] // bound the work on oversized input
	}
	s = strings.ToValidUTF8(s, "")
	s = strings.Map(func(r rune) rune {
		// Cf: format characters such as bidi overrides, which could make
		// the shown text differ from what it is.
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > maxReasonRunes {
		s = string([]rune(s)[:maxReasonRunes])
	}
	return strings.TrimSpace(s)
}

// ApplyStateFromPlugin records a state report for the capability the plugin
// knows as extCapID. avail is stored separately from the value: an
// unavailable report with no value keeps the last reported value. reason
// says why a capability is unavailable; it is cleared when avail is
// available and otherwise replaced with every report. A report
// that satisfies the desired state clears it, as does any report once the
// command went unconfirmed. Publishes events.KindState for the capability
// and for every group whose derived state changed with it. For a capability
// of type event it also publishes events.KindDeviceEvent when the report
// carries a new seq.
//
// Every report is written and published, even one that changes nothing;
// plugin sessions use ApplyStatesFromPlugin, which skips those.
func (r *Registry) ApplyStateFromPlugin(ctx context.Context, pluginID, extCapID string, avail Availability, reason string, reported json.RawMessage, at time.Time) error {
	errs, err := r.applyStates(ctx, pluginID, []PluginStateUpdate{{ExternalCapabilityID: extCapID,
		Availability: avail, Reason: reason, Reported: reported, At: at}}, false)
	if err != nil {
		return err
	}
	return errs[0]
}

// PluginStateUpdate is one state report of a plugin, see
// ApplyStatesFromPlugin.
type PluginStateUpdate struct {
	ExternalCapabilityID string
	Availability         Availability
	Reason               string
	Reported             json.RawMessage // nil: no value (availability only)
	At                   time.Time
}

// LastSeenRefresh is how stale last_seen_at may get before a report that
// changes nothing writes it again (ApplyStatesFromPlugin). Readers of
// last_seen_at (health's stale check) see it at most this much behind.
const LastSeenRefresh = 60 * time.Second

// ApplyStatesFromPlugin records several state reports of a plugin in one
// transaction, in order, each as ApplyStateFromPlugin does, and publishes
// the same events after commit, in the same order. The result has one
// entry per update: nil, or why that report was rejected (ErrNotFound for
// an unknown capability, ErrInvalid); a rejected report does not stop the
// others. The returned error is a failure of the transaction: then nothing
// was written.
//
// Unlike ApplyStateFromPlugin, a report that changes nothing (same
// availability, reason and reported value, no desired state waiting for
// it, capability not unavailable) is not written and publishes nothing;
// only last_seen_at is refreshed, at most once per LastSeenRefresh. A
// chatty plugin repeating its values then costs reads, not writes.
func (r *Registry) ApplyStatesFromPlugin(ctx context.Context, pluginID string, updates []PluginStateUpdate) ([]error, error) {
	return r.applyStates(ctx, pluginID, updates, true)
}

// appliedState is what applying one report produced, published after commit.
type appliedState struct {
	states   []StateEvent // the capability's and its groups'; nil if nothing changed
	devEvent *DeviceEvent
}

func (r *Registry) applyStates(ctx context.Context, pluginID string, updates []PluginStateUpdate, skipNoop bool) ([]error, error) {
	errs := make([]error, len(updates))
	valid := make([]bool, len(updates))
	anyValid := false
	for i, u := range updates {
		switch u.Availability {
		case AvailAvailable, AvailUnavailable, AvailUnknown:
		default:
			errs[i] = fmt.Errorf("%w: availability %q", ErrInvalid, u.Availability)
			continue
		}
		if nullJSON(u.Reported) != nil && !json.Valid(u.Reported) {
			errs[i] = fmt.Errorf("%w: reported is not JSON", ErrInvalid)
			continue
		}
		valid[i], anyValid = true, true
	}
	if !anyValid {
		return errs, nil
	}
	applied := make([]appliedState, len(updates))
	err := r.db.Tx(ctx, func(tx *sql.Tx) error {
		// The transaction may run again: start from scratch.
		clear(applied)
		for i, u := range updates {
			if !valid[i] {
				continue
			}
			errs[i] = nil
			a, err := applyStateTx(ctx, tx, pluginID, u, skipNoop)
			if errors.Is(err, ErrNotFound) {
				errs[i] = err
				continue
			}
			if err != nil {
				return err
			}
			applied[i] = a
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	r.publishApplied(applied)
	return errs, nil
}

// publishApplied publishes the events of applied reports in order, each
// report's state events before its device event; events of disabled
// devices stay silent (stored, but no automations, history or live updates).
func (r *Registry) publishApplied(applied []appliedState) {
	if r.bus == nil {
		return
	}
	var all []StateEvent
	for _, a := range applied {
		all = append(all, a.states...)
	}
	if len(all) == 0 {
		return
	}
	off := r.disabledDevices(all...)
	for _, a := range applied {
		for _, ev := range a.states {
			if !off[ev.DeviceID] {
				r.bus.Publish(events.Event{Kind: events.KindState, Payload: ev})
			}
		}
		if a.devEvent != nil && !off[a.devEvent.DeviceID] {
			r.bus.Publish(events.Event{Kind: events.KindDeviceEvent, Payload: *a.devEvent, At: a.devEvent.At})
		}
	}
}

// applyStateTx applies one validated report inside tx (see
// ApplyStatesFromPlugin); ErrNotFound for an unknown capability.
func applyStateTx(ctx context.Context, tx *sql.Tx, pluginID string, u PluginStateUpdate, skipNoop bool) (appliedState, error) {
	var (
		ev                          StateEvent
		capType                     CapType
		hasRow                      bool
		curAvail, curReason, curRep sql.NullString
		curDesired, curSeen         sql.NullString
	)
	at, reported, avail := u.At, u.Reported, u.Availability
	rep := nullJSON(reported)
	err := tx.QueryRowContext(ctx, `SELECT c.id, c.device_id, c.type, s.capability_id IS NOT NULL,
		s.availability, s.availability_reason, s.reported, s.desired, s.last_seen_at
		FROM capability_sources cs
		JOIN capabilities c ON c.id = cs.capability_id
		LEFT JOIN capability_state s ON s.capability_id = c.id
		WHERE cs.plugin_id = ? AND cs.external_capability_id = ?`, pluginID, u.ExternalCapabilityID).Scan(
		&ev.CapabilityID, &ev.DeviceID, &capType, &hasRow, &curAvail, &curReason, &curRep, &curDesired, &curSeen)
	if errors.Is(err, sql.ErrNoRows) {
		return appliedState{}, ErrNotFound
	}
	if err != nil {
		return appliedState{}, err
	}
	reason := storedReason(avail, u.Reason)
	if skipNoop && hasRow && unchangedReport(avail, reason, rep, curAvail, curReason, curRep, curDesired) {
		if refreshLastSeen(curSeen, at) {
			if _, err := tx.ExecContext(ctx, `UPDATE capability_state SET last_seen_at = ? WHERE capability_id = ?`,
				ts(at), ev.CapabilityID); err != nil {
				return appliedState{}, err
			}
		}
		return appliedState{}, nil
	}
	if !hasRow {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO capability_state (capability_id) VALUES (?)`, ev.CapabilityID); err != nil {
			return appliedState{}, err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE capability_state SET availability = ?, last_seen_at = ?,
		availability_since = CASE WHEN availability <> ? OR availability_since IS NULL THEN ? ELSE availability_since END,
		availability_reason = ?
		WHERE capability_id = ?`, string(avail), ts(at), string(avail), ts(at), reason, ev.CapabilityID); err != nil {
		return appliedState{}, err
	}
	var devEvent *DeviceEvent
	if rep != nil {
		if capType == CapEvent {
			if devEvent, err = newDeviceEventTx(ctx, tx, ev, reported, at); err != nil {
				return appliedState{}, err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE capability_state SET reported = ?, reported_at = ? WHERE capability_id = ?`,
			rep, ts(at), ev.CapabilityID); err != nil {
			return appliedState{}, err
		}
		var (
			desired     sql.NullString
			unconfirmed bool
		)
		if err := tx.QueryRowContext(ctx, `SELECT desired, desired_unconfirmed FROM capability_state WHERE capability_id = ?`,
			ev.CapabilityID).Scan(&desired, &unconfirmed); err != nil {
			return appliedState{}, err
		}
		if desired.Valid && (unconfirmed || reportedSatisfiesDesired(json.RawMessage(desired.String), reported)) {
			if _, err := tx.ExecContext(ctx, `UPDATE capability_state SET desired = NULL, desired_at = NULL, desired_unconfirmed = 0
				WHERE capability_id = ?`, ev.CapabilityID); err != nil {
				return appliedState{}, err
			}
		}
	}
	ev.State, err = scanState(tx.QueryRowContext(ctx, `SELECT `+stateCols+` FROM capability_state s WHERE s.capability_id = ?`, ev.CapabilityID))
	if err != nil {
		return appliedState{}, err
	}
	groupEvents, err := propagateGroupStateTx(ctx, tx, ev.CapabilityID, at)
	if err != nil {
		return appliedState{}, err
	}
	return appliedState{states: append([]StateEvent{ev}, groupEvents...), devEvent: devEvent}, nil
}

// unchangedReport reports whether a report would change nothing but
// last_seen_at: same availability and stored reason, no value or the same
// value (byte for byte), and no desired state (a report may confirm or
// clear it). Unavailable never counts as unchanged: a new session must see
// the plugin's own unavailable reports in last_seen_at (see
// ResetStalePluginUnavailable).
func unchangedReport(avail Availability, reason, rep any, curAvail, curReason, curRep, curDesired sql.NullString) bool {
	if !curAvail.Valid || Availability(curAvail.String) != avail || avail == AvailUnavailable || curDesired.Valid {
		return false
	}
	r, hasReason := reason.(string)
	if hasReason != curReason.Valid || r != curReason.String {
		return false
	}
	if rep == nil {
		return true
	}
	v, _ := rep.(string)
	return curRep.Valid && curRep.String == v
}

// refreshLastSeen reports whether last_seen_at (stored) is to be written
// with at: if it is missing, unreadable or LastSeenRefresh older than at.
func refreshLastSeen(stored sql.NullString, at time.Time) bool {
	if !stored.Valid {
		return true
	}
	t, err := store.ParseTime(stored.String)
	return err != nil || at.Sub(t) >= LastSeenRefresh
}

// newDeviceEventTx returns the DeviceEvent a report of an event capability
// stands for, or nil if it carries none: the report needs an "event" string
// and an integer "seq" that differs from the stored one (the first report
// counts). Must run before the report replaces the stored state.
func newDeviceEventTx(ctx context.Context, tx *sql.Tx, ev StateEvent, reported json.RawMessage, at time.Time) (*DeviceEvent, error) {
	var rep struct {
		Event *string      `json:"event"`
		Seq   *json.Number `json:"seq"`
	}
	if json.Unmarshal(reported, &rep) != nil || rep.Event == nil || *rep.Event == "" || rep.Seq == nil {
		return nil, nil
	}
	seq, err := rep.Seq.Int64()
	if err != nil {
		return nil, nil
	}
	var prev sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT CAST(json_extract(reported, '$.seq') AS INTEGER)
		FROM capability_state WHERE capability_id = ?`, ev.CapabilityID).Scan(&prev); err != nil {
		return nil, err
	}
	if prev.Valid && prev.Int64 == seq {
		return nil, nil
	}
	return &DeviceEvent{CapabilityID: ev.CapabilityID, DeviceID: ev.DeviceID, Event: *rep.Event, Seq: seq, At: at}, nil
}

// MarkPluginUnavailable marks every capability the plugin provides as
// unavailable (reported values stay), e.g. when the plugin disconnected.
func (r *Registry) MarkPluginUnavailable(ctx context.Context, pluginID string, at time.Time) error {
	return r.SetPluginAvailability(ctx, pluginID, AvailUnavailable, at)
}

// SetPluginAvailability sets the availability of every capability the
// plugin provides, in one transaction; reported values stay. Capabilities
// already at avail are left alone, so repeating the call costs nothing and
// publishes nothing. last_seen_at is not touched: this is the core's view,
// nothing was heard from the plugin. events.KindState is published after
// commit for each changed capability and each group whose derived state
// changed with them.
func (r *Registry) SetPluginAvailability(ctx context.Context, pluginID string, avail Availability, at time.Time) error {
	return r.setPluginAvailability(ctx, pluginID, avail, at, nil)
}

// ResetStalePluginUnavailable sets the capabilities of the plugin that are
// unavailable and not heard from since the given time back to unknown. This
// is for a new plugin session (since = its start): the core marked them
// unavailable when the previous session ended, so the plugin's next reports
// take over. A capability the plugin reported on in the new session
// (last_seen_at is set by every report, never by the core) stays as it is,
// so an unavailable the plugin reported itself is not overridden.
func (r *Registry) ResetStalePluginUnavailable(ctx context.Context, pluginID string, since, at time.Time) error {
	return r.setPluginAvailability(ctx, pluginID, AvailUnknown, at, &since)
}

// setPluginAvailability implements SetPluginAvailability; with staleBefore
// only capabilities that are unavailable and not reported on since then
// change.
func (r *Registry) setPluginAvailability(ctx context.Context, pluginID string, avail Availability, at time.Time, staleBefore *time.Time) error {
	var selCond, updCond string
	var condArgs []any
	if staleBefore != nil {
		selCond = ` AND s.availability = 'unavailable' AND (s.last_seen_at IS NULL OR s.last_seen_at < ?)`
		updCond = ` AND availability = 'unavailable' AND (last_seen_at IS NULL OR last_seen_at < ?)`
		condArgs = []any{ts(*staleBefore)}
	}
	switch avail {
	case AvailAvailable, AvailUnavailable, AvailUnknown:
	default:
		return fmt.Errorf("%w: availability %q", ErrInvalid, avail)
	}
	var evs []StateEvent
	groups := map[string]int{} // group capability ID -> index in evs
	err := r.db.Tx(ctx, func(tx *sql.Tx) error {
		evs = nil
		clear(groups)
		rows, err := tx.QueryContext(ctx, `SELECT c.id, c.device_id FROM capability_sources cs
			JOIN capabilities c ON c.id = cs.capability_id
			LEFT JOIN capability_state s ON s.capability_id = c.id
			WHERE cs.plugin_id = ? AND COALESCE(s.availability, 'unknown') <> ?`+selCond+`
			ORDER BY c.id`, append([]any{pluginID, string(avail)}, condArgs...)...)
		if err != nil {
			return err
		}
		var changed []StateEvent
		for rows.Next() {
			var ev StateEvent
			if err := rows.Scan(&ev.CapabilityID, &ev.DeviceID); err != nil {
				rows.Close()
				return err
			}
			changed = append(changed, ev)
		}
		if err := closeRows(rows); err != nil {
			return err
		}
		if len(changed) == 0 {
			return nil
		}
		// Set-based: a bridge plugin may provide thousands of capabilities.
		const ofPlugin = `SELECT capability_id FROM capability_sources WHERE plugin_id = ?`
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO capability_state (capability_id) `+ofPlugin, pluginID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE capability_state SET availability = ?, availability_since = ?, availability_reason = NULL
			WHERE availability <> ?`+updCond+` AND capability_id IN (`+ofPlugin+`)`,
			append(append([]any{string(avail), ts(at), string(avail)}, condArgs...), pluginID)...); err != nil {
			return err
		}
		states := map[string]CapState{}
		rows, err = tx.QueryContext(ctx, `SELECT s.capability_id, `+stateCols+` FROM capability_state s
			WHERE s.capability_id IN (`+ofPlugin+`)`, pluginID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var (
				id  string
				raw stateRaw
			)
			if err := rows.Scan(append([]any{&id}, raw.dest()...)...); err != nil {
				rows.Close()
				return err
			}
			if states[id], err = raw.state(); err != nil {
				rows.Close()
				return err
			}
		}
		if err := closeRows(rows); err != nil {
			return err
		}
		members := map[string]bool{}
		rows, err = tx.QueryContext(ctx, `SELECT DISTINCT member_capability_id FROM group_members
			WHERE member_capability_id IN (`+ofPlugin+`)`, pluginID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			members[id] = true
		}
		if err := closeRows(rows); err != nil {
			return err
		}
		for _, ev := range changed {
			ev.State = states[ev.CapabilityID]
			evs = append(evs, ev)
		}
		for _, ev := range changed {
			if !members[ev.CapabilityID] {
				continue
			}
			gevs, err := propagateGroupStateTx(ctx, tx, ev.CapabilityID, at)
			if err != nil {
				return err
			}
			for _, g := range gevs { // a group shared by several capabilities: last state wins
				if i, ok := groups[g.CapabilityID]; ok {
					evs[i] = g
					continue
				}
				groups[g.CapabilityID] = len(evs)
				evs = append(evs, g)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	r.publishStates(evs)
	return nil
}

// SourcePlugins returns the IDs of all plugins that provide capabilities,
// sorted.
func (r *Registry) SourcePlugins(ctx context.Context) ([]string, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT DISTINCT plugin_id FROM capability_sources ORDER BY plugin_id`)
	if err != nil {
		return nil, err
	}
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, id)
	}
	return out, closeRows(rows)
}

func (r *Registry) publishStates(evs []StateEvent) {
	if r.bus == nil || len(evs) == 0 {
		return
	}
	off := r.disabledDevices(evs...)
	for _, ev := range evs {
		if off[ev.DeviceID] {
			continue // stored, but silent: no automations, history or live updates
		}
		r.bus.Publish(events.Event{Kind: events.KindState, Payload: ev})
	}
}

// disabledDevices returns the disabled devices among those the events
// belong to. A failed read counts as none disabled (the event goes out).
func (r *Registry) disabledDevices(evs ...StateEvent) map[string]bool {
	ids := make([]string, 0, len(evs))
	seen := map[string]bool{}
	for _, ev := range evs {
		if !seen[ev.DeviceID] {
			seen[ev.DeviceID] = true
			ids = append(ids, ev.DeviceID)
		}
	}
	return r.disabledAmong(ids)
}

func (r *Registry) disabledAmong(ids []string) map[string]bool {
	out := map[string]bool{}
	for start := 0; start < len(ids); start += stateBatch {
		batch := ids[start:min(start+stateBatch, len(ids))]
		args := make([]any, len(batch))
		for i, id := range batch {
			args[i] = id
		}
		rows, err := r.db.QueryContext(context.Background(), `SELECT id FROM devices WHERE disabled = 1 AND id IN (?`+
			strings.Repeat(",?", len(batch)-1)+`)`, args...)
		if err != nil {
			slog.Warn("devices: disabled lookup failed", "err", err)
			return out
		}
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				out[id] = true
			}
		}
		rows.Close()
	}
	return out
}

// setDesired records a desired state set at the given time and returns the
// stored desired_at, which identifies this desired state (see Execute).
func (r *Registry) setDesired(ctx context.Context, capID string, desired json.RawMessage, at time.Time) (string, error) {
	d := nullJSON(desired)
	if d == nil || !json.Valid(desired) {
		return "", fmt.Errorf("%w: desired must be non-null JSON", ErrInvalid)
	}
	at0 := ts(at)
	_, err := r.db.ExecContext(ctx, `INSERT INTO capability_state (capability_id, desired, desired_at) VALUES (?,?,?)
		ON CONFLICT(capability_id) DO UPDATE SET desired = excluded.desired, desired_at = excluded.desired_at,
		desired_unconfirmed = 0`, capID, d, at0)
	return at0, err
}

// reportedSatisfiesDesired reports whether reported fulfils desired. For JSON
// objects every key of desired must be present in reported with an equal value
// (numbers compare numerically; extra keys in reported are ignored). Other
// values must be equal.
func reportedSatisfiesDesired(desired, reported json.RawMessage) bool {
	var d, r any
	if json.Unmarshal(desired, &d) != nil || json.Unmarshal(reported, &r) != nil {
		return false
	}
	dm, ok := d.(map[string]any)
	if !ok {
		return reflect.DeepEqual(d, r)
	}
	rm, ok := r.(map[string]any)
	if !ok {
		return false
	}
	for k, dv := range dm {
		rv, present := rm[k]
		if !present || !reflect.DeepEqual(dv, rv) {
			return false
		}
	}
	return true
}
