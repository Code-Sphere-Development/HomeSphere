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
	"strings"
	"sync"

	"smarthome/pkg/pluginsdk"
)

// Modes (configuration "mode").
const (
	modeReadOnly = "read_only"
	modeControl  = "control"
)

// config is the plugin configuration (plugins/hass/schema.json).
type config struct {
	URL   string `json:"url"`
	Token string `json:"token"`
	Mode  string `json:"mode"`
}

// parseConfig decodes and checks the configuration; URL loses a trailing
// slash, Mode defaults to read_only. Errors never contain the token.
func parseConfig(raw json.RawMessage) (config, error) {
	var c config
	if len(raw) == 0 {
		return c, errors.New("configuration missing: url and token are required")
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		return config{}, errors.New("configuration is not a JSON object")
	}
	c.URL = strings.TrimRight(strings.TrimSpace(c.URL), "/")
	u, err := url.Parse(c.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return config{}, fmt.Errorf("configuration: url must be an http or https URL, got %q", c.URL)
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

func (h *handler) Action(context.Context, string, json.RawMessage) (json.RawMessage, error) {
	return nil, pluginsdk.Errorf("unknown_action", "the Home Assistant bridge has no actions")
}

func (h *handler) Snapshot(ctx context.Context, extCapID string) ([]byte, string, error) {
	return h.bridge().snapshot(ctx, extCapID)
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
