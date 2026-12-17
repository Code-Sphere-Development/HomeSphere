// Package api is the HTTP interface of the core: JSON under /api/v1,
// sessions and clients (Endgeräte), and the security middleware every
// request passes (real client IP, security headers, Origin check,
// authentication, admin check).
package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/applog"
	"smarthome/internal/audit"
	"smarthome/internal/automations"
	"smarthome/internal/calendar"
	"smarthome/internal/dashboards"
	"smarthome/internal/devices"
	"smarthome/internal/events"
	"smarthome/internal/health"
	"smarthome/internal/history"
	"smarthome/internal/identity"
	"smarthome/internal/maptiles"
	"smarthome/internal/mobile"
	"smarthome/internal/notify"
	"smarthome/internal/notify/alexa"
	"smarthome/internal/notify/apns"
	"smarthome/internal/notify/signal"
	"smarthome/internal/notify/telegram"
	"smarthome/internal/notify/webpush"
	"smarthome/internal/plugins"
	"smarthome/internal/policy"
	"smarthome/internal/settings"
	"smarthome/internal/tasks"
	"smarthome/internal/web"
)

// Settings keys of the api package.
const (
	// SettingTrustedProxies lists the reverse proxies (CIDR prefixes or
	// addresses) whose X-Forwarded-For and X-Forwarded-Proto are believed.
	SettingTrustedProxies = "trusted_proxies"
	// SettingAllowedOrigins lists further origins ("https://home.example")
	// allowed to send unsafe requests besides the request's own host.
	SettingAllowedOrigins = "allowed_origins"
	// SettingLoginRatePerMinute is how many sign-in attempts (login, MFA,
	// setup, invitations) one client IP may make per minute.
	SettingLoginRatePerMinute = "login_rate_per_minute"
)

// RegisterSettings declares the settings of the api package.
func RegisterSettings(s *settings.Service) {
	s.Register(SettingTrustedProxies, []string{}, validTrustedProxies)
	s.Register(SettingAllowedOrigins, []string{}, validOrigins)
	s.Register(SettingLoginRatePerMinute, DefaultLoginRatePerMinute, settings.Positive)
	s.Register(SettingEnergyPrice, 0.0, validEnergyPrice)
}

// validTrustedProxies accepts CIDR prefixes and single addresses.
func validTrustedProxies(v any) error {
	for _, e := range v.([]string) {
		e = strings.TrimSpace(e)
		if _, err := netip.ParsePrefix(e); err == nil {
			continue
		}
		if _, err := netip.ParseAddr(e); err != nil {
			return fmt.Errorf("%q is neither an address nor a CIDR prefix", e)
		}
	}
	return nil
}

// validOrigins accepts http(s) origins ("https://home.example:8443").
func validOrigins(v any) error {
	for _, o := range v.([]string) {
		if _, ok := parseOrigin(o); !ok {
			return fmt.Errorf("%q is not an http(s) origin", o)
		}
	}
	return nil
}

// TokenAuthenticator resolves API tokens (Authorization: Bearer) to an
// actor (policy.IdentityTokens). An error wrapping identity.ErrTokenInvalid
// means the token is not valid (the request stays anonymous); any other
// error is a failure to check it (500).
type TokenAuthenticator interface {
	AuthenticateToken(ctx context.Context, token string) (policy.Actor, error)
}

// PluginHost is what the API uses of the plugin host (*plugins.Host).
type PluginHost interface {
	List(ctx context.Context) []plugins.PluginStatus
	Enable(ctx context.Context, id string) error
	Disable(ctx context.Context, id string) error
	Restart(ctx context.Context, id string) error
	GetConfig(ctx context.Context, id string) (json.RawMessage, error)
	ConfigSchema(id string) (json.RawMessage, map[string]map[string]string, error)
	SetConfig(ctx context.Context, id string, cfg json.RawMessage) error
	Action(ctx context.Context, pluginID, action string, payload json.RawMessage) (json.RawMessage, error)
	Snapshot(ctx context.Context, pluginID, extCapID string) ([]byte, string, error)
	ServeAsset(w http.ResponseWriter, r *http.Request, pluginID, assetPath string)
}

// HistoryReader is what the API uses of the history (*history.Reader).
type HistoryReader interface {
	Query(ctx context.Context, capID string, from, to time.Time, maxPoints int) (history.Result, error)
}

// Timer is a stoppable one-shot timer (see Deps.NewTimer).
type Timer interface {
	C() <-chan time.Time
	Stop() bool
}

type realTimer struct{ t *time.Timer }

func (r realTimer) C() <-chan time.Time { return r.t.C }
func (r realTimer) Stop() bool          { return r.t.Stop() }

// AppsRouter gives the platform what it needs of the apps
// (*apps.Manager): the handlers of hostname apps and the app origins core
// pages may frame.
type AppsRouter interface {
	// HostHandler returns the handler of the app reached under host (a
	// Host header value), if any.
	HostHandler(host string) (http.Handler, bool)
	// FrameOrigins lists the app origins (scheme://host[:port]) a core
	// page served for r may frame.
	FrameOrigins(r *http.Request) []string
}

// Deps bundles the services the API uses. Identity and Settings are
// required; Tokens may be nil (bearer tokens are then never valid). The
// device, plugin and WebSocket endpoints need Bus, Grants, Engine, Devices
// and Plugins.
type Deps struct {
	Identity *identity.Service
	Settings *settings.Service
	Audit    *audit.Log
	Bus      *events.Bus
	Grants   *policy.Store
	Engine   *policy.Engine
	Devices  *devices.Registry
	// Dashboards is required by the dashboard endpoints.
	Dashboards *dashboards.Service
	// History is required by the history endpoint (404 without it).
	History HistoryReader
	Plugins PluginHost
	Tokens  TokenAuthenticator
	// Health is required by GET /health and the WebSocket health
	// summary; it is told about insecure external access (realIP).
	Health *health.Service
	// Metrics serves /metrics (Prometheus) to API tokens with
	// scope.metrics; 404 without it.
	Metrics http.Handler
	// Backup serves the backup, restore, export/import and recovery key
	// endpoints (404 without it).
	Backup BackupService
	// SelfUpdate serves the update endpoints below /admin/system (404
	// without it).
	SelfUpdate SelfUpdate
	// SysInfo serves GET /admin/system/info (404 without it).
	SysInfo SystemInfo
	// MQTT serves the MQTT account and status endpoints (404 without it).
	MQTT MQTTBroker
	// Helpers serves the mode endpoints (404 without it).
	Helpers HelperService
	// Automations serves the automation endpoints (404 without it).
	Automations *automations.Service
	// AutomationEngine is told about every rule change and serves dry
	// runs (POST /admin/automations/{id}/dry-run: 404 without it).
	AutomationEngine AutomationEngine
	// Notify serves the notification center and quiet hours endpoints
	// below /me (404 without it).
	Notify *notify.Notifier
	// Push serves the Web Push subscription endpoints below /me and the
	// VAPID public key (404 without it).
	Push *webpush.Service
	// Telegram serves the Telegram link endpoints below /me and the bot
	// token endpoints below /admin (404 without it).
	Telegram *telegram.Service
	// Apns serves the app push (APNs) settings below /admin (404 without it).
	Apns *apns.Service
	// Signal serves the Signal link endpoints below /me and the service
	// endpoints below /admin (404 without it).
	Signal *signal.Service
	// Alexa serves the Alexa ("Notify Me") link endpoints below /me.
	Alexa *alexa.Service
	// Hardware serves the hardware detection endpoints (404 without it).
	Hardware HardwareDetector
	// Mobile serves the HomeSphere app endpoints below /mobile and
	// /me/mobile-devices (404 without it).
	Mobile *mobile.Service
	// Streams serves camera live video (GET /capabilities/{id}/stream;
	// 503 stream_unavailable without it).
	Streams StreamService
	// Widgets serves the widget package endpoints (404 without it; GET
	// /widgets then lists plugin widgets only).
	Widgets WidgetStore
	// WidgetGitHub installs widget packages from GitHub releases (nil: the
	// GitHub endpoints answer 404).
	WidgetGitHub WidgetGitHub
	// PluginGitHub installs plugins from GitHub releases (nil: the GitHub
	// plugin endpoints answer 404).
	PluginGitHub PluginGitHub
	// Geocoder looks up the home address (nil: POST /admin/location/geocode
	// answers 404).
	Geocoder Geocoder
	// Tiles serves the map endpoints below /map (404 without it).
	Tiles *maptiles.Service
	// Apps routes app hostnames and adds the app origins to frame-src
	// (nil: no apps).
	Apps AppsRouter
	// AppService serves the app endpoints: the list, launch and the admin
	// management (404 without it).
	AppService *AppService
	// Market and MarketInstaller serve the marketplace endpoints below
	// /admin/market (404 unless both are set); Market also names the
	// source of market plugins and widgets in the admin lists.
	Market          MarketSources
	MarketInstaller MarketInstaller
	// Tasks serves the task endpoints below /tasks and /admin/tasks and
	// decides who gets tasks_changed (404 without it).
	Tasks *tasks.Store
	// AppLog is the error log (GET/DELETE /admin/logs, POST /client-errors);
	// the endpoints are missing without it.
	AppLog *applog.Sink
	// Calendars and CalendarService serve the calendar endpoints below
	// /calendars and /admin/calendars and decide who gets calendars_changed
	// (404 unless both are set). CalendarLocation is the platform time zone
	// (nil: UTC).
	Calendars        *calendar.Store
	CalendarService  *calendar.Service
	CalendarLocation func() *time.Location
	// Statistics serves the long-term statistics of capabilities (404
	// without it); days and months follow CalendarLocation.
	Statistics StatisticsReader
	// Restart is called after a restore was staged (the app shuts down
	// and exits with backup.ExitRestart); nil: no restart.
	Restart func()
	// Now is the clock of the sign-in rate limit and of the cookie conflict
	// audit limit; nil means time.Now.
	Now func() time.Time
	// NewTimer creates the WebSocket timers that fire when a grant of the
	// connection's user starts or ends (the delay is measured on Engine's
	// clock); nil means real timers.
	NewTimer func(d time.Duration) Timer
}

type server struct {
	deps Deps
	// oauthStates are the sign-in states issued to plugins (plugin_oauth.go).
	oauthStates *oauthStates
	// haImportMu serializes imports of Home Assistant automations, so one is
	// not imported twice by concurrent requests.
	haImportMu sync.Mutex
	// updateCheckMu lets one "check for updates now" run at a time.
	updateCheckMu sync.Mutex
	limiter       *rateLimiter
	// conflicts rate-limits the audit rows of session cookie conflicts.
	conflicts conflictAudits
	ws        *wsHub
	// wsSlow: a WebSocket client that takes no message for this long is
	// disconnected (wsSlowConsumer; shorter in tests).
	wsSlow time.Duration
	// wsBuffer: bus events buffered per WebSocket connection
	// (wsEventBuffer; smaller in tests to force drops).
	wsBuffer int
	// streamRecheck: how often a camera stream re-checks the viewer's
	// session or token and access (wsRecheck; shorter in tests).
	streamRecheck time.Duration
	// wsEventHook, if set (tests only), runs in a connection's run loop
	// before each bus event is handled.
	wsEventHook func(events.Event)
	// sandbox holds the tokens of the sandbox frame.
	sandbox *SandboxTokens
	// sandboxRuntime returns the frame's runtime script (web.SandboxRuntime;
	// a stub in tests).
	sandboxRuntime func() ([]byte, bool)
}

// Server is the HTTP handler of the core.
type Server struct {
	http.Handler
	s *server
}

// CloseWebSockets closes all open WebSocket connections with 1001 (going
// away), refuses new ones and waits (at most 5 s) until their handlers,
// which use the store, have ended. http.Server.Shutdown does not track
// hijacked connections: call it after Shutdown, before closing the
// services the API uses.
func (srv *Server) CloseWebSockets() { srv.s.ws.closeAll() }

// OpenWebSockets is the number of WebSocket connections whose handler has
// not ended.
func (srv *Server) OpenWebSockets() int { return srv.s.ws.count() }

// NewServer returns the HTTP handler of the core: /api/v1, /metrics and the
// embedded web UI for all other paths.
func NewServer(deps Deps) *Server {
	if deps.NewTimer == nil {
		deps.NewTimer = func(d time.Duration) Timer { return realTimer{time.NewTimer(d)} }
	}
	s := &server{oauthStates: &oauthStates{}, deps: deps, limiter: newRateLimiter(deps.Now), ws: newWSHub(), wsSlow: wsSlowConsumer, wsBuffer: wsEventBuffer,
		streamRecheck: wsRecheck, sandbox: NewSandboxTokens(deps.Now), sandboxRuntime: web.SandboxRuntime}
	s.sandbox.check = sandboxSessionCheck(deps.Identity, deps.Settings)
	root := chi.NewRouter()
	var insecure func(string)
	if deps.Health != nil {
		insecure = deps.Health.RecordInsecureAccess
	}
	root.Use(securityHeaders(deps.Apps), originCheck(deps.Settings))
	root.Mount("/api/v1", s.apiRouter())
	// The sandbox frame: no session, no cookies, the token decides.
	root.Mount(strings.TrimSuffix(sandboxPrefix, "/"), s.sandboxRouter())
	root.With(s.authenticate).Get("/metrics", s.metrics)
	// Everything else is the web UI (static, public: it holds no data),
	// except unknown /api/ paths, which stay plain 404s.
	spa := web.Handler()
	root.NotFound(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			http.Error(w, "404 page not found", http.StatusNotFound)
			return
		}
		spa.ServeHTTP(w, r)
	})
	// realIP runs first, also for app hostnames; those then leave before
	// any other core middleware.
	var h http.Handler = root
	if deps.Apps != nil {
		h = hostRouter(deps.Apps, root)
	}
	return &Server{Handler: realIP(deps.Settings, insecure)(h), s: s}
}

func (s *server) apiRouter() http.Handler {
	r := chi.NewRouter()
	r.Use(s.authenticate, mfaGate)
	// Unknown API paths reveal nothing to anonymous callers.
	r.NotFound(requireAuth(http.HandlerFunc(notFound)).ServeHTTP)
	r.MethodNotAllowed(requireAuth(http.HandlerFunc(methodNotAllowed)).ServeHTTP)

	r.Get("/ping", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	r.Route("/auth", func(r chi.Router) {
		r.Get("/state", s.authState)
		r.With(s.rateLimit).Get("/invite/{token}", s.lookupInvite)
		// Signing in and out is for people, not API tokens.
		r.Group(func(r chi.Router) {
			r.Use(rejectTokens)
			r.Post("/logout", s.logout)
			r.Group(func(r chi.Router) {
				r.Use(s.rateLimit)
				r.Post("/setup", s.setup)
				r.Post("/login", s.login)
				r.Post("/mfa", s.mfa)
				r.Post("/invite/{token}", s.acceptInvite)
			})
		})
	})
	// The app's device token is its own credential: these routes check it
	// themselves (a user's session or API token opens nothing here).
	if s.deps.Mobile != nil {
		s.mobileDeviceRoutes(r)
	}
	// The redirect address OAuth plugins register at their service: the
	// browser arrives as a navigation, so it answers anonymous callers with
	// the login page itself instead of 401 (see plugin_oauth.go).
	r.Get("/plugins/{id}/oauth/callback", s.oauthCallback)
	r.Group(func(r chi.Router) {
		r.Use(requireAuth)
		if s.deps.Mobile != nil {
			r.Post("/mobile/devices", s.mobileRegister)
		}
		// Everything personal needs a signed-in session, never a token.
		r.Group(func(r chi.Router) {
			r.Use(requireSession)
			if s.deps.AppLog != nil {
				r.With(s.rateLimitUser("client-errors")).Post("/client-errors", s.postClientError)
			}
			r.Get("/me", s.getMe)
			r.Patch("/me", s.patchMe)
			r.Put("/me/emails", s.putMeEmails)
			r.Post("/me/password", s.changePassword)
			r.Post("/me/pin", s.changePIN)
			r.Post("/me/totp/begin", s.beginTOTP)
			r.Post("/me/totp/confirm", s.confirmTOTP)
			r.Post("/me/totp/recovery-codes", s.regenerateRecoveryCodes)
			r.Get("/me/clients", s.listMyClients)
			r.Patch("/me/clients/{id}", s.patchMyClient)
			r.Delete("/me/clients/{id}", s.revokeMyClient)
			r.Post("/me/clients/{id}/copy-settings-to/{target}", s.copyClientSettings)
			if s.deps.Mobile != nil {
				r.Get("/me/mobile-devices", s.listMyMobileDevices)
			}
			if s.deps.Helpers != nil {
				r.Get("/me/presence", s.getMyPresence)
			}
			r.Get("/me/navigation", s.getNavigation)
			r.Put("/me/navigation", s.putNavigation)
			r.Put("/me/start", s.putStart)
			if s.deps.Notify != nil {
				s.notifyRoutes(r)
			}
			if s.deps.Push != nil {
				s.pushRoutes(r)
			}
			if s.deps.Telegram != nil {
				s.telegramRoutes(r)
			}
			if s.deps.Signal != nil {
				s.signalRoutes(r)
			}
			if s.deps.Alexa != nil {
				r.Get("/me/alexa", s.getMyAlexa)
				r.With(s.rateLimitUser("alexa")).Put("/me/alexa", s.linkMyAlexa)
				r.Delete("/me/alexa", s.unlinkMyAlexa)
			}
			// Tasks are ticked and edited by people: sessions only.
			if s.deps.Tasks != nil {
				s.taskRoutes(r)
			}
			if s.calendarEnabled() {
				s.calendarRoutes(r)
			}
		})
		// Devices, plugin UI and the WebSocket: sessions and tokens, every
		// access decided by devices.Registry.
		if s.deps.Push != nil {
			r.Get("/push/vapid-public-key", s.getVAPIDKey)
		}
		r.Get("/devices", s.listDevices)
		r.Get("/devices/{id}", s.getDevice)
		r.Get("/areas", s.listAreas)
		r.Post("/capabilities/{id}/command", s.command)
		r.Get("/capabilities/{id}/snapshot", s.snapshot)
		r.Get("/capabilities/{id}/stream", s.cameraStream)
		r.Get("/capabilities/{id}/history", s.capabilityHistory)
		r.Get("/capabilities/{id}/statistics", s.capabilityStatistics)
		r.Get("/energy/consumption", s.energyConsumption)
		r.Get("/energy/power-trend", s.energyPowerTrend)
		if s.deps.Tiles != nil {
			s.mapRoutes(r)
		}
		r.Get("/plugins", s.listPluginUIs)
		r.Get("/plugins/{id}/manifest-ui", s.manifestUI)
		r.Post("/plugins/{id}/actions/{action}", s.pluginAction)
		r.Get("/plugins/{id}/assets/*", s.pluginAsset)
		r.Head("/plugins/{id}/assets/*", s.pluginAsset)
		r.Get("/plugins/{id}/logo", s.pluginLogo)
		r.Head("/plugins/{id}/logo", s.pluginLogo)
		r.Get("/widgets", s.listForeignWidgets)
		r.With(requireSession).Post("/sandbox/tokens", s.createSandboxToken)
		r.With(requireSession).Get("/widgets/{id}/assets/*", s.widgetAsset)
		r.With(requireSession).Head("/widgets/{id}/assets/*", s.widgetAsset)
		r.Get("/ws", s.serveWS)
		r.Get("/health", s.getHealth)
		// Dashboards: sessions and tokens may read what they may open.
		r.Get("/dashboards", s.listDashboards)
		r.With(requireAdmin).Get("/dashboards/templates", s.listDashboardTemplates)
		r.Get("/dashboards/{slug}", s.getDashboard)
		r.Get("/dashboards/{id}/background-image", s.getBackgroundImage)
		// Apps: sessions and tokens may list what they may open; only
		// sessions launch (the ticket is bound to the session).
		r.Get("/apps", s.listApps)
		r.With(requireSession).Post("/apps/{id}/launch", s.launchApp)
		r.Route("/admin", func(r chi.Router) {
			r.Use(requireAdmin)
			s.adminRoutes(r)
		})
	})
	return r
}

// adminRoutes registers /admin/* (requireAdmin is applied by the caller).
func (s *server) adminRoutes(r chi.Router) {
	r.Get("/users", s.adminListUsers)
	r.Post("/users", s.adminCreateUser)
	r.Get("/users/{id}", s.adminGetUser)
	r.Patch("/users/{id}", s.adminPatchUser)
	r.Delete("/users/{id}", s.adminDeleteUser)
	r.Get("/users/{id}/effective", s.adminEffective)
	r.Get("/users/{id}/clients", s.adminListClients)
	r.Delete("/users/{id}/clients/{clientID}", s.adminRevokeClient)
	r.Post("/users/{id}/totp/reset", s.adminResetTOTP)
	r.Post("/users/{id}/unlock", s.adminUnlock)
	r.Get("/roles", s.adminListRoles)
	r.Post("/roles", s.adminCreateRole)
	r.Patch("/roles/{id}", s.adminPatchRole)
	r.Delete("/roles/{id}", s.adminDeleteRole)
	r.Get("/grants", s.adminListGrants)
	r.Post("/grants", s.adminCreateGrant)
	r.Patch("/grants/{id}", s.adminPatchGrant)
	r.Delete("/grants/{id}", s.adminDeleteGrant)
	if s.deps.Telegram != nil {
		s.telegramAdminRoutes(r)
	}
	if s.deps.Apns != nil {
		s.apnsAdminRoutes(r)
	}
	if s.deps.Signal != nil {
		s.signalAdminRoutes(r)
	}
	if s.deps.Notify != nil {
		s.notifyGroupRoutes(r)
	}
	// API tokens are managed with a signed-in session only: a token cannot
	// mint or revoke tokens directly. This is not a security boundary
	// against a token with the Admin right: such a token equals an
	// administrator session without a second factor (it may create users
	// and install plugins), which the form that grants it says.
	r.With(requireSession).Get("/tokens", s.listTokens)
	r.With(requireSession).Post("/tokens", s.createToken)
	r.With(requireSession).Delete("/tokens/{id}", s.deleteToken)
	r.Get("/invites", s.listInvites)
	r.Post("/invites", s.createInvite)
	r.Delete("/invites/{id}", s.deleteInvite)
	r.Get("/areas", s.adminListAreas)
	r.Post("/areas", s.adminCreateArea)
	r.Patch("/areas/{id}", s.adminPatchArea)
	r.Delete("/areas/{id}", s.adminDeleteArea)
	r.Get("/zones", s.adminListZones)
	r.Post("/zones", s.adminCreateZone)
	r.Patch("/zones/{id}", s.adminPatchZone)
	r.Delete("/zones/{id}", s.adminDeleteZone)
	r.Get("/floors", s.adminListFloors)
	r.Post("/floors", s.adminCreateFloor)
	r.Patch("/floors/{id}", s.adminPatchFloor)
	r.Delete("/floors/{id}", s.adminDeleteFloor)
	r.Get("/devices", s.adminListDevices)
	r.Patch("/devices/{id}", s.adminPatchDevice)
	r.Delete("/devices/{id}", s.adminDeleteDevice)
	r.Post("/devices/{id}/merge", s.adminMergeDevices)
	r.Patch("/capabilities/{id}", s.adminPatchCapability)
	r.Post("/capabilities/{id}/assign", s.adminAssignCapability)
	r.Post("/capabilities/{id}/split", s.adminSplitCapability)
	r.Get("/merge-suggestions", s.adminListSuggestions)
	r.Post("/merge-suggestions/{id}/accept", s.adminAcceptSuggestion)
	r.Post("/merge-suggestions/{id}/reject", s.adminRejectSuggestion)
	r.Get("/groups", s.adminListGroups)
	r.Post("/groups", s.adminCreateGroup)
	r.Patch("/groups/{id}", s.adminPatchGroup)
	r.Delete("/groups/{id}", s.adminDeleteGroup)
	r.Get("/dashboards", s.adminListDashboards)
	r.Post("/dashboards", s.adminCreateDashboard)
	r.Patch("/dashboards/{id}", s.adminPatchDashboard)
	r.Delete("/dashboards/{id}", s.adminDeleteDashboard)
	r.Put("/dashboards/{id}/access", s.adminPutDashboardAccess)
	r.Put("/dashboards/{id}/layouts/{form_factor}", s.adminPutDashboardLayout)
	r.Put("/dashboards/{id}/tabs", s.adminPutDashboardTabs)
	r.Put("/dashboards/{id}/background-image", s.adminPutBackgroundImage)
	r.Delete("/dashboards/{id}/background-image", s.adminDeleteBackgroundImage)
	r.Delete("/dashboards/{id}/layouts/{form_factor}", s.adminDeleteDashboardLayout)
	r.Post("/dashboards/{id}/convert", s.adminConvertDashboard)
	r.Get("/apps", s.adminListApps)
	r.Post("/apps", s.adminCreateApp)
	r.Put("/apps/order", s.adminPutAppOrder)
	r.Get("/apps/{id}", s.adminGetApp)
	r.Patch("/apps/{id}", s.adminPatchApp)
	r.Delete("/apps/{id}", s.adminDeleteApp)
	r.Get("/apps/{id}/access", s.adminGetAppAccess)
	r.Put("/apps/{id}/access", s.adminPutAppAccess)
	r.Get("/supervisor", s.adminSupervisor)
	r.Get("/supervisor/apps", s.adminSupervisorApps)
	r.Post("/supervisor/apps", s.adminSupervisorInstall)
	r.Post("/supervisor/apps/{catalog_id}/start", s.adminSupervisorOp("app.start", SupervisorClient.Start))
	r.Post("/supervisor/apps/{catalog_id}/stop", s.adminSupervisorOp("app.stop", SupervisorClient.Stop))
	r.Post("/supervisor/apps/{catalog_id}/restart", s.adminSupervisorOp("app.restart", SupervisorClient.Restart))
	r.Post("/supervisor/apps/{catalog_id}/update", s.adminSupervisorOp("app.update_image", SupervisorClient.Update))
	r.Delete("/supervisor/apps/{catalog_id}", s.adminSupervisorRemove)
	r.Get("/supervisor/apps/{catalog_id}/logs", s.adminSupervisorLogs)
	r.Get("/supervisor/jobs/{id}", s.adminSupervisorJob)
	r.Get("/audit", s.adminListAudit)
	if s.deps.AppLog != nil {
		r.Get("/logs", s.adminListLogs)
		r.Delete("/logs", s.adminClearLogs)
	}
	r.Get("/settings", s.adminGetSettings)
	r.Patch("/settings", s.adminPatchSettings)
	r.Get("/plugins", s.adminListPlugins)
	r.Post("/plugins/check-updates", s.adminCheckUpdates)
	r.Get("/add-device-options", s.adminAddDeviceOptions)
	r.Get("/plugins/{id}/config-schema", s.adminGetPluginConfigSchema)
	r.Post("/plugins/{id}/enable", s.adminEnablePlugin)
	r.Post("/plugins/{id}/disable", s.adminDisablePlugin)
	r.Post("/plugins/{id}/restart", s.adminRestartPlugin)
	r.Get("/plugins/{id}/config", s.adminGetPluginConfig)
	r.Put("/plugins/{id}/config", s.adminPutPluginConfig)
	if s.deps.PluginGitHub != nil {
		s.pluginGitHubRoutes(r)
	}
	if s.deps.Geocoder != nil {
		s.geocodeRoutes(r)
	}
	if s.deps.Backup != nil {
		s.backupRoutes(r)
	}
	if s.deps.SelfUpdate != nil {
		s.systemUpdateRoutes(r)
	}
	r.Post("/system/restart", s.adminRestartSystem)
	if s.deps.SysInfo != nil {
		r.Get("/system/info", s.adminGetSystemInfo)
	}
	if s.deps.MQTT != nil {
		s.mqttRoutes(r)
	}
	if s.deps.Helpers != nil {
		s.helperRoutes(r)
	}
	if s.deps.Automations != nil {
		s.automationRoutes(r)
		if s.deps.Plugins != nil && s.deps.Devices != nil {
			s.haImportRoutes(r)
		}
	}
	if s.deps.Hardware != nil {
		s.hardwareRoutes(r)
	}
	if s.deps.Widgets != nil {
		s.widgetRoutes(r)
	}
	if s.deps.Market != nil && s.deps.MarketInstaller != nil {
		s.marketRoutes(r)
	}
	if s.deps.Tasks != nil {
		s.taskAdminRoutes(r)
	}
	if s.calendarEnabled() {
		s.calendarAdminRoutes(r)
	}
}

// recordAdmin audits an administrative change by the request's
// administrator; details must not contain secrets.
func (s *server) recordAdmin(r *http.Request, action, targetKind, targetID, targetName string, details any) {
	a := authFrom(r.Context())
	s.record(r.Context(), audit.AdminEntry(a.auditActor(), action, targetKind, targetID, targetName, details))
}

// recordUser audits an everyday change by the request's user (ticking or
// editing tasks): not security relevant, kept like ordinary entries;
// details must not contain secrets.
func (s *server) recordUser(r *http.Request, action, targetKind, targetID string, details any) {
	a := authFrom(r.Context())
	e := audit.AdminEntry(a.auditActor(), action, targetKind, targetID, "", details)
	e.SecurityRelevant = false
	s.record(r.Context(), e)
}

// recordPartial audits a multi-step administrative change that failed
// part-way: what was applied before step failed (result "partial").
func (s *server) recordPartial(r *http.Request, action, targetKind, targetID, targetName string, applied map[string]any, step string) {
	if len(applied) == 0 {
		return // nothing changed
	}
	a := authFrom(r.Context())
	e := audit.AdminEntry(a.auditActor(), action, targetKind, targetID, targetName,
		map[string]any{"applied": applied, "failed": step})
	e.Result = "partial"
	s.record(r.Context(), e)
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
