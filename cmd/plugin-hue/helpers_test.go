package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

// The fixtures in testdata are hand-authored from knowledge of the CLIP v2
// API's response format, not recorded from a real bridge.

const fakeBridgeID = "001788fffe123456"

func fixtureBytes(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// loadFixtures returns all resources of testdata as loadAll would.
func loadFixtures(t testing.TB) resources {
	t.Helper()
	res := resources{}
	for _, typ := range resourceTypes {
		var r apiResult
		if err := json.Unmarshal(fixtureBytes(t, typ+".json"), &r); err != nil {
			t.Fatal(err)
		}
		var list []map[string]any
		if err := json.Unmarshal(r.Data, &list); err != nil {
			t.Fatal(err)
		}
		res[typ] = map[string]map[string]any{}
		for _, o := range list {
			res[typ][o["id"].(string)] = o
		}
	}
	return res
}

func certFor(t testing.TB, cn string) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: cn},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

type putRec struct{ Method, Path, Body string }

// fakeBridge is a Hue bridge (TLS, CN = bridge ID) with the CLIP v2
// resources of testdata, an eventstream, the pairing endpoint and a log of
// PUTs.
type fakeBridge struct {
	t   testing.TB
	srv *httptest.Server
	id  string // the ID in /api/0/config

	mu          sync.Mutex
	data        map[string][]byte // resource type -> response body
	puts        []putRec
	linkPending int  // answers with error 101 this many more times
	linkNever   bool // never hands out a key
	stallPosts  bool // POST /api after the first one hangs until the client gives up
	refuse      bool // the eventstream answers 503
	posts       int
	streams     int
	cur         chan string
}

const fakeKey = "app-key-1"

func newFakeBridge(t testing.TB, certCN string) *fakeBridge {
	t.Helper()
	f := &fakeBridge{t: t, id: fakeBridgeID, data: map[string][]byte{}}
	for _, typ := range resourceTypes {
		f.data[typ] = fixtureBytes(t, typ+".json")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/0/config", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"name":"Hue","bridgeid":%q}`, strings.ToUpper(f.id))
	})
	mux.HandleFunc("/api", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.posts++
		if f.stallPosts && f.posts > 1 {
			f.mu.Unlock()
			// The body must be read for the server to notice the client
			// giving up.
			_, _ = io.Copy(io.Discard, r.Body)
			<-r.Context().Done()
			return
		}
		defer f.mu.Unlock()
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), `"generateclientkey":true`) {
			http.Error(w, "bad", 400)
			return
		}
		if f.linkNever || f.linkPending > 0 {
			if f.linkPending > 0 {
				f.linkPending--
			}
			fmt.Fprint(w, `[{"error":{"type":101,"address":"","description":"link button not pressed"}}]`)
			return
		}
		fmt.Fprintf(w, `[{"success":{"username":%q,"clientkey":"ABCDEF"}}]`, fakeKey)
	})
	mux.HandleFunc("/clip/v2/resource/", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("hue-application-key") != fakeKey {
			http.Error(w, `{"errors":[{"description":"unauthorized"}]}`, 403)
			return
		}
		typ := strings.TrimPrefix(r.URL.Path, "/clip/v2/resource/")
		if r.Method == http.MethodPut {
			body, _ := io.ReadAll(r.Body)
			f.mu.Lock()
			f.puts = append(f.puts, putRec{r.Method, r.URL.Path, string(body)})
			f.mu.Unlock()
			fmt.Fprint(w, `{"errors":[],"data":[]}`)
			return
		}
		f.mu.Lock()
		b, ok := f.data[typ]
		f.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(b)
	})
	mux.HandleFunc("/eventstream/clip/v2", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("hue-application-key") != fakeKey || r.Header.Get("Accept") != "text/event-stream" {
			http.Error(w, "no", 403)
			return
		}
		ch := make(chan string, 16)
		f.mu.Lock()
		if f.refuse {
			f.mu.Unlock()
			http.Error(w, "down", 503)
			return
		}
		f.streams++
		f.cur = ch
		f.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, ": hi\n\n")
		w.(http.Flusher).Flush()
		for {
			select {
			case <-r.Context().Done():
				return
			case s, ok := <-ch:
				if !ok {
					return
				}
				fmt.Fprint(w, s)
				w.(http.Flusher).Flush()
			}
		}
	})
	f.srv = httptest.NewUnstartedServer(mux)
	f.srv.Config.ErrorLog = log.New(io.Discard, "", 0) // handshake errors of the pin tests
	f.srv.TLS = &tls.Config{Certificates: []tls.Certificate{certFor(t, certCN)}}
	f.srv.StartTLS()
	t.Cleanup(f.srv.Close)
	return f
}

// pin is the key pin of the bridge's certificate.
func (f *fakeBridge) pin() string { return spkiPin(f.srv.Certificate()) }

func (f *fakeBridge) host() string { return f.srv.Listener.Addr().String() }

// send writes a raw eventstream chunk to the current stream.
func (f *fakeBridge) send(raw string) {
	f.mu.Lock()
	ch := f.cur
	f.mu.Unlock()
	ch <- raw
}

// sendEvents sends one message with the given update objects.
func (f *fakeBridge) sendEvents(typ string, objs ...string) {
	f.send(fmt.Sprintf("id: 1:0\ndata: [{\"type\":%q,\"data\":[%s]}]\n\n", typ, strings.Join(objs, ",")))
}

func (f *fakeBridge) drop() {
	f.mu.Lock()
	ch := f.cur
	f.mu.Unlock()
	close(ch)
}

func (f *fakeBridge) streamCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.streams
}

func (f *fakeBridge) putLog() []putRec {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]putRec(nil), f.puts...)
}

// stateRec is one reported state; Reported is nil if none was given.
type stateRec struct {
	ID       string
	Avail    pluginsdk.Availability
	Reason   string
	Reported map[string]any
}

// recSink records what the plugin reports.
type recSink struct {
	mu      sync.Mutex
	devices []pluginsdk.Device
	removed []string
	states  []stateRec
	logs    []string
}

func (r *recSink) UpsertDevice(d pluginsdk.Device) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.devices = append(r.devices, d)
	return nil
}

func (r *recSink) RemoveDevice(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.removed = append(r.removed, id)
	return nil
}

func (r *recSink) StateWithReason(id string, a pluginsdk.Availability, reason string, reported any) error {
	var m map[string]any
	if reported != nil {
		b, err := json.Marshal(reported)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(b, &m); err != nil {
			return err
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.states = append(r.states, stateRec{id, a, reason, m})
	return nil
}

func (r *recSink) Logf(level, format string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.logs = append(r.logs, level+": "+fmt.Sprintf(format, args...))
}

// last returns the last state reported for a capability.
func (r *recSink) last(id string) (stateRec, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.states) - 1; i >= 0; i-- {
		if r.states[i].ID == id {
			return r.states[i], true
		}
	}
	return stateRec{}, false
}

func (r *recSink) stateCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.states)
}

func (r *recSink) deviceCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.devices)
}

func (r *recSink) hasLog(sub string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, l := range r.logs {
		if strings.Contains(l, sub) {
			return true
		}
	}
	return false
}

func (r *recSink) device(id string) (pluginsdk.Device, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.devices) - 1; i >= 0; i-- {
		if r.devices[i].ExternalID == id {
			return r.devices[i], true
		}
	}
	return pluginsdk.Device{}, false
}

func waitFor(t testing.TB, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

// waitState waits until the last state of a capability satisfies cond.
func waitState(t testing.TB, s *recSink, id string, cond func(stateRec) bool) stateRec {
	t.Helper()
	var got stateRec
	waitFor(t, "state of "+id, func() bool {
		var ok bool
		got, ok = s.last(id)
		return ok && cond(got)
	})
	return got
}

// startPlugin starts a handler paired with fb (credentials in a data
// directory of its own), with short timings.
func startPlugin(t testing.TB, fb *fakeBridge, creds *credentials) (*handler, *recSink, string) {
	t.Helper()
	dir := t.TempDir()
	if creds != nil {
		if err := saveCredentials(dir, *creds); err != nil {
			t.Fatal(err)
		}
	}
	s := &recSink{}
	h := &handler{dataDir: dir, offlineGrace: time.Hour, runMin: 10 * time.Millisecond, runMax: 50 * time.Millisecond,
		pairPeriod: 10 * time.Millisecond, pairTimeout: 5 * time.Second}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := h.start(ctx, s, nil); err != nil {
		t.Fatal(err)
	}
	return h, s, dir
}

func pairedCreds(fb *fakeBridge) *credentials {
	return &credentials{BridgeID: fakeBridgeID, Host: fb.host(), AppKey: fakeKey, KeyPin: fb.pin()}
}

func capIDs(d pluginsdk.Device) []string {
	var ids []string
	for _, c := range d.Capabilities {
		ids = append(ids, c.ExternalID)
	}
	return ids
}

func capByID(t testing.TB, d pluginsdk.Device, id string) pluginsdk.Capability {
	t.Helper()
	for _, c := range d.Capabilities {
		if c.ExternalID == id {
			return c
		}
	}
	t.Fatalf("no capability %s in %v", id, capIDs(d))
	return pluginsdk.Capability{}
}

func strconvF(f float64) string { return strconv.FormatFloat(f, 'f', 6, 64) }
