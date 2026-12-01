package devices

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

// OfflineWindow is a weekly time window in which a capability is expected
// to be offline (capabilities.offline_windows). Days are 1 = Monday … 7 =
// Sunday; From and To are "HH:MM" in the server's time zone. A window with
// To ≤ From crosses midnight and belongs to its start day.
type OfflineWindow struct {
	Days []int  `json:"days"`
	From string `json:"from"`
	To   string `json:"to"`
}

// ParseOfflineWindows decodes and validates offline windows: a JSON array of
// objects with non-empty days (1–7) and from/to "HH:MM" (00:00–23:59);
// unknown fields are rejected. Errors wrap ErrInvalid.
func ParseOfflineWindows(raw json.RawMessage) ([]OfflineWindow, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, nil
	}
	errShape := fmt.Errorf("%w: offline_windows must be an array of {days, from, to}", ErrInvalid)
	if trimmed[0] != '[' { // also null
		return nil, errShape
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	var ws []OfflineWindow
	if err := dec.Decode(&ws); err != nil {
		return nil, errShape
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) { // trailing data
		return nil, errShape
	}
	for i, w := range ws {
		if len(w.Days) == 0 {
			return nil, fmt.Errorf("%w: offline_windows[%d]: days required", ErrInvalid, i)
		}
		for _, d := range w.Days {
			if d < 1 || d > 7 {
				return nil, fmt.Errorf("%w: offline_windows[%d]: day %d not in 1..7", ErrInvalid, i, d)
			}
		}
		if _, ok := ClockMinutes(w.From); !ok {
			return nil, fmt.Errorf("%w: offline_windows[%d]: from must be HH:MM", ErrInvalid, i)
		}
		if _, ok := ClockMinutes(w.To); !ok {
			return nil, fmt.Errorf("%w: offline_windows[%d]: to must be HH:MM", ErrInvalid, i)
		}
	}
	return ws, nil
}

// ClockMinutes parses "HH:MM" (00:00–23:59, two digits each) into minutes
// after midnight.
func ClockMinutes(s string) (int, bool) {
	if len(s) != 5 || s[2] != ':' {
		return 0, false
	}
	digit := func(b byte) (int, bool) { return int(b - '0'), b >= '0' && b <= '9' }
	h1, ok1 := digit(s[0])
	h2, ok2 := digit(s[1])
	m1, ok3 := digit(s[3])
	m2, ok4 := digit(s[4])
	if !ok1 || !ok2 || !ok3 || !ok4 {
		return 0, false
	}
	h, m := h1*10+h2, m1*10+m2
	if h > 23 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

// CapHealth is what the health checks need of one (non-group) capability:
// settings, state and where it comes from. PluginID is the first source
// plugin ("" without one); AreaID is the device's area.
type CapHealth struct {
	CapabilityID, DeviceID, AreaID, PluginID, Key string
	Type                                          CapType
	DisplayType                                   DisplayType
	ConfirmsState, ExpectedOffline                bool
	OfflineWindows                                json.RawMessage
	StaleAfter                                    *time.Duration
	Attributes                                    json.RawMessage
	Availability                                  Availability
	AvailabilitySince, LastSeenAt                 *time.Time
	Reported                                      json.RawMessage
	// Reason is the availability reason of an unavailable capability.
	Reason string
}

// HealthSnapshot returns every non-group capability with its state, in one
// read-only query (no transaction, so no write lock), sorted by ID. Group
// capabilities are left out: their state is derived from their members.
func (r *Registry) HealthSnapshot(ctx context.Context) ([]CapHealth, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+capCols+`, COALESCE(d.area_id, ''), d.category,
		COALESCE((SELECT MIN(cs.plugin_id) FROM capability_sources cs WHERE cs.capability_id = c.id), ''),
		COALESCE(s.availability, 'unknown'), s.availability_since, s.last_seen_at, s.reported, s.availability_reason
		FROM capabilities c JOIN devices d ON d.id = c.device_id
		LEFT JOIN capability_state s ON s.capability_id = c.id
		WHERE d.is_group = 0 AND d.disabled = 0 ORDER BY c.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CapHealth
	for rows.Next() {
		var (
			h                        CapHealth
			category, avail          string
			since, seen, rep, reason sql.NullString
		)
		c, err := scanCapability(rows, &h.AreaID, &category, &h.PluginID, &avail, &since, &seen, &rep, &reason)
		if err != nil {
			return nil, err
		}
		if c.Disabled {
			continue // disabled capabilities raise no health problems
		}
		h.CapabilityID, h.DeviceID, h.Key, h.Type = c.ID, c.DeviceID, c.Key, c.Type
		h.DisplayType = EffectiveDisplayType(c, category)
		h.ConfirmsState, h.ExpectedOffline = c.ConfirmsState, c.ExpectedOffline
		h.OfflineWindows, h.StaleAfter, h.Attributes = c.OfflineWindows, c.StaleAfter, c.Attributes
		h.Availability = Availability(avail)
		if h.AvailabilitySince, err = parseTime(since); err != nil {
			return nil, err
		}
		if h.LastSeenAt, err = parseTime(seen); err != nil {
			return nil, err
		}
		h.Reason = reason.String
		if rep.Valid {
			h.Reported = json.RawMessage(rep.String)
		}
		out = append(out, h)
	}
	return out, rows.Err()
}
