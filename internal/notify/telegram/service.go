// Package telegram is the Telegram channel of the notification system
// (Spec TP4 §7): a bot, whose token an administrator sets, sends the
// notifications of a user to the user's private chat with it. A user links
// the chat with a one-time code (valid CodeTTL) that they send to the bot;
// the core finds it by long polling getUpdates (no inbound port needed).
//
// Decisions:
//   - Messages are plain text (no parse_mode), so title and body cannot
//     inject formatting or links of their own.
//   - A chat already linked to another user is never rebound: the code is
//     consumed and the bot stays silent (a code must not take over a
//     chat that receives somebody else's notifications). Linking again as
//     the same user replaces the user's previous chat.
//   - The getUpdates offset is persisted, so a restart does not re-process
//     updates.
//   - The token is sealed in the database, never returned by any API and
//     never logged: every error from the HTTP client is stripped of the
//     request URL (which contains the token).
package telegram

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"log/slog"
	"math/big"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"smarthome/internal/health"
	"smarthome/internal/secrets"
	"smarthome/internal/store"
)

// Limits and timing.
const (
	// CodeTTL is how long a link code is valid.
	CodeTTL = 10 * time.Minute
	// CodeLen is the length of a link code; its alphabet has 31 symbols
	// (about 50 bits), so guessing through the bot is hopeless within CodeTTL.
	CodeLen      = 10
	codeAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

	// PollSeconds is the long-poll timeout handed to getUpdates.
	PollSeconds = 30
	// SendTimeout bounds a single non-polling Bot API request.
	SendTimeout = 10 * time.Second

	backoffBase = time.Second
	backoffMax  = 5 * time.Minute
	// maxRetryWait caps the wait honoured for a 429 retry_after.
	maxRetryWait = 30 * time.Second
	closeTimeout = 5 * time.Second

	maxTitleRunes = 200
	maxBodyRunes  = 3500
)

// Errors.
var (
	// ErrNotConfigured: no bot token is set.
	ErrNotConfigured = errors.New("telegram: no bot token configured")
	// ErrInvalidToken: the token is not shaped like a bot token.
	ErrInvalidToken = errors.New("telegram: invalid bot token")
	// ErrTokenInvalid: the Bot API rejected the configured token; no chat
	// can be linked until a valid one is set.
	ErrTokenInvalid = errors.New("telegram: bot token rejected by the Bot API")
)

// tokenRe is the shape of a bot token: <bot id>:<secret>.
var tokenRe = regexp.MustCompile(`^[0-9]{3,20}:[A-Za-z0-9_-]{20,100}$`)

// Config configures a Service. DB and Box are required.
type Config struct {
	DB  *store.DB
	Box *secrets.Box
	// BaseURL is the Bot API; empty means ProductionBaseURL (tests inject a fake).
	BaseURL string
	Client  *http.Client
	Now     func() time.Time
	// Wait sleeps for d or until ctx ends (error); tests replace it.
	Wait func(ctx context.Context, d time.Duration) error
	// Jitter returns a value in [0,1) (tests replace it).
	Jitter func() float64
}

// Status is what the settings pages show.
type Status struct {
	Configured bool
	// BotUsername is known after getMe succeeded.
	BotUsername string
	// TokenInvalid: the Bot API rejected the token (polling stopped).
	TokenInvalid bool
}

// Service stores the links and delivers notifications; it is a
// notify.Channel.
type Service struct {
	cfg Config

	ctl    sync.Mutex // serializes reconfigure and Close
	mu     sync.Mutex // guards the fields below
	token  string
	user   string
	bad    bool
	cancel context.CancelFunc
	done   chan struct{}
	closed bool
}

// New returns a stopped Service; call Start.
func New(cfg Config) *Service {
	if cfg.BaseURL == "" {
		cfg.BaseURL = ProductionBaseURL
	}
	if cfg.Client == nil {
		cfg.Client = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Wait == nil {
		cfg.Wait = wait
	}
	if cfg.Jitter == nil {
		cfg.Jitter = func() float64 {
			n, err := rand.Int(rand.Reader, big.NewInt(1000))
			if err != nil {
				return 0.5
			}
			return float64(n.Int64()) / 1000
		}
	}
	return &Service{cfg: cfg}
}

func wait(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// backoff is the delay before retry number attempt (0-based): exponential
// from backoffBase to backoffMax, with jitter that takes off up to half.
func (s *Service) backoff(attempt int) time.Duration {
	d := backoffMax
	if attempt < 20 {
		if x := backoffBase << attempt; x < backoffMax {
			d = x
		}
	}
	return d/2 + time.Duration(float64(d/2)*s.cfg.Jitter())
}

// Name implements notify.Channel.
func (s *Service) Name() string { return "telegram" }

// Start loads the token and begins polling if one is configured.
func (s *Service) Start() error { return s.reconfigure() }

// Close stops polling; it waits at most closeTimeout.
func (s *Service) Close() {
	s.ctl.Lock()
	defer s.ctl.Unlock()
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.stop()
}

// stop cancels the poller and waits for it (bounded). Caller holds ctl.
func (s *Service) stop() {
	s.mu.Lock()
	cancel, done := s.cancel, s.done
	s.cancel, s.done = nil, nil
	s.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	select {
	case <-done:
	case <-time.After(closeTimeout):
		slog.Warn("telegram: poller did not stop in time")
	}
}

// reconfigure restarts polling for the stored token (or stops it).
func (s *Service) reconfigure() error {
	s.ctl.Lock()
	defer s.ctl.Unlock()
	s.stop()
	token, err := s.loadToken(context.Background())
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.token, s.user, s.bad = token, "", false
	if token == "" {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	s.cancel, s.done = cancel, done
	go s.poll(ctx, token, done)
	return nil
}

func (s *Service) loadToken(ctx context.Context) (string, error) {
	var sealed string
	err := s.cfg.DB.QueryRowContext(ctx, `SELECT token_sealed FROM telegram_config WHERE id = 1`).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	raw, err := s.cfg.Box.Open(sealed)
	if err != nil {
		// A database restored without its secret key: as good as unset.
		slog.Warn("telegram: stored bot token unreadable, ignoring it; set the token again")
		return "", nil
	}
	return string(raw), nil
}

// SetToken stores the bot token (sealed) and restarts polling with it. A
// different token drops the update offset (offsets are per bot).
func (s *Service) SetToken(ctx context.Context, token string) error {
	token = strings.TrimSpace(token)
	if !tokenRe.MatchString(token) {
		return ErrInvalidToken
	}
	sealed, err := s.cfg.Box.Seal([]byte(token))
	if err != nil {
		return err
	}
	if _, err := s.cfg.DB.ExecContext(ctx, `INSERT INTO telegram_config(id, token_sealed, update_offset) VALUES (1, ?, 0)
		ON CONFLICT(id) DO UPDATE SET token_sealed = excluded.token_sealed, update_offset = 0`, sealed); err != nil {
		return err
	}
	return s.reconfigure()
}

// ClearToken removes the token; polling stops, links stay (they work again
// with a token for the same bot).
func (s *Service) ClearToken(ctx context.Context) error {
	if _, err := s.cfg.DB.ExecContext(ctx, `DELETE FROM telegram_config WHERE id = 1`); err != nil {
		return err
	}
	return s.reconfigure()
}

// Status reports the configuration; it never includes the token.
func (s *Service) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Status{Configured: s.token != "", BotUsername: s.user, TokenInvalid: s.bad}
}

// KindTokenInvalid is the health problem raised while the Bot API rejects
// the token; it clears when a valid token is set (or the token is removed).
const KindTokenInvalid = "notify_telegram_token_invalid"

// Problems implements health.ProblemSource. The problem is a platform
// problem: administrators see it.
func (s *Service) Problems(context.Context) []health.Problem {
	if !s.Status().TokenInvalid {
		return nil
	}
	return []health.Problem{{Kind: KindTokenInvalid, Severity: health.SeverityProblem}}
}

func (s *Service) currentToken() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.token
}

func hashCode(code string) string {
	h := sha256.Sum256([]byte(code))
	return hex.EncodeToString(h[:])
}

// normalizeCode upper-cases a code and drops spaces and dashes; ok is false
// if it cannot be a code.
func normalizeCode(c string) (string, bool) {
	c = strings.ToUpper(strings.NewReplacer(" ", "", "-", "").Replace(c))
	if len(c) != CodeLen {
		return "", false
	}
	for _, r := range c {
		if !strings.ContainsRune(codeAlphabet, r) {
			return "", false
		}
	}
	return c, true
}

func newCode() (string, error) {
	b := make([]byte, CodeLen)
	max := big.NewInt(int64(len(codeAlphabet)))
	for i := range b {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		b[i] = codeAlphabet[n.Int64()]
	}
	return string(b), nil
}

// CreateLinkCode issues the user's one-time code (a previous one stops
// working). ErrNotConfigured without a token, ErrTokenInvalid while the
// Bot API rejects it (nobody would read the code).
func (s *Service) CreateLinkCode(ctx context.Context, userID string) (code string, expires time.Time, err error) {
	st := s.Status()
	if !st.Configured {
		return "", time.Time{}, ErrNotConfigured
	}
	if st.TokenInvalid {
		return "", time.Time{}, ErrTokenInvalid
	}
	if code, err = newCode(); err != nil {
		return "", time.Time{}, err
	}
	now := s.cfg.Now()
	expires = now.Add(CodeTTL)
	err = s.cfg.DB.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM telegram_link_codes WHERE expires_at <= ?`, store.FormatTime(now)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO telegram_link_codes(code_hash, user_id, expires_at) VALUES (?,?,?)
			ON CONFLICT(user_id) DO UPDATE SET code_hash = excluded.code_hash, expires_at = excluded.expires_at`,
			hashCode(code), userID, store.FormatTime(expires))
		return err
	})
	if err != nil {
		return "", time.Time{}, err
	}
	return code, expires, nil
}

// Link is a user's linked chat (the chat id stays inside).
type Link struct {
	LinkedAt time.Time
}

// GetLink returns the user's link, nil if none.
func (s *Service) GetLink(ctx context.Context, userID string) (*Link, error) {
	var at string
	err := s.cfg.DB.QueryRowContext(ctx, `SELECT linked_at FROM telegram_links WHERE user_id = ?`, userID).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	t, err := store.ParseTime(at)
	if err != nil {
		return nil, err
	}
	return &Link{LinkedAt: t}, nil
}

// Unlink removes the user's link and pending code; it reports whether a link existed.
func (s *Service) Unlink(ctx context.Context, userID string) (bool, error) {
	var had bool
	err := s.cfg.DB.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM telegram_link_codes WHERE user_id = ?`, userID); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM telegram_links WHERE user_id = ?`, userID)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		had = n > 0
		return nil
	})
	return had, err
}

// bind consumes the code and links chatID to its user. It reports the user
// and whether the chat was bound (false: unknown, expired or used code, or
// a chat that belongs to another user; the code is consumed in the last
// two cases).
func (s *Service) bind(ctx context.Context, chatID int64, code string) (string, bool, error) {
	var userID string
	bound := false
	err := s.cfg.DB.Tx(ctx, func(tx *sql.Tx) error {
		bound = false // the transaction may run again
		var exp string
		err := tx.QueryRowContext(ctx, `DELETE FROM telegram_link_codes WHERE code_hash = ? RETURNING user_id, expires_at`,
			hashCode(code)).Scan(&userID, &exp)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		at, err := store.ParseTime(exp)
		if err != nil || !at.After(s.cfg.Now()) {
			return nil
		}
		var owner string
		switch err := tx.QueryRowContext(ctx, `SELECT user_id FROM telegram_links WHERE chat_id = ?`, chatID).Scan(&owner); {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return err
		case owner != userID:
			return nil // never take over a chat of another user
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO telegram_links(user_id, chat_id, linked_at) VALUES (?,?,?)
			ON CONFLICT(user_id) DO UPDATE SET chat_id = excluded.chat_id, linked_at = excluded.linked_at`,
			userID, chatID, store.FormatTime(s.cfg.Now())); err != nil {
			return err
		}
		bound = true
		return nil
	})
	return userID, bound, err
}

func isNoRows(err error) bool { return errors.Is(err, sql.ErrNoRows) }
