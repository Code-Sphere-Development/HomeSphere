package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"smarthome/internal/devices"
	"smarthome/internal/events"
	"smarthome/internal/plugins"
	"smarthome/internal/policy"
)

// fakeDispatcher records commands; err, if set, is returned instead.
type fakeDispatcher struct {
	mu   sync.Mutex
	cmds []string // "<extCapID>:<command>"
	err  error
}

func (d *fakeDispatcher) Dispatch(_ context.Context, _, extCapID string, cmd devices.Command) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.err != nil {
		return d.err
	}
	d.cmds = append(d.cmds, extCapID+":"+cmd.Name)
	return nil
}

func (d *fakeDispatcher) setErr(err error) { d.mu.Lock(); d.err = err; d.mu.Unlock() }

func (d *fakeDispatcher) sent() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.cmds...)
}

// fakeHost is a plugin host with one configurable plugin list.
type fakeHost struct {
	mu           sync.Mutex
	plugins      []plugins.PluginStatus
	config       map[string]json.RawMessage
	schemas      map[string]json.RawMessage
	actions      []string // "<plugin>/<action>"
	actionResult json.RawMessage
	actionErr    error             // returned by Action when set
	payloads     []json.RawMessage // payloads of the calls in actions
	snapshot     []byte
	snapshotType string
	snapshotErr  error
	assets       map[string]string // "<plugin>/<path>" → body
	restarted    []string          // ids of Restart calls
}

func newFakeHost() *fakeHost {
	return &fakeHost{config: map[string]json.RawMessage{}, schemas: map[string]json.RawMessage{}, assets: map[string]string{}}
}

func (h *fakeHost) addPlugin(p plugins.PluginStatus) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.plugins = append(h.plugins, p)
}

func (h *fakeHost) find(id string) *plugins.PluginStatus {
	for i := range h.plugins {
		if h.plugins[i].ID == id {
			return &h.plugins[i]
		}
	}
	return nil
}

// IsolationEnabled: the fake host runs plugins isolated (no health hint).
func (h *fakeHost) IsolationEnabled() bool { return true }

func (h *fakeHost) List(context.Context) []plugins.PluginStatus {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]plugins.PluginStatus(nil), h.plugins...)
}

func (h *fakeHost) setEnabled(id string, on bool) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	p := h.find(id)
	if p == nil {
		return plugins.ErrNotFound
	}
	p.Enabled = on
	return nil
}

func (h *fakeHost) Enable(_ context.Context, id string) error  { return h.setEnabled(id, true) }
func (h *fakeHost) Disable(_ context.Context, id string) error { return h.setEnabled(id, false) }

func (h *fakeHost) Restart(_ context.Context, id string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	p := h.find(id)
	if p == nil {
		return plugins.ErrNotFound
	}
	if !p.Enabled {
		return plugins.ErrDisabled
	}
	h.restarted = append(h.restarted, id)
	return nil
}

func (h *fakeHost) GetConfig(_ context.Context, id string) (json.RawMessage, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.find(id) == nil {
		return nil, plugins.ErrNotFound
	}
	if c, ok := h.config[id]; ok {
		return c, nil
	}
	return json.RawMessage(`{}`), nil
}

func (h *fakeHost) ConfigSchema(id string) (json.RawMessage, map[string]map[string]string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.find(id) == nil {
		return nil, nil, plugins.ErrNotFound
	}
	if sc, ok := h.schemas[id]; ok {
		return sc, map[string]map[string]string{"de": {"sim.title": "Simulator"}}, nil
	}
	return nil, nil, nil
}

func (h *fakeHost) SetConfig(_ context.Context, id string, cfg json.RawMessage) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.find(id) == nil {
		return plugins.ErrNotFound
	}
	var obj map[string]any
	if json.Unmarshal(cfg, &obj) != nil {
		return errors.Join(plugins.ErrInvalidConfig, errors.New("not an object"))
	}
	h.config[id] = cfg
	return nil
}

func (h *fakeHost) Action(_ context.Context, id, action string, payload json.RawMessage) (json.RawMessage, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.find(id) == nil {
		return nil, plugins.ErrNotFound
	}
	h.actions = append(h.actions, id+"/"+action)
	h.payloads = append(h.payloads, append(json.RawMessage(nil), payload...))
	if h.actionErr != nil {
		return nil, h.actionErr
	}
	return h.actionResult, nil
}

func (h *fakeHost) Snapshot(context.Context, string, string) ([]byte, string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.snapshot, h.snapshotType, h.snapshotErr
}

func (h *fakeHost) ServeAsset(w http.ResponseWriter, r *http.Request, pluginID, assetPath string) {
	h.mu.Lock()
	body, ok := h.assets[pluginID+"/"+assetPath]
	h.mu.Unlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	types := map[string]string{".js": "text/javascript", ".svg": "image/svg+xml", ".css": "text/css"}
	w.Header().Set("Content-Type", types[path.Ext(assetPath)])
	_, _ = w.Write([]byte(body))
}

// fakeTimers are the WebSocket boundary timers; tests fire them by hand.
type fakeTimers struct {
	mu   sync.Mutex
	list []*fakeTimer
}

type fakeTimer struct {
	d       time.Duration
	c       chan time.Time
	mu      sync.Mutex
	stopped bool
}

func (t *fakeTimer) C() <-chan time.Time { return t.c }

func (t *fakeTimer) Stop() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	was := !t.stopped
	t.stopped = true
	return was
}

func (f *fakeTimers) newTimer(d time.Duration) Timer {
	t := &fakeTimer{d: d, c: make(chan time.Time, 1)}
	f.mu.Lock()
	f.list = append(f.list, t)
	f.mu.Unlock()
	return t
}

// active returns the timers neither stopped nor fired.
func (f *fakeTimers) active() []*fakeTimer {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []*fakeTimer
	for _, t := range f.list {
		t.mu.Lock()
		if !t.stopped {
			out = append(out, t)
		}
		t.mu.Unlock()
	}
	return out
}

// waitActive waits until an active timer of about d exists.
func (f *fakeTimers) waitActive(t *testing.T, d time.Duration) *fakeTimer {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, ft := range f.active() {
			if ft.d > d-time.Minute && ft.d <= d {
				return ft
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no active timer of about %v", d)
	return nil
}

// fire lets the timer expire.
func (t *fakeTimer) fire() {
	t.mu.Lock()
	t.stopped = true
	t.mu.Unlock()
	t.c <- time.Now()
}

// Devices.

// simDevice reports a device of plugin "sim" with the given capabilities
// (all available) and returns its ID and the capability IDs by external ID.
func (e *env) simDevice(name string, caps ...devices.PluginCapability) (string, map[string]string) {
	e.t.Helper()
	ctx := context.Background()
	if err := e.devices.UpsertFromPlugin(ctx, "sim", devices.PluginDevice{ExternalID: name, Name: name, Capabilities: caps}); err != nil {
		e.t.Fatal(err)
	}
	var devID string
	if err := e.db.QueryRow(`SELECT device_id FROM plugin_devices WHERE plugin_id='sim' AND external_device_id=?`, name).
		Scan(&devID); err != nil {
		e.t.Fatal(err)
	}
	ids := map[string]string{}
	for _, c := range caps {
		var id string
		if err := e.db.QueryRow(`SELECT capability_id FROM capability_sources WHERE plugin_id='sim' AND external_capability_id=?`,
			c.ExternalID).Scan(&id); err != nil {
			e.t.Fatal(err)
		}
		ids[c.ExternalID] = id
		if err := e.devices.ApplyStateFromPlugin(ctx, "sim", c.ExternalID, devices.AvailAvailable, "", json.RawMessage(`{}`), time.Now()); err != nil {
			e.t.Fatal(err)
		}
	}
	return devID, ids
}

func capOf(ext, key string, t devices.CapType) devices.PluginCapability {
	return devices.PluginCapability{ExternalID: ext, Key: key, Name: key, Type: t}
}

func (e *env) grant(g policy.Grant) policy.Grant {
	e.t.Helper()
	g, err := e.grants.Create(context.Background(), g)
	if err != nil {
		e.t.Fatal(err)
	}
	return g
}

// signedIn creates a user and returns a browser signed in as it
// (administrators with two-factor authentication set up).
func (e *env) signedIn(username string, admin bool) (*browser, string) {
	e.t.Helper()
	if admin {
		b, u := e.adminBrowser(username)
		return b, u.ID
	}
	u := e.user(username, pw, false)
	b := e.browser()
	b.login(username, pw)
	return b, u.ID
}

// publishState puts a state event on the bus as the registry would.
func (e *env) publishState(capID, devID string, reported string) {
	e.bus.Publish(events.Event{Kind: events.KindState, Payload: devices.StateEvent{CapabilityID: capID, DeviceID: devID,
		State: devices.CapState{Availability: devices.AvailAvailable, Reported: json.RawMessage(reported)}}})
}

// capIDs returns the capability IDs of a device in a /devices response.
func capIDsIn(dev map[string]any) []string {
	var out []string
	caps, _ := dev["capabilities"].([]any)
	for _, c := range caps {
		out = append(out, c.(map[string]any)["id"].(string))
	}
	return out
}

func listOf(r result, key string) []map[string]any {
	var out []map[string]any
	items, _ := r.body[key].([]any)
	for _, it := range items {
		out = append(out, it.(map[string]any))
	}
	return out
}

// WebSocket client.

type wsClient struct {
	t *testing.T
	c *websocket.Conn
}

func (b *browser) ws(hdr ...string) *wsClient {
	b.e.t.Helper()
	h := http.Header{}
	if b.origin != "" {
		h.Set("Origin", b.origin)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		h.Set(hdr[i], hdr[i+1])
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(b.e.srv.URL, "http")+"/api/v1/ws",
		&websocket.DialOptions{HTTPClient: b.client, HTTPHeader: h})
	if err != nil {
		status := 0
		if resp != nil {
			status = resp.StatusCode
		}
		b.e.t.Fatalf("ws dial: %v (status %d)", err, status)
	}
	c.SetReadLimit(1 << 20)
	b.e.t.Cleanup(func() { c.CloseNow() })
	return &wsClient{t: b.e.t, c: c}
}

func (w *wsClient) send(v any) {
	w.t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		w.t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := w.c.Write(ctx, websocket.MessageText, raw); err != nil {
		w.t.Fatalf("ws write: %v", err)
	}
}

// read returns the next message, or ok=false after timeout (the connection
// is then unusable: a timed out read closes it).
func (w *wsClient) read(timeout time.Duration) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	_, raw, err := w.c.Read(ctx)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		w.t.Fatalf("ws message %s: %v", raw, err)
	}
	return m, nil
}

// expect reads until a message of type typ arrives; other types fail the test.
func (w *wsClient) expect(typ string) map[string]any {
	w.t.Helper()
	m, err := w.read(5 * time.Second)
	if err != nil {
		w.t.Fatalf("waiting for %s: %v", typ, err)
	}
	if m["type"] != typ {
		w.t.Fatalf("got %v, want type %s", m, typ)
	}
	return m
}

// collect reads all messages arriving within d (the connection is closed
// afterwards).
func (w *wsClient) collect(d time.Duration) []map[string]any {
	var out []map[string]any
	deadline := time.Now().Add(d)
	for {
		left := time.Until(deadline)
		if left <= 0 {
			return out
		}
		m, err := w.read(left)
		if err != nil {
			return out
		}
		out = append(out, m)
	}
}

func (w *wsClient) subscribe(id int, capIDs ...string) map[string]any {
	w.t.Helper()
	if capIDs == nil {
		capIDs = []string{}
	}
	w.send(map[string]any{"id": id, "type": "subscribe", "capability_ids": capIDs})
	ack := w.expect("ack")
	if ack["id"] != float64(id) {
		w.t.Fatalf("ack %v for id %d", ack, id)
	}
	return ack
}
