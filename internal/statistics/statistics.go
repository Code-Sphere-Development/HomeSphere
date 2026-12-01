// Package statistics keeps long-term statistics of capabilities, like Home
// Assistant's: per capability and hour (UTC) the minimum, maximum and
// time-weighted mean of a numeric value ("value") and the on-time and
// number of switch-ons of an on/off value ("on"). A compiler condenses
// every finished hour of the state history (internal/history), which is
// kept only for days, into statistics_hourly, kept for RetentionDays.
// Periods without availability count for nothing.
package statistics

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"sort"
	"time"

	"smarthome/internal/store"
)

const (
	// RetentionDays is how long hourly statistics are kept.
	RetentionDays = 730
	// Interval is how often the compiler looks for finished hours.
	Interval = 10 * time.Minute
)

// Hour is one hour of statistics of a capability. Min, Max and Mean are
// nil without a numeric value in that hour; OnSeconds and OnCount nil
// without an on/off value.
type Hour struct {
	Start          time.Time
	Min, Max, Mean *float64
	// Increase is the sum of the rises of the numeric value; a drop counts
	// as a reset (the new value is the rise). For counters: the use.
	Increase       *float64
	CoveredSeconds float64
	OnSeconds      *float64
	OnCount        *int
}

// Service compiles and reads statistics.
type Service struct {
	db         *store.DB
	now        func() time.Time
	log        *slog.Logger
	startDelay time.Duration
}

// DefaultStartDelay is how long Run waits before its first compile: right
// after a core start plugin ingest and the catch-up on the backlog (one write
// transaction per hour) compete for the single SQLite write lock.
const DefaultStartDelay = 60 * time.Second

// New returns the service.
func New(db *store.DB, log *slog.Logger) *Service {
	return &Service{db: db, now: time.Now, log: log, startDelay: DefaultStartDelay}
}

// SetStartDelay changes the wait of Run before its first compile (default
// DefaultStartDelay; 0 or less: none). Call it before Run.
func (s *Service) SetStartDelay(d time.Duration) { s.startDelay = d }

// Run compiles finished hours StartDelay after the start and then every
// Interval until ctx ends, and drops statistics older than RetentionDays.
func (s *Service) Run(ctx context.Context) {
	if d := s.firstDelay(ctx); d > 0 {
		t := time.NewTimer(d)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
	for {
		if err := s.Compile(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("statistics: compile", "err", err)
		}
		if err := s.Prune(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("statistics: prune", "err", err)
		} else if err == nil {
			s.recordRun(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(Interval):
		}
	}
}

// overdueStartDelay is the first run's wait when the last complete one is
// more than two Intervals ago: frequent restarts (a crash loop) must not keep
// the statistics from running.
const overdueStartDelay = 10 * time.Second

// firstDelay is the wait before the first run: startDelay, or only
// overdueStartDelay if a recorded last run is known and long overdue.
func (s *Service) firstDelay(ctx context.Context) time.Duration {
	if s.startDelay <= 0 {
		return 0
	}
	var v string
	if err := s.db.QueryRowContext(ctx, `SELECT last_run_at FROM statistics_run WHERE id = 1`).Scan(&v); err != nil {
		return s.startDelay // no run recorded yet (or unreadable): the normal delay
	}
	last, err := store.ParseTime(v)
	if err != nil || s.now().Sub(last) <= 2*Interval {
		return s.startDelay
	}
	return min(s.startDelay, overdueStartDelay)
}

func (s *Service) recordRun(ctx context.Context) {
	if _, err := s.db.ExecContext(ctx, `INSERT INTO statistics_run(id, last_run_at) VALUES (1, ?)
		ON CONFLICT(id) DO UPDATE SET last_run_at = excluded.last_run_at`, store.FormatTime(s.now())); err != nil && ctx.Err() == nil {
		s.log.Warn("statistics: record run", "err", err)
	}
}

// state is what is in force for a capability at a moment.
type state struct {
	available bool
	value     *float64
	on        *bool
}

func parseState(avail string, reported sql.NullString) state {
	st := state{available: avail == "available"}
	if !reported.Valid {
		return st
	}
	var r map[string]any
	if json.Unmarshal([]byte(reported.String), &r) != nil {
		return st
	}
	if v, ok := r["value"].(float64); ok && !math.IsNaN(v) && !math.IsInf(v, 0) {
		st.value = &v
	}
	if b, ok := r["on"].(bool); ok {
		st.on = &b
	}
	return st
}

// acc accumulates one capability's hour.
type acc struct {
	min, max, sum, covered float64
	increase               float64
	hasValue, hasOn        bool
	onSeconds              float64
	onCount                int
}

// span adds the state st held for d seconds.
func (a *acc) span(st state, d float64) {
	if d <= 0 || !st.available {
		return
	}
	if st.value != nil {
		v := *st.value
		if !a.hasValue || v < a.min {
			a.min = v
		}
		if !a.hasValue || v > a.max {
			a.max = v
		}
		a.hasValue = true
		a.sum += v * d
		a.covered += d
	}
	if st.on != nil {
		a.hasOn = true
		if *st.on {
			a.onSeconds += d
		}
	}
}

// Compile condenses every finished hour after the last compiled one (or,
// the first time, after the oldest history) up to the current hour.
func (s *Service) Compile(ctx context.Context) error {
	end := s.now().UTC().Truncate(time.Hour)
	from, err := s.compiledUntil(ctx)
	if err != nil {
		return err
	}
	if from.IsZero() {
		var oldest sql.NullString
		if err := s.db.QueryRowContext(ctx, `SELECT MIN(ts) FROM state_history`).Scan(&oldest); err != nil {
			return err
		}
		if !oldest.Valid {
			return s.setCompiledUntil(ctx, end)
		}
		t, err := store.ParseTime(oldest.String)
		if err != nil {
			return err
		}
		from = t.UTC().Truncate(time.Hour)
	}
	if limit := end.AddDate(0, 0, -RetentionDays); from.Before(limit) {
		from = limit
	}
	if !from.Before(end) {
		return nil
	}
	// What is in force at the first hour's start; carried forward after that.
	current, err := s.statesBefore(ctx, from)
	if err != nil {
		return err
	}
	for h := from; h.Before(end); h = h.Add(time.Hour) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.compileHour(ctx, h, current); err != nil {
			return err
		}
	}
	return nil
}

// statesBefore returns the last state of every capability before t.
func (s *Service) statesBefore(ctx context.Context, t time.Time) (map[string]state, error) {
	// SQLite takes the bare columns from the row of MAX(ts).
	rows, err := s.db.QueryContext(ctx, `SELECT capability_id, availability, reported, MAX(ts) FROM state_history
		WHERE ts < ? GROUP BY capability_id`, store.FormatTime(t))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]state{}
	for rows.Next() {
		var id, avail, ts string
		var rep sql.NullString
		if err := rows.Scan(&id, &avail, &rep, &ts); err != nil {
			return nil, err
		}
		out[id] = parseState(avail, rep)
	}
	return out, rows.Err()
}

type change struct {
	at time.Time
	st state
}

// compileHour writes the statistics of hour h and moves current to its end.
func (s *Service) compileHour(ctx context.Context, h time.Time, current map[string]state) error {
	end := h.Add(time.Hour)
	rows, err := s.db.QueryContext(ctx, `SELECT capability_id, ts, availability, reported FROM state_history
		WHERE ts >= ? AND ts < ? ORDER BY capability_id, ts, rowid`, store.FormatTime(h), store.FormatTime(end))
	if err != nil {
		return err
	}
	changes := map[string][]change{}
	for rows.Next() {
		var id, ts, avail string
		var rep sql.NullString
		if err := rows.Scan(&id, &ts, &avail, &rep); err != nil {
			rows.Close()
			return err
		}
		at, err := store.ParseTime(ts)
		if err != nil {
			rows.Close()
			return err
		}
		changes[id] = append(changes[id], change{at: at, st: parseState(avail, rep)})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	ids := make([]string, 0, len(current)+len(changes))
	for id := range current {
		ids = append(ids, id)
	}
	for id := range changes {
		if _, ok := current[id]; !ok {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	// current advances only after the commit: the transaction may run again.
	next := make(map[string]state, len(ids))
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		clear(next)
		for _, id := range ids {
			var a acc
			st, had := current[id]
			at := h
			for _, c := range changes[id] {
				if had {
					a.span(st, c.at.Sub(at).Seconds())
				}
				// The rise to this value from the last known one (a drop: a reset).
				if had && st.value != nil && c.st.value != nil && c.st.available {
					if d := *c.st.value - *st.value; d >= 0 {
						a.increase += d
					} else {
						a.increase += *c.st.value
					}
				}
				if c.st.on != nil && *c.st.on && c.st.available && (!had || st.on == nil || !*st.on || !st.available) {
					a.onCount++
				}
				st, had, at = c.st, true, c.at
			}
			if had {
				a.span(st, end.Sub(at).Seconds())
				next[id] = st
			}
			if !a.hasValue && !a.hasOn {
				continue
			}
			var mn, mx, mean, inc, onS, onC any
			if a.hasValue {
				mn, mx, mean, inc = a.min, a.max, a.sum/a.covered, a.increase
			}
			if a.hasOn {
				onS, onC = a.onSeconds, a.onCount
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO statistics_hourly
				(capability_id, hour, min, max, mean, increase, covered_seconds, on_seconds, on_count)
				SELECT ?,?,?,?,?,?,?,?,? WHERE EXISTS (SELECT 1 FROM capabilities WHERE id = ?)
				ON CONFLICT(capability_id, hour) DO UPDATE SET min = excluded.min, max = excluded.max, mean = excluded.mean,
					increase = excluded.increase, covered_seconds = excluded.covered_seconds, on_seconds = excluded.on_seconds,
					on_count = excluded.on_count`,
				id, store.FormatTime(h), mn, mx, mean, inc, a.covered, onS, onC, id); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO statistics_meta(id, compiled_until) VALUES (1, ?)
			ON CONFLICT(id) DO UPDATE SET compiled_until = excluded.compiled_until`, store.FormatTime(end))
		return err
	})
	if err != nil {
		return err
	}
	for id, st := range next {
		current[id] = st
	}
	return nil
}

func (s *Service) compiledUntil(ctx context.Context) (time.Time, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT compiled_until FROM statistics_meta WHERE id = 1`).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	return store.ParseTime(v)
}

func (s *Service) setCompiledUntil(ctx context.Context, t time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO statistics_meta(id, compiled_until) VALUES (1, ?)
		ON CONFLICT(id) DO UPDATE SET compiled_until = excluded.compiled_until`, store.FormatTime(t))
	return err
}

// Prune drops hours older than RetentionDays.
func (s *Service) Prune(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM statistics_hourly WHERE hour < ?`,
		store.FormatTime(s.now().UTC().AddDate(0, 0, -RetentionDays)))
	return err
}

// Hours returns the hourly statistics of capID with from <= start < to, by start.
func (s *Service) Hours(ctx context.Context, capID string, from, to time.Time) ([]Hour, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT hour, min, max, mean, increase, covered_seconds, on_seconds, on_count FROM statistics_hourly
		WHERE capability_id = ? AND hour >= ? AND hour < ? ORDER BY hour`, capID, store.FormatTime(from), store.FormatTime(to))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Hour
	for rows.Next() {
		var ts string
		var mn, mx, mean, inc, onS sql.NullFloat64
		var onC sql.NullInt64
		var h Hour
		if err := rows.Scan(&ts, &mn, &mx, &mean, &inc, &h.CoveredSeconds, &onS, &onC); err != nil {
			return nil, err
		}
		if h.Start, err = store.ParseTime(ts); err != nil {
			return nil, err
		}
		h.Min, h.Max, h.Mean, h.Increase, h.OnSeconds = ptrF(mn), ptrF(mx), ptrF(mean), ptrF(inc), ptrF(onS)
		if onC.Valid {
			n := int(onC.Int64)
			h.OnCount = &n
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func ptrF(v sql.NullFloat64) *float64 {
	if !v.Valid {
		return nil
	}
	f := v.Float64
	return &f
}

// Periods of Aggregate.
const (
	PeriodHour  = "hour"
	PeriodDay   = "day"
	PeriodMonth = "month"
)

// Aggregate groups hours into periods (days and months in loc): min of the
// minima, max of the maxima, mean weighted by covered time, on-time and
// switch-ons summed. Start is the period's start.
func Aggregate(hours []Hour, period string, loc *time.Location) []Hour {
	if period == PeriodHour {
		return hours
	}
	if loc == nil { // no platform time zone set
		loc = time.Local
	}
	var out []Hour
	key := func(t time.Time) time.Time {
		l := t.In(loc)
		if period == PeriodMonth {
			return time.Date(l.Year(), l.Month(), 1, 0, 0, 0, 0, loc)
		}
		return time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, loc)
	}
	var cur *Hour
	var sum float64
	flush := func() {
		if cur == nil {
			return
		}
		if cur.CoveredSeconds > 0 && cur.Min != nil {
			m := sum / cur.CoveredSeconds
			cur.Mean = &m
		}
		out = append(out, *cur)
	}
	for _, h := range hours {
		k := key(h.Start)
		if cur == nil || !cur.Start.Equal(k) {
			flush()
			cur, sum = &Hour{Start: k}, 0
		}
		if h.Min != nil {
			if cur.Min == nil || *h.Min < *cur.Min {
				v := *h.Min
				cur.Min = &v
			}
			if cur.Max == nil || *h.Max > *cur.Max {
				v := *h.Max
				cur.Max = &v
			}
			if h.Mean != nil {
				sum += *h.Mean * h.CoveredSeconds
			}
			if h.Increase != nil {
				v := *h.Increase
				if cur.Increase != nil {
					v += *cur.Increase
				}
				cur.Increase = &v
			}
			cur.CoveredSeconds += h.CoveredSeconds
		}
		if h.OnSeconds != nil {
			v := *h.OnSeconds
			if cur.OnSeconds != nil {
				v += *cur.OnSeconds
			}
			cur.OnSeconds = &v
			n := *h.OnCount
			if cur.OnCount != nil {
				n += *cur.OnCount
			}
			cur.OnCount = &n
		}
	}
	flush()
	return out
}
