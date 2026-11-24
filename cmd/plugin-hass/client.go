package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

// Connection parameters.
const (
	readLimit       = 64 << 20 // bytes per WebSocket message; registry lists reach several MiB
	handshakeTime   = 10 * time.Second
	writeTimeout    = 10 * time.Second
	requestTimeout  = 60 * time.Second // per registry list during an import
	pingInterval    = 30 * time.Second
	pingTimeout     = 10 * time.Second
	snapshotTimeout = 10 * time.Second
)

// eventTypes are the HA events the bridge subscribes to.
var eventTypes = []string{"state_changed", "device_registry_updated", "entity_registry_updated", "area_registry_updated", "floor_registry_updated"}

// errAuthInvalid says HA rejected the token.
var errAuthInvalid = errors.New("authentication rejected by Home Assistant (auth_invalid)")

// haError is an error result of an HA command.
type haError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *haError) Error() string { return e.Code + ": " + e.Message }

// haMessage is any message HA sends.
type haMessage struct {
	ID        int64           `json:"id"`
	Type      string          `json:"type"`
	Success   bool            `json:"success"`
	Result    json.RawMessage `json:"result"`
	Error     *haError        `json:"error"`
	Event     json.RawMessage `json:"event"`
	HAVersion string          `json:"ha_version"`
	Message   string          `json:"message"`
}

// haConn is one authenticated WebSocket connection to HA. Commands get
// increasing ids; results are matched to their callers by id, events go
// to onEvent on the read goroutine.
type haConn struct {
	ws        *websocket.Conn
	haVersion string
	onEvent   func(json.RawMessage)

	writeMu sync.Mutex // serializes id assignment and writes, so ids reach HA in order
	nextID  int64

	mu      sync.Mutex
	pending map[int64]chan haMessage

	done chan struct{} // closed when the read loop ended
	err  error         // why; set before done is closed
}

// dialHA connects to <baseURL>/api/websocket and authenticates.
func dialHA(ctx context.Context, baseURL, token string) (*haConn, error) {
	hctx, cancel := context.WithTimeout(ctx, handshakeTime)
	defer cancel()
	ws, _, err := websocket.Dial(hctx, baseURL+"/api/websocket", nil)
	if err != nil {
		return nil, err
	}
	ws.SetReadLimit(readLimit)
	fail := func(err error) (*haConn, error) {
		_ = ws.CloseNow()
		return nil, err
	}
	var m haMessage
	if err := readJSON(hctx, ws, &m); err != nil {
		return fail(err)
	}
	if m.Type != "auth_required" {
		return fail(fmt.Errorf("unexpected first message %q", m.Type))
	}
	b, _ := json.Marshal(map[string]string{"type": "auth", "access_token": token})
	if err := ws.Write(hctx, websocket.MessageText, b); err != nil {
		return fail(err)
	}
	if err := readJSON(hctx, ws, &m); err != nil {
		return fail(err)
	}
	switch m.Type {
	case "auth_ok":
	case "auth_invalid":
		return fail(errAuthInvalid)
	default:
		return fail(fmt.Errorf("unexpected authentication reply %q", m.Type))
	}
	return &haConn{ws: ws, haVersion: m.HAVersion, pending: map[int64]chan haMessage{}, done: make(chan struct{})}, nil
}

func readJSON(ctx context.Context, ws *websocket.Conn, v any) error {
	_, data, err := ws.Read(ctx)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// readLoop reads until the connection fails or is closed.
func (c *haConn) readLoop() {
	var err error
	for {
		var data []byte
		_, data, err = c.ws.Read(context.Background())
		if err != nil {
			break
		}
		data = bytes.TrimSpace(data)
		if len(data) > 0 && data[0] == '[' { // coalesced messages (not requested, accepted anyway)
			var list []json.RawMessage
			if json.Unmarshal(data, &list) == nil {
				for _, m := range list {
					c.handle(m)
				}
			}
			continue
		}
		c.handle(data)
	}
	c.mu.Lock()
	c.err = err
	c.pending = nil
	c.mu.Unlock()
	close(c.done)
}

func (c *haConn) handle(data []byte) {
	var m haMessage
	if json.Unmarshal(data, &m) != nil {
		return
	}
	switch m.Type {
	case "result", "pong":
		c.mu.Lock()
		ch := c.pending[m.ID]
		delete(c.pending, m.ID)
		c.mu.Unlock()
		if ch != nil {
			ch <- m
		}
	case "event":
		if c.onEvent != nil {
			c.onEvent(m.Event)
		}
	}
}

// errClosed says the connection ended while waiting for a result.
var errClosed = errors.New("connection to Home Assistant closed")

// call sends a command and waits for its result.
func (c *haConn) call(ctx context.Context, msg map[string]any) (json.RawMessage, error) {
	ch := make(chan haMessage, 1)
	c.writeMu.Lock()
	c.nextID++
	id := c.nextID
	c.mu.Lock()
	if c.pending == nil {
		c.mu.Unlock()
		c.writeMu.Unlock()
		return nil, errClosed
	}
	c.pending[id] = ch
	c.mu.Unlock()
	out := make(map[string]any, len(msg)+1)
	for k, v := range msg {
		out[k] = v
	}
	out["id"] = id
	b, err := json.Marshal(out)
	if err == nil {
		// Not the caller's context: a write cancelled midway closes the connection.
		wctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
		err = c.ws.Write(wctx, websocket.MessageText, b)
		cancel()
	}
	c.writeMu.Unlock()
	if err != nil {
		c.forget(id)
		return nil, err
	}
	select {
	case r := <-ch:
		if r.Type == "pong" || r.Success {
			return r.Result, nil
		}
		if r.Error != nil {
			return nil, r.Error
		}
		return nil, &haError{Code: "unknown_error", Message: "command failed"}
	case <-c.done:
		return nil, errClosed
	case <-ctx.Done():
		c.forget(id)
		return nil, ctx.Err()
	}
}

func (c *haConn) forget(id int64) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}

// callInto sends a command without arguments and decodes its result into v.
func (c *haConn) callInto(ctx context.Context, typ string, v any) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	res, err := c.call(ctx, map[string]any{"type": typ})
	if err != nil {
		return fmt.Errorf("%s: %w", typ, err)
	}
	if err := json.Unmarshal(res, v); err != nil {
		return fmt.Errorf("%s: %w", typ, err)
	}
	return nil
}

func (c *haConn) close() { _ = c.ws.CloseNow() }

// ---- bridge ----------------------------------------------------------------

// sink receives the bridge's reports; *pluginsdk.Client implements it.
type sink interface {
	UpsertDevice(d pluginsdk.Device) error
	RemoveDevice(extID string) error
	State(extCapID string, avail pluginsdk.Availability, reported any) error
	Logf(level, format string, args ...any)
}

// sentState is the last state reported for a capability.
type sentState struct {
	avail    pluginsdk.Availability
	reported string
}

// bridge mirrors one HA instance: it keeps a connection (reconnecting with
// backoff), imports the registries, forwards state changes and executes
// commands.
//
// Locking: outMu serializes all reports to the core and guards devices and
// sent; mu guards the rest. outMu is taken before mu. State events are
// collected in pending (latest per entity) and flushed after coalesce;
// while an import runs (importing) they wait, so a snapshot never
// overwrites a newer event. Applying events received before the snapshot
// after it is harmless: the last event of an entity is its latest state.
type bridge struct {
	out        sink
	httpClient *http.Client
	now        func() time.Time // time.Now; tests replace it

	// Timing; tests shorten them.
	minBackoff, maxBackoff time.Duration
	coalesce               time.Duration // state events per entity within this window are merged
	debounce               time.Duration // registry events within this window lead to one re-import
	stableAfter            time.Duration // a session up this long after its import resets the backoff

	// stateFile persists the external IDs of the devices reported to the
	// core, so devices deleted in HA while the plugin was not running are
	// removed after the next import; "" disables it.
	stateFile string

	outMu   sync.Mutex
	devices map[string]pluginsdk.Device // last reported, by external ID
	sent    map[string]sentState        // by entity ID

	mu        sync.Mutex
	cfg       config
	changed   chan struct{}                   // closed when url or token change
	conn      *haConn                         // nil while disconnected
	caps      map[string]pluginsdk.Capability // by entity ID, from the last import
	pending   map[string]*State               // state events to flush; nil value: entity removed
	importing bool
	flushSig  chan struct{}
	reimport  chan struct{} // re-import on the current connection (registry events, excluded domains changed)
}

func newBridge(out sink) *bridge {
	return &bridge{out: out, httpClient: &http.Client{Timeout: snapshotTimeout}, now: time.Now,
		minBackoff: time.Second, maxBackoff: 60 * time.Second, coalesce: 50 * time.Millisecond, debounce: 2 * time.Second,
		stableAfter: 30 * time.Second,
		devices:     map[string]pluginsdk.Device{}, sent: map[string]sentState{},
		changed: make(chan struct{}), caps: map[string]pluginsdk.Capability{}, pending: map[string]*State{},
		flushSig: make(chan struct{}, 1), reimport: make(chan struct{}, 1)}
}

// applyConfig sets a new configuration. The mode applies at once; a new URL
// or token reconnects.
func (b *bridge) applyConfig(raw json.RawMessage) error {
	cfg, err := parseConfig(raw)
	if err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	switch {
	case cfg.URL != b.cfg.URL || cfg.Token != b.cfg.Token:
		close(b.changed)
		b.changed = make(chan struct{})
	case !reflect.DeepEqual(cfg.exclude, b.cfg.exclude):
		notify(b.reimport)
	}
	b.cfg = cfg
	return nil
}

func (b *bridge) config() (config, <-chan struct{}) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg, b.changed
}

// run keeps a connection to HA until ctx ends. Failed attempts are retried
// with exponential backoff (minBackoff … maxBackoff), a rejected token only
// after maxBackoff; a configuration change retries at once.
func (b *bridge) run(ctx context.Context) {
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); b.flushLoop(ctx) }()
	defer wg.Wait()

	delay := b.minBackoff
	unauthorizedLogged := false
	for ctx.Err() == nil {
		cfg, changed := b.config()
		if cfg.URL == "" { // not configured yet
			select {
			case <-ctx.Done():
			case <-changed:
			}
			continue
		}
		sctx, cancel := context.WithCancel(ctx)
		go func() {
			select {
			case <-changed:
				cancel()
			case <-sctx.Done():
			}
		}()
		importedAt, err := b.session(sctx, cfg)
		cancel()
		if ctx.Err() != nil {
			return // shutting down: the core marks the capabilities unavailable itself
		}
		b.disconnected()
		// Only a session that imported and then stayed up resets the
		// backoff; one failing during subscribe or import (a non-admin user,
		// a flapping HA) keeps backing off.
		if !importedAt.IsZero() && time.Since(importedAt) >= b.stableAfter {
			delay = b.minBackoff
			unauthorizedLogged = false
		}
		wait := delay
		var he *haError
		select {
		case <-changed:
			wait = 0
			unauthorizedLogged = false
		default:
			switch {
			case errors.Is(err, errAuthInvalid):
				wait = b.maxBackoff
				b.out.Logf("error", "Home Assistant rejected the access token (auth_invalid); retrying in %s", wait)
			case errors.As(err, &he) && he.Code == "unauthorized":
				level := "warn"
				if !unauthorizedLogged {
					level, unauthorizedLogged = "error", true
				}
				b.out.Logf(level, "Home Assistant refused the registry (%v): HA-Benutzer braucht Admin-Rechte "+
					"(the HA user needs administrator rights); retrying in %s", err, wait)
			default:
				b.out.Logf("warn", "connection to Home Assistant failed: %v; retrying in %s", err, wait)
			}
			delay = min(delay*2, b.maxBackoff)
		}
		if wait > 0 {
			t := time.NewTimer(wait)
			select {
			case <-ctx.Done():
			case <-changed:
			case <-t.C:
			}
			t.Stop()
		}
	}
}

// session connects, imports and then serves the connection until it fails
// or ctx ends. importedAt is when the first import completed (zero if it
// did not).
func (b *bridge) session(ctx context.Context, cfg config) (importedAt time.Time, err error) {
	c, err := dialHA(ctx, cfg.URL, cfg.Token)
	if err != nil {
		return time.Time{}, err
	}
	defer func() {
		c.close()
		<-c.done
	}()
	timer := time.AfterFunc(time.Hour, func() { notify(b.reimport) })
	timer.Stop()
	defer timer.Stop()
	c.onEvent = func(raw json.RawMessage) { b.handleEvent(raw, timer) }
	// Hold state events back from the first event on until the import is
	// done (importAll clears the flag; disconnected does on failure).
	b.mu.Lock()
	b.importing = true
	b.mu.Unlock()
	drain(b.reimport) // the first import covers whatever was requested before
	go c.readLoop()

	for _, et := range eventTypes {
		if _, err := c.call(ctx, map[string]any{"type": "subscribe_events", "event_type": et}); err != nil {
			return time.Time{}, fmt.Errorf("subscribe %s: %w", et, err)
		}
	}
	b.mu.Lock()
	b.conn = c
	b.mu.Unlock()
	if err := b.importAll(ctx, c, cfg.exclude); err != nil {
		return time.Time{}, err
	}
	importedAt = time.Now()
	b.out.Logf("info", "connected to Home Assistant %s at %s", c.haVersion, cfg.URL)

	ping := time.NewTicker(pingInterval)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return importedAt, ctx.Err()
		case <-c.done:
			return importedAt, c.err
		case <-b.reimport:
			cfg, _ := b.config()
			if err := b.importAll(ctx, c, cfg.exclude); err != nil {
				return importedAt, err
			}
		case <-ping.C:
			pctx, cancel := context.WithTimeout(ctx, pingTimeout)
			_, err := c.call(pctx, map[string]any{"type": "ping"})
			cancel()
			if err != nil {
				return importedAt, fmt.Errorf("ping: %w", err)
			}
		}
	}
}

func notify(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func drain(ch chan struct{}) {
	select {
	case <-ch:
	default:
	}
}

// handleEvent runs on the read goroutine and must not block.
func (b *bridge) handleEvent(raw json.RawMessage, reimport *time.Timer) {
	var ev struct {
		EventType string `json:"event_type"`
		Data      struct {
			EntityID string `json:"entity_id"`
			NewState *State `json:"new_state"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &ev) != nil {
		return
	}
	switch ev.EventType {
	case "state_changed":
		if ev.Data.EntityID == "" {
			return
		}
		b.mu.Lock()
		b.pending[ev.Data.EntityID] = ev.Data.NewState
		b.mu.Unlock()
		notify(b.flushSig)
	case "device_registry_updated", "entity_registry_updated", "area_registry_updated", "floor_registry_updated":
		reimport.Reset(b.debounce)
	}
}

// flushLoop reports pending state events coalesce after the first one.
func (b *bridge) flushLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-b.flushSig:
		}
		t := time.NewTimer(b.coalesce)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
		b.flush()
	}
}

func (b *bridge) flush() {
	b.outMu.Lock()
	defer b.outMu.Unlock()
	b.mu.Lock()
	if b.importing || len(b.pending) == 0 {
		b.mu.Unlock()
		return
	}
	pending, caps := b.pending, b.caps
	b.pending = map[string]*State{}
	b.mu.Unlock()
	for id, st := range pending {
		if _, known := caps[id]; !known {
			continue
		}
		if st == nil { // entity removed; the registry event re-imports
			b.sendState(id, pluginsdk.Unavailable, nil)
			continue
		}
		avail, rep := MapState(domainOf(id), st)
		b.sendState(id, avail, rep)
	}
}

// sendState reports a state unless it equals the last one; outMu held.
func (b *bridge) sendState(id string, avail pluginsdk.Availability, rep map[string]any) {
	var raw json.RawMessage
	if rep != nil {
		var err error
		if raw, err = json.Marshal(rep); err != nil {
			return
		}
	}
	s := sentState{avail, string(raw)}
	if prev, ok := b.sent[id]; ok && prev == s {
		return
	}
	var err error
	if raw == nil {
		err = b.out.State(id, avail, nil)
	} else {
		err = b.out.State(id, avail, raw)
	}
	if err == nil {
		b.sent[id] = s
	}
}

// importAll reads the registries and states and reports what changed:
// new or changed devices, removed devices and every capability's state.
// Entities of excluded domains are left out.
func (b *bridge) importAll(ctx context.Context, c *haConn, exclude map[string]bool) error {
	b.mu.Lock()
	b.importing = true
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		b.importing = false
		b.mu.Unlock()
		notify(b.flushSig)
	}()
	var (
		areas    []Area
		devices  []HADevice
		entities []Entity
		states   []State
	)
	for _, r := range []struct {
		typ string
		v   any
	}{
		{"config/area_registry/list", &areas},
		{"config/device_registry/list", &devices},
		{"config/entity_registry/list", &entities},
		{"get_states", &states},
	} {
		if err := c.callInto(ctx, r.typ, r.v); err != nil {
			return err
		}
	}
	// Floors exist since HA 2024.4; an older HA answers with an error
	// result: then there are simply no floors.
	var floors []Floor
	if err := c.callInto(ctx, "config/floor_registry/list", &floors); err != nil {
		var he *haError
		if !errors.As(err, &he) {
			return err
		}
		floors = nil
	}
	if len(exclude) > 0 {
		kept := entities[:0]
		for _, e := range entities {
			if !exclude[domainOf(e.EntityID)] {
				kept = append(kept, e)
			}
		}
		entities = kept
	}
	mapped := MapRegistry(areas, floors, devices, entities, states)
	stateByID := make(map[string]*State, len(states))
	for i := range states {
		stateByID[states[i].EntityID] = &states[i]
	}

	b.outMu.Lock()
	defer b.outMu.Unlock()
	caps := make(map[string]pluginsdk.Capability, len(entities))
	seen := make(map[string]bool, len(mapped))
	for _, d := range mapped {
		seen[d.ExternalID] = true
		for _, cp := range d.Capabilities {
			caps[cp.ExternalID] = cp
		}
		if prev, ok := b.devices[d.ExternalID]; ok && reflect.DeepEqual(prev, d) {
			continue
		}
		if err := b.out.UpsertDevice(d); err != nil {
			return fmt.Errorf("report device %s: %w", d.ExternalID, err)
		}
		b.devices[d.ExternalID] = d
	}
	// Devices reported before (in this process or, through stateFile, an
	// earlier one) that HA no longer has are removed. An empty registry is
	// taken for a glitch, not for "delete everything".
	if len(mapped) == 0 && len(b.devices) > 0 {
		b.out.Logf("warn", "Home Assistant returned no devices; keeping the %d known ones", len(b.devices))
	} else {
		for id := range b.devices {
			if seen[id] {
				continue
			}
			if err := b.out.RemoveDevice(id); err != nil {
				return fmt.Errorf("remove device %s: %w", id, err)
			}
			delete(b.devices, id)
		}
	}
	// Forget what was sent for entities that are gone (removed, disabled), so
	// their state is reported again should they come back.
	for id := range b.sent {
		if _, ok := caps[id]; !ok {
			delete(b.sent, id)
		}
	}
	b.mu.Lock()
	b.caps = caps
	b.mu.Unlock()
	for _, d := range mapped {
		for _, cp := range d.Capabilities {
			avail, rep := MapState(domainOf(cp.ExternalID), stateByID[cp.ExternalID])
			b.sendState(cp.ExternalID, avail, rep)
		}
	}
	if err := b.saveKnown(); err != nil {
		b.out.Logf("warn", "cannot store the known devices: %v", err)
	}
	return nil
}

// knownDevices is the content of stateFile.
type knownDevices struct {
	Devices []string `json:"devices"` // external IDs, sorted
}

// loadKnown reads stateFile: the devices an earlier run reported. They are
// entered without details, so the first import reports every device again
// and removes those HA no longer has. Call before run.
func (b *bridge) loadKnown() {
	if b.stateFile == "" {
		return
	}
	raw, err := os.ReadFile(b.stateFile)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	var k knownDevices
	if err == nil {
		err = json.Unmarshal(raw, &k)
	}
	if err != nil {
		b.out.Logf("warn", "ignoring the stored known devices: %v", err)
		return
	}
	b.outMu.Lock()
	defer b.outMu.Unlock()
	for _, id := range k.Devices {
		if _, ok := b.devices[id]; !ok && id != "" {
			b.devices[id] = pluginsdk.Device{ExternalID: id}
		}
	}
}

// saveKnown writes the reported devices to stateFile atomically (temporary
// file, then rename); outMu held.
func (b *bridge) saveKnown() error {
	if b.stateFile == "" {
		return nil
	}
	k := knownDevices{Devices: make([]string, 0, len(b.devices))}
	for id := range b.devices {
		k.Devices = append(k.Devices, id)
	}
	sort.Strings(k.Devices)
	raw, err := json.Marshal(k)
	if err != nil {
		return err
	}
	if old, err := os.ReadFile(b.stateFile); err == nil && bytes.Equal(old, raw) {
		return nil
	}
	tmp, err := os.CreateTemp(filepath.Dir(b.stateFile), ".known-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after the rename
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), b.stateFile)
}

// disconnected marks every capability unavailable and drops pending events.
func (b *bridge) disconnected() {
	b.outMu.Lock()
	defer b.outMu.Unlock()
	b.mu.Lock()
	b.conn = nil
	b.pending = map[string]*State{}
	b.importing = false
	caps := b.caps
	b.mu.Unlock()
	for id := range caps {
		b.sendState(id, pluginsdk.Unavailable, nil)
	}
}

// command executes a command as an HA service call; only in mode control.
func (b *bridge) command(ctx context.Context, extCapID, name string, args map[string]any) error {
	b.mu.Lock()
	mode, conn := b.cfg.Mode, b.conn
	_, known := b.caps[extCapID]
	b.mu.Unlock()
	if mode != modeControl {
		return pluginsdk.Errorf("read_only", "the Home Assistant bridge is in read-only mode")
	}
	if !known {
		return pluginsdk.Errorf("unknown_capability", "unknown entity %s", extCapID)
	}
	call, err := buildServiceCall(extCapID, name, args)
	if err != nil {
		return err
	}
	if conn == nil {
		return pluginsdk.ErrUnavailable
	}
	_, err = conn.call(ctx, call.message())
	var he *haError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &he):
		return pluginsdk.Errorf("service_failed", "%s.%s: %s", call.Domain, call.Service, he.Message)
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	}
	return pluginsdk.ErrUnavailable
}

// snapshot fetches a camera image through HA's camera proxy.
func (b *bridge) snapshot(ctx context.Context, extCapID string) ([]byte, string, error) {
	b.mu.Lock()
	cfg := b.cfg
	cp, known := b.caps[extCapID]
	b.mu.Unlock()
	if !known {
		return nil, "", pluginsdk.Errorf("unknown_capability", "unknown entity %s", extCapID)
	}
	if cp.Type != pluginsdk.TypeCamera {
		return nil, "", pluginsdk.Errorf("unsupported", "%s is not a camera", extCapID)
	}
	ctx, cancel := context.WithTimeout(ctx, snapshotTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cfg.URL+"/api/camera_proxy/"+url.PathEscape(extCapID), nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Authorization", "Bearer "+cfg.Token)
	resp, err := b.httpClient.Do(req)
	if err != nil {
		return nil, "", pluginsdk.ErrUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", pluginsdk.Errorf("snapshot_failed", "Home Assistant answered HTTP %d", resp.StatusCode)
	}
	mt, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || !strings.HasPrefix(mt, "image/") {
		return nil, "", pluginsdk.Errorf("snapshot_failed", "unexpected content type %q", resp.Header.Get("Content-Type"))
	}
	img, err := io.ReadAll(io.LimitReader(resp.Body, pluginsdk.MaxSnapshotSize+1))
	if err != nil {
		return nil, "", pluginsdk.ErrUnavailable
	}
	if len(img) > pluginsdk.MaxSnapshotSize {
		return nil, "", pluginsdk.Errorf("snapshot_too_large", "snapshot exceeds %d bytes", pluginsdk.MaxSnapshotSize)
	}
	return img, mt, nil
}
