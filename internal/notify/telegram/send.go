package telegram

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"smarthome/internal/notify"
)

// Deliver implements notify.Channel: the notification goes to the user's
// linked chat, as plain text. A user without a link is not an error. A chat
// the bot cannot write to (blocked, deleted) unlinks the user; transport
// errors and other refusals never do.
func (s *Service) Deliver(ctx context.Context, userID string, n notify.Delivered) error {
	token := s.currentToken()
	if token == "" {
		return nil
	}
	var chatID int64
	err := s.cfg.DB.QueryRowContext(ctx, `SELECT chat_id FROM telegram_links WHERE user_id = ?`, userID).Scan(&chatID)
	if err != nil {
		if isNoRows(err) {
			return nil
		}
		return err
	}
	err = s.send(ctx, token, chatID, formatMessage(n), n.Level == notify.LevelInfo)
	var ae *APIError
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrUnauthorized):
		s.mu.Lock()
		s.bad = true
		s.mu.Unlock()
		return err
	case errors.As(err, &ae) && chatGone(ae):
		bg := context.WithoutCancel(ctx)
		if _, derr := s.cfg.DB.ExecContext(bg, `DELETE FROM telegram_links WHERE user_id = ? AND chat_id = ?`, userID, chatID); derr != nil {
			slog.Warn("telegram: unlink", "err", derr)
		} else {
			slog.Info("telegram: chat unreachable, user unlinked", "user", userID, "code", ae.Code)
		}
	}
	return err
}

// chatGone: the bot may not (or no longer) write to that chat.
func chatGone(e *APIError) bool {
	switch e.Code {
	case http.StatusForbidden: // blocked by the user, user deactivated, bot kicked
		return true
	case http.StatusBadRequest:
		return strings.Contains(strings.ToLower(e.Description), "chat not found")
	}
	return false
}

func levelMark(level string) string {
	switch level {
	case notify.LevelCritical:
		return "🚨 "
	case notify.LevelWarning:
		return "⚠️ "
	}
	return "ℹ️ "
}

// formatMessage is plain text (the request carries no parse_mode), so
// nothing in the title or body is interpreted as markup.
func formatMessage(n notify.Delivered) string {
	var b strings.Builder
	b.WriteString(levelMark(n.Level))
	b.WriteString(truncate(n.Title, maxTitleRunes))
	if n.Count > 1 {
		fmt.Fprintf(&b, " (%d×)", n.Count)
	}
	if n.Body != "" {
		b.WriteString("\n\n")
		b.WriteString(truncate(n.Body, maxBodyRunes))
	}
	return b.String()
}

// send posts one message. Info messages are silent (disable_notification);
// warning and critical ones make a sound. A 429 is retried after its
// retry_after if the context's deadline allows.
func (s *Service) send(ctx context.Context, token string, chatID int64, text string, silent bool) error {
	for attempt := 0; ; attempt++ {
		err := s.call(ctx, token, "sendMessage", map[string]any{
			"chat_id": chatID, "text": text, "disable_notification": silent,
		}, nil)
		var ae *APIError
		if !errors.As(err, &ae) || ae.Code != http.StatusTooManyRequests || attempt >= 2 {
			return err
		}
		d := min(max(ae.RetryAfter, time.Second), maxRetryWait)
		if dl, ok := ctx.Deadline(); ok && time.Until(dl) <= d {
			return err
		}
		if werr := s.cfg.Wait(ctx, d); werr != nil {
			return werr
		}
	}
}
