package supervisor

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakeRequest is one request seen by the fake engine.
type fakeRequest struct {
	Method string
	Path   string // without the /v1.41 prefix
	Query  string
	Body   []byte
}

type fakeContainer struct {
	ID       string
	Name     string
	Image    string
	State    string
	Labels   map[string]string
	HostPort int
	WebPort  int
	Logs     []byte // raw multiplexed stream
	Create   map[string]any
}

// fakeDocker is an in-memory Docker Engine API on a Unix socket. It is meant
// to be reused by the manager tests in this package.
type fakeDocker struct {
	t      *testing.T
	Socket string

	mu         sync.Mutex
	requests   []fakeRequest
	containers map[string]*fakeContainer // by ID
	images     map[string]string         // "repo:tag" -> image ID
	volumes    map[string]map[string]string
	seq        int

	// Failure injection.
	FailPull       bool
	FailStart      map[string]bool // by container name
	FailCreate     bool
	FailStop       map[string]bool // by container name
	FailRemove     map[string]bool // by container name
	FailRenameTo   map[string]bool // by new name
	BeforeCreate   func()          // runs while a create is pending, without the fake lock
	FailStartOnce  map[string]bool // by container name; consumed by the first failing start
	NewImageOnPull bool            // a pull replaces an existing local image ID
	IgnoreFilter   bool            // /containers/json returns every container
	Redirect       bool            // /version answers 301 to /containers/json
	BadInspectID   bool            // container inspect returns a malformed Id
	BadCreateID    bool            // container create returns a malformed Id
}

func newFakeDocker(t *testing.T) *fakeDocker {
	t.Helper()
	// macOS limits Unix socket paths to ~104 bytes; t.TempDir() is too long.
	dir, err := os.MkdirTemp("", "sv")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeDocker{
		t: t, Socket: filepath.Join(dir, "d.sock"),
		containers: map[string]*fakeContainer{},
		images:     map[string]string{},
		volumes:    map[string]map[string]string{},
		FailStart:  map[string]bool{}, FailStartOnce: map[string]bool{}, FailStop: map[string]bool{}, FailRemove: map[string]bool{}, FailRenameTo: map[string]bool{},
	}
	ln, err := net.Listen("unix", f.Socket)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(f.handle))
	srv.Listener.Close()
	srv.Listener = ln
	srv.Start()
	t.Cleanup(func() {
		srv.Close()
		os.RemoveAll(dir)
	})
	return f
}

// muxFrame builds one frame of Docker's multiplexed log stream.
func muxFrame(stream byte, text string) []byte {
	h := make([]byte, 8)
	h[0] = stream
	binary.BigEndian.PutUint32(h[4:], uint32(len(text)))
	return append(h, text...)
}

func fakeImageID(ref string) string {
	sum := sha256.Sum256([]byte(ref))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// AddContainer seeds a container (e.g. a foreign one without labels).
func (f *fakeDocker) AddContainer(name, state string, labels map[string]string) *fakeContainer {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.add(name, "foreign:1", state, labels, 0, 0)
}

func (f *fakeDocker) add(name, image, state string, labels map[string]string, web, host int) *fakeContainer {
	f.seq++
	c := &fakeContainer{
		ID: fmt.Sprintf("%064x", f.seq), Name: name, Image: image,
		State: state, Labels: labels, WebPort: web, HostPort: host,
	}
	f.containers[c.ID] = c
	return c
}

// Requests returns every recorded request.
func (f *fakeDocker) Requests() []fakeRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeRequest(nil), f.requests...)
}

// Mutating returns the recorded requests that are not GET.
func (f *fakeDocker) Mutating() []fakeRequest {
	var out []fakeRequest
	for _, r := range f.Requests() {
		if r.Method != http.MethodGet {
			out = append(out, r)
		}
	}
	return out
}

// Container returns the container with the given name, or nil.
func (f *fakeDocker) Container(name string) *fakeContainer {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.byRef(name)
}

func (f *fakeDocker) byRef(ref string) *fakeContainer {
	ref = strings.TrimPrefix(ref, "/")
	if c, ok := f.containers[ref]; ok {
		return c
	}
	for _, c := range f.containers {
		if c.Name == ref {
			return c
		}
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func apiErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"message": msg})
}

func (f *fakeDocker) handle(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	p := strings.TrimPrefix(r.URL.Path, "/v1.41")
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, fakeRequest{r.Method, p, r.URL.RawQuery, body})
	q := r.URL.Query()

	switch {
	case p == "/version" && r.Method == http.MethodGet && f.Redirect:
		w.Header().Set("Location", "/v1.41/containers/json")
		w.WriteHeader(301)
	case p == "/version" && r.Method == http.MethodGet:
		writeJSON(w, 200, map[string]string{"Version": "27.0.0", "ApiVersion": "1.46", "MinAPIVersion": "1.24"})
	case p == "/images/create" && r.Method == http.MethodPost:
		f.pull(w, q.Get("fromImage"), q.Get("tag"))
	case strings.HasPrefix(p, "/images/") && strings.HasSuffix(p, "/json"):
		ref := strings.TrimSuffix(strings.TrimPrefix(p, "/images/"), "/json")
		id, ok := f.images[ref]
		if !ok {
			apiErr(w, 404, "No such image: "+ref)
			return
		}
		writeJSON(w, 200, map[string]string{"Id": id})
	case p == "/volumes/create" && r.Method == http.MethodPost:
		var in struct {
			Name   string
			Labels map[string]string
		}
		_ = json.Unmarshal(body, &in)
		f.volumes[in.Name] = in.Labels
		writeJSON(w, 201, map[string]any{"Name": in.Name, "Labels": in.Labels})
	case p == "/volumes" && r.Method == http.MethodGet:
		var flt map[string][]string
		_ = json.Unmarshal([]byte(q.Get("filters")), &flt)
		vols := []map[string]any{}
		for name, labels := range f.volumes {
			if matchLabels(labels, flt["label"]) {
				vols = append(vols, map[string]any{"Name": name, "Labels": labels})
			}
		}
		writeJSON(w, 200, map[string]any{"Volumes": vols, "Warnings": nil})
	case strings.HasPrefix(p, "/volumes/") && r.Method == http.MethodGet:
		name := strings.TrimPrefix(p, "/volumes/")
		labels, ok := f.volumes[name]
		if !ok {
			apiErr(w, 404, "No such volume: "+name)
			return
		}
		writeJSON(w, 200, map[string]any{"Name": name, "Labels": labels})
	case strings.HasPrefix(p, "/volumes/") && r.Method == http.MethodDelete:
		name := strings.TrimPrefix(p, "/volumes/")
		if _, ok := f.volumes[name]; !ok {
			apiErr(w, 404, "No such volume: "+name)
			return
		}
		delete(f.volumes, name)
		w.WriteHeader(204)
	case p == "/containers/json" && r.Method == http.MethodGet:
		f.list(w, q.Get("filters"))
	case p == "/containers/create" && r.Method == http.MethodPost:
		f.create(w, q.Get("name"), body)
	case strings.HasPrefix(p, "/containers/"):
		f.containerOp(w, r, p, q.Get("name"), q.Get("tail"))
	default:
		apiErr(w, 404, "page not found")
	}
}

func (f *fakeDocker) pull(w http.ResponseWriter, repo, tag string) {
	w.WriteHeader(200)
	enc := json.NewEncoder(w)
	_ = enc.Encode(map[string]string{"status": "Pulling from " + repo})
	if f.FailPull {
		_ = enc.Encode(map[string]any{"errorDetail": map[string]string{"message": "pull access denied"}, "error": "pull access denied"})
		return
	}
	ref := repo + ":" + tag
	if strings.HasPrefix(tag, "sha256:") {
		ref = repo + "@" + tag // a pull by digest
	}
	if _, ok := f.images[ref]; !ok {
		f.images[ref] = fakeImageID(ref)
	} else if f.NewImageOnPull {
		f.images[ref] = fakeImageID(ref + "#new")
	}
	_ = enc.Encode(map[string]string{"status": "Status: Downloaded newer image for " + ref})
}

func (f *fakeDocker) list(w http.ResponseWriter, filters string) {
	var flt map[string][]string
	_ = json.Unmarshal([]byte(filters), &flt)
	out := []map[string]any{}
	for _, c := range f.sorted() {
		if !f.IgnoreFilter && !matchLabels(c.Labels, flt["label"]) {
			continue
		}
		// Like Docker: the list reports published ports only for running
		// containers. Inspect keeps HostConfig.PortBindings in every state.
		ports := []map[string]any{}
		if c.HostPort > 0 && c.State == "running" {
			ports = append(ports, map[string]any{"IP": "127.0.0.1", "PrivatePort": c.WebPort, "PublicPort": c.HostPort, "Type": "tcp"})
		}
		out = append(out, map[string]any{"Id": c.ID, "Names": []string{"/" + c.Name}, "State": c.State, "Image": c.Image, "Labels": c.Labels, "Ports": ports})
	}
	writeJSON(w, 200, out)
}

func (f *fakeDocker) sorted() []*fakeContainer {
	var out []*fakeContainer
	for _, c := range f.containers {
		out = append(out, c)
	}
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j].Name < out[i].Name {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func matchLabels(have map[string]string, want []string) bool {
	for _, w := range want {
		k, v, hasV := strings.Cut(w, "=")
		got, ok := have[k]
		if !ok || (hasV && got != v) {
			return false
		}
	}
	return true
}

func (f *fakeDocker) create(w http.ResponseWriter, name string, body []byte) {
	if f.BeforeCreate != nil {
		f.mu.Unlock()
		f.BeforeCreate()
		f.mu.Lock()
	}
	if f.FailCreate {
		apiErr(w, 500, "create failed")
		return
	}
	if f.byRef(name) != nil {
		apiErr(w, 409, "Conflict. The container name is already in use")
		return
	}
	var raw map[string]any
	_ = json.Unmarshal(body, &raw)
	var in struct {
		Image      string
		Labels     map[string]string
		HostConfig struct {
			PortBindings map[string][]struct{ HostIp, HostPort string }
		}
	}
	_ = json.Unmarshal(body, &in)
	c := f.add(name, in.Image, "created", in.Labels, 0, 0)
	for k, b := range in.HostConfig.PortBindings {
		c.WebPort, _ = strconv.Atoi(strings.TrimSuffix(k, "/tcp"))
		if len(b) > 0 {
			c.HostPort, _ = strconv.Atoi(b[0].HostPort)
		}
	}
	c.Create = raw
	id := c.ID
	if f.BadCreateID {
		id = "../images/x"
	}
	writeJSON(w, 201, map[string]any{"Id": id, "Warnings": []string{}})
}

func (f *fakeDocker) containerOp(w http.ResponseWriter, r *http.Request, p, newName, tail string) {
	rest := strings.TrimPrefix(p, "/containers/")
	ref, op, _ := strings.Cut(rest, "/")
	c := f.byRef(ref)
	if c == nil {
		apiErr(w, 404, "No such container: "+ref)
		return
	}
	switch {
	case op == "json" && r.Method == http.MethodGet:
		ports := map[string]any{}
		binds := map[string]any{}
		if c.HostPort > 0 {
			key := fmt.Sprintf("%d/tcp", c.WebPort)
			b := []map[string]string{{"HostIp": "127.0.0.1", "HostPort": strconv.Itoa(c.HostPort)}}
			binds[key] = b
			if c.State == "running" { // NetworkSettings only while running
				ports[key] = b
			}
		}
		id := c.ID
		if f.BadInspectID {
			id = "../images/x"
		}
		writeJSON(w, 200, map[string]any{
			"Id": id, "Name": "/" + c.Name,
			"State":           map[string]string{"Status": c.State},
			"Config":          map[string]any{"Image": c.Image, "Labels": c.Labels},
			"HostConfig":      map[string]any{"PortBindings": binds},
			"NetworkSettings": map[string]any{"Ports": ports},
		})
	case op == "start" && r.Method == http.MethodPost:
		if f.FailStartOnce[c.Name] {
			delete(f.FailStartOnce, c.Name)
			apiErr(w, 500, "cannot start container "+c.Name)
			return
		}
		if f.FailStart[c.Name] {
			apiErr(w, 500, "cannot start container "+c.Name)
			return
		}
		if c.State == "running" {
			w.WriteHeader(304)
			return
		}
		c.State = "running"
		w.WriteHeader(204)
	case op == "stop" && r.Method == http.MethodPost:
		if f.FailStop[c.Name] {
			apiErr(w, 500, "cannot stop container "+c.Name)
			return
		}
		if c.State != "running" {
			w.WriteHeader(304)
			return
		}
		c.State = "exited"
		w.WriteHeader(204)
	case op == "restart" && r.Method == http.MethodPost:
		c.State = "running"
		w.WriteHeader(204)
	case op == "rename" && r.Method == http.MethodPost:
		if f.FailRenameTo[newName] {
			apiErr(w, 500, "cannot rename to "+newName)
			return
		}
		if f.byRef(newName) != nil {
			apiErr(w, 409, "Conflict. The container name is already in use")
			return
		}
		c.Name = newName
		w.WriteHeader(204)
	case op == "logs" && r.Method == http.MethodGet:
		w.Header().Set("Content-Type", "application/vnd.docker.multiplexed-stream")
		_, _ = w.Write(c.Logs)
	case op == "" && r.Method == http.MethodDelete:
		if f.FailRemove[c.Name] {
			apiErr(w, 500, "cannot remove container "+c.Name)
			return
		}
		delete(f.containers, c.ID)
		w.WriteHeader(204)
	default:
		apiErr(w, 404, "page not found")
	}
}
