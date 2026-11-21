package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/hashicorp/mdns"

	"smarthome/pkg/pluginsdk"
)

func pairStatus(h *handler) map[string]any { return h.status()["pairing"].(map[string]any) }

func startPairing(t *testing.T, h *handler, host string) {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"host": host})
	out, err := h.Action(context.Background(), "pair", raw)
	if err != nil {
		t.Fatal(err)
	}
	var st map[string]any
	_ = json.Unmarshal(out, &st)
	if st["state"] != pairPairing {
		t.Fatalf("pair answered %v, want it to start and return at once", st)
	}
}

func TestPairWaitsForLinkButton(t *testing.T) {
	fb := newFakeBridge(t, fakeBridgeID)
	fb.linkPending = 2 // error 101 twice, then the key
	h, s, dir := startPlugin(t, fb, nil)
	if st := h.status(); st["paired"] != false || st["connected"] != false {
		t.Fatalf("status before pairing = %v", st)
	}
	startPairing(t, h, fb.host())
	waitFor(t, "paired", func() bool { return pairStatus(h)["state"] == pairPaired })
	fb.mu.Lock()
	posts := fb.posts
	fb.mu.Unlock()
	if posts != 3 {
		t.Errorf("%d POST /api, want 3 (101, 101, key)", posts)
	}
	st := h.status()
	if st["paired"] != true || st["bridge_id"] != fakeBridgeID || st["host"] != fb.host() {
		t.Errorf("status = %v", st)
	}
	// the key is stored, the bridge ID learnt over TLS is pinned, the plugin connects with them
	c, err := loadCredentials(dir)
	if err != nil || c == nil || *c != (credentials{BridgeID: fakeBridgeID, Host: fb.host(), AppKey: fakeKey}) {
		t.Fatalf("stored = %+v %v", c, err)
	}
	fi, err := os.Stat(filepath.Join(dir, "hue.json"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("hue.json: %v %v", fi, err)
	}
	if m, _ := filepath.Glob(filepath.Join(dir, "*.tmp-*")); len(m) != 0 {
		t.Errorf("temporary files left: %v", m)
	}
	waitState(t, s, "d-lamp.light", func(r stateRec) bool { return r.Avail == pluginsdk.Available })
	waitFor(t, "connected", func() bool { return h.status()["connected"] == true })
}

func TestPairTimeout(t *testing.T) {
	fb := newFakeBridge(t, fakeBridgeID)
	fb.linkNever = true
	h, _, dir := startPlugin(t, fb, nil)
	h.pairTimeout = 150 * time.Millisecond
	startPairing(t, h, fb.host())
	waitFor(t, "failure", func() bool { return pairStatus(h)["state"] == pairFailed })
	if st := pairStatus(h); st["error"] != "link_button_not_pressed" {
		t.Errorf("pairing = %v", st)
	}
	if _, err := os.Stat(filepath.Join(dir, "hue.json")); !os.IsNotExist(err) {
		t.Errorf("hue.json exists after a failed pairing: %v", err)
	}
	// a new attempt is possible afterwards
	fb.mu.Lock()
	fb.linkNever = false
	fb.mu.Unlock()
	startPairing(t, h, fb.host())
	waitFor(t, "paired", func() bool { return pairStatus(h)["state"] == pairPaired })
}

func TestPairErrors(t *testing.T) {
	// the certificate says another ID than /api/0/config: not trusted
	fb := newFakeBridge(t, "ffeeddccbbaa9988")
	h, _, _ := startPlugin(t, fb, nil)
	startPairing(t, h, fb.host())
	waitFor(t, "failure", func() bool { return pairStatus(h)["state"] == pairFailed })
	if st := pairStatus(h); st["error"] != "certificate_mismatch" {
		t.Errorf("pairing = %v", st)
	}
	// nothing listens
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := l.Addr().String()
	l.Close()
	startPairing(t, h, addr)
	waitFor(t, "failure", func() bool { return pairStatus(h)["state"] == pairFailed })
	if st := pairStatus(h); st["error"] != "bridge_unreachable" {
		t.Errorf("pairing = %v", st)
	}
	for _, bad := range []string{`{"host":"http://1.2.3.4"}`, `{"host":"a/b"}`, `{}`, `{"host":"x y"}`} {
		if _, err := h.Action(context.Background(), "pair", json.RawMessage(bad)); err == nil {
			t.Errorf("pair %s accepted", bad)
		}
	}
}

func TestUnpair(t *testing.T) {
	fb := newFakeBridge(t, fakeBridgeID)
	h, s, dir := startPlugin(t, fb, pairedCreds(fb))
	waitFor(t, "connected", func() bool { return h.status()["connected"] == true })
	devices := s.deviceCount()
	if _, err := h.Action(context.Background(), "unpair", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "hue.json")); !os.IsNotExist(err) {
		t.Errorf("hue.json: %v", err)
	}
	s.mu.Lock()
	removed := len(s.removed)
	s.mu.Unlock()
	if removed != devices || h.status()["paired"] != false || h.status()["connected"] != false {
		t.Errorf("removed %d of %d devices, status %v", removed, devices, h.status())
	}
	if err := h.Command(context.Background(), "d-lamp.light", "turn_on", nil); err == nil {
		t.Error("command after unpair")
	}
}

func TestCredentialsFile(t *testing.T) {
	dir := t.TempDir()
	if c, err := loadCredentials(dir); c != nil || err != nil {
		t.Errorf("no file: %v %v", c, err)
	}
	if err := saveCredentials(dir, credentials{BridgeID: "AB", Host: "h", AppKey: "k"}); err != nil {
		t.Fatal(err)
	}
	c, err := loadCredentials(dir)
	if err != nil || c.BridgeID != "ab" {
		t.Errorf("loaded %+v %v (the ID is stored lowercase)", c, err)
	}
	for _, bad := range []string{"{", `{"bridge_id":"a"}`} {
		_ = os.WriteFile(filepath.Join(dir, "hue.json"), []byte(bad), 0o600)
		if c, err := loadCredentials(dir); c != nil || err == nil {
			t.Errorf("%q accepted: %v", bad, c)
		}
	}
}

func TestDiscoverSorted(t *testing.T) {
	h := &handler{browse: func(context.Context) ([]discovered, error) {
		return []discovered{{"b2", "192.168.1.20"}, {"a1", "192.168.1.3"}, {"b2", "192.168.1.20"}, {"c3", "10.0.0.9"}}, nil
	}}
	out, err := h.Action(context.Background(), "discover", nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []discovered
	_ = json.Unmarshal(out, &got)
	want := []discovered{{"c3", "10.0.0.9"}, {"a1", "192.168.1.3"}, {"b2", "192.168.1.20"}}
	if !reflect.DeepEqual(got, want) { // sorted by host (numerically), duplicates dropped
		t.Errorf("discover = %v, want %v", got, want)
	}
	h.browse = func(context.Context) ([]discovered, error) { return nil, nil }
	out, _ = h.Action(context.Background(), "discover", nil)
	if string(out) != "[]" {
		t.Errorf("empty discovery = %s", out)
	}
	h.browse = func(context.Context) ([]discovered, error) { return nil, errors.New("no multicast") }
	if _, err := h.Action(context.Background(), "discover", nil); err == nil {
		t.Error("a failed search is not an error")
	}
}

func TestEntryToDiscovered(t *testing.T) {
	d, ok := entryToDiscovered(&mdns.ServiceEntry{AddrV4: net.ParseIP("192.168.1.5"), InfoFields: []string{"modelid=BSB002", "bridgeid=001788FFFE123456"}})
	if !ok || d != (discovered{ID: "001788fffe123456", Host: "192.168.1.5"}) {
		t.Errorf("entry = %+v %v", d, ok)
	}
	if _, ok := entryToDiscovered(&mdns.ServiceEntry{}); ok {
		t.Error("an entry without address")
	}
}

// TestBridgeMovedIsFound: when the bridge cannot be reached, mDNS tells the
// new address; a configured bridge_host is left alone.
func TestBridgeMovedIsFound(t *testing.T) {
	fb := newFakeBridge(t, fakeBridgeID)
	h, _, dir := startPlugin(t, fb, nil)
	_ = saveCredentials(dir, credentials{BridgeID: fakeBridgeID, Host: "192.0.2.1", AppKey: fakeKey})
	h.creds = &credentials{BridgeID: fakeBridgeID, Host: "192.0.2.1", AppKey: fakeKey}
	h.browse = func(context.Context) ([]discovered, error) {
		return []discovered{{"001788fffe999999", "10.9.9.9"}, {fakeBridgeID, "192.0.2.77"}}, nil
	}
	netErr := &net.OpError{Op: "dial", Err: errors.New("no route")}
	h.cfg.BridgeHost = "192.0.2.5"
	h.onConnectFailed(context.Background(), fakeBridgeID, netErr)
	if h.creds.Host != "192.0.2.1" {
		t.Errorf("configured bridge_host: host changed to %s", h.creds.Host)
	}
	h.cfg.BridgeHost = ""
	h.onConnectFailed(context.Background(), fakeBridgeID, errPin) // pin errors are never "moved"
	if h.creds.Host != "192.0.2.1" {
		t.Errorf("pin error: host changed to %s", h.creds.Host)
	}
	h.onConnectFailed(context.Background(), fakeBridgeID, netErr)
	c, _ := loadCredentials(dir)
	if h.creds.Host != "192.0.2.77" || c.Host != "192.0.2.77" {
		t.Errorf("host = %s, stored %v", h.creds.Host, c)
	}
}

func TestConfigAndHost(t *testing.T) {
	for in, ok := range map[string]bool{`{}`: true, ``: true, `{"bridge_host":"192.168.1.2"}`: true, `{"bridge_host":"hue.lan:443"}`: true,
		`{"bridge_host":"[fe80::1]:443"}`: true, `{"bridge_host":"https://x"}`: false, `{"bridge_host":"a b"}`: false, `[1]`: false} {
		if _, err := parseConfig(json.RawMessage(in)); (err == nil) != ok {
			t.Errorf("config %q: %v", in, err)
		}
	}
	// bridge_host overrides the stored host
	h := &handler{cfg: config{BridgeHost: "10.0.0.2"}}
	if got := h.hostFor(credentials{Host: "10.0.0.1"}); got != "10.0.0.2" {
		t.Errorf("hostFor = %s", got)
	}
}
