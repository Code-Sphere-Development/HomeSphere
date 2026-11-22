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
	"slices"
	"sort"
	"strings"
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

// MinInt is a Validator for integer settings: at least n.
func MinInt(n int) Validator {
	return func(v any) error {
		if x, ok := v.(int); !ok || x < n {
			return fmt.Errorf("must be at least %d", n)
		}
		return nil
	}
}

// MinDuration is a Validator for duration settings: at least d.
func MinDuration(d time.Duration) Validator {
	return func(v any) error {
		if x, ok := v.(time.Duration); !ok || x < d {
			return fmt.Errorf("must be at least %s", FormatDuration(d))
		}
		return nil
	}
}

var durationType = reflect.TypeOf(time.Duration(0))

// FormatDuration writes a duration as Go duration string without zero
// tails ("720h", "15m", "1m30s").
func FormatDuration(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = s[:len(s)-2]
	}
	if strings.HasSuffix(s, "h0m") {
		s = s[:len(s)-2]
	}
	return s
}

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

	hookMu   sync.Mutex
	onChange []func(key string)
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

// OnChange registers fn to be called after a value was written (key is
// the changed key) and after Reload (key is empty: any value may have
// changed). It runs on the writer's goroutine without the registry's lock
// held, so it may read settings.
func (s *Service) OnChange(fn func(key string)) {
	s.hookMu.Lock()
	defer s.hookMu.Unlock()
	s.onChange = append(s.onChange, fn)
}

func (s *Service) notify(key string) {
	s.hookMu.Lock()
	hooks := slices.Clone(s.onChange)
	s.hookMu.Unlock()
	for _, fn := range hooks {
		fn(key)
	}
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
// for an integer; durations as Go duration strings such as "15m") or a
// validator rejects it.
func (s *Service) Check(key string, raw json.RawMessage) error {
	_, err := s.decode(key, raw)
	return err
}

// decode checks raw (see Check) and returns the value to store.
func (s *Service) decode(key string, raw json.RawMessage) (json.RawMessage, error) {
	s.mu.RLock()
	d, known := s.defs[key]
	s.mu.RUnlock()
	if !known {
		return nil, fmt.Errorf("%w: %s", ErrUnknownKey, key)
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, fmt.Errorf("%w: %s: null", ErrInvalidValue, key)
	}
	var v any
	if d.typ == durationType {
		var str string
		if err := json.Unmarshal(raw, &str); err != nil {
			return nil, fmt.Errorf("%w: %s: want a duration such as \"15m\"", ErrInvalidValue, key)
		}
		dur, err := time.ParseDuration(str)
		if err != nil {
			return nil, fmt.Errorf("%w: %s: want a duration such as \"15m\"", ErrInvalidValue, key)
		}
		v = dur
	} else {
		ptr := reflect.New(d.typ)
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(ptr.Interface()); err != nil || dec.More() {
			return nil, fmt.Errorf("%w: %s: want %s", ErrInvalidValue, key, d.typ)
		}
		v = ptr.Elem().Interface()
	}
	for _, validate := range d.validators {
		if err := validate(v); err != nil {
			return nil, fmt.Errorf("%w: %s: %v", ErrInvalidValue, key, err)
		}
	}
	// Stored in the encoding GetJSON decodes (durations as nanoseconds).
	b, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrInvalidValue, key)
	}
	return b, nil
}

// SetJSON stores raw for key after Check. Durations are given as Go
// duration strings.
func (s *Service) SetJSON(ctx context.Context, key string, raw json.RawMessage) error {
	b, err := s.decode(key, raw)
	if err != nil {
		return err
	}
	return s.setRaw(ctx, key, b)
}

// GetRaw returns the JSON value of key (the default if unset) as SetJSON
// takes it: durations as Go duration strings ("720h").
func (s *Service) GetRaw(ctx context.Context, key string) (json.RawMessage, error) {
	v, err := s.raw(ctx, key)
	if err != nil {
		return nil, err
	}
	return s.InputValue(key, v)
}

// StoredValue checks raw (see Check) and returns it in the form it is
// stored in the settings table (durations as nanoseconds). For writing a
// value in a transaction of one's own (configuration import); call Reload
// after committing it.
func (s *Service) StoredValue(key string, raw json.RawMessage) (json.RawMessage, error) {
	return s.decode(key, raw)
}

// InputValue converts a value as stored in the settings table into the
// form SetJSON takes and GetRaw returns (durations as Go duration
// strings).
func (s *Service) InputValue(key string, stored json.RawMessage) (json.RawMessage, error) {
	s.mu.RLock()
	d, known := s.defs[key]
	s.mu.RUnlock()
	if !known {
		return nil, fmt.Errorf("%w: %s", ErrUnknownKey, key)
	}
	if d.typ != durationType {
		return stored, nil
	}
	var dur time.Duration
	if err := json.Unmarshal(stored, &dur); err != nil {
		return nil, fmt.Errorf("settings: decode %q: %w", key, err)
	}
	return json.Marshal(FormatDuration(dur))
}

// Reload forgets the cached values, so the next read loads them from the
// database (after values were written there directly).
func (s *Service) Reload() {
	s.mu.Lock()
	clear(s.cache)
	s.mu.Unlock()
	s.notify("")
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
	if err := s.writeRaw(ctx, key, b); err != nil {
		return err
	}
	s.notify(key)
	return nil
}

func (s *Service) writeRaw(ctx context.Context, key string, b json.RawMessage) error {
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
