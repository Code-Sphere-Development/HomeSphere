package devices

import (
	"context"
	"errors"
	"testing"

	"smarthome/internal/events"
	"smarthome/internal/policy"
)

// contact creates an available binary_sensor shown as display ("door",
// "window", "motion", ...) that actor a may see.
func (f *fixture) contact(t *testing.T, a policy.Actor, ext, display string) string {
	t.Helper()
	id := f.controllable(t, a, CapBinarySensor, ext)
	if display != "" {
		if err := f.reg.UpdateCapability(context.Background(), id, CapabilityPatch{DisplayOverride: &display}); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func (f *fixture) viewOf(t *testing.T, a policy.Actor, capID string) CapabilityView {
	t.Helper()
	list, err := f.reg.ListVisible(context.Background(), a)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range list {
		for _, c := range d.Capabilities {
			if c.ID == capID {
				return c
			}
		}
	}
	t.Fatalf("capability %s not visible", capID)
	return CapabilityView{}
}

func TestContactGroupCreateAndDerivedType(t *testing.T) {
	f := newFixture(t)
	f.commands(t)
	w1 := f.contact(t, policy.Actor{}, "w1", "window")
	w2 := f.contact(t, policy.Actor{}, "w2", "window")
	d1 := f.contact(t, policy.Actor{}, "d1", "door")
	d2 := f.contact(t, policy.Actor{}, "d2", "door")
	admin := f.user(t, "admin", true)

	g, gc := f.group(t, "Fenster", "", w1, w2)
	if c := f.groupCap(t, g); c.Type != CapBinarySensor {
		t.Fatalf("type %s, want binary_sensor", c.Type)
	}
	if v := f.viewOf(t, admin, gc); v.DisplayType != "window" {
		t.Fatalf("automatic display %q, want window", v.DisplayType)
	}
	// automatic: door only if every contact is a door
	_, doors := f.group(t, "Türen", "", d1, d2)
	if v := f.viewOf(t, admin, doors); v.DisplayType != "door" {
		t.Fatalf("automatic display %q, want door", v.DisplayType)
	}
	_, both := f.group(t, "Alles", "", w1, d1)
	if v := f.viewOf(t, admin, both); v.DisplayType != "window" {
		t.Fatalf("mixed contacts display %q, want window", v.DisplayType)
	}
	// override: door or window, nothing else
	_, forced := f.group(t, "Erzwungen", "door", w1, w2)
	if v := f.viewOf(t, admin, forced); v.DisplayType != "door" {
		t.Fatalf("override display %q, want door", v.DisplayType)
	}
	if _, err := f.reg.CreateGroup(context.Background(), "Licht?", "", "light", []string{w1}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("light display on a contact group: %v", err)
	}
	// changing members: the hint follows
	if err := f.reg.UpdateGroupMembers(context.Background(), g, []string{d1}); err != nil {
		t.Fatal(err)
	}
	if v := f.viewOf(t, admin, gc); v.DisplayType != "door" {
		t.Fatalf("display after update %q, want door", v.DisplayType)
	}
	// nested contact groups stay in their kind
	_, outer := f.group(t, "Haus", "", gc, doors)
	if c, _ := f.reg.GetCapability(context.Background(), outer); c.Type != CapBinarySensor {
		t.Fatalf("nested type %s", c.Type)
	}
}

func TestContactGroupRejectsMixAndOtherSensors(t *testing.T) {
	f := newFixture(t)
	f.commands(t)
	ctx := context.Background()
	w := f.contact(t, policy.Actor{}, "w", "window")
	motion := f.contact(t, policy.Actor{}, "m", "motion")
	plain := f.contact(t, policy.Actor{}, "p", "")
	light := f.controllable(t, policy.Actor{}, CapLight, "l")
	_, contactGrp := f.group(t, "Fenster", "", w)
	_, lightGrp := f.group(t, "Licht", "", light)

	for name, members := range map[string][]string{
		"window+light":       {w, light},
		"window+light group": {w, lightGrp},
		"light+window group": {light, contactGrp},
		"window group+light": {contactGrp, light},
		"motion":             {motion},
		"plain sensor":       {plain},
	} {
		_, err := f.reg.CreateGroup(ctx, name, "", "", members)
		if !errors.Is(err, ErrInvalid) || !errors.Is(err, ErrGroupMember) {
			t.Fatalf("%s: want ErrInvalid+ErrGroupMember, got %v", name, err)
		}
	}
	// the mix check also applies when members of an existing group change
	g, _ := f.group(t, "G", "", w)
	if err := f.reg.UpdateGroupMembers(ctx, g, []string{w, light}); !errors.Is(err, ErrGroupMember) {
		t.Fatalf("update with a mix: %v", err)
	}
	if c := f.groupCap(t, g); c.Type != CapBinarySensor {
		t.Fatalf("type changed by a rejected update: %s", c.Type)
	}
	// replacing all members switches the kind
	if err := f.reg.UpdateGroupMembers(ctx, g, []string{light}); err != nil {
		t.Fatal(err)
	}
	if c := f.groupCap(t, g); c.Type != CapLight {
		t.Fatalf("type %s, want light", c.Type)
	}
}

func TestContactGroupNoCommands(t *testing.T) {
	f := newFixture(t)
	env := f.commands(t)
	ctx := context.Background()
	admin := f.user(t, "admin", true)
	w := f.contact(t, admin, "w", "window")
	_, gc := f.group(t, "Fenster", "", w)
	specs, err := f.reg.OfferedCommands(ctx, admin, gc)
	if err != nil || len(specs) != 0 {
		t.Fatalf("offered %v %v", specs, err)
	}
	for _, name := range []string{"turn_on", "turn_off", "toggle"} {
		if _, err := f.reg.Execute(ctx, admin, gc, Command{Name: name}, ExecOptions{}); !errors.Is(err, ErrInvalidCommand) {
			t.Fatalf("%s: want ErrInvalidCommand, got %v", name, err)
		}
	}
	if got := env.disp.taken(); len(got) != 0 {
		t.Fatalf("dispatched %v", got)
	}
}

func TestContactGroupStateOpenCountsAndAvailability(t *testing.T) {
	f := newFixture(t)
	f.commands(t)
	w1 := f.contact(t, policy.Actor{}, "w1", "window")
	w2 := f.contact(t, policy.Actor{}, "w2", "window")
	w3 := f.contact(t, policy.Actor{}, "w3", "window")
	_, gc := f.group(t, "Fenster", "", w1, w2, w3)
	if s, av := f.groupState(t, gc); s.On || s.OnCount != 0 || s.MemberCount != 3 || av != AvailAvailable {
		t.Fatalf("initial %+v %s", s, av)
	}
	states, cancel := f.bus.Subscribe(16, events.KindState)
	defer cancel()
	f.report(t, "w2", AvailAvailable, `{"on":true}`)
	if s, _ := f.groupState(t, gc); !s.On || s.OnCount != 1 || s.MemberCount != 3 {
		t.Fatalf("1 of 3 open: %+v", s)
	}
	seen := false
	for len(states) > 0 {
		seen = seen || (<-states).Payload.(StateEvent).CapabilityID == gc
	}
	if !seen {
		t.Fatal("no state event for the contact group")
	}
	// An unreachable member is never open; the group stays available while one member is.
	f.report(t, "w2", AvailUnavailable, "")
	f.report(t, "w3", AvailUnavailable, "")
	if s, av := f.groupState(t, gc); s.On || s.OnCount != 0 || av != AvailAvailable {
		t.Fatalf("unavailable member counted: %+v %s", s, av)
	}
	f.report(t, "w1", AvailUnavailable, "")
	if _, av := f.groupState(t, gc); av != AvailUnavailable {
		t.Fatalf("all unavailable: %s", av)
	}
}

func TestContactGroupStatePerViewer(t *testing.T) {
	f := newFixture(t)
	f.commands(t)
	ctx := context.Background()
	u := f.user(t, "u", false)
	admin := f.user(t, "adm", true)
	visible := f.contact(t, u, "a", "window")
	hidden := f.contact(t, policy.Actor{}, "b", "window") // u may not see it
	_, gc := f.group(t, "Fenster", "", visible, hidden)
	f.report(t, "b", AvailAvailable, `{"on":true}`)

	st, ok, err := f.reg.GroupStateFor(ctx, u, gc)
	if err != nil || !ok {
		t.Fatalf("GroupStateFor: %v %v", ok, err)
	}
	if r := groupViewState(t, st); r.On || r.OnCount != 0 || r.MemberCount != 1 {
		t.Fatalf("user sees %+v, the hidden open window must not show", r)
	}
	f.report(t, "a", AvailAvailable, `{"on":true}`)
	st, _, _ = f.reg.GroupStateFor(ctx, u, gc)
	if r := groupViewState(t, st); !r.On || r.OnCount != 1 || r.MemberCount != 1 {
		t.Fatalf("user sees %+v, want 1 of 1 open", r)
	}
	if r := groupViewState(t, f.viewOf(t, admin, gc).State); !r.On || r.OnCount != 2 || r.MemberCount != 2 {
		t.Fatalf("admin sees %+v, want 2 of 2 open", r)
	}
}

// The relaxed trigger only concerns group capabilities: a sensor's type and
// a group's move to a type outside light/switch/binary_sensor stay refused.
func TestCapabilityTypeStaysImmutableOutsideGroups(t *testing.T) {
	f := newFixture(t)
	f.commands(t)
	w := f.contact(t, policy.Actor{}, "w", "window")
	_, gc := f.group(t, "Fenster", "", w)
	for id, typ := range map[string]string{w: "light", gc: "cover"} {
		if _, err := f.db.ExecContext(context.Background(), `UPDATE capabilities SET type = ? WHERE id = ?`, typ, id); err == nil {
			t.Fatalf("type of %s changed to %s", id, typ)
		}
	}
}
