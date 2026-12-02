// Package solar calculates the position of the sun and the times of its
// events (sunrise, twilight, solar noon). It is the NOAA solar calculator
// (Meeus, "Astronomical Algorithms"), good to about a minute outside the
// polar circles, and needs no network access. The automation engine (sun
// triggers) and the sun plugin share it.
package solar

import (
	"math"
	"time"
)

// Zenith angles in degrees of the sun's events: the sun's upper limb at the
// horizon (including refraction) and the three twilights.
const (
	ZenithSunrise      = 90.833
	ZenithCivil        = 96
	ZenithNautical     = 102
	ZenithAstronomical = 108
)

// HorizonElevation is the elevation (degrees) at which the sun counts as
// risen or set (the complement of ZenithSunrise).
const HorizonElevation = 90 - ZenithSunrise

// SunTimes returns sunrise and sunset (apparent, 90.833 degrees zenith) of
// the calendar day date as seen in loc, for the latitude lat (north
// positive) and longitude lon (east positive) in degrees. ok is false on
// days without a sunrise or without a sunset (polar day and night).
func SunTimes(date time.Time, lat, lon float64, loc *time.Location) (sunrise, sunset time.Time, ok bool) {
	rise, haveRise := Rise(date, lat, lon, loc, ZenithSunrise)
	set, haveSet := Set(date, lat, lon, loc, ZenithSunrise)
	if !haveRise || !haveSet {
		return time.Time{}, time.Time{}, false
	}
	return rise, set, true
}

// Rise returns when the sun rises through the zenith angle on the calendar
// day date as seen in loc (dawn for the twilight zeniths); ok is false if it
// does not on that day. A day may have a rise without a set and vice versa
// (high latitudes around the solstices).
func Rise(date time.Time, lat, lon float64, loc *time.Location, zenith float64) (time.Time, bool) {
	return crossing(date, lat, lon, loc, zenith, true)
}

// Set is the setting counterpart of Rise (dusk for the twilight zeniths).
func Set(date time.Time, lat, lon float64, loc *time.Location, zenith float64) (time.Time, bool) {
	return crossing(date, lat, lon, loc, zenith, false)
}

func crossing(date time.Time, lat, lon float64, loc *time.Location, zenith float64, rising bool) (time.Time, bool) {
	if loc == nil {
		loc = time.UTC
	}
	y, m, d := date.In(loc).Date()
	// The event of the local day lies on the UTC day before, the same or
	// after it, depending on the zone: take the one that falls on d.
	for off := -1; off <= 1; off++ {
		day := time.Date(y, m, d+off, 0, 0, 0, 0, time.UTC)
		if t, ok := event(day, lat, lon, zenith, rising); ok && sameDay(t.In(loc), y, m, d) {
			return t.In(loc), true
		}
	}
	return time.Time{}, false
}

// Noon returns the solar noon (the sun at its highest) of the calendar day
// date as seen in loc; it exists everywhere.
func Noon(date time.Time, lat, lon float64, loc *time.Location) time.Time {
	if loc == nil {
		loc = time.UTC
	}
	y, m, d := date.In(loc).Date()
	for off := -1; off <= 1; off++ {
		day := time.Date(y, m, d+off, 0, 0, 0, 0, time.UTC)
		jd := julianDay(day)
		_, eq := params(jd)
		// Second pass at the found time of day, as the NOAA sheet does.
		_, eq = params(jd + (720-4*lon-eq)/1440)
		t := day.Add(time.Duration((720 - 4*lon - eq) * float64(time.Minute))).In(loc)
		if sameDay(t, y, m, d) {
			return t
		}
	}
	return time.Date(y, m, d, 12, 0, 0, 0, loc)
}

// Position returns the elevation above the horizon (degrees, without
// refraction) and the azimuth (degrees clockwise from north) of the sun at t.
func Position(t time.Time, lat, lon float64) (elevation, azimuth float64) {
	u := t.UTC()
	jd := float64(u.UnixNano())/float64(24*time.Hour) + 2440587.5
	decl, eq := params(jd)
	utcMin := float64(u.Hour()*60+u.Minute()) + float64(u.Second())/60 + float64(u.Nanosecond())/6e10
	tst := math.Mod(utcMin+eq+4*lon+2880, 1440) // true solar time, minutes
	ha := tst/4 - 180
	latR, haR := rad(lat), rad(ha)
	cosZ := math.Sin(latR)*math.Sin(decl) + math.Cos(latR)*math.Cos(decl)*math.Cos(haR)
	cosZ = math.Max(-1, math.Min(1, cosZ))
	zen := math.Acos(cosZ)
	elevation = 90 - deg(zen)
	if sz := math.Sin(zen); math.Abs(sz) > 1e-9 && math.Abs(math.Cos(latR)) > 1e-9 {
		c := (math.Sin(latR)*cosZ - math.Sin(decl)) / (math.Cos(latR) * sz)
		c = math.Max(-1, math.Min(1, c))
		a := deg(math.Acos(c))
		if ha > 0 { // afternoon: the sun is in the west
			azimuth = math.Mod(a+180, 360)
		} else {
			azimuth = math.Mod(540-a, 360)
		}
	}
	return elevation, azimuth
}

func sameDay(t time.Time, y int, m time.Month, d int) bool {
	ty, tm, td := t.Date()
	return ty == y && tm == m && td == d
}

func rad(deg float64) float64 { return deg * math.Pi / 180 }
func deg(r float64) float64   { return r * 180 / math.Pi }

func julianDay(t time.Time) float64 { return float64(t.Unix())/86400 + 2440587.5 }

// event is the crossing of the zenith, rising or setting, belonging to the
// UTC day (0h UTC).
func event(day time.Time, lat, lon, zenith float64, rising bool) (time.Time, bool) {
	jd := julianDay(day)
	minutes, ok := crossMinutes(jd, lat, lon, zenith, rising)
	if !ok {
		return time.Time{}, false
	}
	// Second pass at the found time of day, as the NOAA sheet does.
	minutes, ok = crossMinutes(jd+minutes/1440, lat, lon, zenith, rising)
	if !ok {
		return time.Time{}, false
	}
	return day.Add(time.Duration(minutes * float64(time.Minute))), true
}

// params returns the sun's declination (radians) and the equation of time
// (minutes) at the Julian day jd.
func params(jd float64) (decl, eqTime float64) {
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
	decl = math.Asin(math.Sin(rad(obliq)) * math.Sin(rad(lambda)))
	y := math.Tan(rad(obliq/2)) * math.Tan(rad(obliq/2))
	l0r := rad(l0)
	eqTime = 4 * deg(y*math.Sin(2*l0r)-2*ecc*math.Sin(mr)+4*ecc*y*math.Sin(mr)*math.Cos(2*l0r)-
		0.5*y*y*math.Sin(4*l0r)-1.25*ecc*ecc*math.Sin(2*mr))
	return decl, eqTime
}

// crossMinutes returns the UTC minutes after midnight of the Julian day jd's
// date at which the sun crosses the zenith angle.
func crossMinutes(jd, lat, lon, zenith float64, rising bool) (float64, bool) {
	decl, eqTime := params(jd)
	cosHA := math.Cos(rad(zenith))/(math.Cos(rad(lat))*math.Cos(decl)) - math.Tan(rad(lat))*math.Tan(decl)
	if cosHA < -1 || cosHA > 1 || math.IsNaN(cosHA) {
		return 0, false
	}
	ha := deg(math.Acos(cosHA))
	if !rising {
		ha = -ha
	}
	return 720 - 4*(lon+ha) - eqTime, true
}
