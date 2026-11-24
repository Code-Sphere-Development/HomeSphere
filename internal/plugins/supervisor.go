package plugins

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginpb"
	"smarthome/internal/launcher"
)

// Restart backoff: 1 s, doubling up to 5 min; reset after a plugin stayed
// ready for at least a minute.
const (
	backoffMin   = time.Second
	backoffMax   = 5 * time.Minute
	backoffReset = time.Minute
	// shutdownGrace is how long a plugin may take to exit after Shutdown.
	shutdownGrace = 5 * time.Second
)

// backoff computes restart delays.
type backoff struct{ cur time.Duration }

// next returns the delay before the next start, given how long the plugin
// was ready before it failed (0 if it never was).
func (b *backoff) next(readyFor time.Duration) time.Duration {
	switch {
	case b.cur == 0 || readyFor >= backoffReset:
		b.cur = backoffMin
	default:
		b.cur = min(2*b.cur, backoffMax)
	}
	return b.cur
}

// restartLog keeps the restart times of the last 24 hours.
type restartLog struct{ times []time.Time }

func (r *restartLog) add(t time.Time) { r.times = append(r.times, t) }

// count returns the restarts within 24 hours before now, forgetting older ones.
func (r *restartLog) count(now time.Time) int {
	cut := now.Add(-24 * time.Hour)
	i := 0
	for i < len(r.times) && !r.times[i].After(cut) {
		i++
	}
	r.times = r.times[i:]
	return len(r.times)
}

// crashLogSize is how many failure times crashLog keeps.
const crashLogSize = 16

// crashLog keeps the times of a plugin's last failures (a ring).
type crashLog struct {
	times [crashLogSize]time.Time
	next  int
}

func (c *crashLog) add(t time.Time) {
	c.times[c.next] = t
	c.next = (c.next + 1) % crashLogSize
}

// since counts the failures after t.
func (c *crashLog) since(t time.Time) int {
	n := 0
	for _, x := range c.times {
		if !x.IsZero() && x.After(t) {
			n++
		}
	}
	return n
}

// supervisor is the running supervision of one plugin.
type supervisor struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// supervise runs the plugin until ctx is cancelled: it serves the plugin's
// socket, starts the process and restarts it with backoff whenever it exits,
// loses its session or does not report Ready within plugin_start_timeout.
func (h *Host) supervise(ctx context.Context, p *plugin) {
	srv, err := h.serve(p)
	if err != nil {
		slog.Error("plugins: cannot serve plugin socket", "plugin", p.man.ID, "err", err)
		h.markUnavailable(p)
		h.fail(p, StatusFailed, err)
		return
	}
	defer srv.close()
	var bo backoff
	for {
		readyFor, err := h.runOnce(ctx, p)
		if ctx.Err() != nil {
			h.setStatus(p, StatusStopped)
			return
		}
		h.mu.Lock()
		p.crashes.add(h.now())
		h.mu.Unlock()
		h.markUnavailable(p) // the session cleanup did it if there was one; not if it never connected
		delay := bo.next(readyFor)
		slog.Warn("plugins: plugin failed, restarting", "plugin", p.man.ID, "err", err, "delay", delay)
		h.fail(p, StatusBackoff, err)
		if h.sleep(ctx, delay) != nil {
			h.setStatus(p, StatusStopped)
			return
		}
		h.mu.Lock()
		p.restarts.add(h.now())
		h.mu.Unlock()
	}
}

// runOnce starts the plugin process once and returns when it ended (or ctx
// was cancelled and the process stopped), with how long it was ready and
// why it ended.
func (h *Host) runOnce(ctx context.Context, p *plugin) (time.Duration, error) {
	drain(p.readyCh)
	drain(p.endedCh)
	h.setStatus(p, StatusStarting)

	id := p.man.ID
	dataDir := filepath.Join(h.cfg.DataDir, id) // created by the launcher
	sock := filepath.Join(h.cfg.RunDir, id+".sock")
	spec := LaunchSpec{PluginID: id, Executable: filepath.Join(p.man.Dir, p.man.Executable), Dir: p.man.Dir,
		DataDir: dataDir, Socket: sock,
		Env: []string{EnvSocket + "=" + sock, EnvData + "=" + dataDir, EnvID + "=" + id}}
	if !h.IsolationEnabled() && p.man.Runtime == RuntimeNode {
		// Only ExecLauncher needs node here; the isolating launcher resolves and checks it itself.
		node, err := launcher.NodePath()
		if err != nil {
			return 0, fmt.Errorf("launch: %w", err)
		}
		spec.Executable, spec.Args = node, []string{filepath.Join(p.man.Dir, p.man.Executable)}
	}
	procCtx, stopProc := context.WithCancel(context.WithoutCancel(ctx))
	defer stopProc()
	proc, err := h.launcher.Start(procCtx, spec)
	if err != nil {
		return 0, fmt.Errorf("launch: %w", err)
	}
	exited := make(chan error, 1)
	go func() { exited <- proc.Wait() }()

	startTimeout := h.duration(ctx, SettingStartTimeout, defaultStartTimeout)
	timer := time.NewTimer(startTimeout)
	defer timer.Stop()
	select {
	case <-p.readyCh:
	case err := <-exited:
		h.endSession(p)
		return 0, exitError(err)
	case <-timer.C:
		_ = proc.Kill()
		<-exited
		h.endSession(p)
		return 0, fmt.Errorf("plugin did not report ready within %s", startTimeout)
	case <-ctx.Done():
		h.stopProcess(p, proc, exited, stopProc)
		return 0, nil
	}

	readyAt := h.now()
	h.setStatus(p, StatusReady)
	slog.Info("plugins: plugin ready", "plugin", id)
	for {
		select {
		case err := <-exited:
			h.endSession(p)
			return h.now().Sub(readyAt), exitError(err)
		case <-p.endedCh:
			if h.readySession(id) != nil {
				continue // an earlier session ended; the plugin reconnected
			}
			// A crashing plugin's session usually ends just before its
			// process: report the exit, not the closed session.
			grace := time.NewTimer(sessionExitGrace)
			select {
			case err := <-exited:
				grace.Stop()
				return h.now().Sub(readyAt), exitError(err)
			case <-grace.C:
			}
			_ = proc.Kill()
			<-exited
			return h.now().Sub(readyAt), errors.New("plugin closed its session")
		case <-ctx.Done():
			h.stopProcess(p, proc, exited, stopProc)
			return h.now().Sub(readyAt), nil
		}
	}
}

// sessionExitGrace is how long the supervisor waits for the process to
// exit after its session ended before it kills it.
const sessionExitGrace = 200 * time.Millisecond

// stopProcess asks the plugin to exit (Shutdown, then SIGTERM through the
// launcher) and kills it after shutdownGrace.
func (h *Host) stopProcess(p *plugin, proc Process, exited <-chan error, stopProc context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	h.sendTo(ctx, p, &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_Shutdown{Shutdown: &pluginpb.Shutdown{}}})
	cancel()
	stopProc()
	t := time.NewTimer(shutdownGrace)
	defer t.Stop()
	select {
	case <-exited:
	case <-t.C:
		_ = proc.Kill()
		<-exited
	}
	h.endSession(p)
}

func exitError(err error) error {
	if err == nil {
		return errors.New("plugin exited unexpectedly")
	}
	return fmt.Errorf("plugin exited: %w", err)
}

func drain(ch chan struct{}) {
	for {
		select {
		case <-ch:
		default:
			return
		}
	}
}
