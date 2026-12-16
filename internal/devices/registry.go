package devices

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"smarthome/internal/policy"
	"smarthome/internal/store"
)

const deviceCols = `d.id, d.name, COALESCE(d.area_id,''), d.manufacturer, d.model, d.category, d.is_group, d.area_from_import, d.created_at, d.disabled`

func scanDevice(sc rowScanner, extra ...any) (Device, error) {
	var (
		d              Device
		isGroup, fromI int
		disabled       int
		created        string
	)
	dest := append([]any{&d.ID, &d.Name, &d.AreaID, &d.Manufacturer, &d.Model, &d.Category, &isGroup, &fromI, &created, &disabled}, extra...)
	if err := sc.Scan(dest...); err != nil {
		return Device{}, err
	}
	d.IsGroup, d.AreaFromImport, d.Disabled = isGroup != 0, fromI != 0, disabled != 0
	t, err := store.ParseTime(created)
	if err != nil {
		return Device{}, fmt.Errorf("devices: device %s: bad created_at: %w", d.ID, err)
	}
	d.CreatedAt = t
	return d, nil
}

const capCols = `c.id, c.device_id, c.key, c.name, c.type, c.display_override, c.security_relevant, c.confirms_state,
	c.require_pin, c.expected_offline, c.offline_windows, c.stale_after_seconds, c.attributes, c.position, c.disabled`

func scanCapability(sc rowScanner, extra ...any) (Capability, error) {
	var (
		c                     Capability
		typ, windows, attrs   string
		secRel, confirms, pin int
		expOff, disabled      int
		stale                 sql.NullInt64
	)
	dest := append([]any{&c.ID, &c.DeviceID, &c.Key, &c.Name, &typ, &c.DisplayOverride, &secRel, &confirms,
		&pin, &expOff, &windows, &stale, &attrs, &c.Position, &disabled}, extra...)
	if err := sc.Scan(dest...); err != nil {
		return Capability{}, err
	}
	c.Type = CapType(typ)
	c.SecurityRelevant, c.ConfirmsState, c.RequirePIN, c.ExpectedOffline = secRel != 0, confirms != 0, pin != 0, expOff != 0
	c.OfflineWindows, c.Attributes = json.RawMessage(windows), json.RawMessage(attrs)
	c.Disabled = disabled != 0
	if stale.Valid {
		d := time.Duration(stale.Int64) * time.Second
		c.StaleAfter = &d
	}
	return c, nil
}

// GetDevice returns a device with all its capabilities (administrator view;
// no permission filtering).
func (r *Registry) GetDevice(ctx context.Context, id string) (DeviceDetail, error) {
	d, err := scanDevice(r.db.QueryRowContext(ctx, `SELECT `+deviceCols+` FROM devices d WHERE d.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return DeviceDetail{}, ErrNotFound
	}
	if err != nil {
		return DeviceDetail{}, err
	}
	rows, err := r.db.QueryContext(ctx, `SELECT `+capCols+` FROM capabilities c WHERE c.device_id = ?
		ORDER BY c.position, c.name COLLATE NOCASE, c.id`, id)
	if err != nil {
		return DeviceDetail{}, err
	}
	defer rows.Close()
	out := DeviceDetail{Device: d}
	for rows.Next() {
		c, err := scanCapability(rows)
		if err != nil {
			return DeviceDetail{}, err
		}
		out.Capabilities = append(out.Capabilities, c)
	}
	return out, rows.Err()
}

// GetCapability returns one capability (administrator view).
func (r *Registry) GetCapability(ctx context.Context, id string) (Capability, error) {
	c, err := scanCapability(r.db.QueryRowContext(ctx, `SELECT `+capCols+` FROM capabilities c WHERE c.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Capability{}, ErrNotFound
	}
	return c, err
}

// UpdateDevice changes name, area, category and/or the disabled flag (see
// Device.Disabled). Changing the area by hand
// clears AreaFromImport so a later import does not overwrite the choice.
// The category changes how capabilities are shown, so group types follow.
func (r *Registry) UpdateDevice(ctx context.Context, id string, p DevicePatch) error {
	if p.Name != nil && strings.TrimSpace(*p.Name) == "" {
		return fmt.Errorf("%w: name required", ErrInvalid)
	}
	eff := newEffects()
	err := r.txFx(ctx, eff, func(tx *sql.Tx) error {
		eff.device(id)
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM devices WHERE id=?`, id).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		if p.Name != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE devices SET name=? WHERE id=?`, strings.TrimSpace(*p.Name), id); err != nil {
				return err
			}
		}
		if p.Category != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE devices SET category=? WHERE id=?`, *p.Category, id); err != nil {
				return err
			}
		}
		if p.Disabled != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE devices SET disabled=? WHERE id=?`, b2i(*p.Disabled), id); err != nil {
				return err
			}
		}
		if p.AreaID != nil {
			var area any
			if *p.AreaID != "" {
				if err := areaExists(ctx, tx, *p.AreaID); err != nil {
					return err
				}
				area = *p.AreaID
			}
			if _, err := tx.ExecContext(ctx, `UPDATE devices SET area_id=?, area_from_import=0 WHERE id=?`, area, id); err != nil {
				return err
			}
		}
		if p.Category != nil || p.Disabled != nil {
			return syncGroupsTx(ctx, tx, eff) // a disabled member leaves its groups' state
		}
		return nil
	})
	if err != nil {
		return err
	}
	r.publish(eff)
	if p.Disabled != nil && !*p.Disabled {
		// Re-enabled: the reports made meanwhile were stored but not
		// announced; listeners (presence, history, live views) get the
		// current state now instead of waiting for the next report.
		r.publishDeviceStates(ctx, id)
	}
	return nil
}

// publishDeviceStates announces the stored state of all capabilities of a
// device as events.KindState (no-op for a disabled device).
func (r *Registry) publishDeviceStates(ctx context.Context, deviceID string) {
	rows, err := r.db.QueryContext(ctx, `SELECT c.id, `+stateCols+` FROM capabilities c
		LEFT JOIN capability_state s ON s.capability_id = c.id WHERE c.device_id = ? ORDER BY c.id`, deviceID)
	if err != nil {
		slog.Warn("devices: read states of re-enabled device failed", "device", deviceID, "err", err)
		return
	}
	var evs []StateEvent
	for rows.Next() {
		ev := StateEvent{DeviceID: deviceID, Resync: true}
		var raw stateRaw
		if err := rows.Scan(append([]any{&ev.CapabilityID}, raw.dest()...)...); err != nil {
			rows.Close()
			return
		}
		if ev.State, err = raw.state(); err != nil {
			rows.Close()
			return
		}
		evs = append(evs, ev)
	}
	if closeRows(rows) != nil {
		return
	}
	r.publishStates(evs)
}

// CapabilityDisabled reports whether the capability belongs to a disabled
// device (ErrNotFound for an unknown capability). Callers use it to tell
// "disabled" from "no right", as CapabilityLevel is LevelNone for both.
func (r *Registry) CapabilityDisabled(ctx context.Context, capID string) (bool, error) {
	var off int
	err := r.db.QueryRowContext(ctx, `SELECT d.disabled FROM capabilities c JOIN devices d ON d.id = c.device_id WHERE c.id = ?`,
		capID).Scan(&off)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	return off != 0, err
}

// DeleteDevice removes a device with its capabilities and state, and every
// grant that pointed at the device or one of its capabilities, atomically.
// Groups are deleted the same way; groups that lost members are updated.
func (r *Registry) DeleteDevice(ctx context.Context, id string) error {
	eff := newEffects()
	err := r.txFx(ctx, eff, func(tx *sql.Tx) error {
		n, err := r.deleteDeviceTx(ctx, tx, id)
		if err != nil {
			return err
		}
		eff.grants += n
		eff.device(id)
		return syncGroupsTx(ctx, tx, eff)
	})
	if err != nil {
		return err
	}
	r.publish(eff)
	return nil
}

// deleteDeviceTx deletes the device row (capabilities, state and sources
// cascade) and all grants on the device and its capabilities. It returns the
// number of deleted grants; the caller notifies the policy store after commit.
func (r *Registry) deleteDeviceTx(ctx context.Context, tx *sql.Tx, id string) (int, error) {
	capIDs, err := queryStrings(ctx, tx, `SELECT id FROM capabilities WHERE device_id = ?`, id)
	if err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM devices WHERE id = ?`, id)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, ErrNotFound
	}
	total := 0
	for _, c := range capIDs {
		n, err := r.grants.DeleteByTargetTx(ctx, tx, policy.TargetCapability, c)
		if err != nil {
			return 0, err
		}
		total += n
	}
	n, err := r.grants.DeleteByTargetTx(ctx, tx, policy.TargetDevice, id)
	if err != nil {
		return 0, err
	}
	return total + n, nil
}

// queryStrings returns the single string column of all rows of q.
func queryStrings(ctx context.Context, tx *sql.Tx, q string, args ...any) ([]string, error) {
	rows, err := tx.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// UpdateCapability changes the administrator-editable settings of a
// capability. Lock, alarm and camera capabilities cannot be made non-security
// relevant (ErrInvalid); the database enforces this too. A display override
// must be compatible with the capability type (ErrInvalid otherwise; ""
// removes it); group types follow display changes.
func (r *Registry) UpdateCapability(ctx context.Context, id string, p CapabilityPatch) error {
	if p.Name != nil && strings.TrimSpace(*p.Name) == "" {
		return fmt.Errorf("%w: name required", ErrInvalid)
	}
	if p.StaleAfter != nil && *p.StaleAfter < 0 {
		return fmt.Errorf("%w: negative stale_after", ErrInvalid)
	}
	if p.OfflineWindows != nil {
		if _, err := ParseOfflineWindows(p.OfflineWindows); err != nil {
			return err
		}
	}
	sets := []struct {
		col string
		val any
		use bool
	}{
		{"name", valOr(p.Name, func(s string) any { return strings.TrimSpace(s) }), p.Name != nil},
		{"display_override", valOr(p.DisplayOverride, func(s string) any { return s }), p.DisplayOverride != nil},
		{"require_pin", valOrBool(p.RequirePIN), p.RequirePIN != nil},
		{"expected_offline", valOrBool(p.ExpectedOffline), p.ExpectedOffline != nil},
		{"security_relevant", valOrBool(p.SecurityRelevant), p.SecurityRelevant != nil},
		{"disabled", valOrBool(p.Disabled), p.Disabled != nil},
		{"offline_windows", string(p.OfflineWindows), p.OfflineWindows != nil},
		{"stale_after_seconds", staleVal(p.StaleAfter), p.StaleAfter != nil},
	}
	var cols []string
	var args []any
	for _, s := range sets {
		if s.use {
			cols = append(cols, s.col+" = ?")
			args = append(args, s.val)
		}
	}
	eff := newEffects()
	err := r.txFx(ctx, eff, func(tx *sql.Tx) error {
		c, err := scanCapability(tx.QueryRowContext(ctx, `SELECT `+capCols+` FROM capabilities c WHERE c.id = ?`, id))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if p.SecurityRelevant != nil && !*p.SecurityRelevant && DefaultSecurityRelevant(c.Type) {
			return fmt.Errorf("%w: %s capabilities are always security relevant", ErrInvalid, c.Type)
		}
		if p.DisplayOverride != nil && *p.DisplayOverride != "" && !DisplayCompatible(DisplayType(*p.DisplayOverride), c.Type) {
			return fmt.Errorf("%w: %s cannot be shown as %q", ErrInvalid, c.Type, *p.DisplayOverride)
		}
		if len(cols) == 0 {
			return nil
		}
		if _, err := tx.ExecContext(ctx, `UPDATE capabilities SET `+strings.Join(cols, ", ")+` WHERE id = ?`,
			append(args, id)...); err != nil {
			return err
		}
		eff.touched["capability:"+id] = true
		if p.DisplayOverride != nil {
			return syncGroupsTx(ctx, tx, eff)
		}
		return nil
	})
	if err != nil {
		return err
	}
	r.publish(eff)
	return nil
}

func valOr(s *string, f func(string) any) any {
	if s == nil {
		return nil
	}
	return f(*s)
}

func valOrBool(b *bool) any {
	if b == nil {
		return nil
	}
	return b2i(*b)
}

func staleVal(d *time.Duration) any {
	if d == nil || *d == 0 {
		return nil
	}
	return int64(*d / time.Second)
}

// ListVisible returns the devices the actor may see, each with only the
// capabilities the actor has at least policy.LevelView on, sorted by area
// (position, name; devices without area last), then device name, then
// capability position and name. A group capability's level is the highest
// level the actor has on any of its members (there are no group grants), so
// a group is visible exactly if at least one member is; its state (on,
// counts, availability) is derived over the visible members only.
func (r *Registry) ListVisible(ctx context.Context, a policy.Actor) ([]DeviceView, error) {
	level, err := r.engine.Evaluator(ctx, a)
	if err != nil {
		return nil, err
	}
	devs, err := r.sortedDevices(ctx)
	if err != nil {
		return nil, err
	}
	members, err := loadGroupGraph(ctx, r.db)
	if err != nil {
		return nil, err
	}
	// Permission is checked once per capability through the cached evaluator.
	rows, err := r.db.QueryContext(ctx, `SELECT `+capCols+`, `+stateCols+`
		FROM capabilities c LEFT JOIN capability_state s ON s.capability_id = c.id
		ORDER BY c.position, c.name COLLATE NOCASE, c.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type capRow struct {
		view CapabilityView
		dev  DeviceView
	}
	var all []capRow
	levels := map[string]policy.Level{} // non-group capabilities
	for rows.Next() {
		var raw stateRaw
		c, err := scanCapability(rows, raw.dest()...)
		if err != nil {
			return nil, err
		}
		dev, ok := devs.get(c.DeviceID)
		if !ok || c.Disabled || dev.Disabled {
			continue // a disabled capability or device exists only for the administration
		}
		st, err := raw.state()
		if err != nil {
			return nil, err
		}
		if !dev.IsGroup {
			levels[c.ID] = level(policy.CapRef{CapabilityID: c.ID, DeviceID: c.DeviceID, AreaID: dev.AreaID})
		}
		all = append(all, capRow{CapabilityView{Capability: c, State: st, DisplayType: EffectiveDisplayType(c, dev.Category)}, dev})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Groups are shown with the state derived over the members the actor
	// can see, so hidden members leave no trace in counts or availability.
	states := make(map[string]CapState, len(all))
	for _, cr := range all {
		states[cr.view.ID] = cr.view.State
	}
	memo := map[string]groupVis{}
	caps := map[string][]CapabilityView{}
	for _, cr := range all {
		v := cr.view
		if cr.dev.IsGroup {
			v.Level = groupLevel(v.ID, members, levels)
			v.Members = visibleLeaves(v.ID, members, levels)
			v.State, _ = visibleState(v.ID, members, levels, states, memo)
		} else {
			v.Level = levels[v.ID]
		}
		if v.Level < policy.LevelView {
			continue
		}
		caps[v.DeviceID] = append(caps[v.DeviceID], v)
	}
	var out []DeviceView
	for _, id := range devs.order {
		if cs := caps[id]; len(cs) > 0 {
			v, _ := devs.get(id)
			v.Capabilities = cs
			out = append(out, v)
		}
	}
	return out, nil
}

// deviceIndex maps device ID to its view (without capabilities) and keeps the
// display order.
type deviceIndex struct {
	m     map[string]DeviceView
	order []string
}

func (i deviceIndex) get(id string) (DeviceView, bool) { v, ok := i.m[id]; return v, ok }

// sortedDevices loads all devices with their area and floor, ordered by
// area (CompareAreas: floor, name; no area last), then name.
func (r *Registry) sortedDevices(ctx context.Context) (deviceIndex, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+deviceCols+`, a.id, a.name, a.position, `+floorCols+`
		FROM devices d LEFT JOIN areas a ON a.id = d.area_id LEFT JOIN floors f ON f.id = a.floor_id
		ORDER BY d.name COLLATE NOCASE, d.id`)
	if err != nil {
		return deviceIndex{}, err
	}
	defer rows.Close()
	idx := deviceIndex{m: map[string]DeviceView{}}
	for rows.Next() {
		var (
			aID, aName sql.NullString
			aPos       sql.NullInt64
			f          nullFloor
		)
		d, err := scanDevice(rows, append([]any{&aID, &aName, &aPos}, f.dest()...)...)
		if err != nil {
			return deviceIndex{}, err
		}
		v := DeviceView{Device: d}
		if aID.Valid {
			v.Area = &Area{ID: aID.String, Name: aName.String, Position: int(aPos.Int64)}
			f.apply(v.Area)
		}
		idx.m[d.ID] = v
		idx.order = append(idx.order, d.ID)
	}
	if err := rows.Err(); err != nil {
		return deviceIndex{}, err
	}
	// Stable: within an area the name order of the query stays.
	slices.SortStableFunc(idx.order, func(a, b string) int { return CompareAreas(idx.m[a].Area, idx.m[b].Area) })
	return idx, nil
}

// ListDevices returns all devices with all their capabilities
// (administrator view; no permission filtering), groups included, in the
// order of ListVisible: by area (CompareAreas; devices without area
// last), then device name, then capability position and name.
func (r *Registry) ListDevices(ctx context.Context) ([]DeviceDetail, error) {
	devs, err := r.sortedDevices(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `SELECT `+capCols+` FROM capabilities c
		ORDER BY c.position, c.name COLLATE NOCASE, c.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	caps := map[string][]Capability{}
	for rows.Next() {
		c, err := scanCapability(rows)
		if err != nil {
			return nil, err
		}
		caps[c.DeviceID] = append(caps[c.DeviceID], c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]DeviceDetail, 0, len(devs.order))
	for _, id := range devs.order {
		v, _ := devs.get(id)
		out = append(out, DeviceDetail{Device: v.Device, Capabilities: caps[id]})
	}
	return out, nil
}
