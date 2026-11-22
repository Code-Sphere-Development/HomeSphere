package apps

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"
)

// Paths below smarthomePrefix belong to the core and are never proxied.
const (
	smarthomePrefix = "/__smarthome"
	enterPath       = smarthomePrefix + "/enter"
	logoutPath      = smarthomePrefix + "/logout"

	platformCookiePrefix = "sh_"
	platformSession      = "sh_session"
	// conflictSession is passed to Redeem when several platform session
	// cookies arrive. A cookie value cannot contain NUL, so it never
	// matches a real session token and the redemption fails.
	conflictSession = "\x00conflict"
	// missingSession is passed to Redeem in port mode when no platform
	// session cookie arrives: there the platform cookie always reaches the
	// app port, so its absence means a foreign browser.
	missingSession = "\x00missing"
)

// ProxyOptions tunes an app handler. Zero durations take the defaults:
// dial 10 s, response header 60 s, WebSocket recheck 30 s.
type ProxyOptions struct {
	DialTimeout   time.Duration
	HeaderTimeout time.Duration
	WSRecheck     time.Duration
	// Audit, when set, records security events such as
	// "auth.cookie_conflict".
	Audit func(action string, r *http.Request)
	// IsHTTPS reports whether the browser reached the app origin over
	// HTTPS, e.g. via a trusted TLS-terminating proxy. nil means r.TLS != nil.
	IsHTTPS func(r *http.Request) bool
}

func (o ProxyOptions) withDefaults() ProxyOptions {
	if o.DialTimeout <= 0 {
		o.DialTimeout = 10 * time.Second
	}
	if o.HeaderTimeout <= 0 {
		o.HeaderTimeout = 60 * time.Second
	}
	if o.WSRecheck <= 0 {
		o.WSRecheck = 30 * time.Second
	}
	if o.IsHTTPS == nil {
		o.IsHTTPS = func(r *http.Request) bool { return r.TLS != nil }
	}
	return o
}

// appHandler serves one app origin: the /__smarthome/ sign-in routes and
// the reverse proxy to the app's upstream.
type appHandler struct {
	app            App
	auth           *Auth
	platformOrigin func(*http.Request) string
	opts           ProxyOptions
	cookieName     string
	upstream       *url.URL // nil when UpstreamURL does not parse
	transport      *http.Transport
	proxy          *httputil.ReverseProxy
}

// reqInfo carries what the response rewriting needs from the inbound
// request; the outbound request's context derives from the inbound one.
type reqInfo struct{ platform, self string }

type reqInfoKey struct{}

// NewAppHandler builds the handler for one app origin. Requests need the
// app session cookie sh_app_<id> (set by /__smarthome/enter); everything
// else is redirected to the app's page on the platform. Proxied requests
// never carry platform cookies, and responses can neither set them nor
// stop the platform from framing the app. platformOrigin returns the
// platform origin (scheme://host[:port]) for a request.
func NewAppHandler(app App, auth *Auth, platformOrigin func(r *http.Request) string, opts ProxyOptions) http.Handler {
	h := &appHandler{
		app:            app,
		auth:           auth,
		platformOrigin: platformOrigin,
		opts:           opts.withDefaults(),
		cookieName:     "sh_app_" + app.ID,
	}
	up, err := parseHTTPURL(app.UpstreamURL)
	if err != nil {
		slog.Error("apps: invalid upstream URL, app answers 502", "app", app.ID, "err", err)
		return h
	}
	h.upstream = up
	h.transport = newTransport(app, h.opts)
	h.proxy = &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(up) // also sets Host to the upstream host
			pr.SetXForwarded()
			if h.https(pr.In) {
				pr.Out.Header.Set("X-Forwarded-Proto", "https")
			}
			stripPlatformCookies(pr.Out.Header)
			info, _ := pr.In.Context().Value(reqInfoKey{}).(reqInfo)
			rewriteOriginToUpstream(pr.Out.Header, info.self, up.Scheme+"://"+up.Host)
		},
		Transport:      h.transport,
		ModifyResponse: h.modifyResponse,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if !errors.Is(err, context.Canceled) {
				slog.Warn("apps: upstream unreachable", "app", app.ID, "err", err)
			}
			info, _ := r.Context().Value(reqInfoKey{}).(reqInfo)
			writeUnreachable(w, r, info.platform)
		},
		ErrorLog: slog.NewLogLogger(slog.Default().Handler(), slog.LevelWarn),
	}
	return h
}

// newTransport builds the app's own transport: bounded connection setup
// and response header wait, no proxy from the environment, and
// certificate checks skipped only when the app opts in.
func newTransport(app App, opts ProxyOptions) *http.Transport {
	return &http.Transport{
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: opts.DialTimeout, KeepAlive: 30 * time.Second}).DialContext,
		TLSClientConfig:       &tls.Config{InsecureSkipVerify: app.TLSSkipVerify}, //nolint:gosec // per-app opt-in for self-signed certificates
		TLSHandshakeTimeout:   opts.DialTimeout,
		ResponseHeaderTimeout: opts.HeaderTimeout,
		ExpectContinueTimeout: time.Second,
		MaxIdleConns:          32,
		IdleConnTimeout:       90 * time.Second,
	}
}

// CloseIdleConnections closes the handler's idle upstream connections;
// call it when the handler is replaced or no longer served.
func (h *appHandler) CloseIdleConnections() {
	if h.transport != nil {
		h.transport.CloseIdleConnections()
	}
}

func (h *appHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if hasSmarthomeSegment(r) {
		switch path.Clean(r.URL.Path) {
		case enterPath:
			h.enter(w, r)
		case logoutPath:
			h.logout(w, r)
		default:
			http.NotFound(w, r)
		}
		return
	}
	if !h.sameOriginOK(r) {
		http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
		return
	}

	cookies := r.CookiesNamed(h.cookieName)
	switch {
	case len(cookies) == 0:
		h.toPlatform(w, r, r.URL.RequestURI())
		return
	case len(cookies) > 1:
		// A second cookie of that name can only be planted (cookies are
		// not isolated by port, subdomains can set parent cookies): sign
		// out rather than guess which one is ours.
		h.clearCookie(w, r)
		if h.opts.Audit != nil {
			h.opts.Audit("auth.cookie_conflict", r)
		}
		h.toPlatform(w, r, r.URL.RequestURI())
		return
	}
	token := cookies[0].Value
	// Check deletes the app session on any failure, so a client hanging up
	// mid-check must not cancel it.
	if !h.auth.Check(context.WithoutCancel(r.Context()), h.app.ID, token) {
		h.clearCookie(w, r)
		h.toPlatform(w, r, r.URL.RequestURI())
		return
	}

	info := reqInfo{platform: h.platformOrigin(r), self: h.origin(r)}
	if h.proxy == nil {
		writeUnreachable(w, r, info.platform)
		return
	}
	r = r.WithContext(context.WithValue(r.Context(), reqInfoKey{}, info))
	if r.Header.Get("Upgrade") != "" {
		h.serveUpgrade(w, r, token)
		return
	}
	h.proxy.ServeHTTP(w, r)
}

// enter redeems a ticket, sets the app session cookie and redirects to the
// local path next. Only GET redeems: HEAD (link previews, prefetchers)
// must not use up the ticket.
func (h *appHandler) enter(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	next := SafeNext(q.Get("next"))
	presented := ""
	switch sc := r.CookiesNamed(platformSession); {
	case len(sc) == 1:
		presented = sc[0].Value
	case len(sc) > 1:
		presented = conflictSession
	case h.app.Port != 0:
		presented = missingSession
	}
	sess, ok := h.auth.Redeem(h.app.ID, q.Get("ticket"), presented)
	if !ok {
		// An error page instead of a redirect: a ticket that cannot be
		// redeemed must not bounce between platform and app forever.
		writeInvalidLink(w, r, h.platformOrigin(r), h.platformOrigin(r)+"/apps/"+url.PathEscape(h.app.Slug))
		return
	}
	for _, old := range r.CookiesNamed(h.cookieName) {
		h.auth.Revoke(old.Value)
	}
	http.SetCookie(w, &http.Cookie{
		Name: h.cookieName, Value: sess, Path: "/",
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: h.https(r),
	})
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Location", next)
	w.WriteHeader(http.StatusSeeOther)
}

// logout ends the app session and returns to the platform.
func (h *appHandler) logout(w http.ResponseWriter, r *http.Request) {
	for _, c := range r.CookiesNamed(h.cookieName) {
		h.auth.Revoke(c.Value)
	}
	h.clearCookie(w, r)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Location", h.platformOrigin(r)+"/")
	w.WriteHeader(http.StatusSeeOther)
}

// toPlatform redirects to the app's page on the platform, which fetches a
// fresh ticket and comes back to next.
func (h *appHandler) toPlatform(w http.ResponseWriter, r *http.Request, next string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Location", h.platformOrigin(r)+"/apps/"+url.PathEscape(h.app.Slug)+"?next="+url.QueryEscape(next))
	w.WriteHeader(http.StatusSeeOther)
}

func (h *appHandler) clearCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name: h.cookieName, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: h.https(r),
	})
}

// SafeNext returns next if it is a local path: starting with "/" but not
// with "//" or "/\", and free of control characters (browsers drop tabs
// and newlines, which would turn "/\t/x" into "//x"). Otherwise "/".
func SafeNext(next string) string {
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.HasPrefix(next, `/\`) {
		return "/"
	}
	for i := 0; i < len(next); i++ {
		if next[i] < 0x20 || next[i] == 0x7f {
			return "/"
		}
	}
	return next
}

// https reports whether the browser reached this origin over HTTPS.
func (h *appHandler) https(r *http.Request) bool { return h.opts.IsHTTPS(r) }

// origin is the origin the browser used for this request.
func (h *appHandler) origin(r *http.Request) string {
	if h.https(r) {
		return "https://" + r.Host
	}
	return "http://" + r.Host
}

// sameOriginOK guards against cross-site request forgery from other app
// origins and the platform, which are same-site with this one, so the Lax
// app cookie travels along. Unsafe methods and upgrades (WebSocket) that
// carry an Origin must come from this very origin, and those a browser
// marks with Sec-Fetch-Site must be same-origin (or user-initiated, "none").
// Requests without either header (non-browser clients) pass.
func (h *appHandler) sameOriginOK(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		if r.Header.Get("Upgrade") == "" {
			return true
		}
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		return false
	}
	origins := r.Header.Values("Origin")
	if len(origins) == 0 {
		return true
	}
	return len(origins) == 1 && strings.EqualFold(origins[0], h.origin(r))
}

// hasSmarthomeSegment reports whether the cleaned or the raw path contains
// a "__smarthome" segment. Such requests belong to the core and are never
// proxied, however the path is spelled ("//__smarthome/x", "/./__smarthome").
func hasSmarthomeSegment(r *http.Request) bool {
	for _, p := range []string{path.Clean(r.URL.Path), r.URL.EscapedPath()} {
		for _, seg := range strings.Split(p, "/") {
			if seg == smarthomePrefix[1:] {
				return true
			}
		}
	}
	return false
}

// rewriteOriginToUpstream makes same-origin requests look same-origin to
// the upstream too: Host is the upstream host, so apps that compare Origin
// with Host (e.g. Uptime Kuma's WebSocket check) would otherwise refuse.
// An Origin equal to self and a Referer under self get the upstream origin
// instead. It runs only after sameOriginOK, so a foreign Origin never
// becomes the upstream's own. Missing headers stay missing.
func rewriteOriginToUpstream(h http.Header, self, upstream string) {
	if self == "" {
		return
	}
	if o := h.Values("Origin"); len(o) == 1 && strings.EqualFold(o[0], self) {
		h.Set("Origin", upstream)
	}
	if ref := h.Get("Referer"); len(ref) >= len(self) && strings.EqualFold(ref[:len(self)], self) {
		if rest := ref[len(self):]; rest == "" || rest[0] == '/' || rest[0] == '?' || rest[0] == '#' {
			h.Set("Referer", upstream+rest)
		}
	}
}

// stripPlatformCookies rebuilds the Cookie header without any cookie whose
// name starts with "sh_", including nameless ones ("=sh_x=1", "sh_x")
// whose text starts with it. The other cookies keep their text; the header
// is dropped when none remain.
func stripPlatformCookies(h http.Header) {
	var kept []string
	for _, line := range h.Values("Cookie") {
		for _, part := range strings.Split(line, ";") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			name, _, _ := strings.Cut(strings.TrimLeft(part, "= \t"), "=")
			if strings.HasPrefix(strings.TrimSpace(name), platformCookiePrefix) {
				continue
			}
			kept = append(kept, part)
		}
	}
	if len(kept) == 0 {
		h.Del("Cookie")
		return
	}
	h.Set("Cookie", strings.Join(kept, "; "))
}

// droppedSetCookie reports whether a Set-Cookie value must not reach the
// browser: its name starts with "sh_", or it has no name at all. Browsers
// send a nameless cookie back as its bare value, so "=sh_session=x" would
// arrive as "sh_session=x".
func droppedSetCookie(v string) bool {
	pair, _, _ := strings.Cut(v, ";")
	name, _, hasEq := strings.Cut(pair, "=")
	name = strings.TrimSpace(name)
	return !hasEq || name == "" || strings.HasPrefix(name, platformCookiePrefix)
}

// modifyResponse rewrites the final upstream response. 1xx informational
// responses (e.g. 103 Early Hints) are forwarded by ReverseProxy without
// passing through here; that is acceptable because browsers ignore
// Set-Cookie and framing headers on them.
func (h *appHandler) modifyResponse(resp *http.Response) error {
	info, _ := resp.Request.Context().Value(reqInfoKey{}).(reqInfo)
	hdr := resp.Header

	if sc := hdr.Values("Set-Cookie"); len(sc) > 0 {
		var kept []string
		for _, v := range sc {
			if !droppedSetCookie(v) {
				kept = append(kept, v)
			}
		}
		hdr.Del("Set-Cookie")
		for _, v := range kept {
			hdr.Add("Set-Cookie", v)
		}
	}

	hdr.Del("X-Frame-Options")
	// HSTS would pin the whole platform host to HTTPS, Clear-Site-Data
	// would wipe the platform's cookies: neither is the app's to decide.
	hdr.Del("Strict-Transport-Security")
	hdr.Del("Clear-Site-Data")
	ancestor := frameAncestor(info.platform)
	if csp := hdr.Values("Content-Security-Policy"); len(csp) > 0 {
		hdr.Del("Content-Security-Policy")
		for _, v := range csp {
			hdr.Add("Content-Security-Policy", withFrameAncestors(v, ancestor))
		}
	} else {
		hdr.Set("Content-Security-Policy", "frame-ancestors "+ancestor)
	}

	if loc := hdr.Get("Location"); loc != "" {
		hdr.Set("Location", rewriteLocation(loc, h.upstream, info.self))
	}
	return nil
}

// frameAncestor is the frame-ancestors source for the platform origin;
// an empty or malformed origin allows no framing at all.
func frameAncestor(platform string) string {
	if platform == "" || strings.ContainsAny(platform, " \t\r\n;,'") {
		return "'none'"
	}
	return platform
}

// withFrameAncestors replaces (or adds) the frame-ancestors directive in
// every policy of a CSP header value. Policies are separated by ",",
// directives by ";".
func withFrameAncestors(value, ancestor string) string {
	policies := strings.Split(value, ",")
	for i, p := range policies {
		var dirs []string
		for _, d := range strings.Split(p, ";") {
			fields := strings.Fields(d)
			if len(fields) == 0 || strings.EqualFold(fields[0], "frame-ancestors") {
				continue
			}
			dirs = append(dirs, strings.TrimSpace(d))
		}
		policies[i] = strings.Join(append(dirs, "frame-ancestors "+ancestor), "; ")
	}
	return strings.Join(policies, ", ")
}

// rewriteLocation points an absolute (or scheme-relative) Location at the
// upstream origin to self instead, without the upstream path prefix.
// Other values stay as they are.
func rewriteLocation(loc string, up *url.URL, self string) string {
	u, err := url.Parse(loc)
	if err != nil || u.Host == "" || self == "" {
		return loc
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme == "" {
		scheme = up.Scheme
	}
	if scheme != up.Scheme || canonicalHost(scheme, u.Host) != canonicalHost(up.Scheme, up.Host) {
		return loc
	}
	p := u.EscapedPath()
	if prefix := strings.TrimSuffix(up.EscapedPath(), "/"); prefix != "" {
		if p == prefix {
			p = "/"
		} else if strings.HasPrefix(p, prefix+"/") {
			p = p[len(prefix):]
		}
	}
	if p == "" {
		p = "/"
	}
	out := self + p
	if u.RawQuery != "" || u.ForceQuery {
		out += "?" + u.RawQuery
	}
	if u.Fragment != "" {
		out += "#" + u.EscapedFragment()
	}
	return out
}

// canonicalHost lowercases host and drops the scheme's default port.
func canonicalHost(scheme, host string) string {
	host = strings.ToLower(host)
	if (scheme == "http" && strings.HasSuffix(host, ":80")) || (scheme == "https" && strings.HasSuffix(host, ":443")) {
		host = host[:strings.LastIndexByte(host, ':')]
	}
	return host
}

// serveUpgrade proxies a protocol upgrade (WebSocket) and closes the
// client connection once the app session fails a recheck. The watcher
// ends with the request.
func (h *appHandler) serveUpgrade(w http.ResponseWriter, r *http.Request, token string) {
	hw := &hijackWatch{ResponseWriter: w, hijacked: make(chan struct{})}
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		select {
		case <-hw.hijacked:
		case <-done:
			return // upgrade refused or failed: nothing to watch
		}
		ctx := context.WithoutCancel(r.Context())
		t := time.NewTicker(h.opts.WSRecheck)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				if !h.auth.Check(ctx, h.app.ID, token) {
					hw.closeConn()
					return
				}
			}
		}
	}()
	h.proxy.ServeHTTP(hw, r)
	close(done)
	wg.Wait()
}

// hijackWatch remembers the connection ReverseProxy hijacks for an
// upgrade so it can be closed from outside.
type hijackWatch struct {
	http.ResponseWriter
	hijacked chan struct{}

	mu   sync.Mutex
	conn net.Conn
}

func (w *hijackWatch) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	c, brw, err := http.NewResponseController(w.ResponseWriter).Hijack()
	if err != nil {
		return nil, nil, err
	}
	w.mu.Lock()
	w.conn = c
	w.mu.Unlock()
	close(w.hijacked)
	return c, brw, nil
}

// Unwrap lets http.ResponseController reach Flush and deadlines.
func (w *hijackWatch) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *hijackWatch) closeConn() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.conn != nil {
		_ = w.conn.Close()
	}
}
