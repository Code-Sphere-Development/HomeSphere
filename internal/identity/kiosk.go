package identity

import "time"

// Bounds of the kiosk idle time (minutes) a client can choose.
const (
	MinKioskIdleMinutes = 1
	MaxKioskIdleMinutes = 120
)

// KioskDim is the daily window in which a kiosk client dims its screen:
// From (inclusive) to To (exclusive), "HH:MM" in the client's local time.
// The window may cross midnight. The zero value means no dimming.
type KioskDim struct {
	From, To string
}

// IsZero reports whether no window is set.
func (d KioskDim) IsZero() bool { return d.From == "" && d.To == "" }

// Valid reports whether d is empty, or two different HH:MM times.
func (d KioskDim) Valid() bool {
	if d.IsZero() {
		return true
	}
	return validClock(d.From) && validClock(d.To) && d.From != d.To
}

func validClock(s string) bool {
	if len(s) != 5 { // time.Parse would also accept "9:05"-style input
		return false
	}
	_, err := time.Parse("15:04", s)
	return err == nil
}
