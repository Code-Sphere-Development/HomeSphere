// Package caldav is the HTTP client for CalDAV calendars and ICS
// subscriptions (spec §6, §7). It knows nothing about the calendar store;
// the sync passes URLs, time windows and credentials in.
package caldav

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	"smarthome/internal/version"
)

// XML namespaces used by the client.
const (
	nsDAV    = "DAV:"
	nsCalDAV = "urn:ietf:params:xml:ns:caldav"
	nsCS     = "http://calendarserver.org/ns/"
	nsApple  = "http://apple.com/ns/ical/"
)

// Options configures a Client.
type Options struct {
	// HTTP is the underlying client (tests pass the httptest TLS client).
	// Only its Timeout (capped at RequestTimeout), Jar and Transport are
	// used; the Transport must be an *http.Transport (or nil), which is
	// cloned with a dialer enforcing the destination policy, without proxy.
	// Redirects are always handled by the caldav client itself.
	HTTP *http.Client
	// UserAgent defaults to "HomeSphere/<version>".
	UserAgent string
	// Resolve replaces DNS resolution in the policy dialer (tests).
	Resolve Resolver
}

// Client talks to one CalDAV server (or fetches ICS subscriptions).
//
// Credentials go only to hosts on the allow-list: the configured host, hosts
// named during discovery by responses that came from an allowed host
// (principal, calendar home, calendar URLs) and hosts added with Trust.
// Over plain HTTP they are sent only to peers with a local address. A
// redirect to any other host is followed without the Authorization header;
// nothing learned from such a host is trusted. CTag, FetchEvents, Put and
// Delete accept only URLs on allowed hosts (ErrUntrustedHost otherwise).
type Client struct {
	base  *url.URL
	doer  *httpDoer
	creds *creds
}

// RemoteCalendar is a calendar collection found on the server.
type RemoteCalendar struct {
	URL, Name, Color string
	// Writable is false only when the server reports a privilege set without
	// write/write-content; without one the calendar counts as writable and a
	// later 403 on PUT maps to class auth.
	Writable bool
}

// Object is one calendar object resource. Href is an absolute URL.
type Object struct {
	Href, ETag, ICS string
}

// New builds a client for baseURL (a server root, a DAV root, a principal or
// a direct calendar URL; webcal:// is read as https://).
func New(baseURL, username, password string, opts Options) (*Client, error) {
	u, err := normalizeURL(baseURL)
	if err != nil {
		return nil, err
	}
	if opts.UserAgent == "" {
		opts.UserAgent = "HomeSphere/" + version.Version
	}
	if opts.Resolve == nil {
		opts.Resolve = defaultResolver
	}
	return &Client{
		base:  u,
		doer:  newDoer(opts.HTTP, opts.UserAgent, opts.Resolve),
		creds: newCreds(username, password, u),
	}, nil
}

// Trust adds the host of rawURL to the credential allow-list. The sync calls
// it with the stored calendar URLs (found by an earlier Discover) after
// building a client, e.g. for iCloud's pXX-caldav host.
func (c *Client) Trust(rawURL string) error {
	u, err := normalizeURL(rawURL)
	if err != nil {
		return err
	}
	c.creds.allow(u)
	return nil
}

// trustedURL parses a URL passed by the caller (relative to the base URL)
// and requires its host to be on the allow-list.
func (c *Client) trustedURL(op, raw string) (*url.URL, error) {
	u, err := c.base.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return nil, &Error{Class: ClassBadResponse, Op: op}
	}
	if !c.creds.isAllowed(u) {
		return nil, &Error{Class: ClassBadResponse, Op: op, Err: ErrUntrustedHost}
	}
	u.Fragment = ""
	return u, nil
}

// --- WebDAV multistatus ---

type multistatus struct {
	XMLName   xml.Name   `xml:"DAV: multistatus"`
	Responses []response `xml:"DAV: response"`
}

type response struct {
	Href      string     `xml:"DAV: href"`
	Status    string     `xml:"DAV: status"`
	Propstats []propstat `xml:"DAV: propstat"`
}

type propstat struct {
	Status string `xml:"DAV: status"`
	Prop   prop   `xml:"DAV: prop"`
}

type anyElem struct {
	XMLName xml.Name
}

type hrefProp struct {
	Href string `xml:"DAV: href"`
}

type compSet struct {
	Comps []struct {
		Name string `xml:"name,attr"`
	} `xml:"urn:ietf:params:xml:ns:caldav comp"`
}

type privSet struct {
	Privileges []struct {
		Kinds []anyElem `xml:",any"`
	} `xml:"DAV: privilege"`
}

type prop struct {
	ResourceType *struct {
		Kinds []anyElem `xml:",any"`
	} `xml:"DAV: resourcetype"`
	DisplayName  string    `xml:"DAV: displayname"`
	Color        string    `xml:"http://apple.com/ns/ical/ calendar-color"`
	CTag         string    `xml:"http://calendarserver.org/ns/ getctag"`
	SyncToken    string    `xml:"DAV: sync-token"`
	ETag         string    `xml:"DAV: getetag"`
	CalendarData string    `xml:"urn:ietf:params:xml:ns:caldav calendar-data"`
	Principal    *hrefProp `xml:"DAV: current-user-principal"`
	Home         *hrefProp `xml:"urn:ietf:params:xml:ns:caldav calendar-home-set"`
	Components   *compSet  `xml:"urn:ietf:params:xml:ns:caldav supported-calendar-component-set"`
	Privileges   *privSet  `xml:"DAV: current-user-privilege-set"`
}

// okProp merges the props of all propstats with a 2xx status (a 404 propstat
// lists the properties the server does not have).
func (r response) okProp() (prop, bool) {
	var out prop
	found := false
	for _, ps := range r.Propstats {
		if !statusOK(ps.Status) {
			continue
		}
		found = true
		p := ps.Prop
		if p.ResourceType != nil {
			out.ResourceType = p.ResourceType
		}
		if p.DisplayName != "" {
			out.DisplayName = p.DisplayName
		}
		if p.Color != "" {
			out.Color = p.Color
		}
		if p.CTag != "" {
			out.CTag = p.CTag
		}
		if p.SyncToken != "" {
			out.SyncToken = p.SyncToken
		}
		if p.ETag != "" {
			out.ETag = p.ETag
		}
		if p.CalendarData != "" {
			out.CalendarData = p.CalendarData
		}
		if p.Principal != nil {
			out.Principal = p.Principal
		}
		if p.Home != nil {
			out.Home = p.Home
		}
		if p.Components != nil {
			out.Components = p.Components
		}
		if p.Privileges != nil {
			out.Privileges = p.Privileges
		}
	}
	return out, found
}

// statusOK reports whether a DAV status line ("HTTP/1.1 200 OK") is 2xx.
// An empty status counts as OK.
func statusOK(s string) bool {
	f := strings.Fields(s)
	if len(f) < 2 {
		return s == ""
	}
	return len(f[1]) == 3 && f[1][0] == '2'
}

func (p prop) hasType(space, local string) bool {
	if p.ResourceType == nil {
		return false
	}
	for _, k := range p.ResourceType.Kinds {
		if k.XMLName.Space == space && k.XMLName.Local == local {
			return true
		}
	}
	return false
}

// supportsVEVENT is true when the component set lists VEVENT or is absent.
func (p prop) supportsVEVENT() bool {
	if p.Components == nil || len(p.Components.Comps) == 0 {
		return true
	}
	for _, c := range p.Components.Comps {
		if strings.EqualFold(c.Name, "VEVENT") {
			return true
		}
	}
	return false
}

// writable is false only when a privilege set is reported without write.
func (p prop) writable() bool {
	if p.Privileges == nil {
		return true
	}
	for _, pr := range p.Privileges.Privileges {
		for _, k := range pr.Kinds {
			if k.XMLName.Space == nsDAV && (k.XMLName.Local == "write" ||
				k.XMLName.Local == "write-content" || k.XMLName.Local == "all") {
				return true
			}
		}
	}
	return false
}

// davRequest sends a PROPFIND/REPORT and parses the 207 multistatus.
func (c *Client) davRequest(ctx context.Context, method string, u *url.URL, depth, body string) (*multistatus, *url.URL, error) {
	h := http.Header{}
	h.Set("Content-Type", "application/xml; charset=utf-8")
	h.Set("Depth", depth)
	resp, final, err := c.doer.do(ctx, method, method, u, []byte(body), h, c.creds)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMultiStatus {
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return nil, nil, &Error{Class: ClassBadResponse, Op: method, Code: resp.StatusCode}
		}
		return nil, nil, statusError(method, resp.StatusCode)
	}
	b, err := readBody(method, resp.Body)
	if err != nil {
		return nil, nil, err
	}
	if err := checkDepth(b); err != nil {
		return nil, nil, &Error{Class: ClassBadResponse, Op: method, Err: err}
	}
	var ms multistatus
	if err := xml.NewDecoder(bytes.NewReader(b)).Decode(&ms); err != nil {
		return nil, nil, &Error{Class: ClassBadResponse, Op: method, Err: err}
	}
	return &ms, final, nil
}

// maxXMLDepth bounds element nesting; real multistatus bodies stay below 10.
const maxXMLDepth = 64

var errTooDeep = errors.New("caldav: xml nested too deeply")

// checkDepth rejects XML nested deeper than maxXMLDepth (hostile bodies).
func checkDepth(b []byte) error {
	d := xml.NewDecoder(bytes.NewReader(b))
	depth := 0
	for {
		tok, err := d.RawToken()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		switch tok.(type) {
		case xml.StartElement:
			if depth++; depth > maxXMLDepth {
				return errTooDeep
			}
		case xml.EndElement:
			depth--
		}
	}
}

// find returns the response for target (by path), or the only response.
func (ms *multistatus) find(base, target *url.URL) (response, bool) {
	for _, r := range ms.Responses {
		u, err := base.Parse(r.Href)
		if err == nil && samePath(u.Path, target.Path) {
			return r, true
		}
	}
	if len(ms.Responses) == 1 {
		return ms.Responses[0], true
	}
	return response{}, false
}

func samePath(a, b string) bool {
	return strings.TrimSuffix(a, "/") == strings.TrimSuffix(b, "/")
}
