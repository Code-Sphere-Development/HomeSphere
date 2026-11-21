//go:build matterit && linux

package matterit

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// socketInodes returns the inodes of the sockets the process holds open.
func socketInodes(t *testing.T, pid int) map[string]bool {
	t.Helper()
	dir := fmt.Sprintf("/proc/%d/fd", pid)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, e := range entries {
		target, err := os.Readlink(filepath.Join(dir, e.Name()))
		if err == nil && strings.HasPrefix(target, "socket:[") {
			out[strings.TrimSuffix(strings.TrimPrefix(target, "socket:["), "]")] = true
		}
	}
	return out
}

type inetSocket struct {
	proto string
	port  int
	state string // hex state of /proc/net/*: 0A = TCP LISTEN
}

// inetSockets lists the TCP and UDP sockets (IPv4 and IPv6) of the process.
func inetSockets(t *testing.T, pid int) []inetSocket {
	t.Helper()
	inodes := socketInodes(t, pid)
	var out []inetSocket
	for _, proto := range []string{"tcp", "tcp6", "udp", "udp6"} {
		f, err := os.Open(fmt.Sprintf("/proc/%d/net/%s", pid, proto))
		if err != nil {
			continue // no IPv6 in this namespace
		}
		sc := bufio.NewScanner(f)
		sc.Scan() // header
		for sc.Scan() {
			fields := strings.Fields(sc.Text())
			if len(fields) < 10 || !inodes[fields[9]] {
				continue
			}
			local := fields[1]
			port, err := strconv.ParseInt(local[strings.LastIndex(local, ":")+1:], 16, 32)
			if err != nil {
				t.Fatalf("%s: %q", proto, local)
			}
			out = append(out, inetSocket{proto: proto, port: int(port), state: fields[3]})
		}
		f.Close()
	}
	return out
}

// TestNoListeningSocketsExceptMatter: after start, the plugin listens on no
// TCP port at all and holds UDP sockets only on one operational port and on
// mDNS (5353). It talks to the core over the Unix socket only.
func TestNoListeningSocketsExceptMatter(t *testing.T) {
	light := startDevice(t, "light", 5551, 20202031, 3851)
	p := startPlugin(t, "sockets")
	p.commission(light.code()) // the controller is fully up, with a subscription
	time.Sleep(time.Second)

	socks := inetSockets(t, p.pid())
	operational := map[int]bool{}
	for _, s := range socks {
		switch {
		case strings.HasPrefix(s.proto, "tcp") && s.state == "0A":
			t.Errorf("listening TCP socket on port %d (%s)", s.port, s.proto)
		case strings.HasPrefix(s.proto, "tcp"):
			// an outgoing connection is no listening socket
		case s.port == 5353:
		default:
			operational[s.port] = true
		}
	}
	if len(operational) != 1 {
		t.Errorf("UDP ports besides mDNS: %v, want exactly one operational port (all sockets: %+v)", operational, socks)
	}
	t.Logf("sockets: %+v", socks)
}
