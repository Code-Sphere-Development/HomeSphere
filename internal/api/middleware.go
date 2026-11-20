package api

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/identity"
	"smarthome/internal/policy"
	"smarthome/internal/settings"
)

type ctxKey int

const (
	ctxRequestInfo ctxKey = iota + 1
	ctxAuth
)

// requestInfo is what realIP learned about the connection.
type requestInfo struct {
	clientIP string
	https    bool
}

// authInfo is the authenticated party of a request. session, token and
// mfa are set for cookie sessions only.
type authInfo struct {
	actor   policy.Actor
	user    identity.User
	session *identity.Session
	token   string // the sh_session cookie value
	mfa     identity.MFAStatus
}

// mfaPending: the user has two-factor authentication, this session has
// not passed it yet.
func (a *authInfo) mfaPending() bool {
	return a.session != nil && a.mfa.Enrolled && !a.session.MFAPassed
}

// enrollmentRequired: the user must set up two-factor authentication
// before using this session for anything else.
func (a *authInfo) enrollmentRequired() bool {
	return a.session != nil && a.mfa.Required && !a.mfa.Enrolled
}

// ActorFrom returns the actor of an authenticated request; the zero Actor
// (which policy denies everything) otherwise.
func ActorFrom(ctx context.Context) policy.Actor {
	if a := authFrom(ctx); a != nil {
		return a.actor
	}
	return policy.Actor{}
}

func authFrom(ctx context.Context) *authInfo {
	a, _ := ctx.Value(ctxAuth).(*authInfo)
	return a
}

// ClientIP returns the client address of the request (see realIP).
func ClientIP(ctx context.Context) string {
	if ri, ok := ctx.Value(ctxRequestInfo).(requestInfo); ok {
		return ri.clientIP
	}
	return ""
}

// requestIsHTTPS reports whether the client reached us over HTTPS: directly,
// or according to X-Forwarded-Proto of a trusted proxy.
func requestIsHTTPS(r *http.Request) bool {
	if ri, ok := r.Context().Value(ctxRequestInfo).(requestInfo); ok {
		return ri.https
	}
	return r.TLS != nil
}

// stringList reads a []string setting; an unreadable value is logged and
// treated as empty (fail closed).
func stringList(ctx context.Context, s *settings.Service, key string) []string {
	var v []string
	if err := s.GetJSON(ctx, key, &v); err != nil {
		slog.Warn("api: setting unreadable, treated as empty", "key", key, "err", err)
		return nil
	}
	return v
}

// trustedProxies parses settings.trusted_proxies: CIDR prefixes or single
// addresses. Invalid entries are logged and skipped.
func trustedProxies(ctx context.Context, s *settings.Service) []netip.Prefix {
	var out []netip.Prefix
	for _, e := range stringList(ctx, s, SettingTrustedProxies) {
		e = strings.TrimSpace(e)
		if p, err := netip.ParsePrefix(e); err == nil {
			out = append(out, p.Masked())
		} else if a, err := netip.ParseAddr(e); err == nil {
			out = append(out, netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen()))
		} else {
			slog.Warn("api: invalid trusted proxy entry skipped", "entry", e)
		}
	}
	return out
}

func inPrefixes(ps []netip.Prefix, a netip.Addr) bool {
	for _, p := range ps {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

func parseRemoteAddr(remote string) (netip.Addr, bool) {
	if ap, err := netip.ParseAddrPort(remote); err == nil {
		return ap.Addr().Unmap(), true
	}
	if a, err := netip.ParseAddr(remote); err == nil {
		return a.Unmap(), true
	}
	return netip.Addr{}, false
}

// realIP determines the client address. X-Forwarded-For and
// X-Forwarded-Proto are only believed when the connection comes from an
// address in settings.trusted_proxies; then the client is the rightmost
// X-Forwarded-For entry that is not itself a trusted proxy (entries further
// left are whatever the client claimed). A request the proxy received over
// plain HTTP (X-Forwarded-Proto: http) from a public address is reported
// to insecure (if set) with the client address.
func realIP(s *settings.Service, insecure func(clientIP string)) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ri := requestInfo{https: r.TLS != nil}
			peer, ok := parseRemoteAddr(r.RemoteAddr)
			if !ok {
				ri.clientIP = r.RemoteAddr
			} else {
				ri.clientIP = peer.String()
				if trusted := trustedProxies(r.Context(), s); inPrefixes(trusted, peer) {
					client := forwardedClient(r, trusted, peer)
					ri.clientIP = client.String()
					switch proto := lastToken(r.Header.Values("X-Forwarded-Proto")); {
					case strings.EqualFold(proto, "https"):
						ri.https = true
					case strings.EqualFold(proto, "http") && insecure != nil && isPublic(client):
						insecure(ri.clientIP)
					}
				}
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxRequestInfo, ri)))
		})
	}
}

// cgnat is the shared address space of carrier-grade NAT (and VPNs such
// as Tailscale): not reachable from the internet.
var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// isPublic reports whether a is an internet address (not private,
// loopback, link-local, CGNAT or unspecified).
func isPublic(a netip.Addr) bool {
	return a.IsValid() && !a.IsPrivate() && !a.IsLoopback() && !a.IsLinkLocalUnicast() &&
		!a.IsUnspecified() && !cgnat.Contains(a)
}

func forwardedClient(r *http.Request, trusted []netip.Prefix, peer netip.Addr) netip.Addr {
	var hops []string
	for _, v := range r.Header.Values("X-Forwarded-For") {
		hops = append(hops, strings.Split(v, ",")...)
	}
	client := peer
	for i := len(hops) - 1; i >= 0; i-- {
		a, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			break
		}
		client = a.Unmap()
		if !inPrefixes(trusted, client) {
			break
		}
	}
	return client
}

func lastToken(values []string) string {
	if len(values) == 0 {
		return ""
	}
	parts := strings.Split(values[len(values)-1], ",")
	return strings.TrimSpace(parts[len(parts)-1])
}

// pluginAssetPrefix is where plugin UI files are served (Task 14); they are
// not core pages and get no frame options.
const pluginAssetPrefix = "/api/v1/plugins/"

const baseCSP = "default-src 'self'; img-src 'self' data: blob:; style-src 'self' 'unsafe-inline'; connect-src 'self'; " +
	"object-src 'none'; base-uri 'self'; form-action 'self'"

// securityHeaders sets the security headers of every response; core pages
// must not be framed.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		if strings.HasPrefix(r.URL.Path, pluginAssetPrefix) {
			h.Set("Content-Security-Policy", baseCSP)
		} else {
			h.Set("Content-Security-Policy", baseCSP+"; frame-ancestors 'none'")
			h.Set("X-Frame-Options", "DENY")
		}
		next.ServeHTTP(w, r)
	})
}

func isSafeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

func isWebSocketUpgrade(r *http.Request) bool {
	return strings.EqualFold(strings.TrimSpace(r.Header.Get("Upgrade")), "websocket")
}

// bearerToken returns the token of an "Authorization: Bearer" header.
func bearerToken(r *http.Request) (string, bool) {
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	token = strings.TrimSpace(token)
	return token, token != ""
}

// originCheck protects against cross-site requests: unsafe methods and
// WebSocket upgrades must carry an Origin that is the request's own host
// or listed in settings.allowed_origins. Without Origin only API clients
// (Authorization: Bearer, which browsers do not send cross-site without
// CORS) pass; authenticate then ignores any cookie of such a request.
func originCheck(s *settings.Service) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if isSafeMethod(r.Method) && !isWebSocketUpgrade(r) {
				next.ServeHTTP(w, r)
				return
			}
			origin := r.Header.Get("Origin")
			if origin == "" {
				if _, ok := bearerToken(r); ok {
					next.ServeHTTP(w, r)
					return
				}
				writeError(w, http.StatusForbidden, CodeForbidden, "origin header required")
				return
			}
			if !originAllowed(origin, r.Host, requestIsHTTPS(r), stringList(r.Context(), s, SettingAllowedOrigins)) {
				writeError(w, http.StatusForbidden, CodeForbidden, "origin not allowed")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// origin is a parsed http(s) origin: lower-case scheme and host name and
// the effective port (the scheme's default if none is given).
type origin struct {
	scheme, host, port string
}

func defaultPort(scheme string) string {
	if scheme == "https" {
		return "443"
	}
	return "80"
}

// splitHostPort splits "host[:port]" into the lower-case host name (IPv6
// without brackets) and the effective port for scheme.
func splitHostPort(hostport, scheme string) (string, string) {
	hostport = strings.ToLower(hostport)
	if h, p, err := net.SplitHostPort(hostport); err == nil {
		return h, p
	}
	return strings.TrimSuffix(strings.TrimPrefix(hostport, "["), "]"), defaultPort(scheme)
}

// parseOrigin parses an Origin value; ok is false if o is not an http(s)
// origin ("null", paths, credentials, queries).
func parseOrigin(o string) (origin, bool) {
	u, err := url.Parse(strings.TrimSpace(o))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Path != "" && u.Path != "/") {
		return origin{}, false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return origin{}, false
	}
	host, port := splitHostPort(u.Host, scheme)
	return origin{scheme: scheme, host: host, port: port}, true
}

// requestOrigin is the origin the request itself was made to.
func requestOrigin(requestHost string, https bool) origin {
	scheme := "http"
	if https {
		scheme = "https"
	}
	host, port := splitHostPort(requestHost, scheme)
	return origin{scheme: scheme, host: host, port: port}
}

// originAllowed reports whether a request to requestHost (over HTTPS if
// https) may come from o: o must be the request's own origin (scheme, host
// and effective port), or be listed in allowed. On an HTTPS request the
// origin must be https in either case.
func originAllowed(o, requestHost string, https bool, allowed []string) bool {
	po, ok := parseOrigin(o)
	if !ok {
		return false // also "null"
	}
	if https && po.scheme != "https" {
		return false
	}
	if po == requestOrigin(requestHost, https) {
		return true
	}
	return originListed(po, allowed)
}

func originListed(po origin, allowed []string) bool {
	for _, a := range allowed {
		if pa, ok := parseOrigin(a); ok && pa == po {
			return true
		}
	}
	return false
}

// authenticate resolves the request's credentials, if any: a bearer token
// (then cookies are ignored) or the sh_session cookie. Invalid credentials
// leave the request anonymous; requireAuth rejects it where needed.
func (s *server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if r.Header.Get("Authorization") != "" {
			if token, ok := bearerToken(r); ok && s.deps.Tokens != nil {
				info, err := s.tokenAuth(ctx, token)
				if err != nil {
					internalError(w, r, err)
					return
				}
				if info != nil {
					ctx = context.WithValue(ctx, ctxAuth, info)
				}
			}
			next.ServeHTTP(w, r.WithContext(ctx))
			return
		}
		if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
			lifetime := s.sessionLifetime(ctx)
			sess, u, touched, err := s.deps.Identity.ValidateSession(ctx, c.Value, lifetime)
			switch {
			case errors.Is(err, identity.ErrSessionInvalid):
				clearSessionCookie(w, r)
			case err != nil:
				internalError(w, r, err)
				return
			default:
				mfa, err := s.deps.Identity.MFAStatus(ctx, u.ID)
				if err != nil {
					internalError(w, r, err)
					return
				}
				if touched {
					setSessionCookie(w, r, c.Value, lifetime)
				}
				ctx = context.WithValue(ctx, ctxAuth, &authInfo{
					actor: userActor(u), user: u, session: &sess, token: c.Value, mfa: mfa})
			}
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// tokenAuth resolves a bearer token; nil for invalid tokens and tokens of
// disabled users, an error if the token could not be checked.
func (s *server) tokenAuth(ctx context.Context, token string) (*authInfo, error) {
	a, err := s.deps.Tokens.AuthenticateToken(ctx, token)
	if errors.Is(err, identity.ErrTokenInvalid) {
		return nil, nil // invalid token: anonymous
	}
	if err != nil {
		return nil, err
	}
	u, err := s.deps.Identity.GetUser(ctx, a.UserID)
	if errors.Is(err, identity.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if u.Disabled {
		return nil, nil
	}
	return &authInfo{actor: a, user: u}, nil
}

func userActor(u identity.User) policy.Actor {
	return policy.Actor{Kind: policy.ActorUser, UserID: u.ID,
		Subject: policy.Subject{UserID: u.ID, RoleIDs: u.RoleIDs, IsAdmin: u.IsAdmin, Disabled: u.Disabled}}
}

// requireAuth rejects anonymous requests with 401.
func requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if authFrom(r.Context()) == nil {
			writeError(w, http.StatusUnauthorized, CodeUnauthenticated, "authentication required")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requireSession admits only signed-in users (cookie session): personal
// credentials and clients are not managed with API tokens.
func requireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a := authFrom(r.Context()); a == nil || a.session == nil {
			writeError(w, http.StatusForbidden, CodeForbidden, "a signed-in session is required")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// rejectTokens refuses requests authenticated with an API token (signing
// in and out is for people).
func rejectTokens(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a := authFrom(r.Context()); a != nil && a.actor.Kind == policy.ActorToken {
			writeError(w, http.StatusForbidden, CodeForbidden, "not available to API tokens")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// apiPath is the request path below /api/v1, as the API router matches it.
func apiPath(r *http.Request) string {
	if rctx := chi.RouteContext(r.Context()); rctx != nil && rctx.RoutePath != "" {
		return rctx.RoutePath
	}
	p := r.URL.RawPath
	if p == "" {
		p = r.URL.Path
	}
	return strings.TrimPrefix(p, "/api/v1")
}

// Paths a session may use before passing its second factor.
var mfaPendingPaths = map[string]bool{"/auth/state": true, "/auth/mfa": true, "/auth/logout": true}

// mfaGate holds back sessions that lack two-factor authentication, for
// every path (also ones added later), before routing:
//   - the user has TOTP but the session has not passed it: only
//     /auth/state, /auth/mfa and /auth/logout (totp_required);
//   - the user must use 2FA (admin, or a role with require_2fa) but has
//     not set it up: only /auth/*, /me/totp/* and GET /me
//     (totp_enrollment_required).
//
// Anonymous requests and API tokens pass unchanged.
func mfaGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a := authFrom(r.Context())
		if a == nil {
			next.ServeHTTP(w, r)
			return
		}
		p := apiPath(r)
		switch {
		case a.mfaPending():
			if !mfaPendingPaths[p] {
				writeError(w, http.StatusForbidden, CodeTOTPRequired, "two-factor authentication required")
				return
			}
		case a.enrollmentRequired():
			allowed := strings.HasPrefix(p, "/auth/") || strings.HasPrefix(p, "/me/totp/") ||
				(p == "/me" && (r.Method == http.MethodGet || r.Method == http.MethodHead))
			if !allowed {
				writeError(w, http.StatusForbidden, CodeTOTPEnrollment, "two-factor authentication must be set up first")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// requireAdmin admits signed-in administrators only, never API tokens.
func requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a := authFrom(r.Context())
		if a == nil {
			writeError(w, http.StatusUnauthorized, CodeUnauthenticated, "authentication required")
			return
		}
		if a.actor.Kind != policy.ActorUser || !a.user.IsAdmin {
			writeError(w, http.StatusForbidden, CodeForbidden, "administrators only")
			return
		}
		next.ServeHTTP(w, r)
	})
}
