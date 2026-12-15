package store

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSynchronousNormalOnEveryConnection(t *testing.T) {
	db, _ := openBusyTest(t)
	// Two connections held at once, so a second, fresh one is opened.
	ctx := context.Background()
	c1, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c1.Close()
	c2, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	for i, c := range []*sql.Conn{c1, c2} {
		var v int
		if err := c.QueryRowContext(ctx, `PRAGMA synchronous`).Scan(&v); err != nil {
			t.Fatal(err)
		}
		if v != 1 { // 0 OFF, 1 NORMAL, 2 FULL
			t.Fatalf("connection %d: synchronous = %d, want 1 (NORMAL)", i, v)
		}
	}
}

// Writers never overlap inside the process: at most one runs in fn / Exec.
func TestWriteLockSerializesWriters(t *testing.T) {
	db, _ := openBusyTest(t)
	if _, err := db.Exec(`CREATE TABLE t (x INTEGER)`); err != nil {
		t.Fatal(err)
	}
	var running, maxRunning atomic.Int32
	enter := func() {
		n := running.Add(1)
		for {
			m := maxRunning.Load()
			if n <= m || maxRunning.CompareAndSwap(m, n) {
				break
			}
		}
		time.Sleep(time.Millisecond)
		running.Add(-1)
	}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var err error
			if i%2 == 0 {
				err = db.Tx(context.Background(), func(tx *sql.Tx) error {
					enter()
					_, err := tx.Exec(`INSERT INTO t VALUES (1)`)
					return err
				})
			} else {
				_, err = db.ExecContext(context.Background(), `INSERT INTO t VALUES (2)`)
			}
			if err != nil {
				t.Errorf("writer %d: %v", i, err)
			}
		}()
	}
	wg.Wait()
	if maxRunning.Load() != 1 {
		t.Fatalf("max concurrent Tx callbacks = %d, want 1", maxRunning.Load())
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM t`).Scan(&n); err != nil || n != 20 {
		t.Fatalf("rows = %d, %v; want 20", n, err)
	}
}

func TestWriteLockWaitIsCancellable(t *testing.T) {
	db, _ := openBusyTest(t)
	hold := make(chan struct{})
	started := make(chan struct{})
	go func() {
		_ = db.Tx(context.Background(), func(*sql.Tx) error {
			close(started)
			<-hold
			return nil
		})
	}()
	<-started
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err := db.Tx(ctx, func(*sql.Tx) error { t.Error("fn ran without the lock"); return nil })
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want deadline exceeded", err)
	}
	_, err = db.ExecContext(ctx, `SELECT 1`)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Exec err = %v, want deadline exceeded", err)
	}
	close(hold)
}

func TestWriteLockReleasedAfterPanicAndError(t *testing.T) {
	db, _ := openBusyTest(t)
	func() {
		defer func() { _ = recover() }()
		_ = db.Tx(context.Background(), func(*sql.Tx) error { panic("boom") })
	}()
	_ = db.Tx(context.Background(), func(*sql.Tx) error { return errors.New("fail") })
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := db.Tx(ctx, func(*sql.Tx) error { return nil }); err != nil {
		t.Fatalf("Tx after panic and error: %v", err)
	}
}

// The lock is not held while Tx waits for its retry backoff.
func TestWriteLockFreeDuringBackoff(t *testing.T) {
	db, path := openBusyTest(t)
	db.SetTxRetry(100, 200*time.Millisecond, 200*time.Millisecond)
	if _, err := db.Exec(`CREATE TABLE t (x INTEGER)`); err != nil {
		t.Fatal(err)
	}
	release := holdWriteLock(t, path)
	done := make(chan error, 1)
	go func() {
		done <- db.Tx(context.Background(), func(tx *sql.Tx) error { return nil })
	}()
	time.Sleep(150 * time.Millisecond) // first attempt failed, now backing off
	release()
	// A second writer gets through without waiting for the first one's backoff.
	start := time.Now()
	if _, err := db.ExecContext(context.Background(), `INSERT INTO t VALUES (1)`); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 150*time.Millisecond {
		t.Fatalf("Exec waited %v; the lock was held during backoff", d)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestRetryBusy(t *testing.T) {
	db, path := openBusyTest(t)
	db.SetTxRetry(1, time.Millisecond, time.Millisecond)
	release := holdWriteLock(t, path)
	tries := 0
	err := RetryBusy(context.Background(), 300*time.Millisecond, func(ctx context.Context) error {
		tries++
		return db.Tx(ctx, func(*sql.Tx) error { return nil })
	})
	if !IsBusy(err) || tries < 2 {
		t.Fatalf("err = %v after %d tries, want SQLITE_BUSY after several tries", err, tries)
	}

	other := errors.New("other")
	tries = 0
	err = RetryBusy(context.Background(), time.Second, func(context.Context) error { tries++; return other })
	if err != other || tries != 1 {
		t.Fatalf("non-busy error: err = %v, tries = %d; want no retry", err, tries)
	}

	// Succeeds once the lock is gone.
	time.AfterFunc(250*time.Millisecond, release)
	tries = 0
	err = RetryBusy(context.Background(), 10*time.Second, func(ctx context.Context) error {
		tries++
		return db.Tx(ctx, func(*sql.Tx) error { return nil })
	})
	if err != nil || tries < 2 {
		t.Fatalf("err = %v after %d tries, want success on a later try", err, tries)
	}
}
