package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

// ---- fake Home Assistant ---------------------------------------------------

// fakeHA speaks the Home Assistant WebSocket API on /api/websocket and
// serves camera snapshots on /api/camera_proxy/.
type fakeHA struct {
	t     *testing.T
	srv   *httptest.Server
	token string

	mu        sync.Mutex
	results   map[string]json.RawMessage // command type -> result
	down      bool                       // refuse connections
	conns     map[*serverConn]bool
	auths     int // successful authentications
	authFails int
	calls     []map[string]any  // call_service messages
	callError string            // non-empty: call_service fails with this message
	failures  map[string]string // command type -> error code it fails with
	authTimes []time.Time       // of successful authentications
	snapshot  http.HandlerFunc
	requests  map[string]map[string]any // command type -> last message of the generic commands
	cmdTypes  []string                  // every generic command type received, in order

	autoConfigs  map[string]json.RawMessage // automation id -> configuration (config/automation/config)
	autoEntities map[string]string          // automation entity -> id (automation/config)
	autoByEntity bool                       // only automation/config (by entity) works; configs are wrapped
}

type serverConn struct {
	ws   *websocket.Conn
	mu   sync.Mutex
	subs map[string]int64 // event type -> subscription id
}

func newFakeHA(t *testing.T) *fakeHA {
	t.Helper()
	f := &fakeHA{t: t, token: "test-token", results: map[string]json.RawMessage{}, conns: map[*serverConn]bool{}}
	for typ, file := range map[string]string{
		"config/area_registry/list":   "area_registry.json",
		"config/device_registry/list": "device_registry.json",
		"config/entity_registry/list": "entity_registry.json",
		"get_states":                  "states.json",
	} {
		b, err := os.ReadFile(filepath.Join("testdata", file))
		if err != nil {
			t.Fatal(err)
		}
		f.results[typ] = b
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/websocket", f.serveWS)
	mux.HandleFunc("/api/camera_proxy/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		h := f.snapshot
		f.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer "+f.token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if h == nil {
			http.NotFound(w, r)
			return
		}
		h(w, r)
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(func() {
		f.dropAll()
		f.srv.Close()
	})
	return f
}

func (f *fakeHA) url() string { return f.srv.URL }

func (f *fakeHA) setResult(typ string, v any) {
	f.t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		f.t.Fatal(err)
	}
	f.mu.Lock()
	f.results[typ] = b
	f.mu.Unlock()
}

func (f *fakeHA) setDown(down bool) {
	f.mu.Lock()
	f.down = down
	f.mu.Unlock()
}

func (f *fakeHA) dropAll() {
	f.mu.Lock()
	conns := f.conns
	f.conns = map[*serverConn]bool{}
	f.mu.Unlock()
	for c := range conns {
		_ = c.ws.CloseNow()
	}
}

func (f *fakeHA) counts() (auths, fails int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.auths, f.authFails
}

func (f *fakeHA) serviceCalls() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.calls...)
}

func (f *fakeHA) write(c *serverConn, v any) {
	b, _ := json.Marshal(v)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = c.ws.Write(ctx, websocket.MessageText, b)
}

func (f *fakeHA) serveWS(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	down := f.down
	f.mu.Unlock()
	if down {
		http.Error(w, "down", http.StatusBadGateway)
		return
	}
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	ws.SetReadLimit(64 << 20)
	c := &serverConn{ws: ws, subs: map[string]int64{}}
	defer ws.CloseNow()
	ctx := context.Background()
	f.write(c, map[string]any{"type": "auth_required", "ha_version": "2026.11.1"})
	_, data, err := ws.Read(ctx)
	if err != nil {
		return
	}
	var auth struct {
		Type        string `json:"type"`
		AccessToken string `json:"access_token"`
	}
	_ = json.Unmarshal(data, &auth)
	if auth.Type != "auth" || auth.AccessToken != f.token {
		f.mu.Lock()
		f.authFails++
		f.mu.Unlock()
		f.write(c, map[string]any{"type": "auth_invalid", "message": "Invalid access token or password"})
		return
	}
	f.mu.Lock()
	f.auths++
	f.authTimes = append(f.authTimes, time.Now())
	f.conns[c] = true
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		delete(f.conns, c)
		f.mu.Unlock()
	}()
	f.write(c, map[string]any{"type": "auth_ok", "ha_version": "2026.11.1"})

	var lastID int64
	for {
		_, data, err := ws.Read(ctx)
		if err != nil {
			return
		}
		var msg map[string]any
		if err := json.Unmarshal(data, &msg); err != nil {
			f.t.Errorf("fake HA: invalid message %s", data)
			return
		}
		idf, _ := msg["id"].(float64)
		id := int64(idf)
		if id <= lastID {
			f.t.Errorf("fake HA: message id %d not increasing (last %d)", id, lastID)
		}
		lastID = id
		typ, _ := msg["type"].(string)
		switch typ {
		case "subscribe_events":
			et, _ := msg["event_type"].(string)
			c.mu.Lock()
			c.subs[et] = id
			c.mu.Unlock()
			f.write(c, map[string]any{"id": id, "type": "result", "success": true, "result": nil})
		case "ping":
			f.write(c, map[string]any{"id": id, "type": "pong"})
		case "call_service":
			f.mu.Lock()
			f.calls = append(f.calls, msg)
			callErr := f.callError
			f.mu.Unlock()
			if callErr != "" {
				f.write(c, map[string]any{"id": id, "type": "result", "success": false,
					"error": map[string]any{"code": "service_validation_error", "message": callErr}})
				continue
			}
			f.write(c, map[string]any{"id": id, "type": "result", "success": true,
				"result": map[string]any{"context": map[string]any{"id": "01JCTX"}, "response": nil}})
		default:
			f.mu.Lock()
			res, ok := f.results[typ]
			failCode := f.failures[typ]
			if f.requests == nil {
				f.requests = map[string]map[string]any{}
			}
			f.requests[typ] = msg
			f.cmdTypes = append(f.cmdTypes, typ)
			if cfg, handled := f.automationConfig(typ, msg); handled {
				f.mu.Unlock()
				if cfg == nil {
					f.write(c, map[string]any{"id": id, "type": "result", "success": false,
						"error": map[string]any{"code": "unknown_command", "message": "Unknown command."}})
				} else {
					f.write(c, map[string]any{"id": id, "type": "result", "success": true, "result": cfg})
				}
				continue
			}
			f.mu.Unlock()
			if failCode != "" {
				f.write(c, map[string]any{"id": id, "type": "result", "success": false,
					"error": map[string]any{"code": failCode, "message": "Unauthorized"}})
				continue
			}
			if !ok {
				f.write(c, map[string]any{"id": id, "type": "result", "success": false,
					"error": map[string]any{"code": "unknown_command", "message": "Unknown command."}})
				continue
			}
			f.write(c, map[string]any{"id": id, "type": "result", "success": true, "result": json.RawMessage(res)})
		}
	}
}

// push sends an event to every connection subscribed to its type.
func (f *fakeHA) push(eventType string, data any) {
	f.mu.Lock()
	var conns []*serverConn
	for c := range f.conns {
		conns = append(conns, c)
	}
	f.mu.Unlock()
	for _, c := range conns {
		c.mu.Lock()
		id, ok := c.subs[eventType]
		c.mu.Unlock()
		if !ok {
			continue
		}
		f.write(c, map[string]any{"id": id, "type": "event", "event": map[string]any{"event_type": eventType,
			"data": data, "origin": "LOCAL", "time_fired": "2026-11-20T08:00:00.000000+00:00"}})
	}
}

func (f *fakeHA) pushState(entityID, state string, attrs map[string]any) {
	f.push("state_changed", map[string]any{"entity_id": entityID, "old_state": nil,
		"new_state": map[string]any{"entity_id": entityID, "state": state, "attributes": attrs}})
}

func (f *fakeHA) subscribed(eventType string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for c := range f.conns {
		c.mu.Lock()
		_, ok := c.subs[eventType]
		c.mu.Unlock()
		if ok {
			return true
		}
	}
	return false
}

// ---- fake sink -------------------------------------------------------------

type stateCall struct {
	avail    pluginsdk.Availability
	reported map[string]any
}

type fakeSink struct {
	mu      sync.Mutex
	devices map[string]pluginsdk.Device
	upserts int
	removed []string
	states  map[string][]stateCall
	logs    []string
}

func newFakeSink() *fakeSink {
	return &fakeSink{devices: map[string]pluginsdk.Device{}, states: map[string][]stateCall{}}
}

func (s *fakeSink) UpsertDevice(d pluginsdk.Device) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.devices[d.ExternalID] = d
	s.upserts++
	return nil
}

func (s *fakeSink) RemoveDevice(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.devices, id)
	s.removed = append(s.removed, id)
	return nil
}

func (s *fakeSink) State(ext string, a pluginsdk.Availability, reported any) error {
	var m map[string]any
	if reported != nil {
		b, err := json.Marshal(reported)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(b, &m); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.states[ext] = append(s.states[ext], stateCall{a, m})
	return nil
}

func (s *fakeSink) Logf(level, format string, args ...any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.logs = append(s.logs, level+": "+fmt.Sprintf(format, args...))
}

func (s *fakeSink) last(ext string) (stateCall, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.states[ext]
	if len(h) == 0 {
		return stateCall{}, false
	}
	return h[len(h)-1], true
}

func (s *fakeSink) history(ext string) []stateCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]stateCall(nil), s.states[ext]...)
}

func (s *fakeSink) device(id string) (pluginsdk.Device, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.devices[id]
	return d, ok
}

func (s *fakeSink) hasLog(prefix, substr string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, l := range s.logs {
		if strings.HasPrefix(l, prefix) && strings.Contains(l, substr) {
			return true
		}
	}
	return false
}

func (s *fakeSink) allLogs() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.logs, "\n")
}

// ---- helpers ---------------------------------------------------------------

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func fastBridge(out sink) *bridge {
	b := newBridge(out)
	b.minBackoff, b.maxBackoff = 10*time.Millisecond, 200*time.Millisecond
	b.debounce = 20 * time.Millisecond
	return b
}

// runBridge starts b with the given configuration; the bridge stops at the
// end of the test.
func runBridge(t *testing.T, b *bridge, cfg string) {
	t.Helper()
	if err := b.applyConfig(json.RawMessage(cfg)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { b.run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
}

func cfgJSON(url, token, mode string) string {
	b, _ := json.Marshal(map[string]string{"url": url, "token": token, "mode": mode})
	return string(b)
}

func isAvailable(s *fakeSink, ext string) bool {
	c, ok := s.last(ext)
	return ok && c.avail == pluginsdk.Available
}

func startedBridge(t *testing.T, mode string) (*fakeHA, *bridge, *fakeSink) {
	t.Helper()
	f := newFakeHA(t)
	sink := newFakeSink()
	b := fastBridge(sink)
	runBridge(t, b, cfgJSON(f.url(), f.token, mode))
	waitFor(t, "initial import", func() bool { return isAvailable(sink, "light.leselampe") })
	waitFor(t, "subscription", func() bool { return f.subscribed("state_changed") })
	return f, b, sink
}

// ---- tests -----------------------------------------------------------------

func TestParseConfig(t *testing.T) {
	c, err := parseConfig(json.RawMessage(`{"url":"http://192.168.178.44:8123/","token":"abc"}`))
	if err != nil || c.URL != "http://192.168.178.44:8123" || c.Token != "abc" || c.Mode != modeReadOnly {
		t.Errorf("config = %+v, %v", c, err)
	}
	c, err = parseConfig(json.RawMessage(`{"url":"https://ha.example","token":"abc","mode":"control"}`))
	if err != nil || c.Mode != modeControl {
		t.Errorf("config = %+v, %v", c, err)
	}
	if !c.exclude["automation"] || !c.exclude["zone"] || len(c.exclude) != len(defaultExcludeDomains) {
		t.Errorf("default exclude = %v", c.exclude)
	}
	c, err = parseConfig(json.RawMessage(`{"url":"http://x","token":"abc","exclude_domains":["person"]}`))
	if err != nil || !c.exclude["person"] || c.exclude["automation"] {
		t.Errorf("explicit exclude = %+v, %v", c.exclude, err)
	}
	c, err = parseConfig(json.RawMessage(`{"url":"http://x","token":"abc","exclude_domains":[]}`))
	if err != nil || len(c.exclude) != 0 {
		t.Errorf("empty exclude = %+v, %v", c.exclude, err)
	}
	// Credentials in the URL are refused, and the error does not echo them.
	_, err = parseConfig(json.RawMessage(`{"url":"http://admin:hunter2@ha.local:8123","token":"abc"}`))
	if err == nil || strings.Contains(err.Error(), "hunter2") || strings.Contains(err.Error(), "admin") {
		t.Errorf("URL with credentials: %v", err)
	}
	if _, err := parseConfig(json.RawMessage(`{"url":"ftp://u:hunter2@x","token":"abc"}`)); err == nil ||
		strings.Contains(err.Error(), "hunter2") {
		t.Errorf("bad URL error echoes it: %v", err)
	}
	for _, bad := range []string{``, `{}`, `{"url":"ftp://x","token":"a"}`, `{"url":"http://","token":"a"}`,
		`{"url":"http://x"}`, `{"url":"http://x","token":"a","mode":"write"}`, `[1]`} {
		if _, err := parseConfig(json.RawMessage(bad)); err == nil {
			t.Errorf("%q accepted", bad)
		} else if strings.Contains(err.Error(), "abc") {
			t.Errorf("error leaks token: %v", err)
		}
	}
}

func TestImportReportsDevicesAndStates(t *testing.T) {
	_, _, sink := startedBridge(t, modeReadOnly)
	waitFor(t, "all states", func() bool { _, ok := sink.last("scene.abendlicht"); return ok })
	want := mapFixtures(t)
	for id, d := range want {
		got, ok := sink.device(id)
		if !ok {
			t.Errorf("device %s not reported", id)
			continue
		}
		if got.Name != d.Name || len(got.Capabilities) != len(d.Capabilities) {
			t.Errorf("device %s = %+v, want %+v", id, got, d)
		}
	}
	if c, _ := sink.last("light.leselampe"); c.reported["brightness"] != 50.0 || c.reported["on"] != true {
		t.Errorf("lamp state = %+v", c)
	}
	if c, _ := sink.last("switch.kaffeemaschine"); c.avail != pluginsdk.Unavailable {
		t.Errorf("plug state = %+v", c)
	}
	if !sink.hasLog("info", "2026.11.1") {
		t.Errorf("no connect log; logs:\n%s", sink.allLogs())
	}
}

func TestReadOnlyModeRejectsCommands(t *testing.T) {
	f, b, sink := startedBridge(t, modeReadOnly)
	err := b.command(context.Background(), "light.leselampe", "turn_on", nil)
	if errCode(err) != "read_only" {
		t.Fatalf("command error = %v, want read_only", err)
	}
	if calls := f.serviceCalls(); len(calls) != 0 {
		t.Fatalf("service called in read-only mode: %v", calls)
	}
	// Switching to control applies at once, without reconnecting.
	if err := b.applyConfig(json.RawMessage(cfgJSON(f.url(), f.token, modeControl))); err != nil {
		t.Fatal(err)
	}
	if err := b.command(context.Background(), "light.leselampe", "turn_on", nil); err != nil {
		t.Fatalf("command in control mode: %v", err)
	}
	if auths, _ := f.counts(); auths != 1 {
		t.Errorf("%d connections, want 1 (mode change must not reconnect)", auths)
	}
	_ = sink
}

func TestCommandSendsServiceCall(t *testing.T) {
	f, b, _ := startedBridge(t, modeControl)
	ctx := context.Background()
	if err := b.command(ctx, "light.leselampe", "set_brightness", map[string]any{"value": 40.0}); err != nil {
		t.Fatal(err)
	}
	calls := f.serviceCalls()
	if len(calls) != 1 {
		t.Fatalf("calls = %v", calls)
	}
	got, _ := json.Marshal(map[string]any{"domain": calls[0]["domain"], "service": calls[0]["service"],
		"service_data": calls[0]["service_data"], "target": calls[0]["target"]})
	want := `{"domain":"light","service":"turn_on","service_data":{"brightness_pct":40},"target":{"entity_id":"light.leselampe"}}`
	if string(got) != want {
		t.Errorf("call = %s, want %s", got, want)
	}
	if err := b.command(ctx, "light.unknown", "turn_on", nil); errCode(err) != "unknown_capability" {
		t.Errorf("unknown capability: %v", err)
	}
	if err := b.command(ctx, "binary_sensor.haustur_door", "turn_on", nil); errCode(err) != "unsupported" {
		t.Errorf("sensor command: %v", err)
	}
	f.mu.Lock()
	f.callError = "Entity is unavailable"
	f.mu.Unlock()
	if err := b.command(ctx, "lock.haustur", "unlock", nil); errCode(err) != "service_failed" ||
		!strings.Contains(err.Error(), "Entity is unavailable") {
		t.Errorf("failing service: %v", err)
	}
	// Disconnected: unavailable.
	f.setDown(true)
	f.dropAll()
	waitFor(t, "disconnect", func() bool { b.mu.Lock(); defer b.mu.Unlock(); return b.conn == nil })
	if err := b.command(ctx, "lock.haustur", "unlock", nil); !errors.Is(err, pluginsdk.ErrUnavailable) {
		t.Errorf("disconnected: %v", err)
	}
}

func TestReconnectAfterDrop(t *testing.T) {
	f, _, sink := startedBridge(t, modeReadOnly)
	f.setDown(true)
	f.dropAll()
	waitFor(t, "unavailable after drop", func() bool {
		for _, ext := range []string{"light.leselampe", "lock.haustur", "sensor.klima_wohnzimmer_temperature", "scene.abendlicht"} {
			if c, ok := sink.last(ext); !ok || c.avail != pluginsdk.Unavailable || c.reported != nil {
				return false
			}
		}
		return true
	})
	if !sink.hasLog("warn", "Home Assistant") {
		t.Errorf("no warning logged; logs:\n%s", sink.allLogs())
	}
	f.setDown(false)
	waitFor(t, "available after reconnect", func() bool {
		return isAvailable(sink, "light.leselampe") && isAvailable(sink, "lock.haustur")
	})
	if c, _ := sink.last("light.leselampe"); c.reported["on"] != true {
		t.Errorf("lamp after reconnect = %+v", c)
	}
	if auths, _ := f.counts(); auths != 2 {
		t.Errorf("%d authentications, want 2", auths)
	}
}

func TestStartsWhileHAUnreachable(t *testing.T) {
	f := newFakeHA(t)
	f.setDown(true)
	sink := newFakeSink()
	h := &handler{newBridge: fastBridge}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start := time.Now()
	// Start returns at once (the SDK then sends Ready) although HA is down.
	if err := h.start(ctx, sink, json.RawMessage(cfgJSON(f.url(), f.token, modeReadOnly))); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("start took %s", d)
	}
	waitFor(t, "a failed attempt logged", func() bool { return sink.hasLog("warn", "Home Assistant") })
	f.setDown(false)
	waitFor(t, "import after HA came up", func() bool { return isAvailable(sink, "light.leselampe") })
	cancel()
	h.wait()
}

func TestStartWithoutConfigWaits(t *testing.T) {
	sink := newFakeSink()
	h := &handler{newBridge: fastBridge}
	ctx, cancel := context.WithCancel(context.Background())
	if err := h.start(ctx, sink, nil); err != nil {
		t.Fatal(err)
	}
	if !sink.hasLog("error", "configuration") {
		t.Errorf("missing configuration not logged; logs:\n%s", sink.allLogs())
	}
	f := newFakeHA(t)
	if err := h.ConfigChanged(ctx, json.RawMessage(cfgJSON(f.url(), f.token, modeReadOnly))); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "import after configuration", func() bool { return isAvailable(sink, "light.leselampe") })
	cancel()
	h.wait()
}

func TestAuthInvalidBacksOff(t *testing.T) {
	f := newFakeHA(t)
	sink := newFakeSink()
	b := fastBridge(sink)
	runBridge(t, b, cfgJSON(f.url(), "wrong-token", modeReadOnly))
	waitFor(t, "auth failure", func() bool { _, fails := f.counts(); return fails >= 1 })
	time.Sleep(500 * time.Millisecond)
	// With max backoff 200 ms at most 4 attempts fit into ~500 ms; a tight
	// loop (or the 10 ms minimum backoff) would make dozens.
	if _, fails := f.counts(); fails > 4 {
		t.Errorf("%d authentication attempts in 500ms, want backoff at maximum", fails)
	}
	if !sink.hasLog("error", "auth") {
		t.Errorf("auth failure not logged as error; logs:\n%s", sink.allLogs())
	}
	if strings.Contains(sink.allLogs(), "wrong-token") {
		t.Error("token logged")
	}
	// A new token from the configuration is used at once.
	if err := b.applyConfig(json.RawMessage(cfgJSON(f.url(), f.token, modeReadOnly))); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "import with the new token", func() bool { return isAvailable(sink, "light.leselampe") })
}

func TestStateChangedForwarded(t *testing.T) {
	f, _, sink := startedBridge(t, modeReadOnly)
	f.pushState("light.leselampe", "on", map[string]any{"brightness": 255})
	waitFor(t, "brightness 100", func() bool {
		c, _ := sink.last("light.leselampe")
		return c.reported["brightness"] == 100.0
	})
	f.pushState("lock.haustur", "unavailable", map[string]any{})
	waitFor(t, "lock unavailable", func() bool {
		c, _ := sink.last("lock.haustur")
		return c.avail == pluginsdk.Unavailable
	})
	// Entities the bridge does not know (disabled, state-only) are ignored.
	f.pushState("sensor.klima_wohnzimmer_linkquality", "120", nil)
	f.pushState("sun.sun", "below_horizon", nil)

	// A burst for one entity is coalesced; the last value wins.
	ext := "sensor.klima_wohnzimmer_temperature"
	before := len(sink.history(ext))
	for i := 0; i < 50; i++ {
		f.pushState(ext, fmt.Sprintf("%d", 100+i), map[string]any{"unit_of_measurement": "°C"})
	}
	waitFor(t, "last burst value", func() bool {
		c, _ := sink.last(ext)
		return c.reported["value"] == 149.0
	})
	if n := len(sink.history(ext)) - before; n > 10 {
		t.Errorf("%d state reports for a burst of 50, want coalescing", n)
	}
	// An unchanged state is not reported again.
	n, nLamp := len(sink.history(ext)), len(sink.history("light.leselampe"))
	f.pushState(ext, "149", map[string]any{"unit_of_measurement": "°C", "last_reset": "x"})
	f.pushState("light.leselampe", "on", map[string]any{"brightness": 254}) // still 100 %
	f.pushState("lock.haustur", "locked", nil)                              // barrier: events are processed in order
	waitFor(t, "lock available again", func() bool { return isAvailable(sink, "lock.haustur") })
	if got := len(sink.history(ext)); got != n {
		t.Errorf("unchanged sensor state reported again (%d -> %d)", n, got)
	}
	if got := len(sink.history("light.leselampe")); got != nLamp {
		t.Errorf("unchanged lamp state reported again (%d -> %d)", nLamp, got)
	}
	for _, ext := range []string{"sensor.klima_wohnzimmer_linkquality", "sun.sun"} {
		if _, ok := sink.last(ext); ok {
			t.Errorf("state of unknown entity %s reported", ext)
		}
	}
}

func TestRegistryUpdateReimports(t *testing.T) {
	f, _, sink := startedBridge(t, modeReadOnly)
	fx := loadFixtures(t)
	// Remove the Hue lamp, add a new standalone entity.
	var devs []HADevice
	for _, d := range fx.devices {
		if d.ID != devHueLamp {
			devs = append(devs, d)
		}
	}
	var ents []Entity
	for _, e := range fx.entities {
		if e.DeviceID != devHueLamp {
			ents = append(ents, e)
		}
	}
	ents = append(ents, Entity{EntityID: "input_boolean.gaeste", OriginalName: "Gäste", Platform: "input_boolean"})
	states := append(fx.states, State{EntityID: "input_boolean.gaeste", State: "on", Attributes: map[string]any{}})
	f.setResult("config/device_registry/list", devs)
	f.setResult("config/entity_registry/list", ents)
	f.setResult("get_states", states)
	upserts := func() int { sink.mu.Lock(); defer sink.mu.Unlock(); return sink.upserts }
	before := upserts()
	f.push("device_registry_updated", map[string]any{"action": "remove", "device_id": devHueLamp})
	f.push("entity_registry_updated", map[string]any{"action": "create", "entity_id": "input_boolean.gaeste"})
	waitFor(t, "new entity imported", func() bool { return isAvailable(sink, "input_boolean.gaeste") })
	waitFor(t, "lamp removed", func() bool { _, ok := sink.device(devHueLamp); return !ok })
	// Only the new device is reported again; unchanged devices are not.
	if n := upserts() - before; n != 1 {
		t.Errorf("%d devices re-reported, want 1", n)
	}
	// Two events within the debounce window lead to one re-import.
	if auths, _ := f.counts(); auths != 1 {
		t.Errorf("%d connections", auths)
	}
}

// request returns the last message of a generic command type.
func (f *fakeHA) request(typ string) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests[typ]
}

func TestSnapshot(t *testing.T) {
	f := newFakeHA(t)
	fx := loadFixtures(t)
	f.setResult("config/entity_registry/list", append(fx.entities,
		Entity{EntityID: "camera.einfahrt", OriginalName: "Einfahrt", Platform: "unifiprotect"}))
	f.setResult("get_states", append(fx.states,
		State{EntityID: "camera.einfahrt", State: "idle", Attributes: map[string]any{"friendly_name": "Einfahrt"}}))
	sink := newFakeSink()
	b := fastBridge(sink)
	runBridge(t, b, cfgJSON(f.url(), f.token, modeReadOnly))
	waitFor(t, "camera imported", func() bool { return isAvailable(sink, "camera.einfahrt") })
	ctx := context.Background()

	var path string
	f.mu.Lock()
	f.snapshot = func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("jpegdata"))
	}
	f.mu.Unlock()
	img, ct, err := b.snapshot(ctx, "camera.einfahrt")
	if err != nil || string(img) != "jpegdata" || ct != "image/jpeg" || path != "/api/camera_proxy/camera.einfahrt" {
		t.Fatalf("snapshot = %q %q %v (path %s)", img, ct, err, path)
	}
	f.mu.Lock()
	f.snapshot = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html>"))
	}
	f.mu.Unlock()
	if _, _, err := b.snapshot(ctx, "camera.einfahrt"); errCode(err) != "snapshot_failed" {
		t.Errorf("html response: %v", err)
	}
	f.mu.Lock()
	f.snapshot = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(bytes.Repeat([]byte("x"), pluginsdk.MaxSnapshotSize+1))
	}
	f.mu.Unlock()
	if _, _, err := b.snapshot(ctx, "camera.einfahrt"); errCode(err) != "snapshot_too_large" {
		t.Errorf("oversized response: %v", err)
	}
	f.mu.Lock()
	f.snapshot = func(w http.ResponseWriter, r *http.Request) { http.Error(w, "nope", http.StatusInternalServerError) }
	f.mu.Unlock()
	if _, _, err := b.snapshot(ctx, "camera.einfahrt"); errCode(err) != "snapshot_failed" {
		t.Errorf("HTTP 500: %v", err)
	}
	if _, _, err := b.snapshot(ctx, "light.leselampe"); errCode(err) != "unsupported" {
		t.Errorf("snapshot of a lamp: %v", err)
	}
	if _, _, err := b.snapshot(ctx, "camera.nope"); errCode(err) != "unknown_capability" {
		t.Errorf("unknown camera: %v", err)
	}
}

func TestReadsLargeMessages(t *testing.T) {
	f := newFakeHA(t)
	// A registry list of several MiB, as in large installations.
	areas, devs, ents, states := syntheticRegistry(400, 8000)
	for i := range states {
		states[i].Attributes["padding"] = strings.Repeat("p", 600)
	}
	f.setResult("config/area_registry/list", areas)
	f.setResult("config/device_registry/list", devs)
	f.setResult("config/entity_registry/list", ents)
	f.setResult("get_states", states)
	f.mu.Lock()
	size := len(f.results["get_states"])
	f.mu.Unlock()
	if size < 4<<20 {
		t.Fatalf("test payload only %d bytes", size)
	}
	sink := newFakeSink()
	b := fastBridge(sink)
	runBridge(t, b, cfgJSON(f.url(), f.token, modeReadOnly))
	waitFor(t, "large import", func() bool { return isAvailable(sink, ents[len(ents)-1].EntityID) })
}

// TestImportReadsFloors: with a floor registry the import reports the
// floor of each suggested area (the fake HA of the other tests has none and
// answers unknown_command, as an HA before 2024.4).
func TestImportReadsFloors(t *testing.T) {
	f := newFakeHA(t)
	f.setResult("config/floor_registry/list", []map[string]any{{"floor_id": "erdgeschoss", "name": "Erdgeschoss", "level": 0, "icon": nil, "aliases": []string{}}})
	sink := newFakeSink()
	b := fastBridge(sink)
	runBridge(t, b, cfgJSON(f.url(), f.token, modeReadOnly))
	waitFor(t, "lamp reported", func() bool {
		sink.mu.Lock()
		defer sink.mu.Unlock()
		return sink.devices[devHueLamp].SuggestedFloor == "Erdgeschoss"
	})
}

func TestHandlerHasNoActions(t *testing.T) {
	h := &handler{newBridge: fastBridge}
	if _, err := h.Action(context.Background(), "x", nil); errCode(err) != "unknown_action" {
		t.Errorf("action: %v", err)
	}
}

func TestConfigChangedBeforeStart(t *testing.T) {
	f := newFakeHA(t)
	h := &handler{newBridge: fastBridge}
	ctx, cancel := context.WithCancel(context.Background())
	// The SDK runs Start and ConfigChanged concurrently; a change that wins
	// the race replaces the configuration Start was given.
	if err := h.ConfigChanged(ctx, json.RawMessage(cfgJSON(f.url(), f.token, modeControl))); err != nil {
		t.Fatal(err)
	}
	if err := h.ConfigChanged(ctx, json.RawMessage(`{"url":"x"}`)); err == nil {
		t.Error("invalid early configuration accepted")
	}
	sink := newFakeSink()
	if err := h.start(ctx, sink, json.RawMessage(cfgJSON(f.url(), "stale", modeReadOnly))); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "import", func() bool { return isAvailable(sink, "light.leselampe") })
	if err := h.Command(ctx, "light.leselampe", "turn_off", nil); err != nil {
		t.Errorf("command with the early configuration (control): %v", err)
	}
	cancel()
	h.wait()
}

func TestReenabledEntityReportedAgain(t *testing.T) {
	f, _, sink := startedBridge(t, modeReadOnly)
	fx := loadFixtures(t)
	var ents []Entity
	for _, e := range fx.entities {
		if e.EntityID != "lock.haustur" {
			ents = append(ents, e)
		}
	}
	f.setResult("config/entity_registry/list", ents)
	f.push("entity_registry_updated", map[string]any{"action": "update", "entity_id": "lock.haustur"})
	waitFor(t, "lock removed", func() bool {
		d, _ := sink.device(devMatterLock)
		return len(d.Capabilities) == 1 // the door contact is left
	})
	n := len(sink.history("lock.haustur"))
	f.setResult("config/entity_registry/list", fx.entities)
	f.push("entity_registry_updated", map[string]any{"action": "update", "entity_id": "lock.haustur"})
	waitFor(t, "lock state reported again", func() bool { return len(sink.history("lock.haustur")) > n })
	if c, _ := sink.last("lock.haustur"); c.avail != pluginsdk.Available || c.reported["locked"] != true {
		t.Errorf("lock = %+v", c)
	}
}

// TestImportFailureKeepsBackingOff: a session that authenticates but fails
// during the import (here: a non-admin user, registry lists unauthorized)
// does not reset the backoff, and the cause is logged once as an error.
func TestImportFailureKeepsBackingOff(t *testing.T) {
	f := newFakeHA(t)
	f.mu.Lock()
	f.failures = map[string]string{"config/device_registry/list": "unauthorized"}
	f.mu.Unlock()
	sink := newFakeSink()
	b := fastBridge(sink) // backoff 10 ms … 200 ms
	runBridge(t, b, cfgJSON(f.url(), f.token, modeReadOnly))
	time.Sleep(700 * time.Millisecond)
	f.mu.Lock()
	times := append([]time.Time(nil), f.authTimes...)
	f.mu.Unlock()
	// 10+20+40+80+160+200+200 ms: about 7 attempts in 700 ms; a reset to
	// the minimum after each session would make dozens.
	if len(times) < 3 || len(times) > 9 {
		t.Fatalf("%d attempts in 700ms, want backoff growing to the maximum", len(times))
	}
	if gap := times[len(times)-1].Sub(times[len(times)-2]); gap < 150*time.Millisecond {
		t.Errorf("last retry gap %s, want about the maximum backoff (200ms)", gap)
	}
	logs := sink.allLogs()
	if n := strings.Count(logs, "error: Home Assistant refused the registry"); n != 1 {
		t.Errorf("%d error logs for unauthorized, want 1; logs:\n%s", n, logs)
	}
	if !strings.Contains(logs, "Admin-Rechte") {
		t.Errorf("no admin hint; logs:\n%s", logs)
	}
}

// TestSessionResetsBackoffOnlyWhenStable: a session that imported but
// dropped soon after keeps doubling; one that stayed up resets to the minimum.
func TestSessionResetsBackoffOnlyWhenStable(t *testing.T) {
	f, b, _ := startedBridge(t, modeReadOnly)
	_ = b
	for i := 0; i < 5; i++ {
		f.dropAll()
		n := i + 2
		waitFor(t, "reconnect", func() bool { a, _ := f.counts(); return a >= n })
	}
	f.mu.Lock()
	times := append([]time.Time(nil), f.authTimes...)
	f.mu.Unlock()
	// Drops right after the import: gaps grow 10, 20, 40, 80, 160 ms.
	if gap := times[len(times)-1].Sub(times[len(times)-2]); gap < 100*time.Millisecond {
		t.Errorf("gap after 5 quick drops %s, want growing backoff", gap)
	}

	f2 := newFakeHA(t)
	sink := newFakeSink()
	b2 := fastBridge(sink)
	b2.stableAfter = 50 * time.Millisecond
	runBridge(t, b2, cfgJSON(f2.url(), f2.token, modeReadOnly))
	for i := 0; i < 5; i++ {
		n := i + 1
		waitFor(t, "connected", func() bool { a, _ := f2.counts(); return a >= n })
		waitFor(t, "imported", func() bool { return isAvailable(sink, "light.leselampe") })
		time.Sleep(80 * time.Millisecond) // stable
		f2.dropAll()
		waitFor(t, "unavailable", func() bool { return !isAvailable(sink, "light.leselampe") })
	}
	waitFor(t, "last reconnect", func() bool { a, _ := f2.counts(); return a >= 6 })
	f2.mu.Lock()
	times = append([]time.Time(nil), f2.authTimes...)
	f2.mu.Unlock()
	for i := 1; i < len(times); i++ {
		if gap := times[i].Sub(times[i-1]); gap > 80*time.Millisecond+100*time.Millisecond {
			t.Errorf("gap %d = %s after stable sessions, want the minimum backoff", i, gap)
		}
	}
}

func TestExcludedDomainsNotImported(t *testing.T) {
	f := newFakeHA(t)
	fx := loadFixtures(t)
	ents := append(fx.entities,
		Entity{EntityID: "automation.licht", OriginalName: "Licht", Platform: "automation"},
		Entity{EntityID: "zone.home", OriginalName: "Zuhause", Platform: "zone"},
		Entity{EntityID: "update.hue_firmware", OriginalName: "Firmware", Platform: "hue", DeviceID: devHueBridge},
		Entity{EntityID: "person.collin", OriginalName: "Collin", Platform: "person"})
	states := append(fx.states,
		State{EntityID: "automation.licht", State: "on"}, State{EntityID: "zone.home", State: "1"},
		State{EntityID: "update.hue_firmware", State: "off"}, State{EntityID: "person.collin", State: "home"})
	f.setResult("config/entity_registry/list", ents)
	f.setResult("get_states", states)
	sink := newFakeSink()
	b := fastBridge(sink)
	runBridge(t, b, cfgJSON(f.url(), f.token, modeReadOnly))
	waitFor(t, "import", func() bool { return isAvailable(sink, "person.collin") })
	for _, id := range []string{"entity:automation.licht", "entity:zone.home"} {
		if _, ok := sink.device(id); ok {
			t.Errorf("%s imported although excluded", id)
		}
	}
	if d, _ := sink.device(devHueBridge); len(d.Capabilities) != 1 {
		t.Errorf("Hue Bridge capabilities = %+v, want only the connectivity sensor", d.Capabilities)
	}
	// Changing exclude_domains re-imports on the same connection.
	cfg, _ := json.Marshal(map[string]any{"url": f.url(), "token": f.token, "exclude_domains": []string{"person"}})
	if err := b.applyConfig(cfg); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "automation imported", func() bool { return isAvailable(sink, "automation.licht") })
	waitFor(t, "person removed", func() bool { _, ok := sink.device("entity:person.collin"); return !ok })
	if d, _ := sink.device(devHueBridge); len(d.Capabilities) != 2 {
		t.Errorf("Hue Bridge capabilities = %+v, want two", d.Capabilities)
	}
	if auths, _ := f.counts(); auths != 1 {
		t.Errorf("%d connections, want 1", auths)
	}
}

// TestGhostDevicesRemovedAfterRestart: devices deleted in HA while the
// plugin was not running are removed after the next import.
func TestGhostDevicesRemovedAfterRestart(t *testing.T) {
	state := filepath.Join(t.TempDir(), knownDevicesFile)
	f := newFakeHA(t)
	run := func() (*fakeSink, func()) {
		sink := newFakeSink()
		b := fastBridge(sink)
		b.stateFile = state
		b.loadKnown()
		if err := b.applyConfig(json.RawMessage(cfgJSON(f.url(), f.token, modeReadOnly))); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { b.run(ctx); close(done) }()
		return sink, func() { cancel(); <-done }
	}
	sink, stop := run()
	waitFor(t, "first import", func() bool { _, ok := sink.last("scene.abendlicht"); return ok })
	stop()
	var k knownDevices
	loadFile(t, state, &k)
	if len(k.Devices) != 10 || !slices.IsSorted(k.Devices) || !slices.Contains(k.Devices, devHueLamp) {
		t.Fatalf("stored devices = %v", k.Devices)
	}

	// While the plugin is down, the Hue lamp and the scene are deleted in HA.
	fx := loadFixtures(t)
	var devs []HADevice
	for _, d := range fx.devices {
		if d.ID != devHueLamp {
			devs = append(devs, d)
		}
	}
	var ents []Entity
	for _, e := range fx.entities {
		if e.DeviceID != devHueLamp && e.EntityID != "scene.abendlicht" {
			ents = append(ents, e)
		}
	}
	f.setResult("config/device_registry/list", devs)
	f.setResult("config/entity_registry/list", ents)

	sink, stop = run()
	defer stop()
	waitFor(t, "ghosts removed", func() bool {
		sink.mu.Lock()
		defer sink.mu.Unlock()
		return slices.Contains(sink.removed, devHueLamp) && slices.Contains(sink.removed, "entity:scene.abendlicht")
	})
	sink.mu.Lock()
	removed := append([]string(nil), sink.removed...)
	sink.mu.Unlock()
	if len(removed) != 2 {
		t.Errorf("removed %v, want only the two deleted devices", removed)
	}
	waitFor(t, "state file updated", func() bool {
		var k knownDevices
		loadFile(t, state, &k)
		return len(k.Devices) == 8 && !slices.Contains(k.Devices, devHueLamp)
	})
}

func TestEmptyRegistryKeepsKnownDevices(t *testing.T) {
	state := filepath.Join(t.TempDir(), knownDevicesFile)
	if err := os.WriteFile(state, []byte(`{"devices":["dev-a","dev-b"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	f := newFakeHA(t)
	for _, typ := range []string{"config/device_registry/list", "config/entity_registry/list", "get_states"} {
		f.setResult(typ, []any{})
	}
	sink := newFakeSink()
	b := fastBridge(sink)
	b.stateFile = state
	b.loadKnown()
	runBridge(t, b, cfgJSON(f.url(), f.token, modeReadOnly))
	waitFor(t, "warning", func() bool { return sink.hasLog("warn", "no devices") })
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if len(sink.removed) != 0 {
		t.Errorf("removed %v after an empty registry", sink.removed)
	}
}

func TestCorruptStateFileIgnored(t *testing.T) {
	state := filepath.Join(t.TempDir(), knownDevicesFile)
	if err := os.WriteFile(state, []byte(`{nope`), 0o600); err != nil {
		t.Fatal(err)
	}
	sink := newFakeSink()
	b := fastBridge(sink)
	b.stateFile = state
	b.loadKnown()
	if !sink.hasLog("warn", "known devices") {
		t.Errorf("corrupt file not reported; logs:\n%s", sink.allLogs())
	}
}

func loadFile(t *testing.T, path string, v any) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatal(err)
	}
}

func TestStream(t *testing.T) {
	f := newFakeHA(t)
	fx := loadFixtures(t)
	f.setResult("config/entity_registry/list", append(fx.entities,
		Entity{EntityID: "camera.einfahrt", OriginalName: "Einfahrt", Platform: "unifiprotect"}))
	f.setResult("get_states", append(fx.states,
		State{EntityID: "camera.einfahrt", State: "idle", Attributes: map[string]any{"friendly_name": "Einfahrt"}}))
	// A recorded camera/stream reply of Home Assistant.
	rec, err := os.ReadFile(filepath.Join("testdata", "camera_stream.json"))
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.results["camera/stream"] = rec
	f.mu.Unlock()
	var recorded struct{ URL string }
	if err := json.Unmarshal(rec, &recorded); err != nil {
		t.Fatal(err)
	}

	sink := newFakeSink()
	b := fastBridge(sink)
	now := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
	b.now = func() time.Time { return now }
	runBridge(t, b, cfgJSON(f.url(), f.token, modeReadOnly))
	waitFor(t, "camera imported", func() bool { return isAvailable(sink, "camera.einfahrt") })
	ctx := context.Background()

	src, err := b.stream(ctx, "camera.einfahrt")
	if err != nil {
		t.Fatal(err)
	}
	if src.Kind != pluginsdk.StreamHLS || src.URL != f.url()+recorded.URL || !src.ExpiresAt.Equal(now.Add(5*time.Minute)) {
		t.Fatalf("source = %+v, want %s%s expiring at %s", src, f.url(), recorded.URL, now.Add(5*time.Minute))
	}
	if req := f.request("camera/stream"); req["entity_id"] != "camera.einfahrt" || req["format"] != "hls" {
		t.Errorf("request = %v", req)
	}

	if _, err := b.stream(ctx, "light.leselampe"); errCode(err) != "unsupported" {
		t.Errorf("stream of a lamp: %v", err)
	}
	if _, err := b.stream(ctx, "camera.nope"); errCode(err) != "unknown_capability" {
		t.Errorf("unknown camera: %v", err)
	}

	f.mu.Lock()
	f.results["camera/stream"] = json.RawMessage(`{}`)
	f.mu.Unlock()
	if _, err := b.stream(ctx, "camera.einfahrt"); errCode(err) != "stream_failed" {
		t.Errorf("reply without url: %v", err)
	}
	f.mu.Lock()
	delete(f.results, "camera/stream") // HA: unknown_command
	f.mu.Unlock()
	if _, err := b.stream(ctx, "camera.einfahrt"); errCode(err) != "stream_failed" {
		t.Errorf("HA error: %v", err)
	}
}

func TestHLSURL(t *testing.T) {
	for _, c := range []struct{ base, result, want string }{
		{"http://ha:8123", `{"url":"/api/hls/t/master_playlist.m3u8"}`, "http://ha:8123/api/hls/t/master_playlist.m3u8"},
		{"https://ha.example/prefix", `{"url":"/api/hls/t/m.m3u8?x=1"}`, "https://ha.example/prefix/api/hls/t/m.m3u8?x=1"},
		{"http://ha:8123", `{"url":"https://cdn.example/s/m.m3u8"}`, "https://cdn.example/s/m.m3u8"},
	} {
		if got, err := hlsURL(c.base, json.RawMessage(c.result)); err != nil || got != c.want {
			t.Errorf("hlsURL(%s, %s) = %q, %v; want %q", c.base, c.result, got, err, c.want)
		}
	}
	for _, bad := range []string{`{}`, `{"url":""}`, `null`, `[]`, `{"url":"relative/path"}`, `{"url":"http://[bad"}`} {
		if got, err := hlsURL("http://ha:8123", json.RawMessage(bad)); err == nil {
			t.Errorf("hlsURL(%s) = %q, want an error", bad, got)
		}
	}
}

// automationConfig answers the two automation configuration commands from
// autoConfigs (f.mu held). handled is false for other commands; a nil result
// means "unknown command".
func (f *fakeHA) automationConfig(typ string, msg map[string]any) (json.RawMessage, bool) {
	switch typ {
	case "config/automation/config":
		if f.autoByEntity {
			return nil, true
		}
		id, _ := msg["automation_id"].(string)
		cfg, ok := f.autoConfigs[id]
		if !ok {
			return json.RawMessage(`null`), true // never reached for known ids
		}
		return cfg, true
	case "automation/config":
		ent, _ := msg["entity_id"].(string)
		if cfg, ok := f.autoConfigs[f.autoEntities[ent]]; ok {
			return json.RawMessage(`{"config":` + string(cfg) + `}`), true
		}
		return nil, true
	}
	return nil, false
}
