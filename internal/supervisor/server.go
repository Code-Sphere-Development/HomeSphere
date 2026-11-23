package supervisor

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	maxBodyBytes = 4 << 10
	// maxMarketBody: an index of at most 8 MiB, base64-encoded, plus the
	// signature.
	maxMarketBody = 12 << 20
	minAPI        = "1.41"
)

// StatusResponse is the answer of GET /v1/status.
type StatusResponse struct {
	Docker        bool   `json:"docker"`
	DockerVersion string `json:"docker_version,omitempty"`
	Reason        string `json:"reason,omitempty"`
}

// CatalogResponse is the answer of GET /v1/catalog.
type CatalogResponse struct {
	Entries []CatalogEntry `json:"entries"`
}

// AppsResponse is the answer of GET /v1/apps.
type AppsResponse struct {
	Apps []Installed `json:"apps"`
}

// InstallRequest is the body of POST /v1/apps. Source (a market key ID)
// and Version select a market app; without them CatalogID is a catalog entry.
type InstallRequest struct {
	CatalogID string `json:"catalog_id"`
	Source    string `json:"source,omitempty"`
	Version   string `json:"version,omitempty"`
}

// UpdateRequest is the optional body of POST /v1/apps/{id}/update; Version
// is only valid for market apps.
type UpdateRequest struct {
	Version string `json:"version,omitempty"`
}

// MarketImportRequest is the body of PUT /v1/market/{keyid}: the exact
// bytes of index.json (base64 in JSON) and its signature.
type MarketImportRequest struct {
	Index []byte `json:"index"`
	Sig   string `json:"sig"`
}

// MarketResponse is the answer of GET /v1/market.
type MarketResponse struct {
	Trusted []string       `json:"trusted"` // key IDs of the trust root
	Imports []MarketImport `json:"imports"`
}

// JobRef is the answer of every call that starts a job.
type JobRef struct {
	JobID string `json:"job_id"`
}

// JobResponse is the answer of GET /v1/jobs/{id}.
type JobResponse struct {
	ID     string `json:"id"`
	State  string `json:"state"`
	Step   string `json:"step,omitempty"`
	Result string `json:"result,omitempty"`
	Error  string `json:"error,omitempty"`
}

// LogsResponse is the answer of GET /v1/apps/{id}/logs.
type LogsResponse struct {
	Lines []string `json:"lines"`
}

// ErrorResponse is the body of every error answer.
type ErrorResponse struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

type server struct {
	m *Manager
	j *Jobs
}

// NewServer returns the supervisor API handler (routes under /v1).
func NewServer(m *Manager, j *Jobs) http.Handler {
	s := &server{m: m, j: j}
	mux := http.NewServeMux()
	// handle registers a route and records its method for the 405 answer.
	var methods []string
	handle := func(pattern string, h http.HandlerFunc) {
		method, _, _ := strings.Cut(pattern, " ")
		methods = append(methods, method)
		if method == http.MethodGet {
			methods = append(methods, http.MethodHead) // GET routes also serve HEAD
		}
		mux.HandleFunc(pattern, h)
	}
	handle("GET /v1/status", s.status)
	handle("GET /v1/catalog", s.catalog)
	handle("GET /v1/apps", s.apps)
	handle("POST /v1/apps", s.install)
	handle("POST /v1/apps/{id}/start", s.op(m.Start, false))
	handle("POST /v1/apps/{id}/stop", s.op(m.Stop, true))
	handle("POST /v1/apps/{id}/restart", s.op(m.Restart, false))
	handle("POST /v1/apps/{id}/update", s.update)
	handle("GET /v1/market", s.marketList)
	handle("PUT /v1/market/{keyid}", s.marketImport)
	handle("DELETE /v1/apps/{id}", s.remove)
	handle("GET /v1/apps/{id}/logs", s.logs)
	handle("GET /v1/jobs/{id}", s.job)
	// Catch-all: 405 when the path exists for another method, else 404.
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		var allow []string
		for _, method := range slices.Compact(slices.Sorted(slices.Values(methods))) {
			probe := r.Clone(r.Context())
			probe.Method = method
			if _, pattern := mux.Handler(probe); pattern != "" && pattern != "/" {
				allow = append(allow, method)
			}
		}
		if len(allow) > 0 {
			w.Header().Set("Allow", strings.Join(allow, ", "))
			respondError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
			return
		}
		respondError(w, http.StatusNotFound, "not_found", "no such route")
	})
	return mux
}

func respondJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func respondError(w http.ResponseWriter, status int, code, msg string) {
	respondJSON(w, status, ErrorResponse{Error: code, Message: msg})
}

// fail maps a manager, jobs or docker error to the API error answer.
func fail(w http.ResponseWriter, err error) {
	var apiErr *APIError
	switch {
	case errors.Is(err, ErrUnknownCatalog):
		respondError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, ErrUnknownKey):
		respondError(w, http.StatusForbidden, "unknown_key", err.Error())
	case errors.Is(err, ErrBadSignature):
		respondError(w, http.StatusForbidden, "bad_signature", err.Error())
	case errors.Is(err, ErrInvalidIndex), errors.Is(err, ErrInvalidRequest):
		respondError(w, http.StatusBadRequest, "invalid", err.Error())
	case errors.Is(err, ErrSerialRollback):
		respondError(w, http.StatusConflict, "serial_rollback", err.Error())
	case errors.Is(err, ErrIDTaken):
		respondError(w, http.StatusConflict, "id_taken", err.Error())
	case errors.Is(err, ErrNameTaken):
		respondError(w, http.StatusConflict, "name_taken", err.Error())
	case errors.Is(err, ErrBusy):
		respondError(w, http.StatusConflict, "busy", err.Error())
	case errors.Is(err, ErrAlreadyInstalled):
		respondError(w, http.StatusConflict, "already_installed", err.Error())
	case errors.Is(err, ErrNotInstalled):
		respondError(w, http.StatusConflict, "not_installed", err.Error())
	case errors.As(err, &apiErr), errors.Is(err, ErrNotFound), errors.Is(err, ErrNotManaged):
		slog.Error("docker request failed", "err", err)
		respondError(w, http.StatusBadGateway, "internal", "the Docker engine rejected the request")
	default:
		var ne net.Error
		if errors.As(err, &ne) || errors.Is(err, context.DeadlineExceeded) {
			respondError(w, http.StatusServiceUnavailable, "docker_unavailable", "the Docker engine is not reachable")
			return
		}
		slog.Error("request failed", "err", err)
		respondError(w, http.StatusInternalServerError, "internal", "internal error")
	}
}

// versionAtLeast compares "major.minor" strings.
func versionCmp(a, b string) (int, bool) {
	pa, pb := strings.SplitN(a, ".", 3), strings.SplitN(b, ".", 3)
	if len(pa) < 2 || len(pb) < 2 {
		return 0, false
	}
	for i := 0; i < 2; i++ {
		x, e1 := strconv.Atoi(pa[i])
		y, e2 := strconv.Atoi(pb[i])
		if e1 != nil || e2 != nil {
			return 0, false
		}
		if x != y {
			if x < y {
				return -1, true
			}
			return 1, true
		}
	}
	return 0, true
}

// Status reports whether the engine is reachable and speaks API 1.41.
func (m *Manager) Status(ctx context.Context) StatusResponse {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	v, err := m.d.Version(ctx)
	if err != nil {
		return StatusResponse{Reason: "the Docker engine is not reachable"}
	}
	if c, ok := versionCmp(v.APIVersion, minAPI); !ok || c < 0 {
		return StatusResponse{Reason: "the Docker engine API is older than " + minAPI}
	}
	if v.MinAPIVersion != "" {
		if c, ok := versionCmp(v.MinAPIVersion, minAPI); !ok || c > 0 {
			return StatusResponse{Reason: "the Docker engine requires an API newer than " + minAPI}
		}
	}
	return StatusResponse{Docker: true, DockerVersion: v.Version}
}

func (s *server) status(w http.ResponseWriter, r *http.Request) {
	respondJSON(w, http.StatusOK, s.m.Status(r.Context()))
}

func (s *server) catalog(w http.ResponseWriter, _ *http.Request) {
	respondJSON(w, http.StatusOK, CatalogResponse{Entries: s.m.Catalog()})
}

func (s *server) apps(w http.ResponseWriter, r *http.Request) {
	list, err := s.m.Installed(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	respondJSON(w, http.StatusOK, AppsResponse{Apps: list})
}

// noQuery rejects any query parameter outside allowed.
func noQuery(w http.ResponseWriter, r *http.Request, allowed ...string) bool {
	for k := range r.URL.Query() {
		ok := false
		for _, a := range allowed {
			ok = ok || k == a
		}
		if !ok {
			respondError(w, http.StatusBadRequest, "invalid", "unknown parameter "+strconv.Quote(k))
			return false
		}
	}
	return true
}

// startJob checks the app state synchronously and then runs fn as a job.
// loose lets the operation run for an installed app that is no longer in
// the catalog.
func (s *server) startJob(w http.ResponseWriter, r *http.Request, id string, install, loose bool,
	fn func(ctx context.Context) (string, error)) {
	if err := s.m.knows(id); err != nil && !loose {
		fail(w, err)
		return
	}
	if s.j.Busy(id) {
		fail(w, ErrBusy)
		return
	}
	if err := s.m.prepare(r.Context(), id, install, loose); err != nil {
		fail(w, err)
		return
	}
	jobID, err := s.j.Start(id, func(ctx context.Context, setStep func(string)) (string, error) {
		return fn(withStep(ctx, setStep))
	})
	if err != nil {
		fail(w, err)
		return
	}
	respondJSON(w, http.StatusAccepted, JobRef{JobID: jobID})
}

// decodeBody reads a single JSON object of at most limit bytes into v; an
// empty body is accepted when optional is set.
func decodeBody(w http.ResponseWriter, r *http.Request, limit int64, optional bool, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		if optional && errors.Is(err, io.EOF) {
			return true
		}
		respondError(w, http.StatusBadRequest, "invalid", "invalid JSON body")
		return false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		respondError(w, http.StatusBadRequest, "invalid", "the body must be a single JSON object")
		return false
	}
	return true
}

func (s *server) install(w http.ResponseWriter, r *http.Request) {
	if !noQuery(w, r) {
		return
	}
	var req InstallRequest
	if !decodeBody(w, r, maxBodyBytes, false, &req) {
		return
	}
	id, source, version := req.CatalogID, req.Source, req.Version
	// A market app must resolve from a verified index before a job starts.
	if _, err := s.m.resolve(r.Context(), id, source, version); err != nil {
		fail(w, err)
		return
	}
	s.startJob(w, r, id, true, false, func(ctx context.Context) (string, error) {
		return s.m.InstallFrom(ctx, id, source, version)
	})
}

func (s *server) update(w http.ResponseWriter, r *http.Request) {
	if !noQuery(w, r) {
		return
	}
	var req UpdateRequest
	if !decodeBody(w, r, maxBodyBytes, true, &req) {
		return
	}
	id, version := r.PathValue("id"), req.Version
	if err := s.m.knows(id); err == nil {
		// A bad or missing version fails here, not as a job.
		if err := s.m.UpdateTarget(r.Context(), id, version); err != nil {
			fail(w, err)
			return
		}
	}
	s.startJob(w, r, id, false, false, func(ctx context.Context) (string, error) { return s.m.UpdateTo(ctx, id, version) })
}

func (s *server) marketList(w http.ResponseWriter, _ *http.Request) {
	resp := MarketResponse{Trusted: []string{}, Imports: []MarketImport{}}
	if mk := s.m.Market(); mk != nil {
		resp.Trusted, resp.Imports = mk.Trusted(), mk.Imports()
	}
	respondJSON(w, http.StatusOK, resp)
}

func (s *server) marketImport(w http.ResponseWriter, r *http.Request) {
	if !noQuery(w, r) {
		return
	}
	mk := s.m.Market()
	if mk == nil {
		fail(w, ErrUnknownKey)
		return
	}
	keyID := r.PathValue("keyid")
	if _, ok := mk.trust[keyID]; !ok {
		fail(w, ErrUnknownKey) // before reading a body of up to 12 MiB
		return
	}
	var req MarketImportRequest
	if !decodeBody(w, r, maxMarketBody, false, &req) {
		return
	}
	if err := mk.Import(keyID, req.Index, req.Sig); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) op(f func(context.Context, string) (string, error), loose bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !noQuery(w, r) {
			return
		}
		id := r.PathValue("id")
		s.startJob(w, r, id, false, loose, func(ctx context.Context) (string, error) { return f(ctx, id) })
	}
}

func (s *server) remove(w http.ResponseWriter, r *http.Request) {
	if !noQuery(w, r, "delete_data") {
		return
	}
	del := false
	if v := r.URL.Query().Get("delete_data"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			respondError(w, http.StatusBadRequest, "invalid", "delete_data must be true or false")
			return
		}
		del = b
	}
	id := r.PathValue("id")
	s.startJob(w, r, id, false, true, func(ctx context.Context) (string, error) { return s.m.Remove(ctx, id, del) })
}

func (s *server) logs(w http.ResponseWriter, r *http.Request) {
	if !noQuery(w, r, "tail") {
		return
	}
	tail := defaultLogTail
	if v := r.URL.Query().Get("tail"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			respondError(w, http.StatusBadRequest, "invalid", "tail must be a number")
			return
		}
		tail = min(max(n, 1), maxLogTail)
	}
	lines, err := s.m.Logs(r.Context(), r.PathValue("id"), tail)
	if err != nil {
		fail(w, err)
		return
	}
	respondJSON(w, http.StatusOK, LogsResponse{Lines: lines})
}

func (s *server) job(w http.ResponseWriter, r *http.Request) {
	j, ok := s.j.Get(r.PathValue("id"))
	if !ok {
		respondError(w, http.StatusNotFound, "not_found", "no such job")
		return
	}
	respondJSON(w, http.StatusOK, JobResponse{ID: j.ID, State: j.State, Step: j.Step, Result: j.Result, Error: j.Error})
}
