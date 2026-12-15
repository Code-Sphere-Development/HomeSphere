package helpers

import (
	"context"
	"testing"
	"time"

	"smarthome/internal/store"
)

// A cold start with a busy database does not fail: Start repeats its reports
// until the lock is gone.
func TestStartRetriesWhileDatabaseIsBusy(t *testing.T) {
	f := newFixture(t)
	if _, err := f.svc.CreateMode(context.Background(), "Nacht", KindSwitch, nil, true); err != nil {
		t.Fatal(err)
	}
	f.svc.Close()

	var path string
	if err := f.db.QueryRow(`SELECT file FROM pragma_database_list WHERE name = 'main'`).Scan(&path); err != nil {
		t.Fatal(err)
	}
	other, err := store.OpenWithBusyTimeout(path, 10*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	conn, err := other.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(context.Background(), `BEGIN IMMEDIATE`); err != nil {
		t.Fatal(err)
	}
	f.db.SetTxRetry(1, time.Millisecond, time.Millisecond) // the first BUSY reaches Start

	time.AfterFunc(400*time.Millisecond, func() {
		_, _ = conn.ExecContext(context.Background(), `ROLLBACK`)
	})
	svc := f.newService()
	t.Cleanup(svc.Close)
	if err := svc.Start(context.Background()); err != nil {
		t.Fatalf("Start with a busy database: %v", err)
	}
}
