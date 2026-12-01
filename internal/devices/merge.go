package devices

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"smarthome/internal/ids"
	"smarthome/internal/policy"
	"smarthome/internal/store"
)

// SuggestionStatus is the state of a merge suggestion.
type SuggestionStatus string

// Suggestion states.
const (
	SuggestionOpen     SuggestionStatus = "open"
	SuggestionAccepted SuggestionStatus = "accepted"
	SuggestionRejected SuggestionStatus = "rejected"
)

// Suggestion proposes merging two devices that share a weak identifier.
// Reason lists the shared identifier kinds, comma-separated.
type Suggestion struct {
	ID, DeviceA, DeviceB, Reason string
	Status                       SuggestionStatus
	CreatedAt                    time.Time
}

// ReducedAccess is a user who has less access to a moved capability after a
// merge than before (see policy.PreserveOnMoveTx).
type ReducedAccess = policy.ReducedAccess

// MergeResult reports the outcome of a merge. ReducedAccess lists the users
// whose previous rights could not be reproduced without granting more; the
// administrator should review them.
type MergeResult struct {
	ReducedAccess []ReducedAccess
}

// MergeHook is told about a merge after it was committed.
type MergeHook func(ctx context.Context, fromID, intoID string) error

// OnDeviceMerged registers fn to run after every committed merge (for
// example to repoint dashboard references). Errors are logged, not returned.
func (r *Registry) OnDeviceMerged(fn MergeHook) {
	r.hookMu.Lock()
	defer r.hookMu.Unlock()
	r.mergeHooks = append(r.mergeHooks, fn)
}

func (r *Registry) runMergeHooks(ctx context.Context, fromID, intoID string) {
	r.hookMu.Lock()
	hooks := append([]MergeHook(nil), r.mergeHooks...)
	r.hookMu.Unlock()
	for _, h := range hooks {
		if err := h(ctx, fromID, intoID); err != nil {
			slog.Error("devices: merge hook failed", "from", fromID, "into", intoID, "err", err)
		}
	}
}

// MergeDevices moves all capabilities and plugin devices of fromID to intoID
// and deletes fromID, in one transaction. Moved capabilities are pinned to
// intoID by manual assignments so re-imports keep them there. Effective
// rights stay exactly as they were: grants that reached a moved capability
// through fromID or its area are rewritten into capability grants (see
// policy.Store.PreserveOnMoveTx), then the grants on fromID are deleted.
// Where the old rights cannot be reproduced without granting anyone more,
// access is reduced instead; those users are returned and logged.
func (r *Registry) MergeDevices(ctx context.Context, intoID, fromID string) (MergeResult, error) {
	eff := newEffects()
	if err := r.txFx(ctx, eff, func(tx *sql.Tx) error {
		return r.mergeTx(ctx, tx, intoID, fromID, eff)
	}); err != nil {
		return MergeResult{}, err
	}
	r.publish(eff)
	logReduced("merge", eff.reduced)
	r.runMergeHooks(ctx, fromID, intoID)
	return MergeResult{ReducedAccess: eff.reduced}, nil
}

// logReduced records reduced access after a committed move.
func logReduced(op string, reduced []ReducedAccess) {
	for _, ra := range reduced {
		slog.Warn("devices: access reduced by "+op, "user", ra.UserID, "capability", ra.CapabilityID,
			"before", int(ra.Before), "after", int(ra.After))
	}
}

type devPlace struct {
	id, areaID string
	group      bool
}

func loadPlace(ctx context.Context, tx *sql.Tx, deviceID string) (devPlace, error) {
	p := devPlace{id: deviceID}
	err := tx.QueryRowContext(ctx, `SELECT COALESCE(area_id, ''), is_group FROM devices WHERE id = ?`, deviceID).Scan(&p.areaID, &p.group)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

// errGroupNotMovable is returned when merge, assign or split would put plugin
// capabilities into a group or take the group capability out of it.
var errGroupNotMovable = fmt.Errorf("%w: groups cannot be merged, assigned or split", ErrInvalid)

func (r *Registry) mergeTx(ctx context.Context, tx *sql.Tx, intoID, fromID string, eff *effects) error {
	if intoID == fromID {
		return fmt.Errorf("%w: cannot merge a device into itself", ErrInvalid)
	}
	into, err := loadPlace(ctx, tx, intoID)
	if err != nil {
		return err
	}
	from, err := loadPlace(ctx, tx, fromID)
	if err != nil {
		return err
	}
	if into.group || from.group {
		return errGroupNotMovable
	}
	capIDs, err := queryStrings(ctx, tx, `SELECT id FROM capabilities WHERE device_id = ? ORDER BY position, id`, fromID)
	if err != nil {
		return err
	}
	if err := r.moveCapabilitiesTx(ctx, tx, capIDs, from, into, eff); err != nil {
		return err
	}
	for _, q := range []string{
		`UPDATE manual_assignments SET device_id = ? WHERE device_id = ?`,
		`UPDATE plugin_devices SET device_id = ? WHERE device_id = ?`,
	} {
		if _, err := tx.ExecContext(ctx, q, intoID, fromID); err != nil {
			return err
		}
	}
	n, err := r.deleteDeviceTx(ctx, tx, fromID) // only device grants are left on it
	if err != nil {
		return err
	}
	eff.grants += n
	eff.device(fromID)
	eff.device(intoID)
	return syncGroupsTx(ctx, tx, eff)
}

// moveCapabilitiesTx moves capabilities from one device to another
// (appended in their order), keeping effective rights and pinning them to
// the target with manual assignments.
func (r *Registry) moveCapabilitiesTx(ctx context.Context, tx *sql.Tx, capIDs []string, from, to devPlace, eff *effects) error {
	if len(capIDs) == 0 {
		return nil
	}
	moves := make([]policy.CapMove, len(capIDs))
	for i, c := range capIDs {
		moves[i] = policy.CapMove{
			From: policy.CapRef{CapabilityID: c, DeviceID: from.id, AreaID: from.areaID},
			To:   policy.CapRef{CapabilityID: c, DeviceID: to.id, AreaID: to.areaID},
		}
	}
	n, reduced, err := r.grants.PreserveOnMoveTx(ctx, tx, moves, time.Now())
	if err != nil {
		return err
	}
	eff.grants += n
	eff.reduced = append(eff.reduced, reduced...)
	for _, c := range capIDs {
		if _, err := tx.ExecContext(ctx, `UPDATE capabilities SET device_id = ?,
			position = (SELECT COALESCE(MAX(position)+1, 0) FROM capabilities WHERE device_id = ?) WHERE id = ?`,
			to.id, to.id, c); err != nil {
			return err
		}
		if err := pinTx(ctx, tx, c, to.id); err != nil {
			return err
		}
	}
	eff.device(from.id)
	eff.device(to.id)
	return nil
}

// pinTx records manual assignments of all sources of the capability to deviceID.
func pinTx(ctx context.Context, tx *sql.Tx, capID, deviceID string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO manual_assignments (plugin_id, external_capability_id, device_id)
		SELECT plugin_id, external_capability_id, ? FROM capability_sources WHERE capability_id = ?
		ON CONFLICT (plugin_id, external_capability_id) DO UPDATE SET device_id = excluded.device_id`, deviceID, capID)
	return err
}

// capPlace returns the capability's current device and area.
func capPlace(ctx context.Context, tx *sql.Tx, capID string) (devPlace, string, error) {
	var p devPlace
	var name string
	err := tx.QueryRowContext(ctx, `SELECT c.device_id, COALESCE(d.area_id, ''), d.is_group, c.name
		FROM capabilities c JOIN devices d ON d.id = c.device_id WHERE c.id = ?`, capID).Scan(&p.id, &p.areaID, &p.group, &name)
	if errors.Is(err, sql.ErrNoRows) {
		return p, "", ErrNotFound
	}
	return p, name, err
}

// AssignCapability moves a capability to a device by hand and pins it there
// (manual assignment), keeping effective rights. A device left without
// capabilities and plugin devices is deleted.
func (r *Registry) AssignCapability(ctx context.Context, capabilityID, deviceID string) error {
	eff := newEffects()
	err := r.txFx(ctx, eff, func(tx *sql.Tx) error {
		from, _, err := capPlace(ctx, tx, capabilityID)
		if err != nil {
			return err
		}
		to, err := loadPlace(ctx, tx, deviceID)
		if err != nil {
			return err
		}
		if from.group || to.group {
			return errGroupNotMovable
		}
		if from.id == to.id {
			return pinTx(ctx, tx, capabilityID, deviceID)
		}
		if err := r.moveCapabilitiesTx(ctx, tx, []string{capabilityID}, from, to, eff); err != nil {
			return err
		}
		if err := r.cleanupDevicesTx(ctx, tx, []string{from.id}, eff); err != nil {
			return err
		}
		return syncGroupsTx(ctx, tx, eff)
	})
	if err != nil {
		return err
	}
	r.publish(eff)
	logReduced("assign", eff.reduced)
	return nil
}

// SplitCapability moves a capability to a new device (named after the
// capability, in the same area) and pins it there, keeping effective rights.
// It returns the new device's ID.
func (r *Registry) SplitCapability(ctx context.Context, capabilityID string) (string, error) {
	eff := newEffects()
	newID := ids.New()
	err := r.txFx(ctx, eff, func(tx *sql.Tx) error {
		from, name, err := capPlace(ctx, tx, capabilityID)
		if err != nil {
			return err
		}
		if from.group {
			return errGroupNotMovable
		}
		var area any
		if from.areaID != "" {
			area = from.areaID
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO devices (id, name, area_id, created_at) VALUES (?,?,?,?)`,
			newID, name, area, ts(time.Now())); err != nil {
			return err
		}
		to := devPlace{id: newID, areaID: from.areaID}
		if err := r.moveCapabilitiesTx(ctx, tx, []string{capabilityID}, from, to, eff); err != nil {
			return err
		}
		if err := r.cleanupDevicesTx(ctx, tx, []string{from.id}, eff); err != nil {
			return err
		}
		return syncGroupsTx(ctx, tx, eff)
	})
	if err != nil {
		return "", err
	}
	r.publish(eff)
	logReduced("split", eff.reduced)
	return newID, nil
}

// ListSuggestions returns the open merge suggestions, newest first.
func (r *Registry) ListSuggestions(ctx context.Context) ([]Suggestion, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id, device_a, device_b, reason, status, created_at
		FROM merge_suggestions WHERE status = 'open' ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Suggestion
	for rows.Next() {
		var (
			s       Suggestion
			status  string
			created string
		)
		if err := rows.Scan(&s.ID, &s.DeviceA, &s.DeviceB, &s.Reason, &status, &created); err != nil {
			return nil, err
		}
		s.Status = SuggestionStatus(status)
		if s.CreatedAt, err = store.ParseTime(created); err != nil {
			return nil, fmt.Errorf("devices: suggestion %s: bad created_at: %w", s.ID, err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func suggestionStatus(ctx context.Context, tx *sql.Tx, id string) (SuggestionStatus, string, string, error) {
	var status, a, b string
	err := tx.QueryRowContext(ctx, `SELECT status, device_a, device_b FROM merge_suggestions WHERE id = ?`, id).Scan(&status, &a, &b)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", "", ErrNotFound
	}
	return SuggestionStatus(status), a, b, err
}

// AcceptSuggestion merges the two devices of an open suggestion: the device
// created later is merged into the older one. The result is that of
// MergeDevices.
func (r *Registry) AcceptSuggestion(ctx context.Context, id string) (MergeResult, error) {
	eff := newEffects()
	var intoID, fromID string
	err := r.txFx(ctx, eff, func(tx *sql.Tx) error {
		status, a, b, err := suggestionStatus(ctx, tx, id)
		if err != nil {
			return err
		}
		if status != SuggestionOpen {
			return fmt.Errorf("%w: suggestion is %s", ErrInvalid, status)
		}
		if err := tx.QueryRowContext(ctx, `SELECT id FROM devices WHERE id IN (?, ?) ORDER BY created_at, id LIMIT 1`,
			a, b).Scan(&intoID); err != nil {
			return err
		}
		fromID = a
		if intoID == a {
			fromID = b
		}
		if _, err := tx.ExecContext(ctx, `UPDATE merge_suggestions SET status = 'accepted' WHERE id = ?`, id); err != nil {
			return err
		}
		return r.mergeTx(ctx, tx, intoID, fromID, eff)
	})
	if err != nil {
		return MergeResult{}, err
	}
	r.publish(eff)
	logReduced("merge", eff.reduced)
	r.runMergeHooks(ctx, fromID, intoID)
	return MergeResult{ReducedAccess: eff.reduced}, nil
}

// RejectSuggestion marks a suggestion rejected; the pair is never suggested
// again. Rejecting a rejected suggestion is a no-op.
func (r *Registry) RejectSuggestion(ctx context.Context, id string) error {
	return r.db.Tx(ctx, func(tx *sql.Tx) error {
		status, _, _, err := suggestionStatus(ctx, tx, id)
		if err != nil {
			return err
		}
		switch status {
		case SuggestionRejected:
			return nil
		case SuggestionOpen:
			_, err = tx.ExecContext(ctx, `UPDATE merge_suggestions SET status = 'rejected' WHERE id = ?`, id)
			return err
		default:
			return fmt.Errorf("%w: suggestion is %s", ErrInvalid, status)
		}
	})
}
