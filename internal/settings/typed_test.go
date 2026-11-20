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
		"a.timeout": `"5s"`,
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
	if err := s.SetJSON(ctx, "a.timeout", json.RawMessage(`2000000000`)); err != nil {
		t.Fatal(err)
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
