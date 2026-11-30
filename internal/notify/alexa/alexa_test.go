package alexa

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"smarthome/internal/notify"
	"smarthome/internal/secrets"
	"smarthome/internal/store"
)

func TestLinkDeliverAndUnlinkOnRejectedCode(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	db.Exec(`INSERT INTO users(id, username, display_name, kind, created_at) VALUES ('anna','anna','Anna','person','2026-01-01T00:00:00Z')`)
	box, err := secrets.LoadOrCreate(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []map[string]string
	valid := "amzn1.ask.account.GOOD"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]string
		_ = json.NewDecoder(r.Body).Decode(&m)
		mu.Lock()
		got = append(got, m)
		mu.Unlock()
		if m["accessCode"] != valid {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()
	s := New(db, box)
	s.apiURL = srv.URL
	ctx := context.Background()

	if _, err := s.Link(ctx, "anna", "bad"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("rejected code stored: %v", err)
	}
	if at, _ := s.LinkedAt(ctx, "anna"); at != nil {
		t.Fatal("linked with a rejected code")
	}
	if _, err := s.Link(ctx, "anna", " "+valid+" "); err != nil {
		t.Fatal(err)
	}
	var sealed string
	db.QueryRow(`SELECT code_sealed FROM alexa_links`).Scan(&sealed)
	if strings.Contains(sealed, "GOOD") {
		t.Fatal("access code stored in the clear")
	}
	if err := s.Deliver(ctx, "anna", notify.Delivered{Title: "Wasser", Body: "im Keller"}); err != nil {
		t.Fatal(err)
	}
	if last := got[len(got)-1]; last["notification"] != "Wasser. im Keller" || last["accessCode"] != valid {
		t.Fatalf("delivered %+v", last)
	}
	// The skill no longer accepts the code: unlinked.
	valid = "changed"
	if err := s.Deliver(ctx, "anna", notify.Delivered{Title: "x"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("rejected delivery: %v", err)
	}
	if at, _ := s.LinkedAt(ctx, "anna"); at != nil {
		t.Fatal("still linked after rejection")
	}
}
