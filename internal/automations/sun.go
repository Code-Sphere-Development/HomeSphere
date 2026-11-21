package automations

import (
	"math"
	"time"
)

// SunTimes returns sunrise and sunset (apparent, 90.833 degrees zenith) of
// the calendar day date as seen in loc, for the latitude lat (north
// positive) and longitude lon (east positive) in degrees. ok is false on
// days without a sunrise or without a sunset (polar day and night).
//
// It is the NOAA solar calculator (Meeus, "Astronomical Algorithms"), good
// to about a minute outside the polar circles.
func SunTimes(date time.Time, lat, lon float64, loc *time.Location) (sunrise, sunset time.Time, ok bool) {
	if loc == nil {
		loc = time.UTC
	}
	y, m, d := date.In(loc).Date()
	// The event of the local day lies on the UTC day before, the same or
	// after it, depending on the zone: take the one that falls on d.
	var rise, set time.Time
	var haveRise, haveSet bool
	for off := -1; off <= 1; off++ {
		day := time.Date(y, m, d+off, 0, 0, 0, 0, time.UTC)
		if r, k := sunEvent(day, lat, lon, true); k && sameDay(r.In(loc), y, m, d) {
			rise, haveRise = r.In(loc), true
		}
		if s, k := sunEvent(day, lat, lon, false); k && sameDay(s.In(loc), y, m, d) {
			set, haveSet = s.In(loc), true
		}
	}
	if !haveRise || !haveSet {
		return time.Time{}, time.Time{}, false
	}
	return rise, set, true
}

func sameDay(t time.Time, y int, m time.Month, d int) bool {
	ty, tm, td := t.Date()
	return ty == y && tm == m && td == d
}

func rad(deg float64) float64 { return deg * math.Pi / 180 }
func deg(r float64) float64   { return r * 180 / math.Pi }

// sunEvent is the sunrise or sunset belonging to the UTC day (0h UTC).
func sunEvent(day time.Time, lat, lon float64, rising bool) (time.Time, bool) {
	jd := float64(day.Unix())/86400 + 2440587.5
	minutes, ok := sunMinutes(jd, lat, lon, rising)
	if !ok {
		return time.Time{}, false
	}
	// Second pass at the found time of day, as the NOAA sheet does.
	minutes, ok = sunMinutes(jd+minutes/1440, lat, lon, rising)
	if !ok {
		return time.Time{}, false
	}
	return day.Add(time.Duration(minutes * float64(time.Minute))), true
}

// sunMinutes returns the UTC minutes after midnight of the Julian day jd's
// date at which the sun is at the horizon.
func sunMinutes(jd, lat, lon float64, rising bool) (float64, bool) {
	t := (jd - 2451545) / 36525
	l0 := math.Mod(280.46646+t*(36000.76983+t*0.0003032), 360)
	mean := 357.52911 + t*(35999.05029-0.0001537*t)
	ecc := 0.016708634 - t*(0.000042037+0.0000001267*t)
	mr := rad(mean)
	center := math.Sin(mr)*(1.914602-t*(0.004817+0.000014*t)) +
		math.Sin(2*mr)*(0.019993-0.000101*t) + math.Sin(3*mr)*0.000289
	trueLong := l0 + center
	omega := 125.04 - 1934.136*t
	lambda := trueLong - 0.00569 - 0.00478*math.Sin(rad(omega))
	seconds := 21.448 - t*(46.815+t*(0.00059-t*0.001813))
	obliq0 := 23 + (26+seconds/60)/60
	obliq := obliq0 + 0.00256*math.Cos(rad(omega))
	decl := math.Asin(math.Sin(rad(obliq)) * math.Sin(rad(lambda)))
	y := math.Tan(rad(obliq/2)) * math.Tan(rad(obliq/2))
	l0r := rad(l0)
	eqTime := 4 * deg(y*math.Sin(2*l0r)-2*ecc*math.Sin(mr)+4*ecc*y*math.Sin(mr)*math.Cos(2*l0r)-
		0.5*y*y*math.Sin(4*l0r)-1.25*ecc*ecc*math.Sin(2*mr))

	cosHA := math.Cos(rad(90.833))/(math.Cos(rad(lat))*math.Cos(decl)) - math.Tan(rad(lat))*math.Tan(decl)
	if cosHA < -1 || cosHA > 1 || math.IsNaN(cosHA) {
		return 0, false
	}
	ha := deg(math.Acos(cosHA))
	if !rising {
		ha = -ha
	}
	return 720 - 4*(lon+ha) - eqTime, true
}
