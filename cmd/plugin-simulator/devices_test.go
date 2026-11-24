package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image/jpeg"
	"image/png"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
	"smarthome/internal/devices"
)

type stateCall struct {
	ext      string
	avail    pluginsdk.Availability
	reported map[string]any
}

type fakeSink struct {
	mu    sync.Mutex
	calls []stateCall
}

func (f *fakeSink) State(ext string, a pluginsdk.Availability, reported any) error {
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
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, stateCall{ext, a, m})
	return nil
}

func (f *fakeSink) reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = nil
}

func (f *fakeSink) last(ext string) (stateCall, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.calls) - 1; i >= 0; i-- {
		if f.calls[i].ext == ext {
			return f.calls[i], true
		}
	}
	return stateCall{}, false
}

func (f *fakeSink) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func started(t *testing.T) (*simulator, *fakeSink) {
	t.Helper()
	sink := &fakeSink{}
	s := newSimulator(sink)
	if err := s.reportAll(); err != nil {
		t.Fatal(err)
	}
	return s, sink
}

func TestSimulatorDeviceSet(t *testing.T) {
	s, _ := started(t)
	want := map[string][]string{
		"sim-lamp": {"light"}, "sim-lamp-2": {"light"}, "sim-double-switch": {"switch", "switch"}, "sim-plug": {"switch"}, "sim-lock": {"lock"},
		"sim-camera": {"camera"}, "sim-temp": {"sensor", "sensor"}, "sim-door": {"binary_sensor"},
		"sim-thermostat": {"climate"}, "sim-tv": {"media_player"}, "sim-button": {"event"},
	}
	got := map[string][]string{}
	seen := map[string]bool{}
	for _, d := range s.devices() {
		for _, c := range d.Capabilities {
			got[d.ExternalID] = append(got[d.ExternalID], c.Type)
			if seen[c.ExternalID] {
				t.Errorf("duplicate capability id %s", c.ExternalID)
			}
			seen[c.ExternalID] = true
			if !c.ConfirmsState && len(devices.Commands(devices.CapType(c.Type))) > 0 {
				t.Errorf("%s: controllable capability must confirm state", c.ExternalID)
			}
			if c.DisplayHint != "" && !devices.DisplayCompatible(devices.DisplayType(c.DisplayHint), devices.CapType(c.Type)) {
				t.Errorf("%s: display hint %q incompatible with %s", c.ExternalID, c.DisplayHint, c.Type)
			}
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("devices = %v, want %v", got, want)
	}
	for _, d := range s.devices() {
		switch d.ExternalID {
		case "sim-lamp":
			if len(d.Identifiers) != 1 || d.Identifiers[0] != (pluginsdk.Identifier{Kind: "mac", Value: "02:00:00:00:00:01"}) {
				t.Errorf("sim-lamp identifiers = %v", d.Identifiers)
			}
		case "sim-plug":
			if d.Capabilities[0].DisplayHint != "outlet" {
				t.Errorf("sim-plug hint = %q", d.Capabilities[0].DisplayHint)
			}
		}
	}
}

func TestSimulatorInitialStates(t *testing.T) {
	_, sink := started(t)
	if c, _ := sink.last("sim-tv.player"); c.avail != pluginsdk.Unavailable {
		t.Errorf("tv availability = %s, want unavailable", c.avail)
	}
	if c, _ := sink.last("sim-lamp.light"); c.avail != pluginsdk.Available || c.reported["on"] != false {
		t.Errorf("lamp = %+v", c)
	}
}

func TestSimulatorLampFollowsCommands(t *testing.T) {
	s, sink := started(t)
	ctx := context.Background()
	if err := s.command(ctx, "sim-lamp.light", "turn_on", nil); err != nil {
		t.Fatal(err)
	}
	if c, _ := sink.last("sim-lamp.light"); c.reported["on"] != true {
		t.Errorf("after turn_on: %+v", c)
	}
	if err := s.command(ctx, "sim-lamp.light", "set_brightness", map[string]any{"value": 40.0}); err != nil {
		t.Fatal(err)
	}
	if c, _ := sink.last("sim-lamp.light"); c.reported["brightness"] != 40.0 {
		t.Errorf("after set_brightness: %+v", c)
	}
}

func TestSimulatorNoConfirmMode(t *testing.T) {
	s, sink := started(t)
	if err := s.setFailureMode("no_confirm"); err != nil {
		t.Fatal(err)
	}
	sink.reset()
	if err := s.command(context.Background(), "sim-lamp.light", "turn_on", nil); err != nil {
		t.Fatalf("command must be accepted: %v", err)
	}
	if n := sink.count(); n != 0 {
		t.Errorf("no_confirm sent %d state updates", n)
	}
}

func TestSimulatorUnavailableMode(t *testing.T) {
	s, sink := started(t)
	if err := s.setFailureMode("unavailable"); err != nil {
		t.Fatal(err)
	}
	if c, _ := sink.last("sim-lamp.light"); c.avail != pluginsdk.Unavailable || c.reported != nil {
		t.Errorf("lamp = %+v, want unavailable without value", c)
	}
	err := s.command(context.Background(), "sim-lamp.light", "turn_on", nil)
	if !errors.Is(err, pluginsdk.ErrUnavailable) {
		t.Errorf("command error = %v, want ErrUnavailable", err)
	}
	if err := s.setFailureMode("none"); err != nil {
		t.Fatal(err)
	}
	if c, _ := sink.last("sim-lamp.light"); c.avail != pluginsdk.Available {
		t.Errorf("after none: %+v", c)
	}
	// The TV stays unavailable on its own.
	if c, _ := sink.last("sim-tv.player"); c.avail != pluginsdk.Unavailable {
		t.Errorf("tv: %+v", c)
	}
}

func TestSimulatorRejectsBadInput(t *testing.T) {
	s, _ := started(t)
	ctx := context.Background()
	for name, args := range map[string]map[string]any{
		"set_brightness":  {"value": 101.0},
		"set_color_temp":  {"kelvin": 100.0},
		"set_color":       {"rgb": "red"},
		"toggle":          nil,
		"no_such_command": nil,
	} {
		err := s.command(ctx, "sim-lamp.light", name, args)
		if name == "toggle" {
			if err != nil {
				t.Errorf("toggle: %v", err)
			}
			continue
		}
		if err == nil {
			t.Errorf("%s %v accepted", name, args)
		}
	}
	if err := s.command(ctx, "nope", "turn_on", nil); err == nil {
		t.Error("unknown capability accepted")
	}
	if err := s.command(ctx, "sim-door.contact", "turn_on", nil); err == nil {
		t.Error("command to a sensor accepted")
	}
	if err := s.setFailureMode("bogus"); err == nil {
		t.Error("bogus failure mode accepted")
	}
}

// desiredKeys mirrors the state-key contract (pluginsdk doc.go, "State keys")
// that devices.desiredFor applies: the key a command's argument ends up in.
var desiredKeys = map[string]struct{ key, arg string }{
	"set_brightness":         {"brightness", "value"},
	"set_color_temp":         {"color_temp", "kelvin"},
	"set_color":              {"color", "rgb"},
	"set_position":           {"position", "value"},
	"set_mode":               {"mode", "mode"},
	"set_target_temperature": {"target_temperature", "value"},
	"set_percentage":         {"percentage", "value"},
	"set_value":              {"value", "value"},
	"select_option":          {"option", "option"},
	"set_volume":             {"volume", "value"},
}

// argVariants returns argument sets for a command: the range boundaries and
// the middle of each numeric parameter.
func argVariants(spec devices.CommandSpec) []map[string]any {
	if len(spec.Params) == 0 {
		return []map[string]any{nil}
	}
	p := spec.Params[0] // every command has at most one parameter
	var vals []any
	switch p.Kind {
	case devices.ParamNumber:
		lo, hi := 0.0, 30.0
		if p.Min != nil {
			lo = *p.Min
		}
		if p.Max != nil {
			hi = *p.Max
		}
		vals = []any{lo, (lo + hi) / 2, hi}
	case devices.ParamColor:
		vals = []any{"#112233", "#ffffff"}
	case devices.ParamString:
		vals = []any{"heat", "cool", "off", "auto"}
	}
	var out []map[string]any
	for _, v := range vals {
		out = append(out, map[string]any{p.Name: v})
	}
	return out
}

func equalValue(a, b any) bool {
	fa, aok := a.(float64)
	fb, bok := b.(float64)
	if aok && bok {
		return fa == fb
	}
	return reflect.DeepEqual(a, b)
}

// TestSimulatorCommandsSatisfyContract: for every simulated capability every
// command the core offers (devices.Commands) is accepted and yields a reported
// state that contains the desired keys the core derives from the command.
func TestSimulatorCommandsSatisfyContract(t *testing.T) {
	s, sink := started(t)
	ctx := context.Background()
	// Make the offline TV reachable for this test.
	if _, err := s.action(ctx, "trigger_event", json.RawMessage(`{"external_capability_id":"sim-tv.player","reported":{"on":false,"volume":20}}`)); err != nil {
		t.Fatal(err)
	}
	commandsSeen := 0
	for _, d := range s.devices() {
		for _, c := range d.Capabilities {
			for _, spec := range devices.Commands(devices.CapType(c.Type)) {
				for _, args := range argVariants(spec) {
					commandsSeen++
					sink.reset()
					if err := s.command(ctx, c.ExternalID, spec.Name, args); err != nil {
						t.Errorf("%s %s %v: %v", c.ExternalID, spec.Name, args, err)
						continue
					}
					got, ok := sink.last(c.ExternalID)
					if !ok {
						t.Errorf("%s %s %v: no state reported", c.ExternalID, spec.Name, args)
						continue
					}
					if got.avail != pluginsdk.Available {
						t.Errorf("%s %s: availability %s", c.ExternalID, spec.Name, got.avail)
					}
					var want map[string]any
					switch spec.Name {
					case "turn_on", "turn_off":
						want = map[string]any{"on": spec.Name == "turn_on"}
					case "lock", "unlock":
						want = map[string]any{"locked": spec.Name == "lock"}
					case "arm_home", "arm_away", "arm_night":
						want = map[string]any{"mode": "armed_" + spec.Name[4:]}
					case "disarm":
						want = map[string]any{"mode": "disarmed"}
					case "toggle":
						// the state must have flipped relative to the previous call below
					default:
						if k, ok := desiredKeys[spec.Name]; ok {
							want = map[string]any{k.key: args[k.arg]}
						}
					}
					for k, v := range want {
						if !equalValue(got.reported[k], v) {
							t.Errorf("%s %s %v: reported[%q] = %v, want %v (state %v)", c.ExternalID, spec.Name, args, k, got.reported[k], v, got.reported)
						}
					}
				}
			}
		}
	}
	if commandsSeen < 30 {
		t.Errorf("only %d command variants exercised", commandsSeen)
	}
}

func TestSimulatorToggleFlips(t *testing.T) {
	s, sink := started(t)
	ctx := context.Background()
	before, _ := sink.last("sim-plug.switch")
	if err := s.command(ctx, "sim-plug.switch", "toggle", nil); err != nil {
		t.Fatal(err)
	}
	after, _ := sink.last("sim-plug.switch")
	if after.reported["on"] == before.reported["on"] {
		t.Errorf("toggle did not flip: %v -> %v", before.reported, after.reported)
	}
}

func TestSimulatorTriggerEvent(t *testing.T) {
	s, sink := started(t)
	ctx := context.Background()
	if _, err := s.action(ctx, "trigger_event", json.RawMessage(`{"external_capability_id":"sim-door.contact","reported":{"on":true}}`)); err != nil {
		t.Fatal(err)
	}
	if c, _ := sink.last("sim-door.contact"); c.reported["on"] != true {
		t.Errorf("door = %+v", c)
	}
	if _, err := s.action(ctx, "trigger_event", json.RawMessage(`{"external_capability_id":"sim-tv.player","availability":"unavailable"}`)); err != nil {
		t.Fatal(err)
	}
	bad := map[string]string{
		"foreign capability": `{"external_capability_id":"other.cap","reported":{"on":true}}`,
		"missing id":         `{"reported":{"on":true}}`,
		"reported not obj":   `{"external_capability_id":"sim-door.contact","reported":[1]}`,
		"bad availability":   `{"external_capability_id":"sim-door.contact","availability":"maybe"}`,
		"not json":           `nope`,
		"too large":          `{"external_capability_id":"sim-door.contact","reported":{"x":"` + string(bytes.Repeat([]byte("a"), 64<<10)) + `"}}`,
	}
	for name, p := range bad {
		sink.reset()
		if _, err := s.action(ctx, "trigger_event", json.RawMessage(p)); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if sink.count() != 0 {
			t.Errorf("%s: state reported", name)
		}
	}
	if _, err := s.action(ctx, "no_such", nil); err == nil {
		t.Error("unknown action accepted")
	}
}

func TestSimulatorSetFailureModeAction(t *testing.T) {
	s, sink := started(t)
	ctx := context.Background()
	if _, err := s.action(ctx, "set_failure_mode", json.RawMessage(`{"mode":"unavailable"}`)); err != nil {
		t.Fatal(err)
	}
	if c, _ := sink.last("sim-lock.lock"); c.avail != pluginsdk.Unavailable {
		t.Errorf("lock = %+v", c)
	}
	if _, err := s.action(ctx, "set_failure_mode", json.RawMessage(`{"mode":"x"}`)); err == nil {
		t.Error("bad mode accepted")
	}
}

func TestSimulatorListDevicesAction(t *testing.T) {
	s, _ := started(t)
	out, err := s.action(context.Background(), "list_devices", nil)
	if err != nil {
		t.Fatal(err)
	}
	var res struct {
		FailureMode string `json:"failure_mode"`
		Devices     []struct {
			ID           string `json:"id"`
			Name         string `json:"name"`
			Capabilities []struct {
				ID       string         `json:"id"`
				Type     string         `json:"type"`
				Avail    string         `json:"availability"`
				Reported map[string]any `json:"reported"`
			} `json:"capabilities"`
		} `json:"devices"`
	}
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatal(err)
	}
	if res.FailureMode != "none" || len(res.Devices) != 11 || res.Devices[0].ID != "sim-button" {
		// sorted by ID: sim-button first
		t.Errorf("result = %+v", res)
	}
}

func TestSimulatorConfig(t *testing.T) {
	s, sink := started(t)
	if err := s.applyConfig(json.RawMessage(`{"failure_mode":"unavailable","event_interval_seconds":5}`)); err != nil {
		t.Fatal(err)
	}
	if c, _ := sink.last("sim-lamp.light"); c.avail != pluginsdk.Unavailable {
		t.Errorf("lamp = %+v", c)
	}
	if s.interval() != 5 {
		t.Errorf("interval = %d", s.interval())
	}
	for _, bad := range []string{`{"failure_mode":"x"}`, `{"event_interval_seconds":-1}`, `{"event_interval_seconds":3601}`} {
		if err := s.applyConfig(json.RawMessage(bad)); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	if err := s.applyConfig(nil); err != nil {
		t.Errorf("empty config: %v", err)
	}
}

func TestSimulatorTick(t *testing.T) {
	s, sink := started(t)
	sink.reset()
	s.tick()
	if _, ok := sink.last("sim-temp.temperature"); !ok {
		t.Error("tick reported no temperature")
	}
	if _, ok := sink.last("sim-door.contact"); !ok {
		t.Error("tick reported no door state")
	}
}

func TestSimulatorSnapshot(t *testing.T) {
	s, _ := started(t)
	img, ct, err := s.snapshot(context.Background(), "sim-camera.camera")
	if err != nil {
		t.Fatal(err)
	}
	if ct != "image/png" {
		t.Errorf("content type %q", ct)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(img))
	if err != nil || cfg.Width != 640 || cfg.Height != 360 {
		t.Errorf("png config = %+v, %v", cfg, err)
	}
	if _, _, err := s.snapshot(context.Background(), "sim-lamp.light"); err == nil {
		t.Error("snapshot of a lamp accepted")
	}
}

// TestSimulatorCrashHook: action crash (Abnahmetest "Plugin-Absturz") is
// refused unless the test hooks are on; with them it answers and then ends
// the process with a non-zero exit code.
func TestSimulatorCrashHook(t *testing.T) {
	s, _ := started(t)
	exited := make(chan int, 1)
	s.exit = func(code int) { exited <- code }
	_, err := s.action(context.Background(), "crash", nil)
	var pe *pluginsdk.Error
	if !errors.As(err, &pe) || pe.Code != "unknown_action" {
		t.Fatalf("crash without test hooks: %v, want unknown_action", err)
	}
	select {
	case code := <-exited:
		t.Fatalf("exited with %d without test hooks", code)
	case <-time.After(3 * crashDelay):
	}

	s.testHooks = true
	out, err := s.action(context.Background(), "crash", nil)
	if err != nil || string(out) != `{"ok":true}` {
		t.Fatalf("crash: %s %v", out, err)
	}
	select {
	case code := <-exited:
		if code == 0 {
			t.Fatal("crash exited with 0")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("crash did not exit")
	}
}

func TestSimulatorStream(t *testing.T) {
	s, _ := started(t)
	t.Cleanup(s.closeStream)
	src, err := s.stream(context.Background(), "sim-camera.camera")
	if err != nil {
		t.Fatal(err)
	}
	if src.Kind != pluginsdk.StreamMJPEG || src.ExpiresAt.Before(time.Now()) {
		t.Fatalf("source %+v", src)
	}
	u, err := url.Parse(src.URL)
	if err != nil || u.Scheme != "http" || !strings.HasPrefix(u.Host, "127.0.0.1:") || u.Port() == "" {
		t.Fatalf("url %q: %v", src.URL, err)
	}
	again, err := s.stream(context.Background(), "sim-camera.camera")
	if err != nil || again.URL != src.URL {
		t.Errorf("second request started another server: %q vs %q (%v)", again.URL, src.URL, err)
	}

	resp, err := http.Get(src.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	mt, params, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || mt != "multipart/x-mixed-replace" || params["boundary"] == "" {
		t.Fatalf("content type %q: %v", resp.Header.Get("Content-Type"), err)
	}
	mr := multipart.NewReader(resp.Body, params["boundary"])
	var first []byte
	for i := 0; i < 2; i++ {
		part, err := mr.NextPart()
		if err != nil {
			t.Fatalf("frame %d: %v", i, err)
		}
		if ct := part.Header.Get("Content-Type"); ct != "image/jpeg" {
			t.Fatalf("frame %d type %q", i, ct)
		}
		data, err := io.ReadAll(part)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := jpeg.Decode(bytes.NewReader(data)); err != nil {
			t.Fatalf("frame %d is no JPEG: %v", i, err)
		}
		if i == 0 {
			first = data
		} else if bytes.Equal(first, data) {
			t.Error("the stream shows the same frame twice")
		}
	}

	if _, err := s.stream(context.Background(), "sim-lamp.light"); err == nil {
		t.Error("stream of a lamp accepted")
	}
}
