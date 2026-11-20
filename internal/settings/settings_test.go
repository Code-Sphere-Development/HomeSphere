package settings

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"smarthome/internal/store"
)

func newDB(t *testing.T) *store.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	return db
}

func newSvc(db *store.DB) *Service {
	s := New(db)
	s.Register("a.name", "default")
	s.Register("a.count", 3)
	s.Register("a.timeout", 5*time.Second)
	s.Register("a.flag", true)
	s.Register("a.obj", map[string]any{"x": 1})
	return s
}

func TestDefaultReturnedWhenUnset(t *testing.T) {
	ctx := context.Background()
	s := newSvc(newDB(t))
	if v, err := s.GetString(ctx, "a.name"); err != nil || v != "default" {
		t.Fatalf("string %q %v", v, err)
	}
	if v, err := s.GetInt(ctx, "a.count"); err != nil || v != 3 {
		t.Fatalf("int %d %v", v, err)
	}
	if v, err := s.GetDuration(ctx, "a.timeout"); err != nil || v != 5*time.Second {
		t.Fatalf("duration %v %v", v, err)
	}
	if v, err := s.GetBool(ctx, "a.flag"); err != nil || !v {
		t.Fatalf("bool %v %v", v, err)
	}
	var o map[string]any
	if err := s.GetJSON(ctx, "a.obj", &o); err != nil || o["x"].(float64) != 1 {
		t.Fatalf("json %v %v", o, err)
	}
}

func TestSetPersistsAcrossServices(t *testing.T) {
	ctx := context.Background()
	db := newDB(t)
	s := newSvc(db)
	if err := s.Set(ctx, "a.name", "hello"); err != nil {
		t.Fatal(err)
	}
	if err := s.Set(ctx, "a.timeout", 90*time.Second); err != nil {
		t.Fatal(err)
	}
	// takes effect immediately without restart
	if v, _ := s.GetString(ctx, "a.name"); v != "hello" {
		t.Fatalf("cache not updated: %q", v)
	}
	s2 := newSvc(db)
	if v, _ := s2.GetString(ctx, "a.name"); v != "hello" {
		t.Fatalf("not persisted: %q", v)
	}
	if v, _ := s2.GetDuration(ctx, "a.timeout"); v != 90*time.Second {
		t.Fatalf("duration not persisted: %v", v)
	}
}

func TestUnknownKeyRejected(t *testing.T) {
	ctx := context.Background()
	s := newSvc(newDB(t))
	if err := s.Set(ctx, "nope", 1); !errors.Is(err, ErrUnknownKey) {
		t.Fatalf("set: %v", err)
	}
	if _, err := s.GetString(ctx, "nope"); !errors.Is(err, ErrUnknownKey) {
		t.Fatalf("get: %v", err)
	}
}

func TestConcurrentGetSet(t *testing.T) {
	ctx := context.Background()
	db := newDB(t)
	for round := 0; round < 50; round++ {
		s := newSvc(db) // fresh cache each round: Gets hit the miss path
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, _ = s.GetInt(ctx, "a.count")
			}()
		}
		wg.Add(1)
		go func(v int) {
			defer wg.Done()
			if err := s.Set(ctx, "a.count", v); err != nil {
				t.Error(err)
			}
		}(100 + round)
		wg.Wait()
		got, _ := s.GetInt(ctx, "a.count")
		var stored string
		if err := db.QueryRow(`SELECT value FROM settings WHERE key='a.count'`).Scan(&stored); err != nil {
			t.Fatal(err)
		}
		if want := 100 + round; got != want || stored != fmt.Sprint(want) {
			t.Fatalf("round %d: cache=%d db=%s", round, got, stored)
		}
	}
}
