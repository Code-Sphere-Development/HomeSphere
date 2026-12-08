package devices

import (
	"context"
	"testing"
	"time"
)

// ResetStalePluginUnavailable only touches what became unavailable before
// the new session started: an unavailable the plugin reported itself in
// the new session and other states stay.
func TestResetStalePluginUnavailable(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	d := f.device(t, "Geraet", "", "")
	stale := f.capability(t, d, "run", CapButton, "e1")
	own := f.capability(t, d, "power", CapSwitch, "e2")
	ok := f.capability(t, d, "light", CapLight, "e3")
	for _, ext := range []string{"e1", "e2", "e3"} {
		if err := f.reg.ApplyStateFromPlugin(ctx, "p", ext, AvailAvailable, "", raw(`{}`), t0); err != nil {
			t.Fatal(err)
		}
	}
	// The session ended: the core marks all unavailable (no reason).
	if err := f.reg.SetPluginAvailability(ctx, "p", AvailUnavailable, t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	// New session at +2min: the plugin reports e3 available and e2
	// unavailable (with a reason) before/after Ready.
	start := t0.Add(2 * time.Minute)
	if err := f.reg.ApplyStateFromPlugin(ctx, "p", "e3", AvailAvailable, "", raw(`{}`), start.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := f.reg.ApplyStateFromPlugin(ctx, "p", "e2", AvailUnavailable, "auth_failed", nil, start.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := f.reg.ResetStalePluginUnavailable(ctx, "p", start, start.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if s := f.state(t, stale); s.Availability != AvailUnknown {
		t.Fatalf("stale: %+v", s)
	}
	if s := f.state(t, own); s.Availability != AvailUnavailable || s.AvailabilityReason != "auth_failed" {
		t.Fatalf("own unavailable overridden: %+v", s)
	}
	if s := f.state(t, ok); s.Availability != AvailAvailable {
		t.Fatalf("available touched: %+v", s)
	}
}
