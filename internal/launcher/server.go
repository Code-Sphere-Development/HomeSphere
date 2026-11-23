package launcher

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// Environment variables a plugin gets (and nothing else besides HOME,
// LANG and PassedEnv).
const (
	EnvSocket = "SMARTHOME_PLUGIN_SOCKET"
	EnvData   = "SMARTHOME_PLUGIN_DATA"
	EnvID     = "SMARTHOME_PLUGIN_ID"
)

// EnvTestHooks switches on test-only plugin behaviour (the simulator's
// action crash, used by the acceptance tests). Set to "1" in the core's
// environment, it is handed on to the launcher and every plugin.
const EnvTestHooks = "SMARTHOME_TEST_HOOKS"

// PassedEnv is the part of the current environment handed on to the
// launcher and the plugins besides their own variables: only
// SMARTHOME_TEST_HOOKS=1, if set.
func PassedEnv() []string {
	if os.Getenv(EnvTestHooks) == "1" {
		return []string{EnvTestHooks + "=1"}
	}
	return nil
}

// killDelay is how long a plugin may take to exit after SIGTERM (op stop).
const killDelay = 5 * time.Second

// ErrUnknownPlugin is returned by Config.Resolve for an ID without a
// manifest.
var ErrUnknownPlugin = errors.New("launcher: unknown plugin")

// Target is what the launcher runs for a plugin: the absolute executable,
// its arguments and the supplementary groups the process gets besides its
// own (none by default). It is derived from the trusted manifest and the
// host filesystem only, never from the core.
type Target struct {
	Exe         string
	Args        []string
	ExtraGroups []uint32
}

// Config configures the launcher.
type Config struct {
	// DataDir is the absolute data directory; it must be owned by CoreUID.
	DataDir string
	// CoreUID and CoreGID are the user the core runs as.
	CoreUID, CoreGID int
	// Resolve returns what to run for plugin id, derived from the
	// manifests in the fixed plugin directories (ErrUnknownPlugin if none).
	// Nothing in the Target may come from the core's request.
	Resolve func(id string) (Target, error)
	// Fixed reports whether id is a plugin of the fixed plugin directories
	// (bundled or placed by hand); purge refuses those. nil: none.
	Fixed func(id string) bool
	// LoadManifest parses and validates the manifest of the plugin
	// directory dir (plugins.LoadManifest); install uses it on the copy it
	// made, never on the core's staging directory.
	LoadManifest func(dir string) (ManifestInfo, error)
	// Stderr receives the plugins' stdout and stderr; nil discards them.
	Stderr io.Writer
}

// Server runs plugins on behalf of one core connection.
type Server struct {
	cfg  Config
	plat platform

	wmu sync.Mutex
	w   io.Writer

	mu    sync.Mutex
	procs map[string]*proc
	wg    sync.WaitGroup // process waiters and stop timers
}

type proc struct {
	cmd  *exec.Cmd
	done chan struct{} // closed when the process was reaped
}

// NewServer checks the data directory and loads the UID assignments.
func NewServer(cfg Config) (*Server, error) {
	if cfg.Resolve == nil {
		return nil, errors.New("launcher: Config.Resolve is required")
	}
	s := &Server{cfg: cfg, procs: map[string]*proc{}}
	if err := s.plat.init(cfg); err != nil {
		return nil, err
	}
	return s, nil
}

// Close releases the server's resources; call it after Serve returned.
func (s *Server) Close() { s.plat.close() }

// Serve handles requests from conn until it is closed (or sends a line
// longer than MaxLine), then kills all plugins and returns once they were
// reaped. Requests are handled one at a time.
func (s *Server) Serve(conn io.ReadWriter) error {
	s.wmu.Lock()
	s.w = conn
	s.wmu.Unlock()
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 0, MaxLine), MaxLine)
	for sc.Scan() {
		s.handle(sc.Bytes())
	}
	err := sc.Err()
	s.mu.Lock()
	for _, p := range s.procs {
		_ = signalGroup(p, syscall.SIGKILL)
	}
	s.mu.Unlock()
	s.wg.Wait()
	return err
}

func (s *Server) handle(line []byte) {
	req, err := DecodeRequest(line)
	if err != nil {
		slog.Warn("launcher: request rejected", "err", err)
		s.emit(Event{Event: EventError, PluginID: lenientID(line), Message: err.Error()})
		return
	}
	switch req.Op {
	case OpStart:
		if err := s.start(req.PluginID); err != nil {
			slog.Warn("launcher: start failed", "plugin", req.PluginID, "err", err)
			s.emit(Event{Event: EventError, PluginID: req.PluginID, Message: err.Error()})
		}
	case OpStop:
		s.stop(req.PluginID)
	case OpKill:
		if p := s.proc(req.PluginID); p != nil {
			_ = signalGroup(p, syscall.SIGKILL)
		}
	case OpInstall, OpRollback, OpUninstall, OpPurge:
		if err := s.manage(req.Op, req.PluginID); err != nil {
			slog.Warn("launcher: operation failed", "op", req.Op, "plugin", req.PluginID, "err", err)
			s.emit(Event{Event: EventError, Op: req.Op, PluginID: req.PluginID, Message: err.Error()})
			return
		}
		slog.Info("launcher: operation done", "op", req.Op, "plugin", req.PluginID)
		s.emit(Event{Event: EventDone, Op: req.Op, PluginID: req.PluginID})
	}
}

// manage runs a market plugin operation. Like every request it runs in
// the request loop, so no start of the same plugin can interleave; it is
// refused while the plugin runs.
func (s *Server) manage(op, id string) error {
	if s.proc(id) != nil {
		return fmt.Errorf("launcher: plugin %s is running; stop it first", id)
	}
	switch op {
	case OpInstall:
		return s.plat.install(s.cfg, id)
	case OpRollback:
		return s.plat.rollback(id)
	case OpUninstall:
		return s.plat.uninstall(id)
	default:
		return s.plat.purge(s.cfg, id)
	}
}

// lenientID returns the plugin ID of a rejected request, if it has a valid
// one, so the core can tell which start failed.
func lenientID(line []byte) string {
	var r struct {
		PluginID string `json:"plugin_id"`
	}
	if json.Unmarshal(line, &r) == nil && ValidPluginID(r.PluginID) {
		return r.PluginID
	}
	return ""
}

func (s *Server) proc(id string) *proc {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.procs[id]
}

func (s *Server) start(id string) error {
	if s.proc(id) != nil {
		return fmt.Errorf("launcher: plugin %s is already running", id)
	}
	target, err := s.cfg.Resolve(id)
	if err != nil {
		return err
	}
	cmd, err := s.plat.spawn(s.cfg, id, target)
	if err != nil {
		return err
	}
	p := &proc{cmd: cmd, done: make(chan struct{})}
	s.mu.Lock()
	s.procs[id] = p
	s.mu.Unlock()
	slog.Info("launcher: plugin started", "plugin", id, "pid", cmd.Process.Pid)
	s.emit(Event{Event: EventStarted, PluginID: id}) // before any exit event of this process
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		_ = cmd.Wait()
		_ = signalGroup(p, syscall.SIGKILL) // what the plugin left behind in its group
		close(p.done)
		s.mu.Lock()
		delete(s.procs, id)
		s.mu.Unlock()
		code := cmd.ProcessState.ExitCode() // -1 if killed by a signal
		slog.Info("launcher: plugin exited", "plugin", id, "code", code)
		s.emit(Event{Event: EventExit, PluginID: id, Code: code})
	}()
	return nil
}

// stop sends SIGTERM to the plugin's process group and SIGKILL after
// killDelay if it is still running.
func (s *Server) stop(id string) {
	p := s.proc(id)
	if p == nil {
		return
	}
	_ = signalGroup(p, syscall.SIGTERM)
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		t := time.NewTimer(killDelay)
		defer t.Stop()
		select {
		case <-p.done:
		case <-t.C:
			_ = signalGroup(p, syscall.SIGKILL)
		}
	}()
}

// signalGroup signals the plugin's process group (the plugin is its
// leader: Setpgid).
func signalGroup(p *proc, sig syscall.Signal) error {
	return syscall.Kill(-p.cmd.Process.Pid, sig)
}

func (s *Server) emit(ev Event) {
	b, err := json.Marshal(ev)
	if err != nil {
		return
	}
	b = append(b, '\n')
	s.wmu.Lock()
	defer s.wmu.Unlock()
	if _, err := s.w.Write(b); err != nil {
		slog.Warn("launcher: cannot write event", "err", err)
	}
}
