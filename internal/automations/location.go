package automations

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"smarthome/internal/settings"
)

// Settings of the home's location (sun triggers and conditions, and the
// time zone of time triggers, time windows and weekdays).
const (
	SettingAddress   = "location.address"
	SettingLatitude  = "location.latitude"
	SettingLongitude = "location.longitude"
	SettingTimezone  = "location.timezone"
	// SettingRadius was the radius (metres) of the home zone the HomeSphere
	// app was told about. The home is now the primary Bereich (zones); the
	// key stays registered because the one-time carry-over of the old home
	// reads it (mobile.Service.MigrateHome). It is not shown any more.
	SettingRadius = "location.radius_m"
)

// Bounds and default of SettingRadius (those of a zone, see devices.Zone).
const (
	MinRadius     = 10
	MaxRadius     = 50000
	DefaultRadius = 100
)

// maxAddress bounds the address text (characters).
const maxAddress = 500

// Geo is where the home is. Set is false while no coordinates were
// configured (both zero): sun triggers and conditions cannot be decided.
type Geo struct {
	Lat, Lon float64
	Loc      *time.Location
	Set      bool
}

// RegisterSettings declares the location settings. The time zone defaults
// to empty: the system's (the TZ environment variable, else the host's).
func RegisterSettings(s *settings.Service) {
	// The address the coordinates were looked up for: shown only, never
	// used for calculations.
	s.Register(SettingAddress, "", func(v any) error {
		a, ok := v.(string)
		if !ok || utf8.RuneCountInString(a) > maxAddress {
			return fmt.Errorf("must be text of at most %d characters", maxAddress)
		}
		return nil
	})
	s.Register(SettingLatitude, 0.0, rangeValidator(-90, 90))
	s.Register(SettingLongitude, 0.0, rangeValidator(-180, 180))
	s.Register(SettingRadius, DefaultRadius, func(v any) error {
		if x, ok := v.(int); !ok || x < MinRadius || x > MaxRadius {
			return fmt.Errorf("must be between %d and %d", MinRadius, MaxRadius)
		}
		return nil
	})
	s.Register(SettingTimezone, "", func(v any) error {
		name, _ := v.(string)
		if name == "" {
			return nil
		}
		if name == "Local" {
			return errors.New("must be an IANA time zone such as Europe/Berlin")
		}
		if _, err := time.LoadLocation(name); err != nil {
			return errors.New("must be an IANA time zone such as Europe/Berlin or empty")
		}
		return nil
	})
}

func rangeValidator(lo, hi float64) settings.Validator {
	return func(v any) error {
		if x, ok := v.(float64); !ok || x < lo || x > hi {
			return fmt.Errorf("must be between %g and %g", lo, hi)
		}
		return nil
	}
}

// SettingsGeo returns the location from the settings. The result is
// cached (with the loaded time zone) until a location setting changes or
// the settings are reloaded; unreadable or invalid values fall back to the
// system zone and "not set".
func SettingsGeo(s *settings.Service) func() Geo {
	type entry struct {
		ver uint64
		geo Geo
	}
	var (
		ver   atomic.Uint64
		cache atomic.Pointer[entry]
	)
	s.OnChange(func(key string) {
		if key == "" || strings.HasPrefix(key, "location.") {
			ver.Add(1)
		}
	})
	return func() Geo {
		v := ver.Load()
		if c := cache.Load(); c != nil && c.ver == v {
			return c.geo
		}
		ctx := context.Background()
		var g Geo
		_ = s.GetJSON(ctx, SettingLatitude, &g.Lat)
		_ = s.GetJSON(ctx, SettingLongitude, &g.Lon)
		g.Set = g.Lat != 0 || g.Lon != 0
		if name, err := s.GetString(ctx, SettingTimezone); err == nil && name != "" {
			if loc, err := time.LoadLocation(name); err == nil {
				g.Loc = loc
			}
		}
		// Stamped with the version read before: a change meanwhile makes
		// the entry stale at once.
		cache.Store(&entry{ver: v, geo: g})
		return g
	}
}

// geo is the current location; the zone falls back to deps.Location.
func (e *Engine) geo() Geo {
	var g Geo
	if e.deps.Geo != nil {
		g = e.deps.Geo()
	}
	if g.Loc == nil {
		g.Loc = e.deps.Location
	}
	return g
}

// Reschedule recomputes the next occurrence of every time and sun trigger,
// after the location or time zone changed. Intervals keep their phase.
func (e *Engine) Reschedule() { e.sched.reschedule() }
