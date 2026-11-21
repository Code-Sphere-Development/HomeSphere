package mqtt

import (
	"context"
	"errors"
	paho "github.com/eclipse/paho.mqtt.golang"
	"net"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func mqttString(s string) []byte {
	return append([]byte{byte(len(s) >> 8), byte(len(s))}, s...)
}

// rawConnect opens a TCP connection and sends an MQTT 3.1.1 CONNECT with a
// Last Will (if willTopic != ""). ok tells whether the broker accepted it.
func rawConnect(t *testing.T, addr, user, pass, clientID, willTopic, willPayload string, willRetain, clean bool) (net.Conn, bool) {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	flags := byte(0x80 | 0x40)
	if clean {
		flags |= 0x02
	}
	payload := mqttString(clientID)
	if willTopic != "" {
		flags |= 0x04
		if willRetain {
			flags |= 0x20
		}
		payload = append(payload, mqttString(willTopic)...)
		payload = append(payload, mqttString(willPayload)...)
	}
	payload = append(payload, mqttString(user)...)
	payload = append(payload, mqttString(pass)...)
	body := append(mqttString("MQTT"), 4, flags, 0, 60)
	body = append(body, payload...)
	pkt := append([]byte{0x10, byte(len(body))}, body...) // bodies here are < 128 bytes
	if _, err := conn.Write(pkt); err != nil {
		t.Fatal(err)
	}
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	ack := make([]byte, 4)
	if _, err := conn.Read(ack); err != nil {
		conn.Close()
		return nil, false // closed without CONNACK
	}
	if ack[0] != 0x20 || ack[3] != 0 {
		conn.Close()
		return nil, false
	}
	t.Cleanup(func() { conn.Close() })
	return conn, true
}

func retainedCount(t *testing.T, b *Broker, topic string) int {
	t.Helper()
	var n int
	if err := b.db.QueryRow(`SELECT COUNT(*) FROM mqtt_retained WHERE topic = ?`, topic).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestLastWillNeedsWriteACL(t *testing.T) {
	b := startBroker(t, testDB(t), "")
	ctx := context.Background()
	if _, err := b.CreateAccount(ctx, "reader", "reader-password-1", []ACLRule{{Pattern: "zigbee2mqtt/#", Read: true}}); err != nil {
		t.Fatal(err)
	}
	zu, zp, zrev := b.IssueSessionAccount("zigbee", []string{"zigbee2mqtt"})
	defer zrev()
	zc, _ := mustConnect(t, addr(b), zu, zp, "z")
	obs, err := subscribe(t, zc, "zigbee2mqtt/#")
	if err != nil {
		t.Fatal(err)
	}
	// Read-only account: a will on a protected topic is refused at CONNECT.
	if _, ok := rawConnect(t, addr(b), "reader", "reader-password-1", "evil", "zigbee2mqtt/lock/set", `{"state":"UNLOCK"}`, true, true); ok {
		t.Fatal("will on a topic the account cannot write was accepted")
	}
	// Another plugin's session account likewise.
	ou, op, orev := b.IssueSessionAccount("other", []string{"other"})
	defer orev()
	if _, ok := rawConnect(t, addr(b), ou, op, "evil2", "zigbee2mqtt/lock/set", "x", true, true); ok {
		t.Fatal("will of another plugin's account was accepted")
	}
	expectNone(t, obs)
	if retainedCount(t, b, "zigbee2mqtt/lock/set") != 0 {
		t.Fatal("will was retained")
	}
	// Control: a will on an own topic is delivered after an abrupt close.
	conn, ok := rawConnect(t, addr(b), ou, op, "good", "other/state", "offline", false, true)
	if !ok {
		t.Fatal("legitimate will refused")
	}
	oc, _ := mustConnect(t, addr(b), ou, op, "obs2")
	own, err := subscribe(t, oc, "other/#")
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
	expect(t, own, "other/state=offline")
}

func TestLastWillNotPublishedAfterRevoke(t *testing.T) {
	b := startBroker(t, testDB(t), "")
	ctx := context.Background()
	zu, zp, zrev := b.IssueSessionAccount("obs", []string{"o"})
	defer zrev()
	zc, _ := mustConnect(t, addr(b), zu, zp, "obs")
	own, err := subscribe(t, zc, "o/#")
	if err != nil {
		t.Fatal(err)
	}
	// Session account revoked: its will is dropped.
	u, p, rev := b.IssueSessionAccount("p", []string{"o"})
	if _, ok := rawConnect(t, addr(b), u, p, "p1", "o/will", "bye", true, true); !ok {
		t.Fatal("connect")
	}
	rev()
	expectNone(t, own)
	// External account whose ACL is reduced (or that is deleted): likewise.
	a, err := b.CreateAccount(ctx, "ext", "external-password-1", []ACLRule{{Pattern: "o/#", Read: true, Write: true}})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := rawConnect(t, addr(b), "ext", "external-password-1", "e1", "o/will2", "bye", true, true); !ok {
		t.Fatal("connect ext")
	}
	if err := b.UpdateAccount(ctx, a.ID, nil, []ACLRule{{Pattern: "o/#", Read: true}}); err != nil {
		t.Fatal(err)
	}
	expectNone(t, own)
	if retainedCount(t, b, "o/will") != 0 || retainedCount(t, b, "o/will2") != 0 {
		t.Fatal("a will was retained")
	}
	if _, ok := rawConnect(t, addr(b), "ext", "external-password-1", "e2", "o/will3", "bye", true, true); ok {
		t.Fatal("read-only account may not set a will")
	}
}

func TestSameRemoteAndPortListeners(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	local := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	b, err := New(testDB(t), Options{LocalAddr: local, LANAddr: net.JoinHostPort("0.0.0.0", strconv.Itoa(port))})
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Start(context.Background()); err != nil {
		t.Fatalf("same port for local and LAN: %v", err)
	}
	defer b.Close()
	if b.LocalURL() != "mqtt://"+local {
		t.Fatalf("local url %q", b.LocalURL())
	}
	u, p, rev := b.IssueSessionAccount("x", []string{"x"})
	defer rev()
	mustConnect(t, local, u, p, "c") // loopback is served by the wildcard listener
	if b.LANAddr() == "" {
		t.Fatal("LAN listener missing")
	}
}

func TestVerificationConcurrencyBounded(t *testing.T) {
	b := startBroker(t, testDB(t), "")
	if _, err := b.CreateAccount(context.Background(), "ext", "external-password-1", nil); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	okCount := 0
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			// Distinct IPs: the per-IP limit is not what is tested.
			if b.authenticate("ext", []byte("external-password-1"), "10.0.0."+strconv.Itoa(i)+":1") {
				mu.Lock()
				okCount++
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()
	if m := b.maxVerifying.Load(); m > maxVerifications || m < 1 {
		t.Fatalf("max concurrent verifications %d, limit %d", m, maxVerifications)
	}
	if okCount == 0 {
		t.Fatal("no attempt succeeded")
	}
	// A full semaphore rejects at once, even with the right password.
	for i := 0; i < maxVerifications; i++ {
		b.verifySem <- struct{}{}
	}
	if b.authenticate("ext", []byte("external-password-1"), "10.9.9.9:1") {
		t.Fatal("accepted while all verification slots are taken")
	}
	for i := 0; i < maxVerifications; i++ {
		<-b.verifySem
	}
	if !b.authenticate("ext", []byte("external-password-1"), "10.9.9.9:1") {
		t.Fatal("refused after slots were freed")
	}
	// Session accounts need no slot.
	u, p, rev := b.IssueSessionAccount("s", []string{"s"})
	defer rev()
	for i := 0; i < maxVerifications; i++ {
		b.verifySem <- struct{}{}
	}
	if !b.authenticate(u, []byte(p), "10.9.9.9:1") {
		t.Fatal("session account needed a verification slot")
	}
}

func TestRepeatedFailuresAreRejectedWithoutVerification(t *testing.T) {
	b := startBroker(t, testDB(t), "")
	now := time.Now()
	b.now = func() time.Time { return now }
	if _, err := b.CreateAccount(context.Background(), "ext", "external-password-1", nil); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < maxFailuresPerIP; i++ {
		if b.authenticate("ext", []byte("wrong-password-xx"), "192.0.2.7:5000") {
			t.Fatal("wrong password accepted")
		}
	}
	// Blocked: even the right password is refused, and nothing is verified.
	before := b.maxVerifying.Load()
	if b.authenticate("ext", []byte("external-password-1"), "192.0.2.7:5001") {
		t.Fatal("blocked IP accepted")
	}
	if b.maxVerifying.Load() != before || b.verifying.Load() != 0 {
		t.Fatal("blocked attempt was verified")
	}
	// Another IP is unaffected; the window expires.
	if !b.authenticate("ext", []byte("external-password-1"), "192.0.2.8:5001") {
		t.Fatal("other IP refused")
	}
	now = now.Add(failureWindow + time.Second)
	if !b.authenticate("ext", []byte("external-password-1"), "192.0.2.7:5002") {
		t.Fatal("IP still blocked after the window")
	}
	// Session accounts are not affected by a blocked IP, and their own wrong
	// passwords do not use up the IP budget.
	su, sp, srev := b.IssueSessionAccount("plug", []string{"p"})
	defer srev()
	if b.authenticate("ext", []byte("external-password-1"), "192.0.2.9:1") != true {
		t.Fatal("fresh IP refused")
	}
	for i := 0; i < maxFailuresPerIP; i++ {
		b.authenticate("ext", []byte("wrong-password-xx"), "192.0.2.9:1")
	}
	if b.authenticate("ext", []byte("external-password-1"), "192.0.2.9:2") {
		t.Fatal("IP not blocked for external accounts")
	}
	if !b.authenticate(su, []byte(sp), "192.0.2.9:3") {
		t.Fatal("session account refused from an IP blocked for external accounts")
	}
	for i := 0; i < 3*maxFailuresPerIP; i++ {
		b.authenticate(su, []byte("wrong"), "192.0.2.50:1")
		b.authenticate("plugin-gone-abcdefgh", []byte("x"), "192.0.2.50:1")
	}
	if !b.authenticate("ext", []byte("external-password-1"), "192.0.2.50:2") {
		t.Fatal("session-account failures counted toward the IP budget")
	}
	// Per username across many IPs.
	for i := 0; i < maxFailuresPerUser; i++ {
		b.authenticate("ext", []byte("wrong-password-xx"), "198.51.100."+strconv.Itoa(i)+":1")
	}
	if b.authenticate("ext", []byte("external-password-1"), "203.0.113.1:1") {
		t.Fatal("blocked username accepted")
	}
}

func TestStoredSessionOfOtherAccountIsNotInherited(t *testing.T) {
	b := startBroker(t, testDB(t), "")
	u1, p1, r1 := b.IssueSessionAccount("one", []string{"one"})
	defer r1()
	u2, p2, r2 := b.IssueSessionAccount("two", []string{"two"})
	defer r2()
	// Account one leaves a persistent session with a subscription.
	c1, _, err := connect2(addr(b), u1, p1, "shared-id", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := subscribe(t, c1, "one/#"); err != nil {
		t.Fatal(err)
	}
	c1.Disconnect(0)
	time.Sleep(200 * time.Millisecond)
	old, ok := b.srv.Clients.Get("shared-id")
	if !ok || old.State.Subscriptions.Len() != 1 {
		t.Fatalf("stored session missing (ok=%v)", ok)
	}
	// Account two, persistent as well, gets a fresh session.
	c2, _, err := connect2(addr(b), u2, p2, "shared-id", false)
	if err != nil {
		t.Fatalf("connect with a stale client id: %v", err)
	}
	defer c2.Disconnect(0)
	cur, ok := b.srv.Clients.Get("shared-id")
	if !ok || string(cur.Properties.Username) != u2 || cur.State.Subscriptions.Len() != 0 {
		t.Fatalf("session inherited: ok=%v user=%q subs=%d", ok, cur.Properties.Username, cur.State.Subscriptions.Len())
	}
	if n := len(b.srv.Topics.Subscribers("one/x").Subscriptions); n != 0 {
		t.Fatalf("%d leftover subscriptions of the old session", n)
	}
}

// Wildcard subscriptions racing retained publishes (and clears) from other
// clients must not trip the race detector: mochi reads a topic node's
// retainPath unlocked (see retainGuard).
func TestSubscribeRacingRetainedPublish(t *testing.T) {
	b := startBroker(t, testDB(t), "")
	u, p, rev := b.IssueSessionAccount("race", []string{"t"})
	defer rev()
	const rounds = 150
	var wg sync.WaitGroup
	for w := 0; w < 3; w++ {
		c, _ := mustConnect(t, addr(b), u, p, "pub"+strconv.Itoa(w))
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < rounds; i++ {
				topic := "t/" + strconv.Itoa(i%7) + "/x"
				c.Publish(topic, 0, true, "v").Wait()
				c.Publish(topic, 0, true, "").Wait() // clears: writes retainPath ""
			}
		}()
	}
	for w := 0; w < 3; w++ {
		c, _ := mustConnect(t, addr(b), u, p, "sub"+strconv.Itoa(w))
		wg.Add(1)
		go func() {
			defer wg.Done()
			h := func(paho.Client, paho.Message) {}
			for i := 0; i < rounds; i++ {
				c.Subscribe("t/#", 0, h).Wait()
				c.Subscribe("t/+/x", 0, h).Wait()
				c.Unsubscribe("t/#", "t/+/x").Wait()
			}
		}()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("deadlock: publishers and subscribers did not finish")
	}
	// The broker still works.
	c, _ := mustConnect(t, addr(b), u, p, "after")
	ch, err := subscribe(t, c, "t/#")
	if err != nil {
		t.Fatal(err)
	}
	publish(t, c, "t/ok", "1", false)
	timeout := time.After(5 * time.Second)
	for { // retained leftovers of the run may arrive first
		select {
		case got := <-ch:
			if got == "t/ok=1" {
				return
			}
		case <-timeout:
			t.Fatal("broker does not deliver after the run")
		}
	}
}

// A client that never reads (keepalive 0, retained payloads fill its
// socket) blocks only itself: the broker keeps serving everybody else.
func TestStalledClientDoesNotFreezeBroker(t *testing.T) {
	b := startBroker(t, testDB(t), "")
	u, p, rev := b.IssueSessionAccount("stall", []string{"big", "t"})
	defer rev()
	pub, _ := mustConnect(t, addr(b), u, p, "pub")
	payload := strings.Repeat("x", 512<<10)
	for i := 0; i < 24; i++ { // ~12 MB retained
		if tok := pub.Publish("big/"+strconv.Itoa(i), 0, true, payload); !tok.WaitTimeout(5*time.Second) || tok.Error() != nil {
			t.Fatalf("retained publish %d: %v", i, tok.Error())
		}
	}
	conn, err := net.Dial("tcp", addr(b))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.(*net.TCPConn).SetReadBuffer(1024)
	body := append(mqttString("MQTT"), 4, 0x80|0x40|0x02, 0, 0) // keepalive 0
	body = append(body, mqttString("stalled")...)
	body = append(body, mqttString(u)...)
	body = append(body, mqttString(p)...)
	conn.Write(append([]byte{0x10, byte(len(body))}, body...))
	ack := make([]byte, 4)
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Read(ack); err != nil || ack[3] != 0 {
		t.Fatalf("connack: %v %v", ack, err)
	}
	if cl, ok := b.srv.Clients.Get("stalled"); !ok || cl.State.Keepalive != maxKeepalive {
		t.Fatal("keepalive 0 was not capped")
	}
	sub := func(id byte) []byte {
		f := mqttString("big/#")
		pk := append([]byte{0, id}, f...)
		pk = append(pk, 0)
		return append([]byte{0x82, byte(len(pk))}, pk...)
	}
	conn.Write(sub(1)) // ...and never read the SUBACK and retained messages
	time.Sleep(500 * time.Millisecond)
	conn.Write(sub(2))

	done := make(chan error, 1)
	go func() {
		c, _, err := connect(addr(b), u, p, "other")
		if err != nil {
			done <- err
			return
		}
		defer c.Disconnect(0)
		for i := 0; i < 5; i++ {
			if tok := c.Publish("t/r", 0, true, "v"+strconv.Itoa(i)); !tok.WaitTimeout(3*time.Second) || tok.Error() != nil {
				done <- context.DeadlineExceeded
				return
			}
			if tok := c.Subscribe("t/#", 0, func(paho.Client, paho.Message) {}); !tok.WaitTimeout(3*time.Second) || tok.Error() != nil {
				done <- context.DeadlineExceeded
				return
			}
		}
		done <- nil
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("broker frozen by a stalled client: %v", err)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("broker frozen by a stalled client")
	}
}

// A QoS 1 subscriber that stops reading is disconnected after a write
// timeout, and publishers to it are not held up meanwhile.
func TestStalledQoS1SubscriberIsDisconnected(t *testing.T) {
	old := writeTimeout.Swap(int64(time.Second))
	t.Cleanup(func() { writeTimeout.Store(old) })
	b := startBroker(t, testDB(t), "")
	u, p, rev := b.IssueSessionAccount("q", []string{"q"})
	defer rev()
	conn, err := net.Dial("tcp", addr(b))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.(*net.TCPConn).SetReadBuffer(1024)
	body := append(mqttString("MQTT"), 4, 0x80|0x40|0x02, 0, 0)
	body = append(body, mqttString("stalled-q")...)
	body = append(body, mqttString(u)...)
	body = append(body, mqttString(p)...)
	conn.Write(append([]byte{0x10, byte(len(body))}, body...))
	ack := make([]byte, 4)
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Read(ack); err != nil || ack[3] != 0 {
		t.Fatalf("connack: %v %v", ack, err)
	}
	f := mqttString("q/#")
	sub := append([]byte{0, 1}, f...)
	sub = append(sub, 1) // QoS 1
	conn.Write(append([]byte{0x82, byte(len(sub))}, sub...))
	// From here on the client reads nothing.

	pub, _ := mustConnect(t, addr(b), u, p, "qpub")
	payload := strings.Repeat("y", 256<<10)
	start := time.Now()
	for i := 0; i < 40; i++ {
		tok := pub.Publish("q/x", 1, false, payload)
		if !tok.WaitTimeout(3 * time.Second) {
			t.Fatalf("publish %d held up by the stalled subscriber (after %s)", i, time.Since(start))
		}
	}
	deadline := time.Now().Add(time.Second + 3*time.Second)
	for {
		cl, ok := b.srv.Clients.Get("stalled-q")
		if !ok || cl.Closed() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("stalled subscriber still connected after the write timeout")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// closedWithin reports whether the broker closes conn within d.
func closedWithin(conn net.Conn, d time.Duration) bool {
	conn.SetReadDeadline(time.Now().Add(d))
	buf := make([]byte, 16)
	for {
		if _, err := conn.Read(buf); err != nil {
			var ne net.Error
			return !(errors.As(err, &ne) && ne.Timeout())
		}
	}
}

func TestOversizePacketRejectedBeforeAuth(t *testing.T) {
	b := startBroker(t, testDB(t), "")
	conn, err := net.Dial("tcp", addr(b))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	// CONNECT announcing the largest remaining length MQTT allows (256 MiB).
	if _, err := conn.Write([]byte{0x10, 0xff, 0xff, 0xff, 0x7f}); err != nil {
		t.Fatal(err)
	}
	if !closedWithin(conn, 3*time.Second) {
		t.Fatal("connection with oversize packet not closed")
	}
	runtime.ReadMemStats(&after)
	if grown := after.TotalAlloc - before.TotalAlloc; grown > 32<<20 {
		t.Fatalf("broker allocated %d MiB for an unauthenticated header", grown>>20)
	}
}

func TestIdleUnauthenticatedConnectionClosed(t *testing.T) {
	old := connectTimeout.Swap(int64(300 * time.Millisecond))
	t.Cleanup(func() { connectTimeout.Store(old) })
	b := startBroker(t, testDB(t), "")
	conn, err := net.Dial("tcp", addr(b))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte{0x10}); err != nil { // half a header, then nothing
		t.Fatal(err)
	}
	if !closedWithin(conn, 3*time.Second) {
		t.Fatal("idle unauthenticated connection still open")
	}
}

func TestAuthenticatedClientKeepsConnectionPastConnectTimeout(t *testing.T) {
	old := connectTimeout.Swap(int64(300 * time.Millisecond))
	t.Cleanup(func() { connectTimeout.Store(old) })
	b := startBroker(t, testDB(t), "")
	user, pass, revoke := b.IssueSessionAccount("zigbee", []string{"zigbee2mqtt"})
	defer revoke()
	conn, ok := rawConnect(t, addr(b), user, pass, "z", "", "", false, true)
	if !ok {
		t.Fatal("connect refused")
	}
	if closedWithin(conn, time.Second) {
		t.Fatal("authenticated connection closed by the CONNECT deadline")
	}
}
