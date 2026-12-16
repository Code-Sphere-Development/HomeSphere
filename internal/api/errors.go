package api

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
)

// Error codes of API responses ({"error":{"code":…,"message":…}}).
const (
	CodeUnauthenticated      = "unauthenticated"
	CodeForbidden            = "forbidden"
	CodeNotFound             = "not_found"
	CodePluginNotFound       = "plugin_not_found"
	CodeMethodNotAllowed     = "method_not_allowed"
	CodeInvalidInput         = "invalid_input"
	CodeInvalidCredentials   = "invalid_credentials"
	CodeConfirmationRequired = "confirmation_required"
	CodePINInvalid           = "pin_invalid"
	CodeUnavailable          = "unavailable"
	CodeDeviceDisabled       = "device_disabled"
	CodeAccountLocked        = "account_locked"
	CodeTOTPRequired         = "totp_required"
	CodeTOTPEnrollment       = "totp_enrollment_required"
	CodeInviteInvalid        = "invite_invalid"
	CodeTOTPAlreadyEnrolled  = "totp_already_enrolled"
	CodeRateLimited          = "rate_limited"
	CodeConflict             = "conflict"
	CodeEmailTaken           = "email_taken" // 409: address is already another user's (primary or additional)
	CodeHostNotAllowed       = "host_not_allowed"
	CodePluginError          = "plugin_error"
	CodeTimeout              = "timeout"
	CodeInvalidUpstream      = "invalid_upstream"
	CodeInvalidBackup        = "invalid_backup"
	CodeTooLarge             = "too_large"
	CodeInternal             = "internal"
	// CodePushFailed: a push service refused or could not be reached.
	CodePushFailed = "push_failed"
	// CodePushLimit: the user has the maximum number of push subscriptions.
	CodePushLimit = "push_limit"
	// CodeTelegramTokenInvalid: Telegram rejected the bot token; no link
	// code is issued until an administrator sets a valid one.
	CodeTelegramTokenInvalid = "telegram_token_invalid"
	// CodeStreamUnavailable: camera live video cannot be served (go2rtc
	// missing or not running); the client shows snapshots instead.
	CodeStreamUnavailable = "stream_unavailable"
	// Group membership errors (400): no member, a member that cannot be in
	// a group (unknown, duplicate, not switchable), a cycle.
	CodeGroupEmpty         = "group_empty"
	CodeGroupMemberInvalid = "group_member_invalid"
	CodeGroupCycle         = "group_cycle"
	// Primary zone: it needs a location (400) and cannot be deleted (409).
	CodeZonePrimaryPlace  = "zone_primary_place"
	CodeZonePrimaryDelete = "zone_primary_delete"
)

// maxBodyBytes bounds JSON request bodies.
const maxBodyBytes = 1 << 20

type errorBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// writeJSON writes v with status. API responses are never cached.
func writeJSON(w http.ResponseWriter, status int, v any) {
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Debug("api: write response", "err", err)
	}
}

// writeError writes an error response. message is English and must not
// carry internal details.
func writeError(w http.ResponseWriter, status int, code, message string) {
	var b errorBody
	b.Error.Code, b.Error.Message = code, message
	writeJSON(w, status, b)
}

// routePattern is the route the request matched ("/api/v1/auth/invite/{token}"),
// for logs: the raw path may carry secrets (invitation tokens). Before
// routing it is whatever prefix has matched so far.
func routePattern(r *http.Request) string {
	if rctx := chi.RouteContext(r.Context()); rctx != nil {
		if p := rctx.RoutePattern(); p != "" {
			return p
		}
	}
	return "(unrouted)"
}

// internalError logs err and answers 500 without revealing it.
func internalError(w http.ResponseWriter, r *http.Request, err error) {
	slog.Error("api: internal error", "method", r.Method, "route", routePattern(r), "err", err)
	writeError(w, http.StatusInternalServerError, CodeInternal, "internal error")
}

func notFound(w http.ResponseWriter, _ *http.Request) {
	writeError(w, http.StatusNotFound, CodeNotFound, "not found")
}

func methodNotAllowed(w http.ResponseWriter, _ *http.Request) {
	writeError(w, http.StatusMethodNotAllowed, CodeMethodNotAllowed, "method not allowed")
}

func invalidInput(w http.ResponseWriter, message string) {
	writeError(w, http.StatusBadRequest, CodeInvalidInput, message)
}

// decodeJSON decodes the request body into dst; unknown fields, trailing
// data and oversized bodies are invalid. On failure it has written the 400
// response and returns false.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		msg := "invalid JSON body"
		var maxErr *http.MaxBytesError
		switch {
		case errors.As(err, &maxErr):
			msg = "request body too large"
		case errors.Is(err, io.EOF):
			msg = "request body required"
		case strings.HasPrefix(err.Error(), "json: unknown field "):
			msg = "unknown field " + strings.TrimPrefix(err.Error(), "json: unknown field ")
		}
		invalidInput(w, msg)
		return false
	}
	if dec.More() {
		invalidInput(w, "invalid JSON body")
		return false
	}
	return true
}
