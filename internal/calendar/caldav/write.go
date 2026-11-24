package caldav

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// Put writes a calendar object (spec §6) into the collection calURL. href is
// either a single path segment such as "<uid>.ics" (appended path-escaped;
// "/", "\", "?", "#", ".", ".." and empty are refused) or the absolute
// href of an existing object (from FetchEvents), which must lie inside the
// collection (see memberURL). Violations yield ErrOutsideCalendar before any
// request. create sends If-None-Match: *, otherwise ifMatch (when set) goes
// into If-Match. It returns the new ETag, which may be empty when the server
// sends none. calURL must be on an allowed host (ErrUntrustedHost).
// 412 yields ErrPreconditionFailed; 403 maps to class auth.
func (c *Client) Put(ctx context.Context, calURL, href, ics, ifMatch string, create bool) (string, error) {
	const op = "PUT"
	u, err := c.memberURL(op, calURL, href)
	if err != nil {
		return "", err
	}
	h := http.Header{}
	h.Set("Content-Type", "text/calendar; charset=utf-8")
	if create {
		h.Set("If-None-Match", "*")
	} else if ifMatch != "" {
		h.Set("If-Match", ifMatch)
	}
	resp, _, err := c.doer.do(ctx, op, http.MethodPut, u, []byte(ics), h, c.creds)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, MaxBody))
	if resp.StatusCode == http.StatusPreconditionFailed {
		return "", ErrPreconditionFailed
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", statusError(op, resp.StatusCode)
	}
	return resp.Header.Get("ETag"), nil
}

// Delete removes the object href (absolute, from FetchEvents) of the
// collection calURL, with If-Match when ifMatch is set. href must lie inside
// the collection (ErrOutsideCalendar) and calURL on an allowed host.
// 412 yields ErrPreconditionFailed.
func (c *Client) Delete(ctx context.Context, calURL, href, ifMatch string) error {
	const op = "DELETE"
	u, err := c.memberURL(op, calURL, href)
	if err != nil {
		return err
	}
	h := http.Header{}
	if ifMatch != "" {
		h.Set("If-Match", ifMatch)
	}
	resp, _, err := c.doer.do(ctx, op, http.MethodDelete, u, nil, h, c.creds)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, MaxBody))
	if resp.StatusCode == http.StatusPreconditionFailed {
		return ErrPreconditionFailed
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return statusError(op, resp.StatusCode)
	}
	return nil
}

// memberURL resolves href inside the collection calURL (trusted host). A
// single safe segment is appended path-escaped; anything else must be an
// absolute URL with the collection's scheme and host, no user info or query,
// and a path strictly below the collection path without empty, "." or ".."
// segments (also when percent-encoded) or backslashes.
func (c *Client) memberURL(op, calURL, href string) (*url.URL, error) {
	col, err := c.trustedURL(op, calURL)
	if err != nil {
		return nil, err
	}
	col.RawQuery = ""
	if !strings.HasSuffix(col.Path, "/") {
		col.Path += "/"
		col.RawPath = ""
	}
	outside := &Error{Class: ClassBadResponse, Op: op, Err: ErrOutsideCalendar}
	href = strings.TrimSpace(href)
	if safeSegment(href) {
		u := *col
		u.RawPath = col.EscapedPath() + url.PathEscape(href)
		u.Path = col.Path + href
		return &u, nil
	}
	u, err := url.Parse(href)
	if err != nil || u.Scheme != col.Scheme || u.Host == "" || hostKey(u) != hostKey(col) ||
		u.User != nil || u.RawQuery != "" || u.Opaque != "" {
		return nil, outside
	}
	rest, ok := strings.CutPrefix(u.Path, col.Path)
	if !ok || rest == "" || strings.Contains(u.Path, "\\") {
		return nil, outside
	}
	for _, seg := range strings.Split(rest, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return nil, outside
		}
	}
	u.Fragment = ""
	return u, nil
}

// safeSegment reports whether s can be used as one path segment.
func safeSegment(s string) bool {
	if s == "" || s == "." || s == ".." || strings.ContainsAny(s, "/\\?#") {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}
