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
	IsHome      bool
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
}

// CompareZones orders zones by name (natural), then ID.
func CompareZones(a, b Zone) int {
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
		Latitude: in.Latitude, Longitude: in.Longitude, RadiusM: in.RadiusM, IsHome: in.IsHome}
	if err := normalizeZone(&z); err != nil {
		return Zone{}, err
	}
	err := r.db.Tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO zones (id,name,icon,address,latitude,longitude,radius_m,is_home,created_at) VALUES (?,?,?,?,?,?,?,?,?)`,
			z.ID, z.Name, z.Icon, z.Address, z.Latitude, z.Longitude, z.RadiusM, b2i(z.IsHome), ts(time.Now()))
		return err
	})
	if err != nil {
		return Zone{}, err
	}
	r.changed("zone:" + z.ID)
	return z, nil
}

const zoneCols = `z.id, z.name, z.icon, z.address, z.latitude, z.longitude, z.radius_m, z.is_home`

func scanZone(row interface{ Scan(...any) error }, z *Zone, extra ...any) error {
	var lat, lon sql.NullFloat64
	var radius sql.NullInt64
	var home int
	if err := row.Scan(append([]any{&z.ID, &z.Name, &z.Icon, &z.Address, &lat, &lon, &radius, &home}, extra...)...); err != nil {
		return err
	}
	z.IsHome = home != 0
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
		if p.SetLocation {
			z.Latitude, z.Longitude, z.RadiusM = p.Latitude, p.Longitude, p.RadiusM
		} else if p.RadiusM != nil {
			z.RadiusM = p.RadiusM
		}
		if err := normalizeZone(&z); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE zones SET name=?, icon=?, address=?, latitude=?, longitude=?, radius_m=?, is_home=? WHERE id=?`,
			z.Name, z.Icon, z.Address, z.Latitude, z.Longitude, z.RadiusM, b2i(z.IsHome), id)
		return err
	})
	if err != nil {
		return err
	}
	r.changed("zone:" + id)
	return nil
}

// DeleteZone removes a zone; its rooms stay, without a zone (zone_id is
// cleared by the foreign key).
func (r *Registry) DeleteZone(ctx context.Context, id string) error {
	err := r.db.Tx(ctx, func(tx *sql.Tx) error {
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
