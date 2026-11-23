// Package supervisor holds the Docker Engine client and the app catalog of
// the supervisor binary. The supervisor owns docker.sock, so this client can
// only create containers in one hardened shape and never touches containers
// that lack the managed label.
package supervisor

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	apiBase = "http://docker/v1.41"

	// LabelManaged marks every container the supervisor may touch.
	LabelManaged = "smarthome.managed"
	// VolumePrefix is the name prefix of every volume the supervisor may
	// create, mount or remove.
	VolumePrefix = "smarthome-app-"

	stopTimeoutSeconds = 10
	defaultLogTail     = 200
	maxLogBytes        = 4 << 20  // kept payload: the newest bytes
	maxLogRead         = 64 << 20 // read bound of the whole stream
	maxLogTail         = 1000
)

var (
	// refRe limits container refs and names to a shape that cannot alter the
	// request path (no slashes, no dot segments, no query characters).
	refRe         = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
	containerIDRe = regexp.MustCompile(`^[0-9a-f]{64}$`)
	volumeRe      = regexp.MustCompile(`^smarthome-app-[a-z0-9][a-z0-9_.-]*$`)
)

func checkRef(ref string) error {
	if !refRe.MatchString(ref) || ref == "." || ref == ".." {
		return fmt.Errorf("docker: invalid container reference %q", ref)
	}
	return nil
}

// checkName validates a name given to Create or Rename.
func checkName(name string) error {
	if err := checkRef(name); err != nil {
		return err
	}
	if !strings.HasPrefix(name, VolumePrefix) {
		return fmt.Errorf("docker: container name %q must start with %s", name, VolumePrefix)
	}
	return nil
}

var (
	// ErrNotManaged is returned for containers without smarthome.managed=true.
	ErrNotManaged = errors.New("container is not managed by the supervisor")
	// ErrNotFound is returned when Docker answers 404.
	ErrNotFound = errors.New("not found")
)

// APIError is a non-2xx answer from the Docker engine.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("docker: %d %s", e.Status, e.Message)
}

// Is makes a 404 match ErrNotFound.
func (e *APIError) Is(target error) bool {
	return target == ErrNotFound && e.Status == http.StatusNotFound
}

// Container is the subset of container state the supervisor needs.
type Container struct {
	ID       string
	Name     string // without leading slash
	State    string
	Image    string
	Labels   map[string]string
	HostPort int // 0 when no port is published
}

// ContainerSpec is the complete set of inputs for Create. It has no other
// knobs on purpose: everything else is fixed in the hardened request shape.
type ContainerSpec struct {
	Image    string
	Labels   map[string]string
	Env      []string
	WebPort  int
	HostPort int
	Volumes  map[string]string // volume name -> path in the container
	CapAdd   []string
	MemoryMB int
}

// DockerVersion is the answer of /version.
type DockerVersion struct {
	Version       string
	APIVersion    string
	MinAPIVersion string
}

// Docker talks to the Docker Engine API over a Unix socket.
type Docker struct {
	client *http.Client
}

// NewDocker returns a client for the engine socket at socketPath.
func NewDocker(socketPath string) *Docker {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socketPath)
		},
		MaxIdleConns:          4,
		IdleConnTimeout:       30 * time.Second,
		ResponseHeaderTimeout: 5 * time.Minute, // pulls and stops can be slow
	}
	return &Docker{client: &http.Client{
		Transport: tr,
		// Never follow redirects: a redirect could turn one API route into another.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// do sends a request and returns the open response for 2xx (and tolerated)
// statuses. Other statuses are turned into *APIError and the body is closed.
func (d *Docker) do(ctx context.Context, method, path string, query url.Values, body any, tolerate ...int) (*http.Response, error) {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rdr = bytes.NewReader(b)
	}
	u := apiBase + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rdr)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("docker: %w", err)
	}
	if resp.StatusCode/100 == 2 {
		return resp, nil
	}
	for _, s := range tolerate {
		if resp.StatusCode == s {
			return resp, nil
		}
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var m struct {
		Message string `json:"message"`
	}
	msg := strings.TrimSpace(string(raw))
	if json.Unmarshal(raw, &m) == nil && m.Message != "" {
		msg = m.Message
	}
	return nil, &APIError{Status: resp.StatusCode, Message: msg}
}

// call is do plus optional JSON decoding of the response into out.
func (d *Docker) call(ctx context.Context, method, path string, query url.Values, body, out any, tolerate ...int) error {
	resp, err := d.do(ctx, method, path, query, body, tolerate...)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("docker: decode response: %w", err)
	}
	return nil
}

// Version returns the engine version information.
func (d *Docker) Version(ctx context.Context) (DockerVersion, error) {
	var v DockerVersion
	err := d.call(ctx, http.MethodGet, "/version", nil, nil, &v)
	return v, err
}

// splitImageRef splits repo[:tag] or repo[:tag]@digest for /images/create;
// a digest takes the place of the tag.
func splitImageRef(image string) (repo, tag string) {
	if name, digest, ok := strings.Cut(image, "@"); ok {
		repo, _ = splitImage(name)
		return repo, digest
	}
	repo, tag = splitImage(image)
	if tag == "" {
		tag = "latest"
	}
	return repo, tag
}

// escapeImagePath escapes each segment of an image name for use in a path.
func escapeImagePath(image string) string {
	parts := strings.Split(image, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
}

// Pull pulls repo:tag (or repo@digest) and consumes the progress stream.
// Any stream object with a non-empty error or errorDetail fails the pull.
func (d *Docker) Pull(ctx context.Context, image string) error {
	if err := validateAnyImage(image); err != nil {
		return fmt.Errorf("docker: %w", err)
	}
	repo, tag := splitImageRef(image)
	resp, err := d.do(ctx, http.MethodPost, "/images/create", url.Values{"fromImage": {repo}, "tag": {tag}}, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	dec := json.NewDecoder(resp.Body)
	for {
		var m struct {
			Error       string `json:"error"`
			ErrorDetail *struct {
				Message string `json:"message"`
			} `json:"errorDetail"`
		}
		if err := dec.Decode(&m); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return fmt.Errorf("docker: pull stream: %w", err)
		}
		if m.Error != "" || m.ErrorDetail != nil {
			msg := m.Error
			if msg == "" && m.ErrorDetail != nil {
				msg = m.ErrorDetail.Message
			}
			if msg == "" {
				msg = "unknown error"
			}
			return fmt.Errorf("docker: pull %s: %s", image, msg)
		}
	}
}

// ImageID returns the local image ID of image (repo:tag or repo@digest).
func (d *Docker) ImageID(ctx context.Context, image string) (string, error) {
	if err := validateAnyImage(image); err != nil {
		return "", fmt.Errorf("docker: %w", err)
	}
	var out struct {
		ID string `json:"Id"`
	}
	if err := d.call(ctx, http.MethodGet, "/images/"+escapeImagePath(pullRef(image))+"/json", nil, nil, &out); err != nil {
		return "", err
	}
	return out.ID, nil
}

func checkVolumeName(name string) error {
	if !volumeRe.MatchString(name) {
		return fmt.Errorf("volume %q is not a supervisor volume", name)
	}
	return nil
}

// CreateVolume creates a named volume. Only supervisor-prefixed names are accepted.
func (d *Docker) CreateVolume(ctx context.Context, name string, labels map[string]string) error {
	if err := checkVolumeName(name); err != nil {
		return err
	}
	l := make(map[string]string, len(labels)+1)
	for k, v := range labels {
		l[k] = v
	}
	l[LabelManaged] = "true"
	return d.call(ctx, http.MethodPost, "/volumes/create", nil,
		struct {
			Name   string
			Labels map[string]string
		}{name, l}, nil)
}

// VolumeLabels returns the labels of a supervisor-named volume; ok is false
// when it does not exist.
func (d *Docker) VolumeLabels(ctx context.Context, name string) (labels map[string]string, ok bool, err error) {
	if err := checkVolumeName(name); err != nil {
		return nil, false, err
	}
	var v struct{ Labels map[string]string }
	err = d.call(ctx, http.MethodGet, "/volumes/"+url.PathEscape(name), nil, nil, &v)
	if errors.Is(err, ErrNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return v.Labels, true, nil
}

// RemoveVolume removes a named volume. Only supervisor-named volumes that
// carry the managed label are removed.
func (d *Docker) RemoveVolume(ctx context.Context, name string) error {
	if err := checkVolumeName(name); err != nil {
		return err
	}
	var v struct{ Labels map[string]string }
	if err := d.call(ctx, http.MethodGet, "/volumes/"+url.PathEscape(name), nil, nil, &v); err != nil {
		return err
	}
	if v.Labels[LabelManaged] != "true" {
		return ErrNotManaged
	}
	return d.call(ctx, http.MethodDelete, "/volumes/"+url.PathEscape(name), nil, nil, nil)
}

// ListManagedVolumes returns the names of the supervisor volumes that carry
// the managed label and label key=value.
func (d *Docker) ListManagedVolumes(ctx context.Context, key, value string) ([]string, error) {
	filters, _ := json.Marshal(map[string][]string{"label": {LabelManaged + "=true", key + "=" + value}})
	var out struct {
		Volumes []struct {
			Name   string
			Labels map[string]string
		}
	}
	if err := d.call(ctx, http.MethodGet, "/volumes", url.Values{"filters": {string(filters)}}, nil, &out); err != nil {
		return nil, err
	}
	names := []string{}
	for _, v := range out.Volumes {
		// Defense in depth against a misbehaving filter.
		if checkVolumeName(v.Name) == nil && v.Labels[LabelManaged] == "true" && v.Labels[key] == value {
			names = append(names, v.Name)
		}
	}
	sort.Strings(names)
	return names, nil
}

type portBinding struct {
	HostIP   string `json:"HostIp"`
	HostPort string
}

type inspectResp struct {
	ID     string `json:"Id"`
	Name   string
	State  struct{ Status string }
	Config struct {
		Image  string
		Labels map[string]string
	}
	HostConfig struct {
		PortBindings map[string][]portBinding
	}
	NetworkSettings struct {
		Ports map[string][]portBinding
	}
}

type listItem struct {
	ID     string `json:"Id"`
	Names  []string
	State  string
	Image  string
	Labels map[string]string
	Ports  []struct {
		PublicPort int
		Type       string
	}
}

func firstHostPort(m map[string][]portBinding) int {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		for _, b := range m[k] {
			if p, err := strconv.Atoi(b.HostPort); err == nil && p > 0 {
				return p
			}
		}
	}
	return 0
}

// inspectRaw returns a container by ID or name. It does not check the label;
// callers that act on the container use requireManaged.
func (d *Docker) inspectRaw(ctx context.Context, ref string) (Container, error) {
	if err := checkRef(ref); err != nil {
		return Container{}, err
	}
	var r inspectResp
	if err := d.call(ctx, http.MethodGet, "/containers/"+url.PathEscape(ref)+"/json", nil, nil, &r); err != nil {
		return Container{}, err
	}
	if !containerIDRe.MatchString(r.ID) {
		return Container{}, fmt.Errorf("docker: engine returned an invalid container id %q", r.ID)
	}
	port := firstHostPort(r.NetworkSettings.Ports)
	if port == 0 {
		port = firstHostPort(r.HostConfig.PortBindings)
	}
	return Container{
		ID: r.ID, Name: strings.TrimPrefix(r.Name, "/"), State: r.State.Status,
		Image: r.Config.Image, Labels: r.Config.Labels, HostPort: port,
	}, nil
}

func isManaged(c Container) bool {
	return c.Labels[LabelManaged] == "true"
}

// requireManaged inspects ref (ID or name) and returns ErrNotManaged unless
// the container carries smarthome.managed=true. Every method that acts on an
// existing container calls it first and then uses the resolved ID.
func (d *Docker) requireManaged(ctx context.Context, ref string) (Container, error) {
	c, err := d.inspectRaw(ctx, ref)
	if err != nil {
		return Container{}, err
	}
	if !isManaged(c) {
		return Container{}, ErrNotManaged
	}
	return c, nil
}

// Inspect returns a managed container by ID or name.
func (d *Docker) Inspect(ctx context.Context, ref string) (Container, error) {
	return d.requireManaged(ctx, ref)
}

// ListManaged returns all containers (any state) with smarthome.managed=true,
// sorted by name. HostPort is filled for every state.
func (d *Docker) ListManaged(ctx context.Context) ([]Container, error) {
	filters, _ := json.Marshal(map[string][]string{"label": {LabelManaged + "=true"}})
	var items []listItem
	err := d.call(ctx, http.MethodGet, "/containers/json", url.Values{"all": {"1"}, "filters": {string(filters)}}, nil, &items)
	if err != nil {
		return nil, err
	}
	out := make([]Container, 0, len(items))
	for _, it := range items {
		c := Container{ID: it.ID, State: it.State, Image: it.Image, Labels: it.Labels}
		if len(it.Names) > 0 {
			c.Name = strings.TrimPrefix(it.Names[0], "/")
		}
		for _, p := range it.Ports {
			if p.PublicPort > 0 && (p.Type == "" || p.Type == "tcp") {
				c.HostPort = p.PublicPort
				break
			}
		}
		if !isManaged(c) { // defense in depth against a misbehaving filter
			continue
		}
		if c.HostPort == 0 {
			// Docker lists ports only for running containers. A stopped or
			// created one still owns its binding: read it from inspect.
			full, err := d.inspectRaw(ctx, c.ID)
			switch {
			case errors.Is(err, ErrNotFound):
				continue // removed since the list
			case err != nil:
				return nil, err
			}
			c.HostPort = full.HostPort
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Typed create body: there is deliberately no field for Privileged, Binds,
// Devices or NetworkMode, so they can never be sent.
type createBody struct {
	Image        string              `json:"Image"`
	Labels       map[string]string   `json:"Labels"`
	Env          []string            `json:"Env,omitempty"`
	ExposedPorts map[string]struct{} `json:"ExposedPorts"`
	HostConfig   createHostConfig    `json:"HostConfig"`
}

type createHostConfig struct {
	PortBindings  map[string][]portBinding `json:"PortBindings"`
	RestartPolicy struct {
		Name string `json:"Name"`
	} `json:"RestartPolicy"`
	CapDrop     []string      `json:"CapDrop"`
	CapAdd      []string      `json:"CapAdd,omitempty"`
	SecurityOpt []string      `json:"SecurityOpt"`
	Memory      int64         `json:"Memory"`
	MemorySwap  int64         `json:"MemorySwap"` // equal to Memory: no swap
	Mounts      []createMount `json:"Mounts,omitempty"`
}

type createMount struct {
	Type   string `json:"Type"`
	Source string `json:"Source"`
	Target string `json:"Target"`
}

func buildCreateBody(spec ContainerSpec) (createBody, error) {
	if err := validateAnyImage(spec.Image); err != nil {
		return createBody{}, fmt.Errorf("docker: %w", err)
	}
	if spec.WebPort < 1 || spec.WebPort > 65535 || spec.HostPort < 1 || spec.HostPort > 65535 {
		return createBody{}, errors.New("docker: port out of range")
	}
	if spec.MemoryMB < 64 || spec.MemoryMB > 4096 {
		return createBody{}, errors.New("docker: memory out of range")
	}
	for _, c := range spec.CapAdd {
		if !allowedCaps[c] {
			return createBody{}, fmt.Errorf("docker: capability %q is not allowed", c)
		}
	}
	labels := make(map[string]string, len(spec.Labels)+1)
	for k, v := range spec.Labels {
		labels[k] = v
	}
	labels[LabelManaged] = "true"

	key := strconv.Itoa(spec.WebPort) + "/tcp"
	b := createBody{
		Image:        pullRef(spec.Image),
		Labels:       labels,
		Env:          spec.Env,
		ExposedPorts: map[string]struct{}{key: {}},
	}
	hc := &b.HostConfig
	hc.PortBindings = map[string][]portBinding{key: {{HostIP: "127.0.0.1", HostPort: strconv.Itoa(spec.HostPort)}}}
	hc.RestartPolicy.Name = "unless-stopped"
	hc.CapDrop = []string{"ALL"}
	hc.CapAdd = spec.CapAdd
	hc.SecurityOpt = []string{"no-new-privileges"}
	hc.Memory = int64(spec.MemoryMB) * 1024 * 1024
	hc.MemorySwap = hc.Memory
	names := make([]string, 0, len(spec.Volumes))
	for n := range spec.Volumes {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if err := checkVolumeName(n); err != nil {
			return createBody{}, err
		}
		if p := spec.Volumes[n]; !path.IsAbs(p) || path.Clean(p) != p || p == "/" {
			return createBody{}, fmt.Errorf("docker: volume path %q is not absolute", spec.Volumes[n])
		}
		hc.Mounts = append(hc.Mounts, createMount{Type: "volume", Source: n, Target: spec.Volumes[n]})
	}
	return b, nil
}

// Create creates (but does not start) a container in the hardened shape and
// returns its ID. The managed label is always added.
func (d *Docker) Create(ctx context.Context, name string, spec ContainerSpec) (string, error) {
	if err := checkName(name); err != nil {
		return "", err
	}
	body, err := buildCreateBody(spec)
	if err != nil {
		return "", err
	}
	var out struct {
		ID string `json:"Id"`
	}
	if err := d.call(ctx, http.MethodPost, "/containers/create", url.Values{"name": {name}}, body, &out); err != nil {
		return "", err
	}
	if !containerIDRe.MatchString(out.ID) {
		return "", fmt.Errorf("docker: engine returned an invalid container id %q", out.ID)
	}
	return out.ID, nil
}

// act runs a mutating call on a container after the managed check.
func (d *Docker) act(ctx context.Context, ref, method, op string, query url.Values, tolerate ...int) error {
	c, err := d.requireManaged(ctx, ref)
	if err != nil {
		return err
	}
	path := "/containers/" + url.PathEscape(c.ID)
	if op != "" {
		path += "/" + op
	}
	return d.call(ctx, method, path, query, nil, nil, tolerate...)
}

// Start starts a managed container; an already running one is not an error.
func (d *Docker) Start(ctx context.Context, ref string) error {
	return d.act(ctx, ref, http.MethodPost, "start", nil, http.StatusNotModified)
}

// Stop stops a managed container; an already stopped one is not an error.
func (d *Docker) Stop(ctx context.Context, ref string) error {
	return d.act(ctx, ref, http.MethodPost, "stop", url.Values{"t": {strconv.Itoa(stopTimeoutSeconds)}}, http.StatusNotModified)
}

// Restart restarts a managed container.
func (d *Docker) Restart(ctx context.Context, ref string) error {
	return d.act(ctx, ref, http.MethodPost, "restart", url.Values{"t": {strconv.Itoa(stopTimeoutSeconds)}})
}

// Rename renames a managed container.
func (d *Docker) Rename(ctx context.Context, ref, newName string) error {
	if err := checkName(newName); err != nil {
		return err
	}
	return d.act(ctx, ref, http.MethodPost, "rename", url.Values{"name": {newName}})
}

// Remove force-removes a managed container. Volumes are kept.
func (d *Docker) Remove(ctx context.Context, ref string) error {
	return d.act(ctx, ref, http.MethodDelete, "", url.Values{"force": {"1"}, "v": {"0"}})
}

// Logs returns the last tail lines of a managed container (stdout and
// stderr), demultiplexed and without trailing newlines.
func (d *Docker) Logs(ctx context.Context, ref string, tail int) ([]string, error) {
	c, err := d.requireManaged(ctx, ref)
	if err != nil {
		return nil, err
	}
	if tail <= 0 {
		tail = defaultLogTail
	}
	if tail > maxLogTail {
		tail = maxLogTail
	}
	q := url.Values{"stdout": {"1"}, "stderr": {"1"}, "tail": {strconv.Itoa(tail)}}
	resp, err := d.do(ctx, http.MethodGet, "/containers/"+url.PathEscape(c.ID)+"/logs", q, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return demuxLines(io.LimitReader(resp.Body, maxLogRead))
}

// demuxLines reads Docker's multiplexed stream (8-byte header: stream type,
// 3 zero bytes, big-endian payload size) and splits the payload into lines.
// Only the newest maxLogBytes are kept; a line cut by that cap is dropped.
func demuxLines(r io.Reader) ([]string, error) {
	var payload bytes.Buffer
	truncated := false
	// keepNewest drops all but the last maxLogBytes of the payload.
	keepNewest := func() {
		if payload.Len() <= maxLogBytes {
			return
		}
		tail := append([]byte(nil), payload.Bytes()[payload.Len()-maxLogBytes:]...)
		payload.Reset()
		payload.Write(tail)
		truncated = true
	}
	hdr := make([]byte, 8)
	for {
		if _, err := io.ReadFull(r, hdr); err != nil {
			// A clean end or a stream cut by the size cap ends the output.
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				break
			}
			return nil, fmt.Errorf("docker: logs stream: %w", err)
		}
		n := int64(binary.BigEndian.Uint32(hdr[4:8]))
		if n > maxLogBytes {
			return nil, fmt.Errorf("docker: logs frame of %d bytes exceeds the %d byte cap", n, maxLogBytes)
		}
		_, err := io.CopyN(&payload, r, n)
		if payload.Len() > 2*maxLogBytes { // trim in batches, not per frame
			keepNewest()
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, fmt.Errorf("docker: logs stream: %w", err)
		}
	}
	keepNewest()
	text := payload.String()
	if truncated {
		if i := strings.IndexByte(text, '\n'); i >= 0 {
			text = text[i+1:]
		} else {
			text = ""
		}
	}
	text = strings.TrimRight(text, "\r\n")
	if text == "" {
		return []string{}, nil
	}
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, "\r")
	}
	return lines, nil
}
