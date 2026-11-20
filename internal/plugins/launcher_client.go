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
	err     error                       // set when the connection ended
	closing bool                        // Close was called
}

// NewLauncherClient talks to the launcher over conn (the core's end of the
// socketpair) for the data directory dataDir.
func NewLauncherClient(conn io.ReadWriteCloser, dataDir string) *LauncherClient {
	c := &LauncherClient{conn: conn, layout: paths.New(dataDir), procs: map[string]*launchedProcess{}}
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

// connectionLost fails all pending starts and running processes.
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
