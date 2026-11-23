package devices

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"smarthome/internal/ids"
)

// Order of floors and areas (one rule everywhere areas are listed):
// floors by level, then name, then ID; areas by their floor in that order
// (areas without a floor last), then by name. Names compare naturally and
// case-insensitively ("Zimmer 2" before "Zimmer 10").

// NaturalCompare compares two names case- and accent-insensitively, runs
// of digits by their numeric value.
func NaturalCompare(a, b string) int {
	for a != "" && b != "" {
		ra, na := utf8.DecodeRuneInString(a)
		rb, nb := utf8.DecodeRuneInString(b)
		if unicode.IsDigit(ra) && unicode.IsDigit(rb) {
			da, db := digitRun(a), digitRun(b)
			// Compare numerically: without leading zeros, the longer run is
			// larger; equal lengths compare digit by digit.
			ta, tb := strings.TrimLeft(da, "0"), strings.TrimLeft(db, "0")
			if c := cmp.Compare(len(ta), len(tb)); c != 0 {
				return c
			}
			if c := strings.Compare(ta, tb); c != 0 {
				return c
			}
			a, b = a[len(da):], b[len(db):]
			continue
		}
		if la, lb := foldRune(ra), foldRune(rb); la != lb {
			return cmp.Compare(la, lb)
		}
		a, b = a[na:], b[nb:]
	}
	return cmp.Compare(len(a), len(b))
}

// foldRune lowercases r and drops the accent of common Latin letters, so
// that "Ärmel" sorts with "a" as in the web client (Intl.Collator).
func foldRune(r rune) rune {
	r = unicode.ToLower(r)
	if f, ok := accentFold[r]; ok {
		return f
	}
	return r
}

var accentFold = map[rune]rune{
	'à': 'a', 'á': 'a', 'â': 'a', 'ã': 'a', 'ä': 'a', 'å': 'a', 'ç': 'c', 'è': 'e', 'é': 'e', 'ê': 'e', 'ë': 'e',
	'ì': 'i', 'í': 'i', 'î': 'i', 'ï': 'i', 'ñ': 'n', 'ò': 'o', 'ó': 'o', 'ô': 'o', 'õ': 'o', 'ö': 'o', 'ø': 'o',
	'ù': 'u', 'ú': 'u', 'û': 'u', 'ü': 'u', 'ý': 'y', 'ÿ': 'y', 'ß': 's',
}

func digitRun(s string) string {
	i := 0
	for i < len(s) {
		r, n := utf8.DecodeRuneInString(s[i:])
		if !unicode.IsDigit(r) {
			break
		}
		i += n
	}
	return s[:i]
}

// CompareFloors orders floors by level, then name, then ID.
func CompareFloors(a, b Floor) int {
	if c := cmp.Compare(a.Level, b.Level); c != 0 {
		return c
	}
	if c := NaturalCompare(a.Name, b.Name); c != 0 {
		return c
	}
	return strings.Compare(a.ID, b.ID)
}

// CompareAreas orders areas by floor (CompareFloors; without floor last),
// then name, then ID. A nil area (a device without one) comes after all.
func CompareAreas(a, b *Area) int {
	switch {
	case a == nil || b == nil:
		return cmp.Compare(b2i(a == nil), b2i(b == nil))
	case (a.Floor == nil) != (b.Floor == nil):
		return cmp.Compare(b2i(a.Floor == nil), b2i(b.Floor == nil))
	case a.Floor != nil && a.Floor.ID != b.Floor.ID:
		return CompareFloors(*a.Floor, *b.Floor)
	}
	if c := NaturalCompare(a.Name, b.Name); c != 0 {
		return c
	}
	return strings.Compare(a.ID, b.ID)
}

// The bounds of a floor level (basement -1, ground floor 0, first floor 1
// …); they only keep nonsense out.
const MinFloorLevel, MaxFloorLevel = -20, 200

// forgetDeletedFloor drops the tombstone of a floor name: the administrator
// uses the name again, so suggestions may match it.
func forgetDeletedFloor(ctx context.Context, tx *sql.Tx, name string) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM deleted_floor_names WHERE name = ?`, name)
	return err
}

// floorName validates a floor name.
func floorName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.Join(ErrInvalid, errors.New("name required"))
	}
	return name, nil
}

// CreateFloor adds a floor.
func (r *Registry) CreateFloor(ctx context.Context, name string, level int, icon string) (Floor, error) {
	name, err := floorName(name)
	if err != nil {
		return Floor{}, err
	}
	f := Floor{ID: ids.New(), Name: name, Level: level, Icon: strings.TrimSpace(icon)}
	err = r.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO floors (id, name, level, icon, created_at) VALUES (?,?,?,?,?)`,
			f.ID, f.Name, f.Level, f.Icon, ts(time.Now())); err != nil {
			return err
		}
		return forgetDeletedFloor(ctx, tx, f.Name)
	})
	if err != nil {
		return Floor{}, err
	}
	r.changed("floor:" + f.ID)
	return f, nil
}

// UpdateFloor changes name, level and/or icon of a floor (ErrNotFound for
// an unknown one).
func (r *Registry) UpdateFloor(ctx context.Context, id string, p FloorPatch) error {
	err := r.db.Tx(ctx, func(tx *sql.Tx) error {
		if err := floorFound(ctx, tx, id); err != nil {
			return err
		}
		if p.Name != nil {
			name, err := floorName(*p.Name)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE floors SET name=? WHERE id=?`, name, id); err != nil {
				return err
			}
			if err := forgetDeletedFloor(ctx, tx, name); err != nil {
				return err
			}
		}
		if p.Level != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE floors SET level=? WHERE id=?`, *p.Level, id); err != nil {
				return err
			}
		}
		if p.Icon != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE floors SET icon=? WHERE id=?`, strings.TrimSpace(*p.Icon), id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	r.changed("floor:" + id)
	return nil
}

// DeleteFloor removes a floor; its areas stay, without a floor. Their floor
// counts as decided by the administrator from now on, and the floor's name
// is remembered (deleted_floor_names), so a suggestion of an integration
// brings the floor back neither for them nor for other areas.
func (r *Registry) DeleteFloor(ctx context.Context, id string) error {
	err := r.db.Tx(ctx, func(tx *sql.Tx) error {
		if err := floorFound(ctx, tx, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE areas SET floor_manual = 1 WHERE floor_id = ?`, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO deleted_floor_names (name, deleted_at) SELECT name, ? FROM floors WHERE id = ?
			ON CONFLICT(name) DO UPDATE SET deleted_at = excluded.deleted_at`, ts(time.Now()), id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM floors WHERE id = ?`, id) // areas.floor_id: ON DELETE SET NULL
		return err
	})
	if err != nil {
		return err
	}
	r.changed("floor:" + id)
	return nil
}

// ListFloors returns all floors in floor order (CompareFloors).
func (r *Registry) ListFloors(ctx context.Context) ([]Floor, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id, name, level, icon FROM floors`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Floor
	for rows.Next() {
		var f Floor
		if err := rows.Scan(&f.ID, &f.Name, &f.Level, &f.Icon); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(out, CompareFloors)
	return out, nil
}

// floorExists: an unknown floor is ErrInvalid ("unknown floor").
func floorExists(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, id string) error {
	var n int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM floors WHERE id=?`, id).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return errors.Join(ErrInvalid, errors.New("unknown floor"))
	}
	return nil
}

// floorFound is floorExists for the floor a call is about: unknown is
// ErrNotFound.
func floorFound(ctx context.Context, tx *sql.Tx, id string) error {
	if err := floorExists(ctx, tx, id); err != nil {
		if errors.Is(err, ErrInvalid) {
			return ErrNotFound
		}
		return err
	}
	return nil
}

// suggestFloorTx applies the floor suggestion of a plugin report to the
// device's area: only while the area has no floor and no administrator has
// decided its floor (floor_manual), and only if the report suggests this
// very area (by name). The floor is found by name (case-insensitive) or
// created with the suggested level (clamped to the level bounds) — unless
// the administrator deleted a floor of that name: then nothing happens.
func suggestFloorTx(ctx context.Context, tx *sql.Tx, devID string, d PluginDevice, eff *effects) error {
	floor, area := strings.TrimSpace(d.SuggestedFloor), strings.TrimSpace(d.SuggestedArea)
	if floor == "" || area == "" {
		return nil
	}
	var areaID string
	err := tx.QueryRowContext(ctx, `SELECT a.id FROM devices dv JOIN areas a ON a.id = dv.area_id
		WHERE dv.id = ? AND a.floor_id IS NULL AND a.floor_manual = 0 AND a.name = ? COLLATE NOCASE`, devID, area).Scan(&areaID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var floorID string
	err = tx.QueryRowContext(ctx, `SELECT id FROM floors WHERE name = ? COLLATE NOCASE ORDER BY level, id LIMIT 1`, floor).Scan(&floorID)
	if errors.Is(err, sql.ErrNoRows) {
		var deleted int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM deleted_floor_names WHERE name = ?`, floor).Scan(&deleted); err != nil {
			return err
		}
		if deleted > 0 {
			return nil
		}
		floorID = ids.New()
		level := min(max(d.SuggestedFloorLevel, MinFloorLevel), MaxFloorLevel)
		if _, err := tx.ExecContext(ctx, `INSERT INTO floors (id, name, level, icon, created_at) VALUES (?,?,?,'',?)`,
			floorID, floor, level, ts(time.Now())); err != nil {
			return err
		}
		eff.touched["floor:"+floorID] = true
	} else if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE areas SET floor_id = ? WHERE id = ?`, floorID, areaID); err != nil {
		return err
	}
	eff.touched["area:"+areaID] = true
	return nil
}
