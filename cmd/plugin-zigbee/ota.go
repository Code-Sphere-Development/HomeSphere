package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

// OTA states shown per device (design §7.6).
const (
	otaNotSupported = "not_supported"
	otaUpToDate     = "up_to_date"
	otaAvailable    = "available"
	otaUpdating     = "updating"
	otaFailed       = "failed"
	otaUnknown      = "unknown"

	otaFile = "ota.json"
	// otaUpdateTimeout bounds a firmware transfer; Zigbee2MQTT answers the
	// update request only when it is finished.
	otaUpdateTimeout = 2 * time.Hour
	otaCheckTimeout  = 9 * time.Second // below the core's 10 s wait for an action
)

// otaRecord is the outcome of the last check or update of a device; it is
// kept in <data>/ota.json so a failure survives a restart.
type otaRecord struct {
	State   string `json:"state"` // up_to_date, available or failed
	Version string `json:"version,omitempty"`
	Reason  string `json:"reason,omitempty"`
	At      string `json:"at"`
}

// otaStatus is the answer of ota_status and the check and update actions.
type otaStatus struct {
	IEEE     string   `json:"ieee"`
	Name     string   `json:"name,omitempty"`
	State    string   `json:"state"`
	Version  string   `json:"version,omitempty"`
	Progress *float64 `json:"progress,omitempty"`
	Reason   string   `json:"reason,omitempty"`
	At       string   `json:"at,omitempty"`
}

// otaStore keeps the records (persisted) and the updates in flight (not
// persisted: after a restart the device state tells).
type otaStore struct {
	mu       sync.Mutex
	path     string // "": memory only
	recs     map[string]otaRecord
	updating map[string]bool
}

// loadOTA reads <dir>/ota.json; a missing or unreadable file means no
// records (the second result then says what was wrong).
func loadOTA(dir string) (*otaStore, error) {
	s := &otaStore{recs: map[string]otaRecord{}, updating: map[string]bool{}}
	if dir == "" {
		return s, nil
	}
	s.path = filepath.Join(dir, otaFile)
	raw, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err == nil {
		err = json.Unmarshal(raw, &s.recs)
	}
	if err != nil {
		s.recs = map[string]otaRecord{}
		return s, err
	}
	return s, nil
}

func (s *otaStore) get(ieee string) (otaRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.recs[ieee]
	return r, ok
}

func (s *otaStore) isUpdating(ieee string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.updating[ieee]
}

// beginUpdate marks an update as running; false if one already is.
func (s *otaStore) beginUpdate(ieee string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.updating[ieee] {
		return false
	}
	s.updating[ieee] = true
	return true
}

// endUpdate ends an update without recording an outcome.
func (s *otaStore) endUpdate(ieee string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.updating, ieee)
}

// finishUpdate stores the outcome and ends the update.
func (s *otaStore) finishUpdate(ieee string, r otaRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.updating, ieee)
	return s.setLocked(ieee, r)
}

func (s *otaStore) set(ieee string, r otaRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.setLocked(ieee, r)
}

func (s *otaStore) setLocked(ieee string, r otaRecord) error {
	s.recs[ieee] = r
	if s.path == "" {
		return nil
	}
	raw, err := json.Marshal(s.recs)
	if err != nil {
		return err
	}
	return writeFileAtomic(s.path, raw)
}

func nowStamp() string { return time.Now().UTC().Format(time.RFC3339) }

// supportsOTA: whether the device's definition reports OTA support. A
// device without definition (unsupported, interviewing) has none.
func (d z2mDevice) supportsOTA() bool {
	def := d.Definition
	switch {
	case def == nil:
		return false
	case def.SupportsOTA != nil:
		return *def.SupportsOTA
	}
	s := string(def.OTA)
	return s != "" && s != "null" && s != "false"
}

// versionString formats a firmware version of the device's update state
// (Zigbee2MQTT sends numbers, sometimes strings).
func versionString(v any) string {
	switch t := v.(type) {
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case string:
		return t
	}
	return ""
}

// otaStatusOf is the honest firmware state of a device: not_supported
// without OTA support in its definition; updating while Zigbee2MQTT says so;
// failed from the last failed check or update until a check succeeds; then
// what the device's update state reports (the `update` object of its state:
// state idle|available|updating, progress, installed_version,
// latest_version); the last stored result; else unknown.
func (h *handler) otaStatusOf(dev z2mDevice, raw map[string]any) otaStatus {
	ieee := normalizeIEEE(dev.IEEEAddress)
	st := otaStatus{IEEE: ieee, Name: dev.FriendlyName}
	if !dev.supportsOTA() {
		st.State = otaNotSupported
		return st
	}
	upd, _ := raw["update"].(map[string]any)
	liveState, _ := upd["state"].(string)
	rec, hasRec := h.ota.get(ieee)
	if liveState == "updating" || h.ota.isUpdating(ieee) {
		st.State = otaUpdating
		if p, ok := toFloat(upd["progress"]); ok {
			st.Progress = &p
		}
		st.Version = versionString(upd["latest_version"])
		return st
	}
	if hasRec && rec.State == otaFailed {
		st.State, st.Reason, st.At = otaFailed, rec.Reason, rec.At
		return st
	}
	switch liveState {
	case "available":
		st.State, st.Version = otaAvailable, versionString(upd["latest_version"])
		if hasRec {
			st.At = rec.At
		}
		return st
	case "idle":
		st.State, st.Version = otaUpToDate, versionString(upd["installed_version"])
		if hasRec {
			st.At = rec.At
		}
		return st
	}
	if hasRec {
		st.State, st.Version, st.At = rec.State, rec.Version, rec.At
		return st
	}
	st.State = otaUnknown
	return st
}

type ieeeArgs struct {
	IEEE string `json:"ieee"`
}

func (h *handler) actionOTAStatus(_ context.Context, raw json.RawMessage) (any, error) {
	var a ieeeArgs
	if err := decodeArgs(raw, &a); err != nil {
		return nil, err
	}
	if a.IEEE != "" {
		d, err := h.device(a.IEEE)
		if err != nil {
			return nil, err
		}
		return h.otaStatusOf(d.dev, d.raw), nil
	}
	out := []otaStatus{}
	for _, d := range h.b.snapshotDevices() {
		out = append(out, h.otaStatusOf(d.dev, d.raw))
	}
	sortByName(out, func(s otaStatus) (string, string) { return s.Name, s.IEEE })
	return out, nil
}

func (h *handler) actionOTACheck(ctx context.Context, raw json.RawMessage) (any, error) {
	var a ieeeArgs
	if err := decodeArgs(raw, &a); err != nil {
		return nil, err
	}
	d, err := h.device(a.IEEE)
	if err != nil {
		return nil, err
	}
	r := d.raw
	if !d.dev.supportsOTA() {
		return h.otaStatusOf(d.dev, r), nil // nothing to ask
	}
	if h.ota.isUpdating(d.ieee) {
		return nil, pluginsdk.Errorf("ota_busy", "a firmware update of %s is running", d.dev.FriendlyName)
	}
	timeout := h.otaCheckTimeout
	if timeout <= 0 {
		timeout = otaCheckTimeout
	}
	data, err := h.request(ctx, "device/ota_update/check", map[string]any{"id": "0x" + d.ieee}, timeout)
	rec := otaRecord{At: nowStamp()}
	var pe *pluginsdk.Error
	switch {
	case err == nil:
		var resp struct {
			UpdateAvailable bool `json:"update_available"`
		}
		_ = json.Unmarshal(data, &resp)
		rec.State = otaUpToDate
		if resp.UpdateAvailable {
			rec.State = otaAvailable
		}
		if upd, ok := r["update"].(map[string]any); ok {
			if rec.State == otaAvailable {
				rec.Version = versionString(upd["latest_version"])
			} else {
				rec.Version = versionString(upd["installed_version"])
			}
		}
	case errors.As(err, &pe) && pe.Code == "timeout":
		rec.State, rec.Reason = otaFailed, "no_response"
	case errors.As(err, &pe) && pe.Code == "z2m_error":
		rec.State, rec.Reason = otaFailed, pe.Message
	default:
		return nil, err // not sent or cancelled: nothing learned about the device
	}
	if err := h.ota.set(d.ieee, rec); err != nil {
		h.b.logf("error", "saving %s failed: %v", otaFile, err)
	}
	st := otaStatus{IEEE: d.ieee, Name: d.dev.FriendlyName, State: rec.State, Version: rec.Version, Reason: rec.Reason, At: rec.At}
	return st, nil
}

func (h *handler) actionOTAUpdate(_ context.Context, raw json.RawMessage) (any, error) {
	var a ieeeArgs
	if err := decodeArgs(raw, &a); err != nil {
		return nil, err
	}
	d, err := h.device(a.IEEE)
	if err != nil {
		return nil, err
	}
	r := d.raw
	switch st := h.otaStatusOf(d.dev, r); st.State {
	case otaAvailable:
	case otaNotSupported:
		return nil, pluginsdk.Errorf("ota_not_supported", "%s does not support firmware updates", d.dev.FriendlyName)
	case otaUpdating:
		return nil, pluginsdk.Errorf("ota_busy", "a firmware update of %s is already running", d.dev.FriendlyName)
	default:
		return nil, pluginsdk.Errorf("no_update_available", "no firmware update is known for %s; check first", d.dev.FriendlyName)
	}
	if !h.ota.beginUpdate(d.ieee) {
		return nil, pluginsdk.Errorf("ota_busy", "a firmware update of %s is already running", d.dev.FriendlyName)
	}
	version := ""
	if upd, ok := r["update"].(map[string]any); ok {
		version = versionString(upd["latest_version"])
	}
	go h.runOTAUpdate(d.ieee, version)
	return otaStatus{IEEE: d.ieee, Name: d.dev.FriendlyName, State: otaUpdating, Version: version}, nil
}

// runOTAUpdate waits for Zigbee2MQTT's answer to the update request, which
// comes when the transfer is over (progress meanwhile arrives in the
// device's state), and stores the outcome.
func (h *handler) runOTAUpdate(ieee, version string) {
	timeout := h.otaUpdateTimeout
	if timeout <= 0 {
		timeout = otaUpdateTimeout
	}
	_, err := h.request(h.ctx, "device/ota_update/update", map[string]any{"id": "0x" + ieee}, timeout)
	if h.ctx.Err() != nil {
		// Shutting down mid-transfer: the outcome is unknown; the device's
		// own state tells after the restart.
		h.ota.endUpdate(ieee)
		return
	}
	rec := otaRecord{State: otaUpToDate, Version: version, At: nowStamp()}
	if err != nil {
		rec = otaRecord{State: otaFailed, At: nowStamp(), Reason: err.Error()}
		var pe *pluginsdk.Error
		if errors.As(err, &pe) {
			rec.Reason = pe.Message
			if pe.Code == "timeout" {
				rec.Reason = "no_response"
			}
		}
	}
	if err := h.ota.finishUpdate(ieee, rec); err != nil {
		h.b.logf("error", "saving %s failed: %v", otaFile, err)
	}
}
