package notify

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// Channel deliveries run on one worker with a bounded queue, so a slow
// channel never holds up Send (an automation's notify step) or the
// repetition timer.

const (
	defaultDeliveryQueue = 256
	deliverTimeout       = 15 * time.Second
)

// dispatchCloseWait bounds how long close waits for a delivery in progress
// (a variable for tests).
var dispatchCloseWait = 2 * time.Second

// delivery is one message for a user's channels or (deviceID set) a group
// device's channels; channels restricts them (empty: all).
type delivery struct {
	userID, deviceID string
	channels         []string
	d                Delivered
}

type dispatcher struct {
	run func(ctx context.Context, d delivery)

	mu      sync.Mutex
	q       chan delivery
	ctx     context.Context
	cancel  context.CancelFunc
	done    chan struct{} // closed when the worker has ended
	started bool
	closed  bool
	size    int
	pending sync.WaitGroup // queued or running deliveries (tests wait on it)
	dropped atomic.Int64
}

func newDispatcher(size int, run func(context.Context, delivery)) *dispatcher {
	if size <= 0 {
		size = defaultDeliveryQueue
	}
	d := &dispatcher{run: run, size: size}
	d.reset()
	return d
}

func (d *dispatcher) reset() {
	d.q = make(chan delivery, d.size)
	d.ctx, d.cancel = context.WithCancel(context.Background())
	d.done = make(chan struct{})
	d.started, d.closed = false, false
}

// enqueue queues a delivery; on overflow (or after close) it is dropped and
// logged. It never blocks.
func (d *dispatcher) enqueue(j delivery) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		slog.Warn("notify: delivery dropped, notifier closed", "user", j.userID, "id", j.d.ID)
		return
	}
	if !d.started {
		d.started = true
		go d.work(d.ctx, d.q, d.done)
	}
	d.pending.Add(1)
	select {
	case d.q <- j:
	default:
		d.pending.Done()
		d.dropped.Add(1)
		slog.Warn("notify: delivery queue full, channel delivery dropped (center entry exists)", "user", j.userID, "id", j.d.ID)
	}
}

func (d *dispatcher) work(ctx context.Context, q chan delivery, done chan struct{}) {
	defer close(done)
	for {
		select {
		case <-ctx.Done():
			return
		case j := <-q:
			d.run(ctx, j)
			d.pending.Done()
		}
	}
}

// close stops the worker: deliveries still queued are dropped, one in
// progress gets its context cancelled; it waits at most dispatchCloseWait.
func (d *dispatcher) close() {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return
	}
	d.closed = true
	started, done := d.started, d.done
	d.cancel()
	d.mu.Unlock()
	if !started {
		return
	}
	select {
	case <-done:
	case <-time.After(dispatchCloseWait):
		slog.Warn("notify: a channel delivery did not end at close")
	}
}

// reopen allows deliveries again after close (Start after Close).
func (d *dispatcher) reopen() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		d.reset()
	}
}

// deliver hands one delivery to every channel, each within its timeout.
func (n *Notifier) deliver(ctx context.Context, j delivery) {
	allowed := func(name string) bool { return len(j.channels) == 0 || slices.Contains(j.channels, name) }
	n.chMu.RLock()
	chs := append([]Channel(nil), n.channels...)
	devChs := append([]DeviceChannel(nil), n.devChans...)
	n.chMu.RUnlock()
	if j.deviceID != "" {
		for _, c := range devChs {
			if !allowed(c.Name()) || !c.Supports(ctx, j.deviceID) {
				continue
			}
			cctx, cancel := context.WithTimeout(ctx, deliverTimeout)
			if err := c.DeliverDevice(cctx, j.deviceID, j.d); err != nil {
				slog.Warn("notify: device channel delivery failed", "channel", c.Name(), "device", j.deviceID, "err", err)
			}
			cancel()
		}
		return
	}
	for _, c := range chs {
		if !allowed(c.Name()) {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, deliverTimeout)
		if err := c.Deliver(cctx, j.userID, j.d); err != nil {
			slog.Warn("notify: channel delivery failed", "channel", c.Name(), "user", j.userID, "err", err)
		}
		cancel()
	}
}
