package api

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/history"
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
	energyMTD   = "mtd"   // this calendar month so far, per day (for the cost card)
)

// SettingEnergyPrice is the electricity price in ct/kWh (0: none set).
// Costs are the consumption times the current price: there is no history of prices.
const SettingEnergyPrice = "energy.price_ct_per_kwh"

// energyTopView is one of the biggest consumers of a period.
type energyTopView struct {
	DeviceID string  `json:"device_id"`
	Name     string  `json:"name"`
	KWh      float64 `json:"kwh"`
}

type energyPeriodView struct {
	Start time.Time `json:"start"`
	KWh   float64   `json:"kwh"`
	// Top are the (up to three) biggest consumers of the period, highest first.
	Top []energyTopView `json:"top,omitempty"`
}

// energyCompare compares the range so far with the same stretch of the
// range before it (yesterday up to the same hour, the 7 days before up to
// the same weekday and hour, ...). Only finished hours count, on both sides.
type energyCompare struct {
	KWh     float64 `json:"kwh"`
	PrevKWh float64 `json:"prev_kwh"`
	// HasPrev tells whether the earlier stretch has any data: without it
	// there is nothing to compare with (not "0 %").
	HasPrev bool `json:"has_prev"`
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
	Range  string             `json:"range"`
	Period string             `json:"period"`
	From   time.Time          `json:"from"`
	To     time.Time          `json:"to"`
	Unit   string             `json:"unit"`
	KWh    float64            `json:"kwh"`
	Meters int                `json:"meters"`
	Total  []energyPeriodView `json:"total"`
	// PrevTotal are the periods of the range before, aligned with Total (the
	// same index is the same hour, day or month one range earlier); empty
	// for ranges without a predecessor (mtd).
	PrevTotal []energyPeriodView `json:"prev_total"`
	Compare   *energyCompare     `json:"compare,omitempty"`
	Devices   []energyDeviceView `json:"devices"`
	// PricePerKWh is the electricity price in ct/kWh; null when none is set.
	// Everyone who sees the consumption sees it (only admins change it).
	PricePerKWh *float64 `json:"price_ct_per_kwh"`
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
	case energyMTD:
		return statistics.PeriodDay, time.Date(l.Year(), l.Month(), 1, 0, 0, 0, 0, loc), now, true
	}
	return "", time.Time{}, time.Time{}, false
}

// energyShift moves t one range back (a day, 7 days, 30 days, a year), in
// calendar terms of loc; false for ranges without a predecessor.
func energyShift(rng string, t time.Time, loc *time.Location) (time.Time, bool) {
	l := t.In(loc)
	switch rng {
	case energyDay:
		return l.AddDate(0, 0, -1), true
	case energyWeek:
		return l.AddDate(0, 0, -7), true
	case energyMonth:
		return l.AddDate(0, 0, -30), true
	case energyYear:
		return l.AddDate(-1, 0, 0), true
	}
	return t, false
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

// periodicRank orders the counters that restart at the turn of a period
// ("Energie heute", "Energie (Monat)"), judged by key and name: the shortest
// period first; 0 for a counter that does not restart (a total).
func periodicRank(c devices.CapabilityView) int {
	s := strings.ToLower(c.Key + " " + c.Name)
	for i, group := range [][]string{{"hour", "stunde"}, {"today", "heute", "daily", "täglich", "yesterday", "gestern"}, {"week", "woche"}, {"month", "monat"}, {"year", "jahr"}} {
		for _, h := range group {
			if strings.Contains(s, h) {
				return i + 1
			}
		}
	}
	return 0
}

// deviceMeters picks the energy counters of a device that are summed. A
// device often reports the same energy as several counters ("Energie",
// "Energie heute", "Energie (Monat)"): adding them would count it twice. The
// counters that do not restart (the totals) are all used, as before; a
// device with only restarting counters contributes the one with the
// shortest period.
func deviceMeters(d devices.DeviceView) []devices.CapabilityView {
	var totals, periodic []devices.CapabilityView
	for _, c := range d.Capabilities {
		if kind, _ := devices.EnergyOf(c); kind != devices.EnergyMeter || c.Level < policy.LevelView {
			continue
		}
		if periodicRank(c) == 0 {
			totals = append(totals, c)
		} else {
			periodic = append(periodic, c)
		}
	}
	if len(totals) > 0 || len(periodic) == 0 {
		return totals
	}
	best := periodic[0]
	for _, c := range periodic[1:] {
		if r, br := periodicRank(c), periodicRank(best); r < br || (r == br && c.Key < best.Key) {
			best = c
		}
	}
	return []devices.CapabilityView{best}
}

// energyConsumption sums the use of the energy counters (kWh, Wh, MWh) among
// visible, which holds only what the viewer may see: groups are left out
// (they repeat their members), so are capabilities without view level. A
// device contributes its counters without double counting (deviceMeters).
// It cannot tell a whole-home meter from a sub-meter, so every device is
// summed (Meters tells how many counters there are). Next to the range it
// reads the range before it (a day, 7 days, ... earlier) for the comparison.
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
	// The previous range, bucket by bucket one range earlier.
	_, hasShift := energyShift(rng, now, loc)
	prevIndex := map[int64]int{}
	var prevFrom, prevTo time.Time
	if hasShift {
		prevFrom, _ = energyShift(rng, from, loc)
		prevTo, _ = energyShift(rng, to, loc)
		for i, b := range buckets {
			sb, _ := energyShift(rng, b, loc)
			prevIndex[sb.Unix()] = i
		}
	}
	// Hours still being compiled are missing: both sides stop at the same finished hour.
	cutoff := now.Add(-statistics.Interval).Truncate(time.Hour)
	prevCutoff, _ := energyShift(rng, cutoff, loc)

	total := make([]float64, len(buckets))
	prevTotal := make([]float64, len(buckets))
	perDev := make([]map[int]float64, len(buckets)) // bucket → device index → kWh
	devs := []energyDeviceView{}
	cmp := energyCompare{}
	out := energyView{Range: rng, Period: period, From: from.UTC(), To: to.UTC(), Unit: "kWh", Total: []energyPeriodView{}, PrevTotal: []energyPeriodView{}, Devices: []energyDeviceView{}}
	for _, d := range visible {
		if d.IsGroup {
			continue
		}
		var sum float64
		var seen bool
		di := len(devs)
		for _, c := range deviceMeters(d) {
			_, factor := devices.EnergyOf(c)
			out.Meters++
			hours, err := stats.Hours(ctx, c.ID, from.UTC(), to.UTC())
			if err != nil {
				return energyView{}, true, err
			}
			for _, h := range hours {
				if h.Increase != nil && h.Start.Before(cutoff) {
					cmp.KWh += *h.Increase * factor
				}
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
				if perDev[i] == nil {
					perDev[i] = map[int]float64{}
				}
				perDev[i][di] += v
			}
			if !hasShift {
				continue
			}
			prev, err := stats.Hours(ctx, c.ID, prevFrom.UTC(), prevTo.UTC())
			if err != nil {
				return energyView{}, true, err
			}
			for _, h := range prev {
				if h.Increase != nil && h.Start.Before(prevCutoff) {
					cmp.PrevKWh += *h.Increase * factor
					cmp.HasPrev = true
				}
			}
			for _, h := range statistics.Aggregate(prev, period, loc) {
				if h.Increase == nil {
					continue
				}
				if i, ok := prevIndex[h.Start.Unix()]; ok {
					prevTotal[i] += *h.Increase * factor
				}
			}
		}
		if seen {
			devs = append(devs, energyDeviceView{DeviceID: d.ID, Name: d.Name, KWh: sum})
		}
	}
	type kv struct {
		i int
		v float64
	}
	for i, b := range buckets {
		p := energyPeriodView{Start: b.UTC(), KWh: total[i]}
		var ranked []kv
		for di, v := range perDev[i] {
			if di < len(devs) && v > 0 {
				ranked = append(ranked, kv{di, v})
			}
		}
		sort.Slice(ranked, func(a, b int) bool {
			if ranked[a].v != ranked[b].v {
				return ranked[a].v > ranked[b].v
			}
			return devs[ranked[a].i].DeviceID < devs[ranked[b].i].DeviceID
		})
		for _, r := range ranked[:min(3, len(ranked))] {
			p.Top = append(p.Top, energyTopView{DeviceID: devs[r.i].DeviceID, Name: devs[r.i].Name, KWh: r.v})
		}
		out.Total = append(out.Total, p)
		out.KWh += total[i]
		if hasShift {
			out.PrevTotal = append(out.PrevTotal, energyPeriodView{Start: b.UTC(), KWh: prevTotal[i]})
		}
	}
	if hasShift {
		out.Compare = &cmp
	}
	out.Devices = devs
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
		invalidInput(w, "range must be day, week, month, year or mtd")
	case err != nil:
		internalError(w, r, err)
	default:
		view.PricePerKWh = s.energyPrice(r.Context())
		writeJSON(w, http.StatusOK, view)
	}
}

// energyPrice is the configured price in ct/kWh, nil when there is none (0 or unreadable).
func (s *server) energyPrice(ctx context.Context) *float64 {
	if s.deps.Settings == nil {
		return nil
	}
	var v float64
	if err := s.deps.Settings.GetJSON(ctx, SettingEnergyPrice, &v); err != nil || v <= 0 {
		return nil
	}
	return &v
}

// validEnergyPrice accepts 0 (no price) up to 10 000 ct/kWh.
func validEnergyPrice(v any) error {
	if x, ok := v.(float64); !ok || math.IsNaN(x) || x < 0 || x > 10000 {
		return errors.New("must be between 0 and 10000")
	}
	return nil
}

// Power trend of the current-power card: the summed power of the devices
// the viewer sees, sampled in steps over the last hour.
const (
	powerTrendStep   = 5 * time.Minute
	powerTrendWindow = time.Hour
	// A reading older than this before the window still counts for its start.
	powerTrendLookback = 12 * time.Hour
)

type powerTrendPoint struct {
	TS    time.Time `json:"ts"`
	Watts float64   `json:"watts"`
}

type powerTrendView struct {
	Points []powerTrendPoint `json:"points"`
	// Peak is the highest sampled power of the window (0 without data).
	Peak float64 `json:"peak"`
}

// powerTrend samples the summed power at the end of every step of the last
// window from the state history of the power sensors among visible (one
// read per sensor, not per sample); sensors that were unavailable or had no
// reading yet count for nothing.
func powerTrend(ctx context.Context, hist HistoryReader, visible []devices.DeviceView, now time.Time) (powerTrendView, error) {
	steps := int(powerTrendWindow / powerTrendStep)
	end := now.Truncate(powerTrendStep).Add(powerTrendStep)
	start := end.Add(-time.Duration(steps) * powerTrendStep)
	sums := make([]float64, steps)
	for _, d := range visible {
		if d.IsGroup {
			continue
		}
		for _, c := range d.Capabilities {
			kind, factor := devices.EnergyOf(c)
			if kind != devices.EnergyPower || c.Level < policy.LevelView {
				continue
			}
			res, err := hist.Query(ctx, c.ID, start.Add(-powerTrendLookback), now, 2000)
			if err != nil {
				return powerTrendView{}, err
			}
			var pi int
			var cur float64
			for i := 0; i < steps; i++ {
				at := start.Add(time.Duration(i+1) * powerTrendStep)
				if at.After(now) {
					at = now
				}
				for pi < len(res.Points) && !res.Points[pi].TS.After(at) {
					cur = pointWatts(res.Points[pi], factor)
					pi++
				}
				sums[i] += cur
			}
		}
	}
	out := powerTrendView{Points: []powerTrendPoint{}}
	for i, v := range sums {
		at := start.Add(time.Duration(i+1) * powerTrendStep)
		if at.After(now) {
			at = now
		}
		out.Points = append(out.Points, powerTrendPoint{TS: at.UTC(), Watts: v})
		out.Peak = max(out.Peak, v)
	}
	return out, nil
}

// pointWatts is the power of a stored reading in W; 0 when unavailable or without a number.
func pointWatts(p history.Point, factor float64) float64 {
	if p.Availability == "unavailable" || len(p.Reported) == 0 {
		return 0
	}
	var r struct {
		Value *float64 `json:"value"`
	}
	if json.Unmarshal(p.Reported, &r) != nil || r.Value == nil {
		return 0
	}
	return *r.Value * factor
}

// energyPowerTrend answers GET /energy/power-trend.
func (s *server) energyPowerTrend(w http.ResponseWriter, r *http.Request) {
	if s.deps.History == nil {
		notFound(w, r)
		return
	}
	list, ok := s.visibleDevices(w, r)
	if !ok {
		return
	}
	view, err := powerTrend(r.Context(), s.deps.History, list, time.Now())
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}
