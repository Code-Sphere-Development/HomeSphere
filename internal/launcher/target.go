package launcher

import (
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"
)

// Manifest runtimes and devices the launcher knows (plugins.Manifest).
const (
	RuntimeNode  = "node"
	DeviceSerial = "serial"
)

// EnvNode names the node binary for plugins with runtime node; otherwise
// "node" is looked up in PATH.
const EnvNode = "SMARTHOME_NODE"

// serialByIDDir lists the serial adapters by their stable names.
const serialByIDDir = "/dev/serial/by-id"

// ManifestInfo is the part of a trusted plugin manifest that decides what
// the launcher starts. Dir is the plugin directory, Executable the
// manifest's executable (the script for runtime node).
type ManifestInfo struct {
	ID           string
	Dir          string
	ManifestName string
	Executable   string
	Runtime      string
	Builtin      bool
	Devices      []string
	// Node is the node binary for runtime node (absolute); empty: the
	// launcher's own lookup (EnvNode, else a fixed safe PATH).
	Node string
}

// safePath is where the root launcher looks for node when serve passed none:
// its environment has no PATH of its own.
const safePath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// NodePath returns the absolute path of the node binary: $SMARTHOME_NODE,
// else the first "node" in PATH.
func NodePath() (string, error) {
	p := os.Getenv(EnvNode)
	if p == "" {
		var err error
		if p, err = exec.LookPath("node"); err != nil {
			return "", fmt.Errorf("launcher: node not found (set %s): %w", EnvNode, err)
		}
	}
	return filepath.Abs(p)
}

// launcherNode is the node binary the root launcher uses.
func launcherNode(explicit string) (string, error) {
	if explicit != "" {
		if !filepath.IsAbs(explicit) {
			return "", fmt.Errorf("launcher: node path %q is not absolute", explicit)
		}
		return explicit, nil
	}
	if p := os.Getenv(EnvNode); p != "" {
		return filepath.Abs(p)
	}
	for _, d := range filepath.SplitList(safePath) {
		p := filepath.Join(d, "node")
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0 {
			return p, nil
		}
	}
	return "", fmt.Errorf("launcher: node not found in %s (set %s)", safePath, EnvNode)
}

// ResolveTarget derives the Target for a manifest the launcher trusts: the
// executable (or, for runtime node, the node binary and the script) must be
// owned by root and not writable by others, see TrustedExecutable. Serial
// devices are only honored for builtin plugins.
func ResolveTarget(m ManifestInfo) (Target, error) {
	script, err := TrustedExecutable(m.Dir, m.ManifestName, m.Executable)
	if err != nil {
		return Target{}, err
	}
	t := Target{Exe: script}
	switch m.Runtime {
	case "":
	case RuntimeNode:
		node, err := launcherNode(m.Node)
		if err != nil {
			return Target{}, err
		}
		if node, err = trustedBinary(node); err != nil {
			return Target{}, err
		}
		t = Target{Exe: node, Args: []string{script}}
	default:
		return Target{}, fmt.Errorf("launcher: unknown runtime %q", m.Runtime)
	}
	if slices.Contains(m.Devices, DeviceSerial) {
		if !m.Builtin {
			return Target{}, fmt.Errorf("launcher: devices are only allowed for builtin plugins")
		}
		t.ExtraGroups = serialGroups(serialByIDDir)
	}
	return t, nil
}

// trustedBinary resolves symlinks of path and requires the file and every
// directory up to / to be owned by root and not writable by others.
func trustedBinary(path string) (string, error) {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", fmt.Errorf("launcher: %w", err)
	}
	if err := checkRootOwned(real, false); err != nil {
		return "", err
	}
	for d := filepath.Dir(real); ; d = filepath.Dir(d) {
		if err := checkRootOwned(d, true); err != nil {
			return "", err
		}
		if d == filepath.Dir(d) {
			break
		}
	}
	return real, nil
}

// serialGroups returns the groups owning the devices dir/* point to (the
// serial adapters, character devices only, never root's group) plus the dialout group if it exists, sorted and unique.
func serialGroups(dir string) []uint32 {
	var gids []uint32
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		fi, err := os.Stat(filepath.Join(dir, e.Name())) // follows the symlink
		if err != nil {
			continue
		}
		if fi.Mode()&os.ModeCharDevice == 0 {
			continue
		}
		if st, ok := fi.Sys().(*syscall.Stat_t); ok && st.Gid != 0 {
			gids = append(gids, st.Gid)
		}
	}
	if g, err := user.LookupGroup("dialout"); err == nil {
		if n, err := strconv.ParseUint(g.Gid, 10, 32); err == nil && n != 0 {
			gids = append(gids, uint32(n))
		}
	}
	slices.Sort(gids)
	return slices.Compact(gids)
}
