package plugins

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"

	"smarthome/internal/launcher"
)

// LaunchSpec describes a plugin process to start. Executable is an absolute
// path (inside Dir, the plugin directory, or the interpreter of a runtime)
// and Args its arguments; DataDir is the plugin's private
// data directory and its working directory, which the launcher creates;
// Socket is the core's socket for this plugin. Env holds the
// SMARTHOME_PLUGIN_* variables ("KEY=value").
type LaunchSpec struct {
	PluginID, Executable, Dir, DataDir, Socket string
	Args                                       []string
	Env                                        []string
}

// Process is a started plugin process. Wait is called exactly once and
// returns when the process exited; Kill ends it at once.
type Process interface {
	Wait() error
	Kill() error
}

// Launcher starts plugin processes. Cancelling ctx asks the process to stop
// (SIGTERM); the host kills it if it does not exit in time.
type Launcher interface {
	Start(ctx context.Context, spec LaunchSpec) (Process, error)
}

// ExecLauncher starts plugins as child processes of the core, as the same
// user (development; isolation is the job of the privileged launcher). The
// process gets only PATH, TZ and launcher.PassedEnv from the core's
// environment besides spec.Env. Stdout and Stderr receive its output; nil
// discards it.
type ExecLauncher struct {
	Stdout, Stderr io.Writer
}

// killDelay is how long a process may take to exit after SIGTERM.
const killDelay = 5 * time.Second

// Start implements Launcher.
func (l ExecLauncher) Start(ctx context.Context, spec LaunchSpec) (Process, error) {
	if err := os.MkdirAll(spec.DataDir, 0o700); err != nil {
		return nil, fmt.Errorf("data directory: %w", err)
	}
	cmd := exec.CommandContext(ctx, spec.Executable, spec.Args...)
	cmd.Dir = spec.DataDir
	cmd.Env = append(baseEnv(), spec.Env...)
	cmd.Stdout, cmd.Stderr = l.Stdout, l.Stderr
	// Own process group: signals reach what the plugin spawned (Zigbee2MQTT).
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = killDelay
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return execProcess{cmd}, nil
}

func baseEnv() []string {
	var env []string
	for _, k := range []string{"PATH", "TZ"} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return append(env, launcher.PassedEnv()...)
}

type execProcess struct{ cmd *exec.Cmd }

func (p execProcess) Wait() error {
	err := p.cmd.Wait()
	_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL) // what the plugin left behind in its group
	return err
}
func (p execProcess) Kill() error { return syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL) }
