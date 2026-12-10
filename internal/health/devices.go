// Package health watches devices and the platform (spec 7.12): it derives
// problems from device state, plugin status, resources and security
// signals every 30 s and on relevant events, publishes opened and resolved
// problems on the bus (events.KindHealth), keeps daily values for 30 days
// and exposes Prometheus metrics.
package health

import (
	"encoding/json"
	"slices"
	"time"

	"smarthome/internal/devices"
)

// Severities.
const (
	SeverityWarning = "warning"
	SeverityProblem = "problem"
)

// Overall states (StatusOf).
const (
	StatusOK      = "ok"
	StatusWarning = "warning"
	StatusProblem = "problem"
)

// Device problem kinds.
const (
	KindUnavailable  = "unavailable"
	KindUnresponsive = "unresponsive"
	KindStale        = "stale"
	KindBatteryLow   = "battery_low"
	KindSignalWeak   = "signal_weak"
	KindDeviceFault  = "device_fault"
)

// Device check thresholds.
const (
	unavailableAfter  = 2 * time.Minute
	unresponsiveFor   = 24 * time.Hour
	failureRateWindow = 7 * 24 * time.Hour
	defaultSensorKeep = 6 * time.Hour // stale threshold of sensors without their own
	batteryWarning    = 20.0          // % below which a battery is low
	batteryProblem    = 10.0
	signalWeakBelow   = 30.0  // linkquality
	rssiWeakBelow     = -80.0 // dBm (Matter Wi-Fi/Thread signal strength)
)

// Problem is one open health problem. Device problems carry CapabilityID,
// DeviceID, AreaID (of the device, "" without area) and PluginID (the
// capability's source); platform problems only PluginID where it applies.
// Since is when the problem started. Detail holds kind-specific values.
type Problem struct {
	Kind, Severity                           string
	CapabilityID, DeviceID, AreaID, PluginID string
	Since                                    time.Time
	Detail                                   map[string]any
}

// IsDevice reports whether p is a device problem (shown to non-admins for
// capabilities they can see).
func (p Problem) IsDevice() bool { return p.CapabilityID != "" }

// key identifies a problem across checks (for Since and opened/resolved
// events).
func (p Problem) key() string {
	k := p.Kind + "|" + p.CapabilityID + "|" + p.PluginID
	if u, ok := p.Detail["user_id"].(string); ok {
		k += "|" + u
	}
	if a, ok := p.Detail["app_id"].(string); ok {
		k += "|" + a
	}
	if s, ok := p.Detail["source_id"].(string); ok {
		k += "|" + s
	}
	return k
}

// SortProblems sorts problem before warning, then by Since (oldest
// first), then by kind, capability and plugin.
func SortProblems(ps []Problem) {
	rank := func(s string) int {
		if s == SeverityProblem {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(ps, func(a, b Problem) int {
		if d := rank(a.Severity) - rank(b.Severity); d != 0 {
			return d
		}
		if c := a.Since.Compare(b.Since); c != 0 {
			return c
		}
		if a.key() < b.key() {
			return -1
		}
		if a.key() > b.key() {
			return 1
		}
		return 0
	})
}

// StatusOf is the overall state: the most severe open problem.
func StatusOf(ps []Problem) string {
	status := StatusOK
	for _, p := range ps {
		if p.Severity == SeverityProblem {
			return StatusProblem
		}
		status = StatusWarning
	}
	return status
}

// InOfflineWindow reports whether t, taken in loc, lies in one of the
// windows. Days are 1 = Monday … 7 = Sunday; a window whose end is not
// after its start crosses midnight and belongs to its start day; the end
// is exclusive.
func InOfflineWindow(ws []devices.OfflineWindow, t time.Time, loc *time.Location) bool {
	t = t.In(loc)
	day := int(t.Weekday())
	if day == 0 {
		day = 7
	}
	prev := day - 1
	if prev == 0 {
		prev = 7
	}
	m := t.Hour()*60 + t.Minute()
	for _, w := range ws {
		from, ok1 := devices.ClockMinutes(w.From)
		to, ok2 := devices.ClockMinutes(w.To)
		if !ok1 || !ok2 {
			continue
		}
		if from < to {
			if slices.Contains(w.Days, day) && m >= from && m < to {
				return true
			}
			continue
		}
		if slices.Contains(w.Days, day) && m >= from || slices.Contains(w.Days, prev) && m < to {
			return true
		}
	}
	return false
}

// lastWindowEnd returns the latest end of an occurrence of one of the
// windows at or before t (in loc); ok is false if none ended within the
// last 8 days.
func lastWindowEnd(ws []devices.OfflineWindow, t time.Time, loc *time.Location) (time.Time, bool) {
	t = t.In(loc)
	var best time.Time
	for _, w := range ws {
		from, ok1 := devices.ClockMinutes(w.From)
		to, ok2 := devices.ClockMinutes(w.To)
		if !ok1 || !ok2 {
			continue
		}
		for back := 0; back <= 8; back++ {
			start := time.Date(t.Year(), t.Month(), t.Day()-back, 0, 0, 0, 0, loc)
			day := int(start.Weekday())
			if day == 0 {
				day = 7
			}
			if !slices.Contains(w.Days, day) {
				continue
			}
			end := time.Date(start.Year(), start.Month(), start.Day(), to/60, to%60, 0, 0, loc)
			if to <= from { // crosses midnight: ends the next day
				end = time.Date(start.Year(), start.Month(), start.Day()+1, to/60, to%60, 0, 0, loc)
			}
			if !end.After(t) && end.After(best) {
				best = end
			}
		}
	}
	return best, !best.IsZero()
}

// laterOf returns the later of a and b.
func laterOf(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// unconfirmedStats are the unconfirmed commands of one capability within
// failureRateWindow: count, the successfully sent commands (total), and the
// first one within unresponsiveFor (zero if none).
type unconfirmedStats struct {
	count, total int
	recent       time.Time
}

// deviceInput is what checkDevices works on.
type deviceInput struct {
	caps        []devices.CapHealth
	unconfirmed map[string]unconfirmedStats
	now         time.Time
	loc         *time.Location
	// unavailableSince is used when a capability's availability_since is
	// unknown (state from before it was tracked): when the check first saw
	// it unavailable.
	unavailableSince func(capID string) time.Time
}

// deviceResult holds the device problems and the counts for the metrics.
type deviceResult struct {
	problems []Problem
	// exempt: capabilities expected offline now (not counted as
	// unavailable in the available ratio).
	exempt map[string]bool
}

// checkDevices derives the device problems. Problems whose start is not
// known from the data (battery, signal) have a zero Since; the service
// fills it in from when it first saw them.
func checkDevices(in deviceInput) deviceResult {
	res := deviceResult{exempt: map[string]bool{}}
	lifesign := lifesigns(in.caps)
	for _, c := range in.caps {
		base := Problem{CapabilityID: c.CapabilityID, DeviceID: c.DeviceID, AreaID: c.AreaID, PluginID: c.PluginID}
		add := func(kind, severity string, since time.Time, detail map[string]any) {
			p := base
			p.Kind, p.Severity, p.Since, p.Detail = kind, severity, since, detail
			res.problems = append(res.problems, p)
		}
		exempt := c.ExpectedOffline
		// windowEnd: the end of the last offline window; grace periods
		// (unavailable, stale) start no earlier, so a device off during
		// its window is not reported the moment the window ends.
		var windowEnd time.Time
		if !exempt && len(c.OfflineWindows) > 2 {
			if ws, err := devices.ParseOfflineWindows(c.OfflineWindows); err == nil {
				exempt = InOfflineWindow(ws, in.now, in.loc)
				windowEnd, _ = lastWindowEnd(ws, in.now, in.loc)
			}
		}
		if exempt {
			res.exempt[c.CapabilityID] = true
		}
		var rep map[string]any
		if len(c.Reported) > 0 {
			_ = json.Unmarshal(c.Reported, &rep)
		}

		if !exempt {
			if c.Availability == devices.AvailUnavailable {
				since := in.unavailableSince(c.CapabilityID)
				if c.AvailabilitySince != nil {
					since = *c.AvailabilitySince
				}
				since = laterOf(since, windowEnd)
				if !in.now.Before(since.Add(unavailableAfter)) {
					detail := map[string]any{}
					if c.Reason != "" {
						detail["reason"] = c.Reason
					}
					add(KindUnavailable, SeverityProblem, since, detail)
				}
			}
			if u, ok := in.unconfirmed[c.CapabilityID]; ok && !u.recent.IsZero() {
				add(KindUnresponsive, SeverityWarning, u.recent, map[string]any{"failure_rate": failureRate(u)})
			}
			if threshold, ok := staleThreshold(c); ok && c.Availability != devices.AvailUnavailable && c.LastSeenAt != nil {
				// A plugin may declare a value "report_on_change" (OS, totals):
				// it is silent by design, so it counts as alive while the
				// same plugin keeps reporting other values of the same
				// device. All other values keep their own last_seen_at.
				seen, detail := *c.LastSeenAt, map[string]any{"stale_after_seconds": int64(threshold / time.Second)}
				if onChange(c) && (c.StaleAfter == nil || *c.StaleAfter <= 0) {
					if d, ok := lifesign[c.DeviceID+"|"+c.PluginID]; ok {
						detail["device_last_seen_at"] = d
						if d.After(seen) {
							seen = d
						}
					}
				}
				if limit := laterOf(seen, windowEnd).Add(threshold); in.now.After(limit) {
					detail["last_seen_at"] = *c.LastSeenAt
					add(KindStale, SeverityWarning, limit, detail)
				}
			}
		}
		// Battery and signal only from current values of devices that
		// should be reachable now.
		if exempt || c.Availability != devices.AvailAvailable {
			continue
		}
		if c.Type == devices.CapSensor && c.DisplayType == "battery" {
			v, ok := number(rep["value"])
			// The device itself may say the battery needs replacing (Matter
			// BatReplacementNeeded), whatever the percentage.
			replace, _ := rep["replace"].(bool)
			if ok && v < batteryWarning || replace {
				severity := SeverityWarning
				if ok && v < batteryProblem {
					severity = SeverityProblem
				}
				details := map[string]any{"replace": replace}
				if ok {
					details["battery"] = v
				}
				add(KindBatteryLow, severity, time.Time{}, details)
			}
		}
		// A smoke or CO detector reporting a fault or its end of service
		// no longer protects: a problem, not a warning.
		if c.Type == devices.CapBinarySensor && (c.DisplayType == "smoke" || c.DisplayType == "co") {
			fault, _ := rep["fault"].(bool)
			expired, _ := rep["end_of_service"].(bool)
			if fault || expired {
				add(KindDeviceFault, SeverityProblem, time.Time{}, map[string]any{"fault": fault, "end_of_service": expired})
			}
		}
		if lq, ok := linkQuality(c, rep); ok && lq < signalWeakBelow {
			add(KindSignalWeak, SeverityWarning, time.Time{}, map[string]any{"linkquality": lq})
		}
		if v, ok := rssi(c, rep); ok && v < rssiWeakBelow {
			add(KindSignalWeak, SeverityWarning, time.Time{}, map[string]any{"rssi": v})
		}
	}
	return res
}

// failureRate is unconfirmed / all commands of the window, at most 1
// (commands sent through a group are audited on the group, so a member's
// own count can be lower than its misses).
func failureRate(u unconfirmedStats) float64 {
	total := max(u.total, u.count)
	if total == 0 {
		return 0
	}
	return float64(u.count) / float64(total)
}

// onChange reports whether the plugin declared the capability as one that
// is only reported when it changes (attribute report_on_change). Only
// plain sensors qualify, never a security relevant type.
func onChange(c devices.CapHealth) bool {
	if c.Type != devices.CapSensor || len(c.Attributes) == 0 {
		return false
	}
	var attrs map[string]any
	if json.Unmarshal(c.Attributes, &attrs) != nil {
		return false
	}
	v, _ := attrs["report_on_change"].(bool)
	return v
}

// lifesigns is, per device and source plugin, the latest last_seen_at of
// an available capability that is not report_on_change: the proof that
// this plugin still reports for this device.
func lifesigns(caps []devices.CapHealth) map[string]time.Time {
	m := make(map[string]time.Time)
	for _, c := range caps {
		if c.LastSeenAt == nil || c.Availability != devices.AvailAvailable || onChange(c) {
			continue
		}
		k := c.DeviceID + "|" + c.PluginID
		if c.LastSeenAt.After(m[k]) {
			m[k] = *c.LastSeenAt
		}
	}
	return m
}

// staleThreshold is the capability's own threshold, else the default of its
// type (sensors only).
func staleThreshold(c devices.CapHealth) (time.Duration, bool) {
	if c.StaleAfter != nil && *c.StaleAfter > 0 {
		return *c.StaleAfter, true
	}
	if c.Type == devices.CapSensor {
		return defaultSensorKeep, true
	}
	return 0, false
}

// linkQuality is the radio link quality the plugin delivers, if any: in the
// reported state or the attributes ("linkquality"), or the value of a
// sensor whose key is linkquality.
func linkQuality(c devices.CapHealth, rep map[string]any) (float64, bool) {
	if v, ok := number(rep["linkquality"]); ok {
		return v, true
	}
	if len(c.Attributes) > 0 {
		var attrs map[string]any
		if json.Unmarshal(c.Attributes, &attrs) == nil {
			if v, ok := number(attrs["linkquality"]); ok {
				return v, true
			}
		}
	}
	if c.Type == devices.CapSensor && c.Key == "linkquality" {
		return number(rep["value"])
	}
	return 0, false
}

// rssi is the value of a signal strength sensor (unit dBm).
func rssi(c devices.CapHealth, rep map[string]any) (float64, bool) {
	if c.Type != devices.CapSensor || len(c.Attributes) == 0 {
		return 0, false
	}
	var attrs map[string]any
	if json.Unmarshal(c.Attributes, &attrs) != nil || attrs["unit"] != "dBm" {
		return 0, false
	}
	return number(rep["value"])
}

func number(v any) (float64, bool) {
	f, ok := v.(float64)
	return f, ok
}
