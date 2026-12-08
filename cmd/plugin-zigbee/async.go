package main

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"math"
	"reflect"
	"strings"
	"sync"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

// The bridge never reports to the core from the MQTT callback or under
// bridge.mu: a blocked report would stall paho's read loop (and with it the
// PUBACK of our own /set publishes). Incoming messages go through an inbox
// to a worker goroutine, outgoing reports through an outbox to a sender
// goroutine. Without startAsync (tests) both run synchronously.

// inboxSoftLimit is the queue length from which a message of a topic that is
// already queued is merged into the queued one instead of appended. Messages
// that must not be coalesced (actions, events, responses) are always kept,
// so the limit is soft.
const inboxSoftLimit = 2048

// Thresholds below which a change of battery or linkquality alone is not
// worth a report.
var extraThreshold = map[string]float64{"battery": 1, "linkquality": 10}

type inMsg struct {
	topic    string
	payload  []byte
	retained bool
	kind     int
}

const (
	coalesceNone   = iota // never merged (events, actions, responses, logs)
	coalesceMerge         // device state: the objects are merged
	coalesceLatest        // the latest message of the topic wins
)

type inbox struct {
	mu    sync.Mutex
	items []*inMsg
	idx   map[string]*inMsg // topic -> last queued, still mergeable message
	wake  chan struct{}
}

type outItem struct {
	capID  string
	avail  pluginsdk.Availability
	reason string
	state  any
	event  bool
}

type outbox struct {
	mu    sync.Mutex
	items []*outItem
	idx   map[string]*outItem // capID -> queued, still coalescable report
	wake  chan struct{}
}

// sentState is what the core last received for a capability.
type sentState struct {
	avail    pluginsdk.Availability
	reason   string
	hasState bool
	base     map[string]any     // state without battery and linkquality
	extras   map[string]float64 // battery and linkquality as sent
}

func newAsync(b *bridge) {
	b.in = &inbox{idx: map[string]*inMsg{}, wake: make(chan struct{}, 1)}
	b.outq = &outbox{idx: map[string]*outItem{}, wake: make(chan struct{}, 1)}
}

// startAsync switches the bridge to queued processing until ctx ends.
func (b *bridge) startAsync(ctx context.Context) {
	b.async = true
	go b.runWorker(ctx)
	go b.runSender(ctx)
}

// submit is what the MQTT callback calls: it only queues.
func (b *bridge) submit(topic string, payload []byte, retained bool) {
	if !b.async {
		b.handleMessage(topic, payload, retained)
		return
	}
	m := &inMsg{topic: topic, payload: bytes.Clone(payload), retained: retained, kind: b.coalesceKind(topic, payload)}
	q := b.in
	q.mu.Lock()
	if m.kind != coalesceNone && len(q.items) >= inboxSoftLimit {
		if old := q.idx[topic]; old != nil {
			old.payload, old.retained = mergePayload(old.payload, m.payload, m.kind), m.retained
			q.mu.Unlock()
			return
		}
	}
	q.items = append(q.items, m)
	if m.kind != coalesceNone {
		q.idx[topic] = m
	} else {
		delete(q.idx, topic) // nothing may be merged across an event
	}
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// coalesceKind decides how a message may be merged with an older one of the
// same topic. The check is conservative and cheap (no JSON parsing): a
// payload mentioning "action" is an event and is never touched.
func (b *bridge) coalesceKind(topic string, payload []byte) int {
	rest, ok := strings.CutPrefix(topic, b.baseTopic()+"/")
	if !ok || bytes.Contains(payload, []byte(`"action"`)) {
		return coalesceNone
	}
	switch {
	case rest == "bridge/state", rest == "bridge/devices", rest == "bridge/info", rest == "bridge/groups",
		strings.HasSuffix(rest, "/availability"):
		return coalesceLatest
	case strings.HasPrefix(rest, "bridge/"), strings.HasSuffix(rest, "/set"), strings.HasSuffix(rest, "/get"):
		return coalesceNone
	}
	return coalesceMerge
}

// mergePayload combines an older and a newer message of one topic.
func mergePayload(old, cur []byte, kind int) []byte {
	if kind != coalesceMerge {
		return cur
	}
	var a, c map[string]any
	if json.Unmarshal(old, &a) != nil || json.Unmarshal(cur, &c) != nil {
		return cur
	}
	maps.Copy(a, c)
	out, err := json.Marshal(a)
	if err != nil {
		return cur
	}
	return out
}

func (b *bridge) runWorker(ctx context.Context) {
	q := b.in
	for {
		select {
		case <-ctx.Done():
			return
		case <-q.wake:
		}
		for {
			q.mu.Lock()
			batch := q.items
			q.items, q.idx = nil, map[string]*inMsg{}
			q.mu.Unlock()
			if len(batch) == 0 {
				break
			}
			for _, m := range batch {
				b.handleMessage(m.topic, m.payload, m.retained)
			}
		}
	}
}

func (b *bridge) runSender(ctx context.Context) {
	q := b.outq
	for {
		select {
		case <-ctx.Done():
			return
		case <-q.wake:
		}
		for {
			q.mu.Lock()
			batch := q.items
			q.items, q.idx = nil, map[string]*outItem{}
			q.mu.Unlock()
			if len(batch) == 0 {
				break
			}
			for _, it := range batch {
				b.send(it)
			}
		}
	}
}

func (b *bridge) send(it *outItem) {
	if err := b.out.StateWithReason(it.capID, it.avail, it.reason, it.state); err != nil {
		b.logf("error", "reporting state of %s failed: %v", it.capID, err)
		b.forgetSent(it.capID) // so that the next report is not mistaken for a duplicate
	}
}

// dispatch hands a report to the sender (or sends it at once without one).
// Reports of one capability coalesce while queued; events never do.
func (b *bridge) dispatch(it outItem) {
	if !b.async {
		b.send(&it)
		return
	}
	q := b.outq
	q.mu.Lock()
	if old := q.idx[it.capID]; old != nil && !it.event {
		if it.state == nil {
			it.state = old.state // nil keeps the last value: do not lose the queued one
		}
		*old = it
	} else {
		n := it
		q.items = append(q.items, &n)
		if it.event {
			delete(q.idx, it.capID) // later reports must not move before the event
		} else {
			q.idx[it.capID] = &n
		}
	}
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (b *bridge) forgetSent(capIDs ...string) {
	b.sentMu.Lock()
	defer b.sentMu.Unlock()
	for _, id := range capIDs {
		delete(b.sent, id)
	}
}

// resetSent makes the next report of every capability go out (reconnect:
// the core gets the full picture again).
func (b *bridge) resetSent() {
	b.sentMu.Lock()
	b.sent = map[string]sentState{}
	b.sentMu.Unlock()
}

// changed says whether a report differs from what the core already has, and
// remembers it as sent if so. A nil state keeps the last value, so only a
// change of availability counts then; battery and linkquality alone count
// only beyond their threshold.
func (b *bridge) changed(capID string, avail pluginsdk.Availability, reason string, state any) bool {
	b.sentMu.Lock()
	defer b.sentMu.Unlock()
	if b.sent == nil {
		b.sent = map[string]sentState{}
	}
	cur, seen := b.sent[capID]
	next := cur
	next.avail, next.reason = avail, reason
	diff := !seen || cur.avail != avail || cur.reason != reason
	if m, ok := state.(map[string]any); ok {
		base := make(map[string]any, len(m))
		extras := map[string]float64{}
		for k, v := range m {
			if _, isExtra := extraThreshold[k]; isExtra {
				if f, ok := toFloat(v); ok {
					extras[k] = f
					continue
				}
			}
			base[k] = v
		}
		if !cur.hasState || !reflect.DeepEqual(cur.base, base) || extrasMoved(cur.extras, extras) {
			diff = true
		}
		if diff {
			next.hasState, next.base, next.extras = true, base, extras
		}
	} else if state != nil {
		diff = true // not a state map: always send
	}
	if diff {
		b.sent[capID] = next
	}
	return diff
}

// extrasMoved is true if battery or linkquality appeared, vanished or moved
// by at least their threshold since they were last sent.
func extrasMoved(was, now map[string]float64) bool {
	for k, v := range now {
		w, ok := was[k]
		if !ok || math.Abs(v-w) >= extraThreshold[k] {
			return true
		}
	}
	for k := range was {
		if _, ok := now[k]; !ok {
			return true
		}
	}
	return false
}
