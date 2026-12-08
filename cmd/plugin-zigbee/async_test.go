package main

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

const h2Lq = "54ef4410004e5f6a/linkquality"

func TestDedupSameMessageTwiceReportsOnce(t *testing.T) {
	b, out, _ := newTestBridge(t, "aqara_h2")
	b.feed(h2Name, `{"state":"ON","linkquality":90}`)
	n := len(out.forCap(h2Switch))
	if n == 0 {
		t.Fatal("first message not reported")
	}
	m := out.mark()
	b.feed(h2Name, `{"state":"ON","linkquality":90}`)
	if got := out.after(m); len(got) != 0 {
		t.Fatalf("duplicate message reported again: %+v", got)
	}
	b.feed(h2Name, `{"state":"OFF","linkquality":90}`)
	if st, _ := out.last(h2Switch); st.Reported["on"] != false {
		t.Fatalf("change not reported: %+v", st)
	}
}

func TestExtrasThreshold(t *testing.T) {
	b, out, _ := newTestBridge(t, "aqara_h2")
	b.feed(h2Name, `{"state":"ON","linkquality":100,"battery":80}`)
	m := out.mark()
	b.feed(h2Name, `{"linkquality":95}`) // within +-10
	b.feed(h2Name, `{"linkquality":91,"battery":80}`)
	// The linkquality sensor reports its own exact value; no other
	// capability may be reported for the extras alone.
	for _, s := range out.after(m) {
		if s.ID != h2Lq {
			t.Fatalf("small extras change reported for %s: %+v", s.ID, s)
		}
	}
	b.feed(h2Name, `{"linkquality":89}`) // 11 away from the last sent value
	var got []stateRec
	for _, s := range out.after(m) {
		if s.ID == h2Switch {
			got = append(got, s)
		}
	}
	if len(got) == 0 {
		t.Fatal("linkquality beyond the threshold not reported")
	}
	if st, _ := out.last(h2Switch); st.Reported["linkquality"] != float64(89) {
		t.Errorf("switch state lacks the new linkquality: %+v", st)
	}
	m = out.mark()
	b.feed(h2Name, `{"battery":79}`) // battery moves by 1
	if len(out.after(m)) == 0 {
		t.Fatal("battery change by 1 not reported")
	}
}

func TestResendAllOnReconnect(t *testing.T) {
	b, out, _ := newTestBridge(t, "aqara_h2")
	b.feed(h2Name, `{"state":"ON","linkquality":90}`)
	m := out.mark()
	b.setConnected(false)
	b.setConnected(true)
	b.handleMessage(testBase+"/bridge/state", []byte(`{"state":"online"}`), true)
	got := out.after(m)
	var full bool
	for _, s := range got {
		if s.ID == h2Switch && s.Avail == pluginsdk.Available && s.Reported["on"] == true {
			full = true
		}
	}
	if !full {
		t.Fatalf("no full resend after reconnect: %+v", got)
	}
}

// blockingSink blocks every state report until released.
type blockingSink struct {
	recSink
	release chan struct{}
}

func (s *blockingSink) StateWithReason(id string, a pluginsdk.Availability, reason string, reported any) error {
	<-s.release
	return s.recSink.StateWithReason(id, a, reason, reported)
}

func TestCallbackNeverBlocks(t *testing.T) {
	out := &blockingSink{release: make(chan struct{})}
	b := newBridge(out, &pubRec{}, time.Now())
	b.configure(testBase, levelControl)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	b.startAsync(ctx)
	b.setConnected(true)
	b.submit(testBase+"/bridge/state", []byte(`{"state":"online"}`), true)
	b.submit(testBase+"/bridge/devices", devicesPayload(t, "aqara_h2"), true)

	done := make(chan struct{})
	go func() {
		for i := 0; i < 5000; i++ {
			b.submit(fmt.Sprintf("%s/%s", testBase, h2Name), []byte(fmt.Sprintf(`{"state":"ON","power":%d}`, i)), false)
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("the MQTT callback blocked on a blocked sink")
	}
	// The bridge stays usable (mu is not held by a blocked report).
	locked := make(chan struct{})
	go func() { b.baseTopic(); b.isConnected(); close(locked) }()
	select {
	case <-locked:
	case <-time.After(2 * time.Second):
		t.Fatal("bridge.mu is held by a blocked report")
	}
	close(out.release)
	waitFor(t, "state reported after release", 3*time.Second, func() bool {
		_, ok := out.last(h2Switch)
		return ok
	})
}

func TestInboxCoalescesStateButKeepsActions(t *testing.T) {
	b := newBridge(&recSink{}, &pubRec{}, time.Now())
	b.async = true // no worker: inspect the queue
	topic := testBase + "/dev"
	for i := 0; i < inboxSoftLimit+10; i++ {
		b.submit(testBase+"/filler"+fmt.Sprint(i), []byte(`{"a":1}`), false)
	}
	b.submit(topic, []byte(`{"temperature":1,"humidity":5}`), false)
	b.submit(topic, []byte(`{"temperature":2}`), false) // over the limit: merged
	b.submit(topic, []byte(`{"action":"single"}`), false)
	b.submit(topic, []byte(`{"action":"single"}`), false)
	b.submit(topic, []byte(`{"temperature":3}`), false) // must not merge across the actions

	b.in.mu.Lock()
	defer b.in.mu.Unlock()
	var seq []string
	for _, m := range b.in.items {
		if m.topic == topic {
			seq = append(seq, string(m.payload))
		}
	}
	want := []string{`{"humidity":5,"temperature":2}`, `{"action":"single"}`, `{"action":"single"}`, `{"temperature":3}`}
	if fmt.Sprint(seq) != fmt.Sprint(want) {
		t.Fatalf("queue for the topic = %v, want %v", seq, want)
	}
}

func TestActionEventsNeverCoalesced(t *testing.T) {
	out := &blockingSink{release: make(chan struct{})}
	b := newBridge(out, &pubRec{}, time.Now())
	b.configure(testBase, levelControl)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	b.startAsync(ctx)
	b.setConnected(true)
	b.submit(testBase+"/bridge/state", []byte(`{"state":"online"}`), true)
	b.submit(testBase+"/bridge/devices", devicesPayload(t, "aqara_h2"), true)
	waitFor(t, "device known", 2*time.Second, func() bool { return out.upserts() > 0 })

	const presses = 50
	for i := 0; i < presses; i++ {
		b.submit(fmt.Sprintf("%s/%s", testBase, h2Name), []byte(`{"action":"single","linkquality":90}`), false)
	}
	close(out.release)
	count := func() (n int) {
		for _, s := range out.recSink.after(0) {
			if _, ok := s.Reported["event"]; ok {
				n++
			}
		}
		return
	}
	waitFor(t, "all events reported", 5*time.Second, func() bool { return count() == presses })
	// seq strictly increasing: in order, none lost.
	prev := -1.0
	for _, s := range out.recSink.after(0) {
		if _, ok := s.Reported["event"]; !ok {
			continue
		}
		seq, _ := s.Reported["seq"].(float64)
		if seq <= prev {
			t.Fatalf("events out of order: %v after %v", seq, prev)
		}
		prev = seq
	}
}

func TestHeartbeatLetsDuplicateThrough(t *testing.T) {
	b, out, _ := newTestBridge(t, "aqara_h2")
	clock := time.Now()
	b.now = func() time.Time { return clock }
	b.feed(h2Name, `{"state":"ON"}`)
	m := out.mark()
	clock = clock.Add(9 * time.Minute)
	b.feed(h2Name, `{"state":"ON"}`)
	if got := out.after(m); len(got) != 0 {
		t.Fatalf("duplicate within the heartbeat reported: %+v", got)
	}
	clock = clock.Add(2 * time.Minute)
	b.feed(h2Name, `{"state":"ON"}`)
	if st, _ := out.last(h2Switch); len(out.after(m)) == 0 || st.Reported["on"] != true {
		t.Fatalf("no heartbeat report after 11 minutes: %+v", out.after(m))
	}
}

func TestOutboxDoesNotMergeDiscreteChanges(t *testing.T) {
	b := newBridge(&recSink{}, &pubRec{}, time.Now())
	b.async = true
	av := pluginsdk.Available
	b.dispatch(outItem{capID: "c", avail: av, state: map[string]any{"on": true, "t": 1.0}})
	b.dispatch(outItem{capID: "c", avail: av, state: map[string]any{"on": false, "t": 1.0}}) // discrete change
	b.dispatch(outItem{capID: "c", avail: av, state: map[string]any{"on": false, "t": 2.0}}) // numeric only: merged
	b.dispatch(outItem{capID: "c", avail: pluginsdk.Unavailable, reason: "x"})               // availability change
	b.dispatch(outItem{capID: "c", avail: av, state: map[string]any{"on": false, "t": 3.0}})
	b.outq.mu.Lock()
	defer b.outq.mu.Unlock()
	if len(b.outq.items) != 4 {
		t.Fatalf("queued %d reports, want 4", len(b.outq.items))
	}
	if b.outq.items[0].state.(map[string]any)["on"] != true || b.outq.items[1].state.(map[string]any)["t"] != 2.0 {
		t.Errorf("order or merge wrong: %+v %+v", b.outq.items[0], b.outq.items[1])
	}
}

func TestInboxMergeTakesNewerPosition(t *testing.T) {
	b := newBridge(&recSink{}, &pubRec{}, time.Now())
	b.async = true
	for i := 0; i < inboxSoftLimit; i++ {
		b.submit(testBase+"/filler"+fmt.Sprint(i), []byte(`{"a":1}`), false)
	}
	b.submit(testBase+"/dev", []byte(`{"t":1}`), false)
	b.submit(testBase+"/bridge/devices", []byte(`[]`), false)
	b.submit(testBase+"/dev", []byte(`{"t":2}`), false) // merged, must come after bridge/devices
	b.in.mu.Lock()
	defer b.in.mu.Unlock()
	n := len(b.in.items)
	if b.in.items[n-1].topic != testBase+"/dev" || b.in.items[n-2].topic != testBase+"/bridge/devices" {
		t.Fatalf("merged message jumped ahead: %s, %s", b.in.items[n-2].topic, b.in.items[n-1].topic)
	}
}

func TestOutboxCoalescesStateNotEvents(t *testing.T) {
	b := newBridge(&recSink{}, &pubRec{}, time.Now())
	b.async = true
	b.dispatch(outItem{capID: "c", avail: pluginsdk.Available, state: map[string]any{"v": 1.0}})
	b.dispatch(outItem{capID: "c", avail: pluginsdk.Available, state: map[string]any{"v": 2.0}})
	b.dispatch(outItem{capID: "e", avail: pluginsdk.Available, state: map[string]any{"seq": 1.0}, event: true})
	b.dispatch(outItem{capID: "e", avail: pluginsdk.Available, state: map[string]any{"seq": 2.0}, event: true})
	b.outq.mu.Lock()
	defer b.outq.mu.Unlock()
	if len(b.outq.items) != 3 {
		t.Fatalf("queued %d reports, want 3 (state coalesced, events kept)", len(b.outq.items))
	}
}
