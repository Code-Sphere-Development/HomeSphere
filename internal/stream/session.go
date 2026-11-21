package stream

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/coder/websocket"
)

// Per-connection limits of the proxy.
const (
	// MaxClientMessage bounds a message from the browser (a mode request).
	MaxClientMessage = 4 << 10
	// MaxModeRequests bounds the mode requests per connection (MSE, then
	// the MJPEG fallback, with room for one retry).
	MaxModeRequests = 3
	// MaxUpstreamMessage bounds a message from go2rtc (an fMP4 segment or a
	// JPEG frame).
	MaxUpstreamMessage = 8 << 20
	// DefaultIdleTimeout ends a connection when go2rtc sends nothing for
	// this long (camera stalled).
	DefaultIdleTimeout = 30 * time.Second
	// writeTimeout: a browser that does not take a frame for this long is
	// disconnected.
	writeTimeout = 5 * time.Second
	// maxValue bounds the codec list and content type in mode messages.
	maxValue = 512
)

// Session is one viewer of a camera's stream (see Manager.Open). Close it
// when done.
type Session struct {
	m      *Manager
	s      *stream
	viewer string
	once   sync.Once
}

// Close releases the session; the stream is removed RemoveDelay after
// its last session closed. Idempotent.
func (ss *Session) Close() {
	ss.once.Do(func() {
		slog.Debug("stream: viewer left", "capability_id", ss.s.capID, "viewer", ss.viewer)
		ss.m.release(ss.s)
	})
}

// clientMessage is what the browser may send: the output mode it wants
// ("mse" with the codecs it supports, or "mjpeg").
type clientMessage struct {
	Type  string `json:"type"`
	Value string `json:"value,omitempty"`
}

var codecList = regexp.MustCompile(`^[A-Za-z0-9.,_-]*$`)

// Proxy pipes go2rtc's WebSocket of the stream to client until either side
// closes, ctx ends or go2rtc sends nothing for the idle timeout; both
// connections are closed when it returns. If ctx was cancelled with a
// websocket.CloseError as its cause (context.WithCancelCause), the browser
// is closed with that code (1001 going away, 1008 access revoked).
//
// The browser may only ask for an output mode (mse or mjpeg); go2rtc's
// answers are passed on as mode, content type and binary frames, its error
// texts are not (they may name the source).
func (ss *Session) Proxy(ctx context.Context, client *websocket.Conn) error {
	client.SetReadLimit(MaxClientMessage)
	ep := ss.s.ep
	wsURL := "ws" + strings.TrimPrefix(ep.BaseURL, "http") + "/api/ws?" + url.Values{"src": {ss.s.name}}.Encode()
	h := http.Header{}
	h.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(ep.Username+":"+ep.Password)))
	dctx, dcancel := context.WithTimeout(ctx, apiTimeout)
	up, resp, err := websocket.Dial(dctx, wsURL, &websocket.DialOptions{HTTPClient: ss.m.client, HTTPHeader: h})
	dcancel()
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		if ce, ok := closeCause(ctx); ok {
			_ = client.Close(ce.Code, ce.Reason)
			return nil
		}
		_ = client.Close(websocket.StatusTryAgainLater, "stream unavailable")
		return err
	}
	up.SetReadLimit(MaxUpstreamMessage)

	// The pipes run on their own context: a cancelled read drops a
	// connection without a close frame, so both are closed first.
	ioCtx, ioCancel := context.WithCancel(context.Background())
	defer ioCancel()
	errc := make(chan error, 2)
	go func() { errc <- ss.fromClient(ioCtx, client, up) }()
	go func() { errc <- ss.fromUpstream(ioCtx, up, client) }()
	pending := 2
	select {
	case err = <-errc:
		pending--
	case <-ctx.Done():
		err = context.Cause(ctx)
	}
	code, reason := websocket.StatusNormalClosure, ""
	var ce websocket.CloseError
	switch {
	case errors.As(err, &ce) && (ce.Code == websocket.StatusPolicyViolation || ce.Code == websocket.StatusGoingAway ||
		ce.Code == websocket.StatusMessageTooBig || ce.Code == websocket.StatusInternalError):
		code, reason = ce.Code, ce.Reason
	case errors.Is(err, errIdle):
		code, reason = websocket.StatusGoingAway, "stream stalled"
	}
	_ = up.CloseNow()
	_ = client.Close(code, reason)
	ioCancel()
	for ; pending > 0; pending-- {
		<-errc
	}
	switch websocket.CloseStatus(err) {
	case websocket.StatusNormalClosure, websocket.StatusGoingAway, websocket.StatusNoStatusRcvd:
		return nil
	}
	if errors.Is(err, context.Canceled) || ctx.Err() != nil {
		return nil
	}
	return err
}

var errIdle = errors.New("stream: go2rtc sent nothing")

// closeCause is the close code ctx was cancelled with, if any.
func closeCause(ctx context.Context) (websocket.CloseError, bool) {
	var ce websocket.CloseError
	if ctx.Err() != nil && errors.As(context.Cause(ctx), &ce) {
		return ce, true
	}
	return ce, false
}

// fromClient forwards the browser's mode requests, re-encoded; anything
// else ends the connection.
func (ss *Session) fromClient(ctx context.Context, client, up *websocket.Conn) error {
	for n := 1; ; n++ {
		typ, data, err := client.Read(ctx)
		if err != nil {
			return err
		}
		if n > MaxModeRequests {
			return websocket.CloseError{Code: websocket.StatusPolicyViolation, Reason: "too many requests"}
		}
		var msg clientMessage
		if typ != websocket.MessageText || json.Unmarshal(data, &msg) != nil ||
			(msg.Type != "mse" && msg.Type != "mjpeg") || len(msg.Value) > maxValue || !codecList.MatchString(msg.Value) {
			return websocket.CloseError{Code: websocket.StatusPolicyViolation, Reason: "unsupported message"}
		}
		if msg.Type == "mjpeg" {
			msg.Value = ""
		}
		out, _ := json.Marshal(msg)
		wctx, cancel := context.WithTimeout(ctx, writeTimeout)
		err = up.Write(wctx, websocket.MessageText, out)
		cancel()
		if err != nil {
			return err
		}
	}
}

// fromUpstream forwards go2rtc's frames and filtered control messages.
func (ss *Session) fromUpstream(ctx context.Context, up, client *websocket.Conn) error {
	for {
		rctx, cancel := context.WithTimeout(ctx, ss.m.cfg.IdleTimeout)
		typ, data, err := up.Read(rctx)
		idle := rctx.Err() == context.DeadlineExceeded
		cancel()
		if err != nil {
			if idle && ctx.Err() == nil {
				return errIdle
			}
			return err
		}
		if typ == websocket.MessageText {
			out, ok := filterControl(data)
			if !ok {
				continue
			}
			data = out
		}
		wctx, wcancel := context.WithTimeout(ctx, writeTimeout)
		err = client.Write(wctx, typ, data)
		wcancel()
		if err != nil {
			return err
		}
	}
}

// filterControl passes on go2rtc's control messages the browser needs:
// the chosen mode with its content type, and errors reduced to the mode
// they concern.
func filterControl(data []byte) ([]byte, bool) {
	var msg struct {
		Type  string `json:"type"`
		Value any    `json:"value"`
	}
	if json.Unmarshal(data, &msg) != nil {
		return nil, false
	}
	switch msg.Type {
	case "mse":
		v, _ := msg.Value.(string)
		if v == "" || len(v) > maxValue || strings.IndexFunc(v, unicode.IsControl) >= 0 {
			return nil, false
		}
		out, _ := json.Marshal(clientMessage{Type: "mse", Value: v})
		return out, true
	case "mjpeg":
		return []byte(`{"type":"mjpeg"}`), true
	case "error":
		v, _ := msg.Value.(string)
		mode, _, _ := strings.Cut(v, ":")
		if mode != "mse" && mode != "mjpeg" {
			mode = "stream"
		}
		out, _ := json.Marshal(clientMessage{Type: "error", Value: mode})
		return out, true
	}
	return nil, false
}
