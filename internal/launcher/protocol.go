// Package launcher is the privileged process that starts plugins, each
// under its own Unix user. When the core is started as root on Linux,
// "smarthome serve" forks "smarthome launcher" (which stays root and opens
// no network listener), then drops to the core user and talks to the
// launcher over an inherited socketpair, one JSON object per line:
//
//	core → launcher  {"op":"start","plugin_id":"…"}   start the plugin
//	                 {"op":"stop","plugin_id":"…"}    SIGTERM, SIGKILL after 5 s
//	                 {"op":"kill","plugin_id":"…"}    SIGKILL at once
//	                 {"op":"install","plugin_id":"…"}   take over a market plugin (below)
//	                 {"op":"rollback","plugin_id":"…"}  swap it with its previous version
//	                 {"op":"uninstall","plugin_id":"…"} remove it (all versions)
//	                 {"op":"purge","plugin_id":"…"}     remove its data and retire its UID
//	launcher → core  {"event":"started","plugin_id":"…"}
//	                 {"event":"error","plugin_id":"…","message":"…"}  start failed
//	                 {"event":"exit","plugin_id":"…","code":n}       (-1: killed by a signal)
//	                 {"event":"done","op":"…","plugin_id":"…"}       install … purge succeeded
//	                 {"event":"error","op":"…","plugin_id":"…","message":"…"}  … failed
//
// Market plugins: the core downloads, verifies and unpacks a plugin into
// <data>/core/market/staging/<id>/, which it owns. install copies that
// tree into the root-owned <data>/market/plugins/<id> (the previous
// version moves to <id>.prev), checking it again on the way: the launcher
// trusts neither the content nor the core, which can change the staging
// directory while it is being read. rollback swaps <id> and <id>.prev,
// uninstall removes both, purge removes the plugin's data directory
// <data>/plugins/<id> and retires its UID (never assigned again); purge
// is refused for plugins of the fixed directories and for market plugins
// not yet uninstalled. All four are refused while the plugin runs and
// answer with done or an error carrying the op.
//
// The launcher accepts nothing but a plugin ID from the core: it finds the
// executable in the manifests of the fixed plugin directories it was given
// on its command line, so a compromised core cannot make it run anything
// else. It exits, killing all plugins, when the core's end of the
// socketpair closes.
//
// The data directory layout is internal/paths. With isolation, <data>,
// run/, launcher/ and plugins/ belong to root; the core owns only core/
// and run/plugins/, so it cannot rename or replace the launcher's state.
//
// The core creates and listens on each socket in run/plugins/; the
// launcher hands the socket file to the plugin's UID before starting it.
// A listening socket keeps accepting regardless of the file's owner, and
// connecting needs write permission on the file, so no other plugin (and
// no other user) can connect to it. The core can still remove and
// recreate it, since it owns the directory.
package launcher

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
)

// Requests (Request.Op).
const (
	OpStart = "start"
	OpStop  = "stop"
	OpKill  = "kill"

	OpInstall   = "install"
	OpRollback  = "rollback"
	OpUninstall = "uninstall"
	OpPurge     = "purge"
)

// Events (Event.Event).
const (
	EventStarted = "started"
	EventError   = "error"
	EventExit    = "exit"
	EventDone    = "done"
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
// reason of an error event. Op is the operation a done event (or the
// error event of install, rollback, uninstall or purge) answers; it is
// empty for start errors.
type Event struct {
	Event    string `json:"event"`
	Op       string `json:"op,omitempty"`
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
	case OpStart, OpStop, OpKill, OpInstall, OpRollback, OpUninstall, OpPurge:
	default:
		return Request{}, fmt.Errorf("launcher: unknown op %q", r.Op)
	}
	if !ValidPluginID(r.PluginID) {
		return Request{}, fmt.Errorf("launcher: invalid plugin id %q", r.PluginID)
	}
	return r, nil
}
