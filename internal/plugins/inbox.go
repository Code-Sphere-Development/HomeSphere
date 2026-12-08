package plugins

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"sync"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginpb"
)

// Inbox limits.
const (
	// maxInbox bounds the messages waiting in a session's inbox. State
	// reports of one capability are merged, so only new capabilities,
	// event reports and other messages make it grow; a plugin that fills
	// it anyway is slowed down (its stream is no longer read).
	maxInbox = 16384
	// maxStateBatch is the most state reports applied in one transaction,
	// so a backlog does not hold the database's write lock for long.
	maxStateBatch = 500
)

// inbox is the ordered queue between a session's receive goroutine and its
// worker. Results skip it unless an earlier non-state message is still
// waiting or being applied (see Host.receive), so a backlog of reports never
// delays commands. State reports waiting in it are coalesced per
// capability: a newer report replaces the waiting one if only measurements
// (numbers) changed, so a flood of e.g. power or brightness readings is
// bounded by the number of capabilities, not by the plugin's report rate.
// Not coalesced, so nothing is lost:
//   - a change of a discrete value (any non-number JSON value: on, contact,
//     occupancy, state, mode …), so a short on→off→on stays three steps;
//   - reports with another availability or reason than the waiting one (an
//     availability change stays a separate step, in order);
//   - a report without value after one with value (the value would be lost);
//   - event reports (see eventLike): every button press counts;
//   - across any other message (device upserts and removals, Ready …):
//     those are barriers, so a report never moves before or after them.
type inbox struct {
	mu    sync.Mutex
	items []inboxItem
	// last maps an external capability ID to the index in items of its
	// waiting report that later reports may replace; reset at barriers.
	last map[string]int
	// barriers counts the non-state messages queued or being applied
	// (done marks one applied); while there are any, results queue too.
	barriers int
	wake     chan struct{} // signalled when items were added
	space    chan struct{} // signalled when the worker took items
}

// inboxItem is either a state report or another message.
type inboxItem struct {
	state *pluginpb.StateUpdate
	msg   *pluginpb.PluginMessage
}

func newInbox() *inbox {
	return &inbox{last: map[string]int{}, wake: make(chan struct{}, 1), space: make(chan struct{}, 1)}
}

// push queues a state report (it.state), merging it into a waiting report
// of the same capability where that loses nothing, or another message
// (it.msg), which is a barrier for coalescing. It waits while the inbox is
// full; false if stop1 or stop2 (nil: never) ended the wait.
func (q *inbox) push(it inboxItem, stop1, stop2 <-chan struct{}) bool {
	for {
		q.mu.Lock()
		if it.state != nil && q.mergeLocked(it.state) {
			q.mu.Unlock()
			return true // replaced a waiting report: the worker is already woken
		}
		if len(q.items) < maxInbox {
			q.appendLocked(it)
			q.mu.Unlock()
			notify(q.wake)
			return true
		}
		q.mu.Unlock()
		select {
		case <-q.space:
		case <-stop1:
			return false
		case <-stop2:
			return false
		}
	}
}

// mergeLocked replaces the waiting report of u's capability with u if that
// loses nothing (see inbox).
func (q *inbox) mergeLocked(u *pluginpb.StateUpdate) bool {
	i, ok := q.last[u.GetExternalCapabilityId()]
	if !ok || eventLike(u) {
		return false
	}
	old := q.items[i].state
	if old.GetAvailability() != u.GetAvailability() || old.GetAvailabilityReason() != u.GetAvailabilityReason() {
		return false
	}
	if !onlyMeasurementsChanged(old.GetReportedJson(), u.GetReportedJson()) {
		return false
	}
	q.items[i].state = u
	return true
}

// onlyMeasurementsChanged reports whether the reported value next replaces
// prev without losing a step: equal apart from numbers ("" for no value:
// it may replace no value, never a value). Objects must have the same keys
// and are compared recursively; any other value must be equal.
func onlyMeasurementsChanged(prev, next string) bool {
	switch {
	case prev == "":
		return true
	case next == "":
		return false
	case len(prev) > maxMergePayload || len(next) > maxMergePayload:
		// Large payloads are not compared (the comparison runs under the
		// inbox lock); they are simply not merged.
		return false
	}
	var a, b any
	if json.Unmarshal([]byte(prev), &a) != nil || json.Unmarshal([]byte(next), &b) != nil {
		return false
	}
	return sameDiscrete(a, b)
}

// maxMergePayload is the largest reported JSON compared for merging.
const maxMergePayload = 4096

func isFlag(v float64) bool { return v == 0 || v == 1 }

func sameDiscrete(a, b any) bool {
	switch av := a.(type) {
	case float64:
		bv, ok := b.(float64)
		// 0 and 1 are often a discrete flag (alarm, tamper, contact as
		// number): a change between them is kept as its own step.
		return ok && (av == bv || !(isFlag(av) && isFlag(bv)))
	case map[string]any:
		bv, ok := b.(map[string]any)
		if !ok || len(av) != len(bv) {
			return false
		}
		for k, x := range av {
			y, ok := bv[k]
			if !ok || !sameDiscrete(x, y) {
				return false
			}
		}
		return true
	default:
		return reflect.DeepEqual(a, b)
	}
}

func (q *inbox) appendLocked(it inboxItem) {
	q.items = append(q.items, it)
	switch {
	case it.msg != nil:
		q.barriers++
		clear(q.last)
	case eventLike(it.state):
		// Nothing merges into an event report, and a later report of the
		// capability stays behind it.
		delete(q.last, it.state.GetExternalCapabilityId())
	default:
		q.last[it.state.GetExternalCapabilityId()] = len(q.items) - 1
	}
}

// take removes and returns everything waiting.
func (q *inbox) take() []inboxItem {
	q.mu.Lock()
	items := q.items
	q.items = nil
	clear(q.last)
	q.mu.Unlock()
	if len(items) > 0 {
		notify(q.space)
	}
	return items
}

// pushResult queues a result behind the non-state messages queued or being
// applied, if there are any (queued true); otherwise the caller delivers it
// at once. Checking and queueing is one step, so a result is never queued
// once nothing is ahead of it but state reports. ok false: stop1 or stop2
// ended the wait for room.
func (q *inbox) pushResult(m *pluginpb.PluginMessage, stop1, stop2 <-chan struct{}) (queued, ok bool) {
	for {
		q.mu.Lock()
		if q.barriers == 0 {
			q.mu.Unlock()
			return false, true
		}
		if len(q.items) < maxInbox {
			q.appendLocked(inboxItem{msg: m})
			q.mu.Unlock()
			notify(q.wake)
			return true, true
		}
		q.mu.Unlock()
		select {
		case <-q.space:
		case <-stop1:
			return false, false
		case <-stop2:
			return false, false
		}
	}
}

// done marks a non-state message taken from the inbox as applied.
func (q *inbox) done() {
	q.mu.Lock()
	q.barriers--
	q.mu.Unlock()
}

// eventLike reports whether a report may stand for an event occurrence
// (devices: an event capability's report with "event" and "seq"). Such
// reports are never coalesced. The check is textual and errs on the side of
// not coalescing.
func eventLike(u *pluginpb.StateUpdate) bool {
	r := u.GetReportedJson()
	return strings.Contains(r, `"seq"`) && strings.Contains(r, `"event"`)
}

// drainInbox applies everything waiting in q in order: runs of state
// reports in batches (one transaction each), other messages one by one.
func (h *Host) drainInbox(ctx context.Context, p *plugin, sess *session, q *inbox) {
	items := q.take()
	var batch []*pluginpb.StateUpdate
	flush := func() {
		if len(batch) > 0 {
			h.applyStates(ctx, p.man.ID, batch)
			batch = batch[:0]
		}
	}
	for _, it := range items {
		if it.state != nil {
			batch = append(batch, it.state)
			if len(batch) >= maxStateBatch {
				flush()
			}
			continue
		}
		flush()
		h.handle(ctx, p, sess, it.msg)
		q.done()
	}
	flush()
}
