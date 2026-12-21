package notify

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"smarthome/internal/automations"
	"smarthome/internal/devices"
	"smarthome/internal/events"
	"smarthome/internal/identity"
	"smarthome/internal/policy"
	"smarthome/internal/store"
)

// testClock is a manual clock: timers fire inside Advance.
type testClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*testTimer
}

type testTimer struct {
	at      time.Time
	f       func()
	stopped atomic.Bool
}

func (t *testTimer) Stop() bool { t.stopped.Store(true); return true }

func (c *testClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }

func (c *testClock) AfterFunc(d time.Duration, f func()) Timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &testTimer{at: c.now.Add(d), f: f}
	c.timers = append(c.timers, t)
	return t
}

// Advance moves time forward, running due timers in order at their time.
func (c *testClock) Advance(d time.Duration) {
	end := c.Now().Add(d)
	for {
		c.mu.Lock()
		var next *testTimer
		for _, t := range c.timers {
			if !t.stopped.Load() && !t.at.After(end) && (next == nil || t.at.Before(next.at)) {
				next = t
			}
		}
		if next == nil {
			c.now = end
			c.mu.Unlock()
			return
		}
		next.stopped.Store(true)
		if next.at.After(c.now) {
			c.now = next.at
		}
		c.mu.Unlock()
		next.f()
	}
}

type fakeChannel struct {
	sync func() // waits until queued deliveries are done
	mu   sync.Mutex
	got  []Delivered
	user []string
}

func (f *fakeChannel) Name() string { return "fake" }
func (f *fakeChannel) Deliver(_ context.Context, userID string, n Delivered) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, n)
	f.user = append(f.user, userID)
	return nil
}
func (f *fakeChannel) count() int {
	if f.sync != nil {
		f.sync()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.got)
}

type fixture struct {
	n     *Notifier
	db    *store.DB
	ident *identity.Service
	pst   *policy.Store
	bus   *events.Bus
	clock *testClock
	ch    *fakeChannel
	cap   string // a capability (lamp)
	loc   *time.Location
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "n.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	bus := events.New()
	ident := identity.NewService(db, bus)
	pst := policy.NewStore(db, bus)
	pe := policy.NewEngine(pst, policy.NewIdentityLookup(ident), nil)
	done := make(chan struct{})
	go func() { pe.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	reg := devices.NewRegistry(db, bus, pe, pst)
	if err := reg.UpsertFromPlugin(ctx, "sim", devices.PluginDevice{ExternalID: "dev", Name: "Flur", Capabilities: []devices.PluginCapability{
		{ExternalID: "lamp", Key: "lamp", Name: "Lampe", Type: devices.CapLight},
	}}); err != nil {
		t.Fatal(err)
	}
	capID, err := reg.CapabilityBySource(ctx, "sim", "lamp")
	if err != nil {
		t.Fatal(err)
	}
	loc := time.UTC
	clock := &testClock{now: time.Date(2026, 11, 21, 12, 0, 0, 0, loc)}
	f := &fixture{db: db, ident: ident, pst: pst, bus: bus, clock: clock, ch: &fakeChannel{}, cap: capID, loc: loc}
	f.n = New(Config{DB: db, Users: ident, Access: reg, Bus: bus, Clock: clock, Location: func() *time.Location { return loc }})
	f.ch.sync = f.flush
	f.n.RegisterChannel(f.ch)
	t.Cleanup(f.n.Close)
	return f
}

// flush waits until the delivery worker has handled everything queued.
func (f *fixture) flush() { f.n.disp.pending.Wait() }

func (f *fixture) user(t *testing.T, name string) identity.User {
	t.Helper()
	u, err := f.ident.CreateUser(context.Background(), identity.NewUser{Username: name, DisplayName: name, Kind: identity.KindPerson})
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func (f *fixture) role(t *testing.T, name string, users ...identity.User) identity.Role {
	t.Helper()
	r, err := f.ident.CreateRole(context.Background(), name, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range users {
		got, _ := f.ident.GetUser(context.Background(), u.ID)
		if err := f.ident.SetUserRoles(context.Background(), u.ID, append(got.RoleIDs, r.ID)); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func (f *fixture) grantView(t *testing.T, u identity.User) {
	t.Helper()
	if _, err := f.pst.Create(context.Background(), policy.Grant{UserID: u.ID, Target: policy.TargetAll, Level: policy.LevelView}); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) send(t *testing.T, n Notification) SendResult {
	t.Helper()
	res, err := f.n.Send(context.Background(), n, "test")
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func (f *fixture) list(t *testing.T, u identity.User) []Entry {
	t.Helper()
	es, _, _, err := f.n.List(context.Background(), u.ID, 50, "")
	if err != nil {
		t.Fatal(err)
	}
	return es
}

func to(u ...identity.User) Recipients {
	var r Recipients
	for _, x := range u {
		r.UserIDs = append(r.UserIDs, x.ID)
	}
	return r
}

// Review Focus 4: a notification about a device sent to a role holding a
// guest without view right: the guest gets nothing, the others do.
func TestNotifyFiltersByViewRight(t *testing.T) {
	f := newFixture(t)
	anna, bob, guest := f.user(t, "anna"), f.user(t, "bob"), f.user(t, "gast")
	f.grantView(t, anna)
	f.grantView(t, bob)
	family := f.role(t, "family", anna, bob, guest)

	res := f.send(t, Notification{Level: LevelWarning, Title: "Lampe", CapabilityIDs: []string{f.cap},
		Recipients: Recipients{RoleIDs: []string{family.ID}}})
	if !slices.Equal(res.Omitted, []string{guest.ID}) || len(res.Delivered) != 2 {
		t.Fatalf("result %+v", res)
	}
	if len(f.list(t, anna)) != 1 || len(f.list(t, bob)) != 1 {
		t.Fatal("entitled users must get the entry")
	}
	if got := f.list(t, guest); len(got) != 0 {
		t.Fatalf("guest got %v", got)
	}
	f.flush()
	for _, u := range f.ch.user {
		if u == guest.ID {
			t.Fatal("channel delivery to the guest")
		}
	}
	// Without capabilities the guest is a recipient like anyone.
	f.send(t, Notification{Title: "Hallo", Recipients: Recipients{RoleIDs: []string{family.ID}}})
	if len(f.list(t, guest)) != 1 {
		t.Fatal("a message without capabilities reaches the whole role")
	}
	// A capability that no longer exists restricts nobody: the live one
	// still decides (bob has no right on it).
	res = f.send(t, Notification{Title: "x", CapabilityIDs: []string{"gone", f.cap}, Recipients: Recipients{UserIDs: []string{anna.ID, guest.ID}}})
	if !slices.Equal(res.Delivered, []string{anna.ID}) || !slices.Equal(res.Omitted, []string{guest.ID}) {
		t.Fatalf("deleted capability among live ones: %+v", res)
	}
}

func TestNotifyRecipients(t *testing.T) {
	f := newFixture(t)
	anna, bob, off := f.user(t, "anna"), f.user(t, "bob"), f.user(t, "off")
	off.Disabled = true
	if err := f.ident.UpdateUser(context.Background(), off); err != nil {
		t.Fatal(err)
	}
	if _, err := f.n.Send(context.Background(), Notification{Title: "x"}, "t"); !errors.Is(err, ErrNoRecipients) {
		t.Fatalf("no recipients: %v", err)
	}
	if _, err := f.n.Send(context.Background(), Notification{Level: "loud", Title: "x", Recipients: to(anna)}, "t"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid level: %v", err)
	}
	res := f.send(t, Notification{Title: "alle", Recipients: Recipients{AllUsers: true}})
	if len(res.Delivered) != 2 || len(f.list(t, off)) != 0 {
		t.Fatalf("all users: %+v", res)
	}
	// The admins selector reaches administrators only, including ones
	// added later.
	root := f.user(t, "root")
	root.IsAdmin = true
	if err := f.ident.UpdateUser(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	if res := f.send(t, Notification{Title: "admins", Recipients: Recipients{Admins: true}}); len(res.Delivered) != 1 || res.Delivered[0] != root.ID {
		t.Fatalf("admins: %+v", res)
	}
	f.send(t, Notification{Title: "nur anna", Recipients: to(anna)})
	if len(f.list(t, anna)) != 2 || len(f.list(t, bob)) != 1 {
		t.Fatal("explicit user recipients")
	}
}

func TestDedupeWithinWindow(t *testing.T) {
	f := newFixture(t)
	anna := f.user(t, "anna")
	n := Notification{Level: LevelInfo, Title: "Tür", Key: "door", Recipients: to(anna)}
	f.send(t, n)
	f.clock.Advance(4 * time.Minute)
	n.Body = "zweite"
	res := f.send(t, n)
	if res.Merged != 1 {
		t.Fatalf("merged %d", res.Merged)
	}
	es := f.list(t, anna)
	if len(es) != 1 || es[0].Count != 2 || es[0].Body != "zweite" {
		t.Fatalf("entries %+v", es)
	}
	if f.ch.count() != 1 {
		t.Fatalf("a merged occurrence is no new channel delivery: %d", f.ch.count())
	}
	// A merged entry is unread again.
	if err := f.n.MarkRead(context.Background(), anna.ID, es[0].ID); err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(time.Minute)
	f.send(t, n)
	if es = f.list(t, anna); es[0].ReadAt != nil || es[0].Count != 3 {
		t.Fatalf("after merge: %+v", es[0])
	}
	// The window is measured from the last occurrence; beyond it a new entry.
	f.clock.Advance(DedupeWindow + time.Second)
	f.send(t, n)
	if es = f.list(t, anna); len(es) != 2 || es[0].Count != 1 {
		t.Fatalf("after window: %+v", es)
	}
	// Another level or key is its own entry.
	f.send(t, Notification{Level: LevelWarning, Title: "Tür", Key: "door", Recipients: to(anna)})
	f.send(t, Notification{Title: "Tür", Key: "other", Recipients: to(anna)})
	if len(f.list(t, anna)) != 4 {
		t.Fatal("level and key separate entries")
	}
	// No key: never merged.
	f.send(t, Notification{Title: "k", Recipients: to(anna)})
	f.send(t, Notification{Title: "k", Recipients: to(anna)})
	if len(f.list(t, anna)) != 6 {
		t.Fatal("keyless messages are separate")
	}
}

func TestFlapGuard(t *testing.T) {
	f := newFixture(t)
	anna := f.user(t, "anna")
	n := Notification{Level: LevelWarning, Title: "Sensor", Key: "flappy", Recipients: to(anna)}
	for i := 0; i < FlapLimit; i++ {
		if res := f.send(t, n); res.Flapping {
			t.Fatalf("send %d flapping", i)
		}
		f.clock.Advance(time.Minute)
	}
	// The fifth within 15 minutes: one summary, then silence for 30 minutes.
	res := f.send(t, n)
	if !res.Flapping || len(res.Delivered) != 1 {
		t.Fatalf("trip: %+v", res)
	}
	es := f.list(t, anna)
	if len(es) != 2 || es[0].Key != "flappy#flapping" || es[0].Title != "Sensor (flattert)" {
		t.Fatalf("summary entry %+v", es)
	}
	for i := 0; i < 5; i++ {
		f.clock.Advance(5 * time.Minute)
		if res := f.send(t, n); !res.Flapping || len(res.Delivered) != 0 {
			t.Fatalf("paused send %d: %+v", i, res)
		}
	}
	if len(f.list(t, anna)) != 2 {
		t.Fatal("nothing delivered during the pause")
	}
	f.clock.Advance(10 * time.Minute) // 35 minutes after the trip
	if res := f.send(t, n); res.Flapping || len(res.Delivered) != 1 {
		t.Fatalf("after pause: %+v", res)
	}
	// Critical messages are never silenced.
	c := Notification{Level: LevelCritical, Title: "Leck", Key: "leak", Recipients: to(anna)}
	for i := 0; i < 8; i++ {
		if res := f.send(t, c); res.Flapping {
			t.Fatal("critical must not flap-pause")
		}
	}
}

func TestFlapSummaryInEnglish(t *testing.T) {
	f := newFixture(t)
	u, err := f.ident.CreateUser(context.Background(), identity.NewUser{Username: "eve", DisplayName: "Eve", Kind: identity.KindPerson, Locale: "en"})
	if err != nil {
		t.Fatal(err)
	}
	n := Notification{Level: LevelInfo, Title: "Sensor", Key: "k", Recipients: to(u)}
	for i := 0; i <= FlapLimit; i++ {
		f.send(t, n)
	}
	if es := f.list(t, u); es[0].Title != "Sensor (flapping)" {
		t.Fatalf("summary %+v", es[0])
	}
}

func TestQuietHoursSuppressPushNotCritical(t *testing.T) {
	f := newFixture(t)
	anna := f.user(t, "anna")
	ctx := context.Background()
	if err := f.n.SetPrefs(ctx, anna.ID, Prefs{QuietFrom: "22:00", QuietTo: "07:00"}); err != nil {
		t.Fatal(err)
	}
	f.clock.mu.Lock()
	f.clock.now = time.Date(2026, 11, 21, 23, 30, 0, 0, f.loc)
	f.clock.mu.Unlock()
	f.send(t, Notification{Level: LevelInfo, Title: "i", Recipients: to(anna)})
	f.send(t, Notification{Level: LevelWarning, Title: "w", Recipients: to(anna)})
	if f.ch.count() != 0 || len(f.list(t, anna)) != 2 {
		t.Fatalf("quiet: %d channel, %d entries (the center always stores)", f.ch.count(), len(f.list(t, anna)))
	}
	f.send(t, Notification{Level: LevelCritical, Title: "c", Recipients: to(anna)})
	if f.ch.count() != 1 || f.ch.got[0].Level != LevelCritical {
		t.Fatalf("critical ignores quiet hours: %+v", f.ch.got)
	}
	f.clock.Advance(8 * time.Hour) // 07:30
	f.send(t, Notification{Level: LevelInfo, Title: "morgens", Recipients: to(anna)})
	if f.ch.count() != 1+MaxRepeats+1 { // critical, its repetitions during the advance, the morning info
		t.Fatalf("channel deliveries: %d", f.ch.count())
	}
	if f.ch.got[len(f.ch.got)-1].Title != "morgens" {
		t.Fatalf("outside quiet hours: %+v", f.ch.got)
	}
}

func TestQuietHoursRange(t *testing.T) {
	at := func(h, m int) time.Time { return time.Date(2026, 1, 1, h, m, 0, 0, time.UTC) }
	wrap := Prefs{QuietFrom: "22:00", QuietTo: "07:00"}
	day := Prefs{QuietFrom: "13:00", QuietTo: "15:00"}
	for _, c := range []struct {
		p    Prefs
		t    time.Time
		want bool
	}{
		{wrap, at(22, 0), true}, {wrap, at(3, 0), true}, {wrap, at(6, 59), true}, {wrap, at(7, 0), false}, {wrap, at(12, 0), false},
		{day, at(13, 0), true}, {day, at(14, 59), true}, {day, at(15, 0), false}, {day, at(12, 59), false},
		{Prefs{}, at(3, 0), false}, {Prefs{QuietFrom: "08:00", QuietTo: "08:00"}, at(8, 0), false},
	} {
		if got := inQuietHours(c.p, c.t); got != c.want {
			t.Errorf("%+v at %s: %v", c.p, c.t.Format("15:04"), got)
		}
	}
}

func TestSetPrefsValidation(t *testing.T) {
	f := newFixture(t)
	anna := f.user(t, "anna")
	ctx := context.Background()
	for _, p := range []Prefs{{QuietFrom: "22:00"}, {QuietFrom: "25:00", QuietTo: "07:00"}, {QuietFrom: "7:00", QuietTo: "08:00"}, {QuietFrom: "x", QuietTo: "y"},
		{QuietFrom: "22:00", QuietTo: "22:00"}} { // an empty range is refused
		if err := f.n.SetPrefs(ctx, anna.ID, p); !errors.Is(err, ErrInvalidPrefs) {
			t.Errorf("%+v: %v", p, err)
		}
	}
	if err := f.n.SetPrefs(ctx, anna.ID, Prefs{QuietFrom: "22:00", QuietTo: "07:00"}); err != nil {
		t.Fatal(err)
	}
	if err := f.n.SetPrefs(ctx, anna.ID, Prefs{}); err != nil {
		t.Fatal(err)
	}
	if p, _ := f.n.Prefs(ctx, anna.ID); p != (Prefs{}) {
		t.Fatalf("cleared: %+v", p)
	}
}

func TestCriticalRepeatsUntilAck(t *testing.T) {
	f := newFixture(t)
	anna := f.user(t, "anna")
	ctx := context.Background()
	f.send(t, Notification{Level: LevelCritical, Title: "Wasser", Key: "leak", Recipients: to(anna)})
	if f.ch.count() != 1 {
		t.Fatalf("first delivery: %d", f.ch.count())
	}
	f.clock.Advance(RepeatEvery - time.Second)
	if f.ch.count() != 1 {
		t.Fatal("repeated too early")
	}
	f.clock.Advance(time.Second)
	if f.ch.count() != 2 || f.ch.got[1].Repeat != 1 {
		t.Fatalf("first repeat: %+v", f.ch.got)
	}
	// Read does not stop it; ack does.
	es := f.list(t, anna)
	if err := f.n.MarkRead(ctx, anna.ID, es[0].ID); err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(RepeatEvery)
	if f.ch.count() != 3 {
		t.Fatalf("read must not stop the repetition: %d", f.ch.count())
	}
	if err := f.n.Ack(ctx, anna.ID, es[0].ID); err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(time.Hour)
	if f.ch.count() != 3 {
		t.Fatalf("acknowledged: %d", f.ch.count())
	}
	if e := f.list(t, anna)[0]; e.AckedAt == nil || e.ReadAt == nil {
		t.Fatalf("ack marks read too: %+v", e)
	}

	// Without ack: at most MaxRepeats repetitions.
	f.flush()
	f.ch.mu.Lock()
	f.ch.got, f.ch.user = nil, nil
	f.ch.mu.Unlock()
	f.send(t, Notification{Level: LevelCritical, Title: "Rauch", Key: "smoke", Recipients: to(anna)})
	f.clock.Advance(24 * time.Hour)
	if f.ch.count() != 1+MaxRepeats {
		t.Fatalf("deliveries %d, want %d", f.ch.count(), 1+MaxRepeats)
	}
	if last := f.ch.got[len(f.ch.got)-1]; last.Repeat != MaxRepeats {
		t.Fatalf("last %+v", last)
	}
}

func TestCriticalRepeatSurvivesRestart(t *testing.T) {
	f := newFixture(t)
	anna := f.user(t, "anna")
	f.send(t, Notification{Level: LevelCritical, Title: "Wasser", Recipients: to(anna)})
	f.n.Close() // the core stops; the due time is stored

	// A new service on the same database, later than the repetition was due.
	f.clock.mu.Lock()
	f.clock.now = f.clock.now.Add(RepeatEvery + time.Minute)
	f.clock.mu.Unlock()
	n2 := New(Config{DB: f.db, Users: f.ident, Access: f.n.cfg.Access, Bus: f.bus, Clock: f.clock})
	ch := &fakeChannel{sync: func() { n2.disp.pending.Wait() }}
	n2.RegisterChannel(ch)
	t.Cleanup(n2.Close)
	if err := n2.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if ch.count() != 1 || ch.got[0].Repeat != 1 {
		t.Fatalf("overdue repetition on start: %+v", ch.got)
	}
	f.clock.Advance(RepeatEvery)
	if ch.count() != 2 {
		t.Fatalf("continues: %d", ch.count())
	}
}

func TestRepeatStopsWhenViewRightLost(t *testing.T) {
	f := newFixture(t)
	anna := f.user(t, "anna")
	g, err := f.pst.Create(context.Background(), policy.Grant{UserID: anna.ID, Target: policy.TargetAll, Level: policy.LevelView})
	if err != nil {
		t.Fatal(err)
	}
	f.send(t, Notification{Level: LevelCritical, Title: "Leck", CapabilityIDs: []string{f.cap}, Recipients: to(anna)})
	if err := f.pst.Delete(context.Background(), g.ID); err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(time.Hour)
	if f.ch.count() != 1 {
		t.Fatalf("no repetition without the right: %d", f.ch.count())
	}
}

func TestOwnOnlyAndReadState(t *testing.T) {
	f := newFixture(t)
	anna, bob := f.user(t, "anna"), f.user(t, "bob")
	ctx := context.Background()
	f.send(t, Notification{Title: "a", Recipients: to(anna)})
	f.send(t, Notification{Title: "b", Recipients: to(anna)})
	f.send(t, Notification{Title: "c", Recipients: to(bob)})
	aEntries := f.list(t, anna)
	bEntry := f.list(t, bob)[0]
	if err := f.n.MarkRead(ctx, anna.ID, bEntry.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("read of another's: %v", err)
	}
	if err := f.n.Ack(ctx, anna.ID, bEntry.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ack of another's: %v", err)
	}
	if e := f.list(t, bob)[0]; e.ReadAt != nil || e.AckedAt != nil {
		t.Fatal("bob's entry was touched")
	}
	if err := f.n.MarkRead(ctx, anna.ID, aEntries[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, _, unread, _ := f.n.List(ctx, anna.ID, 10, ""); unread != 1 {
		t.Fatalf("unread %d", unread)
	}
	if err := f.n.MarkAllRead(ctx, anna.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, unread, _ := f.n.List(ctx, anna.ID, 10, ""); unread != 0 {
		t.Fatalf("after read-all %d", unread)
	}
	if _, _, unread, _ := f.n.List(ctx, bob.ID, 10, ""); unread != 1 {
		t.Fatal("read-all must not touch others")
	}
}

func TestListNewestFirstPaginated(t *testing.T) {
	f := newFixture(t)
	anna := f.user(t, "anna")
	for i := 0; i < 5; i++ {
		f.send(t, Notification{Title: string(rune('a' + i)), Recipients: to(anna)})
		f.clock.Advance(time.Second)
	}
	ctx := context.Background()
	p1, next, _, err := f.n.List(ctx, anna.ID, 2, "")
	if err != nil || next == "" || p1[0].Title != "e" || p1[1].Title != "d" {
		t.Fatalf("page 1: %+v %q %v", p1, next, err)
	}
	p2, next, _, _ := f.n.List(ctx, anna.ID, 2, next)
	p3, next, _, _ := f.n.List(ctx, anna.ID, 2, next)
	if p2[0].Title != "c" || p2[1].Title != "b" || len(p3) != 1 || p3[0].Title != "a" || next != "" {
		t.Fatalf("pages: %+v %+v %q", p2, p3, next)
	}
	if _, _, _, err := f.n.List(ctx, anna.ID, 2, "garbage"); !errors.Is(err, ErrBadCursor) {
		t.Fatalf("bad cursor: %v", err)
	}
}

func TestBusEventForRecipientOnly(t *testing.T) {
	f := newFixture(t)
	anna, bob := f.user(t, "anna"), f.user(t, "bob")
	ch, cancel := f.bus.Subscribe(8, events.KindNotification)
	defer cancel()
	f.send(t, Notification{Title: "a", Recipients: to(anna)})
	select {
	case ev := <-ch:
		e, ok := ev.Payload.(Event)
		if !ok || e.UserID != anna.ID || e.Entry == nil || e.Entry.Title != "a" || e.Unread != 1 || e.UserID == bob.ID {
			t.Fatalf("event %+v", ev.Payload)
		}
	default:
		t.Fatal("no event")
	}
}

func TestAutomationNotifierAdapter(t *testing.T) {
	f := newFixture(t)
	anna := f.user(t, "anna")
	an := f.n.AutomationNotifier()
	err := an.Send(context.Background(), automationsNote(anna.ID), "automation:r1")
	if err != nil {
		t.Fatal(err)
	}
	if es := f.list(t, anna); len(es) != 1 || es[0].Title != "T" || es[0].Level != LevelWarning {
		t.Fatalf("entries %+v", es)
	}
	if err := an.Send(context.Background(), automations.Notification{Title: "x"}, "automation:r1"); !errors.Is(err, ErrNoRecipients) {
		t.Fatalf("no recipients: %v", err)
	}
	// Groups and the channel selection pass through.
	bob := f.user(t, "bob")
	g, _ := f.n.CreateGroup(context.Background(), "G", []Member{{MemberUser, bob.ID}})
	before := f.ch.count()
	if err := an.Send(context.Background(), automations.Notification{Title: "G", Channels: []string{"telegram"},
		Recipients: automations.Recipients{GroupIDs: []string{g.ID}}}, "automation:r1"); err != nil {
		t.Fatal(err)
	}
	f.flush()
	if len(f.list(t, bob)) != 1 || f.ch.count() != before {
		t.Fatalf("group via automation: entries %d, fake channel %d→%d", len(f.list(t, bob)), before, f.ch.count())
	}
}

func automationsNote(userID string) automations.Notification {
	return automations.Notification{Level: "warning", Title: "T", Body: "B", Recipients: automations.Recipients{UserIDs: []string{userID}}}
}

// flakyUsers fails GetUser while fail is set (a transient error).
type flakyUsers struct {
	*identity.Service
	fail atomic.Bool
}

func (u *flakyUsers) GetUser(ctx context.Context, id string) (identity.User, error) {
	if u.fail.Load() {
		return identity.User{}, errors.New("database is locked")
	}
	return u.Service.GetUser(ctx, id)
}

// A recipient that cannot be checked right now postpones the repetition
// (nothing sent, not counted) instead of ending it.
func TestRepeatKeptOnTransientError(t *testing.T) {
	f := newFixture(t)
	anna := f.user(t, "anna")
	users := &flakyUsers{Service: f.ident}
	f.n.cfg.Users = users
	f.send(t, Notification{Level: LevelCritical, Title: "Wasser", Recipients: to(anna)})
	users.fail.Store(true)
	f.clock.Advance(RepeatEvery)
	if f.ch.count() != 1 {
		t.Fatalf("sent without a check: %d", f.ch.count())
	}
	users.fail.Store(false)
	f.clock.Advance(RepeatEvery)
	if f.ch.count() != 2 || f.ch.got[1].Repeat != 1 {
		t.Fatalf("repetition ended by a transient error: %+v", f.ch.got)
	}
}

// The repetition is recorded before it is sent: an entry acknowledged
// meanwhile is not sent again.
func TestRepeatNotSentWhenAckedMeanwhile(t *testing.T) {
	f := newFixture(t)
	anna := f.user(t, "anna")
	f.send(t, Notification{Level: LevelCritical, Title: "Wasser", Recipients: to(anna)})
	// Acknowledged after the due repetitions were read (simulated: the due
	// time stays).
	if _, err := f.db.Exec(`UPDATE notifications SET acked_at = ?`, store.FormatTime(f.clock.Now())); err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(RepeatEvery)
	if f.ch.count() != 1 {
		t.Fatalf("acknowledged entry repeated: %d", f.ch.count())
	}
}

func TestDeleteOwnOnlyAndCriticalGuard(t *testing.T) {
	f := newFixture(t)
	anna, bob := f.user(t, "anna"), f.user(t, "bob")
	ctx := context.Background()
	f.send(t, Notification{Title: "info", Recipients: to(anna)})
	f.send(t, Notification{Level: LevelCritical, Title: "Wasser", Recipients: to(anna)})
	f.send(t, Notification{Title: "bobs", Recipients: to(bob)})
	var info, crit Entry
	for _, e := range f.list(t, anna) {
		if e.Level == LevelCritical {
			crit = e
		} else {
			info = e
		}
	}
	bEntry := f.list(t, bob)[0]
	if err := f.n.Delete(ctx, anna.ID, bEntry.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete of another's: %v", err)
	}
	if err := f.n.Delete(ctx, anna.ID, "ghost"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete of unknown: %v", err)
	}
	if len(f.list(t, bob)) != 1 {
		t.Fatal("bob's entry was deleted")
	}
	if err := f.n.Delete(ctx, anna.ID, crit.ID); !errors.Is(err, ErrNotDeletable) {
		t.Fatalf("unacknowledged critical: %v", err)
	}
	if len(f.list(t, anna)) != 2 {
		t.Fatal("critical entry vanished")
	}
	// Unread entries may be deleted; the unread count follows.
	if err := f.n.Delete(ctx, anna.ID, info.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, unread, _ := f.n.List(ctx, anna.ID, 10, ""); unread != 1 {
		t.Fatalf("unread %d", unread)
	}
	if err := f.n.Ack(ctx, anna.ID, crit.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.n.Delete(ctx, anna.ID, crit.ID); err != nil {
		t.Fatalf("acknowledged critical: %v", err)
	}
	if len(f.list(t, anna)) != 0 {
		t.Fatal("entries left")
	}
}

func TestDeleteReadKeepsUnreadAndPendingCritical(t *testing.T) {
	f := newFixture(t)
	anna, bob := f.user(t, "anna"), f.user(t, "bob")
	ctx := context.Background()
	f.send(t, Notification{Title: "read", Recipients: to(anna, bob)})
	f.send(t, Notification{Title: "unread", Recipients: to(anna)})
	f.send(t, Notification{Level: LevelCritical, Title: "Wasser", Recipients: to(anna)})
	for _, e := range f.list(t, anna) {
		if e.Title == "read" || e.Level == LevelCritical {
			if err := f.n.MarkRead(ctx, anna.ID, e.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := f.n.MarkAllRead(ctx, bob.ID); err != nil {
		t.Fatal(err)
	}
	n, err := f.n.DeleteRead(ctx, anna.ID)
	if err != nil || n != 1 {
		t.Fatalf("deleted %d: %v", n, err)
	}
	titles := map[string]bool{}
	for _, e := range f.list(t, anna) {
		titles[e.Title] = true
	}
	if len(titles) != 2 || !titles["unread"] || !titles["Wasser"] {
		t.Fatalf("remaining %v", titles)
	}
	if len(f.list(t, bob)) != 1 {
		t.Fatal("delete-read touched another user")
	}
	if n, err := f.n.DeleteRead(ctx, anna.ID); err != nil || n != 0 {
		t.Fatalf("second run: %d %v", n, err)
	}
}

func TestDeleteAnnouncesReloadWithUnreadCount(t *testing.T) {
	f := newFixture(t)
	anna := f.user(t, "anna")
	f.send(t, Notification{Title: "a", Recipients: to(anna)})
	f.send(t, Notification{Title: "b", Recipients: to(anna)})
	es := f.list(t, anna)
	ch, cancel := f.bus.Subscribe(8, events.KindNotification)
	defer cancel()
	ctx := context.Background()
	if err := f.n.Delete(ctx, anna.ID, es[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.n.DeleteRead(ctx, anna.ID); err != nil {
		t.Fatal(err)
	}
	for i, want := range []int{1, 1} {
		select {
		case ev := <-ch:
			e, ok := ev.Payload.(Event)
			if !ok || e.UserID != anna.ID || e.Entry != nil || e.Unread != want {
				t.Fatalf("event %d: %+v", i, ev.Payload)
			}
		default:
			t.Fatalf("no event %d", i)
		}
	}
}

// A deleted entry is gone for good: the next occurrence of its key creates
// a new entry (no error, no merge into the deleted one), and the repetition
// of a critical entry copes with the missing row.
func TestOccurrenceAfterDeleteCreatesNewEntry(t *testing.T) {
	f := newFixture(t)
	anna := f.user(t, "anna")
	ctx := context.Background()
	f.send(t, Notification{Title: "Tür", Key: "door", Recipients: to(anna)})
	f.clock.Advance(time.Minute)
	f.send(t, Notification{Title: "Tür", Key: "door", Recipients: to(anna)})
	first := f.list(t, anna)[0]
	if first.Count != 2 {
		t.Fatalf("count %d", first.Count)
	}
	if err := f.n.Delete(ctx, anna.ID, first.ID); err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(time.Minute)
	f.send(t, Notification{Title: "Tür", Key: "door", Recipients: to(anna)})
	es := f.list(t, anna)
	if len(es) != 1 || es[0].ID == first.ID || es[0].Count != 1 {
		t.Fatalf("entries %+v", es)
	}

	// Critical: acknowledged, deleted, due time long gone; nothing repeats.
	f.send(t, Notification{Level: LevelCritical, Title: "Wasser", Key: "leak", Recipients: to(anna)})
	var crit Entry
	for _, e := range f.list(t, anna) {
		if e.Level == LevelCritical {
			crit = e
		}
	}
	sent := f.ch.count()
	if err := f.n.Ack(ctx, anna.ID, crit.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.n.Delete(ctx, anna.ID, crit.ID); err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(2 * RepeatEvery)
	if f.ch.count() != sent {
		t.Fatalf("deleted entry repeated: %d vs %d", f.ch.count(), sent)
	}
	f.send(t, Notification{Level: LevelCritical, Title: "Wasser", Key: "leak", Recipients: to(anna)})
	n := 0
	for _, e := range f.list(t, anna) {
		if e.Level == LevelCritical {
			n++
			if e.ID == crit.ID || e.Count != 1 {
				t.Fatalf("resurrected: %+v", e)
			}
		}
	}
	if n != 1 {
		t.Fatalf("critical entries %d", n)
	}
}

// A notification without a device is a list on the wire, never null: the
// notification centre reads its length. Rows written before the fix hold "null".
func TestEntryWithoutCapabilitiesIsEmptyList(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	anna := f.user(t, "anna")
	f.send(t, Notification{Title: "ohne Gerät", Recipients: to(anna)})
	check := func(when string) {
		t.Helper()
		es := f.list(t, anna)
		if len(es) != 1 || es[0].CapabilityIDs == nil {
			t.Fatalf("%s: %+v", when, es)
		}
		raw, err := json.Marshal(es[0])
		if err != nil || !strings.Contains(string(raw), `"capability_ids":[]`) {
			t.Fatalf("%s: %s %v", when, raw, err)
		}
	}
	check("new entry")
	if err := f.db.Tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE notifications SET capability_ids_json = 'null'`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	check("old row")
}
