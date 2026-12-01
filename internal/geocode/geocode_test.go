package geocode

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeNominatim answers /search with body (status code, if set) and
// records the requests.
type fakeNominatim struct {
	srv    *httptest.Server
	mu     sync.Mutex
	status int
	body   string
	reqs   []*http.Request
}

func newFake(t *testing.T, body string) *fakeNominatim {
	f := &fakeNominatim{status: 200, body: body}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.reqs = append(f.reqs, r)
		w.WriteHeader(f.status)
		_, _ = w.Write([]byte(f.body))
	}))
	t.Cleanup(f.srv.Close)
	return f
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func service(f *fakeNominatim) (*Service, *clock) {
	c := &clock{t: time.Unix(1000, 0)}
	return &Service{
		Client:    func() (*http.Client, error) { return f.srv.Client(), nil },
		BaseURL:   f.srv.URL,
		UserAgent: "HomeSphere/9.9.9",
		Now:       c.now,
	}, c
}

func TestSearchRequestAndResult(t *testing.T) {
	f := newFake(t, `[{"display_name":"Musterstr. 1, Berlin","lat":"52.5","lon":"13.4"},
		{"display_name":"bad lat","lat":"99","lon":"1"},{"display_name":"","lat":"1","lon":"1"},{"display_name":"x","lat":"a","lon":"1"}]`)
	s, _ := service(f)
	got, err := s.Search(context.Background(), "  Musterstr. 1 Berlin ", "de-DE,de;q=0.9")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != (Place{DisplayName: "Musterstr. 1, Berlin", Lat: 52.5, Lon: 13.4}) {
		t.Fatalf("places: %+v", got)
	}
	r := f.reqs[0]
	q := r.URL.Query()
	if r.URL.Path != "/search" || q.Get("format") != "jsonv2" || q.Get("addressdetails") != "0" || q.Get("limit") != "5" || q.Get("q") != "Musterstr. 1 Berlin" {
		t.Errorf("request: %s", r.URL)
	}
	if r.Header.Get("User-Agent") != "HomeSphere/9.9.9" || r.Header.Get("Accept-Language") != "de-DE,de;q=0.9" {
		t.Errorf("headers: %v", r.Header)
	}
}

func TestSearchOddLanguageFallsBack(t *testing.T) {
	f := newFake(t, `[]`)
	s, _ := service(f)
	got, err := s.Search(context.Background(), "Berlin", "de\r\nX-Evil: 1")
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("%v %v", got, err)
	}
	if h := f.reqs[0].Header.Get("Accept-Language"); h != "en" {
		t.Errorf("language %q", h)
	}
}

func TestSearchQueryLength(t *testing.T) {
	f := newFake(t, `[]`)
	s, c := service(f)
	for _, q := range []string{"", "ab", "  ab  ", strings.Repeat("x", MaxQuery+1)} {
		if _, err := s.Search(context.Background(), q, ""); !errors.Is(err, ErrQuery) {
			t.Errorf("%q: %v", q, err)
		}
	}
	// Refused queries neither reach Nominatim nor use up the rate limit.
	if len(f.reqs) != 0 {
		t.Fatal("request sent")
	}
	for _, q := range []string{"abc", strings.Repeat("ä", MaxQuery)} {
		c.t = c.t.Add(time.Second)
		if _, err := s.Search(context.Background(), q, ""); err != nil {
			t.Errorf("%d chars: %v", len(q), err)
		}
	}
}

func TestSearchRateLimit(t *testing.T) {
	f := newFake(t, `[]`)
	s, c := service(f)
	if _, err := s.Search(context.Background(), "Berlin", ""); err != nil {
		t.Fatal(err)
	}
	c.t = c.t.Add(999 * time.Millisecond)
	if _, err := s.Search(context.Background(), "Berlin", ""); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("too fast: %v", err)
	}
	c.t = c.t.Add(time.Millisecond)
	if _, err := s.Search(context.Background(), "Berlin", ""); err != nil {
		t.Fatalf("after a second: %v", err)
	}
	if len(f.reqs) != 2 {
		t.Fatalf("requests: %d", len(f.reqs))
	}
}

func TestSearchUpstreamErrors(t *testing.T) {
	f := newFake(t, `oops`)
	s, c := service(f)
	next := func() { c.t = c.t.Add(time.Second) }
	f.status = 500
	if _, err := s.Search(context.Background(), "Berlin", ""); !errors.Is(err, ErrUpstream) || !strings.Contains(err.Error(), "500") {
		t.Errorf("500: %v", err)
	}
	next()
	f.status, f.body = 200, `not json`
	if _, err := s.Search(context.Background(), "Berlin", ""); !errors.Is(err, ErrUpstream) {
		t.Errorf("bad json: %v", err)
	}
	next()
	f.body = `[` + strings.Repeat(" ", MaxResponse) + `]`
	if _, err := s.Search(context.Background(), "Berlin", ""); !errors.Is(err, ErrUpstream) || !strings.Contains(err.Error(), "too large") {
		t.Errorf("too large: %v", err)
	}
	next()
	f.srv.Close()
	if _, err := s.Search(context.Background(), "Berlin", ""); !errors.Is(err, ErrUpstream) {
		t.Errorf("unreachable: %v", err)
	}
	next()
	s.Client = func() (*http.Client, error) { return nil, errors.New("blocked") }
	if _, err := s.Search(context.Background(), "Berlin", ""); !errors.Is(err, ErrUpstream) {
		t.Errorf("client: %v", err)
	}
}

func TestSearchAtMostFiveHits(t *testing.T) {
	body := "["
	for i := 0; i < 8; i++ {
		if i > 0 {
			body += ","
		}
		body += `{"display_name":"p","lat":"1","lon":"2"}`
	}
	f := newFake(t, body+"]")
	s, _ := service(f)
	got, err := s.Search(context.Background(), "Berlin", "")
	if err != nil || len(got) != 5 {
		t.Fatalf("%d %v", len(got), err)
	}
}

func TestSearchDropsNonFiniteAndOutOfRange(t *testing.T) {
	f := newFake(t, `[{"display_name":"a","lat":"NaN","lon":"1"},{"display_name":"b","lat":"1","lon":"Inf"},
		{"display_name":"c","lat":"-Inf","lon":"1"},{"display_name":"d","lat":"1","lon":"181"},{"display_name":"ok","lat":"-90","lon":"180"}]`)
	s, _ := service(f)
	got, err := s.Search(context.Background(), "Berlin", "")
	if err != nil || len(got) != 1 || got[0].DisplayName != "ok" {
		t.Fatalf("%+v %v", got, err)
	}
}
