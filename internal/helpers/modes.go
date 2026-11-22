package helpers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"smarthome/internal/devices"
	"smarthome/internal/ids"
	"smarthome/internal/store"
)

// Mode kinds.
const (
	KindSwitch = "switch"
	KindSelect = "select"
)

const (
	maxNameLen    = 80
	maxOptions    = 50
	extModePrefix = "mode:"
)

// Mode is a named state object: an on/off switch or a choice of options.
// Exactly one of On (kind switch) and Option (kind select) is meaningful.
type Mode struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Kind      string    `json:"kind"`
	Options   []string  `json:"options"`
	On        bool      `json:"on"`
	Option    string    `json:"option"`
	CreatedAt time.Time `json:"created_at"`
}

// ModePatch changes a mode; nil fields stay. Options only apply to kind
// select; a current option no longer offered falls back to the first one.
type ModePatch struct {
	Name    *string
	Options *[]string
}

// ExternalID is the external device and capability ID of mode id.
func ExternalID(id string) string { return extModePrefix + id }

func (m Mode) stateJSON() json.RawMessage {
	var b []byte
	if m.Kind == KindSwitch {
		b, _ = json.Marshal(map[string]any{"on": m.On})
	} else {
		b, _ = json.Marshal(map[string]any{"option": m.Option})
	}
	return b
}

func (m Mode) valueJSON() string {
	var b []byte
	if m.Kind == KindSwitch {
		b, _ = json.Marshal(m.On)
	} else {
		b, _ = json.Marshal(m.Option)
	}
	return string(b)
}

func cleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > maxNameLen {
		return "", invalid("name must be 1 to %d characters", maxNameLen)
	}
	return name, nil
}

func cleanOptions(opts []string) ([]string, error) {
	if len(opts) < 2 || len(opts) > maxOptions {
		return nil, invalid("a select mode needs 2 to %d options", maxOptions)
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(opts))
	for _, o := range opts {
		o = strings.TrimSpace(o)
		if o == "" || utf8.RuneCountInString(o) > maxNameLen {
			return nil, invalid("an option must be 1 to %d characters", maxNameLen)
		}
		if seen[strings.ToLower(o)] {
			return nil, invalid("duplicate option %q", o)
		}
		seen[strings.ToLower(o)] = true
		out = append(out, o)
	}
	return out, nil
}

func indexOption(opts []string, o string) int {
	for i, v := range opts {
		if v == o {
			return i
		}
	}
	return -1
}

// CreateMode adds a mode and its device. initial is a bool (switch, default
// off) or an option string (select, default the first option); nil means the
// default.
func (s *Service) CreateMode(ctx context.Context, name, kind string, options []string, initial any) (Mode, error) {
	name, err := cleanName(name)
	if err != nil {
		return Mode{}, err
	}
	m := Mode{ID: ids.New(), Name: name, Kind: kind, Options: []string{}, CreatedAt: time.Now().UTC().Truncate(time.Second)}
	switch kind {
	case KindSwitch:
		if len(options) > 0 {
			return Mode{}, invalid("a switch mode has no options")
		}
		switch v := initial.(type) {
		case nil:
		case bool:
			m.On = v
		default:
			return Mode{}, invalid("initial value of a switch must be true or false")
		}
	case KindSelect:
		if m.Options, err = cleanOptions(options); err != nil {
			return Mode{}, err
		}
		m.Option = m.Options[0]
		switch v := initial.(type) {
		case nil:
		case string:
			i := indexOption(m.Options, strings.TrimSpace(v))
			if i < 0 {
				return Mode{}, invalid("initial value %q is not one of the options", v)
			}
			m.Option = m.Options[i]
		default:
			return Mode{}, invalid("initial value of a select must be one of its options")
		}
	default:
		return Mode{}, invalid("kind must be %q or %q", KindSwitch, KindSelect)
	}
	opts, _ := json.Marshal(m.Options)

	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO helper_modes (id, name, kind, options_json, value_json, created_at) VALUES (?,?,?,?,?,?)`,
		m.ID, m.Name, m.Kind, string(opts), m.valueJSON(), store.FormatTime(m.CreatedAt))
	if err != nil {
		if store.IsUniqueViolation(err) {
			return Mode{}, ErrDuplicate
		}
		return Mode{}, err
	}
	if err := s.publish(ctx, m); err != nil {
		// Roll back: no row without a (complete) device. Start also repairs
		// leftovers of a failure in between.
		if _, derr := s.db.ExecContext(ctx, `DELETE FROM helper_modes WHERE id = ?`, m.ID); derr != nil {
			slog.Error("helpers: roll back mode", "mode", m.ID, "err", derr)
		}
		if rerr := s.reg.RemoveFromPlugin(ctx, devices.HelpersPluginID, ExternalID(m.ID)); rerr != nil && !errors.Is(rerr, devices.ErrNotFound) {
			slog.Error("helpers: remove device of rolled back mode", "mode", m.ID, "err", rerr)
		}
		return Mode{}, err
	}
	return m, nil
}

// UpdateMode renames a mode and/or replaces the options of a select.
func (s *Service) UpdateMode(ctx context.Context, id string, p ModePatch) (Mode, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.mode(ctx, id)
	if err != nil {
		return Mode{}, err
	}
	if p.Name != nil {
		if m.Name, err = cleanName(*p.Name); err != nil {
			return Mode{}, err
		}
	}
	if p.Options != nil {
		if m.Kind != KindSelect {
			return Mode{}, invalid("a switch mode has no options")
		}
		if m.Options, err = cleanOptions(*p.Options); err != nil {
			return Mode{}, err
		}
		if indexOption(m.Options, m.Option) < 0 {
			m.Option = m.Options[0]
		}
	}
	if err := s.store(ctx, m); err != nil {
		return Mode{}, err
	}
	if err := s.publish(ctx, m); err != nil {
		return Mode{}, err
	}
	return m, nil
}

// DeleteMode removes the mode and its device (with grants, history stays as
// the registry keeps it).
func (s *Service) DeleteMode(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.mode(ctx, id); err != nil {
		return err
	}
	// Device first: if removing the row fails afterwards, Start reports the
	// mode's device again; the other way round would leave an orphan device.
	if err := s.reg.RemoveFromPlugin(ctx, devices.HelpersPluginID, ExternalID(id)); err != nil && !errors.Is(err, devices.ErrNotFound) {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM helper_modes WHERE id = ?`, id)
	return err
}

// Modes lists all modes sorted by name (case-insensitive), then ID.
func (s *Service) Modes(ctx context.Context) ([]Mode, error) { return s.modes(ctx) }

// Mode returns one mode.
func (s *Service) Mode(ctx context.Context, id string) (Mode, error) { return s.mode(ctx, id) }

// ModeValue returns the current state of a mode: a bool for a switch, the
// selected option (string) for a select.
func (s *Service) ModeValue(ctx context.Context, id string) (any, error) {
	m, err := s.mode(ctx, id)
	if err != nil {
		return nil, err
	}
	if m.Kind == KindSwitch {
		return m.On, nil
	}
	return m.Option, nil
}

const modeCols = `id, name, kind, options_json, value_json, created_at`

type scanner interface{ Scan(dest ...any) error }

func scanMode(sc scanner) (Mode, error) {
	var m Mode
	var opts, val, created string
	if err := sc.Scan(&m.ID, &m.Name, &m.Kind, &opts, &val, &created); err != nil {
		return Mode{}, err
	}
	m.Options = []string{}
	if err := json.Unmarshal([]byte(opts), &m.Options); err != nil {
		return Mode{}, err
	}
	var err error
	if m.Kind == KindSwitch {
		err = json.Unmarshal([]byte(val), &m.On)
	} else {
		err = json.Unmarshal([]byte(val), &m.Option)
	}
	if err != nil {
		return Mode{}, err
	}
	m.CreatedAt, err = store.ParseTime(created)
	return m, err
}

func (s *Service) mode(ctx context.Context, id string) (Mode, error) {
	m, err := scanMode(s.db.QueryRowContext(ctx, `SELECT `+modeCols+` FROM helper_modes WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Mode{}, ErrNotFound
	}
	return m, err
}

func (s *Service) modes(ctx context.Context) ([]Mode, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+modeCols+` FROM helper_modes ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Mode{}
	for rows.Next() {
		m, err := scanMode(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// store persists name, options and value of m.
func (s *Service) store(ctx context.Context, m Mode) error {
	opts, _ := json.Marshal(m.Options)
	_, err := s.db.ExecContext(ctx, `UPDATE helper_modes SET name = ?, options_json = ?, value_json = ? WHERE id = ?`,
		m.Name, string(opts), m.valueJSON(), m.ID)
	if store.IsUniqueViolation(err) {
		return ErrDuplicate
	}
	return err
}

// publish upserts the mode's device and reports its state as available.
func (s *Service) publish(ctx context.Context, m Mode) error {
	typ := devices.CapSwitch
	var attrs map[string]any
	if m.Kind == KindSelect {
		typ = devices.CapSelect
		attrs = map[string]any{"options": m.Options}
	}
	ext := ExternalID(m.ID)
	err := s.reg.UpsertFromPlugin(ctx, devices.HelpersPluginID, devices.PluginDevice{
		ExternalID: ext,
		Name:       "Modus: " + m.Name,
		Model:      "Modus",
		Capabilities: []devices.PluginCapability{{
			ExternalID: ext, Key: "mode", Name: m.Name, Type: typ, Attributes: attrs,
		}},
	})
	if err != nil {
		return err
	}
	return s.reg.ApplyStateFromPlugin(ctx, devices.HelpersPluginID, ext, devices.AvailAvailable, "", m.stateJSON(), s.now())
}
