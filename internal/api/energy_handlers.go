package api

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/policy"
	"smarthome/internal/statistics"
)

// Ranges of the energy statistics: what each covers and in which periods.
// Days and months follow the platform's time zone.
const (
	energyDay   = "day"   // today, per hour
	energyWeek  = "week"  // the last 7 days including today, per day
	energyMonth = "month" // the last 30 days including today, per day
	energyYear  = "year"  // the last 12 months including this one, per month
)

type energyPeriodView struct {
	Start time.Time `json:"start"`
	KWh   float64   `json:"kwh"`
}

type energyDeviceView struct {
	DeviceID string  `json:"device_id"`
	Name     string  `json:"name"`
	KWh      float64 `json:"kwh"`
}

// energyView is the answer of GET /energy/consumption: the consumption of
// every period of the range (periods without data count 0), its total and
// the consumption per device (highest first), all in kWh.
type energyView struct {
	Range   string             `json:"range"`
	Period  string             `json:"period"`
	From    time.Time          `json:"from"`
	To      time.Time          `json:"to"`
	Unit    string             `json:"unit"`
	KWh     float64            `json:"kwh"`
	Meters  int                `json:"meters"`
	Total   []energyPeriodView `json:"total"`
	Devices []energyDeviceView `json:"devices"`
}

// energyWindow returns the period, the start (a period boundary in loc) and
// the end of range at now; false for an unknown range.
func energyWindow(rng string, now time.Time, loc *time.Location) (period string, from, to time.Time, ok bool) {
	l := now.In(loc)
	today := time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, loc)
	switch rng {
	case energyDay:
		// Statistics hours are UTC hours: align to one (zones of 30/45 minutes).
		return statistics.PeriodHour, today.Truncate(time.Hour), now, true
	case energyWeek:
		return statistics.PeriodDay, today.AddDate(0, 0, -6), now, true
	case energyMonth:
		return statistics.PeriodDay, today.AddDate(0, 0, -29), now, true
	case energyYear:
		first := time.Date(l.Year(), l.Month(), 1, 0, 0, 0, 0, loc)
		return statistics.PeriodMonth, first.AddDate(0, -11, 0), now, true
	}
	return "", time.Time{}, time.Time{}, false
}

// energyBuckets lists the starts of the periods from from up to (not
// including) to.
func energyBuckets(period string, from, to time.Time) []time.Time {
	var out []time.Time
	for t := from; t.Before(to); {
		out = append(out, t)
		switch period {
		case statistics.PeriodHour:
			t = t.Add(time.Hour)
		case statistics.PeriodDay:
			t = t.AddDate(0, 0, 1)
		default:
			t = t.AddDate(0, 1, 0)
		}
	}
	return out
}

// energyConsumption sums the use of the energy counters (kWh, Wh, MWh) among
// visible, which holds only what the viewer may see: groups are left out
// (they repeat their members), so are capabilities without view level. A
// device with several counters contributes their sum. It cannot tell a
// whole-home meter from a sub-meter, so every counter is summed (Meters tells
// how many there are).
func energyConsumption(ctx context.Context, stats StatisticsReader, visible []devices.DeviceView, rng string, now time.Time, loc *time.Location) (energyView, bool, error) {
	period, from, to, ok := energyWindow(rng, now, loc)
	if !ok {
		return energyView{}, false, nil
	}
	buckets := energyBuckets(period, from, to)
	index := make(map[int64]int, len(buckets))
	for i, b := range buckets {
		index[b.Unix()] = i
	}
	total := make([]float64, len(buckets))
	out := energyView{Range: rng, Period: period, From: from.UTC(), To: to.UTC(), Unit: "kWh", Total: []energyPeriodView{}, Devices: []energyDeviceView{}}
	for _, d := range visible {
		if d.IsGroup {
			continue
		}
		var sum float64
		var seen bool
		for _, c := range d.Capabilities {
			kind, factor := devices.EnergyOf(c)
			if kind != devices.EnergyMeter || c.Level < policy.LevelView {
				continue
			}
			out.Meters++
			hours, err := stats.Hours(ctx, c.ID, from.UTC(), to.UTC())
			if err != nil {
				return energyView{}, true, err
			}
			for _, h := range statistics.Aggregate(hours, period, loc) {
				if h.Increase == nil {
					continue
				}
				i, ok := index[h.Start.Unix()]
				if !ok {
					continue
				}
				v := *h.Increase * factor
				total[i] += v
				sum += v
				seen = true
			}
		}
		if seen {
			out.Devices = append(out.Devices, energyDeviceView{DeviceID: d.ID, Name: d.Name, KWh: sum})
		}
	}
	for i, b := range buckets {
		out.Total = append(out.Total, energyPeriodView{Start: b.UTC(), KWh: total[i]})
		out.KWh += total[i]
	}
	sort.Slice(out.Devices, func(i, j int) bool {
		a, b := out.Devices[i], out.Devices[j]
		if a.KWh != b.KWh {
			return a.KWh > b.KWh
		}
		if an, bn := strings.ToLower(a.Name), strings.ToLower(b.Name); an != bn {
			return an < bn
		}
		return a.DeviceID < b.DeviceID
	})
	return out, true, nil
}

// energyConsumption answers the consumption of the electricity the
// viewer may see (range day, week, month or year; default week), computed
// from the long-term statistics of their energy counters.
func (s *server) energyConsumption(w http.ResponseWriter, r *http.Request) {
	if s.deps.Statistics == nil {
		notFound(w, r)
		return
	}
	rng := r.URL.Query().Get("range")
	if rng == "" {
		rng = energyWeek
	}
	list, ok := s.visibleDevices(w, r)
	if !ok {
		return
	}
	loc := time.Local
	if s.deps.CalendarLocation != nil {
		if l := s.deps.CalendarLocation(); l != nil { // nil: no time zone set
			loc = l
		}
	}
	view, known, err := energyConsumption(r.Context(), s.deps.Statistics, list, rng, time.Now(), loc)
	switch {
	case !known:
		invalidInput(w, "range must be day, week, month or year")
	case err != nil:
		internalError(w, r, err)
	default:
		writeJSON(w, http.StatusOK, view)
	}
}
