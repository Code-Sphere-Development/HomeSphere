package plugins

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// homeAt is a mutable LocationSource for tests.
type homeAt struct {
	mu  sync.Mutex
	loc HomeLocation
	set bool
}

func (h *homeAt) source() (HomeLocation, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.loc, h.set
}

func (h *homeAt) move(loc HomeLocation, set bool) {
	h.mu.Lock()
	h.loc, h.set = loc, set
	h.mu.Unlock()
}

// readLocationFile waits for <data>/<id>/location.json to hold want.
func waitLocationFile(t *testing.T, e *env, id, want string) {
	t.Helper()
	path := filepath.Join(e.host.cfg.DataDir, id, "location.json")
	var got string
	waitFor(t, "location.json = "+want, func() bool {
		b, err := os.ReadFile(path)
		got = string(b)
		return err == nil && got == want
	})
}

func readLocationFile(t *testing.T, e *env, id string) string {
	t.Helper()
	path := filepath.Join(e.host.cfg.DataDir, id, "location.json")
	var got string
	waitFor(t, "location.json", func() bool {
		b, err := os.ReadFile(path)
		got = string(b)
		return err == nil
	})
	return got
}

func TestWelcomeCarriesLocationOnlyForPluginsThatDeclareIt(t *testing.T) {
	e := newEnv(t,
		fakeSpec{id: "sun", builtin: true, env: []string{"FAKE_WRITE_LOCATION=1"}, extra: "needs: [location]\n"},
		fakeSpec{id: "plain", builtin: true, env: []string{"FAKE_WRITE_LOCATION=1"}},
		// needs: [mqtt] alone does not give the location either.
		fakeSpec{id: "mq", builtin: true, env: []string{"FAKE_WRITE_LOCATION=1"}, extra: "needs: [mqtt]\n"})
	home := &homeAt{loc: HomeLocation{Lat: 52.52, Lon: 13.405, TimeZone: "Europe/Berlin"}, set: true}
	e.host.UseLocation(home.source)
	e.start(t)
	for _, id := range []string{"sun", "plain", "mq"} {
		e.waitReady(t, id)
	}
	waitLocationFile(t, e, "sun", `{"lat":52.52,"lon":13.405,"tz":"Europe/Berlin"}`)
	for _, id := range []string{"plain", "mq"} {
		if got := readLocationFile(t, e, id); got != "none" {
			t.Errorf("plugin %s without needs: [location] got %s", id, got)
		}
	}
}

func TestWelcomeWithoutConfiguredLocation(t *testing.T) {
	for name, src := range map[string]LocationSource{
		"not set":   (&homeAt{}).source,
		"no source": nil,
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, fakeSpec{id: "sun", builtin: true, env: []string{"FAKE_WRITE_LOCATION=1"}, extra: "needs: [location]\n"})
			e.host.UseLocation(src)
			e.start(t)
			e.waitReady(t, "sun")
			if got := readLocationFile(t, e, "sun"); got != "none" {
				t.Fatalf("welcome location = %s, want none", got)
			}
		})
	}
}

func TestLocationChangePropagatesToDeclaringPluginsOnly(t *testing.T) {
	e := newEnv(t,
		fakeSpec{id: "sun", builtin: true, env: []string{"FAKE_WRITE_LOCATION=1"}, extra: "needs: [location]\n"},
		fakeSpec{id: "plain", builtin: true, env: []string{"FAKE_WRITE_LOCATION=1"}})
	home := &homeAt{}
	e.host.UseLocation(home.source)
	e.start(t)
	e.waitReady(t, "sun")
	e.waitReady(t, "plain")
	waitLocationFile(t, e, "sun", "none")

	home.move(HomeLocation{Lat: 69.6492, Lon: 18.9553, TimeZone: "Europe/Oslo"}, true)
	e.host.LocationChanged(t.Context())
	waitLocationFile(t, e, "sun", `{"lat":69.6492,"lon":18.9553,"tz":"Europe/Oslo"}`)

	// The location is removed again.
	home.move(HomeLocation{}, false)
	e.host.LocationChanged(t.Context())
	waitLocationFile(t, e, "sun", "none")

	// The plugin without the need was never told: its file still holds the
	// answer of the Welcome.
	if got := readLocationFile(t, e, "plain"); !strings.Contains(got, "none") {
		t.Errorf("plugin without the need saw a location: %s", got)
	}
}

func TestManifestNeedLocation(t *testing.T) {
	dir := t.TempDir()
	write := func(extra string) error {
		if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte("id: sun\nname: {de: Sonne, en: Sun}\nversion: 0.1.0\nprotocol: 1\nexecutable: plugin-sun\n"+extra), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "plugin-sun"), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		_, err := LoadManifest(dir)
		return err
	}
	if err := write("needs: [location]\n"); err != nil {
		t.Fatalf("needs: [location]: %v", err)
	}
	if err := write("needs: [mqtt, location]\n"); err != nil {
		t.Fatalf("needs: [mqtt, location]: %v", err)
	}
	for _, bad := range []string{"needs: [Location]\n", "needs: [location, gps]\n", "needs: [locations]\n"} {
		if err := write(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
