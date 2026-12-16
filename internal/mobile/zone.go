package mobile

import (
	"math"
	"slices"
	"strings"
)

// Zone IDs with a fixed meaning. A Bereich of the zones table has its own ID.
const (
	// HomeZoneID is the value of the zone capability while a device is in
	// the primary Bereich. It is a stable alias, no Bereich has this ID:
	// automations, dashboards and chips compare the zone with "home" (as
	// they did when the home came from the settings), and the label of the
	// value is the name of the primary Bereich. Presence at home does not
	// depend on it (see inHome).
	HomeZoneID = "home"
	// AwayZoneID is the value of the zone capability outside every zone.
	AwayZoneID = "away"
)

// Limits of the zone logic (metres).
const (
	// MaxAccuracyM: a position less exact than this never changes the zone.
	MaxAccuracyM = 500
	// MaxHysteresisM caps the extra distance a device may be outside a zone
	// before it counts as having left it (the smaller of this and the
	// accuracy of the position).
	MaxHysteresisM = 100
)

// Zone is a circle: a Bereich with a location.
type Zone struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	RadiusM   int     `json:"radius_m"`
	// Home: whoever is in the zone counts as at home (the primary zone and
	// every zone flagged as home).
	Home bool `json:"home"`
	// Primary: the one primary Bereich (always Home too).
	Primary bool `json:"primary"`
}

const earthRadiusM = 6371008.8

// Haversine is the great-circle distance in metres between two points given
// in degrees.
func Haversine(lat1, lon1, lat2, lon2 float64) float64 {
	rad := math.Pi / 180
	p1, p2 := lat1*rad, lat2*rad
	dp, dl := (lat2-lat1)*rad, (lon2-lon1)*rad
	a := math.Sin(dp/2)*math.Sin(dp/2) + math.Cos(p1)*math.Cos(p2)*math.Sin(dl/2)*math.Sin(dl/2)
	return 2 * earthRadiusM * math.Asin(math.Min(1, math.Sqrt(a)))
}

// ResolveZone returns the zone ID of a position (AwayZoneID outside every
// zone) given the zone the device was in before (current: "" if unknown, an
// ID of zones, or AwayZoneID).
//
//   - A position with an accuracy over MaxAccuracyM changes nothing: current
//     is returned.
//   - A device enters a zone when it is within its radius.
//   - Hysteresis: the zone the device is in stays its zone until it is
//     farther than radius + min(accuracy, MaxHysteresisM) away.
//   - Where several zones apply, the one with the smallest radius wins (a
//     room inside the garden), then the primary one, then a home zone,
//     then the ID.
func ResolveZone(current string, lat, lon, accuracyM float64, zones []Zone) string {
	if accuracyM > MaxAccuracyM {
		return current
	}
	margin := math.Min(math.Max(accuracyM, 0), MaxHysteresisM)
	var in []Zone
	for _, z := range zones {
		d := Haversine(lat, lon, z.Latitude, z.Longitude)
		if d <= float64(z.RadiusM) || (z.ID == current && d <= float64(z.RadiusM)+margin) {
			in = append(in, z)
		}
	}
	if len(in) == 0 {
		return AwayZoneID
	}
	slices.SortFunc(in, func(a, b Zone) int {
		if a.RadiusM != b.RadiusM {
			return a.RadiusM - b.RadiusM
		}
		if a.Primary != b.Primary {
			if a.Primary {
				return -1
			}
			return 1
		}
		if a.Home != b.Home {
			if a.Home {
				return -1
			}
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	return in[0].ID
}
