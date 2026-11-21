package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"

	"smarthome/internal/audit"
	"smarthome/internal/devices"
	"smarthome/internal/policy"
	"smarthome/internal/stream"
)

// StreamService opens camera live streams (*stream.Manager). It checks no
// rights: the handler does before calling Open.
type StreamService interface {
	Open(ctx context.Context, capID, viewerID string) (*stream.Session, error)
}

// streamConn is an open camera stream WebSocket, known to the hub so that
// shutdown closes it.
type streamConn struct {
	cancel context.CancelCauseFunc
}

func (c *streamConn) stop(code websocket.StatusCode, reason string) {
	c.cancel(websocket.CloseError{Code: code, Reason: reason})
}

// cameraStream serves GET /capabilities/{id}/stream: a WebSocket with the
// camera's live video (go2rtc MSE/MJPEG, see stream.Session.Proxy). The
// viewer needs Level ≥ View on the camera capability – checked exactly like
// the snapshot, before the plugin is asked for anything – and keeps it
// while watching (re-checked with the session or token every wsRecheck).
// Every start is audited (camera.stream). The Origin was checked by
// originCheck.
func (s *server) cameraStream(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a := authFrom(ctx)
	capID := chi.URLParam(r, "id")
	if !s.canWatch(w, r, capID) {
		return
	}
	if !isWebSocketUpgrade(r) {
		invalidInput(w, "WebSocket upgrade required")
		return
	}
	if s.deps.Streams == nil {
		writeError(w, http.StatusServiceUnavailable, CodeStreamUnavailable, "live video is not available")
		return
	}
	viewer := a.actor.UserID
	if a.actor.TokenID != "" {
		viewer += "/token:" + a.actor.TokenID
	}
	sess, err := s.deps.Streams.Open(ctx, capID, viewer)
	switch {
	case err == nil:
	case errors.Is(err, stream.ErrUnavailable):
		// The error is not logged: it may concern the source URL.
		slog.Warn("api: camera stream unavailable", "capability_id", capID, "reason", "go2rtc_unavailable")
		writeError(w, http.StatusServiceUnavailable, CodeStreamUnavailable, "live video is not available")
		return
	case errors.Is(err, stream.ErrInvalidSource):
		slog.Warn("api: camera stream source unusable", "capability_id", capID, "reason", "invalid_source")
		writeError(w, http.StatusBadGateway, CodeInvalidUpstream, "the plugin returned no usable stream")
		return
	case errors.Is(err, devices.ErrNotFound):
		notFound(w, r)
		return
	default:
		if !s.pluginError(w, r, err) {
			internalError(w, r, err)
		}
		return
	}
	defer sess.Close()
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true, // originCheck allowed the Origin (own host or allowed_origins)
	})
	if err != nil {
		return // Accept has answered
	}
	// Audited once the viewer is connected.
	actx := context.WithoutCancel(ctx)
	name := ""
	if c, err := s.deps.Devices.GetCapability(actx, capID); err == nil {
		name = c.Name
	}
	s.record(actx, audit.CameraStreamEntry(a.auditActor(), capID, name))
	pctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	sc := &streamConn{cancel: cancel}
	if !s.ws.add(sc) {
		_ = conn.Close(websocket.StatusGoingAway, "server shutting down")
		return
	}
	defer s.ws.remove(sc)
	cookie, bearer := a.token, ""
	if a.session == nil {
		cookie = ""
		bearer, _ = bearerToken(r)
	}
	var watcher sync.WaitGroup
	watcher.Go(func() { s.watchAccess(pctx, sc, a.actor, capID, cookie, bearer) })
	if err := sess.Proxy(pctx, conn); err != nil {
		slog.Debug("api: camera stream ended", "capability_id", capID, "err", err)
	}
	// The access watcher uses the store: it ends before the hub lets
	// shutdown go on (deferred remove).
	cancel(nil)
	watcher.Wait()
}

// canWatch answers the request and returns false unless the request's
// actor may see the camera capability capID (devices.SnapshotSource: the
// same check as for snapshots; nothing is asked of the plugin).
func (s *server) canWatch(w http.ResponseWriter, r *http.Request, capID string) bool {
	_, _, err := s.deps.Devices.SnapshotSource(r.Context(), ActorFrom(r.Context()), capID)
	switch {
	case err == nil:
		return true
	case errors.Is(err, devices.ErrNotFound):
		notFound(w, r)
	case errors.Is(err, devices.ErrInvalid):
		invalidInput(w, "capability is no camera")
	default:
		if !s.pluginError(w, r, err) {
			internalError(w, r, err)
		}
	}
	return false
}

// watchAccess ends the stream (1008) once the session or token it was
// opened with ends or the viewer may no longer see the camera.
func (s *server) watchAccess(ctx context.Context, sc *streamConn, actor policy.Actor, capID, cookie, bearer string) {
	t := time.NewTicker(s.streamRecheck)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		reason, err := s.credentialsEnded(cctx, cookie, bearer)
		if err == nil && reason == "" {
			_, _, err = s.deps.Devices.SnapshotSource(cctx, actor, capID)
			if errors.Is(err, devices.ErrNotFound) {
				reason, err = "access revoked", nil
			}
		}
		cancel()
		switch {
		case ctx.Err() != nil:
			return
		case err != nil && !errors.Is(err, devices.ErrUnavailable):
			slog.Error("api: camera stream access check failed", "err", err)
			sc.stop(websocket.StatusInternalError, "internal error")
			return
		case reason != "":
			sc.stop(websocket.StatusPolicyViolation, reason)
			return
		}
	}
}
