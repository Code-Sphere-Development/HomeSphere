// Package helpers is the core's own device source "helpers" (plugin ID
// devices.HelpersPluginID): virtual devices whose state the core keeps itself.
// Modes (switch or select) are the first kind; presence follows. Because they
// are ordinary devices, rights, dashboards, history, the WebSocket and
// automations treat them like any other device.
package helpers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/events"
	"smarthome/internal/policy"
	"smarthome/internal/store"
)

// Errors of the helpers service; the API maps them to 404, 409 and 400.
var (
	ErrNotFound  = errors.New("helpers: not found")
	ErrDuplicate = errors.New("helpers: name already used")
	ErrInvalid   = errors.New("helpers: invalid")
)

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// registry is what the service uses of *devices.Registry (an interface so
// tests can inject failures).
type registry interface {
	UpsertFromPlugin(ctx context.Context, pluginID string, d devices.PluginDevice) error
	RemoveFromPlugin(ctx context.Context, pluginID, externalDeviceID string) error
	ApplyStateFromPlugin(ctx context.Context, pluginID, extCapID string, avail devices.Availability, reason string, reported json.RawMessage, at time.Time) error
	State(ctx context.Context, capID string) (devices.CapState, error)
	GetCapability(ctx context.Context, id string) (devices.Capability, error)
	CapabilityLevel(ctx context.Context, a policy.Actor, capID string) (policy.Level, error)
}

// stopper is a started timer (time.Timer and test fakes).
type stopper interface{ Stop() bool }

// Service owns the helper objects and keeps their devices in the registry.
type Service struct {
	db  *store.DB
	reg registry
	bus *events.Bus

	// now and afterFunc are the clock (replaced in tests): presence
	// debounce timers run on them.
	now       func() time.Time
	afterFunc func(d time.Duration, f func()) stopper

	// mu serializes changes: a command, an update and a delete of one mode
	// must not interleave between reading the value and reporting it. It
	// also guards the presence state.
	mu       sync.Mutex
	presence map[string]*presenceState // by person ID
	bySource map[string][]string       // source capability ID -> person IDs
	anyone   anyoneState

	// timerRT are the armed run-outs of the running timers; timerSeq is the
	// last sequence number of a "finished" event (see timers.go).
	// Locale, if set, gives the instance's language ("de" or "en") for the
	// names the service gives to devices (default de).
	Locale func(ctx context.Context) string

	timerRT  map[string]*timerRun
	timerSeq int64

	resyncTimer stopper
	resyncGen   uint64
	sub         *events.Subscription
	stopped     chan struct{} // closed when the state listener ended
	cancel      context.CancelFunc
}

// New creates the service. Call Start once the registry is usable and Close
// when done.
func New(db *store.DB, reg *devices.Registry, bus *events.Bus) *Service {
	return &Service{
		db: db, reg: reg, bus: bus, now: time.Now,
		afterFunc: func(d time.Duration, f func()) stopper { return time.AfterFunc(d, f) },
		presence:  map[string]*presenceState{},
		bySource:  map[string][]string{},
	}
}

// StartBusyBudget is how long Start keeps trying while the database is busy.
var StartBusyBudget = 2 * time.Minute

// Start repairs the helper source (a device without a mode or person is
// removed: a delete or create that failed half-way), then reports every
// helper device and its persisted state to the registry (a core start:
// stored values are the truth, no plugin has to reconnect). Presence is
// reported as uncertain until its sources report, and followed live from
// then on.
func (s *Service) Start(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// At a cold start every plugin, the history and the helpers write at once;
	// a write that stays SQLITE_BUSY must not end the core. Every step is
	// a repair or an upsert report, so repeating all of them is safe.
	var modes []Mode
	var persons []Person
	var numbers []Number
	var timers []timerRow
	err := store.RetryBusy(ctx, StartBusyBudget, func(ctx context.Context) error {
		var err error
		if modes, err = s.modes(ctx); err != nil {
			return err
		}
		if err := s.backfillUserPresence(ctx); err != nil {
			return err
		}
		if persons, err = s.persons(ctx); err != nil {
			return err
		}
		if numbers, err = s.numbers(ctx); err != nil {
			return err
		}
		if timers, err = s.timerRows(ctx); err != nil {
			return err
		}
		if err := s.reconcile(ctx, modes, persons, numbers, timers); err != nil {
			return err
		}
		for _, m := range modes {
			if err := s.publish(ctx, m); err != nil {
				return fmt.Errorf("helpers: report mode %s: %w", m.ID, err)
			}
		}
		for _, n := range numbers {
			if err := s.publishNumber(ctx, n); err != nil {
				return fmt.Errorf("helpers: report number %s: %w", n.ID, err)
			}
		}
		return s.startTimers(ctx)
	})
	if err != nil {
		return err
	}
	// startPresence retries only its reports; it must not subscribe twice.
	if err := s.startPresence(ctx, persons); err != nil {
		return err
	}
	slog.Info("helpers started", "modes", len(modes), "persons", len(persons), "numbers", len(numbers), "timers", len(timers))
	return nil
}

// Close stops the presence listener and its timers.
func (s *Service) Close() {
	s.mu.Lock()
	if s.cancel != nil {
		s.cancel()
	}
	if s.sub != nil {
		s.sub.Cancel()
	}
	for _, st := range s.presence {
		st.stopTimer()
	}
	for id := range s.timerRT {
		s.stopTimerLocked(id)
	}
	if s.resyncTimer != nil {
		s.resyncTimer.Stop()
		s.resyncTimer = nil
	}
	s.resyncGen++
	stopped := s.stopped
	s.sub, s.cancel, s.stopped = nil, nil, nil
	s.mu.Unlock()
	if stopped != nil {
		<-stopped
	}
}

// reconcile removes devices of the helper source that no mode, person,
// number or timer backs.
func (s *Service) reconcile(ctx context.Context, modes []Mode, persons []Person, numbers []Number, timers []timerRow) error {
	keep := map[string]bool{}
	for _, m := range modes {
		keep[ExternalID(m.ID)] = true
	}
	for _, n := range numbers {
		keep[NumberExternalID(n.ID)] = true
	}
	for _, t := range timers {
		keep[TimerExternalID(t.ID)] = true
	}
	if len(persons) > 0 {
		keep[presenceDeviceID] = true
	}
	rows, err := s.db.QueryContext(ctx, `SELECT external_device_id FROM plugin_devices WHERE plugin_id = ?`, devices.HelpersPluginID)
	if err != nil {
		return err
	}
	var orphans []string
	for rows.Next() {
		var ext string
		if err := rows.Scan(&ext); err != nil {
			rows.Close()
			return err
		}
		if !keep[ext] {
			orphans = append(orphans, ext)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, ext := range orphans {
		slog.Warn("helpers: removing orphan device", "external_id", ext)
		if err := s.reg.RemoveFromPlugin(ctx, devices.HelpersPluginID, ext); err != nil && !errors.Is(err, devices.ErrNotFound) {
			return fmt.Errorf("helpers: remove orphan %s: %w", ext, err)
		}
	}
	return nil
}
