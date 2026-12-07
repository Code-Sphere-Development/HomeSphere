package apns

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"
)

// APNs hosts (HTTP/2, port 443).
const (
	ProductionURL = "https://api.push.apple.com"
	SandboxURL    = "https://api.sandbox.push.apple.com"
)

// Environments of a device token.
const (
	EnvSandbox    = "sandbox"
	EnvProduction = "production"
)

// Provider tokens are valid for an hour at most and must not be renewed more
// often than every 20 minutes: the cache refreshes after jwtMaxAge.
const jwtMaxAge = 50 * time.Minute

// Credentials identify the instance towards APNs.
type Credentials struct {
	Key    *ecdsa.PrivateKey
	KeyID  string
	TeamID string
	Topic  string
}

// Message is one push to one device.
type Message struct {
	// Token is the device token (hex), Env its APNs environment.
	Token, Env string
	Payload    []byte
	// CollapseID replaces an earlier undelivered message with the same ID
	// (at most 64 bytes); empty means none.
	CollapseID string
	// Priority is 10 (immediately) or 5 (power-friendly).
	Priority int
	// Expiration is when APNs stops trying to deliver.
	Expiration time.Time
}

// Rejection is a refusal by APNs (any answer other than 200).
type Rejection struct {
	Status int
	// Reason is APNs' reason string (e.g. "BadDeviceToken"), may be empty.
	Reason string
}

func (e *Rejection) Error() string {
	return fmt.Sprintf("apns: rejected with %d %s", e.Status, e.Reason)
}

// Sender is the way to Apple: today the instance talks to APNs directly
// (directSender), a central relay can replace it later.
type Sender interface {
	Send(ctx context.Context, c Credentials, m Message) error
}

// directSender talks HTTP/2 to APNs with a provider token (ES256 JWT) built
// from the instance's key.
type directSender struct {
	client        *http.Client
	productionURL string
	sandboxURL    string
	now           func() time.Time

	mu    sync.Mutex
	cache jwtCache
}

type jwtCache struct {
	key    *ecdsa.PrivateKey
	keyID  string
	teamID string
	token  string
	at     time.Time
}

// newDirectSender returns a sender; empty URLs mean the Apple hosts.
func newDirectSender(client *http.Client, productionURL, sandboxURL string, now func() time.Time) *directSender {
	if client == nil {
		// The default transport speaks HTTP/2 to APNs (ALPN); redirects are
		// never followed.
		client = &http.Client{Timeout: 20 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	if productionURL == "" {
		productionURL = ProductionURL
	}
	if sandboxURL == "" {
		sandboxURL = SandboxURL
	}
	if now == nil {
		now = time.Now
	}
	return &directSender{client: client, productionURL: productionURL, sandboxURL: sandboxURL, now: now}
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// signJWT builds the provider token: ES256 over header.claims, the signature
// as the raw 64 bytes r||s (not ASN.1), all base64url without padding.
func signJWT(key *ecdsa.PrivateKey, keyID, teamID string, at time.Time) (string, error) {
	hdr, err := json.Marshal(map[string]string{"alg": "ES256", "kid": keyID})
	if err != nil {
		return "", err
	}
	claims, err := json.Marshal(map[string]any{"iss": teamID, "iat": at.Unix()})
	if err != nil {
		return "", err
	}
	signing := b64(hdr) + "." + b64(claims)
	sum := sha256.Sum256([]byte(signing))
	r, s, err := ecdsa.Sign(rand.Reader, key, sum[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return signing + "." + b64(sig), nil
}

// token returns the cached provider token or a new one. rejected is the
// token APNs just refused as expired ("" if none): only if the cache still
// holds that one is a new one signed, so concurrent sends that all met the
// expiry share a single renewal (APNs limits renewals).
func (d *directSender) token(c Credentials, rejected string) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	k := &d.cache
	if (rejected == "" || k.token != rejected) && k.token != "" && k.key == c.Key && k.keyID == c.KeyID && k.teamID == c.TeamID && now.Sub(k.at) < jwtMaxAge {
		return k.token, nil
	}
	tok, err := signJWT(c.Key, c.KeyID, c.TeamID, now)
	if err != nil {
		return "", err
	}
	d.cache = jwtCache{key: c.Key, keyID: c.KeyID, teamID: c.TeamID, token: tok, at: now}
	return tok, nil
}

// Send posts m. A 403 ExpiredProviderToken renews the provider token and
// tries once more. Any non-200 answer is a *Rejection.
func (d *directSender) Send(ctx context.Context, c Credentials, m Message) error {
	jwt, err := d.token(c, "")
	if err != nil {
		return err
	}
	err = d.post(ctx, c, m, jwt)
	var rej *Rejection
	if errors.As(err, &rej) && rej.Status == http.StatusForbidden && rej.Reason == "ExpiredProviderToken" {
		if jwt, err = d.token(c, jwt); err != nil {
			return err
		}
		err = d.post(ctx, c, m, jwt)
	}
	return err
}

func (d *directSender) post(ctx context.Context, c Credentials, m Message, jwt string) error {
	base := d.productionURL
	if m.Env == EnvSandbox {
		base = d.sandboxURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/3/device/"+m.Token, bytes.NewReader(m.Payload))
	if err != nil {
		return err
	}
	h := req.Header
	h.Set("Authorization", "bearer "+jwt)
	h.Set("Content-Type", "application/json")
	h.Set("apns-topic", c.Topic)
	h.Set("apns-push-type", "alert")
	h.Set("apns-priority", strconv.Itoa(m.Priority))
	if !m.Expiration.IsZero() {
		h.Set("apns-expiration", strconv.FormatInt(m.Expiration.Unix(), 10))
	}
	if m.CollapseID != "" {
		h.Set("apns-collapse-id", m.CollapseID)
	}
	resp, err := d.client.Do(req)
	if err != nil {
		// The request URL holds the device token: keep only the cause.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("apns: send: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode == http.StatusOK {
		return nil
	}
	var rb struct {
		Reason string `json:"reason"`
	}
	_ = json.Unmarshal(body, &rb)
	return &Rejection{Status: resp.StatusCode, Reason: rb.Reason}
}
