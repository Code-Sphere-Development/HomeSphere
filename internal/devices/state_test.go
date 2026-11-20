package devices

import (
	"context"
	"testing"
	"time"

	"smarthome/internal/events"
)

var t0 = time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

func (f *fixture) state(t *testing.T, capID string) CapState {
	t.Helper()
	s, err := f.reg.State(context.Background(), capID)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestUnavailableIsNeverOff(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	c := f.capability(t, f.device(t, "Lampe", "", ""), "power", CapSwitch, "e1")
	if err := f.reg.ApplyStateFromPlugin(ctx, "p", "e1", AvailAvailable, raw(`{"on":true}`), t0); err != nil {
		t.Fatal(err)
	}
	if err := f.reg.ApplyStateFromPlugin(ctx, "p", "e1", AvailUnavailable, nil, t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	s := f.state(t, c)
	if s.Availability != AvailUnavailable || string(s.Reported) != `{"on":true}` {
		t.Fatalf("state %+v", s)
	}
	if s.ReportedAt == nil || !s.ReportedAt.Equal(t0) {
		t.Fatalf("reported_at moved: %v", s.ReportedAt)
	}
}

func TestDesiredClearedWhenReportedMatches(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	c := f.capability(t, f.device(t, "Lampe", "", ""), "light", CapLight, "e1")
	if _, err := f.reg.setDesired(ctx, c, raw(`{"on":true,"brightness":50}`), t0); err != nil {
		t.Fatal(err)
	}
	if s := f.state(t, c); !s.Pending || s.DesiredAt == nil {
		t.Fatalf("want pending: %+v", s)
	}
	// differs: stays pending
	if err := f.reg.ApplyStateFromPlugin(ctx, "p", "e1", AvailAvailable, raw(`{"on":true,"brightness":10}`), t0); err != nil {
		t.Fatal(err)
	}
	if s := f.state(t, c); !s.Pending {
		t.Fatalf("cleared too early: %+v", s)
	}
	// key missing: stays pending
	if err := f.reg.ApplyStateFromPlugin(ctx, "p", "e1", AvailAvailable, raw(`{"on":true}`), t0); err != nil {
		t.Fatal(err)
	}
	if s := f.state(t, c); !s.Pending {
		t.Fatalf("cleared with missing key: %+v", s)
	}
	// superset, numeric compare 50 == 50.0
	if err := f.reg.ApplyStateFromPlugin(ctx, "p", "e1", AvailAvailable, raw(`{"on":true,"brightness":50.0,"extra":1}`), t0.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	s := f.state(t, c)
	if s.Pending || s.Desired != nil || s.DesiredAt != nil {
		t.Fatalf("not cleared: %+v", s)
	}
}

func TestApplyStatePublishesEvent(t *testing.T) {
	f := newFixture(t)
	ch, cancel := f.bus.Subscribe(4, events.KindState)
	defer cancel()
	dev := f.device(t, "Lampe", "", "")
	c := f.capability(t, dev, "power", CapSwitch, "e1")
	if err := f.reg.ApplyStateFromPlugin(context.Background(), "p", "e1", AvailAvailable, raw(`{"on":false}`), t0); err != nil {
		t.Fatal(err)
	}
	ev := <-ch
	se, ok := ev.Payload.(StateEvent)
	if !ok || se.CapabilityID != c || se.DeviceID != dev || se.State.Availability != AvailAvailable {
		t.Fatalf("payload %+v", ev.Payload)
	}
}

func TestApplyStateUnknownSource(t *testing.T) {
	f := newFixture(t)
	err := f.reg.ApplyStateFromPlugin(context.Background(), "p", "nope", AvailAvailable, nil, t0)
	if err == nil {
		t.Fatal("want error")
	}
}

func TestReportedSatisfiesDesired(t *testing.T) {
	cases := []struct {
		d, r string
		want bool
	}{
		{`{"a":1}`, `{"a":1}`, true},
		{`{"a":1}`, `{"a":1.0,"b":2}`, true},
		{`{"a":1}`, `{"a":2}`, false},
		{`{"a":1}`, `{}`, false},
		{`{"a":{"x":1}}`, `{"a":{"x":1}}`, true},
		{`"on"`, `"on"`, true},
		{`"on"`, `"off"`, false},
		{`{"a":1}`, `"x"`, false},
		{`{}`, `{"a":1}`, true},
	}
	for _, c := range cases {
		if got := reportedSatisfiesDesired(raw(c.d), raw(c.r)); got != c.want {
			t.Errorf("desired %s reported %s: got %v", c.d, c.r, got)
		}
	}
}

func TestMarkPluginUnavailable(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	d := f.device(t, "Lampe", "", "")
	c1 := f.capability(t, d, "power", CapSwitch, "e1")
	c2 := f.capability(t, d, "light", CapLight, "e2")
	for _, ext := range []string{"e1", "e2"} {
		if err := f.reg.ApplyStateFromPlugin(ctx, "p", ext, AvailAvailable, raw(`{"on":true}`), t0); err != nil {
			t.Fatal(err)
		}
	}
	other := f.capability(t, f.device(t, "Fremd", "", ""), "power", CapSwitch, "x1")
	f.exec(t, `UPDATE capability_sources SET plugin_id = 'q' WHERE capability_id = ?`, other)
	if err := f.reg.ApplyStateFromPlugin(ctx, "q", "x1", AvailAvailable, raw(`{"on":true}`), t0); err != nil {
		t.Fatal(err)
	}

	if err := f.reg.MarkPluginUnavailable(ctx, "p", t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	for _, c := range []string{c1, c2} {
		if s := f.state(t, c); s.Availability != AvailUnavailable || string(s.Reported) != `{"on":true}` {
			t.Fatalf("%s: %+v", c, s)
		}
	}
	if s := f.state(t, other); s.Availability != AvailAvailable {
		t.Fatalf("other plugin touched: %+v", s)
	}
}
