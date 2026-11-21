package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"smarthome/internal/devices"
	"smarthome/internal/events"
	"smarthome/internal/policy"
)

func TestWSRequiresAuthAndOrigin(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	url := "ws" + strings.TrimPrefix(e.srv.URL, "http") + "/api/v1/ws"
	_, resp, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: map[string][]string{"Origin": {e.srv.URL}}})
	if err == nil || resp == nil || resp.StatusCode != 401 {
		t.Fatalf("anonymous: %v %v", err, resp)
	}
	b, _ := e.signedIn("anna", false)
	b.origin = "https://evil.example"
	_, resp, err = websocket.Dial(ctx, url, &websocket.DialOptions{HTTPClient: b.client,
		HTTPHeader: map[string][]string{"Origin": {"https://evil.example"}}})
	if err == nil || resp == nil || resp.StatusCode != 403 {
		t.Fatalf("foreign origin: %v %v", err, resp)
	}
}

// TestWSRejectsInvisibleSubscriptions: only capabilities with at least
// View can be subscribed; the others are counted, not confirmed.
func TestWSRejectsInvisibleSubscriptions(t *testing.T) {
	e := newEnv(t)
	b, uid := e.signedIn("anna", false)
	d1, c1 := e.simDevice("lamp", capOf("lamp.l", "light", devices.CapLight))
	d2, c2 := e.simDevice("cam", capOf("cam.c", "camera", devices.CapCamera))
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetDevice, TargetID: d1, Level: policy.LevelView})

	ws := b.ws()
	ack := ws.subscribe(7, c1["lamp.l"], c2["cam.c"], "does-not-exist")
	if ack["rejected"] != float64(2) {
		t.Fatalf("ack %v", ack)
	}
	if _, ok := ack["capability_ids"]; ok {
		t.Fatalf("ack confirms IDs: %v", ack)
	}
	e.publishState(c2["cam.c"], d2, `{"motion":true}`)
	e.publishState(c1["lamp.l"], d1, `{"on":true}`)
	m := ws.expect("state")
	if m["capability_id"] != c1["lamp.l"] || m["device_id"] != d1 || m["availability"] != "available" ||
		m["reported"].(map[string]any)["on"] != true || m["pending"] != false {
		t.Fatalf("state %v", m)
	}

	// Unsubscribed capabilities are not sent any more.
	ws.send(map[string]any{"id": 8, "type": "unsubscribe", "capability_ids": []string{c1["lamp.l"]}})
	if a := ws.expect("ack"); a["id"] != float64(8) {
		t.Fatalf("ack %v", a)
	}
	e.publishState(c1["lamp.l"], d1, `{"on":false}`)
	if msgs := ws.collect(300 * time.Millisecond); len(msgs) != 0 {
		t.Fatalf("after unsubscribe: %v", msgs)
	}
}

func TestWSBadRequests(t *testing.T) {
	e := newEnv(t)
	b, uid := e.signedIn("anna", false)
	d, c := e.simDevice("lamp", capOf("lamp.l", "light", devices.CapLight))
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetDevice, TargetID: d, Level: policy.LevelView})
	ws := b.ws()
	ws.send(map[string]any{"id": 1, "type": "dance"})
	if m := ws.expect("error"); m["id"] != float64(1) || m["code"] != CodeInvalidInput {
		t.Fatalf("unknown type: %v", m)
	}
	ids := make([]string, 5001)
	for i := range ids {
		ids[i] = fmt.Sprintf("c%d", i)
	}
	ws.send(map[string]any{"id": 2, "type": "subscribe", "capability_ids": ids})
	if m := ws.expect("error"); m["id"] != float64(2) || m["code"] != CodeInvalidInput {
		t.Fatalf("too many ids: %v", m)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := ws.c.Write(ctx, websocket.MessageText, []byte("{")); err != nil {
		t.Fatal(err)
	}
	if m := ws.expect("error"); m["code"] != CodeInvalidInput {
		t.Fatalf("malformed: %v", m)
	}
	// The connection still works.
	if a := ws.subscribe(3, c["lamp.l"]); a["rejected"] != float64(0) {
		t.Fatalf("ack %v", a)
	}
	// Messages over 64 KiB close the connection.
	big := `{"type":"subscribe","capability_ids":["` + strings.Repeat("x", 70<<10) + `"]}`
	if err := ws.c.Write(ctx, websocket.MessageText, []byte(big)); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.read(5 * time.Second); websocket.CloseStatus(err) != websocket.StatusMessageTooBig {
		t.Fatalf("oversized message: %v", err)
	}
}

// TestWSStopsAfterGrantExpires (Review Focus 1): a grant ends while the
// connection is open – access_changed, then no more state messages and no
// commands, without reconnecting.
func TestWSStopsAfterGrantExpires(t *testing.T) {
	e := newEnv(t)
	b, uid := e.signedIn("anna", false)
	d, c := e.simDevice("valve", capOf("valve.v", "power", devices.CapSwitch))
	capID := c["valve.v"]
	until := e.policyClock.now().Add(time.Hour)
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetDevice, TargetID: d, Level: policy.LevelControl, ValidUntil: &until})

	ws := b.ws()
	if a := ws.subscribe(1, capID); a["rejected"] != float64(0) {
		t.Fatalf("ack %v", a)
	}
	e.publishState(capID, d, `{"on":true}`)
	ws.expect("state")

	timer := e.timers.waitActive(t, time.Hour)
	e.policyClock.add(time.Hour)
	timer.fire()
	ws.expect("access_changed")

	e.publishState(capID, d, `{"on":false}`)
	if msgs := ws.collect(300 * time.Millisecond); len(msgs) != 0 {
		t.Fatalf("messages after expiry: %v", msgs)
	}
	if r := b.do("POST", "/api/v1/capabilities/"+capID+"/command", map[string]any{"name": "turn_on"}); r.status != 404 {
		t.Fatalf("command after expiry: %d %s", r.status, r.raw)
	}
}

// TestWSAccessChangedOnRoleChange: removing the user's role takes effect
// on the open connection.
func TestWSAccessChangedOnRoleChange(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	b, uid := e.signedIn("anna", false)
	role, err := e.ids.CreateRole(ctx, "Familie", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ids.SetUserRoles(ctx, uid, []string{role.ID}); err != nil {
		t.Fatal(err)
	}
	d, c := e.simDevice("lamp", capOf("lamp.l", "light", devices.CapLight))
	capID := c["lamp.l"]
	e.grant(policy.Grant{RoleID: role.ID, Target: policy.TargetAll, Level: policy.LevelView})

	ws := b.ws()
	ws.subscribe(1, capID)
	if err := e.ids.SetUserRoles(ctx, uid, nil); err != nil {
		t.Fatal(err)
	}
	ws.expect("access_changed")
	e.publishState(capID, d, `{"on":true}`)
	if msgs := ws.collect(300 * time.Millisecond); len(msgs) != 0 {
		t.Fatalf("messages after role removal: %v", msgs)
	}
}

// TestWSCoalescesBursts (Review Focus 3): a burst of 100 states of one
// capability reaches the client as at most one message per wsCoalesce
// (plus the first, sent at once), the last with the last state. The burst
// is published without pauses, so it normally takes far less than
// wsCoalesce (1–2 messages); the bound allows for a slow machine.
func TestWSCoalescesBursts(t *testing.T) {
	e := newEnv(t)
	b, uid := e.signedIn("anna", false)
	d, c := e.simDevice("meter", capOf("meter.p", "power", devices.CapSensor))
	capID := c["meter.p"]
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetAll, Level: policy.LevelView})
	ws := b.ws()
	ws.subscribe(1, capID)
	start := time.Now()
	for i := 0; i < 100; i++ {
		e.publishState(capID, d, fmt.Sprintf(`{"value":%d}`, i))
	}
	elapsed := time.Since(start)
	msgs := ws.collect(500 * time.Millisecond)
	limit := 2 + int(elapsed/wsCoalesce)
	if len(msgs) == 0 || len(msgs) > limit {
		t.Fatalf("%d messages for a burst of %v, want 1–%d: %v", len(msgs), elapsed, limit, msgs)
	}
	last := msgs[len(msgs)-1]
	if last["type"] != "state" || last["reported"].(map[string]any)["value"] != float64(99) {
		t.Fatalf("last message %v, want value 99", last)
	}
}

// TestWSTokenWithinScope: an API token sees only what its scope allows.
func TestWSTokenWithinScope(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	u := e.user("bridge", "", false)
	d1, c1 := e.simDevice("lamp", capOf("lamp.l", "light", devices.CapLight))
	_, c2 := e.simDevice("lamp2", capOf("lamp2.l", "light", devices.CapLight))
	e.grant(policy.Grant{UserID: u.ID, Target: policy.TargetAll, Level: policy.LevelControl})
	scope, _ := json.Marshal(policy.TokenScope{Targets: []policy.ScopeTarget{{Kind: policy.TargetDevice, ID: d1}}})
	token, _, err := e.ids.CreateToken(ctx, u.ID, "ha", scope, nil)
	if err != nil {
		t.Fatal(err)
	}
	b := e.browser()
	b.origin = ""
	ws := b.ws("Authorization", "Bearer "+token)
	if a := ws.subscribe(1, c1["lamp.l"], c2["lamp2.l"]); a["rejected"] != float64(1) {
		t.Fatalf("ack %v", a)
	}
}

// TestWSClosedOnShutdown: the server's shutdown hook closes open
// connections with 1001 (going away).
func TestWSClosedOnShutdown(t *testing.T) {
	e := newEnv(t)
	b, _ := e.signedIn("anna", false)
	ws := b.ws()
	ws.subscribe(1)
	e.handler.CloseWebSockets()
	_, err := ws.read(5 * time.Second)
	if websocket.CloseStatus(err) != websocket.StatusGoingAway {
		t.Fatalf("close status %v (%v), want 1001", websocket.CloseStatus(err), err)
	}
	// New connections are refused once shutting down.
	ws2 := b.ws()
	if _, err := ws2.read(5 * time.Second); websocket.CloseStatus(err) != websocket.StatusGoingAway {
		t.Fatalf("connection after shutdown: %v", err)
	}
}

// TestWSClosedWhenSessionEnds: a revoked session no longer receives
// anything (checked on the next access evaluation).
func TestWSClosedWhenUserDisabled(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	b, uid := e.signedIn("anna", false)
	ws := b.ws()
	ws.subscribe(1)
	u, err := e.ids.GetUser(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	u.Disabled = true
	if err := e.ids.UpdateUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	for {
		_, err := ws.read(5 * time.Second)
		if err == nil {
			continue // access_changed may come first
		}
		if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
			t.Fatalf("close status %v (%v), want 1008", websocket.CloseStatus(err), err)
		}
		break
	}
}

// TestWSSlowConsumerDisconnected: a client that stops reading is
// disconnected once a message cannot be delivered within the slow
// consumer limit (shortened here).
func TestWSSlowConsumerDisconnected(t *testing.T) {
	e := newEnv(t)
	e.handler.s.wsSlow = 300 * time.Millisecond
	b, uid := e.signedIn("anna", false)
	var caps []devices.PluginCapability
	for i := 0; i < 20; i++ {
		caps = append(caps, capOf(fmt.Sprintf("big.%d", i), fmt.Sprintf("v%d", i), devices.CapSensor))
	}
	d, ids := e.simDevice("big", caps...)
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetDevice, TargetID: d, Level: policy.LevelView})
	ws := b.ws()
	var all []string
	for _, id := range ids {
		all = append(all, id)
	}
	ws.subscribe(1, all...)
	payload := `{"blob":"` + strings.Repeat("x", 60<<10) + `"}`
	deadline := time.Now().Add(20 * time.Second)
	for e.handler.OpenWebSockets() > 0 {
		if time.Now().After(deadline) {
			t.Fatal("slow consumer still connected")
		}
		for _, id := range all {
			e.publishState(id, d, payload)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestWSDrainedQueueIsNoSlowConsumer: once the send queue has room or
// nothing is left to send, an earlier full queue no longer counts.
func TestWSDrainedQueueIsNoSlowConsumer(t *testing.T) {
	s := &server{wsSlow: time.Second}
	c := &wsConn{s: s, out: make(chan []byte, 1), pending: map[string]wsPending{}, lastSent: map[string]time.Time{},
		lastGroup: map[string]string{}}
	c.loopCtx, c.loopStop = context.WithCancel(context.Background())
	defer c.loopStop()
	c.flush = time.NewTimer(time.Hour)
	defer c.flush.Stop()
	c.fullSince = time.Now().Add(-time.Minute) // full long ago, drained since
	if !c.onFlush() || !c.fullSince.IsZero() || c.loopCtx.Err() != nil {
		t.Fatal("drained client treated as slow consumer")
	}
	// Still full and something waiting: disconnected.
	c.out <- []byte("x")
	c.backlog = [][]byte{[]byte("y")}
	c.fullSince = time.Now().Add(-time.Minute)
	if c.onFlush() || c.loopCtx.Err() == nil {
		t.Fatal("full queue for a minute not disconnected")
	}
}

// TestWSClosedWhenSessionRevoked: revoking the session's client closes
// the socket within the recheck interval of 5 s (1008).
func TestWSClosedWhenSessionRevoked(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	b, uid := e.signedIn("anna", false)
	ws := b.ws()
	ws.subscribe(1)
	clients, err := e.ids.ListClients(ctx, uid)
	if err != nil || len(clients) != 1 {
		t.Fatalf("clients %v %v", clients, err)
	}
	if err := e.ids.RevokeClient(ctx, uid, clients[0].ID); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, err = ws.read(8 * time.Second)
	if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
		t.Fatalf("close status %v (%v), want 1008", websocket.CloseStatus(err), err)
	}
	if el := time.Since(start); el > 7*time.Second {
		t.Fatalf("closed after %v", el)
	}
}

// TestWSResyncsAfterDroppedEvents: when the connection's event buffer
// overflows and the KindPolicyChanged of a revocation is lost, the
// connection notices the drop, re-evaluates access (access_changed) and
// sends no further state of the revoked capability.
func TestWSResyncsAfterDroppedEvents(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	b, uid := e.signedIn("anna", false)
	role, err := e.ids.CreateRole(ctx, "Familie", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ids.SetUserRoles(ctx, uid, []string{role.ID}); err != nil {
		t.Fatal(err)
	}
	d, c := e.simDevice("lamp", capOf("lamp.l", "light", devices.CapLight))
	capID := c["lamp.l"]
	e.grant(policy.Grant{RoleID: role.ID, Target: policy.TargetAll, Level: policy.LevelView})

	// A one-event buffer, and a hook that holds the run loop on the first
	// state event once armed: the next event fills the buffer, the
	// revocation's event is dropped.
	var armed atomic.Bool
	blocked, release := make(chan struct{}), make(chan struct{})
	e.handler.s.wsBuffer = 1
	e.handler.s.wsEventHook = func(ev events.Event) {
		if ev.Kind == events.KindState && armed.CompareAndSwap(true, false) {
			close(blocked)
			<-release
		}
	}
	ws := b.ws()
	ws.subscribe(1, capID)
	armed.Store(true)
	e.publishState(capID, d, `{"on":true}`)
	<-blocked
	e.publishState(capID, d, `{"on":false}`) // fills the buffer
	before := e.bus.DroppedTotal()
	if err := e.ids.SetUserRoles(ctx, uid, nil); err != nil {
		t.Fatal(err)
	}
	if e.bus.DroppedTotal() == before {
		t.Fatal("revocation event was not dropped")
	}
	close(release)

	if m := ws.expect("state"); m["reported"].(map[string]any)["on"] != true {
		t.Fatalf("first state %v", m)
	}
	ws.expect("access_changed")
	e.publishState(capID, d, `{"on":true}`)
	if msgs := ws.collect(300 * time.Millisecond); len(msgs) != 0 {
		t.Fatalf("messages after the revocation: %v", msgs)
	}
}

// TestWSDeviceEventFiltered: a device_event reaches only connections that
// may view the capability (and subscribed to it), like state messages.
func TestWSDeviceEventFiltered(t *testing.T) {
	e := newEnv(t)
	bAnna, anna := e.signedIn("anna", false)
	bBob, _ := e.signedIn("bob", false)
	d, c := e.simDevice("taster", capOf("taster.b", "button", devices.CapEvent))
	capID := c["taster.b"]
	e.grant(policy.Grant{UserID: anna, Target: policy.TargetDevice, TargetID: d, Level: policy.LevelView})

	wsAnna, wsBob := bAnna.ws(), bBob.ws()
	if ack := wsAnna.subscribe(1, capID); ack["rejected"] != float64(0) {
		t.Fatalf("anna ack %v", ack)
	}
	if ack := wsBob.subscribe(1, capID); ack["rejected"] != float64(1) {
		t.Fatalf("bob ack %v", ack)
	}
	at := time.Date(2026, 11, 21, 10, 31, 0, 0, time.UTC)
	for seq := int64(1); seq <= 2; seq++ { // the same name twice in a row: both arrive
		e.bus.Publish(events.Event{Kind: events.KindDeviceEvent, Payload: devices.DeviceEvent{
			CapabilityID: capID, DeviceID: d, Event: "press", Seq: seq, At: at}})
	}
	for seq := float64(1); seq <= 2; seq++ {
		m := wsAnna.expect("device_event")
		if m["capability_id"] != capID || m["device_id"] != d || m["event"] != "press" || m["seq"] != seq ||
			m["at"] != "2026-11-21T10:31:00Z" {
			t.Fatalf("device_event %v", m)
		}
	}
	if msgs := wsBob.collect(300 * time.Millisecond); len(msgs) != 0 {
		t.Fatalf("bob received %v", msgs)
	}
}
