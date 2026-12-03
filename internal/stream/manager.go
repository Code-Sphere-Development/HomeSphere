// Package stream serves camera live video: it runs go2rtc (a separate,
// pinned program) on the loopback interface, registers a temporary go2rtc
// stream per camera that is being watched and pipes go2rtc's MSE/MJPEG
// WebSocket to the browser (see Session.Proxy).
//
// go2rtc is started lazily with a generated configuration: its API and
// WebRTC listeners are bound to 127.0.0.1 on random ports, its API needs a
// random password (also from loopback), only the API paths the core uses
// are served (no web UI) and the RTSP server is off. HomeKit cameras need an
// SRTP receiver (see homekit.go): it only runs while one is watched. Stream source URLs,
// which may carry credentials, stay between the core and go2rtc.
//
// Rights are not checked here: the caller must check that the viewer may
// see the camera before calling Manager.Open.
package stream

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.yaml.in/yaml/v3"

	"smarthome/internal/health"
	"smarthome/internal/plugins"
)

// EnvBinary overrides where the go2rtc binary is looked for.
const EnvBinary = "SMARTHOME_GO2RTC"

// DefaultBinary is where the image installs go2rtc.
const DefaultBinary = "/usr/local/bin/go2rtc"

// Limits and intervals.
const (
	// RemoveDelay: a stream is removed from go2rtc this long after its last
	// viewer left (a viewer coming back in time reuses it).
	RemoveDelay = 30 * time.Second
	// MaxSourceURL bounds the length of a plugin's stream URL.
	MaxSourceURL = 4096
	// startTimeout bounds how long go2rtc may take to answer after start.
	startTimeout = 10 * time.Second
	// stopTimeout: go2rtc is killed if it has not ended this long after
	// SIGTERM.
	stopTimeout = 5 * time.Second
	// Backoff after an unexpected exit of go2rtc: doubled per exit in a
	// row, up to maxBackoff; reset once it ran for stableRun.
	minBackoff = time.Second
	maxBackoff = time.Minute
	stableRun  = time.Minute
	// crashWindow/crashLimit: this many unexpected exits within the window
	// are a crash loop (health problem).
	crashWindow = 10 * time.Minute
	crashLimit  = 3
	apiTimeout  = 10 * time.Second
	// HomeKitGrace: the HomeKit go2rtc (and its SRTP receiver) ends this
	// long after its last stream.
	HomeKitGrace = 60 * time.Second
	// HomeKitMinInterval: least time between two starts of the HomeKit
	// go2rtc of one address.
	HomeKitMinInterval = 30 * time.Second
)

// Errors of Open.
var (
	// ErrUnavailable: go2rtc is not installed or cannot run right now
	// (failed to start, waiting to be restarted).
	ErrUnavailable = errors.New("stream: live video unavailable")
	// ErrInvalidSource: the plugin's source cannot be used (expired, URL
	// too long).
	ErrInvalidSource = errors.New("stream: unusable stream source")
)

// Source fetches the live video source of a camera capability
// (*plugins.Host). It checks no rights.
type Source interface {
	StreamSource(ctx context.Context, capID string) (plugins.StreamSource, error)
}

// Endpoint is a running go2rtc's API on the loopback interface.
type Endpoint struct {
	// BaseURL is "http://127.0.0.1:<port>".
	BaseURL            string
	Username, Password string
}

// Config configures a Manager.
type Config struct {
	// Sources fetches stream sources from the plugins (required).
	Sources Source
	// Binary is the go2rtc executable; empty: $SMARTHOME_GO2RTC, else
	// DefaultBinary.
	Binary string
	// Endpoint, if set, is used instead of starting go2rtc (tests: a
	// go2rtc test double).
	Endpoint *Endpoint
	// Now and AfterFunc are the clock of source expiry and of the delayed
	// removal of streams; nil: real time.
	Now       func() time.Time
	AfterFunc func(d time.Duration, f func()) (stop func() bool)
	// IdleTimeout ends a proxied connection when go2rtc sends nothing for
	// this long (0: DefaultIdleTimeout).
	IdleTimeout time.Duration
}

// Manager runs go2rtc and the temporary streams of watched cameras.
type Manager struct {
	cfg    Config
	binary string
	client *http.Client

	// startMu serializes starting go2rtc.
	startMu sync.Mutex

	mu      sync.Mutex
	proc    *process                 // nil: not running (or cfg.Endpoint)
	hk      map[netip.Addr]*process  // HomeKit go2rtc per local SRTP address
	hkLast  map[netip.Addr]time.Time // last start per address (HomeKitMinInterval)
	streams map[string]*stream       // capability ID → stream
	closed  bool
	// Crash bookkeeping (unexpected exits of go2rtc).
	exits     []time.Time
	lastErr   string
	failures  int       // unexpected exits in a row
	notBefore time.Time // no start before (backoff)
	// afterReady, if set (tests), runs between a successful start and
	// registering the process.
	afterReady func(*process)
}

// stream is one temporary go2rtc stream, shared by the viewers of a camera.
type stream struct {
	capID    string
	name     string
	ep       Endpoint
	proc     *process      // HomeKit: the go2rtc it uses (one use held); nil otherwise
	expires  time.Time     // of the plugin's source; zero: none
	creating chan struct{} // closed once created (or failed)
	refs     int
	stop     func() bool // pending removal, if any
	gone     bool        // removed (or go2rtc ended): not reusable
	// detached: replaced for new viewers (source expired) while viewers
	// still watch it; removed as soon as the last of them leaves.
	detached bool
}

// process is a running go2rtc.
type process struct {
	cmd      *exec.Cmd
	ep       Endpoint
	dir      string
	started  time.Time
	done     chan struct{}
	logW     *io.PipeWriter
	srtpIP   netip.Addr  // HomeKit: the address of its SRTP receiver; invalid: no HomeKit
	stopping bool        // guarded by Manager.mu
	users    int         // HomeKit: streams on it (Manager.mu)
	idle     func() bool // HomeKit: pending shutdown (Manager.mu)
}

// New returns a Manager; nothing runs until the first Open.
func New(cfg Config) *Manager {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.AfterFunc == nil {
		cfg.AfterFunc = func(d time.Duration, f func()) func() bool { return time.AfterFunc(d, f).Stop }
	}
	if cfg.IdleTimeout <= 0 {
		cfg.IdleTimeout = DefaultIdleTimeout
	}
	bin := cfg.Binary
	if bin == "" {
		bin = os.Getenv(EnvBinary)
	}
	if bin == "" {
		bin = DefaultBinary
	}
	// go2rtc only ever listens on loopback: never go through a proxy.
	tr := &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
		MaxIdleConns: 4, IdleConnTimeout: time.Minute}
	return &Manager{cfg: cfg, binary: bin, client: &http.Client{Transport: tr, Timeout: apiTimeout},
		streams: map[string]*stream{}, hk: map[netip.Addr]*process{}, hkLast: map[netip.Addr]time.Time{}}
}

// Open returns a session on the live video of the camera capability capID
// for viewerID (logs only). Rights must have been checked by the caller.
// Viewers of the same camera share one go2rtc stream. The session must be
// closed; the stream is removed RemoveDelay after its last session closed.
// Errors: ErrUnavailable (no go2rtc), ErrInvalidSource, and those of the
// plugin request (Source.StreamSource).
func (m *Manager) Open(ctx context.Context, capID, viewerID string) (*Session, error) {
	m.mu.Lock()
	for {
		if m.closed {
			m.mu.Unlock()
			return nil, ErrUnavailable
		}
		s := m.streams[capID]
		if s == nil {
			break
		}
		if s.creating != nil {
			ch := s.creating
			m.mu.Unlock()
			select {
			case <-ch:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			m.mu.Lock()
			continue
		}
		if !s.gone && (s.expires.IsZero() || m.cfg.Now().Before(s.expires)) {
			s.refs++
			if s.stop != nil {
				s.stop()
				s.stop = nil
			}
			m.mu.Unlock()
			slog.Debug("stream: viewer joined", "capability_id", capID, "viewer", viewerID, "viewers", s.refs)
			return &Session{m: m, s: s, viewer: viewerID}, nil
		}
		// Source expired or go2rtc restarted: the new viewer gets a fresh
		// stream; current viewers keep the old one until they leave.
		m.detachLocked(s)
		break
	}
	s := &stream{capID: capID, creating: make(chan struct{})}
	m.streams[capID] = s
	m.mu.Unlock()

	err := m.create(ctx, s)

	m.mu.Lock()
	close(s.creating)
	s.creating = nil
	if err != nil {
		s.gone = true
		if m.streams[capID] == s {
			delete(m.streams, capID)
		}
		m.mu.Unlock()
		return nil, err
	}
	s.refs = 1
	m.mu.Unlock()
	slog.Debug("stream: started", "capability_id", capID, "viewer", viewerID)
	return &Session{m: m, s: s, viewer: viewerID}, nil
}

// create starts go2rtc if needed, fetches the source and registers the
// stream with go2rtc.
func (m *Manager) create(ctx context.Context, s *stream) (rerr error) {
	ep, err := m.endpoint(ctx)
	if err != nil {
		return err
	}
	src, err := m.source(ctx, s.capID)
	if err != nil {
		return err
	}
	var hk *process
	if src.Kind == plugins.StreamHomeKit && m.cfg.Endpoint == nil { // (a test double serves everything itself)
		camera, err := homeKitCamera(src.URL)
		if err != nil {
			return err
		}
		if hk, err = m.hkProcess(ctx, camera); err != nil {
			return err
		}
		ep = hk.ep
		defer func() {
			if rerr != nil { // not registered: give the use back
				m.mu.Lock()
				m.releaseLocked(hk)
				m.mu.Unlock()
			}
		}()
	}
	name, err := randomHex(16)
	if err != nil {
		return err
	}
	s.name, s.ep, s.expires, s.proc = "cam_"+name, ep, src.ExpiresAt, hk
	q := url.Values{"name": {s.name}, "src": {go2rtcSource(src)}}
	if err := m.call(ctx, ep, http.MethodPut, q); err != nil {
		return fmt.Errorf("%w: register stream: %v", ErrUnavailable, err)
	}
	return nil
}

// source asks the plugin for the camera's source; an already expired one
// is asked for once more.
func (m *Manager) source(ctx context.Context, capID string) (plugins.StreamSource, error) {
	for attempt := 0; ; attempt++ {
		src, err := m.cfg.Sources.StreamSource(ctx, capID)
		if err != nil {
			return plugins.StreamSource{}, err
		}
		if len(src.URL) > MaxSourceURL {
			return plugins.StreamSource{}, fmt.Errorf("%w: URL longer than %d bytes", ErrInvalidSource, MaxSourceURL)
		}
		if src.ExpiresAt.IsZero() || m.cfg.Now().Before(src.ExpiresAt) {
			return src, nil
		}
		if attempt > 0 {
			return plugins.StreamSource{}, fmt.Errorf("%w: source already expired", ErrInvalidSource)
		}
	}
}

// go2rtcSource is the go2rtc source string of a plugin's source. A
// fragment is cut off: it is never sent to the camera, but go2rtc would
// read options from it.
func go2rtcSource(src plugins.StreamSource) string {
	u, _, _ := strings.Cut(src.URL, "#")
	if src.Kind == plugins.StreamWebRTCWHEP {
		return "webrtc:" + u
	}
	return u
}

// detachLocked takes s out of reuse. Without viewers it is removed now;
// otherwise it stays registered in go2rtc for its viewers and is removed
// when the last of them leaves (see release).
func (m *Manager) detachLocked(s *stream) {
	if s.refs == 0 || s.gone {
		m.removeLocked(s)
		return
	}
	s.detached = true
	if m.streams[s.capID] == s {
		delete(m.streams, s.capID)
	}
}

// release drops a viewer of s; the last one schedules its removal (a
// detached stream is removed right away: nobody can reuse it).
func (m *Manager) release(s *stream) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s.refs--
	if s.refs > 0 || s.gone {
		return
	}
	if s.detached {
		m.removeLocked(s)
		return
	}
	s.stop = m.cfg.AfterFunc(RemoveDelay, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if s.refs == 0 && !s.gone {
			m.removeLocked(s)
		}
	})
}

// removeLocked forgets s and deletes it in go2rtc (in the background).
func (m *Manager) removeLocked(s *stream) {
	if s.proc != nil {
		m.releaseLocked(s.proc)
		s.proc = nil
	}
	s.gone = true
	if s.stop != nil {
		s.stop()
		s.stop = nil
	}
	if m.streams[s.capID] == s {
		delete(m.streams, s.capID)
	}
	if s.name == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), apiTimeout)
		defer cancel()
		if err := m.call(ctx, s.ep, http.MethodDelete, url.Values{"src": {s.name}}); err != nil {
			slog.Debug("stream: remove from go2rtc", "err", err)
		}
	}()
}

// call sends a request to go2rtc's streams API.
func (m *Manager) call(ctx context.Context, ep Endpoint, method string, q url.Values) error {
	req, err := http.NewRequestWithContext(ctx, method, ep.BaseURL+"/api/streams?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	req.SetBasicAuth(ep.Username, ep.Password)
	resp, err := m.client.Do(req)
	if err != nil {
		// *url.Error names the request URL, whose query holds the source
		// (it may carry credentials): keep only the cause.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("go2rtc %s /api/streams: %s", method, maskSecrets(err.Error()))
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("go2rtc answered %s", resp.Status)
	}
	return nil
}

// endpoint returns the API of the running go2rtc, starting it if needed.
// This is the go2rtc of all streams that are not HomeKit cameras; it never
// has the HomeKit modules (see hkProcess).
func (m *Manager) endpoint(ctx context.Context) (Endpoint, error) {
	if m.cfg.Endpoint != nil {
		return *m.cfg.Endpoint, nil
	}
	m.startMu.Lock()
	defer m.startMu.Unlock()
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return Endpoint{}, ErrUnavailable
	}
	if m.proc != nil {
		ep := m.proc.ep
		m.mu.Unlock()
		return ep, nil
	}
	m.mu.Unlock()
	if err := m.runnable(); err != nil {
		return Endpoint{}, err
	}
	p, err := m.startRegistered(ctx, netip.Addr{})
	if err != nil {
		return Endpoint{}, err
	}
	return p.ep, nil
}

// startRegistered starts a go2rtc (HomeKit: with its SRTP receiver on
// srtpIP) and registers it as the plain process or the HomeKit process of
// srtpIP. startMu is held.
func (m *Manager) startRegistered(ctx context.Context, srtpIP netip.Addr) (*process, error) {
	// Started detached from the request: a viewer leaving while go2rtc
	// starts must neither abort the start nor count as a crash (awaitReady
	// bounds the start by startTimeout).
	p, err := m.start(context.WithoutCancel(ctx), srtpIP)
	if err != nil {
		m.mu.Lock()
		m.recordFailureLocked(srtpIP, err.Error())
		m.mu.Unlock()
		slog.Error("stream: go2rtc did not start", "err", maskSecrets(err.Error()))
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if m.afterReady != nil {
		m.afterReady(p)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		m.stopProcess(p)
		return nil, ErrUnavailable
	}
	// Exited between the readiness check and now: wait did not count it
	// (it was not registered yet), so it is a failed start.
	select {
	case <-p.done:
		m.recordFailureLocked(srtpIP, "go2rtc exited right after start")
		slog.Error("stream: go2rtc exited right after start")
		return nil, fmt.Errorf("%w: go2rtc exited right after start", ErrUnavailable)
	default:
	}
	if srtpIP.IsValid() {
		m.hk[srtpIP] = p
	} else {
		m.proc = p
	}
	return p, nil
}

// hkProcess returns the go2rtc that serves HomeKit cameras reached over the
// local address that routes to camera, starting it if needed; the caller
// holds one use of it (released with releaseLocked when its stream is gone).
//
// HomeKit cameras get go2rtc processes of their own, one per local address
// (go2rtc has a single SRTP receiver and it must not listen on all
// interfaces). So other streams are never touched when HomeKit starts or
// ends, and the receiver exists only while a HomeKit stream does: the
// process is stopped HomeKitGrace after its last stream ended. A start of
// the same address needs HomeKitMinInterval since the last one.
func (m *Manager) hkProcess(ctx context.Context, camera netip.Addr) (*process, error) {
	ip, err := routeLocalAddr(camera)
	if err != nil {
		return nil, fmt.Errorf("%w: no route to the camera", ErrUnavailable)
	}
	m.startMu.Lock()
	defer m.startMu.Unlock()
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, ErrUnavailable
	}
	if p := m.hk[ip]; p != nil && !p.stopping {
		m.useLocked(p)
		m.mu.Unlock()
		return p, nil
	}
	if wait := m.hkLast[ip].Add(HomeKitMinInterval).Sub(m.cfg.Now()); wait > 0 {
		m.mu.Unlock()
		return nil, fmt.Errorf("%w: HomeKit receiver restarts in %s", ErrUnavailable, wait.Round(time.Second))
	}
	m.hkLast[ip] = m.cfg.Now()
	m.mu.Unlock()
	if m.cfg.Endpoint == nil {
		if err := m.runnable(); err != nil {
			return nil, err
		}
	}
	p, err := m.startRegistered(ctx, ip)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	m.useLocked(p)
	m.mu.Unlock()
	return p, nil
}

// useLocked counts a stream on p and cancels its pending shutdown.
func (m *Manager) useLocked(p *process) {
	p.users++
	if p.idle != nil {
		p.idle()
		p.idle = nil
	}
}

// releaseLocked drops a stream of p; without any left, p ends after
// HomeKitGrace.
func (m *Manager) releaseLocked(p *process) {
	p.users--
	if p.users > 0 || p.stopping {
		return
	}
	p.idle = m.cfg.AfterFunc(HomeKitGrace, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if p.users == 0 && !p.stopping {
			slog.Info("stream: HomeKit receiver stopped (no HomeKit stream)")
			m.stopProcess(p)
		}
	})
}

// recordFailureLocked counts a failed start. HomeKit processes do not hold
// back the plain one (only the per-address interval applies).
func (m *Manager) recordFailureLocked(srtpIP netip.Addr, msg string) {
	if !srtpIP.IsValid() {
		m.recordExitLocked(msg)
		return
	}
	m.exits = append(m.exits, m.cfg.Now())
	m.lastErr = maskSecrets(msg)
}

// start runs go2rtc with a generated configuration in a private temporary
// directory and waits until its API answers.
func (m *Manager) start(ctx context.Context, srtpIP netip.Addr) (*process, error) {
	dir, err := os.MkdirTemp("", "smarthome-go2rtc-")
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(dir)
		}
	}()
	apiPort, err := freePort()
	if err != nil {
		return nil, err
	}
	webrtcPort, err := freePort()
	if err != nil {
		return nil, err
	}
	var hk *homeKitConfig
	if srtpIP.IsValid() {
		if hk, err = newHomeKitConfig(srtpIP); err != nil {
			return nil, err
		}
	}
	user, err := randomHex(8)
	if err != nil {
		return nil, err
	}
	pass, err := randomHex(24)
	if err != nil {
		return nil, err
	}
	conf, err := buildConfig(apiPort, webrtcPort, user, pass, hk)
	if err != nil {
		return nil, err
	}
	// go2rtc rewrites this file when streams are added (they may carry
	// credentials): the directory is the core's alone.
	path := filepath.Join(dir, "go2rtc.yaml")
	if err := os.WriteFile(path, conf, 0o600); err != nil {
		return nil, err
	}
	cmd := exec.Command(m.binary, "-config", path)
	cmd.Dir = dir
	// Nothing of the core's environment (it may hold secrets).
	cmd.Env = []string{"HOME=" + dir, "PATH=/usr/local/bin:/usr/bin:/bin", "TZ=" + os.Getenv("TZ")}
	// Wait returns once the output is copied into the pipe; it is closed
	// then (see wait).
	logR, logW := io.Pipe()
	cmd.Stdout, cmd.Stderr = logW, logW
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &process{cmd: cmd, dir: dir, started: m.cfg.Now(), done: make(chan struct{}), logW: logW, srtpIP: srtpIP,
		ep: Endpoint{BaseURL: "http://127.0.0.1:" + strconv.Itoa(apiPort), Username: user, Password: pass}}
	go forwardLog(logR)
	go m.wait(p)
	ok = true
	err = m.awaitReady(ctx, p)
	if err == nil && hk != nil {
		err = awaitSRTPOwner(ctx, cmd.Process.Pid, hk.addr, "/proc")
	}
	if err != nil {
		m.mu.Lock()
		m.stopProcess(p)
		m.mu.Unlock()
		<-p.done
		return nil, err
	}
	slog.Info("stream: go2rtc started", "api", p.ep.BaseURL, "pid", cmd.Process.Pid)
	return p, nil
}

// awaitReady polls go2rtc's API until it answers.
func (m *Manager) awaitReady(ctx context.Context, p *process) error {
	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	t := time.NewTicker(50 * time.Millisecond)
	defer t.Stop()
	for {
		if err := m.call(ctx, p.ep, http.MethodGet, url.Values{}); err == nil {
			return nil
		}
		select {
		case <-p.done:
			return errors.New("go2rtc exited during start")
		case <-ctx.Done():
			return fmt.Errorf("go2rtc did not answer: %w", ctx.Err())
		case <-t.C:
		}
	}
}

// wait reaps go2rtc. An exit that was not asked for counts toward the
// backoff and the crash loop; its streams are gone.
func (m *Manager) wait(p *process) {
	err := p.cmd.Wait()
	_ = p.logW.Close()
	_ = os.RemoveAll(p.dir)
	close(p.done)
	m.mu.Lock()
	defer m.mu.Unlock()
	// An exit during start is counted by the start, a stop was asked for.
	hk := p.srtpIP.IsValid()
	if p.stopping || (!hk && m.proc != p) || (hk && m.hk[p.srtpIP] != p) {
		return
	}
	if hk {
		delete(m.hk, p.srtpIP)
	} else {
		m.proc = nil
	}
	for _, s := range m.streams {
		if s.creating == nil && ((hk && s.proc == p) || (!hk && s.proc == nil)) {
			m.removeLocked(s)
		}
	}
	if p.idle != nil {
		p.idle()
		p.idle = nil
	}
	msg := "exited"
	if err != nil {
		msg = err.Error()
	}
	if m.cfg.Now().Sub(p.started) >= stableRun {
		m.failures = 0
	}
	if hk {
		m.recordFailureLocked(p.srtpIP, msg)
	} else {
		m.recordExitLocked(msg)
	}
	slog.Error("stream: go2rtc exited unexpectedly", "err", maskSecrets(msg), "restart_after", m.notBefore.Sub(m.cfg.Now()).Round(time.Second))
}

// recordExitLocked counts a failed start or unexpected exit.
func (m *Manager) recordExitLocked(msg string) {
	now := m.cfg.Now()
	m.exits = append(m.exits, now)
	m.lastErr = maskSecrets(msg)
	m.failures++
	backoff := minBackoff << min(m.failures-1, 10)
	m.notBefore = now.Add(min(backoff, maxBackoff))
}

// stopProcess asks p to end (SIGTERM, then kill after stopTimeout).
func (m *Manager) stopProcess(p *process) {
	p.stopping = true
	if m.proc == p {
		m.proc = nil
	}
	if p.srtpIP.IsValid() && m.hk[p.srtpIP] == p {
		delete(m.hk, p.srtpIP)
	}
	if p.idle != nil {
		p.idle()
		p.idle = nil
	}
	_ = p.cmd.Process.Signal(os.Interrupt)
	go func() {
		select {
		case <-p.done:
		case <-time.After(stopTimeout):
			_ = p.cmd.Process.Kill()
		}
	}()
}

// Close stops go2rtc and refuses new sessions. Open sessions end when
// go2rtc is gone.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	var procs []*process
	if m.proc != nil {
		procs = append(procs, m.proc)
	}
	for _, p := range m.hk {
		procs = append(procs, p)
	}
	for _, s := range m.streams {
		if s.stop != nil {
			s.stop()
			s.stop = nil
		}
		s.gone = true
	}
	for _, p := range procs {
		m.stopProcess(p)
	}
	m.mu.Unlock()
	for _, p := range procs {
		<-p.done
	}
}

// Problems reports a crash loop of go2rtc (health.ProblemSource).
func (m *Manager) Problems(context.Context) []health.Problem {
	m.mu.Lock()
	defer m.mu.Unlock()
	cutoff := m.cfg.Now().Add(-crashWindow)
	n := 0
	var since time.Time
	for _, t := range m.exits {
		if t.After(cutoff) {
			if n == 0 {
				since = t
			}
			n++
		}
	}
	// Forget what is out of the window.
	keep := m.exits[:0]
	for _, t := range m.exits {
		if t.After(cutoff) {
			keep = append(keep, t)
		}
	}
	m.exits = keep
	if n < crashLimit {
		return nil
	}
	return []health.Problem{{Kind: health.KindStreamProxyCrashing, Severity: health.SeverityWarning, Since: since,
		Detail: map[string]any{"exits": n, "error": m.lastErr}}}
}

// go2rtcConfig is the generated go2rtc configuration (YAML).
type go2rtcConfig struct {
	App struct {
		Modules []string `yaml:"modules"`
	} `yaml:"app"`
	API struct {
		Listen     string   `yaml:"listen"`
		Username   string   `yaml:"username"`
		Password   string   `yaml:"password"`
		LocalAuth  bool     `yaml:"local_auth"`
		AllowPaths []string `yaml:"allow_paths"`
	} `yaml:"api"`
	RTSP struct {
		Listen string `yaml:"listen"`
	} `yaml:"rtsp"`
	// SRTP receives the video of HomeKit cameras (only with one): the
	// camera sends it to the controller, so it is bound to the single local
	// address that routes to the camera, never to all interfaces.
	SRTP *struct {
		Listen string `yaml:"listen"`
	} `yaml:"srtp,omitempty"`
	WebRTC struct {
		Listen     string     `yaml:"listen"`
		Candidates []string   `yaml:"candidates"`
		IceServers []struct{} `yaml:"ice_servers"`
	} `yaml:"webrtc"`
	Log map[string]string `yaml:"log"`
}

// go2rtcModules are the go2rtc modules that run: the API with its
// WebSocket, sources over HTTP(S) (MJPEG, HLS), RTSP and WebRTC (WHEP),
// and the MSE and MJPEG outputs; HomeKit cameras with the SRTP receiver they
// need are added only while one is watched (homeKitModules). Everything else
// (Home Assistant, RTMP, exec/ffmpeg, cloud services …) stays off.
var go2rtcModules = []string{"api", "ws", "http", "rtsp", "webrtc", "mp4", "mjpeg"}

var homeKitModules = []string{"homekit", "srtp"}

// buildConfig generates the go2rtc configuration: every listener on
// 127.0.0.1, the API behind a password even from loopback and limited to
// the paths the core uses, no RTSP server, no STUN servers, no CORS.
func buildConfig(apiPort, webrtcPort int, user, pass string, hk *homeKitConfig) ([]byte, error) {
	var c go2rtcConfig
	c.App.Modules = go2rtcModules
	if hk != nil {
		ap, err := netip.ParseAddrPort(hk.addr)
		if err != nil || ap.Addr().IsUnspecified() || ap.Port() == 0 {
			return nil, errors.New("stream: SRTP address must name one local interface")
		}
		c.App.Modules = append(slices.Clone(go2rtcModules), homeKitModules...)
		c.SRTP = &struct {
			Listen string `yaml:"listen"`
		}{Listen: hk.addr}
	}
	c.API.Listen = net.JoinHostPort("127.0.0.1", strconv.Itoa(apiPort))
	c.API.Username, c.API.Password, c.API.LocalAuth = user, pass, true
	c.API.AllowPaths = []string{"/api/streams", "/api/ws"}
	c.RTSP.Listen = "" // client only
	c.WebRTC.Listen = net.JoinHostPort("127.0.0.1", strconv.Itoa(webrtcPort))
	c.WebRTC.Candidates = []string{}
	c.WebRTC.IceServers = []struct{}{}
	c.Log = map[string]string{"level": "info", "format": "text", "output": "stdout", "time": ""}
	return yaml.Marshal(&c)
}

// secretInLog matches what could be a secret in a URL go2rtc logs: user
// information and query strings.
var secretInLog = regexp.MustCompile(`(://)[^/\s@]*@|\?[^\s"']*`)

// cutUserinfo matches a URL scheme at the end of a truncated line.
var cutUserinfo = regexp.MustCompile(`://[^/\s@]*$`)

// maxLogLine bounds a forwarded go2rtc log line; the rest is dropped.
const maxLogLine = 4 << 10

// maskSecrets masks user information and query strings of URLs in s.
func maskSecrets(s string) string {
	return secretInLog.ReplaceAllStringFunc(s, func(m string) string {
		if strings.HasPrefix(m, "://") {
			return "://***@"
		}
		return "?***"
	})
}

// forwardLog passes go2rtc's output to the core log, line by line
// (truncated to maxLogLine), with credentials and query strings of URLs
// masked. It reads r until EOF or an error, so go2rtc never blocks on its
// output.
func forwardLog(r io.Reader) {
	br := bufio.NewReaderSize(r, maxLogLine)
	var line []byte
	truncated := false
	emit := func() {
		if l := strings.TrimSpace(string(line)); l != "" {
			if truncated {
				// A URL cut inside its user information has no "@" left.
				l = cutUserinfo.ReplaceAllString(l, "://***") + " …"
			}
			slog.Info("go2rtc: " + maskSecrets(l))
		}
		line, truncated = line[:0], false
	}
	for {
		chunk, isPrefix, err := br.ReadLine()
		if err != nil {
			emit()
			_, _ = io.Copy(io.Discard, r)
			return
		}
		if room := maxLogLine - len(line); room > 0 {
			line = append(line, chunk[:min(len(chunk), room)]...)
			if len(chunk) > room {
				truncated = true
			}
		} else if len(chunk) > 0 {
			truncated = true
		}
		if !isPrefix {
			emit()
		}
	}
}

// freePort returns a currently free TCP port on 127.0.0.1.
func freePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
