// Package launcher is the privileged process that starts plugins, each
// under its own Unix user. When the core is started as root on Linux,
// "smarthome serve" forks "smarthome launcher" (which stays root and opens
// no network listener), then drops to the core user and talks to the
// launcher over an inherited socketpair, one JSON object per line:
//
//	core → launcher  {"op":"start","plugin_id":"…"}   start the plugin
//	                 {"op":"stop","plugin_id":"…"}    SIGTERM, SIGKILL after 5 s
//	                 {"op":"kill","plugin_id":"…"}    SIGKILL at once
//	launcher → core  {"event":"started","plugin_id":"…"}
//	                 {"event":"error","plugin_id":"…","message":"…"}  start failed
//	                 {"event":"exit","plugin_id":"…","code":n}       (-1: killed by a signal)
//
// The launcher accepts nothing but a plugin ID from the core: it finds the
// executable in the manifests of the fixed plugin directories it was given
// on its command line, so a compromised core cannot make it run anything
// else. It exits, killing all plugins, when the core's end of the
// socketpair closes.
//
// Layout under the data directory while isolation is on (core = the core
// user, plugin = the plugin's own UID 20000+n):
//
//	<data>/                        core   0711  traversable, not listable
//	<data>/smarthome.db*, secret.key core 0600
//	<data>/launcher/uids.json      root   0700/0600  plugin ID → UID
//	<data>/plugins/                root   0711  only the launcher creates entries
//	<data>/plugins/<id>/           plugin 0700  the plugin's data and HOME
//	<data>/run/plugins/            core   0711  the core listens here
//	<data>/run/plugins/<id>.sock   plugin 0600  only this plugin can connect
//
// The core creates and listens on each socket; the launcher hands the
// socket file to the plugin's UID before starting it. A listening socket
// keeps accepting regardless of the file's owner, and connecting needs
// write permission on the file, so no other plugin (and no other user)
// can connect to it. The core can still remove and recreate it, since it
// owns the directory.
package launcher

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
)

// Requests (Request.Op).
const (
	OpStart = "start"
	OpStop  = "stop"
	OpKill  = "kill"
)

// Events (Event.Event).
const (
	EventStarted = "started"
	EventError   = "error"
	EventExit    = "exit"
)

// MaxLine is the longest protocol line in bytes.
const MaxLine = 4096

// Request is a line from the core. It has no other fields: a line with
// any other field is rejected.
type Request struct {
	Op       string `json:"op"`
	PluginID string `json:"plugin_id"`
}

// Event is a line from the launcher. Code is the exit code of an exit
// event (-1 when the process was killed by a signal); Message is the
// reason of an error event.
type Event struct {
	Event    string `json:"event"`
	PluginID string `json:"plugin_id"`
	Code     int    `json:"code"`
	Message  string `json:"message,omitempty"`
}

// PluginIDPattern is the format of plugin IDs. The launcher builds paths
// and user assignments from them, so it allows no dots or slashes.
var PluginIDPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{1,31}$`)

// ValidPluginID reports whether id matches PluginIDPattern.
func ValidPluginID(id string) bool { return PluginIDPattern.MatchString(id) }

// DecodeRequest parses one request line strictly: unknown fields, unknown
// operations, invalid plugin IDs and trailing data are errors.
func DecodeRequest(line []byte) (Request, error) {
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	var r Request
	if err := dec.Decode(&r); err != nil {
		return Request{}, fmt.Errorf("launcher: invalid request: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return Request{}, errors.New("launcher: invalid request: trailing data")
	}
	switch r.Op {
	case OpStart, OpStop, OpKill:
	default:
		return Request{}, fmt.Errorf("launcher: unknown op %q", r.Op)
	}
	if !ValidPluginID(r.PluginID) {
		return Request{}, fmt.Errorf("launcher: invalid plugin id %q", r.PluginID)
	}
	return r, nil
}

// RunDir is the directory of the plugin sockets under the data directory;
// the core's plugins.HostConfig.RunDir must be this.
func RunDir(dataDir string) string { return filepath.Join(dataDir, "run", "plugins") }

// PluginsDir is the directory of the plugins' data directories; the core's
// plugins.HostConfig.DataDir must be this.
func PluginsDir(dataDir string) string { return filepath.Join(dataDir, "plugins") }

// SocketPath is the socket of plugin id.
func SocketPath(dataDir, id string) string { return filepath.Join(RunDir(dataDir), id+".sock") }

// PluginDataDir is the data directory of plugin id.
func PluginDataDir(dataDir, id string) string { return filepath.Join(PluginsDir(dataDir), id) }
