package webpush

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"smarthome/internal/ids"
	"smarthome/internal/notify"
	"smarthome/internal/secrets"
	"smarthome/internal/settings"
	"smarthome/internal/store"
)

// Limits and timing.
const (
	// MaxPerUser bounds the subscriptions of a user (every notification is
	// pushed to each of them).
	MaxPerUser = 25
	// MaxFailures: a subscription whose last this many pushes failed
	// (other than "gone") is deleted; one accepted push resets the count.
	MaxFailures = 20
	// MaxEndpointLen bounds a push endpoint URL.
	MaxEndpointLen = 2048
	// SendTimeout bounds one push request.
	SendTimeout = 10 * time.Second
	// maxParallel bounds the concurrent pushes of one delivery.
	maxParallel = 8
	// FailingPruneAge: a subscription that has failed since its last
	// accepted push (or its creation) for longer than this is deleted.
	FailingPruneAge = 30 * 24 * time.Hour
	// pruneEvery is how often a delivery prunes failing subscriptions.
	pruneEvery = time.Hour

	// ContactSetting is the setting holding the VAPID contact (mailto: or
	// https: URL, empty: DefaultSubject).
	ContactSetting = "notify.push_contact"

	// NotificationsURL is where a click leads: the app, which opens its
	// notification center for this query (see web/src/lib/push.ts).
	NotificationsURL = "/?notifications=1"
)

// ttlByLevel is how long a push service keeps an undelivered message per level:
// a stale information is worse than none, a critical message is repeated
// by the notifier every few minutes anyway and collapses by tag.
var ttlByLevel = map[string]time.Duration{
	notify.LevelCritical: time.Hour,
	notify.LevelWarning:  30 * time.Minute,
	notify.LevelInfo:     10 * time.Minute,
}

// urgencyByLevel maps notification levels to Web Push urgency.
var urgencyByLevel = map[string]Urgency{
	notify.LevelCritical: UrgencyHigh,
	notify.LevelWarning:  UrgencyNormal,
	notify.LevelInfo:     UrgencyLow,
}

// Errors.
var (
	ErrNotFound = errors.New("webpush: subscription not found")
	ErrLimit    = errors.New("webpush: too many subscriptions")
	ErrInvalid  = errors.New("webpush: invalid subscription")
	// ErrConflict: the endpoint belongs to another user; ownership is never transferred.
	ErrConflict = errors.New("webpush: endpoint belongs to another user")
)

// RegisterSettings declares the contact setting.
func RegisterSettings(s *settings.Service) {
	s.Register(ContactSetting, "", func(v any) error {
		c, _ := v.(string)
		if c == "" {
			return nil
		}
		if len(c) > 256 || !(strings.HasPrefix(c, "mailto:") && len(c) > len("mailto:") || strings.HasPrefix(c, "https://") && len(c) > len("https://")) {
			return errors.New("must be a mailto: or https: URL, or empty")
		}
		return nil
	})
}

// Config configures a Service. DB and Box are required.
type Config struct {
	DB  *store.DB
	Box *secrets.Box
	// Settings supplies the VAPID contact; nil means DefaultSubject.
	Settings *settings.Service
	// Guard defaults to the production guard (system resolver, nothing
	// allowed); Client to Guard.Client.
	Guard  *Guard
	Client *http.Client
	Now    func() time.Time
}

// Service stores the subscriptions and delivers notifications as pushes. It
// is a notify.Channel.
type Service struct {
	cfg    Config
	keys   *Keys
	sender *Sender

	pruneMu   sync.Mutex
	lastPrune time.Time
}

// NewService loads the VAPID key pair, creating and storing it (private key
// sealed) on first start. If the sealed key cannot be opened (a database
// restored from another installation without its recovery key), a new pair
// replaces it and all subscriptions are deleted: they are bound to the old
// public key and the browsers must subscribe again.
func NewService(ctx context.Context, cfg Config) (*Service, error) {
	if cfg.Guard == nil {
		cfg.Guard = &Guard{}
	}
	if cfg.Client == nil {
		cfg.Client = cfg.Guard.Client(nil, SendTimeout)
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	s := &Service{cfg: cfg}
	keys, err := s.loadKeys(ctx)
	if err != nil {
		return nil, err
	}
	s.keys = keys
	s.sender = &Sender{Keys: keys, Client: cfg.Client, Guard: cfg.Guard, Now: cfg.Now, Subject: s.contact}
	return s, nil
}

func (s *Service) contact() string {
	if s.cfg.Settings == nil {
		return ""
	}
	v, err := s.cfg.Settings.GetString(context.Background(), ContactSetting)
	if err != nil {
		return ""
	}
	return v
}

// ContactConfigured reports whether an administrator set the VAPID contact
// (Apple's push service refuses the default).
func (s *Service) ContactConfigured() bool { return s.contact() != "" }

func (s *Service) loadKeys(ctx context.Context) (*Keys, error) {
	var sealed string
	err := s.cfg.DB.QueryRowContext(ctx, `SELECT private_sealed FROM push_vapid WHERE id = 1`).Scan(&sealed)
	switch {
	case err == nil:
		if raw, err := s.cfg.Box.Open(sealed); err == nil {
			if k, err := ParseKeys(raw); err == nil {
				return k, nil
			}
		}
		slog.Warn("webpush: stored VAPID key unreadable, creating a new one; browsers must subscribe again")
	case errors.Is(err, sql.ErrNoRows):
	default:
		return nil, err
	}
	k, err := GenerateKeys()
	if err != nil {
		return nil, err
	}
	raw, err := k.Marshal()
	if err != nil {
		return nil, err
	}
	sealed, err = s.cfg.Box.Seal(raw)
	if err != nil {
		return nil, err
	}
	err = s.cfg.DB.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM push_subscriptions`); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO push_vapid(id, public_key, private_sealed) VALUES (1, ?, ?)
			ON CONFLICT(id) DO UPDATE SET public_key = excluded.public_key, private_sealed = excluded.private_sealed`,
			k.PublicKey(), sealed)
		return err
	})
	if err != nil {
		return nil, err
	}
	return k, nil
}

// PublicKey is the VAPID application server key for pushManager.subscribe.
func (s *Service) PublicKey() string { return s.keys.PublicKey() }

const subCols = `id, user_id, client_id, endpoint, p256dh, auth, created_at, last_ok_at, failures`

func scanSub(r interface{ Scan(...any) error }) (Subscription, error) {
	var sub Subscription
	var created string
	var ok sql.NullString
	if err := r.Scan(&sub.ID, &sub.UserID, &sub.ClientID, &sub.Endpoint, &sub.P256dh, &sub.Auth, &created, &ok, &sub.Failures); err != nil {
		return Subscription{}, err
	}
	var err error
	if sub.CreatedAt, err = store.ParseTime(created); err != nil {
		return Subscription{}, err
	}
	if ok.Valid {
		t, err := store.ParseTime(ok.String)
		if err != nil {
			return Subscription{}, err
		}
		sub.LastOKAt = &t
	}
	return sub, nil
}

// Subscribe stores the subscription of a client. The endpoint must pass the
// Guard and the keys be valid (ErrInvalid wraps the reason, which callers
// log but do not show: it would tell what the core's network can reach). The
// same endpoint again by the same user updates the row in place (client and
// keys); an endpoint of another user is ErrConflict and stays untouched,
// ownership is never transferred. ErrLimit when the user has MaxPerUser
// others.
func (s *Service) Subscribe(ctx context.Context, userID, clientID, endpoint, p256dh, auth string) (Subscription, error) {
	if endpoint == "" || len(endpoint) > MaxEndpointLen {
		return Subscription{}, fmt.Errorf("%w: endpoint missing or too long", ErrInvalid)
	}
	if err := s.cfg.Guard.Check(ctx, endpoint); err != nil {
		return Subscription{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if err := ValidateKeys(p256dh, auth); err != nil {
		return Subscription{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	var out Subscription
	err := s.cfg.DB.Tx(ctx, func(tx *sql.Tx) error {
		var owner string
		switch err := tx.QueryRowContext(ctx, `SELECT user_id FROM push_subscriptions WHERE endpoint = ?`, endpoint).Scan(&owner); {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return err
		case owner != userID:
			return ErrConflict
		}
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM push_subscriptions WHERE user_id = ? AND endpoint <> ?`,
			userID, endpoint).Scan(&n); err != nil {
			return err
		}
		if n >= MaxPerUser {
			return ErrLimit
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO push_subscriptions(id, user_id, client_id, endpoint, p256dh, auth, created_at)
			VALUES (?,?,?,?,?,?,?)
			ON CONFLICT(endpoint) DO UPDATE SET client_id = excluded.client_id,
			  p256dh = excluded.p256dh, auth = excluded.auth, failures = 0
			  WHERE user_id = excluded.user_id`,
			ids.New(), userID, clientID, endpoint, p256dh, auth, store.FormatTime(s.cfg.Now())); err != nil {
			return err
		}
		var err error
		out, err = scanSub(tx.QueryRowContext(ctx, `SELECT `+subCols+` FROM push_subscriptions WHERE endpoint = ?`, endpoint))
		return err
	})
	return out, err
}

// List returns the user's subscriptions, oldest first (then by ID).
func (s *Service) List(ctx context.Context, userID string) ([]Subscription, error) {
	rows, err := s.cfg.DB.QueryContext(ctx, `SELECT `+subCols+` FROM push_subscriptions WHERE user_id = ?
		ORDER BY created_at, id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Subscription{}
	for rows.Next() {
		sub, err := scanSub(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sub)
	}
	return out, rows.Err()
}

// Delete removes the user's own subscription; one of somebody else is as
// unknown as a missing one (ErrNotFound).
func (s *Service) Delete(ctx context.Context, userID, id string) error {
	res, err := s.cfg.DB.ExecContext(ctx, `DELETE FROM push_subscriptions WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// deliveryList returns the user's subscriptions to push to: those of
// clients that are not revoked (a revoked client's subscriptions are
// deleted on revocation; this is the second line of defence).
func (s *Service) deliveryList(ctx context.Context, userID string) ([]Subscription, error) {
	rows, err := s.cfg.DB.QueryContext(ctx, `SELECT `+prefixed("p.", subCols)+` FROM push_subscriptions p
		JOIN clients c ON c.id = p.client_id WHERE p.user_id = ? AND c.revoked = 0
		ORDER BY p.created_at, p.id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Subscription
	for rows.Next() {
		sub, err := scanSub(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sub)
	}
	return out, rows.Err()
}

// prefixed qualifies each column of cols with p.
func prefixed(p, cols string) string {
	parts := strings.Split(cols, ", ")
	for i := range parts {
		parts[i] = p + parts[i]
	}
	return strings.Join(parts, ", ")
}

// prune deletes, at most every pruneEvery, the subscriptions that have only
// failed for longer than FailingPruneAge: an error after the last accepted
// push (or the creation), which lies more than FailingPruneAge back. An
// idle subscription without errors is never pruned.
func (s *Service) prune(ctx context.Context) {
	now := s.cfg.Now()
	s.pruneMu.Lock()
	if !s.lastPrune.IsZero() && now.Sub(s.lastPrune) < pruneEvery {
		s.pruneMu.Unlock()
		return
	}
	s.lastPrune = now
	s.pruneMu.Unlock()
	res, err := s.cfg.DB.ExecContext(ctx, `DELETE FROM push_subscriptions WHERE last_error_at IS NOT NULL
		AND last_error_at > COALESCE(last_ok_at, created_at) AND COALESCE(last_ok_at, created_at) < ?`,
		store.FormatTime(now.Add(-FailingPruneAge)))
	if err != nil {
		slog.Warn("webpush: prune failing subscriptions", "err", err)
		return
	}
	if n, _ := res.RowsAffected(); n > 0 {
		slog.Info("webpush: failing subscriptions pruned", "count", n)
	}
}

// DeleteForClient removes the subscriptions of a client (sign-out or
// revocation): the next person on that device must not receive the previous
// user's notifications. It returns how many were removed.
func (s *Service) DeleteForClient(ctx context.Context, clientID string) (int, error) {
	res, err := s.cfg.DB.ExecContext(ctx, `DELETE FROM push_subscriptions WHERE client_id = ?`, clientID)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

func (s *Service) get(ctx context.Context, userID, id string) (Subscription, error) {
	sub, err := scanSub(s.cfg.DB.QueryRowContext(ctx, `SELECT `+subCols+` FROM push_subscriptions WHERE id = ? AND user_id = ?`, id, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return Subscription{}, ErrNotFound
	}
	return sub, err
}

// payload is the JSON the service worker receives (web/src/lib/push.ts).
type payload struct {
	ID     string `json:"id"`
	Level  string `json:"level"`
	Title  string `json:"title"`
	Body   string `json:"body"`
	Tag    string `json:"tag"`
	URL    string `json:"url"`
	Count  int    `json:"count,omitempty"`
	Repeat int    `json:"repeat,omitempty"`
}

func truncate(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max-1]) + "…"
}

func encodePayload(d notify.Delivered) ([]byte, error) {
	tag := d.Key
	if tag == "" {
		tag = d.ID
	}
	return json.Marshal(payload{ID: d.ID, Level: d.Level, Title: truncate(d.Title, 120), Body: truncate(d.Body, 400),
		Tag: truncate(tag, 100), URL: NotificationsURL, Count: d.Count, Repeat: d.Repeat})
}

// Name implements notify.Channel.
func (s *Service) Name() string { return "webpush" }

// Deliver implements notify.Channel: it pushes n to every subscription of
// the user on a client that is not revoked (a few at a time). Gone
// subscriptions are deleted, other failures counted; long failing ones are
// pruned first. A user without subscriptions is not an error.
func (s *Service) Deliver(ctx context.Context, userID string, n notify.Delivered) error {
	s.prune(ctx)
	subs, err := s.deliveryList(ctx, userID)
	if err != nil || len(subs) == 0 {
		return err
	}
	body, err := encodePayload(n)
	if err != nil {
		return err
	}
	urgency, ok := urgencyByLevel[n.Level]
	if !ok {
		urgency = UrgencyNormal
	}
	ttl, ok := ttlByLevel[n.Level]
	if !ok {
		ttl = 10 * time.Minute
	}
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
		sem  = make(chan struct{}, maxParallel)
	)
	for _, sub := range subs {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			if err := s.push(ctx, sub, body, urgency, ttl); err != nil && !errors.Is(err, ErrGone) {
				mu.Lock()
				errs = append(errs, err)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return errors.Join(errs...)
}

// countsAsFailure: only a definitive refusal by the push service counts
// toward pruning: a 4xx answer other than 408 and 429 (transient) and 403
// (the core's VAPID identity is refused: a configuration error that hits
// every subscription alike). Transport, DNS, TLS, deadline and 5xx errors
// say nothing about the subscription (an outage of the core's uplink must not
// delete everybody's subscriptions).
func countsAsFailure(err error) bool {
	var se *StatusError
	if !errors.As(err, &se) {
		return false
	}
	switch se.Status {
	case http.StatusForbidden, http.StatusRequestTimeout, http.StatusTooManyRequests:
		return false
	}
	return se.Status >= 400 && se.Status < 500
}

func isRejectedAuth(err error) bool {
	var se *StatusError
	return errors.As(err, &se) && se.Status == http.StatusForbidden
}

// push sends to one subscription and records the outcome.
func (s *Service) push(ctx context.Context, sub Subscription, body []byte, urgency Urgency, ttl time.Duration) error {
	err := s.sender.Send(ctx, sub, body, urgency, ttl)
	bg := context.WithoutCancel(ctx) // the bookkeeping outlives a delivery that timed out
	switch {
	case err == nil:
		_, uerr := s.cfg.DB.ExecContext(bg, `UPDATE push_subscriptions SET last_ok_at = ?, failures = 0 WHERE id = ?`,
			store.FormatTime(s.cfg.Now()), sub.ID)
		return uerr
	case errors.Is(err, ErrGone):
		if _, derr := s.cfg.DB.ExecContext(bg, `DELETE FROM push_subscriptions WHERE id = ?`, sub.ID); derr != nil {
			return derr
		}
		slog.Info("webpush: subscription gone, deleted", "user", sub.UserID, "client", sub.ClientID)
		return ErrGone
	}
	// Every failure other than "gone" is noted (see prune).
	if _, uerr := s.cfg.DB.ExecContext(bg, `UPDATE push_subscriptions SET last_error_at = ? WHERE id = ?`,
		store.FormatTime(s.cfg.Now()), sub.ID); uerr != nil {
		slog.Warn("webpush: note failure", "err", uerr)
	}
	if !countsAsFailure(err) {
		if isRejectedAuth(err) {
			slog.Warn("webpush: push service rejected the VAPID identity (403); check the contact setting "+ContactSetting,
				"user", sub.UserID, "client", sub.ClientID)
		}
		return err
	}
	if _, uerr := s.cfg.DB.ExecContext(bg, `UPDATE push_subscriptions SET failures = failures + 1 WHERE id = ?`, sub.ID); uerr != nil {
		slog.Warn("webpush: count failure", "err", uerr)
	}
	if sub.Failures+1 >= MaxFailures {
		if _, derr := s.cfg.DB.ExecContext(bg, `DELETE FROM push_subscriptions WHERE id = ? AND failures >= ?`, sub.ID, MaxFailures); derr != nil {
			slog.Warn("webpush: prune subscription", "err", derr)
		}
	}
	return err
}

// SendTest pushes a test message to the user's own subscription id. ErrGone
// means the push service dropped it (it is deleted); ErrNotFound a foreign
// or unknown id.
func (s *Service) SendTest(ctx context.Context, userID, id, title, body string) error {
	sub, err := s.get(ctx, userID, id)
	if err != nil {
		return err
	}
	b, err := encodePayload(notify.Delivered{ID: "test-" + ids.New(), Level: notify.LevelInfo, Title: title, Body: body, Count: 1})
	if err != nil {
		return err
	}
	return s.push(ctx, sub, b, UrgencyHigh, time.Minute)
}
