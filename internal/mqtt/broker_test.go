package mqtt

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"

	"smarthome/internal/health"
	"smarthome/internal/identity"
	"smarthome/internal/settings"
	"smarthome/internal/store"
)

func TestMain(m *testing.M) {
	identity.UseWeakHashingForTests()
	os.Exit(m.Run())
}

func testDB(t *testing.T) *store.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	return db
}

func startBroker(t *testing.T, db *store.DB, lan string) *Broker {
	t.Helper()
	b, err := New(db, Options{LocalAddr: "127.0.0.1:0", LANAddr: lan,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	return b
}

func addr(b *Broker) string { return strings.TrimPrefix(b.LocalURL(), "mqtt://") }

// connect returns a client; err is the connect error. lost is closed when an
// established connection drops.
func connect(addr, user, pass string, clientID string) (paho.Client, <-chan struct{}, error) {
	return connect2(addr, user, pass, clientID, true)
}

// connect2 is connect with the choice of a clean session.
func connect2(addr, user, pass string, clientID string, clean bool) (paho.Client, <-chan struct{}, error) {
	lost := make(chan struct{})
	o := paho.NewClientOptions().AddBroker("tcp://" + addr).SetClientID(clientID).
		SetCleanSession(clean).SetAutoReconnect(false).SetConnectRetry(false).SetConnectTimeout(5 * time.Second).
		SetConnectionLostHandler(func(paho.Client, error) { close(lost) })
	if user != "" {
		o.SetUsername(user).SetPassword(pass)
	}
	c := paho.NewClient(o)
	tok := c.Connect()
	if !tok.WaitTimeout(10*time.Second) || tok.Error() != nil {
		err := tok.Error()
		if err == nil {
			err = context.DeadlineExceeded
		}
		return nil, nil, err
	}
	return c, lost, nil
}

func mustConnect(t *testing.T, addr, user, pass, id string) (paho.Client, <-chan struct{}) {
	t.Helper()
	c, lost, err := connect(addr, user, pass, id)
	if err != nil {
		t.Fatalf("connect %s: %v", user, err)
	}
	t.Cleanup(func() { c.Disconnect(0) })
	return c, lost
}

// subscribe subscribes and returns the channel of "topic=payload" strings
// and the subscription result.
func subscribe(t *testing.T, c paho.Client, filter string) (<-chan string, error) {
	t.Helper()
	ch := make(chan string, 32)
	tok := c.Subscribe(filter, 1, func(_ paho.Client, m paho.Message) { ch <- m.Topic() + "=" + string(m.Payload()) })
	if !tok.WaitTimeout(5 * time.Second) {
		t.Fatal("subscribe timeout")
	}
	if err := tok.Error(); err != nil {
		return ch, err
	}
	// A refused subscription is a SUBACK return code of 0x80 or more.
	if st, ok := tok.(*paho.SubscribeToken); ok {
		for f, code := range st.Result() {
			if code >= 0x80 {
				return ch, fmt.Errorf("subscription to %q refused (code 0x%x)", f, code)
			}
		}
	}
	return ch, nil
}

func publish(t *testing.T, c paho.Client, topic, payload string, retain bool) {
	t.Helper()
	tok := c.Publish(topic, 0, retain, payload)
	tok.WaitTimeout(5 * time.Second)
}

func expect(t *testing.T, ch <-chan string, want string) {
	t.Helper()
	select {
	case got := <-ch:
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("no message, want %q", want)
	}
}

func expectNone(t *testing.T, ch <-chan string) {
	t.Helper()
	select {
	case got := <-ch:
		t.Fatalf("unexpected message %q", got)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestBrokerRejectsAnonymous(t *testing.T) {
	b := startBroker(t, testDB(t), "")
	if _, _, err := connect(addr(b), "", "", "anon"); err == nil {
		t.Fatal("anonymous connect accepted")
	}
	if _, _, err := connect(addr(b), "someone", "", "anon2"); err == nil {
		t.Fatal("unknown user accepted")
	}
}

func TestBrokerRejectsWrongPassword(t *testing.T) {
	b := startBroker(t, testDB(t), "")
	user, _, revoke := b.IssueSessionAccount("zigbee", []string{"zigbee2mqtt"})
	defer revoke()
	if _, _, err := connect(addr(b), user, "wrong", "c1"); err == nil {
		t.Fatal("wrong session password accepted")
	}
	if _, err := b.CreateAccount(context.Background(), "ext", "correct horse battery", nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := connect(addr(b), "ext", "wrong password!!", "c2"); err == nil {
		t.Fatal("wrong external password accepted")
	}
	if _, _, err := connect(addr(b), "ext", "correct horse battery", "c3"); err != nil {
		t.Fatalf("right external password refused: %v", err)
	}
}

func TestSessionAccountACL(t *testing.T) {
	b := startBroker(t, testDB(t), "")
	user, pass, revoke := b.IssueSessionAccount("zigbee", []string{"zigbee2mqtt"})
	defer revoke()
	if !strings.HasPrefix(user, "plugin-zigbee-") || len(user) != len("plugin-zigbee-")+8 {
		t.Fatalf("username %q", user)
	}
	c, _ := mustConnect(t, addr(b), user, pass, "z")
	own, err := subscribe(t, c, "zigbee2mqtt/#")
	if err != nil {
		t.Fatal(err)
	}
	// A second account on the "other" prefix observes what leaks there.
	ou, op, orev := b.IssueSessionAccount("other", []string{"other"})
	defer orev()
	oc, _ := mustConnect(t, addr(b), ou, op, "o")
	other, err := subscribe(t, oc, "other/#")
	if err != nil {
		t.Fatal(err)
	}
	publish(t, c, "zigbee2mqtt/x", "1", false)
	expect(t, own, "zigbee2mqtt/x=1")
	publish(t, c, "other/x", "2", false)
	expectNone(t, other)
	// The other account may not reach zigbee2mqtt either.
	publish(t, oc, "zigbee2mqtt/y", "3", false)
	expectNone(t, own)
}

func TestSessionAccountWildcardSubscriptionsAreRefused(t *testing.T) {
	b := startBroker(t, testDB(t), "")
	user, pass, revoke := b.IssueSessionAccount("zigbee", []string{"zigbee2mqtt"})
	defer revoke()
	c, _ := mustConnect(t, addr(b), user, pass, "z")
	ou, op, orev := b.IssueSessionAccount("other", []string{"other"})
	defer orev()
	oc, _ := mustConnect(t, addr(b), ou, op, "o")

	for _, f := range []string{"#", "+/x", "+/#", "other/#", "$share/g/other/#", "$share/g/#", "$SYS/#", "$SYS/broker/version"} {
		ch, err := subscribe(t, c, f)
		if err == nil {
			t.Errorf("subscription to %q accepted", f)
		}
		publish(t, oc, "other/x", "secret", false)
		publish(t, oc, "x/x", "secret", false)
		expectNone(t, ch)
	}
	// Allowed forms: the broker's own topics and wildcards inside the prefix.
	for _, f := range []string{"zigbee2mqtt", "zigbee2mqtt/+/set", "zigbee2mqtt/a/#", "$share/g/zigbee2mqtt/#"} {
		if _, err := subscribe(t, c, f); err != nil {
			t.Errorf("subscription to %q refused: %v", f, err)
		}
	}
}

func TestSessionAccountRevoked(t *testing.T) {
	b := startBroker(t, testDB(t), "")
	user, pass, revoke := b.IssueSessionAccount("zigbee", []string{"zigbee2mqtt"})
	_, lost := mustConnect(t, addr(b), user, pass, "z")
	revoke()
	select {
	case <-lost:
	case <-time.After(5 * time.Second):
		t.Fatal("open connection not closed")
	}
	if _, _, err := connect(addr(b), user, pass, "z2"); err == nil {
		t.Fatal("connect after revoke accepted")
	}
	revoke() // idempotent
}

func TestExternalAccountACL(t *testing.T) {
	b := startBroker(t, testDB(t), "")
	ctx := context.Background()
	if _, err := b.CreateAccount(ctx, "reader", "reader-password-1", []ACLRule{{Pattern: "zigbee2mqtt/#", Read: true}}); err != nil {
		t.Fatal(err)
	}
	user, pass, revoke := b.IssueSessionAccount("zigbee", []string{"zigbee2mqtt"})
	defer revoke()
	pc, _ := mustConnect(t, addr(b), user, pass, "pub")
	rc, _ := mustConnect(t, addr(b), "reader", "reader-password-1", "rd")
	ch, err := subscribe(t, rc, "zigbee2mqtt/#")
	if err != nil {
		t.Fatal(err)
	}
	publish(t, pc, "zigbee2mqtt/lamp", "on", false)
	expect(t, ch, "zigbee2mqtt/lamp=on")
	// Its own publish is dropped: the session subscriber sees nothing.
	sub, err := subscribe(t, pc, "zigbee2mqtt/#")
	if err != nil {
		t.Fatal(err)
	}
	publish(t, rc, "zigbee2mqtt/lamp", "off", false)
	expectNone(t, sub)
	if _, err := subscribe(t, rc, "#"); err == nil {
		t.Fatal("external account subscribed to #")
	}
}

func TestExternalAccountChangesApplyAtOnce(t *testing.T) {
	b := startBroker(t, testDB(t), "")
	ctx := context.Background()
	a, err := b.CreateAccount(ctx, "ext", "first-password-1", []ACLRule{{Pattern: "a/#", Read: true}})
	if err != nil {
		t.Fatal(err)
	}
	_, lost := mustConnect(t, addr(b), "ext", "first-password-1", "e1")
	newPass := "second-password-2"
	if err := b.UpdateAccount(ctx, a.ID, &newPass, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-lost:
	case <-time.After(5 * time.Second):
		t.Fatal("connection not closed after password change")
	}
	if _, _, err := connect(addr(b), "ext", "first-password-1", "e2"); err == nil {
		t.Fatal("old password accepted")
	}
	_, lost2 := mustConnect(t, addr(b), "ext", newPass, "e3")
	if err := b.DeleteAccount(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-lost2:
	case <-time.After(5 * time.Second):
		t.Fatal("connection not closed after delete")
	}
	if _, _, err := connect(addr(b), "ext", newPass, "e4"); err == nil {
		t.Fatal("deleted account accepted")
	}
}

func TestClientIDOfOtherAccountRefused(t *testing.T) {
	b := startBroker(t, testDB(t), "")
	u1, p1, r1 := b.IssueSessionAccount("one", []string{"one"})
	defer r1()
	u2, p2, r2 := b.IssueSessionAccount("two", []string{"two"})
	defer r2()
	_, lost := mustConnect(t, addr(b), u1, p1, "same-id")
	if _, _, err := connect(addr(b), u2, p2, "same-id"); err == nil {
		t.Fatal("takeover of another account's client id accepted")
	}
	select {
	case <-lost:
		t.Fatal("first connection was dropped")
	case <-time.After(300 * time.Millisecond):
	}
}

func TestRetainedSurvivesRestart(t *testing.T) {
	db := testDB(t)
	b := startBroker(t, db, "")
	user, pass, revoke := b.IssueSessionAccount("zigbee", []string{"zigbee2mqtt"})
	c, _ := mustConnect(t, addr(b), user, pass, "z")
	publish(t, c, "zigbee2mqtt/bridge/state", "online", true)
	publish(t, c, "zigbee2mqtt/gone", "x", true)
	publish(t, c, "zigbee2mqtt/gone", "", true) // cleared
	// Publishing is asynchronous but ordered per connection: a marker set and
	// cleared after the others tells when they are all stored. "gone" absent
	// alone proves nothing (it may simply not have arrived yet).
	count := func(topic string) int {
		var n int
		_ = db.QueryRow(`SELECT COUNT(*) FROM mqtt_retained WHERE topic = ?`, topic).Scan(&n)
		return n
	}
	waitUntil := func(what string, ok func() bool) {
		deadline := time.Now().Add(5 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				t.Fatalf("%s (state %d, gone %d, marker %d)", what, count("zigbee2mqtt/bridge/state"), count("zigbee2mqtt/gone"), count("zigbee2mqtt/marker"))
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	publish(t, c, "zigbee2mqtt/marker", "1", true)
	waitUntil("marker not stored", func() bool { return count("zigbee2mqtt/marker") == 1 })
	publish(t, c, "zigbee2mqtt/marker", "", true)
	waitUntil("retained not persisted", func() bool {
		return count("zigbee2mqtt/marker") == 0 && count("zigbee2mqtt/bridge/state") == 1 && count("zigbee2mqtt/gone") == 0
	})
	revoke()
	b.Close()

	b2 := startBroker(t, db, "")
	user, pass, revoke = b2.IssueSessionAccount("zigbee", []string{"zigbee2mqtt"})
	defer revoke()
	c2, _ := mustConnect(t, addr(b2), user, pass, "z")
	ch, err := subscribe(t, c2, "zigbee2mqtt/#")
	if err != nil {
		t.Fatal(err)
	}
	expect(t, ch, "zigbee2mqtt/bridge/state=online")
	expectNone(t, ch)
}

func TestLANListenerOffByDefault(t *testing.T) {
	b := startBroker(t, testDB(t), "")
	if b.LANAddr() != "" {
		t.Fatalf("LAN listener running: %s", b.LANAddr())
	}
	if _, ok := b.srv.Listeners.Get("lan"); ok {
		t.Fatal("LAN listener exists")
	}
	b2 := startBroker(t, testDB(t), "127.0.0.1:0")
	if b2.LANAddr() == "" {
		t.Fatal("LAN listener not started when configured")
	}
	user, pass, revoke := b2.IssueSessionAccount("x", []string{"x"})
	defer revoke()
	if _, _, err := connect(b2.LANAddr(), "", "", "anon"); err == nil {
		t.Fatal("anonymous connect on LAN accepted")
	}
	if _, _, err := connect(b2.LANAddr(), user, pass, "ok"); err != nil {
		t.Fatalf("LAN connect: %v", err)
	}
}

func TestAccountValidationAndOrder(t *testing.T) {
	b := startBroker(t, testDB(t), "")
	ctx := context.Background()
	for _, tc := range []struct {
		user, pass string
		acl        []ACLRule
	}{
		{"", "long-enough-pw1", nil},
		{"plugin-evil", "long-enough-pw1", nil},
		{"bad name", "long-enough-pw1", nil},
		{"ok", "short", nil},
		{"ok", "long-enough-pw1", []ACLRule{{Pattern: "a/#/b", Read: true}}},
		{"ok", "long-enough-pw1", []ACLRule{{Pattern: "a+", Read: true}}},
		{"ok", "long-enough-pw1", []ACLRule{{Pattern: "", Read: true}}},
		{"ok", "long-enough-pw1", []ACLRule{{Pattern: "$SYS/#", Read: true}}},
		{"ok", "long-enough-pw1", []ACLRule{{Pattern: "$SYS/x", Write: true}}},
	} {
		if _, err := b.CreateAccount(ctx, tc.user, tc.pass, tc.acl); err == nil {
			t.Errorf("accepted %+v", tc)
		}
	}
	for _, n := range []string{"zeta", "alpha", "mid"} {
		if _, err := b.CreateAccount(ctx, n, "long-enough-pw1", nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.CreateAccount(ctx, "alpha", "long-enough-pw1", nil); err != ErrDuplicate {
		t.Fatalf("duplicate: %v", err)
	}
	list, err := b.Accounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, a := range list {
		names = append(names, a.Username)
	}
	if strings.Join(names, ",") != "alpha,mid,zeta" {
		t.Fatalf("order %v", names)
	}
	// The password is stored hashed.
	var h string
	if err := b.db.QueryRow(`SELECT password_hash FROM mqtt_accounts WHERE username = 'alpha'`).Scan(&h); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$") || strings.Contains(h, "long-enough-pw1") {
		t.Fatalf("hash %q", h)
	}
	if err := b.DeleteAccount(ctx, "nope"); err != ErrNotFound {
		t.Fatalf("delete missing: %v", err)
	}
}

func TestFilterWithin(t *testing.T) {
	for _, tc := range []struct {
		filter, pattern string
		want            bool
	}{
		{"a/b", "a/#", true},
		{"a", "a/#", true},
		{"a/#", "a/#", true},
		{"a/+/c", "a/#", true},
		{"a/+", "a/+", true},
		{"a/b", "a/+", true},
		{"a/#", "a/+", false},
		{"a/b/c", "a/+", false},
		{"#", "a/#", false},
		{"+/b", "a/#", false},
		{"#", "#", true},
		{"+", "#", true},
		{"$SYS/#", "#", false},
		{"$SYS/x", "$SYS/#", true},
		{"#", "$SYS/#", false},
		{"b/x", "a/#", false},
		{"$share/g/a/b", "a/#", true},
		{"$share/g/#", "a/#", false},
		{"$share/g", "a/#", false},
		{"", "a/#", false},
	} {
		if got := filterWithin(tc.filter, tc.pattern); got != tc.want {
			t.Errorf("filterWithin(%q, %q) = %v, want %v", tc.filter, tc.pattern, got, tc.want)
		}
	}
}

func TestTopicMatches(t *testing.T) {
	for _, tc := range []struct {
		pattern, topic string
		want           bool
	}{
		{"a/#", "a/b/c", true},
		{"a/#", "a", true},
		{"a/+", "a/b", true},
		{"a/+", "a", false},
		{"a/+", "a/b/c", false},
		{"#", "$SYS/x", false},
		{"#", "x/y", true},
		{"+/x", "$SYS/x", false},
		{"a/b", "a/b/c", false},
	} {
		if got := topicMatches(tc.pattern, tc.topic); got != tc.want {
			t.Errorf("topicMatches(%q, %q) = %v, want %v", tc.pattern, tc.topic, got, tc.want)
		}
	}
}

func TestProblemsWhenEnabledButNotListening(t *testing.T) {
	db := testDB(t)
	b, err := New(db, Options{LocalAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if p := b.Problems(ctx); len(p) != 1 || p[0].Kind != "mqtt_broker_down" {
		t.Fatalf("problems before start: %v", p)
	}
	if err := b.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if p := b.Problems(ctx); len(p) != 0 {
		t.Fatalf("problems while running: %v", p)
	}
	b.Close()
	if p := b.Problems(ctx); len(p) != 1 {
		t.Fatalf("problems after close: %v", p)
	}
	// Disabled by setting: not a problem.
	st := settings.New(db)
	RegisterSettings(st)
	b.UseSettings(st)
	if err := st.Set(ctx, SettingEnabled, false); err != nil {
		t.Fatal(err)
	}
	if p := b.Problems(ctx); len(p) != 0 {
		t.Fatalf("problems while disabled: %v", p)
	}
	// A port in use makes Start fail and is reported with the reason.
	b1 := startBroker(t, db, "")
	b2, _ := New(db, Options{LocalAddr: addr(b1)})
	if err := b2.Start(ctx); err == nil {
		t.Fatal("start on a used port succeeded")
	}
	if p := b2.Problems(ctx); len(p) != 1 || p[0].Detail["error"] == "" {
		t.Fatalf("problems: %v", p)
	}
}

func TestMetrics(t *testing.T) {
	b := startBroker(t, testDB(t), "")
	user, pass, revoke := b.IssueSessionAccount("zigbee", []string{"zigbee2mqtt"})
	defer revoke()
	c, _ := mustConnect(t, addr(b), user, pass, "z")
	publish(t, c, "zigbee2mqtt/x", "1", false)
	deadline := time.Now().Add(5 * time.Second)
	for b.MessagesReceived() < 1 || b.Connections() != 1 {
		if time.Now().After(deadline) {
			t.Fatalf("received %d, connections %d", b.MessagesReceived(), b.Connections())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// The broker is what the Prometheus metrics read.
var _ health.MQTTStats = (*Broker)(nil)
