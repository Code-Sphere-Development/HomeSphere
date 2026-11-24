package pluginsdk

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/fakecore"
	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginpb"
)

type testHandler struct {
	mu       sync.Mutex
	config   json.RawMessage
	commands []string
	started  chan *Client
	changed  chan json.RawMessage
	snapshot []byte
}

func (h *testHandler) Start(_ context.Context, c *Client, config json.RawMessage) error {
	h.mu.Lock()
	h.config = config
	h.mu.Unlock()
	h.started <- c
	return nil
}

func (h *testHandler) Command(_ context.Context, extCapID, name string, args map[string]any) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.commands = append(h.commands, extCapID+"/"+name)
	switch name {
	case "fail":
		return Errorf("broken", "it broke: %v", args["why"])
	case "gone":
		return ErrUnavailable
	case "plain":
		return errors.New("plain error")
	}
	return nil
}

func (h *testHandler) Action(_ context.Context, action string, payload json.RawMessage) (json.RawMessage, error) {
	return json.RawMessage(`{"action":"` + action + `"}`), nil
}

func (h *testHandler) Snapshot(context.Context, string) ([]byte, string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.snapshot, "image/jpeg", nil
}

func (h *testHandler) ConfigChanged(_ context.Context, config json.RawMessage) error {
	h.changed <- config
	return nil
}

func TestSDKSession(t *testing.T) {
	core, sock := fakecore.ListenTemp(t)
	h := &testHandler{started: make(chan *Client, 1), changed: make(chan json.RawMessage, 1), snapshot: []byte("jpg")}
	done := make(chan error, 1)
	go func() { done <- run(context.Background(), "sim", sock, h) }()

	hello := core.Next(t).GetHello()
	if hello == nil || hello.GetProtocolVersion() != 1 || hello.GetPluginId() != "sim" {
		t.Fatalf("hello %v", hello)
	}
	core.Out <- &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_Welcome{Welcome: &pluginpb.Welcome{ConfigJson: `{"a":1}`, Locale: "de"}}}
	var c *Client
	select {
	case c = <-h.started:
	case <-time.After(5 * time.Second):
		t.Fatal("Start not called")
	}
	if string(h.config) != `{"a":1}` {
		t.Fatalf("config %s", h.config)
	}
	if c.Locale() != "de" {
		t.Fatalf("locale %q", c.Locale())
	}
	// Start returned without Ready: Run sends it.
	if core.Next(t).GetReady() == nil {
		t.Fatal("want Ready after Start")
	}

	err := c.UpsertDevice(Device{ExternalID: "d1", Name: "Lampe", Manufacturer: "ACME", Model: "L1", SuggestedArea: "Küche",
		Identifiers:  []Identifier{{Kind: "mac", Value: "00:11:22:33:44:55"}},
		Capabilities: []Capability{{ExternalID: "c1", Key: "light", Name: "Licht", Type: TypeLight, DisplayHint: "x", ConfirmsState: true, Attributes: map[string]any{"min_kelvin": 2000}}}})
	if err != nil {
		t.Fatal(err)
	}
	d := core.Next(t).GetUpsertDevice().GetDevice()
	if d.GetExternalId() != "d1" || d.GetName() != "Lampe" || d.GetManufacturer() != "ACME" || d.GetModel() != "L1" ||
		d.GetSuggestedArea() != "Küche" || len(d.GetIdentifiers()) != 1 || d.GetIdentifiers()[0].GetKind() != "mac" ||
		len(d.GetCapabilities()) != 1 {
		t.Fatalf("device %v", d)
	}
	pc := d.GetCapabilities()[0]
	if pc.GetExternalId() != "c1" || pc.GetType() != "light" || !pc.GetConfirmsState() || pc.GetAttributesJson() != `{"min_kelvin":2000}` ||
		pc.GetKey() != "light" || pc.GetName() != "Licht" || pc.GetDisplayHint() != "x" {
		t.Fatalf("capability %v", pc)
	}

	if err := c.State("c1", Available, map[string]any{"on": true}); err != nil {
		t.Fatal(err)
	}
	su := core.Next(t).GetStateUpdate()
	if su.GetExternalCapabilityId() != "c1" || su.GetAvailability() != pluginpb.Availability_AVAILABILITY_AVAILABLE ||
		su.GetReportedJson() != `{"on":true}` || su.GetAt() == nil {
		t.Fatalf("state %v", su)
	}
	if err := c.State("c1", Unavailable, nil); err != nil {
		t.Fatal(err)
	}
	if su := core.Next(t).GetStateUpdate(); su.GetReportedJson() != "" || su.GetAvailability() != pluginpb.Availability_AVAILABILITY_UNAVAILABLE {
		t.Fatalf("unavailable state %v", su)
	}
	if err := c.RemoveDevice("d1"); err != nil {
		t.Fatal(err)
	}
	if core.Next(t).GetRemoveDevice().GetExternalDeviceId() != "d1" {
		t.Fatal("remove device")
	}
	c.Logf("warn", "hello %d", 7)
	if l := core.Next(t).GetLog(); l.GetLevel() != "warn" || l.GetMessage() != "hello 7" {
		t.Fatalf("log %v", l)
	}

	cmd := func(id, name, args string) *pluginpb.CommandResult {
		core.Out <- &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_Command{Command: &pluginpb.Command{
			RequestId: id, ExternalCapabilityId: "c1", Name: name, ArgsJson: args}}}
		return core.Next(t).GetCommandResult()
	}
	if r := cmd("r1", "turn_on", ""); r.GetRequestId() != "r1" || !r.GetOk() {
		t.Fatalf("ok command %v", r)
	}
	if r := cmd("r2", "fail", `{"why":"x"}`); r.GetOk() || r.GetErrorCode() != "broken" || r.GetMessage() != "it broke: x" {
		t.Fatalf("failing command %v", r)
	}
	if r := cmd("r3", "gone", ""); r.GetErrorCode() != "unavailable" {
		t.Fatalf("unavailable command %v", r)
	}
	if r := cmd("r4", "plain", ""); r.GetErrorCode() != "plugin_error" || r.GetMessage() != "plain error" {
		t.Fatalf("plain error command %v", r)
	}
	if r := cmd("r5", "turn_on", "[1]"); r.GetErrorCode() != "invalid_args" {
		t.Fatalf("bad args %v", r)
	}

	core.Out <- &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_ActionRequest{ActionRequest: &pluginpb.ActionRequest{RequestId: "a1", Action: "go"}}}
	if r := core.Next(t).GetActionResult(); r.GetRequestId() != "a1" || !r.GetOk() || r.GetPayloadJson() != `{"action":"go"}` {
		t.Fatalf("action %v", r)
	}

	core.Out <- &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_SnapshotRequest{SnapshotRequest: &pluginpb.SnapshotRequest{RequestId: "s1", ExternalCapabilityId: "c1"}}}
	if r := core.Next(t).GetSnapshotResult(); r.GetRequestId() != "s1" || string(r.GetImage()) != "jpg" || r.GetContentType() != "image/jpeg" {
		t.Fatalf("snapshot %v", r)
	}
	h.mu.Lock()
	h.snapshot = make([]byte, MaxSnapshotSize+1)
	h.mu.Unlock()
	core.Out <- &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_SnapshotRequest{SnapshotRequest: &pluginpb.SnapshotRequest{RequestId: "s2"}}}
	if r := core.Next(t).GetSnapshotResult(); r.GetErrorCode() != "snapshot_too_large" || len(r.GetImage()) != 0 {
		t.Fatalf("large snapshot: code %q, %d bytes", r.GetErrorCode(), len(r.GetImage()))
	}

	core.Next(t) // the warning logged for the failed snapshot
	// testHandler has no Stream method: the SDK answers "unsupported".
	core.Out <- &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_StreamRequest{StreamRequest: &pluginpb.StreamRequest{RequestId: "v0", ExternalCapabilityId: "c1"}}}
	if r := core.Next(t).GetStreamResult(); r.GetRequestId() != "v0" || r.GetErrorCode() != "unsupported" || r.GetUrl() != "" {
		t.Fatalf("stream without Streamer: %v", r)
	}

	core.Out <- &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_ConfigChanged{ConfigChanged: &pluginpb.ConfigChanged{ConfigJson: `{"b":2}`}}}
	select {
	case cfg := <-h.changed:
		if string(cfg) != `{"b":2}` {
			t.Fatalf("changed config %s", cfg)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ConfigChanged not called")
	}

	core.Out <- &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_Shutdown{Shutdown: &pluginpb.Shutdown{}}}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run after shutdown: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not return after Shutdown")
	}
}

// streamHandler adds the optional Streamer to testHandler.
type streamHandler struct {
	*testHandler
	expires time.Time
}

func (h *streamHandler) Stream(_ context.Context, extCapID string) (StreamSource, error) {
	if extCapID == "none" {
		return StreamSource{}, Errorf("no_stream", "camera has no stream")
	}
	return StreamSource{URL: "rtsp://cam/" + extCapID, Kind: StreamRTSP, ExpiresAt: h.expires}, nil
}

func TestSDKStream(t *testing.T) {
	core, sock := fakecore.ListenTemp(t)
	base := &testHandler{started: make(chan *Client, 1), changed: make(chan json.RawMessage, 1)}
	exp := time.Now().Add(time.Minute).Truncate(time.Second)
	h := &streamHandler{testHandler: base, expires: exp}
	go func() { _ = run(context.Background(), "sim", sock, h) }()
	core.Next(t) // hello
	core.Out <- &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_Welcome{Welcome: &pluginpb.Welcome{ConfigJson: `{}`}}}
	<-base.started
	core.Next(t) // ready

	ask := func(id, ext string) *pluginpb.StreamResult {
		core.Out <- &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_StreamRequest{StreamRequest: &pluginpb.StreamRequest{RequestId: id, ExternalCapabilityId: ext}}}
		return core.Next(t).GetStreamResult()
	}
	r := ask("v1", "c1")
	if r.GetRequestId() != "v1" || r.GetUrl() != "rtsp://cam/c1" || r.GetKind() != "rtsp" || !r.GetExpiresAt().AsTime().Equal(exp) || r.GetErrorCode() != "" {
		t.Fatalf("stream %v", r)
	}
	if r := ask("v2", "none"); r.GetErrorCode() != "no_stream" || r.GetUrl() != "" {
		t.Fatalf("failing stream %v", r)
	}
	core.Next(t) // the warning logged for the failure
	h.expires = time.Time{}
	if r := ask("v3", "c1"); r.GetUrl() != "rtsp://cam/c1" || r.GetExpiresAt() != nil {
		t.Fatalf("zero expiry sent: %v", r)
	}
}

func TestSDKFailsWithoutWelcome(t *testing.T) {
	core, sock := fakecore.ListenTemp(t)
	h := &testHandler{started: make(chan *Client, 1), changed: make(chan json.RawMessage, 1)}
	done := make(chan error, 1)
	go func() { done <- run(context.Background(), "sim", sock, h) }()
	core.Next(t) // hello
	core.Out <- &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_Shutdown{Shutdown: &pluginpb.Shutdown{}}}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("want error when the core does not answer with Welcome")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not return")
	}
}

func TestSDKStopsOnContextCancel(t *testing.T) {
	core, sock := fakecore.ListenTemp(t)
	h := &testHandler{started: make(chan *Client, 1), changed: make(chan json.RawMessage, 1)}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- run(ctx, "sim", sock, h) }()
	core.Next(t)
	core.Out <- &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_Welcome{Welcome: &pluginpb.Welcome{ConfigJson: `{}`}}}
	<-h.started
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run after cancel: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not return after cancel")
	}
}

// startedClient runs the SDK against the fake core, answering Hello with welcome.
func startedClient(t *testing.T, welcome *pluginpb.Welcome) (*fakecore.Core, *Client) {
	t.Helper()
	core, sock := fakecore.ListenTemp(t)
	h := &testHandler{started: make(chan *Client, 1), changed: make(chan json.RawMessage, 1)}
	go func() { _ = run(context.Background(), "sim", sock, h) }()
	core.Next(t) // hello
	core.Out <- &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_Welcome{Welcome: welcome}}
	select {
	case c := <-h.started:
		return core, c
	case <-time.After(5 * time.Second):
		t.Fatal("Start not called")
		return nil, nil
	}
}

func TestSDKStateWithReason(t *testing.T) {
	core, c := startedClient(t, &pluginpb.Welcome{ConfigJson: `{}`})
	core.Next(t) // ready
	if err := c.StateWithReason("c1", Unavailable, ReasonBridgeOffline, nil); err != nil {
		t.Fatal(err)
	}
	su := core.Next(t).GetStateUpdate()
	if su.GetAvailabilityReason() != "bridge_offline" || su.GetAvailability() != pluginpb.Availability_AVAILABILITY_UNAVAILABLE {
		t.Fatalf("state %v", su)
	}
}

func TestSDKMQTTFromWelcome(t *testing.T) {
	_, c := startedClient(t, &pluginpb.Welcome{ConfigJson: `{}`,
		Mqtt: &pluginpb.MqttAccess{Url: "mqtt://127.0.0.1:1883", Username: "u", Password: "p"}})
	url, user, pass, ok := c.MQTT()
	if !ok || url != "mqtt://127.0.0.1:1883" || user != "u" || pass != "p" {
		t.Fatalf("mqtt %q %q %q %v", url, user, pass, ok)
	}
	_, c2 := startedClient(t, &pluginpb.Welcome{ConfigJson: `{}`})
	if _, _, _, ok := c2.MQTT(); ok {
		t.Fatal("want ok=false without mqtt access")
	}
}
