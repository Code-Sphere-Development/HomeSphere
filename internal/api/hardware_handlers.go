package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path"
	"strings"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/hardware"
	"smarthome/internal/plugins"
)

// zigbeePluginID is the plugin the hardware page activates.
const zigbeePluginID = "zigbee"

// HardwareDetector is what the API uses of the hardware detection
// (*hardware.Detector).
type HardwareDetector interface {
	Last() hardware.Report
	Run(ctx context.Context) hardware.Report
}

func (s *server) hardwareRoutes(r chi.Router) {
	r.Get("/hardware", s.adminGetHardware)
	r.Post("/hardware/refresh", s.adminRefreshHardware)
	r.Post("/hardware/activate-zigbee", s.adminActivateZigbee)
}

// adminGetHardware returns the latest report (detecting once if the
// background refresh has not run yet).
func (s *server) adminGetHardware(w http.ResponseWriter, r *http.Request) {
	rep := s.deps.Hardware.Last()
	if rep.CheckedAt.IsZero() {
		rep = s.deps.Hardware.Run(r.Context())
	}
	writeJSON(w, http.StatusOK, rep)
}

func (s *server) adminRefreshHardware(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.deps.Hardware.Run(r.Context()))
}

// adminActivateZigbee points the zigbee plugin at a coordinator (mode
// builtin, serial_port, adapter; other keys are kept) and enables it.
func (s *server) adminActivateZigbee(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path    string `json:"path"`
		Adapter string `json:"adapter"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	// A device path must already be clean: "/dev/../etc/x" passes a prefix
	// check but is no device.
	devPath := strings.HasPrefix(in.Path, "/dev/") && path.Clean(in.Path) == in.Path
	if !(devPath || strings.HasPrefix(in.Path, "tcp://")) || strings.ContainsAny(in.Path, "\x00\r\n") {
		invalidInput(w, "path must be a /dev/ device or a tcp:// address")
		return
	}
	if !hardware.ValidAdapter(in.Adapter) {
		invalidInput(w, "adapter must be zstack, ember, deconz or zigate")
		return
	}
	ctx := r.Context()
	cfg, err := s.deps.Plugins.GetConfig(ctx, zigbeePluginID) // secrets masked; SetConfig keeps them
	switch {
	case errors.Is(err, plugins.ErrNotFound):
		writeError(w, http.StatusNotFound, CodePluginNotFound, "the zigbee plugin is not installed")
		return
	case err != nil:
		internalError(w, r, err)
		return
	}
	dec := json.NewDecoder(bytes.NewReader(cfg))
	dec.UseNumber()
	obj := map[string]any{}
	if len(bytes.TrimSpace(cfg)) > 0 {
		if err := dec.Decode(&obj); err != nil || obj == nil {
			internalError(w, r, errors.New("stored zigbee configuration is not an object"))
			return
		}
	}
	obj["mode"], obj["serial_port"], obj["adapter"] = "builtin", in.Path, in.Adapter
	next, err := json.Marshal(obj)
	if err != nil {
		internalError(w, r, err)
		return
	}
	switch err := s.deps.Plugins.SetConfig(ctx, zigbeePluginID, next); {
	case errors.Is(err, plugins.ErrInvalidConfig):
		invalidInput(w, "invalid configuration")
		return
	case errors.Is(err, plugins.ErrNotFound):
		writeError(w, http.StatusNotFound, CodePluginNotFound, "the zigbee plugin is not installed")
		return
	case err != nil:
		internalError(w, r, err)
		return
	}
	details := map[string]any{"path": in.Path, "adapter": in.Adapter}
	if err := s.deps.Plugins.Enable(ctx, zigbeePluginID); err != nil {
		s.recordPartial(r, "hardware.activate_zigbee", "plugin", zigbeePluginID, "", details, "enable")
		internalError(w, r, err)
		return
	}
	s.recordAdmin(r, "hardware.activate_zigbee", "plugin", zigbeePluginID, "", details)
	w.WriteHeader(http.StatusNoContent)
}
