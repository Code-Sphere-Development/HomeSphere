package api

import "net/http"

// answerAndRestart answers 202 {"restarting": …} and then asks the app to
// restart (it shuts down gracefully, after this response is sent). Without
// Deps.Restart nothing restarts and the answer says so (restarting: false),
// so that the caller does not wait for a restart that never comes.
func (s *server) answerAndRestart(w http.ResponseWriter) {
	restarting := s.deps.Restart != nil
	writeJSON(w, http.StatusAccepted, map[string]any{"restarting": restarting})
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	if restarting {
		s.deps.Restart()
	}
}

// adminRestartSystem restarts the whole core (POST /admin/system/restart):
// it ends with the restart exit code and the restart policy of the
// container starts it again.
func (s *server) adminRestartSystem(w http.ResponseWriter, r *http.Request) {
	s.recordAdmin(r, "system.restart", "system", "core", "", nil)
	s.answerAndRestart(w)
}
