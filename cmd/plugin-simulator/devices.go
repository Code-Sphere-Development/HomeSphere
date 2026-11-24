package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"math/rand/v2"
	"net/http"
	"os"
	"regexp"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

// Failure modes (configuration "failure_mode", action set_failure_mode).
const (
	modeNone        = "none"
	modeNoConfirm   = "no_confirm"  // commands are accepted, no state is reported
	modeUnavailable = "unavailable" // every capability is unreachable
)

const (
	maxEventInterval = 3600
	maxPayloadSize   = 64 << 10 // bytes of an action payload
)

// sink receives the state reports; *pluginsdk.Client implements it.
type sink interface {
	State(extCapID string, avail pluginsdk.Availability, reported any) error
}

// capState is the simulated state of one capability. avail is the
// capability's own availability; failure mode "unavailable" overrides it.
type capState struct {
	def      pluginsdk.Capability
	deviceID string
	avail    pluginsdk.Availability
	reported map[string]any
}

// simulator holds the simulated devices. The device set and its external IDs
// are fixed so tests can rely on them. All state is guarded by mu; state
// reports are sent while holding it, which keeps their order.
type simulator struct {
	out  sink
	defs []pluginsdk.Device // in definition order

	mu       sync.Mutex
	caps     map[string]*capState
	mode     string
	seconds  int           // event_interval_seconds
	wake     chan struct{} // tells the event loop that seconds changed
	tickRand *rand.Rand

	// the MJPEG server of the camera stream, started by the first stream
	// request (stream.go)
	streamSrv *http.Server
	streamURL string

	// testHooks enables action crash (SMARTHOME_TEST_HOOKS=1, see main);
	// exit ends the process (os.Exit, replaced in tests).
	testHooks bool
	exit      func(code int)
}

// crashDelay is how long action crash waits before exiting, so its answer
// reaches the core first.
const crashDelay = 200 * time.Millisecond

// crashExitCode is the exit code of action crash.
const crashExitCode = 3

// capability external IDs, referenced by tests and the tick.
const (
	capTemp    = "sim-temp.temperature"
	capBattery = "sim-temp.battery"
	capDoor    = "sim-door.contact"
)

func newSimulator(out sink) *simulator {
	s := &simulator{out: out, caps: map[string]*capState{}, mode: modeNone, wake: make(chan struct{}, 1),
		tickRand: rand.New(rand.NewPCG(1, 2)), exit: os.Exit}
	add := func(d pluginsdk.Device, states ...capInit) {
		for i := range d.Capabilities {
			c := d.Capabilities[i]
			cs := &capState{def: c, deviceID: d.ExternalID, avail: pluginsdk.Available, reported: states[i].reported}
			if states[i].unavailable {
				cs.avail = pluginsdk.Unavailable
			}
			s.caps[c.ExternalID] = cs
		}
		s.defs = append(s.defs, d)
	}
	ctl := func(ext, key, name, typ, hint string) pluginsdk.Capability {
		return pluginsdk.Capability{ExternalID: ext, Key: key, Name: name, Type: typ, DisplayHint: hint, ConfirmsState: true}
	}
	obs := func(ext, key, name, typ, hint string, attrs map[string]any) pluginsdk.Capability {
		return pluginsdk.Capability{ExternalID: ext, Key: key, Name: name, Type: typ, DisplayHint: hint, Attributes: attrs}
	}
	dev := func(id, name string, ids []pluginsdk.Identifier, caps ...pluginsdk.Capability) pluginsdk.Device {
		return pluginsdk.Device{ExternalID: id, Name: name, Manufacturer: "Smarthome", Model: "Simulator", Identifiers: ids, Capabilities: caps}
	}

	add(dev("sim-lamp", "Simulator Lamp", []pluginsdk.Identifier{{Kind: "mac", Value: "02:00:00:00:00:01"}},
		pluginsdk.Capability{ExternalID: "sim-lamp.light", Key: "light", Name: "Light", Type: pluginsdk.TypeLight, ConfirmsState: true,
			Attributes: map[string]any{"min_kelvin": 1500, "max_kelvin": 9000}}),
		capInit{reported: map[string]any{"on": false, "brightness": 100.0, "color_temp": 3000.0, "color": "#ffffff"}})
	add(dev("sim-lamp-2", "Simulator Lamp 2", nil,
		pluginsdk.Capability{ExternalID: "sim-lamp-2.light", Key: "light", Name: "Light", Type: pluginsdk.TypeLight, ConfirmsState: true,
			Attributes: map[string]any{"min_kelvin": 1500, "max_kelvin": 9000}}),
		capInit{reported: map[string]any{"on": false, "brightness": 100.0, "color_temp": 3000.0, "color": "#ffffff"}})
	add(dev("sim-double-switch", "Simulator Double Switch", nil,
		ctl("sim-double-switch.1", "switch_1", "Switch 1", pluginsdk.TypeSwitch, ""),
		ctl("sim-double-switch.2", "switch_2", "Switch 2", pluginsdk.TypeSwitch, "")),
		capInit{reported: map[string]any{"on": false}}, capInit{reported: map[string]any{"on": false}})
	add(dev("sim-plug", "Simulator Plug", nil, ctl("sim-plug.switch", "switch", "Power", pluginsdk.TypeSwitch, "outlet")),
		capInit{reported: map[string]any{"on": false}})
	add(dev("sim-lock", "Simulator Lock", nil, ctl("sim-lock.lock", "lock", "Lock", pluginsdk.TypeLock, "")),
		capInit{reported: map[string]any{"locked": true}})
	add(dev("sim-camera", "Simulator Camera", nil, obs("sim-camera.camera", "camera", "Camera", pluginsdk.TypeCamera, "", nil)),
		capInit{})
	add(dev("sim-temp", "Simulator Temperature Sensor", nil,
		obs(capTemp, "temperature", "Temperature", pluginsdk.TypeSensor, "temperature", map[string]any{"unit": "°C"}),
		obs(capBattery, "battery", "Battery", pluginsdk.TypeSensor, "battery", map[string]any{"unit": "%"})),
		capInit{reported: map[string]any{"value": 21.5}}, capInit{reported: map[string]any{"value": 87.0}})
	add(dev("sim-door", "Simulator Door Sensor", nil, obs(capDoor, "contact", "Door", pluginsdk.TypeBinarySensor, "door", nil)),
		capInit{reported: map[string]any{"on": false}}) // on = open
	add(dev("sim-thermostat", "Simulator Thermostat", nil, ctl("sim-thermostat.climate", "climate", "Thermostat", pluginsdk.TypeClimate, "")),
		capInit{reported: map[string]any{"mode": "heat", "target_temperature": 21.0, "current_temperature": 20.5}})
	// A wall button for automation tests: action trigger_event with
	// reported {"event":"double_press","seq":N} presses it (a new seq per press).
	add(dev("sim-button", "Simulator Button", nil, obs("sim-button.button", "button", "Button", pluginsdk.TypeEvent, "", nil)),
		capInit{})
	// The TV is offline by default, for "expected offline" tests.
	add(dev("sim-tv", "Simulator TV", nil, ctl("sim-tv.player", "player", "TV", pluginsdk.TypeMediaPlayer, "")),
		capInit{reported: map[string]any{"on": false, "volume": 20.0, "playing": false}, unavailable: true})
	return s
}

type capInit struct {
	reported    map[string]any
	unavailable bool
}

// devices returns the device definitions in a fixed order.
func (s *simulator) devices() []pluginsdk.Device { return slices.Clone(s.defs) }

// reportAll reports the state of every capability.
func (s *simulator) reportAll() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reportAllLocked()
}

func (s *simulator) reportAllLocked() error {
	var first error
	for _, d := range s.defs {
		for _, c := range d.Capabilities {
			if err := s.reportLocked(s.caps[c.ExternalID]); err != nil && first == nil {
				first = err
			}
		}
	}
	return first
}

// effectiveLocked is the availability a capability is reported with.
func (s *simulator) effectiveLocked(c *capState) pluginsdk.Availability {
	if s.mode == modeUnavailable {
		return pluginsdk.Unavailable
	}
	return c.avail
}

func (s *simulator) reportLocked(c *capState) error {
	avail := s.effectiveLocked(c)
	var rep any
	if avail == pluginsdk.Available && c.reported != nil {
		rep = c.reported
	}
	return s.out.State(c.def.ExternalID, avail, rep)
}

func (s *simulator) interval() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seconds
}

// applyConfig applies the plugin configuration; absent keys mean defaults.
func (s *simulator) applyConfig(raw json.RawMessage) error {
	cfg := struct {
		FailureMode *string `json:"failure_mode"`
		Interval    *int    `json:"event_interval_seconds"`
	}{}
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return pluginsdk.Errorf("invalid_config", "config is not a JSON object")
		}
	}
	mode, seconds := modeNone, 0
	if cfg.FailureMode != nil {
		mode = *cfg.FailureMode
	}
	if cfg.Interval != nil {
		seconds = *cfg.Interval
	}
	if !validMode(mode) {
		return pluginsdk.Errorf("invalid_config", "failure_mode %q unknown", mode)
	}
	if seconds < 0 || seconds > maxEventInterval {
		return pluginsdk.Errorf("invalid_config", "event_interval_seconds must be 0..%d", maxEventInterval)
	}
	s.mu.Lock()
	changed := s.mode != mode
	s.mode, s.seconds = mode, seconds
	var err error
	if changed {
		err = s.reportAllLocked()
	}
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
	return err
}

func validMode(m string) bool { return m == modeNone || m == modeNoConfirm || m == modeUnavailable }

// setFailureMode switches the failure mode and reports every state anew, so
// the core sees capabilities become unavailable or reachable again.
func (s *simulator) setFailureMode(mode string) error {
	if !validMode(mode) {
		return pluginsdk.Errorf("invalid_mode", "failure mode %q unknown", mode)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mode = mode
	return s.reportAllLocked()
}

// command executes a command of the core on a simulated capability and
// reports the resulting state with the keys of the pluginsdk state-key
// contract, so the core can confirm it. Argument names and ranges are the
// ones of devices.Commands.
func (s *simulator) command(_ context.Context, extCapID, name string, args map[string]any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.caps[extCapID]
	if c == nil {
		return pluginsdk.Errorf("unknown_capability", "no capability %q", extCapID)
	}
	if s.effectiveLocked(c) == pluginsdk.Unavailable {
		return pluginsdk.ErrUnavailable
	}
	next, err := apply(c.def.Type, c.reported, name, args)
	if err != nil {
		return err
	}
	if s.mode == modeNoConfirm {
		return nil // accepted, but never confirmed
	}
	c.reported = next
	return s.reportLocked(c)
}

// apply computes the state after a command (a new map; state is unchanged).
func apply(typ string, state map[string]any, name string, args map[string]any) (map[string]any, error) {
	next := cloneMap(state)
	set := func(kv ...any) {
		for i := 0; i < len(kv); i += 2 {
			next[kv[i].(string)] = kv[i+1]
		}
	}
	unknown := func() (map[string]any, error) {
		return nil, pluginsdk.Errorf("unknown_command", "%s does not accept %q", typ, name)
	}
	switch typ {
	case pluginsdk.TypeSwitch, pluginsdk.TypeLight, pluginsdk.TypeMediaPlayer:
		switch name {
		case "turn_on":
			set("on", true)
			return next, nil
		case "turn_off":
			set("on", false)
			return next, nil
		case "toggle":
			if typ == pluginsdk.TypeMediaPlayer {
				return unknown()
			}
			on, _ := state["on"].(bool)
			set("on", !on)
			return next, nil
		}
	case pluginsdk.TypeLock:
		switch name {
		case "lock", "unlock":
			set("locked", name == "lock")
			return next, nil
		}
	}
	switch typ + "/" + name {
	case "light/set_brightness":
		v, err := numArg(args, "value", 0, 100)
		if err != nil {
			return nil, err
		}
		set("brightness", v, "on", v > 0)
	case "light/set_color_temp":
		v, err := numArg(args, "kelvin", 1500, 9000)
		if err != nil {
			return nil, err
		}
		set("color_temp", v)
	case "light/set_color":
		v, _ := args["rgb"].(string)
		if !rgbPattern.MatchString(v) {
			return nil, pluginsdk.Errorf("invalid_args", "rgb must be #rrggbb")
		}
		set("color", v)
	case "climate/set_mode":
		v, _ := args["mode"].(string)
		if !slices.Contains([]string{"off", "heat", "cool", "auto"}, v) {
			return nil, pluginsdk.Errorf("invalid_args", "mode must be off, heat, cool or auto")
		}
		set("mode", v)
	case "climate/set_target_temperature":
		v, err := numArg(args, "value", -50, 100)
		if err != nil {
			return nil, err
		}
		set("target_temperature", v)
	case "media_player/set_volume":
		v, err := numArg(args, "value", 0, 100)
		if err != nil {
			return nil, err
		}
		set("volume", v)
	case "media_player/play", "media_player/pause":
		set("playing", name == "play")
	case "media_player/next", "media_player/previous":
		// no state change; the player just moves on
	default:
		return unknown()
	}
	return next, nil
}

var rgbPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func cloneMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m)+2)
	for k, v := range m {
		out[k] = v
	}
	return out
}

func numArg(args map[string]any, name string, lo, hi float64) (float64, error) {
	v, ok := args[name].(float64)
	if !ok || math.IsNaN(v) || math.IsInf(v, 0) || v < lo || v > hi {
		return 0, pluginsdk.Errorf("invalid_args", "%s must be a number from %g to %g", name, lo, hi)
	}
	return v, nil
}

// triggerPayload is the payload of action trigger_event.
type triggerPayload struct {
	ExternalCapabilityID string          `json:"external_capability_id"`
	Reported             json.RawMessage `json:"reported"`
	Availability         string          `json:"availability"`
}

// action runs the plugin's UI actions (see plugin.yaml).
func (s *simulator) action(_ context.Context, name string, payload json.RawMessage) (json.RawMessage, error) {
	if len(payload) > maxPayloadSize {
		return nil, pluginsdk.Errorf("payload_too_large", "payload is larger than %d bytes", maxPayloadSize)
	}
	switch name {
	case "trigger_event":
		return s.triggerEvent(payload)
	case "set_failure_mode":
		var p struct {
			Mode string `json:"mode"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return nil, pluginsdk.Errorf("invalid_payload", "payload is not a JSON object")
		}
		if err := s.setFailureMode(p.Mode); err != nil {
			return nil, err
		}
		return json.RawMessage(`{"ok":true}`), nil
	case "list_devices":
		return s.listDevices()
	case "crash":
		if s.testHooks {
			return s.crash()
		}
	}
	return nil, pluginsdk.Errorf("unknown_action", "no action %q", name)
}

// triggerEvent sets the availability and merges keys into the reported state
// of one of the simulator's capabilities and reports it, as if the device had
// changed by itself.
func (s *simulator) triggerEvent(payload json.RawMessage) (json.RawMessage, error) {
	var p triggerPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return nil, pluginsdk.Errorf("invalid_payload", "payload is not a JSON object")
	}
	var patch map[string]any
	if len(p.Reported) > 0 && string(p.Reported) != "null" {
		if err := json.Unmarshal(p.Reported, &patch); err != nil {
			return nil, pluginsdk.Errorf("invalid_payload", "reported must be a JSON object")
		}
	}
	avail := pluginsdk.Available
	switch pluginsdk.Availability(p.Availability) {
	case "", pluginsdk.Available:
	case pluginsdk.Unavailable, pluginsdk.Unknown:
		avail = pluginsdk.Availability(p.Availability)
	default:
		return nil, pluginsdk.Errorf("invalid_payload", "availability %q unknown", p.Availability)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.caps[p.ExternalCapabilityID]
	if c == nil {
		return nil, pluginsdk.Errorf("unknown_capability", "no capability %q in this plugin", p.ExternalCapabilityID)
	}
	c.avail = avail
	if len(patch) > 0 {
		c.reported = cloneMap(c.reported)
		for k, v := range patch {
			c.reported[k] = v
		}
	}
	if err := s.reportLocked(c); err != nil {
		return nil, err
	}
	return json.RawMessage(`{"ok":true}`), nil
}

// crash (test hook) answers and then ends the process with a non-zero
// exit code, as a crashing plugin would; the core restarts it.
func (s *simulator) crash() (json.RawMessage, error) {
	exit := s.exit
	go func() {
		time.Sleep(crashDelay)
		exit(crashExitCode)
	}()
	return json.RawMessage(`{"ok":true}`), nil
}

func (s *simulator) listDevices() (json.RawMessage, error) {
	type capOut struct {
		ID       string         `json:"id"`
		Key      string         `json:"key"`
		Name     string         `json:"name"`
		Type     string         `json:"type"`
		Avail    string         `json:"availability"`
		Reported map[string]any `json:"reported,omitempty"`
	}
	type devOut struct {
		ID   string   `json:"id"`
		Name string   `json:"name"`
		Caps []capOut `json:"capabilities"`
	}
	s.mu.Lock()
	out := struct {
		FailureMode string   `json:"failure_mode"`
		Devices     []devOut `json:"devices"`
	}{FailureMode: s.mode, Devices: []devOut{}}
	for _, d := range s.defs {
		do := devOut{ID: d.ExternalID, Name: d.Name}
		for _, c := range d.Capabilities {
			cs := s.caps[c.ExternalID]
			do.Caps = append(do.Caps, capOut{ID: c.ExternalID, Key: c.Key, Name: c.Name, Type: c.Type,
				Avail: string(s.effectiveLocked(cs)), Reported: cloneMap(cs.reported)})
		}
		out.Devices = append(out.Devices, do)
	}
	s.mu.Unlock()
	sort.Slice(out.Devices, func(i, j int) bool { return out.Devices[i].ID < out.Devices[j].ID })
	return json.Marshal(out)
}

// tick makes the sensors change by themselves: a drifting temperature, a
// slowly draining battery and a door that opens and closes.
func (s *simulator) tick() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mode == modeNoConfirm {
		return // also spontaneous events are held back
	}
	t := s.caps[capTemp]
	if v, ok := t.reported["value"].(float64); ok {
		v = math.Round(math.Min(30, math.Max(15, v+(s.tickRand.Float64()-0.5)))*10) / 10
		t.reported = map[string]any{"value": v}
	}
	b := s.caps[capBattery]
	if v, ok := b.reported["value"].(float64); ok {
		b.reported = map[string]any{"value": math.Max(1, v-1)}
	}
	d := s.caps[capDoor]
	open, _ := d.reported["on"].(bool)
	d.reported = map[string]any{"on": !open}
	for _, c := range []*capState{t, b, d} {
		_ = s.reportLocked(c)
	}
}

// snapshot returns the picture of a camera.
func (s *simulator) snapshot(_ context.Context, extCapID string) ([]byte, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.caps[extCapID]
	if c == nil || c.def.Type != pluginsdk.TypeCamera {
		return nil, "", pluginsdk.Errorf("unknown_capability", "no camera %q", extCapID)
	}
	if s.effectiveLocked(c) == pluginsdk.Unavailable {
		return nil, "", pluginsdk.ErrUnavailable
	}
	return snapshotPNG(), "image/png", nil
}

// snapshotPNG is the camera picture, a 640x360 test image generated once.
var snapshotPNG = sync.OnceValue(func() []byte {
	const w, h = 640, 360
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.RGBA{R: uint8(x * 255 / w), G: uint8(y * 255 / h), B: 160, A: 255}
			if x%80 == 0 || y%60 == 0 { // grid
				c = color.RGBA{R: 255, G: 255, B: 255, A: 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic(fmt.Sprintf("simulator: encode snapshot: %v", err))
	}
	return buf.Bytes()
})
