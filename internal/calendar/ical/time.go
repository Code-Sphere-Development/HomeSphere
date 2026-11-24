package ical

import (
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	// Embedded zone data: the container image needs none of its own (spec §5).
	_ "time/tzdata"
)

var (
	errBadTime     = errors.New("ical: malformed date or time")
	errBadDuration = errors.New("ical: malformed duration")
)

var zoneCache sync.Map // TZID → *time.Location (nil = unknown)

// resolveZone maps a TZID to a location: IANA name, known Windows name, or
// an IANA name behind a vendor prefix ("/mozilla.org/20050126_1/Europe/Berlin").
// ok is false for an unknown TZID.
func resolveZone(tzid string) (*time.Location, bool) {
	if v, hit := zoneCache.Load(tzid); hit {
		loc, _ := v.(*time.Location)
		return loc, loc != nil
	}
	loc := lookupZone(strings.TrimSpace(tzid))
	zoneCache.Store(tzid, loc)
	return loc, loc != nil
}

func lookupZone(id string) *time.Location {
	if id == "" || strings.EqualFold(id, "Local") {
		return nil
	}
	if loc, err := time.LoadLocation(id); err == nil {
		return loc
	}
	if iana, ok := windowsZones[id]; ok {
		if loc, err := time.LoadLocation(iana); err == nil {
			return loc
		}
	}
	for rest := strings.TrimLeft(id, "/"); ; {
		i := strings.IndexByte(rest, '/')
		if i < 0 {
			return nil
		}
		rest = rest[i+1:]
		if loc, err := time.LoadLocation(rest); err == nil && rest != "" && !strings.EqualFold(rest, "Local") {
			return loc
		}
	}
}

// isDateValue reports whether a DTSTART-like value is a DATE (VALUE=DATE
// or eight digits without a time part).
func isDateValue(p Prop, v string) bool {
	return strings.EqualFold(p.Param("VALUE"), "DATE") || (len(v) == 8 && !strings.ContainsRune(v, 'T'))
}

// parseValue parses one DATE or DATE-TIME value of property p. DATE values
// become local midnight in platform (all-day); DATE-TIME values use UTC
// ("Z"), the TZID, or platform (floating). zoneOK is false for an unknown
// TZID, which falls back to platform.
func parseValue(p Prop, v string, platform *time.Location) (t time.Time, date, zoneOK bool, err error) {
	v = strings.TrimSpace(v)
	if isDateValue(p, v) {
		d, err := parseDate(v)
		if err != nil {
			return time.Time{}, false, true, err
		}
		return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, platform), true, true, nil
	}
	loc, zoneOK := platform, true
	if strings.HasSuffix(v, "Z") || strings.HasSuffix(v, "z") {
		loc, v = time.UTC, v[:len(v)-1]
	} else if tzid := p.Param("TZID"); tzid != "" {
		if l, ok := resolveZone(tzid); ok {
			loc = l
		} else {
			zoneOK = false
		}
	}
	if len(v) != 15 || v[8] != 'T' {
		return time.Time{}, false, zoneOK, errBadTime
	}
	t, err = time.ParseInLocation("20060102T150405", v, loc)
	if err != nil {
		return time.Time{}, false, zoneOK, errBadTime
	}
	return t, false, zoneOK, nil
}

// parseDate parses YYYYMMDD into a UTC midnight (a civil date).
func parseDate(v string) (time.Time, error) {
	if len(v) != 8 {
		return time.Time{}, errBadTime
	}
	d, err := time.Parse("20060102", v)
	if err != nil {
		return time.Time{}, errBadTime
	}
	return d, nil
}

// duration is a parsed DURATION: nominal days (weeks folded in) plus an
// exact time part.
type duration struct {
	days int
	rest time.Duration
	neg  bool
}

// parseDuration parses an RFC 5545 duration ("P1W", "-PT15M", "P1DT2H").
func parseDuration(s string) (duration, error) {
	var d duration
	s = strings.TrimSpace(s)
	if s == "" {
		return d, errBadDuration
	}
	switch s[0] {
	case '-':
		d.neg, s = true, s[1:]
	case '+':
		s = s[1:]
	}
	if s == "" || (s[0] != 'P' && s[0] != 'p') {
		return d, errBadDuration
	}
	s = strings.ToUpper(s[1:])
	inTime, any := false, false
	for s != "" {
		if s[0] == 'T' {
			if inTime {
				return d, errBadDuration
			}
			inTime, s = true, s[1:]
			continue
		}
		i := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == 0 || i == len(s) || i > 9 {
			return d, errBadDuration
		}
		n, _ := strconv.Atoi(s[:i])
		unit := s[i]
		s = s[i+1:]
		any = true
		switch {
		case unit == 'W' && !inTime:
			d.days += 7 * n
		case unit == 'D' && !inTime:
			d.days += n
		case unit == 'H' && inTime:
			d.rest += time.Duration(n) * time.Hour
		case unit == 'M' && inTime:
			d.rest += time.Duration(n) * time.Minute
		case unit == 'S' && inTime:
			d.rest += time.Duration(n) * time.Second
		default:
			return d, errBadDuration
		}
	}
	if !any {
		return d, errBadDuration
	}
	return d, nil
}

// civilDays is the number of calendar days from a to b (by their dates in
// their own locations).
func civilDays(a, b time.Time) int {
	da := time.Date(a.Year(), a.Month(), a.Day(), 0, 0, 0, 0, time.UTC)
	db := time.Date(b.Year(), b.Month(), b.Day(), 0, 0, 0, 0, time.UTC)
	return int(db.Sub(da).Hours() / 24)
}
