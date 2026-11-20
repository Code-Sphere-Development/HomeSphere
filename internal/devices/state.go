package devices

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"

	"smarthome/internal/events"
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
	t, err := time.Parse(time.RFC3339Nano, s.String)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

type rowScanner interface{ Scan(...any) error }

// stateRaw holds the nullable state columns of one row (see stateCols).
type stateRaw struct{ avail, rep, desired, repAt, desAt sql.NullString }

func (r *stateRaw) dest() []any {
	return []any{&r.avail, &r.rep, &r.repAt, &r.desired, &r.desAt}
}

func (r *stateRaw) state() (CapState, error) {
	s := CapState{Availability: AvailUnknown}
	if r.avail.Valid {
		s.Availability = Availability(r.avail.String)
	}
	if r.rep.Valid {
		s.Reported = json.RawMessage(r.rep.String)
	}
	if r.desired.Valid {
		s.Desired = json.RawMessage(r.desired.String)
		s.Pending = true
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

const stateCols = `s.availability, s.reported, s.reported_at, s.desired, s.desired_at`

// State returns the state of a capability (unknown if none was reported yet).
func (r *Registry) State(ctx context.Context, capID string) (CapState, error) {
	s, err := scanState(r.db.QueryRowContext(ctx, `SELECT `+stateCols+`
		FROM capabilities c LEFT JOIN capability_state s ON s.capability_id = c.id WHERE c.id = ?`, capID))
	if errors.Is(err, sql.ErrNoRows) {
		return CapState{}, ErrNotFound
	}
	return s, err
}

// ApplyStateFromPlugin records a state report for the capability the plugin
// knows as extCapID. avail is stored separately from the value: an
// unavailable report with no value keeps the last reported value. A report
// that satisfies the desired state clears it. Publishes events.KindState.
func (r *Registry) ApplyStateFromPlugin(ctx context.Context, pluginID, extCapID string, avail Availability, reported json.RawMessage, at time.Time) error {
	switch avail {
	case AvailAvailable, AvailUnavailable, AvailUnknown:
	default:
		return fmt.Errorf("%w: availability %q", ErrInvalid, avail)
	}
	rep := nullJSON(reported)
	if rep != nil && !json.Valid(reported) {
		return fmt.Errorf("%w: reported is not JSON", ErrInvalid)
	}
	var ev StateEvent
	err := r.db.Tx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `SELECT c.id, c.device_id FROM capability_sources cs
			JOIN capabilities c ON c.id = cs.capability_id
			WHERE cs.plugin_id = ? AND cs.external_capability_id = ?`, pluginID, extCapID).Scan(&ev.CapabilityID, &ev.DeviceID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO capability_state (capability_id) VALUES (?)`, ev.CapabilityID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE capability_state SET availability = ?, last_seen_at = ? WHERE capability_id = ?`,
			string(avail), ts(at), ev.CapabilityID); err != nil {
			return err
		}
		if rep != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE capability_state SET reported = ?, reported_at = ? WHERE capability_id = ?`,
				rep, ts(at), ev.CapabilityID); err != nil {
				return err
			}
			var desired sql.NullString
			if err := tx.QueryRowContext(ctx, `SELECT desired FROM capability_state WHERE capability_id = ?`, ev.CapabilityID).Scan(&desired); err != nil {
				return err
			}
			if desired.Valid && reportedSatisfiesDesired(json.RawMessage(desired.String), reported) {
				if _, err := tx.ExecContext(ctx, `UPDATE capability_state SET desired = NULL, desired_at = NULL WHERE capability_id = ?`, ev.CapabilityID); err != nil {
					return err
				}
			}
		}
		ev.State, err = scanState(tx.QueryRowContext(ctx, `SELECT `+stateCols+` FROM capability_state s WHERE s.capability_id = ?`, ev.CapabilityID))
		return err
	})
	if err != nil {
		return err
	}
	if r.bus != nil {
		r.bus.Publish(events.Event{Kind: events.KindState, Payload: ev})
	}
	return nil
}

// setDesired records a desired state. Command execution (Task 7) will use it.
func (r *Registry) setDesired(ctx context.Context, capID string, desired json.RawMessage) error {
	d := nullJSON(desired)
	if d == nil || !json.Valid(desired) {
		return fmt.Errorf("%w: desired must be non-null JSON", ErrInvalid)
	}
	_, err := r.db.ExecContext(ctx, `INSERT INTO capability_state (capability_id, desired, desired_at) VALUES (?,?,?)
		ON CONFLICT(capability_id) DO UPDATE SET desired = excluded.desired, desired_at = excluded.desired_at`,
		capID, d, ts(time.Now()))
	return err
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
