package caldav

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// HTTP rules of spec §7, kept in one place.
const (
	// MaxBody is the largest response body the client reads (10 MiB).
	MaxBody = 10 << 20
	// RequestTimeout bounds every request including reading its body.
	RequestTimeout = 30 * time.Second
	// MaxRedirects is the number of redirects followed per request.
	MaxRedirects = 5
)

// Error classes (spec §7). ClassSecretMissing is set by the sync, not here.
const (
	ClassAuth        = "auth"
	ClassNotFound    = "not_found"
	ClassUnreachable = "unreachable"
	ClassTimeout     = "timeout"
	ClassTooLarge    = "too_large"
	ClassBadResponse = "bad_response"
)

// Error is a classified client error. Its text never contains server output.
type Error struct {
	Class string
	Op    string // e.g. "PROPFIND", "REPORT", "PUT"
	Code  int    // HTTP status, 0 when none
	Err   error  // underlying cause, may be nil
}

func (e *Error) Error() string {
	msg := "caldav: " + e.Op + ": " + e.Class
	if e.Code != 0 {
		msg += fmt.Sprintf(" (status %d)", e.Code)
	}
	return msg
}

func (e *Error) Unwrap() error { return e.Err }

// ErrPreconditionFailed is returned by Put and Delete on 412: the object
// changed on the server (or already exists for a create).
var ErrPreconditionFailed = errors.New("caldav: precondition failed")

// ErrInsecureAuth means credentials would travel over plain HTTP to a host
// outside the local network. Its class is unreachable.
var ErrInsecureAuth = errors.New("caldav: basic auth over plain http to a non-local host refused")

// ErrForbiddenDestination means a request would reach an address outside the
// destination policy (link-local/metadata, 0.0.0.0/8, unspecified,
// multicast) or the transport cannot enforce it. Its class is unreachable.
var ErrForbiddenDestination = errors.New("caldav: destination address not allowed")

// ErrOutsideCalendar means an object href does not lie inside the calendar
// collection it is written to or deleted from. Its class is bad_response.
var ErrOutsideCalendar = errors.New("caldav: href outside the calendar collection")

// ErrUntrustedHost means a URL points to a host outside the credential
// allow-list where the client requires a trusted one (CalDAV requests on
// caller URLs, discovery hrefs from untrusted responses). Its class is
// bad_response.
var ErrUntrustedHost = errors.New("caldav: url on an untrusted host")

// ErrRedirect means a redirect broke the rules (HTTPS→HTTP, more than
// MaxRedirects, PUT/DELETE to another host: class unreachable; 303 for a
// method other than GET/HEAD: class bad_response).
var ErrRedirect = errors.New("caldav: redirect refused")

// ErrorClass maps an error to one of the classes of spec §7. Unclassified
// errors (including ErrPreconditionFailed) map to bad_response; nil to "".
func ErrorClass(err error) string {
	if err == nil {
		return ""
	}
	var ce *Error
	if errors.As(err, &ce) {
		return ce.Class
	}
	return classifyTransport(err)
}

// classifyTransport classifies an error of http.Client.Do or a body read.
func classifyTransport(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return ClassTimeout
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return ClassTimeout
	}
	if errors.Is(err, ErrInsecureAuth) || errors.Is(err, ErrRedirect) || errors.Is(err, ErrForbiddenDestination) {
		return ClassUnreachable
	}
	if errors.Is(err, ErrUntrustedHost) || errors.Is(err, ErrOutsideCalendar) {
		return ClassBadResponse
	}
	var ue *url.Error
	if errors.As(err, &ue) || errors.As(err, &ne) || errors.Is(err, context.Canceled) {
		return ClassUnreachable
	}
	return ClassBadResponse
}

// statusError classifies a non-success HTTP status.
func statusError(op string, code int) error {
	class := ClassBadResponse
	switch code {
	case http.StatusUnauthorized, http.StatusForbidden:
		class = ClassAuth
	case http.StatusNotFound, http.StatusGone:
		class = ClassNotFound
	case http.StatusRequestEntityTooLarge:
		class = ClassTooLarge
	}
	return &Error{Class: class, Op: op, Code: code}
}

// readBody reads at most MaxBody bytes; a longer body is too_large.
func readBody(op string, r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, MaxBody+1))
	if err != nil {
		return nil, &Error{Class: classifyTransport(err), Op: op, Err: err}
	}
	if len(b) > MaxBody {
		return nil, &Error{Class: ClassTooLarge, Op: op}
	}
	return b, nil
}

// Resolver resolves a host name to its addresses (net.Resolver.LookupIP).
type Resolver func(ctx context.Context, host string) ([]net.IP, error)

func defaultResolver(ctx context.Context, host string) ([]net.IP, error) {
	return net.DefaultResolver.LookupIP(ctx, "ip", host)
}

// creds holds Basic-auth credentials and the hosts allowed to receive them:
// the configured host, hosts named by trusted servers during discovery and
// hosts the caller trusts explicitly (spec §7). Hosts are compared as
// lower-case host:port with the default port filled in.
type creds struct {
	username, password string

	mu      sync.Mutex
	allowed map[string]bool
}

func newCreds(username, password string, hosts ...*url.URL) *creds {
	c := &creds{username: username, password: password, allowed: map[string]bool{}}
	for _, u := range hosts {
		c.allow(u)
	}
	return c
}

func (c *creds) empty() bool { return c == nil || (c.username == "" && c.password == "") }

func (c *creds) allow(u *url.URL) {
	if c == nil || u == nil {
		return
	}
	c.mu.Lock()
	c.allowed[hostKey(u)] = true
	c.mu.Unlock()
}

func (c *creds) isAllowed(u *url.URL) bool {
	if c == nil || u == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.allowed[hostKey(u)]
}

// authorize adds Basic auth to req when its host may receive the
// credentials and reports whether it did.
func (c *creds) authorize(req *http.Request) bool {
	if c.empty() || !c.isAllowed(req.URL) {
		return false
	}
	req.SetBasicAuth(c.username, c.password)
	return true
}

// localIP reports whether ip is loopback or private (RFC 1918, fc00::/7);
// only such peers receive Basic auth over plain HTTP.
func localIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate()
}

// forbiddenIP reports addresses no request may reach, whatever the URL:
// link-local (169.254.0.0/16 incl. cloud metadata, fe80::/10), 0.0.0.0/8,
// unspecified and multicast. IPv4-mapped IPv6 forms are covered because the
// net.IP predicates look at the IPv4 form. Private and loopback addresses
// stay allowed (spec §7: admin-entered URL, Nextcloud in the LAN).
func forbiddenIP(ip net.IP) bool {
	if ip4 := ip.To4(); ip4 != nil && ip4[0] == 0 {
		return true
	}
	return ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsMulticast()
}

type dialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// guardedDialer wraps a dial function with the destination policy: the host
// is resolved with resolve (IP literals as they are), every address is
// checked and exactly those addresses are dialled, so the check applies to
// the peer actually connected to (no DNS rebinding between check and dial).
// Forbidden addresses fail with ErrForbiddenDestination; with requireLocal
// (plain-HTTP requests carrying credentials) every address must also be
// local, else ErrInsecureAuth. localhost and *.local names pass that check
// because they resolve to local addresses.
func guardedDialer(resolve Resolver, dial dialFunc, requireLocal bool) dialFunc {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		var ips []net.IP
		if ip := net.ParseIP(host); ip != nil {
			ips = []net.IP{ip}
		} else if ips, err = resolve(ctx, host); err != nil {
			return nil, err
		}
		if len(ips) == 0 {
			return nil, &net.DNSError{Err: "no addresses", Name: host, IsNotFound: true}
		}
		for _, ip := range ips {
			if forbiddenIP(ip) {
				return nil, ErrForbiddenDestination
			}
			if requireLocal && !localIP(ip) {
				return nil, ErrInsecureAuth
			}
		}
		var lastErr error
		for _, ip := range ips {
			conn, err := dial(ctx, network, net.JoinHostPort(ip.String(), port))
			if err == nil {
				return conn, nil
			}
			lastErr = err
		}
		return nil, lastErr
	}
}

// hostKey normalises the authority of u for the allow-list.
func hostKey(u *url.URL) string {
	host, port := strings.ToLower(u.Hostname()), u.Port()
	if port == "" {
		port = "80"
		if u.Scheme == "https" {
			port = "443"
		}
	}
	return net.JoinHostPort(host, port)
}

// httpDoer sends single requests; redirects are handled by do.
type httpDoer struct {
	// hc and hcLocal use clones of the configured *http.Transport whose
	// dialer enforces the destination policy; hcLocal additionally dials
	// local addresses only and serves plain-HTTP requests with credentials
	// (separate connection pools). Both are nil when the configured
	// RoundTripper is not an *http.Transport: the policy cannot be enforced
	// then and every request is refused.
	hc, hcLocal *http.Client
	userAgent   string
}

func newDoer(base *http.Client, userAgent string, resolve Resolver) *httpDoer {
	d := &httpDoer{userAgent: userAgent}
	var proto *http.Transport
	var timeout time.Duration
	var jar http.CookieJar
	if base != nil {
		timeout, jar = base.Timeout, base.Jar
	}
	switch t := transportOf(base).(type) {
	case nil:
		proto = http.DefaultTransport.(*http.Transport)
	case *http.Transport:
		proto = t
	default:
		return d
	}
	if timeout == 0 || timeout > RequestTimeout {
		timeout = RequestTimeout
	}
	build := func(requireLocal bool) *http.Client {
		tr := proto.Clone()
		dial := dialFunc(tr.DialContext)
		if dial == nil {
			dial = (&net.Dialer{Timeout: RequestTimeout}).DialContext
		}
		tr.DialContext = guardedDialer(resolve, dial, requireLocal)
		// Custom TLS dialers would bypass DialContext; a proxy would hide
		// the peer address.
		tr.DialTLSContext, tr.DialTLS, tr.Dial, tr.Proxy = nil, nil, nil, nil
		return &http.Client{Transport: tr, Timeout: timeout, Jar: jar,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	d.hc, d.hcLocal = build(false), build(true)
	return d
}

func transportOf(c *http.Client) http.RoundTripper {
	if c == nil {
		return nil
	}
	return c.Transport
}

// do sends a request and follows at most MaxRedirects redirects itself,
// keeping method and body (as WebDAV clients do). It refuses HTTPS→HTTP,
// 303 for methods other than GET/HEAD (bad_response) and redirects of
// PUT/DELETE to another host (the body or deletion must not go elsewhere).
// The Authorization header is re-decided for every hop: a redirect to a host
// outside the allow-list is followed without credentials. Plain-HTTP
// requests with credentials go through the local-only transport. It returns
// the final response (status not checked) and its URL.
func (d *httpDoer) do(ctx context.Context, op, method string, u *url.URL, body []byte,
	header http.Header, cr *creds) (*http.Response, *url.URL, error) {
	ctx, cancel := context.WithTimeout(ctx, RequestTimeout)
	fail := func(class string, code int, err error) (*http.Response, *url.URL, error) {
		cancel()
		return nil, nil, &Error{Class: class, Op: op, Code: code, Err: err}
	}
	cur := u
	for hop := 0; ; hop++ {
		var rd io.Reader
		if body != nil {
			rd = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, cur.String(), rd)
		if err != nil {
			return fail(ClassBadResponse, 0, err)
		}
		for k, v := range header {
			req.Header[k] = v
		}
		req.Header.Set("User-Agent", d.userAgent)
		if d.hc == nil {
			return fail(ClassUnreachable, 0, ErrForbiddenDestination)
		}
		hc := d.hc
		if cr.authorize(req) && cur.Scheme != "https" {
			hc = d.hcLocal
		}
		resp, err := hc.Do(req)
		if err != nil {
			return fail(classifyTransport(err), 0, err)
		}
		if !isRedirect(resp.StatusCode) {
			resp.Body = &cancelBody{ReadCloser: resp.Body, cancel: cancel}
			return resp, cur, nil
		}
		code := resp.StatusCode
		loc := resp.Header.Get("Location")
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		next, perr := cur.Parse(loc)
		switch {
		case loc == "" || perr != nil || (next.Scheme != "http" && next.Scheme != "https"):
			return fail(ClassBadResponse, code, nil)
		case code == http.StatusSeeOther && method != http.MethodGet && method != http.MethodHead:
			return fail(ClassBadResponse, code, fmt.Errorf("%w: 303 for %s", ErrRedirect, method))
		case hop >= MaxRedirects:
			return fail(ClassUnreachable, 0, fmt.Errorf("%w: too many redirects", ErrRedirect))
		case cur.Scheme == "https" && next.Scheme == "http":
			return fail(ClassUnreachable, 0, fmt.Errorf("%w: https to http", ErrRedirect))
		case (method == http.MethodPut || method == http.MethodDelete) && hostKey(next) != hostKey(cur):
			return fail(ClassUnreachable, 0, fmt.Errorf("%w: %s to another host", ErrRedirect, method))
		}
		next.User = nil
		cur = next
	}
}

func isRedirect(code int) bool {
	switch code {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true
	}
	return false
}

// cancelBody releases the request context when the body is closed.
type cancelBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *cancelBody) Close() error {
	err := b.ReadCloser.Close()
	b.cancel()
	return err
}

// normalizeURL parses raw, maps webcal:// to https:// and rejects anything
// but absolute http(s) URLs without user info.
func normalizeURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("caldav: invalid url")
	}
	if strings.EqualFold(u.Scheme, "webcal") {
		u.Scheme = "https"
	}
	u.Scheme = strings.ToLower(u.Scheme)
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("caldav: url must be absolute http(s)")
	}
	if u.User != nil {
		return nil, fmt.Errorf("caldav: url must not contain credentials")
	}
	u.Fragment = ""
	return u, nil
}
