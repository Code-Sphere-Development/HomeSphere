// Command fakeplugin is the test plugin of the plugin host tests. It reports
// one device "dev1" with a switch capability "cap1" and answers commands by
// reporting the new state. Environment variables change its behaviour:
//
//	FAKE_WRITE_MQTT=1    Start writes the Welcome's MQTT access (JSON, or "none") to <data>/mqtt.json
//	FAKE_WRITE_LOCATION=1  Start and every LocationChanged write the home location the SDK reports
//	                     (JSON, or "none") to <data>/location.json
//	FAKE_HANG_START=1    Start blocks until shutdown; never Ready
//	FAKE_HANG_COMMAND=1  Command blocks until shutdown
//	FAKE_CAMERA=1        also reports a camera "cam1" (device "dev2")
//	FAKE_LOCK=1          also reports a lock "lock1" (device "dev3"), commands "lock"/"unlock"
//	FAKE_STREAM=<kind>:<url>  answers stream requests with that source (needs FAKE_CAMERA;
//	                     without it the plugin has no Stream method)
//	FAKE_LOCALE=1        names the device and capability after the Welcome's locale
//	                     ("Fake Switch"/"Power" for en, "Falscher Schalter"/"Strom" otherwise)
//	FAKE_PROVIDER=1      provides tasks (list "l1") and a calendar ("c1"), see provider.go
//	FAKE_CRASH=once      exit(3) shortly after Ready, on the first run only
//	                     (a marker file in the data directory remembers it)
//	FAKE_CRASH=always    exit(3) shortly after Ready, on every run
package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

type handler struct {
	c *pluginsdk.Client
}

func (h *handler) Start(ctx context.Context, c *pluginsdk.Client, config json.RawMessage) error {
	h.c = c
	if os.Getenv("FAKE_WRITE_MQTT") == "1" {
		out := []byte("none")
		if url, user, pass, ok := c.MQTT(); ok {
			out, _ = json.Marshal(map[string]string{"url": url, "username": user, "password": pass})
		}
		if err := os.WriteFile(filepath.Join(os.Getenv("SMARTHOME_PLUGIN_DATA"), "mqtt.json"), out, 0o600); err != nil {
			return err
		}
	}
	if err := h.writeLocation(); err != nil {
		return err
	}
	if os.Getenv("FAKE_HANG_START") == "1" {
		<-ctx.Done()
		return ctx.Err()
	}
	devName, capName := "Fake Switch", "Power"
	if os.Getenv("FAKE_LOCALE") == "1" && c.Locale() != "en" {
		devName, capName = "Falscher Schalter", "Strom"
	}
	err := c.UpsertDevice(pluginsdk.Device{
		ExternalID: "dev1",
		Name:       devName,
		Capabilities: []pluginsdk.Capability{
			{ExternalID: "cap1", Key: "power", Name: capName, Type: pluginsdk.TypeSwitch, ConfirmsState: true},
		},
	})
	if err != nil {
		return err
	}
	if os.Getenv("FAKE_CAMERA") == "1" {
		if err := c.UpsertDevice(pluginsdk.Device{
			ExternalID:   "dev2",
			Name:         "Fake Camera",
			Capabilities: []pluginsdk.Capability{{ExternalID: "cam1", Key: "camera", Name: "Camera", Type: pluginsdk.TypeCamera}},
		}); err != nil {
			return err
		}
	}
	if os.Getenv("FAKE_LOCK") == "1" {
		if err := c.UpsertDevice(pluginsdk.Device{
			ExternalID:   "dev3",
			Name:         "Fake Lock",
			Capabilities: []pluginsdk.Capability{{ExternalID: "lock1", Key: "lock", Name: "Lock", Type: pluginsdk.TypeLock, ConfirmsState: true}},
		}); err != nil {
			return err
		}
		if err := c.State("lock1", pluginsdk.Available, map[string]any{"locked": true}); err != nil {
			return err
		}
	}
	if err := c.State("cap1", pluginsdk.Available, map[string]any{"on": false}); err != nil {
		return err
	}
	if err := c.Ready(); err != nil {
		return err
	}
	switch os.Getenv("FAKE_CRASH") {
	case "always":
		go crashSoon()
	case "once":
		marker := filepath.Join(os.Getenv("SMARTHOME_PLUGIN_DATA"), "crashed")
		if _, err := os.Stat(marker); errors.Is(err, os.ErrNotExist) {
			if err := os.WriteFile(marker, nil, 0o600); err != nil {
				return err
			}
			go crashSoon()
		}
	}
	return nil
}

// writeLocation records Client.Location in <data>/location.json
// (FAKE_WRITE_LOCATION=1), through a rename so readers never see half of it.
func (h *handler) writeLocation() error {
	if os.Getenv("FAKE_WRITE_LOCATION") != "1" {
		return nil
	}
	out := []byte("none")
	if lat, lon, tz, ok := h.c.Location(); ok {
		out, _ = json.Marshal(map[string]any{"lat": lat, "lon": lon, "tz": tz})
	}
	path := filepath.Join(os.Getenv("SMARTHOME_PLUGIN_DATA"), "location.json")
	if err := os.WriteFile(path+".tmp", out, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// LocationChanged makes the handler a pluginsdk.LocationHandler.
func (h *handler) LocationChanged(_ context.Context, _, _ float64, _ string, _ bool) error {
	return h.writeLocation()
}

func crashSoon() {
	time.Sleep(100 * time.Millisecond)
	os.Exit(3)
}

func (h *handler) Command(ctx context.Context, extCapID, name string, args map[string]any) error {
	if os.Getenv("FAKE_HANG_COMMAND") == "1" {
		<-ctx.Done()
		return ctx.Err()
	}
	if extCapID == "lock1" && (name == "lock" || name == "unlock") {
		return h.c.State("lock1", pluginsdk.Available, map[string]any{"locked": name == "lock"})
	}
	if extCapID != "cap1" {
		return pluginsdk.Errorf("unknown_capability", "no capability %q", extCapID)
	}
	switch name {
	case "turn_on", "turn_off":
		return h.c.State("cap1", pluginsdk.Available, map[string]any{"on": name == "turn_on"})
	}
	return pluginsdk.Errorf("unknown_command", "no command %q", name)
}

func (h *handler) Action(_ context.Context, action string, payload json.RawMessage) (json.RawMessage, error) {
	if action == "echo" {
		return payload, nil
	}
	return nil, pluginsdk.Errorf("unknown_action", "no action %q", action)
}

func (h *handler) Snapshot(_ context.Context, extCapID string) ([]byte, string, error) {
	return []byte("snapshot:" + extCapID), "image/png", nil
}

func (h *handler) ConfigChanged(_ context.Context, config json.RawMessage) error {
	h.c.Logf("info", "config changed")
	return nil
}

// streamHandler is the handler of a plugin with live video (FAKE_STREAM).
type streamHandler struct {
	*handler
	kind, url string
}

func (h *streamHandler) Stream(_ context.Context, extCapID string) (pluginsdk.StreamSource, error) {
	if extCapID != "cam1" {
		return pluginsdk.StreamSource{}, pluginsdk.Errorf("unknown_capability", "no camera %q", extCapID)
	}
	return pluginsdk.StreamSource{URL: h.url, Kind: h.kind, ExpiresAt: time.Now().Add(time.Minute)}, nil
}

func main() {
	var h pluginsdk.Handler = &handler{}
	if os.Getenv("FAKE_PROVIDER") == "1" {
		h = newProviderHandler()
	}
	if spec := os.Getenv("FAKE_STREAM"); spec != "" {
		kind, url, _ := strings.Cut(spec, ":")
		h = &streamHandler{handler: &handler{}, kind: kind, url: url}
	}
	pluginsdk.Run(os.Getenv("SMARTHOME_PLUGIN_ID"), h)
}
