// Package alexa delivers notifications to Amazon Alexa through the "Notify
// Me" skill: every user enables the skill, receives an access code by mail
// and links it here; a notification then appears on their Alexa devices
// (yellow ring). The access code is sealed; messages pass through the
// skill provider's service.
package alexa

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"smarthome/internal/notify"
	"smarthome/internal/secrets"
	"smarthome/internal/store"
)

// Name is the channel name.
const Name = "alexa"

// APIURL is the Notify Me endpoint.
const APIURL = "https://api.notifymyecho.com/v1/NotifyMe"

const (
	sendTimeout = 15 * time.Second
	maxText     = 1000
)

// ErrInvalid: the access code is not usable.
var ErrInvalid = errors.New("alexa: invalid access code")

// Service is the Alexa channel.
type Service struct {
	db     *store.DB
	box    *secrets.Box
	client *http.Client
	apiURL string
	now    func() time.Time
}

// New returns the service.
func New(db *store.DB, box *secrets.Box) *Service {
	return &Service{db: db, box: box, client: &http.Client{Timeout: sendTimeout}, apiURL: APIURL, now: time.Now}
}

// Name implements notify.Channel.
func (s *Service) Name() string { return Name }

func (s *Service) send(ctx context.Context, code, text string) error {
	if utf8.RuneCountInString(text) > maxText {
		text = string([]rune(text)[:maxText-1]) + "…"
	}
	body, _ := json.Marshal(map[string]string{"notification": text, "accessCode": code})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.apiURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode/100 == 2:
		return nil
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusBadRequest:
		return fmt.Errorf("%w (HTTP %d)", ErrInvalid, resp.StatusCode)
	default:
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return fmt.Errorf("alexa: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
}

// Link checks the access code with a test notification and stores it.
func (s *Service) Link(ctx context.Context, userID, code string) (time.Time, error) {
	code = strings.TrimSpace(code)
	if code == "" || len(code) > 200 || strings.ContainsAny(code, " \t\r\n") {
		return time.Time{}, ErrInvalid
	}
	if err := s.send(ctx, code, "HomeSphere ist jetzt mit Alexa verbunden."); err != nil {
		return time.Time{}, err
	}
	sealed, err := s.box.Seal([]byte(code))
	if err != nil {
		return time.Time{}, err
	}
	now := s.now()
	_, err = s.db.ExecContext(ctx, `INSERT INTO alexa_links(user_id, code_sealed, linked_at) VALUES (?,?,?)
		ON CONFLICT(user_id) DO UPDATE SET code_sealed = excluded.code_sealed, linked_at = excluded.linked_at`,
		userID, sealed, store.FormatTime(now))
	return now, err
}

// LinkedAt returns when the user linked Alexa (nil if not).
func (s *Service) LinkedAt(ctx context.Context, userID string) (*time.Time, error) {
	var at string
	err := s.db.QueryRowContext(ctx, `SELECT linked_at FROM alexa_links WHERE user_id = ?`, userID).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	t, err := store.ParseTime(at)
	return &t, err
}

// Unlink forgets the user's access code.
func (s *Service) Unlink(ctx context.Context, userID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM alexa_links WHERE user_id = ?`, userID)
	return err
}

// Deliver implements notify.Channel. A code the skill no longer accepts
// unlinks the user.
func (s *Service) Deliver(ctx context.Context, userID string, n notify.Delivered) error {
	var sealed string
	err := s.db.QueryRowContext(ctx, `SELECT code_sealed FROM alexa_links WHERE user_id = ?`, userID).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	code, err := s.box.Open(sealed)
	if err != nil {
		return err
	}
	text := n.Title
	if n.Body != "" {
		text += ". " + n.Body
	}
	err = s.send(ctx, string(code), text)
	if errors.Is(err, ErrInvalid) {
		_ = s.Unlink(context.WithoutCancel(ctx), userID)
	}
	return err
}
