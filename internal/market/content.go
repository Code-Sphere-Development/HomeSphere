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
	"unicode/utf8"
)

// maxStoredError bounds last_error: error texts may carry server output.
const maxStoredError = 500

// privateIP reports addresses a third-party index must not make the core
// reach: loopback, private (incl. ULA), link-local, multicast, unspecified,
// carrier-grade NAT and 0.0.0.0/8; IPv4-mapped IPv6 counts as its IPv4.
func privateIP(ip net.IP) bool {
	if v4 := ip.To4(); v4 != nil {
		ip = v4
		if v4[0] == 0 || (v4[0] == 100 && v4[1]&0xc0 == 64) {
			return true
		}
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified()
}

func defaultResolve(ctx context.Context, host string) ([]net.IP, error) {
	return net.DefaultResolver.LookupIP(ctx, "ip", host)
}

// sourceIsLocal reports whether the source's own host is a private address;
// only then may its content URLs be private too (LAN sources, spec §4.3).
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
	for _, ip := range ips {
		if privateIP(ip) {
			return true, nil
		}
	}
	return false, nil
}

// ContentClient returns the HTTP client for content URLs of a source's index
// (media, and artifacts). The address actually dialed is checked, so
// redirects and DNS rebinding are covered: unless the source's own host is
// private, it cannot reach private addresses. Redirects are capped at 5.
func (s *Sources) ContentClient(src Source) (*http.Client, error) {
	ctx, cancel := context.WithTimeout(s.root, fetchTimeout)
	defer cancel()
	local, err := s.sourceIsLocal(ctx, src.URL)
	if err != nil {
		return nil, err
	}
	dialer := &net.Dialer{Control: func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		if ip := net.ParseIP(host); !local && (ip == nil || privateIP(ip)) {
			return errors.New("Adresse im lokalen Netz, die Quelle liegt nicht dort")
		}
		return nil
	}}
	return &http.Client{
		Transport: &http.Transport{DialContext: dialer.DialContext, TLSHandshakeTimeout: fetchTimeout},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return fmt.Errorf("mehr als %d Weiterleitungen", maxRedirects)
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return errors.New("Weiterleitung auf kein http(s)")
			}
			return nil
		},
	}, nil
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
func (s *Sources) cleanupMedia(ctx context.Context) {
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
