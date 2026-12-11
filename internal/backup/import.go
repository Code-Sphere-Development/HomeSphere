package backup

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"smarthome/internal/calendar"
	"smarthome/internal/dashboards"
	"smarthome/internal/devices"
	"smarthome/internal/identity"
	"smarthome/internal/ids"
	"smarthome/internal/plugins"
	"smarthome/internal/policy"
	"smarthome/internal/settings"
	"smarthome/internal/store"
	"smarthome/internal/tasks"
)

// ErrInvalidImport wraps every error caused by the imported files
// (syntax, unknown fields, unknown references, refused changes); nothing
// is applied then.
var ErrInvalidImport = errors.New("backup: invalid import")

// Actions of a Change.
const (
	ActionCreate    = "create"
	ActionUpdate    = "update"
	ActionUnchanged = "unchanged"
	// ActionSkipped: the entity's value was not applied (see Reason).
	ActionSkipped = "skipped"
)

// Reasons of a skipped change.
const (
	// ReasonNotWritable: the imported backup_target_dir is not a writable
	// directory on this server (the share is not mounted here); it is
	// imported as empty (no copies) instead of refusing the import.
	ReasonNotWritable = "not_writable"
)

// Change is what an import does (or, in a dry run, would do) to one
// entity of the files. Kind is setting, role, area, device, group, user,
// grant, dashboard or plugin; ID is the entity's ID (the key of a
// setting). Action skipped (with Reason) marks a value that was not
// applied as given.
type Change struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Action string `json:"action"`
	Reason string `json:"reason,omitempty"`
}

// Summarize counts changes per action.
func Summarize(changes []Change) map[string]int {
	n := map[string]int{ActionCreate: 0, ActionUpdate: 0, ActionUnchanged: 0, ActionSkipped: 0}
	for _, c := range changes {
		n[c.Action]++
	}
	return n
}

// ImportOptions control an import.
type ImportOptions struct {
	// DryRun computes the changes without applying them.
	DryRun bool
	// ActorUserID is the administrator importing (empty for the CLI): the
	// import may not change their own admin or disabled flag, so they
	// cannot lock themselves out.
	ActorUserID string
}

// Import applies an export: every entity of the files is created or
// updated by its ID, all in one transaction – if anything is invalid,
// nothing is applied. Nothing is deleted. Rules:
//
//   - The rules of the domain packages apply: capability types, display
//     overrides and security relevance (devices.ValidateCapability), group
//     members (devices.SetGroupMembersTx; group types are derived again),
//     grants (policy.ValidateGrant), user fields
//     (identity.ValidateUserFields).
//   - References (roles of users, areas of devices, grant subjects and
//     targets, group members, access list entries) must exist after the
//     import, else ErrInvalidImport. Usernames, role names and dashboard
//     slugs used by another ID are refused (naming both IDs), not merged.
//   - Default dashboards (with a template) are matched by template: this
//     installation's default takes the imported ID (navigation and start
//     preferences move along) and is updated from the file.
//   - Credentials are never touched: existing users keep password, PIN
//     and second factor; new users are created disabled and without a
//     password (an administrator sets one and enables them), and a person
//     without a password stays disabled whatever the file says.
//   - The importing administrator's own admin and disabled flags cannot
//     change, and an import may not leave no active administrator.
//   - An imported backup_target_dir that is not a writable directory here
//     (the share is not mounted on this server) is imported as empty and
//     listed as skipped (reason not_writable) instead of refusing the
//     import.
//   - Plugin configurations go through the plugins package
//     (Config.Plugins): validated against the manifest's schema, secret
//     fields sealed, null keeps the stored secret; a plugin that is not
//     installed cannot be imported.
//   - Lists that belong to an entity (roles of a user, members of a group,
//     layouts and access list of a dashboard) are replaced; plugin sources
//     and manual assignments of devices are added or moved.
//
// The result lists every entity of the files with its action.
func (s *Service) Import(ctx context.Context, b Bundle, opts ImportOptions) ([]Change, error) {
	in, err := parseBundle(b)
	if err != nil {
		return nil, err
	}
	if in.Settings != nil && s.cfg.Settings == nil {
		return nil, errors.New("backup: importing settings needs the settings registry")
	}
	var afterImport func(ctx context.Context, changes []Change)
	if s.cfg.BeforeImport != nil && !opts.DryRun {
		afterImport = s.cfg.BeforeImport(ctx)
	}
	tx, err := s.cfg.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	before, err := load(ctx, tx, s.cfg.Settings, s.cfg.Plugins)
	if err != nil {
		return nil, err
	}
	im := &importer{ctx: ctx, tx: tx, st: s.cfg.Settings, pc: s.cfg.Plugins, now: store.FormatTime(s.cfg.Now()), opts: opts,
		bgDir: s.cfg.Layout.DashboardBackgrounds()}
	if err := im.apply(in); err != nil {
		return nil, err
	}
	after, err := load(ctx, tx, s.cfg.Settings, s.cfg.Plugins)
	if err != nil {
		return nil, err
	}
	changes, err := diff(in, before, after, im.skipped)
	if err != nil {
		return nil, err
	}
	if opts.DryRun {
		return changes, nil // rolled back
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if s.cfg.OnImported != nil {
		s.cfg.OnImported(ctx, changes)
	}
	if afterImport != nil {
		afterImport(ctx, changes)
	}
	return changes, nil
}

// input is the parsed files; a nil field means the file was not there.
type input struct {
	Settings      map[string]any
	Roles         []Role
	Floors        []Floor
	DeletedFloors []string
	Zones         []Zone
	Areas         []Area
	Devices       []Device
	Groups        []Device
	Users         []User
	Grants        []Grant
	Dashboards    []Dashboard
	Plugins       []Plugin
	TaskLists     []TaskList
	Tasks         []Task
	Calendars     []CalendarSource
}

func parseBundle(b Bundle) (*input, error) {
	in := &input{}
	targets := map[string]any{
		"settings.yaml": &in.Settings, "roles.yaml": &in.Roles, "floors.yaml": &in.Floors, "deleted_floors.yaml": &in.DeletedFloors,
		"zones.yaml": &in.Zones, "areas.yaml": &in.Areas, "devices.yaml": &in.Devices,
		"groups.yaml": &in.Groups, "users.yaml": &in.Users, "grants.yaml": &in.Grants, "dashboards.yaml": &in.Dashboards,
		"plugins.yaml": &in.Plugins, "task_lists.yaml": &in.TaskLists, "tasks.yaml": &in.Tasks, "calendars.yaml": &in.Calendars,
	}
	known := 0
	for name, raw := range b {
		dst, ok := targets[name]
		if !ok {
			return nil, fmt.Errorf("%w: unknown file %s", ErrInvalidImport, name)
		}
		known++
		dec := yaml.NewDecoder(bytes.NewReader(raw))
		dec.KnownFields(true)
		err := dec.Decode(dst)
		if errors.Is(err, io.EOF) {
			err = nil // empty file
		}
		if err != nil {
			return nil, fmt.Errorf("%w: %s: %v", ErrInvalidImport, name, err)
		}
		// Mark the file as present even if it is an empty list.
		switch v := dst.(type) {
		case *map[string]any:
			if *v == nil {
				*v = map[string]any{}
			}
		default:
			rv := reflect.ValueOf(dst).Elem()
			if rv.IsNil() {
				rv.Set(reflect.MakeSlice(rv.Type(), 0, 0))
			}
		}
	}
	if known == 0 {
		return nil, fmt.Errorf("%w: no export files", ErrInvalidImport)
	}
	return in, nil
}

// importer applies an input within one transaction.
type importer struct {
	ctx  context.Context
	tx   *sql.Tx
	st   *settings.Service
	pc   PluginConfigs
	now  string
	opts ImportOptions
	// bgDir holds the background images of dashboards ("" none).
	bgDir string
	// skipped: "kind/id" → reason of entities not applied as given.
	skipped map[string]string
}

func invalid(kind, id, format string, args ...any) error {
	return fmt.Errorf("%w: %s %q: %s", ErrInvalidImport, kind, id, fmt.Sprintf(format, args...))
}

// isConstraint reports whether err is an SQLite constraint violation:
// UNIQUE, CHECK, FOREIGN KEY, NOT NULL and RAISE(ABORT) in a trigger
// (primary result code SQLITE_CONSTRAINT).
func isConstraint(err error) bool {
	var se *sqlite.Error
	return errors.As(err, &se) && se.Code()&0xff == sqlite3.SQLITE_CONSTRAINT
}

// exec runs a statement; constraint violations (duplicate names, slugs,
// triggers, …) are errors of the input.
func (im *importer) exec(kind, id, query string, args ...any) error {
	_, err := im.tx.ExecContext(im.ctx, query, args...)
	if isConstraint(err) {
		return invalid(kind, id, "%v", err)
	}
	if err != nil {
		return fmt.Errorf("backup: import %s %s: %w", kind, id, err)
	}
	return nil
}

// domain wraps an error of a domain package's validation (ErrInvalid of
// devices, policy, identity) as an error of the input.
func domain(kind, id string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, devices.ErrInvalid) || errors.Is(err, devices.ErrGroupCycle) ||
		errors.Is(err, policy.ErrInvalid) || strings.HasPrefix(err.Error(), "identity: ") {
		return invalid(kind, id, "%v", err)
	}
	return err
}

func (im *importer) exists(table, id string) (bool, error) {
	var n int
	err := im.tx.QueryRowContext(im.ctx, `SELECT COUNT(*) FROM `+table+` WHERE id = ?`, id).Scan(&n)
	return n > 0, err
}

// mustExist fails with ErrInvalidImport if table has no row id.
func (im *importer) mustExist(kind, id, what, table, ref string) error {
	ok, err := im.exists(table, ref)
	if err != nil {
		return err
	}
	if !ok {
		return invalid(kind, id, "unknown %s %q", what, ref)
	}
	return nil
}

// otherWith returns the ID of another row of table whose column equals
// value ("" if none).
func (im *importer) otherWith(table, column, value, id string) (string, error) {
	var other string
	err := im.tx.QueryRowContext(im.ctx, `SELECT id FROM `+table+` WHERE `+column+` = ? AND id <> ? LIMIT 1`, value, id).Scan(&other)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return other, err
}

// uniqueIDs fails if an ID is empty or appears twice in one file.
func uniqueIDs[T any](kind string, list []T, id func(T) string) error {
	seen := map[string]bool{}
	for _, x := range list {
		v := id(x)
		if v == "" {
			return invalid(kind, "", "id required")
		}
		if seen[v] {
			return invalid(kind, v, "appears twice")
		}
		seen[v] = true
	}
	return nil
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// encodeJSON stores a value decoded from YAML as JSON (def for nil).
func encodeJSON(kind, id, field string, v any, def string) (string, error) {
	if v == nil {
		return def, nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return "", invalid(kind, id, "%s: %v", field, err)
	}
	return string(raw), nil
}

func (im *importer) apply(in *input) error {
	steps := []func(*input) error{
		im.settings, im.roles, im.floors, im.deletedFloors, im.zones, im.areas, im.devices, im.users, im.grants, im.dashboards, im.plugins,
		im.taskLists, im.tasks, im.calendars,
	}
	for _, step := range steps {
		if err := step(in); err != nil {
			return err
		}
	}
	return nil
}

func (im *importer) settings(in *input) error {
	for _, key := range slices.Sorted(maps.Keys(in.Settings)) {
		raw, err := json.Marshal(in.Settings[key])
		if err != nil {
			return invalid("setting", key, "%v", err)
		}
		stored, err := im.st.StoredValue(key, raw)
		if err != nil && key == SettingTargetDir && unwritableTarget(in.Settings[key]) {
			// The share of the exporting server is not mounted here: no
			// copies until an administrator sets a target.
			stored, err = im.st.StoredValue(key, json.RawMessage(`""`))
			im.skip("setting", key, ReasonNotWritable)
		}
		if err != nil {
			return invalid("setting", key, "%v", err)
		}
		if err := im.exec("setting", key, `INSERT INTO settings (key, value) VALUES (?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, string(stored)); err != nil {
			return err
		}
	}
	return nil
}

// unwritableTarget reports whether v is an absolute path that is not a
// writable directory here (a relative path stays an error).
func unwritableTarget(v any) bool {
	dir, ok := v.(string)
	return ok && filepath.IsAbs(dir) && checkWritableDir(dir) != nil
}

func (im *importer) skip(kind, id, reason string) {
	if im.skipped == nil {
		im.skipped = map[string]string{}
	}
	im.skipped[kind+"/"+id] = reason
}

func (im *importer) roles(in *input) error {
	if err := uniqueIDs("role", in.Roles, func(r Role) string { return r.ID }); err != nil {
		return err
	}
	for _, r := range in.Roles {
		if strings.TrimSpace(r.Name) == "" {
			return invalid("role", r.ID, "name required")
		}
		if other, err := im.otherWith("roles", "name", r.Name, r.ID); err != nil {
			return err
		} else if other != "" {
			return invalid("role", r.ID, "name %q is used by role %s", r.Name, other)
		}
		if err := im.exec("role", r.ID, `INSERT INTO roles (id, name, require_2fa, created_at) VALUES (?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET name = excluded.name, require_2fa = excluded.require_2fa`,
			r.ID, r.Name, b2i(r.Require2FA), im.now); err != nil {
			return err
		}
	}
	return nil
}

// zones imports zones.yaml (absent in exports of versions before zones).
// The location is validated like the API does (both coordinates or none,
// ranges, radius bounds).
func (im *importer) zones(in *input) error {
	if err := uniqueIDs("zone", in.Zones, func(z Zone) string { return z.ID }); err != nil {
		return err
	}
	for _, z := range in.Zones {
		if strings.TrimSpace(z.Name) == "" {
			return invalid("zone", z.ID, "name required")
		}
		if (z.Latitude == nil) != (z.Longitude == nil) {
			return invalid("zone", z.ID, "latitude and longitude belong together")
		}
		if z.Latitude != nil && (*z.Latitude < -90 || *z.Latitude > 90 || *z.Longitude < -180 || *z.Longitude > 180) {
			return invalid("zone", z.ID, "coordinates out of range")
		}
		if z.RadiusM != nil && (z.Latitude == nil || *z.RadiusM < 10 || *z.RadiusM > 50000) {
			return invalid("zone", z.ID, "radius must be between 10 and 50000 metres and needs a location")
		}
		if err := im.exec("zone", z.ID, `INSERT INTO zones (id, name, icon, address, latitude, longitude, radius_m, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET name = excluded.name, icon = excluded.icon, address = excluded.address,
				latitude = excluded.latitude, longitude = excluded.longitude, radius_m = excluded.radius_m`,
			z.ID, z.Name, z.Icon, z.Address, z.Latitude, z.Longitude, z.RadiusM, im.now); err != nil {
			return err
		}
	}
	return nil
}

func (im *importer) floors(in *input) error {
	if err := uniqueIDs("floor", in.Floors, func(f Floor) string { return f.ID }); err != nil {
		return err
	}
	for _, f := range in.Floors {
		if strings.TrimSpace(f.Name) == "" {
			return invalid("floor", f.ID, "name required")
		}
		if err := im.exec("floor", f.ID, `INSERT INTO floors (id, name, level, icon, created_at) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET name = excluded.name, level = excluded.level, icon = excluded.icon`,
			f.ID, f.Name, f.Level, f.Icon, im.now); err != nil {
			return err
		}
	}
	return nil
}

// deletedFloors imports deleted_floors.yaml (absent in older exports):
// names of floors that exist (after floors.yaml) are not remembered as
// deleted, as when an administrator creates a floor of that name.
func (im *importer) deletedFloors(in *input) error {
	for _, name := range in.DeletedFloors {
		if strings.TrimSpace(name) == "" {
			return invalid("deleted floor", name, "name required")
		}
		if err := im.exec("deleted floor", name, `INSERT INTO deleted_floor_names (name, deleted_at) VALUES (?, ?)
			ON CONFLICT(name) DO NOTHING`, name, im.now); err != nil {
			return err
		}
	}
	if len(in.DeletedFloors) == 0 {
		return nil
	}
	_, err := im.tx.ExecContext(im.ctx, `DELETE FROM deleted_floor_names WHERE name IN (SELECT name FROM floors)`)
	return err
}

// areas imports areas.yaml. The area's floor_manual is taken as exported;
// an export without it (older versions) counts a floor in the file as the
// configuration's decision: integrations do not override it afterwards.
func (im *importer) areas(in *input) error {
	if err := uniqueIDs("area", in.Areas, func(a Area) string { return a.ID }); err != nil {
		return err
	}
	for _, a := range in.Areas {
		if strings.TrimSpace(a.Name) == "" {
			return invalid("area", a.ID, "name required")
		}
		if a.FloorID != nil {
			if err := im.mustExist("area", a.ID, "floor", "floors", *a.FloorID); err != nil {
				return err
			}
		}
		if a.ZoneID != nil {
			if err := im.mustExist("area", a.ID, "zone", "zones", *a.ZoneID); err != nil {
				return err
			}
		}
		if err := im.exec("area", a.ID, `INSERT INTO areas (id, name, position, floor_id, floor_manual, zone_id, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET name = excluded.name, position = excluded.position, floor_id = excluded.floor_id,
				floor_manual = MAX(floor_manual, excluded.floor_manual), zone_id = excluded.zone_id`,
			a.ID, a.Name, a.Position, a.FloorID, b2i(floorManual(a)), a.ZoneID, im.now); err != nil {
			return err
		}
	}
	return nil
}

// floorManual is the floor_manual of an imported area (see areas).
func floorManual(a Area) bool {
	if a.FloorManual != nil {
		return *a.FloorManual
	}
	return a.FloorID != nil
}

// devices imports devices.yaml and groups.yaml with the registry's rules
// (devices.ValidateCapability, devices.SetGroupMembersTx): devices and
// capabilities first, then the group members (which may point at any
// capability), then the derived group types and states are recomputed
// (devices.SyncGroupsTx) and the groups' display overrides checked
// against them. The type of a group in the file is therefore only a
// starting value.
func (im *importer) devices(in *input) error {
	all := slices.Concat(in.Devices, in.Groups)
	if err := uniqueIDs("device", all, func(d Device) string { return d.ID }); err != nil {
		return err
	}
	var caps []Capability
	for _, d := range all {
		caps = append(caps, d.Capabilities...)
	}
	if err := uniqueIDs("capability", caps, func(c Capability) string { return c.ID }); err != nil {
		return err
	}
	for _, d := range in.Devices {
		if err := im.device(d, false); err != nil {
			return err
		}
	}
	for _, g := range in.Groups {
		if len(g.Capabilities) != 1 {
			return invalid("group", g.ID, "a group has exactly one capability")
		}
		if err := im.device(g, true); err != nil {
			return err
		}
	}
	for _, g := range in.Groups {
		c := g.Capabilities[0]
		if err := domain("group", g.ID, devices.SetGroupMembersTx(im.ctx, im.tx, c.ID, c.Members)); err != nil {
			return err
		}
	}
	if err := devices.SyncGroupsTx(im.ctx, im.tx); err != nil {
		return err
	}
	for _, g := range in.Groups {
		c := g.Capabilities[0]
		if err := domain("group", g.ID, devices.CheckGroupDisplayTx(im.ctx, im.tx, c.ID, c.DisplayOverride)); err != nil {
			return err
		}
	}
	return nil
}

func (im *importer) device(d Device, group bool) error {
	kind := "device"
	if group {
		kind = "group"
	}
	if strings.TrimSpace(d.Name) == "" {
		return invalid(kind, d.ID, "name required")
	}
	var wasGroup bool
	err := im.tx.QueryRowContext(im.ctx, `SELECT is_group FROM devices WHERE id = ?`, d.ID).Scan(&wasGroup)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return err
	case wasGroup != group:
		return invalid(kind, d.ID, "exists as a %s", map[bool]string{true: "group", false: "device"}[wasGroup])
	}
	if d.AreaID != nil {
		if err := im.mustExist(kind, d.ID, "area", "areas", *d.AreaID); err != nil {
			return err
		}
	}
	if group && (len(d.PluginDevices) > 0 || len(d.ManualAssignments) > 0) {
		return invalid(kind, d.ID, "groups have no plugin devices or manual assignments")
	}
	if err := im.exec(kind, d.ID, `INSERT INTO devices (id, name, plugin_name, area_id, manufacturer, model, category, is_group,
		area_from_import, created_at, disabled) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name = excluded.name, plugin_name = excluded.plugin_name, area_id = excluded.area_id, manufacturer = excluded.manufacturer,
		model = excluded.model, category = excluded.category, area_from_import = excluded.area_from_import,
		disabled = excluded.disabled`,
		d.ID, d.Name, d.PluginName, d.AreaID, d.Manufacturer, d.Model, d.Category, b2i(group), b2i(d.AreaFromImport), im.now, b2i(d.Disabled)); err != nil {
		return err
	}
	for _, c := range d.Capabilities {
		if err := im.capability(d.ID, c, group); err != nil {
			return err
		}
	}
	for _, p := range d.PluginDevices {
		if p.PluginID == "" || p.ExternalDeviceID == "" {
			return invalid(kind, d.ID, "plugin device needs plugin_id and external_device_id")
		}
		if err := im.exec(kind, d.ID, `INSERT INTO plugin_devices (plugin_id, external_device_id, device_id) VALUES (?, ?, ?)
			ON CONFLICT(plugin_id, external_device_id) DO UPDATE SET device_id = excluded.device_id`,
			p.PluginID, p.ExternalDeviceID, d.ID); err != nil {
			return err
		}
	}
	for _, m := range d.ManualAssignments {
		if m.PluginID == "" || m.ExternalCapabilityID == "" {
			return invalid(kind, d.ID, "manual assignment needs plugin_id and external_capability_id")
		}
		if err := im.exec(kind, d.ID, `INSERT INTO manual_assignments (plugin_id, external_capability_id, device_id) VALUES (?, ?, ?)
			ON CONFLICT(plugin_id, external_capability_id) DO UPDATE SET device_id = excluded.device_id`,
			m.PluginID, m.ExternalCapabilityID, d.ID); err != nil {
			return err
		}
	}
	return nil
}

func (im *importer) capability(deviceID string, c Capability, group bool) error {
	if c.Key == "" || c.Type == "" {
		return invalid("capability", c.ID, "key and type required (device %s)", deviceID)
	}
	if group {
		// Type and display of a group are checked after its members
		// (derived type).
		if !lightOrSwitch(c.Type) {
			return invalid("capability", c.ID, "a group is a light or switch, not %s", c.Type)
		}
		if len(c.Sources) > 0 {
			return invalid("capability", c.ID, "group capabilities have no plugin sources")
		}
	} else {
		if len(c.Members) > 0 {
			return invalid("capability", c.ID, "only group capabilities have members")
		}
		if err := domain("capability", c.ID, devices.ValidateCapability(devices.CapType(c.Type), c.DisplayOverride, c.SecurityRelevant)); err != nil {
			return err
		}
	}
	var oldType string
	err := im.tx.QueryRowContext(im.ctx, `SELECT type FROM capabilities WHERE id = ?`, c.ID).Scan(&oldType)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return err
	case group:
		c.Type = oldType // derived: recomputed after the members
	case oldType != c.Type:
		return invalid("capability", c.ID, "type %s cannot change to %s", oldType, c.Type)
	}
	ow, err := encodeJSON("capability", c.ID, "offline_windows", c.OfflineWindows, "[]")
	if err != nil {
		return err
	}
	attrs, err := encodeJSON("capability", c.ID, "attributes", c.Attributes, "{}")
	if err != nil {
		return err
	}
	if err := im.exec("capability", c.ID, `INSERT INTO capabilities (id, device_id, key, name, plugin_name, type, display_override,
		security_relevant, confirms_state, require_pin, expected_offline, offline_windows, stale_after_seconds, attributes, position, disabled)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET device_id = excluded.device_id, key = excluded.key, name = excluded.name,
		plugin_name = excluded.plugin_name,
		type = excluded.type, display_override = excluded.display_override, security_relevant = excluded.security_relevant,
		confirms_state = excluded.confirms_state, require_pin = excluded.require_pin, expected_offline = excluded.expected_offline,
		offline_windows = excluded.offline_windows, stale_after_seconds = excluded.stale_after_seconds,
		attributes = excluded.attributes, position = excluded.position, disabled = excluded.disabled`,
		c.ID, deviceID, c.Key, c.Name, c.PluginName, c.Type, c.DisplayOverride, b2i(c.SecurityRelevant), b2i(c.ConfirmsState),
		b2i(c.RequirePIN), b2i(c.ExpectedOffline), ow, c.StaleAfterSeconds, attrs, c.Position, b2i(c.Disabled)); err != nil {
		return err
	}
	// The registry expects a state row for every capability.
	if err := im.exec("capability", c.ID, `INSERT OR IGNORE INTO capability_state (capability_id) VALUES (?)`, c.ID); err != nil {
		return err
	}
	for _, src := range c.Sources {
		if src.PluginID == "" || src.ExternalCapabilityID == "" {
			return invalid("capability", c.ID, "source needs plugin_id and external_capability_id")
		}
		if err := im.exec("capability", c.ID, `INSERT INTO capability_sources (capability_id, plugin_id, external_device_id,
			external_capability_id) VALUES (?, ?, ?, ?)
			ON CONFLICT(plugin_id, external_capability_id) DO UPDATE SET capability_id = excluded.capability_id,
			external_device_id = excluded.external_device_id`,
			c.ID, src.PluginID, src.ExternalDeviceID, src.ExternalCapabilityID); err != nil {
			return err
		}
	}
	return nil
}

func lightOrSwitch(t string) bool { return t == "light" || t == "switch" }

func activeAdmins(ctx context.Context, tx *sql.Tx) (int, error) {
	var n int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE is_admin = 1 AND disabled = 0 AND kind = 'person'`).Scan(&n)
	return n, err
}

func (im *importer) users(in *input) error {
	if err := uniqueIDs("user", in.Users, func(u User) string { return u.ID }); err != nil {
		return err
	}
	if len(in.Users) == 0 {
		return nil
	}
	adminsBefore, err := activeAdmins(im.ctx, im.tx)
	if err != nil {
		return err
	}
	for _, u := range in.Users {
		if err := im.user(u); err != nil {
			return err
		}
	}
	if adminsBefore > 0 {
		n, err := activeAdmins(im.ctx, im.tx)
		if err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("%w: the import would leave no active administrator", ErrInvalidImport)
		}
	}
	return nil
}

func (im *importer) user(u User) error {
	if err := domain("user", u.ID, identity.ValidateUserFields(u.Username, u.Kind, u.Locale)); err != nil {
		return err
	}
	// Usernames are unique (case-insensitive); a different account with
	// the same name is not merged.
	var other string
	err := im.tx.QueryRowContext(im.ctx, `SELECT id FROM users WHERE username = ? AND id <> ? LIMIT 1`, u.Username, u.ID).Scan(&other)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return err
	default:
		return invalid("user", u.ID, "username %q is used by user %s", u.Username, other)
	}
	var (
		kind, password    string
		isAdmin, disabled bool
	)
	err = im.tx.QueryRowContext(im.ctx, `SELECT kind, password_hash, is_admin, disabled FROM users WHERE id = ?`, u.ID).
		Scan(&kind, &password, &isAdmin, &disabled)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		// New: disabled and without credentials until an administrator
		// sets a password and enables the account.
		if err := im.exec("user", u.ID, `INSERT INTO users (id, username, display_name, kind, locale, is_admin, disabled, created_at)
			VALUES (?, ?, ?, ?, ?, ?, 1, ?)`, u.ID, u.Username, u.DisplayName, u.Kind, u.Locale, b2i(u.IsAdmin), im.now); err != nil {
			return err
		}
	case err != nil:
		return err
	default:
		if kind != u.Kind {
			return invalid("user", u.ID, "kind %s cannot change to %s", kind, u.Kind)
		}
		if u.ID == im.opts.ActorUserID && (isAdmin != u.IsAdmin || disabled != u.Disabled) {
			return invalid("user", u.ID, "you cannot change your own admin or disabled flag by import")
		}
		// A person without a password stays disabled (an import never
		// enables an account nobody can sign in to).
		newDisabled := u.Disabled || (kind == identity.KindPerson && password == "")
		// Credentials (password, PIN, TOTP) stay as they are.
		if err := im.exec("user", u.ID, `UPDATE users SET username = ?, display_name = ?, locale = ?, is_admin = ?, disabled = ?
			WHERE id = ?`, u.Username, u.DisplayName, u.Locale, b2i(u.IsAdmin), b2i(newDisabled), u.ID); err != nil {
			return err
		}
	}
	if err := im.exec("user", u.ID, `DELETE FROM user_roles WHERE user_id = ?`, u.ID); err != nil {
		return err
	}
	for _, r := range u.Roles {
		if err := im.mustExist("user", u.ID, "role", "roles", r); err != nil {
			return err
		}
		if err := im.exec("user", u.ID, `INSERT OR IGNORE INTO user_roles (user_id, role_id) VALUES (?, ?)`, u.ID, r); err != nil {
			return err
		}
	}
	return nil
}

// grantTargets maps a grant target kind to the table of its targets.
var grantTargets = map[policy.TargetKind]string{policy.TargetArea: "areas", policy.TargetDevice: "devices",
	policy.TargetCapability: "capabilities"}

func (im *importer) grants(in *input) error {
	if err := uniqueIDs("grant", in.Grants, func(g Grant) string { return g.ID }); err != nil {
		return err
	}
	for _, g := range in.Grants {
		if err := im.grant(g); err != nil {
			return err
		}
	}
	return nil
}

func (im *importer) grant(g Grant) error {
	pg := policy.Grant{ID: g.ID, UserID: g.UserID, RoleID: g.RoleID, Target: policy.TargetKind(g.TargetKind),
		TargetID: g.TargetID, Level: policy.Level(g.Level)}
	var err error
	if pg.ValidFrom, err = grantTime(g.ID, "valid_from", g.ValidFrom); err != nil {
		return err
	}
	if pg.ValidUntil, err = grantTime(g.ID, "valid_until", g.ValidUntil); err != nil {
		return err
	}
	if err := domain("grant", g.ID, policy.ValidateGrant(pg)); err != nil {
		return err
	}
	if g.UserID != "" {
		if err := im.mustExist("grant", g.ID, "user", "users", g.UserID); err != nil {
			return err
		}
	} else if err := im.mustExist("grant", g.ID, "role", "roles", g.RoleID); err != nil {
		return err
	}
	if table, ok := grantTargets[pg.Target]; ok {
		if err := im.mustExist("grant", g.ID, g.TargetKind, table, g.TargetID); err != nil {
			return err
		}
	}
	return im.exec("grant", g.ID, `INSERT INTO grants (id, user_id, role_id, target_kind, target_id, level, valid_from, valid_until, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET user_id = excluded.user_id, role_id = excluded.role_id, target_kind = excluded.target_kind,
		target_id = excluded.target_id, level = excluded.level, valid_from = excluded.valid_from, valid_until = excluded.valid_until`,
		g.ID, nullIfEmpty(g.UserID), nullIfEmpty(g.RoleID), g.TargetKind, g.TargetID, g.Level,
		storedTime(pg.ValidFrom), storedTime(pg.ValidUntil), im.now)
}

// grantTime parses a grant time (RFC 3339).
func grantTime(id, field string, v *string) (*time.Time, error) {
	if v == nil {
		return nil, nil
	}
	t, err := store.ParseTime(*v)
	if err != nil {
		return nil, invalid("grant", id, "%s: want an RFC 3339 time", field)
	}
	return &t, nil
}

// storedTime is t in the stored layout (text order is time order).
func storedTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return store.FormatTime(*t)
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// formFactors are the layouts a dashboard can have.
var formFactors = map[string]bool{"phone": true, "tablet": true, "desktop": true}

func (im *importer) dashboards(in *input) error {
	if err := uniqueIDs("dashboard", in.Dashboards, func(d Dashboard) string { return d.ID }); err != nil {
		return err
	}
	for _, d := range in.Dashboards {
		if err := im.dashboard(d); err != nil {
			return err
		}
	}
	return nil
}

// adoptDefault handles a template dashboard (a default the server creates
// once per template): if this installation has the default of the same
// template under another ID, that dashboard takes the imported ID – its
// navigation and start preferences move along – and is then updated from
// the file. Exports of both installations then agree.
func (im *importer) adoptDefault(d Dashboard) error {
	if d.Template == nil {
		return nil
	}
	old, err := im.otherWith("dashboards", "template", *d.Template, d.ID)
	if err != nil || old == "" {
		return err
	}
	if ok, err := im.exists("dashboards", d.ID); err != nil {
		return err
	} else if ok {
		return invalid("dashboard", d.ID, "template %q belongs to dashboard %s", *d.Template, old)
	}
	// Copy under the new ID (slug and template are unique; both are set
	// from the file afterwards), move what points at it, remove the old row.
	if err := im.exec("dashboard", d.ID, `INSERT INTO dashboards (id, slug, title, icon, nav_icon, show_in_sidebar,
		position, template, created_at) SELECT ?, ?, title, icon, nav_icon, show_in_sidebar, position, NULL, created_at
		FROM dashboards WHERE id = ?`, d.ID, "import-"+d.ID, old); err != nil {
		return err
	}
	for _, q := range []string{
		`UPDATE dashboard_layouts SET dashboard_id = ? WHERE dashboard_id = ?`,
		`UPDATE dashboard_layout_floor SET dashboard_id = ? WHERE dashboard_id = ?`,
		`UPDATE nav_prefs SET dashboard_id = ? WHERE dashboard_id = ?`,
		`UPDATE start_prefs SET dashboard_id = ? WHERE dashboard_id = ?`,
		`UPDATE access_entries SET resource_id = ? WHERE resource_kind = 'dashboard' AND resource_id = ?`,
	} {
		if err := im.exec("dashboard", d.ID, q, d.ID, old); err != nil {
			return err
		}
	}
	return im.exec("dashboard", d.ID, `DELETE FROM dashboards WHERE id = ?`, old)
}

// background checks the background of d. The image file is not part of a
// backup: an "image" without a file on this installation becomes "none".
// A missing entry (older backup) is "none".
func (im *importer) background(d Dashboard) (dashboards.Background, error) {
	b := dashboards.Background{Kind: d.Background.Kind, Preset: d.Background.Preset, Dim: d.Background.Dim}
	if b.Kind == "" {
		b.Kind = dashboards.BackgroundNone
	}
	hasImage := false
	if b.Kind == dashboards.BackgroundImage {
		if hasImage = dashboards.BackgroundFileExists(im.bgDir, d.ID); !hasImage {
			return dashboards.Background{Kind: dashboards.BackgroundNone}, nil
		}
	}
	if err := dashboards.ValidateBackground(b, hasImage); err != nil {
		return b, invalid("dashboard", d.ID, "invalid background")
	}
	return b, nil
}

func (im *importer) dashboard(d Dashboard) error {
	if strings.TrimSpace(d.Slug) == "" || strings.TrimSpace(d.Title) == "" {
		return invalid("dashboard", d.ID, "slug and title required")
	}
	if err := im.adoptDefault(d); err != nil {
		return err
	}
	if other, err := im.otherWith("dashboards", "slug", d.Slug, d.ID); err != nil {
		return err
	} else if other != "" {
		return invalid("dashboard", d.ID, "slug %q is used by dashboard %s", d.Slug, other)
	}
	bg, err := im.background(d)
	if err != nil {
		return err
	}
	if err := im.exec("dashboard", d.ID, `INSERT INTO dashboards (id, slug, title, icon, nav_icon, show_in_sidebar, position, template, created_at, background, fill_gaps)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET slug = excluded.slug, title = excluded.title, icon = excluded.icon, nav_icon = excluded.nav_icon,
		show_in_sidebar = excluded.show_in_sidebar, position = excluded.position, template = excluded.template,
		background = excluded.background, fill_gaps = excluded.fill_gaps`,
		d.ID, d.Slug, d.Title, d.Icon, d.NavIcon, b2i(d.ShowInSidebar), d.Position, d.Template, im.now, bg.JSON(), b2i(d.FillGaps == nil || *d.FillGaps)); err != nil {
		return err
	}
	// Imported layouts get a revision above every earlier one, so an editor
	// still holding the replaced layout (or "none") gets a conflict instead
	// of overwriting the import (as dashboards.DeleteLayout keeps the floor).
	if err := im.exec("dashboard", d.ID, `INSERT INTO dashboard_layout_floor (dashboard_id, form_factor, revision)
		SELECT dashboard_id, form_factor, revision FROM dashboard_layouts WHERE dashboard_id = ?
		ON CONFLICT(dashboard_id, form_factor) DO UPDATE SET revision = MAX(revision, excluded.revision)`, d.ID); err != nil {
		return err
	}
	if err := im.exec("dashboard", d.ID, `DELETE FROM dashboard_layouts WHERE dashboard_id = ?`, d.ID); err != nil {
		return err
	}
	if err := im.exec("dashboard", d.ID, `DELETE FROM dashboard_tabs WHERE dashboard_id = ?`, d.ID); err != nil {
		return err
	}
	// A standard dashboard has only its generated tab main (dashboards.SetTabs
	// refuses own tabs there as well).
	if d.Template != nil && len(d.Tabs) > 0 {
		return invalid("dashboard", d.ID, "a standard dashboard has no own tabs")
	}
	in := make([]dashboards.Tab, len(d.Tabs))
	for i, t := range d.Tabs {
		in[i] = dashboards.Tab{ID: t.ID, Title: t.Title, Icon: t.Icon}
	}
	tabs, err := dashboards.ValidateTabs(in)
	if le := (*dashboards.LayoutError)(nil); errors.As(err, &le) {
		return invalid("dashboard", d.ID, "%s", le.Message)
	} else if err != nil {
		return err
	}
	seenTabs := map[string]bool{}
	for i, t := range tabs {
		seenTabs[t.ID] = true
		if err := im.exec("dashboard", d.ID, `INSERT INTO dashboard_tabs (dashboard_id, id, title, icon, position) VALUES (?, ?, ?, ?, ?)`,
			d.ID, t.ID, t.Title, t.Icon, i); err != nil {
			return err
		}
	}
	for _, ff := range slices.Sorted(maps.Keys(d.Layouts)) {
		if !formFactors[ff] {
			return invalid("dashboard", d.ID, "unknown form factor %q", ff)
		}
		if _, ok := d.Layouts[ff].(map[string]any); !ok {
			return invalid("dashboard", d.ID, "layout %s must be an object", ff)
		}
		// Content of tabs the dashboard does not have is dropped (no orphans).
		if lm, ok := d.Layouts[ff].(map[string]any); ok {
			if list, ok := lm["tabs"].([]any); ok {
				kept := make([]any, 0, len(list))
				for _, e := range list {
					if em, ok := e.(map[string]any); ok {
						if id, _ := em["id"].(string); (len(d.Tabs) == 0 && id == "main") || seenTabs[id] {
							kept = append(kept, e)
						}
					}
				}
				lm["tabs"] = kept
			}
		}
		raw, err := encodeJSON("dashboard", d.ID, "layout "+ff, d.Layouts[ff], "{}")
		if err != nil {
			return err
		}
		if err := im.exec("dashboard", d.ID, `INSERT INTO dashboard_layouts (dashboard_id, form_factor, layout_json, revision)
			VALUES (?, ?, ?, 1 + COALESCE((SELECT revision FROM dashboard_layout_floor WHERE dashboard_id = ? AND form_factor = ?), 0))`,
			d.ID, ff, raw, d.ID, ff); err != nil {
			return err
		}
	}
	if err := im.exec("dashboard", d.ID, `DELETE FROM access_entries WHERE resource_kind = 'dashboard' AND resource_id = ?`, d.ID); err != nil {
		return err
	}
	for _, a := range d.Access {
		if (a.UserID == "") == (a.RoleID == "") {
			return invalid("dashboard", d.ID, "access entry needs exactly one of user_id and role_id")
		}
		if a.UserID != "" {
			if err := im.mustExist("dashboard", d.ID, "user", "users", a.UserID); err != nil {
				return err
			}
		} else if err := im.mustExist("dashboard", d.ID, "role", "roles", a.RoleID); err != nil {
			return err
		}
		if err := im.exec("dashboard", d.ID, `INSERT INTO access_entries (id, resource_kind, resource_id, user_id, role_id, allowed)
			VALUES (?, 'dashboard', ?, ?, ?, ?)`, ids.New(), d.ID, nullIfEmpty(a.UserID), nullIfEmpty(a.RoleID), b2i(a.Allowed)); err != nil {
			return err
		}
	}
	return nil
}

func (im *importer) plugins(in *input) error {
	if err := uniqueIDs("plugin", in.Plugins, func(p Plugin) string { return p.ID }); err != nil {
		return err
	}
	if len(in.Plugins) > 0 && im.pc == nil {
		return errors.New("backup: importing plugin configurations needs the plugin manifests")
	}
	for _, p := range in.Plugins {
		if err := im.plugin(p); err != nil {
			return err
		}
	}
	return nil
}

// plugin imports a plugin's enabled flag and configuration through the
// plugins package (PluginConfigs.PrepareImportTx): validated against the
// manifest's schema, secret fields sealed, null keeps the stored secret.
// A plugin that is not installed here cannot be imported.
func (im *importer) plugin(p Plugin) error {
	cfg := map[string]any{}
	if p.Config != nil {
		m, ok := p.Config.(map[string]any)
		if !ok {
			return invalid("plugin", p.ID, "config must be an object")
		}
		cfg = m
	}
	pub, sec, err := im.pc.PrepareImportTx(im.ctx, im.tx, p.ID, cfg)
	switch {
	case errors.Is(err, plugins.ErrNotFound):
		return invalid("plugin", p.ID, "not installed")
	case errors.Is(err, plugins.ErrInvalidConfig):
		return invalid("plugin", p.ID, "%v", err)
	case err != nil:
		return err
	}
	return im.exec("plugin", p.ID, `INSERT INTO plugins (id, enabled, config_json, secret_fields, updated_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET enabled = excluded.enabled, config_json = excluded.config_json,
		secret_fields = excluded.secret_fields, updated_at = excluded.updated_at
		WHERE plugins.enabled IS NOT excluded.enabled OR plugins.config_json IS NOT excluded.config_json
		OR plugins.secret_fields IS NOT excluded.secret_fields`,
		p.ID, b2i(p.Enabled), pub, sec, im.now)
}

// entities maps kind → ID → YAML of each entity of c, for comparison.
func entities(c *config) (map[string]map[string][]byte, error) {
	out := map[string]map[string][]byte{}
	add := func(kind, id string, v any) error {
		raw, err := yaml.Marshal(v)
		if err != nil {
			return err
		}
		if out[kind] == nil {
			out[kind] = map[string][]byte{}
		}
		out[kind][id] = raw
		return nil
	}
	var errs []error
	for k, v := range c.Settings {
		errs = append(errs, add("setting", k, v))
	}
	for _, x := range c.Roles {
		errs = append(errs, add("role", x.ID, x))
	}
	for _, x := range c.Floors {
		errs = append(errs, add("floor", x.ID, x))
	}
	for _, x := range c.Areas {
		errs = append(errs, add("area", x.ID, x))
	}
	for _, x := range c.Devices {
		errs = append(errs, add("device", x.ID, x))
	}
	for _, x := range c.Groups {
		errs = append(errs, add("group", x.ID, x))
	}
	for _, x := range c.Users {
		errs = append(errs, add("user", x.ID, x))
	}
	for _, x := range c.Grants {
		errs = append(errs, add("grant", x.ID, x))
	}
	for _, x := range c.Dashboards {
		errs = append(errs, add("dashboard", x.ID, x))
	}
	for _, x := range c.Plugins {
		errs = append(errs, add("plugin", x.ID, x))
	}
	for _, x := range c.TaskLists {
		errs = append(errs, add("task_list", x.ID, x))
	}
	for _, x := range c.Tasks {
		errs = append(errs, add("task", x.ID, x))
	}
	for _, x := range c.Calendars {
		errs = append(errs, add("calendar_source", x.ID, x))
		for _, cal := range x.Calendars {
			errs = append(errs, add("calendar", cal.ID, cal))
		}
	}
	return out, errors.Join(errs...)
}

// diff lists every entity of in with what the import did to it, in file
// order and by ID.
func diff(in *input, before, after *config, skipped map[string]string) ([]Change, error) {
	b, err := entities(before)
	if err != nil {
		return nil, err
	}
	a, err := entities(after)
	if err != nil {
		return nil, err
	}
	var out []Change
	addAll := func(kind string, idList []string) {
		slices.Sort(idList)
		for _, id := range idList {
			old, existed := b[kind][id]
			action := ActionUnchanged
			switch {
			case !existed:
				action = ActionCreate
			case !bytes.Equal(old, a[kind][id]):
				action = ActionUpdate
			}
			c := Change{Kind: kind, ID: id, Action: action}
			if reason, ok := skipped[kind+"/"+id]; ok {
				c.Action, c.Reason = ActionSkipped, reason
			}
			out = append(out, c)
		}
	}
	idsOf := func(n int, id func(int) string) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = id(i)
		}
		return out
	}
	addAll("setting", slices.Collect(maps.Keys(in.Settings)))
	addAll("role", idsOf(len(in.Roles), func(i int) string { return in.Roles[i].ID }))
	addAll("floor", idsOf(len(in.Floors), func(i int) string { return in.Floors[i].ID }))
	addAll("area", idsOf(len(in.Areas), func(i int) string { return in.Areas[i].ID }))
	addAll("device", idsOf(len(in.Devices), func(i int) string { return in.Devices[i].ID }))
	addAll("group", idsOf(len(in.Groups), func(i int) string { return in.Groups[i].ID }))
	addAll("user", idsOf(len(in.Users), func(i int) string { return in.Users[i].ID }))
	addAll("grant", idsOf(len(in.Grants), func(i int) string { return in.Grants[i].ID }))
	addAll("dashboard", idsOf(len(in.Dashboards), func(i int) string { return in.Dashboards[i].ID }))
	addAll("plugin", idsOf(len(in.Plugins), func(i int) string { return in.Plugins[i].ID }))
	addAll("task_list", idsOf(len(in.TaskLists), func(i int) string { return in.TaskLists[i].ID }))
	addAll("task", idsOf(len(in.Tasks), func(i int) string { return in.Tasks[i].ID }))
	addAll("calendar_source", idsOf(len(in.Calendars), func(i int) string { return in.Calendars[i].ID }))
	var calIDs []string
	for _, x := range in.Calendars {
		for _, cal := range x.Calendars {
			calIDs = append(calIDs, cal.ID)
		}
	}
	addAll("calendar", calIDs)
	if out == nil {
		out = []Change{}
	}
	return out, nil
}

// existingOrEmpty returns id if the row exists in table, otherwise "": a
// reference to something this installation does not have (helper persons
// are not exported) is dropped instead of failing the import.
func (im *importer) existingOrEmpty(table, id string) (string, error) {
	if id == "" {
		return "", nil
	}
	ok, err := im.exists(table, id)
	if !ok || err != nil {
		return "", err
	}
	return id, nil
}

// validClock reports whether v is a time of day HH:MM.
func validClock(v string) bool {
	_, err := time.Parse("15:04", v)
	return err == nil && len(v) == 5
}

// taskLists imports task_lists.yaml (absent in older exports). A list's
// person is dropped if it does not exist here; its access list is replaced
// by the file's, leaving out entries of users or roles that do not exist.
func (im *importer) taskLists(in *input) error {
	if err := uniqueIDs("task list", in.TaskLists, func(l TaskList) string { return l.ID }); err != nil {
		return err
	}
	for _, l := range in.TaskLists {
		// Same limits as tasks.Store.
		l.Name, l.Icon = strings.TrimSpace(l.Name), strings.TrimSpace(l.Icon)
		if n := utf8.RuneCountInString(l.Name); n < 1 || n > tasks.MaxNameLen {
			return invalid("task list", l.ID, "name must have 1 to %d characters", tasks.MaxNameLen)
		}
		if l.Icon == "" {
			l.Icon = tasks.DefaultIcon
		}
		if len(l.Icon) > tasks.MaxIconLen {
			return invalid("task list", l.ID, "icon longer than %d characters", tasks.MaxIconLen)
		}
		if l.NotifyOverdueTime != "" && !validClock(l.NotifyOverdueTime) {
			return invalid("task list", l.ID, "notify_overdue_time %q is not HH:MM", l.NotifyOverdueTime)
		}
		source, pluginID, externalID, hasDue := "local", "", "", true
		switch l.Source {
		case "", "local":
		case "plugin":
			source, pluginID, externalID = "plugin", l.PluginID, l.ExternalID
			if l.HasDueDates != nil {
				hasDue = *l.HasDueDates
			}
			if !calendar.ValidPluginID(pluginID) || externalID == "" || len(externalID) > calendar.MaxURLLen {
				return invalid("task list", l.ID, "a plugin list needs plugin_id and external_id")
			}
		default:
			return invalid("task list", l.ID, "unknown source %q", l.Source)
		}
		// A list keeps its kind: turning a local list with its tasks into a
		// mirror (or back) would orphan its tasks.
		// Nor does it move to another plugin list: its mirror would be the
		// other list's tasks.
		var oldSource, oldPlugin, oldExternal string
		switch err := im.tx.QueryRowContext(im.ctx, `SELECT source_kind, plugin_id, external_id FROM task_lists WHERE id = ?`, l.ID).
			Scan(&oldSource, &oldPlugin, &oldExternal); {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return fmt.Errorf("backup: import task list %s: %w", l.ID, err)
		case oldSource != source:
			return invalid("task list", l.ID, "is a %s list here and cannot become a %s list", oldSource, source)
		case source == "plugin" && (oldPlugin != pluginID || oldExternal != externalID):
			return invalid("task list", l.ID, "is mirrored from another plugin list here and cannot point to a different one")
		}
		if l.AreaID != nil {
			if err := im.mustExist("task list", l.ID, "area", "areas", *l.AreaID); err != nil {
				return err
			}
		}
		var person string
		if l.PersonID != nil {
			var err error
			if person, err = im.userRef(*l.PersonID); err != nil {
				return err
			}
		}
		var area any
		if l.AreaID != nil {
			area = *l.AreaID
		}
		if err := im.exec("task list", l.ID, `INSERT INTO task_lists
			(id, name, icon, area_id, person_id, notify_due, notify_overdue_time, created_at, updated_at,
				source_kind, plugin_id, external_id, has_due_dates)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET name = excluded.name, icon = excluded.icon, area_id = excluded.area_id,
				person_id = excluded.person_id, notify_due = excluded.notify_due,
				notify_overdue_time = excluded.notify_overdue_time, updated_at = excluded.updated_at,
				plugin_id = excluded.plugin_id, external_id = excluded.external_id, has_due_dates = excluded.has_due_dates`,
			l.ID, l.Name, l.Icon, area, nullable(person), b2i(l.NotifyDue), l.NotifyOverdueTime, im.now, im.now,
			source, pluginID, externalID, b2i(hasDue)); err != nil {
			return err
		}
		if err := im.taskAccess(l); err != nil {
			return err
		}
	}
	return nil
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (im *importer) taskAccess(l TaskList) error {
	if err := im.exec("task list", l.ID, `DELETE FROM task_list_access WHERE list_id = ?`, l.ID); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, a := range l.Access {
		if (a.UserID == "") == (a.RoleID == "") {
			return invalid("task list", l.ID, "access entry needs exactly one of user_id and role_id")
		}
		// One entry per user or role, as tasks.Store.SetAccess requires.
		key := "user:" + a.UserID
		if a.RoleID != "" {
			key = "role:" + a.RoleID
		}
		if seen[key] {
			return invalid("task list", l.ID, "access entry for %s repeated", key)
		}
		seen[key] = true
		if a.Level != "view" && a.Level != "complete" && a.Level != "edit" {
			return invalid("task list", l.ID, "unknown access level %q", a.Level)
		}
		table, ref := "users", a.UserID
		if a.RoleID != "" {
			table, ref = "roles", a.RoleID
		}
		if ok, err := im.exists(table, ref); err != nil {
			return err
		} else if !ok {
			continue // not part of this installation
		}
		if err := im.exec("task list", l.ID, `INSERT INTO task_list_access (list_id, user_id, role_id, level) VALUES (?, ?, ?, ?)
			ON CONFLICT DO NOTHING`, l.ID, nullable(a.UserID), nullable(a.RoleID), a.Level); err != nil {
			return err
		}
	}
	return nil
}

// userRef returns id if it is a user here; an id of a helper person (exports
// from before tasks named users) becomes that person's user; "" otherwise.
func (im *importer) userRef(id string) (string, error) {
	if id == "" {
		return "", nil
	}
	if ok, err := im.exists("users", id); err != nil || ok {
		if ok {
			return id, nil
		}
		return "", err
	}
	var uid sql.NullString
	err := im.tx.QueryRowContext(im.ctx, `SELECT user_id FROM helper_persons WHERE id = ?`, id).Scan(&uid)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !uid.Valid {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return im.existingOrEmpty("users", uid.String)
}

// tasks imports tasks.yaml (absent in older exports) after the lists.
// User references (assignee, rotation) that do not exist here are
// dropped; a task in the file is open afterwards, even if it was done here.
func (im *importer) tasks(in *input) error {
	if err := uniqueIDs("task", in.Tasks, func(t Task) string { return t.ID }); err != nil {
		return err
	}
	for _, t := range in.Tasks {
		t.Title = strings.TrimSpace(t.Title)
		if n := utf8.RuneCountInString(t.Title); n < 1 || n > tasks.MaxTitleLen {
			return invalid("task", t.ID, "title must have 1 to %d characters", tasks.MaxTitleLen)
		}
		if utf8.RuneCountInString(t.Notes) > tasks.MaxNotesLen {
			return invalid("task", t.ID, "notes longer than %d characters", tasks.MaxNotesLen)
		}
		if err := im.mustExist("task", t.ID, "list", "task_lists", t.ListID); err != nil {
			return err
		}
		// The tasks of a plugin list are a mirror of the plugin's items: a
		// file cannot add local ones.
		var listSource string
		if err := im.tx.QueryRowContext(im.ctx, `SELECT source_kind FROM task_lists WHERE id = ?`, t.ListID).Scan(&listSource); err != nil {
			return fmt.Errorf("backup: import task %s: %w", t.ID, err)
		}
		if listSource == "plugin" {
			continue
		}
		if t.DueDate != "" {
			if _, err := tasks.ParseDate(t.DueDate); err != nil {
				return invalid("task", t.ID, "due_date %q is not YYYY-MM-DD", t.DueDate)
			}
		}
		if t.DueTime != "" && (t.DueDate == "" || !validClock(t.DueTime)) {
			return invalid("task", t.ID, "due_time %q needs a due_date and HH:MM", t.DueTime)
		}
		rule := ""
		if t.Recurrence != nil {
			r := tasks.Rule(*t.Recurrence)
			if err := r.Validate(); err != nil {
				return invalid("task", t.ID, "%v", err)
			}
			if t.DueDate == "" {
				return invalid("task", t.ID, "recurring task needs a due_date")
			}
			rule = r.JSON()
		}
		if len(t.Rotation) > 0 && t.Recurrence == nil {
			return invalid("task", t.ID, "rotation needs a recurrence")
		}
		if len(t.Rotation) > tasks.MaxRotation {
			return invalid("task", t.ID, "rotation has more than %d persons", tasks.MaxRotation)
		}
		var rotation []string
		for _, p := range t.Rotation {
			if p, err := im.userRef(p); err != nil {
				return err
			} else if p != "" && !slices.Contains(rotation, p) {
				rotation = append(rotation, p)
			}
		}
		rotationJSON := ""
		if len(rotation) > 0 {
			raw, _ := json.Marshal(rotation)
			rotationJSON = string(raw)
		}
		assignee, err := im.userRef(t.AssigneeID)
		if err != nil {
			return err
		}
		// An assignee that does not exist here keeps the name the export
		// carried: the task then needs an assignment.
		assignName := ""
		if assignee == "" {
			assignName = strings.TrimSpace(t.AssignName)
		}
		if err := im.exec("task", t.ID, `INSERT INTO tasks
			(id, list_id, title, notes, due_date, due_time, assignee_id, recurrence, rotation, created_at, updated_at,
				assign_name, needs_assignment)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET list_id = excluded.list_id, title = excluded.title, notes = excluded.notes,
				due_date = excluded.due_date, due_time = excluded.due_time, assignee_id = excluded.assignee_id,
				recurrence = excluded.recurrence, rotation = excluded.rotation, done_at = NULL, done_by = NULL,
				updated_at = excluded.updated_at, assign_name = excluded.assign_name,
				needs_assignment = excluded.needs_assignment`,
			t.ID, t.ListID, t.Title, t.Notes, nullable(t.DueDate), nullable(t.DueTime), nullable(assignee),
			rule, rotationJSON, im.now, im.now, assignName, b2i(assignName != "")); err != nil {
			return err
		}
	}
	return nil
}

// calendars imports calendars.yaml (absent in older exports). The export has
// no passwords: a new source gets last_error secret_missing and an empty
// secret; an existing one whose url or username changed loses its secret
// (it belonged to the old account), gets secret_missing and its calendars'
// ctags are reset so the next sync fetches everything. Access lists are
// replaced by the file's, leaving out users or roles that do not exist here.
func (im *importer) calendars(in *input) error {
	if err := uniqueIDs("calendar source", in.Calendars, func(s CalendarSource) string { return s.ID }); err != nil {
		return err
	}
	var calIDs []string
	for _, s := range in.Calendars {
		for _, c := range s.Calendars {
			calIDs = append(calIDs, c.ID)
		}
	}
	if err := uniqueIDs("calendar", calIDs, func(id string) string { return id }); err != nil {
		return err
	}
	for _, s := range in.Calendars {
		if err := im.calendarSource(s); err != nil {
			return err
		}
		for _, c := range s.Calendars {
			if err := im.calendar(s, c); err != nil {
				return err
			}
		}
	}
	for table, limit := range map[string]int{"calendar_sources": calendar.MaxSources, "calendars": calendar.MaxCalendars} {
		var n int
		if err := im.tx.QueryRowContext(im.ctx, `SELECT COUNT(*) FROM `+table).Scan(&n); err != nil {
			return fmt.Errorf("backup: import %s: %w", table, err)
		}
		if n > limit {
			return invalid("calendar", "", "%s: %d rows exceed the limit of %d", table, n, limit)
		}
	}
	return nil
}

func (im *importer) calendarSource(s CalendarSource) error {
	// Same limits as calendar.Store.
	s.Name, s.URL, s.Username = strings.TrimSpace(s.Name), strings.TrimSpace(s.URL), strings.TrimSpace(s.Username)
	if s.Kind != "caldav" && s.Kind != "ics" && s.Kind != "plugin" {
		return invalid("calendar source", s.ID, "unknown kind %q", s.Kind)
	}
	isPlugin := s.Kind == "plugin"
	if isPlugin != (s.PluginID != "") || (isPlugin && (!calendar.ValidPluginID(s.PluginID) || s.URL != "" || s.Username != "")) {
		return invalid("calendar source", s.ID, "a plugin source needs a plugin_id and has no url or username (and only it has a plugin_id)")
	}
	if n := utf8.RuneCountInString(s.Name); n < 1 || n > calendar.MaxNameLen {
		return invalid("calendar source", s.ID, "name must have 1 to %d characters", calendar.MaxNameLen)
	}
	if !isPlugin && !calendar.ValidSourceURL(s.Kind, s.URL) {
		return invalid("calendar source", s.ID, "url %q is not a valid http(s) URL (webcal only for ics, no credentials)", s.URL)
	}
	if utf8.RuneCountInString(s.Username) > calendar.MaxUserLen {
		return invalid("calendar source", s.ID, "username longer than %d characters", calendar.MaxUserLen)
	}
	if s.IntervalMin < calendar.MinIntervalMin || s.IntervalMin > calendar.MaxIntervalMin {
		return invalid("calendar source", s.ID, "interval_min must be %d to %d", calendar.MinIntervalMin, calendar.MaxIntervalMin)
	}
	var oldKind, oldURL, oldUser string
	err := im.tx.QueryRowContext(im.ctx, `SELECT kind, url, username FROM calendar_sources WHERE id = ?`, s.ID).Scan(&oldKind, &oldURL, &oldUser)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		lastError := "secret_missing"
		if isPlugin {
			lastError = "" // no password to lose
		}
		return im.exec("calendar source", s.ID, `INSERT INTO calendar_sources
			(id, kind, name, url, username, secret, interval_min, last_error, created_at, updated_at, plugin_id)
			VALUES (?, ?, ?, ?, ?, '', ?, ?, ?, ?, ?)`,
			s.ID, s.Kind, s.Name, s.URL, s.Username, s.IntervalMin, lastError, im.now, im.now, s.PluginID)
	case err != nil:
		return fmt.Errorf("backup: import calendar source %s: %w", s.ID, err)
	}
	if !isPlugin && (oldKind != s.Kind || oldURL != s.URL || oldUser != s.Username) {
		if err := im.exec("calendar source", s.ID, `UPDATE calendar_sources SET secret = '', last_error = 'secret_missing'
			WHERE id = ?`, s.ID); err != nil {
			return err
		}
		if err := im.exec("calendar source", s.ID, `UPDATE calendars SET ctag = '' WHERE source_id = ?`, s.ID); err != nil {
			return err
		}
	}
	return im.exec("calendar source", s.ID, `UPDATE calendar_sources SET kind = ?, name = ?, url = ?, username = ?,
		interval_min = ?, updated_at = ?, plugin_id = ? WHERE id = ?`, s.Kind, s.Name, s.URL, s.Username, s.IntervalMin, im.now, s.PluginID, s.ID)
}

// calendar imports one calendar of src. A new or changed remote_url of a
// CalDAV calendar on another host than the source URL clears the source's
// password (secret_missing): the file must not be able to direct the
// stored password to a foreign host (the sync checks this as well).
func (im *importer) calendar(src CalendarSource, c Calendar) error {
	sourceID, kind := src.ID, src.Kind
	c.Name, c.RemoteURL = strings.TrimSpace(c.Name), strings.TrimSpace(c.RemoteURL)
	if n := utf8.RuneCountInString(c.Name); n < 1 || n > calendar.MaxCalNameLen {
		return invalid("calendar", c.ID, "name must have 1 to %d characters", calendar.MaxCalNameLen)
	}
	if kind == "plugin" {
		if !calendar.ValidPluginCalendarID(c.RemoteURL) {
			return invalid("calendar", c.ID, "remote_url is not a calendar id of the plugin")
		}
		c.Writable = false // plugin calendars are read-only
	} else if !calendar.ValidSourceURL(kind, c.RemoteURL) {
		return invalid("calendar", c.ID, "remote_url %q is not a valid URL", c.RemoteURL)
	}
	if kind == "ics" && c.RemoteURL != strings.TrimSpace(src.URL) {
		return invalid("calendar", c.ID, "remote_url of an ics calendar must be the source url")
	}
	if c.Color != "" && !calendar.ValidColor(c.Color) {
		return invalid("calendar", c.ID, "color %q is not #rrggbb", c.Color)
	}
	var oldSource, oldURL string
	isNew := false
	switch err := im.tx.QueryRowContext(im.ctx, `SELECT source_id, remote_url FROM calendars WHERE id = ?`, c.ID).Scan(&oldSource, &oldURL); {
	case errors.Is(err, sql.ErrNoRows):
		isNew = true
	case err != nil:
		return fmt.Errorf("backup: import calendar %s: %w", c.ID, err)
	case oldSource != sourceID:
		return invalid("calendar", c.ID, "already belongs to source %q", oldSource)
	}
	if kind == "caldav" && (isNew || oldURL != c.RemoteURL) && !calendar.SameOrigin(c.RemoteURL, strings.TrimSpace(src.URL)) {
		if err := im.exec("calendar source", sourceID, `UPDATE calendar_sources SET secret = '', last_error = 'secret_missing'
			WHERE id = ?`, sourceID); err != nil {
			return err
		}
	}
	if err := im.exec("calendar", c.ID, `INSERT INTO calendars
		(id, source_id, remote_url, name, color, writable, ctag, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, '', ?, ?)
		ON CONFLICT(id) DO UPDATE SET source_id = excluded.source_id, remote_url = excluded.remote_url,
			ctag = CASE WHEN calendars.remote_url = excluded.remote_url THEN calendars.ctag ELSE '' END,
			name = excluded.name, color = excluded.color, writable = excluded.writable, updated_at = excluded.updated_at`,
		c.ID, sourceID, c.RemoteURL, c.Name, c.Color, b2i(c.Writable), im.now, im.now); err != nil {
		return err
	}
	if err := im.exec("calendar", c.ID, `DELETE FROM calendar_access WHERE calendar_id = ?`, c.ID); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, a := range c.Access {
		if (a.UserID == "") == (a.RoleID == "") {
			return invalid("calendar", c.ID, "access entry needs exactly one of user_id and role_id")
		}
		key := "user:" + a.UserID
		if a.RoleID != "" {
			key = "role:" + a.RoleID
		}
		if seen[key] {
			return invalid("calendar", c.ID, "access entry for %s repeated", key)
		}
		seen[key] = true
		if a.Level != "view" && a.Level != "edit" {
			return invalid("calendar", c.ID, "unknown access level %q", a.Level)
		}
		table, ref := "users", a.UserID
		if a.RoleID != "" {
			table, ref = "roles", a.RoleID
		}
		if ok, err := im.exists(table, ref); err != nil {
			return err
		} else if !ok {
			continue // not part of this installation
		}
		if err := im.exec("calendar", c.ID, `INSERT INTO calendar_access (calendar_id, user_id, role_id, level) VALUES (?, ?, ?, ?)`,
			c.ID, nullable(a.UserID), nullable(a.RoleID), a.Level); err != nil {
			return err
		}
	}
	return nil
}
