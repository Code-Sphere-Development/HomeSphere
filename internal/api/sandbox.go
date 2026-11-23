package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/apps"
	"smarthome/internal/devices"
	"smarthome/internal/identity"
	"smarthome/internal/plugins"
	"smarthome/internal/policy"
	"smarthome/internal/settings"
	"smarthome/internal/web"
)

// The sandbox frame (spec 10): foreign UI code (market plugin pages and
// widgets, every widget package) runs in <iframe sandbox="allow-scripts">
// with an opaque origin. The frame sends no cookie, so its document and
// files are fetched under a capability path /sandbox/<token>/…; the token
// stands for one session, user, kind and origin (and for widgets a set of
// capabilities) and opens nothing else.

// Kinds of sandbox tokens.
const (
	SandboxPage   = "page"
	SandboxWidget = "widget"
)

// Origin prefixes of sandbox tokens: "plugin:<id>" and "package:<id>".
const (
	sandboxOriginPlugin  = "plugin"
	sandboxOriginPackage = "package"
)

const (
	// sandboxPrefix is where the frame and its files are served.
	sandboxPrefix = "/sandbox/"
	// sandboxTokenTTL is how long a token lives at most (it ends earlier
	// with its session).
	sandboxTokenTTL = 12 * time.Hour
	// sandboxTokenBytes is the entropy of a token.
	sandboxTokenBytes = 32
	// maxSandboxTokensPerSession bounds the tokens of one session (every
	// widget tile asks for one): the oldest is dropped beyond it.
	maxSandboxTokensPerSession = 256
	// maxSandboxCaps bounds the capabilities bound into one token.
	maxSandboxCaps = 64
)

// errSandboxToken: the token is unknown, expired or its session has ended.
var errSandboxToken = errors.New("api: sandbox token invalid")

// TokenSpec is what a sandbox token stands for.
type TokenSpec struct {
	// SessionID is the session's identity.Session.IDHash.
	SessionID string
	UserID    string
	Kind      string // SandboxPage or SandboxWidget
	Origin    string // "plugin:<id>" or "package:<id>"
	// CapIDs are the capabilities a widget is bound to (its snapshots are
	// reachable under the token); none for pages.
	CapIDs []string
	// sessionToken is the session cookie value, to re-check the session on
	// every use; only in memory.
	sessionToken string
}

// originParts splits Origin into its kind and ID.
func (t TokenSpec) originParts() (kind, id string) {
	kind, id, _ = strings.Cut(t.Origin, ":")
	return kind, id
}

type sandboxEntry struct {
	spec            TokenSpec
	issued, expires time.Time
}

// SandboxTokens holds the sandbox tokens, in memory and by SHA-256 only.
type SandboxTokens struct {
	mu     sync.Mutex
	now    func() time.Time
	byHash map[string]*sandboxEntry
	// check resolves a session cookie value as authenticate does (nil
	// info: the session is no longer valid).
	check func(ctx context.Context, sessionToken string) (*authInfo, error)
}

// NewSandboxTokens creates an empty token store on clock (nil: time.Now).
func NewSandboxTokens(clock func() time.Time) *SandboxTokens {
	if clock == nil {
		clock = time.Now
	}
	return &SandboxTokens{now: clock, byHash: map[string]*sandboxEntry{}}
}

func hashSandboxToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Issue creates a token for spec, valid for sandboxTokenTTL at most.
// Expired tokens are swept on the way; a session holding
// maxSandboxTokensPerSession loses its oldest.
func (t *SandboxTokens) Issue(spec TokenSpec) string {
	raw := make([]byte, sandboxTokenBytes)
	_, _ = rand.Read(raw) // never fails (crypto/rand)
	token := base64.RawURLEncoding.EncodeToString(raw)
	spec.CapIDs = slices.Clone(spec.CapIDs)
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	var oldest string
	n := 0
	for k, e := range t.byHash {
		switch {
		case !now.Before(e.expires):
			delete(t.byHash, k)
		case e.spec.SessionID == spec.SessionID:
			n++
			if oldest == "" || e.issued.Before(t.byHash[oldest].issued) {
				oldest = k
			}
		}
	}
	if n >= maxSandboxTokensPerSession {
		delete(t.byHash, oldest)
	}
	t.byHash[hashSandboxToken(token)] = &sandboxEntry{spec: spec, issued: now, expires: now.Add(sandboxTokenTTL)}
	return token
}

// lookup returns the spec of an unexpired token, without checking its
// session.
func (t *SandboxTokens) lookup(token string) (TokenSpec, bool) {
	h := hashSandboxToken(token)
	t.mu.Lock()
	defer t.mu.Unlock()
	e, ok := t.byHash[h]
	if !ok {
		return TokenSpec{}, false
	}
	if !t.now().Before(e.expires) {
		delete(t.byHash, h)
		return TokenSpec{}, false
	}
	return e.spec, true
}

// Resolve returns the spec of token and the authentication of its user,
// checked now: the session must still be valid (not signed out, expired,
// deleted or of a disabled user) and belong to the token's user. Else the
// error is errSandboxToken (the session's tokens are dropped); any other
// error means the session could not be checked.
func (t *SandboxTokens) Resolve(ctx context.Context, token string) (TokenSpec, *authInfo, error) {
	spec, ok := t.lookup(token)
	if !ok || t.check == nil {
		return TokenSpec{}, nil, errSandboxToken
	}
	info, err := t.check(ctx, spec.sessionToken)
	if err != nil {
		return TokenSpec{}, nil, err
	}
	if info == nil || info.session == nil || info.session.IDHash != spec.SessionID || info.user.ID != spec.UserID {
		t.DropSession(spec.SessionID)
		return TokenSpec{}, nil, errSandboxToken
	}
	if info.mfaPending() || info.enrollmentRequired() {
		return TokenSpec{}, nil, errSandboxToken
	}
	return spec, info, nil
}

// DropSession drops the tokens of a session (sign-out, session ended).
func (t *SandboxTokens) DropSession(sessionID string) {
	t.drop(func(s TokenSpec) bool { return s.SessionID == sessionID })
}

// DropUserSessions drops the tokens of all sessions of a user except
// keepSessionID ("" keeps none), as identity.DeleteOtherSessions ends them.
func (t *SandboxTokens) DropUserSessions(userID, keepSessionID string) {
	t.drop(func(s TokenSpec) bool { return s.UserID == userID && s.SessionID != keepSessionID })
}

func (t *SandboxTokens) drop(match func(TokenSpec) bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for k, e := range t.byHash {
		if match(e.spec) {
			delete(t.byHash, k)
		}
	}
}

// count is the number of tokens held (tests).
func (t *SandboxTokens) count() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.byHash)
}

// Handlers: issuing tokens.

type sandboxTokenRequest struct {
	Kind          string   `json:"kind"`
	Origin        string   `json:"origin"`
	Page          string   `json:"page"`
	WidgetType    string   `json:"widget_type"`
	CapabilityIDs []string `json:"capability_ids"`
}

// createSandboxToken issues a token for the request's session. The caller
// needs the same rights as for the files without the frame: a plugin page
// (or, without page, any page of the plugin) the user may see; a widget
// listed in GET /widgets (of an enabled plugin, or an installed package)
// and every bound capability visible (Level ≥ View). Everything the user
// may not see is a 404, like an unknown origin.
func (s *server) createSandboxToken(w http.ResponseWriter, r *http.Request) {
	var req sandboxTokenRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	kind, id, _ := strings.Cut(req.Origin, ":")
	switch {
	case req.Kind != SandboxPage && req.Kind != SandboxWidget:
		invalidInput(w, `kind must be "page" or "widget"`)
		return
	case id == "" || (kind != sandboxOriginPlugin && kind != sandboxOriginPackage):
		invalidInput(w, `origin must be "plugin:<id>" or "package:<id>"`)
		return
	case req.Kind == SandboxPage && (kind != sandboxOriginPlugin || req.WidgetType != "" || len(req.CapabilityIDs) > 0):
		invalidInput(w, "a page token is for a plugin page and binds no widget or capabilities")
		return
	case req.Kind == SandboxWidget && req.Page != "":
		invalidInput(w, "a widget token names no page")
		return
	case len(req.CapabilityIDs) > maxSandboxCaps:
		invalidInput(w, "too many capabilities")
		return
	}
	var ok bool
	var err error
	switch {
	case req.Kind == SandboxPage:
		ok, err = s.mayOpenPage(r, id, req.Page)
	case kind == sandboxOriginPlugin:
		ok = s.pluginWidgetListed(r.Context(), id, req.WidgetType)
	default:
		ok, err = s.packageWidgetListed(r.Context(), id, req.WidgetType)
	}
	if err == nil && ok {
		ok, err = s.capabilitiesVisible(r.Context(), req.CapabilityIDs)
	}
	if err != nil {
		internalError(w, r, err)
		return
	}
	if !ok {
		notFound(w, r)
		return
	}
	a := authFrom(r.Context())
	caps := slices.Compact(slices.Sorted(slices.Values(req.CapabilityIDs)))
	token := s.sandbox.Issue(TokenSpec{SessionID: a.session.IDHash, UserID: a.user.ID, Kind: req.Kind,
		Origin: kind + ":" + id, CapIDs: caps, sessionToken: a.token})
	// expires_in lets the client schedule the refresh without trusting its
	// own clock.
	writeJSON(w, http.StatusOK, map[string]any{"token": token, "base_url": sandboxPrefix + token + "/",
		"expires_at": s.sandbox.now().Add(sandboxTokenTTL).UTC(), "expires_in": int(sandboxTokenTTL / time.Second)})
}

// mayOpenPage reports whether the request's user may see page of plugin
// id ("" any page of it), as servePluginAsset decides for page files.
func (s *server) mayOpenPage(r *http.Request, id, page string) (bool, error) {
	p, found := s.pluginStatus(r.Context(), id)
	if !found {
		return false, nil
	}
	rights, err := s.pluginRightsOf(r, id)
	if err != nil {
		return false, err
	}
	for _, pg := range p.Manifest.UI.Pages {
		if (page == "" || pg.ID == page) && rights.allows(pg.Min) {
			return true, nil
		}
	}
	return false, nil
}

// pluginWidgetListed reports whether plugin id is enabled and has widget
// type typ ("" any widget), as GET /widgets lists it for everyone.
func (s *server) pluginWidgetListed(ctx context.Context, id, typ string) bool {
	p, found := s.pluginStatus(ctx, id)
	if !found || !p.Enabled {
		return false
	}
	for _, pw := range plugins.PluginWidgets([]plugins.Manifest{p.Manifest}) {
		if typ == "" || pw.Type == typ {
			return true
		}
	}
	return false
}

// packageWidgetListed reports whether widget package id is installed (and
// of type typ, if given).
func (s *server) packageWidgetListed(ctx context.Context, id, typ string) (bool, error) {
	if s.deps.Widgets == nil {
		return false, nil
	}
	pkgs, err := s.deps.Widgets.List(ctx)
	if err != nil {
		return false, err
	}
	for _, p := range pkgs {
		if p.ID == id {
			return typ == "" || p.Type == typ, nil
		}
	}
	return false, nil
}

// capabilitiesVisible reports whether the request's actor may see every
// capability of ids.
func (s *server) capabilitiesVisible(ctx context.Context, ids []string) (bool, error) {
	actor := ActorFrom(ctx)
	for _, id := range ids {
		lv, err := s.deps.Devices.CapabilityLevel(ctx, actor, id)
		if errors.Is(err, devices.ErrNotFound) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if lv < policy.LevelView {
			return false, nil
		}
	}
	return true, nil
}

// Handlers: the frame.

type sandboxCtxKey struct{}

// sandboxRequest is a request under a resolved token.
type sandboxRequest struct {
	spec TokenSpec
	// csp is the frame CSP (spec 10.2) with the token's base address.
	csp string
}

func sandboxFrom(ctx context.Context) sandboxRequest {
	v, _ := ctx.Value(sandboxCtxKey{}).(sandboxRequest)
	return v
}

// sandboxRouter serves /sandbox/<token>/…: the frame document, the
// runtime script, the origin's files and the bound cameras' snapshots.
// Cookies play no part: the token alone decides, and the token's user's
// rights are checked anew on every request.
func (s *server) sandboxRouter() http.Handler {
	r := chi.NewRouter()
	r.NotFound(http.NotFound)
	r.MethodNotAllowed(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	})
	r.Route("/{token}", func(r chi.Router) {
		r.Use(s.sandboxAuth)
		for _, m := range []string{http.MethodGet, http.MethodHead} {
			r.Method(m, "/frame.html", http.HandlerFunc(s.sandboxFrame))
			r.Method(m, "/runtime.js", http.HandlerFunc(s.sandboxRuntimeScript))
			r.Method(m, "/assets/*", http.HandlerFunc(s.sandboxAsset))
			r.Method(m, "/snapshot/{capID}", http.HandlerFunc(s.sandboxSnapshot))
		}
	})
	return r
}

// sandboxAuth resolves the token of the path: unknown, expired and tokens
// of ended sessions are a 404. The token's user becomes the request's
// actor, so the handlers check rights as for the user's own requests.
func (s *server) sandboxAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := chi.URLParam(r, "token")
		spec, info, err := s.sandbox.Resolve(r.Context(), token)
		if errors.Is(err, errSandboxToken) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			slog.Error("api: sandbox session check failed", "err", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		// Only a token the store issued gets here: it is base64url, safe
		// in a CSP source; the origin is validated by RequestOrigin.
		origin := apps.RequestOrigin(r, requestIsHTTPS(r))
		if origin == "" {
			http.Error(w, "invalid host", http.StatusBadRequest)
			return
		}
		ctx := context.WithValue(r.Context(), ctxAuth, info)
		ctx = context.WithValue(ctx, sandboxCtxKey{}, sandboxRequest{spec: spec, csp: frameCSP(origin + sandboxPrefix + token + "/")})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// frameCSP is the CSP of the frame (spec 10.2): scripts, styles, images
// and fonts from the token's base address only, no connections, framed by
// the platform only.
func frameCSP(base string) string {
	return "sandbox allow-scripts; default-src 'none'; script-src " + base + "; style-src " + base +
		" 'unsafe-inline'; img-src " + base + " data: blob:; font-src " + base + "; connect-src 'none'; frame-ancestors 'self'"
}

// writeSandboxFile answers frame.html and runtime.js: never cached.
func writeSandboxFile(w http.ResponseWriter, r *http.Request, ctype string, body []byte) {
	h := w.Header()
	h.Set("Content-Security-Policy", sandboxFrom(r.Context()).csp)
	h.Set("Content-Type", ctype)
	h.Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}

func (s *server) sandboxFrame(w http.ResponseWriter, r *http.Request) {
	writeSandboxFile(w, r, "text/html; charset=utf-8", []byte(web.SandboxFrame))
}

// sandboxRuntimeScript serves the platform's runtime script (a 404 while
// the frontend is built without it).
func (s *server) sandboxRuntimeScript(w http.ResponseWriter, r *http.Request) {
	body, ok := s.sandboxRuntime()
	if !ok {
		http.NotFound(w, r)
		return
	}
	writeSandboxFile(w, r, "text/javascript; charset=utf-8", body)
}

// sandboxAsset serves a file of the token's origin by the rules of the
// origin's own asset endpoint (plugin: servePluginAsset with the user's
// current rights; package: serveWidgetAsset).
func (s *server) sandboxAsset(w http.ResponseWriter, r *http.Request) {
	sr := sandboxFrom(r.Context())
	file := chi.URLParam(r, "*")
	kind, id := sr.spec.originParts()
	if kind == sandboxOriginPackage {
		s.serveWidgetAsset(w, r, id, file, sr.csp)
		return
	}
	p, found := s.pluginStatus(r.Context(), id)
	if !found {
		http.NotFound(w, r)
		return
	}
	rights, err := s.pluginRightsOf(r, id)
	if err != nil {
		internalError(w, r, err)
		return
	}
	s.servePluginAsset(w, r, p, rights, file, sr.csp)
}

// sandboxSnapshot serves a still image of a camera bound into the token,
// if the user may still see it.
func (s *server) sandboxSnapshot(w http.ResponseWriter, r *http.Request) {
	capID := chi.URLParam(r, "capID")
	if !slices.Contains(sandboxFrom(r.Context()).spec.CapIDs, capID) {
		http.NotFound(w, r)
		return
	}
	s.serveSnapshot(w, r, capID)
}

// sandboxSessionCheck resolves a session cookie value for SandboxTokens.
func sandboxSessionCheck(ids *identity.Service, st *settings.Service) func(ctx context.Context, sessionToken string) (*authInfo, error) {
	return func(ctx context.Context, sessionToken string) (*authInfo, error) {
		info, _, _, err := cookieSession(ctx, ids, st, sessionToken)
		return info, err
	}
}
