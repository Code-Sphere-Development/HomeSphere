package caldav

import (
	"context"
	"net/url"
	"path"
	"sort"
	"strings"
)

const propfindDiscover = `<?xml version="1.0" encoding="utf-8"?>
<d:propfind xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav" xmlns:a="http://apple.com/ns/ical/">
  <d:prop>
    <d:resourcetype/>
    <d:displayname/>
    <d:current-user-principal/>
    <d:current-user-privilege-set/>
    <c:calendar-home-set/>
    <c:supported-calendar-component-set/>
    <a:calendar-color/>
  </d:prop>
</d:propfind>`

// Discover finds the calendars of the account, sorted by name (spec §7):
// a direct calendar URL is returned as is; otherwise the base URL (or
// /.well-known/caldav) leads to the current-user-principal, its
// calendar-home-set and a Depth-1 PROPFIND on the home. Only collections of
// resourcetype calendar that support VEVENT are returned.
func (c *Client) Discover(ctx context.Context) ([]RemoteCalendar, error) {
	ms, final, err := c.davRequest(ctx, "PROPFIND", c.base, "0", propfindDiscover)
	var p prop
	if err == nil {
		if r, ok := ms.find(final, final); ok {
			p, _ = r.okProp()
		}
		if p.hasType(nsCalDAV, "calendar") {
			if !c.creds.isAllowed(final) {
				return nil, &Error{Class: ClassBadResponse, Op: "discover", Err: ErrUntrustedHost}
			}
			if !p.supportsVEVENT() {
				return nil, &Error{Class: ClassNotFound, Op: "discover"}
			}
			return []RemoteCalendar{remoteCalendar(final, p)}, nil
		}
	} else if ErrorClass(err) == ClassAuth || ErrorClass(err) == ClassTimeout {
		return nil, err
	}

	var home *url.URL
	switch {
	case err == nil && p.Home != nil && p.Home.Href != "":
		home, err = c.serverURL(final, p.Home.Href)
	case err == nil && p.Principal != nil && p.Principal.Href != "":
		home, err = c.homeOf(ctx, final, p.Principal.Href)
	default:
		home, err = c.wellKnownHome(ctx)
	}
	if err != nil {
		return nil, err
	}
	return c.listHome(ctx, home)
}

// wellKnownHome follows /.well-known/caldav to the principal and its home.
func (c *Client) wellKnownHome(ctx context.Context) (*url.URL, error) {
	wk := &url.URL{Scheme: c.base.Scheme, Host: c.base.Host, Path: "/.well-known/caldav"}
	ms, final, err := c.davRequest(ctx, "PROPFIND", wk, "0", propfindDiscover)
	if err != nil {
		return nil, err
	}
	r, ok := ms.find(final, final)
	if !ok {
		return nil, &Error{Class: ClassNotFound, Op: "discover"}
	}
	p, _ := r.okProp()
	if p.Home != nil && p.Home.Href != "" {
		return c.serverURL(final, p.Home.Href)
	}
	if p.Principal == nil || p.Principal.Href == "" {
		return nil, &Error{Class: ClassNotFound, Op: "discover"}
	}
	return c.homeOf(ctx, final, p.Principal.Href)
}

// homeOf reads the calendar-home-set of a principal.
func (c *Client) homeOf(ctx context.Context, base *url.URL, principalHref string) (*url.URL, error) {
	pu, err := c.serverURL(base, principalHref)
	if err != nil {
		return nil, err
	}
	ms, final, err := c.davRequest(ctx, "PROPFIND", pu, "0", propfindDiscover)
	if err != nil {
		return nil, err
	}
	r, ok := ms.find(final, pu)
	if !ok {
		return nil, &Error{Class: ClassNotFound, Op: "discover"}
	}
	p, _ := r.okProp()
	if p.Home == nil || p.Home.Href == "" {
		return nil, &Error{Class: ClassNotFound, Op: "discover"}
	}
	return c.serverURL(final, p.Home.Href)
}

// listHome lists the calendar collections below home.
func (c *Client) listHome(ctx context.Context, home *url.URL) ([]RemoteCalendar, error) {
	ms, final, err := c.davRequest(ctx, "PROPFIND", home, "1", propfindDiscover)
	if err != nil {
		return nil, err
	}
	out := []RemoteCalendar{}
	for _, r := range ms.Responses {
		p, ok := r.okProp()
		if !ok || !p.hasType(nsCalDAV, "calendar") || !p.supportsVEVENT() {
			continue
		}
		u, err := c.serverURL(final, r.Href)
		if err != nil {
			return nil, err
		}
		out = append(out, remoteCalendar(u, p))
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if a != b {
			return a < b
		}
		return out[i].URL < out[j].URL
	})
	return out, nil
}

// serverURL resolves an href named by the server during discovery and adds
// its host to the credential allow-list (spec §7, e.g. iCloud's
// pXX-caldav.icloud.com). Only responses from an allowed host (base is the
// response's final URL) may do so; anything from a host reached through a
// foreign redirect ends discovery with ErrUntrustedHost.
func (c *Client) serverURL(base *url.URL, href string) (*url.URL, error) {
	if !c.creds.isAllowed(base) {
		return nil, &Error{Class: ClassBadResponse, Op: "discover", Err: ErrUntrustedHost}
	}
	u, err := base.Parse(strings.TrimSpace(href))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, &Error{Class: ClassBadResponse, Op: "discover"}
	}
	if base.Scheme == "https" && u.Scheme == "http" {
		return nil, &Error{Class: ClassUnreachable, Op: "discover", Err: ErrRedirect}
	}
	u.User = nil
	u.Fragment = ""
	c.creds.allow(u)
	return u, nil
}

func remoteCalendar(u *url.URL, p prop) RemoteCalendar {
	name := strings.TrimSpace(p.DisplayName)
	if name == "" {
		name = path.Base(strings.TrimSuffix(u.Path, "/"))
		if dec, err := url.PathUnescape(name); err == nil {
			name = dec
		}
	}
	return RemoteCalendar{URL: u.String(), Name: name, Color: normalizeColor(p.Color), Writable: p.writable()}
}

// normalizeColor turns #RRGGBB or #RRGGBBAA into #rrggbb; anything else "".
func normalizeColor(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) != 7 && len(s) != 9 || s[0] != '#' {
		return ""
	}
	for _, ch := range s[1:] {
		if !(ch >= '0' && ch <= '9' || ch >= 'a' && ch <= 'f') {
			return ""
		}
	}
	return s[:7]
}
