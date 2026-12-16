package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/devices"
)

// Input limits of the device administration.
const (
	maxAreaNameLen   = 100
	maxDeviceNameLen = 200
	maxCategoryLen   = 64
)

// deviceError answers an error of a registry administration call.
func deviceError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, devices.ErrNotFound):
		notFound(w, r)
	case errors.Is(err, devices.ErrPrimaryNeedsPlace):
		writeError(w, http.StatusBadRequest, CodeZonePrimaryPlace, "the primary zone needs a location")
	case errors.Is(err, devices.ErrPrimaryInUse):
		writeError(w, http.StatusConflict, CodeZonePrimaryDelete, "the primary zone cannot be deleted; choose another zone first")
	case errors.Is(err, devices.ErrGroupCycle):
		writeError(w, http.StatusBadRequest, CodeGroupCycle, "groups must not contain themselves")
	case errors.Is(err, devices.ErrGroupEmpty):
		writeError(w, http.StatusBadRequest, CodeGroupEmpty, invalidMessage(err))
	case errors.Is(err, devices.ErrGroupMember):
		writeError(w, http.StatusBadRequest, CodeGroupMemberInvalid, invalidMessage(err))
	case errors.Is(err, devices.ErrInvalid):
		invalidInput(w, invalidMessage(err))
	default:
		internalError(w, r, err)
	}
}

// invalidMessage is the client message of a devices.ErrInvalid: the
// registry's explanation without its prefix ("lock capabilities are always
// security relevant").
func invalidMessage(err error) string {
	msg := strings.TrimPrefix(err.Error(), devices.ErrInvalid.Error())
	msg = strings.TrimLeft(msg, ": ")
	for _, sub := range []error{devices.ErrGroupEmpty, devices.ErrGroupMember} {
		msg = strings.TrimPrefix(msg, sub.Error())
	}
	msg = strings.Trim(strings.ReplaceAll(msg, "\n", ": "), ": ")
	if msg == "" {
		return "invalid input"
	}
	return msg
}

// Views.

type adminCapabilityView struct {
	ID                string          `json:"id"`
	DeviceID          string          `json:"device_id"`
	Key               string          `json:"key"`
	Name              string          `json:"name"`
	Type              string          `json:"type"`
	DisplayOverride   string          `json:"display_override"`
	DisplayType       string          `json:"display_type"`
	SecurityRelevant  bool            `json:"security_relevant"`
	ConfirmsState     bool            `json:"confirms_state"`
	RequirePIN        bool            `json:"require_pin"`
	ExpectedOffline   bool            `json:"expected_offline"`
	OfflineWindows    json.RawMessage `json:"offline_windows"`
	StaleAfterSeconds *int64          `json:"stale_after_seconds"`
	Attributes        json.RawMessage `json:"attributes"`
	Position          int             `json:"position"`
	Disabled          bool            `json:"disabled"`
	// Availability (available | unavailable | unknown) for the device
	// list; groups derive theirs from members and report "unknown" here.
	Availability string `json:"availability"`
}

func viewAdminCapability(c devices.Capability, category string) adminCapabilityView {
	v := adminCapabilityView{ID: c.ID, DeviceID: c.DeviceID, Key: c.Key, Name: c.Name, Type: string(c.Type),
		DisplayOverride: c.DisplayOverride, DisplayType: string(devices.EffectiveDisplayType(c, category)),
		SecurityRelevant: c.SecurityRelevant, ConfirmsState: c.ConfirmsState, RequirePIN: c.RequirePIN,
		ExpectedOffline: c.ExpectedOffline, OfflineWindows: c.OfflineWindows, Attributes: attributesOrEmpty(c.Attributes),
		Position: c.Position, Disabled: c.Disabled, Availability: string(devices.AvailUnknown)}
	if len(v.OfflineWindows) == 0 {
		v.OfflineWindows = json.RawMessage(`[]`)
	}
	if c.StaleAfter != nil {
		sec := int64(*c.StaleAfter / time.Second)
		v.StaleAfterSeconds = &sec
	}
	return v
}

type adminDeviceView struct {
	ID             string                `json:"id"`
	Name           string                `json:"name"`
	AreaID         *string               `json:"area_id"`
	Manufacturer   string                `json:"manufacturer"`
	Model          string                `json:"model"`
	Category       string                `json:"category"`
	IsGroup        bool                  `json:"is_group"`
	AreaFromImport bool                  `json:"area_from_import"`
	Disabled       bool                  `json:"disabled"`
	CreatedAt      time.Time             `json:"created_at"`
	Capabilities   []adminCapabilityView `json:"capabilities"`
	Sources        []adminSourceView     `json:"sources"`
	// Availability sums up the capabilities with a known state: available
	// or unavailable if all of them are, partial if both occur, unknown
	// without a known state (unknown ones alone are no problem).
	Availability string `json:"availability"`
}

// withAvailability fills in the availability of v's capabilities from avail
// (capability ID → availability) and sums it up for the device.
func (v *adminDeviceView) withAvailability(avail map[string]devices.Availability) {
	seen := map[string]bool{}
	for i := range v.Capabilities {
		c := &v.Capabilities[i]
		if a, ok := avail[c.ID]; ok {
			c.Availability = string(a)
		}
		seen[c.Availability] = true
	}
	up, down := seen[string(devices.AvailAvailable)], seen[string(devices.AvailUnavailable)]
	switch {
	case up && down:
		v.Availability = "partial"
	case up:
		v.Availability = string(devices.AvailAvailable)
	case down:
		v.Availability = string(devices.AvailUnavailable)
	default:
		v.Availability = string(devices.AvailUnknown)
	}
}

// capAvailability maps every non-group capability to its availability.
func (s *server) capAvailability(r *http.Request) (map[string]devices.Availability, error) {
	snap, err := s.deps.Devices.HealthSnapshot(r.Context())
	if err != nil {
		return nil, err
	}
	out := make(map[string]devices.Availability, len(snap))
	for _, h := range snap {
		out[h.CapabilityID] = h.Availability
	}
	return out, nil
}

// adminSourceView is a plugin device behind a core device; plugin pages use
// it to find their core device by identifier.
type adminSourceView struct {
	PluginID    string                `json:"plugin_id"`
	ExternalID  string                `json:"external_id"`
	Identifiers []adminIdentifierView `json:"identifiers"`
}

type adminIdentifierView struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

func viewAdminSources(list []devices.DeviceSource) []adminSourceView {
	out := make([]adminSourceView, 0, len(list))
	for _, src := range list {
		v := adminSourceView{PluginID: src.PluginID, ExternalID: src.ExternalID, Identifiers: make([]adminIdentifierView, 0, len(src.Identifiers))}
		for _, id := range src.Identifiers {
			v.Identifiers = append(v.Identifiers, adminIdentifierView{Kind: id.Kind, Value: id.Value})
		}
		out = append(out, v)
	}
	return out
}

func viewAdminDevice(d devices.DeviceDetail) adminDeviceView {
	v := adminDeviceView{ID: d.ID, Name: d.Name, AreaID: optString(d.AreaID), Manufacturer: d.Manufacturer, Model: d.Model,
		Category: d.Category, IsGroup: d.IsGroup, AreaFromImport: d.AreaFromImport, Disabled: d.Disabled, CreatedAt: d.CreatedAt,
		Capabilities: make([]adminCapabilityView, 0, len(d.Capabilities)), Sources: []adminSourceView{},
		Availability: string(devices.AvailUnknown)}
	for _, c := range d.Capabilities {
		v.Capabilities = append(v.Capabilities, viewAdminCapability(c, d.Category))
	}
	return v
}

// Handlers: areas.

// adminListAreas lists all areas (floor, then name), all floors (level,
// then name) and all zones (name).
func (s *server) adminListAreas(w http.ResponseWriter, r *http.Request) {
	list, err := s.deps.Devices.ListAreas(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	floors, err := s.deps.Devices.ListFloors(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	zones, ok := s.listZonesView(w, r)
	if !ok {
		return
	}
	out := struct {
		Areas  []areaView  `json:"areas"`
		Floors []floorView `json:"floors"`
		Zones  []zoneView  `json:"zones"`
	}{Areas: make([]areaView, 0, len(list)), Floors: make([]floorView, 0, len(floors)), Zones: zones}
	for _, a := range list {
		v := viewArea(a)
		n := a.DeviceCount
		v.DeviceCount = &n
		out.Areas = append(out.Areas, v)
	}
	for _, f := range floors {
		out.Floors = append(out.Floors, viewFloor(f))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) adminCreateArea(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name    string `json:"name"`
		FloorID string `json:"floor_id"`
		ZoneID  string `json:"zone_id"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	name, ok := checkName(req.Name, maxAreaNameLen)
	if !ok {
		invalidInput(w, "invalid name")
		return
	}
	a, err := s.deps.Devices.CreateAreaIn(r.Context(), name, req.FloorID, req.ZoneID)
	if err != nil {
		deviceError(w, r, err)
		return
	}
	details := map[string]any{}
	if req.FloorID != "" {
		details["floor_id"] = req.FloorID
	}
	if req.ZoneID != "" {
		details["zone_id"] = req.ZoneID
	}
	if len(details) == 0 {
		details = nil
	}
	s.recordAdmin(r, "area.create", "area", a.ID, a.Name, details)
	writeJSON(w, http.StatusCreated, viewArea(a))
}

func (s *server) adminPatchArea(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req struct {
		Name     *string        `json:"name"`
		Position *int           `json:"position"`
		FloorID  nullableString `json:"floor_id"`
		ZoneID   nullableString `json:"zone_id"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	var p devices.AreaPatch
	changes := map[string]any{}
	if req.Name != nil {
		name, ok := checkName(*req.Name, maxAreaNameLen)
		if !ok {
			invalidInput(w, "invalid name")
			return
		}
		p.Name, changes["name"] = &name, name
	}
	if req.Position != nil {
		p.Position, changes["position"] = req.Position, *req.Position
	}
	if req.FloorID.Set {
		p.FloorID, changes["floor_id"] = &req.FloorID.Val, req.FloorID.Val
	}
	if req.ZoneID.Set {
		p.ZoneID, changes["zone_id"] = &req.ZoneID.Val, req.ZoneID.Val
	}
	id := chi.URLParam(r, "id")
	if err := s.deps.Devices.UpdateArea(ctx, id, p); err != nil {
		deviceError(w, r, err)
		return
	}
	list, err := s.deps.Devices.ListAreas(ctx)
	if err != nil {
		internalError(w, r, err)
		return
	}
	for _, a := range list {
		if a.ID == id {
			s.recordAdmin(r, "area.update", "area", a.ID, a.Name, changes)
			writeJSON(w, http.StatusOK, viewArea(a))
			return
		}
	}
	notFound(w, r) // deleted meanwhile
}

// adminDeleteArea deletes an area; its devices stay (without area), grants
// on the area are deleted.
func (s *server) adminDeleteArea(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := s.deps.Devices.DeleteArea(r.Context(), id); err != nil {
		deviceError(w, r, err)
		return
	}
	s.recordAdmin(r, "area.delete", "area", id, "", nil)
	w.WriteHeader(http.StatusNoContent)
}

// Handlers: floors.

const maxFloorNameLen = 100

// Floor levels: basement -1, ground floor 0, first floor 1 … (bounds:
// devices.MinFloorLevel, MaxFloorLevel).
const minFloorLevel, maxFloorLevel = devices.MinFloorLevel, devices.MaxFloorLevel

func (s *server) adminListFloors(w http.ResponseWriter, r *http.Request) {
	list, err := s.deps.Devices.ListFloors(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	out := struct {
		Floors []floorView `json:"floors"`
	}{Floors: make([]floorView, 0, len(list))}
	for _, f := range list {
		out.Floors = append(out.Floors, viewFloor(f))
	}
	writeJSON(w, http.StatusOK, out)
}

func validFloorLevel(l int) bool { return l >= minFloorLevel && l <= maxFloorLevel }

func (s *server) adminCreateFloor(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name  string `json:"name"`
		Level int    `json:"level"`
		Icon  string `json:"icon"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	name, ok := checkName(req.Name, maxFloorNameLen)
	if !ok || !validFloorLevel(req.Level) || len(req.Icon) > maxCategoryLen {
		invalidInput(w, "invalid name, level or icon")
		return
	}
	f, err := s.deps.Devices.CreateFloor(r.Context(), name, req.Level, req.Icon)
	if err != nil {
		deviceError(w, r, err)
		return
	}
	s.recordAdmin(r, "floor.create", "floor", f.ID, f.Name, map[string]any{"level": f.Level})
	writeJSON(w, http.StatusCreated, viewFloor(f))
}

func (s *server) adminPatchFloor(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req struct {
		Name  *string `json:"name"`
		Level *int    `json:"level"`
		Icon  *string `json:"icon"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	var p devices.FloorPatch
	changes := map[string]any{}
	if req.Name != nil {
		name, ok := checkName(*req.Name, maxFloorNameLen)
		if !ok {
			invalidInput(w, "invalid name")
			return
		}
		p.Name, changes["name"] = &name, name
	}
	if req.Level != nil {
		if !validFloorLevel(*req.Level) {
			invalidInput(w, "invalid level")
			return
		}
		p.Level, changes["level"] = req.Level, *req.Level
	}
	if req.Icon != nil {
		if len(*req.Icon) > maxCategoryLen {
			invalidInput(w, "invalid icon")
			return
		}
		p.Icon, changes["icon"] = req.Icon, *req.Icon
	}
	id := chi.URLParam(r, "id")
	if err := s.deps.Devices.UpdateFloor(ctx, id, p); err != nil {
		deviceError(w, r, err)
		return
	}
	list, err := s.deps.Devices.ListFloors(ctx)
	if err != nil {
		internalError(w, r, err)
		return
	}
	for _, f := range list {
		if f.ID == id {
			s.recordAdmin(r, "floor.update", "floor", f.ID, f.Name, changes)
			writeJSON(w, http.StatusOK, viewFloor(f))
			return
		}
	}
	notFound(w, r) // deleted meanwhile
}

// adminDeleteFloor deletes a floor; its areas stay, without a floor.
func (s *server) adminDeleteFloor(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := s.deps.Devices.DeleteFloor(r.Context(), id); err != nil {
		deviceError(w, r, err)
		return
	}
	s.recordAdmin(r, "floor.delete", "floor", id, "", nil)
	w.WriteHeader(http.StatusNoContent)
}

// Handlers: devices and capabilities.

// adminListDevices lists all devices with all capabilities (groups
// included), in area order; unassigned_only=true lists only the devices
// without area (Spec 7.14 "ohne Raum"), mobile devices excepted.
func (s *server) adminListDevices(w http.ResponseWriter, r *http.Request) {
	list, err := s.deps.Devices.ListDevices(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	sources, err := s.deps.Devices.DeviceSources(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	avail, err := s.capAvailability(r)
	if err != nil {
		internalError(w, r, err)
		return
	}
	unassigned := r.URL.Query().Get("unassigned_only") == "true"
	out := struct {
		Devices []adminDeviceView `json:"devices"`
	}{Devices: []adminDeviceView{}}
	for _, d := range list {
		// Mobile devices (phone, watch, tablet) have no room by nature: not "ohne Raum".
		if unassigned && (d.AreaID != "" || devices.IsMobileCategory(d.Category)) {
			continue
		}
		v := viewAdminDevice(d)
		v.Sources = viewAdminSources(sources[d.ID])
		v.withAvailability(avail)
		out.Devices = append(out.Devices, v)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) writeAdminDevice(w http.ResponseWriter, r *http.Request, status int, id string) {
	d, err := s.deps.Devices.GetDevice(r.Context(), id)
	if err != nil {
		deviceError(w, r, err)
		return
	}
	v := viewAdminDevice(d)
	sources, err := s.deps.Devices.DeviceSources(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	v.Sources = viewAdminSources(sources[d.ID])
	avail, err := s.capAvailability(r)
	if err != nil {
		internalError(w, r, err)
		return
	}
	v.withAvailability(avail)
	writeJSON(w, status, v)
}

// adminPatchDevice changes name, area (null or "" removes it), category and
// the disabled flag. A change of the flag is audited as device.disable /
// device.enable, separate from device.update.
func (s *server) adminPatchDevice(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name     *string        `json:"name"`
		AreaID   nullableString `json:"area_id"`
		Category *string        `json:"category"`
		Disabled *bool          `json:"disabled"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	var p devices.DevicePatch
	changes := map[string]any{}
	if req.Name != nil {
		name, ok := checkName(*req.Name, maxDeviceNameLen)
		if !ok {
			invalidInput(w, "invalid name")
			return
		}
		p.Name, changes["name"] = &name, name
	}
	if req.AreaID.Set {
		p.AreaID, changes["area_id"] = &req.AreaID.Val, req.AreaID.Val
	}
	if req.Category != nil {
		if len(*req.Category) > maxCategoryLen {
			invalidInput(w, "category too long")
			return
		}
		p.Category, changes["category"] = req.Category, *req.Category
	}
	id := chi.URLParam(r, "id")
	var flip *bool // the new disabled flag, if it changes
	if req.Disabled != nil {
		d, err := s.deps.Devices.GetDevice(r.Context(), id)
		if err != nil {
			deviceError(w, r, err)
			return
		}
		if d.Disabled != *req.Disabled {
			p.Disabled, flip = req.Disabled, req.Disabled
		}
	}
	if err := s.deps.Devices.UpdateDevice(r.Context(), id, p); err != nil {
		deviceError(w, r, err)
		return
	}
	if len(changes) > 0 || flip == nil {
		s.recordAdmin(r, "device.update", "device", id, "", changes)
	}
	if flip != nil {
		action := "device.enable"
		if *flip {
			action = "device.disable"
		}
		s.recordAdmin(r, action, "device", id, "", nil)
	}
	s.writeAdminDevice(w, r, http.StatusOK, id)
}

// adminDeleteDevice deletes a device (also a group) with its grants.
func (s *server) adminDeleteDevice(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	d, err := s.deps.Devices.GetDevice(ctx, chi.URLParam(r, "id"))
	if err != nil {
		deviceError(w, r, err)
		return
	}
	// An app's device token must not outlive its device.
	if s.deps.Mobile != nil {
		if _, err := s.deps.Mobile.RemoveByCoreDevice(ctx, d.ID); err != nil {
			internalError(w, r, err)
			return
		}
	}
	if err := s.deps.Devices.DeleteDevice(ctx, d.ID); err != nil {
		deviceError(w, r, err)
		return
	}
	s.recordAdmin(r, "device.delete", "device", d.ID, d.Name, nil)
	w.WriteHeader(http.StatusNoContent)
}

type reducedAccessView struct {
	UserID       string `json:"user_id"`
	CapabilityID string `json:"capability_id"`
	Before       string `json:"before"`
	After        string `json:"after"`
}

func viewReduced(list []devices.ReducedAccess) []reducedAccessView {
	out := make([]reducedAccessView, 0, len(list))
	for _, ra := range list {
		out = append(out, reducedAccessView{UserID: ra.UserID, CapabilityID: ra.CapabilityID,
			Before: levelName(ra.Before), After: levelName(ra.After)})
	}
	return out
}

// adminMergeDevices merges device from_id into {id}, keeping effective
// rights; users whose access had to be reduced are returned for review.
func (s *server) adminMergeDevices(w http.ResponseWriter, r *http.Request) {
	var req struct {
		FromID string `json:"from_id"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	into := chi.URLParam(r, "id")
	if req.FromID == "" || req.FromID == into {
		invalidInput(w, "from_id must name another device")
		return
	}
	res, err := s.deps.Devices.MergeDevices(r.Context(), into, req.FromID)
	if err != nil {
		deviceError(w, r, err)
		return
	}
	reduced := viewReduced(res.ReducedAccess)
	s.recordAdmin(r, "device.merge", "device", into, "", map[string]any{"from_id": req.FromID, "reduced_access": reduced})
	writeJSON(w, http.StatusOK, map[string]any{"reduced_access": reduced})
}

// adminPatchCapability changes a capability's administrator settings.
// stale_after_seconds 0 removes the threshold.
func (s *server) adminPatchCapability(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req struct {
		Name              *string         `json:"name"`
		DisplayOverride   *string         `json:"display_override"`
		RequirePIN        *bool           `json:"require_pin"`
		ExpectedOffline   *bool           `json:"expected_offline"`
		OfflineWindows    json.RawMessage `json:"offline_windows"`
		StaleAfterSeconds *int64          `json:"stale_after_seconds"`
		SecurityRelevant  *bool           `json:"security_relevant"`
		Disabled          *bool           `json:"disabled"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	p := devices.CapabilityPatch{DisplayOverride: req.DisplayOverride, RequirePIN: req.RequirePIN,
		ExpectedOffline: req.ExpectedOffline, OfflineWindows: req.OfflineWindows, SecurityRelevant: req.SecurityRelevant,
		Disabled: req.Disabled}
	changes := map[string]any{}
	if req.Name != nil {
		name, ok := checkName(*req.Name, maxDeviceNameLen)
		if !ok {
			invalidInput(w, "invalid name")
			return
		}
		p.Name, changes["name"] = &name, name
	}
	if req.StaleAfterSeconds != nil {
		if *req.StaleAfterSeconds < 0 || *req.StaleAfterSeconds > 365*24*3600 {
			invalidInput(w, "stale_after_seconds out of range")
			return
		}
		d := time.Duration(*req.StaleAfterSeconds) * time.Second
		p.StaleAfter, changes["stale_after_seconds"] = &d, *req.StaleAfterSeconds
	}
	for k, v := range map[string]any{"display_override": req.DisplayOverride, "require_pin": req.RequirePIN,
		"expected_offline": req.ExpectedOffline, "security_relevant": req.SecurityRelevant, "disabled": req.Disabled} {
		switch x := v.(type) {
		case *string:
			if x != nil {
				changes[k] = *x
			}
		case *bool:
			if x != nil {
				changes[k] = *x
			}
		}
	}
	if req.OfflineWindows != nil {
		changes["offline_windows"] = req.OfflineWindows
	}
	id := chi.URLParam(r, "id")
	if err := s.deps.Devices.UpdateCapability(ctx, id, p); err != nil {
		deviceError(w, r, err)
		return
	}
	c, err := s.deps.Devices.GetCapability(ctx, id)
	if err != nil {
		deviceError(w, r, err)
		return
	}
	d, err := s.deps.Devices.GetDevice(ctx, c.DeviceID)
	if err != nil {
		deviceError(w, r, err)
		return
	}
	s.recordAdmin(r, "capability.update", "capability", id, c.Name, changes)
	writeJSON(w, http.StatusOK, viewAdminCapability(c, d.Category))
}

// adminAssignCapability moves a capability to another device by hand.
func (s *server) adminAssignCapability(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DeviceID string `json:"device_id"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.DeviceID == "" {
		invalidInput(w, "device_id required")
		return
	}
	id := chi.URLParam(r, "id")
	if err := s.deps.Devices.AssignCapability(r.Context(), id, req.DeviceID); err != nil {
		deviceError(w, r, err)
		return
	}
	s.recordAdmin(r, "capability.assign", "capability", id, "", map[string]any{"device_id": req.DeviceID})
	writeJSON(w, http.StatusOK, map[string]string{"capability_id": id, "device_id": req.DeviceID})
}

// adminSplitCapability moves a capability to a new device of its own.
func (s *server) adminSplitCapability(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	devID, err := s.deps.Devices.SplitCapability(r.Context(), id)
	if err != nil {
		deviceError(w, r, err)
		return
	}
	s.recordAdmin(r, "capability.split", "capability", id, "", map[string]any{"device_id": devID})
	writeJSON(w, http.StatusOK, map[string]string{"capability_id": id, "device_id": devID})
}

// Handlers: merge suggestions.

type suggestionView struct {
	ID        string    `json:"id"`
	DeviceA   string    `json:"device_a"`
	DeviceB   string    `json:"device_b"`
	Reason    string    `json:"reason"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}

func (s *server) adminListSuggestions(w http.ResponseWriter, r *http.Request) {
	list, err := s.deps.Devices.ListSuggestions(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	out := struct {
		Suggestions []suggestionView `json:"suggestions"`
	}{Suggestions: make([]suggestionView, 0, len(list))}
	for _, sg := range list { // newest first (Registry)
		out.Suggestions = append(out.Suggestions, suggestionView{ID: sg.ID, DeviceA: sg.DeviceA, DeviceB: sg.DeviceB,
			Reason: sg.Reason, Status: string(sg.Status), CreatedAt: sg.CreatedAt})
	}
	writeJSON(w, http.StatusOK, out)
}

// suggestionError answers an error of accepting or rejecting: a
// suggestion that is no longer open is a conflict.
func suggestionError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, devices.ErrInvalid) {
		writeError(w, http.StatusConflict, CodeConflict, invalidMessage(err))
		return
	}
	deviceError(w, r, err)
}

func (s *server) adminAcceptSuggestion(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	res, err := s.deps.Devices.AcceptSuggestion(r.Context(), id)
	if err != nil {
		suggestionError(w, r, err)
		return
	}
	reduced := viewReduced(res.ReducedAccess)
	s.recordAdmin(r, "merge_suggestion.accept", "merge_suggestion", id, "", map[string]any{"reduced_access": reduced})
	writeJSON(w, http.StatusOK, map[string]any{"reduced_access": reduced})
}

func (s *server) adminRejectSuggestion(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := s.deps.Devices.RejectSuggestion(r.Context(), id); err != nil {
		suggestionError(w, r, err)
		return
	}
	s.recordAdmin(r, "merge_suggestion.reject", "merge_suggestion", id, "", nil)
	w.WriteHeader(http.StatusNoContent)
}

// Handlers: groups.

type groupView struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	AreaID          *string  `json:"area_id"`
	CapabilityID    string   `json:"capability_id"`
	DisplayOverride string   `json:"display_override"`
	MemberIDs       []string `json:"member_ids"`
}

func (s *server) viewGroup(r *http.Request, d devices.DeviceDetail) (groupView, error) {
	members, err := s.deps.Devices.GroupMembers(r.Context(), d.ID)
	if err != nil {
		return groupView{}, err
	}
	if members == nil {
		members = []string{}
	}
	v := groupView{ID: d.ID, Name: d.Name, AreaID: optString(d.AreaID), MemberIDs: members}
	if len(d.Capabilities) > 0 {
		v.CapabilityID, v.DisplayOverride = d.Capabilities[0].ID, d.Capabilities[0].DisplayOverride
	}
	return v, nil
}

// groupByID loads the group device {id}; other devices are a 404.
func (s *server) groupByID(w http.ResponseWriter, r *http.Request) (devices.DeviceDetail, bool) {
	d, err := s.deps.Devices.GetDevice(r.Context(), chi.URLParam(r, "id"))
	if err == nil && !d.IsGroup {
		err = devices.ErrNotFound
	}
	if err != nil {
		deviceError(w, r, err)
		return devices.DeviceDetail{}, false
	}
	return d, true
}

func (s *server) writeGroup(w http.ResponseWriter, r *http.Request, status int, id string) {
	d, err := s.deps.Devices.GetDevice(r.Context(), id)
	if err != nil {
		deviceError(w, r, err)
		return
	}
	v, err := s.viewGroup(r, d)
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, status, v)
}

// adminListGroups lists the groups in device order (area, name).
func (s *server) adminListGroups(w http.ResponseWriter, r *http.Request) {
	list, err := s.deps.Devices.ListDevices(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	out := struct {
		Groups []groupView `json:"groups"`
	}{Groups: []groupView{}}
	for _, d := range list {
		if !d.IsGroup {
			continue
		}
		v, err := s.viewGroup(r, d)
		if err != nil {
			internalError(w, r, err)
			return
		}
		out.Groups = append(out.Groups, v)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) adminCreateGroup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name        string   `json:"name"`
		AreaID      string   `json:"area_id"`
		DisplayType string   `json:"display_type"`
		MemberIDs   []string `json:"member_ids"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	name, ok := checkName(req.Name, maxDeviceNameLen)
	if !ok {
		invalidInput(w, "invalid name")
		return
	}
	d, err := s.deps.Devices.CreateGroup(r.Context(), name, req.AreaID, req.DisplayType, req.MemberIDs)
	if err != nil {
		deviceError(w, r, err)
		return
	}
	s.recordAdmin(r, "group.create", "device", d.ID, d.Name, map[string]any{"area_id": req.AreaID,
		"display_type": req.DisplayType, "member_ids": req.MemberIDs})
	s.writeGroup(w, r, http.StatusCreated, d.ID)
}

// adminPatchGroup changes name, area, display type and members of a group.
func (s *server) adminPatchGroup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	g, ok := s.groupByID(w, r)
	if !ok {
		return
	}
	var req struct {
		Name        *string        `json:"name"`
		AreaID      nullableString `json:"area_id"`
		DisplayType *string        `json:"display_type"`
		MemberIDs   *[]string      `json:"member_ids"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	// One transaction: an invalid part (members, area, display type)
	// changes nothing.
	p := devices.GroupPatch{DisplayType: req.DisplayType, MemberIDs: req.MemberIDs}
	changes := map[string]any{}
	if req.Name != nil {
		name, ok := checkName(*req.Name, maxDeviceNameLen)
		if !ok {
			invalidInput(w, "invalid name")
			return
		}
		p.Name, changes["name"] = &name, name
	}
	if req.AreaID.Set {
		p.AreaID, changes["area_id"] = &req.AreaID.Val, req.AreaID.Val
	}
	if req.MemberIDs != nil {
		changes["member_ids"] = *req.MemberIDs
	}
	if req.DisplayType != nil {
		changes["display_type"] = *req.DisplayType
	}
	if err := s.deps.Devices.UpdateGroup(ctx, g.ID, p); err != nil {
		deviceError(w, r, err)
		return
	}
	s.recordAdmin(r, "group.update", "device", g.ID, g.Name, changes)
	s.writeGroup(w, r, http.StatusOK, g.ID)
}

func (s *server) adminDeleteGroup(w http.ResponseWriter, r *http.Request) {
	g, ok := s.groupByID(w, r)
	if !ok {
		return
	}
	if err := s.deps.Devices.DeleteDevice(r.Context(), g.ID); err != nil {
		deviceError(w, r, err)
		return
	}
	s.recordAdmin(r, "group.delete", "device", g.ID, g.Name, nil)
	w.WriteHeader(http.StatusNoContent)
}
