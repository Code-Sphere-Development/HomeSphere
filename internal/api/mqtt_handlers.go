package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/mqtt"
)

// MQTTBroker is what the API uses of the embedded MQTT broker
// (*mqtt.Broker).
type MQTTBroker interface {
	Accounts(ctx context.Context) ([]mqtt.Account, error)
	CreateAccount(ctx context.Context, username, password string, acl []mqtt.ACLRule) (mqtt.Account, error)
	UpdateAccount(ctx context.Context, id string, password *string, acl []mqtt.ACLRule) error
	DeleteAccount(ctx context.Context, id string) error
	LocalURL() string
	Connections() int
}

// mqttRoutes registers the MQTT endpoints below /admin (requireAdmin is
// applied by the caller).
func (s *server) mqttRoutes(r chi.Router) {
	r.Get("/mqtt/status", s.adminMQTTStatus)
	r.Get("/mqtt/accounts", s.adminListMQTTAccounts)
	r.Post("/mqtt/accounts", s.adminCreateMQTTAccount)
	r.Patch("/mqtt/accounts/{id}", s.adminPatchMQTTAccount)
	r.Delete("/mqtt/accounts/{id}", s.adminDeleteMQTTAccount)
}

// mqttAccountView never carries the password (or its hash).
type mqttAccountView struct {
	ID        string         `json:"id"`
	Username  string         `json:"username"`
	ACL       []mqtt.ACLRule `json:"acl"`
	CreatedAt time.Time      `json:"created_at"`
}

func viewMQTTAccount(a mqtt.Account) mqttAccountView {
	acl := a.ACL
	if acl == nil {
		acl = []mqtt.ACLRule{}
	}
	return mqttAccountView{ID: a.ID, Username: a.Username, ACL: acl, CreatedAt: a.CreatedAt}
}

func (s *server) adminMQTTStatus(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	enabled, err := s.deps.Settings.GetBool(ctx, mqtt.SettingEnabled)
	if err != nil {
		internalError(w, r, err)
		return
	}
	lan, err := s.deps.Settings.GetBool(ctx, mqtt.SettingLANEnabled)
	if err != nil {
		internalError(w, r, err)
		return
	}
	port, err := s.deps.Settings.GetInt(ctx, mqtt.SettingLANPort)
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled": enabled, "local_url": s.deps.MQTT.LocalURL(),
		"lan_enabled": lan, "lan_port": port, "connections": s.deps.MQTT.Connections(),
	})
}

func (s *server) adminListMQTTAccounts(w http.ResponseWriter, r *http.Request) {
	list, err := s.deps.MQTT.Accounts(r.Context()) // sorted by username (broker)
	if err != nil {
		internalError(w, r, err)
		return
	}
	out := struct {
		Accounts []mqttAccountView `json:"accounts"`
	}{Accounts: make([]mqttAccountView, 0, len(list))}
	for _, a := range list {
		out.Accounts = append(out.Accounts, viewMQTTAccount(a))
	}
	writeJSON(w, http.StatusOK, out)
}

// mqttError answers a failure of an account operation: the broker's
// validation reasons are shown, anything else is an internal error.
func mqttError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, mqtt.ErrNotFound):
		notFound(w, r)
	case errors.Is(err, mqtt.ErrDuplicate):
		writeError(w, http.StatusConflict, CodeConflict, "username taken")
	case errors.Is(err, mqtt.ErrInvalid):
		invalidInput(w, strings.TrimPrefix(err.Error(), mqtt.ErrInvalid.Error()+": "))
	default:
		internalError(w, r, err)
	}
}

func (s *server) adminCreateMQTTAccount(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string         `json:"username"`
		Password string         `json:"password"`
		ACL      []mqtt.ACLRule `json:"acl"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	a, err := s.deps.MQTT.CreateAccount(r.Context(), req.Username, req.Password, req.ACL)
	if err != nil {
		mqttError(w, r, err)
		return
	}
	s.recordAdmin(r, "mqtt.account.create", "mqtt_account", a.ID, a.Username, map[string]any{"acl": viewMQTTAccount(a).ACL})
	writeJSON(w, http.StatusCreated, viewMQTTAccount(a))
}

func (s *server) adminPatchMQTTAccount(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Password *string         `json:"password"`
		ACL      *[]mqtt.ACLRule `json:"acl"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Password == nil && req.ACL == nil {
		invalidInput(w, "nothing to change")
		return
	}
	var acl []mqtt.ACLRule
	if req.ACL != nil {
		acl = append([]mqtt.ACLRule{}, *req.ACL...) // non-nil: replaces the ACL
	}
	id := chi.URLParam(r, "id")
	if err := s.deps.MQTT.UpdateAccount(r.Context(), id, req.Password, acl); err != nil {
		mqttError(w, r, err)
		return
	}
	a, ok := s.mqttAccountByID(w, r, id)
	if !ok {
		return
	}
	details := map[string]any{"password_changed": req.Password != nil}
	if req.ACL != nil {
		details["acl"] = viewMQTTAccount(a).ACL
	}
	s.recordAdmin(r, "mqtt.account.update", "mqtt_account", a.ID, a.Username, details)
	writeJSON(w, http.StatusOK, viewMQTTAccount(a))
}

func (s *server) mqttAccountByID(w http.ResponseWriter, r *http.Request, id string) (mqtt.Account, bool) {
	list, err := s.deps.MQTT.Accounts(r.Context())
	if err != nil {
		internalError(w, r, err)
		return mqtt.Account{}, false
	}
	for _, a := range list {
		if a.ID == id {
			return a, true
		}
	}
	notFound(w, r)
	return mqtt.Account{}, false
}

func (s *server) adminDeleteMQTTAccount(w http.ResponseWriter, r *http.Request) {
	a, ok := s.mqttAccountByID(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	if err := s.deps.MQTT.DeleteAccount(r.Context(), a.ID); err != nil {
		mqttError(w, r, err)
		return
	}
	s.recordAdmin(r, "mqtt.account.delete", "mqtt_account", a.ID, a.Username, nil)
	w.WriteHeader(http.StatusNoContent)
}
