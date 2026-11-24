// Command plugin-hue connects directly to a Philips Hue bridge (CLIP v2)
// and mirrors its lights, plugs, sensors, buttons and room scenes (see
// plugins/hue/plugin.yaml). State changes arrive over the bridge's
// eventstream; the bridge certificate is pinned to the bridge ID.
package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

type handler struct {
	mu      sync.Mutex
	out     sink
	ctx     context.Context
	b       *bridge
	cfg     config
	creds   *credentials // nil: not paired
	client  *hueClient
	stop    context.CancelFunc // of the runner
	connErr string             // why the last connection attempt failed ("certificate_mismatch" or "")
	dataDir string

	pair pairJob

	// Seams (zero values select the real ones).
	browse                  func(ctx context.Context) ([]discovered, error)
	pairTimeout, pairPeriod time.Duration
	runMin, runMax, runIdle time.Duration
	offlineGrace            time.Duration
	// verifyHost checks that a relocated host presents the pinned key.
	verifyHost func(ctx context.Context, host string, c credentials) error
}

func main() { pluginsdk.Run("hue", &handler{}) }

// config is the plugin configuration (plugins/hue/schema.json).
type config struct {
	BridgeHost string `json:"bridge_host"`
}

func parseConfig(raw json.RawMessage) (config, error) {
	var c config
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &c); err != nil {
			return config{}, errors.New("configuration is not a JSON object of the expected shape")
		}
	}
	c.BridgeHost = strings.TrimSpace(c.BridgeHost)
	if c.BridgeHost != "" && !validHost(c.BridgeHost) {
		return config{}, errors.New("configuration: bridge_host must be a host name or IP address (optionally with a port)")
	}
	return c, nil
}

func (h *handler) Start(ctx context.Context, c *pluginsdk.Client, raw json.RawMessage) error {
	return h.start(ctx, c, raw)
}

// start returns at once; the connection to the bridge is made in the
// background, so the plugin is Ready even while the bridge is unreachable.
func (h *handler) start(ctx context.Context, out sink, raw json.RawMessage) error {
	h.mu.Lock()
	h.out, h.ctx = out, ctx
	if h.dataDir == "" {
		h.dataDir = os.Getenv(pluginsdk.EnvData)
	}
	h.b = newBridge(out, h, time.Now())
	h.b.grace = h.offlineGrace
	cfg, err := parseConfig(raw)
	if err != nil {
		out.Logf("error", "Hue plugin: %v", err)
	}
	h.cfg = cfg
	if h.dataDir == "" {
		out.Logf("error", "Hue plugin not started: %s is not set", pluginsdk.EnvData)
		h.mu.Unlock()
		return nil
	}
	creds, err := loadCredentials(h.dataDir)
	if err != nil {
		out.Logf("warn", "ignoring unusable %s (pair the bridge again): %v", dataFile, err)
	}
	h.mu.Unlock()
	go func() {
		<-ctx.Done()
		h.stopRunner()
	}()
	if creds != nil {
		h.useCredentials(*creds)
	}
	return nil
}

// hostFor is the address to use: the configured bridge_host wins over the
// one stored at pairing.
func (h *handler) hostFor(c credentials) string {
	if h.cfg.BridgeHost != "" {
		return h.cfg.BridgeHost
	}
	return c.Host
}

// useCredentials (re)starts the connection to the paired bridge. Devices of
// another bridge are removed.
func (h *handler) useCredentials(c credentials) {
	h.mu.Lock()
	if h.stop != nil {
		h.stop()
	}
	if h.creds != nil && h.creds.BridgeID != c.BridgeID {
		h.mu.Unlock()
		h.b.clear()
		h.mu.Lock()
	}
	h.creds = &c
	rctx, cancel := context.WithCancel(h.ctx)
	h.stop = cancel
	h.client = nil
	r := &runner{b: h.b, min: h.runMin, max: h.runMax, idle: h.runIdle,
		dial:   func() (*hueClient, error) { return h.dial(rctx, c.BridgeID) },
		failed: func(err error) { h.onConnectFailed(rctx, c.BridgeID, err) }}
	h.mu.Unlock()
	go r.run(rctx)
}

// dial returns the client for the paired bridge with the current host.
func (h *handler) dial(ctx context.Context, bridgeID string) (*hueClient, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.creds == nil || h.creds.BridgeID != bridgeID || ctx.Err() != nil {
		return nil, errors.New("no longer paired")
	}
	cl := newHueClient(credentials{BridgeID: bridgeID, Host: h.hostFor(*h.creds), AppKey: h.creds.AppKey, KeyPin: h.creds.KeyPin})
	h.client = cl
	return cl, nil
}

// onConnectFailed notes why the connection failed (a certificate that is not
// the pinned one is reported by status) and looks for the bridge by mDNS when
// it cannot be reached (DHCP may have given it another address). An
// advertised host is only adopted and stored after a TLS handshake with it
// presented the pinned key: mDNS answers come from anyone on the network. A
// configured bridge_host is never replaced.
func (h *handler) onConnectFailed(ctx context.Context, bridgeID string, err error) {
	h.mu.Lock()
	h.connErr = ""
	if errors.Is(err, errPin) {
		h.connErr = "certificate_mismatch"
	}
	configured := h.cfg.BridgeHost != ""
	var cur credentials
	if h.creds != nil {
		cur = *h.creds
	}
	h.mu.Unlock()
	var ne net.Error
	if errors.Is(err, errPin) || !errors.As(err, &ne) || configured || cur.BridgeID != bridgeID {
		return
	}
	dctx, cancel := context.WithTimeout(ctx, 2*browseTimeout)
	defer cancel()
	list, _ := h.browseFn()(dctx)
	for _, d := range list {
		if d.ID != strings.ToLower(bridgeID) || !validHost(d.Host) || d.Host == cur.Host {
			continue
		}
		if verr := h.verifyFn()(dctx, d.Host, cur); verr != nil {
			h.out.Logf("warn", "Hue bridge advertised at %s, but it does not present the pinned key: %v", d.Host, verr)
			continue
		}
		h.mu.Lock()
		if h.creds != nil && h.creds.BridgeID == bridgeID && h.creds.Host == cur.Host {
			h.creds.Host = d.Host
			if err := saveCredentials(h.dataDir, *h.creds); err != nil {
				h.out.Logf("error", "saving %s failed: %v", dataFile, err)
			}
			h.out.Logf("info", "Hue bridge %s moved to %s", bridgeID, d.Host)
		}
		h.mu.Unlock()
		return
	}
}

func (h *handler) verifyFn() func(context.Context, string, credentials) error {
	if h.verifyHost != nil {
		return h.verifyHost
	}
	return handshake
}

// handshake does a TLS handshake with host (port 443 unless given) and
// succeeds only if the certificate is the pinned one.
func handshake(ctx context.Context, host string, c credentials) error {
	addr := host
	if _, _, err := net.SplitHostPort(host); err != nil {
		addr = net.JoinHostPort(strings.Trim(host, "[]"), "443")
	}
	d := tls.Dialer{NetDialer: &net.Dialer{Timeout: 5 * time.Second}, Config: tlsConfig(c.BridgeID, c.KeyPin, nil)}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	return conn.Close()
}

func (h *handler) browseFn() func(context.Context) ([]discovered, error) {
	if h.browse != nil {
		return h.browse
	}
	return browseHue
}

func (h *handler) stopRunner() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stop != nil {
		h.stop()
		h.stop = nil
	}
}

// Put implements putter with the current bridge client.
func (h *handler) Put(ctx context.Context, path string, body []byte) error {
	h.mu.Lock()
	cl := h.client
	h.mu.Unlock()
	if cl == nil {
		return pluginsdk.ErrUnavailable
	}
	return cl.Put(ctx, path, body)
}

func (h *handler) Command(ctx context.Context, extCapID, name string, args map[string]any) error {
	return h.b.command(ctx, extCapID, name, args)
}

func (h *handler) Snapshot(context.Context, string) ([]byte, string, error) {
	return nil, "", pluginsdk.Errorf("unsupported", "the Hue plugin has no snapshots")
}

// ConfigChanged applies bridge_host: the connection is rebuilt.
func (h *handler) ConfigChanged(_ context.Context, raw json.RawMessage) error {
	cfg, err := parseConfig(raw)
	if err != nil {
		return err
	}
	h.mu.Lock()
	changed := h.cfg != cfg
	h.cfg = cfg
	creds := h.creds
	h.mu.Unlock()
	if changed && creds != nil {
		h.useCredentials(*creds)
	}
	return nil
}
