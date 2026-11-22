package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// maxResponse bounds every Bot API response read.
const maxResponse = 1 << 20

// ProductionBaseURL is the Bot API; only tests use another.
const ProductionBaseURL = "https://api.telegram.org"

// Errors of the Bot API.
var (
	// ErrUnauthorized: the bot token is wrong or revoked (401).
	ErrUnauthorized = errors.New("telegram: bot token rejected")
)

// APIError is a refusal by the Bot API ("ok": false).
type APIError struct {
	Method      string
	Code        int
	Description string
	RetryAfter  time.Duration
}

func (e *APIError) Error() string {
	return fmt.Sprintf("telegram: %s: %d %s", e.Method, e.Code, e.Description)
}

type apiResponse struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	ErrorCode   int             `json:"error_code"`
	Description string          `json:"description"`
	Parameters  struct {
		RetryAfter int `json:"retry_after"`
	} `json:"parameters"`
}

type update struct {
	UpdateID int64 `json:"update_id"`
	Message  *struct {
		Text string `json:"text"`
		Chat struct {
			ID   int64  `json:"id"`
			Type string `json:"type"`
		} `json:"chat"`
	} `json:"message"`
}

// redact removes the token from an error's text. The Bot API puts the token
// in the URL, and Go's transport errors quote URLs.
func redact(err error, token string) error {
	if err == nil {
		return nil
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err // never the request URL
	}
	if token != "" && strings.Contains(err.Error(), token) {
		return errors.New(strings.ReplaceAll(err.Error(), token, "***"))
	}
	return err
}

// call posts params as JSON to method and decodes the result into out
// (nil: ignored). Errors never contain the token.
func (s *Service) call(ctx context.Context, token, method string, params, out any) error {
	body, err := json.Marshal(params)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.BaseURL+"/bot"+token+"/"+method, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("telegram: %s: %w", method, redact(err, token))
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.cfg.Client.Do(req)
	if err != nil {
		return fmt.Errorf("telegram: %s: %w", method, redact(err, token))
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse))
	if err != nil {
		return fmt.Errorf("telegram: %s: read response: %w", method, redact(err, token))
	}
	var ar apiResponse
	if err := json.Unmarshal(raw, &ar); err != nil {
		return fmt.Errorf("telegram: %s: status %d, unreadable response", method, resp.StatusCode)
	}
	if ar.OK {
		if out != nil {
			if err := json.Unmarshal(ar.Result, out); err != nil {
				return fmt.Errorf("telegram: %s: unreadable result", method)
			}
		}
		return nil
	}
	code := ar.ErrorCode
	if code == 0 {
		code = resp.StatusCode
	}
	if code == http.StatusUnauthorized {
		return fmt.Errorf("%w (%s)", ErrUnauthorized, method)
	}
	return &APIError{Method: method, Code: code, Description: truncate(ar.Description, 200),
		RetryAfter: time.Duration(ar.Parameters.RetryAfter) * time.Second}
}

func truncate(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}
