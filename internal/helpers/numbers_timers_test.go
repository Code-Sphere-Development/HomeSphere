package helpers

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/events"
	"smarthome/internal/policy"
	"smarthome/internal/store"
)

func (f *fixture) ext(t *testing.T, ext string) string {
	t.Helper()
	id, err := f.reg.CapabilityBySource(context.Background(), devices.HelpersPluginID, ext)
	if err != nil {
		t.Fatalf("capability %s: %v", ext, err)
	}
	return id
}

func (f *fixture) admin(t *testing.T, name string) policy.Actor {
	t.Helper()
	a := f.user(t, name)
	if _, err := f.pst.Create(context.Background(), policy.Grant{UserID: a.UserID, Target: policy.TargetAll, Level: policy.LevelControl}); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestNumberIsADevice(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	v := 52.0
	n, err := f.svc.CreateNumber(ctx, NumberInput{Name: "Komfort", Min: 16, Max: 24, Step: 0.5, Unit: "°C", Value: &v})
	if err != nil {
		t.Fatal(err)
	}
	if n.Value != 24 { // above max: the nearest value
		t.Fatalf("initial value %v", n.Value)
	}
	id := f.ext(t, NumberExternalID(n.ID))
	c, err := f.reg.GetCapability(ctx, id)
	if err != nil || c.Type != devices.CapNumber {
		t.Fatalf("capability %+v %v", c, err)
	}
	var attrs map[string]any
	if err := json.Unmarshal(c.Attributes, &attrs); err != nil || attrs["min"] != 16.0 || attrs["max"] != 24.0 || attrs["step"] != 0.5 || attrs["unit"] != "°C" {
		t.Fatalf("attributes %s %v", c.Attributes, err)
	}
	dev, _ := f.reg.GetDevice(ctx, c.DeviceID)
	if dev.Name != "Zahl: Komfort" {
		t.Fatalf("device %q", dev.Name)
	}
	if st := f.state(t, id); string(st.Reported) != `{"value":24}` || st.Availability != devices.AvailAvailable {
		t.Fatalf("state %+v", st)
	}
	// The default start is the minimum, the default step 1.
	d, err := f.svc.CreateNumber(ctx, NumberInput{Name: "Zähler", Min: 0, Max: 10})
	if err != nil || d.Value != 0 || d.Step != 1 || d.Unit != "" {
		t.Fatalf("defaults %+v %v", d, err)
	}
}

func TestNumberCommands(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	anna := f.user(t, "anna")
	n, err := f.svc.CreateNumber(ctx, NumberInput{Name: "Absenk", Min: 10, Max: 20, Step: 0.5})
	if err != nil {
		t.Fatal(err)
	}
	id := f.ext(t, NumberExternalID(n.ID))
	if _, err := f.pst.Create(ctx, policy.Grant{UserID: anna.UserID, Target: policy.TargetCapability, TargetID: id, Level: policy.LevelControl}); err != nil {
		t.Fatal(err)
	}
	set := func(v float64) error {
		_, err := f.reg.Execute(ctx, anna, id, devices.Command{Name: "set_value", Args: map[string]any{"value": v}}, devices.ExecOptions{})
		return err
	}
	// A value between two grid points moves to the nearest one.
	if err := set(17.3); err != nil {
		t.Fatal(err)
	}
	if st := f.state(t, id); string(st.Reported) != `{"value":17.5}` {
		t.Fatalf("snapped to %s", st.Reported)
	}
	if v, _ := f.svc.Number(ctx, n.ID); v.Value != 17.5 {
		t.Fatalf("stored %v", v.Value)
	}
	// Out of range is refused and changes nothing.
	if err := set(25); err == nil {
		t.Fatal("a value above max was accepted")
	}
	if err := set(9.9); err == nil {
		t.Fatal("a value below min was accepted")
	}
	if v, _ := f.svc.Number(ctx, n.ID); v.Value != 17.5 {
		t.Fatalf("value after refused commands %v", v.Value)
	}
	// Another command is no command of a number.
	if _, err := f.reg.Execute(ctx, anna, id, devices.Command{Name: "turn_on"}, devices.ExecOptions{}); err == nil {
		t.Fatal("turn_on accepted")
	}
	// Rights apply as for every capability.
	bob := f.user(t, "bob")
	if _, err := f.reg.Execute(ctx, bob, id, devices.Command{Name: "set_value", Args: map[string]any{"value": 12.0}}, devices.ExecOptions{}); err == nil {
		t.Fatal("a user without a right set the number")
	}
	// Survives a restart.
	f.restart(t)
	if st := f.state(t, id); string(st.Reported) != `{"value":17.5}` {
		t.Fatalf("after restart %s", st.Reported)
	}
}

func TestNumberValidationAndUpdate(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	nan := func() float64 { z := 0.0; return z / z }()
	for name, in := range map[string]NumberInput{
		"empty name":    {Name: " ", Min: 0, Max: 1},
		"min = max":     {Name: "x", Min: 1, Max: 1},
		"min > max":     {Name: "x", Min: 2, Max: 1},
		"negative step": {Name: "x", Min: 0, Max: 1, Step: -1},
		"too many":      {Name: "x", Min: 0, Max: 1e9, Step: 0.0001},
		"long unit":     {Name: "x", Min: 0, Max: 1, Unit: strings.Repeat("u", 17)},
		"nan":           {Name: "x", Min: nan, Max: 1},
		"huge":          {Name: "x", Min: 0, Max: 1e13},
	} {
		if _, err := f.svc.CreateNumber(ctx, in); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	a, err := f.svc.CreateNumber(ctx, NumberInput{Name: "Zeta", Min: 0, Max: 100, Step: 10})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.CreateNumber(ctx, NumberInput{Name: "zeta", Min: 0, Max: 1}); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate name: %v", err)
	}
	if _, err := f.svc.CreateNumber(ctx, NumberInput{Name: "alpha", Min: 0, Max: 1}); err != nil {
		t.Fatal(err)
	}
	list, _ := f.svc.Numbers(ctx)
	if len(list) != 2 || list[0].Name != "alpha" || list[1].Name != "Zeta" {
		t.Fatalf("sorted by name: %+v", list)
	}
	// Narrower bounds move the value inside; the state is reported again.
	if _, err := f.reg.Execute(ctx, f.admin(t, "root"), f.ext(t, NumberExternalID(a.ID)), devices.Command{Name: "set_value", Args: map[string]any{"value": 90.0}}, devices.ExecOptions{}); err != nil {
		t.Fatal(err)
	}
	max, name, unit := 50.0, "Eta", "%"
	got, err := f.svc.UpdateNumber(ctx, a.ID, NumberPatch{Max: &max, Name: &name, Unit: &unit})
	if err != nil || got.Value != 50 || got.Name != "Eta" || got.Unit != "%" {
		t.Fatalf("update: %+v %v", got, err)
	}
	if st := f.state(t, f.ext(t, NumberExternalID(a.ID))); string(st.Reported) != `{"value":50}` {
		t.Fatalf("state after update %s", st.Reported)
	}
	badMax := -5.0
	if _, err := f.svc.UpdateNumber(ctx, a.ID, NumberPatch{Max: &badMax}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("max below min: %v", err)
	}
	if _, err := f.svc.UpdateNumber(ctx, "nope", NumberPatch{Name: &name}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update unknown: %v", err)
	}
	if err := f.svc.DeleteNumber(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.DeleteNumber(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}

// timerEvents collects the events of the timer's event capability.
func (f *fixture) timerEvents(t *testing.T) (get func() []devices.DeviceEvent) {
	t.Helper()
	sub := f.bus.SubscribeWithStats(64, events.KindDeviceEvent)
	t.Cleanup(sub.Cancel)
	var got []devices.DeviceEvent
	return func() []devices.DeviceEvent {
		for {
			select {
			case ev := <-sub.C:
				got = append(got, ev.Payload.(devices.DeviceEvent))
			case <-time.After(30 * time.Millisecond):
				return got
			}
		}
	}
}

func TestTimerIsADevice(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	tm, err := f.svc.CreateTimer(ctx, "Waschmaschine", 5400)
	if err != nil {
		t.Fatal(err)
	}
	if tm.State != TimerIdle || tm.RemainingSeconds != 0 || tm.FinishesAt != nil {
		t.Fatalf("new timer %+v", tm)
	}
	id := f.ext(t, TimerExternalID(tm.ID))
	c, err := f.reg.GetCapability(ctx, id)
	if err != nil || c.Type != devices.CapSelect {
		t.Fatalf("state capability %+v %v", c, err)
	}
	ev, err := f.reg.GetCapability(ctx, f.ext(t, TimerEventExternalID(tm.ID)))
	if err != nil || ev.Type != devices.CapEvent || ev.DeviceID != c.DeviceID {
		t.Fatalf("event capability %+v %v", ev, err)
	}
	dev, _ := f.reg.GetDevice(ctx, c.DeviceID)
	if dev.Name != "Timer: Waschmaschine" {
		t.Fatalf("device %q", dev.Name)
	}
	if st := f.state(t, id); !strings.Contains(string(st.Reported), `"option":"idle"`) || !strings.Contains(string(st.Reported), `"duration":5400`) {
		t.Fatalf("state %s", st.Reported)
	}
}

func TestTimerRunsOutAndEmitsFinished(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	tm, _ := f.svc.CreateTimer(ctx, "Ei", 600)
	evID := f.ext(t, TimerEventExternalID(tm.ID))
	got := f.timerEvents(t)
	if _, err := f.svc.StartTimer(ctx, tm.ID, 0); err != nil {
		t.Fatal(err)
	}
	v, _ := f.svc.Timer(ctx, tm.ID)
	if v.State != TimerActive || v.RemainingSeconds != 600 || v.FinishesAt == nil || !v.FinishesAt.Equal(f.clock.Now().Add(10*time.Minute)) {
		t.Fatalf("started %+v", v)
	}
	f.clock.Advance(4*time.Minute + 30*time.Second)
	if v, _ = f.svc.Timer(ctx, tm.ID); v.RemainingSeconds != 330 {
		t.Fatalf("remaining %d", v.RemainingSeconds)
	}
	if len(got()) != 0 {
		t.Fatal("event before the time was up")
	}
	f.clock.Advance(5*time.Minute + 30*time.Second)
	evs := got()
	if len(evs) != 1 || evs[0].CapabilityID != evID || evs[0].Event != TimerEventFinished {
		t.Fatalf("events %+v", evs)
	}
	if v, _ = f.svc.Timer(ctx, tm.ID); v.State != TimerIdle || v.RemainingSeconds != 0 {
		t.Fatalf("after run-out %+v", v)
	}
	if st := f.state(t, f.ext(t, TimerExternalID(tm.ID))); !strings.Contains(string(st.Reported), `"option":"idle"`) {
		t.Fatalf("state %s", st.Reported)
	}
	// A second run emits again (the sequence number differs).
	if _, err := f.svc.StartTimer(ctx, tm.ID, 30); err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(31 * time.Second)
	if evs := got(); len(evs) != 2 || evs[1].Seq == evs[0].Seq {
		t.Fatalf("second run: %+v", evs)
	}
}

func TestTimerPauseResumeCancelFinish(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	tm, _ := f.svc.CreateTimer(ctx, "Tee", 300)
	got := f.timerEvents(t)
	f.svc.StartTimer(ctx, tm.ID, 0)
	f.clock.Advance(100 * time.Second)

	p, err := f.svc.PauseTimer(ctx, tm.ID)
	if err != nil || p.State != TimerPaused || p.RemainingSeconds != 200 || p.FinishesAt != nil {
		t.Fatalf("paused %+v %v", p, err)
	}
	f.clock.Advance(time.Hour) // a paused timer does not run
	if len(got()) != 0 {
		t.Fatal("a paused timer finished")
	}
	r, _ := f.svc.StartTimer(ctx, tm.ID, 0) // resumes with the time left
	if r.State != TimerActive || r.RemainingSeconds != 200 {
		t.Fatalf("resumed %+v", r)
	}
	// Starting an active timer restarts it with its duration or the given one.
	f.clock.Advance(50 * time.Second)
	r, _ = f.svc.StartTimer(ctx, tm.ID, 0)
	if r.RemainingSeconds != 300 {
		t.Fatalf("restarted %+v", r)
	}
	r, _ = f.svc.StartTimer(ctx, tm.ID, 60)
	if r.RemainingSeconds != 60 {
		t.Fatalf("restarted with a duration %+v", r)
	}
	// Cancel: idle, no event, the run-out does not fire later.
	c, err := f.svc.CancelTimer(ctx, tm.ID)
	if err != nil || c.State != TimerIdle {
		t.Fatalf("cancelled %+v %v", c, err)
	}
	f.clock.Advance(time.Hour)
	if len(got()) != 0 {
		t.Fatal("a cancelled timer finished")
	}
	// Finish ends a running (or paused) timer now, an idle one is left alone.
	f.svc.StartTimer(ctx, tm.ID, 0)
	f.svc.PauseTimer(ctx, tm.ID)
	if fin, err := f.svc.FinishTimer(ctx, tm.ID); err != nil || fin.State != TimerIdle {
		t.Fatalf("finished %+v %v", fin, err)
	}
	if evs := got(); len(evs) != 1 {
		t.Fatalf("events %+v", evs)
	}
	if _, err := f.svc.FinishTimer(ctx, tm.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.PauseTimer(ctx, tm.ID); err != nil {
		t.Fatal(err)
	}
	if evs := got(); len(evs) != 1 {
		t.Fatalf("an idle timer emitted: %+v", evs)
	}
	if _, err := f.svc.StartTimer(ctx, "nope", 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	if _, err := f.svc.StartTimer(ctx, tm.ID, MaxTimerSeconds+1); !errors.Is(err, ErrInvalid) {
		t.Fatalf("too long: %v", err)
	}
}

// A running timer survives a restart with its end time; a paused one keeps
// the time left; one that ran out while the core was down finishes once the
// engine listens (ResumeTimers).
func TestTimerSurvivesRestart(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	run, _ := f.svc.CreateTimer(ctx, "Läuft", 600)
	paused, _ := f.svc.CreateTimer(ctx, "Pause", 600)
	over, _ := f.svc.CreateTimer(ctx, "Vorbei", 120)
	f.svc.StartTimer(ctx, run.ID, 0)
	f.svc.StartTimer(ctx, paused.ID, 0)
	f.clock.Advance(60 * time.Second)
	f.svc.PauseTimer(ctx, paused.ID)
	f.svc.StartTimer(ctx, over.ID, 0)

	got := f.timerEvents(t)
	f.svc.Close()
	f.clock.Advance(3 * time.Minute) // while "down": the third ran out
	f.restart(t)
	if evs := got(); len(evs) != 0 {
		t.Fatalf("events before resuming: %+v", evs)
	}
	// Start arms nothing and emits nothing; the running timer keeps its end time.
	if v, _ := f.svc.Timer(ctx, run.ID); v.State != TimerActive || v.RemainingSeconds != 600-60-180 {
		t.Fatalf("running timer %+v", v)
	}
	f.clock.Advance(0)
	if evs := got(); len(evs) != 0 {
		t.Fatalf("events before resuming: %+v", evs)
	}
	if v, _ := f.svc.Timer(ctx, paused.ID); v.State != TimerPaused || v.RemainingSeconds != 540 {
		t.Fatalf("paused timer %+v", v)
	}
	if err := f.svc.ResumeTimers(ctx); err != nil {
		t.Fatal(err)
	}
	evs := got()
	if len(evs) != 1 || evs[0].CapabilityID != f.ext(t, TimerEventExternalID(over.ID)) {
		t.Fatalf("expired timer: %+v", evs)
	}
	if v, _ := f.svc.Timer(ctx, over.ID); v.State != TimerIdle {
		t.Fatalf("expired timer is %+v", v)
	}
	// The running one still runs out on time.
	f.clock.Advance(6 * time.Minute)
	if evs := got(); len(evs) != 2 || evs[1].CapabilityID != f.ext(t, TimerEventExternalID(run.ID)) {
		t.Fatalf("running timer did not finish: %+v", evs)
	}
}

func TestTimerCommandsAndRights(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	anna, bob := f.user(t, "anna"), f.user(t, "bob")
	tm, _ := f.svc.CreateTimer(ctx, "Backen", 900)
	id := f.ext(t, TimerExternalID(tm.ID))
	if _, err := f.pst.Create(ctx, policy.Grant{UserID: anna.UserID, Target: policy.TargetCapability, TargetID: id, Level: policy.LevelControl}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pst.Create(ctx, policy.Grant{UserID: bob.UserID, Target: policy.TargetCapability, TargetID: id, Level: policy.LevelView}); err != nil {
		t.Fatal(err)
	}
	opt := func(who policy.Actor, o string) error {
		_, err := f.reg.Execute(ctx, who, id, devices.Command{Name: "select_option", Args: map[string]any{"option": o}}, devices.ExecOptions{})
		return err
	}
	if err := opt(anna, "active"); err != nil {
		t.Fatal(err)
	}
	if v, _ := f.svc.Timer(ctx, tm.ID); v.State != TimerActive {
		t.Fatalf("started by command: %+v", v)
	}
	if err := opt(anna, "paused"); err != nil {
		t.Fatal(err)
	}
	if v, _ := f.svc.Timer(ctx, tm.ID); v.State != TimerPaused {
		t.Fatalf("paused by command: %+v", v)
	}
	if err := opt(anna, "idle"); err != nil {
		t.Fatal(err)
	}
	if v, _ := f.svc.Timer(ctx, tm.ID); v.State != TimerIdle {
		t.Fatalf("cancelled by command: %+v", v)
	}
	if err := opt(anna, "idle"); err != nil { // already idle: confirmed, nothing changes
		t.Fatal(err)
	}
	if err := opt(anna, "bogus"); err == nil {
		t.Fatal("an unknown option was accepted")
	}
	if err := opt(bob, "active"); !errors.Is(err, devices.ErrForbidden) {
		t.Fatalf("view-only user: %v", err)
	}
}

func TestTimerValidationUpdateDelete(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for name, call := range map[string]func() error{
		"empty name": func() error { _, err := f.svc.CreateTimer(ctx, " ", 60); return err },
		"zero":       func() error { _, err := f.svc.CreateTimer(ctx, "x", 0); return err },
		"too long":   func() error { _, err := f.svc.CreateTimer(ctx, "x", MaxTimerSeconds+1); return err },
	} {
		if err := call(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	a, _ := f.svc.CreateTimer(ctx, "Zeta", 60)
	if _, err := f.svc.CreateTimer(ctx, "zeta", 60); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate name: %v", err)
	}
	f.svc.CreateTimer(ctx, "alpha", 60)
	if list, _ := f.svc.Timers(ctx); len(list) != 2 || list[0].Name != "alpha" || list[1].Name != "Zeta" {
		t.Fatalf("sorted by name: %+v", list)
	}
	// A new duration applies to the next start, a running timer keeps its end.
	f.svc.StartTimer(ctx, a.ID, 0)
	d, name := 120, "Eta"
	got, err := f.svc.UpdateTimer(ctx, a.ID, TimerPatch{Name: &name, DurationSeconds: &d})
	if err != nil || got.Name != "Eta" || got.DurationSeconds != 120 || got.RemainingSeconds != 60 {
		t.Fatalf("update: %+v %v", got, err)
	}
	bad := 0
	if _, err := f.svc.UpdateTimer(ctx, a.ID, TimerPatch{DurationSeconds: &bad}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad duration: %v", err)
	}
	// Deleting a running timer stops it without finishing, and removes the device.
	evs := f.timerEvents(t)
	cap := f.ext(t, TimerExternalID(a.ID))
	if err := f.svc.DeleteTimer(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(time.Hour)
	if len(evs()) != 0 {
		t.Fatal("a deleted timer finished")
	}
	if _, err := f.reg.GetCapability(ctx, cap); !errors.Is(err, devices.ErrNotFound) {
		t.Fatalf("capability after delete: %v", err)
	}
	if err := f.svc.DeleteTimer(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}

// A restart keeps the numbers' and timers' devices (reconcile must not take
// them for orphans).
func TestNumbersAndTimersAreNotOrphans(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	n, _ := f.svc.CreateNumber(ctx, NumberInput{Name: "N", Min: 0, Max: 1})
	tm, _ := f.svc.CreateTimer(ctx, "T", 60)
	f.restart(t)
	for _, ext := range []string{NumberExternalID(n.ID), TimerExternalID(tm.ID), TimerEventExternalID(tm.ID)} {
		if _, err := f.reg.CapabilityBySource(ctx, devices.HelpersPluginID, ext); err != nil {
			t.Errorf("%s gone after restart: %v", ext, err)
		}
	}
}

// Start plans nothing: an end time in the past finishes exactly once in
// ResumeTimers, one shortly after the start is armed there.
func TestTimerEndsAroundTheStart(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	past, _ := f.svc.CreateTimer(ctx, "Vorbei", 60)
	soon, _ := f.svc.CreateTimer(ctx, "Gleich", 60)
	f.svc.StartTimer(ctx, past.ID, 0)
	f.svc.StartTimer(ctx, soon.ID, 0)
	f.svc.Close()
	// The stored end of "past" lies a day back, the one of "soon" 5 s ahead.
	f.clock.Advance(time.Second)
	for id, d := range map[string]time.Duration{past.ID: -24 * time.Hour, soon.ID: 5 * time.Second} {
		if _, err := f.db.Exec(`UPDATE helper_timers SET ends_at = ? WHERE id = ?`, store.FormatTime(f.clock.Now().Add(d)), id); err != nil {
			t.Fatal(err)
		}
	}
	got := f.timerEvents(t)
	f.restart(t)
	f.clock.Advance(time.Minute) // Start armed nothing: even a minute later no event
	if evs := got(); len(evs) != 0 {
		t.Fatalf("events from Start: %+v", evs)
	}
	if err := f.svc.ResumeTimers(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.ResumeTimers(ctx); err != nil { // a second call changes nothing
		t.Fatal(err)
	}
	evs := got()
	// Both ended before ResumeTimers (the clock moved on): one event each, no more.
	if len(evs) != 2 || evs[0].CapabilityID == evs[1].CapabilityID {
		t.Fatalf("events %+v", evs)
	}
	// One that still has time is armed by ResumeTimers.
	again, _ := f.svc.CreateTimer(ctx, "Noch", 60)
	f.svc.StartTimer(ctx, again.ID, 0)
	f.svc.Close()
	f.restart(t)
	f.svc.ResumeTimers(ctx)
	if evs := got(); len(evs) != 2 { // got() is cumulative
		t.Fatalf("a running timer finished early: %+v", evs)
	}
	f.clock.Advance(61 * time.Second)
	if evs := got(); len(evs) != 3 {
		t.Fatalf("armed timer: %+v", evs)
	}
}
