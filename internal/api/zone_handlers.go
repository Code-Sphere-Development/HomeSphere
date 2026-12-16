package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/devices"
)

// Handlers: zones (Bereiche). Rooms belong to a zone (zone_id of the area
// endpoints); devices stay with their rooms.

const (
	maxZoneNameLen    = 100
	maxZoneIconLen    = 64
	maxZoneAddressLen = 500
)

type zoneView struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Icon        string   `json:"icon"`
	Address     string   `json:"address"`
	Latitude    *float64 `json:"latitude"`
	Longitude   *float64 `json:"longitude"`
	RadiusM     *int     `json:"radius_m"`
	IsHome      bool     `json:"is_home"`
	IsPrimary   bool     `json:"is_primary"`
	RoomCount   int      `json:"room_count"`
	DeviceCount int      `json:"device_count"`
}

func viewZone(z devices.Zone) zoneView {
	return zoneView{ID: z.ID, Name: z.Name, Icon: z.Icon, Address: z.Address, Latitude: z.Latitude, Longitude: z.Longitude,
		RadiusM: z.RadiusM, IsHome: z.IsHome, IsPrimary: z.IsPrimary, RoomCount: z.RoomCount, DeviceCount: z.DeviceCount}
}

// patchField is an optional JSON value: Set tells whether the field was
// present; null is Set with a nil Val.
type patchField[T any] struct {
	Set bool
	Val *T
}

func (o *patchField[T]) UnmarshalJSON(b []byte) error {
	o.Set = true
	if string(b) == "null" {
		o.Val = nil
		return nil
	}
	o.Val = new(T)
	return json.Unmarshal(b, o.Val)
}

var zoneIconRe = regexp.MustCompile(`^mdi:[a-z0-9-]{1,60}$`)

// zoneTexts checks the free texts of a zone.
func zoneTexts(w http.ResponseWriter, icon, address string) bool {
	// An icon is an "mdi:<name>" (or none): the web app resolves it from its
	// own set, nothing else is stored.
	if ic := strings.TrimSpace(icon); utf8.RuneCountInString(ic) > maxZoneIconLen || (ic != "" && !zoneIconRe.MatchString(ic)) {
		invalidInput(w, "invalid icon")
		return false
	}
	if utf8.RuneCountInString(strings.TrimSpace(address)) > maxZoneAddressLen {
		invalidInput(w, "invalid address")
		return false
	}
	return true
}

func (s *server) listZonesView(w http.ResponseWriter, r *http.Request) ([]zoneView, bool) {
	list, err := s.deps.Devices.ListZones(r.Context())
	if err != nil {
		internalError(w, r, err)
		return nil, false
	}
	out := make([]zoneView, 0, len(list))
	for _, z := range list {
		out = append(out, viewZone(z))
	}
	return out, true
}

// adminListZones lists all zones by name, with their room and device counts.
func (s *server) adminListZones(w http.ResponseWriter, r *http.Request) {
	out, ok := s.listZonesView(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"zones": out})
}

func (s *server) adminCreateZone(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name      string   `json:"name"`
		Icon      string   `json:"icon"`
		Address   string   `json:"address"`
		Latitude  *float64 `json:"latitude"`
		Longitude *float64 `json:"longitude"`
		RadiusM   *int     `json:"radius_m"`
		IsHome    bool     `json:"is_home"`
		IsPrimary bool     `json:"is_primary"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	name, ok := checkName(req.Name, maxZoneNameLen)
	if !ok {
		invalidInput(w, "invalid name")
		return
	}
	if !zoneTexts(w, req.Icon, req.Address) {
		return
	}
	z, err := s.deps.Devices.CreateZone(r.Context(), devices.ZoneInput{Name: name, Icon: req.Icon, Address: req.Address,
		Latitude: req.Latitude, Longitude: req.Longitude, RadiusM: req.RadiusM, IsHome: req.IsHome, IsPrimary: req.IsPrimary})
	if err != nil {
		deviceError(w, r, err)
		return
	}
	var details map[string]any
	if z.Latitude != nil {
		details = map[string]any{"latitude": *z.Latitude, "longitude": *z.Longitude, "radius_m": *z.RadiusM}
	}
	if z.IsHome {
		if details == nil {
			details = map[string]any{}
		}
		details["is_home"], details["is_primary"] = z.IsHome, z.IsPrimary
	}
	s.resyncPresence(r)
	s.recordAdmin(r, "zone.create", "zone", z.ID, z.Name, details)
	writeJSON(w, http.StatusCreated, viewZone(z))
}

func (s *server) adminPatchZone(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req struct {
		Name      *string             `json:"name"`
		Icon      *string             `json:"icon"`
		Address   *string             `json:"address"`
		Latitude  patchField[float64] `json:"latitude"`
		Longitude patchField[float64] `json:"longitude"`
		RadiusM   patchField[int]     `json:"radius_m"`
		IsHome    *bool               `json:"is_home"`
		IsPrimary *bool               `json:"is_primary"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	var p devices.ZonePatch
	changes := map[string]any{}
	if req.Name != nil {
		name, ok := checkName(*req.Name, maxZoneNameLen)
		if !ok {
			invalidInput(w, "invalid name")
			return
		}
		p.Name, changes["name"] = &name, name
	}
	icon, address := "", ""
	if req.Icon != nil {
		icon, p.Icon, changes["icon"] = *req.Icon, req.Icon, *req.Icon
	}
	if req.Address != nil {
		address, p.Address, changes["address"] = *req.Address, req.Address, *req.Address
	}
	if !zoneTexts(w, icon, address) {
		return
	}
	if req.Latitude.Set != req.Longitude.Set {
		invalidInput(w, "latitude and longitude belong together")
		return
	}
	if req.Latitude.Set {
		p.SetLocation = true
		p.Latitude, p.Longitude, p.RadiusM = req.Latitude.Val, req.Longitude.Val, req.RadiusM.Val
		changes["latitude"], changes["longitude"], changes["radius_m"] = req.Latitude.Val, req.Longitude.Val, req.RadiusM.Val
	} else if req.RadiusM.Set {
		if req.RadiusM.Val == nil {
			invalidInput(w, "radius_m must not be null without a location change")
			return
		}
		p.RadiusM, changes["radius_m"] = req.RadiusM.Val, *req.RadiusM.Val
	}
	if req.IsHome != nil {
		p.IsHome, changes["is_home"] = req.IsHome, *req.IsHome
	}
	if req.IsPrimary != nil {
		p.IsPrimary, changes["is_primary"] = req.IsPrimary, *req.IsPrimary
	}
	id := chi.URLParam(r, "id")
	if err := s.deps.Devices.UpdateZone(ctx, id, p); err != nil {
		deviceError(w, r, err)
		return
	}
	s.resyncPresence(r)
	list, err := s.deps.Devices.ListZones(ctx)
	if err != nil {
		internalError(w, r, err)
		return
	}
	for _, z := range list {
		if z.ID == id {
			s.recordAdmin(r, "zone.update", "zone", z.ID, z.Name, changes)
			writeJSON(w, http.StatusOK, viewZone(z))
			return
		}
	}
	notFound(w, r) // deleted meanwhile
}

// adminDeleteZone deletes a zone; its rooms stay, without a zone.
func (s *server) adminDeleteZone(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := s.deps.Devices.DeleteZone(r.Context(), id); err != nil {
		deviceError(w, r, err)
		return
	}
	s.resyncPresence(r)
	s.recordAdmin(r, "zone.delete", "zone", id, "", nil)
	w.WriteHeader(http.StatusNoContent)
}

// resyncPresence recomputes the presence of all phones from their stored
// zones after the zones changed (a zone may count as home now, or no more).
func (s *server) resyncPresence(r *http.Request) {
	if s.deps.Mobile == nil {
		return
	}
	if err := s.deps.Mobile.ResyncPresence(r.Context()); err != nil {
		slog.Error("api: resync presence after zone change", "err", err)
	}
}
