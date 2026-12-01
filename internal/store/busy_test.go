package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// holdWriteLock opens a second connection that holds BEGIN IMMEDIATE until
// the returned release is called.
func holdWriteLock(t *testing.T, path string) (release func()) {
	t.Helper()
	other, err := OpenWithBusyTimeout(path, 10*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := other.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(context.Background(), `BEGIN IMMEDIATE`); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	release = func() {
		once.Do(func() {
			_, _ = conn.ExecContext(context.Background(), `ROLLBACK`)
			conn.Close()
			other.Close()
		})
	}
	t.Cleanup(release)
	return release
}

func openBusyTest(t *testing.T) (*DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "busy.db")
	db, err := OpenWithBusyTimeout(path, 20*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db, path
}

func TestTxRetriesAfterBusyTimeout(t *testing.T) {
	db, path := openBusyTest(t)
	db.SetTxRetry(100, 10*time.Millisecond, 40*time.Millisecond)
	if _, err := db.Exec(`CREATE TABLE t (x INTEGER)`); err != nil {
		t.Fatal(err)
	}
	release := holdWriteLock(t, path)
	// The lock outlasts the busy timeout several times over.
	time.AfterFunc(300*time.Millisecond, release)

	err := db.Tx(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO t VALUES (1)`)
		return err
	})
	if err != nil {
		t.Fatalf("Tx after lock release: %v", err)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM t`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("rows = %d, %v; want 1", n, err)
	}
}

func TestTxGivesUpAfterAttempts(t *testing.T) {
	db, path := openBusyTest(t)
	db.SetTxRetry(3, time.Millisecond, 2*time.Millisecond)
	holdWriteLock(t, path)
	err := db.Tx(context.Background(), func(tx *sql.Tx) error { return nil })
	if !IsBusy(err) {
		t.Fatalf("err = %v, want SQLITE_BUSY after the attempts are used up", err)
	}
}

func TestTxRetryStopsOnContextCancel(t *testing.T) {
	db, path := openBusyTest(t)
	db.SetTxRetry(1000, 50*time.Millisecond, 50*time.Millisecond)
	holdWriteLock(t, path)
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := db.Tx(ctx, func(tx *sql.Tx) error { return nil }); err == nil {
		t.Fatal("Tx succeeded while the lock is held")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("Tx kept retrying for %v after ctx expired", d)
	}
}

func TestTxStopsRetryingAfterBudget(t *testing.T) {
	db, path := openBusyTest(t)
	db.SetTxRetry(100000, 10*time.Millisecond, 10*time.Millisecond)
	db.SetTxBudget(200 * time.Millisecond)
	holdWriteLock(t, path)
	start := time.Now()
	err := db.Tx(context.Background(), func(tx *sql.Tx) error { return nil })
	if !IsBusy(err) {
		t.Fatalf("err = %v, want SQLITE_BUSY once the budget is used up", err)
	}
	if d := time.Since(start); d < 200*time.Millisecond || d > 2*time.Second {
		t.Fatalf("Tx took %v, want about the 200 ms budget plus one attempt", d)
	}
}

func TestTxDoesNotRetryOtherErrors(t *testing.T) {
	db := openTest(t)
	runs := 0
	boom := errors.New("boom")
	err := db.Tx(context.Background(), func(tx *sql.Tx) error { runs++; return boom })
	if !errors.Is(err, boom) || runs != 1 {
		t.Fatalf("err = %v, runs = %d; want boom after one run", err, runs)
	}
}

func TestIsBusyIgnoresOtherErrors(t *testing.T) {
	if IsBusy(nil) || IsBusy(errors.New("database is locked")) {
		t.Fatal("only driver errors with a BUSY/LOCKED code count")
	}
}
