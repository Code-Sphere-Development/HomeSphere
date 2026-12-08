package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginpb"
	"smarthome/internal/devices"
	"smarthome/internal/ids"
	"smarthome/internal/launcher"
)

// Protocol limits.
const (
	MaxMessageSize  = 8 << 20 // bytes per protocol message
	MaxSnapshotSize = 4 << 20 // bytes per snapshot image
	maxLogLine      = 8 << 10 // longer plugin log lines are cut
	maxSocketPath   = 103     // sun_path is 104 bytes on macOS (108 on Linux)
	sendQueue       = 64      // core messages buffered per session
)

// Environment variables passed to plugins.
const (
	EnvSocket = launcher.EnvSocket
	EnvData   = launcher.EnvData
	EnvID     = launcher.EnvID
)

// Errors of plugin requests.
var (
	ErrTimeout        = errors.New("plugins: plugin did not answer in time")
	ErrUnknownAction  = errors.New("plugins: unknown action")
	ErrInvalidPayload = errors.New("plugins: payload is not JSON")
	ErrInvalidReply   = errors.New("plugins: invalid reply from plugin")
)

// PluginError is an error reported by a plugin; Code is snake_case.
type PluginError struct {
	PluginID, Code, Message string
}

func (e *PluginError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("plugin %s: %s", e.PluginID, e.Code)
	}
	return fmt.Sprintf("plugin %s: %s: %s", e.PluginID, e.Code, e.Message)
}

// replyError turns a failed result into an error; "unavailable" wraps
// devices.ErrUnavailable.
func replyError(pluginID, code, msg string) error {
	if code == "unavailable" {
		return fmt.Errorf("%w: plugin %s: %s", devices.ErrUnavailable, pluginID, msg)
	}
	if code == "" {
		code = "plugin_error"
	}
	return &PluginError{PluginID: pluginID, Code: code, Message: msg}
}

// session is one connected Session stream of a plugin.
type session struct {
	out       chan *pluginpb.CoreMessage
	ready     atomic.Bool
	started   time.Time // when the session was attached (stale unavailability is older)
	closeOnce sync.Once
	closed    chan struct{} // closed by close(): the handler returns
	gone      chan struct{} // closed when the session ends: requests fail
	done      chan struct{} // closed after the session was cleaned up

	mu      sync.Mutex
	pending map[string]chan *pluginpb.PluginMessage
}

func newSession() *session {
	return &session{out: make(chan *pluginpb.CoreMessage, sendQueue), closed: make(chan struct{}),
		gone: make(chan struct{}), done: make(chan struct{}), pending: map[string]chan *pluginpb.PluginMessage{}}
}

func (s *session) close() { s.closeOnce.Do(func() { close(s.closed) }) }

// deliver hands a result to the request waiting for it; results nobody
// waits for (late or unknown) are dropped.
func (s *session) deliver(requestID string, m *pluginpb.PluginMessage) {
	s.mu.Lock()
	ch := s.pending[requestID]
	delete(s.pending, requestID)
	s.mu.Unlock()
	if ch != nil {
		ch <- m // buffered, one result per request
	}
}

// socketServer is the gRPC server on one plugin's socket.
type socketServer struct {
	pluginpb.UnimplementedCoreServer
	h    *Host
	p    *plugin
	path string
	srv  *grpc.Server
	wg   sync.WaitGroup // running Session handlers
}

// serve listens on <RunDir>/<id>.sock (mode 0600; RunDir is 0700) and
// serves the plugin protocol for this plugin only.
func (h *Host) serve(p *plugin) (*socketServer, error) {
	if err := os.MkdirAll(h.cfg.RunDir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(h.cfg.RunDir, p.man.ID+".sock")
	if len(path) > maxSocketPath {
		return nil, fmt.Errorf("plugins: socket path %s longer than %d bytes", path, maxSocketPath)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	lis, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		lis.Close()
		return nil, err
	}
	s := &socketServer{h: h, p: p, path: path,
		srv: grpc.NewServer(grpc.MaxRecvMsgSize(MaxMessageSize), grpc.MaxSendMsgSize(MaxMessageSize))}
	pluginpb.RegisterCoreServer(s.srv, s)
	go func() { _ = s.srv.Serve(lis) }()
	return s, nil
}

// mqttAccess issues the broker account of a plugin with needs: [mqtt]; revoke
// ends it (never nil). Without a running broker the plugin gets no access
// and its log says why.
func (h *Host) mqttAccess(p *plugin, cfg []byte) (*pluginpb.MqttAccess, func()) {
	none := func() {}
	if !p.man.NeedsContains(NeedMQTT) {
		return nil, none
	}
	b := h.mqttIssuer()
	if b == nil || !b.Listening() {
		h.pluginLog(p.man.ID, &pluginpb.Log{Level: "warn",
			Message: "MQTT broker is not running (disabled or failed to start); the plugin gets no MQTT access"})
		return nil, none
	}
	// Choosing the topics and recording them is one step, so two plugins
	// starting at once cannot both claim overlapping base_topic overrides.
	h.topicsMu.Lock()
	topics := h.mqttTopics(p.man, cfg)
	h.mu.Lock()
	p.topics = topics
	h.mu.Unlock()
	h.topicsMu.Unlock()
	user, pass, revoke := b.IssueSessionAccount(p.man.ID, topics)
	return &pluginpb.MqttAccess{Url: b.LocalURL(), Username: user, Password: pass}, func() {
		revoke()
		h.mu.Lock()
		p.topics = nil
		h.mu.Unlock()
	}
}

// mqttTopics are the topic prefixes of a plugin's broker account: the
// manifest's mqtt_topics, the first replaced by the config key base_topic.
// The override only applies if the manifest declares topics, the value
// is a valid prefix and it does not overlap another plugin's topics
// (declared or in use); otherwise the default stays and a warning is
// logged.
func (h *Host) mqttTopics(m Manifest, cfg []byte) []string {
	topics := slices.Clone(m.MQTTTopics)
	var c struct {
		BaseTopic string `json:"base_topic"`
	}
	if len(topics) == 0 || json.Unmarshal(cfg, &c) != nil || c.BaseTopic == "" {
		return topics
	}
	if !validTopicPrefix(c.BaseTopic) {
		h.pluginLog(m.ID, &pluginpb.Log{Level: "warn",
			Message: fmt.Sprintf("config base_topic %q is not a valid topic prefix; using %q", c.BaseTopic, topics[0])})
		return topics
	}
	if other := h.topicOwner(m.ID, c.BaseTopic); other != "" {
		h.pluginLog(m.ID, &pluginpb.Log{Level: "warn",
			Message: fmt.Sprintf("config base_topic %q overlaps the MQTT topics of plugin %q; using %q", c.BaseTopic, other, topics[0])})
		return topics
	}
	topics[0] = c.BaseTopic
	return topics
}

// topicOwner returns the ID of a plugin other than id whose declared or
// in-use MQTT topics overlap topic ("" if none).
func (h *Host) topicOwner(id, topic string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	ids := slices.Sorted(maps.Keys(h.plugins))
	for _, oid := range ids {
		if oid == id {
			continue
		}
		q := h.plugins[oid]
		for _, t := range slices.Concat(q.man.MQTTTopics, q.topics) {
			if topicsOverlap(t, topic) {
				return oid
			}
		}
	}
	return ""
}

func (s *socketServer) close() {
	s.srv.Stop()
	s.wg.Wait()
	_ = os.Remove(s.path)
}

// Session implements pluginpb.CoreServer. The plugin is the one this
// socket belongs to; Hello must name it.
func (s *socketServer) Session(stream pluginpb.Core_SessionServer) error {
	s.wg.Add(1)
	defer s.wg.Done()
	h, p := s.h, s.p
	ctx := stream.Context()
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	hello := first.GetHello()
	switch {
	case hello == nil:
		return status.Error(codes.InvalidArgument, "first message must be hello")
	case hello.GetProtocolVersion() != ProtocolVersion:
		return status.Errorf(codes.InvalidArgument, "protocol version %d not supported", hello.GetProtocolVersion())
	case hello.GetPluginId() != p.man.ID:
		slog.Warn("plugins: session with wrong plugin id rejected", "plugin", p.man.ID, "hello", hello.GetPluginId())
		return status.Error(codes.PermissionDenied, "plugin id does not match this socket")
	}

	sess := newSession()
	sess.started = h.now()
	h.attach(p, sess)
	defer h.detach(p, sess)

	cfg, err := h.pluginConfig(ctx, p.man.ID)
	if err != nil {
		slog.Error("plugins: load config failed", "plugin", p.man.ID, "err", err)
		return status.Error(codes.Internal, "configuration unavailable")
	}
	mq, revoke := h.mqttAccess(p, cfg)
	defer revoke()
	if err := stream.Send(&pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_Welcome{Welcome: &pluginpb.Welcome{
		ConfigJson: string(cfg), Locale: h.locale(ctx), Mqtt: mq, Location: h.homeLocation(p)}}}); err != nil {
		return err
	}
	go sess.sendLoop(ctx, stream)

	// The receive goroutine delivers results at once and queues everything
	// else in the inbox, which this goroutine applies in order. So a
	// backlog of state reports (database writes) never delays the result
	// of a command, action or request.
	q := newInbox()
	recvErr := make(chan error, 1)
	go func() {
		for {
			m, err := stream.Recv()
			if err != nil {
				recvErr <- err
				return
			}
			if !h.receive(p, sess, q, m, ctx.Done()) {
				return
			}
		}
	}()
	for {
		select {
		case <-q.wake:
			h.drainInbox(ctx, p, sess, q)
		case err := <-recvErr:
			// What the plugin sent before it ended the stream still counts.
			h.drainInbox(ctx, p, sess, q)
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		case <-sess.closed:
			return status.Error(codes.Aborted, "session closed by the core")
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (s *session) sendLoop(ctx context.Context, stream pluginpb.Core_SessionServer) {
	for {
		select {
		case m := <-s.out:
			if err := stream.Send(m); err != nil {
				s.close()
				return
			}
		case <-s.closed:
			return
		case <-ctx.Done():
			return
		}
	}
}

// attach makes sess the plugin's session. An older session is closed and
// cleaned up first, so its capabilities are marked unavailable before the
// new session reports anything.
func (h *Host) attach(p *plugin, sess *session) {
	for {
		h.mu.Lock()
		old := p.sess
		if old == nil {
			p.sess = sess
			h.mu.Unlock()
			return
		}
		h.mu.Unlock()
		old.close()
		<-old.done
	}
}

// detach cleans up after a session: pending requests fail, all
// capabilities of the plugin become unavailable, the supervisor learns
// that the session ended.
func (h *Host) detach(p *plugin, sess *session) {
	sess.close()
	close(sess.gone)
	h.mu.Lock()
	current := p.sess == sess
	h.mu.Unlock()
	if current {
		h.markUnavailable(p)
		h.mu.Lock()
		p.sess = nil
		h.mu.Unlock()
		notify(p.endedCh)
	}
	close(sess.done)
}

// endSession closes the plugin's session, if any, and waits for its cleanup.
func (h *Host) endSession(p *plugin) {
	h.mu.Lock()
	s := p.sess
	h.mu.Unlock()
	if s != nil {
		s.close()
		<-s.done
	}
}

func notify(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// receive takes one plugin message on the session's receive goroutine:
// results go to the requests waiting for them, logs and provider changes are
// handled at once (neither writes to the database), state reports and all
// other messages are queued in q for the session's goroutine (drainInbox),
// which applies them in order. False if the session ended while q was full.
//
// A result never waits for state reports, but it does wait for other
// messages sent before it (a device upsert, Ready …) that are not applied
// yet: then it is queued behind them, so a caller seeing the result also
// sees what the plugin did before answering.
func (h *Host) receive(p *plugin, sess *session, q *inbox, m *pluginpb.PluginMessage, ctxDone <-chan struct{}) bool {
	if reqID, ok := resultRequestID(m); ok {
		queued, ok := q.pushResult(m, sess.closed, ctxDone)
		if ok && !queued {
			sess.deliver(reqID, m)
		}
		return ok
	}
	switch msg := m.GetMsg().(type) {
	case *pluginpb.PluginMessage_ProviderChanged:
		h.providerChanged(p, msg.ProviderChanged)
	case *pluginpb.PluginMessage_Log:
		h.pluginLog(p.man.ID, msg.Log)
	case *pluginpb.PluginMessage_StateUpdate:
		return q.push(inboxItem{state: msg.StateUpdate}, sess.closed, ctxDone)
	default:
		return q.push(inboxItem{msg: m}, sess.closed, ctxDone)
	}
	return true
}

// resultRequestID returns the request ID of a result message (the answer
// to a request of the core); false for every other message.
func resultRequestID(m *pluginpb.PluginMessage) (string, bool) {
	switch msg := m.GetMsg().(type) {
	case *pluginpb.PluginMessage_CommandResult:
		return msg.CommandResult.GetRequestId(), true
	case *pluginpb.PluginMessage_ActionResult:
		return msg.ActionResult.GetRequestId(), true
	case *pluginpb.PluginMessage_SnapshotResult:
		return msg.SnapshotResult.GetRequestId(), true
	case *pluginpb.PluginMessage_StreamResult:
		return msg.StreamResult.GetRequestId(), true
	case *pluginpb.PluginMessage_ProviderResult:
		return msg.ProviderResult.GetRequestId(), true
	}
	return "", false
}

// handle processes one queued plugin message on the session's goroutine,
// in the order the plugin sent it. State reports normally arrive in
// batches through drainInbox.
func (h *Host) handle(ctx context.Context, p *plugin, sess *session, m *pluginpb.PluginMessage) {
	if reqID, ok := resultRequestID(m); ok {
		sess.deliver(reqID, m) // queued behind earlier messages (receive)
		return
	}
	id := p.man.ID
	switch msg := m.GetMsg().(type) {
	case *pluginpb.PluginMessage_UpsertDevice:
		d, err := toPluginDevice(msg.UpsertDevice.GetDevice())
		if err == nil {
			err = h.reg.UpsertFromPlugin(ctx, id, d)
		}
		if err != nil {
			slog.Warn("plugins: device report rejected", "plugin", id, "err", err)
		}
	case *pluginpb.PluginMessage_RemoveDevice:
		err := h.reg.RemoveFromPlugin(ctx, id, msg.RemoveDevice.GetExternalDeviceId())
		if err != nil && !errors.Is(err, devices.ErrNotFound) {
			slog.Warn("plugins: device removal failed", "plugin", id, "err", err)
		}
	case *pluginpb.PluginMessage_StateUpdate:
		h.applyStates(ctx, id, []*pluginpb.StateUpdate{msg.StateUpdate})
	case *pluginpb.PluginMessage_Ready:
		if !sess.ready.Swap(true) {
			h.resetStaleUnavailable(p, sess.started)
			notify(p.readyCh)
		}
	default:
		slog.Warn("plugins: unexpected message", "plugin", id, "type", fmt.Sprintf("%T", m.GetMsg()))
	}
}

var availabilities = map[pluginpb.Availability]devices.Availability{
	pluginpb.Availability_AVAILABILITY_UNSPECIFIED: devices.AvailUnknown,
	pluginpb.Availability_AVAILABILITY_AVAILABLE:   devices.AvailAvailable,
	pluginpb.Availability_AVAILABILITY_UNAVAILABLE: devices.AvailUnavailable,
	pluginpb.Availability_AVAILABILITY_UNKNOWN:     devices.AvailUnknown,
}

// applyStates records state reports of a plugin, in order, in one
// transaction (devices.Registry.ApplyStatesFromPlugin).
func (h *Host) applyStates(ctx context.Context, pluginID string, us []*pluginpb.StateUpdate) {
	now := h.now()
	updates := make([]devices.PluginStateUpdate, len(us))
	for i, u := range us {
		avail, ok := availabilities[u.GetAvailability()]
		if !ok {
			avail = devices.AvailUnknown
		}
		at := now
		if u.GetAt().IsValid() {
			at = u.GetAt().AsTime()
		}
		var reported json.RawMessage
		if u.GetReportedJson() != "" {
			reported = json.RawMessage(u.GetReportedJson())
		}
		updates[i] = devices.PluginStateUpdate{ExternalCapabilityID: u.GetExternalCapabilityId(), Availability: avail,
			Reason: u.GetAvailabilityReason(), Reported: reported, At: at}
	}
	errs, err := h.reg.ApplyStatesFromPlugin(ctx, pluginID, updates)
	if err != nil && len(updates) > 1 {
		// One bad report or a lasting BUSY must not cost the whole batch
		// (availability changes included): each report on its own, each
		// with its own transaction and retries.
		slog.Warn("plugins: state batch failed, storing the reports one by one", "plugin", pluginID,
			"count", len(updates), "err", err)
		errs, err = make([]error, len(updates)), nil
		for i := range updates {
			one, oneErr := h.reg.ApplyStatesFromPlugin(ctx, pluginID, updates[i:i+1])
			if oneErr != nil {
				errs[i] = oneErr
				continue
			}
			errs[i] = one[0]
		}
	}
	if err != nil {
		slog.Warn("plugins: state reports not stored", "plugin", pluginID, "count", len(updates), "err", err)
		return
	}
	for i, err := range errs {
		switch {
		case errors.Is(err, devices.ErrNotFound):
			slog.Debug("plugins: state for unknown capability", "plugin", pluginID, "capability", updates[i].ExternalCapabilityID)
		case err != nil:
			slog.Warn("plugins: state report rejected", "plugin", pluginID, "capability", updates[i].ExternalCapabilityID, "err", err)
		}
	}
}

func toPluginDevice(d *pluginpb.Device) (devices.PluginDevice, error) {
	out := devices.PluginDevice{ExternalID: d.GetExternalId(), Name: d.GetName(), Manufacturer: d.GetManufacturer(),
		Model: d.GetModel(), SuggestedArea: d.GetSuggestedArea(), SuggestedFloor: d.GetSuggestedFloor(),
		SuggestedFloorLevel: int(d.GetSuggestedFloorLevel())}
	for _, id := range d.GetIdentifiers() {
		out.Identifiers = append(out.Identifiers, devices.Identifier{Kind: id.GetKind(), Value: id.GetValue()})
	}
	for _, c := range d.GetCapabilities() {
		var attrs map[string]any
		if c.GetAttributesJson() != "" {
			if err := json.Unmarshal([]byte(c.GetAttributesJson()), &attrs); err != nil {
				return devices.PluginDevice{}, fmt.Errorf("capability %s: attributes are not a JSON object", c.GetExternalId())
			}
		}
		out.Capabilities = append(out.Capabilities, devices.PluginCapability{ExternalID: c.GetExternalId(), Key: c.GetKey(),
			Name: c.GetName(), Type: devices.CapType(c.GetType()), DisplayHint: c.GetDisplayHint(),
			ConfirmsState: c.GetConfirmsState(), Diagnostic: c.GetDiagnostic(), Attributes: attrs})
	}
	return out, nil
}

func (h *Host) pluginLog(pluginID string, l *pluginpb.Log) {
	msg := l.GetMessage()
	if len(msg) > maxLogLine {
		msg = msg[:maxLogLine] + "…"
	}
	level := slog.LevelInfo
	switch l.GetLevel() {
	case "debug":
		if !h.cfg.Dev {
			return
		}
		level = slog.LevelDebug
	case "warn", "warning":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	slog.Log(context.Background(), level, "plugin: "+msg, "plugin", pluginID)
}

// readySession returns the plugin's session if it reported Ready.
func (h *Host) readySession(pluginID string) *session {
	h.mu.Lock()
	defer h.mu.Unlock()
	p := h.plugins[pluginID]
	if p == nil || p.sess == nil || !p.sess.ready.Load() {
		return nil
	}
	return p.sess
}

// request sends a request built for a fresh request ID and waits for its
// result, at most plugin_command_timeout.
func (h *Host) request(ctx context.Context, pluginID string, build func(requestID string) *pluginpb.CoreMessage) (*pluginpb.PluginMessage, error) {
	sess := h.readySession(pluginID)
	if sess == nil {
		return nil, fmt.Errorf("%w: plugin %s not connected", devices.ErrUnavailable, pluginID)
	}
	tctx, cancel := context.WithTimeout(ctx, h.duration(ctx, SettingCommandTimeout, defaultCommandTimeout))
	defer cancel()
	reqID := ids.New()
	ch := make(chan *pluginpb.PluginMessage, 1)
	sess.mu.Lock()
	sess.pending[reqID] = ch
	sess.mu.Unlock()
	defer func() {
		sess.mu.Lock()
		delete(sess.pending, reqID)
		sess.mu.Unlock()
	}()
	timeout := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return fmt.Errorf("%w: plugin %s", ErrTimeout, pluginID)
	}
	gone := fmt.Errorf("%w: plugin %s disconnected", devices.ErrUnavailable, pluginID)
	select {
	case sess.out <- build(reqID):
	case <-sess.gone:
		return nil, gone
	case <-tctx.Done():
		return nil, timeout()
	}
	select {
	case res := <-ch:
		return res, nil
	case <-sess.gone:
		return nil, gone
	case <-tctx.Done():
		return nil, timeout()
	}
}

// Dispatch implements devices.Dispatcher: it sends the command to the
// plugin and waits for its result. A plugin that is not connected yields
// devices.ErrUnavailable, no answer in time ErrTimeout, a refusal a
// *PluginError (or devices.ErrUnavailable for code "unavailable").
func (h *Host) Dispatch(ctx context.Context, pluginID, extCapID string, cmd devices.Command) error {
	var args string
	if len(cmd.Args) > 0 {
		b, err := json.Marshal(cmd.Args)
		if err != nil {
			return fmt.Errorf("plugins: encode arguments: %w", err)
		}
		args = string(b)
	}
	res, err := h.request(ctx, pluginID, func(id string) *pluginpb.CoreMessage {
		return &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_Command{Command: &pluginpb.Command{
			RequestId: id, ExternalCapabilityId: extCapID, Name: cmd.Name, ArgsJson: args}}}
	})
	if err != nil {
		return err
	}
	r := res.GetCommandResult()
	if r == nil {
		return fmt.Errorf("%w: plugin %s answered a command with %T", ErrInvalidReply, pluginID, res.GetMsg())
	}
	if !r.GetOk() {
		return replyError(pluginID, r.GetErrorCode(), r.GetMessage())
	}
	return nil
}

// Action runs an action the plugin declares in its manifest (ui.actions)
// and returns the plugin's JSON result. Rights (Action.Min) are checked by
// the caller.
func (h *Host) Action(ctx context.Context, pluginID, action string, payload json.RawMessage) (json.RawMessage, error) {
	p := h.plugin(pluginID)
	if p == nil {
		return nil, ErrNotFound
	}
	if _, ok := p.man.action(action); !ok {
		return nil, fmt.Errorf("%w: %s/%s", ErrUnknownAction, pluginID, action)
	}
	if len(payload) > 0 && !json.Valid(payload) {
		return nil, ErrInvalidPayload
	}
	res, err := h.request(ctx, pluginID, func(id string) *pluginpb.CoreMessage {
		return &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_ActionRequest{ActionRequest: &pluginpb.ActionRequest{
			RequestId: id, Action: action, PayloadJson: string(payload)}}}
	})
	if err != nil {
		return nil, err
	}
	r := res.GetActionResult()
	if r == nil {
		return nil, fmt.Errorf("%w: plugin %s answered an action with %T", ErrInvalidReply, pluginID, res.GetMsg())
	}
	if !r.GetOk() {
		return nil, replyError(pluginID, r.GetErrorCode(), "")
	}
	if r.GetPayloadJson() == "" {
		return nil, nil
	}
	if !json.Valid([]byte(r.GetPayloadJson())) {
		return nil, fmt.Errorf("%w: plugin %s: action result is not JSON", ErrInvalidReply, pluginID)
	}
	return json.RawMessage(r.GetPayloadJson()), nil
}

// Snapshot asks the plugin for a still image of a camera capability and
// returns it with its content type. Rights are checked by the caller
// through devices.Registry.
func (h *Host) Snapshot(ctx context.Context, pluginID, extCapID string) ([]byte, string, error) {
	res, err := h.request(ctx, pluginID, func(id string) *pluginpb.CoreMessage {
		return &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_SnapshotRequest{SnapshotRequest: &pluginpb.SnapshotRequest{
			RequestId: id, ExternalCapabilityId: extCapID}}}
	})
	if err != nil {
		return nil, "", err
	}
	r := res.GetSnapshotResult()
	switch {
	case r == nil:
		return nil, "", fmt.Errorf("%w: plugin %s answered a snapshot request with %T", ErrInvalidReply, pluginID, res.GetMsg())
	case r.GetErrorCode() != "":
		return nil, "", replyError(pluginID, r.GetErrorCode(), "")
	case len(r.GetImage()) == 0 || len(r.GetImage()) > MaxSnapshotSize:
		return nil, "", fmt.Errorf("%w: plugin %s: snapshot of %d bytes", ErrInvalidReply, pluginID, len(r.GetImage()))
	}
	return r.GetImage(), r.GetContentType(), nil
}

// Stream kinds a plugin may report.
const (
	StreamRTSP       = "rtsp"
	StreamHLS        = "hls"
	StreamMJPEG      = "mjpeg"
	StreamWebRTCWHEP = "webrtc-whep"
	// StreamHomeKit is a HomeKit camera that go2rtc connects to itself
	// (homekit://<ip>:<port>?device_id=..&device_public=..&client_id=..&client_private=..).
	// The URL holds the controller's private key.
	StreamHomeKit = "homekit"
)

// StreamSource is where the core pulls the live video of a camera from. The
// URL may carry credentials or tokens: it stays inside the core and is never
// sent to a browser.
type StreamSource struct {
	URL       string
	Kind      string
	ExpiresAt time.Time // zero: no expiry
}

// StreamSource asks the plugin that provides the camera capability capID for
// its live video source. Rights are checked by the caller. A plugin without
// live video answers with a *PluginError with code "unsupported"; a URL
// whose scheme does not fit the kind is ErrInvalidReply.
func (h *Host) StreamSource(ctx context.Context, capID string) (StreamSource, error) {
	pluginID, extCapID, err := h.reg.CameraSource(ctx, capID)
	if err != nil {
		return StreamSource{}, err
	}
	res, err := h.request(ctx, pluginID, func(id string) *pluginpb.CoreMessage {
		return &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_StreamRequest{StreamRequest: &pluginpb.StreamRequest{
			RequestId: id, ExternalCapabilityId: extCapID}}}
	})
	if err != nil {
		return StreamSource{}, err
	}
	r := res.GetStreamResult()
	if r == nil {
		return StreamSource{}, fmt.Errorf("%w: plugin %s answered a stream request with %T", ErrInvalidReply, pluginID, res.GetMsg())
	}
	if r.GetErrorCode() != "" {
		return StreamSource{}, replyError(pluginID, r.GetErrorCode(), "")
	}
	src := StreamSource{URL: r.GetUrl(), Kind: r.GetKind()}
	if r.GetExpiresAt() != nil {
		src.ExpiresAt = r.GetExpiresAt().AsTime()
	}
	if err := validateStreamSource(src); err != nil {
		return StreamSource{}, fmt.Errorf("%w: plugin %s: %v", ErrInvalidReply, pluginID, err)
	}
	return src, nil
}

// validateStreamSource checks that the kind is known and the URL has the
// scheme that fits it: rtsp:// for rtsp, http(s):// for hls, mjpeg and
// webrtc-whep. Hosts are not restricted (plugins are trusted with the
// network), but the URL needs one.
func validateStreamSource(s StreamSource) error {
	var schemes []string
	switch s.Kind {
	case StreamRTSP:
		schemes = []string{"rtsp"}
	case StreamHLS, StreamMJPEG, StreamWebRTCWHEP:
		schemes = []string{"http", "https"}
	case StreamHomeKit:
		return validateHomeKitSource(s.URL)
	default:
		return fmt.Errorf("unknown stream kind %q", s.Kind)
	}
	u, err := url.Parse(s.URL)
	if err != nil || u.Host == "" || !slices.Contains(schemes, strings.ToLower(u.Scheme)) {
		return fmt.Errorf("stream URL does not fit kind %s (want %s://)", s.Kind, strings.Join(schemes, "|"))
	}
	return nil
}

// notifyConfig sends ConfigChanged to the plugin's session, if connected.
func (h *Host) notifyConfig(ctx context.Context, p *plugin, cfg string) {
	h.sendTo(ctx, p, &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_ConfigChanged{ConfigChanged: &pluginpb.ConfigChanged{ConfigJson: cfg}}})
}

// sendTo queues a message for the plugin's current session, waiting at most
// a few seconds if the queue is full.
func (h *Host) sendTo(ctx context.Context, p *plugin, m *pluginpb.CoreMessage) {
	h.mu.Lock()
	sess := p.sess
	h.mu.Unlock()
	if sess == nil {
		return
	}
	t := time.NewTimer(5 * time.Second)
	defer t.Stop()
	select {
	case sess.out <- m:
	case <-sess.gone:
	case <-ctx.Done():
	case <-t.C:
		slog.Warn("plugins: plugin does not read its messages, dropping one", "plugin", p.man.ID,
			"type", fmt.Sprintf("%T", m.GetMsg()))
	}
}
