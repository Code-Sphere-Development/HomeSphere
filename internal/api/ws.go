package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"smarthome/internal/calendar"
	"smarthome/internal/devices"
	"smarthome/internal/events"
	"smarthome/internal/health"
	"smarthome/internal/identity"
	"smarthome/internal/notify"
	"smarthome/internal/policy"
	"smarthome/internal/tasks"
)

// WebSocket limits and intervals.
const (
	wsMaxMessage   = 64 << 10 // bytes of an inbound message
	wsMaxSubscribe = 5000     // capability IDs per subscribe/unsubscribe
	// wsCoalesce: at most one state message per capability in this time,
	// the last state wins (Review Focus 3); also the debounce of access
	// re-evaluations.
	wsCoalesce = 100 * time.Millisecond
	// wsSlowConsumer: a client that cannot take messages for this long is
	// disconnected.
	wsSlowConsumer = 5 * time.Second
	wsPingInterval = 30 * time.Second
	wsPingTimeout  = 10 * time.Second
	// wsRecheck: how often the session or token of a connection is checked
	// (revocations publish no event).
	wsRecheck = 5 * time.Second
	// wsShutdownWait bounds how long closing all connections waits for
	// their run loops to end.
	wsShutdownWait = 5 * time.Second
	wsSendQueue    = 256 // messages waiting for the writer
	wsBacklog      = 256 // non-state messages waiting for a full queue
	// wsEventBuffer: bus events waiting for the connection. If it
	// overflows, events are lost (the bus never blocks); the run loop
	// notices that by the subscription's drop counter and resynchronizes
	// (see resync).
	wsEventBuffer = 1024
	// wsHealthDebounce: a health change is summarized this much later, once
	// for a burst of changes.
	wsHealthDebounce = time.Second
)

// wsHub tracks the open connections so shutdown can close them
// (http.Server does not track hijacked connections) and wait for their run
// loops, which use the store, to end.
type wsHub struct {
	mu     sync.Mutex
	conns  map[wsStopper]struct{}
	closed bool
	active sync.WaitGroup // one per connection until its handler returns
}

// wsStopper is an open WebSocket connection the hub can tell to close
// (state connections and camera streams).
type wsStopper interface {
	stop(code websocket.StatusCode, reason string)
}

func newWSHub() *wsHub { return &wsHub{conns: map[wsStopper]struct{}{}} }

// add registers c; false once the hub is closed.
func (h *wsHub) add(c wsStopper) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return false
	}
	h.conns[c] = struct{}{}
	h.active.Add(1)
	return true
}

// remove unregisters c once its handler is done.
func (h *wsHub) remove(c wsStopper) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.conns, c)
	h.active.Done()
}

// count is the number of connections whose handler has not returned.
func (h *wsHub) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.conns)
}

// closeAll tells every connection to close with 1001, refuses new ones and
// waits up to wsShutdownWait for their run loops to end.
func (h *wsHub) closeAll() {
	h.mu.Lock()
	h.closed = true
	conns := make([]wsStopper, 0, len(h.conns))
	for c := range h.conns {
		conns = append(conns, c)
	}
	h.mu.Unlock()
	for _, c := range conns {
		c.stop(websocket.StatusGoingAway, "server shutting down")
	}
	done := make(chan struct{})
	go func() { h.active.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(wsShutdownWait):
		slog.Warn("api: websocket connections still open after shutdown wait", "count", h.count())
	}
}

// Messages.

type wsInbound struct {
	ID            json.RawMessage `json:"id"`
	Type          string          `json:"type"`
	CapabilityIDs []string        `json:"capability_ids"`
}

type wsState struct {
	Type               string          `json:"type"`
	CapabilityID       string          `json:"capability_id"`
	DeviceID           string          `json:"device_id"`
	Availability       string          `json:"availability"`
	AvailabilityReason string          `json:"availability_reason,omitempty"`
	Reported           json.RawMessage `json:"reported"`
	ReportedAt         *time.Time      `json:"reported_at,omitempty"`
	Desired            json.RawMessage `json:"desired"`
	Pending            bool            `json:"pending"`
}

func encodeState(ev devices.StateEvent) []byte {
	st := viewState(ev.State)
	b, _ := json.Marshal(wsState{Type: "state", CapabilityID: ev.CapabilityID, DeviceID: ev.DeviceID,
		Availability: st.Availability, AvailabilityReason: st.AvailabilityReason, Reported: st.Reported, ReportedAt: st.ReportedAt, Desired: st.Desired, Pending: st.Pending})
	return b
}

// wsDeviceEvent is one occurrence of an event capability (a button press).
type wsDeviceEvent struct {
	Type         string    `json:"type"`
	CapabilityID string    `json:"capability_id"`
	DeviceID     string    `json:"device_id"`
	Event        string    `json:"event"`
	Seq          int64     `json:"seq"`
	At           time.Time `json:"at"`
}

// encodeNotification is the "notification" message: the added or updated
// center entry, or (no entry) a read/acknowledge change after which the
// client reloads; unread is the user's unread count. (A lost event is
// covered by resync: its access_changed makes the client reload the
// center, too.)
func encodeNotification(ne notify.Event) []byte {
	return encode(struct {
		Type         string        `json:"type"`
		Notification *notify.Entry `json:"notification,omitempty"`
		Unread       int           `json:"unread"`
	}{"notification", ne.Entry, ne.Unread})
}

func encode(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

// idOrNull echoes a request ID (null if there was none).
func idOrNull(id json.RawMessage) json.RawMessage {
	if len(id) == 0 {
		return json.RawMessage("null")
	}
	return id
}

// visibleCap is what a connection may see of a capability.
type visibleCap struct {
	deviceID string
	level    policy.Level
	isGroup  bool
}

// wsPending is a state waiting to be sent. For a group, the state is
// derived for the connection's actor when it is sent.
type wsPending struct {
	ev    devices.StateEvent
	group bool
}

// wsConn is one WebSocket connection. Everything but the channels and the
// close state is owned by the run loop.
type wsConn struct {
	s      *server
	conn   *websocket.Conn
	actor  policy.Actor
	cookie string // session token (sessions)
	bearer string // API token (tokens)

	loopCtx  context.Context // ends the run loop and the writer
	loopStop context.CancelFunc
	out      chan []byte
	inbound  chan []byte

	closeMu     sync.Mutex
	closeCode   websocket.StatusCode
	closeReason string

	// Run loop state.
	visible   map[string]visibleCap // capability ID → device and level (Level ≥ View)
	ancestors map[string][]string   // member capability → groups containing it
	subs      map[string]bool
	pending   map[string]wsPending // coalesced, not yet sent
	lastSent  map[string]time.Time
	lastGroup map[string]string // last group state message sent, per group
	backlog   [][]byte          // non-state messages the queue could not take
	fullSince time.Time
	reeval    bool
	dropped   uint64          // the subscription's drop count at the last resync
	resyncing bool            // evaluate announces access_changed unconditionally
	changed   map[string]bool // device IDs reported changed since the last evaluation
	flush     *time.Timer
	flushAt   time.Time
	boundary  Timer
	// health: the debounce timer of the health summary (armed while
	// healthDue), lastHealth the summary last sent (or the one at connect).
	health     *time.Timer
	healthDue  bool
	lastHealth string
}

// stop ends the connection with code (the first reason wins).
func (c *wsConn) stop(code websocket.StatusCode, reason string) {
	c.closeMu.Lock()
	if c.closeReason == "" {
		c.closeCode, c.closeReason = code, reason
	}
	c.closeMu.Unlock()
	c.loopStop()
}

// serveWS upgrades to a WebSocket that delivers the state of subscribed
// capabilities the actor can see (sessions and API tokens; the Origin was
// checked by originCheck).
func (s *server) serveWS(w http.ResponseWriter, r *http.Request) {
	a := authFrom(r.Context())
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true, // originCheck allowed the Origin (own host or allowed_origins)
	})
	if err != nil {
		return // Accept has answered
	}
	conn.SetReadLimit(wsMaxMessage)
	c := &wsConn{s: s, conn: conn, actor: a.actor, cookie: a.token,
		out: make(chan []byte, wsSendQueue), inbound: make(chan []byte),
		subs: map[string]bool{}, pending: map[string]wsPending{}, lastSent: map[string]time.Time{},
		lastGroup: map[string]string{}, changed: map[string]bool{}}
	if a.session == nil {
		c.cookie = ""
		c.bearer, _ = bearerToken(r)
	}
	c.loopCtx, c.loopStop = context.WithCancel(context.Background())
	if !s.ws.add(c) {
		c.loopStop()
		_ = conn.Close(websocket.StatusGoingAway, "server shutting down")
		return
	}
	defer s.ws.remove(c)
	c.run()
}

func (c *wsConn) run() {
	ioCtx, ioStop := context.WithCancel(context.Background())
	defer ioStop()
	sub := c.s.deps.Bus.SubscribeWithStats(c.s.wsBuffer,
		events.KindState, events.KindDeviceEvent, events.KindPolicyChanged, events.KindDeviceChanged, events.KindHealth,
		events.KindNotification, events.KindAppsChanged, events.KindMarketChanged, events.KindTasksChanged,
		events.KindCalendarsChanged)
	defer sub.Cancel()

	var wg sync.WaitGroup
	wg.Go(func() { c.readLoop(ioCtx) })
	var writer sync.WaitGroup
	writer.Go(func() { c.writeLoop(ioCtx) })
	wg.Go(func() { c.pingLoop(ioCtx) })

	c.flush = time.NewTimer(time.Hour)
	c.flush.Stop()
	defer c.flush.Stop()
	c.health = time.NewTimer(time.Hour)
	c.health.Stop()
	defer c.health.Stop()
	defer func() {
		if c.boundary != nil {
			c.boundary.Stop()
		}
	}()
	if c.evaluate(false) {
		// Only changes are pushed: the client reads the state with GET /health.
		if msg, ok := c.healthMessage(); ok {
			c.lastHealth = string(msg)
		}
		c.loop(sub)
	}

	c.loopStop()
	writer.Wait()
	c.closeMu.Lock()
	code, reason := c.closeCode, c.closeReason
	c.closeMu.Unlock()
	if reason == "" {
		code, reason = websocket.StatusNormalClosure, ""
	}
	_ = c.conn.Close(code, reason)
	ioStop()
	wg.Wait()
}

func (c *wsConn) loop(sub *events.Subscription) {
	recheck := time.NewTicker(wsRecheck)
	defer recheck.Stop()
	for {
		var boundary <-chan time.Time
		if c.boundary != nil {
			boundary = c.boundary.C()
		}
		select {
		case <-c.loopCtx.Done():
			return
		case ev, ok := <-sub.C:
			if !ok {
				c.stop(websocket.StatusInternalError, "event subscription ended")
				return
			}
			if c.s.wsEventHook != nil {
				c.s.wsEventHook(ev)
			}
			c.handleEvent(ev)
			if !c.resyncIfDropped(sub) {
				return
			}
		case raw := <-c.inbound:
			c.handleRequest(raw)
		case <-c.flush.C:
			c.flushAt = time.Time{}
			if !c.onFlush() {
				return
			}
		case <-c.health.C:
			c.healthDue = false
			if msg, ok := c.healthMessage(); ok && string(msg) != c.lastHealth {
				c.lastHealth = string(msg)
				c.sendControl(msg)
			}
		case <-boundary:
			c.boundary = nil
			if !c.evaluate(true) {
				return
			}
		case <-recheck.C:
			if !c.credentialsValid() || !c.resyncIfDropped(sub) {
				return
			}
		}
	}
}

// resyncIfDropped resynchronizes the connection if its subscription lost
// events since the last check (see resync). It returns false if the
// connection was closed.
func (c *wsConn) resyncIfDropped(sub *events.Subscription) bool {
	if sub.Dropped() == c.dropped {
		return true
	}
	return c.resync(sub)
}

// resync recovers from lost bus events: a lost KindPolicyChanged would
// leave the visible set stale (state of revoked capabilities would keep
// flowing), a lost state the client's view outdated. The events still
// buffered are older than what is read now and are discarded; access is
// re-evaluated and access_changed is sent unconditionally (the client
// reloads its devices, covering lost device_changed events); the current
// state of every subscribed capability still visible is queued again. It
// returns false if the connection was closed.
func (c *wsConn) resync(sub *events.Subscription) bool {
	for drained := false; !drained; {
		select {
		case _, ok := <-sub.C:
			if !ok {
				c.stop(websocket.StatusInternalError, "event subscription ended")
				return false
			}
		default:
			drained = true
		}
	}
	c.dropped = sub.Dropped()
	slog.Warn("api: websocket missed events, resynchronizing", "dropped_total", c.dropped)
	c.resyncing = true
	ok := c.evaluate(true) // groups are queued by evaluate
	c.resyncing = false
	if !ok {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for id := range c.subs {
		v := c.visible[id]
		if v.isGroup {
			continue
		}
		st, err := c.s.deps.Devices.State(ctx, id)
		if err != nil {
			if !errors.Is(err, devices.ErrNotFound) {
				slog.Error("api: websocket resync state failed", "err", err)
			}
			continue
		}
		c.queueState(devices.StateEvent{CapabilityID: id, DeviceID: v.deviceID, State: st})
	}
	return true
}

// readLoop passes inbound text messages to the run loop.
func (c *wsConn) readLoop(ctx context.Context) {
	for {
		typ, data, err := c.conn.Read(ctx)
		if err != nil {
			if websocket.CloseStatus(err) == -1 && c.loopCtx.Err() == nil {
				slog.Debug("api: websocket read", "err", err)
			}
			c.stop(websocket.StatusNormalClosure, "connection closed")
			return
		}
		if typ != websocket.MessageText {
			c.stop(websocket.StatusUnsupportedData, "text messages only")
			return
		}
		select {
		case c.inbound <- data:
		case <-c.loopCtx.Done():
			return
		}
	}
}

// writeLoop sends queued messages; a client that does not take a message
// within wsSlowConsumer is disconnected.
func (c *wsConn) writeLoop(ctx context.Context) {
	for {
		select {
		case <-c.loopCtx.Done():
			return
		case msg := <-c.out:
			wctx, cancel := context.WithTimeout(ctx, c.s.wsSlow)
			err := c.conn.Write(wctx, websocket.MessageText, msg)
			cancel()
			if err != nil {
				c.stop(websocket.StatusPolicyViolation, "slow consumer")
				return
			}
		}
	}
}

func (c *wsConn) pingLoop(ctx context.Context) {
	t := time.NewTicker(wsPingInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.loopCtx.Done():
			return
		case <-t.C:
			pctx, cancel := context.WithTimeout(ctx, wsPingTimeout)
			err := c.conn.Ping(pctx)
			cancel()
			if err != nil {
				c.stop(websocket.StatusGoingAway, "ping timeout")
				return
			}
		}
	}
}

// credentialsValid checks that the session or token the connection was
// opened with still holds (revoked sessions, deleted tokens, disabled
// users); otherwise the connection is closed (1008).
func (c *wsConn) credentialsValid() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	reason, err := c.s.credentialsEnded(ctx, c.cookie, c.bearer)
	if err != nil {
		slog.Error("api: websocket credential check failed", "err", err)
		c.stop(websocket.StatusInternalError, "internal error")
		return false
	}
	if reason != "" {
		c.stop(websocket.StatusPolicyViolation, reason)
		return false
	}
	return true
}

// credentialsEnded checks the session cookie or API token a long-lived
// connection was opened with: reason is non-empty if it no longer holds
// (revoked session, deleted token, disabled user).
func (s *server) credentialsEnded(ctx context.Context, cookie, bearer string) (reason string, err error) {
	switch {
	case cookie != "":
		_, _, _, err = s.deps.Identity.ValidateSession(ctx, cookie, s.sessionLifetime(ctx))
		if errors.Is(err, identity.ErrSessionInvalid) {
			return "session ended", nil
		}
	case bearer != "" && s.deps.Tokens != nil:
		var info *authInfo
		info, err = s.tokenAuth(ctx, bearer)
		if err == nil && info == nil {
			return "token no longer valid", nil
		}
	}
	return "", err
}

// evaluate recomputes what the connection may see (through
// devices.Registry, groups visible iff a member is) and re-arms the
// boundary timer. Subscriptions to capabilities no longer visible are
// dropped. If notify, a change of visibility or level is announced with
// access_changed, changed visible devices with device_changed. It returns
// false if the connection was closed.
func (c *wsConn) evaluate(notify bool) bool {
	c.reeval = false
	if !c.credentialsValid() {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	list, err := c.s.deps.Devices.ListVisible(ctx, c.actor)
	if errors.Is(err, identity.ErrNotFound) {
		c.stop(websocket.StatusPolicyViolation, "user deleted")
		return false
	}
	if err != nil {
		slog.Error("api: websocket access evaluation failed", "err", err)
		c.stop(websocket.StatusInternalError, "internal error")
		return false
	}
	vis := map[string]visibleCap{}
	for _, d := range list {
		for _, cp := range d.Capabilities {
			vis[cp.ID] = visibleCap{deviceID: d.ID, level: cp.Level, isGroup: d.IsGroup}
		}
	}
	anc, err := c.s.deps.Devices.GroupAncestors(ctx)
	if err != nil {
		slog.Error("api: websocket group lookup failed", "err", err)
		c.stop(websocket.StatusInternalError, "internal error")
		return false
	}
	c.ancestors = anc
	accessChanged := len(vis) != len(c.visible)
	for id, v := range vis {
		if old, ok := c.visible[id]; !ok || old != v {
			accessChanged = true
		}
	}
	devicesBefore := c.visibleDevices()
	c.visible = vis
	for id := range c.subs {
		if _, ok := vis[id]; !ok {
			delete(c.subs, id)
			delete(c.pending, id)
			delete(c.lastSent, id)
			delete(c.lastGroup, id)
		}
	}
	// A group's state as this actor sees it may have changed with access.
	for id := range c.subs {
		if vis[id].isGroup {
			c.queueGroup(id)
		}
	}
	if notify {
		if accessChanged || c.resyncing {
			c.sendControl(encode(map[string]string{"type": "access_changed"}))
		}
		devicesAfter := c.visibleDevices()
		for id := range c.changed {
			if devicesBefore[id] || devicesAfter[id] {
				c.sendControl(encode(map[string]string{"type": "device_changed", "device_id": id}))
			}
		}
	}
	clear(c.changed)
	c.armBoundary()
	// Access or the admin flag may have changed what the health summary
	// counts: recompute it (debounced).
	if notify {
		c.scheduleHealth()
	}
	return true
}

// scheduleHealth recomputes the health summary after wsHealthDebounce
// (sent only if it changed), once for a burst of triggers.
func (c *wsConn) scheduleHealth() {
	if c.s.deps.Health == nil || c.healthDue {
		return
	}
	c.healthDue = true
	c.health.Reset(wsHealthDebounce)
}

func (c *wsConn) visibleDevices() map[string]bool {
	out := map[string]bool{}
	for _, v := range c.visible {
		out[v.deviceID] = true
	}
	return out
}

// armBoundary sets the timer to the next instant a grant of the user
// starts or ends (measured on the policy engine's clock).
func (c *wsConn) armBoundary() {
	if c.boundary != nil {
		c.boundary.Stop()
		c.boundary = nil
	}
	if c.actor.UserID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	at, ok := c.s.deps.Engine.NextBoundary(ctx, c.actor.UserID)
	if !ok {
		return
	}
	c.boundary = c.s.deps.NewTimer(max(at.Sub(c.s.deps.Engine.Now()), 0))
}

func (c *wsConn) handleEvent(ev events.Event) {
	switch ev.Kind {
	case events.KindState:
		st, ok := ev.Payload.(devices.StateEvent)
		if !ok {
			return
		}
		if v, ok := c.visible[st.CapabilityID]; ok && c.subs[st.CapabilityID] {
			if v.isGroup {
				c.queueGroup(st.CapabilityID)
			} else {
				c.queueState(st)
			}
		}
		// Groups containing the capability, as this actor sees them.
		for _, g := range c.ancestors[st.CapabilityID] {
			if c.subs[g] {
				c.queueGroup(g)
			}
		}
	case events.KindDeviceEvent:
		// Like a state: only for subscribed capabilities the actor can see.
		// Never coalesced (two presses are two events), sent in order with
		// the other control messages.
		de, ok := ev.Payload.(devices.DeviceEvent)
		if !ok {
			return
		}
		if _, ok := c.visible[de.CapabilityID]; ok && c.subs[de.CapabilityID] {
			c.sendControl(encode(wsDeviceEvent{Type: "device_event", CapabilityID: de.CapabilityID, DeviceID: de.DeviceID,
				Event: de.Event, Seq: de.Seq, At: de.At}))
		}
	case events.KindPolicyChanged:
		// Access is re-evaluated at once: no state may follow a revocation.
		if !c.evaluate(true) {
			return
		}
	case events.KindDeviceChanged:
		if what, ok := ev.Payload.(string); ok {
			kind, id, _ := strings.Cut(what, ":")
			switch kind {
			case "device":
				c.changed[id] = true
			case "capability":
				if v, ok := c.visible[id]; ok {
					c.changed[v.deviceID] = true
				}
			}
		}
		c.scheduleReeval()
	case events.KindAppsChanged:
		// Only a signal: the client reloads its app list, which applies
		// the actor's own access.
		c.sendControl(encode(map[string]string{"type": "apps_changed"}))
	case events.KindMarketChanged:
		// Only a signal, like apps_changed: what changed is read through
		// the marketplace endpoints, which only administrators may use.
		if admin, _ := c.isAdmin(); admin {
			c.sendControl(encode(map[string]string{"type": "market_changed"}))
		}
	case events.KindTasksChanged:
		// Only a signal with the ids of the lists this session may see (or
		// could see until now); the client reloads them with its own level.
		ce, ok := ev.Payload.(tasks.ChangedEvent)
		if !ok {
			return
		}
		if ids := c.visibleTaskLists(ce); len(ids) > 0 {
			c.sendControl(encode(map[string]any{"type": "tasks_changed", "list_ids": ids}))
		}
	case events.KindCalendarsChanged:
		// Like tasks_changed: a signal with the ids of the calendars this
		// session may see (or could see until now).
		ce, ok := ev.Payload.(calendar.ChangedEvent)
		if !ok {
			return
		}
		if ids := c.visibleCalendars(ce); len(ids) > 0 {
			c.sendControl(encode(map[string]any{"type": "calendars_changed", "calendar_ids": ids}))
		}
	case events.KindNotification:
		// Personal: only the connections of the recipient (a session, never
		// an API token) get it.
		ne, ok := ev.Payload.(notify.Event)
		if !ok || c.actor.Kind != policy.ActorUser || c.cookie == "" || ne.UserID != c.actor.UserID {
			return
		}
		c.sendControl(encodeNotification(ne))
	case events.KindHealth:
		// A problem opened or was resolved: the summary as this actor sees
		// it is sent after wsHealthDebounce if it changed.
		if _, ok := ev.Payload.(health.ProblemEvent); ok {
			c.scheduleHealth()
		}
	}
}

// scheduleReeval re-evaluates access after wsCoalesce, once for a burst of
// changes.
func (c *wsConn) scheduleReeval() {
	c.reeval = true
	c.armFlush(wsCoalesce)
}

func (c *wsConn) handleRequest(raw []byte) {
	var req wsInbound
	if err := json.Unmarshal(raw, &req); err != nil {
		c.sendControl(encode(map[string]any{"type": "error", "id": nil, "code": CodeInvalidInput}))
		return
	}
	id := idOrNull(req.ID)
	if (req.Type == "subscribe" || req.Type == "unsubscribe") && len(req.CapabilityIDs) > wsMaxSubscribe {
		c.sendControl(encode(map[string]any{"type": "error", "id": id, "code": CodeInvalidInput}))
		return
	}
	rejected := 0
	switch req.Type {
	case "subscribe":
		var seeds []string
		seeding := map[string]bool{}
		for _, capID := range req.CapabilityIDs {
			v, ok := c.visible[capID]
			if !ok {
				rejected++
				continue
			}
			if v.isGroup && !c.subs[capID] {
				if !seeding[capID] {
					seeding[capID] = true
					seeds = append(seeds, capID)
				}
				continue
			}
			c.subs[capID] = true
		}
		rejected += c.seedGroups(seeds)
	case "unsubscribe":
		for _, capID := range req.CapabilityIDs {
			delete(c.subs, capID)
			delete(c.pending, capID)
			delete(c.lastSent, capID)
			delete(c.lastGroup, capID)
		}
	default:
		c.sendControl(encode(map[string]any{"type": "error", "id": id, "code": CodeInvalidInput}))
		return
	}
	c.sendControl(encode(map[string]any{"type": "ack", "id": id, "rejected": rejected}))
}

// seedGroups subscribes the given visible groups, recording each group as
// the actor sees it now: later messages are sent only when this changes,
// so a hidden member's change never shows, not even as the first message.
// All groups of one subscribe frame are derived in one batch. A group that
// cannot be seeded (gone meanwhile, no visible member, error) is not
// subscribed; it returns how many were rejected.
func (c *wsConn) seedGroups(ids []string) int {
	if len(ids) == 0 {
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	states, err := c.s.deps.Devices.GroupStatesFor(ctx, c.actor, ids)
	if err != nil {
		slog.Error("api: websocket group states failed", "err", err)
		return len(ids)
	}
	rejected := 0
	for _, id := range ids {
		st, ok := states[id]
		if !ok {
			rejected++
			continue
		}
		c.lastGroup[id] = string(encodeState(devices.StateEvent{CapabilityID: id, DeviceID: c.visible[id].deviceID, State: st}))
		c.subs[id] = true
	}
	return rejected
}

// healthMessage is the health summary as the connection's actor sees it
// (administrators: all problems; others: device problems of visible
// capabilities). The administrator flag is read fresh, so a demotion
// takes effect at once.
func (c *wsConn) healthMessage() ([]byte, bool) {
	if c.s.deps.Health == nil {
		return nil, false
	}
	v := health.Viewer{Visible: func(id string) bool { _, ok := c.visible[id]; return ok }}
	admin, ok := c.isAdmin()
	if !ok {
		return nil, false
	}
	v.Admin = admin
	status, n := c.s.deps.Health.Summary(v)
	return encode(map[string]any{"type": "health", "status": status, "problems": n}), true
}

// isAdmin reports whether the connection's actor is an enabled
// administrator, read fresh so a demotion takes effect at once; ok is
// false if the user could not be read. Tokens are never administrators
// here.
func (c *wsConn) isAdmin() (admin, ok bool) {
	if c.actor.Kind != policy.ActorUser {
		return false, true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	u, err := c.s.deps.Identity.GetUser(ctx, c.actor.UserID)
	if err != nil {
		if !errors.Is(err, identity.ErrNotFound) {
			slog.Error("api: websocket admin lookup failed", "err", err)
		}
		return false, false
	}
	return u.IsAdmin && !u.Disabled, true
}

// visibleTaskLists returns the lists of a tasks_changed event the
// connection's user has at least view on, now or (ce.Before) before the
// change. Only sessions get it: the task endpoints are for sessions. The
// user is read afresh, so roles and the disabled flag are current.
func (c *wsConn) visibleTaskLists(ce tasks.ChangedEvent) []string {
	st := c.s.deps.Tasks
	if st == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sub, ok := c.sessionSubject(ctx, "task lists")
	if !ok {
		return nil
	}
	var out []string
	for _, id := range ce.ListIDs {
		lvl, err := st.LevelFor(ctx, sub, id)
		if err != nil && !errors.Is(err, tasks.ErrNotFound) {
			slog.Error("api: websocket task lists: level lookup failed", "list", id, "err", err)
			continue
		}
		// Decide grants admins edit on any list, a deleted one included.
		if (err == nil && lvl.AtLeast(tasks.LevelView)) || tasks.Decide(ce.Before[id], sub).AtLeast(tasks.LevelView) {
			out = append(out, id)
		}
	}
	return out
}

// visibleCalendars is visibleTaskLists for calendars_changed.
func (c *wsConn) visibleCalendars(ce calendar.ChangedEvent) []string {
	st := c.s.deps.Calendars
	if st == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sub, ok := c.sessionSubject(ctx, "calendars")
	if !ok {
		return nil
	}
	var out []string
	for _, id := range ce.CalendarIDs {
		lvl, err := st.LevelFor(ctx, sub, id)
		if err != nil && !errors.Is(err, calendar.ErrNotFound) {
			slog.Error("api: websocket calendars: level lookup failed", "calendar", id, "err", err)
			continue
		}
		if (err == nil && lvl.AtLeast(calendar.LevelView)) || calendar.Decide(ce.Before[id], sub).AtLeast(calendar.LevelView) {
			out = append(out, id)
		}
	}
	return out
}

// sessionSubject returns the connection's user, read afresh so roles and
// the disabled flag are current; ok is false for anything but a session
// (the endpoints behind these events are for sessions) or an unknown
// user. what names the caller in the log.
func (c *wsConn) sessionSubject(ctx context.Context, what string) (policy.Subject, bool) {
	if c.actor.Kind != policy.ActorUser || c.cookie == "" {
		return policy.Subject{}, false
	}
	u, err := c.s.deps.Identity.GetUser(ctx, c.actor.UserID)
	if err != nil {
		if !errors.Is(err, identity.ErrNotFound) {
			slog.Error("api: websocket "+what+": user lookup failed", "err", err)
		}
		return policy.Subject{}, false
	}
	return policy.Subject{UserID: u.ID, RoleIDs: u.RoleIDs, IsAdmin: u.IsAdmin, Disabled: u.Disabled}, true
}

// queueState queues the state of a capability (see queue).
func (c *wsConn) queueState(st devices.StateEvent) { c.queue(wsPending{ev: st}) }

// queueGroup queues the state of a visible group capability, derived for
// the connection's actor when sent.
func (c *wsConn) queueGroup(capID string) {
	v, ok := c.visible[capID]
	if !ok {
		return
	}
	c.queue(wsPending{ev: devices.StateEvent{CapabilityID: capID, DeviceID: v.deviceID}, group: true})
}

// queue sends a state at once if the capability's last message is at least
// wsCoalesce old, else keeps the latest until then.
func (c *wsConn) queue(p wsPending) {
	id := p.ev.CapabilityID
	now := time.Now()
	last, sent := c.lastSent[id]
	if _, waiting := c.pending[id]; !waiting && (!sent || now.Sub(last) >= wsCoalesce) && len(c.backlog) == 0 {
		if msg, ok := c.stateMessage(p); !ok {
			return
		} else if c.trySend(msg) {
			c.sent(p, msg, now)
			return
		}
	}
	c.pending[id] = p
	due := wsCoalesce
	if sent {
		due = max(last.Add(wsCoalesce).Sub(now), 0)
	}
	c.armFlush(due)
}

// stateMessage encodes a pending state; ok is false if there is nothing to
// send (a group not visible any more, or unchanged for this actor).
func (c *wsConn) stateMessage(p wsPending) ([]byte, bool) {
	if !p.group {
		return encodeState(p.ev), true
	}
	msg, ok := c.groupMessage(p.ev.CapabilityID, p.ev.DeviceID)
	if !ok || c.lastGroup[p.ev.CapabilityID] == string(msg) {
		return nil, false
	}
	return msg, true
}

// groupMessage encodes the state of a group as the connection's actor sees
// it; ok is false if the actor sees no member (or on error).
func (c *wsConn) groupMessage(capID, deviceID string) ([]byte, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	st, visible, err := c.s.deps.Devices.GroupStateFor(ctx, c.actor, capID)
	if err != nil {
		if !errors.Is(err, devices.ErrNotFound) {
			slog.Error("api: websocket group state failed", "err", err)
		}
		return nil, false
	}
	if !visible {
		return nil, false
	}
	return encodeState(devices.StateEvent{CapabilityID: capID, DeviceID: deviceID, State: st}), true
}

// sent records that the message of p went to the writer.
func (c *wsConn) sent(p wsPending, msg []byte, at time.Time) {
	c.lastSent[p.ev.CapabilityID] = at
	if p.group {
		c.lastGroup[p.ev.CapabilityID] = string(msg)
	}
}

// trySend queues msg for the writer without blocking.
func (c *wsConn) trySend(msg []byte) bool {
	select {
	case c.out <- msg:
		c.fullSince = time.Time{}
		return true
	default:
		if c.fullSince.IsZero() {
			c.fullSince = time.Now()
		}
		return false
	}
}

// sendControl queues a non-state message, keeping the order of such
// messages when the queue is full.
func (c *wsConn) sendControl(msg []byte) {
	if len(c.backlog) == 0 && c.trySend(msg) {
		return
	}
	if len(c.backlog) >= wsBacklog {
		c.stop(websocket.StatusPolicyViolation, "slow consumer")
		return
	}
	c.backlog = append(c.backlog, msg)
	c.armFlush(wsCoalesce)
}

// armFlush makes the flush timer fire within d.
func (c *wsConn) armFlush(d time.Duration) {
	at := time.Now().Add(d)
	if !c.flushAt.IsZero() && !c.flushAt.After(at) {
		return
	}
	c.flushAt = at
	c.flush.Reset(d)
}

// onFlush re-evaluates access if due, sends the backlog and the coalesced
// states that are due, and disconnects a client whose queue has stayed
// full too long. It returns false if the connection was closed.
func (c *wsConn) onFlush() bool {
	if c.reeval && !c.evaluate(true) {
		return false
	}
	for len(c.backlog) > 0 && c.trySend(c.backlog[0]) {
		c.backlog = c.backlog[1:]
	}
	now := time.Now()
	next := time.Duration(-1)
	for id, p := range c.pending {
		due := c.lastSent[id].Add(wsCoalesce).Sub(now)
		if due <= 0 && len(c.backlog) == 0 {
			msg, ok := c.stateMessage(p)
			if !ok {
				delete(c.pending, id)
				continue
			}
			if c.trySend(msg) {
				delete(c.pending, id)
				c.sent(p, msg, now)
				continue
			}
		}
		if due <= 0 {
			due = wsCoalesce // queue full: try again
		}
		if next < 0 || due < next {
			next = due
		}
	}
	// A queue with room again, or nothing left to send, is no slow consumer.
	if len(c.out) < cap(c.out) || (len(c.pending) == 0 && len(c.backlog) == 0) {
		c.fullSince = time.Time{}
	}
	if !c.fullSince.IsZero() {
		if now.Sub(c.fullSince) > c.s.wsSlow {
			c.stop(websocket.StatusPolicyViolation, "slow consumer")
			return false
		}
		if next < 0 || wsCoalesce < next {
			next = wsCoalesce
		}
	}
	if len(c.backlog) > 0 && (next < 0 || wsCoalesce < next) {
		next = wsCoalesce
	}
	if next >= 0 {
		c.armFlush(next)
	}
	return true
}
