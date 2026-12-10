package automations

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"

	"smarthome/internal/devices"
	"smarthome/internal/policy"
)

// AreaExists makes fakeRefs an AreaChecker (rooms "room1" and "room2").
func (f *fakeRefs) AreaExists(_ context.Context, id string) (bool, error) {
	return id == "room1" || id == "room2", nil
}

type kitchen struct {
	k1, k2, ks, bad string // lights k1 and k2 and a switch ks in the kitchen, a light in the bath
	area, bathArea  string
}

// addKitchen adds the lights k1 and k2 and the switch ks in the room
// "Küche" and a light "bl" in the room "Bad".
func addKitchen(t *testing.T, f *engineFixture) kitchen {
	t.Helper()
	ctx := context.Background()
	err := f.reg.UpsertFromPlugin(ctx, "sim", devices.PluginDevice{ExternalID: "kd", Name: "Küche", SuggestedArea: "Küche",
		Capabilities: []devices.PluginCapability{
			{ExternalID: "k1", Key: "k1", Name: "Decke", Type: devices.CapLight},
			{ExternalID: "k2", Key: "k2", Name: "Leiste", Type: devices.CapLight},
			{ExternalID: "ks", Key: "ks", Name: "Steckdose", Type: devices.CapSwitch},
		}})
	if err == nil {
		err = f.reg.UpsertFromPlugin(ctx, "sim", devices.PluginDevice{ExternalID: "bd", Name: "Bad", SuggestedArea: "Bad",
			Capabilities: []devices.PluginCapability{{ExternalID: "bl", Key: "bl", Name: "Spiegel", Type: devices.CapLight}}})
	}
	if err != nil {
		t.Fatal(err)
	}
	k := kitchen{}
	for ext, dst := range map[string]*string{"k1": &k.k1, "k2": &k.k2, "ks": &k.ks, "bl": &k.bad} {
		id, err := f.reg.CapabilityBySource(ctx, "sim", ext)
		if err != nil {
			t.Fatal(err)
		}
		f.caps[ext], *dst = id, id
	}
	areas, err := f.reg.ListAreas(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range areas {
		switch a.Name {
		case "Küche":
			k.area = a.ID
		case "Bad":
			k.bathArea = a.ID
		}
	}
	f.report(t, "k1", `{"on":true,"brightness":60}`)
	f.report(t, "k2", `{"on":true,"brightness":30}`)
	f.report(t, "ks", `{"on":true}`)
	f.report(t, "bl", `{"on":true,"brightness":50}`)
	f.sim.takenWithArgs()
	return k
}

func (f *engineFixture) press1(t *testing.T) { t.Helper(); f.press(t, "press") }

func TestBrightnessStepOfOneLight(t *testing.T) {
	f := newEngineFixture(t)
	k := addKitchen(t, f)
	// Each rule has a button event of its own, so a press runs one of them.
	step := func(n int, event string) Automation {
		return f.rule(t, RunQueued, false, `{"type":"event","capability_id":"$button","events":["`+event+`"]}`, ``,
			fmt.Sprintf(`{"type":"brightness_step","capability_id":%q,"step":%d}`, k.k1, n))
	}
	run := func(a Automation, n int) Trace {
		f.press(t, a.Name)
		return f.waitTraces(t, a.ID, n)[n-1]
	}
	up := step(15, "press")
	up.Name = "press"
	tr := run(up, 1)
	if tr.Result != ResultOK || stepAt(t, tr, "actions[0]").Type != "brightness_step" {
		t.Fatalf("up: %s %s", tr.Result, tr.Steps)
	}
	wantCalls(t, f.sim.takenWithArgs(), "k1:set_brightness map[value:75]")

	// Clamped to 100; a light already there is left alone.
	f.report(t, "k1", `{"on":true,"brightness":95}`)
	run(up, 2)
	wantCalls(t, f.sim.takenWithArgs(), "k1:set_brightness map[value:100]")
	f.report(t, "k1", `{"on":true,"brightness":100}`)
	tr = run(up, 3)
	if s := stepAt(t, tr, "actions[0]"); s.Result != StepSkipped || s.Reason != ReasonAlreadyRight || tr.Result != ResultOK {
		t.Fatalf("at the top: %s %+v", tr.Result, s)
	}
	wantCalls(t, f.sim.takenWithArgs())

	// An off light starts from 0; an on light without a brightness from 100.
	f.report(t, "k1", `{"on":false}`)
	run(up, 4)
	wantCalls(t, f.sim.takenWithArgs(), "k1:set_brightness map[value:15]")
	f.report(t, "k1", `{"on":true}`)
	run(up, 5)
	wantCalls(t, f.sim.takenWithArgs()) // already 100

	// Down: below 0 the light is turned off; off stays off.
	down := step(-20, "double_press")
	down.Name = "double_press"
	f.report(t, "k1", `{"on":true,"brightness":15}`)
	run(down, 1)
	wantCalls(t, f.sim.takenWithArgs(), "k1:turn_off map[]")
	f.report(t, "k1", `{"on":false}`)
	tr = run(down, 2)
	if s := stepAt(t, tr, "actions[0]"); s.Reason != ReasonAlreadyRight {
		t.Fatalf("off: %+v", s)
	}
	wantCalls(t, f.sim.takenWithArgs())

	// An unavailable light is a failure of the step.
	f.reportAvail(t, "k1", devices.AvailUnavailable, "")
	tr = run(down, 3)
	if tr.Result != ResultError || stepAt(t, tr, "actions[0]").Result != StepUnavailable {
		t.Fatalf("unavailable: %s %s", tr.Result, tr.Steps)
	}
}

func TestBrightnessStepOfAGroupAndARoom(t *testing.T) {
	f := newEngineFixture(t)
	k := addKitchen(t, f)
	ctx := context.Background()
	// A group steps each member from its own brightness.
	g, err := f.reg.CreateGroup(ctx, "Küchenlicht", "", "", []string{k.k1, k.k2})
	if err != nil {
		t.Fatal(err)
	}
	gc, err := f.reg.GroupMembers(ctx, g.ID)
	if err != nil || len(gc) != 2 {
		t.Fatalf("members %v %v", gc, err)
	}
	var groupCap string
	if err := f.db.QueryRow(`SELECT id FROM capabilities WHERE device_id = ?`, g.ID).Scan(&groupCap); err != nil {
		t.Fatal(err)
	}
	a := f.rule(t, RunQueued, false, pressTrigger, ``, fmt.Sprintf(`{"type":"brightness_step","capability_id":%q,"step":-20}`, groupCap))
	f.press1(t)
	tr := f.waitTraces(t, a.ID, 1)[0]
	if tr.Result != ResultOK {
		t.Fatalf("group: %s %s", tr.Result, tr.Steps)
	}
	got := f.sim.takenWithArgs()
	slices.Sort(got)
	wantCalls(t, got, "k1:set_brightness map[value:40]", "k2:set_brightness map[value:10]")

	// A room steps its lights only (not the switch, not the lights of another room).
	f.report(t, "k1", `{"on":true,"brightness":60}`)
	f.report(t, "k2", `{"on":true,"brightness":30}`)
	f.sim.takenWithArgs()
	room := f.rule(t, RunQueued, false, `{"type":"event","capability_id":"$button","events":["double_press"]}`, ``,
		fmt.Sprintf(`{"type":"brightness_step","area_id":%q,"step":10}`, k.area))
	f.press(t, "double_press")
	tr = f.waitTraces(t, room.ID, 1)[0]
	if tr.Result != ResultOK || stepAt(t, tr, "actions[0].targets[0]").Type != "brightness_step" {
		t.Fatalf("room: %s %s", tr.Result, tr.Steps)
	}
	got = f.sim.takenWithArgs()
	slices.Sort(got)
	wantCalls(t, got, "k1:set_brightness map[value:70]", "k2:set_brightness map[value:40]")
}

func TestCommandOnTheLightsOfARoom(t *testing.T) {
	f := newEngineFixture(t)
	k := addKitchen(t, f)
	a := f.rule(t, RunQueued, false, pressTrigger, ``,
		fmt.Sprintf(`{"type":"command","area_id":%q,"name":"set_brightness","args":{"value":25}}`, k.area))
	f.press1(t)
	tr := f.waitTraces(t, a.ID, 1)[0]
	if tr.Result != ResultOK {
		t.Fatalf("%s %s", tr.Result, tr.Steps)
	}
	got := f.sim.takenWithArgs()
	slices.Sort(got)
	wantCalls(t, got, "k1:set_brightness map[value:25]", "k2:set_brightness map[value:25]")
}

// The owner's rights decide which lights of a room are reached: the ones the
// owner may not see are left out, the ones the owner may only see are skipped.
func TestRoomTargetsFollowTheOwnersRights(t *testing.T) {
	f := newEngineFixture(t)
	k := addKitchen(t, f)
	ctx := context.Background()
	bob := f.user(t, "bob")
	f.grant(t, bob, policy.TargetCapability, k.k1, policy.LevelControl)
	f.grant(t, bob, policy.TargetCapability, k.k2, policy.LevelView)
	f.grant(t, bob, policy.TargetCapability, f.caps["button"], policy.LevelView)
	def := func(event, body string) string {
		return fmt.Sprintf(`{"version":1,"triggers":[{"type":"event","capability_id":%q,"events":[%q]}],"conditions":[],"actions":[%s]}`, f.caps["button"], event, body)
	}
	mk := func(name, event, body string) Automation {
		a, err := f.svc.Create(ctx, NewRule{Name: name, Kind: KindEvent, Enabled: true, OwnerUserID: bob.UserID, Definition: []byte(def(event, body))})
		if err != nil {
			t.Fatal(err)
		}
		if err := f.eng.Reload(ctx, a.ID); err != nil {
			t.Fatal(err)
		}
		return a
	}
	step := mk("Schritt", "press", fmt.Sprintf(`{"type":"brightness_step","area_id":%q,"step":10}`, k.area))
	cmd := mk("Befehl", "double_press", fmt.Sprintf(`{"type":"command","area_id":%q,"name":"turn_off"}`, k.area))
	for i, a := range []Automation{step, cmd} {
		f.press(t, []string{"press", "double_press"}[i])
		tr := f.waitTraces(t, a.ID, 1)[0]
		if tr.Result != ResultOK {
			t.Fatalf("%s: %s %s", a.Name, tr.Result, tr.Steps)
		}
		ctrl := stepAt(t, tr, "actions[0].targets[0]")
		if ctrl.Result != StepOK || ctrl.CapabilityID != k.k1 {
			t.Fatalf("%s: the controllable light: %+v", a.Name, ctrl)
		}
		view := stepAt(t, tr, "actions[0].targets[1]")
		if view.Result != StepSkipped || view.Reason != ReasonNoRight || view.CapabilityID != k.k2 {
			t.Fatalf("%s: the light that may only be seen: %+v", a.Name, view)
		}
		for _, s := range steps(t, tr) {
			if s.CapabilityID == k.bad || s.CapabilityID == k.ks {
				t.Fatalf("%s: a step names a light of another room or a switch: %+v", a.Name, s)
			}
		}
	}
	got := f.sim.takenWithArgs()
	slices.Sort(got)
	wantCalls(t, got, "k1:set_brightness map[value:70]", "k1:turn_off map[]")

	// Nothing the owner may reach: skipped, not an error, and the lights are not named.
	carl := f.user(t, "carl")
	f.grant(t, carl, policy.TargetCapability, f.caps["button"], policy.LevelView)
	a, err := f.svc.Create(ctx, NewRule{Name: "Carl", Kind: KindEvent, Enabled: true, OwnerUserID: carl.UserID,
		Definition: []byte(def("press", fmt.Sprintf(`{"type":"brightness_step","area_id":%q,"step":10}`, k.area)))})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.eng.Reload(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	f.press1(t)
	tr := f.waitTraces(t, a.ID, 1)[0]
	if s := stepAt(t, tr, "actions[0]"); tr.Result != ResultOK || s.Result != StepSkipped || s.Reason != ReasonNoTarget || len(steps(t, tr)) != 1 {
		t.Fatalf("no light: %s %s", tr.Result, tr.Steps)
	}
}

func TestBrightnessStepDryRunAndSecurity(t *testing.T) {
	f := newEngineFixture(t)
	k := addKitchen(t, f)
	ctx := context.Background()
	a := f.rule(t, RunQueued, false, pressTrigger, ``, fmt.Sprintf(`{"type":"brightness_step","area_id":%q,"step":10}`, k.area))
	tr, err := f.eng.DryRun(ctx, a.ID, nil)
	if err != nil || stepAt(t, tr, "actions[0].targets[0]").Result != StepWouldRun {
		t.Fatalf("dry run: %v %s", err, tr.Steps)
	}
	wantCalls(t, f.sim.takenWithArgs())
	// A light that became security relevant is refused for a rule without the permission.
	sec := true
	if err := f.reg.UpdateCapability(ctx, k.k1, devices.CapabilityPatch{SecurityRelevant: &sec}); err != nil {
		t.Fatal(err)
	}
	f.press1(t)
	run := f.waitTraces(t, a.ID, 1)[0]
	if run.Result != ResultRefused || stepAt(t, run, "actions[0].targets[0]").Reason != ReasonSecurity {
		t.Fatalf("security relevant light: %s %s", run.Result, run.Steps)
	}
}

func TestValidateBrightnessStepAndAreaTargets(t *testing.T) {
	refs := newRefs()
	refs.caps["temp"] = CapInfo{Type: "sensor"}
	refs.caps["dimmer"] = CapInfo{Type: "light"}
	refs.caps["group"] = CapInfo{Type: "switch", Group: true}
	refs.caps["socket"] = CapInfo{Type: "switch"}
	step := func(body string) string { return `{"type":"brightness_step",` + body + `}` }
	for _, ok := range []string{
		step(`"capability_id":"dimmer","step":10`), step(`"capability_id":"group","step":-100`), step(`"area_id":"room1","step":5,"continue_on_error":true`),
		`{"type":"command","area_id":"room1","name":"turn_off"}`, `{"type":"command","area_id":"room2","name":"set_brightness","args":{"value":30}}`,
	} {
		if err := Validate(rule(eventDef(okTrigger, ``, ok)), refs); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, c := range []struct{ name, action, code string }{
		{"step 0", step(`"capability_id":"dimmer","step":0`), CodeInvalidValue},
		{"no step", step(`"capability_id":"dimmer"`), CodeInvalidValue},
		{"step too large", step(`"capability_id":"dimmer","step":101`), CodeInvalidValue},
		{"neither target", step(`"step":5`), CodeMissingField},
		{"both targets", step(`"capability_id":"dimmer","area_id":"room1","step":5`), CodeInvalidValue},
		{"unknown capability", step(`"capability_id":"zz","step":5`), CodeUnknownRef},
		{"unknown room", step(`"area_id":"zz","step":5`), CodeUnknownRef},
		{"a sensor", step(`"capability_id":"temp","step":5`), CodeInvalidValue},
		{"a plain socket", step(`"capability_id":"socket","step":5`), CodeInvalidValue},
		{"security relevant light", step(`"capability_id":"lock","step":5`), CodeSecurityNotAllow},
		{"command on a room and a capability", `{"type":"command","area_id":"room1","capability_id":"lamp","name":"turn_off"}`, CodeInvalidValue},
		{"command on a room, not a light command", `{"type":"command","area_id":"room1","name":"lock"}`, CodeInvalidValue},
		{"command on a room without a name", `{"type":"command","area_id":"room1"}`, CodeMissingField},
		{"command on an unknown room", `{"type":"command","area_id":"zz","name":"turn_off"}`, CodeUnknownRef},
	} {
		wantCode(t, Validate(rule(eventDef(okTrigger, ``, c.action)), refs), c.code)
	}
	// A state rule commands one capability.
	st := rule(`{"version":1,"condition":{"type":"mode","mode_id":"night"},"target":{"area_id":"room1","name":"turn_off"},"else_target":null,"delay_seconds":0}`)
	st.Kind = KindState
	wantCode(t, Validate(st, refs), CodeInvalidValue)
	// A RefChecker that does not know rooms treats every room as unknown.
	type onlyRefs struct{ RefChecker }
	wantCode(t, Validate(rule(eventDef(okTrigger, ``, step(`"area_id":"room1","step":5`))), onlyRefs{newRefs()}), CodeUnknownRef)
}

// Lights that cannot be dimmed or reached are skipped with a note; the others go on.
func TestBrightnessStepSkipsWhatCannotBeDimmedOrReached(t *testing.T) {
	f := newEngineFixture(t)
	k := addKitchen(t, f)
	f.report(t, "k1", `{"on":true}`) // on, no brightness: no dimmer
	f.reportAvail(t, "k2", devices.AvailUnavailable, "")
	// a third light in the room that works
	err := f.reg.UpsertFromPlugin(context.Background(), "sim", devices.PluginDevice{ExternalID: "kd", Name: "Küche", SuggestedArea: "Küche",
		Capabilities: []devices.PluginCapability{
			{ExternalID: "k1", Key: "k1", Name: "Decke", Type: devices.CapLight},
			{ExternalID: "k2", Key: "k2", Name: "Leiste", Type: devices.CapLight},
			{ExternalID: "ks", Key: "ks", Name: "Steckdose", Type: devices.CapSwitch},
			{ExternalID: "k3", Key: "k3", Name: "Spots", Type: devices.CapLight},
			{ExternalID: "k4", Key: "k4", Name: "Schalter-Lampe", Type: devices.CapLight, Attributes: map[string]any{"dimmable": false}},
		}})
	if err != nil {
		t.Fatal(err)
	}
	id, _ := f.reg.CapabilityBySource(context.Background(), "sim", "k3")
	f.caps["k3"] = id
	id4, _ := f.reg.CapabilityBySource(context.Background(), "sim", "k4")
	f.report(t, "k4", `{"on":false}`) // off, and a plugin says it cannot dim: no set_brightness
	f.report(t, "k3", `{"on":true,"brightness":50}`)
	f.sim.takenWithArgs()
	a := f.rule(t, RunQueued, false, pressTrigger, ``, fmt.Sprintf(`{"type":"brightness_step","area_id":%q,"step":10}`, k.area))
	f.press1(t)
	tr := f.waitTraces(t, a.ID, 1)[0]
	if tr.Result != ResultOK {
		t.Fatalf("%s %s", tr.Result, tr.Steps)
	}
	reasons := map[string]string{}
	for _, s := range steps(t, tr) {
		reasons[s.CapabilityID] = s.Reason
	}
	// k1 is on without a brightness: counts as 100, already at the top.
	if reasons[k.k1] != ReasonAlreadyRight || reasons[k.k2] != ReasonUnavailable || reasons[id4] != ReasonNotDimmable {
		t.Fatalf("reasons %v", reasons)
	}
	wantCalls(t, f.sim.takenWithArgs(), "k3:set_brightness map[value:60]")
	// A room command skips the unreachable light too.
	cmd := f.rule(t, RunQueued, false, `{"type":"event","capability_id":"$button","events":["double_press"]}`, ``,
		fmt.Sprintf(`{"type":"command","area_id":%q,"name":"turn_off"}`, k.area))
	f.press(t, "double_press")
	if tr := f.waitTraces(t, cmd.ID, 1)[0]; tr.Result != ResultOK {
		t.Fatalf("room command: %s %s", tr.Result, tr.Steps)
	}
}

// Two rules toggling the same rule at once: every toggle sees the state the
// previous one left.
func TestSwitchingTogglesOneAtATime(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	target := f.rule(t, RunQueued, false, `{"type":"state","capability_id":"$lamp","to":"on"}`, ``, fanOn)
	a := f.rule(t, RunQueued, true, pressTrigger, ``, fmt.Sprintf(`{"type":"automation","automation_ids":[%q],"toggle":true}`, target.ID))
	r := &runner{e: f.eng, a: a, actor: f.owner}
	n := &Node{Type: "automation", Toggle: true, AutomationIDs: []string{target.ID}}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r.switchOne(ctx, n, target.ID, fmt.Sprintf("p%d", i))
		}(i)
	}
	wg.Wait()
	if !enabledOf(t, f, target.ID) { // an even number of toggles
		t.Fatal("a toggle read a stale state")
	}
	// Refused switches (limit) are not counted before they happen: only the 8 made ones.
	if n := len(f.eng.switches[target.ID]); n != 8 {
		t.Fatalf("%d counted switches", n)
	}
}

func TestDryRunUnknownTriggerID(t *testing.T) {
	f := newEngineFixture(t)
	a := f.rule(t, RunQueued, false, `{"type":"event","capability_id":"$button","events":["press"],"id":"taste"}`, ``, fanOn)
	_, err := f.eng.DryRun(context.Background(), a.ID, &TriggerInfo{Type: "event", ID: "gibts-nicht"})
	wantCode(t, err, CodeUnknownRef)
	if _, err := f.eng.DryRun(context.Background(), a.ID, &TriggerInfo{Type: "event", ID: "taste"}); err != nil {
		t.Fatal(err)
	}
}
