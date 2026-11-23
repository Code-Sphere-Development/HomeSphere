package plugins

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"

	"smarthome/internal/launcher"
	"smarthome/internal/paths"
)

// ErrLauncherGone is returned once the connection to the launcher ended.
var ErrLauncherGone = errors.New("plugins: launcher connection lost")

// LauncherClient is the Launcher of an isolated core: it asks the
// privileged launcher process (internal/launcher) to start plugins, each
// under its own user. Only the plugin ID is sent; the launcher finds the
// executable itself and uses the same layout (internal/paths), so
// HostConfig.RunDir and HostConfig.DataDir must be PluginSockets() and
// Plugins() of that layout (Start checks this).
type LauncherClient struct {
	conn   io.ReadWriteCloser
	layout paths.Layout

	wmu sync.Mutex // serializes writes

	mu      sync.Mutex
	procs   map[string]*launchedProcess // by plugin ID, from start to exit
	ops     map[string]*pendingOp       // by plugin ID, from request to answer
	err     error                       // set when the connection ended
	closing bool                        // Close was called
}

// NewLauncherClient talks to the launcher over conn (the core's end of the
// socketpair) for the data directory dataDir.
func NewLauncherClient(conn io.ReadWriteCloser, dataDir string) *LauncherClient {
	c := &LauncherClient{conn: conn, layout: paths.New(dataDir), procs: map[string]*launchedProcess{},
		ops: map[string]*pendingOp{}}
	go c.readLoop()
	return c
}

// Isolated reports that plugins run under their own users.
func (c *LauncherClient) Isolated() bool { return true }

// Close closes the connection; the launcher then kills all plugins.
func (c *LauncherClient) Close() error {
	c.mu.Lock()
	c.closing = true
	c.mu.Unlock()
	return c.conn.Close()
}

type launchedProcess struct {
	c  *LauncherClient
	id string

	started   chan error // receives the launcher's answer to start
	isStarted bool       // guarded by c.mu
	exited    chan struct{}
	exitErr   error // set before exited is closed
}

// Start implements Launcher.
func (c *LauncherClient) Start(ctx context.Context, spec LaunchSpec) (Process, error) {
	id := spec.PluginID
	if spec.Socket != c.layout.PluginSocket(id) || spec.DataDir != c.layout.PluginData(id) {
		return nil, fmt.Errorf("plugins: paths of %s do not match the launcher's layout below %s", id, c.layout.Root)
	}
	p := &launchedProcess{c: c, id: id, started: make(chan error, 1), exited: make(chan struct{})}
	c.mu.Lock()
	switch {
	case c.err != nil:
		c.mu.Unlock()
		return nil, c.err
	case c.procs[id] != nil:
		c.mu.Unlock()
		return nil, fmt.Errorf("plugins: %s is still running", id)
	}
	c.procs[id] = p
	c.mu.Unlock()

	if err := c.send(launcher.OpStart, id); err != nil {
		c.connectionLost(err)
		return nil, err
	}
	var err error
	select {
	case err = <-p.started:
	case <-ctx.Done():
		// The launcher answers at once; stop the plugin if it was started.
		_ = c.send(launcher.OpStop, id)
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	go func() {
		select {
		case <-ctx.Done():
			_ = c.send(launcher.OpStop, id)
		case <-p.exited:
		}
	}()
	return p, nil
}

// opTimeout bounds how long Install, Rollback, Uninstall and Purge wait
// for the launcher's answer.
const opTimeout = 2 * time.Minute

// pendingOp is an install, rollback, uninstall or purge request waiting
// for the launcher's done or error event.
type pendingOp struct {
	op   string
	done chan error // buffered: receives the answer once
}

// Install has the launcher take over the market plugin unpacked in
// paths.Layout.MarketStagingDir()/<id> into MarketPluginsDir()/<id>,
// keeping the current version as the previous one. The plugin must be
// stopped.
func (c *LauncherClient) Install(ctx context.Context, id string) error {
	return c.operate(ctx, launcher.OpInstall, id)
}

// Rollback swaps market plugin id with its previous version.
func (c *LauncherClient) Rollback(ctx context.Context, id string) error {
	return c.operate(ctx, launcher.OpRollback, id)
}

// Uninstall removes every version of market plugin id; its data stays.
func (c *LauncherClient) Uninstall(ctx context.Context, id string) error {
	return c.operate(ctx, launcher.OpUninstall, id)
}

// Purge removes the data directory of removed market plugin id and
// retires its UID.
func (c *LauncherClient) Purge(ctx context.Context, id string) error {
	return c.operate(ctx, launcher.OpPurge, id)
}

// operate sends op for id and waits (at most opTimeout) for the launcher's
// answer. Only one operation per plugin can be outstanding. One the caller
// gave up on stays outstanding until the launcher answers it: the launcher
// answers in order, so a later answer is never taken for its.
func (c *LauncherClient) operate(ctx context.Context, op, id string) error {
	if !launcher.ValidPluginID(id) {
		return fmt.Errorf("plugins: invalid plugin id %q", id)
	}
	o := &pendingOp{op: op, done: make(chan error, 1)}
	c.mu.Lock()
	switch {
	case c.err != nil:
		c.mu.Unlock()
		return c.err
	case c.ops[id] != nil:
		c.mu.Unlock()
		return fmt.Errorf("plugins: another launcher operation for %s is still running", id)
	}
	c.ops[id] = o
	c.mu.Unlock()

	if err := c.send(op, id); err != nil {
		c.connectionLost(err)
		return err
	}
	t := time.NewTimer(opTimeout)
	defer t.Stop()
	select {
	case err := <-o.done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return fmt.Errorf("plugins: launcher: %s %s: no answer within %v", op, id, opTimeout)
	}
}

func (c *LauncherClient) send(op, id string) error {
	b, err := json.Marshal(launcher.Request{Op: op, PluginID: id})
	if err != nil {
		return err
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if _, err := c.conn.Write(append(b, '\n')); err != nil {
		return fmt.Errorf("%w: %v", ErrLauncherGone, err)
	}
	return nil
}

func (c *LauncherClient) readLoop() {
	sc := bufio.NewScanner(c.conn)
	sc.Buffer(make([]byte, 0, launcher.MaxLine), launcher.MaxLine)
	for sc.Scan() {
		var ev launcher.Event
		if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
			slog.Error("plugins: invalid event from launcher", "err", err)
			continue
		}
		c.handle(ev)
	}
	err := sc.Err()
	if err == nil {
		err = io.EOF
	}
	c.connectionLost(err)
}

func (c *LauncherClient) handle(ev launcher.Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ev.Op != "" {
		c.handleOp(ev)
		return
	}
	p := c.procs[ev.PluginID]
	if p == nil {
		slog.Warn("plugins: launcher event for no running plugin", "event", ev.Event, "plugin", ev.PluginID)
		return
	}
	switch ev.Event {
	case launcher.EventStarted:
		if !p.isStarted {
			p.isStarted = true
			p.started <- nil
		}
	case launcher.EventError:
		if !p.isStarted {
			delete(c.procs, ev.PluginID)
			p.started <- fmt.Errorf("plugins: launcher: %s", ev.Message)
		}
	case launcher.EventExit:
		delete(c.procs, ev.PluginID)
		switch ev.Code {
		case 0:
		case -1:
			p.exitErr = errors.New("killed by a signal")
		default:
			p.exitErr = fmt.Errorf("exit status %d", ev.Code)
		}
		if !p.isStarted { // cannot happen: started comes first
			p.started <- p.exitErr
		}
		close(p.exited)
	}
}

// handleOp delivers the answer to an install, rollback, uninstall or
// purge request (c.mu held).
func (c *LauncherClient) handleOp(ev launcher.Event) {
	o := c.ops[ev.PluginID]
	if o == nil || o.op != ev.Op {
		slog.Warn("plugins: launcher answer for no pending operation", "event", ev.Event, "op", ev.Op, "plugin", ev.PluginID)
		return
	}
	switch ev.Event {
	case launcher.EventDone:
		o.done <- nil
	case launcher.EventError:
		o.done <- fmt.Errorf("plugins: launcher: %s", ev.Message)
	default:
		slog.Warn("plugins: unexpected launcher answer", "event", ev.Event, "op", ev.Op, "plugin", ev.PluginID)
		return
	}
	delete(c.ops, ev.PluginID)
}

// connectionLost fails all pending starts, operations and running
// processes.
func (c *LauncherClient) connectionLost(cause error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return
	}
	if !c.closing {
		slog.Error("plugins: launcher connection lost", "err", cause)
	}
	c.err = ErrLauncherGone
	for id, o := range c.ops {
		delete(c.ops, id)
		o.done <- ErrLauncherGone
	}
	for id, p := range c.procs {
		delete(c.procs, id)
		if !p.isStarted {
			p.started <- ErrLauncherGone
			continue
		}
		p.exitErr = ErrLauncherGone
		close(p.exited)
	}
}

// Wait implements Process.
func (p *launchedProcess) Wait() error {
	<-p.exited
	return p.exitErr
}

// Kill implements Process.
func (p *launchedProcess) Kill() error { return p.c.send(launcher.OpKill, p.id) }
