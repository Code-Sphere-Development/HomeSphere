//go:build linux

package launcher

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

// Supported reports whether plugin isolation is available on this OS.
const Supported = true

// coreFD is the launcher's end of the socketpair (the first ExtraFile).
const coreFD = 3

// platform holds the directories the launcher works in. Every path below
// the data directory is opened step by step with O_NOFOLLOW relative to
// these descriptors: the core owns the data directory and could swap
// entries for symlinks, which root must never follow.
type platform struct {
	dataFD     int
	launcherFD int
	launcherID [2]uint64 // dev, ino of <data>/launcher
	uids       uidMap    // only used by the (sequential) request loop
}

func (p *platform) init(cfg Config) error {
	p.dataFD, p.launcherFD = -1, -1
	if !filepath.IsAbs(cfg.DataDir) {
		return fmt.Errorf("launcher: data directory %q is not absolute", cfg.DataDir)
	}
	fd, err := unix.Open(cfg.DataDir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("launcher: open data directory: %w", err)
	}
	p.dataFD = fd
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		p.close()
		return err
	}
	if int(st.Uid) != cfg.CoreUID {
		p.close()
		return fmt.Errorf("launcher: data directory %s is owned by uid %d, not by the core user %d",
			cfg.DataDir, st.Uid, cfg.CoreUID)
	}
	lfd, err := p.openDir(p.dataFD, "launcher", true, []int{0}, 0, 0, 0o700)
	if err != nil {
		p.close()
		return err
	}
	p.launcherFD = lfd
	if err := unix.Fstat(lfd, &st); err != nil {
		p.close()
		return err
	}
	p.launcherID = [2]uint64{uint64(st.Dev), st.Ino}
	if p.uids, err = p.loadUIDs(); err != nil {
		p.close()
		return err
	}
	return nil
}

func (p *platform) close() {
	for _, fd := range []*int{&p.dataFD, &p.launcherFD} {
		if *fd >= 0 {
			unix.Close(*fd)
			*fd = -1
		}
	}
}

// openDir opens parent/name as a directory without following a symlink
// (creating it if create), requires its owner to be one of owners and
// sets owner uid:gid and mode. It never hands out the launcher's own
// directory under another name.
func (p *platform) openDir(parent int, name string, create bool, owners []int, uid, gid int, mode uint32) (int, error) {
	if create {
		if err := unix.Mkdirat(parent, name, 0o700); err != nil && !errors.Is(err, unix.EEXIST) {
			return -1, fmt.Errorf("launcher: create %s: %w", name, err)
		}
	}
	fd, err := unix.Openat(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, unix.ELOOP) {
			return -1, fmt.Errorf("launcher: %s is a symlink", name)
		}
		return -1, fmt.Errorf("launcher: open %s: %w", name, err)
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		unix.Close(fd)
		return -1, err
	}
	if p.launcherFD >= 0 && [2]uint64{uint64(st.Dev), st.Ino} == p.launcherID {
		unix.Close(fd)
		return -1, fmt.Errorf("launcher: %s is the launcher directory", name)
	}
	if !slices.Contains(owners, int(st.Uid)) {
		unix.Close(fd)
		return -1, fmt.Errorf("launcher: %s is owned by uid %d (allowed: %v)", name, st.Uid, owners)
	}
	if err := unix.Fchown(fd, uid, gid); err != nil {
		unix.Close(fd)
		return -1, fmt.Errorf("launcher: chown %s: %w", name, err)
	}
	if err := unix.Fchmod(fd, mode); err != nil {
		unix.Close(fd)
		return -1, fmt.Errorf("launcher: chmod %s: %w", name, err)
	}
	return fd, nil
}

const uidsFile = "uids.json"

func (p *platform) loadUIDs() (uidMap, error) {
	fd, err := unix.Openat(p.launcherFD, uidsFile, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return uidMap{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("launcher: open %s: %w", uidsFile, err)
	}
	f := os.NewFile(uintptr(fd), uidsFile)
	defer f.Close()
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return nil, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Uid != 0 || st.Mode&0o077 != 0 {
		return nil, fmt.Errorf("launcher: %s must be a regular file owned by root with mode 0600", uidsFile)
	}
	raw, err := io.ReadAll(io.LimitReader(f, 1<<20))
	if err != nil {
		return nil, err
	}
	return parseUIDs(raw)
}

// saveUIDs replaces uids.json atomically.
func (p *platform) saveUIDs() error {
	raw, err := p.uids.marshal()
	if err != nil {
		return err
	}
	const tmp = uidsFile + ".tmp"
	_ = unix.Unlinkat(p.launcherFD, tmp, 0)
	fd, err := unix.Openat(p.launcherFD, tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return fmt.Errorf("launcher: write %s: %w", uidsFile, err)
	}
	f := os.NewFile(uintptr(fd), tmp)
	_, werr := f.Write(raw)
	serr := f.Sync()
	cerr := f.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		_ = unix.Unlinkat(p.launcherFD, tmp, 0)
		return fmt.Errorf("launcher: write %s: %w", uidsFile, err)
	}
	if err := unix.Renameat(p.launcherFD, tmp, p.launcherFD, uidsFile); err != nil {
		return fmt.Errorf("launcher: write %s: %w", uidsFile, err)
	}
	return unix.Fsync(p.launcherFD)
}

// spawn prepares the plugin's directories and socket and starts exe as the
// plugin's own user.
func (p *platform) spawn(cfg Config, id, exe string) (*exec.Cmd, error) {
	core, coreGID := cfg.CoreUID, cfg.CoreGID

	// <data> traversable for the plugin (the core may have tightened it).
	if err := unix.Fchmod(p.dataFD, 0o711); err != nil {
		return nil, fmt.Errorf("launcher: chmod data directory: %w", err)
	}
	plugins, err := p.openDir(p.dataFD, "plugins", true, []int{0, core}, 0, 0, 0o711)
	if err != nil {
		return nil, err
	}
	defer unix.Close(plugins)
	uid, changed, err := p.pluginUID(plugins, id)
	if err != nil {
		return nil, err
	}
	own, err := p.openDir(plugins, id, true, []int{0, core, uid}, uid, uid, 0o700)
	if err != nil {
		if changed {
			delete(p.uids, id)
		}
		return nil, err
	}
	unix.Close(own)
	if changed { // only after the directory is the plugin's
		if err := p.saveUIDs(); err != nil {
			delete(p.uids, id)
			return nil, err
		}
	}

	run, err := p.openDir(p.dataFD, "run", false, []int{core}, core, coreGID, 0o711)
	if err != nil {
		return nil, err
	}
	defer unix.Close(run)
	sockets, err := p.openDir(run, "plugins", false, []int{core}, core, coreGID, 0o711)
	if err != nil {
		return nil, err
	}
	defer unix.Close(sockets)
	if err := chownSocket(sockets, id+".sock", []int{core, uid}, uid); err != nil {
		return nil, err
	}

	data := PluginDataDir(cfg.DataDir, id)
	cmd := exec.Command(exe)
	cmd.Dir = data // entered after the switch to the plugin's user
	cmd.Env = []string{
		EnvSocket + "=" + SocketPath(cfg.DataDir, id),
		EnvData + "=" + data,
		EnvID + "=" + id,
		"HOME=" + data,
		"LANG=C.UTF-8",
	}
	cmd.Stdout, cmd.Stderr = cfg.Stderr, cfg.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(uid), Groups: []uint32{}},
		Setpgid:    true,
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("launcher: start %s: %w", id, err)
	}
	return cmd, nil
}

// pluginUID returns the UID of plugin id. uids.json is the record, but
// the core can rename the launcher's directory away (it owns <data>), so
// the owners of the plugin directories count as well: a plugin whose
// directory is owned by a plugin UID nobody else has keeps that UID, and a
// new plugin never gets a UID that still owns a plugin directory.
func (p *platform) pluginUID(plugins int, id string) (uid int, changed bool, err error) {
	owners := map[int]string{} // plugin UID → directory name
	dup, err := unix.FcntlInt(uintptr(plugins), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		return 0, false, fmt.Errorf("launcher: read plugins directory: %w", err)
	}
	f := os.NewFile(uintptr(dup), "plugins")
	names, err := f.Readdirnames(-1)
	f.Close()
	if err != nil {
		return 0, false, fmt.Errorf("launcher: read plugins directory: %w", err)
	}
	for _, name := range names {
		var st unix.Stat_t
		if err := unix.Fstatat(plugins, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			continue
		}
		if u := int(st.Uid); inPluginRange(u) {
			owners[u] = name
		}
	}
	if u, ok := p.uids[id]; ok {
		if name, used := owners[u]; used && name != id {
			return 0, false, fmt.Errorf("launcher: uid %d of %s owns the directory of %s", u, id, name)
		}
		return u, false, nil
	}
	for u, name := range owners {
		if name != id {
			continue
		}
		if other, assigned := p.uids.owner(u); assigned {
			return 0, false, fmt.Errorf("launcher: directory of %s is owned by uid %d of %s", id, u, other)
		}
		p.uids[id] = u
		return u, true, nil
	}
	return p.uids.assign(id, func(u int) bool { _, ok := owners[u]; return ok })
}

// chownSocket gives the socket dir/name to uid (group uid). The core
// created it, so it must be a socket owned by one of owners. The entry is
// opened once (O_PATH, not following a symlink) and changed through that
// descriptor, so it cannot be swapped between the check and the chown.
func chownSocket(dir int, name string, owners []int, uid int) error {
	fd, err := unix.Openat(dir, name, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("launcher: socket %s: %w", name, err)
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return fmt.Errorf("launcher: socket %s: %w", name, err)
	}
	if st.Mode&unix.S_IFMT != unix.S_IFSOCK {
		return fmt.Errorf("launcher: %s is not a socket", name)
	}
	if !slices.Contains(owners, int(st.Uid)) {
		return fmt.Errorf("launcher: socket %s is owned by uid %d", name, st.Uid)
	}
	if err := unix.Fchownat(fd, "", uid, uid, unix.AT_EMPTY_PATH); err != nil {
		return fmt.Errorf("launcher: chown socket %s: %w", name, err)
	}
	return nil
}

// ForkConfig describes the launcher process serve starts.
type ForkConfig struct {
	// Executable is the smarthome binary (os.Executable()).
	Executable string
	// DataDir is the absolute data directory.
	DataDir string
	// PluginDirs are the fixed plugin directories.
	PluginDirs []string
	// CoreUID and CoreGID are the user the core drops to.
	CoreUID, CoreGID int
}

// Fork starts "smarthome launcher" (as the current user, root) with one
// end of a socketpair as file descriptor 3 and returns the other end. The
// launcher runs in its own process group, so terminal signals reach only
// the core; it ends when the returned connection is closed.
func Fork(cfg ForkConfig) (net.Conn, *exec.Cmd, error) {
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("launcher: socketpair: %w", err)
	}
	coreEnd := os.NewFile(uintptr(fds[0]), "launcher-conn")
	child := os.NewFile(uintptr(fds[1]), "core-conn")
	defer child.Close()
	conn, err := net.FileConn(coreEnd)
	coreEnd.Close()
	if err != nil {
		return nil, nil, err
	}
	args := []string{"launcher", "--data-dir", cfg.DataDir,
		"--core-uid", strconv.Itoa(cfg.CoreUID), "--core-gid", strconv.Itoa(cfg.CoreGID)}
	for _, d := range cfg.PluginDirs {
		args = append(args, "--plugin-dir", d)
	}
	cmd := exec.Command(cfg.Executable, args...)
	cmd.Env = []string{}
	cmd.ExtraFiles = []*os.File{child}
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		conn.Close()
		return nil, nil, fmt.Errorf("launcher: start: %w", err)
	}
	return conn, cmd, nil
}

// DropPrivileges switches the whole process to uid/gid without
// supplementary groups and verifies that root cannot be regained.
func DropPrivileges(uid, gid int) error {
	if err := syscall.Setgroups([]int{}); err != nil {
		return fmt.Errorf("launcher: setgroups: %w", err)
	}
	if err := syscall.Setgid(gid); err != nil {
		return fmt.Errorf("launcher: setgid %d: %w", gid, err)
	}
	if err := syscall.Setuid(uid); err != nil {
		return fmt.Errorf("launcher: setuid %d: %w", uid, err)
	}
	if os.Getuid() != uid || os.Geteuid() != uid || os.Getgid() != gid || os.Getegid() != gid {
		return errors.New("launcher: privileges not dropped")
	}
	if uid != 0 && syscall.Setuid(0) == nil {
		return errors.New("launcher: root could be regained after dropping privileges")
	}
	return nil
}

// Run is "smarthome launcher": it serves the core on file descriptor 3
// until the core closes it or the launcher gets SIGTERM, SIGINT or SIGHUP.
func Run(cfg Config) error {
	if os.Geteuid() != 0 {
		return errors.New("launcher: must run as root")
	}
	f := os.NewFile(coreFD, "core-conn")
	conn, err := net.FileConn(f)
	f.Close()
	if err != nil {
		return fmt.Errorf("launcher: file descriptor %d is not the core's socket: %w", coreFD, err)
	}
	srv, err := NewServer(cfg)
	if err != nil {
		conn.Close()
		return err
	}
	defer srv.Close()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	go func() {
		s := <-sig
		slog.Info("launcher: stopping", "signal", s)
		conn.Close()
	}()
	err = srv.Serve(conn)
	conn.Close()
	if errors.Is(err, net.ErrClosed) {
		err = nil
	}
	return err
}
