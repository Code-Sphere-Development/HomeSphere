// Package history stores the state changes of capabilities in batches and
// removes them after a retention period.
//
// The Writer subscribes to events.KindState and never sits on the path of
// the publisher: the bus drops events for a subscriber whose buffer is full
// instead of blocking, the writer's buffer is large (DefaultBuffer) and
// drops are counted (Writer.Dropped). Rows are written in one transaction
// per second or per 500 rows, whichever comes first.
package history

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/events"
	"smarthome/internal/settings"
	"smarthome/internal/store"
)

// Settings keys of the history package.
const (
	// SettingRetentionDays is how many days state changes are kept.
	SettingRetentionDays = "history_retention_days"
	// SettingRetentionOverrides maps a capability type ("light") to its own
	// retention in days.
	SettingRetentionOverrides = "history_retention_overrides"
)

// Defaults and limits.
const (
	DefaultRetentionDays = 10
	// DefaultBuffer is the writer's event buffer: several seconds of a flood
	// far above the expected peak of 100 events/s.
	DefaultBuffer        = 8192
	DefaultFlushInterval = time.Second
	DefaultMaxBatch      = 500
	DefaultPruneInterval = time.Hour
	// DefaultStartDelay is how long after Run starts the first prune waits:
	// right after a core start plugin ingest and the statistics catch-up
	// compete for the single SQLite write lock.
	DefaultStartDelay = 60 * time.Second
	// DefaultShutdownFlushAttempts and DefaultShutdownRetryWait bound the final
	// flush at shutdown: up to 3 attempts over about 2 s.
	DefaultShutdownFlushAttempts = 3
	DefaultShutdownRetryWait     = time.Second

	// DiagPrefix marks attributes of a reported value that are noise
	// (signal strength, uptime, …): plugins name them like this and they are
	// removed before storing.
	DiagPrefix = "diag_"

	insertChunk = 100 // rows per INSERT statement
	pruneYield  = 50 * time.Millisecond
	pruneChunk  = 5000 // rows per DELETE, so a prune never holds the write lock for long
	// maxPending bounds the rows kept while the database refuses writes.
	maxPending = 100_000
)

// RegisterSettings declares the settings of the history package.
func RegisterSettings(s *settings.Service) {
	s.Register(SettingRetentionDays, DefaultRetentionDays, settings.MinInt(1))
	s.Register(SettingRetentionOverrides, map[string]int{}, validOverrides)
}

func validOverrides(v any) error {
	for typ, days := range v.(map[string]int) {
		if !devices.KnownCapType(devices.CapType(typ)) {
			return fmt.Errorf("%q is no capability type", typ)
		}
		if days < 1 {
			return fmt.Errorf("%s: must be at least 1 day", typ)
		}
	}
	return nil
}

// Config configures a Writer; every field is optional.
type Config struct {
	// Settings provides the retention; nil keeps DefaultRetentionDays for all.
	Settings *settings.Service
	// Now is the clock of the retention (default time.Now).
	Now func() time.Time
	// Buffer, FlushInterval, MaxBatch and PruneInterval override the defaults.
	Buffer        int
	FlushInterval time.Duration
	MaxBatch      int
	PruneInterval time.Duration
	// PruneDelay is the wait before the first prune (0: DefaultStartDelay,
	// negative: prune right away).
	PruneDelay time.Duration
	// ShutdownFlushAttempts and ShutdownRetryWait override the defaults of the
	// final flush at shutdown.
	ShutdownFlushAttempts int
	ShutdownRetryWait     time.Duration
}

type row struct {
	capID, ts, avail string
	reported         any // string or nil
}

type lastValue struct {
	avail    string
	reported string // canonical form, "" = none
}

// Writer stores KindState events. Create it with NewWriter, run it once.
type Writer struct {
	db  *store.DB
	cfg Config
	sub *events.Subscription

	flushes atomic.Uint64

	// Owned by the Run goroutine.
	last    map[string]lastValue
	groups  map[string]bool // capability ID -> is a group capability
	pending []row
	// deferred are events whose capability lookup failed; the next flush
	// looks them up again, so a busy database does not make the writer forget
	// them.
	deferred []events.Event
}

// NewWriter subscribes to bus right away, so no state change published
// before Run is lost (up to the buffer size). Run must be called once; it
// ends the subscription.
func NewWriter(db *store.DB, bus *events.Bus, cfg Config) *Writer {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Buffer <= 0 {
		cfg.Buffer = DefaultBuffer
	}
	if cfg.FlushInterval <= 0 {
		cfg.FlushInterval = DefaultFlushInterval
	}
	if cfg.MaxBatch <= 0 {
		cfg.MaxBatch = DefaultMaxBatch
	}
	if cfg.PruneInterval <= 0 {
		cfg.PruneInterval = DefaultPruneInterval
	}
	if cfg.PruneDelay == 0 {
		cfg.PruneDelay = DefaultStartDelay
	}
	if cfg.ShutdownFlushAttempts <= 0 {
		cfg.ShutdownFlushAttempts = DefaultShutdownFlushAttempts
	}
	if cfg.ShutdownRetryWait <= 0 {
		cfg.ShutdownRetryWait = DefaultShutdownRetryWait
	}
	return &Writer{db: db, cfg: cfg, sub: bus.SubscribeWithStats(cfg.Buffer, events.KindState),
		last: map[string]lastValue{}, groups: map[string]bool{}}
}

// Dropped is the number of state events the writer missed because its
// buffer was full (they are not in the history).
func (w *Writer) Dropped() uint64 { return w.sub.Dropped() }

// Flushes is the number of batch transactions committed so far.
func (w *Writer) Flushes() uint64 { return w.flushes.Load() }

// Run collects events until ctx is done, then writes what is pending and
// returns. Database access of the writer itself ignores ctx so that nothing
// pending is lost at shutdown. Old rows are pruned PruneDelay after the start and then every PruneInterval.
func (w *Writer) Run(ctx context.Context) {
	defer w.sub.Cancel()
	var wg sync.WaitGroup
	wg.Go(func() { w.pruneLoop(ctx) })
	defer wg.Wait()

	tick := time.NewTicker(w.cfg.FlushInterval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			w.drain()
			w.shutdownFlush()
			return
		case ev := <-w.sub.C:
			w.add(ev)
			if len(w.pending) >= w.cfg.MaxBatch {
				w.flush()
			}
		case <-tick.C:
			w.flush()
		}
	}
}

// drain enqueues the events still buffered.
func (w *Writer) drain() {
	for {
		select {
		case ev, ok := <-w.sub.C:
			if !ok {
				return
			}
			w.add(ev)
		default:
			return
		}
	}
}

func (w *Writer) add(ev events.Event) {
	se, ok := ev.Payload.(devices.StateEvent)
	if !ok {
		return
	}
	keep, err := w.storable(se.CapabilityID)
	if err != nil {
		// Do not drop the event: look it up again with the next flush.
		if len(w.deferred) < maxPending {
			w.deferred = append(w.deferred, ev)
		}
		return
	}
	if !keep {
		return
	}
	reported, canon := stripDiag(se.State.Reported)
	avail := string(se.State.Availability)
	if avail == "" {
		avail = string(devices.AvailUnknown)
	}
	cur := lastValue{avail: avail, reported: canon}
	if prev, seen := w.last[se.CapabilityID]; seen && prev == cur {
		return
	}
	w.last[se.CapabilityID] = cur
	r := row{capID: se.CapabilityID, ts: store.FormatTime(ev.At), avail: avail}
	if reported != nil {
		r.reported = string(reported)
	}
	w.pending = append(w.pending, r)
}

// storable reports whether the history keeps capID: it must exist and must
// not be a group (a group's state is derived from its members'). A failed
// lookup is an error, not "no": the caller keeps the event, and nothing is
// cached.
func (w *Writer) storable(capID string) (bool, error) {
	if isGroup, ok := w.groups[capID]; ok {
		return !isGroup, nil
	}
	var isGroup bool
	err := w.db.QueryRowContext(context.Background(), `SELECT d.is_group FROM capabilities c JOIN devices d ON d.id = c.device_id
		WHERE c.id = ?`, capID).Scan(&isGroup)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil // deleted meanwhile; not cached
	}
	if err != nil {
		slog.Error("history: look up capability", "capability_id", capID, "err", err)
		return false, err
	}
	w.groups[capID] = isGroup
	return !isGroup, nil
}

// retryDeferred looks up the events again whose lookup failed earlier; those
// that fail again stay deferred.
func (w *Writer) retryDeferred() {
	if len(w.deferred) == 0 {
		return
	}
	evs := w.deferred
	w.deferred = nil
	for _, ev := range evs {
		w.add(ev)
	}
}

// shutdownFlush is the final flush: a few attempts, a pause between them, so a
// lock held for a moment does not cost the last rows. It logs what is lost.
func (w *Writer) shutdownFlush() {
	for attempt := 1; ; attempt++ {
		if w.flush() {
			return
		}
		if attempt >= w.cfg.ShutdownFlushAttempts {
			slog.Error("history: shutdown flush failed, rows lost", "attempts", attempt,
				"rows_lost", len(w.pending), "events_lost", len(w.deferred))
			return
		}
		time.Sleep(w.cfg.ShutdownRetryWait)
	}
}

// stripDiag removes the diag_ attributes from a reported JSON object and
// returns the value to store and a canonical form for comparisons. Other
// values (and invalid JSON) are kept as they are.
func stripDiag(reported json.RawMessage) (stored json.RawMessage, canonical string) {
	trimmed := bytes.TrimSpace(reported)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, ""
	}
	if trimmed[0] == '{' {
		var obj map[string]json.RawMessage
		if json.Unmarshal(trimmed, &obj) == nil {
			for k := range obj {
				if strings.HasPrefix(k, DiagPrefix) {
					delete(obj, k)
				}
			}
			if b, err := json.Marshal(obj); err == nil { // keys sorted
				return b, string(b)
			}
		}
	}
	var buf bytes.Buffer
	if json.Compact(&buf, trimmed) == nil {
		return buf.Bytes(), buf.String()
	}
	return trimmed, string(trimmed)
}

// flush writes the pending rows in one transaction. On failure they stay
// pending and are retried by the next flush. It reports whether nothing is
// left pending (or deferred) afterwards.
func (w *Writer) flush() bool {
	ctx := context.Background() // also at shutdown: pending rows must reach the database
	w.retryDeferred()
	if len(w.pending) == 0 {
		return len(w.deferred) == 0
	}
	err := w.db.Tx(ctx, func(tx *sql.Tx) error {
		// Multi-row INSERTs keep the time the write lock is held short; a
		// command waiting for the lock is the latency that matters.
		for i := 0; i < len(w.pending); i += insertChunk {
			chunk := w.pending[i:min(i+insertChunk, len(w.pending))]
			args := make([]any, 0, len(chunk)*4)
			for _, r := range chunk {
				args = append(args, r.capID, r.ts, r.avail, r.reported)
			}
			// Rows of capabilities deleted since the lookup are skipped: one
			// vanished capability must not block the others (foreign key).
			q := `WITH v(capability_id, ts, availability, reported) AS (VALUES ` +
				strings.TrimSuffix(strings.Repeat("(?,?,?,?),", len(chunk)), ",") + `)
				INSERT INTO state_history (capability_id, ts, availability, reported)
				SELECT capability_id, ts, availability, reported FROM v
				WHERE EXISTS (SELECT 1 FROM capabilities c WHERE c.id = v.capability_id)`
			if _, err := tx.ExecContext(ctx, q, args...); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		slog.Error("history: write batch", "rows", len(w.pending), "err", err)
		if len(w.pending) > maxPending {
			w.pending = w.pending[len(w.pending)-maxPending:]
		}
		return false
	}
	w.flushes.Add(1)
	w.pending = w.pending[:0]
	return len(w.deferred) == 0
}

func (w *Writer) pruneLoop(ctx context.Context) {
	t := time.NewTimer(max(w.cfg.PruneDelay, 0))
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if n, err := w.Prune(ctx); err != nil && ctx.Err() == nil {
			slog.Error("history: prune", "err", err)
		} else if n > 0 {
			slog.Info("history: pruned", "rows", n)
		}
		t.Reset(w.cfg.PruneInterval)
	}
}

// Prune deletes the rows older than the retention of their capability's
// type: history_retention_overrides, else history_retention_days. It returns
// the number of rows deleted.
func (w *Writer) Prune(ctx context.Context) (int64, error) {
	days, overrides := DefaultRetentionDays, map[string]int{}
	if s := w.cfg.Settings; s != nil {
		var err error
		if days, err = s.GetInt(ctx, SettingRetentionDays); err != nil {
			return 0, err
		}
		if err = s.GetJSON(ctx, SettingRetentionOverrides, &overrides); err != nil {
			return 0, err
		}
	}
	now := w.cfg.Now()
	cutoff := func(d int) string { return store.FormatTime(now.Add(-time.Duration(d) * 24 * time.Hour)) }

	var total int64
	del := func(typeCond string, typeArgs []any, d int) error {
		for {
			res, err := w.db.ExecContext(ctx, `DELETE FROM state_history WHERE rowid IN (
				SELECT h.rowid FROM state_history h WHERE h.ts < ?
				AND h.capability_id IN (SELECT id FROM capabilities WHERE `+typeCond+`) LIMIT ?)`,
				append(append([]any{cutoff(d)}, typeArgs...), pruneChunk)...)
			if err != nil {
				return err
			}
			n, _ := res.RowsAffected()
			total += n
			if n < pruneChunk {
				return nil
			}
			// Let command writers in between chunks of a large backlog.
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(pruneYield):
			}
		}
	}
	var others []any
	marks := make([]string, 0, len(overrides))
	for typ, d := range overrides {
		if err := del(`type = ?`, []any{typ}, d); err != nil {
			return total, err
		}
		others = append(others, typ)
		marks = append(marks, "?")
	}
	cond := `1`
	if len(others) > 0 {
		cond = `type NOT IN (` + strings.Join(marks, ",") + `)`
	}
	return total, del(cond, others, days)
}
