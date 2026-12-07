// Package applog persists application errors: warnings and errors of the
// core and of plugins (captured from log/slog) and errors reported by the
// web UI. It is not the audit trail (internal/audit), which records who
// did what.
//
// Capturing never blocks and never logs through slog (that would recurse):
// the Handler drops entries when the buffer is full and counts the drops;
// the writer reports its own failures straight to stderr.
package applog

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"smarthome/internal/store"
)

const (
	LevelWarn  = "warn"
	LevelError = "error"

	SourceCore   = "core"
	SourcePlugin = "plugin"
	SourceWeb    = "web"

	bufferSize     = 1000
	dedupWindow    = 10 * time.Minute
	retentionAge   = 30 * 24 * time.Hour
	retentionRows  = 5000
	pruneInterval  = time.Hour
	writeTimeout   = 10 * time.Second
	defaultListMax = 50
)

// Entry is one occurrence to be recorded.
type Entry struct {
	Time     time.Time // zero = now
	Level    string    // LevelWarn or LevelError
	Source   string    // SourceCore, SourcePlugin or SourceWeb
	PluginID string
	Message  string
	Attrs    map[string]any
}

type item struct {
	entry Entry
	flush chan struct{} // set: a marker, closed once reached
}

// Sink buffers entries and writes them with one goroutine once a database
// is attached (Start). Entries recorded earlier wait in the buffer.
type Sink struct {
	ch      chan item
	dropped atomic.Uint64

	mu      sync.Mutex
	db      *sql.DB
	started bool
}

// NewSink creates a sink without a database.
func NewSink() *Sink { return &Sink{ch: make(chan item, bufferSize)} }

// Dropped is the number of entries lost because the buffer was full.
func (s *Sink) Dropped() uint64 { return s.dropped.Load() }

// Enqueue sanitizes e and queues it; it never blocks.
func (s *Sink) Enqueue(e Entry) {
	if s == nil {
		return
	}
	if e.Time.IsZero() {
		e.Time = time.Now()
	}
	e.Message = RedactMessage(e.Message)
	e.Attrs = RedactAttrs(e.Attrs)
	select {
	case s.ch <- item{entry: e}:
	default:
		s.dropped.Add(1)
	}
}

// Record queues an entry (used for errors reported by the web UI).
func (s *Sink) Record(_ context.Context, e Entry) { s.Enqueue(e) }

// Flush waits until everything queued so far is written (tests, shutdown).
func (s *Sink) Flush(ctx context.Context) error {
	m := item{flush: make(chan struct{})}
	select {
	case s.ch <- m:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-m.flush:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Sink) database() *sql.DB {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.db
}

// List returns entries newest first; it needs the attached database.
func (s *Sink) List(ctx context.Context, f Filter) ([]Row, string, error) {
	db := s.database()
	if db == nil {
		return nil, "", fmt.Errorf("applog: no database attached")
	}
	return List(ctx, db, f)
}

// Clear deletes all entries and returns how many.
func (s *Sink) Clear(ctx context.Context) (int64, error) {
	db := s.database()
	if db == nil {
		return 0, fmt.Errorf("applog: no database attached")
	}
	return Clear(ctx, db)
}

// Start attaches db and runs the writer until ctx ends (then it writes
// what is still queued and returns). The returned channel closes when the
// writer has stopped. Only the first call has an effect.
func (s *Sink) Start(ctx context.Context, db *sql.DB) <-chan struct{} {
	done := make(chan struct{})
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		close(done)
		return done
	}
	s.started = true
	s.db = db
	s.mu.Unlock()
	go func() {
		defer close(done)
		s.run(ctx, db)
	}()
	return done
}

func (s *Sink) run(ctx context.Context, db *sql.DB) {
	s.prune(db)
	tick := time.NewTicker(pruneInterval)
	defer tick.Stop()
	for {
		select {
		case it := <-s.ch:
			s.handle(db, it)
		case <-tick.C:
			s.prune(db)
		case <-ctx.Done():
			for {
				select {
				case it := <-s.ch:
					s.handle(db, it)
				default:
					return
				}
			}
		}
	}
}

func (s *Sink) handle(db *sql.DB, it item) {
	if it.flush != nil {
		close(it.flush)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
	defer cancel()
	if err := write(ctx, db, it.entry); err != nil {
		fmt.Fprintf(os.Stderr, "applog: write failed: %v\n", err)
	}
}

func (s *Sink) prune(db *sql.DB) {
	ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
	defer cancel()
	if err := Prune(ctx, db, time.Now()); err != nil {
		fmt.Fprintf(os.Stderr, "applog: prune failed: %v\n", err)
	}
}

// write inserts e or, if an identical entry was written within the last
// ten minutes, counts it on that row.
func write(ctx context.Context, db *sql.DB, e Entry) error {
	attrs, err := json.Marshal(e.Attrs)
	if err != nil || e.Attrs == nil {
		attrs = []byte("{}")
	}
	ts := store.FormatTime(e.Time)
	since := store.FormatTime(e.Time.Add(-dedupWindow))
	var id int64
	err = db.QueryRowContext(ctx,
		`SELECT id FROM app_log WHERE level = ? AND source = ? AND plugin_id = ? AND message = ? AND last_ts >= ?
		 ORDER BY last_ts DESC, id DESC LIMIT 1`, e.Level, e.Source, e.PluginID, e.Message, since).Scan(&id)
	switch err {
	case nil:
		_, err = db.ExecContext(ctx,
			`UPDATE app_log SET count = count + 1, last_ts = MAX(last_ts, ?), attrs = ? WHERE id = ?`, ts, string(attrs), id)
		return err
	case sql.ErrNoRows:
		_, err = db.ExecContext(ctx,
			`INSERT INTO app_log (first_ts, last_ts, level, source, plugin_id, message, attrs) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			ts, ts, e.Level, e.Source, e.PluginID, e.Message, string(attrs))
		return err
	}
	return err
}

// Prune deletes rows older than 30 days and, beyond 5000 rows, the oldest
// (by last_ts).
func Prune(ctx context.Context, db *sql.DB, now time.Time) error {
	if _, err := db.ExecContext(ctx, `DELETE FROM app_log WHERE last_ts < ?`, store.FormatTime(now.Add(-retentionAge))); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx,
		`DELETE FROM app_log WHERE id NOT IN (SELECT id FROM app_log ORDER BY last_ts DESC, id DESC LIMIT ?)`, retentionRows)
	return err
}
