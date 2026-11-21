package devices

import (
	"context"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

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
	if err := f.reg.ApplyStateFromPlugin(ctx, "p", "e1", AvailAvailable, "", raw(`{"on":true}`), t0); err != nil {
		t.Fatal(err)
	}
	if err := f.reg.ApplyStateFromPlugin(ctx, "p", "e1", AvailUnavailable, "", nil, t0.Add(time.Minute)); err != nil {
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
	if err := f.reg.ApplyStateFromPlugin(ctx, "p", "e1", AvailAvailable, "", raw(`{"on":true,"brightness":10}`), t0); err != nil {
		t.Fatal(err)
	}
	if s := f.state(t, c); !s.Pending {
		t.Fatalf("cleared too early: %+v", s)
	}
	// key missing: stays pending
	if err := f.reg.ApplyStateFromPlugin(ctx, "p", "e1", AvailAvailable, "", raw(`{"on":true}`), t0); err != nil {
		t.Fatal(err)
	}
	if s := f.state(t, c); !s.Pending {
		t.Fatalf("cleared with missing key: %+v", s)
	}
	// superset, numeric compare 50 == 50.0
	if err := f.reg.ApplyStateFromPlugin(ctx, "p", "e1", AvailAvailable, "", raw(`{"on":true,"brightness":50.0,"extra":1}`), t0.Add(time.Second)); err != nil {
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
	if err := f.reg.ApplyStateFromPlugin(context.Background(), "p", "e1", AvailAvailable, "", raw(`{"on":false}`), t0); err != nil {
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
	err := f.reg.ApplyStateFromPlugin(context.Background(), "p", "nope", AvailAvailable, "", nil, t0)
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
		if err := f.reg.ApplyStateFromPlugin(ctx, "p", ext, AvailAvailable, "", raw(`{"on":true}`), t0); err != nil {
			t.Fatal(err)
		}
	}
	other := f.capability(t, f.device(t, "Fremd", "", ""), "power", CapSwitch, "x1")
	f.exec(t, `UPDATE capability_sources SET plugin_id = 'q' WHERE capability_id = ?`, other)
	if err := f.reg.ApplyStateFromPlugin(ctx, "q", "x1", AvailAvailable, "", raw(`{"on":true}`), t0); err != nil {
		t.Fatal(err)
	}

	_, grp := f.group(t, "Alle", "", c1, c2)
	if s := f.state(t, grp); s.Availability != AvailAvailable {
		t.Fatalf("group before: %+v", s)
	}

	if err := f.reg.MarkPluginUnavailable(ctx, "p", t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if s := f.state(t, grp); s.Availability != AvailUnavailable {
		t.Fatalf("group not derived from its unavailable members: %+v", s)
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

func TestSetPluginAvailabilityBatch(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	const n = 2000
	// Seeded with SQL: this test measures marking, not ingestion.
	f.exec(t, `INSERT INTO devices (id, name, created_at) VALUES ('bridge', 'Bridge', ?)`, ts(t0))
	f.exec(t, `WITH RECURSIVE seq(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM seq WHERE i < ?)
		INSERT INTO capabilities (id, device_id, key, name, type) SELECT 'c' || i, 'bridge', 'k' || i, 'n' || i, 'switch' FROM seq`, n)
	f.exec(t, `INSERT INTO capability_sources (capability_id, plugin_id, external_device_id, external_capability_id)
		SELECT id, 'ha', 'bridge', 'e' || id FROM capabilities WHERE device_id = 'bridge'`)
	f.exec(t, `INSERT INTO capability_state (capability_id, availability, reported)
		SELECT id, 'available', '{"on":true}' FROM capabilities WHERE device_id = 'bridge'`)
	count := func(avail string) int {
		var c int
		if err := f.db.QueryRow(`SELECT COUNT(*) FROM capability_state WHERE availability = ? AND reported = '{"on":true}'`,
			avail).Scan(&c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	sub := f.bus.SubscribeWithStats(3*n, events.KindState)
	defer sub.Cancel()
	drain := func() int {
		got := 0
		for {
			select {
			case <-sub.C:
				got++
			default:
				return got
			}
		}
	}

	start := time.Now()
	if err := f.reg.MarkPluginUnavailable(ctx, "ha", t0); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("marking %d capabilities took %v", n, d)
	}
	if c := count("unavailable"); c != n {
		t.Fatalf("%d of %d unavailable", c, n)
	}
	if got := drain(); got != n {
		t.Fatalf("%d state events, want %d", got, n)
	}

	// Repeating changes nothing and publishes nothing.
	if err := f.reg.MarkPluginUnavailable(ctx, "ha", t0); err != nil {
		t.Fatal(err)
	}
	if got := drain(); got != 0 {
		t.Fatalf("%d events for an unchanged availability", got)
	}

	if err := f.reg.SetPluginAvailability(ctx, "ha", AvailUnknown, t0); err != nil {
		t.Fatal(err)
	}
	if c := count("unknown"); c != n {
		t.Fatalf("%d of %d unknown", c, n)
	}
	if err := f.reg.SetPluginAvailability(ctx, "ha", "off", t0); err == nil {
		t.Fatal("invalid availability accepted")
	}
	if ids, err := f.reg.SourcePlugins(ctx); err != nil || len(ids) != 1 || ids[0] != "ha" {
		t.Fatalf("source plugins %v %v", ids, err)
	}
}

func TestApplyStateStoresReason(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	c := f.capability(t, f.device(t, "Lampe", "", ""), "power", CapSwitch, "e1")
	if err := f.reg.ApplyStateFromPlugin(ctx, "p", "e1", AvailUnavailable, "no_response", nil, t0); err != nil {
		t.Fatal(err)
	}
	if got := f.state(t, c).AvailabilityReason; got != "no_response" {
		t.Fatalf("reason %q", got)
	}
	if err := f.reg.ApplyStateFromPlugin(ctx, "p", "e1", AvailAvailable, "", raw(`{"on":true}`), t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got := f.state(t, c).AvailabilityReason; got != "" {
		t.Fatalf("reason after available %q", got)
	}
	// A reason reported together with available is dropped.
	if err := f.reg.ApplyStateFromPlugin(ctx, "p", "e1", AvailAvailable, "no_response", nil, t0.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got := f.state(t, c).AvailabilityReason; got != "" {
		t.Fatalf("reason with available %q", got)
	}
}

func TestApplyStateReasonKeepsValue(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	c := f.capability(t, f.device(t, "Lampe", "", ""), "power", CapSwitch, "e1")
	if err := f.reg.ApplyStateFromPlugin(ctx, "p", "e1", AvailAvailable, "", raw(`{"on":true}`), t0); err != nil {
		t.Fatal(err)
	}
	if err := f.reg.ApplyStateFromPlugin(ctx, "p", "e1", AvailUnavailable, "bridge_offline", nil, t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	s := f.state(t, c)
	if string(s.Reported) != `{"on":true}` || s.AvailabilityReason != "bridge_offline" {
		t.Fatalf("state %s / %q", s.Reported, s.AvailabilityReason)
	}
}

func TestEventPublishesDeviceEvent(t *testing.T) {
	f := newFixture(t)
	ch, cancel := f.bus.Subscribe(8, events.KindDeviceEvent)
	defer cancel()
	dev := f.device(t, "Taster", "", "")
	c := f.capability(t, dev, "button", CapEvent, "e1")
	if err := f.reg.ApplyStateFromPlugin(context.Background(), "p", "e1", AvailAvailable, "", raw(`{"event":"double_press","seq":1}`), t0); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-ch:
		de, ok := ev.Payload.(DeviceEvent)
		if !ok || de.CapabilityID != c || de.DeviceID != dev || de.Event != "double_press" || de.Seq != 1 || !de.At.Equal(t0) {
			t.Fatalf("payload %+v", ev.Payload)
		}
	case <-time.After(time.Second):
		t.Fatal("no device event")
	}
	select {
	case ev := <-ch:
		t.Fatalf("second event %+v", ev.Payload)
	default:
	}
}

func TestEventSameNameTwice(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	ch, cancel := f.bus.Subscribe(8, events.KindDeviceEvent)
	defer cancel()
	f.capability(t, f.device(t, "Taster", "", ""), "button", CapEvent, "e1")
	for i, rep := range []string{`{"event":"press","seq":1}`, `{"event":"press","seq":2}`, `{"event":"press","seq":2}`} {
		if err := f.reg.ApplyStateFromPlugin(ctx, "p", "e1", AvailAvailable, "", raw(rep), t0.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	// An availability-only report and a report without event publish nothing.
	if err := f.reg.ApplyStateFromPlugin(ctx, "p", "e1", AvailUnavailable, "no_response", nil, t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := f.reg.ApplyStateFromPlugin(ctx, "p", "e1", AvailAvailable, "", raw(`{"battery":80}`), t0.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	var seqs []int64
	for len(ch) > 0 {
		seqs = append(seqs, (<-ch).Payload.(DeviceEvent).Seq)
	}
	if len(seqs) != 2 || seqs[0] != 1 || seqs[1] != 2 {
		t.Fatalf("seqs %v, want [1 2]", seqs)
	}
}

func TestEventOnlyForEventCapabilities(t *testing.T) {
	f := newFixture(t)
	ch, cancel := f.bus.Subscribe(8, events.KindDeviceEvent)
	defer cancel()
	f.capability(t, f.device(t, "Lampe", "", ""), "power", CapSwitch, "e1")
	if err := f.reg.ApplyStateFromPlugin(context.Background(), "p", "e1", AvailAvailable, "", raw(`{"event":"press","seq":1}`), t0); err != nil {
		t.Fatal(err)
	}
	if len(ch) != 0 {
		t.Fatal("device event for a switch")
	}
}

func TestApplyStateReasonBounded(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	c := f.capability(t, f.device(t, "Lampe", "", ""), "power", CapSwitch, "e1")
	apply := func(reason string) string {
		t.Helper()
		if err := f.reg.ApplyStateFromPlugin(ctx, "p", "e1", AvailUnavailable, reason, nil, t0); err != nil {
			t.Fatal(err)
		}
		return f.state(t, c).AvailabilityReason
	}
	if got := apply(strings.Repeat("ä", 5000)); got != strings.Repeat("ä", 200) {
		t.Fatalf("oversized reason: %d runes", utf8.RuneCountInString(got))
	}
	if got := apply("  no\x00_re\nsponse\x1b[0m\t "); got != "no_response[0m" {
		t.Fatalf("control chars: %q", got)
	}
	got := apply("bad\xff\xfeutf8")
	if !utf8.ValidString(got) || got != "badutf8" {
		t.Fatalf("invalid utf-8: %q", got)
	}
	if got := apply("\x00 \n"); got != "" {
		t.Fatalf("only control chars: %q", got)
	}
	if got := apply("no_\u202eesnopser\u202c\u200b\ufeff"); got != "no_esnopser" {
		t.Fatalf("format (bidi) chars: %q", got)
	}
}
