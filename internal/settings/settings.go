// Package settings provides runtime-changeable, typed settings stored as JSON
// in the settings table. Values are cached and updated on Set, so changes take
// effect without a restart.
package settings

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"smarthome/internal/store"
)

// ErrUnknownKey is returned for keys that were never registered.
var ErrUnknownKey = errors.New("settings: unknown key")

// Service is the settings registry and accessor.
type Service struct {
	db    *store.DB
	mu    sync.RWMutex
	defs  map[string]json.RawMessage // JSON-encoded defaults
	cache map[string]json.RawMessage // JSON-encoded stored values
}

// New creates a Service backed by db.
func New(db *store.DB) *Service {
	return &Service{
		db:    db,
		defs:  map[string]json.RawMessage{},
		cache: map[string]json.RawMessage{},
	}
}

// Register declares a known key with its typed default. It panics if the
// default cannot be JSON-encoded (programming error).
func (s *Service) Register(key string, def any) {
	b, err := json.Marshal(def)
	if err != nil {
		panic(fmt.Sprintf("settings: default for %q not encodable: %v", key, err))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.defs[key] = b
	delete(s.cache, key)
}

// raw returns the stored value for key, falling back to the default.
func (s *Service) raw(ctx context.Context, key string) (json.RawMessage, error) {
	s.mu.RLock()
	def, known := s.defs[key]
	v, cached := s.cache[key]
	s.mu.RUnlock()
	if !known {
		return nil, fmt.Errorf("%w: %s", ErrUnknownKey, key)
	}
	if cached {
		return v, nil
	}
	// Slow path: hold the write lock across the DB load so a concurrent Set
	// cannot be overwritten by a stale value read before it.
	s.mu.Lock()
	defer s.mu.Unlock()
	if v, ok := s.cache[key]; ok {
		return v, nil
	}
	var stored string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&stored)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		v = def
	case err != nil:
		return nil, err
	default:
		v = json.RawMessage(stored)
	}
	s.cache[key] = v
	return v, nil
}

// GetJSON decodes the value of key into dst.
func (s *Service) GetJSON(ctx context.Context, key string, dst any) error {
	v, err := s.raw(ctx, key)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(v, dst); err != nil {
		return fmt.Errorf("settings: decode %q: %w", key, err)
	}
	return nil
}

// GetString returns the string value of key.
func (s *Service) GetString(ctx context.Context, key string) (string, error) {
	var v string
	return v, s.GetJSON(ctx, key, &v)
}

// GetInt returns the integer value of key.
func (s *Service) GetInt(ctx context.Context, key string) (int, error) {
	var v int
	return v, s.GetJSON(ctx, key, &v)
}

// GetBool returns the boolean value of key.
func (s *Service) GetBool(ctx context.Context, key string) (bool, error) {
	var v bool
	return v, s.GetJSON(ctx, key, &v)
}

// GetDuration returns the duration value of key (stored as nanoseconds, the
// JSON encoding of time.Duration).
func (s *Service) GetDuration(ctx context.Context, key string) (time.Duration, error) {
	var v time.Duration
	return v, s.GetJSON(ctx, key, &v)
}

// Set persists value for a registered key and updates the cache.
func (s *Service) Set(ctx context.Context, key string, value any) error {
	b, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("settings: encode %q: %w", key, err)
	}
	// Hold the lock across DB write and cache update so DB and cache cannot
	// diverge under concurrent Sets or a concurrent cache-miss load.
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, known := s.defs[key]; !known {
		return fmt.Errorf("%w: %s", ErrUnknownKey, key)
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO settings(key, value) VALUES (?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, string(b)); err != nil {
		return err
	}
	s.cache[key] = b
	return nil
}
