package devices

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"slices"
	"strings"
	"time"

	"smarthome/internal/ids"
)

// Radius bounds of a zone (metres) and the default when a location is set.
const (
	MinZoneRadius     = 10
	MaxZoneRadius     = 50000
	DefaultZoneRadius = 100
)

// Zone is a Bereich (parking lot, flat, work place ...). Rooms may belong
// to one (Area.ZoneID); devices stay with their rooms. Latitude, Longitude
// and RadiusM belong together (all nil: no location; RadiusM is
// DefaultZoneRadius unless set); Address is the text the location was
// found by. RoomCount and DeviceCount (devices of its rooms) are filled by
// ListZones. Zones are ordered by name (CompareZones).
type Zone struct {
	ID        string
	Name      string
	Icon      string
	Address   string
	Latitude  *float64
	Longitude *float64
	RadiusM   *int
	// IsHome: whoever is in this zone counts as at home.
	IsHome bool
	// IsPrimary: the one Bereich that is "the home" (at most one; it has a
	// location and always counts as home too).
	IsPrimary   bool
	RoomCount   int
	DeviceCount int
}

// ZoneInput creates a zone.
type ZoneInput struct {
	Name      string
	Icon      string
	Address   string
	Latitude  *float64
	Longitude *float64
	RadiusM   *int
	IsHome    bool
	// IsPrimary makes the new zone the primary one (it needs a location;
	// the former primary zone is no longer primary).
	IsPrimary bool
}

// ZonePatch changes a zone; nil fields stay. SetLocation replaces the whole
// location by Latitude, Longitude and RadiusM (Latitude and Longitude nil:
// no location, no radius; without RadiusM the default). Without
// SetLocation only RadiusM may be given, and only with an existing location.
type ZonePatch struct {
	Name        *string
	Icon        *string
	Address     *string
	SetLocation bool
	Latitude    *float64
	Longitude   *float64
	RadiusM     *int
	IsHome      *bool
	// IsPrimary: true makes this zone the primary one (the former primary
	// zone is not any more), false takes the mark away (there is then no
	// primary zone until another one is chosen).
	IsPrimary *bool
}

// Errors of the primary zone.
var (
	// ErrPrimaryNeedsPlace: a primary zone needs a location (also an
	// ErrInvalid).
	ErrPrimaryNeedsPlace = errors.Join(ErrInvalid, errors.New("a primary zone needs a location"))
	// ErrPrimaryInUse: the primary zone cannot be deleted; choose another
	// one first.
	ErrPrimaryInUse = errors.New("devices: the primary zone cannot be deleted")
)

// CompareZones orders zones: the primary one first, then by name (natural),
// then ID.
func CompareZones(a, b Zone) int {
	if a.IsPrimary != b.IsPrimary {
		if a.IsPrimary {
			return -1
		}
		return 1
	}
	if c := NaturalCompare(a.Name, b.Name); c != 0 {
		return c
	}
	return strings.Compare(a.ID, b.ID)
}

// normalizeZone validates a zone as a whole and fills the default radius.
func normalizeZone(z *Zone) error {
	bad := func(msg string) error { return errors.Join(ErrInvalid, errors.New(msg)) }
	if z.Name == "" {
		return bad("name required")
	}
	if z.IsPrimary {
		z.IsHome = true // the primary zone is always part of the home
		if z.Latitude == nil || z.Longitude == nil {
			return ErrPrimaryNeedsPlace
		}
	}
	if (z.Latitude == nil) != (z.Longitude == nil) {
		return bad("latitude and longitude belong together")
	}
	if z.Latitude == nil {
		if z.RadiusM != nil {
			return bad("a radius needs a location")
		}
		return nil
	}
	if lat := *z.Latitude; math.IsNaN(lat) || lat < -90 || lat > 90 {
		return bad("latitude must be between -90 and 90")
	}
	if lon := *z.Longitude; math.IsNaN(lon) || lon < -180 || lon > 180 {
		return bad("longitude must be between -180 and 180")
	}
	if z.RadiusM == nil {
		d := DefaultZoneRadius
		z.RadiusM = &d
	}
	if *z.RadiusM < MinZoneRadius || *z.RadiusM > MaxZoneRadius {
		return bad("radius must be between 10 and 50000 metres")
	}
	return nil
}

// CreateZone adds a zone; invalid input is ErrInvalid.
func (r *Registry) CreateZone(ctx context.Context, in ZoneInput) (Zone, error) {
	z := Zone{ID: ids.New(), Name: strings.TrimSpace(in.Name), Icon: strings.TrimSpace(in.Icon), Address: strings.TrimSpace(in.Address),
		Latitude: in.Latitude, Longitude: in.Longitude, RadiusM: in.RadiusM, IsHome: in.IsHome, IsPrimary: in.IsPrimary}
	if err := normalizeZone(&z); err != nil {
		return Zone{}, err
	}
	var before []string
	err := r.db.Tx(ctx, func(tx *sql.Tx) error {
		var err error
		if z.IsPrimary {
			if before, err = clearPrimary(ctx, tx, z.ID); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO zones (id,name,icon,address,latitude,longitude,radius_m,is_home,is_primary,created_at) VALUES (?,?,?,?,?,?,?,?,?,?)`,
			z.ID, z.Name, z.Icon, z.Address, z.Latitude, z.Longitude, z.RadiusM, b2i(z.IsHome), b2i(z.IsPrimary), ts(time.Now()))
		return err
	})
	if err != nil {
		return Zone{}, err
	}
	for _, id := range before {
		r.changed("zone:" + id)
	}
	r.changed("zone:" + z.ID)
	return z, nil
}

const zoneCols = `z.id, z.name, z.icon, z.address, z.latitude, z.longitude, z.radius_m, z.is_home, z.is_primary`

func scanZone(row interface{ Scan(...any) error }, z *Zone, extra ...any) error {
	var lat, lon sql.NullFloat64
	var radius sql.NullInt64
	var home, primary int
	if err := row.Scan(append([]any{&z.ID, &z.Name, &z.Icon, &z.Address, &lat, &lon, &radius, &home, &primary}, extra...)...); err != nil {
		return err
	}
	z.IsHome, z.IsPrimary = home != 0, primary != 0
	if lat.Valid && lon.Valid {
		z.Latitude, z.Longitude = &lat.Float64, &lon.Float64
	}
	if radius.Valid {
		v := int(radius.Int64)
		z.RadiusM = &v
	}
	return nil
}

// UpdateZone changes a zone (see ZonePatch); the result is validated as a
// whole. Unknown is ErrNotFound.
func (r *Registry) UpdateZone(ctx context.Context, id string, p ZonePatch) error {
	var before []string
	err := r.db.Tx(ctx, func(tx *sql.Tx) error {
		var z Zone
		err := scanZone(tx.QueryRowContext(ctx, `SELECT `+zoneCols+` FROM zones z WHERE z.id = ?`, id), &z)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if p.Name != nil {
			z.Name = strings.TrimSpace(*p.Name)
		}
		if p.Icon != nil {
			z.Icon = strings.TrimSpace(*p.Icon)
		}
		if p.Address != nil {
			z.Address = strings.TrimSpace(*p.Address)
		}
		if p.IsHome != nil {
			z.IsHome = *p.IsHome
		}
		if p.IsPrimary != nil {
			z.IsPrimary = *p.IsPrimary
		}
		if p.SetLocation {
			z.Latitude, z.Longitude, z.RadiusM = p.Latitude, p.Longitude, p.RadiusM
		} else if p.RadiusM != nil {
			z.RadiusM = p.RadiusM
		}
		if err := normalizeZone(&z); err != nil {
			return err
		}
		if z.IsPrimary {
			if before, err = clearPrimary(ctx, tx, id); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE zones SET name=?, icon=?, address=?, latitude=?, longitude=?, radius_m=?, is_home=?, is_primary=? WHERE id=?`,
			z.Name, z.Icon, z.Address, z.Latitude, z.Longitude, z.RadiusM, b2i(z.IsHome), b2i(z.IsPrimary), id)
		return err
	})
	if err != nil {
		return err
	}
	for _, other := range before {
		r.changed("zone:" + other)
	}
	r.changed("zone:" + id)
	return nil
}

// clearPrimary takes the primary mark from every zone but keep (in the
// transaction that sets it on keep, so there is never more than one) and
// returns the IDs it changed.
func clearPrimary(ctx context.Context, tx *sql.Tx, keep string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM zones WHERE is_primary = 1 AND id <> ?`, keep)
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
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, nil
	}
	_, err = tx.ExecContext(ctx, `UPDATE zones SET is_primary = 0 WHERE is_primary = 1 AND id <> ?`, keep)
	return out, err
}

// DeleteZone removes a zone (not the primary one: ErrPrimaryInUse); its rooms stay, without a zone (zone_id is
// cleared by the foreign key).
func (r *Registry) DeleteZone(ctx context.Context, id string) error {
	err := r.db.Tx(ctx, func(tx *sql.Tx) error {
		var primary int
		if err := tx.QueryRowContext(ctx, `SELECT is_primary FROM zones WHERE id=?`, id).Scan(&primary); err == nil && primary != 0 {
			return ErrPrimaryInUse
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM zones WHERE id=?`, id)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err == nil && n == 0 {
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return err
	}
	r.changed("zone:" + id)
	return nil
}

// ListZones returns all zones by name (CompareZones) with the number of
// their rooms and of the devices in those rooms.
func (r *Registry) ListZones(ctx context.Context) ([]Zone, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+zoneCols+`,
		(SELECT COUNT(*) FROM areas a WHERE a.zone_id = z.id),
		(SELECT COUNT(*) FROM devices d JOIN areas a ON a.id = d.area_id WHERE a.zone_id = z.id)
		FROM zones z`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Zone{}
	for rows.Next() {
		var z Zone
		if err := scanZone(rows, &z, &z.RoomCount, &z.DeviceCount); err != nil {
			return nil, err
		}
		out = append(out, z)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(out, CompareZones)
	return out, nil
}

// zoneExists: an unknown zone is ErrInvalid ("unknown zone").
func zoneExists(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, id string) error {
	var n int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM zones WHERE id=?`, id).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return errors.Join(ErrInvalid, errors.New("unknown zone"))
	}
	return nil
}
