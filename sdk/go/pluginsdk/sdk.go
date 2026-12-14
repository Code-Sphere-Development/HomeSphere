package pluginsdk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginpb"
)

// Protocol constants.
const (
	ProtocolVersion = 1
	MaxMessageSize  = 8 << 20 // bytes per protocol message
	MaxSnapshotSize = 4 << 20 // bytes per snapshot image
)

// Environment variables set by the core.
const (
	EnvSocket = "SMARTHOME_PLUGIN_SOCKET"
	EnvData   = "SMARTHOME_PLUGIN_DATA"
	EnvID     = "SMARTHOME_PLUGIN_ID"
)

// Availability says whether a capability can currently be reached.
type Availability string

// Availability values.
const (
	Available   Availability = "available"
	Unavailable Availability = "unavailable"
	Unknown     Availability = "unknown"
)

// Availability reasons for StateWithReason; any other text is shown as is.
const (
	ReasonNoResponse         = "no_response"
	ReasonLeftNetwork        = "left_network"
	ReasonBatteryEmpty       = "battery_empty"
	ReasonCoordinatorOffline = "coordinator_offline"
	ReasonBridgeOffline      = "bridge_offline"
	ReasonInterviewFailed    = "interview_failed"
)

// Capability types (Capability.Type).
const (
	TypeSwitch       = "switch"
	TypeLight        = "light"
	TypeLock         = "lock"
	TypeCover        = "cover"
	TypeClimate      = "climate"
	TypeFan          = "fan"
	TypeVacuum       = "vacuum"
	TypeAlarm        = "alarm"
	TypeSensor       = "sensor"
	TypeBinarySensor = "binary_sensor"
	TypeNumber       = "number"
	TypeSelect       = "select"
	TypeCamera       = "camera"
	TypeMediaPlayer  = "media_player"
	TypeButton       = "button"
	TypeText         = "text"
	TypeEvent        = "event"
	TypeGeneric      = "generic"
)

// Event names reported with capabilities of type TypeEvent (state key
// "event"); vendor specific names may be passed through unchanged.
const (
	EventPress       = "press"
	EventDoublePress = "double_press"
	EventTriplePress = "triple_press"
	EventLongPress   = "long_press"
	EventLongRelease = "long_release"
)

// Identifier is one identifying property of a device; Kind is mac, ieee,
// serial, matter, name or ip.
type Identifier struct {
	Kind, Value string
}

// Capability is one controllable or observable aspect of a device.
// DisplayHint suggests how to show it (a display type compatible with Type,
// see the contract package; unknown or incompatible values are ignored, the
// user's own choice always wins). For a cover: shade, blind, curtain, awning,
// garage, gate, window_cover or desk; the Home Assistant classes "shutter" and
// "window" are accepted as shade and window_cover. Attributes carry
// type-specific details (e.g. ranges).
type Capability struct {
	ExternalID, Key, Name string
	Type                  string
	DisplayHint           string
	ConfirmsState         bool
	// Diagnostic marks raw data and counters: created disabled, an
	// administrator can enable it.
	Diagnostic bool
	// Attributes are type-specific (unit, options, modes, min/max …). Display
	// texts in the system language (Client.Locale) for raw values go into
	// "value_labels" (text sensor values and select options) and
	// "mode_labels" (climate modes), each a map raw value → text. The core
	// shows the text; states, commands and automations keep the raw value,
	// so a change of the system language never breaks an automation. Two
	// attributes shape the administration's device page: "group" (text in the
	// system language, at most 40 characters: the box the capability is
	// listed in) and "featured" (bool: also show the value as a chip next to
	// the main function; a chip turns into a warning when the reported state
	// has "problem": true).
	Attributes map[string]any
}

// Device is a device with all its capabilities. SuggestedFloor and
// SuggestedFloorLevel (basement -1, ground 0, first 1 ...) name the floor of
// SuggestedArea, if the source knows one.
type Device struct {
	ExternalID, Name, Manufacturer, Model, SuggestedArea string
	SuggestedFloor                                       string
	SuggestedFloorLevel                                  int
	Identifiers                                          []Identifier
	Capabilities                                         []Capability
}

// Handler is implemented by a plugin; see the package documentation for
// when each method is called.
type Handler interface {
	Start(ctx context.Context, c *Client, config json.RawMessage) error
	Command(ctx context.Context, extCapID, name string, args map[string]any) error
	Action(ctx context.Context, action string, payload json.RawMessage) (json.RawMessage, error)
	Snapshot(ctx context.Context, extCapID string) ([]byte, string, error)
	ConfigChanged(ctx context.Context, config json.RawMessage) error
}

// LocationHandler is implemented, in addition to Handler, by plugins that
// declare needs: [location] in plugin.yaml and want to know when the home's
// location changes. LocationChanged runs in the receive loop (it must not
// block for long) after Client.Location already returns the new value; ok is
// false if the home no longer has a location. A plugin without it can poll
// Client.Location.
type LocationHandler interface {
	LocationChanged(ctx context.Context, lat, lon float64, tz string, ok bool) error
}

// Stream kinds (StreamSource.Kind).
const (
	StreamRTSP       = "rtsp"
	StreamHLS        = "hls"
	StreamMJPEG      = "mjpeg"
	StreamWebRTCWHEP = "webrtc-whep"
	// StreamHomeKit: the core's go2rtc connects to a HomeKit camera itself.
	// URL is homekit://<ip>:<port>?device_id=..&device_public=..&client_id=..&client_private=..
	// (hex keys; client_private is the 64-byte Ed25519 key); the IP must be
	// a local network address. The URL holds a private key: the core keeps it
	// to itself, and so must the plugin (never log it).
	StreamHomeKit = "homekit"
)

// StreamSource is where the core can pull the live video of a camera from.
// URL must use rtsp:// for StreamRTSP, homekit:// for StreamHomeKit and
// http(s):// for the other kinds.
// The core keeps the URL to itself. A zero ExpiresAt means no expiry.
type StreamSource struct {
	URL       string
	Kind      string
	ExpiresAt time.Time
}

// Streamer is implemented, in addition to Handler, by plugins that offer
// live video. A plugin without it answers stream requests with the error
// code "unsupported".
type Streamer interface {
	Stream(ctx context.Context, extCapID string) (StreamSource, error)
}

// Error is an error with a snake_case code the core understands.
type Error struct {
	Code, Message string
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// Errorf returns an *Error with the given code and formatted message.
func Errorf(code, format string, args ...any) error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// ErrUnavailable says the device cannot be reached.
var ErrUnavailable = &Error{Code: "unavailable", Message: "device unavailable"}

// errorCode returns the code and message reported to the core for err.
func errorCode(err error) (string, string) {
	var e *Error
	if errors.As(err, &e) {
		return e.Code, e.Message
	}
	return "plugin_error", err.Error()
}

// Client sends reports to the core. Its methods are safe for concurrent use.
type Client struct {
	mu     sync.Mutex // serializes stream.Send
	stream pluginpb.Core_SessionClient
	ready  atomic.Bool
	locale string
	mqtt   *pluginpb.MqttAccess

	locMu sync.Mutex
	loc   *pluginpb.HomeLocation
}

func (c *Client) send(m *pluginpb.PluginMessage) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stream.Send(m)
}

// closeSend ends the plugin's side of the stream; it must not run
// concurrently with Send.
func (c *Client) closeSend() {
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = c.stream.CloseSend()
}

// Locale is the system language sent by the core ("de" or "en").
func (c *Client) Locale() string { return c.locale }

// MQTT returns the core's MQTT broker access. ok is false unless the plugin
// declares needs: [mqtt] in its manifest.
func (c *Client) MQTT() (url, username, password string, ok bool) {
	if c.mqtt == nil {
		return "", "", "", false
	}
	return c.mqtt.GetUrl(), c.mqtt.GetUsername(), c.mqtt.GetPassword(), true
}

// Location returns the home's location: latitude and longitude in degrees
// (north and east positive) and the IANA time zone name (empty: the system
// zone). ok is false unless the plugin declares needs: [location] in its
// manifest and the home has a location (Einstellungen). The value follows
// changes made while the plugin runs.
func (c *Client) Location() (lat, lon float64, tz string, ok bool) {
	c.locMu.Lock()
	defer c.locMu.Unlock()
	if c.loc == nil {
		return 0, 0, "", false
	}
	return c.loc.GetLatitude(), c.loc.GetLongitude(), c.loc.GetTimeZone(), true
}

func (c *Client) setLocation(l *pluginpb.HomeLocation) {
	c.locMu.Lock()
	c.loc = l
	c.locMu.Unlock()
}

// UpsertDevice reports a device with all its capabilities.
func (c *Client) UpsertDevice(d Device) error {
	pd := &pluginpb.Device{ExternalId: d.ExternalID, Name: d.Name, Manufacturer: d.Manufacturer, Model: d.Model,
		SuggestedArea: d.SuggestedArea, SuggestedFloor: d.SuggestedFloor, SuggestedFloorLevel: int32(d.SuggestedFloorLevel)}
	for _, id := range d.Identifiers {
		pd.Identifiers = append(pd.Identifiers, &pluginpb.Identifier{Kind: id.Kind, Value: id.Value})
	}
	for _, cp := range d.Capabilities {
		var attrs string
		if len(cp.Attributes) > 0 {
			b, err := json.Marshal(cp.Attributes)
			if err != nil {
				return fmt.Errorf("pluginsdk: capability %s attributes: %w", cp.ExternalID, err)
			}
			attrs = string(b)
		}
		pd.Capabilities = append(pd.Capabilities, &pluginpb.Capability{ExternalId: cp.ExternalID, Key: cp.Key,
			Name: cp.Name, Type: cp.Type, DisplayHint: cp.DisplayHint, ConfirmsState: cp.ConfirmsState, Diagnostic: cp.Diagnostic, AttributesJson: attrs})
	}
	return c.send(&pluginpb.PluginMessage{Msg: &pluginpb.PluginMessage_UpsertDevice{UpsertDevice: &pluginpb.UpsertDevice{Device: pd}}})
}

// RemoveDevice removes a device reported before.
func (c *Client) RemoveDevice(extID string) error {
	return c.send(&pluginpb.PluginMessage{Msg: &pluginpb.PluginMessage_RemoveDevice{
		RemoveDevice: &pluginpb.RemoveDevice{ExternalDeviceId: extID}}})
}

var availabilities = map[Availability]pluginpb.Availability{
	Available:   pluginpb.Availability_AVAILABILITY_AVAILABLE,
	Unavailable: pluginpb.Availability_AVAILABILITY_UNAVAILABLE,
	Unknown:     pluginpb.Availability_AVAILABILITY_UNKNOWN,
}

// State reports the state of a capability. reported is encoded as JSON
// (an object with the keys listed in the package documentation); nil keeps
// the last reported value.
func (c *Client) State(extCapID string, avail Availability, reported any) error {
	return c.StateWithReason(extCapID, avail, "", reported)
}

// StateWithReason is State with the reason a capability is unavailable (one
// of the Reason constants or free text); the core ignores it unless avail is
// Unavailable.
func (c *Client) StateWithReason(extCapID string, avail Availability, reason string, reported any) error {
	a, ok := availabilities[avail]
	if !ok {
		return fmt.Errorf("pluginsdk: invalid availability %q", avail)
	}
	var rep string
	if reported != nil {
		b, err := json.Marshal(reported)
		if err != nil {
			return fmt.Errorf("pluginsdk: state of %s: %w", extCapID, err)
		}
		rep = string(b)
	}
	return c.send(&pluginpb.PluginMessage{Msg: &pluginpb.PluginMessage_StateUpdate{StateUpdate: &pluginpb.StateUpdate{
		ExternalCapabilityId: extCapID, Availability: a, ReportedJson: rep, At: timestamppb.Now(), AvailabilityReason: reason}}})
}

// Ready tells the core that the plugin accepts commands.
func (c *Client) Ready() error {
	c.ready.Store(true)
	return c.send(&pluginpb.PluginMessage{Msg: &pluginpb.PluginMessage_Ready{Ready: &pluginpb.Ready{}}})
}

// Logf sends a log line to the core; level is debug, info, warn or error.
// Never log secrets.
func (c *Client) Logf(level, format string, args ...any) {
	_ = c.send(&pluginpb.PluginMessage{Msg: &pluginpb.PluginMessage_Log{Log: &pluginpb.Log{
		Level: level, Message: fmt.Sprintf(format, args...)}}})
}

// Run connects to the core at SMARTHOME_PLUGIN_SOCKET and serves h until the
// core sends Shutdown or the process receives SIGTERM or SIGINT. It exits
// the process with status 1 if the session fails.
func Run(id string, h Handler) {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	err := run(ctx, id, os.Getenv(EnvSocket), h)
	stop()
	if err != nil {
		slog.Error("plugin stopped", "plugin", id, "err", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, id, socket string, h Handler) error {
	if socket == "" {
		return fmt.Errorf("pluginsdk: %s not set", EnvSocket)
	}
	conn, err := grpc.NewClient("unix://"+socket,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(MaxMessageSize), grpc.MaxCallSendMsgSize(MaxMessageSize)))
	if err != nil {
		return fmt.Errorf("pluginsdk: dial: %w", err)
	}
	defer conn.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream, err := pluginpb.NewCoreClient(conn).Session(ctx)
	if err != nil {
		return fmt.Errorf("pluginsdk: open session: %w", err)
	}
	c := &Client{stream: stream}
	if err := c.send(&pluginpb.PluginMessage{Msg: &pluginpb.PluginMessage_Hello{Hello: &pluginpb.Hello{
		ProtocolVersion: ProtocolVersion, PluginId: id}}}); err != nil {
		return fmt.Errorf("pluginsdk: hello: %w", err)
	}
	first, err := stream.Recv()
	if err != nil {
		return fmt.Errorf("pluginsdk: waiting for welcome: %w", err)
	}
	welcome := first.GetWelcome()
	if welcome == nil {
		return fmt.Errorf("pluginsdk: expected welcome, got %T", first.GetMsg())
	}
	c.locale = welcome.GetLocale()
	c.mqtt = welcome.GetMqtt()
	c.loc = welcome.GetLocation()

	startDone := make(chan error, 1)
	go func() {
		err := safeCall(func() error { return h.Start(ctx, c, json.RawMessage(welcome.GetConfigJson())) })
		if err == nil && !c.ready.Load() {
			err = c.Ready()
		}
		startDone <- err
	}()
	msgs := make(chan *pluginpb.CoreMessage)
	recvDone := make(chan error, 1)
	go func() {
		for {
			m, err := stream.Recv()
			if err != nil {
				recvDone <- err
				return
			}
			select {
			case msgs <- m:
			case <-ctx.Done():
				return
			}
		}
	}()

	for {
		select {
		case <-ctx.Done():
			c.closeSend()
			return nil
		case err := <-startDone:
			startDone = nil
			if err != nil && ctx.Err() == nil {
				c.Logf("error", "start failed: %v", err)
				return fmt.Errorf("pluginsdk: start: %w", err)
			}
		case err := <-recvDone:
			if ctx.Err() != nil || errors.Is(err, io.EOF) {
				return nil
			}
			return fmt.Errorf("pluginsdk: session: %w", err)
		case m := <-msgs:
			switch msg := m.GetMsg().(type) {
			case *pluginpb.CoreMessage_Command:
				go c.command(ctx, h, msg.Command)
			case *pluginpb.CoreMessage_ActionRequest:
				go c.action(ctx, h, msg.ActionRequest)
			case *pluginpb.CoreMessage_SnapshotRequest:
				go c.snapshot(ctx, h, msg.SnapshotRequest)
			case *pluginpb.CoreMessage_StreamRequest:
				go c.streamRequest(ctx, h, msg.StreamRequest)
			case *pluginpb.CoreMessage_ProviderRequest:
				go c.providerRequest(ctx, h, msg.ProviderRequest)
			case *pluginpb.CoreMessage_ConfigChanged:
				if err := safeCall(func() error {
					return h.ConfigChanged(ctx, json.RawMessage(msg.ConfigChanged.GetConfigJson()))
				}); err != nil {
					c.Logf("error", "config change failed: %v", err)
				}
			case *pluginpb.CoreMessage_LocationChanged:
				c.setLocation(msg.LocationChanged.GetLocation())
				if lh, ok := h.(LocationHandler); ok {
					lat, lon, tz, has := c.Location()
					if err := safeCall(func() error { return lh.LocationChanged(ctx, lat, lon, tz, has) }); err != nil {
						c.Logf("error", "location change failed: %v", err)
					}
				}
			case *pluginpb.CoreMessage_Shutdown:
				cancel()
				c.closeSend()
				return nil
			}
		}
	}
}

// safeCall runs f and turns a panic into an error.
func safeCall(f func() error) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = &Error{Code: "plugin_panic", Message: fmt.Sprint(p)}
		}
	}()
	return f()
}

func (c *Client) command(ctx context.Context, h Handler, m *pluginpb.Command) {
	res := &pluginpb.CommandResult{RequestId: m.GetRequestId(), Ok: true}
	var (
		args map[string]any
		err  error
	)
	if m.GetArgsJson() != "" {
		if json.Unmarshal([]byte(m.GetArgsJson()), &args) != nil {
			err = Errorf("invalid_args", "arguments are not a JSON object")
		}
	}
	if args == nil {
		args = map[string]any{}
	}
	if err == nil {
		err = safeCall(func() error { return h.Command(ctx, m.GetExternalCapabilityId(), m.GetName(), args) })
	}
	if err != nil {
		res.Ok = false
		res.ErrorCode, res.Message = errorCode(err)
	}
	_ = c.send(&pluginpb.PluginMessage{Msg: &pluginpb.PluginMessage_CommandResult{CommandResult: res}})
}

func (c *Client) action(ctx context.Context, h Handler, m *pluginpb.ActionRequest) {
	res := &pluginpb.ActionResult{RequestId: m.GetRequestId(), Ok: true}
	var out json.RawMessage
	err := safeCall(func() error {
		var err error
		out, err = h.Action(ctx, m.GetAction(), json.RawMessage(m.GetPayloadJson()))
		return err
	})
	if err == nil && len(out) > 0 && !json.Valid(out) {
		err = Errorf("invalid_result", "action result is not JSON")
	}
	if err != nil {
		res.Ok = false
		res.ErrorCode, _ = errorCode(err)
	} else {
		res.PayloadJson = string(out)
	}
	_ = c.send(&pluginpb.PluginMessage{Msg: &pluginpb.PluginMessage_ActionResult{ActionResult: res}})
	if err != nil {
		c.Logf("warn", "action %s failed: %v", m.GetAction(), err)
	}
}

func (c *Client) snapshot(ctx context.Context, h Handler, m *pluginpb.SnapshotRequest) {
	res := &pluginpb.SnapshotResult{RequestId: m.GetRequestId()}
	var (
		img []byte
		ct  string
	)
	err := safeCall(func() error {
		var err error
		img, ct, err = h.Snapshot(ctx, m.GetExternalCapabilityId())
		return err
	})
	if err == nil && len(img) > MaxSnapshotSize {
		err = Errorf("snapshot_too_large", "snapshot has %d bytes, at most %d allowed", len(img), MaxSnapshotSize)
	}
	if err != nil {
		res.ErrorCode, _ = errorCode(err)
	} else {
		res.Image, res.ContentType = img, ct
	}
	_ = c.send(&pluginpb.PluginMessage{Msg: &pluginpb.PluginMessage_SnapshotResult{SnapshotResult: res}})
	if err != nil {
		c.Logf("warn", "snapshot of %s failed: %v", m.GetExternalCapabilityId(), err)
	}
}

func (c *Client) streamRequest(ctx context.Context, h Handler, m *pluginpb.StreamRequest) {
	res := &pluginpb.StreamResult{RequestId: m.GetRequestId()}
	var (
		src StreamSource
		err error
	)
	if st, ok := h.(Streamer); ok {
		err = safeCall(func() error {
			var err error
			src, err = st.Stream(ctx, m.GetExternalCapabilityId())
			return err
		})
	} else {
		err = Errorf("unsupported", "plugin has no live video")
	}
	if err != nil {
		res.ErrorCode, _ = errorCode(err)
	} else {
		res.Url, res.Kind = src.URL, src.Kind
		if !src.ExpiresAt.IsZero() {
			res.ExpiresAt = timestamppb.New(src.ExpiresAt)
		}
	}
	_ = c.send(&pluginpb.PluginMessage{Msg: &pluginpb.PluginMessage_StreamResult{StreamResult: res}})
	if err != nil {
		c.Logf("warn", "stream of %s failed: %v", m.GetExternalCapabilityId(), err)
	}
}
