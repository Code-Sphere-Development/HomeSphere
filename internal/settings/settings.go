// Package settings provides runtime-changeable, typed settings stored as JSON
// in the settings table. Values are cached and updated on Set, so changes take
// effect without a restart.
package settings

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"sync"
	"time"

	"smarthome/internal/store"
)

// Errors of the settings registry.
var (
	// ErrUnknownKey is returned for keys that were never registered.
	ErrUnknownKey = errors.New("settings: unknown key")
	// ErrInvalidValue is returned by SetJSON and Check for a value that does
	// not have the type of the key's default or fails its validator.
	ErrInvalidValue = errors.New("settings: invalid value")
)

// Validator checks a decoded value (of the default's type) of a setting.
type Validator func(v any) error

// Positive is a Validator for integer and duration settings: the value must
// be greater than zero.
func Positive(v any) error {
	switch x := v.(type) {
	case int:
		if x > 0 {
			return nil
		}
	case time.Duration:
		if x > 0 {
			return nil
		}
	default:
		return fmt.Errorf("unsupported type %T", v)
	}
	return errors.New("must be greater than zero")
}

// def is a registered key: its JSON-encoded default, the default's type
// (new values must decode into it) and optional validators.
type def struct {
	raw        json.RawMessage
	typ        reflect.Type
	validators []Validator
}

// Service is the settings registry and accessor.
type Service struct {
	db    *store.DB
	mu    sync.RWMutex
	defs  map[string]def
	cache map[string]json.RawMessage // JSON-encoded stored values
}

// New creates a Service backed by db.
func New(db *store.DB) *Service {
	return &Service{
		db:    db,
		defs:  map[string]def{},
		cache: map[string]json.RawMessage{},
	}
}

// Register declares a known key with its typed default. Values set
// through SetJSON must decode into the default's type and pass the
// validators. It panics if the default cannot be JSON-encoded (programming
// error).
func (s *Service) Register(key string, defValue any, validators ...Validator) {
	b, err := json.Marshal(defValue)
	if err != nil {
		panic(fmt.Sprintf("settings: default for %q not encodable: %v", key, err))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.defs[key] = def{raw: b, typ: reflect.TypeOf(defValue), validators: validators}
	delete(s.cache, key)
}

// Keys returns all registered keys, sorted.
func (s *Service) Keys() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, 0, len(s.defs))
	for k := range s.defs {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Check reports whether raw is an acceptable value for key: ErrUnknownKey
// for unregistered keys, ErrInvalidValue (with the reason) if raw is not
// exactly of the default's type (no unknown fields, no null, no fraction
// for an integer) or a validator rejects it.
func (s *Service) Check(key string, raw json.RawMessage) error {
	s.mu.RLock()
	d, known := s.defs[key]
	s.mu.RUnlock()
	if !known {
		return fmt.Errorf("%w: %s", ErrUnknownKey, key)
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return fmt.Errorf("%w: %s: null", ErrInvalidValue, key)
	}
	ptr := reflect.New(d.typ)
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(ptr.Interface()); err != nil || dec.More() {
		return fmt.Errorf("%w: %s: want %s", ErrInvalidValue, key, d.typ)
	}
	v := ptr.Elem().Interface()
	for _, validate := range d.validators {
		if err := validate(v); err != nil {
			return fmt.Errorf("%w: %s: %v", ErrInvalidValue, key, err)
		}
	}
	return nil
}

// SetJSON stores raw for key after Check.
func (s *Service) SetJSON(ctx context.Context, key string, raw json.RawMessage) error {
	if err := s.Check(key, raw); err != nil {
		return err
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		return fmt.Errorf("%w: %s", ErrInvalidValue, key)
	}
	return s.setRaw(ctx, key, compact.Bytes())
}

// GetRaw returns the JSON value of key (the default if unset).
func (s *Service) GetRaw(ctx context.Context, key string) (json.RawMessage, error) {
	return s.raw(ctx, key)
}

// raw returns the stored value for key, falling back to the default.
func (s *Service) raw(ctx context.Context, key string) (json.RawMessage, error) {
	s.mu.RLock()
	d, known := s.defs[key]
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
		v = d.raw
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
	return s.setRaw(ctx, key, b)
}

// setRaw persists the JSON value b for a registered key.
func (s *Service) setRaw(ctx context.Context, key string, b json.RawMessage) error {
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
