package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/notify/webpush"
)

// Web Push (Spec TP4 §7): a browser registers its push subscription for the
// signed-in user's client; a user sees, tests and deletes only their own.

// pushRoutes registers the endpoints below /me (sessions only).
func (s *server) pushRoutes(r chi.Router) {
	r.Get("/me/push-subscriptions", s.listMyPushSubscriptions)
	// A bucket per user: these are no sign-in attempts.
	r.With(s.rateLimitUser("push")).Post("/me/push-subscriptions", s.createMyPushSubscription)
	r.Delete("/me/push-subscriptions/{id}", s.deleteMyPushSubscription)
	r.With(s.rateLimitUser("push")).Post("/me/push-subscriptions/{id}/test", s.testMyPushSubscription)
}

// pushView is a subscription as the API shows it. The endpoint is the
// owner's own (the page matches it with its browser's subscription); the
// keys are never returned.
type pushView struct {
	ID        string     `json:"id"`
	ClientID  string     `json:"client_id"`
	Endpoint  string     `json:"endpoint"`
	CreatedAt time.Time  `json:"created_at"`
	LastOKAt  *time.Time `json:"last_ok_at"`
	Failures  int        `json:"failures"`
}

func viewPush(s webpush.Subscription) pushView {
	return pushView{ID: s.ID, ClientID: s.ClientID, Endpoint: s.Endpoint, CreatedAt: s.CreatedAt, LastOKAt: s.LastOKAt, Failures: s.Failures}
}

// getVAPIDKey serves the application server key every signed-in actor needs
// to subscribe.
func (s *server) getVAPIDKey(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"public_key": s.deps.Push.PublicKey(), "contact_configured": s.deps.Push.ContactConfigured()})
}

// listMyPushSubscriptions: oldest first.
func (s *server) listMyPushSubscriptions(w http.ResponseWriter, r *http.Request) {
	subs, err := s.deps.Push.List(r.Context(), authFrom(r.Context()).user.ID)
	if err != nil {
		internalError(w, r, err)
		return
	}
	out := make([]pushView, len(subs))
	for i, sub := range subs {
		out[i] = viewPush(sub)
	}
	writeJSON(w, http.StatusOK, map[string]any{"subscriptions": out})
}

// createMyPushSubscription takes the browser's PushSubscription as JSON
// ({endpoint, keys: {p256dh, auth}}); the client is the session's.
func (s *server) createMyPushSubscription(w http.ResponseWriter, r *http.Request) {
	a := authFrom(r.Context())
	var req struct {
		Endpoint string `json:"endpoint"`
		Keys     struct {
			P256dh string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	sub, err := s.deps.Push.Subscribe(r.Context(), a.user.ID, a.session.ClientID, req.Endpoint, req.Keys.P256dh, req.Keys.Auth)
	switch {
	case errors.Is(err, webpush.ErrInvalid):
		// The reason (unresolvable, blocked address, ...) stays in the log:
		// the response must not let a user probe the core's network.
		slog.Info("api: push subscription refused", "user", a.user.ID, "reason", err)
		invalidInput(w, "invalid push subscription: https endpoint of a push service and valid keys required")
	case errors.Is(err, webpush.ErrConflict):
		writeError(w, http.StatusConflict, CodeConflict, "push endpoint already registered")
	case errors.Is(err, webpush.ErrLimit):
		writeError(w, http.StatusConflict, CodePushLimit, "too many push subscriptions")
	case err != nil:
		internalError(w, r, err)
	default:
		writeJSON(w, http.StatusCreated, viewPush(sub))
	}
}

func (s *server) deleteMyPushSubscription(w http.ResponseWriter, r *http.Request) {
	err := s.deps.Push.Delete(r.Context(), authFrom(r.Context()).user.ID, chi.URLParam(r, "id"))
	switch {
	case errors.Is(err, webpush.ErrNotFound):
		notFound(w, r)
	case err != nil:
		internalError(w, r, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// testMyPushSubscription sends a test push to the subscription. A push
// service that dropped it (404/410) leaves it deleted and answers 404; any
// other refusal is 502 push_failed.
func (s *server) testMyPushSubscription(w http.ResponseWriter, r *http.Request) {
	a := authFrom(r.Context())
	title, body := "HomeSphere", "Push-Benachrichtigungen funktionieren."
	if a.user.Locale == "en" {
		body = "Push notifications work."
	}
	err := s.deps.Push.SendTest(r.Context(), a.user.ID, chi.URLParam(r, "id"), title, body)
	switch {
	case errors.Is(err, webpush.ErrNotFound), errors.Is(err, webpush.ErrGone):
		notFound(w, r)
	case err != nil:
		writeError(w, http.StatusBadGateway, CodePushFailed, "the push service did not accept the message")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// dropPushTimeout bounds one attempt to delete a client's subscriptions.
const dropPushTimeout = 5 * time.Second

// dropPush removes the push subscriptions of a client that signed out or
// was revoked. It is not cancelled with the request (the client may hang
// up after its sign-out) and retries once; the error is the caller's to
// report (delivery skips revoked clients in any case).
func (s *server) dropPush(r *http.Request, clientID string) error {
	if s.deps.Push == nil || clientID == "" {
		return nil
	}
	base := context.WithoutCancel(r.Context())
	var err error
	for range 2 {
		ctx, cancel := context.WithTimeout(base, dropPushTimeout)
		_, err = s.deps.Push.DeleteForClient(ctx, clientID)
		cancel()
		if err == nil {
			return nil
		}
	}
	return err
}
