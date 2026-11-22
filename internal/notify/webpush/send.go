package webpush

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// Urgency of a message (RFC 8030 §5.3).
type Urgency string

// Urgencies.
const (
	UrgencyVeryLow Urgency = "very-low"
	UrgencyLow     Urgency = "low"
	UrgencyNormal  Urgency = "normal"
	UrgencyHigh    Urgency = "high"
)

// Subscription is a browser's push subscription.
type Subscription struct {
	ID, UserID, ClientID string
	Endpoint             string
	P256dh, Auth         string // base64url
	CreatedAt            time.Time
	LastOKAt             *time.Time
	Failures             int
}

// ErrGone: the push service no longer knows the subscription (404 or 410);
// it is to be deleted.
var ErrGone = errors.New("webpush: subscription gone")

// StatusError is a push service's refusal other than ErrGone.
type StatusError struct{ Status int }

func (e *StatusError) Error() string {
	return fmt.Sprintf("webpush: push service answered %d", e.Status)
}

// Sender sends encrypted, VAPID-signed messages to push services.
type Sender struct {
	Keys *Keys
	// Subject is the VAPID contact (mailto: or https: URL); nil or empty
	// means DefaultSubject.
	Subject func() string
	// Client sends the requests; it is built with Guard.Client.
	Client *http.Client
	// Guard re-checks the endpoint before every send (the dialer checks
	// the actual address again).
	Guard *Guard
	Now   func() time.Time
}

// DefaultSubject is the VAPID contact when none is configured.
const DefaultSubject = "https://localhost"

// Send encrypts payload for sub and posts it with the urgency and a time to
// live (how long the push service keeps the message for an offline device).
// A 404 or 410 answer is ErrGone; any other non-2xx answer a *StatusError.
func (s *Sender) Send(ctx context.Context, sub Subscription, payload []byte, urgency Urgency, ttl time.Duration) error {
	if err := s.Guard.Check(ctx, sub.Endpoint); err != nil {
		return err
	}
	p256dh, err := DecodeKey(sub.P256dh)
	if err != nil {
		return fmt.Errorf("webpush: stored p256dh: %w", err)
	}
	auth, err := DecodeKey(sub.Auth)
	if err != nil {
		return fmt.Errorf("webpush: stored auth: %w", err)
	}
	body, err := Encrypt(payload, p256dh, auth)
	if err != nil {
		return err
	}
	subject := DefaultSubject
	if s.Subject != nil {
		if v := s.Subject(); v != "" {
			subject = v
		}
	}
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	authz, err := s.Keys.Authorization(sub.Endpoint, subject, now())
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sub.Endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	h := req.Header
	h.Set("Authorization", authz)
	h.Set("Content-Encoding", "aes128gcm")
	h.Set("Content-Type", "application/octet-stream")
	h.Set("TTL", strconv.FormatInt(int64(ttl/time.Second), 10))
	h.Set("Urgency", string(urgency))
	resp, err := s.Client.Do(req)
	if err != nil {
		// The error text carries the endpoint URL (a secret): keep the host only.
		var ue *url.Error
		if errors.As(err, &ue) {
			return fmt.Errorf("webpush: send to %s: %w", hostOf(sub.Endpoint), ue.Err)
		}
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return nil
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		return ErrGone
	}
	return &StatusError{Status: resp.StatusCode}
}

func hostOf(endpoint string) string {
	if u, err := url.Parse(endpoint); err == nil {
		return u.Host
	}
	return "?"
}
