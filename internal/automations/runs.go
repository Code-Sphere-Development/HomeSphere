package automations

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/events"
)

// inboxBuffer is how many bus events a run buffers for its wait actions.
const inboxBuffer = 256

// ruleRT is a loaded event rule with its run queue. A reload replaces it by
// a new ruleRT; the old one is closed (its runs cancelled).
type ruleRT struct {
	e          *Engine
	a          Automation
	def        EventDefinition
	triggers   []compiledTrigger          // bus-driven
	external   []compiledTrigger          // time, sun, interval (TriggerSource)
	needsInbox bool                       // the rule has a wait action
	waitCaps   map[string]bool            // capabilities its waits watch
	waitHealth bool                       // a wait waits for a health event
	platform   bool                       // a trigger or wait is on platform health
	sinceKeys  map[string]map[string]bool // capability -> keys of "for at least" conditions

	dropped atomic.Uint64

	mu        sync.Mutex
	running   []*run
	queue     []TriggerInfo
	forTimers map[int]*forTimer    // pending for_seconds per trigger index
	healthFor map[string]*forTimer // pending for_seconds of health triggers, per problem (see healthKey)
	stops     []func()             // TriggerSource watches
	drops     *dropBatch           // occurrences dropped during the current run(s)
	closed    bool
}

// run is one execution of a rule.
type run struct {
	ctx       context.Context
	cancel    context.CancelFunc
	inbox     chan events.Event // nil if the rule has no wait action
	dropped   atomic.Uint64     // events lost because the inbox was full
	cancelled atomic.Bool       // by run mode restart or a reload
}

// triggerID is the ID of trigger idx of the rule's definition ("" if it has
// none or idx is out of range).
func (rt *ruleRT) triggerID(idx int) string {
	if idx < 0 || idx >= len(rt.def.Triggers) {
		return ""
	}
	return rt.def.Triggers[idx].ID
}

// armSources hands the time-based triggers to the trigger sources.
func (rt *ruleRT) armSources() {
	for _, t := range rt.external {
		for _, src := range rt.e.deps.TriggerSources {
			stop, ok := src.Arm(rt.a, t.idx, t.node, rt.fire)
			if !ok {
				continue
			}
			rt.mu.Lock()
			if rt.closed {
				rt.mu.Unlock()
				stop()
				return
			}
			rt.stops = append(rt.stops, stop)
			rt.mu.Unlock()
			break
		}
	}
}

// close stops the rule: timers and trigger sources end, queued occurrences
// are discarded and running runs are cancelled.
func (rt *ruleRT) close() {
	rt.mu.Lock()
	if rt.closed {
		rt.mu.Unlock()
		return
	}
	rt.closed = true
	for idx, ft := range rt.forTimers {
		ft.t.Stop()
		delete(rt.forTimers, idx)
	}
	for key, ft := range rt.healthFor {
		ft.t.Stop()
		delete(rt.healthFor, key)
	}
	stops := rt.stops
	rt.stops = nil
	rt.queue = nil
	drops := rt.drops
	rt.drops = nil
	running := append([]*run(nil), rt.running...)
	rt.mu.Unlock()
	rt.writeDrops(drops)
	for _, s := range stops {
		s()
	}
	for _, r := range running {
		r.cancelled.Store(true)
		r.cancel()
	}
}

// fire is one occurrence of a trigger: started, queued or dropped by the
// rule's run mode. Safe for concurrent use.
func (rt *ruleRT) fire(info TriggerInfo) {
	if info.At.IsZero() {
		info.At = rt.e.deps.Clock.Now()
	}
	info.ID = rt.triggerID(info.Index)
	rt.mu.Lock()
	if rt.closed {
		rt.mu.Unlock()
		return
	}
	limit := rt.a.QueueLimit
	if limit < 1 {
		limit = DefaultQueueLimit
	}
	var drop string
	switch rt.a.RunMode {
	case RunSingle:
		if len(rt.running) > 0 {
			drop = ReasonAlreadyRunning
		} else {
			rt.startLocked(info)
		}
	case RunRestart:
		for _, r := range rt.running {
			r.cancelled.Store(true)
			r.cancel()
		}
		rt.startLocked(info)
	case RunParallel:
		if len(rt.running) >= limit {
			drop = ReasonQueueFull
		} else {
			rt.startLocked(info)
		}
	default: // queued
		switch {
		case len(rt.running) == 0:
			rt.startLocked(info)
		case len(rt.queue) >= limit:
			drop = ReasonQueueFull
		default:
			rt.queue = append(rt.queue, info)
		}
	}
	if drop != "" {
		rt.dropLocked(info, drop)
	}
	rt.mu.Unlock()
}

// dropBatch collects the occurrences dropped while runs are going on; they
// are written as one trace (with the count) when a run finishes, not on
// the event loop.
type dropBatch struct {
	first  TriggerInfo
	reason string
	count  int
	last   time.Time
}

// dropLocked counts a trigger occurrence that did not lead to a run; rt.mu
// is held. Drops only happen while a run is going on, which flushes them.
func (rt *ruleRT) dropLocked(info TriggerInfo, reason string) {
	rt.dropped.Add(1)
	rt.e.runsDropped.Add(1)
	if rt.drops == nil {
		rt.drops = &dropBatch{first: info, reason: reason}
	}
	rt.drops.count++
	rt.drops.last = info.At
}

// writeDrops writes collected drops as one trace (nil: nothing).
func (rt *ruleRT) writeDrops(b *dropBatch) {
	if b == nil {
		return
	}
	fin := b.last
	steps := []Step{{Path: "run", Type: "dropped", Result: ResultDropped, Reason: b.reason, Value: b.count, At: b.last}}
	rt.e.record(Trace{AutomationID: rt.a.ID, StartedAt: b.first.At, FinishedAt: &fin, Trigger: mustJSON(b.first),
		Steps: mustJSON(steps), Result: ResultDropped, Error: b.reason})
}

// startLocked starts a run; rt.mu is held.
func (rt *ruleRT) startLocked(info TriggerInfo) {
	ctx, cancel := context.WithCancel(rt.e.baseCtx)
	r := &run{ctx: ctx, cancel: cancel}
	if rt.needsInbox {
		r.inbox = make(chan events.Event, inboxBuffer)
	}
	rt.running = append(rt.running, r)
	rt.e.runs.Add(1)
	rt.e.runsStarted.Add(1)
	go rt.execute(r, info)
}

func (rt *ruleRT) execute(r *run, info TriggerInfo) {
	defer rt.e.runs.Done()
	defer r.cancel()
	t := rt.e.runRule(r.ctx, rt.a, rt.def, info, r, false)
	rt.e.record(t)
	rt.writeDrops(rt.finish(r))
}

// finish removes r, takes the drops collected so far (under the same lock,
// so none counted while r ran can be missed) and starts the next queued
// occurrence. The caller writes the returned drops.
func (rt *ruleRT) finish(r *run) *dropBatch {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	b := rt.drops
	rt.drops = nil
	for i, x := range rt.running {
		if x == r {
			rt.running = append(rt.running[:i], rt.running[i+1:]...)
			break
		}
	}
	if rt.closed || len(rt.queue) == 0 || len(rt.running) > 0 {
		return b
	}
	next := rt.queue[0]
	rt.queue = rt.queue[1:]
	rt.startLocked(next)
	return b
}

// deliver buffers ev for the running runs' wait actions, if one of them
// waits for such an event.
func (rt *ruleRT) deliver(ev events.Event) {
	switch p := ev.Payload.(type) {
	case devices.StateEvent:
		if !rt.waitCaps[p.CapabilityID] {
			return
		}
	case devices.DeviceEvent:
		if !rt.waitCaps[p.CapabilityID] {
			return
		}
	default:
		if _, ok := healthOf(p); !ok || !rt.waitHealth {
			return
		}
	}
	rt.mu.Lock()
	running := append([]*run(nil), rt.running...)
	rt.mu.Unlock()
	for _, r := range running {
		if r.inbox == nil {
			continue
		}
		select {
		case r.inbox <- ev:
		default:
			r.dropped.Add(1)
		}
	}
}
