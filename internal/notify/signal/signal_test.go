package signal

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"smarthome/internal/notify"
	"smarthome/internal/store"
)

type sent struct {
	Message    string   `json:"message"`
	Number     string   `json:"number"`
	Recipients []string `json:"recipients"`
}

func setup(t *testing.T) (*Service, *[]sent, *httptest.Server) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"anna", "bert"} {
		if _, err := db.Exec(`INSERT INTO users(id, username, display_name, kind, created_at) VALUES (?,?,?,'person','2026-01-01T00:00:00Z')`, u, u, u); err != nil {
			t.Fatal(err)
		}
	}
	var mu sync.Mutex
	got := &[]sent{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v2/send" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var m sent
		_ = json.NewDecoder(r.Body).Decode(&m)
		mu.Lock()
		*got = append(*got, m)
		mu.Unlock()
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(srv.Close)
	return New(db), got, srv
}

func TestNumbers(t *testing.T) {
	for in, want := range map[string]string{"+49 170 1234567": "+491701234567", "0049-170-1234567": "+491701234567", "+1 (555) 123-4567": "+15551234567"} {
		if got, err := NormalizeNumber(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "0170 1234567", "+0123456789", "+49abc", "+1234"} {
		if _, err := NormalizeNumber(bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestLinkByCodeAndDeliver(t *testing.T) {
	s, got, srv := setup(t)
	ctx := context.Background()
	if _, err := s.StartLink(ctx, "anna", "+491701234567"); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("without service: %v", err)
	}
	if _, err := s.SetConfig(ctx, Config{APIURL: "ftp://x", Sender: "+491700000000"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad url: %v", err)
	}
	if _, err := s.SetConfig(ctx, Config{APIURL: srv.URL + "/", Sender: "+49 170 0000000"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartLink(ctx, "anna", "+49 170 1234567"); err != nil {
		t.Fatal(err)
	}
	if len(*got) != 1 || (*got)[0].Recipients[0] != "+491701234567" || (*got)[0].Number != "+491700000000" {
		t.Fatalf("code message: %+v", *got)
	}
	code := regexp.MustCompile(`\d{6}`).FindString((*got)[0].Message)
	// The code is bound to the user: bert cannot use it, a wrong one counts.
	if _, err := s.ConfirmLink(ctx, "bert", code); !errors.Is(err, ErrNoPending) {
		t.Fatalf("other user: %v", err)
	}
	if _, err := s.ConfirmLink(ctx, "anna", "000000x"); !errors.Is(err, ErrWrongCode) {
		t.Fatalf("wrong code: %v", err)
	}
	l, err := s.ConfirmLink(ctx, "anna", code)
	if err != nil || l.Number != "+491701234567" {
		t.Fatalf("confirm: %+v %v", l, err)
	}
	if err := s.Deliver(ctx, "anna", notify.Delivered{Level: notify.LevelCritical, Title: "Wasser", Body: "Keller", Repeat: 2}); err != nil {
		t.Fatal(err)
	}
	last := (*got)[len(*got)-1]
	if !strings.HasPrefix(last.Message, "🚨 Wasser\nKeller") || last.Recipients[0] != "+491701234567" {
		t.Fatalf("delivered %+v", last)
	}
	// Without a link nothing is sent.
	before := len(*got)
	if err := s.Deliver(ctx, "bert", notify.Delivered{Title: "x"}); err != nil || len(*got) != before {
		t.Fatalf("unlinked: %v", err)
	}
	if err := s.Unlink(ctx, "anna"); err != nil {
		t.Fatal(err)
	}
	if l, _ := s.GetLink(ctx, "anna"); l != nil {
		t.Fatal("still linked")
	}
}

func TestCodeExpiresAndLimitsAttempts(t *testing.T) {
	s, got, srv := setup(t)
	ctx := context.Background()
	s.SetConfig(ctx, Config{APIURL: srv.URL, Sender: "+491700000000"})
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	s.StartLink(ctx, "anna", "+491701234567")
	code := regexp.MustCompile(`\d{6}`).FindString((*got)[0].Message)
	for i := 0; i < maxAttempts; i++ {
		s.ConfirmLink(ctx, "anna", "wrong")
	}
	if _, err := s.ConfirmLink(ctx, "anna", code); !errors.Is(err, ErrNoPending) {
		t.Fatalf("after %d wrong attempts: %v", maxAttempts, err)
	}
	s.StartLink(ctx, "anna", "+491701234567")
	code = regexp.MustCompile(`\d{6}`).FindString((*got)[1].Message)
	now = now.Add(codeTTL + time.Second)
	if _, err := s.ConfirmLink(ctx, "anna", code); !errors.Is(err, ErrNoPending) {
		t.Fatalf("expired: %v", err)
	}
}
