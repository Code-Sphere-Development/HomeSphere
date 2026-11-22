package apps

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// closeTimeout bounds the graceful end of an app port's requests in Close.
const closeTimeout = 5 * time.Second

// Manager gives every app its own origin in the running core: one HTTP
// listener per port-mode app (on the main address's IP) and a handler per
// hostname app for the main listener's host routing.
type Manager struct {
	// MainPort is the port of the platform's main listener; it completes
	// the platform origin derived from a request (see PlatformOrigin).
	MainPort int
	// Middleware, if set, wraps the handler of every app port (the
	// platform's real-IP middleware, so IsHTTPS can trust a proxy's
	// X-Forwarded-Proto). Hostname apps are wrapped by the main
	// listener. Set it before Start.
	Middleware func(http.Handler) http.Handler
	// Listen opens an app port (tests hand out listeners they hold); nil
	// means net.Listen. Set it before Start.
	Listen func(network, addr string) (net.Listener, error)

	st         *Store
	auth       *Auth
	listenHost string
	opts       ProxyOptions

	mu      sync.Mutex // serializes Start, Reload and Close
	closed  bool
	servers map[string]*portServer // by app ID

	snap atomic.Pointer[routes]
}

// portServer is the listener of one port-mode app.
type portServer struct {
	key    handlerKey
	ln     net.Listener
	srv    *http.Server
	route  *appRoute
	cancel context.CancelFunc // ends upgraded (WebSocket) connections
}

// stop ends the port right away: listener, connections, WebSockets and
// idle upstream connections. The listener is closed explicitly as well,
// in case Serve has not taken it over yet.
func (ps *portServer) stop() {
	ps.cancel()
	_ = ps.srv.Close()
	_ = ps.ln.Close()
	ps.route.closeIdle()
}

// appRoute is an app handler with a way to drop its idle upstream
// connections once it is replaced or no longer served.
type appRoute struct {
	http.Handler
	closeIdle func()
}

// handlerKey is what an app handler is built from: a change reopens the
// app's listener, other changes (name, icon, order) leave it alone.
type handlerKey struct {
	id, slug, upstream, hostname string
	skipVerify                   bool
	port                         int
}

func keyOf(a App) handlerKey {
	return handlerKey{id: a.ID, slug: a.Slug, upstream: a.UpstreamURL, hostname: a.Hostname,
		skipVerify: a.TLSSkipVerify, port: a.Port}
}

// routes is what request handling reads, replaced as a whole on Reload.
type routes struct {
	hosts     map[string]*appRoute  // hostname apps by lower-case name
	hostKeys  map[string]handlerKey // what each of hosts was built from
	hostnames []string              // sorted
	ports     []int                 // ports of all port-mode apps, sorted
	busy      map[string]bool       // app IDs whose port could not be bound
}

// NewManager creates a Manager for the apps in st. listenHost is the host
// or IP of the main listen address ("" for all interfaces); the app ports
// are opened on it. Nothing listens until Start.
func NewManager(st *Store, auth *Auth, listenHost string, opts ProxyOptions) *Manager {
	m := &Manager{st: st, auth: auth, listenHost: listenHost, opts: opts.withDefaults(),
		servers: map[string]*portServer{}}
	m.snap.Store(&routes{})
	return m
}

func (m *Manager) snapshot() *routes { return m.snap.Load() }

// Start opens the listeners of all port-mode apps. A port that cannot be
// bound is logged and reported by PortBusy, not an error.
func (m *Manager) Start(ctx context.Context) error { return m.Reload(ctx) }

// Reload brings the listeners and host routes in line with the stored
// apps: it opens ports of new apps, closes those of deleted apps and
// reopens those whose address, port or upstream changed. Ports that could
// not be bound before are tried again. It is safe for concurrent use; after
// Close it does nothing.
func (m *Manager) Reload(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil
	}
	list, err := m.st.List(ctx)
	if err != nil {
		return err
	}
	prev := m.snapshot()
	next := &routes{hosts: map[string]*appRoute{}, hostKeys: map[string]handlerKey{}, busy: map[string]bool{}}
	want := map[string]App{}
	var portApps []App
	for _, a := range list {
		switch {
		case a.Port != 0:
			want[a.ID] = a
			portApps = append(portApps, a)
			next.ports = append(next.ports, a.Port)
		case a.Hostname != "":
			h := strings.ToLower(a.Hostname)
			// An unchanged app keeps its handler (and its transport's
			// idle connections).
			if prev.hostKeys[h] == keyOf(a) {
				next.hosts[h] = prev.hosts[h]
			} else {
				next.hosts[h] = m.handler(a)
			}
			next.hostKeys[h] = keyOf(a)
			next.hostnames = append(next.hostnames, h)
		}
	}
	slices.Sort(next.ports)
	slices.Sort(next.hostnames)
	slices.SortFunc(portApps, func(a, b App) int { return a.Port - b.Port })
	for h, route := range prev.hosts {
		if next.hosts[h] != route {
			route.closeIdle() // replaced or deleted
		}
	}

	// Close first, so a port handed from one app to another is free again.
	for id, ps := range m.servers {
		if a, ok := want[id]; !ok || keyOf(a) != ps.key {
			ps.stop()
			delete(m.servers, id)
		}
	}
	for _, a := range portApps {
		if _, open := m.servers[a.ID]; open {
			continue
		}
		ps, err := m.listen(a)
		if err != nil {
			slog.Warn("apps: app port not opened", "app", a.ID, "port", a.Port, "err", err)
			next.busy[a.ID] = true
			continue
		}
		m.servers[a.ID] = ps
	}
	m.snap.Store(next)
	return nil
}

// listen opens the port of app a and serves its handler there.
func (m *Manager) listen(a App) (*portServer, error) {
	listen := m.Listen
	if listen == nil {
		listen = net.Listen
	}
	ln, err := listen("tcp", net.JoinHostPort(m.listenHost, strconv.Itoa(a.Port)))
	if err != nil {
		return nil, err
	}
	route := m.handler(a)
	var h http.Handler = route
	if m.Middleware != nil {
		h = m.Middleware(h)
	}
	base, cancel := context.WithCancel(context.Background())
	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		// No ReadTimeout or WriteTimeout: bodies are streamed without a
		// limit and WebSockets stay open.
		BaseContext: func(net.Listener) context.Context { return base },
		ErrorLog:    slog.NewLogLogger(slog.Default().Handler(), slog.LevelWarn),
	}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("apps: app port failed", "app", a.ID, "port", a.Port, "err", err)
		}
	}()
	return &portServer{key: keyOf(a), ln: ln, srv: srv, route: route, cancel: cancel}, nil
}

type (
	platformKey struct{}
	auditAppKey struct{}
)

// AuditAppID returns the ID of the app a request passed to
// ProxyOptions.Audit was made to, when it came through a Manager.
func AuditAppID(r *http.Request) string {
	id, _ := r.Context().Value(auditAppKey{}).(string)
	return id
}

// handler is the app handler of a with the platform origin computed once
// per request; without a usable platform origin (invalid Host, hostname app
// without apps.platform_url) the request is refused with 400 rather than
// redirected somewhere the client chose.
func (m *Manager) handler(a App) *appRoute {
	opts := m.opts
	if audit := opts.Audit; audit != nil {
		opts.Audit = func(action string, r *http.Request) {
			audit(action, r.WithContext(context.WithValue(r.Context(), auditAppKey{}, a.ID)))
		}
	}
	inner := NewAppHandler(a, m.auth, func(r *http.Request) string {
		p, _ := r.Context().Value(platformKey{}).(string)
		return p
	}, opts).(*appHandler)
	return &appRoute{closeIdle: inner.CloseIdleConnections, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := m.platformOriginFor(a, r)
		if p == "" {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}
		inner.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), platformKey{}, p)))
	})}
}

// PortBusy reports whether the app's port could not be bound at the last
// Start or Reload.
func (m *Manager) PortBusy(appID string) bool { return m.snapshot().busy[appID] }

// AnyPortBusy reports whether any app port could not be bound at the last
// Start or Reload (a Reload tries those ports again).
func (m *Manager) AnyPortBusy() bool { return len(m.snapshot().busy) > 0 }

// HostHandler returns the handler of the hostname app reached as host (a
// Host header value: compared case-insensitively, without port and
// trailing dot).
func (m *Manager) HostHandler(host string) (http.Handler, bool) {
	name, ok := requestHostname(host)
	if !ok {
		return nil, false
	}
	h, ok := m.snapshot().hosts[name]
	if !ok {
		return nil, false
	}
	return h, true
}

// Close shuts all app ports down (waiting at most closeTimeout for running
// requests), ends their WebSockets and drops the idle upstream connections
// of all apps. Reload does nothing afterwards.
func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	var wg sync.WaitGroup
	for id, ps := range m.servers {
		delete(m.servers, id)
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(context.Background(), closeTimeout)
			defer cancel()
			if err := ps.srv.Shutdown(ctx); err != nil {
				_ = ps.srv.Close()
			}
			// Shutdown does not track upgraded connections: ending the
			// base context closes their upstream side, and with it them.
			ps.stop()
		})
	}
	wg.Wait()
	for _, route := range m.snapshot().hosts {
		route.closeIdle()
	}
}
