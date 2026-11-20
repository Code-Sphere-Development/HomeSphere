package settings

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestKeysSorted(t *testing.T) {
	s := newSvc(newDB(t))
	want := []string{"a.count", "a.flag", "a.name", "a.obj", "a.timeout"}
	if got := s.Keys(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Keys = %v, want %v", got, want)
	}
}

func TestSetJSONTypeChecked(t *testing.T) {
	ctx := context.Background()
	s := newSvc(newDB(t))
	s.Register("a.list", []string{})
	s.Register("a.pos", 2, Positive)
	bad := map[string]string{
		"a.count":   `"three"`,
		"a.list":    `[1,2]`,
		"a.flag":    `1`,
		"a.timeout": `2000000000`,
		"a.name":    `null`,
		"a.pos":     `0`,
	}
	for key, raw := range bad {
		if err := s.SetJSON(ctx, key, json.RawMessage(raw)); !errors.Is(err, ErrInvalidValue) {
			t.Errorf("%s = %s: err %v, want ErrInvalidValue", key, raw, err)
		}
	}
	if err := s.SetJSON(ctx, "nope", json.RawMessage(`1`)); !errors.Is(err, ErrUnknownKey) {
		t.Fatalf("unknown key: %v", err)
	}
	if err := s.SetJSON(ctx, "a.count", json.RawMessage(`1.5`)); !errors.Is(err, ErrInvalidValue) {
		t.Fatalf("fraction for int: %v", err)
	}
	if err := s.SetJSON(ctx, "a.list", json.RawMessage(`["x"]`)); err != nil {
		t.Fatal(err)
	}
	if err := s.SetJSON(ctx, "a.timeout", json.RawMessage(`"2s"`)); err != nil {
		t.Fatal(err)
	}
	if err := s.SetJSON(ctx, "a.timeout", json.RawMessage(`"zwei"`)); !errors.Is(err, ErrInvalidValue) {
		t.Fatalf("bad duration string: %v", err)
	}
	if raw, err := s.GetRaw(ctx, "a.timeout"); err != nil || string(raw) != `"2s"` {
		t.Fatalf("GetRaw duration %s %v", raw, err)
	}
	if d, _ := s.GetDuration(ctx, "a.timeout"); d != 2*time.Second {
		t.Fatalf("timeout %v", d)
	}
	var l []string
	if err := s.GetJSON(ctx, "a.list", &l); err != nil || len(l) != 1 || l[0] != "x" {
		t.Fatalf("list %v %v", l, err)
	}
	if err := s.Check("a.pos", json.RawMessage(`3`)); err != nil {
		t.Fatalf("Check valid: %v", err)
	}
	if raw, err := s.GetRaw(ctx, "a.list"); err != nil || string(raw) != `["x"]` {
		t.Fatalf("GetRaw %s %v", raw, err)
	}
}

func TestMinimumsAndDurationFormat(t *testing.T) {
	ctx := context.Background()
	s := New(newDB(t))
	s.Register("life", 720*time.Hour, MinDuration(time.Hour))
	s.Register("len", 10, MinInt(8))
	if raw, _ := s.GetRaw(ctx, "life"); string(raw) != `"720h"` {
		t.Fatalf("default life %s", raw)
	}
	for key, raw := range map[string]string{"life": `"59m"`, "len": `7`} {
		if err := s.SetJSON(ctx, key, json.RawMessage(raw)); !errors.Is(err, ErrInvalidValue) {
			t.Errorf("%s=%s: %v", key, raw, err)
		}
	}
	if err := s.SetJSON(ctx, "life", json.RawMessage(`"1h30m"`)); err != nil {
		t.Fatal(err)
	}
	if d, _ := s.GetDuration(ctx, "life"); d != 90*time.Minute {
		t.Fatalf("life %v", d)
	}
	if raw, _ := s.GetRaw(ctx, "life"); string(raw) != `"1h30m"` {
		t.Fatalf("life raw %s", raw)
	}
	for d, want := range map[time.Duration]string{15 * time.Minute: "15m", 90 * time.Second: "1m30s", 0: "0s", time.Second: "1s"} {
		if got := FormatDuration(d); got != want {
			t.Errorf("FormatDuration(%v) = %q, want %q", d, got, want)
		}
	}
}
