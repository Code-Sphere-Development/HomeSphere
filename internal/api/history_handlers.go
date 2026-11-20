package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/devices"
	"smarthome/internal/policy"
)

// History query limits.
const (
	historyDefaultRange = 24 * time.Hour
	historyMaxRange     = 31 * 24 * time.Hour
	// historyMaxPoints bounds the answer; a longer series is downsampled.
	historyMaxPoints = 10_000
)

type historyPointView struct {
	TS           time.Time       `json:"ts"`
	Availability string          `json:"availability"`
	Reported     json.RawMessage `json:"reported"`
}

// capabilityHistory answers the stored state changes of a capability
// (Level >= View, else 404 like a capability that does not exist), sorted by
// ts ascending. from and to are RFC 3339 (default: the last 24 hours, at
// most 31 days). More than 10 000 points are downsampled to the last value of
// each of 10 000 equally long time buckets ("downsampled": true). Groups have
// no history of their own (their state is derived): their list is empty.
func (s *server) capabilityHistory(w http.ResponseWriter, r *http.Request) {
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
	case lv < policy.LevelView || s.deps.History == nil:
		notFound(w, r)
		return
	}
	now := time.Now().UTC()
	from, to, msg := parseHistoryRange(r, now)
	if msg != "" {
		invalidInput(w, msg)
		return
	}
	res, err := s.deps.History.Query(ctx, id, from, to, historyMaxPoints)
	if err != nil {
		internalError(w, r, err)
		return
	}
	out := struct {
		From        time.Time          `json:"from"`
		To          time.Time          `json:"to"`
		Downsampled bool               `json:"downsampled"`
		Points      []historyPointView `json:"points"`
	}{From: from, To: to, Downsampled: res.Downsampled, Points: make([]historyPointView, 0, len(res.Points))}
	for _, p := range res.Points {
		out.Points = append(out.Points, historyPointView{TS: p.TS.UTC(), Availability: p.Availability, Reported: rawOrNull(p.Reported)})
	}
	writeJSON(w, http.StatusOK, out)
}

// parseHistoryRange reads from and to; a non-empty message is the reason
// for a 400.
func parseHistoryRange(r *http.Request, now time.Time) (from, to time.Time, msg string) {
	q := r.URL.Query()
	parse := func(name string) (time.Time, bool, string) {
		v := q.Get(name)
		if v == "" {
			return time.Time{}, false, ""
		}
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			return time.Time{}, false, name + " must be an RFC 3339 timestamp"
		}
		return t.UTC(), true, ""
	}
	var hasFrom, hasTo bool
	if from, hasFrom, msg = parse("from"); msg != "" {
		return
	}
	if to, hasTo, msg = parse("to"); msg != "" {
		return
	}
	switch {
	case !hasTo && !hasFrom:
		to = now
		from = to.Add(-historyDefaultRange)
	case !hasTo:
		to = now
	case !hasFrom:
		from = to.Add(-historyDefaultRange)
	}
	if to.Before(from) {
		return from, to, "to must not be before from"
	}
	if to.Sub(from) > historyMaxRange {
		return from, to, "the range must not exceed 31 days"
	}
	return from, to, ""
}
