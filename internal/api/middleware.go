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

// authInfo is the authenticated party of a request. session and token are
// set for cookie sessions only.
type authInfo struct {
	actor   policy.Actor
	user    identity.User
	session *identity.Session
	token   string // the sh_session cookie value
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
// left are whatever the client claimed).
func realIP(s *settings.Service) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ri := requestInfo{https: r.TLS != nil}
			peer, ok := parseRemoteAddr(r.RemoteAddr)
			if !ok {
				ri.clientIP = r.RemoteAddr
			} else {
				ri.clientIP = peer.String()
				if trusted := trustedProxies(r.Context(), s); inPrefixes(trusted, peer) {
					ri.clientIP = forwardedClient(r, trusted, peer).String()
					if proto := lastToken(r.Header.Values("X-Forwarded-Proto")); strings.EqualFold(proto, "https") {
						ri.https = true
					}
				}
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxRequestInfo, ri)))
		})
	}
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

const baseCSP = "default-src 'self'; img-src 'self' data: blob:; style-src 'self' 'unsafe-inline'; " +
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
			if !originAllowed(origin, r.Host, stringList(r.Context(), s, SettingAllowedOrigins)) {
				writeError(w, http.StatusForbidden, CodeForbidden, "origin not allowed")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// normalizeOrigin splits an origin into its lower-case scheme and host
// (with the port unless it is the scheme's default); ok is false if o is
// not an http(s) origin ("null", paths, credentials).
func normalizeOrigin(o string) (scheme, host string, ok bool) {
	u, err := url.Parse(strings.TrimSpace(o))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Path != "" && u.Path != "/") {
		return "", "", false
	}
	scheme = strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", "", false
	}
	return scheme, stripDefaultPort(scheme, strings.ToLower(u.Host)), true
}

func stripDefaultPort(scheme, host string) string {
	h, port, err := net.SplitHostPort(host)
	if err != nil {
		return host
	}
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		if strings.Contains(h, ":") {
			return "[" + h + "]"
		}
		return h
	}
	return host
}

func originAllowed(origin, requestHost string, allowed []string) bool {
	scheme, host, ok := normalizeOrigin(origin)
	if !ok {
		return false // also "null"
	}
	if host == stripDefaultPort(scheme, strings.ToLower(requestHost)) {
		return true
	}
	for _, a := range allowed {
		if as, ah, ok := normalizeOrigin(a); ok && as == scheme && ah == host {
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
				if touched {
					setSessionCookie(w, r, c.Value, lifetime)
				}
				ctx = context.WithValue(ctx, ctxAuth, &authInfo{
					actor: userActor(u), user: u, session: &sess, token: c.Value})
			}
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// tokenAuth resolves a bearer token; nil for invalid tokens and tokens of
// disabled users.
func (s *server) tokenAuth(ctx context.Context, token string) (*authInfo, error) {
	a, err := s.deps.Tokens.AuthenticateToken(ctx, token)
	if err != nil {
		return nil, nil // invalid token: anonymous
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

// requireAdmin admits signed-in administrators only. Tokens are not
// admitted here; their scopes are decided in Task 13.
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
