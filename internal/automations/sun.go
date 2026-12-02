package automations

import (
	"time"

	"smarthome/internal/solar"
)

// SunTimes returns sunrise and sunset of the calendar day date as seen in
// loc (see solar.SunTimes); ok is false on days without a sunrise or
// without a sunset (polar day and night).
func SunTimes(date time.Time, lat, lon float64, loc *time.Location) (sunrise, sunset time.Time, ok bool) {
	return solar.SunTimes(date, lat, lon, loc)
}
