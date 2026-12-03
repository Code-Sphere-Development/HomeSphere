package stream

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// HomeKit cameras: go2rtc connects to the camera itself and receives the
// video over SRTP, which the camera sends to the controller's address. That
// needs a UDP listener reachable from the camera's network. It is therefore
//
//   - run by a go2rtc process of its own per local address (see
//     Manager.hkProcess), so other streams are never touched, only while a
//     HomeKit stream exists (stopped HomeKitGrace after the last one) and
//     not started more often than every HomeKitMinInterval,
//   - bound to the one local address that routes to the camera, never to
//     all interfaces, on a random port,
//   - checked after the start: the port must be held by go2rtc's own
//     process, so that nobody who won the race for the freed port is
//     taken for it (see awaitSRTPOwner). On Linux an owner that cannot be
//     proven fails the start; only development systems without /proc fall
//     back to "the port is bound".

// homeKitConfig is the SRTP receiver of a go2rtc run.
type homeKitConfig struct {
	addr string // "<local ip>:<port>"
}

// routeLocalAddr returns the local address that routes to dst. A UDP
// "connect" sends nothing; it only asks the routing table. A variable for
// tests.
var routeLocalAddr = func(dst netip.Addr) (netip.Addr, error) {
	c, err := net.DialUDP("udp", nil, net.UDPAddrFromAddrPort(netip.AddrPortFrom(dst, 9)))
	if err != nil {
		return netip.Addr{}, err
	}
	defer c.Close()
	ap, ok := netip.AddrFromSlice(c.LocalAddr().(*net.UDPAddr).IP)
	if !ok {
		return netip.Addr{}, errors.New("no local address")
	}
	ap = ap.Unmap()
	if ap.IsUnspecified() {
		return netip.Addr{}, errors.New("no local address")
	}
	return ap, nil
}

// newHomeKitConfig picks a random free UDP port on ip. The probe socket is
// closed before go2rtc binds the port (go2rtc cannot take over a socket), so
// the port is verified after the start instead of trusted.
func newHomeKitConfig(ip netip.Addr) (*homeKitConfig, error) {
	c, err := net.ListenPacket("udp", netip.AddrPortFrom(ip, 0).String())
	if err != nil {
		return nil, fmt.Errorf("%w: no SRTP port: %v", ErrUnavailable, err)
	}
	port := c.LocalAddr().(*net.UDPAddr).Port
	_ = c.Close()
	return &homeKitConfig{addr: netip.AddrPortFrom(ip, uint16(port)).String()}, nil
}

// homeKitCamera extracts the camera's address from a homekit:// source;
// nothing of the URL (it holds a key) is repeated in the error.
func homeKitCamera(raw string) (netip.Addr, error) {
	bad := fmt.Errorf("%w: homekit source without a camera address", ErrInvalidSource)
	u, err := url.Parse(raw)
	if err != nil {
		return netip.Addr{}, bad
	}
	a, err := netip.ParseAddr(u.Hostname())
	if err != nil || a.Zone() != "" {
		return netip.Addr{}, bad
	}
	return a.Unmap(), nil
}

// runnable says whether go2rtc can be started or is running: not closed,
// not waiting for a restart backoff, installed.
func (m *Manager) runnable() error {
	if m.cfg.Endpoint != nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return ErrUnavailable
	}
	if m.proc != nil {
		return nil
	}
	if wait := m.notBefore.Sub(m.cfg.Now()); wait > 0 {
		return fmt.Errorf("%w: go2rtc restarts in %s", ErrUnavailable, wait.Round(time.Second))
	}
	if fi, err := os.Stat(m.binary); err != nil || fi.IsDir() || fi.Mode()&0o111 == 0 {
		return fmt.Errorf("%w: go2rtc not installed (%s)", ErrUnavailable, m.binary)
	}
	return nil
}

var (
	errSRTPNotBound = errors.New("stream: go2rtc does not listen on the SRTP port yet")
	errSRTPForeign  = errors.New("stream: the SRTP port is held by another process")
	// errSRTPUnverifiable: on Linux the owner must be provable.
	errSRTPUnverifiable = errors.New("stream: cannot verify that go2rtc holds the SRTP port")
)

// awaitSRTPOwner waits (a few seconds) until the process pid holds the UDP
// port of addr; a port held by someone else fails at once.
func awaitSRTPOwner(ctx context.Context, pid int, addr, procRoot string) error {
	deadline := time.Now().Add(5 * time.Second)
	for {
		err := checkSRTPOwner(pid, addr, procRoot)
		if err == nil {
			return nil
		}
		if errors.Is(err, errSRTPForeign) || time.Now().After(deadline) || ctx.Err() != nil {
			return fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// checkSRTPOwner verifies that addr is bound and, where the system tells
// (Linux /proc), that the socket belongs to pid. Without /proc only the
// binding can be checked.
func checkSRTPOwner(pid int, addr, procRoot string) error {
	ap, err := netip.ParseAddrPort(addr)
	if err != nil {
		return err
	}
	if c, err := net.ListenPacket("udp", addr); err == nil {
		_ = c.Close()
		return errSRTPNotBound
	}
	inodes, ok := socketInodes(filepath.Join(procRoot, strconv.Itoa(pid), "fd"))
	if !ok {
		return unverifiable("the process's descriptors cannot be read")
	}
	seen := false
	for _, table := range []string{"udp", "udp6"} {
		raw, err := os.ReadFile(filepath.Join(procRoot, "net", table))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(raw), "\n")[1:] {
			f := strings.Fields(line)
			if len(f) < 10 {
				continue
			}
			_, portHex, found := strings.Cut(f[1], ":")
			if p, err := strconv.ParseUint(portHex, 16, 16); !found || err != nil || p != uint64(ap.Port()) {
				continue
			}
			seen = true
			if inodes[f[9]] {
				return nil
			}
		}
	}
	if !seen {
		return unverifiable("the socket table does not list the port")
	}
	return errSRTPForeign
}

// hostOS is runtime.GOOS (a variable for tests).
var hostOS = runtime.GOOS

var warnNoOwnerCheck sync.Once

// unverifiable is the outcome when the owner of the port cannot be told. On
// Linux that is a failure (the check must not fail open: go2rtc is stopped
// and the stream is unavailable). Other systems, which are development
// systems (no /proc), fall back to "the port is bound", with one warning.
func unverifiable(why string) error {
	if hostOS == "linux" {
		return fmt.Errorf("%w: %s", errSRTPUnverifiable, why)
	}
	warnNoOwnerCheck.Do(func() {
		slog.Warn("stream: cannot verify that go2rtc owns its HomeKit SRTP port on this system; only checking that the port is bound")
	})
	return nil
}

// socketInodes lists the socket inodes a process holds; ok is false if its
// descriptors cannot be read.
func socketInodes(dir string) (map[string]bool, bool) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, false
	}
	out := map[string]bool{}
	for _, e := range ents {
		l, err := os.Readlink(filepath.Join(dir, e.Name()))
		if rest, found := strings.CutPrefix(l, "socket:["); err == nil && found {
			out[strings.TrimSuffix(rest, "]")] = true
		}
	}
	return out, true
}
