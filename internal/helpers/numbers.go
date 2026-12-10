package helpers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"smarthome/internal/devices"
	"smarthome/internal/ids"
	"smarthome/internal/store"
)

const (
	extNumberPrefix = "number:"
	maxUnitLen      = 16
	// maxNumberSteps bounds (max-min)/step, so a number stays usable as a
	// slider and its grid exact.
	maxNumberSteps = 1_000_000
	// numberLimit bounds min and max (the values stay exact in JSON).
	numberLimit = 1e12
)

// Number is a numeric helper like Home Assistant's input_number: a value
// between Min and Max on the grid Min + n*Step, shown with Unit. It is a
// virtual device with one capability of type number (command set_value), so
// rights, dashboards, history and automations treat it like any other.
type Number struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Min       float64   `json:"min"`
	Max       float64   `json:"max"`
	Step      float64   `json:"step"`
	Unit      string    `json:"unit"`
	Value     float64   `json:"value"`
	CreatedAt time.Time `json:"created_at"`
}

// NumberInput describes a number to create. Step 0 means 1; Value nil starts
// at Min.
type NumberInput struct {
	Name     string
	Min, Max float64
	Step     float64
	Unit     string
	Value    *float64
}

// NumberPatch changes a number; nil fields stay. A value outside new bounds
// moves to the nearest one.
type NumberPatch struct {
	Name     *string
	Min, Max *float64
	Step     *float64
	Unit     *string
}

// NumberExternalID is the external device and capability ID of number id.
func NumberExternalID(id string) string { return extNumberPrefix + id }

func finite(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) }

// clean validates the definition (bounds, step, unit) and puts Value on the
// grid inside the bounds.
func (n *Number) clean() error {
	n.Unit = strings.TrimSpace(n.Unit)
	switch {
	case !finite(n.Min) || !finite(n.Max) || math.Abs(n.Min) > numberLimit || math.Abs(n.Max) > numberLimit:
		return invalid("min and max must be numbers")
	case n.Min >= n.Max:
		return invalid("min must be less than max")
	case !finite(n.Step) || n.Step <= 0:
		return invalid("step must be greater than 0")
	case (n.Max-n.Min)/n.Step > maxNumberSteps:
		return invalid("step is too small for the range (at most %d steps)", maxNumberSteps)
	case utf8.RuneCountInString(n.Unit) > maxUnitLen:
		return invalid("unit must be at most %d characters", maxUnitLen)
	}
	n.Value = n.snap(n.Value)
	return nil
}

// snap puts v on the grid Min + k*Step and inside [Min, Max].
func (n Number) snap(v float64) float64 {
	v = math.Min(n.Max, math.Max(n.Min, v))
	v = n.Min + math.Round((v-n.Min)/n.Step)*n.Step
	if v > n.Max { // the grid's last point may lie beyond Max
		v -= n.Step
	}
	return math.Round(v*1e9) / 1e9 // no float noise (0.30000000000000004)
}

// CreateNumber adds a number and its device.
func (s *Service) CreateNumber(ctx context.Context, in NumberInput) (Number, error) {
	name, err := cleanName(in.Name)
	if err != nil {
		return Number{}, err
	}
	n := Number{ID: ids.New(), Name: name, Min: in.Min, Max: in.Max, Step: in.Step, Unit: in.Unit, Value: in.Min,
		CreatedAt: time.Now().UTC().Truncate(time.Second)}
	if n.Step == 0 {
		n.Step = 1
	}
	if in.Value != nil {
		if !finite(*in.Value) {
			return Number{}, invalid("the initial value must be a number")
		}
		n.Value = *in.Value
	}
	if err := n.clean(); err != nil {
		return Number{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.ExecContext(ctx, `INSERT INTO helper_numbers (id, name, min_value, max_value, step, unit, value, created_at) VALUES (?,?,?,?,?,?,?,?)`,
		n.ID, n.Name, n.Min, n.Max, n.Step, n.Unit, n.Value, store.FormatTime(n.CreatedAt))
	if err != nil {
		if store.IsUniqueViolation(err) {
			return Number{}, ErrDuplicate
		}
		return Number{}, err
	}
	if err := s.publishNumber(ctx, n); err != nil {
		if _, derr := s.db.ExecContext(ctx, `DELETE FROM helper_numbers WHERE id = ?`, n.ID); derr != nil {
			slog.Error("helpers: roll back number", "number", n.ID, "err", derr)
		}
		if rerr := s.reg.RemoveFromPlugin(ctx, devices.HelpersPluginID, NumberExternalID(n.ID)); rerr != nil && !errors.Is(rerr, devices.ErrNotFound) {
			slog.Error("helpers: remove device of rolled back number", "number", n.ID, "err", rerr)
		}
		return Number{}, err
	}
	return n, nil
}

// UpdateNumber renames a number and/or changes its bounds, step and unit.
func (s *Service) UpdateNumber(ctx context.Context, id string, p NumberPatch) (Number, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, err := s.number(ctx, id)
	if err != nil {
		return Number{}, err
	}
	if p.Name != nil {
		if n.Name, err = cleanName(*p.Name); err != nil {
			return Number{}, err
		}
	}
	if p.Min != nil {
		n.Min = *p.Min
	}
	if p.Max != nil {
		n.Max = *p.Max
	}
	if p.Step != nil {
		n.Step = *p.Step
	}
	if p.Unit != nil {
		n.Unit = *p.Unit
	}
	if err := n.clean(); err != nil {
		return Number{}, err
	}
	if err := s.storeNumber(ctx, n); err != nil {
		return Number{}, err
	}
	if err := s.publishNumber(ctx, n); err != nil {
		return Number{}, err
	}
	return n, nil
}

// DeleteNumber removes the number and its device.
func (s *Service) DeleteNumber(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.number(ctx, id); err != nil {
		return err
	}
	if err := s.reg.RemoveFromPlugin(ctx, devices.HelpersPluginID, NumberExternalID(id)); err != nil && !errors.Is(err, devices.ErrNotFound) {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM helper_numbers WHERE id = ?`, id)
	return err
}

// Numbers lists all numbers sorted by name (case-insensitive), then ID.
func (s *Service) Numbers(ctx context.Context) ([]Number, error) { return s.numbers(ctx) }

// Number returns one number.
func (s *Service) Number(ctx context.Context, id string) (Number, error) { return s.number(ctx, id) }

const numberCols = `id, name, min_value, max_value, step, unit, value, created_at`

func scanNumber(sc scanner) (Number, error) {
	var n Number
	var created string
	if err := sc.Scan(&n.ID, &n.Name, &n.Min, &n.Max, &n.Step, &n.Unit, &n.Value, &created); err != nil {
		return Number{}, err
	}
	var err error
	n.CreatedAt, err = store.ParseTime(created)
	return n, err
}

func (s *Service) number(ctx context.Context, id string) (Number, error) {
	n, err := scanNumber(s.db.QueryRowContext(ctx, `SELECT `+numberCols+` FROM helper_numbers WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Number{}, ErrNotFound
	}
	return n, err
}

func (s *Service) numbers(ctx context.Context) ([]Number, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+numberCols+` FROM helper_numbers ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Number{}
	for rows.Next() {
		n, err := scanNumber(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func (s *Service) storeNumber(ctx context.Context, n Number) error {
	_, err := s.db.ExecContext(ctx, `UPDATE helper_numbers SET name = ?, min_value = ?, max_value = ?, step = ?, unit = ?, value = ? WHERE id = ?`,
		n.Name, n.Min, n.Max, n.Step, n.Unit, n.Value, n.ID)
	if store.IsUniqueViolation(err) {
		return ErrDuplicate
	}
	return err
}

// publishNumber upserts the number's device and reports its value.
func (s *Service) publishNumber(ctx context.Context, n Number) error {
	ext := NumberExternalID(n.ID)
	attrs := map[string]any{"min": n.Min, "max": n.Max, "step": n.Step}
	if n.Unit != "" {
		attrs["unit"] = n.Unit
	}
	err := s.reg.UpsertFromPlugin(ctx, devices.HelpersPluginID, devices.PluginDevice{
		ExternalID: ext,
		Name:       "Zahl: " + n.Name,
		Model:      "Zahl",
		Capabilities: []devices.PluginCapability{{
			ExternalID: ext, Key: "number", Name: n.Name, Type: devices.CapNumber, Attributes: attrs,
		}},
	})
	if err != nil {
		return err
	}
	reported, _ := json.Marshal(map[string]any{"value": n.Value})
	return s.reg.ApplyStateFromPlugin(ctx, devices.HelpersPluginID, ext, devices.AvailAvailable, "", reported, s.now())
}

// dispatchNumber applies set_value to a number: the value must lie within
// the bounds (else the command is refused) and is put on the step grid.
func (s *Service) dispatchNumber(ctx context.Context, id string, cmd devices.Command) error {
	n, err := s.number(ctx, id)
	if err != nil {
		return err
	}
	if cmd.Name != "set_value" {
		return invalid("number %q does not accept %q", n.Name, cmd.Name)
	}
	v, ok := cmd.Args["value"].(float64)
	if !ok || !finite(v) {
		return invalid("value must be a number")
	}
	if v < n.Min || v > n.Max {
		return invalid("value %v is outside %v to %v", v, n.Min, n.Max)
	}
	n.Value = n.snap(v)
	if err := s.storeNumber(ctx, n); err != nil {
		return err
	}
	return s.publishNumber(ctx, n)
}
