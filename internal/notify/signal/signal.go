// Package signal delivers notifications through Signal, using a
// self-hosted signal-cli-rest-api service (POST /v2/send). An administrator
// sets the service's address and the sending number; every user links
// their own number, confirmed by a code sent to it through Signal, so
// nobody can make HomeSphere message a number they do not own.
package signal

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"smarthome/internal/notify"
	"smarthome/internal/store"
)

// Name is the channel name.
const Name = "signal"

const (
	codeTTL     = 10 * time.Minute
	maxAttempts = 5
	sendTimeout = 15 * time.Second
)

var (
	// ErrNotConfigured: no Signal service is set.
	ErrNotConfigured = errors.New("signal: not configured")
	// ErrInvalid: an address or number is not usable.
	ErrInvalid = errors.New("signal: invalid input")
	// ErrNoPending: no confirmation is waiting (or it expired).
	ErrNoPending = errors.New("signal: no confirmation pending")
	// ErrWrongCode: the code does not match.
	ErrWrongCode = errors.New("signal: wrong code")
)

var numberRE = regexp.MustCompile(`^\+[1-9][0-9]{6,14}$`)

// Config is the Signal service.
type Config struct {
	APIURL string `json:"api_url"`
	Sender string `json:"sender"`
}

// Link is a user's confirmed number.
type Link struct {
	Number   string    `json:"number"`
	LinkedAt time.Time `json:"linked_at"`
}

// Service is the Signal channel.
type Service struct {
	db     *store.DB
	client *http.Client
	now    func() time.Time
}

// New returns the service.
func New(db *store.DB) *Service {
	return &Service{db: db, client: &http.Client{Timeout: sendTimeout}, now: time.Now}
}

// Name implements notify.Channel.
func (s *Service) Name() string { return Name }

// NormalizeNumber removes spaces, dashes and parentheses; the result must
// be E.164 (+491701234567).
func NormalizeNumber(raw string) (string, error) {
	n := strings.NewReplacer(" ", "", "-", "", "(", "", ")", "", "/", "").Replace(strings.TrimSpace(raw))
	if strings.HasPrefix(n, "00") {
		n = "+" + n[2:]
	}
	if !numberRE.MatchString(n) {
		return "", fmt.Errorf("%w: phone number in international form (+49…)", ErrInvalid)
	}
	return n, nil
}

// GetConfig returns the service (ErrNotConfigured if none).
func (s *Service) GetConfig(ctx context.Context) (Config, error) {
	var c Config
	err := s.db.QueryRowContext(ctx, `SELECT api_url, sender FROM signal_config WHERE id = 1`).Scan(&c.APIURL, &c.Sender)
	if errors.Is(err, sql.ErrNoRows) {
		return Config{}, ErrNotConfigured
	}
	return c, err
}

// SetConfig stores the service.
func (s *Service) SetConfig(ctx context.Context, c Config) (Config, error) {
	u, err := url.Parse(strings.TrimSpace(c.APIURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" {
		return Config{}, fmt.Errorf("%w: the http(s) address of signal-cli-rest-api", ErrInvalid)
	}
	sender, err := NormalizeNumber(c.Sender)
	if err != nil {
		return Config{}, err
	}
	c = Config{APIURL: strings.TrimSuffix(u.String(), "/"), Sender: sender}
	_, err = s.db.ExecContext(ctx, `INSERT INTO signal_config(id, api_url, sender) VALUES (1, ?, ?)
		ON CONFLICT(id) DO UPDATE SET api_url = excluded.api_url, sender = excluded.sender`, c.APIURL, c.Sender)
	return c, err
}

// DeleteConfig removes the service (links stay for a later one).
func (s *Service) DeleteConfig(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM signal_config WHERE id = 1`)
	return err
}

// send posts a message to one number.
func (s *Service) send(ctx context.Context, c Config, number, text string) error {
	body, _ := json.Marshal(map[string]any{"message": text, "number": c.Sender, "recipients": []string{number}})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.APIURL+"/v2/send", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return fmt.Errorf("signal: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}

// Deliver implements notify.Channel: to the user's confirmed number, as
// plain text. Without a service or a link nothing happens.
func (s *Service) Deliver(ctx context.Context, userID string, n notify.Delivered) error {
	c, err := s.GetConfig(ctx)
	if errors.Is(err, ErrNotConfigured) {
		return nil
	}
	if err != nil {
		return err
	}
	l, err := s.GetLink(ctx, userID)
	if err != nil || l == nil {
		return err
	}
	return s.send(ctx, c, l.Number, format(n))
}

func format(n notify.Delivered) string {
	prefix := map[string]string{notify.LevelWarning: "⚠️ ", notify.LevelCritical: "🚨 "}[n.Level]
	text := prefix + n.Title
	if n.Body != "" {
		text += "\n" + n.Body
	}
	if n.Repeat > 0 {
		text += fmt.Sprintf("\n(%d. Erinnerung)", n.Repeat)
	}
	return text
}

// GetLink returns the user's confirmed number (nil if none).
func (s *Service) GetLink(ctx context.Context, userID string) (*Link, error) {
	var l Link
	var at string
	err := s.db.QueryRowContext(ctx, `SELECT number, linked_at FROM signal_links WHERE user_id = ?`, userID).Scan(&l.Number, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	l.LinkedAt, _ = store.ParseTime(at)
	return &l, nil
}

func hashCode(userID, number, code string) string {
	h := sha256.Sum256([]byte(userID + "\x00" + number + "\x00" + code))
	return hex.EncodeToString(h[:])
}

// StartLink sends a confirmation code to number through Signal; ConfirmLink
// with that code links it. A new start replaces a pending one.
func (s *Service) StartLink(ctx context.Context, userID, raw string) (time.Time, error) {
	c, err := s.GetConfig(ctx)
	if err != nil {
		return time.Time{}, err
	}
	number, err := NormalizeNumber(raw)
	if err != nil {
		return time.Time{}, err
	}
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return time.Time{}, err
	}
	code := fmt.Sprintf("%06d", n.Int64())
	expires := s.now().Add(codeTTL)
	if _, err := s.db.ExecContext(ctx, `INSERT INTO signal_pending(user_id, number, code_hash, expires_at, attempts) VALUES (?,?,?,?,0)
		ON CONFLICT(user_id) DO UPDATE SET number = excluded.number, code_hash = excluded.code_hash,
			expires_at = excluded.expires_at, attempts = 0`, userID, number, hashCode(userID, number, code), store.FormatTime(expires)); err != nil {
		return time.Time{}, err
	}
	if err := s.send(ctx, c, number, "HomeSphere: Dein Bestätigungscode ist "+code+" (10 Minuten gültig)."); err != nil {
		_, _ = s.db.ExecContext(context.WithoutCancel(ctx), `DELETE FROM signal_pending WHERE user_id = ?`, userID)
		return time.Time{}, err
	}
	return expires, nil
}

// ConfirmLink links the pending number if code matches (at most
// maxAttempts tries, within codeTTL).
func (s *Service) ConfirmLink(ctx context.Context, userID, code string) (*Link, error) {
	var number, hash, expires string
	var attempts int
	err := s.db.QueryRowContext(ctx, `SELECT number, code_hash, expires_at, attempts FROM signal_pending WHERE user_id = ?`, userID).
		Scan(&number, &hash, &expires, &attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNoPending
	}
	if err != nil {
		return nil, err
	}
	exp, _ := store.ParseTime(expires)
	if attempts >= maxAttempts || s.now().After(exp) {
		_, _ = s.db.ExecContext(ctx, `DELETE FROM signal_pending WHERE user_id = ?`, userID)
		return nil, ErrNoPending
	}
	if subtle.ConstantTimeCompare([]byte(hashCode(userID, number, strings.TrimSpace(code))), []byte(hash)) != 1 {
		_, _ = s.db.ExecContext(ctx, `UPDATE signal_pending SET attempts = attempts + 1 WHERE user_id = ?`, userID)
		return nil, ErrWrongCode
	}
	now := s.now()
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM signal_pending WHERE user_id = ?`, userID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO signal_links(user_id, number, linked_at) VALUES (?,?,?)
			ON CONFLICT(user_id) DO UPDATE SET number = excluded.number, linked_at = excluded.linked_at`, userID, number, store.FormatTime(now))
		return err
	})
	if err != nil {
		return nil, err
	}
	return &Link{Number: number, LinkedAt: now}, nil
}

// Unlink removes the user's number and any pending confirmation.
func (s *Service) Unlink(ctx context.Context, userID string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM signal_pending WHERE user_id = ?`, userID); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM signal_links WHERE user_id = ?`, userID)
	return err
}
