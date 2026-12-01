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

// CodeChannelPinned: the host fixes the update channel (HOMESPHERE_CHANNEL or
// update.conf), the web interface cannot change it.
const CodeChannelPinned = "channel_pinned"

// SelfUpdate is what the API uses of the update exchange with the host
// (*selfupdate.Service).
type SelfUpdate interface {
	Status() (selfupdate.Status, error)
	Agent(selfupdate.Status) bool
	RequestUpdate(by string) error
	RequestCheck(by string) error
	Channel() string
	SetChannel(channel, by string) error
}

// systemUpdateView is the answer of GET /admin/system/update: the
// validated status.json plus the running version and whether the host
// service exists. ChannelSetting is what the web interface asked for
// (marker file); status.json's channel is what the host used at its last
// check, and a pinned channel overrides the setting.
type systemUpdateView struct {
	Version        string `json:"version"`
	Agent          bool   `json:"agent"`
	ChannelSetting string `json:"channel_setting"`
	selfupdate.Status
}

// systemUpdateRoutes registers the update endpoints below /admin
// (requireAdmin is applied by the caller).
func (s *server) systemUpdateRoutes(r chi.Router) {
	r.Get("/system/update", s.adminGetSystemUpdate)
	r.Post("/system/update/check", s.adminCheckSystemUpdate)
	r.Post("/system/update", s.adminRequestSystemUpdate)
	r.Put("/system/update/channel", s.adminSetUpdateChannel)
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
	if st.Current == nil {
		st.Current = map[string]string{}
	}
	if st.Commits == nil {
		st.Commits = []selfupdate.Commit{}
	}
	writeJSON(w, http.StatusOK, systemUpdateView{Version: version.Version, Agent: s.deps.SelfUpdate.Agent(st),
		ChannelSetting: s.deps.SelfUpdate.Channel(), Status: st})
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

// adminSetUpdateChannel selects the update channel (stable or beta) by
// writing or removing the marker file; 409 channel_pinned if the host fixes
// the channel. With the host service present a check is requested at once so
// the status shows the new channel's result.
func (s *server) adminSetUpdateChannel(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Channel string `json:"channel"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if !selfupdate.ValidChannel(req.Channel) {
		writeError(w, http.StatusBadRequest, CodeInvalidInput, "channel must be stable or beta")
		return
	}
	st := s.systemUpdateStatus()
	if st.ChannelPinned {
		writeError(w, http.StatusConflict, CodeChannelPinned, "the update channel is fixed on the host")
		return
	}
	by := authFrom(r.Context()).user.Username
	if err := s.deps.SelfUpdate.SetChannel(req.Channel, by); err != nil {
		internalError(w, r, err)
		return
	}
	s.recordAdmin(r, "system.update_channel", "system", "update", "", map[string]any{"channel": req.Channel})
	if s.deps.SelfUpdate.Agent(st) {
		if err := s.deps.SelfUpdate.RequestCheck(by); err != nil {
			slog.Warn("api: check after channel change not requested", "err", err)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"channel": req.Channel})
}
