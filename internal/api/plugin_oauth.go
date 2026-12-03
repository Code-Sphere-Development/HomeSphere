package api

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/apps"
	"smarthome/internal/audit"
	"smarthome/internal/plugins"
	"smarthome/internal/policy"
)

// OAuth for plugins. A plugin that signs a user in with an OAuth service
// (Google, Spotify, ...) needs an address the service can send the browser
// back to. The platform offers one for every plugin:
//
//	GET <origin>/api/v1/plugins/{id}/oauth/callback?code=…&state=…
//
// The plugin declares the admin action "oauth_callback" in its manifest.
// The route needs the signed-in administrator's session (the browser comes
// from the OAuth service as a top-level navigation, so the session cookie
// is sent and no Origin header is), forwards code, state, error and
// error_description unchanged to the action and then redirects the browser
// to a page of the plugin with ?oauth=ok or ?oauth=error&reason=<code>.
// The state is issued by the platform (see oauthStates) and checked before
// the plugin is called. Neither code nor state is ever logged, audited or returned.
//
// The plugin learns the address through the action "oauth_redirect_uri",
// which the platform answers itself for plugins that declare
// "oauth_callback" (see oauthRedirectURI).

const (
	// pluginOAuthCallbackAction is the action every OAuth plugin declares.
	pluginOAuthCallbackAction = "oauth_callback"
	// pluginOAuthURIAction is answered by the platform.
	pluginOAuthURIAction = "oauth_redirect_uri"

	maxOAuthCode  = 2048
	maxOAuthState = 512
	maxOAuthError = 100
	maxOAuthDesc  = 1024

	oauthCallbackTimeout = 60 * time.Second
)

var oauthErrorRe = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,100}$`)

// oauthStates are the sign-in states the platform issued: random, bound to
// the administrator's session and the plugin, valid for oauthStateTTL and
// good for one callback. The platform owns the state so a callback forged by
// another site (a top-level GET carries the SameSite=Lax session cookie)
// or replayed is turned away before the plugin sees it.
type oauthStates struct {
	mu  sync.Mutex
	m   map[string]oauthState
	seq uint64
}

type oauthState struct {
	user, session, plugin string
	expires               time.Time
	seq                   uint64 // issue order: the oldest goes first, even within the same instant
}

const (
	oauthStateTTL         = 10 * time.Minute
	maxOAuthStatesPerUser = 5
	maxOAuthStates        = 2000
)

// issue creates a state for the user's session and plugin. A user holds at
// most maxOAuthStatesPerUser states (a new one evicts that user's own oldest,
// never another user's); the store as a whole is a memory guard:
// at maxOAuthStates it refuses to issue (ok false) instead of evicting.
func (o *oauthStates) issue(user, session, plugin string, now time.Time) (state string, ok bool) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		panic(err) // the system's random source is gone
	}
	state = base64.RawURLEncoding.EncodeToString(b)
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.m == nil {
		o.m = map[string]oauthState{}
	}
	own, oldest := 0, ""
	for k, v := range o.m {
		if now.After(v.expires) {
			delete(o.m, k)
			continue
		}
		if v.user == user {
			own++
			if oldest == "" || v.seq < o.m[oldest].seq {
				oldest = k
			}
		}
	}
	if own >= maxOAuthStatesPerUser {
		delete(o.m, oldest)
	} else if len(o.m) >= maxOAuthStates {
		return "", false
	}
	o.seq++
	o.m[state] = oauthState{user: user, session: session, plugin: plugin, expires: now.Add(oauthStateTTL), seq: o.seq}
	return state, true
}

// dropSession forgets the states of a session (sign-out).
func (o *oauthStates) dropSession(session string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for k, v := range o.m {
		if v.session == session {
			delete(o.m, k)
		}
	}
}

// consume uses up a state if it is known, unexpired and was issued for this
// session and plugin. Anything else (including another session's attempt)
// leaves the store untouched, except that an expired entry is swept.
func (o *oauthStates) consume(state, session, plugin string, now time.Time) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	v, ok := o.m[state]
	if !ok {
		return false
	}
	if now.After(v.expires) {
		delete(o.m, state)
		return false
	}
	if v.session != session || v.plugin != plugin {
		return false
	}
	delete(o.m, state)
	return true
}

func (s *server) oauthNow() time.Time {
	if s.deps.Now != nil {
		return s.deps.Now()
	}
	return time.Now()
}

// oauthCallbackPath is the path of the callback of plugin id.
func oauthCallbackPath(pluginID string) string {
	return "/api/v1/plugins/" + pluginID + "/oauth/callback"
}

// oauthRedirect says which address a plugin may register at an OAuth
// service.
type oauthRedirect struct {
	// URI is the full redirect URI ("" if no address can be built).
	URI string `json:"redirect_uri"`
	// Source is "public_url" (apps.platform_url) or "request" (the address
	// this request came in under).
	Source string `json:"source"`
	// Usable: the address is acceptable to services like Google (https, or
	// localhost / 127.0.0.1 over http).
	Usable bool `json:"usable"`
	// Hint names what to fix when it is not usable: "no_public_url",
	// "insecure_http", "ip_address" or "invalid_host" (empty when usable).
	Hint string `json:"hint"`
}

// platformOAuthOrigin returns scheme://host[:port] of the platform as seen
// by the browser: the apps.platform_url setting when it is set and usable,
// otherwise the address of the request (scheme from a trusted proxy's
// X-Forwarded-Proto, see requestIsHTTPS).
func (s *server) platformOAuthOrigin(r *http.Request) (origin, source string) {
	if raw, err := s.deps.Settings.GetString(r.Context(), apps.SettingPlatformURL); err == nil {
		raw = strings.TrimSuffix(strings.TrimSpace(raw), "/")
		if raw != "" && !strings.Contains(raw, "://") {
			raw = "https://" + raw // a bare host
		}
		if u, err := url.Parse(raw); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" &&
			u.User == nil && (u.Path == "" || u.Path == "/") && u.RawQuery == "" && u.Fragment == "" {
			return u.Scheme + "://" + strings.ToLower(u.Host), "public_url"
		}
	}
	// The Host header is the client's: its address is used only if it is a
	// loopback name or listed in settings.allowed_origins, never echoed
	// unchecked into a redirect address.
	o := apps.RequestOrigin(r, requestIsHTTPS(r))
	if po, ok := parseOrigin(o); !ok || !(isLoopbackHost(po.host) || originListed(po, stringList(r.Context(), s.deps.Settings, SettingAllowedOrigins))) {
		return "", "request"
	}
	return o, "request"
}

func isLoopbackHost(h string) bool {
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	a, err := netip.ParseAddr(h)
	return err == nil && a.IsLoopback()
}

// oauthRedirectURI builds the redirect URI of plugin id for request r and
// judges it against the rules of OAuth services: https, except for the
// loopback host names, and a host name rather than an IP address.
func (s *server) oauthRedirectURI(r *http.Request, pluginID string) oauthRedirect {
	origin, source := s.platformOAuthOrigin(r)
	out := oauthRedirect{Source: source}
	u, err := url.Parse(origin)
	if origin == "" || err != nil || u.Hostname() == "" {
		out.Hint = "invalid_host"
		return out
	}
	out.URI = origin + oauthCallbackPath(pluginID)
	host := strings.ToLower(u.Hostname())
	loopback := host == "localhost" || strings.HasSuffix(host, ".localhost")
	if a, err := netip.ParseAddr(host); err == nil {
		loopback = a.IsLoopback()
		if !loopback {
			out.Hint = "ip_address"
			return out
		}
	}
	switch {
	case loopback:
		out.Usable = true
	case u.Scheme != "https":
		out.Hint = "insecure_http"
	default:
		out.Usable = true
	}
	if !out.Usable {
		return out
	}
	// A usable address built from the request alone is correct only if the
	// browser reaches the platform under it; flag that the setting is the
	// reliable way (the page shows it as a note, not as an error).
	if source == "request" {
		out.Hint = "no_public_url"
	}
	return out
}

// pluginDeclares reports whether the manifest declares the action.
func pluginDeclares(man plugins.Manifest, action string) bool {
	for _, a := range man.UI.Actions {
		if a.ID == action {
			return true
		}
	}
	return false
}

// oauthRedirectURIAction answers the platform's own action
// "oauth_redirect_uri" of a plugin that declares oauth_callback; handled
// reports whether name was it.
func (s *server) oauthRedirectURIAction(w http.ResponseWriter, r *http.Request, p plugins.PluginStatus, rights pluginRights, name string) (handled bool) {
	if name != pluginOAuthURIAction || !pluginDeclares(p.Manifest, pluginOAuthCallbackAction) {
		return false
	}
	if !rights.admin {
		writeError(w, http.StatusForbidden, CodeForbidden, "insufficient rights for this action")
		return true
	}
	a := authFrom(r.Context())
	if a == nil || a.session == nil {
		writeError(w, http.StatusForbidden, CodeForbidden, "a signed-in session is required")
		return true
	}
	info := s.oauthRedirectURI(r, p.ID)
	state, ok := s.oauthStates.issue(a.user.ID, a.session.IDHash, p.ID, s.oauthNow())
	if !ok {
		writeError(w, http.StatusServiceUnavailable, CodeUnavailable, "too many sign-ins in progress")
		return true
	}
	res := map[string]any{"redirect_uri": info.URI, "source": info.Source, "usable": info.Usable, "hint": info.Hint,
		"state": state}
	writeJSON(w, http.StatusOK, map[string]any{"result": res})
	return true
}

// oauthLanding picks the plugin page the browser lands on: the page the
// plugin named, else its first page that is not the add-device dialog's,
// else the add-device page; "" if it has no page.
func oauthLanding(man plugins.Manifest, wanted string) string {
	var first, add string
	for _, pg := range man.UI.Pages {
		if pg.ID == wanted {
			return pg.ID
		}
		if man.UI.AddDevice != nil && pg.ID == man.UI.AddDevice.Page {
			if add == "" {
				add = pg.ID
			}
			continue
		}
		if first == "" {
			first = pg.ID
		}
	}
	if first != "" {
		return first
	}
	return add
}

// oauthCallback is the redirect target of OAuth services (see above).
func (s *server) oauthCallback(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	a := authFrom(r.Context())
	if a == nil {
		// Not signed in (session expired while the user was at the OAuth
		// service): the login page. Nothing of the request is kept.
		http.Redirect(w, r, "/login", http.StatusFound)
		return
	}
	if a.actor.Kind != policy.ActorUser || !a.user.IsAdmin {
		writeError(w, http.StatusForbidden, CodeForbidden, "administrators only")
		return
	}
	id := chi.URLParam(r, "id")
	p, found := s.pluginStatus(r.Context(), id)
	if !found {
		notFound(w, r)
		return
	}
	man := p.Manifest
	if !pluginDeclares(man, pluginOAuthCallbackAction) {
		s.oauthErrorPage(w, r, http.StatusNotImplemented, "unsupported")
		return
	}
	q := r.URL.Query()
	code, state, oerr, desc := q.Get("code"), q.Get("state"), q.Get("error"), q.Get("error_description")
	switch {
	case len(code) > maxOAuthCode || len(state) > maxOAuthState || len(desc) > maxOAuthDesc ||
		len(oerr) > maxOAuthError || (oerr != "" && !oauthErrorRe.MatchString(oerr)):
		s.oauthErrorPage(w, r, http.StatusBadRequest, "invalid")
		return
	case state == "" || (code == "" && oerr == ""):
		s.oauthErrorPage(w, r, http.StatusBadRequest, "invalid")
		return
	}
	// The state must be one the platform issued to this session for this
	// plugin (and is used up now): a forged or replayed callback never
	// reaches the plugin.
	if a.session == nil || !s.oauthStates.consume(state, a.session.IDHash, id, s.oauthNow()) {
		s.oauthErrorPage(w, r, http.StatusBadRequest, "state")
		return
	}
	payload, err := json.Marshal(map[string]string{"code": code, "state": state, "error": oerr,
		"error_description": desc, "redirect_uri": s.oauthRedirectURI(r, id).URI})
	if err != nil {
		internalError(w, r, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), oauthCallbackTimeout)
	defer cancel()
	res, err := s.deps.Plugins.Action(ctx, id, pluginOAuthCallbackAction, payload)

	ok, reason, page := true, "", ""
	if err != nil {
		ok, reason = false, oauthFailureReason(err)
	} else if len(res) > 0 {
		var out struct {
			OK    *bool  `json:"ok"`
			Error string `json:"error"`
			Page  string `json:"page"`
		}
		if json.Unmarshal(res, &out) == nil {
			page = out.Page
			if out.OK != nil && !*out.OK {
				ok, reason = false, out.Error
				if !oauthErrorRe.MatchString(reason) {
					reason = "error"
				}
			}
		}
	}
	// The audit entry names the outcome only: no code, no state.
	change := map[string]any{"action": pluginOAuthCallbackAction}
	e := audit.AdminEntry(a.auditActor(), "plugin.oauth_callback", "plugin", man.ID, man.Name.In("en"), change)
	if !ok {
		e.Result = "error"
		change["error"] = reason
	}
	s.record(r.Context(), e)

	landing := oauthLanding(man, page)
	target := "/"
	if landing != "" {
		target = "/p/" + url.PathEscape(id) + "/" + url.PathEscape(landing)
	}
	v := url.Values{}
	if ok {
		v.Set("oauth", "ok")
	} else {
		v.Set("oauth", "error")
		v.Set("reason", reason)
	}
	http.Redirect(w, r, target+"?"+v.Encode(), http.StatusFound)
}

// oauthFailureReason names a failed callback action for the landing page:
// the plugin's own code (when it has the form of one), else the core's kind
// of failure.
func oauthFailureReason(err error) string {
	var pe *plugins.PluginError
	switch {
	case errors.As(err, &pe):
		if pluginCodeRe.MatchString(pe.Code) && pe.Code != "error" {
			return pe.Code
		}
		return "error"
	case errors.Is(err, plugins.ErrTimeout):
		return "timeout"
	case errors.Is(err, plugins.ErrNotFound), errors.Is(err, plugins.ErrUnknownAction):
		return "unsupported"
	}
	return "unavailable"
}

var oauthErrorTexts = map[string]map[string]string{
	"de": {
		"unsupported": "Dieses Plugin unterstützt die Anmeldung über die Plattform nicht.",
		"invalid":     "Die Antwort des Anmeldedienstes ist unvollständig oder ungültig.",
		"state":       "Die Anmeldung gehört nicht zu dieser Sitzung oder ist abgelaufen. Bitte im Plugin neu starten.",
		"title":       "Anmeldung nicht möglich",
		"back":        "Zurück zur Plattform",
	},
	"en": {
		"unsupported": "This plugin does not support signing in through the platform.",
		"invalid":     "The answer of the sign-in service is incomplete or invalid.",
		"state":       "This sign-in does not belong to this session or has expired. Please start again in the plugin.",
		"title":       "Sign-in not possible",
		"back":        "Back to the platform",
	},
}

// oauthErrorPage answers with a small page (the browser is on it, not an
// API client): a plain message in the user's language and a link back.
func (s *server) oauthErrorPage(w http.ResponseWriter, r *http.Request, status int, kind string) {
	lang := "de"
	if a := authFrom(r.Context()); a != nil && a.user.Locale == "en" {
		lang = "en"
	}
	t := oauthErrorTexts[lang]
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write([]byte("<!doctype html><html lang=\"" + lang + "\"><head><meta charset=\"utf-8\"><title>" + html.EscapeString(t["title"]) +
		"</title></head><body><h1>" + html.EscapeString(t["title"]) + "</h1><p>" + html.EscapeString(t[kind]) +
		"</p><p><a href=\"/\">" + html.EscapeString(t["back"]) + "</a></p></body></html>"))
}
