package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"smarthome/internal/store"
)

// Point is one stored state change.
type Point struct {
	TS           time.Time
	Availability string
	Reported     json.RawMessage // nil: no value
}

// Result is the answer of Reader.Query.
type Result struct {
	// Points are sorted by TS ascending.
	Points []Point
	// Downsampled is set if the range held more than the allowed number of
	// points and Points are bucket representatives (see Reader.Query).
	Downsampled bool
}

// Reader reads the history. It does not check access: callers decide with
// devices.Registry.CapabilityLevel first.
type Reader struct{ db *store.DB }

// NewReader returns a Reader on db.
func NewReader(db *store.DB) *Reader { return &Reader{db: db} }

// Query returns the state changes of capID with from <= ts <= to, sorted by
// ts ascending. If more than maxPoints rows match, [from, to] is divided into
// maxPoints buckets of equal duration and the last row of every non-empty
// bucket is returned (the value in force at the end of the bucket), so the
// whole range stays covered instead of being cut off; Downsampled is then
// set. A capability without history (or a group) yields no points.
func (r *Reader) Query(ctx context.Context, capID string, from, to time.Time, maxPoints int) (Result, error) {
	if maxPoints < 1 {
		maxPoints = 1
	}
	const where = `capability_id = ? AND ts >= ? AND ts <= ?`
	f, t := store.FormatTime(from), store.FormatTime(to)
	var total int
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM state_history WHERE `+where, capID, f, t).Scan(&total); err != nil {
		return Result{}, err
	}
	res := Result{Points: make([]Point, 0, min(total, maxPoints)), Downsampled: total > maxPoints}
	rows, err := r.db.QueryContext(ctx, `SELECT ts, availability, reported FROM state_history WHERE `+where+` ORDER BY ts ASC, rowid ASC`, capID, f, t)
	if err != nil {
		return Result{}, err
	}
	defer rows.Close()

	width := to.Sub(from) / time.Duration(maxPoints)
	if width <= 0 {
		width = 1
	}
	var (
		pending    Point
		have       bool
		pendingBkt int64
	)
	for rows.Next() {
		var (
			ts, avail string
			rep       sql.NullString
		)
		if err := rows.Scan(&ts, &avail, &rep); err != nil {
			return Result{}, err
		}
		at, err := store.ParseTime(ts)
		if err != nil {
			return Result{}, err
		}
		p := Point{TS: at, Availability: avail}
		if rep.Valid {
			p.Reported = json.RawMessage(rep.String)
		}
		if !res.Downsampled {
			res.Points = append(res.Points, p)
			continue
		}
		bkt := int64(at.Sub(from) / width)
		if bkt >= int64(maxPoints) { // ts == to
			bkt = int64(maxPoints) - 1
		}
		if have && bkt != pendingBkt {
			res.Points = append(res.Points, pending)
		}
		pending, pendingBkt, have = p, bkt, true
	}
	if err := rows.Err(); err != nil {
		return Result{}, err
	}
	if res.Downsampled && have {
		res.Points = append(res.Points, pending)
	}
	return res, nil
}
