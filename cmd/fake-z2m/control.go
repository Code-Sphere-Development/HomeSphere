package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/http"
	"time"

	"smarthome/internal/testkit/fakez2m"
)

// controlServer lets end-to-end tests drive the fake at runtime: JSON POSTs
// (Content-Type application/json)
// to /press, /availability, /report, /event, /join and a GET of /devices. It
// is test-only and refuses any address that is not on the loopback
// interface.
type controlServer struct {
	fake    *fakez2m.Fake
	fixture map[string][]byte // joinable devices by fixture name (the file without .json)
}

// listenControl opens the control listener; addr must be a loopback address.
func listenControl(addr string) (net.Listener, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return nil, fmt.Errorf("control address %q must be a loopback IP address", addr)
	}
	return net.Listen("tcp", addr)
}

func (c *controlServer) serve(l net.Listener) error {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /devices", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, c.fake.DeviceNames())
	})
	mux.HandleFunc("POST /press", c.json(func(a args) error {
		c.fake.Press(a.Name, a.Action)
		return nil
	}))
	mux.HandleFunc("POST /availability", c.json(func(a args) error {
		c.fake.SetAvailability(a.Name, a.Online)
		return nil
	}))
	mux.HandleFunc("POST /report", c.json(func(a args) error {
		c.fake.Report(a.Name, a.State)
		return nil
	}))
	// A bridge/event such as device_joined, device_interview or device_leave.
	mux.HandleFunc("POST /event", c.json(func(a args) error {
		c.fake.Event(a.Type, a.Data)
		return nil
	}))
	// A new device appears: it is listed in bridge/devices and announces
	// itself with device_joined (the interview events follow via /event).
	mux.HandleFunc("POST /join", c.json(func(a args) error {
		raw, ok := c.fixture[a.Fixture]
		if !ok {
			return fmt.Errorf("unknown fixture %q", a.Fixture)
		}
		name, ieee, err := c.fake.AddDevice(raw)
		if err != nil {
			return err
		}
		c.fake.Event("device_joined", map[string]any{"friendly_name": name, "ieee_address": ieee})
		return nil
	}))
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	if err := srv.Serve(l); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

type args struct {
	Name    string         `json:"name"`
	Action  string         `json:"action"`
	Online  bool           `json:"online"`
	State   map[string]any `json:"state"`
	Type    string         `json:"type"`
	Data    map[string]any `json:"data"`
	Fixture string         `json:"fixture"`
}

func (c *controlServer) json(fn func(args) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Only JSON: a web page cannot send that cross-origin without a
		// preflight, so it cannot drive the fake (simple form POSTs).
		if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
			http.Error(w, "Content-Type must be application/json", http.StatusUnsupportedMediaType)
			return
		}
		var a args
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&a); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := fn(a); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		reply(w, map[string]bool{"ok": true})
	}
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
