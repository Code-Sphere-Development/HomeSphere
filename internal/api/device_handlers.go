package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/devices"
	"smarthome/internal/identity"
	"smarthome/internal/plugins"
	"smarthome/internal/policy"
)

// Levels as the API names them.
var levelNames = map[policy.Level]string{
	policy.LevelNone: "none", policy.LevelView: "view", policy.LevelControl: "control"}

func levelName(l policy.Level) string { return levelNames[l] }

func parseLevel(s string) (policy.Level, bool) {
	for l, n := range levelNames {
		if n == s {
			return l, true
		}
	}
	return policy.LevelNone, false
}

// Views.

// areaView: position is kept for older clients and orders nothing; areas
// come in area order (floor, then name). floor_id is null without a floor.
type areaView struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Position int     `json:"position"`
	FloorID  *string `json:"floor_id"`
	ZoneID   *string `json:"zone_id"`
	// DeviceCount: all devices of the room, only in the admin list.
	DeviceCount *int `json:"device_count,omitempty"`
}

func viewArea(a devices.Area) areaView {
	return areaView{ID: a.ID, Name: a.Name, Position: a.Position, FloorID: optString(a.FloorID), ZoneID: optString(a.ZoneID)}
}

type floorView struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Level int    `json:"level"`
	Icon  string `json:"icon"`
}

func viewFloor(f devices.Floor) floorView {
	return floorView{ID: f.ID, Name: f.Name, Level: f.Level, Icon: f.Icon}
}

type stateView struct {
	Availability       string          `json:"availability"`
	AvailabilityReason string          `json:"availability_reason,omitempty"`
	Reported           json.RawMessage `json:"reported"`
	ReportedAt         *time.Time      `json:"reported_at"`
	Desired            json.RawMessage `json:"desired"`
	DesiredAt          *time.Time      `json:"desired_at"`
	Pending            bool            `json:"pending"`
	Unconfirmed        bool            `json:"unconfirmed"`
}

// rawOrNull keeps JSON null for absent values (a nil RawMessage would
// encode as null too, but an empty one is invalid JSON).
func rawOrNull(m json.RawMessage) json.RawMessage {
	if len(m) == 0 {
		return nil
	}
	return m
}

func viewState(s devices.CapState) stateView {
	avail := string(s.Availability)
	if avail == "" {
		avail = string(devices.AvailUnknown)
	}
	return stateView{Availability: avail, AvailabilityReason: s.AvailabilityReason, Reported: rawOrNull(s.Reported), ReportedAt: s.ReportedAt,
		Desired: rawOrNull(s.Desired), DesiredAt: s.DesiredAt, Pending: s.Pending, Unconfirmed: s.Unconfirmed}
}

// capabilityView is a capability as a user sees it: no administrator
// settings (offline windows, thresholds).
type capabilityView struct {
	ID               string          `json:"id"`
	DeviceID         string          `json:"device_id"`
	Key              string          `json:"key"`
	Name             string          `json:"name"`
	Type             string          `json:"type"`
	DisplayType      string          `json:"display_type"`
	SecurityRelevant bool            `json:"security_relevant"`
	RequirePIN       bool            `json:"require_pin"`
	ConfirmsState    bool            `json:"confirms_state"`
	Attributes       json.RawMessage `json:"attributes"`
	// Members: for a group capability the leaf capabilities (nested groups
	// resolved) the caller can see; absent for all others.
	Members []string  `json:"members,omitempty"`
	Level   string    `json:"level"`
	State   stateView `json:"state"`
	// Commands are those the core accepts (devices.Execute): for a group
	// the ones offered over the members the caller can see.
	Commands []string `json:"commands"`
}

type deviceView struct {
	ID           string           `json:"id"`
	Name         string           `json:"name"`
	Area         *areaView        `json:"area"`
	Manufacturer string           `json:"manufacturer"`
	Model        string           `json:"model"`
	Category     string           `json:"category"`
	IsGroup      bool             `json:"is_group"`
	Capabilities []capabilityView `json:"capabilities"`
}

func attributesOrEmpty(a json.RawMessage) json.RawMessage {
	if len(a) == 0 {
		return json.RawMessage(`{}`)
	}
	return a
}

func commandNames(specs []devices.CommandSpec) []string {
	out := make([]string, 0, len(specs))
	for _, c := range specs {
		out = append(out, c.Name)
	}
	return out
}

// viewDevices turns the devices of the request's actor into views, with
// the commands each capability offers that actor.
func (s *server) viewDevices(r *http.Request, list []devices.DeviceView) ([]deviceView, error) {
	ctx := r.Context()
	out := make([]deviceView, 0, len(list))
	for _, d := range list {
		v := viewDevice(d)
		for i := range v.Capabilities {
			c := &v.Capabilities[i]
			attrs, err := s.visibleSources(ctx, c.Attributes)
			if err != nil {
				return nil, err
			}
			c.Attributes = attrs
			if !d.IsGroup {
				c.Commands = commandNames(devices.CommandsFor(devices.CapType(c.Type), c.Attributes))
				if devices.AdminOnly(c.Attributes) && !ActorFrom(ctx).Subject.IsAdmin {
					c.Commands = []string{} // a setting: visible, but only administrators command it
				}
				continue
			}
			specs, err := s.deps.Devices.OfferedCommands(ctx, ActorFrom(ctx), c.ID)
			if errors.Is(err, devices.ErrNotFound) {
				specs, err = nil, nil // removed meanwhile
			}
			if err != nil {
				return nil, err
			}
			c.Commands = commandNames(specs)
		}
		out = append(out, v)
	}
	return out, nil
}

// visibleSources filters the attribute "sources" (capability IDs, e.g. the
// phones behind a person) down to what the request's actor may see: like
// the members of a group, a source the actor cannot see does not exist for
// them, not even as an ID. Attributes without "sources" pass unchanged.
func (s *server) visibleSources(ctx context.Context, attrs json.RawMessage) (json.RawMessage, error) {
	if !bytes.Contains(attrs, []byte(`"sources"`)) {
		return attrs, nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(attrs, &m); err != nil {
		return attrs, nil // not an object: nothing to filter
	}
	var ids []string
	if err := json.Unmarshal(m["sources"], &ids); err != nil {
		delete(m, "sources") // not a list of IDs: do not pass it on
	} else {
		seen := make([]string, 0, len(ids))
		for _, id := range ids {
			lv, err := s.deps.Devices.CapabilityLevel(ctx, ActorFrom(ctx), id)
			if errors.Is(err, devices.ErrNotFound) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if lv != policy.LevelNone {
				seen = append(seen, id)
			}
		}
		raw, err := json.Marshal(seen)
		if err != nil {
			return nil, err
		}
		m["sources"] = raw
	}
	out, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	return out, nil
}

func viewDevice(d devices.DeviceView) deviceView {
	v := deviceView{ID: d.ID, Name: d.Name, Manufacturer: d.Manufacturer, Model: d.Model, Category: d.Category,
		IsGroup: d.IsGroup, Capabilities: make([]capabilityView, 0, len(d.Capabilities))}
	if d.Area != nil {
		a := viewArea(*d.Area)
		v.Area = &a
	}
	for _, c := range d.Capabilities {
		v.Capabilities = append(v.Capabilities, capabilityView{ID: c.ID, DeviceID: c.DeviceID, Key: c.Key, Name: c.Name,
			Type: string(c.Type), DisplayType: string(c.DisplayType), SecurityRelevant: c.SecurityRelevant,
			RequirePIN: c.RequirePIN, ConfirmsState: c.ConfirmsState, Attributes: attributesOrEmpty(c.Attributes), Members: c.Members,
			Level: levelName(c.Level), State: viewState(c.State), Commands: []string{}})
	}
	return v
}

// Handlers: devices for users. Everything is filtered by
// devices.Registry; what the actor cannot see does not exist (404).

func (s *server) visibleDevices(w http.ResponseWriter, r *http.Request) ([]devices.DeviceView, bool) {
	list, err := s.deps.Devices.ListVisible(r.Context(), ActorFrom(r.Context()))
	if err != nil {
		internalError(w, r, err)
		return nil, false
	}
	return list, true
}

func (s *server) listDevices(w http.ResponseWriter, r *http.Request) {
	list, ok := s.visibleDevices(w, r)
	if !ok {
		return
	}
	views, err := s.viewDevices(r, list) // area, device name, capability order (Registry)
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Devices []deviceView `json:"devices"`
	}{Devices: views})
}

func (s *server) getDevice(w http.ResponseWriter, r *http.Request) {
	list, ok := s.visibleDevices(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	for _, d := range list {
		if d.ID == id {
			views, err := s.viewDevices(r, []devices.DeviceView{d})
			if err != nil {
				internalError(w, r, err)
				return
			}
			writeJSON(w, http.StatusOK, views[0])
			return
		}
	}
	notFound(w, r)
}

// listAreas returns the areas that hold at least one device the actor can
// see, in area order, and the floors of these areas in floor order.
func (s *server) listAreas(w http.ResponseWriter, r *http.Request) {
	list, ok := s.visibleDevices(w, r)
	if !ok {
		return
	}
	out := struct {
		Areas  []areaView  `json:"areas"`
		Floors []floorView `json:"floors"`
	}{Areas: []areaView{}, Floors: []floorView{}}
	seen := map[string]bool{}
	for _, d := range list { // sorted by area: floor, name
		if d.Area == nil || seen[d.Area.ID] {
			continue
		}
		seen[d.Area.ID] = true
		out.Areas = append(out.Areas, viewArea(*d.Area))
		if f := d.Area.Floor; f != nil && !seen["floor:"+f.ID] {
			seen["floor:"+f.ID] = true
			out.Floors = append(out.Floors, viewFloor(*f)) // floors come in floor order, as their areas
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// maxPINLen bounds the PIN of a command (PINs are 4 to 8 digits).
const maxPINLen = 64

func (s *server) command(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req struct {
		Name    string         `json:"name"`
		Args    map[string]any `json:"args"`
		Confirm bool           `json:"confirm"`
		PIN     string         `json:"pin"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Name == "" || len(req.Name) > 64 {
		invalidInput(w, "command name required")
		return
	}
	if len(req.PIN) > maxPINLen {
		invalidInput(w, "PIN too long")
		return
	}
	res, err := s.deps.Devices.Execute(ctx, ActorFrom(ctx), chi.URLParam(r, "id"),
		devices.Command{Name: req.Name, Args: req.Args}, devices.ExecOptions{Confirm: req.Confirm, PIN: req.PIN})
	if err != nil {
		s.commandError(w, r, err)
		return
	}
	skipped := res.Skipped
	if skipped == nil {
		skipped = []string{}
	}
	// Members the actor cannot see are not mentioned, not even counted.
	writeJSON(w, http.StatusOK, map[string]any{"pending": res.Pending, "skipped": skipped})
}

// commandError answers a failed command.
func (s *server) commandError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, identity.ErrAccountLocked):
		writeError(w, http.StatusLocked, CodeAccountLocked, "account temporarily locked after too many failed attempts")
	case errors.Is(err, devices.ErrNotFound):
		notFound(w, r)
	case errors.Is(err, devices.ErrForbidden):
		writeError(w, http.StatusForbidden, CodeForbidden, "no control right")
	case errors.Is(err, devices.ErrDeviceDisabled):
		writeError(w, http.StatusConflict, CodeDeviceDisabled, "device is disabled")
	case errors.Is(err, devices.ErrConfirmationRequired):
		writeError(w, http.StatusConflict, CodeConfirmationRequired, "confirmation required")
	case errors.Is(err, devices.ErrPINInvalid):
		writeError(w, http.StatusForbidden, CodePINInvalid, "PIN missing or wrong")
	case errors.Is(err, devices.ErrInvalidCommand):
		invalidInput(w, "invalid command or arguments")
	case s.pluginError(w, r, err):
	default:
		internalError(w, r, err)
	}
}

// pluginCodeRe is the form a plugin's error code must have to be passed on
// (as plugin_<code>, so a plugin cannot pose as the core).
var pluginCodeRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,55}$`)

// pluginError answers errors of a plugin request; it reports whether err
// was one. The message a plugin wrote is shown to administrators only;
// everybody else gets just its code.
func (s *server) pluginError(w http.ResponseWriter, r *http.Request, err error) bool {
	var pe *plugins.PluginError
	switch {
	case errors.As(err, &pe):
		code := CodePluginError
		if pluginCodeRe.MatchString(pe.Code) && pe.Code != "error" {
			code = "plugin_" + pe.Code
		}
		msg := "the plugin refused the request"
		if a := authFrom(r.Context()); a != nil && a.actor.Kind == policy.ActorUser && a.user.IsAdmin && pe.Message != "" {
			msg = pe.Message
		}
		writeError(w, http.StatusBadGateway, code, msg)
	case errors.Is(err, devices.ErrUnavailable):
		writeError(w, http.StatusServiceUnavailable, CodeUnavailable, "device or plugin unavailable")
	case errors.Is(err, plugins.ErrTimeout):
		writeError(w, http.StatusGatewayTimeout, CodeTimeout, "the plugin did not answer in time")
	case errors.Is(err, plugins.ErrInvalidReply):
		writeError(w, http.StatusBadGateway, CodeInvalidUpstream, "invalid answer from the plugin")
	default:
		return false
	}
	return true
}

// snapshotContentType returns the media type of a snapshot if it is a
// raster image; SVG (which can carry script) and everything else is not
// accepted.
func snapshotContentType(ct string) (string, bool) {
	mt, _, err := mime.ParseMediaType(ct)
	if err != nil || !strings.HasPrefix(mt, "image/") || mt == "image/svg+xml" {
		return "", false
	}
	return mt, true
}

// snapshot returns a camera still image (see serveSnapshot).
func (s *server) snapshot(w http.ResponseWriter, r *http.Request) {
	s.serveSnapshot(w, r, chi.URLParam(r, "id"))
}

// serveSnapshot returns a still image of camera capID (the request's actor
// needs Level ≥ View) fetched from the plugin. It is never cached and
// cannot run as a document.
func (s *server) serveSnapshot(w http.ResponseWriter, r *http.Request, capID string) {
	ctx := r.Context()
	pluginID, extCapID, err := s.deps.Devices.SnapshotSource(ctx, ActorFrom(ctx), capID)
	switch {
	case errors.Is(err, devices.ErrNotFound):
		notFound(w, r)
		return
	case errors.Is(err, devices.ErrInvalid):
		invalidInput(w, "capability is no camera")
		return
	case err != nil:
		if !s.pluginError(w, r, err) {
			internalError(w, r, err)
		}
		return
	}
	img, ct, err := s.deps.Plugins.Snapshot(ctx, pluginID, extCapID)
	if err != nil {
		if !s.pluginError(w, r, err) {
			internalError(w, r, err)
		}
		return
	}
	mt, ok := snapshotContentType(ct)
	if !ok {
		writeError(w, http.StatusBadGateway, CodeInvalidUpstream, "the plugin returned no image")
		return
	}
	h := w.Header()
	h.Set("Content-Type", mt)
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", sandboxCSP)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(img)
}
