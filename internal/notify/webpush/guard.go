package webpush

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"syscall"
	"time"
)

// ErrBlockedEndpoint is returned for a push endpoint that is not https or
// that resolves to (or is dialed at) an address of the own host or network.
var ErrBlockedEndpoint = errors.New("webpush: endpoint not allowed")

// blockedPrefixes are ranges besides those netip classifies itself
// (loopback, private, link-local, multicast, unspecified).
var blockedPrefixes = mustPrefixes(
	"0.0.0.0/8",       // "this" network
	"100.64.0.0/10",   // carrier-grade NAT
	"192.0.0.0/24",    // IETF protocol assignments
	"192.0.2.0/24",    // documentation
	"198.18.0.0/15",   // benchmarking
	"198.51.100.0/24", // documentation
	"203.0.113.0/24",  // documentation
	"240.0.0.0/4",     // reserved, broadcast
	"::/96",           // IPv4-compatible (deprecated)
	"64:ff9b::/96",    // NAT64: reaches the embedded IPv4 address
	"64:ff9b:1::/48",  // local-use NAT64
	"100::/64",        // discard-only
	"2001::/32",       // Teredo
	"2001:db8::/32",   // documentation
	"2002::/16",       // 6to4: embeds an IPv4 address
	"fec0::/10",       // site-local (deprecated)
)

func mustPrefixes(s ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(s))
	for i, p := range s {
		out[i] = netip.MustParsePrefix(p)
	}
	return out
}

// Blocked reports whether a push request must not go to a: loopback,
// private, link-local, unspecified, multicast, carrier-grade NAT and the
// other special-purpose ranges, IPv4 and IPv6 (IPv4-mapped addresses are
// judged as IPv4).
func Blocked(a netip.Addr) bool {
	a = a.Unmap().WithZone("")
	if !a.IsValid() || a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() ||
		a.IsInterfaceLocalMulticast() || a.IsMulticast() || a.IsUnspecified() {
		return true
	}
	for _, p := range blockedPrefixes {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// Guard keeps push requests away from internal addresses: the endpoint is
// checked when a subscription is made (Check) and again, on the actual
// address, when a connection is dialed (Client), which also defeats DNS
// rebinding.
type Guard struct {
	// Lookup resolves a host name; nil uses the system resolver.
	Lookup func(ctx context.Context, host string) ([]netip.Addr, error)
	// Allow, if set, exempts addresses from the block (tests let
	// httptest servers on 127.0.0.1 through; never set in production).
	Allow func(netip.Addr) bool
}

func (g *Guard) blocked(a netip.Addr) bool {
	if g.Allow != nil && g.Allow(a.Unmap()) {
		return false
	}
	return Blocked(a)
}

func (g *Guard) lookup(ctx context.Context, host string) ([]netip.Addr, error) {
	if g.Lookup != nil {
		return g.Lookup(ctx, host)
	}
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

// Check validates a push endpoint: https, no credentials, a host that
// resolves, and no resolved address in a blocked range.
func (g *Guard) Check(ctx context.Context, endpoint string) error {
	u, err := url.Parse(endpoint)
	if err != nil {
		return fmt.Errorf("%w: invalid URL", ErrBlockedEndpoint)
	}
	if u.Scheme != "https" || u.Host == "" || u.Hostname() == "" || u.User != nil {
		return fmt.Errorf("%w: https URL required", ErrBlockedEndpoint)
	}
	host := u.Hostname()
	var addrs []netip.Addr
	if a, err := netip.ParseAddr(host); err == nil {
		addrs = []netip.Addr{a}
	} else if addrs, err = g.lookup(ctx, host); err != nil {
		return fmt.Errorf("%w: host does not resolve", ErrBlockedEndpoint)
	}
	if len(addrs) == 0 {
		return fmt.Errorf("%w: host does not resolve", ErrBlockedEndpoint)
	}
	for _, a := range addrs {
		if g.blocked(a) {
			return fmt.Errorf("%w: address not allowed", ErrBlockedEndpoint)
		}
	}
	return nil
}

// control is the dialer hook: it sees the address about to be connected.
func (g *Guard) control(network, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return fmt.Errorf("%w: unreadable address", ErrBlockedEndpoint)
	}
	if g.blocked(ap.Addr()) {
		return fmt.Errorf("%w: address not allowed", ErrBlockedEndpoint)
	}
	return nil
}

// Client returns the HTTP client for push requests: no proxy, no redirects
// (a redirect could lead inside), every dialed address checked and a
// timeout. tlsCfg may be nil (tests trust their server certificate).
func (g *Guard) Client(tlsCfg *tls.Config, timeout time.Duration) *http.Client {
	d := &net.Dialer{Timeout: 5 * time.Second, Control: g.control}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:               nil,
			DialContext:         d.DialContext,
			TLSClientConfig:     tlsCfg,
			TLSHandshakeTimeout: 5 * time.Second,
			MaxIdleConnsPerHost: 2,
			IdleConnTimeout:     30 * time.Second,
			ForceAttemptHTTP2:   true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}
