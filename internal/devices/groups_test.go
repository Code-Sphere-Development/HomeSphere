package devices

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"smarthome/internal/audit"
	"smarthome/internal/events"
	"smarthome/internal/policy"
)

// group creates a group and returns its device and capability ID.
func (f *fixture) group(t *testing.T, name, display string, members ...string) (string, string) {
	t.Helper()
	d, err := f.reg.CreateGroup(context.Background(), name, "", display, members)
	if err != nil {
		t.Fatal(err)
	}
	if !d.IsGroup {
		t.Fatal("not a group device")
	}
	return d.ID, f.groupCap(t, d.ID).ID
}

func (f *fixture) groupCap(t *testing.T, groupID string) Capability {
	t.Helper()
	dd, err := f.reg.GetDevice(context.Background(), groupID)
	if err != nil {
		t.Fatal(err)
	}
	if len(dd.Capabilities) != 1 {
		t.Fatalf("group has %d capabilities", len(dd.Capabilities))
	}
	return dd.Capabilities[0]
}

type groupState struct {
	On          bool `json:"on"`
	OnCount     int  `json:"on_count"`
	MemberCount int  `json:"member_count"`
	Brightness  *int `json:"brightness"`
	ColorTemp   *int `json:"color_temp"`
}

func (f *fixture) groupState(t *testing.T, capID string) (groupState, Availability) {
	t.Helper()
	s := f.state(t, capID)
	var g groupState
	if err := json.Unmarshal(s.Reported, &g); err != nil {
		t.Fatalf("group state %s: %v", s.Reported, err)
	}
	return g, s.Availability
}

func exts(calls []dispatchCall) map[string]string {
	out := map[string]string{}
	for _, c := range calls {
		out[c.ext] = c.cmd.Name
	}
	return out
}

func TestGroupMixedLightAndOutlet(t *testing.T) {
	f := newFixture(t)
	env := f.commands(t)
	ctx := context.Background()
	admin := f.user(t, "admin", true)
	l1 := f.controllable(t, admin, CapLight, "l1")
	l2 := f.controllable(t, admin, CapLight, "l2")
	plug := f.controllable(t, admin, CapSwitch, "s1")
	asLight := "light"
	if err := f.reg.UpdateCapability(ctx, plug, CapabilityPatch{DisplayOverride: &asLight}); err != nil {
		t.Fatal(err)
	}
	g, gc := f.group(t, "Decke", "", l1, l2, plug)
	if c := f.groupCap(t, g); c.Type != CapLight {
		t.Fatalf("group type %s, want light", c.Type)
	}
	res, err := f.reg.Execute(ctx, admin, gc, Command{Name: "set_brightness", Args: map[string]any{"value": 40}}, ExecOptions{})
	if err != nil {
		t.Fatal(err)
	}
	got := exts(env.disp.taken())
	if len(got) != 2 || got["l1"] != "set_brightness" || got["l2"] != "set_brightness" || len(res.Skipped) != 0 {
		t.Fatalf("dispatched %v skipped %v", got, res.Skipped)
	}
	if _, err := f.reg.Execute(ctx, admin, gc, Command{Name: "turn_on"}, ExecOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := exts(env.disp.taken()); len(got) != 3 {
		t.Fatalf("turn_on reached %v", got)
	}
	if _, err := f.reg.Execute(ctx, admin, gc, Command{Name: "unlock"}, ExecOptions{}); !errors.Is(err, ErrInvalidCommand) {
		t.Fatalf("want ErrInvalidCommand, got %v", err)
	}

	// shown as outlet now: the group is no longer all lights
	asOutlet := "outlet"
	if err := f.reg.UpdateCapability(ctx, plug, CapabilityPatch{DisplayOverride: &asOutlet}); err != nil {
		t.Fatal(err)
	}
	if c := f.groupCap(t, g); c.Type != CapSwitch {
		t.Fatalf("group type %s after display change, want switch", c.Type)
	}
	// brightness is still offered: at least one member can do it
	if _, err := f.reg.Execute(ctx, admin, gc, Command{Name: "set_brightness", Args: map[string]any{"value": 10}}, ExecOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := exts(env.disp.taken()); len(got) != 2 {
		t.Fatalf("brightness reached %v", got)
	}
	// a group of switches only has no brightness
	_, onlyPlug := f.group(t, "Stecker", "", plug)
	if _, err := f.reg.Execute(ctx, admin, onlyPlug, Command{Name: "set_brightness", Args: map[string]any{"value": 10}}, ExecOptions{}); !errors.Is(err, ErrInvalidCommand) {
		t.Fatalf("want ErrInvalidCommand, got %v", err)
	}
	// back to all lights after removing the outlet
	if err := f.reg.UpdateGroupMembers(ctx, g, []string{l1, l2}); err != nil {
		t.Fatal(err)
	}
	if c := f.groupCap(t, g); c.Type != CapLight {
		t.Fatalf("group type %s after membership change", c.Type)
	}
	if m, err := f.reg.GroupMembers(ctx, g); err != nil || len(m) != 2 || m[0] != l1 || m[1] != l2 {
		t.Fatalf("members %v %v", m, err)
	}
}

// TestGroupSkipsMembersWithoutRight is acceptance criterion 7.11.
func TestGroupSkipsMembersWithoutRight(t *testing.T) {
	f := newFixture(t)
	env := f.commands(t)
	ctx := context.Background()
	anna := f.user(t, "anna", false)
	a := f.controllable(t, anna, CapSwitch, "a")
	b := f.controllable(t, anna, CapSwitch, "b")
	c := f.controllable(t, policy.Actor{}, CapSwitch, "c")
	f.grant(t, anna, policy.TargetCapability, c, policy.LevelView)
	hidden := f.controllable(t, policy.Actor{}, CapLight, "hidden") // Level None for anna
	_, gc := f.group(t, "Alle", "", a, b, c, hidden)
	res, err := f.reg.Execute(ctx, anna, gc, Command{Name: "turn_on"}, ExecOptions{})
	if err != nil {
		t.Fatal(err)
	}
	got := exts(env.disp.taken())
	if len(got) != 2 || got["a"] == "" || got["b"] == "" {
		t.Fatalf("dispatched %v", got)
	}
	if len(res.Skipped) != 1 || res.Skipped[0] != c || res.SkippedHidden != 1 || !res.Pending {
		t.Fatalf("result %+v", res)
	}
	noLeak := func(res ExecResult, err error) {
		t.Helper()
		if strings.Contains(fmt.Sprintf("%+v", res), hidden) || (err != nil && strings.Contains(err.Error(), hidden)) {
			t.Fatalf("hidden member leaked: %+v %v", res, err)
		}
	}
	noLeak(res, err)
	// the hidden light's brightness is not offered to anna either
	_, err = f.reg.Execute(ctx, anna, gc, Command{Name: "set_brightness", Args: map[string]any{"value": 5}}, ExecOptions{})
	if !errors.Is(err, ErrInvalidCommand) {
		t.Fatalf("brightness via hidden member: %v", err)
	}
	noLeak(ExecResult{}, err)

	// unavailable members are skipped too
	f.report(t, "b", AvailUnavailable, "")
	res, err = f.reg.Execute(ctx, anna, gc, Command{Name: "turn_off"}, ExecOptions{})
	if err != nil || len(res.Skipped) != 2 || res.SkippedHidden != 1 {
		t.Fatalf("result %+v %v", res, err)
	}
	noLeak(res, err)
	if got := exts(env.disp.taken()); len(got) != 1 || got["a"] != "turn_off" {
		t.Fatalf("dispatched %v", got)
	}

	// nothing controllable: forbidden; nothing visible: not found
	bob := f.user(t, "bob", false)
	f.grant(t, bob, policy.TargetCapability, a, policy.LevelView)
	res, err = f.reg.Execute(ctx, bob, gc, Command{Name: "turn_on"}, ExecOptions{})
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("view only: want ErrForbidden, got %v", err)
	}
	if len(res.Skipped) != 1 || res.Skipped[0] != a || res.SkippedHidden != 3 {
		t.Fatalf("view only result %+v", res)
	}
	for _, id := range []string{b, c, hidden} {
		if strings.Contains(fmt.Sprintf("%+v", res), id) || strings.Contains(err.Error(), id) {
			t.Fatalf("invisible member %s leaked to bob: %+v %v", id, res, err)
		}
	}
	carl := f.user(t, "carl", false)
	if _, err := f.reg.Execute(ctx, carl, gc, Command{Name: "turn_on"}, ExecOptions{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("invisible: want ErrNotFound, got %v", err)
	}
	if n := len(env.disp.taken()); n != 0 {
		t.Fatalf("%d dispatches without right", n)
	}
}

func TestGroupCycleRejected(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := f.controllable(t, policy.Actor{}, CapSwitch, "a")
	g1, g1c := f.group(t, "G1", "", a)
	g2, g2c := f.group(t, "G2", "", g1c)
	_, g3c := f.group(t, "G3", "", g2c)
	if err := f.reg.UpdateGroupMembers(ctx, g1, []string{a, g3c}); !errors.Is(err, ErrGroupCycle) {
		t.Fatalf("indirect cycle: want ErrGroupCycle, got %v", err)
	}
	if err := f.reg.UpdateGroupMembers(ctx, g2, []string{g2c}); !errors.Is(err, ErrGroupCycle) {
		t.Fatalf("self: want ErrGroupCycle, got %v", err)
	}
	if m, _ := f.reg.GroupMembers(ctx, g1); len(m) != 1 || m[0] != a {
		t.Fatalf("members changed by rejected update: %v", m)
	}
	lock := f.controllable(t, policy.Actor{}, CapLock, "lock")
	sensor := f.controllable(t, policy.Actor{}, CapSensor, "sensor")
	for name, members := range map[string][]string{
		"lock":      {a, lock},
		"sensor":    {sensor},
		"empty":     nil,
		"duplicate": {a, a},
		"unknown":   {"nope"},
	} {
		if _, err := f.reg.CreateGroup(ctx, "X", "", "", members); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: want ErrInvalid, got %v", name, err)
		}
	}
	if _, err := f.reg.CreateGroup(ctx, " ", "", "", []string{a}); !errors.Is(err, ErrInvalid) {
		t.Errorf("blank name: %v", err)
	}
	if _, err := f.reg.CreateGroup(ctx, "X", "", "door", []string{a}); !errors.Is(err, ErrInvalid) {
		t.Errorf("incompatible display: %v", err)
	}
	if err := f.reg.UpdateGroupMembers(ctx, a, []string{a}); !errors.Is(err, ErrNotFound) {
		t.Errorf("update on a non-group: %v", err)
	}
}

func TestGroupStateCounts(t *testing.T) {
	f := newFixture(t)
	f.commands(t)
	a := f.controllable(t, policy.Actor{}, CapSwitch, "a")
	b := f.controllable(t, policy.Actor{}, CapSwitch, "b")
	c := f.controllable(t, policy.Actor{}, CapLight, "c")
	g, gc := f.group(t, "Alle", "", a, b, c)
	_, outer := f.group(t, "Außen", "", gc)
	if s, av := f.groupState(t, gc); s.On || s.OnCount != 0 || s.MemberCount != 3 || av != AvailAvailable {
		t.Fatalf("initial %+v %s", s, av)
	}
	states, cancel := f.bus.Subscribe(16, events.KindState)
	defer cancel()
	f.report(t, "a", AvailAvailable, `{"on":true}`)
	f.report(t, "c", AvailAvailable, `{"on":true,"brightness":20}`)
	if s, _ := f.groupState(t, gc); !s.On || s.OnCount != 2 || s.MemberCount != 3 {
		t.Fatalf("2 of 3: %+v", s)
	}
	if s, _ := f.groupState(t, outer); !s.On || s.OnCount != 1 || s.MemberCount != 1 {
		t.Fatalf("nested: %+v", s)
	}
	seen := map[string]bool{}
	for len(states) > 0 {
		seen[(<-states).Payload.(StateEvent).CapabilityID] = true
	}
	if !seen[gc] || !seen[outer] {
		t.Fatalf("no state event for the groups: %v", seen)
	}
	// unavailable is never "on", and the group is available while one member is
	f.report(t, "a", AvailUnavailable, "")
	f.report(t, "b", AvailUnavailable, "")
	if s, av := f.groupState(t, gc); s.OnCount != 1 || av != AvailAvailable {
		t.Fatalf("one available: %+v %s", s, av)
	}
	f.report(t, "c", AvailUnavailable, "")
	if s, av := f.groupState(t, gc); s.On || s.OnCount != 0 || av != AvailUnavailable {
		t.Fatalf("none available: %+v %s", s, av)
	}
	if _, av := f.groupState(t, outer); av != AvailUnavailable {
		t.Fatalf("nested availability %s", av)
	}
	// removing a member (device deleted) updates the counts
	dev, _ := f.reg.GetCapability(context.Background(), b)
	if err := f.reg.DeleteDevice(context.Background(), dev.DeviceID); err != nil {
		t.Fatal(err)
	}
	if s, _ := f.groupState(t, gc); s.MemberCount != 2 {
		t.Fatalf("after member deletion %+v", s)
	}
	// deleting the inner group empties the outer one
	if err := f.reg.DeleteDevice(context.Background(), g); err != nil {
		t.Fatal(err)
	}
	if s, av := f.groupState(t, outer); s.MemberCount != 0 || av != AvailUnknown {
		t.Fatalf("empty group %+v %s", s, av)
	}
}

func TestGroupToggleFollowsGroupState(t *testing.T) {
	f := newFixture(t)
	env := f.commands(t)
	ctx := context.Background()
	admin := f.user(t, "admin", true)
	a := f.controllable(t, admin, CapSwitch, "a")
	b := f.controllable(t, admin, CapSwitch, "b")
	_, gc := f.group(t, "G", "", a, b)
	f.report(t, "a", AvailAvailable, `{"on":true}`)
	if _, err := f.reg.Execute(ctx, admin, gc, Command{Name: "toggle"}, ExecOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := exts(env.disp.taken()); got["a"] != "turn_off" || got["b"] != "turn_off" {
		t.Fatalf("toggle of an on group: %v", got)
	}
}

func TestGroupConfirmationAndPINApplyPerMember(t *testing.T) {
	f := newFixture(t)
	env := f.commands(t)
	ctx := context.Background()
	anna := f.user(t, "anna", false)
	a := f.controllable(t, anna, CapSwitch, "a")
	b := f.controllable(t, anna, CapSwitch, "b")
	yes := true
	if err := f.reg.UpdateCapability(ctx, b, CapabilityPatch{SecurityRelevant: &yes, RequirePIN: &yes}); err != nil {
		t.Fatal(err)
	}
	if err := f.ident.SetPIN(ctx, anna.UserID, "4711"); err != nil {
		t.Fatal(err)
	}
	_, gc := f.group(t, "G", "", a, b)
	if _, err := f.reg.Execute(ctx, anna, gc, Command{Name: "turn_on"}, ExecOptions{}); !errors.Is(err, ErrConfirmationRequired) {
		t.Fatalf("want ErrConfirmationRequired, got %v", err)
	}
	if _, err := f.reg.Execute(ctx, anna, gc, Command{Name: "turn_on"}, ExecOptions{Confirm: true, PIN: "1"}); !errors.Is(err, ErrPINInvalid) {
		t.Fatalf("want ErrPINInvalid, got %v", err)
	}
	if n := len(env.disp.taken()); n != 0 {
		t.Fatalf("group partially executed (%d dispatches)", n)
	}
	if n := len(env.failures()); n != 1 {
		t.Fatalf("one wrong PIN counted %d times", n)
	}
	if _, err := f.reg.Execute(ctx, anna, gc, Command{Name: "turn_on"}, ExecOptions{Confirm: true, PIN: "4711"}); err != nil {
		t.Fatal(err)
	}
	if n := len(env.disp.taken()); n != 2 {
		t.Fatalf("%d dispatches", n)
	}
}

func TestGroupVisibility(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	area := f.area(t, "Wohnzimmer")
	anna := f.user(t, "anna", false)
	a := f.controllable(t, policy.Actor{}, CapSwitch, "a")
	b := f.controllable(t, policy.Actor{}, CapSwitch, "b")
	gd, err := f.reg.CreateGroup(ctx, "G", area.ID, "", []string{a, b})
	if err != nil {
		t.Fatal(err)
	}
	gc := f.groupCap(t, gd.ID).ID
	// a grant on the group's area does not open the group: no group grants
	f.grant(t, anna, policy.TargetArea, area.ID, policy.LevelControl)
	f.grant(t, anna, policy.TargetCapability, gc, policy.LevelControl)
	find := func() *CapabilityView {
		vs, err := f.reg.ListVisible(ctx, anna)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range vs {
			for i := range v.Capabilities {
				if v.Capabilities[i].ID == gc {
					return &v.Capabilities[i]
				}
			}
		}
		return nil
	}
	if v := find(); v != nil {
		t.Fatalf("group visible without a visible member: %+v", v)
	}
	f.grant(t, anna, policy.TargetCapability, a, policy.LevelView)
	v := find()
	if v == nil || v.Level != policy.LevelView || v.DisplayType != "switch" {
		t.Fatalf("group view %+v", v)
	}
	f.grant(t, anna, policy.TargetCapability, b, policy.LevelControl)
	if v := find(); v == nil || v.Level != policy.LevelControl {
		t.Fatalf("group view %+v", v)
	}
}

// TestGroupsAreNotPluginDevices: ingest and merge never touch groups.
func TestGroupsAreNotPluginDevices(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.upsert(t, "hass", PluginDevice{ExternalID: "x", Name: "X", Capabilities: []PluginCapability{sw("x.1"), sw("x.2")}})
	x1, x2 := f.capOf(t, "hass", "x.1"), f.capOf(t, "hass", "x.2")
	g, gc := f.group(t, "G", "", x1.ID)
	if _, err := f.reg.MergeDevices(ctx, g, x1.DeviceID); !errors.Is(err, ErrInvalid) {
		t.Fatalf("merge into group: %v", err)
	}
	if _, err := f.reg.MergeDevices(ctx, x1.DeviceID, g); !errors.Is(err, ErrInvalid) {
		t.Fatalf("merge group away: %v", err)
	}
	if err := f.reg.AssignCapability(ctx, x2.ID, g); !errors.Is(err, ErrInvalid) {
		t.Fatalf("assign into group: %v", err)
	}
	if err := f.reg.AssignCapability(ctx, gc, x1.DeviceID); !errors.Is(err, ErrInvalid) {
		t.Fatalf("assign group capability: %v", err)
	}
	if _, err := f.reg.SplitCapability(ctx, gc); !errors.Is(err, ErrInvalid) {
		t.Fatalf("split group capability: %v", err)
	}
	// a plugin report removing every capability of its device leaves the group alone
	f.upsert(t, "hass", PluginDevice{ExternalID: "x", Name: "X"})
	if _, err := f.reg.GetDevice(ctx, g); err != nil {
		t.Fatalf("group gone after ingest: %v", err)
	}
	if s, _ := f.groupState(t, gc); s.MemberCount != 0 {
		t.Fatalf("member survived its capability: %+v", s)
	}
	// plugins cannot report state for a group
	if n := f.count(t, `SELECT COUNT(*) FROM capability_sources WHERE capability_id = ?`, gc); n != 0 {
		t.Fatal("group capability has a plugin source")
	}
}

func offered(specs []CommandSpec) map[string]bool {
	out := map[string]bool{}
	for _, c := range specs {
		out[c.Name] = true
	}
	return out
}

// TestOfferedCommandsMatchExecute: what a group offers follows its visible
// members, not its display type, and Execute accepts exactly that.
func TestOfferedCommandsMatchExecute(t *testing.T) {
	f := newFixture(t)
	env := f.commands(t)
	ctx := context.Background()
	admin := f.user(t, "admin", true)
	light := f.controllable(t, admin, CapLight, "l")
	plug := f.controllable(t, admin, CapSwitch, "p1")
	plug2 := f.controllable(t, admin, CapSwitch, "p2")
	asLight := "light"
	for _, c := range []string{plug, plug2} {
		if err := f.reg.UpdateCapability(ctx, c, CapabilityPatch{DisplayOverride: &asLight}); err != nil {
			t.Fatal(err)
		}
	}
	// a switch group containing a real light offers brightness
	asOutlet := "outlet"
	if err := f.reg.UpdateCapability(ctx, plug, CapabilityPatch{DisplayOverride: &asOutlet}); err != nil {
		t.Fatal(err)
	}
	sg, sgc := f.group(t, "Gemischt", "", light, plug)
	if f.groupCap(t, sg).Type != CapSwitch {
		t.Fatal("expected a switch group")
	}
	cmds, err := f.reg.OfferedCommands(ctx, admin, sgc)
	if err != nil {
		t.Fatal(err)
	}
	if o := offered(cmds); !o["set_brightness"] || !o["set_color"] || !o["toggle"] || len(o) != 6 {
		t.Fatalf("switch group with a light offers %v", o)
	}
	if _, err := f.reg.Execute(ctx, admin, sgc, Command{Name: "set_brightness", Args: map[string]any{"value": 30}}, ExecOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := exts(env.disp.taken()); len(got) != 1 || got["l"] != "set_brightness" {
		t.Fatalf("brightness reached %v", got)
	}
	// a light group of switches shown as lights offers no brightness
	lg, lgc := f.group(t, "Stecker als Licht", "", plug2)
	if f.groupCap(t, lg).Type != CapLight {
		t.Fatal("expected a light group")
	}
	cmds, _ = f.reg.OfferedCommands(ctx, admin, lgc)
	if o := offered(cmds); o["set_brightness"] || len(o) != 3 {
		t.Fatalf("light group of switches offers %v", o)
	}
	if _, err := f.reg.Execute(ctx, admin, lgc, Command{Name: "set_brightness", Args: map[string]any{"value": 30}}, ExecOptions{}); !errors.Is(err, ErrInvalidCommand) {
		t.Fatalf("want ErrInvalidCommand, got %v", err)
	}
	// only visible members count; invisible groups and capabilities are not found
	anna := f.user(t, "anna", false)
	f.grant(t, anna, policy.TargetCapability, plug, policy.LevelView)
	cmds, err = f.reg.OfferedCommands(ctx, anna, sgc)
	if o := offered(cmds); err != nil || o["set_brightness"] || len(o) != 3 {
		t.Fatalf("anna sees %v (%v)", o, err)
	}
	if _, err := f.reg.OfferedCommands(ctx, anna, lgc); !errors.Is(err, ErrNotFound) {
		t.Fatalf("invisible group: %v", err)
	}
	if _, err := f.reg.OfferedCommands(ctx, anna, light); !errors.Is(err, ErrNotFound) {
		t.Fatalf("invisible capability: %v", err)
	}
	if cmds, err := f.reg.OfferedCommands(ctx, anna, plug); err != nil || len(cmds) != len(Commands(CapSwitch)) {
		t.Fatalf("plain capability: %v %v", cmds, err)
	}
	if _, err := f.reg.OfferedCommands(ctx, anna, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
}

// TestGroupFailureAuditedOnMember: a security relevant failure through a
// group is recorded on the member, security relevant, and the group entry too.
func TestGroupFailureAuditedOnMember(t *testing.T) {
	f := newFixture(t)
	env := f.commands(t)
	ctx := context.Background()
	anna := f.user(t, "anna", false)
	a := f.controllable(t, anna, CapSwitch, "a")
	gate := f.controllable(t, anna, CapSwitch, "gate")
	yes := true
	if err := f.reg.UpdateCapability(ctx, gate, CapabilityPatch{SecurityRelevant: &yes, RequirePIN: &yes}); err != nil {
		t.Fatal(err)
	}
	if err := f.ident.SetPIN(ctx, anna.UserID, "4711"); err != nil {
		t.Fatal(err)
	}
	_, gc := f.group(t, "G", "", a, gate)
	if _, err := f.reg.Execute(ctx, anna, gc, Command{Name: "turn_on"}, ExecOptions{Confirm: true, PIN: "0000"}); !errors.Is(err, ErrPINInvalid) {
		t.Fatal(err)
	}
	member, _, err := env.log.List(ctx, audit.Filter{TargetID: gate, SecurityOnly: true})
	if err != nil || len(member) != 1 || member[0].Result != ResultPINInvalid {
		t.Fatalf("member entry %+v %v", member, err)
	}
	group, _, _ := env.log.List(ctx, audit.Filter{TargetID: gc, SecurityOnly: true})
	if len(group) != 1 || group[0].Result != ResultPINInvalid {
		t.Fatalf("group entry %+v", group)
	}
	// success through the group: the summary is security relevant too
	if _, err := f.reg.Execute(ctx, anna, gc, Command{Name: "turn_on"}, ExecOptions{Confirm: true, PIN: "4711"}); err != nil {
		t.Fatal(err)
	}
	group, _, _ = env.log.List(ctx, audit.Filter{TargetID: gc, SecurityOnly: true})
	if len(group) != 2 || group[0].Result != ResultOK {
		t.Fatalf("group entries %+v", group)
	}
}

func TestCapabilityLevel(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	area := f.area(t, "Flur")
	anna := f.user(t, "anna", false)
	a := f.controllable(t, policy.Actor{}, CapSwitch, "a")
	b := f.controllable(t, policy.Actor{}, CapSwitch, "b")
	gd, err := f.reg.CreateGroup(ctx, "G", area.ID, "", []string{a, b})
	if err != nil {
		t.Fatal(err)
	}
	gc := f.groupCap(t, gd.ID).ID
	_, outer := f.group(t, "Außen", "", gc)
	f.grant(t, anna, policy.TargetArea, area.ID, policy.LevelControl) // the group's area: does not count
	f.grant(t, anna, policy.TargetDevice, gd.ID, policy.LevelControl) // nor the group device
	level := func(id string) policy.Level {
		t.Helper()
		l, err := f.reg.CapabilityLevel(ctx, anna, id)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	if level(gc) != policy.LevelNone || level(outer) != policy.LevelNone || level(a) != policy.LevelNone {
		t.Fatal("level without member grants")
	}
	f.grant(t, anna, policy.TargetCapability, a, policy.LevelView)
	f.grant(t, anna, policy.TargetCapability, b, policy.LevelControl)
	if level(a) != policy.LevelView || level(b) != policy.LevelControl || level(gc) != policy.LevelControl || level(outer) != policy.LevelControl {
		t.Fatalf("levels a=%d b=%d g=%d outer=%d", level(a), level(b), level(gc), level(outer))
	}
	if _, err := f.reg.CapabilityLevel(ctx, anna, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
}

func TestGroupAverageBrightness(t *testing.T) {
	f := newFixture(t)
	f.commands(t)
	a := f.controllable(t, policy.Actor{}, CapLight, "a")
	b := f.controllable(t, policy.Actor{}, CapLight, "b")
	c := f.controllable(t, policy.Actor{}, CapLight, "c")
	_, gc := f.group(t, "Lampen", "", a, b, c)
	if s, _ := f.groupState(t, gc); s.Brightness != nil || s.ColorTemp != nil {
		t.Fatalf("all off: %+v", s)
	}
	f.report(t, "a", AvailAvailable, `{"on":true,"brightness":40,"color_temp":3000}`)
	f.report(t, "b", AvailAvailable, `{"on":true,"brightness":81,"color_temp":4000}`)
	f.report(t, "c", AvailAvailable, `{"on":false,"brightness":10}`)
	s, _ := f.groupState(t, gc)
	if s.Brightness == nil || *s.Brightness != 61 || s.ColorTemp == nil || *s.ColorTemp != 3500 {
		t.Fatalf("average of the lit members: %+v", s)
	}
	// one lit member without colour temperature: no group value for it
	f.report(t, "b", AvailAvailable, `{"on":true,"brightness":80}`)
	s, _ = f.groupState(t, gc)
	if s.Brightness == nil || *s.Brightness != 60 || s.ColorTemp != nil {
		t.Fatalf("partial colour temperature: %+v", s)
	}
	// an unavailable member does not count
	f.report(t, "a", AvailUnavailable, "")
	if s, _ = f.groupState(t, gc); s.Brightness == nil || *s.Brightness != 80 {
		t.Fatalf("unavailable member: %+v", s)
	}
	// the actor view derives the same values
	st, ok, err := f.reg.GroupStateFor(context.Background(), f.user(t, "adm", true), gc)
	if err != nil || !ok {
		t.Fatalf("GroupStateFor: %v %v", ok, err)
	}
	var g groupState
	if err := json.Unmarshal(st.Reported, &g); err != nil || g.Brightness == nil || *g.Brightness != 80 {
		t.Fatalf("visible state %s %v", st.Reported, err)
	}
}
