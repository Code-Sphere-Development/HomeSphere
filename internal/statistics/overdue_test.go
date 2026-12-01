package statistics

import (
	"context"
	"sync"
	"testing"
	"time"

	"smarthome/internal/store"
)

func TestFirstDelayOverdue(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.s.SetStartDelay(time.Minute)
	if d := f.s.firstDelay(ctx); d != time.Minute {
		t.Fatalf("no run recorded: %v, want the normal delay", d)
	}
	f.exec(t, `INSERT INTO statistics_run(id, last_run_at) VALUES (1, ?)`, store.FormatTime(f.now.Add(-5*time.Minute)))
	if d := f.s.firstDelay(ctx); d != time.Minute {
		t.Fatalf("recent run: %v, want the normal delay", d)
	}
	f.exec(t, `UPDATE statistics_run SET last_run_at = ?`, store.FormatTime(f.now.Add(-3*Interval)))
	if d := f.s.firstDelay(ctx); d != overdueStartDelay {
		t.Fatalf("long overdue: %v, want %v", d, overdueStartDelay)
	}
}

func TestRunRecordsItsTime(t *testing.T) {
	f := newFixture(t)
	f.s.SetStartDelay(0)
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Go(func() { f.s.Run(ctx) })
	t.Cleanup(func() { cancel(); wg.Wait() })
	deadline := time.Now().Add(5 * time.Second)
	for {
		var n int
		_ = f.db.QueryRow(`SELECT COUNT(*) FROM statistics_run`).Scan(&n)
		if n == 1 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("last run not recorded")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
