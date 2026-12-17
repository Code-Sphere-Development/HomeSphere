package devices

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"smarthome/internal/ids"
	"smarthome/internal/policy"
)

// HelpersPluginID is the source ID of the core's own virtual devices (modes,
// presence). It is reserved: no plugin manifest may use it, and the plugin
// host never touches its capabilities' availability.
const HelpersPluginID = "helpers"

// MobileAppPluginID is the source ID of the devices of the HomeSphere app
// (iPhones that report location, zone and battery). Like HelpersPluginID it
// is a core-owned source: reserved for plugin manifests and never touched by
// the plugin host's availability handling.
const MobileAppPluginID = "mobile_app"

// IsCoreSource reports whether id is a source the core itself keeps (no
// plugin process behind it).
func IsCoreSource(id string) bool { return id == HelpersPluginID || id == MobileAppPluginID }

// Identifier kinds. Strong kinds identify a physical device on their own and
// lead to automatic merging across plugins; weak kinds only to suggestions.
const (
	IDMAC    = "mac"
	IDIEEE   = "ieee"
	IDSerial = "serial"
	IDMatter = "matter"
	IDName   = "name"
	IDIP     = "ip"
)

// Identifier is one identifying property a plugin reports for a device.
type Identifier struct {
	Kind, Value string
}

// PluginCapability is a capability as a plugin reports it.
type PluginCapability struct {
	ExternalID, Key, Name string
	Type                  CapType
	DisplayHint           string
	ConfirmsState         bool
	// Diagnostic: created disabled (capabilities.disabled); later reports
	// leave the administrator's choice alone.
	Diagnostic bool
	Attributes map[string]any
}

// PluginDevice is a device as a plugin reports it. SuggestedFloor and
// SuggestedFloorLevel describe the floor of SuggestedArea (empty: none).
type PluginDevice struct {
	ExternalID, Name, Manufacturer, Model, SuggestedArea string
	SuggestedFloor                                       string
	SuggestedFloorLevel                                  int
	Identifiers                                          []Identifier
	Capabilities                                         []PluginCapability
}

func strongKind(kind string) bool {
	switch kind {
	case IDMAC, IDIEEE, IDSerial, IDMatter:
		return true
	}
	return false
}

func knownKind(kind string) bool { return strongKind(kind) || kind == IDName || kind == IDIP }

// normalizeIdentifier makes equal identifiers compare equal: kinds and values
// are lowercased; MAC and IEEE lose the separators ':', '-', '.', IEEE also a
// leading "0x"; names are trimmed with whitespace collapsed; IPs stay as they
// are (only trimmed).
func normalizeIdentifier(id Identifier) Identifier {
	kind := strings.ToLower(strings.TrimSpace(id.Kind))
	v := strings.TrimSpace(id.Value)
	switch kind {
	case IDIP:
	case IDName:
		v = strings.Join(strings.Fields(strings.ToLower(v)), " ")
	case IDMAC, IDIEEE:
		v = strings.ToLower(v)
		if kind == IDIEEE {
			v = strings.TrimPrefix(v, "0x")
		}
		v = strings.NewReplacer(":", "", "-", "", ".", "").Replace(v)
	default:
		v = strings.ToLower(v)
	}
	return Identifier{Kind: kind, Value: v}
}

// wellFormed reports whether a normalized identifier is syntactically valid
// for its kind and not a placeholder: mac 12 and ieee 16 hex digits, not all
// zeros or all ones; serial at least 4 characters, not a placeholder word
// and not one repeated character; others non-empty. Malformed and
// placeholder values ("0", "unknown", 00:00:00:00:00:00, truncated MACs)
// are shared by unrelated devices and must not drive automatic merging.
func wellFormed(id Identifier) bool {
	hex := func(v string, n int) bool {
		if len(v) != n {
			return false
		}
		for _, c := range v {
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
				return false
			}
		}
		return !repeated(v, '0') && !repeated(v, 'f')
	}
	switch id.Kind {
	case IDMAC:
		return hex(id.Value, 12)
	case IDIEEE:
		return hex(id.Value, 16)
	case IDSerial:
		v := strings.ToLower(strings.TrimSpace(id.Value))
		if placeholderSerials[v] || utf8.RuneCountInString(v) < 4 {
			return false
		}
		r, _ := utf8.DecodeRuneInString(v)
		return !repeated(v, r)
	}
	return id.Value != ""
}

var placeholderSerials = map[string]bool{
	"unknown": true, "none": true, "n/a": true, "na": true, "default": true, "0": true,
}

// repeated reports whether v consists of r only.
func repeated(v string, r rune) bool {
	for _, c := range v {
		if c != r {
			return false
		}
	}
	return true
}

func validCapType(t CapType) bool {
	switch t {
	case CapSensor, CapBinarySensor, CapCamera, CapEvent, CapGeneric:
		return true
	}
	_, ok := commandTable[t]
	return ok
}

// validatePluginDevice checks the report and returns its identifiers
// normalized, without duplicates, sorted. Identifiers of unknown kinds and
// malformed values are dropped (and logged) without failing the report.
func validatePluginDevice(pluginID string, d PluginDevice) ([]Identifier, error) {
	if pluginID == "" || d.ExternalID == "" {
		return nil, fmt.Errorf("%w: plugin and external device id required", ErrInvalid)
	}
	seen := map[string]bool{}
	for _, c := range d.Capabilities {
		if c.ExternalID == "" {
			return nil, fmt.Errorf("%w: capability without external id", ErrInvalid)
		}
		if seen[c.ExternalID] {
			return nil, fmt.Errorf("%w: duplicate capability %q", ErrInvalid, c.ExternalID)
		}
		seen[c.ExternalID] = true
		if !validCapType(c.Type) {
			return nil, fmt.Errorf("%w: capability %q: unknown type %q", ErrInvalid, c.ExternalID, c.Type)
		}
	}
	var out []Identifier
	dup := map[Identifier]bool{}
	for _, raw := range d.Identifiers {
		id := normalizeIdentifier(raw)
		if !knownKind(id.Kind) {
			slog.Warn("devices: dropping identifier of unknown kind", "plugin", pluginID, "device", d.ExternalID,
				"kind", raw.Kind)
			continue
		}
		if id.Value == "" || dup[id] {
			continue
		}
		if !wellFormed(id) {
			slog.Warn("devices: dropping malformed identifier", "plugin", pluginID, "device", d.ExternalID,
				"kind", id.Kind, "value", id.Value)
			continue
		}
		dup[id] = true
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].Value < out[j].Value
	})
	return out, nil
}

// effects collects what a transaction changed so it can be announced after
// commit: event payloads ("device:<id>", "area:<id>") and the number of
// grants created or deleted.
type effects struct {
	touched map[string]bool
	grants  int
	reduced []policy.ReducedAccess
	states  []StateEvent // derived group states that changed
}

func newEffects() *effects { return &effects{touched: map[string]bool{}} }

// reset forgets everything collected so far; a transaction that may run again
// (store.DB.Tx retries after SQLITE_BUSY) starts each run with it.
func (e *effects) reset() {
	clear(e.touched)
	e.grants = 0
	e.reduced = nil
	e.states = nil
}

// txFx is r.db.Tx for a transaction that collects eff: eff starts empty on
// every run, so a retried run does not announce what an abandoned one saw.
func (r *Registry) txFx(ctx context.Context, eff *effects, fn func(*sql.Tx) error) error {
	return r.db.Tx(ctx, func(tx *sql.Tx) error {
		eff.reset()
		return fn(tx)
	})
}

func (e *effects) device(id string) { e.touched["device:"+id] = true }

// publish announces committed effects: policy first (so listeners re-reading
// devices already see the new rights), then one KindDeviceChanged per entry.
func (r *Registry) publish(e *effects) {
	if e.grants > 0 {
		r.grants.NotifyChanged()
	}
	keys := make([]string, 0, len(e.touched))
	for k := range e.touched {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		r.changed(k)
	}
	r.publishStates(e.states)
}

// UpsertFromPlugin records a device report of a plugin, in one transaction.
// Placement rules, in this order:
//
//  1. A capability with a manual assignment goes to the assigned device.
//  2. If the plugin's external device is known, its device is used.
//  3. Else, if strong identifiers match devices of other plugins and these
//     are exactly one device, the report is attached to it. If they are
//     several devices, nothing is merged automatically: a new device is
//     created with merge suggestions to each of them.
//  4. Else a new device is created; SuggestedArea selects an area by name
//     (case-insensitive) or creates one, only on creation (area_from_import).
//     SuggestedFloor fills in the floor of the device's area on any report
//     while the area is the suggested one and its floor is still open
//     (suggestFloorTx).
//  5. Weak identifiers (name, ip) matching a device of another plugin create
//     an open merge suggestion unless the pair was rejected.
//  6. Capabilities the plugin no longer reports are removed; a device left
//     without capabilities and without plugin devices is deleted.
//
// Names follow the plugin until an administrator renames them (see
// followDeviceNameTx, followCapabilityNameTx). Capabilities already known
// keep their device and administrator settings; key, confirms_state and attributes follow the plugin. The type
// of a capability never changes ("ein Schloss ist ein Schloss"): reported
// with another type, the old capability is removed with its grants and a new
// one (new ID, defaults of the new type) is created.
func (r *Registry) UpsertFromPlugin(ctx context.Context, pluginID string, d PluginDevice) error {
	idents, err := validatePluginDevice(pluginID, d)
	if err != nil {
		return err
	}
	eff := newEffects()
	err = r.txFx(ctx, eff, func(tx *sql.Tx) error {
		devID, ambiguous, err := r.placePluginDevice(ctx, tx, pluginID, d, idents, eff)
		if err != nil {
			return err
		}
		if err := suggestFloorTx(ctx, tx, devID, d, eff); err != nil {
			return err
		}
		if err := followDeviceNameTx(ctx, tx, devID, d.Name, eff); err != nil {
			return err
		}
		if err := followDeviceModelTx(ctx, tx, devID, d, eff); err != nil {
			return err
		}
		if err := replaceIdentifiers(ctx, tx, pluginID, d.ExternalID, idents); err != nil {
			return err
		}
		reported := map[string]bool{}
		var touched []string
		for _, pc := range d.Capabilities {
			reported[pc.ExternalID] = true
			left, err := r.upsertCapability(ctx, tx, pluginID, d.ExternalID, devID, pc, eff)
			if err != nil {
				return err
			}
			touched = append(touched, left...)
		}
		if err := suggestMerges(ctx, tx, pluginID, devID, idents, false); err != nil {
			return err
		}
		if ambiguous {
			if err := suggestMerges(ctx, tx, pluginID, devID, idents, true); err != nil {
				return err
			}
		}
		gone, err := r.removeCapabilitiesTx(ctx, tx, pluginID, d.ExternalID, reported, eff)
		if err != nil {
			return err
		}
		if err := r.cleanupDevicesTx(ctx, tx, append(touched, gone...), eff); err != nil {
			return err
		}
		return syncGroupsTx(ctx, tx, eff) // display hints and removed members
	})
	if err != nil {
		return err
	}
	r.publish(eff)
	return nil
}

// RemoveFromPlugin removes everything a plugin reported for one external
// device: its capabilities (rule 6), the plugin device and its identifiers.
// Devices left without capabilities and plugin devices are deleted.
func (r *Registry) RemoveFromPlugin(ctx context.Context, pluginID, externalDeviceID string) error {
	eff := newEffects()
	err := r.txFx(ctx, eff, func(tx *sql.Tx) error {
		var devID string
		err := tx.QueryRowContext(ctx, `SELECT device_id FROM plugin_devices WHERE plugin_id = ? AND external_device_id = ?`,
			pluginID, externalDeviceID).Scan(&devID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		touched, err := r.removeCapabilitiesTx(ctx, tx, pluginID, externalDeviceID, nil, eff)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM plugin_devices WHERE plugin_id = ? AND external_device_id = ?`,
			pluginID, externalDeviceID); err != nil {
			return err
		}
		if err := replaceIdentifiers(ctx, tx, pluginID, externalDeviceID, nil); err != nil {
			return err
		}
		eff.device(devID)
		if err := r.cleanupDevicesTx(ctx, tx, append(touched, devID), eff); err != nil {
			return err
		}
		return syncGroupsTx(ctx, tx, eff)
	})
	if err != nil {
		return err
	}
	r.publish(eff)
	return nil
}

// placePluginDevice applies rules 2–4 and returns the device of the plugin's
// external device, linking it in plugin_devices if it was not yet.
// ambiguous is true if strong identifiers matched several devices.
func (r *Registry) placePluginDevice(ctx context.Context, tx *sql.Tx, pluginID string, d PluginDevice, idents []Identifier, eff *effects) (devID string, ambiguous bool, err error) {
	err = tx.QueryRowContext(ctx, `SELECT device_id FROM plugin_devices WHERE plugin_id = ? AND external_device_id = ?`,
		pluginID, d.ExternalID).Scan(&devID)
	if err == nil {
		return devID, false, nil // rule 2
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", false, err
	}
	matches, err := matchStrongIdentifier(ctx, tx, pluginID, idents) // rule 3
	if err != nil {
		return "", false, err
	}
	if len(matches) == 1 {
		devID = matches[0]
	} else { // rule 4
		ambiguous = len(matches) > 1
		if devID, err = r.createImportedDevice(ctx, tx, d, eff); err != nil {
			return "", false, err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO plugin_devices (plugin_id, external_device_id, device_id) VALUES (?,?,?)`,
		pluginID, d.ExternalID, devID); err != nil {
		return "", false, err
	}
	eff.device(devID)
	return devID, ambiguous, nil
}

// identifierFilter returns an SQL condition on di.kind/di.value matching any
// of the identifiers of the requested strength, with its arguments.
func identifierFilter(idents []Identifier, strong bool) (string, []any) {
	var conds []string
	var args []any
	for _, id := range idents {
		if strongKind(id.Kind) == strong {
			conds = append(conds, `(di.kind = ? AND di.value = ?)`)
			args = append(args, id.Kind, id.Value)
		}
	}
	return strings.Join(conds, " OR "), args
}

// matchStrongIdentifier returns the distinct devices of other plugins that
// share a strong identifier with the report, oldest first.
func matchStrongIdentifier(ctx context.Context, tx *sql.Tx, pluginID string, idents []Identifier) ([]string, error) {
	cond, args := identifierFilter(idents, true)
	if cond == "" {
		return nil, nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT d.id FROM devices d WHERE d.id IN (
		SELECT pd.device_id FROM device_identifiers di
		JOIN plugin_devices pd ON pd.plugin_id = di.plugin_id AND pd.external_device_id = di.external_device_id
		WHERE di.plugin_id <> ? AND (`+cond+`))
		ORDER BY d.created_at, d.id`, append([]any{pluginID}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (r *Registry) createImportedDevice(ctx context.Context, tx *sql.Tx, d PluginDevice, eff *effects) (string, error) {
	name := strings.TrimSpace(d.Name)
	if name == "" {
		name = d.ExternalID
	}
	var area any
	fromImport := 0
	if s := strings.TrimSpace(d.SuggestedArea); s != "" {
		id, err := findOrCreateArea(ctx, tx, s, eff)
		if err != nil {
			return "", err
		}
		area, fromImport = id, 1
	}
	id := ids.New()
	_, err := tx.ExecContext(ctx, `INSERT INTO devices (id, name, plugin_name, area_id, manufacturer, model, area_from_import, created_at)
		VALUES (?,?,?,?,?,?,?,?)`, id, name, name, area, strings.TrimSpace(d.Manufacturer), strings.TrimSpace(d.Model), fromImport, ts(time.Now()))
	return id, err
}

// followDeviceNameTx lets the name of a device follow the name its plugin
// reports, unless an administrator renamed it: plugin_name holds the last
// reported name, so name == plugin_name means "not renamed". Only a change of
// the reported name writes (no write, no event for a repeated report).
//
// A device that several plugin devices belong to (merged) keeps its name, as
// the plugins would overwrite each other; its plugin_name is cleared, so after
// a later split it follows again only once a report matches its name. An empty
// report changes nothing.
//
// Known edge: if a plugin happens to report exactly the name the administrator
// gave (or the administrator renames back to the plugin's name), the name
// counts as not renamed and follows the plugin from then on.
func followDeviceNameTx(ctx context.Context, tx *sql.Tx, devID, reported string, eff *effects) error {
	reported = strings.TrimSpace(reported)
	if reported == "" {
		return nil
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM plugin_devices WHERE device_id = ?`, devID).Scan(&n); err != nil {
		return err
	}
	if n != 1 {
		_, err := tx.ExecContext(ctx, `UPDATE devices SET plugin_name = NULL WHERE id = ? AND plugin_name IS NOT NULL`, devID)
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE devices SET plugin_name = ?,
		name = CASE WHEN name = plugin_name THEN ? ELSE name END
		WHERE id = ? AND is_group = 0 AND plugin_name IS NOT ?`, reported, reported, devID, reported)
	if err != nil {
		return err
	}
	if c, _ := res.RowsAffected(); c > 0 {
		eff.device(devID)
	}
	return nil
}

// followDeviceModelTx takes over the manufacturer and model a plugin reports
// for a device it already has: a plugin may learn the model only after the
// device was created (Bambu Lab: from the firmware's answer). Empty values
// change nothing, and a device with several plugin sources keeps what it has
// (the sources would overwrite each other).
func followDeviceModelTx(ctx context.Context, tx *sql.Tx, devID string, d PluginDevice, eff *effects) error {
	man, model := strings.TrimSpace(d.Manufacturer), strings.TrimSpace(d.Model)
	if man == "" && model == "" {
		return nil
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM plugin_devices WHERE device_id = ?`, devID).Scan(&n); err != nil {
		return err
	}
	if n != 1 {
		return nil
	}
	res, err := tx.ExecContext(ctx, `UPDATE devices SET
		manufacturer = CASE WHEN ? != '' THEN ? ELSE manufacturer END,
		model = CASE WHEN ? != '' THEN ? ELSE model END
		WHERE id = ? AND is_group = 0 AND (
			(? != '' AND manufacturer IS NOT ?) OR (? != '' AND model IS NOT ?))`,
		man, man, model, model, devID, man, man, model, model)
	if err != nil {
		return err
	}
	if c, _ := res.RowsAffected(); c > 0 {
		eff.device(devID)
	}
	return nil
}

// findOrCreateArea returns the area with this name (case-insensitive; the
// first by position if several) or creates it at the end of the order.
func findOrCreateArea(ctx context.Context, tx *sql.Tx, name string, eff *effects) (string, error) {
	var id string
	err := tx.QueryRowContext(ctx, `SELECT id FROM areas WHERE name = ? COLLATE NOCASE ORDER BY position, id LIMIT 1`, name).Scan(&id)
	if err == nil || !errors.Is(err, sql.ErrNoRows) {
		return id, err
	}
	id = ids.New()
	_, err = tx.ExecContext(ctx, `INSERT INTO areas (id, name, position, created_at)
		VALUES (?, ?, (SELECT COALESCE(MAX(position)+1, 0) FROM areas), ?)`, id, name, ts(time.Now()))
	eff.touched["area:"+id] = true
	return id, err
}

func replaceIdentifiers(ctx context.Context, tx *sql.Tx, pluginID, extDev string, idents []Identifier) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM device_identifiers WHERE plugin_id = ? AND external_device_id = ?`,
		pluginID, extDev); err != nil {
		return err
	}
	for _, id := range idents {
		if _, err := tx.ExecContext(ctx, `INSERT INTO device_identifiers (plugin_id, external_device_id, kind, value) VALUES (?,?,?,?)`,
			pluginID, extDev, id.Kind, id.Value); err != nil {
			return err
		}
	}
	return nil
}

func capAttributes(pc PluginCapability) (string, error) {
	attrs := map[string]any{}
	for k, v := range pc.Attributes {
		attrs[k] = v
	}
	if pc.DisplayHint != "" {
		attrs["display_hint"] = pc.DisplayHint
	}
	b, err := json.Marshal(attrs)
	if err != nil {
		return "", fmt.Errorf("%w: capability %q attributes: %v", ErrInvalid, pc.ExternalID, err)
	}
	return string(b), nil
}

// upsertCapability updates a known capability in place or creates it on the
// manually assigned device (rule 1) or devID. It returns the devices that
// lost a capability because it was replaced (type change).
func (r *Registry) upsertCapability(ctx context.Context, tx *sql.Tx, pluginID, extDev, devID string, pc PluginCapability, eff *effects) ([]string, error) {
	attrs, err := capAttributes(pc)
	if err != nil {
		return nil, err
	}
	var capID, curDev, curType string
	err = tx.QueryRowContext(ctx, `SELECT c.id, c.device_id, c.type FROM capability_sources cs
		JOIN capabilities c ON c.id = cs.capability_id
		WHERE cs.plugin_id = ? AND cs.external_capability_id = ?`, pluginID, pc.ExternalID).Scan(&capID, &curDev, &curType)
	var left []string
	switch {
	case err == nil && CapType(curType) == pc.Type:
		res, err := tx.ExecContext(ctx, `UPDATE capabilities SET key = ?, confirms_state = ?, attributes = ?
			WHERE id = ? AND (key <> ? OR confirms_state <> ? OR attributes <> ?)`,
			pc.Key, b2i(pc.ConfirmsState), attrs,
			capID, pc.Key, b2i(pc.ConfirmsState), attrs)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			eff.device(curDev)
		}
		if err := followCapabilityNameTx(ctx, tx, capID, curDev, capabilityName(pc), eff); err != nil {
			return nil, err
		}
		_, err = tx.ExecContext(ctx, `UPDATE capability_sources SET external_device_id = ?
			WHERE plugin_id = ? AND external_capability_id = ?`, extDev, pluginID, pc.ExternalID)
		return nil, err
	case err == nil: // type changed: replace
		if err := r.dropSourceTx(ctx, tx, pluginID, pc.ExternalID, capID, curDev, eff); err != nil {
			return nil, err
		}
		left = []string{curDev}
	case !errors.Is(err, sql.ErrNoRows):
		return nil, err
	}
	target := devID
	// Groups never receive plugin capabilities, even if an assignment pointed there.
	err = tx.QueryRowContext(ctx, `SELECT ma.device_id FROM manual_assignments ma
		JOIN devices d ON d.id = ma.device_id AND d.is_group = 0
		WHERE ma.plugin_id = ? AND ma.external_capability_id = ?`, pluginID, pc.ExternalID).Scan(&target)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	name := capabilityName(pc)
	capID = ids.New()
	if _, err := tx.ExecContext(ctx, `INSERT INTO capabilities (id, device_id, key, name, plugin_name, type, security_relevant, confirms_state, attributes, disabled, position)
		VALUES (?,?,?,?,?,?,?,?,?,?, (SELECT COALESCE(MAX(position)+1, 0) FROM capabilities WHERE device_id = ?))`,
		capID, target, pc.Key, name, name, string(pc.Type), b2i(initialSecurityRelevant(pc)), b2i(pc.ConfirmsState), attrs, b2i(pc.Diagnostic), target); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO capability_state (capability_id) VALUES (?)`, capID); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO capability_sources (capability_id, plugin_id, external_device_id, external_capability_id)
		VALUES (?,?,?,?)`, capID, pluginID, extDev, pc.ExternalID); err != nil {
		return nil, err
	}
	eff.device(target)
	return left, nil
}

// capabilityName is the name a plugin gives pc, with fallbacks to its key and
// external ID.
func capabilityName(pc PluginCapability) string {
	if name := strings.TrimSpace(pc.Name); name != "" {
		return name
	}
	if pc.Key != "" {
		return pc.Key
	}
	return pc.ExternalID
}

// followCapabilityNameTx is followDeviceNameTx for capabilities (same edge
// case); a capability with several sources keeps its name and loses its
// plugin_name.
func followCapabilityNameTx(ctx context.Context, tx *sql.Tx, capID, devID, reported string, eff *effects) error {
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM capability_sources WHERE capability_id = ?`, capID).Scan(&n); err != nil {
		return err
	}
	if n != 1 {
		_, err := tx.ExecContext(ctx, `UPDATE capabilities SET plugin_name = NULL WHERE id = ? AND plugin_name IS NOT NULL`, capID)
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE capabilities SET plugin_name = ?,
		name = CASE WHEN name = plugin_name THEN ? ELSE name END
		WHERE id = ? AND plugin_name IS NOT ?`, reported, reported, capID, reported)
	if err != nil {
		return err
	}
	if c, _ := res.RowsAffected(); c > 0 {
		eff.device(devID)
	}
	return nil
}

// removeCapabilitiesTx drops the plugin's sources for extDev whose external
// capability is not in keep (nil keeps none). A capability without any
// source left is deleted together with its grants. It returns the devices
// that lost a capability.
func (r *Registry) removeCapabilitiesTx(ctx context.Context, tx *sql.Tx, pluginID, extDev string, keep map[string]bool, eff *effects) ([]string, error) {
	type src struct{ capID, extCap, devID string }
	rows, err := tx.QueryContext(ctx, `SELECT cs.capability_id, cs.external_capability_id, c.device_id
		FROM capability_sources cs JOIN capabilities c ON c.id = cs.capability_id
		WHERE cs.plugin_id = ? AND cs.external_device_id = ? ORDER BY cs.external_capability_id`, pluginID, extDev)
	if err != nil {
		return nil, err
	}
	var gone []src
	for rows.Next() {
		var s src
		if err := rows.Scan(&s.capID, &s.extCap, &s.devID); err != nil {
			rows.Close()
			return nil, err
		}
		if !keep[s.extCap] {
			gone = append(gone, s)
		}
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var touched []string
	for _, s := range gone {
		if err := r.dropSourceTx(ctx, tx, pluginID, s.extCap, s.capID, s.devID, eff); err != nil {
			return nil, err
		}
		touched = append(touched, s.devID)
	}
	return touched, nil
}

// dropSourceTx deletes one plugin source of a capability; a capability
// without any source left is deleted together with its grants.
func (r *Registry) dropSourceTx(ctx context.Context, tx *sql.Tx, pluginID, extCap, capID, devID string, eff *effects) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM capability_sources WHERE plugin_id = ? AND external_capability_id = ?`,
		pluginID, extCap); err != nil {
		return err
	}
	var left int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM capability_sources WHERE capability_id = ?`, capID).Scan(&left); err != nil {
		return err
	}
	if left > 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM capabilities WHERE id = ?`, capID); err != nil {
		return err
	}
	n, err := r.grants.DeleteByTargetTx(ctx, tx, policy.TargetCapability, capID)
	if err != nil {
		return err
	}
	eff.grants += n
	eff.device(devID)
	return nil
}

// cleanupDevicesTx deletes those of the given devices that have neither
// capabilities nor plugin devices left (groups excepted).
func (r *Registry) cleanupDevicesTx(ctx context.Context, tx *sql.Tx, devIDs []string, eff *effects) error {
	done := map[string]bool{}
	for _, id := range devIDs {
		if done[id] {
			continue
		}
		done[id] = true
		var orphan bool
		err := tx.QueryRowContext(ctx, `SELECT is_group = 0
			AND NOT EXISTS (SELECT 1 FROM capabilities WHERE device_id = d.id)
			AND NOT EXISTS (SELECT 1 FROM plugin_devices WHERE device_id = d.id)
			FROM devices d WHERE d.id = ?`, id).Scan(&orphan)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if !orphan {
			continue
		}
		n, err := r.deleteDeviceTx(ctx, tx, id)
		if err != nil {
			return err
		}
		eff.grants += n
		eff.device(id)
	}
	return nil
}

// suggestMerges creates an open suggestion for every device of another
// plugin sharing a weak (rule 5) or, for ambiguous strong matches (rule 3),
// a strong identifier with devID. Existing pairs (open, accepted or
// rejected) are left as they are.
func suggestMerges(ctx context.Context, tx *sql.Tx, pluginID, devID string, idents []Identifier, strong bool) error {
	cond, args := identifierFilter(idents, strong)
	if cond == "" {
		return nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT pd.device_id, di.kind FROM device_identifiers di
		JOIN plugin_devices pd ON pd.plugin_id = di.plugin_id AND pd.external_device_id = di.external_device_id
		WHERE di.plugin_id <> ? AND pd.device_id <> ? AND (`+cond+`)
		ORDER BY pd.device_id, di.kind`, append([]any{pluginID, devID}, args...)...)
	if err != nil {
		return err
	}
	reasons := map[string][]string{}
	var order []string
	for rows.Next() {
		var other, kind string
		if err := rows.Scan(&other, &kind); err != nil {
			rows.Close()
			return err
		}
		if _, ok := reasons[other]; !ok {
			order = append(order, other)
		}
		reasons[other] = append(reasons[other], kind)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, other := range order {
		a, b := devID, other
		if b < a {
			a, b = b, a
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO merge_suggestions (id, device_a, device_b, reason, status, created_at)
			VALUES (?,?,?,?,'open',?) ON CONFLICT (device_a, device_b) DO NOTHING`,
			ids.New(), a, b, strings.Join(reasons[other], ","), ts(time.Now())); err != nil {
			return err
		}
	}
	return nil
}

// initialSecurityRelevant is the security relevance of a new plugin
// capability: always for lock, alarm and camera; for other types when the
// plugin asks for it with attributes.security_relevant = true (e.g. a door
// release modelled as a button). Commands on it then need a confirmation; an
// admin can still change it afterwards (only lock, alarm and camera stay fixed).
func initialSecurityRelevant(pc PluginCapability) bool {
	if DefaultSecurityRelevant(pc.Type) {
		return true
	}
	v, _ := pc.Attributes["security_relevant"].(bool)
	return v
}
