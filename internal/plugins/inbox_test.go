package plugins

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginpb"
	"smarthome/internal/devices"
	"smarthome/internal/events"
)

func su(ext string, avail pluginpb.Availability, rep string) *pluginpb.StateUpdate {
	return &pluginpb.StateUpdate{ExternalCapabilityId: ext, Availability: avail, ReportedJson: rep}
}

const avOK, avOff = pluginpb.Availability_AVAILABILITY_AVAILABLE, pluginpb.Availability_AVAILABILITY_UNAVAILABLE

// describe renders the inbox content as "ext=value/availability" items.
func describe(items []inboxItem) []string {
	var out []string
	for _, it := range items {
		if it.msg != nil {
			out = append(out, "msg")
			continue
		}
		s := it.state
		out = append(out, fmt.Sprintf("%s=%s/%d%s", s.GetExternalCapabilityId(), s.GetReportedJson(), s.GetAvailability(), s.GetAvailabilityReason()))
	}
	return out
}

func pushAll(t *testing.T, q *inbox, items ...any) {
	t.Helper()
	for _, it := range items {
		var ok bool
		switch v := it.(type) {
		case *pluginpb.StateUpdate:
			ok = q.push(inboxItem{state: v}, nil, nil)
		case *pluginpb.PluginMessage:
			ok = q.push(inboxItem{msg: v}, nil, nil)
		}
		if !ok {
			t.Fatal("push failed")
		}
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestInboxCoalescesStateReports(t *testing.T) {
	ready := &pluginpb.PluginMessage{Msg: &pluginpb.PluginMessage_Ready{Ready: &pluginpb.Ready{}}}
	for _, tc := range []struct {
		name  string
		items []any
		want  []string
	}{
		{"latest value wins per capability", []any{
			su("a", avOK, "1"), su("b", avOK, "1"), su("a", avOK, "2"), su("a", avOK, "3"), su("b", avOK, "2"),
		}, []string{"a=3/1", "b=2/1"}},
		{"measurements merge", []any{
			su("t", avOK, `{"value":20.1}`), su("t", avOK, `{"value":20.3}`),
			su("l", avOK, `{"on":true,"brightness":10,"color":{"x":0.1,"y":0.2}}`),
			su("l", avOK, `{"on":true,"brightness":20,"color":{"x":0.3,"y":0.2}}`),
		}, []string{`t={"value":20.3}/1`, `l={"on":true,"brightness":20,"color":{"x":0.3,"y":0.2}}/1`}},
		{"a discrete change is never merged", []any{
			su("m", avOK, `{"on":true}`), su("m", avOK, `{"on":false}`), su("m", avOK, `{"on":true}`),
			su("d", avOK, `{"contact":"open","linkquality":80}`), su("d", avOK, `{"contact":"closed","linkquality":81}`),
			su("k", avOK, `{"mode":"heat","value":20}`), su("k", avOK, `{"mode":"heat","value":21,"extra":1}`),
			su("s", avOK, `"on"`), su("s", avOK, `"off"`),
		}, []string{`m={"on":true}/1`, `m={"on":false}/1`, `m={"on":true}/1`,
			`d={"contact":"open","linkquality":80}/1`, `d={"contact":"closed","linkquality":81}/1`,
			`k={"mode":"heat","value":20}/1`, `k={"mode":"heat","value":21,"extra":1}/1`,
			`s="on"/1`, `s="off"/1`}},
		{"availability change is kept as its own step", []any{
			su("a", avOK, "1"), su("a", avOff, ""), su("a", avOff, ""), su("a", avOK, "2"), su("a", avOK, "3"),
		}, []string{"a=1/1", "a=/2", "a=3/1"}},
		{"reason change is kept", []any{
			&pluginpb.StateUpdate{ExternalCapabilityId: "a", Availability: avOff, AvailabilityReason: "x"},
			&pluginpb.StateUpdate{ExternalCapabilityId: "a", Availability: avOff, AvailabilityReason: "y"},
		}, []string{"a=/2x", "a=/2y"}},
		{"report without value does not swallow a value", []any{
			su("a", avOK, "1"), su("a", avOK, ""), su("a", avOK, ""),
		}, []string{"a=1/1", "a=/1"}},
		{"events are never coalesced", []any{
			su("e", avOK, `{"event":"press","seq":1}`), su("e", avOK, `{"event":"press","seq":2}`),
			su("e", avOK, `{"event":"release","seq":3}`),
		}, []string{`e={"event":"press","seq":1}/1`, `e={"event":"press","seq":2}/1`, `e={"event":"release","seq":3}/1`}},
		{"a report after an event stays behind it", []any{
			su("e", avOK, "1"), su("e", avOK, `{"event":"press","seq":1}`), su("e", avOK, "2"),
		}, []string{"e=1/1", `e={"event":"press","seq":1}/1`, "e=2/1"}},
		{"other messages are barriers", []any{
			su("a", avOK, "1"), ready, su("a", avOK, "2"), su("a", avOK, "3"),
		}, []string{"a=1/1", "msg", "a=3/1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := newInbox()
			pushAll(t, q, tc.items...)
			if got := describe(q.take()); !equalStrings(got, tc.want) {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			if got := q.take(); len(got) != 0 {
				t.Fatalf("not emptied: %v", describe(got))
			}
		})
	}
}

// A full inbox makes push wait for the worker; a stop channel ends the wait.
func TestInboxBounded(t *testing.T) {
	q := newInbox()
	for i := range maxInbox {
		pushAll(t, q, su(fmt.Sprintf("c%d", i), avOK, "1"))
	}
	// Replacing a waiting report needs no room.
	pushAll(t, q, su("c0", avOK, "2"))
	stop := make(chan struct{})
	done := make(chan bool)
	go func() { done <- q.push(inboxItem{state: su("new", avOK, "1")}, stop, nil) }()
	select {
	case <-done:
		t.Fatal("push into a full inbox did not wait")
	case <-time.After(50 * time.Millisecond):
	}
	if n := len(q.take()); n != maxInbox {
		t.Fatalf("took %d", n)
	}
	if !<-done {
		t.Fatal("push failed after the worker made room")
	}
	for i := range maxInbox - 1 {
		pushAll(t, q, su(fmt.Sprintf("d%d", i), avOK, "1"))
	}
	go func() { done <- q.push(inboxItem{state: su("late", avOK, "1")}, nil, stop) }()
	close(stop)
	if <-done {
		t.Fatal("push succeeded after stop")
	}
}

// fakeSession is a plugin session driven by the test over the plugin's socket.
type fakeSession struct {
	stream pluginpb.Core_SessionClient
}

// connectFake serves plugin id's socket and connects to it as the plugin:
// Hello, Welcome, the given messages, Ready. The plugin must be known to the
// host but not started.
func connectFake(t *testing.T, e *env, id string, first ...*pluginpb.PluginMessage) *fakeSession {
	t.Helper()
	p := e.host.plugin(id)
	if p == nil {
		t.Fatalf("plugin %s unknown", id)
	}
	srv, err := e.host.serve(p)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := grpc.NewClient("unix://"+srv.path, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); conn.Close(); srv.close() })
	stream, err := pluginpb.NewCoreClient(conn).Session(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeSession{stream: stream}
	f.send(t, &pluginpb.PluginMessage{Msg: &pluginpb.PluginMessage_Hello{Hello: &pluginpb.Hello{ProtocolVersion: ProtocolVersion, PluginId: id}}})
	if m, err := stream.Recv(); err != nil || m.GetWelcome() == nil {
		t.Fatalf("welcome: %v %v", m, err)
	}
	for _, m := range first {
		f.send(t, m)
	}
	f.send(t, &pluginpb.PluginMessage{Msg: &pluginpb.PluginMessage_Ready{Ready: &pluginpb.Ready{}}})
	waitFor(t, "session ready", func() bool { return e.host.readySession(id) != nil })
	return f
}

func (f *fakeSession) send(t *testing.T, m *pluginpb.PluginMessage) {
	t.Helper()
	if err := f.stream.Send(m); err != nil {
		t.Fatal(err)
	}
}

func upsertMsg(dev string, caps ...*pluginpb.Capability) *pluginpb.PluginMessage {
	return &pluginpb.PluginMessage{Msg: &pluginpb.PluginMessage_UpsertDevice{UpsertDevice: &pluginpb.UpsertDevice{
		Device: &pluginpb.Device{ExternalId: dev, Name: dev, Capabilities: caps}}}}
}

func stateMsg(u *pluginpb.StateUpdate) *pluginpb.PluginMessage {
	return &pluginpb.PluginMessage{Msg: &pluginpb.PluginMessage_StateUpdate{StateUpdate: u}}
}

// A command's result is delivered at once although thousands of state
// reports sent before it wait for the database (here: held by another
// writer); the reports are all applied afterwards, every event included.
func TestCommandResultNotDelayedByStateFlood(t *testing.T) {
	e := newEnv(t, fakeSpec{id: "flood"}) // not builtin: the host does not start it
	e.start(t)
	ctx := context.Background()
	devEvents, cancel := e.bus.Subscribe(8192, events.KindDeviceEvent)
	defer cancel()
	f := connectFake(t, e, "flood", upsertMsg("dev1",
		&pluginpb.Capability{ExternalId: "light", Key: "light", Type: string(devices.CapSwitch)},
		&pluginpb.Capability{ExternalId: "btn", Key: "action", Type: string(devices.CapEvent)}))
	waitFor(t, "device", func() bool { _, _, ok := e.capState("flood", "light"); return ok })

	// Another writer holds the write lock: no state report can be stored.
	conn, err := e.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		t.Fatal(err)
	}
	locked := true
	unlock := func() {
		if locked {
			locked = false
			if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
				t.Error(err)
			}
		}
	}
	defer unlock()

	const flood = 5000
	sent := make(chan time.Time, 1)
	go func() {
		m, err := f.stream.Recv()
		if err != nil || m.GetCommand() == nil {
			t.Errorf("command: %v %v", m, err)
			return
		}
		for i := 1; i <= flood; i++ {
			rep := fmt.Sprintf(`{"event":"press","seq":%d}`, i)
			if err := f.stream.Send(stateMsg(su("btn", avOK, rep))); err != nil {
				t.Errorf("send: %v", err)
				return
			}
		}
		if err := f.stream.Send(stateMsg(su("light", avOK, `{"on":true}`))); err != nil {
			t.Errorf("send: %v", err)
			return
		}
		sent <- time.Now()
		_ = f.stream.Send(&pluginpb.PluginMessage{Msg: &pluginpb.PluginMessage_CommandResult{CommandResult: &pluginpb.CommandResult{
			RequestId: m.GetCommand().GetRequestId(), Ok: true}}})
	}()
	err = e.host.Dispatch(ctx, "flood", "light", devices.Command{Name: "turn_on"})
	done := time.Now()
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	if d := done.Sub(<-sent); d > 2*time.Second {
		t.Fatalf("result delivered %v after it was sent", d)
	}
	if _, st, _ := e.capState("flood", "light"); st.Reported != nil {
		t.Fatalf("state applied while the database was locked: %s", st.Reported)
	}
	unlock()

	// 5000 real writes take a while under the race detector.
	deadline := time.Now().Add(2 * time.Minute)
	for len(devEvents) < flood {
		if time.Now().After(deadline) {
			t.Fatalf("%d of %d device events", len(devEvents), flood)
		}
		time.Sleep(20 * time.Millisecond)
	}
	e.waitReported(t, "flood", "light", devices.AvailAvailable, `{"on":true}`)
	for i := int64(1); i <= flood; i++ {
		if de := (<-devEvents).Payload.(devices.DeviceEvent); de.Seq != i {
			t.Fatalf("device event %d has seq %d", i, de.Seq)
		}
	}
}

// Reports of one capability that pile up while the database is busy are
// applied as the latest value; an availability change in between is kept.
func TestStateFloodCoalesced(t *testing.T) {
	e := newEnv(t, fakeSpec{id: "flood"})
	e.start(t)
	ctx := context.Background()
	f := connectFake(t, e, "flood", upsertMsg("dev1",
		&pluginpb.Capability{ExternalId: "dim", Key: "light", Type: string(devices.CapLight)}))
	waitFor(t, "device", func() bool { _, _, ok := e.capState("flood", "dim"); return ok })
	capID, _, _ := e.capState("flood", "dim")
	states, cancel := e.bus.Subscribe(8192, events.KindState)
	defer cancel()

	conn, err := e.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 1000; i++ {
		f.send(t, stateMsg(su("dim", avOK, fmt.Sprintf(`{"on":true,"brightness":%d}`, i%100))))
	}
	f.send(t, stateMsg(su("dim", avOff, "")))
	f.send(t, stateMsg(su("dim", avOK, `{"on":true,"brightness":7}`)))
	// A result after the flood proves everything before it was received.
	res := make(chan error, 1)
	go func() { res <- e.host.Dispatch(ctx, "flood", "dim", devices.Command{Name: "turn_on"}) }()
	m, err := f.stream.Recv()
	if err != nil {
		t.Fatal(err)
	}
	f.send(t, &pluginpb.PluginMessage{Msg: &pluginpb.PluginMessage_CommandResult{CommandResult: &pluginpb.CommandResult{
		RequestId: m.GetCommand().GetRequestId(), Ok: true}}})
	if err := <-res; err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		t.Fatal(err)
	}
	e.waitReported(t, "flood", "dim", devices.AvailAvailable, `{"on":true,"brightness":7}`)

	// Events go out after the commit: collect them up to the last report.
	var seen []devices.Availability
	timeout := time.After(15 * time.Second)
	for last := false; !last; {
		select {
		case ev := <-states:
			se := ev.Payload.(devices.StateEvent)
			if se.CapabilityID != capID {
				continue
			}
			seen = append(seen, se.State.Availability)
			last = string(se.State.Reported) == `{"on":true,"brightness":7}` && se.State.Availability == devices.AvailAvailable
		case <-timeout:
			t.Fatalf("state events so far: %v", seen)
		}
	}
	// At most the reports before the lock took effect plus the three
	// coalesced steps: available, unavailable, available.
	if len(seen) > 10 || len(seen) < 3 {
		t.Fatalf("%d state events: %v", len(seen), seen)
	}
	tail := seen[len(seen)-3:]
	if tail[0] != devices.AvailAvailable || tail[1] != devices.AvailUnavailable || tail[2] != devices.AvailAvailable {
		t.Fatalf("availability steps lost: %v", seen)
	}
}

// A result waits for the non-state messages the plugin sent before it: an
// action result after a device upsert that is still being stored arrives
// only once the device exists.
func TestResultWaitsForEarlierUpsert(t *testing.T) {
	e := newEnv(t, fakeSpec{id: "order"})
	e.start(t)
	ctx := context.Background()
	f := connectFake(t, e, "order")

	conn, err := e.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		t.Fatal(err)
	}
	res := make(chan error, 1)
	go func() {
		_, err := e.host.Action(ctx, "order", "echo", nil)
		res <- err
	}()
	m, err := f.stream.Recv()
	if err != nil || m.GetActionRequest() == nil {
		t.Fatalf("action request: %v %v", m, err)
	}
	f.send(t, upsertMsg("dev1", &pluginpb.Capability{ExternalId: "c1", Key: "power", Type: string(devices.CapSwitch)}))
	f.send(t, stateMsg(su("c1", avOK, `{"on":true}`)))
	f.send(t, &pluginpb.PluginMessage{Msg: &pluginpb.PluginMessage_ActionResult{ActionResult: &pluginpb.ActionResult{
		RequestId: m.GetActionRequest().GetRequestId(), Ok: true}}})
	select {
	case err := <-res:
		t.Fatalf("result delivered before the upsert was stored: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		t.Fatal(err)
	}
	if err := <-res; err != nil {
		t.Fatal(err)
	}
	if _, _, ok := e.capState("order", "c1"); !ok {
		t.Fatal("device not stored when the result arrived")
	}
}

// A batch whose transaction fails is stored report by report: only the bad
// report is lost, the availability change in the same batch is kept.
func TestStateBatchFallsBackToSingleReports(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	err := e.reg.UpsertFromPlugin(ctx, "x", devices.PluginDevice{ExternalID: "dev1", Name: "D",
		Capabilities: []devices.PluginCapability{
			{ExternalID: "a", Key: "a", Name: "A", Type: devices.CapSensor},
			{ExternalID: "b", Key: "b", Name: "B", Type: devices.CapSensor},
			{ExternalID: "c", Key: "c", Name: "C", Type: devices.CapSwitch}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`CREATE TRIGGER boom BEFORE UPDATE OF reported ON capability_state
		WHEN NEW.reported = '"boom"' BEGIN SELECT RAISE(ABORT, 'boom'); END`); err != nil {
		t.Fatal(err)
	}
	e.host.applyStates(ctx, "x", []*pluginpb.StateUpdate{
		su("a", avOK, `{"value":1}`), su("b", avOK, `"boom"`), su("c", avOff, "")})
	if _, st, _ := e.capState("x", "a"); string(st.Reported) != `{"value":1}` {
		t.Fatalf("a: %+v", st)
	}
	if _, st, _ := e.capState("x", "b"); st.Reported != nil {
		t.Fatalf("b: %+v", st)
	}
	if _, st, _ := e.capState("x", "c"); st.Availability != devices.AvailUnavailable {
		t.Fatalf("c: availability change lost: %+v", st)
	}
}

func TestOnlyMeasurementsChangedFlagsAndSize(t *testing.T) {
	big := `{"value":1,"pad":"` + strings.Repeat("x", maxMergePayload) + `"}`
	for _, c := range []struct {
		prev, next string
		want       bool
	}{
		{`{"value":20.1}`, `{"value":20.3}`, true},
		{`{"value":0}`, `{"value":1}`, false}, // a numeric flag flips
		{`{"value":1}`, `{"value":0}`, false},
		{`{"value":1}`, `{"value":1}`, true},
		{`{"value":1}`, `{"value":2}`, true}, // a level, not a flag
		{big, big, false},                    // too large to compare
	} {
		if got := onlyMeasurementsChanged(c.prev, c.next); got != c.want {
			t.Errorf("onlyMeasurementsChanged(%.30s, %.30s) = %v, want %v", c.prev, c.next, got, c.want)
		}
	}
}
