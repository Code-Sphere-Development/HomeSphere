package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/notify/telegram"
)

// Telegram (Spec TP4 §7): a user links their own private chat with the bot
// by a one-time code and unlinks it; an administrator sets the bot token.
// The token is never returned: only whether it is configured.

// telegramRoutes registers the endpoints below /me (sessions only). Telegram
// is per user, not per device: signing out or revoking a client leaves the
// link alone.
func (s *server) telegramRoutes(r chi.Router) {
	r.Get("/me/telegram", s.getMyTelegram)
	// Its own bucket: issuing codes is not a sign-in attempt.
	r.With(s.rateLimitUser("telegram")).Post("/me/telegram/link", s.linkMyTelegram)
	r.Delete("/me/telegram", s.unlinkMyTelegram)
}

// telegramAdminRoutes registers the endpoints below /admin.
func (s *server) telegramAdminRoutes(r chi.Router) {
	r.Get("/notify/telegram", s.adminGetTelegram)
	r.Put("/notify/telegram", s.adminPutTelegram)
	r.Delete("/notify/telegram", s.adminDeleteTelegram)
}

func (s *server) getMyTelegram(w http.ResponseWriter, r *http.Request) {
	l, err := s.deps.Telegram.GetLink(r.Context(), authFrom(r.Context()).user.ID)
	if err != nil {
		internalError(w, r, err)
		return
	}
	st := s.deps.Telegram.Status()
	out := map[string]any{"configured": st.Configured, "bot_username": st.BotUsername, "linked": l != nil, "linked_at": nil}
	if l != nil {
		out["linked_at"] = l.LinkedAt
	}
	writeJSON(w, http.StatusOK, out)
}

// linkMyTelegram issues the one-time code (the user sends it to the bot).
func (s *server) linkMyTelegram(w http.ResponseWriter, r *http.Request) {
	code, expires, err := s.deps.Telegram.CreateLinkCode(r.Context(), authFrom(r.Context()).user.ID)
	switch {
	case errors.Is(err, telegram.ErrNotConfigured):
		writeError(w, http.StatusConflict, CodeConflict, "telegram bot is not configured")
	case errors.Is(err, telegram.ErrTokenInvalid):
		writeError(w, http.StatusConflict, CodeTelegramTokenInvalid, "telegram rejected the bot token")
	case err != nil:
		internalError(w, r, err)
	default:
		writeJSON(w, http.StatusCreated, map[string]any{"code": code, "expires_at": expires.UTC().Format(time.RFC3339),
			"bot_username": s.deps.Telegram.Status().BotUsername})
	}
}

func (s *server) unlinkMyTelegram(w http.ResponseWriter, r *http.Request) {
	if _, err := s.deps.Telegram.Unlink(r.Context(), authFrom(r.Context()).user.ID); err != nil {
		internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) adminTelegramStatus() map[string]any {
	st := s.deps.Telegram.Status()
	return map[string]any{"configured": st.Configured, "bot_username": st.BotUsername, "token_invalid": st.TokenInvalid}
}

func (s *server) adminGetTelegram(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.adminTelegramStatus())
}

// adminPutTelegram sets the bot token (write-only: the response says only
// that it is configured, the audit entry never holds it).
func (s *server) adminPutTelegram(w http.ResponseWriter, r *http.Request) {
	var req struct {
		BotToken string `json:"bot_token"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	switch err := s.deps.Telegram.SetToken(r.Context(), req.BotToken); {
	case errors.Is(err, telegram.ErrInvalidToken):
		invalidInput(w, "bot_token must look like 123456:ABC-DEF... (from @BotFather)")
	case err != nil:
		internalError(w, r, err)
	default:
		s.recordAdmin(r, "notify.telegram_token_set", "setting", "notify.telegram", "", nil)
		writeJSON(w, http.StatusOK, s.adminTelegramStatus())
	}
}

func (s *server) adminDeleteTelegram(w http.ResponseWriter, r *http.Request) {
	if err := s.deps.Telegram.ClearToken(r.Context()); err != nil {
		internalError(w, r, err)
		return
	}
	s.recordAdmin(r, "notify.telegram_token_cleared", "setting", "notify.telegram", "", nil)
	w.WriteHeader(http.StatusNoContent)
}
