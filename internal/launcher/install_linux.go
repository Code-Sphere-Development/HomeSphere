//go:build linux

package launcher

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"smarthome/internal/paths"
	"smarthome/internal/pluginpkg"
)

// Suffixes of the versions of a market plugin in <data>/market/plugins.
const (
	suffixNew  = ".new"  // being installed
	suffixPrev = ".prev" // the previous version (rollback target)
	suffixSwap = ".swap" // transient during rollback
)

// maxRelPath bounds the path of an entry below the plugin directory, as
// pluginpkg does when extracting; it also bounds the nesting depth and so
// the descriptors the copy holds open.
const maxRelPath = 4096

// openMarketPlugins opens <data>/market/plugins, creating it and
// <data>/market if missing (root, 0755). Neither may be a symlink.
func (p *platform) openMarketPlugins() (int, error) {
	market, err := p.openDir(p.dataFD, "market", true, []int{0}, 0, 0, 0o755)
	if err != nil {
		return -1, err
	}
	defer unix.Close(market)
	return p.openDir(market, "plugins", true, []int{0}, 0, 0, 0o755)
}

// install copies the core's staging directory of id into
// <data>/market/plugins/<id>.new, checks the copy and swaps it in, keeping
// the current version as <id>.prev.
//
// The staging directory belongs to the core, which can change it while it
// is read (swap a file for a symlink, a hard link or a FIFO, or a path
// component for a symlink to a directory only root may read). So nothing
// walks it by path: the copy opens every entry relative to its parent's
// descriptor without following symlinks, checks the opened descriptor and
// counts the limits on what it actually copied. The root-owned copy is
// checked again (pluginpkg.CheckTree) before anything uses it: its
// manifest is parsed there, not in staging.
func (p *platform) install(cfg Config, id string) error {
	if cfg.LoadManifest == nil {
		return errors.New("launcher: install: no manifest loader configured")
	}
	layout := paths.New(cfg.DataDir)
	src, err := p.openStaging(layout, id)
	if err != nil {
		return err
	}
	defer unix.Close(src)
	mp, err := p.openMarketPlugins()
	if err != nil {
		return err
	}
	defer unix.Close(mp)

	newName := id + suffixNew
	if err := removeAllAt(mp, newName); err != nil {
		return fmt.Errorf("launcher: remove stale %s: %w", newName, err)
	}
	if err := p.copyStaging(cfg, src, mp, newName); err != nil {
		_ = removeAllAt(mp, newName)
		return err
	}
	if err := p.checkCopy(cfg, layout, id, newName); err != nil {
		_ = removeAllAt(mp, newName)
		return err
	}
	// The copy is on disk before the renames make it current.
	if err := unix.Syncfs(mp); err != nil {
		_ = removeAllAt(mp, newName)
		return fmt.Errorf("launcher: sync: %w", err)
	}
	return swapIn(mp, id)
}

// openStaging opens <data>/core/market/staging/<id> step by step, never
// following a symlink (the core owns everything below core/).
func (p *platform) openStaging(layout paths.Layout, id string) (int, error) {
	rel, err := filepath.Rel(layout.Root, filepath.Join(layout.MarketStagingDir(), id))
	if err != nil {
		return -1, err
	}
	fd := p.dataFD
	for _, name := range strings.Split(rel, string(filepath.Separator)) {
		next, err := unix.Openat(fd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if fd != p.dataFD {
			unix.Close(fd)
		}
		if err != nil {
			return -1, fmt.Errorf("launcher: open staging directory of %s (%s): %w", id, name, err)
		}
		fd = next
	}
	return fd, nil
}

// copyStaging creates mp/name and copies the tree of src into it.
func (p *platform) copyStaging(cfg Config, src, mp int, name string) error {
	var st unix.Stat_t
	if err := unix.Fstat(src, &st); err != nil {
		return err
	}
	if int(st.Uid) != cfg.CoreUID {
		return unsafeErr("staging directory is owned by uid %d, not by the core", st.Uid)
	}
	dst, err := makeDir(mp, name)
	if err != nil {
		return err
	}
	defer unix.Close(dst)
	c := &treeCopy{limits: pluginpkg.PluginLimits, owner: uint32(cfg.CoreUID), dev: uint64(st.Dev)} //nolint:unconvert // per-arch types
	return c.dir(src, dst, "")
}

// checkCopy checks the root-owned copy mp/name: the tree again (nothing
// but root can change it now) and its manifest, which must have the
// requested ID and must not be builtin. It makes the manifest's
// executable 0755 (a node script stays 0644: node runs it).
func (p *platform) checkCopy(cfg Config, layout paths.Layout, id, name string) error {
	dir := filepath.Join(layout.MarketPluginsDir(), name)
	if err := pluginpkg.CheckTree(dir, pluginpkg.PluginLimits); err != nil {
		return fmt.Errorf("launcher: copy of %s: %w", id, err)
	}
	m, err := cfg.LoadManifest(dir)
	if err != nil {
		return fmt.Errorf("launcher: manifest of %s: %w", id, err)
	}
	if m.ID != id {
		return fmt.Errorf("launcher: manifest id %q does not match %q", m.ID, id)
	}
	if m.Builtin {
		return fmt.Errorf("launcher: market plugin %s must not be builtin", id)
	}
	switch m.Runtime {
	case RuntimeNode:
		return nil
	case "":
	default:
		return fmt.Errorf("launcher: unknown runtime %q", m.Runtime)
	}
	if !filepath.IsLocal(m.Executable) {
		return fmt.Errorf("launcher: executable %q is not inside the plugin directory", m.Executable)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	fi, err := root.Lstat(m.Executable)
	if err != nil {
		return fmt.Errorf("launcher: executable: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("launcher: executable %q is not a regular file", m.Executable)
	}
	if err := root.Chmod(m.Executable, 0o755); err != nil {
		return fmt.Errorf("launcher: chmod executable: %w", err)
	}
	return nil
}

// swapIn makes mp/<id>.new the current version: an old <id>.prev is
// removed, <id> (if any) becomes <id>.prev.
func swapIn(mp int, id string) error {
	prev, newName := id+suffixPrev, id+suffixNew
	if err := removeAllAt(mp, prev); err != nil {
		return fmt.Errorf("launcher: remove %s: %w", prev, err)
	}
	hadCurrent := true
	if err := unix.Renameat(mp, id, mp, prev); errors.Is(err, unix.ENOENT) {
		hadCurrent = false
	} else if err != nil {
		return fmt.Errorf("launcher: keep previous version of %s: %w", id, err)
	}
	if err := unix.Renameat(mp, newName, mp, id); err != nil {
		if hadCurrent {
			_ = unix.Renameat(mp, prev, mp, id)
		}
		return fmt.Errorf("launcher: activate %s: %w", id, err)
	}
	return syncDir(mp)
}

// rollback swaps <id> and <id>.prev (through <id>.swap). Without a
// current version the previous one simply becomes current.
func (p *platform) rollback(id string) error {
	mp, err := p.openMarketPlugins()
	if err != nil {
		return err
	}
	defer unix.Close(mp)
	prev, swap := id+suffixPrev, id+suffixSwap
	if !isDirAt(mp, prev) {
		return fmt.Errorf("launcher: %s has no previous version", id)
	}
	if err := removeAllAt(mp, swap); err != nil {
		return fmt.Errorf("launcher: remove stale %s: %w", swap, err)
	}
	if !isDirAt(mp, id) {
		if err := unix.Renameat(mp, prev, mp, id); err != nil {
			return fmt.Errorf("launcher: roll back %s: %w", id, err)
		}
		return syncDir(mp)
	}
	if err := unix.Renameat(mp, id, mp, swap); err != nil {
		return fmt.Errorf("launcher: roll back %s: %w", id, err)
	}
	if err := unix.Renameat(mp, prev, mp, id); err != nil {
		_ = unix.Renameat(mp, swap, mp, id)
		return fmt.Errorf("launcher: roll back %s: %w", id, err)
	}
	if err := unix.Renameat(mp, swap, mp, prev); err != nil {
		return fmt.Errorf("launcher: roll back %s: %w", id, err)
	}
	return syncDir(mp)
}

// uninstall removes every version of market plugin id. Its data directory
// stays (purge).
func (p *platform) uninstall(id string) error {
	mp, err := p.openMarketPlugins()
	if err != nil {
		return err
	}
	defer unix.Close(mp)
	for _, name := range []string{id, id + suffixPrev, id + suffixNew, id + suffixSwap} {
		if err := removeAllAt(mp, name); err != nil {
			return fmt.Errorf("launcher: remove %s: %w", name, err)
		}
	}
	return syncDir(mp)
}

// purge removes the data directory <data>/plugins/<id> and then retires
// the plugin's UID (never assigned again). The plugin owns its directory
// and may have left symlinks there; removeAllAt never follows them.
//
// Only a removed market plugin is purged: an ID of the fixed plugin
// directories (cfg.Fixed) is refused, and so is one with any version left
// in <data>/market/plugins (uninstall first). A compromised core must not
// wipe the data of a bundled plugin or free its UID.
func (p *platform) purge(cfg Config, id string) error {
	if cfg.Fixed != nil && cfg.Fixed(id) {
		return fmt.Errorf("launcher: %s is not a market plugin; its data is not purged", id)
	}
	mp, err := p.openMarketPlugins()
	if err != nil {
		return err
	}
	for _, name := range []string{id, id + suffixPrev, id + suffixNew, id + suffixSwap} {
		var st unix.Stat_t
		err := unix.Fstatat(mp, name, &st, unix.AT_SYMLINK_NOFOLLOW)
		if err == nil {
			unix.Close(mp)
			return fmt.Errorf("launcher: market plugin %s is still installed (%s); uninstall it first", id, name)
		}
		if !errors.Is(err, unix.ENOENT) {
			unix.Close(mp)
			return fmt.Errorf("launcher: check %s: %w", name, err)
		}
	}
	unix.Close(mp)
	plugins, err := p.openDir(p.dataFD, "plugins", true, []int{0}, 0, 0, 0o711)
	if err != nil {
		return err
	}
	defer unix.Close(plugins)
	if err := removeAllAt(plugins, id); err != nil {
		return fmt.Errorf("launcher: remove data of %s: %w", id, err)
	}
	if err := syncDir(plugins); err != nil {
		return err
	}
	uid, ok := p.uids.retire(id)
	if !ok {
		return nil
	}
	if err := p.saveUIDs(); err != nil {
		delete(p.uids, retiredKey(uid))
		p.uids[id] = uid
		return err
	}
	return nil
}

// treeCopy copies a directory tree the core controls into a new
// root-owned one. Only directories and regular files with a single link,
// owned by the core and on the staging device, are taken; limits count
// what is actually read.
type treeCopy struct {
	limits  pluginpkg.Limits
	owner   uint32
	dev     uint64
	entries int
	bytes   int64
}

// dir copies the entries of directory src into directory dst; rel is the
// path of src below the staging root ("" for the root).
func (c *treeCopy) dir(src, dst int, rel string) error {
	buf := make([]byte, 8192)
	for {
		names, err := readNames(src, buf)
		if err != nil {
			return fmt.Errorf("launcher: read %s: %w", relOrRoot(rel), err)
		}
		if names == nil {
			return nil
		}
		for _, name := range names {
			if err := c.entry(src, dst, rel, name); err != nil {
				return err
			}
		}
	}
}

func (c *treeCopy) entry(src, dst int, rel, name string) error {
	path := name
	if rel != "" {
		path = rel + "/" + name
	}
	c.entries++
	switch {
	case c.entries > c.limits.MaxEntries:
		return unsafeErr("more than %d entries", c.limits.MaxEntries)
	case len(name) > c.limits.MaxName:
		return unsafeErr("name longer than %d bytes: %q", c.limits.MaxName, name)
	case len(path) > maxRelPath:
		return unsafeErr("path longer than %d bytes", maxRelPath)
	}
	var st unix.Stat_t
	if err := unix.Fstatat(src, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return fmt.Errorf("launcher: %s: %w", path, err)
	}
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFDIR:
		return c.subdir(src, dst, path, name)
	case unix.S_IFREG:
		return c.file(src, dst, path, name)
	default:
		return unsafeErr("%q is not a regular file or directory", path)
	}
}

func (c *treeCopy) subdir(src, dst int, path, name string) error {
	in, err := unix.Openat(src, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return openErr(path, err)
	}
	defer unix.Close(in)
	if err := c.check(in, path, unix.S_IFDIR); err != nil {
		return err
	}
	out, err := makeDir(dst, name)
	if err != nil {
		return err
	}
	defer unix.Close(out)
	return c.dir(in, out, path)
}

func (c *treeCopy) file(src, dst int, path, name string) error {
	// O_NONBLOCK: a FIFO swapped in after the stat must not block the
	// open; the check below then refuses it.
	in, err := unix.Openat(src, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return openErr(path, err)
	}
	inF := os.NewFile(uintptr(in), path)
	defer inF.Close()
	if err := c.check(in, path, unix.S_IFREG); err != nil {
		return err
	}
	out, err := unix.Openat(dst, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return fmt.Errorf("launcher: create %s: %w", path, err)
	}
	outF := os.NewFile(uintptr(out), path)
	defer outF.Close()
	remaining := c.limits.MaxUnpacked - c.bytes
	n, err := io.Copy(outF, io.LimitReader(inF, remaining+1))
	c.bytes += n
	if err != nil {
		return fmt.Errorf("launcher: copy %s: %w", path, err)
	}
	if n > remaining {
		return unsafeErr("unpacked size exceeds %d bytes", c.limits.MaxUnpacked)
	}
	return setOwnerMode(out, path, 0, 0, 0o644)
}

// check requires the opened entry fd to be of type typ, owned by the core
// and on the staging device, and a regular file to have a single link
// (a hard link could expose a file of another user).
func (c *treeCopy) check(fd int, path string, typ uint32) error {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return fmt.Errorf("launcher: %s: %w", path, err)
	}
	switch {
	case st.Mode&unix.S_IFMT != typ:
		return unsafeErr("%q changed while it was copied", path)
	case typ == unix.S_IFREG && uint64(st.Nlink) != 1: //nolint:unconvert // per-arch types
		return unsafeErr("%q is a hardlink (link count %d)", path, st.Nlink)
	case st.Uid != c.owner:
		return unsafeErr("%q is owned by uid %d, not by the core", path, st.Uid)
	case uint64(st.Dev) != c.dev: //nolint:unconvert // per-arch types
		return unsafeErr("%q is on a different device (mount point)", path)
	}
	return nil
}

// makeDir creates parent/name and returns it opened, owned by root, 0755.
func makeDir(parent int, name string) (int, error) {
	if err := unix.Mkdirat(parent, name, 0o700); err != nil {
		return -1, fmt.Errorf("launcher: create %s: %w", name, err)
	}
	fd, err := unix.Openat(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, fmt.Errorf("launcher: open %s: %w", name, err)
	}
	if err := setOwnerMode(fd, name, 0, 0, 0o755); err != nil {
		unix.Close(fd)
		return -1, err
	}
	return fd, nil
}

// readNames returns the next names of directory fd (without "." and
// ".."), nil at its end.
func readNames(fd int, buf []byte) ([]string, error) {
	for {
		n, err := unix.Getdents(fd, buf)
		if err != nil {
			return nil, err
		}
		if n <= 0 {
			return nil, nil
		}
		if _, _, names := unix.ParseDirent(buf[:n], -1, nil); len(names) > 0 {
			return names, nil
		}
	}
}

// Bounds of removeAllAt: a leftover process of a plugin (one that left
// the plugin's process group) can keep filling its data directory, and
// the request loop must not wait for it forever.
const (
	maxRemovePasses  = 4       // full reads of one directory
	maxRemoveEntries = 1 << 20 // entries removed by one removeAllAt
)

// removeBatchHook, if set, runs after each removal pass over a directory
// (tests refill the directory with it).
var removeBatchHook func(dir int)

// removeAllAt removes parent/name and, if it is a directory, everything
// in it. Nothing is followed through a symlink: a symlink is removed
// itself, and directories are opened relative to their parent with
// O_NOFOLLOW. A missing entry is no error. A directory that is still not
// empty after maxRemovePasses reads, or more than maxRemoveEntries
// entries, is an error.
func removeAllAt(parent int, name string) error {
	r := remover{left: maxRemoveEntries}
	return r.all(parent, name)
}

type remover struct{ left int }

func (r *remover) all(parent int, name string) error {
	if r.left--; r.left < 0 {
		return fmt.Errorf("more than %d entries to remove", maxRemoveEntries)
	}
	var st unix.Stat_t
	if err := unix.Fstatat(parent, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return ignoreNotExist(err)
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return ignoreNotExist(unix.Unlinkat(parent, name, 0))
	}
	fd, err := unix.Openat(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOTDIR) {
		// Swapped for something else since the stat: remove that entry.
		return ignoreNotExist(unix.Unlinkat(parent, name, 0))
	}
	if err != nil {
		return ignoreNotExist(err)
	}
	err = r.children(fd)
	unix.Close(fd)
	if err != nil {
		return err
	}
	return ignoreNotExist(unix.Unlinkat(parent, name, unix.AT_REMOVEDIR))
}

// children empties directory fd. Each pass reads the names present from
// the start, then removes them; entries created meanwhile are left to the
// next pass. A pass that finds nothing ends it, at most maxRemovePasses.
func (r *remover) children(fd int) error {
	buf := make([]byte, 8192)
	for range maxRemovePasses {
		if _, err := unix.Seek(fd, 0, io.SeekStart); err != nil {
			return err
		}
		var pass []string
		for {
			names, err := readNames(fd, buf)
			if err != nil {
				return err
			}
			if names == nil {
				break
			}
			if pass = append(pass, names...); len(pass) > r.left {
				return fmt.Errorf("more than %d entries to remove", maxRemoveEntries)
			}
		}
		if len(pass) == 0 {
			return nil
		}
		for _, name := range pass {
			if err := r.all(fd, name); err != nil {
				return err
			}
		}
		if removeBatchHook != nil {
			removeBatchHook(fd)
		}
	}
	return errors.New("directory keeps filling up while it is removed")
}

func isDirAt(parent int, name string) bool {
	var st unix.Stat_t
	return unix.Fstatat(parent, name, &st, unix.AT_SYMLINK_NOFOLLOW) == nil && st.Mode&unix.S_IFMT == unix.S_IFDIR
}

func syncDir(fd int) error {
	if err := unix.Fsync(fd); err != nil {
		return fmt.Errorf("launcher: sync directory: %w", err)
	}
	return nil
}

func ignoreNotExist(err error) error {
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	return err
}

func openErr(path string, err error) error {
	switch {
	case errors.Is(err, unix.ELOOP):
		return unsafeErr("%q is a symlink", path)
	case errors.Is(err, unix.ENOTDIR): // O_DIRECTORY on a symlink or a file
		return unsafeErr("%q changed while it was copied", path)
	}
	return fmt.Errorf("launcher: open %s: %w", path, err)
}

func relOrRoot(rel string) string {
	if rel == "" {
		return "staging directory"
	}
	return rel
}

func unsafeErr(format string, args ...any) error {
	return fmt.Errorf("launcher: %s: %w", fmt.Sprintf(format, args...), pluginpkg.ErrUnsafe)
}
