package telegram

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"
)

// poll is the long-poll loop for one token; it ends with ctx, or when the
// token is rejected (401: a bad token cannot get better by retrying).
func (s *Service) poll(ctx context.Context, token string, done chan struct{}) {
	defer close(done)
	attempt := 0
	for ctx.Err() == nil {
		started := s.cfg.Now()
		n, err := s.pollOnce(ctx, token)
		switch {
		case err == nil:
			attempt = 0
			if n == 0 && s.cfg.Now().Sub(started) < 200*time.Millisecond {
				// An answer that came at once without updates is no long
				// poll (a misbehaving proxy): do not spin.
				if s.cfg.Wait(ctx, time.Second) != nil {
					return
				}
			}
			continue
		case ctx.Err() != nil:
			return
		case errors.Is(err, ErrUnauthorized):
			s.mu.Lock()
			s.bad = true
			s.mu.Unlock()
			slog.Error("telegram: the Bot API rejected the bot token; polling stopped, set a valid token")
			return
		}
		d := s.backoff(attempt)
		attempt++
		slog.Warn("telegram: polling failed", "err", err, "retry_in", d)
		if s.cfg.Wait(ctx, d) != nil {
			return
		}
	}
}

// pollLimit is how many updates one getUpdates returns at most: a batch of
// long messages stays well below maxResponse, so polling never stalls on a
// response it cannot read.
const pollLimit = 10

// pollOnce fetches and handles one batch of updates; it returns their count.
func (s *Service) pollOnce(ctx context.Context, token string) (int, error) {
	if s.Status().BotUsername == "" {
		var me struct {
			Username string `json:"username"`
		}
		cctx, cancel := context.WithTimeout(ctx, SendTimeout)
		err := s.call(cctx, token, "getMe", struct{}{}, &me)
		cancel()
		if err != nil {
			return 0, err
		}
		s.mu.Lock()
		s.user = me.Username
		s.mu.Unlock()
	}
	var offset int64
	if err := s.cfg.DB.QueryRowContext(ctx, `SELECT update_offset FROM telegram_config WHERE id = 1`).Scan(&offset); err != nil {
		return 0, err
	}
	var updates []update
	cctx, cancel := context.WithTimeout(ctx, PollSeconds*time.Second+SendTimeout)
	err := s.call(cctx, token, "getUpdates", map[string]any{
		"offset": offset, "limit": pollLimit, "timeout": PollSeconds, "allowed_updates": []string{"message"},
	}, &updates)
	cancel()
	if err != nil {
		return 0, err
	}
	next := offset
	for _, u := range updates {
		s.handle(ctx, token, u)
		if u.UpdateID+1 > next {
			next = u.UpdateID + 1
		}
	}
	if next != offset {
		// Compare-and-set: a token set meanwhile reset the offset, which
		// must not be overwritten with the old bot's.
		if _, err := s.cfg.DB.ExecContext(ctx, `UPDATE telegram_config SET update_offset = ? WHERE id = 1 AND update_offset = ?`,
			next, offset); err != nil {
			return len(updates), err
		}
	}
	return len(updates), nil
}

// codeFromText extracts the link code of "/start CODE", "/start@bot CODE" or
// a bare "CODE".
func codeFromText(text string) (string, bool) {
	f := strings.Fields(text)
	switch {
	case len(f) == 2 && (f[0] == "/start" || strings.HasPrefix(f[0], "/start@")):
		return normalizeCode(f[1])
	case len(f) == 1 && !strings.HasPrefix(f[0], "/"):
		return normalizeCode(f[0])
	}
	return "", false
}

// handle binds the chat of a message with a valid code. Only private
// chats count (a code posted in a group must not link the group). The bot
// answers only a successful link and is silent otherwise, so it cannot be
// used to probe codes.
func (s *Service) handle(ctx context.Context, token string, u update) {
	m := u.Message
	if m == nil || m.Chat.Type != "private" {
		return
	}
	code, ok := codeFromText(m.Text)
	if !ok {
		return
	}
	userID, bound, err := s.bind(ctx, m.Chat.ID, code)
	if err != nil {
		slog.Warn("telegram: link failed", "err", err)
		return
	}
	if !bound {
		return
	}
	slog.Info("telegram: chat linked", "user", userID)
	cctx, cancel := context.WithTimeout(ctx, SendTimeout)
	defer cancel()
	if err := s.send(cctx, token, m.Chat.ID, "HomeSphere: Benachrichtigungen sind jetzt mit diesem Chat verknüpft. / Notifications are now linked to this chat.", false); err != nil {
		slog.Warn("telegram: confirmation not sent", "err", err)
	}
}
