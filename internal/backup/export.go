package backup

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"smarthome/internal/dashboards"
	"smarthome/internal/settings"
)

// Files are the files of an export, one per area, in import order.
var Files = []string{
	"settings.yaml", "roles.yaml", "floors.yaml", "deleted_floors.yaml", "zones.yaml", "areas.yaml", "devices.yaml", "groups.yaml",
	"users.yaml", "grants.yaml", "dashboards.yaml", "plugins.yaml", "task_lists.yaml", "tasks.yaml",
	"calendars.yaml",
}

// maxFileBytes bounds one file of an import.
const maxFileBytes = 32 << 20

// Bundle is an export: file name (one of Files) → YAML.
type Bundle map[string][]byte

// The exported configuration. Lists are sorted by ID (members of a group
// by their position, which is their meaning), so that exports of the same
// configuration are byte-identical and diffs in Git stay small. Nothing
// secret is part of it: no password, PIN or TOTP data, no token, invite or
// trust hashes; secret plugin fields are null. State history and audit
// log are not exported.

// Floor is an entry of floors.yaml.
type Floor struct {
	ID    string `yaml:"id"`
	Name  string `yaml:"name"`
	Level int    `yaml:"level"`
	Icon  string `yaml:"icon"`
}

// Area is an entry of areas.yaml; FloorID is null without a floor (and in
// exports of versions before floors). FloorManual: the floor (or none) is
// the administrator's decision, which integrations do not override;
// absent in exports of versions before it (then a floor counts as
// decided).
type Area struct {
	ID          string  `yaml:"id"`
	Name        string  `yaml:"name"`
	Position    int     `yaml:"position"`
	FloorID     *string `yaml:"floor_id"`
	FloorManual *bool   `yaml:"floor_manual,omitempty"`
	// ZoneID is the Bereich of the room (null without; absent in exports of
	// versions before zones).
	ZoneID *string `yaml:"zone_id"`
}

// Zone is an entry of zones.yaml (a Bereich); the location fields are null
// without a location.
type Zone struct {
	ID        string   `yaml:"id"`
	Name      string   `yaml:"name"`
	Icon      string   `yaml:"icon"`
	Address   string   `yaml:"address"`
	Latitude  *float64 `yaml:"latitude"`
	Longitude *float64 `yaml:"longitude"`
	RadiusM   *int     `yaml:"radius_m"`
}

// Role is an entry of roles.yaml.
type Role struct {
	ID         string `yaml:"id"`
	Name       string `yaml:"name"`
	Require2FA bool   `yaml:"require_2fa"`
}

// User is an entry of users.yaml (without any credentials).
type User struct {
	ID          string   `yaml:"id"`
	Username    string   `yaml:"username"`
	DisplayName string   `yaml:"display_name"`
	Kind        string   `yaml:"kind"`
	Locale      string   `yaml:"locale"`
	IsAdmin     bool     `yaml:"is_admin"`
	Disabled    bool     `yaml:"disabled"`
	Roles       []string `yaml:"roles"`
}

// Grant is an entry of grants.yaml. Exactly one of UserID and RoleID is
// set; times are UTC (store.TimeLayout).
type Grant struct {
	ID         string  `yaml:"id"`
	UserID     string  `yaml:"user_id,omitempty"`
	RoleID     string  `yaml:"role_id,omitempty"`
	TargetKind string  `yaml:"target_kind"`
	TargetID   string  `yaml:"target_id"`
	Level      int     `yaml:"level"`
	ValidFrom  *string `yaml:"valid_from,omitempty"`
	ValidUntil *string `yaml:"valid_until,omitempty"`
}

// Device is an entry of devices.yaml or (a group, with one capability that
// has Members) of groups.yaml.
type Device struct {
	ID                string             `yaml:"id"`
	Name              string             `yaml:"name"`
	PluginName        *string            `yaml:"plugin_name,omitempty"` // last name a plugin reported; see devices.UpsertFromPlugin
	AreaID            *string            `yaml:"area_id"`
	Manufacturer      string             `yaml:"manufacturer"`
	Model             string             `yaml:"model"`
	Category          string             `yaml:"category"`
	AreaFromImport    bool               `yaml:"area_from_import"`
	Disabled          bool               `yaml:"disabled,omitempty"`
	Capabilities      []Capability       `yaml:"capabilities"`
	PluginDevices     []PluginDevice     `yaml:"plugin_devices,omitempty"`
	ManualAssignments []ManualAssignment `yaml:"manual_assignments,omitempty"`
}

// Capability is a capability of a Device: its settings (name, display
// override, switches) and where it comes from (Sources), so that a plugin
// finds it again after an import into a new installation.
type Capability struct {
	ID                string   `yaml:"id"`
	Key               string   `yaml:"key"`
	Name              string   `yaml:"name"`
	PluginName        *string  `yaml:"plugin_name,omitempty"` // last name a plugin reported; see devices.UpsertFromPlugin
	Type              string   `yaml:"type"`
	DisplayOverride   string   `yaml:"display_override"`
	SecurityRelevant  bool     `yaml:"security_relevant"`
	ConfirmsState     bool     `yaml:"confirms_state"`
	RequirePIN        bool     `yaml:"require_pin"`
	ExpectedOffline   bool     `yaml:"expected_offline"`
	OfflineWindows    any      `yaml:"offline_windows"`
	StaleAfterSeconds *int     `yaml:"stale_after_seconds"`
	Attributes        any      `yaml:"attributes"`
	Position          int      `yaml:"position"`
	Disabled          bool     `yaml:"disabled,omitempty"`
	Sources           []Source `yaml:"sources,omitempty"`
	// Members are the member capabilities of a group, in order.
	Members []string `yaml:"members,omitempty"`
}

// Source is a plugin capability a Capability is fed by.
type Source struct {
	PluginID             string `yaml:"plugin_id"`
	ExternalDeviceID     string `yaml:"external_device_id"`
	ExternalCapabilityID string `yaml:"external_capability_id"`
}

// PluginDevice is a plugin device that belongs to a Device.
type PluginDevice struct {
	PluginID         string `yaml:"plugin_id"`
	ExternalDeviceID string `yaml:"external_device_id"`
}

// ManualAssignment is a plugin capability an administrator placed on the
// Device by hand.
type ManualAssignment struct {
	PluginID             string `yaml:"plugin_id"`
	ExternalCapabilityID string `yaml:"external_capability_id"`
}

// Dashboard is an entry of dashboards.yaml with its layouts (form factor →
// layout) and access list.
type Dashboard struct {
	ID            string         `yaml:"id"`
	Slug          string         `yaml:"slug"`
	Title         string         `yaml:"title"`
	Icon          string         `yaml:"icon"`
	NavIcon       *string        `yaml:"nav_icon"`
	ShowInSidebar bool           `yaml:"show_in_sidebar"`
	Position      int            `yaml:"position"`
	Template      *string        `yaml:"template"`
	Tabs          []Tab          `yaml:"tabs"`
	Background    Background     `yaml:"background"`
	FillGaps      *bool          `yaml:"fill_gaps,omitempty"` // nil (older backup): true
	Layouts       map[string]any `yaml:"layouts"`
	Access        []Access       `yaml:"access"`
}

// Background is the background setting of a dashboard (kind none, preset or
// image). The image file itself is not part of the backup.
type Background struct {
	Kind   string `yaml:"kind"`
	Preset string `yaml:"preset,omitempty"`
	Dim    int    `yaml:"dim,omitempty"`
}

// Tab is a tab of a dashboard (none: one implicit tab "main").
type Tab struct {
	ID    string `yaml:"id"`
	Title string `yaml:"title"`
	Icon  string `yaml:"icon"`
}

// Access is an entry of an access list (exactly one of UserID and RoleID).
type Access struct {
	UserID  string `yaml:"user_id,omitempty"`
	RoleID  string `yaml:"role_id,omitempty"`
	Allowed bool   `yaml:"allowed"`
}

// Plugin is an entry of plugins.yaml. Secret fields of Config are null.
type Plugin struct {
	ID      string `yaml:"id"`
	Enabled bool   `yaml:"enabled"`
	Config  any    `yaml:"config"`
}

// TaskList is an entry of task_lists.yaml. AreaID and PersonID are null
// without one. NotifyOverdueTime "" is the overdue digest turned off. Access
// is sorted by user, then role; the users and roles are those of users.yaml
// and roles.yaml.
type TaskList struct {
	ID                string       `yaml:"id"`
	Name              string       `yaml:"name"`
	Icon              string       `yaml:"icon"`
	AreaID            *string      `yaml:"area_id"`
	PersonID          *string      `yaml:"person_id"`
	NotifyDue         bool         `yaml:"notify_due"`
	NotifyOverdueTime string       `yaml:"notify_overdue_time"`
	Access            []TaskAccess `yaml:"access"`
	// Source is "plugin" for a list that mirrors a plugin's list (omitted
	// for a local one); PluginID, ExternalID and HasDueDates name it. Only
	// the metadata and access are exported: the tasks of such a list are a
	// mirror and come back with the next reconciliation.
	Source      string `yaml:"source,omitempty"`
	PluginID    string `yaml:"plugin_id,omitempty"`
	ExternalID  string `yaml:"external_id,omitempty"`
	HasDueDates *bool  `yaml:"has_due_dates,omitempty"`
}

// TaskAccess is an access entry of a task list: exactly one of UserID and
// RoleID is set.
type TaskAccess struct {
	UserID string `yaml:"user_id,omitempty"`
	RoleID string `yaml:"role_id,omitempty"`
	Level  string `yaml:"level"`
}

// TaskRule is the recurrence of a task (spec §5).
type TaskRule struct {
	Freq     string   `yaml:"freq" json:"freq"`
	Interval int      `yaml:"interval" json:"interval"`
	Weekdays []string `yaml:"weekdays,omitempty" json:"weekdays,omitempty"`
	Monthday int      `yaml:"monthday,omitempty" json:"monthday,omitempty"`
	Month    int      `yaml:"month,omitempty" json:"month,omitempty"`
	Mode     string   `yaml:"mode" json:"mode"`
}

// Task is an entry of tasks.yaml: an open one-off or a recurring task
// (completed one-off tasks are history and not exported). Assignee and
// rotation are users; the import keeps the references to users that exist
// and drops the others (an older export names helper persons, mapped to their
// users). AssignName is the name the source or the earlier person gave of a
// task still needing an assignment.
type Task struct {
	ID         string    `yaml:"id"`
	ListID     string    `yaml:"list_id"`
	Title      string    `yaml:"title"`
	Notes      string    `yaml:"notes"`
	DueDate    string    `yaml:"due_date,omitempty"`
	DueTime    string    `yaml:"due_time,omitempty"`
	AssigneeID string    `yaml:"assignee_id,omitempty"`
	Recurrence *TaskRule `yaml:"recurrence,omitempty"`
	Rotation   []string  `yaml:"rotation,omitempty"`
	AssignName string    `yaml:"assign_name,omitempty"`
}

// CalendarSource is an entry of calendars.yaml: a CalDAV account or ICS
// subscription with its adopted calendars. The password (secret), the sync
// state and the ctags are not exported; the calendar objects are refetched.
type CalendarSource struct {
	ID          string `yaml:"id"`
	Kind        string `yaml:"kind"`
	Name        string `yaml:"name"`
	URL         string `yaml:"url"`
	Username    string `yaml:"username"`
	IntervalMin int    `yaml:"interval_min"`
	// PluginID names the plugin of a source of kind plugin (URL is empty,
	// the calendars' RemoteURL is the plugin's calendar id).
	PluginID  string     `yaml:"plugin_id,omitempty"`
	Calendars []Calendar `yaml:"calendars"`
}

// Calendar is an adopted calendar of a source. Access is sorted by user,
// then role; the users and roles are those of users.yaml and roles.yaml.
type Calendar struct {
	ID        string           `yaml:"id"`
	RemoteURL string           `yaml:"remote_url"`
	Name      string           `yaml:"name"`
	Color     string           `yaml:"color"`
	Writable  bool             `yaml:"writable"`
	Access    []CalendarAccess `yaml:"access"`
}

// CalendarAccess is an access entry of a calendar: exactly one of UserID and
// RoleID is set, Level is view or edit.
type CalendarAccess struct {
	UserID string `yaml:"user_id,omitempty"`
	RoleID string `yaml:"role_id,omitempty"`
	Level  string `yaml:"level"`
}

// config is a whole exported configuration.
type config struct {
	Settings map[string]any
	Roles    []Role
	Floors   []Floor
	// DeletedFloors (deleted_floors.yaml) are the names of floors the
	// administrator deleted: a floor suggestion of an integration does not
	// create them again.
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

// querier is *store.DB or *sql.Tx.
type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// Export returns the configuration as YAML files, read in one
// transaction (a consistent state).
func (s *Service) Export(ctx context.Context) (Bundle, error) {
	tx, err := s.cfg.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	c, err := load(ctx, tx, s.cfg.Settings, s.cfg.Plugins)
	if err != nil {
		return nil, err
	}
	return c.bundle()
}

func (c *config) bundle() (Bundle, error) {
	b := Bundle{}
	for name, v := range map[string]any{
		"settings.yaml": c.Settings, "roles.yaml": c.Roles, "floors.yaml": c.Floors, "deleted_floors.yaml": c.DeletedFloors,
		"zones.yaml": c.Zones, "areas.yaml": c.Areas, "devices.yaml": c.Devices,
		"groups.yaml": c.Groups, "users.yaml": c.Users, "grants.yaml": c.Grants, "dashboards.yaml": c.Dashboards,
		"plugins.yaml": c.Plugins, "task_lists.yaml": c.TaskLists, "tasks.yaml": c.Tasks,
		"calendars.yaml": c.Calendars,
	} {
		raw, err := encodeYAML(v)
		if err != nil {
			return nil, fmt.Errorf("backup: encode %s: %w", name, err)
		}
		b[name] = raw
	}
	return b, nil
}

func encodeYAML(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// scanAll runs query and calls scan for each row.
func scanAll(ctx context.Context, q querier, scan func(*sql.Rows) error, query string, args ...any) error {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	for rows.Next() {
		if err := scan(rows); err != nil {
			rows.Close()
			return err
		}
	}
	return errors.Join(rows.Err(), rows.Close())
}

// decodeJSON decodes stored JSON for YAML output (nil for empty text).
func decodeJSON(raw string) (any, error) {
	if raw == "" {
		return nil, nil
	}
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return nil, err
	}
	return v, nil
}

// load reads the configuration from q. st converts stored settings to
// their input form (durations as "30m"); settings it does not know are
// left out. Without st settings are exported as stored.
// pc adds the secret fields of installed plugins (null) to their exported
// configuration; without it only stored secrets are marked.
func load(ctx context.Context, q querier, st *settings.Service, pc PluginConfigs) (*config, error) {
	c := &config{Settings: map[string]any{}}
	steps := []struct {
		what string
		fn   func(context.Context, querier, *config) error
	}{
		{"settings", func(ctx context.Context, q querier, c *config) error { return loadSettings(ctx, q, st, c) }},
		{"roles", loadRoles}, {"floors", loadFloors}, {"deleted floors", loadDeletedFloors}, {"zones", loadZones}, {"areas", loadAreas}, {"devices", loadDevices}, {"users", loadUsers},
		{"grants", loadGrants}, {"dashboards", loadDashboards},
		{"plugins", func(ctx context.Context, q querier, c *config) error { return loadPlugins(ctx, q, pc, c) }},
		{"task lists", loadTaskLists}, {"tasks", loadTasks}, {"calendars", loadCalendars},
	}
	for _, step := range steps {
		if err := step.fn(ctx, q, c); err != nil {
			return nil, fmt.Errorf("backup: export %s: %w", step.what, err)
		}
	}
	return c, nil
}

func loadSettings(ctx context.Context, q querier, st *settings.Service, c *config) error {
	return scanAll(ctx, q, func(r *sql.Rows) error {
		var key, raw string
		if err := r.Scan(&key, &raw); err != nil {
			return err
		}
		v := json.RawMessage(raw)
		if st != nil {
			in, err := st.InputValue(key, v)
			if errors.Is(err, settings.ErrUnknownKey) {
				return nil // a leftover of an older version
			}
			if err != nil {
				return err
			}
			v = in
		}
		val, err := decodeJSON(string(v))
		if err != nil {
			return fmt.Errorf("setting %s: %w", key, err)
		}
		c.Settings[key] = val
		return nil
	}, `SELECT key, value FROM settings ORDER BY key`)
}

func loadRoles(ctx context.Context, q querier, c *config) error {
	c.Roles = []Role{}
	return scanAll(ctx, q, func(r *sql.Rows) error {
		var x Role
		if err := r.Scan(&x.ID, &x.Name, &x.Require2FA); err != nil {
			return err
		}
		c.Roles = append(c.Roles, x)
		return nil
	}, `SELECT id, name, require_2fa FROM roles ORDER BY id`)
}

func loadFloors(ctx context.Context, q querier, c *config) error {
	c.Floors = []Floor{}
	return scanAll(ctx, q, func(r *sql.Rows) error {
		var x Floor
		if err := r.Scan(&x.ID, &x.Name, &x.Level, &x.Icon); err != nil {
			return err
		}
		c.Floors = append(c.Floors, x)
		return nil
	}, `SELECT id, name, level, icon FROM floors ORDER BY id`)
}

func loadDeletedFloors(ctx context.Context, q querier, c *config) error {
	c.DeletedFloors = []string{}
	return scanAll(ctx, q, func(r *sql.Rows) error {
		var name string
		if err := r.Scan(&name); err != nil {
			return err
		}
		c.DeletedFloors = append(c.DeletedFloors, name)
		return nil
	}, `SELECT name FROM deleted_floor_names ORDER BY name`)
}

func loadZones(ctx context.Context, q querier, c *config) error {
	c.Zones = []Zone{}
	return scanAll(ctx, q, func(r *sql.Rows) error {
		var x Zone
		var lat, lon sql.NullFloat64
		var radius sql.NullInt64
		if err := r.Scan(&x.ID, &x.Name, &x.Icon, &x.Address, &lat, &lon, &radius); err != nil {
			return err
		}
		if lat.Valid && lon.Valid {
			x.Latitude, x.Longitude = &lat.Float64, &lon.Float64
		}
		if radius.Valid {
			v := int(radius.Int64)
			x.RadiusM = &v
		}
		c.Zones = append(c.Zones, x)
		return nil
	}, `SELECT id, name, icon, address, latitude, longitude, radius_m FROM zones ORDER BY id`)
}

func loadAreas(ctx context.Context, q querier, c *config) error {
	c.Areas = []Area{}
	return scanAll(ctx, q, func(r *sql.Rows) error {
		var x Area
		var floor, zone sql.NullString
		var manual bool
		if err := r.Scan(&x.ID, &x.Name, &x.Position, &floor, &manual, &zone); err != nil {
			return err
		}
		if zone.Valid {
			x.ZoneID = &zone.String
		}
		if floor.Valid {
			x.FloorID = &floor.String
		}
		x.FloorManual = &manual
		c.Areas = append(c.Areas, x)
		return nil
	}, `SELECT id, name, position, floor_id, floor_manual, zone_id FROM areas ORDER BY id`)
}

func loadDevices(ctx context.Context, q querier, c *config) error {
	c.Devices, c.Groups = []Device{}, []Device{}
	byID := map[string]*Device{}
	var order []string
	isGroup := map[string]bool{}
	err := scanAll(ctx, q, func(r *sql.Rows) error {
		var (
			d     Device
			area  sql.NullString
			pname sql.NullString
			group bool
		)
		if err := r.Scan(&d.ID, &d.Name, &pname, &area, &d.Manufacturer, &d.Model, &d.Category, &d.AreaFromImport, &group, &d.Disabled); err != nil {
			return err
		}
		if area.Valid {
			d.AreaID = &area.String
		}
		if pname.Valid {
			d.PluginName = &pname.String
		}
		d.Capabilities = []Capability{}
		byID[d.ID] = &d
		isGroup[d.ID] = group
		order = append(order, d.ID)
		return nil
	}, `SELECT id, name, plugin_name, area_id, manufacturer, model, category, area_from_import, is_group, disabled FROM devices ORDER BY id`)
	if err != nil {
		return err
	}
	capIndex := map[string][2]int{} // capability → device position in order, index in Capabilities
	devIndex := map[string]int{}
	for i, id := range order {
		devIndex[id] = i
	}
	err = scanAll(ctx, q, func(r *sql.Rows) error {
		var (
			x                Capability
			devID, ow, attrs string
			stale            sql.NullInt64
			pname            sql.NullString
		)
		if err := r.Scan(&x.ID, &devID, &x.Key, &x.Name, &pname, &x.Type, &x.DisplayOverride, &x.SecurityRelevant, &x.ConfirmsState,
			&x.RequirePIN, &x.ExpectedOffline, &ow, &stale, &attrs, &x.Position, &x.Disabled); err != nil {
			return err
		}
		var err error
		if x.OfflineWindows, err = decodeJSON(ow); err != nil {
			return fmt.Errorf("capability %s: offline windows: %w", x.ID, err)
		}
		if x.Attributes, err = decodeJSON(attrs); err != nil {
			return fmt.Errorf("capability %s: attributes: %w", x.ID, err)
		}
		if stale.Valid {
			n := int(stale.Int64)
			x.StaleAfterSeconds = &n
		}
		if pname.Valid {
			x.PluginName = &pname.String
		}
		d := byID[devID]
		capIndex[x.ID] = [2]int{devIndex[devID], len(d.Capabilities)}
		d.Capabilities = append(d.Capabilities, x)
		return nil
	}, `SELECT id, device_id, key, name, plugin_name, type, display_override, security_relevant, confirms_state, require_pin,
		expected_offline, offline_windows, stale_after_seconds, attributes, position, disabled FROM capabilities ORDER BY id`)
	if err != nil {
		return err
	}
	capOf := func(id string) *Capability {
		ix, ok := capIndex[id]
		if !ok {
			return nil
		}
		return &byID[order[ix[0]]].Capabilities[ix[1]]
	}
	err = scanAll(ctx, q, func(r *sql.Rows) error {
		var capID string
		var s Source
		if err := r.Scan(&capID, &s.PluginID, &s.ExternalDeviceID, &s.ExternalCapabilityID); err != nil {
			return err
		}
		if x := capOf(capID); x != nil {
			x.Sources = append(x.Sources, s)
		}
		return nil
	}, `SELECT capability_id, plugin_id, external_device_id, external_capability_id FROM capability_sources
		ORDER BY plugin_id, external_capability_id`)
	if err != nil {
		return err
	}
	err = scanAll(ctx, q, func(r *sql.Rows) error {
		var groupCap, member string
		if err := r.Scan(&groupCap, &member); err != nil {
			return err
		}
		if x := capOf(groupCap); x != nil {
			x.Members = append(x.Members, member)
		}
		return nil
	}, `SELECT group_capability_id, member_capability_id FROM group_members ORDER BY group_capability_id, position, member_capability_id`)
	if err != nil {
		return err
	}
	err = scanAll(ctx, q, func(r *sql.Rows) error {
		var p PluginDevice
		var devID string
		if err := r.Scan(&p.PluginID, &p.ExternalDeviceID, &devID); err != nil {
			return err
		}
		if d := byID[devID]; d != nil {
			d.PluginDevices = append(d.PluginDevices, p)
		}
		return nil
	}, `SELECT plugin_id, external_device_id, device_id FROM plugin_devices ORDER BY plugin_id, external_device_id`)
	if err != nil {
		return err
	}
	err = scanAll(ctx, q, func(r *sql.Rows) error {
		var m ManualAssignment
		var devID string
		if err := r.Scan(&m.PluginID, &m.ExternalCapabilityID, &devID); err != nil {
			return err
		}
		if d := byID[devID]; d != nil {
			d.ManualAssignments = append(d.ManualAssignments, m)
		}
		return nil
	}, `SELECT plugin_id, external_capability_id, device_id FROM manual_assignments ORDER BY plugin_id, external_capability_id`)
	if err != nil {
		return err
	}
	for _, id := range order {
		if isGroup[id] {
			c.Groups = append(c.Groups, *byID[id])
		} else {
			c.Devices = append(c.Devices, *byID[id])
		}
	}
	return nil
}

func loadUsers(ctx context.Context, q querier, c *config) error {
	c.Users = []User{}
	index := map[string]int{}
	err := scanAll(ctx, q, func(r *sql.Rows) error {
		var u User
		if err := r.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Kind, &u.Locale, &u.IsAdmin, &u.Disabled); err != nil {
			return err
		}
		u.Roles = []string{}
		index[u.ID] = len(c.Users)
		c.Users = append(c.Users, u)
		return nil
	}, `SELECT id, username, display_name, kind, locale, is_admin, disabled FROM users ORDER BY id`)
	if err != nil {
		return err
	}
	return scanAll(ctx, q, func(r *sql.Rows) error {
		var userID, roleID string
		if err := r.Scan(&userID, &roleID); err != nil {
			return err
		}
		if i, ok := index[userID]; ok {
			c.Users[i].Roles = append(c.Users[i].Roles, roleID)
		}
		return nil
	}, `SELECT user_id, role_id FROM user_roles ORDER BY user_id, role_id`)
}

func loadGrants(ctx context.Context, q querier, c *config) error {
	c.Grants = []Grant{}
	return scanAll(ctx, q, func(r *sql.Rows) error {
		var (
			g          Grant
			uid, rid   sql.NullString
			from, till sql.NullString
		)
		if err := r.Scan(&g.ID, &uid, &rid, &g.TargetKind, &g.TargetID, &g.Level, &from, &till); err != nil {
			return err
		}
		g.UserID, g.RoleID = uid.String, rid.String
		if from.Valid {
			g.ValidFrom = &from.String
		}
		if till.Valid {
			g.ValidUntil = &till.String
		}
		c.Grants = append(c.Grants, g)
		return nil
	}, `SELECT id, user_id, role_id, target_kind, target_id, level, valid_from, valid_until FROM grants ORDER BY id`)
}

func exportBackground(raw string) Background {
	b := dashboards.ParseBackground(raw)
	return Background{Kind: b.Kind, Preset: b.Preset, Dim: b.Dim}
}

func loadDashboards(ctx context.Context, q querier, c *config) error {
	c.Dashboards = []Dashboard{}
	index := map[string]int{}
	err := scanAll(ctx, q, func(r *sql.Rows) error {
		var (
			d             Dashboard
			nav, template sql.NullString
			bg            string
			fill          bool
		)
		if err := r.Scan(&d.ID, &d.Slug, &d.Title, &d.Icon, &nav, &d.ShowInSidebar, &d.Position, &template, &bg, &fill); err != nil {
			return err
		}
		d.FillGaps = &fill
		d.Background = exportBackground(bg)
		if nav.Valid {
			d.NavIcon = &nav.String
		}
		if template.Valid {
			d.Template = &template.String
		}
		d.Layouts, d.Access, d.Tabs = map[string]any{}, []Access{}, []Tab{}
		index[d.ID] = len(c.Dashboards)
		c.Dashboards = append(c.Dashboards, d)
		return nil
	}, `SELECT id, slug, title, icon, nav_icon, show_in_sidebar, position, template, background, fill_gaps FROM dashboards ORDER BY id`)
	if err != nil {
		return err
	}
	err = scanAll(ctx, q, func(r *sql.Rows) error {
		var id string
		var t Tab
		if err := r.Scan(&id, &t.ID, &t.Title, &t.Icon); err != nil {
			return err
		}
		if i, ok := index[id]; ok {
			c.Dashboards[i].Tabs = append(c.Dashboards[i].Tabs, t)
		}
		return nil
	}, `SELECT dashboard_id, id, title, icon FROM dashboard_tabs ORDER BY dashboard_id, position, id`)
	if err != nil {
		return err
	}
	err = scanAll(ctx, q, func(r *sql.Rows) error {
		var id, ff, raw string
		if err := r.Scan(&id, &ff, &raw); err != nil {
			return err
		}
		l, err := decodeJSON(raw)
		if err != nil {
			return fmt.Errorf("dashboard %s layout %s: %w", id, ff, err)
		}
		if i, ok := index[id]; ok {
			c.Dashboards[i].Layouts[ff] = l
		}
		return nil
	}, `SELECT dashboard_id, form_factor, layout_json FROM dashboard_layouts ORDER BY dashboard_id, form_factor`)
	if err != nil {
		return err
	}
	return scanAll(ctx, q, func(r *sql.Rows) error {
		var id string
		var a Access
		if err := r.Scan(&id, &a.UserID, &a.RoleID, &a.Allowed); err != nil {
			return err
		}
		if i, ok := index[id]; ok {
			c.Dashboards[i].Access = append(c.Dashboards[i].Access, a)
		}
		return nil
	}, `SELECT resource_id, COALESCE(user_id, ''), COALESCE(role_id, ''), allowed FROM access_entries
		WHERE resource_kind = 'dashboard' ORDER BY resource_id, COALESCE(role_id, ''), COALESCE(user_id, '')`)
}

func loadPlugins(ctx context.Context, q querier, pc PluginConfigs, c *config) error {
	c.Plugins = []Plugin{}
	return scanAll(ctx, q, func(r *sql.Rows) error {
		var (
			p              Plugin
			cfgRaw, secRaw string
		)
		if err := r.Scan(&p.ID, &p.Enabled, &cfgRaw, &secRaw); err != nil {
			return err
		}
		cfg, err := decodeObject(cfgRaw)
		if err != nil {
			return fmt.Errorf("plugin %s config: %w", p.ID, err)
		}
		var sec map[string]string
		if err := json.Unmarshal([]byte(secRaw), &sec); err != nil {
			return fmt.Errorf("plugin %s secret fields: %w", p.ID, err)
		}
		// Only that a secret field exists is exported, never its value: the
		// stored ones and, if the plugin is installed, all its secret
		// fields (so an export does not depend on whether a secret is set).
		ptrs := slices.Sorted(maps.Keys(sec))
		if pc != nil {
			if more, ok := pc.SecretPointers(p.ID); ok {
				ptrs = append(ptrs, more...)
			}
		}
		for _, ptr := range ptrs {
			setPointer(cfg, ptr, nil)
		}
		p.Config = cfg
		c.Plugins = append(c.Plugins, p)
		return nil
	}, `SELECT id, enabled, config_json, secret_fields FROM plugins ORDER BY id`)
}

// decodeObject decodes a stored JSON object ({} for empty text).
func decodeObject(raw string) (map[string]any, error) {
	obj := map[string]any{}
	if strings.TrimSpace(raw) == "" {
		return obj, nil
	}
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		return nil, err
	}
	if obj == nil { // "null"
		obj = map[string]any{}
	}
	return obj, nil
}

// parsePointer splits a JSON pointer (RFC 6901, as plugins stores the
// locations of secret fields) into its keys.
func parsePointer(ptr string) []string {
	if ptr == "" {
		return nil
	}
	parts := strings.Split(strings.TrimPrefix(ptr, "/"), "/")
	r := strings.NewReplacer("~1", "/", "~0", "~")
	for i, p := range parts {
		parts[i] = r.Replace(p)
	}
	return parts
}

// setPointer sets the value at ptr in obj, creating nested objects.
func setPointer(obj map[string]any, ptr string, v any) {
	keys := parsePointer(ptr)
	if len(keys) == 0 {
		return
	}
	cur := obj
	for _, k := range keys[:len(keys)-1] {
		next, ok := cur[k].(map[string]any)
		if !ok {
			next = map[string]any{}
			cur[k] = next
		}
		cur = next
	}
	cur[keys[len(keys)-1]] = v
}

// WriteDir writes the files into dir (created if missing, mode 0700;
// files 0600).
func (b Bundle) WriteDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	for _, name := range Files {
		raw, ok := b[name]
		if !ok {
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, name), raw, 0o600); err != nil {
			return fmt.Errorf("backup: %w", err)
		}
	}
	return nil
}

// WriteZip writes the files as a ZIP archive (deterministic: fixed order,
// no timestamps).
func (b Bundle) WriteZip(w io.Writer) error {
	zw := zip.NewWriter(w)
	for _, name := range Files {
		raw, ok := b[name]
		if !ok {
			continue
		}
		f, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate})
		if err != nil {
			return err
		}
		if _, err := f.Write(raw); err != nil {
			return err
		}
	}
	return zw.Close()
}

// ReadDir reads the export files of dir; missing files are skipped, at
// least one must exist.
func ReadDir(dir string) (Bundle, error) {
	b := Bundle{}
	for _, name := range Files {
		f, err := os.Open(filepath.Join(dir, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("backup: %w", err)
		}
		raw, err := readLimited(f, name)
		f.Close()
		if err != nil {
			return nil, err
		}
		b[name] = raw
	}
	if len(b) == 0 {
		return nil, fmt.Errorf("%w: no export files (%s) in %s", ErrInvalidImport, strings.Join(Files, ", "), dir)
	}
	return b, nil
}

// ReadZip reads the export files of a ZIP archive (by their base name, so
// a zipped directory works too); other entries are ignored, at least one
// export file must be there.
func ReadZip(data []byte) (Bundle, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("%w: not a ZIP archive", ErrInvalidImport)
	}
	b := Bundle{}
	for _, f := range zr.File {
		name := path.Base(f.Name)
		if f.FileInfo().IsDir() || !slices.Contains(Files, name) {
			continue
		}
		if _, dup := b[name]; dup {
			return nil, fmt.Errorf("%w: %s appears twice", ErrInvalidImport, name)
		}
		if f.UncompressedSize64 > maxFileBytes {
			return nil, fmt.Errorf("%w: %s is too large", ErrInvalidImport, name)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("%w: %s: %v", ErrInvalidImport, name, err)
		}
		raw, err := readLimited(rc, name)
		rc.Close()
		if err != nil {
			return nil, err
		}
		b[name] = raw
	}
	if len(b) == 0 {
		return nil, fmt.Errorf("%w: no export files in the archive", ErrInvalidImport)
	}
	return b, nil
}

func readLimited(r io.Reader, name string) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r, maxFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrInvalidImport, name, err)
	}
	if len(raw) > maxFileBytes {
		return nil, fmt.Errorf("%w: %s is too large", ErrInvalidImport, name)
	}
	return raw, nil
}

func loadTaskLists(ctx context.Context, q querier, c *config) error {
	c.TaskLists = []TaskList{}
	byID := map[string]*TaskList{}
	err := scanAll(ctx, q, func(r *sql.Rows) error {
		var x TaskList
		var area, person sql.NullString
		var source string
		var hasDue bool
		if err := r.Scan(&x.ID, &x.Name, &x.Icon, &area, &person, &x.NotifyDue, &x.NotifyOverdueTime,
			&source, &x.PluginID, &x.ExternalID, &hasDue); err != nil {
			return err
		}
		if source == "plugin" {
			x.Source, x.HasDueDates = source, &hasDue
		} else {
			x.PluginID, x.ExternalID = "", ""
		}
		if area.Valid {
			x.AreaID = &area.String
		}
		if person.Valid {
			x.PersonID = &person.String
		}
		x.Access = []TaskAccess{}
		c.TaskLists = append(c.TaskLists, x)
		return nil
	}, `SELECT id, name, icon, area_id, person_id, notify_due, notify_overdue_time,
		source_kind, plugin_id, external_id, has_due_dates FROM task_lists ORDER BY id`)
	if err != nil {
		return err
	}
	for i := range c.TaskLists {
		byID[c.TaskLists[i].ID] = &c.TaskLists[i]
	}
	return scanAll(ctx, q, func(r *sql.Rows) error {
		var listID, user, role sql.NullString
		var level string
		if err := r.Scan(&listID, &user, &role, &level); err != nil {
			return err
		}
		if l := byID[listID.String]; l != nil {
			l.Access = append(l.Access, TaskAccess{UserID: user.String, RoleID: role.String, Level: level})
		}
		return nil
	}, `SELECT list_id, user_id, role_id, level FROM task_list_access
		ORDER BY list_id, COALESCE(user_id, ''), COALESCE(role_id, '')`)
}

func loadCalendars(ctx context.Context, q querier, c *config) error {
	c.Calendars = []CalendarSource{}
	srcByID := map[string]*CalendarSource{}
	err := scanAll(ctx, q, func(r *sql.Rows) error {
		var x CalendarSource
		if err := r.Scan(&x.ID, &x.Kind, &x.Name, &x.URL, &x.Username, &x.IntervalMin, &x.PluginID); err != nil {
			return err
		}
		x.Calendars = []Calendar{}
		c.Calendars = append(c.Calendars, x)
		return nil
	}, `SELECT id, kind, name, url, username, interval_min, plugin_id FROM calendar_sources ORDER BY id`)
	if err != nil {
		return err
	}
	for i := range c.Calendars {
		srcByID[c.Calendars[i].ID] = &c.Calendars[i]
	}
	type ref struct{ src, id string }
	var order []ref
	err = scanAll(ctx, q, func(r *sql.Rows) error {
		var x Calendar
		var src string
		if err := r.Scan(&x.ID, &src, &x.RemoteURL, &x.Name, &x.Color, &x.Writable); err != nil {
			return err
		}
		x.Access = []CalendarAccess{}
		if s := srcByID[src]; s != nil {
			s.Calendars = append(s.Calendars, x)
			order = append(order, ref{src, x.ID})
		}
		return nil
	}, `SELECT id, source_id, remote_url, name, color, writable FROM calendars ORDER BY id`)
	if err != nil {
		return err
	}
	calByID := map[string]*Calendar{}
	for _, o := range order {
		s := srcByID[o.src]
		for i := range s.Calendars {
			if s.Calendars[i].ID == o.id {
				calByID[o.id] = &s.Calendars[i]
			}
		}
	}
	return scanAll(ctx, q, func(r *sql.Rows) error {
		var calID, user, role sql.NullString
		var level string
		if err := r.Scan(&calID, &user, &role, &level); err != nil {
			return err
		}
		if cal := calByID[calID.String]; cal != nil {
			cal.Access = append(cal.Access, CalendarAccess{UserID: user.String, RoleID: role.String, Level: level})
		}
		return nil
	}, `SELECT calendar_id, user_id, role_id, level FROM calendar_access
		ORDER BY calendar_id, COALESCE(user_id, ''), COALESCE(role_id, '')`)
}

func loadTasks(ctx context.Context, q querier, c *config) error {
	c.Tasks = []Task{}
	return scanAll(ctx, q, func(r *sql.Rows) error {
		var x Task
		var rule, rotation string
		if err := r.Scan(&x.ID, &x.ListID, &x.Title, &x.Notes, &x.DueDate, &x.DueTime, &x.AssigneeID, &rule, &rotation, &x.AssignName); err != nil {
			return err
		}
		if rule != "" {
			x.Recurrence = &TaskRule{}
			if err := json.Unmarshal([]byte(rule), x.Recurrence); err != nil {
				return fmt.Errorf("task %s recurrence: %w", x.ID, err)
			}
		}
		if rotation != "" {
			if err := json.Unmarshal([]byte(rotation), &x.Rotation); err != nil {
				return fmt.Errorf("task %s rotation: %w", x.ID, err)
			}
		}
		c.Tasks = append(c.Tasks, x)
		return nil
	}, `SELECT id, list_id, title, notes, COALESCE(due_date,''), COALESCE(due_time,''), COALESCE(assignee_id,''),
		recurrence, rotation, CASE WHEN needs_assignment = 1 THEN assign_name ELSE '' END
		FROM tasks WHERE done_at IS NULL AND external_id = '' ORDER BY id`)
}
