package api

import (
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/selfupdate"
	"smarthome/internal/version"
)

// CodeNoAgent: the host's update service is not installed (nothing would
// pick up a request).
const CodeNoAgent = "no_agent"

// SelfUpdate is what the API uses of the update exchange with the host
// (*selfupdate.Service).
type SelfUpdate interface {
	Status() (selfupdate.Status, error)
	Agent(selfupdate.Status) bool
	RequestUpdate(by string) error
	RequestCheck(by string) error
	Tidy(selfupdate.Status)
}

// systemUpdateView is the answer of GET /admin/system/update: the
// validated status.json plus the running version and whether the host
// service exists.
type systemUpdateView struct {
	Version string `json:"version"`
	Agent   bool   `json:"agent"`
	selfupdate.Status
}

// systemUpdateRoutes registers the update endpoints below /admin
// (requireAdmin is applied by the caller).
func (s *server) systemUpdateRoutes(r chi.Router) {
	r.Get("/system/update", s.adminGetSystemUpdate)
	r.Post("/system/update/check", s.adminCheckSystemUpdate)
	r.Post("/system/update", s.adminRequestSystemUpdate)
}

// systemUpdateStatus reads the status. A broken status.json (the host's
// fault, or a planted file) counts as none: no agent, nothing to show.
func (s *server) systemUpdateStatus() selfupdate.Status {
	st, err := s.deps.SelfUpdate.Status()
	if err != nil {
		slog.Warn("api: update status unusable", "err", err)
		return selfupdate.Status{}
	}
	return st
}

func (s *server) adminGetSystemUpdate(w http.ResponseWriter, r *http.Request) {
	st := s.systemUpdateStatus()
	s.deps.SelfUpdate.Tidy(st)
	if st.Current == nil {
		st.Current = map[string]string{}
	}
	if st.Commits == nil {
		st.Commits = []selfupdate.Commit{}
	}
	writeJSON(w, http.StatusOK, systemUpdateView{Version: version.Version, Agent: s.deps.SelfUpdate.Agent(st), Status: st})
}

// adminCheckSystemUpdate asks the host to look for new commits. Idempotent:
// 202 whether or not a request is already waiting.
func (s *server) adminCheckSystemUpdate(w http.ResponseWriter, r *http.Request) {
	st := s.systemUpdateStatus()
	if !s.deps.SelfUpdate.Agent(st) {
		writeError(w, http.StatusConflict, CodeNoAgent, "the update service on the host is not installed (homesphere install-agent)")
		return
	}
	if err := s.deps.SelfUpdate.RequestCheck(authFrom(r.Context()).user.Username); err != nil {
		internalError(w, r, err)
		return
	}
	s.recordAdmin(r, "system.update_check", "system", "update", "", nil)
	writeJSON(w, http.StatusAccepted, map[string]any{"accepted": true})
}

// adminRequestSystemUpdate asks the host to update HomeSphere: 409
// no_agent without the host service, 409 busy while an update runs.
func (s *server) adminRequestSystemUpdate(w http.ResponseWriter, r *http.Request) {
	st := s.systemUpdateStatus()
	if !s.deps.SelfUpdate.Agent(st) {
		writeError(w, http.StatusConflict, CodeNoAgent, "the update service on the host is not installed (homesphere install-agent)")
		return
	}
	if st.Running() {
		writeError(w, http.StatusConflict, CodeBusy, "an update is already running")
		return
	}
	if err := s.deps.SelfUpdate.RequestUpdate(authFrom(r.Context()).user.Username); err != nil {
		internalError(w, r, err)
		return
	}
	s.recordAdmin(r, "system.update_request", "system", "update", "", map[string]any{"version": version.Version})
	writeJSON(w, http.StatusAccepted, map[string]any{"accepted": true})
}
