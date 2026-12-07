// Package apns is the "app" channel of the notification system: it sends
// the notifications of a user as Apple push messages (APNs) to the user's
// registered HomeSphere iOS apps (internal/mobile, table mobile_devices).
//
// Decisions:
//   - The way to Apple is the Sender interface. Today the instance signs
//     with its own APNs key and talks to APNs directly (directSender); a
//     central relay can replace it without touching the channel.
//   - The .p8 key is sealed in the database (secrets.Box), never returned by
//     any API and never logged. Only key ID, team ID and bundle ID are shown.
//   - A device token that APNs no longer accepts (410, BadDeviceToken) is
//     deleted: the app sends it again at its next start. A refusal of the
//     instance's own credentials or bundle ID (403, BadTopic,
//     DeviceTokenNotForTopic) deletes nothing; it raises a health problem
//     until a push succeeds or the configuration changes.
package apns

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"smarthome/internal/health"
	"smarthome/internal/notify"
	"smarthome/internal/secrets"
	"smarthome/internal/store"
)

const (
	// DefaultTopic is the bundle ID of the HomeSphere app.
	DefaultTopic = "de.codesphere.homesphere"
	// NotificationsURL is where a tap leads: the app opens this path of the
	// instance's web UI (same as Web Push).
	NotificationsURL = "/?notifications=1"

	maxParallel   = 4
	maxCollapseID = 64 // bytes, APNs limit
	maxKeyPEM     = 4096
)

// Interruption levels (iOS).
const (
	interruptionActive        = "active"
	interruptionTimeSensitive = "time-sensitive"
)

// ttlByLevel is how long APNs keeps an undelivered message per level: a stale
// information is worse than none (same values as Web Push).
var ttlByLevel = map[string]time.Duration{
	notify.LevelCritical: time.Hour,
	notify.LevelWarning:  30 * time.Minute,
	notify.LevelInfo:     10 * time.Minute,
}

// Errors.
var (
	// ErrInvalidKey: the key is not a PEM PKCS#8 P-256 private key (.p8).
	ErrInvalidKey = errors.New("apns: invalid key")
	// ErrInvalid: key ID, team ID or bundle ID are malformed.
	ErrInvalid = errors.New("apns: invalid configuration")
)

var (
	idRe    = regexp.MustCompile(`^[A-Z0-9]{10}$`)
	topicRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,153}$`)
	// deadToken are the reasons whose cause is the device token.
	deadToken = map[string]bool{"BadDeviceToken": true, "Unregistered": true, "ExpiredToken": true}
	// badConfig are the refusals whose cause is the instance's credentials or topic.
	badConfig = map[string]bool{"InvalidProviderToken": true, "ExpiredProviderToken": true, "MissingProviderToken": true,
		"BadCertificate": true, "BadCertificateEnvironment": true, "TopicDisallowed": true, "BadTopic": true, "MissingTopic": true,
		"DeviceTokenNotForTopic": true}
)

// Config configures a Service. DB and Box are required.
type Config struct {
	DB  *store.DB
	Box *secrets.Box
	// Sender replaces the direct APNs connection (tests, a later relay).
	Sender Sender
	// ProductionURL and SandboxURL are the APNs hosts of the direct sender;
	// empty means Apple's (tests inject fakes).
	ProductionURL, SandboxURL string
	// Client is the direct sender's HTTP client (tests trust a fake's certificate).
	Client *http.Client
	Now    func() time.Time
}

// Input is a configuration to store. An empty KeyPEM keeps the stored key
// (change key ID, team or bundle ID only); an empty Topic means DefaultTopic.
type Input struct {
	KeyPEM, KeyID, TeamID, Topic string
}

// Status is what the settings pages show; it never includes the key.
type Status struct {
	Configured bool
	KeyID      string
	TeamID     string
	Topic      string
	// Invalid: APNs refused the instance's credentials on the last attempt.
	Invalid bool
}

type active struct {
	creds Credentials
}

// Service delivers notifications to the apps; it is a notify.Channel.
type Service struct {
	cfg    Config
	sender Sender

	ctl sync.Mutex // serializes configuration changes
	mu  sync.Mutex // guards the fields below
	cur *active
	bad bool
}

// New returns a Service; call Start to load the stored configuration.
func New(cfg Config) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	s := cfg.Sender
	if s == nil {
		s = newDirectSender(cfg.Client, cfg.ProductionURL, cfg.SandboxURL, cfg.Now)
	}
	return &Service{cfg: cfg, sender: s}
}

// Name implements notify.Channel.
func (s *Service) Name() string { return "app" }

// Start loads the stored configuration (if any).
func (s *Service) Start() error {
	s.ctl.Lock()
	defer s.ctl.Unlock()
	cur, err := s.load(context.Background())
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.cur, s.bad = cur, false
	s.mu.Unlock()
	return nil
}

func (s *Service) load(ctx context.Context) (*active, error) {
	var sealed, keyID, teamID, topic string
	err := s.cfg.DB.QueryRowContext(ctx, `SELECT key_sealed, key_id, team_id, topic FROM apns_config WHERE id = 1`).
		Scan(&sealed, &keyID, &teamID, &topic)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	raw, err := s.cfg.Box.Open(sealed)
	if err != nil {
		// A database restored without its secret key: as good as unset.
		slog.Warn("apns: stored key unreadable, ignoring it; set the key again")
		return nil, nil
	}
	key, err := parseKey(raw)
	if err != nil {
		slog.Warn("apns: stored key invalid, ignoring it; set the key again")
		return nil, nil
	}
	return &active{creds: Credentials{Key: key, KeyID: keyID, TeamID: teamID, Topic: topic}}, nil
}

// parseKey reads an APNs auth key: PEM, PKCS#8, EC P-256.
func parseKey(pemBytes []byte) (*ecdsa.PrivateKey, error) {
	if len(pemBytes) > maxKeyPEM {
		return nil, ErrInvalidKey
	}
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil, ErrInvalidKey
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, ErrInvalidKey
	}
	ek, ok := k.(*ecdsa.PrivateKey)
	if !ok || ek.Curve != elliptic.P256() {
		return nil, ErrInvalidKey
	}
	return ek, nil
}

// Configure validates and stores the configuration. The key never leaves
// the database unsealed.
func (s *Service) Configure(ctx context.Context, in Input) error {
	in.KeyPEM = strings.TrimSpace(in.KeyPEM)
	in.KeyID, in.TeamID, in.Topic = strings.TrimSpace(in.KeyID), strings.TrimSpace(in.TeamID), strings.TrimSpace(in.Topic)
	if in.Topic == "" {
		in.Topic = DefaultTopic
	}
	if !idRe.MatchString(in.KeyID) || !idRe.MatchString(in.TeamID) || !topicRe.MatchString(in.Topic) {
		return ErrInvalid
	}
	s.ctl.Lock()
	defer s.ctl.Unlock()
	var sealed string
	if in.KeyPEM == "" {
		// Keep the stored key: it must exist.
		err := s.cfg.DB.QueryRowContext(ctx, `SELECT key_sealed FROM apns_config WHERE id = 1`).Scan(&sealed)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrInvalidKey
		}
		if err != nil {
			return err
		}
	} else {
		if _, err := parseKey([]byte(in.KeyPEM)); err != nil {
			return err
		}
		var err error
		if sealed, err = s.cfg.Box.Seal([]byte(in.KeyPEM)); err != nil {
			return err
		}
	}
	if _, err := s.cfg.DB.ExecContext(ctx, `INSERT INTO apns_config(id, key_sealed, key_id, team_id, topic) VALUES (1,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET key_sealed = excluded.key_sealed, key_id = excluded.key_id,
		team_id = excluded.team_id, topic = excluded.topic`, sealed, in.KeyID, in.TeamID, in.Topic); err != nil {
		return err
	}
	return s.reload(ctx)
}

// Clear removes the configuration; device tokens stay (they work again with
// a key of the same team).
func (s *Service) Clear(ctx context.Context) error {
	s.ctl.Lock()
	defer s.ctl.Unlock()
	if _, err := s.cfg.DB.ExecContext(ctx, `DELETE FROM apns_config WHERE id = 1`); err != nil {
		return err
	}
	return s.reload(ctx)
}

// reload applies the stored configuration. Caller holds ctl.
func (s *Service) reload(ctx context.Context) error {
	cur, err := s.load(ctx)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.cur, s.bad = cur, false
	s.mu.Unlock()
	return nil
}

// Status reports the configuration; it never includes the key.
func (s *Service) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cur == nil {
		return Status{}
	}
	c := s.cur.creds
	return Status{Configured: true, KeyID: c.KeyID, TeamID: c.TeamID, Topic: c.Topic, Invalid: s.bad}
}

// KindInvalid is the health problem raised while APNs refuses the
// instance's key; it clears with the next successful push or a new
// configuration.
const KindInvalid = "notify_app_push_invalid"

// Problems implements health.ProblemSource (a platform problem).
func (s *Service) Problems(context.Context) []health.Problem {
	if !s.Status().Invalid {
		return nil
	}
	return []health.Problem{{Kind: KindInvalid, Severity: health.SeverityProblem}}
}

// setBad records the outcome of a push made under act; it is dropped if the
// configuration changed meanwhile.
func (s *Service) setBad(act *active, bad bool) {
	s.mu.Lock()
	if s.cur == act {
		s.bad = bad
	}
	s.mu.Unlock()
}

// current returns the active configuration; a pointer identifies a
// generation, so results of pushes started under an older one can be ignored.
func (s *Service) current() *active {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cur
}

// device is a push target.
type device struct {
	id, token, env string
}

func (s *Service) devices(ctx context.Context, userID string) ([]device, error) {
	rows, err := s.cfg.DB.QueryContext(ctx, `SELECT id, push_token, COALESCE(push_env, 'production') FROM mobile_devices
		WHERE user_id = ? AND push_token IS NOT NULL AND push_token <> '' ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []device
	for rows.Next() {
		var d device
		if err := rows.Scan(&d.id, &d.token, &d.env); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func truncate(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max-1]) + "…"
}

type alert struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

type aps struct {
	Alert             alert  `json:"alert"`
	Sound             string `json:"sound"`
	ThreadID          string `json:"thread-id"`
	InterruptionLevel string `json:"interruption-level"`
}

// payload is the JSON APNs delivers to the app: the "aps" dictionary plus
// custom keys the app routes by (id, device_id, url, level).
type payload struct {
	APS    aps    `json:"aps"`
	ID     string `json:"id"`
	Device string `json:"device_id"`
	URL    string `json:"url"`
	Level  string `json:"level"`
	Count  int    `json:"count,omitempty"`
	Repeat int    `json:"repeat,omitempty"`
}

// threadKey is what groups and collapses the messages of one subject.
func threadKey(d notify.Delivered) string {
	if d.Key != "" {
		return d.Key
	}
	return d.ID
}

// collapseID is threadKey within the 64 bytes APNs allows (longer keys are hashed).
func collapseID(key string) string {
	if key == "" {
		return ""
	}
	if len(key) <= maxCollapseID && printableASCII(key) {
		return key
	}
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:16])
}

func printableASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

// maxPayload is the APNs limit for a notification payload (bytes).
const maxPayload = 4096

func encodePayload(d notify.Delivered, deviceID string) ([]byte, error) {
	level := interruptionActive
	if d.Level == notify.LevelCritical {
		level = interruptionTimeSensitive
	}
	bodyRunes := 400
	for {
		p := payload{
			APS: aps{Alert: alert{Title: truncate(d.Title, 120), Body: truncate(d.Body, bodyRunes)}, Sound: "default",
				ThreadID: truncate(threadKey(d), 100), InterruptionLevel: level},
			ID: d.ID, Device: deviceID, URL: NotificationsURL, Level: d.Level, Count: d.Count, Repeat: d.Repeat}
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(p); err != nil {
			return nil, err
		}
		b := bytes.TrimRight(buf.Bytes(), "\n")
		// Multi-byte text can exceed the limit although it is short in
		// runes: shorten the body until it fits.
		if len(b) <= maxPayload || bodyRunes == 0 {
			return b, nil
		}
		bodyRunes -= 50
		if bodyRunes < 0 {
			bodyRunes = 0
		}
	}
}

// Deliver implements notify.Channel: it pushes n to every app of the user
// that has a push token (a few at a time). A user without such an app, or a
// channel without configuration, is not an error.
func (s *Service) Deliver(ctx context.Context, userID string, n notify.Delivered) error {
	act := s.current()
	if act == nil {
		return nil
	}
	devs, err := s.devices(ctx, userID)
	if err != nil || len(devs) == 0 {
		return err
	}
	ttl, ok := ttlByLevel[n.Level]
	if !ok {
		ttl = 10 * time.Minute
	}
	priority := 10
	if n.Level == notify.LevelInfo {
		priority = 5
	}
	// Encode everything first: an error then leaves no goroutine behind.
	msgs := make([]Message, len(devs))
	for i, d := range devs {
		body, err := encodePayload(n, d.id)
		if err != nil {
			return err
		}
		msgs[i] = Message{Token: d.token, Env: d.env, Payload: body, CollapseID: collapseID(threadKey(n)),
			Priority: priority, Expiration: s.cfg.Now().Add(ttl)}
	}
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
		sem  = make(chan struct{}, maxParallel)
	)
	for i, d := range devs {
		msg := msgs[i]
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			if err := s.push(ctx, act, d, msg); err != nil {
				mu.Lock()
				errs = append(errs, err)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return errors.Join(errs...)
}

// push sends to one device and handles the outcome.
func (s *Service) push(ctx context.Context, act *active, d device, msg Message) error {
	err := s.sender.Send(ctx, act.creds, msg)
	if err == nil {
		s.setBad(act, false)
		return nil
	}
	var rej *Rejection
	if !errors.As(err, &rej) {
		return err
	}
	switch {
	case badConfig[rej.Reason]:
		s.setBad(act, true)
		slog.Warn("apns: APNs refused the instance's credentials or bundle ID; check key, key ID, team ID and bundle ID", "reason", rej.Reason)
	case rej.Status == http.StatusGone || deadToken[rej.Reason]:
		// The bookkeeping outlives a delivery that timed out.
		if _, derr := s.cfg.DB.ExecContext(context.WithoutCancel(ctx), `UPDATE mobile_devices
			SET push_token = NULL, push_env = NULL, push_updated_at = NULL WHERE id = ? AND push_token = ?`, d.id, d.token); derr != nil {
			return derr
		}
		slog.Info("apns: device token no longer valid, deleted", "device", d.id, "reason", rej.Reason)
		return nil
	}
	return err
}
