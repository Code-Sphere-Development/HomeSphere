package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/geocode"
)

// Geocoder looks up addresses (*geocode.Service).
type Geocoder interface {
	Search(ctx context.Context, query, acceptLanguage string) ([]geocode.Place, error)
}

// adminGeocode answers POST /admin/location/geocode {"query"} with the
// places found: {"places": [{display_name, lat, lon}]}.
func (s *server) adminGeocode(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Query string `json:"query"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	places, err := s.deps.Geocoder.Search(r.Context(), in.Query, r.Header.Get("Accept-Language"))
	switch {
	case err == nil:
		if places == nil {
			places = []geocode.Place{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"places": places})
	case errors.Is(err, geocode.ErrQuery):
		invalidInput(w, err.Error())
	case errors.Is(err, geocode.ErrRateLimited):
		w.Header().Set("Retry-After", "1")
		writeError(w, http.StatusTooManyRequests, CodeRateLimited, err.Error())
	case errors.Is(err, geocode.ErrUpstream):
		// The detail may carry the request URL (with the address) and
		// internal dial errors: logged, not sent.
		slog.Warn("api: address search failed", "err", err)
		writeError(w, http.StatusBadGateway, CodeSourceUnreachable, geocode.ErrUpstream.Error())
	default:
		internalError(w, r, err)
	}
}

// geocodeRoutes registers the address search under /admin.
func (s *server) geocodeRoutes(r chi.Router) {
	r.Post("/location/geocode", s.adminGeocode)
}
