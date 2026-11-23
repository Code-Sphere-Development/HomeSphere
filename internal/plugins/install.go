package plugins

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"smarthome/internal/pluginpkg"
)

// PluginInstaller puts market plugins in place (spec §6.2): Install moves
// the staged copy of a plugin (<data>/core/market/staging/<id>) into the
// market plugin directory and keeps the current version as the previous
// one, Rollback swaps the current and the previous version, Uninstall
// removes all versions and Purge the plugin's data directory. Every
// operation needs the plugin stopped (Host.Stopped); Host.Rescan makes the
// result effective.
type PluginInstaller interface {
	Install(ctx context.Context, id string) error
	Rollback(ctx context.Context, id string) error
	Uninstall(ctx context.Context, id string) error
	Purge(ctx context.Context, id string) error
}

// With isolation the privileged launcher installs (root-owned copies);
// without it ExecInstaller does the same as the core's user.
var (
	_ PluginInstaller = (*LauncherClient)(nil)
	_ PluginInstaller = ExecInstaller{}
)

// Versions of a market plugin next to <id> in the market directory, as the
// launcher keeps them (internal/launcher).
const (
	suffixNew  = ".new"  // being installed
	suffixPrev = ".prev" // the previous version (rollback target)
	suffixSwap = ".swap" // transient during rollback
)

// ExecInstaller is the PluginInstaller without isolation (development,
// macOS, ExecLauncher): the core performs the launcher's steps itself, as
// its own user and without changing owners. MarketDir is
// <data>/market/plugins, StagingDir <data>/core/market/staging and DataDir
// the parent of the plugins' data directories (<data>/plugins, like
// HostConfig.DataDir).
//
// There is no privilege boundary here, so the copy works on paths; it
// still refuses what the launcher refuses (symlinks, hard links, special
// files, the size limits, a builtin manifest or one with another ID).
type ExecInstaller struct {
	MarketDir, StagingDir, DataDir string
}

// Install implements PluginInstaller: staging/<id> is copied to
// <market>/<id>.new (directories 0755, files 0644, the manifest's
// executable 0755 unless node runs it), checked, and swapped in; the
// current <id> becomes <id>.prev.
func (i ExecInstaller) Install(ctx context.Context, id string) error {
	if err := checkInstallID(ctx, id); err != nil {
		return err
	}
	src := filepath.Join(i.StagingDir, id)
	if fi, err := os.Lstat(src); err != nil {
		return fmt.Errorf("plugins: install %s: staging directory: %w", id, err)
	} else if !fi.IsDir() {
		return fmt.Errorf("plugins: install %s: staging directory is not a directory: %w", id, pluginpkg.ErrUnsafe)
	}
	if err := pluginpkg.CheckTree(src, pluginpkg.PluginLimits); err != nil {
		return fmt.Errorf("plugins: install %s: %w", id, err)
	}
	if err := os.MkdirAll(i.MarketDir, 0o755); err != nil {
		return fmt.Errorf("plugins: install %s: %w", id, err)
	}
	newDir := filepath.Join(i.MarketDir, id+suffixNew)
	if err := os.RemoveAll(newDir); err != nil {
		return fmt.Errorf("plugins: install %s: remove stale copy: %w", id, err)
	}
	if err := copyPluginTree(src, newDir); err != nil {
		_ = os.RemoveAll(newDir)
		return fmt.Errorf("plugins: install %s: %w", id, err)
	}
	if err := checkInstalledCopy(newDir, id); err != nil {
		_ = os.RemoveAll(newDir)
		return fmt.Errorf("plugins: install %s: %w", id, err)
	}
	return i.swapIn(id)
}

// swapIn makes <id>.new current: an old <id>.prev is removed, <id> (if
// any) becomes <id>.prev.
func (i ExecInstaller) swapIn(id string) error {
	cur := filepath.Join(i.MarketDir, id)
	prev, newDir := cur+suffixPrev, cur+suffixNew
	if err := os.RemoveAll(prev); err != nil {
		return fmt.Errorf("plugins: install %s: remove previous version: %w", id, err)
	}
	hadCurrent := true
	if err := os.Rename(cur, prev); errors.Is(err, fs.ErrNotExist) {
		hadCurrent = false
	} else if err != nil {
		return fmt.Errorf("plugins: install %s: keep previous version: %w", id, err)
	}
	if err := os.Rename(newDir, cur); err != nil {
		if hadCurrent {
			_ = os.Rename(prev, cur)
		}
		return fmt.Errorf("plugins: install %s: activate: %w", id, err)
	}
	return nil
}

// Rollback implements PluginInstaller: <id> and <id>.prev are swapped
// (without a current version the previous one becomes current); an error
// if there is no previous version.
func (i ExecInstaller) Rollback(ctx context.Context, id string) error {
	if err := checkInstallID(ctx, id); err != nil {
		return err
	}
	cur := filepath.Join(i.MarketDir, id)
	prev, swap := cur+suffixPrev, cur+suffixSwap
	if !isRealDir(prev) {
		return fmt.Errorf("plugins: %s has no previous version", id)
	}
	if err := os.RemoveAll(swap); err != nil {
		return fmt.Errorf("plugins: roll back %s: %w", id, err)
	}
	if !isRealDir(cur) {
		if err := os.Rename(prev, cur); err != nil {
			return fmt.Errorf("plugins: roll back %s: %w", id, err)
		}
		return nil
	}
	if err := os.Rename(cur, swap); err != nil {
		return fmt.Errorf("plugins: roll back %s: %w", id, err)
	}
	if err := os.Rename(prev, cur); err != nil {
		_ = os.Rename(swap, cur)
		return fmt.Errorf("plugins: roll back %s: %w", id, err)
	}
	if err := os.Rename(swap, prev); err != nil {
		return fmt.Errorf("plugins: roll back %s: %w", id, err)
	}
	return nil
}

// Uninstall implements PluginInstaller: every version of the plugin is
// removed; its data directory stays (Purge).
func (i ExecInstaller) Uninstall(ctx context.Context, id string) error {
	if err := checkInstallID(ctx, id); err != nil {
		return err
	}
	cur := filepath.Join(i.MarketDir, id)
	for _, dir := range []string{cur, cur + suffixPrev, cur + suffixNew, cur + suffixSwap} {
		if err := os.RemoveAll(dir); err != nil {
			return fmt.Errorf("plugins: uninstall %s: %w", id, err)
		}
	}
	return nil
}

// Purge implements PluginInstaller: the data directory <DataDir>/<id> is
// removed.
func (i ExecInstaller) Purge(ctx context.Context, id string) error {
	if err := checkInstallID(ctx, id); err != nil {
		return err
	}
	if err := os.RemoveAll(filepath.Join(i.DataDir, id)); err != nil {
		return fmt.Errorf("plugins: purge %s: %w", id, err)
	}
	return nil
}

// checkInstallID refuses IDs that are no plugin IDs (they become paths)
// and an ended ctx.
func checkInstallID(ctx context.Context, id string) error {
	if !pluginIDPattern.MatchString(id) {
		return fmt.Errorf("plugins: invalid plugin id %q", id)
	}
	return ctx.Err()
}

func isRealDir(path string) bool {
	fi, err := os.Lstat(path)
	return err == nil && fi.IsDir()
}

// copyPluginTree copies the tree src (checked by pluginpkg.CheckTree) to
// the new directory dst: directories 0755, regular files 0644; anything
// else is refused. Modes are set explicitly (the core's umask is 077).
func copyPluginTree(src, dst string) error {
	in, err := os.OpenRoot(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.Mkdir(dst, 0o755); err != nil {
		return err
	}
	if err := os.Chmod(dst, 0o755); err != nil {
		return err
	}
	out, err := os.OpenRoot(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	left := pluginpkg.PluginLimits.MaxUnpacked
	return fs.WalkDir(in.FS(), ".", func(rel string, d fs.DirEntry, err error) error {
		if err != nil || rel == "." {
			return err
		}
		switch {
		case d.IsDir():
			if err := out.Mkdir(rel, 0o755); err != nil {
				return err
			}
			return out.Chmod(rel, 0o755)
		case d.Type().IsRegular():
			n, err := copyPluginFile(in, out, rel, left)
			left -= n
			return err
		default:
			return fmt.Errorf("%q is not a regular file or directory: %w", rel, pluginpkg.ErrUnsafe)
		}
	})
}

// copyPluginFile copies the regular file rel of in to out (0644), at most
// left bytes, and returns how many it copied.
func copyPluginFile(in, out *os.Root, rel string, left int64) (int64, error) {
	f, err := in.Open(rel)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil {
		return 0, err
	} else if !fi.Mode().IsRegular() {
		return 0, fmt.Errorf("%q changed while it was copied: %w", rel, pluginpkg.ErrUnsafe)
	}
	w, err := out.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(w, io.LimitReader(f, left+1))
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return n, err
	}
	if n > left {
		return n, fmt.Errorf("unpacked size exceeds %d bytes: %w", pluginpkg.PluginLimits.MaxUnpacked, pluginpkg.ErrUnsafe)
	}
	return n, out.Chmod(rel, 0o644)
}

// checkInstalledCopy checks the copy dir like the launcher does: the tree
// again and the manifest, which must have the ID id and must not be
// builtin. It makes the executable 0755 (a node script stays 0644).
func checkInstalledCopy(dir, id string) error {
	if err := pluginpkg.CheckTree(dir, pluginpkg.PluginLimits); err != nil {
		return err
	}
	m, err := LoadManifest(dir)
	if err != nil {
		return err
	}
	if m.ID != id {
		return fmt.Errorf("manifest id %q does not match %q", m.ID, id)
	}
	if m.Builtin {
		return fmt.Errorf("market plugin %s must not be builtin", id)
	}
	if m.Runtime == RuntimeNode {
		return nil
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	fi, err := root.Lstat(m.Executable)
	if err != nil {
		return fmt.Errorf("executable: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("executable %q is not a regular file", m.Executable)
	}
	return root.Chmod(m.Executable, 0o755)
}
