// Package helpers is the core's own device source "helpers" (plugin ID
// devices.HelpersPluginID): virtual devices whose state the core keeps itself.
// Modes (switch or select) are the first kind; presence follows. Because they
// are ordinary devices, rights, dashboards, history, the WebSocket and
// automations treat them like any other device.
package helpers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/events"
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

// Service owns the helper objects and keeps their devices in the registry.
type Service struct {
	db  *store.DB
	reg *devices.Registry
	bus *events.Bus // reserved for helper events of later tasks
	now func() time.Time

	// mu serializes changes: a command, an update and a delete of one mode
	// must not interleave between reading the value and reporting it.
	mu sync.Mutex
}

// New creates the service. Call Start once the registry is usable.
func New(db *store.DB, reg *devices.Registry, bus *events.Bus) *Service {
	return &Service{db: db, reg: reg, bus: bus, now: time.Now}
}

// Start reports every helper device and its persisted state to the registry
// (a core start: stored values are the truth, no plugin has to reconnect).
func (s *Service) Start(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	modes, err := s.modes(ctx)
	if err != nil {
		return err
	}
	for _, m := range modes {
		if err := s.publish(ctx, m); err != nil {
			return fmt.Errorf("helpers: report mode %s: %w", m.ID, err)
		}
	}
	slog.Info("helpers started", "modes", len(modes))
	return nil
}
