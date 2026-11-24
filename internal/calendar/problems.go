package calendar

import (
	"context"
	"log/slog"
	"time"

	"smarthome/internal/health"
)

// KindSyncFailed is the health problem of a source whose last sync failed
// while its last success is older than SyncFailedIntervals intervals (or
// there never was one). It is a platform problem: only administrators see
// it, and it names the source by ID and the error class only.
const KindSyncFailed = "calendar_sync_failed"

// SyncFailedIntervals is how many sync intervals may pass without success.
const SyncFailedIntervals = 3

// Problems implements health.ProblemSource: one calendar_sync_failed per
// source concerned, with detail source_id and error (the class).
func (s *Service) Problems(ctx context.Context) []health.Problem {
	srcs, err := s.st.ListSources(ctx)
	if err != nil {
		slog.Error("calendar: health problems: list sources", "err", err)
		return nil
	}
	now := s.clock.Now()
	var out []health.Problem
	for _, src := range srcs {
		if src.LastError == "" {
			continue
		}
		limit := time.Duration(SyncFailedIntervals*src.IntervalMin) * time.Minute
		if src.LastSyncAt != nil && now.Sub(*src.LastSyncAt) <= limit {
			continue
		}
		out = append(out, health.Problem{Kind: KindSyncFailed, Severity: health.SeverityProblem,
			Detail: map[string]any{"source_id": src.ID, "error": src.LastError}})
	}
	return out
}
