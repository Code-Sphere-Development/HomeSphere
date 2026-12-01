package ghrelease

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestParseRepo(t *testing.T) {
	for in, want := range map[string]string{
		"acme/tuya":                          "acme/tuya",
		"https://github.com/acme/tuya.git":   "acme/tuya",
		"github.com/acme/tuya/releases/tag/": "acme/tuya",
	} {
		if got, err := ParseRepo(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, in := range []string{"", "acme", "https://gitlab.com/a/b", "https://u@github.com/a/b", "a/..", "-x/y"} {
		if _, err := ParseRepo(in); !errors.Is(err, ErrInvalidRepo) {
			t.Errorf("%q accepted: %v", in, err)
		}
	}
}

func TestUpdateAvailable(t *testing.T) {
	for _, tc := range []struct {
		tag, v, lt, lv string
		want           bool
	}{
		{"v1", "1.0.0", "", "", false},
		{"v1", "1.0.0", "v1", "1.0.0", false},
		{"v1.0.0", "1.0.0", "v1.1.0", "1.1.0", true},
		{"v1.1.0", "1.1.0", "v1.0.0", "1.0.0", false},
		{"n1", "1.0.0", "n2", "", true},
	} {
		if got := UpdateAvailable(tc.tag, tc.v, tc.lt, tc.lv); got != tc.want {
			t.Errorf("%+v: %v", tc, got)
		}
	}
	if TagVersion("v1.2.3") != "1.2.3" || TagVersion("nightly") != "" {
		t.Error("TagVersion")
	}
}

func TestDownload(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			_, _ = w.Write([]byte("hello"))
		case "/redir":
			http.Redirect(w, r, "/ok", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &Client{HTTP: func() (*http.Client, error) { return srv.Client(), nil }, APIBase: srv.URL, AllowHTTP: true}
	ctx := context.Background()
	var buf bytes.Buffer
	n, sum, err := c.Download(ctx, srv.URL+"/redir", 5, 100, &buf)
	if err != nil || n != 5 || buf.String() != "hello" || len(sum) != 64 {
		t.Fatalf("download: %d %q %v", n, buf.String(), err)
	}
	if _, _, err := c.Download(ctx, srv.URL+"/ok", 6, 100, &bytes.Buffer{}); !errors.Is(err, ErrNoRelease) {
		t.Errorf("size mismatch: %v", err)
	}
	if _, _, err := c.Download(ctx, srv.URL+"/ok", 5, 3, &bytes.Buffer{}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("limit: %v", err)
	}
	if _, _, err := c.Download(ctx, srv.URL+"/none", 5, 3, &bytes.Buffer{}); !errors.Is(err, ErrNoRelease) {
		t.Errorf("404: %v", err)
	}
	if _, _, err := c.Download(ctx, srv.URL+"/ok", 0, 100, &bytes.Buffer{}); !errors.Is(err, ErrNoRelease) {
		t.Errorf("size 0 accepted: %v", err)
	}
	if _, _, err := c.Download(ctx, srv.URL+"/ok", -1, 100, &bytes.Buffer{}); !errors.Is(err, ErrNoRelease) {
		t.Errorf("negative size accepted: %v", err)
	}
	c.AllowHTTP = false
	if _, _, err := c.Download(ctx, srv.URL+"/ok", 5, 100, &bytes.Buffer{}); !errors.Is(err, ErrNoRelease) {
		t.Errorf("plain http accepted: %v", err)
	}
	if got := Truncate(strings.Repeat("ä", 400), MaxStoredError); len(got) > MaxStoredError+len("…") || !utf8.ValidString(got) {
		t.Errorf("truncate: %d", len(got))
	}
}

func TestHostPinning(t *testing.T) {
	for host, want := range map[string]bool{
		"github.com": true, "api.github.com": true, "objects.githubusercontent.com": true,
		"release-assets.githubusercontent.com": true, "githubusercontent.com": true, "GitHub.com": true,
		"evil.com": false, "github.com.evil.com": false, "notgithub.com": false, "evilgithubusercontent.com": false,
		"githubusercontent.com.evil.org": false, "": false,
	} {
		if HostOK(host) != want {
			t.Errorf("%q: %v", host, !want)
		}
	}
	c := &Client{HTTP: func() (*http.Client, error) { return nil, errors.New("no network in this test") }}
	// A first URL on another host is refused before any request.
	if _, _, err := c.Download(context.Background(), "https://evil.example/a.tar.gz", 5, 100, &bytes.Buffer{}); !errors.Is(err, ErrNoRelease) {
		t.Errorf("foreign host: %v", err)
	}
	// Redirects: GitHub's hosts pass, others and plain http do not.
	h := &http.Client{}
	c.HTTPSOnly(h)
	first, _ := http.NewRequest(http.MethodGet, "https://github.com/x", nil)
	for rawURL, ok := range map[string]bool{
		"https://objects.githubusercontent.com/y": true,
		"https://evil.example/y":                  false,
		"http://objects.githubusercontent.com/y":  false,
	} {
		u, _ := url.Parse(rawURL)
		if err := h.CheckRedirect(&http.Request{URL: u}, []*http.Request{first}); (err == nil) != ok {
			t.Errorf("redirect to %s: %v", rawURL, err)
		}
	}
}
