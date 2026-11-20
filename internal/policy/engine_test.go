package policy

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"smarthome/internal/events"
	"smarthome/internal/identity"
	"smarthome/internal/store"
)

type fixture struct {
	db    *store.DB
	bus   *events.Bus
	ident *identity.Service
	st    *Store
	eng   *Engine
	clock *testClock
}

type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) Now() time.Time  { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *testClock) Set(t time.Time) { c.mu.Lock(); c.t = t; c.mu.Unlock() }

func newFixture(t *testing.T) *fixture {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	bus := events.New()
	ident := identity.NewService(db, bus)
	st := NewStore(db, bus)
	clk := &testClock{t: now}
	eng := NewEngine(st, NewIdentityLookup(ident), clk.Now)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { eng.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return &fixture{db, bus, ident, st, eng, clk}
}

func (f *fixture) user(t *testing.T, name string, admin bool) identity.User {
	t.Helper()
	u, err := f.ident.CreateUser(context.Background(), identity.NewUser{Username: name, DisplayName: name, Kind: identity.KindPerson, IsAdmin: admin})
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func (f *fixture) create(t *testing.T, g Grant) Grant {
	t.Helper()
	g, err := f.st.Create(context.Background(), g)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func (f *fixture) level(t *testing.T, a Actor, c CapRef) Level {
	t.Helper()
	l, err := f.eng.Level(context.Background(), a, c)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

var cref = CapRef{CapabilityID: "C1", DeviceID: "D1", AreaID: "A1"}

func eventually(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not met in time")
}

func TestEngineInvalidatesOnStoreChange(t *testing.T) {
	f := newFixture(t)
	u := f.user(t, "u", false)
	a := Actor{Kind: ActorUser, UserID: u.ID}
	if l := f.level(t, a, cref); l != LevelNone {
		t.Fatalf("got %d", l)
	}
	g := f.create(t, Grant{UserID: u.ID, Target: TargetDevice, TargetID: "D1", Level: LevelView})
	if l := f.level(t, a, cref); l != LevelView {
		t.Fatalf("after create got %d", l)
	}
	g.Level = LevelControl
	if err := f.st.Update(context.Background(), g); err != nil {
		t.Fatal(err)
	}
	if l := f.level(t, a, cref); l != LevelControl {
		t.Fatalf("after update got %d", l)
	}
	if err := f.st.Delete(context.Background(), g.ID); err != nil {
		t.Fatal(err)
	}
	if l := f.level(t, a, cref); l != LevelNone {
		t.Fatalf("after delete got %d", l)
	}
}

func TestEngineInvalidatesOnPolicyChanged(t *testing.T) {
	f := newFixture(t)
	u := f.user(t, "u", false)
	a := Actor{Kind: ActorUser, UserID: u.ID}
	f.create(t, Grant{UserID: u.ID, Target: TargetAll, Level: LevelView})
	if l := f.level(t, a, cref); l != LevelView { // warms the cache
		t.Fatalf("got %d", l)
	}
	// Bypass the Store: change the table directly, then announce via the bus.
	if _, err := f.db.Exec(`UPDATE grants SET level = 2`); err != nil {
		t.Fatal(err)
	}
	f.bus.Publish(events.Event{Kind: events.KindPolicyChanged})
	eventually(t, func() bool { return f.level(t, a, cref) == LevelControl })
}

func TestDeleteUserCascadesGrants(t *testing.T) {
	f := newFixture(t)
	u := f.user(t, "u", false)
	f.user(t, "adm", true) // keep an admin around
	f.create(t, Grant{UserID: u.ID, Target: TargetAll, Level: LevelControl})
	r, err := f.ident.CreateRole(context.Background(), "gaeste", false)
	if err != nil {
		t.Fatal(err)
	}
	f.create(t, Grant{RoleID: r.ID, Target: TargetAll, Level: LevelView})
	if err := f.ident.DeleteUser(context.Background(), u.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.ident.DeleteRole(context.Background(), r.ID); err != nil {
		t.Fatal(err)
	}
	all, err := f.st.ListAll(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 0 {
		t.Fatalf("orphaned grants: %+v", all)
	}
}

func TestDeleteByTarget(t *testing.T) {
	f := newFixture(t)
	u := f.user(t, "u", false)
	a := Actor{Kind: ActorUser, UserID: u.ID}
	f.create(t, Grant{UserID: u.ID, Target: TargetDevice, TargetID: "D1", Level: LevelControl})
	keep := f.create(t, Grant{UserID: u.ID, Target: TargetDevice, TargetID: "D2", Level: LevelView})
	f.create(t, Grant{UserID: u.ID, Target: TargetArea, TargetID: "D1", Level: LevelView}) // same id, other kind
	if l := f.level(t, a, cref); l != LevelControl {
		t.Fatalf("got %d", l)
	}
	if err := f.st.DeleteByTarget(context.Background(), TargetDevice, "D1"); err != nil {
		t.Fatal(err)
	}
	if l := f.level(t, a, cref); l != LevelNone {
		t.Fatalf("got %d after DeleteByTarget", l)
	}
	all, _ := f.st.ListAll(context.Background())
	if len(all) != 2 {
		t.Fatalf("want 2 grants left, got %+v", all)
	}
	found := false
	for _, g := range all {
		found = found || g.ID == keep.ID
	}
	if !found {
		t.Fatal("unrelated grant deleted")
	}
	if err := f.st.DeleteByTarget(context.Background(), TargetAll, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("want ErrInvalid, got %v", err)
	}
}

func TestNextBoundary(t *testing.T) {
	f := newFixture(t)
	u := f.user(t, "u", false)
	other := f.user(t, "o", false)
	ctx := context.Background()
	if _, ok := f.eng.NextBoundary(ctx, u.ID); ok {
		t.Fatal("no boundary expected")
	}
	past := now.Add(-time.Hour)
	soon := now.Add(10 * time.Minute)
	later := now.Add(time.Hour)
	f.create(t, Grant{UserID: u.ID, Target: TargetAll, Level: LevelView, ValidFrom: &past, ValidUntil: &later})
	f.create(t, Grant{UserID: u.ID, Target: TargetDevice, TargetID: "D1", Level: LevelView, ValidFrom: &soon})
	f.create(t, Grant{UserID: other.ID, Target: TargetAll, Level: LevelView, ValidUntil: &[]time.Time{now.Add(time.Second)}[0]})
	got, ok := f.eng.NextBoundary(ctx, u.ID)
	if !ok || !got.Equal(soon) {
		t.Fatalf("got %v %v, want %v", got, ok, soon)
	}
	f.clock.Set(soon)
	got, ok = f.eng.NextBoundary(ctx, u.ID)
	if !ok || !got.Equal(later) {
		t.Fatalf("got %v %v, want %v", got, ok, later)
	}
	f.clock.Set(later)
	if _, ok := f.eng.NextBoundary(ctx, u.ID); ok {
		t.Fatal("no boundary expected after all passed")
	}
}

func TestEngineTimeWindow(t *testing.T) {
	f := newFixture(t)
	u := f.user(t, "u", false)
	a := Actor{Kind: ActorUser, UserID: u.ID}
	until := now.Add(time.Hour)
	f.create(t, Grant{UserID: u.ID, Target: TargetDevice, TargetID: "D1", Level: LevelControl, ValidUntil: &until})
	if l := f.level(t, a, cref); l != LevelControl {
		t.Fatalf("got %d", l)
	}
	f.clock.Set(until) // expiry without any store change
	if l := f.level(t, a, cref); l != LevelNone {
		t.Fatalf("got %d after expiry", l)
	}
}

func TestEngineActors(t *testing.T) {
	f := newFixture(t)
	u := f.user(t, "u", false)
	adm := f.user(t, "adm", true)
	f.create(t, Grant{UserID: u.ID, Target: TargetAll, Level: LevelControl})

	if l := f.level(t, Actor{Kind: ActorSystem}, cref); l != LevelControl {
		t.Fatalf("system got %d", l)
	}
	if l := f.level(t, Actor{}, cref); l != LevelNone {
		t.Fatalf("zero actor got %d", l)
	}
	tok := Actor{Kind: ActorToken, UserID: u.ID, Scope: &TokenScope{ReadOnly: true}}
	if l := f.level(t, tok, cref); l != LevelView {
		t.Fatalf("token got %d", l)
	}
	tok.Scope = nil
	if l := f.level(t, tok, cref); l != LevelNone {
		t.Fatalf("scope-less token got %d", l)
	}
	if l := f.level(t, Actor{Kind: ActorUser, UserID: adm.ID}, cref); l != LevelControl {
		t.Fatalf("admin got %d", l)
	}
	// Disabled users (even admins) lose everything.
	adm.Disabled = true
	if err := f.ident.UpdateUser(context.Background(), adm); err != nil {
		// last-admin protection may refuse; add a second admin
		f.user(t, "adm2", true)
		if err := f.ident.UpdateUser(context.Background(), adm); err != nil {
			t.Fatal(err)
		}
	}
	if l := f.level(t, Actor{Kind: ActorUser, UserID: adm.ID}, cref); l != LevelNone {
		t.Fatalf("disabled admin got %d", l)
	}
	if _, err := f.eng.Level(context.Background(), Actor{Kind: ActorUser, UserID: "nope"}, cref); err == nil {
		t.Fatal("unknown user should error")
	}
}

func TestStoreValidationAndSorting(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	bad := []Grant{
		{Target: TargetAll, Level: LevelView},                             // no subject
		{UserID: "u", RoleID: "r", Target: TargetAll, Level: LevelView},   // both
		{UserID: "u", Target: TargetDevice, Level: LevelView},             // device without id
		{UserID: "u", Target: TargetAll, TargetID: "x", Level: LevelView}, // all with id
		{UserID: "u", Target: "bogus", TargetID: "x", Level: LevelView},   // kind
		{UserID: "u", Target: TargetAll, Level: 3},                        // level
	}
	for i, g := range bad {
		if _, err := f.st.Create(ctx, g); !errors.Is(err, ErrInvalid) {
			t.Fatalf("case %d: want ErrInvalid, got %v", i, err)
		}
	}
	if err := f.st.Update(ctx, Grant{ID: "missing", UserID: "u", Target: TargetAll}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	if err := f.st.Delete(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}

	zoe := f.user(t, "zoe", false)
	anna := f.user(t, "anna", false)
	r, _ := f.ident.CreateRole(ctx, "Familie", false)
	f.create(t, Grant{UserID: zoe.ID, Target: TargetAll, Level: LevelView})
	f.create(t, Grant{UserID: anna.ID, Target: TargetCapability, TargetID: "c", Level: LevelView})
	f.create(t, Grant{UserID: anna.ID, Target: TargetDevice, TargetID: "d", Level: LevelView})
	f.create(t, Grant{UserID: anna.ID, Target: TargetArea, TargetID: "a", Level: LevelView})
	f.create(t, Grant{UserID: anna.ID, Target: TargetAll, Level: LevelView})
	f.create(t, Grant{RoleID: r.ID, Target: TargetAll, Level: LevelView})
	all, err := f.st.ListAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, g := range all {
		got = append(got, g.SubjectName+":"+string(g.Target))
	}
	want := []string{"anna:all", "anna:area", "anna:device", "anna:capability", "Familie:all", "zoe:all"}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	per, err := f.st.ListForSubject(ctx, Subject{UserID: anna.ID, RoleIDs: []string{r.ID}})
	if err != nil || len(per) != 5 {
		t.Fatalf("ListForSubject: %v %v", per, err)
	}
	if per[0].Target != TargetAll || per[len(per)-1].Target != TargetCapability {
		t.Fatalf("unsorted: %+v", per)
	}
}

func TestGrantTimesRoundTrip(t *testing.T) {
	f := newFixture(t)
	u := f.user(t, "u", false)
	from := time.Date(2026, 1, 2, 3, 4, 5, 123456789, time.FixedZone("x", 3600))
	g := f.create(t, Grant{UserID: u.ID, Target: TargetAll, Level: LevelView, ValidFrom: &from})
	all, _ := f.st.ListForSubject(context.Background(), Subject{UserID: u.ID})
	if len(all) != 1 || all[0].ID != g.ID || all[0].ValidFrom == nil || !all[0].ValidFrom.Equal(from) || all[0].ValidUntil != nil {
		t.Fatalf("round trip: %+v", all)
	}
}

func TestListAllSortsTargetsByName(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	u := f.user(t, "anna", false)
	must := func(q string, a ...any) {
		if _, err := f.db.ExecContext(ctx, q, a...); err != nil {
			t.Fatal(err)
		}
	}
	must(`INSERT INTO areas (id,name,position,created_at) VALUES ('a1','Zimmer',0,''),('a2','Bad',1,'')`)
	f.create(t, Grant{UserID: u.ID, Target: TargetArea, TargetID: "a1", Level: LevelView})
	f.create(t, Grant{UserID: u.ID, Target: TargetArea, TargetID: "a2", Level: LevelView})
	f.create(t, Grant{UserID: u.ID, Target: TargetArea, TargetID: "a0-missing", Level: LevelView})
	all, err := f.st.ListAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, g := range all {
		got = append(got, g.TargetID)
	}
	// "Bad" < "Zimmer"; missing name sorts by its id ("a0-missing" < "Bad" case-insensitively).
	want := []string{"a0-missing", "a2", "a1"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func TestDeleteByTargetTxPublishesOnlyOnNotify(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	u := f.user(t, "u", false)
	a := Actor{Kind: ActorUser, UserID: u.ID}
	f.create(t, Grant{UserID: u.ID, Target: TargetDevice, TargetID: "D1", Level: LevelControl})
	f.create(t, Grant{UserID: u.ID, Target: TargetDevice, TargetID: "D1", Level: LevelView})
	if l := f.level(t, a, cref); l != LevelControl { // warms the cache
		t.Fatalf("got %d", l)
	}
	ch, cancel := f.bus.Subscribe(8, events.KindPolicyChanged)
	defer cancel()

	// Rolled back: nothing changes, nothing is published.
	errRollback := errors.New("rollback")
	err := f.db.Tx(ctx, func(tx *sql.Tx) error {
		n, err := f.st.DeleteByTargetTx(ctx, tx, TargetDevice, "D1")
		if err != nil {
			return err
		}
		if n != 2 {
			t.Fatalf("deleted %d, want 2", n)
		}
		return errRollback
	})
	if !errors.Is(err, errRollback) {
		t.Fatal(err)
	}
	if len(ch) != 0 {
		t.Fatal("published inside a transaction")
	}
	if all, _ := f.st.ListAll(ctx); len(all) != 2 {
		t.Fatalf("rollback lost grants: %+v", all)
	}

	if err := f.db.Tx(ctx, func(tx *sql.Tx) error {
		_, err := f.st.DeleteByTargetTx(ctx, tx, TargetDevice, "D1")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(ch) != 0 {
		t.Fatal("published before NotifyChanged")
	}
	f.st.NotifyChanged()
	if len(ch) != 1 {
		t.Fatal("NotifyChanged did not publish")
	}
	if l := f.level(t, a, cref); l != LevelNone {
		t.Fatalf("engine still sees deleted grants: %d", l)
	}
	if _, err := f.st.DeleteByTargetTx(ctx, nil, TargetAll, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("want ErrInvalid, got %v", err)
	}
}

// TestEngineSeesPolicyChangedBeforeRun: the engine subscribes when it is
// created, so a KindPolicyChanged published before Run's goroutine is
// scheduled is not lost.
func TestEngineSeesPolicyChangedBeforeRun(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	bus := events.New()
	ident := identity.NewService(db, bus)
	st := NewStore(db, bus)
	eng := NewEngine(st, NewIdentityLookup(ident), func() time.Time { return now })
	u, err := ident.CreateUser(context.Background(), identity.NewUser{Username: "u", DisplayName: "u", Kind: identity.KindPerson})
	if err != nil {
		t.Fatal(err)
	}
	a := Actor{Kind: ActorUser, UserID: u.ID}
	if _, err := st.Create(context.Background(), Grant{UserID: u.ID, Target: TargetAll, Level: LevelView}); err != nil {
		t.Fatal(err)
	}
	if l, err := eng.Level(context.Background(), a, cref); err != nil || l != LevelView { // warms the cache
		t.Fatalf("got %d, %v", l, err)
	}
	if _, err := db.Exec(`UPDATE grants SET level = 2`); err != nil {
		t.Fatal(err)
	}
	bus.Publish(events.Event{Kind: events.KindPolicyChanged}) // before Run
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { eng.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	eventually(t, func() bool {
		l, err := eng.Level(context.Background(), a, cref)
		return err == nil && l == LevelControl
	})
}
