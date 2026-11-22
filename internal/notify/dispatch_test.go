package notify

import (
	"bytes"
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// pendingTimers counts the timers of the clock that are armed.
func (c *testClock) pendingTimers() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, t := range c.timers {
		if !t.stopped.Load() {
			n++
		}
	}
	return n
}

// blockingChannel hangs in Deliver until released (it ignores ctx, like a
// badly behaved channel).
type blockingChannel struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
	mu      sync.Mutex
	n       int
}

func newBlockingChannel() *blockingChannel {
	return &blockingChannel{entered: make(chan struct{}), release: make(chan struct{})}
}

func (b *blockingChannel) Name() string { return "blocking" }
func (b *blockingChannel) Deliver(context.Context, string, Delivered) error {
	b.once.Do(func() { close(b.entered) })
	<-b.release
	b.mu.Lock()
	b.n++
	b.mu.Unlock()
	return nil
}

func (f *fixture) otherNotifier(t *testing.T, queue int, ch Channel) *Notifier {
	t.Helper()
	n := New(Config{DB: f.db, Users: f.ident, Access: f.n.cfg.Access, Bus: f.bus, Clock: f.clock, DeliveryQueue: queue})
	n.RegisterChannel(ch)
	t.Cleanup(n.Close)
	return n
}

// TestArmRepeatKeepsTimerOfConcurrentSend pins the race of an Ack (which
// re-arms from the store) against a critical Send that commits meanwhile:
// the Send's entry is committed right after the Ack read "nothing pending".
// The read happens under the timer lock, so the Send arms afterwards from
// fresh state and the timer survives.
func TestArmRepeatKeepsTimerOfConcurrentSend(t *testing.T) {
	f := newFixture(t)
	anna := f.user(t, "anna")
	ctx := context.Background()
	f.send(t, Notification{Level: LevelCritical, Title: "A", Key: "a", Recipients: to(anna)})
	idA := f.list(t, anna)[0].ID

	sent := make(chan struct{})
	var fired atomic.Bool
	f.n.afterNextRepeat = func() {
		if fired.CompareAndSwap(false, true) { // not a Once: B's own arm calls the hook, too
			{
				go func() {
					defer close(sent)
					f.send(t, Notification{Level: LevelCritical, Title: "B", Key: "b", Recipients: to(anna)})
				}()
				// Wait until B is committed (its arm then waits for the lock).
				deadline := time.Now().Add(5 * time.Second)
				for len(f.list(t, anna)) < 2 && time.Now().Before(deadline) {
					time.Sleep(time.Millisecond)
				}
				// Give B's arm the chance to finish first: it can only if the
				// Ack's read is not under the timer lock (the old, racy order).
				select {
				case <-sent:
				case <-time.After(200 * time.Millisecond):
				}
			}
		}
	}
	if err := f.n.Ack(ctx, anna.ID, idA); err != nil {
		t.Fatal(err)
	}
	<-sent
	if f.clock.pendingTimers() != 1 {
		t.Fatalf("pending timers %d, want 1: B's repetition was lost", f.clock.pendingTimers())
	}
	f.clock.Advance(RepeatEvery)
	if f.ch.count() < 2 { // B delivered at once, repeated once
		t.Fatalf("B was not repeated: %d deliveries", f.ch.count())
	}
}

func TestSlowChannelDoesNotBlockSend(t *testing.T) {
	f := newFixture(t)
	anna := f.user(t, "anna")
	bc := newBlockingChannel()
	n := f.otherNotifier(t, 0, bc)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 3; i++ {
			if _, err := n.Send(context.Background(), Notification{Title: "x", Recipients: to(anna)}, "t"); err != nil {
				t.Error(err)
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Send blocked behind a slow channel")
	}
	<-bc.entered
	close(bc.release)
	n.disp.pending.Wait()
	bc.mu.Lock()
	defer bc.mu.Unlock()
	if bc.n != 3 {
		t.Fatalf("deliveries %d, want 3", bc.n)
	}
}

func TestDeliveryQueueOverflowIsLoggedAndSendSucceeds(t *testing.T) {
	var buf bytes.Buffer
	var bmu sync.Mutex
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(lockedWriter{&bmu, &buf}, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })

	f := newFixture(t)
	anna := f.user(t, "anna")
	bc := newBlockingChannel()
	n := f.otherNotifier(t, 2, bc)
	for i := 0; i < 6; i++ {
		if _, err := n.Send(context.Background(), Notification{Title: "x", Recipients: to(anna)}, "t"); err != nil {
			t.Fatalf("send %d: %v", i, err)
		}
		if i == 0 {
			<-bc.entered // the worker holds the first delivery
		}
	}
	if got := n.disp.dropped.Load(); got != 3 { // 1 running, 2 queued, 3 dropped
		t.Fatalf("dropped %d, want 3", got)
	}
	bmu.Lock()
	logged := bytes.Contains(buf.Bytes(), []byte("delivery queue full"))
	bmu.Unlock()
	if !logged {
		t.Fatal("overflow not logged")
	}
	es, _, _, _ := n.List(context.Background(), anna.ID, 50, "")
	if len(es) != 6 {
		t.Fatalf("center entries %d, want 6 (stored regardless)", len(es))
	}
	close(bc.release)
}

type lockedWriter struct {
	mu *sync.Mutex
	b  *bytes.Buffer
}

func (w lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}

func TestCloseIsBoundedWhileChannelHangs(t *testing.T) {
	old := dispatchCloseWait
	dispatchCloseWait = 100 * time.Millisecond
	t.Cleanup(func() { dispatchCloseWait = old })

	f := newFixture(t)
	anna := f.user(t, "anna")
	bc := newBlockingChannel()
	n := f.otherNotifier(t, 0, bc)
	if _, err := n.Send(context.Background(), Notification{Title: "x", Recipients: to(anna)}, "t"); err != nil {
		t.Fatal(err)
	}
	<-bc.entered
	start := time.Now()
	n.Close()
	if d := time.Since(start); d > time.Second {
		t.Fatalf("Close took %v", d)
	}
	close(bc.release) // let the goroutine end
}
