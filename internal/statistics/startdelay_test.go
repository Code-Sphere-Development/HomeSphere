package statistics

import (
	"context"
	"sync"
	"testing"
	"time"
)

func countHours(f *fixture) int {
	var n int
	_ = f.db.QueryRow(`SELECT COUNT(*) FROM statistics_hourly`).Scan(&n)
	return n
}

func TestRunWaitsForStartDelay(t *testing.T) {
	f := newFixture(t)
	f.state(t, "temp", at(9, 0), "available", `{"value":20}`)
	f.s.SetStartDelay(300 * time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Go(func() { f.s.Run(ctx) })
	t.Cleanup(func() { cancel(); wg.Wait() })

	time.Sleep(100 * time.Millisecond)
	if n := countHours(f); n != 0 {
		t.Fatalf("compiled %d hours before the start delay was over", n)
	}
	deadline := time.Now().Add(5 * time.Second)
	for countHours(f) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("nothing compiled after the start delay")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRunStopsDuringStartDelay(t *testing.T) {
	f := newFixture(t)
	f.s.SetStartDelay(time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { f.s.Run(ctx); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return on cancel during the start delay")
	}
}
