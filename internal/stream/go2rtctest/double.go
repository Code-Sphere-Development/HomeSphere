// Package go2rtctest is a go2rtc test double: the part of go2rtc's HTTP API
// the stream package uses (PUT/DELETE/GET /api/streams behind basic auth)
// and its WebSocket (/api/ws?src=<name>), which answers a mode request
// with the mode and then sends fake frames. Tests need no go2rtc binary.
package go2rtctest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"

	"github.com/coder/websocket"
)

// Double is a fake go2rtc. Set the exported fields before streams are
// opened.
type Double struct {
	Username, Password string
	// ContentType is answered to an "mse" request.
	ContentType string
	// Frames are sent (binary) after the mode answer.
	Frames [][]byte
	// MSEError makes "mse" requests fail (as for an MJPEG-only camera);
	// "mjpeg" requests still work.
	MSEError bool
	// Hold keeps the WebSocket open after the frames until the client
	// closes (true by default from New).
	Hold bool
	// Extra are text messages sent right after the mode answer.
	Extra []string

	mu      sync.Mutex
	streams map[string]string // name → src
	puts    int
	deletes int
	conns   int
	got     []string // client messages, in order
}

// New returns a Double with default credentials, an H.264 content type and
// two fake frames.
func New() *Double {
	return &Double{Username: "u", Password: "p", ContentType: `video/mp4; codecs="avc1.640029"`,
		Frames: [][]byte{[]byte("init-segment"), []byte("media-segment")}, Hold: true,
		streams: map[string]string{}}
}

// Start serves d on an httptest server (closed by the caller).
func (d *Double) Start() *httptest.Server { return httptest.NewServer(d) }

// Streams returns the registered streams (name → src).
func (d *Double) Streams() map[string]string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make(map[string]string, len(d.streams))
	for k, v := range d.streams {
		out[k] = v
	}
	return out
}

// Counts returns how many streams were registered and deleted and how
// many WebSockets were accepted.
func (d *Double) Counts() (puts, deletes, conns int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.puts, d.deletes, d.conns
}

// Received returns the messages clients sent on the WebSocket.
func (d *Double) Received() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.got...)
}

// ServeHTTP implements go2rtc's /api/streams and /api/ws.
func (d *Double) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if u, p, ok := r.BasicAuth(); !ok || u != d.Username || p != d.Password {
		w.Header().Set("Www-Authenticate", `Basic realm="go2rtc"`)
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	q := r.URL.Query()
	switch r.URL.Path {
	case "/api/streams":
		d.mu.Lock()
		defer d.mu.Unlock()
		switch r.Method {
		case http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(d.streams)
		case http.MethodPut:
			name, src := q.Get("name"), q.Get("src")
			if name == "" || src == "" {
				http.Error(w, "", http.StatusBadRequest)
				return
			}
			d.streams[name] = src
			d.puts++
		case http.MethodDelete:
			delete(d.streams, q.Get("src"))
			d.deletes++
		default:
			http.Error(w, "", http.StatusMethodNotAllowed)
		}
	case "/api/ws":
		d.serveWS(w, r, q.Get("src"))
	default:
		http.NotFound(w, r)
	}
}

func (d *Double) serveWS(w http.ResponseWriter, r *http.Request, name string) {
	d.mu.Lock()
	_, ok := d.streams[name]
	d.mu.Unlock()
	if !ok {
		http.Error(w, "stream not found", http.StatusNotFound)
		return
	}
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	d.mu.Lock()
	d.conns++
	d.mu.Unlock()
	ctx := r.Context()
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			return
		}
		d.mu.Lock()
		d.got = append(d.got, string(data))
		d.mu.Unlock()
		var msg struct{ Type, Value string }
		_ = json.Unmarshal(data, &msg)
		switch {
		case msg.Type == "mse" && d.MSEError:
			_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"error","value":"mse: codecs not matched: rtsp://user:secret@cam/stream"}`))
			continue
		case msg.Type == "mse":
			b, _ := json.Marshal(map[string]string{"type": "mse", "value": d.ContentType})
			_ = c.Write(ctx, websocket.MessageText, b)
		case msg.Type == "mjpeg":
			_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"mjpeg"}`))
		default:
			continue
		}
		for _, x := range d.Extra {
			_ = c.Write(ctx, websocket.MessageText, []byte(x))
		}
		for _, f := range d.Frames {
			if err := c.Write(ctx, websocket.MessageBinary, f); err != nil {
				return
			}
		}
		if !d.Hold {
			_ = c.Close(websocket.StatusNormalClosure, "")
			return
		}
		// Hold: the next read returns when the client closes.
	}
}
