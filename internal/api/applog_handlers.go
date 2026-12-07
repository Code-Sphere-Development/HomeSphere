package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"smarthome/internal/applog"
)

// Error log (Verwaltung > System > Fehlerprotokoll): warnings and errors of
// the core and of plugins (captured from slog) and errors the web UI
// reports. See internal/applog.

const (
	clientErrorBodyMax  = 8 << 10
	clientErrorMessage  = 1000
	clientErrorStack    = 4000
	clientErrorURL      = 500
	clientErrorUA       = 300
	appLogDefaultLimit  = 50
	appLogMaxLimit      = 200
	appLogAuditAction   = "log.clear"
	appLogAuditTargetKd = "app_log"
)

type appLogView struct {
	ID       int64           `json:"id"`
	FirstTS  string          `json:"first_ts"`
	LastTS   string          `json:"last_ts"`
	Level    string          `json:"level"`
	Source   string          `json:"source"`
	PluginID string          `json:"plugin_id"`
	Message  string          `json:"message"`
	Attrs    json.RawMessage `json:"attrs"`
	Count    int             `json:"count"`
}

// adminListLogs lists the error log newest first (last_ts, id descending),
// filtered by level (warn|error), source (core|plugin|web) and plugin_id,
// paged by limit (1–200, default 50) and cursor.
func (s *server) adminListLogs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := applog.Filter{Level: q.Get("level"), Source: q.Get("source"), PluginID: q.Get("plugin_id"),
		Before: q.Get("cursor"), Limit: appLogDefaultLimit}
	switch f.Level {
	case "", applog.LevelWarn, applog.LevelError:
	default:
		invalidInput(w, "level must be warn or error")
		return
	}
	switch f.Source {
	case "", applog.SourceCore, applog.SourcePlugin, applog.SourceWeb:
	default:
		invalidInput(w, "source must be core, plugin or web")
		return
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > appLogMaxLimit {
			invalidInput(w, "limit must be between 1 and 200")
			return
		}
		f.Limit = n
	}
	list, next, err := s.deps.AppLog.List(r.Context(), f)
	if errors.Is(err, applog.ErrInvalidCursor) {
		invalidInput(w, "invalid cursor")
		return
	}
	if err != nil {
		internalError(w, r, err)
		return
	}
	out := struct {
		Entries    []appLogView `json:"entries"`
		NextCursor string       `json:"next_cursor"`
		Dropped    uint64       `json:"dropped"`
	}{Entries: make([]appLogView, 0, len(list)), NextCursor: next, Dropped: s.deps.AppLog.Dropped()}
	for _, e := range list {
		out.Entries = append(out.Entries, appLogView{ID: e.ID, FirstTS: e.FirstTS, LastTS: e.LastTS, Level: e.Level,
			Source: e.Source, PluginID: e.PluginID, Message: e.Message, Attrs: e.Attrs, Count: e.Count})
	}
	writeJSON(w, http.StatusOK, out)
}

// adminClearLogs deletes the whole error log (audited).
func (s *server) adminClearLogs(w http.ResponseWriter, r *http.Request) {
	n, err := s.deps.AppLog.Clear(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	s.recordAdmin(r, appLogAuditAction, appLogAuditTargetKd, "", "", map[string]any{"deleted": n})
	w.WriteHeader(http.StatusNoContent)
}

type clientErrorRequest struct {
	Message   string `json:"message"`
	Stack     string `json:"stack"`
	URL       string `json:"url"`
	UserAgent string `json:"user_agent"`
}

// postClientError records an error the web UI caught (any signed-in
// session). Bodies and fields are strictly capped; only the path of the
// page URL is kept.
func (s *server) postClientError(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, clientErrorBodyMax)
	var req clientErrorRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	for _, f := range []struct {
		name, v string
		max     int
	}{{"message", req.Message, clientErrorMessage}, {"stack", req.Stack, clientErrorStack},
		{"url", req.URL, clientErrorURL}, {"user_agent", req.UserAgent, clientErrorUA}} {
		if utf8.RuneCountInString(f.v) > f.max {
			invalidInput(w, f.name+" is too long")
			return
		}
	}
	if strings.TrimSpace(req.Message) == "" {
		invalidInput(w, "message required")
		return
	}
	a := authFrom(r.Context())
	s.deps.AppLog.Record(r.Context(), applog.Entry{Level: applog.LevelError, Source: applog.SourceWeb,
		Message: req.Message,
		Attrs: map[string]any{"user_id": a.user.ID, "url": urlPath(req.URL), "stack": req.Stack,
			"user_agent": req.UserAgent}})
	w.WriteHeader(http.StatusNoContent)
}

// urlPath returns the path of a page URL without query and fragment (these
// can carry secrets); unparsable input is cut at the first ? or #.
func urlPath(raw string) string {
	if u, err := url.Parse(raw); err == nil {
		return u.EscapedPath()
	}
	if i := strings.IndexAny(raw, "?#"); i >= 0 {
		return raw[:i]
	}
	return raw
}
