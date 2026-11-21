package launcher

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// rootUID is the owner trusted files must have; tests replace it.
var rootUID uint32

// TrustedExecutable checks that root alone controls what the launcher is
// about to run for a plugin and returns the executable's resolved path.
// The plugin directory, its manifest (manifestName) and the executable
// (exeRel, relative to the directory) must be owned by root and not
// writable by group or others; every directory on the way from the plugin
// directory to the executable as well. The executable may be a symlink
// only to a file inside the plugin directory, and it must not have the
// setuid or setgid bit.
func TrustedExecutable(pluginDir, manifestName, exeRel string) (string, error) {
	if err := checkRootOwned(pluginDir, true); err != nil {
		return "", err
	}
	if err := checkRootOwned(filepath.Join(pluginDir, manifestName), false); err != nil {
		return "", err
	}
	if !filepath.IsLocal(exeRel) {
		return "", fmt.Errorf("launcher: executable %q is not inside the plugin directory", exeRel)
	}
	realDir, err := filepath.EvalSymlinks(pluginDir) // its parents may be symlinks
	if err != nil {
		return "", fmt.Errorf("launcher: plugin directory: %w", err)
	}
	exe, err := filepath.EvalSymlinks(filepath.Join(realDir, exeRel))
	if err != nil {
		return "", fmt.Errorf("launcher: executable: %w", err)
	}
	rel, err := filepath.Rel(realDir, exe)
	if err != nil || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("launcher: executable %s points outside the plugin directory %s", exeRel, pluginDir)
	}
	parts := strings.Split(rel, string(filepath.Separator))
	cur := realDir
	for i, part := range parts {
		cur = filepath.Join(cur, part)
		if err := checkRootOwned(cur, i < len(parts)-1); err != nil {
			return "", err
		}
	}
	return exe, nil
}

// checkRootOwned requires path to be a directory (dir) or regular file,
// not a symlink, owned by root and not writable by group or others.
func checkRootOwned(path string, dir bool) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("launcher: %w", err)
	}
	if dir && !fi.IsDir() {
		return fmt.Errorf("launcher: %s is not a directory (symlinks are not accepted here)", path)
	}
	if !dir && !fi.Mode().IsRegular() {
		return fmt.Errorf("launcher: %s is not a regular file (symlinks are not accepted here)", path)
	}
	if !dir && fi.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 {
		return fmt.Errorf("launcher: %s has the setuid or setgid bit", path)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != rootUID || fi.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("launcher: %s must be owned by root and writable only by root", path)
	}
	return nil
}
