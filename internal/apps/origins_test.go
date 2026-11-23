package apps

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"testing"
)

func TestPlatformOrigin(t *testing.T) {
	e := newManagerEnv(t)
	req := func(host string) *http.Request {
		r := httptest.NewRequest("GET", "/", nil)
		r.Host = host
		return r
	}
	// Port mode always derives the origin from the request; platform_url is
	// for hostname apps only.
	e.platform = "https://Home.Example.org"
	if got := e.m.PlatformOrigin(req("home.local:8100")); got != "http://home.local:8080" {
		t.Fatalf("platform_url set: %q", got)
	}
	e.platform = ""
	for host, want := range map[string]string{
		"192.168.1.5:8100":  "http://192.168.1.5:8080",
		"Home.Local:8100":   "http://home.local:8080",
		"[fe80::1]:8100":    "http://[fe80::1]:8080",
		"home.local":        "http://home.local:8080",
		"evil@home:8100":    "",
		"home/x:8100":       "",
		"a b:8100":          "",
		"home.local:80x":    "",
		"":                  "",
		"home.local:8100\n": "",
	} {
		if got := e.m.PlatformOrigin(req(host)); got != want {
			t.Errorf("Host %q: %q, want %q", host, got, want)
		}
	}
	// The scheme follows IsHTTPS; a default port is left out.
	e.m.opts.IsHTTPS = func(*http.Request) bool { return true }
	e.m.MainPort = 443
	if got := e.m.PlatformOrigin(req("home.local:8100")); got != "https://home.local" {
		t.Fatalf("https: %q", got)
	}
}

func TestFrameOrigins(t *testing.T) {
	e := newManagerEnv(t)
	ctx := context.Background()
	e.createApp("Kuma") // port mode, e.port
	if _, err := e.st.Create(ctx, NewApp{Name: "Grafana", UpstreamURL: e.up.URL, Hostname: "grafana.example.org"}); err != nil {
		t.Fatal(err)
	}
	if err := e.m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.Host = "Home.Local:8080"
	got := e.m.FrameOrigins(r)
	want := []string{"http://home.local:" + strconv.Itoa(e.port), "https://grafana.example.org"}
	if !slices.Equal(got, want) {
		t.Fatalf("frame origins %q, want %q", got, want)
	}
	// Hostname apps follow the scheme of platform_url.
	e.platform = "http://home.example.org"
	if got := e.m.FrameOrigins(r); !slices.Contains(got, "http://grafana.example.org") {
		t.Fatalf("http platform: %q", got)
	}
	// An unusable Host yields no port origins (never echoed into the CSP).
	r.Host = "evil;script-src *"
	if got := e.m.FrameOrigins(r); !slices.Equal(got, []string{"http://grafana.example.org"}) {
		t.Fatalf("bad host: %q", got)
	}
}

func TestRequestOrigin(t *testing.T) {
	for _, tc := range []struct {
		host  string
		https bool
		want  string
	}{
		{"home.example.org", true, "https://home.example.org"},
		{"HOME.example.org:8080", false, "http://home.example.org:8080"},
		{"192.168.1.5:80", false, "http://192.168.1.5"},
		{"[::1]:8443", true, "https://[::1]:8443"},
		{"home.example.org; script-src *", false, ""},
		{"user@home.example.org", false, ""},
		{"home.example.org:99999", false, ""},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.Host = tc.host
		if got := RequestOrigin(r, tc.https); got != tc.want {
			t.Errorf("%q: %q, want %q", tc.host, got, tc.want)
		}
	}
}
