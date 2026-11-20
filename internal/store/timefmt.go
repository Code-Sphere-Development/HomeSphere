package store

import "time"

// TimeLayout is the layout of every timestamp stored as text: UTC with a
// fixed nine-digit fraction, so that text order (ORDER BY, <, >) equals time
// order. time.RFC3339Nano drops trailing zeros and does not have this
// property ("…36.7248Z" sorts after "…36.724815Z").
const TimeLayout = "2006-01-02T15:04:05.000000000Z"

// FormatTime formats t for storage (see TimeLayout).
func FormatTime(t time.Time) string { return t.UTC().Format(TimeLayout) }

// ParseTime parses a stored timestamp. It also accepts the older
// variable-width RFC 3339 form.
func ParseTime(s string) (time.Time, error) { return time.Parse(time.RFC3339Nano, s) }
