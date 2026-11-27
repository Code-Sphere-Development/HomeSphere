package notify

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"
)

// namedChannel is a user channel with its own name.
type namedChannel struct {
	name string
	mu   sync.Mutex
	got  []string // user IDs
}

func (c *namedChannel) Name() string { return c.name }
func (c *namedChannel) Deliver(_ context.Context, userID string, _ Delivered) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.got = append(c.got, userID)
	return nil
}
func (c *namedChannel) users() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.got...)
}

// speaker is a device channel that reaches device IDs starting with "spk".
type speaker struct {
	mu  sync.Mutex
	got []string
}

func (s *speaker) Name() string { return "speaker" }
func (s *speaker) Supports(_ context.Context, id string) bool {
	return len(id) >= 3 && id[:3] == "spk"
}
func (s *speaker) DeliverDevice(_ context.Context, id string, n Delivered) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.got = append(s.got, id+":"+n.Title)
	return nil
}

func TestRecipientGroupsCRUD(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	anna := f.user(t, "anna")
	g, err := f.n.CreateGroup(ctx, " Familie ", []Member{{MemberDevice, "spk1"}, {MemberUser, anna.ID}, {MemberUser, anna.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if g.Name != "Familie" || !slices.Equal(g.Members, []Member{{MemberUser, anna.ID}, {MemberDevice, "spk1"}}) {
		t.Fatalf("created %+v", g)
	}
	if _, err := f.n.CreateGroup(ctx, "familie", nil); !errors.Is(err, ErrGroupName) {
		t.Fatalf("duplicate name (case-insensitive): %v", err)
	}
	for _, bad := range [][]Member{{{"role", "x"}}, {{MemberUser, " "}}} {
		if _, err := f.n.CreateGroup(ctx, "X", bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("bad members %v: %v", bad, err)
		}
	}
	if _, err := f.n.CreateGroup(ctx, "", nil); !errors.Is(err, ErrGroupName) {
		t.Fatalf("empty name: %v", err)
	}
	b, _ := f.n.CreateGroup(ctx, "Arbeit", nil)
	if list, _ := f.n.ListGroups(ctx); len(list) != 2 || list[0].Name != "Arbeit" || list[1].Name != "Familie" {
		t.Fatalf("list by name: %+v", list)
	}
	if g, err = f.n.UpdateGroup(ctx, g.ID, "Familie", []Member{{MemberDevice, "spk2"}}); err != nil || !slices.Equal(g.Members, []Member{{MemberDevice, "spk2"}}) {
		t.Fatalf("update: %+v %v", g, err)
	}
	if _, err := f.n.UpdateGroup(ctx, b.ID, "Familie", nil); !errors.Is(err, ErrGroupName) {
		t.Fatalf("rename to a taken name: %v", err)
	}
	if err := f.n.DeleteGroup(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.n.GetGroup(ctx, b.ID); !errors.Is(err, ErrGroupNotFound) {
		t.Fatalf("after delete: %v", err)
	}
	if err := f.n.DeleteGroup(ctx, b.ID); !errors.Is(err, ErrGroupNotFound) {
		t.Fatalf("delete twice: %v", err)
	}
}

func TestSendToGroupsAndChannels(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	anna, bob := f.user(t, "anna"), f.user(t, "bob")
	tg := &namedChannel{name: "telegram"}
	f.n.RegisterChannel(tg)
	spk := &speaker{}
	f.n.RegisterDeviceChannel(spk)
	if got := f.n.ChannelNames(); !slices.Equal(got, []string{"fake", "speaker", "telegram"}) {
		t.Fatalf("channel names: %v", got)
	}
	g, _ := f.n.CreateGroup(ctx, "Familie", []Member{{MemberUser, anna.ID}, {MemberDevice, "spk1"}, {MemberDevice, "tv1"}, {MemberUser, "gone"}})

	// The group reaches its user and the device a channel can reach.
	res := f.send(t, Notification{Title: "Essen", Recipients: Recipients{GroupIDs: []string{g.ID}}})
	f.flush()
	if !slices.Equal(res.Delivered, []string{anna.ID}) || !slices.Equal(res.Devices, []string{"spk1"}) || !slices.Equal(res.Undeliverable, []string{"tv1"}) {
		t.Fatalf("group send: %+v", res)
	}
	if len(f.list(t, bob)) != 0 || !slices.Equal(spk.got, []string{"spk1:Essen"}) || !slices.Equal(tg.users(), []string{anna.ID}) {
		t.Fatalf("delivered: speaker %v telegram %v", spk.got, tg.users())
	}

	// Channel selection: only Telegram; the center still gets it.
	before := f.ch.count()
	f.send(t, Notification{Title: "nur Telegram", Recipients: to(bob), Channels: []string{"telegram"}})
	f.flush()
	if f.ch.count() != before || !slices.Contains(tg.users(), bob.ID) || len(f.list(t, bob)) != 1 {
		t.Fatalf("channel selection: fake %d→%d telegram %v", before, f.ch.count(), tg.users())
	}
	// Devices honour it too: a speaker is not a selected channel here.
	res = f.send(t, Notification{Title: "leise", Recipients: Recipients{GroupIDs: []string{g.ID}}, Channels: []string{"telegram"}})
	if len(res.Devices) != 0 || !slices.Contains(res.Undeliverable, "spk1") {
		t.Fatalf("device channel not selected: %+v", res)
	}
	// A message about capabilities goes to no device.
	res = f.send(t, Notification{Title: "Tür", Recipients: Recipients{GroupIDs: []string{g.ID}}, CapabilityIDs: []string{f.cap}})
	if len(res.Devices) != 0 {
		t.Fatalf("capability message to a device: %+v", res)
	}
	// Devices alone are recipients; an empty or unknown group is none.
	dev, _ := f.n.CreateGroup(ctx, "Lautsprecher", []Member{{MemberDevice, "spk9"}})
	if res := f.send(t, Notification{Title: "Ding", Recipients: Recipients{GroupIDs: []string{dev.ID}}}); !slices.Equal(res.Devices, []string{"spk9"}) {
		t.Fatalf("devices only: %+v", res)
	}
	if _, err := f.n.Send(ctx, Notification{Title: "x", Recipients: Recipients{GroupIDs: []string{"nope"}}}, "t"); !errors.Is(err, ErrNoRecipients) {
		t.Fatalf("unknown group: %v", err)
	}
}

func TestCriticalRepeatsKeepChannelSelection(t *testing.T) {
	f := newFixture(t)
	anna := f.user(t, "anna")
	tg := &namedChannel{name: "telegram"}
	f.n.RegisterChannel(tg)
	f.send(t, Notification{Level: LevelCritical, Title: "Wasser", Recipients: to(anna), Channels: []string{"telegram"}})
	f.flush()
	f.clock.Advance(RepeatEvery + time.Second)
	f.flush()
	if f.ch.count() != 0 || len(tg.users()) != 2 {
		t.Fatalf("repeat ignored the selection: fake %d telegram %v", f.ch.count(), tg.users())
	}
}
