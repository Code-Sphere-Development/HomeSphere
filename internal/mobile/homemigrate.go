package mobile

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"smarthome/internal/automations"
	"smarthome/internal/devices"
)

// MigrateHome turns the former home of the settings (location.latitude,
// longitude and radius_m, the artificial zone "home") into a real Bereich
// that is primary. It runs once at start (SettingHomeMigrated) and is
// repeatable after a crash in between:
//
//   - A primary Bereich exists already: nothing is changed.
//   - Else, with a location in the settings: a Bereich with a location whose
//     circle contains that location becomes primary (and a home zone); of
//     several, home zones first, then the nearest centre, then the ID. With
//     none, a Bereich "Zuhause"/"Home" is created from the settings
//     (address, radius_m), primary and a home zone.
//   - Else (no location, no primary): nothing; there is no home as before
//     ("home location not set").
//
// Stored zones "home" of the phones become the ID of the primary Bereich, so
// nobody is "away" for a moment and no presence changes: the presence value
// of a phone is only written with its next report, and the reported zone
// value for the primary Bereich is still "home".
func (s *Service) MigrateHome(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.migrateHomeLocked(ctx)
}

func (s *Service) migrateHomeLocked(ctx context.Context) error {
	done, err := s.settings.GetBool(ctx, SettingHomeMigrated)
	if err != nil {
		return err
	}
	if done {
		return nil
	}
	list, err := s.reg.ListZones(ctx)
	if err != nil {
		return err
	}
	primary := ""
	for _, z := range list {
		if z.IsPrimary {
			primary = z.ID
			break
		}
	}
	if primary == "" {
		if primary, err = s.pickPrimary(ctx, list); err != nil {
			return err
		}
	}
	if primary != "" {
		if _, err := s.db.ExecContext(ctx, `UPDATE mobile_devices SET zone_id = ? WHERE zone_id = ?`, primary, HomeZoneID); err != nil {
			return err
		}
	}
	return s.settings.Set(ctx, SettingHomeMigrated, true)
}

// pickPrimary makes a Bereich primary as described at MigrateHome and
// returns its ID ("" if there is no home to carry over).
func (s *Service) pickPrimary(ctx context.Context, list []devices.Zone) (string, error) {
	var lat, lon float64
	if err := s.settings.GetJSON(ctx, automations.SettingLatitude, &lat); err != nil {
		return "", err
	}
	if err := s.settings.GetJSON(ctx, automations.SettingLongitude, &lon); err != nil {
		return "", err
	}
	if lat == 0 && lon == 0 {
		return "", nil
	}
	type cand struct {
		z devices.Zone
		d float64
	}
	var cands []cand
	for _, z := range list {
		if z.Latitude == nil || z.Longitude == nil {
			continue
		}
		r := devices.DefaultZoneRadius
		if z.RadiusM != nil {
			r = *z.RadiusM
		}
		if d := Haversine(lat, lon, *z.Latitude, *z.Longitude); d <= float64(r) {
			cands = append(cands, cand{z, d})
		}
	}
	slices.SortFunc(cands, func(a, b cand) int {
		if a.z.IsHome != b.z.IsHome {
			if a.z.IsHome {
				return -1
			}
			return 1
		}
		if a.d != b.d {
			if a.d < b.d {
				return -1
			}
			return 1
		}
		return strings.Compare(a.z.ID, b.z.ID)
	})
	if len(cands) > 0 {
		id := cands[0].z.ID
		yes := true
		if err := s.reg.UpdateZone(ctx, id, devices.ZonePatch{IsPrimary: &yes, IsHome: &yes}); err != nil {
			return "", fmt.Errorf("mobile: make zone %s primary: %w", id, err)
		}
		slog.Info("mobile: the home of the settings is now the primary zone", "zone", id, "name", cands[0].z.Name)
		return id, nil
	}
	radius, err := s.settings.GetInt(ctx, automations.SettingRadius)
	if err != nil || radius < automations.MinRadius || radius > automations.MaxRadius {
		radius = automations.DefaultRadius
	}
	address, _ := s.settings.GetString(ctx, automations.SettingAddress)
	z, err := s.reg.CreateZone(ctx, devices.ZoneInput{Name: tr(s.locale(ctx), HomeZoneID), Icon: "mdi:home", Address: address,
		Latitude: &lat, Longitude: &lon, RadiusM: &radius, IsHome: true, IsPrimary: true})
	if err != nil {
		return "", fmt.Errorf("mobile: create primary zone: %w", err)
	}
	slog.Info("mobile: the home of the settings became a Bereich", "zone", z.ID, "name", z.Name)
	return z.ID, nil
}
