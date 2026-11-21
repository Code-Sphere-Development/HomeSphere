package automations

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/events"
	"smarthome/internal/policy"
)

const (
	sensorOn  = `{"type":"state","capability_id":"$sensor","to":"on"}`
	sensorOff = `{"type":"state","capability_id":"$sensor","to":"off"}`
	lampOn    = `{"type":"command","capability_id":"$lamp","name":"turn_on"}`
	lampOff   = `{"type":"command","capability_id":"$lamp","name":"turn_off"}`
)

func (f *engineFixture) subst(s string) string {
	return strings.NewReplacer("$lamp", f.caps["lamp"], "$fan", f.caps["fan"], "$sensor", f.caps["sensor"],
		"$button", f.caps["button"], "$lock", f.caps["lock"]).Replace(s)
}

// stateRule stores an enabled state rule, loads it and waits until its
// first evaluation is done.
func (f *engineFixture) stateRule(t *testing.T, cond, target, elseTarget string, delay int, ov *Override) Automation {
	t.Helper()
	if elseTarget == "" {
		elseTarget = "null"
	}
	def := f.subst(fmt.Sprintf(`{"version":1,"condition":%s,"target":%s,"else_target":%s,"delay_seconds":%d}`,
		cond, target, elseTarget, delay))
	a, err := f.svc.Create(context.Background(), NewRule{Name: "Zustand", Kind: KindState, Enabled: true,
		OwnerUserID: f.owner.UserID, Override: ov, Definition: json.RawMessage(def)})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.eng.Reload(context.Background(), a.ID); err != nil {
		t.Fatal(err)
	}
	f.stateIdle(t, a.ID)
	return a
}

// stateIdle waits until the state rule evaluated every poke so far.
func (f *engineFixture) stateIdle(t *testing.T, id string) {
	t.Helper()
	waitFor(t, "state rule idle", func() bool {
		f.eng.mu.Lock()
		s := f.eng.states[id]
		f.eng.mu.Unlock()
		return s == nil || s.pending.Load() == 0
	})
}

// restart simulates a core restart: the engine stops, the plugin's
// capabilities become unknown (reported values stay, as the plugin host
// does on start) and a new engine starts.
func (f *engineFixture) restart(t *testing.T) {
	t.Helper()
	f.eng.Close()
	if err := f.reg.SetPluginAvailability(context.Background(), "sim", devices.AvailUnknown, f.clock.Now()); err != nil {
		t.Fatal(err)
	}
	f.startEngine(t)
}

func lastTrace(t *testing.T, f *engineFixture, id string) Trace {
	t.Helper()
	list := f.traces(t, id)
	if len(list) == 0 {
		t.Fatal("no trace")
	}
	return list[0]
}

func triggerType(t *testing.T, tr Trace) string {
	t.Helper()
	var info TriggerInfo
	if err := json.Unmarshal(tr.Trigger, &info); err != nil {
		t.Fatal(err)
	}
	return info.Type
}

// Review Focus 1: after a restart with persisted "on" states, plugins
// reconnecting (unknown → on) fire no event rule, and a state rule whose
// target is right sends nothing.
func TestRestartNoFalseTriggers(t *testing.T) {
	f := newEngineFixture(t)
	f.report(t, "lamp", `{"on":true}`)
	ev := f.rule(t, RunQueued, false, `{"type":"state","capability_id":"$lamp","to":"on"}`, ``, fanOn)
	sr := f.stateRule(t, sensorOn, lampOn, lampOff, 0, nil)
	if tr := f.traces(t, sr.ID); len(tr) != 1 || stepAt(t, tr[0], "target").Reason != ReasonAlreadyRight {
		t.Fatalf("first evaluation: %+v", tr)
	}

	f.restart(t)
	f.report(t, "sensor", `{"on":true}`)
	f.report(t, "fan", `{"on":false}`)
	f.stateIdle(t, sr.ID)
	if n := len(f.traces(t, sr.ID)); n != 1 {
		t.Fatalf("evaluated before the target was reported: %d traces", n)
	}
	f.report(t, "lamp", `{"on":true}`)
	f.stateIdle(t, sr.ID)
	tr := f.waitTraces(t, sr.ID, 2)
	if triggerType(t, tr[1]) != TriggerReconcile || tr[1].Result != ResultOK ||
		stepAt(t, tr[1], "target").Reason != ReasonAlreadyRight {
		t.Fatalf("reconcile: %s %s %s", tr[1].Result, tr[1].Trigger, tr[1].Steps)
	}
	f.settle(t)
	if n := len(f.traces(t, ev.ID)); n != 0 {
		t.Fatalf("event rule fired on unknown → on: %d traces", n)
	}
	wantCalls(t, f.sim.taken())
}

// Review Focus 1: a state rule reconciles exactly once when its
// capabilities are reported after a restart; repeated reports send nothing;
// a rule whose capabilities never report is skipped after ReadyWait.
func TestStateRuleReconcileOnceAfterStart(t *testing.T) {
	f := newEngineFixture(t)
	sr := f.stateRule(t, sensorOn, lampOn, "", 0, nil)
	wantCalls(t, f.sim.taken(), "lamp:turn_on")
	// Switched off at the wall (no command): changes of the target alone
	// do not re-evaluate the rule.
	f.report(t, "lamp", `{"on":false}`)
	f.stateIdle(t, sr.ID)
	wantCalls(t, f.sim.taken())

	f.restart(t)
	f.report(t, "sensor", `{"on":true}`)
	f.stateIdle(t, sr.ID)
	wantCalls(t, f.sim.taken())
	f.report(t, "lamp", `{"on":false}`)
	f.stateIdle(t, sr.ID)
	wantCalls(t, f.sim.taken(), "lamp:turn_on")
	f.report(t, "sensor", `{"on":true,"battery":90}`)
	f.report(t, "sensor", `{"on":true,"battery":80}`)
	f.stateIdle(t, sr.ID)
	wantCalls(t, f.sim.taken())
	tr := f.waitTraces(t, sr.ID, 3)
	if triggerType(t, tr[1]) != TriggerReconcile || tr[1].Result != ResultOK || stepAt(t, tr[1], "target").Result != StepOK {
		t.Fatalf("reconcile: %s %s", tr[1].Result, tr[1].Steps)
	}

	// The lock never reports after the restart: evaluated after ReadyWait,
	// undetermined, nothing sent.
	f.report(t, "fan", `{"on":false}`)
	lr := f.stateRule(t, `{"type":"state","capability_id":"$lock","to":"locked"}`, fanOn, "", 0, nil)
	if n := len(f.traces(t, lr.ID)); n != 0 {
		t.Fatalf("evaluated while waiting: %d traces", n)
	}
	f.clock.Advance(ReadyWait)
	f.stateIdle(t, lr.ID)
	got := f.waitTraces(t, lr.ID, 1)[0]
	if got.Result != ResultUndetermined || !strings.Contains(got.Error, ReasonUnknown) || triggerType(t, got) != TriggerReconcile {
		t.Fatalf("after ReadyWait: %s %q", got.Result, got.Error)
	}
	wantCalls(t, f.sim.taken())
}

func TestStateRuleNoCommandWhenAlreadyRight(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	f.report(t, "lamp", `{"on":true}`)
	sr := f.stateRule(t, sensorOn, lampOn, lampOff, 0, nil)
	wantCalls(t, f.sim.taken())
	f.report(t, "sensor", `{"on":false}`)
	f.stateIdle(t, sr.ID)
	wantCalls(t, f.sim.taken(), "lamp:turn_off")
	f.report(t, "sensor", `{"on":false,"battery":90}`)
	f.stateIdle(t, sr.ID)
	wantCalls(t, f.sim.taken())
	if tr := lastTrace(t, f, sr.ID); stepAt(t, tr, "else_target").Reason != ReasonAlreadyRight {
		t.Fatalf("last trace %s", tr.Steps)
	}

	// A group is "on" as soon as one member is: turn_on is right only when
	// all members are on.
	if err := f.svc.Delete(ctx, sr.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.eng.Reload(ctx, sr.ID); err != nil {
		t.Fatal(err)
	}
	g, err := f.reg.CreateGroup(ctx, "Alle", "", "switch", []string{f.caps["lamp"], f.caps["fan"]})
	if err != nil {
		t.Fatal(err)
	}
	dd, err := f.reg.GetDevice(ctx, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	group := dd.Capabilities[0].ID
	f.report(t, "lamp", `{"on":true}`) // group on, 1 of 2
	gr := f.stateRule(t, sensorOff, `{"type":"command","capability_id":"`+group+`","name":"turn_on"}`, "", 0, nil)
	got := f.sim.taken()
	slices.Sort(got)
	wantCalls(t, got, "fan:turn_on", "lamp:turn_on")
	f.report(t, "sensor", `{"on":false,"battery":80}`) // all members on now: right
	f.stateIdle(t, gr.ID)
	wantCalls(t, f.sim.taken())
	if tr := lastTrace(t, f, gr.ID); stepAt(t, tr, "target").Reason != ReasonAlreadyRight {
		t.Fatalf("group trace %s", tr.Steps)
	}
}

// manualSetup creates a state rule (sensor on → lamp on, else off) with the
// override and an event rule (press → lamp on), shows that the rules' own
// commands lock nothing, and lets the person anna switch the lamp off.
func manualSetup(t *testing.T, ov func(f *engineFixture) Override) (*engineFixture, Automation, Automation) {
	t.Helper()
	f := newEngineFixture(t)
	o := ov(f)
	ev := f.rule(t, RunQueued, false, pressTrigger, ``, lampOn)
	sr := f.stateRule(t, sensorOn, lampOn, lampOff, 0, &o)
	wantCalls(t, f.sim.taken(), "lamp:turn_on")
	f.report(t, "sensor", `{"on":false}`)
	f.stateIdle(t, sr.ID)
	wantCalls(t, f.sim.taken(), "lamp:turn_off")
	f.report(t, "sensor", `{"on":true}`)
	f.stateIdle(t, sr.ID)
	wantCalls(t, f.sim.taken(), "lamp:turn_on")

	anna := f.user(t, "anna")
	f.grant(t, anna, policy.TargetAll, "", policy.LevelControl)
	if _, err := f.reg.Execute(context.Background(), anna, f.caps["lamp"], devices.Command{Name: "turn_off"}, devices.ExecOptions{}); err != nil {
		t.Fatal(err)
	}
	f.settle(t)
	wantCalls(t, f.sim.taken(), "lamp:turn_off")
	return f, sr, ev
}

// toggleSensor makes the state rule want the lamp on again.
func toggleSensor(t *testing.T, f *engineFixture, id string) {
	t.Helper()
	f.report(t, "sensor", `{"on":false}`)
	f.report(t, "sensor", `{"on":true}`)
	f.stateIdle(t, id)
}

func wantLockedTrace(t *testing.T, f *engineFixture, id string) Step {
	t.Helper()
	tr := lastTrace(t, f, id)
	s := stepAt(t, tr, "target")
	if tr.Result != ResultSkipped || s.Result != StepSkipped || s.Reason != ReasonManualOverride {
		t.Fatalf("locked trace: %s %s", tr.Result, tr.Steps)
	}
	return s
}

func TestManualOverrideLocksUntil(t *testing.T) {
	t.Run("minutes", func(t *testing.T) {
		f, sr, ev := manualSetup(t, func(*engineFixture) Override { return Override{Kind: OverrideMinutes, Value: 30} })
		toggleSensor(t, f, sr.ID)
		wantCalls(t, f.sim.taken())
		s := wantLockedTrace(t, f, sr.ID)
		if v, _ := s.Value.(map[string]any); v["until"] != "2026-11-21T12:30:00Z" {
			t.Fatalf("until %v", s.Value)
		}
		// Event rules are locked too; the run goes on.
		f.press(t, "press")
		tr := f.waitTraces(t, ev.ID, 1)[0]
		if s := stepAt(t, tr, "actions[0]"); tr.Result != ResultOK || s.Result != StepSkipped || s.Reason != ReasonManualOverride {
			t.Fatalf("event rule: %s %s", tr.Result, tr.Steps)
		}
		wantCalls(t, f.sim.taken())

		// The lock survives a restart.
		f.restart(t)
		f.report(t, "sensor", `{"on":true}`)
		f.report(t, "lamp", `{"on":false}`)
		f.stateIdle(t, sr.ID)
		wantCalls(t, f.sim.taken())
		wantLockedTrace(t, f, sr.ID)

		f.clock.Advance(29 * time.Minute)
		f.stateIdle(t, sr.ID)
		wantCalls(t, f.sim.taken())
		f.clock.Advance(2 * time.Minute) // the lock ends: the rule reconciles
		f.stateIdle(t, sr.ID)
		wantCalls(t, f.sim.taken(), "lamp:turn_on")
	})
	t.Run("until_time", func(t *testing.T) {
		f, sr, _ := manualSetup(t, func(*engineFixture) Override { return Override{Kind: OverrideUntilTime, Value: "12:45"} })
		toggleSensor(t, f, sr.ID)
		wantCalls(t, f.sim.taken())
		wantLockedTrace(t, f, sr.ID)
		f.clock.Advance(44 * time.Minute)
		toggleSensor(t, f, sr.ID)
		wantCalls(t, f.sim.taken())
		f.clock.Advance(2 * time.Minute)
		f.stateIdle(t, sr.ID)
		wantCalls(t, f.sim.taken(), "lamp:turn_on")
	})
	t.Run("until_mode", func(t *testing.T) {
		var modeID string
		f, sr, _ := manualSetup(t, func(f *engineFixture) Override {
			m, err := f.help.CreateMode(context.Background(), "Nacht", "switch", nil, false)
			if err != nil {
				t.Fatal(err)
			}
			f.settle(t)
			modeID = m.ID
			return Override{Kind: OverrideUntilMode, Value: m.ID}
		})
		toggleSensor(t, f, sr.ID)
		wantCalls(t, f.sim.taken())
		wantLockedTrace(t, f, sr.ID)
		f.clock.Advance(3 * time.Hour)
		toggleSensor(t, f, sr.ID)
		wantCalls(t, f.sim.taken())
		modeCap, err := f.eng.modeCapability(context.Background(), modeID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.reg.Execute(context.Background(), f.owner, modeCap, devices.Command{Name: "turn_on"}, devices.ExecOptions{}); err != nil {
			t.Fatal(err)
		}
		f.settle(t)
		f.stateIdle(t, sr.ID)
		wantCalls(t, f.sim.taken(), "lamp:turn_on")
	})
	t.Run("never", func(t *testing.T) {
		f, sr, ev := manualSetup(t, func(*engineFixture) Override { return Override{Kind: OverrideNever} })
		toggleSensor(t, f, sr.ID)
		wantCalls(t, f.sim.taken(), "lamp:turn_on")
		// The setting is per rule: the event rule keeps the default lock.
		f.press(t, "press")
		tr := f.waitTraces(t, ev.ID, 1)[0]
		if s := stepAt(t, tr, "actions[0]"); s.Reason != ReasonManualOverride {
			t.Fatalf("event rule with default override: %s", tr.Steps)
		}
		wantCalls(t, f.sim.taken())
	})
}

func TestFlappingPausesRules(t *testing.T) {
	ctx := context.Background()
	// One rule switching back and forth is not flapping between rules.
	f := newEngineFixture(t)
	single := f.rule(t, RunQueued, false, pressTrigger, ``, lampOn+`,`+lampOff)
	for i := 1; i <= 4; i++ {
		f.press(t, "press")
		f.waitTraces(t, single.ID, i)
	}
	if a, _ := f.svc.Get(ctx, single.ID); a.PausedReason != "" || f.eng.Problems(ctx) != nil {
		t.Fatalf("single rule paused: %q", a.PausedReason)
	}

	f = newEngineFixture(t)
	on := f.rule(t, RunQueued, false, `{"type":"event","capability_id":"$button","events":["a"]}`, ``, lampOn)
	off := f.rule(t, RunQueued, false, `{"type":"event","capability_id":"$button","events":["b"]}`, ``, lampOff)
	press := func(i int) {
		t.Helper()
		if i%2 == 0 {
			f.press(t, "a")
			f.waitTraces(t, on.ID, i/2+1)
		} else {
			f.press(t, "b")
			f.waitTraces(t, off.ID, i/2+1)
		}
	}
	for i := 0; i < 7; i++ { // 7 commands, 6 changes: tolerated
		press(i)
	}
	if a, _ := f.svc.Get(ctx, on.ID); a.PausedReason != "" {
		t.Fatal("paused too early")
	}
	f.press(t, "b") // the 7th change
	waitFor(t, "rules paused", func() bool {
		a, _ := f.svc.Get(ctx, on.ID)
		b, _ := f.svc.Get(ctx, off.ID)
		return a.PausedReason == PausedFlapping && b.PausedReason == PausedFlapping
	})
	trOn := f.waitTraces(t, on.ID, 5)
	if p := trOn[4]; p.Result != ResultPaused || p.Error != ReasonFlapping || stepAt(t, p, "run").CapabilityID != f.caps["lamp"] {
		t.Fatalf("paused trace %s %s %s", p.Result, p.Error, p.Steps)
	}
	// The run that paused its own rule is recorded as paused.
	trOff := f.waitTraces(t, off.ID, 4)
	if p := trOff[3]; p.Result != ResultPaused || p.Error != ReasonFlapping || stepAt(t, p, "actions[0]").Result != StepOK ||
		stepAt(t, p, "run").CapabilityID != f.caps["lamp"] {
		t.Fatalf("self-paused run %s %s %s", p.Result, p.Error, p.Steps)
	}
	f.restart(t) // the problem with its capability survives a restart
	f.report(t, "button", `{"event":"x","seq":1}`)
	f.report(t, "lamp", `{"on":false}`)
	probs := f.eng.Problems(ctx)
	ids := []string{on.ID, off.ID}
	slices.Sort(ids)
	if len(probs) != 1 || probs[0].Kind != KindAutomationFlapping ||
		fmt.Sprint(probs[0].Detail["automation_ids"]) != fmt.Sprint(ids) ||
		fmt.Sprint(probs[0].Detail["capability_ids"]) != fmt.Sprint([]string{f.caps["lamp"]}) {
		t.Fatalf("problems %+v", probs)
	}
	// Paused rules do not run, also after a reload.
	if err := f.eng.Reload(ctx, on.ID); err != nil {
		t.Fatal(err)
	}
	f.press(t, "a")
	f.settle(t)
	if n := len(f.traces(t, on.ID)); n != 5 {
		t.Fatalf("paused rule ran: %d traces", n)
	}
	// An administrator resumes them.
	if _, err := f.svc.SetPaused(ctx, on.ID, "", ""); err != nil {
		t.Fatal(err)
	}
	if err := f.eng.Reload(ctx, on.ID); err != nil {
		t.Fatal(err)
	}
	f.press(t, "a")
	f.waitTraces(t, on.ID, 6)
	if probs := f.eng.Problems(ctx); len(probs) != 1 || fmt.Sprint(probs[0].Detail["automation_ids"]) != fmt.Sprint([]string{off.ID}) {
		t.Fatalf("problems after resuming one: %+v", probs)
	}
	if _, err := f.svc.SetPaused(ctx, off.ID, "", ""); err != nil {
		t.Fatal(err)
	}
	if probs := f.eng.Problems(ctx); probs != nil {
		t.Fatalf("problems after resuming all: %+v", probs)
	}
}

func TestStateRuleDelayDebounces(t *testing.T) {
	f := newEngineFixture(t)
	f.report(t, "sensor", `{"on":false}`)
	sr := f.stateRule(t, sensorOn, lampOn, "", 60, nil)
	f.report(t, "sensor", `{"on":true}`)
	f.stateIdle(t, sr.ID)
	f.clock.Advance(30 * time.Second)
	f.report(t, "sensor", `{"on":false}`) // bounced back before the delay
	f.stateIdle(t, sr.ID)
	f.clock.Advance(60 * time.Second)
	f.stateIdle(t, sr.ID)
	wantCalls(t, f.sim.taken())

	f.report(t, "sensor", `{"on":true}`)
	f.stateIdle(t, sr.ID)
	f.clock.Advance(59 * time.Second)
	f.stateIdle(t, sr.ID)
	wantCalls(t, f.sim.taken())
	f.clock.Advance(time.Second)
	f.stateIdle(t, sr.ID)
	wantCalls(t, f.sim.taken(), "lamp:turn_on")
	if tr := lastTrace(t, f, sr.ID); tr.Result != ResultOK || stepAt(t, tr, "target").Result != StepOK {
		t.Fatalf("after delay: %s %s", tr.Result, tr.Steps)
	}
}

// annaCommands lets a person with control right send cmd to capID.
func annaCommands(t *testing.T, f *engineFixture, capID, cmd string) {
	t.Helper()
	anna := f.user(t, fmt.Sprintf("anna%d", time.Now().UnixNano()))
	f.grant(t, anna, policy.TargetAll, "", policy.LevelControl)
	if _, err := f.reg.Execute(context.Background(), anna, capID, devices.Command{Name: cmd}, devices.ExecOptions{}); err != nil {
		t.Fatal(err)
	}
}

// groupOf creates a group of the given sim capabilities and returns its
// capability ID.
func groupOf(t *testing.T, f *engineFixture, exts ...string) string {
	t.Helper()
	ctx := context.Background()
	var members []string
	for _, e := range exts {
		members = append(members, f.caps[e])
	}
	g, err := f.reg.CreateGroup(ctx, "Alle", "", "switch", members)
	if err != nil {
		t.Fatal(err)
	}
	dd, err := f.reg.GetDevice(ctx, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	return dd.Capabilities[0].ID
}

// A person's command on a group member leaves that member out of rules
// commanding the group; the group is skipped only when all members are
// locked.
func TestManualOverrideGroupMember(t *testing.T) {
	f := newEngineFixture(t)
	group := groupOf(t, f, "lamp", "fan")
	groupOn := `{"type":"command","capability_id":"` + group + `","name":"turn_on"}`
	ev := f.rule(t, RunQueued, false, pressTrigger, ``, groupOn)
	f.report(t, "sensor", `{"on":false}`)
	sr := f.stateRule(t, sensorOn, groupOn, "", 0, nil)
	annaCommands(t, f, f.caps["lamp"], "turn_off")
	f.settle(t)
	f.sim.taken()

	f.report(t, "sensor", `{"on":true}`)
	f.stateIdle(t, sr.ID)
	wantCalls(t, f.sim.taken(), "fan:turn_on")
	tr := lastTrace(t, f, sr.ID)
	s := stepAt(t, tr, "target")
	v, _ := s.Value.(map[string]any)
	if tr.Result != ResultOK || s.Result != StepOK || fmt.Sprint(v["excluded"]) != fmt.Sprint([]string{f.caps["lamp"]}) ||
		v["reason"] != ReasonManualOverride || !slices.Contains(s.Skipped, f.caps["lamp"]) {
		t.Fatalf("group with a locked member: %s %s", tr.Result, tr.Steps)
	}
	f.press(t, "press")
	etr := f.waitTraces(t, ev.ID, 1)[0]
	if s := stepAt(t, etr, "actions[0]"); s.Result != StepOK || !slices.Contains(s.Skipped, f.caps["lamp"]) {
		t.Fatalf("event rule on group: %s", etr.Steps)
	}
	wantCalls(t, f.sim.taken(), "fan:turn_on")

	// Both members commanded by people: the group is skipped.
	annaCommands(t, f, f.caps["fan"], "turn_off")
	f.settle(t)
	f.sim.taken()
	toggleSensor(t, f, sr.ID)
	wantCalls(t, f.sim.taken())
	wantLockedTrace(t, f, sr.ID)
	f.clock.Advance(61 * time.Minute)
	f.stateIdle(t, sr.ID)
	got := f.sim.taken()
	slices.Sort(got)
	wantCalls(t, got, "fan:turn_on", "lamp:turn_on")
}

// A mode lock is used up once its mode changed: the mode going back does
// not revive it. Every lock ends after 24 hours.
func TestManualOverrideLockConsumedAndCapped(t *testing.T) {
	ctx := context.Background()
	f := newEngineFixture(t)
	m, err := f.help.CreateMode(ctx, "Nacht", "switch", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	f.settle(t)
	modeCap, err := f.eng.modeCapability(ctx, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	setMode := func(on bool) {
		t.Helper()
		if _, err := f.reg.Execute(ctx, f.owner, modeCap, devices.Command{Name: onWord(on, "turn_on", "turn_off")}, devices.ExecOptions{}); err != nil {
			t.Fatal(err)
		}
		f.settle(t)
	}
	sr := f.stateRule(t, sensorOn, lampOn, lampOff, 0, &Override{Kind: OverrideUntilMode, Value: m.ID})
	f.sim.taken()
	annaCommands(t, f, f.caps["lamp"], "turn_off")
	f.settle(t)
	f.sim.taken()
	toggleSensor(t, f, sr.ID)
	wantCalls(t, f.sim.taken())
	setMode(true) // the lock ends: reconciled
	f.stateIdle(t, sr.ID)
	wantCalls(t, f.sim.taken(), "lamp:turn_on")
	setMode(false) // back to the value at the manual command: no new lock
	f.report(t, "lamp", `{"on":false}`)
	toggleSensor(t, f, sr.ID)
	wantCalls(t, f.sim.taken(), "lamp:turn_on")

	f2 := newEngineFixture(t)
	sr2 := f2.stateRule(t, sensorOn, lampOn, lampOff, 0, &Override{Kind: OverrideMinutes, Value: 3000})
	f2.sim.taken()
	annaCommands(t, f2, f2.caps["lamp"], "turn_off")
	f2.settle(t)
	f2.sim.taken()
	toggleSensor(t, f2, sr2.ID)
	s := wantLockedTrace(t, f2, sr2.ID)
	if v, _ := s.Value.(map[string]any); v["until"] != "2026-11-22T12:00:00Z" {
		t.Fatalf("capped lock %v", s.Value)
	}
	f2.clock.Advance(24 * time.Hour)
	f2.stateIdle(t, sr2.ID)
	wantCalls(t, f2.sim.taken(), "lamp:turn_on")
}

// Fail closed: when manual commands cannot be stored or read, the command
// is skipped (override_unknown) and the store failure is a health problem.
func TestManualOverrideFailsClosed(t *testing.T) {
	ctx := context.Background()
	f := newEngineFixture(t)
	sr := f.stateRule(t, sensorOn, lampOn, lampOff, 0, nil)
	f.sim.taken()
	if _, err := f.db.ExecContext(ctx, `DROP TABLE automation_manual_commands`); err != nil {
		t.Fatal(err)
	}
	annaCommands(t, f, f.caps["lamp"], "turn_off") // the command itself works
	f.settle(t)
	wantCalls(t, f.sim.taken(), "lamp:turn_off")
	probs := f.eng.Problems(ctx)
	if len(probs) != 1 || probs[0].Kind != KindOverrideStoreFailed || probs[0].Detail["error"] == "" {
		t.Fatalf("problems %+v", probs)
	}
	toggleSensor(t, f, sr.ID)
	wantCalls(t, f.sim.taken())
	tr := lastTrace(t, f, sr.ID)
	if s := stepAt(t, tr, "target"); tr.Result != ResultSkipped || s.Reason != ReasonOverrideUnknown || tr.Error != ReasonOverrideUnknown {
		t.Fatalf("unknown override: %s %q %s", tr.Result, tr.Error, tr.Steps)
	}
}

// A command Execute finds unavailable is retried when the target reports.
func TestStateRuleRetriesWhenExecuteUnavailable(t *testing.T) {
	f := newEngineFixture(t)
	group := groupOf(t, f, "lamp", "fan")
	f.reportAvail(t, "lamp", devices.AvailUnavailable, "") // the group stays available (fan)
	f.report(t, "sensor", `{"on":false}`)
	sr := f.stateRule(t, sensorOn, `{"type":"command","capability_id":"`+group+`","name":"set_brightness","args":{"value":50}}`, "", 0, nil)
	f.report(t, "sensor", `{"on":true}`)
	f.stateIdle(t, sr.ID)
	wantCalls(t, f.sim.taken())
	if tr := lastTrace(t, f, sr.ID); stepAt(t, tr, "target").Result != StepUnavailable {
		t.Fatalf("unavailable: %s", tr.Steps)
	}
	f.report(t, "lamp", `{"on":true}`)
	f.stateIdle(t, sr.ID)
	wantCalls(t, f.sim.taken(), "lamp:set_brightness")
}

// Open/close of a cover without a reported position cannot be compared:
// sent when the outcome changes, not on every evaluation.
func TestStateRuleCoverWithoutPosition(t *testing.T) {
	ctx := context.Background()
	f := newEngineFixture(t)
	if err := f.reg.UpsertFromPlugin(ctx, "sim", devices.PluginDevice{ExternalID: "dev2", Name: "Fenster", Capabilities: []devices.PluginCapability{
		{ExternalID: "cover", Key: "cover", Name: "Rollo", Type: devices.CapCover},
	}}); err != nil {
		t.Fatal(err)
	}
	cover, err := f.reg.CapabilityBySource(ctx, "sim", "cover")
	if err != nil {
		t.Fatal(err)
	}
	f.report(t, "cover", `{"state":"closed"}`)
	sr := f.stateRule(t, sensorOn, `{"type":"command","capability_id":"`+cover+`","name":"open"}`, "", 0, nil)
	wantCalls(t, f.sim.taken()) // first evaluation: not predictable, nothing sent
	f.report(t, "sensor", `{"on":true,"battery":90}`)
	f.stateIdle(t, sr.ID)
	wantCalls(t, f.sim.taken())
	f.report(t, "sensor", `{"on":false}`)
	f.stateIdle(t, sr.ID)
	f.report(t, "sensor", `{"on":true}`) // the outcome changed: sent once
	f.stateIdle(t, sr.ID)
	wantCalls(t, f.sim.taken(), "cover:open")
	f.report(t, "sensor", `{"on":true,"battery":80}`)
	f.stateIdle(t, sr.ID)
	wantCalls(t, f.sim.taken())
}

// Manual commands are recorded independently of the loaded rules: a rule
// enabled after the command is locked too.
func TestManualOverrideRuleEnabledLater(t *testing.T) {
	f := newEngineFixture(t)
	annaCommands(t, f, f.caps["lamp"], "turn_off")
	f.sim.taken()
	sr := f.stateRule(t, sensorOn, lampOn, "", 0, nil)
	wantCalls(t, f.sim.taken())
	wantLockedTrace(t, f, sr.ID)
	f.clock.Advance(61 * time.Minute) // default 60 minutes
	f.stateIdle(t, sr.ID)
	wantCalls(t, f.sim.taken(), "lamp:turn_on")
}

// A mode that cannot be read at the time of the manual command: the rule
// waiting for its change falls back to 60 minutes.
func TestManualOverrideUntilModeFallback(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	m, err := f.help.CreateMode(ctx, "Nacht", "switch", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	f.settle(t)
	sr := f.stateRule(t, sensorOn, lampOn, "", 0, &Override{Kind: OverrideUntilMode, Value: m.ID})
	wantCalls(t, f.sim.taken(), "lamp:turn_on")
	if err := f.reg.SetPluginAvailability(ctx, devices.HelpersPluginID, devices.AvailUnavailable, f.clock.Now()); err != nil {
		t.Fatal(err)
	}
	annaCommands(t, f, f.caps["lamp"], "turn_off")
	if err := f.reg.SetPluginAvailability(ctx, devices.HelpersPluginID, devices.AvailAvailable, f.clock.Now()); err != nil {
		t.Fatal(err)
	}
	f.settle(t)
	f.sim.taken()
	toggleSensor(t, f, sr.ID)
	wantCalls(t, f.sim.taken())
	s := wantLockedTrace(t, f, sr.ID)
	if v, _ := s.Value.(map[string]any); v["until"] != "2026-11-21T13:00:00Z" {
		t.Fatalf("fallback lock %v", s.Value)
	}
	f.clock.Advance(61 * time.Minute)
	f.stateIdle(t, sr.ID)
	wantCalls(t, f.sim.taken(), "lamp:turn_on")
}

// The lock is recorded within the command itself, not from the bus: it
// holds even when the engine's bus subscription dropped events.
func TestManualOverrideSurvivesBusDrops(t *testing.T) {
	f := newEngineFixture(t)
	sr := f.stateRule(t, sensorOn, lampOn, lampOff, 0, nil)
	f.sim.taken()
	blk := make(chan struct{})
	f.mu.Lock()
	f.block = blk
	f.mu.Unlock()
	for i := 0; i < 2*busBuffer; i++ {
		f.bus.Publish(events.Event{Kind: events.KindHealth, Payload: struct{}{}})
	}
	annaCommands(t, f, f.caps["lamp"], "turn_off")
	f.mu.Lock()
	f.block = nil
	f.mu.Unlock()
	close(blk)
	waitFor(t, "engine drained", func() bool { return len(f.eng.sub.C) == 0 })
	f.settle(t)
	if f.eng.Stats().BusDropped == 0 {
		t.Fatal("no bus events dropped")
	}
	f.sim.taken()
	toggleSensor(t, f, sr.ID)
	wantCalls(t, f.sim.taken())
	wantLockedTrace(t, f, sr.ID)
}

// A target that was unavailable is retried once it reports again.
func TestStateRuleRetriesUnavailableTarget(t *testing.T) {
	f := newEngineFixture(t)
	f.reportAvail(t, "lamp", devices.AvailUnavailable, "")
	sr := f.stateRule(t, sensorOn, lampOn, "", 0, nil)
	wantCalls(t, f.sim.taken())
	if tr := lastTrace(t, f, sr.ID); tr.Result != ResultUndetermined || !strings.Contains(tr.Error, ReasonUnavailable) {
		t.Fatalf("unavailable target: %s %q", tr.Result, tr.Error)
	}
	f.report(t, "lamp", `{"on":false}`)
	f.stateIdle(t, sr.ID)
	wantCalls(t, f.sim.taken(), "lamp:turn_on")
	// Once reconciled, target changes alone are not followed again.
	f.report(t, "lamp", `{"on":false}`)
	f.stateIdle(t, sr.ID)
	wantCalls(t, f.sim.taken())
}

// Manual command records go with their capability.
func TestManualRecordsPrunedWithCapability(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	annaCommands(t, f, f.caps["lamp"], "turn_off")
	if recs, err := f.svc.manualRecords(ctx, []string{f.caps["lamp"]}); err != nil || len(recs) != 1 {
		t.Fatalf("records %v %v", recs, err)
	}
	c, err := f.reg.GetCapability(ctx, f.caps["lamp"])
	if err != nil {
		t.Fatal(err)
	}
	if err := f.reg.DeleteDevice(ctx, c.DeviceID); err != nil {
		t.Fatal(err)
	}
	if recs, err := f.svc.manualRecords(ctx, []string{f.caps["lamp"]}); err != nil || len(recs) != 0 {
		t.Fatalf("records after delete %v %v", recs, err)
	}
}
