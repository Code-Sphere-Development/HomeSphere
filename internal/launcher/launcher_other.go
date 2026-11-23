//go:build !linux

package launcher

import (
	"errors"
	"fmt"
	"net"
	"os/exec"
)

// Supported reports whether plugin isolation is available on this OS.
const Supported = false

var errUnsupported = fmt.Errorf("launcher: plugin isolation needs Linux: %w", errors.ErrUnsupported)

// platform is empty: without isolation the request loop runs (and rejects
// invalid requests) but cannot start plugins.
type platform struct{}

func (p *platform) init(Config) error { return nil }
func (p *platform) close()            {}

func (p *platform) spawn(Config, string, Target) (*exec.Cmd, error) { return nil, errUnsupported }

func (p *platform) install(Config, string) error { return errUnsupported }
func (p *platform) rollback(string) error        { return errUnsupported }
func (p *platform) uninstall(string) error       { return errUnsupported }
func (p *platform) purge(string) error           { return errUnsupported }

// ForkConfig describes the launcher process serve starts.
type ForkConfig struct {
	Node             string
	Executable       string
	DataDir          string
	PluginDirs       []string
	CoreUID, CoreGID int
}

// Fork is not supported on this OS.
func Fork(ForkConfig) (net.Conn, *exec.Cmd, error) { return nil, nil, errUnsupported }

// PrepareDataDir is not supported on this OS.
func PrepareDataDir(string, int, int) error { return errUnsupported }

// DropPrivileges is not supported on this OS.
func DropPrivileges(int, int) error { return errUnsupported }

// Run is not supported on this OS.
func Run(Config) error { return errUnsupported }
