package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"smarthome/internal/automations"
	"smarthome/internal/geocode"
)

// fakeGeocoder answers Search with places or err and records the calls.
type fakeGeocoder struct {
	places []geocode.Place
	err    error
	query  string
	lang   string
}

func (f *fakeGeocoder) Search(_ context.Context, q, lang string) ([]geocode.Place, error) {
	f.query, f.lang = q, lang
	return f.places, f.err
}

func TestAdminGeocode(t *testing.T) {
	g := &fakeGeocoder{places: []geocode.Place{{DisplayName: "Musterstr. 1, Berlin", Lat: 52.5, Lon: 13.4}}}
	e := newEnv(t, func(d *Deps) { d.Geocoder = g })
	admin, _ := e.signedIn("admin", true)
	user, _ := e.signedIn("anna", false)
	const path = "/api/v1/admin/location/geocode"

	if r := user.do("POST", path, map[string]any{"query": "Berlin"}); r.status != http.StatusForbidden {
		t.Fatalf("user: %d", r.status)
	}
	anon := e.browser()
	if r := anon.do("POST", path, map[string]any{"query": "Berlin"}); r.status != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", r.status)
	}
	if g.query != "" {
		t.Fatal("search ran for a non-admin")
	}

	r := admin.do("POST", path, map[string]any{"query": "Musterstr. 1"}, "Accept-Language", "de")
	if r.status != http.StatusOK || g.query != "Musterstr. 1" || g.lang != "de" {
		t.Fatalf("search: %d %s (%q, %q)", r.status, r.raw, g.query, g.lang)
	}
	places, _ := r.body["places"].([]any)
	first, _ := places[0].(map[string]any)
	if len(places) != 1 || first["display_name"] != "Musterstr. 1, Berlin" || first["lat"] != 52.5 || first["lon"] != 13.4 {
		t.Fatalf("places: %s", r.raw)
	}
	g.places = nil // no hits: an empty list, not null
	if r := admin.do("POST", path, map[string]any{"query": "Nowhere"}); r.status != http.StatusOK || !strings.Contains(string(r.raw), `"places":[]`) {
		// the fake returns nil: the handler must still answer a list
		t.Fatalf("empty: %d %s", r.status, r.raw)
	}
	if r := admin.do("POST", path, map[string]any{"query": "x", "extra": 1}); r.status != http.StatusBadRequest {
		t.Fatalf("unknown field: %d", r.status)
	}
}

func TestAdminGeocodeErrors(t *testing.T) {
	g := &fakeGeocoder{}
	e := newEnv(t, func(d *Deps) { d.Geocoder = g })
	admin, _ := e.signedIn("admin", true)
	const path = "/api/v1/admin/location/geocode"
	for _, c := range []struct {
		err    error
		status int
		code   string
	}{
		{geocode.ErrQuery, http.StatusBadRequest, CodeInvalidInput},
		{geocode.ErrRateLimited, http.StatusTooManyRequests, CodeRateLimited},
		{fmt.Errorf("%w: HTTP 503", geocode.ErrUpstream), http.StatusBadGateway, CodeSourceUnreachable},
		{errors.New("boom"), http.StatusInternalServerError, CodeInternal},
	} {
		g.err = c.err
		r := admin.do("POST", path, map[string]any{"query": "Berlin"})
		if r.status != c.status || !strings.Contains(string(r.raw), `"code":"`+c.code+`"`) {
			t.Errorf("%v: %d %s", c.err, r.status, r.raw)
		}
	}
	// The detail (URL with the address, dial errors) stays in the log.
	g.err = fmt.Errorf("%w: Get \"http://10.0.0.1/search?q=Secret+Street\": dial tcp: refused", geocode.ErrUpstream)
	r := admin.do("POST", path, map[string]any{"query": "Berlin"})
	if !strings.Contains(string(r.raw), geocode.ErrUpstream.Error()) || strings.Contains(string(r.raw), "Secret") || strings.Contains(string(r.raw), "10.0.0.1") {
		t.Errorf("502 body: %s", r.raw)
	}
}

// With the real service against a fake Nominatim: the second search within
// a second is answered 429, an oversized answer 502.
func TestGeocodeThroughService(t *testing.T) {
	var body string
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) }))
	t.Cleanup(fake.Close)
	svc := &geocode.Service{Client: func() (*http.Client, error) { return fake.Client(), nil }, BaseURL: fake.URL, UserAgent: "HomeSphere/test"}
	e := newEnv(t, func(d *Deps) { d.Geocoder = svc })
	admin, _ := e.signedIn("admin", true)
	const path = "/api/v1/admin/location/geocode"
	body = `[{"display_name":"A","lat":"1","lon":"2"}]`
	if r := admin.do("POST", path, map[string]any{"query": "abc"}); r.status != http.StatusOK || !strings.Contains(string(r.raw), `"display_name":"A"`) {
		t.Fatalf("first: %d %s", r.status, r.raw)
	}
	r := admin.do("POST", path, map[string]any{"query": "abc"})
	if r.status != http.StatusTooManyRequests || r.header.Get("Retry-After") == "" {
		t.Fatalf("second: %d %s", r.status, r.raw)
	}
	if r := admin.do("POST", path, map[string]any{"query": "ab"}); r.status != http.StatusBadRequest {
		t.Fatalf("short query: %d", r.status)
	}
	if r := admin.do("POST", path, map[string]any{"query": strings.Repeat("x", 201)}); r.status != http.StatusBadRequest {
		t.Fatalf("long query: %d", r.status)
	}
}

func TestGeocodeUnavailableWithoutService(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	if r := admin.do("POST", "/api/v1/admin/location/geocode", map[string]any{"query": "Berlin"}); r.status != http.StatusNotFound {
		t.Fatalf("%d", r.status)
	}
}

// The address is saved together with the coordinates in one request, and
// audited like other settings.
func TestSaveAddressWithCoordinates(t *testing.T) {
	e := newEnv(t)
	automations.RegisterSettings(e.settings)
	admin, _ := e.signedIn("admin", true)
	r := admin.do("PATCH", "/api/v1/admin/settings", map[string]any{
		automations.SettingAddress: "Musterstr. 1, Berlin", automations.SettingLatitude: 52.5, automations.SettingLongitude: 13.4})
	if r.status != http.StatusOK {
		t.Fatalf("save: %d %s", r.status, r.raw)
	}
	got := admin.do("GET", "/api/v1/admin/settings", nil)
	s, _ := got.body["settings"].(map[string]any)
	if s[automations.SettingAddress] != "Musterstr. 1, Berlin" || s[automations.SettingLatitude] != 52.5 || s[automations.SettingLongitude] != 13.4 {
		t.Fatalf("settings: %s", got.raw)
	}
	if r := admin.do("PATCH", "/api/v1/admin/settings", map[string]any{automations.SettingAddress: strings.Repeat("x", 501)}); r.status != http.StatusBadRequest {
		t.Fatalf("long address: %d", r.status)
	}
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action LIKE '%settings%' AND details LIKE '%location.address%'`).Scan(&n); err != nil || n == 0 {
		t.Fatalf("audit: %d %v", n, err)
	}
}
