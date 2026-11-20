// Package api is the HTTP interface of the core: JSON under /api/v1,
// sessions and clients (Endgeräte), and the security middleware every
// request passes (real client IP, security headers, Origin check,
// authentication, admin check).
package api

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/audit"
	"smarthome/internal/devices"
	"smarthome/internal/events"
	"smarthome/internal/identity"
	"smarthome/internal/plugins"
	"smarthome/internal/policy"
	"smarthome/internal/settings"
)

// Settings keys of the api package.
const (
	// SettingTrustedProxies lists the reverse proxies (CIDR prefixes or
	// addresses) whose X-Forwarded-For and X-Forwarded-Proto are believed.
	SettingTrustedProxies = "trusted_proxies"
	// SettingAllowedOrigins lists further origins ("https://home.example")
	// allowed to send unsafe requests besides the request's own host.
	SettingAllowedOrigins = "allowed_origins"
)

// RegisterSettings declares the settings of the api package.
func RegisterSettings(s *settings.Service) {
	s.Register(SettingTrustedProxies, []string{})
	s.Register(SettingAllowedOrigins, []string{})
}

// TokenAuthenticator resolves API tokens (Authorization: Bearer) to an
// actor; any error means the token is not valid. Implemented in Task 13.
type TokenAuthenticator interface {
	AuthenticateToken(ctx context.Context, token string) (policy.Actor, error)
}

// Deps bundles the services the API uses. Identity and Settings are
// required; Tokens may be nil (bearer tokens are then never valid).
type Deps struct {
	Identity *identity.Service
	Settings *settings.Service
	Audit    *audit.Log
	Bus      *events.Bus
	Grants   *policy.Store
	Engine   *policy.Engine
	Devices  *devices.Registry
	Plugins  *plugins.Host
	Tokens   TokenAuthenticator
}

type server struct {
	deps Deps
}

// NewServer returns the HTTP handler of the core. Paths outside /api/v1
// are left to the web UI (Task 19) and answer 404 for now.
func NewServer(deps Deps) http.Handler {
	s := &server{deps: deps}
	root := chi.NewRouter()
	root.Use(realIP(deps.Settings), securityHeaders, originCheck(deps.Settings))
	root.Mount("/api/v1", s.apiRouter())
	root.NotFound(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "404 page not found", http.StatusNotFound)
	})
	return root
}

func (s *server) apiRouter() http.Handler {
	r := chi.NewRouter()
	r.Use(s.authenticate)
	// Unknown API paths reveal nothing to anonymous callers.
	r.NotFound(requireAuth(http.HandlerFunc(notFound)).ServeHTTP)
	r.MethodNotAllowed(requireAuth(http.HandlerFunc(methodNotAllowed)).ServeHTTP)

	r.Get("/ping", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	r.Route("/auth", func(r chi.Router) {
		r.Get("/state", s.authState)
		r.Post("/setup", s.setup)
		r.Post("/login", s.login)
		r.Post("/logout", s.logout)
	})
	r.Group(func(r chi.Router) {
		r.Use(requireAuth)
		r.Get("/me", s.getMe)
		r.Patch("/me", s.patchMe)
		r.Group(func(r chi.Router) {
			r.Use(requireSession)
			r.Post("/me/password", s.changePassword)
			r.Post("/me/pin", s.changePIN)
			r.Get("/me/clients", s.listMyClients)
			r.Patch("/me/clients/{id}", s.patchMyClient)
			r.Delete("/me/clients/{id}", s.revokeMyClient)
			r.Post("/me/clients/{id}/copy-settings-to/{target}", s.copyClientSettings)
		})
		r.Route("/admin", func(r chi.Router) {
			r.Use(requireAdmin)
			r.Get("/users/{id}/clients", s.adminListClients)
			r.Delete("/users/{id}/clients/{clientID}", s.adminRevokeClient)
		})
	})
	return r
}

// record writes an audit entry; a failure is logged, not shown to the
// caller (the action itself succeeded).
func (s *server) record(ctx context.Context, e audit.Entry) {
	if s.deps.Audit == nil {
		return
	}
	if err := s.deps.Audit.Record(ctx, e); err != nil {
		slog.Error("api: audit record failed", "action", e.Action, "err", err)
	}
}
