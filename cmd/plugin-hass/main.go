// Command plugin-hass is the Home Assistant bridge: it mirrors the devices
// of an existing Home Assistant instance over HA's WebSocket API, read-only
// unless the configuration sets mode "control". See plugins/hass/plugin.yaml.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

// knownDevicesFile in the plugin's data directory holds the devices last
// reported to the core.
const knownDevicesFile = "known_devices.json"

// Modes (configuration "mode").
const (
	modeReadOnly = "read_only"
	modeControl  = "control"
)

// defaultExcludeDomains are HA domains not imported unless the
// configuration's exclude_domains says otherwise (plugins/hass/schema.json).
var defaultExcludeDomains = []string{"automation", "zone", "sun", "update", "persistent_notification",
	"conversation", "tts", "stt", "wake_word", "tag", "event"}

// config is the plugin configuration (plugins/hass/schema.json).
type config struct {
	URL            string    `json:"url"`
	Token          string    `json:"token"`
	Mode           string    `json:"mode"`
	ExcludeDomains *[]string `json:"exclude_domains"` // nil: defaultExcludeDomains

	exclude map[string]bool // ExcludeDomains as a set
}

// parseConfig decodes and checks the configuration; URL loses a trailing
// slash, Mode defaults to read_only. Errors contain neither the token nor
// the URL (which might carry credentials).
func parseConfig(raw json.RawMessage) (config, error) {
	var c config
	if len(raw) == 0 {
		return c, errors.New("configuration missing: url and token are required")
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		return config{}, errors.New("configuration is not a JSON object of the expected shape")
	}
	c.URL = strings.TrimRight(strings.TrimSpace(c.URL), "/")
	u, err := url.Parse(c.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return config{}, errors.New("configuration: url must be an http or https URL")
	}
	if u.User != nil {
		return config{}, errors.New("configuration: url must not contain credentials; use the token field")
	}
	if c.Token == "" {
		return config{}, errors.New("configuration: token is required")
	}
	switch c.Mode {
	case "":
		c.Mode = modeReadOnly
	case modeReadOnly, modeControl:
	default:
		return config{}, fmt.Errorf("configuration: mode must be %s or %s", modeReadOnly, modeControl)
	}
	domains := defaultExcludeDomains
	if c.ExcludeDomains != nil {
		domains = *c.ExcludeDomains
	}
	c.exclude = make(map[string]bool, len(domains))
	for _, d := range domains {
		c.exclude[d] = true
	}
	return c, nil
}

type handler struct {
	newBridge func(sink) *bridge // nil: newBridge; tests shorten the timing

	mu    sync.Mutex
	b     *bridge         // set by Start
	early json.RawMessage // configuration changed before Start set b up
	wg    sync.WaitGroup
}

func (h *handler) Start(ctx context.Context, c *pluginsdk.Client, config json.RawMessage) error {
	return h.start(ctx, c, config)
}

// start sets the bridge up and returns at once, so the plugin reports Ready
// even while Home Assistant is unreachable (devices of the last run stay in
// the core as unknown); the bridge keeps trying in the background. Without
// a valid configuration it waits for ConfigChanged.
func (h *handler) start(ctx context.Context, out sink, raw json.RawMessage) error {
	mk := h.newBridge
	if mk == nil {
		mk = newBridge
	}
	b := mk(out)
	if dir := os.Getenv(pluginsdk.EnvData); dir != "" && b.stateFile == "" {
		b.stateFile = filepath.Join(dir, knownDevicesFile)
	}
	b.loadKnown()
	h.mu.Lock()
	if h.early != nil {
		raw = h.early
	}
	if err := b.applyConfig(raw); err != nil {
		out.Logf("error", "Home Assistant bridge not started: %v", err)
	}
	h.b = b
	h.mu.Unlock()
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		b.run(ctx)
	}()
	return nil
}

// bridge returns the bridge; the SDK sends commands and snapshot requests
// only after Start returned, so it is set then.
func (h *handler) bridge() *bridge {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.b
}

// wait blocks until the bridge stopped (after the Start context ended).
func (h *handler) wait() { h.wg.Wait() }

func (h *handler) Command(ctx context.Context, extCapID, name string, args map[string]any) error {
	return h.bridge().command(ctx, extCapID, name, args)
}

// Action runs list_automations (read-only); the bridge has no other actions.
func (h *handler) Action(ctx context.Context, action string, payload json.RawMessage) (json.RawMessage, error) {
	if action == actionListAutomations {
		return h.listAutomations(ctx, payload)
	}
	return nil, pluginsdk.Errorf("unknown_action", "the Home Assistant bridge has no action %q", action)
}

func (h *handler) Snapshot(ctx context.Context, extCapID string) ([]byte, string, error) {
	return h.bridge().snapshot(ctx, extCapID)
}

// Stream makes the handler a pluginsdk.Streamer.
func (h *handler) Stream(ctx context.Context, extCapID string) (pluginsdk.StreamSource, error) {
	return h.bridge().stream(ctx, extCapID)
}

// ConfigChanged runs concurrently with Start (both are driven by the SDK's
// receive loop); a change arriving first is kept for Start.
func (h *handler) ConfigChanged(_ context.Context, config json.RawMessage) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.b == nil {
		if _, err := parseConfig(config); err != nil {
			return err
		}
		h.early = append(json.RawMessage(nil), config...)
		return nil
	}
	return h.b.applyConfig(config)
}

func main() { pluginsdk.Run("hass", &handler{}) }
