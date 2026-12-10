package mqtt

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestValidPublishTopic(t *testing.T) {
	for _, ok := range []string{"a", "home/kitchen/light", "a//b", "/leading", "zigbee2mqtt/Wohnzimmer Lampe/set", "ü/ö"} {
		if err := ValidPublishTopic(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "a/#", "a/+/b", "#", "$SYS/broker", "a\x00b", "\xff", strings.Repeat("x", 513)} {
		if err := ValidPublishTopic(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// The core publishes into its own broker: subscribers of an account get it
// (within that account's read rights), a retained one is stored and served
// to later subscribers, and an empty retained payload clears it.
func TestBrokerPublishByTheCore(t *testing.T) {
	db := testDB(t)
	b := startBroker(t, db, "")
	user, pass, revoke := b.IssueSessionAccount("wall", []string{"wall"})
	defer revoke()
	c, _ := mustConnect(t, addr(b), user, pass, "w")
	ch, err := subscribe(t, c, "wall/#")
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Publish("wall/temperature", []byte("21.5"), false, 0); err != nil {
		t.Fatal(err)
	}
	// The account's ACL does not restrict the core, but delivery follows the subscriber's rights.
	if err := b.Publish("other/topic", []byte("x"), false, 1); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-ch:
		if got != "wall/temperature=21.5" {
			t.Fatalf("got %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the published message did not arrive")
	}
	select {
	case got := <-ch:
		t.Fatalf("a message outside the subscriber's rights arrived: %q", got)
	case <-time.After(200 * time.Millisecond):
	}

	// Retained: stored, delivered to a later subscriber, cleared by an empty payload.
	if err := b.Publish("wall/state", []byte("on"), true, 1); err != nil {
		t.Fatal(err)
	}
	count := func() int {
		var n int
		_ = db.QueryRow(`SELECT COUNT(*) FROM mqtt_retained WHERE topic = ?`, "wall/state").Scan(&n)
		return n
	}
	deadline := time.Now().Add(5 * time.Second)
	for count() != 1 {
		if time.Now().After(deadline) {
			t.Fatal("retained message not stored")
		}
		time.Sleep(20 * time.Millisecond)
	}
	late, _ := mustConnect(t, addr(b), user, pass, "late")
	lch, err := subscribe(t, late, "wall/state")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-lch:
		if got != "wall/state=on" {
			t.Fatalf("retained: %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("retained message not delivered")
	}
	if err := b.Publish("wall/state", nil, true, 0); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for count() != 0 {
		if time.Now().After(deadline) {
			t.Fatal("retained message not cleared")
		}
		time.Sleep(20 * time.Millisecond)
	}
	// The inline client is no connection.
	if n := b.Connections(); n != 2 {
		t.Fatalf("connections %d, want the two test clients", n)
	}
}

func TestBrokerPublishRefusals(t *testing.T) {
	db := testDB(t)
	b, err := New(db, Options{LocalAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Publish("a/b", []byte("x"), false, 0); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("not started: %v", err)
	}
	b = startBroker(t, db, "")
	for name, call := range map[string]func() error{
		"wildcard":  func() error { return b.Publish("a/#", nil, false, 0) },
		"internal":  func() error { return b.Publish("$SYS/x", nil, false, 0) },
		"too large": func() error { return b.Publish("a/b", make([]byte, MaxPublishPayload+1), false, 0) },
		"qos":       func() error { return b.Publish("a/b", nil, false, 3) },
	} {
		if err := call(); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if err := b.Publish("a/b", make([]byte, MaxPublishPayload), false, 0); err != nil {
		t.Errorf("a payload at the limit: %v", err)
	}
	b.Close()
	if err := b.Publish("a/b", nil, false, 0); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("closed: %v", err)
	}
}
