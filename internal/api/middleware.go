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
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/apps"
	"smarthome/internal/dashboards"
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

// RequestIsHTTPS reports whether the client reached us over HTTPS: directly,
// or according to X-Forwarded-Proto of a trusted proxy. It needs RealIP in
// front of the handler (as NewServer installs it); without, only a direct
// TLS connection counts.
func RequestIsHTTPS(r *http.Request) bool { return requestIsHTTPS(r) }

// RealIP is the middleware that determines the client address and scheme
// from settings.trusted_proxies (see realIP), for handlers served outside
// NewServer such as the app ports.
func RealIP(s *settings.Service, insecure func(clientIP string)) func(http.Handler) http.Handler {
	return realIP(s, insecure)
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

// pluginAssetPrefix is where plugin UI files are served (Task 14).
const pluginAssetPrefix = "/api/v1/plugins/"

const baseCSP = "default-src 'self'; img-src 'self' data: blob:; style-src 'self' 'unsafe-inline'; connect-src 'self'; " +
	"object-src 'none'; base-uri 'self'; form-action 'self'"

// noFraming ends the CSP of every response outside /sandbox/ (with
// X-Frame-Options: DENY): a sandbox frame may navigate itself to any
// platform address, and the browser then sends the session cookie (the
// parent page is same-site). Such a document must not render in the
// frame. Scripts and images are not affected (frame-ancestors applies to
// documents only).
const noFraming = "frame-ancestors 'none'"

// scriptAssetCSP is set on foreign script files outside /sandbox/.
const scriptAssetCSP = baseCSP + "; " + noFraming

// sandboxFallbackCSP is the CSP of a response under /sandbox/ whose
// handler sets none (errors): inert, in an opaque origin.
const sandboxFallbackCSP = "sandbox; default-src 'none'; frame-ancestors 'self'"

// isSandboxPath reports whether r is a request under /sandbox/, by the
// decoded and the escaped path alike (chi routes by the escaped one): a
// path only one of them puts under /sandbox/ gets the platform's headers.
func isSandboxPath(r *http.Request) bool {
	return strings.HasPrefix(r.URL.Path, sandboxPrefix) && strings.HasPrefix(r.URL.EscapedPath(), sandboxPrefix)
}

// securityHeaders sets the security headers of every response. Core
// responses must not be framed (noFraming); core pages may frame
// themselves and the app origins apps reports for the request (frame-src);
// apps may be nil. Responses under /sandbox/ are the exception: the
// platform frames them, they carry Access-Control-Allow-Origin: null (the
// frame's origin is opaque) and no referrer (the token is in the path);
// their handlers set the frame CSP.
func securityHeaders(apps AppsRouter) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			h.Set("X-Content-Type-Options", "nosniff")
			if isSandboxPath(r) {
				h.Set("Referrer-Policy", "no-referrer")
				h.Set("Access-Control-Allow-Origin", "null")
				h.Set("Content-Security-Policy", sandboxFallbackCSP)
			} else {
				h.Set("Referrer-Policy", "same-origin")
				h.Set("Content-Security-Policy", baseCSP+"; "+frameSrc(apps, r)+"; "+noFraming)
				h.Set("X-Frame-Options", "DENY")
			}
			next.ServeHTTP(w, r)
		})
	}
}

// frameSrc is the frame-src directive of a core page: 'self' and the app
// origins. An origin that is not a plain scheme://host[:port] is skipped,
// so nothing can inject CSP syntax.
func frameSrc(apps AppsRouter, r *http.Request) string {
	var b strings.Builder
	b.WriteString("frame-src 'self'")
	if apps == nil {
		return b.String()
	}
	for _, o := range apps.FrameOrigins(r) {
		if _, ok := parseOrigin(o); !ok || strings.ContainsAny(o, " \t\r\n;,'\"") {
			continue
		}
		b.WriteString(" ")
		b.WriteString(o)
	}
	return b.String()
}

// hostRouter sends requests whose Host names a hostname app to that app's
// handler, before any core middleware but realIP (which runs in front):
// the proxy sets its own framing and Origin rules. Everything else goes
// to next, the platform; an app hostname never reaches the platform and
// the platform host never reaches an app.
func hostRouter(apps AppsRouter, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h, ok := apps.HostHandler(r.Host); ok {
			h.ServeHTTP(w, r)
			return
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
		if len(r.CookiesNamed(sessionCookie)) > 1 {
			// A second session cookie can only be planted (cookies are not
			// isolated by port, subdomains can set parent cookies, e.g. by
			// an app): sign out rather than guess which one is ours, so an
			// app can at worst sign the viewer out, never into another
			// account.
			s.clearConflictingSessionCookies(w, r)
			if s.conflicts.due(rateKey(ClientIP(ctx)), s.limiter.now()) {
				s.record(ctx, securityEntry(anonymousActor(""), "auth.cookie_conflict", "session", "", "",
					map[string]any{"ip": ClientIP(ctx)}, "signed_out"))
			}
			next.ServeHTTP(w, r)
			return
		}
		if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
			info, touched, lifetime, err := cookieSession(ctx, s.deps.Identity, s.deps.Settings, c.Value)
			switch {
			case err != nil:
				internalError(w, r, err)
				return
			case info == nil:
				clearSessionCookie(w, r)
			default:
				if touched {
					setSessionCookie(w, r, c.Value, lifetime)
				}
				ctx = context.WithValue(ctx, ctxAuth, info)
				// Template audiences (the Aufgaben dashboard) admit people
				// signed in, not API tokens.
				ctx = dashboards.WithSessionViewer(ctx)
			}
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// Bounds of the Set-Cookie headers of a cookie conflict: every path prefix
// up to maxConflictPaths host-only, Domain= variants only for the first
// maxConflictDomainPaths of them.
const (
	maxConflictPaths       = 16
	maxConflictDomainPaths = 4
)

// conflictAuditEvery is how often a client's cookie conflicts are audited
// at most (a planted cookie conflicts on every request).
const conflictAuditEvery = time.Minute

// conflictAudits remembers when each client's cookie conflict was last
// audited.
type conflictAudits struct {
	mu   sync.Mutex
	last map[string]time.Time
}

// due reports whether a conflict of client key at now is to be audited,
// and if so remembers it. Entries older than conflictAuditEvery are
// swept when the map grows large.
func (c *conflictAudits) due(key string, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.last == nil {
		c.last = map[string]time.Time{}
	}
	if t, ok := c.last[key]; ok && now.Sub(t) < conflictAuditEvery {
		return false
	}
	if len(c.last) >= rateLimiterMaxEntries {
		for k, t := range c.last {
			if now.Sub(t) >= conflictAuditEvery {
				delete(c.last, k)
			}
		}
		if len(c.last) >= rateLimiterMaxEntries {
			return false // flooded: the rows written so far tell the story
		}
	}
	c.last[key] = now
	return true
}

// clearConflictingSessionCookies expires sh_session in every variant the
// browser may have sent it in: a cookie reaches a request only if its path
// is a prefix of the request path, so every path prefix ("/", "/api",
// "/api/", "/api/v1", …) is expired host-only and, if apps.platform_url
// names a host, the shortest prefixes also with Domain= each dotted suffix
// of that host (a cookie a sibling subdomain set for a parent domain).
// Expiring only Path=/ would leave a planted Path=/api duplicate in place:
// every later sign-in would conflict with it again.
func (s *server) clearConflictingSessionCookies(w http.ResponseWriter, r *http.Request) {
	domains := append([]string{""}, s.platformCookieDomains(r.Context())...)
	paths := cookiePathPrefixes(r.URL.EscapedPath())
	for _, d := range domains {
		for i, p := range paths {
			if d != "" && i >= maxConflictDomainPaths {
				break
			}
			http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: p, Domain: d, MaxAge: -1,
				HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: requestIsHTTPS(r)})
		}
	}
}

// cookiePathPrefixes returns "/" and every prefix of p ending before or
// at a "/" (both "/a" and "/a/"), and p itself; at most maxConflictPaths.
// Prefixes with bytes a cookie path cannot hold end the list.
func cookiePathPrefixes(p string) []string {
	out := []string{"/"}
	seen := map[string]bool{"/": true}
	add := func(v string) bool {
		for i := 0; i < len(v); i++ {
			if v[i] < 0x20 || v[i] >= 0x7f || v[i] == ';' {
				return false
			}
		}
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
		return len(out) < maxConflictPaths
	}
	if !strings.HasPrefix(p, "/") {
		return out
	}
	for i := 1; i < len(p); i++ {
		if p[i] == '/' && (!add(p[:i]) || !add(p[:i+1])) {
			return out
		}
	}
	add(p)
	return out
}

// platformCookieDomains returns the host of apps.platform_url (without a
// trailing dot) and every parent domain that still has a dot, for Domain=
// cookies; none for an IP address, a single-label host or when the setting
// is not set.
func (s *server) platformCookieDomains(ctx context.Context) []string {
	raw, err := s.deps.Settings.GetString(ctx, apps.SettingPlatformURL)
	if err != nil || raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if !strings.Contains(host, ".") {
		return nil
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return nil
	}
	var out []string
	for d := host; strings.Contains(d, "."); {
		out = append(out, d)
		_, d, _ = strings.Cut(d, ".")
	}
	return out
}

// cookieSession resolves a session cookie value as authenticate does:
// info is nil (without error) for an invalid or expired session or a
// disabled user; an error means the session could not be checked. Like
// every validation it extends the session (touched: the cookie should be
// renewed for lifetime).
func cookieSession(ctx context.Context, ids *identity.Service, st *settings.Service, token string) (info *authInfo, touched bool, lifetime time.Duration, err error) {
	lifetime = sessionLifetimeOf(ctx, st)
	sess, u, touched, err := ids.ValidateSession(ctx, token, lifetime)
	if errors.Is(err, identity.ErrSessionInvalid) {
		return nil, false, lifetime, nil
	}
	if err != nil {
		return nil, false, lifetime, err
	}
	mfa, err := ids.MFAStatus(ctx, u.ID)
	if err != nil {
		return nil, false, lifetime, err
	}
	return &authInfo{actor: userActor(u), user: u, session: &sess, token: token, mfa: mfa}, touched, lifetime, nil
}

// AppSessions resolves platform session tokens for the apps proxy
// (apps.SessionChecker) with the same checks as authenticate.
type AppSessions struct {
	ids *identity.Service
	st  *settings.Service
}

// NewAppSessions creates the session checker of the apps proxy.
func NewAppSessions(ids *identity.Service, st *settings.Service) *AppSessions {
	return &AppSessions{ids: ids, st: st}
}

// Subject returns the subject of a session token. false for an invalid or
// expired session, a disabled user, a session mfaGate would hold back
// (second factor pending or to be set up first) and when the session could
// not be checked (fail closed).
func (a *AppSessions) Subject(ctx context.Context, sessionToken string) (policy.Subject, bool) {
	info, _, _, err := cookieSession(ctx, a.ids, a.st, sessionToken)
	if err != nil {
		slog.Error("api: app session check failed", "err", err)
		return policy.Subject{}, false
	}
	if info == nil || info.mfaPending() || info.enrollmentRequired() {
		return policy.Subject{}, false
	}
	return info.actor.Subject, true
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

// isAdmin reports whether the request may act as an administrator, for
// read decisions without a method check: a signed-in administrator, or an
// API token with the explicit Admin right whose user is currently an
// enabled administrator (the user's state is read per request, so
// withdrawing the role or disabling the user takes effect at once).
func (a *authInfo) isAdmin() bool {
	if a == nil || a.user.Disabled || !a.user.IsAdmin {
		return false
	}
	switch a.actor.Kind {
	case policy.ActorUser:
		return true
	case policy.ActorToken:
		return a.actor.Scope != nil && a.actor.Scope.Admin
	}
	return false
}

// readOnlyToken reports whether the request uses a read-only API token.
func (a *authInfo) readOnlyToken() bool {
	return a != nil && a.actor.Kind == policy.ActorToken && a.actor.Scope != nil && a.actor.Scope.ReadOnly
}

// canAdminister is isAdmin for decisions that let the request change
// something outside requireAdmin (plugin actions, OAuth): a read-only
// token never passes.
func (a *authInfo) canAdminister() bool { return a.isAdmin() && !a.readOnlyToken() }

// requireAdmin admits signed-in administrators and API tokens with the
// Admin right (see isAdmin). A read-only token passes for GET and HEAD
// only. Personal and token management stay behind requireSession.
func requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a := authFrom(r.Context())
		if a == nil {
			writeError(w, http.StatusUnauthorized, CodeUnauthenticated, "authentication required")
			return
		}
		if !a.isAdmin() {
			writeError(w, http.StatusForbidden, CodeForbidden, "administrators only")
			return
		}
		if a.readOnlyToken() &&
			r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeError(w, http.StatusForbidden, CodeForbidden, "this API token is read-only")
			return
		}
		next.ServeHTTP(w, r)
	})
}
