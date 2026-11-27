package market

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

// Timeouts of the content client's transport.
const (
	dialTimeout   = 10 * time.Second
	tlsTimeout    = 10 * time.Second
	headerTimeout = 30 * time.Second
)

// maxStoredError bounds last_error: error texts may carry server output.
const maxStoredError = 500

// privateIP reports addresses a third-party index must not make the core
// reach: loopback, private (incl. ULA), link-local, multicast, unspecified,
// carrier-grade NAT and 0.0.0.0/8; IPv4-mapped IPv6 counts as its IPv4.
//
// IPv6 forms embedding an IPv4 address (6to4 2002::/16, Teredo 2001::/32,
// NAT64 64:ff9b::/96) are judged by the embedded address; the documentation
// range 2001:db8::/32 is never public.
func privateIP(ip net.IP) bool {
	if v4 := ip.To4(); v4 != nil {
		ip = v4
		if v4[0] == 0 || (v4[0] == 100 && v4[1]&0xc0 == 64) {
			return true
		}
	} else if len(ip) == net.IPv6len {
		switch {
		case ip[0] == 0x20 && ip[1] == 0x02: // 6to4
			return privateIP(net.IP(ip[2:6]))
		case ip[0] == 0x20 && ip[1] == 0x01 && ip[2] == 0 && ip[3] == 0: // Teredo
			c := net.IP{ip[12] ^ 0xff, ip[13] ^ 0xff, ip[14] ^ 0xff, ip[15] ^ 0xff}
			return privateIP(c)
		case ip[0] == 0x20 && ip[1] == 0x01 && ip[2] == 0x0d && ip[3] == 0xb8: // documentation
			return true
		case ip[0] == 0 && ip[1] == 0x64 && ip[2] == 0xff && ip[3] == 0x9b && isZero(ip[4:12]): // NAT64
			return privateIP(net.IP(ip[12:16]))
		}
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified()
}

// blockedAddr is the default dial check for sources that are not local:
// "ip:port" of a private (or not an IP) address.
func blockedAddr(address string) bool {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return true
	}
	ip := net.ParseIP(host)
	return ip == nil || privateIP(ip)
}

func defaultResolve(ctx context.Context, host string) ([]net.IP, error) {
	return net.DefaultResolver.LookupIP(ctx, "ip", host)
}

// sourceIsLocal reports whether the source's own host is a private address;
// only then may its content URLs be private too (LAN sources, spec §4.3).
// Every resolved address must be private: a host that also resolves to a
// public address is public, or a publisher could unlock the LAN with a
// mixed A record set.
//
// Accepted residual risk: this lookup is separate from the index fetch, so a
// hostile DNS server can answer differently in between. The dial check below
// still stops a public source from reaching private addresses, and only a
// source host the admin entered can be classified local.
func (s *Sources) sourceIsLocal(ctx context.Context, rawURL string) (bool, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" {
		return false, fmt.Errorf("%w: Adresse", ErrInvalid)
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); ip != nil {
		return privateIP(ip), nil
	}
	ips, err := s.resolve(ctx, host)
	if err != nil {
		return false, err
	}
	if len(ips) == 0 {
		return false, nil
	}
	for _, ip := range ips {
		if !privateIP(ip) {
			return false, nil
		}
	}
	return true, nil
}

// ContentClient returns the HTTP client for content URLs of a source's index
// (media, and artifacts). The address actually dialed is checked, so
// redirects and DNS rebinding are covered: unless the source's own host is
// private, it cannot reach private addresses. Redirects are capped at 5.
// Idle connections time out after 30 s; callers that are done with the client
// should call CloseIdleConnections on it.
func (s *Sources) ContentClient(src Source) (*http.Client, error) {
	ctx, cancel := context.WithTimeout(s.root, fetchTimeout)
	defer cancel()
	local, err := s.sourceIsLocal(ctx, src.URL)
	if err != nil {
		return nil, err
	}
	return s.contentClient(local), nil
}

// PublicContentClient is ContentClient for a fixed public service (GitHub):
// private addresses are always refused, whatever its host resolves to, so
// a forged DNS answer cannot open the local network.
func (s *Sources) PublicContentClient() *http.Client { return s.contentClient(false) }

// contentClient builds the client; local allows private addresses.
func (s *Sources) contentClient(local bool) *http.Client {
	dialer := &net.Dialer{Timeout: dialTimeout, Control: func(_, address string, _ syscall.RawConn) error {
		if !local && s.blocked(address) {
			return errors.New("Adresse im lokalen Netz, die Quelle liegt nicht dort")
		}
		return nil
	}}
	return &http.Client{
		// A server that accepts and then stalls must not hold a download
		// (or Restore at start) forever: connect, TLS and the response head
		// are bounded here, the body by the caller's context.
		Transport: &http.Transport{DialContext: dialer.DialContext, TLSHandshakeTimeout: tlsTimeout,
			ResponseHeaderTimeout: headerTimeout, IdleConnTimeout: 30 * time.Second},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return fmt.Errorf("mehr als %d Weiterleitungen", maxRedirects)
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return errors.New("Weiterleitung auf kein http(s)")
			}
			return nil
		},
	}
}

// redactURL drops userinfo and query, which may carry secrets, for errors
// and logs.
func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "(ungültige Adresse)"
	}
	u.User, u.RawQuery, u.Fragment = nil, "", ""
	return u.String()
}

// truncateUTF8 cuts s to at most n bytes without splitting a character.
func truncateUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// cleanupMedia deletes cached images no stored index references.
// It holds the write lock of mediaMu while it snapshots the indexes and
// deletes, so no prefetch (read lock) has a half-written file around.
func (s *Sources) cleanupMedia(ctx context.Context) {
	s.mediaMu.Lock()
	defer s.mediaMu.Unlock()
	rows, err := s.db.QueryContext(ctx, `SELECT index_json FROM market_sources WHERE index_json IS NOT NULL`)
	if err != nil {
		return
	}
	keep := map[string]bool{}
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			rows.Close()
			return
		}
		idx, err := ParseIndex(data)
		if err != nil { // unsure what is referenced: keep everything
			rows.Close()
			return
		}
		for _, m := range mediaOf(idx) {
			keep[m.SHA256] = true
		}
	}
	rows.Close()
	if rows.Err() != nil {
		return
	}
	entries, err := os.ReadDir(s.mediaDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if sha256Pattern.MatchString(e.Name()) && !keep[e.Name()] && !strings.HasPrefix(e.Name(), ".") {
			os.Remove(filepath.Join(s.mediaDir, e.Name()))
		}
	}
}

func isZero(b []byte) bool {
	for _, x := range b {
		if x != 0 {
			return false
		}
	}
	return true
}
