package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/audit"
	"smarthome/internal/identity"
	"smarthome/internal/mobile"
	"smarthome/internal/policy"
)

// Handlers: the HomeSphere app as a device (internal/mobile). The routes
// are authenticated in two ways:
//
//   - registering (POST /mobile/devices) and listing one's devices (GET
//     /me/mobile-devices) are for people: a signed-in session (Origin
//     checked like every unsafe request) or, for registering, an
//     unrestricted API token of the user;
//   - reporting and fetching zones take the device token of exactly the
//     device in the path (Authorization: Bearer shm_…): it opens nothing
//     else, needs no cookie and no Origin;
//   - removing takes either: the device's own token, its owner (session or
//     unrestricted token) or an administrator.
//
// The device token never appears in a log or audit entry; it is in the
// response of the registration only.

// mobileReportsPerMinute limits the reports of one device (the app reports
// at most every few minutes; this only stops a runaway client).
const mobileReportsPerMinute = 60

type mobileCtxKey struct{}

// mobileDeviceFrom returns the device the request's token belongs to.
func mobileDeviceFrom(ctx context.Context) mobile.Device {
	d, _ := ctx.Value(mobileCtxKey{}).(mobile.Device)
	return d
}

// mobileRoutes registers the routes that authenticate by device token
// themselves; the caller mounts them outside requireAuth.
func (s *server) mobileDeviceRoutes(r chi.Router) {
	r.Route("/mobile/devices/{id}", func(r chi.Router) {
		r.Group(func(r chi.Router) {
			r.Use(s.mobileDeviceAuth)
			r.Post("/report", s.mobileReport)
			r.Get("/zones", s.mobileZones)
			r.Put("/push", s.mobilePutPush)
			r.Delete("/push", s.mobileDeletePush)
		})
		r.Delete("/", s.mobileRemove)
	})
}

// mobileDeviceAuth admits the device token of the device in the path and
// nothing else. Unknown, malformed, other devices' and revoked tokens alike
// are 401 (the app then offers to register again); so is a token whose
// user is disabled or gone.
func (s *server) mobileDeviceAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d, ok, err := s.deviceTokenOf(r)
		if err != nil {
			internalError(w, r, err)
			return
		}
		if !ok || d.ID != chi.URLParam(r, "id") {
			writeError(w, http.StatusUnauthorized, CodeUnauthenticated, "invalid device token")
			return
		}
		if allowed, wait, doAudit := s.limiter.allow("mobile:"+d.ID, mobileReportsPerMinute); !allowed {
			if doAudit {
				s.record(r.Context(), securityEntry(mobileAuditActor(d), "mobile.rate_limited", "mobile_device", d.ID, d.Name,
					map[string]any{"route": routePattern(r)}, CodeRateLimited))
			}
			w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())))
			writeError(w, http.StatusTooManyRequests, CodeRateLimited, "too many reports, try again later")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), mobileCtxKey{}, d)))
	})
}

// deviceTokenOf resolves a device token in the Authorization header: ok is
// false without one or if it is not valid (also for a disabled user).
func (s *server) deviceTokenOf(r *http.Request) (d mobile.Device, ok bool, err error) {
	token, has := bearerToken(r)
	if !has || !strings.HasPrefix(token, mobile.TokenPrefix) {
		return mobile.Device{}, false, nil
	}
	d, err = s.deps.Mobile.Authenticate(r.Context(), token)
	if errors.Is(err, mobile.ErrInvalidToken) {
		return mobile.Device{}, false, nil
	}
	if err != nil {
		return mobile.Device{}, false, err
	}
	u, err := s.deps.Identity.GetUser(r.Context(), d.UserID)
	if errors.Is(err, identity.ErrNotFound) || (err == nil && u.Disabled) {
		return mobile.Device{}, false, nil
	}
	if err != nil {
		return mobile.Device{}, false, err
	}
	return d, true, nil
}

// mobileAuditActor is the device acting as itself (a report, a sign-out in
// the app).
func mobileAuditActor(d mobile.Device) audit.Actor {
	return audit.Actor{Kind: "mobile_device", ID: d.ID, Name: d.Name}
}

// mayManageMobile: a session, or a token that is neither read-only nor
// restricted to targets (it acts as its user in full).
func mayManageMobile(a *authInfo) bool {
	if a == nil {
		return false
	}
	if a.actor.Kind == policy.ActorToken {
		sc := a.actor.Scope
		return sc == nil || (!sc.ReadOnly && len(sc.Targets) == 0)
	}
	return a.session != nil
}

type mobileZonesView struct {
	Zones []mobile.Zone `json:"zones"`
}

func zonesOrEmpty(z []mobile.Zone) []mobile.Zone {
	if z == nil {
		return []mobile.Zone{}
	}
	return z
}

func (s *server) mobileRegister(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a := authFrom(ctx)
	if !mayManageMobile(a) {
		writeError(w, http.StatusForbidden, CodeForbidden, "a signed-in session or an unrestricted API token is required")
		return
	}
	var req mobile.RegisterInput
	if !decodeJSON(w, r, &req) {
		return
	}
	res, err := s.deps.Mobile.Register(ctx, a.user.ID, req)
	switch {
	case errors.Is(err, mobile.ErrInvalid):
		invalidInput(w, strings.TrimPrefix(err.Error(), mobile.ErrInvalid.Error()+": "))
		return
	case errors.Is(err, mobile.ErrLimit):
		writeError(w, http.StatusConflict, CodeConflict, "too many registered devices")
		return
	case err != nil:
		internalError(w, r, err)
		return
	}
	zones, err := s.deps.Mobile.Zones(ctx)
	if err != nil {
		internalError(w, r, err)
		return
	}
	s.record(ctx, securityEntry(a.auditActor(), "mobile.register", "mobile_device", res.Device.ID, res.Device.Name,
		map[string]any{"model": res.Device.Model, "rotated": res.Rotated}, audit.ResultOK))
	writeJSON(w, http.StatusCreated, struct {
		DeviceID        string        `json:"device_id"`
		Token           string        `json:"token"`
		ReportIntervalS int           `json:"report_interval_s"`
		Zones           []mobile.Zone `json:"zones"`
	}{res.Device.ID, res.Token, int(s.deps.Mobile.ReportInterval(ctx) / time.Second), zonesOrEmpty(zones)})
}

func (s *server) mobileReport(w http.ResponseWriter, r *http.Request) {
	d := mobileDeviceFrom(r.Context())
	var req mobile.ReportInput
	if !decodeJSON(w, r, &req) {
		return
	}
	res, err := s.deps.Mobile.Report(r.Context(), d.ID, req)
	switch {
	case errors.Is(err, mobile.ErrInvalid):
		invalidInput(w, strings.TrimPrefix(err.Error(), mobile.ErrInvalid.Error()+": "))
		return
	case errors.Is(err, mobile.ErrNotFound): // removed between the token check and now
		writeError(w, http.StatusUnauthorized, CodeUnauthenticated, "invalid device token")
		return
	case err != nil:
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Zones           []mobile.Zone `json:"zones"`
		ReportIntervalS int           `json:"report_interval_s"`
	}{zonesOrEmpty(res.Zones), res.ReportIntervalS})
}

func (s *server) mobileZones(w http.ResponseWriter, r *http.Request) {
	zones, err := s.deps.Mobile.Zones(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, mobileZonesView{Zones: zonesOrEmpty(zones)})
}

// mobileRemove removes a device on behalf of its own token (signing out of
// the app), its owner or an administrator. Whoever else asks is told the
// device does not exist.
func (s *server) mobileRemove(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := chi.URLParam(r, "id")
	var (
		actor audit.Actor
		d     mobile.Device
	)
	if token, has := bearerToken(r); has && strings.HasPrefix(token, mobile.TokenPrefix) {
		dev, ok, err := s.deviceTokenOf(r)
		if err != nil {
			internalError(w, r, err)
			return
		}
		if !ok || dev.ID != id {
			writeError(w, http.StatusUnauthorized, CodeUnauthenticated, "invalid device token")
			return
		}
		d, actor = dev, mobileAuditActor(dev)
	} else {
		a := authFrom(ctx)
		if a == nil {
			writeError(w, http.StatusUnauthorized, CodeUnauthenticated, "authentication required")
			return
		}
		if !mayManageMobile(a) {
			writeError(w, http.StatusForbidden, CodeForbidden, "a signed-in session or an unrestricted API token is required")
			return
		}
		dev, err := s.deps.Mobile.Get(ctx, id)
		if errors.Is(err, mobile.ErrNotFound) || (err == nil && dev.UserID != a.user.ID && !a.user.IsAdmin) {
			notFound(w, r)
			return
		}
		if err != nil {
			internalError(w, r, err)
			return
		}
		d, actor = dev, a.auditActor()
	}
	if err := s.deps.Mobile.Remove(ctx, id); err != nil && !errors.Is(err, mobile.ErrNotFound) {
		internalError(w, r, err)
		return
	}
	s.record(ctx, securityEntry(actor, "mobile.remove", "mobile_device", d.ID, d.Name,
		map[string]any{"owner_id": d.UserID}, audit.ResultOK))
	w.WriteHeader(http.StatusNoContent)
}

type mobileDeviceView struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	Model        string     `json:"model"`
	OSVersion    string     `json:"os_version"`
	AppVersion   string     `json:"app_version"`
	Zone         string     `json:"zone"`
	CreatedAt    time.Time  `json:"created_at"`
	LastReportAt *time.Time `json:"last_report_at"`
	Online       bool       `json:"online"`
}

// listMyMobileDevices lists the signed-in user's registered apps, by name.
func (s *server) listMyMobileDevices(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	list, err := s.deps.Mobile.ListForUser(ctx, authFrom(ctx).user.ID)
	if err != nil {
		internalError(w, r, err)
		return
	}
	zones, err := s.deps.Mobile.Zones(ctx)
	if err != nil {
		internalError(w, r, err)
		return
	}
	limit := 3 * s.deps.Mobile.ReportInterval(ctx)
	now := s.now()
	out := struct {
		Devices []mobileDeviceView `json:"devices"`
	}{Devices: make([]mobileDeviceView, 0, len(list))}
	for _, d := range list {
		ref := d.CreatedAt
		if d.ReportedAt != nil {
			ref = *d.ReportedAt
		}
		out.Devices = append(out.Devices, mobileDeviceView{ID: d.ID, Name: d.Name, Model: d.Model, OSVersion: d.OSVersion,
			AppVersion: d.AppVersion, Zone: mobile.ZoneValue(mobile.CanonicalZone(d.ZoneID, zones), zones), CreatedAt: d.CreatedAt, LastReportAt: d.ReportedAt,
			Online: d.ReportedAt != nil && now.Sub(ref) <= limit})
	}
	writeJSON(w, http.StatusOK, out)
}

// now is the API's clock.
func (s *server) now() time.Time {
	if s.deps.Now != nil {
		return s.deps.Now()
	}
	return time.Now()
}
