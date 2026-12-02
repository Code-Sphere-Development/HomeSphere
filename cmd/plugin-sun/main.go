// Command plugin-sun is the built-in sun plugin: one device "Sonne" with the
// sun's position (elevation, azimuth, phase), the times of the day (dawn,
// sunrise, solar noon, sunset, dusk), the next sunrise and sunset and an
// event capability that fires when one of them is reached. Everything is
// calculated locally (internal/solar) from the home's location, which the core
// passes to plugins that declare needs: [location]; there is no network
// access and no configuration.
package main

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

func main() { pluginsdk.Run("sun", &handler{}) }

type handler struct {
	mu sync.Mutex // Start and LocationChanged run concurrently
	e  *engine
}

// Start reports the device and the first state and returns; the engine runs
// in the background until the context ends.
func (h *handler) Start(ctx context.Context, c *pluginsdk.Client, _ json.RawMessage) error {
	e := newEngine(c, time.Now, c.Locale())
	if err := c.UpsertDevice(e.device()); err != nil {
		return err
	}
	// Holding the lock from reading the location to publishing the engine
	// means a LocationChanged is either seen here or applied after.
	h.mu.Lock()
	defer h.mu.Unlock()
	lat, lon, tz, ok := c.Location()
	e.setLocation(lat, lon, tz, ok)
	h.e = e
	go e.run(ctx)
	return nil
}

// LocationChanged applies a new home location at once.
func (h *handler) LocationChanged(_ context.Context, lat, lon float64, tz string, ok bool) error {
	h.mu.Lock()
	e := h.e
	h.mu.Unlock()
	if e != nil { // before Start finished: Start reads the new location itself
		e.setLocation(lat, lon, tz, ok)
	}
	return nil
}

func (h *handler) Command(_ context.Context, extCapID, name string, _ map[string]any) error {
	return pluginsdk.Errorf("unsupported", "the sun has no commands (%s/%s)", extCapID, name)
}

func (h *handler) Action(_ context.Context, action string, _ json.RawMessage) (json.RawMessage, error) {
	return nil, pluginsdk.Errorf("unknown_action", "no action %q", action)
}

func (h *handler) Snapshot(context.Context, string) ([]byte, string, error) {
	return nil, "", pluginsdk.Errorf("unsupported", "the sun has no camera")
}

// ConfigChanged does nothing: the plugin has no configuration.
func (h *handler) ConfigChanged(context.Context, json.RawMessage) error { return nil }
