package api

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/automations"
	"smarthome/internal/devices"
	"smarthome/internal/maptiles"
	"smarthome/internal/policy"
)

// Handlers: the map (Karte dashboard). The tiles come from the core's cache
// (maptiles); positions of people and devices are not served here, they come
// with the device list the viewer is allowed to see.

// tileCacheSeconds is how long the browser may keep a tile (7 days).
const tileCacheSeconds = 7 * 24 * 3600

// mapTilePath is the template the web interface gives its map layer.
const mapTilePath = "/api/v1/map/tiles/{z}/{x}/{y}.png"

// mapZoneView is a zone or the home as the map draws it.
type mapZoneView struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Icon      string  `json:"icon"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	RadiusM   int     `json:"radius_m"`
	IsHome    bool    `json:"is_home"`
}

// mapRoutes registers the endpoints for signed-in users and tokens.
func (s *server) mapRoutes(r chi.Router) {
	r.Get("/map/config", s.mapConfig)
	r.Get("/map/tiles/{z}/{x}/{y}", s.mapTile)
}

// mapConfig tells the map what it draws besides the devices: whether it is
// on, the tile address, the attribution and the zones with the home. Zones
// are for administrators and for viewers who may see at least one device
// with a location; others get none.
func (s *server) mapConfig(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	cfg, err := s.deps.Tiles.Config(ctx)
	if err != nil {
		internalError(w, r, err)
		return
	}
	out := struct {
		Enabled     bool          `json:"enabled"`
		Tiles       string        `json:"tiles"`
		Attribution string        `json:"attribution"`
		MaxZoom     int           `json:"max_zoom"`
		Zones       []mapZoneView `json:"zones"`
	}{Enabled: cfg.Enabled, Tiles: mapTilePath, Attribution: cfg.Attribution, MaxZoom: maptiles.MaxZoom, Zones: []mapZoneView{}}
	a := authFrom(ctx)
	admin := a != nil && a.actor.Kind == policy.ActorUser && a.user.IsAdmin
	allowed := admin
	if !allowed {
		list, ok := s.visibleDevices(w, r)
		if !ok {
			return
		}
		allowed = seesLocation(list)
	}
	if allowed {
		zones, err := s.mapZones(r)
		if err != nil {
			internalError(w, r, err)
			return
		}
		out.Zones = zones
	}
	writeJSON(w, http.StatusOK, out)
}

// seesLocation: one of the devices has a location capability.
func seesLocation(list []devices.DeviceView) bool {
	for _, d := range list {
		for _, c := range d.Capabilities {
			if c.Key == "location" && c.Level >= policy.LevelView {
				return true
			}
		}
	}
	return false
}

// mapZones lists the home of the settings (if set) and the zones with a
// location, by name: id, name, icon, centre and radius, nothing else.
func (s *server) mapZones(r *http.Request) ([]mapZoneView, error) {
	ctx := r.Context()
	out := []mapZoneView{}
	var lat, lon float64
	if err := s.deps.Settings.GetJSON(ctx, automations.SettingLatitude, &lat); err != nil {
		return nil, err
	}
	if err := s.deps.Settings.GetJSON(ctx, automations.SettingLongitude, &lon); err != nil {
		return nil, err
	}
	if lat != 0 || lon != 0 {
		radius, err := s.deps.Settings.GetInt(ctx, automations.SettingRadius)
		if err != nil || radius < automations.MinRadius {
			radius = automations.DefaultRadius
		}
		out = append(out, mapZoneView{ID: "home", Latitude: lat, Longitude: lon, RadiusM: radius, IsHome: true})
	}
	list, err := s.deps.Devices.ListZones(ctx)
	if err != nil {
		return nil, err
	}
	for _, z := range list {
		if z.Latitude == nil || z.Longitude == nil {
			continue
		}
		radius := devices.DefaultZoneRadius
		if z.RadiusM != nil {
			radius = *z.RadiusM
		}
		out = append(out, mapZoneView{ID: z.ID, Name: z.Name, Icon: z.Icon, Latitude: *z.Latitude, Longitude: *z.Longitude, RadiusM: radius, IsHome: z.IsHome})
	}
	return out, nil
}

// mapTile serves one tile: /map/tiles/{z}/{x}/{y}.png. Only digits are
// accepted for the three numbers; anything else is a 400 before the tile
// server is asked.
func (s *server) mapTile(w http.ResponseWriter, r *http.Request) {
	y, hasExt := strings.CutSuffix(chi.URLParam(r, "y"), ".png")
	z, okZ := maptiles.ParseCoord(chi.URLParam(r, "z"))
	x, okX := maptiles.ParseCoord(chi.URLParam(r, "x"))
	yy, okY := maptiles.ParseCoord(y)
	if !hasExt || !okZ || !okX || !okY {
		invalidInput(w, "invalid tile")
		return
	}
	ctx := r.Context()
	user := ActorFrom(ctx).UserID
	if user == "" {
		user = "token:" + ActorFrom(ctx).TokenID
	}
	t, err := s.deps.Tiles.Get(ctx, user, z, x, yy)
	switch {
	case err == nil:
		h := w.Header()
		h.Set("Content-Type", t.ContentType)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "private, max-age="+strconv.Itoa(tileCacheSeconds))
		h.Set("Content-Length", strconv.Itoa(len(t.Data)))
		h.Set("Last-Modified", t.ModTime.UTC().Format(http.TimeFormat))
		_, _ = w.Write(t.Data)
	case errors.Is(err, maptiles.ErrInvalid):
		invalidInput(w, "invalid tile")
	case errors.Is(err, maptiles.ErrDisabled):
		notFound(w, r)
	case errors.Is(err, maptiles.ErrRateLimited):
		w.Header().Set("Retry-After", "5")
		writeError(w, http.StatusTooManyRequests, CodeRateLimited, "too many tiles requested, try again shortly")
	case errors.Is(err, maptiles.ErrUpstream):
		// The detail names the tile server's answer, not for the browser.
		slog.Warn("api: map tile", "z", z, "x", x, "y", yy, "err", err)
		w.Header().Set("Cache-Control", "no-store")
		writeError(w, http.StatusBadGateway, CodeInvalidUpstream, "the tile server is not available")
	default:
		internalError(w, r, err)
	}
}
