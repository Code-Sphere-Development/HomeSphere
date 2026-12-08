package devices

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"smarthome/internal/events"
	"smarthome/internal/store"
)

func (f *fixture) lastSeen(t *testing.T, capID string) time.Time {
	t.Helper()
	var s sql.NullString
	if err := f.db.QueryRow(`SELECT last_seen_at FROM capability_state WHERE capability_id = ?`, capID).Scan(&s); err != nil {
		t.Fatal(err)
	}
	if !s.Valid {
		return time.Time{}
	}
	at, err := store.ParseTime(s.String)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

// A batch applies every report in order in one transaction and publishes
// the same events as single reports would: the capability's state, its
// groups', and device events of event capabilities, each one.
func TestApplyStatesBatch(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	states, cancel := f.bus.Subscribe(64, events.KindState)
	defer cancel()
	devEvents, cancel2 := f.bus.Subscribe(64, events.KindDeviceEvent)
	defer cancel2()

	l1 := f.capability(t, f.device(t, "L1", "", ""), "power", CapSwitch, "l1")
	l2 := f.capability(t, f.device(t, "L2", "", ""), "power", CapSwitch, "l2")
	_, gc := f.group(t, "G", "", l1, l2)
	btn := f.capability(t, f.device(t, "Taster", "", ""), "button", CapEvent, "b1")
	for len(states) > 0 { // group creation may announce its state
		<-states
	}

	errs, err := f.reg.ApplyStatesFromPlugin(ctx, "p", []PluginStateUpdate{
		{ExternalCapabilityID: "l1", Availability: AvailAvailable, Reported: raw(`{"on":true}`), At: t0},
		{ExternalCapabilityID: "nope", Availability: AvailAvailable, Reported: raw(`{"on":true}`), At: t0},
		{ExternalCapabilityID: "b1", Availability: AvailAvailable, Reported: raw(`{"event":"press","seq":1}`), At: t0},
		{ExternalCapabilityID: "l2", Availability: "bogus", At: t0},
		{ExternalCapabilityID: "b1", Availability: AvailAvailable, Reported: raw(`{"event":"press","seq":2}`), At: t0.Add(time.Second)},
		{ExternalCapabilityID: "l2", Availability: AvailAvailable, Reported: raw(`{"on":false}`), At: t0},
	})
	if err != nil {
		t.Fatal(err)
	}
	if errs[0] != nil || !errors.Is(errs[1], ErrNotFound) || errs[2] != nil || !errors.Is(errs[3], ErrInvalid) || errs[4] != nil || errs[5] != nil {
		t.Fatalf("errors %v", errs)
	}
	if s := f.state(t, l1); string(s.Reported) != `{"on":true}` || s.Availability != AvailAvailable {
		t.Fatalf("l1 %+v", s)
	}
	if s := f.state(t, l2); string(s.Reported) != `{"on":false}` {
		t.Fatalf("l2 %+v", s)
	}
	if g, _ := f.groupState(t, gc); !g.On || g.OnCount != 1 {
		t.Fatalf("group %+v", g)
	}
	var order []string
	for len(states) > 0 {
		order = append(order, (<-states).Payload.(StateEvent).CapabilityID)
	}
	// l1, group (l1 on), b1, b1, l2 (the group stays on: no event).
	want := []string{l1, gc, btn, btn, l2}
	if len(order) != len(want) {
		t.Fatalf("state events %v, want %v", order, want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("state events %v, want %v", order, want)
		}
	}
	var seqs []int64
	for len(devEvents) > 0 {
		seqs = append(seqs, (<-devEvents).Payload.(DeviceEvent).Seq)
	}
	if len(seqs) != 2 || seqs[0] != 1 || seqs[1] != 2 {
		t.Fatalf("device events %v", seqs)
	}
}

// A report that changes nothing is not written and publishes nothing; only
// last_seen_at moves, at most once per LastSeenRefresh. A change, a value
// for a pending desired state and an unavailable report are always applied.
func TestApplyStatesSkipsUnchanged(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	c := f.capability(t, f.device(t, "Sensor", "", ""), "temp", CapSensor, "s1")
	apply := func(avail Availability, reason, rep string, at time.Time) {
		t.Helper()
		var r []byte
		if rep != "" {
			r = raw(rep)
		}
		errs, err := f.reg.ApplyStatesFromPlugin(ctx, "p", []PluginStateUpdate{
			{ExternalCapabilityID: "s1", Availability: avail, Reason: reason, Reported: r, At: at}})
		if err != nil || errs[0] != nil {
			t.Fatalf("apply: %v %v", err, errs)
		}
	}
	apply(AvailAvailable, "", `{"value":21}`, t0)
	ch, cancel := f.bus.Subscribe(16, events.KindState)
	defer cancel()
	expectEvents := func(n int) {
		t.Helper()
		if len(ch) != n {
			t.Fatalf("%d state events, want %d", len(ch), n)
		}
		for len(ch) > 0 {
			<-ch
		}
	}

	apply(AvailAvailable, "", `{"value":21}`, t0.Add(10*time.Second))
	expectEvents(0)
	if s := f.state(t, c); !s.ReportedAt.Equal(t0) {
		t.Fatalf("reported_at moved: %v", s.ReportedAt)
	}
	if got := f.lastSeen(t, c); !got.Equal(t0) {
		t.Fatalf("last_seen_at %v, want throttled at %v", got, t0)
	}
	apply(AvailAvailable, "", "", t0.Add(20*time.Second)) // availability only: unchanged too
	expectEvents(0)
	apply(AvailAvailable, "", `{"value":21}`, t0.Add(LastSeenRefresh))
	expectEvents(0)
	if got := f.lastSeen(t, c); !got.Equal(t0.Add(LastSeenRefresh)) {
		t.Fatalf("last_seen_at %v not refreshed", got)
	}

	apply(AvailAvailable, "", `{"value":22}`, t0.Add(2*LastSeenRefresh))
	expectEvents(1)
	apply(AvailUnknown, "", `{"value":22}`, t0.Add(2*LastSeenRefresh+time.Second))
	expectEvents(1)
	apply(AvailUnavailable, "", "", t0.Add(2*LastSeenRefresh+2*time.Second))
	expectEvents(1)
	apply(AvailUnavailable, "", "", t0.Add(2*LastSeenRefresh+3*time.Second)) // unavailable: always written
	expectEvents(1)
	if got := f.lastSeen(t, c); !got.Equal(t0.Add(2*LastSeenRefresh + 3*time.Second)) {
		t.Fatalf("unavailable report did not set last_seen_at: %v", got)
	}
	apply(AvailAvailable, "", `{"value":22}`, t0.Add(3*LastSeenRefresh))
	expectEvents(1)

	// A pending desired state: the same value confirms (clears) it.
	if _, err := f.reg.setDesired(ctx, c, raw(`{"value":22}`), t0.Add(3*LastSeenRefresh)); err != nil {
		t.Fatal(err)
	}
	apply(AvailAvailable, "", `{"value":22}`, t0.Add(3*LastSeenRefresh+time.Second))
	expectEvents(1)
	if s := f.state(t, c); s.Pending {
		t.Fatalf("desired not cleared: %+v", s)
	}

	// The single-report API keeps writing every report.
	if err := f.reg.ApplyStateFromPlugin(ctx, "p", "s1", AvailAvailable, "", raw(`{"value":22}`), t0.Add(4*LastSeenRefresh)); err != nil {
		t.Fatal(err)
	}
	expectEvents(1)
}

// Repeating an event report with the same seq is no new event; with a new
// seq it is, even right after (never treated as unchanged).
func TestApplyStatesEventRepeat(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.capability(t, f.device(t, "Taster", "", ""), "button", CapEvent, "b1")
	ch, cancel := f.bus.Subscribe(16, events.KindDeviceEvent)
	defer cancel()
	for _, rep := range []string{`{"event":"press","seq":1}`, `{"event":"press","seq":1}`, `{"event":"press","seq":2}`} {
		if _, err := f.reg.ApplyStatesFromPlugin(ctx, "p", []PluginStateUpdate{
			{ExternalCapabilityID: "b1", Availability: AvailAvailable, Reported: raw(rep), At: t0}}); err != nil {
			t.Fatal(err)
		}
	}
	if len(ch) != 2 {
		t.Fatalf("%d device events, want 2", len(ch))
	}
}
