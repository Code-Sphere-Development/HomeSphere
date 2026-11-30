package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/devices"
	"smarthome/internal/policy"
	"smarthome/internal/statistics"
)

// StatisticsReader is what the API uses of *statistics.Service.
type StatisticsReader interface {
	Hours(ctx context.Context, capID string, from, to time.Time) ([]statistics.Hour, error)
}

// statisticsMaxRange bounds a statistics query (a little over a year of months).
const statisticsMaxRange = 400 * 24 * time.Hour

type statisticsView struct {
	Start          time.Time `json:"start"`
	Min            *float64  `json:"min"`
	Max            *float64  `json:"max"`
	Mean           *float64  `json:"mean"`
	Increase       *float64  `json:"increase"`
	CoveredSeconds float64   `json:"covered_seconds"`
	OnSeconds      *float64  `json:"on_seconds"`
	OnCount        *int      `json:"on_count"`
}

// capabilityStatistics answers the long-term statistics of a capability
// (Level >= View, else 404): period hour, day or month (days and months in
// the platform's time zone), from/to RFC 3339 (default: the last 24 hours),
// at most 400 days. Periods without data are left out.
func (s *server) capabilityStatistics(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := chi.URLParam(r, "id")
	lv, err := s.deps.Devices.CapabilityLevel(ctx, ActorFrom(ctx), id)
	switch {
	case errors.Is(err, devices.ErrNotFound):
		notFound(w, r)
		return
	case err != nil:
		internalError(w, r, err)
		return
	case lv < policy.LevelView || s.deps.Statistics == nil:
		notFound(w, r)
		return
	}
	period := r.URL.Query().Get("period")
	if period == "" {
		period = statistics.PeriodHour
	}
	if period != statistics.PeriodHour && period != statistics.PeriodDay && period != statistics.PeriodMonth {
		invalidInput(w, "period must be hour, day or month")
		return
	}
	now := time.Now().UTC()
	from, to, msg := parseStatisticsRange(r, now)
	if msg != "" {
		invalidInput(w, msg)
		return
	}
	hours, err := s.deps.Statistics.Hours(ctx, id, from, to)
	if err != nil {
		internalError(w, r, err)
		return
	}
	loc := time.Local
	if s.deps.CalendarLocation != nil {
		if l := s.deps.CalendarLocation(); l != nil { // nil: no time zone set
			loc = l
		}
	}
	out := []statisticsView{}
	for _, h := range statistics.Aggregate(hours, period, loc) {
		out = append(out, statisticsView{Start: h.Start, Min: h.Min, Max: h.Max, Mean: h.Mean, Increase: h.Increase, CoveredSeconds: h.CoveredSeconds,
			OnSeconds: h.OnSeconds, OnCount: h.OnCount})
	}
	writeJSON(w, http.StatusOK, map[string]any{"period": period, "from": from, "to": to, "statistics": out})
}

// parseStatisticsRange is parseHistoryRange with the longer statistics limit.
func parseStatisticsRange(r *http.Request, now time.Time) (from, to time.Time, msg string) {
	q := r.URL.Query()
	get := func(name string, def time.Time) (time.Time, string) {
		v := q.Get(name)
		if v == "" {
			return def, ""
		}
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			return time.Time{}, name + " must be an RFC 3339 timestamp"
		}
		return t.UTC(), ""
	}
	if to, msg = get("to", now); msg != "" {
		return
	}
	if from, msg = get("from", to.Add(-historyDefaultRange)); msg != "" {
		return
	}
	if to.Before(from) {
		return from, to, "to must not be before from"
	}
	if to.Sub(from) > statisticsMaxRange {
		return from, to, "the range must not exceed 400 days"
	}
	return from, to, ""
}
