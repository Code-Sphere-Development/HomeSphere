// Package mqtt is the core's embedded MQTT broker (mochi-mqtt). Zigbee2MQTT
// and other clients talk to it; it listens on the loopback interface and,
// if enabled, on the LAN. Every connection must authenticate (accounts of
// plugins for their lifetime, external accounts managed by the admin) and
// every publish and subscription is checked against the account's ACL.
// Retained messages are persisted in SQLite.
package mqtt

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
	"time"

	mochi "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/packets"

	"smarthome/internal/health"
	"smarthome/internal/settings"
	"smarthome/internal/store"
)

// Settings keys of the broker. Changes apply when the core starts the
// broker (next core start).
const (
	SettingEnabled    = "mqtt.enabled"
	SettingLANEnabled = "mqtt.lan_enabled"
	SettingLANPort    = "mqtt.lan_port"
)

// DefaultLocalAddr is the loopback listener, DefaultLANPort the LAN port.
const (
	DefaultLocalAddr = "127.0.0.1:1883"
	DefaultLANPort   = 1883
	// EnvListen overrides the loopback listener address.
	EnvListen = "SMARTHOME_MQTT_LISTEN"
)

// retainedMaxAge keeps retained messages effectively forever (the broker's
// default would drop them after 24 hours).
const retainedMaxAge = 10 * 365 * 24 * 3600

// maxPacketSize caps an MQTT packet (fixed header included). mochi
// allocates a packet's whole remaining length before authentication, so
// without a cap one unauthenticated CONNECT header announcing 256 MiB
// costs 256 MiB. 4 MiB leaves ample room for the largest legitimate
// message: Zigbee2MQTT's retained bridge/devices is roughly 5–20 KiB per
// device with its exposes, i.e. up to ~2 MiB for 100 devices.
const maxPacketSize = 4 << 20

// maxSessionExpiry caps (seconds) how long a disconnected persistent
// session (its subscriptions and queued messages) is kept.
const maxSessionExpiry = 24 * 3600

// RegisterSettings declares the settings of the broker.
func RegisterSettings(s *settings.Service) {
	s.Register(SettingEnabled, true)
	s.Register(SettingLANEnabled, false)
	s.Register(SettingLANPort, DefaultLANPort, validPort)
}

func validPort(v any) error {
	if p, ok := v.(int); !ok || p < 1 || p > 65535 {
		return errors.New("must be a port between 1 and 65535")
	}
	return nil
}

// Options configure a Broker.
type Options struct {
	// LocalAddr is the loopback listener ("127.0.0.1:0" picks a port).
	LocalAddr string
	// LANAddr is the optional LAN listener; "" means off.
	LANAddr string
	Logger  *slog.Logger
}

// Broker is the embedded MQTT broker.
type Broker struct {
	db   *store.DB
	opts Options
	log  *slog.Logger

	mu       sync.RWMutex
	sessions map[string]*sessionAccount
	external map[string]*extAccount
	srv      *mochi.Server
	localURL string // actual address while running
	st       *settings.Service
	startErr string // why the last Start failed

	received atomic.Uint64

	// Sign-in throttling (throttle.go).
	now          func() time.Time
	verifySem    chan struct{}
	verifying    atomic.Int32
	maxVerifying atomic.Int32 // highest concurrency seen (tests)
	ipFailures   *failureLimiter
	userFailures *failureLimiter
}

// New prepares a broker on db; nothing listens until Start.
func New(db *store.DB, opts Options) (*Broker, error) {
	if db == nil {
		return nil, errors.New("mqtt: database required")
	}
	if opts.LocalAddr == "" {
		opts.LocalAddr = DefaultLocalAddr
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	b := &Broker{db: db, opts: opts, log: opts.Logger.With("component", "mqtt"),
		sessions: map[string]*sessionAccount{}, external: map[string]*extAccount{},
		now: time.Now, verifySem: make(chan struct{}, maxVerifications),
		ipFailures: newFailureLimiter(maxFailuresPerIP), userFailures: newFailureLimiter(maxFailuresPerUser)}
	return b, nil
}

// UseSettings lets Problems know whether the broker is enabled
// (SettingEnabled); without it the broker counts as enabled.
func (b *Broker) UseSettings(st *settings.Service) {
	b.mu.Lock()
	b.st = st
	b.mu.Unlock()
}

// Problems implements health.ProblemSource: the broker is enabled but not
// listening.
func (b *Broker) Problems(ctx context.Context) []health.Problem {
	b.mu.RLock()
	st, running, startErr := b.st, b.srv != nil, b.startErr
	b.mu.RUnlock()
	if running {
		return nil
	}
	if st != nil {
		if on, err := st.GetBool(ctx, SettingEnabled); err == nil && !on {
			return nil
		}
	}
	return []health.Problem{{Kind: health.KindMQTTBrokerDown, Severity: health.SeverityProblem,
		Detail: map[string]any{"error": startErr}}}
}

// Start loads the accounts and retained messages and begins listening; a
// listener that cannot bind makes Start fail (nothing keeps listening).
// The broker stops on Close or when ctx is done.
func (b *Broker) Start(ctx context.Context) (err error) {
	defer func() {
		b.mu.Lock()
		b.startErr = ""
		if err != nil {
			b.startErr = err.Error()
		}
		b.mu.Unlock()
	}()
	b.mu.Lock()
	if b.srv != nil {
		b.mu.Unlock()
		return errors.New("mqtt: already started")
	}
	b.mu.Unlock()
	if err := b.reload(ctx); err != nil {
		return fmt.Errorf("mqtt: load accounts: %w", err)
	}
	caps := mochi.NewDefaultServerCapabilities()
	caps.MaximumMessageExpiryInterval = retainedMaxAge
	caps.MaximumClients = maxClients
	caps.MaximumPacketSize = maxPacketSize
	caps.MaximumSessionExpiryInterval = maxSessionExpiry
	// The inline client lets the core publish itself (Publish), outside the
	// accounts' ACLs; it takes no connection and has no subscription.
	srv := mochi.New(&mochi.Options{Capabilities: caps, Logger: b.log, InlineClient: true})
	if err := srv.AddHook(&authHook{b: b}, nil); err != nil {
		return err
	}
	if err := srv.AddHook(&retainedHook{b: b}, nil); err != nil {
		return err
	}
	// Local and LAN listener on the same port (the defaults): the wildcard
	// listener covers the loopback address, binding both would fail.
	localAddr, lanAddr := b.opts.LocalAddr, b.opts.LANAddr
	localURL := ""
	if lanAddr != "" && coversLoopback(lanAddr, localAddr) {
		_, port, _ := net.SplitHostPort(lanAddr)
		localURL = "mqtt://" + net.JoinHostPort("127.0.0.1", port)
		localAddr = ""
	}
	if localAddr != "" {
		local := newListener("local", localAddr)
		if err := srv.AddListener(local); err != nil {
			_ = srv.Close()
			return fmt.Errorf("mqtt: listen on %s: %w", localAddr, err)
		}
		localURL = "mqtt://" + local.Address()
	}
	if lanAddr != "" {
		lan := newListener("lan", lanAddr)
		if err := srv.AddListener(lan); err != nil {
			_ = srv.Close()
			return fmt.Errorf("mqtt: listen on %s: %w", lanAddr, err)
		}
	}
	if err := srv.Serve(); err != nil {
		_ = srv.Close()
		return err
	}
	b.mu.Lock()
	b.srv = srv
	b.localURL = localURL
	b.mu.Unlock()
	b.log.Info("mqtt: broker listening", "local", localURL, "lan", b.opts.LANAddr)
	if ctx != nil {
		go func() {
			<-ctx.Done()
			_ = b.Close()
		}()
	}
	return nil
}

// coversLoopback reports whether the LAN address is a wildcard address on
// the same (non-zero) port as the local one, so that it also accepts
// connections to the local address.
func coversLoopback(lan, local string) bool {
	lh, lp, err1 := net.SplitHostPort(lan)
	_, op, err2 := net.SplitHostPort(local)
	if err1 != nil || err2 != nil || lp != op || lp == "0" {
		return false
	}
	switch lh {
	case "", "0.0.0.0", "::":
		return true
	}
	return false
}

// Close stops the broker and disconnects all clients; it is idempotent
// and the broker can be started again.
func (b *Broker) Close() error {
	b.mu.Lock()
	srv := b.srv
	b.srv = nil
	b.mu.Unlock()
	if srv == nil {
		return nil
	}
	return srv.Close()
}

// Listening reports whether the broker is running.
func (b *Broker) Listening() bool {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.srv != nil
}

// LocalURL is the URL of the loopback listener ("mqtt://127.0.0.1:1883"),
// the actual address while running.
func (b *Broker) LocalURL() string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.srv != nil {
		return b.localURL
	}
	return "mqtt://" + b.opts.LocalAddr
}

// LANAddr is the address of the LAN listener while it is running, else "".
func (b *Broker) LANAddr() string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.srv == nil || b.opts.LANAddr == "" {
		return ""
	}
	if l, ok := b.srv.Listeners.Get("lan"); ok {
		return l.Address()
	}
	return ""
}

// Connections is the number of connected clients.
func (b *Broker) Connections() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.srv == nil {
		return 0
	}
	return int(b.srv.Info.ClientsConnected)
}

// MessagesReceived is the number of messages clients published since the
// broker object was created.
func (b *Broker) MessagesReceived() uint64 { return b.received.Load() }

// server returns the running mochi server, nil if stopped.
func (b *Broker) server() *mochi.Server {
	b.mu.RLock()
	srv := b.srv
	b.mu.RUnlock()
	return srv
}

// disconnectUser closes the connections of an account and discards their
// sessions (subscriptions, queued messages). The Last Will of such a
// connection is not published: the account may no longer be allowed to.
func (b *Broker) disconnectUser(username string) {
	b.mu.RLock()
	srv := b.srv
	b.mu.RUnlock()
	if srv == nil {
		return
	}
	for _, cl := range srv.Clients.GetAll() {
		if cl.Net.Inline || string(cl.Properties.Username) != username {
			continue
		}
		atomic.StoreUint32(&cl.Properties.Will.Flag, 0)
		_ = srv.DisconnectClient(cl, packets.ErrNotAuthorized)
		wipeSession(srv, cl)
	}
}

// wipeSession removes a client's stored session.
func wipeSession(srv *mochi.Server, cl *mochi.Client) {
	srv.UnsubscribeClient(cl)
	cl.ClearInflights()
	srv.Clients.Delete(cl.ID)
}
