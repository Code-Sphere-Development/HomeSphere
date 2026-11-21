package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/mdns"
)

const (
	dataFile = "hue.json"
	// Pairing: the user presses the link button, the plugin asks until the
	// bridge hands out the key (the core waits only 10 s for an action, so
	// "pair" starts this in the background and "status" reports it).
	defaultPairTimeout  = 30 * time.Second
	defaultPairInterval = time.Second
	httpTimeout         = 10 * time.Second
	browseTimeout       = 3 * time.Second
)

// credentials are what the plugin stores in <data>/hue.json.
type credentials struct {
	BridgeID string `json:"bridge_id"` // lowercase; the bridge certificate's CN
	Host     string `json:"host"`
	AppKey   string `json:"app_key"`
	// KeyPin is the hex SHA-256 of the bridge certificate's public key
	// (SubjectPublicKeyInfo), learnt at pairing.
	KeyPin string `json:"key_pin"`
}

// loadCredentials reads the data file; (nil, nil) if there is none.
func loadCredentials(dir string) (*credentials, error) {
	raw, err := os.ReadFile(filepath.Join(dir, dataFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var c credentials
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("%s is not valid: %w", dataFile, err)
	}
	c.BridgeID = strings.ToLower(strings.TrimSpace(c.BridgeID))
	c.KeyPin = strings.ToLower(strings.TrimSpace(c.KeyPin))
	if c.BridgeID == "" || c.Host == "" || c.AppKey == "" || c.KeyPin == "" {
		return nil, fmt.Errorf("%s is incomplete", dataFile)
	}
	return &c, nil
}

// saveCredentials writes the data file (mode 0600) atomically.
func saveCredentials(dir string, c credentials) error {
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, dataFile+".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after the rename
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, dataFile))
}

func removeCredentials(dir string) error {
	if err := os.Remove(filepath.Join(dir, dataFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// --- TLS pinning ---------------------------------------------------------------

// errPin is returned when the bridge certificate is not the pinned one.
var errPin = errors.New("certificate of the bridge does not match its ID or pinned key")

// certObservation is what a connection saw of the bridge certificate.
type certObservation struct{ CN, Pin string }

// spkiPin is the pin of a certificate: the hex SHA-256 of its
// SubjectPublicKeyInfo.
func spkiPin(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return hex.EncodeToString(sum[:])
}

// tlsConfig accepts only the pinned bridge: the leaf's subject CN must equal
// the bridge ID (case-insensitively; the stored ID is lowercase) and its
// public key must match pin exactly. The bridge ID is public, so the CN alone
// proves nothing; the key pin, learnt at pairing, authenticates. The
// certificate is signed by Signify's private CA, which no trust store has,
// so the chain is not verified; InsecureSkipVerify only switches off the
// default host name verification and VerifyPeerCertificate does the pinning.
// Pairing passes empty bridgeID and pin and reads obs to learn both (trust on
// first use).
func tlsConfig(bridgeID, pin string, obs *certObservation) *tls.Config {
	// A known bridge is only ever trusted by its pinned key: without a pin
	// there is no CN-only fallback (any device can present that CN).
	pinMissing := bridgeID != "" && pin == ""
	return &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true, //nolint:gosec // replaced by VerifyPeerCertificate below
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if len(raw) == 0 {
				return errPin
			}
			cert, err := x509.ParseCertificate(raw[0])
			if err != nil {
				return fmt.Errorf("%w: %v", errPin, err)
			}
			cn, got := strings.ToLower(cert.Subject.CommonName), spkiPin(cert)
			if obs != nil {
				*obs = certObservation{cn, got}
			}
			if bridgeID != "" && cn != strings.ToLower(bridgeID) {
				return fmt.Errorf("%w (certificate CN %q, expected %q)", errPin, cn, strings.ToLower(bridgeID))
			}
			if pinMissing {
				return fmt.Errorf("%w (no pinned key for bridge %q)", errPin, strings.ToLower(bridgeID))
			}
			if pin != "" && got != strings.ToLower(pin) {
				return fmt.Errorf("%w (public key differs from the pinned key)", errPin)
			}
			return nil
		},
	}
}

func newHTTPClient(cfg *tls.Config) *http.Client {
	return &http.Client{Transport: &http.Transport{
		TLSClientConfig:       cfg,
		DialContext:           (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: httpTimeout,
		DisableKeepAlives:     true, // few, rare requests; no stale connections after a bridge restart
	}}
}

// hueClient talks to one bridge, pinned to its ID.
type hueClient struct {
	host, bridgeID, key string
	http                *http.Client
}

func newHueClient(c credentials) *hueClient {
	return &hueClient{host: c.Host, bridgeID: c.BridgeID, key: c.AppKey, http: newHTTPClient(tlsConfig(c.BridgeID, c.KeyPin, nil))}
}

func (c *hueClient) do(ctx context.Context, method, path string, body []byte, stream bool) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, "https://"+urlHost(c.host)+path, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("hue-application-key", c.key)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if stream {
		req.Header.Set("Accept", "text/event-stream")
	}
	return c.http.Do(req)
}

// maxBody bounds what is read of a bridge response.
const maxBody = 16 << 20

// apiResult is the envelope of CLIP v2 answers.
type apiResult struct {
	Errors []struct {
		Description string `json:"description"`
	} `json:"errors"`
	Data json.RawMessage `json:"data"`
}

func (r apiResult) err() error {
	if len(r.Errors) > 0 {
		return fmt.Errorf("the bridge refused: %s", r.Errors[0].Description)
	}
	return nil
}

// getResource loads GET /clip/v2<path>.
func (c *hueClient) getResource(ctx context.Context, path string) ([]map[string]any, error) {
	ctx, cancel := context.WithTimeout(ctx, httpTimeout)
	defer cancel()
	resp, err := c.do(ctx, http.MethodGet, "/clip/v2"+path, nil, false)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: HTTP %d", path, resp.StatusCode)
	}
	var r apiResult
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("GET %s: %w", path, err)
	}
	if err := r.err(); err != nil {
		return nil, err
	}
	var list []map[string]any
	if err := json.Unmarshal(r.Data, &list); err != nil {
		return nil, fmt.Errorf("GET %s: %w", path, err)
	}
	return list, nil
}

// Put implements putter.
func (c *hueClient) Put(ctx context.Context, path string, body []byte) error {
	ctx, cancel := context.WithTimeout(ctx, httpTimeout)
	defer cancel()
	resp, err := c.do(ctx, http.MethodPut, "/clip/v2"+path, body, false)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	var r apiResult
	_ = json.Unmarshal(raw, &r)
	if err := r.err(); err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("PUT %s: HTTP %d", path, resp.StatusCode)
	}
	return nil
}

// --- pairing -----------------------------------------------------------------

// Pairing states.
const (
	pairIdle    = "idle"
	pairPairing = "pairing"
	pairPaired  = "paired"
	pairFailed  = "failed"
)

// pairJob is the background pairing and its outcome.
type pairJob struct {
	mu       sync.Mutex
	state    string
	err      string // error code
	deadline time.Time
	cancel   context.CancelFunc
	gen      int // of the current attempt; unpair ends it by changing gen
}

func (j *pairJob) status() map[string]any {
	j.mu.Lock()
	defer j.mu.Unlock()
	state := j.state
	if state == "" {
		state = pairIdle
	}
	remaining := 0
	if state == pairPairing {
		remaining = int((time.Until(j.deadline) + time.Second - 1) / time.Second)
		remaining = max(remaining, 0)
	}
	return map[string]any{"state": state, "error": j.err, "remaining": remaining}
}

// finish records the outcome of attempt gen unless unpair ended it.
func (j *pairJob) finish(gen int, state, errCode string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.gen == gen {
		j.state, j.err = state, errCode
	}
}

// validHost accepts a host name or IP address with an optional port.
func validHost(h string) bool {
	if h == "" || len(h) > 253 || strings.ContainsAny(h, "/\\@?# \t") {
		return false
	}
	host := h
	if strings.HasPrefix(h, "[") || strings.Count(h, ":") == 1 {
		hh, port, err := net.SplitHostPort(h)
		if err != nil || port == "" {
			return false
		}
		host = hh
	}
	if a, err := netip.ParseAddr(host); err == nil {
		return a.Zone() == ""
	}
	for _, r := range host {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '.') {
			return false
		}
	}
	return host != ""
}

// urlHost is host as it goes into a URL: bare IPv6 addresses need brackets.
func urlHost(host string) string {
	if a, err := netip.ParseAddr(host); err == nil && a.Is6() {
		return "[" + host + "]"
	}
	return host
}

// probeBridge learns the bridge ID: /api/0/config names it, and the bridge
// certificate's CN must say the same, so the ID that is pinned afterwards is
// the one the device at that address proves.
func probeBridge(ctx context.Context, host string) (id, pin string, err error) {
	var obs certObservation
	hc := newHTTPClient(tlsConfig("", "", &obs))
	ctx, cancel := context.WithTimeout(ctx, httpTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+urlHost(host)+"/api/0/config", nil)
	if err != nil {
		return "", "", err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	var cfg struct {
		BridgeID string `json:"bridgeid"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&cfg); err != nil {
		return "", "", fmt.Errorf("%w: /api/0/config is not a Hue answer", errNotHue)
	}
	id = strings.ToLower(strings.TrimSpace(cfg.BridgeID))
	if id == "" || id != obs.CN || obs.Pin == "" {
		return "", "", fmt.Errorf("%w: bridge ID %q, certificate CN %q", errPin, id, obs.CN)
	}
	return id, obs.Pin, nil
}

var errNotHue = errors.New("not a Hue bridge")

// requestKey asks the bridge for an application key (POST /api). It returns
// errLinkButton while the link button has not been pressed.
var errLinkButton = errors.New("link button not pressed")

func requestKey(ctx context.Context, c *hueClient) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, httpTimeout)
	defer cancel()
	body := []byte(`{"devicetype":"smarthome#plugin","generateclientkey":true}`)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+urlHost(c.host)+"/api", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var out []struct {
		Success *struct {
			Username string `json:"username"`
		} `json:"success"`
		Error *struct {
			Type        int    `json:"type"`
			Description string `json:"description"`
		} `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return "", fmt.Errorf("%w: POST /api: %v", errNotHue, err)
	}
	for _, o := range out {
		switch {
		case o.Success != nil && o.Success.Username != "":
			return o.Success.Username, nil
		case o.Error != nil && o.Error.Type == 101:
			return "", errLinkButton
		case o.Error != nil:
			return "", fmt.Errorf("the bridge refused: %s", o.Error.Description)
		}
	}
	return "", fmt.Errorf("%w: POST /api: unexpected answer", errNotHue)
}

// pairErrorCode maps a pairing failure to the code the page shows.
func pairErrorCode(err error, lastNet error) string {
	switch {
	case errors.Is(err, errPin):
		return "certificate_mismatch"
	case errors.Is(err, errNotHue):
		return "not_a_hue_bridge"
	case errors.Is(err, errLinkButton):
		if lastNet != nil {
			return "bridge_unreachable"
		}
		return "link_button_not_pressed"
	}
	return "bridge_unreachable"
}

// --- discovery ---------------------------------------------------------------

// discovered is a bridge found by mDNS.
type discovered struct {
	ID   string `json:"id"`
	Host string `json:"host"`
}

// entryToDiscovered reads an mDNS answer of _hue._tcp (TXT bridgeid=…).
func entryToDiscovered(e *mdns.ServiceEntry) (discovered, bool) {
	var host string
	switch {
	case len(e.AddrV4) > 0:
		host = e.AddrV4.String()
	case len(e.AddrV6) > 0 && !e.AddrV6.IsLinkLocalUnicast():
		host = e.AddrV6.String() // link-local addresses need a zone: not usable
	default:
		return discovered{}, false
	}
	var id string
	for _, f := range e.InfoFields {
		if v, ok := strings.CutPrefix(strings.ToLower(f), "bridgeid="); ok {
			id = strings.TrimSpace(v)
		}
	}
	return discovered{ID: id, Host: host}, true
}

// browseHue finds Hue bridges by mDNS (_hue._tcp).
func browseHue(ctx context.Context) ([]discovered, error) {
	entries := make(chan *mdns.ServiceEntry, 16)
	errc := make(chan error, 1)
	go func() {
		p := mdns.DefaultParams("_hue._tcp")
		p.Entries, p.Timeout = entries, browseTimeout
		p.Logger = log.New(io.Discard, "", 0)
		errc <- mdns.Query(p)
		close(entries)
	}()
	var found []discovered
	for {
		select {
		case <-ctx.Done():
			return sortDiscovered(found), ctx.Err()
		case e, ok := <-entries:
			if !ok {
				return sortDiscovered(found), <-errc
			}
			if d, ok := entryToDiscovered(e); ok {
				found = append(found, d)
			}
		}
	}
}

// hostLess orders IP addresses numerically (192.168.1.3 before
// 192.168.1.20), anything else as text.
func hostLess(a, b string) bool {
	pa, errA := netip.ParseAddr(a)
	pb, errB := netip.ParseAddr(b)
	if errA == nil && errB == nil {
		return pa.Less(pb)
	}
	return a < b
}

// sortDiscovered sorts by host (see hostLess) and drops duplicate hosts.
func sortDiscovered(list []discovered) []discovered {
	sort.Slice(list, func(i, j int) bool {
		if list[i].Host != list[j].Host {
			return hostLess(list[i].Host, list[j].Host)
		}
		return list[i].ID < list[j].ID
	})
	out := make([]discovered, 0, len(list))
	for _, d := range list {
		if len(out) > 0 && out[len(out)-1].Host == d.Host {
			continue
		}
		out = append(out, d)
	}
	return out
}
