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
	// DefaultShutdownBudget is the deadline of the whole final flush, passed
	// down to the database calls; it must fit Docker's 10 s stop timeout.
	DefaultShutdownBudget = 5 * time.Second
	// shutdownTxAttempts is the Tx retry count on that path (the deadline
	// bounds it as well).
	shutdownTxAttempts = 2

	// overdueStartDelay is the first prune's wait when the last one is more
	// than two intervals ago: a crash loop must not postpone retention forever.
	overdueStartDelay = 10 * time.Second

	// DefaultFlushTimeout bounds a routine flush: the Run loop reads no
	// events meanwhile, so it must not wait out a long busy timeout.
	DefaultFlushTimeout = 5 * time.Second

	lookupTimeout    = 2 * time.Second  // one capability lookup
	lookupBackoffMin = time.Second      // pause of lookups after a failure, doubling ...
	lookupBackoffMax = 30 * time.Second // ... up to this
	lookupLogEvery   = 10 * time.Second // at most one lookup error log per interval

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
	// ShutdownBudget is the deadline of the final flush (default 5 s).
	ShutdownBudget time.Duration
	// FlushTimeout is the deadline of a routine flush (default 5 s).
	FlushTimeout time.Duration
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

	flushes       atomic.Uint64
	flushFailures atomic.Uint64
	lost          atomic.Uint64

	// Owned by the Run goroutine.
	last    map[string]lastValue
	groups  map[string]bool // capability ID -> is a group capability
	pending []row
	// deferred are events whose capability lookup failed; the next flush
	// looks them up again, so a busy database does not make the writer forget
	// them.
	deferred []events.Event
	// While lookups keep failing they pause until lookupRetryAt.
	lookupRetryAt  time.Time
	lookupBackoff  time.Duration
	lookupLoggedAt time.Time
	lookupSkipped  int // errors not logged since lookupLoggedAt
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
	if cfg.FlushTimeout <= 0 {
		cfg.FlushTimeout = DefaultFlushTimeout
	}
	if cfg.ShutdownBudget <= 0 {
		cfg.ShutdownBudget = DefaultShutdownBudget
	}
	return &Writer{db: db, cfg: cfg, sub: bus.SubscribeWithStats(cfg.Buffer, events.KindState),
		last: map[string]lastValue{}, groups: map[string]bool{}}
}

// Dropped is the number of state events the writer missed because its
// buffer was full (they are not in the history).
func (w *Writer) Dropped() uint64 { return w.sub.Dropped() }

// Lost is the number of events and rows the writer gave up on because its
// pending queues were full while the database refused writes.
func (w *Writer) Lost() uint64 { return w.lost.Load() }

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
	flushFailed := false
	for {
		select {
		case <-ctx.Done():
			w.drain()
			w.shutdownFlush()
			return
		case ev := <-w.sub.C:
			w.add(ev)
			// After a failed flush the next one waits for the tick: otherwise
			// every event would start another doomed flush and the loop would
			// stop reading the bus.
			if len(w.pending) >= w.cfg.MaxBatch && !flushFailed {
				flushFailed = !w.flush()
			}
		case <-tick.C:
			flushFailed = !w.flush()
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

// add takes an event. While events wait for a lookup (deferred), new ones
// queue behind them, so the order per capability, and with it the comparison
// with the last stored value, stays that of the bus.
func (w *Writer) add(ev events.Event) {
	if len(w.deferred) > 0 {
		w.deferEvent(ev)
		return
	}
	w.process(ev)
}

func (w *Writer) deferEvent(ev events.Event) {
	if len(w.deferred) >= maxPending {
		w.lost.Add(1)
		return
	}
	w.deferred = append(w.deferred, ev)
}

// process stores ev as a pending row (or drops it by the history's rules); it
// reports false if the capability lookup failed and the event was deferred.
func (w *Writer) process(ev events.Event) bool {
	se, ok := ev.Payload.(devices.StateEvent)
	if !ok {
		return true
	}
	keep, err := w.storable(se.CapabilityID)
	if err != nil {
		w.deferEvent(ev) // do not drop it: look it up again with a later flush
		return false
	}
	if !keep {
		return true
	}
	reported, canon := stripDiag(se.State.Reported)
	avail := string(se.State.Availability)
	if avail == "" {
		avail = string(devices.AvailUnknown)
	}
	cur := lastValue{avail: avail, reported: canon}
	if prev, seen := w.last[se.CapabilityID]; seen && prev == cur {
		return true
	}
	w.last[se.CapabilityID] = cur
	r := row{capID: se.CapabilityID, ts: store.FormatTime(ev.At), avail: avail}
	if reported != nil {
		r.reported = string(reported)
	}
	w.pending = append(w.pending, r)
	return true
}

// storable reports whether the history keeps capID: it must exist and must
// not be a group (a group's state is derived from its members'). A failed
// lookup is an error, not "no": the caller keeps the event, and nothing is
// cached. While lookups are paused after a failure it fails without a query.
func (w *Writer) storable(capID string) (bool, error) {
	if isGroup, ok := w.groups[capID]; ok {
		return !isGroup, nil
	}
	if time.Now().Before(w.lookupRetryAt) {
		return false, errLookupPaused
	}
	ctx, cancel := context.WithTimeout(context.Background(), lookupTimeout)
	defer cancel()
	var isGroup bool
	var attrs string
	err := w.db.QueryRowContext(ctx, `SELECT d.is_group, c.attributes FROM capabilities c JOIN devices d ON d.id = c.device_id
		WHERE c.id = ?`, capID).Scan(&isGroup, &attrs)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil // deleted meanwhile; not cached
	}
	if err != nil {
		w.lookupFailed(err)
		return false, err
	}
	w.lookupBackoff = 0
	skip := isGroup || noHistory(attrs)
	w.groups[capID] = skip
	return !skip, nil
}

// noHistory reports whether a capability's attributes (a JSON object) opt
// out of the history ("history": false): privacy-sensitive values such as a
// phone's location are shown live but never stored.
func noHistory(attrs string) bool {
	var a struct {
		History *bool `json:"history"`
	}
	return json.Unmarshal([]byte(attrs), &a) == nil && a.History != nil && !*a.History
}

var errLookupPaused = errors.New("history: capability lookups paused after an error")

// lookupFailed pauses lookups with a doubling backoff and logs the error at
// most once per lookupLogEvery (with the number of errors left out).
func (w *Writer) lookupFailed(err error) {
	w.lookupBackoff = min(max(w.lookupBackoff*2, lookupBackoffMin), lookupBackoffMax)
	now := time.Now()
	w.lookupRetryAt = now.Add(w.lookupBackoff)
	if now.Sub(w.lookupLoggedAt) < lookupLogEvery {
		w.lookupSkipped++
		return
	}
	slog.Error("history: look up capability", "err", err, "more_errors", w.lookupSkipped, "retry_in", w.lookupBackoff)
	w.lookupLoggedAt, w.lookupSkipped = now, 0
}

// retryDeferred looks up the events again whose lookup failed earlier: at most
// insertChunk of them per call, with one query for all. If that fails, they
// all stay deferred and lookups pause (unless force: the final flush tries
// regardless).
func (w *Writer) retryDeferred(ctx context.Context, force bool) {
	if len(w.deferred) == 0 || (!force && time.Now().Before(w.lookupRetryAt)) {
		return
	}
	n := min(len(w.deferred), insertChunk)
	batch := w.deferred[:n]
	ids := make([]any, 0, n)
	seen := map[string]bool{}
	for _, ev := range batch {
		id := ev.Payload.(devices.StateEvent).CapabilityID
		if _, ok := w.groups[id]; !ok && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) > 0 {
		lctx, cancel := context.WithTimeout(ctx, lookupTimeout)
		defer cancel()
		rows, err := w.db.QueryContext(lctx, `SELECT c.id, d.is_group, c.attributes FROM capabilities c JOIN devices d ON d.id = c.device_id
			WHERE c.id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+`)`, ids...)
		if err != nil {
			w.lookupFailed(err)
			return
		}
		found := map[string]bool{}
		for rows.Next() {
			var id string
			var isGroup bool
			var attrs string
			if err := rows.Scan(&id, &isGroup, &attrs); err != nil {
				rows.Close()
				w.lookupFailed(err)
				return
			}
			found[id] = isGroup || noHistory(attrs)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			w.lookupFailed(err)
			return
		}
		w.lookupBackoff = 0
		for id, isGroup := range found {
			w.groups[id] = isGroup
		}
		// Capabilities not found were deleted meanwhile: add() drops those
		// (its own lookup finds nothing either).
	}
	rest := append([]events.Event(nil), w.deferred[n:]...)
	w.deferred = nil
	for i, ev := range batch {
		if !w.process(ev) { // a failed lookup: keep this and the rest, in order
			w.deferred = append(w.deferred, batch[i+1:]...)
			w.deferred = append(w.deferred, rest...)
			return
		}
	}
	w.deferred = rest
}

// shutdownFlush is the final flush, bounded by a deadline (ShutdownBudget)
// that reaches the database calls: a few attempts with a pause between them,
// so a lock held for a moment does not cost the last rows. It logs what is
// lost. Deferred events do not count as a failure once the pending rows are
// written.
func (w *Writer) shutdownFlush() {
	ctx, cancel := context.WithTimeout(context.Background(), w.cfg.ShutdownBudget)
	defer cancel()
	for attempt := 1; ; attempt++ {
		// Work through all deferred events (in chunks) until the deadline.
		for len(w.deferred) > 0 && ctx.Err() == nil {
			before := len(w.deferred)
			w.retryDeferred(ctx, true)
			if len(w.deferred) >= before {
				break // no progress: the lookups fail
			}
		}
		if w.flushCtx(ctx, shutdownTxAttempts) {
			break
		}
		if attempt >= w.cfg.ShutdownFlushAttempts || ctx.Err() != nil {
			break
		}
		t := time.NewTimer(w.cfg.ShutdownRetryWait)
		select {
		case <-ctx.Done():
			t.Stop()
		case <-t.C:
		}
		if ctx.Err() != nil {
			break
		}
	}
	if len(w.pending) > 0 || len(w.deferred) > 0 {
		slog.Error("history: shutdown flush incomplete, rows lost",
			"rows_lost", len(w.pending), "events_lost", len(w.deferred))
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
// pending and are retried by the next flush. Deferred events are looked up
// again first (bounded, see retryDeferred). It reports whether the pending
// rows are written.
func (w *Writer) flush() bool {
	ctx, cancel := context.WithTimeout(context.Background(), w.cfg.FlushTimeout)
	defer cancel()
	w.retryDeferred(ctx, false)
	return w.flushCtx(ctx, 1) // rows stay pending anyway: no Tx retries
}

// flushCtx writes the pending rows with at most attempts tries of the
// transaction.
func (w *Writer) flushCtx(ctx context.Context, attempts int) bool {
	if len(w.pending) == 0 {
		return true
	}
	txAttempts := attempts
	err := w.db.TxN(ctx, txAttempts, func(tx *sql.Tx) error {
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
		w.flushFailures.Add(1)
		if over := len(w.pending) - maxPending; over > 0 {
			slog.Error("history: pending queue full, oldest rows dropped", "rows", over)
			w.lost.Add(uint64(over))
			w.pending = w.pending[over:]
		}
		return false
	}
	w.flushes.Add(1)
	w.pending = w.pending[:0]
	return true
}

// firstPruneDelay is the wait before the first prune: PruneDelay, unless the
// last one (history_meta) is recent, then until it is due again, or known to
// be very overdue, then only overdueStartDelay, so frequent restarts cannot
// keep retention from running.
func (w *Writer) firstPruneDelay(ctx context.Context) time.Duration {
	delay := max(w.cfg.PruneDelay, 0)
	var v string
	if err := w.db.QueryRowContext(ctx, `SELECT last_pruned_at FROM history_meta WHERE id = 1`).Scan(&v); err != nil {
		return delay // no prune recorded yet (first start with this table): the normal delay
	}
	last, err := store.ParseTime(v)
	if err != nil {
		return delay
	}
	age := w.cfg.Now().Sub(last)
	switch {
	case age < 0:
		return delay
	case age < w.cfg.PruneInterval:
		return max(delay, w.cfg.PruneInterval-age)
	case age > 2*w.cfg.PruneInterval:
		return min(delay, overdueStartDelay)
	}
	return delay
}

func (w *Writer) pruneLoop(ctx context.Context) {
	t := time.NewTimer(w.firstPruneDelay(ctx))
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if n, err := w.Prune(ctx); err != nil && ctx.Err() == nil {
			slog.Error("history: prune", "err", err)
		} else {
			if n > 0 {
				slog.Info("history: pruned", "rows", n)
			}
			if err == nil {
				w.recordPrune(ctx)
			}
		}
		t.Reset(w.cfg.PruneInterval)
	}
}

func (w *Writer) recordPrune(ctx context.Context) {
	if _, err := w.db.ExecContext(ctx, `INSERT INTO history_meta(id, last_pruned_at) VALUES (1, ?)
		ON CONFLICT(id) DO UPDATE SET last_pruned_at = excluded.last_pruned_at`, store.FormatTime(w.cfg.Now())); err != nil && ctx.Err() == nil {
		slog.Warn("history: record prune", "err", err)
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
